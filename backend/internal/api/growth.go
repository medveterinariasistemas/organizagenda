package api

import (
	"bytes"
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/onboarding"
	"organizagenda/internal/scheduling"
)

// Cadastro self-service, convites da organizadora, lista de espera e financeiro.
func (a *API) registerGrowth(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/signup", a.passwordAuthOff(a.signup))
	mux.Handle("GET /api/v1/invitations", a.protect(false, false, a.listInvitations))
	mux.Handle("POST /api/v1/invitations", a.protect(false, false, a.createInvitation))
	mux.Handle("POST /api/v1/invitations/{id}/{action}", a.protect(false, false, a.respondInvitation))
	mux.Handle("GET /api/v1/businesses/{business_id}/organizers", a.protect(false, false, a.listOrganizers))
	mux.Handle("DELETE /api/v1/businesses/{business_id}/organizers/{account_id}", a.protect(false, false, a.endOrganizer))
	mux.Handle("GET /api/v1/businesses/{business_id}/waitlist", a.protect(false, false, a.getWaitlist))
	mux.Handle("POST /api/v1/businesses/{business_id}/waitlist", a.protect(false, false, a.addWaitlist))
	mux.Handle("DELETE /api/v1/businesses/{business_id}/waitlist/{id}", a.protect(false, false, a.removeWaitlist))
	mux.HandleFunc("GET /api/v1/public/waitlist/{token}", a.getWaitlistClaim)
	mux.HandleFunc("POST /api/v1/public/waitlist/{token}/claim", a.claimWaitlist)
	mux.Handle("GET /api/v1/businesses/{business_id}/finance", a.protect(false, false, a.finance))
	mux.Handle("GET /api/v1/businesses/{business_id}/finance/export", a.protect(false, false, a.exportFinance))
}

func (a *API) signup(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.CheckOrigin(r); err != nil {
		a.fail(w, r, err)
		return
	}
	var input onboarding.SignupInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	ip, err := identity.RemoteIP(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := a.onboarding.Signup(r.Context(), ip, httpapi.RequestID(r.Context()), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// Já entra logada: a senha acabou de ser escolhida por ela.
	if _, cookie, err := a.sessions.Login(r.Context(), input.Login, input.Password, ip, httpapi.RequestID(r.Context())); err == nil {
		http.SetCookie(w, cookie)
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) listInvitations(w http.ResponseWriter, r *http.Request, session identity.Session) {
	items, err := a.onboarding.ListInvitations(r.Context(), session.Account.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, struct {
		Items []onboarding.Invitation `json:"items"`
	}{items})
}

func (a *API) createInvitation(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input onboarding.InvitationInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.onboarding.CreateInvitation(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) respondInvitation(w http.ResponseWriter, r *http.Request, session identity.Session) {
	action := r.PathValue("action")
	switch action {
	case "accept", "decline", "counter", "cancel":
	default:
		httpapi.NotFound(w, r)
		return
	}
	var input onboarding.Terms
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.onboarding.Respond(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("id"), action, input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listOrganizers(w http.ResponseWriter, r *http.Request, session identity.Session) {
	items, err := a.onboarding.Organizers(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, struct {
		Items []onboarding.ActiveOrganizer `json:"items"`
	}{items})
}

func (a *API) endOrganizer(w http.ResponseWriter, r *http.Request, session identity.Session) {
	if err := a.onboarding.EndOrganizer(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("account_id")); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) getWaitlist(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.scheduling.GetWaitlist(r.Context(), session.Account.ID, r.PathValue("business_id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) addWaitlist(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input scheduling.WaitlistInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.scheduling.AddToWaitlist(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) removeWaitlist(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if err := a.scheduling.RemoveFromWaitlist(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input.ExpectedVersion); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) getWaitlistClaim(w http.ResponseWriter, r *http.Request) {
	result, err := a.scheduling.GetWaitlistClaim(r.Context(), r.PathValue("token"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) claimWaitlist(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.CheckOrigin(r); err != nil {
		a.fail(w, r, err)
		return
	}
	var input struct{}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	ip, err := identity.RemoteIP(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := a.scheduling.ClaimWaitlist(r.Context(), r.PathValue("token"), ip, httpapi.RequestID(r.Context()))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) finance(w http.ResponseWriter, r *http.Request, session identity.Session) {
	month, ok := singleQuery(r, "month", true)
	if !ok {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.crm.Finance(r.Context(), session.Account.ID, r.PathValue("business_id"), month)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) exportFinance(w http.ResponseWriter, r *http.Request, session identity.Session) {
	month, ok := singleQuery(r, "month", true)
	if !ok {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	var body bytes.Buffer
	if err := a.crm.ExportFinance(r.Context(), session.Account.ID, r.PathValue("business_id"), month, &body); err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="financeiro-`+month+`.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body.Bytes())
}
