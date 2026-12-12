package wsdashboard

import (
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Focused-lead user-message nudge ((1827)=a). When the user's own text lands
// in the focused non-Brain lead session's ring, the Puppeteer reacts once
// while the lead thinks. directorUserRing (companion_away.go) classifies each
// new RingUser record read from the pinned RAM ring, wakes the away gate, and
// schedules one pending nudge per focused session; a 350ms window folds a
// burst of messages into that one nudge, the newest text winning. Admission
// happens when the window flushes, so the running slot is never held while it
// waits. A turn end on the focused session after the message (the lead has
// already answered), a focus change, the away gate, or an embodiment lease
// drops the stale nudge. The nudge bypasses the configured cooldown (high
// priority) but keeps a 10s burst guard of its own, the single-flight slot,
// and the rolling hourly cap; only a call that actually spawns charges
// lastCall like any other and anchors the burst guard (directorRun), so a
// turn_end shortly after stays inside the regular cooldown and the user never
// sees two bubbles for one exchange. Daemon.Close stops the director: the
// waiting timer stops, and nothing is scheduled or spawned after it.
//
// Cost (performance.md): classification, scheduling, and every drop are
// memory-only. The body-tier callback, which reads config, runs only once
// the memory gates pass; the admitted call then costs what any director call
// does (directorRun).

const (
	companionTriggerLeadUserMessage = "lead_user_message"

	// companionLeadUserCoalesceWindow folds a burst of user messages on the
	// focused session into one pending nudge.
	companionLeadUserCoalesceWindow = 350 * time.Millisecond
	// companionLeadUserBurstGuard is the least gap between two admitted
	// lead_user_message nudges; the configured cooldown does not apply.
	companionLeadUserBurstGuard = 10 * time.Second

	companionDropBurstGuard = "burst-guard"
	companionDropTurnEnded  = "turn-ended"
	companionDropStopped    = "stopped"
)

// companionLeadUserMessageText is the lead_user_message trigger line; it
// differs from Brain's Messenger user_message on purpose: the lead, not the
// companion, answers.
const companionLeadUserMessageText = "The user just sent a new message to the focused lead session, and the lead is now thinking and working on its reply. " +
	"React briefly and naturally as an attentive co-lead companion while it works: an expression, a gesture, or a short waiting quip. " +
	"Do not answer the user's message or its technical question, and do not echo, summarize, or pre-empt the lead's reply; the lead answers, you only keep the user company."

// companionLeadNudge is the focused-lead nudge state, under companionDirector.mu.
type companionLeadNudge struct {
	// window replaces companionLeadUserCoalesceWindow in tests; zero is 350ms.
	window  time.Duration
	timer   *time.Timer
	pending *companionLeadPending
	seq     uint64
	// turnEnds counts the turn ends seen on the focused session: the
	// watermark a pending nudge compares when it flushes.
	turnEnds uint64
	// lastAt is the last admitted nudge, the burst guard's anchor.
	lastAt time.Time
}

// companionLeadPending is one scheduled nudge waiting for its window.
type companionLeadPending struct {
	sessionID     string
	seq, turnEnds uint64
	text          string
}

// companionLeadUserProse is the user's own text in a RingUser record, folded
// to one line and cut for the digest; "" when it holds none. A whiteboard
// record is one or more <ws:user> envelopes whose body may lead with a
// <wb:answers> block (wsinbox Entry.bodyText). A block of bare button picks is
// not prose; an answer or topic note typed with the ^ pen is, and so is
// anything after the block (typed parts, selection memos, picks, images). A
// quoted excerpt (a <wb:mention>, alone or in a <wb:selection>) is board text
// the user points at, not their words: it stands in only when the message
// carries nothing else, so a long quote never crowds the user's memo out of
// the digest. An exec notice or a scheduled <ws:cron> prompt is the system's,
// not the user's. Text that does not parse as envelopes (terminal input,
// legacy text) is prose as written.
func companionLeadUserProse(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	blocks, ok := wsinbox.ParseUserMessages(text)
	if !ok {
		return companionCut(text, companionDigestEntryRunes)
	}
	var own, quoted []string
	keep := func(to []string, s string) []string {
		if s = strings.TrimSpace(s); s != "" {
			return append(to, s)
		}
		return to
	}
	for _, b := range blocks {
		raw := b.Text
		if b.At != "" {
			_, raw = wsinbox.ParseVoiceInput(raw)
		}
		body := strings.TrimSpace(raw)
		if body == "" {
			continue
		}
		if b.At == "" {
			if _, exec := wsinbox.ParseExecBlock(body); exec || strings.HasPrefix(body, "<ws:cron") {
				continue
			}
		}
		lines, rest, ok := wsinbox.ParseAnswerBlock(body)
		if !ok {
			lines, rest = nil, body
		}
		for _, l := range lines {
			own = keep(own, l.Note)
		}
		for _, p := range wsinbox.ParseSelections(rest) {
			var mentions []wsinbox.Mention
			var typed string
			if s := p.Selection; s != nil {
				mentions, typed = s.Mentions, s.Comment
			} else {
				if strings.Contains(p.Text, "<wb:selection") {
					own = keep(own, p.Text)
					continue
				}
				for _, cp := range wsinbox.ParseCaptures(p.Text) {
					if cp.Capture != nil {
						own = keep(own, cp.Capture.Note)
					} else if cp.Opaque {
						own = keep(own, cp.Text)
					} else {
						ms, prose := wsinbox.ParseMentions(cp.Text)
						for _, m := range ms {
							quoted = keep(quoted, m.Text)
						}
						own = keep(own, prose)
					}
				}
				continue
			}
			for _, m := range mentions {
				quoted = keep(quoted, m.Text)
			}
			own = keep(own, typed)
		}
	}
	if len(own) == 0 {
		own = quoted
	}
	return companionCut(strings.Join(own, " "), companionDigestEntryRunes)
}

// stop ends the director for Daemon.Close: the waiting lead nudge, the Brain
// coalesce wait, and both idle timers stop, and none is scheduled again.
func (c *companionDirector) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	c.clearLeadNudgeLocked()
	c.clearBrainPendingLocked()
	for _, w := range []*companionWatch{&c.watch, &c.brainWatch} {
		if w.idle != nil {
			w.idle.Stop()
			w.idle = nil
		}
	}
}

// directorStoppedLocked reports whether the director stopped or the daemon
// is closing. A unit fixture without a stop channel is never closing.
func (d *Daemon) directorStoppedLocked() bool {
	if d.director.stopped {
		return true
	}
	if d.stop == nil {
		return false
	}
	select {
	case <-d.stop:
		return true
	default:
		return false
	}
}

// scheduleLeadNudgeLocked folds one qualifying user message on the focused
// session into the pending nudge, opening the coalesce window for the first
// one. The user typing is presence, so the away gate wakes here; a stopped
// director opens no window.
func (d *Daemon) scheduleLeadNudgeLocked(sessionID, text string, now time.Time) {
	c := &d.director
	c.wakeLocked(now)
	if d.directorStoppedLocked() {
		return
	}
	n := &c.lead
	if p := n.pending; p != nil && p.sessionID == sessionID {
		c.dropLocked("coalesced")
		p.text = text
		return
	}
	if c.clearLeadNudgeLocked() {
		// A message on another session replaces the nudge waiting for this one.
		c.dropLocked("unfocused")
	}
	win := n.window
	if win <= 0 {
		win = companionLeadUserCoalesceWindow
	}
	seq := n.seq
	n.pending = &companionLeadPending{sessionID: sessionID, seq: seq, turnEnds: n.turnEnds, text: text}
	n.timer = time.AfterFunc(win, func() { d.directorFlushLeadNudge(seq) })
}

// clearLeadNudgeLocked stops and forgets the pending nudge; true when one was
// waiting. The sequence moves either way, so a flush already past its timer
// finds nothing.
func (c *companionDirector) clearLeadNudgeLocked() bool {
	n := &c.lead
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	had := n.pending != nil
	n.pending = nil
	n.seq++
	return had
}

// leadTurnEndedLocked records a turn end on the focused session: the
// watermark moves, and a nudge still waiting for its window is stale (the
// lead has already answered), so it drops.
func (c *companionDirector) leadTurnEndedLocked(sessionID string) {
	n := &c.lead
	n.turnEnds++
	if n.pending != nil && n.pending.sessionID == sessionID && c.clearLeadNudgeLocked() {
		c.dropLocked(companionDropTurnEnded)
	}
}

// leadNudgeGateLocked is the memory-only check a pending nudge passes before
// and again after the body tier resolves: the director not stopped, still
// focused and watched, no turn end since the message, the user not away, no
// embodiment lease, outside the burst guard, and room in the single-flight
// slot and the hourly cap. The configured cooldown is not consulted (high
// priority).
func (d *Daemon) leadNudgeGateLocked(p *companionLeadPending, now time.Time, limit int) string {
	c := &d.director
	switch {
	case d.directorStoppedLocked():
		return companionDropStopped
	case c.focusLocked().sessionID != p.sessionID || c.watch.sessionID != p.sessionID:
		return "unfocused"
	case c.lead.turnEnds != p.turnEnds:
		return companionDropTurnEnded
	case c.userAway:
		return companionDropAway
	case d.companionPhone.EmbodimentLeaseActive():
		return "embodiment-lease"
	case !c.lead.lastAt.IsZero() && now.Sub(c.lead.lastAt) < companionLeadUserBurstGuard:
		return companionDropBurstGuard
	case c.running:
		return "busy"
	}
	inWindow := 0
	for _, at := range c.calls {
		if now.Sub(at) < companionCapWindow {
			inWindow++
		}
	}
	if inWindow >= limit {
		return "cap"
	}
	return ""
}

// directorFlushLeadNudge admits the pending nudge when its window ends: the
// memory gates first (a drop touches no file), then the body tier outside the
// lock, then the gates again and admission, which reserves the running slot,
// under the lock stop takes, so a stopped director never spawns the call.
func (d *Daemon) directorFlushLeadNudge(seq uint64) {
	c := &d.director
	c.mu.Lock()
	p := c.lead.pending
	if p == nil || p.seq != seq {
		c.mu.Unlock()
		return
	}
	if c.lead.timer != nil {
		c.lead.timer.Stop()
	}
	c.lead.pending, c.lead.timer = nil, nil
	c.mu.Unlock()
	if !d.directorActive() {
		return
	}
	cfg := d.companion.current().config
	cooldown := time.Duration(min(max(cfg.AgentCooldownSeconds, 10), 3600)) * time.Second
	limit := min(max(cfg.AgentHourlyCap, 1), 120)
	c.mu.Lock()
	if reason := d.leadNudgeGateLocked(p, c.clock(), limit); reason != "" {
		c.dropLocked(reason)
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	tier, harness, _, tierErr := d.companionBodyRoute(p.sessionID)
	c.mu.Lock()
	now := c.clock()
	reason := d.leadNudgeGateLocked(p, now, limit)
	if reason == "" {
		switch {
		case tierErr:
			reason = "tier-error"
		case harness == "":
			reason = "no-harness"
		case !c.pool.SupportsHarness(harness):
			reason = "no-ephemeral"
		default:
			reason = c.admitLockedWithPriority(now, cooldown, limit, true)
		}
	}
	if reason != "" {
		c.dropLocked(reason)
		c.mu.Unlock()
		return
	}
	call := companionCall{
		sessionID: p.sessionID, pack: c.focusLocked().pack, kind: companionTriggerLeadUserMessage, harness: harness,
		// The ring applies a user entry at the turn start that delivers it, or
		// into the running turn as a steer, so the lead is working even when
		// its snapshot has not caught up.
		phase: c.watch.phase, turnActive: true, failed: c.watch.failed, asks: len(c.watch.asks),
		priority: companionPriorityHigh, puppeteerTier: tier, userText: p.text,
	}
	c.mu.Unlock()
	go d.directorCall(call)
}

// leadRecordedLocked anchors the burst guard when a lead_user_message call
// spawns and records (directorRun); an admitted call that never spawned
// (a tier lookup drop) leaves it where it was.
func (c *companionDirector) leadRecordedLocked(kind string, now time.Time) {
	if kind == companionTriggerLeadUserMessage {
		c.lead.lastAt = now
	}
}

// companionLeadDigest is a lead_user_message digest's extra head lines: the
// lead's thinking state and the user's newest message on the focused session
// (the ring's own [user] line shows a whiteboard envelope's first line only).
func companionLeadDigest(call companionCall) string {
	if call.kind != companionTriggerLeadUserMessage {
		return ""
	}
	head := "\nlead: thinking (working on its reply to the user's newest message)"
	if call.userText != "" {
		head += "\nnewest_user_message: " + call.userText
	}
	return head
}
