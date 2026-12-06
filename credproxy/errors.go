package credproxy

import (
	"errors"

	"github.com/takezoh/credproxy/core/failure"
)

// errPeerCredUnsupported is returned by peerCredOf on platforms without a
// peer-credential syscall. New refuses RequireSamePeerUID there (fail-closed).
var errPeerCredUnsupported = errors.New("credproxy: peer credentials unsupported on this platform")

// ReasonError attaches a machine-readable failure classification to a Provider
// error. The core never interprets Reason values (provider-agnostic): the
// vocabulary is owned by the Provider (e.g. credproxyd hook scripts), and the
// proxy passes the token through to the client in a structured 502 body.
type ReasonError = failure.ReasonError
