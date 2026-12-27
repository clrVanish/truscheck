-- +goose Up
CREATE TABLE sessions (
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash TEXT PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
-- Dropping the sessions table invalidates all issued access tokens (users must log in again); cannot be restored.
DROP TABLE sessions;
