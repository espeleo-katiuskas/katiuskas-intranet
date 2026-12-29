package licenses

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrAlreadyProcessed means a license to be processed already has a processed date.
	ErrAlreadyProcessed = errors.New("the license is already processed")
	// ErrNotProcessable means a license to be processed is of a type the club does not process.
	ErrNotProcessable = errors.New("the club does not process this type of license")
	// ErrNoFederationAccount means no expense account is marked for the payments to the federation.
	ErrNoFederationAccount = errors.New("no account is marked for the payments to the federation")
	// ErrNoLicenses means there is nothing to process.
	ErrNoLicenses = errors.New("license_ids is required")
)

// ProcessInput is a batch of licenses sent to the federation and the payment made for them.
type ProcessInput struct {
	LicenseIDs []int64
	// AccountID is the asset account the money comes out of.
	AccountID int64
	// Amount is what the federation is paid for the whole batch.
	Amount float64
	// OccurredOn is the date of the transaction and the day the licenses are processed.
	OccurredOn time.Time
}

// Process marks a batch of licenses as processed and records the payment to the federation, in one
// database transaction: a transaction with the amount going out of the asset account and into the
// account marked federation_fees. It returns the licenses, as they were left, and the id of the
// transaction. Nothing is changed if any of the licenses cannot be processed.
func (r *Repository) Process(ctx context.Context, in ProcessInput) ([]License, int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Locked, in id order, so that two batches cannot pay for the same license.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM licenses WHERE id = ANY($1) ORDER BY id FOR UPDATE`, in.LicenseIDs); err != nil {
		return nil, 0, err
	}
	inTx := &Repository{pool: tx}
	list := make([]License, 0, len(in.LicenseIDs))
	counts := map[string]int{}
	for _, id := range in.LicenseIDs {
		l, err := inTx.GetByID(ctx, id)
		if err != nil {
			return nil, 0, err
		}
		switch {
		case !l.ClubProcessed:
			return nil, 0, ErrNotProcessable
		case l.ProcessedOn != nil:
			return nil, 0, ErrAlreadyProcessed
		case l.Price != nil && *l.Price > 0 && !l.Paid:
			return nil, 0, ErrNotPaid
		}
		name := fmt.Sprintf("%s %d", l.Type, l.Year)
		if l.ExtendsLicenseID != nil {
			name = "ampliación a " + name
		}
		counts[name]++
		list = append(list, l)
	}

	var kind *string
	err = tx.QueryRow(ctx, `SELECT account_effective_type(id)::text FROM accounts WHERE id = $1`, in.AccountID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrUnknownAccount
	}
	if err != nil {
		return nil, 0, err
	}
	if kind == nil || *kind != "asset" {
		return nil, 0, ErrAccountNotAsset
	}
	var expenseID int64
	err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE federation_fees`).Scan(&expenseID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNoFederationAccount
	}
	if err != nil {
		return nil, 0, err
	}

	breakdown := make([]string, 0, len(counts))
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		breakdown = append(breakdown, fmt.Sprintf("%d × %s", counts[name], name))
	}
	description := "Pago de licencias a la federación: " + strings.Join(breakdown, ", ")
	var transactionID int64
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (description, occurred_at) VALUES ($1, $2) RETURNING id`,
		description, in.OccurredOn).Scan(&transactionID); err != nil {
		return nil, 0, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO transaction_entries (transaction_id, account_id, amount) VALUES ($1, $2, $4::numeric), ($1, $3, -$4::numeric)
	`, transactionID, expenseID, in.AccountID, in.Amount); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == accountHasChildrenConstraint {
			return nil, 0, ErrAccountHasChildren
		}
		return nil, 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE licenses SET processed_on = $2 WHERE id = ANY($1)`, in.LicenseIDs, in.OccurredOn); err != nil {
		return nil, 0, err
	}
	for i := range list {
		if list[i], err = inTx.GetByID(ctx, list[i].ID); err != nil {
			return nil, 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	return list, transactionID, nil
}

// Process processes a batch of licenses and pays the federation for them (see Repository.Process).
// An id given twice counts once. The date defaults to today.
func (s *Service) Process(ctx context.Context, in ProcessInput) ([]License, int64, error) {
	slices.Sort(in.LicenseIDs)
	in.LicenseIDs = slices.Compact(in.LicenseIDs)
	if len(in.LicenseIDs) == 0 {
		return nil, 0, ErrNoLicenses
	}
	if in.Amount < 0.01 {
		return nil, 0, ErrInvalidPrice
	}
	if in.OccurredOn.IsZero() {
		in.OccurredOn = time.Now()
	}
	return s.repo.Process(ctx, in)
}
