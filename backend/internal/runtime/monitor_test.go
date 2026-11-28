package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/observability"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestOperationalSamplingUsesRealCountsAndReportsActualLockWaiters(t *testing.T) {
	database := testkit.NewDatabase(t)
	db := &store.Store{Pool: database.Pool}
	ctx := context.Background()
	bid := httpapi.NewID()
	if _, err := database.Pool.Exec(ctx, "INSERT INTO businesses(id,name,timezone) VALUES($1,'Operational fixture','UTC')", bid); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"unknown", "failed"} {
		id := httpapi.NewID()
		if _, err := database.Pool.Exec(ctx, `INSERT INTO jobs(id,business_id,kind,dedupe_key,resource_id,resource_version,run_after,status)
			VALUES($1,$2,'campaign_scan',$1::uuid::text,$1,1,now(),$3)`, id, bid, status); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := db.OperationalSnapshot(ctx)
	if err != nil || snapshot.JobsFailed != 1 || snapshot.JobsUnknown != 1 || snapshot.AttemptsUnknown != 0 {
		t.Fatalf("wrong committed snapshot: %+v, %v", snapshot, err)
	}
	locker, err := database.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Rollback(ctx)
	if _, err := locker.Exec(ctx, "SELECT id FROM businesses WHERE id=$1 FOR UPDATE", bid); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := database.Pool.Exec(waitCtx, "SELECT id FROM businesses WHERE id=$1 FOR UPDATE", bid)
		finished <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		snapshot, err = db.OperationalSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.LockWaiters > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a real blocked application connection was not observed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-finished; err == nil {
		t.Fatal("waiting query unexpectedly acquired its locked row")
	}
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(observability.NewLogger(&out))
	defer slog.SetDefault(previous)
	reportOperations(ctx, db)
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row["database_ready"] != true || row["jobs_unknown"] != float64(1) || row["jobs_failed"] != float64(1) ||
		strings.Contains(out.String(), bid) {
		t.Fatal("sampling lost actual states or exposed scoped identifiers")
	}
}

func TestMissingSchemaFailsReadinessAndDoesNotProduceZeroMetrics(t *testing.T) {
	database := testkit.NewDatabase(t)
	db := &store.Store{Pool: database.Pool}
	ctx := context.Background()
	if err := db.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Migrator.Exec(ctx, "DROP INDEX attempt_history_message"); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	HealthHandler(db.Ready).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if response.Code != 503 || strings.Contains(response.Body.String(), "attempt_history") {
		t.Fatal("missing runtime schema was reported ready or leaked internal details")
	}
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(observability.NewLogger(&out))
	defer slog.SetDefault(previous)
	reportOperations(ctx, db)
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row["database_ready"] != false || row["jobs_unknown"] != nil || row["attempts_unknown"] != nil {
		t.Fatal("unavailable sampling masqueraded as zero uncertainty")
	}
	stop := StartMonitoring(ctx, db)
	stop()
}
