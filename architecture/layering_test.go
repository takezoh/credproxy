package architecture_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCoreStaysPure is the fitness function for the pure-core boundary: no
// package under core/ may reach a host facility, and none may depend on an
// adapter, a provider, or the HTTP transport.
func TestCoreStaysPure(t *testing.T) {
	forbiddenImports := map[string]bool{
		"os": true, "os/exec": true, "os/signal": true, "net": true,
		"syscall": true, "io/ioutil": true, "database/sql": true,
	}
	forbiddenPrefixes := []string{
		"github.com/takezoh/credproxy/adapter",
		"github.com/takezoh/credproxy/credproxy",
		"github.com/takezoh/credproxy/providers",
		"github.com/takezoh/credproxy/cmd",
		"github.com/takezoh/credproxy/container",
		"github.com/takezoh/credproxy/secretenv",
	}
	err := filepath.WalkDir(filepath.Join("..", "core"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imported := range file.Imports {
			name := strings.Trim(imported.Path.Value, `"`)
			if forbiddenImports[name] {
				t.Errorf("%s imports host facility %q", path, name)
			}
			for _, prefix := range forbiddenPrefixes {
				if strings.HasPrefix(name, prefix) {
					t.Errorf("%s depends upward on %q", path, name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
