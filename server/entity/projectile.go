package entity

import (
	"iter"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/potion"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// ProjectileTick, if set, is called on every in-flight tick of any projectile.
// It is called with the projectile Ent, current world.Tx, and the owner EntityHandle (which may be nil).
var ProjectileTick func(e *Ent, tx *world.Tx, owner *world.EntityHandle)

// ProjectileModifier, if set, is called when a projectile is created (see PrepareProjectile).
// It is called It receives the owner of the projectile and the entity type name
// ("minecraft:arrow", "minecraft:snowball", "minecraft:egg") and returns values
// applied to the projectile's launch velocity, gravity and drag.
// For arrows, speed is a multiplier applied to launch velocity (1.0 = default).
// For snowballs and eggs, speed is the exact launch velocity (1.5 = default).
// Gravity and drag are set absolutely.
// If ok is false, the projectile is left untouched.
var ProjectileModifier func(owner world.Entity, entityType string) (speed, gravity, drag float64, ok bool)

// ProjectileKnockback, if set, is called when a projectile with a damage of 0
// or more (arrows, snowballs, eggs...) hurts a living entity. It receives the
// owner of the projectile and the projectile itself, and returns the horizontal
// and vertical knockback that replaces the default 0.45 and 0.3608. The
// knockback addends of the projectile (such as Punch) are still added on top.
// If ok is false, the default knockback is used.
var ProjectileKnockback func(owner world.Entity, projectile *Ent) (force, height float64, ok bool)

// modifyProjectile applies the tuning, ProjectileModifier and the motion of the owner to the spawn options and
// config of a projectile that is about to be created, see PrepareProjectile.
func modifyProjectile(opts *world.EntitySpawnOpts, conf *ProjectileBehaviourConfig, owner world.Entity, entityType string) {
	PrepareProjectile(opts, conf, owner, entityType)
}

// IsProjectile reports whether an entity has a ProjectileBehaviour.
func IsProjectile(e world.Entity) bool {
	ent, ok := e.(*Ent)
	if !ok {
		return false
	}
	if _, ok := ent.Behaviour().(*ProjectileBehaviour); ok {
		return true
	}
	if p, ok := ent.Behaviour().(interface{ ProjectileBehaviour() *ProjectileBehaviour }); ok && p.ProjectileBehaviour() != nil {
		return true
	}
	return false
}

// ProjectileBehaviourConfig allows the configuration of projectiles. Calling
// ProjectileBehaviourConfig.New() creates a ProjectileBehaviour using these
// settings.
type ProjectileBehaviourConfig struct {
	Owner *world.EntityHandle
	// Gravity is the amount of Y velocity subtracted every tick.
	Gravity float64
	// Drag is used to reduce all axes of the velocity every tick. Velocity is
	// multiplied with (1-Drag) every tick.
	Drag float64
	// WaterDrag, if non-zero, replaces Drag while the projectile is in water. Java's thrown projectiles (ender
	// pearls, snowballs, eggs, potions and bottles) keep only 80% of their velocity per tick in water, which is a
	// WaterDrag of 0.2, whatever drag they have in the air.
	WaterDrag float64
	// Damage specifies the base damage dealt by the Projectile. If set to a
	// negative number, entities hit are not hurt at all and are not knocked
	// back. The base damage is multiplied with the velocity of the projectile
	// to calculate the final damage of the projectile.
	Damage float64
	// Potion is the potion effect that is applied to an entity when the
	// projectile hits it.
	Potion potion.Potion
	// KnockBackForceAddend is the additional horizontal velocity that is
	// applied to an entity when it is hit by the projectile.
	KnockBackForceAddend float64
	// KnockBackHeightAddend is the additional vertical velocity that is applied
	// to an entity when it is hit by the projectile.
	KnockBackHeightAddend float64
	// Particle is a particle that is spawned when the projectile hits a
	// target, either a block or an entity. No particle is spawned if left nil.
	Particle world.Particle
	// ParticleCount is the amount of particles that should be spawned if
	// Particle is not nil. ParticleCount will be set to 1 if Particle is not
	// nil and ParticleCount is 0.
	ParticleCount int
	// Sound is a sound that is played when the projectile hits a target, either
	// a block or an entity. No sound is played if left nil.
	Sound world.Sound
	// Critical specifies if the projectile is critical. This spawns critical
	// hit particles behind the projectile and causes it to deal up to 50% more
	// damage.
	Critical bool
	// Hit is a function that is called when the projectile Ent hits a target
	// (the trace.Result). The target is either of the type trace.EntityResult
	// or trace.BlockResult. Hit may be set to run additional behaviour when a
	// projectile hits a target.
	Hit func(e *Ent, tx *world.Tx, target trace.Result)
	// Trail is an optional function called every tick while the projectile is
	// in flight (before it has collided). It receives the projectile Ent and
	// the current world.Tx so that callers can spawn particles or play sounds
	// at the projectile's position. Trail is never called after the first
	// collision.
	Trail func(e *Ent, tx *world.Tx)
	// SurviveBlockCollision specifies if a projectile with this
	// ProjectileBehaviour should survive collision with a block. If set to
	// false, the projectile will break when hitting a block (like a snowball).
	// If set to true, the projectile will survive like an arrow does.
	SurviveBlockCollision bool
	// BlockCollisionVelocityMultiplier is the multiplier used to modify the
	// velocity of a projectile that has SurviveBlockCollision set to true. The
	// default, 0, will cause the projectile to lose its velocity completely. A
	// multiplier such as 0.5 will reduce the projectile's velocity, but retain
	// half of it after inverting the axis on which the projectile collided.
	BlockCollisionVelocityMultiplier float64
	// DisablePickup specifies if picking up the projectile should be disabled,
	// which is relevant in the case SurviveBlockCollision is set to true. Some
	// projectiles, such as arrows, cannot be picked up if they are shot by
	// monsters like skeletons.
	DisablePickup bool
	// PickupItem is the item that is given to a player when it picks up this
	// projectile. If left as an empty item.Stack, no item is given upon pickup.
	PickupItem item.Stack
	// CollisionPosition specifies the position that the projectile is stuck
	// in. If non-empty, the entity will not move.
	CollisionPosition cube.Pos
	// PiercingLevel is the crossbow Piercing enchantment level. The projectile
	// passes through PiercingLevel entities and damages PiercingLevel+1 in
	// total. A value of 0 means no piercing.
	PiercingLevel int
	// Collidable specifies if the projectile may collide with other Collidable
	// projectiles of a different entity type (for example an ender pearl and a
	// wind charge). Such projectiles are not damageable and are normally
	// passed through by every other projectile. If set, the Hit function is
	// called with a trace.EntityResult whose Entity is the other projectile.
	Collidable bool
	// Deflectable specifies if the projectile can be knocked back by attacking
	// it, like hitting a ghast's fireball. See DeflectProjectile. Unlike a
	// damageable entity, other projectiles still fly straight through it.
	Deflectable bool
	// Java applies the flight and hit rules of Java Edition, see ProjectileTuning.Java. It is set by
	// PrepareProjectile.
	Java bool
	// MoveBeforeForces makes the projectile move with its velocity before drag and gravity are applied to it, like a
	// Java arrow. Otherwise gravity and drag are applied first. It is only used if Java is set.
	MoveBeforeForces bool
	// NoInheritMotion keeps the motion of the owner from being added to the launch velocity, like a Java crossbow.
	NoInheritMotion bool
	// PunchLevel is the level of the Punch enchantment of the bow, used for the Java Punch knockback.
	PunchLevel int
}

func (conf ProjectileBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new ProjectileBehaviour using conf. The owner passed may be nil
// if the projectile does not have one.
func (conf ProjectileBehaviourConfig) New() *ProjectileBehaviour {
	if conf.ParticleCount == 0 && conf.Particle != nil {
		conf.ParticleCount = 1
	}
	return &ProjectileBehaviour{
		BaseBehaviour: NewBaseBehaviour(),
		conf:          conf,
		collided:      conf.CollisionPosition != cube.Pos{},
		collisionPos:  conf.CollisionPosition,
		mc: &MovementComputer{
			Gravity:           conf.Gravity,
			Drag:              conf.Drag,
			// Java thrown projectiles apply gravity first and then drag.
			DragBeforeGravity: !conf.Java,
		},
	}
}

// ProjectileBehaviour implements the behaviour of projectiles. Its specifics
// may be configured using ProjectileBehaviourConfig.
type ProjectileBehaviour struct {
	BaseBehaviour

	conf        ProjectileBehaviourConfig
	mc          *MovementComputer
	ageCollided int
	close       bool

	collisionPos cube.Pos
	collided     bool

	collidedEntities []*world.EntityHandle
	portalTravel     bool

	// prevPos is the position the projectile had at the start of the tick it is
	// being processed in, like Java's oldPosition(). deflected is true once the
	// projectile was redirected by an entity.
	prevPos   mgl64.Vec3
	deflected bool
	// leftOwner is set once a Java projectile no longer touches its owner, after which it may hit them.
	leftOwner bool
}

// PreviousPosition returns the position the projectile had at the start of the
// tick it last moved in, which is where an ender pearl teleports its owner to,
// like Java's ThrownEnderpearl.
func (lt *ProjectileBehaviour) PreviousPosition() mgl64.Vec3 {
	return lt.prevPos
}

// Owner returns the owner of the projectile.
func (lt *ProjectileBehaviour) Owner() *world.EntityHandle {
	return lt.conf.Owner
}

// ProjectileBehaviour returns the ProjectileBehaviour itself.
func (lt *ProjectileBehaviour) ProjectileBehaviour() *ProjectileBehaviour {
	return lt
}

// Explode adds velocity to a projectile to blast it away from the explosion's
// source.
func (lt *ProjectileBehaviour) Explode(e *Ent, src world.ExplosionSource, impact float64) {
	// Wind charges ignore explosions in Java. Everything else is pushed towards its eyes, which are at 85% of its
	// height.
	if e.H().Type() == WindChargeType {
		return
	}
	explosionPush(e, src, impact, e.H().Type().BBox(e).Height()*0.85)
}

// Potion returns the potion.Potion that is applied to an entity if hit by the
// projectile.
func (lt *ProjectileBehaviour) Potion() potion.Potion {
	return lt.conf.Potion
}

// Critical returns true if ProjectileBehaviourConfig.Critical was set to true
// and if the projectile has not collided.
func (lt *ProjectileBehaviour) Critical() bool {
	return lt.conf.Critical && !lt.collided
}

// HandlePortalTravel records that this projectile has travelled between dimensions through a portal.
func (lt *ProjectileBehaviour) HandlePortalTravel(world.Dimension, world.Dimension) {
	lt.portalTravel = true
}

// PortalTravel reports whether this projectile has travelled between dimensions through a portal.
func (lt *ProjectileBehaviour) PortalTravel() bool {
	return lt.portalTravel
}

// Tick runs the tick-based behaviour of a ProjectileBehaviour and returns the
// Movement within the tick. Tick handles the movement, collision and hitting
// of a projectile.
func (lt *ProjectileBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	if lt.close {
		_ = e.Close()
		return nil
	}

	if lt.collided && lt.tickAttached(e, tx) {
		if lt.ageCollided > 1200 {
			lt.close = true
		}
		return nil
	}
	vel := e.Velocity()
	lt.prevPos = e.Position()
	if lt.conf.Java {
		lt.checkLeftOwner(e, tx)
		if lt.conf.MoveBeforeForces && lt.conf.WaterDrag > 0 && projectileInWater(tx, e) {
			// A Java arrow in water loses speed before it moves.
			vel = vel.Mul(1 - lt.conf.WaterDrag)
		}
	}
	m, result := lt.tickMovement(e, tx)
	e.data.Pos, e.data.Vel, e.data.Rot = m.pos, m.vel, m.rot

	lt.collisionPos, lt.collided, lt.ageCollided = cube.Pos{}, false, 0

	if result == nil {
		if lt.conf.Trail != nil {
			lt.conf.Trail(e, tx)
		}
		if ProjectileTick != nil {
			ProjectileTick(e, tx, lt.conf.Owner)
		}
		return m
	}

	deflected := false
	switch r := result.(type) {
	case trace.EntityResult:
		damageable := DamageableEntity(r.Entity())
		if lt.conf.Damage >= 0 && damageable {
			deflected = lt.hitEntity(r.Entity(), e, vel)
		}
		if !deflected && (damageable || lt.collidesWith(e, r.Entity())) {
			lt.collidedEntities = append(lt.collidedEntities, r.Entity().H())
		}
	case trace.BlockResult:
		bpos := r.BlockPosition()
		if h, ok := tx.Block(bpos).(block.ProjectileHitter); ok {
			h.ProjectileHit(bpos, tx, e, r.Face())
		}
		if lt.conf.SurviveBlockCollision {
			lt.emitHitEffects(tx, result)
			lt.hitBlockSurviving(e, r, m, tx)
			return m
		}
		lt.close = true
	}
	if deflected {
		m.pos = e.Position()
		m.vel = e.Velocity()
		m.dpos = m.pos.Sub(result.Position())
		m.dvel = m.vel.Sub(vel)
		return m
	}
	lt.emitHitEffects(tx, result)
	if lt.conf.Hit != nil {
		lt.conf.Hit(e, tx, result)
	}

	if len(lt.collidedEntities) > lt.conf.PiercingLevel {
		lt.close = true
	}
	return m
}

// tickAttached performs the attached logic for a projectile. It checks if the
// projectile is still attached to a block and if it can be picked up.
func (lt *ProjectileBehaviour) tickAttached(e *Ent, tx *world.Tx) bool {
	boxes := tx.Block(lt.collisionPos).Model().BBox(lt.collisionPos, tx)
	box := e.H().Type().BBox(e).Translate(e.Position())

	for _, bb := range boxes {
		if box.IntersectsWith(bb.Translate(lt.collisionPos.Vec3()).Grow(0.05)) {
			if lt.ageCollided > 5 && !lt.conf.DisablePickup {
				lt.tryPickup(e, tx)
			}
			lt.ageCollided++
			return true
		}
	}
	return false
}

// tryPickup checks for nearby projectile collectors and closes the entity if
// one was found.
func (lt *ProjectileBehaviour) tryPickup(e *Ent, tx *world.Tx) {
	translated := e.H().Type().BBox(e).Translate(e.Position())
	grown := translated.GrowVec3(mgl64.Vec3{1, 0.5, 1})
	for other := range tx.EntitiesWithin(translated.Grow(2)) {
		if !other.H().Type().BBox(other).Translate(other.Position()).IntersectsWith(grown) {
			continue
		}
		collector, ok := other.(Collector)
		if !ok {
			continue
		}
		if n, ok := collector.Collect(lt.conf.PickupItem); !ok || n == 0 {
			// The collector could not hold the item, so the projectile must stay where it is rather than being
			// destroyed with nobody having received it.
			continue
		}

		// A collector was within range and able to pick up the entity.
		lt.close = true
		for _, viewer := range tx.Viewers(e.Position()) {
			viewer.ViewEntityAction(e, PickedUpAction{Collector: collector})
		}
		// Only one collector may pick the projectile up: every further one would receive a copy of it.
		return
	}
}

// hitBlockSurviving is called if
// ProjectileBehaviourConfig.SurviveBlockCollision is set to true and the
// projectile collides with a block. If the resulting velocity is roughly 0,
// it sets the projectile as having collided with the block.
func (lt *ProjectileBehaviour) hitBlockSurviving(e *Ent, r trace.BlockResult, m *Movement, tx *world.Tx) {
	// Create an epsilon for deciding if the projectile has slowed down enough
	// for us to consider it as having collided for the final time. We take the
	// square root because FloatEqualThreshold squares it, which is not what we
	// want.
	eps := math.Sqrt(0.1 * (1 - lt.conf.BlockCollisionVelocityMultiplier))
	if mgl64.FloatEqualThreshold(e.Velocity().Len(), 0, eps) {
		e.SetVelocity(mgl64.Vec3{})
		lt.collisionPos, lt.collided = r.BlockPosition(), true

		for _, v := range tx.Viewers(m.pos) {
			v.ViewEntityTeleport(e, m.pos)
			v.ViewEntityAction(e, ArrowShakeAction{Duration: time.Millisecond * 350})
			v.ViewEntityState(e)
		}
		return
	}
}

// hitEntity is called when a projectile hits an entity. It deals damage to the
// entity if possible, and applies Living-specific effects such as knockback.
// It returns true if a shield deflected the projectile.
func (lt *ProjectileBehaviour) hitEntity(victim world.Entity, e *Ent, vel mgl64.Vec3) bool {
	var owner world.Entity
	if lt.conf.Owner != nil {
		owner, _ = lt.conf.Owner.Entity(e.tx)
	}
	src := ProjectileDamageSource{Projectile: e, Owner: owner, Piercing: lt.conf.PiercingLevel > 0}
	dmg := math.Ceil(lt.conf.Damage * vel.Len())
	if lt.conf.Critical {
		if lt.conf.Java {
			dmg += float64(javaCritBonus(int(dmg), rand.IntN))
		} else {
			dmg += rand.Float64() * dmg / 2
		}
	}
	if l, ok := victim.(Living); ok {
		_, result := l.Hurt(dmg, src)
		if result.Blocked() {
			lt.deflect(e, vel)
			return true
		}
		if !result.Accepted() {
			return false
		}
		force, height := 0.45, 0.3608
		if lt.conf.Java {
			force, height = JavaHurtKnockback(victim)
		}
		fixed := false
		if ProjectileKnockback != nil && owner != nil {
			if f, h, ok := ProjectileKnockback(owner, e); ok {
				force, height, fixed = f, h, true
			}
		}
		forceAdd, heightAdd := lt.conf.KnockBackForceAddend, lt.conf.KnockBackHeightAddend
		if lt.conf.Java && lt.conf.PunchLevel > 0 {
			forceAdd, heightAdd = javaPunch(lt.conf.PunchLevel, knockBackResistance(victim))
		}
		// Victims that keep a Java velocity get the Java knockback, with their momentum, instead.
		k, java := l.(javaKnockBacker)
		if !lt.conf.Java || fixed || !java || !k.JavaProjectileKnockBack(l.Position().Sub(vel), javaPunchPush(lt.conf.PunchLevel, vel, knockBackResistance(victim))) {
			l.KnockBack(l.Position().Sub(vel), force+forceAdd, height+heightAdd)
		}

		for _, eff := range lt.conf.Potion.Effects() {
			if lasting, ok := eff.Type().(effect.LastingType); ok {
				l.AddEffect(effect.New(lasting, eff.Level(), time.Duration(float64(eff.Duration())/8)))
				continue
			}
			l.AddEffect(eff)
		}
		if flammable, ok := l.(Flammable); ok && e.OnFireDuration() > 0 {
			flammable.SetOnFire(time.Second * 5)
		}
	} else {
		HurtEntity(victim, dmg, src)
	}
	return false
}

// emitHitEffects emits the configured effects for a final, non-deflected hit.
func (lt *ProjectileBehaviour) emitHitEffects(tx *world.Tx, result trace.Result) {
	pos := result.Position()
	for i := 0; i < lt.conf.ParticleCount; i++ {
		tx.AddParticle(pos, lt.conf.Particle)
	}
	if lt.conf.Sound != nil {
		tx.PlaySound(pos, lt.conf.Sound)
	}
}

// deflect reverses a shield-blocked projectile and moves it clear of the blocker.
func (lt *ProjectileBehaviour) deflect(e *Ent, vel mgl64.Vec3) {
	l := vel.Len()
	if l == 0 {
		return
	}
	e.SetVelocity(vel.Mul(-1))
	e.data.Pos = e.Position().Sub(vel.Mul(0.05 / l))
}

// tickMovement ticks the movement of a projectile. It updates the position and
// rotation of the projectile based on its velocity and updates the velocity
// based on gravity and drag.
func (lt *ProjectileBehaviour) tickMovement(e *Ent, tx *world.Tx) (*Movement, trace.Result) {
	pos, vel := e.Position(), e.Velocity()
	viewers := tx.Viewers(pos)

	javaArrow := lt.conf.Java && lt.conf.MoveBeforeForces
	inWater := lt.conf.WaterDrag > 0 && projectileInWater(tx, e)
	if inWater {
		saved := lt.mc.Drag
		lt.mc.Drag = lt.conf.WaterDrag
		defer func() { lt.mc.Drag = saved }()
	}

	velBefore := vel
	if javaArrow {
		if inWater {
			vel = vel.Mul(1 - lt.conf.WaterDrag)
		}
	} else {
		vel = lt.mc.applyHorizontalForces(tx, pos, lt.mc.applyVerticalForces(vel))
	}
	rot := cube.Rotation{
		mgl64.RadToDeg(math.Atan2(vel[0], vel[2])),
		mgl64.RadToDeg(math.Atan2(vel[1], math.Hypot(vel[0], vel[2]))),
	}

	var (
		end = pos.Add(vel)
		hit trace.Result
		ok  bool
	)
	if !mgl64.FloatEqual(end.Sub(pos).LenSqr(), 0) {
		if lt.conf.Java {
			hit, ok = trace.PerformMargin(pos, end, tx, e.H().Type().BBox(e).Grow(1.0), lt.ignores(e), javaHitMargin(e.data.Age), lt.catchGrow(e))
		} else {
			hit, ok = trace.PerformGrow(pos, end, tx, e.H().Type().BBox(e).Grow(1.0), lt.ignores(e), lt.catchGrow(e))
		}
		if ok {
			if _, ok := hit.(trace.BlockResult); ok {
				// Undo the gravity because the velocity as a result of gravity
				// at the point of collision should be 0.
				if !javaArrow {
					vel[1] = (vel[1] + lt.mc.Gravity) / (1 - lt.mc.Drag)
				}
				x, y, z := vel.Mul(lt.conf.BlockCollisionVelocityMultiplier).Elem()
				// Calculate multipliers for all coordinates: 1 for the ones that
				// weren't on the same axis as the one collided with, -1 for the one
				// that was on that axis to deflect the projectile.
				mx, my, mz := hit.Face().Axis().Vec3().Mul(-2).Add(mgl64.Vec3{1, 1, 1}).Elem()

				vel = mgl64.Vec3{x * mx, y * my, z * mz}
			} else if lt.conf.PiercingLevel == 0 {
				vel = zeroVec3
			}
			end = hit.Position()
		}
	}
	// A Java arrow only slows down and falls after it has moved. In water it has already been slowed.
	if javaArrow && (hit == nil || lt.conf.PiercingLevel > 0) {
		if _, block := hit.(trace.BlockResult); !block {
			if !inWater {
				vel = vel.Mul(1 - lt.conf.Drag)
			}
			vel[1] -= lt.conf.Gravity
		}
	}
	return &Movement{v: viewers, e: e, pos: end, vel: vel, dpos: end.Sub(pos), dvel: vel.Sub(velBefore), rot: rot}, hit
}

// CollidableCatchGrow is how far, in blocks, the hit area of a Collidable
// projectile is grown on every side when another Collidable projectile of a
// different type (such as an ender pearl and a wind charge) tries to hit it. The
// normal hit area is grown by 0.3, so this makes pearl catching more forgiving.
// Both projectiles move several blocks per tick and are checked one after the
// other against each other's position, so a perfectly aimed catch can still
// pass a few tenths of a block wide of the target. Values above ~1.0 may not
// take full effect. Set it to 0.3 or lower to restore the normal hit area.
var CollidableCatchGrow = 0.5

// catchGrow returns the function passed to trace.PerformGrow so that a
// Collidable projectile gets the larger CollidableCatchGrow hit area against
// other Collidable projectiles it may collide with, and the normal one against
// everything else. It returns nil for projectiles that are not Collidable.
func (lt *ProjectileBehaviour) catchGrow(e *Ent) func(world.Entity) float64 {
	if !lt.conf.Collidable {
		return nil
	}
	return func(other world.Entity) float64 {
		if lt.collidesWith(e, other) {
			return CollidableCatchGrow
		}
		return 0
	}
}

// TriggerHit calls the Hit function of the ProjectileBehaviourConfig, if it
// was set, as if the projectile e had hit the target passed. It is used to
// resolve collisions between two projectiles, where one of them is consumed by
// the other before it could hit anything itself.
func (lt *ProjectileBehaviour) TriggerHit(e *Ent, tx *world.Tx, target trace.Result) {
	if lt.conf.Hit != nil {
		lt.conf.Hit(e, tx, target)
	}
}

// collidesWith reports if the projectile e may collide with other, which is
// the case if both are Collidable projectiles of a different entity type.
func (lt *ProjectileBehaviour) collidesWith(e *Ent, other world.Entity) bool {
	if !lt.conf.Collidable || other.H().Type() == e.H().Type() || other.H().Closed() {
		return false
	}
	otherEnt, ok := other.(*Ent)
	if !ok {
		return false
	}
	b, ok := otherEnt.Behaviour().(*ProjectileBehaviour)
	return ok && b.conf.Collidable && !b.collided
}

// ignores returns a function to ignore entities in trace.Perform that are
// either a spectator, a fake spectator (world.FakeSpectator), not damageable,
// the entity itself, its owner in the first 5 ticks, or an entity it already
// collided with.
func (lt *ProjectileBehaviour) ignores(e *Ent) trace.EntityFilter {
	return func(seq iter.Seq[world.Entity]) iter.Seq[world.Entity] {
		return func(yield func(world.Entity) bool) {
			for other := range seq {
				g, ok := other.(interface{ GameMode() world.GameMode })
				spectator := ok && !g.GameMode().HasCollision()
				if fs, ok := other.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
					spectator = true
				}
				itself := e.H() == other.H()
				damageable := DamageableEntity(other) || lt.collidesWith(e, other)
				owner := e.data.Age < time.Second/4 && lt.conf.Owner == other.H()
				if lt.conf.Java {
					owner = !lt.leftOwner && lt.conf.Owner == other.H()
				}
				collidedEntity := slices.Contains(lt.collidedEntities, other.H())
				if spectator || itself || !damageable || owner || collidedEntity {
					continue
				}
				if !yield(other) {
					return
				}
			}
		}
	}
}

// projectileInWater checks if the centre of the bounding box of the projectile e is inside of water.
func projectileInWater(tx *world.Tx, e *Ent) bool {
	box := e.H().Type().BBox(e)
	centre := e.Position().Add(box.Min().Add(box.Max()).Mul(0.5))
	liq, ok := tx.Liquid(cube.PosFromVec3(centre))
	return ok && liq.LiquidType() == "water"
}
