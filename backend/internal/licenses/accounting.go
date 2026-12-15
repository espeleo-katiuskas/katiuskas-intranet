package licenses

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrAlreadyPaid means the license already has a payment: it has to be taken back before it is
	// recorded again.
	ErrAlreadyPaid = errors.New("the license is already paid")
	// ErrUnknownAccount means an account of the payment does not exist.
	ErrUnknownAccount = errors.New("account not found")
	// ErrAccountNotAsset means the account the money was paid into is not of type asset.
	ErrAccountNotAsset = errors.New("the account the money was paid into must be of type asset")
	// ErrAccountHasChildren means one of the accounts groups others, so it cannot have entries of
	// its own.
	ErrAccountHasChildren = errors.New("an account that groups others cannot have transactions")
	// ErrNoLicenseAccount means no account accepts licenses (allows_licenses), so there is nowhere
	// to record the income.
	ErrNoLicenseAccount = errors.New("no account is marked to accept licenses")
	// ErrIncomeAccountRequired means several accounts accept licenses and the request did not say
	// which one the income goes to.
	ErrIncomeAccountRequired = errors.New("several accounts accept licenses: income_account_id is required")
	// ErrNotLicenseAccount means the income account named is not one that accepts licenses.
	ErrNotLicenseAccount = errors.New("the income account does not accept licenses")
)

// accountHasChildrenConstraint is the trigger's error when an entry is posted to an account that has
// children.
const accountHasChildrenConstraint = "account_has_children"

// RecordPaymentInput says where the money of a license was paid into, and when.
type RecordPaymentInput struct {
	// AccountID is the asset account the money went into.
	AccountID int64
	// IncomeAccountID is the account that accepts licenses the income is recorded in. It can be
	// left out when exactly one account accepts them.
	IncomeAccountID *int64
	// OccurredOn is the date of the transaction.
	OccurredOn time.Time
}

// RecordPayment records in the accounting the payment of a license, in one database transaction:
// a transaction with the price going into the asset account and out of the income account that
// accepts licenses, which the license then points at. The license has to have a price and not be
// paid.
func (r *Repository) RecordPayment(ctx context.Context, id int64, in RecordPaymentInput) (License, error) {
	l, err := r.GetByID(ctx, id)
	if err != nil {
		return License{}, err
	}
	if l.Price == nil || *l.Price <= 0 {
		return License{}, ErrNothingToPay
	}
	if l.Paid {
		return License{}, ErrAlreadyPaid
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return License{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var kind *string
	err = tx.QueryRow(ctx, `SELECT account_effective_type(id)::text FROM accounts WHERE id = $1`, in.AccountID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return License{}, ErrUnknownAccount
	}
	if err != nil {
		return License{}, err
	}
	if kind == nil || *kind != "asset" {
		return License{}, ErrAccountNotAsset
	}

	incomeID, err := licenseIncomeAccount(ctx, tx, in.IncomeAccountID)
	if err != nil {
		return License{}, err
	}

	var name string
	if err := tx.QueryRow(ctx, `SELECT first_name || ' ' || last_name FROM users WHERE id = $1`, l.UserID).Scan(&name); err != nil {
		return License{}, err
	}
	description := fmt.Sprintf("Licencia %s %d de %s", l.Type, l.Year, name)
	if l.ExtendsLicenseID != nil {
		description = fmt.Sprintf("Ampliación de licencia a %s %d de %s", l.Type, l.Year, name)
	}
	var transactionID int64
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (description, occurred_at) VALUES ($1, $2) RETURNING id`,
		description, in.OccurredOn).Scan(&transactionID); err != nil {
		return License{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO transaction_entries (transaction_id, account_id, amount) VALUES ($1, $2, $4::numeric), ($1, $3, -$4::numeric)
	`, transactionID, in.AccountID, incomeID, *l.Price); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == accountHasChildrenConstraint {
			return License{}, ErrAccountHasChildren
		}
		return License{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE licenses SET transaction_id = $2 WHERE id = $1`, id, transactionID); err != nil {
		return License{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return License{}, err
	}
	return r.GetByID(ctx, id)
}

// CreateWithPayment creates a license and records its payment, in one database transaction: if the
// payment cannot be recorded, the license is not created either.
func (r *Repository) CreateWithPayment(ctx context.Context, in CreateInput) (License, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return License{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	inTx := &Repository{pool: tx}
	l, err := inTx.Create(ctx, in)
	if err != nil {
		return License{}, err
	}
	if l, err = inTx.RecordPayment(ctx, l.ID, *in.Payment); err != nil {
		return License{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return License{}, err
	}
	return l, nil
}

// licenseIncomeAccount is the account the income of a license goes to: the one named, which has to
// accept licenses, or the only one that does.
func licenseIncomeAccount(ctx context.Context, tx pgx.Tx, named *int64) (int64, error) {
	if named != nil {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT allows_licenses FROM accounts WHERE id = $1), false)`, *named).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, ErrNotLicenseAccount
		}
		return *named, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id FROM accounts a
		WHERE allows_licenses AND NOT EXISTS (SELECT 1 FROM accounts c WHERE c.parent_id = a.id)
		ORDER BY id LIMIT 2`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	switch len(ids) {
	case 0:
		return 0, ErrNoLicenseAccount
	case 1:
		return ids[0], nil
	default:
		return 0, ErrIncomeAccountRequired
	}
}
