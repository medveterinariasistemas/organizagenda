package authmail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"time"
)

// Resend envia pela API do Resend (https://resend.com/docs/api-reference/emails/send-email).
type Resend struct {
	apiKey   string
	from     string
	replyTo  string
	Endpoint string
	HTTP     *http.Client
}

// NewResend: from é o remetente verificado no Resend, ex.: "Ganiza <acesso@seudominio.com>".
func NewResend(apiKey, from, replyTo string) (*Resend, error) {
	if apiKey == "" {
		return nil, errors.New("RESEND_API_KEY is required")
	}
	if _, err := mail.ParseAddress(from); err != nil {
		return nil, errors.New("EMAIL_FROM must be like: Ganiza <acesso@seudominio.com>")
	}
	if replyTo != "" {
		if _, err := mail.ParseAddress(replyTo); err != nil {
			return nil, errors.New("EMAIL_REPLY_TO must be an e-mail address")
		}
	}
	// O Supabase espera a resposta do hook em poucos segundos.
	return &Resend{apiKey: apiKey, from: from, replyTo: replyTo, Endpoint: "https://api.resend.com/emails",
		HTTP: &http.Client{Timeout: 4 * time.Second}}, nil
}

func (r *Resend) Send(ctx context.Context, message Message) error {
	body := map[string]any{"from": r.from, "to": []string{message.To}, "subject": message.Subject, "html": message.HTML, "text": message.Text,
		"tags": []map[string]string{{"name": "category", "value": "auth"}}}
	if r.replyTo != "" {
		body["reply_to"] = r.replyTo
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+r.apiKey)
	request.Header.Set("Content-Type", "application/json")
	if message.IdempotencyKey != "" {
		request.Header.Set("Idempotency-Key", message.IdempotencyKey)
	}
	response, err := r.HTTP.Do(request)
	if err != nil {
		return fmt.Errorf("resend: %w", err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode/100 != 2 {
		var problem struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &problem)
		return fmt.Errorf("resend status %d: %s %s", response.StatusCode, problem.Name, problem.Message)
	}
	return nil
}
