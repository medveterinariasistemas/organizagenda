package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"golang.org/x/term"

	"organizagenda/internal/config"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && (os.Args[1] == "whatsapp-inspect" || os.Args[1] == "whatsapp-configure" || os.Args[1] == "whatsapp-disable") {
		return runWhatsApp(os.Args[1:])
	}
	name := flag.String("name", "", "initial administrator's display name")
	login := flag.String("login", "", "initial administrator's unique login")
	flag.Parse()
	if flag.NArg() != 0 || *name == "" || *login == "" {
		return errors.New("usage: admin -name NAME -login LOGIN (password is read privately from the terminal)")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("administrator bootstrap requires an interactive terminal; passwords in arguments or pipes are not accepted")
	}
	fmt.Fprint(os.Stderr, "Senha inicial (minimo de 12 caracteres): ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return errors.New("could not read administrator password")
	}
	defer clear(password)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	databaseURL, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	account, err := (&identity.Service{DB: db}).Bootstrap(ctx, *name, *login, string(password))
	if err != nil {
		return err
	}
	fmt.Printf("Administradora criada: %s. Troca de senha obrigatoria no primeiro acesso.\n", account.ID)
	return nil
}
