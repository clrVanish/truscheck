package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/checkin"
	"truscheck/internal/db/dbtest"
	"truscheck/internal/session"
)

func newStatsIntegrationRequest(method, target, token string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request
}

func insertStatsIntegrationUser(t *testing.T, ctx context.Context, db *sql.DB, id uuid.UUID, username, city string) {
	t.Helper()

	if err := dbtest.InsertUsersRowWithCity(ctx, db, id.String(), username, city, "password-hash", "recovery-hash"); err != nil {
		t.Fatalf("insert users row (%s): %v", username, err)
	}
}

func insertStatsIntegrationSession(t *testing.T, ctx context.Context, db *sql.DB, userID uuid.UUID, token string, expiresAt time.Time) {
	t.Helper()

	if err := dbtest.InsertSessionRow(ctx, db, userID.String(), auth.HashToken(token), expiresAt.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert session row: %v", err)
	}
}

func insertStatsIntegrationCheckIn(t *testing.T, ctx context.Context, db *sql.DB, userID uuid.UUID, status checkin.Status, createdAt time.Time) {
	t.Helper()

	if err := dbtest.InsertCheckInRowAt(ctx, db, uuid.New(), userID, status, createdAt); err != nil {
		t.Fatalf("insert check-in (%s): %v", status, err)
	}
}

func generateStatsIntegrationToken(t *testing.T) string {
	t.Helper()

	token, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	return token
}

func decodeStatsResponse(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	return payload
}

func TestStatsIntegrationReturnsStatistics(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	token := generateStatsIntegrationToken(t)

	moscowTokenUser := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, moscowTokenUser, "moscow_one", "Москва")
	insertStatsIntegrationSession(t, ctx, db, moscowTokenUser, token, time.Now().Add(time.Hour))
	insertStatsIntegrationCheckIn(t, ctx, db, moscowTokenUser, checkin.StatusNotWearingUnderwear, base)
	insertStatsIntegrationCheckIn(t, ctx, db, moscowTokenUser, checkin.StatusWearingUnderwear, base.Add(time.Second))

	moscowWearing := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, moscowWearing, "moscow_two", "Москва")
	insertStatsIntegrationCheckIn(t, ctx, db, moscowWearing, checkin.StatusWearingUnderwear, base)

	moscowNotWearing := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, moscowNotWearing, "moscow_three", "Москва")
	insertStatsIntegrationCheckIn(t, ctx, db, moscowNotWearing, checkin.StatusNotWearingUnderwear, base)

	for i := 0; i < 7; i++ {
		userID := uuid.New()
		insertStatsIntegrationUser(t, ctx, db, userID, fmt.Sprintf("omsk_%02d", i+1), "Омск")
		insertStatsIntegrationCheckIn(t, ctx, db, userID, checkin.StatusWearingUnderwear, base.Add(time.Duration(i)*time.Second))
	}

	omskNotWearing := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, omskNotWearing, "omsk_08", "Омск")
	insertStatsIntegrationCheckIn(t, ctx, db, omskNotWearing, checkin.StatusWearingUnderwear, base)
	insertStatsIntegrationCheckIn(t, ctx, db, omskNotWearing, checkin.StatusNotWearingUnderwear, base.Add(time.Second))

	for i := 0; i < 2; i++ {
		userID := uuid.New()
		insertStatsIntegrationUser(t, ctx, db, userID, fmt.Sprintf("tula_%02d", i+1), "Тула")
		insertStatsIntegrationCheckIn(t, ctx, db, userID, checkin.StatusWearingUnderwear, base.Add(time.Duration(i)*time.Second))
	}

	tulaWithoutCheckIns := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, tulaWithoutCheckIns, "tula_03", "Тула")

	samaraWithoutCheckIns := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, samaraWithoutCheckIns, "samara_01", "Самара")

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newStatsIntegrationRequest(http.MethodGet, statsPath, token))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}
	if logs.Len() != 0 {
		t.Errorf("logs = %q, want none", logs.String())
	}

	payload := decodeStatsResponse(t, response)
	assertJSONKeys(t, "response", payload,
		"wearing_underwear_percent", "not_wearing_underwear_percent", "users_with_checkins", "cities")
	assertJSONNumber(t, payload, "wearing_underwear_percent", 85)
	assertJSONNumber(t, payload, "not_wearing_underwear_percent", 15)
	assertJSONNumber(t, payload, "users_with_checkins", 13)

	cities, ok := payload["cities"].([]any)
	if !ok {
		t.Fatalf("cities = %T, want array; body = %s", payload["cities"], response.Body.String())
	}

	wantCities := []struct {
		city                       string
		wearingUnderwearPercent    float64
		notWearingUnderwearPercent float64
		usersWithCheckins          float64
	}{
		{city: "Москва", wearingUnderwearPercent: 67, notWearingUnderwearPercent: 33, usersWithCheckins: 3},
		{city: "Омск", wearingUnderwearPercent: 87, notWearingUnderwearPercent: 13, usersWithCheckins: 8},
		{city: "Тула", wearingUnderwearPercent: 100, notWearingUnderwearPercent: 0, usersWithCheckins: 2},
	}
	if len(cities) != len(wantCities) {
		t.Fatalf("cities length = %d, want %d; body = %s", len(cities), len(wantCities), response.Body.String())
	}
	for i, want := range wantCities {
		city, ok := cities[i].(map[string]any)
		if !ok {
			t.Fatalf("cities[%d] = %T, want object", i, cities[i])
		}
		assertJSONKeys(t, fmt.Sprintf("cities[%d]", i), city,
			"city", "wearing_underwear_percent", "not_wearing_underwear_percent", "users_with_checkins")
		if city["city"] != want.city {
			t.Errorf("cities[%d].city = %v, want %q", i, city["city"], want.city)
		}
		assertJSONNumber(t, city, "wearing_underwear_percent", want.wearingUnderwearPercent)
		assertJSONNumber(t, city, "not_wearing_underwear_percent", want.notWearingUnderwearPercent)
		assertJSONNumber(t, city, "users_with_checkins", want.usersWithCheckins)

		wearing := city["wearing_underwear_percent"].(float64)
		notWearing := city["not_wearing_underwear_percent"].(float64)
		if wearing+notWearing != 100 {
			t.Errorf("cities[%d] percentages sum = %v, want 100", i, wearing+notWearing)
		}
	}

	if payload["wearing_underwear_percent"].(float64)+payload["not_wearing_underwear_percent"].(float64) != 100 {
		t.Errorf("country percentages do not sum to 100: %v + %v",
			payload["wearing_underwear_percent"], payload["not_wearing_underwear_percent"])
	}
}

func TestStatsIntegrationEmpty(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	token := generateStatsIntegrationToken(t)
	userID := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, userID, "stats_empty_user", "Москва")
	insertStatsIntegrationSession(t, ctx, db, userID, token, time.Now().Add(time.Hour))

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newStatsIntegrationRequest(http.MethodGet, statsPath, token))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}
	if !strings.Contains(response.Body.String(), `"cities":[]`) {
		t.Errorf("body = %s, want raw empty cities array", response.Body.String())
	}
	if logs.Len() != 0 {
		t.Errorf("logs = %q, want none", logs.String())
	}

	payload := decodeStatsResponse(t, response)
	assertJSONKeys(t, "response", payload,
		"wearing_underwear_percent", "not_wearing_underwear_percent", "users_with_checkins", "cities")
	assertJSONNumber(t, payload, "wearing_underwear_percent", 0)
	assertJSONNumber(t, payload, "not_wearing_underwear_percent", 0)
	assertJSONNumber(t, payload, "users_with_checkins", 0)

	cities, ok := payload["cities"].([]any)
	if !ok {
		t.Fatalf("cities = %T, want array; body = %s", payload["cities"], response.Body.String())
	}
	if len(cities) != 0 {
		t.Errorf("cities length = %d, want 0; body = %s", len(cities), response.Body.String())
	}
}

func TestStatsIntegrationRequiresValidSession(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	userID := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, userID, "stats_session_user", "Москва")

	revokedToken := generateStatsIntegrationToken(t)
	expiredToken := generateStatsIntegrationToken(t)
	unknownToken := generateStatsIntegrationToken(t)

	insertStatsIntegrationSession(t, ctx, db, userID, revokedToken, time.Now().Add(time.Hour))
	insertStatsIntegrationSession(t, ctx, db, userID, expiredToken, time.Now().Add(-time.Hour))

	logoutRequest := newStatsIntegrationRequest(http.MethodPost, logoutPath, revokedToken)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logoutRequest)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d; body = %s", logoutResponse.Code, http.StatusNoContent, logoutResponse.Body.String())
	}

	logLenBefore := logs.Len()

	tests := []struct {
		name  string
		token string
	}{
		{name: "revoked token", token: revokedToken},
		{name: "expired token", token: expiredToken},
		{name: "unknown token", token: unknownToken},
		{name: "missing token", token: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newStatsIntegrationRequest(http.MethodGet, statsPath, tc.token))

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if logs.Len() != logLenBefore {
				t.Errorf("logs after %s = %q, want no new records", tc.name, logs.String()[logLenBefore:])
			}
		})
	}
}

func TestStatsIntegrationQueryRejected(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	token := generateStatsIntegrationToken(t)
	userID := uuid.New()
	insertStatsIntegrationUser(t, ctx, db, userID, "stats_query_user", "Москва")
	insertStatsIntegrationSession(t, ctx, db, userID, token, time.Now().Add(time.Hour))
	insertStatsIntegrationCheckIn(t, ctx, db, userID, checkin.StatusWearingUnderwear, time.Now().Add(-time.Hour))

	for _, target := range []string{statsPath + "?city=Москва", statsPath + "?city=a&city=b"} {
		t.Run(target, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newStatsIntegrationRequest(http.MethodGet, target, token))

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
		})
	}

	if logs.Len() != 0 {
		t.Errorf("logs = %q, want none", logs.String())
	}
}

func TestStatsIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	const (
		username     = "stats_fail_user"
		rawPassword  = "  StatsFailP4ss  "
		passwordMark = "StatsFailP4ss"
	)

	setupHandler := NewHandler(pool, testCheckInCooldown, discardLogger())
	userID := registerLoginTestUser(t, setupHandler, username, rawPassword)
	token := loginIntegrationToken(t, setupHandler, username, rawPassword)
	tokenHash := auth.HashToken(token)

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

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, newStatsHandler(checkin.NewRepository(closedPool), logger))

	response := httptest.NewRecorder()
	protected.ServeHTTP(response, newStatsIntegrationRequest(http.MethodGet, statsPath, token))

	assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
	assertNoSecretLeaks(t, response.Body.String(),
		"closed pool", cfg.Host, dbName,
		token, tokenHash,
		rawPassword, passwordMark,
		username, userID.String(),
		"password_hash", "recovery_code_hash")

	records := decodeLogRecords(t, &logs)
	if len(records) != 1 {
		t.Fatalf("log records = %d, want 1; logs = %s", len(records), logs.String())
	}
	failed := messageRecords(records, "check-in statistics failed")
	if len(failed) != 1 {
		t.Fatalf("check-in statistics failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}
	if failed[0]["level"] != "ERROR" {
		t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
	}
	if errText, ok := failed[0]["error"].(string); !ok || strings.TrimSpace(errText) == "" {
		t.Errorf("error log error = %v, want non-empty string", failed[0]["error"])
	}
	allowedKeys := map[string]bool{"time": true, "level": true, "msg": true, "error": true}
	for key := range failed[0] {
		if !allowedKeys[key] {
			t.Errorf("error log has unexpected attribute %q; logs = %s", key, logs.String())
		}
	}

	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash,
		rawPassword, passwordMark,
		username, userID.String(),
		"password_hash", "recovery_code_hash")
}
