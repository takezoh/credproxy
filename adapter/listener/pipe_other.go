//go:build !windows

package listener

import (
	"fmt"
	"net"
)

// Pipe is unsupported outside Windows.
func (System) Pipe(path, _ string) (net.Listener, error) {
	return nil, fmt.Errorf("credproxy: named pipes are unsupported on this platform: %s", path)
}
