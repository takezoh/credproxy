// Package sshagent implements a container.Provider that injects an ephemeral
// SSH agent into containers. An ssh-agent is spawned, loaded with only the
// listed keys, and its socket is injected. The container can sign but never
// sees private keys.
package sshagent

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/takezoh/credproxy/container"
	credproxylib "github.com/takezoh/credproxy/credproxy"
)

// Agent is one ephemeral ssh-agent process and its socket.
type Agent interface {
	SocketPath() string
	AddKey(ctx context.Context, keyPath string) error
	Close() error
}

// AgentFactory starts an agent bound to socketPath.
type AgentFactory interface {
	Start(ctx context.Context, socketPath string) (Agent, error)
}

// Config holds path configuration for the sshagent spec builder.
type Config struct {
	// RunBase is the parent of per-project run directories on the host.
	RunBase string
	// ContainerRunDir is the mount target inside the container (e.g. /run/credproxy).
	ContainerRunDir string
}

// SpecBuilder implements container.Provider for SSH agent forwarding.
type SpecBuilder struct {
	ctx     context.Context
	cfg     Config
	keysFor func(projectPath string) []string
	agents  AgentFactory

	mu     sync.Mutex
	active map[string]Agent // projectPath → agent
}

// NewSpecBuilder creates a SpecBuilder backed by the system ssh-agent process.
func NewSpecBuilder(ctx context.Context, cfg Config, keysFor func(string) []string) *SpecBuilder {
	return NewSpecBuilderWithAgents(ctx, cfg, keysFor, NewExecAgentFactory())
}

// NewSpecBuilderWithAgents creates a SpecBuilder with an explicit agent factory.
func NewSpecBuilderWithAgents(ctx context.Context, cfg Config, keysFor func(string) []string, agents AgentFactory) *SpecBuilder {
	b := &SpecBuilder{
		ctx:     ctx,
		cfg:     cfg,
		keysFor: keysFor,
		agents:  agents,
		active:  map[string]Agent{},
	}
	go b.watchShutdown(ctx)
	return b
}

func (b *SpecBuilder) Name() string { return "sshagent" }

// Materialize is a no-op for sshagent: credential access is mediated by an
// ephemeral ssh-agent subprocess bound to a Unix socket exposed via
// ContainerSpec's Mounts, not by a host-side credential file this provider
// writes. See container.Provider docs for the Materialize contract.
func (b *SpecBuilder) Materialize(_ context.Context, _ string) error { return nil }

// Init creates RunBase.
func (b *SpecBuilder) Init() error {
	return os.MkdirAll(b.cfg.RunBase, 0o700)
}

// Routes returns nil; this provider uses sockets, not HTTP routes.
func (b *SpecBuilder) Routes() []credproxylib.Route { return nil }

// ContainerSpec implements container.Provider.
// Returns zero Spec when keysFor returns no keys for projectPath.
func (b *SpecBuilder) ContainerSpec(_ context.Context, projectPath string) (container.Spec, error) {
	keys := b.keysFor(projectPath)
	if len(keys) == 0 {
		return container.Spec{}, nil
	}
	expanded := make([]string, 0, len(keys))
	for _, key := range keys {
		expanded = append(expanded, expandHome(key))
	}
	return b.keysSpec(projectPath, expanded)
}

func (b *SpecBuilder) keysSpec(projectPath string, keys []string) (container.Spec, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.active[projectPath]; !ok {
		agent, err := b.startAgent(projectPath)
		if err != nil {
			return container.Spec{}, fmt.Errorf("sshagent: spawn agent: %w", err)
		}
		for _, key := range keys {
			if err := agent.AddKey(b.ctx, key); err != nil {
				slog.Warn("sshagent: key skipped", "path", key)
			}
		}
		b.active[projectPath] = agent
	}
	return container.Spec{
		Env: map[string]string{"SSH_AUTH_SOCK": b.cfg.ContainerRunDir + "/agent.sock"},
	}, nil
}

func (b *SpecBuilder) startAgent(projectPath string) (Agent, error) {
	projectRunDir := filepath.Join(b.cfg.RunBase, container.ProjectRunHash(projectPath))
	if err := os.MkdirAll(projectRunDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir run dir: %w", err)
	}
	return b.agents.Start(b.ctx, filepath.Join(projectRunDir, "agent.sock"))
}

func (b *SpecBuilder) watchShutdown(ctx context.Context) {
	<-ctx.Done()
	b.mu.Lock()
	defer b.mu.Unlock()
	for project, agent := range b.active {
		_ = agent.Close()
		delete(b.active, project)
	}
}

// expandHome expands a leading "~/" to the user's home directory.
func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, path[2:])
	}
	return path
}
