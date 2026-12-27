package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"
)

// fakeCognito stands in for the token endpoint, the one part of Cognito the
// server calls itself. The login pages only involve the browser.
type fakeCognito struct {
	status int
	claims map[string]any
	form   url.Values // the last request
}

func (f *fakeCognito) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	f.form = r.PostForm
	payload, _ := json.Marshal(f.claims)
	w.WriteHeader(f.status)
	json.NewEncoder(w).Encode(map[string]string{"id_token": "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"})
}

func newCognitoEnv(t *testing.T) (*testEnv, *fakeCognito, uuid.UUID) {
	t.Helper()
	env := newTestEnv(t)
	sub := uuid.New()
	cognito := &fakeCognito{status: http.StatusOK, claims: map[string]any{
		"iss": "test-issuer", "aud": "test-client", "sub": sub.String(), "exp": time.Now().Add(time.Hour).Unix(),
	}}
	ts := httptest.NewServer(cognito)
	t.Cleanup(ts.Close)
	env.srv.serverConfig.CognitoDomain = ts.URL
	env.srv.serverConfig.CognitoIssuer = "test-issuer"
	env.srv.serverConfig.CognitoClientID = "test-client"
	return env, cognito, sub
}

// startLogin presses "Log in" and returns what the server asked Cognito for.
func (c *client) startLogin() url.Values {
	c.env.t.Helper()
	resp := c.do("GET", "/api/auth/login", "")
	u, err := resp.Location()
	if resp.StatusCode != http.StatusFound || err != nil || !strings.HasSuffix(u.Path, "/oauth2/authorize") {
		c.env.t.Fatalf("login: status %d, location %v", resp.StatusCode, u)
	}
	return u.Query()
}

func (c *client) callback(query url.Values) string {
	c.env.t.Helper()
	resp := c.do("GET", callbackPath+"?"+query.Encode(), "")
	if resp.StatusCode != http.StatusFound {
		c.env.t.Fatalf("callback: status %d, want a redirect", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func (c *client) login() {
	c.env.t.Helper()
	asked := c.startLogin()
	if to := c.callback(url.Values{"code": {"good"}, "state": {asked.Get("state")}}); to != "/lobby.html" {
		c.env.t.Fatalf("after login sent to %s", to)
	}
}

type authMe struct {
	PlayerID string `json:"player_id"`
	IsGuest  bool   `json:"is_guest"`
}

func TestFirstLoginPicksNameOnce(t *testing.T) {
	env, cognito, sub := newCognitoEnv(t)
	c := env.newBrowser("")
	c.login()
	if cognito.form.Get("code") != "good" || cognito.form.Get("code_verifier") == "" {
		t.Errorf("token request: %v", cognito.form)
	}
	if me := decode[authMe](t, c.do("GET", "/api/auth/me", "")); me.PlayerID != "" {
		t.Fatalf("has the name %q before picking one", me.PlayerID)
	}
	if resp := c.do("POST", "/api/games", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("game created without a name: %d", resp.StatusCode)
	}

	env.newClient("Taken")
	bad := map[string]int{
		"not json":                                                 http.StatusBadRequest,
		`{"player_id":""}`:                                         http.StatusBadRequest,
		`{"player_id":"ab"}`:                                       http.StatusBadRequest,
		`{"player_id":"has space"}`:                                http.StatusBadRequest,
		`{"player_id":"[Achievement]"}`:                            http.StatusBadRequest,
		`{"player_id":"red\u001b[31m"}`:                            http.StatusBadRequest,
		`{"player_id":"trailing\n"}`:                               http.StatusBadRequest,
		`{"player_id":"guest-123"}`:                                http.StatusBadRequest,
		`{"player_id":"taken"}`:                                    http.StatusConflict,
		fmt.Sprintf(`{"player_id":"%s"}`, strings.Repeat("x", 21)): http.StatusBadRequest,
	}
	for body, want := range bad {
		if resp := c.do("POST", "/api/users", body); resp.StatusCode != want {
			t.Errorf("name %s: %d want %d", body, resp.StatusCode, want)
		}
	}
	if resp := c.do("POST", "/api/users", `{"player_id":"Alice_1"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("valid name: %d", resp.StatusCode)
	}
	if resp := c.do("POST", "/api/users", `{"player_id":"Another"}`); resp.StatusCode != http.StatusConflict {
		t.Errorf("second name: %d want 409", resp.StatusCode)
	}

	// Another browser, same Cognito account.
	again := env.newBrowser("")
	again.login()
	if me := decode[authMe](t, again.do("GET", "/api/auth/me", "")); me.PlayerID != "Alice_1" || me.IsGuest {
		t.Errorf("second login: %+v", me)
	}
	var id uuid.UUID
	if err := env.db.Pool().QueryRow(t.Context(), "SELECT user_id FROM users WHERE player_id='Alice_1'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != sub {
		t.Errorf("user_id %s is not the Cognito ID %s", id, sub)
	}
}

func TestLoginCallbackRejects(t *testing.T) {
	env, cognito, _ := newCognitoEnv(t)
	good := cognito.claims
	with := func(key string, value any) map[string]any {
		claims := maps.Clone(good)
		claims[key] = value
		return claims
	}
	cases := []struct {
		name   string
		status int
		claims map[string]any
		state  string // empty: the right one
	}{
		{"wrong state", http.StatusOK, good, "forged"},
		{"code refused", http.StatusBadRequest, good, ""},
		{"wrong audience", http.StatusOK, with("aud", "other"), ""},
		{"wrong issuer", http.StatusOK, with("iss", "other"), ""},
		{"expired token", http.StatusOK, with("exp", time.Now().Add(-time.Minute).Unix()), ""},
		{"bad subject", http.StatusOK, with("sub", "alice"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cognito.status, cognito.claims = tc.status, tc.claims
			c := env.newBrowser("")
			state := c.startLogin().Get("state")
			if tc.state != "" {
				state = tc.state
			}
			if to := c.callback(url.Values{"code": {"x"}, "state": {state}}); !strings.HasPrefix(to, "/?error=") {
				t.Errorf("sent to %s", to)
			}
			if resp := c.do("GET", "/api/auth/me", ""); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("logged in anyway: %d", resp.StatusCode)
			}
		})
	}
	t.Run("without starting a login", func(t *testing.T) {
		if to := env.newBrowser("").callback(url.Values{"code": {"x"}, "state": {""}}); !strings.HasPrefix(to, "/?error=") {
			t.Errorf("sent to %s", to)
		}
	})
	t.Run("cognito unreachable", func(t *testing.T) {
		c := env.newBrowser("")
		state := c.startLogin().Get("state")
		env.srv.serverConfig.CognitoDomain = "http://127.0.0.1:1"
		if to := c.callback(url.Values{"code": {"x"}, "state": {state}}); !strings.HasPrefix(to, "/?error=") {
			t.Errorf("sent to %s", to)
		}
	})
}

// The first Google login of an account ends in an error, see
// accountLinkedError.
func TestLoginRetriesOnceAfterLinking(t *testing.T) {
	env, _, _ := newCognitoEnv(t)
	c := env.newBrowser("")
	c.startLogin()
	linked := url.Values{"error": {"invalid_request"}, "error_description": {"PreSignUp failed with error ACCOUNT_LINKED."}}
	to := c.callback(linked)
	u, _ := url.Parse(to)
	if !strings.HasSuffix(u.Path, "/oauth2/authorize") || u.Query().Get("identity_provider") != "Google" {
		t.Fatalf("not retried, sent to %s", to)
	}
	if to := c.callback(linked); !strings.HasPrefix(to, "/?error=") {
		t.Errorf("retried twice, sent to %s", to)
	}

	c.startLogin()
	if to := c.callback(url.Values{"error": {"access_denied"}}); !strings.HasPrefix(to, "/?error=") {
		t.Errorf("another error: sent to %s", to)
	}
}

func TestLogout(t *testing.T) {
	env, _, _ := newCognitoEnv(t)
	c := env.newClient("alice")
	token := c.http.Jar.Cookies(mustURL(env.ts.URL))[0].Value
	got := decode[map[string]string](t, c.do("POST", "/api/auth/logout", ""))
	if want := env.srv.serverConfig.CognitoDomain + "/logout?client_id=test-client&logout_uri="; !strings.HasPrefix(got["redirect"], want) {
		t.Errorf("redirect %q, want Cognito's logout", got["redirect"])
	}
	// The cookie is useless even if someone kept a copy.
	if resp := env.newBrowser(token).do("GET", "/api/users/me", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("old cookie after logout: %d want 401", resp.StatusCode)
	}
}

func TestGuestLogin(t *testing.T) {
	env := newTestEnv(t) // no Cognito settings, as in local development
	if to := env.newBrowser("").do("GET", "/api/auth/login", "").Header.Get("Location"); !strings.HasPrefix(to, "/?error=") {
		t.Errorf("login without Cognito sent to %s", to)
	}
	names := map[string]bool{}
	for range 3 {
		c := env.newBrowser("")
		if resp := c.do("POST", "/api/auth/guest", ""); resp.StatusCode != http.StatusOK {
			t.Fatalf("guest login: %d", resp.StatusCode)
		}
		me := decode[authMe](t, c.do("GET", "/api/auth/me", ""))
		if !me.IsGuest || !strings.HasPrefix(me.PlayerID, "Guest-") || names[me.PlayerID] {
			t.Fatalf("guest %+v, seen %v", me, names)
		}
		names[me.PlayerID] = true
		c.createGame()
		board := decode[SelfLeaderboardReponse](t, c.do("GET", "/api/users/me/leaderboard", ""))
		if len(board.UsersOnPage) != 0 || board.CurrentUser.Rank != 0 {
			t.Errorf("guest on the leaderboard: %+v", board)
		}
		if got := decode[map[string]string](t, c.do("POST", "/api/auth/logout", "")); got["redirect"] != "/" {
			t.Errorf("guest logout redirect %q", got["redirect"])
		}
	}
}

func TestSessionCookieFlags(t *testing.T) {
	env := newTestEnv(t)
	for _, proto := range []string{"http", "https"} {
		req, _ := http.NewRequest("POST", env.ts.URL+"/api/auth/guest", nil)
		req.Header.Set("X-Forwarded-Proto", proto)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		ck := resp.Cookies()[0]
		if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Secure != (proto == "https") {
			t.Errorf("%s: cookie %+v", proto, ck)
		}
	}
}

// Sessions outlive a restart, so a player may open the lobby chat on a server
// that has never seen them. Their messages used to be dropped.
func TestLobbyChatAfterRestart(t *testing.T) {
	env := newTestEnv(t)
	// The server starts listening for chat in the background.
	if !waitUntil(defaultWait, func() bool {
		env.db.Pool().Exec(t.Context(), "SELECT pg_notify('global_chat', 'ready?')")
		env.srv.lobbyMu.Lock()
		defer env.srv.lobbyMu.Unlock()
		return len(env.srv.chatHistory) > 0
	}) {
		t.Fatal("server is not listening for chat")
	}
	chat := env.newClient("alice").mustDial("/ws/global-chat")
	chat.send(t, "hello")
	chat.waitFor(t, 3*time.Second, "own chat message", func(s string) bool { return s == "[alice]: hello" })
}

func TestWebSocketRefusesOtherSites(t *testing.T) {
	env := newTestEnv(t)
	c := env.newClient("alice")
	for origin, want := range map[string]int{"https://evil.example": http.StatusForbidden, env.ts.URL: http.StatusSwitchingProtocols} {
		req, _ := http.NewRequest("GET", env.ts.URL+"/ws/global-chat", nil)
		for k, v := range map[string]string{"Origin": origin, "Connection": "Upgrade", "Upgrade": "websocket",
			"Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="} {
			req.Header.Set(k, v)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("origin %s: %d want %d", origin, resp.StatusCode, want)
		}
	}
}

// Without this header browsers guess how long to keep a file, and after a
// deploy they run an old lobby.js with the new page.
func TestStaticFilesAreRevalidated(t *testing.T) {
	env := newTestEnv(t)
	resp, err := http.Get(env.ts.URL + "/lobby.js")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
}
