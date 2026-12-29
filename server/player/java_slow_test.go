package player

import (
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Player.causeExtraKnockback: a hit with extra knockback multiplies the movement of the attacker by (0.6, 1, 0.6).
// Their client only does so for a sprint hit, as it does not know the Knockback enchantment.
func TestJavaAttackerSlowdown(t *testing.T) {
	moving, server := mgl64.Vec3{0.2, 0.1, -0.3}, mgl64.Vec3{0.5, -0.2, 0.5}
	slowed, slowedServer := mgl64.Vec3{0.12, 0.1, -0.18}, mgl64.Vec3{0.3, -0.2, 0.3}
	knockbackSword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Knockback, 1))

	for name, c := range map[string]struct {
		java        bool
		prepare     func(a, b *Player)
		vel, motion mgl64.Vec3
	}{
		"plain":                                {true, nil, moving, server},
		"sprint":                               {true, func(a, _ *Player) { a.StartSprinting() }, slowed, slowedServer},
		"knockback enchantment without sprint": {true, func(a, _ *Player) { a.SetHeldItems(knockbackSword, item.Stack{}) }, moving, slowedServer},
		"sprint with Knockback": {true, func(a, _ *Player) {
			a.SetHeldItems(knockbackSword, item.Stack{})
			a.StartSprinting()
		}, slowed, slowedServer},
		"not Java": {false, func(a, _ *Player) { a.StartSprinting() }, moving, server},
	} {
		arena(t, c.java, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
			a, _ := hit(spawn, func(a, b *Player) {
				a.data.Vel, a.java.motion = moving, server
				if c.prepare != nil {
					c.prepare(a, b)
				}
			})
			near(t, name+" velocity", a.data.Vel, c.vel)
			near(t, name+" server motion", a.java.motion, c.motion)
		})
	}
}

// The client of the attacker slows down for a sprint hit the target is immune to, as RemotePlayer.hurtClient of Java
// accepts every hit, but the server velocity does not. It happens once per press of the sprint key.
func TestJavaRejectedSprintHit(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := hit(spawn, func(a, b *Player) {
			a.data.Vel = mgl64.Vec3{0.2, 0.1, 0.2}
			a.java.motion = mgl64.Vec3{0.5, 0, 0.5}
			a.StartSprinting()
			b.immuneUntil, b.java.lastRawDamage = time.Now().Add(time.Second), 1000
		})
		recharge(a)
		a.AttackEntity(b)
		near(t, "velocity", a.data.Vel, mgl64.Vec3{0.12, 0.1, 0.12})
		near(t, "server motion", a.java.motion, mgl64.Vec3{0.5, 0, 0.5})
		recharge(a)
		a.AttackEntity(b)
		near(t, "clicking again", a.data.Vel, mgl64.Vec3{0.12, 0.1, 0.12})
		a.ArmSprintHit()
		recharge(a)
		a.AttackEntity(b)
		near(t, "sprint pressed again", a.data.Vel, mgl64.Vec3{0.072, 0.1, 0.072})
	})
}

// A sprint hit that lands slows the attacker once, however often its sprint is used.
func TestJavaAttackerSlowdownOnce(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := hit(spawn, func(a, _ *Player) {
			a.data.Vel = mgl64.Vec3{0.2, 0, 0.2}
			a.StartSprinting()
		})
		a.AttackEntity(b)
		near(t, "velocity", a.data.Vel, mgl64.Vec3{0.12, 0, 0.12})
	})
}

func TestBotThrowMotion(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		p := spawn(0.5, 1, 0.5)
		near(t, "default", p.ThrowMotion(), mgl64.Vec3{})
		p.SetThrowMotion(mgl64.Vec3{0.2, 0.3, 0.1})
		near(t, "set", p.ThrowMotion(), mgl64.Vec3{0.2, 0.3, 0.1})
		near(t, "standing", entity.InheritedMotion(p, entity.ProjectileEnderPearl), mgl64.Vec3{0.2, 0, 0.1})
		near(t, "fishing hook", entity.InheritedMotion(p, entity.ProjectileFishingHook), mgl64.Vec3{})
		p.onGround = false
		near(t, "airborne", entity.InheritedMotion(p, entity.ProjectileEnderPearl), mgl64.Vec3{0.2, 0.3, 0.1})
		near(t, "explosions use the velocity", p.ClientMotion(), mgl64.Vec3{})
		p.teleport(mgl64.Vec3{0.5, 1, 1.5})
		near(t, "teleported", p.ThrowMotion(), mgl64.Vec3{})
	})
}
