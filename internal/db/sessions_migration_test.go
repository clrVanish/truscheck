package db_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"truscheck/internal/db/dbtest"
)

func TestSessionsMigrationUpSchema(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db := dbtest.NewDatabase(t, cfg)
	provider := dbtest.NewProvider(t, db, dbtest.MigrationsDir())

	results, err := provider.UpTo(ctx, 3)
	if err != nil {
		t.Fatalf("UpTo(3) error = %v", err)
	}

	appliedVersions := make(map[int64]bool, len(results))
	for _, result := range results {
		appliedVersions[result.Source.Version] = true
	}
	for _, wantVersion := range []int64{1, 2, 3} {
		if !appliedVersions[wantVersion] {
			t.Fatalf("Up() results = %+v, want migration version %d applied", results, wantVersion)
		}
	}

	if !dbtest.TableExists(t, db, "sessions") {
		t.Fatal("sessions table does not exist after Up()")
	}

	assertSessionsColumns(t, ctx, db)
	assertSessionsPrimaryKey(t, ctx, db)
	assertSessionsForeignKey(t, ctx, db)

	assertUsersColumns00002(t, ctx, db)
	assertUsersPrimaryKey(t, ctx, db)
	assertUsersUniqueIndex(t, ctx, db, "users_username_lower_key", "lower(username)")
	assertUsersIndexAbsent(t, ctx, db, "users_email_lower_key")

	assertApplicationTables(t, ctx, db, []string{"sessions", "users"})
}

func TestSessionsMigrationConstraints(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db := dbtest.NewDatabase(t, cfg)
	provider := dbtest.NewProvider(t, db, dbtest.MigrationsDir())

	if _, err := provider.UpTo(ctx, 3); err != nil {
		t.Fatalf("UpTo(3) error = %v", err)
	}

	const userID = "00000000-0000-0000-0000-000000000001"
	if err := dbtest.InsertUsersRow(ctx, db, userID, "alice", "hash-1", "recovery-hash-1"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	if err := dbtest.InsertSessionRow(ctx, db, userID, "token-hash-1", "2026-12-27T12:00:00Z"); err != nil {
		t.Fatalf("insert session row: %v", err)
	}

	err := dbtest.InsertSessionRow(ctx, db, userID, "token-hash-1", "2026-12-27T12:00:00Z")
	assertUniqueViolation(t, err, "sessions_pkey")

	err = dbtest.InsertSessionRow(ctx, db, "00000000-0000-0000-0000-000000000099", "token-hash-2", "2026-12-27T12:00:00Z")
	dbtest.AssertPgError(t, err, "23503", "sessions_user_id_fkey")

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count = %d, want 1", got)
	}

	if _, err := db.ExecContext(ctx, "DELETE FROM users WHERE id = $1::uuid", userID); err != nil {
		t.Fatalf("delete user: %v", err)
	}

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 0 {
		t.Errorf("sessions row count after user delete = %d, want 0 (ON DELETE CASCADE)", got)
	}
}

func TestSessionsMigrationDown(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db := dbtest.NewDatabase(t, cfg)
	provider := dbtest.NewProvider(t, db, dbtest.MigrationsDir())

	if _, err := provider.UpTo(ctx, 3); err != nil {
		t.Fatalf("UpTo(3) error = %v", err)
	}

	const userID = "00000000-0000-0000-0000-000000000001"
	if err := dbtest.InsertUsersRow(ctx, db, userID, "alice", "hash-1", "recovery-hash-1"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}
	if err := dbtest.InsertSessionRow(ctx, db, userID, "token-hash-1", "2026-12-27T12:00:00Z"); err != nil {
		t.Fatalf("insert session row: %v", err)
	}

	result, err := provider.Down(ctx)
	if err != nil {
		t.Fatalf("Down() error = %v", err)
	}
	if got := result.Source.Version; got != 3 {
		t.Errorf("rolled back migration version = %d, want 3", got)
	}
	if got := gooseLatestAppliedVersion(t, db); got != 2 {
		t.Errorf("latest applied version after Down() = %d, want 2", got)
	}
	if dbtest.TableExists(t, db, "sessions") {
		t.Error("sessions table still exists after 00003 Down()")
	}
	if !dbtest.TableExists(t, db, "users") {
		t.Fatal("users table does not exist after 00003 Down()")
	}
	if got := dbtest.CountUsersRows(t, ctx, db); got != 1 {
		t.Errorf("users row count after 00003 Down() = %d, want 1", got)
	}

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("DownTo(0) error = %v", err)
	}
	if got := gooseLatestAppliedVersion(t, db); got != 0 {
		t.Errorf("latest applied version after DownTo(0) = %d, want 0", got)
	}
	if dbtest.TableExists(t, db, "users") {
		t.Error("users table still exists after DownTo(0)")
	}
}

func assertSessionsColumns(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	assertTableColumns(t, ctx, db, "sessions", map[string]usersColumnExpectation{
		"user_id":    {dataType: "uuid"},
		"token_hash": {dataType: "text"},
		"expires_at": {dataType: "timestamp with time zone"},
		"created_at": {dataType: "timestamp with time zone", defaultContains: "now"},
	})
}

func assertSessionsPrimaryKey(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var column string
	err := db.QueryRowContext(ctx, `
		SELECT ccu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.constraint_column_usage ccu
		  ON ccu.constraint_schema = tc.constraint_schema
		 AND ccu.constraint_name = tc.constraint_name
		WHERE tc.constraint_schema = 'public'
		  AND tc.table_name = 'sessions'
		  AND tc.constraint_type = 'PRIMARY KEY'
	`).Scan(&column)
	if err != nil {
		t.Fatalf("query sessions primary key: %v", err)
	}
	if column != "token_hash" {
		t.Errorf("sessions primary key column = %q, want %q", column, "token_hash")
	}
}

func assertSessionsForeignKey(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var (
		name       string
		definition string
	)
	err := db.QueryRowContext(ctx, `
		SELECT conname, pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.sessions'::regclass AND contype = 'f'
	`).Scan(&name, &definition)
	if err != nil {
		t.Fatalf("query sessions foreign key: %v", err)
	}
	if name != "sessions_user_id_fkey" {
		t.Errorf("sessions foreign key name = %q, want %q", name, "sessions_user_id_fkey")
	}
	for _, part := range []string{"FOREIGN KEY (user_id)", "REFERENCES users(id)", "ON DELETE CASCADE"} {
		if !strings.Contains(definition, part) {
			t.Errorf("sessions foreign key definition %q does not contain %q", definition, part)
		}
	}
}

func assertApplicationTables(t *testing.T, ctx context.Context, db *sql.DB, want []string) {
	t.Helper()

	rows, err := db.QueryContext(ctx, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'public'
		  AND table_type = 'BASE TABLE'
		  AND table_name <> 'goose_db_version'
		ORDER BY table_name
	`)
	if err != nil {
		t.Fatalf("query application tables: %v", err)
	}
	defer rows.Close()

	var got []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan application table: %v", err)
		}
		got = append(got, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate application tables: %v", err)
	}

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("application tables = %v, want %v (excluding goose_db_version)", got, want)
	}
}
