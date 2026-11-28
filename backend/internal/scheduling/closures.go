package scheduling

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

// Closure é um fechamento do negócio inteiro (feriado, recesso): nenhuma
// profissional atende no período, inclusive pelo link público.
type Closure struct {
	ID         string    `json:"id"`
	BusinessID string    `json:"business_id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Reason     string    `json:"reason"`
	Version    int64     `json:"version"`
}

type ClosureInput struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Reason string    `json:"reason"`
}

// MaxClosureDays evita fechamentos acidentais de anos inteiros.
const MaxClosureDays = 92

const closureColumns = `id::text,business_id::text,start_at,end_at,reason,version`

func scanClosure(row pgx.Row) (Closure, error) {
	var item Closure
	err := row.Scan(&item.ID, &item.BusinessID, &item.Start, &item.End, &item.Reason, &item.Version)
	item.Start, item.End = item.Start.UTC(), item.End.UTC()
	return item, err
}

// lockTeam trava todas as profissionais do negócio (mesma ordem das reservas),
// para que nenhuma reserva entre no período enquanto o fechamento é gravado.
func lockTeam(ctx context.Context, tx pgx.Tx, businessID string) error {
	rows, err := tx.Query(ctx, "SELECT id::text FROM professionals WHERE business_id=$1 ORDER BY id", businessID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return err
	}
	if err := locking.Professionals(ctx, tx, businessID, ids...); err != nil && !errors.Is(err, locking.ErrNotFound) {
		return err
	}
	return nil
}

func (s *Service) CreateClosure(ctx context.Context, accountID, requestID, businessID string, input ClosureInput) (Closure, error) {
	input.Reason = strings.TrimSpace(input.Reason)
	if !validPeriod(input.Start, input.End) || input.End.Sub(input.Start) > MaxClosureDays*24*time.Hour ||
		len([]rune(input.Reason)) > 120 || strings.ContainsAny(input.Reason, "\r\n\t") {
		return Closure{}, ErrInvalidInput
	}
	var result Closure
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		if err := lockTeam(ctx, tx, businessID); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `SELECT id::text,start_at,end_at FROM appointments
			WHERE business_id=$1 AND status IN ('scheduled','confirmed')
			AND tstzrange(start_at,end_at,'[)') && tstzrange($2,$3,'[)') ORDER BY start_at,id LIMIT 50`,
			businessID, input.Start, input.End)
		if err != nil {
			return nil, err
		}
		conflicts, err := pgx.CollectRows(rows, scanAppointmentConflict)
		if err != nil {
			return nil, err
		}
		if len(conflicts) > 0 {
			return nil, &AvailabilityConflict{Appointments: conflicts}
		}
		result, err = scanClosure(tx.QueryRow(ctx, `INSERT INTO business_closures(id,business_id,start_at,end_at,reason,created_by)
			VALUES($1,$2,$3,$4,$5,$6) RETURNING `+closureColumns, httpapi.NewID(), businessID, input.Start, input.End, input.Reason, accountID))
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: result.ID,
			ResourceType: "business_closure", Action: "availability.closure_created", Version: &result.Version, RequestID: requestID}}, nil
	})
	return result, err
}

func (s *Service) DeleteClosure(ctx context.Context, accountID, requestID, businessID, closureID string, expectedVersion int64) error {
	if !httpapi.ValidID(closureID) || expectedVersion <= 0 {
		return ErrInvalidInput
	}
	return s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var version int64
		err := tx.QueryRow(ctx, "SELECT version FROM business_closures WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, closureID).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if version != expectedVersion {
			return nil, ErrVersionConflict
		}
		if _, err := tx.Exec(ctx, "DELETE FROM business_closures WHERE business_id=$1 AND id=$2", businessID, closureID); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: closureID,
			ResourceType: "business_closure", Action: "availability.closure_deleted", PreviousVersion: &expectedVersion, RequestID: requestID}}, nil
	})
}

// ListClosures devolve os fechamentos que ainda não terminaram (até 100), do mais próximo ao mais distante.
func (s *Service) ListClosures(ctx context.Context, accountID, businessID string) ([]Closure, error) {
	result := []Closure{}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+closureColumns+" FROM business_closures WHERE business_id=$1 AND end_at>$2 ORDER BY start_at,id LIMIT 100",
			businessID, s.Clock.Now().UTC())
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Closure, error) { return scanClosure(row) })
		if err != nil {
			return err
		}
		if items != nil {
			result = items
		}
		return nil
	})
	return result, err
}
