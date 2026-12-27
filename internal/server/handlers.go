package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"terminal-dungeon/internal/db"
	"terminal-dungeon/internal/game"
	"terminal-dungeon/internal/safe"
	"uuid"

	"github.com/gorilla/websocket"
)

func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		requestLogger(r.Context()).Error("failed to encode response", "error", err)
	}
}

func (server *Server) handleDBEvent(channel, payload string) {
	switch channel {
	case "achievement_unlocked":
		server.handleAchievementUnlockedEvent(payload)
	case "global_chat":
		server.BroadcastGlobalMessage(payload)
	default:
		slog.Warn("unhandled db event channel", "channel", channel)
	}
}
func (server *Server) HandleCreateGame(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID, playerID := player.UserID, player.PlayerID
	targetGameID := uuid.NewV7()
	// Not started yet: if anything below fails the game is just dropped,
	// with no goroutines left running.
	targetGame := game.CreateGame(targetGameID, server.achievementCat)

	if err := targetGame.Validate(playerID); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	if err := server.db.InsertNewGame(r.Context(), targetGameID, server.buildServerHost()); err != nil {
		requestLogger(r.Context()).Error("failed to create game in db", "game_id", targetGameID, "player_id", playerID, "error", err)
		http.Error(w, "Failed to create game", http.StatusInternalServerError)
		return
	}
	requestLogger(r.Context()).Info("game created", "game_id", targetGameID, "player_id", playerID)
	// Add joining player's achievement progress in this room
	progress, err := server.db.FetchPlayerProgress(r.Context(), userID)
	if err == nil {
		targetGame.AchievementEngine.LoadPlayerAchievements(playerID, progress)
	}

	// Setup succeeded: start the server listener and the game, then make it
	// visible to joins and websocket connects.
	go server.listenToGameEvents(targetGame)
	targetGame.Start()

	server.mu.Lock()
	server.activeGames[targetGame.GameId] = targetGame
	server.playerSessions[playerID] = targetGame.GameId
	server.mu.Unlock()

	writeJSON(w, r, GameResponse{
		GameID:      targetGameID.String(),
		RedirectURL: server.BuildGamePageURL(r, server.buildServerHost(), targetGameID),
	})
}

func (server *Server) HandleJoinGame(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID, playerID := player.UserID, player.PlayerID
	parsedID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Invalid game ID format", http.StatusBadRequest)
		return
	}
	host, err := server.db.FetchGameHostByGameId(r.Context(), parsedID)
	if err != nil {
		requestLogger(r.Context()).Error("failed to look up game host", "game_id", parsedID, "error", err)
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}
	response := GameResponse{
		GameID:      parsedID.String(),
		RedirectURL: server.BuildGamePageURL(r, host, parsedID),
	}
	if host != server.buildServerHost() {
		writeJSON(w, r, response)
		return
	}

	server.mu.RLock()
	targetGame, exists := server.activeGames[parsedID]
	server.mu.RUnlock()

	if !exists {
		http.Error(w, "Game session not found", http.StatusNotFound)
		return
	}

	if err := targetGame.Validate(playerID); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	// Add joining player's achievement progress in this room
	progress, err := server.db.FetchPlayerProgress(r.Context(), userID)
	if err == nil {
		targetGame.AchievementEngine.LoadPlayerAchievements(playerID, progress)
	}

	server.mu.Lock()
	server.playerSessions[playerID] = targetGame.GameId
	server.mu.Unlock()

	writeJSON(w, r, response)
}

func (server *Server) HandleWebSocket(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	playerID := player.PlayerID
	server.mu.Lock()
	server.playerUsers[playerID] = player.UserID
	server.mu.Unlock()
	g, ok := server.FindGameByPlayerId(playerID)
	if !ok {
		requestLogger(r.Context()).Warn("no game found for player on websocket connect", "player_id", playerID)
		return
	}

	server.mu.Lock()
	oldConn, exists := server.activeConns[playerID]
	delete(server.activeConns, playerID)
	server.mu.Unlock()
	if exists {
		slog.Info("closing old connection for reconnecting player", "player_id", playerID)
		oldConn.Conn.Close()
	}

	conn, err := server.Upgrader.Upgrade(w, r, nil)
	if err != nil {
		requestLogger(r.Context()).Info("websocket upgrade failed", "player_id", playerID, "error", err)
		return
	}
	newConnection := &GameWSConnection{Conn: conn, ConnID: server.nextConnID.Add(1)}
	if err := server.RegisterPlayer(r.Context(), g, player, newConnection); err != nil {
		// The upgrade already succeeded, so tell the client why with a close
		// frame (web/game.js shows the reason in the lobby).
		reason := err.Error()
		if len(reason) > 120 { // control frame payload limit is 125 bytes
			reason = reason[:120]
		}
		if err := conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(CloseCodeJoinRejected, reason),
			time.Now().Add(time.Second)); err != nil {
			requestLogger(r.Context()).Debug("join rejection close frame not sent", "player_id", playerID, "error", err)
		}
		if err := conn.Close(); err != nil {
			requestLogger(r.Context()).Debug("rejected websocket close failed", "player_id", playerID, "error", err)
		}
		requestLogger(r.Context()).Info("websocket join rejected", "game_id", g.GameId, "player_id", playerID, "close_code", CloseCodeJoinRejected, "reason", reason)
		return
	}
	defer server.DisconnectPlayer(g, playerID, newConnection)

	// If the frame writer panics, close the socket: the reader then fails and
	// the normal disconnect path runs.
	safe.Go("stream frames", func() {
		server.streamFrames(g, playerID, newConnection)
	}, func(any) { conn.Close() })
	server.readPlayerInputs(g, playerID, conn)
}

func (server *Server) HandleLobbyChatWS(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	playerID := player.PlayerID
	// The session may be older than this server process.
	server.mu.Lock()
	server.playerUsers[playerID] = player.UserID
	server.mu.Unlock()
	conn, err := server.Upgrader.Upgrade(w, r, nil)
	if err != nil {
		requestLogger(r.Context()).Info("lobby chat websocket upgrade failed", "player_id", playerID, "error", err)
		return
	}
	server.lobbyMu.Lock()
	chatConn := &ChatWSConnection{Conn: conn, Write: make(chan string, 50)}
	server.lobbyConns[chatConn] = struct{}{}
	safe.Go("lobby chat writer", func() {
		for msg := range chatConn.Write {
			conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
				requestLogger(r.Context()).Debug("lobby chat write failed", "player_id", playerID, "error", err)
				break
			}
		}
	}, func(any) { conn.Close() })
	for _, historyMsg := range server.chatHistory {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(historyMsg)); err != nil {
			requestLogger(r.Context()).Debug("lobby chat history write failed", "player_id", playerID, "error", err)
			break
		}
	}
	server.lobbyMu.Unlock()

	defer func() {
		server.lobbyMu.Lock()
		delete(server.lobbyConns, chatConn)
		server.lobbyMu.Unlock()
		close(chatConn.Write)
		conn.Close()
	}()

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			requestLogger(r.Context()).Debug("lobby chat connection closed", "player_id", playerID, "error", err)
			break
		}

		// Games draw chat on the players' terminals, which obey control codes.
		text := strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return -1
			}
			return r
		}, string(msg))
		// The chat box in lobby.html has the same limit.
		if text == "" || utf8.RuneCountInString(text) > game.MaxChatMessageLength {
			continue
		}
		server.SendGlobalChatToDB(playerID, text)
	}
}

func (server *Server) HandleGetSelf(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID, playerID := player.UserID.String(), player.PlayerID
	userSummary, err := server.db.FetchUserSummary(r.Context(), userID)
	if err != nil {
		requestLogger(r.Context()).Error("failed to fetch user summary", "user_id", userID, "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, r, userSummary)
	requestLogger(r.Context()).Debug("fetched user summary", "player_id", playerID, "user_id", userSummary.UserID)
}

func (server *Server) HandleGetSelfAchievements(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID := player.UserID
	achievements, err := server.db.FetchPlayerProgress(r.Context(), userID)
	if err != nil {
		requestLogger(r.Context()).Error("failed to fetch achievements", "user_id", userID, "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, r, achievements)

	requestLogger(r.Context()).Debug("fetched achievements", "user_id", userID)
}

const LeaderBoardPageSize = 10 //NUMBER OF ROWS SHOWN ON THE LEADERBOARD
type SelfLeaderboardReponse struct {
	LeaderboardReponse
	CurrentUser db.UserLeaderboardView `json:"CurrentUser"`
}

func (server *Server) HandleGetSelfLeaderboard(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID := player.UserID
	// Fetch 10 + 1 rows aligned to user's page
	usersOnLeaderboard, err := server.db.FetchUserLeaderboard(r.Context(), userID, LeaderBoardPageSize)
	if err != nil {
		requestLogger(r.Context()).Error("failed to fetch leaderboard", "user_id", userID, "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var response SelfLeaderboardReponse
	i := slices.IndexFunc(usersOnLeaderboard, func(u db.UserLeaderboardView) bool { return u.UserID == userID })
	if i >= 0 {
		response.CurrentUser = usersOnLeaderboard[i]
	} else {
		requestLogger(r.Context()).Warn("user not found on leaderboard page", "user_id", userID)
	}
	response.LeaderboardReponse = leaderboardPage(usersOnLeaderboard, max(0, response.CurrentUser.Rank-1)/LeaderBoardPageSize+1)
	writeJSON(w, r, response)
	requestLogger(r.Context()).Debug("fetched leaderboard", "user_id", userID)
}

type LeaderboardReponse struct {
	UsersOnPage           []db.UserLeaderboardView `json:"UsersOnPage"`
	CurrentPage           int                      `json:"CurrentPage"`
	NextPageAvailable     bool                     `json:"NextPageAvailable"`
	PreviousPageAvailable bool                     `json:"PreviousPageAvailable"`
}

// leaderboardPage expects one row more than fits on the page if there is a next one.
func leaderboardPage(users []db.UserLeaderboardView, page int) LeaderboardReponse {
	return LeaderboardReponse{
		UsersOnPage:           users[:min(len(users), LeaderBoardPageSize)],
		CurrentPage:           page,
		NextPageAvailable:     len(users) > LeaderBoardPageSize,
		PreviousPageAvailable: page > 1,
	}
}

func (server *Server) HandleLeaderboard(w http.ResponseWriter, r *http.Request) {
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	usersOnLeaderboard, err := server.db.FetchLeaderboardPage(r.Context(), page, LeaderBoardPageSize)
	if err != nil {
		requestLogger(r.Context()).Error("failed to fetch leaderboard page", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, r, leaderboardPage(usersOnLeaderboard, page))
}
func (server *Server) HandleGetSelfConfig(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID, playerID := player.UserID, player.PlayerID
	requestLogger(r.Context()).Debug("fetching user configuration", "user_id", userID, "player_id", playerID)

	userConfig, err := server.db.FetchUserConfiguration(r.Context(), userID)
	if err != nil {
		requestLogger(r.Context()).Error("failed to fetch user configuration", "user_id", userID, "error", err)
	}

	writeJSON(w, r, userConfig)
}

// Keys hard-coded in game.Player.InitKeybindings (copy game ID, next level,
// enter to type). A user keybind on one of these would be silently overridden.
var reservedKeybindKeys = map[string]struct{}{
	"c":  {},
	" ":  {},
	"\r": {},
}

func (server *Server) HandleUpdateSelfConfig(w http.ResponseWriter, r *http.Request, player *db.SessionUser) {
	userID, playerID := player.UserID, player.PlayerID
	var userConfig db.UserConfiguration

	if err := json.NewDecoder(r.Body).Decode(&userConfig); err != nil {
		http.Error(w, "Sent config is wrong format", http.StatusBadRequest)
		return
	}
	seenKeys := make(map[string]string)

	for action, key := range userConfig.Keybinds {
		runes := []rune(key)
		if len(runes) != 1 {
			http.Error(w, fmt.Sprintf("Keybinding for '%s' must be exactly 1 character", action), http.StatusBadRequest)
			return
		}

		if _, reserved := reservedKeybindKeys[key]; reserved {
			http.Error(w, fmt.Sprintf("Key '%s' is reserved and cannot be assigned to '%s'",
				key,
				db.GetActionLabel(action),
			), http.StatusBadRequest)
			return
		}

		if existingAction, exists := seenKeys[key]; exists {
			http.Error(w, fmt.Sprintf("Key '%s' cannot be assigned to '%s' (already bound to '%s')",
				key,
				db.GetActionLabel(action),
				db.GetActionLabel(existingAction)),
				http.StatusBadRequest,
			)
			return
		}

		seenKeys[key] = action
	}

	requestLogger(r.Context()).Debug("updating user configuration", "user_id", userID, "player_id", playerID)

	if err := server.db.UpsertUserConfiguration(r.Context(), userID, userConfig); err != nil {
		requestLogger(r.Context()).Error("failed to save user configuration", "user_id", userID, "error", err)
		http.Error(w, "failed to save configuration", http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, userConfig)
}
