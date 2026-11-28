package scheduling

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

type Block struct {
	ID             string    `json:"id"`
	BusinessID     string    `json:"business_id"`
	ProfessionalID string    `json:"professional_id"`
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
	Version        int64     `json:"version"`
}

type BlockInput struct {
	ProfessionalID string    `json:"professional_id"`
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
}

type BlockUpdate struct {
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"`
	ExpectedVersion int64     `json:"expected_version"`
}

const blockColumns = `id::text,business_id::text,professional_id::text,start_at,end_at,version`

func scanBlock(row pgx.Row) (Block, error) {
	var block Block
	err := row.Scan(&block.ID, &block.BusinessID, &block.ProfessionalID, &block.Start, &block.End, &block.Version)
	block.Start, block.End = block.Start.UTC(), block.End.UTC()
	return block, err
}

func validPeriod(start, end time.Time) bool {
	return !start.IsZero() && !end.IsZero() && start.Before(end) && start.UTC().Year() >= 1 && end.UTC().Year() <= 9999 &&
		start.Nanosecond()%1000 == 0 && end.Nanosecond()%1000 == 0
}

func lockProfessional(ctx context.Context, tx pgx.Tx, businessID, professionalID string) error {
	err := locking.Professionals(ctx, tx, businessID, professionalID)
	if errors.Is(err, locking.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *Service) CreateBlock(ctx context.Context, accountID, requestID, businessID string, input BlockInput) (Block, error) {
	if !httpapi.ValidID(input.ProfessionalID) || !validPeriod(input.Start, input.End) {
		return Block{}, ErrInvalidInput
	}
	return s.writeBlock(ctx, accountID, requestID, businessID, "", input, 0)
}

func (s *Service) UpdateBlock(ctx context.Context, accountID, requestID, businessID, blockID string, input BlockUpdate) (Block, error) {
	if !httpapi.ValidID(blockID) || input.ExpectedVersion <= 0 || !validPeriod(input.Start, input.End) {
		return Block{}, ErrInvalidInput
	}
	return s.writeBlock(ctx, accountID, requestID, businessID, blockID, BlockInput{Start: input.Start, End: input.End}, input.ExpectedVersion)
}

func (s *Service) writeBlock(ctx context.Context, accountID, requestID, businessID, blockID string, input BlockInput, expectedVersion int64) (Block, error) {
	var result Block
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		if blockID != "" {
			err := tx.QueryRow(ctx, "SELECT professional_id::text FROM unavailability_blocks WHERE business_id=$1 AND id=$2", businessID, blockID).Scan(&input.ProfessionalID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			if err != nil {
				return nil, err
			}
		}
		if err := lockProfessional(ctx, tx, businessID, input.ProfessionalID); err != nil {
			return nil, err
		}
		if blockID != "" {
			current, err := scanBlock(tx.QueryRow(ctx, "SELECT "+blockColumns+" FROM unavailability_blocks WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, blockID))
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			if current.Version != expectedVersion {
				return nil, ErrVersionConflict
			}
		}
		rows, err := tx.Query(ctx, `SELECT id::text,start_at,end_at FROM appointments
			WHERE business_id=$1 AND professional_id=$2 AND status IN ('scheduled','confirmed')
			AND tstzrange(start_at,end_at,'[)') && tstzrange($3,$4,'[)') ORDER BY start_at,id`,
			businessID, input.ProfessionalID, input.Start, input.End)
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
		action := "availability.block_created"
		if blockID == "" {
			result, err = scanBlock(tx.QueryRow(ctx, `INSERT INTO unavailability_blocks(id,business_id,professional_id,start_at,end_at)
				VALUES($1,$2,$3,$4,$5) RETURNING `+blockColumns, httpapi.NewID(), businessID, input.ProfessionalID, input.Start, input.End))
		} else {
			action = "availability.block_updated"
			result, err = scanBlock(tx.QueryRow(ctx, `UPDATE unavailability_blocks SET start_at=$1,end_at=$2,version=version+1
				WHERE business_id=$3 AND id=$4 RETURNING `+blockColumns, input.Start, input.End, businessID, blockID))
		}
		if err != nil {
			return nil, err
		}
		event := store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID,
			ResourceID: result.ID, ResourceType: "unavailability_block", Action: action, Version: &result.Version, RequestID: requestID}
		if expectedVersion > 0 {
			event.PreviousVersion = &expectedVersion
		}
		return []store.AuditEvent{event}, nil
	})
	if err != nil {
		return Block{}, err
	}
	return result, nil
}

func (s *Service) DeleteBlock(ctx context.Context, accountID, requestID, businessID, blockID string, expectedVersion int64) error {
	if !httpapi.ValidID(blockID) || expectedVersion <= 0 {
		return ErrInvalidInput
	}
	return s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var professionalID string
		err := tx.QueryRow(ctx, "SELECT professional_id::text FROM unavailability_blocks WHERE business_id=$1 AND id=$2", businessID, blockID).Scan(&professionalID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if err := lockProfessional(ctx, tx, businessID, professionalID); err != nil {
			return nil, err
		}
		result, err := tx.Exec(ctx, "DELETE FROM unavailability_blocks WHERE business_id=$1 AND id=$2 AND version=$3", businessID, blockID, expectedVersion)
		if err != nil {
			return nil, err
		}
		if result.RowsAffected() == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM unavailability_blocks WHERE business_id=$1 AND id=$2)", businessID, blockID).Scan(&exists); err != nil {
				return nil, err
			}
			if !exists {
				return nil, ErrNotFound
			}
			return nil, ErrVersionConflict
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID,
			ResourceID: blockID, ResourceType: "unavailability_block", Action: "availability.block_deleted",
			PreviousVersion: &expectedVersion, RequestID: requestID}}, nil
	})
}

func (s *Service) GetBlock(ctx context.Context, accountID, businessID, blockID string) (Block, error) {
	if !httpapi.ValidID(blockID) {
		return Block{}, ErrNotFound
	}
	var result Block
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = scanBlock(tx.QueryRow(ctx, "SELECT "+blockColumns+" FROM unavailability_blocks WHERE business_id=$1 AND id=$2", businessID, blockID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Block{}, err
	}
	return result, nil
}

func (s *Service) ListBlocks(ctx context.Context, accountID, businessID, professionalID string, page httpapi.Page) (httpapi.PageResult[Block], error) {
	if !httpapi.ValidID(professionalID) || page.Limit < 1 || page.Limit > 100 || (page.AfterID != "" && !httpapi.ValidID(page.AfterID)) {
		return httpapi.PageResult[Block]{}, ErrInvalidInput
	}
	result := httpapi.PageResult[Block]{Items: []Block{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM professionals WHERE business_id=$1 AND id=$2)", businessID, professionalID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		rows, err := tx.Query(ctx, "SELECT "+blockColumns+` FROM unavailability_blocks WHERE business_id=$1 AND professional_id=$2
			AND (NULLIF($3,'')::uuid IS NULL OR id>NULLIF($3,'')::uuid) ORDER BY id LIMIT $4`,
			businessID, professionalID, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Block, error) { return scanBlock(row) })
		if err != nil {
			return err
		}
		if len(items) > page.Limit {
			items = items[:page.Limit]
			result.NextCursor = httpapi.Cursor(items[len(items)-1].ID)
		}
		if items != nil {
			result.Items = items
		}
		return nil
	})
	if err != nil {
		return httpapi.PageResult[Block]{}, err
	}
	return result, nil
}
