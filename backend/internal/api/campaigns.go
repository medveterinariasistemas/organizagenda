package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
)

func (a *API) registerCampaigns(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/businesses/{business_id}/campaigns/preview", a.protect(false, false, a.organizer(a.previewCampaign)))
	mux.Handle("POST /api/v1/businesses/{business_id}/campaigns", a.protect(false, false, a.organizer(a.createCampaign)))
	mux.Handle("GET /api/v1/businesses/{business_id}/campaigns", a.protect(false, false, a.organizer(a.listCampaigns)))
	mux.Handle("GET /api/v1/businesses/{business_id}/campaigns/{id}", a.protect(false, false, a.organizer(a.getCampaign)))
	mux.Handle("POST /api/v1/businesses/{business_id}/campaigns/{id}/cancel", a.protect(false, false, a.organizer(a.cancelCampaign)))
}

func (a *API) previewCampaign(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input messaging.CampaignPreviewInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.messaging.PreviewCampaign(r.Context(), session.Account.ID, r.PathValue("business_id"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) createCampaign(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input messaging.CampaignInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.messaging.CreateCampaign(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.Header.Get("Idempotency-Key"), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, result.Status, result.Body)
}

func (a *API) cancelCampaign(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.messaging.CancelCampaign(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), r.Header.Get("Idempotency-Key"), input.ExpectedVersion)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, result.Status, result.Body)
}

func (a *API) getCampaign(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.messaging.GetCampaign(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listCampaigns(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, messaging.ErrInvalidInput)
		return
	}
	result, err := a.messaging.ListCampaigns(r.Context(), session.Account.ID, r.PathValue("business_id"), page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
