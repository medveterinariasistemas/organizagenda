package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
)

func testBoundReplyTokens(t *testing.T, db *store.Store, businessID string, appointment scheduling.Appointment, attempt PreparedAttempt, now time.Time) {
	t.Helper()
	ctx := context.Background()
	rollback := errors.New("fixture transaction rollback")
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if _, err := prepareReplyTokens(ctx, tx, businessID, attempt.ID, now); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("token preparation rollback failed: %v", err)
	}
	var count int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM reminder_reply_tokens WHERE attempt_id=$1", attempt.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("reply token escaped its preparation transaction: %v", err)
	}
	var tokens replyTokens
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		var err error
		tokens, err = prepareReplyTokens(ctx, tx, businessID, attempt.ID, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if tokens.confirm == tokens.cancel {
		t.Fatal("confirmation and cancellation shared the same token")
	}
	for _, formatted := range []string{fmt.Sprint(tokens), fmt.Sprintf("%+v", tokens), fmt.Sprintf("%#v", tokens)} {
		if strings.Contains(formatted, tokens.confirm) || strings.Contains(formatted, tokens.cancel) {
			t.Fatal("token formatting disclosed a secret")
		}
	}
	encoded, err := json.Marshal(tokens)
	if err != nil || string(encoded) != "{}" {
		t.Fatal("reply tokens were exposed by generic JSON serialization")
	}
	components, err := replyButtonComponents(tokens)
	if err != nil || len(components) != 2 {
		t.Fatal("quick reply components were not built")
	}
	for index, component := range components {
		want := "0"
		payload := tokens.confirm
		if index == 1 {
			want, payload = "1", tokens.cancel
		}
		if component.Type != "button" || component.SubType != "quick_reply" || component.Index != want || len(component.Parameters) != 1 ||
			component.Parameters[0].Type != "payload" || component.Parameters[0].Payload != payload || component.Parameters[0].Text != "" {
			t.Fatal("template quick reply payload shape differs")
		}
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if _, err := prepareReplyTokens(ctx, tx, businessID, attempt.ID, now); !errors.Is(err, ErrReplyTokensExist) {
			t.Fatalf("durable reply hashes allowed token rotation: %v", err)
		}
		for _, test := range []struct{ token, action string }{{tokens.confirm, "confirm"}, {tokens.cancel, "cancel"}} {
			binding, err := readReplyBinding(ctx, tx, businessID, test.token, appointment.Start.Add(-time.Microsecond))
			if err != nil || binding.Action != test.action || binding.AttemptID != attempt.ID || binding.BusinessID != businessID ||
				binding.AppointmentID != appointment.ID || binding.ClientID != appointment.ClientID || binding.ScheduleRevision != appointment.ScheduleRevision ||
				!binding.ExpiresAt.Equal(appointment.Start) || binding.DestinationVersion < 1 || binding.Destination == "" ||
				binding.ChannelID == "" || binding.PhoneNumberID == "" || binding.ProviderRecipientID != "" || binding.ProviderMessageID != "" {
				t.Fatalf("reply token did not bind immutable attempt metadata: %+v error=%v", binding, err)
			}
			for _, receipt := range []time.Time{appointment.Start, appointment.Start.Add(time.Microsecond)} {
				if _, err := readReplyBinding(ctx, tx, businessID, test.token, receipt); !errors.Is(err, ErrReplyBinding) {
					t.Fatalf("reply arrival at/after start accepted: %v", err)
				}
			}
			if _, err := readReplyBinding(ctx, tx, httpapi.NewID(), test.token, now); !errors.Is(err, ErrReplyBinding) {
				t.Fatalf("reply token crossed business scope: %v", err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.Pool.QueryRow(ctx, "SELECT string_agg(to_jsonb(t)::text,'') FROM reminder_reply_tokens t WHERE attempt_id=$1", attempt.ID).Scan(&stored); err != nil || strings.Contains(stored, tokens.confirm) || strings.Contains(stored, tokens.cancel) {
		t.Fatalf("raw token was persisted: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE message_attempts SET provider_message_id='reply-token-fixture-message',provider_recipient_id='98765001234' WHERE id=$1`, attempt.ID); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		binding, err := readReplyBinding(ctx, tx, businessID, tokens.confirm, now)
		if err != nil || binding.ProviderRecipientID != "98765001234" || binding.ProviderMessageID != "reply-token-fixture-message" ||
			strings.TrimPrefix(binding.Destination, "+") == binding.ProviderRecipientID {
			t.Fatalf("provider identity was inferred from telephone instead of bound to the attempt: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err = db.Pool.Exec(ctx, "UPDATE reminder_reply_tokens SET expires_at=expires_at+INTERVAL '1 hour' WHERE attempt_id=$1", attempt.ID)
	var postgres *pgconn.PgError
	if !errors.As(err, &postgres) || postgres.Code != "42501" {
		t.Fatalf("reply token binding could be rewritten: %v", err)
	}
}

func TestReplyTokensRejectMalformedOrSharedPayloads(t *testing.T) {
	for _, raw := range []string{"", "appointment:123", "confirm", strings.Repeat("!", 43), strings.Repeat("a", 42), strings.Repeat("a", 44)} {
		if _, err := hashReplyToken(raw); !errors.Is(err, ErrReplyBinding) {
			t.Fatal("nonopaque reply token accepted")
		}
	}
	valid := strings.Repeat("A", 43)
	if _, err := replyButtonComponents(replyTokens{confirm: valid, cancel: valid}); !errors.Is(err, ErrReplyBinding) {
		t.Fatal("same token allowed for distinct button actions")
	}
}
