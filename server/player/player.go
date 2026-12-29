package player

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/block/cube/trace"
	"github.com/df-mc/dragonfly/server/block/model"
	"github.com/df-mc/dragonfly/server/cmd"
	"github.com/df-mc/dragonfly/server/entity"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/event"
	"github.com/df-mc/dragonfly/server/item"
	"github.com/df-mc/dragonfly/server/item/enchantment"
	"github.com/df-mc/dragonfly/server/item/inventory"
	"github.com/df-mc/dragonfly/server/item/recipe"
	"github.com/df-mc/dragonfly/server/player/bossbar"
	"github.com/df-mc/dragonfly/server/player/chat"
	"github.com/df-mc/dragonfly/server/player/debug"
	"github.com/df-mc/dragonfly/server/player/dialogue"
	"github.com/df-mc/dragonfly/server/player/form"
	"github.com/df-mc/dragonfly/server/player/hud"
	"github.com/df-mc/dragonfly/server/player/input"
	"github.com/df-mc/dragonfly/server/player/scoreboard"
	"github.com/df-mc/dragonfly/server/player/skin"
	"github.com/df-mc/dragonfly/server/player/title"
	"github.com/df-mc/dragonfly/server/session"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/particle"
	"github.com/df-mc/dragonfly/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"golang.org/x/text/language"
)

type playerData struct {
	xuid              string
	locale            language.Tag
	nameTag, scoreTag string
	alwaysShowNameTag bool
	absorptionHealth  float64
	scale             float64

	gameMode world.GameMode
	skin     skin.Skin
	s        *session.Session
	h        Handler

	inv, offHand, enderChest, ui *inventory.Inventory
	armour                       *inventory.Armour
	heldSlot                     *uint32

	sneaking, sprinting, swimming, gliding, crawling, flying,
	invisible, immobile, onGround, usingItem bool
	shield shieldState

	sleeping bool
	sleepPos cube.Pos

	usingSince time.Time

	glideTicks   int64
	fireTicks    int64
	fallDistance float64

	// See NegateFallDamageAbove for the fall damage negation after a wind charge burst.
	// swapFrom and swapAt hold the item that was in the main hand before the
	// last hotbar slot change and when it happened. They implement attribute
	// swapping, see AttributeSwapEnabled.
	swapFrom item.Stack
	swapAt   time.Time
	// swapAxeAt is the last time that the player switched away from an axe, see
	// ShieldSwapWindow.
	swapAxeAt time.Time
	// lungeAt, lungeSlot, lungeLevel and lungeCharged describe the last lunge of
	// the player: when it happened, the hotbar slot of the spear, the level of
	// the Lunge enchantment and whether the lunge actually cost exhaustion. They
	// implement lunge swapping, see LungeSwapWindow.
	lungeAt      time.Time
	lungeSlot    int
	lungeLevel   int
	lungeCharged bool

	// reachSwapSpear and reachSwapAt hold the spear that the player switched away
	// from last and when they did. They implement reach swapping, see
	// ReachSwapWindow.
	reachSwapSpear item.Stack
	reachSwapAt    time.Time

	// lastGlideVel and lastGlideAt store the horizontal velocity and timestamp
	// of the last tick the player was gliding with an elytra, used for elytra
	// bouncing.
	lastGlideVel mgl64.Vec3
	lastGlideAt  time.Time

	// velAge is the number of ticks since the last movement packet was handled. It is used to
	// expire data.Vel once a client stops sending movement, see Tick.
	velAge int
	// prevOnGround is whether the player was on the ground before the last movement packet. It
	// selects the friction used in clientMotion.
	prevOnGround bool
	// motionOverride is the motion last sent to the client by AddImpulse, valid while
	// hasMotionOverride is set. It lets several impulses in a short time stack instead of each
	// replacing the previous one. motionOverrideAge counts the ticks since it was set.
	motionOverride    mgl64.Vec3
	hasMotionOverride bool
	motionOverrideAge int

	// fallImpact, fallImpactY and fallGraceUntil implement Java's current impulse context: after a wind
	// charge burst or a mace smash, fall damage is only dealt for the part of the fall below fallImpactY. The
	// context ends on landing (once the grace period is over), see NegateFallDamageAbove.
	fallImpact     bool
	fallImpactY    float64
	fallGraceUntil time.Time

	breathing         bool
	airSupplyTicks    int
	maxAirSupplyTicks int

	cooldowns       map[string]time.Time
	spearChargeHits map[uuid.UUID]time.Time

	speed               float64
	flightSpeed         float64
	verticalFlightSpeed float64

	health     *entity.HealthManager
	experience *entity.ExperienceManager
	effects    *entity.EffectManager

	lastXPPickup *time.Time

	lastDamage  float64
	immuneUntil time.Time

	java javaState
	// botMotion is the throw motion of a player without a session, see SetThrowMotion.
	botMotion mgl64.Vec3

	deathPos       *mgl64.Vec3
	deathDimension world.Dimension

	enchantSeed int64

	mc           *entity.MovementComputer
	portalTravel *entity.PortalTravelComputer

	collidedVertically, collidedHorizontally bool

	breaking          bool
	breakingPos       cube.Pos
	breakingFace      cube.Face
	lastBreakDuration time.Duration

	breakCounter uint32

	hunger *hungerManager

	once sync.Once

	prevWorld *world.World

	// fakeSpectating is set to true while the player is in the server-side
	// "fake spectator" state (noclip, invisible, still in Survival game mode).
	// It satisfies the world.FakeSpectator interface so projectiles and melee
	// attacks pass straight through without needing to touch GameMode.
	fakeSpectating atomic.Bool

	// autoSprint is true if the player has Auto-Sprint enabled. See SetAutoSprint.
	autoSprint atomic.Bool
}

// Player is an implementation of a player entity. It has methods that implement the behaviour that players
// need to play in the world.
type Player struct {
	tx     *world.Tx
	handle *world.EntityHandle
	data   *world.EntityData
	*playerData
}

func (p *Player) H() *world.EntityHandle {
	return p.handle
}

func (p *Player) Tx() *world.Tx {
	return p.tx
}

// Name returns the username of the player. If the player is controlled by a client, it is the username of
// the client. (Typically the XBOX Live name)
func (p *Player) Name() string {
	// TODO: This isn't correct, this will change if the nametag changes.
	return p.data.Name
}

// UUID returns the UUID of the player. This UUID will remain consistent with an XBOX Live account, and will,
// unlike the name of the player, never change.
// It is therefore recommended using the UUID over the name of the player. Additionally, it is recommended to
// use the UUID over the XUID because of its standard format.
func (p *Player) UUID() uuid.UUID {
	return p.handle.UUID()
}

// XUID returns the XBOX Live user ID of the player. It will remain consistent with the XBOX Live account,
// and will not change in the lifetime of an account.
// The XUID is a number that can be parsed as an int64. No more information on what it represents is
// available, and the UUID should be preferred.
// The XUID returned is empty if the Player is not connected to a network session or if the Player is not
// authenticated with XBOX Live.
func (p *Player) XUID() string {
	return p.xuid
}

// IsFakeSpectating satisfies the world.FakeSpectator interface. It returns true
// while the player is in the server-side fake-spectate state (noclip, invisible,
// still in Survival game mode). While true, projectiles and melee attacks will
// pass through this player as if they were a true spectator.
func (p *Player) IsFakeSpectating() bool {
	return p.fakeSpectating.Load()
}

// SetFakeSpectating marks or unmarks the player as a fake spectator. Call with
// true when entering fake-spectate mode and false when leaving it.
// This is goroutine-safe.
func (p *Player) SetFakeSpectating(v bool) {
	p.fakeSpectating.Store(v)
}

// DeviceID returns the device ID of the player. If the Player is not connected to a network session, an empty string is
// returned. Otherwise, the device ID the network session sent in the ClientData is returned.
func (p *Player) DeviceID() string {
	if p.session() == session.Nop {
		return ""
	}
	return string(p.session().ClientData().DeviceID)
}

// DeviceModel returns the device model of the player. If the Player is not connected to a network session, an empty
// string is returned. Otherwise, the device model the network session sent in the ClientData is returned.
func (p *Player) DeviceModel() string {
	if p.session() == session.Nop {
		return ""
	}
	return p.session().ClientData().DeviceModel
}

// SelfSignedID returns the self-signed ID of the player. If the Player is not connected to a network session, an empty
// string is returned. Otherwise, the self-signed ID the network session sent in the ClientData is returned.
func (p *Player) SelfSignedID() string {
	if p.session() == session.Nop {
		return ""
	}
	return p.session().ClientData().SelfSignedID
}

func (p *Player) DeviceOS() protocol.DeviceOS {
	if p.session() == session.Nop {
		return protocol.DeviceUnknown
	}
	return p.session().ClientData().DeviceOS
}

// Addr returns the net.Addr of the Player. If the Player is not connected to a network session, nil is returned.
func (p *Player) Addr() net.Addr {
	if p.session() == session.Nop {
		return nil
	}
	return p.session().Addr()
}

// Skin returns the skin that a player is currently using. This skin will be visible to other players
// that the player is shown to.
// If the player was not connected to a network session, a default skin will be set.
func (p *Player) Skin() skin.Skin {
	return p.skin
}

// SetSkin changes the skin of the player. This skin will be visible to other players that the player
// is shown to.
func (p *Player) SetSkin(skin skin.Skin) {
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleSkinChange(ctx, &skin); ctx.Cancelled() {
		p.session().ViewSkin(p)
		return
	}
	p.skin = skin
	for _, v := range p.viewers() {
		v.ViewSkin(p)
	}
}

// Locale returns the language and locale of the Player, as selected in the Player's settings.
func (p *Player) Locale() language.Tag {
	return p.locale
}

// Handle changes the current Handler of the player. As a result, events called by the player will call
// handlers of the Handler passed.
// Handle sets the player's Handler to NopHandler if nil is passed.
func (p *Player) Handle(h Handler) {
	if h == nil {
		h = NopHandler{}
	}
	p.h = h
}

// Message sends a formatted message to the player. The message is formatted following the rules of
// fmt.Sprintln, however the newline at the end is not written.
func (p *Player) Message(a ...any) {
	p.session().SendMessage(format(a))
}

// Messagef sends a formatted message using a specific format to the player. The message is formatted
// according to the fmt.Sprintf formatting rules.
func (p *Player) Messagef(f string, a ...any) {
	p.session().SendMessage(fmt.Sprintf(f, a...))
}

// Messaget sends a translatable message to a player and parameterises it using
// the arguments passed. Messaget panics if an incorrect amount of arguments
// is passed.
func (p *Player) Messaget(t chat.Translation, a ...any) {
	p.session().SendTranslation(t, p.locale, a)
}

// SendPopup sends a formatted popup to the player. The popup is shown above the hotbar of the player and
// overwrites/is overwritten by the name of the item equipped.
// The popup is formatted following the rules of fmt.Sprintln without a newline at the end.
func (p *Player) SendPopup(a ...any) {
	p.session().SendPopup(format(a))
}

// SendTip sends a tip to the player. The tip is shown in the middle of the screen of the player.
// The tip is formatted following the rules of fmt.Sprintln without a newline at the end.
func (p *Player) SendTip(a ...any) {
	p.session().SendTip(format(a))
}

// SendJukeboxPopup sends a formatted jukebox popup to the player. This popup is shown above the hotbar of the player.
// The popup is close to the position of an action bar message and the text has no background.
func (p *Player) SendJukeboxPopup(a ...any) {
	p.session().SendJukeboxPopup(format(a))
}

// SendToast sends a toast to the player. This toast is shown at the top of the screen, similar to achievements or pack
// loading.
func (p *Player) SendToast(title, message string) {
	p.session().SendToast(title, message)
}

// SendMapData sends the pixels of the map with the ID passed to the player. pixels must hold exactly 128*128
// colours, row by row.
func (p *Player) SendMapData(id int64, pixels []color.RGBA) {
	p.session().SendMapData(id, pixels)
}

// impulseGrace is the time after a wind charge burst or a mace smash during which the impulse context can't be
// ended by touching the ground, like Java's 40 tick currentImpulseContextResetGraceTime.
const impulseGrace = 40 * time.Second / 20

// NegateFallDamageAbove negates the fall damage the player takes for the part of its fall that happens above the
// height y. This mirrors Java's setIgnoreFallDamageFromCurrentImpulse(true, pos), which wind charge bursts and mace
// smashes use: the fall distance of the player keeps accumulating, so a mace smash is still possible, but landing at
// or above y deals no fall damage. It also starts a grace period of 40 ticks during which touching the ground doesn't
// end the negation. Otherwise it ends when the player lands, the next time the player touches the ground after the
// grace period, enters a liquid or teleports.
func (p *Player) NegateFallDamageAbove(y float64) {
	p.fallImpact, p.fallImpactY = true, y
	if until := time.Now().Add(impulseGrace); until.After(p.fallGraceUntil) {
		p.fallGraceUntil = until
	}
}

// ClearFallGrace ends the grace period of the fall damage negation of NegateFallDamageAbove without ending the
// negation itself. Java does this for every explosion that isn't caused by a wind charge, such as the one of Wind
// Burst: setIgnoreFallDamageFromCurrentImpulse(false, ...).
func (p *Player) ClearFallGrace() {
	p.fallGraceUntil = time.Time{}
}

// resetImpulseContext ends the negation of fall damage.
func (p *Player) resetImpulseContext() {
	p.fallImpact = false
	p.fallGraceUntil = time.Time{}
}

// tryResetImpulseContext ends the negation of fall damage unless the grace period is still running.
func (p *Player) tryResetImpulseContext() {
	if !time.Now().Before(p.fallGraceUntil) {
		p.resetImpulseContext()
	}
}

// ExplosionKnockbackResistance returns the fraction (0-1) of the knockback of explosions the player resists, like
// Java's explosion_knockback_resistance attribute: Blast Protection adds 0.15 per level on every piece of armour.
func (p *Player) ExplosionKnockbackResistance() float64 {
	sum := 0.0
	for _, it := range p.Armour().Items() {
		if e, ok := it.Enchantment(enchantment.BlastProtection); ok {
			sum += 0.15 * float64(e.Level())
		}
	}
	return min(sum, 1)
}

// ResetFallDistance resets the player's fall distance.
func (p *Player) ResetFallDistance() {
	p.fallDistance = 0
}

// FallDistance returns the player's fall distance.
func (p *Player) FallDistance() float64 {
	return p.fallDistance
}

// SendTitle sends a title to the player. The title may be configured to change the duration it is displayed
// and the text it shows.
// If non-empty, the subtitle is shown in a smaller font below the title. The same counts for the action text
// of the title, which is shown in a font similar to that of a tip/popup.
func (p *Player) SendTitle(t title.Title) {
	p.session().SetTitleDurations(t.FadeInDuration(), t.Duration(), t.FadeOutDuration())
	if t.Text() != "" || t.Subtitle() != "" {
		p.session().SendTitle(t.Text())
		if t.Subtitle() != "" {
			p.session().SendSubtitle(t.Subtitle())
		}
	}
	if t.ActionText() != "" {
		p.session().SendActionBarMessage(t.ActionText())
	}
}

// SendScoreboard sends a scoreboard to the player. The scoreboard will be present indefinitely until removed
// by the caller.
// SendScoreboard may be called at any time to change the scoreboard of the player.
func (p *Player) SendScoreboard(scoreboard *scoreboard.Scoreboard) {
	p.session().SendScoreboard(scoreboard)
}

// RemoveScoreboard removes any scoreboard currently present on the screen of the player. Nothing happens if
// the player has no scoreboard currently active.
func (p *Player) RemoveScoreboard() {
	p.session().RemoveScoreboard()
}

// SendBossBar sends a boss bar to the player, so that it will be shown indefinitely at the top of the
// player's screen.
// The boss bar may be removed by calling Player.RemoveBossBar().
func (p *Player) SendBossBar(bar bossbar.BossBar) {
	p.session().SendBossBar(bar.Text(), bar.Colour().Uint8(), bar.HealthPercentage())
}

// RemoveBossBar removes any boss bar currently active on the player's screen. If no boss bar is currently
// present, nothing happens.
func (p *Player) RemoveBossBar() {
	p.session().RemoveBossBar()
}

// Chat writes a message in the global chat (chat.Global). The message is prefixed with the name of the
// player and is formatted following the rules of fmt.Sprintln.
func (p *Player) Chat(msg ...any) {
	message := format(msg)
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleChat(ctx, &message); ctx.Cancelled() {
		return
	}
	_, _ = fmt.Fprintf(chat.Global, "<%v> %v\n", p.Name(), message)
}

// ExecuteCommand executes a command passed as the player. If the command could not be found, or if the usage
// was incorrect, an error message is sent to the player. This message should start with a "/" for the command to be
// recognised.
func (p *Player) ExecuteCommand(commandLine string) {
	if p.Dead() {
		return
	}
	args := strings.Split(commandLine, " ")

	name, ok := strings.CutPrefix(args[0], "/")
	if !ok {
		return
	}

	command, ok := cmd.ByAlias(name)
	if !ok {
		o := &cmd.Output{}
		o.Errort(cmd.MessageUnknown, name)
		p.SendCommandOutput(o)
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleCommandExecution(ctx, command, args[1:]); ctx.Cancelled() {
		return
	}
	command.Execute(strings.Join(args[1:], " "), p, p.tx)
}

// Transfer transfers the player to a server at the address passed. If the address could not be resolved, an
// error is returned. If it is returned, the player is closed and transferred to the server.
func (p *Player) Transfer(address string) error {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return err
	}

	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleTransfer(ctx, addr); ctx.Cancelled() {
		return nil
	}
	p.session().Transfer(addr.IP, addr.Port)
	return nil
}

// SendCommandOutput sends the output of a command to the player.
func (p *Player) SendCommandOutput(output *cmd.Output) {
	p.session().SendCommandOutput(output, p.locale)
}

// SendDialogue sends an NPC dialogue to the player, using the entity passed as the entity that the dialogue
// is shown for. Dialogues can be sent on top of each other without the other closing, making it possible
// to have non-flashing transitions between menus compared to forms. The player can either press one of the
// buttons or close the dialogue. It is impossible for a dialogue to have any more than 6 buttons.
func (p *Player) SendDialogue(d dialogue.Dialogue, e world.Entity) {
	p.session().SendDialogue(d, e)
}

// CloseDialogue closes the player's currently open dialogue, if any. If the dialogue's Submittable implements
// dialogue.Closer, the Close method of the Submittable is called after the client acknowledges the closing
// of the dialogue.
func (p *Player) CloseDialogue() {
	p.session().CloseDialogue()
}

// SendForm sends a form to the player for the client to fill out. Once the client fills it out, the Submit
// method of the form will be called.
// Note that the client may also close the form instead of filling it out, which will result in the form not
// having its Submit method called at all. Forms should never depend on the player actually filling out the
// form.
func (p *Player) SendForm(f form.Form) {
	p.session().SendForm(f)
}

// CloseForm closes any forms that the player currently has open. If the player has no forms open, nothing
// happens.
func (p *Player) CloseForm() {
	p.session().CloseForm()
}

// ShowCoordinates enables the vanilla coordinates for the player.
func (p *Player) ShowCoordinates() {
	p.session().EnableCoordinates(true)
}

// HideCoordinates disables the vanilla coordinates for the player.
func (p *Player) HideCoordinates() {
	p.session().EnableCoordinates(false)
}

// SendTime sets the client-side time of day for the player. If custom is true, periodic world time updates won't override it.
func (p *Player) SendTime(time int, custom ...bool) {
	if p.session() != session.Nop {
		isCustom := true
		if len(custom) > 0 {
			isCustom = custom[0]
		}
		p.session().SendTime(time, isCustom)
	}
}

// SendTimeCycle controls whether the daylight cycle progresses client-side for the player.
func (p *Player) SendTimeCycle(doDayLightCycle bool) {
	if p.session() != session.Nop {
		p.session().ViewTimeCycle(doDayLightCycle)
	}
}

// SendWeather sets the client-side weather for the player. If custom is true, periodic world weather updates won't override it.
func (p *Player) SendWeather(raining, thunder bool, custom ...bool) {
	if p.session() != session.Nop {
		isCustom := true
		if len(custom) > 0 {
			isCustom = custom[0]
		}
		p.session().SendWeather(raining, thunder, isCustom)
	}
}

// EnableInstantRespawn enables the vanilla instant respawn for the player.
func (p *Player) EnableInstantRespawn() {
	p.session().EnableInstantRespawn(true)
}

// DisableInstantRespawn disables the vanilla instant respawn for the player.
func (p *Player) DisableInstantRespawn() {
	p.session().EnableInstantRespawn(false)
}

// SetNameTag changes the name tag displayed over the player in-game. Changing the name tag does not change
// the player's name in, for example, the player list or the chat.
func (p *Player) SetNameTag(name string) {
	p.nameTag = name
	p.updateState()
}

// NameTag returns the current name tag of the Player as shown in-game. It can be changed using SetNameTag.
func (p *Player) NameTag() string {
	return p.nameTag
}

// SetAlwaysShowNameTag changes whether the name tag of the player is shown at all distances instead of only
// when the player is looked at from up close. By default, the name tag is always shown.
func (p *Player) SetAlwaysShowNameTag(alwaysShow bool) {
	p.alwaysShowNameTag = alwaysShow
	p.updateState()
}

// AlwaysShowNameTag returns whether the name tag of the player is shown at all distances. It can be changed
// using SetAlwaysShowNameTag.
func (p *Player) AlwaysShowNameTag() bool {
	return p.alwaysShowNameTag
}

// SetScoreTag changes the score tag displayed over the player in-game. The score tag is displayed under the player's
// name tag.
func (p *Player) SetScoreTag(a ...any) {
	tag := format(a)
	p.scoreTag = tag
	p.updateState()
}

// ScoreTag returns the current score tag of the player. It can be changed using SetScoreTag and by default is empty.
func (p *Player) ScoreTag() string {
	return p.scoreTag
}

// SetSpeed sets the speed of the player. The value passed is the blocks/tick speed that the player will then
// obtain.
func (p *Player) SetSpeed(speed float64) {
	p.speed = speed
	p.session().SendSpeed(speed)
}

// Speed returns the speed of the player, returning a value that indicates the blocks/tick speed. The default
// speed of a player is 0.1.
func (p *Player) Speed() float64 {
	return p.speed
}

// SetFlightSpeed sets the flight speed of the player. The value passed represents the base speed, which is
// multiplied by 10 to obtain the actual blocks/tick speed that the player will then obtain while flying.
func (p *Player) SetFlightSpeed(flightSpeed float64) {
	p.flightSpeed = flightSpeed
	p.session().SendAbilities(p)
}

// FlightSpeed returns the flight speed of the player, with the value representing the base speed. The actual
// blocks/tick speed is this value multiplied by 10. The default flight speed of a player is 0.05, which
// corresponds to 0.5 blocks/tick.
func (p *Player) FlightSpeed() float64 {
	return p.flightSpeed
}

// SetVerticalFlightSpeed sets the flight speed of the player on the Y axis. The value passed represents the
// base speed, which is the blocks/tick speed that the player will obtain while flying.
func (p *Player) SetVerticalFlightSpeed(flightSpeed float64) {
	p.verticalFlightSpeed = flightSpeed
	p.session().SendAbilities(p)
}

// VerticalFlightSpeed returns the flight speed of the player on the Y axis, with the value representing the
// base speed. The default vertical flight speed of a player is 1.0, which corresponds to 1 block/tick.
func (p *Player) VerticalFlightSpeed() float64 {
	return p.verticalFlightSpeed
}

// Health returns the current health of the player. It will always be lower than Player.MaxHealth().
func (p *Player) Health() float64 {
	return p.health.Health()
}

// MaxHealth returns the maximum amount of health that a player may have. The MaxHealth will always be higher
// than Player.Health().
func (p *Player) MaxHealth() float64 {
	return p.health.MaxHealth()
}

// SetMaxHealth sets the maximum health of the player. If the current health of the player is higher than the
// new maximum health, the health is set to the new maximum.
// SetMaxHealth panics if the max health passed is 0 or lower.
func (p *Player) SetMaxHealth(health float64) {
	p.health.SetMaxHealth(health)
	p.session().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
}

// addHealth adds health to the player's current health.
func (p *Player) addHealth(health float64) {
	p.health.AddHealth(health)
	p.session().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
}

// Heal heals the entity for a given amount of health. The source passed
// represents the cause of the healing, for example entity.FoodHealingSource if
// the entity healed by having a full food bar. If the health added to the
// original health exceeds the entity's max health, Heal will not add the full
// amount. If the health passed is negative, Heal will not do anything.
// Heal returns the amount of health regenerated.
func (p *Player) Heal(health float64, source world.HealingSource) float64 {
	if p.Dead() || health < 0 || !p.GameMode().AllowsTakingDamage() {
		return 0
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleHeal(ctx, &health, source); ctx.Cancelled() {
		return 0
	}
	oldHealth := p.Health()
	p.addHealth(health)
	return p.Health() - oldHealth
}

// updateFallState is called to update the entities falling state.
func (p *Player) updateFallState(distanceThisTick float64) {
	switch {
	case p.OnGround():
		p.fallDistance -= distanceThisTick
		if p.fallImpact && p.fallDistance > 0 {
			// Fall damage is only dealt for the part of the fall that happened below the height of the impulse.
			effective := min(p.fallDistance, p.fallImpactY-p.Position()[1])
			p.fallDistance = max(effective, 0)
			if effective <= 0 {
				p.resetImpulseContext()
			}
		}
		// Landing while gliding with an elytra never deals fall damage.
		if p.fallDistance > 3 && !p.gliding {
			p.fall(p.fallDistance)
		}
		p.ResetFallDistance()
		p.tryResetImpulseContext()
	case distanceThisTick < 0 && distanceThisTick < p.fallDistance:
		p.fallDistance -= distanceThisTick
	default:
		p.ResetFallDistance()
		if p.inLiquid() {
			p.tryResetImpulseContext()
		}
	}
}

// fall is called when a falling entity hits the ground.
func (p *Player) fall(distance float64) {
	if pos, lander, ok := p.landedOn(); ok {
		lander.EntityLand(pos, p.tx, p, &distance)
	}
	dmg := distance - 3
	if boost, ok := p.Effect(effect.JumpBoost); ok {
		dmg -= float64(boost.Level())
	}
	if dmg < 0.5 {
		return
	}
	p.Hurt(math.Ceil(dmg), entity.FallDamageSource{})
}

// landedOn returns the first block.EntityLander the Player came to rest on, along with its position.
func (p *Player) landedOn() (cube.Pos, block.EntityLander, bool) {
	low, high := p.blocksUnder()
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			pos := cube.Pos{x, low[1], z}
			if lander, ok := p.tx.Block(pos).(block.EntityLander); ok {
				return pos, lander, true
			}
		}
	}
	return cube.Pos{}, nil, false
}

// blocksUnder returns the corners of the range of block positions directly below the Player. Every block in that range
// is one the Player stands on: the Player is narrower than a block, so it may rest on the edge of one with its centre
// over the block beside it, and looking only below its centre would miss the block it is actually standing on.
func (p *Player) blocksUnder() (low, high cube.Pos) {
	box := Type.BBox(p).Translate(p.Position())
	// The Y is taken from the box itself, while the horizontal range is taken from a slightly smaller box so that a
	// Player resting exactly on the boundary between two blocks does not reach into the column beside the one it
	// stands on.
	y := int(math.Floor(box.Min()[1] - 0.0001))
	horizontal := box.Grow(-0.0001)
	low, high = cube.PosFromVec3(horizontal.Min()), cube.PosFromVec3(horizontal.Max())
	low[1], high[1] = y, y
	return low, high
}

// TotemPopped, if set, is called every time a Totem of Undying is actually
// consumed by Hurt, i.e. after absorption has been subtracted, the damage
// source has been checked with IgnoreTotem, and the totem has been removed
// from the player's hand. Callers get an exact 1:1 count of real pops instead
// of having to guess from the damage passed to Handler.HandleHurt, which is
// called before absorption is applied and so cannot tell whether a hit would
// really have been lethal. The callback runs inside the player's transaction
// and must not block or call back into the world.
var TotemPopped func(p *Player, src world.DamageSource)

// Hurt hurts the player for a given amount of damage. The source passed
// represents the cause of the damage, for example entity.AttackDamageSource if
// the player is attacked by another entity. If the final damage exceeds the
// health that the player currently has, the player is killed and will have to
// respawn.
// If the damage passed is negative, Hurt will not do anything. Hurt returns the
// final damage dealt to the Player and a result describing the outcome.
func (p *Player) Hurt(dmg float64, src world.DamageSource) (float64, world.HurtResult) {
	if _, ok := p.Effect(effect.FireResistance); (ok && src.Fire()) || p.Dead() || !p.GameMode().AllowsTakingDamage() || dmg < 0 {
		return 0, world.HurtIgnored
	}
	totalDamage := p.FinalDamageFrom(dmg, src)
	damageLeft := totalDamage

	immune := time.Now().Before(p.immuneUntil)
	java := javaCombat(p)
	// armourDamage is the damage before armour that the armour of a Java player wears down by.
	armourDamage := dmg
	if java && immune {
		armourDamage = dmg - p.java.lastRawDamage
	}
	if immune {
		if java {
			// Java compares the damage before armour and applies the armour to the difference.
			damageLeft = 0
			if dmg > p.java.lastRawDamage {
				damageLeft = p.FinalDamageFrom(dmg-p.java.lastRawDamage, src)
			}
		} else {
			damageLeft -= p.lastDamage
		}
	}
	// differenceHit is a stronger hit inside the immunity window of Java: it does not restart the window.
	differenceHit := java && immune

	immunity := time.Second / 2
	damageBeforeHandler := damageLeft
	if immune && damageLeft <= 0 {
		if info, ok := shieldBlockInfo(src); ok && info.BlockWhenImmune && p.blockDamageWithShield(dmg, src, info) {
			return 0, world.HurtBlocked
		}
		return 0, world.HurtIgnored
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleHurt(ctx, &damageLeft, immune, &immunity, src); ctx.Cancelled() {
		return 0, world.HurtCancelled
	}
	// Handlers run first so damage they cancel or reduce to zero does not consume a shield.
	if info, ok := shieldBlockInfo(src); ok {
		if shieldShouldBlockDamage(dmg, damageBeforeHandler, damageLeft, info) && p.blockDamageWithShield(dmg, src, info) {
			if java && !immune {
				// A blocked hit starts the immunity window too, with no damage to compare against.
				p.setAttackImmunity(immunity, 0)
				p.java.lastRawDamage = 0
			}
			return 0, world.HurtBlocked
		}
	}
	// Java's Player.hurtServer ignores a hit of 0 damage, such as a snowball: it starts no immunity window. The hit
	// is still accepted, so that the knockback some modes give such projectiles applies.
	zero := java && dmg <= 0
	if differenceHit {
		p.lastDamage = totalDamage
		p.java.differenceHitTick = p.tx.CurrentTick()
	} else if !zero {
		p.setAttackImmunity(immunity, totalDamage)
	}
	p.java.differenceHit = differenceHit
	if !zero {
		p.java.lastRawDamage = dmg
	}

	if a := p.Absorption(); a > 0 {
		remaining := a - damageLeft
		p.SetAbsorption(remaining)
		damageLeft = max(0, damageLeft-a)
		if _, exists := p.Effect(effect.Absorption); exists && remaining <= 0 {
			p.RemoveEffect(effect.Absorption)
		}
	}

	if java {
		// Java wears down armour and exhausts before it looks for a totem.
		p.javaHurtCost(armourDamage, damageLeft, src)
	}

	if p.Health()-damageLeft <= mgl64.Epsilon && !src.IgnoreTotem() {
		hand, offHand := p.HeldItems()
		// Java looks at the main hand first.
		if _, ok := hand.Item().(item.Totem); ok {
			p.applyTotemEffects()
			p.SetHeldItems(hand.Grow(-1), offHand)
			if TotemPopped != nil {
				TotemPopped(p, src)
			}
			return 0, world.HurtIgnored
		} else if _, ok := offHand.Item().(item.Totem); ok {
			p.applyTotemEffects()
			p.SetHeldItems(hand, offHand.Grow(-1))
			if TotemPopped != nil {
				TotemPopped(p, src)
			}
			return 0, world.HurtIgnored
		}
	}

	p.addHealth(-damageLeft)

	if src.ReducedByArmour() {
		if !java {
			p.Exhaust(0.1)
			p.Armour().Damage(dmg, p.damageItem)
		}

		var origin world.Entity
		if s, ok := src.(entity.AttackDamageSource); ok {
			origin = s.Attacker
		} else if s, ok := src.(entity.ProjectileDamageSource); ok {
			origin = s.Owner
		}
		if l, ok := origin.(entity.Living); ok {
			if thornsDmg := p.Armour().ThornsDamage(p.damageItem); thornsDmg > 0 {
				l.Hurt(thornsDmg, enchantment.ThornsDamageSource{Owner: p})
			}
		}
	}

	pos := p.Position()
	if !differenceHit {
		for _, viewer := range p.viewers() {
			viewer.ViewEntityAction(p, entity.HurtAction{})
		}
	}
	if src.Fire() {
		p.tx.PlaySound(pos, sound.Burning{})
	} else if _, ok := src.(entity.DrowningDamageSource); ok {
		p.tx.PlaySound(pos, sound.Drowning{})
	}

	p.Wake()

	if p.Dead() {
		p.kill(src)
	}
	return totalDamage, world.HurtAccepted
}

// applyTotemEffects is an unexported function that is used to handle totem effects.
func (p *Player) applyTotemEffects() {
	p.java.totemPops++
	// Java (DeathProtection) leaves 1 health point and clears every effect before adding its own.
	p.addHealth(1 - p.Health())
	for _, e := range p.Effects() {
		p.RemoveEffect(e.Type())
	}

	p.AddEffect(effect.New(effect.Regeneration, 2, time.Second*45))
	p.AddEffect(effect.New(effect.FireResistance, 1, time.Second*40))
	p.AddEffect(effect.New(effect.Absorption, 2, time.Second*5))

	p.tx.PlaySound(p.Position(), sound.Totem{})

	for _, viewer := range p.viewers() {
		viewer.ViewEntityAction(p, entity.TotemUseAction{})
	}
}

// FinalDamageFrom resolves the final damage received by the player if it is attacked by the source passed
// with the damage passed. FinalDamageFrom takes into account things such as the armour worn and the
// enchantments on the individual pieces.
// The damage returned will be at the least 0.
func (p *Player) FinalDamageFrom(dmg float64, src world.DamageSource) float64 {
	dmg = max(dmg, 0)
	if javaCombat(p) {
		src = javaDamageSource(src)
	}

	dmg -= p.Armour().DamageReduction(dmg, src)
	if res, ok := p.Effect(effect.Resistance); ok {
		dmg *= effect.Resistance.Multiplier(src, res.Level())
	}
	return dmg
}

// Explode applies explosion damage and Java-parity knockback to the player.
func (p *Player) Explode(src world.ExplosionSource, impact float64) {
	if p.Dead() || !p.GameMode().HasCollision() || p.IsFakeSpectating() {
		return
	}
	explosionPos := src.Position()
	// An explosion other than that of a wind charge ends the fall damage grace of a burst right away.
	p.ClearFallGrace()
	// Java Edition (ExplosionDamageCalculator#getEntityDamageAmount) doesn't round the damage down.
	immuneBefore := time.Now().Before(p.immuneUntil)
	_, result := p.Hurt((impact*impact+impact)*3.5*src.Size()*2+1, entity.ExplosionDamageSource{Source: src})
	if !p.GameMode().AllowsTakingDamage() && p.Flying() {
		return
	}
	dir := entity.EyePosition(p).Sub(explosionPos)
	if l := dir.Len(); l > 1e-4 {
		dir = dir.Mul(1 / l)
	} else {
		dir = mgl64.Vec3{}
	}
	knockback := dir.Mul(impact * (1.0 - p.ExplosionKnockbackResistance()))
	if javaCombat(p) && !immuneBefore && !result.Blocked() && time.Now().Before(p.immuneUntil) {
		// A full hit makes Java's server send the velocity it holds, after the explosion packet: it replaces the
		// motion of the client (LivingEntity.markHurt, ServerEntity.sendChanges).
		p.java.motion = p.JavaMotion().Add(knockback)
		p.applyKnockbackVelocity(p.java.motion)
		return
	}
	// Like Java's pushFromExplosion, the knockback is added to the motion the client has right now.
	p.AddImpulse(knockback)
}

// SetAbsorption sets the absorption health of a player. This extra health shows as golden hearts and do not
// actually increase the maximum health. Once the hearts are lost, they will not regenerate.
// Nothing happens if a negative number is passed.
func (p *Player) SetAbsorption(health float64) {
	p.absorptionHealth = max(health, 0)
	p.session().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
}

// Absorption returns the absorption health that the player has.
func (p *Player) Absorption() float64 {
	return p.absorptionHealth
}

// KnockBack knocks the player back with a given force and height. A source is passed which indicates the
// source of the velocity, typically the position of an attacking entity. The source is used to calculate the
// direction which the entity should be knocked back in.
func (p *Player) KnockBack(src mgl64.Vec3, force, height float64) {
	if p.Dead() || !p.GameMode().AllowsTakingDamage() {
		return
	}
	if p.java.differenceHit && p.tx != nil && p.tx.CurrentTick() == p.java.differenceHitTick {
		return
	}
	p.knockBack(src, force, height)
}

// knockBack is an unexported function that is used to knock the player back. This function does not check if the player
// can take damage or not.
func (p *Player) knockBack(src mgl64.Vec3, force, height float64) {
	velocity := p.Position().Sub(src)
	velocity[1] = 0

	if velocity.Len() != 0 {
		velocity = velocity.Normalize().Mul(force)
	}
	velocity[1] = height

	p.SetVelocity(velocity.Mul(1 - p.Armour().KnockBackResistance()))
}

// setAttackImmunity sets the duration the player is immune to entity attacks.
func (p *Player) setAttackImmunity(d time.Duration, dmg float64) {
	p.immuneUntil = time.Now().Add(d)
	p.lastDamage = dmg
}

// Food returns the current food level of a player. The level returned is guaranteed to always be between 0
// and 20. Every half drumstick is one level.
func (p *Player) Food() int {
	return p.hunger.Food()
}

// SetFood sets the food level of a player. The level passed must be in a range of 0-20. If the level passed
// is negative, the food level will be set to 0. If the level exceeds 20, the food level will be set to 20.
func (p *Player) SetFood(level int) {
	p.hunger.SetFood(level)
	p.sendFood()
}

// AddFood adds a number of points to the food level of the player. If the new food level is negative or if
// it exceeds 20, it will be set to 0 or 20 respectively.
func (p *Player) AddFood(points int) {
	p.hunger.AddFood(points)
	p.sendFood()
}

// Saturate saturates the player's food bar with the amount of food points and saturation points passed. The
// total saturation of the player will never exceed its total food level.
func (p *Player) Saturate(food int, saturation float64) {
	p.hunger.saturate(food, saturation)
	p.sendFood()
}

// sendFood sends the current food properties to the client.
func (p *Player) sendFood() {
	p.session().SendFood(p.hunger.foodLevel, p.hunger.saturationLevel, p.hunger.exhaustionLevel)
}

// AddEffect adds an entity.Effect to the Player. If the effect is instant, it is applied to the Player
// immediately. If not, the effect is applied to the player every time the Tick method is called.
// AddEffect will overwrite any effects present if the level of the effect is higher than the existing one, or
// if the effects' levels are equal and the new effect has a longer duration.
func (p *Player) AddEffect(e effect.Effect) {
	p.session().SendEffect(p.effects.Add(e, p))
	p.updateState()
}

// RemoveEffect removes any effect that might currently be active on the Player.
func (p *Player) RemoveEffect(e effect.Type) {
	p.effects.Remove(e, p)
	p.session().SendEffectRemoval(e)
	p.updateState()
}

// Effect returns the effect instance and true if the Player has the effect. If not found, it will return an empty
// effect instance and false.
func (p *Player) Effect(e effect.Type) (effect.Effect, bool) {
	return p.effects.Effect(e)
}

// Effects returns any effect currently applied to the entity. The returned effects are guaranteed not to have
// expired when returned.
func (p *Player) Effects() []effect.Effect {
	return p.effects.Effects()
}

// BeaconAffected ...
func (*Player) BeaconAffected() bool {
	return true
}

// Exhaust exhausts the player by the amount of points passed if the player is in survival mode. If the total
// exhaustion level exceeds 4, a saturation point, or food point, if saturation is 0, will be subtracted.
func (p *Player) Exhaust(points float64) {
	if !p.GameMode().AllowsTakingDamage() || p.tx.World().Difficulty().FoodRegenerates() {
		return
	}
	before := p.hunger.Food()
	p.hunger.exhaust(points)
	if after := p.hunger.Food(); before != after {
		// Temporarily set the food level back so that it hasn't yet changed once the event is handled.
		p.hunger.SetFood(before)

		ctx := NewEventContext(p.tx, p)
		if p.Handler().HandleFoodLoss(ctx, before, &after); ctx.Cancelled() {
			// Reset the exhaustion level if the event was cancelled. Because if
			// we cancel this, and at some point we stop cancelling it, the
			// first food point will be lost more quickly than expected.
			p.hunger.resetExhaustion()
			return
		}
		p.hunger.SetFood(after)
		if before >= 7 && after <= 6 {
			// The client will stop sprinting by itself too, but we force it just to be sure.
			p.StopSprinting()
		}
	}
	p.sendFood()
}

// Dead checks if the player is considered dead. True is returned if the health of the player is equal to or
// lower than 0.
func (p *Player) Dead() bool {
	return p.Health() <= mgl64.Epsilon
}

// DeathPosition returns the last position the player was at when they died. If the player has never died, the third
// return value will be false.
func (p *Player) DeathPosition() (mgl64.Vec3, world.Dimension, bool) {
	if p.deathPos == nil {
		return mgl64.Vec3{}, nil, false
	}
	return *p.deathPos, p.deathDimension, true
}

// kill kills the player, clearing its inventories and resetting it to its base state.
func (p *Player) kill(src world.DamageSource) {
	for _, viewer := range p.viewers() {
		viewer.ViewEntityAction(p, entity.DeathAction{})
	}

	p.addHealth(-p.MaxHealth())

	keepInv := false
	p.Handler().HandleDeath(p, src, &keepInv)
	p.StopSneaking()
	p.StopSprinting()

	pos := p.Position()
	if !keepInv {
		p.dropItems()
	}
	for _, e := range p.Effects() {
		p.RemoveEffect(e.Type())
	}

	p.deathPos, p.deathDimension = &pos, p.tx.World().Dimension()

	// Wait a little before removing the entity. The client displays a death
	// animation while the player is dying.
	DoAfter(p.handle, time.Millisecond*1100, func(_ *world.Tx, p *Player) {
		finishDying(p)
	})
}

// finishDying completes the death of a player, removing it from the world.
func finishDying(p *Player) {
	if p.session() == session.Nop {
		_ = p.Close()
		return
	}
	if p.Dead() {
		p.SetInvisible()
		// We have an actual client connected to this player: We change its
		// position server side so that in the future, the client won't respawn
		// on the death location when disconnecting. The client should not see
		// the movement itself yet, though.
		pos, _, _, _ := p.spawnLocation()

		p.data.Pos = pos.Vec3()
	}
}

// dropItems drops all items and experience of the Player on the ground in random directions.
func (p *Player) dropItems() {
	pos := p.Position()
	for _, orb := range entity.NewExperienceOrbs(pos, int(math.Min(float64(p.experience.Level()*7), 100))) {
		p.tx.AddEntity(orb)
	}
	p.experience.Reset()
	p.session().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())

	// Like Java's LivingEntity#createItemStackToDrop with randomly set: the items spawn at hand height
	// (eye height - 0.3) and are flung out in a random direction with a power of up to 0.5 blocks/tick and
	// 0.2 upwards. Nothing of the victim's own motion carries over: when items fly far after a mace smash,
	// that is the Wind Burst explosion pushing the freshly dropped items, see entity.WindBurstExplosion.
	dropPos := pos.Add(mgl64.Vec3{0, p.EyeHeight() - 0.3})

	p.MoveItemsToInventory()
	for _, it := range append(p.inv.Clear(), append(p.armour.Clear(), p.offHand.Clear()...)...) {
		if _, ok := it.Enchantment(enchantment.CurseOfVanishing); ok {
			continue
		}
		power, dir := rand.Float64()*0.5, rand.Float64()*2*math.Pi
		opts := world.EntitySpawnOpts{Position: dropPos, Velocity: mgl64.Vec3{-math.Sin(dir) * power, 0.2, math.Cos(dir) * power}}
		p.tx.AddEntity(entity.NewItem(opts, it))
	}
}

// MoveItemsToInventory moves items kept in 'temporary' slots, such as the
// crafting grid of slots in an enchantment table, to the player's inventory.
// If no space is left for these items, the leftover items are dropped.
func (p *Player) MoveItemsToInventory() {
	for _, i := range p.ui.Clear() {
		if n, err := p.inv.AddItem(i); err != nil {
			// We couldn't add the item to the main inventory (probably because
			// it was full), so we drop it instead.
			p.Drop(i.Grow(-n))
		}
	}
}

// Respawn spawns the player after it dies, so that its health is replenished,
// and it is spawned in the world again. Nothing will happen if the player does
// not have a session connected to it.
// Calling Respawn may lead to the player being removed from its world and being
// added to a new world. This means that p cannot be assumed to be valid after
// a call to Respawn.
func (p *Player) Respawn() *world.EntityHandle {
	p.respawn(nil)
	return p.handle
}

// respawn heals the player and moves it to its spawn position. f, if
// non-nil, runs with the player once it is back in a world — normally the
// respawn destination, otherwise the world it died in — so a quit callback
// from close always completes the player's teardown.
func (p *Player) respawn(f func(p *Player)) {
	if !p.Dead() || p.session() == session.Nop {
		return
	}

	blockPos, w, spawnObstructed, _ := p.spawnLocation()
	pos := blockPos.Vec3Middle()

	if spawnObstructed {
		p.Messaget(chat.MessageBedNotValid)
	}

	p.addHealth(p.MaxHealth())
	p.hunger.Reset()
	p.sendFood()
	p.Extinguish()
	p.ResetFallDistance()

	p.Handler().HandleRespawn(p, &pos, &w)

	sess := p.session()
	src := p.tx.World()
	handle := p.tx.RemoveEntity(p)
	// restore re-adds the player through tx and finishes with f or the normal
	// quit path; the fallback branches below share it.
	restore := func(tx *world.Tx) {
		np := tx.AddEntity(handle).(*Player)
		if f != nil {
			f(np)
			return
		}
		np.quit("respawn failed")
	}
	task := w.Do(func(tx *world.Tx) {
		np := tx.AddEntity(handle).(*Player)
		np.Teleport(pos)
		np.session().SendRespawn(pos, p)
		np.SetVisible()
		if f != nil {
			f(np)
		}
	})
	if errors.Is(task.Err(), world.ErrWorldClosed) {
		// The destination refused synchronously: re-add through the still-open
		// source context. This also keeps synchronous worlds fully inline.
		restore(p.tx)
		return
	}
	task.OnDone(func(err error) {
		// Only ErrWorldClosed means the entity was never re-added. A callback
		// panic is left alone: the entity is live.
		if !errors.Is(err, world.ErrWorldClosed) {
			return
		}
		// Fall back to the source world so the normal quit path still runs.
		src.Do(restore).OnDone(func(err error) {
			if err == nil || errors.Is(err, world.ErrTaskPanicked) {
				return
			}
			// The source world is gone too; the handle is orphaned. Close the
			// session without a world so the stop handler still runs, then
			// free the connection.
			_ = handle.Close()
			sess.Disconnect("respawn failed")
			sess.Close(nil, p)
			sess.CloseConnection()
		})
	})
}

// spawnLocation designates a players safe spawn location.
func (p *Player) spawnLocation() (playerSpawn cube.Pos, w *world.World, spawnBlockBroken bool, previousDimension world.Dimension) {
	tx := p.tx
	w = tx.World()
	previousDimension = w.Dimension()
	playerSpawn = w.PlayerSpawn(p.UUID())
	if b, ok := tx.Block(playerSpawn).(block.Bed); ok && b.CanRespawnOn() {
		pos, ok := b.SafeSpawn(playerSpawn, tx)
		if ok {
			return pos, w, false, previousDimension
		}
	}

	// We can use the principle here that returning through a portal of a specific dimension inside that dimension will
	// always bring us back to the overworld.
	w = w.PortalDestination(w.Dimension())
	worldSpawn := w.Spawn()
	return worldSpawn, w, playerSpawn != worldSpawn, previousDimension
}

// StartSprinting makes a player start sprinting, increasing the speed of the player by 30% and making
// particles show up under the feet. The player will only start sprinting if its food level is high enough.
// If the player is sneaking when calling StartSprinting, it is stopped from sneaking.
func (p *Player) StartSprinting() {
	if !p.hunger.canSprint() && p.GameMode().AllowsTakingDamage() || p.crawling || p.sprinting {
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleToggleSprint(ctx, true); ctx.Cancelled() {
		return
	}
	p.StopSneaking()
	p.sprinting = true
	p.java.sprintUsed, p.java.rejectSlowed = false, false
	p.SetSpeed(p.speed * 1.3)
	p.updateState()
}

// Sprinting checks if the player is currently sprinting.
func (p *Player) Sprinting() bool {
	return p.sprinting
}

// SetAutoSprint enables or disables Auto-Sprint for the player. With Auto-Sprint enabled, the player keeps
// sprinting for as long as they are moving forward, without having to hold the sprint key (or double-tap
// forward on touch). The input handling that implements this lives in the session package.
func (p *Player) SetAutoSprint(enabled bool) {
	p.autoSprint.Store(enabled)
}

// AutoSprint reports whether Auto-Sprint is enabled for the player. See SetAutoSprint.
func (p *Player) AutoSprint() bool {
	return p.autoSprint.Load()
}

// StopSprinting makes a player stop sprinting, setting back the speed of the player to its original value.
func (p *Player) StopSprinting() {
	if !p.sprinting {
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleToggleSprint(ctx, false); ctx.Cancelled() {
		return
	}
	p.sprinting = false
	p.SetSpeed(p.speed / 1.3)
	p.updateState()
}

// StartSneaking makes a player start sneaking. If the player is already sneaking, StartSneaking will not do
// anything.
// If the player is sprinting while StartSneaking is called, the sprinting is stopped.
func (p *Player) StartSneaking() {
	if p.sneaking {
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleToggleSneak(ctx, true); ctx.Cancelled() {
		return
	}
	if !p.Flying() {
		p.StopSprinting()
	}
	p.sneaking = true
	p.updateShieldBlockingState()
	p.updateState()
}

// Sneaking checks if the player is currently sneaking.
func (p *Player) Sneaking() bool {
	return p.sneaking
}

// StopSneaking makes a player stop sneaking if it currently is. If the player is not sneaking, StopSneaking
// will not do anything.
func (p *Player) StopSneaking() {
	if !p.sneaking {
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleToggleSneak(ctx, false); ctx.Cancelled() {
		return
	}
	p.sneaking = false
	p.updateShieldBlockingState()
	p.updateState()
}

// StartSwimming makes the player start swimming if it is not currently doing so. If the player is sneaking
// while StartSwimming is called, the sneaking is stopped.
func (p *Player) StartSwimming() {
	if p.swimming {
		return
	}
	p.StopSneaking()
	p.swimming = true
	p.updateState()
}

// Swimming checks if the player is currently swimming.
func (p *Player) Swimming() bool {
	return p.swimming
}

// StopSwimming makes the player stop swimming if it is currently doing so.
func (p *Player) StopSwimming() {
	if !p.swimming {
		return
	}
	p.swimming = false
	p.updateState()
}

// Splash is called when a water bottle splashes onto the player.
func (p *Player) Splash(*world.Tx, mgl64.Vec3) {
	if d := p.OnFireDuration(); d.Seconds() <= 0 {
		return
	}
	p.Extinguish()
}

// StartCrawling makes the player start crawling if it is not currently doing so. If the player is sneaking
// while StartCrawling is called, the sneaking is stopped.
func (p *Player) StartCrawling() {
	if p.crawling {
		return
	}
	for _, corner := range p.H().Type().BBox(p).Translate(p.Position()).Corners() {
		if _, isAir := p.tx.Block(cube.PosFromVec3(corner).Add(cube.Pos{0, 1, 0})).(block.Air); !isAir {
			p.crawling = true
			break
		}
	}
	p.StopSneaking()
	p.updateState()
}

// StopCrawling makes the player stop crawling if it is currently doing so.
func (p *Player) StopCrawling() {
	if !p.crawling {
		return
	}
	p.crawling = false
	p.updateState()
}

// Crawling checks if the player is currently crawling.
func (p *Player) Crawling() bool {
	return p.crawling
}

// StartGliding makes the player start gliding if it is not currently doing so.
func (p *Player) StartGliding() {
	if p.gliding {
		return
	}
	chest := p.Armour().Chestplate()
	if _, ok := chest.Item().(item.Elytra); !ok || chest.Durability() < 2 {
		return
	}
	p.gliding = true
	p.updateState()
}

// Gliding checks if the player is currently gliding.
func (p *Player) Gliding() bool {
	return p.gliding
}

// StopGliding makes the player stop gliding if it is currently doing so.
func (p *Player) StopGliding() {
	if !p.gliding {
		return
	}
	p.gliding = false
	p.glideTicks = 0
	p.updateState()
}

// StartFlying makes the player start flying if they aren't already. It requires the player to be in a gamemode which
// allows flying.
func (p *Player) StartFlying() {
	if !p.GameMode().AllowsFlying() || p.Flying() {
		return
	}
	p.flying = true
	p.session().SendGameMode(p)
}

// Flying checks if the player is currently flying.
func (p *Player) Flying() bool {
	return p.flying
}

// StopFlying makes the player stop flying if it currently is.
func (p *Player) StopFlying() {
	if !p.flying {
		return
	}
	p.flying = false
	p.session().SendGameMode(p)
}

// ElytraBounceEnabled, if non-nil, is called to check if Java-style elytra
// bouncing is allowed for a player. Disabled while nil.
var ElytraBounceEnabled func(p *Player) bool

// ElytraBounceWindow is the time after gliding stops/lands during which a
// sprint-jump preserves the glide's horizontal momentum instead of applying
// ground friction.
var ElytraBounceWindow = 200 * time.Millisecond

// ElytraBounceMaxSpeed is the maximum horizontal speed in blocks/tick (~21 b/s)
// that an elytra bounce can reach.
var ElytraBounceMaxSpeed = 1.05

// tryElytraBounce checks if a ground jump qualifies as an elytra bounce and
// applies the preserved glide momentum + sprint-jump boost via SetVelocity.
func (p *Player) tryElytraBounce(jumpVel float64) bool {
	if ElytraBounceEnabled == nil || !p.Sprinting() || p.lastGlideAt.IsZero() || time.Since(p.lastGlideAt) > ElytraBounceWindow {
		return false
	}
	chest := p.Armour().Chestplate()
	if _, ok := chest.Item().(item.Elytra); !ok || chest.Durability() < 2 {
		return false
	}
	if !ElytraBounceEnabled(p) {
		return false
	}
	horiz := p.lastGlideVel.Mul(0.99)
	p.lastGlideAt, p.lastGlideVel = time.Time{}, mgl64.Vec3{}

	yawRad := p.Rotation().Yaw() * (math.Pi / 180.0)
	horiz = horiz.Add(mgl64.Vec3{-math.Sin(yawRad) * 0.2, 0, math.Cos(yawRad) * 0.2})
	if l := horiz.Len(); l > ElytraBounceMaxSpeed && l > 0 {
		horiz = horiz.Mul(ElytraBounceMaxSpeed / l)
	}
	vel := mgl64.Vec3{horiz.X(), jumpVel, horiz.Z()}
	p.data.Vel = vel
	p.SetVelocity(vel)
	return true
}

// Jump makes the player jump if they are on ground. It exhausts the player by 0.05 food points, an additional 0.15
// is exhausted if the player is sprint jumping.
func (p *Player) Jump() {
	if p.Dead() {
		return
	}

	p.Handler().HandleJump(p)
	if p.OnGround() {
		jumpVel := 0.42
		if e, ok := p.Effect(effect.JumpBoost); ok {
			jumpVel = float64(e.Level()) / 10
		}
		if !p.tryElytraBounce(jumpVel) {
			// Only the vertical part is set: the horizontal movement of the last movement packet is
			// still accurate and is needed for spear charges and impulses.
			p.data.Vel[1] = jumpVel
		}
	}
	if p.Sprinting() {
		p.Exhaust(0.2)
	} else {
		p.Exhaust(0.05)
	}
}

// Sleep makes the player sleep at the given position. If the position does not map to a bed (specifically the head side),
// the player will not sleep.
func (p *Player) Sleep(pos cube.Pos) {
	if p.sleeping {
		// The player is already sleeping.
		return
	}

	tx := p.tx
	b, ok := tx.Block(pos).(block.Sleepable)
	if !ok || b.SleepingEntity() != nil {
		// The player cannot sleep here.
		return
	}

	ctx, sendReminder := NewEventContext(p.tx, p), true
	if p.Handler().HandleSleep(ctx, &sendReminder); ctx.Cancelled() {
		return
	}

	b.StartSleeping(pos, tx, p.H())

	tx.World().SetRequiredSleepDuration(time.Millisecond * 5050)

	p.data.Pos = pos.Vec3Middle().Add(mgl64.Vec3{0, 0.5625})
	p.sleeping = true
	p.sleepPos = pos

	p.session().SendPlayerSpawn(pos.Vec3())

	if sendReminder {
		tx.BroadcastSleepingReminder(p)
	}

	tx.BroadcastSleepingIndicator()
	p.updateState()
}

// Wake forces the player out of bed if they are sleeping.
func (p *Player) Wake() {
	if !p.sleeping {
		return
	}
	p.sleeping = false

	tx := p.tx
	tx.BroadcastSleepingIndicator()

	for _, v := range p.viewers() {
		v.ViewEntityWake(p)
	}
	p.updateState()

	pos := p.sleepPos
	if b, ok := tx.Block(pos).(block.Sleepable); ok {
		b.StopSleeping(pos, tx)
	}
}

// Sleeping returns true if the player is currently sleeping, along with the position of the bed the player is sleeping
// on.
func (p *Player) Sleeping() (cube.Pos, bool) {
	if !p.sleeping {
		return cube.Pos{}, false
	}
	return p.sleepPos, true
}

// SendSleepingIndicator displays a notification to the player on the amount of sleeping players in the world.
func (p *Player) SendSleepingIndicator(sleeping, max int) {
	p.session().ViewSleepingPlayers(sleeping, max)
}

// SetInvisible sets the player invisible, so that other players will not be able to see it.
func (p *Player) SetInvisible() {
	if p.Invisible() {
		return
	}
	p.invisible = true
	p.updateState()
}

// SetVisible sets the player visible again, so that other players can see it again. If the player was already
// visible, or if the player is in spectator mode, nothing happens.
func (p *Player) SetVisible() {
	if _, ok := p.Effect(effect.Invisibility); ok || !p.GameMode().Visible() || !p.invisible {
		return
	}
	p.invisible = false
	p.updateState()
}

// Invisible checks if the Player is currently invisible.
func (p *Player) Invisible() bool {
	return p.invisible
}

// SetImmobile prevents the player from moving around, but still allows them to look around.
func (p *Player) SetImmobile() {
	if p.Immobile() {
		return
	}
	p.immobile = true
	p.updateState()
}

// SetMobile allows the player to freely move around again after being immobile.
func (p *Player) SetMobile() {
	if !p.Immobile() {
		return
	}
	p.immobile = false
	p.updateState()
}

// Immobile checks if the Player is currently immobile.
func (p *Player) Immobile() bool {
	return p.immobile
}

// FireProof checks if the Player is currently fireproof. True is returned if the player has a fireResistance effect or
// if it is in creative mode.
func (p *Player) FireProof() bool {
	if _, ok := p.Effect(effect.FireResistance); ok {
		return true
	}
	return !p.GameMode().AllowsTakingDamage()
}

// OnFireDuration ...
func (p *Player) OnFireDuration() time.Duration {
	return time.Duration(p.fireTicks) * time.Second / 20
}

// SetOnFire ...
func (p *Player) SetOnFire(duration time.Duration) {
	ticks := int64(duration.Seconds() * 20)
	if level := p.Armour().HighestEnchantmentLevel(enchantment.FireProtection); level > 0 {
		ticks -= int64(math.Floor(float64(ticks) * float64(level) * 0.15))
	}

	duration = time.Duration(ticks) * time.Second / 20
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleSetOnFire(ctx, &duration); ctx.Cancelled() {
		return
	}

	ticks = int64(duration.Seconds() * 20)
	p.fireTicks = ticks
	p.updateState()
}

// Extinguish ...
func (p *Player) Extinguish() {
	p.SetOnFire(0)
}

// Inventory returns the inventory of the player. This inventory holds the items stored in the normal part of
// the inventory and the hotbar. It also includes the item in the main hand as returned by Player.HeldItems().
func (p *Player) Inventory() *inventory.Inventory {
	return p.inv
}

// Armour returns the armour inventory of the player. This inventory yields 4 slots, for the helmet,
// chestplate, leggings and boots respectively.
func (p *Player) Armour() *inventory.Armour {
	return p.armour
}

// HeldItems returns the items currently held in the hands of the player. The first item stack returned is the
// one held in the main hand, the second is held in the off-hand.
// If no item was held in a hand, the stack returned has a count of 0. Stack.Empty() may be used to check if
// the hand held anything.
func (p *Player) HeldItems() (mainHand, offHand item.Stack) {
	offHand, _ = p.offHand.Item(0)
	mainHand, _ = p.inv.Item(int(*p.heldSlot))
	return mainHand, offHand
}

// OffHandInventory returns the single-slot inventory that holds the off-hand
// item of the player. Handlers can be set on it to restrict what the client may
// move in or out of the off-hand slot.
func (p *Player) OffHandInventory() *inventory.Inventory {
	return p.offHand
}

// HeldSlot returns the hotbar slot (0-8) that is currently selected by the
// player.
func (p *Player) HeldSlot() int {
	return int(*p.heldSlot)
}

// SetHeldItems sets items to the main hand and the off-hand of the player. The Stacks passed may be empty
// (Stack.Empty()) to clear the held item.
func (p *Player) SetHeldItems(mainHand, offHand item.Stack) {
	_ = p.inv.SetItem(int(*p.heldSlot), mainHand)
	_ = p.offHand.SetItem(0, offHand)
	p.UpdateHeldItemState()
}

// UpdateHeldItemState refreshes state derived from the player's held items.
func (p *Player) UpdateHeldItemState() {
	if changed := p.updateHeldItemState(); changed && p.tx != nil {
		p.updateState()
	}
}

// updateHeldItemState refreshes shield state after a held item changes.
func (p *Player) updateHeldItemState() bool {
	mainHand, _ := p.HeldItems()
	if p.shield.input && !p.canStartShieldBlockingInput(mainHand) {
		p.shield.input = false
	}
	return p.updateShieldBlockingState()
}

// SetHeldSlot updates the held slot of the player to the slot provided. The
// slot must be between 0 and 8.
func (p *Player) SetHeldSlot(to int) error {
	// The slot that the player might have selected must be within the hotbar:
	// The held item cannot be in a different place in the inventory.
	if to < 0 || to > 8 {
		return fmt.Errorf("held slot exceeds hotbar range 0-8: slot is %v", to)
	}
	from := int(*p.heldSlot)
	if from == to {
		// Old slot was the same as new slot, so don't do anything.
		return nil
	}

	ctx := NewEventContext(p.tx, p)
	p.Handler().HandleHeldSlotChange(ctx, from, to)
	if ctx.Cancelled() {
		// The slot change was cancelled, resend held slot.
		p.session().SendHeldSlot(from, p, true)
		return nil
	}
	p.swapFrom, _ = p.inv.Item(from)
	p.swapAt = time.Now()
	if _, ok := p.swapFrom.Item().(item.Axe); ok {
		p.swapAxeAt = p.swapAt
	}
	p.tryLungeSwap(from)
	p.armReachSwap()
	if javaCombat(p) {
		// The charge of the old item, for an attribute swap.
		p.java.swapTicker, p.java.swapDelay = p.attackTicker(), p.attackDelay()
	}
	*p.heldSlot = uint32(to)
	p.usingItem = false
	shieldChanged := p.updateHeldItemState()

	for _, viewer := range p.viewers() {
		viewer.ViewEntityItems(p)
	}
	if shieldChanged {
		p.updateState()
	}
	p.session().SendHeldSlot(to, p, false)
	return nil
}

// EnderChestInventory returns the player's ender chest inventory. Its accessed by the player when opening
// ender chests anywhere.
func (p *Player) EnderChestInventory() *inventory.Inventory {
	return p.enderChest
}

// SetGameMode sets the game mode of a player. The game mode specifies the way that the player can interact
// with the world that it is in.
func (p *Player) SetGameMode(mode world.GameMode) {
	previous := p.GameMode()
	p.gameMode = mode

	if !mode.AllowsFlying() {
		p.StopFlying()
	}
	if !mode.Visible() {
		p.SetInvisible()
	} else if !previous.Visible() {
		p.SetVisible()
	}

	p.session().SendGameMode(p)
	for _, v := range p.viewers() {
		v.ViewEntityGameMode(p)
	}
	if mode.AllowsTakingDamage() {
		p.session().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
	}
}

// GameMode returns the current game mode assigned to the player. If not changed, the game mode returned will
// be the same as that of the world that the player spawns in.
// The game mode may be changed using Player.SetGameMode().
func (p *Player) GameMode() world.GameMode {
	return p.gameMode
}

// HasCooldown returns true if the item passed has an active cooldown, meaning it currently cannot be used again. If the
// world.Item passed is nil, HasCooldown always returns false.
func (p *Player) HasCooldown(item world.Item) bool {
	if item == nil {
		return false
	}
	name, _ := item.EncodeItem()
	if name == shieldItemName {
		return p.shieldCooldownActive()
	}
	key := cooldownKey(item)
	until, ok := p.cooldowns[key]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(p.cooldowns, key)
		return false
	}
	return true
}

// SetCooldown sets a cooldown for an item. If the world.Item passed is nil, nothing happens.
func (p *Player) SetCooldown(item world.Item, cooldown time.Duration) {
	p.setCooldown(item, cooldown, true)
}

// setCooldown sets an item cooldown and optionally refreshes shield state.
func (p *Player) setCooldown(item world.Item, cooldown time.Duration, updateShieldState bool) {
	if item == nil {
		return
	}
	name, _ := item.EncodeItem()
	if name == shieldItemName {
		// The shield cooldown lives on the tick-based shield state, not in the wall-clock map.
		p.setShieldCooldown(cooldown)
	} else {
		p.cooldowns[cooldownKey(item)] = time.Now().Add(cooldown)
	}
	p.session().ViewItemCooldown(item, cooldown)
	if name == shieldItemName && updateShieldState {
		if changed := p.resetShieldBlocking(); changed && p.tx != nil {
			p.updateState()
		}
	}
}

// cooldownKey returns the key under which the cooldown of an item is stored. Items that implement
// CooldownCategory share one cooldown with every other item of the same category (all spear tiers, for example).
func cooldownKey(it world.Item) string {
	if c, ok := it.(interface{ CooldownCategory() string }); ok {
		return c.CooldownCategory()
	}
	name, _ := it.EncodeItem()
	return name
}

func projectileTypeForItem(it world.Item) (string, bool) {
	switch it.(type) {
	case item.Snowball:
		return entity.ProjectileSnowball, true
	case item.Egg:
		return entity.ProjectileEgg, true
	case item.BottleOfEnchanting:
		return entity.ProjectileBottleOfEnchanting, true
	}
	return "", false
}

// applyProjectileCooldown applies a ProjectileTuning.Cooldown override after
// throwing a projectile item. A positive duration sets a server+client
// cooldown; a zero or negative duration clears the client's throw delay.
func (p *Player) applyProjectileCooldown(it world.Item) {
	projType, ok := projectileTypeForItem(it)
	if !ok {
		return
	}
	cd := entity.ResolveProjectileTuning(p, projType).Cooldown
	if cd == nil {
		return
	}
	if *cd > 0 {
		p.SetCooldown(it, *cd)
		return
	}
	p.ResetCooldown(it)
}

// UseItem uses the item currently held in the player's main hand in the air. Generally, nothing happens,
// unless the held item implements the item.Usable interface, in which case it will be activated.
// This generally happens for items such as throwable items like snowballs.
func (p *Player) UseItem() {
	i, _ := p.HeldItems()
	// The cooldown of a spear is its jab cooldown, which must not stop the player from starting a charge attack.
	_, spear := i.Item().(item.Spear)
	if !spear && p.HasCooldown(i.Item()) {
		p.startOffHandShieldBlockingInputAfterItemUse()
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemUse(ctx); ctx.Cancelled() {
		return
	}
	i, left := p.HeldItems()
	it := i.Item()
	_, spear = it.(item.Spear)
	if p.startShieldBlockingInput(i) {
		return
	}
	if p.shield.input && !p.useItemStartsShieldBlocking(i) {
		p.SetShieldBlockingInput(false)
	}

	if cd, ok := it.(item.Cooldown); ok && !spear {
		p.SetCooldown(it, cd.Cooldown())
	}

	if _, ok := it.(item.Releasable); ok {
		if !p.canRelease() {
			p.startOffHandShieldBlockingInput()
			return
		}
		if s, ok := it.(item.Spear); ok && !p.usingItem {
			p.javaSpearSound(s, "use")
		}
		p.usingSince, p.usingItem = time.Now(), true
		p.updateState()
	}
	switch usable := it.(type) {
	case item.Chargeable:
		useCtx := p.useContext()
		if !p.usingItem {
			if !usable.ReleaseCharge(p, p.tx, useCtx) && usable.CanCharge(p, p.tx, useCtx) {
				// If the item was not charged yet, start charging.
				p.usingSince, p.usingItem = time.Now(), true
			}
			p.handleUseContext(useCtx)
			p.updateState()
			return
		}

		// Stop charging and determine if the item is ready.
		p.usingItem = false
		dur := p.useDuration()
		if usable.Charge(p, p.tx, useCtx, dur) {
			p.session().SendChargeItemComplete()
		}
		p.handleUseContext(useCtx)
		p.updateState()
	case item.Usable:
		useCtx := p.useContext()
		if !usable.Use(p.tx, p, useCtx) {
			p.startOffHandShieldBlockingInput()
			return
		}
		p.applyProjectileCooldown(it)
		// Uses that swing start the attack charge over. A goat horn does not swing in Java.
		if _, horn := it.(item.GoatHorn); !horn {
			p.ResetAttackCharge()
		}
		// We only swing the player's arm if the item held actually does something. If it doesn't, there is no
		// reason to swing the arm.
		p.SwingArm()
		p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
		p.addNewItem(useCtx)
	case item.Consumable:
		if c, ok := usable.(interface{ CanConsume() bool }); ok && !c.CanConsume() {
			if !p.startOffHandShieldBlockingInput() {
				p.ReleaseItem()
			}
			return
		}
		if !usable.AlwaysConsumable() && p.GameMode().AllowsTakingDamage() && p.Food() >= 20 {
			// The item.Consumable is not always consumable, the player is not in creative mode and the
			// food bar is filled: The item cannot be consumed.
			if !p.startOffHandShieldBlockingInput() {
				p.ReleaseItem()
			}
			return
		}
		if !p.usingItem {
			// Consumable starts being consumed: Set the start timestamp and update the using state to viewers.
			p.usingItem, p.usingSince = true, time.Now()
			p.updateState()
			return
		}
		// The player is currently using the item held. This is a signal the item was consumed, so we
		// consume it and start using it again.
		useCtx, dur := p.useContext(), p.useDuration()
		if dur < usable.ConsumeDuration() {
			// The required duration for consuming this item was not met, so we don't consume it.
			return
		}
		// Reset the duration for the next item to be consumed.
		p.usingSince = time.Now()
		ctx := NewEventContext(p.tx, p)
		if p.Handler().HandleItemConsume(ctx, i); ctx.Cancelled() {
			return
		}
		useCtx.CountSub, useCtx.NewItem = 1, usable.Consume(p.tx, p)
		p.handleUseContext(useCtx)
		p.tx.PlaySound(p.Position().Add(mgl64.Vec3{0, 1.5}), sound.Burp{})
	}
}

// ReleaseItem makes the Player release the item it is currently using. This is only applicable for items that
// implement the item.Releasable interface.
// If the Player is not currently using any item, ReleaseItem returns immediately.
// ReleaseItem either aborts the using of the item or finished it, depending on the time that elapsed since
// the item started being used.
func (p *Player) ReleaseItem() {
	if p.shield.input {
		p.SetShieldBlockingInput(false)
	}
	if !p.usingItem || !p.canRelease() || !p.GameMode().AllowsInteraction() {
		p.usingItem = false
		return
	}
	p.usingItem = false

	useCtx, dur := p.useContext(), p.useDuration()
	i, _ := p.HeldItems()
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemRelease(ctx, i, dur); ctx.Cancelled() {
		return
	}
	i.Item().(item.Releasable).Release(p, p.tx, useCtx, dur)
	p.handleUseContext(useCtx)
	p.updateState()
}

// canRelease returns whether the player can release the item currently held in the main hand.
func (p *Player) canRelease() bool {
	held, left := p.HeldItems()
	releasable, ok := held.Item().(item.Releasable)
	if !ok {
		return false
	}
	if p.GameMode().CreativeInventory() {
		return true
	}
	for _, req := range releasable.Requirements() {
		reqName, _ := req.Item().EncodeItem()

		if !left.Empty() {
			leftName, _ := left.Item().EncodeItem()
			if leftName == reqName {
				continue
			}
		}

		_, found := p.Inventory().FirstFunc(func(stack item.Stack) bool {
			name, _ := stack.Item().EncodeItem()
			return name == reqName
		})
		if !found {
			return false
		}
	}
	return true
}

// handleUseContext handles the item.UseContext after the item has been used.
func (p *Player) handleUseContext(ctx *item.UseContext) {
	i, left := p.HeldItems()

	p.SetHeldItems(p.subtractItem(p.damageItem(i, ctx.Damage), ctx.CountSub), left)
	p.addNewItem(ctx)
	for _, it := range ctx.ConsumedItems {
		_, offHand := p.HeldItems()
		if offHand.Comparable(it) {
			if err := p.offHand.RemoveItem(it); err == nil {
				continue
			}

			it = it.Grow(-offHand.Count())
		}

		_ = p.Inventory().RemoveItem(it)
	}
}

// useDuration returns the duration the player has been using the item in the main hand.
func (p *Player) useDuration() time.Duration {
	return time.Since(p.usingSince) + time.Second/20
}

// UsingItem checks if the Player is currently using an item. True is returned if the Player is currently eating an
// item or using it over a longer duration such as when using a bow. A raised main-hand shield also counts.
func (p *Player) UsingItem() bool {
	if p.usingItem {
		return true
	}
	_, hand, ok := p.heldShield()
	return ok && hand == shieldHandMain && p.shield.prepared
}

// SetShieldBlockingInput updates whether the player is holding the control that raises shields.
func (p *Player) SetShieldBlockingInput(down bool) {
	if p.shield.input == down {
		return
	}
	p.shield.input = down
	if changed := p.updateShieldBlockingState(); changed && p.tx != nil {
		p.updateState()
	}
}

// UseItemOnBlock uses the item held in the main hand of the player on a block at the position passed. The
// player is assumed to have clicked the face passed with the relative click position clickPos.
// If the item could not be used successfully, for example when the position is out of range, the method
// returns immediately.
// UseItemOnBlock does nothing if the block at the cube.Pos passed is of the type block.Air.
func (p *Player) UseItemOnBlock(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3) {
	if _, ok := p.tx.Block(pos).(block.Air); ok || !p.canReach(pos.Vec3Centre()) {
		// The client used its item on a block that does not exist server-side or one it couldn't reach. Stop trying
		// to use the item immediately.
		p.resendNearbyBlocks(pos, face)
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemUseOnBlock(ctx, pos, face, clickPos); ctx.Cancelled() {
		p.resendNearbyBlocks(pos, face)
		return
	}
	i, left := p.HeldItems()
	b := p.tx.Block(pos)
	if act, ok := b.(block.Activatable); ok {
		// If a player is sneaking, it will not activate the block clicked, unless it is not holding any
		// items, in which case the block will be activated as usual.
		if !p.Sneaking() || i.Empty() {
			// The block was activated: Blocks such as doors must always have precedence over the item being
			// used.
			if useCtx := p.useContext(); act.Activate(pos, face, p.tx, p, useCtx) {
				p.ResetAttackCharge()
				p.SwingArm()
				p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
				p.addNewItem(useCtx)
				return
			}
		}
	}
	if i.Empty() {
		return
	}
	switch ib := i.Item().(type) {
	case item.UsableOnBlock:
		// The item does something when used on a block.
		useCtx := p.useContext()
		if !ib.UseOnBlock(pos, face, clickPos, p.tx, p, useCtx) {
			return
		}
		p.ResetAttackCharge()
		p.SwingArm()
		p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
		p.addNewItem(useCtx)
	case world.Block:
		// The item IS a block, meaning it is being placed.
		replacedPos := pos
		if replaceable, ok := b.(block.Replaceable); !ok || !replaceable.ReplaceableBy(ib) {
			// The block clicked was either not replaceable, or not replaceable using the block passed.
			replacedPos = pos.Side(face)
		}
		if replaceable, ok := p.tx.Block(replacedPos).(block.Replaceable); !ok || !replaceable.ReplaceableBy(ib) || replacedPos.OutOfBounds(p.tx.Range()) {
			return
		}
		if deriver, ok := ib.(world.StateDeriver); ok {
			ib = deriver.DeriveState(replacedPos, p.tx)
		}
		if !p.placeBlock(replacedPos, ib, false) {
			return
		}
		p.ResetAttackCharge()
		if p.GameMode().CreativeInventory() {
			return
		}
		p.SetHeldItems(p.subtractItem(i, 1), left)
	}
}

// UseItemOnEntity uses the item held in the main hand of the player on the entity passed, provided it is
// within range of the player.
// If the item held in the main hand of the player does nothing when used on an entity, nothing will happen.
func (p *Player) UseItemOnEntity(e world.Entity) bool {
	if !p.canReach(e.Position()) {
		return false
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemUseOnEntity(ctx, e); ctx.Cancelled() {
		return false
	}
	i, left := p.HeldItems()
	usable, ok := i.Item().(item.UsableOnEntity)
	if !ok {
		return true
	}
	useCtx := p.useContext()
	if !usable.UseOnEntity(e, p.tx, p, useCtx) {
		return true
	}
	p.ResetAttackCharge()
	p.SwingArm()
	p.SetHeldItems(p.subtractItem(p.damageItem(i, useCtx.Damage), useCtx.CountSub), left)
	p.addNewItem(useCtx)
	return true
}

// AttackEntity uses the item held in the main hand of the player to attack the entity passed, provided it is
// within range of the player.
// The damage dealt to the entity will depend on the item held by the player and any effects the player may
// have.
// If the player cannot reach the entity at its position, the method returns immediately.
func (p *Player) AttackEntity(e world.Entity) bool {
	if held, _ := p.HeldItems(); !held.Empty() {
		if _, ok := held.Item().(item.Spear); ok {
			// Spears attack everything in a line in front of the player instead of one entity.
			return p.attackWithSpear()
		}
	}
	if !p.canReach(e.Position()) {
		// The client swung all the same.
		p.ResetAttackCharge()
		return false
	}
	// A mace hit shortly after switching away from a spear can reach as far as
	// that spear, see ReachSwapWindow.
	reachSwap := p.reachSwapHit(e)
	if reachSwap {
		// Deal the hit with the mace alone: the base damage of the spear that was
		// held a moment ago (see attributeSwapSource) must not weaken it.
		p.swapFrom, p.swapAt = item.Stack{}, time.Time{}
		p.java.reachCharge = javaCombat(p)
	}
	p.consumeReachSwap()
	hit := p.attackEntity(e, false)
	if hit && reachSwap {
		p.notifyAttributeSwap(AttributeSwapReach)
	}
	return hit
}

// attackEntity attacks the entity passed with the item held in the main hand. If jab is true the attack is
// part of a spear jab: it can't be a critical hit and doesn't swing the arm again, as attackWithSpear does that
// once for the whole jab. Like in the Java Edition, a jab always knocks the target back, even if the hit itself
// wasn't accepted, and damages the held item for every living entity hit.
func (p *Player) attackEntity(e world.Entity, jab bool) bool {
	reachCharge := p.java.reachCharge
	p.java.reachCharge = false
	living, isLiving := e.(entity.Living)
	if isLiving && living.Dead() {
		if !jab {
			p.ResetAttackCharge()
		}
		return false
	}
	// Fake spectators (noclip/invisible players still in Survival mode) are
	// combat-immune; treat them exactly like true spectators.
	if fs, ok := e.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
		if !jab {
			p.ResetAttackCharge()
		}
		return false
	}

	var (
		force, height  = 0.45, 0.3608
		_, slowFalling = p.Effect(effect.SlowFalling)
		_, blind       = p.Effect(effect.Blindness)
		critical       = !jab && !p.Sprinting() && !p.Flying() && p.FallDistance() > 0 && !slowFalling && !blind
	)

	i, _ := p.HeldItems()
	_, isMace := i.Item().(item.Mace)
	smash := isMace && isLiving && p.maceSmashing()
	java := javaCombat(p)
	// swing is taken before the charge starts over, charge is 1 outside Java combat.
	var swing javaSwing
	charge := float32(1)
	if java {
		if jab {
			swing = p.java.jab
		} else {
			swing = p.javaSwing(reachCharge)
		}
		charge = swing.scale()
	}
	strong := charge > javaStrongCharge
	// extra is the second knockback of a Java hit, for Knockback and for sprinting.
	extra := 0.0
	// sprintHit is captured before the hit uses the sprint up.
	sprintHit := java && !jab && strong && p.SprintHitReady()
	if java {
		critical = !jab && strong && isLiving && p.javaCritical()
		force, height = javaKnockback, javaKnockback
		if k, ok := i.Enchantment(enchantment.Knockback); ok {
			extra += float64(k.Level()) * javaExtraKnockback
		}
		if strong && p.SprintHitReady() {
			extra += javaExtraKnockback
		}
	} else if k, ok := i.Enchantment(enchantment.Knockback); ok {
		inc := enchantment.Knockback.Force(k.Level())
		force += inc
		height += inc
	}

	ctx := NewEventContext(p.tx, p)
	p.Handler().HandleAttackEntity(ctx, e, &force, &height, &critical)
	if !jab {
		// All targets of a jab share the charge, so attackWithSpear starts it over.
		p.ResetAttackCharge()
	}
	if ctx.Cancelled() {
		return false
	}
	if !jab {
		p.SwingArm()
	}
	if !java {
		p.delayShieldAfterAttack()
	}
	// Java does nothing for an attack that Weakness leaves without any damage (Player.attack). Projectiles are
	// still deflected.
	harmless := false
	if java && !jab {
		_, sharp := i.Enchantment(enchantment.Sharpness)
		harmless = p.javaBaseDamage(swing.base) <= 0 && (!sharp || charge <= 0)
		if harmless && isLiving {
			return true
		}
	}
	if sprintHit {
		// Java plays this before the damage, so it is heard even if the hit is then rejected.
		p.javaSound("entity.player.attack.knockback")
	}
	// meleeSound plays a sound of a swing. Spear jabs have their own, see attackWithSpear.
	meleeSound := func(name string) {
		if !jab {
			p.javaSound("entity.player.attack." + name)
		}
	}

	if !isLiving {
		// Hitting a deflectable projectile, such as a wind charge, knocks it back in
		// the direction the player is looking and makes the player its owner.
		if entity.DeflectProjectile(e, p, p.Rotation().Vec3()) {
			p.tx.PlaySound(e.Position(), sound.Attack{Damage: true})
			meleeSound("nodamage")
			p.java.stabHit = true
			return true
		}
		if !entity.DamageableEntity(e) {
			return false
		}
		if harmless {
			return true
		}
		i, left := p.HeldItems()
		// Java only takes durability for hits on living entities.
		if durable, ok := i.Item().(item.Durable); ok && !jab && !java {
			p.SetHeldItems(p.damageItem(i, durable.DurabilityInfo().AttackDurability), left)
		}
		var damage, enchanted float64
		if java {
			damage = p.javaBaseDamage(swing.base)
			magic := 0.0
			if s, ok := i.Enchantment(enchantment.Sharpness); ok {
				magic = p.sharpnessBonus(s.Level())
			}
			if !jab || !p.usingItem {
				damage, magic = damage*javaDamageFactor(charge), magic*float64(charge)
			}
			damage, enchanted = damage+magic, magic
		} else {
			damage = i.AttackDamage()
		}
		_, vulnerable, _ := entity.HurtEntity(e, damage, entity.AttackDamageSource{Attacker: p})
		if vulnerable {
			if enchanted > 0 {
				p.enchantedHitParticles(e)
			}
			// Java's client slows down for a sprint hit on an end crystal too.
			if java && (jab || extra > 0) {
				p.javaAttackerSlow(sprintHit)
			}
			p.Exhaust(0.1)
			if strong {
				meleeSound("strong")
			} else {
				meleeSound("weak")
			}
			p.java.stabHit = true
		} else {
			meleeSound("nodamage")
		}
		return true
	}

	// With attribute swapping, the base damage comes from the item that was held
	// just before the slot switch (for example a sword), while the enchantments
	// and the mace smash still come from the item held now (for example a Breach
	// mace).
	base := i
	swapped := false
	if java {
		if swing.swapped {
			base, swapped = swing.base, true
		}
	} else if prev, ok := p.attributeSwapSource(); ok {
		base = prev
		swapped = true
	}
	var dmg, enchantBonus float64
	if java {
		dmg = p.javaBaseDamage(base)
		// Java adds the enchantment after the critical multiplier.
		if s, ok := i.Enchantment(enchantment.Sharpness); ok {
			enchantBonus = p.sharpnessBonus(s.Level())
		}
		// The charge scales the attribute and the enchantment, not the mace smash. A jab made while the spear is
		// charging is not scaled (Player.stabAttack).
		if !jab || !p.usingItem {
			dmg, enchantBonus = dmg*javaDamageFactor(charge), enchantBonus*float64(charge)
		}
	} else if swapped {
		dmg, enchantBonus = p.swapBaseDamage(base, i)
	} else {
		dmg = base.AttackDamage()
		if strength, ok := p.Effect(effect.Strength); ok {
			dmg += dmg * effect.Strength.Multiplier(strength.Level())
		}
		if weakness, ok := p.Effect(effect.Weakness); ok {
			dmg -= dmg * effect.Weakness.Multiplier(weakness.Level())
		}
		if s, ok := i.Enchantment(enchantment.Sharpness); ok {
			dmg += p.sharpnessBonus(s.Level())
		}
	}
	fallDistance := p.fallDistance
	if smash {
		perBlock := 0.0
		if d, ok := i.Enchantment(enchantment.Density); ok {
			perBlock = enchantment.Density.PerBlockAddend(d.Level())
		}
		dmg += item.MaceSmashBonus(fallDistance, perBlock)
	}
	if critical {
		dmg *= 1.5
	}
	dmg += enchantBonus

	src := entity.AttackDamageSource{Attacker: p}
	if b, ok := i.Enchantment(enchantment.Breach); ok && isMace {
		src.ArmourPenetration = enchantment.Breach.ArmourPenetration(b.Level())
		src.AdditivePenetration = java
	}
	stunSlam := false
	if swapped && smash && isMace {
		// Stun slam: a smash with a mace that was swapped in right after an axe
		// disables the shield of the target, so that the smash is not blocked.
		if disabler, ok := base.Item().(world.ShieldDisabler); ok {
			if t, ok := e.(interface {
				ShieldBlocking() bool
				DisableShield(time.Duration)
			}); ok && t.ShieldBlocking() {
				t.DisableShield(disabler.ShieldDisableDuration())
				stunSlam = true
			}
		}
	}
	hadTotem := holdsTotem(living)
	immuneBefore := insideImmunity(e)
	popsBefore := 0
	if t, ok := living.(*Player); ok {
		popsBefore = t.java.totemPops
	}
	healthBefore := living.Health()
	n, result := living.Hurt(dmg, src)
	// A totem of undying that pops absorbs the hit, which makes Hurt report the
	// entity as not accepting the hit. The attack itself still landed though, so a
	// smash attack must still apply its effects (Wind Burst, fall distance reset).
	totemPopped := !result.Accepted() && !result.Blocked() && hadTotem && !holdsTotem(living)
	// With a second totem in the other hand the check above misses the pop.
	if t, ok := living.(*Player); ok && java && !result.Accepted() && t.java.totemPops != popsBefore {
		totemPopped = true
	}
	i, left := p.HeldItems()

	// Java takes no durability for a melee hit that was not accepted, but does for every entity in a jab.
	if durable, ok := i.Item().(item.Durable); ok && (!java || jab || result.Accepted() || totemPopped) {
		p.SetHeldItems(p.damageItem(i, durable.DurabilityInfo().AttackDurability), left)
	}

	p.tx.PlaySound(entity.EyePosition(e), sound.Attack{Damage: !mgl64.FloatEqual(n, 0)})
	// Fire Aspect bypasses shields in Bedrock Edition.
	if result.Accepted() || result.Blocked() {
		if f, ok := i.Enchantment(enchantment.FireAspect); ok {
			if flammable, ok := living.(entity.Flammable); ok {
				flammable.SetOnFire(enchantment.FireAspect.Duration(f.Level()))
			}
		}
	}
	if !result.Accepted() && !totemPopped {
		meleeSound("nodamage")
		if _, isPlayer := living.(*Player); isPlayer && sprintHit {
			p.javaRejectedSlow()
		}
		if !jab {
			return true
		}
	} else {
		p.java.stabHit = true
	}
	if stunSlam {
		p.notifyAttributeSwap(AttributeSwapStunSlam)
	} else if swapped && isMace {
		if _, ok := i.Enchantment(enchantment.Breach); ok {
			p.notifyAttributeSwap(AttributeSwapBreach)
		} else if _, ok := i.Enchantment(enchantment.Density); ok && smash {
			// Density only does anything during a smash, so a swap to a Density
			// mace only counts as a density swap if the hit was a smash.
			p.notifyAttributeSwap(AttributeSwapDensity)
		}
	}
	if swapped && isMace && !smash && !java {
		// A swapped-in mace hit makes the mace smash sound even without a smash.
		onGround := true
		if g, ok := e.(interface{ OnGround() bool }); ok {
			onGround = g.OnGround()
		}
		p.tx.PlaySound(living.Position(), sound.MaceSmash{Ground: onGround})
	}
	if critical {
		p.critParticles(living)
	}
	// A jab shows the enchantment even if it only pushed the target (Player.stabAttack).
	if java && enchantBonus > 0 && (jab || result.Accepted() || totemPopped) {
		p.enchantedHitParticles(living)
	}
	if result.Accepted() || totemPopped {
		p.javaDamageParticles(living, healthBefore)
	}

	p.Exhaust(0.1)

	if t, ok := living.(*Player); ok && java {
		// A jab that was not accepted pushes nobody. A hit inside the immunity window only gets the extra knockback.
		if result.Accepted() || totemPopped {
			direct := !immuneBefore
			if jab {
				// A stab is pushed away and then where the attacker looks, with no sprint or enchantment bonus.
				p.javaHitKnockback(t, direct, force, height, javaKnockback)
				p.java.sprintUsed = true
			} else {
				p.javaHitKnockback(t, direct, force, height, extra)
				if extra > 0 {
					p.java.sprintUsed = true
				}
			}
		}
	} else {
		living.KnockBack(p.Position(), force, height)
	}
	if result.Accepted() || totemPopped {
		// Like in Java, only a sprint hit and a critical hit keep a sword from sweeping.
		swept := java && !jab && strong && !critical && !sprintHit && p.sweep(e, i, charge)
		switch {
		case critical:
			meleeSound("crit")
		case swept:
			meleeSound("sweep")
		case strong:
			meleeSound("strong")
		default:
			meleeSound("weak")
		}
	}

	if java {
		// Before the smash effects, which send the server velocity of the attacker.
		if jab {
			// A stab gives a knockback of its own, and a second one with the Knockback enchantment.
			p.javaAttackerSlow(false)
			if _, ok := i.Enchantment(enchantment.Knockback); ok {
				p.javaAttackerSlow(false)
			}
		} else if extra > 0 && (result.Accepted() || totemPopped) {
			p.javaAttackerSlow(sprintHit)
		}
	}

	if smash {
		p.smashEffects(e, force, height, fallDistance, i)
	} else if isMace && isLiving && fallDistance >= item.MaceSmashMinFall && !p.Flying() {
		// Java's Wind Burst only requires a fall distance of at least 1.5 and a player that isn't creative-flying,
		// it doesn't care about gliding (which stops a smash) or the exact 1.5 edge. The fall distance isn't reset,
		// like in Java where only a smash resets it.
		if wb, ok := i.Enchantment(enchantment.WindBurst); ok {
			entity.WindBurstExplosion(p.tx, p.Position(), enchantment.WindBurst.Radius(wb.Level()), enchantment.WindBurst.KnockbackMultiplier(wb.Level()))
		}
	}
	return true
}

// UseItemAsAttack performs a use-as-attack action with the item held in the main hand. For spears this is a
// jab, which hits every entity in a line in front of the player. For any other item it only punches the air.
func (p *Player) UseItemAsAttack() bool {
	if held, _ := p.HeldItems(); !held.Empty() {
		if _, ok := held.Item().(item.Spear); ok {
			return p.attackWithSpear()
		}
	}
	p.PunchAir()
	return true
}

// attackWithSpear performs a spear jab: every entity in the line in front of the player within the reach of the
// spear is attacked and the shared spear cooldown is started. Like in the Java Edition, every living entity in
// the line costs the spear one durability. If the spear has the Lunge enchantment, the player is propelled
// forward as well.
func (p *Player) attackWithSpear() bool {
	held, _ := p.HeldItems()
	spear, ok := held.Item().(item.Spear)
	java := javaCombat(p)
	if !ok || (!java && p.HasCooldown(held.Item())) || p.Dead() || !p.GameMode().AllowsInteraction() {
		return false
	}
	if java {
		// The jab cooldown of Java is the attack charge (MINIMUM_ATTACK_CHARGE of 1).
		p.java.jab = p.javaSwing(false)
		if float32(p.java.jab.ticker+javaJabTolerance)/p.java.jab.delay < 1 {
			return false
		}
	}
	p.SwingArm()
	if !java {
		p.SetCooldown(held.Item(), spear.Cooldown())
	}
	p.javaSpearSound(spear, "attack")
	p.java.stabHit = false

	for _, target := range p.spearTargets(spear) {
		if held, _ := p.HeldItems(); held.Empty() {
			// The spear broke while hitting one of the previous targets.
			break
		}
		p.attackEntity(target.e, true)
	}
	p.ResetAttackCharge()
	if p.java.stabHit {
		p.javaSpearSound(spear, "hit")
	}
	p.spearLunge()
	return true
}

// canLunge reports whether the player is currently able to lunge: they must have enough food to sprint (unless
// they are in creative mode), and can't be gliding or touching water.
func (p *Player) canLunge() bool {
	if p.Gliding() || (p.Food() < 7 && !p.GameMode().CreativeInventory()) {
		return false
	}
	pos := p.Position()
	// Check the feet, the middle and the eyes of the player, as Java Edition checks if any part of the hitbox is
	// in water.
	for _, y := range [...]float64{0, p.H().Type().BBox(p).Height() / 2, entity.EyePosition(p)[1] - pos[1]} {
		if l, ok := p.tx.Liquid(cube.PosFromVec3(pos.Add(mgl64.Vec3{0, y}))); ok {
			if _, water := l.(block.Water); water {
				return false
			}
		}
	}
	return true
}

// LungeEnabled, if non-nil, is called before a spear lunge to check if the
// player may lunge at all. If it returns false the Lunge enchantment does
// nothing for that jab: no boost, no sound, no exhaustion and no durability
// cost. It is nil by default, which allows everyone to lunge.
var LungeEnabled func(p *Player) bool

// spearLunge applies the Lunge enchantment of the spear held in the main hand after a jab. It adds an instant
// horizontal boost in the direction the player is facing (the vertical part of the look direction is dropped,
// so looking up or down gives a shorter lunge), costs exhaustion and one additional point of durability.
func (p *Player) spearLunge() {
	held, _ := p.HeldItems()
	l, ok := held.Enchantment(enchantment.Lunge)
	if !ok || (LungeEnabled != nil && !LungeEnabled(p)) || !p.canLunge() {
		return
	}
	dir := p.Rotation().Vec3()
	boost := enchantment.Lunge.Boost(l.Level())
	p.AddImpulse(mgl64.Vec3{dir[0] * boost, 0, dir[2] * boost})
	// Exhaust does nothing outside of survival mode or on peaceful difficulty, in
	// which case there is no hunger for a lunge swap to give back either.
	charged := p.GameMode().AllowsTakingDamage() && !p.tx.World().Difficulty().FoodRegenerates()
	p.Exhaust(enchantment.Lunge.Exhaustion(l.Level()))
	p.tx.PlaySound(p.Position(), sound.SpearLunge{Level: l.Level()})
	p.damageHeldItem()
	p.rememberLunge(l.Level(), charged)
}

// damageHeldItem damages the held item by its attack durability.
func (p *Player) damageHeldItem() {
	i, left := p.HeldItems()
	if durable, ok := i.Item().(item.Durable); ok {
		p.SetHeldItems(p.damageItem(i, durable.DurabilityInfo().AttackDurability), left)
	}
}

type spearTarget struct {
	e        world.Entity
	distance float64
}

// spearTargets returns all entities in the line in front of the player that the spear passed can reach, closest
// first. It is used for both jabs and charge attacks and follows the Java Edition: the line starts at the minimum
// reach of the spear and ends at the maximum reach plus the speed at which the player is moving along their line
// of sight. A block in the way shortens the line. An entity is hit if the line goes through its hitbox, or
// through its hitbox inflated by the hitbox margin if nothing solid is between the line and the entity.
func (p *Player) spearTargets(spear item.Spear) []spearTarget {
	var (
		look               = p.Rotation().Vec3()
		eye                = entity.EyePosition(p)
		minRange, maxRange = spear.AttackRange(p.GameMode().CreativeInventory())
		margin             = spear.HitboxMargin()
		from               = eye.Add(look.Mul(minRange))
		to                 = eye.Add(look.Mul(maxRange + math.Max(0, p.Velocity().Dot(look))))
	)
	if pos, blocked := p.spearBlockHit(eye, to); blocked {
		if pos.Sub(eye).Len() < minRange {
			// A block is in the way before the line even starts.
			return nil
		}
		to = pos
	}
	// EntitiesWithin filters entity positions, so use a broad candidate box and let spearHit below perform the
	// exact spear hitbox check.
	search := cube.Box(from[0], from[1], from[2], to[0], to[1], to[2]).Grow(8)

	var targets []spearTarget
	for e := range p.tx.EntitiesWithin(search) {
		if e.H() == p.H() {
			continue
		}
		if fs, ok := e.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
			continue
		}
		bb := e.H().Type().BBox(e).Translate(e.Position())
		hit, ok := p.spearHit(bb, from, to, margin)
		if !ok {
			continue
		}
		targets = append(targets, spearTarget{e: e, distance: hit.Sub(eye).Len()})
	}
	slices.SortFunc(targets, func(a, b spearTarget) int {
		switch {
		case a.distance < b.distance:
			return -1
		case a.distance > b.distance:
			return 1
		default:
			return 0
		}
	})
	return targets
}

// spearHit returns the position at which the line from from to to hits the hitbox passed, if it does. The
// hitbox is also hit if it contains from, or if it is hit once inflated by margin and there is no block between
// that hit and the hitbox itself.
func (p *Player) spearHit(bb cube.BBox, from, to mgl64.Vec3, margin float64) (mgl64.Vec3, bool) {
	if bb.Vec3Within(from) {
		return from, true
	}
	if result, ok := trace.BBoxIntercept(bb, from, to); ok {
		return result.Position(), true
	}
	if margin <= 0 {
		return mgl64.Vec3{}, false
	}
	outside, ok := trace.BBoxIntercept(bb.Grow(margin), from, to)
	if !ok {
		return mgl64.Vec3{}, false
	}
	start, towards := outside.Position(), bb.Min().Add(bb.Max()).Mul(0.5)
	if pos, blocked := p.spearBlockHit(start, towards); blocked {
		towards = pos
	}
	if surface, ok := trace.BBoxIntercept(bb, start, towards); ok {
		return surface.Position(), true
	}
	return mgl64.Vec3{}, false
}

// spearBlockHit returns the position of the first block hit by the line from start to end, if any.
func (p *Player) spearBlockHit(start, end mgl64.Vec3) (mgl64.Vec3, bool) {
	var (
		hit     mgl64.Vec3
		blocked bool
	)
	trace.TraverseBlocks(start, end, func(pos cube.Pos) bool {
		result, ok := trace.BlockIntercept(pos, p.tx, p.tx.Block(pos), start, end)
		if !ok {
			return true
		}
		hit, blocked = result.Position(), true
		return false
	})
	return hit, blocked
}

// tickSpearCharge performs the charge attack of a spear while the player holds the use button. Like in the Java
// Edition, it hits the entities in the same line as a jab does, and what happens to them depends on the speed of
// the player along their line of sight, the speed of the target along it, and the stage of the charge.
func (p *Player) tickSpearCharge(spear item.Spear) {
	damageStage, knockbackStage := spear.ChargeAttack(p.useDuration())
	if !damageStage && !knockbackStage {
		return
	}

	look := p.Rotation().Vec3()
	attackerSpeed := look.Dot(p.Velocity()) * 20
	now := time.Now()
	for id, until := range p.spearChargeHits {
		if now.After(until) {
			delete(p.spearChargeHits, id)
		}
	}

	for _, target := range p.spearTargets(spear) {
		if held, _ := p.HeldItems(); held.Empty() {
			// The spear broke while hitting one of the previous targets.
			return
		}
		living, ok := target.e.(entity.Living)
		if !ok {
			// Like in Java, a charge that is fast enough to knock back also deflects redirectable projectiles, such
			// as wind charges, and makes the player their owner. It has the same contact cooldown as any target.
			id := target.e.H().UUID()
			if until, ok := p.spearChargeHits[id]; ok && now.Before(until) {
				continue
			}
			if knockbackStage && attackerSpeed >= spear.ChargeKnockbackSpeedRequirement() {
				if entity.DeflectProjectile(target.e, p, look) {
					p.spearChargeHits[id] = now.Add(time.Second / 2)
					p.tx.PlaySound(target.e.Position(), sound.Attack{Damage: true})
				}
			}
			continue
		}
		if living.Dead() {
			continue
		}
		id := target.e.H().UUID()
		if until, ok := p.spearChargeHits[id]; ok && now.Before(until) {
			continue
		}
		// The contact cooldown also starts if the speed isn't high enough to do anything to the target yet.
		p.spearChargeHits[id] = now.Add(time.Second / 2)

		relativeSpeed := math.Max(0, attackerSpeed-look.Dot(entityVelocity(target.e))*20)
		damage := damageStage && attackerSpeed >= 0 && relativeSpeed >= spear.ChargeDamageSpeedRequirement()
		knockback := knockbackStage && attackerSpeed >= spear.ChargeKnockbackSpeedRequirement()
		if damage || knockback {
			p.spearChargeEntity(living, spear, damage, knockback, relativeSpeed)
		}
	}
}

// spearChargeEntity applies a single charge attack hit to the entity passed.
func (p *Player) spearChargeEntity(living entity.Living, spear item.Spear, damage, knockback bool, relativeSpeed float64) bool {
	var (
		force, height = 0.45, 0.3608
		critical      = false
	)
	if knockback {
		if k, ok := p.spearEnchantment(enchantment.Knockback); ok {
			inc := enchantment.Knockback.Force(k.Level())
			force += inc
			height += inc
		}
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleAttackEntity(ctx, living, &force, &height, &critical); ctx.Cancelled() {
		return false
	}

	java := javaCombat(p)
	immuneBefore := insideImmunity(living)
	accepted := false
	if damage {
		// Like in the Java Edition, the damage is the base damage of a player plus the relative speed times the
		// multiplier of the spear rounded down, with the bonus of Sharpness added on top.
		dmg := 1 + math.Floor(relativeSpeed*spear.ChargeMultiplier())
		bonus := 0.0
		if s, ok := p.spearEnchantment(enchantment.Sharpness); ok {
			bonus = p.sharpnessBonus(s.Level())
		}
		healthBefore := living.Health()
		n, result := living.Hurt(dmg+bonus, entity.AttackDamageSource{Attacker: p})
		accepted = result.Accepted()
		if accepted {
			p.javaDamageParticles(living, healthBefore)
		}
		p.tx.PlaySound(entity.EyePosition(living), sound.Attack{Damage: !mgl64.FloatEqual(n, 0)})
		if (accepted || java && knockback) && bonus > 0 {
			p.enchantedHitParticles(living)
		}
		// Fire Aspect bypasses shields in Bedrock Edition.
		if result.Accepted() || result.Blocked() {
			if f, ok := p.spearEnchantment(enchantment.FireAspect); ok {
				if flammable, ok := living.(entity.Flammable); ok {
					flammable.SetOnFire(enchantment.FireAspect.Duration(f.Level()))
				}
			}
		}
	} else {
		p.tx.PlaySound(entity.EyePosition(living), sound.Attack{})
	}
	if !accepted && !knockback {
		// Nothing happened to the target, so the spear isn't used either.
		return false
	}
	p.javaSpearSound(spear, "kinetic")
	if t, ok := living.(*Player); ok && java {
		extra := 0.0
		if knockback {
			extra = javaKnockback
		}
		if accepted {
			p.javaHitKnockback(t, !immuneBefore, javaKnockback, javaKnockback, extra)
		} else if !damage {
			p.javaHitKnockback(t, false, javaKnockback, javaKnockback, extra)
		}
		p.java.sprintUsed = true
	} else if knockback {
		living.KnockBack(p.Position(), force, height)
	}
	if java && knockback {
		p.javaAttackerSlow(false)
		if _, ok := p.spearEnchantment(enchantment.Knockback); ok {
			p.javaAttackerSlow(false)
		}
	}
	// Like in the Java Edition, every living entity that is affected costs the spear a durability point.
	p.damageHeldItem()
	p.Exhaust(0.1)
	return true
}

// spearEnchantment returns the enchantment of the type passed on the item held in the main hand.
func (p *Player) spearEnchantment(t item.EnchantmentType) (item.Enchantment, bool) {
	held, _ := p.HeldItems()
	return held.Enchantment(t)
}

// entityVelocity returns the velocity of an entity, or the zero vector if it has none.
func entityVelocity(e world.Entity) mgl64.Vec3 {
	if v, ok := e.(interface{ Velocity() mgl64.Vec3 }); ok {
		return v.Velocity()
	}
	return mgl64.Vec3{}
}

// AttributeSwapEnabled, if non-nil, is called to check if attribute swapping is
// allowed for a player. Attribute swapping is disabled for everyone while it is
// nil.
//
// Attribute swapping lets a player hit with one weapon and switch to another
// right before the hit lands: the damage is then dealt with the base attack
// damage of the first weapon (such as a sword or axe), but with the enchantments
// of the second one (such as the Breach of a mace). The attack must happen
// within AttributeSwapWindow of the slot switch.
var AttributeSwapEnabled func(p *Player) bool

// AttributeSwapWindow is the time after a hotbar slot change in which an attack
// still uses the base attack damage of the previously held item if attribute
// swapping is enabled. It is 250ms by default, the same as the reach swap and
// lunge swap windows, which leaves room for touch input and network jitter on
// Bedrock.
var AttributeSwapWindow = 250 * time.Millisecond

// The kinds of attribute swap that can be performed, see
// Player.notifyAttributeSwap.
const (
	// AttributeSwapBreach is a Breach swap: a weapon swapped to a Breach mace.
	AttributeSwapBreach = "breach swap"
	// AttributeSwapDensity is a Density swap: a weapon swapped to a Density mace
	// right before a smash attack, so that the hit has the base damage of the
	// weapon and the fall damage bonus of the Density enchantment.
	AttributeSwapDensity = "density swap"
	// AttributeSwapShieldDisable is an axe swap that disabled a shield.
	AttributeSwapShieldDisable = "axe swap shield disable"
	// AttributeSwapStunSlam is an axe to mace smash that disabled a shield.
	AttributeSwapStunSlam = "stun slam"
	// AttributeSwapLunge is a lunge swap: switching hotbar slots right after a
	// lunge, see LungeSwapWindow.
	AttributeSwapLunge = "lunge swap"
	// AttributeSwapReach is a reach swap: a mace that hit with the reach of a
	// spear that was held a moment ago, see ReachSwapWindow.
	AttributeSwapReach = "reach swap"
)

// notifyAttributeSwap tells the handler of the player that they performed an
// attribute swap of the kind passed, if the handler implements
// HandleAttributeSwap(*Player, string). It is used to show messages.
func (p *Player) notifyAttributeSwap(kind string) {
	if h, ok := p.Handler().(interface{ HandleAttributeSwap(*Player, string) }); ok {
		h.HandleAttributeSwap(p, kind)
	}
}

// LungeSwapWindow is the time after a lunge in which switching to a different
// hotbar slot counts as a lunge swap, if attribute swapping is enabled. A lunge
// swap resets the cooldown of the spear, so that it can jab (and lunge) again
// right away, and gives back the hunger that the lunge cost.
//
// The addon this mechanic was ported from allows a swap up to 2 ticks after the
// attack. Packets are handled on tick boundaries, so a swap 2 ticks later can
// land up to about 3 ticks (150ms) after the lunge in wall-clock time, which is
// the value used here.
var LungeSwapWindow = 250 * time.Millisecond

// rememberLunge stores that the player just lunged with the spear in the held
// slot, so that switching slots right after it can be recognised as a lunge
// swap. level is the level of the Lunge enchantment, and charged is whether the
// lunge cost the player any exhaustion.
func (p *Player) rememberLunge(level int, charged bool) {
	p.lungeAt, p.lungeSlot, p.lungeLevel, p.lungeCharged = time.Now(), int(*p.heldSlot), level, charged
}

// tryLungeSwap checks if the hotbar slot change away from slot from is a lunge
// swap and performs it if so: the cooldown of the spear is reset. The hunger
// that the lunge cost is not given back, so every lunge costs hunger. A lunge
// can only be swapped once, by the
// first slot change after it. It must be called after p.swapFrom was set to the
// item in the slot that is being switched away from.
func (p *Player) tryLungeSwap(from int) {
	at, slot := p.lungeAt, p.lungeSlot
	p.lungeAt = time.Time{}
	if at.IsZero() || slot != from || time.Since(at) > LungeSwapWindow {
		return
	}
	spear := p.swapFrom
	if _, ok := spear.Item().(item.Spear); !ok {
		// The spear broke from the lunge, or was moved out of the slot.
		return
	}
	if AttributeSwapEnabled == nil || !AttributeSwapEnabled(p) {
		return
	}

	// The hunger the lunge cost is deliberately not given back: a lunge swap
	// only resets the cooldown, every lunge still costs hunger.
	p.ResetCooldown(spear.Item())
	p.notifyAttributeSwap(AttributeSwapLunge)
}

// ReachSwapWindow is the time after switching away from a spear in which an
// attack with a mace still has the reach of that spear, if attribute swapping is
// enabled. The first attack after the switch uses up the reach swap, so every
// switch away from a spear gives one extended hit.
var ReachSwapWindow = 250 * time.Millisecond

// ReachSwapNormalReach is the distance in blocks, measured from the eyes of the
// player to the hitbox of the target, up to which a hit is just a normal hit.
// Only hits further away than this count as a reach swap.
var ReachSwapNormalReach = 3.0

// ReachSwapWeapon reports whether the item held after the switch may use a reach
// swap. Only maces can by default. To allow swords and axes too, return true for
// every item.Weapon here.
var ReachSwapWeapon = func(s item.Stack) bool {
	_, ok := s.Item().(item.Mace)
	return ok
}

// armReachSwap remembers the spear that the player is switching away from, so
// that an attack right after the switch can use its reach. It must be called
// after p.swapFrom and p.swapAt were set. Switching away from anything that is
// not a spear clears the reach swap, so spear -> sword -> mace gives nothing.
func (p *Player) armReachSwap() {
	if _, ok := p.swapFrom.Item().(item.Spear); !ok {
		p.consumeReachSwap()
		return
	}
	p.reachSwapSpear, p.reachSwapAt = p.swapFrom, p.swapAt
}

// consumeReachSwap uses up the reach swap, if there is one.
func (p *Player) consumeReachSwap() {
	p.reachSwapSpear, p.reachSwapAt = item.Stack{}, time.Time{}
}

// reachSwapReady returns the spear whose reach the player can use right now:
// they switched away from it less than ReachSwapWindow ago, hold an eligible
// weapon and attribute swapping is enabled for them. It does not use up the
// reach swap.
func (p *Player) reachSwapReady() (item.Spear, bool) {
	stack, at := p.reachSwapSpear, p.reachSwapAt
	if stack.Empty() || at.IsZero() || time.Since(at) > ReachSwapWindow {
		return item.Spear{}, false
	}
	spear, ok := stack.Item().(item.Spear)
	if !ok {
		return item.Spear{}, false
	}
	if held, _ := p.HeldItems(); held.Empty() || ReachSwapWeapon == nil || !ReachSwapWeapon(held) {
		return item.Spear{}, false
	}
	if AttributeSwapEnabled == nil || !AttributeSwapEnabled(p) {
		return item.Spear{}, false
	}
	return spear, true
}

// reachDistance returns the distance in blocks from the eyes of the player to
// the closest point of the hitbox of e.
func (p *Player) reachDistance(e world.Entity) float64 {
	var (
		bb       = e.H().Type().BBox(e).Translate(e.Position())
		eye      = entity.EyePosition(p)
		min, max = bb.Min(), bb.Max()
	)
	closest := mgl64.Vec3{
		math.Max(min[0], math.Min(eye[0], max[0])),
		math.Max(min[1], math.Min(eye[1], max[1])),
		math.Max(min[2], math.Min(eye[2], max[2])),
	}
	return eye.Sub(closest).Len()
}

// reachSwapHit reports whether attacking e now is a reach swap: the player can
// use the reach of a spear and e is further away than a normal hit reaches, but
// still within the reach of that spear.
func (p *Player) reachSwapHit(e world.Entity) bool {
	spear, ok := p.reachSwapReady()
	if !ok {
		return false
	}
	_, maxRange := spear.AttackRange(p.GameMode().CreativeInventory())
	d := p.reachDistance(e)
	return d > ReachSwapNormalReach && d <= maxRange+spear.HitboxMargin()
}

// tryReachSwapAttack is used when the client swung at nothing. If the player can
// use the reach of a spear, the closest living entity in the line of that spear
// is hit with the weapon in the main hand instead, which is how a reach swap
// looks to the server when the client did not see a target in reach of the mace.
// It returns true if an attack was made.
func (p *Player) tryReachSwapAttack() bool {
	spear, ok := p.reachSwapReady()
	if !ok || p.Dead() || !p.GameMode().AllowsInteraction() {
		return false
	}
	for _, t := range p.spearTargets(spear) {
		living, ok := t.e.(entity.Living)
		if !ok || living.Dead() {
			continue
		}
		p.consumeReachSwap()
		// Deal the hit with the mace alone: the base damage of the spear that was
		// held a moment ago (see attributeSwapSource) must not weaken it.
		p.swapFrom, p.swapAt = item.Stack{}, time.Time{}
		p.java.reachCharge = javaCombat(p)
		if !p.attackEntity(t.e, false) {
			return false
		}
		if t.distance > ReachSwapNormalReach {
			p.notifyAttributeSwap(AttributeSwapReach)
		}
		return true
	}
	return false
}

// ResetCooldown ends the cooldown of the item passed immediately, so that it can
// be used again, and tells the client about it. Items that share a cooldown
// category, such as all spears, all have their cooldown reset. If the item is
// nil nothing happens. The cooldown of shields is not affected, as it is kept
// in the shield state.
func (p *Player) ResetCooldown(it world.Item) {
	if it == nil {
		return
	}
	if name, _ := it.EncodeItem(); name == shieldItemName {
		return
	}
	delete(p.cooldowns, cooldownKey(it))
	p.session().ViewItemCooldown(it, 0)
}

// ShieldSwapWindow is the time after a player switches away from an axe in which
// their attacks still disable the shield of a target, if attribute swapping is
// enabled. It is about six ticks.
var ShieldSwapWindow = 300 * time.Millisecond

// SwapShieldDisableDuration returns how long an attack of the player disables a
// shield because they held an axe a moment ago, or 0 if they did not.
func (p *Player) SwapShieldDisableDuration() time.Duration {
	if AttributeSwapEnabled == nil || p.swapAxeAt.IsZero() || time.Since(p.swapAxeAt) > ShieldSwapWindow || !AttributeSwapEnabled(p) {
		return 0
	}
	return item.Axe{}.ShieldDisableDuration()
}

// javaAxeDamage returns the total attack damage that an axe has in Java Edition.
func javaAxeDamage(a item.Axe) float64 {
	switch a.Tier.Name {
	case "netherite":
		return 10
	case "diamond", "iron", "stone":
		return 9
	}
	return 7
}

// swapBaseDamage returns the Java Edition damage of an attribute swap hit before
// the critical multiplier, and the enchantment bonus of the held item that is
// added after it. The attack damage attribute still holds the modifiers of the
// previously held weapon, so the base is that weapon's total attack damage (no
// Bedrock +1 quirk). Strength and Weakness are flat attribute modifiers of +3
// and -4 per level.
func (p *Player) swapBaseDamage(weapon, held item.Stack) (dmg, enchantBonus float64) {
	dmg = 1
	if a, ok := weapon.Item().(item.Axe); ok {
		dmg = javaAxeDamage(a)
	} else if w, ok := weapon.Item().(item.Weapon); ok {
		dmg = w.AttackDamage()
	}
	if strength, ok := p.Effect(effect.Strength); ok {
		dmg += 3 * float64(strength.Level())
	}
	if weakness, ok := p.Effect(effect.Weakness); ok {
		dmg -= 4 * float64(weakness.Level())
	}
	if s, ok := held.Enchantment(enchantment.Sharpness); ok {
		enchantBonus = p.sharpnessBonus(s.Level())
	}
	return max(dmg, 0), enchantBonus
}

// AllowMaceWhileGliding controls whether mace smash hits and attribute swaps
// (such as Breach and Density swaps) are allowed while the player is gliding
// with an elytra.
//
// False (default) matches Java Edition: smash hits and attribute swaps do not
// work while gliding. True matches Bedrock Edition: both are allowed while
// gliding.
var AllowMaceWhileGliding = false

// attributeSwapSource returns the item that the base attack damage should be
// taken from if the attack happening now is an attribute swap. The swap is
// consumed, so it applies to a single attack only.
func (p *Player) attributeSwapSource() (item.Stack, bool) {
	prev, ok := p.peekAttributeSwap()
	p.swapFrom, p.swapAt = item.Stack{}, time.Time{}
	return prev, ok
}

// peekAttributeSwap is attributeSwapSource without consuming the swap.
func (p *Player) peekAttributeSwap() (item.Stack, bool) {
	prev, at := p.swapFrom, p.swapAt
	if AttributeSwapEnabled == nil || prev.Empty() || time.Since(at) > AttributeSwapWindow {
		return item.Stack{}, false
	}
	if !AllowMaceWhileGliding && p.Gliding() {
		return item.Stack{}, false
	}
	// Only weapons carry base attack damage worth swapping from. Switching from
	// an ender pearl or a food item must not turn the attack into a fist hit.
	if _, ok := prev.Item().(item.Weapon); !ok {
		return item.Stack{}, false
	}
	if !AttributeSwapEnabled(p) {
		return item.Stack{}, false
	}
	return prev, true
}

// holdsTotem checks if the entity passed holds a totem of undying in either of
// its hands.
func holdsTotem(e world.Entity) bool {
	h, ok := e.(interface {
		HeldItems() (item.Stack, item.Stack)
	})
	if !ok {
		return false
	}
	main, off := h.HeldItems()
	_, a := main.Item().(item.Totem)
	_, b := off.Item().(item.Totem)
	return a || b
}

// maceSmashing checks if the player is currently falling far enough for an
// attack with a mace to be a smash attack.
func (p *Player) maceSmashing() bool {
	return p.fallDistance > item.MaceSmashMinFall && !p.OnGround() && !p.Flying() && (AllowMaceWhileGliding || !p.Gliding())
}

// MaceWindBurstLaunchScale is no longer used: Wind Burst is an explosion with the knockback multiplier of
// Java Edition now, see enchantment.WindBurst.KnockbackMultiplier.
//
// Deprecated: it has no effect.
var MaceWindBurstLaunchScale = 1.0

// OnMaceSmash, if non-nil, is called after a player lands a mace smash attack
// on a target. It may be used to keep statistics.
var OnMaceSmash func(p *Player, target world.Entity)

// smashEffects applies everything that happens when a smash attack with a mace
// lands on target: the sound and particles, the knockback of nearby entities,
// the launch of the Wind Burst enchantment and the reset of the fall distance
// of the player.
func (p *Player) smashEffects(target world.Entity, force, height, fallDistance float64, held item.Stack) {
	pos := target.Position()
	if OnMaceSmash != nil {
		OnMaceSmash(p, target)
	}

	onGround := true
	if g, ok := target.(interface{ OnGround() bool }); ok {
		onGround = g.OnGround()
	}
	p.tx.PlaySound(pos, sound.MaceSmash{Ground: onGround, Heavy: fallDistance > item.MaceHeavySmashFall})
	if onGround {
		below := p.tx.Block(cube.PosFromVec3(pos.Sub(mgl64.Vec3{0, 0.5})))
		p.tx.AddParticle(pos, particle.SmashAttack{Block: below})
	}

	// Like in Java Edition (MaceItem.hurtEnemy), a smash cancels the vertical motion of the attacker (leaving
	// 0.01 so it does not stick to the ground), keeps the horizontal motion, and makes the fall below the point of
	// the smash the only part of the next fall that can deal fall damage.
	java := javaCombat(p)
	if java {
		// Java sends the velocity its server holds, which drops most of the horizontal momentum of the client.
		v := p.JavaMotion()
		v[1] = 0.01
		p.java.motion = v
		p.applyKnockbackVelocity(v)
	} else {
		p.SetClientMotionY(0.01)
	}
	y := p.Position()[1]
	if p.fallImpact && p.fallImpactY <= y {
		y = p.fallImpactY
	}
	p.NegateFallDamageAbove(y)

	// Entities around the target are pushed away from it with a power that falls off with the distance, twice as
	// much after a heavy smash (a fall of more than 5 blocks).
	r := item.MaceSmashRadius
	multiplier := 1.0
	if fallDistance > item.MaceHeavySmashFall {
		multiplier = 2
	}
	for other := range p.tx.EntitiesWithin(cube.Box(-r, -r, -r, r, r, r).Translate(pos)) {
		if other.H() == target.H() || other.H() == p.H() {
			continue
		}
		l, ok := other.(entity.Living)
		if !ok || l.Dead() {
			continue
		}
		if fs, ok := other.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
			continue
		}
		if g, ok := other.(interface{ GameMode() world.GameMode }); ok && !g.GameMode().HasCollision() {
			continue
		}
		// Creative players that are flying take no knockback.
		if f, ok := other.(interface{ Flying() bool }); ok && f.Flying() {
			if g, ok := other.(interface{ GameMode() world.GameMode }); ok && g.GameMode().CreativeInventory() {
				continue
			}
		}
		direction := other.Position().Sub(pos)
		dist := direction.Len()
		if dist > r {
			continue
		}
		resistance := 0.0
		if pl, ok := other.(*Player); ok {
			resistance = pl.Armour().KnockBackResistance()
		}
		power := (r - dist) * 0.7 * multiplier * (1 - resistance)
		if power <= 0 {
			continue
		}
		var horizontal mgl64.Vec3
		if dist > 0 {
			horizontal = direction.Mul(power / dist)
		}
		// Java adds the horizontal push, but a fixed 0.7 upwards, to the motion of the entity.
		impulse := mgl64.Vec3{horizontal[0], 0.7, horizontal[2]}
		if t, ok := other.(*Player); ok && javaCombat(t) {
			t.java.motion = t.JavaMotion().Add(impulse)
			t.applyKnockbackVelocity(t.java.motion)
		} else if imp, ok := other.(interface{ AddImpulse(mgl64.Vec3) }); ok {
			imp.AddImpulse(impulse)
		} else if mover, ok := other.(interface {
			SetVelocity(mgl64.Vec3)
			Velocity() mgl64.Vec3
		}); ok {
			mover.SetVelocity(mover.Velocity().Add(impulse))
		}
	}

	// Wind Burst is an explosion at the feet of the attacker that deals no damage, and pushes everyone around,
	// the attacker included, away from it with the knockback multiplier of the level.
	if wb, ok := held.Enchantment(enchantment.WindBurst); ok && !p.Flying() && fallDistance >= item.MaceSmashMinFall {
		entity.WindBurstExplosion(p.tx, p.Position(), enchantment.WindBurst.Radius(wb.Level()), enchantment.WindBurst.KnockbackMultiplier(wb.Level()))
	}
	// Smashing resets the fall distance, so the next smash needs a new fall.
	p.ResetFallDistance()
}

// StartBreaking makes the player start breaking the block at the position passed using the item currently
// held in its main hand.
// If no block is present at the position, or if the block is out of range, StartBreaking will return
// immediately and the block will not be broken. StartBreaking will stop the breaking of any block that the
// player might be breaking before this method is called.
func (p *Player) StartBreaking(pos cube.Pos, face cube.Face) {
	p.AbortBreaking()
	// A left click on a block swings in Java, whatever comes of it. That of a spear is a jab instead.
	if held, _ := p.HeldItems(); javaCombat(p) {
		if _, spear := held.Item().(item.Spear); !spear {
			p.ResetAttackCharge()
		}
	}
	if _, air := p.tx.Block(pos).(block.Air); air || !p.canReach(pos.Vec3Centre()) {
		// The block was either out of range or air, so it can't be broken by the player.
		return
	}
	if _, ok := p.tx.Block(pos.Side(face)).(block.Fire); ok {
		ctx := NewEventContext(p.tx, p)
		if p.Handler().HandleFireExtinguish(ctx, pos); ctx.Cancelled() {
			// Resend the block because on client side that was extinguished
			p.resendNearbyBlocks(pos, face)
			return
		}

		p.tx.SetBlock(pos.Side(face), nil, nil)
		p.tx.PlaySound(pos.Vec3(), sound.FireExtinguish{})
		return
	}

	held, _ := p.HeldItems()
	if _, ok := held.Item().(item.Spear); ok {
		// Spears can't break blocks.
		return
	}
	if _, ok := held.Item().(item.Sword); ok && p.GameMode().CreativeInventory() {
		// Can't break blocks with a sword in creative mode.
		return
	}
	// Note: We intentionally store this regardless of whether the breaking proceeds, so that we
	// can resend the block to the client when it tries to break the block regardless.
	p.breakingPos = pos

	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleStartBreak(ctx, pos); ctx.Cancelled() {
		return
	}
	if punchable, ok := p.tx.Block(pos).(block.Punchable); ok {
		punchable.Punch(pos, face, p.tx, p)
	}

	p.breaking, p.breakingFace = true, face
	p.SwingArm()

	if p.GameMode().CreativeInventory() {
		return
	}
	p.lastBreakDuration = p.breakTime(pos)
	for _, viewer := range p.viewers() {
		viewer.ViewBlockAction(pos, block.StartCrackAction{BreakTime: p.lastBreakDuration})
	}
}

// breakTime returns the time needed to break a block at the position passed, taking into account the item
// held, if the player is on the ground/underwater and if the player has any effects.
func (p *Player) breakTime(pos cube.Pos) time.Duration {
	held, _ := p.HeldItems()
	return block.BreakDuration(p.tx.Block(pos), held, p.breakContext())
}

// breakContext returns the block.BreakContext describing the status effects and environment currently
// affecting how quickly the player breaks blocks.
func (p *Player) breakContext() block.BreakContext {
	_, aquaAffinity := p.Armour().Helmet().Enchantment(enchantment.AquaAffinity)
	ctx := block.BreakContext{
		Underwater:   p.insideOfWater(),
		AquaAffinity: aquaAffinity,
		Airborne:     !p.OnGround(),
		Flying:       p.Flying(),
	}
	if e, ok := p.Effect(effect.Haste); ok {
		ctx.HasteLevel = e.Level()
	}
	if e, ok := p.Effect(effect.ConduitPower); ok {
		ctx.ConduitPowerLevel = e.Level()
	}
	if e, ok := p.Effect(effect.MiningFatigue); ok {
		ctx.MiningFatigueLevel = e.Level()
	}
	return ctx
}

// FinishBreaking makes the player finish breaking the block it is currently breaking, or returns immediately
// if the player isn't breaking anything.
// FinishBreaking will stop the animation and break the block.
func (p *Player) FinishBreaking() {
	if !p.breaking {
		p.resendNearbyBlock(p.breakingPos)
		return
	}
	p.AbortBreaking()
	p.BreakBlock(p.breakingPos)
}

// AbortBreaking makes the player stop breaking the block it is currently breaking, or returns immediately
// if the player isn't breaking anything.
// Unlike FinishBreaking, AbortBreaking does not stop the animation.
func (p *Player) AbortBreaking() {
	if !p.breaking {
		return
	}
	p.breaking, p.breakCounter = false, 0
	for _, viewer := range p.viewers() {
		viewer.ViewBlockAction(p.breakingPos, block.StopCrackAction{})
	}
}

// ContinueBreaking makes the player continue breaking the block it started breaking after a call to
// Player.StartBreaking().
// The face passed is used to display particles on the side of the block broken.
func (p *Player) ContinueBreaking(face cube.Face) {
	if !p.breaking {
		return
	}
	pos := p.breakingPos
	b := p.tx.Block(pos)
	// Java swings every tick while mining. It stops once the block is gone or out of reach, which a client doesn't
	// always tell the server.
	if _, air := b.(block.Air); !air && p.canReach(pos.Vec3Centre()) {
		p.ResetAttackCharge()
	}
	p.tx.AddParticle(pos.Vec3(), particle.PunchBlock{Block: b, Face: face})

	if p.breakCounter++; p.breakCounter%5 == 0 {
		p.SwingArm()

		// We send this sound only every so often. Vanilla doesn't send it every tick while breaking
		// either. Every 5 ticks seems accurate.
		p.tx.PlaySound(pos.Vec3(), sound.BlockBreaking{Block: b})
	}
	if breakTime := p.breakTime(pos); breakTime != p.lastBreakDuration {
		for _, viewer := range p.viewers() {
			viewer.ViewBlockAction(pos, block.ContinueCrackAction{BreakTime: breakTime})
		}
		p.lastBreakDuration = breakTime
	}
}

// PlaceBlock makes the player place the block passed at the position passed, granted it is within the range
// of the player.
// An item.UseContext may be passed to obtain information on if the block placement was successful. (SubCount will
// be incremented). Nil may also be passed for the context parameter.
func (p *Player) PlaceBlock(pos cube.Pos, b world.Block, ctx *item.UseContext) {
	ignoreBBox := ctx != nil && ctx.IgnoreBBox
	if !p.placeBlock(pos, b, ignoreBBox) {
		return
	}
	if ctx != nil {
		ctx.CountSub++
	}
}

// placeBlock makes the player place the block passed at the position passed, granted it is within the range
// of the player. A bool is returned indicating if a block was placed successfully.
func (p *Player) placeBlock(pos cube.Pos, b world.Block, ignoreBBox bool) bool {
	if !p.canReach(pos.Vec3Centre()) || !p.GameMode().AllowsEditing() {
		p.resendNearbyBlocks(pos, cube.Faces()...)
		return false
	}
	if obstructed, selfOnly := p.obstructedPos(pos, b); obstructed && !ignoreBBox {
		if !selfOnly {
			// Only resend blocks if there were other entities blocking the
			// placement than the player itself. Resending blocks placed inside
			// the player itself leads to synchronisation issues.
			p.resendNearbyBlocks(pos, cube.Faces()...)
		}
		return false
	}

	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleBlockPlace(ctx, pos, b); ctx.Cancelled() {
		p.resendNearbyBlocks(pos, cube.Faces()...)
		return false
	}
	p.tx.SetBlock(pos, b, nil)
	p.tx.PlaySound(pos.Vec3(), sound.BlockPlace{Block: b})
	p.SwingArm()
	return true
}

// obstructedPos checks if the position passed is obstructed if the block
// passed is attempted to be placed. The function returns true as the first
// bool if there is an entity in the way that could prevent the block from
// being placed.
// If the only entity preventing the block from being placed is the player
// itself, the second bool returned is true too.
func (p *Player) obstructedPos(pos cube.Pos, b world.Block) (obstructed, selfOnly bool) {
	blockBoxes := b.Model().BBox(pos, p.tx)
	for i, box := range blockBoxes {
		blockBoxes[i] = box.Translate(pos.Vec3())
	}

	for e := range p.tx.EntitiesWithin(cube.Box(-3, -3, -3, 3, 3, 3).Translate(pos.Vec3())) {
		if fs, ok := e.(world.FakeSpectator); ok && fs.IsFakeSpectating() {
			continue
		}
		if g, ok := e.(interface{ GameMode() world.GameMode }); ok && !g.GameMode().HasCollision() {
			continue
		}
		t := e.H().Type()
		switch t {
		case entity.ItemType, entity.ArrowType, entity.ExperienceOrbType:
			continue
		default:
			if cube.AnyIntersections(blockBoxes, t.BBox(e).Translate(e.Position()).Grow(-1e-4)) {
				obstructed = true
				if e.H() == p.handle {
					continue
				}
				return true, false
			}
		}
	}
	return obstructed, true
}

// BreakBlock makes the player break a block in the world at a position passed. If the player is unable to
// reach the block passed, the method returns immediately.
func (p *Player) BreakBlock(pos cube.Pos) {
	b := p.tx.Block(pos)
	if _, air := b.(block.Air); air {
		// Don't do anything if the position broken is already air.
		return
	}
	if !p.canReach(pos.Vec3Centre()) || !p.GameMode().AllowsEditing() {
		p.resendNearbyBlocks(pos)
		return
	}
	if _, breakable := b.(block.Breakable); !breakable && !p.GameMode().CreativeInventory() {
		p.resendNearbyBlocks(pos)
		return
	}
	held, _ := p.HeldItems()
	drops := p.drops(held, b)

	xp := 0
	if breakable, ok := b.(block.Breakable); ok && !p.GameMode().CreativeInventory() {
		if _, hasSilkTouch := held.Enchantment(enchantment.SilkTouch); !hasSilkTouch {
			xp = breakable.BreakInfo().XPDrops.RandomValue()
		}
	}

	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleBlockBreak(ctx, pos, &drops, &xp); ctx.Cancelled() {
		p.resendNearbyBlocks(pos)
		return
	}
	held, left := p.HeldItems()

	p.SwingArm()
	p.tx.SetBlock(pos, nil, nil)
	p.tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: b})

	if breakable, ok := b.(block.Breakable); ok {
		info := breakable.BreakInfo()
		if info.BreakHandler != nil {
			info.BreakHandler(pos, p.tx, p)
		}
		for _, orb := range entity.NewExperienceOrbs(pos.Vec3Centre(), xp) {
			p.tx.AddEntity(orb)
		}
	}
	for _, drop := range drops {
		opts := world.EntitySpawnOpts{Position: pos.Vec3Centre(), Velocity: mgl64.Vec3{rand.Float64()*0.2 - 0.1, 0.2, rand.Float64()*0.2 - 0.1}}
		p.tx.AddEntity(entity.NewItem(opts, drop))
	}

	p.Exhaust(0.005)
	// Only blocks that naturally break instantly (zero hardness) cost no durability; a block made to break
	// within one tick by a fast tool or status effects still consumes durability.
	if block.BreaksInstantly(b) {
		return
	}
	if durable, ok := held.Item().(item.Durable); ok {
		p.SetHeldItems(p.damageItem(held, durable.DurabilityInfo().BreakDurability), left)
	}
}

// drops returns the drops that the player can get from the block passed using the item held.
func (p *Player) drops(held item.Stack, b world.Block) []item.Stack {
	t, ok := held.Item().(item.Tool)
	if !ok {
		t = item.ToolNone{}
	}
	var drops []item.Stack
	if breakable, ok := b.(block.Breakable); ok && !p.GameMode().CreativeInventory() {
		if breakable.BreakInfo().Harvestable(t) {
			drops = breakable.BreakInfo().Drops(t, held.Enchantments())
		}
	} else if it, ok := b.(world.Item); ok && !p.GameMode().CreativeInventory() {
		drops = []item.Stack{item.NewStack(it, 1)}
	}
	return drops
}

// PickBlock makes the player pick a block in the world at a position passed. If the player is unable to
// pick the block, the method returns immediately.
func (p *Player) PickBlock(pos cube.Pos) {
	if !p.canReach(pos.Vec3()) {
		return
	}

	b := p.tx.Block(pos)

	var pickedItem item.Stack
	if pi, ok := b.(block.Pickable); ok {
		pickedItem = pi.Pick()
	} else if i, ok := b.(world.Item); ok {
		it, _ := world.ItemByName(i.EncodeItem())
		pickedItem = item.NewStack(it, 1)
	} else {
		return
	}

	slot, found := p.Inventory().First(pickedItem)
	if !found && !p.GameMode().CreativeInventory() {
		return
	}

	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleBlockPick(ctx, pos, b); ctx.Cancelled() {
		return
	}
	_, offhand := p.HeldItems()

	if found {
		if slot < 9 {
			_ = p.SetHeldSlot(slot)
			return
		}
		_ = p.Inventory().Swap(slot, int(*p.heldSlot))
		return
	}

	firstEmpty, emptyFound := p.Inventory().FirstEmpty()
	if !emptyFound {
		p.SetHeldItems(pickedItem, offhand)
		return
	}
	if firstEmpty < 9 {
		_ = p.SetHeldSlot(firstEmpty)
		_ = p.Inventory().SetItem(firstEmpty, pickedItem)
		return
	}
	_ = p.Inventory().Swap(firstEmpty, int(*p.heldSlot))
	p.SetHeldItems(pickedItem, offhand)
}

// Teleport teleports the player to a target position in the world. Unlike Move, it immediately changes the
// position of the player, rather than showing an animation.
func (p *Player) Teleport(pos mgl64.Vec3) {
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleTeleport(ctx, pos); ctx.Cancelled() {
		return
	}
	p.forceTeleport(pos)
}

// forceTeleport teleports the player without calling the Handler.
// It also wakes up the player from sleep.
func (p *Player) forceTeleport(pos mgl64.Vec3) {
	p.Wake()
	p.teleport(pos)
}

// teleport teleports the player to a target position in the world without updating non-positional state.
func (p *Player) teleport(pos mgl64.Vec3) {
	p.java.motion, p.java.hasPrev = mgl64.Vec3{}, false
	for _, v := range p.viewers() {
		v.ViewEntityTeleport(p, pos)
	}
	p.data.Pos = pos
	p.data.Vel = mgl64.Vec3{}
	p.botMotion = mgl64.Vec3{}
	p.ResetFallDistance()
	p.resetImpulseContext()
}

// SmoothTeleport moves the player to pos like Teleport, but without the
// client-side snap: the player's own client is sent a normal-mode move (see
// session.ViewSmoothMove) so it slides to pos, and every other viewer gets an
// ordinary non-teleport movement update so they see the player slide too.
// Server-side state (position, velocity, fall distance) changes immediately,
// exactly as with Teleport, and the Handler's HandleTeleport is still called.
func (p *Player) SmoothTeleport(pos mgl64.Vec3) {
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleTeleport(ctx, pos); ctx.Cancelled() {
		return
	}
	p.Wake()

	rot, onGround := p.Rotation(), p.OnGround()
	for _, v := range p.viewers() {
		if s, ok := v.(*session.Session); ok && p.s != nil && s == p.s {
			s.ViewSmoothMove(p, pos)
			continue
		}
		v.ViewEntityMovement(p, pos, rot, onGround)
	}
	p.data.Pos = pos
	p.data.Vel = mgl64.Vec3{}
	p.botMotion = mgl64.Vec3{}
	p.ResetFallDistance()
}

// Move moves the player from one position to another in the world, by adding the delta passed to the current
// position of the player.
// Move also rotates the player, adding deltaYaw and deltaPitch to the respective values.
func (p *Player) Move(deltaPos mgl64.Vec3, deltaYaw, deltaPitch float64) {
	if p.Dead() || (deltaPos.ApproxEqual(mgl64.Vec3{}) && mgl64.FloatEqual(deltaYaw, 0) && mgl64.FloatEqual(deltaPitch, 0)) {
		p.prevOnGround = p.onGround
		p.velAge = 0
		p.onGround = true
		p.updateFallState(deltaPos.Y())
		// No movement this tick, so the velocity is zero. Without this a stale
		// velocity from the last movement lingers (e.g. a falling velocity while
		// standing still) and is wrongly added to knockback.
		if !p.Dead() {
			p.data.Vel = mgl64.Vec3{}
		}
		return
	}
	if p.immobile {
		if mgl64.FloatEqual(deltaYaw, 0) && mgl64.FloatEqual(deltaPitch, 0) {
			// If only the position was changed, don't continue with the movement when immobile.
			return
		}
		// Still update rotation if it was changed.
		deltaPos = mgl64.Vec3{}
	}
	var (
		pos         = p.Position()
		res, resRot = pos.Add(deltaPos), p.Rotation().Add(cube.Rotation{deltaYaw, deltaPitch})
	)
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleMove(ctx, res, resRot); ctx.Cancelled() {
		if p.session() != session.Nop && pos.ApproxEqual(p.Position()) {
			// The position of the player was changed and the event cancelled. This means we still need to notify the
			// player of this movement change.
			p.teleport(pos)
		}
		return
	}
	for _, v := range p.viewers() {
		v.ViewEntityMovement(p, res, resRot, p.OnGround())
	}

	p.data.Pos = res
	p.data.Rot = resRot
	p.velAge = 0
	if deltaPos.Len() <= 3 {
		// Only update velocity if the player is not moving too fast to prevent potential OOMs.
		p.data.Vel = deltaPos
		p.checkBlockCollisions(deltaPos)
	}

	horizontalVel := deltaPos
	horizontalVel[1] = 0
	if p.Gliding() {
		p.lastGlideVel = horizontalVel
		p.lastGlideAt = time.Now()
		if deltaPos.Y() >= -0.5 {
			p.fallDistance = 1.0
		}
		if p.collidedHorizontally {
			if force := horizontalVel.Len()*10.0 - 3.0; force > 0.0 {
				p.tx.PlaySound(p.Position(), sound.Fall{Distance: force})
				p.Hurt(force, entity.GlideDamageSource{})
			}
		}
	}

	_, submergedBefore := p.tx.Liquid(cube.PosFromVec3(pos.Add(mgl64.Vec3{0, p.EyeHeight()})))
	_, submergedAfter := p.tx.Liquid(cube.PosFromVec3(res.Add(mgl64.Vec3{0, p.EyeHeight()})))
	if submergedBefore != submergedAfter {
		// Player wasn't either breathing before and no longer isn't, or wasn't breathing before and now is,
		// so send the updated metadata.
		p.session().ViewEntityState(p)
	}

	p.prevOnGround = p.onGround
	p.onGround = p.checkOnGround(deltaPos)
	p.updateFallState(deltaPos.Y())

	if javaCombat(p) {
		if points := p.javaMoveExhaustion(deltaPos); points > 0 {
			p.Exhaust(points)
		}
	} else if p.Swimming() {
		p.Exhaust(0.01 * horizontalVel.Len())
	} else if p.Sprinting() {
		p.Exhaust(0.1 * horizontalVel.Len())
	}
}

// Displace moves the player by a server-authoritative relative delta, clipped against block collision boxes.
func (p *Player) Displace(deltaPos mgl64.Vec3) {
	if p.Dead() || deltaPos.ApproxEqual(mgl64.Vec3{}) {
		return
	}
	pos := p.Position()
	deltaPos, velocity := p.mc.CheckCollision(p.tx, p, pos, deltaPos)
	if deltaPos.ApproxEqual(mgl64.Vec3{}) {
		return
	}
	res := pos.Add(deltaPos)
	for _, v := range p.viewers() {
		v.ViewEntityDisplacement(p, res, p.Rotation(), p.OnGround())
	}
	p.data.Pos, p.data.Vel = res, velocity
	p.checkBlockCollisions(deltaPos)
	p.onGround = p.checkOnGround(deltaPos)
	p.updateFallState(deltaPos[1])
}

// Position returns the current position of the player. It may be changed as the player moves or is moved
// around the world.
func (p *Player) Position() mgl64.Vec3 {
	return p.data.Pos
}

// Velocity returns the players current velocity. If there is an attached session, this will be empty.
func (p *Player) Velocity() mgl64.Vec3 {
	return p.data.Vel
}

// SetVelocity updates the player's velocity. If there is an attached session, this will just send
// the velocity to the player session for the player to update.
func (p *Player) SetVelocity(velocity mgl64.Vec3) {
	if p.session() == session.Nop {
		p.data.Vel = velocity
		return
	}
	for _, v := range p.viewers() {
		v.ViewEntityVelocity(p, velocity)
	}
}

// ThrowMotion returns the movement of the player that is added to the launch velocity of the projectiles it
// throws or shoots, see entity.PrepareProjectile. It is the movement of the last movement packet, like Java
// Edition's getKnownMovement. Players without a session, such as bots, send no packets: they return the movement
// passed to SetThrowMotion, which is zero unless whatever moves them sets it.
func (p *Player) ThrowMotion() mgl64.Vec3 {
	if p.session() == session.Nop {
		return p.botMotion
	}
	return p.data.Vel
}

// SetThrowMotion sets the movement that ThrowMotion returns for a player without a session. The code that moves such
// a player calls it with the movement of its last tick to make their throws inherit it, and must then aim with that
// in mind. It does nothing for players with a session.
func (p *Player) SetThrowMotion(movement mgl64.Vec3) {
	p.botMotion = movement
}

// ClientMotion returns the motion the client of the player is estimated to have at the start of its next tick: the
// value that Java Edition's deltaMovement holds when an explosion or an enchantment adds an impulse to it. The
// client reports positions, not velocities, so it is derived from the movement of the last movement packet by
// applying the movement physics of the tick that followed it: gravity and drag on the Y axis, and air or block
// friction on the X and Z axes. Without a session, the velocity of the player is returned as it is.
func (p *Player) ClientMotion() mgl64.Vec3 {
	if p.session() == session.Nop {
		return p.data.Vel
	}
	if p.hasMotionOverride {
		return p.motionOverride
	}
	d := p.data.Vel
	if p.Gliding() || p.Flying() || p.inLiquid() {
		// These don't follow the ground movement physics, so the movement is the best estimate.
		return d
	}
	if p.onGround && d[1] <= 0 {
		// Landing or standing on a block cancels the vertical movement before gravity is applied, which makes
		// the motion of a player that stands on the ground -0.0784, not 0.
		d[1] = 0
	}
	return p.stepMotion(d)
}

// stepMotion applies the movement physics of a single tick to the movement d of the previous tick and returns the
// resulting motion for the next one. Player movement is the same in Java and Bedrock Edition: v = (v - 0.08) * 0.98
// on the Y axis, and 0.91 (times the friction of the block below if the player was on the ground) on X and Z.
func (p *Player) stepMotion(d mgl64.Vec3) mgl64.Vec3 {
	friction := 0.91
	if p.prevOnGround {
		blockFriction := 0.6
		if f, ok := p.tx.Block(cube.PosFromVec3(p.Position()).Side(cube.FaceDown)).(interface{ Friction() float64 }); ok {
			blockFriction = f.Friction()
		}
		friction *= blockFriction
	}
	return mgl64.Vec3{d[0] * friction, (d[1] - 0.08) * 0.98, d[2] * friction}
}

// inLiquid checks if the feet or the eyes of the player are inside a liquid.
func (p *Player) inLiquid() bool {
	for _, y := range [...]float64{0, p.EyeHeight()} {
		if _, ok := p.tx.Liquid(cube.PosFromVec3(p.Position().Add(mgl64.Vec3{0, y}))); ok {
			return true
		}
	}
	return false
}

// AddImpulse adds an impulse to the motion of the player, like Java Edition does with
// Entity#addDeltaMovement and pushFromExplosion. The motion of the client is replaced by its estimated current
// motion (see ClientMotion) plus the impulse, so the momentum the player already has, such as the upwards
// speed of a jump, is kept. SetVelocity would replace the motion of the player with the velocity passed.
func (p *Player) AddImpulse(impulse mgl64.Vec3) {
	// Java's server keeps the impulses that are not melee knockback.
	p.java.motion = p.java.motion.Add(impulse)
	if p.session() == session.Nop {
		p.data.Vel = p.data.Vel.Add(impulse)
		return
	}
	p.sendMotion(p.ClientMotion().Add(impulse))
}

// SetClientMotionY sets the vertical motion of the player to y, keeping the horizontal motion the client has, like
// Java Edition does with setDeltaMovement(getDeltaMovement().with(Axis.Y, y)).
func (p *Player) SetClientMotionY(y float64) {
	if p.session() == session.Nop {
		p.data.Vel[1] = y
		return
	}
	v := p.ClientMotion()
	v[1] = y
	p.sendMotion(v)
}

// sendMotion sends the motion passed to the client of the player and remembers it, see AddImpulse.
func (p *Player) sendMotion(v mgl64.Vec3) {
	p.motionOverride, p.hasMotionOverride, p.motionOverrideAge = v, true, 0
	for _, viewer := range p.viewers() {
		viewer.ViewEntityVelocity(p, v)
	}
}

// Rotation returns the yaw and pitch of the player in degrees. Yaw is horizontal rotation (rotation around the
// vertical axis, 0 when facing forward), pitch is vertical rotation (rotation around the horizontal axis, also 0
// when facing forward).
func (p *Player) Rotation() cube.Rotation {
	return p.data.Rot
}

// Collect makes the player collect the item stack passed, adding it to the inventory. The amount of items that could
// be added is returned.
func (p *Player) Collect(s item.Stack) (int, bool) {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return 0, false
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemPickup(ctx, &s); ctx.Cancelled() {
		return 0, false
	}
	var added int
	if _, offHand := p.HeldItems(); !offHand.Empty() && offHand.Comparable(s) {
		added, _ = p.offHand.AddItem(s)
	}
	if s.Count() != added {
		n, _ := p.Inventory().AddItem(s.Grow(-added))
		added += n
	}
	return added, true
}

// Experience returns the amount of experience the player has.
func (p *Player) Experience() int {
	return p.experience.Experience()
}

// EnchantmentSeed is a seed used to calculate random enchantments with enchantment tables.
func (p *Player) EnchantmentSeed() int64 {
	return p.enchantSeed
}

// ResetEnchantmentSeed resets the enchantment seed to a new random value.
func (p *Player) ResetEnchantmentSeed() {
	p.enchantSeed = rand.Int64()
}

// AddExperience adds experience to the player.
func (p *Player) AddExperience(amount int) int {
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleExperienceGain(ctx, &amount); ctx.Cancelled() {
		return 0
	}
	before := p.experience.Level()
	level, _ := p.experience.Add(amount)
	if level/5 > before/5 {
		p.PlaySound(sound.LevelUp{})
	} else if amount > 0 {
		p.PlaySound(sound.Experience{})
	}
	p.session().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
	return amount
}

// RemoveExperience removes experience from the player.
func (p *Player) RemoveExperience(amount int) {
	p.experience.Add(-amount)
	p.session().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
}

// ExperienceLevel returns the experience level of the player.
func (p *Player) ExperienceLevel() int {
	return p.experience.Level()
}

// SetExperienceLevel sets the experience level of the player. The level must have a value between 0 and 2,147,483,647,
// otherwise the method panics.
func (p *Player) SetExperienceLevel(level int) {
	p.experience.SetLevel(level)
	p.session().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
}

// ExperienceProgress returns the experience progress of the player.
func (p *Player) ExperienceProgress() float64 {
	return p.experience.Progress()
}

// SetExperienceProgress sets the experience progress of the player. The progress must have a value between 0.0 and 1.0, otherwise
// the method panics.
func (p *Player) SetExperienceProgress(progress float64) {
	p.experience.SetProgress(progress)
	p.session().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
}

// CanCollectExperience checks if the player can collect experience, which is true if the player is not dead,
// is in a game mode that allows interaction and if 100ms have passed since the last experience collection.
func (p *Player) CanCollectExperience() bool {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return false
	}
	if last := p.lastXPPickup; last != nil && time.Since(*last) < time.Millisecond*100 {
		return false
	}
	return true
}

// CollectExperience makes the player collect the experience points passed, adding it to the experience manager. A bool
// is returned indicating whether the player was able to collect the experience or not, due to the 100ms delay between
// experience collection or if the player was dead or in a game mode that doesn't allow collection.
func (p *Player) CollectExperience(value int) bool {
	if !p.CanCollectExperience() {
		return false
	}
	value = p.mendItems(value)
	now := time.Now()
	p.lastXPPickup = &now
	if value > 0 {
		return p.AddExperience(value) > 0
	}

	p.PlaySound(sound.Experience{})
	return true
}

// mendItems handles the mending enchantment when collecting experience, it then returns the leftover experience.
func (p *Player) mendItems(xp int) int {
	mendingItems := make([]item.Stack, 0, 6)
	held, offHand := p.HeldItems()
	if _, ok := offHand.Enchantment(enchantment.Mending); ok && offHand.Durability() < offHand.MaxDurability() {
		mendingItems = append(mendingItems, offHand)
	}
	if _, ok := held.Enchantment(enchantment.Mending); ok && held.Durability() < held.MaxDurability() {
		mendingItems = append(mendingItems, held)
	}
	for _, i := range p.Armour().Items() {
		if i.Durability() == i.MaxDurability() {
			continue
		}
		if _, ok := i.Enchantment(enchantment.Mending); ok {
			mendingItems = append(mendingItems, i)
		}
	}
	length := len(mendingItems)
	if length == 0 {
		return xp
	}
	foundItem := mendingItems[rand.IntN(length)]
	repairAmount := math.Min(float64(foundItem.MaxDurability()-foundItem.Durability()), float64(xp*2))
	repairedItem := foundItem.WithDurability(foundItem.Durability() + int(repairAmount))
	if repairAmount >= 2 {
		// mending removes 1 experience point for every 2 durability points. If the repaired durability is less than 2,
		// then no experience is removed.
		xp -= int(math.Ceil(repairAmount / 2))
	}
	if offHand.Equal(foundItem) {
		p.SetHeldItems(held, repairedItem)
	} else if held.Equal(foundItem) {
		p.SetHeldItems(repairedItem, offHand)
	} else if slot, ok := p.Armour().Inventory().First(foundItem); ok {
		_ = p.Armour().Inventory().SetItem(slot, repairedItem)
	}
	return xp
}

// Drop makes the player drop the item.Stack passed as an entity.Item, so that it may be picked up from the
// ground.
// The dropped item entity has a pickup delay of 2 seconds.
// The number of items that was dropped in the end is returned. It is generally the count of the stack passed
// or 0 if dropping the item.Stack was cancelled.
func (p *Player) Drop(s item.Stack) int {
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemDrop(ctx, s); ctx.Cancelled() {
		return 0
	}
	opts := world.EntitySpawnOpts{Position: p.Position().Add(mgl64.Vec3{0, 1.4}), Velocity: p.Rotation().Vec3().Mul(0.4)}
	p.tx.AddEntity(entity.NewItemPickupDelay(opts, s, time.Second*2))
	return s.Count()
}

// Craft dispatches HandleItemCraft to the player's Handler for the recipe r and reports whether the craft
// should be allowed to proceed. r is nil if the craft was resolved through a dynamic recipe. If the Handler
// cancels the context, Craft returns false and the caller must not consume any items or produce any output.
func (p *Player) Craft(r recipe.Recipe) bool {
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemCraft(ctx, r); ctx.Cancelled() {
		return false
	}
	return true
}

// OpenBlockContainer opens a block container, such as a chest, at the position passed. If no container was
// present at that location, OpenBlockContainer does nothing.
// OpenBlockContainer will also do nothing if the player has no session connected to it.
func (p *Player) OpenBlockContainer(pos cube.Pos, tx *world.Tx) {
	if p.session() != session.Nop {
		p.session().OpenBlockContainer(pos, tx)
	}
}

// HideEntity hides a world.Entity from the Player so that it can under no circumstance see it. Hidden entities can be
// made visible again through a call to ShowEntity.
func (p *Player) HideEntity(e world.Entity) {
	if p.session() != session.Nop && p.H() != e.H() {
		p.session().StopShowingEntity(e)
	}
}

// ShowEntity shows a world.Entity previously hidden from the Player using HideEntity. It does nothing if the entity
// wasn't currently hidden.
func (p *Player) ShowEntity(e world.Entity) {
	if p.session() != session.Nop {
		p.session().StartShowingEntity(e)
	}
}

// Latency returns a rolling average of latency between the sending and the receiving end of the connection of
// the player.
// The latency returned is updated continuously and is half the round trip time (RTT).
// If the Player does not have a session associated with it, Latency returns 0.
func (p *Player) Latency() time.Duration {
	if p.session() == session.Nop {
		return 0
	}
	return p.session().Latency()
}

// Tick ticks the entity, performing actions such as checking if the player is still breaking a block.
// BotMovementTick, when non-nil, is called instead of the default
// MovementComputer-driven physics tick for players with no network session
// (bots). It is responsible for updating the player's position, rotation and
// velocity itself. This exists purely as a hook so that bot movement/physics
// logic can live outside of this fork, in the same way bots.HandleBotDeath
// and friends keep bot-specific behaviour out of dragonfly.
var BotMovementTick func(p *Player)

func (p *Player) Tick(tx *world.Tx, current int64) {
	p.shieldTick()
	if p.clearShieldBlockState(tx.World(), current) {
		p.updateState()
	}
	if p.Dead() {
		return
	}
	p.tickAttackCharge()
	if _, ok := p.tx.Liquid(cube.PosFromVec3(p.Position())); !ok {
		p.StopSwimming()
		if _, ok := p.Armour().Helmet().Item().(item.TurtleShell); ok {
			p.AddEffect(effect.New(effect.WaterBreathing, 1, time.Second*10).WithoutParticles())
		}
	}

	if _, ok := p.Armour().Chestplate().Item().(item.Elytra); ok && p.Gliding() {
		if p.glideTicks += 1; p.glideTicks%20 == 0 {
			d := p.damageItem(p.Armour().Chestplate(), 1)
			p.armour.SetChestplate(d)
			if d.Durability() < 2 {
				p.StopGliding()
			}
		}
	}

	p.checkBlockCollisions(p.data.Vel)
	p.onGround = p.checkOnGround(mgl64.Vec3{})
	p.checkEntitySteppers()

	p.effects.Tick(p, p.tx)

	p.tickFood()
	p.tickAirSupply()

	if p.Position()[1] < float64(p.tx.Range()[0]) {
		p.Hurt(4, entity.VoidDamageSource{})
	}
	if p.insideOfSolid() {
		p.Hurt(1, entity.SuffocationDamageSource{})
	}

	if p.OnFireDuration() > 0 {
		p.fireTicks -= 1
		if !p.GameMode().AllowsTakingDamage() || p.OnFireDuration() <= 0 || p.tx.RainingAt(cube.PosFromVec3(p.Position())) {
			p.Extinguish()
		}
		if p.OnFireDuration()%time.Second == 0 {
			p.Hurt(1, block.FireDamageSource{Burning: true})
		}
	}

	held, _ := p.HeldItems()
	if current%4 == 0 && p.usingItem {
		if _, ok := held.Item().(item.Consumable); ok {
			// Eating particles seem to happen roughly every 4 ticks.
			for _, v := range p.viewers() {
				v.ViewEntityAction(p, entity.EatAction{})
			}
		}
	}

	if p.usingItem {
		if spear, ok := held.Item().(item.Spear); ok {
			p.tickSpearCharge(spear)
		}
		if c, ok := held.Item().(item.Chargeable); ok {
			c.ContinueCharge(p, tx, p.useContext(), p.useDuration())
		}
	}
	if p.breaking {
		p.ContinueBreaking(p.breakingFace)
	}

	now := time.Now()
	for it, ti := range p.cooldowns {
		if now.After(ti) {
			delete(p.cooldowns, it)
		}
	}
	if p.updateShieldBlockingState() {
		p.updateState()
	}

	p.session().SendDebugShapes(tx.World().Dimension())
	p.session().SendHudUpdates()

	if p.prevWorld != tx.World() && p.prevWorld != nil {
		p.Handler().HandleChangeWorld(p, p.prevWorld, tx.World())
	}
	p.prevWorld = tx.World()

	if p.session() == session.Nop && !p.Immobile() {
		if BotMovementTick != nil {
			BotMovementTick(p)
		} else {
			m := p.mc.TickMovement(p, p.Position(), p.Velocity(), p.Rotation(), p.tx)
			m.Send()

			p.data.Vel = m.Velocity()
			p.Move(m.Position().Sub(p.Position()), 0, 0)
		}
	} else {
		// The velocity of a player with a session is the movement of its last movement packet. It
		// must not be reset every tick: the order entities are ticked in is random, so other
		// entities (a wind charge bursting, for example) would randomly see 0 instead. It only
		// expires if the client stopped sending movement.
		if p.velAge++; p.velAge > 2 {
			p.data.Vel = mgl64.Vec3{}
		}
		if p.hasMotionOverride {
			p.motionOverride = p.stepMotion(p.motionOverride)
			if p.motionOverrideAge++; p.motionOverrideAge > 3 {
				p.hasMotionOverride = false
			}
		}
	}

	p.tickJavaMotion()
	p.portalTravel.StopPortalContact()
}

// TravelThroughPortal handles the player touching a portal block.
func (p *Player) TravelThroughPortal(tx *world.Tx, target world.Dimension) {
	if !p.GameMode().HasCollision() {
		// Game modes that pass through blocks, such as spectator, are not affected by portals.
		return
	}
	p.portalTravel.EnterPortal(p, tx, target)
}

// ViewLayer returns the ViewLayer attached to the player's session.
func (p *Player) ViewLayer() *world.ViewLayer {
	return p.session().ViewLayer()
}

// ViewNameTag overrides the public name tag of the entity for this player.
func (p *Player) ViewNameTag(entity world.Entity, nameTag string) {
	p.session().ViewNameTag(entity, nameTag)
}

// ViewPublicNameTag removes the name tag override of the entity for this player.
func (p *Player) ViewPublicNameTag(entity world.Entity) {
	p.session().ViewPublicNameTag(entity)
}

// ViewAlwaysShowNameTag overrides whether the entity's name tag is shown at all distances for this player.
func (p *Player) ViewAlwaysShowNameTag(entity world.Entity, alwaysShow bool) {
	p.session().ViewAlwaysShowNameTag(entity, alwaysShow)
}

// ViewPublicAlwaysShowNameTag removes the always-show name tag override of the entity for this player.
func (p *Player) ViewPublicAlwaysShowNameTag(entity world.Entity) {
	p.session().ViewPublicAlwaysShowNameTag(entity)
}

// ViewScoreTag overrides the public score tag of the entity for this player.
func (p *Player) ViewScoreTag(entity world.Entity, scoreTag string) {
	p.session().ViewScoreTag(entity, scoreTag)
}

// ViewPublicScoreTag removes the score tag override of the entity for this player.
func (p *Player) ViewPublicScoreTag(entity world.Entity) {
	p.session().ViewPublicScoreTag(entity)
}

// ViewVisibility overrides the public visibility of the entity for this player.
func (p *Player) ViewVisibility(entity world.Entity, level world.VisibilityLevel) {
	p.session().ViewVisibility(entity, level)
}

// RemoveViewLayer removes all view-layer overrides of the entity for this player.
func (p *Player) RemoveViewLayer(entity world.Entity) {
	p.session().RemoveViewLayer(entity)
}

// tickAirSupply tick's the player's air supply, consuming it when underwater, and replenishing it when out of water.
func (p *Player) tickAirSupply() {
	if !p.canBreathe() {
		if r, ok := p.Armour().Helmet().Enchantment(enchantment.Respiration); ok && rand.Float64() < enchantment.Respiration.Chance(r.Level()) {
			// respiration grants a chance to avoid drowning damage every tick.
			return
		}
		if p.airSupplyTicks -= 1; p.airSupplyTicks <= -20 {
			p.airSupplyTicks = 0
			p.Hurt(2, entity.DrowningDamageSource{})
		}
		p.breathing = false
		p.updateState()
	} else if !p.breathing && p.airSupplyTicks < p.maxAirSupplyTicks {
		p.airSupplyTicks = min(p.airSupplyTicks+5, p.maxAirSupplyTicks)
		p.breathing = p.airSupplyTicks == p.maxAirSupplyTicks
		p.updateState()
	}
}

// tickFood ticks food related functionality, such as the depletion of the food bar and regeneration if it
// is full enough.
func (p *Player) tickFood() {
	// On peaceful Java regenerates like Bedrock does.
	if javaCombat(p) && !p.tx.World().Difficulty().FoodRegenerates() {
		p.tickJavaFood()
		return
	}
	if p.hunger.foodTick%10 == 0 && (p.hunger.canQuicklyRegenerate() || p.tx.World().Difficulty().FoodRegenerates()) {
		if p.tx.World().Difficulty().FoodRegenerates() {
			p.AddFood(1)
		}
		if p.hunger.foodTick%20 == 0 {
			p.regenerate(true)
		}
	}
	if p.hunger.foodTick == 1 {
		if p.hunger.canRegenerate() {
			p.regenerate(!p.tx.World().Difficulty().FoodRegenerates())
		} else if p.hunger.starving() {
			p.starve()
		}
	}

	if !p.hunger.canSprint() {
		p.StopSprinting()
	}

	p.hunger.foodTick++
	if p.hunger.foodTick > 80 {
		p.hunger.foodTick = 1
	}
}

// regenerate attempts to regenerate half a heart of health, typically caused by a full food bar.
func (p *Player) regenerate(exhaust bool) {
	if p.Health() == p.MaxHealth() {
		return
	}
	regenerated := p.Heal(1, entity.FoodHealingSource{QuickRegeneration: exhaust})
	if exhaust && regenerated > 0 {
		p.Exhaust(6)
	}
}

// starve deals starvation damage to the player if the difficult allows it. In peaceful mode, no damage will
// ever be dealt. In easy mode, damage will only be dealt if the player has more than 10 health. In normal
// mode, damage will only be dealt if the player has more than 2 health and in hard mode, damage will always
// be dealt.
func (p *Player) starve() {
	if p.Health() > p.tx.World().Difficulty().StarvationHealthLimit() {
		p.Hurt(1, StarvationDamageSource{})
	}
}

// AirSupply returns the player's remaining air supply.
func (p *Player) AirSupply() time.Duration {
	return time.Duration(p.airSupplyTicks) * time.Second / 20
}

// SetAirSupply sets the player's remaining air supply.
func (p *Player) SetAirSupply(duration time.Duration) {
	p.airSupplyTicks = int(duration.Milliseconds() / 50)
	p.updateState()
}

// MaxAirSupply returns the player's maximum air supply.
func (p *Player) MaxAirSupply() time.Duration {
	return time.Duration(p.maxAirSupplyTicks) * time.Second / 20
}

// SetMaxAirSupply sets the player's maximum air supply.
func (p *Player) SetMaxAirSupply(duration time.Duration) {
	p.maxAirSupplyTicks = int(duration.Milliseconds() / 50)
	p.updateState()
}

// canBreathe returns true if the player can currently breathe.
func (p *Player) canBreathe() bool {
	canTakeDamage := p.GameMode().AllowsTakingDamage()
	_, waterBreathing := p.effects.Effect(effect.WaterBreathing)
	_, conduitPower := p.effects.Effect(effect.ConduitPower)
	return !canTakeDamage || waterBreathing || conduitPower || (!p.insideOfWater() && !p.insideOfSolid())
}

// breathingDistanceBelowEyes is the lowest distance the player can be in water and still be able to breathe based on
// the player's eye height.
const breathingDistanceBelowEyes = 0.11111111

// insideOfWater returns true if the player is currently underwater.
func (p *Player) insideOfWater() bool {
	pos := cube.PosFromVec3(entity.EyePosition(p))
	if l, ok := p.tx.Liquid(pos); ok {
		if _, ok := l.(block.Water); ok {
			d := float64(l.SpreadDecay()) + 1
			if l.LiquidFalling() {
				d = 1
			}
			return p.Position().Y() < (pos.Side(cube.FaceUp).Vec3().Y())-(d/9-breathingDistanceBelowEyes)
		}
	}
	return false
}

// insideOfSolid returns true if the player is inside a solid block.
func (p *Player) insideOfSolid() bool {
	pos := cube.PosFromVec3(entity.EyePosition(p))
	b, box := p.tx.Block(pos), p.handle.Type().BBox(p).Translate(p.Position())

	_, solid := b.Model().(model.Solid)
	if !solid {
		// Not solid.
		return false
	}
	d, diffuses := b.(block.LightDiffuser)
	if diffuses && d.LightDiffusionLevel() == 0 {
		// Transparent.
		return false
	}
	if immune, ok := b.(block.NonSuffocating); ok && immune.PreventsSuffocation() {
		return false
	}
	for _, blockBox := range b.Model().BBox(pos, p.tx) {
		if blockBox.Translate(pos.Vec3()).IntersectsWith(box) {
			return true
		}
	}
	return false
}

// checkCollisions checks the player's block collisions.
func (p *Player) checkBlockCollisions(vel mgl64.Vec3) {
	entityBBox := Type.BBox(p).Translate(p.Position())
	deltaX, deltaY, deltaZ := vel[0], vel[1], vel[2]

	p.checkEntityInsiders(entityBBox)

	grown := entityBBox.Extend(vel).Grow(0.25)
	low, high := grown.Min(), grown.Max()
	minX, minY, minZ := int(math.Floor(low[0])), int(math.Floor(low[1])), int(math.Floor(low[2]))
	maxX, maxY, maxZ := int(math.Ceil(high[0])), int(math.Ceil(high[1])), int(math.Ceil(high[2]))

	// A prediction of one BBox per block, plus an additional 2, in case
	blocks := make([]cube.BBox, 0, (maxX-minX)*(maxY-minY)*(maxZ-minZ)+2)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			for z := minZ; z <= maxZ; z++ {
				pos := cube.Pos{x, y, z}
				boxes := p.tx.Block(pos).Model().BBox(pos, p.tx)
				for _, box := range boxes {
					blocks = append(blocks, box.Translate(pos.Vec3()))
				}
			}
		}
	}

	// epsilon is the epsilon used for thresholds for change used for change in position and velocity.
	const epsilon = 0.001

	if !mgl64.FloatEqualThreshold(deltaY, 0, epsilon) {
		// First we move the entity BBox on the Y axis.
		for _, blockBBox := range blocks {
			deltaY = entityBBox.YOffset(blockBBox, deltaY)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{0, deltaY})
	}
	if !mgl64.FloatEqualThreshold(deltaX, 0, epsilon) {
		// Then on the X axis.
		for _, blockBBox := range blocks {
			deltaX = entityBBox.XOffset(blockBBox, deltaX)
		}
		entityBBox = entityBBox.Translate(mgl64.Vec3{deltaX})
	}
	if !mgl64.FloatEqualThreshold(deltaZ, 0, epsilon) {
		// And finally on the Z axis.
		for _, blockBBox := range blocks {
			deltaZ = entityBBox.ZOffset(blockBBox, deltaZ)
		}
	}

	p.collidedHorizontally = !mgl64.FloatEqual(deltaX, vel[0]) || !mgl64.FloatEqual(deltaZ, vel[2])
	p.collidedVertically = !mgl64.FloatEqual(deltaY, vel[1])
}

// checkEntityInsiders checks if the player is colliding with any EntityInsider blocks.
func (p *Player) checkEntityInsiders(entityBBox cube.BBox) {
	box := entityBBox.Grow(-0.0001)
	low, high := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())

	for y := low[1]; y <= high[1]; y++ {
		for x := low[0]; x <= high[0]; x++ {
			for z := low[2]; z <= high[2]; z++ {
				blockPos := cube.Pos{x, y, z}
				b := p.tx.Block(blockPos)
				if collide, ok := b.(block.EntityInsider); ok {
					collide.EntityInside(blockPos, p.tx, p)
					if _, liquid := b.(world.Liquid); liquid {
						continue
					}
				}

				if l, ok := p.tx.Liquid(blockPos); ok {
					if collide, ok := l.(block.EntityInsider); ok {
						collide.EntityInside(blockPos, p.tx, p)
					}
				}
			}
		}
	}
}

// checkEntitySteppers checks if the player is standing on any EntityStepper blocks.
func (p *Player) checkEntitySteppers() {
	if !p.OnGround() {
		return
	}
	low, high := p.blocksUnder()
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			pos := cube.Pos{x, low[1], z}
			if stepper, ok := p.tx.Block(pos).(block.EntityStepper); ok {
				stepper.EntityStepOn(pos, p.tx, p)
				return
			}
		}
	}
}

// checkOnGround checks if the player is currently considered to be on the ground.
func (p *Player) checkOnGround(deltaPos mgl64.Vec3) bool {
	box := Type.BBox(p).Translate(p.Position()).Extend(mgl64.Vec3{0, -0.05}).Extend(deltaPos.Mul(-1.0))
	b := box.Grow(1)

	epsilon := mgl64.Vec3{mgl64.Epsilon, mgl64.Epsilon, mgl64.Epsilon}
	low, high := cube.PosFromVec3(b.Min().Add(epsilon)), cube.PosFromVec3(b.Max().Sub(epsilon))
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			for y := low[1]; y < high[1]; y++ {
				pos := cube.Pos{x, y, z}
				for _, bb := range p.tx.Block(pos).Model().BBox(pos, p.tx) {
					if bb.Translate(pos.Vec3()).IntersectsWith(box) {
						return true
					}
				}
			}
		}
	}
	return false
}

// Scale returns the scale modifier of the Player. The default value for a normal scale is 1. A scale of 0
// will make the Player completely invisible.
func (p *Player) Scale() float64 {
	return p.scale
}

// SetScale changes the scale modifier of the Player. The default value for a normal scale is 1. A scale of 0
// will make the Player completely invisible.
func (p *Player) SetScale(s float64) {
	p.scale = s
	p.updateState()
}

// OnGround checks if the player is considered to be on the ground.
func (p *Player) OnGround() bool {
	return p.onGround
}

// EyeHeight returns the eye height of the player: 1.62, 1.26 if player is sneaking or 0.52 if the player is
// swimming, gliding or crawling.
func (p *Player) EyeHeight() float64 {
	switch {
	case p.swimming || p.crawling || p.gliding:
		return 0.4
	case p.sneaking:
		return 1.27
	default:
		return 1.62
	}
}

// TorsoHeight returns the player's torso offset above its feet. This is 0.1 blocks below the eye height.
func (p *Player) TorsoHeight() float64 {
	return p.EyeHeight() - 0.1
}

// PlaySound plays a world.Sound that only this Player can hear. Unlike World.PlaySound, it is not broadcast
// to players around it.
func (p *Player) PlaySound(sound world.Sound) {
	p.session().PlaySound(sound, entity.EyePosition(p))
}

// ShowParticle shows a particle that only this Player can see. Unlike World.AddParticle, it is not broadcast
// to players around it.
func (p *Player) ShowParticle(pos mgl64.Vec3, particle world.Particle) {
	p.session().ViewParticle(pos, particle)
}

// OpenSign makes the player open the sign at the cube.Pos passed, with the specific side provided. The client will not
// show the interface if it is not aware of a sign at the position.
func (p *Player) OpenSign(pos cube.Pos, frontSide bool) {
	p.session().OpenSign(pos, frontSide)
}

// EditSign edits the sign at the cube.Pos passed and writes the text passed to a sign at that position. If no sign is
// present, an error is returned.
func (p *Player) EditSign(pos cube.Pos, frontText, backText string) error {
	sign, ok := p.tx.Block(pos).(block.Sign)
	if !ok {
		return fmt.Errorf("edit sign: no sign at position %v", pos)
	}

	if sign.Waxed {
		return nil
	} else if frontText == sign.Front.Text && backText == sign.Back.Text {
		return nil
	}

	ctx := NewEventContext(p.tx, p)
	if frontText != sign.Front.Text {
		if p.Handler().HandleSignEdit(ctx, pos, true, sign.Front.Text, frontText); ctx.Cancelled() {
			p.resendNearbyBlock(pos)
			return nil
		}
		sign.Front.Text = frontText
		sign.Front.Owner = p.XUID()
	} else {
		if p.Handler().HandleSignEdit(ctx, pos, false, sign.Back.Text, backText); ctx.Cancelled() {
			p.resendNearbyBlock(pos)
			return nil
		}
		sign.Back.Text = backText
		sign.Back.Owner = p.XUID()
	}
	p.tx.SetBlock(pos, sign, nil)
	return nil
}

// TurnLecternPage edits the lectern at the cube.Pos passed by turning the page to the page passed. If no lectern is
// present, an error is returned.
func (p *Player) TurnLecternPage(pos cube.Pos, page int) error {
	lectern, ok := p.tx.Block(pos).(block.Lectern)
	if !ok {
		return fmt.Errorf("edit lectern: no lectern at position %v", pos)
	}

	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleLecternPageTurn(ctx, pos, lectern.Page, &page); ctx.Cancelled() {
		return nil
	}

	lectern.Page = page
	p.tx.SetBlock(pos, lectern, nil)
	return nil
}

// updateState updates the state of the player to all viewers of the player.
func (p *Player) updateState() {
	for _, v := range p.viewers() {
		v.ViewEntityState(p)
	}
}

// Breathing checks if the player is currently able to breathe. If it's underwater and the player does not
// have the water breathing or conduit power effect, this returns false.
// If the player is in creative or spectator mode, Breathing always returns true.
func (p *Player) Breathing() bool {
	_, breathing := p.Effect(effect.WaterBreathing)
	_, conduitPower := p.Effect(effect.ConduitPower)
	_, submerged := p.tx.Liquid(cube.PosFromVec3(entity.EyePosition(p)))
	return !p.GameMode().AllowsTakingDamage() || !submerged || breathing || conduitPower
}

// SwingArm makes the player swing its arm.
func (p *Player) SwingArm() {
	if p.Dead() {
		return
	}
	for _, v := range p.viewers() {
		v.ViewEntityAction(p, entity.SwingArmAction{})
	}
}

// PunchAir makes the player punch the air and plays the sound for attacking with no damage.
func (p *Player) PunchAir() {
	if p.Dead() {
		return
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandlePunchAir(ctx); ctx.Cancelled() {
		return
	}
	// Right after switching away from a spear, a swing at nothing can still hit
	// something in reach of that spear, see ReachSwapWindow. The attack swings the
	// arm and delays the shield itself.
	if p.tryReachSwapAttack() {
		return
	}
	// The left click of a Java player holding a spear is a jab, never a swing at nothing.
	held, _ := p.HeldItems()
	if _, spear := held.Item().(item.Spear); !spear {
		p.ResetAttackCharge()
	}
	p.SwingArm()
	p.delayShieldAfterAttack()
	p.tx.PlaySound(p.Position(), sound.Attack{})
}

// UpdateDiagnostics updates the diagnostics of the player.
func (p *Player) UpdateDiagnostics(d session.Diagnostics) {
	p.Handler().HandleDiagnostics(p, d)
}

// ShowHudElement shows a HUD element to the player if it is not already shown.
func (p *Player) ShowHudElement(e hud.Element) {
	p.session().ShowHudElement(e)
}

// HideHudElement hides a HUD element from the player if it is not already hidden.
func (p *Player) HideHudElement(e hud.Element) {
	p.session().HideHudElement(e)
}

// HudElementHidden checks if a HUD element is currently hidden from the player.
func (p *Player) HudElementHidden(e hud.Element) bool {
	return p.session().HudElementHidden(e)
}

// AddDebugShape adds a debug shape to be rendered to the player. If the shape already exists, it will be
// updated with the new information.
func (p *Player) AddDebugShape(shape debug.Shape) {
	p.session().AddDebugShape(shape)
}

// RemoveDebugShape removes a debug shape from the player by its unique identifier.
func (p *Player) RemoveDebugShape(shape debug.Shape) {
	p.session().RemoveDebugShape(shape)
}

// VisibleDebugShapes returns a slice of all debug shapes that are currently being shown to the player.
func (p *Player) VisibleDebugShapes() []debug.Shape {
	return p.session().VisibleDebugShapes()
}

// RemoveAllDebugShapes removes all rendered debug shapes from the player, as well as any shapes that have
// not yet been rendered.
func (p *Player) RemoveAllDebugShapes() {
	p.session().RemoveAllDebugShapes()
}

// LockInput applies an input lock to the player, disabling the specified input and immediately sending the
// updated lock state to the client.
func (p *Player) LockInput(l input.Lock) {
	p.session().LockInput(l)
	p.session().SendInputLocks()
}

// UnlockInput removes an input lock from the player, re-enabling the specified input and immediately sending
// the updated lock state to the client.
func (p *Player) UnlockInput(l input.Lock) {
	p.session().UnlockInput(l)
	p.session().SendInputLocks()
}

// ClearInputLocks removes all input locks from the player, re-enabling all inputs and immediately sending the
// updated lock state to the client.
func (p *Player) ClearInputLocks() {
	p.session().ClearInputLocks()
	p.session().SendInputLocks()
}

// InputLocked checks if a specific input lock is currently applied to the player.
func (p *Player) InputLocked(l input.Lock) bool {
	return p.session().InputLocked(l)
}

// damageItem damages the item stack passed with the damage passed and returns the new stack. If the item
// broke, a breaking sound is played.
// If the player is not survival, the original stack is returned.
func (p *Player) damageItem(s item.Stack, d int) item.Stack {
	if p.GameMode().CreativeInventory() || d == 0 || s.MaxDurability() == -1 {
		return s
	}
	ctx := NewEventContext(p.tx, p)
	if p.Handler().HandleItemDamage(ctx, s, &d); ctx.Cancelled() || d <= 0 {
		return s
	}
	if e, ok := s.Enchantment(enchantment.Unbreaking); ok {
		d = enchantment.Unbreaking.Reduce(s.Item(), e.Level(), d)
	}
	if s = s.Damage(d); s.Empty() {
		p.tx.PlaySound(p.Position(), sound.ItemBreak{})
	}
	return s
}

// subtractItem subtracts d from the count of the item stack passed and returns it, if the player is in
// survival or adventure mode.
func (p *Player) subtractItem(s item.Stack, d int) item.Stack {
	if !p.GameMode().CreativeInventory() && d != 0 {
		return s.Grow(-d)
	}
	return s
}

// addNewItem adds the new item of the context passed to the inventory.
func (p *Player) addNewItem(ctx *item.UseContext) {
	if (ctx.NewItemSurvivalOnly && p.GameMode().CreativeInventory()) || ctx.NewItem.Empty() {
		return
	}
	held, left := p.HeldItems()
	if held.Empty() {
		p.SetHeldItems(ctx.NewItem, left)
		return
	}
	n, err := p.Inventory().AddItem(ctx.NewItem)
	if err != nil {
		// Not all items could be added to the inventory, so drop the rest.
		p.Drop(ctx.NewItem.Grow(-n))
	}
	if p.Dead() {
		p.dropItems()
	}
}

// canReach checks if a player can reach a position with its current range. The range depends on if the player
// is either survival or creative mode.
func (p *Player) canReach(pos mgl64.Vec3) bool {
	dist := entity.EyePosition(p).Sub(pos).Len()
	return !p.Dead() && p.GameMode().AllowsInteraction() &&
		(dist <= 8.0 || (dist <= 14.0 && p.GameMode().CreativeInventory()))
}

// Disconnect closes the player and removes it from the world.
// Disconnect, unlike Close, allows a custom message to be passed to show to the player when it is
// disconnected. The message is formatted following the rules of fmt.Sprintln without a newline at the end.
// The player is removed from its current world before Disconnect returns and
// must not be used afterwards. If the player is dead, it first respawns: the
// remaining teardown completes on the owner of the world it respawns into.
func (p *Player) Disconnect(msg ...any) {
	p.once.Do(func() {
		p.close(format(msg))
	})
}

// DisconnectDetached disconnects the player without touching any world transaction, so it is safe to call from
// any goroutine, including when the world that the player is in is frozen, deadlocked or closed. Disconnect and
// Close both reach for the player's transaction, which is only valid on the world owner, and panic when it has
// finished.
//
// The handler's HandleQuit is still called and the session is closed with a nil transaction, which removes the
// player from the server (so they can reconnect) but skips world-bound teardown: the player data is not saved and
// the entity is not removed from its world. That is expected to be handled by closing the world itself.
// The player must not be used afterwards.
func (p *Player) DisconnectDetached(msg ...any) {
	p.once.Do(func() {
		reason := format(msg)
		p.h.HandleQuit(p)
		p.h = NopHandler{}
		if s := p.s; s != nil {
			s.Disconnect(reason)
			s.Close(nil, p)
			s.CloseConnection()
		}
	})
}

// Close closes the player and removes it from the world.
// Close disconnects the player with a 'Connection closed.' message. Disconnect should be used to disconnect a
// player with a custom message.
// The player is removed from its current world before Close returns and must
// not be used afterwards. If the player is dead, it first respawns: the
// remaining teardown completes on the owner of the world it respawns into.
func (p *Player) Close() error {
	p.once.Do(func() {
		p.close("Connection closed.")
	})
	return nil
}

// close closes the player without disconnecting it. It executes code shared by both the closing and the
// disconnecting of players.
func (p *Player) close(msg string) {
	// If the player is being disconnected while they are dead, we respawn the player
	// so that the player logic works correctly the next time they join.
	if p.Dead() && p.session() != nil {
		p.respawn(func(np *Player) {
			np.quit(msg)
		})
		return
	}
	p.quit(msg)
}

func (p *Player) quit(msg string) {
	p.h.HandleQuit(p)
	p.h = NopHandler{}

	if s := p.s; s != nil {
		s.Disconnect(msg)
		// Close the session on this owner directly: teardown must not depend
		// on the session goroutine, which cannot schedule work anymore once
		// the world starts closing.
		s.Close(p.tx, p)
		s.CloseConnection()
		return
	}
	// Only remove the player from the world if it's not attached to a session. If it is attached to a session, the
	// session will remove the player once ready.
	p.tx.RemoveEntity(p)
	_ = p.handle.Close()
}

// Data returns the player data that needs to be saved. This is used when the player
// gets disconnected and the player provider needs to save the data.
func (p *Player) Data() Config {
	p.hunger.mu.RLock()
	defer p.hunger.mu.RUnlock()
	return Config{
		Session:             p.s,
		Skin:                p.skin,
		XUID:                p.xuid,
		UUID:                p.UUID(),
		Name:                p.nameTag,
		Locale:              p.locale,
		GameMode:            p.gameMode,
		Position:            p.Position(),
		Rotation:            p.Rotation(),
		Velocity:            p.Velocity(),
		Health:              p.Health(),
		MaxHealth:           p.MaxHealth(),
		FoodTick:            p.hunger.foodTick,
		Food:                p.hunger.foodLevel,
		Exhaustion:          p.hunger.exhaustionLevel,
		Saturation:          p.hunger.saturationLevel,
		AirSupply:           p.airSupplyTicks,
		MaxAirSupply:        p.maxAirSupplyTicks,
		EnchantmentSeed:     p.enchantSeed,
		Experience:          p.experience.Experience(),
		HeldSlot:            int(*p.heldSlot),
		Inventory:           p.inv,
		OffHand:             p.offHand,
		Armour:              p.armour,
		EnderChestInventory: p.enderChest,
		FireTicks:           p.fireTicks,
		FallDistance:        p.fallDistance,
		Effects:             p.Effects(),
	}
}

// session returns the network session of the player. If it has one, it is returned. If not, a no-op session
// is returned.
func (p *Player) session() *session.Session {
	if s := p.s; s != nil {
		return s
	}
	return session.Nop
}

// useContext returns an item.UseContext initialised for a Player.
func (p *Player) useContext() *item.UseContext {
	call := func(ctx *inventory.Context, slot int, it item.Stack, f func(ctx *inventory.Context, slot int, it item.Stack)) error {
		if ctx.Cancelled() {
			return fmt.Errorf("action was cancelled")
		}
		f(ctx, slot, it)
		if ctx.Cancelled() {
			return fmt.Errorf("action was cancelled")
		}
		return nil
	}
	return &item.UseContext{
		SwapHeldWithArmour: func(i int) {
			src, dst, srcInv, dstInv := int(*p.heldSlot), i, p.inv, p.armour.Inventory()
			srcIt, _ := srcInv.Item(src)
			dstIt, _ := dstInv.Item(dst)

			ctx := event.C(inventory.Holder(p))
			_ = call(ctx, src, srcIt, srcInv.Handler().HandleTake)
			_ = call(ctx, src, dstIt, srcInv.Handler().HandlePlace)
			_ = call(ctx, dst, dstIt, dstInv.Handler().HandleTake)
			if err := call(ctx, dst, srcIt, dstInv.Handler().HandlePlace); err == nil {
				_ = srcInv.SetItem(src, dstIt)
				_ = dstInv.SetItem(dst, srcIt)
				p.PlaySound(sound.EquipItem{Item: srcIt.Item()})
			}
		},
		FirstFunc: func(comparable func(item.Stack) bool) (item.Stack, bool) {
			_, left := p.HeldItems()
			if !left.Empty() && comparable(left) {
				return left, true
			}
			inv := p.Inventory()
			s, ok := inv.FirstFunc(comparable)
			if !ok {
				return item.Stack{}, false
			}
			it, _ := inv.Item(s)
			return it, ok
		},
	}
}

// Handler returns the Handler of the player.
func (p *Player) Handler() Handler {
	return p.h
}

// broadcastItems broadcasts the items held to viewers.
func (p *Player) broadcastItems(int, item.Stack, item.Stack) {
	for _, viewer := range p.viewers() {
		viewer.ViewEntityItems(p)
	}
}

// broadcastArmour broadcasts the armour equipped to viewers.
func (p *Player) broadcastArmour(_ int, before, after item.Stack) {
	if before.Comparable(after) && before.Empty() == after.Empty() {
		// Only send armour if the type of the armour changed.
		return
	}
	for _, viewer := range p.viewers() {
		viewer.ViewEntityArmour(p)
	}
}

// viewers returns a list of all viewers of the Player.
func (p *Player) viewers() []world.Viewer {
	viewers := p.tx.Viewers(p.Position())
	var s world.Viewer = p.session()
	if slices.Index(viewers, s) == -1 && p.s != nil {
		return append(viewers, p.s)
	}
	return viewers
}

// ViewersExcludingSelf returns everyone currently viewing p, excluding p's
// own session. Useful for animations like a fake/cancelled death where the
// player's own client must never receive the packet — Bedrock clients
// enter their built-in death-lock state upon receiving certain actor
// events (e.g. Death) for their own controlled entity, independent of
// actual health, and there's no way to release that state without a real
// death/respawn packet handshake following it.
func (p *Player) ViewersExcludingSelf() []world.Viewer {
	viewers := p.tx.Viewers(p.Position())
	self := world.Viewer(p.session())

	out := make([]world.Viewer, 0, len(viewers))
	for _, v := range viewers {
		if v != self {
			out = append(out, v)
		}
	}
	return out
}

// withinChunkRadius checks if the position provided is within the chunk radius of the player.
func (p *Player) withinChunkRadius(pos mgl64.Vec3) bool {
	playerChunkX, playerChunkZ := int(p.Position().X())>>4, int(p.Position().Z())>>4
	posChunkX, posChunkZ := int(pos.X())>>4, int(pos.Z())>>4
	dx, dz := playerChunkX-posChunkX, playerChunkZ-posChunkZ
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	r := int(p.session().ChunkRadius())
	return dx <= r && dz <= r
}

// resendNearbyBlocks resends the block at cube.Pos and its adjacent blocks (if faces provided),
// but only if they are within the player's render distance.
func (p *Player) resendNearbyBlocks(pos cube.Pos, faces ...cube.Face) {
	if p.session() == session.Nop {
		return
	}
	p.resendNearbyBlock(pos)
	for _, f := range faces {
		p.resendNearbyBlock(pos.Side(f))
	}
}

// resendNearbyBlock resends a block at cube.Pos if it is within the player's render distance.
func (p *Player) resendNearbyBlock(pos cube.Pos) {
	if p.session() == session.Nop {
		return
	}
	if !p.withinChunkRadius(pos.Vec3()) {
		// This is a safety check. Without it, clients could request block resends for arbitrary world positions
		// (including unloaded chunks). A malicious client could repeatedly trigger such requests and force the server
		// to allocate memory for chunks, potentially exhausting RAM.
		return
	}
	b := p.tx.Block(pos)
	p.session().ViewBlockUpdate(pos, b, 0)
	if _, ok := b.(world.LiquidDisplacer); ok {
		liq, _ := p.tx.Liquid(pos)
		p.session().ViewBlockUpdate(pos, liq, 1)
	}
}

// format is a utility function to format a list of values to have spaces between them, but no newline at the
// end, which is typically used for sending messages, popups and tips.
func format(a []any) string {
	return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintln(a...), "\n"), "\n")
}
