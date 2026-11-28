package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/term"

	"organizagenda/internal/clock"
	appconfig "organizagenda/internal/config"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/messaging"
	"organizagenda/internal/store"
)

func readWhatsAppConfiguration(path string) (messaging.Configuration, error) {
	var config messaging.Configuration
	file, err := os.Open(path)
	if err != nil {
		return config, errors.New("could not open WhatsApp configuration file")
	}
	defer file.Close()
	const maximum = 2 * 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(file, maximum+1))
	if err != nil || len(body) > maximum {
		return config, errors.New("could not read WhatsApp configuration (maximum 2 MiB)")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&config) != nil {
		return config, errors.New("invalid WhatsApp configuration JSON")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return config, errors.New("WhatsApp configuration must contain one JSON object")
	}
	return config, nil
}

func runWhatsApp(args []string) (resultErr error) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	login := flags.String("login", "", "administrator login; password is read privately from terminal")
	businessID := flags.String("business", "", "business ID")
	configPath := flags.String("config", "", "JSON configuration with secret references, never secret values")
	expected := flags.Int64("expected-version", 0, "current channel version for offline disable")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *login == "" || !httpapi.ValidID(*businessID) ||
		(args[0] != "whatsapp-disable" && *configPath == "") || (args[0] == "whatsapp-disable" && *expected < 1) {
		return errors.New("usage: admin whatsapp-inspect|whatsapp-configure -login LOGIN -business ID -config FILE; admin whatsapp-disable -login LOGIN -business ID -expected-version N")
	}
	var config messaging.Configuration
	if args[0] != "whatsapp-disable" {
		var err error
		config, err = readWhatsAppConfiguration(*configPath)
		if err != nil {
			return err
		}
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("WhatsApp administration requires an interactive terminal; passwords in arguments or pipes are not accepted")
	}
	fmt.Fprint(os.Stderr, "Senha da administradora: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return errors.New("could not read administrator password")
	}
	defer clear(password)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	databaseURL, err := appconfig.DatabaseURL()
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{Origin: "https://localhost"})
	if err != nil {
		return err
	}
	session, cookie, err := sessions.Login(ctx, *login, string(password), "127.0.0.1", "")
	if err != nil {
		return err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := sessions.Logout(cleanup, cookie.Value, ""); err != nil {
			resultErr = errors.Join(resultErr, errors.New("could not revoke administrative command session"))
		}
	}()
	if err := session.RequireOperational(); err != nil {
		return err
	}
	if !session.Account.Administrator {
		return identity.ErrForbidden
	}
	service := &messaging.Service{DB: db, Graph: messaging.NewGraph(messaging.EnvironmentSecrets{})}
	var result any
	switch args[0] {
	case "whatsapp-inspect":
		result, err = service.Inspect(ctx, session.Account.ID, *businessID, config)
	case "whatsapp-configure":
		result, err = service.Configure(ctx, session.Account.ID, "", *businessID, config)
	case "whatsapp-disable":
		result, err = service.Disable(ctx, session.Account.ID, "", *businessID, *expected)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
