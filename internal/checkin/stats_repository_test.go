package checkin_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
	"truscheck/internal/db/dbtest"
)

func TestCheckInRepositoryStats(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("empty database", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		_, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		if stats.Cities == nil {
			t.Fatal("Stats().Cities = nil, want non-nil slice")
		}
		if len(stats.Cities) != 0 {
			t.Errorf("Stats().Cities = %+v, want empty", stats.Cities)
		}
		if stats.WearingUnderwearPercent != 0 || stats.NotWearingUnderwearPercent != 0 || stats.UsersWithCheckins != 0 {
			t.Errorf("Stats() = %+v, want zero percentages and users", stats)
		}
	})

	t.Run("single user single check-in", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		userID := uuid.New()
		insertUser(t, ctx, db, userID, "alice", "Москва")
		insertCheckIn(t, ctx, db, uuid.New(), userID, checkin.StatusWearingUnderwear, base)

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want := checkin.Stats{
			WearingUnderwearPercent:    100,
			NotWearingUnderwearPercent: 0,
			UsersWithCheckins:          1,
			Cities: []checkin.CityStats{{
				City:                       "Москва",
				WearingUnderwearPercent:    100,
				NotWearingUnderwearPercent: 0,
				UsersWithCheckins:          1,
			}},
		}
		assertStats(t, stats, want)

		secondID := uuid.New()
		insertUser(t, ctx, db, secondID, "bob", "Москва")
		insertCheckIn(t, ctx, db, uuid.New(), secondID, checkin.StatusNotWearingUnderwear, base)

		stats, err = repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want = checkin.Stats{
			WearingUnderwearPercent:    50,
			NotWearingUnderwearPercent: 50,
			UsersWithCheckins:          2,
			Cities: []checkin.CityStats{{
				City:                       "Москва",
				WearingUnderwearPercent:    50,
				NotWearingUnderwearPercent: 50,
				UsersWithCheckins:          2,
			}},
		}
		assertStats(t, stats, want)
	})

	t.Run("older check-in is ignored", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		omskUser := uuid.New()
		insertUser(t, ctx, db, omskUser, "alice", "Омск")
		insertCheckIn(t, ctx, db, uuid.New(), omskUser, checkin.StatusNotWearingUnderwear, base)
		insertCheckIn(t, ctx, db, uuid.New(), omskUser, checkin.StatusWearingUnderwear, base.Add(time.Second))

		tulaUser := uuid.New()
		insertUser(t, ctx, db, tulaUser, "bob", "Тула")
		insertCheckIn(t, ctx, db, uuid.New(), tulaUser, checkin.StatusWearingUnderwear, base)
		insertCheckIn(t, ctx, db, uuid.New(), tulaUser, checkin.StatusNotWearingUnderwear, base.Add(time.Second))

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want := checkin.Stats{
			WearingUnderwearPercent:    50,
			NotWearingUnderwearPercent: 50,
			UsersWithCheckins:          2,
			Cities: []checkin.CityStats{
				{
					City:                       "Омск",
					WearingUnderwearPercent:    100,
					NotWearingUnderwearPercent: 0,
					UsersWithCheckins:          1,
				},
				{
					City:                       "Тула",
					WearingUnderwearPercent:    0,
					NotWearingUnderwearPercent: 100,
					UsersWithCheckins:          1,
				},
			},
		}
		assertStats(t, stats, want)
	})

	t.Run("equal created_at is resolved by id descending", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		tulaUser := uuid.New()
		insertUser(t, ctx, db, tulaUser, "alice", "Тула")
		insertCheckIn(t, ctx, db, uuid.MustParse("00000000-0000-4000-8000-000000000001"), tulaUser, checkin.StatusWearingUnderwear, base)
		insertCheckIn(t, ctx, db, uuid.MustParse("00000000-0000-4000-8000-000000000002"), tulaUser, checkin.StatusNotWearingUnderwear, base)

		omskUser := uuid.New()
		insertUser(t, ctx, db, omskUser, "bob", "Омск")
		insertCheckIn(t, ctx, db, uuid.MustParse("00000000-0000-4000-8000-000000000004"), omskUser, checkin.StatusWearingUnderwear, base)
		insertCheckIn(t, ctx, db, uuid.MustParse("00000000-0000-4000-8000-000000000003"), omskUser, checkin.StatusNotWearingUnderwear, base)

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want := checkin.Stats{
			WearingUnderwearPercent:    50,
			NotWearingUnderwearPercent: 50,
			UsersWithCheckins:          2,
			Cities: []checkin.CityStats{
				{
					City:                       "Омск",
					WearingUnderwearPercent:    100,
					NotWearingUnderwearPercent: 0,
					UsersWithCheckins:          1,
				},
				{
					City:                       "Тула",
					WearingUnderwearPercent:    0,
					NotWearingUnderwearPercent: 100,
					UsersWithCheckins:          1,
				},
			},
		}
		assertStats(t, stats, want)
	})

	t.Run("users without check-ins are excluded", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		withCheckIn := uuid.New()
		insertUser(t, ctx, db, withCheckIn, "alice", "Москва")
		insertCheckIn(t, ctx, db, uuid.New(), withCheckIn, checkin.StatusWearingUnderwear, base)

		withoutCheckIns := uuid.New()
		insertUser(t, ctx, db, withoutCheckIns, "bob", "Самара")

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want := checkin.Stats{
			WearingUnderwearPercent:    100,
			NotWearingUnderwearPercent: 0,
			UsersWithCheckins:          1,
			Cities: []checkin.CityStats{{
				City:                       "Москва",
				WearingUnderwearPercent:    100,
				NotWearingUnderwearPercent: 0,
				UsersWithCheckins:          1,
			}},
		}
		assertStats(t, stats, want)
	})

	t.Run("rounding per city", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		insertCityUsers(t, ctx, db, "Москва", "moscow", 2, 1)
		insertCityUsers(t, ctx, db, "Омск", "omsk", 7, 1)

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want := checkin.Stats{
			WearingUnderwearPercent:    82,
			NotWearingUnderwearPercent: 18,
			UsersWithCheckins:          11,
			Cities: []checkin.CityStats{
				{
					City:                       "Москва",
					WearingUnderwearPercent:    67,
					NotWearingUnderwearPercent: 33,
					UsersWithCheckins:          3,
				},
				{
					City:                       "Омск",
					WearingUnderwearPercent:    87,
					NotWearingUnderwearPercent: 13,
					UsersWithCheckins:          8,
				},
			},
		}
		assertStats(t, stats, want)
	})

	t.Run("multiple cities are ordered and country totals are summed", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)

		insertCityUsers(t, ctx, db, "Тула", "tula", 2, 0)
		insertCityUsers(t, ctx, db, "Москва", "moscow", 2, 1)
		insertCityUsers(t, ctx, db, "Омск", "omsk", 7, 1)

		stats, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats() error = %v", err)
		}
		want := checkin.Stats{
			WearingUnderwearPercent:    85,
			NotWearingUnderwearPercent: 15,
			UsersWithCheckins:          13,
			Cities: []checkin.CityStats{
				{
					City:                       "Москва",
					WearingUnderwearPercent:    67,
					NotWearingUnderwearPercent: 33,
					UsersWithCheckins:          3,
				},
				{
					City:                       "Омск",
					WearingUnderwearPercent:    87,
					NotWearingUnderwearPercent: 13,
					UsersWithCheckins:          8,
				},
				{
					City:                       "Тула",
					WearingUnderwearPercent:    100,
					NotWearingUnderwearPercent: 0,
					UsersWithCheckins:          2,
				},
			},
		}
		assertStats(t, stats, want)
	})

	t.Run("database failure", func(t *testing.T) {
		t.Parallel()

		ctx := dbtest.Context(t)
		_, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)
		repo := checkin.NewRepository(pool)
		pool.Close()

		stats, err := repo.Stats(ctx)
		if err == nil {
			t.Fatal("Stats() error = nil, want closed pool error")
		}
		if stats.WearingUnderwearPercent != 0 || stats.NotWearingUnderwearPercent != 0 ||
			stats.UsersWithCheckins != 0 || len(stats.Cities) != 0 {
			t.Errorf("Stats() = %+v, want zero Stats on error", stats)
		}
	})
}

func insertUser(t *testing.T, ctx context.Context, db *sql.DB, id uuid.UUID, username, city string) {
	t.Helper()

	if err := dbtest.InsertUsersRowWithCity(ctx, db, id.String(), username, city, "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (%s): %v", username, err)
	}
}

func insertCheckIn(t *testing.T, ctx context.Context, db *sql.DB, id, userID uuid.UUID, status checkin.Status, createdAt time.Time) {
	t.Helper()

	if err := dbtest.InsertCheckInRowAt(ctx, db, id, userID, status, createdAt); err != nil {
		t.Fatalf("insert check-in (%s): %v", status, err)
	}
}

func insertCityUsers(t *testing.T, ctx context.Context, db *sql.DB, city, prefix string, wearing, notWearing int) {
	t.Helper()

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < wearing+notWearing; i++ {
		userID := uuid.New()
		insertUser(t, ctx, db, userID, fmt.Sprintf("%s_%02d", prefix, i), city)

		status := checkin.StatusWearingUnderwear
		if i >= wearing {
			status = checkin.StatusNotWearingUnderwear
		}
		insertCheckIn(t, ctx, db, uuid.New(), userID, status, base.Add(time.Duration(i)*time.Second))
	}
}

func assertStats(t *testing.T, got, want checkin.Stats) {
	t.Helper()

	if got.WearingUnderwearPercent != want.WearingUnderwearPercent {
		t.Errorf("WearingUnderwearPercent = %d, want %d", got.WearingUnderwearPercent, want.WearingUnderwearPercent)
	}
	if got.NotWearingUnderwearPercent != want.NotWearingUnderwearPercent {
		t.Errorf("NotWearingUnderwearPercent = %d, want %d", got.NotWearingUnderwearPercent, want.NotWearingUnderwearPercent)
	}
	if got.UsersWithCheckins != want.UsersWithCheckins {
		t.Errorf("UsersWithCheckins = %d, want %d", got.UsersWithCheckins, want.UsersWithCheckins)
	}
	if !slices.Equal(got.Cities, want.Cities) {
		t.Errorf("Cities = %+v, want %+v", got.Cities, want.Cities)
	}
}
