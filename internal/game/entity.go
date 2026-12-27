package game

import "slices"

type Team uint8

const (
	TeamEnvironment Team = iota
	TeamPlayer
	TeamEnemy
)

type Entity struct {
	ID       string
	Position Position
	Team     Team
	Blocker  bool
}
type Position struct {
	X, Y int
}

func (pos Position) Step(dir Direction) Position {
	return Position{X: pos.X + dir.X, Y: pos.Y + dir.Y}
}

func (entity *Entity) GetID() string {
	return entity.ID
}
func (entity *Entity) GetPosition() Position {
	return entity.Position
}
func (entity *Entity) SetPosition(pos Position) {
	entity.Position = pos
}
func (entity *Entity) GetTeam() Team {
	return entity.Team
}
func (entity *Entity) IsBlocking() bool {
	return entity.Blocker
}
func CreateEntity(id string, pos Position, team Team) Entity {
	return Entity{
		ID:       id,
		Position: pos,
		Team:     team,
	}
}
func (level *Level) AddEntity(object GameObject) {
	level.Entities[object.GetID()] = object
	level.posEntities[object.GetPosition()] = append(level.posEntities[object.GetPosition()], object)
}
func (level *Level) RemoveEntity(object GameObject) {
	delete(level.Entities, object.GetID())
	level.leaveTile(object)
}

func (level *Level) leaveTile(object GameObject) {
	pos := object.GetPosition()
	objects := level.posEntities[pos]
	for i, entity := range objects {
		if entity.GetID() == object.GetID() {
			objects = append(objects[:i], objects[i+1:]...)
			level.posEntities[pos] = objects
			break
		}
	}
	if len(objects) == 0 {
		delete(level.posEntities, pos)
	}
}
func (level *Level) AddProjectile(projectile *Projectile) {
	level.AddEntity(projectile)
	level.Projectiles = append(level.Projectiles, projectile)
}

func (game *Game) AddEnemy(enemy *Enemy) {
	game.Level.AddEntity(enemy)
	game.Level.Enemies = append(game.Level.Enemies, enemy)
	game.EnemiesSpawned++
}

func (level *Level) RemoveProjectile(projectile *Projectile) {
	if projectile.OnRemove != nil {
		projectile.OnRemove()
	}
	level.RemoveEntity(projectile)
	level.Projectiles = without(level.Projectiles, projectile)
}

// without returns a new slice: removing in place would change the array that
// UpdateGame is ranging over.
func without[T comparable](slice []T, target T) []T {
	return slices.DeleteFunc(slices.Clone(slice), func(v T) bool { return v == target })
}
func (level *Level) RemoveEnemy(enemy *Enemy) {
	level.RemoveEntity(enemy)
	level.Enemies = without(level.Enemies, enemy)
}

func (level *Level) MoveEntity(object GameObject, newPos Position) {
	level.leaveTile(object)
	object.SetPosition(newPos)
	level.posEntities[newPos] = append(level.posEntities[newPos], object)
}

// TryStep moves the object one tile, unless the tile is blocked or outside the
// level. It reports whether the object moved.
func (level *Level) TryStep(object GameObject, dir Direction) bool {
	pos := object.GetPosition().Step(dir)
	if !IsPositionInBounds(pos) || level.IsBlocked(pos) {
		return false
	}
	level.MoveEntity(object, pos)
	return true
}
