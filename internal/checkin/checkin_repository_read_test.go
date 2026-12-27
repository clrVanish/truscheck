package checkin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"truscheck/internal/checkin"
	"truscheck/internal/db/dbtest"
)

func TestCheckInRepositoryLatestRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	repo := checkin.NewRepository(nil)
	validUserID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")

	tests := []struct {
		name     string
		userID   uuid.UUID
		cooldown time.Duration
		wantErr  error
	}{
		{name: "nil user id", userID: uuid.Nil, cooldown: time.Hour, wantErr: checkin.ErrInvalidUserID},
		{name: "zero cooldown", userID: validUserID, cooldown: 0, wantErr: checkin.ErrInvalidCooldown},
		{name: "negative cooldown", userID: validUserID, cooldown: -time.Minute, wantErr: checkin.ErrInvalidCooldown},
		{name: "nil user id with zero cooldown validates user id first", userID: uuid.Nil, cooldown: 0, wantErr: checkin.ErrInvalidUserID},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			state, err := repo.Latest(context.Background(), tc.userID, tc.cooldown)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Latest() error = %v, want %v", err, tc.wantErr)
			}
			if state.CheckIn.ID != uuid.Nil || state.CheckIn.UserID != uuid.Nil || state.CheckIn.Status != "" || !state.CheckIn.CreatedAt.IsZero() {
				t.Errorf("Latest() = %+v, want zero CheckIn", state)
			}
			if state.Remaining != 0 {
				t.Errorf("Latest() Remaining = %v, want 0", state.Remaining)
			}
		})
	}
}

func TestCheckInRepositoryListByUserRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	validUserID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	zeroTimeCursor := &checkin.HistoryCursor{
		ID: uuid.MustParse("00000000-0000-4000-8000-000000000001"),
	}
	nilIDCursor := &checkin.HistoryCursor{
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}

	tests := []struct {
		name    string
		params  checkin.ListCheckInsParams
		wantErr error
	}{
		{
			name:    "nil user id",
			params:  checkin.ListCheckInsParams{Limit: checkin.DefaultHistoryLimit},
			wantErr: checkin.ErrInvalidUserID,
		},
		{
			name:    "zero limit",
			params:  checkin.ListCheckInsParams{UserID: validUserID, Limit: 0},
			wantErr: checkin.ErrInvalidLimit,
		},
		{
			name:    "negative limit",
			params:  checkin.ListCheckInsParams{UserID: validUserID, Limit: -1},
			wantErr: checkin.ErrInvalidLimit,
		},
		{
			name:    "limit above maximum",
			params:  checkin.ListCheckInsParams{UserID: validUserID, Limit: checkin.MaxHistoryLimit + 1},
			wantErr: checkin.ErrInvalidLimit,
		},
		{
			name:    "cursor with zero created at",
			params:  checkin.ListCheckInsParams{UserID: validUserID, Limit: checkin.DefaultHistoryLimit, Cursor: zeroTimeCursor},
			wantErr: checkin.ErrInvalidCursor,
		},
		{
			name:    "cursor with nil id",
			params:  checkin.ListCheckInsParams{UserID: validUserID, Limit: checkin.DefaultHistoryLimit, Cursor: nilIDCursor},
			wantErr: checkin.ErrInvalidCursor,
		},
		{
			name:    "nil user id with invalid limit and cursor validates user id first",
			params:  checkin.ListCheckInsParams{Limit: 0, Cursor: zeroTimeCursor},
			wantErr: checkin.ErrInvalidUserID,
		},
		{
			name:    "invalid limit with invalid cursor validates limit first",
			params:  checkin.ListCheckInsParams{UserID: validUserID, Limit: 0, Cursor: zeroTimeCursor},
			wantErr: checkin.ErrInvalidLimit,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			page, err := checkin.NewRepository(nil).ListByUser(context.Background(), tc.params)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ListByUser() error = %v, want %v", err, tc.wantErr)
			}
			if len(page.Items) != 0 || page.NextCursor != nil {
				t.Errorf("ListByUser() page = %+v, want empty page", page)
			}
		})
	}
}

func TestCheckInRepositoryLatest(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	repo := checkin.NewRepository(pool)

	userID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userID.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (alice): %v", err)
	}

	otherUserID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, otherUserID.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (bob): %v", err)
	}

	tieUserID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, tieUserID.String(), "carol", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (carol): %v", err)
	}

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	_, err := repo.Latest(ctx, userID, time.Hour)
	if !errors.Is(err, checkin.ErrNotFound) {
		t.Fatalf("Latest(no rows) error = %v, want %v", err, checkin.ErrNotFound)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("Latest(no rows) error = %v, want errors.Is(_, pgx.ErrNoRows)", err)
	}

	firstID := uuid.New()
	if err := dbtest.InsertCheckInRowAt(ctx, db, firstID, userID, checkin.StatusWearingUnderwear, base); err != nil {
		t.Fatalf("insert first check-in: %v", err)
	}

	state, err := repo.Latest(ctx, userID, time.Hour)
	if err != nil {
		t.Fatalf("Latest(single row) error = %v", err)
	}
	if state.CheckIn.ID != firstID {
		t.Errorf("Latest(single row) ID = %v, want %v", state.CheckIn.ID, firstID)
	}
	if state.CheckIn.UserID != userID {
		t.Errorf("Latest(single row) UserID = %v, want %v", state.CheckIn.UserID, userID)
	}
	if state.CheckIn.Status != checkin.StatusWearingUnderwear {
		t.Errorf("Latest(single row) Status = %q, want %q", state.CheckIn.Status, checkin.StatusWearingUnderwear)
	}
	if !state.CheckIn.CreatedAt.Equal(base) {
		t.Errorf("Latest(single row) CreatedAt = %v, want %v", state.CheckIn.CreatedAt, base)
	}
	if state.CheckIn.CreatedAt.Location() != time.UTC {
		t.Errorf("Latest(single row) CreatedAt.Location() = %v, want time.UTC", state.CheckIn.CreatedAt.Location())
	}
	if state.Remaining != 0 {
		t.Errorf("Latest(single old row) Remaining = %v, want 0", state.Remaining)
	}

	otherLatestID := uuid.New()
	if err := dbtest.InsertCheckInRowAt(ctx, db, otherLatestID, otherUserID, checkin.StatusNotWearingUnderwear, base.Add(5*time.Second)); err != nil {
		t.Fatalf("insert other user check-in: %v", err)
	}
	if err := dbtest.InsertCheckInRowAt(ctx, db, uuid.New(), userID, checkin.StatusNotWearingUnderwear, base.Add(time.Second)); err != nil {
		t.Fatalf("insert second check-in: %v", err)
	}
	newestID := uuid.New()
	if err := dbtest.InsertCheckInRowAt(ctx, db, newestID, userID, checkin.StatusWearingUnderwear, base.Add(2*time.Second)); err != nil {
		t.Fatalf("insert newest check-in: %v", err)
	}

	state, err = repo.Latest(ctx, userID, time.Hour)
	if err != nil {
		t.Fatalf("Latest(several rows) error = %v", err)
	}
	if state.CheckIn.ID != newestID {
		t.Errorf("Latest(several rows) ID = %v, want newest %v", state.CheckIn.ID, newestID)
	}
	if state.CheckIn.Status != checkin.StatusWearingUnderwear {
		t.Errorf("Latest(several rows) Status = %q, want %q", state.CheckIn.Status, checkin.StatusWearingUnderwear)
	}
	if !state.CheckIn.CreatedAt.Equal(base.Add(2 * time.Second)) {
		t.Errorf("Latest(several rows) CreatedAt = %v, want %v", state.CheckIn.CreatedAt, base.Add(2*time.Second))
	}

	otherLatest, err := repo.Latest(ctx, otherUserID, time.Hour)
	if err != nil {
		t.Fatalf("Latest(other user) error = %v", err)
	}
	if otherLatest.CheckIn.ID != otherLatestID {
		t.Errorf("Latest(other user) ID = %v, want %v", otherLatest.CheckIn.ID, otherLatestID)
	}
	if otherLatest.CheckIn.UserID != otherUserID {
		t.Errorf("Latest(other user) UserID = %v, want %v", otherLatest.CheckIn.UserID, otherUserID)
	}

	tieLowID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	tieHighID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	if err := dbtest.InsertCheckInRowAt(ctx, db, tieLowID, tieUserID, checkin.StatusWearingUnderwear, base); err != nil {
		t.Fatalf("insert tie low check-in: %v", err)
	}
	if err := dbtest.InsertCheckInRowAt(ctx, db, tieHighID, tieUserID, checkin.StatusNotWearingUnderwear, base); err != nil {
		t.Fatalf("insert tie high check-in: %v", err)
	}

	state, err = repo.Latest(ctx, tieUserID, time.Hour)
	if err != nil {
		t.Fatalf("Latest(tie) error = %v", err)
	}
	if state.CheckIn.ID != tieHighID {
		t.Errorf("Latest(tie) ID = %v, want higher id %v", state.CheckIn.ID, tieHighID)
	}
	if state.CheckIn.Status != checkin.StatusNotWearingUnderwear {
		t.Errorf("Latest(tie) Status = %q, want %q", state.CheckIn.Status, checkin.StatusNotWearingUnderwear)
	}

	freshUserID := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, freshUserID.String(), "dave", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (dave): %v", err)
	}

	var freshCreatedAt time.Time
	if err := db.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&freshCreatedAt); err != nil {
		t.Fatalf("query database clock: %v", err)
	}
	freshCreatedAt = freshCreatedAt.UTC()

	freshID := uuid.New()
	if err := dbtest.InsertCheckInRowAt(ctx, db, freshID, freshUserID, checkin.StatusWearingUnderwear, freshCreatedAt); err != nil {
		t.Fatalf("insert fresh check-in: %v", err)
	}

	freshState, err := repo.Latest(ctx, freshUserID, time.Hour)
	if err != nil {
		t.Fatalf("Latest(fresh row) error = %v", err)
	}
	if freshState.CheckIn.ID != freshID {
		t.Errorf("Latest(fresh row) ID = %v, want %v", freshState.CheckIn.ID, freshID)
	}
	if !freshState.CheckIn.CreatedAt.Equal(freshCreatedAt) {
		t.Errorf("Latest(fresh row) CreatedAt = %v, want %v", freshState.CheckIn.CreatedAt, freshCreatedAt)
	}
	if freshState.Remaining <= 0 || freshState.Remaining > time.Hour {
		t.Errorf("Latest(fresh row) Remaining = %v, want in (0, %v]", freshState.Remaining, time.Hour)
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, freshUserID, 2*time.Hour); err != nil {
		t.Fatalf("age fresh check-in: %v", err)
	}

	agedState, err := repo.Latest(ctx, freshUserID, time.Hour)
	if err != nil {
		t.Fatalf("Latest(aged row) error = %v", err)
	}
	if agedState.CheckIn.ID != freshID {
		t.Errorf("Latest(aged row) ID = %v, want %v", agedState.CheckIn.ID, freshID)
	}
	if agedState.Remaining != 0 {
		t.Errorf("Latest(aged row) Remaining = %v, want 0", agedState.Remaining)
	}

	rowCount := dbtest.CountCheckInsRows(t, ctx, db)
	if _, err := repo.Latest(ctx, userID, time.Hour); err != nil {
		t.Fatalf("Latest(after reads) error = %v", err)
	}
	if _, err := repo.Latest(ctx, tieUserID, time.Hour); err != nil {
		t.Fatalf("Latest(tie, after reads) error = %v", err)
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != rowCount {
		t.Errorf("check_ins row count after reads = %d, want %d", got, rowCount)
	}

	var (
		rowUserID    string
		rowStatus    string
		rowCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, firstID.String()).Scan(&rowUserID, &rowStatus, &rowCreatedAt)
	if err != nil {
		t.Fatalf("query first check-in: %v", err)
	}
	if rowUserID != userID.String() || rowStatus != string(checkin.StatusWearingUnderwear) || !rowCreatedAt.Equal(base) {
		t.Errorf("first check-in after reads = (%q, %q, %v), want (%q, %q, %v)",
			rowUserID, rowStatus, rowCreatedAt, userID.String(), checkin.StatusWearingUnderwear, base)
	}
}

func TestCheckInRepositoryListByUser(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	repo := checkin.NewRepository(pool)

	userA := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userA.String(), "alice", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (alice): %v", err)
	}

	userB := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, userB.String(), "bob", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (bob): %v", err)
	}

	tieUser := uuid.New()
	if err := dbtest.InsertUsersRow(ctx, db, tieUser.String(), "carol", "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (carol): %v", err)
	}

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	page, err := repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: checkin.DefaultHistoryLimit})
	if err != nil {
		t.Fatalf("ListByUser(empty user) error = %v", err)
	}
	if page.Items == nil {
		t.Error("ListByUser(empty user) Items = nil, want empty non-nil slice")
	}
	if len(page.Items) != 0 {
		t.Errorf("ListByUser(empty user) Items length = %d, want 0", len(page.Items))
	}
	if page.NextCursor != nil {
		t.Errorf("ListByUser(empty user) NextCursor = %+v, want nil", page.NextCursor)
	}

	a1 := uuid.New()
	a2 := uuid.New()
	a3 := uuid.New()
	b1 := uuid.New()
	b2 := uuid.New()
	if err := dbtest.InsertCheckInRowAt(ctx, db, a1, userA, checkin.StatusWearingUnderwear, base); err != nil {
		t.Fatalf("insert a1: %v", err)
	}
	if err := dbtest.InsertCheckInRowAt(ctx, db, a2, userA, checkin.StatusNotWearingUnderwear, base.Add(time.Second)); err != nil {
		t.Fatalf("insert a2: %v", err)
	}
	if err := dbtest.InsertCheckInRowAt(ctx, db, a3, userA, checkin.StatusWearingUnderwear, base.Add(2*time.Second)); err != nil {
		t.Fatalf("insert a3: %v", err)
	}
	if err := dbtest.InsertCheckInRowAt(ctx, db, b1, userB, checkin.StatusWearingUnderwear, base.Add(3*time.Second)); err != nil {
		t.Fatalf("insert b1: %v", err)
	}
	if err := dbtest.InsertCheckInRowAt(ctx, db, b2, userB, checkin.StatusNotWearingUnderwear, base.Add(4*time.Second)); err != nil {
		t.Fatalf("insert b2: %v", err)
	}

	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 3})
	if err != nil {
		t.Fatalf("ListByUser(Limit 3) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{a3, a2, a1}) {
		t.Errorf("ListByUser(Limit 3) IDs = %v, want %v", got, []uuid.UUID{a3, a2, a1})
	}
	if page.NextCursor != nil {
		t.Errorf("ListByUser(Limit 3) NextCursor = %+v, want nil", page.NextCursor)
	}

	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 2})
	if err != nil {
		t.Fatalf("ListByUser(Limit 2) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{a3, a2}) {
		t.Errorf("ListByUser(Limit 2) IDs = %v, want %v", got, []uuid.UUID{a3, a2})
	}
	wantCursor := checkin.HistoryCursor{CreatedAt: base.Add(time.Second), ID: a2}
	if page.NextCursor == nil {
		t.Fatal("ListByUser(Limit 2) NextCursor = nil, want cursor of last returned item")
	}
	if page.NextCursor.ID != wantCursor.ID || !page.NextCursor.CreatedAt.Equal(wantCursor.CreatedAt) {
		t.Errorf("ListByUser(Limit 2) NextCursor = %+v, want %+v", *page.NextCursor, wantCursor)
	}

	// Walk with Limit 1: no duplicates, no skips.
	var walkIDs []uuid.UUID
	var cursor *checkin.HistoryCursor
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("ListByUser(Limit 1) walk did not terminate")
		}
		page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListByUser(Limit 1) error = %v", err)
		}
		if len(page.Items) > 1 {
			t.Fatalf("ListByUser(Limit 1) page items = %d, want <= 1", len(page.Items))
		}
		walkIDs = append(walkIDs, checkInIDs(page.Items)...)
		if page.NextCursor == nil {
			break
		}
		cursor = page.NextCursor
	}
	if !equalUUIDs(walkIDs, []uuid.UUID{a3, a2, a1}) {
		t.Errorf("ListByUser(Limit 1) walk IDs = %v, want %v", walkIDs, []uuid.UUID{a3, a2, a1})
	}

	// Walk with Limit 2: [a3,a2] then [a1].
	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 2})
	if err != nil {
		t.Fatalf("ListByUser(Limit 2, first page) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{a3, a2}) {
		t.Errorf("ListByUser(Limit 2, first page) IDs = %v, want %v", got, []uuid.UUID{a3, a2})
	}
	if page.NextCursor == nil {
		t.Fatal("ListByUser(Limit 2, first page) NextCursor = nil, want cursor")
	}
	secondPage, err := repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 2, Cursor: page.NextCursor})
	if err != nil {
		t.Fatalf("ListByUser(Limit 2, second page) error = %v", err)
	}
	if got := checkInIDs(secondPage.Items); !equalUUIDs(got, []uuid.UUID{a1}) {
		t.Errorf("ListByUser(Limit 2, second page) IDs = %v, want %v", got, []uuid.UUID{a1})
	}
	if secondPage.NextCursor != nil {
		t.Errorf("ListByUser(Limit 2, second page) NextCursor = %+v, want nil", secondPage.NextCursor)
	}

	// Equal timestamps: ordered by id DESC.
	tieLow := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	tieMid := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	tieHigh := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	tieTime := base.Add(10 * time.Second)
	for _, id := range []uuid.UUID{tieLow, tieMid, tieHigh} {
		if err := dbtest.InsertCheckInRowAt(ctx, db, id, tieUser, checkin.StatusWearingUnderwear, tieTime); err != nil {
			t.Fatalf("insert tie check-in %v: %v", id, err)
		}
	}

	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: tieUser, Limit: 2})
	if err != nil {
		t.Fatalf("ListByUser(tie, Limit 2) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{tieHigh, tieMid}) {
		t.Errorf("ListByUser(tie, Limit 2) IDs = %v, want %v", got, []uuid.UUID{tieHigh, tieMid})
	}
	if page.NextCursor == nil {
		t.Fatal("ListByUser(tie, Limit 2) NextCursor = nil, want cursor")
	}
	if page.NextCursor.ID != tieMid || !page.NextCursor.CreatedAt.Equal(tieTime) {
		t.Errorf("ListByUser(tie, Limit 2) NextCursor = %+v, want id %v created_at %v", *page.NextCursor, tieMid, tieTime)
	}
	tieSecond, err := repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: tieUser, Limit: 2, Cursor: page.NextCursor})
	if err != nil {
		t.Fatalf("ListByUser(tie, second page) error = %v", err)
	}
	if got := checkInIDs(tieSecond.Items); !equalUUIDs(got, []uuid.UUID{tieLow}) {
		t.Errorf("ListByUser(tie, second page) IDs = %v, want %v", got, []uuid.UUID{tieLow})
	}
	if tieSecond.NextCursor != nil {
		t.Errorf("ListByUser(tie, second page) NextCursor = %+v, want nil", tieSecond.NextCursor)
	}

	// Limit boundaries accepted.
	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: tieUser, Limit: checkin.MaxHistoryLimit})
	if err != nil {
		t.Fatalf("ListByUser(MaxHistoryLimit) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{tieHigh, tieMid, tieLow}) {
		t.Errorf("ListByUser(MaxHistoryLimit) IDs = %v, want %v", got, []uuid.UUID{tieHigh, tieMid, tieLow})
	}
	if page.NextCursor != nil {
		t.Errorf("ListByUser(MaxHistoryLimit) NextCursor = %+v, want nil", page.NextCursor)
	}

	// Keyset boundary: cursor newer than all rows returns the first page.
	newerCursor := &checkin.HistoryCursor{
		CreatedAt: tieTime,
		ID:        uuid.MustParse("ffffffff-ffff-4fff-8fff-ffffffffffff"),
	}
	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: tieUser, Limit: 3, Cursor: newerCursor})
	if err != nil {
		t.Fatalf("ListByUser(cursor newer than all) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{tieHigh, tieMid, tieLow}) {
		t.Errorf("ListByUser(cursor newer than all) IDs = %v, want %v", got, []uuid.UUID{tieHigh, tieMid, tieLow})
	}
	if page.NextCursor != nil {
		t.Errorf("ListByUser(cursor newer than all) NextCursor = %+v, want nil", page.NextCursor)
	}

	// Keyset boundary: cursor older than all rows returns an empty page.
	olderCursor := &checkin.HistoryCursor{
		CreatedAt: tieTime.Add(-time.Microsecond),
		ID:        tieLow,
	}
	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: tieUser, Limit: 3, Cursor: olderCursor})
	if err != nil {
		t.Fatalf("ListByUser(cursor older than all) error = %v", err)
	}
	if page.Items == nil {
		t.Error("ListByUser(cursor older than all) Items = nil, want empty non-nil slice")
	}
	if len(page.Items) != 0 {
		t.Errorf("ListByUser(cursor older than all) Items length = %d, want 0", len(page.Items))
	}
	if page.NextCursor != nil {
		t.Errorf("ListByUser(cursor older than all) NextCursor = %+v, want nil", page.NextCursor)
	}

	// A cursor from user A's history never returns user B's rows.
	page, err = repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 10, Cursor: &checkin.HistoryCursor{CreatedAt: base.Add(3 * time.Second), ID: b1}})
	if err != nil {
		t.Fatalf("ListByUser(user A with foreign cursor) error = %v", err)
	}
	if got := checkInIDs(page.Items); !equalUUIDs(got, []uuid.UUID{a3, a2, a1}) {
		t.Errorf("ListByUser(user A with foreign cursor) IDs = %v, want only A's rows %v", got, []uuid.UUID{a3, a2, a1})
	}

	// Reads do not change rows.
	rowCount := dbtest.CountCheckInsRows(t, ctx, db)
	if _, err := repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: userA, Limit: 2}); err != nil {
		t.Fatalf("ListByUser(row stability) error = %v", err)
	}
	if _, err := repo.ListByUser(ctx, checkin.ListCheckInsParams{UserID: tieUser, Limit: 2}); err != nil {
		t.Fatalf("ListByUser(tie, row stability) error = %v", err)
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != rowCount {
		t.Errorf("check_ins row count after reads = %d, want %d", got, rowCount)
	}

	var (
		rowUserID    string
		rowStatus    string
		rowCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, a1.String()).Scan(&rowUserID, &rowStatus, &rowCreatedAt)
	if err != nil {
		t.Fatalf("query a1: %v", err)
	}
	if rowUserID != userA.String() || rowStatus != string(checkin.StatusWearingUnderwear) || !rowCreatedAt.Equal(base) {
		t.Errorf("a1 after reads = (%q, %q, %v), want (%q, %q, %v)",
			rowUserID, rowStatus, rowCreatedAt, userA.String(), checkin.StatusWearingUnderwear, base)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = repo.ListByUser(canceledCtx, checkin.ListCheckInsParams{UserID: userA, Limit: checkin.DefaultHistoryLimit})
	if err == nil {
		t.Fatal("ListByUser(canceled context) error = nil, want context.Canceled error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ListByUser(canceled context) error = %v, want errors.Is(_, context.Canceled)", err)
	}
}

func checkInIDs(items []checkin.CheckIn) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func equalUUIDs(got, want []uuid.UUID) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
