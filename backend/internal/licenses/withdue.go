package licenses

import (
	"context"
	"time"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
)

// DueWithLicenseInput is an annual due and a license of the club paid together.
type DueWithLicenseInput struct {
	UserID int64
	Year   int
	// StartDate is when the membership of a person who has none starts (see
	// memberships.Service.RecordDuePayment).
	StartDate time.Time
	// Due is the payment of the due. Its account and date are those of the license too.
	Due                    memberships.DuePaymentInput
	LicenseTypeID          int64
	LicenseIncomeAccountID *int64
}

// RecordDueWithLicense records the annual due of a person and a license of the club for the same
// year, paid together: one accounting transaction, with the whole amount going into the asset
// account and out of the accounts that accept dues and licenses. A due that costs nothing has no
// payment, and then the transaction is that of the license alone. The rules of both apply, and
// nothing is recorded if either is refused.
func (s *Service) RecordDueWithLicense(ctx context.Context, in DueWithLicenseInput) (memberships.Due, License, error) {
	tx, err := s.repo.pool.Begin(ctx)
	if err != nil {
		return memberships.Due{}, License{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The two services on the same transaction: the license sees the due just recorded.
	dues := memberships.NewService(memberships.NewRepository(tx))
	licenses := NewService(NewRepository(tx), dues)

	if in.Due.OccurredOn.IsZero() {
		in.Due.OccurredOn = time.Now()
	}
	due, err := dues.RecordDuePayment(ctx, in.UserID, in.Year, in.StartDate, in.Due)
	if err != nil {
		return memberships.Due{}, License{}, err
	}
	l, err := licenses.Create(ctx, CreateInput{
		UserID: in.UserID, LicenseTypeID: in.LicenseTypeID, Year: in.Year,
		Payment: &RecordPaymentInput{
			AccountID: in.Due.AccountID, IncomeAccountID: in.LicenseIncomeAccountID, OccurredOn: in.Due.OccurredOn,
		},
	})
	if err != nil {
		return memberships.Due{}, License{}, err
	}
	if due.TransactionID != nil && l.TransactionID != nil {
		if err := licenses.repo.mergeTransactions(ctx, *due.TransactionID, *l.TransactionID, l); err != nil {
			return memberships.Due{}, License{}, err
		}
		if l, err = licenses.repo.GetByID(ctx, l.ID); err != nil {
			return memberships.Due{}, License{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return memberships.Due{}, License{}, err
	}
	return due, l, nil
}

// mergeTransactions moves the entries of the transaction that paid a license into the one that paid
// the due, adding up those of the same account (an account has one entry in a transaction), points
// the license at it and deletes the other. It has to run inside a database transaction.
func (r *Repository) mergeTransactions(ctx context.Context, into, from int64, l License) error {
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO transaction_entries (transaction_id, account_id, amount)
		SELECT $1, account_id, amount FROM transaction_entries WHERE transaction_id = $2
		ON CONFLICT (transaction_id, account_id)
		DO UPDATE SET amount = transaction_entries.amount + EXCLUDED.amount`, into, from); err != nil {
		return err
	}
	if _, err := r.pool.Exec(ctx, `UPDATE licenses SET transaction_id = $1 WHERE id = $2`, into, l.ID); err != nil {
		return err
	}
	if _, err := r.pool.Exec(ctx, `DELETE FROM transaction_entries WHERE transaction_id = $1`, from); err != nil {
		return err
	}
	if _, err := r.pool.Exec(ctx, `DELETE FROM transactions WHERE id = $1`, from); err != nil {
		return err
	}
	// "Cuota 2027 de Ana Ruiz" becomes "Cuota 2027 y licencia B PLUS de Ana Ruiz".
	_, err := r.pool.Exec(ctx, `
		UPDATE transactions t SET description = format('Cuota %s y licencia %s de %s %s', $2::int, $3::text, u.first_name, u.last_name)
		FROM users u WHERE t.id = $1 AND u.id = $4`, into, l.Year, l.Type, l.UserID)
	return err
}
