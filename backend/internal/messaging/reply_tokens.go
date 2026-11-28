package messaging

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
)

var (
	ErrReplyBinding     = errors.New("reminder reply cannot be bound to this message")
	ErrReplyTokensExist = errors.New("reminder attempt already has reply tokens")
)

type replyTokens struct{ confirm, cancel string }

func (replyTokens) String() string          { return "reminder reply tokens (redacted)" }
func (tokens replyTokens) GoString() string { return tokens.String() }

func hashReplyToken(value string) ([32]byte, error) {
	if len(value) != 43 {
		return [32]byte{}, ErrReplyBinding
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, ErrReplyBinding
	}
	return sha256.Sum256(raw), nil
}

// The caller holds configuration/professional/client/appointment locks and commits with preparation.
func prepareReplyTokens(ctx context.Context, tx pgx.Tx, businessID, attemptID string, now time.Time) (replyTokens, error) {
	if !httpapi.ValidID(businessID) || !httpapi.ValidID(attemptID) || now.IsZero() {
		return replyTokens{}, ErrInvalidInput
	}
	var expires time.Time
	err := tx.QueryRow(ctx, `SELECT p.start_at FROM message_attempts a
		JOIN message_intents i ON i.id=a.intent_id
		JOIN appointments p ON p.business_id=a.business_id AND p.id=a.appointment_id
		JOIN clients c ON c.business_id=a.business_id AND c.id=a.client_id
		WHERE a.business_id=$1 AND a.id=$2 AND a.purpose='reminder' AND i.kind IN ('reminder','confirmation') AND a.state='prepared'
		AND p.client_id=a.client_id AND p.schedule_revision=a.schedule_revision AND p.status IN ('scheduled','confirmed')
		AND c.destination_version=a.destination_version AND c.phone=a.destination AND p.start_at>$3
		FOR UPDATE OF a`, businessID, attemptID, now).Scan(&expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return replyTokens{}, ErrReplyBinding
	}
	if err != nil {
		return replyTokens{}, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM reminder_reply_tokens WHERE attempt_id=$1)", attemptID).Scan(&exists); err != nil {
		return replyTokens{}, err
	}
	if exists {
		return replyTokens{}, ErrReplyTokensExist
	}
	var tokens replyTokens
	for index, action := range []string{"confirm", "cancel"} {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return replyTokens{}, err
		}
		value := base64.RawURLEncoding.EncodeToString(raw[:])
		hash := sha256.Sum256(raw[:])
		if _, err := tx.Exec(ctx, `INSERT INTO reminder_reply_tokens(token_hash,business_id,attempt_id,action,expires_at) VALUES($1,$2,$3,$4,$5)`,
			hash[:], businessID, attemptID, action, expires); err != nil {
			return replyTokens{}, err
		}
		if index == 0 {
			tokens.confirm = value
		} else {
			tokens.cancel = value
		}
	}
	return tokens, nil
}

type sendParameter struct {
	Type          string `json:"type"`
	Text          string `json:"text,omitempty"`
	ParameterName string `json:"parameter_name,omitempty"`
	Payload       string `json:"payload,omitempty"`
}

type sendComponent struct {
	Type       string          `json:"type"`
	SubType    string          `json:"sub_type,omitempty"`
	Index      string          `json:"index,omitempty"`
	Parameters []sendParameter `json:"parameters"`
}

func replyButtonComponents(tokens replyTokens) ([]sendComponent, error) {
	for _, value := range []string{tokens.confirm, tokens.cancel} {
		if _, err := hashReplyToken(value); err != nil {
			return nil, err
		}
	}
	if tokens.confirm == tokens.cancel {
		return nil, ErrReplyBinding
	}
	return []sendComponent{
		{Type: "button", SubType: "quick_reply", Index: "0", Parameters: []sendParameter{{Type: "payload", Payload: tokens.confirm}}},
		{Type: "button", SubType: "quick_reply", Index: "1", Parameters: []sendParameter{{Type: "payload", Payload: tokens.cancel}}},
	}, nil
}

type replyBinding struct {
	BusinessID, AttemptID, Action          string
	ClientID, AppointmentID                string
	ScheduleRevision, DestinationVersion   int64
	Destination, ChannelID, PhoneNumberID  string
	ProviderMessageID, ProviderRecipientID string
	ExpiresAt                              time.Time
}

// Receipt time must come from the authenticated inbox; current appointment state still needs locked revalidation.
func readReplyBinding(ctx context.Context, tx pgx.Tx, businessID, rawToken string, receivedAt time.Time) (replyBinding, error) {
	hash, err := hashReplyToken(rawToken)
	if err != nil || !httpapi.ValidID(businessID) || receivedAt.IsZero() {
		return replyBinding{}, ErrReplyBinding
	}
	return readHashedReplyBinding(ctx, tx, businessID, hash[:], receivedAt)
}

func readHashedReplyBinding(ctx context.Context, tx pgx.Tx, businessID string, hash []byte, receivedAt time.Time) (replyBinding, error) {
	if len(hash) != 32 || !httpapi.ValidID(businessID) || receivedAt.IsZero() {
		return replyBinding{}, ErrReplyBinding
	}
	var binding replyBinding
	err := tx.QueryRow(ctx, `SELECT t.business_id::text,t.attempt_id::text,t.action,a.client_id::text,a.appointment_id::text,a.schedule_revision,
		a.destination_version,a.destination,a.channel_id::text,a.phone_number_id,COALESCE(a.provider_message_id,''),COALESCE(a.provider_recipient_id,''),t.expires_at
		FROM reminder_reply_tokens t JOIN message_attempts a ON a.business_id=t.business_id AND a.id=t.attempt_id
		WHERE t.business_id=$1 AND t.token_hash=$2 AND t.expires_at>$3`, businessID, hash, receivedAt).
		Scan(&binding.BusinessID, &binding.AttemptID, &binding.Action, &binding.ClientID, &binding.AppointmentID, &binding.ScheduleRevision,
			&binding.DestinationVersion, &binding.Destination, &binding.ChannelID, &binding.PhoneNumberID, &binding.ProviderMessageID, &binding.ProviderRecipientID, &binding.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return replyBinding{}, ErrReplyBinding
	}
	binding.ExpiresAt = binding.ExpiresAt.UTC()
	return binding, err
}
