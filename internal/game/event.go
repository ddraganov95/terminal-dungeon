package game

import "log/slog"

type EventType int

const (
	EventTypeKey EventType = iota
	EventTypeConnect
	EventTypeDisconnect
	EventTypeGameDestroy
	EventTypeDeactivateGame
	EventTypeCopyGame
	EventTypeGlobalChatMsg
	EventTypeGameChatMsg
	EventTypeAchievementUnlocked
	EventTypeLevelCompleted
)

type GameEvent struct {
	RespChan chan error
	Object   any
	PlayerID string
	Type     EventType
	Key      rune
	// ConnID identifies the websocket a Connect/Disconnect came from, so a
	// late Disconnect from a replaced socket can't kick the newer session.
	// 0 means "not tied to a connection" (always applies).
	ConnID uint64
}
type ServerEvent struct {
	RespChan chan error
	Object   any
	PlayerID string
	Value    string
	Type     EventType
	// ConnID (on EventTypeDisconnect) is the connection the player had when
	// disconnected; the server must not act on a newer connection.
	ConnID uint64
}

func (game *Game) ProcessInputs() {
	for {
		select {
		case event := <-game.EventChan:
			switch event.Type {
			case EventTypeConnect:
				event.RespChan <- game.HandlePlayerConnect(event)
			case EventTypeDisconnect:
				if p, ok := game.GetPlayerByID(event.PlayerID); ok && event.ConnID != 0 && p.ConnID != event.ConnID {
					slog.Debug("ignoring disconnect of replaced connection", "player_id", event.PlayerID, "conn_id", event.ConnID, "current_conn_id", p.ConnID)
					break
				}
				game.HandlePlayerDisconnect(event.PlayerID, DisconnectReasonSocketClosed)
			case EventTypeKey:
				if receiver, ok := game.GetActivePlayerById(event.PlayerID); ok {
					receiver.KeyQueue = append(receiver.KeyQueue, event.Key)
					receiver.AFKMinutes = 0
				}
			}
		default:
			return
		}
	}
}
