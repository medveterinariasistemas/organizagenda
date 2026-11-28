package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/supabaseauth"
)

type activationInput struct {
	Active          *bool `json:"active"`
	ExpectedVersion int64 `json:"expected_version"`
}

func (a *API) createAccount(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input identity.AccountInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if a.supabase != nil && !validEmail(identity.NormalizeLogin(input.Login)) {
		a.fail(w, r, identity.ErrInvalidInput)
		return
	}
	result, err := a.accounts.CreateAccount(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), input)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, a.deliverAccess(r, result, true))
}

// accessDelivery: com o Supabase ligado a senha provisória não serve para nada;
// a pessoa recebe por e-mail o convite (conta nova) ou o link de nova senha.
type accessDelivery struct {
	identity.InitialCredential
	Delivery string `json:"delivery"`             // "password" | "email"
	Sent     *bool  `json:"email_sent,omitempty"` // só em "email"
}

func (a *API) deliverAccess(r *http.Request, result identity.InitialCredential, invite bool) accessDelivery {
	if a.supabase == nil {
		return accessDelivery{InitialCredential: result, Delivery: "password"}
	}
	var err error
	if invite {
		err = a.supabase.Invite(r.Context(), result.Account.Login, result.Account.Name, a.accessRedirect())
		if errors.Is(err, supabaseauth.ErrAlreadyRegistered) {
			// Já tem usuário no Supabase: o vínculo acontece no primeiro login; mandamos o link de nova senha.
			err = a.supabase.Recover(r.Context(), result.Account.Login, a.accessRedirect())
		}
	} else {
		err = a.supabase.Recover(r.Context(), result.Account.Login, a.accessRedirect())
	}
	sent := err == nil
	if err != nil {
		slog.WarnContext(r.Context(), "supabase access email failed", "error", err, "account_id", result.Account.ID)
	}
	result.InitialPassword = ""
	return accessDelivery{InitialCredential: result, Delivery: "email", Sent: &sent}
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.accounts.ResetPassword(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("id"), input.ExpectedVersion)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, a.deliverAccess(r, result, false))
}

func (a *API) activateAccount(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input activationInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if input.Active == nil {
		a.fail(w, r, identity.ErrInvalidInput)
		return
	}
	result, err := a.accounts.SetAccountActive(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("id"), *input.Active, input.ExpectedVersion)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) createBusiness(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		Name     string `json:"name"`
		Timezone string `json:"timezone"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.business.Create(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), input.Name, input.Timezone)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) activateBusiness(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input activationInput
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if input.Active == nil {
		a.fail(w, r, business.ErrInvalidInput)
		return
	}
	result, err := a.business.SetActive(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("id"), *input.Active, input.ExpectedVersion)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) assignMembership(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		BusinessID string        `json:"business_id"`
		AccountID  string        `json:"account_id"`
		Role       business.Role `json:"role"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	result, err := a.business.Assign(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), input.BusinessID, input.AccountID, input.Role)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, result)
}

func (a *API) removeMembership(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	if err := a.business.RemoveAssignment(r.Context(), session.Account.ID, httpapi.RequestID(r.Context()), r.PathValue("id"), input.ExpectedVersion); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func collectPage[T any](rows pgx.Rows, limit int, scan pgx.RowToFunc[T], id func(T) string) (httpapi.PageResult[T], error) {
	items, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return httpapi.PageResult[T]{}, err
	}
	if items == nil {
		items = []T{}
	}
	result := httpapi.PageResult[T]{Items: items}
	if len(items) > limit {
		result.Items = items[:limit]
		result.NextCursor = httpapi.Cursor(id(result.Items[limit-1]))
	}
	return result, nil
}

func (a *API) listAccounts(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, identity.ErrInvalidInput)
		return
	}
	rows, err := a.db.Pool.Query(r.Context(), `SELECT id::text,name,login,active,administrator,password_change_required,version
		FROM accounts WHERE (NULLIF($2,'')::uuid IS NULL OR id>NULLIF($2,'')::uuid)
		AND EXISTS(SELECT 1 FROM accounts WHERE id=$1 AND active AND administrator AND NOT password_change_required)
		ORDER BY id LIMIT $3`, session.Account.ID, page.AfterID, page.Limit+1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := collectPage(rows, page.Limit, func(row pgx.CollectableRow) (identity.Account, error) {
		var item identity.Account
		err := row.Scan(&item.ID, &item.Name, &item.Login, &item.Active, &item.Administrator, &item.PasswordChangeRequired, &item.Version)
		return item, err
	}, func(item identity.Account) string { return item.ID })
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listBusinesses(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, business.ErrInvalidInput)
		return
	}
	rows, err := a.db.Pool.Query(r.Context(), `SELECT id::text,name,timezone,active,version FROM businesses
		WHERE (NULLIF($2,'')::uuid IS NULL OR id>NULLIF($2,'')::uuid)
		AND EXISTS(SELECT 1 FROM accounts WHERE id=$1 AND active AND administrator AND NOT password_change_required)
		ORDER BY id LIMIT $3`, session.Account.ID, page.AfterID, page.Limit+1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := collectPage(rows, page.Limit, func(row pgx.CollectableRow) (business.Business, error) {
		var item business.Business
		err := row.Scan(&item.ID, &item.Name, &item.Timezone, &item.Active, &item.Version)
		return item, err
	}, func(item business.Business) string { return item.ID })
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}

func (a *API) listMemberships(w http.ResponseWriter, r *http.Request, session identity.Session) {
	page, err := httpapi.ParsePage(r.URL.Query())
	if err != nil {
		a.fail(w, r, business.ErrInvalidInput)
		return
	}
	rows, err := a.db.Pool.Query(r.Context(), `SELECT id::text,business_id::text,account_id::text,role,active,version
		FROM business_memberships WHERE (NULLIF($2,'')::uuid IS NULL OR id>NULLIF($2,'')::uuid)
		AND EXISTS(SELECT 1 FROM accounts WHERE id=$1 AND active AND administrator AND NOT password_change_required)
		ORDER BY id LIMIT $3`, session.Account.ID, page.AfterID, page.Limit+1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := collectPage(rows, page.Limit, func(row pgx.CollectableRow) (business.Membership, error) {
		var item business.Membership
		err := row.Scan(&item.ID, &item.BusinessID, &item.AccountID, &item.Role, &item.Active, &item.Version)
		return item, err
	}, func(item business.Membership) string { return item.ID })
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, result)
}
