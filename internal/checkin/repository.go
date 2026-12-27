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
