package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const sessionColumns = "user_id, token_hash, expires_at, created_at"

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Create(ctx context.Context, params CreateSessionParams) (Session, error) {
	if err := validateCreateParams(params); err != nil {
		return Session{}, err
	}

	created, err := scanSession(r.pool.QueryRow(ctx, `
		INSERT INTO sessions (user_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING `+sessionColumns,
		pgtype.UUID{Bytes: params.UserID, Valid: true}, params.TokenHash, params.ExpiresAt))
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}

	return created, nil
}

func (r *Repository) GetByTokenHash(ctx context.Context, tokenHash string) (Session, error) {
	if err := validateTokenHash(tokenHash); err != nil {
		return Session{}, err
	}

	found, err := scanSession(r.pool.QueryRow(ctx,
		"SELECT "+sessionColumns+" FROM sessions WHERE token_hash = $1",
		tokenHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, fmt.Errorf("get session by token hash: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session by token hash: %w", err)
	}

	return found, nil
}

func (r *Repository) DeleteByTokenHash(ctx context.Context, tokenHash string) error {
	if err := validateTokenHash(tokenHash); err != nil {
		return err
	}

	if _, err := r.pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", tokenHash); err != nil {
		return fmt.Errorf("delete session by token hash: %w", err)
	}

	return nil
}

func scanSession(row pgx.Row) (Session, error) {
	var (
		s    Session
		pgID pgtype.UUID
	)

	if err := row.Scan(&pgID, &s.TokenHash, &s.ExpiresAt, &s.CreatedAt); err != nil {
		return Session{}, err
	}

	s.UserID = uuid.UUID(pgID.Bytes)
	s.ExpiresAt = s.ExpiresAt.UTC()
	s.CreatedAt = s.CreatedAt.UTC()

	return s, nil
}
