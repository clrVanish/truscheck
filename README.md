# truscheck

Go backend for Truscheck: HTTP server with a health check endpoint and a PostgreSQL connection pool.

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

Migrations use goose v3.30.2 (`go tool goose`, pinned in `go.mod`) and live in `internal/db/migrations/`. The first one, `00001_create_users.sql`, creates the `users` table. They run only via these explicit commands, never at startup or from HTTP requests:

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

## Users schema and model

| Column | Type | Constraints |
|---|---|---|
| `id` | `UUID` | primary key |
| `username` | `TEXT` | `NOT NULL`, unique on `lower(username)` |
| `email` | `TEXT` | `NOT NULL`, unique on `lower(email)` |
| `password_hash` | `TEXT` | `NOT NULL` |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL`, default `now()` |

IDs are UUID v4 generated in Go (`github.com/google/uuid`). `created_at` is set by the database and returned in UTC.

Only a password hash is stored, never a plaintext password. The hash is provided by the caller (hashing is not implemented yet), stored verbatim and excluded from JSON.

### Validation rules

Usernames and emails are case-insensitive: surrounding whitespace is trimmed and the value is lowercased before validation, storage and lookup.

- Username: 3-32 characters from `a-z`, `0-9` and `_`.
- Email: at most 254 bytes, ASCII only, a bare address accepted by `net/mail`. Display names, quoted local parts, domain literals, backslashes, inner spaces and control characters are rejected. Apostrophes are allowed.
- Password hash: must not be empty or whitespace only.

### Repository

Package `internal/user` provides `Create`, `GetByID`, `GetByEmail` and `GetByUsername`. All of them take a `context.Context` and use parameterized queries.

- Invalid input returns `ErrInvalidUsername`, `ErrInvalidEmail` or `ErrInvalidPasswordHash` without querying the database.
- A missing user returns an error matching both `ErrNotFound` and `pgx.ErrNoRows`.
- Other database errors keep their cause (for example `*pgconn.PgError` with code `23505` for duplicates) and never match `ErrNotFound`.

There are no HTTP endpoints for users yet.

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

### User tests

Unit tests need no database:

```powershell
go test -v ./internal/user
```

Migration and repository integration tests use the same `TEST_DB_*` variables and throwaway databases as the migration tests above:

```powershell
go test -run 'TestUsers|TestUserRepository' -v .
```

Without `TEST_DB_*`, tests that need a database are skipped.