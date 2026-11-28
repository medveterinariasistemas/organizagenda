package scheduling

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

// ErrNoDeposit indica que o agendamento não tem sinal a registrar.
var ErrNoDeposit = errors.New("appointment has no deposit")

type DepositInput struct {
	Paid            bool  `json:"paid"`
	ExpectedVersion int64 `json:"expected_version"`
}

// SetDepositPaid registra manualmente (ou desfaz) o pagamento do sinal. Não move
// dinheiro nem integra com meios de pagamento: é apenas o controle da equipe.
func (s *Service) SetDepositPaid(ctx context.Context, accountID, requestID, businessID, appointmentID string, input DepositInput) (Appointment, error) {
	if !httpapi.ValidID(appointmentID) {
		return Appointment{}, ErrNotFound
	}
	if input.ExpectedVersion <= 0 {
		return Appointment{}, &ValidationError{Fields: map[string]string{"expected_version": "Revise a versao atual do agendamento."}}
	}
	if s.Clock == nil {
		return Appointment{}, errors.New("scheduling clock is not configured")
	}
	var result Appointment
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		current, err := scanAppointment(tx.QueryRow(ctx, "SELECT "+appointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, appointmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if current.Version != input.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		if current.DepositCents == nil {
			return nil, ErrNoDeposit
		}
		if (current.DepositPaidAt != nil) == input.Paid {
			return nil, ErrStateConflict
		}
		paidAt := any(nil)
		if input.Paid {
			paidAt = s.Clock.Now().UTC()
		}
		result, err = scanAppointment(tx.QueryRow(ctx, `UPDATE appointments SET deposit_paid_at=$1,version=version+1
			WHERE business_id=$2 AND id=$3 RETURNING `+appointmentColumns, paidAt, businessID, appointmentID))
		if err != nil {
			return nil, err
		}
		action := "appointment.deposit_paid"
		if !input.Paid {
			action = "appointment.deposit_cleared"
		}
		previous := current.Version
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: result.ID,
			ResourceType: "appointment", Action: action, Version: &result.Version, PreviousVersion: &previous, RequestID: requestID}}, nil
	})
	if err != nil {
		return Appointment{}, err
	}
	return result, nil
}
