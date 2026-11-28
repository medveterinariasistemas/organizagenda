package api

import (
	"net/http"

	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
)

// Funil de prospecção, resultado da organizadora e mensalidade/comissão.
func (a *API) registerProspecting(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/leads", a.protect(false, false, a.listLeads))
	mux.Handle("POST /api/v1/businesses/{business_id}/leads", a.protect(false, false, a.createLead))
	mux.Handle("PATCH /api/v1/businesses/{business_id}/leads/{id}", a.protect(false, false, a.updateLead))
	mux.Handle("POST /api/v1/businesses/{business_id}/leads/{id}/convert", a.protect(false, false, a.convertLead))
	mux.Handle("GET /api/v1/businesses/{business_id}/organizer-results", a.protect(false, false, a.organizerResults))
	mux.Handle("PUT /api/v1/businesses/{business_id}/organizer-terms/{account_id}", a.protect(false, false, a.setOrganizerTerms))
	mux.Handle("GET /api/v1/my-results", a.protect(false, false, a.myResults))
}

func singleQuery(r *http.Request, name string, required bool) (string, bool) {
	query := r.URL.Query()
	for key := range query {
		if key != name {
			return "", false
		}
	}
	values := query[name]
	if len(values) > 1 || (required && len(values) != 1) {
		return "", false
	}
	return query.Get(name), true
}

func (a *API) listLeads(w http.ResponseWriter, r *http.Request, session identity.Session) {
	search, ok := singleQuery(r, "q", false)
	if !ok {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.ListLeads(r.Context(), session.Account.ID, r.PathValue("business_id"), search)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) createLead(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input crm.LeadInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.crm.CreateLead(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) updateLead(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input crm.LeadUpdate
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.crm.UpdateLead(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) convertLead(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input crm.LeadConversion
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.crm.ConvertLead(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) organizerResults(w http.ResponseWriter, r *http.Request, session identity.Session) {
	month, ok := singleQuery(r, "month", true)
	if !ok {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.OrganizerResults(r.Context(), session.Account.ID, r.PathValue("business_id"), month)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) setOrganizerTerms(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input crm.TermsInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.crm.SetOrganizerTerms(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("account_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) myResults(w http.ResponseWriter, r *http.Request, session identity.Session) {
	month, ok := singleQuery(r, "month", true)
	if !ok {
		a.fail(w, r, crm.ErrInvalidInput)
		return
	}
	result, err := a.crm.MyResults(r.Context(), session.Account.ID, month)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
