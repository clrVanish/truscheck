package checkin

import (
	"errors"
	"strings"
	"testing"
	"time"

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
				UserID:   validUserID,
				Status:   StatusWearingUnderwear,
				Cooldown: time.Hour,
			},
		},
		{
			name: "valid not wearing underwear",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   StatusNotWearingUnderwear,
				Cooldown: time.Hour,
			},
		},
		{
			name: "nil user id",
			params: CreateCheckInParams{
				UserID:   uuid.Nil,
				Status:   StatusWearingUnderwear,
				Cooldown: time.Hour,
			},
			wantErr: ErrInvalidUserID,
		},
		{
			name: "empty status",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   "",
				Cooldown: time.Hour,
			},
			wantErr: ErrInvalidStatus,
		},
		{
			name: "unknown status",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   "wearing_socks",
				Cooldown: time.Hour,
			},
			wantErr: ErrInvalidStatus,
		},
		{
			name: "nil user id and invalid status validates user id first",
			params: CreateCheckInParams{
				UserID:   uuid.Nil,
				Status:   "wearing_socks",
				Cooldown: time.Hour,
			},
			wantErr: ErrInvalidUserID,
		},
		{
			name: "zero cooldown",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   StatusWearingUnderwear,
				Cooldown: 0,
			},
			wantErr: ErrInvalidCooldown,
		},
		{
			name: "negative cooldown",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   StatusWearingUnderwear,
				Cooldown: -time.Second,
			},
			wantErr: ErrInvalidCooldown,
		},
		{
			name: "nil user id and zero cooldown validates user id first",
			params: CreateCheckInParams{
				UserID:   uuid.Nil,
				Status:   StatusWearingUnderwear,
				Cooldown: 0,
			},
			wantErr: ErrInvalidUserID,
		},
		{
			name: "invalid status and zero cooldown validates status first",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   "wearing_socks",
				Cooldown: 0,
			},
			wantErr: ErrInvalidStatus,
		},
		{
			name: "minimum positive cooldown",
			params: CreateCheckInParams{
				UserID:   validUserID,
				Status:   StatusWearingUnderwear,
				Cooldown: time.Nanosecond,
			},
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

func TestValidateHistoryCursor(t *testing.T) {
	t.Parallel()

	validID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	validTime := time.Date(2026, 12, 27, 10, 11, 12, 123456000, time.UTC)

	tests := []struct {
		name    string
		cursor  *HistoryCursor
		wantErr error
	}{
		{
			name:   "nil cursor",
			cursor: nil,
		},
		{
			name:   "valid cursor",
			cursor: &HistoryCursor{CreatedAt: validTime, ID: validID},
		},
		{
			name:    "zero created at",
			cursor:  &HistoryCursor{ID: validID},
			wantErr: ErrInvalidCursor,
		},
		{
			name:    "nil id",
			cursor:  &HistoryCursor{CreatedAt: validTime},
			wantErr: ErrInvalidCursor,
		},
		{
			name:    "zero time and nil id",
			cursor:  &HistoryCursor{},
			wantErr: ErrInvalidCursor,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateHistoryCursor(tc.cursor)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("validateHistoryCursor() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("validateHistoryCursor() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateListCheckInsParams(t *testing.T) {
	t.Parallel()

	validUserID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	validTime := time.Date(2026, 12, 27, 10, 11, 12, 123456000, time.UTC)
	validCursor := &HistoryCursor{
		CreatedAt: validTime,
		ID:        uuid.MustParse("00000000-0000-4000-8000-000000000001"),
	}
	zeroTimeCursor := &HistoryCursor{
		ID: uuid.MustParse("00000000-0000-4000-8000-000000000001"),
	}
	nilIDCursor := &HistoryCursor{CreatedAt: validTime}

	tests := []struct {
		name    string
		params  ListCheckInsParams
		wantErr error
	}{
		{
			name:   "valid without cursor",
			params: ListCheckInsParams{UserID: validUserID, Limit: DefaultHistoryLimit},
		},
		{
			name:   "valid with cursor",
			params: ListCheckInsParams{UserID: validUserID, Limit: DefaultHistoryLimit, Cursor: validCursor},
		},
		{
			name:   "minimum limit",
			params: ListCheckInsParams{UserID: validUserID, Limit: 1},
		},
		{
			name:   "maximum limit",
			params: ListCheckInsParams{UserID: validUserID, Limit: MaxHistoryLimit},
		},
		{
			name:    "nil user id",
			params:  ListCheckInsParams{Limit: DefaultHistoryLimit},
			wantErr: ErrInvalidUserID,
		},
		{
			name:    "zero limit",
			params:  ListCheckInsParams{UserID: validUserID, Limit: 0},
			wantErr: ErrInvalidLimit,
		},
		{
			name:    "negative limit",
			params:  ListCheckInsParams{UserID: validUserID, Limit: -1},
			wantErr: ErrInvalidLimit,
		},
		{
			name:    "limit above maximum",
			params:  ListCheckInsParams{UserID: validUserID, Limit: MaxHistoryLimit + 1},
			wantErr: ErrInvalidLimit,
		},
		{
			name:    "cursor with zero created at",
			params:  ListCheckInsParams{UserID: validUserID, Limit: DefaultHistoryLimit, Cursor: zeroTimeCursor},
			wantErr: ErrInvalidCursor,
		},
		{
			name:    "cursor with nil id",
			params:  ListCheckInsParams{UserID: validUserID, Limit: DefaultHistoryLimit, Cursor: nilIDCursor},
			wantErr: ErrInvalidCursor,
		},
		{
			name:    "nil user id with invalid limit and cursor validates user id first",
			params:  ListCheckInsParams{Limit: 0, Cursor: zeroTimeCursor},
			wantErr: ErrInvalidUserID,
		},
		{
			name:    "invalid limit with invalid cursor validates limit first",
			params:  ListCheckInsParams{UserID: validUserID, Limit: 0, Cursor: zeroTimeCursor},
			wantErr: ErrInvalidLimit,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateListCheckInsParams(tc.params)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("validateListCheckInsParams() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("validateListCheckInsParams() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestCooldownError(t *testing.T) {
	t.Parallel()

	err := error(&CooldownError{RetryAfter: 90 * time.Second})

	if !errors.Is(err, ErrCooldownActive) {
		t.Errorf("errors.Is(cooldown error, ErrCooldownActive) = false, want true")
	}

	var cooldownErr *CooldownError
	if !errors.As(err, &cooldownErr) {
		t.Fatalf("errors.As(cooldown error, **CooldownError) = false, want true")
	}

	if cooldownErr.RetryAfter != 90*time.Second {
		t.Errorf("CooldownError.RetryAfter = %s, want %s", cooldownErr.RetryAfter, 90*time.Second)
	}

	message := err.Error()
	if !strings.Contains(message, "check-in cooldown active") {
		t.Errorf("CooldownError.Error() = %q, want it to contain %q", message, "check-in cooldown active")
	}
	if !strings.Contains(message, "1m30s") {
		t.Errorf("CooldownError.Error() = %q, want it to contain %q", message, "1m30s")
	}
}
