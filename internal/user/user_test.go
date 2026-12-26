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

func TestNormalizeEmail(t *testing.T) {
	t.Parallel()

	email254 := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	email255 := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 62)
	if len(email254) != 254 || len(email255) != 255 {
		t.Fatalf("test fixture lengths = %d/%d, want 254/255", len(email254), len(email255))
	}

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "simple", input: "user@example.com", want: "user@example.com"},
		{name: "uppercase lowercased", input: "User@Example.COM", want: "user@example.com"},
		{name: "surrounding whitespace trimmed", input: "  User@Example.COM  ", want: "user@example.com"},
		{name: "apostrophe local part", input: "o'brien@example.com", want: "o'brien@example.com"},
		{name: "plus tag", input: "user+tag@sub.example.com", want: "user+tag@sub.example.com"},
		{name: "maximum length", input: email254, want: email254},
		{name: "empty", input: "", wantErr: true},
		{name: "missing at", input: "user.example.com", wantErr: true},
		{name: "missing domain", input: "user@", wantErr: true},
		{name: "missing local", input: "@example.com", wantErr: true},
		{name: "display name", input: "User <user@example.com>", wantErr: true},
		{name: "internal whitespace", input: "user name@example.com", wantErr: true},
		{name: "non-ascii local", input: "Гј@example.com", wantErr: true},
		{name: "non-ascii domain", input: "user@Гјexample.com", wantErr: true},
		{name: "quoted local part", input: `"user"@example.com`, wantErr: true},
		{name: "domain literal", input: "user@[127.0.0.1]", wantErr: true},
		{name: "backslash", input: `user\name@example.com`, wantErr: true},
		{name: "too long", input: email255, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := NormalizeEmail(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeEmail(%q) error = nil, want error", tc.input)
				}
				if !errors.Is(err, ErrInvalidEmail) {
					t.Fatalf("NormalizeEmail(%q) error = %v, want ErrInvalidEmail", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeEmail(%q) error = %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeEmail(%q) = %q, want %q", tc.input, got, tc.want)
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

func TestUserJSONOmitsPasswordHash(t *testing.T) {
	t.Parallel()

	const secretHash = "secret-hash-marker"

	u := User{
		ID:           uuid.New(),
		Username:     "alice",
		Email:        "alice@example.com",
		PasswordHash: secretHash,
		CreatedAt:    time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
	}

	data, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("json.Marshal(User) error = %v", err)
	}
	if strings.Contains(string(data), secretHash) {
		t.Fatalf("json.Marshal(User) contains password hash: %s", data)
	}
	if strings.Contains(string(data), "PasswordHash") {
		t.Fatalf("json.Marshal(User) contains PasswordHash field: %s", data)
	}
	if !strings.Contains(string(data), "alice@example.com") {
		t.Fatalf("json.Marshal(User) missing expected fields: %s", data)
	}
}
