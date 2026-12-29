package session

import (
	"fmt"
	"math"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// PlayerAuthInputHandler handles the PlayerAuthInput packet.
type PlayerAuthInputHandler struct{}

// RejectedFlyStartOverride, if non-nil, is called whenever a client sends
// InputFlagStartFlying but c.GameMode() doesn't allow flying. Normally this
// path unconditionally sends a corrective SendAbilities, which rebuilds the
// entire ability set from GameMode alone and marks every bit authoritative -
// wiping out any additional ability bits (e.g. NoClip) an application may
// have granted via its own raw UpdateAbilities packet outside of GameMode,
// since dragonfly has no way to know about them. If this override is set and
// returns true, the default SendAbilities correction is skipped so the
// application can send its own replacement instead.
var RejectedFlyStartOverride func(c Controllable) bool

// Handle ...
func (h PlayerAuthInputHandler) Handle(p packet.Packet, s *Session, tx *world.Tx, c Controllable) error {
	pk := p.(*packet.PlayerAuthInput)
	if err := h.handleMovement(pk, s, c); err != nil {
		return err
	}
	return h.handleActions(pk, s, tx, c)
}

// handleMovement handles the movement part of the packet.PlayerAuthInput.
func (h PlayerAuthInputHandler) handleMovement(pk *packet.PlayerAuthInput, s *Session, c Controllable) error {
	yaw, pitch := c.Rotation().Elem()
	pos := c.Position()

	reference := []float64{pitch, yaw, yaw, pos[0], pos[1], pos[2]}
	for i, v := range [...]*float32{&pk.Pitch, &pk.Yaw, &pk.HeadYaw, &pk.Position[0], &pk.Position[1], &pk.Position[2]} {
		f := float64(*v)
		if math.IsNaN(f) || math.IsInf(f, 1) || math.IsInf(f, 0) {
			// Sometimes, the PlayerAuthInput packet is in fact sent with NaN/INF after being teleported (to another
			// world), see #425. For this reason, we don't actually return an error if this happens, because this will
			// result in the player being kicked. Just log it and replace the NaN value with the one we have tracked
			// server-side.
			s.conf.Log.Debug("process packet: PlayerAuthInput: found nan/inf values. assuming server-side values", "pos", fmt.Sprint(pk.Position), "yaw", pk.Yaw, "head-yaw", pk.HeadYaw, "pitch", pk.Pitch)
			*v = float32(reference[i])
		}
	}

	pk.Position = pk.Position.Sub(mgl32.Vec3{0, 1.62}) // Sub the base offset of players from the pos.

	newPos := vec32To64(pk.Position)
	deltaPos, deltaYaw, deltaPitch := newPos.Sub(pos), float64(pk.Yaw)-yaw, float64(pk.Pitch)-pitch

	// The PlayerAuthInput packet is sent every tick, so don't check for teleport if the position and rotation
	// were unchanged.
	if !mgl64.FloatEqual(deltaPos.Len(), 0) || !mgl64.FloatEqual(deltaYaw, 0) || !mgl64.FloatEqual(deltaPitch, 0) {
		if expected := s.teleportPos.Load(); expected != nil {
			if newPos.Sub(*expected).Len() > 1 {
				// The player has moved before it received the teleport packet. Ignore this movement entirely and
				// wait for the client to sync itself back to the server. Once we get a movement that is close
				// enough to the teleport position, we'll allow the player to move around again.
				return nil
			}
			s.teleportPos.Store(nil)
		}
	}

	s.moving = true
	c.Move(deltaPos, deltaYaw, deltaPitch)
	return nil
}

// handleActions handles the actions with the world that are present in the PlayerAuthInput packet.
func (h PlayerAuthInputHandler) handleActions(pk *packet.PlayerAuthInput, s *Session, tx *world.Tx, c Controllable) error {
	if pk.InputData.Load(packet.InputFlagPerformItemInteraction) {
		data, ok := pk.ItemInteractionData.Value()
		if !ok {
			return fmt.Errorf("item interaction flag set without item interaction data")
		}
		if err := h.handleUseItemData(data, s, c); err != nil {
			return err
		}
	}
	if pk.InputData.Load(packet.InputFlagPerformBlockActions) {
		actions, ok := pk.BlockActions.Value()
		if !ok {
			return fmt.Errorf("block actions flag set without block actions")
		}
		if err := h.handleBlockActions(actions, s, c); err != nil {
			return err
		}
	}
	// Auto-Sprint: while it is active, a stop sprint flag from the client is not applied (it only means the sprint
	// key was released or the finger moved on the d-pad). The sprint is re-asserted to the client afterwards.
	autoSprint := h.autoSprintActive(pk, s, c)
	s.ignoreStopSprint = autoSprint
	h.handleInputFlags(pk.InputData, s, c)
	s.ignoreStopSprint = false
	h.applyAutoSprint(pk, s, c, autoSprint)
	if in, ok := c.(interface{ SprintInput(forward float64, startSprint bool) }); ok {
		in.SprintInput(float64(pk.MoveVector[1]), pk.InputData.Load(packet.InputFlagStartSprinting))
	}

	if pk.InputData.Load(packet.InputFlagPerformItemStackRequest) {
		request, ok := pk.ItemStackRequest.Value()
		if !ok {
			return fmt.Errorf("item stack request flag set without item stack request")
		}
		s.inTransaction.Store(true)
		defer s.inTransaction.Store(false)

		// As of 1.18 this is now used for sending item stack requests such as when mining a block.
		sh := s.handlers[packet.IDItemStackRequest].(*ItemStackRequestHandler)
		if err := sh.handleRequest(request, s, tx, c); err != nil {
			// Item stacks being out of sync isn't uncommon, so don't error. Just debug the error and let the
			// revert do its work.
			s.conf.Log.Debug("process packet: PlayerAuthInput: resolve item stack request: " + err.Error())
		}
	}
	return nil
}

// handleInputFlags handles the toggleable input flags set in a PlayerAuthInput packet.
func (h PlayerAuthInputHandler) handleInputFlags(flags protocol.InputFlags, s *Session, c Controllable) {
	wasSneaking := c.Sneaking()
	startingItemUse := flags.Load(packet.InputFlagStartUsingItem)
	if !startingItemUse {
		s.clearShieldUsePending()
	}
	if flags.Load(packet.InputFlagStartSprinting) {
		c.StartSprinting()
	}
	if flags.Load(packet.InputFlagStopSprinting) && !s.ignoreStopSprint {
		c.StopSprinting()
	}
	if sneaking := flags.Load(packet.InputFlagSneaking); sneaking != c.Sneaking() {
		if sneaking {
			c.StartSneaking()
		} else {
			c.StopSneaking()
		}
	}
	if flags.Load(packet.InputFlagStartSwimming) {
		c.StartSwimming()
	}
	if flags.Load(packet.InputFlagStopSwimming) {
		c.StopSwimming()
	}
	if flags.Load(packet.InputFlagStartGliding) {
		c.StartGliding()
	}
	if flags.Load(packet.InputFlagStopGliding) {
		c.StopGliding()
	}
	if flags.Load(packet.InputFlagStartJumping) {
		c.Jump()
	}
	if flags.Load(packet.InputFlagStartCrawling) {
		c.StartCrawling()
	}
	if flags.Load(packet.InputFlagStopCrawling) {
		c.StopCrawling()
	}
	if setter, ok := c.(shieldBlockingInputSetter); ok {
		if down, ok := shieldBlockingInput(flags, wasSneaking, c.Sneaking()); ok {
			setter.SetShieldBlockingInput(down)
			if !down {
				s.clearShieldUsePending()
			}
		}
	}
	if starter, ok := c.(shieldBlockingInputStarter); ok && startingItemUse {
		if starter.StartShieldBlockingInput() {
			s.markShieldUsePending(c)
		}
	}
	if flags.Load(packet.InputFlagMissedSwing) {
		s.swingingArm.Store(true)
		defer s.swingingArm.Store(false)
		c.PunchAir()
	}
	if flags.Load(packet.InputFlagStartFlying) {
		if !c.GameMode().AllowsFlying() {
			if RejectedFlyStartOverride != nil && RejectedFlyStartOverride(c) {
				// Application supplied its own correction; skip the default
				// GameMode-derived one.
			} else {
				s.conf.Log.Debug("process packet: PlayerAuthInput: flying flag enabled while unable to fly")
				s.SendAbilities(c)
			}
		} else {
			c.StartFlying()
		}
	}
	if flags.Load(packet.InputFlagStopFlying) {
		c.StopFlying()
	}
}

// autoSprintMinForward is the minimum forward component of the move vector for Auto-Sprint to start sprinting. It
// is below 1/sqrt(2) so that diagonal keyboard/d-pad input (forward+strafe) still counts, while stick drift and
// light pushes on an analogue stick do not.
const autoSprintMinForward = 0.5

// autoSprintActive reports whether the controllable should currently be kept sprinting by Auto-Sprint. This is the
// case while Auto-Sprint is enabled and the controllable is moving forward. Once it is sprinting this way, it
// also stays active while only strafing (forward input zero, strafe input present), so that sliding a finger from
// the forward button to the left or right button on a touch d-pad does not drop the sprint. Moving backwards,
// standing still, or anything that prevents sprinting (sneaking, swimming, gliding, flying, crawling, using an
// item, being dead) ends it.
func (h PlayerAuthInputHandler) autoSprintActive(pk *packet.PlayerAuthInput, s *Session, c Controllable) bool {
	if !c.AutoSprint() {
		return false
	}
	if pk.InputData.Load(packet.InputFlagSneaking) || c.Swimming() || c.Gliding() || c.Flying() || c.Crawling() || c.Dead() {
		return false
	}
	if u, ok := c.(interface{ UsingItem() bool }); ok && u.UsingItem() {
		return false
	}
	// The X axis of the move vector is the strafe input and the Y axis the forward input.
	strafe, forward := pk.MoveVector[0], pk.MoveVector[1]
	return forward >= autoSprintMinForward || (s.autoSprinting && forward >= 0 && strafe != 0)
}

// applyAutoSprint applies the result of autoSprintActive after the input flags have been handled. While active, it
// starts the sprint if the controllable is not sprinting, and re-sends the sprint state to the client if the client
// reported that it stopped sprinting, as the client otherwise keeps walking. When Auto-Sprint just ended (the
// controllable stopped moving forward or it was disabled) while the sprint is still on, the sprint is stopped.
func (h PlayerAuthInputHandler) applyAutoSprint(pk *packet.PlayerAuthInput, s *Session, c Controllable, active bool) {
	was := s.autoSprinting
	s.autoSprinting = active

	if active {
		if !c.Sprinting() {
			c.StartSprinting()
		} else if pk.InputData.Load(packet.InputFlagStopSprinting) {
			s.ViewEntityState(c)
		}
		return
	}
	if was && c.Sprinting() && !pk.InputData.Load(packet.InputFlagStartSprinting) {
		c.StopSprinting()
	}
}

// shieldBlockingInputSetter sets whether the shield input is held.
type shieldBlockingInputSetter interface {
	SetShieldBlockingInput(down bool)
}

// shieldBlockingInputStarter starts blocking after an item-use input.
type shieldBlockingInputStarter interface {
	StartShieldBlockingInput() bool
}

// shieldBlockingInput derives shield input from the packet's sneak flags. The second return value reports
// whether the flags contain a conclusive update.
func shieldBlockingInput(flags protocol.InputFlags, wasSneaking, sneaking bool) (bool, bool) {
	if flags.Load(packet.InputFlagSneaking) || flags.Load(packet.InputFlagSneakDown) || flags.Load(packet.InputFlagStartSneaking) || flags.Load(packet.InputFlagSneakCurrentRaw) {
		if !wasSneaking && !sneaking {
			return false, false
		}
		return true, true
	}
	if flags.Load(packet.InputFlagStopSneaking) || flags.Load(packet.InputFlagSneakReleasedRaw) {
		return false, true
	}
	return false, false
}

// handleUseItemData handles the protocol.UseItemTransactionData found in a packet.PlayerAuthInput.
func (h PlayerAuthInputHandler) handleUseItemData(data protocol.UseItemTransactionData, s *Session, c Controllable) error {
	s.swingingArm.Store(true)
	defer s.swingingArm.Store(false)

	held, _ := c.HeldItems()
	if !held.Equal(stackToItem(s.br, data.HeldItem.Stack)) {
		s.conf.Log.Debug("process packet: PlayerAuthInput: UseItemTransaction: mismatch between actual held item and client held item")
		return nil
	}
	pos := cube.Pos{int(data.BlockPosition[0]), int(data.BlockPosition[1]), int(data.BlockPosition[2])}

	// Seems like this is only used for breaking blocks at the moment.
	switch data.ActionType {
	case protocol.UseItemActionBreakBlock:
		c.BreakBlock(pos)
	default:
		return fmt.Errorf("unhandled UseItem ActionType for PlayerAuthInput packet %v", data.ActionType)
	}
	return nil
}

// handleBlockActions handles a slice of protocol.PlayerBlockAction present in a PlayerAuthInput packet.
func (h PlayerAuthInputHandler) handleBlockActions(a []protocol.PlayerBlockAction, s *Session, c Controllable) error {
	for _, action := range a {
		if err := handlePlayerAction(action.Action, action.Face, action.BlockPos, selfEntityRuntimeID, s, c); err != nil {
			return err
		}
	}
	return nil
}
