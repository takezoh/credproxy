// Package config owns the daemon configuration schema and its pure
// validation, defaulting, and expansion rules. Reading TOML and the filesystem
// belongs to the command adapter.
package config

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
)

const (
	// DefaultCredentialTTLSec is the daemon-owned cache lifetime for credentials.
	DefaultCredentialTTLSec = 60 * 60
	// MaxResolveTimeoutSec keeps one resolution inside the caller's wait.
	MaxResolveTimeoutSec = 9
	// MaxStaleSec bounds how long an expired value may still be served.
	MaxStaleSec = 24 * 60 * 60
	// MaxConcurrentResolutions bounds provider calls across every credential.
	MaxConcurrentResolutions = 32
)

// Config is the root configuration for credproxyd.
type Config struct {
	ResolveTimeoutSec        int          `toml:"resolve_timeout_sec"`
	MaxStaleSec              int          `toml:"max_stale_sec"`
	MaxConcurrentResolutions int          `toml:"max_concurrent_resolutions"`
	ListenTCP                string       `toml:"listen_tcp"`
	ListenUnix               string       `toml:"listen_unix"`
	ListenPipe               string       `toml:"listen_pipe"`
	RequirePeerSID           string       `toml:"require_peer_sid"`
	LogLevel                 string       `toml:"log_level"`
	AuthTokensFile           string       `toml:"auth_tokens_file"`
	OnePasswordTokenFile     string       `toml:"onepassword_token_file"`
	Credentials              []Credential `toml:"credential"`
	Routes                   []Route      `toml:"route"`
}

// Credential declares one resolvable secret.
type Credential struct {
	Name      string `toml:"name"`
	Provider  string `toml:"provider"`
	SecretRef string `toml:"secret_ref"`
	Preload   bool   `toml:"preload"`
	TTLSec    int    `toml:"ttl_sec"`
}

// Route maps an incoming path prefix to an upstream and delivery.
type Route struct {
	Path              string            `toml:"path"`
	Upstream          string            `toml:"upstream"`
	CredentialCommand []string          `toml:"credential_command"`
	RefreshCommand    []string          `toml:"refresh_command"`
	RefreshOnStatus   []int             `toml:"refresh_on_status"`
	HookTimeoutSec    int               `toml:"hook_timeout_sec"`
	StripInboundAuth  bool              `toml:"strip_inbound_auth"`
	AllowedClientIDs  []string          `toml:"allowed_client_ids"`
	Credential        string            `toml:"credential"`
	Delivery          string            `toml:"delivery"`
	Header            string            `toml:"header"`
	Prefix            string            `toml:"prefix"`
	Env               map[string]string `toml:"env"`
}

// Token is one entry of the auth tokens file.
type Token struct {
	ID    string
	Value string
}

// ApplyDefaults fills values with documented defaults.
func ApplyDefaults(c *Config) {
	for i := range c.Credentials {
		if c.Credentials[i].TTLSec == 0 {
			c.Credentials[i].TTLSec = DefaultCredentialTTLSec
		}
	}
}

// Expand resolves environment variables and ~ paths using the supplied
// environment accessors. It performs no I/O.
func Expand(c Config, getenv func(string) string, home string) (Config, error) {
	var err error
	c.ListenTCP = getenv(c.ListenTCP)
	c.ListenUnix, err = ExpandPath(getenv(c.ListenUnix), home)
	if err != nil {
		return c, fmt.Errorf("listen_unix: %w", err)
	}
	c.ListenPipe = getenv(c.ListenPipe)
	c.RequirePeerSID = getenv(c.RequirePeerSID)
	c.AuthTokensFile, err = ExpandPath(getenv(c.AuthTokensFile), home)
	if err != nil {
		return c, fmt.Errorf("auth_tokens_file: %w", err)
	}
	c.OnePasswordTokenFile, err = ExpandPath(getenv(c.OnePasswordTokenFile), home)
	if err != nil {
		return c, fmt.Errorf("onepassword_token_file: %w", err)
	}
	for i := range c.Routes {
		r := &c.Routes[i]
		r.Upstream = getenv(r.Upstream)
		if r.HookTimeoutSec <= 0 {
			r.HookTimeoutSec = 10
		}
		for j, arg := range r.CredentialCommand {
			r.CredentialCommand[j] = getenv(arg)
		}
		for j, arg := range r.RefreshCommand {
			r.RefreshCommand[j] = getenv(arg)
		}
	}
	return c, nil
}

// ExpandPath resolves a ~ prefix using home. It errors when the path starts
// with ~/ but no home is available.
func ExpandPath(path, home string) (string, error) {
	if !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	if home == "" {
		return "", fmt.Errorf("path %q requires home directory but none is available", path)
	}
	return filepath.Join(home, path[2:]), nil
}

// Validate checks the expanded configuration.
func Validate(c Config) error {
	if c.ResolveTimeoutSec < 1 || c.ResolveTimeoutSec > MaxResolveTimeoutSec {
		return fmt.Errorf("config: resolve_timeout_sec must be 1..%d seconds (the caller stops waiting sooner)", MaxResolveTimeoutSec)
	}
	if c.MaxStaleSec < 0 || c.MaxStaleSec > MaxStaleSec {
		return fmt.Errorf("config: max_stale_sec must be 0..%d seconds", MaxStaleSec)
	}
	if c.MaxConcurrentResolutions < 1 || c.MaxConcurrentResolutions > MaxConcurrentResolutions {
		return fmt.Errorf("config: max_concurrent_resolutions must be 1..%d", MaxConcurrentResolutions)
	}
	if c.ListenTCP == "" && c.ListenUnix == "" && c.ListenPipe == "" {
		return fmt.Errorf("config: at least one of listen_tcp, listen_unix or listen_pipe must be set")
	}
	if c.RequirePeerSID != "" && c.ListenPipe == "" {
		return fmt.Errorf("config: require_peer_sid requires listen_pipe")
	}
	known := make(map[string]Credential)
	for i, credential := range c.Credentials {
		if credential.Name == "" || credential.Provider != "onepassword" ||
			!strings.HasPrefix(credential.SecretRef, "op://") || (!credential.Preload && credential.TTLSec <= 0) {
			return fmt.Errorf("config: credential[%d]: invalid name, provider, secret_ref or ttl_sec", i)
		}
		if _, exists := known[credential.Name]; exists {
			return fmt.Errorf("config: duplicate credential %q", credential.Name)
		}
		known[credential.Name] = credential
	}
	if len(c.Credentials) > 0 && c.OnePasswordTokenFile == "" {
		return fmt.Errorf("config: onepassword_token_file is required")
	}
	for i, r := range c.Routes {
		if err := validateRoute(i, r, known); err != nil {
			return err
		}
	}
	return nil
}

func validateRoute(index int, r Route, known map[string]Credential) error {
	if r.Path == "" {
		return fmt.Errorf("config: route[%d]: path is required", index)
	}
	if r.Upstream == "" && len(r.CredentialCommand) == 0 && r.Delivery != "env" {
		return fmt.Errorf("config: route[%d]: upstream or credential_command is required", index)
	}
	if r.Delivery == "" {
		if r.Credential != "" || len(r.Env) > 0 {
			return fmt.Errorf("config: route[%d]: delivery required", index)
		}
		return nil
	}
	if len(r.CredentialCommand) > 0 || len(r.RefreshCommand) > 0 {
		return fmt.Errorf("config: route[%d]: script commands conflict with delivery", index)
	}
	switch r.Delivery {
	case "header":
		return validateHeaderDelivery(index, r, known)
	case "env":
		return validateEnvDelivery(index, r, known)
	default:
		return fmt.Errorf("config: route[%d]: unknown delivery %q", index, r.Delivery)
	}
}

func validateHeaderDelivery(index int, r Route, known map[string]Credential) error {
	credential, exists := known[r.Credential]
	if !exists || r.Upstream == "" || r.Header == "" || !validHeader(r.Header) ||
		strings.ContainsAny(r.Prefix, "\r\n") || len(r.Env) > 0 {
		return fmt.Errorf("config: route[%d]: invalid header delivery", index)
	}
	if credential.Preload && len(r.RefreshOnStatus) > 0 {
		return fmt.Errorf("config: route[%d]: preloaded credential cannot refresh on upstream status", index)
	}
	return nil
}

func validateEnvDelivery(index int, r Route, known map[string]Credential) error {
	if r.Upstream != "" || r.Credential != "" || r.Header != "" || len(r.Env) == 0 {
		return fmt.Errorf("config: route[%d]: invalid env delivery", index)
	}
	for key, name := range r.Env {
		if _, exists := known[name]; key == "" || strings.ContainsAny(key, "=\x00\r\n") || !exists {
			return fmt.Errorf("config: route[%d]: invalid env mapping %q", index, key)
		}
	}
	return nil
}

func validHeader(s string) bool {
	return http.CanonicalHeaderKey(s) == s && !strings.ContainsAny(s, " \t\r\n:")
}

// ValidateClientIDs cross-checks allowed_client_ids against loaded token IDs.
func ValidateClientIDs(routes []Route, tokenIDs []string) error {
	known := make(map[string]bool, len(tokenIDs))
	for _, id := range tokenIDs {
		known[id] = true
	}
	for i, r := range routes {
		for _, id := range r.AllowedClientIDs {
			if !known[id] {
				return fmt.Errorf("config: route[%d] %s: allowed_client_ids %q does not match any token id", i, r.Path, id)
			}
		}
	}
	return nil
}

// ParseTokens parses the auth tokens file body. A bare line is an unnamed
// token; "<id>=<token>" names it.
func ParseTokens(data string) ([]Token, error) {
	var tokens []Token
	seen := make(map[string]bool)
	for lineNumber, line := range strings.Split(data, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		separator := strings.IndexByte(trimmed, '=')
		if separator < 0 {
			tokens = append(tokens, Token{Value: trimmed})
			continue
		}
		id := strings.TrimSpace(trimmed[:separator])
		value := strings.TrimSpace(trimmed[separator+1:])
		if id == "" || value == "" {
			return nil, fmt.Errorf("config: tokens file line %d: expected <id>=<token>", lineNumber+1)
		}
		if seen[id] {
			return nil, fmt.Errorf("config: tokens file line %d: duplicate token id %q", lineNumber+1, id)
		}
		seen[id] = true
		tokens = append(tokens, Token{ID: id, Value: value})
	}
	return tokens, nil
}
