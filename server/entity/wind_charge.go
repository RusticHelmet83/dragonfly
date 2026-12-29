package entity

import (
	"math"
	"time"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/particle"
	"github.com/df-mc/dragonfly/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	// windChargeBurstRadius is the explosion radius of a wind charge. Entities
	// within twice this radius are affected.
	windChargeBurstRadius = 1.2
	// windChargeBurstForce is the knockback multiplier of the burst. The power
	// falls off linearly to 0 at twice the radius.
	windChargeBurstForce = 1.22
)

// NewWindCharge creates a wind charge entity at a position with an owner
// entity.
func NewWindCharge(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	conf := windChargeConf
	conf.Owner = owner.H()
	modifyProjectile(&opts, &conf, owner, ProjectileWindCharge)
	return opts.New(WindChargeType, conf)
}

var windChargeConf = ProjectileBehaviourConfig{
	Gravity:     0,
	Drag:        0,
	Damage:      -1,
	Collidable:  true,
	Deflectable: true,
	Hit:         windChargeHit,
}

// WindChargeType is a world.EntityType implementation for wind charges.
var WindChargeType windChargeType

type windChargeType struct{}

func (windChargeType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: handle, data: data}
}

func (windChargeType) EncodeEntity() string { return "minecraft:wind_charge_projectile" }
func (windChargeType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.15625, -0.15, -0.15625, 0.15625, 0.1625, 0.15625)
}
func (windChargeType) DecodeNBT(_ map[string]any, data *world.EntityData) {
	data.Data = windChargeConf.New()
}
func (windChargeType) EncodeNBT(*world.EntityData) map[string]any { return nil }

// DeflectProjectile redirects a Deflectable projectile, such as a wind charge,
// that was attacked by the entity by. The projectile keeps its current speed but
// now flies in the direction dir (normally the look direction of by), and by
// becomes its new owner, like hitting a ghast's fireball back. It returns false
// and does nothing if e is not a Deflectable projectile that is still in flight.
func DeflectProjectile(e world.Entity, by world.Entity, dir mgl64.Vec3) bool {
	ent, ok := e.(*Ent)
	if !ok || ent.H().Closed() {
		return false
	}
	b, ok := ent.Behaviour().(*ProjectileBehaviour)
	if !ok || !b.conf.Deflectable || b.collided || b.close {
		return false
	}
	// Like Java's WindCharge, a charge can't be deflected during its first 5 ticks.
	if !b.deflected && ent.data.Age < 5*time.Second/20 {
		return false
	}
	speed := ent.Velocity().Len()
	if speed == 0 || dir.LenSqr() == 0 {
		return false
	}
	ent.SetVelocity(dir.Normalize().Mul(speed))
	b.conf.Owner = by.H()
	b.deflected = true
	// The deflected projectile may hit entities it already passed again, and its
	// new owner is ignored for the first few ticks so it cannot hit them.
	b.collidedEntities = nil
	ent.data.Age = 0
	return true
}

// windChargeHit is called when a wind charge hits a block or an entity.
func windChargeHit(e *Ent, tx *world.Tx, target trace.Result) {
	switch r := target.(type) {
	case trace.BlockResult:
		windChargeBurst(e, tx, blastOrigin(r), nil)
	case trace.EntityResult:
		other := r.Entity()
		if proj, ok := other.(*Ent); ok {
			if b, ok := proj.Behaviour().(*ProjectileBehaviour); ok && b.conf.Collidable {
				// A wind charge that hits another collidable projectile, such as
				// an ender pearl, cancels out: the other projectile lands
				// immediately (so a pearl teleports its owner) and no burst
				// happens.
				if !proj.H().Closed() {
					b.TriggerHit(proj, tx, target)
					_ = proj.Close()
				}
				return
			}
		}
		windChargeBurst(e, tx, r.Position(), other)
	}
}

// HandleWindChargeCollision should be called by the Hit function of any
// collidable projectile that is not a wind charge (such as a custom ender
// pearl) with the target it hit. If the target is a wind charge, the wind
// charge bursts at the point of collision and is consumed, and true is
// returned. The projectile itself should then still resolve its own hit, so an
// ender pearl still teleports its owner.
func HandleWindChargeCollision(tx *world.Tx, target trace.Result) bool {
	r, ok := target.(trace.EntityResult)
	if !ok || r.Entity().H().Type() != WindChargeType {
		return false
	}
	wind, ok := r.Entity().(*Ent)
	if !ok || wind.H().Closed() {
		return false
	}
	windChargeBurst(wind, tx, r.Position(), nil)
	_ = wind.Close()
	return true
}

// windChargeBurst performs the burst of the wind charge e at the impact point
// passed. The entity direct, if non-nil, is the entity that was hit directly
// and takes damage.
//
// This mirrors Java's ServerExplosion.hurtEntities with a radius of 1.2 and a
// knockback multiplier of 1.22: every entity within twice the radius of the
// impact (measured from its feet) is pushed from the impact towards its eye
// position with a power of (1 - dist) * exposure * 1.22, where dist is the
// distance divided by twice the radius and exposure is the fraction of its
// bounding box with a clear line to the impact. There is no additional upwards
// push and the owner gets no special treatment.
func windChargeBurst(e *Ent, tx *world.Tx, impact mgl64.Vec3, direct world.Entity) {
	tx.PlaySound(impact, sound.WindCharge{})
	tx.AddParticle(impact, particle.WindCharge{})

	var owner world.Entity
	if b, ok := e.Behaviour().(*ProjectileBehaviour); ok {
		owner, _ = b.Owner().Entity(tx)
	}

	if living, ok := direct.(Living); ok && !living.Dead() {
		// Like Java, the direct hit deals 1 damage and knocks the target back from the charge. The charge
		// itself is configured with no damage, so the regular projectile hit handling doesn't do this.
		if _, result := living.Hurt(1, ProjectileDamageSource{Projectile: e, Owner: owner}); result.Accepted() {
			force, height := 0.45, 0.3608
			if ProjectileKnockback != nil && owner != nil {
				if f, h, ok := ProjectileKnockback(owner, e); ok {
					force, height = f, h
				}
			}
			// The velocity of the charge is already zeroed when it hits, so the direction is from where it came.
			from := impact
			if b, ok := e.Behaviour().(*ProjectileBehaviour); ok {
				from = b.PreviousPosition()
			}
			if java, ok := direct.(interface{ JavaKnockBack(mgl64.Vec3) bool }); !ok || !java.JavaKnockBack(from) {
				living.KnockBack(from, force, height)
			}
		}
	}

	if _, living := direct.(Living); !living && direct != nil {
		// Java hurts whatever a wind charge hits, which sets off an end crystal.
		HurtEntity(direct, 1, ProjectileDamageSource{Projectile: e, Owner: owner})
	}

	windExplosion(tx, impact, windChargeBurstRadius, windChargeBurstForce, true)
}

// WindBurstExplosion performs the explosion of the Wind Burst enchantment of a mace at the centre passed, with
// the radius and knockback multiplier of the enchantment level. Like in Java Edition (ExplodeEffect), it deals no
// damage and affects every entity, including the attacker, the same way a wind charge burst does.
func WindBurstExplosion(tx *world.Tx, center mgl64.Vec3, radius, force float64) {
	tx.PlaySound(center, sound.WindCharge{})
	tx.AddParticle(center, particle.WindCharge{})
	windExplosion(tx, center, radius, force, false)
}

// windExplosion pushes all entities around the centre passed away from it. This mirrors Java's
// ServerExplosion.hurtEntities: every entity within twice the radius of the centre (measured from its feet) is
// pushed towards its eye position with a power of (1 - dist) * exposure * force. If windCharge is true, the
// explosion was caused by a wind charge, which negates fall damage above the burst for players.
func windExplosion(tx *world.Tx, impact mgl64.Vec3, radius, force float64, windCharge bool) {
	doubleRadius := radius * 2
	search := cube.Box(-doubleRadius-1, -doubleRadius-1, -doubleRadius-1, doubleRadius+1, doubleRadius+1, doubleRadius+1).Translate(impact)
	for other := range tx.EntitiesWithin(search) {
		if other.H().Type() == WindChargeType {
			continue
		}
		// Like in Java, every entity is pushed by the explosion, not only living ones: loose items, ender pearls,
		// arrows and other projectiles fly away too. Wind charges themselves ignore it.
		if living, ok := other.(Living); ok && living.Dead() {
			continue
		}
		// Java's wind charges leave dropped items where they are.
		if windCharge && other.H().Type() == ItemType {
			continue
		}
		if fs, ok := other.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
			continue
		}
		if g, ok := other.(interface{ GameMode() world.GameMode }); ok && !g.GameMode().HasCollision() {
			continue
		}
		// Creative players that are flying take no knockback.
		if f, ok := other.(interface{ Flying() bool }); ok && f.Flying() {
			if g, ok := other.(interface{ GameMode() world.GameMode }); ok && g.GameMode().CreativeInventory() {
				continue
			}
		}

		dist := other.Position().Sub(impact).Len() / doubleRadius
		if dist > 1 {
			continue
		}
		mover, ok := other.(interface {
			SetVelocity(mgl64.Vec3)
			Velocity() mgl64.Vec3
		})
		if !ok {
			continue
		}

		origin := other.Position()
		if eyed, ok := other.(interface{ EyeHeight() float64 }); ok {
			origin[1] += eyed.EyeHeight()
		} else {
			// Java uses the eye position of other entities too, which is 85% of their height by default.
			origin[1] += other.H().Type().BBox(other).Height() * 0.85
		}
		delta := origin.Sub(impact)
		if delta.LenSqr() == 0 {
			continue
		}
		direction := delta.Normalize()

		box := other.H().Type().BBox(other).Translate(other.Position())
		power := (1 - dist) * windChargeSeenPercent(tx, impact, box) * force
		// Blast Protection lowers the knockback of explosions, like Java's explosion_knockback_resistance.
		if res, ok := other.(interface{ ExplosionKnockbackResistance() float64 }); ok {
			power *= 1 - res.ExplosionKnockbackResistance()
		}
		knockback := direction.Mul(power)

		if windCharge {
			// Like Java's ServerPlayer.onExplosionHit, a wind charge explosion makes the fall damage of the player
			// negated above the height the player was at. The fall distance isn't touched.
			if neg, ok := other.(interface{ NegateFallDamageAbove(y float64) }); ok {
				neg.NegateFallDamageAbove(other.Position()[1])
			}
		} else if clr, ok := other.(interface{ ClearFallGrace() }); ok {
			// Any other explosion, such as Wind Burst, ends the grace period of the negation.
			clr.ClearFallGrace()
		}
		if impulse, ok := other.(interface{ AddImpulse(mgl64.Vec3) }); ok {
			// Players keep the motion they already have, like Java's pushFromExplosion.
			impulse.AddImpulse(knockback)
		} else {
			mover.SetVelocity(mover.Velocity().Add(knockback))
		}
	}
}

// windChargeSeenPercent is a port of Java's ServerExplosion.getSeenPercent. It
// returns the fraction of sample points in the box that have an unobstructed
// line to the centre of the burst.
func windChargeSeenPercent(tx *world.Tx, center mgl64.Vec3, box cube.BBox) float64 {
	size := box.Max().Sub(box.Min())
	xs, ys, zs := 1/(size[0]*2+1), 1/(size[1]*2+1), 1/(size[2]*2+1)
	xOffset := (1 - math.Floor(1/xs)*xs) / 2
	zOffset := (1 - math.Floor(1/zs)*zs) / 2

	var hits, count int
	for xx := 0.0; xx <= 1.0; xx += xs {
		for yy := 0.0; yy <= 1.0; yy += ys {
			for zz := 0.0; zz <= 1.0; zz += zs {
				from := mgl64.Vec3{
					box.Min()[0] + xx*size[0] + xOffset,
					box.Min()[1] + yy*size[1],
					box.Min()[2] + zz*size[2] + zOffset,
				}
				clear := true
				trace.TraverseBlocks(from, center, func(pos cube.Pos) bool {
					if _, ok := trace.BlockIntercept(pos, tx, tx.Block(pos), from, center); ok {
						clear = false
						return false
					}
					return true
				})
				if clear {
					hits++
				}
				count++
			}
		}
	}
	return float64(hits) / float64(count)
}

// blastOrigin returns the point a wind charge bursts at when it hits a block:
// the impact point pushed slightly out of the face that was hit.
func blastOrigin(r trace.BlockResult) mgl64.Vec3 {
	var normal mgl64.Vec3
	switch r.Face() {
	case cube.FaceDown:
		normal = mgl64.Vec3{0, -1, 0}
	case cube.FaceUp:
		normal = mgl64.Vec3{0, 1, 0}
	case cube.FaceNorth:
		normal = mgl64.Vec3{0, 0, -1}
	case cube.FaceSouth:
		normal = mgl64.Vec3{0, 0, 1}
	case cube.FaceWest:
		normal = mgl64.Vec3{-1, 0, 0}
	case cube.FaceEast:
		normal = mgl64.Vec3{1, 0, 0}
	}
	return r.Position().Add(normal.Mul(0.25))
}
