package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

type persistenceFixture struct {
	DB                      *store.Store
	Database                *testkit.Database
	Owner                   identity.Account
	First, Second           business.Business
	Professional, Other     catalog.Professional
	ForeignProfessional     catalog.Professional
	Service, ForeignService catalog.ServiceRecord
	Client, OtherClient     crm.Client
	ForeignClient           crm.Client
}

func newPersistenceFixture(t *testing.T) persistenceFixture {
	t.Helper()
	ctx := context.Background()
	database := testkit.NewDatabase(t)
	db := &store.Store{Pool: database.Pool}
	result := persistenceFixture{DB: db, Database: database}
	accounts := &identity.Service{DB: db}
	password := rand.Text()
	var err error
	result.Owner, err = accounts.Bootstrap(ctx, "Responsavel", "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	result.Owner, err = accounts.ChangePassword(ctx, result.Owner.ID, "", password, rand.Text(), result.Owner.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	businesses := &business.Service{DB: db}
	result.First, err = businesses.Create(ctx, result.Owner.ID, "", "Negocio A", "America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	result.Second, err = businesses.Create(ctx, result.Owner.ID, "", "Negocio B", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []business.Business{result.First, result.Second} {
		if _, err := businesses.Assign(ctx, result.Owner.ID, "", record.ID, result.Owner.ID, business.Owner); err != nil {
			t.Fatal(err)
		}
	}
	catalogs := &catalog.Service{DB: db}
	createProfessional := func(businessID string) catalog.Professional {
		t.Helper()
		record, err := catalogs.CreateProfessional(ctx, result.Owner.ID, "", businessID, catalog.ProfessionalInput{Name: "Profissional"})
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	createService := func(businessID string) catalog.ServiceRecord {
		t.Helper()
		record, err := catalogs.CreateService(ctx, result.Owner.ID, "", businessID, catalog.ServiceInput{Name: "Manicure", DurationMinutes: 30})
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	createClient := func(businessID string) crm.Client {
		t.Helper()
		record, err := (&crm.Service{DB: db}).CreateClient(ctx, result.Owner.ID, "", businessID, crm.ClientInput{Name: "Cliente"})
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	result.Professional, result.Other, result.ForeignProfessional = createProfessional(result.First.ID), createProfessional(result.First.ID), createProfessional(result.Second.ID)
	result.Service, result.ForeignService = createService(result.First.ID), createService(result.Second.ID)
	result.Client, result.OtherClient, result.ForeignClient = createClient(result.First.ID), createClient(result.First.ID), createClient(result.Second.ID)
	return result
}

func (fixture persistenceFixture) insert(ctx context.Context, businessID, professionalID, clientID, serviceID string, start time.Time, status Status) (string, error) {
	id := httpapi.NewID()
	_, err := fixture.DB.Pool.Exec(ctx, `INSERT INTO appointments
		(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,
		service_name_snapshot,duration_minutes,start_at,end_at,status)
		VALUES($1,$2,$3,$4,$5,'Cliente','Profissional','Manicure',30,$6,$7,$8)`,
		id, businessID, professionalID, clientID, serviceID, start, start.Add(30*time.Minute), status)
	return id, err
}

func postgresCode(err error) string {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		return postgres.Code
	}
	return ""
}

func TestDatabaseSerializesActiveReservationsAndRejectsCrossBusinessReferences(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	type outcome struct {
		id  string
		err error
	}
	const requests = 8
	outcomes := make(chan outcome, requests)
	var group sync.WaitGroup
	begin := make(chan struct{})
	for range requests {
		group.Add(1)
		go func() {
			defer group.Done()
			<-begin
			id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
			outcomes <- outcome{id, err}
		}()
	}
	close(begin)
	group.Wait()
	close(outcomes)
	var winner string
	for result := range outcomes {
		if result.err == nil {
			if winner != "" {
				t.Fatal("two overlapping reservations committed")
			}
			winner = result.id
		} else if postgresCode(result.err) != "23P01" {
			t.Fatalf("unexpected concurrent error: %v", result.err)
		}
	}
	if winner == "" {
		t.Fatal("no reservation committed")
	}
	if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start.Add(30*time.Minute), Scheduled); err != nil {
		t.Fatalf("adjacent half-open reservation rejected: %v", err)
	}
	if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Other.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled); err != nil {
		t.Fatalf("independent professional blocked: %v", err)
	}
	if _, err := fixture.insert(ctx, fixture.Second.ID, fixture.ForeignProfessional.ID, fixture.ForeignClient.ID, fixture.ForeignService.ID, start, Scheduled); err != nil {
		t.Fatalf("independent business blocked: %v", err)
	}
	if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Canceled); err != nil {
		t.Fatalf("canceled record occupied the interval: %v", err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE appointments SET status='confirmed' WHERE id=$1", winner); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled); postgresCode(err) != "23P01" {
		t.Fatalf("confirmed reservation allowed overlap: %v", err)
	}
	for _, mixed := range [][3]string{
		{fixture.ForeignProfessional.ID, fixture.Client.ID, fixture.Service.ID},
		{fixture.Professional.ID, fixture.ForeignClient.ID, fixture.Service.ID},
		{fixture.Professional.ID, fixture.Client.ID, fixture.ForeignService.ID},
	} {
		if _, err := fixture.insert(ctx, fixture.First.ID, mixed[0], mixed[1], mixed[2], start.Add(2*time.Hour), Scheduled); postgresCode(err) != "23503" {
			t.Fatalf("cross-business reference did not violate composite foreign key: %v", err)
		}
	}
	duration, name := int32(45), "Novo servico"
	if _, err := (&catalog.Service{DB: fixture.DB}).UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID,
		catalog.ServiceUpdate{DurationMinutes: &duration, Name: &name, ExpectedVersion: fixture.Service.Version}); err != nil {
		t.Fatal(err)
	}
	var snapshotDuration int32
	var snapshotName string
	var version, revision int64
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT duration_minutes,service_name_snapshot,version,schedule_revision FROM appointments WHERE id=$1", winner).
		Scan(&snapshotDuration, &snapshotName, &version, &revision); err != nil {
		t.Fatal(err)
	}
	if snapshotDuration != 30 || snapshotName != "Manicure" || version != 1 || revision != 1 {
		t.Fatal("catalog update changed an existing reservation snapshot")
	}
	if _, err := fixture.DB.Pool.Exec(ctx, `INSERT INTO working_intervals(id,business_id,professional_id,weekday,start_minute,end_minute)
		VALUES($1,$2,$3,1,540,720)`, httpapi.NewID(), fixture.First.ID, fixture.Professional.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, `INSERT INTO working_intervals(id,business_id,professional_id,weekday,start_minute,end_minute)
		VALUES($1,$2,$3,1,600,800)`, httpapi.NewID(), fixture.First.ID, fixture.Professional.ID); postgresCode(err) != "23P01" {
		t.Fatalf("overlapping weekly intervals accepted: %v", err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, `INSERT INTO unavailability_blocks(id,business_id,professional_id,start_at,end_at)
		VALUES($1,$2,$3,$4,$4)`, httpapi.NewID(), fixture.First.ID, fixture.Professional.ID, start); postgresCode(err) != "23514" {
		t.Fatalf("empty unavailability interval accepted: %v", err)
	}
}

func TestDestinationChangesWaitForTheirPersistentClientGate(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	tx, err := fixture.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := locking.Clients(ctx, tx, fixture.First.ID, fixture.Client.ID); err != nil {
		t.Fatal(err)
	}
	clients := &crm.Service{DB: fixture.DB}
	phone := "+5511987654321"
	deadline, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err = clients.UpdateClient(deadline, fixture.Owner.ID, "", fixture.First.ID, fixture.Client.ID,
		crm.ClientUpdate{Phone: &phone, ExpectedVersion: fixture.Client.Version})
	if err == nil || !errors.Is(deadline.Err(), context.DeadlineExceeded) {
		t.Fatalf("destination changed without waiting for its dispatch gate: %v", err)
	}
	client, err := clients.GetClient(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID)
	if err != nil || client.Phone != "" || client.Version != fixture.Client.Version {
		t.Fatalf("blocked destination update committed effects: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := clients.UpdateClient(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Client.ID,
		crm.ClientUpdate{Phone: &phone, ExpectedVersion: fixture.Client.Version}); err != nil {
		t.Fatalf("destination remained blocked after gate release: %v", err)
	}
}

func TestScopedLocksUseStableOrderAndRequireEveryTarget(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, 2)
	for reverse := range 2 {
		go func() {
			tx, err := fixture.DB.Pool.Begin(ctx)
			if err != nil {
				results <- err
				return
			}
			defer tx.Rollback(context.Background())
			<-start
			professionals := []string{fixture.Professional.ID, fixture.Other.ID}
			clients := []string{fixture.Client.ID, fixture.OtherClient.ID}
			if reverse == 1 {
				professionals[0], professionals[1] = professionals[1], professionals[0]
				clients[0], clients[1] = clients[1], clients[0]
			}
			if err := locking.Professionals(ctx, tx, fixture.First.ID, professionals...); err != nil {
				results <- err
				return
			}
			if err := locking.Clients(ctx, tx, fixture.First.ID, clients...); err != nil {
				results <- err
				return
			}
			results <- tx.Rollback(ctx)
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatalf("opposing caller order failed: %v", err)
		}
	}
	tx, err := fixture.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := locking.Professionals(ctx, tx, fixture.First.ID, fixture.Professional.ID, fixture.ForeignProfessional.ID); !errors.Is(err, locking.ErrNotFound) {
		t.Fatalf("partial or foreign lock target accepted: %v", err)
	}
	if err := locking.Clients(ctx, tx, fixture.Second.ID, fixture.Client.ID); !errors.Is(err, locking.ErrNotFound) {
		t.Fatalf("foreign client gate accepted: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	appointmentID, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID,
		time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC), Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = fixture.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := locking.Professionals(ctx, tx, fixture.First.ID, fixture.Professional.ID); err != nil {
		t.Fatal(err)
	}
	if err := locking.Clients(ctx, tx, fixture.First.ID, fixture.Client.ID); err != nil {
		t.Fatal(err)
	}
	if err := locking.Appointments(ctx, tx, fixture.First.ID, appointmentID); err != nil {
		t.Fatal(err)
	}
	if err := locking.Appointments(ctx, tx, fixture.Second.ID, appointmentID); !errors.Is(err, locking.ErrNotFound) {
		t.Fatalf("foreign appointment lock accepted: %v", err)
	}
}
