package api

import (
	"net/http"

	"organizagenda/internal/catalog"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
)

func (a *API) registerServices(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/services", a.protect(false, false, a.listServices))
	mux.Handle("POST /api/v1/businesses/{business_id}/services", a.protect(false, false, a.createService))
	mux.Handle("PATCH /api/v1/businesses/{business_id}/services/{id}", a.protect(false, false, a.updateService))
}

func (a *API) listServices(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, catalog.ErrInvalidInput)
		return
	}
	inactive, err := includeInactive(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := a.catalog.ListServices(r.Context(), session.Account.ID, r.PathValue("business_id"), page, inactive)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) createService(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input catalog.ServiceInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.catalog.CreateService(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) updateService(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input catalog.ServiceUpdate
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.catalog.UpdateService(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()),
		r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
