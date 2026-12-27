-- +goose Up

-- user_id is the Cognito user ID (sub), or a random UUID for a guest. It has no
-- foreign key: on a first login the session exists before the player picks a
-- name, and the users row is created only then.
CREATE TABLE sessions (
    token_hash BYTEA PRIMARY KEY,
    user_id    UUID NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);

ALTER TABLE users ADD COLUMN is_guest BOOLEAN NOT NULL DEFAULT FALSE;

-- "Dragan" and "dragan" are the same name.
CREATE UNIQUE INDEX users_player_id_lower ON users (lower(player_id));
