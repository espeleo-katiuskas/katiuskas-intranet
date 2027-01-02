package licenses

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
)

var (
	// ErrNoLicenseOfTheirs means the license to be paid is not one of that person's.
	ErrNoLicenseOfTheirs = errors.New("the license is not one of that person's")
	// ErrNothingCollected means the other lines of a collection leave the asset account with
	// nothing, or one of them is that same account or has no amount.
	ErrNothingCollected = errors.New("the amounts of the transaction are not valid")
	// ErrNoSuchTransaction means the transaction to be edited does not exist.
	ErrNoSuchTransaction = errors.New("transaction not found")
)

// CollectInput is money received at once for the annual dues and licenses of several people.
type CollectInput struct {
	// TransactionID, when set, is a transaction being edited: Lines replace its entries, and the
	// dues and licenses are added to it. Those it already has stay.
	TransactionID *int64
	// OccurredAt is the moment of the transaction; OccurredOn's start when zero.
	OccurredAt time.Time
	// AccountID is the asset account the money went into.
	AccountID              int64
	OccurredOn             time.Time
	Description            string
	DuesIncomeAccountID    *int64
	LicenseIncomeAccountID *int64
	People                 []CollectPerson
	// Lines are whatever else goes in the same transaction.
	Lines []CollectLine
}

// CollectPerson is what is collected for one person and year: the due, a new license of the club or
// one already entered and not paid, or a due and a license.
type CollectPerson struct {
	Login  string
	UserID int64
	Year   int
	// Due is nil when the due is not collected; 0 records it with no payment.
	Due              *float64
	LicenseTypeID    *int64
	ExtendsLicenseID *int64
	// LicenseID is a license already entered that is paid now.
	LicenseID *int64
}

// CollectLine is another line of the transaction: Amount is what the asset account receives from
// AccountID (negative if it pays it).
type CollectLine struct {
	AccountID int64
	Amount    float64
}

// PersonError says for whom a collection was refused.
type PersonError struct {
	Login string
	Err   error
}

func (e *PersonError) Error() string { return e.Login + ": " + e.Err.Error() }
func (e *PersonError) Unwrap() error { return e.Err }

// Collect records, in one database transaction, the dues and licenses of several people paid at
// once: one accounting transaction with the whole amount going into the asset account. The rules of
// dues and licenses apply, and nothing is recorded if anything is refused. It returns the
// transaction, nil when nothing costs anything.
func (s *Service) Collect(ctx context.Context, in CollectInput) (*int64, error) {
	tx, err := s.repo.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	dues := memberships.NewService(memberships.NewRepository(tx))
	licenses := NewService(NewRepository(tx), dues)
	if in.OccurredOn.IsZero() {
		in.OccurredOn = time.Now()
	}

	if in.OccurredAt.IsZero() {
		in.OccurredAt = in.OccurredOn
	}
	if in.TransactionID != nil {
		var found int64
		err := tx.QueryRow(ctx, `SELECT id FROM transactions WHERE id = $1 FOR UPDATE`, *in.TransactionID).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoSuchTransaction
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM transaction_entries WHERE transaction_id = $1`, found); err != nil {
			return nil, err
		}
	}

	var transactions []int64
	// Every due first: a license needs the due of its year.
	for _, p := range in.People {
		if p.Due == nil {
			continue
		}
		due, err := dues.RecordDuePayment(ctx, p.UserID, p.Year, in.OccurredOn, memberships.DuePaymentInput{
			Amount: p.Due, AccountID: in.AccountID, IncomeAccountID: in.DuesIncomeAccountID, OccurredOn: in.OccurredOn,
		})
		if err != nil {
			return nil, &PersonError{p.Login, err}
		}
		if due.TransactionID != nil {
			transactions = append(transactions, *due.TransactionID)
		}
	}
	payment := RecordPaymentInput{AccountID: in.AccountID, IncomeAccountID: in.LicenseIncomeAccountID, OccurredOn: in.OccurredOn}
	for _, p := range in.People {
		var l License
		switch {
		case p.LicenseID != nil:
			l, err = licenses.Get(ctx, *p.LicenseID)
			if err == nil && l.UserID != p.UserID {
				err = ErrNoLicenseOfTheirs
			}
			if err == nil {
				l, err = licenses.RecordPayment(ctx, l.ID, payment)
			}
		case p.LicenseTypeID != nil:
			pay := payment
			l, err = licenses.Create(ctx, CreateInput{
				UserID: p.UserID, LicenseTypeID: *p.LicenseTypeID, Year: p.Year,
				ExtendsLicenseID: p.ExtendsLicenseID, Payment: &pay,
			})
		default:
			continue
		}
		if err != nil {
			return nil, &PersonError{p.Login, err}
		}
		if l.TransactionID != nil {
			transactions = append(transactions, *l.TransactionID)
		}
	}

	var into int64
	switch {
	case in.TransactionID != nil:
		into = *in.TransactionID
	case len(transactions) > 0:
		into, transactions = transactions[0], transactions[1:]
	case len(in.Lines) == 0:
		return nil, tx.Commit(ctx)
	default:
		if err := tx.QueryRow(ctx, `INSERT INTO transactions (description, occurred_at) VALUES ($1, $2) RETURNING id`,
			in.Description, in.OccurredAt).Scan(&into); err != nil {
			return nil, err
		}
	}
	for _, from := range transactions {
		if err := licenses.repo.absorbTransaction(ctx, into, from); err != nil {
			return nil, err
		}
	}
	if err := licenses.repo.addLines(ctx, into, in.AccountID, in.Lines); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE transactions SET description = $2, occurred_at = $3 WHERE id = $1`,
		into, in.Description, in.OccurredAt); err != nil {
		return nil, err
	}
	var entries int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM transaction_entries WHERE transaction_id = $1`, into).Scan(&entries); err != nil {
		return nil, err
	}
	if entries == 0 {
		return nil, ErrNothingCollected
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &into, nil
}

// addLines adds the other lines to a transaction, and what they bring to the asset account. It has
// to run inside a database transaction.
func (r *Repository) addLines(ctx context.Context, transactionID, assetID int64, lines []CollectLine) error {
	var kind *string
	err := r.pool.QueryRow(ctx, `SELECT account_effective_type(id)::text FROM accounts WHERE id = $1`, assetID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownAccount
	}
	if err != nil {
		return err
	}
	if kind == nil || *kind != "asset" {
		return ErrAccountNotAsset
	}
	add := func(accountID int64, amount float64) error {
		// An account has one entry in a transaction; the sum of two may not be zero.
		_, err := r.pool.Exec(ctx, `
			INSERT INTO transaction_entries (transaction_id, account_id, amount) VALUES ($1, $2, $3::numeric)
			ON CONFLICT (transaction_id, account_id)
			DO UPDATE SET amount = transaction_entries.amount + EXCLUDED.amount`, transactionID, accountID, amount)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch {
			case pgErr.ConstraintName == accountHasChildrenConstraint:
				return ErrAccountHasChildren
			case pgErr.Code == checkViolationCode:
				return ErrNothingCollected
			case pgErr.Code == "23503":
				return ErrUnknownAccount
			}
		}
		return err
	}
	// The asset account gets the sum at once: halfway it could be zero, which no entry can be.
	var cents int64
	for _, line := range lines {
		if line.AccountID == assetID || line.Amount == 0 {
			return ErrNothingCollected
		}
		if err := add(line.AccountID, -line.Amount); err != nil {
			return err
		}
		cents += int64(math.Round(line.Amount * 100))
	}
	if cents == 0 {
		return nil
	}
	return add(assetID, float64(cents)/100)
}

// absorbTransaction moves the entries, dues and licenses of a transaction into another, adding up
// the entries of the same account, and deletes it. It has to run inside a database transaction.
func (r *Repository) absorbTransaction(ctx context.Context, into, from int64) error {
	for _, query := range []string{
		`INSERT INTO transaction_entries (transaction_id, account_id, amount)
		 SELECT $1, account_id, amount FROM transaction_entries WHERE transaction_id = $2
		 ON CONFLICT (transaction_id, account_id)
		 DO UPDATE SET amount = transaction_entries.amount + EXCLUDED.amount`,
		`UPDATE membership_dues SET transaction_id = $1 WHERE transaction_id = $2`,
		`UPDATE licenses SET transaction_id = $1 WHERE transaction_id = $2`,
	} {
		if _, err := r.pool.Exec(ctx, query, into, from); err != nil {
			return fmt.Errorf("absorbing a transaction: %w", err)
		}
	}
	if _, err := r.pool.Exec(ctx, `DELETE FROM transaction_entries WHERE transaction_id = $1`, from); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `DELETE FROM transactions WHERE id = $1`, from)
	return err
}
