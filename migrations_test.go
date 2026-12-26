package main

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
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const (
	migrationTestDBPrefix = "truscheck_migrations_test_"
	migrationTestTimeout  = 30 * time.Second

	createVerifyTableMigration = `-- +goose Up
CREATE TABLE verify_table (id int PRIMARY KEY);

-- +goose Down
DROP TABLE verify_table;
`
)

func TestMigrationsCleanDBUp(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	dir := t.TempDir()
	writeMigration(t, dir, "00001_verify.sql", createVerifyTableMigration)
	provider := newMigrationProvider(t, db, dir)

	results, err := provider.Up(ctx)
	if err != nil {
		t.Fatalf("Up() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("Up() applied %d migrations, want 1", len(results))
	}
	if got := results[0].Source.Version; got != 1 {
		t.Errorf("applied migration version = %d, want 1", got)
	}

	if !migrationTableExists(t, db, "verify_table") {
		t.Error("verify_table was not created")
	}
	if got := gooseLatestAppliedVersion(t, db); got != 1 {
		t.Errorf("latest applied version = %d, want 1", got)
	}
	if got := gooseAppliedVersionCount(t, db, 1); got != 1 {
		t.Errorf("goose_db_version rows for version 1 = %d, want 1", got)
	}
}

func TestMigrationsIdempotentReRun(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	dir := t.TempDir()
	writeMigration(t, dir, "00001_verify.sql", createVerifyTableMigration)
	provider := newMigrationProvider(t, db, dir)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("first Up() error = %v", err)
	}

	rowsBefore := gooseVersionRowCount(t, db)
	latestBefore := gooseLatestAppliedVersion(t, db)

	results, err := provider.Up(ctx)
	if err != nil {
		t.Fatalf("second Up() error = %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("second Up() applied %d migrations, want 0", len(results))
	}
	if got := gooseVersionRowCount(t, db); got != rowsBefore {
		t.Errorf("goose_db_version row count after re-run = %d, want %d", got, rowsBefore)
	}
	if got := gooseLatestAppliedVersion(t, db); got != latestBefore {
		t.Errorf("latest applied version after re-run = %d, want %d", got, latestBefore)
	}
	if !migrationTableExists(t, db, "verify_table") {
		t.Error("verify_table no longer exists after re-run")
	}
}

func TestMigrationsDownRollback(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	dir := t.TempDir()
	writeMigration(t, dir, "00001_verify.sql", createVerifyTableMigration)
	provider := newMigrationProvider(t, db, dir)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	result, err := provider.Down(ctx)
	if err != nil {
		t.Fatalf("Down() error = %v", err)
	}
	if got := result.Source.Version; got != 1 {
		t.Errorf("rolled back migration version = %d, want 1", got)
	}

	if migrationTableExists(t, db, "verify_table") {
		t.Error("verify_table still exists after Down()")
	}
	if got := gooseLatestAppliedVersion(t, db); got != 0 {
		t.Errorf("latest applied version after Down() = %d, want 0", got)
	}
	if got := gooseAppliedVersionCount(t, db, 1); got != 0 {
		t.Errorf("goose_db_version rows for version 1 after Down() = %d, want 0", got)
	}
	if got := gooseVersionRowCount(t, db); got != 1 {
		t.Errorf("goose_db_version row count after Down() = %d, want 1 (zero version row)", got)
	}
}

func TestMigrationsErrorPropagates(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	dir := t.TempDir()
	writeMigration(t, dir, "00001_broken.sql", `-- +goose Up
CREATE TABL broken_syntax;

-- +goose Down
SELECT 1;
`)
	provider := newMigrationProvider(t, db, dir)

	_, err := provider.Up(ctx)
	if err == nil {
		t.Fatal("Up() error = nil, want error")
	}

	var partialErr *goose.PartialError
	if !errors.As(err, &partialErr) {
		t.Fatalf("Up() error = %v, want *goose.PartialError", err)
	}
	if partialErr.Failed == nil {
		t.Fatal("PartialError.Failed = nil, want failed migration result")
	}
	if got := partialErr.Failed.Source.Version; got != 1 {
		t.Errorf("failed migration version = %d, want 1", got)
	}
	if got := filepath.Base(partialErr.Failed.Source.Path); got != "00001_broken.sql" {
		t.Errorf("failed migration filename = %q, want %q", got, "00001_broken.sql")
	}
	if !strings.Contains(err.Error(), "version:1") {
		t.Errorf("Up() error %q does not identify the failing migration version", err)
	}
	if got := gooseAppliedVersionCount(t, db, 1); got != 0 {
		t.Errorf("goose_db_version rows for failed version 1 = %d, want 0", got)
	}
}

func TestMigrationsTransactionRollbackOnFailure(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	dir := t.TempDir()
	writeMigration(t, dir, "00001_partial.sql", `-- +goose Up
CREATE TABLE verify_partial_table (id int);

THIS IS NOT VALID SQL;

-- +goose Down
DROP TABLE verify_partial_table;
`)
	provider := newMigrationProvider(t, db, dir)

	_, err := provider.Up(ctx)
	if err == nil {
		t.Fatal("Up() error = nil, want error")
	}
	if migrationTableExists(t, db, "verify_partial_table") {
		t.Error("verify_partial_table exists after failed migration; partial state was not rolled back")
	}
	if got := gooseAppliedVersionCount(t, db, 1); got != 0 {
		t.Errorf("goose_db_version rows for failed version 1 = %d, want 0", got)
	}
}

func requireMigrationTestConfig(t *testing.T) dbConfig {
	t.Helper()

	host := os.Getenv("TEST_DB_HOST")
	port := os.Getenv("TEST_DB_PORT")
	name := os.Getenv("TEST_DB_NAME")
	user := os.Getenv("TEST_DB_USER")
	password := os.Getenv("TEST_DB_PASSWORD")

	if host == "" || port == "" || name == "" || user == "" || password == "" {
		t.Skip("TEST_DB_* variables are not configured; skipping integration test")
	}

	return dbConfig{
		Host:     host,
		Port:     port,
		Name:     name,
		User:     user,
		Password: password,
		SSLMode:  defaultDBSSLMode,
	}
}

func migrationTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), migrationTestTimeout)
	t.Cleanup(cancel)
	return ctx
}

func migrationTestDSN(cfg dbConfig, dbName string) string {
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

func newMigrationTestDB(t *testing.T, cfg dbConfig) *sql.DB {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), migrationTestTimeout)
	defer cancel()

	admin, err := sql.Open("pgx", migrationTestDSN(cfg, cfg.Name))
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

		dropDB, err := sql.Open("pgx", migrationTestDSN(cfg, cfg.Name))
		if err != nil {
			t.Logf("warning: open maintenance database to drop %s: %v", dbName, err)
			return
		}
		defer dropDB.Close()

		if _, err := dropDB.ExecContext(cleanupCtx, "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)"); err != nil {
			t.Logf("warning: drop throwaway database %s: %v", dbName, err)
		}
	})

	db, err := sql.Open("pgx", migrationTestDSN(cfg, dbName))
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

func writeMigration(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write migration %s: %v", name, err)
	}
}

func newMigrationProvider(t *testing.T, db *sql.DB, dir string) *goose.Provider {
	t.Helper()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS(dir))
	if err != nil {
		t.Fatalf("goose.NewProvider() error = %v", err)
	}
	return provider
}

func migrationTableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var exists bool
	if err := db.QueryRow("SELECT to_regclass($1) IS NOT NULL", "public."+table).Scan(&exists); err != nil {
		t.Fatalf("check table %s: %v", table, err)
	}
	return exists
}

func gooseVersionRowCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM goose_db_version").Scan(&count); err != nil {
		t.Fatalf("query goose_db_version row count: %v", err)
	}
	return count
}

func gooseLatestAppliedVersion(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var version int64
	if err := db.QueryRow("SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = true").Scan(&version); err != nil {
		t.Fatalf("query latest applied migration version: %v", err)
	}
	return version
}

func gooseAppliedVersionCount(t *testing.T, db *sql.DB, version int64) int {
	t.Helper()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM goose_db_version WHERE version_id = $1 AND is_applied = true", version).Scan(&count); err != nil {
		t.Fatalf("query goose_db_version rows for version %d: %v", version, err)
	}
	return count
}
