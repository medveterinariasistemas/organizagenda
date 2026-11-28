package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

func (a *API) registerAppointments(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/businesses/{business_id}/appointments", a.protect(false, false, a.createAppointment))
	mux.Handle("PUT /api/v1/businesses/{business_id}/appointments/{id}", a.protect(false, false, a.updateAppointment))
	mux.Handle("GET /api/v1/businesses/{business_id}/appointments/{id}", a.protect(false, false, a.getAppointment))
	mux.Handle("POST /api/v1/businesses/{business_id}/appointments/{id}/outcomes", a.protect(false, false, a.recordOutcome))
}

func (a *API) recordOutcome(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.OutcomeInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.RecordOutcome(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, result.Status, result.Body)
}

func (a *API) createAppointment(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.AppointmentInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.CreateAppointment(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, result.Status, result.Body)
}

func (a *API) updateAppointment(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.AppointmentUpdate
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.UpdateAppointment(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, result.Status, result.Body)
}

func (a *API) getAppointment(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.scheduling.GetAppointment(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
