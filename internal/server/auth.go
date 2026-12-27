package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"uuid"

	"unnamed-game/internal/db"
)

const (
	sessionCookie = "player_session"
	// loginCookie carries one login attempt to Cognito and back, so the answer
	// can be handled by any server.
	loginCookie         = "login_attempt"
	loginAttemptMaxAge  = 10 * 60
	callbackPath        = "/api/auth/callback"
	cognitoTimeout      = 10 * time.Second
	maxTokenResponseLen = 64 << 10
	// accountLinkedError is raised by the AccountLinker function in
	// infra/aws.yaml after it attached a Google login to an account. Cognito
	// can't finish that login, but the next one works.
	accountLinkedError = "ACCOUNT_LINKED"
)

var validPlayerName = regexp.MustCompile(`^[A-Za-z0-9_-]{3,20}$`)

type playerHandler func(w http.ResponseWriter, r *http.Request, player *db.SessionUser)

// requirePlayer lets a request through only if it has a session and the player
// has picked a name.
func (server *Server) requirePlayer(next playerHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		player, ok := server.sessionUser(w, r)
		if !ok {
			return
		}
		if player.PlayerID == "" {
			http.Error(w, "Pick a name first", http.StatusUnauthorized)
			return
		}
		next(w, r, player)
	}
}

// sessionUser returns the user of the request's session. If there is none it
// answers the request and returns false.
func (server *Server) sessionUser(w http.ResponseWriter, r *http.Request) (*db.SessionUser, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	user, err := server.db.FetchSession(r.Context(), cookie.Value)
	if errors.Is(err, db.ErrNoSession) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	if err != nil {
		requestLogger(r.Context()).Error("failed to check session", "error", err)
		http.Error(w, "Failed to check your login", http.StatusInternalServerError)
		return nil, false
	}
	if rec, ok := w.(*statusRecorder); ok {
		rec.userID = user.UserID.String()
	}
	return user, true
}

func (server *Server) startSession(w http.ResponseWriter, r *http.Request, userID uuid.UUID) error {
	token, err := server.db.CreateSession(r.Context(), userID)
	if err != nil {
		return err
	}
	setCookie(w, r, sessionCookie, token, "/", int(db.SessionLifetime.Seconds()))
	return nil
}

// setCookie deletes the cookie when maxAge is negative.
func setCookie(w http.ResponseWriter, r *http.Request, name, value, path string, maxAge int) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure is off only on plain HTTP (local runs)
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   requestScheme(r) == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func (server *Server) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if server.serverConfig.CognitoDomain == "" {
		redirectToLoginPage(w, r, "Accounts are not set up on this server. You can play as a guest.")
		return
	}
	server.redirectToCognito(w, r, false)
}

// redirectToCognito starts the OAuth authorization code flow with PKCE. The
// state ties the answer to this browser. The verifier stays in the browser's
// cookie, so a stolen code can't be used without it.
func (server *Server) redirectToCognito(w http.ResponseWriter, r *http.Request, retry bool) {
	state, verifier := rand.Text(), rand.Text()+rand.Text() // PKCE needs at least 43 characters
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {server.serverConfig.CognitoClientID},
		"redirect_uri":          {requestOrigin(r) + callbackPath},
		"scope":                 {"openid"},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	attempt := state + "." + verifier
	if retry {
		attempt += ".retry"
		query.Set("identity_provider", "Google") // skip the login page, they just used it
	}
	setCookie(w, r, loginCookie, attempt, callbackPath, loginAttemptMaxAge)
	http.Redirect(w, r, server.serverConfig.CognitoDomain+"/oauth2/authorize?"+query.Encode(), http.StatusFound)
}

func (server *Server) HandleLoginCallback(w http.ResponseWriter, r *http.Request) {
	log := requestLogger(r.Context())
	cookie, err := r.Cookie(loginCookie)
	if err != nil {
		redirectToLoginPage(w, r, "Your login took too long. Please try again.")
		return
	}
	setCookie(w, r, loginCookie, "", callbackPath, -1)
	state, rest, _ := strings.Cut(cookie.Value, ".")
	verifier, retry, _ := strings.Cut(rest, ".")

	query := r.URL.Query()
	if query.Get("error") != "" {
		description := query.Get("error_description")
		if retry == "" && strings.Contains(description, accountLinkedError) {
			server.redirectToCognito(w, r, true)
			return
		}
		log.Warn("login refused by cognito", "error", query.Get("error"), "description", description)
		redirectToLoginPage(w, r, "Login failed. Please try again.")
		return
	}
	if state == "" || query.Get("state") != state {
		log.Warn("login callback with a wrong state")
		redirectToLoginPage(w, r, "Login failed. Please try again.")
		return
	}

	userID, err := server.exchangeCode(r.Context(), query.Get("code"), verifier, requestOrigin(r)+callbackPath)
	if err != nil {
		log.Error("failed to exchange login code", "error", err)
		redirectToLoginPage(w, r, "Login failed. Please try again.")
		return
	}
	if err := server.startSession(w, r, userID); err != nil {
		log.Error("failed to start session", "user_id", userID, "error", err)
		redirectToLoginPage(w, r, "Login failed. Please try again.")
		return
	}
	log.Info("player logged in", "user_id", userID)
	http.Redirect(w, r, "/lobby.html", http.StatusFound) // sends them to the name page if needed
}

// exchangeCode trades the one-time code for the Cognito user ID. The tokens
// are not kept.
func (server *Server) exchangeCode(ctx context.Context, code, verifier, redirectURI string) (uuid.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, cognitoTimeout)
	defer cancel()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {server.serverConfig.CognitoClientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.serverConfig.CognitoDomain+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("failed to build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("failed to reach cognito: %w", err)
	}
	defer resp.Body.Close()
	var tokens struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxTokenResponseLen)).Decode(&tokens); err != nil {
		return uuid.UUID{}, fmt.Errorf("failed to read token response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return uuid.UUID{}, fmt.Errorf("cognito refused the code: status %d, %s", resp.StatusCode, tokens.Error)
	}
	return server.userIDFromToken(tokens.IDToken)
}

// userIDFromToken checks the claims but not the signature. OpenID Connect
// allows that for a token that came straight from the provider over HTTPS
// (Core 3.1.3.7). Never use it for a token that arrived any other way.
func (server *Server) userIDFromToken(token string) (uuid.UUID, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return uuid.UUID{}, errors.New("id token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("failed to decode id token: %w", err)
	}
	var claims struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Expires  int64  `json:"exp"`
		Subject  string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return uuid.UUID{}, fmt.Errorf("failed to parse id token: %w", err)
	}
	switch {
	case claims.Issuer != server.serverConfig.CognitoIssuer:
		return uuid.UUID{}, fmt.Errorf("id token from another issuer: %s", claims.Issuer)
	case claims.Audience != server.serverConfig.CognitoClientID:
		return uuid.UUID{}, fmt.Errorf("id token for another client: %s", claims.Audience)
	case time.Now().Unix() >= claims.Expires:
		return uuid.UUID{}, errors.New("id token has expired")
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("id token subject is not a UUID: %w", err)
	}
	return userID, nil
}

func (server *Server) HandleGuestLogin(w http.ResponseWriter, r *http.Request) {
	log := requestLogger(r.Context())
	if err := server.db.DeleteExpiredLogins(r.Context()); err != nil {
		log.Error("failed to clean up old logins", "error", err) // the new guest can still play
	}
	guest, err := server.db.CreateGuest(r.Context())
	if err == nil {
		err = server.startSession(w, r, guest.UserID)
	}
	if err != nil {
		log.Error("failed to log in a guest", "error", err)
		http.Error(w, "Failed to create a guest", http.StatusInternalServerError)
		return
	}
	log.Info("guest logged in", "user_id", guest.UserID, "player_id", guest.PlayerID)
	writeRedirect(w, "/lobby.html")
}

// HandleLogout also ends Cognito's own login. Otherwise the next "Log in"
// would skip the password.
func (server *Server) HandleLogout(w http.ResponseWriter, r *http.Request) {
	user, ok := server.sessionUser(w, r)
	if !ok {
		return
	}
	cookie, _ := r.Cookie(sessionCookie) // sessionUser has checked it
	if err := server.db.DeleteSession(r.Context(), cookie.Value); err != nil {
		requestLogger(r.Context()).Error("failed to log out", "user_id", user.UserID, "error", err)
		http.Error(w, "Failed to log out", http.StatusInternalServerError)
		return
	}
	setCookie(w, r, sessionCookie, "", "/", -1)
	if user.IsGuest || server.serverConfig.CognitoDomain == "" {
		writeRedirect(w, "/")
		return
	}
	query := url.Values{
		"client_id":  {server.serverConfig.CognitoClientID},
		"logout_uri": {requestOrigin(r) + "/"},
	}
	writeRedirect(w, server.serverConfig.CognitoDomain+"/logout?"+query.Encode())
}

// HandleAuthMe tells the pages who is logged in. An empty player_id means the
// player still has to pick a name.
func (server *Server) HandleAuthMe(w http.ResponseWriter, r *http.Request) {
	user, ok := server.sessionUser(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"player_id": user.PlayerID,
		"is_guest":  user.IsGuest,
	})
}

// HandleCreateUser creates the player when someone picks a name after their
// first login.
func (server *Server) HandleCreateUser(w http.ResponseWriter, r *http.Request) {
	user, ok := server.sessionUser(w, r)
	if !ok {
		return
	}
	if user.PlayerID != "" {
		http.Error(w, "You already have a name", http.StatusConflict)
		return
	}
	var req CreateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request payload", http.StatusBadRequest)
		return
	}
	// Names are shown in other players' terminals, so no control characters.
	if !validPlayerName.MatchString(req.PlayerID) {
		http.Error(w, "Use 3 to 20 letters, digits, - or _", http.StatusBadRequest)
		return
	}
	if strings.HasPrefix(strings.ToLower(req.PlayerID), "guest") {
		http.Error(w, "Names starting with Guest are reserved", http.StatusBadRequest)
		return
	}
	err := server.db.CreateUser(r.Context(), user.UserID, req.PlayerID)
	if errors.Is(err, db.ErrNameTaken) {
		http.Error(w, "That name is taken", http.StatusConflict)
		return
	}
	if err != nil {
		requestLogger(r.Context()).Error("failed to create user", "user_id", user.UserID, "error", err)
		http.Error(w, "Failed to save your name", http.StatusInternalServerError)
		return
	}
	writeRedirect(w, "/lobby.html")
}

func writeRedirect(w http.ResponseWriter, target string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"redirect": target})
}

func redirectToLoginPage(w http.ResponseWriter, r *http.Request, message string) {
	http.Redirect(w, r, "/?error="+url.QueryEscape(message), http.StatusFound)
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		return "https"
	}
	return "http"
}

// requestOrigin is the address the browser used. Cognito only redirects to
// registered addresses, so a faked Host header gets nowhere.
func requestOrigin(r *http.Request) string {
	return requestScheme(r) + "://" + r.Host
}
