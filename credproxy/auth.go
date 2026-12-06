package credproxy

import (
	"context"
	"net/http"

	"github.com/takezoh/credproxy/core/auth"
)

// tokenIDKey is the context key for the authenticated token's identifier.
type tokenIDKey struct{}

// tokenEntry stores a single bearer token and its caller-assigned identifier.
type tokenEntry = auth.Token

func extractBearer(values []string) (string, bool) { return auth.ExtractBearer(values) }

func clientAllowed(allowed []string, id string) bool { return auth.ClientAllowed(allowed, id) }

func matchTokenEntries(entries []tokenEntry, presented []byte) (string, bool) {
	return auth.MatchToken(entries, presented)
}

// matchToken returns the id of the matching token entry, holding the read lock during comparison.
func (s *Server) matchToken(presented []byte) (id string, ok bool) {
	s.tokensMu.RLock()
	defer s.tokensMu.RUnlock()
	return matchTokenEntries(s.tokens, presented)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.RequireSamePeerUID {
			pc, _ := r.Context().Value(peerCredKey{}).(peerCred)
			if !peerUIDIsCurrent(pc) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		if s.cfg.RequirePeerSID != "" {
			pc, _ := r.Context().Value(peerSIDKey{}).(peerSID)
			if !authorizeSID(pc, true, s.cfg.RequirePeerSID) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		if s.cfg.AllowUnauthenticated || s.tokenCount() == 0 {
			next.ServeHTTP(w, r)
			return
		}
		token, ok := extractBearer(r.Header.Values("Authorization"))
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		id, matched := s.matchToken([]byte(token))
		if !matched {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), tokenIDKey{}, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
