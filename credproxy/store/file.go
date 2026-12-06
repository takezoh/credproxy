package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/takezoh/credproxy/adapter/file"
	"github.com/takezoh/credproxy/port"
)

// FileStore persists each key as a separate file under a directory.
// Writes are atomic (tmp file + rename). Mode 0600 is enforced.
type FileStore struct {
	dir   string
	mode  os.FileMode
	files port.Files
}

// NewFileStore returns a Store that reads/writes files in dir.
// mode is applied to each saved file (0600 if 0).
func NewFileStore(dir string, mode os.FileMode) *FileStore {
	return NewFileStoreWithFiles(dir, mode, file.New())
}

// NewFileStoreWithFiles returns a FileStore backed by the given filesystem port.
func NewFileStoreWithFiles(dir string, mode os.FileMode, files port.Files) *FileStore {
	if mode == 0 {
		mode = 0o600
	}
	if files == nil {
		files = file.New()
	}
	return &FileStore{dir: dir, mode: mode, files: files}
}

func (s *FileStore) Load(_ context.Context, key string) ([]byte, error) {
	data, err := s.files.ReadFile(s.path(key))
	if err != nil {
		return nil, fmt.Errorf("store: load %s: %w", key, err)
	}
	return data, nil
}

func (s *FileStore) Save(_ context.Context, key string, data []byte) error {
	if err := s.files.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("store: mkdir %s: %w", s.dir, err)
	}
	dst := s.path(key)
	tmp := dst + ".tmp"
	if err := s.files.WriteFile(tmp, data, s.mode); err != nil {
		return fmt.Errorf("store: write %s: %w", tmp, err)
	}
	if err := s.files.Rename(tmp, dst); err != nil {
		return fmt.Errorf("store: rename %s: %w", tmp, err)
	}
	return nil
}

func (s *FileStore) path(key string) string {
	return filepath.Join(s.dir, key)
}
