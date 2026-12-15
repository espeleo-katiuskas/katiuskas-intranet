package licenses

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/platform/db"
)

var (
	// ErrTypeNotFound means the given license_type_id isn't in the catalog.
	ErrTypeNotFound = errors.New("license type not found")
	// ErrNotFound means the given license id doesn't exist.
	ErrNotFound = errors.New("license not found")
	// ErrUnknownTransaction means the given transaction_id doesn't name
	// an existing transaction — every license has to be tied to the
	// payment that recorded it (migration
	// 00014_membership_dues_and_license_payments.sql), so unlike
	// OtherDetail this can't just be left off.
	ErrUnknownTransaction = errors.New("transaction_id does not name an existing transaction")
	// ErrTransactionNotForLicenses means the transaction exists but none
	// of its entries is posted to an account flagged allows_licenses
	// (migration 00017_accounts_dues_licenses_flags.sql) — only a
	// transaction that touches such an account can be the payment behind
	// a new license.
	ErrTransactionNotForLicenses = errors.New("transaction has no entry on an account that accepts licenses")
	// ErrHasExtension means the license is extended by another one, which
	// has to be deleted first.
	ErrHasExtension = errors.New("the license has been extended by another one")
	// ErrExtensionNotDearer means a price or an extension would make a type
	// that can be extended into another cost no more than the type it
	// comes from in some year.
	ErrExtensionNotDearer = errors.New("a type that extends another must cost more than it in every year both have a price")
)

const (
	foreignKeyViolationCode = "23503"
	checkViolationCode      = "23514"
)

type Repository struct {
	pool db.PGX
}

func NewRepository(pool db.PGX) *Repository {
	return &Repository{pool: pool}
}

// validUntil is December 31 of the license's own Year — a license is
// annual, valid through the end of whichever calendar year it actually
// covers (not necessarily the year it was paid in — see the package
// doc comment).
func validUntil(year int) time.Time {
	return time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC)
}

func displayType(name string, otherDetail *string) string {
	if otherDetail != nil {
		return name + ": " + *otherDetail
	}
	return name
}

const licenseColumns = `l.id, l.user_id, l.license_type_id, lt.name, l.other_detail, l.year,
	l.transaction_id, l.created_at, l.price, l.processed_on, l.delivered_on, l.extends_license_id,
	(SELECT t.occurred_at FROM transactions t WHERE t.id = l.transaction_id),
	EXISTS (SELECT 1 FROM license_type_prices p WHERE p.license_type_id = l.license_type_id)`

// canProcessSQL works out whether the club processes the type of license_types: it has a price in
// some year. There is no column for it.
const canProcessSQL = `EXISTS (SELECT 1 FROM license_type_prices p WHERE p.license_type_id = license_types.id)`

// licenseDateSQL is the date a license is put in order by: the day it was processed, which is the
// date of the license itself, or the day it was entered while it has not been.
const licenseDateSQL = `COALESCE(l.processed_on, l.created_at::date)`

const licenseFrom = `FROM licenses l JOIN license_types lt ON lt.id = l.license_type_id`

type scanner interface{ Scan(dest ...any) error }

// scanLicense reads licenseColumns, preceded by the owner's login when
// withLogin is set (the queries that join users), and fills the fields
// computed from them.
func scanLicense(row scanner, withLogin bool) (License, error) {
	var l License
	var name string
	dest := []any{&l.ID, &l.UserID}
	if withLogin {
		dest = append(dest, &l.UserLogin)
	}
	dest = append(dest, &l.LicenseTypeID, &name, &l.OtherDetail, &l.Year,
		&l.TransactionID, &l.CreatedAt, &l.Price, &l.ProcessedOn, &l.DeliveredOn, &l.ExtendsLicenseID, &l.PaidOn, &l.ClubProcessed)
	if err := row.Scan(dest...); err != nil {
		return l, err
	}
	l.Type = displayType(name, l.OtherDetail)
	l.ValidUntil = validUntil(l.Year)
	l.Paid = l.TransactionID != nil
	return l, nil
}

func (r *Repository) queryLicenses(ctx context.Context, withLogin bool, sql string, args ...any) ([]License, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []License{}
	for rows.Next() {
		l, err := scanLicense(rows, withLogin)
		if err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

func (r *Repository) ListTypes(ctx context.Context) ([]LicenseType, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, is_other, `+canProcessSQL+`, min_age, max_age FROM license_types ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []LicenseType{}
	index := map[int64]int{}
	for rows.Next() {
		lt := LicenseType{ExtendableFrom: []int64{}, Prices: []TypePrice{}}
		if err := rows.Scan(&lt.ID, &lt.Name, &lt.IsOther, &lt.CanProcess, &lt.MinAge, &lt.MaxAge); err != nil {
			return nil, err
		}
		index[lt.ID] = len(list)
		list = append(list, lt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	prices, err := r.pool.Query(ctx, `SELECT license_type_id, year, price FROM license_type_prices ORDER BY license_type_id, year`)
	if err != nil {
		return nil, err
	}
	defer prices.Close()
	for prices.Next() {
		var id int64
		var p TypePrice
		if err := prices.Scan(&id, &p.Year, &p.Price); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			list[i].Prices = append(list[i].Prices, p)
		}
	}
	if err := prices.Err(); err != nil {
		return nil, err
	}
	prices.Close()

	ext, err := r.pool.Query(ctx, `SELECT to_type_id, from_type_id FROM license_type_extensions ORDER BY to_type_id, from_type_id`)
	if err != nil {
		return nil, err
	}
	defer ext.Close()
	for ext.Next() {
		var to, from int64
		if err := ext.Scan(&to, &from); err != nil {
			return nil, err
		}
		if i, ok := index[to]; ok {
			list[i].ExtendableFrom = append(list[i].ExtendableFrom, from)
		}
	}
	return list, ext.Err()
}

// GetTypeByID is used by Service.Create to check whether the chosen
// type is the "Otra" escape hatch, which requires OtherDetail, and what
// it costs.
func (r *Repository) GetTypeByID(ctx context.Context, id int64) (LicenseType, error) {
	lt := LicenseType{ExtendableFrom: []int64{}, Prices: []TypePrice{}}
	err := r.pool.QueryRow(ctx, `SELECT id, name, is_other, `+canProcessSQL+`, min_age, max_age FROM license_types WHERE id = $1`, id).
		Scan(&lt.ID, &lt.Name, &lt.IsOther, &lt.CanProcess, &lt.MinAge, &lt.MaxAge)
	if errors.Is(err, pgx.ErrNoRows) {
		return lt, ErrTypeNotFound
	}
	if err != nil {
		return lt, err
	}
	prices, err := r.pool.Query(ctx, `SELECT year, price FROM license_type_prices WHERE license_type_id = $1 ORDER BY year`, id)
	if err != nil {
		return lt, err
	}
	defer prices.Close()
	for prices.Next() {
		var p TypePrice
		if err := prices.Scan(&p.Year, &p.Price); err != nil {
			return lt, err
		}
		lt.Prices = append(lt.Prices, p)
	}
	if err := prices.Err(); err != nil {
		return lt, err
	}
	prices.Close()

	rows, err := r.pool.Query(ctx, `SELECT from_type_id FROM license_type_extensions WHERE to_type_id = $1 ORDER BY from_type_id`, id)
	if err != nil {
		return lt, err
	}
	defer rows.Close()
	for rows.Next() {
		var from int64
		if err := rows.Scan(&from); err != nil {
			return lt, err
		}
		lt.ExtendableFrom = append(lt.ExtendableFrom, from)
	}
	return lt, rows.Err()
}

// BirthYear is the year the person was born, which the age bounds of a
// type are measured from.
func (r *Repository) BirthYear(ctx context.Context, userID int64) (int, error) {
	var y int
	err := r.pool.QueryRow(ctx, `SELECT EXTRACT(year FROM birth_date)::int FROM users WHERE id = $1`, userID).Scan(&y)
	return y, err
}

// extensionsDearer reports whether, in every year in which both the type
// of an extension and the type it extends have a price (their own or the one
// that still holds from an earlier year), the first costs more. The prices
// only change in the years that one of the two has a row, so those are the
// years checked.
func extensionsDearer(ctx context.Context, q db.PGX) (bool, error) {
	var bad bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM license_type_extensions e
			CROSS JOIN LATERAL (
				SELECT year FROM license_type_prices
				WHERE license_type_id IN (e.from_type_id, e.to_type_id)) y
			JOIN LATERAL (
				SELECT price FROM license_type_prices
				WHERE license_type_id = e.from_type_id AND year <= y.year
				ORDER BY year DESC LIMIT 1) f ON true
			JOIN LATERAL (
				SELECT price FROM license_type_prices
				WHERE license_type_id = e.to_type_id AND year <= y.year
				ORDER BY year DESC LIMIT 1) t ON true
			WHERE t.price <= f.price)`).Scan(&bad)
	return !bad, err
}

// SetPrice sets the price of a type for a year, or removes it when price is
// nil, keeping every extension dearer than what it extends.
func (r *Repository) SetPrice(ctx context.Context, id int64, year int, price *float64) (LicenseType, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return LicenseType{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if price == nil {
		_, err = tx.Exec(ctx, `DELETE FROM license_type_prices WHERE license_type_id = $1 AND year = $2`, id, year)
	} else {
		_, err = tx.Exec(ctx, `
			INSERT INTO license_type_prices (license_type_id, year, price) VALUES ($1, $2, $3)
			ON CONFLICT (license_type_id, year) DO UPDATE SET price = EXCLUDED.price`, id, year, *price)
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolationCode {
			return LicenseType{}, ErrTypeNotFound
		}
		return LicenseType{}, err
	}
	if ok, err := extensionsDearer(ctx, tx); err != nil {
		return LicenseType{}, err
	} else if !ok {
		return LicenseType{}, ErrExtensionNotDearer
	}
	if err := tx.Commit(ctx); err != nil {
		return LicenseType{}, err
	}
	return r.GetTypeByID(ctx, id)
}

// UpdateType replaces what the club decides about a type, and the set of
// types that can be extended into it, in one transaction. The extension
// ids must exist (ErrTypeNotFound) and not be the type itself.
func (r *Repository) UpdateType(ctx context.Context, id int64, in UpdateTypeInput) (LicenseType, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return LicenseType{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `UPDATE license_types SET min_age = $1, max_age = $2 WHERE id = $3`,
		in.MinAge, in.MaxAge, id)
	if err != nil {
		return LicenseType{}, err
	}
	if tag.RowsAffected() == 0 {
		return LicenseType{}, ErrTypeNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM license_type_extensions WHERE to_type_id = $1`, id); err != nil {
		return LicenseType{}, err
	}
	for _, from := range in.ExtendableFrom {
		if _, err := tx.Exec(ctx, `INSERT INTO license_type_extensions (from_type_id, to_type_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, from, id); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && (pgErr.Code == foreignKeyViolationCode || pgErr.Code == checkViolationCode) {
				return LicenseType{}, ErrTypeNotFound
			}
			return LicenseType{}, err
		}
	}
	if ok, err := extensionsDearer(ctx, tx); err != nil {
		return LicenseType{}, err
	} else if !ok {
		return LicenseType{}, ErrExtensionNotDearer
	}
	if err := tx.Commit(ctx); err != nil {
		return LicenseType{}, err
	}
	return r.GetTypeByID(ctx, id)
}

// TransactionAllowsLicenses reports whether transactionID exists and, if
// it does, whether at least one of its entries is posted to an account
// flagged allows_licenses. Answered in SQL against accounting's own
// tables — the same way a license already references its transaction by
// foreign key — rather than by importing internal/accounting.
func (r *Repository) TransactionAllowsLicenses(ctx context.Context, transactionID int64) (exists, allowed bool, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM transactions WHERE id = $1),
			EXISTS (
				SELECT 1 FROM transaction_entries te
				JOIN accounts a ON a.id = te.account_id
				WHERE te.transaction_id = $1 AND a.allows_licenses
			)
	`, transactionID).Scan(&exists, &allowed)
	return exists, allowed, err
}

// Create inserts the license exactly as given: Service.Create has already
// worked out the price and the processed and delivered dates.
func (r *Repository) Create(ctx context.Context, in CreateInput) (License, error) {
	var id int64
	err := r.pool.QueryRow(ctx, `
		INSERT INTO licenses (user_id, license_type_id, other_detail, year, transaction_id,
			price, processed_on, delivered_on, extends_license_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id
	`, in.UserID, in.LicenseTypeID, in.OtherDetail, in.Year, in.TransactionID,
		in.Price, in.ProcessedOn, in.DeliveredOn, in.ExtendsLicenseID,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolationCode {
			return License{}, ErrUnknownTransaction
		}
		return License{}, err
	}
	return r.GetByID(ctx, id)
}

func (r *Repository) Update(ctx context.Context, id int64, in UpdateInput) (License, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE licenses SET license_type_id=$1, other_detail=$2, year=$3
		WHERE id=$4
	`, in.LicenseTypeID, in.OtherDetail, in.Year, id)
	if err != nil {
		return License{}, err
	}
	if tag.RowsAffected() == 0 {
		return License{}, ErrNotFound
	}
	return r.GetByID(ctx, id)
}

// SetProgress stores when the license was processed and delivered
// (nil = not yet). The database refuses a delivery without a processing.
func (r *Repository) SetProgress(ctx context.Context, id int64, processedOn, deliveredOn *time.Time) (License, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE licenses SET processed_on=$1, delivered_on=$2 WHERE id=$3`,
		processedOn, deliveredOn, id)
	if err != nil {
		return License{}, err
	}
	if tag.RowsAffected() == 0 {
		return License{}, ErrNotFound
	}
	return r.GetByID(ctx, id)
}

// SetTransaction records (or, with nil, takes back) the payment of a license.
func (r *Repository) SetTransaction(ctx context.Context, id int64, transactionID *int64) (License, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE licenses SET transaction_id=$1 WHERE id=$2`, transactionID, id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolationCode {
			return License{}, ErrUnknownTransaction
		}
		return License{}, err
	}
	if tag.RowsAffected() == 0 {
		return License{}, ErrNotFound
	}
	return r.GetByID(ctx, id)
}

// GetByID returns a single license by id, joined with its type name the
// same way ListByUser is — used by Handler's own mutation-notification
// before/after diff on Update and to name what's being removed on
// Delete, not by any route of its own.
func (r *Repository) GetByID(ctx context.Context, id int64) (License, error) {
	l, err := scanLicense(r.pool.QueryRow(ctx, `SELECT `+licenseColumns+` `+licenseFrom+` WHERE l.id = $1`, id), false)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, err
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	// Asked first rather than left to the foreign key, so a refusal does not
	// abort the transaction the caller may be in.
	var extended bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM licenses WHERE extends_license_id = $1)`, id).Scan(&extended); err != nil {
		return err
	}
	if extended {
		return ErrHasExtension
	}
	tag, err := r.pool.Exec(ctx, `DELETE FROM licenses WHERE id = $1`, id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolationCode {
			return ErrHasExtension
		}
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListByTransaction returns every license recorded against one
// transaction — a single payment can cover several socios' licenses —
// each with its owner's login (joined here, unlike every other query in
// this package, since nobody has a single known /users/{login} to fill
// it in from), ordered by that person's name.
func (r *Repository) ListByTransaction(ctx context.Context, transactionID int64) ([]License, error) {
	return r.queryLicenses(ctx, true, `
		SELECT l.id, l.user_id, u.login, l.license_type_id, lt.name, l.other_detail, l.year,
			l.transaction_id, l.created_at, l.price, l.processed_on, l.delivered_on, l.extends_license_id,
			(SELECT t.occurred_at FROM transactions t WHERE t.id = l.transaction_id),
			EXISTS (SELECT 1 FROM license_type_prices p WHERE p.license_type_id = l.license_type_id)
		FROM licenses l
		JOIN users u ON u.id = l.user_id
		JOIN license_types lt ON lt.id = l.license_type_id
		WHERE l.transaction_id = $1
		ORDER BY u.first_name, u.last_name, `+licenseDateSQL+`
	`, transactionID)
}

// List returns the licenses of everybody, with the owner's login, in the
// order a person works through them: by year (newest first) and the name
// of the person.
func (r *Repository) List(ctx context.Context, f Filter) ([]License, error) {
	where := ``
	switch f.Pending {
	case "payment":
		where = ` AND l.price > 0 AND l.transaction_id IS NULL`
	case "processing":
		where = ` AND l.processed_on IS NULL`
	case "delivery":
		where = ` AND l.processed_on IS NOT NULL AND l.delivered_on IS NULL
			AND EXISTS (SELECT 1 FROM license_type_prices p WHERE p.license_type_id = l.license_type_id)`
	}
	return r.queryLicenses(ctx, true, `
		SELECT l.id, l.user_id, u.login, l.license_type_id, lt.name, l.other_detail, l.year,
			l.transaction_id, l.created_at, l.price, l.processed_on, l.delivered_on, l.extends_license_id,
			(SELECT t.occurred_at FROM transactions t WHERE t.id = l.transaction_id),
			EXISTS (SELECT 1 FROM license_type_prices p WHERE p.license_type_id = l.license_type_id)
		FROM licenses l
		JOIN users u ON u.id = l.user_id
		JOIN license_types lt ON lt.id = l.license_type_id
		WHERE ($1 = 0 OR l.year = $1)`+where+`
		ORDER BY l.year DESC, u.first_name, u.last_name, `+licenseDateSQL+`, l.id
	`, f.Year)
}

// ListForYear returns, for each of the given people, their license covering
// the given year that has been processed — the newest if an extension or a
// correction left several — in one query. A person with none has no entry:
// a license still being requested does not make anybody federated.
func (r *Repository) ListForYear(ctx context.Context, userIDs []int64, year int) (map[int64]License, error) {
	list, err := r.queryLicenses(ctx, false, `
		SELECT `+licenseColumns+` `+licenseFrom+`
		WHERE l.user_id = ANY($1) AND l.year = $2 AND l.processed_on IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM licenses e WHERE e.extends_license_id = l.id AND e.processed_on IS NOT NULL)
		ORDER BY l.user_id, l.processed_on DESC, l.id DESC
	`, userIDs, year)
	if err != nil {
		return nil, err
	}
	byUser := make(map[int64]License, len(userIDs))
	for _, l := range list {
		if _, seen := byUser[l.UserID]; !seen { // newest first: keep that one
			byUser[l.UserID] = l
		}
	}
	return byUser, nil
}

// ListManagedByUserYear returns the licenses of the person for the year whose
// type the club processes: the only ones of which a person has just one.
func (r *Repository) ListManagedByUserYear(ctx context.Context, userID int64, year int) ([]License, error) {
	return r.queryLicenses(ctx, false, `
		SELECT `+licenseColumns+` `+licenseFrom+`
		WHERE l.user_id = $1 AND l.year = $2 AND EXISTS (SELECT 1 FROM license_type_prices p WHERE p.license_type_id = lt.id)
		ORDER BY l.id
	`, userID, year)
}

func (r *Repository) ListByUser(ctx context.Context, userID int64) ([]License, error) {
	return r.queryLicenses(ctx, false, `
		SELECT `+licenseColumns+` `+licenseFrom+`
		WHERE l.user_id = $1 ORDER BY `+licenseDateSQL+` DESC, l.id DESC
	`, userID)
}
