//go:build windows

package listener

import (
	"net"

	"github.com/takezoh/credproxy/internal/nativeipc"
)

// Pipe binds a Windows named pipe.
func (System) Pipe(path, peerSID string) (net.Listener, error) {
	return nativeipc.ListenPipe(path, peerSID)
}
