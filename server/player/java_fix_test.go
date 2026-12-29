package player

import (
	"testing"

	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Player.hurtServer returns false for 0 damage, so no immunity window starts.
func TestZeroDamageStartsNoWindow(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		b := spawn(0.5, 1, 0.5)
		b.Hurt(0, entity.AttackDamageSource{})
		if insideImmunity(b) {
			t.Error("a hit of 0 damage started the immunity window")
		}
	})
}

// A totem in each hand: the hit that pops one still knocks back (LivingEntity.hurtServer).
func TestSecondTotemKnockback(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
		totem := item.NewStack(item.Totem{}, 1)
		b.SetHeldItems(totem, totem)
		b.addHealth(-19.5)
		a.AttackEntity(b)
		if b.data.Vel.Len() == 0 {
			t.Error("no knockback on the hit that popped a totem")
		}
	})
}

// A full explosion hit replaces the client's motion with the velocity of the server plus the push: an earlier melee
// knockback, which Java's server does not keep, is gone (ServerEntity.sendChanges after ServerExplosion).
func TestExplosionUsesServerMotion(t *testing.T) {
	arena(t, true, func(_ *world.Tx, spawn func(x, y, z float64) *Player) {
		b := spawn(0.5, 1, 0.5)
		b.data.Vel = mgl64.Vec3{3, 0, 0}
		b.Explode(testExplosion{pos: mgl64.Vec3{0.5, 1, -2.5}}, 0.2)
		if b.data.Vel[0] != 0 || b.data.Vel[2] <= 0 {
			t.Error("client motion was kept", b.data.Vel)
		}
	})
}

type testExplosion struct{ pos mgl64.Vec3 }

func (e testExplosion) Position() mgl64.Vec3 { return e.pos }
func (e testExplosion) Size() float64        { return 6 }
