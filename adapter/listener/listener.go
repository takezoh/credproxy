// Package listener adapts host transports to port.Listeners.
package listener

import (
	"fmt"
	"net"
	"os"

	"github.com/takezoh/credproxy/port"
)

const defaultUnixMode = 0o600

// System opens TCP, Unix-socket, and named-pipe listeners.
type System struct{}

// New returns the host listener adapter.
func New() System { return System{} }

// TCP listens on addr and returns the bound listener.
func (System) TCP(addr string) (net.Listener, error) {
	return net.Listen("tcp", addr)
}

// Unix binds path with mode, replacing only a stale socket.
func (System) Unix(path string, mode os.FileMode) (net.Listener, error) {
	if path == "" {
		return nil, fmt.Errorf("listener: unix socket path is empty")
	}
	if info, err := os.Stat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("listen unix %s: path exists and is not a socket", path)
		}
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", path, err)
	}
	if mode == 0 {
		mode = defaultUnixMode
	}
	if err := os.Chmod(path, mode); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("chmod unix %s: %w", path, err)
	}
	return ln, nil
}

var _ port.Listeners = System{}
