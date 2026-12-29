package entity

import (
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// explosionPush adds the knockback of an explosion to the velocity of e, like Java's ServerExplosion: away from the
// source towards the point of e at the height passed, with the power of the impact.
func explosionPush(e *Ent, src world.ExplosionSource, impact, height float64) {
	delta := e.Position().Add(mgl64.Vec3{0, height}).Sub(src.Position())
	if delta.LenSqr() == 0 || impact <= 0 {
		return
	}
	e.SetVelocity(e.Velocity().Add(delta.Normalize().Mul(impact)))
}
