package game

type HitEffect struct {
	Entity
	timer int
}

func CreateHitEffect(id string, pos Position, timer int) *HitEffect {
	return &HitEffect{
		Entity: CreateEntity(id, pos, TeamEnvironment),
		timer:  timer,
	}
}
func (effect *HitEffect) GetSymbol() rune {
	return SymbolHitEffect
}
func (effect *HitEffect) Update(game *Game) {
	effect.timer--
	if effect.timer <= 0 {
		delete(game.Level.Effects, effect.GetID())
	}
}
func (level *Level) AddEffect(effect Effect) {
	level.Effects[effect.GetID()] = effect
}
