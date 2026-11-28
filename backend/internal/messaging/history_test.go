package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
)

func testCommunicationHistory(t *testing.T, service *Service, source *clock.Fake, create func(bool) dispatchFixture,
	claimIntent func(string) jobs.Job, ownerID, businessID string, mode func(string), drain func()) {
	t.Helper()
	ctx := context.Background()
	page := httpapi.Page{Limit: 25}
	prepareAndSend := func(requested string) dispatchFixture {
		t.Helper()
		mode(requested)
		fixture := create(true)
		prepared, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || prepared.Disposition != "prepared" {
			t.Fatalf("history fixture failed preparation: %+v %v", prepared, err)
		}
		if requested != "prepared" {
			if _, err := service.SubmitDispatch(ctx, fixture.claim, prepared); err != nil {
				t.Fatal(err)
			}
			drain()
		}
		return fixture
	}
	t.Run("immutable attempts distinguish acceptance uncertainty and safe rejection", func(t *testing.T) {
		for _, scenario := range []struct {
			mode, state, logical, warning string
			accepted, verified            bool
		}{
			{"accept", "accepted", "submitted", "", true, true},
			{"accept_without_identity", "accepted", "submitted", "recipient_identity_unverified", true, false},
			{"uncertain", "unknown", "unknown", "awaiting_reconciliation", false, false},
			{"rate_limit", "rejected", "pending", "", false, false},
			{"prepared", "prepared", "prepared", "", false, false},
		} {
			t.Run(scenario.mode, func(t *testing.T) {
				fixture := prepareAndSend(scenario.mode)
				result, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: fixture.client.ID, CampaignID: fixture.campaign.ID}, page)
				if err != nil || len(result.Items) != 1 {
					t.Fatalf("history did not return selected logical message: %+v %v", result, err)
				}
				item := result.Items[0]
				if item.ID != fixture.intent.ID || item.BusinessID != businessID || item.Purpose != Campaign ||
					item.Destination != fixture.client.Phone || item.DestinationSource != "attempt" || item.TemplateSource != "attempt" || item.AttemptCount != 1 ||
					item.LastAttemptAt == nil || item.Status != scenario.logical {
					t.Fatalf("logical history lost original snapshot/outcome: %+v", item)
				}
				attempts, err := service.MessageAttempts(ctx, ownerID, businessID, item.ID, page)
				if err != nil || len(attempts.Items) != 1 {
					t.Fatalf("attempt history missing: %+v %v", attempts, err)
				}
				attempt := attempts.Items[0]
				if attempt.State != scenario.state || attempt.AcceptanceKnown != scenario.accepted || attempt.DeliveryConfirmed ||
					attempt.RecipientIdentityVerified != scenario.verified || attempt.Number != 1 ||
					attempt.Template.ID != item.Template.ID || attempt.PreparedAt.Location() != time.UTC {
					t.Fatalf("attempt conflated acceptance and delivery: %+v", attempt)
				}
				if scenario.warning != "" && (!slices.Contains(item.Warnings, scenario.warning) || !slices.Contains(attempt.Warnings, scenario.warning)) {
					t.Fatalf("history hid warning %s: %+v %+v", scenario.warning, item.Warnings, attempt.Warnings)
				}
				if scenario.mode == "rate_limit" && (!attempt.SafeToRetry || attempt.RetryNotBefore == nil || attempt.Reason != "provider_rate_limited" ||
					item.JobStatus != "pending" || item.NextRunAt == nil) {
					t.Fatal("safe rejected history lost its real retry deadline and provider reason")
				}
				raw, err := json.Marshal(struct {
					Message CommunicationMessage
					Attempt CommunicationAttempt
				}{item, attempt})
				if err != nil {
					t.Fatal(err)
				}
				for _, forbidden := range []string{"WHATSAPP_", "fixture-token", "opaque_correlation", "provider_recipient_id", "reply_token", "template_content_hash"} {
					if strings.Contains(string(raw), forbidden) {
						t.Fatalf("history exposed private provider capability field %s", forbidden)
					}
				}
				before := item.Template
				if _, err := service.DB.Pool.Exec(ctx, "UPDATE message_templates SET name='changed_history_fixture',version=version+1 WHERE id=$1", item.Template.ID); err != nil {
					t.Fatal(err)
				}
				updated, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: fixture.client.ID}, page)
				if err != nil || len(updated.Items) != 1 || updated.Items[0].Template != before {
					t.Fatalf("current template overwrote immutable attempt: %+v %v", updated, err)
				}
				if _, err := service.DB.Pool.Exec(ctx, "UPDATE message_templates SET name=$2,version=$3 WHERE id=$1", before.ID, before.Name, before.Version); err != nil {
					t.Fatal(err)
				}
				if scenario.mode == "accept" {
					clientService := &crm.Service{DB: service.DB}
					phone := "+5511912340000"
					if _, err := clientService.UpdateClient(ctx, ownerID, "", businessID, fixture.client.ID,
						crm.ClientUpdate{Phone: &phone, ExpectedVersion: fixture.client.Version}); err != nil {
						t.Fatal(err)
					}
					changed, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: fixture.client.ID}, page)
					if err != nil || len(changed.Items) != 1 || changed.Items[0].Destination != fixture.client.Phone ||
						changed.Items[0].DestinationVersion != fixture.client.DestinationVersion {
						t.Fatalf("current phone overwrote historical destination: %+v %v", changed, err)
					}
				}
			})
		}
	})
	t.Run("exclusions without attempts remain visible and paginate only in their scope", func(t *testing.T) {
		fixture := create(false)
		prepared, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || prepared.Disposition != "excluded" {
			t.Fatalf("excluded fixture did not settle: %+v %v", prepared, err)
		}
		result, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{CampaignID: fixture.campaign.ID}, page)
		if err != nil || len(result.Items) != 1 {
			t.Fatalf("excluded logical message vanished: %+v %v", result, err)
		}
		item := result.Items[0]
		if item.Status != "skipped" || item.Reason != "consent_required" || item.AttemptCount != 0 ||
			item.LastAttemptAt != nil || item.DestinationSource != "current_client" || item.TemplateSource != "campaign" || item.JobStatus != "done" {
			t.Fatalf("blocked send acquired a successful outcome: %+v", item)
		}
		attempts, err := service.MessageAttempts(ctx, ownerID, businessID, item.ID, page)
		if err != nil || attempts.Items == nil || len(attempts.Items) != 0 {
			t.Fatalf("no-attempt exclusion was not an explicit empty page: %+v %v", attempts, err)
		}
		first, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{}, httpapi.Page{Limit: 1})
		if err != nil || len(first.Items) != 1 || first.NextCursor == "" {
			t.Fatalf("history lacked bounded stable pagination: %+v %v", first, err)
		}
		second, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{}, httpapi.Page{Limit: 1, AfterID: first.Items[0].ID})
		if err != nil || len(second.Items) != 1 || second.Items[0].ID == first.Items[0].ID {
			t.Fatalf("history cursor repeated a logical entry: %+v %v", second, err)
		}
		foreign := create(false)
		if _, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: foreign.client.ID},
			httpapi.Page{Limit: 1, AfterID: fixture.intent.ID}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("history accepted cursor from another client: %v", err)
		}
		for _, filter := range []MessageFilter{{ClientID: httpapi.NewID()}, {CampaignID: httpapi.NewID()}, {AppointmentID: httpapi.NewID()}} {
			if _, err := service.ListMessages(ctx, ownerID, businessID, filter, page); !errors.Is(err, crm.ErrNotFound) {
				t.Fatalf("unknown scoped resource became a successful empty history: %v", err)
			}
		}
		if _, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: "invalid"}, page); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("malformed history filter reached SQL: %v", err)
		}
	})
	t.Run("attempt pagination preserves all retries without creating logical duplicates", func(t *testing.T) {
		mode("rate_limit")
		fixture := create(true)
		for range 3 {
			prepared, err := service.PrepareDispatch(ctx, fixture.claim)
			if err != nil {
				t.Fatal(err)
			}
			result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
			drain()
			if err != nil || result.RetryAt == nil {
				t.Fatalf("safe retry fixture did not schedule: %+v %v", result, err)
			}
			source.Set(*result.RetryAt)
			fixture.claim = claimIntent(fixture.intent.ID)
		}
		seen := map[string]bool{}
		cursor := ""
		for {
			result, err := service.MessageAttempts(ctx, ownerID, businessID, fixture.intent.ID, httpapi.Page{Limit: 1, AfterID: cursor})
			if err != nil || len(result.Items) != 1 || seen[result.Items[0].ID] {
				t.Fatalf("attempt cursor lost or repeated evidence: %+v %v", result, err)
			}
			seen[result.Items[0].ID] = true
			if result.NextCursor == "" {
				break
			}
			cursor = result.Items[0].ID
		}
		if len(seen) != 3 {
			t.Fatalf("attempt history hid retry evidence: %d", len(seen))
		}
		logical, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{CampaignID: fixture.campaign.ID}, page)
		if err != nil || len(logical.Items) != 1 || logical.Items[0].AttemptCount != 3 {
			t.Fatalf("retries duplicated the message: %+v %v", logical, err)
		}
		other := prepareAndSend("accept")
		otherAttempts, err := service.MessageAttempts(ctx, ownerID, businessID, other.intent.ID, page)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.MessageAttempts(ctx, ownerID, businessID, fixture.intent.ID,
			httpapi.Page{Limit: 25, AfterID: otherAttempts.Items[0].ID}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("attempt cursor escaped its parent logical message: %v", err)
		}
	})
	t.Run("history requires current operational membership even for administrators and original authors", func(t *testing.T) {
		fixture := prepareAndSend("accept")
		var adminID, foreignBusinessID string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM accounts WHERE administrator ORDER BY id LIMIT 1").Scan(&adminID); err != nil {
			t.Fatal(err)
		}
		if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM businesses WHERE id<>$1 ORDER BY id LIMIT 1", businessID).Scan(&foreignBusinessID); err != nil {
			t.Fatal(err)
		}
		for _, scope := range []struct{ actorID, businessID string }{{adminID, businessID}, {ownerID, foreignBusinessID}} {
			if _, err := service.ListMessages(ctx, scope.actorID, scope.businessID, MessageFilter{}, page); !errors.Is(err, business.ErrNotFound) {
				t.Fatalf("unassigned history access succeeded: %v", err)
			}
			if _, err := service.MessageAttempts(ctx, scope.actorID, scope.businessID, fixture.intent.ID, page); !errors.Is(err, business.ErrNotFound) {
				t.Fatalf("unassigned attempt access succeeded: %v", err)
			}
		}
		foreignClientID := httpapi.NewID()
		if _, err := service.DB.Pool.Exec(ctx, "INSERT INTO clients(id,business_id,name) VALUES($1,$2,'History isolation')", foreignClientID, foreignBusinessID); err != nil {
			t.Fatal(err)
		}
		if _, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: foreignClientID}, page); !errors.Is(err, crm.ErrNotFound) {
			t.Fatalf("valid foreign client ID crossed the business filter: %v", err)
		}
		defer func() {
			if _, err := service.DB.Pool.Exec(ctx, "UPDATE business_memberships SET active=true,role='owner' WHERE account_id=$1 AND business_id=$2", ownerID, businessID); err != nil {
				t.Error(err)
			}
		}()
		if _, err := service.DB.Pool.Exec(ctx, "UPDATE business_memberships SET role='organizer' WHERE account_id=$1 AND business_id=$2", ownerID, businessID); err != nil {
			t.Fatal(err)
		}
		if _, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{ClientID: fixture.client.ID}, page); err != nil {
			t.Fatalf("linked organizer could not inspect communication history: %v", err)
		}
		if _, err := service.MessageAttempts(ctx, ownerID, businessID, fixture.intent.ID, page); err != nil {
			t.Fatal(err)
		}
		if _, err := service.DB.Pool.Exec(ctx, "UPDATE business_memberships SET active=false WHERE account_id=$1 AND business_id=$2", ownerID, businessID); err != nil {
			t.Fatal(err)
		}
		if _, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{}, page); !errors.Is(err, business.ErrNotFound) {
			t.Fatalf("revoked original author retained history access: %v", err)
		}
		if _, err := service.MessageAttempts(ctx, ownerID, businessID, fixture.intent.ID, page); !errors.Is(err, business.ErrNotFound) {
			t.Fatalf("revoked original author retained attempt access: %v", err)
		}
	})
}
