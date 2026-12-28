package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/user"
)

const mePath = "/api/v1/me"

type currentUserResponse struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	City      string    `json:"city"`
	CreatedAt time.Time `json:"created_at"`
}

type currentUserFinder interface {
	GetByID(context.Context, uuid.UUID) (user.User, error)
}

type currentUserHandler struct {
	users  currentUserFinder
	logger *slog.Logger
}

func newCurrentUserHandler(users currentUserFinder, logger *slog.Logger) http.Handler {
	return &currentUserHandler{
		users:  users,
		logger: logger,
	}
}

func (h *currentUserHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

	profile, err := h.users.GetByID(ctx, userID)
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, currentUserResponse{
		ID:        userID.String(),
		Username:  profile.Username,
		City:      profile.City,
		CreatedAt: profile.CreatedAt.UTC(),
	})
}

func (h *currentUserHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("current user failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}
