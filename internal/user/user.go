package user

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	usernameMinLength = 3
	usernameMaxLength = 32
	emailMaxLength    = 254
)

var (
	ErrInvalidUsername     = errors.New("invalid username")
	ErrInvalidEmail        = errors.New("invalid email")
	ErrInvalidPasswordHash = errors.New("invalid password hash")
	ErrNotFound            = errors.New("user not found")
)

type User struct {
	ID           uuid.UUID
	Username     string
	Email        string
	PasswordHash string `json:"-"`
	CreatedAt    time.Time
}

type CreateUserParams struct {
	Username     string
	Email        string
	PasswordHash string
}

func normalizeUsername(username string) (string, error) {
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

func normalizeEmail(email string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(email))

	if normalized == "" {
		return "", fmt.Errorf("%w: must not be empty", ErrInvalidEmail)
	}

	if len(normalized) > emailMaxLength {
		return "", fmt.Errorf("%w: must be at most %d bytes", ErrInvalidEmail, emailMaxLength)
	}

	for i := 0; i < len(normalized); i++ {
		c := normalized[i]
		if c >= 0x80 {
			return "", fmt.Errorf("%w: only ASCII characters are allowed", ErrInvalidEmail)
		}
		if c < 0x20 || c == 0x7f {
			return "", fmt.Errorf("%w: control characters are not allowed", ErrInvalidEmail)
		}
		if c == ' ' || c == '"' || c == '[' || c == ']' || c == '\\' {
			return "", fmt.Errorf("%w: invalid character %q", ErrInvalidEmail, c)
		}
	}

	addr, err := mail.ParseAddress(normalized)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidEmail, err)
	}

	if addr.Address != normalized {
		return "", fmt.Errorf("%w: must be a bare email address", ErrInvalidEmail)
	}

	return normalized, nil
}

func validatePasswordHash(hash string) error {
	if strings.TrimSpace(hash) == "" {
		return fmt.Errorf("%w: must not be empty", ErrInvalidPasswordHash)
	}

	return nil
}
