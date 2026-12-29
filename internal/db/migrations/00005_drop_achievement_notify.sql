-- +goose Up

-- The server that runs the game announces achievements itself, so nothing
-- listens to achievement_unlocked any more.
DROP TRIGGER trg_02_notify_achievement_earned ON player_achievements;
DROP FUNCTION trg_02_notify_achievement_earned();
