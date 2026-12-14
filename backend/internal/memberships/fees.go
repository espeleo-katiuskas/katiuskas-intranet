package memberships

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrFeeNotFound means no age band has the given id.
	ErrFeeNotFound = errors.New("due fee not found")
	// ErrFeeAges means the ages of a band are not valid: a negative minimum, or a maximum below it.
	ErrFeeAges = errors.New("min_age must be 0 or more and max_age, if given, not below it")
	// ErrFeeAmount means the amount of a band is negative.
	ErrFeeAmount = errors.New("amount cannot be negative")
	// ErrFeeOverlap means the ages of a band overlap those of another.
	ErrFeeOverlap = errors.New("the ages overlap those of another band")
	// ErrNoFeeForAge means no band covers the age of the person, so the amount has to be given.
	ErrNoFeeForAge = errors.New("no age band covers this person's age: amount is required")
	// ErrAccountRequired means a due that costs something was recorded with no account to pay into.
	ErrAccountRequired = errors.New("account_id is required when the due costs something")
)

func (s *Service) ListDueFees(ctx context.Context) ([]DueFee, error) { return s.repo.ListDueFees(ctx) }

func checkFee(in DueFeeInput) error {
	if in.MinAge < 0 || (in.MaxAge != nil && *in.MaxAge < in.MinAge) {
		return ErrFeeAges
	}
	if in.Amount < 0 {
		return ErrFeeAmount
	}
	return nil
}

func (s *Service) CreateDueFee(ctx context.Context, in DueFeeInput) (DueFee, error) {
	if err := checkFee(in); err != nil {
		return DueFee{}, err
	}
	return s.repo.CreateDueFee(ctx, in)
}

func (s *Service) UpdateDueFee(ctx context.Context, id int64, in DueFeeInput) (DueFee, error) {
	if err := checkFee(in); err != nil {
		return DueFee{}, err
	}
	return s.repo.UpdateDueFee(ctx, id, in)
}

func (s *Service) DeleteDueFee(ctx context.Context, id int64) error {
	return s.repo.DeleteDueFee(ctx, id)
}

// DueFeeFor says what a person owes for the due of a year (see PersonDueFee).
func (s *Service) DueFeeFor(ctx context.Context, userID int64, year int) (PersonDueFee, error) {
	return s.repo.DueFeeFor(ctx, userID, year)
}

func (r *Repository) ListDueFees(ctx context.Context) ([]DueFee, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, min_age, max_age, amount::float8 FROM due_fees ORDER BY min_age`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []DueFee{}
	for rows.Next() {
		var f DueFee
		if err := rows.Scan(&f.ID, &f.MinAge, &f.MaxAge, &f.Amount); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

func mapFeeError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == exclusionViolationCode {
		return ErrFeeOverlap
	}
	return err
}

// feeOverlaps reports whether the ages of a band overlap those of another one (not the one with
// id ignoring, 0 for a new band). Asked before writing so that nothing is left to a failed
// statement, which would abort a transaction that a test runs in.
func (r *Repository) feeOverlaps(ctx context.Context, ignoring int64, in DueFeeInput) (bool, error) {
	var overlaps bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM due_fees
			WHERE id <> $1
			AND int4range(min_age, COALESCE(max_age + 1, 2147483647)) && int4range($2, COALESCE($3::int + 1, 2147483647))
		)`, ignoring, in.MinAge, in.MaxAge).Scan(&overlaps)
	return overlaps, err
}

func (r *Repository) CreateDueFee(ctx context.Context, in DueFeeInput) (DueFee, error) {
	if overlaps, err := r.feeOverlaps(ctx, 0, in); err != nil {
		return DueFee{}, err
	} else if overlaps {
		return DueFee{}, ErrFeeOverlap
	}
	var f DueFee
	err := r.pool.QueryRow(ctx, `
		INSERT INTO due_fees (min_age, max_age, amount) VALUES ($1, $2, $3)
		RETURNING id, min_age, max_age, amount::float8
	`, in.MinAge, in.MaxAge, in.Amount).Scan(&f.ID, &f.MinAge, &f.MaxAge, &f.Amount)
	return f, mapFeeError(err)
}

func (r *Repository) UpdateDueFee(ctx context.Context, id int64, in DueFeeInput) (DueFee, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM due_fees WHERE id = $1)`, id).Scan(&exists); err != nil {
		return DueFee{}, err
	}
	if !exists {
		return DueFee{}, ErrFeeNotFound
	}
	if overlaps, err := r.feeOverlaps(ctx, id, in); err != nil {
		return DueFee{}, err
	} else if overlaps {
		return DueFee{}, ErrFeeOverlap
	}
	var f DueFee
	err := r.pool.QueryRow(ctx, `
		UPDATE due_fees SET min_age = $2, max_age = $3, amount = $4 WHERE id = $1
		RETURNING id, min_age, max_age, amount::float8
	`, id, in.MinAge, in.MaxAge, in.Amount).Scan(&f.ID, &f.MinAge, &f.MaxAge, &f.Amount)
	return f, mapFeeError(err)
}

func (r *Repository) DeleteDueFee(ctx context.Context, id int64) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM due_fees WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrFeeNotFound
	}
	return nil
}

func (r *Repository) DueFeeFor(ctx context.Context, userID int64, year int) (PersonDueFee, error) {
	out := PersonDueFee{Year: year}
	err := r.pool.QueryRow(ctx, `
		SELECT $2 - EXTRACT(YEAR FROM u.birth_date)::int,
			(SELECT f.amount::float8 FROM due_fees f
			 WHERE $2 - EXTRACT(YEAR FROM u.birth_date)::int BETWEEN f.min_age AND COALESCE(f.max_age, 2147483647))
		FROM users u WHERE u.id = $1
	`, userID, year).Scan(&out.Age, &out.Amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrFeeNotFound
	}
	return out, err
}
