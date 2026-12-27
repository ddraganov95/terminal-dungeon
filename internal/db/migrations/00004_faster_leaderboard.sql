-- +goose Up

-- Holds everything the leaderboard sorts by, so finding a rank or a page reads
-- only the index. user_id decides between equal scores reached at the same time.
CREATE INDEX user_stats_leaderboard
ON user_stats (highest_score DESC, highest_score_achieved_at, user_id);

DROP INDEX idx_users_leaderboard;

-- The leaderboard skips guests, who are few compared to players.
CREATE INDEX users_guests ON users (user_id) WHERE is_guest;
