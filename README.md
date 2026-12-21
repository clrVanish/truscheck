# truscheck

Go backend for Truscheck: HTTP server with a health check endpoint and a PostgreSQL connection pool.

## Requirements

- Go 1.27.4 or later
- Docker Desktop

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