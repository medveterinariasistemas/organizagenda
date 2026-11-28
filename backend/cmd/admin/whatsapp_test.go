package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWhatsAppManifestRejectsUnknownFieldsTrailingDataAndOversizedInput(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "channel.json")
	for _, test := range []struct {
		name, body string
		valid      bool
	}{
		{"references only", `{"waba_id":"111","phone_number_id":"222","token_ref":"WHATSAPP_TOKEN","templates":[]}`, true},
		{"raw credential field", `{"access_token":"must-not-be-accepted"}`, false},
		{"trailing object", `{} {}`, false},
		{"invalid JSON", `{"waba_id":`, false},
		{"oversized", strings.Repeat(" ", 2*1024*1024+1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(test.body), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := readWhatsAppConfiguration(path)
			if (err == nil) != test.valid {
				t.Fatalf("manifest validity=%v want=%v error=%v", err == nil, test.valid, err)
			}
			if err != nil && strings.Contains(err.Error(), "must-not-be-accepted") {
				t.Fatal("manifest error exposed submitted credential")
			}
		})
	}
}
