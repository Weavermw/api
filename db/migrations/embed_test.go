package migrations

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedMigrationsAreDiscoverable(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}

	versions := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		version := strings.TrimSuffix(strings.TrimSuffix(name, ".up.sql"), ".down.sql")
		version = strings.SplitN(version, "_", 2)[0]
		if versions[version] {
			t.Fatalf("duplicate migration version %s", version)
		}
		versions[version] = true
	}
	if len(versions) == 0 {
		t.Fatal("expected embedded migrations")
	}
}
