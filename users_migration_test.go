package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

const usersMigrationPath = "internal/db/migrations"

type usersColumnExpectation struct {
	dataType        string
	defaultContains string
}

func TestUsersMigrationUpSchemaAndUniqueness(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)

	results, err := provider.Up(ctx)
	if err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	appliedVersions := make(map[int64]bool, len(results))
	for _, result := range results {
		appliedVersions[result.Source.Version] = true
	}
	for _, wantVersion := range []int64{1, 2} {
		if !appliedVersions[wantVersion] {
			t.Fatalf("Up() results = %+v, want migration version %d applied", results, wantVersion)
		}
	}

	assertUsersColumns00002(t, ctx, db)
	assertUsersPrimaryKey(t, ctx, db)
	assertUsersUniqueIndex(t, ctx, db, "users_username_lower_key", "lower(username)")
	assertUsersIndexAbsent(t, ctx, db, "users_email_lower_key")

	if err := insertUsersRow(ctx, db, "00000000-0000-0000-0000-000000000001", "alice", "hash-1", "recovery-hash-1"); err != nil {
		t.Fatalf("insert base users row: %v", err)
	}

	var city string
	if err := db.QueryRowContext(ctx, "SELECT city FROM users WHERE id = $1::uuid", "00000000-0000-0000-0000-000000000001").Scan(&city); err != nil {
		t.Fatalf("query inserted users city: %v", err)
	}
	if city != "Другой" {
		t.Errorf("inserted users city = %q, want %q", city, "Другой")
	}

	err = insertUsersRow(ctx, db, "00000000-0000-0000-0000-000000000002", "ALICE", "hash-2", "recovery-hash-2")
	assertUniqueViolation(t, err, "users_username_lower_key")

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 1 {
		t.Errorf("users row count = %d, want 1", count)
	}
}

func TestUsersMigration00002UpDeletesExistingUsers(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)

	if _, err := provider.UpTo(ctx, 1); err != nil {
		t.Fatalf("UpTo(1) error = %v", err)
	}
	if err := insertLegacyUsersRow(ctx, db, "00000000-0000-0000-0000-000000000001", "alice", "alice@example.com", "hash-1"); err != nil {
		t.Fatalf("insert legacy users row: %v", err)
	}

	results, err := provider.UpTo(ctx, 2)
	if err != nil {
		t.Fatalf("UpTo(2) error = %v", err)
	}
	if len(results) != 1 || results[0].Source.Version != 2 {
		t.Fatalf("UpTo(2) results = %+v, want only migration version 2 applied", results)
	}

	if got := gooseLatestAppliedVersion(t, db); got != 2 {
		t.Errorf("latest applied version = %d, want 2", got)
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 0 {
		t.Errorf("users row count after 00002 Up = %d, want 0", count)
	}

	assertUsersColumns00002(t, ctx, db)
	assertUsersIndexAbsent(t, ctx, db, "users_email_lower_key")
}

func TestUsersMigration00002DownRestoresSchema(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)

	if _, err := provider.UpTo(ctx, 1); err != nil {
		t.Fatalf("UpTo(1) error = %v", err)
	}
	if err := insertLegacyUsersRow(ctx, db, "00000000-0000-0000-0000-000000000001", "alice", "alice@example.com", "hash-1"); err != nil {
		t.Fatalf("insert legacy users row: %v", err)
	}
	if _, err := provider.UpTo(ctx, 2); err != nil {
		t.Fatalf("UpTo(2) error = %v", err)
	}

	result, err := provider.Down(ctx)
	if err != nil {
		t.Fatalf("Down() error = %v", err)
	}
	if got := result.Source.Version; got != 2 {
		t.Errorf("rolled back migration version = %d, want 2", got)
	}
	if got := gooseLatestAppliedVersion(t, db); got != 1 {
		t.Errorf("latest applied version after Down() = %d, want 1", got)
	}
	if !migrationTableExists(t, db, "users") {
		t.Fatal("users table does not exist after 00002 Down()")
	}

	assertUsersColumns00001(t, ctx, db)
	assertUsersPrimaryKey(t, ctx, db)
	assertUsersUniqueIndex(t, ctx, db, "users_email_lower_key", "lower(email)")
	assertUsersUniqueIndex(t, ctx, db, "users_username_lower_key", "lower(username)")

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		t.Fatalf("count users after 00002 Down: %v", err)
	}
	if count != 0 {
		t.Errorf("users row count after 00002 Down = %d, want 0", count)
	}
}

func TestUsersMigrationDown(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}
	if !migrationTableExists(t, db, "users") {
		t.Fatal("users table does not exist after Up()")
	}

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("DownTo(0) error = %v", err)
	}
	if migrationTableExists(t, db, "users") {
		t.Error("users table still exists after DownTo(0)")
	}
	if got := gooseLatestAppliedVersion(t, db); got != 0 {
		t.Errorf("latest applied version after DownTo(0) = %d, want 0", got)
	}
}

func assertUsersColumns00001(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	assertUsersColumns(t, ctx, db, map[string]usersColumnExpectation{
		"id":            {dataType: "uuid"},
		"username":      {dataType: "text"},
		"email":         {dataType: "text"},
		"password_hash": {dataType: "text"},
		"created_at":    {dataType: "timestamp with time zone", defaultContains: "now"},
	})
}

func assertUsersColumns00002(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	assertUsersColumns(t, ctx, db, map[string]usersColumnExpectation{
		"id":                 {dataType: "uuid"},
		"username":           {dataType: "text"},
		"password_hash":      {dataType: "text"},
		"created_at":         {dataType: "timestamp with time zone", defaultContains: "now"},
		"city":               {dataType: "text", defaultContains: "'Другой'"},
		"recovery_code_hash": {dataType: "text"},
	})
}

func assertUsersColumns(t *testing.T, ctx context.Context, db *sql.DB, want map[string]usersColumnExpectation) {
	t.Helper()

	got := assertTableColumns(t, ctx, db, "users", want)
	if _, ok := got["password"]; ok {
		t.Error("users table has plaintext password column")
	}
}

func assertTableColumns(t *testing.T, ctx context.Context, db *sql.DB, table string, want map[string]usersColumnExpectation) map[string]struct{} {
	t.Helper()

	rows, err := db.QueryContext(ctx, `
		SELECT column_name, data_type, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1
		ORDER BY ordinal_position
	`, table)
	if err != nil {
		t.Fatalf("query %s columns: %v", table, err)
	}
	defer rows.Close()

	type columnInfo struct {
		dataType   string
		nullable   string
		defaultVal sql.NullString
	}

	got := make(map[string]columnInfo)
	order := make([]string, 0, len(want))
	for rows.Next() {
		var name string
		var info columnInfo
		if err := rows.Scan(&name, &info.dataType, &info.nullable, &info.defaultVal); err != nil {
			t.Fatalf("scan %s column: %v", table, err)
		}
		got[name] = info
		order = append(order, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %s columns: %v", table, err)
	}

	if len(got) != len(want) {
		t.Fatalf("%s columns = %v, want exactly %d columns: %v", table, order, len(want), want)
	}
	gotNames := make(map[string]struct{}, len(got))
	for name := range got {
		gotNames[name] = struct{}{}
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("missing column %q; got columns %v", name, order)
			continue
		}
		if g.dataType != w.dataType {
			t.Errorf("column %q type = %q, want %q", name, g.dataType, w.dataType)
		}
		if g.nullable != "NO" {
			t.Errorf("column %q nullable = %q, want NO", name, g.nullable)
		}
		if w.defaultContains != "" {
			if !g.defaultVal.Valid || !strings.Contains(strings.ToLower(g.defaultVal.String), strings.ToLower(w.defaultContains)) {
				t.Errorf("column %q default = %v, want value containing %q", name, g.defaultVal.String, w.defaultContains)
			}
		} else if g.defaultVal.Valid {
			t.Errorf("column %q default = %q, want no default", name, g.defaultVal.String)
		}
	}

	return gotNames
}

func assertUsersPrimaryKey(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var column string
	err := db.QueryRowContext(ctx, `
		SELECT ccu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.constraint_column_usage ccu
		  ON ccu.constraint_schema = tc.constraint_schema
		 AND ccu.constraint_name = tc.constraint_name
		WHERE tc.constraint_schema = 'public'
		  AND tc.table_name = 'users'
		  AND tc.constraint_type = 'PRIMARY KEY'
	`).Scan(&column)
	if err != nil {
		t.Fatalf("query users primary key: %v", err)
	}
	if column != "id" {
		t.Errorf("users primary key column = %q, want %q", column, "id")
	}
}

func assertUsersUniqueIndex(t *testing.T, ctx context.Context, db *sql.DB, indexName, expression string) {
	t.Helper()

	var def string
	err := db.QueryRowContext(ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'users' AND indexname = $1
	`, indexName).Scan(&def)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("index %q does not exist on users", indexName)
	}
	if err != nil {
		t.Fatalf("query index %q: %v", indexName, err)
	}
	if !strings.Contains(def, "UNIQUE") {
		t.Errorf("index %q definition %q is not UNIQUE", indexName, def)
	}
	if !strings.Contains(def, expression) {
		t.Errorf("index %q definition %q does not contain expression %q", indexName, def, expression)
	}
}

func assertUsersIndexAbsent(t *testing.T, ctx context.Context, db *sql.DB, indexName string) {
	t.Helper()

	var exists bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_indexes
			WHERE schemaname = 'public' AND tablename = 'users' AND indexname = $1
		)
	`, indexName).Scan(&exists)
	if err != nil {
		t.Fatalf("check index %q absence: %v", indexName, err)
	}
	if exists {
		t.Errorf("index %q exists on users, want absent", indexName)
	}
}

func insertUsersRow(ctx context.Context, db *sql.DB, id, username, passwordHash, recoveryCodeHash string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO users (id, username, password_hash, recovery_code_hash)
		VALUES ($1::uuid, $2, $3, $4)
	`, id, username, passwordHash, recoveryCodeHash)
	return err
}

func insertLegacyUsersRow(ctx context.Context, db *sql.DB, id, username, email, passwordHash string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO users (id, username, email, password_hash)
		VALUES ($1::uuid, $2, $3, $4)
	`, id, username, email, passwordHash)
	return err
}

func assertUniqueViolation(t *testing.T, err error, wantConstraint string) {
	t.Helper()

	if err == nil {
		t.Fatalf("insert error = nil, want unique violation %s", wantConstraint)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("insert error = %v, want *pgconn.PgError", err)
	}
	if pgErr.Code != "23505" {
		t.Errorf("PostgreSQL error code = %q, want 23505", pgErr.Code)
	}
	if pgErr.ConstraintName != wantConstraint {
		t.Errorf("PostgreSQL constraint name = %q, want %q", pgErr.ConstraintName, wantConstraint)
	}
}
