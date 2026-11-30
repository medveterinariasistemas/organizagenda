// Package e2eserver runs browser acceptance against production HTTP handlers.
// It is test-only: no fixture routes or credential endpoints enter the product.
package e2eserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/api"
	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

type browserFixture struct {
	Login                      string `json:"login"`
	Name                       string `json:"name"`
	InitialPassword            string `json:"initialPassword"`
	NextPassword               string `json:"nextPassword"`
	AdminLogin                 string `json:"adminLogin"`
	AdminPassword              string `json:"adminPassword"`
	AdminName                  string `json:"adminName"`
	BusinessID                 string `json:"businessId"`
	BusinessName               string `json:"businessName"`
	OtherBusinessID            string `json:"otherBusinessId"`
	OtherName                  string `json:"otherName"`
	InactiveLogin              string `json:"inactiveLogin,omitempty"`
	InactivePassword           string `json:"inactivePassword,omitempty"`
	CatalogLogin               string `json:"catalogLogin,omitempty"`
	CatalogPassword            string `json:"catalogPassword,omitempty"`
	CatalogName                string `json:"catalogName,omitempty"`
	CatalogBusinessID          string `json:"catalogBusinessId,omitempty"`
	CatalogBusinessName        string `json:"catalogBusinessName,omitempty"`
	CatalogSecondID            string `json:"catalogSecondId,omitempty"`
	CatalogSecondName          string `json:"catalogSecondName,omitempty"`
	AvailabilityProfessionalID string `json:"availabilityProfessionalId,omitempty"`
	AvailabilityOtherID        string `json:"availabilityOtherId,omitempty"`
	AvailabilityServiceID      string `json:"availabilityServiceId,omitempty"`
	AvailabilityReservationID  string `json:"availabilityReservationId,omitempty"`
	CampaignTemplateID         string `json:"campaignTemplateId,omitempty"`
	CommunicationAppointmentID string `json:"communicationAppointmentId,omitempty"`
	CommunicationClientID      string `json:"communicationClientId,omitempty"`
	PublicBookingSlug          string `json:"publicBookingSlug,omitempty"`
}

func TestBrowserIdentity(t *testing.T) {
	if os.Getenv("E2E_TEST_RUN") != "1" {
		t.Skip("browser acceptance is opt-in: npm run test:e2e")
	}
	if spec := os.Getenv("E2E_SPEC"); spec != "" {
		runBrowserIdentity(t, spec)
		return
	}
	// Each suite has a new database/API and its own real production login
	// budget. The default command still covers every browser acceptance test.
	t.Run("identity-administration", func(t *testing.T) { runBrowserIdentity(t, "baseline") })
	t.Run("authentication", func(t *testing.T) { runBrowserIdentity(t, "authentication.spec.ts") })
	t.Run("catalog", func(t *testing.T) { runBrowserIdentity(t, "catalog.spec.ts") })
	t.Run("availability", func(t *testing.T) { runBrowserIdentity(t, "availability.spec.ts") })
	t.Run("agenda", func(t *testing.T) { runBrowserIdentity(t, "agenda.spec.ts") })
	t.Run("clients", func(t *testing.T) { runBrowserIdentity(t, "clients.spec.ts") })
	t.Run("crm", func(t *testing.T) { runBrowserIdentity(t, "crm.spec.ts") })
	t.Run("messaging", func(t *testing.T) { runBrowserIdentity(t, "messaging.spec.ts") })
	t.Run("campaigns", func(t *testing.T) { runBrowserIdentity(t, "campaigns.spec.ts") })
	t.Run("reactivation", func(t *testing.T) { runBrowserIdentity(t, "reactivation.spec.ts") })
	t.Run("communications", func(t *testing.T) { runBrowserIdentity(t, "communications.spec.ts") })
	t.Run("booking", func(t *testing.T) { runBrowserIdentity(t, "booking.spec.ts") })
	t.Run("growth", func(t *testing.T) { runBrowserIdentity(t, "growth.spec.ts") })
}

func runBrowserIdentity(t *testing.T, spec string) {
	t.Helper()
	for _, key := range []string{"APP_ENV", "TEST_DATABASE_URL", "TEST_MIGRATION_DATABASE_URL", "TEST_DATABASE_ADMIN_URL"} {
		if os.Getenv(key) == "" {
			t.Fatalf("browser acceptance requires explicit %s; see tests/e2e/README.md", key)
		}
	}
	// Refuse unrelated listeners before provisioning or starting any process.
	listener, err := net.Listen("tcp", "127.0.0.1:4189")
	if err != nil {
		t.Fatal("E2E API port 4189 must be free")
	}
	t.Cleanup(func() { _ = listener.Close() })
	preview, err := net.Listen("tcp", "127.0.0.1:4179")
	if err != nil {
		t.Fatal("E2E preview port 4179 must be free")
	}
	_ = preview.Close()

	var databaseName string
	// Registered first so this assertion runs after testkit's database cleanup.
	t.Cleanup(func() {
		if databaseName == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		admin, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_ADMIN_URL"))
		if err != nil {
			t.Error("cannot verify E2E database cleanup")
			return
		}
		defer admin.Close(ctx)
		var exists bool
		if err := admin.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname=$1)", databaseName).Scan(&exists); err != nil || exists {
			t.Error("isolated E2E database cleanup was not confirmed")
			return
		}
		t.Log("isolated browser database removal verified")
	})
	fixture := testkit.NewDatabase(t)
	databaseName = fixture.Name
	db := &store.Store{Pool: fixture.Pool}
	accounts := &identity.Service{DB: db}
	businesses := &business.Service{DB: db}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	bootstrapPassword := rand.Text()
	admin, err := accounts.Bootstrap(ctx, "Fixture administrator", "fixture.bootstrap", bootstrapPassword)
	if err != nil {
		t.Fatal("cannot bootstrap browser fixture")
	}
	admin, err = accounts.ChangePassword(ctx, admin.ID, "", bootstrapPassword, rand.Text(), admin.CredentialVersion)
	if err != nil {
		t.Fatal("cannot activate fixture administrator")
	}
	fixtures := make(map[string]browserFixture)
	for projectIndex, project := range []string{"chromium", "tablet-chromium", "mobile-chromium"} {
		owner, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{Name: "Responsável " + project, Login: "owner." + project})
		if err != nil {
			t.Fatal("cannot create browser owner")
		}
		administrator, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{
			Name: "Administradora " + project, Login: "admin." + project, Administrator: true,
		})
		if err != nil {
			t.Fatal("cannot create browser administrator")
		}
		adminPassword := rand.Text()
		if _, err := accounts.ChangePassword(ctx, administrator.Account.ID, "", administrator.InitialPassword,
			adminPassword, administrator.Account.CredentialVersion); err != nil {
			t.Fatal("cannot activate browser administrator")
		}
		workspace, err := businesses.Create(ctx, admin.ID, "", "Negócio "+project, "America/Sao_Paulo")
		if err != nil {
			t.Fatal("cannot create assigned browser business")
		}
		other, err := businesses.Create(ctx, admin.ID, "", "Outro negócio "+project, "Europe/Lisbon")
		if err != nil {
			t.Fatal("cannot create unassigned browser business")
		}
		role := business.Owner
		if spec == "reactivation.spec.ts" {
			role = business.Organizer
		}
		if _, err := businesses.Assign(ctx, admin.ID, "", workspace.ID, owner.Account.ID, role); err != nil {
			t.Fatal("cannot assign browser membership")
		}
		// Campanhas e comunicações são operadas pela organizadora: a conta destas specs acumula os dois papéis.
		if spec == "campaigns.spec.ts" || spec == "communications.spec.ts" {
			if _, err := businesses.Assign(ctx, admin.ID, "", workspace.ID, owner.Account.ID, business.Organizer); err != nil {
				t.Fatal("cannot assign browser organizer membership")
			}
		}
		entry := browserFixture{
			Login: owner.Account.Login, Name: owner.Account.Name, InitialPassword: owner.InitialPassword, NextPassword: rand.Text(),
			AdminLogin: administrator.Account.Login, AdminName: administrator.Account.Name, AdminPassword: adminPassword,
			BusinessID: workspace.ID, BusinessName: workspace.Name, OtherBusinessID: other.ID, OtherName: other.Name,
		}
		if spec == "authentication.spec.ts" {
			inactive, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{
				Name: "Conta inativa " + project, Login: "inactive." + project,
			})
			if err != nil {
				t.Fatal("cannot create inactive authentication fixture")
			}
			password := rand.Text()
			account, err := accounts.ChangePassword(ctx, inactive.Account.ID, "", inactive.InitialPassword,
				password, inactive.Account.CredentialVersion)
			if err != nil {
				t.Fatal("cannot activate authentication fixture password")
			}
			if _, err := accounts.SetAccountActive(ctx, admin.ID, "", account.ID, false, account.Version); err != nil {
				t.Fatal("cannot deactivate authentication fixture")
			}
			entry.InactiveLogin, entry.InactivePassword = account.Login, password
		}
		if spec == "communications.spec.ts" {
			seedCommunicationHistory(t, ctx, fixture, owner.Account.ID, workspace.ID, projectIndex, &entry)
		}
		if spec == "campaigns.spec.ts" || spec == "reactivation.spec.ts" {
			channelID := httpapi.NewID()
			if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO whatsapp_channels
				(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,display_phone_number,
				verified_name,enabled,provider_status,verification_status,synced_at)
				VALUES($1,$2,$3,$4,'WHATSAPP_E2E_TOKEN','WHATSAPP_E2E_APP_SECRET','WHATSAPP_E2E_VERIFY_TOKEN',
				'+5511999999999','Snapshot sintético de teste',true,'CONNECTED','VERIFIED',clock_timestamp())`,
				channelID, workspace.ID, fmt.Sprintf("111%d", projectIndex), fmt.Sprintf("222%d", projectIndex)); err != nil {
				t.Fatal("cannot seed test-only campaign channel snapshot")
			}
			entry.CampaignTemplateID = httpapi.NewID()
			if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO message_templates
				(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
				variables,reviewed_content_hash,blocked_reason,enabled)
				VALUES($1,$2,$3,'333','convite_revisado','pt_BR','MARKETING','campaign','APPROVED','NAMED',
				ARRAY['business_name'],repeat('a',64),'',true)`, entry.CampaignTemplateID, workspace.ID, channelID); err != nil {
				t.Fatal("cannot seed test-only campaign template snapshot")
			}
		}
		if spec == "catalog.spec.ts" || spec == "availability.spec.ts" || spec == "agenda.spec.ts" || spec == "clients.spec.ts" || spec == "crm.spec.ts" || spec == "booking.spec.ts" || spec == "growth.spec.ts" {
			operator, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{
				Name: "Profissional " + project, Login: "catalog." + project,
			})
			if err != nil {
				t.Fatal("cannot create independent catalog operator")
			}
			password := rand.Text()
			if _, err := accounts.ChangePassword(ctx, operator.Account.ID, "", operator.InitialPassword,
				password, operator.Account.CredentialVersion); err != nil {
				t.Fatal("cannot activate catalog operator")
			}
			first, err := businesses.Create(ctx, admin.ID, "", "Catálogo "+project, "America/Sao_Paulo")
			if err != nil {
				t.Fatal("cannot create catalog business")
			}
			second, err := businesses.Create(ctx, admin.ID, "", "Segundo catálogo "+project, "Europe/Lisbon")
			if err != nil {
				t.Fatal("cannot create second catalog business")
			}
			for _, target := range []string{first.ID, second.ID} {
				if _, err := businesses.Assign(ctx, admin.ID, "", target, operator.Account.ID, business.Organizer); err != nil {
					t.Fatal("cannot assign catalog organizer")
				}
			}
			catalogs := &catalog.Service{DB: db}
			count := 26
			if spec == "availability.spec.ts" || spec == "agenda.spec.ts" || spec == "clients.spec.ts" || spec == "crm.spec.ts" || spec == "booking.spec.ts" || spec == "growth.spec.ts" {
				count = 0
			}
			for index := 1; index <= count; index++ {
				if _, err := catalogs.CreateProfessional(ctx, operator.Account.ID, "", first.ID,
					catalog.ProfessionalInput{Name: fmt.Sprintf("Profissional inicial %02d", index)}); err != nil {
					t.Fatal("cannot seed paginated catalog")
				}
			}
			entry.CatalogLogin, entry.CatalogPassword, entry.CatalogName = operator.Account.Login, password, operator.Account.Name
			entry.CatalogBusinessID, entry.CatalogBusinessName = first.ID, first.Name
			entry.CatalogSecondID, entry.CatalogSecondName = second.ID, second.Name
			if spec == "availability.spec.ts" || spec == "agenda.spec.ts" || spec == "clients.spec.ts" || spec == "crm.spec.ts" || spec == "booking.spec.ts" || spec == "growth.spec.ts" {
				professional, err := catalogs.CreateProfessional(ctx, operator.Account.ID, "", first.ID, catalog.ProfessionalInput{Name: "Bia Disponível"})
				if err != nil {
					t.Fatal("cannot create availability professional")
				}
				otherProfessional, err := catalogs.CreateProfessional(ctx, operator.Account.ID, "", first.ID, catalog.ProfessionalInput{Name: "Lia Sem expediente"})
				if err != nil {
					t.Fatal("cannot create second availability professional")
				}
				service, err := catalogs.CreateService(ctx, operator.Account.ID, "", first.ID, catalog.ServiceInput{Name: "Corte", DurationMinutes: 30})
				if err != nil {
					t.Fatal("cannot create availability service")
				}
				client, err := (&crm.Service{DB: db}).CreateClient(ctx, operator.Account.ID, "", first.ID, crm.ClientInput{Name: "Cliente reservada"})
				if err != nil {
					t.Fatal("cannot create availability client")
				}
				if _, err := (&scheduling.Service{DB: db}).SetWeekly(ctx, operator.Account.ID, "", first.ID, professional.ID,
					scheduling.WeeklyInput{ExpectedVersion: professional.Version, Intervals: []scheduling.WorkingInterval{{Weekday: 1, StartMinute: 540, EndMinute: 1080}}}); err != nil {
					t.Fatal("cannot seed availability week")
				}
				reservationID := httpapi.NewID()
				if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments
					(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,
					service_name_snapshot,duration_minutes,start_at,end_at,status)
					VALUES($1,$2,$3,$4,$5,'Cliente reservada','Bia Disponível','Corte',30,
					'2030-01-07T13:00:00Z','2030-01-07T13:30:00Z','scheduled')`,
					reservationID, first.ID, professional.ID, client.ID, service.ID); err != nil {
					t.Fatal("cannot seed existing availability reservation")
				}
				entry.AvailabilityProfessionalID, entry.AvailabilityOtherID = professional.ID, otherProfessional.ID
				entry.AvailabilityServiceID, entry.AvailabilityReservationID = service.ID, reservationID
				if spec == "booking.spec.ts" {
					// Link público ligado direto no banco: o operador da fixture é organizadora.
					entry.PublicBookingSlug = strings.ToLower(rand.Text())[:16]
					if _, err := db.Pool.Exec(ctx, "UPDATE businesses SET booking_slug=$1,booking_enabled=true WHERE id=$2", entry.PublicBookingSlug, first.ID); err != nil {
						t.Fatal("cannot enable test-only public booking link")
					}
				}
				if spec == "clients.spec.ts" || spec == "crm.spec.ts" {
					completedID := httpapi.NewID()
					if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments
						(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,
						service_name_snapshot,duration_minutes,start_at,end_at,status)
						VALUES($1,$2,$3,$4,$5,'Cliente antiga','Bia antiga','Corte antigo',30,
						'2025-01-15T13:00:00Z','2025-01-15T13:30:00Z','completed')`,
						completedID, first.ID, professional.ID, client.ID, service.ID); err != nil {
						t.Fatal("cannot seed client completed appointment")
					}
					if _, err := db.Pool.Exec(ctx, `INSERT INTO consumptions
						(id,business_id,appointment_id,client_id,professional_id,service_id,client_name_snapshot,
						professional_name_snapshot,service_name_snapshot,duration_minutes,occurred_at,recorded_at)
						VALUES($1,$2,$3,$4,$5,$6,'Cliente antiga','Bia antiga','Corte antigo',30,
						'2025-01-15T13:00:00Z','2025-01-16T13:00:00Z')`,
						httpapi.NewID(), first.ID, completedID, client.ID, professional.ID, service.ID); err != nil {
						t.Fatal("cannot seed immutable client consumption")
					}
					if spec == "crm.spec.ts" {
						for index, status := range []string{"scheduled", "confirmed", "canceled", "no_show", "scheduled", "scheduled"} {
							starts := []string{"2025-01-15T02:45:00Z", "2025-01-15T13:30:00Z", "2025-01-15T14:30:00Z", "2025-01-15T15:30:00Z", "2025-01-16T03:00:00Z", "2025-01-16T02:30:00Z"}
							if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments
								(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,
								service_name_snapshot,duration_minutes,start_at,end_at,status)
								VALUES($1,$2,$3,$4,$5,'Cliente antiga','Bia antiga','Corte antigo',30,
								$6::timestamptz,$6::timestamptz+interval '30 minutes',$7)`,
								httpapi.NewID(), first.ID, professional.ID, client.ID, service.ID, starts[index], status); err != nil {
								t.Fatal("cannot seed CRM current-state local-boundary appointments")
							}
						}
						active := false
						currentName := "Corte atual"
						if _, err := catalogs.UpdateService(ctx, operator.Account.ID, "", first.ID, service.ID,
							catalog.ServiceUpdate{Name: &currentName, Active: &active, ExpectedVersion: service.Version}); err != nil {
							t.Fatal("cannot update CRM current catalog label")
						}
					}
				}
				if spec == "agenda.spec.ts" {
					inactive, err := catalogs.CreateProfessional(ctx, operator.Account.ID, "", first.ID, catalog.ProfessionalInput{Name: "Nina Histórica"})
					if err != nil {
						t.Fatal("cannot create historical agenda professional")
					}
					if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments
						(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,
						service_name_snapshot,duration_minutes,start_at,end_at,status)
						VALUES($1,$2,$3,$4,$5,'Cliente noturna','Nina Histórica','Corte antigo',120,
						'2030-01-07T02:30:00Z','2030-01-07T04:30:00Z','completed')`,
						httpapi.NewID(), first.ID, inactive.ID, client.ID, service.ID); err != nil {
						t.Fatal("cannot seed overnight agenda continuation")
					}
					active := false
					if _, err := catalogs.UpdateProfessional(ctx, operator.Account.ID, "", first.ID, inactive.ID,
						catalog.ProfessionalUpdate{Active: &active, ExpectedVersion: inactive.Version}); err != nil {
						t.Fatal("cannot deactivate historical agenda professional")
					}
				}
			}
		}
		fixtures[project] = entry
	}
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{
		Origin: "http://127.0.0.1:4179", AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatal("cannot configure actual browser sessions")
	}
	server := &http.Server{Handler: api.New(db, sessions), ReadHeaderTimeout: 5 * time.Second}
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			t.Error("cannot shut down E2E API")
		}
	})
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	response, err := http.Get("http://127.0.0.1:4189/health/ready")
	if err != nil {
		t.Fatal("E2E API not responsive")
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("E2E schema is not ready")
	}
	data, err := json.Marshal(fixtures)
	if err != nil {
		t.Fatal("cannot serialize browser fixture")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal("cannot resolve project root")
	}
	arguments := []string{"node_modules/@playwright/test/cli.js", "test"}
	// A focused invocation gets a fresh database and fresh production login
	// budgets; credentials remain only in the child environment as above.
	if spec != "" {
		switch spec {
		case "baseline":
			arguments = append(arguments, "identity.spec.ts", "foundation.spec.ts", "admin.spec.ts")
		case "identity.spec.ts", "authentication.spec.ts", "foundation.spec.ts", "admin.spec.ts", "catalog.spec.ts", "availability.spec.ts", "agenda.spec.ts", "clients.spec.ts", "crm.spec.ts", "messaging.spec.ts", "campaigns.spec.ts", "reactivation.spec.ts", "communications.spec.ts", "booking.spec.ts", "growth.spec.ts":
			arguments = append(arguments, spec)
		default:
			t.Fatal("unsupported E2E_SPEC")
		}
	}
	var accountsBefore int
	if spec == "clients.spec.ts" {
		if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&accountsBefore); err != nil {
			t.Fatal("cannot capture client acceptance account baseline")
		}
	}
	command := exec.CommandContext(ctx, "node", arguments...)
	command.Dir = root
	command.Env = append(os.Environ(), "E2E_FIXTURES="+string(data))
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	// Let Playwright reap its preview/browser children before database cleanup.
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = 20 * time.Second
	// The parent keeps credentials in process memory/environment, never files,
	// command arguments, production endpoints, traces or diagnostic logs.
	if err := command.Run(); err != nil && ctx.Err() == nil {
		t.Error("browser acceptance failed")
	}
	if spec == "clients.spec.ts" && !t.Failed() {
		var accountsAfter int
		if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&accountsAfter); err != nil || accountsAfter != accountsBefore {
			t.Fatal("client browser lifecycle changed login accounts")
		}
	}
	if spec == "authentication.spec.ts" && !t.Failed() {
		var sessions int
		if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&sessions); err != nil {
			t.Fatal("cannot verify rejected authentication effects")
		}
		if sessions != 0 {
			t.Fatal("rejected authentication created a persisted session")
		}
		t.Log("nine rejected logins created zero sessions; public registration and anonymous protected access remain unavailable")
	}
	if spec == "communications.spec.ts" && !t.Failed() {
		var messages, attempts, uncertain, accepted, delivered, failed, excluded int
		if err := db.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM message_intents),(SELECT count(*) FROM message_attempts),
			(SELECT count(*) FROM message_attempts WHERE state='unknown' AND accepted_at IS NULL),
			(SELECT count(*) FROM message_attempts WHERE state='accepted' AND delivered_at IS NULL),
			(SELECT count(*) FROM message_attempts WHERE state='delivered' AND delivered_at IS NOT NULL),
			(SELECT count(*) FROM message_attempts WHERE state='failed' AND accepted_at IS NOT NULL AND delivered_at IS NULL),
			(SELECT count(*) FROM message_intents WHERE status='skipped' AND reason='reminder_too_late')`).
			Scan(&messages, &attempts, &uncertain, &accepted, &delivered, &failed, &excluded); err != nil {
			t.Fatal("cannot verify read-only communication history effects")
		}
		if messages != 15 || attempts != 12 || uncertain != 3 || accepted != 3 || delivered != 3 || failed != 3 || excluded != 3 {
			t.Fatal("browser consultation changed synthetic communication evidence")
		}
		snapshot, err := db.OperationalSnapshot(ctx)
		if err != nil || snapshot.AttemptsUnknown != 3 || snapshot.AttemptsFailed != 3 || snapshot.AttemptsRejected != 0 {
			t.Fatal("operational snapshot conflated uncertainty, acceptance or failure")
		}
		t.Log("15 synthetic messages and 12 synthetic attempts unchanged; acceptance, delivery, failure and uncertainty remain distinct; no workers or provider calls")
	}
	if spec == "campaigns.spec.ts" && !t.Failed() {
		var canceled, recipients, createdEvents, canceledEvents, attempts int64
		if err := db.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM campaigns WHERE status='canceled' AND version=2 AND recipient_count=1),
			(SELECT count(*) FROM campaign_recipients WHERE status='canceled' AND reason='campaign_canceled' AND intent_id IS NULL),
			(SELECT count(*) FROM audit_events WHERE action='campaign.created'),
			(SELECT count(*) FROM audit_events WHERE action='campaign.canceled'),
			(SELECT count(*) FROM message_attempts)`).Scan(&canceled, &recipients, &createdEvents, &canceledEvents, &attempts); err != nil {
			t.Fatal("cannot verify committed browser campaign effects")
		}
		if canceled != 3 || recipients != 3 || createdEvents != 3 || canceledEvents != 3 || attempts != 0 {
			t.Fatalf("unexpected browser campaign effects: canceled=%d recipients=%d created_audits=%d canceled_audits=%d attempts=%d",
				canceled, recipients, createdEvents, canceledEvents, attempts)
		}
		t.Log("three canceled campaigns, materialized recipients and single audit effects verified; zero message attempts")
	}
	if spec == "reactivation.spec.ts" && !t.Failed() {
		var disabled, authorized, scans, canceledScans, audits, attempts int64
		if err := db.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM reactivation_rules WHERE NOT enabled AND version=4 AND inactive_days=60),
			(SELECT count(*) FROM reactivation_rules r JOIN business_memberships m
				ON m.business_id=r.business_id AND m.account_id=r.authorizer_id WHERE m.active AND m.role='organizer'),
			(SELECT count(*) FROM jobs WHERE kind='reactivation_scan'),
			(SELECT count(*) FROM jobs WHERE kind='reactivation_scan' AND status='canceled' AND cancel_requested AND prepared_attempt_id IS NULL),
			(SELECT count(*) FROM audit_events WHERE action='reactivation_rule.updated'),
			(SELECT count(*) FROM message_attempts)`).Scan(&disabled, &authorized, &scans, &canceledScans, &audits, &attempts); err != nil {
			t.Fatal("cannot verify committed browser reactivation effects")
		}
		if disabled != 3 || authorized != 3 || scans != 9 || canceledScans != 9 || audits != 12 || attempts != 0 {
			t.Fatalf("unexpected browser reactivation effects: disabled=%d authorized=%d scans=%d canceled_scans=%d audits=%d attempts=%d",
				disabled, authorized, scans, canceledScans, audits, attempts)
		}
		t.Log("three organizer-authorized disabled rules, nine canceled scans and twelve audit effects verified; zero message attempts")
	}
	select {
	case err := <-served:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Error("E2E API stopped unexpectedly")
		}
	default:
	}
}
