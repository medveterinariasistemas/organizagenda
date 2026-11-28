package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

func (a *API) registerWeekly(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/professionals/{id}/working-intervals", a.protect(false, false, a.getWeekly))
	mux.Handle("PUT /api/v1/businesses/{business_id}/professionals/{id}/working-intervals", a.protect(false, false, a.setWeekly))
}

func (a *API) getWeekly(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.scheduling.GetWeekly(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) setWeekly(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.WeeklyInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.SetWeekly(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
