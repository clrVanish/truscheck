package user

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalizeUsername(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "simple", input: "alice", want: "alice"},
		{name: "uppercase lowercased", input: "Alice", want: "alice"},
		{name: "trimmed and lowercased", input: "  Bob_1  ", want: "bob_1"},
		{name: "minimum length", input: "abc", want: "abc"},
		{name: "maximum length", input: strings.Repeat("a", 32), want: strings.Repeat("a", 32)},
		{name: "digits and underscore", input: "user_123", want: "user_123"},
		{name: "empty", input: "", wantErr: true},
		{name: "too short", input: "ab", wantErr: true},
		{name: "too long", input: strings.Repeat("a", 33), wantErr: true},
		{name: "hyphen rejected", input: "ab-cd", wantErr: true},
		{name: "dot rejected", input: "ab.cd", wantErr: true},
		{name: "internal space rejected", input: "ab cd", wantErr: true},
		{name: "unicode rejected", input: "Р°Р±РІ", wantErr: true},
		{name: "symbol rejected", input: "abc!", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := NormalizeUsername(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeUsername(%q) error = nil, want error", tc.input)
				}
				if !errors.Is(err, ErrInvalidUsername) {
					t.Fatalf("NormalizeUsername(%q) error = %v, want ErrInvalidUsername", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeUsername(%q) error = %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeUsername(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestValidatePasswordHash(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		hash    string
		wantErr bool
	}{
		{name: "valid hash", hash: "$2b$10$abcdefghijklmnopqrstuv", wantErr: false},
		{name: "valid opaque hash", hash: "not-a-real-hash", wantErr: false},
		{name: "empty", hash: "", wantErr: true},
		{name: "whitespace only", hash: " \t\n", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validatePasswordHash(tc.hash)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("validatePasswordHash(%q) error = nil, want error", tc.hash)
				}
				if !errors.Is(err, ErrInvalidPasswordHash) {
					t.Fatalf("validatePasswordHash(%q) error = %v, want ErrInvalidPasswordHash", tc.hash, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("validatePasswordHash(%q) error = %v", tc.hash, err)
			}
		})
	}
}

func TestValidateRecoveryCodeHash(t *testing.T) {
	t.Parallel()

	const marker = "recovery-marker"

	tests := []struct {
		name    string
		hash    string
		wantErr bool
	}{
		{name: "valid hash", hash: "$argon2id$v=19$m=65536,t=3,p=2$abcdefghijklmnopqrstuv$abcdefghijklmnopqrstuv", wantErr: false},
		{name: "valid opaque hash", hash: "not-a-real-hash", wantErr: false},
		{name: "empty", hash: "", wantErr: true},
		{name: "whitespace only", hash: " \t\n", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateRecoveryCodeHash(tc.hash)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("validateRecoveryCodeHash(%q) error = nil, want error", tc.hash)
				}
				if !errors.Is(err, ErrInvalidRecoveryCodeHash) {
					t.Fatalf("validateRecoveryCodeHash(%q) error = %v, want ErrInvalidRecoveryCodeHash", tc.hash, err)
				}
				if strings.Contains(err.Error(), marker) {
					t.Fatalf("validateRecoveryCodeHash error %q echoes the hash", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("validateRecoveryCodeHash(%q) error = %v", tc.hash, err)
			}
		})
	}
}

func TestUserJSONOmitsHashFields(t *testing.T) {
	t.Parallel()

	const (
		passwordHashMarker     = "secret-password-hash-marker"
		recoveryCodeHashMarker = "secret-recovery-hash-marker"
	)

	u := User{
		ID:               uuid.New(),
		Username:         "alice",
		City:             "Другой",
		PasswordHash:     passwordHashMarker,
		RecoveryCodeHash: recoveryCodeHashMarker,
		CreatedAt:        time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
	}

	data, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("json.Marshal(User) error = %v", err)
	}
	text := string(data)
	for _, forbidden := range []string{
		passwordHashMarker,
		recoveryCodeHashMarker,
		"PasswordHash",
		"RecoveryCodeHash",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("json.Marshal(User) contains %q: %s", forbidden, text)
		}
	}
	for _, expected := range []string{"alice", "Другой"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("json.Marshal(User) missing expected field %q: %s", expected, text)
		}
	}
}
