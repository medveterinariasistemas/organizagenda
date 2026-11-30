package messaging

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

var ErrRemindersNotConfigured = errors.New("reminder settings are not configured")

type ReminderInput struct {
	Enabled     bool   `json:"enabled"`
	LeadMinutes int32  `json:"lead_minutes"`
	TemplateID  string `json:"template_id"`
	// Confirmação automática logo depois de agendar ou remarcar; chave própria.
	ConfirmationEnabled    bool   `json:"confirmation_enabled"`
	ConfirmationTemplateID string `json:"confirmation_template_id"`
	ExpectedVersion        *int64 `json:"expected_version"`
}

type ReminderSettings struct {
	ID                     string    `json:"id"`
	BusinessID             string    `json:"business_id"`
	AuthorizerID           string    `json:"authorizer_id"`
	Enabled                bool      `json:"enabled"`
	LeadMinutes            int32     `json:"lead_minutes"`
	TemplateID             string    `json:"template_id"`
	EvaluatedAt            time.Time `json:"evaluated_at"`
	Version                int64     `json:"version"`
	ConfirmationEnabled    bool      `json:"confirmation_enabled"`
	ConfirmationTemplateID string    `json:"confirmation_template_id"`
}

const reminderSettingsColumns = `id::text,business_id::text,authorizer_id::text,enabled,lead_minutes,template_id::text,evaluated_at,version,
	confirmation_enabled,COALESCE(confirmation_template_id::text,'')`

func scanReminderSettings(row pgx.Row) (ReminderSettings, error) {
	var settings ReminderSettings
	err := row.Scan(&settings.ID, &settings.BusinessID, &settings.AuthorizerID, &settings.Enabled, &settings.LeadMinutes, &settings.TemplateID,
		&settings.EvaluatedAt, &settings.Version, &settings.ConfirmationEnabled, &settings.ConfirmationTemplateID)
	settings.EvaluatedAt = settings.EvaluatedAt.UTC()
	return settings, err
}

func (s *Service) GetReminderSettings(ctx context.Context, actorID, businessID string) (ReminderSettings, error) {
	var result ReminderSettings
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = scanReminderSettings(tx.QueryRow(ctx, "SELECT "+reminderSettingsColumns+" FROM reminder_settings WHERE business_id=$1", businessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRemindersNotConfigured
		}
		return err
	})
	return result, err
}

func (s *Service) PutReminderSettings(ctx context.Context, actorID, requestID, businessID string, input ReminderInput) (ReminderSettings, error) {
	if input.ExpectedVersion == nil || *input.ExpectedVersion < 0 || input.LeadMinutes <= 0 || !httpapi.ValidID(input.TemplateID) ||
		(input.ConfirmationTemplateID != "" && !httpapi.ValidID(input.ConfirmationTemplateID)) ||
		(input.ConfirmationEnabled && input.ConfirmationTemplateID == "") {
		return ReminderSettings{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ReminderSettings{}, fmt.Errorf("reminder clock is not configured")
	}
	var settings ReminderSettings
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		// Quem configura é decidido na rota (só a organizadora de agendas); aqui basta o vínculo ativo.
		if err := business.RequireAccess(ctx, tx, actorID, businessID); err != nil {
			return nil, err
		}
		if _, err := loadPurposeTemplateState(ctx, tx, businessID, input.TemplateID, Reminder, input.Enabled); err != nil {
			return nil, err
		}
		if input.ConfirmationTemplateID != "" {
			if _, err := loadPurposeTemplateState(ctx, tx, businessID, input.ConfirmationTemplateID, Reminder, input.ConfirmationEnabled); err != nil {
				return nil, err
			}
		}
		current, err := scanReminderSettings(tx.QueryRow(ctx, "SELECT "+reminderSettingsColumns+" FROM reminder_settings WHERE business_id=$1 FOR UPDATE", businessID))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		now := s.Clock.Now().UTC().Truncate(time.Microsecond)
		var previous *int64
		if errors.Is(err, pgx.ErrNoRows) {
			if *input.ExpectedVersion != 0 {
				return nil, ErrVersionConflict
			}
			result, err := tx.Exec(ctx, `INSERT INTO reminder_settings(id,business_id,authorizer_id,enabled,lead_minutes,template_id,evaluated_at,
				confirmation_enabled,confirmation_template_id)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid) ON CONFLICT(business_id) DO NOTHING`, httpapi.NewID(), businessID, actorID, input.Enabled,
				input.LeadMinutes, input.TemplateID, now, input.ConfirmationEnabled, input.ConfirmationTemplateID)
			if err != nil {
				return nil, err
			}
			if result.RowsAffected() != 1 {
				return nil, ErrVersionConflict
			}
		} else {
			if current.Version != *input.ExpectedVersion {
				return nil, ErrVersionConflict
			}
			previous = &current.Version
			if _, err := tx.Exec(ctx, `UPDATE reminder_settings SET authorizer_id=$2,enabled=$3,lead_minutes=$4,template_id=$5,evaluated_at=$6,
				confirmation_enabled=$7,confirmation_template_id=NULLIF($8,'')::uuid,version=version+1
				WHERE business_id=$1`, businessID, actorID, input.Enabled, input.LeadMinutes, input.TemplateID, now,
				input.ConfirmationEnabled, input.ConfirmationTemplateID); err != nil {
				return nil, err
			}
		}
		settings, err = scanReminderSettings(tx.QueryRow(ctx, "SELECT "+reminderSettingsColumns+" FROM reminder_settings WHERE business_id=$1", businessID))
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE jobs SET status='canceled',cancel_requested=true,reason='configuration_changed',updated_at=clock_timestamp()
			WHERE business_id=$1 AND kind='reminder_settings_scan' AND resource_id=$2 AND status IN ('pending','running') AND prepared_attempt_id IS NULL`, businessID, settings.ID); err != nil {
			return nil, err
		}
		if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "reminder_settings_scan",
			DedupeKey: "reminder_settings:" + settings.ID + ":" + strconv.FormatInt(settings.Version, 10), ResourceID: settings.ID, ResourceVersion: settings.Version, RunAfter: now, MaxAttempts: 5}); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: actorID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "reminder_settings",
			ResourceID: settings.ID, Action: "reminder_settings.updated", PreviousVersion: previous, Version: &settings.Version, RequestID: requestID}}, nil
	})
	return settings, err
}

type reminderAppointment struct {
	ID, ClientID, ProfessionalID, Status string
	Start                                time.Time
	Revision                             int64
}

const reminderAppointmentColumns = `id::text,client_id::text,professional_id::text,status,start_at,schedule_revision`

func scanReminderAppointment(row pgx.Row) (reminderAppointment, error) {
	var appointment reminderAppointment
	err := row.Scan(&appointment.ID, &appointment.ClientID, &appointment.ProfessionalID, &appointment.Status, &appointment.Start, &appointment.Revision)
	appointment.Start = appointment.Start.UTC()
	return appointment, err
}

type ReminderPlanResult struct {
	Selected int
	Queued   int
	Skipped  int
	Done     bool
	Reason   string
}

func (s *Service) ProcessReminderPlanning(ctx context.Context, claim jobs.Job, limit int) (ReminderPlanResult, error) {
	if (claim.Kind != "reminder_plan" && claim.Kind != "reminder_settings_scan") || !httpapi.ValidID(claim.ID) ||
		!httpapi.ValidID(claim.BusinessID) || !httpapi.ValidID(claim.ClaimToken) || limit < 1 || limit > 100 {
		return ReminderPlanResult{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ReminderPlanResult{}, fmt.Errorf("reminder clock is not configured")
	}
	now := s.Clock.Now().UTC().Truncate(time.Microsecond)
	var result ReminderPlanResult
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		var resourceID, cursorID string
		var resourceVersion int64
		var evaluatedAt, changedAt time.Time
		err := tx.QueryRow(ctx, `SELECT resource_id::text,resource_version,run_after,COALESCE(cursor_id::text,'') FROM jobs
			WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND kind=$4 AND status='running' AND NOT cancel_requested AND claim_until>$5`,
			claim.BusinessID, claim.ID, claim.ClaimToken, claim.Kind, now).Scan(&resourceID, &resourceVersion, &evaluatedAt, &cursorID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, jobs.ErrClaimLost
		}
		if err != nil {
			return nil, err
		}
		initial, err := scanReminderSettings(tx.QueryRow(ctx, "SELECT "+reminderSettingsColumns+" FROM reminder_settings WHERE business_id=$1", claim.BusinessID))
		if errors.Is(err, pgx.ErrNoRows) {
			result.Done, result.Reason = true, "reminders_not_configured"
			if err := jobs.Progress(ctx, tx, claim, result.Reason, "", now); err != nil {
				return nil, err
			}
			if err := jobs.Complete(ctx, tx, claim, now); err != nil {
				return nil, err
			}
			return []store.AuditEvent{{Origin: store.OriginWorker, BusinessID: claim.BusinessID, ResourceType: "job", ResourceID: claim.ID, Action: "reminder.not_configured"}}, nil
		}
		if err != nil {
			return nil, err
		}
		if err := business.RequireAccess(ctx, tx, initial.AuthorizerID, claim.BusinessID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "SELECT id FROM whatsapp_channels WHERE business_id=$1 FOR SHARE", claim.BusinessID); err != nil {
			return nil, err
		}
		settings, err := scanReminderSettings(tx.QueryRow(ctx, "SELECT "+reminderSettingsColumns+" FROM reminder_settings WHERE business_id=$1 FOR SHARE", claim.BusinessID))
		if err != nil {
			return nil, err
		}
		if settings.AuthorizerID != initial.AuthorizerID {
			return nil, ErrAutomationChanged
		}
		appointments := []reminderAppointment{}
		if claim.Kind == "reminder_settings_scan" {
			if settings.ID != resourceID || settings.Version != resourceVersion {
				return nil, ErrAutomationChanged
			}
			evaluatedAt = settings.EvaluatedAt
			rows, err := tx.Query(ctx, "SELECT "+reminderAppointmentColumns+` FROM appointments WHERE business_id=$1 AND start_at>$2
				AND (NULLIF($3,'')::uuid IS NULL OR id>NULLIF($3,'')::uuid) ORDER BY id LIMIT $4`, claim.BusinessID, settings.EvaluatedAt, cursorID, limit+1)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				appointment, err := scanReminderAppointment(rows)
				if err != nil {
					rows.Close()
					return nil, err
				}
				appointments = append(appointments, appointment)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
			result.Done = len(appointments) <= limit
			if !result.Done {
				appointments = appointments[:limit]
			}
		} else {
			if err := tx.QueryRow(ctx, `SELECT evaluated_at FROM reminder_evaluations WHERE business_id=$1 AND appointment_id=$2 AND schedule_revision=$3`,
				claim.BusinessID, resourceID, resourceVersion).Scan(&evaluatedAt); err != nil {
				return nil, err
			}
			changedAt = evaluatedAt.UTC()
			if settings.EvaluatedAt.After(evaluatedAt) {
				evaluatedAt = settings.EvaluatedAt
			}
			appointment, err := scanReminderAppointment(tx.QueryRow(ctx, "SELECT "+reminderAppointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2", claim.BusinessID, resourceID))
			if err != nil {
				return nil, err
			}
			if appointment.Revision == resourceVersion {
				appointments = append(appointments, appointment)
			} else {
				result.Reason = "appointment_changed"
			}
			result.Done = true
		}
		professionals, clients := make([]string, len(appointments)), make([]string, len(appointments))
		for index, appointment := range appointments {
			professionals[index], clients[index] = appointment.ProfessionalID, appointment.ClientID
		}
		if len(appointments) > 0 {
			if err := locking.Professionals(ctx, tx, claim.BusinessID, professionals...); err != nil {
				return nil, err
			}
			if err := locking.Clients(ctx, tx, claim.BusinessID, clients...); err != nil {
				return nil, err
			}
		}
		for index, prior := range appointments {
			current, err := scanReminderAppointment(tx.QueryRow(ctx, "SELECT "+reminderAppointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2 FOR UPDATE", claim.BusinessID, prior.ID))
			if err != nil {
				return nil, err
			}
			if current.ProfessionalID != prior.ProfessionalID || current.ClientID != prior.ClientID || current.Revision != prior.Revision {
				return nil, ErrVersionConflict
			}
			appointments[index] = current
		}
		for _, appointment := range appointments {
			result.Selected++
			cursorID = appointment.ID
			queued, skipped, err := planReminder(ctx, tx, settings, appointment, evaluatedAt, now)
			if err != nil {
				return nil, err
			}
			// Confirmação: só para a mudança deste job (nunca na varredura de configuração,
			// para não disparar mensagens para agendamentos antigos ao ligar a opção).
			if claim.Kind == "reminder_plan" {
				if err := planConfirmation(ctx, tx, settings, appointment, changedAt, now); err != nil {
					return nil, err
				}
			}
			if queued {
				result.Queued++
			}
			if skipped {
				result.Skipped++
			}
		}
		if err := jobs.Progress(ctx, tx, claim, "planned", cursorID, now); err != nil {
			return nil, err
		}
		if result.Done {
			if err := jobs.Complete(ctx, tx, claim, now); err != nil {
				return nil, err
			}
		}
		return []store.AuditEvent{{ActorID: settings.AuthorizerID, Origin: store.OriginWorker, BusinessID: claim.BusinessID,
			ResourceType: "job", ResourceID: claim.ID, Action: "reminder.plan_advanced"}}, nil
	})
	return result, err
}

func planReminder(ctx context.Context, tx pgx.Tx, settings ReminderSettings, appointment reminderAppointment, evaluatedAt, now time.Time) (bool, bool, error) {
	intent, err := insertMessageIntent(ctx, tx, settings.BusinessID, IntentInput{ClientID: appointment.ClientID, Kind: AppointmentReminder,
		AppointmentID: appointment.ID, ScheduleRevision: appointment.Revision, AuthorizerID: settings.AuthorizerID, ConfigurationVersion: settings.Version, TemplateID: settings.TemplateID})
	if err != nil {
		return false, false, err
	}
	intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE id=$1 FOR UPDATE", intent.ID))
	if err != nil {
		return false, false, err
	}
	blocked, err := hasBlockingAttempt(ctx, tx, intent.ID)
	if err != nil {
		return false, false, err
	}
	if blocked {
		return false, false, nil
	}
	due := reminderDue(appointment.Start, settings.LeadMinutes)
	reason := ""
	switch {
	case appointment.Status != "scheduled" && appointment.Status != "confirmed":
		reason = "appointment_terminal"
	case !appointment.Start.After(now):
		reason = "appointment_started"
	case !settings.Enabled:
		reason = "reminders_disabled"
	case due.Before(evaluatedAt):
		reason = "reminder_too_late"
	}

	status := "pending"
	if reason != "" {
		status = "skipped"
	}
	var oldReason string
	if err := tx.QueryRow(ctx, "SELECT reason FROM message_intents WHERE id=$1", intent.ID).Scan(&oldReason); err != nil {
		return false, false, err
	}
	if intent.ConfigurationVersion != settings.Version || intent.AuthorizerID != settings.AuthorizerID || intent.TemplateID != settings.TemplateID || intent.Status != status || oldReason != reason {
		if err := jobs.Cancel(ctx, tx, settings.BusinessID, "message:"+intent.ID+":"+strconv.FormatInt(intent.Version, 10)); err != nil {
			return false, false, err
		}
		if _, err := tx.Exec(ctx, `UPDATE message_intents SET authorizer_id=$2,configuration_version=$3,template_id=$4,status=$5,reason=$6,version=version+1 WHERE id=$1`,
			intent.ID, settings.AuthorizerID, settings.Version, settings.TemplateID, status, reason); err != nil {
			return false, false, err
		}
		intent.Version++
	}
	if reason != "" {
		return false, true, nil
	}
	notBefore, err := retryNotBefore(ctx, tx, intent.ID)
	if err != nil {
		return false, false, err
	}
	if notBefore != nil && due.Before(*notBefore) {
		due = *notBefore
	}
	_, queued, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: settings.BusinessID, Kind: "message_dispatch",
		DedupeKey: "message:" + intent.ID + ":" + strconv.FormatInt(intent.Version, 10), ResourceID: intent.ID, ResourceVersion: intent.Version, RunAfter: due, MaxAttempts: 5})
	return queued, false, err
}

func reminderDue(start time.Time, minutes int32) time.Time {
	return start.UTC().AddDate(0, 0, -int(minutes/1440)).Add(-time.Duration(minutes%1440) * time.Minute)
}

// ConfirmationWindow: depois disso a confirmação de uma mudança antiga perde o sentido.
const ConfirmationWindow = 6 * time.Hour

// planConfirmation agenda o envio imediato da confirmação de um agendamento
// criado ou remarcado, se a dona ligou a opção antes dessa mudança.
func planConfirmation(ctx context.Context, tx pgx.Tx, settings ReminderSettings, appointment reminderAppointment, changedAt, now time.Time) error {
	reason := ""
	switch {
	case !settings.ConfirmationEnabled || settings.ConfirmationTemplateID == "":
		reason = "confirmations_disabled"
	case appointment.Status != "scheduled" && appointment.Status != "confirmed":
		reason = "appointment_terminal"
	case !appointment.Start.After(now):
		reason = "appointment_started"
	case changedAt.Before(settings.EvaluatedAt):
		reason = "confirmation_before_enabled"
	case now.Sub(changedAt) > ConfirmationWindow:
		reason = "confirmation_too_late"
	}
	if reason == "confirmations_disabled" || reason == "confirmation_before_enabled" {
		// Sem registro: a opção estava desligada quando o horário mudou.
		return nil
	}
	intent, err := insertMessageIntent(ctx, tx, settings.BusinessID, IntentInput{ClientID: appointment.ClientID, Kind: AppointmentConfirmation,
		AppointmentID: appointment.ID, ScheduleRevision: appointment.Revision, AuthorizerID: settings.AuthorizerID,
		ConfigurationVersion: settings.Version, TemplateID: settings.ConfirmationTemplateID})
	if err != nil {
		return err
	}
	intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE id=$1 FOR UPDATE", intent.ID))
	if err != nil {
		return err
	}
	if blocked, err := hasBlockingAttempt(ctx, tx, intent.ID); err != nil || blocked {
		return err
	}
	if intent.Status != "pending" {
		return nil
	}
	if reason != "" {
		if err := jobs.Cancel(ctx, tx, settings.BusinessID, "message:"+intent.ID+":"+strconv.FormatInt(intent.Version, 10)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE message_intents SET status='skipped',reason=$2,version=version+1 WHERE id=$1`, intent.ID, reason)
		return err
	}
	due := now
	notBefore, err := retryNotBefore(ctx, tx, intent.ID)
	if err != nil {
		return err
	}
	if notBefore != nil && due.Before(*notBefore) {
		due = *notBefore
	}
	_, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: settings.BusinessID, Kind: "message_dispatch",
		DedupeKey: "message:" + intent.ID + ":" + strconv.FormatInt(intent.Version, 10), ResourceID: intent.ID, ResourceVersion: intent.Version, RunAfter: due, MaxAttempts: 5})
	return err
}
