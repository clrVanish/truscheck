package main

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
)

func setUserCheckInsAge(ctx context.Context, db *sql.DB, userID uuid.UUID, age time.Duration) error {
	_, err := db.ExecContext(ctx, `
		UPDATE check_ins
		SET created_at = clock_timestamp() - ($2::bigint * INTERVAL '1 microsecond')
		WHERE user_id = $1::uuid
	`, userID.String(), age.Microseconds())
	return err
}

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
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: time.Hour,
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

	readFirstRow := func() (string, string, time.Time) {
		t.Helper()

		var (
			rowUserID    string
			rowStatus    string
			rowCreatedAt time.Time
		)
		err := db.QueryRowContext(ctx, `
			SELECT user_id::text, status, created_at
			FROM check_ins
			WHERE id = $1::uuid
		`, created.ID.String()).Scan(&rowUserID, &rowStatus, &rowCreatedAt)
		if err != nil {
			t.Fatalf("query first check-in: %v", err)
		}

		return rowUserID, rowStatus, rowCreatedAt
	}

	if err := setUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before second create: %v", err)
	}
	baselineUserID, baselineStatus, baselineCreatedAt := readFirstRow()

	second, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: time.Hour,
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

	againUserID, againStatus, againCreatedAt := readFirstRow()
	if againUserID != baselineUserID || againStatus != baselineStatus || !againCreatedAt.Equal(baselineCreatedAt) {
		t.Errorf("first check-in changed after second create: got (%q, %q, %v), want (%q, %q, %v)",
			againUserID, againStatus, againCreatedAt, baselineUserID, baselineStatus, baselineCreatedAt)
	}

	if err := setUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before third create: %v", err)
	}
	baselineUserID, baselineStatus, baselineCreatedAt = readFirstRow()

	third, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusNotWearingUnderwear,
		Cooldown: time.Hour,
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

	finalUserID, finalStatus, finalCreatedAt := readFirstRow()
	if finalUserID != baselineUserID || finalStatus != baselineStatus || !finalCreatedAt.Equal(baselineCreatedAt) {
		t.Errorf("first check-in changed after third create: got (%q, %q, %v), want (%q, %q, %v)",
			finalUserID, finalStatus, finalCreatedAt, baselineUserID, baselineStatus, baselineCreatedAt)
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
				UserID:   uuid.Nil,
				Status:   checkin.StatusWearingUnderwear,
				Cooldown: time.Hour,
			},
			wantErr: checkin.ErrInvalidUserID,
		},
		{
			name: "empty status",
			params: checkin.CreateCheckInParams{
				UserID:   validUserID,
				Status:   "",
				Cooldown: time.Hour,
			},
			wantErr: checkin.ErrInvalidStatus,
		},
		{
			name: "unknown status",
			params: checkin.CreateCheckInParams{
				UserID:   validUserID,
				Status:   "wearing_socks",
				Cooldown: time.Hour,
			},
			wantErr: checkin.ErrInvalidStatus,
			noEcho:  "wearing_socks",
		},
		{
			name: "mixed case status",
			params: checkin.CreateCheckInParams{
				UserID:   validUserID,
				Status:   "Wearing_Underwear",
				Cooldown: time.Hour,
			},
			wantErr: checkin.ErrInvalidStatus,
			noEcho:  "Wearing_Underwear",
		},
		{
			name: "marker status",
			params: checkin.CreateCheckInParams{
				UserID:   validUserID,
				Status:   statusMarker,
				Cooldown: time.Hour,
			},
			wantErr: checkin.ErrInvalidStatus,
			noEcho:  statusMarker,
		},
		{
			name: "zero cooldown",
			params: checkin.CreateCheckInParams{
				UserID:   validUserID,
				Status:   checkin.StatusWearingUnderwear,
				Cooldown: 0,
			},
			wantErr: checkin.ErrInvalidCooldown,
		},
		{
			name: "negative cooldown",
			params: checkin.CreateCheckInParams{
				UserID:   validUserID,
				Status:   checkin.StatusWearingUnderwear,
				Cooldown: -time.Second,
			},
			wantErr: checkin.ErrInvalidCooldown,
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
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: time.Hour,
	}); err != nil {
		t.Fatalf("Create(valid) error = %v", err)
	}

	_, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   uuid.New(),
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: time.Hour,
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
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: time.Hour,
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

func TestCheckInRepositoryCreateCooldown(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := insertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	otherUserID := uuid.New()
	if err := insertUsersRow(ctx, db, otherUserID.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (second user): %v", err)
	}

	repo := checkin.NewRepository(pool)
	cooldown := time.Hour

	created, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	})
	if err != nil {
		t.Fatalf("Create(first) error = %v", err)
	}
	if created.ID == uuid.Nil {
		t.Error("Create(first) ID = uuid.Nil, want generated UUID")
	}
	if got := created.ID.Version(); got != uuid.Version(4) {
		t.Errorf("Create(first) ID version = %v, want 4 (UUID v4)", got)
	}
	if created.CreatedAt.Location() != time.UTC {
		t.Errorf("Create(first) CreatedAt.Location() = %v, want time.UTC", created.CreatedAt.Location())
	}
	if got := countCheckInsRows(t, ctx, db); got != 1 {
		t.Fatalf("check_ins row count after first create = %d, want 1", got)
	}

	readFirstRow := func() (string, string, time.Time) {
		t.Helper()

		var (
			rowUserID    string
			rowStatus    string
			rowCreatedAt time.Time
		)
		err := db.QueryRowContext(ctx, `
			SELECT user_id::text, status, created_at
			FROM check_ins
			WHERE id = $1::uuid
		`, created.ID.String()).Scan(&rowUserID, &rowStatus, &rowCreatedAt)
		if err != nil {
			t.Fatalf("query first check-in: %v", err)
		}

		return rowUserID, rowStatus, rowCreatedAt
	}

	baselineUserID, baselineStatus, baselineCreatedAt := readFirstRow()

	assertFirstRowUnchanged := func(step string) {
		t.Helper()

		rowUserID, rowStatus, rowCreatedAt := readFirstRow()
		if rowUserID != baselineUserID || rowStatus != baselineStatus || !rowCreatedAt.Equal(baselineCreatedAt) {
			t.Errorf("first check-in changed %s: got (%q, %q, %v), want (%q, %q, %v)",
				step, rowUserID, rowStatus, rowCreatedAt, baselineUserID, baselineStatus, baselineCreatedAt)
		}
	}

	assertCooldownActive := func(step string) *checkin.CooldownError {
		t.Helper()

		var cooldownErr *checkin.CooldownError
		if !errors.As(err, &cooldownErr) {
			t.Fatalf("Create(%s) error = %v, want *checkin.CooldownError", step, err)
		}
		if !errors.Is(err, checkin.ErrCooldownActive) {
			t.Errorf("Create(%s) error = %v, want errors.Is(_, %v)", step, err, checkin.ErrCooldownActive)
		}

		return cooldownErr
	}

	_, err = repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	})
	cooldownErr := assertCooldownActive("immediate repeat")
	if cooldownErr.RetryAfter <= 0 || cooldownErr.RetryAfter > cooldown || cooldownErr.RetryAfter < 59*time.Minute {
		t.Errorf("CooldownError.RetryAfter = %s, want in [59m, 1h]", cooldownErr.RetryAfter)
	}
	if got := countCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count after immediate repeat = %d, want 1", got)
	}
	assertFirstRowUnchanged("after immediate repeat")

	_, err = repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusNotWearingUnderwear,
		Cooldown: cooldown,
	})
	assertCooldownActive("repeat with other status")
	if got := countCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count after other-status repeat = %d, want 1", got)
	}

	if _, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   otherUserID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	}); err != nil {
		t.Fatalf("Create(other user) error = %v, want nil", err)
	}
	if got := countCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after other user create = %d, want 2", got)
	}

	manualID := uuid.New().String()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO check_ins (id, user_id, status, created_at)
		VALUES ($1::uuid, $2::uuid, $3, clock_timestamp() - INTERVAL '3 hours')
	`, manualID, userID.String(), string(checkin.StatusNotWearingUnderwear)); err != nil {
		t.Fatalf("insert older check-in row: %v", err)
	}
	if got := countCheckInsRows(t, ctx, db); got != 3 {
		t.Fatalf("check_ins row count after manual older insert = %d, want 3", got)
	}

	_, err = repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	})
	assertCooldownActive("after manual older row")
	if got := countCheckInsRows(t, ctx, db); got != 3 {
		t.Errorf("check_ins row count after manual older row = %d, want 3", got)
	}

	if err := setUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins past cooldown: %v", err)
	}
	if _, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	}); err != nil {
		t.Fatalf("Create(after expiry) error = %v, want nil", err)
	}
	if got := countCheckInsRows(t, ctx, db); got != 4 {
		t.Errorf("check_ins row count after expiry create = %d, want 4", got)
	}

	if err := setUserCheckInsAge(ctx, db, userID, cooldown); err != nil {
		t.Fatalf("age check-ins to exact cooldown: %v", err)
	}
	if _, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	}); err != nil {
		t.Fatalf("Create(at exact cooldown boundary) error = %v, want nil", err)
	}
	if got := countCheckInsRows(t, ctx, db); got != 5 {
		t.Errorf("check_ins row count after boundary create = %d, want 5", got)
	}

	if err := setUserCheckInsAge(ctx, db, userID, cooldown-time.Second); err != nil {
		t.Fatalf("age check-ins just inside cooldown: %v", err)
	}
	_, err = repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	})
	cooldownErr = assertCooldownActive("just inside cooldown boundary")
	if cooldownErr.RetryAfter <= 0 || cooldownErr.RetryAfter > time.Second {
		t.Errorf("CooldownError.RetryAfter = %s, want in (0, 1s]", cooldownErr.RetryAfter)
	}
	if got := countCheckInsRows(t, ctx, db); got != 5 {
		t.Errorf("check_ins row count after blocked boundary create = %d, want 5", got)
	}

	if err := setUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins after rejection: %v", err)
	}
	if _, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userID,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: cooldown,
	}); err != nil {
		t.Fatalf("Create(after rejection and expiry) error = %v, want nil", err)
	}
	if got := countCheckInsRows(t, ctx, db); got != 6 {
		t.Errorf("check_ins row count after post-rejection create = %d, want 6", got)
	}
}

func TestCheckInRepositoryCreateCooldownConcurrent(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	userID := uuid.New()
	if err := insertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row: %v", err)
	}

	otherUserID := uuid.New()
	if err := insertUsersRow(ctx, db, otherUserID.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (second user): %v", err)
	}

	repo := checkin.NewRepository(pool)
	cooldown := time.Hour

	const workers = 8

	start := make(chan struct{})
	errCh := make(chan error, workers)
	otherErrCh := make(chan error, 1)

	var wg sync.WaitGroup
	wg.Add(workers + 1)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()

			<-start
			_, err := repo.Create(ctx, checkin.CreateCheckInParams{
				UserID:   userID,
				Status:   checkin.StatusWearingUnderwear,
				Cooldown: cooldown,
			})
			errCh <- err
		}()
	}

	go func() {
		defer wg.Done()

		<-start
		_, err := repo.Create(ctx, checkin.CreateCheckInParams{
			UserID:   otherUserID,
			Status:   checkin.StatusWearingUnderwear,
			Cooldown: cooldown,
		})
		otherErrCh <- err
	}()

	close(start)
	wg.Wait()
	close(errCh)

	var successes, cooldownRejections int
	for err := range errCh {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, checkin.ErrCooldownActive):
			cooldownRejections++
		default:
			t.Errorf("Create(concurrent) error = %v, want nil or %v", err, checkin.ErrCooldownActive)
		}
	}

	if successes != 1 {
		t.Errorf("concurrent successes = %d, want 1", successes)
	}
	if cooldownRejections != workers-1 {
		t.Errorf("concurrent cooldown rejections = %d, want %d", cooldownRejections, workers-1)
	}

	if err := <-otherErrCh; err != nil {
		t.Errorf("Create(concurrent, other user) error = %v, want nil", err)
	}

	var userRows int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userID.String()).Scan(&userRows); err != nil {
		t.Fatalf("count check_ins rows for user: %v", err)
	}
	if userRows != 1 {
		t.Errorf("check_ins rows for user = %d, want 1", userRows)
	}
	if got := countCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count = %d, want 2", got)
	}
}

func TestCheckInRepositoryCreateCooldownPerUserLock(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	userA := uuid.New()
	if err := insertUsersRow(ctx, db, userA.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (user A): %v", err)
	}

	userB := uuid.New()
	if err := insertUsersRow(ctx, db, userB.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (user B): %v", err)
	}

	repo := checkin.NewRepository(pool)

	// The lock key derivation is duplicated here on purpose: the test takes the
	// same per-user advisory lock directly to prove Create blocks only for the
	// user whose lock is held.
	keyA := [2]int32{
		int32(binary.BigEndian.Uint32(userA[0:4])),
		int32(binary.BigEndian.Uint32(userA[4:8])),
	}

	holderTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin holder transaction: %v", err)
	}
	defer func() { _ = holderTx.Rollback(ctx) }()

	if _, err := holderTx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, $2)", keyA[0], keyA[1]); err != nil {
		t.Fatalf("take advisory lock for user A: %v", err)
	}

	resultCh := make(chan error, 1)
	go func() {
		_, err := repo.Create(ctx, checkin.CreateCheckInParams{
			UserID:   userA,
			Status:   checkin.StatusWearingUnderwear,
			Cooldown: time.Hour,
		})
		resultCh <- err
	}()

	select {
	case err := <-resultCh:
		t.Fatalf("Create(user A) completed while its advisory lock was held: error = %v", err)
	case <-time.After(250 * time.Millisecond):
	}

	if _, err := repo.Create(ctx, checkin.CreateCheckInParams{
		UserID:   userB,
		Status:   checkin.StatusWearingUnderwear,
		Cooldown: time.Hour,
	}); err != nil {
		t.Fatalf("Create(user B) error = %v, want nil while user A lock is held", err)
	}

	if err := holderTx.Rollback(ctx); err != nil {
		t.Fatalf("rollback holder transaction: %v", err)
	}

	select {
	case err := <-resultCh:
		if err != nil {
			t.Fatalf("Create(user A) error = %v, want nil after lock release", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Create(user A) did not complete after advisory lock release")
	}

	var rowsA, rowsB int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userA.String()).Scan(&rowsA); err != nil {
		t.Fatalf("count check_ins rows for user A: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userB.String()).Scan(&rowsB); err != nil {
		t.Fatalf("count check_ins rows for user B: %v", err)
	}
	if rowsA != 1 {
		t.Errorf("check_ins rows for user A = %d, want 1", rowsA)
	}
	if rowsB != 1 {
		t.Errorf("check_ins rows for user B = %d, want 1", rowsB)
	}

	var heldLocks int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM pg_locks
		WHERE locktype = 'advisory'
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND objsubid = 2
			AND classid::bigint = $1
			AND objid::bigint = $2
	`, int64(uint32(keyA[0])), int64(uint32(keyA[1]))).Scan(&heldLocks); err != nil {
		t.Fatalf("query advisory locks for user A: %v", err)
	}
	if heldLocks != 0 {
		t.Errorf("advisory locks held for user A = %d, want 0", heldLocks)
	}
}
