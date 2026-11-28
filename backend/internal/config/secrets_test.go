package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretSources(t *testing.T) {
	const name = "ORGANIZAGENDA_TEST_SECRET"
	for _, test := range []struct {
		name, value, fileContent string
		file, wantError          bool
		mode                     os.FileMode
	}{
		{name: "environment", value: "private-value"},
		{name: "file", file: true, fileContent: "private-value\n", mode: 0o600},
		{name: "readonly file", file: true, fileContent: "private-value\r\n", mode: 0o400},
		{name: "missing", wantError: true},
		{name: "ambiguous", value: "private-value", file: true, fileContent: "private-value", mode: 0o600, wantError: true},
		{name: "public file", file: true, fileContent: "private-value", mode: 0o644, wantError: true},
		{name: "empty", file: true, mode: 0o600, wantError: true},
		{name: "multiline", file: true, fileContent: "private-value\nsecond", mode: 0o600, wantError: true},
		{name: "nul", file: true, fileContent: "private-value\x00", mode: 0o600, wantError: true},
		{name: "oversized", file: true, fileContent: strings.Repeat("x", 65537), mode: 0o600, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(name, test.value)
			t.Setenv(name+"_FILE", "")
			if test.file {
				path := filepath.Join(t.TempDir(), "secret")
				if err := os.WriteFile(path, []byte(test.fileContent), test.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, test.mode); err != nil {
					t.Fatal(err)
				}
				t.Setenv(name+"_FILE", path)
			}
			value, err := Secret(name)
			if (err != nil) != test.wantError {
				t.Fatalf("unexpected error presence: %v", err)
			}
			if err == nil && value != "private-value" {
				t.Fatal("secret value was not preserved")
			}
			if err != nil && (value != "" || strings.Contains(err.Error(), "private-value")) {
				t.Fatal("secret leaked through an invalid result")
			}
		})
	}
}

func TestDatabaseURLFileAndLoad(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DATABASE_URL_FILE", t.TempDir())
	if _, err := DatabaseURL(); err == nil {
		t.Fatal("accepted a directory as a secret")
	}
	t.Setenv("DATABASE_URL_FILE", filepath.Join(t.TempDir(), "missing"))
	if _, err := DatabaseURL(); err == nil {
		t.Fatal("accepted missing secret file")
	}
	path := filepath.Join(t.TempDir(), "database")
	if err := os.WriteFile(path, []byte("postgres://app:private-value@postgres/test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL_FILE", path)
	t.Setenv("APP_ENV", "production")
	t.Setenv("APP_ORIGIN", "https://localhost:8443")
	value, err := Load()
	if err != nil || value.DatabaseURL != "postgres://app:private-value@postgres/test" {
		t.Fatal("valid container configuration was rejected")
	}
	if err := os.WriteFile(path, []byte("https://private-value@example.test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := DatabaseURL(); err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("invalid database URL was accepted or leaked")
	}
}
