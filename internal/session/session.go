package session

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNotFound         = errors.New("session not found")
	ErrInvalidUserID    = errors.New("invalid session user id")
	ErrInvalidTokenHash = errors.New("invalid session token hash")
	ErrInvalidExpiresAt = errors.New("invalid session expiry")
)

type Session struct {
	UserID    uuid.UUID
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}

type CreateSessionParams struct {
	UserID    uuid.UUID
	TokenHash string
	ExpiresAt time.Time
}

func validateCreateParams(params CreateSessionParams) error {
	if params.UserID == uuid.Nil {
		return fmt.Errorf("%w: must not be nil", ErrInvalidUserID)
	}

	if err := validateTokenHash(params.TokenHash); err != nil {
		return err
	}

	if params.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: must not be zero", ErrInvalidExpiresAt)
	}

	return nil
}

func validateTokenHash(hash string) error {
	if strings.TrimSpace(hash) == "" {
		return fmt.Errorf("%w: must not be empty", ErrInvalidTokenHash)
	}

	return nil
}
