package user

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Create(ctx context.Context, params CreateUserParams) (User, error) {
	normUsername, err := normalizeUsername(params.Username)
	if err != nil {
		return User{}, err
	}
	normEmail, err := normalizeEmail(params.Email)
	if err != nil {
		return User{}, err
	}
	if err := validatePasswordHash(params.PasswordHash); err != nil {
		return User{}, err
	}

	id := uuid.New()
	pgID := pgtype.UUID{Bytes: id, Valid: true}

	var (
		dbUsername string
		dbEmail    string
		dbHash     string
		dbCreated  time.Time
	)

	err = r.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, email, password_hash)
		VALUES ($1, $2, $3, $4)
		RETURNING username, email, password_hash, created_at
	`, pgID, normUsername, normEmail, params.PasswordHash).Scan(&dbUsername, &dbEmail, &dbHash, &dbCreated)

	if err != nil {
		return User{}, fmt.Errorf("insert user: %w", err)
	}

	return User{
		ID:           id,
		Username:     dbUsername,
		Email:        dbEmail,
		PasswordHash: dbHash,
		CreatedAt:    dbCreated.UTC(),
	}, nil
}
