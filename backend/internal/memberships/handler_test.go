package memberships_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/licenses"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/roles"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/testutil"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/users"
)

func newHandlerTestServer(t *testing.T) (*http.ServeMux, testutil.FakeResolver, pgx.Tx) {
	tx := testutil.NewTx(t)
	rolesService := roles.NewService(roles.NewRepository(tx))
	membershipsService := memberships.NewService(memberships.NewRepository(tx))
	licensesService := licenses.NewService(licenses.NewRepository(tx), membershipsService)
	usersService := users.NewService(users.NewRepository(tx), rolesService, membershipsService, licensesService)
	authenticator, resolver := testutil.NewTestAuthenticator()

	mux := http.NewServeMux()
	memberships.NewHandler(membershipsService, authenticator, usersService, nil).RegisterRoutes(mux)
	return mux, resolver, tx
}

// fakeNotifier stands in for httpapi.MutationNotifier so tests can
// check what a mutation notification actually said, without a real
// Telegram call.
type fakeNotifier struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeNotifier) Send(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	return nil
}

// waitForMessage polls briefly for NotifyAsync's own goroutine to have
// delivered something, rather than asserting immediately after the
// request returns (the notification is fire-and-forget, so it can
// still be in flight by then). Pops the message it returns off the
// front of the queue — a test whose own setup (e.g. createMembership,
// which goes through the real HTTP handler) triggers a notification of
// its own calls this once to consume and discard it before checking
// the one the actual action under test produces.
func (f *fakeNotifier) waitForMessage(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		if len(f.sent) > 0 {
			msg := f.sent[0]
			f.sent = f.sent[1:]
			f.mu.Unlock()
			return msg
		}
		f.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out waiting for a mutation notification")
	return ""
}

// newHandlerTestServerWithNotifier is newHandlerTestServer, but also
// wires a fakeNotifier so tests can assert on mutation-notification
// content.
func newHandlerTestServerWithNotifier(t *testing.T) (*http.ServeMux, testutil.FakeResolver, pgx.Tx, *fakeNotifier) {
	tx := testutil.NewTx(t)
	rolesService := roles.NewService(roles.NewRepository(tx))
	membershipsService := memberships.NewService(memberships.NewRepository(tx))
	licensesService := licenses.NewService(licenses.NewRepository(tx), membershipsService)
	usersService := users.NewService(users.NewRepository(tx), rolesService, membershipsService, licensesService)
	authenticator, resolver := testutil.NewTestAuthenticator()
	notifier := &fakeNotifier{}

	mux := http.NewServeMux()
	memberships.NewHandler(membershipsService, authenticator, usersService, notifier).RegisterRoutes(mux)
	return mux, resolver, tx, notifier
}

func doRequest(mux *http.ServeMux, method, path, token string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// createMembership is a small helper the leave tests reuse: they need a
// real membership row to hang a leave off of, and always via the admin
// path (leave-specific role checks are exercised separately).
func createMembership(t *testing.T, mux *http.ServeMux, resolver testutil.FakeResolver, login, startDate string) memberships.Membership {
	t.Helper()
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/memberships", login), adminToken,
		map[string]string{"start_date": startDate})
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup create membership: %d %s", rec.Code, rec.Body.String())
	}
	var m memberships.Membership
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode membership: %v", err)
	}
	return m
}

func TestHandlerListActiveRequiresAdminOrBoard(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)

	memberToken := testutil.TokenFor(resolver, 1, "member")
	if rec := doRequest(mux, http.MethodGet, "/api/v1/memberships", memberToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected a plain member to be forbidden from listing active memberships, got %d", rec.Code)
	}

	for _, role := range []string{"admin", "board"} {
		token := testutil.TokenFor(resolver, 1, role)
		if rec := doRequest(mux, http.MethodGet, "/api/v1/memberships", token, nil); rec.Code != http.StatusOK {
			t.Errorf("expected %s to list active memberships, got %d: %s", role, rec.Code, rec.Body.String())
		}
	}
}

// TestHandlerCreateRequiresAdminNotBoard covers this permission tier
// directly: board can read every membership period but can't start,
// correct, or end one — that write access is admin-only now, same as
// the rest of a person's own data.
func TestHandlerCreateRequiresAdminNotBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")

	boardToken := testutil.TokenFor(resolver, 1, "board")
	path := fmt.Sprintf("/api/v1/users/%s/memberships", target.Login)
	body := map[string]string{"start_date": "2020-01-01"}
	if rec := doRequest(mux, http.MethodPost, path, boardToken, body); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from creating a membership, got %d", rec.Code)
	}

	adminToken := testutil.TokenFor(resolver, 2, "admin")
	rec := doRequest(mux, http.MethodPost, path, adminToken, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created memberships.Membership
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.UserLogin != target.Login {
		t.Errorf("expected user_login %q, got %q", target.Login, created.UserLogin)
	}
}

func TestHandlerCreateRejectsMalformedStartDate(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	path := fmt.Sprintf("/api/v1/users/%s/memberships", target.Login)
	rec := doRequest(mux, http.MethodPost, path, adminToken, map[string]string{"start_date": "not-a-date"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 invalid_date, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandlerCreateRejectsAnOverlappingPeriod exercises the exclusion
// constraint memberships.Repository.Create translates into ErrOverlap:
// an open-ended period (no end_date) overlaps any later start date for
// the same person (see repository_test.go's own
// TestCreateRejectsOverlappingPeriod).
func TestHandlerCreateRejectsAnOverlappingPeriod(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	path := fmt.Sprintf("/api/v1/users/%s/memberships", target.Login)

	first := doRequest(mux, http.MethodPost, path, adminToken, map[string]string{"start_date": "2020-01-01"})
	if first.Code != http.StatusCreated {
		t.Fatalf("expected the first period to be created, got %d: %s", first.Code, first.Body.String())
	}

	second := doRequest(mux, http.MethodPost, path, adminToken, map[string]string{"start_date": "2021-01-01"})
	if second.Code != http.StatusConflict {
		t.Errorf("expected 409 overlapping_period for a second open period, got %d: %s", second.Code, second.Body.String())
	}
}

func TestHandlerUpdateRequiresAdminNotBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")

	updatePath := fmt.Sprintf("/api/v1/memberships/%d", m.ID)
	body := map[string]string{"start_date": "2020-01-01", "end_date": "2022-01-01"}

	boardToken := testutil.TokenFor(resolver, 1, "board")
	if rec := doRequest(mux, http.MethodPut, updatePath, boardToken, body); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from updating a membership, got %d", rec.Code)
	}

	adminToken := testutil.TokenFor(resolver, 2, "admin")
	rec := doRequest(mux, http.MethodPut, updatePath, adminToken, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated memberships.Membership
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if updated.EndDate == nil {
		t.Errorf("expected end_date to be set, got %+v", updated)
	}
	if updated.UserLogin != target.Login {
		t.Errorf("expected user_login %q resolved back from the membership's user id, got %q", target.Login, updated.UserLogin)
	}
}

func TestHandlerUpdateRejectsNonNumericID(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodPut, "/api/v1/memberships/not-a-number", adminToken,
		map[string]string{"start_date": "2020-01-01"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 invalid_id, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerUpdateNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodPut, "/api/v1/memberships/999999", adminToken,
		map[string]string{"start_date": "2020-01-01"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerDeleteMembershipRequiresAdminNotBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")
	deletePath := fmt.Sprintf("/api/v1/memberships/%d", m.ID)

	boardToken := testutil.TokenFor(resolver, 1, "board")
	if rec := doRequest(mux, http.MethodDelete, deletePath, boardToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from deleting a membership, got %d", rec.Code)
	}

	adminToken := testutil.TokenFor(resolver, 2, "admin")
	rec := doRequest(mux, http.MethodDelete, deletePath, adminToken, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}

	listRec := doRequest(mux, http.MethodGet, fmt.Sprintf("/api/v1/users/%s/memberships", target.Login), adminToken, nil)
	var list []memberships.Membership
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("expected the membership to be gone, got %+v", list)
	}
}

func TestHandlerDeleteMembershipRejectsNonNumericID(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodDelete, "/api/v1/memberships/not-a-number", adminToken, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 invalid_id, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerDeleteMembershipNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodDelete, "/api/v1/memberships/999999", adminToken, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandlerUpdateRejectsShrinkingPeriodPastAnExistingLeave covers the
// fix for a previously unchecked invariant: shrinking a membership's own
// period past an existing temporary leave's dates used to succeed,
// stranding that leave outside the period it's supposed to fall
// entirely within.
func TestHandlerUpdateRejectsShrinkingPeriodPastAnExistingLeave(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	leavesPath := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)
	if rec := doRequest(mux, http.MethodPost, leavesPath, adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"}); rec.Code != http.StatusCreated {
		t.Fatalf("create leave: %d: %s", rec.Code, rec.Body.String())
	}

	updatePath := fmt.Sprintf("/api/v1/memberships/%d", m.ID)
	rec := doRequest(mux, http.MethodPut, updatePath, adminToken,
		map[string]string{"start_date": "2020-01-01", "end_date": "2020-06-15"})
	if rec.Code != http.StatusConflict {
		t.Errorf("expected 409 outside_membership_period, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandlerListByUserIsSelfOrPrivileged covers listByUser's own access
// check directly: a plain member may see their own membership history,
// admin/board may see anyone's, but a different plain member may see
// nobody else's.
func TestHandlerListByUserIsSelfOrPrivileged(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	path := fmt.Sprintf("/api/v1/users/%s/memberships", target.Login)

	selfToken := testutil.TokenFor(resolver, target.ID, "member")
	if rec := doRequest(mux, http.MethodGet, path, selfToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected the target themselves to view their own membership history, got %d: %s", rec.Code, rec.Body.String())
	}

	otherMemberToken := testutil.TokenFor(resolver, target.ID+1, "member")
	if rec := doRequest(mux, http.MethodGet, path, otherMemberToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected a different plain member to be forbidden, got %d", rec.Code)
	}

	adminToken := testutil.TokenFor(resolver, target.ID+2, "admin")
	if rec := doRequest(mux, http.MethodGet, path, adminToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected admin to view anyone's membership history, got %d: %s", rec.Code, rec.Body.String())
	}

	boardToken := testutil.TokenFor(resolver, target.ID+3, "board")
	if rec := doRequest(mux, http.MethodGet, path, boardToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected board to view anyone's membership history, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerListByUserUnknownLoginIsNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodGet, "/api/v1/users/no-such-login/memberships", adminToken, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found for an unknown login, got %d", rec.Code)
	}
}

// TestHandlerListLeavesIsSelfOrAdminBoard: leaves are readable by
// admin/board and by the person themselves (same as the membership they
// belong to), but not by another plain member.
func TestHandlerListLeavesIsSelfOrAdminBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")

	memberToken := testutil.TokenFor(resolver, 1, "member")
	path := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)
	if rec := doRequest(mux, http.MethodGet, path, memberToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected a plain member to be forbidden from listing leaves, got %d", rec.Code)
	}

	boardToken := testutil.TokenFor(resolver, 2, "board")
	if rec := doRequest(mux, http.MethodGet, path, boardToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected board to list leaves, got %d: %s", rec.Code, rec.Body.String())
	}

	selfToken := testutil.TokenFor(resolver, target.ID, "member")
	if rec := doRequest(mux, http.MethodGet, path, selfToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected the person themselves to list their own leaves, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerListLeavesByUserUnknownLoginIsNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodGet, "/api/v1/users/no-such-login/leaves", adminToken, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found for an unknown login, got %d", rec.Code)
	}
}

// TestHandlerCreateLeaveRequiresAdminNotBoard: unlike listLeaves, board
// can't create one — writing a leave is writing membership data, same
// as the period it belongs to.
func TestHandlerCreateLeaveRequiresAdminNotBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	path := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)
	body := map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"}

	boardToken := testutil.TokenFor(resolver, 1, "board")
	if rec := doRequest(mux, http.MethodPost, path, boardToken, body); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from creating a leave, got %d", rec.Code)
	}

	adminToken := testutil.TokenFor(resolver, 2, "admin")
	rec := doRequest(mux, http.MethodPost, path, adminToken, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created memberships.Leave
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.UserLogin != target.Login {
		t.Errorf("expected user_login %q, got %q", target.Login, created.UserLogin)
	}
}

func TestHandlerCreateLeaveUnknownLoginIsNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodPost, "/api/v1/users/no-such-login/leaves", adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found for an unknown login, got %d", rec.Code)
	}
}

// TestHandlerCreateLeaveRejectsOutsideMembershipPeriod covers the one
// invariant this package enforces itself rather than leaning on a
// database constraint (see model.go's own package doc comment): a leave
// starting before its membership even began.
func TestHandlerCreateLeaveRejectsOutsideMembershipPeriod(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	path := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)
	rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]string{"start_date": "2019-12-01", "end_date": "2020-01-15"})
	if rec.Code != http.StatusConflict {
		t.Errorf("expected 409 outside_membership_period, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerCreateLeaveRejectsOverlap(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	path := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)

	first := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if first.Code != http.StatusCreated {
		t.Fatalf("expected the first leave to be created, got %d: %s", first.Code, first.Body.String())
	}

	second := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]string{"start_date": "2020-06-15", "end_date": "2020-07-15"})
	if second.Code != http.StatusConflict {
		t.Errorf("expected 409 overlapping_period, got %d: %s", second.Code, second.Body.String())
	}
}

// TestHandlerCreateLeaveAllowsOmittedEndDate covers a leave that's
// still ongoing: end_date can be left out (or sent empty) entirely,
// same as memberships' own POST already allows for its own end_date.
func TestHandlerCreateLeaveAllowsOmittedEndDate(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	path := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)
	rec := doRequest(mux, http.MethodPost, path, adminToken, map[string]string{"start_date": "2020-06-01"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var l memberships.Leave
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if l.EndDate != nil {
		t.Errorf("expected a nil end_date, got %v", l.EndDate)
	}
}

// TestHandlerCreateLeaveRejectsOpenEndedWhenMembershipClosed is the
// open-ended counterpart to TestHandlerCreateLeaveRejectsOutsideMembershipPeriod:
// a leave with no end_date can't belong to a membership period that has
// itself already ended.
func TestHandlerCreateLeaveRejectsOpenEndedWhenMembershipClosed(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	updatePath := fmt.Sprintf("/api/v1/memberships/%d", m.ID)
	if rec := doRequest(mux, http.MethodPut, updatePath, adminToken,
		map[string]string{"start_date": "2020-01-01", "end_date": "2020-12-31"}); rec.Code != http.StatusOK {
		t.Fatalf("close membership: %d: %s", rec.Code, rec.Body.String())
	}

	leavesPath := fmt.Sprintf("/api/v1/users/%s/leaves", target.Login)
	rec := doRequest(mux, http.MethodPost, leavesPath, adminToken, map[string]string{"start_date": "2020-06-01"})
	if rec.Code != http.StatusConflict {
		t.Errorf("expected 409 outside_membership_period, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandlerUpdateLeaveCanClearEndDate mirrors memberships' own
// "clear end_date to undo an accidental baja" story, one level down.
func TestHandlerUpdateLeaveCanClearEndDate(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	createRec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/leaves", target.Login), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create leave: %d: %s", createRec.Code, createRec.Body.String())
	}
	var created memberships.Leave
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec := doRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/leaves/%d", created.ID), adminToken,
		map[string]string{"start_date": "2020-06-01"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated memberships.Leave
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if updated.EndDate != nil {
		t.Errorf("expected a nil end_date, got %v", updated.EndDate)
	}
}

func TestHandlerUpdateLeaveRequiresAdminNotBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	created := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/leaves", target.Login), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if created.Code != http.StatusCreated {
		t.Fatalf("setup create leave: %d %s", created.Code, created.Body.String())
	}
	var leave memberships.Leave
	if err := json.Unmarshal(created.Body.Bytes(), &leave); err != nil {
		t.Fatalf("decode: %v", err)
	}

	updatePath := fmt.Sprintf("/api/v1/leaves/%d", leave.ID)
	body := map[string]string{"start_date": "2020-06-05", "end_date": "2020-07-05"}

	boardToken := testutil.TokenFor(resolver, 2, "board")
	if rec := doRequest(mux, http.MethodPut, updatePath, boardToken, body); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from updating a leave, got %d", rec.Code)
	}

	rec := doRequest(mux, http.MethodPut, updatePath, adminToken, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerUpdateLeaveNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodPut, "/api/v1/leaves/999999", adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerDeleteLeaveRequiresAdminNotBoard(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	created := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/leaves", target.Login), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if created.Code != http.StatusCreated {
		t.Fatalf("setup create leave: %d %s", created.Code, created.Body.String())
	}
	var leave memberships.Leave
	if err := json.Unmarshal(created.Body.Bytes(), &leave); err != nil {
		t.Fatalf("decode: %v", err)
	}
	deletePath := fmt.Sprintf("/api/v1/leaves/%d", leave.ID)

	boardToken := testutil.TokenFor(resolver, 2, "board")
	if rec := doRequest(mux, http.MethodDelete, deletePath, boardToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from deleting a leave, got %d", rec.Code)
	}

	rec := doRequest(mux, http.MethodDelete, deletePath, adminToken, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerDeleteLeaveNotFound(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	rec := doRequest(mux, http.MethodDelete, "/api/v1/leaves/999999", adminToken, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 not_found, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerCreateNotifiesTelegram(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/memberships", target.Login), adminToken,
		map[string]string{"start_date": "2020-01-01"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, actor.Login) || !strings.Contains(msg, target.Login) || !strings.Contains(msg, "2020-01-01") {
		t.Errorf("expected the notification to name actor, target, and start date, got %q", msg)
	}
}

// TestHandlerUpdateNotifiesTelegramWithFieldDiff is the core of the
// feature this whole notifier exists for: seeing exactly what changed,
// not just that something did.
func TestHandlerUpdateNotifiesTelegramWithFieldDiff(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")
	notifier.waitForMessage(t) // discard createMembership's own "alta" notification
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	rec := doRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/memberships/%d", m.ID), adminToken,
		map[string]string{"start_date": "2020-01-01", "end_date": "2020-12-31", "end_reason": "voluntaria"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, actor.Login) || !strings.Contains(msg, target.Login) {
		t.Errorf("expected the notification to name both actor and target, got %q", msg)
	}
	if !strings.Contains(msg, "EndDate: (vacío) → 2020-12-31") {
		t.Errorf("expected the notification to show the end_date change, got %q", msg)
	}
}

// TestHandlerUpdateWithNoActualChangeSendsNoNotification makes sure a
// PATCH that doesn't actually change anything (every field resent with
// its own current value) doesn't produce a misleading "edited" message
// with an empty diff.
func TestHandlerUpdateWithNoActualChangeSendsNoNotification(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")
	notifier.waitForMessage(t) // discard createMembership's own "alta" notification
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	rec := doRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/memberships/%d", m.ID), adminToken,
		map[string]string{"start_date": "2020-01-01"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	notifier.mu.Lock()
	defer notifier.mu.Unlock()
	if len(notifier.sent) != 0 {
		t.Errorf("expected no notification for a no-op update, got %v", notifier.sent)
	}
}

func TestHandlerCreateLeaveNotifiesTelegram(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	notifier.waitForMessage(t) // discard createMembership's own "alta" notification
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/leaves", target.Login), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, actor.Login) || !strings.Contains(msg, target.Login) {
		t.Errorf("expected the notification to name actor and target, got %q", msg)
	}
}

func TestHandlerUpdateLeaveNotifiesTelegramWithFieldDiff(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	notifier.waitForMessage(t) // discard createMembership's own "alta" notification
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	created := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/leaves", target.Login), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if created.Code != http.StatusCreated {
		t.Fatalf("setup create leave: %d %s", created.Code, created.Body.String())
	}
	notifier.waitForMessage(t) // discard the leave-creation notification
	var leave memberships.Leave
	if err := json.Unmarshal(created.Body.Bytes(), &leave); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec := doRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/leaves/%d", leave.ID), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-07-15"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, actor.Login) || !strings.Contains(msg, target.Login) {
		t.Errorf("expected the notification to name actor and target, got %q", msg)
	}
	if !strings.Contains(msg, "EndDate: 2020-06-30 → 2020-07-15") {
		t.Errorf("expected the notification to show the end_date change, got %q", msg)
	}
}

func TestHandlerDeleteLeaveNotifiesTelegram(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	createMembership(t, mux, resolver, target.Login, "2020-01-01")
	notifier.waitForMessage(t) // discard createMembership's own "alta" notification
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	created := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/leaves", target.Login), adminToken,
		map[string]string{"start_date": "2020-06-01", "end_date": "2020-06-30"})
	if created.Code != http.StatusCreated {
		t.Fatalf("setup create leave: %d %s", created.Code, created.Body.String())
	}
	notifier.waitForMessage(t) // discard the leave-creation notification
	var leave memberships.Leave
	if err := json.Unmarshal(created.Body.Bytes(), &leave); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec := doRequest(mux, http.MethodDelete, fmt.Sprintf("/api/v1/leaves/%d", leave.ID), adminToken, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, actor.Login) || !strings.Contains(msg, target.Login) {
		t.Errorf("expected the notification to name actor and target, got %q", msg)
	}
}

func TestHandlerDeleteMembershipNotifiesTelegram(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	actor := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	m := createMembership(t, mux, resolver, target.Login, "2020-01-01")
	notifier.waitForMessage(t) // discard createMembership's own "alta" notification
	adminToken := testutil.TokenFor(resolver, actor.ID, "admin")

	rec := doRequest(mux, http.MethodDelete, fmt.Sprintf("/api/v1/memberships/%d", m.ID), adminToken, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, actor.Login) || !strings.Contains(msg, target.Login) {
		t.Errorf("expected the notification to name actor and target, got %q", msg)
	}
}

func TestHandlerCreateDueRequiresAdmin(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")

	boardToken := testutil.TokenFor(resolver, 1, "board")
	body := map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"}
	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)
	if rec := doRequest(mux, http.MethodPost, path, boardToken, body); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from recording a due, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandlerCreateDueStartsAMembershipForANewSocio covers the auto-alta
// behavior end to end through the HTTP layer: recording a due for
// someone with no membership at all yet also opens one for them, dated
// from start_date.
func TestHandlerCreateDueStartsAMembershipForANewSocio(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	body := map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"}
	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", target.Login), adminToken, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var due memberships.Due
	if err := json.Unmarshal(rec.Body.Bytes(), &due); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if due.UserLogin != target.Login || due.Year != 2026 {
		t.Errorf("expected user_login %q and year 2026, got %+v", target.Login, due)
	}

	listRec := doRequest(mux, http.MethodGet, fmt.Sprintf("/api/v1/users/%s/memberships", target.Login), adminToken, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", listRec.Code, listRec.Body.String())
	}
	var list []memberships.Membership
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list) != 1 || list[0].StartDate.Format("2006-01-02") != "2026-03-01" {
		t.Errorf("expected a membership started on 2026-03-01, got %+v", list)
	}
}

func TestHandlerCreateDueRejectsMissingFields(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)
	rec := doRequest(mux, http.MethodPost, path, adminToken, map[string]any{"start_date": "2026-03-01"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 missing_fields, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerCreateDueRejectsADuplicateYear(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)

	first := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"})
	if first.Code != http.StatusCreated {
		t.Fatalf("setup create due: %d %s", first.Code, first.Body.String())
	}

	rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"})
	if rec.Code != http.StatusConflict {
		t.Errorf("expected 409 due_already_recorded, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandlerListDuesByUserSelfVersusOthers mirrors licenses.Handler's
// own listByUser test: the target can see their own dues, a different
// plain member can't, and admin/board can see anyone's.
func TestHandlerListDuesByUserSelfVersusOthers(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	other := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", target.Login), adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"})

	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)

	selfToken := testutil.TokenFor(resolver, target.ID, "member")
	if rec := doRequest(mux, http.MethodGet, path, selfToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected the target to view their own dues, got %d: %s", rec.Code, rec.Body.String())
	}

	otherToken := testutil.TokenFor(resolver, other.ID, "member")
	if rec := doRequest(mux, http.MethodGet, path, otherToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected a different plain member to be forbidden, got %d: %s", rec.Code, rec.Body.String())
	}

	boardToken := testutil.TokenFor(resolver, 2, "board")
	if rec := doRequest(mux, http.MethodGet, path, boardToken, nil); rec.Code != http.StatusOK {
		t.Errorf("expected board to view anyone's dues, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerCreateDueNotifiesTelegramWithActorAndYearAndTarget(t *testing.T) {
	mux, resolver, tx, notifier := newHandlerTestServerWithNotifier(t)
	admin := testutil.InsertUser(t, tx, "")
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, admin.ID, "admin")

	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", target.Login), adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	msg := notifier.waitForMessage(t)
	if !strings.Contains(msg, admin.Login) || !strings.Contains(msg, target.Login) {
		t.Errorf("expected the notification to name both actor and target, got %q", msg)
	}
	if !strings.Contains(msg, "2026") {
		t.Errorf("expected the notification to name the year, got %q", msg)
	}
}

func TestHandlerCreateDueRejectsATransactionWithoutADuesAccount(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	body := map[string]any{"year": 2026, "transaction_id": testutil.InsertTransactionOn(t, tx, false, true), "start_date": "2026-03-01"}
	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", target.Login), adminToken, body)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "transaction_not_for_dues") {
		t.Errorf("expected the error code transaction_not_for_dues, got %s", rec.Body.String())
	}
}

// paid_at only comes from the listing: POST's own response (no join)
// leaves it out of the JSON altogether, GET carries it.
func TestHandlerDuesCarryPaidAtOnlyWhenListed(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)

	rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "2026-03-01"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "paid_at") {
		t.Errorf("expected the POST response to leave paid_at out, got %s", rec.Body.String())
	}

	rec = doRequest(mux, http.MethodGet, path, adminToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var list []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list) != 1 || list[0]["paid_at"] == nil {
		t.Errorf("expected the listing to carry paid_at, got %v", list)
	}
}

// POST /users/{login}/dues takes no start_date for someone who is already
// a socio, and answers 400 start_date_required for a first due without one.
func TestHandlerCreateDueStartDateIsOptionalForAnExistingMember(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")

	existing := testutil.InsertUser(t, tx, "")
	if rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/memberships", existing.Login), adminToken,
		map[string]any{"start_date": "2020-01-01"}); rec.Code != http.StatusCreated {
		t.Fatalf("create membership: %d: %s", rec.Code, rec.Body.String())
	}
	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", existing.Login), adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx)})
	if rec.Code != http.StatusCreated {
		t.Errorf("expected 201 without a start_date for an existing member, got %d: %s", rec.Code, rec.Body.String())
	}

	newcomer := testutil.InsertUser(t, tx, "")
	rec = doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", newcomer.Login), adminToken,
		map[string]any{"year": 2026, "transaction_id": testutil.InsertTransaction(t, tx)})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "start_date_required") {
		t.Errorf("expected 400 start_date_required for a first due, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", existing.Login), adminToken,
		map[string]any{"year": 2027, "transaction_id": testutil.InsertTransaction(t, tx), "start_date": "ayer"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_date") {
		t.Errorf("expected a malformed start_date to still be a 400 invalid_date, got %d: %s", rec.Code, rec.Body.String())
	}
}

// A due can be deleted by admin alone. Only the due goes: the transaction that paid it stays in the
// accounting, and so does the membership period that recording it started.
func TestHandlerDeleteDue(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	boardToken := testutil.TokenFor(resolver, 2, "board")
	transactionID := testutil.InsertTransaction(t, tx)

	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", target.Login), adminToken,
		map[string]any{"year": 2026, "transaction_id": transactionID, "start_date": "2026-03-01"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d: %s", rec.Code, rec.Body.String())
	}
	var due memberships.Due
	if err := json.Unmarshal(rec.Body.Bytes(), &due); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/dues/%d", due.ID)

	if rec := doRequest(mux, http.MethodDelete, path, boardToken, nil); rec.Code != http.StatusForbidden {
		t.Errorf("expected board to be forbidden from deleting a due, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodDelete, path, adminToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodDelete, path, adminToken, nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting it twice: %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodDelete, "/api/v1/dues/abc", adminToken, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad id: %d", rec.Code)
	}

	var transactions, periods int
	ctx := context.Background()
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM transactions WHERE id = $1`, transactionID).Scan(&transactions)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE user_id = $1`, target.ID).Scan(&periods)
	if transactions != 1 || periods != 1 {
		t.Errorf("expected the transaction and the membership period to stay, got %d and %d", transactions, periods)
	}
	// The year is free again.
	rec = doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", target.Login), adminToken,
		map[string]any{"year": 2026, "transaction_id": transactionID})
	if rec.Code != http.StatusCreated {
		t.Errorf("recording the due again: %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListDuesForYearIsForAdminAndBoard(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	for role, want := range map[string]int{"admin": http.StatusOK, "board": http.StatusOK, "member": http.StatusForbidden} {
		rec := doRequest(mux, http.MethodGet, "/api/v1/dues?year=2025", testutil.TokenFor(resolver, 1, role), nil)
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", role, rec.Code, want)
		}
	}
	admin := testutil.TokenFor(resolver, 1, "admin")
	if rec := doRequest(mux, http.MethodGet, "/api/v1/dues?year=abc", admin, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad year must be 400, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodGet, "/api/v1/dues", admin, nil); rec.Code != http.StatusOK {
		t.Errorf("the year is optional, got %d", rec.Code)
	}
}

// TestHandlerCreateDueRecordsThePayment covers paying a due without an existing transaction: the
// API writes the transaction (the amount into the asset account, out of the income one), the due
// points at it, and a person with no membership gets one starting on the day of the payment.
func TestHandlerCreateDueRecordsThePayment(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	cash, income := testutil.DuesAccounts(t, tx)
	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)

	rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "account_id": cash, "amount": 40, "occurred_on": "2026-02-03"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var due memberships.Due
	if err := json.Unmarshal(rec.Body.Bytes(), &due); err != nil {
		t.Fatal(err)
	}
	var cashAmount, incomeAmount float64
	var occurred time.Time
	if err := tx.QueryRow(context.Background(), `
		SELECT t.occurred_at,
			(SELECT amount FROM transaction_entries WHERE transaction_id = t.id AND account_id = $2),
			(SELECT amount FROM transaction_entries WHERE transaction_id = t.id AND account_id = $3)
		FROM transactions t WHERE t.id = $1`, due.TransactionID, cash, income).Scan(&occurred, &cashAmount, &incomeAmount); err != nil {
		t.Fatal(err)
	}
	if cashAmount != 40 || incomeAmount != -40 || occurred.Format("2006-01-02") != "2026-02-03" {
		t.Errorf("unexpected transaction: %v %v %v", occurred, cashAmount, incomeAmount)
	}
	var start time.Time
	if err := tx.QueryRow(context.Background(), `SELECT start_date FROM memberships WHERE user_id = $1`, target.ID).Scan(&start); err != nil || start.Format("2006-01-02") != "2026-02-03" {
		t.Errorf("expected a membership from the payment day, got %v (%v)", start, err)
	}

	// The same year again is refused and leaves no second transaction.
	var before int
	_ = tx.QueryRow(context.Background(), `SELECT count(*) FROM transactions`).Scan(&before)
	if rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "account_id": cash, "amount": 40}); rec.Code != http.StatusConflict {
		t.Errorf("expected 409 due_already_recorded, got %d: %s", rec.Code, rec.Body.String())
	}
	var after int
	_ = tx.QueryRow(context.Background(), `SELECT count(*) FROM transactions`).Scan(&after)
	if after != before {
		t.Errorf("a refused due left a transaction behind: %d -> %d", before, after)
	}
}

func TestHandlerCreateDuePaymentRules(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	target := testutil.InsertUser(t, tx, "")
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	cash, income := testutil.DuesAccounts(t, tx)
	path := fmt.Sprintf("/api/v1/users/%s/dues", target.Login)

	for name, tc := range map[string]struct {
		body map[string]any
		want int
	}{
		"both ways":         {map[string]any{"year": 2026, "account_id": cash, "amount": 40, "transaction_id": 1}, http.StatusBadRequest},
		"negative amount":   {map[string]any{"year": 2026, "account_id": cash, "amount": -1}, http.StatusBadRequest},
		"no account":        {map[string]any{"year": 2026, "amount": 40}, http.StatusBadRequest},
		"unknown account":   {map[string]any{"year": 2026, "account_id": 999999999, "amount": 40}, http.StatusBadRequest},
		"not an asset":      {map[string]any{"year": 2026, "account_id": income, "amount": 40}, http.StatusBadRequest},
		"not a dues income": {map[string]any{"year": 2026, "account_id": cash, "amount": 40, "income_account_id": cash}, http.StatusConflict},
	} {
		if rec := doRequest(mux, http.MethodPost, path, adminToken, tc.body); rec.Code != tc.want {
			t.Errorf("%s: expected %d, got %d: %s", name, tc.want, rec.Code, rec.Body.String())
		}
	}
	var second int64
	if err := tx.QueryRow(context.Background(), `INSERT INTO accounts (name, code, type, allows_dues, position) VALUES ('B','TEST-DUES-2','income',true,2) RETURNING id`).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "account_id": cash, "amount": 40}); rec.Code != http.StatusConflict {
		t.Errorf("several dues accounts must ask for income_account_id (409), got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPost, path, adminToken,
		map[string]any{"year": 2026, "account_id": cash, "amount": 40, "income_account_id": second}); rec.Code != http.StatusCreated {
		t.Errorf("naming the income account: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestDueFeesByAge covers the amount of a due, which depends on the age the person turns in the year
// it covers: it is the default when no amount is sent, and a band that costs nothing records the due
// with no transaction and no account.
func TestDueFeesByAge(t *testing.T) {
	mux, resolver, tx := newHandlerTestServer(t)
	adminToken := testutil.TokenFor(resolver, 1, "admin")
	cash, _ := testutil.DuesAccounts(t, tx)
	ctx := context.Background()

	// The seeded bands: 0-10 free, 11-13 10 €, 14-17 20 €, 18 and over 50 €.
	person := func(birthYear int) testutil.TestUser {
		u := testutil.InsertUser(t, tx, "")
		if _, err := tx.Exec(ctx, `UPDATE users SET birth_date = make_date($2, 6, 1) WHERE id = $1`, u.ID, birthYear); err != nil {
			t.Fatal(err)
		}
		return u
	}
	for _, tc := range []struct {
		age  int
		want float64
	}{{0, 0}, {10, 0}, {11, 10}, {13, 10}, {14, 20}, {17, 20}, {18, 50}, {70, 50}} {
		u := person(2026 - tc.age)
		rec := doRequest(mux, http.MethodGet, fmt.Sprintf("/api/v1/users/%s/due-fee?year=2026", u.Login), adminToken, nil)
		var fee memberships.PersonDueFee
		_ = json.Unmarshal(rec.Body.Bytes(), &fee)
		if rec.Code != http.StatusOK || fee.Amount == nil || *fee.Amount != tc.want || fee.Age != tc.age {
			t.Errorf("age %d: got %d %+v, want %v", tc.age, rec.Code, fee, tc.want)
		}
	}

	// With no amount, the due costs what the band says and the payment is recorded.
	teen := person(2026 - 15)
	rec := doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", teen.Login), adminToken,
		map[string]any{"year": 2026, "account_id": cash})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var due memberships.Due
	_ = json.Unmarshal(rec.Body.Bytes(), &due)
	var amount float64
	if err := tx.QueryRow(ctx, `SELECT amount FROM transaction_entries WHERE transaction_id = $1 AND account_id = $2`, due.TransactionID, cash).Scan(&amount); err != nil || amount != 20 {
		t.Errorf("expected the 20 € of the band, got %v (%v)", amount, err)
	}

	// A child pays nothing: the due is recorded with no transaction, and it counts as paid.
	child := person(2026 - 6)
	rec = doRequest(mux, http.MethodPost, fmt.Sprintf("/api/v1/users/%s/dues", child.Login), adminToken,
		map[string]any{"year": 2026})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for a free due, got %d: %s", rec.Code, rec.Body.String())
	}
	due = memberships.Due{}
	_ = json.Unmarshal(rec.Body.Bytes(), &due)
	if due.TransactionID != nil {
		t.Errorf("a free due has no transaction, got %v", *due.TransactionID)
	}
	rec = doRequest(mux, http.MethodGet, fmt.Sprintf("/api/v1/users/%s/dues", child.Login), adminToken, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"year":2026`) {
		t.Errorf("the free due should be listed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDueFeeBandsAreManagedByAdmin(t *testing.T) {
	mux, resolver, _ := newHandlerTestServer(t)
	admin := testutil.TokenFor(resolver, 1, "admin")
	board := testutil.TokenFor(resolver, 1, "board")

	if rec := doRequest(mux, http.MethodGet, "/api/v1/due-fees", board, nil); rec.Code != http.StatusOK {
		t.Errorf("board reads the bands, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodPost, "/api/v1/due-fees", board, map[string]any{"min_age": 0, "amount": 1}); rec.Code != http.StatusForbidden {
		t.Errorf("board cannot create a band, got %d", rec.Code)
	}
	// Overlaps the seeded 18-and-over band.
	if rec := doRequest(mux, http.MethodPost, "/api/v1/due-fees", admin, map[string]any{"min_age": 60, "max_age": 70, "amount": 30}); rec.Code != http.StatusConflict {
		t.Errorf("an overlapping band must be 409, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPost, "/api/v1/due-fees", admin, map[string]any{"min_age": 20, "max_age": 10, "amount": 30}); rec.Code != http.StatusBadRequest {
		t.Errorf("a maximum below the minimum must be 400, got %d", rec.Code)
	}
	if rec := doRequest(mux, http.MethodPost, "/api/v1/due-fees", admin, map[string]any{"min_age": 0, "amount": -3}); rec.Code != http.StatusBadRequest {
		t.Errorf("a negative amount must be 400, got %d", rec.Code)
	}

	// Free the top band, then add a new one in its place and change its amount.
	var list []memberships.DueFee
	rec := doRequest(mux, http.MethodGet, "/api/v1/due-fees", admin, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	top := list[len(list)-1]
	if top.MinAge != 18 || top.MaxAge != nil {
		t.Fatalf("unexpected top band %+v", top)
	}
	rec = doRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/due-fees/%d", top.ID), admin, map[string]any{"min_age": 18, "max_age": 64, "amount": 55})
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodPost, "/api/v1/due-fees", admin, map[string]any{"min_age": 65, "amount": 25}); rec.Code != http.StatusCreated {
		t.Errorf("create: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(mux, http.MethodDelete, "/api/v1/due-fees/999999999", admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting an unknown band must be 404, got %d", rec.Code)
	}
}
