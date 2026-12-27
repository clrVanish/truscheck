package checkin

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const checkInColumns = "id, user_id, status, created_at"

const (
	lockCheckInUserSQL = "SELECT pg_advisory_xact_lock($1, $2)"

	latestCheckInRemainingSQL = `
		WITH now AS MATERIALIZED (SELECT clock_timestamp() AS ts)
		SELECT ROUND(EXTRACT(EPOCH FROM (check_ins.created_at + $2::interval - now.ts)) * 1000000)::bigint
		FROM check_ins, now
		WHERE check_ins.user_id = $1
		ORDER BY check_ins.created_at DESC
		LIMIT 1`

	insertCheckInSQL = `
		INSERT INTO check_ins (id, user_id, status, created_at)
		VALUES ($1, $2, $3, clock_timestamp())
		RETURNING ` + checkInColumns

	latestCheckInSQL = `
		WITH now AS MATERIALIZED (SELECT clock_timestamp() AS ts)
		SELECT ` + checkInColumns + `,
		       ROUND(EXTRACT(EPOCH FROM (check_ins.created_at + $2::interval - now.ts)) * 1000000)::bigint
		FROM check_ins, now
		WHERE check_ins.user_id = $1
		ORDER BY check_ins.created_at DESC, check_ins.id DESC
		LIMIT 1`

	listCheckInsFirstPageSQL = `
		SELECT ` + checkInColumns + `
		FROM check_ins
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2`

	listCheckInsAfterCursorSQL = `
		SELECT ` + checkInColumns + `
		FROM check_ins
		WHERE user_id = $1
		  AND (created_at, id) < ($2::timestamptz, $3::uuid)
		ORDER BY created_at DESC, id DESC
		LIMIT $4`
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Create(ctx context.Context, params CreateCheckInParams) (CheckIn, error) {
	if err := validateCreateParams(params); err != nil {
		return CheckIn{}, err
	}

	pgID := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	pgUserID := pgtype.UUID{Bytes: params.UserID, Valid: true}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return CheckIn{}, fmt.Errorf("begin check-in transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey1, lockKey2 := checkInUserLockKeys(params.UserID)
	if _, err := tx.Exec(ctx, lockCheckInUserSQL, lockKey1, lockKey2); err != nil {
		return CheckIn{}, fmt.Errorf("lock check-in user: %w", err)
	}

	var remainingMicros int64
	err = tx.QueryRow(ctx, latestCheckInRemainingSQL,
		pgUserID,
		pgtype.Interval{Microseconds: params.Cooldown.Microseconds(), Valid: true},
	).Scan(&remainingMicros)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return CheckIn{}, fmt.Errorf("check latest check-in: %w", err)
	case remainingMicros > 0:
		return CheckIn{}, &CooldownError{RetryAfter: time.Duration(remainingMicros) * time.Microsecond}
	}

	created, err := scanCheckIn(tx.QueryRow(ctx, insertCheckInSQL, pgID, pgUserID, string(params.Status)))
	if err != nil {
		return CheckIn{}, fmt.Errorf("insert check-in: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return CheckIn{}, fmt.Errorf("commit check-in transaction: %w", err)
	}

	return created, nil
}

func (r *Repository) Latest(ctx context.Context, userID uuid.UUID, cooldown time.Duration) (LatestState, error) {
	if err := validateLatestParams(userID, cooldown); err != nil {
		return LatestState{}, err
	}

	state, err := scanLatestState(r.pool.QueryRow(ctx, latestCheckInSQL,
		pgtype.UUID{Bytes: userID, Valid: true},
		pgtype.Interval{Microseconds: cooldown.Microseconds(), Valid: true},
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return LatestState{}, fmt.Errorf("latest check-in: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return LatestState{}, fmt.Errorf("latest check-in: %w", err)
	}

	return state, nil
}

func scanLatestState(row pgx.Row) (LatestState, error) {
	var (
		state  LatestState
		pgID   pgtype.UUID
		pgUser pgtype.UUID
		status string
		micros int64
	)

	if err := row.Scan(&pgID, &pgUser, &status, &state.CheckIn.CreatedAt, &micros); err != nil {
		return LatestState{}, err
	}

	state.CheckIn.ID = uuid.UUID(pgID.Bytes)
	state.CheckIn.UserID = uuid.UUID(pgUser.Bytes)
	state.CheckIn.Status = Status(status)
	state.CheckIn.CreatedAt = state.CheckIn.CreatedAt.UTC()
	if micros > 0 {
		state.Remaining = time.Duration(micros) * time.Microsecond
	}

	return state, nil
}

func (r *Repository) ListByUser(ctx context.Context, params ListCheckInsParams) (HistoryPage, error) {
	if err := validateListCheckInsParams(params); err != nil {
		return HistoryPage{}, err
	}

	fetchLimit := params.Limit + 1
	pgUserID := pgtype.UUID{Bytes: params.UserID, Valid: true}

	var (
		rows pgx.Rows
		err  error
	)
	if params.Cursor == nil {
		rows, err = r.pool.Query(ctx, listCheckInsFirstPageSQL, pgUserID, fetchLimit)
	} else {
		rows, err = r.pool.Query(ctx, listCheckInsAfterCursorSQL,
			pgUserID,
			params.Cursor.CreatedAt.UTC(),
			pgtype.UUID{Bytes: params.Cursor.ID, Valid: true},
			fetchLimit,
		)
	}
	if err != nil {
		return HistoryPage{}, fmt.Errorf("list check-ins: %w", err)
	}
	defer rows.Close()

	items := make([]CheckIn, 0, params.Limit)
	for rows.Next() {
		item, err := scanCheckIn(rows)
		if err != nil {
			return HistoryPage{}, fmt.Errorf("scan check-in: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return HistoryPage{}, fmt.Errorf("list check-ins: %w", err)
	}

	page := HistoryPage{Items: items}
	if len(items) > params.Limit {
		last := items[params.Limit-1]
		page.NextCursor = &HistoryCursor{CreatedAt: last.CreatedAt.UTC(), ID: last.ID}
		page.Items = items[:params.Limit]
	}

	return page, nil
}

func checkInUserLockKeys(userID uuid.UUID) (int32, int32) {
	return int32(binary.BigEndian.Uint32(userID[0:4])), int32(binary.BigEndian.Uint32(userID[4:8]))
}

func scanCheckIn(row pgx.Row) (CheckIn, error) {
	var (
		c      CheckIn
		pgID   pgtype.UUID
		pgUser pgtype.UUID
		status string
	)

	if err := row.Scan(&pgID, &pgUser, &status, &c.CreatedAt); err != nil {
		return CheckIn{}, err
	}

	c.ID = uuid.UUID(pgID.Bytes)
	c.UserID = uuid.UUID(pgUser.Bytes)
	c.Status = Status(status)
	c.CreatedAt = c.CreatedAt.UTC()

	return c, nil
}
