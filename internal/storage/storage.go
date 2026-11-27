// Package storage hides where the bytes live. The API only ever talks to the
// Store interface, so a company can start on local disk and move to any
// S3-compatible bucket without the document code changing (doc 2).
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

var (
	// ErrNotFound means the key is not in the store. It is distinct from a read
	// error so a handler can answer 404 instead of 500 when the database says a
	// file exists and the disk disagrees.
	ErrNotFound = errors.New("stored file not found")
	// ErrPresignUnsupported is returned by drivers that cannot hand out a
	// temporary URL. The desktop app always downloads through the API, so this is
	// a convenience that local disk honestly declines.
	ErrPresignUnsupported = errors.New("this storage driver cannot create a temporary download URL")
)

// Store holds opaque objects addressed by a key. Keys are built by KeyFor and are
// never derived from an uploaded file's name (doc 4.4).
type Store interface {
	// Put writes the whole object. size is the byte count the caller promised, so
	// a driver can refuse or stop at a limit instead of filling a disk.
	Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
	// Get opens an object for reading. The caller must close the returned reader.
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, key string) error
	// PresignGet returns a URL that serves the object for ttl without the API's
	// credentials, valid only for the one key.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Driver names the implementation, and is stored in files.storage_driver so an
	// object written under one driver is always read through the same one.
	Driver() string
}

// segmentPattern is the shape of a safe path component: what a UUIDv7 string and
// a year/month can ever contain. Anything else is refused rather than cleaned,
// because "..", a drive letter and a backslash are all things a Windows path would
// happily interpret.
var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// KeyFor builds companies/{company_public_id}/{yyyy}/{mm}/{file_public_id}, the
// layout in doc 4.4. The period comes from the moment of upload and is only a
// filing convention; nothing reads it back, so a key is stable even if the date
// handling changes later.
func KeyFor(companyPublicID string, at time.Time, filePublicID string) (string, error) {
	for _, segment := range []string{companyPublicID, filePublicID} {
		if !segmentPattern.MatchString(segment) {
			return "", fmt.Errorf("cannot build a storage key from %q", segment)
		}
	}
	if strings.EqualFold(companyPublicID, "..") || strings.EqualFold(filePublicID, "..") {
		return "", errors.New("cannot build a storage key from a path segment")
	}
	return fmt.Sprintf("companies/%s/%04d/%02d/%s",
		companyPublicID, at.Year(), int(at.Month()), filePublicID), nil
}

// ValidKey checks a key that came out of the database before a driver touches the
// filesystem or the bucket with it. Rows are written by this same program, but a
// key is the one field an operator might edit by hand, so it is treated as input.
func ValidKey(key string) error {
	if key == "" {
		return errors.New("empty storage key")
	}
	if strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return fmt.Errorf("storage key %q is not a relative POSIX path", key)
	}
	parts := strings.Split(key, "/")
	if len(parts) < 2 {
		return fmt.Errorf("storage key %q is too short", key)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("storage key %q contains a traversal segment", key)
		}
		if !segmentPattern.MatchString(part) {
			return fmt.Errorf("storage key %q contains an unexpected character", key)
		}
	}
	return nil
}
