package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
)

var (
	ErrInvalidIdempotency  = errors.New("invalid idempotency scope, key or payload")
	ErrIdempotencyConflict = errors.New("idempotency key already used with a different payload")
	ErrInvalidResult       = errors.New("invalid successful command result")
	idempotencyKeyPattern  = regexp.MustCompile(`^[A-Za-z0-9._:-]{16,128}$`)
)

type CommandScope struct {
	AccountID  string
	BusinessID string
	Operation  string
}

type CommandResult struct {
	Status int
	Body   json.RawMessage
}

func (result CommandResult) validate() error {
	if result.Status < 200 || result.Status > 299 || len(result.Body) > int(httpapi.MaxBodyBytes) {
		return ErrInvalidResult
	}
	if result.Status == 204 {
		if len(result.Body) != 0 {
			return ErrInvalidResult
		}
	} else if !json.Valid(result.Body) {
		return ErrInvalidResult
	}
	return nil
}

// ExecuteIdempotent reauthorizes before both replay and execution. Callers pass
// a canonical JSON encoding of their validated command, never secret material.
func (s *Store) ExecuteIdempotent(
	ctx context.Context,
	scope CommandScope,
	key string,
	payload []byte,
	authorize func(pgx.Tx) error,
	command func(pgx.Tx) (CommandResult, []AuditEvent, error),
) (CommandResult, error) {
	if !httpapi.ValidID(scope.AccountID) || !httpapi.ValidID(scope.BusinessID) ||
		!auditName.MatchString(scope.Operation) || !idempotencyKeyPattern.MatchString(key) ||
		len(payload) > int(httpapi.MaxBodyBytes) || !json.Valid(payload) || authorize == nil || command == nil {
		return CommandResult{}, ErrInvalidIdempotency
	}
	bodyHash := sha256.Sum256(payload)
	lockHash := sha256.Sum256([]byte(scope.AccountID + "\x00" + scope.BusinessID + "\x00" + scope.Operation + "\x00" + key))
	var result CommandResult
	err := s.transact(ctx, func(tx pgx.Tx) error {
		if err := authorize(tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(binary.BigEndian.Uint64(lockHash[:8]))); err != nil {
			return err
		}
		var existingHash []byte
		err := tx.QueryRow(ctx, `SELECT body_hash,response_status,response_body FROM idempotency_records
			WHERE account_id=$1 AND business_id=$2 AND operation=$3 AND idempotency_key=$4`,
			scope.AccountID, scope.BusinessID, scope.Operation, key).Scan(&existingHash, &result.Status, &result.Body)
		if err == nil {
			if len(existingHash) != len(bodyHash) || string(existingHash) != string(bodyHash[:]) {
				return ErrIdempotencyConflict
			}
			return result.validate()
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var events []AuditEvent
		result, events, err = command(tx)
		if err != nil {
			return err
		}
		if err := result.validate(); err != nil {
			return err
		}
		if err := writeAuditEvents(ctx, tx, events); err != nil {
			return err
		}
		body := []byte(result.Body)
		if body == nil {
			body = []byte{}
		}
		_, err = tx.Exec(ctx, `INSERT INTO idempotency_records
			(account_id,business_id,operation,idempotency_key,body_hash,response_status,response_body)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, scope.AccountID, scope.BusinessID, scope.Operation,
			key, bodyHash[:], result.Status, body)
		return err
	})
	if err != nil {
		return CommandResult{}, err
	}
	return result, nil
}
