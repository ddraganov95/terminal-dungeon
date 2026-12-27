package game

import (
	"fmt"
	"time"
)

type Event struct {
	Runes     []rune
	Text      string
	CreatedAt time.Time
}

func (game *Game) CreateLog(format string, args ...any) {
	runes := []rune(fmt.Sprintf(format, args...))
	if len(runes) > MaxMessageLength {
		runes = runes[:MaxMessageLength]
	}
	game.Events = append(game.Events, Event{
		Text:      string(runes),
		Runes:     runes,
		CreatedAt: time.Now(),
	})
}

func (game *Game) ExtractLogsToSave() []Event {
	logs := game.Events
	game.Events = nil
	return logs
}
