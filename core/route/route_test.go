package route_test

import (
	"reflect"
	"testing"

	"github.com/takezoh/credproxy/core/route"
)

func mustTable(t *testing.T, defs ...route.Definition) *route.Table {
	t.Helper()
	table, err := route.New(defs)
	if err != nil {
		t.Fatalf("route.New: %v", err)
	}
	return table
}

func TestTableResolvePrefixAndPriority(t *testing.T) {
	table := mustTable(t,
		route.Definition{Path: "/api", Upstream: "https://api.example"},
		route.Definition{Path: "/api/v1", Upstream: "https://v1.example"},
		route.Definition{Path: "/other", Upstream: "https://other.example"},
	)
	cases := []struct {
		path string
		want string
		ok   bool
	}{
		{"/api/v1/messages", "/api/v1", true},
		{"/api/v1", "/api/v1", true},
		{"/api/models", "/api", true},
		{"/api", "/api", true},
		{"/apix", "", false},
		{"/unknown", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := table.Match(tc.path)
		if ok != tc.ok || got.Path != tc.want {
			t.Errorf("Match(%q) = (%q, %v), want (%q, %v)", tc.path, got.Path, ok, tc.want, tc.ok)
		}
	}
}

func TestTableResolveTrailingSlashSubtree(t *testing.T) {
	table := mustTable(t, route.Definition{Path: "/api/", Upstream: "https://api.example"})
	for _, path := range []string{"/api/", "/api/v1"} {
		if got, ok := table.Match(path); !ok || got.Path != "/api/" {
			t.Errorf("Match(%q) = (%q, %v), want /api/", path, got.Path, ok)
		}
	}
	if _, ok := table.Match("/api"); ok {
		t.Error("a subtree-only route must not match its bare prefix")
	}
}

func TestTableRejectsDuplicateDefinition(t *testing.T) {
	_, err := route.New([]route.Definition{
		{Path: "/api"},
		{Path: "/api"},
	})
	if err == nil {
		t.Fatal("expected duplicate route definition to be rejected")
	}
}

func TestTableRejectsOverlappingDefinition(t *testing.T) {
	_, err := route.New([]route.Definition{
		{Path: "/api"},
		{Path: "/api/"},
	})
	if err == nil {
		t.Fatal("expected exact/subtree overlap to be rejected")
	}
}

func TestTableRejectsInvalidPaths(t *testing.T) {
	for _, path := range []string{"", "api", "/api/../secret", "/."} {
		if _, err := route.New([]route.Definition{{Path: path}}); err == nil {
			t.Errorf("path %q: expected an error", path)
		}
	}
}

func TestTableNamesFor(t *testing.T) {
	table := mustTable(t,
		route.Definition{Path: "/shared"},
		route.Definition{Path: "/only-a", AllowedClientIDs: []string{"client-a"}},
		route.Definition{Path: "/upstream", Upstream: "https://example"},
		route.Definition{Path: "/trailing/"},
	)
	if got := table.NamesFor("client-a"); !reflect.DeepEqual(got, []string{"only-a", "shared", "trailing"}) {
		t.Errorf("NamesFor(client-a) = %v", got)
	}
	if got := table.NamesFor("client-b"); !reflect.DeepEqual(got, []string{"shared", "trailing"}) {
		t.Errorf("NamesFor(client-b) = %v", got)
	}
	if got := table.NamesFor(""); !reflect.DeepEqual(got, []string{"shared", "trailing"}) {
		t.Errorf("NamesFor(anonymous) = %v", got)
	}
}
