package licenses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/auth"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/httpapi"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
)

// UserLookup translates between a person's login and their numeric id.
// This package's own routes are nested under /users/{login}/licenses,
// but the licenses table is keyed by numeric user id — users.Service
// satisfies this structurally (see main.go's wiring), without licenses
// having to import that package (it can't: users already imports this
// one).
type UserLookup interface {
	UserIDForLogin(ctx context.Context, login string) (int64, error)
	LoginForUserID(ctx context.Context, id int64) (string, error)
}

type Handler struct {
	service       *Service
	authenticator *auth.Authenticator
	users         UserLookup
	notifier      httpapi.MutationNotifier
}

func NewHandler(service *Service, authenticator *auth.Authenticator, users UserLookup, notifier httpapi.MutationNotifier) *Handler {
	return &Handler{service: service, authenticator: authenticator, users: users, notifier: notifier}
}

// actorLogin resolves the calling session's own login, for the "who
// did this" half of a mutation notification — see users.Handler's own
// copy of this same helper. Falls back to a placeholder rather than
// failing the whole request if the lookup itself errors, since a
// notification is never worth failing the actual write over.
func (h *Handler) actorLogin(ctx context.Context) string {
	current, _ := auth.UserFromContext(ctx)
	login, err := h.users.LoginForUserID(ctx, current.ID)
	if err != nil {
		return fmt.Sprintf("user#%d", current.ID)
	}
	return login
}

// POST/PUT/DELETE are admin-only: board can see everyone's licenses
// (read-only, like the rest of a person's data) but not assign, correct,
// or remove one.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/users/{login}/licenses", h.authenticator.Protect(h.listByUser))
	mux.Handle("POST /api/v1/users/{login}/licenses", h.authenticator.Protect(h.create, "admin"))
	mux.Handle("PUT /api/v1/licenses/{id}", h.authenticator.Protect(h.update, "admin"))
	mux.Handle("DELETE /api/v1/licenses/{id}", h.authenticator.Protect(h.delete, "admin"))
	mux.Handle("GET /api/v1/license-types", h.authenticator.Protect(h.listTypes, "admin"))
	mux.Handle("PUT /api/v1/license-types/{id}", h.authenticator.Protect(h.updateType, "admin"))
	mux.Handle("PUT /api/v1/license-types/{id}/prices/{year}", h.authenticator.Protect(h.setPrice, "admin"))
	mux.Handle("DELETE /api/v1/license-types/{id}/prices/{year}", h.authenticator.Protect(h.deletePrice, "admin"))
	mux.Handle("GET /api/v1/licenses", h.authenticator.Protect(h.list, "admin", "board"))
	mux.Handle("POST /api/v1/users/{login}/dues-with-license", h.authenticator.Protect(h.createWithDue, "admin"))
	mux.Handle("POST /api/v1/dues-and-licenses", h.authenticator.Protect(h.collect, "admin"))
	mux.Handle("POST /api/v1/licenses/process", h.authenticator.Protect(h.process, "admin"))
	mux.Handle("PUT /api/v1/licenses/{id}/progress", h.authenticator.Protect(h.setProgress, "admin"))
	mux.Handle("PUT /api/v1/licenses/{id}/payment", h.authenticator.Protect(h.setPayment, "admin"))
	mux.Handle("DELETE /api/v1/licenses/{id}/payment", h.authenticator.Protect(h.clearPayment, "admin"))
}

// writeRuleError answers the errors of the rules about extensions, prices,
// progress and payment, shared by several routes; it reports whether err was
// one of them.
func writeRuleError(w http.ResponseWriter, err error) bool {
	status, code := 0, ""
	switch {
	case errors.Is(err, ErrLicenseInYear):
		status, code = http.StatusConflict, "license_in_year"
	case errors.Is(err, ErrInvalidExtension):
		status, code = http.StatusBadRequest, "invalid_extension"
	case errors.Is(err, ErrExtendedNotProcessed):
		status, code = http.StatusConflict, "extended_not_processed"
	case errors.Is(err, ErrNotAnExtension):
		status, code = http.StatusConflict, "not_an_extension"
	case errors.Is(err, ErrAlreadyExtended):
		status, code = http.StatusConflict, "already_extended"
	case errors.Is(err, ErrPriceNotAllowed):
		status, code = http.StatusBadRequest, "price_not_allowed"
	case errors.Is(err, ErrInvalidPrice):
		status, code = http.StatusBadRequest, "invalid_price"
	case errors.Is(err, ErrNoPriceForYear):
		status, code = http.StatusConflict, "no_price_for_year"
	case errors.Is(err, ErrAgeOutOfRange):
		status, code = http.StatusConflict, "age_out_of_range"
	case errors.Is(err, ErrInvalidAgeRange):
		status, code = http.StatusBadRequest, "invalid_age_range"
	case errors.Is(err, ErrExtensionNotDearer):
		status, code = http.StatusConflict, "extension_not_dearer"
	case errors.Is(err, ErrSelfExtension):
		status, code = http.StatusBadRequest, "self_extension"
	case errors.Is(err, ErrDeliveredNotProcessed):
		status, code = http.StatusConflict, "delivered_not_processed"
	case errors.Is(err, ErrDueNotPaid):
		status, code = http.StatusConflict, "due_not_paid"
	case errors.Is(err, ErrOnLeave):
		status, code = http.StatusConflict, "on_leave"
	case errors.Is(err, ErrPaymentRequired):
		status, code = http.StatusBadRequest, "payment_required"
	case errors.Is(err, ErrNotDeliverable):
		status, code = http.StatusConflict, "license_not_deliverable"
	case errors.Is(err, ErrNotPaid):
		status, code = http.StatusConflict, "license_not_paid"
	case errors.Is(err, ErrAlreadyPaid):
		status, code = http.StatusConflict, "license_already_paid"
	case errors.Is(err, ErrUnknownAccount):
		status, code = http.StatusBadRequest, "unknown_account"
	case errors.Is(err, ErrAccountNotAsset):
		status, code = http.StatusBadRequest, "account_not_asset"
	case errors.Is(err, ErrAccountHasChildren):
		status, code = http.StatusConflict, "account_has_children"
	case errors.Is(err, ErrNoLicenseAccount):
		status, code = http.StatusConflict, "no_license_account"
	case errors.Is(err, ErrIncomeAccountRequired):
		status, code = http.StatusConflict, "income_account_required"
	case errors.Is(err, ErrNotLicenseAccount):
		status, code = http.StatusConflict, "not_a_license_account"
	case errors.Is(err, ErrNothingToPay):
		status, code = http.StatusConflict, "nothing_to_pay"
	case errors.Is(err, ErrHasExtension):
		status, code = http.StatusConflict, "license_has_extension"
	case errors.Is(err, ErrAlreadyProcessed):
		status, code = http.StatusConflict, "license_already_processed"
	case errors.Is(err, ErrNotProcessable):
		status, code = http.StatusConflict, "license_not_processable"
	case errors.Is(err, ErrNoFederationAccount):
		status, code = http.StatusConflict, "no_federation_account"
	case errors.Is(err, ErrNoLicenses):
		status, code = http.StatusBadRequest, "missing_fields"
	case errors.Is(err, ErrUnknownTransaction):
		status, code = http.StatusBadRequest, "unknown_transaction"
	case errors.Is(err, ErrTransactionNotForLicenses):
		status, code = http.StatusConflict, "transaction_not_for_licenses"
	default:
		return false
	}
	httpapi.WriteError(w, status, code, err.Error())
	return true
}

// parseOptionalDate reads a YYYY-MM-DD string that may be null or empty.
func parseOptionalDate(s *string) (*time.Time, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	t, err := time.Parse("2006-01-02", *s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func fmtOptionalDate(t *time.Time) string {
	if t == nil {
		return "—"
	}
	return t.Format("2006-01-02")
}

func (h *Handler) updateType(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be numeric")
		return
	}
	var body struct {
		MinAge         *int    `json:"min_age"`
		MaxAge         *int    `json:"max_age"`
		ExtendableFrom []int64 `json:"extendable_from"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	before, beforeErr := h.service.GetType(r.Context(), id)
	lt, err := h.service.UpdateType(r.Context(), id, UpdateTypeInput{
		MinAge: body.MinAge, MaxAge: body.MaxAge, ExtendableFrom: body.ExtendableFrom,
	})
	if errors.Is(err, ErrTypeNotFound) {
		if beforeErr != nil {
			httpapi.WriteError(w, http.StatusNotFound, "not_found", "license type not found")
		} else {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid_license_type", "extendable_from names a type that does not exist")
		}
		return
	}
	if writeRuleError(w, err) {
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not update license type")
		return
	}
	if beforeErr == nil {
		if diff := httpapi.DiffFields(before, lt, "MinAge", "MaxAge", "ExtendableFrom"); len(diff) > 0 {
			httpapi.NotifyAsync(h.notifier, fmt.Sprintf("✏️ %s ha editado el tipo de licencia «%s»:\n%s",
				h.actorLogin(r.Context()), lt.Name, strings.Join(diff, "\n")))
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, lt)
}

func (h *Handler) setPrice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Price *float64 `json:"price"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Price == nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "a body with a price is required")
		return
	}
	h.savePrice(w, r, body.Price)
}

func (h *Handler) deletePrice(w http.ResponseWriter, r *http.Request) {
	h.savePrice(w, r, nil)
}

func (h *Handler) savePrice(w http.ResponseWriter, r *http.Request, price *float64) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be numeric")
		return
	}
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil || year < 1900 || year > 2200 {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_year", "year must be between 1900 and 2200")
		return
	}
	lt, err := h.service.SetPrice(r.Context(), id, year, price)
	if errors.Is(err, ErrTypeNotFound) {
		httpapi.WriteError(w, http.StatusNotFound, "not_found", "license type not found")
		return
	}
	if writeRuleError(w, err) {
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not set the price")
		return
	}
	text := "ha quitado el precio"
	if price != nil {
		text = fmt.Sprintf("ha puesto el precio en %.2f €", *price)
	}
	httpapi.NotifyAsync(h.notifier, fmt.Sprintf("💶 %s %s de la licencia «%s» para %d.", h.actorLogin(r.Context()), text, lt.Name, year))
	httpapi.WriteJSON(w, http.StatusOK, lt)
}

// list is the club's view of every license, for the people who handle them
// (admin writes, board reads): ?year= and ?pending=payment|processing|delivery.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	var f Filter
	if v := r.URL.Query().Get("year"); v != "" {
		year, err := strconv.Atoi(v)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid_year", "year must be numeric")
			return
		}
		f.Year = year
	}
	switch p := r.URL.Query().Get("pending"); p {
	case "", "payment", "processing", "delivery":
		f.Pending = p
	default:
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_pending", "pending must be payment, processing or delivery")
		return
	}
	list, err := h.service.List(r.Context(), f)
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not list licenses")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, list)
}

// licenseAndOwner reads the license of the {id} segment and its owner's login
// for the routes that change one, answering the error itself when it can't.
func (h *Handler) licenseAndOwner(w http.ResponseWriter, r *http.Request) (License, string, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be numeric")
		return License{}, "", false
	}
	l, err := h.service.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		httpapi.WriteError(w, http.StatusNotFound, "not_found", "license not found")
		return License{}, "", false
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not read license")
		return License{}, "", false
	}
	login, err := h.users.LoginForUserID(r.Context(), l.UserID)
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not resolve license owner")
		return License{}, "", false
	}
	return l, login, true
}

func (h *Handler) setProgress(w http.ResponseWriter, r *http.Request) {
	before, login, ok := h.licenseAndOwner(w, r)
	if !ok {
		return
	}
	var body struct {
		ProcessedOn *string `json:"processed_on"`
		DeliveredOn *string `json:"delivered_on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	processedOn, err1 := parseOptionalDate(body.ProcessedOn)
	deliveredOn, err2 := parseOptionalDate(body.DeliveredOn)
	if err1 != nil || err2 != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "processed_on and delivered_on must be YYYY-MM-DD or null")
		return
	}
	l, err := h.service.SetProgress(r.Context(), before.ID, processedOn, deliveredOn)
	if writeRuleError(w, err) {
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not update license")
		return
	}
	l.UserLogin = login
	if diff := httpapi.DiffFields(before, l, "ProcessedOn", "DeliveredOn"); len(diff) > 0 {
		httpapi.NotifyAsync(h.notifier, fmt.Sprintf("📮 %s ha cambiado el estado de la licencia «%s» de %s (tramitada: %s, entregada: %s).",
			h.actorLogin(r.Context()), l.Type, login, fmtOptionalDate(l.ProcessedOn), fmtOptionalDate(l.DeliveredOn)))
	}
	httpapi.WriteJSON(w, http.StatusOK, l)
}

// process marks a batch of licenses as processed and records what the federation is paid for them.
func (h *Handler) process(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LicenseIDs []int64 `json:"license_ids"`
		AccountID  int64   `json:"account_id"`
		Amount     float64 `json:"amount"`
		OccurredOn *string `json:"occurred_on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	occurredOn, err := parseOptionalDate(body.OccurredOn)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "occurred_on must be YYYY-MM-DD")
		return
	}
	in := ProcessInput{LicenseIDs: body.LicenseIDs, AccountID: body.AccountID, Amount: body.Amount}
	if occurredOn != nil {
		in.OccurredOn = *occurredOn
	}
	list, transactionID, err := h.service.Process(r.Context(), in)
	if errors.Is(err, ErrNotFound) {
		httpapi.WriteError(w, http.StatusNotFound, "not_found", "license not found")
		return
	}
	if writeRuleError(w, err) {
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not process licenses")
		return
	}
	httpapi.NotifyAsync(h.notifier, fmt.Sprintf("📮 %s ha marcado como tramitadas %d licencias y apuntado el pago de %.2f € a la federación.",
		h.actorLogin(r.Context()), len(list), body.Amount))
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"processed": len(list), "transaction_id": transactionID})
}

func (h *Handler) setPayment(w http.ResponseWriter, r *http.Request) {
	before, login, ok := h.licenseAndOwner(w, r)
	if !ok {
		return
	}
	var body struct {
		TransactionID   *int64  `json:"transaction_id"`
		AccountID       *int64  `json:"account_id"`
		IncomeAccountID *int64  `json:"income_account_id"`
		OccurredOn      *string `json:"occurred_on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	if (body.TransactionID == nil) == (body.AccountID == nil) {
		httpapi.WriteError(w, http.StatusBadRequest, "missing_fields", "exactly one of transaction_id and account_id is required")
		return
	}
	if body.TransactionID != nil {
		h.savePayment(w, r, before, login, body.TransactionID)
		return
	}
	occurredOn, err := parseOptionalDate(body.OccurredOn)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "occurred_on must be YYYY-MM-DD")
		return
	}
	in := RecordPaymentInput{AccountID: *body.AccountID, IncomeAccountID: body.IncomeAccountID}
	if occurredOn != nil {
		in.OccurredOn = *occurredOn
	}
	l, err := h.service.RecordPayment(r.Context(), before.ID, in)
	if writeRuleError(w, err) {
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not record the payment")
		return
	}
	l.UserLogin = login
	httpapi.NotifyAsync(h.notifier, fmt.Sprintf("💶 %s ha cobrado la licencia «%s» de %s (%.2f €) y la ha anotado en la contabilidad.",
		h.actorLogin(r.Context()), l.Type, login, *l.Price))
	httpapi.WriteJSON(w, http.StatusOK, l)
}

func (h *Handler) clearPayment(w http.ResponseWriter, r *http.Request) {
	before, login, ok := h.licenseAndOwner(w, r)
	if !ok {
		return
	}
	h.savePayment(w, r, before, login, nil)
}

func (h *Handler) savePayment(w http.ResponseWriter, r *http.Request, before License, login string, transactionID *int64) {
	l, err := h.service.SetPayment(r.Context(), before.ID, transactionID)
	if writeRuleError(w, err) {
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not update license")
		return
	}
	l.UserLogin = login
	what := "ha anotado el pago"
	if transactionID == nil {
		what = "ha quitado el pago"
	}
	httpapi.NotifyAsync(h.notifier, fmt.Sprintf("💶 %s %s de la licencia «%s» de %s.",
		h.actorLogin(r.Context()), what, l.Type, login))
	httpapi.WriteJSON(w, http.StatusOK, l)
}

// resolveUserLogin looks up the numeric id behind a {login} path
// segment. Any failure — malformed, or simply nobody by that login — is
// reported the same way (404): this package only needs to know whether
// the lookup succeeded, not why it didn't.
func (h *Handler) resolveUserLogin(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := h.users.UserIDForLogin(r.Context(), r.PathValue("login"))
	if err != nil {
		httpapi.WriteError(w, http.StatusNotFound, "not_found", "user not found")
		return 0, false
	}
	return id, true
}

// listTypes is admin-only, matching create: the catalog only exists to
// populate the "assign a license" form.
func (h *Handler) listTypes(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListTypes(r.Context())
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not list license types")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, list)
}

func (h *Handler) listByUser(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("login")
	userID, ok := h.resolveUserLogin(w, r)
	if !ok {
		return
	}
	current, _ := auth.UserFromContext(r.Context())
	if !current.HasAnyRole("admin", "board") && current.ID != userID {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden", "members can only view their own license history")
		return
	}
	list, err := h.service.ListByUser(r.Context(), userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not list licenses")
		return
	}
	for i := range list {
		list[i].UserLogin = login
	}
	httpapi.WriteJSON(w, http.StatusOK, list)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("login")
	userID, ok := h.resolveUserLogin(w, r)
	if !ok {
		return
	}
	var body struct {
		LicenseTypeID int64    `json:"license_type_id"`
		OtherDetail   *string  `json:"other_detail"`
		Year          int      `json:"year"`
		TransactionID *int64   `json:"transaction_id"`
		ExtendsID     *int64   `json:"extends_license_id"`
		Price         *float64 `json:"price"`
		ProcessedOn   *string  `json:"processed_on"`
		DeliveredOn   *string  `json:"delivered_on"`
		// The payment, recorded in the accounting while the license is created.
		AccountID       int64  `json:"account_id"`
		IncomeAccountID *int64 `json:"income_account_id"`
		PaidOn          string `json:"occurred_on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	if body.LicenseTypeID == 0 || body.Year == 0 {
		httpapi.WriteError(w, http.StatusBadRequest, "missing_fields", "license_type_id and year are required")
		return
	}
	processedOn, err1 := parseOptionalDate(body.ProcessedOn)
	deliveredOn, err2 := parseOptionalDate(body.DeliveredOn)
	if err1 != nil || err2 != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "processed_on and delivered_on must be YYYY-MM-DD")
		return
	}

	var payment *RecordPaymentInput
	if body.AccountID != 0 {
		payment = &RecordPaymentInput{AccountID: body.AccountID, IncomeAccountID: body.IncomeAccountID}
		if body.PaidOn != "" {
			var err error
			if payment.OccurredOn, err = time.Parse("2006-01-02", body.PaidOn); err != nil {
				httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "occurred_on must be YYYY-MM-DD")
				return
			}
		}
	}
	l, err := h.service.Create(r.Context(), CreateInput{
		UserID: userID, LicenseTypeID: body.LicenseTypeID, OtherDetail: body.OtherDetail,
		Year: body.Year, TransactionID: body.TransactionID, Payment: payment,
		ExtendsLicenseID: body.ExtendsID, Price: body.Price, ProcessedOn: processedOn, DeliveredOn: deliveredOn,
	})
	if writeRuleError(w, err) {
		return
	}
	if errors.Is(err, ErrNotActiveMember) {
		httpapi.WriteError(w, http.StatusConflict, "not_active_member", err.Error())
		return
	}
	if errors.Is(err, ErrTypeNotFound) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_license_type", err.Error())
		return
	}
	if errors.Is(err, ErrOtherDetailRequired) || errors.Is(err, ErrOtherDetailNotAllowed) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_other_detail", err.Error())
		return
	}
	if errors.Is(err, ErrUnknownTransaction) {
		httpapi.WriteError(w, http.StatusBadRequest, "unknown_transaction", err.Error())
		return
	}
	if errors.Is(err, ErrTransactionNotForLicenses) {
		httpapi.WriteError(w, http.StatusConflict, "transaction_not_for_licenses", err.Error())
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not create license")
		return
	}
	l.UserLogin = login
	httpapi.NotifyAsync(h.notifier, fmt.Sprintf("🆕 %s ha asignado la licencia «%s» a %s (año %d).",
		h.actorLogin(r.Context()), l.Type, login, l.Year))
	httpapi.WriteJSON(w, http.StatusCreated, l)
}

// createWithDue records an annual due and a license of the club paid in one transaction.
func (h *Handler) createWithDue(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("login")
	userID, ok := h.resolveUserLogin(w, r)
	if !ok {
		return
	}
	var body struct {
		Year                   int      `json:"year"`
		Amount                 *float64 `json:"amount"`
		AccountID              int64    `json:"account_id"`
		IncomeAccountID        *int64   `json:"income_account_id"`
		LicenseTypeID          int64    `json:"license_type_id"`
		LicenseIncomeAccountID *int64   `json:"license_income_account_id"`
		OccurredOn             *string  `json:"occurred_on"`
		StartDate              *string  `json:"start_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	if body.Year == 0 || body.LicenseTypeID == 0 || body.AccountID == 0 {
		httpapi.WriteError(w, http.StatusBadRequest, "missing_fields", "year, license_type_id and account_id are required")
		return
	}
	occurredOn, err1 := parseOptionalDate(body.OccurredOn)
	startDate, err2 := parseOptionalDate(body.StartDate)
	if err1 != nil || err2 != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "occurred_on and start_date must be YYYY-MM-DD")
		return
	}
	in := DueWithLicenseInput{
		UserID: userID, Year: body.Year, LicenseTypeID: body.LicenseTypeID,
		LicenseIncomeAccountID: body.LicenseIncomeAccountID,
		Due: memberships.DuePaymentInput{
			Amount: body.Amount, AccountID: body.AccountID, IncomeAccountID: body.IncomeAccountID,
		},
	}
	if occurredOn != nil {
		in.Due.OccurredOn = *occurredOn
	}
	if startDate != nil {
		in.StartDate = *startDate
	}
	due, l, err := h.service.RecordDueWithLicense(r.Context(), in)
	if memberships.WriteDueError(w, err) || writeRuleError(w, err) {
		return
	}
	if errors.Is(err, ErrNotActiveMember) {
		httpapi.WriteError(w, http.StatusConflict, "not_active_member", err.Error())
		return
	}
	if errors.Is(err, ErrTypeNotFound) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_license_type", err.Error())
		return
	}
	if errors.Is(err, ErrOtherDetailRequired) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_other_detail", err.Error())
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not record due and license")
		return
	}
	due.UserLogin, l.UserLogin = login, login
	httpapi.NotifyAsync(h.notifier, fmt.Sprintf("🆕 %s ha registrado la cuota de %d y la licencia «%s» de %s.",
		h.actorLogin(r.Context()), due.Year, l.Type, login))
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"due": due, "license": l})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be numeric")
		return
	}
	var body struct {
		LicenseTypeID int64   `json:"license_type_id"`
		OtherDetail   *string `json:"other_detail"`
		Year          int     `json:"year"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	if body.LicenseTypeID == 0 || body.Year == 0 {
		httpapi.WriteError(w, http.StatusBadRequest, "missing_fields", "license_type_id and year are both required")
		return
	}
	// Fetched before applying anything, purely to describe exactly what
	// changed in the mutation notification below (see auditableFields)
	// — a failure here isn't reason enough to fail the actual edit, so
	// it's only ever consulted if it succeeded.
	before, beforeErr := h.service.Get(r.Context(), id)

	l, err := h.service.Update(r.Context(), id, UpdateInput{
		LicenseTypeID: body.LicenseTypeID, OtherDetail: body.OtherDetail, Year: body.Year,
	})
	if errors.Is(err, ErrNotFound) {
		httpapi.WriteError(w, http.StatusNotFound, "not_found", "license not found")
		return
	}
	if errors.Is(err, ErrTypeNotFound) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_license_type", err.Error())
		return
	}
	if errors.Is(err, ErrOtherDetailRequired) || errors.Is(err, ErrOtherDetailNotAllowed) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_other_detail", err.Error())
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not update license")
		return
	}
	login, err := h.users.LoginForUserID(r.Context(), l.UserID)
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not resolve license owner")
		return
	}
	l.UserLogin = login
	if beforeErr == nil {
		if diff := httpapi.DiffFields(before, l, auditableFields...); len(diff) > 0 {
			httpapi.NotifyAsync(h.notifier, fmt.Sprintf("✏️ %s ha editado la licencia de %s:\n%s",
				h.actorLogin(r.Context()), login, strings.Join(diff, "\n")))
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, l)
}

// auditableFields are the License fields update's own mutation
// notification diffs (see httpapi.DiffFields). Type stands in for
// UpdateInput's own LicenseTypeID/OtherDetail pair: Type is already the
// human-readable label computed from both ("<catalog name>" normally,
// "<catalog name>: <other_detail>" for the "Otra" escape hatch), so
// diffing it instead of the raw numeric LicenseTypeID keeps the
// notification readable, and still shows an OtherDetail-only change
// (a corrected "Otra" detail with the same LicenseTypeID) since that
// changes Type's own text too.
var auditableFields = []string{"Type", "Year"}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be numeric")
		return
	}
	// Fetched before deleting, purely so the mutation notification below
	// can still name the license and its owner afterward — there's
	// nothing left to look up once Delete succeeds.
	target, targetErr := h.service.Get(r.Context(), id)

	err = h.service.Delete(r.Context(), id)
	if writeRuleError(w, err) {
		return
	}
	if errors.Is(err, ErrNotFound) {
		httpapi.WriteError(w, http.StatusNotFound, "not_found", "license not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not delete license")
		return
	}
	if targetErr == nil {
		if login, loginErr := h.users.LoginForUserID(r.Context(), target.UserID); loginErr == nil {
			httpapi.NotifyAsync(h.notifier, fmt.Sprintf("🗑️ %s ha borrado la licencia «%s» de %s.",
				h.actorLogin(r.Context()), target.Type, login))
		}
	}
	httpapi.WriteJSON(w, http.StatusNoContent, nil)
}

// collect records the dues and licenses of several people paid at once, in one transaction.
func (h *Handler) collect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TransactionID          *int64  `json:"transaction_id"`
		OccurredAt             *string `json:"occurred_at"`
		AccountID              int64   `json:"account_id"`
		OccurredOn             *string `json:"occurred_on"`
		Description            string  `json:"description"`
		DuesIncomeAccountID    *int64  `json:"dues_income_account_id"`
		LicenseIncomeAccountID *int64  `json:"license_income_account_id"`
		People                 []struct {
			Login            string   `json:"login"`
			Year             int      `json:"year"`
			Due              *float64 `json:"due"`
			LicenseTypeID    *int64   `json:"license_type_id"`
			ExtendsLicenseID *int64   `json:"extends_license_id"`
			LicenseID        *int64   `json:"license_id"`
		} `json:"people"`
		Lines []struct {
			AccountID int64   `json:"account_id"`
			Amount    float64 `json:"amount"`
		} `json:"lines"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_body", "malformed JSON body")
		return
	}
	in := CollectInput{
		TransactionID: body.TransactionID, AccountID: body.AccountID, Description: strings.TrimSpace(body.Description),
		DuesIncomeAccountID: body.DuesIncomeAccountID, LicenseIncomeAccountID: body.LicenseIncomeAccountID,
	}
	if in.AccountID == 0 || in.Description == "" || len(body.People) == 0 {
		httpapi.WriteError(w, http.StatusBadRequest, "missing_fields", "account_id, description and people are required")
		return
	}
	occurredOn, err := parseOptionalDate(body.OccurredOn)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "occurred_on must be YYYY-MM-DD")
		return
	}
	if occurredOn != nil {
		in.OccurredOn = *occurredOn
	}
	if body.OccurredAt != nil {
		if in.OccurredAt, err = time.Parse(time.RFC3339, *body.OccurredAt); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid_date", "occurred_at must be RFC 3339")
			return
		}
	}
	var who []string
	for _, p := range body.People {
		if p.Year == 0 || (p.Due == nil && p.LicenseTypeID == nil && p.LicenseID == nil) ||
			(p.LicenseTypeID != nil && p.LicenseID != nil) {
			httpapi.WriteError(w, http.StatusBadRequest, "missing_fields", "each person needs a year and a due, a license_type_id or a license_id")
			return
		}
		userID, err := h.users.UserIDForLogin(r.Context(), p.Login)
		if err != nil {
			httpapi.WriteError(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		in.People = append(in.People, CollectPerson{
			Login: p.Login, UserID: userID, Year: p.Year, Due: p.Due,
			LicenseTypeID: p.LicenseTypeID, ExtendsLicenseID: p.ExtendsLicenseID, LicenseID: p.LicenseID,
		})
		who = append(who, p.Login)
	}
	for _, line := range body.Lines {
		in.Lines = append(in.Lines, CollectLine{AccountID: line.AccountID, Amount: line.Amount})
	}

	transactionID, err := h.service.Collect(r.Context(), in)
	switch {
	case memberships.WriteDueError(w, err), writeRuleError(w, err):
	case errors.Is(err, ErrNotActiveMember):
		httpapi.WriteError(w, http.StatusConflict, "not_active_member", err.Error())
	case errors.Is(err, ErrTypeNotFound):
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_license_type", err.Error())
	case errors.Is(err, ErrOtherDetailRequired):
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_other_detail", err.Error())
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrNoLicenseOfTheirs), errors.Is(err, ErrNoSuchTransaction):
		httpapi.WriteError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrNothingCollected):
		httpapi.WriteError(w, http.StatusBadRequest, "invalid_amount", err.Error())
	case err != nil:
		httpapi.WriteError(w, http.StatusInternalServerError, "internal_error", "could not record dues and licenses")
	default:
		httpapi.NotifyAsync(h.notifier, fmt.Sprintf("🆕 %s ha registrado cuotas o licencias de %s.",
			h.actorLogin(r.Context()), strings.Join(who, ", ")))
		httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"transaction_id": transactionID})
	}
}
