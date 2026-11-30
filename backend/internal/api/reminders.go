package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
)

func (a *API) registerReminders(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/reminder-settings", a.protect(false, false, a.organizer(a.getReminderSettings)))
	mux.Handle("PUT /api/v1/businesses/{business_id}/reminder-settings", a.protect(false, false, a.organizer(a.putReminderSettings)))
}

func (a *API) getReminderSettings(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.messaging.GetReminderSettings(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) putReminderSettings(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input messaging.ReminderInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.messaging.PutReminderSettings(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
