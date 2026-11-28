package messaging

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

type templateSend struct {
	MessagingProduct string       `json:"messaging_product"`
	RecipientType    string       `json:"recipient_type"`
	To               string       `json:"to"`
	Type             string       `json:"type"`
	Correlation      string       `json:"biz_opaque_callback_data"`
	Template         sendTemplate `json:"template"`
}

type sendTemplate struct {
	Name       string          `json:"name"`
	Language   sendLanguage    `json:"language"`
	Components []sendComponent `json:"components,omitempty"`
}

type sendLanguage struct {
	Code string `json:"code"`
}

type sendOutcome struct {
	state, reason, messageID, recipientID string
	safeToRetry, retry, started           bool
}

func validProviderIdentity(value string) bool {
	if value == "" || len(value) > 512 || strings.TrimSpace(value) != value {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsControl)
}

// Only an explicit, recognized rejection proves nonacceptance. Transport errors,
// malformed replies and server errors remain uncertain even if they look transient.
func (g *Graph) send(ctx context.Context, phoneID, tokenReference string, input templateSend, timeout time.Duration) sendOutcome {
	rejected := sendOutcome{state: "rejected", reason: "submission_not_started", safeToRetry: true, retry: true}
	if g == nil || g.secrets == nil || g.client == nil || !providerID.MatchString(phoneID) || timeout <= 0 {
		return rejected
	}
	token, err := g.secrets.Resolve(ctx, tokenReference)
	if err != nil {
		rejected.reason = "provider_secret_unavailable"
		return rejected
	}
	body, err := json.Marshal(input)
	if err != nil {
		rejected.reason = "invalid_submission_payload"
		rejected.safeToRetry = false
		return rejected
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+"/"+phoneID+"/messages", bytes.NewReader(body))
	if err != nil {
		return rejected
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	client := *g.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	unknown := sendOutcome{state: "unknown", reason: "submission_uncertain", started: true}
	response, err := client.Do(request)
	if err != nil {
		return unknown
	}
	defer response.Body.Close()
	const maximum = 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(response.Body, maximum+1))
	if err != nil || len(data) > maximum {
		return unknown
	}
	var result struct {
		Product  string `json:"messaging_product"`
		Contacts []struct {
			Input string `json:"input"`
			ID    string `json:"wa_id"`
		} `json:"contacts"`
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &result) != nil {
		return unknown
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 && result.Error == nil &&
		result.Product == "whatsapp" && len(result.Messages) == 1 && validProviderIdentity(result.Messages[0].ID) {
		outcome := sendOutcome{state: "accepted", messageID: result.Messages[0].ID, started: true}
		if len(result.Contacts) == 1 && (result.Contacts[0].Input == input.To || result.Contacts[0].Input == "+"+input.To) &&
			validProviderIdentity(result.Contacts[0].ID) {
			outcome.recipientID = result.Contacts[0].ID
		} else {
			outcome.reason = "recipient_identity_unverified"
		}
		return outcome
	}
	if response.StatusCode < 400 || response.StatusCode >= 500 || result.Error == nil || len(result.Messages) != 0 {
		return unknown
	}
	switch result.Error.Code {
	case 130429:
		return sendOutcome{state: "rejected", reason: "provider_rate_limited", safeToRetry: true, retry: true, started: true}
	case 10, 100, 190, 200, 131047, 132000, 132001, 132015, 132016:
		return sendOutcome{state: "rejected", reason: "provider_rejected", started: true}
	default:
		return unknown
	}
}
