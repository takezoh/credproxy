// Package auth owns the pure bearer-token and client-authorization decisions.
package auth

import (
	"crypto/subtle"
	"strings"
)

// Token is one accepted bearer token and its caller-assigned identifier.
type Token struct {
	Value []byte
	ID    string
}

// ExtractBearer extracts the bearer token from Authorization header values.
// It returns false for a missing header, multiple values, a non-Bearer scheme,
// or an empty token.
func ExtractBearer(values []string) (string, bool) {
	if len(values) != 1 {
		return "", false
	}
	value := values[0]
	if len(value) < 7 || !strings.EqualFold(value[:7], "bearer ") {
		return "", false
	}
	token := strings.TrimSpace(value[7:])
	if token == "" {
		return "", false
	}
	return token, true
}

// ClientAllowed reports whether clientID may use a route restricted to allowed.
// An empty client id always fails: a restriction without an identity to check
// against must deny, not pass.
func ClientAllowed(allowed []string, clientID string) bool {
	if len(allowed) == 0 {
		return true
	}
	if clientID == "" {
		return false
	}
	for _, id := range allowed {
		if id == clientID {
			return true
		}
	}
	return false
}

// MatchToken returns the identifier of the first token matching presented.
// All comparisons use constant-time byte equality.
func MatchToken(tokens []Token, presented []byte) (string, bool) {
	for _, token := range tokens {
		if subtle.ConstantTimeCompare(token.Value, presented) == 1 {
			return token.ID, true
		}
	}
	return "", false
}
