package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/config"
	"truscheck/internal/user"
)

const (
	testCurrentUserPasswordMarker     = "CurrentUserPasswordMarker"
	testCurrentUserPasswordHashMarker = "CURRENT_USER_PASSWORD_HASH_MARKER"
	testCurrentUserRecoveryHashMarker = "CURRENT_USER_RECOVERY_HASH_MARKER"
)

var (
	testCurrentUserID        = uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	testCurrentUserOtherID   = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	testCurrentUserCreatedAt = time.Date(2026, 12, 26, 15, 4, 5, 123456789, time.UTC)
)

type stubCurrentUserFinder struct {
	calls   []uuid.UUID
	profile user.User
	err     error
}

func (s *stubCurrentUserFinder) GetByID(_ context.Context, id uuid.UUID) (user.User, error) {
	s.calls = append(s.calls, id)

	return s.profile, s.err
}

func testCurrentUserProfile(id uuid.UUID, username, city string, createdAt time.Time) user.User {
	return user.User{
		ID:               id,
		Username:         username,
		City:             city,
		PasswordHash:     testCurrentUserPasswordHashMarker,
		RecoveryCodeHash: testCurrentUserRecoveryHashMarker,
		CreatedAt:        createdAt,
	}
}

func TestCurrentUserHandlerSuccess(t *testing.T) {
	t.Parallel()

	nonUTCLocation := time.FixedZone("UTC+3", 3*60*60)
	nonUTCCreatedAt := time.Date(2026, 12, 26, 18, 4, 5, 123456789, nonUTCLocation)

	tests := []struct {
		name             string
		profileID        uuid.UUID
		target           string
		username         string
		city             string
		createdAt        time.Time
		wantAbsentInBody []string
	}{
		{
			name:      "UTC profile",
			profileID: testCurrentUserID,
			target:    mePath,
			username:  "alice_01",
			city:      "Другой",
			createdAt: testCurrentUserCreatedAt,
		},
		{
			name:      "non-UTC profile is returned in UTC with empty query",
			profileID: testCurrentUserID,
			target:    mePath + "?",
			username:  "alice_02",
			city:      "Москва",
			createdAt: nonUTCCreatedAt,
		},
		{
			name:             "id is taken from auth context",
			profileID:        testCurrentUserOtherID,
			target:           mePath,
			username:         "alice_03",
			city:             "Другой",
			createdAt:        testCurrentUserCreatedAt,
			wantAbsentInBody: []string{testCurrentUserOtherID.String()},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCurrentUserFinder{
				profile: testCurrentUserProfile(tc.profileID, tc.username, tc.city, tc.createdAt),
			}
			var logs bytes.Buffer
			handler := newCurrentUserHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, tc.target, &testCurrentUserID))

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			wantKeys := map[string]bool{"id": true, "username": true, "city": true, "created_at": true}
			if len(payload) != len(wantKeys) {
				t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
			}
			for key := range wantKeys {
				if _, ok := payload[key]; !ok {
					t.Errorf("response missing key %q; body = %s", key, response.Body.String())
				}
			}

			if payload["id"] != testCurrentUserID.String() {
				t.Errorf("response id = %v, want context user id %q", payload["id"], testCurrentUserID.String())
			}
			if payload["username"] != tc.username {
				t.Errorf("response username = %v, want %q", payload["username"], tc.username)
			}
			if payload["city"] != tc.city {
				t.Errorf("response city = %v, want %q", payload["city"], tc.city)
			}

			rawCreatedAt, ok := payload["created_at"].(string)
			if !ok {
				t.Fatalf("response created_at = %v, want string", payload["created_at"])
			}
			createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
			if err != nil {
				t.Fatalf("response created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
			}
			if !createdAt.Equal(tc.createdAt) {
				t.Errorf("response created_at = %v, want %v", createdAt, tc.createdAt)
			}
			if createdAt.Location() != time.UTC || !strings.HasSuffix(rawCreatedAt, "Z") {
				t.Errorf("response created_at = %q, want UTC with Z suffix", rawCreatedAt)
			}

			if len(stub.calls) != 1 {
				t.Fatalf("GetByID calls = %d, want 1", len(stub.calls))
			}
			if stub.calls[0] != testCurrentUserID {
				t.Errorf("GetByID user id = %v, want %v", stub.calls[0], testCurrentUserID)
			}

			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}

			assertNoSecretLeaks(t, response.Body.String(),
				testCurrentUserPasswordHashMarker, testCurrentUserRecoveryHashMarker,
				testCurrentUserPasswordMarker, "password_hash", "recovery_code_hash", "password", "hash")
			assertNoSecretLeaks(t, response.Body.String(), tc.wantAbsentInBody...)
			assertNoSecretLeaks(t, logs.String(),
				testCurrentUserPasswordHashMarker, testCurrentUserRecoveryHashMarker,
				testCurrentUserPasswordMarker, "password_hash", "recovery_code_hash")
		})
	}
}

func TestCurrentUserHandlerRequiresUserFromContext(t *testing.T) {
	t.Parallel()

	nilUserID := uuid.Nil
	tests := []struct {
		name   string
		userID *uuid.UUID
	}{
		{name: "missing context user", userID: nil},
		{name: "nil uuid context user", userID: &nilUserID},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCurrentUserFinder{
				profile: testCurrentUserProfile(testCurrentUserID, "alice_01", "Другой", testCurrentUserCreatedAt),
			}
			var logs bytes.Buffer
			handler := newCurrentUserHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, mePath, tc.userID))

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if len(stub.calls) != 0 {
				t.Errorf("GetByID calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
			assertNoSecretLeaks(t, response.Body.String(),
				"alice_01", "Другой", testCurrentUserID.String(),
				testCurrentUserPasswordHashMarker, testCurrentUserRecoveryHashMarker)
		})
	}
}

func TestCurrentUserHandlerRejectsQueryParameters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		rawQuery  string
		noLeakAny []string
	}{
		{name: "user_id", rawQuery: "user_id=" + testCurrentUserOtherID.String(), noLeakAny: []string{testCurrentUserOtherID.String()}},
		{name: "limit", rawQuery: "limit=1", noLeakAny: []string{"limit"}},
		{name: "cursor", rawQuery: "cursor=x", noLeakAny: []string{"cursor"}},
		{name: "unknown", rawQuery: "foo=bar", noLeakAny: []string{"foo", "bar"}},
		{name: "repeated", rawQuery: "foo=1&foo=2", noLeakAny: []string{"foo"}},
		{name: "malformed escape", rawQuery: "%zz", noLeakAny: []string{"%zz"}},
		{name: "semicolon", rawQuery: "foo=1;bar=2", noLeakAny: []string{"foo", "bar"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCurrentUserFinder{
				profile: testCurrentUserProfile(testCurrentUserID, "alice_01", "Другой", testCurrentUserCreatedAt),
			}
			var logs bytes.Buffer
			handler := newCurrentUserHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			request := newReadRequest(http.MethodGet, mePath, &testCurrentUserID)
			request.URL.RawQuery = tc.rawQuery
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if len(stub.calls) != 0 {
				t.Errorf("GetByID calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
			assertNoSecretLeaks(t, response.Body.String(), tc.noLeakAny...)
			assertNoSecretLeaks(t, logs.String(), tc.noLeakAny...)
			assertNoSecretLeaks(t, response.Body.String(),
				"alice_01", "Другой", testCurrentUserID.String(),
				testCurrentUserPasswordHashMarker, testCurrentUserRecoveryHashMarker)
		})
	}

	t.Run("empty query is accepted", func(t *testing.T) {
		t.Parallel()

		stub := &stubCurrentUserFinder{
			profile: testCurrentUserProfile(testCurrentUserID, "alice_01", "Другой", testCurrentUserCreatedAt),
		}
		var logs bytes.Buffer
		handler := newCurrentUserHandler(stub, newTestLogger(slog.LevelInfo, &logs))

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, mePath+"?", &testCurrentUserID))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
		if len(stub.calls) != 1 {
			t.Errorf("GetByID calls = %d, want 1", len(stub.calls))
		}
		if strings.TrimSpace(logs.String()) != "" {
			t.Errorf("logs = %q, want none", logs.String())
		}
	})
}

func TestCurrentUserHandlerRepositoryError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		err          error
		noLeakInBody []string
	}{
		{
			name:         "generic error",
			err:          errors.New("generic failure marker"),
			noLeakInBody: []string{"generic failure marker"},
		},
		{
			name:         "deadline exceeded",
			err:          fmt.Errorf("get user by id: %w", context.DeadlineExceeded),
			noLeakInBody: []string{"deadline", "get user by id"},
		},
		{
			name:         "wrapped not found",
			err:          fmt.Errorf("get user by id: %w", user.ErrNotFound),
			noLeakInBody: []string{"user not found", "get user by id"},
		},
		{
			name:         "closed pool with db details",
			err:          errors.New("closed pool: db-secret-marker host=127.0.0.1 db=postgres"),
			noLeakInBody: []string{"closed pool", "db-secret-marker", "127.0.0.1", "postgres"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCurrentUserFinder{
				profile: testCurrentUserProfile(testCurrentUserID, "profile-username-marker", "profile-city-marker", testCurrentUserCreatedAt),
				err:     tc.err,
			}
			var logs bytes.Buffer
			handler := newCurrentUserHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, mePath, &testCurrentUserID))

			assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
			if len(stub.calls) != 1 {
				t.Fatalf("GetByID calls = %d, want 1", len(stub.calls))
			}
			if stub.calls[0] != testCurrentUserID {
				t.Errorf("GetByID user id = %v, want %v", stub.calls[0], testCurrentUserID)
			}

			assertNoSecretLeaks(t, response.Body.String(), tc.noLeakInBody...)
			assertNoSecretLeaks(t, response.Body.String(),
				"profile-username-marker", "profile-city-marker",
				testCurrentUserID.String(),
				testCurrentUserCreatedAt.Format(time.RFC3339Nano),
				testCurrentUserPasswordMarker,
				testCurrentUserPasswordHashMarker, testCurrentUserRecoveryHashMarker,
				"password_hash", "recovery_code_hash")

			records := decodeLogRecords(t, &logs)
			if len(records) != 1 {
				t.Fatalf("log records = %d, want 1; logs = %s", len(records), logs.String())
			}
			failed := messageRecords(records, "current user failed")
			if len(failed) != 1 {
				t.Fatalf("current user failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if failed[0]["error"] != tc.err.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], tc.err.Error())
			}
			allowedKeys := map[string]bool{"time": true, "level": true, "msg": true, "error": true}
			for key := range failed[0] {
				if !allowedKeys[key] {
					t.Errorf("error log has unexpected attribute %q; logs = %s", key, logs.String())
				}
			}
			for key := range allowedKeys {
				if _, ok := failed[0][key]; !ok {
					t.Errorf("error log missing attribute %q; logs = %s", key, logs.String())
				}
			}

			assertNoSecretLeaks(t, logs.String(),
				testCurrentUserPasswordMarker,
				testCurrentUserPasswordHashMarker, testCurrentUserRecoveryHashMarker,
				"password_hash", "recovery_code_hash",
				"profile-username-marker", "profile-city-marker",
				testCurrentUserID.String(),
				testCurrentUserCreatedAt.Format(time.RFC3339Nano))
		})
	}
}

func TestMeRouteAuthAndMethod(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("get without authorization is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, mePath, nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("authorization precedes query validation", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, mePath+"?user_id="+testCurrentUserOtherID.String(), nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method+" method not allowed", func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(method, mePath, nil))

			if response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusMethodNotAllowed, response.Body.String())
			}
			if allow := response.Header().Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("Allow header = %q, want %q", allow, "GET, HEAD")
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
			if body := response.Body.String(); !strings.Contains(body, "Method Not Allowed") {
				t.Errorf("body = %q, want ServeMux plain-text method error", body)
			}
		})
	}

	for _, target := range []string{mePath + "/unknown", mePath + "/"} {
		t.Run("unknown subroute "+target, func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, target, nil))

			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusNotFound, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
		})
	}

	t.Run("me check-ins route stays protected", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("health route remains reachable", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, healthPath, nil))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
	})
}
