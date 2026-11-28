package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"organizagenda/internal/api"
	"organizagenda/internal/authmail"
	"organizagenda/internal/clock"
	"organizagenda/internal/config"
	"organizagenda/internal/identity"
	"organizagenda/internal/observability"
	appruntime "organizagenda/internal/runtime"
	"organizagenda/internal/store"
	"organizagenda/internal/supabaseauth"
)

func main() {
	slog.SetDefault(observability.NewLogger(os.Stdout, observability.ServiceAttrs("api")...).With("component", "api"))
	if err := run(); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, c.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	stopMonitoring := appruntime.StartMonitoring(ctx, db)
	defer stopMonitoring()
	// O Nginx do deploy informa o IP real da cliente; sem isso, todo mundo dividiria o limite de login do proxy.
	proxies, err := identity.ParseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return errors.New("TRUSTED_PROXIES must list IPs or CIDRs separated by commas")
	}
	identity.TrustProxies(proxies)
	if len(proxies) > 0 {
		slog.Info("trusted proxy configured")
	}
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{
		Origin: c.Origin, AllowInsecureHTTP: c.Environment != "production" && strings.HasPrefix(c.Origin, "http://"),
	})
	if err != nil {
		return err
	}
	options, err := supabaseOptions(c)
	if err != nil {
		return err
	}
	return appruntime.Serve(ctx, c.HTTPAddr, api.New(db, sessions, options...))
}

// supabaseOptions liga o Supabase Auth quando SUPABASE_URL está definido. Em produção
// ele é obrigatório: o login por senha local fica só para desenvolvimento e testes.
func supabaseOptions(c config.Config) ([]api.Option, error) {
	address := os.Getenv("SUPABASE_URL")
	if address == "" {
		if c.Environment == "production" && os.Getenv("ALLOW_PASSWORD_LOGIN") != "1" {
			return nil, errors.New("SUPABASE_URL is required in production (or set ALLOW_PASSWORD_LOGIN=1)")
		}
		return nil, nil
	}
	publishable := os.Getenv("SUPABASE_PUBLISHABLE_KEY")
	if publishable == "" {
		return nil, errors.New("SUPABASE_PUBLISHABLE_KEY is required with SUPABASE_URL")
	}
	secretKey := ""
	if os.Getenv("SUPABASE_SECRET_KEY") != "" || os.Getenv("SUPABASE_SECRET_KEY_FILE") != "" {
		value, err := config.Secret("SUPABASE_SECRET_KEY")
		if err != nil {
			return nil, err
		}
		secretKey = value
	}
	jwtSecret := ""
	if os.Getenv("SUPABASE_JWT_SECRET") != "" || os.Getenv("SUPABASE_JWT_SECRET_FILE") != "" {
		value, err := config.Secret("SUPABASE_JWT_SECRET")
		if err != nil {
			return nil, err
		}
		jwtSecret = value
	}
	client, err := supabaseauth.New(supabaseauth.Config{URL: address, SecretKey: secretKey, JWTSecret: jwtSecret})
	if err != nil {
		return nil, err
	}
	if !client.CanAdminister() {
		slog.Warn("SUPABASE_SECRET_KEY not set: account invitations and password e-mails from the administration are disabled")
	}
	slog.Info("supabase auth enabled", "supabase.url", client.URL())
	options := []api.Option{api.WithSupabase(client, publishable)}
	hook, err := emailHook(client.URL())
	if err != nil {
		return nil, err
	}
	if hook != nil {
		options = append(options, api.WithEmailHook(hook))
		slog.Info("auth emails sent through resend")
	} else {
		slog.Warn("SUPABASE_EMAIL_HOOK_SECRET not set: access e-mails depend on Supabase's own sender")
	}
	return options, nil
}

// emailHook liga o envio dos e-mails de acesso pelo Resend quando o segredo do hook existe.
func emailHook(supabaseURL string) (*authmail.Hook, error) {
	if os.Getenv("SUPABASE_EMAIL_HOOK_SECRET") == "" && os.Getenv("SUPABASE_EMAIL_HOOK_SECRET_FILE") == "" {
		return nil, nil
	}
	secret, err := config.Secret("SUPABASE_EMAIL_HOOK_SECRET")
	if err != nil {
		return nil, err
	}
	apiKey, err := config.Secret("RESEND_API_KEY")
	if err != nil {
		return nil, err
	}
	mailer, err := authmail.NewResend(apiKey, os.Getenv("EMAIL_FROM"), os.Getenv("EMAIL_REPLY_TO"))
	if err != nil {
		return nil, err
	}
	return authmail.NewHook(secret, supabaseURL, mailer)
}
