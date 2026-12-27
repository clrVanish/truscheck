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

var (
	ErrInvalidStatus   = errors.New("invalid check-in status")
	ErrInvalidUserID   = errors.New("invalid check-in user id")
	ErrInvalidCooldown = errors.New("invalid check-in cooldown")
	ErrCooldownActive  = errors.New("check-in cooldown active")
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
	if params.UserID == uuid.Nil {
		return fmt.Errorf("%w: must not be nil", ErrInvalidUserID)
	}

	if _, err := ParseStatus(string(params.Status)); err != nil {
		return err
	}

	if params.Cooldown <= 0 {
		return fmt.Errorf("%w: must be positive", ErrInvalidCooldown)
	}

	return nil
}
