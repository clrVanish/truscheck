package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCheckInsMigrationUpSchema(t *testing.T) {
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
	for _, wantVersion := range []int64{1, 2, 3, 4} {
		if !appliedVersions[wantVersion] {
			t.Fatalf("Up() results = %+v, want migration version %d applied", results, wantVersion)
		}
	}

	if !migrationTableExists(t, db, "check_ins") {
		t.Fatal("check_ins table does not exist after Up()")
	}

	assertCheckInsColumns(t, ctx, db)
	assertCheckInsPrimaryKey(t, ctx, db)
	assertCheckInsForeignKey(t, ctx, db)
	assertCheckInsStatusCheck(t, ctx, db)
	assertCheckInsIndex(t, ctx, db)

	assertSessionsColumns(t, ctx, db)
	assertSessionsPrimaryKey(t, ctx, db)
	assertSessionsForeignKey(t, ctx, db)

	assertUsersColumns00002(t, ctx, db)
	assertUsersPrimaryKey(t, ctx, db)
	assertUsersUniqueIndex(t, ctx, db, "users_username_lower_key", "lower(username)")
	assertUsersIndexAbsent(t, ctx, db, "users_email_lower_key")

	assertApplicationTables(t, ctx, db, []string{"check_ins", "sessions", "users"})
}

func TestCheckInsMigrationConstraints(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	const userID = "00000000-0000-0000-0000-000000000001"
	if err := insertUsersRow(ctx, db, userID, "alice", "hash-1", "recovery-hash-1"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	const firstID = "00000000-0000-0000-0000-000000000101"
	if err := insertCheckInRow(ctx, db, firstID, userID, "wearing_underwear"); err != nil {
		t.Fatalf("insert first check-in row: %v", err)
	}

	var createdAt time.Time
	if err := db.QueryRowContext(ctx, "SELECT created_at FROM check_ins WHERE id = $1::uuid", firstID).Scan(&createdAt); err != nil {
		t.Fatalf("query inserted check-in created_at: %v", err)
	}
	if createdAt.IsZero() {
		t.Error("inserted check-in created_at = zero, want default now()")
	}

	const secondID = "00000000-0000-0000-0000-000000000102"
	if err := insertCheckInRow(ctx, db, secondID, userID, "not_wearing_underwear"); err != nil {
		t.Fatalf("insert second check-in row: %v", err)
	}

	if got := countCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count = %d, want 2", got)
	}

	err := insertCheckInRow(ctx, db, firstID, userID, "wearing_underwear")
	assertUniqueViolation(t, err, "check_ins_pkey")

	err = insertCheckInRow(ctx, db, "00000000-0000-0000-0000-000000000103", "00000000-0000-0000-0000-000000000099", "wearing_underwear")
	assertPgError(t, err, "23503", "check_ins_user_id_fkey")

	err = insertCheckInRow(ctx, db, "00000000-0000-0000-0000-000000000104", userID, "wearing_socks")
	assertPgError(t, err, "23514", "check_ins_status_check")

	err = insertCheckInRow(ctx, db, "00000000-0000-0000-0000-000000000105", userID, "Wearing_Underwear")
	assertPgError(t, err, "23514", "check_ins_status_check")

	if got := countCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after rejected inserts = %d, want 2", got)
	}

	_, err = db.ExecContext(ctx, "DELETE FROM users WHERE id = $1::uuid", userID)
	assertPgError(t, err, "23503", "check_ins_user_id_fkey")

	if got := countCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after restricted user delete = %d, want 2", got)
	}
	if got := countUsersRows(t, ctx, db); got != 1 {
		t.Errorf("users row count after restricted user delete = %d, want 1", got)
	}
}

func TestCheckInsMigrationDown(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	const userID = "00000000-0000-0000-0000-000000000001"
	if err := insertUsersRow(ctx, db, userID, "alice", "hash-1", "recovery-hash-1"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}
	if err := insertSessionRow(ctx, db, userID, "token-hash-1", "2026-12-27T12:00:00Z"); err != nil {
		t.Fatalf("insert session row: %v", err)
	}
	if err := insertCheckInRow(ctx, db, "00000000-0000-0000-0000-000000000101", userID, "wearing_underwear"); err != nil {
		t.Fatalf("insert check-in row: %v", err)
	}

	result, err := provider.Down(ctx)
	if err != nil {
		t.Fatalf("Down() error = %v", err)
	}
	if got := result.Source.Version; got != 4 {
		t.Errorf("rolled back migration version = %d, want 4", got)
	}
	if got := gooseLatestAppliedVersion(t, db); got != 3 {
		t.Errorf("latest applied version after Down() = %d, want 3", got)
	}
	if migrationTableExists(t, db, "check_ins") {
		t.Error("check_ins table still exists after 00004 Down()")
	}
	if !migrationTableExists(t, db, "users") {
		t.Fatal("users table does not exist after 00004 Down()")
	}
	if !migrationTableExists(t, db, "sessions") {
		t.Fatal("sessions table does not exist after 00004 Down()")
	}
	if got := countUsersRows(t, ctx, db); got != 1 {
		t.Errorf("users row count after 00004 Down() = %d, want 1", got)
	}
	if got := countSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count after 00004 Down() = %d, want 1", got)
	}

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("DownTo(0) error = %v", err)
	}
	if got := gooseLatestAppliedVersion(t, db); got != 0 {
		t.Errorf("latest applied version after DownTo(0) = %d, want 0", got)
	}
	if migrationTableExists(t, db, "sessions") {
		t.Error("sessions table still exists after DownTo(0)")
	}
	if migrationTableExists(t, db, "users") {
		t.Error("users table still exists after DownTo(0)")
	}
}

func assertCheckInsColumns(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	assertTableColumns(t, ctx, db, "check_ins", map[string]usersColumnExpectation{
		"id":         {dataType: "uuid"},
		"user_id":    {dataType: "uuid"},
		"status":     {dataType: "text"},
		"created_at": {dataType: "timestamp with time zone", defaultContains: "now"},
	})
}

func assertCheckInsPrimaryKey(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var column string
	err := db.QueryRowContext(ctx, `
		SELECT ccu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.constraint_column_usage ccu
		  ON ccu.constraint_schema = tc.constraint_schema
		 AND ccu.constraint_name = tc.constraint_name
		WHERE tc.constraint_schema = 'public'
		  AND tc.table_name = 'check_ins'
		  AND tc.constraint_type = 'PRIMARY KEY'
	`).Scan(&column)
	if err != nil {
		t.Fatalf("query check_ins primary key: %v", err)
	}
	if column != "id" {
		t.Errorf("check_ins primary key column = %q, want %q", column, "id")
	}
}

func assertCheckInsForeignKey(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var (
		name       string
		definition string
	)
	err := db.QueryRowContext(ctx, `
		SELECT conname, pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.check_ins'::regclass AND contype = 'f'
	`).Scan(&name, &definition)
	if err != nil {
		t.Fatalf("query check_ins foreign key: %v", err)
	}
	if name != "check_ins_user_id_fkey" {
		t.Errorf("check_ins foreign key name = %q, want %q", name, "check_ins_user_id_fkey")
	}
	for _, part := range []string{"FOREIGN KEY (user_id)", "REFERENCES users(id)", "ON DELETE RESTRICT"} {
		if !strings.Contains(definition, part) {
			t.Errorf("check_ins foreign key definition %q does not contain %q", definition, part)
		}
	}
}

func assertCheckInsStatusCheck(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var (
		name       string
		definition string
	)
	err := db.QueryRowContext(ctx, `
		SELECT conname, pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.check_ins'::regclass AND contype = 'c'
	`).Scan(&name, &definition)
	if err != nil {
		t.Fatalf("query check_ins status check constraint: %v", err)
	}
	if name != "check_ins_status_check" {
		t.Errorf("check_ins check constraint name = %q, want %q", name, "check_ins_status_check")
	}
	for _, part := range []string{"wearing_underwear", "not_wearing_underwear"} {
		if !strings.Contains(definition, part) {
			t.Errorf("check_ins check constraint definition %q does not contain %q", definition, part)
		}
	}
}

func assertCheckInsIndex(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	const indexName = "check_ins_user_id_created_at_idx"
	var def string
	err := db.QueryRowContext(ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'check_ins' AND indexname = $1
	`, indexName).Scan(&def)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("index %q does not exist on check_ins", indexName)
	}
	if err != nil {
		t.Fatalf("query index %q: %v", indexName, err)
	}
	if !strings.Contains(def, "(user_id, created_at DESC)") {
		t.Errorf("index %q definition %q does not contain %q", indexName, def, "(user_id, created_at DESC)")
	}
}

func insertCheckInRow(ctx context.Context, db *sql.DB, id, userID, status string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO check_ins (id, user_id, status)
		VALUES ($1::uuid, $2::uuid, $3)
	`, id, userID, status)
	return err
}

func countCheckInsRows(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins").Scan(&count); err != nil {
		t.Fatalf("count check_ins rows: %v", err)
	}
	return count
}
