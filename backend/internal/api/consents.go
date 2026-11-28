package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
)

func (a *API) registerConsents(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/clients/{id}/consents", a.protect(false, false, a.getClientPermissions))
	mux.Handle("POST /api/v1/businesses/{business_id}/clients/{id}/consents", a.protect(false, false, a.recordConsent))
	mux.Handle("GET /api/v1/businesses/{business_id}/clients/{id}/consent-history", a.protect(false, false, a.getConsentHistory))
}

func (a *API) getClientPermissions(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.messaging.GetPermissions(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) recordConsent(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input messaging.ConsentInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.messaging.RecordConsent(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) getConsentHistory(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, messaging.ErrInvalidInput)
		return
	}
	result, err := a.messaging.ConsentHistory(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"), page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
