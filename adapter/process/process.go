// Package process adapts local subprocess execution to port.ProcessRunner.
// It is the only place that starts a process on behalf of a provider.
package process

import (
	"bytes"
	"context"
	"errors"
	"os/exec"

	"github.com/takezoh/credproxy/internal/childproc"
	"github.com/takezoh/credproxy/port"
)

// Runner executes commands with the host process API.
type Runner struct{}

// New returns the system process runner.
func New() Runner { return Runner{} }

// Run executes one command and captures stdout, stderr, and the exit code.
func (Runner) Run(ctx context.Context, command port.Command) (port.Result, error) {
	cmd := exec.CommandContext(ctx, command.Path, command.Args...)
	childproc.NoWindow(cmd)
	if command.Dir != "" {
		cmd.Dir = command.Dir
	}
	if command.Env != nil {
		cmd.Env = command.Env
	}
	if command.Stdin != nil {
		cmd.Stdin = bytes.NewReader(command.Stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	result := port.Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: 0}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, &port.ExitError{Code: result.ExitCode, Err: err}
	}
	result.ExitCode = -1
	return result, err
}
