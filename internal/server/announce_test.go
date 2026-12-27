package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"terminal-dungeon/internal/game"
)

// Players get Claude's line only if it can be shown, and always get one message.
func TestAchievementAnnouncement(t *testing.T) {
	const standby = "" // any of the standby messages
	for name, c := range map[string]struct {
		status       int
		stopReason   string
		reply, shown string
	}{
		"good line":       {200, "end_turn", " Goblins now fear alice.\n", "Goblins now fear alice."},
		"too long":        {200, "end_turn", "alice " + strings.Repeat("x", 60), standby},
		"no player name":  {200, "end_turn", "Ten goblins fell.", standby},
		"two lines":       {200, "end_turn", "alice won.\nGoblins lost.", standby},
		"control code":    {200, "end_turn", "alice \x1b[2J won.", standby},
		"cut off":         {200, "max_tokens", "alice has", standby},
		"refused":         {200, "refusal", "", standby},
		"no credits left": {400, "", "", standby},
	} {
		t.Run(name, func(t *testing.T) {
			var asked string
			claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				asked = string(body)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				json.NewEncoder(w).Encode(map[string]any{
					"type": "message", "role": "assistant", "stop_reason": c.stopReason,
					"content": []map[string]string{{"type": "text", "text": c.reply}},
				})
			}))
			defer claude.Close()

			lobby := &ChatWSConnection{Write: make(chan string, 2)}
			id := uuid.New()
			srv := &Server{
				serverConfig: ServerConfig{AnthropicAPIKey: "test", AnthropicURL: claude.URL},
				lobbyConns:   map[*ChatWSConnection]struct{}{lobby: {}},
				achievementCat: &game.AchievementCatalog{Defs: map[uuid.UUID]*game.AchievementDef{
					id: {ID: id, Title: "Goblin Slayer Apprentice", Description: "Kill 10 goblins"},
				}},
			}
			srv.handleAchievementUnlockedEvent(`{"player_id":"alice","title":"Goblin Slayer Apprentice","is_global_announcement":true}`)

			select {
			case got := <-lobby.Write:
				line, _ := strings.CutPrefix(got, "[Achievement]: ")
				if c.shown == standby {
					if !isStandby(line, "alice", "Goblin Slayer Apprentice") {
						t.Errorf("lobby got %q, want a standby message", got)
					}
				} else if line != c.shown {
					t.Errorf("lobby got %q, want %q", got, c.shown)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no announcement")
			}
			if !strings.Contains(asked, "alice") || !strings.Contains(asked, "Kill 10 goblins") {
				t.Errorf("Claude was not told who did what: %s", asked)
			}
		})
	}
}

func isStandby(line, playerID, title string) bool {
	return slices.ContainsFunc(standbyAnnouncements, func(format string) bool {
		return line == fmt.Sprintf(format, playerID, title)
	})
}

func TestStandbyAnnouncementsFitTheChat(t *testing.T) {
	longestName := strings.Repeat("x", 20)
	for _, format := range standbyAnnouncements {
		if _, err := checkAnnouncement(fmt.Sprintf(format, longestName, "Goblin Slayer Apprentice"), longestName); err != nil {
			t.Errorf("%q: %v", format, err)
		}
	}
}
