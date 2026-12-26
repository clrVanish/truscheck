package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
)

const (
	// PasswordMinLength is the minimum password length in bytes.
	PasswordMinLength = 8
	// PasswordMaxLength is the maximum password length in bytes.
	PasswordMaxLength = 128
)

// Argon2id parameters are centralized here so they can be updated in one place.
const (
	argon2Memory      uint32 = 65536 // KiB
	argon2Iterations  uint32 = 3
	argon2Parallelism uint8  = 2
	argon2SaltLength         = 16
	argon2KeyLength   uint32 = 32
)

var ErrInvalidPassword = errors.New("invalid password")

func ValidatePassword(password string) error {
	if len(password) < PasswordMinLength || len(password) > PasswordMaxLength {
		return fmt.Errorf("%w: must be %d-%d bytes", ErrInvalidPassword, PasswordMinLength, PasswordMaxLength)
	}

	return nil
}

func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}

	return hashSecret(password, "password")
}

func hashSecret(secret, label string) (string, error) {
	salt := make([]byte, argon2SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate %s salt: %w", label, err)
	}

	key := argon2.IDKey([]byte(secret), salt, argon2Iterations, argon2Memory, argon2Parallelism, argon2KeyLength)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argon2Memory,
		argon2Iterations,
		argon2Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}
