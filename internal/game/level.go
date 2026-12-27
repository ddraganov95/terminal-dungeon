package game

import (
	"fmt"
	"log/slog"
	"math/rand"
	"slices"
	"time"
)

type Level struct {
	CreatedAt         time.Time
	Entities          map[string]GameObject
	posEntities       map[Position][]GameObject
	Effects           map[string]Effect
	PlayerSpawnPoints []Position
	EnemySpawnPoints  []Position
	Enemies           []*Enemy
	Projectiles       []*Projectile
}

// InitializeLevel returns an empty level with walls around it.
func InitializeLevel() *Level {
	slog.Debug("preparing level")
	level := &Level{
		Entities:    make(map[string]GameObject),
		posEntities: make(map[Position][]GameObject),
		Effects:     make(map[string]Effect),
		CreatedAt:   time.Now(),
	}
	level.addBox(0, 0, LevelSizeX, LevelSizeY, "Wall")
	return level
}

// newLevelLayout builds the terrain and chooses the player and enemy spawn
// points. Spawn points are picked from cells with a clear exit path, so the
// layout is valid before any players or enemies are placed.
func newLevelLayout() *Level {
	level := InitializeLevel()
	for range MaxRegularZonesPerLevel {
		width := rand.Intn(MaxRegularZoneSizeX) + MinRegularZoneSizeX
		height := rand.Intn(MaxRegularZoneSizeY) + MinRegularZoneSizeY
		x := rand.Intn(LevelSizeX-width-2) + 1
		y := rand.Intn(LevelSizeY-height-2) + 1
		level.addBox(x, y, width, height, fmt.Sprintf("Zone_%d_%d", x, y))
	}

	var free []Position
	for y := 1; y < LevelSizeY-1; y++ {
		for x := 1; x < LevelSizeX-1; x++ {
			pos := Position{X: x, Y: y}
			if !level.IsBlocked(pos) && level.HasClearExitPath(pos) {
				free = append(free, pos)
			}
		}
	}
	rand.Shuffle(len(free), func(i, j int) { free[i], free[j] = free[j], free[i] })
	playerCount := min(PlayerSpawnPointsPerLevel, len(free))
	level.PlayerSpawnPoints = free[:playerCount]
	level.EnemySpawnPoints = free[playerCount:]
	return level
}

func NewLevel(game *Game) {
	slog.Debug("entering level generation", "game_id", game.GameId)
	level := newLevelLayout()

	game.Level = level
	game.TotalLevels++

	for _, player := range game.GetActivePlayers() {
		if !player.IsAlive() {
			continue
		}
		game.SpawnPlayer(player)
		player.CurrentHealth = player.MaxHealth
	}

	slog.Debug("players spawned", "game_id", game.GameId)
	game.SpawnEnemies(GetSpawnRulesForLevel(game.GetAveragePlayerLevel()))
	slog.Debug("level generated", "game_id", game.GameId, "level", game.TotalLevels, "enemies", game.EnemiesSpawned)
}

func (level *Level) Update(game *Game) {
	activePlayers := game.GetActivePlayers()
	if len(activePlayers) == 0 {
		return
	}

	if !slices.ContainsFunc(activePlayers, (*Player).IsAlive) {
		game.CreateLog("%s Everyone Died", LogError)
		game.CreateLog("%s Game Over!", LogError)
		game.State = StateGameOver
		return
	}

	if !slices.ContainsFunc(level.Enemies, (*Enemy).IsAlive) {
		game.CreateLog("%s Enemies Are All dead", LogSuccess)
		for _, player := range activePlayers {
			player.LevelsCompleted++
		}
		game.LevelsCompleted++
		game.AchievementEngine.PublishEvent(AchievementEvent{
			PlayerIDs: game.GetActiveAndAlivePlayerID(),
			Key:       "TIME:level_speedrun",
			Amount:    int64(time.Since(level.CreatedAt).Seconds()),
		})
		game.ServerEventChan <- ServerEvent{
			Type:   EventTypeLevelCompleted,
			Object: game.ExtractLogsToSave(),
		}
		game.State = StateGameIntermission
	}
}

// addBox adds the walls of a hollow rectangle.
func (level *Level) addBox(startX, startY, width, height int, id string) {
	line := func(x, y, dx, dy, length int, side string) {
		for i := range length {
			pos := Position{X: x + i*dx, Y: y + i*dy}
			level.AddEntity(CreateWall(fmt.Sprintf("%s%s_%d+%d", id, side, pos.X, pos.Y), pos))
		}
	}
	line(startX, startY, 1, 0, width, "Top")
	line(startX, startY+height-1, 1, 0, width, "Bot")
	line(startX, startY, 0, 1, height, "Left")
	line(startX+width-1, startY, 0, 1, height, "Right")
}

func (game *Game) SpawnEnemies(rules []SpawnRule) {
	availablePositions := game.Level.EnemySpawnPoints

	rand.Shuffle(len(availablePositions), func(i, j int) {
		availablePositions[i], availablePositions[j] = availablePositions[j], availablePositions[i]
	})

	posIndex := 0
	for _, rule := range rules {
		spawned := 0
		for posIndex < len(availablePositions) && spawned < rule.Count {
			pos := availablePositions[posIndex]
			posIndex++
			if _, taken := game.Level.GetEntityAt(pos); !taken {
				id := fmt.Sprintf("%s %d", rule.EnemyType, spawned+1)
				game.AddEnemy(CreateEnemy(id, pos, rule.EnemyType))
				spawned++
			}
		}
	}
}

func (level *Level) GetEntityAt(pos Position) ([]GameObject, bool) {
	entities := level.posEntities[pos]
	return entities, len(entities) > 0
}

func (level *Level) IsBlocked(pos Position) bool {
	for _, entity := range level.posEntities[pos] {
		if entity.IsBlocking() {
			return true
		}
	}
	return false
}

func (level *Level) GetAttackableAt(pos Position) (Attackable, bool) {
	for _, entity := range level.posEntities[pos] {
		if attackable, ok := entity.(Attackable); ok {
			return attackable, true
		}
	}
	return nil, false
}

func (level *Level) GetSpawnPoint() (Position, bool) {
	pos := level.PlayerSpawnPoints[rand.Intn(len(level.PlayerSpawnPoints))]
	if !level.IsBlocked(pos) {
		return pos, true
	}
	for _, pos := range level.PlayerSpawnPoints {
		if !level.IsBlocked(pos) {
			return pos, true
		}
	}
	return Position{}, false
}

func (level *Level) PutEntityAtPosition(entity GameObject, pos Position) bool {
	if _, taken := level.GetEntityAt(pos); !taken {
		entity.SetPosition(pos)
		level.AddEntity(entity)
		return true
	}
	return false
}

func (level *Level) HasClearExitPath(pos Position) bool {
	dirs := []Position{{0, -1}, {0, 1}, {-1, 0}, {1, 0}}
	limits := []int{MaxRegularZoneSizeY, MaxRegularZoneSizeY, MaxRegularZoneSizeX, MaxRegularZoneSizeX}

	for i, d := range dirs {
		clear := true
		for step := 1; step <= limits[i]; step++ {
			checkPos := Position{X: pos.X + d.X*step, Y: pos.Y + d.Y*step}
			if checkPos.X <= 0 || checkPos.X >= LevelSizeX-1 || checkPos.Y <= 0 || checkPos.Y >= LevelSizeY-1 || level.IsBlocked(checkPos) {
				clear = false
				break
			}
		}
		if clear {
			return true
		}
	}
	return false
}

func IsPositionInBounds(pos Position) bool {
	return pos.X >= 0 &&
		pos.X < LevelSizeX &&
		pos.Y >= 0 &&
		pos.Y < LevelSizeY
}

func GetSpawnRulesForLevel(playerLevel int) []SpawnRule {
	var validRules []SpawnRule
	for _, rule := range GlobalSpawnRules {
		if playerLevel >= rule.MinLevel && playerLevel <= rule.MaxLevel {
			rule.Count = rule.CalcCount(playerLevel)
			validRules = append(validRules, rule)
		}
	}
	return validRules
}
