package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

func (a *API) registerAvailability(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/availability", a.protect(false, false, a.getAvailability))
}

func (a *API) getAvailability(w http.ResponseWriter, r *http.Request, session identity.Session) {
	query := r.URL.Query()
	result, err := a.scheduling.GetAvailability(r.Context(), session.Account.ID, r.PathValue("business_id"), scheduling.AvailabilityQuery{
		Date: query.Get("date"), ProfessionalID: query.Get("professional_id"), ServiceID: query.Get("service_id"), ExcludeAppointmentID: query.Get("exclude_appointment_id"),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
