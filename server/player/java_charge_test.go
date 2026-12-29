package player

import (
	"math"
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The expected numbers of these tests are worked out from the formulas of Java 26.3: D = 20/speed,
// s = clamp((ticks+partial)/D, 0, 1) and a damage factor of 0.2+0.8*s*s.

// setCharge makes the attack charge of p that of ticks game ticks after a swing.
func setCharge(p *Player, ticks int64) {
	p.java.charging, p.java.chargeStart = true, p.shieldTick()-ticks
}

// recharge charges the attack of p fully.
func recharge(p *Player) { setCharge(p, 1000) }

// damageOf attacks b with a and returns the health b lost, out of 100.
func damageOf(a, b *Player) float64 {
	b.SetMaxHealth(100)
	b.addHealth(100 - b.Health())
	b.immuneUntil, b.java.lastRawDamage = b.immuneUntil.Add(-1<<40), 0
	a.AttackEntity(b)
	return 100 - b.Health()
}

func wantDamage(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-5 {
		t.Errorf("%s: %v damage, want %v", name, got, want)
	}
}

func TestJavaWeaponTable(t *testing.T) {
	// wood, gold, stone, copper, iron, diamond, netherite
	tiers := []item.ToolTier{item.ToolTierWood, item.ToolTierGold, item.ToolTierStone, item.ToolTierCopper,
		item.ToolTierIron, item.ToolTierDiamond, item.ToolTierNetherite}
	for name, c := range map[string]struct {
		new    func(item.ToolTier) world.Item
		damage [7]float64
		speed  [7]float64
	}{
		"sword": {func(t item.ToolTier) world.Item { return item.Sword{Tier: t} },
			[7]float64{4, 4, 5, 5, 6, 7, 8}, [7]float64{1.6, 1.6, 1.6, 1.6, 1.6, 1.6, 1.6}},
		"axe": {func(t item.ToolTier) world.Item { return item.Axe{Tier: t} },
			[7]float64{7, 7, 9, 9, 9, 9, 10}, [7]float64{0.8, 1, 0.8, 0.8, 0.9, 1, 1}},
		"pickaxe": {func(t item.ToolTier) world.Item { return item.Pickaxe{Tier: t} },
			[7]float64{2, 2, 3, 3, 4, 5, 6}, [7]float64{1.2, 1.2, 1.2, 1.2, 1.2, 1.2, 1.2}},
		"shovel": {func(t item.ToolTier) world.Item { return item.Shovel{Tier: t} },
			[7]float64{2.5, 2.5, 3.5, 3.5, 4.5, 5.5, 6.5}, [7]float64{1, 1, 1, 1, 1, 1, 1}},
		"hoe": {func(t item.ToolTier) world.Item { return item.Hoe{Tier: t} },
			[7]float64{1, 1, 1, 1, 1, 1, 1}, [7]float64{1, 1, 2, 2, 3, 4, 4}},
		"spear": {func(t item.ToolTier) world.Item { return item.Spear{Tier: t} },
			[7]float64{1, 1, 2, 2, 3, 4, 5}, [7]float64{1 / 0.65, 1 / 0.95, 1 / 0.75, 1 / 0.85, 1 / 0.95, 1 / 1.05, 1 / 1.15}},
	} {
		for i, tier := range tiers {
			s := item.NewStack(c.new(tier), 1)
			if got := javaAttackDamage(s); got != c.damage[i] {
				t.Errorf("%s %s: damage %v, want %v", tier.Name, name, got, c.damage[i])
			}
			if got := 4 + javaAttackSpeedModifier(s); math.Abs(got-c.speed[i]) > 1e-6 {
				t.Errorf("%s %s: speed %v, want %v", tier.Name, name, got, c.speed[i])
			}
		}
	}
	mace := item.NewStack(item.Mace{}, 1)
	if javaAttackDamage(mace) != 6 || math.Abs(4+javaAttackSpeedModifier(mace)-0.6) > 1e-6 {
		t.Error("mace")
	}
	for _, s := range []item.Stack{{}, item.NewStack(block.Stone{}, 1)} {
		if javaAttackDamage(s) != 1 || javaAttackSpeedModifier(s) != 0 {
			t.Error("other items", s)
		}
	}
}

// The ticks from which an attack is strong, deals full damage and shows a full HUD.
func TestJavaChargeTicks(t *testing.T) {
	spear := func(tier item.ToolTier) world.Item { return item.Spear{Tier: tier} }
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		from := func(f func() bool) int64 {
			for n := int64(0); n < 100; n++ {
				if setCharge(p, n); f() {
					return n
				}
			}
			return -1
		}
		for _, c := range []struct {
			held              world.Item
			strong, full, hud int64
		}{
			{nil, 5, 5, 5},
			{item.Hoe{Tier: item.ToolTierIron}, 6, 7, 7},
			{item.Hoe{Tier: item.ToolTierStone}, 9, 10, 10},
			{item.Sword{Tier: item.ToolTierDiamond}, 11, 13, 13},
			{item.Pickaxe{Tier: item.ToolTierDiamond}, 15, 17, 17},
			{item.Axe{Tier: item.ToolTierDiamond}, 18, 20, 20},
			{item.Axe{Tier: item.ToolTierIron}, 20, 22, 23},
			{item.Axe{Tier: item.ToolTierStone}, 23, 25, 26},
			{item.Mace{}, 30, 33, 34},
		} {
			var held item.Stack
			if c.held != nil {
				held = item.NewStack(c.held, 1)
			}
			p.SetHeldItems(held, item.Stack{})
			strong := from(p.AttackStrong)
			full := from(func() bool { return p.AttackCharge(0.5) == 1 })
			hud := from(func() bool { return p.AttackCharge(0) == 1 })
			if strong != c.strong || full != c.full || hud != c.hud {
				t.Errorf("%T: strong %v full %v hud %v, want %v %v %v", c.held, strong, full, hud, c.strong, c.full, c.hud)
			}
			setCharge(p, 0)
			if got := p.TicksToFullCharge(); int64(got) != c.full {
				t.Errorf("%T: %v ticks to full, want %v", c.held, got, c.full)
			}
		}
		for i, tier := range []item.ToolTier{item.ToolTierWood, item.ToolTierStone, item.ToolTierCopper, item.ToolTierIron,
			item.ToolTierGold, item.ToolTierDiamond, item.ToolTierNetherite} {
			p.SetHeldItems(item.NewStack(spear(tier), 1), item.Stack{})
			if want := []float64{13, 15, 17, 19, 19, 21, 23}[i]; math.Abs(p.AttackDelayTicks()-want) > 1e-4 {
				t.Errorf("%s spear: delay %v, want %v", tier.Name, p.AttackDelayTicks(), want)
			}
		}
		p.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), item.Stack{})
		p.AddEffect(effect.New(effect.Haste, 2, 1e12))
		if d := p.AttackDelayTicks(); math.Abs(d-20/(1.6*1.2)) > 1e-4 {
			t.Error("haste II delay", d)
		}
		p.RemoveEffect(effect.Haste)
		p.AddEffect(effect.New(effect.MiningFatigue, 1, 1e12))
		if d := p.AttackDelayTicks(); math.Abs(d-20/(1.6*0.9)) > 1e-4 {
			t.Error("mining fatigue delay", d)
		}
	})
}

func TestJavaChargedDamage(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
	sharp := sword.WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5))
	for _, c := range []struct {
		name  string
		held  item.Stack
		eff   []effect.Effect
		ticks int64
		crit  bool
		want  float64
	}{
		// s = 0.04, factor 0.20128
		{"spam", sword, nil, 0, false, 7 * 0.20128},
		// s = 0.52, factor 0.41632; Sharpness V is 3 and scales with s
		{"half", sword, nil, 6, false, 7 * 0.41632},
		{"half sharpness", sharp, nil, 6, false, 7*0.41632 + 3*0.52},
		{"half strength II", sword, []effect.Effect{effect.New(effect.Strength, 2, 1e12)}, 6, false, 13 * 0.41632},
		{"half weakness", sword, []effect.Effect{effect.New(effect.Weakness, 1, 1e12)}, 6, false, 3 * 0.41632},
		{"full strength II", sword, []effect.Effect{effect.New(effect.Strength, 2, 1e12)}, 13, false, 13},
		// s = 0.84 is below 0.9: no critical hit. s = 0.92 is above it.
		{"falling below 90%", sword, nil, 10, true, 7 * 0.76448},
		{"falling above 90%", sword, nil, 11, true, 7 * 0.87712 * 1.5},
		{"full critical sharpness", sharp, nil, 13, true, 7*1.5 + 3},
		{"weakness leaves nothing", item.Stack{}, []effect.Effect{effect.New(effect.Weakness, 1, 1e12)}, 13, false, 0},
	} {
		arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			y := 1.0
			if c.crit {
				y = 1.5
			}
			a, b := spawn(0.5, y, 0.5), spawn(0.5, 1, 2.5)
			a.SetHeldItems(c.held, item.Stack{})
			for _, e := range c.eff {
				a.AddEffect(e)
			}
			if c.crit {
				a.fallDistance = 1
			}
			setCharge(a, c.ticks)
			wantDamage(t, c.name, damageOf(a, b), c.want)
			if a.AttackCharge(0) != 0 {
				t.Error(c.name, "did not reset the charge")
			}
		})
	}
}

// A weak hit starts the immunity window, a charged one inside it deals the difference.
func TestJavaChargedHitAfterSpam(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
		a.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1), item.Stack{})
		setCharge(a, 0)
		a.AttackEntity(b)
		wantDamage(t, "weak", 20-b.Health(), 7*0.20128)
		held, _ := a.HeldItems()
		durability := held.Durability()
		a.AttackEntity(b)
		if held, _ = a.HeldItems(); held.Durability() != durability {
			t.Error("a rejected hit took durability")
		}
		recharge(a)
		a.AttackEntity(b)
		wantDamage(t, "charged", 20-b.Health(), 7)
	})
}

func TestJavaThresholds(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5))
	var particles []mgl64.Vec3
	JavaSweepParticle = func(_ *world.Tx, pos mgl64.Vec3) { particles = append(particles, pos) }
	defer func() { JavaSweepParticle = nil }()

	for _, c := range []struct {
		ticks  int64
		sprint bool
		sounds []string
		sweep  float64
		vel    mgl64.Vec3
	}{
		{10, false, []string{"entity.player.attack.weak"}, 0, mgl64.Vec3{0, 0.3608, 0.4}},
		{10, true, []string{"entity.player.attack.weak"}, 0, mgl64.Vec3{0, 0.3608, 0.4}},
		// (1 + 3) * 0.92
		{11, false, []string{"entity.player.attack.sweep"}, 3.68, mgl64.Vec3{0, 0.3608, 0.4}},
		{11, true, []string{"entity.player.attack.knockback", "entity.player.attack.strong"}, 0, mgl64.Vec3{0, 0.4, 0.7}},
	} {
		arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			particles = nil
			a, b, other := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5), spawn(1.5, 1, 2.5)
			a.SetHeldItems(sword, item.Stack{})
			if c.sprint {
				a.StartSprinting()
			}
			setCharge(a, c.ticks)
			got := captureSounds(func() { a.AttackEntity(b) })
			if !slices.Equal(got, c.sounds) {
				t.Errorf("%v sprint %v: sounds %v, want %v", c.ticks, c.sprint, got, c.sounds)
			}
			wantDamage(t, "sweep", 20-other.Health(), c.sweep)
			near(t, "knockback", b.data.Vel, c.vel)
			if c.sprint && a.SprintHitReady() != (c.ticks == 10) {
				t.Errorf("%v: sprint used up: %v", c.ticks, !a.SprintHitReady())
			}
			if (len(particles) == 1) != (c.sweep > 0) {
				t.Error("sweep particles", particles)
			} else if c.sweep > 0 && particles[0].Sub(mgl64.Vec3{0.5, 1.9, 1.5}).Len() > 1e-6 {
				t.Error("sweep particle position", particles[0])
			}
		})
	}
}

func TestJavaChargeResets(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
	arena(t, true, func(tx *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 5.5)
		if a.AttackCharge(0) != 1 {
			t.Error("a new player is not charged")
		}
		a.SetHeldItems(sword, item.Stack{})
		a.tickAttackCharge()
		reset := func(name string, want bool, f func()) {
			recharge(a)
			f()
			if got := a.AttackCharge(0) == 0; got != want {
				t.Errorf("%s: reset %v, want %v", name, got, want)
			}
		}
		reset("tick", false, a.tickAttackCharge)
		reset("swing at air", true, a.PunchAir)
		reset("out of reach", true, func() {
			b.data.Pos = mgl64.Vec3{0.5, 1, 40}
			a.AttackEntity(b)
		})
		reset("breaking", true, func() { a.StartBreaking(cube.Pos{0, 0, 0}, cube.FaceUp) })
		reset("mining", true, func() { a.ContinueBreaking(cube.FaceUp) })
		reset("mining a block that is gone", false, func() {
			floor := tx.Block(cube.Pos{0, 0, 0})
			tx.SetBlock(cube.Pos{0, 0, 0}, nil, nil)
			a.ContinueBreaking(cube.FaceUp)
			tx.SetBlock(cube.Pos{0, 0, 0}, floor, nil)
		})
		reset("mining out of reach", false, func() {
			pos := a.data.Pos
			a.data.Pos = mgl64.Vec3{0.5, 1, 40}
			a.ContinueBreaking(cube.FaceUp)
			a.data.Pos = pos
		})
		a.AbortBreaking()
		reset("same item type", false, func() {
			a.SetHeldItems(sword.WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 1)), item.Stack{})
			a.tickAttackCharge()
		})
		reset("other item", true, func() {
			a.SetHeldItems(item.NewStack(block.Stone{}, 8), item.Stack{})
			a.tickAttackCharge()
		})
		reset("placing", true, func() { a.UseItemOnBlock(cube.Pos{2, 0, 2}, cube.FaceUp, mgl64.Vec3{0.5, 1, 0.5}) })
		reset("pearl", true, func() {
			a.SetHeldItems(item.NewStack(item.EnderPearl{}, 4), item.Stack{})
			a.UseItem()
		})
		reset("eating", false, func() {
			a.SetHeldItems(item.NewStack(item.GoldenApple{}, 4), item.Stack{})
			a.UseItem()
			a.ReleaseItem()
		})
		reset("swing at air with a spear", false, func() {
			a.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1), item.Stack{})
			a.PunchAir()
		})
	})
}

func TestJavaSpearJabCharge(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 3.5)
		a.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierNetherite}, 1), item.Stack{})
		// D is 23: 17 ticks are one short of the 5 tick tolerance.
		setCharge(a, 17)
		if a.UseItemAsAttack() || b.Health() != 20 || a.attackTicker() != 17 {
			t.Error("early jab", 20-b.Health(), a.attackTicker())
		}
		setCharge(a, 18)
		a.UseItemAsAttack()
		// 5 damage, s = 18.5/23
		s := 18.5 / 23
		wantDamage(t, "jab", 20-b.Health(), 5*(0.2+0.8*s*s))
		if a.attackTicker() != 0 {
			t.Error("a jab did not reset the charge")
		}
	})
}

func TestJavaAttributeSwapCharge(t *testing.T) {
	old := AttributeSwapEnabled
	defer func() { AttributeSwapEnabled = old }()
	sword, mace := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1), item.NewStack(item.Mace{}, 1)
	for _, c := range []struct {
		name          string
		enabled, miss bool
		want          float64
	}{
		{"swap keeps the charge and damage of the sword", true, false, 7},
		// s = 0.5/33.33
		{"no swapping", false, false, 6 * (0.2 + 0.8*0.015*0.015)},
		{"a miss ends the swap", true, true, 6 * (0.2 + 0.8*0.015*0.015)},
	} {
		AttributeSwapEnabled = func(*Player) bool { return c.enabled }
		arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
			_ = a.inv.SetItem(0, sword)
			_ = a.inv.SetItem(1, mace)
			a.tickAttackCharge()
			recharge(a)
			_ = a.SetHeldSlot(1)
			a.tickAttackCharge()
			if c.miss {
				a.PunchAir()
			}
			wantDamage(t, c.name, damageOf(a, b), c.want)
		})
	}
}

// Players without Java combat have no cooldown, keep Bedrock damage, Strength and Sharpness, and the exported
// functions report a charged attack.
func TestNoCooldownOutsideJavaCombat(t *testing.T) {
	for _, c := range []struct {
		name string
		held world.Item
		want float64
	}{
		// Diamond sword 8, mace 7, netherite axe 9 (stack damage), times 1.6 for Strength II.
		{"sword", item.Sword{Tier: item.ToolTierDiamond}, 8 * 1.6},
		{"mace", item.Mace{}, 7 * 1.6},
		{"axe", item.Axe{Tier: item.ToolTierNetherite}, item.NewStack(item.Axe{Tier: item.ToolTierNetherite}, 1).AttackDamage() * 1.6},
	} {
		arena(t, false, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
			a.SetHeldItems(item.NewStack(c.held, 1), item.Stack{})
			a.AddEffect(effect.New(effect.Strength, 2, 1e12))
			setCharge(a, 0)
			for range 3 {
				a.tickAttackCharge()
				wantDamage(t, c.name, damageOf(a, b), c.want)
				a.PunchAir()
			}
			if a.AttackCharge(0) != 1 || !a.AttackStrong() || a.TicksToFullCharge() != 0 || a.AttackDelayTicks() != 0 {
				t.Error("charge outside Java combat")
			}
		})
	}
}
