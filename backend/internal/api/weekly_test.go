package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/scheduling"
)

func TestAvailabilityProblemIdentifiesOnlyTheConflictingReservations(t *testing.T) {
	id := httpapi.NewID()
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	handler := httpapi.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(&API{}).fail(w, r, &scheduling.AvailabilityConflict{Appointments: []scheduling.AppointmentConflict{{ID: id, Start: start, End: start.Add(30 * time.Minute)}}})
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("PUT", "/api/v1/businesses/example/professionals/example/working-intervals", nil))
	var problem httpapi.Problem
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}

	if response.Code != 409 || problem.Code != "availability_conflict" || len(problem.Conflicts) != 1 || problem.Conflicts[0].ID != id ||
		!problem.Conflicts[0].Start.Equal(start) || problem.RequestID == "" {
		t.Fatal("structured availability conflict did not preserve required identity/time")
	}
}

func TestReservationValidationProblemPreservesIndividualFieldFeedback(t *testing.T) {
	response := httptest.NewRecorder()
	handler := httpapi.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(&API{}).fail(w, r, &scheduling.ValidationError{Fields: map[string]string{"client_id": "Selecione uma cliente.", "start": "Informe o horario."}})
	}))
	handler.ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/businesses/example/appointments", nil))
	var problem httpapi.Problem
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if response.Code != 422 || problem.Code != "invalid_input" || len(problem.FieldErrors) != 2 || problem.FieldErrors["client_id"] == "" || problem.FieldErrors["start"] == "" {
		t.Fatal("reservation field-specific feedback lost in HTTP transport")
	}
}
