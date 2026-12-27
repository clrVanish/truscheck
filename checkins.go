package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"truscheck/internal/checkin"
)

const checkInsPath = "/api/v1/check-ins"

type checkInRequest struct {
	Status string `json:"status"`
}

type checkInResponse struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type checkInCreator interface {
	Create(context.Context, checkin.CreateCheckInParams) (checkin.CheckIn, error)
}

type checkInHandler struct {
	checkIns checkInCreator
	logger   *slog.Logger
}

func newCheckInHandler(checkIns checkInCreator, logger *slog.Logger) http.Handler {
	return &checkInHandler{
		checkIns: checkIns,
		logger:   logger,
	}
}

func (h *checkInHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}

	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, msgUnsupportedMediaType)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	var req checkInRequest
	if err := decodeJSONRequest(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	status, err := checkin.ParseStatus(req.Status)
	if err != nil {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
	defer cancel()

	created, err := h.checkIns.Create(ctx, checkin.CreateCheckInParams{
		UserID: userID,
		Status: status,
	})
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	h.logger.Info("check-in created",
		"check_in_id", created.ID.String(),
		"user_id", created.UserID.String(),
		"status", string(created.Status),
		"created_at", created.CreatedAt.UTC(),
	)

	writeJSON(w, http.StatusCreated, checkInResponse{
		ID:        created.ID.String(),
		Status:    string(created.Status),
		CreatedAt: created.CreatedAt.UTC(),
	})
}

func (h *checkInHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("check-in creation failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}
