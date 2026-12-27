package checkin

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type Status string

const (
	StatusWearingUnderwear    Status = "wearing_underwear"
	StatusNotWearingUnderwear Status = "not_wearing_underwear"
)

const (
	DefaultHistoryLimit = 20
	MaxHistoryLimit     = 100
)

var (
	ErrInvalidStatus   = errors.New("invalid check-in status")
	ErrInvalidUserID   = errors.New("invalid check-in user id")
	ErrInvalidCooldown = errors.New("invalid check-in cooldown")
	ErrCooldownActive  = errors.New("check-in cooldown active")
	ErrNotFound        = errors.New("check-in not found")
	ErrInvalidLimit    = errors.New("invalid check-in history limit")
	ErrInvalidCursor   = errors.New("invalid check-in history cursor")
)

type CooldownError struct {
	RetryAfter time.Duration
}

func (e *CooldownError) Error() string {
	return fmt.Sprintf("%s: retry after %s", ErrCooldownActive, e.RetryAfter)
}

func (e *CooldownError) Unwrap() error { return ErrCooldownActive }

type CheckIn struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Status    Status
	CreatedAt time.Time
}

type CreateCheckInParams struct {
	UserID   uuid.UUID
	Status   Status
	Cooldown time.Duration
}

// LatestState is the latest check-in of a user plus the remaining cooldown.
type LatestState struct {
	CheckIn   CheckIn
	Remaining time.Duration // 0 when the cooldown is not active
}

type HistoryCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

type ListCheckInsParams struct {
	UserID uuid.UUID
	Limit  int
	Cursor *HistoryCursor
}

type HistoryPage struct {
	Items      []CheckIn
	NextCursor *HistoryCursor
}

func ParseStatus(raw string) (Status, error) {
	status := Status(raw)
	switch status {
	case StatusWearingUnderwear, StatusNotWearingUnderwear:
		return status, nil
	default:
		return "", fmt.Errorf("%w: must be %q or %q", ErrInvalidStatus, StatusWearingUnderwear, StatusNotWearingUnderwear)
	}
}

func validateCreateParams(params CreateCheckInParams) error {
	if err := validateUserID(params.UserID); err != nil {
		return err
	}

	if _, err := ParseStatus(string(params.Status)); err != nil {
		return err
	}

	return validateCooldown(params.Cooldown)
}

func validateLatestParams(userID uuid.UUID, cooldown time.Duration) error {
	if err := validateUserID(userID); err != nil {
		return err
	}

	return validateCooldown(cooldown)
}

func validateCooldown(cooldown time.Duration) error {
	if cooldown <= 0 {
		return fmt.Errorf("%w: must be positive", ErrInvalidCooldown)
	}

	return nil
}

func validateUserID(userID uuid.UUID) error {
	if userID == uuid.Nil {
		return fmt.Errorf("%w: must not be nil", ErrInvalidUserID)
	}

	return nil
}

func validateHistoryCursor(cursor *HistoryCursor) error {
	if cursor == nil {
		return nil
	}

	if cursor.CreatedAt.IsZero() {
		return fmt.Errorf("%w: created_at must not be zero", ErrInvalidCursor)
	}

	if cursor.ID == uuid.Nil {
		return fmt.Errorf("%w: id must not be nil", ErrInvalidCursor)
	}

	return nil
}

func validateListCheckInsParams(params ListCheckInsParams) error {
	if err := validateUserID(params.UserID); err != nil {
		return err
	}

	if params.Limit < 1 || params.Limit > MaxHistoryLimit {
		return fmt.Errorf("%w: must be between 1 and %d", ErrInvalidLimit, MaxHistoryLimit)
	}

	return validateHistoryCursor(params.Cursor)
}
