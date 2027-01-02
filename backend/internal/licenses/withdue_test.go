package licenses_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/licenses"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/testutil"
)

// entries are the amounts of a transaction by account, and its description.
func entries(t *testing.T, m mgmt, transactionID int64) (map[int64]float64, string) {
	t.Helper()
	ctx := context.Background()
	rows, err := m.tx.Query(ctx, `SELECT account_id, amount::float8 FROM transaction_entries WHERE transaction_id = $1`, transactionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[int64]float64{}
	for rows.Next() {
		var account int64
		var amount float64
		if err := rows.Scan(&account, &amount); err != nil {
			t.Fatal(err)
		}
		got[account] = amount
	}
	rows.Close()
	var description string
	if err := m.tx.QueryRow(ctx, `SELECT description FROM transactions WHERE id = $1`, transactionID).Scan(&description); err != nil {
		t.Fatal(err)
	}
	return got, description
}

// A year of newMgmt's prices for which the person has no due yet.
const freeDueYear = 2028

func TestADueAndALicenseArePaidInOneTransaction(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	cash, dueIncome := testutil.DuesAccounts(t, m.tx)
	_, licenseIncome := testutil.LicenseAccounts(t, m.tx)
	amount := 40.0

	due, l, err := m.svc.RecordDueWithLicense(ctx, licenses.DueWithLicenseInput{
		UserID: m.person.ID, Year: freeDueYear, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "A BASICA"),
		Due:                    memberships.DuePaymentInput{Amount: &amount, AccountID: cash, IncomeAccountID: &dueIncome, OccurredOn: date("2027-01-02")},
		LicenseIncomeAccountID: &licenseIncome,
	})
	if err != nil {
		t.Fatal(err)
	}
	if due.TransactionID == nil || l.TransactionID == nil || *due.TransactionID != *l.TransactionID {
		t.Fatalf("expected one transaction: %+v %+v", due, l)
	}
	got, description := entries(t, m, *l.TransactionID)
	want := map[int64]float64{cash: 70, dueIncome: -40, licenseIncome: -30}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("entries %v, want %v", got, want)
	}
	wantText := fmt.Sprintf("Cuota %d y licencia A BASICA de ", freeDueYear)
	if len(description) < len(wantText) || description[:len(wantText)] != wantText {
		t.Errorf("description %q", description)
	}
}

func TestOneIncomeAccountForDuesAndLicensesHasOneEntry(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	cash, income := testutil.DuesAccounts(t, m.tx)
	if _, err := m.tx.Exec(ctx, `UPDATE accounts SET allows_licenses = true WHERE id = $1`, income); err != nil {
		t.Fatal(err)
	}
	amount := 40.0
	_, l, err := m.svc.RecordDueWithLicense(ctx, licenses.DueWithLicenseInput{
		UserID: m.person.ID, Year: freeDueYear, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "A BASICA"),
		Due:                    memberships.DuePaymentInput{Amount: &amount, AccountID: cash, IncomeAccountID: &income},
		LicenseIncomeAccountID: &income,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := entries(t, m, *l.TransactionID); len(got) != 2 || got[cash] != 70 || got[income] != -70 {
		t.Errorf("entries %v", got)
	}
}

func TestAFreeDueLeavesTheTransactionToTheLicense(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	cash, income := testutil.LicenseAccounts(t, m.tx)
	amount := 0.0
	due, l, err := m.svc.RecordDueWithLicense(ctx, licenses.DueWithLicenseInput{
		UserID: m.person.ID, Year: freeDueYear, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "A BASICA"),
		Due: memberships.DuePaymentInput{Amount: &amount, AccountID: cash}, LicenseIncomeAccountID: &income,
	})
	if err != nil {
		t.Fatal(err)
	}
	if due.TransactionID != nil || l.TransactionID == nil {
		t.Errorf("due %+v, license %+v", due, l)
	}
}

func TestARefusedLicenseLeavesNoDue(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	cash, dueIncome := testutil.DuesAccounts(t, m.tx)
	amount := 40.0
	// The club does not process this one: there is nothing to pay for it.
	_, _, err := m.svc.RecordDueWithLicense(ctx, licenses.DueWithLicenseInput{
		UserID: m.person.ID, Year: freeDueYear, LicenseTypeID: testutil.LicenseTypeID(t, m.tx, "FAE (Andaluza)"),
		Due: memberships.DuePaymentInput{Amount: &amount, AccountID: cash, IncomeAccountID: &dueIncome},
	})
	if !errors.Is(err, licenses.ErrNothingToPay) {
		t.Fatalf("expected ErrNothingToPay, got %v", err)
	}
	var count int
	if err := m.tx.QueryRow(ctx, `SELECT count(*) FROM membership_dues WHERE user_id = $1 AND year = $2`, m.person.ID, freeDueYear).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("the due should not have been recorded")
	}
}

func TestOnlyAdminRecordsADueWithALicense(t *testing.T) {
	mux, resolver, _, tx := newHandlerTestServer(t)
	person := testutil.InsertUser(t, tx, "")
	path := "/api/v1/users/" + person.Login + "/dues-with-license"
	if rec := doRequest(mux, http.MethodPost, path, testutil.TokenFor(resolver, 2, "board"), map[string]any{}); rec.Code != http.StatusForbidden {
		t.Errorf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPost, path, testutil.TokenFor(resolver, 1, "admin"), map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}
