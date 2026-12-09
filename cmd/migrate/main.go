// Command migrate is the project's database migration CLI, backed by
// golang-migrate with the same DB_* env vars the API server uses
// (DB_HOST, DB_PORT, DB_USER, DB_PASSWORD, DB_NAME, loaded from .env).
//
// Usage:
//
//	migrate create <name> [-dir db/migrations] [-ext sql]
//	migrate up [-n steps] [-dir db/migrations]
//	migrate down [-n steps] [-dir db/migrations]
//	migrate force <version> [-dir db/migrations]
//	migrate status [-dir db/migrations]
//	migrate version [-dir db/migrations]
package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	gmymysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/joho/godotenv"
)

type config struct {
	Host     string `env:"DB_HOST" envDefault:"localhost"`
	Port     string `env:"DB_PORT" envDefault:"3306"`
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME"`
}

func main() {
	_ = godotenv.Load()

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "create":
		err = cmdCreate(os.Args[2:])
	case "up":
		err = cmdSteps(os.Args[2:], true)
	case "down":
		err = cmdSteps(os.Args[2:], false)
	case "force":
		err = cmdForce(os.Args[2:])
	case "status":
		err = cmdStatus(os.Args[2:])
	case "version":
		err = cmdVersion(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: migrate <command> [args]

commands:
  create <name> [-dir db/migrations] [-ext sql]
      create a new timestamped .up.sql/.down.sql migration pair
  up [-n steps] [-dir db/migrations]
      apply pending migrations (default: all)
  down [-n steps] [-dir db/migrations]
      roll back migrations (default: all the way down is NOT default; -n 0 = 1)
  force <version> [-dir db/migrations]
      force the migration version (clear dirty state)
  status [-dir db/migrations]
      show applied and pending migrations
  version [-dir db/migrations]
      show current database migration version`)
}

func cmdCreate(args []string) error {
	dir, ext, nameParts := parseCreateArgs(args)
	if nameParts == "" {
		return errors.New("create requires a migration name, e.g. migrate create -ext sql -dir db/migrations create_users_table")
	}
	name := sanitizeName(nameParts)
	if ext != "sql" {
		return fmt.Errorf("unsupported extension %q (only sql is supported)", ext)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	stamp := time.Now().UTC().Format("20060102150405")
	base := fmt.Sprintf("%s_%s", stamp, name)
	upPath := filepath.Join(dir, base+".up.sql")
	downPath := filepath.Join(dir, base+".down.sql")

	for _, p := range []string{upPath, downPath} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("migration file already exists: %s", p)
		}
	}

	if err := os.WriteFile(upPath, nil, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(downPath, nil, 0o644); err != nil {
		return err
	}
	fmt.Println(upPath)
	fmt.Println(downPath)
	return nil
}

// parseCreateArgs accepts golang-migrate style flags in any position:
// `migrate create -ext sql -dir db/migrations <name>` or `migrate create <name> -ext sql`.
func parseCreateArgs(args []string) (dir, ext, name string) {
	dir, ext = "db/migrations", "sql"
	var parts []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-dir" || a == "--dir":
			if i+1 < len(args) {
				i++
				dir = args[i]
			}
		case strings.HasPrefix(a, "-dir=") || strings.HasPrefix(a, "--dir="):
			dir = a[strings.Index(a, "=")+1:]
		case a == "-ext" || a == "--ext":
			if i+1 < len(args) {
				i++
				ext = args[i]
			}
		case strings.HasPrefix(a, "-ext=") || strings.HasPrefix(a, "--ext="):
			ext = a[strings.Index(a, "=")+1:]
		default:
			parts = append(parts, a)
		}
	}
	return dir, ext, strings.Join(parts, "_")
}

func sanitizeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '.':
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "migration"
	}
	return out
}

func cmdSteps(args []string, up bool) error {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	dir := fs.String("dir", "db/migrations", "directory for migration files")
	n := fs.Int("n", 0, "number of migrations (0 = all for up, 1 for down)")
	_ = fs.Parse(args)

	m, db, err := openMigrator(*dir)
	if err != nil {
		return err
	}
	defer m.Close()
	defer db.Close()

	if err := adoptGooseVersion(db, m); err != nil {
		return fmt.Errorf("failed to adopt goose migration version: %w", err)
	}

	steps := *n
	if !up {
		steps = -*n
		if steps == 0 {
			steps = -1
		}
	}
	if steps == 0 {
		err := m.Up()
		if errors.Is(err, migrate.ErrNoChange) {
			return nil
		}
		return err
	}
	err = m.Steps(steps)
	if errors.Is(err, migrate.ErrNoChange) {
		return nil
	}
	return err
}

func cmdForce(args []string) error {
	fs := flag.NewFlagSet("force", flag.ExitOnError)
	dir := fs.String("dir", "db/migrations", "directory for migration files")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		return errors.New("force requires a version number")
	}
	v, err := strconv.ParseUint(fs.Arg(0), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid version %q", fs.Arg(0))
	}

	m, _, err := openMigrator(*dir)
	if err != nil {
		return err
	}
	defer m.Close()
	return m.Force(int(v))
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	dir := fs.String("dir", "db/migrations", "directory for migration files")
	_ = fs.Parse(args)

	entries, err := os.ReadDir(*dir)
	if err != nil {
		return err
	}
	cur, dirty, err := dbVersion(*dir)
	if err != nil {
		return err
	}

	type mig struct {
		version uint
		name    string
	}
	var migs []mig
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		base := strings.TrimSuffix(name, ".up.sql")
		parts := strings.SplitN(base, "_", 2)
		v, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			continue
		}
		title := ""
		if len(parts) == 2 {
			title = parts[1]
		}
		migs = append(migs, mig{version: uint(v), name: title})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })

	for _, m := range migs {
		state := "Pending"
		if cur > m.version || (cur == m.version && !dirty) {
			state = "Applied"
		}
		fmt.Printf("%s  %d_%s\n", state, m.version, m.name)
	}
	if dirty {
		fmt.Printf("database is dirty at version %d\n", cur)
	}
	return nil
}

func cmdVersion(args []string) error {
	fs := flag.NewFlagSet("version", flag.ExitOnError)
	dir := fs.String("dir", "db/migrations", "directory for migration files")
	_ = fs.Parse(args)

	v, dirty, err := dbVersion(*dir)
	if err != nil {
		return err
	}
	fmt.Printf("version: %d dirty: %v\n", v, dirty)
	return nil
}

func dbVersion(dir string) (uint, bool, error) {
	m, _, err := openMigrator(dir)
	if err != nil {
		return 0, false, err
	}
	defer m.Close()
	v, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, nil
	}
	return v, dirty, err
}

func openSource(dir string) (source.Driver, error) {
	return iofs.New(os.DirFS(dir), ".")
}

// openMigrator returns a migrator plus the underlying *sql.DB so callers can
// inspect legacy goose state before running migrations.
func openMigrator(dir string) (*migrate.Migrate, *sql.DB, error) {
	src, err := openSource(dir)
	if err != nil {
		return nil, nil, err
	}

	var c config
	if err := env.Parse(&c); err != nil {
		return nil, nil, fmt.Errorf("failed to parse config: %w", err)
	}
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&multiStatements=true",
		c.User, c.Password, c.Host, c.Port, c.Name)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("failed to connect to database %s@%s:%s/%s: %w", c.User, c.Host, c.Port, c.Name, err)
	}

	driver, err := gmymysql.WithInstance(db, &gmymysql.Config{})
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	m, err := migrate.NewWithInstance("iofs", src, "mysql", driver)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return m, db, nil
}

// adoptGooseVersion handles databases that were migrated by goose before the
// switch to golang-migrate. If golang-migrate has no recorded version but a
// goose_db_version table exists, the goose version is adopted via Force so
// already-applied migrations are not replayed.
func adoptGooseVersion(db *sql.DB, m *migrate.Migrate) error {
	version, dirty, err := m.Version()
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return err
	}
	if version != 0 || dirty {
		return nil
	}

	var gooseVersion int64
	err = db.QueryRow(`
		SELECT version_id FROM goose_db_version
		WHERE is_applied = 1
		ORDER BY id DESC LIMIT 1`).Scan(&gooseVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1146 {
			return nil
		}
		return err
	}
	if gooseVersion <= 0 {
		return nil
	}

	fmt.Printf("adopting goose migration version %d\n", gooseVersion)
	return m.Force(int(gooseVersion))
}
