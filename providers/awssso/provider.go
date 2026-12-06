package awssso

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/takezoh/credproxy/adapter/clock"
	"github.com/takezoh/credproxy/adapter/file"
	"github.com/takezoh/credproxy/adapter/process"
	"github.com/takezoh/credproxy/core/failure"
	credproxylib "github.com/takezoh/credproxy/credproxy"
	"github.com/takezoh/credproxy/port"
)

// RoutePath is the proxy path prefix served by this provider.
const RoutePath = "/aws-credentials"

// processCredentials is the JSON format required by credential_process.
type processCredentials struct {
	Version         int    `json:"Version"`
	AccessKeyId     string `json:"AccessKeyId"`
	SecretAccessKey string `json:"SecretAccessKey"`
	SessionToken    string `json:"SessionToken,omitempty"`
	Expiration      string `json:"Expiration,omitempty"`
}

type cachedCreds struct {
	body    []byte
	expires time.Time
}

// Ports are the host facilities this provider consumes. Tests replace them
// with fakes; production uses the system adapters.
type Ports struct {
	Clock   port.Clock
	Runner  port.ProcessRunner
	Files   port.Files
	HomeDir func() (string, error)
}

// DefaultPorts returns the system-backed ports.
func DefaultPorts() Ports {
	return Ports{
		Clock:   clock.System{},
		Runner:  process.New(),
		Files:   file.New(),
		HomeDir: os.UserHomeDir,
	}
}

// Provider implements credproxylib.Provider for AWS SSO.
// It obtains temporary credentials per profile and serves them as a
// credential_process-compatible JSON body (BodyReplace).
type Provider struct {
	mu      sync.Mutex
	cache   map[string]*cachedCreds        // keyed by profile name ("" = default)
	allowed map[string]map[string]struct{} // projectID → set of allowed profile keys

	clock         port.Clock
	runner        port.ProcessRunner
	files         port.Files
	homeDir       func() (string, error)
	refreshMargin time.Duration
}

const defaultRefreshMargin = 60 * time.Second

// New creates a Provider with an empty per-project allowlist.
func New() *Provider { return NewWithPorts(DefaultPorts()) }

// NewWithPorts creates a Provider with explicit host ports.
func NewWithPorts(ports Ports) *Provider {
	if ports.Clock == nil {
		ports.Clock = clock.System{}
	}
	if ports.Runner == nil {
		ports.Runner = process.New()
	}
	if ports.Files == nil {
		ports.Files = file.New()
	}
	if ports.HomeDir == nil {
		ports.HomeDir = os.UserHomeDir
	}
	return &Provider{
		cache:         make(map[string]*cachedCreds),
		allowed:       make(map[string]map[string]struct{}),
		clock:         ports.Clock,
		runner:        ports.Runner,
		files:         ports.Files,
		homeDir:       ports.HomeDir,
		refreshMargin: defaultRefreshMargin,
	}
}

// SetAllowedProfiles replaces the profile allowlist for projectID.
func (p *Provider) SetAllowedProfiles(projectID string, profiles []string) {
	set := make(map[string]struct{}, len(profiles))
	for _, name := range profiles {
		set[allowKey(name)] = struct{}{}
	}
	p.mu.Lock()
	p.allowed[projectID] = set
	p.mu.Unlock()
}

func allowKey(profile string) string {
	if profile == "" {
		return "default"
	}
	return profile
}

func (p *Provider) Get(ctx context.Context, req credproxylib.Request) (*credproxylib.Injection, error) {
	projectID := req.Metadata["token_id"]
	profile := profileFromPath(req.Path)
	key := allowKey(profile)

	p.mu.Lock()
	set, hasProject := p.allowed[projectID]
	if !hasProject {
		p.mu.Unlock()
		return nil, failure.New(failure.KindAuth, "awssso", fmt.Errorf("no allowlist for project %q", projectID)).WithReason("aws_project_unknown")
	}
	_, allowed := set[key]
	if cached := p.cache[profile]; cached != nil && p.clock.Now().Add(p.refreshMargin).Before(cached.expires) {
		body := cached.body
		p.mu.Unlock()
		return &credproxylib.Injection{BodyReplace: body}, nil
	}
	p.mu.Unlock()
	if !allowed {
		return nil, failure.New(failure.KindAuth, "awssso", fmt.Errorf("profile %q not allowed for project %q", key, projectID)).WithReason("aws_profile_denied")
	}
	return p.fetch(ctx, profile)
}

func (p *Provider) Refresh(ctx context.Context, req credproxylib.Request) (*credproxylib.Injection, error) {
	projectID := req.Metadata["token_id"]
	profile := profileFromPath(req.Path)
	key := allowKey(profile)

	p.mu.Lock()
	set, hasProject := p.allowed[projectID]
	allowed := false
	if hasProject {
		_, allowed = set[key]
		if allowed {
			delete(p.cache, profile)
		}
	}
	p.mu.Unlock()
	if !hasProject {
		return nil, failure.New(failure.KindAuth, "awssso", fmt.Errorf("no allowlist for project %q", projectID)).WithReason("aws_project_unknown")
	}
	if !allowed {
		return nil, failure.New(failure.KindAuth, "awssso", fmt.Errorf("profile %q not allowed for project %q", key, projectID)).WithReason("aws_profile_denied")
	}
	return p.fetch(ctx, profile)
}

func (p *Provider) fetch(ctx context.Context, profile string) (*credproxylib.Injection, error) {
	creds, expires, err := p.obtainCredentials(ctx, profile)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(creds)
	if err != nil {
		return nil, failure.New(failure.KindMalformed, "awssso marshal", err)
	}
	p.mu.Lock()
	p.cache[profile] = &cachedCreds{body: body, expires: expires}
	p.mu.Unlock()
	return &credproxylib.Injection{BodyReplace: body, ExpiresAt: expires}, nil
}

func profileFromPath(path string) string {
	profile := strings.TrimPrefix(path, "/")
	if profile == "default" {
		return ""
	}
	return profile
}

func (p *Provider) obtainCredentials(ctx context.Context, profile string) (processCredentials, time.Time, error) {
	creds, expires, exportErr := p.exportCredentials(ctx, profile)
	if exportErr == nil {
		return creds, expires, nil
	}
	// The CLI can fail while a cached SSO session still works, so the fallback
	// is part of the existing behavior and is kept even for classified errors.
	creds, expires, ssoErr := p.ssoCredentials(ctx)
	if ssoErr == nil {
		return creds, expires, nil
	}
	return processCredentials{}, time.Time{}, ssoErr
}

func (p *Provider) exportCredentials(ctx context.Context, profile string) (processCredentials, time.Time, error) {
	args := []string{"configure", "export-credentials", "--format", "process"}
	if profile != "" {
		args = append(args, "--profile", profile)
	}
	result, err := p.runner.Run(ctx, port.Command{Path: "aws", Args: args})
	if err != nil {
		return processCredentials{}, time.Time{}, processFailure("aws export-credentials", result, err)
	}
	if len(bytes.TrimSpace(result.Stdout)) == 0 {
		return processCredentials{}, time.Time{}, failure.New(failure.KindEmpty, "aws export-credentials", nil).WithReason("aws_credentials_empty")
	}
	var raw struct {
		AccessKeyId     string `json:"AccessKeyId"`
		SecretAccessKey string `json:"SecretAccessKey"`
		SessionToken    string `json:"SessionToken"`
		Expiration      string `json:"Expiration"`
	}
	if err := json.Unmarshal(result.Stdout, &raw); err != nil {
		return processCredentials{}, time.Time{}, failure.New(failure.KindMalformed, "aws export-credentials", err)
	}
	if raw.AccessKeyId == "" {
		return processCredentials{}, time.Time{}, failure.New(failure.KindEmpty, "aws export-credentials", nil).WithReason("aws_credentials_empty")
	}
	creds := processCredentials{
		Version:         1,
		AccessKeyId:     raw.AccessKeyId,
		SecretAccessKey: raw.SecretAccessKey,
		SessionToken:    raw.SessionToken,
		Expiration:      raw.Expiration,
	}
	return creds, parseExpiration(raw.Expiration), nil
}

func (p *Provider) ssoCredentials(ctx context.Context) (processCredentials, time.Time, error) {
	home, err := p.homeDir()
	if err != nil {
		return processCredentials{}, time.Time{}, failure.New(failure.KindProvider, "aws sso home", err)
	}
	cacheDir := filepath.Join(home, ".aws", "sso", "cache")
	entries, err := p.files.ReadDir(cacheDir)
	if err != nil {
		return processCredentials{}, time.Time{}, failure.New(failure.KindAuth, "aws sso cache", fmt.Errorf("no valid SSO session found; run `aws sso login`")).WithReason("aws_sso_login_required")
	}
	now := p.clock.Now()
	for _, entry := range entries {
		creds, expires, ok := p.credentialsFromCacheEntry(ctx, cacheDir, entry, now)
		if ok {
			return creds, expires, nil
		}
	}
	return processCredentials{}, time.Time{}, failure.New(failure.KindAuth, "aws sso cache", fmt.Errorf("no valid SSO session found; run `aws sso login`")).WithReason("aws_sso_login_required")
}

func (p *Provider) credentialsFromCacheEntry(ctx context.Context, cacheDir string, entry os.DirEntry, now time.Time) (processCredentials, time.Time, bool) {
	if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
		return processCredentials{}, time.Time{}, false
	}
	data, err := p.files.ReadFile(filepath.Join(cacheDir, entry.Name()))
	if err != nil {
		return processCredentials{}, time.Time{}, false
	}
	var token struct {
		AccessToken string `json:"accessToken"`
		ExpiresAt   string `json:"expiresAt"`
		AccountId   string `json:"accountId"`
		RoleName    string `json:"roleName"`
	}
	if err := json.Unmarshal(data, &token); err != nil {
		return processCredentials{}, time.Time{}, false
	}
	if token.AccessToken == "" || token.AccountId == "" || token.RoleName == "" {
		return processCredentials{}, time.Time{}, false
	}
	expiry := parseExpiration(token.ExpiresAt)
	if !expiry.IsZero() && expiry.Before(now) {
		return processCredentials{}, time.Time{}, false
	}
	creds, expires, err := p.getRoleCredentials(ctx, token.AccountId, token.RoleName, token.AccessToken)
	if err != nil {
		return processCredentials{}, time.Time{}, false
	}
	return creds, expires, true
}

func (p *Provider) getRoleCredentials(ctx context.Context, accountID, roleName, accessToken string) (processCredentials, time.Time, error) {
	result, err := p.runner.Run(ctx, port.Command{Path: "aws", Args: []string{
		"sso", "get-role-credentials",
		"--account-id", accountID,
		"--role-name", roleName,
		"--access-token", accessToken,
		"--output", "json",
	}})
	if err != nil {
		return processCredentials{}, time.Time{}, processFailure("aws sso get-role-credentials", result, err)
	}
	if len(bytes.TrimSpace(result.Stdout)) == 0 {
		return processCredentials{}, time.Time{}, failure.New(failure.KindEmpty, "aws sso get-role-credentials", nil).WithReason("aws_credentials_empty")
	}
	var response struct {
		RoleCredentials struct {
			AccessKeyId     string `json:"accessKeyId"`
			SecretAccessKey string `json:"secretAccessKey"`
			SessionToken    string `json:"sessionToken"`
			Expiration      int64  `json:"expiration"`
		} `json:"roleCredentials"`
	}
	if err := json.Unmarshal(result.Stdout, &response); err != nil {
		return processCredentials{}, time.Time{}, failure.New(failure.KindMalformed, "aws sso get-role-credentials", err)
	}
	rc := response.RoleCredentials
	if rc.AccessKeyId == "" {
		return processCredentials{}, time.Time{}, failure.New(failure.KindEmpty, "aws sso get-role-credentials", nil).WithReason("aws_credentials_empty")
	}
	var expires time.Time
	expiration := ""
	if rc.Expiration > 0 {
		expires = time.UnixMilli(rc.Expiration)
		expiration = expires.UTC().Format(time.RFC3339)
	}
	return processCredentials{
		Version:         1,
		AccessKeyId:     rc.AccessKeyId,
		SecretAccessKey: rc.SecretAccessKey,
		SessionToken:    rc.SessionToken,
		Expiration:      expiration,
	}, expires, nil
}

func processFailure(op string, result port.Result, err error) error {
	kind := failure.KindProvider
	if looksLikeAuthFailure(result.Stderr) {
		kind = failure.KindAuth
	}
	return failure.New(kind, op, err)
}

func looksLikeAuthFailure(stderr []byte) bool {
	message := strings.ToLower(string(bytes.TrimSpace(stderr)))
	for _, marker := range []string{"expired", "login", "unauthorized", "not authorized", "invalid token"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func parseExpiration(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
