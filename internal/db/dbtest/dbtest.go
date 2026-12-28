// Package dbtest provides helpers for PostgreSQL integration tests that are
// shared by tests of several packages.
package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"truscheck/internal/checkin"
	"truscheck/internal/config"
)

const (
	migrationTestDBPrefix = "truscheck_migrations_test_"
	migrationTestTimeout  = 30 * time.Second
)

// RequireConfig returns the TEST_DB_* connection config or skips the test when
// any of the variables is missing.
func RequireConfig(t *testing.T) config.DBConfig {
	t.Helper()

	host := os.Getenv("TEST_DB_HOST")
	port := os.Getenv("TEST_DB_PORT")
	name := os.Getenv("TEST_DB_NAME")
	user := os.Getenv("TEST_DB_USER")
	password := os.Getenv("TEST_DB_PASSWORD")

	if host == "" || port == "" || name == "" || user == "" || password == "" {
		t.Skip("TEST_DB_* variables are not configured; skipping integration test")
	}

	return config.DBConfig{
		Host:     host,
		Port:     port,
		Name:     name,
		User:     user,
		Password: password,
		SSLMode:  config.DefaultDBSSLMode,
	}
}

// Context returns a context with the integration test timeout, cancelled in cleanup.
func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), migrationTestTimeout)
	t.Cleanup(cancel)
	return ctx
}

// DSN builds the PostgreSQL connection URL for the given database name.
func DSN(cfg config.DBConfig, dbName string) string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.User, cfg.Password),
		Host:   net.JoinHostPort(cfg.Host, cfg.Port),
		Path:   "/" + dbName,
	}

	query := u.Query()
	query.Set("sslmode", cfg.SSLMode)
	u.RawQuery = query.Encode()

	return u.String()
}

// MigrationsDir returns the absolute path of the project's goose migrations
// directory (internal/db/migrations), resolved from this source file.
func MigrationsDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("dbtest: cannot resolve MigrationsDir")
	}

	return filepath.Join(filepath.Dir(file), "..", "migrations")
}

// NewDatabase creates a unique throwaway database for the test and returns a
// connection to it; cleanup drops it WITH (FORCE).
func NewDatabase(t *testing.T, cfg config.DBConfig) *sql.DB {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), migrationTestTimeout)
	defer cancel()

	admin, err := sql.Open("pgx", DSN(cfg, cfg.Name))
	if err != nil {
		t.Fatalf("open maintenance database: %v", err)
	}
	defer admin.Close()
	if err := admin.PingContext(ctx); err != nil {
		t.Fatalf("ping maintenance database: %v", err)
	}

	var suffixBytes [8]byte
	if _, err := rand.Read(suffixBytes[:]); err != nil {
		t.Fatalf("generate throwaway database suffix: %v", err)
	}
	dbName := migrationTestDBPrefix + hex.EncodeToString(suffixBytes[:])

	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+dbName); err != nil {
		t.Fatalf("create throwaway database %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), migrationTestTimeout)
		defer cancel()

		dropDB, err := sql.Open("pgx", DSN(cfg, cfg.Name))
		if err != nil {
			t.Logf("warning: open maintenance database to drop %s: %v", dbName, err)
			return
		}
		defer dropDB.Close()

		if _, err := dropDB.ExecContext(cleanupCtx, "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)"); err != nil {
			t.Logf("warning: drop throwaway database %s: %v", dbName, err)
		}
	})

	db, err := sql.Open("pgx", DSN(cfg, dbName))
	if err != nil {
		t.Fatalf("open throwaway database %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Logf("warning: close throwaway database %s: %v", dbName, err)
		}
	})
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping throwaway database %s: %v", dbName, err)
	}

	return db
}

// NewProvider creates a goose provider for the migrations directory dir.
func NewProvider(t *testing.T, db *sql.DB, dir string) *goose.Provider {
	t.Helper()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS(dir))
	if err != nil {
		t.Fatalf("goose.NewProvider() error = %v", err)
	}
	return provider
}

// TableExists reports whether the table exists in the public schema.
func TableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var exists bool
	if err := db.QueryRow("SELECT to_regclass($1) IS NOT NULL", "public."+table).Scan(&exists); err != nil {
		t.Fatalf("check table %s: %v", table, err)
	}
	return exists
}

// NewRepositoryEnv creates a throwaway database, applies all project
// migrations from MigrationsDir and returns both a database/sql handle and a
// pgxpool pool connected to it.
func NewRepositoryEnv(t *testing.T, ctx context.Context, cfg config.DBConfig) (*sql.DB, *pgxpool.Pool) {
	t.Helper()

	db := NewDatabase(t, cfg)
	provider := NewProvider(t, db, MigrationsDir())
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	var dbName string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("query current database: %v", err)
	}

	pool, err := pgxpool.New(ctx, DSN(cfg, dbName))
	if err != nil {
		t.Fatalf("open pgxpool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping pgxpool: %v", err)
	}

	return db, pool
}

// InsertUsersRow inserts a users row with the given values.
func InsertUsersRow(ctx context.Context, db *sql.DB, id, username, passwordHash, recoveryCodeHash string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO users (id, username, password_hash, recovery_code_hash)
		VALUES ($1::uuid, $2, $3, $4)
	`, id, username, passwordHash, recoveryCodeHash)
	return err
}

// InsertUsersRowWithCity inserts a users row with the given city.
func InsertUsersRowWithCity(ctx context.Context, db *sql.DB, id, username, city, passwordHash, recoveryCodeHash string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO users (id, username, city, password_hash, recovery_code_hash)
		VALUES ($1::uuid, $2, $3, $4, $5)
	`, id, username, city, passwordHash, recoveryCodeHash)
	return err
}

// InsertSessionRow inserts a sessions row with the given values.
func InsertSessionRow(ctx context.Context, db *sql.DB, userID, tokenHash, expiresAt string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO sessions (user_id, token_hash, expires_at)
		VALUES ($1::uuid, $2, $3::timestamptz)
	`, userID, tokenHash, expiresAt)
	return err
}

// InsertCheckInRowAt inserts a check_ins row with the given created_at.
func InsertCheckInRowAt(ctx context.Context, db *sql.DB, id, userID uuid.UUID, status checkin.Status, createdAt time.Time) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO check_ins (id, user_id, status, created_at)
		VALUES ($1::uuid, $2::uuid, $3, $4)
	`, id.String(), userID.String(), string(status), createdAt.UTC())
	return err
}

// CountUsersRows returns the number of rows in users.
func CountUsersRows(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		t.Fatalf("count users rows: %v", err)
	}
	return count
}

// CountSessionsRows returns the number of rows in sessions.
func CountSessionsRows(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&count); err != nil {
		t.Fatalf("count sessions rows: %v", err)
	}
	return count
}

// CountCheckInsRows returns the number of rows in check_ins.
func CountCheckInsRows(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins").Scan(&count); err != nil {
		t.Fatalf("count check_ins rows: %v", err)
	}
	return count
}

// SetUserCheckInsAge moves all check-ins of the user to age microseconds in the past.
func SetUserCheckInsAge(ctx context.Context, db *sql.DB, userID uuid.UUID, age time.Duration) error {
	_, err := db.ExecContext(ctx, `
		UPDATE check_ins
		SET created_at = clock_timestamp() - ($2::bigint * INTERVAL '1 microsecond')
		WHERE user_id = $1::uuid
	`, userID.String(), age.Microseconds())
	return err
}

// AssertPgError fails the test unless err is a PostgreSQL error with the given
// SQLSTATE code and constraint name.
func AssertPgError(t *testing.T, err error, wantCode, wantConstraint string) {
	t.Helper()

	if err == nil {
		t.Fatalf("error = nil, want PostgreSQL error %s (%s)", wantCode, wantConstraint)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("error = %v, want *pgconn.PgError", err)
	}
	if pgErr.Code != wantCode {
		t.Errorf("PostgreSQL error code = %q, want %q", pgErr.Code, wantCode)
	}
	if pgErr.ConstraintName != wantConstraint {
		t.Errorf("PostgreSQL constraint name = %q, want %q", pgErr.ConstraintName, wantConstraint)
	}
}
