package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ilota/beduwit-api/internal/entity"
)

// LocalStorage persists objects on the local filesystem inside a confined root directory.
type LocalStorage struct {
	baseDir string
}

// NewLocalStorage creates and initializes a LocalStorage rooted at baseDir.
func NewLocalStorage(baseDir string) (*LocalStorage, error) {
	trimmed := strings.TrimSpace(baseDir)
	if trimmed == "" {
		return nil, errors.New("local storage baseDir must not be empty")
	}
	absBase, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, fmt.Errorf("resolve local storage dir: %w", err)
	}
	if err := os.MkdirAll(absBase, 0o700); err != nil {
		return nil, fmt.Errorf("create local storage dir: %w", err)
	}
	return &LocalStorage{baseDir: absBase}, nil
}

func (s *LocalStorage) resolvePath(key string) (string, error) {
	if err := validateObjectKey(key); err != nil {
		return "", err
	}
	joined := filepath.Join(s.baseDir, filepath.FromSlash(key))
	absTarget, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("resolve object path: %w", err)
	}
	prefix := s.baseDir + string(os.PathSeparator)
	if !strings.HasPrefix(absTarget, prefix) {
		return "", ErrInvalidKey
	}
	return absTarget, nil
}

// Ping verifies the local storage root directory exists and is writable.
func (s *LocalStorage) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(s.baseDir)
	if err != nil {
		return fmt.Errorf("stat local storage dir: %w", err)
	}
	if !info.IsDir() {
		return errors.New("local storage root is not a directory")
	}
	probe, err := os.CreateTemp(s.baseDir, ".readyz-*")
	if err != nil {
		return fmt.Errorf("local storage dir not writable: %w", err)
	}
	probeName := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probeName)
	return nil
}

// Put writes data atomically under key on the local filesystem.
func (s *LocalStorage) Put(ctx context.Context, key, _ string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := s.resolvePath(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create object parent dir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return fmt.Errorf("create temp upload file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp upload file: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp upload file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp upload file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("commit upload file: %w", err)
	}
	return nil
}

// Get reads the bytes stored at key.
func (s *LocalStorage) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target, err := s.resolvePath(key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, entity.ErrNotFound
		}
		return nil, fmt.Errorf("read local object: %w", err)
	}
	return data, nil
}

// Delete removes the object at key if present.
func (s *LocalStorage) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := s.resolvePath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete local object: %w", err)
	}
	return nil
}
