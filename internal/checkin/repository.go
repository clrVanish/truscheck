package checkin

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const checkInColumns = "id, user_id, status, created_at"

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

	created, err := scanCheckIn(r.pool.QueryRow(ctx, `
		INSERT INTO check_ins (id, user_id, status)
		VALUES ($1, $2, $3)
		RETURNING `+checkInColumns,
		pgID, pgtype.UUID{Bytes: params.UserID, Valid: true}, string(params.Status)))
	if err != nil {
		return CheckIn{}, fmt.Errorf("insert check-in: %w", err)
	}

	return created, nil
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
