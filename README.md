# truscheck

Go backend for Truscheck: HTTP server with a health check endpoint, user registration and a PostgreSQL connection pool.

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
and an empty `DB_PASSWORD` is treated as missing.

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

Migrations use goose v3.30.2 (`go tool goose`, pinned in `go.mod`) and live in `internal/db/migrations/`. `00001_create_users.sql` creates the `users` table; `00002_users_city_recovery_code.sql` removes the `email` column, adds `city` (default `'Другой'`) and `recovery_code_hash`, and is irreversible for existing users: applying it deletes all existing rows. Rolling `00002` back restores the `email` column and its unique index, but deleted users and their email values cannot be restored. Migrations run only via these explicit commands, never at startup or from HTTP requests:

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

Password and recovery code hashing: Argon2id via `golang.org/x/crypto/argon2` with centralized parameters in `internal/auth` (`m=65536` KiB / 64 MiB, `t=3`, `p=2`, random 16-byte salt per value, 32-byte key). Each hash is stored as a PHC string `$argon2id$v=19$m=65536,t=3,p=2$<salt>$<key>` with unpadded base64 salt and key. Only hashes are stored in `users.password_hash` and `users.recovery_code_hash`; plaintext values are never stored.

Password verification (checking a password against the stored hash) is not implemented yet.

Password reset is not implemented yet.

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

### Validation rules

Usernames are case-insensitive: surrounding whitespace is trimmed and the value is lowercased before validation, storage and lookup.

- Username: 3-32 characters from `a-z`, `0-9` and `_`.
- Password hash: must not be empty or whitespace only.
- Recovery code hash: must not be empty or whitespace only.

### Repository

Package `internal/user` provides `Create`, `GetByID` and `GetByUsername`. All of them take a `context.Context` and use parameterized queries.

- Invalid input returns `ErrInvalidUsername`, `ErrInvalidPasswordHash` or `ErrInvalidRecoveryCodeHash` without querying the database.
- A missing user returns an error matching both `ErrNotFound` and `pgx.ErrNoRows`.
- Other database errors keep their cause (for example `*pgconn.PgError` with code `23505` for duplicate usernames) and never match `ErrNotFound`.

User registration exists as `POST /api/v1/auth/register` (see [User registration](#user-registration)). Login, tokens and other user endpoints are not implemented yet.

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

### User, password, recovery code and registration tests

Unit tests need no database:

```powershell
go test -v ./internal/user
go test -v ./internal/auth
```

`internal/auth` covers password validation/hashing and recovery code generation/hashing. Registration handler tests use `httptest` with stub dependencies (repository, recovery code generator and hashers), so they need no database; integration tests for the endpoint are skipped unless `TEST_DB_*` (`TEST_DB_USER` with `CREATEDB`) are set. Integration tests use a per-test timeout of 30 seconds (`migrationTestTimeout`):

```powershell
go test -run TestRegister -v .
go test -run TestRegisterIntegration -v .
```

Migration, repository and registration integration tests use the same `TEST_DB_*` variables and throwaway databases as the migration tests above:

```powershell
go test -run 'TestUsers|TestUserRepository|TestRegisterIntegration' -v .
```

Without `TEST_DB_*`, tests that need a database are skipped.