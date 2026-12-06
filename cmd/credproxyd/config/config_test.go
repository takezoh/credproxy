package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/takezoh/credproxy/cmd/credproxyd/config"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	// resolve_timeout_sec and max_stale_sec are daemon-wide and required; the
	// fixtures opt out only when a test is about their absence.
	if !strings.Contains(content, "resolve_timeout_sec") {
		content = "resolve_timeout_sec = 5\nmax_stale_sec = 0\nmax_concurrent_resolutions = 4\n" + content
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeRaw(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad_requiresTheDaemonWideBudget(t *testing.T) {
	for _, missing := range []string{"resolve_timeout_sec", "max_stale_sec", "max_concurrent_resolutions"} {
		body := "listen_tcp = \"127.0.0.1:9787\"\n"
		if missing != "resolve_timeout_sec" {
			body += "resolve_timeout_sec = 5\n"
		}
		if missing != "max_stale_sec" {
			body += "max_stale_sec = 0\n"
		}
		if missing != "max_concurrent_resolutions" {
			body += "max_concurrent_resolutions = 4\n"
		}
		if _, err := config.Load(writeRaw(t, body)); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("missing %s: err = %v, want a message naming it", missing, err)
		}
	}
}

func TestLoad_rejectsABudgetOutsideTheChain(t *testing.T) {
	for _, body := range []string{
		"resolve_timeout_sec = 0\nmax_stale_sec = 0\nmax_concurrent_resolutions = 4\n",
		"resolve_timeout_sec = 10\nmax_stale_sec = 0\nmax_concurrent_resolutions = 4\n",
		"resolve_timeout_sec = 5\nmax_stale_sec = -1\nmax_concurrent_resolutions = 4\n",
		"resolve_timeout_sec = 5\nmax_stale_sec = 0\nmax_concurrent_resolutions = 0\n",
	} {
		if _, err := config.Load(writeRaw(t, body+"listen_tcp = \"127.0.0.1:9787\"\n")); err == nil {
			t.Errorf("config %q: want an error", body)
		}
	}
}

func TestLoad_minimal(t *testing.T) {
	path := writeConfig(t, `
listen_tcp = "127.0.0.1:9787"

[[route]]
path = "/test"
upstream = "https://example.com"
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenTCP != "127.0.0.1:9787" {
		t.Errorf("ListenTCP = %q", cfg.ListenTCP)
	}
	if len(cfg.Routes) != 1 {
		t.Fatalf("Routes len = %d", len(cfg.Routes))
	}
	if cfg.Routes[0].HookTimeoutSec != 10 {
		t.Errorf("default HookTimeoutSec = %d, want 10", cfg.Routes[0].HookTimeoutSec)
	}
}

func TestLoad_onePasswordCredentialsAndRoutes(t *testing.T) {
	path := writeConfig(t, `
listen_unix = "/tmp/credproxyd-test.sock"
onepassword_token_file = "~/.secrets/op/service-account.token"
[[credential]]
name = "jenkins"
provider = "onepassword"
secret_ref = "op://vault/item/field"
preload = true
[[credential]]
name = "api"
provider = "onepassword"
secret_ref = "op://vault/api/key"
ttl_sec = 300
[[route]]
path = "/jenkins"
upstream = "https://example.com"
credential = "jenkins"
delivery = "header"
header = "Authorization"
prefix = "Bearer "
[[route]]
path = "/api-env"
delivery = "env"
env = { API_KEY = "api" }
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Credentials) != 2 || len(cfg.Routes) != 2 || cfg.Routes[1].Env["API_KEY"] != "api" {
		t.Fatalf("unexpected config shape: credentials=%d routes=%d", len(cfg.Credentials), len(cfg.Routes))
	}
}

func TestLoad_preloadedCredentialRejectsAutomaticRefresh(t *testing.T) {
	path := writeConfig(t, `
listen_unix = "/tmp/credproxyd-test.sock"
onepassword_token_file = "/tmp/token"
[[credential]]
name = "pinned"
provider = "onepassword"
secret_ref = "op://vault/item/field"
preload = true
[[route]]
path = "/api"
upstream = "https://example.com"
credential = "pinned"
delivery = "header"
header = "Authorization"
refresh_on_status = [401]
`)
	if _, err := config.Load(path); err == nil || !strings.Contains(err.Error(), "preloaded credential cannot refresh") {
		t.Fatalf("expected preload refresh error, got %v", err)
	}
}

func TestLoad_noListeners(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows config defaults to the native broker pipe")
	}
	path := writeConfig(t, `
[[route]]
path = "/test"
upstream = "https://example.com"
`)
	if _, err := config.Load(path); err == nil {
		t.Error("expected error for no listeners")
	}
}

func TestLoad_missingPath(t *testing.T) {
	path := writeConfig(t, `
listen_tcp = "127.0.0.1:9787"

[[route]]
upstream = "https://example.com"
`)
	if _, err := config.Load(path); err == nil {
		t.Error("expected error for missing route path")
	}
}

func TestLoadTokens(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "tokens")
	if err := os.WriteFile(tokenFile, []byte("tok1\ntok2\n  tok3  \n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tokens, err := config.LoadTokens(tokenFile)
	if err != nil {
		t.Fatalf("LoadTokens: %v", err)
	}
	if len(tokens) != 3 {
		t.Errorf("got %d tokens, want 3: %v", len(tokens), tokens)
	}
	if tokens[2].Value != "tok3" || tokens[2].ID != "" {
		t.Errorf("token[2] = %+v, want trimmed bare token", tokens[2])
	}
}

func TestLoadTokens_namedEntries(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "tokens")
	body := "client-a=tok1\nbare-token\n client-b = tok2 \n"
	if err := os.WriteFile(tokenFile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	tokens, err := config.LoadTokens(tokenFile)
	if err != nil {
		t.Fatalf("LoadTokens: %v", err)
	}
	want := []config.Token{
		{ID: "client-a", Value: "tok1"},
		{Value: "bare-token"},
		{ID: "client-b", Value: "tok2"},
	}
	if len(tokens) != len(want) {
		t.Fatalf("got %d tokens, want %d: %v", len(tokens), len(want), tokens)
	}
	for i := range want {
		if tokens[i] != want[i] {
			t.Errorf("token[%d] = %+v, want %+v", i, tokens[i], want[i])
		}
	}
}

func TestLoadTokens_rejectsMalformedNamed(t *testing.T) {
	dir := t.TempDir()
	for _, body := range []string{"=tok\n", "client-a=\n", "client-a=t1\nclient-a=t2\n"} {
		tokenFile := filepath.Join(dir, "tokens")
		if err := os.WriteFile(tokenFile, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.LoadTokens(tokenFile); err == nil {
			t.Errorf("expected error for %q", body)
		}
	}
}

func TestValidateClientIDs(t *testing.T) {
	routes := []config.Route{{Path: "/a", AllowedClientIDs: []string{"client-a"}}}
	if err := config.ValidateClientIDs(routes, []string{"client-a", "client-b"}); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := config.ValidateClientIDs(routes, []string{"client-b"}); err == nil {
		t.Error("expected error for unknown client id")
	}
	if err := config.ValidateClientIDs(routes, nil); err == nil {
		t.Error("expected error when no tokens are loaded")
	}
	if err := config.ValidateClientIDs([]config.Route{{Path: "/a"}}, nil); err != nil {
		t.Errorf("routes without restrictions must pass: %v", err)
	}
}

func TestLoad_envExpansion(t *testing.T) {
	t.Setenv("TEST_PORT", "9999")
	path := writeConfig(t, `
listen_tcp = "127.0.0.1:${TEST_PORT}"

[[route]]
path = "/test"
upstream = "https://example.com"
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.HasSuffix(cfg.ListenTCP, "9999") {
		t.Errorf("env not expanded: %q", cfg.ListenTCP)
	}
}

func TestLoad_credentialTTL(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		want          int
		invalid       bool
	}{
		{"omitted", "", 3600, false},
		{"zero", "ttl_sec = 0", 3600, false},
		{"override", "ttl_sec = 120", 120, false},
		{"negative", "ttl_sec = -1", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConfig(t, fmt.Sprintf(`listen_unix = "/tmp/test.sock"
onepassword_token_file = "/tmp/token"
[[credential]]
name = "first"
provider = "onepassword"
secret_ref = "op://vault/first/key"
%s
[[credential]]
name = "second"
provider = "onepassword"
secret_ref = "op://vault/second/key"
`, tc.setting))
			cfg, err := config.Load(path)
			if tc.invalid {
				if err == nil {
					t.Fatal("expected invalid TTL error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Credentials[0].TTLSec != tc.want || cfg.Credentials[1].TTLSec != 3600 {
				t.Fatalf("unexpected TTLs: %d, %d", cfg.Credentials[0].TTLSec, cfg.Credentials[1].TTLSec)
			}
		})
	}
}

func TestLoad_rejectsUnknownKeys(t *testing.T) {
	for _, body := range []string{
		"\nlisten_tcp = \"127.0.0.1:9787\"\nunknown_top_level = true\n",
		"\nlisten_tcp = \"127.0.0.1:9787\"\n[[route]]\npath = \"/x\"\nupstream = \"https://example.com\"\nunknown_route_key = true\n",
	} {
		path := writeConfig(t, body)
		_, err := config.Load(path)
		if err == nil || !strings.Contains(err.Error(), "unknown") {
			t.Errorf("body %q: err = %v, want an unknown-key error", body, err)
		}
	}
}

func TestLoad_legacyScriptSchemaStillLoads(t *testing.T) {
	path := writeConfig(t, `
listen_tcp = "127.0.0.1:9787"
auth_tokens_file = "/tmp/tokens"
[[route]]
path = "/anthropic"
upstream = "https://api.anthropic.com"
credential_command = ["bash", "-c", "hook get"]
refresh_command = ["bash", "-c", "hook refresh"]
refresh_on_status = [401]
strip_inbound_auth = true
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	route := cfg.Routes[0]
	if len(route.CredentialCommand) != 3 || len(route.RefreshCommand) != 3 || !route.StripInboundAuth {
		t.Fatalf("legacy route not preserved: %+v", route)
	}
	if route.HookTimeoutSec != 10 {
		t.Errorf("HookTimeoutSec = %d, want default 10", route.HookTimeoutSec)
	}
}
