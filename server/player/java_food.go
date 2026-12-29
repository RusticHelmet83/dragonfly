package player

import (
	"math"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// This file holds the food, exhaustion and armour wear of Java Edition 26.3, used by players with JavaCombat.

// JavaRules reports whether the player plays by the rules of Java Edition, see JavaCombat.
func (p *Player) JavaRules() bool {
	return javaCombat(p)
}

// ResetHunger gives the player the food of a new player: a full food bar, 5 saturation and no exhaustion.
func (p *Player) ResetHunger() {
	p.hunger.Reset()
	p.java.foodTimer = 0
	p.sendFood()
}

// tickJavaFood is the healing and starving of FoodData.tick. Exhaustion is taken off by Exhaust.
func (p *Player) tickJavaFood() {
	p.hunger.mu.RLock()
	food, saturation := p.hunger.foodLevel, p.hunger.saturationLevel
	p.hunger.mu.RUnlock()

	hurt := p.Health() < p.MaxHealth()
	switch {
	case hurt && saturation > 0 && food >= 20:
		// Up to half a heart every half second, paid for with the saturation it is made of.
		if p.java.foodTimer++; p.java.foodTimer >= 10 {
			spent := math.Min(saturation, 6)
			p.javaRegenerate(spent/6, spent)
		}
	case hurt && food >= 18:
		if p.java.foodTimer++; p.java.foodTimer >= 80 {
			p.javaRegenerate(1, 6)
		}
	case food <= 0:
		if p.java.foodTimer++; p.java.foodTimer >= 80 {
			if p.Health() > javaStarvationLimit(p.tx.World().Difficulty()) {
				p.Hurt(1, StarvationDamageSource{})
			}
			p.java.foodTimer = 0
		}
	default:
		p.java.foodTimer = 0
	}
	if !p.hunger.canSprint() {
		p.StopSprinting()
	}
}

// javaRegenerate heals the player from their food and exhausts them, unless the healing is refused, which is Java's
// natural_health_regeneration gamerule being off.
func (p *Player) javaRegenerate(health, exhaustion float64) {
	p.java.foodTimer = 0
	if p.Heal(health, entity.FoodHealingSource{QuickRegeneration: true}) > 0 {
		p.Exhaust(exhaustion)
	}
}

// javaStarvationLimit is the health at which starvation stops.
func javaStarvationLimit(d world.Difficulty) float64 {
	switch d {
	case world.DifficultyHard:
		return 0
	case world.DifficultyEasy:
		return 10
	}
	return 1
}

// javaMoveExhaustion returns the exhaustion of moving by delta (ServerPlayer.checkMovementStatistics). Unlike in
// Bedrock Edition, sprinting only exhausts on the ground.
func (p *Player) javaMoveExhaustion(delta mgl64.Vec3) float64 {
	horizontal := math.Hypot(delta[0], delta[2])
	switch {
	case p.Swimming() || p.insideOfWater():
		return 0.01 * delta.Len()
	case p.javaInWater():
		return 0.01 * horizontal
	case p.OnGround() && p.Sprinting():
		return 0.1 * horizontal
	}
	return 0
}

// javaInWater reports whether the feet of the player are in water.
func (p *Player) javaInWater() bool {
	l, ok := p.tx.Liquid(cube.PosFromVec3(p.Position()))
	if !ok {
		return false
	}
	_, water := l.(block.Water)
	return water
}

// javaHurtCost wears down the armour and exhausts the player for a hit of raw damage before armour, of which left
// reaches their health (LivingEntity.doHurtEquipment and Player.actuallyHurt).
func (p *Player) javaHurtCost(raw, left float64, src world.DamageSource) {
	_, thorns := src.(enchantment.ThornsDamageSource)
	armoured := javaDamageSource(src).ReducedByArmour()
	if left > 0 && (armoured || thorns) {
		p.Exhaust(0.1)
	}
	if !armoured || raw <= 0 {
		return
	}
	points := int(math.Max(math.Floor(raw/4), 1))
	for slot, s := range p.Armour().Slots() {
		if _, elytra := s.Item().(item.Elytra); elytra {
			// Hits do not wear down an elytra in Java.
			continue
		}
		_ = p.Armour().Inventory().SetItem(slot, p.damageItem(s, points))
	}
}

// javaBypassSource is a damage source that Java does not reduce by armour, but does by Resistance and Protection.
type javaBypassSource struct{ world.DamageSource }

func (javaBypassSource) ReducedByArmour() bool     { return false }
func (javaBypassSource) ReducedByResistance() bool { return true }

// AffectedByEnchantment ...
func (s javaBypassSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	a, ok := s.DamageSource.(enchantment.AffectedDamageSource)
	return ok && a.AffectedByEnchantment(e)
}

// javaDamageSource returns src as the damage types of Java treat it: burning, drowning and suffocating go through
// armour but not through Resistance and Protection.
func javaDamageSource(src world.DamageSource) world.DamageSource {
	switch s := src.(type) {
	case block.FireDamageSource:
		if s.Burning {
			return javaBypassSource{src}
		}
	case entity.DrowningDamageSource, entity.SuffocationDamageSource:
		return javaBypassSource{src}
	}
	return src
}
