package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
)

func (a *API) registerWhatsApp(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/whatsapp-channel", a.protect(false, false, a.organizer(a.getWhatsAppChannel)))
	mux.Handle("GET /api/v1/businesses/{business_id}/message-templates", a.protect(false, false, a.organizer(a.listMessageTemplates)))
}

func (a *API) getWhatsAppChannel(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.messaging.GetChannel(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listMessageTemplates(w http.ResponseWriter, r *http.Request, session identity.Session) {
	query := r.URL.Query()
	if len(query["purpose"]) != 1 {
		a.fail(w, r, messaging.ErrInvalidInput)
		return
	}
	result, err := a.messaging.ListTemplates(r.Context(), session.Account.ID, r.PathValue("business_id"), messaging.Purpose(query.Get("purpose")))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, struct {
		Items []messaging.Template `json:"items"`
	}{Items: result})
}
