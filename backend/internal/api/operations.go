package api

import (
	"net/http"

	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

// Fechamentos do negócio, séries, link pessoal da cliente, avisos,
// comissão das profissionais e relatório da organizadora.
func (a *API) registerOperations(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/closures", a.protect(false, false, a.listClosures))
	mux.Handle("POST /api/v1/businesses/{business_id}/closures", a.protect(false, false, a.createClosure))
	mux.Handle("DELETE /api/v1/businesses/{business_id}/closures/{id}", a.protect(false, false, a.deleteClosure))
	mux.Handle("POST /api/v1/businesses/{business_id}/appointment-series", a.protect(false, false, a.createSeries))
	mux.Handle("POST /api/v1/businesses/{business_id}/appointments/{id}/cancel-following", a.protect(false, false, a.cancelFollowing))
	mux.Handle("POST /api/v1/businesses/{business_id}/appointments/{id}/client-link", a.protect(false, false, a.clientLink))
	mux.Handle("PUT /api/v1/businesses/{business_id}/professionals/{id}/commission", a.protect(false, false, a.setCommission))
	mux.Handle("GET /api/v1/businesses/{business_id}/professional-results", a.protect(false, false, a.professionalResults))
	mux.Handle("GET /api/v1/businesses/{business_id}/organizer-results/{account_id}/report", a.protect(false, false, a.organizerReport))
	mux.Handle("GET /api/v1/notifications", a.protect(false, false, a.notifications))
	mux.HandleFunc("GET /api/v1/public/appointments/{token}", a.clientAppointment)
	mux.HandleFunc("GET /api/v1/public/appointments/{token}/availability", a.clientAvailability)
	mux.HandleFunc("POST /api/v1/public/appointments/{token}/cancel", a.clientCancel)
	mux.HandleFunc("POST /api/v1/public/appointments/{token}/reschedule", a.clientReschedule)
}

func (a *API) listClosures(w http.ResponseWriter, r *http.Request, session identity.Session) {
	if len(r.URL.Query()) != 0 {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.ListClosures(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, struct {
		Items []scheduling.Closure `json:"items"`
	}{result})
}

func (a *API) createClosure(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.ClosureInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.CreateClosure(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) deleteClosure(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if err := a.scheduling.DeleteClosure(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input.ExpectedVersion); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) createSeries(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.SeriesInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.CreateSeries(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, result.Status, result.Body)
}

func (a *API) cancelFollowing(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.CancelFollowing(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input.ExpectedVersion)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) clientLink(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.scheduling.ClientLink(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) setCommission(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		CommissionBps   int32 `json:"commission_bps"`
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.catalog.SetCommission(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input.CommissionBps, input.ExpectedVersion)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) professionalResults(w http.ResponseWriter, r *http.Request, session identity.Session) {
	month, ok := singleQuery(r, "month", true)
	if !ok {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.ProfessionalResults(r.Context(), session.Account.ID, r.PathValue("business_id"), month)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) organizerReport(w http.ResponseWriter, r *http.Request, session identity.Session) {
	month, ok := singleQuery(r, "month", true)
	if !ok {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.OrganizerReport(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("account_id"), month)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) notifications(w http.ResponseWriter, r *http.Request, session identity.Session) {
	if len(r.URL.Query()) != 0 {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.Notifications(r.Context(), session.Account.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) clientAppointment(w http.ResponseWriter, r *http.Request) {
	result, err := a.scheduling.GetClientAppointment(r.Context(), r.PathValue("token"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) clientAvailability(w http.ResponseWriter, r *http.Request) {
	date, ok := singleQuery(r, "date", true)
	if !ok {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.ClientAvailability(r.Context(), r.PathValue("token"), date)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) publicClientChange(w http.ResponseWriter, r *http.Request, change func(ip string) (scheduling.ClientAppointment, error)) {
	if err := a.sessions.CheckOrigin(r); err != nil {
		a.fail(w, r, err)
		return
	}
	ip, err := identity.RemoteIP(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := change(ip)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) clientCancel(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	a.publicClientChange(w, r, func(ip string) (scheduling.ClientAppointment, error) {
		return a.scheduling.CancelByClient(r.Context(), r.PathValue("token"), ip, httpapi.RequestID(r.Context()))
	})
}

func (a *API) clientReschedule(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Start string `json:"start"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	a.publicClientChange(w, r, func(ip string) (scheduling.ClientAppointment, error) {
		return a.scheduling.RescheduleByClient(r.Context(), r.PathValue("token"), ip, httpapi.RequestID(r.Context()), input.Start)
	})
}
