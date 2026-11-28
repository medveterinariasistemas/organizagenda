package api

import (
	"net/http"
	"strconv"

	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
)

func (a *API) registerSegments(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/client-segments", a.protect(false, false, a.listSegment))
	mux.Handle("GET /api/v1/businesses/{business_id}/clients/{id}/relationship", a.protect(false, false, a.getRelationship))
}

func (a *API) listSegment(w http.ResponseWriter, r *http.Request, session identity.Session) {
	query := r.URL.Query()
	page, err := httpapi.ParsePage(query)
	if err != nil || len(query["history"]) > 1 || len(query["service_id"]) > 1 || len(query["inactive_days"]) > 1 {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	input := crm.SegmentQuery{Page: page, History: query.Get("history"), ServiceID: query.Get("service_id")}
	if values, exists := query["inactive_days"]; exists {
		value, err := strconv.ParseInt(values[0], 10, 32)
		if err != nil || value <= 0 {
			a.fail(w, r, crm.ErrInvalidInput)
			return
		}
		days := int32(value)
		input.InactiveDays = &days
	}
	result, err := a.crm.ListSegment(r.Context(), session.Account.ID, r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) getRelationship(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.crm.GetRelationship(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
