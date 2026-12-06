// Package config adapts TOML files and the host environment to the pure
// configuration schema and rules in core/config.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"

	coreconfig "github.com/takezoh/credproxy/core/config"
)

const (
	defaultCredentialTTLSec  = coreconfig.DefaultCredentialTTLSec
	maxResolveTimeoutSec     = coreconfig.MaxResolveTimeoutSec
	maxStaleSec              = coreconfig.MaxStaleSec
	maxConcurrentResolutions = coreconfig.MaxConcurrentResolutions
)

// Config is the root configuration for credproxyd.
type Config = coreconfig.Config

// Credential declares one resolvable secret.
type Credential = coreconfig.Credential

// Route maps an incoming path prefix to an upstream and delivery.
type Route = coreconfig.Route

// Token is one entry of the auth tokens file.
type Token = coreconfig.Token

// Load reads, expands, and validates configuration from path.
func Load(path string) (*Config, error) {
	cfg := &Config{LogLevel: "info"}
	metadata, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, fmt.Errorf("config: decode %s: %w", path, err)
	}
	if unknown := metadata.Undecoded(); len(unknown) > 0 {
		return nil, fmt.Errorf("config: unknown keys: %s", formatKeys(unknown))
	}
	if err := requireDaemonWide(metadata); err != nil {
		return nil, err
	}
	if err := applyListenerDefault(cfg); err != nil {
		return nil, err
	}
	coreconfig.ApplyDefaults(cfg)
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	expanded, err := coreconfig.Expand(*cfg, os.ExpandEnv, home)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &expanded, coreconfig.Validate(expanded)
}

func requireDaemonWide(metadata toml.MetaData) error {
	// Both are daemon-wide and required: an implicit timeout or stale window is
	// exactly the kind of behavior this file must not hide.
	if !metadata.IsDefined("resolve_timeout_sec") {
		return fmt.Errorf("config: resolve_timeout_sec is required (seconds, 1..%d)", maxResolveTimeoutSec)
	}
	if !metadata.IsDefined("max_stale_sec") {
		return fmt.Errorf("config: max_stale_sec is required (0 never serves an expired value)")
	}
	if !metadata.IsDefined("max_concurrent_resolutions") {
		return fmt.Errorf("config: max_concurrent_resolutions is required (1..%d)", maxConcurrentResolutions)
	}
	return nil
}

func applyListenerDefault(cfg *Config) error {
	if cfg.ListenTCP != "" || cfg.ListenUnix != "" || cfg.ListenPipe != "" {
		return nil
	}
	defaultPipe, err := defaultListenPipe()
	if err != nil {
		return fmt.Errorf("config: default named-pipe listener: %w", err)
	}
	cfg.ListenPipe = defaultPipe
	return nil
}

func formatKeys(keys []toml.Key) string {
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = key.String()
	}
	return strings.Join(names, ", ")
}

// LoadTokens reads bearer tokens from the file, one per line.
// A line may name its client as "<id>=<token>"; bare lines stay unnamed.
func LoadTokens(path string) ([]Token, error) {
	home, _ := os.UserHomeDir()
	expanded, err := coreconfig.ExpandPath(os.ExpandEnv(path), home)
	if err != nil {
		return nil, fmt.Errorf("config: tokens file: %w", err)
	}
	data, err := os.ReadFile(expanded)
	if err != nil {
		return nil, fmt.Errorf("config: tokens file %s: %w", expanded, err)
	}
	return coreconfig.ParseTokens(string(data))
}

// ValidateClientIDs cross-checks allowed_client_ids against loaded token IDs.
func ValidateClientIDs(routes []Route, tokenIDs []string) error {
	return coreconfig.ValidateClientIDs(routes, tokenIDs)
}

// expandPath is retained for package tests; see core/config.ExpandPath.
func expandPath(path, home string) (string, error) {
	return coreconfig.ExpandPath(path, home)
}

// parseTokens is retained for package tests; see core/config.ParseTokens.
func parseTokens(data string) ([]Token, error) {
	return coreconfig.ParseTokens(data)
}

// validate is retained for package tests; see core/config.Validate.
func validate(c Config) error {
	return coreconfig.Validate(c)
}
