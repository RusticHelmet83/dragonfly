package item

import (
	"math"
	"testing"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// Output of Java's Projectile.shootFromRotation and getMovementToShoot without spread, at power 0.5. The rotation is
// (pitch, yaw) in Java.
func TestJavaThrowDirection(t *testing.T) {
	for _, c := range []struct {
		pitch, yaw, offset float64
		want               mgl64.Vec3
	}{
		{0, 0, -20, mgl64.Vec3{0, 0.1618077886, 0.4730943242}},
		{30, 90, -20, mgl64.Vec3{-0.4902420421, -0.0982992379, 0}},
		{-45, 200, -20, mgl64.Vec3{0.1051939003, 0.3942117661, -0.2890178658}},
		{90, 0, -20, mgl64.Vec3{0, -0.5, 0}},
		{60, 0, -20, mgl64.Vec3{0, -0.3946600165, 0.3069909956}},
		{10, 45, 0, mgl64.Vec3{-0.3481821202, -0.0868240888, 0.3481821202}},
	} {
		got := JavaThrowDirection(cube.Rotation{c.yaw, c.pitch}, c.offset).Mul(0.5)
		if got.Sub(c.want).Len() > 1e-7 {
			t.Errorf("pitch %v yaw %v: got %v, want %v", c.pitch, c.yaw, got, c.want)
		}
	}
}

// CrossbowItem.shootProjectile turns the view vector by 10 degrees around the up vector of the shooter.
func TestJavaMultishot(t *testing.T) {
	for _, r := range []cube.Rotation{{0, 0}, {30, -60}, {200, 45}} {
		centre, side := javaMultishot(r, 0), javaMultishot(r, 10)
		up := cube.Rotation{r.Yaw(), r.Pitch() - 90}.Vec3()
		if got := mgl64.RadToDeg(math.Acos(centre.Dot(side))); math.Abs(got-10) > 1e-6 {
			t.Errorf("%v: angle %v, want 10", r, got)
		}
		if math.Abs(side.Dot(up)) > 1e-6 {
			t.Errorf("%v: left the plane of the shooter", r)
		}
	}
}
