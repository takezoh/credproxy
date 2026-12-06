package script

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/takezoh/credproxy/adapter/clock"
	"github.com/takezoh/credproxy/adapter/process"
	"github.com/takezoh/credproxy/core/failure"
	"github.com/takezoh/credproxy/credproxy"
	"github.com/takezoh/credproxy/port"
)

const defaultSafety = 30 * time.Second

// maxLoggedStderr bounds hook stderr embedded into server-side error strings.
const maxLoggedStderr = 2048

func truncateForLog(b []byte) string {
	if len(b) <= maxLoggedStderr {
		return string(b)
	}
	return string(b[:maxLoggedStderr]) + "...(truncated)"
}

// hookRequest is the JSON structure sent to hook subprocesses on stdin.
type hookRequest struct {
	Action  string      `json:"action"`
	Route   string      `json:"route"`
	Request hookReqInfo `json:"request"`
	Context hookCtx     `json:"context"`
}

type hookReqInfo struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Host   string `json:"host"`
}

type hookCtx struct {
	Client      string `json:"client,omitempty"`
	ProjectPath string `json:"project_path,omitempty"`
}

// hookResponse is the JSON structure parsed from hook subprocess stdout.
type hookResponse struct {
	Headers       map[string]string `json:"headers"`
	AppendHeaders map[string]string `json:"append_headers"`
	Query         map[string]string `json:"query"`
	ExpiresInSec  int               `json:"expires_in_sec"`
	BodyReplace   json.RawMessage   `json:"body_replace,omitempty"`
}

// Ports are the host facilities this provider consumes.
type Ports struct {
	Runner port.ProcessRunner
	Clock  port.Clock
}

// DefaultPorts returns the system-backed ports.
func DefaultPorts() Ports {
	return Ports{Runner: process.New(), Clock: clock.System{}}
}

// Provider implements credproxy.Provider by executing hook scripts.
// It is safe for concurrent use.
type Provider struct {
	routeName  string
	getCmd     []string
	refreshCmd []string
	timeout    time.Duration
	safety     time.Duration
	cache      ttlCache
	runner     port.ProcessRunner
	clock      port.Clock
}

// New creates a ScriptProvider for routeName.
// getCmd is executed on Get(), refreshCmd on Refresh().
// timeout is applied per subprocess execution.
func New(routeName string, getCmd, refreshCmd []string, timeout time.Duration) *Provider {
	return NewWithPorts(routeName, getCmd, refreshCmd, timeout, DefaultPorts())
}

// NewWithPorts creates a Provider with explicit host ports.
func NewWithPorts(routeName string, getCmd, refreshCmd []string, timeout time.Duration, ports Ports) *Provider {
	if ports.Runner == nil {
		ports.Runner = process.New()
	}
	if ports.Clock == nil {
		ports.Clock = clock.System{}
	}
	return &Provider{
		routeName:  routeName,
		getCmd:     getCmd,
		refreshCmd: refreshCmd,
		timeout:    timeout,
		safety:     defaultSafety,
		runner:     ports.Runner,
		clock:      ports.Clock,
	}
}

func (p *Provider) Get(ctx context.Context, req credproxy.Request) (*credproxy.Injection, error) {
	if inj, ok := p.cache.get(p.clock.Now()); ok {
		return inj, nil
	}
	return p.cache.do(p.routeName+":get", func() (*credproxy.Injection, time.Time, error) {
		return p.run(ctx, "get", req, p.getCmd)
	})
}

func (p *Provider) Refresh(ctx context.Context, req credproxy.Request) (*credproxy.Injection, error) {
	p.cache.invalidate()
	cmd := p.refreshCmd
	if len(cmd) == 0 {
		cmd = p.getCmd
	}
	return p.cache.do(p.routeName+":refresh", func() (*credproxy.Injection, time.Time, error) {
		return p.run(ctx, "refresh", req, cmd)
	})
}

func (p *Provider) run(ctx context.Context, action string, req credproxy.Request, cmd []string) (*credproxy.Injection, time.Time, error) {
	if len(cmd) == 0 {
		return &credproxy.Injection{}, time.Time{}, nil
	}

	tCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	stdin, err := buildHookRequest(action, p.routeName, req)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("script: %w", err)
	}

	result, err := p.runner.Run(tCtx, port.Command{Path: cmd[0], Args: cmd[1:], Stdin: stdin})
	if err != nil {
		return nil, time.Time{}, p.processFailure(cmd, result, err)
	}
	if len(bytes.TrimSpace(result.Stdout)) == 0 {
		return nil, time.Time{}, failure.New(failure.KindEmpty, "script "+cmd[0], nil).WithReason("hook_empty_response")
	}
	inj, cacheUntil, err := parseHookResponse(result.Stdout, p.clock.Now(), p.safety)
	if err != nil {
		return nil, time.Time{}, failure.New(failure.KindMalformed, "script "+cmd[0], err).WithReason("hook_malformed_response")
	}
	return inj, cacheUntil, nil
}

func (p *Provider) processFailure(cmd []string, result port.Result, err error) error {
	detail := fmt.Errorf("script %v: %w (stderr: %s)", cmd, err, truncateForLog(result.Stderr))
	if reason, ok := parseReason(result.Stderr); ok {
		return &credproxy.ReasonError{Reason: reason, Err: detail}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return failure.New(failure.KindTimeout, "script "+cmd[0], detail).WithReason("hook_timeout")
	}
	return failure.New(failure.KindProvider, "script "+cmd[0], detail)
}
