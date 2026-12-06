package gcloudcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/takezoh/credproxy/core/failure"
	"github.com/takezoh/credproxy/port"
)

type fakeTokenRunner struct {
	result port.Result
	err    error
}

func (r fakeTokenRunner) Run(_ context.Context, _ port.Command) (port.Result, error) {
	return r.result, r.err
}

func newPortBuilder(t *testing.T, runner port.ProcessRunner) (*SpecBuilder, string) {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "gcloud-token")
	return &SpecBuilder{
		rootCtx: context.Background(),
		runner:  runner,
		tokenTargets: map[string]tokenTarget{
			"/project": {account: "user@example.com", tokenFilePath: tokenPath},
		},
	}, tokenPath
}

func TestMaterializeWritesTokenFromProcessPort(t *testing.T) {
	builder, tokenPath := newPortBuilder(t, fakeTokenRunner{result: port.Result{Stdout: []byte("dummy-token\n")}})
	if err := builder.Materialize(context.Background(), "/project"); err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	data, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "dummy-token" {
		t.Errorf("token = %q", data)
	}
}

func TestMaterializeEmptyResponseClassified(t *testing.T) {
	builder, tokenPath := newPortBuilder(t, fakeTokenRunner{})
	err := builder.Materialize(context.Background(), "/project")
	if failure.Classify(err) != failure.KindEmpty {
		t.Fatalf("Classify = %q, want empty (err=%v)", failure.Classify(err), err)
	}
	if _, statErr := os.Stat(tokenPath); !os.IsNotExist(statErr) {
		t.Errorf("token file exists after empty response: %v", statErr)
	}
}

func TestMaterializeTimeoutClassified(t *testing.T) {
	builder, _ := newPortBuilder(t, fakeTokenRunner{err: errors.Join(errors.New("gcloud"), context.DeadlineExceeded)})
	err := builder.Materialize(context.Background(), "/project")
	if failure.Classify(err) != failure.KindTimeout {
		t.Fatalf("Classify = %q, want timeout (err=%v)", failure.Classify(err), err)
	}
}

func TestMaterializeAuthFailureClassified(t *testing.T) {
	builder, _ := newPortBuilder(t, fakeTokenRunner{
		result: port.Result{Stderr: []byte("ERROR: Reauthentication required"), ExitCode: 1},
		err:    &port.ExitError{Code: 1, Err: errors.New("exit status 1")},
	})
	err := builder.Materialize(context.Background(), "/project")
	if failure.Classify(err) != failure.KindAuth {
		t.Fatalf("Classify = %q, want auth (err=%v)", failure.Classify(err), err)
	}
}

func TestMaterializeProviderFailureClassified(t *testing.T) {
	builder, _ := newPortBuilder(t, fakeTokenRunner{
		result: port.Result{Stderr: []byte("unexpected backend failure"), ExitCode: 2},
		err:    &port.ExitError{Code: 2, Err: errors.New("exit status 2")},
	})
	err := builder.Materialize(context.Background(), "/project")
	if failure.Classify(err) != failure.KindProvider {
		t.Fatalf("Classify = %q, want provider (err=%v)", failure.Classify(err), err)
	}
}
