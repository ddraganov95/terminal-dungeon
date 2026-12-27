package db_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"terminal-dungeon/internal/db"
	"terminal-dungeon/internal/game"
	"terminal-dungeon/internal/testutil/pgtest"

	"github.com/jackc/pgx/v5"
)

const (
	benchPlayers = 100_000
	benchGames   = 20_000
	benchClients = 20 // as many as the test pool has connections
)

// BenchmarkDatabase measures every database operation the server uses, on a
// database much larger than the live one. Each runs with one client, which
// shows how long a player waits, and with many at once, which shows how much
// the database can take. How to run it is in the README.
func BenchmarkDatabase(b *testing.B) {
	d := pgtest.Open(b)
	b.Cleanup(func() { pgtest.Reset(b, d) }) // the next test shouldn't wait for this much data
	fillDatabase(b, d)

	users := queryIDs(b, d, "SELECT user_id FROM users WHERE NOT is_guest ORDER BY random()")
	games := queryIDs(b, d, "SELECT game_id FROM games ORDER BY random()")
	achievements := queryIDs(b, d, "SELECT achievement_id FROM achievements ORDER BY code")
	user := func(i int) uuid.UUID { return users[i%len(users)] }

	levelEvents := make([]game.Event, 50)
	for i := range levelEvents {
		levelEvents[i] = game.Event{Text: "player-1 hit Goblin for 90 damage", CreatedAt: time.Now()}
	}
	session := game.PlayerSessionSummary{
		SessionDuration: 10 * time.Minute, LevelsCompleted: 5, EnemiesKilled: 40, XPGained: 400,
		DamageDealt: 9000, DamageTaken: 300, PlayerLevel: 12, Deaths: 1, Score: 500,
	}
	progress := make([]game.AchProgressDTO, len(achievements))
	for i, id := range achievements {
		progress[i] = game.AchProgressDTO{AchievementID: id, Progress: map[string]int64{"1:0": 7, "2:0": 3}}
	}
	summary := game.GameSummary{TotalLevels: 6, LevelsCompleted: 5, PlayersConnected: 2, EnemiesSpawned: 50, EnemiesKilled: 40}

	// i is different on every call.
	operations := []struct {
		name string
		run  func(ctx context.Context, i int) error
	}{
		// Every request
		{"CheckSession", func(ctx context.Context, i int) error {
			_, err := d.FetchSession(ctx, fmt.Sprintf("token-%d", 1+i%benchPlayers))
			return err
		}},

		// Logging in and out
		{"CreatePlayer", func(ctx context.Context, i int) error {
			return d.CreateUser(ctx, uuid.New(), fmt.Sprintf("new-%d", i))
		}},
		{"CreateGuest", func(ctx context.Context, i int) error {
			_, err := d.CreateGuest(ctx)
			return err
		}},
		{"CreateSession", func(ctx context.Context, i int) error {
			_, err := d.CreateSession(ctx, user(i))
			return err
		}},
		{"DeleteSession", func(ctx context.Context, i int) error {
			return d.DeleteSession(ctx, fmt.Sprintf("logout-%d", i))
		}},
		{"DeleteExpiredLogins", func(ctx context.Context, i int) error {
			return d.DeleteExpiredLogins(ctx)
		}},

		// The lobby
		{"Profile", func(ctx context.Context, i int) error {
			_, err := d.FetchUserSummary(ctx, user(i).String())
			return err
		}},
		{"Achievements", func(ctx context.Context, i int) error {
			_, err := d.FetchPlayerProgress(ctx, user(i))
			return err
		}},
		{"Settings", func(ctx context.Context, i int) error {
			_, err := d.FetchUserConfiguration(ctx, user(i))
			return err
		}},
		{"SaveSettings", func(ctx context.Context, i int) error {
			return d.UpsertUserConfiguration(ctx, user(i), db.DefaultUserConfiguration)
		}},
		{"LeaderboardFirstPage", func(ctx context.Context, i int) error {
			_, err := d.FetchLeaderboardPage(ctx, 1, 10)
			return err
		}},
		{"LeaderboardOwnPage", func(ctx context.Context, i int) error {
			_, err := d.FetchUserLeaderboard(ctx, user(i), 10)
			return err
		}},
		{"SendGlobalChat", func(ctx context.Context, i int) error {
			return d.CallFunction(ctx, "global_chat_message_send", user(i), "hello", `{"message":"hello"}`)
		}},

		// Games
		{"CreateGame", func(ctx context.Context, i int) error {
			return d.InsertNewGame(ctx, uuid.New(), "localhost:8080")
		}},
		{"FindGame", func(ctx context.Context, i int) error {
			_, err := d.FetchGameHostByGameId(ctx, games[i%len(games)])
			return err
		}},
		{"UnlockAchievement", func(ctx context.Context, i int) error {
			return d.CallFunction(ctx, "player_achievement_unlock", user(i), achievements[0])
		}},
		{"SaveLevel50Events", func(ctx context.Context, i int) error {
			return d.SaveGameEventsCopy(ctx, games[i%len(games)], levelEvents)
		}},
		{"SavePlayerSession", func(ctx context.Context, i int) error {
			_, err := d.UpdatePlayerAfterDisconnect(ctx, user(i), session, progress)
			return err
		}},
		{"EndGame50Events", func(ctx context.Context, i int) error {
			return d.EndGameWithEvents(ctx, games[i%len(games)], "gameover", summary, levelEvents)
		}},
	}

	for _, op := range operations {
		var calls atomic.Int64
		for _, clients := range []int{1, benchClients} {
			b.Run(fmt.Sprintf("%s/clients=%d", op.name, clients), func(b *testing.B) {
				measure(b, clients, func() error { return op.run(b.Context(), int(calls.Add(1))) })
			})
		}
	}
}

// measure shares b.N calls between the clients and reports how long the middle
// call and the slowest 1% took. Go's own ns/op is an average, which hides those.
func measure(b *testing.B, clients int, call func() error) {
	took := make([]time.Duration, b.N)
	var next atomic.Int64
	var wg sync.WaitGroup
	b.ResetTimer()
	for range clients {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= b.N {
					return
				}
				start := time.Now()
				if err := call(); err != nil {
					b.Error(err)
					return
				}
				took[i] = time.Since(start)
			}
		})
	}
	wg.Wait()
	b.StopTimer()

	slices.Sort(took)
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	b.ReportMetric(ms(took[b.N/2]), "p50-ms")
	b.ReportMetric(ms(took[b.N*99/100]), "p99-ms")
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "calls/s")
	b.ReportMetric(0, "ns/op") // hides it
}

func fillDatabase(b *testing.B, d *db.Database) {
	b.Helper()
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users(user_id, player_id) SELECT gen_random_uuid(), 'player-' || n FROM generate_series(1, $1::int) n", []any{benchPlayers}},
		{"INSERT INTO users(user_id, player_id, is_guest) SELECT gen_random_uuid(), 'Guest-' || n, TRUE FROM generate_series(1000, 10999) n", nil},
		{"UPDATE user_stats SET highest_score = random() * 5000, highest_score_achieved_at = now() - random() * interval '1 year'", nil},
		{"INSERT INTO sessions SELECT sha256(('token-' || row_number() OVER ())::bytea), user_id, now() + interval '7 days' FROM users", nil},
		{"INSERT INTO sessions SELECT sha256(('logout-' || n)::bytea), gen_random_uuid(), now() + interval '7 days' FROM generate_series(1, 50000) n", nil},
		{"INSERT INTO user_configuration(user_id, config) SELECT user_id, $1 FROM users", []any{db.DefaultUserConfiguration}},
		{`INSERT INTO player_achievements_progress(user_id, achievement_id, current_progress)
			SELECT user_id, achievement_id, '{"1:0": 5}' FROM users, achievements WHERE NOT is_guest AND code <> 'bgnr_slyr'`, nil},
		{"INSERT INTO games(game_id, server_host, status) SELECT gen_random_uuid(), 'localhost:8080', 'active' FROM generate_series(1, $1::int)", []any{benchGames}},
		{`INSERT INTO game_events(game_id, created_at, text)
			SELECT game_id, now(), 'player-1 hit Goblin for 90 damage' FROM games, generate_series(1, 50)`, nil},
		{`INSERT INTO global_chat_messages(user_id, message)
			SELECT user_id, 'hello' FROM users`, nil},
		{"VACUUM ANALYZE", nil}, // what autovacuum does on a real server
		{"CHECKPOINT", nil},     // so writing out this data doesn't slow the first benchmarks
	} {
		if _, err := d.Pool().Exec(b.Context(), step.sql, step.args...); err != nil {
			b.Fatalf("%s: %v", step.sql, err)
		}
	}
}

func queryIDs(b *testing.B, d *db.Database, query string) []uuid.UUID {
	b.Helper()
	rows, _ := d.Pool().Query(b.Context(), query) // an error is returned by CollectRows
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		b.Fatal(err)
	}
	return ids
}
