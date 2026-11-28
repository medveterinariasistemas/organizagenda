package scheduling

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/jobs"
)

func appointmentReminderOutbox(ctx context.Context, tx pgx.Tx, current, prior Appointment, now time.Time) error {
	if prior.ID != "" && prior.ScheduleRevision != current.ScheduleRevision {
		if err := jobs.Cancel(ctx, tx, current.BusinessID, "reminder_plan:"+current.ID+":"+strconv.FormatInt(prior.ScheduleRevision, 10)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `WITH invalidated AS (
		UPDATE message_intents i SET status='skipped',reason=CASE WHEN i.schedule_revision<>$3 THEN 'appointment_changed' ELSE 'appointment_terminal' END,
			version=version+1
		WHERE i.business_id=$1 AND i.appointment_id=$2 AND i.kind IN ('reminder','confirmation') AND i.status='pending'
		AND (i.schedule_revision<>$3 OR $4 NOT IN ('scheduled','confirmed'))
		AND NOT EXISTS(SELECT 1 FROM message_attempts a WHERE a.intent_id=i.id)
		RETURNING i.id)
		UPDATE jobs SET status='canceled',cancel_requested=true,reason='appointment_changed',updated_at=clock_timestamp()
		WHERE business_id=$1 AND kind='message_dispatch' AND resource_id IN (SELECT id FROM invalidated)
		AND prepared_attempt_id IS NULL AND status IN ('pending','running')`,
		current.BusinessID, current.ID, current.ScheduleRevision, current.Status); err != nil {
		return err
	}
	if current.Status != Scheduled && current.Status != Confirmed {
		return jobs.Cancel(ctx, tx, current.BusinessID, "reminder_plan:"+current.ID+":"+strconv.FormatInt(current.ScheduleRevision, 10))
	}
	if prior.ID != "" && prior.ScheduleRevision == current.ScheduleRevision {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO reminder_evaluations(business_id,appointment_id,schedule_revision,evaluated_at)
		VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, current.BusinessID, current.ID, current.ScheduleRevision, now.UTC().Truncate(time.Microsecond)); err != nil {
		return err
	}
	_, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: current.BusinessID, Kind: "reminder_plan",
		DedupeKey:  "reminder_plan:" + current.ID + ":" + strconv.FormatInt(current.ScheduleRevision, 10),
		ResourceID: current.ID, ResourceVersion: current.ScheduleRevision, RunAfter: now, MaxAttempts: 5})
	return err
}
