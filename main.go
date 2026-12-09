package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	gmymysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/joho/godotenv"
	"github.com/rs/cors"

	migrationfiles "github.com/konzani/buildflow/db/migrations"
	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/auth"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/handlers"
	"github.com/konzani/buildflow/internal/hrsec"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/konzani/buildflow/internal/routes"
	"github.com/konzani/buildflow/internal/storage"
)

func main() {
	// Load .env file
	if err := godotenv.Load(); err != nil {
		log.Printf("Warning: .env file not found or not loaded: %v", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if err := auth.ValidateJWTSecret(jwtSecret); err != nil {
		logger.Error("Invalid JWT configuration", "error", err)
		os.Exit(1)
	}

	// Run migrations
	if err := runMigrations(); err != nil {
		logger.Error("Failed to run migrations", "error", err)
		log.Fatal(err)
	}
	logger.Info("Migrations completed successfully")

	// Connect to database
	dbConn, err := connectDB()
	if err != nil {
		logger.Error("Failed to connect to database", "error", err)
		log.Fatal(err)
	}
	defer dbConn.Close()

	// Initialize sqlc queries
	queries := db.New(dbConn)

	// Initialize auth components
	jwtConfig := &auth.JWTConfig{
		Secret:     jwtSecret,
		AccessTTL:  15 * time.Minute,
		RefreshTTL: 30 * 24 * time.Hour,
		Issuer:     "buildflow",
	}
	jwtManager := auth.NewJWTManager(jwtConfig)
	passwordHasher := auth.NewPasswordHasher()

	// Initialize audit service
	auditor := audit.NewAuditor(queries)

	// RBAC loads permission codes per member and caches them briefly, so a role
	// change is visible quickly without putting the permission list in the token
	// (doc 7.7).
	const permissionCacheTTL = 60 * time.Second
	rbacService := rbac.NewService(handlers.NewPermissionLoader(queries), permissionCacheTTL)

	// Initialize storage (local disk for development)
	storageRoot := getEnv("STORAGE_ROOT", "./uploads")
	storageStore, err := storage.NewLocal(storageRoot)
	if err != nil {
		logger.Error("Failed to initialize storage", "error", err)
		log.Fatal(err)
	}

	// Initialize upload settings
	uploadSettings := handlers.UploadSettings{
		MaxFileBytes:        100 * 1024 * 1024, // 100MB default
		DefaultMaxStorageMB: 1024,              // 1GB default
		PresignTTL:          15 * time.Minute,
		UnattachedRetention: 24 * time.Hour,
	}

	// Phase 3 field encryption (doc 12). A national ID and a bank account number
	// are stored sealed, and the sealed text is only readable with this key.
	//
	// HR_ENCRYPTION_KEY must be a 32-byte hex string. When it is missing the key is
	// derived from JWT_SECRET so a development machine boots without setup, and that
	// is logged loudly rather than left quiet: a derived key changes the moment
	// somebody rotates their JWT secret, and every employee record written before the
	// rotation stops being readable. No real payroll database should start on it.
	hrKey := getEnv("HR_ENCRYPTION_KEY", "")
	if hrKey == "" {
		hrKey = hrsec.DeriveKey(jwtConfig.Secret)
		logger.Warn("HR_ENCRYPTION_KEY is not set; deriving field encryption from JWT_SECRET",
			"warning", "set a 32-byte hex HR_ENCRYPTION_KEY before this database holds real payroll data")
	}
	hrFields, err := hrsec.NewFieldCipher(hrKey)
	if err != nil {
		logger.Error("Invalid HR field encryption key", "error", err)
		log.Fatal(err)
	}

	// Initialize handlers
	store := handlers.NewStore(queries, dbConn, passwordHasher, jwtManager, auditor, rbacService, storageStore, uploadSettings, hrFields)
	authMiddleware := auth.NewMiddleware(jwtManager)
	projectsHandler := handlers.NewProjectsHandler(store)
	go projectsHandler.RunFinancePostingWorker(context.Background())

	api := routes.Handlers{
		Auth:        handlers.NewAuthHandler(store),
		Company:     handlers.NewCompanyHandler(store),
		Users:       handlers.NewUserHandler(store),
		Invitations: handlers.NewInvitationHandler(store),
		Roles:       handlers.NewRoleHandler(store),
		Permissions: handlers.NewPermissionHandler(store),
		Audit:       handlers.NewAuditHandler(store),
		Sessions:    handlers.NewSessionHandler(store),
		// Phase 2: Documents
		Documents:     handlers.NewDocumentsHandler(store),
		DocumentTypes: handlers.NewDocumentTypesHandler(store),
		Folders:       handlers.NewFoldersHandler(store),
		Files:         handlers.NewFilesHandler(store),
		Tags:          handlers.NewTagsHandler(store),
		// Phase 3: HR
		HR: handlers.NewHRHandler(store),
		// Phase 4: projects, catalog and procurement
		Projects: projectsHandler,
	}

	// Setup routes
	mux := http.NewServeMux()
	routes.RegisterRoutes(mux, api, authMiddleware, rbacService)

	// CORS configuration
	allowedOrigins, err := parseCORSAllowedOrigins(os.Getenv("CORS_ALLOWED_ORIGINS"))
	if err != nil {
		logger.Error("Invalid CORS configuration", "error", err)
		os.Exit(1)
	}
	c := cors.New(cors.Options{
		AllowedOrigins:   allowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true,
		Debug:            false,
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = os.Getenv("SERVER_PORT")
	}
	if port == "" {
		port = "8000"
	}

	logger.Info("Starting server", "port", port)
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           c.Handler(recoverPanics(logRequests(mux))),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// recoverPanics keeps one bad request from taking the desktop app's local API
// down. The handlers rely on this when a transaction panics after a rollback.
func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				slog.Error("panic recovered", "error", recovered, "path", r.URL.Path)
				httpx.WriteInternalError(w)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// logRequests records one line per call at level Info.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", recorder.status,
			durationLabel, time.Since(start))
	})
}

const durationLabel = "duration"

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func connectDB() (*sql.DB, error) {
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort := getEnv("DB_PORT", "3307")
	dbUser := getEnv("DB_USER", "root")
	dbPassword := getEnv("DB_PASSWORD", "")
	dbName := getEnv("DB_NAME", "buildflow")

	slog.Info("Connecting to database", "host", dbHost, "port", dbPort, "database", dbName)

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&loc=UTC&charset=utf8mb4&collation=utf8mb4_0900_ai_ci", dbUser, dbPassword, dbHost, dbPort, dbName)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return db, nil
}

func runMigrations() error {
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort := getEnv("DB_PORT", "3307")
	dbUser := getEnv("DB_USER", "root")
	dbPassword := getEnv("DB_PASSWORD", "")
	dbName := getEnv("DB_NAME", "buildflow")

	slog.Info("Connecting to database for migrations", "host", dbHost, "port", dbPort, "database", dbName)

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&loc=UTC&multiStatements=true", dbUser, dbPassword, dbHost, dbPort, dbName)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		return fmt.Errorf("failed to ping database: %w", err)
	}

	// Check if we should drop tables (for development only)
	dropTables := getEnv("DROP_TABLES", "false") == "true"

	if dropTables {
		slog.Warn("Dropping existing tables for clean migration (DROP_TABLES=true)")
		_, err = db.Exec("SET FOREIGN_KEY_CHECKS = 0")
		if err != nil {
			return fmt.Errorf("failed to disable foreign key checks: %w", err)
		}

		tables := []string{
			"attendance_records", "leave_requests", "leave_types", "employee_salaries",
			"employees", "job_positions", "departments", "audit_logs", "auth_tokens",
			"sessions", "invitations", "company_members", "subscriptions",
			"company_settings", "companies", "role_permissions", "roles",
			"users", "permissions", "plans",
		}

		for _, table := range tables {
			_, err = db.Exec(fmt.Sprintf("DROP TABLE IF EXISTS %s", table))
			if err != nil {
				slog.Warn("Failed to drop table", "table", table, "error", err)
			}
		}

		// Reset migration version tables so a clean slate replays everything
		_, err = db.Exec("DROP TABLE IF EXISTS schema_migrations")
		if err != nil {
			slog.Warn("Failed to drop schema_migrations table", "error", err)
		}
		_, err = db.Exec("DROP TABLE IF EXISTS goose_db_version")
		if err != nil {
			slog.Warn("Failed to drop goose_db_version table", "error", err)
		}

		_, err = db.Exec("SET FOREIGN_KEY_CHECKS = 1")
		if err != nil {
			return fmt.Errorf("failed to enable foreign key checks: %w", err)
		}
	}

	slog.Info("Running embedded migrations")

	driver, err := gmymysql.WithInstance(db, &gmymysql.Config{})
	if err != nil {
		return fmt.Errorf("failed to create migration driver: %w", err)
	}
	src, err := iofs.New(migrationfiles.FS, ".")
	if err != nil {
		return fmt.Errorf("failed to create migration source: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "mysql", driver)
	if err != nil {
		return fmt.Errorf("failed to create migrator: %w", err)
	}
	defer func() {
		srcErr, dbErr := m.Close()
		if srcErr != nil {
			slog.Warn("migration source close error", "error", srcErr)
		}
		if dbErr != nil {
			slog.Warn("migration driver close error", "error", dbErr)
		}
	}()

	if err := adoptGooseVersion(db, m); err != nil {
		return fmt.Errorf("failed to adopt goose migration version: %w", err)
	}

	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		return fmt.Errorf("failed to run migrations: %w", err)
	}

	slog.Info("Migrations completed successfully")
	return nil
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
		// Table may not exist on fresh databases.
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1146 {
			return nil
		}
		return err
	}
	if gooseVersion <= 0 {
		return nil
	}

	slog.Info("Adopting goose migration version", "version", gooseVersion)
	return m.Force(int(gooseVersion))
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func parseCORSAllowedOrigins(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return []string{"http://localhost:5173", "http://wails.localhost:*", "http://localhost:*"}, nil
	}

	origins := strings.Split(value, ",")
	for i := range origins {
		origins[i] = strings.TrimSpace(origins[i])
		if origins[i] == "" {
			return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS contains an empty entry")
		}
	}
	return origins, nil
}
