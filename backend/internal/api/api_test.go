package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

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

func TestIdentityHTTPProvisioningAndRevocation(t *testing.T) {
	ctx := context.Background()
	day := time.Now().UTC().AddDate(0, 0, 14)
	for day.Weekday() != time.Monday {
		day = day.AddDate(0, 0, 1)
	}
	date, nextDate := day.Format("2006-01-02"), day.AddDate(0, 0, 1).Format("2006-01-02")
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	initialPassword := rand.Text()
	if _, err := (&identity.Service{DB: db}).Bootstrap(ctx, "Administradora", "administrator", initialPassword); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{Origin: origin, AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = New(db, sessions)
	server.Start()
	defer server.Close()
	newClient := func() *http.Client {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Client{Jar: jar}
	}
	request := func(client *http.Client, method, path, csrf string, input any, want int, output any, headers ...map[string]string) {
		t.Helper()
		var body []byte
		if input != nil {
			var err error
			body, err = json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		for _, values := range headers {
			for key, value := range values {
				req.Header.Set(key, value)
			}
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s %s status=%d want=%d", method, path, response.StatusCode, want)
		}
		if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Request-ID") == "" {
			t.Fatal("response cache policy or request identity absent")
		}
		if want >= 400 {
			var problem httpapi.Problem
			if err := json.NewDecoder(response.Body).Decode(&problem); err != nil {
				t.Fatal(err)
			}
			if problem.Status != want || problem.RequestID != response.Header.Get("X-Request-ID") || problem.Code == "" {
				t.Fatal("invalid problem response")
			}
			if want == 401 && path == "/api/v1/sessions" && (problem.Code != "invalid_credentials" || problem.Detail != "") {
				t.Fatal("credential error disclosed account state")
			}
		} else if output != nil {
			if err := json.NewDecoder(response.Body).Decode(output); err != nil {
				t.Fatal(err)
			}
		} else if _, err := io.Copy(io.Discard, response.Body); err != nil {
			t.Fatal(err)
		}
	}
	admin := newClient()
	request(admin, "GET", "/api/v1/me", "", nil, 401, nil)
	request(admin, "POST", "/api/v1/register", "", map[string]string{}, 404, nil)
	login := func(client *http.Client, name, password string) identity.Session {
		t.Helper()
		request(client, "POST", "/api/v1/sessions", "", map[string]string{"login": name, "password": password}, 204, nil)
		var session identity.Session
		request(client, "GET", "/api/v1/me", "", nil, 200, &session)
		if session.CSRFToken == "" || !httpapi.ValidID(session.ID) {
			t.Fatal("session identity or CSRF token absent")
		}
		return session
	}
	session := login(admin, "ADMINISTRATOR", initialPassword)
	if !session.Account.PasswordChangeRequired {
		t.Fatal("pending initial session not represented")
	}
	request(admin, "GET", "/api/v1/admin/accounts", "", nil, 403, nil)
	adminPassword := rand.Text()
	passwordBody := map[string]string{"current_password": initialPassword, "new_password": adminPassword}
	request(admin, "POST", "/api/v1/me/password", "", passwordBody, 403, nil)
	request(admin, "POST", "/api/v1/me/password", session.CSRFToken, passwordBody, 204, nil)
	request(admin, "GET", "/api/v1/me", "", nil, 401, nil)
	session = login(admin, "administrator", adminPassword)

	var businessRecord business.Business
	request(admin, "POST", "/api/v1/admin/businesses", session.CSRFToken,
		map[string]string{"name": "Salao de teste", "timezone": "America/Sao_Paulo"}, 201, &businessRecord)
	var credential identity.InitialCredential
	request(admin, "POST", "/api/v1/admin/accounts", session.CSRFToken,
		identity.AccountInput{Name: "Responsavel", Login: "owner"}, 201, &credential)
	if credential.InitialPassword == "" || credential.Account.ID == "" {
		t.Fatal("account creation did not return one-time initial credential")
	}
	request(admin, "POST", "/api/v1/admin/accounts", session.CSRFToken,
		identity.AccountInput{Name: "Duplicate", Login: " OWNER "}, 409, nil)
	request(admin, "POST", "/api/v1/admin/businesses", session.CSRFToken,
		map[string]string{"name": "Invalid timezone", "timezone": "Local"}, 422, nil)
	var membership business.Membership
	request(admin, "POST", "/api/v1/admin/memberships", session.CSRFToken,
		map[string]string{"business_id": businessRecord.ID, "account_id": credential.Account.ID, "role": "owner"}, 201, &membership)
	var workspaces httpapi.PageResult[business.Workspace]
	request(admin, "GET", "/api/v1/businesses", "", nil, 200, &workspaces)
	if len(workspaces.Items) != 0 {
		t.Fatal("administrator obtained implicit operational access")
	}
	var accounts httpapi.PageResult[identity.Account]
	request(admin, "GET", "/api/v1/admin/accounts", "", nil, 200, &accounts)
	if len(accounts.Items) != 2 {
		t.Fatal("administrative account list incomplete")
	}
	var administrativeBusinesses httpapi.PageResult[business.Business]
	request(admin, "GET", "/api/v1/admin/businesses", "", nil, 200, &administrativeBusinesses)
	var memberships httpapi.PageResult[business.Membership]
	request(admin, "GET", "/api/v1/admin/memberships", "", nil, 200, &memberships)
	if len(administrativeBusinesses.Items) != 1 || len(memberships.Items) != 1 {
		t.Fatal("administrative business or assignment list incomplete")
	}
	owner := newClient()
	ownerSession := login(owner, "owner", credential.InitialPassword)
	request(owner, "GET", "/api/v1/businesses", "", nil, 403, nil)
	ownerPassword := rand.Text()
	request(owner, "POST", "/api/v1/me/password", ownerSession.CSRFToken,
		map[string]string{"current_password": credential.InitialPassword, "new_password": ownerPassword}, 204, nil)
	ownerSession = login(owner, "owner", ownerPassword)
	request(owner, "GET", "/api/v1/businesses", "", nil, 200, &workspaces)
	if len(workspaces.Items) != 1 || workspaces.Items[0].ID != businessRecord.ID {
		t.Fatal("assigned workspace missing")
	}
	if roles := workspaces.Items[0].Roles; len(roles) != 1 || roles[0] != business.Owner {
		t.Fatal("HTTP workspace did not expose current owner role")
	}
	var professional catalog.Professional
	professionalPath := "/api/v1/businesses/" + businessRecord.ID + "/professionals"
	request(owner, "POST", professionalPath, ownerSession.CSRFToken,
		catalog.ProfessionalInput{Name: "Responsavel", AccountID: ownerSession.Account.ID}, 201, &professional)
	request(owner, "PATCH", professionalPath+"/"+professional.ID, ownerSession.CSRFToken,
		map[string]any{"name": "Nome atualizado", "active": false, "expected_version": professional.Version}, 200, &professional)
	var professionals httpapi.PageResult[catalog.Professional]
	request(owner, "GET", professionalPath, "", nil, 200, &professionals)
	if len(professionals.Items) != 0 {
		t.Fatal("inactive professional remained in active HTTP list")
	}
	request(owner, "GET", professionalPath+"?include_inactive=true", "", nil, 200, &professionals)
	if len(professionals.Items) != 1 || professionals.Items[0].Name != "Nome atualizado" {
		t.Fatal("HTTP professional update was not persisted")
	}
	request(admin, "GET", professionalPath, "", nil, 404, nil)
	weeklyPath := professionalPath + "/" + professional.ID + "/working-intervals"
	var weekly scheduling.WeeklyAvailability
	request(owner, "GET", weeklyPath, "", nil, 200, &weekly)
	request(owner, "PUT", weeklyPath, ownerSession.CSRFToken,
		scheduling.WeeklyInput{ExpectedVersion: weekly.Version, Intervals: []scheduling.WorkingInterval{{Weekday: 1, StartMinute: 540, EndMinute: 1080}}}, 200, &weekly)
	if weekly.Timezone != "America/Sao_Paulo" || len(weekly.Intervals) != 1 || weekly.Version != professional.Version+1 {
		t.Fatal("HTTP weekly working configuration was not persisted/versioned")
	}
	blocksPath := "/api/v1/businesses/" + businessRecord.ID + "/blocks"
	var block scheduling.Block
	request(owner, "POST", blocksPath, ownerSession.CSRFToken, map[string]any{
		"professional_id": professional.ID, "start": date + "T10:00:00-03:00", "end": date + "T11:00:00-03:00",
	}, 201, &block)
	request(owner, "GET", blocksPath+"?professional_id="+professional.ID, "", nil, 200, nil)
	request(owner, "PUT", blocksPath+"/"+block.ID, ownerSession.CSRFToken, map[string]any{
		"start": date + "T10:00:00-03:00", "end": date + "T12:00:00-03:00", "expected_version": block.Version,
	}, 200, &block)
	request(owner, "DELETE", blocksPath+"/"+block.ID, ownerSession.CSRFToken, map[string]any{"expected_version": block.Version}, 204, nil)
	request(owner, "GET", blocksPath+"/"+block.ID, "", nil, 404, nil)
	request(owner, "POST", blocksPath, ownerSession.CSRFToken, map[string]any{
		"professional_id": professional.ID, "start": date + "T10:00:00+24:00", "end": date + "T11:00:00-03:00",
	}, 422, nil)
	servicePath := "/api/v1/businesses/" + businessRecord.ID + "/services"
	request(owner, "POST", servicePath, ownerSession.CSRFToken,
		map[string]any{"name": "Invalid duration", "duration_minutes": 1.5}, 400, nil)
	request(owner, "POST", servicePath, ownerSession.CSRFToken,
		map[string]any{"name": "Missing duration"}, 422, nil)
	var offering catalog.ServiceRecord
	request(owner, "POST", servicePath, ownerSession.CSRFToken,
		catalog.ServiceInput{Name: "Manicure", DurationMinutes: 45}, 201, &offering)
	request(owner, "PATCH", servicePath+"/"+offering.ID, ownerSession.CSRFToken,
		map[string]any{"duration_minutes": 60, "active": false, "expected_version": offering.Version}, 200, &offering)
	var offerings httpapi.PageResult[catalog.ServiceRecord]
	request(owner, "GET", servicePath, "", nil, 200, &offerings)
	if len(offerings.Items) != 0 {
		t.Fatal("inactive service remained in active HTTP list")
	}
	request(owner, "GET", servicePath+"?include_inactive=true", "", nil, 200, &offerings)
	if len(offerings.Items) != 1 || offerings.Items[0].DurationMinutes != 60 {
		t.Fatal("HTTP service update was not persisted")
	}
	request(admin, "GET", servicePath, "", nil, 404, nil)
	availabilityPath := "/api/v1/businesses/" + businessRecord.ID + "/availability?date=" + date + "&professional_id=" + professional.ID + "&service_id=" + offering.ID
	request(owner, "GET", availabilityPath, "", nil, 422, nil)
	request(owner, "PATCH", professionalPath+"/"+professional.ID, ownerSession.CSRFToken,
		map[string]any{"active": true, "expected_version": weekly.Version}, 200, &professional)
	request(owner, "PATCH", servicePath+"/"+offering.ID, ownerSession.CSRFToken,
		map[string]any{"active": true, "expected_version": offering.Version}, 200, &offering)
	var available scheduling.Availability
	request(owner, "GET", availabilityPath, "", nil, 200, &available)
	if len(available.Intervals) != 1 || available.DurationMinutes != 60 || available.Timezone != "America/Sao_Paulo" ||
		available.Intervals[0].Start.Hour() != 12 || available.Intervals[0].LatestStart.Hour() != 20 {
		t.Fatal("HTTP availability did not preserve service duration and local working hours")
	}
	request(admin, "GET", availabilityPath, "", nil, 404, nil)
	clientPath := "/api/v1/businesses/" + businessRecord.ID + "/clients"
	request(owner, "POST", clientPath, ownerSession.CSRFToken, crm.ClientInput{Name: "Invalid phone", Phone: "11987654321"}, 422, nil)
	var clientRecord crm.Client
	request(owner, "POST", clientPath, ownerSession.CSRFToken, crm.ClientInput{Name: "Ana"}, 201, &clientRecord)
	if clientRecord.Phone != "" {
		t.Fatal("phone-less client received a fabricated destination")
	}
	request(owner, "PATCH", clientPath+"/"+clientRecord.ID, ownerSession.CSRFToken,
		map[string]any{"phone": "+55 (11) 98765-4321", "expected_version": clientRecord.Version}, 200, &clientRecord)
	if clientRecord.Phone != "+5511987654321" || clientRecord.DestinationVersion != 2 {
		t.Fatal("HTTP client destination was not normalized/versioned")
	}
	request(owner, "GET", clientPath+"/"+clientRecord.ID, "", nil, 200, &clientRecord)
	var clients httpapi.PageResult[crm.Client]
	request(owner, "GET", clientPath+"?q=11%2098765", "", nil, 200, &clients)
	if len(clients.Items) != 1 || clients.Items[0].ID != clientRecord.ID {
		t.Fatal("HTTP phone search failed")
	}
	request(admin, "GET", clientPath, "", nil, 404, nil)
	appointmentPath := "/api/v1/businesses/" + businessRecord.ID + "/appointments"
	appointmentInput := scheduling.AppointmentInput{ClientID: clientRecord.ID, ProfessionalID: professional.ID, ServiceID: offering.ID, Start: date + "T10:00:00-03:00"}
	request(owner, "POST", appointmentPath, ownerSession.CSRFToken, appointmentInput, 422, nil)
	var appointment scheduling.Appointment
	headers := map[string]string{"Idempotency-Key": rand.Text()}
	request(owner, "POST", appointmentPath, ownerSession.CSRFToken, appointmentInput, 201, &appointment, headers)
	originalID := appointment.ID
	request(owner, "POST", appointmentPath, ownerSession.CSRFToken, appointmentInput, 201, &appointment, headers)
	if appointment.ID != originalID || appointment.Version != 1 || appointment.DurationMinutes != 60 {
		t.Fatal("HTTP idempotent reservation repeated or changed its effect")
	}
	appointmentInput.Start = date + "T10:30:00-03:00"
	request(owner, "POST", appointmentPath, ownerSession.CSRFToken, appointmentInput, 409, nil, headers)
	request(owner, "POST", appointmentPath, ownerSession.CSRFToken, appointmentInput, 409, nil, map[string]string{"Idempotency-Key": rand.Text()})
	appointmentInput.Start = date + "T11:00:00-03:00"
	request(owner, "PUT", appointmentPath+"/"+appointment.ID, ownerSession.CSRFToken,
		scheduling.AppointmentUpdate{AppointmentInput: appointmentInput, ExpectedVersion: appointment.Version}, 200, &appointment, map[string]string{"Idempotency-Key": rand.Text()})
	if appointment.Version != 2 || appointment.ScheduleRevision != 2 {
		t.Fatal("HTTP operational edit did not update its revisions")
	}
	request(owner, "GET", appointmentPath+"/"+appointment.ID, "", nil, 200, &appointment)
	request(admin, "GET", appointmentPath+"/"+appointment.ID, "", nil, 404, nil)
	outcomePath := appointmentPath + "/" + appointment.ID + "/outcomes"
	request(owner, "POST", outcomePath, ownerSession.CSRFToken, scheduling.OutcomeInput{Status: scheduling.Confirmed, ExpectedVersion: appointment.Version},
		200, &appointment, map[string]string{"Idempotency-Key": rand.Text()})
	request(owner, "POST", outcomePath, ownerSession.CSRFToken, scheduling.OutcomeInput{Status: scheduling.Completed, ExpectedVersion: appointment.Version},
		409, nil, map[string]string{"Idempotency-Key": rand.Text()})
	outcome := scheduling.OutcomeInput{Status: scheduling.Canceled, ExpectedVersion: appointment.Version}
	cancelHeaders := map[string]string{"Idempotency-Key": rand.Text()}
	request(owner, "POST", outcomePath, ownerSession.CSRFToken, outcome, 200, &appointment, cancelHeaders)
	request(owner, "POST", outcomePath, ownerSession.CSRFToken, outcome, 200, &appointment, cancelHeaders)
	if appointment.Status != scheduling.Canceled || appointment.Version != 4 || appointment.ScheduleRevision != 2 {
		t.Fatal("HTTP outcome/replay changed operational revision or repeated transition")
	}
	var agenda scheduling.Agenda
	request(owner, "GET", appointmentPath+"?date="+date+"&professional_id="+professional.ID, "", nil, 200, &agenda)
	if agenda.Timezone != "America/Sao_Paulo" || len(agenda.Items) != 1 || agenda.Items[0].ID != appointment.ID || agenda.Items[0].Status != scheduling.Canceled {
		t.Fatal("HTTP agenda lost local date, filter, or retained canceled record")
	}
	var consumptionHistory scheduling.ConsumptionHistory
	request(owner, "GET", clientPath+"/"+clientRecord.ID+"/history", "", nil, 200, &consumptionHistory)
	if consumptionHistory.Items == nil || len(consumptionHistory.Items) != 0 {
		t.Fatal("canceled appointment appeared in HTTP consumption history")
	}
	var events httpapi.PageResult[scheduling.AppointmentEvent]
	request(owner, "GET", appointmentPath+"/"+appointment.ID+"/history", "", nil, 200, &events)
	if len(events.Items) != 4 || events.Items[0].Action != "appointment.canceled" || events.Items[0].Origin != "account" {
		t.Fatal("HTTP appointment history lost recorded changes or origin")
	}
	var relationship crm.ClientRelationship
	request(owner, "GET", clientPath+"/"+clientRecord.ID+"/relationship", "", nil, 200, &relationship)
	if relationship.HasCompletedAttendance || relationship.LastVisit != nil || relationship.LastAppointmentID != nil {
		t.Fatal("HTTP relationship invented a completed visit")
	}
	segmentsPath := "/api/v1/businesses/" + businessRecord.ID + "/client-segments"
	var segment crm.ClientSegment
	request(owner, "GET", segmentsPath+"?history=none", "", nil, 200, &segment)
	if len(segment.Items) != 1 || segment.Items[0].ID != clientRecord.ID || segment.Timezone != "America/Sao_Paulo" || segment.AsOf.IsZero() {
		t.Fatal("HTTP no-history segment lost scope or evaluation time")
	}
	request(owner, "GET", segmentsPath+"?inactive_days=7", "", nil, 200, &segment)
	if segment.Items == nil || len(segment.Items) != 0 {
		t.Fatal("HTTP inactivity included no-history client")
	}
	request(owner, "GET", segmentsPath+"?inactive_days=0", "", nil, 422, nil)
	request(owner, "GET", segmentsPath+"?inactive_days=7&inactive_days=8", "", nil, 422, nil)
	request(admin, "GET", segmentsPath, "", nil, 404, nil)
	indicatorsPath := "/api/v1/businesses/" + businessRecord.ID + "/indicators"
	// CRM, campanhas, reativação, WhatsApp e lembretes: só a organizadora de agendas.
	for _, path := range []string{"/indicators?from=" + date + "&to=" + nextDate, "/campaigns", "/reactivation-rule", "/whatsapp-channel", "/message-templates", "/reminder-settings"} {
		request(owner, "GET", "/api/v1/businesses/"+businessRecord.ID+path, "", nil, 403, nil)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO business_memberships(id,business_id,account_id,role) VALUES($1,$2,$3,'organizer')`,
		httpapi.NewID(), businessRecord.ID, ownerSession.Account.ID); err != nil {
		t.Fatal(err)
	}
	var indicators crm.Indicators
	request(owner, "GET", indicatorsPath+"?from="+date+"&to="+nextDate, "", nil, 200, &indicators)
	if indicators.Counts.Canceled != 1 || indicators.Counts.Completed != 0 || indicators.Services == nil || len(indicators.Services) != 0 || indicators.Timezone != "America/Sao_Paulo" {
		t.Fatal("HTTP indicators lost current states, completed-only consumption, or business period")
	}
	request(owner, "GET", indicatorsPath+"?from="+nextDate+"&to="+date, "", nil, 422, nil)
	request(owner, "GET", indicatorsPath+"?from="+date+"&to="+date, "", nil, 422, nil)
	request(admin, "GET", indicatorsPath+"?from="+date+"&to="+nextDate, "", nil, 404, nil)
	channelPath := "/api/v1/businesses/" + businessRecord.ID + "/whatsapp-channel"
	templatePath := "/api/v1/businesses/" + businessRecord.ID + "/message-templates"
	request(owner, "GET", channelPath, "", nil, 409, nil)
	request(admin, "GET", channelPath, "", nil, 404, nil)
	request(owner, "GET", templatePath+"?purpose=campaign", "", nil, 409, nil)
	request(owner, "GET", templatePath+"?purpose=clinical", "", nil, 422, nil)
	request(owner, "GET", templatePath+"?purpose=campaign&purpose=reminder", "", nil, 422, nil)
	channelID := httpapi.NewID()
	if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO whatsapp_channels
		(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,display_phone_number,verified_name,
		enabled,provider_status,verification_status,synced_at)
		VALUES($1,$2,'111','222','WHATSAPP_TOKEN','WHATSAPP_APP_SECRET','WHATSAPP_VERIFY_TOKEN','+5511999999999','Fixture',true,'CONNECTED','VERIFIED',clock_timestamp())`,
		channelID, businessRecord.ID); err != nil {
		t.Fatal(err)
	}
	campaignTemplateID := httpapi.NewID()
	if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO message_templates
		(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
		variables,reviewed_content_hash,blocked_reason,enabled)
		VALUES($1,$2,$3,'333','retorno','pt_BR','MARKETING','campaign','APPROVED','POSITIONAL',ARRAY['business_name'],repeat('a',64),'',true)`,
		campaignTemplateID, businessRecord.ID, channelID); err != nil {
		t.Fatal(err)
	}
	var channel messaging.Channel
	request(owner, "GET", channelPath, "", nil, 200, &channel)
	if !channel.Active || channel.PhoneNumberID != "222" || channel.TemplateIssues == nil {
		t.Fatal("HTTP channel identity/activation missing")
	}
	var messageTemplates struct {
		Items []messaging.Template `json:"items"`
	}
	request(owner, "GET", templatePath+"?purpose=campaign", "", nil, 200, &messageTemplates)
	if len(messageTemplates.Items) != 1 || !messageTemplates.Items[0].Eligible || messageTemplates.Items[0].Purpose != messaging.Campaign {
		t.Fatal("HTTP approved templates lost purpose or eligibility")
	}
	request(owner, "GET", templatePath+"?purpose=reminder", "", nil, 200, &messageTemplates)
	if messageTemplates.Items == nil || len(messageTemplates.Items) != 0 {
		t.Fatal("HTTP template purpose filter returned another purpose")
	}
	request(admin, "GET", templatePath+"?purpose=campaign", "", nil, 404, nil)
	consentPath := clientPath + "/" + clientRecord.ID + "/consents"
	var permissions messaging.ClientPermissions
	request(owner, "GET", consentPath, "", nil, 200, &permissions)
	if len(permissions.Permissions) != 2 || permissions.Permissions[0].State != "not_granted" {
		t.Fatal("HTTP missing consent was not explicit")
	}
	consentInput := messaging.ConsentInput{Purpose: messaging.Campaign, State: "granted", Source: "Autorizacao presencial",
		OccurredAt:  time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano),
		Destination: clientRecord.Phone, ExpectedDestinationVersion: clientRecord.DestinationVersion, ExpectedVersion: new(int64(0))}
	var consentEvent messaging.ConsentEvent
	request(owner, "POST", consentPath, ownerSession.CSRFToken, consentInput, 201, &consentEvent)
	request(owner, "POST", consentPath, ownerSession.CSRFToken, consentInput, 409, nil)
	request(owner, "GET", consentPath, "", nil, 200, &permissions)
	if permissions.Permissions[0].State != "granted" || permissions.Permissions[1].State != "not_granted" {
		t.Fatal("HTTP consent crossed purposes")
	}
	campaignPath := "/api/v1/businesses/" + businessRecord.ID + "/campaigns"
	campaignAudience := messaging.Audience{Mode: "clients", ClientIDs: []string{clientRecord.ID}}
	previewCommand := messaging.CampaignPreviewInput{TemplateID: campaignTemplateID, Audience: campaignAudience}
	var preview messaging.CampaignPreview
	request(owner, "POST", campaignPath+"/preview", "", previewCommand, 403, nil)
	request(owner, "POST", campaignPath+"/preview", ownerSession.CSRFToken, previewCommand, 200, &preview)
	if preview.Matched != 1 || preview.Eligible != 1 || len(preview.Exclusions) != 0 {
		t.Fatal("HTTP campaign preview lost current permission")
	}
	campaignInput := messaging.CampaignInput{TemplateID: campaignTemplateID, Audience: campaignAudience, SendAt: time.Now().UTC().Add(24 * time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano)}
	campaignHeaders := map[string]string{"Idempotency-Key": rand.Text()}
	var campaign messaging.CampaignRecord
	request(owner, "POST", campaignPath, ownerSession.CSRFToken, campaignInput, 201, &campaign, campaignHeaders)
	request(owner, "POST", campaignPath, ownerSession.CSRFToken, campaignInput, 201, nil, campaignHeaders)
	request(owner, "POST", campaignPath, ownerSession.CSRFToken, campaignInput, 422, nil)
	request(owner, "GET", campaignPath+"/"+campaign.ID, "", nil, 200, nil)
	var campaignList httpapi.PageResult[messaging.CampaignRecord]
	request(owner, "GET", campaignPath+"?limit=1", "", nil, 200, &campaignList)
	if len(campaignList.Items) != 1 || campaignList.Items[0].ID != campaign.ID {
		t.Fatal("HTTP campaign list lost scheduled materialization")
	}
	request(admin, "GET", campaignPath, "", nil, 404, nil)
	request(owner, "POST", campaignPath+"/"+campaign.ID+"/cancel", ownerSession.CSRFToken, map[string]int64{"expected_version": campaign.Version + 1}, 409, nil, map[string]string{"Idempotency-Key": rand.Text()})
	request(owner, "POST", campaignPath+"/"+campaign.ID+"/cancel", ownerSession.CSRFToken, map[string]int64{"expected_version": campaign.Version}, 200, &campaign, map[string]string{"Idempotency-Key": rand.Text()})
	if campaign.Status != "canceled" || campaign.Version != 2 {
		t.Fatal("HTTP campaign cancellation lost its version")
	}
	reactivationPath := "/api/v1/businesses/" + businessRecord.ID + "/reactivation-rule"
	request(owner, "GET", reactivationPath, "", nil, 409, nil)
	reactivationInput := messaging.ReactivationInput{Enabled: true, InactiveDays: 7, TemplateID: campaignTemplateID, ExpectedVersion: new(int64(0))}
	var reactivationRule messaging.ReactivationRule
	request(owner, "PUT", reactivationPath, "", reactivationInput, 403, nil)
	request(owner, "PUT", reactivationPath, ownerSession.CSRFToken, reactivationInput, 200, &reactivationRule)
	request(owner, "PUT", reactivationPath, ownerSession.CSRFToken, reactivationInput, 409, nil)
	request(owner, "GET", reactivationPath, "", nil, 200, nil)
	request(admin, "GET", reactivationPath, "", nil, 404, nil)
	reactivationInput.Enabled = false
	reactivationInput.ExpectedVersion = &reactivationRule.Version
	request(owner, "PUT", reactivationPath, ownerSession.CSRFToken, reactivationInput, 200, &reactivationRule)
	if reactivationRule.Enabled || reactivationRule.Version != 2 {
		t.Fatal("HTTP reactivation disable did not persist")
	}
	reminderTemplateID := httpapi.NewID()
	if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO message_templates
		(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
		variables,reviewed_content_hash,blocked_reason,enabled)
		VALUES($1,$2,$3,'444','lembrete','pt_BR','UTILITY','reminder','APPROVED','POSITIONAL',
			ARRAY['business_name','appointment_date','appointment_time'],repeat('b',64),'',true)`, reminderTemplateID, businessRecord.ID, channelID); err != nil {
		t.Fatal(err)
	}
	reminderPath := "/api/v1/businesses/" + businessRecord.ID + "/reminder-settings"
	request(owner, "GET", reminderPath, "", nil, 409, nil)
	reminderInput := messaging.ReminderInput{Enabled: true, LeadMinutes: 60, TemplateID: reminderTemplateID, ExpectedVersion: new(int64(0))}
	var reminderSettings messaging.ReminderSettings
	request(owner, "PUT", reminderPath, "", reminderInput, 403, nil)
	request(owner, "PUT", reminderPath, ownerSession.CSRFToken, reminderInput, 200, &reminderSettings)
	request(owner, "PUT", reminderPath, ownerSession.CSRFToken, reminderInput, 409, nil)
	request(owner, "GET", reminderPath, "", nil, 200, nil)
	request(admin, "GET", reminderPath, "", nil, 404, nil)
	func() {
		if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=false WHERE business_id=$1 AND account_id=$2 AND role='owner'", businessRecord.ID, ownerSession.Account.ID); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=true WHERE business_id=$1 AND account_id=$2 AND role='owner'", businessRecord.ID, ownerSession.Account.ID); err != nil {
				t.Fatal(err)
			}
		}()
		reminderInput.ExpectedVersion = &reminderSettings.Version
		request(owner, "GET", "/api/v1/businesses", "", nil, 200, &workspaces)
		if len(workspaces.Items) != 1 || len(workspaces.Items[0].Roles) != 1 || workspaces.Items[0].Roles[0] != business.Organizer {
			t.Fatal("HTTP workspace retained a revoked owner role")
		}
		request(owner, "GET", reminderPath, "", nil, 200, nil)
	}()
	reminderInput.Enabled = false
	reminderInput.ExpectedVersion = &reminderSettings.Version
	request(owner, "PUT", reminderPath, ownerSession.CSRFToken, reminderInput, 200, &reminderSettings)
	if reminderSettings.Enabled || reminderSettings.Version != 2 {
		t.Fatal("HTTP reminder disable did not persist")
	}
	consentInput.ExpectedVersion = new(consentEvent.Version)
	consentInput.State = "revoked"
	request(owner, "POST", consentPath, ownerSession.CSRFToken, consentInput, 201, &consentEvent)
	var consentHistory httpapi.PageResult[messaging.ConsentEvent]
	request(owner, "GET", clientPath+"/"+clientRecord.ID+"/consent-history?limit=1", "", nil, 200, &consentHistory)
	if len(consentHistory.Items) != 1 || consentHistory.Items[0].State != "revoked" || consentHistory.NextCursor == "" {
		t.Fatal("HTTP consent history lost withdrawal or pagination")
	}
	messagePath := "/api/v1/businesses/" + businessRecord.ID + "/messages"
	campaignMessageID, reminderMessageID, uncertainAttemptID := httpapi.NewID(), httpapi.NewID(), httpapi.NewID()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO message_intents(id,business_id,client_id,kind,logical_key,campaign_id,
		authorizer_id,configuration_version,template_id,status,reason)
		VALUES($1,$2,$3::uuid,'scheduled_campaign','campaign:'||$4::uuid::text||':'||$3::uuid::text,$4::uuid,$5,1,$6,'skipped','campaign_canceled')`,
		campaignMessageID, businessRecord.ID, clientRecord.ID, campaign.ID, ownerSession.Account.ID, campaignTemplateID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO message_intents(id,business_id,client_id,kind,logical_key,appointment_id,schedule_revision,
		authorizer_id,configuration_version,template_id,status,reason)
		VALUES($1,$2,$3,'reminder','reminder:'||$4::uuid::text||':'||$5::bigint::text,$4::uuid,$5::bigint,$6,1,$7,'unknown','awaiting_reconciliation')`,
		reminderMessageID, businessRecord.ID, clientRecord.ID, appointment.ID, appointment.ScheduleRevision, ownerSession.Account.ID, reminderTemplateID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO message_attempts(id,business_id,client_id,intent_id,attempt_number,purpose,
		appointment_id,schedule_revision,channel_id,channel_version,phone_number_id,template_id,template_version,
		provider_template_id,template_name,template_language,template_content_hash,parameter_format,variables,
		destination,destination_version,opaque_correlation,state,reason)
		SELECT $1,$2,$3,$4,1,'reminder',$5,$6,t.channel_id,1,'222',t.id,t.version,t.provider_id,t.name,t.language,
		t.reviewed_content_hash,t.parameter_format,t.variables,$7,$8,$9,'unknown','transport_uncertain'
		FROM message_templates t WHERE t.id=$10`, uncertainAttemptID, businessRecord.ID, clientRecord.ID, reminderMessageID,
		appointment.ID, appointment.ScheduleRevision, clientRecord.Phone, clientRecord.DestinationVersion, rand.Text(), reminderTemplateID); err != nil {
		t.Fatal(err)
	}
	var messages httpapi.PageResult[messaging.CommunicationMessage]
	request(owner, "GET", messagePath+"?limit=1", "", nil, 200, &messages)
	if len(messages.Items) != 1 || messages.NextCursor == "" {
		t.Fatal("HTTP communication history lost bounded pagination")
	}
	request(owner, "GET", messagePath+"?client_id="+clientRecord.ID+"&campaign_id="+campaign.ID, "", nil, 200, &messages)
	if len(messages.Items) != 1 || messages.Items[0].ID != campaignMessageID || messages.Items[0].Reason != "campaign_canceled" ||
		messages.Items[0].AttemptCount != 0 || messages.Items[0].LastAttemptAt != nil {
		t.Fatal("HTTP exclusion acquired false send evidence")
	}
	request(owner, "GET", messagePath+"?appointment_id="+appointment.ID, "", nil, 200, &messages)
	if len(messages.Items) != 1 || messages.Items[0].ID != reminderMessageID || messages.Items[0].Status != "unknown" ||
		messages.Items[0].Purpose != messaging.Reminder || messages.Items[0].DestinationSource != "attempt" {
		t.Fatal("HTTP appointment filter lost explicit uncertainty")
	}
	var attempts httpapi.PageResult[messaging.CommunicationAttempt]
	request(owner, "GET", messagePath+"/"+reminderMessageID+"/attempts", "", nil, 200, &attempts)
	if len(attempts.Items) != 1 || attempts.Items[0].ID != uncertainAttemptID || attempts.Items[0].AcceptanceKnown ||
		attempts.Items[0].DeliveryConfirmed || len(attempts.Items[0].Warnings) != 1 || attempts.Items[0].Warnings[0] != "awaiting_reconciliation" {
		t.Fatal("HTTP attempt history conflated uncertainty with acceptance or delivery")
	}
	request(owner, "GET", messagePath+"/"+campaignMessageID+"/attempts", "", nil, 200, &attempts)
	if attempts.Items == nil || len(attempts.Items) != 0 {
		t.Fatal("HTTP no-attempt history did not use an empty array")
	}
	request(owner, "GET", messagePath+"?appointment_id="+httpapi.NewID(), "", nil, 404, nil)
	request(owner, "GET", messagePath+"?client_id=bad", "", nil, 422, nil)
	request(owner, "GET", messagePath+"?client_id="+clientRecord.ID+"&client_id="+clientRecord.ID, "", nil, 422, nil)
	request(owner, "GET", messagePath+"?client_id=", "", nil, 422, nil)
	request(owner, "GET", messagePath+"?unexpected=true", "", nil, 422, nil)
	request(owner, "GET", messagePath+"?cursor="+httpapi.Cursor(httpapi.NewID()), "", nil, 422, nil)
	request(owner, "GET", messagePath+"/"+httpapi.NewID()+"/attempts", "", nil, 404, nil)
	request(owner, "GET", messagePath+"/"+reminderMessageID+"/attempts?limit=101", "", nil, 422, nil)
	request(owner, "GET", messagePath+"/"+reminderMessageID+"/attempts?client_id="+clientRecord.ID, "", nil, 422, nil)
	request(admin, "GET", messagePath, "", nil, 404, nil)
	request(admin, "GET", messagePath+"/"+reminderMessageID+"/attempts", "", nil, 404, nil)
	if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=false WHERE business_id=$1 AND account_id=$2 AND role='owner'", businessRecord.ID, ownerSession.Account.ID); err != nil {
		t.Fatal(err)
	}
	request(owner, "GET", messagePath, "", nil, 200, nil)
	request(owner, "GET", messagePath+"/"+reminderMessageID+"/attempts", "", nil, 200, nil)
	if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=true WHERE business_id=$1 AND account_id=$2 AND role='owner'", businessRecord.ID, ownerSession.Account.ID); err != nil {
		t.Fatal(err)
	}
	request(admin, "GET", consentPath, "", nil, 404, nil)
	consentInput.ExpectedDestinationVersion = clientRecord.DestinationVersion - 1
	request(owner, "POST", consentPath, ownerSession.CSRFToken, consentInput, 409, nil)
	request(owner, "POST", "/api/v1/admin/accounts", ownerSession.CSRFToken,
		identity.AccountInput{Name: "Not allowed", Login: "unauthorized"}, 403, nil)
	request(admin, "DELETE", "/api/v1/admin/memberships/"+membership.ID, session.CSRFToken,
		map[string]int64{"expected_version": membership.Version}, 204, nil)
	// O papel extra de organizadora, dado acima para as rotas de CRM, sai junto.
	if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=false WHERE business_id=$1 AND account_id=$2 AND role='organizer'", businessRecord.ID, ownerSession.Account.ID); err != nil {
		t.Fatal(err)
	}
	request(owner, "GET", messagePath, "", nil, 404, nil)
	request(owner, "GET", messagePath+"/"+reminderMessageID+"/attempts", "", nil, 404, nil)
	request(owner, "GET", "/api/v1/businesses", "", nil, 200, &workspaces)
	if len(workspaces.Items) != 0 {
		t.Fatal("revoked assignment remained visible")
	}
	request(owner, "DELETE", "/api/v1/sessions/current", "", nil, 403, nil)
	request(owner, "POST", "/api/v1/admin/accounts/"+ownerSession.Account.ID+"/reset-password", ownerSession.CSRFToken,
		map[string]int64{"expected_version": ownerSession.Account.Version}, 403, nil)
	request(owner, "DELETE", "/api/v1/sessions/current", ownerSession.CSRFToken, nil, 204, nil)
	request(owner, "GET", "/api/v1/me", "", nil, 401, nil)
	ownerSession = login(owner, "owner", ownerPassword)
	var reset identity.InitialCredential
	request(admin, "POST", "/api/v1/admin/accounts/"+ownerSession.Account.ID+"/reset-password", session.CSRFToken,
		map[string]int64{"expected_version": ownerSession.Account.Version}, 200, &reset)
	request(owner, "GET", "/api/v1/me", "", nil, 401, nil)
	request(owner, "POST", "/api/v1/sessions", "", map[string]string{"login": "owner", "password": ownerPassword}, 401, nil)
	ownerSession = login(owner, "owner", reset.InitialPassword)
	if !ownerSession.Account.PasswordChangeRequired {
		t.Fatal("administrative reset bypassed mandatory password change")
	}
	var deactivated identity.Account
	request(admin, "PATCH", "/api/v1/admin/accounts/"+ownerSession.Account.ID, session.CSRFToken,
		map[string]any{"active": false, "expected_version": ownerSession.Account.Version}, 200, &deactivated)
	if deactivated.ID != ownerSession.Account.ID || deactivated.Active || deactivated.Version != ownerSession.Account.Version+1 {
		t.Fatal("account deactivation returned an invalid state")
	}
	request(owner, "GET", "/api/v1/me", "", nil, 401, nil)

	var inactiveCredential identity.InitialCredential
	request(admin, "POST", "/api/v1/admin/accounts", session.CSRFToken,
		identity.AccountInput{Name: "Inativa", Login: "inactive"}, 201, &inactiveCredential)
	request(admin, "PATCH", "/api/v1/admin/accounts/"+inactiveCredential.Account.ID, session.CSRFToken,
		map[string]any{"active": false, "expected_version": inactiveCredential.Account.Version}, 200, nil)
	visitor := newClient()
	request(visitor, "POST", "/api/v1/sessions", "", map[string]string{"login": "inactive", "password": inactiveCredential.InitialPassword}, 401, nil)
	for range identity.LoginAttemptLimit {
		request(visitor, "POST", "/api/v1/sessions", "", map[string]string{"login": "nonexistent", "password": rand.Text()}, 401, nil)
	}
	request(visitor, "POST", "/api/v1/sessions", "", map[string]string{"login": "nonexistent", "password": rand.Text()}, 429, nil)
	forged, err := http.NewRequest("POST", server.URL+"/api/v1/sessions", bytes.NewBufferString("{}"))
	if err != nil {
		t.Fatal(err)
	}
	forged.Header.Set("Origin", "https://attacker.invalid")
	forged.Header.Set("Content-Type", "application/json")
	response, err := visitor.Do(forged)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden || len(response.Cookies()) != 0 {
		t.Fatal("cross-origin login accepted or emitted a session cookie")
	}
	if _, err := fixture.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	request(admin, "POST", "/api/v1/admin/businesses", session.CSRFToken,
		map[string]string{"name": "Required audit fails", "timezone": "UTC"}, 500, nil)
	var uncommitted int
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM businesses WHERE name='Required audit fails'").Scan(&uncommitted); err != nil {
		t.Fatal(err)
	}
	if uncommitted != 0 {
		t.Fatal("HTTP command returned an error but committed without required audit")
	}
}
