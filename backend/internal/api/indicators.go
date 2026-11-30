package api

import (
	"net/http"

	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
)

func (a *API) registerIndicators(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/indicators", a.protect(false, false, a.organizer(a.getIndicators)))
}

func (a *API) getIndicators(w http.ResponseWriter, r *http.Request, session identity.Session) {
	query := r.URL.Query()
	if len(query["from"]) != 1 || len(query["to"]) != 1 {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.Indicators(r.Context(), session.Account.ID, r.PathValue("business_id"), query.Get("from"), query.Get("to"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
