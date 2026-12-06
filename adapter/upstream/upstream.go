// Package upstream adapts real HTTP transport to the broker's upstream port.
package upstream

import "net/http"

// New returns the host HTTP transport. Tests substitute a fake RoundTripper
// through ServerConfig.Transport instead.
func New() http.RoundTripper {
	return http.DefaultTransport
}
