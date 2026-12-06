// Package token adapts protected credential-store token files to
// port.TokenSource. It is the only place that knows how token files are
// secured on the host.
package token

import "context"

// ProtectedSource reads a token file that must satisfy the host's
// confidentiality policy.
type ProtectedSource struct {
	path string
}

// NewProtected returns a token source for path.
func NewProtected(path string) *ProtectedSource {
	return &ProtectedSource{path: path}
}

// Read validates and reads the token.
func (s *ProtectedSource) Read(_ context.Context) (string, error) {
	return readProtected(s.path)
}
