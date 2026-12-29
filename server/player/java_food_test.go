package player

import (
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The expected values of these tests are worked out from the formulas of the decompiled Java Edition 26.3:
// CombatRules, LivingEntity.doHurtEquipment, Player.actuallyHurt, FoodData.tick and
// ServerPlayer.checkMovementStatistics. The java=false cases hold what Dragonfly did before.

func wear(p *Player, tier item.ArmourTier, ench ...item.Enchantment) {
	p.Armour().Set(
		item.NewStack(item.Helmet{Tier: tier}, 1).WithEnchantments(ench...),
		item.NewStack(item.Chestplate{Tier: tier}, 1).WithEnchantments(ench...),
		item.NewStack(item.Leggings{Tier: tier}, 1).WithEnchantments(ench...),
		item.NewStack(item.Boots{Tier: tier}, 1).WithEnchantments(ench...),
	)
}

// lost returns the durability each armour piece has lost, helmet first.
func lost(p *Player) (l [4]int) {
	for i, s := range p.Armour().Slots() {
		l[i] = s.MaxDurability() - s.Durability()
	}
	return l
}

// onBoth runs f once without and once with the rules of Java.
func onBoth(t *testing.T, f func(t *testing.T, java bool, spawn func(x, y, z float64) *Player)) {
	for name, java := range map[string]bool{"classic": false, "java": true} {
		t.Run(name, func(t *testing.T) {
			arena(t, java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) { f(t, java, spawn) })
		})
	}
}

func pick[T any](java bool, j, classic T) T {
	if java {
		return j
	}
	return classic
}

func TestArmourReduction(t *testing.T) {
	onBoth(t, func(t *testing.T, _ bool, spawn func(x, y, z float64) *Player) {
		diamond, netherite := spawn(0.5, 1, 0.5), spawn(2.5, 1, 0.5)
		wear(diamond, item.ArmourTierDiamond{})
		wear(netherite, item.ArmourTierNetherite{})
		attack, blast := entity.AttackDamageSource{}, entity.ExplosionDamageSource{}

		check := func(name string, p *Player, dmg float64, src world.DamageSource, want float64) {
			if got := p.FinalDamageFrom(dmg, src); !close6(got, want) {
				t.Errorf("%s: %v damage, want %v", name, got, want)
			}
		}
		// Armour 20, toughness 8: 20 - 10/4 = 17.5 points, 70%.
		check("diamond", diamond, 10, attack, 3)
		// Toughness 12: 20 - 10/5 = 18 points, 72%.
		check("netherite", netherite, 10, attack, 2.8)
		// 20 - 100/5 is below the minimum of 20% of 20 points.
		check("netherite minimum", netherite, 100, blast, 84)

		wear(diamond, item.ArmourTierDiamond{}, item.NewEnchantment(enchantment.Protection, 4))
		wear(netherite, item.ArmourTierNetherite{}, item.NewEnchantment(enchantment.Protection, 4))
		// 16 protection points take off 64% of what armour leaves.
		check("diamond protection", diamond, 10, attack, 1.08)
		check("netherite protection", netherite, 10, attack, 1.008)
		netherite.AddEffect(effect.New(effect.Resistance, 1, time.Minute))
		check("netherite protection resistance", netherite, 57, blast, 57*(1-8.6/25)*0.36*0.8)

		netherite.RemoveEffect(effect.Resistance)
		wear(netherite, item.ArmourTierNetherite{}, item.NewEnchantment(enchantment.BlastProtection, 4))
		// 32 points of Blast Protection are capped at 20, which is 80%.
		check("blast protection", netherite, 57, blast, 57*(1-8.6/25)*0.2)
		check("blast protection against a sword", netherite, 10, attack, 2.8)
	})
}

func TestBreach(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		wear(p, item.ArmourTierNetherite{})
		src := entity.AttackDamageSource{ArmourPenetration: enchantment.Breach.ArmourPenetration(4), AdditivePenetration: java}
		// Java: 72% - 60% = 12%. Classic: 72% * 40% = 28.8%.
		if got, want := p.FinalDamageFrom(10, src), pick(java, 8.8, 7.12); !close6(got, want) {
			t.Errorf("breach IV: %v, want %v", got, want)
		}
	})
}

func TestBurningAndDrowning(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		wear(p, item.ArmourTierNetherite{}, item.NewEnchantment(enchantment.Protection, 4))
		for name, c := range map[string]struct {
			dmg           float64
			src           world.DamageSource
			java, classic float64
		}{
			"burning":  {1, block.FireDamageSource{Burning: true}, 0.36, (1 - 19.8/25) * 0.36},
			"in fire":  {1, block.FireDamageSource{}, (1 - 19.8/25) * 0.36, (1 - 19.8/25) * 0.36},
			"drowning": {2, entity.DrowningDamageSource{}, 0.72, 2},
		} {
			if got, want := p.FinalDamageFrom(c.dmg, c.src), pick(java, c.java, c.classic); !close6(got, want) {
				t.Errorf("%s: %v, want %v", name, got, want)
			}
		}
	})
}

func TestArmourWear(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		wear(p, item.ArmourTierNetherite{})
		p.Hurt(8, entity.AttackDamageSource{})
		// A stronger hit inside the immunity window: Java wears armour by the difference of 5, (int)5/4 = 1.
		p.Hurt(13, entity.AttackDamageSource{})
		if got, want := lost(p), pick(java, [4]int{3, 3, 3, 3}, [4]int{5, 5, 5, 5}); got != want {
			t.Errorf("lost %v, want %v", got, want)
		}
	})
}

func TestElytraWear(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.Hurt(8, entity.AttackDamageSource{})
		if got, want := lost(p)[1], pick(java, 0, 2); got != want {
			t.Errorf("elytra lost %v, want %v", got, want)
		}
	})
}

func TestTotemHitCosts(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		wear(p, item.ArmourTierDiamond{})
		p.SetHeldItems(item.NewStack(item.Totem{}, 1), item.Stack{})
		p.Hurt(100, entity.AttackDamageSource{})
		if got, want := lost(p)[0], pick(java, 25, 0); got != want {
			t.Errorf("helmet lost %v, want %v", got, want)
		}
		if got, want := p.hunger.exhaustionLevel, pick(java, 0.1, 0.0); !close6(got, want) {
			t.Errorf("exhaustion %v, want %v", got, want)
		}
	})
}

func TestAbsorbedHitExhaustion(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		p.SetAbsorption(16)
		p.Hurt(5, entity.AttackDamageSource{})
		if got, want := p.Absorption(), 11.0; !close6(got, want) || !close6(p.Health(), 20) {
			t.Errorf("absorption %v health %v", got, p.Health())
		}
		if got, want := p.hunger.exhaustionLevel, pick(java, 0.0, 0.1); !close6(got, want) {
			t.Errorf("exhaustion %v, want %v", got, want)
		}
	})
}

// food puts p at the food, saturation and health passed.
func food(p *Player, level int, saturation, health float64) {
	p.hunger.foodLevel, p.hunger.saturationLevel, p.hunger.foodTick = level, saturation, 1
	p.addHealth(health - p.Health())
}

func tickFood(p *Player, n int) {
	for range n {
		p.tickFood()
	}
}

func TestSaturatedRegeneration(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		food(p, 20, 5, 10)
		tickFood(p, 9)
		if java && !close6(p.Health(), 10) {
			t.Fatalf("healed before 10 ticks: %v", p.Health())
		}
		tickFood(p, 1)
		// Java spends min(saturation, 6) for a sixth of it in health. Classic heals a point on its first tick.
		if got, want := p.Health(), pick(java, 10+5.0/6, 11); !close6(got, want) {
			t.Errorf("after 10 ticks: health %v, want %v", got, want)
		}
		tickFood(p, 10)
		if got, want := p.Health(), pick(java, 10+5.0/6+4.0/6, 12); !close6(got, want) {
			t.Errorf("after 20 ticks: health %v, want %v", got, want)
		}
		if got, want := p.hunger.saturationLevel, pick(java, 3.0, 2.0); !close6(got, want) {
			t.Errorf("saturation %v, want %v", got, want)
		}
	})
}

func TestSlowRegeneration(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		food(p, 18, 0, 10)
		tickFood(p, 79)
		if !close6(p.Health(), 10) {
			t.Fatalf("healed before 80 ticks: %v", p.Health())
		}
		tickFood(p, 1)
		if !close6(p.Health(), 11) || p.Food() != 17 || !close6(p.hunger.exhaustionLevel, 2) {
			t.Errorf("health %v, food %v, exhaustion %v", p.Health(), p.Food(), p.hunger.exhaustionLevel)
		}
		tickFood(p, 200)
		if !close6(p.Health(), 11) {
			t.Errorf("healed below 18 food: %v", p.Health())
		}
	})
}

type noRegen struct{ NopHandler }

func (noRegen) HandleHeal(ctx *Context, _ *float64, _ world.HealingSource) { ctx.Cancel() }

func TestRefusedRegenerationCostsNothing(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		p.Handle(noRegen{})
		food(p, 20, 5, 10)
		tickFood(p, 200)
		if !close6(p.Health(), 10) || !close6(p.hunger.saturationLevel, 5) || p.hunger.exhaustionLevel != 0 {
			t.Errorf("health %v, saturation %v, exhaustion %v", p.Health(), p.hunger.saturationLevel, p.hunger.exhaustionLevel)
		}
	})
}

func TestStarvation(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		p.tx.World().SetDifficulty(world.DifficultyNormal)
		food(p, 0, 0, 3)
		// Each starve starts an immunity window of half a second, which the ticks here are too quick for.
		for range 3 {
			tickFood(p, 80)
			p.immuneUntil = time.Time{}
		}
		// Java starves on Normal down to 1 health, Dragonfly to 2.
		if got, want := p.Health(), pick(java, 1.0, 2.0); !close6(got, want) {
			t.Errorf("health %v, want %v", got, want)
		}
	})
}

func TestSprintExhaustion(t *testing.T) {
	for name, y := range map[string]float64{"ground": 1, "air": 5} {
		t.Run(name, func(t *testing.T) {
			onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
				p := spawn(0.5, y, 0.5)
				p.StartSprinting()
				p.Move(mgl64.Vec3{1, 0, 0}, 0, 0)
				want := 0.1
				if java && y > 1 {
					want = 0
				}
				if got := p.hunger.exhaustionLevel; !close6(got, want) {
					t.Errorf("exhaustion %v, want %v", got, want)
				}
			})
		})
	}
}

func TestFoodValues(t *testing.T) {
	onBoth(t, func(t *testing.T, java bool, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		food(p, 10, 0, 20)
		item.Beef{Cooked: true}.Consume(p.tx, p)
		if p.Food() != 18 || !close6(p.hunger.saturationLevel, 12.8) {
			t.Errorf("steak: food %v, saturation %v", p.Food(), p.hunger.saturationLevel)
		}
		item.GoldenApple{}.Consume(p.tx, p)
		if e, ok := p.Effect(effect.Regeneration); !ok || e.Level() != 2 || e.Duration() != 5*time.Second {
			t.Errorf("golden apple: %v %v", e.Level(), e.Duration())
		}
		if p.Food() != 20 || !close6(p.hunger.saturationLevel, 20) || p.Absorption() != 4 {
			t.Errorf("golden apple: food %v, saturation %v, absorption %v", p.Food(), p.hunger.saturationLevel, p.Absorption())
		}
		p.RemoveEffect(effect.Regeneration)
		item.EnchantedApple{}.Consume(p.tx, p)
		if e, _ := p.Effect(effect.Regeneration); e.Duration() != pick(java, 20*time.Second, 30*time.Second) {
			t.Errorf("enchanted apple: regeneration %v", e.Duration())
		}
		if p.Absorption() != 16 {
			t.Errorf("enchanted apple: absorption %v", p.Absorption())
		}
	})
}

func TestResetHunger(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		food(p, 3, 1, 20)
		p.Exhaust(3)
		p.ResetHunger()
		if p.Food() != 20 || p.hunger.saturationLevel != 5 || p.hunger.exhaustionLevel != 0 {
			t.Errorf("food %v, saturation %v, exhaustion %v", p.Food(), p.hunger.saturationLevel, p.hunger.exhaustionLevel)
		}
	})
}
