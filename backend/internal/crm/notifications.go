package crm

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
)

// Avisos da equipe: o que chegou pelo link e espera alguém olhar.
// request: pedido novo aguardando confirmação; rescheduled: a cliente remarcou
// (aguarda nova confirmação); canceled: a cliente cancelou (últimos 7 dias).

const (
	notificationLimit  = 30
	canceledNoticeDays = 7
)

type Notification struct {
	Kind             string    `json:"kind"`
	BusinessID       string    `json:"business_id"`
	BusinessName     string    `json:"business_name"`
	Timezone         string    `json:"timezone"`
	AppointmentID    string    `json:"appointment_id"`
	ClientName       string    `json:"client_name"`
	ServiceName      string    `json:"service_name"`
	ProfessionalName string    `json:"professional_name"`
	Start            time.Time `json:"start"`
	At               time.Time `json:"at"`
	// opening: quantas pessoas da lista de espera receberam o horário.
	Waiting int64 `json:"waiting,omitempty"`
}

type Notifications struct {
	// Pending: pedidos e remarcações aguardando confirmação (o número do sininho).
	Pending int64          `json:"pending"`
	Items   []Notification `json:"items"`
	AsOf    time.Time      `json:"as_of"`
	// Invitations: convites ou propostas de organizadora esperando resposta desta conta.
	Invitations int64 `json:"invitations"`
}

func (s *Service) Notifications(ctx context.Context, accountID string) (Notifications, error) {
	if s.Clock == nil {
		return Notifications{}, errors.New("CRM clock is not configured")
	}
	now := s.Clock.Now().UTC().Truncate(time.Microsecond)
	result := Notifications{AsOf: now, Items: []Notification{}}
	workspaces := &business.Service{DB: s.DB}
	page := httpapi.Page{Limit: 100}
	for {
		listed, err := workspaces.ListWorkspaces(ctx, accountID, page)
		if err != nil {
			return Notifications{}, err
		}
		for _, workspace := range listed.Items {
			err := business.View(ctx, s.DB, accountID, workspace.ID, func(tx pgx.Tx) error {
				var pending int64
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM appointments WHERE business_id=$1 AND status='scheduled' AND start_at>$2
					AND (source='public' OR client_action='rescheduled')`, workspace.ID, now).Scan(&pending); err != nil {
					return err
				}
				result.Pending += pending
				rows, err := tx.Query(ctx, `SELECT CASE WHEN client_action='canceled' THEN 'canceled'
						WHEN client_action='rescheduled' THEN 'rescheduled' ELSE 'request' END,
					id::text,client_name_snapshot,service_name_snapshot,professional_name_snapshot,start_at,
					COALESCE(client_action_at,created_at,start_at)
					FROM appointments WHERE business_id=$1 AND (
						(status='scheduled' AND start_at>$2 AND (source='public' OR client_action='rescheduled'))
						OR (status='canceled' AND client_action='canceled' AND client_action_at>$3))
					ORDER BY COALESCE(client_action_at,created_at,start_at) DESC,id LIMIT $4`,
					workspace.ID, now, now.Add(-canceledNoticeDays*24*time.Hour), notificationLimit)
				if err != nil {
					return err
				}
				items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Notification, error) {
					item := Notification{BusinessID: workspace.ID, BusinessName: workspace.Name, Timezone: workspace.Timezone}
					err := row.Scan(&item.Kind, &item.AppointmentID, &item.ClientName, &item.ServiceName, &item.ProfessionalName, &item.Start, &item.At)
					item.Start, item.At = item.Start.UTC(), item.At.UTC()
					return item, err
				})
				result.Items = append(result.Items, items...)
				if err != nil {
					return err
				}
				// Vagas da lista de espera abertas nos últimos 3 dias.
				rows, err = tx.Query(ctx, `SELECT o.source_appointment_id::text,s.name,p.name,o.start_at,o.created_at,
						(SELECT count(*) FROM waitlist_offers f WHERE f.opening_id=o.id)
					FROM waitlist_openings o JOIN services s ON s.business_id=o.business_id AND s.id=o.service_id
					JOIN professionals p ON p.business_id=o.business_id AND p.id=o.professional_id
					WHERE o.business_id=$1 AND o.status='open' AND o.start_at>$2 AND o.created_at>$3 AND o.source_appointment_id IS NOT NULL
						AND NOT EXISTS(SELECT 1 FROM appointments a WHERE a.business_id=o.business_id AND a.professional_id=o.professional_id
							AND a.status IN ('scheduled','confirmed') AND tstzrange(a.start_at,a.occupied_until,'[)') && tstzrange(o.start_at,o.end_at,'[)'))
					ORDER BY o.created_at DESC LIMIT 10`, workspace.ID, now, now.Add(-72*time.Hour))
				if err != nil {
					return err
				}
				openings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Notification, error) {
					item := Notification{Kind: "opening", BusinessID: workspace.ID, BusinessName: workspace.Name, Timezone: workspace.Timezone}
					err := row.Scan(&item.AppointmentID, &item.ServiceName, &item.ProfessionalName, &item.Start, &item.At, &item.Waiting)
					item.Start, item.At = item.Start.UTC(), item.At.UTC()
					return item, err
				})
				result.Items = append(result.Items, openings...)
				return err
			})
			if errors.Is(err, business.ErrNotFound) {
				continue
			}
			if err != nil {
				return Notifications{}, err
			}
		}
		if listed.NextCursor == "" {
			break
		}
		next, err := httpapi.ParsePage(map[string][]string{"limit": {"100"}, "cursor": {listed.NextCursor}})
		if err != nil {
			return Notifications{}, err
		}
		page = next
	}
	if err := s.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM organizer_invitations WHERE status='pending' AND
		((direction='owner_invite' AND organizer_account_id=$1) OR (direction='organizer_offer' AND owner_account_id=$1))`, accountID).Scan(&result.Invitations); err != nil {
		return Notifications{}, err
	}
	sort.SliceStable(result.Items, func(i, j int) bool { return result.Items[i].At.After(result.Items[j].At) })
	if len(result.Items) > notificationLimit {
		result.Items = result.Items[:notificationLimit]
	}
	return result, nil
}
