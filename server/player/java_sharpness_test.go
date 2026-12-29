package player

import (
	"testing"

	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
)

// A diamond sword stack does 8 here, one more than in Java, which this leaves alone. Sharpness V adds 3 in
// Java (data/enchantment/sharpness.json: 1 for the first level, 0.5 for each after it) and 6.25 on Bedrock. Java adds
// it after the critical multiplier of 1.5 (Player.attack), Bedrock before.
func TestJavaSharpness(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5))
	// A Java diamond sword does 7 (Items.java), one less than the stack.
	base := sword.AttackDamage()
	for _, c := range []struct {
		name       string
		java, crit bool
		want       float64
	}{
		{"java", true, false, base - 1 + 3},
		{"java critical", true, true, (base-1)*1.5 + 3},
		{"bedrock", false, false, base + 6.25},
		{"bedrock critical", false, true, (base + 6.25) * 1.5},
	} {
		arena(t, c.java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			y := 1.0
			if c.crit {
				y = 1.5
			}
			a, b := spawn(0.5, y, 0.5), spawn(0.5, 1, 2.5)
			a.SetHeldItems(sword, item.Stack{})
			if c.crit {
				a.fallDistance = 1
			}
			// Full diamond health would not fit a Bedrock critical.
			b.SetMaxHealth(40)
			b.Heal(20, nil)
			a.AttackEntity(b)
			if got := 40 - b.Health(); got < c.want-1e-9 || got > c.want+1e-9 {
				t.Errorf("%s: %v damage, want %v", c.name, got, c.want)
			}
		})
	}
}
