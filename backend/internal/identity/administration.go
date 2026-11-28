package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

func (s *Service) SetAccountActive(ctx context.Context, actorID, requestID, accountID string, active bool, expectedVersion int64) (Account, error) {
	if !httpapi.ValidID(accountID) || expectedVersion <= 0 {
		return Account{}, ErrInvalidInput
	}
	var account Account
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := LockAccounts(ctx, tx, actorID, accountID); err != nil {
			return nil, err
		}
		if err := RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		var err error
		account, err = scanAccount(tx.QueryRow(ctx, `UPDATE accounts SET active=$1,
			version=version+1,credential_version=credential_version+1
			WHERE id=$2 AND version=$3 RETURNING `+accountColumns, active, accountID, expectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "UPDATE sessions SET revoked_at=COALESCE(revoked_at,clock_timestamp()) WHERE account_id=$1", accountID); err != nil {
			return nil, err
		}
		event := accountEvent(actorID, requestID, account, "account.activation_changed")
		event.PreviousVersion = &expectedVersion
		return []store.AuditEvent{event}, nil
	})
	return account, err
}
