package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"organizagenda/internal/clock"
	"organizagenda/internal/config"
	"organizagenda/internal/messaging"
	"organizagenda/internal/observability"
	appruntime "organizagenda/internal/runtime"
	"organizagenda/internal/store"
)

func main() {
	slog.SetDefault(observability.NewLogger(os.Stdout, observability.ServiceAttrs("worker")...).With("component", "worker"))
	if err := run(); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	enabled, err := automationEnabled(os.Getenv("AUTOMATION_ENABLED"))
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
	if err := db.Ready(ctx); err != nil {
		return err
	}
	stopMonitoring := appruntime.StartMonitoring(ctx, db)
	defer stopMonitoring()
	if enabled {
		automation, err := messaging.NewAutomation(&messaging.Service{DB: db, Clock: clock.Real{},
			Graph: messaging.NewGraph(messaging.EnvironmentSecrets{})}, slog.Default())
		if err != nil {
			return err
		}
		slog.Info("worker runtime started", "dispatch_enabled", true)
		if err := automation.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
	} else {
		slog.Info("worker runtime started", "dispatch_enabled", false)
		<-ctx.Done()
	}
	slog.Info("worker runtime stopped")
	return nil
}

func automationEnabled(value string) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("AUTOMATION_ENABLED must be true or false")
	}
}
