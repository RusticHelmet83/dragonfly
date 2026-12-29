package entity

import (
	"math"
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/item/potion"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The expected values below are the output of a Java program holding the method bodies of Java Edition 26.3:
// AbstractArrow.tick, ThrowableProjectile.tick, ProjectileUtil.computeMargin and AreaEffectCloud.serverTick.

// fly launches a projectile from (0.5, 100, 0.5) in a real world and compares its position and velocity after every
// tick with want.
func fly(t *testing.T, typ world.EntityType, conf ProjectileBehaviourConfig, entityType string, java, water bool, vel mgl64.Vec3, want [][6]float64) {
	t.Helper()
	previous := ProjectileTuningOf(entityType)
	defer SetProjectileTuning(entityType, previous)
	SetProjectileTuning(entityType, ProjectileTuning{Java: Bool(java)})

	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 100, 0.5}, Velocity: vel}
	PrepareProjectile(&opts, &conf, nil, entityType)

	w := world.Config{Synchronous: true}.New()
	defer func() { _ = w.Close() }()
	mustDo(t, w, func(tx *world.Tx) {
		if water {
			for x := -1; x < 5; x++ {
				for y := 98; y < 104; y++ {
					for z := -1; z < 10; z++ {
						tx.SetBlock(cube.Pos{x, y, z}, block.Water{Still: true, Depth: 8}, nil)
					}
				}
			}
		}
		e := tx.AddEntity(opts.New(typ, conf)).(*Ent)
		for i, w := range want {
			e.Tick(tx, int64(i+1))
			pos, v := e.Position(), e.Velocity()
			got := [6]float64{pos[0], pos[1], pos[2], v[0], v[1], v[2]}
			for j := range got {
				if math.Abs(got[j]-w[j]) > 1e-5 {
					t.Fatalf("tick %d: got %v, want %v", i+1, got, w)
				}
			}
		}
	})
}

func TestJavaArrowFlight(t *testing.T) {
	fly(t, ArrowType, arrowConf, ProjectileArrow, true, false, mgl64.Vec3{1, 1, 2.7}, [][6]float64{
		{1.5, 101, 3.2, 0.9900000095, 0.9400000095, 2.6730000257},
		{2.4900000095, 101.9400000095, 5.8730000257, 0.9801000189, 0.8806000184, 2.6462700510},
		{3.4701000284, 102.8206000279, 8.5192700767, 0.9702990280, 0.8217940266, 2.6198073757},
		{4.4403990565, 103.6423940546, 11.1390774524, 0.9605960470, 0.7635760942, 2.5936093269},
		{5.4009951035, 104.4059701488, 13.7326867794, 0.9509900957, 0.7059403405, 2.5676732584},
		{6.3519851992, 105.1119104893, 16.3003600378, 0.9414802038, 0.6488809439, 2.5419965503},
		{7.2934654030, 105.7607914331, 18.8423565881, 0.9320654108, 0.5923921406, 2.5165766090},
		{8.2255308138, 106.3531835738, 21.3589331971, 0.9227447655, 0.5364682249, 2.4914108670},
		{9.1482755793, 106.8896517986, 23.8503440641, 0.9135173267, 0.4811035477, 2.4664967820},
		{10.0617929060, 107.3707553463, 26.3168408461, 0.9043821621, 0.4262925168, 2.4418318377},
	})
}

func TestJavaArrowWater(t *testing.T) {
	fly(t, ArrowType, arrowConf, ProjectileArrow, true, true, mgl64.Vec3{1, 1, 2.7}, [][6]float64{
		{1.1000000238, 100.6000000238, 2.1200000644, 0.6000000238, 0.5500000238, 1.6200000644},
		{1.4600000525, 100.9300000513, 3.0920001416, 0.3600000286, 0.2800000274, 0.9720000772},
		{1.6760000782, 101.0980000744, 3.6752002111, 0.2160000257, 0.1180000231, 0.5832000695},
		{1.8056000988, 101.1688000911, 4.0251202668, 0.1296000206, 0.0208000167, 0.3499200556},
		{1.8833601143, 101.1812801016, 4.2350723085, 0.0777600154, -0.0375199895, 0.2099520417},
	})
}

func TestJavaThrownFlight(t *testing.T) {
	// The pearl of the fork has no water drag of its own here, like the pearls of servers built on the fork.
	conf := ProjectileBehaviourConfig{Gravity: 0.03, Drag: 0.01, Damage: -1}
	fly(t, EnderPearlType, conf, ProjectileEnderPearl, true, false, mgl64.Vec3{0.3, 0.6, 1.3}, [][6]float64{
		{0.7970000029, 100.5643000054, 1.7870000124, 0.2970000029, 0.5643000054, 1.2870000124},
		{1.0910300085, 101.0932570159, 3.0611300369, 0.2940300057, 0.5289570105, 1.2741300245},
		{1.3821197169, 101.5872244610, 4.3225187734, 0.2910897084, 0.4939674451, 1.2613887365},
		{1.6702985310, 102.0465522361, 5.5712936345, 0.2881788141, 0.4593277751, 1.2487748611},
		{1.9555955598, 102.4715867376, 6.8075807589, 0.2852970287, 0.4250345014, 1.2362871244},
		{2.2380396209, 102.8626708978, 8.0315050239, 0.2824440611, 0.3910841602, 1.2239242650},
		{2.5176592441, 103.2201442198, 9.2431900579, 0.2796196232, 0.3574733220, 1.2116850340},
		{2.7944826738, 103.5443428118, 10.4427582531, 0.2768234297, 0.3241985919, 1.1995681952},
		{3.0685378718, 103.8355994206, 11.6303307778, 0.2740551980, 0.2912566088, 1.1875725247},
		{3.3398525204, 104.0942434658, 12.8060275885, 0.2713146486, 0.2586440452, 1.1756968108},
	})
	fly(t, EnderPearlType, conf, ProjectileEnderPearl, true, true, mgl64.Vec3{0.3, 0.6, 1.3}, [][6]float64{
		{0.7400000036, 100.4560000068, 1.5400000155, 0.2400000036, 0.4560000068, 1.0400000155},
		{0.9320000093, 100.7968000173, 2.3720000403, 0.1920000057, 0.3408000105, 0.8320000248},
		{1.0856000162, 101.0454400294, 3.0376000700, 0.1536000069, 0.2486400121, 0.6656000298},
		{1.2084800235, 101.2203520417, 3.5700801018, 0.1228800073, 0.1749120123, 0.5324800317},
		{1.3067840308, 101.3362816533, 3.9960641335, 0.0983040073, 0.1159296116, 0.4259840317},
	})
	potionConf := splashPotionConf
	potionConf.Potion = potion.StrongHealing()
	fly(t, SplashPotionType, potionConf, ProjectileSplashPotion, true, false, mgl64.Vec3{0.1, 0.2, 0.45}, [][6]float64{
		{0.5990000010, 100.1485000014, 0.9455000043, 0.0990000010, 0.1485000014, 0.4455000043},
		{0.6970100028, 100.2460150038, 1.3865450128, 0.0980100019, 0.0975150024, 0.4410450085},
		{0.7940399056, 100.2930548566, 1.8231795754, 0.0970299028, 0.0470398528, 0.4366345626},
		{0.8900995103, 100.2901243108, 2.2554477966, 0.0960596047, -0.0029305458, 0.4322682212},
		{0.9851985199, 100.2377230700, 2.6833933396, 0.0950990096, -0.0524012408, 0.4279455431},
	})
}

// Without the Java rules the order stays that of the fork: drag, then gravity, then the move.
func TestProjectileFlightUnchangedWithoutJava(t *testing.T) {
	var want [][6]float64
	p, v := mgl64.Vec3{0.5, 100, 0.5}, mgl64.Vec3{1, 1, 2.7}
	for range 10 {
		v = mgl64.Vec3{v[0] * 0.99, v[1]*0.99 - 0.05, v[2] * 0.99}
		p = p.Add(v)
		want = append(want, [6]float64{p[0], p[1], p[2], v[0], v[1], v[2]})
	}
	fly(t, ArrowType, arrowConf, ProjectileArrow, false, false, mgl64.Vec3{1, 1, 2.7}, want)
}

func TestJavaHitMargin(t *testing.T) {
	// computeMargin for tickCount 1 to 9.
	for i, want := range []float64{0, 0, 0.05, 0.1, 0.15, 0.2, 0.25, 0.3, 0.3} {
		if got := javaHitMargin(time.Duration(i) * time.Second / 20); math.Abs(got-want) > 1e-6 {
			t.Errorf("tick %d: got %v, want %v", i+1, got, want)
		}
	}
}

// A ray passing 0.1 beside the box of an entity misses with no margin and hits once the margin has grown past 0.1.
func TestPerformMargin(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer func() { _ = w.Close() }()
	mustDo(t, w, func(tx *world.Tx) {
		// The box of a splash potion reaches 0.125 from its centre.
		tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 100, 2}}.New(SplashPotionType, splashPotionConf))
		start, end := mgl64.Vec3{0.725, 100.1, 0.5}, mgl64.Vec3{0.725, 100.1, 4}
		box := cube.Box(-1, -1, -1, 1, 1, 1)
		if _, ok := trace.PerformMargin(start, end, tx, box, nil, 0.05, nil); ok {
			t.Error("hit with a margin of 0.05")
		}
		if _, ok := trace.PerformMargin(start, end, tx, box, nil, 0.15, nil); !ok {
			t.Error("no hit with a margin of 0.15")
		}
		if _, ok := trace.PerformGrow(start, end, tx, box, nil, nil); !ok {
			t.Error("the fork's own trace should still hit with its 0.3")
		}
	})
}

// Projectile.isOutsideOwnerCollisionRange: the box of the projectile, stretched by its velocity and grown by 1.
func TestJavaOwnerRange(t *testing.T) {
	owner := cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
	at := func(z float64) cube.BBox { return cube.Box(-0.125, 1.4, z-0.125, 0.125, 1.65, z+0.125) }
	if outsideOwnerRange(at(1), mgl64.Vec3{0, 0, 1.5}, owner) {
		t.Error("1 block in front is still in range of the owner")
	}
	if !outsideOwnerRange(at(1.5), mgl64.Vec3{0, 0, 1.5}, owner) {
		t.Error("1.5 blocks in front has left the owner")
	}
}

func TestJavaArrowCritAndPunch(t *testing.T) {
	// AbstractArrow: damage += random.nextInt(damage / 2 + 2).
	var n int
	javaCritBonus(15, func(m int) int { n = m; return 0 })
	if n != 9 {
		t.Errorf("crit bound %v, want 9", n)
	}
	// Punch II in full netherite (resistance 0.4): level*0.6*0.6 along the arrow and 0.1 up after KnockBack has
	// applied the resistance.
	f, h := javaPunch(2, 0.4)
	if math.Abs(f*0.6-0.72) > 1e-9 || math.Abs(h*0.6-0.1) > 1e-9 {
		t.Errorf("punch %v %v", f*0.6, h*0.6)
	}
}

// AreaEffectCloud.serverTick: radius 3 shrinking by 0.005 per tick after 10 ticks, gone below 0.5.
func TestJavaLingeringCloud(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer func() { _ = w.Close() }()
	mustDo(t, w, func(tx *world.Tx) {
		e := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 100, 0.5}}.New(AreaEffectCloudType, javaCloudConf(potion.StrongHealing()))).(*Ent)
		b := e.Behaviour().(*AreaEffectCloudBehaviour)
		for i := 1; i <= 100; i++ {
			e.Tick(tx, int64(i))
		}
		if math.Abs(b.Radius()-2.54499) > 0.006 {
			t.Errorf("radius after 100 ticks: %v, want 2.545", b.Radius())
		}
		for i := 101; i <= 505; i++ {
			e.Tick(tx, int64(i))
		}
		if b.stationary.close {
			t.Error("cloud closed before tick 505")
		}
		for i := 506; i <= 515; i++ {
			e.Tick(tx, int64(i))
		}
		if !b.stationary.close {
			t.Error("cloud still open after tick 515, Java discards it at 509")
		}
	})
}
