package api

import (
	"bytes"
	"encoding/json"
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

type checkInIntegrationCreated struct {
	id        uuid.UUID
	status    string
	createdAt time.Time
}

func newCheckInIntegrationRequest(token, body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, checkInsPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request
}

func decodeCheckInCreatedResponse(t *testing.T, response *httptest.ResponseRecorder) checkInIntegrationCreated {
	t.Helper()

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusCreated, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var payload map[string]any
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	wantKeys := map[string]bool{"id": true, "status": true, "created_at": true}
	if len(payload) != len(wantKeys) {
		t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
	}
	for key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response missing key %q; body = %s", key, response.Body.String())
		}
	}

	rawID, ok := payload["id"].(string)
	if !ok {
		t.Fatalf("response id = %v, want string", payload["id"])
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		t.Fatalf("response id %q is not a UUID: %v", rawID, err)
	}
	if id == uuid.Nil {
		t.Error("response id = uuid.Nil, want generated UUID")
	}
	if got := id.Version(); got != uuid.Version(4) {
		t.Errorf("response id version = %v, want 4 (UUID v4)", got)
	}

	status, ok := payload["status"].(string)
	if !ok {
		t.Fatalf("response status = %v, want string", payload["status"])
	}

	rawCreatedAt, ok := payload["created_at"].(string)
	if !ok {
		t.Fatalf("response created_at = %v, want string", payload["created_at"])
	}
	createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
	if err != nil {
		t.Fatalf("response created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
	}
	if createdAt.Location() != time.UTC {
		t.Errorf("response created_at location = %v, want UTC", createdAt.Location())
	}
	if !strings.HasSuffix(rawCreatedAt, "Z") {
		t.Errorf("response created_at %q does not end with Z", rawCreatedAt)
	}

	return checkInIntegrationCreated{
		id:        id,
		status:    status,
		createdAt: createdAt,
	}
}

func TestCheckInsIntegrationCreate(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		username    = "integ_checkin_user"
		rawPassword = "  CheckInP4ss  "
		passMark    = "CheckInP4ss"
	)

	userID := registerLoginTestUser(t, handler, username, rawPassword)
	token := loginIntegrationToken(t, handler, username, rawPassword)

	before := time.Now().UTC()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	after := time.Now().UTC()

	created := decodeCheckInCreatedResponse(t, response)
	if created.status != "wearing_underwear" {
		t.Errorf("response status = %q, want %q", created.status, "wearing_underwear")
	}
	if created.createdAt.Before(before.Add(-time.Minute)) || created.createdAt.After(after.Add(time.Minute)) {
		t.Errorf("response created_at = %v, want within [%v, %v]", created.createdAt, before.Add(-time.Minute), after.Add(time.Minute))
	}

	var (
		persistedUserID    string
		persistedStatus    string
		persistedCreatedAt time.Time
	)
	err := db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, created.id.String()).Scan(&persistedUserID, &persistedStatus, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted check-in: %v", err)
	}
	if persistedUserID != userID.String() {
		t.Errorf("persisted user_id = %q, want %q", persistedUserID, userID.String())
	}
	if persistedStatus != "wearing_underwear" {
		t.Errorf("persisted status = %q, want %q", persistedStatus, "wearing_underwear")
	}
	if !persistedCreatedAt.Equal(created.createdAt.Truncate(time.Microsecond)) {
		t.Errorf("persisted created_at = %v, want %v", persistedCreatedAt, created.createdAt.Truncate(time.Microsecond))
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count = %d, want 1", got)
	}

	tokenHash := auth.HashToken(token)
	records := decodeLogRecords(t, &logs)
	createdLogs := messageRecords(records, "check-in created")
	if len(createdLogs) != 1 {
		t.Fatalf("check-in created log records = %d, want 1; logs = %s", len(createdLogs), logs.String())
	}
	if createdLogs[0]["check_in_id"] != created.id.String() {
		t.Errorf("log check_in_id = %v, want %q", createdLogs[0]["check_in_id"], created.id.String())
	}
	if createdLogs[0]["user_id"] != userID.String() {
		t.Errorf("log user_id = %v, want %q", createdLogs[0]["user_id"], userID.String())
	}

	assertNoSecretLeaks(t, response.Body.String(),
		token, tokenHash, rawPassword, passMark, username, "user_id")
	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash, rawPassword, passMark, username, `{"status"`)
}

func TestCheckInsIntegrationEachCheckInIsNewRow(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const rawPassword = "  RepeatP4ss  "
	userID := registerLoginTestUser(t, handler, "repeat_checkin_user", rawPassword)
	token := loginIntegrationToken(t, handler, "repeat_checkin_user", rawPassword)

	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	first := decodeCheckInCreatedResponse(t, firstResponse)
	if first.status != "not_wearing_underwear" {
		t.Fatalf("first status = %q, want %q", first.status, "not_wearing_underwear")
	}

	readFirstRow := func() (string, string, time.Time) {
		t.Helper()

		var (
			rowUserID    string
			rowStatus    string
			rowCreatedAt time.Time
		)
		err := db.QueryRowContext(ctx, `
			SELECT user_id::text, status, created_at
			FROM check_ins
			WHERE id = $1::uuid
		`, first.id.String()).Scan(&rowUserID, &rowStatus, &rowCreatedAt)
		if err != nil {
			t.Fatalf("query first check-in: %v", err)
		}

		return rowUserID, rowStatus, rowCreatedAt
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before second create: %v", err)
	}
	baselineUserID, baselineStatus, baselineCreatedAt := readFirstRow()

	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	second := decodeCheckInCreatedResponse(t, secondResponse)
	if second.status != "not_wearing_underwear" {
		t.Errorf("second status = %q, want %q", second.status, "not_wearing_underwear")
	}
	if second.id == first.id {
		t.Errorf("second id = %v, want different from first %v", second.id, first.id)
	}

	afterSecondUserID, afterSecondStatus, afterSecondCreatedAt := readFirstRow()
	if afterSecondUserID != baselineUserID || afterSecondStatus != baselineStatus || !afterSecondCreatedAt.Equal(baselineCreatedAt) {
		t.Errorf("first check-in changed after second create: got (%q, %q, %v), want (%q, %q, %v)",
			afterSecondUserID, afterSecondStatus, afterSecondCreatedAt, baselineUserID, baselineStatus, baselineCreatedAt)
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before third create: %v", err)
	}
	baselineUserID, baselineStatus, baselineCreatedAt = readFirstRow()

	thirdResponse := httptest.NewRecorder()
	handler.ServeHTTP(thirdResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	third := decodeCheckInCreatedResponse(t, thirdResponse)
	if third.status != "wearing_underwear" {
		t.Errorf("third status = %q, want %q", third.status, "wearing_underwear")
	}
	if third.id == first.id || third.id == second.id {
		t.Errorf("third id = %v, want different from first %v and second %v", third.id, first.id, second.id)
	}

	afterThirdUserID, afterThirdStatus, afterThirdCreatedAt := readFirstRow()
	if afterThirdUserID != baselineUserID || afterThirdStatus != baselineStatus || !afterThirdCreatedAt.Equal(baselineCreatedAt) {
		t.Errorf("first check-in changed after third create: got (%q, %q, %v), want (%q, %q, %v)",
			afterThirdUserID, afterThirdStatus, afterThirdCreatedAt, baselineUserID, baselineStatus, baselineCreatedAt)
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 3 {
		t.Errorf("check_ins row count = %d, want 3", got)
	}

	for _, id := range []uuid.UUID{first.id, second.id, third.id} {
		var rowUserID string
		if err := db.QueryRowContext(ctx, "SELECT user_id::text FROM check_ins WHERE id = $1::uuid", id.String()).Scan(&rowUserID); err != nil {
			t.Fatalf("query check-in %s user_id: %v", id, err)
		}
		if rowUserID != userID.String() {
			t.Errorf("check-in %s user_id = %q, want %q", id, rowUserID, userID.String())
		}
	}
}

func TestCheckInsIntegrationValidationAndOwnership(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		usernameA    = "owner_checkin_a"
		rawPasswordA = "  OwnerP4ssA  "
		usernameB    = "owner_checkin_b"
		rawPasswordB = "  OwnerP4ssB  "
	)

	userAID := registerLoginTestUser(t, handler, usernameA, rawPasswordA)
	tokenA := loginIntegrationToken(t, handler, usernameA, rawPasswordA)
	userBID := registerLoginTestUser(t, handler, usernameB, rawPasswordB)

	wearingResponse := httptest.NewRecorder()
	handler.ServeHTTP(wearingResponse, newCheckInIntegrationRequest(tokenA, `{"status":"wearing_underwear"}`))
	wearing := decodeCheckInCreatedResponse(t, wearingResponse)
	if wearing.status != "wearing_underwear" {
		t.Errorf("wearing status = %q, want %q", wearing.status, "wearing_underwear")
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, userAID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before second create: %v", err)
	}

	notWearingResponse := httptest.NewRecorder()
	handler.ServeHTTP(notWearingResponse, newCheckInIntegrationRequest(tokenA, `{"status":"not_wearing_underwear"}`))
	notWearing := decodeCheckInCreatedResponse(t, notWearingResponse)
	if notWearing.status != "not_wearing_underwear" {
		t.Errorf("not wearing status = %q, want %q", notWearing.status, "not_wearing_underwear")
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Fatalf("check_ins row count after valid creates = %d, want 2", got)
	}
	var userACount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userAID.String()).Scan(&userACount); err != nil {
		t.Fatalf("count user A check-ins: %v", err)
	}
	if userACount != 2 {
		t.Errorf("user A check_ins count = %d, want 2", userACount)
	}

	unknownStatusResponse := httptest.NewRecorder()
	handler.ServeHTTP(unknownStatusResponse, newCheckInIntegrationRequest(tokenA, `{"status":"wearing_socks"}`))
	assertCheckInJSONError(t, unknownStatusResponse, http.StatusBadRequest, "invalid request")
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after unknown status = %d, want 2", got)
	}

	foreignUserBody := `{"status":"wearing_underwear","user_id":"` + userBID.String() + `"}`
	foreignUserResponse := httptest.NewRecorder()
	handler.ServeHTTP(foreignUserResponse, newCheckInIntegrationRequest(tokenA, foreignUserBody))
	assertCheckInJSONError(t, foreignUserResponse, http.StatusBadRequest, "invalid request")
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after foreign user_id body = %d, want 2", got)
	}

	createdAtBody := `{"status":"wearing_underwear","created_at":"2000-01-01T00:00:00Z"}`
	createdAtResponse := httptest.NewRecorder()
	handler.ServeHTTP(createdAtResponse, newCheckInIntegrationRequest(tokenA, createdAtBody))
	assertCheckInJSONError(t, createdAtResponse, http.StatusBadRequest, "invalid request")
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after created_at body = %d, want 2", got)
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, userAID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before spoofed create: %v", err)
	}

	spoofedRequest := newCheckInIntegrationRequest(tokenA, `{"status":"wearing_underwear"}`)
	spoofedRequest.URL.RawQuery = "user_id=" + userBID.String()
	spoofedRequest.Header.Set("X-User-ID", userBID.String())
	spoofedResponse := httptest.NewRecorder()
	handler.ServeHTTP(spoofedResponse, spoofedRequest)
	spoofed := decodeCheckInCreatedResponse(t, spoofedResponse)
	if spoofed.status != "wearing_underwear" {
		t.Errorf("spoofed-request status = %q, want %q", spoofed.status, "wearing_underwear")
	}

	var spoofedOwner string
	if err := db.QueryRowContext(ctx, "SELECT user_id::text FROM check_ins WHERE id = $1::uuid", spoofed.id.String()).Scan(&spoofedOwner); err != nil {
		t.Fatalf("query spoofed check-in owner: %v", err)
	}
	if spoofedOwner != userAID.String() {
		t.Errorf("spoofed check-in owner = %q, want token owner %q", spoofedOwner, userAID.String())
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 3 {
		t.Errorf("check_ins row count after spoofed request = %d, want 3", got)
	}
	var userBCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userBID.String()).Scan(&userBCount); err != nil {
		t.Fatalf("count user B check-ins: %v", err)
	}
	if userBCount != 0 {
		t.Errorf("user B check_ins count = %d, want 0", userBCount)
	}
}

func TestCheckInsIntegrationRequiresAuth(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	unknownToken, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	tests := []struct {
		name    string
		request func() *http.Request
	}{
		{
			name: "missing authorization header",
			request: func() *http.Request {
				return newCheckInIntegrationRequest("", `{"status":"wearing_underwear"}`)
			},
		},
		{
			name: "malformed bearer header",
			request: func() *http.Request {
				request := httptest.NewRequest(http.MethodPost, checkInsPath, strings.NewReader(`{"status":"wearing_underwear"}`))
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set("Authorization", "Bearer")
				return request
			},
		},
		{
			name: "unknown token",
			request: func() *http.Request {
				return newCheckInIntegrationRequest(unknownToken, `{"status":"wearing_underwear"}`)
			},
		},
		{
			name: "invalid json without token",
			request: func() *http.Request {
				return newCheckInIntegrationRequest("", `{"status":`)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, tc.request())

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
		})
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 0 {
		t.Errorf("check_ins row count after unauthorized requests = %d, want 0", got)
	}
}

func TestCheckInsIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	handler := NewHandler(pool, testCheckInCooldown, logger)

	const (
		username    = "fail_checkin_user"
		rawPassword = "  FailCheckInP4ss  "
		passMark    = "FailCheckInP4ss"
	)

	registerLoginTestUser(t, handler, username, rawPassword)
	token := loginIntegrationToken(t, handler, username, rawPassword)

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

	protected := requireAuth(
		session.NewRepository(pool),
		time.Now,
		logger,
		newCheckInHandler(checkin.NewRepository(closedPool), testCheckInCooldown, logger),
	)

	response := httptest.NewRecorder()
	protected.ServeHTTP(response, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))

	assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
	if got := response.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want empty on 500", got)
	}
	assertNoSecretLeaks(t, response.Body.String(),
		"closed pool", cfg.Host, cfg.Name, dbName,
		token, auth.HashToken(token), rawPassword, passMark, username, "wearing_underwear")

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 0 {
		t.Errorf("check_ins row count = %d, want 0", got)
	}

	records := decodeLogRecords(t, &logs)
	if created := messageRecords(records, "check-in created"); len(created) != 0 {
		t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
	}
	failed := messageRecords(records, "check-in creation failed")
	if len(failed) != 1 {
		t.Fatalf("check-in creation failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}
	if failed[0]["level"] != "ERROR" {
		t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
	}

	tokenHash := auth.HashToken(token)
	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash, rawPassword, passMark, username)
}
