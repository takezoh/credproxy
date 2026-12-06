// Package file adapts the host filesystem to the port.Files interface.
package file

import (
	"os"

	"github.com/takezoh/credproxy/port"
)

// System is the host filesystem.
type System struct{}

// New returns the system filesystem adapter.
func New() System { return System{} }

func (System) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (System) WriteFile(name string, data []byte, mode os.FileMode) error {
	return os.WriteFile(name, data, mode)
}
func (System) MkdirAll(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) }
func (System) Stat(name string) (os.FileInfo, error)        { return os.Stat(name) }
func (System) Remove(name string) error                     { return os.Remove(name) }
func (System) Rename(oldPath, newPath string) error         { return os.Rename(oldPath, newPath) }
func (System) ReadDir(name string) ([]os.DirEntry, error)   { return os.ReadDir(name) }

var _ port.Files = System{}
