package player

import (
	"testing"

	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
)

func TestJavaHitParticles(t *testing.T) {
	var crits, enchanted, hearts int
	oldCrit, oldMagic, oldHearts := JavaCritParticle, JavaEnchantedHitParticle, JavaDamageParticle
	defer func() { JavaCritParticle, JavaEnchantedHitParticle, JavaDamageParticle = oldCrit, oldMagic, oldHearts }()
	JavaCritParticle = func(*world.Tx, world.Entity) { crits++ }
	JavaEnchantedHitParticle = func(*world.Tx, world.Entity) { enchanted++ }
	JavaDamageParticle = func(_ *world.Tx, _ world.Entity, count int) { hearts += count }

	for _, java := range []bool{true, false} {
		crits, enchanted, hearts = 0, 0, 0
		arena(t, java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
			a.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierNetherite}, 1).
				WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5)), item.Stack{})
			recharge(a)
			// 8 of the sword and 3 of Sharpness V: 11 health, 5 hearts.
			damageOf(a, b)
		})
		wantCrits, wantEnchanted, wantHearts := 0, 0, 0
		if java {
			wantEnchanted, wantHearts = 1, 5
		}
		if crits != wantCrits || enchanted != wantEnchanted || hearts != wantHearts {
			t.Errorf("java %v: %v crits, %v enchanted hits, %v hearts", java, crits, enchanted, hearts)
		}
	}
}
