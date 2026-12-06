//go:build windows

package credproxy

import "net"

const peerCredSupported = false
const peerSIDSupported = true

func peerUIDIsCurrent(peerCred) bool { return false }

func peerCredOf(*net.UnixConn) (peerCred, error) {
	return peerCred{}, errPeerCredUnsupported
}
