package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

type isolationActor struct {
	cookie  *http.Cookie
	session identity.Session
}

type isolationScope struct {
	business business.Business
	owner    isolationActor
	campaign string
	reminder string
	// organizer é uma organizadora vinculada ao negócio (alvo dos termos).
	organizer string
	// departing é uma segunda organizadora vinculada, usada só pela rota que encerra o vínculo,
	// para não derrubar o acesso da organizadora principal no meio da matriz.
	departing string
}

type isolationGraph struct {
	scope        isolationScope
	professional catalog.Professional
	service      catalog.ServiceRecord
	client       crm.Client
	appointment  scheduling.Appointment
	block        scheduling.Block
	campaign     messaging.CampaignRecord
	message      string
	date         string
	nextDate     string
	reminder     int64
	reactivation int64
	lead         crm.Lead
	terms        int64
	closure      scheduling.Closure
	waiting      scheduling.WaitlistEntry
}

func (g isolationGraph) replace(value, resource string) string {
	account := g.scope.organizer
	if resource == "departing" {
		account = g.scope.departing
	}
	ids := map[string]string{
		"professional": g.professional.ID, "service": g.service.ID, "client": g.client.ID,
		"appointment": g.appointment.ID, "block": g.block.ID, "campaign": g.campaign.ID, "message": g.message,
		"lead": g.lead.ID, "closure": g.closure.ID, "waitlist": g.waiting.ID,
	}
	return strings.NewReplacer("{business_id}", g.scope.business.ID, "{id}", ids[resource],
		"{professional_id}", g.professional.ID, "{service_id}", g.service.ID, "{account_id}", account,
		"{date}", g.date, "{next_date}", g.nextDate).Replace(value)
}

func (g isolationGraph) at(hour string) string { return g.date + "T" + hour + ":00:00-03:00" }

// dayAt devolve o instante (UTC) do início de um dia relativo à data do grafo.
func (g isolationGraph) dayAt(offset int) time.Time {
	day, _ := time.Parse("2006-01-02", g.date)
	return day.AddDate(0, 0, offset).Add(3 * time.Hour)
}

func (g isolationGraph) appointmentInput() scheduling.AppointmentInput {
	return scheduling.AppointmentInput{ClientID: g.client.ID, ProfessionalID: g.professional.ID,
		ServiceID: g.service.ID, Start: g.at("12")}
}

func (g isolationGraph) audience() messaging.Audience {
	return messaging.Audience{Mode: "clients", ClientIDs: []string{g.client.ID}}
}

type isolationRoute struct {
	pattern   string
	resource  string
	query     string
	input     func(isolationGraph) any
	status    int
	ownerOnly bool
}

func isolationRoutes() []isolationRoute {
	const root = "/api/v1/businesses/{business_id}"
	return []isolationRoute{
		{pattern: "GET " + root + "/professionals", status: 200},
		{pattern: "POST " + root + "/professionals", status: 201, input: func(g isolationGraph) any {
			return catalog.ProfessionalInput{Name: "Created within " + g.scope.business.Name}
		}},
		{pattern: "PATCH " + root + "/professionals/{id}", resource: "professional", status: 200, input: func(g isolationGraph) any {
			return catalog.ProfessionalUpdate{Name: new("Renamed professional"), ExpectedVersion: g.professional.Version}
		}},
		{pattern: "GET " + root + "/services", status: 200},
		{pattern: "POST " + root + "/services", status: 201, input: func(g isolationGraph) any {
			return catalog.ServiceInput{Name: "Created within " + g.scope.business.Name, DurationMinutes: 30}
		}},
		{pattern: "PATCH " + root + "/services/{id}", resource: "service", status: 200, input: func(g isolationGraph) any {
			return catalog.ServiceUpdate{Name: new("Renamed service"), ExpectedVersion: g.service.Version}
		}},
		{pattern: "GET " + root + "/clients", status: 200},
		{pattern: "POST " + root + "/clients", status: 201, input: func(g isolationGraph) any {
			return crm.ClientInput{Name: "Created within " + g.scope.business.Name}
		}},
		{pattern: "GET " + root + "/clients/{id}", resource: "client", status: 200},
		{pattern: "PATCH " + root + "/clients/{id}", resource: "client", status: 200, input: func(g isolationGraph) any {
			return crm.ClientUpdate{Name: new("Renamed client"), ExpectedVersion: g.client.Version}
		}},
		{pattern: "GET " + root + "/professionals/{id}/working-intervals", resource: "professional", status: 200},
		{pattern: "PUT " + root + "/professionals/{id}/working-intervals", resource: "professional", status: 200, input: func(g isolationGraph) any {
			return scheduling.WeeklyInput{ExpectedVersion: g.professional.Version,
				Intervals: []scheduling.WorkingInterval{{Weekday: 1, StartMinute: 480, EndMinute: 1080}}}
		}},
		{pattern: "GET " + root + "/blocks", query: "?professional_id={professional_id}", status: 200},
		{pattern: "POST " + root + "/blocks", status: 201, input: func(g isolationGraph) any {
			return map[string]any{"professional_id": g.professional.ID, "start": g.at("16"), "end": g.at("17")}
		}},
		{pattern: "GET " + root + "/blocks/{id}", resource: "block", status: 200},
		{pattern: "PUT " + root + "/blocks/{id}", resource: "block", status: 200, input: func(g isolationGraph) any {
			return map[string]any{"start": g.at("15"), "end": g.at("16"), "expected_version": g.block.Version}
		}},
		{pattern: "DELETE " + root + "/blocks/{id}", resource: "block", status: 204, input: func(g isolationGraph) any {
			return map[string]int64{"expected_version": g.block.Version}
		}},
		{pattern: "GET " + root + "/availability", query: "?date={date}&professional_id={professional_id}&service_id={service_id}", status: 200},
		{pattern: "GET " + root + "/appointments", query: "?date={date}&professional_id={professional_id}", status: 200},
		{pattern: "POST " + root + "/appointments", status: 201, input: func(g isolationGraph) any { return g.appointmentInput() }},
		{pattern: "GET " + root + "/appointments/{id}", resource: "appointment", status: 200},
		{pattern: "PUT " + root + "/appointments/{id}", resource: "appointment", status: 200, input: func(g isolationGraph) any {
			return scheduling.AppointmentUpdate{AppointmentInput: g.appointmentInput(), ExpectedVersion: g.appointment.Version}
		}},
		{pattern: "POST " + root + "/appointments/{id}/outcomes", resource: "appointment", status: 200, input: func(g isolationGraph) any {
			return scheduling.OutcomeInput{Status: scheduling.Canceled, ExpectedVersion: g.appointment.Version}
		}},
		{pattern: "GET " + root + "/clients/{id}/history", resource: "client", status: 200},
		{pattern: "GET " + root + "/appointments/{id}/history", resource: "appointment", status: 200},
		{pattern: "GET " + root + "/client-segments", query: "?history=none", status: 200},
		{pattern: "GET " + root + "/clients/{id}/relationship", resource: "client", status: 200},
		{pattern: "GET " + root + "/indicators", query: "?from={date}&to={next_date}", status: 200},
		{pattern: "GET " + root + "/whatsapp-channel", status: 200},
		{pattern: "GET " + root + "/message-templates", query: "?purpose=campaign", status: 200},
		{pattern: "GET " + root + "/clients/{id}/consents", resource: "client", status: 200},
		{pattern: "POST " + root + "/clients/{id}/consents", resource: "client", status: 201, input: func(g isolationGraph) any {
			return messaging.ConsentInput{Purpose: messaging.Campaign, State: "revoked", Source: "Isolation fixture",
				OccurredAt:  time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Microsecond).Format(time.RFC3339Nano),
				Destination: g.client.Phone, ExpectedDestinationVersion: g.client.DestinationVersion, ExpectedVersion: new(int64(1))}
		}},
		{pattern: "GET " + root + "/clients/{id}/consent-history", resource: "client", status: 200},
		{pattern: "POST " + root + "/campaigns/preview", status: 200, input: func(g isolationGraph) any {
			return messaging.CampaignPreviewInput{TemplateID: g.scope.campaign, Audience: g.audience()}
		}},
		{pattern: "POST " + root + "/campaigns", status: 201, input: func(g isolationGraph) any {
			return messaging.CampaignInput{TemplateID: g.scope.campaign, Audience: g.audience(),
				SendAt: time.Now().UTC().Add(48 * time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano)}
		}},
		{pattern: "GET " + root + "/campaigns", status: 200},
		{pattern: "GET " + root + "/campaigns/{id}", resource: "campaign", status: 200},
		{pattern: "POST " + root + "/campaigns/{id}/cancel", resource: "campaign", status: 200, input: func(g isolationGraph) any {
			return map[string]int64{"expected_version": g.campaign.Version}
		}},
		{pattern: "GET " + root + "/reactivation-rule", status: 200},
		{pattern: "PUT " + root + "/reactivation-rule", status: 200, input: func(g isolationGraph) any {
			return messaging.ReactivationInput{Enabled: false, InactiveDays: 30, TemplateID: g.scope.campaign, ExpectedVersion: new(g.reactivation)}
		}},
		{pattern: "GET " + root + "/reminder-settings", status: 200},
		{pattern: "PUT " + root + "/reminder-settings", status: 200, input: func(g isolationGraph) any {
			return messaging.ReminderInput{Enabled: false, LeadMinutes: 60, TemplateID: g.scope.reminder, ExpectedVersion: new(g.reminder)}
		}},
		// Sem preço no serviço da fixture: 409 no_deposit prova acesso autorizado sem efeitos.
		{pattern: "POST " + root + "/appointments/{id}/deposit", resource: "appointment", status: 409, input: func(g isolationGraph) any {
			return scheduling.DepositInput{Paid: true, ExpectedVersion: g.appointment.Version}
		}},
		{pattern: "GET " + root + "/booking-link", status: 200},
		{pattern: "PUT " + root + "/booking-link", status: 200, ownerOnly: true, input: func(g isolationGraph) any {
			return map[string]bool{"enabled": false}
		}},
		{pattern: "GET " + root + "/leads", status: 200},
		{pattern: "POST " + root + "/leads", status: 201, input: func(g isolationGraph) any {
			return crm.LeadInput{Name: "Lead within " + g.scope.business.Name, Source: "instagram"}
		}},
		{pattern: "PATCH " + root + "/leads/{id}", resource: "lead", status: 200, input: func(g isolationGraph) any {
			return crm.LeadUpdate{NextStep: new("Ligar amanhã"), ExpectedVersion: g.lead.Version}
		}},
		{pattern: "POST " + root + "/leads/{id}/convert", resource: "lead", status: 200, input: func(g isolationGraph) any {
			return crm.LeadConversion{ExpectedVersion: g.lead.Version}
		}},
		{pattern: "GET " + root + "/organizer-results", query: "?month=2026-11", status: 200},
		{pattern: "PUT " + root + "/organizer-terms/{account_id}", status: 200, ownerOnly: true, input: func(g isolationGraph) any {
			return crm.TermsInput{MonthlyFeeCents: 25000, CommissionBps: 1000, ExpectedVersion: g.terms}
		}},
		{pattern: "GET " + root + "/closures", status: 200},
		{pattern: "POST " + root + "/closures", status: 201, input: func(g isolationGraph) any {
			return scheduling.ClosureInput{Start: g.dayAt(5), End: g.dayAt(6), Reason: "Feriado"}
		}},
		{pattern: "DELETE " + root + "/closures/{id}", resource: "closure", status: 204, input: func(g isolationGraph) any {
			return map[string]int64{"expected_version": g.closure.Version}
		}},
		{pattern: "POST " + root + "/appointment-series", status: 201, input: func(g isolationGraph) any {
			input := g.appointmentInput()
			input.Start = g.at("11")
			return scheduling.SeriesInput{AppointmentInput: input, EveryWeeks: 1, Count: 2}
		}},
		{pattern: "POST " + root + "/appointments/{id}/cancel-following", resource: "appointment", status: 409, input: func(g isolationGraph) any {
			return map[string]int64{"expected_version": g.appointment.Version}
		}},
		{pattern: "POST " + root + "/appointments/{id}/client-link", resource: "appointment", status: 200},
		{pattern: "PUT " + root + "/professionals/{id}/commission", resource: "professional", status: 200, ownerOnly: true, input: func(g isolationGraph) any {
			return map[string]int64{"commission_bps": 1000, "expected_version": g.professional.Version}
		}},
		{pattern: "GET " + root + "/professional-results", query: "?month=2026-11", status: 200, ownerOnly: true},
		{pattern: "GET " + root + "/organizer-results/{account_id}/report", query: "?month=2026-11", status: 200},
		{pattern: "GET " + root + "/organizers", status: 200, ownerOnly: true},
		{pattern: "DELETE " + root + "/organizers/{account_id}", resource: "departing", status: 204, ownerOnly: true},
		{pattern: "GET " + root + "/waitlist", status: 200},
		{pattern: "POST " + root + "/waitlist", status: 201, input: func(g isolationGraph) any {
			return scheduling.WaitlistInput{ClientID: g.client.ID, ServiceID: g.service.ID, ProfessionalID: g.professional.ID, EarliestDate: g.date, LatestDate: g.date}
		}},
		{pattern: "DELETE " + root + "/waitlist/{id}", resource: "waitlist", status: 204, input: func(g isolationGraph) any {
			return map[string]int64{"expected_version": g.waiting.Version}
		}},
		{pattern: "GET " + root + "/finance", query: "?month=2026-11", status: 200, ownerOnly: true},
		{pattern: "GET " + root + "/finance/export", query: "?month=2026-11", status: 200, ownerOnly: true},
		{pattern: "GET " + root + "/messages", status: 200},
		{pattern: "GET " + root + "/messages/{id}/attempts", resource: "message", status: 200},
	}
}

func TestBusinessIsolationRouteInventory(t *testing.T) {
	expected := map[string]bool{}
	for _, route := range isolationRoutes() {
		if expected[route.pattern] {
			t.Fatal("duplicate isolation matrix route", route.pattern)
		}
		expected[route.pattern] = true
	}
	registered := map[string]bool{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (method.Sel.Name != "Handle" && method.Sel.Name != "HandleFunc") {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(pattern, " /api/v1/businesses/{business_id}/") {
				registered[pattern] = true
			}
			return true
		})
	}
	if !reflect.DeepEqual(expected, registered) || len(expected) == 0 {
		t.Fatalf("isolation matrix must exactly cover registered business routes: matrix=%d registered=%d", len(expected), len(registered))
	}
}

type isolationFixture struct {
	db      *testkit.Database
	handler http.Handler
}

func (f isolationFixture) request(t *testing.T, actor isolationActor, method, path string, input any, want int, output any) []byte {
	t.Helper()
	var body []byte
	var err error
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewReader(body))
	request.Header.Set("Origin", "http://127.0.0.1")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", actor.session.CSRFToken)
	request.Header.Set("Idempotency-Key", httpapi.NewID())
	if actor.cookie != nil {
		request.AddCookie(actor.cookie)
	}
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	if response.Code != want {
		var problem httpapi.Problem
		if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
			t.Fatalf("%s %s status=%d want=%d with a non-problem response", method, path, response.Code, want)
		}
		t.Fatalf("%s %s status=%d want=%d code=%s", method, path, response.Code, want, problem.Code)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("business response may be cached by an intermediary")
	}
	if want >= 400 {
		var problem httpapi.Problem
		if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
			t.Fatal(err)
		}
		if problem.Status != want || problem.RequestID == "" || problem.RequestID != response.Header().Get("X-Request-ID") {
			t.Fatal("invalid denial problem")
		}
		if want == 404 && (problem.Code != "not_found" || problem.Detail != "" || len(problem.Conflicts) != 0 || len(problem.FieldErrors) != 0) {
			t.Fatal("scope denial disclosed resource existence or content")
		}
	}
	if output != nil {
		if err := json.Unmarshal(response.Body.Bytes(), output); err != nil {
			t.Fatal(err)
		}
	}
	return response.Body.Bytes()
}

func (f isolationFixture) actor(t *testing.T, account identity.Account, password string) isolationActor {
	t.Helper()
	body, err := json.Marshal(map[string]string{"login": account.Login, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/sessions", bytes.NewReader(body))
	request.Header.Set("Origin", "http://127.0.0.1")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	if response.Code != 204 || len(response.Result().Cookies()) != 1 {
		t.Fatal("actual isolation actor login failed")
	}
	actor := isolationActor{cookie: response.Result().Cookies()[0]}
	f.request(t, actor, "GET", "/api/v1/me", nil, 200, &actor.session)
	return actor
}

func (f isolationFixture) graph(t *testing.T, scope isolationScope) isolationGraph {
	t.Helper()
	day := time.Now().UTC().AddDate(0, 0, 14)
	for day.Weekday() != time.Monday {
		day = day.AddDate(0, 0, 1)
	}
	g := isolationGraph{scope: scope, date: day.Format("2006-01-02"), nextDate: day.AddDate(0, 0, 1).Format("2006-01-02")}
	path := "/api/v1/businesses/" + scope.business.ID
	f.request(t, scope.owner, "POST", path+"/professionals", catalog.ProfessionalInput{Name: scope.business.Name + " professional"}, 201, &g.professional)
	var week scheduling.WeeklyAvailability
	f.request(t, scope.owner, "PUT", path+"/professionals/"+g.professional.ID+"/working-intervals",
		scheduling.WeeklyInput{ExpectedVersion: g.professional.Version,
			Intervals: []scheduling.WorkingInterval{{Weekday: 1, StartMinute: 480, EndMinute: 1080}}}, 200, &week)
	g.professional.Version = week.Version
	f.request(t, scope.owner, "POST", path+"/services", catalog.ServiceInput{Name: scope.business.Name + " service", DurationMinutes: 30}, 201, &g.service)
	f.request(t, scope.owner, "POST", path+"/clients", crm.ClientInput{Name: scope.business.Name + " client", Phone: "+5511999999999"}, 201, &g.client)
	input := g.appointmentInput()
	input.Start = g.at("10")
	f.request(t, scope.owner, "POST", path+"/appointments", input, 201, &g.appointment)
	f.request(t, scope.owner, "POST", path+"/blocks",
		map[string]string{"professional_id": g.professional.ID, "start": g.at("14"), "end": g.at("15")}, 201, &g.block)
	f.request(t, scope.owner, "POST", path+"/clients/"+g.client.ID+"/consents", messaging.ConsentInput{
		Purpose: messaging.Campaign, State: "granted", Source: "Synthetic isolation fixture",
		OccurredAt: time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano), Destination: g.client.Phone,
		ExpectedDestinationVersion: g.client.DestinationVersion, ExpectedVersion: new(int64(0)),
	}, 201, nil)
	f.request(t, scope.owner, "POST", path+"/campaigns", messaging.CampaignInput{TemplateID: scope.campaign, Audience: g.audience(),
		SendAt: time.Now().UTC().Add(48 * time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano)}, 201, &g.campaign)
	var reminder messaging.ReminderSettings
	var reactivation messaging.ReactivationRule
	f.request(t, scope.owner, "GET", path+"/reminder-settings", nil, 200, &reminder)
	f.request(t, scope.owner, "GET", path+"/reactivation-rule", nil, 200, &reactivation)
	g.reminder, g.reactivation, g.message = reminder.Version, reactivation.Version, httpapi.NewID()
	f.request(t, scope.owner, "POST", path+"/closures", scheduling.ClosureInput{Start: g.dayAt(-1), End: g.dayAt(0), Reason: "Folga"}, 201, &g.closure)
	f.request(t, scope.owner, "POST", path+"/waitlist", scheduling.WaitlistInput{ClientID: g.client.ID, ServiceID: g.service.ID,
		EarliestDate: g.date, LatestDate: g.date}, 201, &g.waiting)
	f.request(t, scope.owner, "POST", path+"/leads", crm.LeadInput{Name: scope.business.Name + " lead", Source: "referral"}, 201, &g.lead)
	if err := f.db.Migrator.QueryRow(context.Background(), `SELECT COALESCE(max(version),0) FROM organizer_terms
		WHERE business_id=$1 AND account_id=$2`, scope.business.ID, scope.organizer).Scan(&g.terms); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Migrator.Exec(context.Background(), `INSERT INTO message_intents
		(id,business_id,client_id,kind,logical_key,campaign_id,authorizer_id,configuration_version,template_id,status,reason)
		VALUES($1,$2,$3,'scheduled_campaign',$4,$5,$6,1,$7,'skipped','frequency_limited')`,
		g.message, scope.business.ID, g.client.ID, "campaign:"+g.campaign.ID+":"+g.client.ID,
		g.campaign.ID, scope.owner.session.Account.ID, scope.campaign); err != nil {
		t.Fatal(err)
	}
	return g
}

func (f isolationFixture) fingerprints(t *testing.T) map[string][32]byte {
	t.Helper()
	ctx := context.Background()
	rows, err := f.db.Migrator.Query(ctx, "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename")
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		t.Fatal("cannot read isolated table inventory")
	}
	result := map[string][32]byte{}
	for _, name := range names {
		var content string
		query := "SELECT COALESCE(jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r)::text),'[]'::jsonb)::text FROM " +
			pgx.Identifier{"public", name}.Sanitize() + " r"
		if err := f.db.Migrator.QueryRow(ctx, query).Scan(&content); err != nil {
			t.Fatal("cannot fingerprint isolated table", name)
		}
		result[name] = sha256.Sum256([]byte(content))
	}
	return result
}

func (f isolationFixture) checkUnchanged(t *testing.T, before map[string][32]byte) {
	t.Helper()
	if !reflect.DeepEqual(before, f.fingerprints(t)) {
		t.Fatal("denied cross-scope operations changed persisted data")
	}
}

func TestBusinessIsolationAcrossEveryHTTPRoute(t *testing.T) {
	ctx := context.Background()
	database := testkit.NewDatabase(t)
	db := &store.Store{Pool: database.Pool}
	accounts := &identity.Service{DB: db}
	initial := rand.Text()
	admin, err := accounts.Bootstrap(ctx, "Isolation administrator", "isolation.admin", initial)
	if err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	admin, err = accounts.ChangePassword(ctx, admin.ID, "", initial, password, admin.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{Origin: "http://127.0.0.1", AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	fixture := isolationFixture{db: database, handler: New(db, sessions)}
	administrator := fixture.actor(t, admin, password)
	newActor := func(login string) isolationActor {
		t.Helper()
		credential, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{Name: login, Login: login})
		if err != nil {
			t.Fatal(err)
		}
		password := rand.Text()
		account, err := accounts.ChangePassword(ctx, credential.Account.ID, "", credential.InitialPassword, password, credential.Account.CredentialVersion)
		if err != nil {
			t.Fatal(err)
		}
		return fixture.actor(t, account, password)
	}
	owners := []isolationActor{newActor("isolation.owner.a"), newActor("isolation.owner.b")}
	organizer := newActor("isolation.organizer")
	businesses := &business.Service{DB: db}
	scopes := make([]isolationScope, 2)
	for index, name := range []string{"Scope Alpha", "Scope Beta"} {
		record, err := businesses.Create(ctx, admin.ID, "", name, "America/Sao_Paulo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := businesses.Assign(ctx, admin.ID, "", record.ID, owners[index].session.Account.ID, business.Owner); err != nil {
			t.Fatal(err)
		}
		// CRM, campanhas, reativação e WhatsApp são da organizadora: a conta aqui acumula os dois papéis
		// para exercitar todas as rotas; a restrição em si é testada em TestOrganizerOnlyAreas.
		if _, err := businesses.Assign(ctx, admin.ID, "", record.ID, owners[index].session.Account.ID, business.Organizer); err != nil {
			t.Fatal(err)
		}
		scope := isolationScope{business: record, owner: owners[index], campaign: httpapi.NewID(), reminder: httpapi.NewID()}
		channel := httpapi.NewID()
		if _, err := database.Migrator.Exec(ctx, `INSERT INTO whatsapp_channels
			(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,display_phone_number,verified_name,
			 enabled,provider_status,verification_status,synced_at)
			VALUES($1,$2,'100',$3,'WHATSAPP_ISOLATION_TOKEN','WHATSAPP_ISOLATION_APP_SECRET','WHATSAPP_ISOLATION_VERIFY',
			 '+5511999999999','Synthetic isolation channel',true,'CONNECTED','VERIFIED',clock_timestamp())`,
			channel, record.ID, strconv.Itoa(200+index)); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Migrator.Exec(ctx, `INSERT INTO message_templates
			(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
			 variables,reviewed_content_hash,blocked_reason,enabled)
			VALUES($1,$3,$4,'300','isolation_campaign','pt_BR','MARKETING','campaign','APPROVED','POSITIONAL',
			 ARRAY['business_name'],repeat('a',64),'',true),
			($2,$3,$4,'400','isolation_reminder','pt_BR','UTILITY','reminder','APPROVED','POSITIONAL',
			 ARRAY['business_name','appointment_date','appointment_time'],repeat('b',64),'',true)`,
			scope.campaign, scope.reminder, record.ID, channel); err != nil {
			t.Fatal(err)
		}
		prefix := "/api/v1/businesses/" + record.ID
		fixture.request(t, scope.owner, "PUT", prefix+"/reminder-settings",
			messaging.ReminderInput{Enabled: false, LeadMinutes: 60, TemplateID: scope.reminder, ExpectedVersion: new(int64(0))}, 200, nil)
		fixture.request(t, scope.owner, "PUT", prefix+"/reactivation-rule",
			messaging.ReactivationInput{Enabled: false, InactiveDays: 30, TemplateID: scope.campaign, ExpectedVersion: new(int64(0))}, 200, nil)
		scopes[index] = scope
	}
	assignment, err := businesses.Assign(ctx, admin.ID, "", scopes[0].business.ID, organizer.session.Account.ID, business.Organizer)
	if err != nil {
		t.Fatal(err)
	}
	scopes[0].organizer = organizer.session.Account.ID
	betaOrganizer := newActor("isolation.organizer.beta")
	if _, err := businesses.Assign(ctx, admin.ID, "", scopes[1].business.ID, betaOrganizer.session.Account.ID, business.Organizer); err != nil {
		t.Fatal(err)
	}
	scopes[1].organizer = betaOrganizer.session.Account.ID
	for index := range scopes {
		departing := newActor("isolation.departing." + strconv.Itoa(index))
		if _, err := businesses.Assign(ctx, admin.ID, "", scopes[index].business.ID, departing.session.Account.ID, business.Organizer); err != nil {
			t.Fatal(err)
		}
		scopes[index].departing = departing.session.Account.ID
	}
	routes := isolationRoutes()
	graphs := []isolationGraph{fixture.graph(t, scopes[0]), fixture.graph(t, scopes[1])}
	for _, g := range graphs {
		day, err := time.Parse("2006-01-02", g.date)
		if err != nil {
			t.Fatal(err)
		}
		input := g.appointmentInput()
		input.Start = day.AddDate(0, 0, -28).Format("2006-01-02") + "T10:00:00-03:00"
		path := "/api/v1/businesses/" + g.scope.business.ID + "/appointments"
		var past scheduling.Appointment
		fixture.request(t, g.scope.owner, "POST", path, input, 201, &past)
		fixture.request(t, g.scope.owner, "POST", path+"/"+past.ID+"/outcomes",
			scheduling.OutcomeInput{Status: scheduling.Completed, ExpectedVersion: past.Version}, 200, nil)
	}
	var administrativeWorkspaces httpapi.PageResult[business.Workspace]
	fixture.request(t, administrator, "GET", "/api/v1/businesses", nil, 200, &administrativeWorkspaces)
	if len(administrativeWorkspaces.Items) != 0 {
		t.Fatal("administration alone granted business access")
	}
	actors := []struct {
		name  string
		actor isolationActor
		scope int
	}{
		{"owner-a", owners[0], 0}, {"owner-b", owners[1], 1}, {"linked-organizer", organizer, 0},
	}
	for _, entry := range actors {
		t.Run(entry.name, func(t *testing.T) {
			var workspaces httpapi.PageResult[business.Workspace]
			fixture.request(t, entry.actor, "GET", "/api/v1/businesses", nil, 200, &workspaces)
			if len(workspaces.Items) != 1 || workspaces.Items[0].ID != scopes[entry.scope].business.ID {
				t.Fatal("workspace selector crossed active assignments")
			}
			// As responsáveis deste teste também são organizadoras do próprio negócio (veja a montagem).
			want := []business.Role{business.Organizer, business.Owner}
			if entry.name == "linked-organizer" {
				want = []business.Role{business.Organizer}
			}
			if !slices.Equal(workspaces.Items[0].Roles, want) {
				t.Fatalf("workspace selector misrepresented the current business roles: %v", workspaces.Items[0].Roles)
			}
			for _, route := range routes {
				t.Run(route.pattern, func(t *testing.T) {
					method, path, _ := strings.Cut(route.pattern, " ")
					g := graphs[entry.scope]
					if method != "GET" {
						g = fixture.graph(t, scopes[entry.scope])
					}
					var input any
					if route.input != nil {
						input = route.input(g)
					}
					want := route.status
					if route.ownerOnly && entry.name == "linked-organizer" {
						want = 404
					}
					body := fixture.request(t, entry.actor, method, g.replace(path+route.query, route.resource), input, want, nil)
					if bytes.Contains(body, []byte(scopes[1-entry.scope].business.ID)) ||
						bytes.Contains(body, []byte(scopes[1-entry.scope].business.Name)) {
						t.Fatal("authorized response leaked another business")
					}
					if strings.HasSuffix(route.pattern, "/clients/{id}/history") {
						var history scheduling.ConsumptionHistory
						if err := json.Unmarshal(body, &history); err != nil {
							t.Fatal(err)
						}
						if len(history.Items) != 1 || history.Items[0].ClientID != g.client.ID ||
							history.Items[0].ProfessionalID != g.professional.ID || history.Items[0].ServiceID != g.service.ID {
							t.Fatal("completed history crossed business or client boundaries")
						}
					}
					if strings.HasSuffix(route.pattern, "/relationship") {
						var relationship crm.ClientRelationship
						if err := json.Unmarshal(body, &relationship); err != nil {
							t.Fatal(err)
						}
						if relationship.ClientID != g.client.ID || !relationship.HasCompletedAttendance {
							t.Fatal("relationship lost its scoped completed visit")
						}
					}
					if strings.HasSuffix(route.pattern, "/indicators") {
						var result crm.Indicators
						if err := json.Unmarshal(body, &result); err != nil {
							t.Fatal(err)
						}
						var counts crm.AppointmentCounts
						if err := db.Pool.QueryRow(ctx, `SELECT
							count(*) FILTER(WHERE status='scheduled'),count(*) FILTER(WHERE status='confirmed'),
							count(*) FILTER(WHERE status='completed'),count(*) FILTER(WHERE status='canceled'),
							count(*) FILTER(WHERE status='no_show')
							FROM appointments WHERE business_id=$1
							AND start_at >= ($2::date AT TIME ZONE $4) AND start_at < ($3::date AT TIME ZONE $4)`,
							g.scope.business.ID, g.date, g.nextDate, g.scope.business.Timezone).
							Scan(&counts.Scheduled, &counts.Confirmed, &counts.Completed, &counts.Canceled, &counts.NoShow); err != nil {
							t.Fatal(err)
						}
						if result.Counts != counts {
							t.Fatal("indicator totals included another business")
						}
					}
				})
			}
		})
	}
	t.Run("every denied role leaves all tables unchanged", func(t *testing.T) {
		before := fixture.fingerprints(t)
		for _, denied := range []struct {
			name  string
			actor isolationActor
			scope int
			want  int
		}{
			{"owner-a-to-b", owners[0], 1, 404}, {"owner-b-to-a", owners[1], 0, 404}, {"organizer-to-b", organizer, 1, 404},
			{"admin-to-a", administrator, 0, 404}, {"admin-to-b", administrator, 1, 404},
			{"anonymous-to-a", isolationActor{}, 0, 401}, {"anonymous-to-b", isolationActor{}, 1, 401},
		} {
			t.Run(denied.name, func(t *testing.T) {
				g := graphs[denied.scope]
				for _, route := range routes {
					t.Run(route.pattern, func(t *testing.T) {
						method, path, _ := strings.Cut(route.pattern, " ")
						var input any
						if route.input != nil {
							input = route.input(g)
						}
						fixture.request(t, denied.actor, method, g.replace(path+route.query, route.resource), input, denied.want, nil)
					})
				}
			})
		}
		fixture.checkUnchanged(t, before)
	})
	t.Run("removed organizer keeps its session but loses every business route", func(t *testing.T) {
		if err := businesses.RemoveAssignment(ctx, admin.ID, "", assignment.ID, assignment.Version); err != nil {
			t.Fatal(err)
		}
		before := fixture.fingerprints(t)
		var current identity.Session
		var workspaces httpapi.PageResult[business.Workspace]
		fixture.request(t, organizer, "GET", "/api/v1/me", nil, 200, &current)
		fixture.request(t, organizer, "GET", "/api/v1/businesses", nil, 200, &workspaces)
		if current.ID != organizer.session.ID || len(workspaces.Items) != 0 {
			t.Fatal("assignment revocation changed the session or retained operational access")
		}
		for _, route := range routes {
			method, path, _ := strings.Cut(route.pattern, " ")
			var input any
			if route.input != nil {
				input = route.input(graphs[0])
			}
			fixture.request(t, organizer, method, graphs[0].replace(path+route.query, route.resource), input, 404, nil)
		}
		fixture.checkUnchanged(t, before)
	})
	t.Run("foreign resource identities fail even with access to both businesses", func(t *testing.T) {
		if _, err := businesses.Assign(ctx, admin.ID, "", scopes[1].business.ID, owners[0].session.Account.ID, business.Organizer); err != nil {
			t.Fatal(err)
		}
		var workspaces httpapi.PageResult[business.Workspace]
		fixture.request(t, owners[0], "GET", "/api/v1/businesses", nil, 200, &workspaces)
		if len(workspaces.Items) != 2 {
			t.Fatal("crossed-ID control requires actual access to both businesses")
		}
		fixture.request(t, owners[0], "GET", "/api/v1/businesses/"+scopes[1].business.ID+"/clients/"+graphs[1].client.ID, nil, 200, nil)
		before := fixture.fingerprints(t)
		for _, route := range routes {
			if route.resource == "" {
				continue
			}
			method, path, _ := strings.Cut(route.pattern, " ")
			g := graphs[1]
			var input any
			if route.input != nil {
				input = route.input(g)
			}
			g.scope.business = scopes[0].business
			fixture.request(t, owners[0], method, g.replace(path+route.query, route.resource), input, 404, nil)
		}
		root := "/api/v1/businesses/" + scopes[0].business.ID
		local, foreign := graphs[0], graphs[1]
		for _, query := range []string{
			"/appointments?date=" + local.date + "&professional_id=" + foreign.professional.ID,
			"/blocks?professional_id=" + foreign.professional.ID,
			"/client-segments?service_id=" + foreign.service.ID,
			"/availability?date=" + local.date + "&professional_id=" + foreign.professional.ID + "&service_id=" + local.service.ID,
			"/availability?date=" + local.date + "&professional_id=" + local.professional.ID + "&service_id=" + foreign.service.ID,
			"/availability?date=" + local.date + "&professional_id=" + local.professional.ID + "&service_id=" + local.service.ID + "&exclude_appointment_id=" + foreign.appointment.ID,
			"/messages?client_id=" + foreign.client.ID,
			"/messages?campaign_id=" + foreign.campaign.ID,
			"/messages?appointment_id=" + foreign.appointment.ID,
		} {
			fixture.request(t, owners[0], "GET", root+query, nil, 404, nil)
		}
		fixture.request(t, owners[0], "POST", root+"/blocks",
			map[string]string{"professional_id": foreign.professional.ID, "start": local.at("16"), "end": local.at("17")}, 404, nil)
		for _, path := range []string{"/campaigns/preview", "/campaigns"} {
			for _, audience := range []messaging.Audience{
				{Mode: "clients", ClientIDs: []string{foreign.client.ID}},
				{Mode: "clients", ClientIDs: []string{local.client.ID}, ServiceID: foreign.service.ID},
			} {
				command := messaging.CampaignInput{TemplateID: local.scope.campaign, Audience: audience,
					SendAt: time.Now().UTC().Add(48 * time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano)}
				var input any = command
				if path == "/campaigns/preview" {
					input = messaging.CampaignPreviewInput{TemplateID: command.TemplateID, Audience: audience}
				}
				fixture.request(t, owners[0], "POST", root+path, input, 404, nil)
			}
			var input any = messaging.CampaignInput{TemplateID: foreign.scope.campaign, Audience: local.audience(),
				SendAt: time.Now().UTC().Add(48 * time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano)}
			if path == "/campaigns/preview" {
				input = messaging.CampaignPreviewInput{TemplateID: foreign.scope.campaign, Audience: local.audience()}
			}
			fixture.request(t, owners[0], "POST", root+path, input, 404, nil)
		}
		for _, method := range []string{"POST", "PUT"} {
			for _, field := range []string{"client", "professional", "service"} {
				input := graphs[0].appointmentInput()
				switch field {
				case "client":
					input.ClientID = graphs[1].client.ID
				case "professional":
					input.ProfessionalID = graphs[1].professional.ID
				case "service":
					input.ServiceID = graphs[1].service.ID
				}
				path := "/api/v1/businesses/" + scopes[0].business.ID + "/appointments"
				var command any = input
				if method == "PUT" {
					path += "/" + graphs[0].appointment.ID
					command = scheduling.AppointmentUpdate{AppointmentInput: input, ExpectedVersion: graphs[0].appointment.Version}
				}
				fixture.request(t, owners[0], method, path, command, 404, nil)
			}
		}
		fixture.checkUnchanged(t, before)
	})
	var attempts int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM message_attempts").Scan(&attempts); err != nil || attempts != 0 {
		t.Fatal("isolation acceptance must not create provider attempts")
	}
	t.Logf("%d routes covered with authorized controls, role/scope denials, same-session revocation and crossed IDs; zero provider attempts", len(routes))
}
