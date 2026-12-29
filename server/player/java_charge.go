package player

import (
	"math"

	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// This file holds the attack cooldown and the weapon attributes of Java Edition 26.3, used by players with JavaCombat.
// The charge is computed in float32 like in Java, as ticks on a threshold would otherwise move by one.

const (
	// javaStrongCharge is the charge above which an attack is at full strength (Player.attack): only such an attack
	// can be a critical hit, sweep or give sprint knockback.
	javaStrongCharge float32 = 0.9
	// javaJabTolerance is the number of ticks early a Java server accepts a spear jab
	// (ServerGamePacketListenerImpl, Player.cannotAttackWithItem).
	javaJabTolerance = 5
)

// JavaSweepParticle, if set, is called once for every sweep attack of a player with JavaCombat with the position at
// which Java Edition shows its sweep particle (Player.doSweepAttack): one block in front of the attacker, at half
// their height.
var JavaSweepParticle func(tx *world.Tx, pos mgl64.Vec3)

// javaSweepParticle shows the sweep particle of the player.
func (p *Player) javaSweepParticle() {
	if JavaSweepParticle == nil {
		return
	}
	yaw := mgl64.DegToRad(p.Rotation().Yaw())
	height := p.H().Type().BBox(p).Height()
	JavaSweepParticle(p.tx, p.Position().Add(mgl64.Vec3{-math.Sin(yaw), height / 2, math.Cos(yaw)}))
}

// AttackDelayTicks returns the number of ticks an attack with the held item takes to charge fully, taking Haste and
// Mining Fatigue into account. It returns 0 for players without JavaCombat.
func (p *Player) AttackDelayTicks() float64 {
	if !javaCombat(p) {
		return 0
	}
	return float64(p.attackDelay())
}

// AttackCharge returns how far the attack of the player has charged, from 0 to 1, partial ticks from now. Java's HUD
// uses a partial of 0 and its damage one of 0.5. It returns 1 for players without JavaCombat.
func (p *Player) AttackCharge(partial float64) float64 {
	if !javaCombat(p) {
		return 1
	}
	return float64(chargeScale(p.attackTicker(), p.attackDelay(), float32(partial)))
}

// AttackStrong reports whether an attack made now would be at full strength, so that it could be a critical hit,
// sweep or give sprint knockback. It is true for players without JavaCombat.
func (p *Player) AttackStrong() bool {
	if !javaCombat(p) {
		return true
	}
	return chargeScale(p.attackTicker(), p.attackDelay(), 0.5) > javaStrongCharge
}

// TicksToFullCharge returns the number of ticks until an attack deals its full damage, 0 if it does already or if the
// player does not use JavaCombat.
func (p *Player) TicksToFullCharge() int {
	if !javaCombat(p) {
		return 0
	}
	full := int64(math.Ceil(float64(p.attackDelay()) - 0.5))
	return int(max(0, full-p.attackTicker()))
}

// ResetAttackCharge starts the attack charge over, as every swing does in Java Edition. The player calls it for its
// own swings: it only has to be called for a miss or a use of an item that is handled outside the player, such as by
// a bot that only calls SwingArm. It does nothing for players without JavaCombat.
func (p *Player) ResetAttackCharge() {
	if !javaCombat(p) {
		return
	}
	p.restartCharge()
	// A swing also ends a pending attribute swap.
	p.swapFrom = item.Stack{}
	p.java.swapDelay = 0
}

// restartCharge starts the attack charge over.
func (p *Player) restartCharge() {
	p.java.charging, p.java.chargeStart = true, p.shieldTick()
}

// attackTicker returns the number of ticks since the attack charge was last started over.
func (p *Player) attackTicker() int64 {
	if !p.java.charging {
		// A player that never swung is fully charged.
		return math.MaxInt32
	}
	return p.shieldTick() - p.java.chargeStart
}

// attackDelay is Player.getCurrentItemAttackStrengthDelay of Java for the held item.
func (p *Player) attackDelay() float32 {
	held, _ := p.HeldItems()
	speed := 4 + javaAttackSpeedModifier(held)
	// MobEffects: both effects multiply the total, by the float 0.1 per level.
	perLevel := float64(float32(0.1))
	if e, ok := p.Effect(effect.Haste); ok {
		speed *= 1 + perLevel*float64(e.Level())
	}
	if e, ok := p.Effect(effect.MiningFatigue); ok {
		speed *= 1 - perLevel*float64(e.Level())
	}
	speed = max(0, min(speed, 1024))
	return float32(1 / speed * 20)
}

// chargeScale is Player.getAttackStrengthScale of Java.
func chargeScale(ticker int64, delay, partial float32) float32 {
	return max(0, min((float32(ticker)+partial)/delay, 1))
}

// javaDamageFactor is Player.baseDamageScaleFactor of Java.
func javaDamageFactor(charge float32) float64 {
	return float64(float32(0.2) + float32(charge*charge)*float32(0.8))
}

// tickAttackCharge starts the charge over if the type of the item in the main hand changed since the last tick.
func (p *Player) tickAttackCharge() {
	if !javaCombat(p) {
		return
	}
	held, _ := p.HeldItems()
	if name := javaItemName(held); name != p.java.mainItem {
		p.java.mainItem = name
		p.restartCharge()
	}
}

// javaItemName returns the name of the item of the stack, or an empty string if it is empty.
func javaItemName(s item.Stack) string {
	if s.Empty() {
		return ""
	}
	name, _ := s.Item().EncodeItem()
	return name
}

// javaSwing is what an attack made now is computed from.
type javaSwing struct {
	// base is the item that gives the attack damage: the previous one for an attribute swap.
	base    item.Stack
	swapped bool
	ticker  int64
	delay   float32
}

// scale returns the charge of the swing for the damage.
func (s javaSwing) scale() float32 {
	return chargeScale(s.ticker, s.delay, 0.5)
}

// javaSwing returns the swing of an attack made now. An attribute swap, and a reach swap if reach is set, use the
// charge the player had when they switched, as AttributeSwapWindow is longer than the single tick of Java.
func (p *Player) javaSwing(reach bool) javaSwing {
	held, _ := p.HeldItems()
	s := javaSwing{base: held, ticker: p.attackTicker(), delay: p.attackDelay()}
	prev, swapped := p.peekAttributeSwap()
	if swapped {
		s.base, s.swapped = prev, true
	}
	// Switching between items of one type does not start the charge over, so the current charge stands for those.
	if p.java.swapDelay > 0 && (reach || swapped && javaItemName(prev) != javaItemName(held)) {
		s.ticker, s.delay = p.java.swapTicker, p.java.swapDelay
	}
	return s
}

// javaBaseDamage returns the ATTACK_DAMAGE attribute Java gives the player with weapon in hand: that of the item with
// Strength (+3 per level) and Weakness (-4 per level).
func (p *Player) javaBaseDamage(weapon item.Stack) float64 {
	dmg := javaAttackDamage(weapon)
	if e, ok := p.Effect(effect.Strength); ok {
		dmg += 3 * float64(e.Level())
	}
	if e, ok := p.Effect(effect.Weakness); ok {
		dmg -= 4 * float64(e.Level())
	}
	return max(dmg, 0)
}

// javaAttackDamage returns the attack damage of a player holding the stack in Java Edition (Items.java).
func javaAttackDamage(s item.Stack) float64 {
	// BaseAttackDamage of a tier is the material bonus of Java plus the 1 damage of a player.
	switch it := s.Item().(type) {
	case item.Sword:
		return 3 + it.Tier.BaseAttackDamage
	case item.Axe:
		switch it.Tier.Name {
		case "wooden", "golden":
			return 7
		case "netherite":
			return 10
		}
		return 9
	case item.Pickaxe:
		return 1 + it.Tier.BaseAttackDamage
	case item.Shovel:
		return 1.5 + it.Tier.BaseAttackDamage
	case item.Hoe:
		return 1
	case item.Spear:
		return it.Tier.BaseAttackDamage
	case item.Mace:
		return 6
	case item.Weapon:
		return it.AttackDamage()
	}
	return 1
}

// javaAttackSpeedModifier returns what the stack adds to the base attack speed of 4 in Java Edition. The modifiers
// are floats there, which is kept as it decides the tick on which some weapons are charged.
func javaAttackSpeedModifier(s item.Stack) float64 {
	var m float32
	switch it := s.Item().(type) {
	case item.Sword:
		m = -2.4
	case item.Pickaxe:
		m = -2.8
	case item.Shovel:
		m = -3
	case item.Mace:
		m = -3.4
	case item.Axe:
		switch it.Tier.Name {
		case "wooden", "stone", "copper":
			m = -3.2
		case "iron":
			m = -3.1
		default:
			m = -3
		}
	case item.Hoe:
		switch it.Tier.Name {
		case "wooden", "golden":
			m = -3
		case "stone", "copper":
			m = -2
		case "iron":
			m = -1
		}
	case item.Spear:
		// The attack speed of a spear is one over the duration of its jab (Item.Properties.spear).
		var duration float32
		switch it.Tier.Name {
		case "wooden":
			duration = 0.65
		case "stone":
			duration = 0.75
		case "copper":
			duration = 0.85
		case "iron", "golden":
			duration = 0.95
		case "diamond":
			duration = 1.05
		default:
			duration = 1.15
		}
		return float64(float32(1)/duration) - 4
	}
	return float64(m)
}
