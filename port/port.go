// Package port defines the interfaces through which host facilities enter the
// broker. Implementations live in adapter; decision logic never does.
package port

import (
	"context"
	"net"
	"os"
	"time"
)

// Clock supplies the current time.
type Clock interface {
	Now() time.Time
}

// Command is one process invocation. It carries no credential values beyond
// what the caller deliberately places in Stdin or Env.
type Command struct {
	Path  string
	Args  []string
	Stdin []byte
	Env   []string
	Dir   string
}

// Result is the observable outcome of a process invocation. Stdout and Stderr
// stay in memory and are never logged wholesale by callers.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// ProcessRunner executes a local process.
type ProcessRunner interface {
	Run(ctx context.Context, command Command) (Result, error)
}

// ExitError reports a non-zero process exit. It deliberately does not embed
// stderr; the caller already has Result and decides what may be logged.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err == nil {
		return "process exited with a non-zero status"
	}
	return e.Err.Error()
}

func (e *ExitError) Unwrap() error { return e.Err }

// Listeners opens the transports the broker serves on.
type Listeners interface {
	TCP(addr string) (net.Listener, error)
	Unix(path string, mode os.FileMode) (net.Listener, error)
	Pipe(path, peerSID string) (net.Listener, error)
}

// TokenSource reads a protected credential-store token.
type TokenSource interface {
	Read(ctx context.Context) (string, error)
}

// Files is the host filesystem surface used by adapters that read or write
// credential material.
type Files interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, mode os.FileMode) error
	MkdirAll(path string, mode os.FileMode) error
	Stat(name string) (os.FileInfo, error)
	Remove(name string) error
	Rename(oldPath, newPath string) error
	ReadDir(name string) ([]os.DirEntry, error)
}
