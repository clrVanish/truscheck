package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"truscheck/internal/config"
)

type stubSessionDeleter struct {
	calls []string
	err   error
}

func (s *stubSessionDeleter) DeleteByTokenHash(_ context.Context, tokenHash string) error {
	s.calls = append(s.calls, tokenHash)

	return s.err
}

func logoutTestContext(userID *uuid.UUID, tokenHash *string) context.Context {
	ctx := context.Background()

	if userID != nil {
		ctx = context.WithValue(ctx, userIDContextKey{}, *userID)
	}

	if tokenHash != nil {
		ctx = context.WithValue(ctx, tokenHashContextKey{}, *tokenHash)
	}

	return ctx
}

func newLogoutTestRequest(userID *uuid.UUID, tokenHash *string) *http.Request {
	return httptest.NewRequest(http.MethodPost, logoutPath, nil).WithContext(logoutTestContext(userID, tokenHash))
}

func TestLogoutHandlerRevokesToken(t *testing.T) {
	t.Parallel()

	tokenHash := "logout-token-hash-marker"

	userID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	deleter := &stubSessionDeleter{}
	var logs bytes.Buffer

	handler := newLogoutHandler(deleter, newTestLogger(slog.LevelInfo, &logs))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newLogoutTestRequest(&userID, &tokenHash))

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	if response.Body.Len() != 0 {
		t.Errorf("body = %q, want empty", response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "" {
		t.Errorf("Content-Type = %q, want empty", got)
	}
	if len(deleter.calls) != 1 || deleter.calls[0] != tokenHash {
		t.Fatalf("deleter calls = %q, want exactly [%q]", deleter.calls, tokenHash)
	}

	records := decodeLogRecords(t, &logs)
	loggedOut := messageRecords(records, "user logged out")
	if len(loggedOut) != 1 {
		t.Fatalf("user logged out log records = %d, want 1; logs = %s", len(loggedOut), logs.String())
	}
	if loggedOut[0]["level"] != "INFO" {
		t.Errorf("log level = %v, want INFO", loggedOut[0]["level"])
	}
	if loggedOut[0]["user_id"] != userID.String() {
		t.Errorf("log user_id = %v, want %q", loggedOut[0]["user_id"], userID.String())
	}
	if strings.Contains(logs.String(), tokenHash) {
		t.Errorf("logs contain the token hash: %s", logs.String())
	}
}

func TestLogoutHandlerRequiresContext(t *testing.T) {
	t.Parallel()

	userID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	tokenHash := "logout-token-hash-marker"

	tests := []struct {
		name      string
		userID    *uuid.UUID
		tokenHash *string
	}{
		{name: "missing user", userID: nil, tokenHash: &tokenHash},
		{name: "missing token hash", userID: &userID, tokenHash: nil},
		{name: "missing both", userID: nil, tokenHash: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deleter := &stubSessionDeleter{}
			var logs bytes.Buffer

			handler := newLogoutHandler(deleter, newTestLogger(slog.LevelInfo, &logs))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newLogoutTestRequest(tc.userID, tc.tokenHash))

			assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if len(deleter.calls) != 0 {
				t.Errorf("deleter calls = %q, want none", deleter.calls)
			}
		})
	}
}

func TestLogoutHandlerRepositoryError(t *testing.T) {
	t.Parallel()

	tokenHash := "logout-token-hash-marker"

	userID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	deleteErr := errors.New("delete session: closed pool marker")
	deleter := &stubSessionDeleter{err: deleteErr}
	var logs bytes.Buffer

	handler := newLogoutHandler(deleter, newTestLogger(slog.LevelInfo, &logs))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newLogoutTestRequest(&userID, &tokenHash))

	assertMiddlewareJSONError(t, response, http.StatusInternalServerError, "internal server error")
	assertNoSecretLeaks(t, response.Body.String(), "marker", "closed pool", tokenHash)

	records := decodeLogRecords(t, &logs)
	failed := messageRecords(records, "user logout failed")
	if len(failed) != 1 {
		t.Fatalf("user logout failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}
	if failed[0]["level"] != "ERROR" {
		t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
	}
	if failed[0]["error"] != deleteErr.Error() {
		t.Errorf("error log error = %v, want %q", failed[0]["error"], deleteErr.Error())
	}
	if loggedOut := messageRecords(records, "user logged out"); len(loggedOut) != 0 {
		t.Errorf("user logged out log records = %d, want none; logs = %s", len(loggedOut), logs.String())
	}
	if strings.Contains(logs.String(), tokenHash) {
		t.Errorf("logs contain the token hash: %s", logs.String())
	}
}

func TestLogoutRouteAuthAndMethod(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("post without token is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, logoutPath, nil))

		assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		method := method
		t.Run(method+" method not allowed", func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(method, logoutPath, nil))

			if response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
			}
			if allow := response.Header().Get("Allow"); !strings.Contains(allow, http.MethodPost) {
				t.Errorf("Allow header = %q, want POST", allow)
			}
		})
	}

	t.Run("unknown subpath", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, logoutPath+"/extra", nil))

		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
		}
	})

	t.Run("health remains reachable", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, healthPath, nil))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
		}
	})
}
