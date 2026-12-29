package entity

import (
	"sync"
	"time"

	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Entity type names of the projectiles that can be tuned with SetProjectileTuning.
const (
	ProjectileSnowball           = "minecraft:snowball"
	ProjectileEgg                = "minecraft:egg"
	ProjectileEnderPearl         = "minecraft:ender_pearl"
	ProjectileSplashPotion       = "minecraft:splash_potion"
	ProjectileLingeringPotion    = "minecraft:lingering_potion"
	ProjectileBottleOfEnchanting = "minecraft:xp_bottle"
	ProjectileWindCharge         = "minecraft:wind_charge_projectile"
	ProjectileArrow              = "minecraft:arrow"
	ProjectileFishingHook        = "minecraft:fishing_hook"
)

// ProjectileTuning holds overrides for how a type of projectile is launched and how it flies. A nil field leaves
// the default of the projectile untouched.
type ProjectileTuning struct {
	// Speed is the launch speed in blocks per tick. It does not include the motion of the thrower, see
	// InheritMotion. For arrows it is a multiplier of the launch velocity instead (1 is the default).
	// Whatever throws the projectile (an item, a handler) reads it with ThrowSpeedOf and launches the projectile at
	// that speed right away. PrepareProjectile does not apply it.
	Speed *float64
	// Gravity is the downwards acceleration of the projectile in blocks per tick squared. 0 disables gravity.
	Gravity *float64
	// Drag is the fraction of its velocity the projectile loses every tick. 0 disables drag.
	Drag *float64
	// InheritMotion decides if the movement of the thrower is added to the launch velocity of the projectile, like
	// Java Edition does for everything that is thrown or shot: the horizontal movement always, the vertical
	// movement only while the thrower is not on the ground. It defaults to true for every projectile except the
	// fishing hook, which does not inherit the movement of the thrower in Java Edition.
	InheritMotion *bool
	// Cooldown overrides the use cooldown of the projectile item. A nil field
	// leaves the default untouched. An explicit 0 duration clears the
	// client-side throw delay (sending a 0-tick item cooldown) so throwables
	// can be thrown at full CPS.
	Cooldown *time.Duration
	// Java turns on the flight and hit rules of Java Edition 26.3 for the projectile: the order in which it moves,
	// slows down and falls, 0.6 (arrows) or 0.8 water inertia, a hit margin that grows from 0 to 0.3 over the first
	// ticks, not hitting its owner until it has left them, launching from 0.1 below the eyes, the throw direction
	// of PitchOffset, and the Java arrow critical, Punch, crossbow and lingering potion behaviour. Nil means off.
	Java *bool
	// PitchOffset is added to the pitch of the thrower for the vertical part of the throw direction, like the
	// yOffset of Java's shootFromRotation: -20 for splash potions, lingering potions and bottles of enchanting.
	// Only used if Java is on.
	PitchOffset *float64
}

// Float returns a pointer to v, for the fields of ProjectileTuning.
func Float(v float64) *float64 { return &v }

// Bool returns a pointer to v, for the fields of ProjectileTuning.
func Bool(v bool) *bool { return &v }

// Duration returns a pointer to v, for the fields of ProjectileTuning.
func Duration(v time.Duration) *time.Duration { return &v }

var projectileTuning = struct {
	sync.RWMutex
	m map[string]ProjectileTuning
}{m: map[string]ProjectileTuning{}}

// SetProjectileTuning sets the tuning of the type of projectile passed (one of the Projectile* constants),
// replacing the previous tuning of the type. Passing the zero ProjectileTuning restores all defaults. It applies
// to projectiles that are created afterwards. It is safe to call at any time.
func SetProjectileTuning(entityType string, t ProjectileTuning) {
	projectileTuning.Lock()
	defer projectileTuning.Unlock()
	projectileTuning.m[entityType] = t
}

// ProjectileTuningOf returns the tuning currently set for the type of projectile passed.
func ProjectileTuningOf(entityType string) ProjectileTuning {
	projectileTuning.RLock()
	defer projectileTuning.RUnlock()
	return projectileTuning.m[entityType]
}

// ProjectileTuner, if set, is called when a projectile is created with the owner and the type of the projectile. The
// tuning it returns overrides the global tuning of the type (see SetProjectileTuning) for this projectile, field by
// field: a nil field keeps the global value. It is meant for per-player settings. Returning nil changes nothing.
var ProjectileTuner func(owner world.Entity, entityType string) *ProjectileTuning

// overriddenBy returns t with every field that is set in o replaced by the one of o.
func (t ProjectileTuning) overriddenBy(o ProjectileTuning) ProjectileTuning {
	if o.Speed != nil {
		t.Speed = o.Speed
	}
	if o.Gravity != nil {
		t.Gravity = o.Gravity
	}
	if o.Drag != nil {
		t.Drag = o.Drag
	}
	if o.InheritMotion != nil {
		t.InheritMotion = o.InheritMotion
	}
	if o.Cooldown != nil {
		t.Cooldown = o.Cooldown
	}
	if o.Java != nil {
		t.Java = o.Java
	}
	if o.PitchOffset != nil {
		t.PitchOffset = o.PitchOffset
	}
	return t
}

// Overlay returns t with every field that is set in o replaced by the one of o.
func (t ProjectileTuning) Overlay(o ProjectileTuning) ProjectileTuning {
	return t.overriddenBy(o)
}

// ResolveProjectileTuning returns the effective tuning for owner and entityType,
// merging the global tuning with ProjectileTuner if set.
func ResolveProjectileTuning(owner world.Entity, entityType string) ProjectileTuning {
	t := ProjectileTuningOf(entityType)
	if ProjectileTuner != nil && owner != nil {
		if o := ProjectileTuner(owner, entityType); o != nil {
			t = t.overriddenBy(*o)
		}
	}
	return t
}

// ProjectileInheritMotion, if set, is called when a projectile is created, and overrides whether the motion of the
// owner is added to the launch velocity of the projectile (see ProjectileTuning.InheritMotion) for this owner. If ok
// is false the tuning of the type decides. It can be used to turn inheriting off for a game mode, for example.
var ProjectileInheritMotion func(owner world.Entity, entityType string) (inherit, ok bool)

// throwMotionSource is implemented by owners that know how fast they are moving. Players implement it.
type throwMotionSource interface {
	// ThrowMotion returns the movement of the owner in blocks per tick.
	ThrowMotion() mgl64.Vec3
	// OnGround reports if the owner is standing on the ground.
	OnGround() bool
}

// PrepareProjectile applies the gravity and drag of the tuning of the type of projectile, ProjectileModifier and
// the motion of the owner to the spawn options and config of a projectile that is about to be created, in that
// order (the tuning of the type, overridden field by field by ProjectileTuner, then ProjectileModifier). The
// speed of the tuning is not applied here: the code that throws the projectile launches it at that speed itself, see
// ThrowSpeedOf, so the motion of the owner is added to a launch velocity that already has the right speed.
// Projectile constructors, including ones outside of this package, should call it with the entity type name.
func PrepareProjectile(opts *world.EntitySpawnOpts, conf *ProjectileBehaviourConfig, owner world.Entity, entityType string) {
	t := ProjectileTuningOf(entityType)
	if owner != nil && ProjectileTuner != nil {
		if o := ProjectileTuner(owner, entityType); o != nil {
			t = t.overriddenBy(*o)
		}
	}
	if t.Gravity != nil {
		conf.Gravity = *t.Gravity
	}
	if t.Drag != nil {
		conf.Drag = *t.Drag
	}
	if t.Java != nil && *t.Java {
		conf.Java = true
		conf.MoveBeforeForces = entityType == ProjectileArrow
		if conf.WaterDrag == 0 {
			conf.WaterDrag = 0.2
			if entityType == ProjectileArrow {
				conf.WaterDrag = 0.4
			}
		}
	}
	if owner == nil {
		return
	}

	if ProjectileModifier != nil {
		if speed, gravity, drag, ok := ProjectileModifier(owner, entityType); ok {
			if speed > 0 {
				scaleLaunch(opts, speed, entityType)
			}
			if gravity > 0 {
				conf.Gravity = gravity
			}
			if drag > 0 {
				conf.Drag = drag
			}
		}
	}

	if !conf.NoInheritMotion {
		opts.Velocity = opts.Velocity.Add(InheritedMotion(owner, entityType))
	}
}

// InheritedMotion returns the motion of owner that is added to the launch velocity of a projectile of the type passed
// that they throw or shoot: nothing if the type does not inherit it, and no vertical motion while they stand on the
// ground. Code that aims for an owner, such as that of a bot, can use it to compensate.
func InheritedMotion(owner world.Entity, entityType string) mgl64.Vec3 {
	src, ok := owner.(throwMotionSource)
	if !ok {
		return mgl64.Vec3{}
	}
	t := ProjectileTuningOf(entityType)
	if ProjectileTuner != nil {
		if o := ProjectileTuner(owner, entityType); o != nil {
			t = t.overriddenBy(*o)
		}
	}
	inherit := entityType != ProjectileFishingHook
	if t.InheritMotion != nil {
		inherit = *t.InheritMotion
	}
	if ProjectileInheritMotion != nil {
		if v, ok := ProjectileInheritMotion(owner, entityType); ok {
			inherit = v
		}
	}
	if !inherit {
		return mgl64.Vec3{}
	}
	m := src.ThrowMotion()
	if src.OnGround() {
		m[1] = 0
	}
	return m
}

// scaleLaunch changes the launch velocity of a projectile to the speed passed: a multiplier for arrows, and the
// exact speed for everything else.
func scaleLaunch(opts *world.EntitySpawnOpts, speed float64, entityType string) {
	if entityType == ProjectileArrow {
		opts.Velocity = opts.Velocity.Mul(speed)
		return
	}
	if l := opts.Velocity.Len(); l > 0 {
		opts.Velocity = opts.Velocity.Mul(speed / l)
	}
}
