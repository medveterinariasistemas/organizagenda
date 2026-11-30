package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
)

func (a *API) registerReactivation(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/reactivation-rule", a.protect(false, false, a.organizer(a.getReactivationRule)))
	mux.Handle("PUT /api/v1/businesses/{business_id}/reactivation-rule", a.protect(false, false, a.organizer(a.putReactivationRule)))
}

func (a *API) getReactivationRule(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.messaging.GetReactivationRule(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) putReactivationRule(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input messaging.ReactivationInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.messaging.PutReactivationRule(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
