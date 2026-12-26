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

	version1Applied := false
	for _, result := range results {
		if result.Source.Version == 1 {
			version1Applied = true
		}
	}
	if !version1Applied {
		t.Fatalf("Up() results = %+v, want migration version 1 applied", results)
	}

	assertUsersColumns(t, ctx, db)
	assertUsersPrimaryKey(t, ctx, db)
	assertUsersUniqueIndex(t, ctx, db, "users_email_lower_key", "lower(email)")
	assertUsersUniqueIndex(t, ctx, db, "users_username_lower_key", "lower(username)")

	if err := insertUsersRow(ctx, db, "00000000-0000-0000-0000-000000000001", "alice", "alice@example.com", "hash-1"); err != nil {
		t.Fatalf("insert base users row: %v", err)
	}

	err = insertUsersRow(ctx, db, "00000000-0000-0000-0000-000000000002", "bob", "ALICE@EXAMPLE.COM", "hash-2")
	assertUniqueViolation(t, err, "users_email_lower_key")

	err = insertUsersRow(ctx, db, "00000000-0000-0000-0000-000000000003", "ALICE", "bob@example.com", "hash-3")
	assertUniqueViolation(t, err, "users_username_lower_key")

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 1 {
		t.Errorf("users row count = %d, want 1", count)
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

func assertUsersColumns(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	rows, err := db.QueryContext(ctx, `
		SELECT column_name, data_type, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'users'
		ORDER BY ordinal_position
	`)
	if err != nil {
		t.Fatalf("query users columns: %v", err)
	}
	defer rows.Close()

	type columnInfo struct {
		dataType   string
		nullable   string
		defaultVal sql.NullString
	}

	got := make(map[string]columnInfo)
	order := make([]string, 0, 5)
	for rows.Next() {
		var name string
		var info columnInfo
		if err := rows.Scan(&name, &info.dataType, &info.nullable, &info.defaultVal); err != nil {
			t.Fatalf("scan users column: %v", err)
		}
		got[name] = info
		order = append(order, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate users columns: %v", err)
	}

	want := map[string]struct {
		dataType   string
		hasDefault bool
	}{
		"id":            {dataType: "uuid"},
		"username":      {dataType: "text"},
		"email":         {dataType: "text"},
		"password_hash": {dataType: "text"},
		"created_at":    {dataType: "timestamp with time zone", hasDefault: true},
	}

	if len(got) != len(want) {
		t.Fatalf("users columns = %v, want exactly %d columns: %v", order, len(want), want)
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
		if w.hasDefault {
			if !g.defaultVal.Valid || !strings.Contains(strings.ToLower(g.defaultVal.String), "now") {
				t.Errorf("column %q default = %v, want now()", name, g.defaultVal.String)
			}
		} else if g.defaultVal.Valid {
			t.Errorf("column %q default = %q, want no default", name, g.defaultVal.String)
		}
	}
	if _, ok := got["password"]; ok {
		t.Error("users table has plaintext password column")
	}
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

func insertUsersRow(ctx context.Context, db *sql.DB, id, username, email, passwordHash string) error {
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
