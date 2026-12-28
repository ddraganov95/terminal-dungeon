package server

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"terminal-dungeon/internal/game"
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
