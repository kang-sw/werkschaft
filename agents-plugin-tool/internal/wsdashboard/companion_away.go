package wsdashboard

import (
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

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
// interaction, as is every active report naming a session, the first one
// included: the shell posts only on a change (a session shown, switched, or
// a tab made visible), never per tick. False when the token names no live
// stream.
func (c *companionDirector) reportFocus(token, sessionID, pack string, away *bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.streams[token]; !ok {
		return false
	}
	now := c.clock()
	isAway := away != nil && *away
	c.seq++
	c.streams[token] = companionFocus{seq: c.seq, sessionID: sessionID, pack: pack, away: isAway}
	if !isAway && (away != nil || sessionID != "") {
		c.userActiveLocked(now)
	}
	c.refocusLocked()
	c.reawayLocked(now)
	return true
}

// streamOpenedLocked re-derives away after a stream joins. The new stream has
// not reported, so it counts as active: a second tab (or a legacy shell that
// never reports away) opened while every other tab is away wakes the gate,
// and that wake is user activity that resets the backoff.
func (c *companionDirector) streamOpenedLocked(now time.Time) {
	was := c.userAway
	c.reawayLocked(now)
	if was && !c.userAway {
		c.userActiveLocked(now)
	}
}

// userActive is userActiveLocked under the lock, for a direct user signal
// outside the director (a knock on the companion).
func (c *companionDirector) userActive() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.userActiveLocked(c.clock())
}

// companionUserRingTail bounds the newest ring records a focused session's
// append inspects for a user message; one append batch carries a few at most.
const companionUserRingTail = 4

// directorUserRing stamps user activity when the focused hosted session's
// ring gained a user message, typed in its terminal or sent from the
// whiteboard (a mail is never a user entry, an exec notice is a RingWake, and
// a Puppeteer self-record is not the user). A message carrying the user's own
// prose also wakes the away gate and schedules the lead_user_message nudge
// (companion_lead_nudge.go); an answers-only board click stamps activity
// alone. A turn end after the message in ring order makes it stale. Lock
// order: the pinned ring is read from daemon RAM before c.mu is taken, as
// directorObserveBrainRing does; an unpinned ring is skipped, so this path
// never touches the disk. The focused watch's ring cursor (unused by its
// other triggers) dedupes, so a user message counts once however many
// appends follow it, and the first append after a refocus inspects only the
// newest record.
func (d *Daemon) directorUserRing(replyID string) {
	c := &d.director
	c.mu.Lock()
	focused := c.focusLocked().sessionID == replyID
	c.mu.Unlock()
	if !focused {
		return
	}
	dir := wslive.RingDir(SessionDir(d.dir, replyID))
	if !wslive.RingPinned(dir) {
		return
	}
	page, err := wslive.ReadRingPage(dir, "", companionUserRingTail)
	if err != nil || len(page.Records) == 0 {
		return
	}
	recs := page.Records
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.focusLocked().sessionID != replyID {
		return
	}
	if c.watch.sessionID != replyID {
		c.resetWatchLocked(replyID)
	}
	w := &c.watch
	if !w.ringSeeded {
		w.ringSeeded = true
		recs = recs[len(recs)-1:]
	}
	seen, user, prose := w.lastRingID, false, ""
	for _, rec := range recs {
		if rec.Name <= seen {
			continue
		}
		w.lastRingID = rec.Name
		switch {
		case rec.Kind == wslive.RingTurn:
			// The turn that took any message before it has ended.
			c.leadTurnEndedLocked(replyID)
			prose = ""
		case rec.Kind != wslive.RingUser:
		case isPuppeteerSelfRing(rec):
			c.dropLocked("self-loop")
		default:
			user = true
			if text := companionLeadUserProse(rec.Text); text != "" {
				prose = text
			}
		}
	}
	// Scheduling wakes the gate, which stamps the activity itself.
	if now := c.clock(); prose != "" {
		d.scheduleLeadNudgeLocked(replyID, prose, now)
	} else if user {
		c.userActiveLocked(now)
	}
}

// reawayLocked derives userAway from the live streams: away only when at
// least one stream lives and every live stream reported away. A stream that
// never reported counts as active, and no stream at all is not away.
//
// Invariant: every authenticated shell browser stream can report. sse.go opens
// a stream only behind accessGuard (a localhost-authenticated browser or, in
// LAN mode, one holding the LAN token), and companionSignalViewer admits
// exactly those viewers on POST /api/companion/focus. A stream that never
// reports is thus a legacy shell or one not yet reported (a fresh tab), and
// keeping it active is deliberate: it must not be silenced before its first
// report. Non-shell or token-rotated streams are outside this guarantee.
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
// user_message, or the user's prose in the focused lead's ring) and records
// the activity.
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
