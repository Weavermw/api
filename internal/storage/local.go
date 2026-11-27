package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Local stores objects in a directory tree under a root, one file per key. It is
// the driver for development and for a single self-hosted server (doc 2).
type Local struct {
	root string
}

// NewLocal resolves and creates the root directory. The root is expanded to an
// absolute path once, so every later operation can prove a resolved path is still
// inside it.
func NewLocal(root string) (*Local, error) {
	if root == "" {
		return nil, errors.New("storage local root directory is not configured")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve storage root %q: %w", root, err)
	}
	info, err := os.Stat(abs)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(abs, 0o750); err != nil {
			return nil, fmt.Errorf("create storage root %q: %w", abs, err)
		}
		info, err = os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("stat storage root %q: %w", abs, err)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("storage root %q: %w", abs, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("storage root %q is not a directory", abs)
	}
	return &Local{root: abs}, nil
}

func (l *Local) Driver() string { return "local" }

// resolve turns a key into a path and proves it stayed inside the root. A key that
// escapes - through .., an absolute path or a second drive letter on Windows - is
// refused rather than cleaned.
func (l *Local) resolve(key string) (string, error) {
	if err := ValidKey(key); err != nil {
		return "", err
	}
	// filepath.FromSlash keeps keys in POSIX form in the database while working
	// with native separators on Windows, where this API runs during development.
	// filepath.Join cleans the result, so nothing below has to worry about a
	// doubled separator.
	path := filepath.Join(l.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(l.root, path)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("storage key %q resolves outside the configured root", key)
	}
	return path, nil
}

func (l *Local) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	path, err := l.resolve(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create directory for %q: %w", key, err)
	}

	// Write to a sibling temporary file and rename, so a crashed or cancelled
	// upload can never leave a half-written object at the real key. A reader that
	// stops early is an error, not a short file.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return fmt.Errorf("create temporary file for %q: %w", key, err)
	}
	defer os.Remove(tmp.Name()) // harmless once the rename has happened

	copied, err := copyWithContext(ctx, tmp, body, size)
	if err != nil {
		tmp.Close()
		return err
	}
	if size >= 0 && copied != size {
		tmp.Close()
		return fmt.Errorf("upload for %q promised %d bytes and delivered %d", key, size, copied)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary file for %q: %w", key, err)
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return fmt.Errorf("set permissions for %q: %w", key, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("store object %q: %w", key, err)
	}
	return nil
}

// copyWithContext reads the body under a byte ceiling. Cancellation arrives
// through the reader itself: the request context closes the HTTP body, so a
// disconnected upload fails here rather than needing a second goroutine watching
// the clock.
func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader, limit int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	var reader io.Reader = src
	if limit >= 0 {
		// One extra byte, so reading exactly `limit` bytes still succeeds while
		// anything beyond it is caught as a promise broken by the caller.
		reader = io.LimitReader(src, limit+1)
	}
	return io.Copy(dst, reader)
}

func (l *Local) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	path, err := l.resolve(key)
	if err != nil {
		return nil, 0, err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, fmt.Errorf("%w: %q", ErrNotFound, key)
		}
		return nil, 0, fmt.Errorf("open stored object %q: %w", key, err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, fmt.Errorf("stat stored object %q: %w", key, err)
	}
	if info.IsDir() {
		file.Close()
		return nil, 0, fmt.Errorf("%w: %q is a directory", ErrNotFound, key)
	}
	return file, info.Size(), nil
}

func (l *Local) Delete(ctx context.Context, key string) error {
	path, err := l.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// Already gone is the state the caller wanted.
			return nil
		}
		return fmt.Errorf("delete stored object %q: %w", key, err)
	}
	return nil
}

func (l *Local) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "", ErrPresignUnsupported
}
