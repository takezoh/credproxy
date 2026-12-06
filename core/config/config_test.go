package config_test

import (
	"strings"
	"testing"

	coreconfig "github.com/takezoh/credproxy/core/config"
)

func validConfig() coreconfig.Config {
	return coreconfig.Config{
		ResolveTimeoutSec:        5,
		MaxStaleSec:              0,
		MaxConcurrentResolutions: 4,
		ListenTCP:                "127.0.0.1:9787",
	}
}

func TestValidateMinimal(t *testing.T) {
	if err := coreconfig.Validate(validConfig()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateRequiresBudgetAndStaleWindow(t *testing.T) {
	for _, mutate := range []func(*coreconfig.Config){
		func(c *coreconfig.Config) { c.ResolveTimeoutSec = 0 },
		func(c *coreconfig.Config) { c.MaxStaleSec = -1 },
		func(c *coreconfig.Config) { c.MaxConcurrentResolutions = 0 },
	} {
		c := validConfig()
		mutate(&c)
		if err := coreconfig.Validate(c); err == nil {
			t.Errorf("config %+v: expected an error", c)
		}
	}
}

func TestValidateLegacyScriptRoute(t *testing.T) {
	c := validConfig()
	c.Routes = []coreconfig.Route{{
		Path:              "/anthropic",
		Upstream:          "https://api.anthropic.com",
		CredentialCommand: []string{"hook.sh"},
		RefreshCommand:    []string{"refresh.sh"},
		StripInboundAuth:  true,
	}}
	if err := coreconfig.Validate(c); err != nil {
		t.Fatalf("legacy script route: %v", err)
	}
}

func TestValidateDeliveryRoutes(t *testing.T) {
	base := validConfig()
	base.OnePasswordTokenFile = "/tmp/token"
	base.Credentials = []coreconfig.Credential{{
		Name: "api", Provider: "onepassword", SecretRef: "op://vault/item/field", Preload: true,
	}, {
		Name: "env", Provider: "onepassword", SecretRef: "op://vault/item/env", TTLSec: 60,
	}}
	cases := []struct {
		name    string
		route   coreconfig.Route
		wantErr string
	}{
		{"header", coreconfig.Route{Path: "/api", Upstream: "https://example", Credential: "api", Delivery: "header", Header: "Authorization", Prefix: "Bearer "}, ""},
		{"env", coreconfig.Route{Path: "/env", Delivery: "env", Env: map[string]string{"KEY": "env"}}, ""},
		{"unknown delivery", coreconfig.Route{Path: "/x", Upstream: "https://example", Delivery: "cookie"}, "unknown delivery"},
		{"header missing upstream", coreconfig.Route{Path: "/x", Credential: "api", Delivery: "header", Header: "Authorization"}, "upstream or credential_command is required"},
		{"header unknown credential", coreconfig.Route{Path: "/x", Upstream: "https://example", Credential: "missing", Delivery: "header", Header: "Authorization"}, "invalid header delivery"},
		{"env with upstream", coreconfig.Route{Path: "/x", Upstream: "https://example", Delivery: "env", Env: map[string]string{"KEY": "env"}}, "invalid env delivery"},
		{"env unknown credential", coreconfig.Route{Path: "/x", Delivery: "env", Env: map[string]string{"KEY": "missing"}}, "invalid env mapping"},
		{"preload refresh", coreconfig.Route{Path: "/x", Upstream: "https://example", Credential: "api", Delivery: "header", Header: "Authorization", RefreshOnStatus: []int{401}}, "preloaded credential cannot refresh"},
		{"script and delivery", coreconfig.Route{Path: "/x", Upstream: "https://example", CredentialCommand: []string{"hook"}, Delivery: "header"}, "script commands conflict"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			c.Routes = []coreconfig.Route{tc.route}
			err := coreconfig.Validate(c)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestApplyDefaults(t *testing.T) {
	c := coreconfig.Config{Credentials: []coreconfig.Credential{{Name: "a"}, {Name: "b", TTLSec: 120}}}
	coreconfig.ApplyDefaults(&c)
	if c.Credentials[0].TTLSec != coreconfig.DefaultCredentialTTLSec || c.Credentials[1].TTLSec != 120 {
		t.Errorf("TTLs = %d, %d", c.Credentials[0].TTLSec, c.Credentials[1].TTLSec)
	}
}

func TestExpand(t *testing.T) {
	getenv := func(s string) string {
		return strings.NewReplacer("${PORT}", "9999", "${TOKEN}", "~/token").Replace(s)
	}
	c := coreconfig.Config{
		ListenTCP:            "127.0.0.1:${PORT}",
		ListenUnix:           "~/socket",
		AuthTokensFile:       "${TOKEN}",
		OnePasswordTokenFile: "/absolute/token",
		Routes: []coreconfig.Route{{
			Path:              "/x",
			Upstream:          "https://example:${PORT}",
			CredentialCommand: []string{"hook", "${PORT}"},
		}},
	}
	expanded, err := coreconfig.Expand(c, getenv, "/home/user")
	if err != nil {
		t.Fatal(err)
	}
	if expanded.ListenTCP != "127.0.0.1:9999" || expanded.ListenUnix != "/home/user/socket" {
		t.Errorf("listeners = %q, %q", expanded.ListenTCP, expanded.ListenUnix)
	}
	if expanded.AuthTokensFile != "/home/user/token" || expanded.OnePasswordTokenFile != "/absolute/token" {
		t.Errorf("token files = %q, %q", expanded.AuthTokensFile, expanded.OnePasswordTokenFile)
	}
	if expanded.Routes[0].Upstream != "https://example:9999" || expanded.Routes[0].CredentialCommand[0] != "hook" {
		t.Errorf("route = %+v", expanded.Routes[0])
	}
	if expanded.Routes[0].HookTimeoutSec != 10 {
		t.Errorf("HookTimeoutSec = %d", expanded.Routes[0].HookTimeoutSec)
	}
}

func TestExpandRequiresHomeForTildePath(t *testing.T) {
	if _, err := coreconfig.Expand(coreconfig.Config{ListenUnix: "~/socket"}, func(s string) string { return s }, ""); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := coreconfig.Expand(coreconfig.Config{ListenTCP: "127.0.0.1:9787"}, func(s string) string { return s }, ""); err != nil {
		t.Errorf("absolute-only config: %v", err)
	}
}

func TestParseTokens(t *testing.T) {
	tokens, err := coreconfig.ParseTokens("client-a=dummy-token\nbare-token\n client-b = dummy-token-2 \n")
	if err != nil {
		t.Fatal(err)
	}
	want := []coreconfig.Token{
		{ID: "client-a", Value: "dummy-token"},
		{Value: "bare-token"},
		{ID: "client-b", Value: "dummy-token-2"},
	}
	if len(tokens) != len(want) {
		t.Fatalf("tokens = %+v", tokens)
	}
	for i := range want {
		if tokens[i] != want[i] {
			t.Errorf("token[%d] = %+v, want %+v", i, tokens[i], want[i])
		}
	}
	for _, body := range []string{"=dummy\n", "client=\n", "client=a\nclient=b\n"} {
		if _, err := coreconfig.ParseTokens(body); err == nil {
			t.Errorf("body %q: expected an error", body)
		}
	}
}

func TestValidateClientIDs(t *testing.T) {
	routes := []coreconfig.Route{{Path: "/a", AllowedClientIDs: []string{"client-a"}}}
	if err := coreconfig.ValidateClientIDs(routes, []string{"client-a"}); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := coreconfig.ValidateClientIDs(routes, []string{"client-b"}); err == nil {
		t.Error("expected unknown client id error")
	}
	if err := coreconfig.ValidateClientIDs(routes, nil); err == nil {
		t.Error("expected no-token error")
	}
}
