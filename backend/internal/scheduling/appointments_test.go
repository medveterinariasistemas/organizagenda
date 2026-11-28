package scheduling

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

func openProfessional(t *testing.T, fixture persistenceFixture, service *Service, id string, version int64) {
	t.Helper()
	week := []WorkingInterval{}
	for day := range 7 {
		week = append(week, WorkingInterval{day, 0, 1440})
	}
	if _, err := service.SetWeekly(context.Background(), fixture.Owner.ID, "", fixture.First.ID, id, WeeklyInput{ExpectedVersion: version, Intervals: week}); err != nil {
		t.Fatal(err)
	}
}

func decodeAppointment(t *testing.T, result store.CommandResult) Appointment {
	t.Helper()
	var appointment Appointment
	if err := json.Unmarshal(result.Body, &appointment); err != nil {
		t.Fatal(err)
	}
	return appointment
}

func TestReservationsReplayExactlyAndPreserveSnapshotsAndOperationalRevisions(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.Real{}}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	openProfessional(t, fixture, service, fixture.Other.ID, fixture.Other.Version)
	input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-01T10:00:00-03:00"}
	key := rand.Text()
	result, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, key, input)
	if err != nil {
		t.Fatal(err)
	}
	original := decodeAppointment(t, result)
	if original.Start.Location() != time.UTC || original.End.Location() != time.UTC {
		t.Fatal("reservation response did not normalize instants to UTC")
	}
	equivalent := input
	equivalent.Start = "2026-11-01T10:00:00.000000-03:00"
	replay, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, key, equivalent)
	if err != nil || replay.Status != 201 || string(replay.Body) != string(result.Body) {
		t.Fatalf("idempotent replay changed response: %v", err)
	}
	invalidOffset := input
	invalidOffset.Start = "2026-11-01T13:00:00Z"
	_, err = service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, key, invalidOffset)
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("replay bypassed business-local offset validation: %v", err)
	}
	overlap := input
	overlap.Start = "2026-11-01T10:15:00-03:00"
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, key, overlap); !errors.Is(err, store.ErrIdempotencyConflict) {
		t.Fatalf("changed key payload accepted: %v", err)
	}
	_, err = service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), overlap)
	var conflict *ReservationConflict
	if !errors.As(err, &conflict) || len(conflict.Appointments) != 1 || conflict.Appointments[0].ID != original.ID {
		t.Fatalf("reservation conflict not identified: %v", err)
	}
	adjacent := input
	adjacent.Start = "2026-11-01T10:30:00-03:00"
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), adjacent); err != nil {
		t.Fatalf("adjacent reservation rejected: %v", err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE appointments SET status='confirmed',version=version+1 WHERE id=$1", original.ID); err != nil {
		t.Fatal(err)
	}
	unchanged, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(), AppointmentUpdate{AppointmentInput: input, ExpectedVersion: 2})
	if err != nil {
		t.Fatal(err)
	}
	current := decodeAppointment(t, unchanged)
	if current.Version != 3 || current.Status != Confirmed || current.ScheduleRevision != 1 {
		t.Fatal("nonoperational edit reset confirmation/reminder revision")
	}
	if _, err := (&catalog.Service{DB: fixture.DB}).UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID,
		catalog.ServiceUpdate{DurationMinutes: new(int32(90)), Name: new("Nome novo"), ExpectedVersion: fixture.Service.Version}); err != nil {
		t.Fatal(err)
	}
	input.Start = "2026-11-01T11:00:00-03:00"
	moved, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(), AppointmentUpdate{AppointmentInput: input, ExpectedVersion: current.Version})
	if err != nil {
		t.Fatal(err)
	}
	current = decodeAppointment(t, moved)
	if current.DurationMinutes != 30 || current.ServiceName != original.ServiceName || current.ScheduleRevision != 2 || current.Status != Scheduled ||
		current.End.Sub(current.Start) != 30*time.Minute {
		t.Fatal("rescheduling changed snapshot or failed to invalidate old reminder responses")
	}
	input.ProfessionalID, input.ClientID = fixture.Other.ID, fixture.OtherClient.ID
	moved, err = service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(), AppointmentUpdate{AppointmentInput: input, ExpectedVersion: current.Version})
	if err != nil {
		t.Fatal(err)
	}
	current = decodeAppointment(t, moved)
	if current.ProfessionalID != fixture.Other.ID || current.ClientID != fixture.OtherClient.ID || current.ScheduleRevision != 3 {
		t.Fatal("reference change did not invalidate schedule revision")
	}
	if _, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(),
		AppointmentUpdate{AppointmentInput: input, ExpectedVersion: current.Version - 1}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale edit accepted: %v", err)
	}
	unchangedAfterStale, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, current.ID)
	if err != nil || unchangedAfterStale != current {
		t.Fatalf("stale edit changed persisted reservation: %v", err)
	}
	invalidInput := input
	invalidInput.Start = ""
	if _, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, current.ID, rand.Text(),
		AppointmentUpdate{AppointmentInput: invalidInput, ExpectedVersion: current.Version}); err == nil {
		t.Fatal("invalid edit accepted")
	}
	unchangedAfterInvalid, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, current.ID)
	if err != nil || unchangedAfterInvalid != current {
		t.Fatalf("validation rejection changed persisted reservation: %v", err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE appointments SET status='completed',version=version+1 WHERE id=$1", current.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(),
		AppointmentUpdate{AppointmentInput: input, ExpectedVersion: current.Version + 1}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("terminal appointment reopened: %v", err)
	}
	if _, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.Second.ID, original.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign reservation exposed: %v", err)
	}
}

func TestConcurrentReservationCommandsAcceptAtMostOneOverlapAndOneEffectPerKey(t *testing.T) {
	fixture := newPersistenceFixture(t)
	service := &Service{DB: fixture.DB, Clock: clock.Real{}}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-01T10:00:00-03:00"}
	var results [8]store.CommandResult
	var failures [8]error
	run := func(commonKey string) {
		var wait sync.WaitGroup
		for i := range 8 {
			wait.Add(1)
			go func() {
				defer wait.Done()
				key := commonKey
				if key == "" {
					key = rand.Text()
				}
				results[i], failures[i] = service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, key, input)
			}()
		}
		wait.Wait()
	}
	run("")
	successes := 0
	for _, err := range failures {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrAppointmentConflict) {
			t.Fatalf("unexpected concurrent failure: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent overlapping successes=%d", successes)
	}
	var persisted int
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM appointments WHERE business_id=$1", fixture.First.ID).
		Scan(&persisted); err != nil || persisted != 1 {
		t.Fatalf("concurrent rejection left extra reservations: %v", err)
	}
	input.Start = "2026-11-01T11:00:00-03:00"
	run(rand.Text())
	for i, err := range failures {
		if err != nil || string(results[i].Body) != string(results[0].Body) {
			t.Fatalf("concurrent replay differed: %v", err)
		}
	}
	appointment := decodeAppointment(t, results[0])
	var auditCount int
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id=$1 AND action='appointment.created'", appointment.ID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatal("concurrent idempotent reservations repeated effects/audits")
	}
	for _, foreign := range []AppointmentInput{
		{ClientID: fixture.ForeignClient.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: input.Start},
		{ClientID: fixture.Client.ID, ProfessionalID: fixture.ForeignProfessional.ID, ServiceID: fixture.Service.ID, Start: input.Start},
		{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.ForeignService.ID, Start: input.Start},
	} {
		if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), foreign); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign reservation reference accepted: %v", err)
		}
	}
	input.Start = "2026-11-01T12:00:00-03:00"
	blockStart := time.Date(2026, 11, 1, 15, 0, 0, 0, time.UTC)
	if _, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{
		ProfessionalID: fixture.Professional.ID, Start: blockStart, End: blockStart.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.Is(err, ErrUnavailableTime) {
		t.Fatalf("independent block did not prevent reservation: %v", err)
	}
	input.ProfessionalID = fixture.Other.ID
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.Is(err, ErrUnavailableTime) {
		t.Fatalf("professional without working hours reserved: %v", err)
	}
}

func TestReservationValidationRejectsMissingFieldsAndNonexistentLocalOffsets(t *testing.T) {
	_, err := validateAppointmentInput(AppointmentInput{})
	var invalid *ValidationError
	if !errors.As(err, &invalid) || len(invalid.Fields) != 4 || invalid.Fields["client_id"] == "" || invalid.Fields["professional_id"] == "" ||
		invalid.Fields["service_id"] == "" || invalid.Fields["start"] == "" {
		t.Fatal("missing reservation fields did not produce specific feedback")
	}
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		value string
		valid bool
	}{
		{"2026-11-01T01:30:00-04:00", true},
		{"2026-11-01T01:30:00-05:00", true},
		{"2026-11-01T01:30:00-06:00", false},
		{"2026-03-08T02:30:00-05:00", false},
		{"2026-03-08T03:30:00-04:00", true},
	} {
		input := AppointmentInput{ClientID: httpapi.NewID(), ProfessionalID: httpapi.NewID(), ServiceID: httpapi.NewID(), Start: test.value}
		start, err := validateAppointmentInput(input)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateBusinessOffset(test.value, start, zone); (err == nil) != test.valid {
			t.Fatalf("incorrect local offset validity for %s: %v", test.value, err)
		}
	}
}
