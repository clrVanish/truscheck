-- +goose Up
CREATE TABLE check_ins (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    status TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT check_ins_status_check CHECK (status IN ('wearing_underwear', 'not_wearing_underwear'))
);

CREATE INDEX check_ins_user_id_created_at_idx ON check_ins (user_id, created_at DESC);

-- +goose Down
-- Dropping the check_ins table permanently deletes all recorded check-in history and cannot be restored.
DROP TABLE check_ins;
