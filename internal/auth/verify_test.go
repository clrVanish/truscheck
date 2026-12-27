package auth

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

func TestVerifyPasswordMatchesHash(t *testing.T) {
	t.Parallel()

	const (
		password        = "correct horse battery"
		rawPassword     = "  spaced password  "
		trimmedPassword = "spaced password"
	)

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	matched, err := VerifyPassword(password, hash)
	if err != nil {
		t.Fatalf("VerifyPassword(correct password) error = %v", err)
	}
	if !matched {
		t.Fatal("VerifyPassword(correct password) = false, want true")
	}

	matched, err = VerifyPassword("wrong password", hash)
	if err != nil {
		t.Fatalf("VerifyPassword(wrong password) error = %v", err)
	}
	if matched {
		t.Fatal("VerifyPassword(wrong password) = true, want false")
	}

	spacedHash, err := HashPassword(rawPassword)
	if err != nil {
		t.Fatalf("HashPassword(raw spaced password) error = %v", err)
	}

	matched, err = VerifyPassword(rawPassword, spacedHash)
	if err != nil {
		t.Fatalf("VerifyPassword(raw spaced password) error = %v", err)
	}
	if !matched {
		t.Fatal("VerifyPassword(raw spaced password) = false, want true")
	}

	matched, err = VerifyPassword(trimmedPassword, spacedHash)
	if err != nil {
		t.Fatalf("VerifyPassword(trimmed password) error = %v", err)
	}
	if matched {
		t.Fatal("VerifyPassword(trimmed password) = true, want false (VerifyPassword must not trim)")
	}
}

func TestVerifyPasswordUsesParamsFromHash(t *testing.T) {
	t.Parallel()

	const (
		password = "custom params password"
		memory   = 1024
		timeCost = 1
		threads  = 1
	)

	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, 32)

	hash := fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		memory,
		timeCost,
		threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	)

	matched, err := VerifyPassword(password, hash)
	if err != nil {
		t.Fatalf("VerifyPassword(correct password, custom params) error = %v", err)
	}
	if !matched {
		t.Fatal("VerifyPassword(correct password, custom params) = false, want true")
	}

	matched, err = VerifyPassword("other custom params password", hash)
	if err != nil {
		t.Fatalf("VerifyPassword(wrong password, custom params) error = %v", err)
	}
	if matched {
		t.Fatal("VerifyPassword(wrong password, custom params) = true, want false")
	}
}

func TestVerifyPasswordRejectsMalformedHash(t *testing.T) {
	t.Parallel()

	const (
		validSalt = "MDEyMzQ1Njc4OWFiY2RlZg"
		validKey  = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		passMark  = "markP4ssw0rd"
	)

	tests := []struct {
		name string
		hash string
	}{
		{name: "empty", hash: ""},
		{name: "plain text", hash: "not-a-hash"},
		{name: "too few segments", hash: "$argon2id$v=19$m=65536,t=3,p=2$" + validSalt},
		{name: "too many segments", hash: "$argon2id$v=19$m=65536,t=3,p=2$" + validSalt + "$" + validKey + "$extra"},
		{name: "missing leading segment", hash: "argon2id$v=19$m=65536,t=3,p=2$" + validSalt + "$" + validKey},
		{name: "wrong algorithm", hash: "$argon2i$v=19$m=65536,t=3,p=2$" + validSalt + "$" + validKey},
		{name: "wrong version", hash: "$argon2id$v=18$m=65536,t=3,p=2$" + validSalt + "$" + validKey},
		{name: "missing parameter", hash: "$argon2id$v=19$m=65536,t=3$" + validSalt + "$" + validKey},
		{name: "unknown parameter", hash: "$argon2id$v=19$m=65536,t=3,p=2,x=1$" + validSalt + "$" + validKey},
		{name: "repeated parameter", hash: "$argon2id$v=19$m=65536,m=65536,p=2$" + validSalt + "$" + validKey},
		{name: "malformed parameter", hash: "$argon2id$v=19$m=65536,t=3,p$" + validSalt + "$" + validKey},
		{name: "zero memory", hash: "$argon2id$v=19$m=0,t=3,p=2$" + validSalt + "$" + validKey},
		{name: "zero time", hash: "$argon2id$v=19$m=65536,t=0,p=2$" + validSalt + "$" + validKey},
		{name: "zero threads", hash: "$argon2id$v=19$m=65536,t=3,p=0$" + validSalt + "$" + validKey},
		{name: "non numeric memory", hash: "$argon2id$v=19$m=many,t=3,p=2$" + validSalt + "$" + validKey},
		{name: "invalid salt base64", hash: "$argon2id$v=19$m=65536,t=3,p=2$not-base64!!$" + validKey},
		{name: "invalid key base64", hash: "$argon2id$v=19$m=65536,t=3,p=2$" + validSalt + "$not-base64!!"},
		{name: "empty salt", hash: "$argon2id$v=19$m=65536,t=3,p=2$$" + validKey},
		{name: "empty key", hash: "$argon2id$v=19$m=65536,t=3,p=2$" + validSalt + "$"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			matched, err := VerifyPassword(passMark, tc.hash)
			if err == nil {
				t.Fatalf("VerifyPassword() error = nil, want ErrMalformedHash")
			}
			if matched {
				t.Fatal("VerifyPassword() = true, want false for malformed hash")
			}
			if !errors.Is(err, ErrMalformedHash) {
				t.Fatalf("VerifyPassword() error = %v, want ErrMalformedHash", err)
			}
			if strings.Contains(err.Error(), passMark) {
				t.Fatalf("VerifyPassword() error %q echoes the password", err.Error())
			}
		})
	}
}
