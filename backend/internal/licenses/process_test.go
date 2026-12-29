package licenses_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/licenses"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/testutil"
)

func TestProcessMarksTheLicensesAndPaysTheFederation(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	l, err := m.request(t, "A BASICA", nil)
	if err != nil {
		t.Fatal(err)
	}
	cash, _ := testutil.LicenseAccounts(t, m.tx)
	expense := testutil.FederationAccount(t, m.tx)
	when := date("2026-03-04")

	done, transactionID, err := m.svc.Process(ctx, licenses.ProcessInput{
		LicenseIDs: []int64{l.ID, l.ID}, AccountID: cash, Amount: 25.5, OccurredOn: when,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 1 || done[0].ProcessedOn == nil || !done[0].ProcessedOn.Equal(when) {
		t.Errorf("processed: %+v", done)
	}
	var out, in float64
	var description string
	if err := m.tx.QueryRow(ctx, `
		SELECT t.description,
			(SELECT amount FROM transaction_entries WHERE transaction_id = t.id AND account_id = $2),
			(SELECT amount FROM transaction_entries WHERE transaction_id = t.id AND account_id = $3)
		FROM transactions t WHERE t.id = $1`, transactionID, cash, expense).Scan(&description, &out, &in); err != nil {
		t.Fatal(err)
	}
	// The same sign as the other way round: what goes into an account is positive.
	if out != -25.5 || in != 25.5 || description != "Pago de licencias a la federación: 1 × A BASICA 2026" {
		t.Errorf("transaction: %q, asset %v, expense %v", description, out, in)
	}
	if _, _, err := m.svc.Process(ctx, licenses.ProcessInput{LicenseIDs: []int64{l.ID}, AccountID: cash, Amount: 25}); !errors.Is(err, licenses.ErrAlreadyProcessed) {
		t.Errorf("expected ErrAlreadyProcessed, got %v", err)
	}
}

func TestProcessRulesLeaveEverythingAsItWas(t *testing.T) {
	m := newMgmt(t)
	ctx := context.Background()
	unpaid := m.unpaidRequest(t, "A BASICA")
	cash, income := testutil.LicenseAccounts(t, m.tx)
	process := func(account int64, amount float64, ids ...int64) error {
		_, _, err := m.svc.Process(ctx, licenses.ProcessInput{LicenseIDs: ids, AccountID: account, Amount: amount})
		return err
	}
	if err := process(cash, 30); !errors.Is(err, licenses.ErrNoLicenses) {
		t.Errorf("expected ErrNoLicenses, got %v", err)
	}
	if err := process(cash, 30, unpaid.ID); !errors.Is(err, licenses.ErrNotPaid) {
		t.Errorf("expected ErrNotPaid, got %v", err)
	}
	if _, err := m.svc.RecordPayment(ctx, unpaid.ID, licenses.RecordPaymentInput{AccountID: cash}); err != nil {
		t.Fatal(err)
	}
	if err := process(cash, 0, unpaid.ID); !errors.Is(err, licenses.ErrInvalidPrice) {
		t.Errorf("expected ErrInvalidPrice, got %v", err)
	}
	if _, err := m.tx.Exec(ctx, `UPDATE accounts SET federation_fees = false WHERE federation_fees`); err != nil {
		t.Fatal(err)
	}
	if err := process(cash, 30, unpaid.ID); !errors.Is(err, licenses.ErrNoFederationAccount) {
		t.Errorf("expected ErrNoFederationAccount, got %v", err)
	}
	testutil.FederationAccount(t, m.tx)
	if _, err := m.tx.Exec(ctx, `UPDATE accounts SET federation_fees = true WHERE code = 'TEST-FEDERATION'`); err != nil {
		t.Fatal(err)
	}
	if err := process(income, 30, unpaid.ID); !errors.Is(err, licenses.ErrAccountNotAsset) {
		t.Errorf("expected ErrAccountNotAsset, got %v", err)
	}
	if err := process(cash, 30, unpaid.ID, 999999999); !errors.Is(err, licenses.ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
	if l, err := m.svc.Get(ctx, unpaid.ID); err != nil || l.ProcessedOn != nil {
		t.Errorf("nothing should have been processed: %v, %+v", err, l)
	}
}

func TestOnlyAdminProcessesLicenses(t *testing.T) {
	mux, resolver, _, tx := newHandlerTestServer(t)
	admin := testutil.TokenFor(resolver, 1, "admin")
	cash, _ := testutil.LicenseAccounts(t, tx)
	testutil.FederationAccount(t, tx)
	person := testutil.InsertUser(t, tx, "")
	var id int64
	if err := tx.QueryRow(context.Background(), `
		INSERT INTO licenses (user_id, license_type_id, year) VALUES ($1, $2, 2026) RETURNING id`,
		person.ID, testutil.LicenseTypeID(t, tx, "A BASICA")).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// The club processes a type that has a price.
	if _, err := tx.Exec(context.Background(), `
		INSERT INTO license_type_prices (license_type_id, year, price) VALUES ($1, 2026, 30)
		ON CONFLICT DO NOTHING`, testutil.LicenseTypeID(t, tx, "A BASICA")); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"license_ids": []int64{id}, "account_id": cash, "amount": 30, "occurred_on": "2026-01-05"}
	board := testutil.TokenFor(resolver, 2, "board")
	if rec := doRequest(mux, http.MethodPost, "/api/v1/licenses/process", board, map[string]any{}); rec.Code != http.StatusForbidden {
		t.Errorf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	rec := doRequest(mux, http.MethodPost, "/api/v1/licenses/process", admin, body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"processed":1`) {
		t.Fatalf("process: %d: %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(mux, http.MethodPost, "/api/v1/licenses/process", admin, body)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "license_already_processed") {
		t.Errorf("expected 409 license_already_processed, got %d: %s", rec.Code, rec.Body.String())
	}
}
