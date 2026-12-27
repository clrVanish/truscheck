package session

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidateCreateParams(t *testing.T) {
	t.Parallel()

	validParams := CreateSessionParams{
		UserID:    uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60"),
		TokenHash: "sha256-hash-value",
		ExpiresAt: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
	}

	tests := []struct {
		name    string
		params  CreateSessionParams
		wantErr error
	}{
		{
			name:    "valid params",
			params:  validParams,
			wantErr: nil,
		},
		{
			name: "nil user id",
			params: CreateSessionParams{
				UserID:    uuid.Nil,
				TokenHash: validParams.TokenHash,
				ExpiresAt: validParams.ExpiresAt,
			},
			wantErr: ErrInvalidUserID,
		},
		{
			name: "empty token hash",
			params: CreateSessionParams{
				UserID:    validParams.UserID,
				TokenHash: "",
				ExpiresAt: validParams.ExpiresAt,
			},
			wantErr: ErrInvalidTokenHash,
		},
		{
			name: "whitespace only token hash",
			params: CreateSessionParams{
				UserID:    validParams.UserID,
				TokenHash: " \t\n",
				ExpiresAt: validParams.ExpiresAt,
			},
			wantErr: ErrInvalidTokenHash,
		},
		{
			name: "zero expires at",
			params: CreateSessionParams{
				UserID:    validParams.UserID,
				TokenHash: validParams.TokenHash,
				ExpiresAt: time.Time{},
			},
			wantErr: ErrInvalidExpiresAt,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateCreateParams(tc.params)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("validateCreateParams() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("validateCreateParams() error = %v, want %v", err, tc.wantErr)
			}
			if errors.Is(tc.wantErr, ErrInvalidTokenHash) {
				if strings.Contains(err.Error(), "\t") || strings.Contains(err.Error(), "\n") {
					t.Fatalf("validateCreateParams() error %q echoes the token hash", err.Error())
				}
			}
		})
	}
}

func TestValidateTokenHash(t *testing.T) {
	t.Parallel()

	if err := validateTokenHash("sha256-hash-value"); err != nil {
		t.Fatalf("validateTokenHash(valid) error = %v", err)
	}

	for _, hash := range []string{"", " \t\n"} {
		err := validateTokenHash(hash)
		if !errors.Is(err, ErrInvalidTokenHash) {
			t.Fatalf("validateTokenHash(%q) error = %v, want ErrInvalidTokenHash", hash, err)
		}
		if strings.Contains(err.Error(), "\t") || strings.Contains(err.Error(), "\n") {
			t.Fatalf("validateTokenHash(%q) error %q echoes the token hash", hash, err.Error())
		}
	}
}
