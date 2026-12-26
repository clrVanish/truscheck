package main

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/user"
)

const createUserInjectionHash = `hash'); DROP TABLE users; --`

func TestUserRepositoryCreate(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	before := time.Now().UTC()
	created, err := repo.Create(ctx, user.CreateUserParams{
		Username:     "  Alice_01  ",
		Email:        "  Alice@Example.COM  ",
		PasswordHash: createUserInjectionHash,
	})
	after := time.Now().UTC()
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if created.ID == uuid.Nil {
		t.Error("Create() ID = uuid.Nil, want generated UUID")
	}
	if got := created.ID.Version(); got != uuid.Version(4) {
		t.Errorf("Create() ID version = %v, want 4 (UUID v4)", got)
	}
	if got, want := created.Username, "alice_01"; got != want {
		t.Errorf("Create() Username = %q, want %q", got, want)
	}
	if got, want := created.Email, "alice@example.com"; got != want {
		t.Errorf("Create() Email = %q, want %q", got, want)
	}
	if got := created.PasswordHash; got != createUserInjectionHash {
		t.Errorf("Create() PasswordHash = %q, want verbatim %q", got, createUserInjectionHash)
	}
	if loc := created.CreatedAt.Location(); loc != time.UTC {
		t.Errorf("Create() CreatedAt.Location() = %v, want time.UTC", loc)
	}
	if created.CreatedAt.Before(before.Add(-time.Second)) || created.CreatedAt.After(after.Add(time.Second)) {
		t.Errorf("Create() CreatedAt = %v, want within [%v, %v]", created.CreatedAt, before, after)
	}

	var (
		persistedID        string
		persistedUsername  string
		persistedEmail     string
		persistedHash      string
		persistedCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT id::text, username, email, password_hash, created_at
		FROM users
		WHERE id = $1::uuid
	`, created.ID.String()).Scan(&persistedID, &persistedUsername, &persistedEmail, &persistedHash, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted user: %v", err)
	}
	if persistedID != created.ID.String() {
		t.Errorf("persisted id = %q, want %q", persistedID, created.ID)
	}
	if persistedUsername != created.Username {
		t.Errorf("persisted username = %q, want %q", persistedUsername, created.Username)
	}
	if persistedEmail != created.Email {
		t.Errorf("persisted email = %q, want %q", persistedEmail, created.Email)
	}
	if persistedHash != created.PasswordHash {
		t.Errorf("persisted password_hash = %q, want %q", persistedHash, created.PasswordHash)
	}
	if !persistedCreatedAt.Equal(created.CreatedAt) {
		t.Errorf("persisted created_at = %v, want %v", persistedCreatedAt, created.CreatedAt)
	}

	if !migrationTableExists(t, db, "users") {
		t.Error("users table no longer exists after inserting injection-looking password hash")
	}
	if got := countUsersRows(t, ctx, db); got != 1 {
		t.Errorf("users row count = %d, want 1", got)
	}
}

func TestUserRepositoryCreateRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	repo := user.NewRepository(nil)

	tests := []struct {
		name    string
		params  user.CreateUserParams
		wantErr error
	}{
		{
			name:    "invalid username",
			params:  user.CreateUserParams{Username: "ab", Email: "alice@example.com", PasswordHash: "hash"},
			wantErr: user.ErrInvalidUsername,
		},
		{
			name:    "invalid email",
			params:  user.CreateUserParams{Username: "alice", Email: "not-an-email", PasswordHash: "hash"},
			wantErr: user.ErrInvalidEmail,
		},
		{
			name:    "empty password hash",
			params:  user.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: ""},
			wantErr: user.ErrInvalidPasswordHash,
		},
		{
			name:    "whitespace password hash",
			params:  user.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: " \t\n"},
			wantErr: user.ErrInvalidPasswordHash,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := repo.Create(context.Background(), tc.params)
			if err == nil {
				t.Fatalf("Create() error = nil, want error matching %v", tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Create() error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}
}

func TestUserRepositoryCreateValidation(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	tests := []struct {
		name    string
		params  user.CreateUserParams
		wantErr error
	}{
		{
			name:    "invalid username",
			params:  user.CreateUserParams{Username: "ab", Email: "alice@example.com", PasswordHash: "hash"},
			wantErr: user.ErrInvalidUsername,
		},
		{
			name:    "invalid email",
			params:  user.CreateUserParams{Username: "alice", Email: "not-an-email", PasswordHash: "hash"},
			wantErr: user.ErrInvalidEmail,
		},
		{
			name:    "empty password hash",
			params:  user.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: ""},
			wantErr: user.ErrInvalidPasswordHash,
		},
		{
			name:    "whitespace password hash",
			params:  user.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: " \t\n"},
			wantErr: user.ErrInvalidPasswordHash,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := repo.Create(ctx, tc.params)
			if err == nil {
				t.Fatalf("Create() error = nil, want error matching %v", tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Create() error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
			if got := countUsersRows(t, ctx, db); got != 0 {
				t.Errorf("users row count = %d, want 0", got)
			}
		})
	}
}

func TestUserRepositoryCreateCanceledContext(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	_, err := repo.Create(canceledCtx, user.CreateUserParams{
		Username:     "alice",
		Email:        "alice@example.com",
		PasswordHash: "hash",
	})
	if err == nil {
		t.Fatal("Create() error = nil, want error for canceled context")
	}
	if errors.Is(err, user.ErrNotFound) {
		t.Errorf("Create() error = %v, must not match ErrNotFound", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Create() error = %v, want errors.Is(_, context.Canceled)", err)
	}
	if got := countUsersRows(t, ctx, db); got != 0 {
		t.Errorf("users row count = %d, want 0", got)
	}
}

func TestUserRepositoryCreateDuplicate(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	if _, err := repo.Create(ctx, user.CreateUserParams{
		Username:     "alice",
		Email:        "alice@example.com",
		PasswordHash: "hash-1",
	}); err != nil {
		t.Fatalf("Create() base user error = %v", err)
	}

	tests := []struct {
		name           string
		params         user.CreateUserParams
		wantConstraint string
	}{
		{
			name:           "duplicate email different case",
			params:         user.CreateUserParams{Username: "bob", Email: "ALICE@Example.com", PasswordHash: "hash-2"},
			wantConstraint: "users_email_lower_key",
		},
		{
			name:           "duplicate username different case",
			params:         user.CreateUserParams{Username: "ALICE", Email: "bob@example.com", PasswordHash: "hash-3"},
			wantConstraint: "users_username_lower_key",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := repo.Create(ctx, tc.params)
			if err == nil {
				t.Fatal("Create() error = nil, want unique violation")
			}
			if errors.Is(err, user.ErrNotFound) {
				t.Errorf("Create() error = %v, must not match ErrNotFound", err)
			}
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("Create() error = %v, want *pgconn.PgError", err)
			}
			if pgErr.Code != "23505" {
				t.Errorf("PostgreSQL error code = %q, want 23505", pgErr.Code)
			}
			if pgErr.ConstraintName != tc.wantConstraint {
				t.Errorf("PostgreSQL constraint name = %q, want %q", pgErr.ConstraintName, tc.wantConstraint)
			}
			if got := countUsersRows(t, ctx, db); got != 1 {
				t.Errorf("users row count = %d, want 1", got)
			}
		})
	}
}

func newRepositoryTestEnv(t *testing.T, ctx context.Context, cfg dbConfig) (*sql.DB, *pgxpool.Pool) {
	t.Helper()

	db := newMigrationTestDB(t, cfg)
	provider := newMigrationProvider(t, db, usersMigrationPath)
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	var dbName string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("query current database: %v", err)
	}

	pool, err := pgxpool.New(ctx, migrationTestDSN(cfg, dbName))
	if err != nil {
		t.Fatalf("open pgxpool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping pgxpool: %v", err)
	}

	return db, pool
}

func countUsersRows(t *testing.T, ctx context.Context, db *sql.DB) int {
	t.Helper()

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		t.Fatalf("count users rows: %v", err)
	}
	return count
}
