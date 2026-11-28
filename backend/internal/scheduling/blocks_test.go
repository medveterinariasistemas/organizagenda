package scheduling

import (
	"context"
	"errors"
	"testing"
	"time"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
)

func TestDatedBlocksAreScopedVersionedAndPreserveActiveReservations(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB}
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Confirmed)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{ProfessionalID: fixture.Professional.ID, Start: start, End: start.Add(time.Hour)})
	var conflict *AvailabilityConflict
	if !errors.As(err, &conflict) || len(conflict.Appointments) != 1 || conflict.Appointments[0].ID != id {
		t.Fatalf("active appointment conflict was not returned: %v", err)
	}
	block, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{
		ProfessionalID: fixture.Professional.ID, Start: start.Add(30 * time.Minute), End: start.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	other, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{
		ProfessionalID: fixture.Professional.ID, Start: block.Start, End: block.End})
	if err != nil {
		t.Fatal(err)
	}
	if block.Start.Location() != time.UTC || block.End.Location() != time.UTC {
		t.Fatal("block response did not normalize instants to UTC")
	}
	for _, end := range []time.Time{block.Start, block.Start.Add(-time.Minute)} {
		if _, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID,
			BlockInput{ProfessionalID: fixture.Professional.ID, Start: block.Start, End: end}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("nonpositive block creation accepted: %v", err)
		}
		if _, err := service.UpdateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, block.ID,
			BlockUpdate{Start: block.Start, End: end, ExpectedVersion: block.Version}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("nonpositive block edit accepted: %v", err)
		}
		unchanged, err := service.GetBlock(ctx, fixture.Owner.ID, fixture.First.ID, block.ID)
		if err != nil || unchanged != block {
			t.Fatalf("invalid interval changed existing block: %v", err)
		}
	}
	_, err = service.UpdateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, block.ID, BlockUpdate{Start: start, End: block.End, ExpectedVersion: block.Version})
	if !errors.As(err, &conflict) {
		t.Fatalf("block edit overlapped confirmed reservation: %v", err)
	}
	unchanged, err := service.GetBlock(ctx, fixture.Owner.ID, fixture.First.ID, block.ID)
	if err != nil || unchanged.Version != block.Version || !unchanged.Start.Equal(block.Start) {
		t.Fatal("rejected block edit changed data")
	}
	updated, err := service.UpdateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, block.ID, BlockUpdate{Start: block.Start, End: block.End.Add(time.Hour), ExpectedVersion: block.Version})
	if err != nil || updated.Version != block.Version+1 {
		t.Fatalf("versioned block edit failed: %v", err)
	}
	if err := service.DeleteBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, block.ID, block.Version); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale block removal accepted: %v", err)
	}
	if err := service.DeleteBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, block.ID, updated.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetBlock(ctx, fixture.Owner.ID, fixture.First.ID, other.ID); err != nil {
		t.Fatal("removal deleted independent overlapping block")
	}
	if _, err := service.GetBlock(ctx, fixture.Owner.ID, fixture.Second.ID, other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign block exposed: %v", err)
	}
	if _, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{
		ProfessionalID: fixture.ForeignProfessional.ID, Start: start, End: start.Add(time.Hour)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign professional blocked: %v", err)
	}
	page, err := service.ListBlocks(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Professional.ID, httpapi.Page{Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != other.ID {
		t.Fatalf("scoped block listing failed: %v", err)
	}
	var status string
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT status FROM appointments WHERE id=$1", id).Scan(&status); err != nil || status != "confirmed" {
		t.Fatal("block operation changed an existing reservation")
	}
}

func TestBlockCreationWaitsForProfessionalLockBeforeInspectingReservations(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	tx, err := fixture.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := locking.Professionals(ctx, tx, fixture.First.ID, fixture.Professional.ID); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	id := httpapi.NewID()
	if _, err := tx.Exec(ctx, `INSERT INTO appointments
		(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at)
		VALUES($1,$2,$3,$4,$5,'Cliente','Profissional','Manicure',30,$6,$7)`,
		id, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, start.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := (&Service{DB: fixture.DB}).CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{ProfessionalID: fixture.Professional.ID, Start: start, End: start.Add(time.Hour)})
		done <- err
	}()
	awaitDatabaseBlock(t, ctx, tx, done)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var conflict *AvailabilityConflict
		if !errors.As(err, &conflict) || len(conflict.Appointments) != 1 || conflict.Appointments[0].ID != id {
			t.Fatalf("block did not revalidate after reservation commit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("block remained stuck after professional lock released")
	}
}

func TestPeriodsRejectReversalMissingTimesAndUnsupportedDatabasePrecision(t *testing.T) {
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	for _, period := range [][2]time.Time{{start, start}, {start, start.Add(-time.Minute)}, {time.Time{}, start}, {start, start.Add(time.Nanosecond)}} {
		if validPeriod(period[0], period[1]) {
			t.Fatal("invalid block period accepted")
		}
	}
}
