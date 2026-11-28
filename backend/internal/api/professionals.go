package api

import (
	"net/http"

	"organizagenda/internal/catalog"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
)

func (a *API) registerProfessionals(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/professionals", a.protect(false, false, a.listProfessionals))
	mux.Handle("POST /api/v1/businesses/{business_id}/professionals", a.protect(false, false, a.createProfessional))
	mux.Handle("PATCH /api/v1/businesses/{business_id}/professionals/{id}", a.protect(false, false, a.updateProfessional))
}

func includeInactive(r *http.Request) (bool, error) {
	values, present := r.URL.Query()["include_inactive"]
	if !present {
		return false, nil
	}
	if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
		return false, catalog.ErrInvalidInput
	}
	return values[0] == "true", nil
}

func (a *API) listProfessionals(w http.ResponseWriter, r *http.Request, session identity.Session) {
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
	result, err := a.catalog.ListProfessionals(r.Context(), session.Account.ID, r.PathValue("business_id"), page, inactive)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) createProfessional(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input catalog.ProfessionalInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.catalog.CreateProfessional(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) updateProfessional(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input catalog.ProfessionalUpdate
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.catalog.UpdateProfessional(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()),
		r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
