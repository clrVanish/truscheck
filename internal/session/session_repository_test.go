package session_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"truscheck/internal/db/dbtest"
	"truscheck/internal/session"
)

func TestSessionRepositoryCreate(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := session.NewRepository(pool)

	const tokenHash = "sha256-hash-1"
	expiresAt := time.Date(2026, 12, 27, 12, 0, 0, 123456000, time.UTC)

	created, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if created.UserID != userID {
		t.Errorf("created UserID = %v, want %v", created.UserID, userID)
	}
	if created.TokenHash != tokenHash {
		t.Errorf("created TokenHash = %q, want %q", created.TokenHash, tokenHash)
	}
	if !created.ExpiresAt.Equal(expiresAt) {
		t.Errorf("created ExpiresAt = %v, want %v", created.ExpiresAt, expiresAt)
	}
	if created.ExpiresAt.Location() != time.UTC {
		t.Errorf("created ExpiresAt.Location() = %v, want time.UTC", created.ExpiresAt.Location())
	}
	if created.CreatedAt.IsZero() {
		t.Error("created CreatedAt is zero")
	}
	if created.CreatedAt.Location() != time.UTC {
		t.Errorf("created CreatedAt.Location() = %v, want time.UTC", created.CreatedAt.Location())
	}

	var (
		persistedUserID    string
		persistedTokenHash string
		persistedExpiresAt time.Time
		persistedCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, token_hash, expires_at, created_at
		FROM sessions
		WHERE token_hash = $1
	`, tokenHash).Scan(&persistedUserID, &persistedTokenHash, &persistedExpiresAt, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted session: %v", err)
	}

	if persistedUserID != userID.String() {
		t.Errorf("persisted user_id = %q, want %q", persistedUserID, userID.String())
	}
	if persistedTokenHash != tokenHash {
		t.Errorf("persisted token_hash = %q, want %q", persistedTokenHash, tokenHash)
	}
	if !persistedExpiresAt.Equal(expiresAt) {
		t.Errorf("persisted expires_at = %v, want %v", persistedExpiresAt, expiresAt)
	}
	if !persistedCreatedAt.Equal(created.CreatedAt) {
		t.Errorf("persisted created_at = %v, want %v", persistedCreatedAt, created.CreatedAt)
	}

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count = %d, want 1", got)
	}
}

func TestSessionRepositoryCreateRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	repo := session.NewRepository(nil)

	validUserID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	validExpiresAt := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		params  session.CreateSessionParams
		wantErr error
	}{
		{
			name: "nil user id",
			params: session.CreateSessionParams{
				UserID:    uuid.Nil,
				TokenHash: "sha256-hash-1",
				ExpiresAt: validExpiresAt,
			},
			wantErr: session.ErrInvalidUserID,
		},
		{
			name: "empty token hash",
			params: session.CreateSessionParams{
				UserID:    validUserID,
				TokenHash: "",
				ExpiresAt: validExpiresAt,
			},
			wantErr: session.ErrInvalidTokenHash,
		},
		{
			name: "whitespace token hash",
			params: session.CreateSessionParams{
				UserID:    validUserID,
				TokenHash: " \t\n",
				ExpiresAt: validExpiresAt,
			},
			wantErr: session.ErrInvalidTokenHash,
		},
		{
			name: "zero expires at",
			params: session.CreateSessionParams{
				UserID:    validUserID,
				TokenHash: "sha256-hash-1",
				ExpiresAt: time.Time{},
			},
			wantErr: session.ErrInvalidExpiresAt,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := repo.Create(context.Background(), tc.params)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Create() error = %v, want %v", err, tc.wantErr)
			}
			if errors.Is(tc.wantErr, session.ErrInvalidTokenHash) {
				if strings.Contains(err.Error(), "\t") || strings.Contains(err.Error(), "\n") {
					t.Fatalf("Create() error %q echoes the token hash", err.Error())
				}
			}
		})
	}
}

func TestSessionRepositoryCreateConflictsAndFK(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	aliceID := uuid.New()
	bobID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, aliceID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert alice: %v", err)
	}
	if err := dbtest.InsertUsersRow(ctx, db, bobID.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert bob: %v", err)
	}

	repo := session.NewRepository(pool)
	expiresAt := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	if _, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    aliceID,
		TokenHash: "duplicate-hash",
		ExpiresAt: expiresAt,
	}); err != nil {
		t.Fatalf("Create(alice) error = %v", err)
	}

	_, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    bobID,
		TokenHash: "duplicate-hash",
		ExpiresAt: expiresAt,
	})
	dbtest.AssertPgError(t, err, "23505", "sessions_pkey")
	if errors.Is(err, session.ErrNotFound) {
		t.Errorf("duplicate Create() error = %v, must not match ErrNotFound", err)
	}

	_, err = repo.Create(ctx, session.CreateSessionParams{
		UserID:    uuid.New(),
		TokenHash: "unknown-user-hash",
		ExpiresAt: expiresAt,
	})
	dbtest.AssertPgError(t, err, "23503", "sessions_user_id_fkey")
	if errors.Is(err, session.ErrNotFound) {
		t.Errorf("unknown user Create() error = %v, must not match ErrNotFound", err)
	}

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count = %d, want 1", got)
	}
}

func TestSessionRepositoryCreateCanceledContext(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := session.NewRepository(pool)
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	_, err := repo.Create(canceledCtx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: "sha256-hash-1",
		ExpiresAt: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
	})
	if err == nil {
		t.Fatal("Create() error = nil, want context.Canceled error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Create() error = %v, want errors.Is(_, context.Canceled)", err)
	}
	if got := dbtest.CountSessionsRows(t, ctx, db); got != 0 {
		t.Errorf("sessions row count = %d, want 0", got)
	}
}

func TestSessionRepositoryGetByTokenHash(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := session.NewRepository(pool)

	activeExpiresAt := time.Date(2026, 12, 27, 12, 0, 0, 123456000, time.UTC)
	active, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: "active-hash",
		ExpiresAt: activeExpiresAt,
	})
	if err != nil {
		t.Fatalf("Create(active) error = %v", err)
	}

	expiredExpiresAt := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	expired, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: "expired-hash",
		ExpiresAt: expiredExpiresAt,
	})
	if err != nil {
		t.Fatalf("Create(expired) error = %v", err)
	}

	found, err := repo.GetByTokenHash(ctx, "active-hash")
	if err != nil {
		t.Fatalf("GetByTokenHash(active) error = %v", err)
	}
	if found.UserID != active.UserID || found.TokenHash != active.TokenHash || !found.ExpiresAt.Equal(active.ExpiresAt) || !found.CreatedAt.Equal(active.CreatedAt) {
		t.Errorf("GetByTokenHash(active) = %+v, want %+v", found, active)
	}
	if found.ExpiresAt.Location() != time.UTC || found.CreatedAt.Location() != time.UTC {
		t.Errorf("GetByTokenHash(active) locations = (%v, %v), want UTC", found.ExpiresAt.Location(), found.CreatedAt.Location())
	}

	expiredFound, err := repo.GetByTokenHash(ctx, "expired-hash")
	if err != nil {
		t.Fatalf("GetByTokenHash(expired) error = %v", err)
	}
	if expiredFound.UserID != expired.UserID || expiredFound.TokenHash != expired.TokenHash || !expiredFound.ExpiresAt.Equal(expired.ExpiresAt) {
		t.Errorf("GetByTokenHash(expired) = %+v, want %+v (expired sessions are returned; expiry is enforced by middleware)", expiredFound, expired)
	}

	_, err = repo.GetByTokenHash(ctx, "unknown-hash")
	if err == nil {
		t.Fatal("GetByTokenHash(unknown) error = nil, want ErrNotFound")
	}
	if !errors.Is(err, session.ErrNotFound) {
		t.Errorf("GetByTokenHash(unknown) error = %v, want ErrNotFound", err)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetByTokenHash(unknown) error = %v, want pgx.ErrNoRows", err)
	}

	for _, invalidHash := range []string{"", " \t\n"} {
		_, err = repo.GetByTokenHash(ctx, invalidHash)
		if !errors.Is(err, session.ErrInvalidTokenHash) {
			t.Errorf("GetByTokenHash(%q) error = %v, want ErrInvalidTokenHash", invalidHash, err)
		}
	}
}

func TestSessionRepositoryGetByTokenHashDBErrors(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := session.NewRepository(pool)
	const tokenHash = "active-hash"
	if _, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: tokenHash,
		ExpiresAt: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	_, err := repo.GetByTokenHash(canceledCtx, tokenHash)
	if err == nil {
		t.Fatal("GetByTokenHash(canceled context) error = nil, want error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("GetByTokenHash(canceled context) error = %v, want errors.Is(_, context.Canceled)", err)
	}
	if errors.Is(err, session.ErrNotFound) {
		t.Errorf("GetByTokenHash(canceled context) error = %v, must not match ErrNotFound", err)
	}

	pool.Close()

	_, err = repo.GetByTokenHash(ctx, tokenHash)
	if err == nil {
		t.Fatal("GetByTokenHash(closed pool) error = nil, want database error")
	}
	if errors.Is(err, session.ErrNotFound) {
		t.Errorf("GetByTokenHash(closed pool) error = %v, must not match ErrNotFound", err)
	}
}

func TestSessionRepositoryDeleteByTokenHashRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	repo := session.NewRepository(nil)

	for _, invalidHash := range []string{"", " \t\n"} {
		err := repo.DeleteByTokenHash(context.Background(), invalidHash)
		if !errors.Is(err, session.ErrInvalidTokenHash) {
			t.Fatalf("DeleteByTokenHash(%q) error = %v, want ErrInvalidTokenHash", invalidHash, err)
		}
		if strings.Contains(err.Error(), "\t") || strings.Contains(err.Error(), "\n") {
			t.Fatalf("DeleteByTokenHash() error %q echoes the token hash", err.Error())
		}
	}
}

func TestSessionRepositoryDeleteByTokenHash(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	aliceID := uuid.New()
	bobID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, aliceID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert alice: %v", err)
	}
	if err := dbtest.InsertUsersRow(ctx, db, bobID.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert bob: %v", err)
	}

	repo := session.NewRepository(pool)
	expiresAt := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	for _, params := range []session.CreateSessionParams{
		{UserID: aliceID, TokenHash: "alice-hash", ExpiresAt: expiresAt},
		{UserID: bobID, TokenHash: "bob-hash", ExpiresAt: expiresAt},
	} {
		if _, err := repo.Create(ctx, params); err != nil {
			t.Fatalf("Create(%q) error = %v", params.TokenHash, err)
		}
	}

	if err := repo.DeleteByTokenHash(ctx, "alice-hash"); err != nil {
		t.Fatalf("DeleteByTokenHash(alice-hash) error = %v", err)
	}

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Fatalf("sessions row count after delete = %d, want 1", got)
	}

	var remainingHash string
	if err := db.QueryRowContext(ctx, "SELECT token_hash FROM sessions").Scan(&remainingHash); err != nil {
		t.Fatalf("query remaining session: %v", err)
	}
	if remainingHash != "bob-hash" {
		t.Errorf("remaining token_hash = %q, want %q", remainingHash, "bob-hash")
	}

	if _, err := repo.GetByTokenHash(ctx, "alice-hash"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("GetByTokenHash(alice-hash) error = %v, want ErrNotFound", err)
	}

	if err := repo.DeleteByTokenHash(ctx, "missing-hash"); err != nil {
		t.Errorf("DeleteByTokenHash(missing-hash) error = %v, want nil", err)
	}
	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count after missing delete = %d, want 1", got)
	}
}

func TestSessionRepositoryDeleteByTokenHashDBErrors(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := session.NewRepository(pool)
	const tokenHash = "active-hash"
	if _, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: tokenHash,
		ExpiresAt: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	err := repo.DeleteByTokenHash(canceledCtx, tokenHash)
	if err == nil {
		t.Fatal("DeleteByTokenHash(canceled context) error = nil, want error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteByTokenHash(canceled context) error = %v, want errors.Is(_, context.Canceled)", err)
	}
	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count after canceled delete = %d, want 1", got)
	}

	pool.Close()

	err = repo.DeleteByTokenHash(ctx, tokenHash)
	if err == nil {
		t.Fatal("DeleteByTokenHash(closed pool) error = nil, want database error")
	}
}
