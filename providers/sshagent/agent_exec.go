package sshagent

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"time"

	"github.com/takezoh/credproxy/adapter/process"
	"github.com/takezoh/credproxy/internal/childproc"
	"github.com/takezoh/credproxy/port"
)

const (
	agentReadyTimeout = 5 * time.Second
	agentReadyPoll    = 50 * time.Millisecond
	maxLoggedStderr   = 2048
)

// execAgentFactory starts a real ssh-agent process and loads keys with ssh-add.
type execAgentFactory struct {
	runner port.ProcessRunner
}

// NewExecAgentFactory returns the system ssh-agent adapter.
func NewExecAgentFactory() AgentFactory {
	return execAgentFactory{runner: process.New()}
}

func (f execAgentFactory) Start(ctx context.Context, socketPath string) (Agent, error) {
	_ = os.Remove(socketPath)
	cmd := exec.CommandContext(ctx, "ssh-agent", "-D", "-a", socketPath)
	childproc.NoWindow(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("ssh-agent: %w", err)
	}
	if err := waitForSocket(socketPath, agentReadyTimeout, agentReadyPoll); err != nil {
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("ssh-agent socket not ready: %w", err)
	}
	return &execAgent{socketPath: socketPath, cmd: cmd, runner: f.runner}, nil
}

type execAgent struct {
	socketPath string
	cmd        *exec.Cmd
	runner     port.ProcessRunner
}

func (a *execAgent) SocketPath() string { return a.socketPath }

func (a *execAgent) AddKey(ctx context.Context, keyPath string) error {
	if _, err := os.Stat(keyPath); err != nil {
		return err
	}
	result, err := a.runner.Run(ctx, port.Command{
		Path: "ssh-add",
		Args: []string{keyPath},
		Env:  append(os.Environ(), "SSH_AUTH_SOCK="+a.socketPath),
	})
	if err != nil {
		return fmt.Errorf("ssh-add %s: %w (stderr: %s)", keyPath, err, truncateForLog(result.Stderr))
	}
	return nil
}

func (a *execAgent) Close() error {
	if a.cmd.Process != nil {
		_ = a.cmd.Process.Kill()
	}
	return os.Remove(a.socketPath)
}

func waitForSocket(path string, timeout, poll time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", path, poll)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		time.Sleep(poll)
	}
	return fmt.Errorf("timed out after %s", timeout)
}

func truncateForLog(data []byte) string {
	if len(data) <= maxLoggedStderr {
		return string(data)
	}
	return string(data[:maxLoggedStderr]) + "...(truncated)"
}
