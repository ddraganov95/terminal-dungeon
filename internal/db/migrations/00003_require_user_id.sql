-- +goose Up

-- The game always passes the ID: Cognito's for an account, a random one for a
-- guest. Without the default, an insert that forgets it fails.
ALTER TABLE users ALTER COLUMN user_id DROP DEFAULT;
