package server

import (
	"context"
	"testing"
	"time"
	"uuid"

	"unnamed-game/internal/game"
)

func gameTime(t *testing.T, env *testEnv, userID uuid.UUID) int64 {
	t.Helper()
	var v int64
	if err := env.db.Pool().QueryRow(context.Background(),
		"SELECT total_game_time FROM user_stats WHERE user_id=$1", userID).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// twoPlayerGame starts a game with alice and bob connected; bob keeps the
// game alive so alice can leave and come back.
func twoPlayerGame(t *testing.T, env *testEnv) (alice *client, aliceWS *wsConn, id uuid.UUID) {
	t.Helper()
	alice = env.newClient("alice")
	bob := env.newClient("bob")
	id = alice.createGame()
	if resp := bob.join(id); resp.StatusCode != 200 {
		t.Fatalf("bob join: %d", resp.StatusCode)
	}
	bob.mustDial("/ws").waitFor(t, defaultWait, "bob frame", isFrame)
	aliceWS = alice.mustDial("/ws")
	aliceWS.waitFor(t, defaultWait, "alice frame", isFrame)
	return alice, aliceWS, id
}

// Closing the tab (no 'q') must still save the session.
func TestClosingTabSavesStats(t *testing.T) {
	env := newTestEnv(t)
	alice, ws, _ := twoPlayerGame(t, env)
	time.Sleep(1200 * time.Millisecond)
	ws.conn.Close()
	if !waitUntil(defaultWait, func() bool { return gameTime(t, env, alice.userID) >= 1 }) {
		t.Fatalf("total_game_time=%d after closing the tab, want >= 1", gameTime(t, env, alice.userID))
	}
}

// Quit, rejoin the same game, quit again: the first part must not be counted
// a second time.
func TestQuitRejoinQuitDoesNotDoubleCount(t *testing.T) {
	env := newTestEnv(t)
	alice, ws, id := twoPlayerGame(t, env)
	time.Sleep(2100 * time.Millisecond)
	ws.send(t, "q")
	ws.waitFor(t, defaultWait, "first summary", isJSONType("session_summary"))
	first := gameTime(t, env, alice.userID)
	if first < 2 {
		t.Fatalf("first quit saved total_game_time=%d, want >= 2", first)
	}

	if resp := alice.join(id); resp.StatusCode != 200 {
		t.Fatalf("rejoin: %d", resp.StatusCode)
	}
	ws = alice.mustDial("/ws")
	ws.waitFor(t, defaultWait, "frame after rejoin", isFrame)
	ws.send(t, "q")
	ws.waitFor(t, defaultWait, "second summary", isJSONType("session_summary"))
	if second := gameTime(t, env, alice.userID); second > first+1 {
		t.Fatalf("total_game_time went %d -> %d after an immediate quit (double counted)", first, second)
	}
}

// The AFK kick (idle ticker) saves the session and tells the client.
func TestAFKKickSavesStatsAndNotifiesClient(t *testing.T) {
	env := newTestEnv(t)
	alice, ws, id := twoPlayerGame(t, env)
	time.Sleep(1200 * time.Millisecond)
	g, _ := env.game(id)
	g.Mu.Lock()
	p, _ := g.GetPlayerByID("alice")
	p.AFKMinutes = game.PlayerAllowedAFKMins // bob stays below the limit
	if bob, ok := g.GetPlayerByID("bob"); ok {
		bob.AFKMinutes = 0
	}
	g.Mu.Unlock()

	if g.IdleTick() {
		t.Fatal("game should not be destroyed: bob is still active")
	}
	ws.waitFor(t, defaultWait, "session summary after AFK kick", isJSONType("session_summary"))
	if got := gameTime(t, env, alice.userID); got < 1 {
		t.Fatalf("total_game_time=%d after AFK kick, want >= 1", got)
	}
}

// Achievement progress was exported after the session had already been
// removed from the engine, so it was never saved on disconnect.
func TestAchievementProgressSavedOnQuit(t *testing.T) {
	env := newTestEnv(t)
	alice, ws, id := twoPlayerGame(t, env)
	g, _ := env.game(id)
	g.AchievementEngine.PublishEvent(game.AchievementEvent{PlayerIDs: []string{"alice"}, Key: "kill:goblin", Amount: 3})
	time.Sleep(200 * time.Millisecond) // processed asynchronously

	ws.send(t, "q")
	ws.waitFor(t, defaultWait, "summary", isJSONType("session_summary"))
	var rows int
	env.db.Pool().QueryRow(context.Background(),
		"SELECT count(*) FROM player_achievements_progress WHERE user_id=$1", alice.userID).Scan(&rows)
	if rows == 0 {
		t.Fatal("no achievement progress saved after quit")
	}
}

// A refresh closes the socket and opens a new one without joining again.
func TestAchievementProgressSurvivesPageRefresh(t *testing.T) {
	env := newTestEnv(t)
	alice, ws, id := twoPlayerGame(t, env)
	g, _ := env.game(id)
	ws.conn.Close()
	if !waitUntil(defaultWait, func() bool { return len(activePlayers(g)) == 1 }) {
		t.Fatal("alice still active after closing the socket")
	}
	ws = alice.mustDial("/ws")
	ws.waitFor(t, defaultWait, "frame after refresh", isFrame)

	g.AchievementEngine.PublishEvent(game.AchievementEvent{PlayerIDs: []string{"alice"}, Key: "kill:goblin", Amount: 3})
	ws.send(t, "q")
	ws.waitFor(t, defaultWait, "summary", isJSONType("session_summary"))
	var rows int
	env.db.Pool().QueryRow(context.Background(),
		"SELECT count(*) FROM player_achievements_progress WHERE user_id=$1", alice.userID).Scan(&rows)
	if rows == 0 {
		t.Fatal("no achievement progress saved after a refresh")
	}
}

// One player's slow save must not hold up the rest of the game.
func TestSlowDatabaseDoesNotBlockGameEvents(t *testing.T) {
	for name, trigger := range map[string]func(g *game.Game, bob *wsConn){
		"player quits": func(_ *game.Game, bob *wsConn) { bob.conn.Close() },
		"achievement unlock": func(g *game.Game, _ *wsConn) {
			def := g.AchievementEngine.GetAllDefinitions()[0]
			g.ServerEventChan <- game.ServerEvent{Type: game.EventTypeAchievementUnlocked, PlayerID: "bob", Value: def.ID.String()}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t)
			alice, bob := env.newClient("alice"), env.newClient("bob")
			id := alice.createGame()
			bob.join(id)
			aliceWS, bobWS := alice.mustDial("/ws"), bob.mustDial("/ws")
			aliceWS.waitFor(t, defaultWait, "alice frame", isFrame)
			bobWS.waitFor(t, defaultWait, "bob frame", isFrame)
			g, _ := env.game(id)

			tx, err := env.db.Pool().Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			if _, err := tx.Exec(t.Context(), "LOCK TABLE user_stats, player_achievements"); err != nil {
				t.Fatal(err)
			}
			trigger(g, bobWS)
			time.Sleep(200 * time.Millisecond) // the save is now waiting for the lock
			aliceWS.send(t, "c")
			aliceWS.waitFor(t, 2*time.Second, "copied game ID", isJSONType("copy_clipboard"))
		})
	}
}
