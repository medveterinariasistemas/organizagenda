package messaging

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProviderSecretUsesPrivateFilesWithoutFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("synthetic-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHATSAPP_CONTAINER_TOKEN", "")
	t.Setenv("WHATSAPP_CONTAINER_TOKEN_FILE", path)
	value, err := (EnvironmentSecrets{}).Resolve(context.Background(), "WHATSAPP_CONTAINER_TOKEN")
	if err != nil || value != "synthetic-token" {
		t.Fatal("private provider file was not resolved")
	}
	t.Setenv("WHATSAPP_CONTAINER_TOKEN", "another-token")
	if _, err := (EnvironmentSecrets{}).Resolve(context.Background(), "WHATSAPP_CONTAINER_TOKEN"); !errors.Is(err, ErrSecret) {
		t.Fatal("ambiguous sources did not fail closed")
	}
	if _, err := (EnvironmentSecrets{}).Resolve(context.Background(), "DATABASE_URL"); !errors.Is(err, ErrSecret) {
		t.Fatal("provider secret prefix was bypassed")
	}
}
