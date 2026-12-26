package auth

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
)

const recoveryCodeBytes = 20

var ErrInvalidRecoveryCode = errors.New("invalid recovery code")

func GenerateRecoveryCode() (string, error) {
	raw := make([]byte, recoveryCodeBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate recovery code: %w", err)
	}

	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

func HashRecoveryCode(code string) (string, error) {
	if strings.TrimSpace(code) == "" {
		return "", fmt.Errorf("%w: must not be empty", ErrInvalidRecoveryCode)
	}

	return hashSecret(code, "recovery code")
}
