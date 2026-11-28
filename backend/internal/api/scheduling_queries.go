package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

func (a *API) registerSchedulingQueries(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/appointments", a.protect(false, false, a.listAgenda))
	mux.Handle("GET /api/v1/businesses/{business_id}/clients/{id}/history", a.protect(false, false, a.clientHistory))
	mux.Handle("GET /api/v1/businesses/{business_id}/appointments/{id}/history", a.protect(false, false, a.appointmentHistory))
}

func (a *API) listAgenda(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	query := r.URL.Query()
	result, err := a.scheduling.ListAgenda(r.Context(), session.Account.ID, r.PathValue("business_id"), scheduling.AgendaQuery{
		Date: query.Get("date"), View: query.Get("view"), ProfessionalID: query.Get("professional_id"), Page: page,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) clientHistory(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.ClientHistory(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"), page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) appointmentHistory(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.AppointmentHistory(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"), page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
