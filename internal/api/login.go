package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"truscheck/internal/auth"
	"truscheck/internal/session"
	"truscheck/internal/user"
)

const (
	loginPath  = "/api/v1/auth/login"
	logoutPath = "/api/v1/auth/logout"

	// accessTokenTTL is the MVP bearer token lifetime: there are no refresh
	// tokens, and the current session can be revoked with POST /api/v1/auth/logout.
	accessTokenTTL = 24 * time.Hour
)

const (
	msgInvalidCredentials = "invalid credentials"
	msgUnauthorized       = "unauthorized"
)

// dummyPasswordHash is a fixed, non-secret Argon2id PHC value used to keep
// verification cost similar for unknown usernames and wrong passwords.
const dummyPasswordHash = "$argon2id$v=19$m=65536,t=3,p=2$MDEyMzQ1Njc4OWFiY2RlZg$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type userByUsername interface {
	GetByUsername(context.Context, string) (user.User, error)
}

type sessionCreator interface {
	Create(context.Context, session.CreateSessionParams) (session.Session, error)
}

type (
	tokenGenerator   func() (string, error)
	tokenHasher      func(string) string
	passwordVerifier func(password, encodedHash string) (bool, error)
	clock            func() time.Time
)

type loginHandler struct {
	users          userByUsername
	sessions       sessionCreator
	generateToken  tokenGenerator
	hashToken      tokenHasher
	verifyPassword passwordVerifier
	now            clock
	logger         *slog.Logger
}

func newLoginHandler(
	users userByUsername,
	sessions sessionCreator,
	generateToken tokenGenerator,
	hashToken tokenHasher,
	verifyPassword passwordVerifier,
	now clock,
	logger *slog.Logger,
) http.Handler {
	return &loginHandler{
		users:          users,
		sessions:       sessions,
		generateToken:  generateToken,
		hashToken:      hashToken,
		verifyPassword: verifyPassword,
		now:            now,
		logger:         logger,
	}
}

func (h *loginHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, msgUnsupportedMediaType)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	var req loginRequest
	if err := decodeJSONRequest(r, &req); err != nil {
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

	ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
	defer cancel()

	found, err := h.users.GetByUsername(ctx, normalizedUsername)
	if errors.Is(err, user.ErrNotFound) {
		_, _ = h.verifyPassword(req.Password, dummyPasswordHash)
		writeError(w, http.StatusUnauthorized, msgInvalidCredentials)
		return
	}
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	matched, err := h.verifyPassword(req.Password, found.PasswordHash)
	if err != nil {
		h.writeServerError(w, err)
		return
	}
	if !matched {
		writeError(w, http.StatusUnauthorized, msgInvalidCredentials)
		return
	}

	token, err := h.generateToken()
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	tokenHash := h.hashToken(token)
	expiresAt := h.now().UTC().Add(accessTokenTTL)

	if _, err := h.sessions.Create(ctx, session.CreateSessionParams{
		UserID:    found.ID,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	}); err != nil {
		h.writeServerError(w, err)
		return
	}

	h.logger.Info("user logged in",
		"user_id", found.ID.String(),
		"expires_at", expiresAt,
	)

	writeJSON(w, http.StatusOK, loginResponse{
		AccessToken: token,
		ExpiresAt:   expiresAt,
	})
}

func (h *loginHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("user login failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}

type sessionDeleter interface {
	DeleteByTokenHash(context.Context, string) error
}

type logoutHandler struct {
	sessions sessionDeleter
	logger   *slog.Logger
}

func newLogoutHandler(sessions sessionDeleter, logger *slog.Logger) http.Handler {
	return &logoutHandler{
		sessions: sessions,
		logger:   logger,
	}
}

func (h *logoutHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	tokenHash, hashOK := tokenHashFromContext(r.Context())
	if !ok || !hashOK {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
	defer cancel()

	if err := h.sessions.DeleteByTokenHash(ctx, tokenHash); err != nil {
		h.logger.Error("user logout failed", "error", err)
		writeError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	h.logger.Info("user logged out", "user_id", userID.String())

	w.WriteHeader(http.StatusNoContent)
}
