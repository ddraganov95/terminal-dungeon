package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"terminal-dungeon/internal/db"
	"terminal-dungeon/internal/game"
	"terminal-dungeon/internal/safe"

	"github.com/gorilla/websocket"
)

var errGameEnded = errors.New("game has ended")

func (server *Server) RegisterPlayer(ctx context.Context, g *game.Game, player *db.SessionUser, conn *GameWSConnection) error {
	userConfig, err := server.db.FetchUserConfiguration(ctx, player.UserID)
	if err != nil {
		return err
	}

	respChan := make(chan error, 1)
	if !g.SendEvent(game.GameEvent{
		Type:     game.EventTypeConnect,
		PlayerID: player.PlayerID,
		RespChan: respChan,
		Object:   userConfig.Keybinds,
		ConnID:   conn.ConnID,
	}) {
		return errGameEnded
	}

	select {
	case err := <-respChan:
		if err != nil {
			return err
		}
	case <-g.DestroyChan:
		return errGameEnded
	}

	server.mu.Lock()
	server.activeConns[player.PlayerID] = conn
	server.mu.Unlock()

	server.runAsync("announce player connection", g.GameId, func(ctx context.Context) error {
		payload, err := json.Marshal(playerConnected{PlayerID: player.PlayerID, Server: server.address()})
		if err != nil {
			return err
		}
		return server.db.CallFunction(ctx, "pg_notify", playerConnectedChannel, string(payload))
	})
	return nil
}

// playerConnectedChannel tells every server where a player just connected to a
// game.
const playerConnectedChannel = "player_connected"

type playerConnected struct {
	PlayerID string `json:"player_id"`
	Server   string `json:"server"`
}

// handlePlayerConnectedEvent closes the player's game connection here if they
// are now playing on another server, so nobody plays two games at once.
func (server *Server) handlePlayerConnectedEvent(payload string) {
	var event playerConnected
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		slog.Error("failed to unmarshal player connected payload", "error", err)
		return
	}
	if event.Server == server.address() {
		return // HandleWebSocket has already closed the older connection
	}
	server.mu.RLock()
	conn, exists := server.activeConns[event.PlayerID]
	server.mu.RUnlock()
	if exists {
		slog.Info("closing connection, player is on another server", "player_id", event.PlayerID, "conn_id", conn.ConnID, "server", event.Server)
		conn.Conn.Close()
	}
}

func (server *Server) streamFrames(g *game.Game, playerID string, conn *GameWSConnection) {
	g.Mu.RLock()
	player, exists := g.GetPlayerByID(playerID)
	g.Mu.RUnlock()
	if !exists {
		return
	}

	for {
		select {
		case <-g.DestroyChan:
			return
		case frame := <-player.DisplayChan:
			if err := conn.WriteText(frame); err != nil {
				return
			}
		}
	}
}

func (server *Server) readPlayerInputs(g *game.Game, playerID string, conn *websocket.Conn) {
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if len(msg) > 0 && !g.SendEvent(game.GameEvent{
			PlayerID: playerID,
			Type:     game.EventTypeKey,
			Key:      rune(msg[0]),
		}) {
			return // game ended
		}
	}
}

// listenToGameEvents handles one game's server events until the game is
// deactivated. Each event runs under recovery, so a bug in one handler is
// logged and the loop keeps serving the game. Losing this loop would block the
// game's destroy path.
func (server *Server) listenToGameEvents(g *game.Game) {
	for event := range g.ServerEventChan {
		stop := false
		safe.Call("game server event", func() {
			stop = server.handleServerEvent(g, event)
		}, nil)
		if stop {
			return
		}
	}
}

// handleServerEvent handles one server event and reports whether the game has
// been deactivated, so the listener should exit.
func (server *Server) handleServerEvent(g *game.Game, event game.ServerEvent) bool {
	switch event.Type {
	case game.EventTypeDisconnect:
		payload, _ := event.Object.(game.PlayerDisconnectPayload)
		server.handlePlayerDisconnectEvent(g, event.PlayerID, event.ConnID, payload)
	case game.EventTypeGameDestroy:
		// Players still connected were disconnected by the game just
		// before this event, so their sessions are already being saved.
		event.RespChan <- server.handleGameFinalization(g, event.Value)
	case game.EventTypeDeactivateGame:
		server.mu.Lock()
		delete(server.activeGames, g.GameId)
		server.mu.Unlock()
		return true
	case game.EventTypeCopyGame:
		server.mu.RLock()
		connection, exists := server.activeConns[event.PlayerID]
		server.mu.RUnlock()
		if exists {
			if err := connection.WriteJSON(OutboundWSMessage{
				Type:    "copy_clipboard",
				Payload: event.Value,
			}); err != nil {
				slog.Debug("copy clipboard message not sent", "game_id", g.GameId, "player_id", event.PlayerID, "error", err)
			}
		}
	case game.EventTypeAchievementUnlocked:
		server.mu.RLock()
		userID, exists := server.playerUsers[event.PlayerID]
		server.mu.RUnlock()
		if !exists {
			slog.Error("achievement unlock: no DB user for player", "player_id", event.PlayerID)
			return false
		}

		slog.Debug("triggering achievement unlock", "game_id", g.GameId, "user_id", userID, "achievement_id", event.Value)

		payload, ok := event.Object.(game.AchievementUnlockedPayload)
		server.runAsync("save achievement unlock", g.GameId, func(ctx context.Context) error {
			if err := server.db.CallFunction(ctx, "player_achievement_unlock", userID, event.Value); err != nil {
				return err
			}
			if payload.IsGlobalAnnouncement {
				return server.announceAchievement(event.PlayerID, event.Value)
			}
			return nil
		})
		if ok && !payload.IsGlobalAnnouncement {
			select {
			case g.GameChat <- payload.Message:
			default: // the game loop reads this, but may be waiting for us
			}
		}
	case game.EventTypeLevelCompleted:
		if events, _ := event.Object.([]game.Event); len(events) > 0 {
			server.runAsync("save game events", g.GameId, func(ctx context.Context) error {
				return server.db.SaveGameEventsCopy(ctx, g.GameId, events)
			})
		}
	case game.EventTypeGlobalChatMsg:
		server.mu.RLock()
		_, exists := server.activeConns[event.PlayerID]
		server.mu.RUnlock()
		if !exists {
			slog.Warn("global chat dropped, no connection for player", "player_id", event.PlayerID)
			return false
		}
		server.SendGlobalChatToDB(event.PlayerID, event.Value)
	case game.EventTypeGameChatMsg:
		g.BroadcastGameChat(event.PlayerID, event.Value)
	}
	return false
}

// handlePlayerDisconnectEvent runs for every player the game disconnected
// (quit, closed tab, AFK kick, game end). It always saves the unsaved part of
// the session; then, if the player's socket is still registered, sends it the
// session summary and closes it. connID is the connection the game
// disconnected (0 = whichever is registered); a newer socket from a
// reconnect is left alone.
func (server *Server) handlePlayerDisconnectEvent(g *game.Game, playerID string, connID uint64, payload game.PlayerDisconnectPayload) {
	server.mu.RLock()
	userID, ok := server.playerUsers[playerID]
	connection, connExists := server.activeConns[playerID]
	server.mu.RUnlock()
	if connExists && connID != 0 && connection.ConnID != connID {
		slog.Debug("disconnect of old connection ignored", "game_id", g.GameId, "player_id", playerID, "conn_id", connID, "current_conn_id", connection.ConnID)
		connExists = false
	}

	if !ok {
		slog.Error("no user ID for player on disconnect, session not saved", "game_id", g.GameId, "player_id", playerID)
		if connExists {
			server.DisconnectPlayer(g, playerID, connection)
		}
		return
	}

	// In the background, so a slow database doesn't hold up the players who stay.
	server.runAsync("save player session", g.GameId, func(ctx context.Context) error {
		if connExists { // else the socket is gone (closed tab) or replaced by a reconnect
			defer server.DisconnectPlayer(g, playerID, connection)
		}
		stats, err := server.db.UpdatePlayerAfterDisconnect(ctx, userID, payload.Unsaved, payload.AchievementProgress)
		if err != nil {
			return fmt.Errorf("player %s: %w", playerID, err)
		}
		if !connExists {
			return nil
		}
		if err := connection.WriteJSON(map[string]any{
			"type":         "session_summary",
			"player_id":    playerID,
			"user_stats":   stats,
			"achievements": payload.Achievements,
		}); err != nil {
			slog.Debug("session summary not sent", "game_id", g.GameId, "player_id", playerID, "error", err)
		}
		return nil
	})
}

func (server *Server) DisconnectPlayer(g *game.Game, playerID string, targetConn *GameWSConnection) {
	server.mu.Lock()
	if activeConn, exists := server.activeConns[playerID]; exists && activeConn.Conn == targetConn.Conn {
		delete(server.activeConns, playerID)
	}
	server.mu.Unlock()

	// Normal-closure frame so the client sees a clean close, not a dropped TCP
	// connection. Sent after the session summary (see handlePlayerDisconnectEvent).
	_ = targetConn.Conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
		time.Now().Add(time.Second))
	targetConn.Conn.Close()

	g.SendEvent(game.GameEvent{ // no-op if the game already ended
		Type:     game.EventTypeDisconnect,
		PlayerID: playerID,
		ConnID:   targetConn.ConnID, // ignored by the game if this socket was replaced
	})
}
func (s *Server) runAsync(taskName string, gameID uuid.UUID, dbOp func(ctx context.Context) error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	if s.writesClosed {
		slog.Error("shutdown in progress, async db task dropped", "task", taskName, "game_id", gameID)
		return
	}
	s.asyncWG.Add(1)
	safe.Go("async db task", func() {
		defer s.asyncWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), DBWriteTimeout)
		defer cancel()

		if err := dbOp(ctx); err != nil {
			slog.Error("async db task failed", "task", taskName, "game_id", gameID, "error", err)
			return
		}
		slog.Debug("async db task completed", "task", taskName, "game_id", gameID)
	}, nil)
}
func (s *Server) handleGameFinalization(g *game.Game, status string) error {
	gameID := g.GameId
	summary := g.GenerateSummary()
	events := g.ExtractLogsToSave()

	// Enforce a strict timeout for the final write
	ctx, cancel := context.WithTimeout(context.Background(), DBWriteTimeout)
	defer cancel()

	if err := s.db.EndGameWithEvents(ctx, gameID, status, summary, events); err != nil {
		slog.Error("failed to finalize game in db", "game_id", gameID, "reason", status, "error", err)
		return err
	}

	slog.Info("game finalized", "game_id", gameID, "reason", status)
	return nil
}
