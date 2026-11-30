package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

// Sinal manual, link público de agendamento e visão geral multinegócio.
func (a *API) registerProduct(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/businesses/{business_id}/appointments/{id}/deposit", a.protect(false, false, a.setDeposit))
	mux.Handle("GET /api/v1/businesses/{business_id}/booking-link", a.protect(false, false, a.getBookingLink))
	mux.Handle("PUT /api/v1/businesses/{business_id}/booking-link", a.protect(false, false, a.setBookingLink))
	mux.Handle("GET /api/v1/overview", a.protect(false, false, a.overview))
	mux.HandleFunc("GET /api/v1/public/booking/{slug}", a.publicBusiness)
	mux.HandleFunc("GET /api/v1/public/booking/{slug}/availability", a.publicAvailability)
	mux.HandleFunc("POST /api/v1/public/booking/{slug}/requests", a.publicRequest)
}

func (a *API) setDeposit(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.DepositInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.SetDepositPaid(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) getBookingLink(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.scheduling.GetBookingSettings(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) setBookingLink(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		Enabled      bool    `json:"enabled"`
		Regenerate   bool    `json:"regenerate"`
		CutoffHours  *int    `json:"cutoff_hours"`
		ContactPhone *string `json:"contact_phone"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.SetBookingSettings(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input.Enabled, input.Regenerate, input.CutoffHours, input.ContactPhone)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) overview(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.crm.Overview(r.Context(), session.Account.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) publicBusiness(w http.ResponseWriter, r *http.Request) {
	result, err := a.scheduling.GetPublicBusiness(r.Context(), r.PathValue("slug"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) publicAvailability(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	for _, name := range []string{"date", "professional_id", "service_id"} {
		if len(query[name]) != 1 {
			a.fail(w, r, scheduling.ErrInvalidInput)
			return
		}
	}
	if len(query) != 3 {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.GetPublicAvailability(r.Context(), r.PathValue("slug"), scheduling.AvailabilityQuery{
		Date: query.Get("date"), ProfessionalID: query.Get("professional_id"), ServiceID: query.Get("service_id"),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) publicRequest(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.CheckOrigin(r); err != nil {
		a.fail(w, r, err)
		return
	}
	ip, err := identity.RemoteIP(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var input scheduling.PublicBookingInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.CreatePublicBooking(r.Context(), r.PathValue("slug"), ip, httpapi.RequestID(r.Context()), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}
