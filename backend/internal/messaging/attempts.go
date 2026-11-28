package messaging

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
)

var (
	ErrAttemptExists      = errors.New("message has an existing attempt without proven safe retry")
	ErrCampaignReserved   = errors.New("client has a campaign attempt in flight or awaiting reconciliation")
	ErrCampaignFrequency  = errors.New("client campaign frequency window has not expired")
	ErrDestinationChanged = errors.New("message destination changed or is missing")
)

type MessageKind string

const (
	ScheduledCampaign   MessageKind = "scheduled_campaign"
	Reactivation        MessageKind = "reactivation"
	AppointmentReminder MessageKind = "reminder"
	// Confirmação enviada logo depois de agendar ou remarcar (mesmo canal, consentimento e botões do lembrete).
	AppointmentConfirmation MessageKind = "confirmation"
	maximumMessageAttempts              = 5
)

func hasBlockingAttempt(ctx context.Context, tx pgx.Tx, intentID string) (bool, error) {
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT count(*)>=$2 OR COALESCE(bool_or(state<>'rejected' OR NOT safe_to_retry),false)
		FROM message_attempts WHERE intent_id=$1`, intentID, maximumMessageAttempts).Scan(&blocked)
	return blocked, err
}

func retryNotBefore(ctx context.Context, tx pgx.Tx, intentID string) (*time.Time, error) {
	var next *time.Time
	err := tx.QueryRow(ctx, "SELECT max(retry_not_before) FROM message_attempts WHERE intent_id=$1 AND safe_to_retry", intentID).Scan(&next)
	return next, err
}

type IntentInput struct {
	ClientID             string
	Kind                 MessageKind
	CampaignID           string
	AppointmentID        string
	ScheduleRevision     int64
	CycleAppointmentID   string
	AuthorizerID         string
	ConfigurationVersion int64
	TemplateID           string
}

func (input IntentInput) logicalKey() (string, error) {
	if !httpapi.ValidID(input.ClientID) || !httpapi.ValidID(input.AuthorizerID) || !httpapi.ValidID(input.TemplateID) || input.ConfigurationVersion < 1 {
		return "", ErrInvalidInput
	}
	var key string
	switch input.Kind {
	case ScheduledCampaign:
		if !httpapi.ValidID(input.CampaignID) || input.AppointmentID != "" || input.CycleAppointmentID != "" || input.ScheduleRevision != 0 {
			return "", ErrInvalidInput
		}
		key = "campaign:" + input.CampaignID + ":" + input.ClientID
	case Reactivation:
		if !httpapi.ValidID(input.CycleAppointmentID) || input.CampaignID != "" || input.AppointmentID != "" || input.ScheduleRevision != 0 {
			return "", ErrInvalidInput
		}
		key = "reactivation:" + input.ClientID + ":" + input.CycleAppointmentID
	case AppointmentReminder, AppointmentConfirmation:
		if !httpapi.ValidID(input.AppointmentID) || input.ScheduleRevision < 1 || input.CampaignID != "" || input.CycleAppointmentID != "" {
			return "", ErrInvalidInput
		}
		key = string(input.Kind) + ":" + input.AppointmentID + ":" + strconv.FormatInt(input.ScheduleRevision, 10)
	default:
		return "", ErrInvalidInput
	}
	return strings.ToLower(key), nil
}

type MessageIntent struct {
	ID         string
	BusinessID string
	IntentInput
	Status  string
	Version int64
}

const intentColumns = `id::text,business_id::text,client_id::text,kind,COALESCE(campaign_id::text,''),
	COALESCE(appointment_id::text,''),COALESCE(schedule_revision,0),COALESCE(cycle_appointment_id::text,''),
	authorizer_id::text,configuration_version,template_id::text,status,version`

func scanIntent(row pgx.Row) (MessageIntent, error) {
	var intent MessageIntent
	err := row.Scan(&intent.ID, &intent.BusinessID, &intent.ClientID, &intent.Kind, &intent.CampaignID, &intent.AppointmentID, &intent.ScheduleRevision,
		&intent.CycleAppointmentID, &intent.AuthorizerID, &intent.ConfigurationVersion, &intent.TemplateID, &intent.Status, &intent.Version)
	return intent, err
}

// The caller authorizes the command and commits its audit/outbox with this insert.
func insertMessageIntent(ctx context.Context, tx pgx.Tx, businessID string, input IntentInput) (MessageIntent, error) {
	key, err := input.logicalKey()
	if err != nil || !httpapi.ValidID(businessID) {
		return MessageIntent{}, ErrInvalidInput
	}
	_, err = tx.Exec(ctx, `INSERT INTO message_intents
		(id,business_id,client_id,kind,logical_key,campaign_id,appointment_id,schedule_revision,cycle_appointment_id,
		authorizer_id,configuration_version,template_id)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,NULLIF($7,'')::uuid,NULLIF($8::bigint,0),NULLIF($9,'')::uuid,$10,$11,$12)
		ON CONFLICT (business_id,logical_key) DO NOTHING`, httpapi.NewID(), businessID, input.ClientID, input.Kind, key,
		input.CampaignID, input.AppointmentID, input.ScheduleRevision, input.CycleAppointmentID, input.AuthorizerID, input.ConfigurationVersion, input.TemplateID)
	if err != nil {
		return MessageIntent{}, err
	}
	return scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND logical_key=$2", businessID, key))
}

type PreparedAttempt struct {
	ID          string
	IntentID    string
	Number      int32
	Correlation string
	State       string
}

// Account/configuration/professional locks precede this helper in the dispatch order.
// It persists preparation only; it never submits a message or claims delivery.
func prepareMessageAttempt(ctx context.Context, tx pgx.Tx, intent MessageIntent, expectedDestinationVersion int64, now time.Time) (PreparedAttempt, error) {
	if now.IsZero() || now.Year() < 1 || now.Year() > 9999 || expectedDestinationVersion < 1 {
		return PreparedAttempt{}, ErrInvalidInput
	}
	now = now.UTC().Truncate(time.Microsecond)
	if err := locking.Clients(ctx, tx, intent.BusinessID, intent.ClientID); err != nil {
		return PreparedAttempt{}, err
	}
	current, err := scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND id=$2 FOR UPDATE", intent.BusinessID, intent.ID))
	if err != nil {
		return PreparedAttempt{}, err
	}
	if current.Version != intent.Version || current.ClientID != intent.ClientID {
		return PreparedAttempt{}, ErrVersionConflict
	}
	blocked, err := hasBlockingAttempt(ctx, tx, current.ID)
	if err != nil {
		return PreparedAttempt{}, err
	}
	if blocked {
		return PreparedAttempt{}, ErrAttemptExists
	}
	var previousNumber int32
	var previousState string
	var safe bool
	err = tx.QueryRow(ctx, `SELECT attempt_number,state,safe_to_retry FROM message_attempts
		WHERE intent_id=$1 ORDER BY attempt_number DESC LIMIT 1 FOR UPDATE`, current.ID).Scan(&previousNumber, &previousState, &safe)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PreparedAttempt{}, err
	}
	if previousNumber >= maximumMessageAttempts || (previousNumber > 0 && (previousState != "rejected" || !safe)) || current.Status == "skipped" || current.Status == "canceled" {
		return PreparedAttempt{}, ErrAttemptExists
	}
	purpose := Campaign
	if appointmentMessage(current.Kind) {
		purpose = Reminder
	}
	if purpose == Campaign {
		var reserved *string
		var accepted *time.Time
		if err := tx.QueryRow(ctx, `SELECT reserved_campaign_attempt_id::text,last_campaign_accepted_at FROM client_dispatch_gates
			WHERE business_id=$1 AND client_id=$2`, current.BusinessID, current.ClientID).Scan(&reserved, &accepted); err != nil {
			return PreparedAttempt{}, err
		}
		if reserved != nil {
			return PreparedAttempt{}, ErrCampaignReserved
		}
		if accepted != nil && now.Before(accepted.Add(168*time.Hour)) {
			return PreparedAttempt{}, ErrCampaignFrequency
		}
	}
	var destination string
	var destinationVersion int64
	if err := tx.QueryRow(ctx, "SELECT COALESCE(phone,''),destination_version FROM clients WHERE business_id=$1 AND id=$2",
		current.BusinessID, current.ClientID).Scan(&destination, &destinationVersion); err != nil {
		return PreparedAttempt{}, err
	}
	if destination == "" || destinationVersion != expectedDestinationVersion {
		return PreparedAttempt{}, ErrDestinationChanged
	}
	result := PreparedAttempt{ID: httpapi.NewID(), IntentID: current.ID, Number: previousNumber + 1, Correlation: rand.Text(), State: "prepared"}
	if result.Number < 1 {
		return PreparedAttempt{}, ErrAttemptExists
	}
	command, err := tx.Exec(ctx, `INSERT INTO message_attempts
		(id,business_id,client_id,intent_id,attempt_number,purpose,cycle_appointment_id,appointment_id,schedule_revision,
		channel_id,channel_version,phone_number_id,template_id,template_version,provider_template_id,template_name,template_language,
		template_content_hash,parameter_format,variables,destination,destination_version,opaque_correlation)
		SELECT $1,i.business_id,i.client_id,i.id,$2,$3,i.cycle_appointment_id,i.appointment_id,i.schedule_revision,
		c.id,c.version,c.phone_number_id,t.id,t.version,t.provider_id,t.name,t.language,t.reviewed_content_hash,
		t.parameter_format,t.variables,$4,$5,$6
		FROM message_intents i JOIN message_templates t ON t.business_id=i.business_id AND t.id=i.template_id
		JOIN whatsapp_channels c ON c.business_id=t.business_id AND c.id=t.channel_id
		WHERE i.id=$7 AND t.purpose=$3`, result.ID, result.Number, purpose, destination, destinationVersion, result.Correlation, current.ID)
	if err != nil {
		return PreparedAttempt{}, err
	}
	if command.RowsAffected() != 1 {
		return PreparedAttempt{}, ErrInvalidInput
	}
	if purpose == Campaign {
		if _, err := tx.Exec(ctx, `UPDATE client_dispatch_gates SET reserved_campaign_attempt_id=$3
			WHERE business_id=$1 AND client_id=$2`, current.BusinessID, current.ClientID, result.ID); err != nil {
			return PreparedAttempt{}, err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE message_intents SET status='prepared',version=version+1 WHERE id=$1", current.ID); err != nil {
		return PreparedAttempt{}, err
	}
	return result, nil
}

// appointmentMessage: lembrete e confirmação seguem as mesmas regras (propósito
// "reminder", modelo UTILITY com botões, autorização da responsável).
func appointmentMessage(kind MessageKind) bool {
	return kind == AppointmentReminder || kind == AppointmentConfirmation
}
