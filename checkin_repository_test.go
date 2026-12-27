package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
)

func TestCheckInRepositoryCreate(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := insertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := checkin.NewRepository(pool)

	created, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID: userID,
		Status: checkin.StatusWearingUnderwear,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if created.ID == uuid.Nil {
		t.Error("Create() ID = uuid.Nil, want generated UUID")
	}
	if got := created.ID.Version(); got != uuid.Version(4) {
		t.Errorf("Create() ID version = %v, want 4 (UUID v4)", got)
	}
	if created.UserID != userID {
		t.Errorf("Create() UserID = %v, want %v", created.UserID, userID)
	}
	if created.Status != checkin.StatusWearingUnderwear {
		t.Errorf("Create() Status = %q, want %q", created.Status, checkin.StatusWearingUnderwear)
	}
	if created.CreatedAt.IsZero() {
		t.Error("Create() CreatedAt is zero")
	}
	if created.CreatedAt.Location() != time.UTC {
		t.Errorf("Create() CreatedAt.Location() = %v, want time.UTC", created.CreatedAt.Location())
	}

	var (
		persistedUserID    string
		persistedStatus    string
		persistedCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, created.ID.String()).Scan(&persistedUserID, &persistedStatus, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted check-in: %v", err)
	}

	if persistedUserID != userID.String() {
		t.Errorf("persisted user_id = %q, want %q", persistedUserID, userID.String())
	}
	if persistedStatus != string(checkin.StatusWearingUnderwear) {
		t.Errorf("persisted status = %q, want %q", persistedStatus, checkin.StatusWearingUnderwear)
	}
	if !persistedCreatedAt.Equal(created.CreatedAt.Truncate(time.Microsecond)) {
		t.Errorf("persisted created_at = %v, want %v", persistedCreatedAt, created.CreatedAt.Truncate(time.Microsecond))
	}

	if got := countCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count = %d, want 1", got)
	}

	second, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID: userID,
		Status: checkin.StatusWearingUnderwear,
	})
	if err != nil {
		t.Fatalf("Create(second) error = %v", err)
	}
	if second.ID == created.ID {
		t.Errorf("Create(second) ID = %v, want different from first %v", second.ID, created.ID)
	}
	if got := countCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after second create = %d, want 2", got)
	}

	var (
		againUserID    string
		againStatus    string
		againCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, created.ID.String()).Scan(&againUserID, &againStatus, &againCreatedAt)
	if err != nil {
		t.Fatalf("query first check-in after second create: %v", err)
	}
	if againUserID != persistedUserID || againStatus != persistedStatus || !againCreatedAt.Equal(persistedCreatedAt) {
		t.Errorf("first check-in changed after second create: got (%q, %q, %v), want (%q, %q, %v)",
			againUserID, againStatus, againCreatedAt, persistedUserID, persistedStatus, persistedCreatedAt)
	}

	third, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID: userID,
		Status: checkin.StatusNotWearingUnderwear,
	})
	if err != nil {
		t.Fatalf("Create(third) error = %v", err)
	}
	if third.Status != checkin.StatusNotWearingUnderwear {
		t.Errorf("Create(third) Status = %q, want %q", third.Status, checkin.StatusNotWearingUnderwear)
	}
	if third.ID == created.ID || third.ID == second.ID {
		t.Errorf("Create(third) ID = %v, want different from previous IDs", third.ID)
	}
	if got := countCheckInsRows(t, ctx, db); got != 3 {
		t.Errorf("check_ins row count after third create = %d, want 3", got)
	}
}

func TestCheckInRepositoryCreateRejectsInvalidInput(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	const statusMarker = "status-marker-xyz"
	validUserID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")

	tests := []struct {
		name    string
		params  checkin.CreateCheckInParams
		wantErr error
		noEcho  string
	}{
		{
			name: "nil user id",
			params: checkin.CreateCheckInParams{
				UserID: uuid.Nil,
				Status: checkin.StatusWearingUnderwear,
			},
			wantErr: checkin.ErrInvalidUserID,
		},
		{
			name: "empty status",
			params: checkin.CreateCheckInParams{
				UserID: validUserID,
				Status: "",
			},
			wantErr: checkin.ErrInvalidStatus,
		},
		{
			name: "unknown status",
			params: checkin.CreateCheckInParams{
				UserID: validUserID,
				Status: "wearing_socks",
			},
			wantErr: checkin.ErrInvalidStatus,
			noEcho:  "wearing_socks",
		},
		{
			name: "mixed case status",
			params: checkin.CreateCheckInParams{
				UserID: validUserID,
				Status: "Wearing_Underwear",
			},
			wantErr: checkin.ErrInvalidStatus,
			noEcho:  "Wearing_Underwear",
		},
		{
			name: "marker status",
			params: checkin.CreateCheckInParams{
				UserID: validUserID,
				Status: statusMarker,
			},
			wantErr: checkin.ErrInvalidStatus,
			noEcho:  statusMarker,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := checkin.NewRepository(nil).Create(context.Background(), tc.params)
			if err == nil {
				t.Fatalf("Create() error = nil, want error matching %v", tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Create() error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
			if tc.noEcho != "" && strings.Contains(err.Error(), tc.noEcho) {
				t.Errorf("Create() error %q echoes the rejected status", err.Error())
			}
		})
	}

	realRepo := checkin.NewRepository(pool)
	if err := insertUsersRow(ctx, db, uuid.New().String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}
	for _, tc := range tests {
		if _, err := realRepo.Create(ctx, tc.params); err == nil {
			t.Fatalf("Create(%s) error = nil, want validation error", tc.name)
		}
	}
	if got := countCheckInsRows(t, ctx, db); got != 0 {
		t.Errorf("check_ins row count after invalid creates = %d, want 0", got)
	}
}

func TestCheckInRepositoryCreateConflictsAndFK(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := insertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := checkin.NewRepository(pool)
	if _, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID: userID,
		Status: checkin.StatusWearingUnderwear,
	}); err != nil {
		t.Fatalf("Create(valid) error = %v", err)
	}

	_, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID: uuid.New(),
		Status: checkin.StatusWearingUnderwear,
	})
	assertPgError(t, err, "23503", "check_ins_user_id_fkey")

	if got := countCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count after unknown user create = %d, want 1", got)
	}
}

func TestCheckInRepositoryCreateCanceledContext(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := insertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	repo := checkin.NewRepository(pool)
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	_, err := repo.Create(canceledCtx, checkin.CreateCheckInParams{
		UserID: userID,
		Status: checkin.StatusWearingUnderwear,
	})
	if err == nil {
		t.Fatal("Create() error = nil, want context.Canceled error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Create() error = %v, want errors.Is(_, context.Canceled)", err)
	}
	if got := countCheckInsRows(t, ctx, db); got != 0 {
		t.Errorf("check_ins row count = %d, want 0", got)
	}
}
