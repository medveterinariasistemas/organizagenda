package api

import (
	"errors"
	"log/slog"
	"net/http"

	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
	"organizagenda/internal/observability"
	"organizagenda/internal/onboarding"
	appruntime "organizagenda/internal/runtime"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
	"organizagenda/internal/supabaseauth"
)

type API struct {
	db         *store.Store
	sessions   *identity.Sessions
	accounts   *identity.Service
	business   *business.Service
	catalog    *catalog.Service
	crm        *crm.Service
	scheduling *scheduling.Service
	messaging  *messaging.Service
	onboarding *onboarding.Service

	supabase       *supabaseauth.Client
	publishableKey string
	emailHook      http.Handler
}

func New(db *store.Store, sessions *identity.Sessions, options ...Option) http.Handler {
	api := &API{db: db, sessions: sessions, accounts: &identity.Service{DB: db}, business: &business.Service{DB: db},
		catalog: &catalog.Service{DB: db}, crm: &crm.Service{DB: db, Clock: clock.Real{}}, scheduling: &scheduling.Service{DB: db, Clock: clock.Real{}},
		messaging:  &messaging.Service{DB: db, Graph: messaging.NewGraph(messaging.EnvironmentSecrets{}), Clock: clock.Real{}},
		onboarding: &onboarding.Service{DB: db, Clock: clock.Real{}}}
	for _, option := range options {
		option(api)
	}
	mux := http.NewServeMux()
	mux.Handle("/health/", appruntime.HealthHandler(db.Ready))
	mux.HandleFunc("POST /api/v1/sessions", api.passwordAuthOff(api.login))
	api.registerAuth(mux)
	mux.Handle("GET /api/v1/me", api.protect(true, false, api.me))
	mux.Handle("POST /api/v1/me/password", api.passwordAuthOff(api.protect(true, false, api.changePassword).ServeHTTP))
	mux.Handle("DELETE /api/v1/sessions/current", api.protect(true, false, api.logout))
	mux.Handle("GET /api/v1/businesses", api.protect(false, false, api.workspaces))
	mux.Handle("GET /api/v1/admin/accounts", api.protect(false, true, api.listAccounts))
	mux.Handle("POST /api/v1/admin/accounts", api.protect(false, true, api.createAccount))
	mux.Handle("PATCH /api/v1/admin/accounts/{id}", api.protect(false, true, api.activateAccount))
	mux.Handle("POST /api/v1/admin/accounts/{id}/reset-password", api.protect(false, true, api.resetPassword))
	mux.Handle("GET /api/v1/admin/businesses", api.protect(false, true, api.listBusinesses))
	mux.Handle("POST /api/v1/admin/businesses", api.protect(false, true, api.createBusiness))
	mux.Handle("PATCH /api/v1/admin/businesses/{id}", api.protect(false, true, api.activateBusiness))
	mux.Handle("GET /api/v1/admin/memberships", api.protect(false, true, api.listMemberships))
	mux.Handle("POST /api/v1/admin/memberships", api.protect(false, true, api.assignMembership))
	mux.Handle("DELETE /api/v1/admin/memberships/{id}", api.protect(false, true, api.removeMembership))
	api.registerProfessionals(mux)
	api.registerServices(mux)
	api.registerClients(mux)
	api.registerWeekly(mux)
	api.registerBlocks(mux)
	api.registerAvailability(mux)
	api.registerAppointments(mux)
	api.registerSchedulingQueries(mux)
	api.registerSegments(mux)
	api.registerIndicators(mux)
	api.registerWhatsApp(mux)
	api.registerConsents(mux)
	api.registerCommunicationHistory(mux)
	api.registerCampaigns(mux)
	api.registerReactivation(mux)
	api.registerReminders(mux)
	api.registerWebhooks(mux)
	api.registerProduct(mux)
	api.registerProspecting(mux)
	api.registerOperations(mux)
	api.registerClientErrors(mux)
	api.registerGrowth(mux)
	mux.HandleFunc("/", httpapi.NotFound)
	return httpapi.Middleware(mux)
}

type authenticatedHandler func(http.ResponseWriter, *http.Request, identity.Session)

func (a *API) protect(allowPending, administrator bool, next authenticatedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := a.sessions.AuthenticateRequest(r)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if !allowPending {
			if err := session.RequireOperational(); err != nil {
				a.fail(w, r, err)
				return
			}
		}
		if administrator && !session.Account.Administrator {
			a.fail(w, r, identity.ErrForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := a.sessions.CheckMutation(r, session); err != nil {
				a.fail(w, r, err)
				return
			}
		}
		next(w, r, session)
	})
}

// organizer restringe a rota à organizadora de agendas do negócio (CRM, campanhas,
// reativação, WhatsApp e lembretes automáticos).
func (a *API) organizer(next authenticatedHandler) authenticatedHandler {
	return func(w http.ResponseWriter, r *http.Request, session identity.Session) {
		if err := business.RequireOrganizer(r.Context(), a.db, session.Account.ID, r.PathValue("business_id")); err != nil {
			a.fail(w, r, err)
			return
		}
		next(w, r, session)
	}
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var validation *scheduling.ValidationError
	if errors.As(err, &validation) {
		httpapi.WriteProblemResponse(w, r, httpapi.Problem{Status: http.StatusUnprocessableEntity, Code: "invalid_input", FieldErrors: validation.Fields})
		return
	}
	var reservation *scheduling.ReservationConflict
	if errors.As(err, &reservation) {
		conflicts := make([]httpapi.Conflict, len(reservation.Appointments))
		for i, item := range reservation.Appointments {
			conflicts[i] = httpapi.Conflict{ID: item.ID, Start: item.Start, End: item.End}
		}
		httpapi.WriteProblemResponse(w, r, httpapi.Problem{Status: http.StatusConflict, Code: "appointment_conflict", Conflicts: conflicts})
		return
	}
	var availabilityConflict *scheduling.AvailabilityConflict
	if errors.As(err, &availabilityConflict) {
		conflicts := make([]httpapi.Conflict, len(availabilityConflict.Appointments))
		for i, item := range availabilityConflict.Appointments {
			conflicts[i] = httpapi.Conflict{ID: item.ID, Start: item.Start, End: item.End}
		}
		httpapi.WriteProblemResponse(w, r, httpapi.Problem{Status: http.StatusConflict, Code: "availability_conflict", Conflicts: conflicts})
		return
	}
	status, code := identity.SessionProblem(err)
	switch {
	case errors.Is(err, messaging.ErrWebhookAuthentication):
		status, code = http.StatusUnauthorized, "webhook_authentication_failed"
	case errors.Is(err, messaging.ErrWebhookPayload):
		status, code = http.StatusBadRequest, "invalid_webhook_payload"
	case errors.Is(err, messaging.ErrWebhookConflict):
		status, code = http.StatusConflict, "webhook_event_conflict"
	case errors.Is(err, messaging.ErrRemindersNotConfigured):
		status, code = http.StatusConflict, "reminders_not_configured"
	case errors.Is(err, messaging.ErrReactivationNotConfigured):
		status, code = http.StatusConflict, "reactivation_not_configured"
	case errors.Is(err, messaging.ErrTemplateUnavailable):
		status, code = http.StatusConflict, "template_unavailable"
	case errors.Is(err, messaging.ErrChannelUnavailable):
		status, code = http.StatusConflict, "channel_unavailable"
	case errors.Is(err, messaging.ErrEmptyAudience):
		status, code = http.StatusUnprocessableEntity, "empty_audience"
	case errors.Is(err, messaging.ErrCampaignState):
		status, code = http.StatusConflict, "campaign_state_conflict"
	case errors.Is(err, messaging.ErrProvider), errors.Is(err, messaging.ErrSecret):
		status, code = http.StatusServiceUnavailable, "whatsapp_provider_unavailable"
	case errors.Is(err, messaging.ErrNotConfigured):
		status, code = http.StatusConflict, "whatsapp_not_configured"
	case errors.Is(err, messaging.ErrInvalidInput):
		status, code = http.StatusUnprocessableEntity, "invalid_input"
	case errors.Is(err, messaging.ErrVersionConflict):
		status, code = http.StatusConflict, "version_conflict"
	case errors.Is(err, messaging.ErrDestinationChanged):
		status, code = http.StatusConflict, "destination_changed"
	case errors.Is(err, store.ErrIdempotencyConflict):
		status, code = http.StatusConflict, "idempotency_conflict"
	case errors.Is(err, store.ErrInvalidIdempotency):
		status, code = http.StatusUnprocessableEntity, "invalid_idempotency"
	case errors.Is(err, onboarding.ErrAccountNotFound):
		status, code = http.StatusForbidden, "account_not_found"
	case errors.Is(err, onboarding.ErrEmailNotConfirmed):
		status, code = http.StatusForbidden, "email_not_confirmed"
	case errors.Is(err, onboarding.ErrInvalidInput):
		status, code = http.StatusUnprocessableEntity, "invalid_input"
	case errors.Is(err, onboarding.ErrDuplicateLogin):
		status, code = http.StatusConflict, "duplicate_login"
	case errors.Is(err, onboarding.ErrRateLimited):
		status, code = http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, onboarding.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, onboarding.ErrStateConflict):
		status, code = http.StatusConflict, "invitation_state_conflict"
	case errors.Is(err, onboarding.ErrVersionConflict):
		status, code = http.StatusConflict, "version_conflict"
	case errors.Is(err, onboarding.ErrAlreadyMember):
		status, code = http.StatusConflict, "already_member"
	case errors.Is(err, scheduling.ErrOpeningTaken):
		status, code = http.StatusConflict, "opening_taken"
	case errors.Is(err, scheduling.ErrChangeClosed):
		status, code = http.StatusConflict, "change_window_closed"
	case errors.Is(err, scheduling.ErrServiceNotOffered):
		status, code = http.StatusUnprocessableEntity, "service_not_offered"
	case errors.Is(err, scheduling.ErrUnavailableTime):
		status, code = http.StatusConflict, "unavailable_time"
	case errors.Is(err, scheduling.ErrAppointmentConflict):
		status, code = http.StatusConflict, "appointment_conflict"
	case errors.Is(err, scheduling.ErrStateConflict):
		status, code = http.StatusConflict, "appointment_state_conflict"
	case errors.Is(err, business.ErrOrganizerOnly):
		status, code = http.StatusForbidden, "organizer_only"
	case errors.Is(err, identity.ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, business.ErrNotFound), errors.Is(err, identity.ErrNotFound), errors.Is(err, catalog.ErrNotFound), errors.Is(err, crm.ErrNotFound), errors.Is(err, scheduling.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, business.ErrInvalidInput), errors.Is(err, catalog.ErrInvalidInput), errors.Is(err, crm.ErrInvalidInput), errors.Is(err, scheduling.ErrInvalidInput):
		status, code = http.StatusUnprocessableEntity, "invalid_input"
	case errors.Is(err, crm.ErrInvalidPhone):
		status, code = http.StatusUnprocessableEntity, "invalid_phone"
	case errors.Is(err, identity.ErrDuplicateLogin):
		status, code = http.StatusConflict, "duplicate_login"
	case errors.Is(err, identity.ErrVersionConflict), errors.Is(err, business.ErrVersionConflict), errors.Is(err, catalog.ErrVersionConflict), errors.Is(err, crm.ErrVersionConflict), errors.Is(err, scheduling.ErrVersionConflict):
		status, code = http.StatusConflict, "version_conflict"
	case errors.Is(err, business.ErrAlreadyAssigned):
		status, code = http.StatusConflict, "membership_exists"
	case errors.Is(err, crm.ErrLeadState):
		status, code = http.StatusConflict, "lead_state_conflict"
	case errors.Is(err, scheduling.ErrNoDeposit):
		status, code = http.StatusConflict, "no_deposit"
	case errors.Is(err, scheduling.ErrPublicRateLimited):
		status, code = http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, scheduling.ErrPublicPendingLimit):
		status, code = http.StatusConflict, "pending_limit"
	}
	if status >= 500 {
		slog.ErrorContext(r.Context(), "API operation failed", "request_id", httpapi.RequestID(r.Context()), "error", err,
			"error.origin", "server", "method", observability.Method(r.Method), "route", observability.Route(r.Pattern))
	}
	httpapi.WriteProblem(w, r, status, code, "")
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.CheckOrigin(r); err != nil {
		a.fail(w, r, err)
		return
	}
	var input struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	_, cookie, err := a.sessions.LoginRequest(r, input.Login, input.Password)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) me(w http.ResponseWriter, r *http.Request, session identity.Session) {
	httpapi.WriteJSON(w, http.StatusOK, session)
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, _ identity.Session) {
	if err := a.sessions.LogoutRequest(r); err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, a.sessions.ClearCookie())
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if _, err := a.accounts.ChangePassword(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()),
		input.CurrentPassword, input.NewPassword, session.Account.CredentialVersion); err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, a.sessions.ClearCookie())
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) workspaces(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, business.ErrInvalidInput)
		return
	}
	result, err := a.business.ListWorkspaces(r.Context(), session.Account.ID, page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
