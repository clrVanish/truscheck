# truscheck

Go backend for Truscheck: HTTP server with a health check endpoint, user registration, login with bearer-token authentication and logout, rate limiting of the auth endpoints, authenticated check-in creation with cooldown, current check-in state (including the remaining cooldown), check-in history and aggregated check-in statistics endpoints, a PostgreSQL connection pool, and a Go-rendered web UI skeleton (`internal/web`).

## Requirements

- Go 1.27.5 or later
- Docker Desktop
- GNU Make (for migration commands; on Windows, for example, install `ezwinports.make` via winget)

## Running

1. Start PostgreSQL (see [PostgreSQL](#postgresql)).
2. Set the database password and run the app:

```powershell
$env:DB_PASSWORD = "your-password"
$env:WEB_COOKIE_SECURE = "false"

go run ./cmd/truscheck
```

`DB_PASSWORD` is required. Without it the application exits at startup with a configuration error.
If PostgreSQL is not reachable, the application also exits (connection timeout is 5 seconds).

Web session and CSRF cookies are `Secure` by default (`WEB_COOKIE_SECURE=true`), so they are meant for
HTTPS; for local `http://` development set `WEB_COOKIE_SECURE=false` explicitly (otherwise the browser
will not send the session cookie back and login will not stick).

By default, the server listens on `:5000`.

The HTTP server is started with timeouts: `ReadHeaderTimeout` 5 seconds, `ReadTimeout` 15 seconds,
`WriteTimeout` 15 seconds and `IdleTimeout` 60 seconds.

## Environment variables

### HTTP and logging

| Variable | Description | Default value |
|---|---|---|
| `HTTP_ADDR` | HTTP server address in host:port format | `:5000` |
| `LOG_LEVEL` | Logging level: DEBUG, INFO, WARN, ERROR | `INFO` |
| `WEB_COOKIE_SECURE` | Web cookie `Secure` flag and `__Host-` name prefix: `true` or `false` | `true` |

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

go run ./cmd/truscheck
```

On successful connection the application logs `connected to database` with host, port and database name.
The password is never logged.

### Check-in cooldown

| Variable | Description | Default value |
|---|---|---|
| `CHECKIN_COOLDOWN` | Minimum interval between two check-ins of one user; positive duration in seconds, minutes or hours (`30s`, `15m`, `2h`, composite `1h30m`) | `1h` |

`CHECKIN_COOLDOWN` is read only at startup; restart the application to apply a changed value.
An invalid value (empty string, `0`, a negative value, a number without a unit, unsupported units such as `ms`, `us`, `ns` or `d`, or any other string) is a configuration error: the application logs `failed to load configuration` and does not start the HTTP server.
The configured cooldown is returned to clients by `GET /api/v1/check-ins/current` (see [Current check-in state](#current-check-in-state)) and by the `429` `Retry-After` header of `POST /api/v1/check-ins`.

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

## Web pages

The same HTTP server (same port, no separate frontend service) serves the web pages, the BFF authorization layer and the embedded assets. The shared layout layer is in place: an auth layout (login, registration, error and 404 pages — no header or menu, centred card) and an app layout for `/`, `/history` and `/stats` with the header, adaptive navigation and logout button. Screen content (login/registration forms, home controls, history list, statistics), their loading/empty/error states and screen JavaScript are delivered in later tasks; the pages are minimal `html/template` stubs using the shared layouts.

| Method | Path | Description |
|---|---|---|
| GET | `/` | Home stub (session required) |
| GET | `/login` | Login stub; issues the pre-login CSRF cookie; `?expired=1` shows «Сессия истекла. Войдите снова.» |
| POST | `/login` | Form login (`username`, `password`, `_csrf`) → session cookie, `303 /` |
| GET | `/register` | Registration stub; issues the pre-login CSRF cookie |
| GET | `/history` | History stub (session required) |
| GET | `/stats` | Statistics stub (session required) |
| POST | `/logout` | Logout (`_csrf` + session cookie) → clears cookies, `Clear-Site-Data`, `303 /login` |
| GET | `/logout` | `405 Method Not Allowed` with `Allow: POST` |
| GET | `/assets/{version}/{path}` | Embedded design-system assets (versioned) |
| GET, HEAD | any other page path | HTML 404 page «Страница не найдена» + «На главную» (`/`) when `Accept` contains `text/html` and the path is not `/health` or `/api/*`; other unknown requests are delegated to the API unchanged |

- **Session cookie:** after a successful login the API `access_token` is stored only in an `HttpOnly`, `SameSite=Lax`, `Path=/`, `Domain`-less cookie named `truscheck_session` (or `__Host-truscheck_session` when `WEB_COOKIE_SECURE=true`, which also sets `Secure`); `Max-Age` is the remaining lifetime up to `expires_at` (capped at 24h, at least 1s for a positive lifetime). The cookie value is never logged, rendered in HTML or put in URLs. An unknown/expired token gets `401` from the API, so the web layer clears the cookie and redirects to `/login?expired=1`.
- **CSRF:** every mutating web `POST` route requires the `_csrf` form field verified on the server against a signed double-submit cookie (`truscheck_csrf` / `__Host-truscheck_csrf` before login; `truscheck_session_csrf` / `__Host-truscheck_session_csrf` bound to the session access token after login). Tokens are cryptographically random (`HMAC-SHA256` over a per-process key), accepted only from the POST body (never the query), never logged; a missing or invalid token returns a neutral `403` HTML page. `POST /login` uses the pre-login token; `POST /logout` uses the session token; `POST /register` and `POST /check-in` are added later with the same middleware.
- **In-process API calls:** the web layer calls the existing `api.NewHandler` in process (no network loopback) with the original client `RemoteAddr` (so the per-IP login/register rate limit sees the real client IP), `Authorization: Bearer <token>` from the session cookie and the unchanged JSON contract, with a 5s timeout. Upstream `5xx`/timeout errors produce a neutral error page without details.
- **Page protection:** `/`, `/history`, `/stats` validate the session cookie through `GET /api/v1/me`: no cookie → `303 /login`; API `401` → clear session and session CSRF cookies, `303 /login?expired=1`; `200` → `id`/`username`/`city` are stored in the request context for the page header; API `500`/timeout → neutral `500` error page with a «Повторить» link, cookie kept.
- **Logout:** `POST /logout` verifies the session CSRF token, calls `POST /api/v1/auth/logout` with the bearer token; `204` and `401` clear the session and session CSRF cookies (`Max-Age=0`), set `Clear-Site-Data: "cache", "cookies", "storage"` and redirect `303 /login`; `500`/timeout shows «Не удалось выйти. Попробуйте ещё раз.» with a «Повторить» link to `/` and keeps the cookies.
- **Shared layout, navigation and logout button:** protected pages render inside the app layout — `<header class="app-header">` with the «Truscheck» brand link to `/`, a `<nav aria-label="Основная навигация">` («Отметка» `/`, «История» `/history`, «Статистика» `/stats`) centred from `768px` with the current item marked `aria-current="page"` (white bold, no underline; the others are accent underlined), the username and a 44×44 logout button with the inline line `icon-logout` SVG (`aria-label="Выйти"`, `title="Выйти"`). Below `768px` the top menu is hidden: the home page shows «История» and «Статистика» links at the bottom, history and statistics show «Назад» to `/`. The logout button is a `POST /logout` form with the session `_csrf` token; a username of up to 32 characters is truncated with an ellipsis without overlapping the button; `<main id="main" class="page" tabindex="-1">` is the skip-link target. The auth layout (login, registration, error and 404 pages) renders the content inside a centred card without header or menu. No JavaScript is used; navigation is full page loads.
- **Error pages:** `404` renders «Страница не найдена» with a «На главную» link to `/` (anonymous, no session check, no echo of the request path); `403` renders «Запрос отклонён» with «Обновите страницу и попробуйте ещё раз.»; `500` renders «Что-то пошло не так» with a «Повторить» link to the current page when it is known (to `/login` for a failed login, to `/` for a failed logout). None of them expose internal details.
- **Caching and redirects:** private pages, login/register pages, web `POST` routes, redirects and error pages answer `Cache-Control: no-store`; static assets keep the immutable cache; `/health` and `/api/v1/*` are delegated unchanged (no web headers, no `no-store`). Redirects only target internal paths (`/login`, `/login?expired=1`, `/`); open redirects are rejected.
- **Templates and error pages:** `internal/web/templates/` — `base.html` (`<html lang="ru">`, viewport meta, skip-link, `{{template "layout" .}}`, local font preloads, stylesheet and SVG favicon), layouts `layouts/auth.html` (centred `auth-card`) and `layouts/app.html` (header, desktop navigation, profile with logout form, `<main>`, mobile navigation), one minimal page per route (`home`, `login`, `register`, `history`, `stats`, `not-found`, `error`), an `error.html` page (heading, message, optional «Повторить» link) and reusable inline SVG partials (`icon-eye`, `icon-eye-off`, `icon-copy`, `icon-check`, `icon-logout`, `illustration-underwear`). The page name selects the layout: `home`/`history`/`stats` use `app`, `login`/`register`/`error`/`not-found` use `auth`.
- **Design system:** `internal/web/assets/css/app.css` — framework-less mobile-first CSS with `@layer reset, base, layout, components, utilities`, the dark palette tokens (`#0F0F11`, `#141318`, `#1D1C21`, `#7C8BFE`, `#F2F2F4`, `#88888A`, `#48474D`, `#D1595B`), base components/states (button, field, card, link, error banner, spinner, skeleton, visually-hidden, skip-link) and layout components (`.auth-card`, `.app-header`, `.app-header__inner`, `.app-header__brand`, `.app-nav`, `.app-nav__link` with `[aria-current="page"]`, `.app-profile`, `.app-profile__name`, `.app-mobile-nav`, `.logout-form`, `.logout-button`), hover only under `(hover: hover) and (pointer: fine)`, 2 px accent `:focus-visible` outline, `:active` press feedback, reduced-motion handling, ≥44 px touch targets and a 768 px breakpoint.
- **Fonts:** self-hosted **Montserrat** (display/headings/buttons/numbers) and **Inter** (body) woff2 subsets with Cyrillic and Latin ranges, `font-display: swap`, stored under `internal/web/assets/fonts/`; no external CDN. OFL 1.1 license texts are in `internal/web/assets/fonts/OFL-Inter.txt` and `internal/web/assets/fonts/OFL-Montserrat.txt`.
- **Static caching:** assets are embedded with `go:embed` and referenced only through versioned URLs `/assets/<16-hex content hash>/<path>`; successful asset responses use `Cache-Control: public, max-age=31536000, immutable`. Wrong versions and unknown paths return `404`.
- **Security headers (web responses only):** `Content-Security-Policy: default-src 'self'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`; HTML is `text/html; charset=utf-8`. `/health` and `/api/v1/*` responses are delegated unchanged and do not get these headers.
- **Tests:** `internal/web` covers CSS/tokens, fonts/licenses, SVG partials, asset versioning/caching, template rendering, CSP/headers, API delegation, cookies, CSRF, page protection, logout, minimal login and error pages, layouts (auth layout without app chrome, app header/nav/logout form/`aria-current`, mobile nav per route, username escaping and long-name rendering) and the HTML 404 page with API delegation fallback checks (with a stub API handler); `session_integration_test.go` runs the login → protected page → logout flow and the per-IP rate limit against the real API and PostgreSQL (skipped without `TEST_DB_*`); `cmd/truscheck/web_test.go` verifies the real `run()` composition and the `WEB_COOKIE_SECURE` setting.

## API

The HTTP contract is also described in [docs/openapi.yaml](docs/openapi.yaml) (OpenAPI 3.0.3, version 0.4.0); the sections below document the same behaviour in prose.

`POST /api/v1/auth/register` and `POST /api/v1/auth/login` are rate limited per client IP: each endpoint accepts at most 10 requests per minute from one IP. Further requests are rejected before body validation and password hashing with `429 Too Many Requests`, `Content-Type: application/json`, `Retry-After` (integer seconds, at least 1) and body `{"error":"too many requests"}`. Rate-limited requests are not logged. Other endpoints are not rate limited.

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
| Too many requests from the client IP (rate limit: 10 requests per minute) | `429 Too Many Requests` (with `Retry-After`) | `{"error":"too many requests"}` |
| Any other failure (code generation, hashing, database, timeout) | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `409` body does not name the database constraint. The `500` body contains no database or internal error details; the cause is logged server-side only.

`404 Not Found` for unknown routes and `405 Method Not Allowed` for unsupported methods on the registration path (for example `GET /api/v1/auth/register`, with `Allow: POST`) remain the standard `ServeMux` plain-text responses, not JSON.

Logging: a successful registration logs `user registered` with `user_id` and `created_at` (UTC). Server-side failures log `user registration failed` with the error cause. Request bodies, passwords, password hashes, recovery codes and recovery code hashes are never logged, and client errors (`400`, `409`, `413`, `415`) are not logged with request values.

Password and recovery code hashing: Argon2id via `golang.org/x/crypto/argon2` with centralized parameters in `internal/auth` (`m=65536` KiB / 64 MiB, `t=3`, `p=2`, random 16-byte salt per value, 32-byte key). Each hash is stored as a PHC string `$argon2id$v=19$m=65536,t=3,p=2$<salt>$<key>` with unpadded base64 salt and key. Only hashes are stored in `users.password_hash` and `users.recovery_code_hash`; plaintext values are never stored. Access tokens are full-entropy random values and are stored only as SHA-256 hashes (see [Bearer token authentication](#bearer-token-authentication)); Argon2id is reserved for low-entropy user secrets. At most 4 Argon2id computations run concurrently process-wide (`internal/auth`), so parallel authentication requests cannot exhaust memory (about 64 MiB per hash) or CPU; registration and password verification queue for a free slot.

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
{"access_token":"<43-character opaque token>","expires_at":"2026-12-28T15:04:05.123456789Z"}
```

Response fields:

- `access_token`: opaque bearer token returned once at login; only its hash is stored in the database (see [Bearer token authentication](#bearer-token-authentication));
- `expires_at`: token expiry time in UTC (RFC3339Nano), 24 hours after login.

The response contains no username, password or password hash.

The login endpoint is rate limited per client IP (10 requests per minute; see [API](#api)); excess requests return `429` with `Retry-After` before the body is validated or the password is verified. A successful login issues a 24-hour access token that can be revoked early with `POST /api/v1/auth/logout` (see [Logout](#logout)).

Login errors are static JSON `{"error":"..."}` with `Content-Type: application/json`:

| Case | Status | Body |
|---|---|---|
| Malformed, unknown-field or trailing JSON, missing fields, invalid username/password | `400 Bad Request` | `{"error":"invalid request"}` |
| Wrong password or unknown username | `401 Unauthorized` | `{"error":"invalid credentials"}` |
| Request body larger than 16 KiB | `413 Request Entity Too Large` | `{"error":"request body too large"}` |
| Missing or non-JSON `Content-Type` | `415 Unsupported Media Type` | `{"error":"unsupported media type"}` |
| Too many requests from the client IP (rate limit: 10 requests per minute) | `429 Too Many Requests` (with `Retry-After`) | `{"error":"too many requests"}` |
| Any other failure (database, password verification, token generation, session storage) | `500 Internal Server Error` | `{"error":"internal server error"}` |

Wrong password and unknown username produce the same `401` status and the same body; the response does not reveal whether the username exists. A malformed username or password is rejected with `400` before any lookup.

The `500` body contains no database or internal error details; the cause is logged server-side only.

`404 Not Found` for unknown routes and `405 Method Not Allowed` for unsupported methods on the login path (for example `GET /api/v1/auth/login`, with `Allow: POST`) remain the standard `ServeMux` plain-text responses, not JSON.

Logging: a successful login logs `user logged in` with `user_id` and `expires_at` (UTC). Server-side failures log `user login failed` with the error cause. The access token, token hash, password, password hash, username and request body are never logged; `401` responses are not logged with request values.

### Bearer token authentication

Successful login issues an opaque access token:

- the token is generated with `crypto/rand` from 32 random bytes (256 bits of entropy) and encoded as unpadded base64url (43 characters);
- the lifetime is 24 hours from login; it is a fixed constant in code for the MVP and is not configurable through environment variables;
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

`GET /health`, `POST /api/v1/auth/register` and `POST /api/v1/auth/login` are public and require no token. The protected endpoints are `POST /api/v1/auth/logout` (see [Logout](#logout)), `POST /api/v1/check-ins` (see [Create check-in](#create-check-in)), `GET /api/v1/check-ins/current` (see [Current check-in state](#current-check-in-state)), `GET /api/v1/me` (see [Current user profile](#current-user-profile)), `GET /api/v1/me/check-ins` (see [Check-in history](#check-in-history)) and `GET /api/v1/stats` (see [Check-in statistics](#check-in-statistics)): each is wrapped by `requireAuth` and reads the authenticated user ID and token hash only from the request context. `GET /api/v1/check-ins` is not a route: the path belongs to `POST` only and answers `405 Method Not Allowed` with `Allow: POST` for `GET`.

MVP limitations: there is no refresh token, session rotation or automatic cleanup of expired sessions. The token of the current request can be revoked early with `POST /api/v1/auth/logout`; other sessions of the same user stay valid until their `expires_at` (24 hours after login). Expired and revoked tokens are rejected on authentication.

### Logout

```http
POST /api/v1/auth/logout
Authorization: Bearer <access_token>
```

Revokes the bearer token used for this request by deleting its session row. No request body is expected: the body is ignored and `Content-Type` is not required.

Successful response: `204 No Content` with an empty body and no `Content-Type` header. The revoked token is rejected with `401 Unauthorized` and `{"error":"unauthorized"}` afterwards; other sessions of the same user are not affected.

Error responses:

| Case | Status | Body |
|---|---|---|
| Missing, malformed, unknown or expired bearer token | `401 Unauthorized` | `{"error":"unauthorized"}` |
| Method other than `POST` | `405 Method Not Allowed` (with `Allow: POST`) | ServeMux plain text |
| Any internal or database failure | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `500` body contains no database or internal error details; the cause is logged server-side only.

Logging: a successful logout logs `user logged out` with `user_id`. Server-side failures log `user logout failed` with the error cause. Access tokens, token hashes, passwords and request bodies are never logged; `401` responses are not logged with request values.

### Current user profile

```http
GET /api/v1/me
Authorization: Bearer <access_token>
```

Returns the profile of the authenticated user. The endpoint is read-only.

Rules:

- `Authorization: Bearer <access_token>` is required; missing, malformed, unknown, expired or revoked tokens return `401 Unauthorized` with `{"error":"unauthorized"}` from the authentication middleware (see [Bearer token authentication](#bearer-token-authentication)).
- No query parameters are accepted: any query parameter (for example `?user_id=<uuid>`) or a malformed query string returns `400 Bad Request` with `{"error":"invalid request"}`.
- The owner is taken only from the bearer token via `requireAuth` and the request context; `user_id` is never accepted from the query, headers or body.
- `id` is the user UUID from the authentication context; `username`, `city` and `created_at` come from the `users` table.
- `created_at` is returned in UTC as RFC3339Nano with a `Z` suffix.
- `password_hash`, `recovery_code_hash` and any other secrets are never returned.

Successful response (`200 OK`, `Content-Type: application/json`) with exactly the four fields:

```json
{"id":"6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60","username":"alice_01","city":"Другой","created_at":"2026-12-26T15:04:05.123456789Z"}
```

Error responses:

| Case | Status | Body |
|---|---|---|
| Any query parameter or malformed query string | `400 Bad Request` | `{"error":"invalid request"}` |
| Missing, malformed, unknown, expired or revoked bearer token | `401 Unauthorized` | `{"error":"unauthorized"}` |
| Method other than `GET` | `405 Method Not Allowed` (with `Allow: GET, HEAD`) | ServeMux plain text |
| Any internal or database failure | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `500` body contains no database or internal error details; the cause is logged server-side only.

Logging: successful reads are not logged. A server-side failure logs `current user failed` with the error cause; access tokens, token hashes, passwords, password/recovery hashes, user IDs, query strings and profile values are never logged.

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

`404 Not Found` for unknown routes and `405 Method Not Allowed` for unsupported methods on the check-in paths remain the standard `ServeMux` plain-text responses, not JSON: `GET /api/v1/check-ins` answers `405` with `Allow: POST` (the path is for check-in creation only; history lives at `/api/v1/me/check-ins`), and `PUT`, `POST` or `DELETE` on `/api/v1/check-ins/current`, `/api/v1/me`, `/api/v1/me/check-ins` or `/api/v1/stats` answer `405` with `Allow: GET, HEAD`.

Logging: a successful check-in logs `check-in created` with `check_in_id`, `user_id`, `status` and `created_at` (UTC). Server-side failures log `check-in creation failed` with the error cause. Access tokens, token hashes, passwords, request bodies and cooldown values are never logged; `400`, `401`, `413` and `415` responses are not logged with request values. A `429` cooldown rejection is not logged as `check-in created` and not logged as a server failure.

### Current check-in state

```http
GET /api/v1/check-ins/current
Authorization: Bearer <access_token>
```

Returns the authenticated user's latest check-in together with the cooldown state. The endpoint is read-only: it never recomputes, updates or deletes stored check-in rows.

Rules:

- `Authorization: Bearer <access_token>` is required; missing, malformed, unknown or expired tokens return `401 Unauthorized` with `{"error":"unauthorized"}` from the authentication middleware (see [Bearer token authentication](#bearer-token-authentication)).
- No query parameters are accepted: any query parameter (for example `?user_id=<uuid>`) or a malformed query string returns `400 Bad Request` with `{"error":"invalid request"}`.
- The owner is taken only from the bearer token via `requireAuth` and the request context; the client cannot pass or override `user_id` through the query, headers or body.
- The latest event is selected by `created_at DESC, id DESC` (deterministic tie-breaker by `id`).
- `created_at` is returned in UTC as RFC3339Nano with a `Z` suffix.
- Cooldown fields are computed with database time (`clock_timestamp()`, the same clock as `POST /api/v1/check-ins`) and `CHECKIN_COOLDOWN`:
  - cooldown active (database now is earlier than `created_at + cooldown`): `next_allowed_at` is `created_at + cooldown` in UTC and `remaining_seconds` is the remaining time rounded up to whole seconds (at least `1`); it agrees within one second with the `Retry-After` of `429`;
  - cooldown expired (database now is at or after `created_at + cooldown`): `next_allowed_at` is `null` and `remaining_seconds` is `0`, and a new check-in is allowed;
  - no check-ins: `id`, `status`, `created_at` and `next_allowed_at` are `null` and `remaining_seconds` is `0`.

Successful response (`200 OK`, `Content-Type: application/json`) when the user has at least one check-in and the cooldown is active:

```json
{"id":"0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f61","status":"wearing_underwear","created_at":"2026-12-27T10:11:12.123456Z","next_allowed_at":"2026-12-27T11:11:12.123456Z","remaining_seconds":45}
```

When the cooldown has expired, the check-in fields stay and the cooldown fields are cleared:

```json
{"id":"0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f61","status":"wearing_underwear","created_at":"2026-12-27T10:11:12.123456Z","next_allowed_at":null,"remaining_seconds":0}
```

When the user has no check-ins, the endpoint returns `200 OK` with the check-in fields and `next_allowed_at` set to `null` and `remaining_seconds` set to `0` — there is no fictitious initial state:

```json
{"id":null,"status":null,"created_at":null,"next_allowed_at":null,"remaining_seconds":0}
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

### Check-in statistics

```http
GET /api/v1/stats
Authorization: Bearer <access_token>
```

Returns aggregated statistics of the latest check-in of every user with at least one check-in, country-wide (all cities) and per city. The endpoint is read-only.

Calculation rules:

- Every user with at least one row in `check_ins` counts, across all cities; users without check-ins are excluded.
- A user's state is their latest check-in ordered by `created_at DESC, id DESC`, regardless of how old it is — there is no time window ("now" is simply the user's latest check-in).
- `users_with_checkins` is the number of counted users (country or city).
- `not_wearing_underwear_percent = round(not_wearing_count * 100 / users_with_checkins)` (rounded with `math.Round`) and `wearing_underwear_percent = 100 - not_wearing_underwear_percent`, so when `users_with_checkins > 0` the two percentages sum to exactly `100`. When `users_with_checkins = 0`, both percentages are `0`.
- `cities` contains one row per city (`users.city`) computed only from that city's users with check-ins; cities without such users are absent. `cities` is always an array (`[]`, never `null`) ordered by city name ascending. The country totals equal the sum of the city counts.

Successful response example (`200 OK`, `Content-Type: application/json`):

```json
{"wearing_underwear_percent":73,"not_wearing_underwear_percent":27,"users_with_checkins":1234,"cities":[{"city":"Другой","wearing_underwear_percent":73,"not_wearing_underwear_percent":27,"users_with_checkins":1234}]}
```

Nobody has check-ins yet:

```json
{"wearing_underwear_percent":0,"not_wearing_underwear_percent":0,"users_with_checkins":0,"cities":[]}
```

Error responses:

| Case | Status | Body |
|---|---|---|
| Any query parameter or malformed query string | `400 Bad Request` | `{"error":"invalid request"}` |
| Missing, malformed, unknown, expired or revoked bearer token | `401 Unauthorized` | `{"error":"unauthorized"}` |
| Method other than `GET` | `405 Method Not Allowed` (with `Allow: GET, HEAD`) | ServeMux plain text |
| Any internal or database failure | `500 Internal Server Error` | `{"error":"internal server error"}` |

The `500` body contains no database or internal error details; the cause is logged server-side only.

Logging: successful reads are not logged. A server-side failure logs `check-in statistics failed` with the error cause; access tokens, token hashes, passwords, user IDs, query strings and response values are never logged.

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

Only the lowercase hex SHA-256 hash of an access token is stored in `sessions.token_hash`; plaintext tokens are never stored. Each login inserts a new session row, so one user may have several active sessions. Tokens are valid for 24 hours from login; `POST /api/v1/auth/logout` deletes the session row of the current token. Expired sessions remain stored until removed manually or by a future cleanup feature, but tokens for them are rejected by authentication.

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

Package `internal/session` provides `Create`, `GetByTokenHash` and `DeleteByTokenHash` for the `sessions` table, also with a `context.Context` and parameterized queries.

- Invalid input returns `ErrInvalidUserID`, `ErrInvalidTokenHash` or `ErrInvalidExpiresAt` without querying the database.
- A missing session returns an error matching both `ErrNotFound` and `pgx.ErrNoRows`.
- Other database errors keep their cause (for example `*pgconn.PgError` with codes `23505` for duplicate `token_hash` or `23503` for an unknown `user_id`) and never match `ErrNotFound`.
- `GetByTokenHash` returns expired sessions as well; expiry is enforced by the authentication middleware.
- `DeleteByTokenHash` deletes the session row of the given hash; deleting a missing hash succeeds and changes nothing (logout is idempotent at the repository level), and an empty or whitespace-only hash returns `ErrInvalidTokenHash` without querying the database.

Package `internal/checkin` provides `Create`, `Latest`, `ListByUser` and `Stats` for the `check_ins` table with a `context.Context` and parameterized queries; check-ins are immutable, so there are no update or delete methods.

- `Create` rejects invalid input with `ErrInvalidUserID`, `ErrInvalidStatus` or `ErrInvalidCooldown` without querying the database.
- `Create` takes the cooldown in its parameters, generates the UUID v4 in Go and runs the cooldown check and the insert atomically in one transaction under a per-user advisory lock, using `clock_timestamp()` for both the check and the new row; it returns the created row with `created_at` converted to UTC.
- When the cooldown is active it returns `*CooldownError` (matching `ErrCooldownActive`, with `RetryAfter` set to the remaining duration) without inserting a row; the rollback releases the transaction and the lock.
- Database errors keep their cause (for example `*pgconn.PgError` with code `23503` for an unknown `user_id` or `23514` for a rejected `status`), roll the transaction back and never match `ErrInvalidUserID`, `ErrInvalidStatus`, `ErrInvalidCooldown` or `ErrCooldownActive`.
- `Latest` takes the user id and the cooldown and returns `LatestState{CheckIn, Remaining}`: the user's latest check-in ordered by `created_at DESC, id DESC` plus the remaining cooldown (`0` when the cooldown has expired), computed with database time (`clock_timestamp()`); when the user has no check-ins it returns an error matching both `ErrNotFound` and `pgx.ErrNoRows` (the same not-found contract as `internal/user` and `internal/session`). A nil `user_id` returns `ErrInvalidUserID` and a non-positive cooldown returns `ErrInvalidCooldown` without querying the database (user id is validated first).
- `ListByUser` takes `ListCheckInsParams{UserID, Limit, Cursor}` and returns a `HistoryPage{Items, NextCursor}`: only the given user's rows ordered `created_at DESC, id DESC`, at most `Limit` items, with `NextCursor` set to the last returned row when more rows exist (the query fetches `Limit+1` rows) and `nil` on the last page. `Items` is never `nil` (an empty slice for no rows), and a given cursor returns strictly older rows through the keyset predicate `(created_at, id) < (cursor.CreatedAt, cursor.ID)`.
- `ListByUser` accepts `Limit` in `1..MaxHistoryLimit` (`DefaultHistoryLimit` = 20, `MaxHistoryLimit` = 100) and a cursor with a non-zero `CreatedAt` and a non-nil `ID`; invalid input returns `ErrInvalidUserID`, `ErrInvalidLimit` or `ErrInvalidCursor` without querying the database.
- `Stats` takes only the context and returns `Stats{WearingUnderwearPercent, NotWearingUnderwearPercent, UsersWithCheckins, Cities}`: one SQL statement takes the latest check-in of every user (`DISTINCT ON (check_ins.user_id)` ordered by `user_id, created_at DESC, id DESC`), joins `users` for `city` and counts the statuses per city (`ORDER BY users.city ASC`); percentages are computed in Go from those counts (not-wearing rounded with `math.Round`, wearing as `100 - not_wearing`, both `0` at a zero total), `Cities` is never `nil`, and the country totals are the sums of the city counts.
- `Latest`, `ListByUser` and `Stats` are read-only parameterized `SELECT`s (no transaction, lock or write); `created_at` is returned in UTC.

User registration exists as `POST /api/v1/auth/register` (see [User registration](#user-registration)), login as `POST /api/v1/auth/login` (see [Login](#login)), logout as `POST /api/v1/auth/logout` (see [Logout](#logout)), the current user profile as `GET /api/v1/me` (see [Current user profile](#current-user-profile)), check-in creation as `POST /api/v1/check-ins` (see [Create check-in](#create-check-in)), current check-in state as `GET /api/v1/check-ins/current` (see [Current check-in state](#current-check-in-state)), check-in history as `GET /api/v1/me/check-ins` (see [Check-in history](#check-in-history)) and aggregated check-in statistics as `GET /api/v1/stats` (see [Check-in statistics](#check-in-statistics)). Password reset and other endpoints are not implemented yet.

## Project layout

```text
cmd/truscheck/       entry point: main, HTTP server lifecycle, shutdown, JSON logger
internal/config/     environment configuration
internal/api/        HTTP routes, handlers, middleware, rate limiting, JSON helpers
internal/web/        web pages: templates, session cookies, CSRF, page protection, logout, embedded assets, headers
internal/auth/       Argon2id hashing/verification, recovery codes, access tokens
internal/user/       user model and repository
internal/session/    session model and repository
internal/checkin/    check-in model and repository
internal/db/         PostgreSQL pool and goose migrations (internal/db/migrations)
internal/db/dbtest/  shared PostgreSQL integration-test helpers
docs/openapi.yaml    OpenAPI specification
```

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

Check dependencies for known vulnerabilities:

```powershell
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

### Integration tests with a real database

`internal/db/dbtest` provides the shared helpers for PostgreSQL integration tests: it reads `TEST_DB_*`, skips the test when any variable is missing, creates a unique throwaway database (`truscheck_migrations_test_<hex>`) per test and drops it `WITH (FORCE)` in `t.Cleanup` (even on failure). Migrations are applied from `internal/db/migrations`. `TEST_DB_USER` needs `CREATEDB`:

```powershell
$env:TEST_DB_HOST = "localhost"
$env:TEST_DB_PORT = "5432"
$env:TEST_DB_NAME = "truscheck_test"
$env:TEST_DB_USER = "truscheck_test"
$env:TEST_DB_PASSWORD = "your-test-password"

go test -run TestNewDBPool$ -v ./internal/db
go test -run TestMigrations -v ./internal/db
```

Use a dedicated test user/database, not the development database; integration tests create only their own throwaway databases. Integration tests use a per-test timeout of 30 seconds.

### Package tests

Package tests can be run without a database; the PostgreSQL integration tests inside these packages are skipped unless `TEST_DB_*` are set (see the database-backed commands below):

```powershell
go test -v ./cmd/truscheck
go test -v ./internal/config
go test -v ./internal/auth
go test -v ./internal/user
go test -v ./internal/session
go test -v ./internal/checkin
go test -v ./internal/db
go test -v ./internal/api
go test -v ./internal/web
```

`cmd/truscheck` covers configuration errors at startup, the `run()` lifecycle, server timeouts, graceful shutdown and the logger (plus the web+API composition in `web_test.go`). `internal/config` covers configuration parsing and validation (`HTTP_ADDR`, `LOG_LEVEL`, `DB_*`, `CHECKIN_COOLDOWN`). `internal/auth` covers password validation/hashing/verification, the Argon2id concurrency limit, recovery code and access token generation/hashing. `internal/user`, `internal/session` and `internal/checkin` cover domain validation and the repositories. `internal/db` covers the pool configuration and the goose migrations. `internal/api` covers the HTTP handlers, authentication middleware, rate limiting, logout, profile, check-in and statistics endpoints with `httptest` stubs; its integration tests are skipped unless `TEST_DB_*` (`TEST_DB_USER` with `CREATEDB`) are set. `internal/web` covers the web skeleton and session layer: embedded assets and versioning, CSS design-system invariants, SVG icons/illustration, templates and stub pages, security headers, API delegation, session/CSRF cookies, page protection, logout, minimal login and error pages (no database for unit tests); its integration test needs `TEST_DB_*`.

Database-backed tests (skipped without `TEST_DB_*`):

```powershell
# PostgreSQL integration tests of the HTTP endpoints (registration, login, logout, middleware, profile, check-ins, cooldown, reads, statistics)
go test -run 'TestRegisterIntegration|TestLoginIntegration|TestLogoutIntegration|TestMiddlewareIntegration|TestMeIntegration|TestCheckInsIntegration|TestCheckInCooldown|TestCheckInsReadIntegration|TestStatsIntegration' -v ./internal/api

# Migrations, pool and repository integration tests
go test -run 'TestUsers|TestSessions|TestCheckInsMigration|TestMigrations|TestNewDBPool' -v ./internal/db
go test -run 'TestUserRepository' -v ./internal/user
go test -run 'TestSessionRepository' -v ./internal/session
go test -run 'TestCheckInRepository' -v ./internal/checkin
go test -run 'TestWebSessionIntegration' -v ./internal/web

# Run everything with the test database configured, including race detection
go test -count=1 ./...
go test -race -count=1 ./...
```

Without `TEST_DB_*`, tests that need a database are skipped (`go test -v ./...` shows `--- SKIP`).