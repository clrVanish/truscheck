package user

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	usernameMinLength = 3
	usernameMaxLength = 32
)

var (
	ErrInvalidUsername         = errors.New("invalid username")
	ErrInvalidPasswordHash     = errors.New("invalid password hash")
	ErrInvalidRecoveryCodeHash = errors.New("invalid recovery code hash")
	ErrNotFound                = errors.New("user not found")
)

type User struct {
	ID               uuid.UUID
	Username         string
	City             string
	PasswordHash     string `json:"-"`
	RecoveryCodeHash string `json:"-"`
	CreatedAt        time.Time
}

type CreateUserParams struct {
	Username         string
	PasswordHash     string
	RecoveryCodeHash string
}

func NormalizeUsername(username string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(username))

	if len(normalized) < usernameMinLength || len(normalized) > usernameMaxLength {
		return "", fmt.Errorf("%w: must be %d-%d characters", ErrInvalidUsername, usernameMinLength, usernameMaxLength)
	}

	for i := 0; i < len(normalized); i++ {
		c := normalized[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			continue
		}

		return "", fmt.Errorf("%w: only lowercase letters, digits and underscore are allowed", ErrInvalidUsername)
	}

	return normalized, nil
}

func validatePasswordHash(hash string) error {
	if strings.TrimSpace(hash) == "" {
		return fmt.Errorf("%w: must not be empty", ErrInvalidPasswordHash)
	}

	return nil
}

func validateRecoveryCodeHash(hash string) error {
	if strings.TrimSpace(hash) == "" {
		return fmt.Errorf("%w: must not be empty", ErrInvalidRecoveryCodeHash)
	}

	return nil
}
