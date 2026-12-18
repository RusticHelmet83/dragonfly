package enchantment

import (
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
)

// Breach is an enchantment for maces that reduces the effectiveness of the
// armour of the entity that is attacked.
var Breach breach

type breach struct{}

// Name ...
func (breach) Name() string {
	return "Breach"
}

// MaxLevel ...
func (breach) MaxLevel() int {
	return 4
}

// Cost ...
func (breach) Cost(level int) (int, int) {
	minCost := 15 + (level-1)*9
	return minCost, minCost + 50
}

// Rarity ...
func (breach) Rarity() item.EnchantmentRarity {
	return item.EnchantmentRarityRare
}

// ArmourPenetration returns the fraction (0-1) of the effectiveness of the armour of
// the victim that is negated by an attack with the level of Breach passed. Like in
// Java Edition, every level multiplies the armour's damage reduction by a further
// 0.85 less: reduction * (1 - 0.15 * level), so armour that reduces damage by 50%
// only reduces it by 42.5% against Breach I.
func (breach) ArmourPenetration(level int) float64 {
	return min(0.15*float64(level), 1)
}

// CompatibleWithEnchantment ...
func (breach) CompatibleWithEnchantment(t item.EnchantmentType) bool {
	return t != Density
}

// CompatibleWithItem ...
func (breach) CompatibleWithItem(i world.Item) bool {
	_, ok := i.(item.Mace)
	return ok
}
