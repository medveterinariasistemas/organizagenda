package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeRejectsFailuresAndRedirects(t *testing.T) {
	for _, status := range []int{200, 302, 401, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/")
			w.WriteHeader(status)
		}))
		err := checkHTTP(context.Background(), server.URL)
		server.Close()
		if (err == nil) != (status == 200) {
			t.Fatalf("status %d: unexpected result %v", status, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if checkHTTP(ctx, "http://127.0.0.1:8080") == nil {
		t.Fatal("canceled probe succeeded")
	}
	for _, args := range [][]string{nil, {"unknown"}, {"api", "extra"}} {
		if run(args) == nil {
			t.Fatal("invalid probe invocation succeeded")
		}
	}
}
