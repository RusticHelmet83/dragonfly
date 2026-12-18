package block

import (
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/sound"
)

// MaxRespawnAnchorCharge is the highest charge a respawn anchor can have.
const MaxRespawnAnchorCharge = 4

// RespawnAnchorDetonated, if non-nil, is called every time a respawn anchor detonates, with the entity that
// activated it (nil if unknown). It lets callers keep statistics or credit kills.
var RespawnAnchorDetonated func(owner world.Entity)

// RespawnAnchor is a block that is charged with glowstone and sets the spawn point of a player in the Nether. In any
// other dimension, activating a charged anchor makes it explode, like in Java Edition.
type RespawnAnchor struct {
	solid
	bassDrum

	// Charge is the amount of glowstone the anchor is charged with, from 0 to MaxRespawnAnchorCharge.
	Charge int
}

// LightEmissionLevel returns floor(charge / 4 * 15), like Java Edition: 0, 3, 7, 11 and 15.
func (r RespawnAnchor) LightEmissionLevel() uint8 {
	return uint8(r.Charge * 15 / MaxRespawnAnchorCharge)
}

// BreakInfo ...
func (r RespawnAnchor) BreakInfo() BreakInfo {
	return newBreakInfo(50, func(t item.Tool) bool {
		return t.ToolType() == item.TypePickaxe && t.HarvestLevel() >= item.ToolTierDiamond.HarvestLevel
	}, pickaxeEffective, oneOf(RespawnAnchor{})).withBlastResistance(1200)
}

// Activate charges the anchor if glowstone is held and it isn't fully charged yet. Otherwise, a charged anchor
// detonates, as no dimension besides the Nether lets it set a spawn point. An anchor without charge does nothing.
func (r RespawnAnchor) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	held, _ := u.HeldItems()
	if _, glowstone := held.Item().(Glowstone); glowstone && r.Charge < MaxRespawnAnchorCharge {
		r.Charge++
		tx.SetBlock(pos, r, nil)
		tx.PlaySound(pos.Vec3Centre(), sound.Raw{Name: "respawn_anchor.charge", Volume: 1, Pitch: 1})
		ctx.SubtractFromCount(1)
		return true
	}
	if r.Charge == 0 {
		return false
	}
	var owner world.Entity
	if e, ok := u.(world.Entity); ok {
		owner = e
	}
	r.detonate(pos, tx, owner)
	return true
}

// detonate removes the anchor and makes it explode with a power of 5 that starts fires, like Java Edition's
// RespawnAnchorBlock#explode. If water would flow into the place of the anchor, the explosion is dampened at the
// centre as if it was filled with water.
func (r RespawnAnchor) detonate(pos cube.Pos, tx *world.Tx, owner world.Entity) {
	if RespawnAnchorDetonated != nil {
		RespawnAnchorDetonated(owner)
	}
	tx.SetBlock(pos, Air{}, nil)

	// Like Java, the explosion is dampened at the centre if any of the four horizontal neighbours has water that
	// would flow into the place of the anchor, or if there is any water above it.
	inWater := false
	for _, face := range cube.HorizontalFaces() {
		if l, ok := tx.Liquid(pos.Side(face)); ok {
			if _, water := l.(Water); water && waterWouldFlow(pos.Side(face), l, tx) {
				inWater = true
			}
		}
	}
	if l, ok := tx.Liquid(pos.Side(cube.FaceUp)); ok {
		if _, water := l.(Water); water {
			inWater = true
		}
	}

	tx.Defer(func(tx *world.Tx) {
		ExplosionConfig{
			SpawnFire: true,
			ResistanceOverride: func(p cube.Pos) (float64, bool) {
				if p == pos && inWater {
					return Water{}.BlastResistance(), true
				}
				return 0, false
			},
		}.Explode(tx, world.BlockExplosionSource{
			Block:         RespawnAnchor{Charge: MaxRespawnAnchorCharge},
			Pos:           pos,
			ExplosionSize: 5,
			Owner:         owner,
		})
	})
}

// waterWouldFlow is a port of Java's isWaterThatWouldFlow: a source of water does, flowing water does if it has at
// least depth 2 (of 8) and the liquid below it is not water.
func waterWouldFlow(pos cube.Pos, l world.Liquid, tx *world.Tx) bool {
	if l.LiquidDepth() == 8 && !l.LiquidFalling() {
		return true
	}
	if l.LiquidDepth() < 2 {
		return false
	}
	below, ok := tx.Liquid(pos.Side(cube.FaceDown))
	if !ok {
		return true
	}
	_, water := below.(Water)
	return !water
}

// EncodeItem ...
func (RespawnAnchor) EncodeItem() (name string, meta int16) {
	return "minecraft:respawn_anchor", 0
}

// EncodeBlock ...
func (r RespawnAnchor) EncodeBlock() (string, map[string]any) {
	return "minecraft:respawn_anchor", map[string]any{"respawn_anchor_charge": int32(r.Charge)}
}

// allRespawnAnchors returns a list of all possible respawn anchor states.
func allRespawnAnchors() (anchors []world.Block) {
	for i := 0; i <= MaxRespawnAnchorCharge; i++ {
		anchors = append(anchors, RespawnAnchor{Charge: i})
	}
	return
}
