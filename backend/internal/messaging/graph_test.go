package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type testSecrets map[string]string

func (secrets testSecrets) Resolve(_ context.Context, reference string) (string, error) {
	value := secrets[reference]
	if value == "" {
		return "", ErrSecret
	}
	return value, nil
}

func fixtureTemplates() []ProviderTemplate {
	return []ProviderTemplate{
		{ID: "333", Name: "retorno", Language: "pt_BR", Category: "MARKETING", Status: "APPROVED", ParameterFormat: "POSITIONAL",
			Components: []TemplateComponent{{Type: "BODY", Text: "Ola {{1}}, estamos esperando por voce em {{2}}."}}},
		{ID: "444", Name: "lembrete", Language: "pt_BR", Category: "UTILITY", Status: "APPROVED", ParameterFormat: "NAMED",
			Components: []TemplateComponent{{Type: "BODY", Text: "{{business_name}}: {{appointment_date}} as {{appointment_time}}."},
				{Type: "BUTTONS", Buttons: []TemplateButton{{Type: "QUICK_REPLY", Text: "Confirmar"}, {Type: "QUICK_REPLY", Text: "Cancelar"}}}}},
	}
}

func TestControlledTemplatesRequireApprovalPurposeReviewedContentAndSafeVariables(t *testing.T) {
	templates := fixtureTemplates()
	for _, test := range []struct {
		template ProviderTemplate
		binding  TemplateBinding
	}{
		{templates[0], TemplateBinding{ProviderID: "333", Purpose: Campaign, Variables: []string{"client_first_name", "business_name"}, ReviewedContentHash: ContentHash(templates[0])}},
		{templates[1], TemplateBinding{ProviderID: "444", Purpose: Reminder, Variables: []string{"business_name", "appointment_date", "appointment_time"}, ReviewedContentHash: ContentHash(templates[1])}},
	} {
		if reason := templateReason(test.template, test.binding); reason != "" {
			t.Fatalf("approved safe template rejected: %s", reason)
		}
		changed := test.template
		changed.Status = "REJECTED"
		if reason := templateReason(changed, test.binding); reason != "template_not_approved" {
			t.Fatal("provider revocation did not block template")
		}
		changed = test.template
		changed.Category = "AUTHENTICATION"
		binding := test.binding
		binding.ReviewedContentHash = ContentHash(changed)
		if reason := templateReason(changed, binding); reason != "template_category_mismatch" {
			t.Fatal("wrong provider purpose/category accepted")
		}
		changed = test.template
		changed.Components = append([]TemplateComponent{}, changed.Components...)
		changed.Components[0].Text += " Novo conteudo."
		if reason := templateReason(changed, test.binding); reason != "template_content_changed" {
			t.Fatal("content changed without explicit administrative review")
		}
		binding = test.binding
		binding.Variables = append([]string{}, binding.Variables...)
		binding.Variables[0] = "diagnosis"
		if reason := templateReason(test.template, binding); reason != "template_variable_mismatch" {
			t.Fatal("clinical variable accepted")
		}
	}
	reminder := templates[1]
	binding := TemplateBinding{ProviderID: "444", Purpose: Reminder, Variables: []string{"business_name", "business_name", "appointment_time"}, ReviewedContentHash: ContentHash(reminder)}
	if reason := templateReason(reminder, binding); reason != "template_variable_mismatch" {
		t.Fatal("duplicate named variable hid a missing binding")
	}
	reminder.Components = reminder.Components[:1]
	binding.Variables = []string{"business_name", "appointment_date", "appointment_time"}
	binding.ReviewedContentHash = ContentHash(reminder)
	if reason := templateReason(reminder, binding); reason != "unsupported_template" {
		t.Fatal("reminder without confirm/cancel buttons accepted")
	}
}

func TestGraphPaginationPinsOriginPathAndVersionWithoutFollowingProviderURLs(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-token" || r.URL.Query().Get("access_token") != "" {
			t.Error("bearer credential was absent or leaked in query")
		}
		if r.URL.Path == "/v26.0/111/phone_numbers" {
			if r.URL.Query().Get("after") == "" {
				json.NewEncoder(w).Encode(map[string]any{"data": []ProviderPhone{}, "paging": map[string]any{
					"next": "https://untrusted.invalid/?access_token=must-not-follow", "cursors": map[string]string{"after": "next-page"}}})
			} else if r.URL.Query().Get("after") == "next-page" {
				json.NewEncoder(w).Encode(map[string]any{"data": []ProviderPhone{{ID: "222", DisplayPhoneNumber: "+5511999999999", VerifiedName: "Fixture", Status: "CONNECTED", VerificationStatus: "VERIFIED"}}})
			} else {
				t.Error("unexpected pagination cursor")
			}
			return
		}
		if r.URL.Path != "/v26.0/111/message_templates" {
			t.Errorf("unversioned/foreign Graph path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"data": fixtureTemplates()})
	}))
	defer server.Close()
	graph := NewGraph(testSecrets{"WHATSAPP_TOKEN": "fixture-token"})
	graph.base, graph.client = server.URL+"/"+GraphVersion, server.Client()
	phone, templates, err := graph.Snapshot(context.Background(), "111", "222", "WHATSAPP_TOKEN")
	if err != nil || phone.ID != "222" || len(templates) != 2 || calls.Load() != 3 {
		t.Fatalf("versioned paginated snapshot failed: calls=%d error=%v", calls.Load(), err)
	}
	if _, _, err := graph.Snapshot(context.Background(), "../111", "222", "WHATSAPP_TOKEN"); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("invalid provider identifier reached HTTP boundary")
	}
}

func TestProviderErrorsRedirectsAndInvalidBodiesAreExplicitAndDoNotExposeCredentials(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer target.Close()
	for _, test := range []struct {
		name     string
		status   int
		body     string
		redirect string
	}{
		{"provider error", 400, `{"error":{"message":"fixture-token"}}`, ""},
		{"successful error envelope", 200, `{"error":{"message":"fixture-token"}}`, ""},
		{"missing data", 200, `{}`, ""},
		{"oversized body", 200, strings.Repeat("x", 1024*1024+1), ""},
		{"redirect", 302, "", target.URL},
		{"repeated cursor", 200, `{"data":[],"paging":{"next":"ignored","cursors":{"after":"same"}}}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.redirect != "" {
					w.Header().Set("Location", test.redirect)
				}
				w.WriteHeader(test.status)
				w.Write([]byte(test.body))
			}))
			defer server.Close()
			graph := NewGraph(testSecrets{"WHATSAPP_TOKEN": "fixture-token"})
			graph.base, graph.client = server.URL+"/"+GraphVersion, server.Client()
			_, _, err := graph.Snapshot(context.Background(), "111", "222", "WHATSAPP_TOKEN")
			if err == nil || strings.Contains(err.Error(), "fixture-token") || !errors.Is(err, ErrProvider) {
				t.Fatalf("provider failure was hidden or disclosed a credential: %v", err)
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("redirect forwarded a provider credential")
	}
}
