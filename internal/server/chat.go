package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"terminal-dungeon/internal/game"
	"terminal-dungeon/internal/safe"
)

func (server *Server) BroadcastGlobalMessage(msg string) {
	server.lobbyMu.Lock()
	server.chatHistory = append(server.chatHistory, msg)
	if len(server.chatHistory) > game.MaxChatHistory {
		server.chatHistory = server.chatHistory[1:]
	}
	for connection := range server.lobbyConns {
		select {
		case connection.Write <- msg:
		default:
		}
	}
	server.lobbyMu.Unlock()

	// Fan out to every game: a channel delivers each value to only one
	// reader, so games can't share one global chat channel.
	server.mu.RLock()
	games := slices.Collect(maps.Values(server.activeGames))
	server.mu.RUnlock()
	for _, g := range games {
		if !g.DeliverGlobalChat(msg) {
			slog.Warn("global chat inbox full, message dropped", "game_id", g.GameId)
		}
	}
}
func (server *Server) SendGlobalChatToDB(playerId string, message string) {
	server.mu.RLock()
	userId, exists := server.playerUsers[playerId]
	server.mu.RUnlock()
	if !exists {
		slog.Warn("global chat dropped, player not matched to user", "player_id", playerId)
		return
	}
	msgBroadcasted := fmt.Sprintf("[%s]: %s", playerId, message)
	slog.Info("global chat", "player_id", playerId, "length", len(message))
	slog.Debug("global chat text", "player_id", playerId, "text", message)

	server.enqueueDBWrite("send global chat", func(ctx context.Context) error {
		return server.db.CallFunction(ctx, "global_chat_message_send", userId, message, msgBroadcasted)
	})
}

type AchievementNotificationPayload struct {
	PlayerID             string `json:"player_id"`
	Title                string `json:"title"`
	IsGlobalAnnouncement bool   `json:"is_global_announcement"`
}

func (server *Server) handleAchievementUnlockedEvent(payload string) {
	var payloadJson AchievementNotificationPayload
	if err := json.Unmarshal([]byte(payload), &payloadJson); err != nil {
		slog.Error("failed to unmarshal achievement unlocked payload", "error", err)
		return
	}
	if !payloadJson.IsGlobalAnnouncement {
		slog.Debug("achievement unlocked, not announced globally", "player_id", payloadJson.PlayerID, "title", payloadJson.Title)
		return
	}
	standby := standbyAnnouncement(payloadJson.PlayerID, payloadJson.Title)
	if server.serverConfig.AnthropicAPIKey == "" {
		server.BroadcastGlobalMessage("[Achievement]: " + standby)
		return
	}
	// In the background: this goroutine also delivers the global chat.
	safe.Go("announce achievement", func() {
		line, err := server.writeAnnouncement(payloadJson.PlayerID, payloadJson.Title)
		if err != nil {
			slog.Warn("using a standby announcement", "player_id", payloadJson.PlayerID, "error", err)
			line = standby
		}
		server.BroadcastGlobalMessage("[Achievement]: " + line)
	}, nil)
}
