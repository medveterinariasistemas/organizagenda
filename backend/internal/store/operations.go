package store

import "context"

type OperationalSnapshot struct {
	JobsFailed, JobsUnknown, AttemptsUnknown, AttemptsFailed, AttemptsRejected int64
	LockWaiters, WebhookUnassociated, WebhookContradictory                     int64
}

// One statement gives consistent durable counts without loading identifiers or payloads.
func (s *Store) OperationalSnapshot(ctx context.Context) (OperationalSnapshot, error) {
	var result OperationalSnapshot
	err := s.Pool.QueryRow(ctx, `SELECT j.failed,j.unknown,a.unknown,a.failed,a.rejected,
		(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND usename=current_user AND wait_event_type='Lock'),
		w.unassociated,w.contradictory
		FROM (SELECT count(*) FILTER(WHERE status='failed') AS failed,count(*) FILTER(WHERE status='unknown') AS unknown FROM jobs) j
		CROSS JOIN (SELECT count(*) FILTER(WHERE state='unknown') AS unknown,count(*) FILTER(WHERE state='failed') AS failed,
			count(*) FILTER(WHERE state='rejected') AS rejected FROM message_attempts) a
		CROSS JOIN (SELECT count(*) FILTER(WHERE processing_state='unassociated') AS unassociated,
			count(*) FILTER(WHERE processing_state='contradictory') AS contradictory FROM webhook_events) w`).
		Scan(&result.JobsFailed, &result.JobsUnknown, &result.AttemptsUnknown, &result.AttemptsFailed, &result.AttemptsRejected,
			&result.LockWaiters, &result.WebhookUnassociated, &result.WebhookContradictory)
	if err != nil {
		return OperationalSnapshot{}, err
	}
	return result, nil
}
