package licenses_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/licenses"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/testutil"
)

func price(v float64) *float64 { return &v }

type mgmt struct {
	svc    *licenses.Service
	tx     pgx.Tx
	person testutil.TestUser
	cash   int64 // the asset account the licenses are paid into
}

// newMgmt makes a service and a person who is a member and has paid the dues of 2025 to 2027
// (they are up to date), with the club
// processing A BASICA (30 €), B PLUS (80 €) and B BASICA (50 €) in 2026 (5 € less in 2025).
func newMgmt(t *testing.T) mgmt {
	t.Helper()
	tx := testutil.NewTx(t)
	membershipsService := memberships.NewService(memberships.NewRepository(tx))
	svc := licenses.NewService(licenses.NewRepository(tx), membershipsService)
	person := testutil.InsertUser(t, tx, "")
	ctx := context.Background()
	if _, err := membershipsService.Create(ctx, memberships.CreateInput{UserID: person.ID, StartDate: date("2020-01-01")}); err != nil {
		t.Fatalf("create membership: %v", err)
	}
	for _, year := range []int{2025, 2026, 2027} {
		if _, err := memberships.NewRepository(tx).CreateDue(ctx, memberships.CreateDueInput{UserID: person.ID, Year: year, TransactionID: testutil.InsertTransactionOn(t, tx, true, false)}); err != nil {
			t.Fatalf("create due %d: %v", year, err)
		}
	}
	cash, _ := testutil.LicenseAccounts(t, tx)
	for name, p := range map[string]float64{"A BASICA": 30, "B PLUS": 80, "B BASICA": 50} {
		lt, err := svc.GetType(ctx, testutil.LicenseTypeID(t, tx, name))
		if err != nil {
			t.Fatalf("get type %s: %v", name, err)
		}
		if _, err := svc.UpdateType(ctx, lt.ID, licenses.UpdateTypeInput{MinAge: lt.MinAge, MaxAge: lt.MaxAge, ExtendableFrom: lt.ExtendableFrom}); err != nil {
			t.Fatalf("update type %s: %v", name, err)
		}
		for _, year := range []int{2025, 2026} {
			if _, err := svc.SetPrice(ctx, lt.ID, year, price(p+float64(year-2026)*5)); err != nil {
				t.Fatalf("price %s %d: %v", name, year, err)
			}
		}
	}
	return mgmt{svc: svc, tx: tx, person: person, cash: cash}
}

// clubTypes are the types newMgmt makes the club process, which are entered with their payment.
var clubTypes = []string{"A BASICA", "B PLUS", "B BASICA"}

// request enters a license for 2026, paying it into the cash account if the club processes the type.
func (m mgmt) request(t *testing.T, typeName string, extends *int64) (licenses.License, error) {
	t.Helper()
	in := licenses.CreateInput{
		UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, typeName),
		Year: 2026, ExtendsLicenseID: extends,
	}
	if slices.Contains(clubTypes, typeName) {
		in.Payment = &licenses.RecordPaymentInput{AccountID: m.cash}
	}
	return m.svc.Create(context.Background(), in)
}

// unpaidRequest is a license of the club whose payment has been taken back: the state of the ones
// that were requested before the club began to take them paid.
func (m mgmt) unpaidRequest(t *testing.T, typeName string) licenses.License {
	t.Helper()
	l, err := m.request(t, typeName, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l, err = m.svc.SetPayment(context.Background(), l.ID, nil); err != nil {
		t.Fatal(err)
	}
	return l
}

func (m mgmt) processed(t *testing.T, id int64) {
	t.Helper()
	d := date("2026-02-10")
	if _, err := m.svc.SetProgress(context.Background(), id, &d, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
}

func TestSeededExtensionsGoToALargerZoneOrCoverageWithinTheSameAgeBand(t *testing.T) {
	m := newMgmt(t)
	types, err := m.svc.ListTypes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]licenses.LicenseType{}
	names := map[int64]string{}
	for _, lt := range types {
		by[lt.Name] = lt
		names[lt.ID] = lt.Name
	}
	var from []string
	for _, id := range by["B PLUS"].ExtendableFrom {
		from = append(from, names[id])
	}
	slices.Sort(from)
	if want := []string{"A BASICA", "A PLUS", "B BASICA"}; !slices.Equal(from, want) {
		t.Errorf("B PLUS extends %v, want %v", from, want)
	}
	if n := len(by["A BASICA"].ExtendableFrom); n != 0 {
		t.Errorf("nothing extends into A BASICA, got %d", n)
	}
	if n := len(by["B1 PLUS Infantil"].ExtendableFrom); n != 5 {
		t.Errorf("B1 PLUS Infantil should come from 5 infantil types, got %d", n)
	}
	if n := len(by["ZERO"].ExtendableFrom); n != 0 {
		t.Errorf("ZERO is not in any extension, got %d", n)
	}
}

func TestALicenseOfTheClubIsEnteredPaidWithTheTypesPriceAndPendingProcessing(t *testing.T) {
	m := newMgmt(t)
	l, err := m.request(t, "A BASICA", nil)
	if err != nil {
		t.Fatal(err)
	}
	if l.Price == nil || *l.Price != 30 || !l.Paid || l.TransactionID == nil || l.ProcessedOn != nil || l.DeliveredOn != nil {
		t.Errorf("unexpected license: price=%v paid=%v processed=%v delivered=%v", l.Price, l.Paid, l.ProcessedOn, l.DeliveredOn)
	}
	// Paid but not processed yet: not federated.
	cur, err := m.svc.CurrentByUser(context.Background(), m.person.ID)
	if err != nil || cur != nil {
		t.Errorf("expected nobody federated by a license still to process, got %v, %v", cur, err)
	}
}

func TestALicenseOfTheClubNeedsItsPaymentAndTheAnnualDue(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	in := licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "A BASICA"),
		Year: 2026}
	if _, err := m.svc.Create(ctx, in); !errors.Is(err, licenses.ErrPaymentRequired) {
		t.Errorf("without a payment: expected ErrPaymentRequired, got %v", err)
	}
	// A payment that cannot be recorded leaves no license behind.
	in.Payment = &licenses.RecordPaymentInput{AccountID: 999999999}
	if _, err := m.svc.Create(ctx, in); !errors.Is(err, licenses.ErrUnknownAccount) {
		t.Errorf("expected ErrUnknownAccount, got %v", err)
	}
	if list, _ := m.svc.ListByUser(ctx, m.person.ID); len(list) != 0 {
		t.Errorf("a failed payment must not leave the license: %+v", list)
	}
	// A payment for a license that costs nothing makes no sense.
	free := licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "FAE (Andaluza)"),
		Year: 2026, Payment: &licenses.RecordPaymentInput{AccountID: m.cash}}
	if _, err := m.svc.Create(ctx, free); !errors.Is(err, licenses.ErrNothingToPay) {
		t.Errorf("expected ErrNothingToPay, got %v", err)
	}
	// Nor is it taken from somebody who has not paid the annual due of the year.
	in.Payment = &licenses.RecordPaymentInput{AccountID: m.cash}
	in.Year = 2024
	if _, err := m.svc.SetPrice(ctx, in.LicenseTypeID, 2024, price(25)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.Create(ctx, in); !errors.Is(err, licenses.ErrDueNotPaid) {
		t.Errorf("expected ErrDueNotPaid, got %v", err)
	}
	// The ones of other federations are only recorded, due or not.
	free.Payment, free.Year = nil, 2024
	if _, err := m.svc.Create(ctx, free); err != nil {
		t.Errorf("a license of another federation needs no due: %v", err)
	}
}

func TestALicenseCannotBeProcessedBeforeItIsPaid(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	l := m.unpaidRequest(t, "A BASICA")
	day := date("2026-03-01")
	if _, err := m.svc.SetProgress(ctx, l.ID, &day, nil); !errors.Is(err, licenses.ErrNotPaid) {
		t.Errorf("expected ErrNotPaid, got %v", err)
	}
	if _, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: m.cash}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.svc.SetProgress(ctx, l.ID, &day, nil); err != nil || got.ProcessedOn == nil {
		t.Errorf("once paid it can be processed: %v, %+v", err, got)
	}
}

func TestALicenseTheClubDoesNotProcessIsRecordedAsDone(t *testing.T) {
	m := newMgmt(t)
	l, err := m.request(t, "FAE (Andaluza)", nil)
	if err != nil {
		t.Fatal(err)
	}
	if l.Price != nil || l.ProcessedOn == nil || l.DeliveredOn != nil || l.ClubProcessed {
		t.Errorf("expected no price, processed (obtained) and not delivered, got %+v", l)
	}
	// It has no delivery, so none can be recorded for it, when entering it or later.
	day := date("2026-03-01")
	if _, err := m.svc.SetProgress(context.Background(), l.ID, &day, &day); !errors.Is(err, licenses.ErrNotDeliverable) {
		t.Errorf("expected ErrNotDeliverable, got %v", err)
	}
	if _, err := m.svc.Create(context.Background(), licenses.CreateInput{
		UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "FERM (Murciana)"),
		Year: 2026, DeliveredOn: &day}); !errors.Is(err, licenses.ErrNotDeliverable) {
		t.Errorf("expected ErrNotDeliverable when entering it, got %v", err)
	}
	if got, err := m.svc.SetProgress(context.Background(), l.ID, &day, nil); err != nil || got.ProcessedOn == nil || !got.ProcessedOn.Equal(day) {
		t.Errorf("its one date can be corrected: %v, %+v", err, got)
	}
	if _, err := m.svc.Create(context.Background(), licenses.CreateInput{
		UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "FERM (Murciana)"),
		Year: 2025, Price: price(5)}); !errors.Is(err, licenses.ErrPriceNotAllowed) {
		t.Errorf("expected ErrPriceNotAllowed, got %v", err)
	}
}

func TestASecondLicenseInTheYearMustBeAnExtension(t *testing.T) {
	m := newMgmt(t)
	if _, err := m.request(t, "A BASICA", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.request(t, "B PLUS", nil); !errors.Is(err, licenses.ErrLicenseInYear) {
		t.Errorf("expected ErrLicenseInYear, got %v", err)
	}
}

func TestOnlyTheClubsLicensesAreLimitedToOneAYear(t *testing.T) {
	m := newMgmt(t)
	// Licenses the club does not process: any number in a year, with or without the club's.
	for _, name := range []string{"FAE (Andaluza)", "FERM (Murciana)", "A PLUS", "Otra"} {
		in := licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, name),
			Year: 2026}
		if name == "Otra" {
			in.OtherDetail = new("Federación X")
		}
		if _, err := m.svc.Create(context.Background(), in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The club's own is still the first of them, and then there can be no other.
	base, err := m.request(t, "A BASICA", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.request(t, "B BASICA", nil); !errors.Is(err, licenses.ErrLicenseInYear) {
		t.Errorf("expected ErrLicenseInYear, got %v", err)
	}
	m.processed(t, base.ID)
	// A license of the others is neither extended nor extending one.
	other, err := m.svc.ListByUser(context.Background(), m.person.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range other {
		if l.ID != base.ID {
			if _, err := m.request(t, "B BASICA", &l.ID); !errors.Is(err, licenses.ErrInvalidExtension) {
				t.Errorf("extending %q: expected ErrInvalidExtension, got %v", l.Type, err)
			}
			break
		}
	}
	if _, err := m.svc.Create(context.Background(), licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "ASEDEB"),
		Year: 2026, ExtendsLicenseID: &base.ID}); !errors.Is(err, licenses.ErrNotAnExtension) {
		t.Errorf("a license the club does not process is no extension, got %v", err)
	}
}

func TestAnExtensionCostsTheDifferenceAndFollowsTheRules(t *testing.T) {
	m := newMgmt(t)
	base, err := m.request(t, "A BASICA", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.request(t, "B PLUS", &base.ID); !errors.Is(err, licenses.ErrExtendedNotProcessed) {
		t.Errorf("a pending license cannot be extended, got %v", err)
	}
	m.processed(t, base.ID)
	if _, err := m.request(t, "FAE (Andaluza)", &base.ID); !errors.Is(err, licenses.ErrNotAnExtension) {
		t.Errorf("expected ErrNotAnExtension, got %v", err)
	}
	other := testutil.InsertUser(t, m.tx, "")
	if _, err := m.svc.Create(context.Background(), licenses.CreateInput{UserID: other.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "B PLUS"),
		Year: 2026, ExtendsLicenseID: &base.ID}); !errors.Is(err, licenses.ErrNotActiveMember) && !errors.Is(err, licenses.ErrInvalidExtension) {
		t.Errorf("another person's license cannot be extended, got %v", err)
	}
	ext, err := m.request(t, "B PLUS", &base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ext.Price == nil || *ext.Price != 50 || ext.ExtendsLicenseID == nil || *ext.ExtendsLicenseID != base.ID {
		t.Errorf("expected an extension at 50 €, got %+v", ext)
	}
	if _, err := m.request(t, "B PLUS", &base.ID); !errors.Is(err, licenses.ErrAlreadyExtended) {
		t.Errorf("expected ErrAlreadyExtended, got %v", err)
	}
	if err := m.svc.Delete(context.Background(), base.ID); !errors.Is(err, licenses.ErrHasExtension) {
		t.Errorf("expected ErrHasExtension, got %v", err)
	}
	// The license in force is the extension once it is processed, not before. Asked for the year of
	// the licenses: CurrentByUser asks for today's.
	inForce := func() int64 {
		byUser, err := licenses.NewRepository(m.tx).ListForYear(context.Background(), []int64{m.person.ID}, 2026)
		if err != nil {
			t.Fatal(err)
		}
		return byUser[m.person.ID].ID
	}
	if got := inForce(); got != base.ID {
		t.Errorf("expected the base license in force, got %d", got)
	}
	m.processed(t, ext.ID)
	if got := inForce(); got != ext.ID {
		t.Errorf("expected the extension in force, got %d", got)
	}
}

func TestProgressAndPayment(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	l := m.unpaidRequest(t, "A BASICA")
	if _, err := m.svc.SetPayment(ctx, l.ID, new(testutil.InsertTransactionOn(t, m.tx, false, true))); err != nil {
		t.Fatal(err)
	}
	day := date("2026-03-01")
	if _, err := m.svc.SetProgress(ctx, l.ID, nil, &day); !errors.Is(err, licenses.ErrDeliveredNotProcessed) {
		t.Errorf("expected ErrDeliveredNotProcessed, got %v", err)
	}
	if got, err := m.svc.SetProgress(ctx, l.ID, &day, &day); err != nil || got.DeliveredOn == nil {
		t.Errorf("process and deliver: %v, %+v", err, got)
	}
	if _, err := m.svc.SetProgress(ctx, 999999999, &day, nil); !errors.Is(err, licenses.ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	if _, err := m.svc.SetPayment(ctx, l.ID, new(testutil.InsertTransactionOn(t, m.tx, false, false))); !errors.Is(err, licenses.ErrTransactionNotForLicenses) {
		t.Errorf("expected ErrTransactionNotForLicenses, got %v", err)
	}
	paid, err := m.svc.SetPayment(ctx, l.ID, new(testutil.InsertTransactionOn(t, m.tx, false, true)))
	if err != nil || !paid.Paid {
		t.Fatalf("pay: %v, %+v", err, paid)
	}
	unpaid, err := m.svc.SetPayment(ctx, l.ID, nil)
	if err != nil || unpaid.Paid || unpaid.TransactionID != nil {
		t.Errorf("unpay: %v, %+v", err, unpaid)
	}

	free, err := m.svc.Create(ctx, licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "FAE (Andaluza)"),
		Year: 2025})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.SetPayment(ctx, free.ID, new(testutil.InsertTransactionOn(t, m.tx, false, true))); !errors.Is(err, licenses.ErrNothingToPay) {
		t.Errorf("expected ErrNothingToPay, got %v", err)
	}
}

func TestRecordPaymentWritesTheTransaction(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	l := m.unpaidRequest(t, "A BASICA")
	cash, income := testutil.LicenseAccounts(t, m.tx)
	when := date("2026-12-10")

	paid, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: cash, OccurredOn: when})
	if err == nil && (paid.PaidOn == nil || !paid.PaidOn.Equal(when)) {
		t.Errorf("paid_on = %v, want %v", paid.PaidOn, when)
	}
	if err != nil || !paid.Paid || paid.TransactionID == nil {
		t.Fatalf("record: %v, %+v", err, paid)
	}
	var cashAmount, incomeAmount float64
	var description string
	var occurred time.Time
	if err := m.tx.QueryRow(ctx, `
		SELECT t.description, t.occurred_at,
			(SELECT amount FROM transaction_entries WHERE transaction_id = t.id AND account_id = $2),
			(SELECT amount FROM transaction_entries WHERE transaction_id = t.id AND account_id = $3)
		FROM transactions t WHERE t.id = $1`, *paid.TransactionID, cash, income).Scan(&description, &occurred, &cashAmount, &incomeAmount); err != nil {
		t.Fatal(err)
	}
	if cashAmount != 30 || incomeAmount != -30 || !occurred.Equal(when) || description == "" {
		t.Errorf("unexpected transaction: %q %v %v %v", description, occurred, cashAmount, incomeAmount)
	}
	if _, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: cash}); !errors.Is(err, licenses.ErrAlreadyPaid) {
		t.Errorf("expected ErrAlreadyPaid, got %v", err)
	}
}

func TestRecordPaymentAccountRules(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	l := m.unpaidRequest(t, "A BASICA")
	free, err := m.svc.Create(ctx, licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "FAE (Andaluza)"),
		Year: 2025})
	if err != nil {
		t.Fatal(err)
	}
	cash, income := testutil.LicenseAccounts(t, m.tx)

	if _, err := m.svc.RecordPayment(ctx, free.ID, licenses.RecordPaymentInput{AccountID: cash}); !errors.Is(err, licenses.ErrNothingToPay) {
		t.Errorf("expected ErrNothingToPay, got %v", err)
	}
	if _, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: 999999999}); !errors.Is(err, licenses.ErrUnknownAccount) {
		t.Errorf("expected ErrUnknownAccount, got %v", err)
	}
	if _, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: income}); !errors.Is(err, licenses.ErrAccountNotAsset) {
		t.Errorf("expected ErrAccountNotAsset, got %v", err)
	}
	if _, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: cash, IncomeAccountID: &cash}); !errors.Is(err, licenses.ErrNotLicenseAccount) {
		t.Errorf("expected ErrNotLicenseAccount, got %v", err)
	}
	// With a second account that accepts licenses the income account has to be said.
	var second int64
	if err := m.tx.QueryRow(ctx, `INSERT INTO accounts (name, code, type, allows_licenses, position) VALUES ('B','TEST-LICENSES-2','income',true,2) RETURNING id`).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: cash}); !errors.Is(err, licenses.ErrIncomeAccountRequired) {
		t.Errorf("expected ErrIncomeAccountRequired, got %v", err)
	}
	if got, err := m.svc.RecordPayment(ctx, l.ID, licenses.RecordPaymentInput{AccountID: cash, IncomeAccountID: &second}); err != nil || !got.Paid {
		t.Errorf("naming the income account: %v, %+v", err, got)
	}
}

func TestRecordPaymentWithNoLicenseAccount(t *testing.T) {
	m := newMgmt(t)
	l := m.unpaidRequest(t, "A BASICA")
	var cash int64
	if err := m.tx.QueryRow(context.Background(), `INSERT INTO accounts (name, code, type, position) VALUES ('C','TEST-CASH-ONLY','asset',1) RETURNING id`).Scan(&cash); err != nil {
		t.Fatal(err)
	}
	// No account accepts licenses now.
	if _, err := m.tx.Exec(context.Background(), `UPDATE accounts SET allows_licenses = false`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.RecordPayment(context.Background(), l.ID, licenses.RecordPaymentInput{AccountID: cash}); !errors.Is(err, licenses.ErrNoLicenseAccount) {
		t.Errorf("expected ErrNoLicenseAccount, got %v", err)
	}
}

func TestUpdateTypeRules(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	id := testutil.LicenseTypeID(t, m.tx, "ZERO")
	for name, c := range map[string]struct {
		in   licenses.UpdateTypeInput
		want error
	}{
		"min above max":    {licenses.UpdateTypeInput{MinAge: new(10), MaxAge: new(5)}, licenses.ErrInvalidAgeRange},
		"negative age":     {licenses.UpdateTypeInput{MinAge: new(-1)}, licenses.ErrInvalidAgeRange},
		"extends itself":   {licenses.UpdateTypeInput{ExtendableFrom: []int64{id}}, licenses.ErrSelfExtension},
		"unknown extended": {licenses.UpdateTypeInput{ExtendableFrom: []int64{999999999}}, licenses.ErrTypeNotFound},
	} {
		if _, err := m.svc.UpdateType(ctx, id, c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: expected %v, got %v", name, c.want, err)
		}
	}
	lt, err := m.svc.UpdateType(ctx, id, licenses.UpdateTypeInput{ExtendableFrom: []int64{testutil.LicenseTypeID(t, m.tx, "A BASICA")}})
	if err != nil || len(lt.ExtendableFrom) != 1 {
		t.Errorf("expected one extension, got %v, %v", lt.ExtendableFrom, err)
	}
}

func TestPricesAreSetForEachYear(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	id := testutil.LicenseTypeID(t, m.tx, "A BASICA")

	// Before the first price the club cannot take a request.
	if _, err := m.svc.Create(ctx, licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: id, Year: 2024,
		Payment: &licenses.RecordPaymentInput{AccountID: m.cash}}); !errors.Is(err, licenses.ErrNoPriceForYear) {
		t.Errorf("expected ErrNoPriceForYear before the first price, got %v", err)
	}
	// 2027 has no price of its own: the one of 2026 holds until it is changed.
	held, err := m.svc.Create(ctx, licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: id, Year: 2027,
		Payment: &licenses.RecordPaymentInput{AccountID: m.cash}})
	if err != nil || held.Price == nil || *held.Price != 30 {
		t.Errorf("expected the 2026 price to hold in 2027, got %+v, %v", held, err)
	}
	if err := m.svc.Delete(ctx, held.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.SetPrice(ctx, id, 2027, price(40)); err != nil {
		t.Fatal(err)
	}
	l, err := m.svc.Create(ctx, licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: id, Year: 2027,
		Payment: &licenses.RecordPaymentInput{AccountID: m.cash}})
	if err != nil || l.Price == nil || *l.Price != 40 {
		t.Errorf("expected the 2027 price, got %+v, %v", l, err)
	}
	old, err := m.request(t, "A BASICA", nil)
	if err != nil || old.Price == nil || *old.Price != 30 {
		t.Errorf("expected the 2026 price, got %+v, %v", old, err)
	}
	lt, err := m.svc.SetPrice(ctx, id, 2027, nil)
	if err != nil || len(lt.Prices) != 2 {
		t.Errorf("expected 2 prices after removing one, got %v, %v", lt.Prices, err)
	}
	if _, err := m.svc.SetPrice(ctx, id, 2026, price(-1)); !errors.Is(err, licenses.ErrInvalidPrice) {
		t.Errorf("expected ErrInvalidPrice, got %v", err)
	}
	if _, err := m.svc.SetPrice(ctx, 999999999, 2026, price(1)); !errors.Is(err, licenses.ErrTypeNotFound) {
		t.Errorf("expected ErrTypeNotFound, got %v", err)
	}
}

func TestAnExtensionMustBeDearerThanWhatItExtends(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	// B PLUS (80) extends A BASICA (30) and B BASICA (50) in 2026.
	if _, err := m.svc.SetPrice(ctx, testutil.LicenseTypeID(t, m.tx, "B PLUS"), 2026, price(50)); !errors.Is(err, licenses.ErrExtensionNotDearer) {
		t.Errorf("expected ErrExtensionNotDearer, got %v", err)
	}
	if _, err := m.svc.SetPrice(ctx, testutil.LicenseTypeID(t, m.tx, "A BASICA"), 2026, price(45)); err != nil {
		t.Errorf("30 -> 45 is still below B BASICA and B PLUS: %v", err)
	}
	if _, err := m.svc.SetPrice(ctx, testutil.LicenseTypeID(t, m.tx, "A BASICA"), 2026, price(50)); !errors.Is(err, licenses.ErrExtensionNotDearer) {
		t.Errorf("A BASICA at the price of B BASICA: expected ErrExtensionNotDearer, got %v", err)
	}
}

func TestAPriceHoldsForTheFollowingYearsInTheExtensionCheck(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	// B PLUS (80) extends A BASICA (30) and B BASICA (50) in 2026; both keep those prices in 2027.
	// Raising only A BASICA in 2027 to the price B PLUS holds there would break the rule even though
	// B PLUS has no row of its own for 2027.
	a := testutil.LicenseTypeID(t, m.tx, "A BASICA")
	if _, err := m.svc.SetPrice(ctx, a, 2027, price(80)); !errors.Is(err, licenses.ErrExtensionNotDearer) {
		t.Errorf("expected ErrExtensionNotDearer through the held price, got %v", err)
	}
	if _, err := m.svc.SetPrice(ctx, a, 2027, price(45)); err != nil {
		t.Errorf("45 stays below the held prices: %v", err)
	}
}

// Somebody on temporary leave every day of the year has no annual due and the club does not take a
// license of its own for them (not even if they have the due of that year from before the leave),
// but a license obtained elsewhere can still be recorded.
func TestAMemberOnLeaveAllYearHasNoLicenseOfTheClub(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	if _, err := memberships.NewRepository(m.tx).CreateLeave(ctx, memberships.CreateLeaveInput{
		UserID: m.person.ID, StartDate: date("2026-01-01"), EndDate: ptrTime(date("2026-12-31")),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.request(t, "A BASICA", nil); !errors.Is(err, licenses.ErrOnLeave) {
		t.Errorf("expected ErrOnLeave, got %v", err)
	}
	if _, err := m.request(t, "ZERO", nil); err != nil {
		t.Errorf("a license of another federation can still be recorded: %v", err)
	}
	// Only the leave's year: the year before, with no leave, is as usual.
	in := licenses.CreateInput{UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "A BASICA"),
		Year: 2025, Payment: &licenses.RecordPaymentInput{AccountID: m.cash}}
	if _, err := m.svc.Create(ctx, in); err != nil {
		t.Errorf("2025 is not a year on leave: %v", err)
	}
}

// A license of a type the club does not process with no date is processed today.
func TestAnotherFederationsLicenseWithNoDateIsProcessedToday(t *testing.T) {
	m := newMgmt(t)
	l, err := m.svc.Create(context.Background(), licenses.CreateInput{
		UserID: m.person.ID, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "ZERO"), Year: 2026,
	})
	if err != nil {
		t.Fatal(err)
	}
	if l.ProcessedOn == nil || l.ProcessedOn.Format("2006-01-02") != time.Now().Format("2006-01-02") {
		t.Errorf("processed_on = %v, want today", l.ProcessedOn)
	}
}

// The transaction that takes the payment says whether it is for a license or for its extension.
func TestThePaymentOfAnExtensionIsDescribedAsOne(t *testing.T) {
	m := newMgmt(t)
	describe := func(l licenses.License) string {
		var d string
		if err := m.tx.QueryRow(context.Background(), `SELECT description FROM transactions WHERE id = $1`, *l.TransactionID).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	base, err := m.request(t, "A BASICA", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := describe(base); !strings.HasPrefix(d, "Licencia A BASICA 2026 de ") {
		t.Errorf("description of a license = %q", d)
	}
	m.processed(t, base.ID)
	ext, err := m.request(t, "B PLUS", &base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d := describe(ext); !strings.HasPrefix(d, "Ampliación de licencia a B PLUS 2026 de ") {
		t.Errorf("description of an extension = %q", d)
	}
}

func TestAgeRangeOfAType(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	types, _ := m.svc.ListTypes(ctx)
	for _, lt := range types {
		switch lt.Name {
		case "B PLUS Infantil":
			if lt.MinAge == nil || *lt.MinAge != 0 || lt.MaxAge == nil || *lt.MaxAge != 13 {
				t.Errorf("Infantil should be 0 to 13, got %v-%v", lt.MinAge, lt.MaxAge)
			}
		case "B PLUS Juvenil":
			if lt.MinAge == nil || *lt.MinAge != 14 || lt.MaxAge == nil || *lt.MaxAge != 17 {
				t.Errorf("Juvenil should be 14 to 17, got %v-%v", lt.MinAge, lt.MaxAge)
			}
		case "B PLUS":
			if lt.MinAge == nil || *lt.MinAge != 18 || lt.MaxAge != nil {
				t.Errorf("adults are 18 or more, got %v-%v", lt.MinAge, lt.MaxAge)
			}
		case "ZERO":
			if lt.MinAge != nil || lt.MaxAge != nil {
				t.Errorf("ZERO has no age range, got %v-%v", lt.MinAge, lt.MaxAge)
			}
		}
	}
	// The person was born in 1990: 36 in 2026.
	id := testutil.LicenseTypeID(t, m.tx, "A BASICA")
	if _, err := m.svc.UpdateType(ctx, id, licenses.UpdateTypeInput{MaxAge: new(17)}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.request(t, "A BASICA", nil); !errors.Is(err, licenses.ErrAgeOutOfRange) {
		t.Errorf("expected ErrAgeOutOfRange, got %v", err)
	}
	if _, err := m.svc.UpdateType(ctx, id, licenses.UpdateTypeInput{MinAge: new(36), MaxAge: new(36)}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.request(t, "A BASICA", nil); err != nil {
		t.Errorf("age 36 is in 36-36: %v", err)
	}
}

func TestHandlerManagement(t *testing.T) {
	mux, resolver, memberships_, tx := newHandlerTestServer(t)
	ctx := context.Background()
	person := testutil.InsertUser(t, tx, "")
	if _, err := memberships_.Create(ctx, memberships.CreateInput{UserID: person.ID, StartDate: date("2020-01-01")}); err != nil {
		t.Fatal(err)
	}
	admin := testutil.TokenFor(resolver, 1, "admin")
	board := testutil.TokenFor(resolver, 2, "board")
	member := testutil.TokenFor(resolver, 3, "member")
	typeID := testutil.LicenseTypeID(t, tx, "A BASICA")

	typePath := fmt.Sprintf("/api/v1/license-types/%d", typeID)
	if rec := doRequest(mux, http.MethodPut, typePath, board, map[string]any{}); rec.Code != http.StatusForbidden {
		t.Errorf("board must not edit the catalog, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodPut, typePath, admin, map[string]any{"min_age": 9, "max_age": 3}); rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 invalid_age_range, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPut, typePath, admin, map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("update type: %d %s", rec.Code, rec.Body.String())
	}
	// The club processes the types that have a price, and a price holds from its year on: a year
	// before the first one has none.
	if rec := doRequest(mux, http.MethodPut, typePath+"/prices/2025", admin, map[string]any{"price": 25}); rec.Code != http.StatusOK {
		t.Fatalf("set the 2025 price: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/licenses", person.Login), admin,
		map[string]any{"license_type_id": typeID, "processed_on": "2024-01-01", "year": 2024}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no_price_for_year") {
		t.Errorf("expected 409 no_price_for_year, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPut, typePath+"/prices/2026", board, map[string]any{"price": 30}); rec.Code != http.StatusForbidden {
		t.Errorf("board must not set prices, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodPut, typePath+"/prices/2026", admin, map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 without a price, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodPut, typePath+"/prices/20", admin, map[string]any{"price": 30}); rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 invalid_year, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodPut, typePath+"/prices/2026", admin, map[string]any{"price": 30}); rec.Code != http.StatusOK {
		t.Fatalf("set price: %d %s", rec.Code, rec.Body.String())
	}

	licensesPath := fmt.Sprintf("/api/v1/users/%s/licenses", person.Login)
	newLicense := map[string]any{"license_type_id": typeID, "year": 2026}
	// The club takes a license from somebody who has paid the annual due, and paid for it.
	if rec := doRequest(mux, http.MethodPost, licensesPath, admin, newLicense); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "due_not_paid") {
		t.Errorf("expected 409 due_not_paid, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := memberships.NewRepository(tx).CreateDue(ctx, memberships.CreateDueInput{UserID: person.ID, Year: 2026, TransactionID: testutil.InsertTransactionOn(t, tx, true, false)}); err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(mux, http.MethodPost, licensesPath, admin, newLicense); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "payment_required") {
		t.Errorf("expected 400 payment_required, got %d: %s", rec.Code, rec.Body.String())
	}
	cash, _ := testutil.LicenseAccounts(t, tx)
	newLicense["account_id"], newLicense["occurred_on"] = cash, "2026-01-02"
	rec := doRequest(mux, http.MethodPost, licensesPath, admin, newLicense)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var l struct {
		ID          int64   `json:"id"`
		Price       float64 `json:"price"`
		Paid        bool    `json:"paid"`
		ProcessedOn *string `json:"processed_on"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &l)
	if l.Price != 30 || !l.Paid || l.ProcessedOn != nil {
		t.Errorf("unexpected license %+v", l)
	}
	again := doRequest(mux, http.MethodPost, licensesPath, admin, newLicense)
	if again.Code != http.StatusConflict {
		t.Errorf("expected 409 license_in_year, got %d: %s", again.Code, again.Body.String())
	}

	list := func(token, query string) int {
		rec := doRequest(mux, http.MethodGet, "/api/v1/licenses"+query, token, nil)
		if rec.Code != http.StatusOK {
			return -rec.Code
		}
		var out []licenses.License
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return len(out)
	}
	if got := list(member, ""); got != -http.StatusForbidden {
		t.Errorf("a member must not list licenses, got %d", got)
	}
	if got := list(board, "?year=2026&pending=processing"); got != 1 {
		t.Errorf("expected 1 license pending processing, got %d", got)
	}
	if got := list(board, "?pending=delivery"); got != 0 {
		t.Errorf("expected none pending delivery, got %d", got)
	}
	if got := list(board, "?pending=payment"); got != 0 {
		t.Errorf("a license is entered paid: expected none pending payment, got %d", got)
	}
	if rec := doRequest(mux, http.MethodGet, "/api/v1/licenses?pending=bogus", board, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}

	path := fmt.Sprintf("/api/v1/licenses/%d", l.ID)
	if rec := doRequest(mux, http.MethodPut, path+"/progress", admin, map[string]any{"delivered_on": "2026-03-01"}); rec.Code != http.StatusConflict {
		t.Errorf("expected 409 delivered_not_processed, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPut, path+"/progress", admin, map[string]any{"processed_on": "2026-03-01"}); rec.Code != http.StatusOK {
		t.Errorf("process: %d %s", rec.Code, rec.Body.String())
	}
	if got := list(board, "?pending=delivery"); got != 1 {
		t.Errorf("expected 1 pending delivery, got %d", got)
	}
	if rec := doRequest(mux, http.MethodPut, path+"/payment", admin, map[string]any{"transaction_id": testutil.InsertTransaction(t, tx)}); rec.Code != http.StatusOK {
		t.Errorf("pay: %d %s", rec.Code, rec.Body.String())
	}
	if got := list(board, "?pending=payment"); got != 0 {
		t.Errorf("expected nothing pending payment, got %d", got)
	}
	if rec := doRequest(mux, http.MethodPut, path+"/payment", admin, map[string]any{"transaction_id": 1, "account_id": 1}); rec.Code != http.StatusBadRequest {
		t.Errorf("both ways at once must be 400, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodDelete, path+"/payment", admin, nil); rec.Code != http.StatusOK {
		t.Errorf("unpay: %d %s", rec.Code, rec.Body.String())
	}
	if got := list(board, "?pending=payment"); got != 1 {
		t.Errorf("expected 1 pending payment after taking it back, got %d", got)
	}
	cash, income := testutil.LicenseAccounts(t, tx)
	// The transaction made above for the payment has left a second account that accepts licenses.
	if rec := doRequest(mux, http.MethodPut, path+"/payment", admin, map[string]any{"account_id": cash}); rec.Code != http.StatusConflict {
		t.Errorf("expected 409 income_account_required, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(mux, http.MethodPut, path+"/payment", admin, map[string]any{"account_id": cash, "income_account_id": income, "occurred_on": "2026-12-10"})
	if rec.Code != http.StatusOK {
		t.Fatalf("record the payment: %d %s", rec.Code, rec.Body.String())
	}
	var paid licenses.License
	_ = json.Unmarshal(rec.Body.Bytes(), &paid)
	if !paid.Paid || paid.TransactionID == nil {
		t.Errorf("expected it paid, got %+v", paid)
	}
	if rec := doRequest(mux, http.MethodPut, path+"/payment", admin, map[string]any{"account_id": cash, "income_account_id": income}); rec.Code != http.StatusConflict {
		t.Errorf("expected 409 license_already_paid, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPut, path+"/payment", board, map[string]any{"transaction_id": 1}); rec.Code != http.StatusForbidden {
		t.Errorf("board must not record payments, got %d", rec.Code)
	}
	_ = time.Now
}

// TestAPriceMakesATypeProcessedByTheClub covers that there is no flag: a type is processed by the
// club exactly when it has a price, and the API says so in can_process.
func TestAPriceMakesATypeProcessedByTheClub(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	id := testutil.LicenseTypeID(t, m.tx, "FAE (Andaluza)")
	lt, err := m.svc.GetType(ctx, id)
	if err != nil || lt.CanProcess {
		t.Fatalf("a type with no price is not processed by the club: %v %+v", err, lt)
	}
	if _, err := m.svc.SetPrice(ctx, id, 2026, price(40)); err != nil {
		t.Fatal(err)
	}
	if lt, _ = m.svc.GetType(ctx, id); !lt.CanProcess {
		t.Errorf("a type with a price is processed by the club: %+v", lt)
	}
	if _, err := m.svc.SetPrice(ctx, id, 2026, nil); err != nil {
		t.Fatal(err)
	}
	if lt, _ = m.svc.GetType(ctx, id); lt.CanProcess {
		t.Errorf("without its last price it no longer is: %+v", lt)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
