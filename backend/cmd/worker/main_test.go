package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"organizagenda/internal/testkit"
)

func TestAutomationRequiresExplicitValidOptIn(t *testing.T) {
	for _, value := range []string{"", "false", "true", "1", "TRUE", "enabled", " true"} {
		enabled, err := automationEnabled(value)
		valid := value == "" || value == "false" || value == "true"
		if (err == nil) != valid || enabled != (value == "true") {
			t.Fatalf("unexpected automation policy for %q: enabled=%v err=%v", value, enabled, err)
		}
	}
}

func TestWorkerProcess(t *testing.T) {
	if os.Getenv("ORGANIZAGENDA_WORKER_TEST_CHILD") != "1" {
		return
	}
	main()
	os.Exit(0)
}

func TestEnabledWorkerStartsAgainstRealDatabaseAndStopsGracefully(t *testing.T) {
	database := testkit.NewDatabase(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestWorkerProcess$")
	child.Env = append(os.Environ(), "ORGANIZAGENDA_WORKER_TEST_CHILD=1",
		"DATABASE_URL="+database.Pool.Config().ConnConfig.ConnString(),
		"APP_ENV=test", "APP_ORIGIN=http://localhost:5173", "AUTOMATION_ENABLED=true")
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = child.Stdout
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 8)
	scanned := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
		scanned <- scanner.Err()
	}()
	started := false
	for !started {
		select {
		case <-ctx.Done():
			t.Fatal("enabled worker did not start against the live database")
		case line, ok := <-lines:
			if !ok {
				t.Fatal("worker exited before startup")
			}
			started = strings.Contains(line, `"worker runtime started"`) && strings.Contains(line, `"dispatch_enabled":true`)
		}
	}
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	stopped := false
	for line := range lines {
		stopped = stopped || strings.Contains(line, `"worker runtime stopped"`)
	}
	if err := <-scanned; err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil || !stopped {
		t.Fatalf("worker did not finish cleanly after SIGTERM: stopped=%v err=%v", stopped, err)
	}
}
