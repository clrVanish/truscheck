package checkin

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestParseStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    Status
		wantErr error
		noEcho  string
	}{
		{
			name: "wearing underwear",
			raw:  "wearing_underwear",
			want: StatusWearingUnderwear,
		},
		{
			name: "not wearing underwear",
			raw:  "not_wearing_underwear",
			want: StatusNotWearingUnderwear,
		},
		{
			name:    "empty",
			raw:     "",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "leading whitespace",
			raw:     " wearing_underwear",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "trailing whitespace",
			raw:     "wearing_underwear ",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "title case",
			raw:     "Wearing_Underwear",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "upper case",
			raw:     "WEARING_UNDERWEAR",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "hyphen instead of underscore",
			raw:     "wearing-underwear",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "true string",
			raw:     "true",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "false string",
			raw:     "false",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "zero string",
			raw:     "0",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "other status",
			raw:     "other",
			wantErr: ErrInvalidStatus,
		},
		{
			name:    "marker status",
			raw:     "status-marker-xyz",
			wantErr: ErrInvalidStatus,
			noEcho:  "status-marker-xyz",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParseStatus(tc.raw)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ParseStatus(%q) error = %v, want nil", tc.raw, err)
				}
				if got != tc.want {
					t.Fatalf("ParseStatus(%q) = %q, want %q", tc.raw, got, tc.want)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ParseStatus(%q) error = %v, want %v", tc.raw, err, tc.wantErr)
			}
			if got != "" {
				t.Errorf("ParseStatus(%q) = %q, want empty status on error", tc.raw, got)
			}
			if tc.noEcho != "" && strings.Contains(err.Error(), tc.noEcho) {
				t.Errorf("ParseStatus(%q) error %q echoes the rejected input", tc.raw, err.Error())
			}
		})
	}
}

func TestValidateCreateParams(t *testing.T) {
	t.Parallel()

	validUserID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")

	tests := []struct {
		name    string
		params  CreateCheckInParams
		wantErr error
	}{
		{
			name: "valid wearing underwear",
			params: CreateCheckInParams{
				UserID: validUserID,
				Status: StatusWearingUnderwear,
			},
		},
		{
			name: "valid not wearing underwear",
			params: CreateCheckInParams{
				UserID: validUserID,
				Status: StatusNotWearingUnderwear,
			},
		},
		{
			name: "nil user id",
			params: CreateCheckInParams{
				UserID: uuid.Nil,
				Status: StatusWearingUnderwear,
			},
			wantErr: ErrInvalidUserID,
		},
		{
			name: "empty status",
			params: CreateCheckInParams{
				UserID: validUserID,
				Status: "",
			},
			wantErr: ErrInvalidStatus,
		},
		{
			name: "unknown status",
			params: CreateCheckInParams{
				UserID: validUserID,
				Status: "wearing_socks",
			},
			wantErr: ErrInvalidStatus,
		},
		{
			name: "nil user id and invalid status validates user id first",
			params: CreateCheckInParams{
				UserID: uuid.Nil,
				Status: "wearing_socks",
			},
			wantErr: ErrInvalidUserID,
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
		})
	}
}
