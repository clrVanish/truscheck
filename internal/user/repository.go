package user

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userColumns = "id, username, city, password_hash, recovery_code_hash, created_at"

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Create(ctx context.Context, params CreateUserParams) (User, error) {
	normUsername, err := NormalizeUsername(params.Username)
	if err != nil {
		return User{}, err
	}
	if err := validatePasswordHash(params.PasswordHash); err != nil {
		return User{}, err
	}
	if err := validateRecoveryCodeHash(params.RecoveryCodeHash); err != nil {
		return User{}, err
	}

	pgID := pgtype.UUID{Bytes: uuid.New(), Valid: true}

	created, err := scanUser(r.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, password_hash, recovery_code_hash)
		VALUES ($1, $2, $3, $4)
		RETURNING `+userColumns,
		pgID, normUsername, params.PasswordHash, params.RecoveryCodeHash))
	if err != nil {
		return User{}, fmt.Errorf("insert user: %w", err)
	}

	return created, nil
}

func (r *Repository) GetByID(ctx context.Context, id uuid.UUID) (User, error) {
	return r.getOne(ctx, "get user by id",
		"SELECT "+userColumns+" FROM users WHERE id = $1",
		pgtype.UUID{Bytes: id, Valid: true})
}

func (r *Repository) GetByUsername(ctx context.Context, username string) (User, error) {
	normUsername, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}

	return r.getOne(ctx, "get user by username",
		"SELECT "+userColumns+" FROM users WHERE lower(username) = $1",
		normUsername)
}

func (r *Repository) getOne(ctx context.Context, op, query string, arg any) (User, error) {
	found, err := scanUser(r.pool.QueryRow(ctx, query, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, fmt.Errorf("%s: %w: %w", op, ErrNotFound, err)
	}
	if err != nil {
		return User{}, fmt.Errorf("%s: %w", op, err)
	}

	return found, nil
}

func scanUser(row pgx.Row) (User, error) {
	var (
		u    User
		pgID pgtype.UUID
	)

	if err := row.Scan(&pgID, &u.Username, &u.City, &u.PasswordHash, &u.RecoveryCodeHash, &u.CreatedAt); err != nil {
		return User{}, err
	}

	u.ID = uuid.UUID(pgID.Bytes)
	u.CreatedAt = u.CreatedAt.UTC()

	return u, nil
}
