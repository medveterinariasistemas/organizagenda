package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
)

func TestCRMSeparatesNoHistoryAndUsesExactElapsedDaysAndStableCompletedVisits(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	asOf := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	now := clock.NewFake(asOf)
	clients := &crm.Service{DB: fixture.DB, Clock: now}
	schedule := &Service{DB: fixture.DB, Clock: now}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE businesses SET timezone='America/New_York' WHERE id=$1", fixture.First.ID); err != nil {
		t.Fatal(err)
	}
	recent, err := clients.CreateClient(ctx, fixture.Owner.ID, "", fixture.First.ID, crm.ClientInput{Name: "Retorno recente"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := clients.CreateClient(ctx, fixture.Owner.ID, "", fixture.First.ID, crm.ClientInput{Name: "Sem retorno ha muito tempo"})
	if err != nil {
		t.Fatal(err)
	}
	boundary := asOf.Add(-7 * 24 * time.Hour)
	lastID := ""
	for _, input := range []struct {
		client, professional string
		start                time.Time
	}{
		{fixture.Client.ID, fixture.Professional.ID, boundary},
		{recent.ID, fixture.Professional.ID, boundary.Add(time.Microsecond)},
		{old.ID, fixture.Professional.ID, asOf.Add(-30 * 24 * time.Hour)},
		{fixture.Client.ID, fixture.Other.ID, boundary},
	} {
		id, err := fixture.insert(ctx, fixture.First.ID, input.professional, input.client, fixture.Service.ID, input.start, Scheduled)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := schedule.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: Completed, ExpectedVersion: 1}); err != nil {
			t.Fatal(err)
		}
		if input.client == fixture.Client.ID && id > lastID {
			lastID = id
		}
	}
	now.Advance(time.Hour)
	backdated, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, asOf.Add(-60*24*time.Hour), Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schedule.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, backdated, rand.Text(), OutcomeInput{Status: Completed, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	now.Set(asOf)
	if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.OtherClient.ID, fixture.Service.ID, asOf.Add(-90*24*time.Hour), NoShow); err != nil {
		t.Fatal(err)
	}
	relationship, err := clients.GetRelationship(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID)
	if err != nil || relationship.Timezone != "America/New_York" || !relationship.HasCompletedAttendance ||
		relationship.LastVisit == nil || !relationship.LastVisit.Equal(boundary) || relationship.LastAppointmentID == nil || *relationship.LastAppointmentID != lastID {
		t.Fatalf("last visit used completion click time or unstable tie: %+v, %v", relationship, err)
	}
	if relationship.CompletedCount != 3 || relationship.FirstVisit == nil || !relationship.FirstVisit.Equal(asOf.Add(-60*24*time.Hour)) ||
		relationship.TopServiceName == nil || *relationship.TopServiceName != fixture.Service.Name {
		t.Fatalf("relationship summary must count completed visits, first visit and top service: %+v", relationship)
	}
	none, err := clients.GetRelationship(ctx, fixture.Owner.ID, fixture.First.ID, fixture.OtherClient.ID)
	if err != nil || none.HasCompletedAttendance || none.LastVisit != nil || none.LastAppointmentID != nil ||
		none.CompletedCount != 0 || none.FirstVisit != nil || none.TopServiceName != nil {
		t.Fatal("no-show treated as completed history")
	}
	directory, err := clients.ListClientDirectory(ctx, fixture.Owner.ID, fixture.First.ID, httpapi.Page{Limit: 100}, "")
	if err != nil {
		t.Fatal(err)
	}
	visited := 0
	for _, item := range directory.Items {
		switch item.ID {
		case fixture.Client.ID:
			visited++
			if item.LastVisit == nil || !item.LastVisit.Equal(boundary) {
				t.Fatalf("directory last visit must use the latest completed start: %+v", item)
			}
		case fixture.OtherClient.ID:
			visited++
			if item.LastVisit != nil {
				t.Fatal("directory treated a no-show as a visit")
			}
		}
	}
	if visited != 2 {
		t.Fatalf("directory omitted clients: %d", visited)
	}
	query := crm.SegmentQuery{Page: httpapi.Page{Limit: 25}, InactiveDays: new(int32(7))}
	inactive, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || len(inactive.Items) != 2 || !inactive.AsOf.Equal(asOf) {
		t.Fatalf("elapsed-day boundary failed: %+v, %v", inactive, err)
	}
	for _, item := range inactive.Items {
		if !item.HasCompletedAttendance || (item.ID != fixture.Client.ID && item.ID != old.ID) {
			t.Fatal("recent/no-history/foreign client entered inactivity segment")
		}
	}
	query.InactiveDays = new(int32(math.MaxInt32))
	empty, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("large inactivity threshold overflowed: %v", err)
	}
	query.InactiveDays = nil
	query.History = "none"
	noHistory, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || len(noHistory.Items) != 1 || noHistory.Items[0].ID != fixture.OtherClient.ID {
		t.Fatalf("no-history group not separate: %v", err)
	}
	query.History = "completed"
	if _, err := (&catalog.Service{DB: fixture.DB}).UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID,
		catalog.ServiceUpdate{Active: new(false), ExpectedVersion: fixture.Service.Version}); err != nil {
		t.Fatal(err)
	}
	query.ServiceID = fixture.Service.ID
	consumed, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || len(consumed.Items) != 3 {
		t.Fatalf("deactivated historical service filter lost completed clients: %v", err)
	}
	query.ServiceID = fixture.ForeignService.ID
	if _, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("foreign service selected in segment: %v", err)
	}
	if _, err := clients.GetRelationship(ctx, fixture.Owner.ID, fixture.First.ID, fixture.ForeignClient.ID); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("foreign relationship exposed: %v", err)
	}
	query = crm.SegmentQuery{Page: httpapi.Page{Limit: 2}}
	seen := map[string]bool{}
	for {
		page, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatal("segment cursor repeated client")
			}
			seen[item.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		query.Page.AfterID = page.Items[len(page.Items)-1].ID
	}
	if len(seen) != 4 {
		t.Fatal("segment pagination skipped or leaked clients")
	}
	query.InactiveDays = new(int32(0))
	if _, err := clients.ListSegment(ctx, fixture.Owner.ID, fixture.First.ID, query); !errors.Is(err, crm.ErrInvalidInput) {
		t.Fatalf("nonpositive inactivity accepted: %v", err)
	}
}
