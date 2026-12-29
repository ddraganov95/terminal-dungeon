package game

import (
	"fmt"
	"slices"
	"sync/atomic"
)

type Direction struct {
	X, Y int
}

// directions are the eight neighbours of a tile, clockwise from north.
var directions = []Direction{{0, -1}, {1, -1}, {1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}}

type Attack struct {
	Execute func(game *Game, attacker Attacker)
	Damage  Damage
	Direction
	Name          string
	RequiredLevel int
	Range         int
}
type Damage struct {
	EntityID string
	Type     int
	Value    int
}

const (
	ProjectileArrow = iota
	ProjectileSpell
	ProjectileOrb
)

type Projectile struct {
	OnUpdate func()
	OnRemove func()
	Entity
	Direction
	Speed
	Attack   Attack
	Attacker Attacker
	Kind     int
}

const (
	AttackBasic = iota
	AttackArrow
	AttackSpell
	AttackCone
	AttackOrb
)
const (
	BasicDamage = iota
	ArrowDamage
	SpellDamage
)

var GlobalAttacks []Attack

func InitAttacks() {
	GlobalAttacks = []Attack{
		AttackBasic: {
			Name:          "Basic",
			Range:         BasicAttackBaseRange,
			Execute:       meleeAttack,
			RequiredLevel: 1,
			Damage:        Damage{Value: BasicAttackBaseDamage, Type: BasicDamage},
		},
		AttackArrow: {
			Name:          "Arrow",
			Range:         ArrowAttackBaseRange,
			Execute:       rangedAttack(AttackArrow, ProjectileArrow),
			RequiredLevel: 3,
			Damage:        Damage{Value: ArrowAttackBaseDamage, Type: ArrowDamage},
		},
		AttackSpell: {
			Name:          "Spell",
			Range:         SpellAttackBaseRange,
			Execute:       rangedAttack(AttackSpell, ProjectileSpell),
			RequiredLevel: 15,
			Damage:        Damage{Value: SpellAttackBaseDamage, Type: SpellDamage},
		},
		AttackCone: {
			Name:          "Cone",
			Range:         ConeAttackRange,
			Execute:       coneAttack,
			RequiredLevel: 25,
			Damage:        Damage{Value: SpellAttackBaseDamage, Type: SpellDamage},
		},
		AttackOrb: {
			Name:          "Orb",
			Range:         SpellAttackBaseRange,
			Execute:       orbAttack,
			RequiredLevel: 35,
			Damage:        Damage{Value: SpellAttackBaseDamage, Type: SpellDamage},
		},
	}
}

// aim points a base attack in a direction, with the attacker's damage.
func aim(attacker Attacker, base Attack, dir Direction) Attack {
	base.Direction = dir
	base.Damage = CreateDamage(attacker, base.Damage.Type, base.Damage.Value)
	return base
}

func meleeAttack(game *Game, attacker Attacker) {
	dir := attacker.GetDirection()
	if target, exists := game.Level.GetAttackableAt(attacker.GetPosition().Step(dir)); exists {
		game.DealDamage(attacker, aim(attacker, GlobalAttacks[AttackBasic], dir), target)
	}
}

// coneAttack hits everyone in a cone in front of the attacker. It spreads row by
// row from the tile in front, so a wall also protects what is behind it.
func coneAttack(game *Game, attacker Attacker) {
	forward := attacker.GetDirection()
	attack := aim(attacker, GlobalAttacks[AttackCone], forward)
	left, right := Direction{X: forward.Y, Y: -forward.X}, Direction{X: -forward.Y, Y: forward.X}

	row := []Position{attacker.GetPosition().Step(forward)}
	for range attack.Range {
		var next []Position
		for _, pos := range row {
			if target, exists := game.Level.GetAttackableAt(pos); exists {
				game.DealDamage(attacker, attack, target)
			} else if game.Level.IsBlocked(pos) {
				continue
			}
			id := fmt.Sprintf("%s_cone_%d_%d", attacker.GetID(), pos.X, pos.Y)
			game.Level.AddEffect(CreateHitEffect(id, pos, 10))

			ahead := pos.Step(forward)
			for _, tile := range []Position{ahead.Step(left), ahead, ahead.Step(right)} {
				if !slices.Contains(next, tile) {
					next = append(next, tile)
				}
			}
		}
		row = next
	}
}

func rangedAttack(base, style int) func(game *Game, attacker Attacker) {
	return func(game *Game, attacker Attacker) {
		attack := aim(attacker, GlobalAttacks[base], attacker.GetDirection())
		game.Level.AddProjectile(CreateProjectile(attacker, attack, style))
	}
}

// orbAttack fires an orb that shoots arrows sideways while it flies, and in
// every direction when it ends.
func orbAttack(game *Game, attacker Attacker) {
	forward := attacker.GetDirection()
	orb := CreateProjectile(attacker, aim(attacker, GlobalAttacks[AttackOrb], forward), ProjectileOrb)
	shoot := func(dir Direction) {
		arrow := GlobalAttacks[AttackArrow]
		arrow.Damage = orb.Attack.Damage
		proj := CreateProjectile(attacker, aim(attacker, arrow, dir), ProjectileArrow)
		proj.SetPosition(orb.GetPosition())
		game.Level.AddProjectile(proj)
	}
	backward := Direction{X: -forward.X, Y: -forward.Y}
	sideways := slices.DeleteFunc(slices.Clone(directions), func(d Direction) bool { return d == forward || d == backward })

	ticks := 0
	orb.OnUpdate = func() {
		ticks++
		if ticks%10 == 0 {
			shoot(sideways[(ticks/10-1)%len(sideways)])
		}
	}
	orb.OnRemove = func() {
		for _, dir := range directions {
			shoot(dir)
		}
	}
	game.Level.AddProjectile(orb)
}

var projectileCounter uint64

func CreateProjectile(attacker Attacker, attack Attack, kind int) *Projectile {
	// Generate a unique projectile ID using the attacker's ID and counter
	idNum := atomic.AddUint64(&projectileCounter, 1)
	projID := fmt.Sprintf("%s_proj_%d", attacker.GetID(), idNum)

	return &Projectile{
		Entity:           CreateEntity(projID, attacker.GetPosition(), attacker.GetTeam()),
		Direction:        attack.Direction,
		Attack:           attack,
		Attacker:         attacker,
		MaxMovementSpeed: attacker.GetProjectileSpeed(),
		Kind:             kind,
	}
}
func (p *Projectile) GetSymbol() rune {
	switch p.Kind {
	case ProjectileSpell:
		return SymbolSpell
	case ProjectileOrb:
		return SymbolOrb
	}
	switch p.Direction {
	case Direction{0, -1}:
		return SymbolArrowUp
	case Direction{0, 1}:
		return SymbolArrowDown
	case Direction{1, 0}:
		return SymbolArrowRight
	case Direction{-1, -1}, Direction{1, 1}:
		return SymbolArrowFalling
	case Direction{1, -1}, Direction{-1, 1}:
		return SymbolArrowRising
	}
	return SymbolArrowLeft
}

func CreateDamage(attacker Attacker, ttype int, value int) Damage {
	return Damage{
		Type:     ttype,
		Value:    attacker.GetDamage(value),
		EntityID: attacker.GetID(),
	}
}
func (projectile *Projectile) Update(game *Game) {
	if projectile.OnUpdate != nil {
		projectile.OnUpdate()
	}
	if projectile.CurrentMovementSpeed > 0 {
		projectile.CurrentMovementSpeed--
		return
	}
	projectile.CurrentMovementSpeed = projectile.MaxMovementSpeed
	projectile.Attack.Range--
	if projectile.Attack.Range <= 0 {
		game.Level.RemoveProjectile(projectile)
		return
	}
	newPos := projectile.Position.Step(projectile.Direction)
	if projectile.Direction.X != 0 && projectile.Direction.Y != 0 {
		projectile.Attack.Range--
	}
	if !IsPositionInBounds(newPos) {
		game.Level.RemoveProjectile(projectile)
		return
	}

	if target, exists := game.Level.GetAttackableAt(newPos); exists {
		if game.DealDamage(projectile.Attacker, projectile.Attack, target) {
			game.Level.RemoveProjectile(projectile)
			return
		}
	} else if game.Level.IsBlocked(newPos) {
		game.Level.RemoveProjectile(projectile)
		return
	}
	game.Level.MoveEntity(projectile, newPos)
}
func (game *Game) DealDamage(attacker Attacker, attack Attack, target Attackable) bool {
	if attacker.GetTeam() == target.GetTeam() {
		return false
	}
	target.TakeDamage(attack.Damage, game)
	id := fmt.Sprintf("%s_effect", attack.Damage.EntityID)
	game.Level.AddEffect(CreateHitEffect(id, target.GetPosition(), 3))
	return true
}
