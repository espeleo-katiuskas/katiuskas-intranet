package memberships

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrInvalidAmount means the amount of the payment is negative.
	ErrInvalidAmount = errors.New("amount cannot be negative")
	// ErrUnknownAccount means an account of the payment does not exist.
	ErrUnknownAccount = errors.New("account not found")
	// ErrAccountNotAsset means the account the money was paid into is not of type asset.
	ErrAccountNotAsset = errors.New("the account the money was paid into must be of type asset")
	// ErrAccountHasChildren means one of the accounts groups others, so it cannot have entries of
	// its own.
	ErrAccountHasChildren = errors.New("an account that groups others cannot have transactions")
	// ErrNoDuesAccount means no account accepts dues (allows_dues), so there is nowhere to record
	// the income.
	ErrNoDuesAccount = errors.New("no account is marked to accept dues")
	// ErrIncomeAccountRequired means several accounts accept dues and the request did not say which
	// one the income goes to.
	ErrIncomeAccountRequired = errors.New("several accounts accept dues: income_account_id is required")
	// ErrNotDuesAccount means the income account named is not one that accepts dues.
	ErrNotDuesAccount = errors.New("the income account does not accept dues")
)

// accountHasChildrenConstraint is the trigger's error when an entry is posted to an account that has
// children.
const accountHasChildrenConstraint = "account_has_children"

// DuePaymentInput says what was paid for a due and where the money went.
type DuePaymentInput struct {
	// Amount is what was paid; nil means what the due costs for the person's age. Zero records the
	// due with no transaction (and needs no account).
	Amount *float64
	// AccountID is the asset account the money went into (not needed when nothing was paid).
	AccountID int64
	// IncomeAccountID is the account that accepts dues the income is recorded in. It can be left
	// out when exactly one account accepts them.
	IncomeAccountID *int64
	// OccurredOn is the date of the transaction.
	OccurredOn time.Time
}

// RecordDuePayment records a due and, in the same database transaction, the accounting transaction
// that paid it: the amount goes into the asset account and out of the income account that accepts
// dues. Nothing is written if any of it fails (a due already recorded for that year included). An
// amount of zero records only the due.
func (r *Repository) RecordDuePayment(ctx context.Context, userID int64, year int, amount float64, in DuePaymentInput) (Due, error) {
	if amount < 0 {
		return Due{}, ErrInvalidAmount
	}
	if amount == 0 {
		// Nothing to pay: the due is recorded on its own.
		return r.CreateDue(ctx, CreateDueInput{UserID: userID, Year: year})
	}
	if in.AccountID == 0 {
		return Due{}, ErrAccountRequired
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Due{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var kind *string
	err = tx.QueryRow(ctx, `SELECT account_effective_type(id)::text FROM accounts WHERE id = $1`, in.AccountID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Due{}, ErrUnknownAccount
	}
	if err != nil {
		return Due{}, err
	}
	if kind == nil || *kind != "asset" {
		return Due{}, ErrAccountNotAsset
	}
	incomeID, err := duesIncomeAccount(ctx, tx, in.IncomeAccountID)
	if err != nil {
		return Due{}, err
	}

	// A due already recorded is told before anything is written (a failed statement would abort a
	// transaction that is a savepoint inside a test's, so it is not left to the unique index).
	var already bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM membership_dues WHERE user_id = $1 AND year = $2)`,
		userID, year).Scan(&already); err != nil {
		return Due{}, err
	}
	if already {
		return Due{}, ErrDueAlreadyRecorded
	}

	var name string
	if err := tx.QueryRow(ctx, `SELECT first_name || ' ' || last_name FROM users WHERE id = $1`, userID).Scan(&name); err != nil {
		return Due{}, err
	}
	var transactionID int64
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (description, occurred_at) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("Cuota %d de %s", year, name), in.OccurredOn).Scan(&transactionID); err != nil {
		return Due{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO transaction_entries (transaction_id, account_id, amount) VALUES ($1, $2, $4::numeric), ($1, $3, -$4::numeric)
	`, transactionID, in.AccountID, incomeID, amount); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == accountHasChildrenConstraint {
			return Due{}, ErrAccountHasChildren
		}
		return Due{}, err
	}
	var d Due
	if err := tx.QueryRow(ctx, `
		INSERT INTO membership_dues (user_id, year, transaction_id) VALUES ($1, $2, $3)
		RETURNING id, user_id, year, transaction_id, created_at
	`, userID, year, transactionID).Scan(&d.ID, &d.UserID, &d.Year, &d.TransactionID, &d.CreatedAt); err != nil {
		return Due{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Due{}, err
	}
	return d, nil
}

// duesIncomeAccount is the account the income of a due goes to: the one named, which has to accept
// dues, or the only one that does.
func duesIncomeAccount(ctx context.Context, tx pgx.Tx, named *int64) (int64, error) {
	if named != nil {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT allows_dues FROM accounts WHERE id = $1), false)`, *named).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, ErrNotDuesAccount
		}
		return *named, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id FROM accounts a
		WHERE allows_dues AND NOT EXISTS (SELECT 1 FROM accounts c WHERE c.parent_id = a.id)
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
		return 0, ErrNoDuesAccount
	case 1:
		return ids[0], nil
	default:
		return 0, ErrIncomeAccountRequired
	}
}
