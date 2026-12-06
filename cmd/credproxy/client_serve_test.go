package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWaitForBrokerEndpoint_waitsForTheSocket(t *testing.T) {
	endpoint := filepath.Join(t.TempDir(), "broker.sock")
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = os.WriteFile(endpoint, nil, 0o600)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := waitForBrokerEndpoint(ctx, endpoint); err != nil {
		t.Fatalf("waitForBrokerEndpoint: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Fatalf("returned after %v, before the endpoint existed", elapsed)
	}
}

func TestWaitForBrokerEndpoint_respectsTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := waitForBrokerEndpoint(ctx, filepath.Join(t.TempDir(), "missing.sock")); err == nil {
		t.Fatal("want an error when the endpoint never appears")
	}
}

func TestRecordFailure_writesAClassifiedLine(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	recordFailure("daemon_unavailable", 1200*time.Millisecond)
	data, err := os.ReadFile(filepath.Join(state, "credproxyd", "client-failures.log"))
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	if !strings.Contains(line, "daemon_unavailable") || !strings.Contains(line, "1200ms") {
		t.Fatalf("record = %q", line)
	}
	if strings.Count(line, "\n") != 1 {
		t.Fatalf("want one line, got %q", line)
	}
}
