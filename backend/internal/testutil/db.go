// Package testutil sets up an isolated PostgreSQL transaction for tests
// that need a real database — every repository in this backend talks to
// Postgres directly (exclusion constraints, CHECK constraints and unique
// violations are part of the actual behavior being tested, not something
// worth mocking away).
//
// Point TEST_DATABASE_URL at a throwaway database (never the dev or
// production one) and NewTx will apply db/migrations/*.sql to it once,
// then hand each test its own transaction that's rolled back on cleanup —
// so tests never see each other's data and can run with t.Parallel().
// Without TEST_DATABASE_URL set (and reachable), tests using this package
// skip instead of failing, so `go test ./...` still works on a machine
// with no Postgres at all.
package testutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultTestDSN = "postgres://intranet:intranet@localhost:64712/intranet_test?sslmode=disable"

// schemaLockKey is an arbitrary constant used as a Postgres advisory lock
// so that concurrent test binaries (each Go package's tests run in their
// own process) don't race to apply migrations against the same database.
const schemaLockKey = 918_273_645

// accountsLockKey serializes the test transactions that upsert the shared test accounts (fixed
// codes with ON CONFLICT). Two of them inserting the same codes in a different order deadlock;
// holding this lock until the transaction ends makes the second wait for the first instead.
const accountsLockKey = 918_273_646

// lockSharedAccounts takes accountsLockKey for the rest of the transaction.
func lockSharedAccounts(t *testing.T, tx pgx.Tx) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), `SELECT pg_advisory_xact_lock($1)`, int64(accountsLockKey)); err != nil {
		t.Fatalf("lock the shared test accounts: %v", err)
	}
}

var (
	setupOnce sync.Once
	setupPool *pgxpool.Pool
	setupErr  error
)

func testDSN() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	return defaultTestDSN
}

// NewTx returns a transaction against a fully migrated test database, with
// automatic rollback registered via t.Cleanup. It calls t.Skip if no test
// database is reachable.
func NewTx(t *testing.T) pgx.Tx {
	t.Helper()
	ctx := context.Background()

	pool, err := ensureSchema(ctx)
	if err != nil {
		t.Skipf("skipping: test database not available at %s (set TEST_DATABASE_URL): %v", testDSN(), err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin test transaction: %v", err)
	}
	t.Cleanup(func() {
		_ = tx.Rollback(context.Background())
	})
	return tx
}

func ensureSchema(ctx context.Context) (*pgxpool.Pool, error) {
	setupOnce.Do(func() {
		pool, err := pgxpool.New(ctx, testDSN())
		if err != nil {
			setupErr = fmt.Errorf("connect: %w", err)
			return
		}
		if err := pool.Ping(ctx); err != nil {
			pool.Close()
			setupErr = fmt.Errorf("ping: %w", err)
			return
		}

		if err := migrateIfNeeded(ctx, pool); err != nil {
			pool.Close()
			setupErr = err
			return
		}
		setupPool = pool
	})
	return setupPool, setupErr
}

// migrateIfNeeded applies every migration exactly once across however many
// test-binary processes are hitting this database concurrently: it holds a
// session-scoped advisory lock while it checks and, if needed, migrates,
// so a second process always sees the finished result instead of racing
// the first one's DDL.
func migrateIfNeeded(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(schemaLockKey)); err != nil {
		return fmt.Errorf("acquire schema lock: %w", err)
	}
	defer conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, int64(schemaLockKey))

	var migrated bool
	err = conn.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'magic_link_tokens')
	`).Scan(&migrated)
	if err != nil {
		return fmt.Errorf("check schema: %w", err)
	}
	if migrated {
		return nil
	}

	files, err := migrationFiles()
	if err != nil {
		return err
	}
	for _, path := range files {
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		up, err := upSection(string(content))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for _, stmt := range sqlStatements(up) {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("%s: %w\nstatement:\n%s", path, err, stmt)
			}
		}
	}
	return nil
}

// migrationFiles locates db/migrations relative to this source file, so it
// resolves the same way regardless of which package's tests call NewTx.
func migrationFiles() ([]string, error) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return nil, fmt.Errorf("could not determine testutil source location")
	}
	dir := filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "db", "migrations")

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read migrations dir %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(dir, name)
	}
	return paths, nil
}

func upSection(content string) (string, error) {
	const upMarker = "-- +goose Up"
	const downMarker = "-- +goose Down"
	start := strings.Index(content, upMarker)
	if start == -1 {
		return "", fmt.Errorf("no %q marker found", upMarker)
	}
	rest := content[start+len(upMarker):]
	if end := strings.Index(rest, downMarker); end != -1 {
		rest = rest[:end]
	}
	return rest, nil
}

const stmtBeginMarker = "-- +goose StatementBegin"
const stmtEndMarker = "-- +goose StatementEnd"

// sqlStatements splits a block of SQL into individual statements. Outside
// a goose StatementBegin/StatementEnd pair, it strips "--" line comments
// first — a semicolon inside one (e.g. "can't be deleted; see below")
// would otherwise look like a statement terminator — then splits on
// plain ";" (none of these migrations put a semicolon inside a string
// literal, so that's otherwise enough). A StatementBegin/StatementEnd
// block (00012_accounting.sql's own trigger function, the one migration
// here that needs it) is passed straight through as a single statement
// instead: goose's own convention for exactly this case, a body that
// contains semicolons of its own ($$-quoted PL/pgSQL) that must reach
// Postgres as one unsplit unit rather than being cut apart the way a
// plain multi-statement block is.
func sqlStatements(sql string) []string {
	var statements []string
	var plain strings.Builder
	flushPlain := func() {
		statements = append(statements, splitPlainStatements(plain.String())...)
		plain.Reset()
	}

	lines := strings.Split(sql, "\n")
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != stmtBeginMarker {
			plain.WriteString(lines[i])
			plain.WriteString("\n")
			continue
		}
		flushPlain()
		var block strings.Builder
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != stmtEndMarker; i++ {
			block.WriteString(lines[i])
			block.WriteString("\n")
		}
		if stmt := strings.TrimSpace(block.String()); stmt != "" {
			statements = append(statements, stmt)
		}
	}
	flushPlain()
	return statements
}

func splitPlainStatements(sql string) []string {
	var statements []string
	for _, raw := range strings.Split(stripLineComments(sql), ";") {
		stmt := strings.TrimSpace(raw)
		if stmt == "" {
			continue
		}
		statements = append(statements, stmt)
	}
	return statements
}

func stripLineComments(sql string) string {
	lines := strings.Split(sql, "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "--"); idx != -1 {
			lines[i] = line[:idx]
		}
	}
	return strings.Join(lines, "\n")
}

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// UniqueEmail returns a per-test, per-call unique email address, so
// inserting a users row never collides with another test — including one
// running concurrently in a different package's test binary against the
// same shared test database.
func UniqueEmail(t *testing.T) string {
	t.Helper()
	slug := strings.ToLower(nonAlnum.ReplaceAllString(t.Name(), "-"))
	return fmt.Sprintf("%s-%d@test.example", slug, time.Now().UnixNano())
}

// TestUser is a minimal person row inserted for tests that need a real
// users.id to satisfy a foreign key (role assignment, activity
// participation, a membership period, and so on), or a real login for a
// test that exercises a login-addressed route.
type TestUser struct {
	ID    int64
	Login string
	Email string
	Phone string
	// Subject is the person's opaque identifier (users.subject), which the catalogue keeps of who did
	// something.
	Subject string
}

// Identity is who the test user is for whatever is not the intranet (the catalogue): the opaque subject and
// the name the intranet gives them.
func (u TestUser) Identity() (subject, login string) { return u.Subject, u.Login }

// people remembers the subject and the login of each person a test inserted, by id, so that TokenFor
// (which only knows an id) can make a session that is the same person for the catalogue.
var people sync.Map

type personIdentity struct{ subject, login string }

// InsertUser inserts a bare-bones person. Pass phone as "" to leave it
// NULL — FindActiveByEmailAndPhone and the magic-link flow both require
// one, since matching email *and* phone is the only thing gating a
// sign-in link now (there's no separate "granted access" flag or row).
func InsertUser(t *testing.T, tx pgx.Tx, phone string) TestUser {
	t.Helper()
	ctx := context.Background()

	email := UniqueEmail(t)
	// login is deliberately opaque, not derived from t.Name() the way
	// UniqueEmail is — a test name can contain a word (like "Hashes" or
	// "Token") that a test then greps the response for, and a login
	// embedding it would produce a false-positive substring match.
	login := fmt.Sprintf("test-user-%d", time.Now().UnixNano())
	var phoneArg any
	if phone != "" {
		phoneArg = phone
	}

	var id int64
	var subject string
	err := tx.QueryRow(ctx, `
		INSERT INTO users (first_name, last_name, email, phone, login, birth_date)
		VALUES ('Test', 'User', $1, $2, $3, '1990-01-01')
		RETURNING id, subject::text
	`, email, phoneArg, login).Scan(&id, &subject)
	if err != nil {
		t.Fatalf("insert test user: %v", err)
	}
	people.Store(id, personIdentity{subject: subject, login: login})

	return TestUser{ID: id, Login: login, Email: email, Phone: phone, Subject: subject}
}

// MakeMember gives a person a current membership (they became a socio a year ago), so that they are
// a member (the automatic role) for whatever a test needs one for: signing up to an activity, or
// receiving a loan or a rental.
func MakeMember(t *testing.T, tx pgx.Tx, userID int64) {
	t.Helper()
	if _, err := tx.Exec(context.Background(),
		`INSERT INTO memberships (user_id, start_date) VALUES ($1, CURRENT_DATE - 365)`, userID); err != nil {
		t.Fatalf("make member: %v", err)
	}
}

// InsertMember is InsertUser for somebody who is a member now.
func InsertMember(t *testing.T, tx pgx.Tx) TestUser {
	t.Helper()
	u := InsertUser(t, tx, "")
	MakeMember(t, tx, u.ID)
	return u
}

// InsertActivity inserts a bare-bones activity, for tests that need a real
// activities.id to satisfy a foreign key — namely a loan or return
// movement, which the activity_required_for_loan_and_return CHECK
// constraint (migration 00006_inventory.sql) requires.
func InsertActivity(t *testing.T, tx pgx.Tx) int64 {
	t.Helper()
	leader := InsertUser(t, tx, "")
	var id int64
	err := tx.QueryRow(context.Background(), `
		INSERT INTO activities (title, type, start_date, end_date, leader_id)
		VALUES ($2, 'caving', now(), now(), $1)
		RETURNING id
	`, leader.ID, fmt.Sprintf("Test activity %d", time.Now().UnixNano())).Scan(&id)
	if err != nil {
		t.Fatalf("insert test activity: %v", err)
	}
	return id
}

// InsertTransaction inserts a real, balanced two-entry transaction posted
// to an account that allows both membership dues and federative
// licenses — what a test needs when it records a due or a license
// against some transaction and doesn't care which (licenses.transaction_id,
// membership_dues.transaction_id, migration 00014; the accounts' own
// allows_dues/allows_licenses flags, migration 00017, are what
// memberships.Service.RecordDue and licenses.Service.Create check). Use
// InsertTransactionOn instead to get one that doesn't qualify.
func InsertTransaction(t *testing.T, tx pgx.Tx) int64 {
	t.Helper()
	return InsertTransactionOn(t, tx, true, true)
}

// InsertTransactionOn inserts a balanced two-entry transaction whose
// first entry is posted to an account with the given allows_dues and
// allows_licenses flags, and whose second goes to a plain counterpart
// account with neither. The accounts are looked up by a code derived
// from the flags, so repeated calls in one test reuse them.
func InsertTransactionOn(t *testing.T, tx pgx.Tx, allowsDues, allowsLicenses bool) int64 {
	t.Helper()
	return insertTransaction(t, tx, allowsDues, allowsLicenses, time.Now())
}

// InsertTransactionAt is InsertTransaction with a chosen occurred_at, for
// tests that care when a payment happened.
func InsertTransactionAt(t *testing.T, tx pgx.Tx, occurredAt time.Time) int64 {
	t.Helper()
	return insertTransaction(t, tx, true, true, occurredAt)
}

func insertTransaction(t *testing.T, tx pgx.Tx, allowsDues, allowsLicenses bool, occurredAt time.Time) int64 {
	t.Helper()
	flagged := insertTestAccount(t, tx, fmt.Sprintf("test-dues-%t-licenses-%t", allowsDues, allowsLicenses), allowsDues, allowsLicenses)
	counterpart := insertTestAccount(t, tx, "test-counterpart", false, false)

	var id int64
	err := tx.QueryRow(context.Background(), `
		INSERT INTO transactions (description, occurred_at) VALUES ('test transaction', $1)
		RETURNING id
	`, occurredAt).Scan(&id)
	if err != nil {
		t.Fatalf("insert test transaction: %v", err)
	}
	for _, entry := range []struct {
		accountID int64
		amount    float64
	}{{flagged, 10}, {counterpart, -10}} {
		if _, err := tx.Exec(context.Background(), `
			INSERT INTO transaction_entries (transaction_id, account_id, amount) VALUES ($1, $2, $3)
		`, id, entry.accountID, entry.amount); err != nil {
			t.Fatalf("insert test transaction entry: %v", err)
		}
	}
	return id
}

// insertTestAccount returns the id of the account with the given code,
// creating it with the given flags the first time.
func insertTestAccount(t *testing.T, tx pgx.Tx, code string, allowsDues, allowsLicenses bool) int64 {
	t.Helper()
	lockSharedAccounts(t, tx)
	var id int64
	err := tx.QueryRow(context.Background(), `
		INSERT INTO accounts (name, code, allows_dues, allows_licenses, position)
		VALUES ($1, $1, $2, $3, 1)
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name
		RETURNING id
	`, code, allowsDues, allowsLicenses).Scan(&id)
	if err != nil {
		t.Fatalf("insert test account %q: %v", code, err)
	}
	return id
}

// MaterialAccounts makes sure the accounts a sale or a rental of material is recorded in exist — an
// income account marked for rentals and another for sales — and returns the id of an asset account
// to pay into. Calling it again in the same transaction finds them.
func MaterialAccounts(t *testing.T, tx pgx.Tx) int64 {
	t.Helper()
	upsert := func(code, kind string, rental, sale bool) int64 {
		var id int64
		lockSharedAccounts(t, tx)
		err := tx.QueryRow(context.Background(), `
			INSERT INTO accounts (name, code, type, material_rental, material_sale, position)
			VALUES ($1, $1, $2::account_type, $3, $4, 1)
			ON CONFLICT (code) DO UPDATE SET type = EXCLUDED.type
			RETURNING id
		`, code, kind, rental, sale).Scan(&id)
		if err != nil {
			t.Fatalf("insert test account %q: %v", code, err)
		}
		return id
	}
	upsert("TEST-MATERIAL-RENTAL", "income", true, false)
	upsert("TEST-MATERIAL-SALE", "income", false, true)
	return upsert("TEST-MATERIAL-CASH", "asset", false, false)
}

// LicenseAccounts makes sure an income account that accepts licenses (allows_licenses) exists and
// returns its id with the id of an asset account to pay into. Calling it again in the same
// transaction finds them.
func LicenseAccounts(t *testing.T, tx pgx.Tx) (cash, income int64) {
	t.Helper()
	upsert := func(code, kind string, licenses bool) int64 {
		var id int64
		lockSharedAccounts(t, tx)
		err := tx.QueryRow(context.Background(), `
			INSERT INTO accounts (name, code, type, allows_licenses, position)
			VALUES ($1, $1, $2::account_type, $3, 1)
			ON CONFLICT (code) DO UPDATE SET type = EXCLUDED.type
			RETURNING id
		`, code, kind, licenses).Scan(&id)
		if err != nil {
			t.Fatalf("insert test account %q: %v", code, err)
		}
		return id
	}
	income = upsert("TEST-LICENSES-INCOME", "income", true)
	return upsert("TEST-LICENSES-CASH", "asset", false), income
}

// FederationAccount makes sure the expense account that records the payments to the federation
// exists (federation_fees) and returns its id. Calling it again in the same transaction finds it.
func FederationAccount(t *testing.T, tx pgx.Tx) int64 {
	t.Helper()
	var id int64
	lockSharedAccounts(t, tx)
	err := tx.QueryRow(context.Background(), `
		INSERT INTO accounts (name, code, type, federation_fees, position)
		VALUES ('TEST-FEDERATION', 'TEST-FEDERATION', 'expense', true, 1)
		ON CONFLICT (code) DO UPDATE SET type = EXCLUDED.type
		RETURNING id
	`).Scan(&id)
	if err != nil {
		t.Fatalf("insert the federation account: %v", err)
	}
	return id
}

// RoleID looks up a system role's id by name (they're seeded by migration
// 00003: "admin", "board", "member", "former_member").
func RoleID(t *testing.T, tx pgx.Tx, name string) int64 {
	t.Helper()
	var id int64
	err := tx.QueryRow(context.Background(), `SELECT id FROM roles WHERE name = $1`, name).Scan(&id)
	if err != nil {
		t.Fatalf("look up role %q: %v", name, err)
	}
	return id
}

// LicenseTypeID looks up a catalog license type's id by name (seeded by
// migration 00007: "A BASICA", "B1 PLUS", "Otra", etc).
func LicenseTypeID(t *testing.T, tx pgx.Tx, name string) int64 {
	t.Helper()
	var id int64
	err := tx.QueryRow(context.Background(), `SELECT id FROM license_types WHERE name = $1`, name).Scan(&id)
	if err != nil {
		t.Fatalf("look up license type %q: %v", name, err)
	}
	return id
}

// MaterialTypeID looks up a type of material's id by name: the fixed "Cuerda" and "Saca", or one
// of the general ones seeded by migration 00006_inventory.sql ("Mosquetones", "Spits", "Placas",
// "Maillones", "Iluminación").
func MaterialTypeID(t *testing.T, tx pgx.Tx, name string) int64 {
	t.Helper()
	var id int64
	err := tx.QueryRow(context.Background(), `SELECT id FROM material_types WHERE name = $1`, name).Scan(&id)
	if err != nil {
		t.Fatalf("look up material type %q: %v", name, err)
	}
	return id
}

// DuesAccounts makes sure an income account that accepts dues (allows_dues) exists and returns the
// id of an asset account to pay into with it. Calling it again in the same transaction finds them.
func DuesAccounts(t *testing.T, tx pgx.Tx) (cash, income int64) {
	t.Helper()
	upsert := func(code, kind string, dues bool) int64 {
		var id int64
		lockSharedAccounts(t, tx)
		err := tx.QueryRow(context.Background(), `
			INSERT INTO accounts (name, code, type, allows_dues, position)
			VALUES ($1, $1, $2::account_type, $3, 1)
			ON CONFLICT (code) DO UPDATE SET type = EXCLUDED.type
			RETURNING id
		`, code, kind, dues).Scan(&id)
		if err != nil {
			t.Fatalf("insert test account %q: %v", code, err)
		}
		return id
	}
	income = upsert("TEST-DUES-INCOME", "income", true)
	return upsert("TEST-DUES-CASH", "asset", false), income
}
