package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"organizagenda/internal/config"
	"organizagenda/internal/store"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 || (args[0] != "api" && args[0] != "worker") {
		return errors.New("usage: healthcheck api|worker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if args[0] == "api" {
		return checkHTTP(ctx, "http://127.0.0.1:8080/health/ready")
	}
	c, err := config.Load()
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, c.DatabaseURL)
	if err != nil {
		return errors.New("worker database unavailable")
	}
	defer db.Close()
	return db.Ready(ctx)
}

func checkHTTP(ctx context.Context, address string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("invalid healthcheck address")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("API readiness unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("API is not ready")
	}
	return nil
}
