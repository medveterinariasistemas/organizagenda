package config

import "testing"

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	t.Setenv("DATABASE_URL_FILE", "")
	t.Setenv("DATABASE_URL", "postgres://localhost:5432/test")
	t.Setenv("APP_ORIGIN", "http://localhost:5173")
	t.Setenv("APP_ENV", "production")
	if _, err := Load(); err == nil {
		t.Fatal("production accepted insecure origin")
	}
	t.Setenv("APP_ENV", "test")
	c, err := Load()
	if err != nil || c.Origin != "http://localhost:5173" {
		t.Fatalf("local configuration: %#v %v", c, err)
	}
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("accepted missing database URL")
	}
}
