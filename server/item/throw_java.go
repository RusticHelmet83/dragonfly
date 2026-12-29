package item

import (
	"math"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// JavaThrowDirection is the direction of Java's Projectile.shootFromRotation without its random spread: the pitch
// offset only changes the vertical part.
func JavaThrowDirection(r cube.Rotation, pitchOffset float64) mgl64.Vec3 {
	yaw, pitch := mgl64.DegToRad(r.Yaw()), mgl64.DegToRad(r.Pitch())
	return mgl64.Vec3{
		-math.Sin(yaw) * math.Cos(pitch),
		-math.Sin(mgl64.DegToRad(r.Pitch() + pitchOffset)),
		math.Cos(yaw) * math.Cos(pitch),
	}.Normalize()
}

// launch returns the position and direction a projectile of the type passed is thrown with by user. legacy is the
// direction used outside of the Java rules.
func launch(user world.Entity, entityType string, rot cube.Rotation, legacy func() mgl64.Vec3) (pos, dir mgl64.Vec3) {
	if JavaThrow != nil {
		if offset, ok := JavaThrow(user, entityType); ok {
			return eyePosition(user).Sub(mgl64.Vec3{0, 0.1}), JavaThrowDirection(rot, offset)
		}
	}
	return eyePosition(user), legacy()
}
