package trace

import (
	"math"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// PerformMargin is like PerformGrow, but grows the box of every entity by exactly margin, which may be smaller than
// the default of PerformGrow, down to 0. A ray that starts inside a box hits it. Entities for which grow, if non-nil,
// returns more than 0 are tested with that grow like in PerformGrow.
func PerformMargin(start, end mgl64.Vec3, tx *world.Tx, box cube.BBox, filter EntityFilter, margin float64, grow func(world.Entity) float64) (hit Result, ok bool) {
	TraverseBlocks(start, end, func(pos cube.Pos) (cont bool) {
		if result, ok := BlockIntercept(pos, tx, tx.Block(pos), start, end); ok {
			hit = result
			end = hit.Position()
			return false
		}
		return true
	})

	dist := math.MaxFloat64
	bb := box.Translate(start).Extend(end.Sub(start))
	entities := tx.EntitiesWithin(bb.Grow(8.0))
	if filter != nil {
		entities = filter(entities)
	}
	for entity := range entities {
		entityBox := entity.H().Type().BBox(entity).Translate(entity.Position())
		if !entityBox.IntersectsWith(bb) {
			continue
		}
		var (
			result EntityResult
			found  bool
		)
		if grow != nil && grow(entity) > 0 {
			result, found = EntityInterceptGrow(entity, start, end, grow(entity))
		} else {
			result, found = entityInterceptMargin(entity, entityBox, start, end, margin)
		}
		if !found {
			continue
		}
		if distance := start.Sub(result.Position()).LenSqr(); distance < dist {
			dist = distance
			hit = result
		}
	}
	return hit, hit != nil
}

// entityInterceptMargin traces the ray against the box of an entity grown by margin.
func entityInterceptMargin(e world.Entity, box cube.BBox, start, end mgl64.Vec3, margin float64) (EntityResult, bool) {
	bb := box.Grow(margin)
	if bboxContains(bb, start) {
		return EntityResult{bb: bb, pos: start, face: cube.FaceUp, entity: e}, true
	}
	r, ok := BBoxIntercept(bb, start, end)
	if !ok {
		return EntityResult{}, false
	}
	return EntityResult{bb: bb, pos: r.Position(), face: r.Face(), entity: e}, true
}
