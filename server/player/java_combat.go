package player

import (
	"math"
	"math/rand/v2"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/session"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// JavaCombat, if set, reports whether p fights by the rules of Java Edition. Nothing changes for players it
// returns false for. It is nil by default. For such players:
//
//   - Melee knockback is Java's: the force and height that HandleAttackEntity leaves are the knockback of a plain
//     hit and its upward limit. Sprinting and the Knockback enchantment add a second knockback where the attacker
//     looks, and the momentum the target has on the server is carried into it.
//   - A sprint hit uses up the sprint until the player starts it again (the W-tap of Java).
//   - A hit with extra knockback slows the attacker down like Player.causeExtraKnockback of Java.
//   - A hit inside the immunity window deals only the difference to the stronger damage and does not restart it.
//   - Attacks have the cooldown of Java (AttackCharge): damage scales with it, and critical hits, sprint knockback
//     and sweeps need it above 90%. Weapon damage, attack speed, Strength and Weakness are those of Java.
//   - Swords sweep, and spear jabs and charges knock back like in Java.
var JavaCombat func(p *Player) bool

const (
	// javaKnockback is the power and upward limit of the knockback of Java (LivingEntity.DEFAULT_KNOCKBACK).
	javaKnockback = 0.4
	// javaExtraKnockback is added for hitting while sprinting and for each level of Knockback.
	javaExtraKnockback = 0.5
	// sweepDamage is the damage of the sweep of a sword without Sharpness.
	sweepDamage = 1.0
)

// javaState holds the state that only players with JavaCombat use.
type javaState struct {
	// motion is the velocity a Java server would hold for this player, see Player.JavaMotion.
	motion               mgl64.Vec3
	prevPos              mgl64.Vec3
	hasPrev, wasGrounded bool

	// stabHit is set when a spear jab hits something.
	stabHit bool

	// charging is set once the attack charge has been started over, at the player tick chargeStart.
	charging    bool
	chargeStart int64
	// mainItem is the name of the item held at the last tick.
	mainItem string
	// swapTicker and swapDelay are the charge at the last slot switch, for attribute swaps. swapDelay is 0 if a swing
	// has been made since.
	swapTicker int64
	swapDelay  float32
	// reachCharge is set for the attack of a reach swap.
	reachCharge bool
	// jab is the swing of the spear jab being made, which all of its targets share.
	jab javaSwing

	// sprintUsed is set by a sprint hit and cleared when the player starts sprinting again.
	sprintUsed bool
	// rejectSlowed is set by the slowdown of a rejected sprint hit and cleared along with sprintUsed.
	rejectSlowed bool
	prevForward  float64

	// lastRawDamage is the damage of the last hit before armour, like lastHurt in Java.
	lastRawDamage float64
	// differenceHit is set while the last damage was a stronger hit inside the immunity window, which Java gives
	// no knockback of its own.
	differenceHit     bool
	differenceHitTick int64

	// foodTimer is the tickTimer of Java's FoodData.
	foodTimer int

	// totemPops counts the totems that have popped.
	totemPops int
}

// javaCombat reports whether p fights by the rules of Java Edition.
func javaCombat(p *Player) bool {
	return JavaCombat != nil && p.tx != nil && JavaCombat(p)
}

// JavaKnockback is LivingEntity.knockback of Java 26.3: it returns the velocity of an entity with the velocity v
// after a knockback of the power passed towards dir. lift is the upward limit (0.4 in Java). Half of v is carried
// over, and an airborne entity keeps its vertical velocity.
func JavaKnockback(v mgl64.Vec3, power, lift float64, dir mgl64.Vec3, resistance float64, onGround bool) mgl64.Vec3 {
	power *= 1 - resistance
	if power <= 0 {
		return v
	}
	x, z := dir[0], dir[2]
	for x*x+z*z < 1e-5 {
		x, z = (rand.Float64()-rand.Float64())*0.01, (rand.Float64()-rand.Float64())*0.01
	}
	scale := power / math.Hypot(x, z)
	y := v[1]
	if onGround {
		y = min(lift, v[1]/2+power)
	}
	return mgl64.Vec3{v[0]/2 + x*scale, y, v[2]/2 + z*scale}
}

// stepJavaMotion advances the server velocity of a player by one tick. grounded and wasGrounded report whether the
// player stands on a block now and did a tick ago, dy is how far they moved up in between, friction is that of the
// block below and boost is the horizontal push of a sprint jump.
func stepJavaMotion(v mgl64.Vec3, grounded, wasGrounded bool, dy, friction float64, boost mgl64.Vec3) mgl64.Vec3 {
	switch {
	case grounded:
		v = mgl64.Vec3{v[0] * 0.91 * friction, -0.0784, v[2] * 0.91 * friction}
	case wasGrounded && dy > 0:
		// Java's server makes a player that leaves the ground upwards jump, even if it was knocked up.
		v = mgl64.Vec3{v[0] + boost[0], max(0.42, v[1]), v[2] + boost[2]}
	default:
		v = mgl64.Vec3{v[0] * 0.91, (v[1] - 0.08) * 0.98, v[2] * 0.91}
	}
	if v[0]*v[0]+v[2]*v[2] < 9e-6 {
		v[0], v[2] = 0, 0
	}
	if math.Abs(v[1]) < 0.003 {
		v[1] = 0
	}
	return v
}

// standing reports whether the player is standing on a block right now.
func (p *Player) standing() bool {
	return p.checkOnGround(mgl64.Vec3{})
}

// tickJavaMotion simulates the velocity a Java server holds for the player. Java simulates the physics of a player
// itself and does not take their walking movement into it.
func (p *Player) tickJavaMotion() {
	if !javaCombat(p) {
		p.java.hasPrev = false
		return
	}
	pos, grounded := p.Position(), p.standing()
	if !p.java.hasPrev {
		p.java.prevPos, p.java.wasGrounded, p.java.hasPrev = pos, grounded, true
	}
	friction := 0.6
	if f, ok := p.tx.Block(cube.PosFromVec3(pos).Side(cube.FaceDown)).(interface{ Friction() float64 }); ok {
		friction = f.Friction()
	}
	var boost mgl64.Vec3
	if p.Sprinting() {
		boost = cube.Rotation{p.Rotation().Yaw(), 0}.Vec3().Mul(0.2)
	}
	p.java.motion = stepJavaMotion(p.java.motion, grounded, p.java.wasGrounded, pos[1]-p.java.prevPos[1], friction, boost)
	p.java.prevPos, p.java.wasGrounded = pos, grounded
}

// JavaMotion returns the velocity a Java server would hold for the player: gravity, jumps and the pushes of
// explosions and projectiles, but not walking and not melee knockback. It is only tracked with JavaCombat.
func (p *Player) JavaMotion() mgl64.Vec3 {
	v := p.java.motion
	if p.standing() {
		v[1] = -0.0784
	}
	return v
}

// ArmSprintHit makes the next hit of a sprinting player a sprint hit again.
func (p *Player) ArmSprintHit() {
	if p.sprinting {
		p.java.sprintUsed, p.java.rejectSlowed = false, false
	}
}

// SprintHitReady reports whether a hit of the player would get the sprint knockback of Java: they are sprinting and
// have started sprinting, or pressed forward, since their last sprint hit.
func (p *Player) SprintHitReady() bool {
	return p.sprinting && !p.java.sprintUsed
}

// SprintInput is called for every movement input of a client with the forward part of the move vector. Pressing
// the sprint key, or pressing forward again while sprinting, restarts the sprint of JavaCombat.
func (p *Player) SprintInput(forward float64, startSprint bool) {
	if startSprint || (p.java.prevForward < 0.5 && forward >= 0.5) {
		p.ArmSprintHit()
	}
	p.java.prevForward = forward
}

// applyKnockbackVelocity gives the player the velocity of a melee knockback. The server velocity is left alone, as
// Java restores it after sending the knockback.
func (p *Player) applyKnockbackVelocity(v mgl64.Vec3) {
	if p.Dead() || !p.GameMode().AllowsTakingDamage() {
		return
	}
	if p.session() == session.Nop {
		p.data.Vel = v
		return
	}
	p.sendMotion(v)
}

// JavaKnockBack applies the knockback Java gives a hit that does not come from a melee attack, away from src. It
// does nothing and returns false if the player does not use JavaCombat.
func (p *Player) JavaKnockBack(src mgl64.Vec3) bool {
	return p.JavaProjectileKnockBack(src, mgl64.Vec3{})
}

// JavaProjectileKnockBack is JavaKnockBack followed by push, which is added on top (the Punch of an arrow). A
// stronger hit inside the immunity window sends nothing, as in Java.
func (p *Player) JavaProjectileKnockBack(src, push mgl64.Vec3) bool {
	if !javaCombat(p) {
		return false
	}
	v := p.JavaMotion()
	if p.java.differenceHit && p.tx.CurrentTick() == p.java.differenceHitTick {
		// Java does not send the player their motion for such a hit: only the server keeps the push.
		p.java.motion = v.Add(push)
		return true
	}
	v = JavaKnockback(v, javaKnockback, javaKnockback, p.Position().Sub(src), p.Armour().KnockBackResistance(), p.standing()).Add(push)
	p.java.motion = v
	p.applyKnockbackVelocity(v)
	return true
}

// JavaSound, if set, plays a sound of Java Edition at pos for players with JavaCombat. name is the Java sound event
// without the namespace, such as "entity.player.attack.strong". Nothing is played if it is nil.
var JavaSound func(tx *world.Tx, pos mgl64.Vec3, name string)

// javaSound plays a Java sound at the position of the player, if the player uses JavaCombat.
func (p *Player) javaSound(name string) {
	if JavaSound != nil && javaCombat(p) {
		JavaSound(p.tx, p.Position(), name)
	}
}

// javaSpearSound plays the sound of the kind passed for the spear, such as "attack".
func (p *Player) javaSpearSound(spear item.Spear, kind string) {
	if spear.Tier == item.ToolTierWood {
		p.javaSound("item.spear_wood." + kind)
		return
	}
	p.javaSound("item.spear." + kind)
}

// javaHitKnockback knocks target back like a Java hit: first the knockback of being hurt, away from p, unless
// direct is false, then the extra knockback where p looks, if extra is above 0. Without the first one, Java does not
// send the target their motion (Player.causeExtraKnockback checks syncVelocity): only the server keeps the extra.
func (p *Player) javaHitKnockback(target *Player, direct bool, power, lift, extra float64) {
	if !direct && extra <= 0 {
		return
	}
	v, resistance, grounded := target.JavaMotion(), target.Armour().KnockBackResistance(), target.standing()
	if direct {
		v = JavaKnockback(v, power, lift, target.Position().Sub(p.Position()), resistance, grounded)
	}
	if extra > 0 {
		v = JavaKnockback(v, extra, lift, cube.Rotation{p.Rotation().Yaw(), 0}.Vec3(), resistance, grounded)
	}
	if !direct {
		target.java.motion = v
		return
	}
	target.applyKnockbackVelocity(v)
}

// sharpnessBonus returns the damage Sharpness of the level passed adds to a hit of the player: 0.5 per level plus 0.5
// with JavaCombat, as in the sharpness enchantment of Java 26.3, and that of Bedrock otherwise.
func (p *Player) sharpnessBonus(level int) float64 {
	if javaCombat(p) {
		return 0.5*float64(level) + 0.5
	}
	return enchantment.Sharpness.Addend(level)
}

// javaAttackerSlow scales the horizontal motion of an attacker by 0.6, which Java does whenever a hit gives extra
// knockback (Player.causeExtraKnockback). The server velocity is always scaled. felt is set if the client of the
// attacker does the same itself, which a Java client only does for a sprint hit: it knows nothing of the Knockback
// enchantment and does not run spear stabs. The vertical motion is left alone.
func (p *Player) javaAttackerSlow(felt bool) {
	p.java.motion[0] *= 0.6
	p.java.motion[2] *= 0.6
	if felt {
		p.javaClientSlow()
	}
}

// javaRejectedSlow slows the attacker down for a sprint hit on a player that the server did not accept, for example
// during the hit delay. A Java client does this itself before the server has answered, so the server velocity stays
// as it is. It happens once until the sprint is pressed again: a sprint hit needs a charged attack, but a Bedrock
// client can keep clicking, and slowing it for each charged hit that is rejected would slow it more than Java does.
func (p *Player) javaRejectedSlow() {
	if p.java.rejectSlowed {
		return
	}
	p.java.rejectSlowed = true
	p.javaClientSlow()
}

// javaClientSlow scales the horizontal motion that the client of the player has by 0.6.
func (p *Player) javaClientSlow() {
	if p.session() == session.Nop {
		p.data.Vel[0] *= 0.6
		p.data.Vel[2] *= 0.6
		return
	}
	v := p.ClientMotion()
	v[0] *= 0.6
	v[2] *= 0.6
	p.sendMotion(v)
}

// insideImmunity reports whether e is a player that is still immune from their last hit.
func insideImmunity(e world.Entity) bool {
	t, ok := e.(*Player)
	return ok && time.Now().Before(t.immuneUntil)
}

// javaCritical reports whether p, falling, lands a critical hit like in Java (Player.canCriticalAttack).
func (p *Player) javaCritical() bool {
	_, blind := p.Effect(effect.Blindness)
	_, slowFalling := p.Effect(effect.SlowFalling)
	if p.fallDistance <= 0 || p.standing() || p.Flying() || blind || slowFalling || p.SprintHitReady() {
		return false
	}
	pos := cube.PosFromVec3(p.Position())
	switch p.tx.Block(pos).(type) {
	case block.Ladder, block.Vines:
		return false
	}
	if l, ok := p.tx.Liquid(pos); ok {
		if _, water := l.(block.Water); water {
			return false
		}
	}
	return true
}

// sweep is the sweep attack of a Java sword (Player.doSweepAttack) around target: it is done by a plain hit of a
// player standing on the ground that moves slowly. charge is that of the hit, which scales the damage.
func (p *Player) sweep(target world.Entity, held item.Stack, charge float32) bool {
	if _, ok := held.Item().(item.Sword); !ok || !p.standing() {
		return false
	}
	move, maxSpeed := p.data.Vel, p.Speed()*2.5
	if move[0]*move[0]+move[2]*move[2] >= maxSpeed*maxSpeed {
		return false
	}
	box := target.H().Type().BBox(target).Translate(target.Position()).GrowVec3(mgl64.Vec3{1, 0.25, 1})
	for other := range p.tx.EntitiesWithin(box.Grow(3)) {
		l, ok := other.(entity.Living)
		if !ok || other.H() == p.H() || other.H() == target.H() || l.Dead() {
			continue
		}
		if fs, ok := other.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
			continue
		}
		if other.Position().Sub(p.Position()).LenSqr() >= 9 || !other.H().Type().BBox(other).Translate(other.Position()).IntersectsWith(box) {
			continue
		}
		direct := !insideImmunity(other)
		damage := sweepDamage
		if e, ok := held.Enchantment(enchantment.Sharpness); ok {
			// Sharpness applies to the sweep too (Player.doSweepAttack).
			damage += p.sharpnessBonus(e.Level())
		}
		damage *= float64(charge)
		if _, result := l.Hurt(damage, entity.AttackDamageSource{Attacker: p}); !result.Accepted() {
			continue
		}
		if t, ok := other.(*Player); ok {
			p.javaHitKnockback(t, direct, javaKnockback, javaKnockback, javaKnockback)
		} else {
			l.KnockBack(p.Position(), javaKnockback, javaKnockback)
		}
	}
	p.javaSweepParticle()
	return true
}
