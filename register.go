package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"truscheck/internal/auth"
	"truscheck/internal/user"
)

const (
	registerPath         = "/api/v1/auth/register"
	maxRegisterBodyBytes = 16 << 10
	registerDBTimeout    = 5 * time.Second
)

const (
	msgInvalidRequest       = "invalid request"
	msgUnsupportedMediaType = "unsupported media type"
	msgRequestBodyTooLarge  = "request body too large"
	msgUserAlreadyExists    = "username already exists"
	msgInternalServerError  = "internal server error"
)

var errTrailingJSON = errors.New("unexpected trailing JSON content")

type registerRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type registerResponse struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	City         string    `json:"city"`
	CreatedAt    time.Time `json:"created_at"`
	RecoveryCode string    `json:"recovery_code"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type userCreator interface {
	Create(context.Context, user.CreateUserParams) (user.User, error)
}

type secretHasher func(string) (string, error)

type recoveryCodeGenerator func() (string, error)

type registerHandler struct {
	users                userCreator
	generateRecoveryCode recoveryCodeGenerator
	hashPassword         secretHasher
	hashRecoveryCode     secretHasher
	logger               *slog.Logger
}

func newRegisterHandler(users userCreator, generateRecoveryCode recoveryCodeGenerator, hashPassword secretHasher, hashRecoveryCode secretHasher, logger *slog.Logger) http.Handler {
	return &registerHandler{
		users:                users,
		generateRecoveryCode: generateRecoveryCode,
		hashPassword:         hashPassword,
		hashRecoveryCode:     hashRecoveryCode,
		logger:               logger,
	}
}

func (h *registerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, msgUnsupportedMediaType)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRegisterBodyBytes)

	var req registerRequest

	if err := decodeRegisterRequest(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	normalizedUsername, err := user.NormalizeUsername(req.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	if err := auth.ValidatePassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	recoveryCode, err := h.generateRecoveryCode()
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	recoveryCodeHash, err := h.hashRecoveryCode(recoveryCode)
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	passwordHash, err := h.hashPassword(req.Password)
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), registerDBTimeout)
	defer cancel()

	created, err := h.users.Create(ctx, user.CreateUserParams{
		Username:         normalizedUsername,
		PasswordHash:     passwordHash,
		RecoveryCodeHash: recoveryCodeHash,
	})
	if err != nil {
		h.writeCreateError(w, err)
		return
	}

	h.logger.Info("user registered",
		"user_id", created.ID.String(),
		"created_at", created.CreatedAt.UTC(),
	)

	writeJSON(w, http.StatusCreated, registerResponse{
		ID:           created.ID.String(),
		Username:     created.Username,
		City:         created.City,
		CreatedAt:    created.CreatedAt.UTC(),
		RecoveryCode: recoveryCode,
	})
}

func (h *registerHandler) writeCreateError(w http.ResponseWriter, err error) {
	if errors.Is(err, user.ErrInvalidUsername) ||
		errors.Is(err, user.ErrInvalidPasswordHash) ||
		errors.Is(err, user.ErrInvalidRecoveryCodeHash) {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		writeError(w, http.StatusConflict, msgUserAlreadyExists)
		return
	}

	h.writeServerError(w, err)
}

func (h *registerHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("user registration failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}

func isJSONContentType(header string) bool {
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}

	return mediaType == "application/json"
}

func decodeRegisterRequest(r *http.Request, dst *registerRequest) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		return err
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errTrailingJSON
		}

		return err
	}

	return nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeError(w, http.StatusRequestEntityTooLarge, msgRequestBodyTooLarge)
		return
	}

	writeError(w, http.StatusBadRequest, msgInvalidRequest)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(payload)
}
