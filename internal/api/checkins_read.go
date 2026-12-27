package api

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
)

const (
	currentCheckInPath = "/api/v1/check-ins/current"
	meCheckInsPath     = "/api/v1/me/check-ins"
	queryParamLimit    = "limit"
	queryParamCursor   = "cursor"
	checkInCursorSep   = "|"
)

type checkInHistoryResponse struct {
	Items      []checkInResponse `json:"items"`
	NextCursor *string           `json:"next_cursor"`
}

type currentCheckInResponse struct {
	ID               *string    `json:"id"`
	Status           *string    `json:"status"`
	CreatedAt        *time.Time `json:"created_at"`
	NextAllowedAt    *time.Time `json:"next_allowed_at"`
	RemainingSeconds int64      `json:"remaining_seconds"`
}

type checkInLatestFinder interface {
	Latest(context.Context, uuid.UUID, time.Duration) (checkin.LatestState, error)
}

type currentCheckInHandler struct {
	checkIns checkInLatestFinder
	cooldown time.Duration
	logger   *slog.Logger
}

func newCurrentCheckInHandler(checkIns checkInLatestFinder, cooldown time.Duration, logger *slog.Logger) http.Handler {
	return &currentCheckInHandler{
		checkIns: checkIns,
		cooldown: cooldown,
		logger:   logger,
	}
}

func (h *currentCheckInHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}

	parsed, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(parsed) != 0 {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
	defer cancel()

	state, err := h.checkIns.Latest(ctx, userID, h.cooldown)
	if err != nil {
		if errors.Is(err, checkin.ErrNotFound) {
			writeJSON(w, http.StatusOK, currentCheckInResponse{})
			return
		}

		h.writeServerError(w, err)
		return
	}

	id := state.CheckIn.ID.String()
	status := string(state.CheckIn.Status)
	createdAt := state.CheckIn.CreatedAt.UTC()

	response := currentCheckInResponse{
		ID:        &id,
		Status:    &status,
		CreatedAt: &createdAt,
	}

	if state.Remaining > 0 {
		nextAllowedAt := createdAt.Add(h.cooldown)
		response.NextAllowedAt = &nextAllowedAt
		response.RemainingSeconds = ceilSeconds(state.Remaining)
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *currentCheckInHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("check-in current state failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}

type checkInHistoryLister interface {
	ListByUser(context.Context, checkin.ListCheckInsParams) (checkin.HistoryPage, error)
}

type checkInHistoryHandler struct {
	checkIns checkInHistoryLister
	logger   *slog.Logger
}

func newCheckInHistoryHandler(checkIns checkInHistoryLister, logger *slog.Logger) http.Handler {
	return &checkInHistoryHandler{
		checkIns: checkIns,
		logger:   logger,
	}
}

func (h *checkInHistoryHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}

	limit, cursor, ok := parseCheckInHistoryQuery(r.URL.RawQuery)
	if !ok {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
	defer cancel()

	page, err := h.checkIns.ListByUser(ctx, checkin.ListCheckInsParams{
		UserID: userID,
		Limit:  limit,
		Cursor: cursor,
	})
	if err != nil {
		if errors.Is(err, checkin.ErrInvalidLimit) || errors.Is(err, checkin.ErrInvalidCursor) {
			writeError(w, http.StatusBadRequest, msgInvalidRequest)
			return
		}

		h.writeServerError(w, err)
		return
	}

	items := make([]checkInResponse, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, checkInResponse{
			ID:        item.ID.String(),
			Status:    string(item.Status),
			CreatedAt: item.CreatedAt.UTC(),
		})
	}

	var nextCursor *string
	if page.NextCursor != nil {
		encoded := encodeCheckInCursor(*page.NextCursor)
		nextCursor = &encoded
	}

	writeJSON(w, http.StatusOK, checkInHistoryResponse{
		Items:      items,
		NextCursor: nextCursor,
	})
}

func (h *checkInHistoryHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("check-in history failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}

func parseCheckInHistoryQuery(rawQuery string) (int, *checkin.HistoryCursor, bool) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, nil, false
	}

	for key := range values {
		if key != queryParamLimit && key != queryParamCursor {
			return 0, nil, false
		}
	}

	limit := checkin.DefaultHistoryLimit
	if raw, present := values[queryParamLimit]; present {
		if len(raw) != 1 {
			return 0, nil, false
		}

		parsed, ok := parseHistoryLimit(raw[0])
		if !ok {
			return 0, nil, false
		}

		limit = parsed
	}

	var cursor *checkin.HistoryCursor
	if raw, present := values[queryParamCursor]; present {
		if len(raw) != 1 {
			return 0, nil, false
		}

		parsed, ok := decodeCheckInCursor(raw[0])
		if !ok {
			return 0, nil, false
		}

		cursor = &parsed
	}

	return limit, cursor, true
}

func parseHistoryLimit(raw string) (int, bool) {
	if raw == "" || raw[0] == '0' {
		return 0, false
	}

	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}

	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > checkin.MaxHistoryLimit {
		return 0, false
	}

	return n, true
}

func encodeCheckInCursor(cursor checkin.HistoryCursor) string {
	raw := cursor.CreatedAt.UTC().Format(time.RFC3339Nano) + checkInCursorSep + cursor.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCheckInCursor(encoded string) (checkin.HistoryCursor, bool) {
	if encoded == "" {
		return checkin.HistoryCursor{}, false
	}

	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return checkin.HistoryCursor{}, false
	}

	rawTime, rawID, found := strings.Cut(string(decoded), checkInCursorSep)
	if !found {
		return checkin.HistoryCursor{}, false
	}

	createdAt, err := time.Parse(time.RFC3339Nano, rawTime)
	if err != nil {
		return checkin.HistoryCursor{}, false
	}
	if createdAt.IsZero() {
		return checkin.HistoryCursor{}, false
	}

	id, err := uuid.Parse(rawID)
	if err != nil || id == uuid.Nil {
		return checkin.HistoryCursor{}, false
	}

	cursor := checkin.HistoryCursor{CreatedAt: createdAt.UTC(), ID: id}
	if encodeCheckInCursor(cursor) != encoded {
		return checkin.HistoryCursor{}, false
	}

	return cursor, true
}
