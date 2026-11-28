package authmail

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type recorder struct {
	sent []Message
	fail error
}

func (r *recorder) Send(_ context.Context, message Message) error {
	if r.fail != nil {
		return r.fail
	}
	r.sent = append(r.sent, message)
	return nil
}

var key = []byte("0123456789abcdef0123456789abcdef")
var secret = "v1,whsec_" + base64.StdEncoding.EncodeToString(key)
var now = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func newHook(t *testing.T, mailer Mailer) *Hook {
	t.Helper()
	hook, err := NewHook(secret, "https://abcd.supabase.co", mailer)
	if err != nil {
		t.Fatal(err)
	}
	hook.Clock = fixedClock{now: now}
	return hook
}

func signed(t *testing.T, body []byte, id string, at time.Time, signingKey []byte) *http.Request {
	t.Helper()
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, signingKey)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/supabase/email", strings.NewReader(string(body)))
	request.Header.Set("webhook-id", id)
	request.Header.Set("webhook-timestamp", stamp)
	request.Header.Set("webhook-signature", "v1,bm9wZQ== v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return request
}

func payload(action string, change func(*Payload)) []byte {
	var p Payload
	p.User.ID = "u-1"
	p.User.Email = "dona@exemplo.com"
	p.User.UserMetadata = map[string]any{"name": "Carla Mendes"}
	p.EmailData.EmailActionType = action
	p.EmailData.Token = "123456"
	p.EmailData.TokenHash = "hash-atual-1234567890"
	p.EmailData.RedirectTo = "https://ganiza.app/entrar"
	p.EmailData.SiteURL = "https://ganiza.app"
	if change != nil {
		change(&p)
	}
	raw, _ := json.Marshal(p)
	return raw
}

func TestHookSendsSignedRequestsThroughTheMailer(t *testing.T) {
	mailer := &recorder{}
	hook := newHook(t, mailer)
	response := httptest.NewRecorder()
	hook.ServeHTTP(response, signed(t, payload("signup", nil), "msg_1", now, key))
	if response.Code != http.StatusOK || response.Body.String() != "{}" {
		t.Fatalf("status %d %s", response.Code, response.Body)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("sent %d", len(mailer.sent))
	}
	message := mailer.sent[0]
	if message.To != "dona@exemplo.com" || message.Subject != "Confirme seu e-mail no Ganiza" || message.IdempotencyKey != "msg_1:0" {
		t.Fatalf("message %+v", message)
	}
	link := "https://abcd.supabase.co/auth/v1/verify?redirect_to=https%3A%2F%2Fganiza.app%2Fentrar&amp;token=hash-atual-1234567890&amp;type=signup"
	if !strings.Contains(message.HTML, "Olá, Carla!") || !strings.Contains(message.HTML, link) {
		t.Fatalf("html misses greeting or link:\n%s", message.HTML)
	}
	if !strings.Contains(message.Text, "Confirmar meu e-mail: https://abcd.supabase.co/auth/v1/verify?") {
		t.Fatalf("text %s", message.Text)
	}

	for name, request := range map[string]*http.Request{
		"wrong key": signed(t, payload("signup", nil), "msg_2", now, []byte("another-key-another-key-another!!")),
		"too old":   signed(t, payload("signup", nil), "msg_3", now.Add(-10*time.Minute), key),
		"future":    signed(t, payload("signup", nil), "msg_4", now.Add(10*time.Minute), key),
	} {
		response := httptest.NewRecorder()
		hook.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", name, response.Code)
		}
	}
	tampered := signed(t, payload("signup", nil), "msg_5", now, key)
	tampered.Body = io.NopCloser(strings.NewReader(string(payload("signup", func(p *Payload) { p.User.Email = "atacante@exemplo.com" }))))
	response = httptest.NewRecorder()
	hook.ServeHTTP(response, tampered)
	if response.Code != http.StatusUnauthorized || len(mailer.sent) != 1 {
		t.Fatalf("tampered body accepted: %d", response.Code)
	}

	// Falha no Resend vira erro para o Supabase (a pessoa vê que o e-mail não saiu).
	failing := newHook(t, &recorder{fail: errors.New("down")})
	response = httptest.NewRecorder()
	failing.ServeHTTP(response, signed(t, payload("recovery", nil), "msg_6", now, key))
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), `"http_code":500`) {
		t.Fatalf("failure: %d %s", response.Code, response.Body)
	}
}

func TestEveryAccessEmailIsInPortugueseWithTheRightLink(t *testing.T) {
	hook := newHook(t, &recorder{})
	cases := map[string]struct{ subject, button string }{
		"signup":                           {"Confirme seu e-mail no Ganiza", "Confirmar meu e-mail"},
		"invite":                           {"Seu acesso ao Ganiza está pronto", "Criar minha senha"},
		"recovery":                         {"Crie uma nova senha no Ganiza", "Criar nova senha"},
		"magiclink":                        {"Seu link de acesso ao Ganiza", "Entrar no Ganiza"},
		"reauthentication":                 {"Seu código do Ganiza: 123456", ""},
		"password_changed_notification":    {"Sua senha do Ganiza foi alterada", ""},
		"mfa_factor_enrolled_notification": {"Aviso de segurança da sua conta no Ganiza", ""},
	}
	for action, want := range cases {
		var p Payload
		_ = json.Unmarshal(payload(action, nil), &p)
		messages, err := hook.Messages(p)
		if err != nil || len(messages) != 1 {
			t.Fatalf("%s: %v %d", action, err, len(messages))
		}
		m := messages[0]
		if m.Subject != want.subject {
			t.Errorf("%s subject %q", action, m.Subject)
		}
		hasLink := strings.Contains(m.HTML, "/auth/v1/verify?")
		if (want.button != "") != hasLink || (want.button != "" && !strings.Contains(m.HTML, want.button)) {
			t.Errorf("%s link/button mismatch", action)
		}
		if want.button != "" && !strings.Contains(m.HTML, "type="+action) {
			t.Errorf("%s: link type", action)
		}
	}
	var p Payload
	_ = json.Unmarshal(payload("desconhecido", nil), &p)
	if _, err := hook.Messages(p); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown action: %v", err)
	}
	// Nome com marcação não vira HTML.
	_ = json.Unmarshal(payload("signup", func(p *Payload) { p.User.UserMetadata["name"] = "<b>Ana</b>" }), &p)
	messages, _ := hook.Messages(p)
	if strings.Contains(messages[0].HTML, "<b>Ana") {
		t.Fatal("name was not escaped")
	}
}

func TestEmailChangeGoesToBothAddressesWithSwappedHashes(t *testing.T) {
	hook := newHook(t, &recorder{})
	var p Payload
	_ = json.Unmarshal(payload("email_change", func(p *Payload) {
		p.User.NewEmail = "nova@exemplo.com"
		p.EmailData.TokenHashNew = "hash-para-o-atual-123"
		p.EmailData.TokenHash = "hash-para-o-novo-1234"
	}), &p)
	messages, err := hook.Messages(p)
	if err != nil || len(messages) != 2 {
		t.Fatalf("%v %d", err, len(messages))
	}
	tokenOf := func(m Message) string {
		start := strings.Index(m.Text, "https://")
		link, _ := url.Parse(strings.Fields(m.Text[start:])[0])
		return link.Query().Get("token")
	}
	if messages[0].To != "dona@exemplo.com" || tokenOf(messages[0]) != "hash-para-o-atual-123" {
		t.Fatalf("current address got %s %s", messages[0].To, tokenOf(messages[0]))
	}
	if messages[1].To != "nova@exemplo.com" || tokenOf(messages[1]) != "hash-para-o-novo-1234" {
		t.Fatalf("new address got %s %s", messages[1].To, tokenOf(messages[1]))
	}
	// Sem "troca segura": um e-mail só, para o endereço novo.
	p.EmailData.TokenHashNew = ""
	messages, _ = hook.Messages(p)
	if len(messages) != 1 || messages[0].To != "nova@exemplo.com" {
		t.Fatalf("single change %+v", messages)
	}
}

func TestResendRequest(t *testing.T) {
	var got struct {
		auth, idempotency string
		body              map[string]any
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.auth, got.idempotency = r.Header.Get("Authorization"), r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		if got.body["subject"] == "falha" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"name":"validation_error","message":"domain not verified"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"e-1"}`))
	}))
	defer server.Close()
	if _, err := NewResend("", "Ganiza <a@b.com>", ""); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := NewResend("re_x", "não é e-mail", ""); err == nil {
		t.Fatal("bad from accepted")
	}
	client, err := NewResend("re_test", "Ganiza <acesso@ganiza.app>", "contato@ganiza.app")
	if err != nil {
		t.Fatal(err)
	}
	client.Endpoint = server.URL
	if err := client.Send(context.Background(), Message{To: "a@b.com", Subject: "Oi", HTML: "<p>x</p>", Text: "x", IdempotencyKey: "msg_1:0"}); err != nil {
		t.Fatal(err)
	}
	if got.auth != "Bearer re_test" || got.idempotency != "msg_1:0" || got.body["from"] != "Ganiza <acesso@ganiza.app>" ||
		got.body["reply_to"] != "contato@ganiza.app" || got.body["to"].([]any)[0] != "a@b.com" {
		t.Fatalf("request %+v", got)
	}
	if err := client.Send(context.Background(), Message{To: "a@b.com", Subject: "falha"}); err == nil || !strings.Contains(err.Error(), "domain not verified") {
		t.Fatalf("error %v", err)
	}
}

func TestHookSecretFormat(t *testing.T) {
	for _, bad := range []string{"", "v1,whsec_curto", "segredo"} {
		if _, err := NewHook(bad, "https://x.supabase.co", &recorder{}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
