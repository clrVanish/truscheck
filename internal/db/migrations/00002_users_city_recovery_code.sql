-- +goose Up
-- Deleting existing users irreversibly loses all stored accounts; accepted for MVP.
DELETE FROM users;

DROP INDEX users_email_lower_key;
ALTER TABLE users DROP COLUMN email;
ALTER TABLE users ADD COLUMN city TEXT NOT NULL DEFAULT 'Другой';
ALTER TABLE users ADD COLUMN recovery_code_hash TEXT NOT NULL;

-- +goose Down
-- Rolling back removes city and recovery_code_hash and restores the email column.
-- Deleted users are gone and their email values cannot be restored.
DELETE FROM users;

ALTER TABLE users DROP COLUMN recovery_code_hash;
ALTER TABLE users DROP COLUMN city;
ALTER TABLE users ADD COLUMN email TEXT NOT NULL;
CREATE UNIQUE INDEX users_email_lower_key ON users (lower(email));
