package player

import (
	"math"
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The expected values of these tests are the output of a harness that runs the method bodies of the decompiled
// Java Edition 26.3 (LivingEntity.knockback, Player.causeExtraKnockback, CombatRules), or cite the Java source.

func near(t *testing.T, name string, got, want mgl64.Vec3) {
	t.Helper()
	if got.Sub(want).Len() > 1e-5 {
		t.Errorf("%s: velocity %v, want %v", name, got, want)
	}
}

func close6(a, b float64) bool { return math.Abs(a-b) < 1e-5 }

// arena runs f in a world with a stone floor at y=0.
func arena(t *testing.T, java bool, f func(tx *world.Tx, spawn func(x, y, z float64) *Player)) {
	t.Helper()
	old := JavaCombat
	JavaCombat = func(*Player) bool { return java }
	defer func() { JavaCombat = old }()

	w := world.Config{Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	<-w.Do(func(tx *world.Tx) {
		for x := -6; x <= 6; x++ {
			for z := -6; z <= 6; z++ {
				tx.SetBlock(cube.Pos{x, 0, z}, block.Stone{}, nil)
			}
		}
		f(tx, func(x, y, z float64) *Player {
			p := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{x, y, z}}.New(Type, Config{Name: "p", Position: mgl64.Vec3{x, y, z}})).(*Player)
			p.onGround = y == 1
			return p
		})
	}).Done()
}

func TestJavaKnockbackFormula(t *testing.T) {
	south, ground := mgl64.Vec3{0, 0, 2}, mgl64.Vec3{0, -0.0784, 0}
	plain := JavaKnockback(ground, 0.4, 0.4, south, 0, true)
	near(t, "plain", plain, mgl64.Vec3{0, 0.3608, 0.4})
	near(t, "netherite", JavaKnockback(ground, 0.4, 0.4, south, 0.4, true), mgl64.Vec3{0, 0.2008, 0.24})
	air := JavaKnockback(mgl64.Vec3{0.1, 0.2, -0.3}, 0.4, 0.4, south, 0, false)
	near(t, "airborne", JavaKnockback(air, 0.5, 0.4, south, 0, false), mgl64.Vec3{0.025, 0.2, 0.625})
}

func TestStepJavaMotion(t *testing.T) {
	// A jump followed by five ticks in the air, then a walk off a ledge (harness lines "jump" and "walkoff").
	v := stepJavaMotion(mgl64.Vec3{0, -0.0784, 0}, false, true, 0.42, 0.6, mgl64.Vec3{})
	if !close6(v[1], 0.42) {
		t.Fatal("takeoff", v)
	}
	for _, want := range []float64{0.333200, 0.248136, 0.164773, 0.083078, 0.003016} {
		if v = stepJavaMotion(v, false, false, 0.1, 0.6, mgl64.Vec3{}); !close6(v[1], want) {
			t.Error("jump tick", v[1], want)
		}
	}
	v = mgl64.Vec3{0, -0.0784, 0}
	for i, want := range []float64{-0.155232, -0.230527, -0.304317} {
		if v = stepJavaMotion(v, false, i == 0, -0.1, 0.6, mgl64.Vec3{}); !close6(v[1], want) {
			t.Error("walk off tick", v[1], want)
		}
	}
}

// hit lets a new attacker at the origin of the test hit a new target 2 blocks south of them.
func hit(spawn func(x, y, z float64) *Player, prepare func(attacker, target *Player)) (*Player, *Player) {
	a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
	if prepare != nil {
		prepare(a, b)
	}
	a.AttackEntity(b)
	return a, b
}

func TestMeleeKnockback(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(a, b *Player)
		want    mgl64.Vec3
	}{
		"plain":  {nil, mgl64.Vec3{0, 0.3608, 0.4}},
		"sprint": {func(a, _ *Player) { a.StartSprinting() }, mgl64.Vec3{0, 0.4, 0.7}},
		// The extra knockback goes where the attacker looks, yaw 90 is towards -x.
		"sprint looking aside": {func(a, _ *Player) {
			a.data.Rot = cube.Rotation{90, 0}
			a.StartSprinting()
		}, mgl64.Vec3{-0.5, 0.4, 0.2}},
		"sprint with Knockback II": {func(a, _ *Player) {
			a.StartSprinting()
			a.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Knockback, 2)), item.Stack{})
		}, mgl64.Vec3{0, 0.4, 1.7}},
		"netherite": {func(_, b *Player) {
			tier := item.ArmourTierNetherite{}
			b.Armour().Set(item.NewStack(item.Helmet{Tier: tier}, 1), item.NewStack(item.Chestplate{Tier: tier}, 1),
				item.NewStack(item.Leggings{Tier: tier}, 1), item.NewStack(item.Boots{Tier: tier}, 1))
		}, mgl64.Vec3{0, 0.2008, 0.24}},
	} {
		arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			_, b := hit(spawn, c.prepare)
			near(t, name, b.data.Vel, c.want)
		})
	}
}

func TestAirborneTargetKeepsServerMotion(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 1, 0.5), spawn(0.5, 2, 2.5)
		b.java.motion = mgl64.Vec3{0, 0.2, 0}
		a.AttackEntity(b)
		near(t, "airborne", b.data.Vel, mgl64.Vec3{0, 0.2, 0.4})
		near(t, "melee knockback is not retained", b.java.motion, mgl64.Vec3{0, 0.2, 0})
	})
}

func TestOtherModesUnchanged(t *testing.T) {
	arena(t, false, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := hit(spawn, func(a, _ *Player) { a.StartSprinting() })
		near(t, "bedrock knockback", b.data.Vel, mgl64.Vec3{0, 0.3608, 0.45})
		if !a.SprintHitReady() {
			t.Error("a hit used up the sprint outside Java combat")
		}
	})
}

func TestWTap(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := hit(spawn, func(a, _ *Player) { a.StartSprinting(); a.SprintInput(1, false) })
		if a.SprintHitReady() || !a.Sprinting() {
			t.Error("a sprint hit must use up the sprint without stopping the movement")
			return
		}
		again := func() mgl64.Vec3 {
			recharge(a)
			b.immuneUntil, b.data.Vel = time.Time{}, mgl64.Vec3{}
			a.AttackEntity(b)
			return b.data.Vel
		}
		a.SprintInput(1, false)
		near(t, "held sprint", again(), mgl64.Vec3{0, 0.3608, 0.4})
		a.SprintInput(0, false)
		a.SprintInput(1, false)
		near(t, "after a W-tap", again(), mgl64.Vec3{0, 0.4, 0.7})
		a.SprintInput(1, true)
		near(t, "after pressing sprint", again(), mgl64.Vec3{0, 0.4, 0.7})
		a.StopSprinting()
		a.StartSprinting()
		near(t, "after stopping and starting", again(), mgl64.Vec3{0, 0.4, 0.7})
	})
}

func TestImmunityDifference(t *testing.T) {
	arena(t, true, func(tx *world.Tx, spawn func(x, y, z float64) *Player) {
		b := spawn(0.5, 1, 0.5)
		tier := item.ArmourTierNetherite{}
		prot := item.NewEnchantment(enchantment.Protection, 4)
		b.Armour().Set(item.NewStack(item.Helmet{Tier: tier}, 1).WithEnchantments(prot), item.NewStack(item.Chestplate{Tier: tier}, 1).WithEnchantments(prot),
			item.NewStack(item.Leggings{Tier: tier}, 1).WithEnchantments(prot), item.NewStack(item.Boots{Tier: tier}, 1).WithEnchantments(prot))
		src := entity.AttackDamageSource{}
		b.Hurt(30, src)
		if !close6(20-b.Health(), 4.752) {
			t.Error("first hit", 20-b.Health())
			return
		}
		until := b.immuneUntil
		if _, result := b.Hurt(30, src); result.Accepted() {
			t.Error("an equal hit inside the window was accepted")
		}
		if _, result := b.Hurt(60, src); !result.Accepted() {
			t.Error("a stronger hit inside the window was ignored")
			return
		}
		if !close6(20-b.Health(), 4.752+4.752) {
			t.Error("difference hit", 20-b.Health())
		}
		if b.immuneUntil != until {
			t.Error("a difference hit restarted the window")
		}
		b.data.Vel = mgl64.Vec3{}
		b.KnockBack(mgl64.Vec3{}, 1, 1)
		near(t, "no knockback for a difference hit", b.data.Vel, mgl64.Vec3{})
	})
}

func TestDifferenceHitGetsOnlyExtraKnockback(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
		b.Hurt(0.5, entity.AttackDamageSource{})
		a.AttackEntity(b)
		near(t, "plain", b.data.Vel, mgl64.Vec3{})
		b.Hurt(0.1, entity.AttackDamageSource{})
		b.java.lastRawDamage = 0
		recharge(a)
		a.StartSprinting()
		a.AttackEntity(b)
		// Harness "stab_extra_only" with a power of 0.5: half of -0.0784 plus 0.5 is capped at 0.4.
		// The player is sent nothing (Player.java:1141); only the server velocity keeps it.
		near(t, "sent to the client", b.data.Vel, mgl64.Vec3{})
		near(t, "sprinting", b.java.motion, mgl64.Vec3{0, 0.4, 0.5})
	})
}

// DeathProtection (DeathProtection.java:25-36) and LivingEntity.checkTotemDeathProtection.
func TestTotem(t *testing.T) {
	arena(t, false, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		p.SetHeldItems(item.NewStack(item.Totem{}, 1), item.NewStack(item.Totem{}, 1))
		p.AddEffect(effect.New(effect.Speed, 2, time.Minute))
		p.Hurt(100, entity.AttackDamageSource{})
		if p.Health() != 1 {
			t.Error("health", p.Health())
		}
		if _, ok := p.Effect(effect.Speed); ok {
			t.Error("effects were not cleared")
		}
		if e, ok := p.Effect(effect.Regeneration); !ok || e.Duration() != 45*time.Second || e.Level() != 2 {
			t.Error("regeneration", e)
		}
		if main, off := p.HeldItems(); !main.Empty() || off.Empty() {
			t.Error("the main hand totem goes first")
		}
	})
}

func TestSweep(t *testing.T) {
	for _, java := range []bool{true, false} {
		arena(t, java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, b, c := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5), spawn(1.5, 1, 2.5)
			a.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 5)), item.Stack{})
			a.AttackEntity(b)
			if !java {
				if c.Health() != 20 {
					t.Error("sweep outside Java combat")
				}
				return
			}
			// 1 damage plus Sharpness V (0.5*5+0.5), knocked back from the attacker and where they look.
			if c.Health() != 16 {
				t.Error("sweep damage", 20-c.Health())
			}
			dir := mgl64.Vec3{1, 0, 2}.Normalize().Mul(0.4)
			near(t, "sweep knockback", c.data.Vel, mgl64.Vec3{dir[0] / 2, 0.4, dir[2]/2 + 0.4})
		})
	}
}

func TestSpearJab(t *testing.T) {
	for _, java := range []bool{true, false} {
		arena(t, java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 3.5)
			spear := item.NewStack(item.Spear{Tier: item.ToolTierNetherite}, 1)
			a.SetHeldItems(spear, item.Stack{})
			a.StartSprinting()
			a.UseItemAsAttack()
			if a.HasCooldown(spear.Item()) == java {
				t.Error("cooldown in java mode:", java)
			}
			if java {
				// Harness "stab": the sprint adds nothing.
				near(t, "jab", b.data.Vel, mgl64.Vec3{0, 0.4, 0.6})
			}
		})
	}
}

func TestAttackerShieldCooldown(t *testing.T) {
	for _, java := range []bool{true, false} {
		arena(t, java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, _ := hit(spawn, nil)
			if a.HasCooldown(item.Shield{}) == java {
				t.Error("shield cooldown after attacking in java mode:", java)
			}
		})
	}
}

// Player.canCriticalAttack (Player.java): falling, not on the ground and not sprinting, where the sprint of a Java
// server is off after a sprint hit.
func TestCriticalAfterSprintHit(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a := spawn(0.5, 2, 0.5)
		a.fallDistance = 0.5
		a.StartSprinting()
		if a.javaCritical() {
			t.Error("critical while sprinting")
		}
		a.java.sprintUsed = true
		if !a.javaCritical() {
			t.Error("no critical after a sprint hit")
		}
	})
}

// MaceItem.hurtEnemy sends the attacker the velocity their server holds with y set to 0.01.
func TestSmashVelocity(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 4, 1.5), spawn(0.5, 1, 2.5)
		a.SetHeldItems(item.NewStack(item.Mace{}, 1), item.Stack{})
		a.fallDistance, a.data.Vel = 3, mgl64.Vec3{0.5, -1, 0.5}
		a.AttackEntity(b)
		near(t, "attacker", a.data.Vel, mgl64.Vec3{0, 0.01, 0})
	})
}

// ServerExplosion pushes players and the server keeps that velocity.
func TestExplosionImpulseRetained(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 2, 0.5)
		p.AddImpulse(mgl64.Vec3{1, 0.5, 0})
		near(t, "retained", p.java.motion, mgl64.Vec3{1, 0.5, 0})
	})
}

func TestTickTracksJumps(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		p.tickJavaMotion()
		for _, c := range []struct{ y, want float64 }{{1.42, 0.42}, {1.75, 0.3332}, {2.0, 0.248136}} {
			p.data.Pos[1] = c.y
			p.tickJavaMotion()
			if !close6(p.java.motion[1], c.want) {
				t.Errorf("at %v: %v, want %v", c.y, p.java.motion[1], c.want)
			}
		}
	})
}
