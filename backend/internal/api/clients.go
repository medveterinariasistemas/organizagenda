package api

import (
	"net/http"

	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
)

func (a *API) registerClients(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/clients", a.protect(false, false, a.listClients))
	mux.Handle("POST /api/v1/businesses/{business_id}/clients", a.protect(false, false, a.createClient))
	mux.Handle("GET /api/v1/businesses/{business_id}/clients/{id}", a.protect(false, false, a.getClient))
	mux.Handle("PATCH /api/v1/businesses/{business_id}/clients/{id}", a.protect(false, false, a.updateClient))
}

func (a *API) listClients(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil || len(r.URL.Query()["q"]) > 1 {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.ListClientDirectory(r.Context(), session.Account.ID, r.PathValue("business_id"), page, r.URL.Query().Get("q"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) createClient(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input crm.ClientInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.crm.CreateClient(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) getClient(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.crm.GetClient(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) updateClient(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input crm.ClientUpdate
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.crm.UpdateClient(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()),
		r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
