package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// maxFailureLogBytes bounds the record so a long outage cannot fill the disk.
const maxFailureLogBytes = 1 << 20

// recordFailure appends one line describing why the client could not serve a
// value. The daemon cannot report this while it is down, so the client keeps its
// own record; the timestamp lets an operator match a provider 401 with the
// moment the value was missing. Values are never recorded.
func recordFailure(reason string, waited time.Duration) {
	path, err := failureLogPath()
	if err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	if info, err := file.Stat(); err == nil && info.Size() >= maxFailureLogBytes {
		return
	}
	_, _ = fmt.Fprintf(file, "%s\t%s\t%dms\n", time.Now().UTC().Format(time.RFC3339), reason, waited.Milliseconds())
}

func failureLogPath() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	dir = filepath.Join(dir, "credproxyd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "client-failures.log"), nil
}
