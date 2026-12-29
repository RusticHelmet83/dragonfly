package entity

import (
	"time"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/internal/nbtconv"
	"github.com/df-mc/dragonfly/server/item/potion"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/particle"
)

// NewLingeringPotion creates a new lingering potion. LingeringPotion is a
// variant of a splash potion that can be thrown to leave clouds with status
// effects that linger on the ground in an area.
func NewLingeringPotion(opts world.EntitySpawnOpts, t potion.Potion, owner world.Entity) *world.EntityHandle {
	colour, _ := effect.ResultingColour(t.Effects())

	conf := splashPotionConf
	conf.Potion = t
	conf.Particle = particle.Splash{Colour: colour}
	conf.Hit = potionSplash(0.25, t, true)
	conf.Owner = owner.H()
	modifyProjectile(&opts, &conf, owner, ProjectileLingeringPotion)
	if conf.Java {
		conf.Hit = javaLingeringHit(t)
	}
	return opts.New(LingeringPotionType, conf)
}

// LingeringPotionType is a world.EntityType implementation for LingeringPotion.
var LingeringPotionType lingeringPotionType

type lingeringPotionType struct{}

func (t lingeringPotionType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: handle, data: data}
}

func (lingeringPotionType) EncodeEntity() string {
	return "minecraft:lingering_potion"
}
func (lingeringPotionType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
}

func (lingeringPotionType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := splashPotionConf
	conf.Potion = potion.From(nbtconv.Int32(m, "PotionId"))
	colour, _ := effect.ResultingColour(conf.Potion.Effects())
	conf.Particle = particle.Splash{Colour: colour}
	conf.Hit = potionSplash(0.25, conf.Potion, true)

	data.Data = conf.New()
}

func (lingeringPotionType) EncodeNBT(data *world.EntityData) map[string]any {
	return map[string]any{"PotionId": int32(data.Data.(*ProjectileBehaviour).conf.Potion.Uint8())}
}

// javaLingeringHit leaves a cloud and does not splash anything, like Java's ThrownLingeringPotion: at the entity hit
// or at the potion.
func javaLingeringHit(t potion.Potion) func(e *Ent, tx *world.Tx, res trace.Result) {
	return func(e *Ent, tx *world.Tx, res trace.Result) {
		pos := e.Position()
		if r, ok := res.(trace.EntityResult); ok {
			pos = r.Entity().Position()
		}
		tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(AreaEffectCloudType, javaCloudConf(t)))
	}
}

// javaCloudConf is the cloud of a Java lingering potion: radius 3, shrinking to 0 over 30 seconds and by 0.5 per use,
// applied every 5 ticks with instant effects at half strength.
func javaCloudConf(t potion.Potion) AreaEffectCloudBehaviourConfig {
	return AreaEffectCloudBehaviourConfig{
		Potion:             t,
		Radius:             3,
		RadiusUseGrowth:    -0.5,
		RadiusTickGrowth:   -3.0 / 600,
		Duration:           610 * time.Second / 20,
		ReapplicationDelay: time.Second,
		Java:               true,
	}
}
