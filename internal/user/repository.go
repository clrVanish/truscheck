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

const userColumns = "id, username, email, password_hash, created_at"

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

	pgID := pgtype.UUID{Bytes: uuid.New(), Valid: true}

	created, err := scanUser(r.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, email, password_hash)
		VALUES ($1, $2, $3, $4)
		RETURNING `+userColumns,
		pgID, normUsername, normEmail, params.PasswordHash))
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

func (r *Repository) GetByEmail(ctx context.Context, email string) (User, error) {
	normEmail, err := normalizeEmail(email)
	if err != nil {
		return User{}, err
	}

	return r.getOne(ctx, "get user by email",
		"SELECT "+userColumns+" FROM users WHERE lower(email) = $1",
		normEmail)
}

func (r *Repository) GetByUsername(ctx context.Context, username string) (User, error) {
	normUsername, err := normalizeUsername(username)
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

	if err := row.Scan(&pgID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt); err != nil {
		return User{}, err
	}

	u.ID = uuid.UUID(pgID.Bytes)
	u.CreatedAt = u.CreatedAt.UTC()

	return u, nil
}
