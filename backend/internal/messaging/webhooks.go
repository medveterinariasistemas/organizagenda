package messaging

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
)

const MaximumWebhookBody = 1024 * 1024

var (
	ErrWebhookAuthentication = errors.New("webhook authentication failed")
	ErrWebhookPayload        = errors.New("invalid or unsupported webhook envelope")
	ErrWebhookConflict       = errors.New("webhook event identity has conflicting authenticated evidence")
)

func (s *Service) webhookAnchor(ctx context.Context, id string) (Channel, error) {
	if !httpapi.ValidID(id) {
		return Channel{}, ErrWebhookAuthentication
	}
	channel, err := scanChannel(s.DB.Pool.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE id=$1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, ErrWebhookAuthentication
	}
	return channel, err
}

func (s *Service) WebhookChallenge(ctx context.Context, channelID, mode, token, challenge string) (string, error) {
	if mode != "subscribe" || token == "" || len(token) > 2048 || challenge == "" || len(challenge) > 512 || strings.ContainsFunc(challenge, unicode.IsControl) {
		return "", ErrWebhookAuthentication
	}
	channel, err := s.webhookAnchor(ctx, channelID)
	if err != nil {
		return "", err
	}
	if s.Graph == nil || s.Graph.secrets == nil {
		return "", ErrSecret
	}
	expected, err := s.Graph.secrets.Resolve(ctx, channel.verifyTokenRef)
	if err != nil {
		return "", ErrSecret
	}
	actualHash, expectedHash := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(expected))
	if subtle.ConstantTimeCompare(actualHash[:], expectedHash[:]) != 1 {
		return "", ErrWebhookAuthentication
	}
	return challenge, nil
}

func validWebhookSignature(body []byte, signature, secret string) bool {
	if len(signature) != 71 || !strings.HasPrefix(signature, "sha256=") || secret == "" {
		return false
	}
	supplied, err := hex.DecodeString(signature[7:])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(supplied, mac.Sum(nil))
}

type webhookError struct {
	Code int32 `json:"code"`
}

type webhookMessage struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Context   struct {
		ID string `json:"id"`
	} `json:"context"`
	Button struct {
		Payload string `json:"payload"`
	} `json:"button"`
}

type webhookStatus struct {
	ID         string         `json:"id"`
	Status     string         `json:"status"`
	Recipient  string         `json:"recipient_id"`
	Timestamp  string         `json:"timestamp"`
	Opaque     string         `json:"biz_opaque_callback_data"`
	ErrorCodes []webhookError `json:"errors"`
}

type webhookValue struct {
	Product  string `json:"messaging_product"`
	Metadata struct {
		PhoneID string `json:"phone_number_id"`
	} `json:"metadata"`
	Messages []webhookMessage `json:"messages"`
	Statuses []webhookStatus  `json:"statuses"`
	Errors   []webhookError   `json:"errors"`
}

type webhookEnvelope struct {
	Object string `json:"object"`
	Entry  []struct {
		ID      string `json:"id"`
		Changes []struct {
			Field string       `json:"field"`
			Value webhookValue `json:"value"`
		} `json:"changes"`
	} `json:"entry"`
}

type inboxInput struct {
	WABAID, PhoneID, Kind, MessageID, ContextID, SenderID, Status, Correlation string
	TokenHash                                                                  []byte
	ErrorCodes                                                                 []int32
	OccurredAt                                                                 *time.Time
	dedupeHash, eventHash                                                      [32]byte
}

func webhookInstant(value string) (*time.Time, error) {
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds < 0 || strconv.FormatInt(seconds, 10) != value {
		return nil, ErrWebhookPayload
	}
	instant := time.Unix(seconds, 0).UTC()
	if instant.Year() < 1 || instant.Year() > 9999 {
		return nil, ErrWebhookPayload
	}
	return &instant, nil
}

func webhookCodes(values []webhookError) ([]int32, error) {
	if len(values) > 100 {
		return nil, ErrWebhookPayload
	}
	result := make([]int32, 0, len(values))
	for _, value := range values {
		if value.Code < 1 {
			return nil, ErrWebhookPayload
		}
		result = append(result, value.Code)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

// Decode only after authentication. Keep the minimum typed evidence, not free
// text, profiles, raw reply tokens or an indiscriminate copy of the JSON body.
func parseWebhook(body []byte) ([]inboxInput, error) {
	var envelope webhookEnvelope
	if !utf8.Valid(body) || json.Unmarshal(body, &envelope) != nil || envelope.Object != "whatsapp_business_account" || len(envelope.Entry) == 0 || len(envelope.Entry) > 100 {
		return nil, ErrWebhookPayload
	}
	result := []inboxInput{}
	for _, entry := range envelope.Entry {
		if !providerID.MatchString(entry.ID) || len(entry.Changes) == 0 || len(entry.Changes) > 100 {
			return nil, ErrWebhookPayload
		}
		for _, change := range entry.Changes {
			value := change.Value
			if change.Field != "messages" || value.Product != "whatsapp" || !providerID.MatchString(value.Metadata.PhoneID) ||
				len(value.Messages)+len(value.Statuses)+len(value.Errors) == 0 {
				return nil, ErrWebhookPayload
			}
			for _, message := range value.Messages {
				if !validProviderIdentity(message.ID) || !validProviderIdentity(message.From) ||
					(message.Context.ID != "" && !validProviderIdentity(message.Context.ID)) {
					return nil, ErrWebhookPayload
				}
				at, err := webhookInstant(message.Timestamp)
				if err != nil {
					return nil, err
				}
				input := inboxInput{WABAID: entry.ID, PhoneID: value.Metadata.PhoneID, Kind: "unsupported", MessageID: message.ID,
					ContextID: message.Context.ID, SenderID: message.From, OccurredAt: at, ErrorCodes: []int32{}}
				if message.Type == "button" {
					input.Kind = "button"
					if hash, err := hashReplyToken(message.Button.Payload); err == nil {
						input.TokenHash = hash[:]
					}
				}
				result = append(result, input)
			}
			for _, status := range value.Statuses {
				if !validProviderIdentity(status.ID) || !validProviderIdentity(status.Recipient) || status.Status == "" ||
					len(status.Status) > 64 || strings.ContainsFunc(status.Status, func(r rune) bool { return r < 'a' || r > 'z' }) ||
					len(status.Opaque) > 128 || strings.ContainsFunc(status.Opaque, func(r rune) bool {
					return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
				}) {
					return nil, ErrWebhookPayload
				}
				at, err := webhookInstant(status.Timestamp)
				if err != nil {
					return nil, err
				}
				codes, err := webhookCodes(status.ErrorCodes)
				if err != nil {
					return nil, err
				}
				result = append(result, inboxInput{WABAID: entry.ID, PhoneID: value.Metadata.PhoneID, Kind: "status", MessageID: status.ID,
					SenderID: status.Recipient, Status: status.Status, Correlation: status.Opaque, ErrorCodes: codes, OccurredAt: at})
			}
			if len(value.Errors) > 0 {
				codes, err := webhookCodes(value.Errors)
				if err != nil {
					return nil, err
				}
				result = append(result, inboxInput{WABAID: entry.ID, PhoneID: value.Metadata.PhoneID, Kind: "provider_error", ErrorCodes: codes})
			}
			if len(result) > 1000 {
				return nil, ErrWebhookPayload
			}
		}
	}
	return result, nil
}

type InboxReceipt struct {
	BatchID, Disposition string
	Inserted, Duplicates int
}

func (s *Service) ReceiveWebhook(ctx context.Context, anchorID, signature string, body []byte) (InboxReceipt, error) {
	if len(body) == 0 || len(body) > MaximumWebhookBody {
		return InboxReceipt{}, ErrWebhookPayload
	}
	anchor, err := s.webhookAnchor(ctx, anchorID)
	if err != nil {
		return InboxReceipt{}, err
	}
	if s.Graph == nil || s.Graph.secrets == nil {
		return InboxReceipt{}, ErrSecret
	}
	secret, err := s.Graph.secrets.Resolve(ctx, anchor.appSecretRef)
	if err != nil {
		return InboxReceipt{}, ErrSecret
	}
	if !validWebhookSignature(body, signature, secret) {
		return InboxReceipt{}, ErrWebhookAuthentication
	}
	if s.Clock == nil {
		return InboxReceipt{}, fmt.Errorf("webhook clock is not configured")
	}
	receivedAt := s.Clock.Now().UTC().Truncate(time.Microsecond)
	inputs, err := parseWebhook(body)
	if err != nil {
		return InboxReceipt{}, err
	}
	phones := map[string]bool{}
	for index := range inputs {
		input := &inputs[index]
		phones[input.PhoneID] = true
		canonical, err := json.Marshal(input)
		if err != nil {
			return InboxReceipt{}, err
		}
		input.eventHash = sha256.Sum256(canonical)
		key := "message:" + input.MessageID
		if input.Kind == "status" {
			key = "status:" + input.MessageID + ":" + input.Status + ":" + input.OccurredAt.Format(time.RFC3339)
		}
		if input.Kind == "provider_error" {
			key = "provider_error:" + hex.EncodeToString(input.eventHash[:])
		}
		input.dedupeHash = sha256.Sum256([]byte(key))
	}
	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].PhoneID != inputs[j].PhoneID {
			return inputs[i].PhoneID < inputs[j].PhoneID
		}
		return bytes.Compare(inputs[i].dedupeHash[:], inputs[j].dedupeHash[:]) < 0
	})
	ordered := make([]string, 0, len(phones))
	for phone := range phones {
		ordered = append(ordered, phone)
	}
	sort.Strings(ordered)
	bodyHash := sha256.Sum256(body)
	result := InboxReceipt{Disposition: "persisted"}
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		channels := map[string]Channel{}
		for _, phone := range ordered {
			channel, err := scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE phone_number_id=$1 FOR SHARE", phone))
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrWebhookAuthentication
			}
			if err != nil {
				return nil, err
			}
			channelSecret, err := s.Graph.secrets.Resolve(ctx, channel.appSecretRef)
			if err != nil {
				return nil, ErrSecret
			}
			if !validWebhookSignature(body, signature, channelSecret) {
				return nil, ErrWebhookAuthentication
			}
			channels[phone] = channel
		}
		result.BatchID = httpapi.NewID()
		_, err := tx.Exec(ctx, `INSERT INTO webhook_batches(id,anchor_channel_id,body_hash,first_received_at) VALUES($1,$2,$3,$4)
			ON CONFLICT(anchor_channel_id,body_hash) DO NOTHING`, result.BatchID, anchorID, bodyHash[:], receivedAt)
		if err != nil {
			return nil, err
		}
		if err := tx.QueryRow(ctx, "SELECT id::text FROM webhook_batches WHERE anchor_channel_id=$1 AND body_hash=$2", anchorID, bodyHash[:]).Scan(&result.BatchID); err != nil {
			return nil, err
		}
		for _, input := range inputs {
			channel := channels[input.PhoneID]
			if input.WABAID != channel.WABAID {
				return nil, ErrWebhookAuthentication
			}
			id := httpapi.NewID()
			command, err := tx.Exec(ctx, `INSERT INTO webhook_events(id,business_id,channel_id,phone_number_id,batch_id,dedupe_hash,event_hash,
				kind,provider_message_id,context_message_id,sender_id,provider_status,opaque_correlation,reply_token_hash,error_codes,occurred_at,first_received_at)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) ON CONFLICT(channel_id,dedupe_hash) DO NOTHING`,
				id, channel.BusinessID, channel.ID, input.PhoneID, result.BatchID, input.dedupeHash[:], input.eventHash[:], input.Kind, input.MessageID,
				input.ContextID, input.SenderID, input.Status, input.Correlation, input.TokenHash, input.ErrorCodes, input.OccurredAt, receivedAt)
			if err != nil {
				return nil, err
			}
			if command.RowsAffected() == 0 {
				var stored []byte
				if err := tx.QueryRow(ctx, "SELECT event_hash FROM webhook_events WHERE channel_id=$1 AND dedupe_hash=$2", channel.ID, input.dedupeHash[:]).Scan(&stored); err != nil {
					return nil, err
				}
				if !hmac.Equal(stored, input.eventHash[:]) {
					return nil, ErrWebhookConflict
				}
				result.Duplicates++
				continue
			}
			if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: channel.BusinessID, Kind: "webhook_event",
				DedupeKey: "webhook_event:" + id, ResourceID: id, ResourceVersion: 1, RunAfter: receivedAt, MaxAttempts: 5}); err != nil {
				return nil, err
			}
			result.Inserted++
		}
		return []store.AuditEvent{{Origin: store.OriginWebhook, BusinessID: anchor.BusinessID, ResourceType: "webhook_batch",
			ResourceID: result.BatchID, Action: "webhook_batch.received"}}, nil
	})
	if err != nil {
		return InboxReceipt{}, err
	}
	return result, nil
}
