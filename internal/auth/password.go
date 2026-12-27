package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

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

// maxConcurrentArgon2 limits simultaneous Argon2id computations so parallel
// authentication requests cannot exhaust memory (each hash uses ~64 MiB) or CPU.
const maxConcurrentArgon2 = 4

var argon2Slots = make(chan struct{}, maxConcurrentArgon2)

func acquireArgon2Slot() func() {
	argon2Slots <- struct{}{}

	return func() { <-argon2Slots }
}

var (
	ErrInvalidPassword = errors.New("invalid password")
	ErrMalformedHash   = errors.New("malformed password hash")
)

type passwordHashParams struct {
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	key     []byte
}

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

// VerifyPassword reports whether password matches the stored Argon2id PHC hash.
// Parameters and salt are read from the stored hash, and the derived key is
// compared with constant-time comparison. Password length policy is not applied here.
func VerifyPassword(password, encodedHash string) (bool, error) {
	params, err := parsePasswordHash(encodedHash)
	if err != nil {
		return false, err
	}

	release := acquireArgon2Slot()
	defer release()

	derived := argon2.IDKey([]byte(password), params.salt, params.time, params.memory, params.threads, uint32(len(params.key)))

	return subtle.ConstantTimeCompare(derived, params.key) == 1, nil
}

func parsePasswordHash(encodedHash string) (passwordHashParams, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[0] != "" {
		return passwordHashParams{}, fmt.Errorf("%w: invalid format", ErrMalformedHash)
	}

	if parts[1] != "argon2id" {
		return passwordHashParams{}, fmt.Errorf("%w: unsupported algorithm", ErrMalformedHash)
	}

	if parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return passwordHashParams{}, fmt.Errorf("%w: unsupported version", ErrMalformedHash)
	}

	memory, timeCost, threads, err := parseArgon2Params(parts[3])
	if err != nil {
		return passwordHashParams{}, err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return passwordHashParams{}, fmt.Errorf("%w: invalid salt", ErrMalformedHash)
	}

	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) == 0 {
		return passwordHashParams{}, fmt.Errorf("%w: invalid key", ErrMalformedHash)
	}

	return passwordHashParams{
		memory:  memory,
		time:    timeCost,
		threads: threads,
		salt:    salt,
		key:     key,
	}, nil
}

func parseArgon2Params(raw string) (uint32, uint32, uint8, error) {
	var (
		memory   uint32
		timeCost uint32
		threads  uint8
		seen     = make(map[string]bool, 3)
	)

	for _, pair := range strings.Split(raw, ",") {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || seen[name] {
			return 0, 0, 0, fmt.Errorf("%w: invalid parameters", ErrMalformedHash)
		}

		seen[name] = true

		switch name {
		case "m":
			parsed, err := strconv.ParseUint(value, 10, 32)
			if err != nil || parsed == 0 {
				return 0, 0, 0, fmt.Errorf("%w: invalid parameters", ErrMalformedHash)
			}

			memory = uint32(parsed)
		case "t":
			parsed, err := strconv.ParseUint(value, 10, 32)
			if err != nil || parsed == 0 {
				return 0, 0, 0, fmt.Errorf("%w: invalid parameters", ErrMalformedHash)
			}

			timeCost = uint32(parsed)
		case "p":
			parsed, err := strconv.ParseUint(value, 10, 8)
			if err != nil || parsed == 0 {
				return 0, 0, 0, fmt.Errorf("%w: invalid parameters", ErrMalformedHash)
			}

			threads = uint8(parsed)
		default:
			return 0, 0, 0, fmt.Errorf("%w: invalid parameters", ErrMalformedHash)
		}
	}

	if len(seen) != 3 {
		return 0, 0, 0, fmt.Errorf("%w: invalid parameters", ErrMalformedHash)
	}

	return memory, timeCost, threads, nil
}

func hashSecret(secret, label string) (string, error) {
	salt := make([]byte, argon2SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate %s salt: %w", label, err)
	}

	release := acquireArgon2Slot()
	defer release()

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
