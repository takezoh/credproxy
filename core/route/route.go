// Package route owns route definition validation and path resolution. It is
// pure: no listener, no HTTP server, and no provider is involved.
package route

import (
	"fmt"
	"sort"
	"strings"
)

// Definition is the provider-agnostic part of a configured route.
type Definition struct {
	Path             string
	Upstream         string
	AllowedClientIDs []string
}

// Table is an immutable, validated set of route definitions.
type Table struct {
	entries []Entry
}

// Entry pairs a definition with its registration shape.
type Entry struct {
	Definition
	// Subtree is true when the path also matches descendants. A path without a
	// trailing slash is registered both as an exact endpoint and as a subtree,
	// matching the proxy's historical behavior.
	Subtree bool
}

// New validates definitions and returns a lookup table.
func New(defs []Definition) (*Table, error) {
	seen := make(map[string]struct{}, len(defs))
	entries := make([]Entry, 0, len(defs))
	for _, def := range defs {
		if err := validatePath(def.Path); err != nil {
			return nil, err
		}
		if _, exists := seen[def.Path]; exists {
			return nil, fmt.Errorf("route %s: duplicate definition", def.Path)
		}
		seen[def.Path] = struct{}{}
		entries = append(entries, Entry{Definition: def, Subtree: true})
	}
	for _, def := range defs {
		other := def.Path + "/"
		if _, exists := seen[other]; exists {
			return nil, fmt.Errorf("route %s: overlaps route %s", def.Path, other)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return len(entries[i].Path) > len(entries[j].Path)
	})
	return &Table{entries: entries}, nil
}

func validatePath(path string) error {
	if path == "" {
		return fmt.Errorf("route: path is required")
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("route %s: path must start with /", path)
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("route %s: path must not contain . or ..", path)
		}
	}
	return nil
}

// Match returns the definition that owns path. Exact matches win; otherwise the
// longest matching prefix wins. A path without a trailing slash also matches
// its descendants, preserving the existing exact-plus-subtree registration.
func (t *Table) Match(path string) (Definition, bool) {
	for _, entry := range t.entries {
		if match(entry, path) {
			return entry.Definition, true
		}
	}
	return Definition{}, false
}

func match(entry Entry, path string) bool {
	if path == entry.Path {
		return true
	}
	if !entry.Subtree {
		return false
	}
	if strings.HasSuffix(entry.Path, "/") {
		return strings.HasPrefix(path, entry.Path)
	}
	return strings.HasPrefix(path, entry.Path+"/")
}

// Entries returns the registrations derived from the definitions.
func (t *Table) Entries() []Entry {
	return append([]Entry(nil), t.entries...)
}

// NamesFor returns the local (upstream-less) route names the caller may use.
// It mirrors route discovery: an upstream route is omitted because probing it
// would make a side-effecting request, and a restricted route is omitted for
// callers that would only receive 403.
func (t *Table) NamesFor(clientID string) []string {
	names := make([]string, 0, len(t.entries))
	for _, entry := range t.entries {
		if entry.Upstream != "" {
			continue
		}
		if !allowed(entry.AllowedClientIDs, clientID) {
			continue
		}
		names = append(names, strings.TrimPrefix(strings.TrimSuffix(entry.Path, "/"), "/"))
	}
	sort.Strings(names)
	return names
}

func allowed(allowedIDs []string, clientID string) bool {
	if len(allowedIDs) == 0 {
		return true
	}
	if clientID == "" {
		return false
	}
	for _, id := range allowedIDs {
		if id == clientID {
			return true
		}
	}
	return false
}
