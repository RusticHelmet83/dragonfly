package entity

import (
	"testing"

	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type testExplosion struct{ pos mgl64.Vec3 }

func (e testExplosion) Position() mgl64.Vec3 { return e.pos }
func (testExplosion) Size() float64          { return 6 }

func explosionWorld(t *testing.T, f func(tx *world.Tx)) {
	t.Helper()
	w := world.Config{Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Do(f).Done()
}

// AbstractWindCharge.onHitEntity hurts whatever it hits, which sets off an End crystal (EndCrystal.hurtServer).
func TestWindChargeSetsOffCrystal(t *testing.T) {
	explosionWorld(t, func(tx *world.Tx) {
		crystal := tx.AddEntity(NewEndCrystal(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 1, 0.5}})).(*Ent)
		charge := tx.AddEntity(NewWindCharge(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 4, 0.5}}, nil)).(*Ent)
		windChargeBurst(charge, tx, mgl64.Vec3{0.5, 3, 0.5}, crystal)
		if !crystal.H().Closed() {
			if _, ok := crystal.H().Entity(tx); ok {
				t.Error("the crystal is still there")
			}
		}
	})
}

// ItemEntity.ignoreExplosion: wind charges leave dropped items alone.
func TestWindChargeIgnoresItems(t *testing.T) {
	explosionWorld(t, func(tx *world.Tx) {
		drop := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 1, 0.5}}, testStack())).(*Ent)
		before := drop.Velocity()
		windExplosion(tx, mgl64.Vec3{0.5, 1, 0.5}, 1.2, 1.22, true)
		if drop.Velocity() != before {
			t.Error("a wind charge pushed an item")
		}
		windExplosion(tx, mgl64.Vec3{0.5, 1, 0.5}, 1.2, 1.22, false)
		if drop.Velocity() == before {
			t.Error("Wind Burst did not push an item")
		}
	})
}

// ServerExplosion pushes every entity towards its eyes, which are at 85% of its height.
func TestExplosionPushesProjectiles(t *testing.T) {
	explosionWorld(t, func(tx *world.Tx) {
		arrow := tx.AddEntity(NewArrow(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 1, 0}}, nil)).(*Ent)
		arrow.Explode(testExplosion{pos: mgl64.Vec3{0, 1, 0}}, 0.5)
		height := arrow.H().Type().BBox(arrow).Height() * 0.85
		want := mgl64.Vec3{2, height, 0}.Normalize().Mul(0.5)
		if arrow.Velocity().Sub(want).Len() > 1e-9 {
			t.Error("velocity", arrow.Velocity(), want)
		}
	})
}

func testStack() item.Stack { return item.NewStack(item.Stick{}, 1) }
