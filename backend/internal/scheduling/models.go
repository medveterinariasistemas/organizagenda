package scheduling

import "time"

type Status string

const (
	Scheduled Status = "scheduled"
	Confirmed Status = "confirmed"
	Canceled  Status = "canceled"
	Completed Status = "completed"
	NoShow    Status = "no_show"
)

type Appointment struct {
	ID               string    `json:"id"`
	BusinessID       string    `json:"business_id"`
	ClientID         string    `json:"client_id"`
	ProfessionalID   string    `json:"professional_id"`
	ServiceID        string    `json:"service_id"`
	ClientName       string    `json:"client_name"`
	ProfessionalName string    `json:"professional_name"`
	ServiceName      string    `json:"service_name"`
	DurationMinutes  int32     `json:"duration_minutes"`
	Start            time.Time `json:"start"`
	End              time.Time `json:"end"`
	Status           Status    `json:"status"`
	Version          int64     `json:"version"`
	ScheduleRevision int64     `json:"schedule_revision"`
	// Preço e sinal da reserva (snapshot do serviço); null sem preço cadastrado.
	PriceCents    *int32     `json:"price_cents"`
	DepositCents  *int32     `json:"deposit_cents"`
	DepositPaidAt *time.Time `json:"deposit_paid_at"`
	// staff (equipe) ou public (link público de agendamento).
	Source string `json:"source"`
	// Intervalo após o atendimento (cópia do serviço na reserva).
	BufferMinutes int16 `json:"buffer_minutes"`
	// Série de agendamentos recorrentes; null quando avulso.
	SeriesID *string `json:"series_id"`
	// O que a própria cliente fez pelo link pessoal (rescheduled|canceled) e quando.
	ClientAction   *string    `json:"client_action"`
	ClientActionAt *time.Time `json:"client_action_at"`
}
