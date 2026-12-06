package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/takezoh/credproxy/cmd/credproxyd/config"
	"github.com/takezoh/credproxy/providers/onepassword"
)

// TestServeBindsBeforeTheStoreIsReady is the invariant the daemon exists for:
// a restart must not refuse a client's connection while the credential store
// initializes.
func TestServeBindsBeforeTheStoreIsReady(t *testing.T) {
	dir := t.TempDir()
	probe, err := net.Listen("unix", filepath.Join(dir, "probe.sock"))
	if err != nil {
		t.Skipf("unix sockets are not permitted in this environment: %v", err)
	}
	_ = probe.Close()
	socket := filepath.Join(dir, "broker.sock")
	cfgPath := filepath.Join(dir, "config.toml")
	body := "resolve_timeout_sec = 5\nmax_stale_sec = 0\nmax_concurrent_resolutions = 4\nlisten_unix = \"" + socket + "\"\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "probe.sock"))

	entered := make(chan struct{})
	release := make(chan struct{})
	previous := openStore
	openStore = func(*config.Config) (*onepassword.Provider, error) {
		close(entered)
		<-release
		return nil, errors.New("no store")
	}
	defer func() { openStore = previous }()

	done := make(chan error, 1)
	go func() { done <- serve(cfgPath) }()
	select {
	case err := <-done:
		t.Fatalf("serve returned before the store was initialized: %v", err)
	case <-entered:
	}
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("socket is not bound while the store initializes: %v", err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("want the store initialization error to reach the caller")
	}
}
