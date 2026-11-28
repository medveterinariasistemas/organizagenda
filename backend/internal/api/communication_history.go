package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
)

func (a *API) registerCommunicationHistory(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/messages", a.protect(false, false, a.listCommunicationMessages))
	mux.Handle("GET /api/v1/businesses/{business_id}/messages/{id}/attempts", a.protect(false, false, a.listCommunicationAttempts))
}

func (a *API) listCommunicationMessages(w http.ResponseWriter, r *http.Request, session identity.Session) {
	query := r.URL.Query()
	for name, values := range query {
		switch name {
		case "limit", "cursor", "client_id", "campaign_id", "appointment_id":
			if len(values) != 1 {
				a.fail(w, r, messaging.ErrInvalidInput)
				return
			}
		default:
			a.fail(w, r, messaging.ErrInvalidInput)
			return
		}
		if values[0] == "" {
			a.fail(w, r, messaging.ErrInvalidInput)
			return
		}
	}
	page, err := httpapi.ParsePage(query)
	if err != nil {
		a.fail(w, r, messaging.ErrInvalidInput)
		return
	}
	result, err := a.messaging.ListMessages(r.Context(), session.Account.ID, r.PathValue("business_id"),
		messaging.MessageFilter{ClientID: query.Get("client_id"), CampaignID: query.Get("campaign_id"), AppointmentID: query.Get("appointment_id")}, page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listCommunicationAttempts(w http.ResponseWriter, r *http.Request, session identity.Session) {
	for name, values := range r.URL.Query() {
		if (name != "limit" && name != "cursor") || len(values) != 1 || values[0] == "" {
			a.fail(w, r, messaging.ErrInvalidInput)
			return
		}
	}
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, messaging.ErrInvalidInput)
		return
	}
	result, err := a.messaging.MessageAttempts(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"), page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
