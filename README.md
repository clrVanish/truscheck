# truscheck

Go backend for Truscheck: HTTP server with a health check endpoint, user registration, login with bearer-token authentication, authenticated check-in creation, current check-in state and check-in history endpoints, and a PostgreSQL connection pool.

## Requirements

- Go 1.27.4 or later
- Docker Desktop
- GNU Make (for migration commands; on Windows, for example, install `ezwinports.make` via winget)

## Running

1. Start PostgreSQL (see [PostgreSQL](#postgresql)).
2. Set the database password and run the app:

```powershell
$env:DB_PASSWORD = "your-password"

go run .
```

`DB_PASSWORD` is required. Without it the application exits at startup with a configuration error.
If PostgreSQL is not reachable, the application also exits (connection timeout is 5 seconds).

By default, the server listens on `:5000`.

## Environment variables

### HTTP and logging

| Variable | Description | Default value |
|---|---|---|
| `HTTP_ADDR` | HTTP server address in host:port format | `:5000` |
| `LOG_LEVEL` | Logging level: DEBUG, INFO, WARN, ERROR | `INFO` |

### Database configuration

| Variable | Description | Default value |
|---|---|---|
| `DB_HOST` | PostgreSQL host | `localhost` |
| `DB_PORT` | PostgreSQL port | `5432` |
| `DB_NAME` | Database name | `truscheck` |
| `DB_USER` | Database user | `truscheck` |
| `DB_PASSWORD` | Database password | **required**, no default |
| `DB_SSLMODE` | `disable`, `allow`, `prefer`, `require`, `verify-ca`, `verify-full` | `disable` |

If an optional variable is not set, its default value is used.
An explicitly empty value is considered invalid. This applies to every variable above,
and an empty `DB_PASSWORD` is treated as missing. `CHECKIN_COOLDOWN` (below) is validated the same way at startup.

The application reads `DB_*` variables from the environment only; it does not load `.env`.
The `.env` file is used by Docker Compose and uses its own `POSTGRES_*` variables.
Keep them in sync: `DB_PASSWORD` must equal `POSTGRES_PASSWORD`, and `DB_PORT` must equal `POSTGRES_PORT`.

Example configuration in PowerShell:

```powershell
$env:HTTP_ADDR = "127.0.0.1:8080"
$env:LOG_LEVEL = "DEBUG"
$env:DB_PASSWORD = "your-password"

go run .
```

On successful connection the application logs `connected to database` with host, port and database name.
The password is never logged.

### Check-in cooldown

| Variable | Description | Default value |
|---|---|---|
| `CHECKIN_COOLDOWN` | Minimum interval between two check-ins of one user; positive duration in seconds, minutes or hours (`30s`, `15m`, `2h`, composite `1h30m`) | `1h` |

`CHECKIN_COOLDOWN` is read only at startup; restart the application to apply a changed value.
An invalid value (empty string, `0`, a negative value, a number without a unit, unsupported units such as `ms`, `us`, `ns` or `d`, or any other string) is a configuration error: the application logs `failed to load configuration` and does not start the HTTP server.

## PostgreSQL

Copy `.env.example` to `.env` and set your database password (`POSTGRES_PASSWORD`).

Start PostgreSQL:

```powershell
docker compose up -d --wait
```

Check status:

```powershell
docker compose ps
```

Connection parameters: `localhost:5432`, database `truscheck`, user `truscheck`.

Stop PostgreSQL:

```powershell
docker compose down
```

Data is stored in a Docker volume and survives container removal.

**Warning:** `docker compose down -v` deletes the database volume and all stored data.

## Database migrations

Migrations use goose v3.30.2 (`go tool goose`, pinned in `go.mod`) and live in `internal/db/migrations/`. `00001_create_users.sql` creates the `users` table; `00002_users_city_recovery_code.sql` removes the `email` column, adds `city` (default `'Другой'`) and `recovery_code_hash`, and is irreversible for existing users: applying it deletes all existing rows. Rolling `00002` back restores the `email` column and its unique index, but deleted users and their email values cannot be restored. `00003_create_sessions.sql` creates the `sessions` table for login sessions (see [Sessions schema](#sessions-schema)); rolling `00003` back drops all sessions and invalidates all issued access tokens (users must log in again), and dropped sessions cannot be restored. `00004_create_check_ins.sql` creates the `check_ins` table for authenticated check-ins (see [Check-ins schema](#check-ins-schema)); rolling `00004` back drops the `check_ins` table, permanently deleting all recorded check-in history, which cannot be restored. Migrations run only via these explicit commands, never at startup or from HTTP requests:

```powershell
make migrate-up        # apply pending migrations
make migrate-down      # roll back the last migration
make migrate-status    # show migration status
make migrate-validate  # check file structure (no DB)
```

Targets reuse the application's `DB_*` variables (`DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, `DB_SSLMODE`) and the same defaults (`localhost`, `5432`, `truscheck`, `truscheck`, `disable`); only `DB_PASSWORD` is required. For passwords with URI-reserved characters (`@ : / % # ? & + =`), percent-encode them into `DB_DSN`, e.g. `p@ss/word` -> `p%40ss%2Fword`:

```powershell
$env:DB_DSN = "postgres://truscheck:p%40ss%2Fword@localhost:5432/truscheck?sslmode=disable"
make migrate-up
```

On Windows, `make` runs recipes via `cmd.exe`, which can corrupt `%` sequences such as `%40` in `DB_DSN`; use Git Bash/MSYS2 or call goose directly:

```powershell
go tool goose -env=none -dir internal/db/migrations postgres "<DB_DSN>" up
```

Create a migration with `go tool goose -s -dir internal/db/migrations create <name> sql` -> the next sequential file, e.g. `00002_<name>.sql`. Use `-- +goose Up` and mandatory `-- +goose Down`; end every statement with `;`; migrations are transactional by default (`-- +goose NO TRANSACTION` only when needed). Never edit applied migrations or put secrets in them.

Down migrations revert schema but cannot restore dropped or overwritten data; document this limitation in a comment when it applies.

## Health check

```http
GET /health
```

Successful response:

```http
HTTP/1.1 200 OK
Content-Type: text/plain; charset=utf-8

ok
```

Unknown routes return `404 Not Found`.

Unsupported HTTP methods return `405 Method Not Allowed`.

## API

### User registration

```http
POST /api/v1/auth/register
Content-Type: application/json

{"username":"alice_01","password":"correct horse battery staple"}
```

Request rules:

- `Content-Type: application/json` is required; media type parameters such as `charset=utf-8` are accepted. A missing or different value returns `415 Unsupported Media Type` with `{"error":"unsupported media type"}`.
- The request body is limited to 16 KiB; a larger body returns `413 Request Entity Too Large` with `{"error":"request body too large"}`.
- The body must be one JSON object with exactly the string fields `username` and `password`. Malformed, unknown-field, trailing or wrong-type JSON and missing or empty values return `400 Bad Request` with `{"error":"invalid request"}`.
- Validation runs before password hashing and before any database call:
  - `username` is normalized and validated with the same rules as the repository (see [Validation rules](#validation-rules));
  - `password` is taken verbatim: 8 to 128 bytes inclusive (bytes, not runes), surrounding whitespace is not trimmed and no complexity rules are applied for MVP.

Successful response (`201 Created`, `Content-Type: application/json`):

```json
{"id":"6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60","username":"alice_01","city":"Другой","created_at":"2026-12-26T15:04:05.123456789Z","recovery_code":"JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"}
```

Response fields:

- `id`, `username`, `city` and `created_at` (UTC, RFC3339Nano);
- `recovery_code`: plaintext one-time recovery code, returned only once at registration. Only the Argon2id hash of the code is stored in the database; the plaintext code is never logged.

`city` is always `"Другой"` at registration. The password and both hashes are never included in the response.

Registration handler errors are static JSON `{"error":"..."}` with `Content-Type: application/json`:

| Case | Status | Body |
|---|---|---|
| Malformed, unknown-field or trailing JSON, missing fields, invalid username/password | `400 Bad Request` | `{"error":"invalid request"}` |
| Username already registered (PostgreSQL unique violation `23505`) | `409 Conflict` | `{"error":"username already exists"}` |
| Request body larger than 16 KiB | `413 Request Entity Too Large` | `{"error":"request body too large"}` |
| Missing or non-JSON `Content-Type` | `415 Unsupported Media Type` | `{"error":"unsupported media type"}` |
| Any other failure (code generation, hashing, database, timeout) | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `409` body does not name the database constraint. The `500` body contains no database or internal error details; the cause is logged server-side only.

`404 Not Found` for unknown routes and `405 Method Not Allowed` for unsupported methods on the registration path (for example `GET /api/v1/auth/register`, with `Allow: POST`) remain the standard `ServeMux` plain-text responses, not JSON.

Logging: a successful registration logs `user registered` with `user_id` and `created_at` (UTC). Server-side failures log `user registration failed` with the error cause. Request bodies, passwords, password hashes, recovery codes and recovery code hashes are never logged, and client errors (`400`, `409`, `413`, `415`) are not logged with request values.

Password and recovery code hashing: Argon2id via `golang.org/x/crypto/argon2` with centralized parameters in `internal/auth` (`m=65536` KiB / 64 MiB, `t=3`, `p=2`, random 16-byte salt per value, 32-byte key). Each hash is stored as a PHC string `$argon2id$v=19$m=65536,t=3,p=2$<salt>$<key>` with unpadded base64 salt and key. Only hashes are stored in `users.password_hash` and `users.recovery_code_hash`; plaintext values are never stored. Access tokens are full-entropy random values and are stored only as SHA-256 hashes (see [Bearer token authentication](#bearer-token-authentication)); Argon2id is reserved for low-entropy user secrets.

Password verification (`auth.VerifyPassword`) checks a password against the stored Argon2id PHC hash: parameters and salt are read from the stored hash, the key is re-derived with `argon2.IDKey`, and the derived and stored keys are compared with constant-time comparison. It is used by login and rejects malformed stored hashes.

Password reset is not implemented yet.

### Login

```http
POST /api/v1/auth/login
Content-Type: application/json

{"username":"alice_01","password":"correct horse battery staple"}
```

Request rules are the same as for registration:

- `Content-Type: application/json` is required; media type parameters such as `charset=utf-8` are accepted. A missing or different value returns `415 Unsupported Media Type` with `{"error":"unsupported media type"}`.
- The request body is limited to 16 KiB; a larger body returns `413 Request Entity Too Large` with `{"error":"request body too large"}`.
- The body must be one JSON object with exactly the string fields `username` and `password`. Malformed, unknown-field, trailing or wrong-type JSON and missing or empty values return `400 Bad Request` with `{"error":"invalid request"}`.
- Validation runs before any database call: `username` is normalized and validated with the same rules as the repository (see [Validation rules](#validation-rules)); `password` is taken verbatim (8 to 128 bytes, not trimmed).

Successful response (`200 OK`, `Content-Type: application/json`):

```json
{"access_token":"<43-character opaque token>","expires_at":"2027-12-27T15:04:05.123456789Z"}
```

Response fields:

- `access_token`: opaque bearer token returned once at login; only its hash is stored in the database (see [Bearer token authentication](#bearer-token-authentication));
- `expires_at`: token expiry time in UTC (RFC3339Nano).

The response contains no username, password or password hash.

Login errors are static JSON `{"error":"..."}` with `Content-Type: application/json`:

| Case | Status | Body |
|---|---|---|
| Malformed, unknown-field or trailing JSON, missing fields, invalid username/password | `400 Bad Request` | `{"error":"invalid request"}` |
| Wrong password or unknown username | `401 Unauthorized` | `{"error":"invalid credentials"}` |
| Request body larger than 16 KiB | `413 Request Entity Too Large` | `{"error":"request body too large"}` |
| Missing or non-JSON `Content-Type` | `415 Unsupported Media Type` | `{"error":"unsupported media type"}` |
| Any other failure (database, password verification, token generation, session storage) | `500 Internal Server Error` | `{"error":"internal server error"}` |

Wrong password and unknown username produce the same `401` status and the same body; the response does not reveal whether the username exists. A malformed username or password is rejected with `400` before any lookup.

The `500` body contains no database or internal error details; the cause is logged server-side only.

`404 Not Found` for unknown routes and `405 Method Not Allowed` for unsupported methods on the login path (for example `GET /api/v1/auth/login`, with `Allow: POST`) remain the standard `ServeMux` plain-text responses, not JSON.

Logging: a successful login logs `user logged in` with `user_id` and `expires_at` (UTC). Server-side failures log `user login failed` with the error cause. The access token, token hash, password, password hash, username and request body are never logged; `401` responses are not logged with request values.

### Bearer token authentication

Successful login issues an opaque access token:

- the token is generated with `crypto/rand` from 32 random bytes (256 bits of entropy) and encoded as unpadded base64url (43 characters);
- the default lifetime is 1 year (365 days); the lifetime is a fixed constant in code for the MVP and is not configurable through environment variables;
- only the lowercase hex SHA-256 hash of the token is stored in `sessions.token_hash`; the plaintext token is returned only in the login response and is never stored or logged.

Send the token in protected requests:

```http
POST /api/v1/check-ins
Authorization: Bearer <access_token>
Content-Type: application/json

{"status":"wearing_underwear"}
```

Authentication middleware (`requireAuth`):

- reads `Authorization: Bearer <token>` (the `Bearer` scheme is case-insensitive; exactly one space and a non-empty token without whitespace are required);
- looks up the token hash in the `sessions` table and checks `expires_at`;
- rejects a missing, malformed, unknown or expired token with `401 Unauthorized` and `{"error":"unauthorized"}`;
- returns `500 Internal Server Error` with `{"error":"internal server error"}` on database or internal failure (cause logged server-side only);
- on success stores the authenticated user ID in the request context for the protected handler; handlers must read the user ID only from that context, never from the request body, query, path or other headers.

`GET /health`, `POST /api/v1/auth/register` and `POST /api/v1/auth/login` are public and require no token. The protected endpoints are `POST /api/v1/check-ins` (see [Create check-in](#create-check-in)), `GET /api/v1/check-ins/current` (see [Current check-in state](#current-check-in-state)) and `GET /api/v1/me/check-ins` (see [Check-in history](#check-in-history)): each is wrapped by `requireAuth` and reads the authenticated user ID only from the request context. `GET /api/v1/check-ins` is not a route: the path belongs to `POST` only and answers `405 Method Not Allowed` with `Allow: POST` for `GET`.

MVP limitations: there is no refresh token, logout/revocation API, session rotation or automatic cleanup of expired sessions. An access token stays valid until `expires_at`; expired tokens are rejected on authentication.

### Create check-in

```http
POST /api/v1/check-ins
Authorization: Bearer <access_token>
Content-Type: application/json

{"status":"wearing_underwear"}
```

Creates a new check-in for the authenticated user. Every accepted request inserts a separate row; previous check-ins are never updated or deleted.

Cooldown rules:

- At most one accepted check-in per user per `CHECKIN_COOLDOWN` (default `1h`, see [Check-in cooldown](#check-in-cooldown)), independent of `status`.
- A check-in is allowed when the user has no check-ins yet or `now >= last created_at + cooldown` (the boundary is allowed).
- The cooldown is computed from the user's latest check-in only; older rows never reset it.
- The check and the insert run atomically in one database transaction under a per-user advisory lock with database time (`clock_timestamp()`), so concurrent requests of one user produce exactly one `201` and the rest `429`, while other users are unaffected.
- A rejected request creates and modifies nothing.

Request rules:

- `Authorization: Bearer <access_token>` is required; missing, malformed, unknown or expired tokens return `401 Unauthorized` with `{"error":"unauthorized"}` from the authentication middleware (see [Bearer token authentication](#bearer-token-authentication)).
- `Content-Type: application/json` is required; media type parameters such as `charset=utf-8` are accepted. A missing or different value returns `415 Unsupported Media Type` with `{"error":"unsupported media type"}`.
- The request body is limited to 16 KiB; a larger body returns `413 Request Entity Too Large` with `{"error":"request body too large"}`.
- The body must be one JSON object with exactly the string field `status`. Malformed, unknown-field, trailing or wrong-type JSON and missing or invalid values return `400 Bad Request` with `{"error":"invalid request"}`. Unknown fields such as `user_id`, `created_at` or `id` are rejected with `400`; the client cannot set the owner or timestamp.
- `status` must be exactly `wearing_underwear` or `not_wearing_underwear` (case-sensitive, no trimming); other values, aliases and booleans return `400 Bad Request` with `{"error":"invalid request"}`.

Successful response (`201 Created`, `Content-Type: application/json`):

```json
{"id":"0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f61","status":"wearing_underwear","created_at":"2026-12-27T10:11:12.123456Z"}
```

Response fields:

- `id`: UUID v4 generated in Go for the check-in event;
- `status`: one of the fixed status values above;
- `created_at`: event time in UTC (RFC3339Nano), set by the database (`clock_timestamp()` inside the check-in transaction).

The response contains no `user_id`; the owner is taken only from the bearer token via `requireAuth` and stored in the request context. The client cannot pass or override `user_id` through the body, query, path or headers. `created_at` is set by the database in UTC and is not accepted from the client. Each accepted mark creates a new immutable row (there is no update or delete API).

When the cooldown is active (`429 Too Many Requests`, `Content-Type: application/json`):

```http
HTTP/1.1 429 Too Many Requests
Content-Type: application/json
Retry-After: 45

{"error":"check-in cooldown active"}
```

`Retry-After` is an integer number of seconds remaining until the next allowed check-in, rounded up with a minimum of `1`.
No row is created or modified for a rejected request.

Check-in errors are static JSON `{"error":"..."}` with `Content-Type: application/json`:

| Case | Status | Body |
|---|---|---|
| Malformed, unknown-field or trailing JSON, missing or invalid `status` | `400 Bad Request` | `{"error":"invalid request"}` |
| Missing, malformed, unknown or expired bearer token | `401 Unauthorized` | `{"error":"unauthorized"}` |
| Request body larger than 16 KiB | `413 Request Entity Too Large` | `{"error":"request body too large"}` |
| Missing or non-JSON `Content-Type` | `415 Unsupported Media Type` | `{"error":"unsupported media type"}` |
| Active check-in cooldown | `429 Too Many Requests` (with `Retry-After`) | `{"error":"check-in cooldown active"}` |
| Any internal or database failure | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `500` body contains no database or internal error details; the cause is logged server-side only.

`404 Not Found` for unknown routes and `405 Method Not Allowed` for unsupported methods on the check-in paths remain the standard `ServeMux` plain-text responses, not JSON: `GET /api/v1/check-ins` answers `405` with `Allow: POST` (the path is for check-in creation only; history lives at `/api/v1/me/check-ins`), and `PUT`, `POST` or `DELETE` on `/api/v1/check-ins/current` or `/api/v1/me/check-ins` answer `405` with `Allow: GET, HEAD`.

Logging: a successful check-in logs `check-in created` with `check_in_id`, `user_id`, `status` and `created_at` (UTC). Server-side failures log `check-in creation failed` with the error cause. Access tokens, token hashes, passwords, request bodies and cooldown values are never logged; `400`, `401`, `413` and `415` responses are not logged with request values. A `429` cooldown rejection is not logged as `check-in created` and not logged as a server failure.

### Current check-in state

```http
GET /api/v1/check-ins/current
Authorization: Bearer <access_token>
```

Returns the authenticated user's latest check-in. The endpoint is read-only: it never recomputes, updates or deletes stored check-in rows.

Rules:

- `Authorization: Bearer <access_token>` is required; missing, malformed, unknown or expired tokens return `401 Unauthorized` with `{"error":"unauthorized"}` from the authentication middleware (see [Bearer token authentication](#bearer-token-authentication)).
- No query parameters are accepted: any query parameter (for example `?user_id=<uuid>`) or a malformed query string returns `400 Bad Request` with `{"error":"invalid request"}`.
- The owner is taken only from the bearer token via `requireAuth` and the request context; the client cannot pass or override `user_id` through the query, headers or body.
- The latest event is selected by `created_at DESC, id DESC` (deterministic tie-breaker by `id`).
- `created_at` is returned in UTC as RFC3339Nano with a `Z` suffix.

Successful response (`200 OK`, `Content-Type: application/json`) when the user has at least one check-in:

```json
{"id":"0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f61","status":"wearing_underwear","created_at":"2026-12-27T10:11:12.123456Z"}
```

When the user has no check-ins, the endpoint returns `200 OK` with the same three keys set to `null` — there is no fictitious initial state:

```json
{"id":null,"status":null,"created_at":null}
```

Error responses:

| Case | Status | Body |
|---|---|---|
| Any query parameter or malformed query string | `400 Bad Request` | `{"error":"invalid request"}` |
| Missing, malformed, unknown or expired bearer token | `401 Unauthorized` | `{"error":"unauthorized"}` |
| Method other than `GET` | `405 Method Not Allowed` (with `Allow: GET, HEAD`) | ServeMux plain text |
| Any internal or database failure | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `500` body contains no database or internal error details; the cause is logged server-side only.

Logging: successful reads are not logged. A server-side failure logs `check-in current state failed` with the error cause; access tokens, token hashes, passwords, user IDs, query strings and response values are never logged.

### Check-in history

```http
GET /api/v1/me/check-ins?limit=20&cursor=<next_cursor>
Authorization: Bearer <access_token>
```

Returns the authenticated user's check-in events, newest first, with bounded pagination. The path is `/api/v1/me/check-ins`: `/api/v1/check-ins` is used by `POST` only and answers `405` (`Allow: POST`) for `GET`. The endpoint is read-only and returns only the records of the user from the bearer token.

Sorting: `created_at DESC, id DESC` — newest first; rows with the same `created_at` are ordered by `id` descending (stable, deterministic order).

Pagination (keyset cursor):

- `limit` — page size. Default `20`, minimum `1`, maximum `100`. The value must be canonical decimal digits (`1`–`100`, no sign, no whitespace, no leading zeros, no fractional part); anything else returns `400`.
- `cursor` — opaque token taken from the `next_cursor` field of the previous response; it is not meant to be built or interpreted by clients. An invalid or empty cursor returns `400`.
- Only `limit` and `cursor` query parameters are accepted. Any other parameter (including `user_id`, `offset`, `page`, `status`) returns `400 Bad Request`; the client cannot filter by `user_id` or read another user's history.
- `next_cursor` is `null` on the last page. Pages never duplicate or skip events, including when new check-ins are added between requests, because the cursor marks the position after the last returned row.

Successful response example (`200 OK`, `Content-Type: application/json`):

```json
{"items":[{"id":"0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f61","status":"wearing_underwear","created_at":"2026-12-27T10:11:12.123456Z"}],"next_cursor":"<opaque-next-cursor>"}
```

Last page:

```json
{"items":[{"id":"0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60","status":"not_wearing_underwear","created_at":"2026-12-26T09:00:00Z"}],"next_cursor":null}
```

No records — `items` is an empty array, never `null`:

```json
{"items":[],"next_cursor":null}
```

Response fields:

- `items`: events of the authenticated user, ordered `created_at DESC, id DESC`; each item has `id`, `status` and `created_at` (UTC, RFC3339Nano with `Z`). Items never contain `user_id`.
- `next_cursor`: opaque cursor for the next page or `null` on the last page. Pass it as `cursor` to get older events.

Error responses:

| Case | Status | Body |
|---|---|---|
| Invalid `limit`, invalid or empty `cursor`, unknown or repeated query parameter, malformed query string | `400 Bad Request` | `{"error":"invalid request"}` |
| Missing, malformed, unknown or expired bearer token | `401 Unauthorized` | `{"error":"unauthorized"}` |
| Method other than `GET` | `405 Method Not Allowed` (with `Allow: GET, HEAD`) | ServeMux plain text |
| Any internal or database failure | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `500` body contains no database or internal error details; the cause is logged server-side only.

Logging: successful reads are not logged. A server-side failure logs `check-in history failed` with the error cause; access tokens, token hashes, passwords, user IDs, query strings, cursors, limits and response values are never logged.

## Users schema and model

| Column | Type | Constraints |
|---|---|---|
| `id` | `UUID` | primary key |
| `username` | `TEXT` | `NOT NULL`, unique on `lower(username)` |
| `city` | `TEXT` | `NOT NULL`, default `'Другой'` |
| `password_hash` | `TEXT` | `NOT NULL` |
| `recovery_code_hash` | `TEXT` | `NOT NULL` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`, default `now()` |

IDs are UUID v4 generated in Go (`github.com/google/uuid`). `created_at` is set by the database and returned in UTC.

Only the Argon2id hashes of the password and recovery code are stored, never their plaintext values. Registration computes both hashes in `internal/auth` (see [User registration](#user-registration)); the repository accepts precomputed hashes, stores them verbatim and excludes them from JSON (`User.RecoveryCodeHash` is tagged `json:"-"`). The model also exposes `City`.

### Sessions schema

| Column | Type | Constraints |
|---|---|---|
| `user_id` | `UUID` | `NOT NULL`, references `users(id)` with `ON DELETE CASCADE` |
| `token_hash` | `TEXT` | primary key (unique index on `token_hash`) |
| `expires_at` | `TIMESTAMPTZ` | `NOT NULL` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`, default `now()` |

Only the lowercase hex SHA-256 hash of an access token is stored in `sessions.token_hash`; plaintext tokens are never stored. Each login inserts a new session row, so one user may have several active sessions. Expired sessions remain stored until removed manually or by a future cleanup feature, but tokens for them are rejected by authentication.

### Check-ins schema

| Column | Type | Constraints |
|---|---|---|
| `id` | `UUID` | primary key |
| `user_id` | `UUID` | `NOT NULL`, references `users(id)` with `ON DELETE RESTRICT` |
| `status` | `TEXT` | `NOT NULL`, `CHECK (status IN ('wearing_underwear', 'not_wearing_underwear'))` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`, default `now()` |

Index `check_ins_user_id_created_at_idx` on `(user_id, created_at DESC)` supports selecting the latest check-ins for a user (history and current state). Check-ins are immutable events: each accepted mark inserts a new row and there is no update or delete API. The foreign key uses `ON DELETE RESTRICT` so a user who has check-ins cannot be deleted accidentally for the MVP (PostgreSQL `23503`). `created_at` is set by the database and returned in UTC; the column default `now()` applies to rows inserted outside the API, while the API writes `clock_timestamp()` inside the check-in transaction so the timestamp is taken after the per-user lock is acquired.

### Validation rules

Usernames are case-insensitive: surrounding whitespace is trimmed and the value is lowercased before validation, storage and lookup.

- Username: 3-32 characters from `a-z`, `0-9` and `_`.
- Password hash: must not be empty or whitespace only.
- Recovery code hash: must not be empty or whitespace only.
- Check-in status: exactly `wearing_underwear` or `not_wearing_underwear` (case-sensitive, no trimming).
- Check-in cooldown (`CHECKIN_COOLDOWN`): positive duration made of `s`, `m` and `h` segments only (e.g. `30s`, `15m`, `2h`, `1h30m`); validated at startup.
- Check-in history `limit`: integer from `1` to `100` (default `20`), canonical decimal digits only (no sign, whitespace, leading zeros or fractional part).
- Check-in history `cursor`: only the opaque value from a previous `next_cursor`; invalid or empty values are rejected with `400`.

### Repository

Package `internal/user` provides `Create`, `GetByID` and `GetByUsername`. All of them take a `context.Context` and use parameterized queries.

- Invalid input returns `ErrInvalidUsername`, `ErrInvalidPasswordHash` or `ErrInvalidRecoveryCodeHash` without querying the database.
- A missing user returns an error matching both `ErrNotFound` and `pgx.ErrNoRows`.
- Other database errors keep their cause (for example `*pgconn.PgError` with code `23505` for duplicate usernames) and never match `ErrNotFound`.

Package `internal/session` provides `Create` and `GetByTokenHash` for the `sessions` table, also with a `context.Context` and parameterized queries.

- Invalid input returns `ErrInvalidUserID`, `ErrInvalidTokenHash` or `ErrInvalidExpiresAt` without querying the database.
- A missing session returns an error matching both `ErrNotFound` and `pgx.ErrNoRows`.
- Other database errors keep their cause (for example `*pgconn.PgError` with codes `23505` for duplicate `token_hash` or `23503` for an unknown `user_id`) and never match `ErrNotFound`.
- `GetByTokenHash` returns expired sessions as well; expiry is enforced by the authentication middleware.

Package `internal/checkin` provides `Create`, `Latest` and `ListByUser` for the `check_ins` table with a `context.Context` and parameterized queries; check-ins are immutable, so there are no update or delete methods.

- `Create` rejects invalid input with `ErrInvalidUserID`, `ErrInvalidStatus` or `ErrInvalidCooldown` without querying the database.
- `Create` takes the cooldown in its parameters, generates the UUID v4 in Go and runs the cooldown check and the insert atomically in one transaction under a per-user advisory lock, using `clock_timestamp()` for both the check and the new row; it returns the created row with `created_at` converted to UTC.
- When the cooldown is active it returns `*CooldownError` (matching `ErrCooldownActive`, with `RetryAfter` set to the remaining duration) without inserting a row; the rollback releases the transaction and the lock.
- Database errors keep their cause (for example `*pgconn.PgError` with code `23503` for an unknown `user_id` or `23514` for a rejected `status`), roll the transaction back and never match `ErrInvalidUserID`, `ErrInvalidStatus`, `ErrInvalidCooldown` or `ErrCooldownActive`.
- `Latest` returns the user's latest check-in ordered by `created_at DESC, id DESC`; when the user has no check-ins it returns an error matching both `ErrNotFound` and `pgx.ErrNoRows` (the same not-found contract as `internal/user` and `internal/session`). A nil `user_id` returns `ErrInvalidUserID` without querying the database.
- `ListByUser` takes `ListCheckInsParams{UserID, Limit, Cursor}` and returns a `HistoryPage{Items, NextCursor}`: only the given user's rows ordered `created_at DESC, id DESC`, at most `Limit` items, with `NextCursor` set to the last returned row when more rows exist (the query fetches `Limit+1` rows) and `nil` on the last page. `Items` is never `nil` (an empty slice for no rows), and a given cursor returns strictly older rows through the keyset predicate `(created_at, id) < (cursor.CreatedAt, cursor.ID)`.
- `ListByUser` accepts `Limit` in `1..MaxHistoryLimit` (`DefaultHistoryLimit` = 20, `MaxHistoryLimit` = 100) and a cursor with a non-zero `CreatedAt` and a non-nil `ID`; invalid input returns `ErrInvalidUserID`, `ErrInvalidLimit` or `ErrInvalidCursor` without querying the database.
- `Latest` and `ListByUser` are read-only parameterized `SELECT`s (no transaction, lock or write); `created_at` is returned in UTC.

User registration exists as `POST /api/v1/auth/register` (see [User registration](#user-registration)), login as `POST /api/v1/auth/login` (see [Login](#login)), check-in creation as `POST /api/v1/check-ins` (see [Create check-in](#create-check-in)), current check-in state as `GET /api/v1/check-ins/current` (see [Current check-in state](#current-check-in-state)) and check-in history as `GET /api/v1/me/check-ins` (see [Check-in history](#check-in-history)). Password reset and other endpoints are not implemented yet.

## Testing

Run all tests:

```powershell
go test ./...
```

Run tests with race detection:

```powershell
go test -race ./...
```

Run static analysis:

```powershell
go vet ./...
```

Check formatting:

```powershell
gofmt -l .
```

### Integration test with a real database

`TestNewDBPool` is skipped unless all of these variables are set:

```powershell
$env:TEST_DB_HOST = "localhost"
$env:TEST_DB_PORT = "5432"
$env:TEST_DB_NAME = "truscheck"
$env:TEST_DB_USER = "truscheck"
$env:TEST_DB_PASSWORD = "your-password"

go test -run TestNewDBPool$ -v .
```

### Migration integration tests

`migrations_test.go` tests clean apply, idempotent re-run, rollback, error propagation, and transaction rollback. Skipped unless `TEST_DB_*` are set; `TEST_DB_USER` needs `CREATEDB`:

```powershell
$env:TEST_DB_HOST = "localhost"
$env:TEST_DB_PORT = "5432"
$env:TEST_DB_NAME = "truscheck_test"
$env:TEST_DB_USER = "truscheck_test"
$env:TEST_DB_PASSWORD = "your-test-password"

go test -run TestMigrations -v .
```

Each test uses only `TEST_DB_*`, creates and drops its own temporary database in `t.Cleanup` (even on failure), and writes migrations to a temp directory. Use a dedicated test user/database, not the development database.

### User, auth, session, check-in, registration, login and middleware tests

Unit tests need no database:

```powershell
go test -v ./internal/user
go test -v ./internal/auth
go test -v ./internal/session
go test -v ./internal/checkin
```

`internal/auth` covers password validation/hashing/verification, recovery code and access token generation/hashing. `internal/checkin` covers check-in status, cooldown and history limit/cursor validation and the check-in repository. Registration handler tests, login handler tests, check-in handler tests, check-in read handler tests and authentication middleware tests use `httptest` with stub dependencies, so they need no database; integration tests are skipped unless `TEST_DB_*` (`TEST_DB_USER` with `CREATEDB`) are set. Integration tests use a per-test timeout of 30 seconds (`migrationTestTimeout`):

```powershell
go test -run 'TestRegister|TestLogin|TestAuthMiddleware' -v .
go test -run 'TestCheckInHandler|TestCheckInsRoute' -v .
go test -run 'TestLoginIntegration|TestMiddlewareIntegration' -v .
go test -run 'TestCheckInsMigration|TestCheckInRepository|TestCheckInsIntegration' -v .
```

Check-in cooldown tests (handler unit tests need no database; repository and cooldown integration tests need `TEST_DB_*`):

```powershell
go test -run 'TestCheckInHandler|TestCheckInCooldown' -v .
go test -race -run 'TestCheckInCooldown|TestCheckInRepository' -v .
```

Current check-in state and history tests (handler, cursor and query unit tests need no database; repository read and endpoint integration tests need `TEST_DB_*`):

```powershell
go test -run 'TestCurrentCheckIn|TestCheckInHistory|TestCheckInCursor|TestParseHistoryLimit|TestParseCheckInHistoryQuery' -v .
go test -run 'TestCheckInRepositoryLatest|TestCheckInRepositoryListByUser|TestCheckInsReadIntegration' -v .
go test -race -run 'TestCheckInsReadIntegration' -v .
```

Migration, repository, check-in, registration, login and middleware integration tests use the same `TEST_DB_*` variables and throwaway databases as the migration tests above:

```powershell
go test -run 'TestUsers|TestSessions|TestCheckInsMigration|TestCheckInRepository|TestCheckInsIntegration|TestCheckInCooldown|TestCheckInsReadIntegration|TestUserRepository|TestSessionRepository|TestRegisterIntegration|TestLoginIntegration|TestMiddlewareIntegration' -v .
```

Without `TEST_DB_*`, tests that need a database are skipped.