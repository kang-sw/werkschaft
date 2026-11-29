package wsdashboard

import "time"

// Puppeteer user-inactivity gate and quiet backoff. Everything here is
// in-memory state under companionDirector.mu: no file I/O, no timers. The
// shell reports away/active edges on POST /api/companion/focus (one POST per
// edge, never per input event); the daemon folds them into one userAway bit
// that drops every non-direct Puppeteer trigger, and a backoff step count that
// stretches the cooldown while calls fire with nobody interacting.

const (
	// companionMaxBackoff caps the backed-off cooldown (30s doubles six times
	// to 1920s, clamped here to 1800s).
	companionMaxBackoff = 30 * time.Minute
	// companionMaxBackoffSteps bounds the doubling shift.
	companionMaxBackoffSteps = 6
	// companionDropAway is the drop reason for a trigger gated by the user
	// being away.
	companionDropAway = "away"
)

// companionClickOnlyGestures are glass-knock reactions the VRM plays only on
// a real user click; a Puppeteer may never pick them, even through a pack's
// custom catalog key.
var companionClickOnlyGestures = map[string]bool{"knock_startle": true, "wakeup_jolt": true, "annoyed_tap": true}

// reportFocus records a live stream's visible session, pack, and optional
// away edge. A nil away is an active stream (a legacy shell that never sends
// the field keeps the gate open: T0). An explicit away=false is fresh user
// interaction, as is moving an already-reported stream to another session.
// False when the token names no live stream.
func (c *companionDirector) reportFocus(token, sessionID, pack string, away *bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	prior, ok := c.streams[token]
	if !ok {
		return false
	}
	now := c.clock()
	isAway := away != nil && *away
	c.seq++
	c.streams[token] = companionFocus{seq: c.seq, sessionID: sessionID, pack: pack, away: isAway}
	if (away != nil && !*away) || (!isAway && prior.seq > 0 && sessionID != "" && sessionID != prior.sessionID) {
		c.userActiveLocked(now)
	}
	c.refocusLocked()
	c.reawayLocked(now)
	return true
}

// reawayLocked derives userAway from the live streams: away only when at
// least one stream lives and every live stream reported away. A stream that
// never reported counts as active, and no stream at all is not away.
func (c *companionDirector) reawayLocked(now time.Time) {
	away := len(c.streams) > 0
	for _, f := range c.streams {
		if !f.away {
			away = false
			break
		}
	}
	if away && !c.userAway {
		c.userAwayAt = now
	}
	c.userAway = away
}

// userActiveLocked marks real user activity at now: the backoff resets and
// the next call is not a quiet one.
func (c *companionDirector) userActiveLocked(now time.Time) {
	c.lastUserActiveAt = now
	c.backoffSteps = 0
}

// wakeLocked clears away on every stream for a direct user signal (a Brain
// user_message) and records the activity.
func (c *companionDirector) wakeLocked(now time.Time) {
	for token, f := range c.streams {
		if f.away {
			f.away = false
			c.streams[token] = f
		}
	}
	c.userAway = false
	c.userActiveLocked(now)
}

// wake is wakeLocked under the lock.
func (c *companionDirector) wake() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wakeLocked(c.clock())
}

// awayDropLocked counts an away drop and reports whether the trigger kind is
// gated. Only a Brain user_message passes the gate (it wakes the user).
func (c *companionDirector) awayDropLocked(kind string) bool {
	if !c.userAway || kind == companionTriggerUserMessage {
		return false
	}
	c.dropLocked(companionDropAway)
	return true
}

// effectiveCooldownLocked stretches the configured cooldown by the quiet
// backoff: base << steps, capped at companionMaxBackoff but never below base.
func (c *companionDirector) effectiveCooldownLocked(base time.Duration) time.Duration {
	steps := min(max(c.backoffSteps, 0), companionMaxBackoffSteps)
	return max(base, min(base<<steps, companionMaxBackoff))
}

// backoffLocked adds one backoff step (bounded so the count never grows past
// the cap's shift).
func (c *companionDirector) backoffLocked() {
	c.backoffSteps = min(c.backoffSteps+1, companionMaxBackoffSteps)
}

// quietLocked reports whether a call spawned now follows a previous call with
// no user interaction since; the first call ever is not quiet.
func (c *companionDirector) quietLocked() bool {
	return !c.lastCall.IsZero() && !c.lastUserActiveAt.After(c.lastCall)
}

// failedCall backs off after a spawned call whose Execute failed or whose
// reply was discarded.
func (c *companionDirector) failedCall() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.backoffLocked()
}
