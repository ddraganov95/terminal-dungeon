-- +goose Up

-- The whole schema as it was when Goose was introduced. Databases created before
-- that already have all of it, so every statement here must be safe to repeat.
-- Later migrations don't need that.

-- Tables

CREATE TABLE IF NOT EXISTS users (
user_id UUID Primary Key DEFAULT gen_random_uuid(), /* REMOVE DEFAULT AND RAISE EXCEPTION IF its not passed.*/
player_id varchar(20) Unique NOT NULL,
last_login TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_stats (
user_id UUID PRIMARY KEY references users(user_id) ON DELETE CASCADE,
total_xp_gained bigint DEFAULT 0,
total_damage_dealt bigint DEFAULT 0,
total_damage_taken bigint DEFAULT 0,
total_levels_completed int DEFAULT 0,
total_game_time bigint DEFAULT 0,
total_deaths int DEFAULT 0,
highest_player_level int DEFAULT 1,
total_enemies_killed int DEFAULT 0,
total_achievement_points int DEFAULT 0,
highest_score int DEFAULT 0,
highest_score_achieved_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS achievements (
    achievement_id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code VARCHAR(50) UNIQUE NOT NULL,
    title VARCHAR(100) NOT NULL,
    description TEXT NOT NULL,
    points INT NOT NULL DEFAULT 0,
    requirements JSONB NOT NULL,
    is_global_announcement BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS player_achievements_progress(
    user_id UUID REFERENCES users(user_id) ON DELETE CASCADE,
    achievement_id UUID REFERENCES achievements(achievement_id) ON DELETE CASCADE,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    current_progress JSONB NOT NULL,
    PRIMARY KEY(user_id,achievement_id)
);

CREATE TABLE IF NOT EXISTS global_chat_messages(
    message_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    message VARCHAR(70) NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS player_achievements (
    user_id UUID REFERENCES users(user_id) ON DELETE CASCADE,
    achievement_id UUID REFERENCES achievements(achievement_id) ON DELETE CASCADE,
    unlocked_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY(user_id,achievement_id)
);

CREATE TABLE IF NOT EXISTS user_configuration (
    user_id UUID PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
    config JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS games(
    game_id UUID PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    server_host VARCHAR(255) NOT NULL,
    status VARCHAR(20) NOT NULL,
    ended_at           TIMESTAMPTZ,
    termination_reason VARCHAR(20)
);

ALTER TABLE games ALTER COLUMN ended_at DROP DEFAULT;

CREATE TABLE IF NOT EXISTS games_stats (
    game_id            UUID PRIMARY KEY REFERENCES games(game_id) ON DELETE CASCADE,
    total_levels       INT DEFAULT 0,
    levels_completed   INT DEFAULT 0,
    players_connected  INT DEFAULT 0,
    player_deaths      INT DEFAULT 0,
    enemies_spawned    INT DEFAULT 0,
    enemies_killed     INT DEFAULT 0,
    empty_minutes      INT DEFAULT 0,
    duration_seconds   INT DEFAULT 0
);

ALTER TABLE games_stats DROP COLUMN IF EXISTS ended_at;
ALTER TABLE games_stats DROP COLUMN IF EXISTS termination_reason;

CREATE TABLE IF NOT EXISTS game_events(
    event_id BIGINT GENERATED ALWAYS AS IDENTITY (START WITH 1000000) PRIMARY KEY,
    game_id UUID NOT NULL REFERENCES games(game_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL,
    type VARCHAR(20) NOT NULL DEFAULT 'undefined',
    text TEXT NOT NULL
);

-- Functions

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION global_chat_message_send(
p_user_id UUID,
p_message VARCHAR(70),
p_broadcast VARCHAR(100)
)
RETURNS VOID
LANGUAGE plpgsql
AS $$
BEGIN

INSERT INTO global_chat_messages (user_id, message)
VALUES (p_user_id, p_message);

PERFORM pg_notify('global_chat',p_broadcast);

END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION player_achievement_unlock(p_user_id UUID,p_achievement_id UUID)
RETURNS VOID
LANGUAGE plpgsql
AS $$
BEGIN

INSERT INTO player_achievements (user_id,achievement_id)
VALUES (p_user_id,p_achievement_id)
ON CONFLICT (user_id, achievement_id) DO NOTHING; -- repeat unlock: no-op, triggers (points, NOTIFY) do not fire

DELETE FROM player_achievements_progress
WHERE user_id=p_user_id AND achievement_id = p_achievement_id;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trg_01_create_default_game_stats()
RETURNS TRIGGER AS $$
BEGIN
INSERT INTO games_stats(game_id)
VALUES (NEW.game_id)
ON CONFLICT (game_id) DO NOTHING;
RETURN NEW;
END;
$$
Language plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trg_01_create_default_user_stats()
RETURNS TRIGGER AS $$
BEGIN
INSERT INTO user_stats(user_id)
VALUES (NEW.user_id)
ON CONFLICT (user_id) DO NOTHING;
RETURN NEW;
END;
$$
Language plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trg_01_update_achievment_user()
    RETURNS TRIGGER AS $$
    DECLARE
    achievement_points INT;
    BEGIN
    SELECT points
    INTO achievement_points
    FROM achievements
    WHERE achievement_id = NEW.achievement_id;

    UPDATE user_stats
    SET total_achievement_points = total_achievement_points + achievement_points
    WHERE user_id = NEW.user_id;
    RETURN NEW;
    END;
    $$
    LANGUAGE plpgsql;;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trg_02_notify_achievement_earned()
RETURNS TRIGGER AS $$
DECLARE
    v_payload TEXT;
BEGIN
    SELECT json_build_object(
        'player_id', u.player_id,
        'title', a.title,
        'is_global_announcement', a.is_global_announcement
    )::text
    INTO v_payload
    FROM users u, achievements a
    WHERE u.user_id = NEW.user_id
      AND a.achievement_id = NEW.achievement_id;

    PERFORM pg_notify('achievement_unlocked', v_payload);

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- Triggers

CREATE OR REPLACE TRIGGER trg_01_create_default_game_stats
AFTER INSERT
ON games
FOR EACH ROW EXECUTE FUNCTION trg_01_create_default_game_stats();

CREATE OR REPLACE TRIGGER trg_01_update_achievment_user
AFTER INSERT
ON player_achievements
FOR EACH ROW
EXECUTE FUNCTION trg_01_update_achievment_user();

CREATE OR REPLACE TRIGGER trg_02_notify_achievement_earned
AFTER INSERT
ON player_achievements
FOR EACH ROW
EXECUTE FUNCTION trg_02_notify_achievement_earned();

CREATE OR REPLACE TRIGGER trg_01_create_default_user_stats
AFTER INSERT
ON users
FOR EACH ROW EXECUTE FUNCTION trg_01_create_default_user_stats();

-- Achievements

INSERT INTO achievements (code, title, description, points, requirements, is_global_announcement)
VALUES (
    'gbl_slr_aprntc',
    'Goblin Slayer Apprentice',
    'Kill 10 goblins',
    10,
    '[
        {
            "group_id": 1,
            "req_type": "kill:goblin",
            "target_value": 10
        }
    ]'::jsonb,
    true
)
ON CONFLICT (code) DO NOTHING;

INSERT INTO achievements (code, title, description, points, requirements)
VALUES (
    'bgnr_slyr',
    'Beginner Slayer',
    'Kill 10 goblins OR 1 archer',
    20,
    '[
        {
            "group_id": 1,
            "req_type": "kill:goblin",
            "target_value": 10
        },
        {
            "group_id": 2,
            "req_type": "kill:archer",
            "target_value": 1
        }
    ]'::jsonb
)
ON CONFLICT (code) DO NOTHING;

INSERT INTO achievements (code, title, description, points, requirements)
VALUES (
    'pro_slyr',
    'Professional Slayer',
    'Kill 250 goblins OR 50 archers',
    50,
    '[
        {
            "group_id": 1,
            "req_type": "kill:goblin",
            "target_value": 250
        },
        {
            "group_id": 2,
            "req_type": "kill:archer",
            "target_value": 50
        }
    ]'::jsonb
)
ON CONFLICT (code) DO NOTHING;

INSERT INTO achievements (code, title, description, points, requirements)
VALUES (
    'spdy_gbl_slyr',
    'Speedy Goblin Slayer',
    'Complete level in under 60 seconds AND kill 3 goblins',
    100,
    '[
        {
            "group_id": 1,
            "req_type": "time:level_speedrun",
            "target_value": 60
        },
        {
            "group_id": 1,
            "req_type": "kill:goblin",
            "target_value": 3
        }
    ]'::jsonb
)
ON CONFLICT (code) DO NOTHING;
INSERT INTO achievements (code, title, description, points, requirements)
VALUES (
    'gm_gbl_slyr',
    'ACH_SLAYER_SAME_GAME',
    'KILL 3 Goblins in the same game',
    100,
    '[
        {
            "group_id": 1,
            "req_type": "game:default",
            "target_value": 0
        },
        {
            "group_id": 1,
            "req_type": "kill:goblin",
            "target_value": 3
        }
    ]'::jsonb
)
ON CONFLICT (code) DO NOTHING;

-- Indexes

CREATE INDEX IF NOT EXISTS idx_users_player_id ON users(player_id);
CREATE INDEX IF NOT EXISTS idx_users_leaderboard ON user_stats(highest_score DESC, highest_score_achieved_at ASC);

CREATE INDEX IF NOT EXISTS idx_achievements_reqs ON achievements USING GIN (requirements);

CREATE INDEX IF NOT EXISTS idx_global_chat_created_at ON global_chat_messages (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_games_active
ON games(game_id)
WHERE status='active';

CREATE INDEX IF NOT EXISTS idx_gane_events_game_id ON game_events(game_id);
