package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/auth"
	"truscheck/internal/db/dbtest"
)

func parseRetryAfterSeconds(t *testing.T, response *httptest.ResponseRecorder) int {
	t.Helper()

	raw := response.Header().Get("Retry-After")
	seconds, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatalf("Retry-After = %q, want integer seconds: %v", raw, err)
	}

	return seconds
}

func TestCheckInCooldownIntegrationCreateRejectsRepeat(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		username    = "cooldown_repeat_user"
		rawPassword = "  CooldownP4ss  "
		passMark    = "CooldownP4ss"
	)

	registerLoginTestUser(t, handler, username, rawPassword)
	token := loginIntegrationToken(t, handler, username, rawPassword)

	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	first := decodeCheckInCreatedResponse(t, firstResponse)

	var (
		storedUserID    string
		storedStatus    string
		storedCreatedAt time.Time
	)
	err := db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, first.id.String()).Scan(&storedUserID, &storedStatus, &storedCreatedAt)
	if err != nil {
		t.Fatalf("query stored check-in: %v", err)
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 1 {
		t.Fatalf("check_ins row count after first create = %d, want 1", got)
	}

	repeatResponse := httptest.NewRecorder()
	handler.ServeHTTP(repeatResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	assertCheckInJSONError(t, repeatResponse, http.StatusTooManyRequests, "check-in cooldown active")
	if seconds := parseRetryAfterSeconds(t, repeatResponse); seconds < 1 || seconds > 3600 {
		t.Errorf("Retry-After = %d, want in [1, 3600]", seconds)
	}

	otherStatusResponse := httptest.NewRecorder()
	handler.ServeHTTP(otherStatusResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	assertCheckInJSONError(t, otherStatusResponse, http.StatusTooManyRequests, "check-in cooldown active")
	if seconds := parseRetryAfterSeconds(t, otherStatusResponse); seconds < 1 || seconds > 3600 {
		t.Errorf("Retry-After for other status = %d, want in [1, 3600]", seconds)
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count after rejected repeats = %d, want 1", got)
	}

	var (
		againUserID    string
		againStatus    string
		againCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, status, created_at
		FROM check_ins
		WHERE id = $1::uuid
	`, first.id.String()).Scan(&againUserID, &againStatus, &againCreatedAt)
	if err != nil {
		t.Fatalf("query stored check-in after rejected repeats: %v", err)
	}
	if againUserID != storedUserID || againStatus != storedStatus || !againCreatedAt.Equal(storedCreatedAt) {
		t.Errorf("stored check-in changed after rejected repeats: got (%q, %q, %v), want (%q, %q, %v)",
			againUserID, againStatus, againCreatedAt, storedUserID, storedStatus, storedCreatedAt)
	}

	records := decodeLogRecords(t, &logs)
	createdLogs := messageRecords(records, "check-in created")
	if len(createdLogs) != 1 {
		t.Fatalf("check-in created log records = %d, want 1; logs = %s", len(createdLogs), logs.String())
	}
	if createdLogs[0]["check_in_id"] != first.id.String() {
		t.Errorf("log check_in_id = %v, want %q", createdLogs[0]["check_in_id"], first.id.String())
	}
	if failed := messageRecords(records, "check-in creation failed"); len(failed) != 0 {
		t.Errorf("check-in creation failed log records = %d, want none; logs = %s", len(failed), logs.String())
	}

	tokenHash := auth.HashToken(token)
	assertNoSecretLeaks(t, firstResponse.Body.String(),
		token, tokenHash, rawPassword, passMark, username, `{"status"`)
	assertNoSecretLeaks(t, repeatResponse.Body.String(),
		token, tokenHash, rawPassword, passMark, username, `{"status"`, "wearing_underwear")
	assertNoSecretLeaks(t, otherStatusResponse.Body.String(),
		token, tokenHash, rawPassword, passMark, username, `{"status"`, "not_wearing_underwear")
	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash, rawPassword, passMark, username, `{"status"`)
}

func TestCheckInCooldownIntegrationExpiryAndBoundary(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	const (
		username    = "cooldown_boundary_user"
		rawPassword = "  BoundaryP4ss  "
	)

	userID := registerLoginTestUser(t, handler, username, rawPassword)
	token := loginIntegrationToken(t, handler, username, rawPassword)

	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	decodeCheckInCreatedResponse(t, firstResponse)

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, testCheckInCooldown-time.Second); err != nil {
		t.Fatalf("age check-ins just inside cooldown: %v", err)
	}

	insideResponse := httptest.NewRecorder()
	handler.ServeHTTP(insideResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	assertCheckInCooldownError(t, insideResponse, "1")
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count after inside-cooldown request = %d, want 1", got)
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, testCheckInCooldown); err != nil {
		t.Fatalf("age check-ins to cooldown boundary: %v", err)
	}

	boundaryResponse := httptest.NewRecorder()
	handler.ServeHTTP(boundaryResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	decodeCheckInCreatedResponse(t, boundaryResponse)
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after boundary create = %d, want 2", got)
	}

	followUpResponse := httptest.NewRecorder()
	handler.ServeHTTP(followUpResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	assertCheckInJSONError(t, followUpResponse, http.StatusTooManyRequests, "check-in cooldown active")
	if seconds := parseRetryAfterSeconds(t, followUpResponse); seconds < 1 || seconds > 3600 {
		t.Errorf("Retry-After = %d, want in [1, 3600]", seconds)
	}
}

func TestCheckInCooldownIntegrationPerUserIsolation(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	const (
		usernameA    = "cooldown_isolation_a"
		rawPasswordA = "  IsolationP4ssA  "
		usernameB    = "cooldown_isolation_b"
		rawPasswordB = "  IsolationP4ssB  "
	)

	userAID := registerLoginTestUser(t, handler, usernameA, rawPasswordA)
	tokenA := loginIntegrationToken(t, handler, usernameA, rawPasswordA)
	userBID := registerLoginTestUser(t, handler, usernameB, rawPasswordB)
	tokenB := loginIntegrationToken(t, handler, usernameB, rawPasswordB)

	aFirstResponse := httptest.NewRecorder()
	handler.ServeHTTP(aFirstResponse, newCheckInIntegrationRequest(tokenA, `{"status":"wearing_underwear"}`))
	decodeCheckInCreatedResponse(t, aFirstResponse)

	aRepeatResponse := httptest.NewRecorder()
	handler.ServeHTTP(aRepeatResponse, newCheckInIntegrationRequest(tokenA, `{"status":"wearing_underwear"}`))
	assertCheckInJSONError(t, aRepeatResponse, http.StatusTooManyRequests, "check-in cooldown active")

	bResponse := httptest.NewRecorder()
	handler.ServeHTTP(bResponse, newCheckInIntegrationRequest(tokenB, `{"status":"wearing_underwear"}`))
	decodeCheckInCreatedResponse(t, bResponse)

	if err := dbtest.SetUserCheckInsAge(ctx, db, userAID, 2*time.Hour); err != nil {
		t.Fatalf("age user A check-ins: %v", err)
	}

	aAfterExpiryResponse := httptest.NewRecorder()
	handler.ServeHTTP(aAfterExpiryResponse, newCheckInIntegrationRequest(tokenA, `{"status":"wearing_underwear"}`))
	decodeCheckInCreatedResponse(t, aAfterExpiryResponse)

	for _, tc := range []struct {
		name   string
		userID uuid.UUID
		want   int
	}{
		{name: "user A", userID: userAID, want: 2},
		{name: "user B", userID: userBID, want: 1},
	} {
		var rows int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", tc.userID.String()).Scan(&rows); err != nil {
			t.Fatalf("count %s check-ins: %v", tc.name, err)
		}
		if rows != tc.want {
			t.Errorf("%s check_ins rows = %d, want %d", tc.name, rows, tc.want)
		}
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 3 {
		t.Errorf("check_ins row count = %d, want 3", got)
	}
}

func TestCheckInCooldownIntegrationConcurrentSameUser(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	const (
		username    = "cooldown_concurrent_user"
		rawPassword = "  ConcurrentP4ss  "
	)

	userID := registerLoginTestUser(t, handler, username, rawPassword)
	token := loginIntegrationToken(t, handler, username, rawPassword)

	const workers = 8
	statuses := []string{"wearing_underwear", "not_wearing_underwear"}

	responses := make([]*httptest.ResponseRecorder, workers)
	start := make(chan struct{})

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()

			request := newCheckInIntegrationRequest(token, `{"status":"`+statuses[index%len(statuses)]+`"}`)
			response := httptest.NewRecorder()

			<-start
			handler.ServeHTTP(response, request)
			responses[index] = response
		}(i)
	}

	close(start)
	wg.Wait()

	var created, cooldownRejected int
	for _, response := range responses {
		switch response.Code {
		case http.StatusCreated:
			created++
		case http.StatusTooManyRequests:
			cooldownRejected++
			assertCheckInJSONError(t, response, http.StatusTooManyRequests, "check-in cooldown active")
			if seconds := parseRetryAfterSeconds(t, response); seconds < 1 || seconds > 3600 {
				t.Errorf("Retry-After = %d, want in [1, 3600]", seconds)
			}
		default:
			t.Errorf("unexpected response status = %d; body = %s", response.Code, response.Body.String())
		}
	}

	if created != 1 {
		t.Errorf("created responses = %d, want 1", created)
	}
	if cooldownRejected != workers-1 {
		t.Errorf("cooldown responses = %d, want %d", cooldownRejected, workers-1)
	}

	var userRows int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userID.String()).Scan(&userRows); err != nil {
		t.Fatalf("count user check-ins: %v", err)
	}
	if userRows != 1 {
		t.Errorf("user check_ins rows = %d, want 1", userRows)
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count = %d, want 1", got)
	}
}

func TestCheckInCooldownIntegrationConcurrentDifferentUsers(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	const (
		usernameA    = "cooldown_parallel_a"
		rawPasswordA = "  ParallelP4ssA  "
		usernameB    = "cooldown_parallel_b"
		rawPasswordB = "  ParallelP4ssB  "
	)

	userAID := registerLoginTestUser(t, handler, usernameA, rawPasswordA)
	tokenA := loginIntegrationToken(t, handler, usernameA, rawPasswordA)
	userBID := registerLoginTestUser(t, handler, usernameB, rawPasswordB)
	tokenB := loginIntegrationToken(t, handler, usernameB, rawPasswordB)

	const workersPerUser = 4
	tokens := []string{tokenA, tokenB}
	userIDs := []uuid.UUID{userAID, userBID}

	results := make([][]*httptest.ResponseRecorder, len(tokens))
	start := make(chan struct{})

	var wg sync.WaitGroup
	for u, token := range tokens {
		results[u] = make([]*httptest.ResponseRecorder, workersPerUser)
		for i := 0; i < workersPerUser; i++ {
			wg.Add(1)
			go func(userIndex, workerIndex int, userToken string) {
				defer wg.Done()

				request := newCheckInIntegrationRequest(userToken, `{"status":"wearing_underwear"}`)
				response := httptest.NewRecorder()

				<-start
				handler.ServeHTTP(response, request)
				results[userIndex][workerIndex] = response
			}(u, i, token)
		}
	}

	close(start)
	wg.Wait()

	for u, responses := range results {
		var created, cooldownRejected int
		for _, response := range responses {
			switch response.Code {
			case http.StatusCreated:
				created++
			case http.StatusTooManyRequests:
				cooldownRejected++
				assertCheckInJSONError(t, response, http.StatusTooManyRequests, "check-in cooldown active")
				if seconds := parseRetryAfterSeconds(t, response); seconds < 1 || seconds > 3600 {
					t.Errorf("user %d Retry-After = %d, want in [1, 3600]", u, seconds)
				}
			default:
				t.Errorf("user %d unexpected response status = %d; body = %s", u, response.Code, response.Body.String())
			}
		}

		if created != 1 {
			t.Errorf("user %d created responses = %d, want 1", u, created)
		}
		if cooldownRejected != workersPerUser-1 {
			t.Errorf("user %d cooldown responses = %d, want %d", u, cooldownRejected, workersPerUser-1)
		}
	}

	for _, userID := range userIDs {
		var rows int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM check_ins WHERE user_id = $1::uuid", userID.String()).Scan(&rows); err != nil {
			t.Fatalf("count user check-ins: %v", err)
		}
		if rows != 1 {
			t.Errorf("user %s check_ins rows = %d, want 1", userID, rows)
		}
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count = %d, want 2", got)
	}
}
