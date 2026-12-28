package handlers

import (
	"log"
	"sync"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// OpcodePolicy defines rate limiting and validation for a single opcode.
type OpcodePolicy struct {
	MinInterval  time.Duration // minimum time between calls (0 = no limit)
	MaxPerMin    int           // max calls per minute (0 = no limit)
	RequireWorld bool          // must be in-world to use
}

// SecurityMiddleware wraps handler dispatch with rate limiting, validation, and logging.
type SecurityMiddleware struct {
	policies map[protocol.GameOpcode]*OpcodePolicy

	// Per-session rate tracking
	mu       sync.RWMutex
	sessions map[uint32]*sessionRateState // instanceID → state
}

type sessionRateState struct {
	lastCall   map[protocol.GameOpcode]time.Time
	callCount  map[protocol.GameOpcode]int
	countReset time.Time // when to reset per-minute counters
	violations int       // total security violations
}

// NewSecurityMiddleware creates the middleware with default policies.
func NewSecurityMiddleware() *SecurityMiddleware {
	sm := &SecurityMiddleware{
		policies: make(map[protocol.GameOpcode]*OpcodePolicy),
		sessions: make(map[uint32]*sessionRateState),
	}
	sm.registerDefaults()
	return sm
}

func (sm *SecurityMiddleware) registerDefaults() {
	// Combat — a flood guard only. CLIENT sends 0x000F at most once per run
	// of its own swing timer (ToggleAutoAttack waits for m_p071E8), which a
	// swing goes its delay on (3000 VITimer ticks at the least, 3.05 s) but a
	// due swing at a target out of its reach only 2000 (AutoAttackTick: 2.03
	// s): presses 2 s apart are the game's own. Until 2026-11-06 this was 2.5
	// s, and the press it dropped was lost: a new target's never engaged (the
	// client swinging at it for nothing, the user's "players cant attack"; 59
	// drops logged in a day, the log stopping at 5 a session). The server
	// keeps the client's timer itself now (entity/attack.go pressed: a press
	// starts no round before the timer, less pressSlack), so the swings are
	// held to the weapon's delay, not to this.
	sm.policies[protocol.OpcodeAttack] = &OpcodePolicy{
		MinInterval:  time.Second,
		RequireWorld: true,
	}

	// The quick-chat menu's changes go to the database (hotkeys.go): a change
	// is a few messages (a branch dropped, one for each set under it), so a
	// cap a minute and no least interval.
	for _, op := range []protocol.GameOpcode{protocol.OpcodeHotkeyChoice, protocol.OpcodeHotkeySet, protocol.OpcodeHotkeyDrop} {
		sm.policies[op] = &OpcodePolicy{MaxPerMin: 300, RequireWorld: true}
	}

	// Message limits: a cap a minute and no least interval, since a message
	// dropped leaves the client waiting for its answer and a burst is the
	// game's own (a sale every half second, gear changed piece by piece). Each
	// is well above what players sent in a day of both servers' logs,
	// 2026-12-16: 59 sales, 26 buys and 26 equips in a minute, and 360 casts (a
	// client that casts on its own asks six times a second).
	for op, most := range map[protocol.GameOpcode]int{
		protocol.OpcodeEmoteWave:    60, // shown to every player in sight (0x0775)
		protocol.OpcodeEmoteBow:     60,
		protocol.OpcodeEmotePoint:   60,
		protocol.OpcodeEmoteCheer:   60,
		protocol.OpcodeClientShout:  30,
		protocol.OpcodeUseSkill:     1200,
		protocol.OpcodeMerchantBuy:  300,
		protocol.OpcodeMerchantSell: 300,
		protocol.OpcodeInteractItem: 300,
	} {
		sm.policies[op] = &OpcodePolicy{MaxPerMin: most, RequireWorld: true}
	}

	// Chat — prevent flooding
	sm.policies[protocol.OpcodeClientSayChat] = &OpcodePolicy{
		MinInterval:  500 * time.Millisecond,
		MaxPerMin:    30,
		RequireWorld: true,
	}

	// The group finder's asks: faster than anyone presses its buttons is a program
	sm.policies[protocol.OpcodeGroupFinderData] = &OpcodePolicy{MaxPerMin: 120, RequireWorld: true}

	// Interact — prevent rapid NPC interaction
	sm.policies[protocol.OpcodeInteract] = &OpcodePolicy{
		MinInterval:  300 * time.Millisecond,
		MaxPerMin:    60,
		RequireWorld: true,
	}

	// Character management — prevent spam creation/deletion
	sm.policies[protocol.OpcodeCreateCharacter] = &OpcodePolicy{
		MinInterval: 5 * time.Second,
		MaxPerMin:   5,
	}
	sm.policies[protocol.OpcodeDelCharacter] = &OpcodePolicy{MaxPerMin: 10}
}

// Check validates an incoming opcode against rate limits and policies.
// Returns true if the opcode should be processed, false if rejected.
func (sm *SecurityMiddleware) Check(sess *session.Session, opcode protocol.GameOpcode) bool {
	policy, exists := sm.policies[opcode]
	if !exists {
		return true // no policy = allow
	}

	// Check world requirement
	if policy.RequireWorld && !sess.CharacterInWorld() {
		log.Printf("SECURITY: session %s sent 0x%04X (%s) without being in-world — rejected",
			sess.RemoteAddr(), uint16(opcode), opcode.String())
		return false
	}

	instanceID := sess.InstanceID()

	// The whole check holds the lock: packets are handled in goroutines of
	// their own (udp readLoop), so one session's may be checked at once.
	sm.mu.Lock()
	defer sm.mu.Unlock()
	state, ok := sm.sessions[instanceID]
	if !ok {
		sm.forgetIdle(time.Now())
		state = &sessionRateState{
			lastCall:   make(map[protocol.GameOpcode]time.Time),
			callCount:  make(map[protocol.GameOpcode]int),
			countReset: time.Now().Add(time.Minute),
		}
		sm.sessions[instanceID] = state
	}

	now := time.Now()

	// Reset per-minute counters
	if now.After(state.countReset) {
		state.callCount = make(map[protocol.GameOpcode]int)
		state.countReset = now.Add(time.Minute)
	}

	// Check minimum interval
	if policy.MinInterval > 0 {
		if last, ok := state.lastCall[opcode]; ok {
			elapsed := now.Sub(last)
			if elapsed < policy.MinInterval {
				state.violations++
				if state.violations <= 5 || state.violations%100 == 0 {
					log.Printf("SECURITY: rate limit 0x%04X (%s) from %s — %dms since last (min %dms) [violation #%d]",
						uint16(opcode), opcode.String(), sess.RemoteAddr(),
						elapsed.Milliseconds(), policy.MinInterval.Milliseconds(), state.violations)
				}
				return false
			}
		}
	}

	// Check per-minute cap
	if policy.MaxPerMin > 0 {
		state.callCount[opcode]++
		if state.callCount[opcode] > policy.MaxPerMin {
			state.violations++
			if state.violations <= 5 || state.violations%100 == 0 {
				log.Printf("SECURITY: per-minute cap 0x%04X (%s) from %s — %d calls (max %d) [violation #%d]",
					uint16(opcode), opcode.String(), sess.RemoteAddr(),
					state.callCount[opcode], policy.MaxPerMin, state.violations)
			}
			return false
		}
	}

	state.lastCall[opcode] = now
	return true
}

// rateIdle is how long past its minute a session's counts are kept.
const rateIdle = 10 * time.Minute

// forgetIdle drops the counts of sessions that sent nothing limited for
// rateIdle. With sm.mu held.
func (sm *SecurityMiddleware) forgetIdle(now time.Time) {
	for id, state := range sm.sessions {
		if now.Sub(state.countReset) > rateIdle {
			delete(sm.sessions, id)
		}
	}
}

// GetViolations returns the violation count for a session.
func (sm *SecurityMiddleware) GetViolations(instanceID uint32) int {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	if state, ok := sm.sessions[instanceID]; ok {
		return state.violations
	}
	return 0
}
