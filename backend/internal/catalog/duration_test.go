package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"organizagenda/internal/httpapi"
)

func TestServiceDurationsRejectNonPositiveAndNonIntegerMinutesWithoutDatabase(t *testing.T) {
	service := &Service{}
	for _, minutes := range []int32{math.MinInt32, -1, 0} {
		if _, err := service.CreateService(context.Background(), "", "", "",
			ServiceInput{Name: "Servico", DurationMinutes: minutes}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid create duration %d accepted: %v", minutes, err)
		}
		if _, err := service.UpdateService(context.Background(), "", "", "", httpapi.NewID(),
			ServiceUpdate{DurationMinutes: &minutes, ExpectedVersion: 1}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid update duration %d accepted: %v", minutes, err)
		}
	}
	for _, value := range []string{"0.5", "30.1", `"30"`, "2147483648", "-2147483649"} {
		var input ServiceInput
		if err := json.Unmarshal([]byte(`{"name":"Servico","duration_minutes":`+value+`}`), &input); err == nil {
			t.Fatalf("non-integer/out-of-range duration %s accepted", value)
		}
	}
	for _, value := range []string{"1", "2147483647"} {
		var input ServiceInput
		if err := json.Unmarshal([]byte(`{"name":"Servico","duration_minutes":`+value+`}`), &input); err != nil || input.DurationMinutes <= 0 {
			t.Fatalf("valid positive integer duration %s rejected: %v", value, err)
		}
	}
}
