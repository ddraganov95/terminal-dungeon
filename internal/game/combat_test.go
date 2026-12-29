package game

import (
	"fmt"
	"testing"
)

func TestDealDamageIgnoresSameTeam(t *testing.T) {
	g := newTestGame(t)
	a := addPlayerAt(t, g, "a", Position{X: 5, Y: 5})
	b := addPlayerAt(t, g, "b", Position{X: 6, Y: 5})
	if g.DealDamage(a, GlobalAttacks[AttackBasic], b) {
		t.Fatalf("friendly fire returned true")
	}
	if b.CurrentHealth != b.MaxHealth {
		t.Fatalf("friendly fire dealt damage")
	}
}

// updateProjectiles runs the projectiles until all of them are gone.
func updateProjectiles(g *Game) {
	for len(g.Level.Projectiles) > 0 {
		for _, proj := range g.Level.Projectiles {
			proj.Update(g)
		}
	}
}

// The numbers are what the player loses, after their damage reduction. They are
// written out on purpose, so a balance change has to change them here too.
func TestEnemyDamageToPlayer(t *testing.T) {
	for kind, want := range map[EnemyType]int{EnemyGoblin: 15, EnemyArcher: 5, EnemyImp: 10} {
		t.Run(kind.String(), func(t *testing.T) {
			g := newTestGame(t)
			p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
			e := addEnemyAt(g, "e", kind, Position{X: 6, Y: 5})
			e.CurrentAttackSpeed = 1 // ready to attack on this update

			e.Update(g)
			updateProjectiles(g)

			if got := p.MaxHealth - p.CurrentHealth; got != want {
				t.Errorf("player lost %d health, want %d", got, want)
			}
			if p.DamageTaken != want {
				t.Errorf("DamageTaken=%d want %d", p.DamageTaken, want)
			}
			if e.CurrentAttackSpeed != e.MaxAttackSpeed {
				t.Errorf("attack cooldown not reset")
			}
		})
	}
}

func TestPlayerDamageToEnemy(t *testing.T) {
	for attack, want := range map[int]int{
		AttackBasic: 90,
		AttackArrow: 30,
		AttackSpell: 60,
		AttackCone:  60,
		AttackOrb:   60 + 180, // the orb, then one of the arrows it bursts into
	} {
		t.Run(GlobalAttacks[attack].Name, func(t *testing.T) {
			g := newTestGame(t)
			p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
			p.Direction = Direction{X: 1}
			e := addEnemyAt(g, "e", EnemyGoblin, Position{X: 6, Y: 5})
			e.CurrentHealth = 1000

			GlobalAttacks[attack].Execute(g, p)
			updateProjectiles(g)

			if got := 1000 - e.CurrentHealth; got != want {
				t.Errorf("enemy lost %d health, want %d", got, want)
			}
		})
	}
}

func TestConeHitsGroupButNotBehindWalls(t *testing.T) {
	g := newTestGame(t)
	p := addPlayerAt(t, g, "alice", Position{X: 10, Y: 10})
	p.Direction = Direction{X: 1}
	friend := addPlayerAt(t, g, "bob", Position{X: 12, Y: 10})
	addWallAt(g, Position{X: 12, Y: 11})
	addWallAt(g, Position{X: 13, Y: 11})
	addWallAt(g, Position{X: 13, Y: 12})

	enemies := map[Position]bool{ // position -> hit
		{X: 11, Y: 10}: true,
		{X: 13, Y: 10}: true,  // behind the friend
		{X: 14, Y: 10}: true,  // behind another enemy
		{X: 14, Y: 7}:  true,  // far corner
		{X: 14, Y: 13}: false, // the other far corner, behind the walls
		{X: 15, Y: 10}: false, // too far
		{X: 11, Y: 9}:  false, // beside the first tile
		{X: 9, Y: 10}:  false, // behind the player
	}
	for pos := range enemies {
		addEnemyAt(g, fmt.Sprintf("%d_%d", pos.X, pos.Y), EnemyGoblin, pos)
	}

	GlobalAttacks[AttackCone].Execute(g, p)

	for _, e := range g.Level.Enemies {
		if hit := e.CurrentHealth < e.MaxHealth; hit != enemies[e.GetPosition()] {
			t.Errorf("enemy at %v: hit=%v, want %v", e.GetPosition(), hit, !hit)
		}
	}
	if friend.CurrentHealth != friend.MaxHealth {
		t.Errorf("the cone hurt a teammate")
	}
}

func TestPlayerDeath(t *testing.T) {
	g := newTestGame(t)
	p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
	p.CurrentHealth = 1
	p.TakeDamage(Damage{EntityID: "Goblin 1", Value: 100}, g)

	if p.IsAlive() {
		t.Fatalf("player should be dead")
	}
	if p.CurrentHealth != 0 {
		t.Errorf("health should clamp to 0, got %d", p.CurrentHealth)
	}
	if p.KilledBy != "Goblin 1" {
		t.Errorf("KilledBy=%q", p.KilledBy)
	}
	if g.PlayerDeaths != 1 {
		t.Errorf("PlayerDeaths=%d want 1", g.PlayerDeaths)
	}
	if _, ok := g.Level.Entities["alice"]; ok {
		t.Errorf("dead player still on the level")
	}
}

func TestEnemyKillCreditsPlayerAndRemovesEnemy(t *testing.T) {
	g := newTestGame(t)
	p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
	e := addEnemyAt(g, "g", EnemyGoblin, Position{X: 6, Y: 5})
	e.CurrentHealth = 1

	e.TakeDamage(Damage{EntityID: "alice", Value: 50}, g)

	if g.EnemiesKilled != 1 || p.EnemiesKilled != 1 {
		t.Fatalf("kills: game=%d player=%d, want 1/1", g.EnemiesKilled, p.EnemiesKilled)
	}
	if p.Score != e.Score {
		t.Errorf("score=%d want %d", p.Score, e.Score)
	}
	if p.XPGained != e.ExperienceVal {
		t.Errorf("xp=%d want %d", p.XPGained, e.ExperienceVal)
	}
	if len(g.Level.Enemies) != 0 {
		t.Errorf("enemy still in Level.Enemies")
	}
	if _, ok := g.Level.Entities["g"]; ok {
		t.Errorf("enemy still in Entities")
	}
	entityConsistent(t, g.Level)
}

func TestXpIsSharedWithAllActivePlayers(t *testing.T) {
	g := newTestGame(t)
	a := addPlayerAt(t, g, "a", Position{X: 5, Y: 5})
	b := addPlayerAt(t, g, "b", Position{X: 15, Y: 15})
	e := addEnemyAt(g, "g", EnemyGoblin, Position{X: 6, Y: 5})
	e.CurrentHealth = 1
	e.TakeDamage(Damage{EntityID: "a", Value: 50}, g)
	if a.XPGained != e.ExperienceVal || b.XPGained != e.ExperienceVal {
		t.Fatalf("xp not shared: a=%d b=%d", a.XPGained, b.XPGained)
	}
	if b.EnemiesKilled != 0 {
		t.Errorf("kill credited to non-killer")
	}
}

func newArrow(p *Player, dir Direction, rng int) *Projectile {
	atk := GlobalAttacks[AttackArrow]
	atk.Direction = dir
	atk.Range = rng
	atk.Damage = CreateDamage(p, atk.Damage.Type, atk.Damage.Value)
	return CreateProjectile(p, atk, ProjectileArrow)
}

func TestProjectileTravelsAndExpires(t *testing.T) {
	g := newTestGame(t)
	p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
	proj := newArrow(p, Direction{X: 1, Y: 0}, 3)
	g.Level.AddProjectile(proj)

	proj.Update(g) // moves immediately (speed counter starts at 0)
	if proj.GetPosition() != (Position{X: 6, Y: 5}) {
		t.Fatalf("first update: %v", proj.GetPosition())
	}
	// Waits MaxMovementSpeed ticks before the next move.
	for i := 0; i < proj.MaxMovementSpeed; i++ {
		proj.Update(g)
	}
	if proj.GetPosition() != (Position{X: 6, Y: 5}) {
		t.Fatalf("moved during cooldown: %v", proj.GetPosition())
	}
	proj.Update(g)
	if proj.GetPosition() != (Position{X: 7, Y: 5}) {
		t.Fatalf("second move: %v", proj.GetPosition())
	}
	for i := 0; i <= proj.MaxMovementSpeed; i++ {
		proj.Update(g)
	}
	if len(g.Level.Projectiles) != 0 {
		t.Fatalf("projectile should expire after its range")
	}
	if _, ok := g.Level.Entities[proj.GetID()]; ok {
		t.Fatalf("expired projectile still in Entities")
	}
	entityConsistent(t, g.Level)
}

func TestProjectileHitsEnemyAndWall(t *testing.T) {
	g := newTestGame(t)
	p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
	e := addEnemyAt(g, "g", EnemyGoblin, Position{X: 6, Y: 5})
	hit := newArrow(p, Direction{X: 1, Y: 0}, 10)
	g.Level.AddProjectile(hit)
	hit.Update(g)
	if e.CurrentHealth == e.MaxHealth {
		t.Fatalf("arrow did not damage enemy")
	}
	if len(g.Level.Projectiles) != 0 {
		t.Fatalf("arrow not removed after hit")
	}

	wallArrow := newArrow(p, Direction{X: -1, Y: 0}, 10)
	addWallAt(g, Position{X: 4, Y: 5})
	g.Level.AddProjectile(wallArrow)
	wallArrow.Update(g)
	if len(g.Level.Projectiles) != 0 {
		t.Fatalf("arrow not removed after hitting a wall")
	}
	entityConsistent(t, g.Level)
}

// UpdateGame ranges over Level.Projectiles while Projectile.Update removes
// entries from that same slice. Removing element i shifts the backing array,
// so the next projectile is skipped and the last one is updated twice.
func TestUpdateGameUpdatesEveryProjectileOnce(t *testing.T) {
	g := newTestGame(t)
	p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 20})
	a := newArrow(p, Direction{X: 1, Y: 0}, 1) // expires on its first update
	a.SetPosition(Position{X: 10, Y: 10})
	b := newArrow(p, Direction{X: 1, Y: 0}, 20)
	b.SetPosition(Position{X: 10, Y: 12})
	c := newArrow(p, Direction{X: 1, Y: 0}, 20)
	c.SetPosition(Position{X: 10, Y: 14})
	g.Level.AddProjectile(a)
	g.Level.AddProjectile(b)
	g.Level.AddProjectile(c)

	g.UpdateGame()

	if b.GetPosition().X != 11 {
		t.Errorf("projectile b was skipped: at %v", b.GetPosition())
	}
	if c.GetPosition().X != 11 || c.CurrentMovementSpeed != c.MaxMovementSpeed {
		t.Errorf("projectile c updated more than once: at %v speed %d", c.GetPosition(), c.CurrentMovementSpeed)
	}
}

// A dead enemy removed during UpdateGame's loop over Level.Enemies must not
// make its neighbours skip or double-update in that same tick.
func TestUpdateGameUpdatesEveryEnemyOnce(t *testing.T) {
	g := newTestGame(t)
	addPlayerAt(t, g, "alice", Position{X: 5, Y: 20})
	dead := addEnemyAt(g, "dead", EnemyGoblin, Position{X: 6, Y: 20})
	b := addEnemyAt(g, "b", EnemyGoblin, Position{X: 7, Y: 20})
	c := addEnemyAt(g, "c", EnemyGoblin, Position{X: 8, Y: 20})
	dead.CurrentHealth = 0
	// High attack cooldown so no enemy attacks; the only change we measure is
	// the one LowerAttackSpeed(1) per update.
	b.CurrentAttackSpeed = 100
	c.CurrentAttackSpeed = 100

	g.UpdateGame()

	if b.CurrentAttackSpeed != 99 {
		t.Errorf("enemy b was skipped: attack cooldown %d want 99", b.CurrentAttackSpeed)
	}
	if c.CurrentAttackSpeed != 99 {
		t.Errorf("enemy c updated more than once: attack cooldown %d want 99", c.CurrentAttackSpeed)
	}
}

func TestGetNextStepDirectionAroundWall(t *testing.T) {
	g := newTestGame(t)
	// Wall directly between start and target, open above and below.
	addWallAt(g, Position{X: 6, Y: 5})
	dir := GetNextStepDirection(Position{X: 5, Y: 5}, Position{X: 8, Y: 5}, g)
	if dir == (Direction{}) {
		t.Fatalf("no path found around a single wall")
	}
	if dir == (Direction{X: 1, Y: 0}) {
		t.Fatalf("path goes straight into the wall")
	}
	if dir.X != 1 {
		t.Errorf("expected a diagonal step towards the target, got %v", dir)
	}

	if d := GetNextStepDirection(Position{X: 5, Y: 5}, Position{X: 5, Y: 5}, g); d != (Direction{}) {
		t.Errorf("same start/target should return zero direction, got %v", d)
	}

	// Fully boxed in: no path.
	for _, pos := range []Position{{19, 19}, {20, 19}, {21, 19}, {19, 20}, {21, 20}, {19, 21}, {20, 21}, {21, 21}} {
		addWallAt(g, pos)
	}
	if d := GetNextStepDirection(Position{X: 20, Y: 20}, Position{X: 30, Y: 30}, g); d != (Direction{}) {
		t.Errorf("boxed in should return zero direction, got %v", d)
	}
}

func TestEnemyChasesPlayerInAggroRange(t *testing.T) {
	g := newTestGame(t)
	addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
	e := addEnemyAt(g, "g", EnemyGoblin, Position{X: 15, Y: 5})
	e.CurrentMovementSpeed = 1
	e.Update(g)
	if e.GetPosition() != (Position{X: 14, Y: 5}) {
		t.Fatalf("enemy should step towards the player, at %v", e.GetPosition())
	}

	far := addEnemyAt(g, "far", EnemyGoblin, Position{X: 5, Y: 5 + EnemyDefaultAggroRange + 5})
	far.CurrentMovementSpeed = 1
	start := far.GetPosition()
	far.Update(g)
	if far.GetPosition() != start {
		t.Errorf("enemy outside aggro range moved")
	}
}

// Diagonal steps use up twice the range, so a ranged enemy has to stop close
// enough for a diagonal shot to arrive.
func TestRangedEnemyHitsStandingPlayerDiagonally(t *testing.T) {
	for _, kind := range []EnemyType{EnemyArcher, EnemyImp} {
		t.Run(kind.String(), func(t *testing.T) {
			g := newTestGame(t)
			p := addPlayerAt(t, g, "alice", Position{X: 5, Y: 5})
			e := addEnemyAt(g, "e", kind, Position{X: 25, Y: 25})
			for range 2000 {
				g.UpdateGame()
				if p.DamageTaken > 0 {
					return
				}
			}
			t.Errorf("no hit in 2000 ticks, enemy stopped at %v", e.GetPosition())
		})
	}
}

func TestHitEffectExpires(t *testing.T) {
	g := newTestGame(t)
	eff := CreateHitEffect("fx", Position{X: 3, Y: 3}, 2)
	g.Level.AddEffect(eff)
	eff.Update(g)
	if _, ok := g.Level.Effects["fx"]; !ok {
		t.Fatalf("effect removed too early")
	}
	eff.Update(g)
	if _, ok := g.Level.Effects["fx"]; ok {
		t.Fatalf("effect not removed after its timer")
	}
}
