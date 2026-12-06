package sshagent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeAgent struct {
	mu     sync.Mutex
	socket string
	keys   []string
	closed bool
}

func (a *fakeAgent) SocketPath() string { return a.socket }

func (a *fakeAgent) AddKey(_ context.Context, keyPath string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.keys = append(a.keys, keyPath)
	return nil
}

func (a *fakeAgent) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	return nil
}

type fakeAgentFactory struct {
	mu     sync.Mutex
	starts int
	agent  *fakeAgent
	err    error
}

func (f *fakeAgentFactory) Start(_ context.Context, socketPath string) (Agent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if f.err != nil {
		return nil, f.err
	}
	f.agent = &fakeAgent{socket: socketPath}
	return f.agent, nil
}

func (f *fakeAgentFactory) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts
}

func TestSpecBuilderUsesAgentPort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	factory := &fakeAgentFactory{}
	builder := NewSpecBuilderWithAgents(ctx, Config{RunBase: t.TempDir(), ContainerRunDir: "/run/credproxy"},
		func(string) []string { return []string{"/keys/id_dummy"} }, factory)

	for i := 0; i < 2; i++ {
		spec, err := builder.ContainerSpec(context.Background(), "/proj")
		if err != nil {
			t.Fatalf("ContainerSpec: %v", err)
		}
		if spec.Env["SSH_AUTH_SOCK"] != "/run/credproxy/agent.sock" {
			t.Errorf("SSH_AUTH_SOCK = %q", spec.Env["SSH_AUTH_SOCK"])
		}
	}
	if factory.startCount() != 1 {
		t.Fatalf("agent starts = %d, want 1", factory.startCount())
	}
	factory.mu.Lock()
	agent := factory.agent
	factory.mu.Unlock()
	agent.mu.Lock()
	if len(agent.keys) != 1 || agent.keys[0] != "/keys/id_dummy" {
		t.Errorf("keys = %v", agent.keys)
	}
	agent.mu.Unlock()

	cancel()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		agent.mu.Lock()
		closed := agent.closed
		agent.mu.Unlock()
		if closed {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("agent was not closed on shutdown")
}

func TestSpecBuilderAgentStartFailure(t *testing.T) {
	builder := NewSpecBuilderWithAgents(context.Background(),
		Config{RunBase: t.TempDir(), ContainerRunDir: "/run/credproxy"},
		func(string) []string { return []string{"/keys/id_dummy"} },
		&fakeAgentFactory{err: errors.New("spawn refused")})
	if _, err := builder.ContainerSpec(context.Background(), "/proj"); err == nil {
		t.Fatal("expected a spawn error")
	}
}

func TestSpecBuilderNoKeysDoesNotStartAgent(t *testing.T) {
	factory := &fakeAgentFactory{}
	builder := NewSpecBuilderWithAgents(context.Background(),
		Config{RunBase: t.TempDir(), ContainerRunDir: "/run/credproxy"},
		func(string) []string { return nil }, factory)
	spec, err := builder.ContainerSpec(context.Background(), "/proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.Env) != 0 || factory.startCount() != 0 {
		t.Fatalf("spec=%+v starts=%d", spec, factory.startCount())
	}
}
