package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"terminal-dungeon/internal/db"
	"terminal-dungeon/internal/game"

	"github.com/gorilla/websocket"
	"go.uber.org/goleak"
)

// ---------------------------------------------------------------------------
// Pure helpers (no DB)
// ---------------------------------------------------------------------------

func TestRequestScheme(t *testing.T) {
	r := httptest.NewRequest("POST", "/", nil)
	if got := requestScheme(r); got != "http" {
		t.Errorf("plain: %s", got)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := requestScheme(r); got != "https" {
		t.Errorf("forwarded https: %s", got)
	}
	r.Header.Set("X-Forwarded-Proto", "http") // set by the load balancer
	r.Header.Set("Forwarded", "proto=https")  // set by Caddy
	if got := requestScheme(r); got != "https" {
		t.Errorf("behind the load balancer: %s", got)
	}
	r2 := httptest.NewRequest("POST", "/", nil)
	r2.TLS = &tls.ConnectionState{}
	if got := requestScheme(r2); got != "https" {
		t.Errorf("tls: %s", got)
	}
}

func TestEnqueueDBWriteDropsWhenFull(t *testing.T) {
	s := &Server{dbWriteChan: make(chan dbWriteTask, 2)}
	for i := 0; i < 5; i++ {
		s.enqueueDBWrite(fmt.Sprintf("task %d", i), func(context.Context) error { return nil })
	}
	if len(s.dbWriteChan) != 2 {
		t.Fatalf("queue len %d want 2", len(s.dbWriteChan))
	}
}

// ---------------------------------------------------------------------------
// HTTP handlers (real DB)
// ---------------------------------------------------------------------------

func TestEndpointsRequireSession(t *testing.T) {
	env := newTestEnv(t)
	anon := &http.Client{}
	routes := []struct{ method, path string }{
		{"GET", "/api/users/me"},
		{"GET", "/api/users/me/achievements"},
		{"GET", "/api/users/me/leaderboard"},
		{"GET", "/api/users/me/config"},
		{"PUT", "/api/users/me/config"},
		{"POST", "/api/games"},
		{"POST", "/api/games/" + uuid.New().String() + "/join"},
	}
	for _, r := range routes {
		req, _ := http.NewRequest(r.method, env.ts.URL+r.path, strings.NewReader("{}"))
		resp, err := anon.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s without cookie: %d want 401", r.method, r.path, resp.StatusCode)
		}
	}
	// The cookie from before Cognito, which anyone could write by hand.
	alice := env.newClient("alice")
	forged := env.newBrowser(alice.userID.String() + ":alice")
	for _, r := range routes {
		if resp := forged.do(r.method, r.path, "{}"); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s with a forged cookie: %d want 401", r.method, r.path, resp.StatusCode)
		}
	}
}

func TestGetSelf(t *testing.T) {
	c := newTestEnv(t).newClient("alice")
	me := decode[db.UserProfileSummary](t, c.do("GET", "/api/users/me", ""))
	if me.PlayerID != "alice" || me.UserID != c.userID {
		t.Fatalf("me=%+v", me)
	}
}

func TestConfigEndpoints(t *testing.T) {
	env := newTestEnv(t)
	c := env.newClient("alice")

	cfg := decode[db.UserConfiguration](t, c.do("GET", "/api/users/me/config", ""))
	if cfg.Keybinds["move_up"] != "w" {
		t.Fatalf("default config %+v", cfg)
	}

	bad := []string{
		`{"keybinds":{"move_up":"ww"}}`,
		`{"keybinds":{"move_up":""}}`,
		`{"keybinds":{"move_up":"x","move_down":"x"}}`,
		// Reserved keys: hard-coded in game.Player.InitKeybindings.
		`{"keybinds":{"move_left":"c"}}`,
		`{"keybinds":{"move_left":" "}}`,
		`{"keybinds":{"move_left":"\r"}}`,
		`not json`,
	}
	for _, b := range bad {
		if resp := c.do("PUT", "/api/users/me/config", b); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("PUT %s: %d want 400", b, resp.StatusCode)
		}
	}

	good := `{"keybinds":{"move_up":"i","move_down":"k","move_left":"j","move_right":"l","attack_enemy":"h","swap_attack":"u","quit_game":"x"},"master_volume":10,"sfx_volume":5}`
	if resp := c.do("PUT", "/api/users/me/config", good); resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT valid config: %d", resp.StatusCode)
	}
	cfg = decode[db.UserConfiguration](t, c.do("GET", "/api/users/me/config", ""))
	if cfg.Keybinds["move_up"] != "i" || cfg.MasterVol != 10 {
		t.Fatalf("config not persisted: %+v", cfg)
	}
}

// When the DB write fails, PUT /api/users/me/config still answers 200 with
// the config echoed back, so the client believes it was saved.
func TestUpdateConfigReportsDBFailure(t *testing.T) {
	env := newTestEnv(t)
	// Called directly with a user who does not exist, so the FK insert fails.
	req := httptest.NewRequest("PUT", "/api/users/me/config", strings.NewReader(`{"keybinds":{"move_up":"i"}}`))
	rec := httptest.NewRecorder()
	env.srv.HandleUpdateSelfConfig(rec, req, &db.SessionUser{UserID: uuid.New(), PlayerID: "ghost"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d although the config was not saved, want 500", rec.Code)
	}
}

func TestCreateGame(t *testing.T) {
	env := newTestEnv(t)
	c := env.newClient("alice")
	resp := c.do("POST", "/api/games", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	gr := decode[GameResponse](t, resp)
	id := uuid.MustParse(gr.GameID)
	if gr.RedirectURL != "/game.html?gameId="+id.String() {
		t.Errorf("redirect %q", gr.RedirectURL)
	}
	if _, ok := env.game(id); !ok {
		t.Fatal("game not registered in activeGames")
	}
	env.srv.mu.RLock()
	sess := env.srv.playerSessions["alice"]
	env.srv.mu.RUnlock()
	if sess != id {
		t.Errorf("playerSessions[alice]=%v want %v", sess, id)
	}
	host, err := env.db.FetchActiveGameHost(context.Background(), id)
	if err != nil || host != env.srv.address() {
		t.Errorf("db host=%q err=%v", host, err)
	}
}

func TestJoinGame(t *testing.T) {
	env := newTestEnv(t)
	alice := env.newClient("alice")
	bob := env.newClient("bob")
	id := alice.createGame()

	if resp := bob.do("POST", "/api/games/not-a-uuid/join", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d want 400", resp.StatusCode)
	}
	if resp := bob.join(uuid.New()); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown game: %d want 404", resp.StatusCode)
	}

	resp := bob.join(id)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("join: %d", resp.StatusCode)
	}
	gr := decode[GameResponse](t, resp)
	if gr.GameID != id.String() {
		t.Errorf("join response %+v", gr)
	}
	env.srv.mu.RLock()
	sess := env.srv.playerSessions["bob"]
	env.srv.mu.RUnlock()
	if sess != id {
		t.Errorf("bob not mapped to the game")
	}
}

// The row of a crashed server's game stays active.
func TestJoinGameOnUnreachableServer(t *testing.T) {
	env := newTestEnv(t)
	bob := env.newClient("bob")
	remote := uuid.NewV7()
	if err := env.db.InsertNewGame(context.Background(), remote, "127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	if resp := bob.join(remote); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", resp.StatusCode)
	}
	if _, err := bob.dial("/ws"); err == nil {
		t.Fatal("websocket upgrade succeeded for a game on an unreachable server")
	}
}

// Two servers that each think the other has the game must not pass a request
// back and forth.
func TestForwardedRequestIsNotForwardedAgain(t *testing.T) {
	env1 := newTestEnv(t)
	env2 := newTestEnvOnDB(t, env1.db)
	gone := uuid.NewV7()
	if err := env1.db.InsertNewGame(context.Background(), gone, env2.srv.address()); err != nil {
		t.Fatal(err)
	}
	env2.srv.serverConfig.Port = "1" // env2 no longer recognises its own address
	if resp := env1.newClient("bob").join(gone); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d, want 404", resp.StatusCode)
	}
}

func TestJoinEndedGame(t *testing.T) {
	env := newTestEnv(t)
	alice, bob := env.newClient("alice"), env.newClient("bob")
	id := alice.createGame()
	g, _ := env.game(id)
	g.Destroy(game.DestroyReasonIdleCheck)
	if resp := bob.join(id); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("ended game: %d want 404", resp.StatusCode)
	}
}

func TestJoinGameInDBButNotActive(t *testing.T) {
	env := newTestEnv(t)
	bob := env.newClient("bob")
	stale := uuid.NewV7()
	env.db.InsertNewGame(context.Background(), stale, env.srv.address())
	if resp := bob.join(stale); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("stale game: %d want 404", resp.StatusCode)
	}
}

func TestJoinFullGameRejected(t *testing.T) {
	env := newTestEnv(t)
	host := env.newClient("p0")
	id := host.createGame()
	host.mustDial("/ws").waitFor(t, defaultWait, "first frame", isFrame)
	for i := 1; i < game.MaxPlayerCount; i++ {
		c := env.newClient(fmt.Sprintf("p%d", i))
		if resp := c.join(id); resp.StatusCode != http.StatusOK {
			t.Fatalf("join %d: %d", i, resp.StatusCode)
		}
		c.mustDial("/ws").waitFor(t, defaultWait, "first frame", isFrame)
	}
	late := env.newClient("late")
	if resp := late.join(id); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("join full game: %d want 503", resp.StatusCode)
	}
}

// Join only checks currently CONNECTED players and reserves nothing, and the
// websocket connect path never checks capacity. Players who joined but have
// not connected yet are not counted, so any number can get in.
func TestGameCapacityEnforcedOnConnect(t *testing.T) {
	env := newTestEnv(t)
	host := env.newClient("p0")
	id := host.createGame()
	clients := []*client{host}
	for i := 1; i <= game.MaxPlayerCount+2; i++ {
		c := env.newClient(fmt.Sprintf("p%d", i))
		c.join(id)
		clients = append(clients, c)
	}
	for _, c := range clients {
		c.dial("/ws") // some may be rejected; that is fine
	}
	g, _ := env.game(id)
	// Passing case: the count never exceeds the max, so this waits the full
	// second; all dials above have completed their handshake by then.
	waitUntil(time.Second, func() bool { return len(activePlayers(g)) > game.MaxPlayerCount })
	if n := len(activePlayers(g)); n > game.MaxPlayerCount {
		t.Fatalf("%d players connected, max is %d", n, game.MaxPlayerCount)
	}
}

// A player who passed the join pre-check but finds the game full when the
// websocket connects gets a close frame with code 4001 and the reason, which
// web/game.js shows in the lobby.
func TestRejectedConnectSendsCloseReason(t *testing.T) {
	env := newTestEnv(t)
	host := env.newClient("p0")
	id := host.createGame()
	var late []*client
	for i := 1; i <= game.MaxPlayerCount; i++ {
		c := env.newClient(fmt.Sprintf("p%d", i))
		if resp := c.join(id); resp.StatusCode != http.StatusOK {
			t.Fatalf("join %d: %d", i, resp.StatusCode)
		}
		late = append(late, c)
	}
	host.mustDial("/ws").waitFor(t, defaultWait, "host frame", isFrame)
	for _, c := range late[:game.MaxPlayerCount-1] {
		c.mustDial("/ws").waitFor(t, defaultWait, "frame", isFrame)
	}

	ws := late[len(late)-1].mustDial("/ws") // game is full now
	if !ws.closed(defaultWait) {
		t.Fatal("server did not close the rejected connection")
	}
	var ce *websocket.CloseError
	if !errors.As(ws.readErr, &ce) || ce.Code != CloseCodeJoinRejected {
		t.Fatalf("close error = %v, want code %d", ws.readErr, CloseCodeJoinRejected)
	}
	if !strings.Contains(ce.Text, "full") {
		t.Errorf("close reason %q should say the game is full", ce.Text)
	}
}

// HandleCreateGame used to start the game's goroutines (NewGame) before
// writing to the DB. If the insert failed the game was dropped but its loop and
// idle ticker kept running forever.
func TestCreateGameDBFailureDoesNotLeakGoroutines(t *testing.T) {
	env := newTestEnv(t)
	c := env.newClient("alice")
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the DB insert fails with context canceled
	req := httptest.NewRequest("POST", "/api/games", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	env.srv.HandleCreateGame(rec, req, &db.SessionUser{UserID: c.userID, PlayerID: c.playerID})
	if rec.Code != http.StatusInternalServerError {
		body, _ := io.ReadAll(rec.Body)
		t.Fatalf("status %d (%s), want 500", rec.Code, body)
	}
}

func TestLeaderboardEndpoint(t *testing.T) {
	env := newTestEnv(t)
	for i := 0; i < 12; i++ {
		c := env.newClient(fmt.Sprintf("u%02d", i))
		env.db.Pool().Exec(context.Background(), "UPDATE user_stats SET highest_score=$2 WHERE user_id=$1", c.userID, 100-i)
	}
	me := env.newClient("me") // score 0, rank 13

	page1 := decode[LeaderboardReponse](t, me.do("GET", "/api/leaderboard", ""))
	if page1.CurrentPage != 1 || len(page1.UsersOnPage) != LeaderBoardPageSize || !page1.NextPageAvailable || page1.PreviousPageAvailable {
		t.Fatalf("page 1: %+v", page1)
	}
	page2 := decode[LeaderboardReponse](t, me.do("GET", "/api/leaderboard?page=2", ""))
	if page2.CurrentPage != 2 || len(page2.UsersOnPage) != 3 || page2.NextPageAvailable || !page2.PreviousPageAvailable {
		t.Fatalf("page 2: %+v", page2)
	}
	junk := decode[LeaderboardReponse](t, me.do("GET", "/api/leaderboard?page=-4", ""))
	if junk.CurrentPage != 1 {
		t.Errorf("invalid page should fall back to 1, got %d", junk.CurrentPage)
	}

	self := decode[SelfLeaderboardReponse](t, me.do("GET", "/api/users/me/leaderboard", ""))
	if self.CurrentUser.Rank != 13 || self.CurrentPage != 2 {
		t.Fatalf("self leaderboard: rank=%d page=%d", self.CurrentUser.Rank, self.CurrentPage)
	}
}

func TestAchievementsEndpoint(t *testing.T) {
	env := newTestEnv(t)
	c := env.newClient("alice")
	list := decode[[]game.AchProgressDTO](t, c.do("GET", "/api/users/me/achievements", ""))
	if len(list) != 5 {
		t.Fatalf("got %d achievements want 5", len(list))
	}
}

func TestStaticFilesServed(t *testing.T) {
	env := newTestEnv(t)
	resp, err := http.Get(env.ts.URL + "/lobby.html")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("lobby.html: %d", resp.StatusCode)
	}
}
