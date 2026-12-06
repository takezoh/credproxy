package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// defaultCredentialTTLSec is the daemon-owned cache lifetime for credentials.
const defaultCredentialTTLSec = 60 * 60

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

type Credential struct {
	Name      string `toml:"name"`
	Provider  string `toml:"provider"`
	SecretRef string `toml:"secret_ref"`
	Preload   bool   `toml:"preload"`
	TTLSec    int    `toml:"ttl_sec"`
}

// Route maps an incoming path prefix to an upstream and hook script commands.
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

// Load reads, expands, and validates configuration from path.
func Load(path string) (*Config, error) {
	cfg := &Config{LogLevel: "info"}
	md, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, fmt.Errorf("config: decode %s: %w", path, err)
	}
	// Both are daemon-wide and required: an implicit timeout or stale window is
	// exactly the kind of behavior this file must not hide.
	if !md.IsDefined("resolve_timeout_sec") {
		return nil, fmt.Errorf("config: resolve_timeout_sec is required (seconds, 1..%d)", maxResolveTimeoutSec)
	}
	if !md.IsDefined("max_stale_sec") {
		return nil, fmt.Errorf("config: max_stale_sec is required (0 never serves an expired value)")
	}
	if !md.IsDefined("max_concurrent_resolutions") {
		return nil, fmt.Errorf("config: max_concurrent_resolutions is required (1..%d)", maxConcurrentResolutions)
	}
	if cfg.ListenTCP == "" && cfg.ListenUnix == "" && cfg.ListenPipe == "" {
		defaultPipe, err := defaultListenPipe()
		if err != nil {
			return nil, fmt.Errorf("config: default named-pipe listener: %w", err)
		}
		cfg.ListenPipe = defaultPipe
	}
	for i := range cfg.Credentials {
		if cfg.Credentials[i].TTLSec == 0 {
			cfg.Credentials[i].TTLSec = defaultCredentialTTLSec
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "" // expandPath will error on ~/... paths
	}
	e := envFuncs{getenv: os.ExpandEnv, home: home}
	expanded, err := expand(*cfg, e)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &expanded, validate(expanded)
}

// Token is one entry of the auth tokens file.
type Token struct {
	// ID is the client name from "<id>=<token>" lines; empty for bare token
	// lines (the caller assigns a positional fallback). Only named tokens can
	// be referenced from allowed_client_ids.
	ID    string
	Value string
}

// LoadTokens reads bearer tokens from the file, one per line.
// A line may name its client as "<id>=<token>"; bare lines stay unnamed.
func LoadTokens(path string) ([]Token, error) {
	home, _ := os.UserHomeDir()
	p, err := expandPath(os.ExpandEnv(path), home)
	if err != nil {
		return nil, fmt.Errorf("config: tokens file: %w", err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("config: tokens file %s: %w", p, err)
	}
	return parseTokens(string(data))
}

// parseTokens parses the tokens file body (pure).
func parseTokens(data string) ([]Token, error) {
	var tokens []Token
	seen := make(map[string]bool)
	for n, line := range strings.Split(data, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		i := strings.IndexByte(t, '=')
		if i < 0 {
			tokens = append(tokens, Token{Value: t})
			continue
		}
		id := strings.TrimSpace(t[:i])
		value := strings.TrimSpace(t[i+1:])
		if id == "" || value == "" {
			return nil, fmt.Errorf("config: tokens file line %d: expected <id>=<token>", n+1)
		}
		if seen[id] {
			return nil, fmt.Errorf("config: tokens file line %d: duplicate token id %q", n+1, id)
		}
		seen[id] = true
		tokens = append(tokens, Token{ID: id, Value: value})
	}
	return tokens, nil
}
