package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"organizagenda/internal/config"
)

const GraphVersion = "v26.0"

var (
	ErrProvider     = errors.New("official WhatsApp provider unavailable or returned an invalid response")
	ErrSecret       = errors.New("WhatsApp secret reference is missing or invalid")
	providerID      = regexp.MustCompile(`^[1-9][0-9]{0,31}$`)
	secretReference = regexp.MustCompile(`^WHATSAPP_[A-Z][A-Z0-9_]{0,100}$`)
)

type SecretSource interface {
	Resolve(context.Context, string) (string, error)
}

type EnvironmentSecrets struct{}

func (EnvironmentSecrets) Resolve(_ context.Context, reference string) (string, error) {
	if !secretReference.MatchString(reference) {
		return "", ErrSecret
	}
	value, err := config.Secret(reference)
	if err != nil {
		return "", ErrSecret
	}
	return value, nil
}

type Graph struct {
	client  *http.Client
	base    string
	secrets SecretSource
}

func NewGraph(secrets SecretSource) *Graph {
	return &Graph{client: &http.Client{Timeout: 10 * time.Second}, base: "https://graph.facebook.com/" + GraphVersion, secrets: secrets}
}

type ProviderPhone struct {
	ID                 string `json:"id"`
	DisplayPhoneNumber string `json:"display_phone_number"`
	VerifiedName       string `json:"verified_name"`
	Status             string `json:"status"`
	VerificationStatus string `json:"code_verification_status"`
}

type TemplateButton struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type TemplateComponent struct {
	Type    string           `json:"type"`
	Text    string           `json:"text,omitempty"`
	Format  string           `json:"format,omitempty"`
	Buttons []TemplateButton `json:"buttons,omitempty"`
}

type ProviderTemplate struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Language        string              `json:"language"`
	Category        string              `json:"category"`
	Status          string              `json:"status"`
	ParameterFormat string              `json:"parameter_format"`
	Components      []TemplateComponent `json:"components"`
}

func (g *Graph) get(ctx context.Context, path, token string, query url.Values, destination any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+"/"+path+"?"+query.Encode(), nil)
	if err != nil {
		return ErrProvider
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	client := *g.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return ErrProvider
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ErrProvider
	}
	const maximum = 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, maximum+1))
	if err != nil || len(body) > maximum || json.Unmarshal(body, destination) != nil {
		return ErrProvider
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil || (len(envelope.Error) > 0 && string(envelope.Error) != "null") {
		return ErrProvider
	}
	return nil
}

type providerPage[T any] struct {
	Data   []T `json:"data"`
	Paging struct {
		Next    string `json:"next"`
		Cursors struct {
			After string `json:"after"`
		} `json:"cursors"`
	} `json:"paging"`
}

func graphPages[T any](ctx context.Context, graph *Graph, path, token, fields string) ([]T, error) {
	result := []T{}
	after := ""
	seen := map[string]bool{}
	for range 100 {
		query := url.Values{"fields": {fields}, "limit": {"100"}}
		if after != "" {
			query.Set("after", after)
		}
		var page providerPage[T]
		if err := graph.get(ctx, path, token, query, &page); err != nil {
			return nil, err
		}
		if page.Data == nil {
			return nil, ErrProvider
		}
		result = append(result, page.Data...)
		if page.Paging.Next == "" {
			return result, nil
		}
		after = page.Paging.Cursors.After
		if after == "" || len(after) > 2048 || seen[after] {
			return nil, ErrProvider
		}
		seen[after] = true
	}
	return nil, ErrProvider
}

func (g *Graph) Snapshot(ctx context.Context, wabaID, phoneID, tokenReference string) (ProviderPhone, []ProviderTemplate, error) {
	if !providerID.MatchString(wabaID) || !providerID.MatchString(phoneID) {
		return ProviderPhone{}, nil, ErrInvalidInput
	}
	if g == nil || g.secrets == nil || g.client == nil {
		return ProviderPhone{}, nil, ErrProvider
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	token, err := g.secrets.Resolve(ctx, tokenReference)
	if err != nil {
		return ProviderPhone{}, nil, ErrSecret
	}
	phones, err := graphPages[ProviderPhone](ctx, g, wabaID+"/phone_numbers", token,
		"id,display_phone_number,verified_name,status,code_verification_status")
	if err != nil {
		return ProviderPhone{}, nil, err
	}
	var selected ProviderPhone
	for _, phone := range phones {
		if phone.ID == phoneID {
			if selected.ID != "" {
				return ProviderPhone{}, nil, ErrProvider
			}
			selected = phone
		}
	}
	if selected.ID == "" || selected.Status == "" || selected.VerificationStatus == "" ||
		selected.DisplayPhoneNumber == "" || selected.VerifiedName == "" {
		return ProviderPhone{}, nil, ErrChannelUnavailable
	}
	templates, err := graphPages[ProviderTemplate](ctx, g, wabaID+"/message_templates", token,
		"id,name,language,category,status,parameter_format,components")
	if err != nil {
		return ProviderPhone{}, nil, err
	}
	seen := map[string]bool{}
	for _, template := range templates {
		if !providerID.MatchString(template.ID) || template.Name == "" || template.Language == "" || template.Category == "" || template.Status == "" || seen[template.ID] {
			return ProviderPhone{}, nil, ErrProvider
		}
		seen[template.ID] = true
	}
	return selected, templates, nil
}
