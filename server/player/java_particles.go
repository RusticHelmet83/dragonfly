package player

import (
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/world"
)

// The hit particles of Java Edition, for players with JavaCombat. A server that has its own for these sets the hooks:
// they then replace the particles of Bedrock.
var (
	// JavaCritParticle, if set, shows a critical hit on target.
	JavaCritParticle func(tx *world.Tx, target world.Entity)
	// JavaEnchantedHitParticle, if set, shows a hit on target that an enchantment added damage to.
	JavaEnchantedHitParticle func(tx *world.Tx, target world.Entity)
	// JavaDamageParticle, if set, shows the count of hearts Java throws out of target for the health a melee hit took
	// (Player.damageStatsAndHearts). Bedrock has nothing like it.
	JavaDamageParticle func(tx *world.Tx, target world.Entity, count int)
)

// critParticles shows the particles of a critical hit on target.
func (p *Player) critParticles(target world.Entity) {
	if JavaCritParticle != nil && javaCombat(p) {
		JavaCritParticle(p.tx, target)
		return
	}
	for _, v := range p.tx.Viewers(target.Position()) {
		v.ViewEntityAction(target, entity.CriticalHitAction{})
	}
}

// enchantedHitParticles shows the particles of an enchanted hit on target.
func (p *Player) enchantedHitParticles(target world.Entity) {
	if JavaEnchantedHitParticle != nil && javaCombat(p) {
		JavaEnchantedHitParticle(p.tx, target)
		return
	}
	for _, v := range p.tx.Viewers(target.Position()) {
		v.ViewEntityAction(target, entity.EnchantedHitAction{})
	}
}

// javaDamageParticles shows the hearts for the health target lost since it had before. Absorption does not count.
func (p *Player) javaDamageParticles(target entity.Living, before float64) {
	if JavaDamageParticle == nil || !javaCombat(p) {
		return
	}
	if lost := float32(before - target.Health()); lost > 2 {
		JavaDamageParticle(p.tx, target, int(float64(lost)*0.5))
	}
}
