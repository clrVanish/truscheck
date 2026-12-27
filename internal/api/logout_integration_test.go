package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/db/dbtest"
	"truscheck/internal/session"
)

func TestLogoutIntegrationRevokesToken(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const rawPassword = "  LogoutP4ss  "

	registerLoginTestUser(t, handler, "logout_user_one", rawPassword)
	tokenOne := loginIntegrationToken(t, handler, "logout_user_one", rawPassword)

	registerLoginTestUser(t, handler, "logout_user_two", rawPassword)
	tokenTwo := loginIntegrationToken(t, handler, "logout_user_two", rawPassword)

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 2 {
		t.Fatalf("sessions row count before logout = %d, want 2", got)
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, logoutPath, nil)
	logoutRequest.Header.Set("Authorization", "Bearer "+tokenOne)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logoutRequest)

	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d; body = %s", logoutResponse.Code, http.StatusNoContent, logoutResponse.Body.String())
	}
	if logoutResponse.Body.Len() != 0 {
		t.Errorf("logout body = %q, want empty", logoutResponse.Body.String())
	}
	if got := logoutResponse.Header().Get("Content-Type"); got != "" {
		t.Errorf("logout Content-Type = %q, want empty", got)
	}

	var tokenOneRows int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE token_hash = $1", auth.HashToken(tokenOne)).Scan(&tokenOneRows); err != nil {
		t.Fatalf("count sessions by token hash: %v", err)
	}
	if tokenOneRows != 0 {
		t.Errorf("sessions rows for logged-out token = %d, want 0", tokenOneRows)
	}
	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count after logout = %d, want 1", got)
	}

	reuseRequest := httptest.NewRequest(http.MethodGet, currentCheckInPath, nil)
	reuseRequest.Header.Set("Authorization", "Bearer "+tokenOne)
	reuseResponse := httptest.NewRecorder()
	handler.ServeHTTP(reuseResponse, reuseRequest)
	assertMiddlewareJSONError(t, reuseResponse, http.StatusUnauthorized, "unauthorized")

	secondLogoutRequest := httptest.NewRequest(http.MethodPost, logoutPath, nil)
	secondLogoutRequest.Header.Set("Authorization", "Bearer "+tokenOne)
	secondLogoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondLogoutResponse, secondLogoutRequest)
	assertMiddlewareJSONError(t, secondLogoutResponse, http.StatusUnauthorized, "unauthorized")

	otherRequest := httptest.NewRequest(http.MethodGet, currentCheckInPath, nil)
	otherRequest.Header.Set("Authorization", "Bearer "+tokenTwo)
	otherResponse := httptest.NewRecorder()
	handler.ServeHTTP(otherResponse, otherRequest)

	if otherResponse.Code != http.StatusOK {
		t.Fatalf("other user's current state status = %d, want %d; body = %s", otherResponse.Code, http.StatusOK, otherResponse.Body.String())
	}

	records := decodeLogRecords(t, &logs)
	if loggedOut := messageRecords(records, "user logged out"); len(loggedOut) != 1 {
		t.Errorf("user logged out log records = %d, want 1; logs = %s", len(loggedOut), logs.String())
	}
	assertNoSecretLeaks(t, logs.String(),
		tokenOne, tokenTwo, auth.HashToken(tokenOne), auth.HashToken(tokenTwo),
		"LogoutP4ss", "logout_user_one", "logout_user_two")
}

func TestLogoutIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	const rawPassword = "  LogoutFailP4ss  "

	setupHandler := NewHandler(pool, testCheckInCooldown, discardLogger())
	registerLoginTestUser(t, setupHandler, "logout_fail_user", rawPassword)
	token := loginIntegrationToken(t, setupHandler, "logout_fail_user", rawPassword)

	var dbName string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("query current database: %v", err)
	}
	closedPool, err := pgxpool.New(ctx, dbtest.DSN(cfg, dbName))
	if err != nil {
		t.Fatalf("open second pgxpool: %v", err)
	}
	if err := closedPool.Ping(ctx); err != nil {
		closedPool.Close()
		t.Fatalf("ping second pgxpool: %v", err)
	}
	closedPool.Close()

	countBefore := dbtest.CountSessionsRows(t, ctx, db)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, newLogoutHandler(session.NewRepository(closedPool), logger))

	request := httptest.NewRequest(http.MethodPost, logoutPath, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	protected.ServeHTTP(response, request)

	assertMiddlewareJSONError(t, response, http.StatusInternalServerError, "internal server error")
	assertNoSecretLeaks(t, response.Body.String(),
		"closed pool", cfg.Host, dbName, token, auth.HashToken(token), rawPassword, "logout_fail_user")

	if got := dbtest.CountSessionsRows(t, ctx, db); got != countBefore {
		t.Errorf("sessions row count = %d, want %d", got, countBefore)
	}

	records := decodeLogRecords(t, &logs)
	failed := messageRecords(records, "user logout failed")
	if len(failed) != 1 {
		t.Fatalf("user logout failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}
	if failed[0]["level"] != "ERROR" {
		t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
	}
	if errText, ok := failed[0]["error"].(string); !ok || strings.TrimSpace(errText) == "" {
		t.Errorf("error log error = %v, want non-empty string", failed[0]["error"])
	}
	if loggedOut := messageRecords(records, "user logged out"); len(loggedOut) != 0 {
		t.Errorf("user logged out log records = %d, want none; logs = %s", len(loggedOut), logs.String())
	}
	assertNoSecretLeaks(t, logs.String(), token, auth.HashToken(token), rawPassword, "logout_fail_user")
}
