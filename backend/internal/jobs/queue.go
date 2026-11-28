package jobs

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"organizagenda/internal/httpapi"
)

var (
	ErrInvalidInput   = errors.New("invalid job input")
	ErrClaimLost      = errors.New("job claim no longer belongs to this worker")
	ErrUnsafeRetry    = errors.New("job has a durable message attempt and cannot be retried automatically")
	ErrDedupeConflict = errors.New("job deduplication key belongs to a different resource")
	namePattern       = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)
	keyPattern        = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,255}$`)
)

type Input struct {
	BusinessID      string
	Kind            string
	DedupeKey       string
	ResourceID      string
	ResourceVersion int64
	RunAfter        time.Time
	MaxAttempts     int16
}

type Job struct {
	ID string
	Input
	Stage             string
	CursorID          string
	Status            string
	Reason            string
	CancelRequested   bool
	Attempts          int32
	LockedBy          string
	ClaimToken        string
	ClaimUntil        *time.Time
	PreparedAttemptID string
}

const columns = `id::text,business_id::text,kind,dedupe_key,resource_id::text,resource_version,run_after,max_attempts,
	stage,COALESCE(cursor_id::text,''),status,reason,cancel_requested,attempts,COALESCE(locked_by::text,''),
	COALESCE(claim_token::text,''),claim_until,COALESCE(prepared_attempt_id::text,'')`

func scan(row pgx.Row) (Job, error) {
	var job Job
	err := row.Scan(&job.ID, &job.BusinessID, &job.Kind, &job.DedupeKey, &job.ResourceID, &job.ResourceVersion, &job.RunAfter, &job.MaxAttempts,
		&job.Stage, &job.CursorID, &job.Status, &job.Reason, &job.CancelRequested, &job.Attempts, &job.LockedBy, &job.ClaimToken, &job.ClaimUntil, &job.PreparedAttemptID)
	job.RunAfter = job.RunAfter.UTC()
	if job.ClaimUntil != nil {
		*job.ClaimUntil = job.ClaimUntil.UTC()
	}
	return job, err
}

func validTime(value time.Time) bool {
	return !value.IsZero() && value.Year() >= 1 && value.Year() <= 9999
}

// Enqueue shares the caller's domain/audit transaction; its row is the durable outbox.
func Enqueue(ctx context.Context, tx pgx.Tx, input Input) (Job, bool, error) {
	if !httpapi.ValidID(input.BusinessID) || !httpapi.ValidID(input.ResourceID) || !namePattern.MatchString(input.Kind) ||
		!keyPattern.MatchString(input.DedupeKey) || input.ResourceVersion < 1 || !validTime(input.RunAfter) || input.MaxAttempts < 1 || input.MaxAttempts > 20 {
		return Job{}, false, ErrInvalidInput
	}
	result, err := tx.Exec(ctx, `INSERT INTO jobs(id,business_id,kind,dedupe_key,resource_id,resource_version,run_after,max_attempts)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (business_id,dedupe_key) DO NOTHING`, httpapi.NewID(), input.BusinessID, input.Kind,
		input.DedupeKey, input.ResourceID, input.ResourceVersion, input.RunAfter.UTC().Truncate(time.Microsecond), input.MaxAttempts)
	if err != nil {
		return Job{}, false, err
	}
	job, err := scan(tx.QueryRow(ctx, "SELECT "+columns+" FROM jobs WHERE business_id=$1 AND dedupe_key=$2", input.BusinessID, input.DedupeKey))
	if err != nil {
		return Job{}, false, err
	}
	if job.Kind != input.Kind || job.ResourceID != input.ResourceID || job.ResourceVersion != input.ResourceVersion {
		return Job{}, false, ErrDedupeConflict
	}
	return job, result.RowsAffected() == 1, nil
}

type Queue struct{ Pool *pgxpool.Pool }

func (queue *Queue) Claim(ctx context.Context, workerID string, kinds []string, now time.Time, lease time.Duration, limit int) ([]Job, error) {
	if !httpapi.ValidID(workerID) || len(kinds) < 1 || len(kinds) > 32 || !validTime(now) || lease < time.Second || lease > 5*time.Minute || limit < 1 || limit > 100 {
		return nil, ErrInvalidInput
	}
	for _, kind := range kinds {
		if !namePattern.MatchString(kind) {
			return nil, ErrInvalidInput
		}
	}
	now = now.UTC().Truncate(time.Microsecond)
	result := []Job{}
	err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `WITH exhausted AS (
			SELECT id FROM jobs WHERE prepared_attempt_id IS NULL AND kind=ANY($1::text[]) AND attempts>=max_attempts
			AND ((status='pending' AND run_after<=$2) OR (status='running' AND claim_until<=$2))
			ORDER BY run_after,id FOR UPDATE SKIP LOCKED LIMIT $3)
			UPDATE jobs SET status='failed',reason='retry_limit',updated_at=clock_timestamp()
			WHERE id IN (SELECT id FROM exhausted)`, kinds, now, limit); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `WITH candidates AS (
			SELECT id FROM jobs WHERE prepared_attempt_id IS NULL AND NOT cancel_requested AND kind=ANY($1::text[]) AND attempts<max_attempts
			AND ((status='pending' AND run_after<=$2) OR (status='running' AND claim_until<=$2))
			ORDER BY run_after,id FOR UPDATE SKIP LOCKED LIMIT $3)
			UPDATE jobs SET status='running',locked_by=$4,claim_token=gen_random_uuid(),claim_until=$5,attempts=attempts+1,
			updated_at=clock_timestamp() WHERE id IN (SELECT id FROM candidates) RETURNING `+columns, kinds, now, limit, workerID, now.Add(lease))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			job, err := scan(rows)
			if err != nil {
				return err
			}
			result = append(result, job)
		}
		return rows.Err()
	})
	return result, err
}

func validClaim(job Job) bool {
	return httpapi.ValidID(job.ID) && httpapi.ValidID(job.BusinessID) && httpapi.ValidID(job.ClaimToken)
}

func (queue *Queue) Renew(ctx context.Context, claim Job, now time.Time, lease time.Duration) error {
	if !validClaim(claim) || !validTime(now) || lease < time.Second || lease > 5*time.Minute {
		return ErrInvalidInput
	}
	result, err := queue.Pool.Exec(ctx, `UPDATE jobs SET claim_until=$4,updated_at=clock_timestamp()
		WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND status='running' AND NOT cancel_requested
		AND prepared_attempt_id IS NULL AND claim_until>$5`, claim.BusinessID, claim.ID, claim.ClaimToken, now.Add(lease), now)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrClaimLost
	}
	return nil
}

// AttachAttempt commits with message preparation and its client gate reservation.
func AttachAttempt(ctx context.Context, tx pgx.Tx, claim Job, attemptID string, now time.Time) error {
	if !validClaim(claim) || !httpapi.ValidID(attemptID) || !validTime(now) {
		return ErrInvalidInput
	}
	result, err := tx.Exec(ctx, `UPDATE jobs SET prepared_attempt_id=$4,updated_at=clock_timestamp()
		WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND status='running' AND NOT cancel_requested
		AND prepared_attempt_id IS NULL AND claim_until>$5
		AND EXISTS(SELECT 1 FROM message_attempts a WHERE a.id=$4 AND a.business_id=jobs.business_id AND a.intent_id=jobs.resource_id)`,
		claim.BusinessID, claim.ID, claim.ClaimToken, attemptID, now)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrClaimLost
	}
	return nil
}

func Progress(ctx context.Context, tx pgx.Tx, claim Job, stage, cursorID string, now time.Time) error {
	if !validClaim(claim) || !namePattern.MatchString(stage) || (cursorID != "" && !httpapi.ValidID(cursorID)) || !validTime(now) {
		return ErrInvalidInput
	}
	result, err := tx.Exec(ctx, `UPDATE jobs SET stage=$4,cursor_id=NULLIF($5,'')::uuid,updated_at=clock_timestamp()
		WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND status='running' AND NOT cancel_requested
		AND (claim_until>$6 OR prepared_attempt_id IS NOT NULL)`, claim.BusinessID, claim.ID, claim.ClaimToken, stage, cursorID, now)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrClaimLost
	}
	return nil
}

func Complete(ctx context.Context, tx pgx.Tx, claim Job, now time.Time) error {
	if !validClaim(claim) || !validTime(now) {
		return ErrInvalidInput
	}
	result, err := tx.Exec(ctx, `UPDATE jobs j SET status='done',updated_at=clock_timestamp()
		WHERE j.business_id=$1 AND j.id=$2 AND j.claim_token=$3 AND j.status='running'
		AND ((j.prepared_attempt_id IS NULL AND j.claim_until>$4 AND NOT j.cancel_requested)
		OR EXISTS(SELECT 1 FROM message_attempts a WHERE a.id=j.prepared_attempt_id
			AND a.state IN ('accepted','delivered','read','rejected','failed')))`, claim.BusinessID, claim.ID, claim.ClaimToken, now)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrClaimLost
	}
	return nil
}

func Retry(ctx context.Context, tx pgx.Tx, claim Job, now, next time.Time, reason string) error {
	if !validClaim(claim) || !validTime(now) || !validTime(next) || !next.After(now) || !namePattern.MatchString(reason) {
		return ErrInvalidInput
	}
	var attached bool
	err := tx.QueryRow(ctx, `SELECT prepared_attempt_id IS NOT NULL FROM jobs
		WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND status='running' FOR UPDATE`, claim.BusinessID, claim.ID, claim.ClaimToken).Scan(&attached)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrClaimLost
	}
	if err != nil {
		return err
	}
	if attached {
		return ErrUnsafeRetry
	}
	result, err := tx.Exec(ctx, `UPDATE jobs SET status=CASE WHEN attempts>=max_attempts THEN 'failed' ELSE 'pending' END,
		reason=$4,run_after=$5,claim_token=NULL,locked_by=NULL,claim_until=NULL,updated_at=clock_timestamp()
		WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND status='running' AND NOT cancel_requested AND claim_until>$6`,
		claim.BusinessID, claim.ID, claim.ClaimToken, reason, next.UTC().Truncate(time.Microsecond), now)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrClaimLost
	}
	return nil
}

// The caller authorizes cancellation and audits the domain operation.
func Cancel(ctx context.Context, tx pgx.Tx, businessID, dedupeKey string) error {
	if !httpapi.ValidID(businessID) || !keyPattern.MatchString(dedupeKey) {
		return ErrInvalidInput
	}
	_, err := tx.Exec(ctx, `UPDATE jobs SET cancel_requested=true,
		status=CASE WHEN prepared_attempt_id IS NULL THEN 'canceled' ELSE status END,updated_at=clock_timestamp()
		WHERE business_id=$1 AND dedupe_key=$2 AND status IN ('pending','running','unknown')`, businessID, dedupeKey)
	return err
}

// Candidates are hints only: reconciliation must acquire domain/gate/attempt locks
// in global order, then re-read the attempt before classifying it as unknown.
func (queue *Queue) OrphanCandidates(ctx context.Context, now time.Time, limit int) ([]Job, error) {
	if !validTime(now) || limit < 1 || limit > 100 {
		return nil, ErrInvalidInput
	}
	rows, err := queue.Pool.Query(ctx, "SELECT "+columns+` FROM jobs WHERE status='running' AND prepared_attempt_id IS NOT NULL
		AND claim_until<=$1 ORDER BY claim_until,id LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Job{}
	for rows.Next() {
		job, err := scan(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, job)
	}
	return result, rows.Err()
}
