package users_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/licenses"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/platform/db"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/roles"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/testutil"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/users"
)

func newUsersService(t *testing.T) (*users.Service, *roles.Service) {
	svc, roleSvc, _, _, _ := newUsersServiceWithMemberships(t)
	return svc, roleSvc
}

// newUsersServiceWithMemberships also returns the memberships.Service and
// licenses.Service built on the same transaction, for tests that need to
// start a membership period or issue a license and see it reflected
// through users.Service.
func newUsersServiceWithMemberships(t *testing.T) (*users.Service, *roles.Service, *memberships.Service, *licenses.Service, pgx.Tx) {
	tx := testutil.NewTx(t)
	rolesService := roles.NewService(roles.NewRepository(tx))
	membershipsService := memberships.NewService(memberships.NewRepository(tx))
	licensesService := licenses.NewService(licenses.NewRepository(tx), membershipsService)
	svc := users.NewService(users.NewRepository(tx), rolesService, membershipsService, licensesService)
	membershipsService.SetNumberAssigner(svc)
	return svc, rolesService, membershipsService, licensesService, tx
}

// "member" used to be the default role assigned at creation; now it's
// computed from membership history instead (see the roles package doc
// comment), so a brand-new person — who doesn't have one yet — starts
// with no roles at all unless some are explicitly given.
func TestServiceCreateWithNoRolesGrantsNothing(t *testing.T) {
	svc, _ := newUsersService(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(u.Roles) != 0 {
		t.Errorf("expected no roles for a brand-new person, got %v", u.Roles)
	}
}

func TestServiceCreateRejectsAutomaticRoleInRoleNames(t *testing.T) {
	svc, _ := newUsersService(t)
	ctx := context.Background()

	_, err := svc.Create(ctx, users.CreateInput{
		FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t)), RoleNames: []string{"member"},
	})
	if !errors.Is(err, roles.ErrAutomaticRole) {
		t.Errorf("expected roles.ErrAutomaticRole, got %v", err)
	}
}

func TestServiceCreateWithExplicitRoles(t *testing.T) {
	svc, _ := newUsersService(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{
		FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t)), RoleNames: []string{"material"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(u.Roles) != 1 || u.Roles[0] != "material" {
		t.Errorf("expected role [material], got %v", u.Roles)
	}
}

func TestServiceCreateWithUnknownRoleFailsButKeepsThePerson(t *testing.T) {
	svc, _ := newUsersService(t)
	ctx := context.Background()
	email := testutil.UniqueEmail(t)

	_, err := svc.Create(ctx, users.CreateInput{
		FirstName: "A", LastName: "B", Email: strPtr(email), RoleNames: []string{"does-not-exist"},
	})
	if !errors.Is(err, roles.ErrNotFound) {
		t.Fatalf("expected roles.ErrNotFound, got %v", err)
	}

	found, err := svc.Get(ctx, mustID(t, svc, email))
	if err != nil {
		t.Fatalf("expected the person record to still exist despite the role assignment failing: %v", err)
	}
	if len(found.Roles) != 0 {
		t.Errorf("expected no roles assigned, got %v", found.Roles)
	}
}

func TestServiceReportsLatestMembershipDates(t *testing.T) {
	svc, _, membershipsService, _, _ := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if u.MembershipStartDate != nil || u.MembershipEndDate != nil {
		t.Errorf("expected a brand-new person to have no membership dates, got start=%v end=%v", u.MembershipStartDate, u.MembershipEndDate)
	}

	startDate, err := time.Parse("2006-01-02", "2020-01-01")
	if err != nil {
		t.Fatalf("parse start date: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: u.ID, StartDate: startDate}); err != nil {
		t.Fatalf("start membership: %v", err)
	}

	current, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if current.MembershipStartDate == nil || !current.MembershipStartDate.Equal(startDate) {
		t.Errorf("expected membership_start_date %v, got %v", startDate, current.MembershipStartDate)
	}
	if current.MembershipEndDate != nil {
		t.Errorf("expected a still-active membership to have no end date, got %v", current.MembershipEndDate)
	}
}

// Someone who left the club and rejoined has two membership periods.
// Their reported alta must be the first period's start — when they
// originally joined — not the second period's, even though the second
// period is the "latest" one and does supply the baja/still-active
// status.
func TestServiceReportsFirstAltaAcrossMultipleMembershipPeriods(t *testing.T) {
	svc, _, membershipsService, _, _ := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	firstStart, _ := time.Parse("2006-01-02", "2015-01-01")
	firstEnd, _ := time.Parse("2006-01-02", "2016-01-01")
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: u.ID, StartDate: firstStart}); err != nil {
		t.Fatalf("create first period: %v", err)
	}
	firstPeriods, err := membershipsService.ListByUser(ctx, u.ID)
	if err != nil || len(firstPeriods) == 0 {
		t.Fatalf("list by user: %v", err)
	}
	if _, err := membershipsService.Update(ctx, firstPeriods[0].ID, memberships.UpdateInput{StartDate: firstStart, EndDate: &firstEnd}); err != nil {
		t.Fatalf("end first period: %v", err)
	}

	secondStart, _ := time.Parse("2006-01-02", "2020-01-01")
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: u.ID, StartDate: secondStart}); err != nil {
		t.Fatalf("create second period: %v", err)
	}

	current, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if current.MembershipStartDate == nil || !current.MembershipStartDate.Equal(firstStart) {
		t.Errorf("expected membership_start_date %v (the first alta), got %v", firstStart, current.MembershipStartDate)
	}
	if current.MembershipEndDate != nil {
		t.Errorf("expected the currently-open second period to report no end date, got %v", current.MembershipEndDate)
	}
}

func TestServiceReportsOnLeave(t *testing.T) {
	svc, _, membershipsService, _, _ := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	startDate, err := time.Parse("2006-01-02", "2020-01-01")
	if err != nil {
		t.Fatalf("parse start date: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: u.ID, StartDate: startDate}); err != nil {
		t.Fatalf("start membership: %v", err)
	}

	active, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if active.OnLeave {
		t.Error("expected an active member with no leave to report on_leave=false")
	}

	yesterday, err := time.Parse("2006-01-02", time.Now().AddDate(0, 0, -1).Format("2006-01-02"))
	if err != nil {
		t.Fatalf("parse yesterday: %v", err)
	}
	tomorrow, err := time.Parse("2006-01-02", time.Now().AddDate(0, 0, 1).Format("2006-01-02"))
	if err != nil {
		t.Fatalf("parse tomorrow: %v", err)
	}
	if _, err := membershipsService.CreateLeave(ctx, memberships.CreateLeaveInput{
		UserID: u.ID, StartDate: yesterday, EndDate: &tomorrow,
	}); err != nil {
		t.Fatalf("create leave: %v", err)
	}

	onLeave, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !onLeave.OnLeave {
		t.Error("expected a member currently within a leave window to report on_leave=true")
	}
}

func TestServiceAssignsMembershipNumberOnFirstAltaAndKeepsItOnRejoin(t *testing.T) {
	svc, _, membershipsService, _, _ := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	first, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "One", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	if first.MembershipNumber != nil {
		t.Errorf("expected a brand-new person with no alta to have no membership number, got %v", *first.MembershipNumber)
	}

	startDate, err := time.Parse("2006-01-02", "2020-01-01")
	if err != nil {
		t.Fatalf("parse start date: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: first.ID, StartDate: startDate}); err != nil {
		t.Fatalf("start membership: %v", err)
	}
	withNumber, err := svc.Get(ctx, first.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if withNumber.MembershipNumber == nil {
		t.Fatal("expected a membership number to be assigned on first alta")
	}
	firstNumber := *withNumber.MembershipNumber

	// A second person's first alta gets the next number.
	second, err := svc.Create(ctx, users.CreateInput{FirstName: "B", LastName: "Two", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	secondStart, err := time.Parse("2006-01-02", "2020-02-01")
	if err != nil {
		t.Fatalf("parse second start date: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: second.ID, StartDate: secondStart}); err != nil {
		t.Fatalf("start second membership: %v", err)
	}
	secondWithNumber, err := svc.Get(ctx, second.ID)
	if err != nil {
		t.Fatalf("get second: %v", err)
	}
	if secondWithNumber.MembershipNumber == nil || *secondWithNumber.MembershipNumber != firstNumber+1 {
		t.Errorf("expected membership number %d, got %v", firstNumber+1, secondWithNumber.MembershipNumber)
	}

	// Ending the first person's period and rejoining later must keep
	// their original number, not assign a new one.
	endDate, err := time.Parse("2006-01-02", "2020-06-01")
	if err != nil {
		t.Fatalf("parse end date: %v", err)
	}
	periods, err := membershipsService.ListByUser(ctx, first.ID)
	if err != nil || len(periods) == 0 {
		t.Fatalf("list by user: %v", err)
	}
	latest := periods[0]
	if _, err := membershipsService.Update(ctx, latest.ID, memberships.UpdateInput{StartDate: latest.StartDate, EndDate: &endDate}); err != nil {
		t.Fatalf("end membership: %v", err)
	}
	rejoinDate, err := time.Parse("2006-01-02", "2021-01-01")
	if err != nil {
		t.Fatalf("parse rejoin date: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: first.ID, StartDate: rejoinDate}); err != nil {
		t.Fatalf("rejoin: %v", err)
	}
	rejoined, err := svc.Get(ctx, first.ID)
	if err != nil {
		t.Fatalf("get rejoined: %v", err)
	}
	if rejoined.MembershipNumber == nil || *rejoined.MembershipNumber != firstNumber {
		t.Errorf("expected rejoining to keep membership number %d, got %v", firstNumber, rejoined.MembershipNumber)
	}
	// The reported alta is the very first one, not this rejoin.
	if rejoined.MembershipStartDate == nil || !rejoined.MembershipStartDate.Equal(startDate) {
		t.Errorf("expected membership_start_date to stay %v (the original alta), got %v", startDate, rejoined.MembershipStartDate)
	}
	if rejoined.MembershipEndDate != nil {
		t.Errorf("expected the rejoined (current) period to report no end date, got %v", rejoined.MembershipEndDate)
	}
}

func TestServiceReportsLatestLicense(t *testing.T) {
	svc, _, membershipsService, licensesService, tx := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if u.LicenseType != nil {
		t.Errorf("expected a brand-new person to have no license, got type %v", u.LicenseType)
	}

	startDate, err := time.Parse("2006-01-02", "2020-01-01")
	if err != nil {
		t.Fatalf("parse start date: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: u.ID, StartDate: startDate}); err != nil {
		t.Fatalf("start membership: %v", err)
	}
	thisYear := time.Now().Year()
	issuedDate := time.Date(thisYear, 3, 1, 0, 0, 0, 0, time.UTC)
	licenseTypeID := testutil.LicenseTypeID(t, tx, "B1 PLUS")
	if _, err := licensesService.Create(ctx, licenses.CreateInput{
		UserID: u.ID, LicenseTypeID: licenseTypeID, IssuedDate: issuedDate,
		Year: issuedDate.Year(), TransactionID: new(testutil.InsertTransaction(t, tx)),
	}); err != nil {
		t.Fatalf("create license: %v", err)
	}

	current, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if current.LicenseType == nil || *current.LicenseType != "B1 PLUS" {
		t.Errorf("expected license_type %q, got %v", "B1 PLUS", current.LicenseType)
	}
	if current.LicenseIssuedDate == nil || !current.LicenseIssuedDate.Equal(issuedDate) {
		t.Errorf("expected license_issued_date %v, got %v", issuedDate, current.LicenseIssuedDate)
	}
	if current.LicenseYear == nil || *current.LicenseYear != thisYear {
		t.Errorf("expected license_year %d, got %v", thisYear, current.LicenseYear)
	}
}

// Only the license for the current year is reported: an older one says
// nothing about today, and one bought in December for next year must not
// hide the one that covers this year.
func TestServiceReportsOnlyTheCurrentYearsLicense(t *testing.T) {
	svc, _, membershipsService, licensesService, tx := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: u.ID, StartDate: time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("start membership: %v", err)
	}
	thisYear := time.Now().Year()
	addLicense := func(typeName string, year int, issued time.Time) {
		t.Helper()
		if _, err := licensesService.Create(ctx, licenses.CreateInput{
			UserID: u.ID, LicenseTypeID: testutil.LicenseTypeID(t, tx, typeName), IssuedDate: issued,
			Year: year, TransactionID: new(testutil.InsertTransaction(t, tx)),
		}); err != nil {
			t.Fatalf("create %s license for %d: %v", typeName, year, err)
		}
	}

	addLicense("A BASICA", thisYear-1, time.Date(thisYear-1, 2, 1, 0, 0, 0, 0, time.UTC))
	got, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.LicenseType != nil || got.LicenseYear != nil || got.LicenseIssuedDate != nil {
		t.Errorf("expected last year's license not to be reported, got %v / %v", got.LicenseType, got.LicenseYear)
	}

	// Issued later than this year's, but for next year.
	addLicense("B1 PLUS", thisYear, time.Date(thisYear, 1, 10, 0, 0, 0, 0, time.UTC))
	addLicense("A BASICA", thisYear+1, time.Date(thisYear, 12, 20, 0, 0, 0, 0, time.UTC))
	got, err = svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.LicenseType == nil || *got.LicenseType != "B1 PLUS" || got.LicenseYear == nil || *got.LicenseYear != thisYear {
		t.Errorf("expected this year's B1 PLUS license, got %v / %v", got.LicenseType, got.LicenseYear)
	}
}

func TestServiceReportsLatestDue(t *testing.T) {
	svc, _, membershipsService, _, tx := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	u, err := svc.Create(ctx, users.CreateInput{FirstName: "A", LastName: "B", Email: strPtr(testutil.UniqueEmail(t))})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if u.LastDueYear != nil || u.LastDuePaidAt != nil {
		t.Errorf("expected no due on a brand-new person, got %v / %v", u.LastDueYear, u.LastDuePaidAt)
	}

	paid2025 := time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	paid2026 := time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)
	for _, due := range []struct {
		year int
		paid time.Time
	}{{2026, paid2026}, {2025, paid2025}} { // newest first on purpose: the latest year wins, not the last one recorded
		if _, err := membershipsService.RecordDue(ctx, u.ID, due.year, testutil.InsertTransactionAt(t, tx, due.paid), due.paid); err != nil {
			t.Fatalf("record due %d: %v", due.year, err)
		}
	}

	current, err := svc.Get(ctx, u.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if current.LastDueYear == nil || *current.LastDueYear != 2026 {
		t.Errorf("expected last_due_year 2026, got %v", current.LastDueYear)
	}
	if current.LastDuePaidAt == nil || !current.LastDuePaidAt.Equal(paid2026) {
		t.Errorf("expected last_due_paid_at %v, got %v", paid2026, current.LastDuePaidAt)
	}
}

func TestServiceDeleteBlocksTheLastAdmin(t *testing.T) {
	svc, _ := newUsersService(t)
	ctx := context.Background()

	admin, err := svc.Create(ctx, users.CreateInput{
		FirstName: "Solo", LastName: "Admin", Email: strPtr(testutil.UniqueEmail(t)), RoleNames: []string{"admin"},
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}

	if err := svc.Delete(ctx, admin.ID); !errors.Is(err, roles.ErrLastAdmin) {
		t.Errorf("expected roles.ErrLastAdmin, got %v", err)
	}
}

// Nothing goes with a person but their sessions: a role they hold has to be taken off first.
func TestServiceDeleteRefusesAPersonWhoStillHoldsARole(t *testing.T) {
	svc, roleSvc, _, _, tx := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	first, err := svc.Create(ctx, users.CreateInput{
		FirstName: "First", LastName: "Admin", Email: strPtr(testutil.UniqueEmail(t)), RoleNames: []string{"admin"},
	})
	if err != nil {
		t.Fatalf("create first admin: %v", err)
	}
	second, err := svc.Create(ctx, users.CreateInput{
		FirstName: "Second", LastName: "Admin", Email: strPtr(testutil.UniqueEmail(t)), RoleNames: []string{"admin"},
	})
	if err != nil {
		t.Fatalf("create second admin: %v", err)
	}

	if err := svc.Delete(ctx, first.ID); !errors.Is(err, users.ErrHasReferences) {
		t.Errorf("expected ErrHasReferences while the person holds a role, got %v", err)
	}
	if err := roleSvc.Remove(ctx, second.ID, first.ID, testutil.RoleID(t, tx, "admin")); err != nil {
		t.Fatalf("take the role off: %v", err)
	}
	if err := svc.Delete(ctx, first.ID); err != nil {
		t.Errorf("expected deletion to succeed once the role is off and another admin remains, got %v", err)
	}
}

// mustID re-fetches by email since Create didn't return an id when it
// failed partway through.
func mustID(t *testing.T, svc *users.Service, email string) int64 {
	t.Helper()
	list, err := svc.List(context.Background(), false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, u := range list {
		if u.Email != nil && *u.Email == email {
			return u.ID
		}
	}
	t.Fatalf("no user found with email %q", email)
	return 0
}

// countingPGX counts what reaches the database, to check how many queries a
// listing needs.
type countingPGX struct {
	db.PGX
	queries *int
}

func (c countingPGX) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	*c.queries++
	return c.PGX.Exec(ctx, sql, args...)
}

func (c countingPGX) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	*c.queries++
	return c.PGX.Query(ctx, sql, args...)
}

func (c countingPGX) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	*c.queries++
	return c.PGX.QueryRow(ctx, sql, args...)
}

// The whole listing is enriched with a handful of queries however many people
// there are (it used to be five per person), and says about everybody exactly
// what asking about them one by one says.
func TestListEnrichesEverybodyAsOneByOneWithAFewQueries(t *testing.T) {
	tx := testutil.NewTx(t)
	var queries int
	pool := countingPGX{PGX: tx, queries: &queries}
	rolesService := roles.NewService(roles.NewRepository(pool))
	membershipsService := memberships.NewService(memberships.NewRepository(pool))
	licensesService := licenses.NewService(licenses.NewRepository(pool), membershipsService)
	svc := users.NewService(users.NewRepository(pool), rolesService, membershipsService, licensesService)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	now := time.Now()
	year := now.Year()
	day := func(offset int) time.Time { return now.AddDate(0, 0, offset) }
	person := func(string) int64 {
		return testutil.InsertUser(t, tx, "").ID
	}

	// A mix of situations, each twice so the batch handles several at once.
	for i := 0; i < 2; i++ {
		current := person("current")
		exec(`INSERT INTO memberships (user_id, start_date) VALUES ($1, $2)`, current, day(-900))
		exec(`INSERT INTO membership_leaves (user_id, start_date, end_date) VALUES ($1, $2, $3)`, current, day(-5), day(5))
		exec(`INSERT INTO licenses (user_id, license_type_id, issued_date, year, processed_on) VALUES ($1, $2, $3, $4, $3)`, current, testutil.LicenseTypeID(t, tx, "A BASICA"), day(-100), year)
		exec(`INSERT INTO licenses (user_id, license_type_id, issued_date, year, processed_on) VALUES ($1, $2, $3, $4, $3)`, current, testutil.LicenseTypeID(t, tx, "A BASICA"), day(-10), year) // newest wins
		txn := testutil.InsertTransaction(t, tx)
		exec(`INSERT INTO membership_dues (user_id, year, transaction_id) VALUES ($1, $2, $3), ($1, $4, $3)`, current, year, txn, year-1)

		returned := person("rejoined")
		exec(`INSERT INTO memberships (user_id, start_date, end_date) VALUES ($1, $2, $3)`, returned, day(-2000), day(-1500))
		exec(`INSERT INTO memberships (user_id, start_date) VALUES ($1, $2)`, returned, day(-100))

		former := person("former")
		exec(`INSERT INTO memberships (user_id, start_date, end_date) VALUES ($1, $2, $3)`, former, day(-900), day(-30))
		exec(`INSERT INTO licenses (user_id, license_type_id, issued_date, year, processed_on) VALUES ($1, $2, $3, $4, $3)`, former, testutil.LicenseTypeID(t, tx, "A BASICA"), day(-400), year-1) // not this year's

		board := person("board")
		// A secretary is one person at a time, so the second of the two is a vocal.
		position := []string{"secretary", "member_at_large"}[i]
		exec(`INSERT INTO board_members (user_id, position, start_date) VALUES ($1, $2, $3)`, board, position, day(-60))

		admin := person("admin")
		exec(`INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, admin, testutil.RoleID(t, tx, "admin"))

		person("nothing")
	}

	queries = 0
	list, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 12 {
		t.Fatalf("expected the twelve people, got %d", len(list))
	}
	t.Logf("listing %d people took %d queries", len(list), queries)
	if queries > 8 {
		t.Errorf("listing %d people took %d queries; it should take a handful whoever many there are", len(list), queries)
	}

	for _, u := range list {
		wantRoles, err := rolesService.ListNamesForUser(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(u.Roles, ",") != strings.Join(wantRoles, ",") {
			t.Errorf("%s: roles %v, one by one %v", u.Login, u.Roles, wantRoles)
		}
		periods, err := membershipsService.ListByUser(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (len(periods) > 0) != (u.MembershipStartDate != nil) {
			t.Errorf("%s: membership start %v with %d periods", u.Login, u.MembershipStartDate, len(periods))
		}
		wantLeave := false
		if len(periods) > 0 {
			if !u.MembershipStartDate.Equal(periods[len(periods)-1].StartDate) {
				t.Errorf("%s: start %v, expected %v", u.Login, u.MembershipStartDate, periods[len(periods)-1].StartDate)
			}
			if (periods[0].EndDate == nil) != (u.MembershipEndDate == nil) {
				t.Errorf("%s: end date %v, latest period's %v", u.Login, u.MembershipEndDate, periods[0].EndDate)
			}
			if periods[0].EndDate == nil {
				wantLeave, err = membershipsService.IsOnLeave(ctx, u.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if u.OnLeave != wantLeave {
			t.Errorf("%s: on leave %v, one by one %v", u.Login, u.OnLeave, wantLeave)
		}
		license, err := licensesService.CurrentByUser(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (license != nil) != (u.LicenseType != nil) || (license != nil && (*u.LicenseType != license.Type || *u.LicenseYear != license.Year || !u.LicenseIssuedDate.Equal(license.IssuedDate))) {
			t.Errorf("%s: license %v/%v/%v, one by one %+v", u.Login, u.LicenseType, u.LicenseYear, u.LicenseIssuedDate, license)
		}
		due, err := membershipsService.LatestDue(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (due != nil) != (u.LastDueYear != nil) || (due != nil && (*u.LastDueYear != due.Year || u.LastDuePaidAt == nil || !u.LastDuePaidAt.Equal(*due.PaidAt))) {
			t.Errorf("%s: last due %v, one by one %+v", u.Login, u.LastDueYear, due)
		}
	}
}

// A person goes with their sessions and sign-in links, which are ephemeral, but with nothing else:
// a membership (any record) makes the delete refuse, and leaves the sessions alone.
func TestServiceDeleteTakesSessionsButRefusesAPersonWithHistory(t *testing.T) {
	svc, _, membershipsService, _, tx := newUsersServiceWithMemberships(t)
	ctx := context.Background()

	create := func(name string) users.User {
		u, err := svc.Create(ctx, users.CreateInput{FirstName: name, LastName: "Test", Email: strPtr(testutil.UniqueEmail(t))})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	withLink := func(u users.User) {
		if _, err := tx.Exec(ctx, `
			INSERT INTO magic_link_tokens (user_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`,
			u.ID, testutil.UniqueEmail(t)); err != nil {
			t.Fatalf("sign-in link: %v", err)
		}
	}
	links := func(u users.User) (n int) {
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM magic_link_tokens WHERE user_id = $1`, u.ID).Scan(&n)
		return n
	}

	plain := create("Plain")
	withLink(plain)
	if err := svc.Delete(ctx, plain.ID); err != nil {
		t.Fatalf("a person with only a sign-in link: %v", err)
	}
	if links(plain) != 0 {
		t.Error("expected the sign-in link to go with the person")
	}

	member := create("Member")
	withLink(member)
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: member.ID, StartDate: time.Now().AddDate(-1, 0, 0)}); err != nil {
		t.Fatalf("membership: %v", err)
	}
	if err := svc.Delete(ctx, member.ID); !errors.Is(err, users.ErrHasReferences) {
		t.Fatalf("expected ErrHasReferences for a person with a membership, got %v", err)
	}
	if links(member) != 1 {
		t.Error("expected a refused delete to leave the sign-in link")
	}
}
