package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// tokenBytes gives 256 bits of entropy for opaque bearer tokens.
const tokenBytes = 32

// GenerateToken returns a cryptographically random opaque bearer token.
func GenerateToken() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// HashToken returns the lowercase hex SHA-256 hash of a token.
// The token is full-entropy random, so an unkeyed SHA-256 is sufficient
// for storage and indexed lookup; Argon2id is reserved for low-entropy secrets.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}
