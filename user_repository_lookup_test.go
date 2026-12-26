package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"truscheck/internal/user"
)

type userLookup struct {
	name string
	call func(ctx context.Context, repo *user.Repository) (user.User, error)
}

func TestUserRepositoryLookup(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	_, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	alice := createLookupUser(t, ctx, repo, "alice", "alice@example.com")
	obrien := createLookupUser(t, ctx, repo, "obrien", "O'Brien@Example.com")

	tests := []struct {
		userLookup
		want user.User
	}{
		{
			userLookup: userLookup{name: "by id", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
				return r.GetByID(ctx, alice.ID)
			}},
			want: alice,
		},
		{
			userLookup: userLookup{name: "by email normalized", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
				return r.GetByEmail(ctx, "  ALICE@Example.COM  ")
			}},
			want: alice,
		},
		{
			userLookup: userLookup{name: "by email with apostrophe", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
				return r.GetByEmail(ctx, "  o'BRIEN@example.COM ")
			}},
			want: obrien,
		},
		{
			userLookup: userLookup{name: "by username normalized", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
				return r.GetByUsername(ctx, "  ALICE  ")
			}},
			want: alice,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.call(ctx, repo)
			if err != nil {
				t.Fatalf("lookup error = %v", err)
			}
			assertSameUser(t, got, tc.want)
		})
	}
}

func TestUserRepositoryLookupNotFound(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	_, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	createLookupUser(t, ctx, repo, "alice", "alice@example.com")

	for _, tc := range unknownUserLookups() {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.call(ctx, repo)
			if !errors.Is(err, user.ErrNotFound) {
				t.Errorf("lookup error = %v, want errors.Is(_, ErrNotFound)", err)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("lookup error = %v, want errors.Is(_, pgx.ErrNoRows)", err)
			}
		})
	}
}

func TestUserRepositoryLookupRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	// nil pool: invalid input must be rejected before any database access.
	repo := user.NewRepository(nil)
	ctx := context.Background()

	tests := []struct {
		name    string
		lookup  func() (user.User, error)
		wantErr error
	}{
		{
			name:    "invalid email",
			lookup:  func() (user.User, error) { return repo.GetByEmail(ctx, "not-an-email") },
			wantErr: user.ErrInvalidEmail,
		},
		{
			name:    "hostile email",
			lookup:  func() (user.User, error) { return repo.GetByEmail(ctx, "a@example.com' OR '1'='1") },
			wantErr: user.ErrInvalidEmail,
		},
		{
			name:    "invalid username",
			lookup:  func() (user.User, error) { return repo.GetByUsername(ctx, "ab") },
			wantErr: user.ErrInvalidUsername,
		},
		{
			name:    "hostile username",
			lookup:  func() (user.User, error) { return repo.GetByUsername(ctx, "alice' OR '1'='1") },
			wantErr: user.ErrInvalidUsername,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.lookup()
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("lookup error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}
}

func TestUserRepositoryLookupDBError(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	_, pool := newRepositoryTestEnv(t, ctx, cfg)
	repo := user.NewRepository(pool)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	for _, tc := range unknownUserLookups() {
		t.Run("canceled context "+tc.name, func(t *testing.T) {
			_, err := tc.call(canceledCtx, repo)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("lookup error = %v, want errors.Is(_, context.Canceled)", err)
			}
			if errors.Is(err, user.ErrNotFound) {
				t.Errorf("lookup error = %v, must not match ErrNotFound", err)
			}
		})
	}

	pool.Close()

	for _, tc := range unknownUserLookups() {
		t.Run("closed pool "+tc.name, func(t *testing.T) {
			_, err := tc.call(ctx, repo)
			if err == nil {
				t.Fatal("lookup error = nil, want database error")
			}
			if errors.Is(err, user.ErrNotFound) {
				t.Errorf("lookup error = %v, must not match ErrNotFound", err)
			}
		})
	}
}

func unknownUserLookups() []userLookup {
	return []userLookup{
		{name: "by id", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
			return r.GetByID(ctx, uuid.New())
		}},
		{name: "by email", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
			return r.GetByEmail(ctx, "nobody@example.com")
		}},
		{name: "by username", call: func(ctx context.Context, r *user.Repository) (user.User, error) {
			return r.GetByUsername(ctx, "nobody")
		}},
	}
}

func createLookupUser(t *testing.T, ctx context.Context, repo *user.Repository, username, email string) user.User {
	t.Helper()

	created, err := repo.Create(ctx, user.CreateUserParams{
		Username:     username,
		Email:        email,
		PasswordHash: "hash-" + username,
	})
	if err != nil {
		t.Fatalf("Create(%q) error = %v", username, err)
	}
	return created
}

func assertSameUser(t *testing.T, got, want user.User) {
	t.Helper()

	if got.ID != want.ID || got.Username != want.Username || got.Email != want.Email || got.PasswordHash != want.PasswordHash {
		t.Errorf("user = %+v, want %+v", got, want)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, want.CreatedAt)
	}
	if got.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt.Location() = %v, want time.UTC", got.CreatedAt.Location())
	}
}
