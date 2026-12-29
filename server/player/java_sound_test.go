package player

import (
	"math"
	"slices"
	"testing"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/item/potion"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// captureSounds records the Java sounds played while f runs.
func captureSounds(f func()) []string {
	var played []string
	old := JavaSound
	JavaSound = func(_ *world.Tx, _ mgl64.Vec3, name string) { played = append(played, name) }
	defer func() { JavaSound = old }()
	f()
	return played
}

// The sounds of a swing follow Player.attack of Java 26.3 with a fully charged attack.
func TestJavaMeleeSounds(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
	for _, c := range []struct {
		name   string
		java   bool
		held   item.Stack
		sprint bool
		hits   int
		want   []string
	}{
		{"fist", true, item.Stack{}, false, 1, []string{"entity.player.attack.strong"}},
		{"sword sweeps", true, sword, false, 1, []string{"entity.player.attack.sweep"}},
		{"rejected in the window", true, item.Stack{}, false, 2, []string{"entity.player.attack.strong", "entity.player.attack.nodamage"}},
		{"sprint hit", true, sword, true, 1, []string{"entity.player.attack.knockback", "entity.player.attack.strong"}},
		{"other modes are silent", false, sword, true, 1, nil},
	} {
		arena(t, c.java, func(tx *world.Tx, spawn func(x, y, z float64) *Player) {
			a, b := spawn(0.5, 1, 0.5), spawn(0.5, 1, 2.5)
			a.SetHeldItems(c.held, item.Stack{})
			if c.sprint {
				a.StartSprinting()
			}
			got := captureSounds(func() {
				for range c.hits {
					a.AttackEntity(b)
				}
			})
			if !slices.Equal(got, c.want) {
				t.Errorf("%s: sounds %v, want %v", c.name, got, c.want)
			}
		})
	}
}

// javaArrows gives arrows the Java rules while f runs.
func javaArrows(f func()) {
	old := entity.ProjectileTuningOf(entity.ProjectileArrow)
	defer entity.SetProjectileTuning(entity.ProjectileArrow, old)
	entity.SetProjectileTuning(entity.ProjectileArrow, entity.ProjectileTuning{Java: entity.Bool(true)})
	f()
}

// A Java arrow deals ceil(speed*2) damage (AbstractArrow.onHitEntity), knocks back like LivingEntity.knockback from
// the server velocity, and Punch adds 0.6 along the arrow and 0.1 up per level (AbstractArrow.doKnockback).
func TestJavaArrowHitsPlayer(t *testing.T) {
	for _, c := range []struct {
		punch int
		want  mgl64.Vec3
	}{
		{0, mgl64.Vec3{0, 0.3608, 0.4}},
		{1, mgl64.Vec3{0, 0.4608, 1.0}},
	} {
		javaArrows(func() {
			arena(t, true, func(tx *world.Tx, spawn func(x, y, z float64) *Player) {
				shooter, victim := spawn(3.5, 1, 0.5), spawn(0.5, 1, 3.5)
				arrow := tx.AddEntity(entity.DefaultRegistry.Config().Arrow(world.EntitySpawnOpts{
					Position: mgl64.Vec3{0.5, 2, 0.5}, Velocity: mgl64.Vec3{0, 0, 3},
				}, world.ArrowSpawnConfig{Damage: 2, Owner: shooter, PunchLevel: c.punch, Tip: potion.Potion{}})).(*entity.Ent)
				arrow.Tick(tx, 1)
				if victim.Health() != 14 {
					t.Errorf("punch %d: health %v, want 14", c.punch, victim.Health())
				}
				near(t, "arrow knockback", victim.Velocity(), c.want)
				near(t, "server velocity", victim.java.motion, c.want)
			})
		})
	}
}

// A Java crossbow shoots at 3.15 with base damage 2 and always crits (CrossbowItem): ceil(3.15*2) = 7 damage plus a
// bonus of 0 to 7/2+1.
func TestJavaCrossbow(t *testing.T) {
	old := item.JavaThrow
	item.JavaThrow = func(world.Entity, string) (float64, bool) { return 0, true }
	defer func() { item.JavaThrow = old }()

	javaArrows(func() {
		arena(t, true, func(tx *world.Tx, spawn func(x, y, z float64) *Player) {
			shooter, victim := spawn(0.5, 1, 0.5), spawn(0.5, 1, 3.5)
			bow := item.Crossbow{Item: item.NewStack(item.Arrow{}, 1)}
			shooter.SetHeldItems(item.NewStack(bow, 1).WithEnchantments(item.NewEnchantment(enchantment.Unbreaking, 1)), item.Stack{})
			shooter.data.Rot = cube.Rotation{}
			if !bow.ReleaseCharge(shooter, tx, &item.UseContext{}) {
				t.Fatal("crossbow did not shoot")
			}
			var arrow *entity.Ent
			for e := range tx.Entities() {
				if a, ok := e.(*entity.Ent); ok {
					arrow = a
				}
			}
			if arrow == nil {
				t.Fatal("no arrow")
			}
			if speed := arrow.Velocity().Len(); math.Abs(speed-3.15) > 1e-9 {
				t.Errorf("speed %v, want 3.15", speed)
			}
			arrow.Tick(tx, 1)
			if dealt := 20 - victim.Health(); dealt < 7 || dealt > 11 {
				t.Errorf("damage %v, want 7 to 11", dealt)
			}
		})
	})
}
