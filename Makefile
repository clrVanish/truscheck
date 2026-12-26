GOOSE     := go tool goose
GOOSE_DIR := internal/db/migrations

# Defaults match the application's load_config.go.
DB_HOST    ?= localhost
DB_PORT    ?= 5432
DB_NAME    ?= truscheck
DB_USER    ?= truscheck
DB_SSLMODE ?= disable

# Convenience DSN built from the application's DB_* env vars.
# NOTE: $(DB_PASSWORD) is interpolated verbatim. If the password contains
# URI-reserved characters (@ : / % # ? & + =), export a pre-encoded DB_DSN
# instead, e.g.:
#   DB_DSN='postgres://user:p%40ss%2Fword@host:5432/db?sslmode=disable' make migrate-up
DB_DSN    ?= postgres://$(DB_USER):$(DB_PASSWORD)@$(DB_HOST):$(DB_PORT)/$(DB_NAME)?sslmode=$(DB_SSLMODE)

.PHONY: migrate-up migrate-down migrate-status migrate-validate

## Apply all pending migrations
migrate-up:
	@$(GOOSE) -env=none -dir $(GOOSE_DIR) postgres "$(DB_DSN)" up

## Roll back the most recent migration
migrate-down:
	@$(GOOSE) -env=none -dir $(GOOSE_DIR) postgres "$(DB_DSN)" down

## Show migration status
migrate-status:
	@$(GOOSE) -env=none -dir $(GOOSE_DIR) postgres "$(DB_DSN)" status

## Check migration file structure without a database
migrate-validate:
	@$(GOOSE) -dir $(GOOSE_DIR) validate
