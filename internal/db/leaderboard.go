package db

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
)

type UserLeaderboardView struct {
	UserID       uuid.UUID `db:"user_id"`
	PlayerID     string    `db:"player_id"`
	HighestScore int       `db:"highest_score"`
	Rank         int       `db:"rank"`
}

// FetchUserLeaderboard returns the page the user is on, or the first page for a
// guest. Guests are not ranked.
func (db *Database) FetchUserLeaderboard(ctx context.Context, userID uuid.UUID, pageSize int) ([]UserLeaderboardView, error) {
	const query = `
WITH me AS (
    SELECT us.highest_score, us.highest_score_achieved_at, us.user_id
    FROM user_stats us JOIN users u ON u.user_id = us.user_id
    WHERE us.user_id = $1 AND NOT u.is_guest
)
SELECT count(*)
FROM user_stats us, me
WHERE us.highest_score >= me.highest_score
  AND (us.highest_score > me.highest_score
       OR (us.highest_score_achieved_at, us.user_id) < (me.highest_score_achieved_at, me.user_id))
  AND us.user_id NOT IN (SELECT user_id FROM users WHERE is_guest);
`

	var playersAhead int
	if err := db.pool.QueryRow(ctx, query, userID).Scan(&playersAhead); err != nil {
		return nil, fmt.Errorf("failed to query leaderboard rank: %w", err)
	}
	return db.FetchLeaderboardPage(ctx, playersAhead/pageSize+1, pageSize)
}

// FetchLeaderboardPage returns one row more than pageSize if there is a next page.
// It picks the rows from the index alone and only then looks up their names.
func (db *Database) FetchLeaderboardPage(ctx context.Context, pageNum int, pageSize int) ([]UserLeaderboardView, error) {
	const query = `
WITH page AS (
    SELECT user_id, highest_score, highest_score_achieved_at
    FROM user_stats
    WHERE user_id NOT IN (SELECT user_id FROM users WHERE is_guest)
    ORDER BY highest_score DESC, highest_score_achieved_at, user_id
    LIMIT $1 OFFSET $2
)
SELECT
    p.user_id,
    u.player_id,
    p.highest_score,
    ($2 + ROW_NUMBER() OVER (ORDER BY p.highest_score DESC, p.highest_score_achieved_at, p.user_id))::INT AS rank
FROM page p JOIN users u ON u.user_id = p.user_id
ORDER BY rank;
`

	return db.queryLeaderboard(ctx, query, pageSize+1, (pageNum-1)*pageSize)
}

func (db *Database) queryLeaderboard(ctx context.Context, query string, args ...any) ([]UserLeaderboardView, error) {
	rows, _ := db.pool.Query(ctx, query, args...) // an error is returned by CollectRows
	users, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[UserLeaderboardView])
	if err != nil {
		return nil, fmt.Errorf("failed to query leaderboard page: %w", err)
	}
	return users, nil
}
