package board

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/platform/db"
)

var (
	ErrNotFound = errors.New("board term not found")
	// ErrInvalidPosition means the given position isn't one of the board
	// positions (see Position).
	ErrInvalidPosition = errors.New("position must be president, vice_president, secretary, treasurer or member_at_large")
	// ErrOverlap means this person already has an open (or overlapping)
	// board term — someone can't hold two positions, or the same
	// position twice, at once.
	// ErrEndBeforeStart is a term that would end before it starts.
	ErrEndBeforeStart = errors.New("end_date cannot be before start_date")

	ErrOverlap = errors.New("board term overlaps an existing one for this person")
	// ErrPositionTaken means somebody else already holds a position that has only one holder at a
	// time (president, secretary or treasurer) during part of the term.
	ErrPositionTaken = errors.New("another person holds that position during part of that time")
)

// singleOfficeConstraint is the exclusion constraint that keeps the president, the secretary
// and the treasurer to one person at a time.
const singleOfficeConstraint = "board_members_single_office_excl"

// exclusionError turns the violation of one of the exclusion constraints of board_members into
// the error that says which rule it was; any other error goes through as it is.
func exclusionError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == exclusionViolationCode {
		if pgErr.ConstraintName == singleOfficeConstraint {
			return ErrPositionTaken
		}
		return ErrOverlap
	}
	return err
}

// exclusionViolationCode is the PostgreSQL error code raised when the
// EXCLUDE USING gist constraint on board_members.period rejects a write.
const exclusionViolationCode = "23P01"

type Repository struct {
	pool db.PGX
}

func NewRepository(pool db.PGX) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Create(ctx context.Context, in CreateInput) (Member, error) {
	var m Member
	err := r.pool.QueryRow(ctx, `
		INSERT INTO board_members (user_id, position, start_date, end_date)
		VALUES ($1,$2,$3,$4)
		RETURNING id, user_id, position, start_date, end_date
	`, in.UserID, in.Position, in.StartDate, in.EndDate,
	).Scan(&m.ID, &m.UserID, &m.Position, &m.StartDate, &m.EndDate)
	return m, exclusionError(err)
}

func (r *Repository) GetByID(ctx context.Context, id int64) (Member, error) {
	var m Member
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, position, start_date, end_date
		FROM board_members WHERE id = $1
	`, id).Scan(&m.ID, &m.UserID, &m.Position, &m.StartDate, &m.EndDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// Delete removes a board term outright — nothing else references
// board_members.id by foreign key, so this never cascades. Unlike
// memberships/leaves, a board term is a single row covering both its
// own start and end (see Member/UpdateInput), so there's no "closing
// half" to fall back to clearing instead — deleting it is always a
// real DELETE, whichever end of the term the frontend's own "Borrar"
// button was clicked from.
func (r *Repository) Delete(ctx context.Context, id int64) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM board_members WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) Update(ctx context.Context, id int64, in UpdateInput) (Member, error) {
	m, err := r.GetByID(ctx, id)
	if err != nil {
		return m, err
	}
	m.Position = in.Position
	m.StartDate = in.StartDate
	m.EndDate = in.EndDate

	_, err = r.pool.Exec(ctx, `
		UPDATE board_members SET position = $1, start_date = $2, end_date = $3
		WHERE id = $4
	`, m.Position, m.StartDate, m.EndDate, id)
	return m, exclusionError(err)
}

func (r *Repository) ListByUser(ctx context.Context, userID int64) ([]Member, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, position, start_date, end_date
		FROM board_members WHERE user_id = $1 ORDER BY start_date DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.UserID, &m.Position, &m.StartDate, &m.EndDate); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// ListAll is every term there has been on the Junta Directiva, past and present, newest start
// first, with the person's name: the history of the board. No email or phone — those are for
// reaching the current board (ListActive), not the people who served long ago.
func (r *Repository) ListAll(ctx context.Context) ([]Member, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT bm.id, bm.user_id, u.login, bm.position, bm.start_date, bm.end_date,
			u.first_name, u.last_name
		FROM board_members bm
		JOIN users u ON u.id = bm.user_id
		ORDER BY bm.start_date DESC, bm.id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.UserID, &m.UserLogin, &m.Position, &m.StartDate, &m.EndDate,
			&m.FirstName, &m.LastName); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// ListActive is the current Junta Directiva: everyone with an open term
// right now, across every position — including email/phone, since this
// is also how a plain member is meant to find out how to reach them.
func (r *Repository) ListActive(ctx context.Context) ([]Member, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT bm.id, bm.user_id, u.login, bm.position, bm.start_date, bm.end_date,
			u.first_name, u.last_name, u.email, u.phone
		FROM board_members bm
		JOIN users u ON u.id = bm.user_id
		WHERE bm.period @> CURRENT_DATE
		ORDER BY bm.position, u.first_name, u.last_name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.UserID, &m.UserLogin, &m.Position, &m.StartDate, &m.EndDate,
			&m.FirstName, &m.LastName, &m.Email, &m.Phone); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}
