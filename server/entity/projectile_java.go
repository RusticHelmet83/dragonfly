package entity

import (
	"time"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/item/inventory"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The rules of Java Edition 26.3 used by projectiles with ProjectileBehaviourConfig.Java set.

// javaHitMargin is ProjectileUtil.computeMargin for a projectile of the age passed (the age before the current tick,
// Java counts the current one).
func javaHitMargin(age time.Duration) float64 {
	ticks := float64(age/(time.Second/20)) + 1
	return max(0, min(0.3, (ticks-2)/20))
}

// javaCritBonus is the damage a critical arrow adds to damage (AbstractArrow.onHitEntity).
func javaCritBonus(damage int, intN func(int) int) int {
	return intN(damage/2 + 2)
}

// javaPunch returns what Punch adds to the force and height passed to KnockBack. Java pushes the victim
// level*0.6*(1-resistance) along the arrow and 0.1 up (AbstractArrow.doKnockback). KnockBack applies the resistance
// to both, so it is taken out of the height again.
func javaPunch(level int, resistance float64) (force, height float64) {
	if resistance >= 1 {
		return 0, 0
	}
	return float64(level) * 0.6, 0.1 / (1 - resistance)
}

// javaKnockBacker is a victim that keeps the velocity a Java server would hold for it, see player.JavaCombat.
type javaKnockBacker interface {
	JavaProjectileKnockBack(src, push mgl64.Vec3) bool
}

// javaPunchPush is the velocity Punch adds to the victim of an arrow flying at vel (AbstractArrow.doKnockback).
func javaPunchPush(level int, vel mgl64.Vec3, resistance float64) mgl64.Vec3 {
	dir := mgl64.Vec3{vel[0], 0, vel[2]}
	strength := float64(level) * 0.6 * max(0, 1-resistance)
	if strength <= 0 || dir.LenSqr() == 0 {
		return mgl64.Vec3{}
	}
	push := dir.Normalize().Mul(strength)
	push[1] = 0.1
	return push
}

// javaServerGravity is the vertical velocity Java's server holds for a player standing still.
const javaServerGravity = -0.0784

// JavaHurtKnockback returns the force and height to pass to KnockBack for the knockback of 0.4 Java applies when
// something is hurt (LivingEntity.knockback): min(0.4, vy/2+0.4) up on the ground, the vertical motion is kept in the
// air. The momentum of the victim is not carried over, as KnockBack replaces it.
func JavaHurtKnockback(victim world.Entity) (force, height float64) {
	resistance := knockBackResistance(victim)
	if resistance >= 1 {
		return 0.4, 0
	}
	scale, onGround := 1-resistance, true
	if g, ok := victim.(interface{ OnGround() bool }); ok {
		onGround = g.OnGround()
	}
	if onGround {
		return 0.4, min(0.4, javaServerGravity/2+0.4*scale) / scale
	}
	vy := javaServerGravity
	if m, ok := victim.(interface{ ThrowMotion() mgl64.Vec3 }); ok {
		vy = m.ThrowMotion().Y()
	}
	return 0.4, vy / scale
}

// knockBackResistance returns the knockback resistance of the armour of the entity passed, if it wears any.
func knockBackResistance(e world.Entity) float64 {
	if a, ok := e.(interface{ Armour() *inventory.Armour }); ok {
		return a.Armour().KnockBackResistance()
	}
	return 0
}

// checkLeftOwner is Projectile.checkLeftOwner of Java: the owner can be hit once the box of the projectile, stretched
// by its velocity and grown by 1, no longer touches them.
func (lt *ProjectileBehaviour) checkLeftOwner(e *Ent, tx *world.Tx) {
	if lt.leftOwner {
		return
	}
	if lt.conf.Owner == nil {
		lt.leftOwner = true
		return
	}
	owner, ok := lt.conf.Owner.Entity(tx)
	if !ok {
		lt.leftOwner = true
		return
	}
	box := e.H().Type().BBox(e).Translate(e.Position())
	lt.leftOwner = outsideOwnerRange(box, e.Velocity(), owner.H().Type().BBox(owner).Translate(owner.Position()))
}

// outsideOwnerRange is Projectile.isOutsideOwnerCollisionRange of Java.
func outsideOwnerRange(box cube.BBox, vel mgl64.Vec3, owner cube.BBox) bool {
	return !box.Extend(vel).Grow(1).IntersectsWith(owner)
}
