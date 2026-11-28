package api

import (
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
)

func (a *API) registerBlocks(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/businesses/{business_id}/blocks", a.protect(false, false, a.listBlocks))
	mux.Handle("POST /api/v1/businesses/{business_id}/blocks", a.protect(false, false, a.createBlock))
	mux.Handle("GET /api/v1/businesses/{business_id}/blocks/{id}", a.protect(false, false, a.getBlock))
	mux.Handle("PUT /api/v1/businesses/{business_id}/blocks/{id}", a.protect(false, false, a.updateBlock))
	mux.Handle("DELETE /api/v1/businesses/{business_id}/blocks/{id}", a.protect(false, false, a.deleteBlock))
}

func (a *API) createBlock(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ProfessionalID string `json:"professional_id"`
		Start          string `json:"start"`
		End            string `json:"end"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	start, startErr := httpapi.ParseInstant(input.Start)
	end, endErr := httpapi.ParseInstant(input.End)
	if startErr != nil || endErr != nil {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.CreateBlock(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"),
		scheduling.BlockInput{ProfessionalID: input.ProfessionalID, Start: start, End: end})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) updateBlock(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		Start           string `json:"start"`
		End             string `json:"end"`
		ExpectedVersion int64  `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	start, startErr := httpapi.ParseInstant(input.Start)
	end, endErr := httpapi.ParseInstant(input.End)
	if startErr != nil || endErr != nil {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.UpdateBlock(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"),
		scheduling.BlockUpdate{Start: start, End: end, ExpectedVersion: input.ExpectedVersion})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) deleteBlock(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if err := a.scheduling.DeleteBlock(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("business_id"), r.PathValue("id"), input.ExpectedVersion); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) getBlock(w http.ResponseWriter, r *http.Request, session identity.Session) {
	result, err := a.scheduling.GetBlock(r.Context(), session.Account.ID, r.PathValue("business_id"), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listBlocks(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, scheduling.ErrInvalidInput)
		return
	}
	result, err := a.scheduling.ListBlocks(r.Context(), session.Account.ID, r.PathValue("business_id"), r.URL.Query().Get("professional_id"), page)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
