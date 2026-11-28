package onboarding

import (
	"context"
	"errors"
	"testing"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

const password = "uma-senha-bem-longa-2026"

func TestSignupCreatesAccountBusinessAndLimitsAbuse(t *testing.T) {
	ctx := context.Background()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	service := &Service{DB: db}

	owner, err := service.Signup(ctx, "198.51.100.1", "", SignupInput{Kind: "owner", Name: "Carla Mendes", Login: " Carla.Dona ",
		Password: password, BusinessName: "Studio Bella", AcceptTerms: true})
	if err != nil || owner.BusinessID == "" {
		t.Fatalf("owner sign-up: %+v %v", owner, err)
	}
	sessions, err := identity.NewSessions(db, nil, identity.SessionConfig{Origin: "https://agenda.example"})
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(ctx, "carla.dona", password, "198.51.100.1", "")
	if err != nil || session.Account.PasswordChangeRequired {
		t.Fatalf("signed-up owner cannot log in directly: %v", err)
	}
	workspaces, err := (&business.Service{DB: db}).ListWorkspaces(ctx, owner.AccountID, mustPage(t))
	if err != nil || len(workspaces.Items) != 1 || workspaces.Items[0].Name != "Studio Bella" || workspaces.Items[0].Timezone != DefaultTimezone ||
		len(workspaces.Items[0].Roles) != 1 || workspaces.Items[0].Roles[0] != business.Owner {
		t.Fatalf("owner workspace: %+v %v", workspaces, err)
	}
	organizer, err := service.Signup(ctx, "198.51.100.1", "", SignupInput{Kind: "organizer", Name: "Bruna", Login: "bruna.org", Password: password, AcceptTerms: true})
	if err != nil || organizer.BusinessID != "" {
		t.Fatalf("organizer sign-up: %+v %v", organizer, err)
	}
	for _, bad := range []SignupInput{
		{Kind: "owner", Name: "X", Login: "outra", Password: password, BusinessName: "N", AcceptTerms: false},
		{Kind: "owner", Name: "X", Login: "outra", Password: "curta", BusinessName: "N", AcceptTerms: true},
		{Kind: "owner", Name: "X", Login: "outra", Password: password, AcceptTerms: true},
		{Kind: "admin", Name: "X", Login: "outra", Password: password, AcceptTerms: true},
		{Kind: "owner", Name: "X", Login: "outra", Password: password, BusinessName: "N", Timezone: "Lua/Base", AcceptTerms: true},
	} {
		if _, err := service.Signup(ctx, "203.0.113.5", "", bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid sign-up accepted: %+v %v", bad, err)
		}
	}
	if _, err := service.Signup(ctx, "198.51.100.1", "", SignupInput{Kind: "organizer", Name: "Outra", Login: "CARLA.DONA", Password: password, AcceptTerms: true}); !errors.Is(err, ErrDuplicateLogin) {
		t.Fatalf("duplicate login accepted: %v", err)
	}
	for i := 0; i < SignupsPerIP; i++ {
		_, _ = service.Signup(ctx, "192.0.2.77", "", SignupInput{Kind: "organizer", Name: "Spam", Login: "spam" + string(rune('a'+i)) + "x", Password: password, AcceptTerms: true})
	}
	if _, err := service.Signup(ctx, "192.0.2.77", "", SignupInput{Kind: "organizer", Name: "Spam", Login: "spam-final", Password: password, AcceptTerms: true}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("sign-up flood not limited: %v", err)
	}
	var origin string
	if err := fixture.Pool.QueryRow(ctx, `SELECT origin FROM audit_events WHERE action='account.signed_up' AND resource_id=$1`, owner.AccountID).Scan(&origin); err != nil || origin != "public" {
		t.Fatalf("sign-up not audited: %q %v", origin, err)
	}
}

func TestInvitationsNegotiateAndGrantOrganizerAccess(t *testing.T) {
	ctx := context.Background()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	service := &Service{DB: db}
	signup := func(kind, login, businessName string) SignupResult {
		t.Helper()
		result, err := service.Signup(ctx, "198.51.100.9", "", SignupInput{Kind: kind, Name: login, Login: login, Password: password, BusinessName: businessName, AcceptTerms: true})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	carla := signup("owner", "carla", "Studio Bella")
	bruna := signup("organizer", "bruna", "")
	other := signup("owner", "outra.dona", "Outro Studio")
	hasAccess := func(accountID, businessID string) bool {
		t.Helper()
		tx, err := fixture.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		return business.RequireAccess(ctx, tx, accountID, businessID, business.Organizer) == nil
	}

	// A dona convida; a organizadora pede outra condição; a dona aceita a contraproposta.
	invite, err := service.CreateInvitation(ctx, carla.AccountID, "", InvitationInput{Direction: OwnerInvite, BusinessID: carla.BusinessID,
		CounterpartLogin: "BRUNA", MonthlyFeeCents: 30000, CommissionBps: 500, Message: "Vamos?"})
	if err != nil || invite.Incoming || invite.BusinessName == nil || *invite.BusinessName != "Studio Bella" {
		t.Fatalf("invite: %+v %v", invite, err)
	}
	if _, err := service.CreateInvitation(ctx, carla.AccountID, "", InvitationInput{Direction: OwnerInvite, BusinessID: carla.BusinessID, CounterpartLogin: "bruna"}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("duplicate pending invite: %v", err)
	}
	if _, err := service.CreateInvitation(ctx, bruna.AccountID, "", InvitationInput{Direction: OwnerInvite, BusinessID: carla.BusinessID, CounterpartLogin: "outra.dona"}); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("organizer invited for someone else's business: %v", err)
	}
	if _, err := service.CreateInvitation(ctx, carla.AccountID, "", InvitationInput{Direction: OwnerInvite, BusinessID: carla.BusinessID, CounterpartLogin: "ninguem"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown login: %v", err)
	}
	listed, err := service.ListInvitations(ctx, bruna.AccountID)
	if err != nil || len(listed) != 1 || !listed[0].Incoming {
		t.Fatalf("organizer inbox: %+v %v", listed, err)
	}
	if _, err := service.Respond(ctx, carla.AccountID, "", invite.ID, "accept", Terms{ExpectedVersion: invite.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sender accepted her own invite: %v", err)
	}
	if _, err := service.Respond(ctx, other.AccountID, "", invite.ID, "decline", Terms{ExpectedVersion: invite.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger answered the invite: %v", err)
	}
	countered, err := service.Respond(ctx, bruna.AccountID, "", invite.ID, "counter", Terms{ExpectedVersion: invite.Version, MonthlyFeeCents: 40000, CommissionBps: 1000, Message: "Prefiro assim"})
	if err != nil || countered.Status != "countered" {
		t.Fatalf("counter: %+v %v", countered, err)
	}
	if hasAccess(bruna.AccountID, carla.BusinessID) {
		t.Fatal("access granted before agreement")
	}
	inbox, _ := service.ListInvitations(ctx, carla.AccountID)
	var proposal Invitation
	for _, item := range inbox {
		if item.Incoming {
			proposal = item
		}
	}
	if proposal.Direction != OrganizerOffer || proposal.MonthlyFeeCents != 40000 || proposal.BusinessID == nil || *proposal.BusinessID != carla.BusinessID {
		t.Fatalf("counter proposal: %+v", proposal)
	}
	if _, err := service.Respond(ctx, carla.AccountID, "", proposal.ID, "accept", Terms{ExpectedVersion: proposal.Version + 1, BusinessID: carla.BusinessID}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale accept: %v", err)
	}
	accepted, err := service.Respond(ctx, carla.AccountID, "", proposal.ID, "accept", Terms{ExpectedVersion: proposal.Version, BusinessID: carla.BusinessID})
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("accept: %+v %v", accepted, err)
	}
	if !hasAccess(bruna.AccountID, carla.BusinessID) {
		t.Fatal("accepted organizer has no access")
	}
	var fee, bps int32
	if err := fixture.Pool.QueryRow(ctx, `SELECT monthly_fee_cents,commission_bps FROM organizer_terms WHERE business_id=$1 AND account_id=$2`,
		carla.BusinessID, bruna.AccountID).Scan(&fee, &bps); err != nil || fee != 40000 || bps != 1000 {
		t.Fatalf("agreed terms not applied: %d %d %v", fee, bps, err)
	}
	if _, err := service.Respond(ctx, carla.AccountID, "", proposal.ID, "accept", Terms{ExpectedVersion: accepted.Version, BusinessID: carla.BusinessID}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("accepted twice: %v", err)
	}
	organizers, err := service.Organizers(ctx, carla.AccountID, carla.BusinessID)
	if err != nil || len(organizers) != 1 || organizers[0].CommissionBps != 1000 {
		t.Fatalf("organizers: %+v %v", organizers, err)
	}
	if _, err := service.Organizers(ctx, bruna.AccountID, carla.BusinessID); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("organizer listed the contract: %v", err)
	}
	if _, err := service.CreateInvitation(ctx, carla.AccountID, "", InvitationInput{Direction: OwnerInvite, BusinessID: carla.BusinessID, CounterpartLogin: "bruna"}); !errors.Is(err, ErrAlreadyMember) {
		t.Fatalf("invited a current organizer: %v", err)
	}

	// A organizadora oferece o serviço a outra dona, que escolhe o negócio ao aceitar.
	if _, err := service.CreateInvitation(ctx, bruna.AccountID, "", InvitationInput{Direction: OrganizerOffer, CounterpartLogin: "bruna"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("offer to herself: %v", err)
	}
	offer, err := service.CreateInvitation(ctx, bruna.AccountID, "", InvitationInput{Direction: OrganizerOffer, CounterpartLogin: "outra.dona", MonthlyFeeCents: 25000})
	if err != nil || offer.BusinessID != nil {
		t.Fatalf("offer: %+v %v", offer, err)
	}
	if _, err := service.Respond(ctx, other.AccountID, "", offer.ID, "accept", Terms{ExpectedVersion: offer.Version, BusinessID: carla.BusinessID}); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("owner accepted for a business she does not own: %v", err)
	}
	if _, err := service.Respond(ctx, other.AccountID, "", offer.ID, "accept", Terms{ExpectedVersion: offer.Version, BusinessID: other.BusinessID}); err != nil {
		t.Fatal(err)
	}
	if !hasAccess(bruna.AccountID, other.BusinessID) {
		t.Fatal("offer acceptance did not grant access")
	}

	// A dona encerra o trabalho.
	if err := service.EndOrganizer(ctx, bruna.AccountID, "", carla.BusinessID, bruna.AccountID); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("organizer ended her own contract: %v", err)
	}
	if err := service.EndOrganizer(ctx, carla.AccountID, "", carla.BusinessID, bruna.AccountID); err != nil {
		t.Fatal(err)
	}
	if hasAccess(bruna.AccountID, carla.BusinessID) || !hasAccess(bruna.AccountID, other.BusinessID) {
		t.Fatal("ending one contract changed the wrong access")
	}
	// Recontratar depois de encerrar reativa o vínculo.
	again, err := service.CreateInvitation(ctx, carla.AccountID, "", InvitationInput{Direction: OwnerInvite, BusinessID: carla.BusinessID, CounterpartLogin: "bruna"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Respond(ctx, bruna.AccountID, "", again.ID, "accept", Terms{ExpectedVersion: again.Version}); err != nil || !hasAccess(bruna.AccountID, carla.BusinessID) {
		t.Fatalf("rehire: %v", err)
	}
}

func mustPage(t *testing.T) httpapi.Page {
	t.Helper()
	page, err := httpapi.ParsePage(map[string][]string{"limit": {"100"}})
	if err != nil {
		t.Fatal(err)
	}
	return page
}
