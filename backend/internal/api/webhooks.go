package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/messaging"
)

func (a *API) registerWebhooks(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/webhooks/whatsapp/{channel_id}", a.webhookChallenge)
	mux.HandleFunc("POST /api/v1/webhooks/whatsapp/{channel_id}", a.receiveWebhook)
}

func (a *API) webhookChallenge(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	challenge, err := a.messaging.WebhookChallenge(r.Context(), r.PathValue("channel_id"), query.Get("hub.mode"),
		query.Get("hub.verify_token"), query.Get("hub.challenge"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, challenge); err != nil {
		slog.WarnContext(r.Context(), "webhook challenge response write failed", "request_id", httpapi.RequestID(r.Context()), "error", err)
	}
}

func (a *API) receiveWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, messaging.MaximumWebhookBody))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			httpapi.WriteProblem(w, r, http.StatusRequestEntityTooLarge, "body_too_large", "")
		} else {
			httpapi.WriteProblem(w, r, http.StatusBadRequest, "invalid_webhook_payload", "")
		}
		return
	}
	if _, err := a.messaging.ReceiveWebhook(r.Context(), r.PathValue("channel_id"), r.Header.Get("X-Hub-Signature-256"), body); err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, "EVENT_RECEIVED"); err != nil {
		slog.WarnContext(r.Context(), "webhook receipt response write failed", "request_id", httpapi.RequestID(r.Context()), "error", err)
	}
}
