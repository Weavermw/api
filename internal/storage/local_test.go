package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestLocal(t *testing.T) *Local {
	t.Helper()
	local, err := NewLocal(filepath.Join(t.TempDir(), "objects"))
	if err != nil {
		t.Fatalf("new local: %v", err)
	}
	return local
}

func TestLocalPutGetDeleteRoundTrip(t *testing.T) {
	local := newTestLocal(t)
	ctx := context.Background()
	const key = "companies/abc/2026/11/0198f6b2-0000-7000-8000-000000000000"
	body := bytes.Repeat([]byte("buildflow"), 512)

	if err := local.Put(ctx, key, bytes.NewReader(body), int64(len(body)), "application/pdf"); err != nil {
		t.Fatalf("put: %v", err)
	}

	reader, size, err := local.Get(ctx, key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if size != int64(len(body)) {
		t.Errorf("get reported size %d, want %d", size, len(body))
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		reader.Close()
		t.Fatalf("read: %v", err)
	}
	// Close before deleting on purpose: Windows refuses to remove a file that still
	// has an open handle, so a download must finish before a delete can follow it.
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Error("read back different bytes than were written")
	}

	// The object must live at the key it was given, because an operator restoring
	// a backup needs the tree to match the database.
	if _, err := os.Stat(filepath.Join(local.root, filepath.FromSlash(key))); err != nil {
		t.Errorf("object is not where the key says it is: %v", err)
	}

	if err := local.Delete(ctx, key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := local.Get(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
	// Deleting something already gone is the state the caller asked for.
	if err := local.Delete(ctx, key); err != nil {
		t.Errorf("deleting a missing object should succeed, got %v", err)
	}
}

// A truncated upload must never leave a usable-looking file at the real key, or a
// drawing would silently download as half a PDF (doc 10).
func TestLocalPutRejectsShortUpload(t *testing.T) {
	local := newTestLocal(t)
	const key = "companies/abc/2026/11/short"

	err := local.Put(context.Background(), key, strings.NewReader("only ten"), 999, "text/plain")
	if err == nil {
		t.Fatal("expected a short upload to fail")
	}
	if _, err := os.Stat(filepath.Join(local.root, filepath.FromSlash(key))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the partial upload leaked to the real key: %v", err)
	}

	// Nothing from the temporary file survives either.
	entries, err := os.ReadDir(filepath.Dir(filepath.Join(local.root, filepath.FromSlash(key))))
	if err != nil {
		t.Fatalf("read directory: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".upload-") {
			t.Errorf("temporary file %q was left behind", e.Name())
		}
	}
}

func TestLocalPutRejectsOversizedUpload(t *testing.T) {
	local := newTestLocal(t)
	// The caller promised four bytes and sent more: the ceiling has to hold, or a
	// plan's storage limit is only a suggestion.
	err := local.Put(context.Background(), "companies/abc/2026/11/over", strings.NewReader("far too many"), 4, "text/plain")
	if err != nil && strings.Contains(err.Error(), "promised") {
		return
	}

	reader, size, getErr := local.Get(context.Background(), "companies/abc/2026/11/over")
	if getErr != nil {
		return // refused outright, which is also correct
	}
	defer reader.Close()
	if size > 4 {
		t.Errorf("stored %d bytes when the promise was 4", size)
	}
}

func TestLocalCancelsAbandonedUpload(t *testing.T) {
	local := newTestLocal(t)
	ctx, cancel := context.WithCancel(context.Background())

	// A reader that blocks until the request context is done, which is exactly what
	// a disconnected HTTP body looks like from here.
	body := &blockingReader{release: make(chan struct{})}
	go func() {
		<-ctx.Done()
		close(body.release)
	}()

	errCh := make(chan error, 1)
	go func() {
		errCh <- local.Put(ctx, "companies/abc/2026/11/abandoned", body, -1, "application/octet-stream")
	}()

	cancel()
	select {
	case err := <-errCh:
		if err == nil {
			t.Error("expected an error once the context was cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled upload kept running")
	}
}

type blockingReader struct {
	release chan struct{}
}

func (b *blockingReader) Read(p []byte) (int, error) {
	<-b.release
	return 0, io.EOF
}

// Path traversal is the failure every file handler gets asked about, so keys that
// try to climb out of the root are refused by both the key check and the driver.
func TestLocalRefusesEscapingKeys(t *testing.T) {
	local := newTestLocal(t)
	escapeKeys := []string{
		"../../etc/passwd",
		"companies/abc/../../secrets",
		"/absolute/key",
		`companies\abc\..\..\secrets`,
		"companies/abc/./2026/11/ok",
		"",
		"a",
	}
	for _, key := range escapeKeys {
		if err := local.Put(context.Background(), key, strings.NewReader("x"), 1, "text/plain"); err == nil {
			t.Errorf("key %q should have been refused", key)
		}
		if _, _, err := local.Get(context.Background(), key); err == nil {
			t.Errorf("reading key %q should have been refused", key)
		}
	}
}

func TestValidKey(t *testing.T) {
	good := []string{
		"companies/0198f6b2-0000-7000-8000-000000000000/2026/11/0198f6b2-0000-7000-8000-000000000001",
		"prefix/key",
	}
	for _, key := range good {
		if err := ValidKey(key); err != nil {
			t.Errorf("%q should be a valid key: %v", key, err)
		}
	}
	bad := []string{
		"", "single", "../up", "a/../../b", "/rooted", `C:\windows`, "a//b", "a/./b", "a/../b",
		"a/b c", "a/b\tc", strings.Repeat("x", 65) + "/y",
	}
	for _, key := range bad {
		if err := ValidKey(key); err == nil {
			t.Errorf("%q should not be a valid key", key)
		}
	}
}

func TestKeyFor(t *testing.T) {
	at := time.Date(2026, 11, 1, 14, 30, 0, 0, time.UTC)
	key, err := KeyFor("0198f6b2-0000-7000-8000-000000000000", at, "0198f6b2-0000-7000-8000-000000000001")
	if err != nil {
		t.Fatalf("key for: %v", err)
	}
	want := "companies/0198f6b2-0000-7000-8000-000000000000/2026/11/0198f6b2-0000-7000-8000-000000000001"
	if key != want {
		t.Errorf("got %q, want %q", key, want)
	}
	if err := ValidKey(key); err != nil {
		t.Errorf("a generated key must pass the key check: %v", err)
	}

	for _, bad := range []struct{ company, file string }{
		{"../../etc", "ok"},
		{"ok", ".."},
		{"ok", "name with space"},
		{"", "ok"},
		{"ok", ""},
	} {
		if _, err := KeyFor(bad.company, at, bad.file); err == nil {
			t.Errorf("KeyFor(%q, %q) should have been refused", bad.company, bad.file)
		}
	}
}

func TestLocalPresignIsHonest(t *testing.T) {
	local := newTestLocal(t)
	if _, err := local.PresignGet(context.Background(), "companies/abc/2026/11/x", time.Minute); !errors.Is(err, ErrPresignUnsupported) {
		t.Errorf("expected ErrPresignUnsupported, got %v", err)
	}
	if local.Driver() != "local" {
		t.Errorf("driver should name itself local, got %q", local.Driver())
	}
}

func TestNewLocalRefusesAFileRoot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notadir")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if _, err := NewLocal(path); err == nil {
		t.Error("a root that is a regular file should be refused")
	}
	if _, err := NewLocal(""); err == nil {
		t.Error("an unconfigured root should be refused")
	}
}
