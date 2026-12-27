package game

import (
	"cmp"
	"fmt"
	"math"
)

type Enemy struct {
	Entity
	Health
	Speed
	Direction
	LastDamageRecieved Damage
	VoiceLine          string
	DamageMultiplier   float64
	ExperienceVal      int
	Score              int
	ProjectileSpeed    int
	EquippedAttack     int
	AggroRange         int
	EnemyType          EnemyType
	Symbol             rune
}
type EnemyType uint8

const (
	EnemyGoblin EnemyType = iota + 1
	EnemyArcher
	EnemyImp
)

var EnemyBlueprints = map[EnemyType]Enemy{
	EnemyGoblin: {
		MaxHealth:        200,
		Symbol:           SymbolGoblin,
		Score:            5,
		ExperienceVal:    GoblinDefaultExperience,
		EquippedAttack:   AttackBasic,
		MaxMovementSpeed: EnemyDefaultMovementSpeed,
		MaxAttackSpeed:   EnemyDefaultAttackSpeed,
		ProjectileSpeed:  ProjectileDefaultTravelSpeed,
		DamageMultiplier: float64(EnemyDefaultDamageMultipier-70) / 100.0,
	},
	EnemyArcher: {
		MaxHealth:        50,
		Symbol:           SymbolArcher,
		Score:            7,
		ExperienceVal:    ArcherDefaultExperience,
		EquippedAttack:   AttackArrow,
		MaxMovementSpeed: EnemyDefaultMovementSpeed + 40,
		MaxAttackSpeed:   EnemyDefaultAttackSpeedRanged,
		ProjectileSpeed:  ProjectileDefaultTravelSpeed * 15,
		DamageMultiplier: float64(EnemyDefaultDamageMultipier-30) / 100.0,
		VoiceLine:        "STOP HITTING ME!!!!",
	},
	EnemyImp: {
		MaxHealth:        700,
		Symbol:           SymbolImp,
		Score:            15,
		ExperienceVal:    ImpDefaultExperience,
		EquippedAttack:   AttackSpell,
		MaxMovementSpeed: EnemyDefaultMovementSpeed + 20,
		MaxAttackSpeed:   EnemyDefaultAttackSpeedRanged,
		ProjectileSpeed:  ProjectileDefaultTravelSpeed * 10,
		DamageMultiplier: EnemyDefaultDamageMultipier,
	},
}

type PathNode struct {
	pos       Position
	firstStep Direction
}
type SpawnRule struct {
	CalcCount func(playerLevel int) int
	Count     int
	MinLevel  int
	MaxLevel  int
	EnemyType EnemyType
}

var GlobalSpawnRules = []SpawnRule{
	{
		EnemyType: EnemyGoblin,
		CalcCount: func(playerLevel int) int { return 1 + playerLevel/2 },
		MinLevel:  1,
		MaxLevel:  50,
	},
	{
		EnemyType: EnemyArcher,
		CalcCount: func(playerLevel int) int { return 1 + playerLevel/4 },
		MinLevel:  4,
		MaxLevel:  100,
	},
	{
		EnemyType: EnemyImp,
		CalcCount: func(playerLevel int) int { return 1 + playerLevel/10 },
		MinLevel:  8,
		MaxLevel:  100,
	},
}

func (enemy *Enemy) IsAlive() bool {
	return enemy.CurrentHealth > 0
}
func CreateEnemy(id string, pos Position, kind EnemyType) *Enemy {
	bp := EnemyBlueprints[kind]
	return &Enemy{
		ID:               id,
		Position:         pos,
		Blocker:          true,
		Team:             TeamEnemy,
		Health:           Health{CurrentHealth: bp.MaxHealth, MaxHealth: bp.MaxHealth},
		AggroRange:       EnemyDefaultAggroRange,
		EnemyType:        kind,
		Symbol:           bp.Symbol,
		Score:            bp.Score,
		EquippedAttack:   bp.EquippedAttack,
		DamageMultiplier: bp.DamageMultiplier,
		ProjectileSpeed:  bp.ProjectileSpeed,
		VoiceLine:        bp.VoiceLine,
		ExperienceVal:    bp.ExperienceVal,
		Speed: Speed{
			MaxMovementSpeed:     bp.MaxMovementSpeed,
			CurrentMovementSpeed: bp.MaxMovementSpeed,
			MaxAttackSpeed:       bp.MaxAttackSpeed,
			CurrentAttackSpeed:   bp.MaxAttackSpeed,
		},
	}
}
func (enemy *Enemy) Update(game *Game) {
	enemy.CheckDeath(game)

	player, playerExist := GetPlayerInRange(enemy.AggroRange, enemy, game)
	if !playerExist {
		return
	}
	enemy.Direction = Direction{
		X: cmp.Compare(player.Position.X, enemy.Position.X),
		Y: cmp.Compare(player.Position.Y, enemy.Position.Y),
	}

	attack := enemy.GetEquippedAttack()
	enemy.CurrentAttackSpeed--
	if enemy.CurrentAttackSpeed <= 0 {
		if _, inRange := GetPlayerInRange(attack.Range, enemy, game); inRange {
			attack.Execute(game, enemy)
			enemy.CurrentAttackSpeed = enemy.MaxAttackSpeed
			return
		}
	}

	enemy.CurrentMovementSpeed--
	if enemy.CurrentMovementSpeed > 0 {
		return
	}
	//If we are in range no need to try to move. Half the range to account for diagonal + don't actually need to be full max range all the time. Add 1 to account for basic attack
	if _, inRange := GetPlayerInRange(attack.Range/2+1, enemy, game); inRange {
		return
	}
	//Try to move normally. If it fails, try to side-step!
	if !game.Level.TryStep(enemy, enemy.Direction) {
		enemy.Direction = GetNextStepDirection(enemy.Position, player.Position, game)
		game.Level.TryStep(enemy, enemy.Direction)
	}
	//We may have moved into a projectile
	for _, entity := range game.Level.posEntities[enemy.Position] {
		if proj, ok := entity.(*Projectile); ok && game.DealDamage(proj.Attacker, proj.Attack, enemy) {
			game.Level.RemoveProjectile(proj)
			break
		}
	}
	enemy.CurrentMovementSpeed = enemy.MaxMovementSpeed
}
func (t EnemyType) String() string {
	switch t {
	case EnemyGoblin:
		return "Goblin"
	case EnemyArcher:
		return "Archer"
	case EnemyImp:
		return "Imp"
	default:
		return "unknown"
	}
}
func (enemy *Enemy) GetSymbol() rune {
	return enemy.Symbol
}

func (enemy *Enemy) TakeDamage(damage Damage, game *Game) {
	enemy.CurrentHealth -= damage.Value
	enemy.LastDamageRecieved = damage
	if player, ok := game.GetPlayerByID(damage.EntityID); ok {
		player.DamageDealt += damage.Value
	}
	if enemy.VoiceLine != "" {
		game.CreateLog("%s %s say: %s", LogInfo, enemy.GetID(), enemy.VoiceLine)
	}
	enemy.CheckDeath(game)
}
func (enemy *Enemy) GetDamageMultiplierPercent() int {
	return int(enemy.DamageMultiplier)
}
func (enemy *Enemy) GetProjectileSpeed() int {
	return enemy.ProjectileSpeed
}
func (enemy *Enemy) GetDirection() Direction {
	return enemy.Direction
}
func GetPlayerInRange(scanRange int, enemy *Enemy, game *Game) (*Player, bool) {
	enemyPos := enemy.GetPosition()

	var closestPlayer *Player
	minDist := math.MaxInt

	for _, player := range game.GetActivePlayers() {
		if !player.IsAlive() {
			continue
		}

		// Calculate absolute distance on both axes
		dx := abs(player.Position.X - enemyPos.X)
		dy := abs(player.Position.Y - enemyPos.Y)

		// Check if player is within the bounding scan range box
		if dx <= scanRange && dy <= scanRange {
			// Use squared Euclidean distance to compare true distance without floating-point math
			dist := dx*dx + dy*dy

			if dist < minDist {
				minDist = dist
				closestPlayer = player
			}
		}
	}

	return closestPlayer, closestPlayer != nil
}
func (enemy *Enemy) GetEquippedAttack() Attack {
	return GlobalAttacks[enemy.EquippedAttack]
}
func GetNextStepDirection(start Position, target Position, game *Game) Direction {
	// Straight steps first, so a path prefers them to diagonals.
	steps := []Direction{{0, -1}, {0, 1}, {-1, 0}, {1, 0}, {-1, -1}, {1, -1}, {-1, 1}, {1, 1}}

	queue := []PathNode{{pos: start}}
	visited := map[Position]bool{start: true}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr.pos == target {
			return curr.firstStep
		}
		for _, dir := range steps {
			nextPos := curr.pos.Step(dir)
			if !IsPositionInBounds(nextPos) || visited[nextPos] || nextPos != target && game.Level.IsBlocked(nextPos) {
				continue
			}
			firstStep := curr.firstStep
			if curr.pos == start {
				firstStep = dir
			}
			visited[nextPos] = true
			queue = append(queue, PathNode{pos: nextPos, firstStep: firstStep})
		}
	}
	return Direction{} // no path
}
func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
func (enemy *Enemy) CheckDeath(game *Game) {
	if !enemy.IsAlive() {
		if player, ok := game.GetPlayerByID(enemy.LastDamageRecieved.EntityID); ok {
			player.EnemiesKilled++
			player.AddScore(enemy.Score)
		}
		game.AchievementEngine.PublishEvent(AchievementEvent{
			PlayerIDs: game.GetActiveAndAlivePlayerID(),
			Key:       fmt.Sprintf("kill:%s", enemy.EnemyType),
			Amount:    1,
		})
		game.EnemiesKilled++
		for _, player := range game.GetActivePlayers() {
			player.GainXp(enemy.ExperienceVal)
		}
		game.Level.RemoveEnemy(enemy)
	}
}
