package game

import (
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Player struct {
	Entity
	Health
	Experience
	Direction
	PlayerSessionSummary
	Speed
	KeyBindings         map[rune]func(g *Game)
	TypingKeyBindings   map[rune]func(g *Game)
	DisplayChan         chan string
	ConnID              uint64               // current websocket (see GameEvent.ConnID)
	playStart           time.Time            // start of the current connected stretch (zero when disconnected)
	playedTime          time.Duration        // connected time from finished stretches
	saved               PlayerSessionSummary // what has already been written to user_stats
	KeyQueue            []rune
	UnlockedAttacks     []Attack
	LastDamageRecieved  Damage
	MessageBuffer       string
	PlayerState         PlayerState
	PlayerTypingChannel PlayerTypingChannel
	AFKMinutes          int
	EquippedAttack      int
}
type PlayerState int

const (
	StatePlaying PlayerState = iota
	StateTyping
	StateDisconnected
)

type PlayerTypingChannel int

const (
	StateTypingGameChat PlayerTypingChannel = iota
	StateTypingGlobalChat
)

func (player *Player) move(dir Direction) func(game *Game) {
	return func(game *Game) {
		if player.IsAlive() {
			player.Direction = dir
			game.Level.TryStep(player, dir)
		}
	}
}

func (player *Player) UpdatePlayer(game *Game) {
	//Naming is intentional so it doesn't get Updatable interface and doesnt get updated with all the entities
	//This is made so that we can always process player inputs regardless of game state
	if player.PlayerState == StateDisconnected {
		return
	}
	if player.PlayerState == StatePlaying && player.CurrentAttackSpeed > 0 {
		player.CurrentAttackSpeed--
	}
	// Dispatch each key by the state at that moment: an Enter earlier in the
	// batch can switch to typing, and later keys must be typed, not run as commands.
	for _, key := range player.KeyQueue {
		switch player.PlayerState {
		case StateDisconnected:
			player.KeyQueue = nil
			return // quit earlier in this batch
		case StatePlaying:
			if function, exists := player.KeyBindings[unicode.ToLower(key)]; exists {
				function(game)
			}
		case StateTyping:
			if function, exists := player.TypingKeyBindings[key]; exists {
				function(game)
			} else {
				player.AddToMessageBuffer(key)
			}
		}
	}
	player.KeyQueue = nil
}
func (player *Player) GetSymbol() rune {
	return SymbolPlayer
}
func (p *Player) IsAlive() bool {
	return p.CurrentHealth > 0
}
func NewPlayer(id string, keybinds map[string]string) *Player {
	player := &Player{
		ID:            id,
		CurrentHealth: 100, MaxHealth: 100,
		Blocker:          true,
		EquippedAttack:   AttackBasic,
		PlayerState:      StatePlaying,
		DisplayChan:      make(chan string, 100),
		PlayerID:         id,
		SessionStart:     time.Now(),
		Level:            1,
		NextLevelXP:      XpRequirements[1],
		MaxMovementSpeed: 3,
		MaxAttackSpeed:   12,
	}

	player.UnlockAttacks()
	player.InitKeybindings(keybinds)
	player.TypingKeyBindings = map[rune]func(g *Game){
		'\r': player.ChangeTypeState,
		'\b': player.RemoveLastByteMessage,
		127:  player.RemoveLastByteMessage,
		' ':  player.ChangePlayerTypingChannel,
	}

	return player
}
func (player *Player) Attack(game *Game) {
	if !player.IsAlive() || player.CurrentAttackSpeed > 0 {
		return
	}
	player.GetEquippedAttack().Execute(game, player)
	player.CurrentAttackSpeed = player.MaxAttackSpeed
}
func (player *Player) GetEquippedAttack() Attack {
	return player.UnlockedAttacks[player.EquippedAttack]
}
func (player *Player) ChangeEquippedAttack(game *Game) {
	player.EquippedAttack = (player.EquippedAttack + 1) % len(player.UnlockedAttacks)
}
func (player *Player) GetDirection() Direction {
	return player.Direction
}
func (player *Player) TakeDamage(damage Damage, game *Game) {
	damageToTake := damage.Value * (100 - PlayerDamageReductionPercent) / 100
	player.CurrentHealth -= damageToTake
	player.LastDamageRecieved = damage
	slog.Debug("player took damage", "player_id", player.GetID(), "amount", damageToTake, "source", damage.EntityID)
	player.DamageTaken += damageToTake
	player.CheckDeath(game)
	game.CreateLog("%s %s hits %s for %d damage", LogInfo, damage.EntityID, player.GetID(), damageToTake)
}
func (player *Player) CheckDeath(game *Game) {
	if !player.IsAlive() {
		killer := player.LastDamageRecieved.EntityID
		player.KilledBy = killer
		slog.Info("player killed", "player_id", player.GetID(), "killer", killer)
		player.CurrentHealth = 0
		game.CreateLog("%s %s Died to %s", LogSuccess, player.GetID(), killer)
		game.Level.RemoveEntity(player)
		game.PlayerDeaths++
	}
}
func (player *Player) GetDamage(attackDamage int) int {
	return attackDamage * PlayerDamageMultiplier
}
func (player *Player) GetProjectileSpeed() int {
	return 3
}
func (player *Player) GainXp(xp int) {
	if !player.IsAlive() {
		return
	}
	player.ExperienceVal += xp
	player.XPGained += xp
	for player.ExperienceVal >= player.NextLevelXP {
		player.ExperienceVal -= player.NextLevelXP
		player.Level++
		player.NextLevelXP = XpRequirements[player.Level]
		player.UnlockAttacks()
	}
}
func (player *Player) UnlockAttacks() {
	var available []Attack
	for _, attack := range GlobalAttacks {
		if player.Level >= attack.RequiredLevel {
			available = append(available, attack)
		}
	}
	if len(available) > len(player.UnlockedAttacks) {
		player.EquippedAttack = len(available) - 1
	}
	player.UnlockedAttacks = available
}
func (player *Player) AddScore(score int) {
	player.Score += int(float64(score) * (1.0 + float64(player.LevelsCompleted)*0.1))
}

func (player *Player) InitKeybindings(playerKeybinds map[string]string) {
	// Map JSON config keys to player action methods
	nameToMethod := map[string]func(g *Game){
		"move_up":      player.move(Direction{Y: -1}),
		"move_down":    player.move(Direction{Y: 1}),
		"move_left":    player.move(Direction{X: -1}),
		"move_right":   player.move(Direction{X: 1}),
		"attack_enemy": player.Attack,
		"quit_game":    player.QuitGame,
		"swap_attack":  player.ChangeEquippedAttack,
	}

	finalKeybinds := make(map[rune]func(g *Game))

	// Dynamically assign configured keybindings
	for configKey, method := range nameToMethod {
		if str, ok := playerKeybinds[configKey]; ok && len(str) > 0 {
			finalKeybinds[[]rune(str)[0]] = method
		}
	}

	finalKeybinds['\r'] = player.ChangeTypeState
	finalKeybinds[' '] = player.GetNextLevel
	finalKeybinds['c'] = player.CopyGameId

	player.KeyBindings = finalKeybinds
}

func (player *Player) QuitGame(game *Game) {
	game.AchievementEngine.PublishEvent(AchievementEvent{
		PlayerIDs: []string{player.GetID()},
		Key:       "GAME:default",
		Amount:    0,
	})
	game.CreateLog("Quitting Game...")
	// Runs inside the game loop (which holds game.Mu and is the only reader
	// of EventChan), so handle it directly: sending to EventChan from here
	// deadlocks the loop when the channel is full.
	game.HandlePlayerQuit(player.GetID())
}
func (player *Player) GetNextLevel(game *Game) {
	// Only an alive player, and only during intermission, may start the next
	// level (otherwise space would regenerate the level mid-fight).
	if !player.IsAlive() || game.State != StateGameIntermission {
		return
	}
	game.HandleNextLevel() // see QuitGame for why this is not sent to EventChan
}
func (player *Player) CopyGameId(game *Game) {
	game.ServerEventChan <- ServerEvent{
		Type:     EventTypeCopyGame,
		PlayerID: player.GetID(),
		Value:    player.GameID,
	}
	game.CreateLog("Game ID copied!")
}

// ============================================================================
// Chat & Typing Subsystem
// ============================================================================
func (player *Player) ChangeTypeState(game *Game) {
	if player.PlayerState == StateTyping {
		player.SendMessage(game)
		player.PlayerState = StatePlaying
		return
	}
	player.PlayerState = StateTyping
}
func (player *Player) ChangePlayerTypingChannel(game *Game) {
	if rest, ok := strings.CutPrefix(player.MessageBuffer, "/1"); ok {
		player.PlayerTypingChannel = StateTypingGameChat
		player.MessageBuffer = rest
	} else if rest, ok := strings.CutPrefix(player.MessageBuffer, "/2"); ok {
		player.PlayerTypingChannel = StateTypingGlobalChat
		player.MessageBuffer = rest
	} else {
		player.AddToMessageBuffer(' ')
	}
}
func (player *Player) GetCursor() string {
	if player.PlayerTypingChannel == StateTypingGlobalChat {
		return ChatCursorGlobalChat
	}
	return ChatCursorGameChat
}
func (player *Player) RemoveLastByteMessage(game *Game) {
	_, size := utf8.DecodeLastRuneInString(player.MessageBuffer)
	player.MessageBuffer = player.MessageBuffer[:len(player.MessageBuffer)-size]
}
func (player *Player) SendMessage(game *Game) {
	if player.MessageBuffer == "" {
		return
	}
	eventType := EventTypeGameChatMsg
	if player.PlayerTypingChannel == StateTypingGlobalChat {
		eventType = EventTypeGlobalChatMsg
	}
	game.ServerEventChan <- ServerEvent{Type: eventType, PlayerID: player.GetID(), Value: player.MessageBuffer}
	player.MessageBuffer = ""
}
func (player *Player) AddToMessageBuffer(key rune) {
	if !unicode.IsPrint(key) {
		return // other players' terminals would obey control codes
	}
	if len(player.MessageBuffer) < MaxChatMessageLength-5 {
		player.MessageBuffer += string(key)
	}
}
