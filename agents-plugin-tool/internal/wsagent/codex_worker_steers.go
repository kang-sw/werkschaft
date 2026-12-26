package wsagent

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/codexshard"
)

const (
	maxCodexEchoes   = 32
	maxCodexGuidance = 16
	codexMask        = "[redacted]"
	// codexSettledUnknown never matches a record, so nothing that ran before
	// this evidence began is assumed to be covered by it.
	codexSettledUnknown = -1
)

// codexEchoes is what the runner knows of the user messages in an open Codex
// worker turn, so that Codex's own history of the turn can tell a pending
// steer from an input that was already applied. A nil pointer means nothing is
// recorded. Like the turn that holds it, it is immutable once stored.
type codexEchoes struct {
	// Items are the applied messages in order, plus masked ones seen while
	// steers were held (Key set). They are ids rather than a position, since a
	// gap can hide a message between two applied ones.
	Items []codexEcho `json:"items,omitempty"`
	// Truncated means older applied items were dropped from Items.
	Truncated bool `json:"truncated,omitempty"`
	// Settled is how many steers had left the journal at this version's last
	// journal write. An older writer keeps it unread, so a different count
	// means steers were settled without their item ids being recorded.
	Settled int `json:"settled,omitempty"`
	// Guidance holds digests of compaction guidance not yet echoed. It has no
	// journal entry, but it appears in the history like a steer.
	Guidance []string `json:"guidance,omitempty"`
	// Held means an answer or message arrived while steers were held, so the
	// pending ones need the history even if a later replay misses nothing.
	Held bool `json:"held,omitempty"`
}

type codexEcho struct {
	ID string `json:"id"`
	// Key is the pre-mask digest of a message that was seen but not applied.
	Key string `json:"key,omitempty"`
}

func (turn *codexWorkerTurn) echoes() codexEchoes {
	if turn == nil || turn.Echoes == nil {
		return codexEchoes{}
	}
	return *turn.Echoes
}

func (turn *codexWorkerTurn) withEchoes(e codexEchoes) *codexWorkerTurn {
	next := *turn
	next.Echoes = &e
	return &next
}

func (e codexEchoes) has(id string) bool {
	return slices.ContainsFunc(e.Items, func(it codexEcho) bool { return it.ID == id })
}

// with returns e with it recorded, replacing an entry of the same id.
func (e codexEchoes) with(it codexEcho) codexEchoes {
	items := slices.Clone(e.Items)
	if i := slices.IndexFunc(items, func(old codexEcho) bool { return old.ID == it.ID }); i >= 0 {
		items[i] = it
	} else if items = append(items, it); len(items) > maxCodexEchoes {
		items, e.Truncated = items[len(items)-maxCodexEchoes:], true
	}
	e.Items = items
	return e
}

func (rec Record) settledSteers() int { return rec.SteerSeq - len(rec.Steered) }

// noteSettledSteers follows a journal write by this version. before is the
// count the journal had until now. If it does not match, another writer
// settled steers, and the evidence stays marked incomplete.
func (rec *Record) noteSettledSteers(before int) {
	turn := rec.CodexWorkerTurn
	if turn == nil {
		return
	}
	e, now := turn.echoes(), rec.settledSteers()
	if now == before || e.Settled != before {
		return
	}
	e.Settled = now
	rec.CodexWorkerTurn = turn.withEchoes(e)
}

func (c *conv) codexWorker() bool {
	return c.rec.Backend == BackendCodex && !c.rec.Lead && c.rec.Parent != nil
}

// codexEchoesOf returns the evidence of the open worker turn if turnID names
// it. During a replay that turn can still be waiting to be stored.
func (c *conv) codexEchoesOf(turnID string) (codexEchoes, bool) {
	rec := c.record()
	switch replay := c.codexReplayTurn; {
	case turnID == "":
	case rec.codexWorkerTurnID() == turnID:
		return rec.CodexWorkerTurn.echoes(), true
	case replay != nil && replay.ID == turnID:
		return replay.echoes(), true
	}
	return codexEchoes{}, false
}

// editCodexEchoes replaces that evidence. The next record write stores it: a
// steer's own receipt, or else the write of the cursor that passes the message.
func (c *conv) editCodexEchoes(turnID string, edit func(codexEchoes) codexEchoes) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	switch replay := c.codexReplayTurn; {
	case turnID == "":
	case c.rec.codexWorkerTurnID() == turnID:
		turn := c.rec.CodexWorkerTurn
		c.rec.CodexWorkerTurn = turn.withEchoes(edit(turn.echoes()))
		c.recordDirty = true
	case replay != nil && replay.ID == turnID:
		c.codexReplayTurn = replay.withEchoes(edit(replay.echoes()))
	}
}

// holdsCodexSteers reports that records of the open worker turn may be missing
// and its history will be read. Until then, an answer cannot be counted
// against its steer and an echo's text does not say which copy it is.
func (c *conv) holdsCodexSteers() bool {
	if !c.codexWorker() || !c.rec.TurnOpen || c.frozenCut() {
		return false
	}
	return c.wrapHold || c.replaying && (c.codexSteerGap || c.codexSteersUnread() ||
		c.codexTurnLoss == codexWorkerTurn{HolderID: c.rec.HolderID, StartSeq: c.rec.TurnStartSeq})
}

// holdCodexSteers notes an answer or message that was held, not applied.
func (c *conv) holdCodexSteers() {
	if len(c.steered) == 0 || c.codexSteersUnread() {
		return
	}
	c.codexSteersHeld = c.replaying
	rec := c.record()
	c.editCodexEchoes(rec.codexWorkerTurnID(), func(e codexEchoes) codexEchoes {
		e.Held = true
		return e
	})
}

// codexSteersUnread reports pending steers whose answer or message was held
// and not yet settled by the history, by this daemon or an earlier one.
func (c *conv) codexSteersUnread() bool {
	if !c.codexWorker() || len(c.steered) == 0 {
		return false
	}
	rec := c.record()
	return c.codexSteersHeld || rec.codexWorkerTurnID() != "" && rec.CodexWorkerTurn.echoes().Held
}

// noteCodexSteerGap finds records this conversation never applied. With no
// steer pending they can only have hidden answers that no longer matter.
func (c *conv) noteCodexSteerGap(ev Event) {
	if !c.codexWorker() {
		return
	}
	missing := ev.ReplayGap || ev.ReplayDone && ev.ReplayLost
	if c.replaying && ev.Seq > 0 && !c.codexReplaySeen {
		// The holder says that its ring wrapped only at ReplayDone, after the
		// records it still has were handled.
		c.codexReplaySeen = true
		if c.rec.HolderSeq > 0 && ev.Seq > c.rec.HolderSeq+1 {
			c.codexSteerGap, missing = true, true
		}
	}
	if missing && len(c.steered) == 0 {
		c.resyncCodexSteers()
	}
}

// takesCodexEcho reports whether a user message the harness took may settle a
// pending steer. For the open worker turn it first records the message's id,
// so the steer's receipt and the id are stored by one write.
func (c *conv) takesCodexEcho(ev Event, quiet bool) bool {
	if !c.codexWorker() {
		return true
	}
	held := c.holdsCodexSteers()
	if ev.userItemID == "" {
		return !held
	}
	echoes, known := c.codexEchoesOf(ev.codexTurnID)
	switch {
	case quiet || known && echoes.has(ev.userItemID):
		// The cursor passes a message only once its receipt is stored, so it
		// must not settle a later steer with the same text.
		return false
	case held:
		c.holdCodexSteers()
		// The history shows this message masked, with no digest.
		if key, ok := ev.userTakenID.(codexSteerID); ok && known && !key.matches(ev.UserTaken) {
			c.editCodexEchoes(ev.codexTurnID, func(e codexEchoes) codexEchoes {
				return e.with(codexEcho{ID: ev.userItemID, Key: string(key)})
			})
		}
		return false
	case known:
		guidance := -1
		if len(echoes.Guidance) > 0 && !slices.ContainsFunc(c.steered, func(s steeredReport) bool { return s.Text == ev.UserTaken }) {
			guidance = slices.Index(echoes.Guidance, codexshard.PreMaskID(ev.UserTaken))
		}
		c.editCodexEchoes(ev.codexTurnID, func(e codexEchoes) codexEchoes {
			if guidance >= 0 {
				e.Guidance = slices.Delete(slices.Clone(e.Guidance), guidance, guidance+1)
			}
			return e.with(codexEcho{ID: ev.userItemID})
		})
	}
	return true
}

// noteCodexGuidance records guidance written to the open worker turn.
func (c *conv) noteCodexGuidance(text string) {
	if !c.codexWorker() {
		return
	}
	rec := c.record()
	c.editCodexEchoes(rec.codexWorkerTurnID(), func(e codexEchoes) codexEchoes {
		sent := append(slices.Clone(e.Guidance), codexshard.PreMaskID(text))
		e.Guidance = sent[max(0, len(sent)-maxCodexGuidance):]
		return e
	})
}

// codexSteerFence is the last request written when the answer cursor was
// resynced. Answers up to it are already counted.
type codexSteerFence struct {
	epoch string
	last  uint64
}

// steerRequests is the request epoch of this attach and its last request.
func (p *codexProcess) steerRequests() (epoch string, last uint64) { return p.epoch, p.seq.Load() }

// skipsCodexSteerAnswer reports an answer that must not advance the cursor.
func (c *conv) skipsCodexSteerAnswer(ans *SteerAnswer) bool {
	if c.holdsCodexSteers() {
		c.holdCodexSteers()
		return true
	}
	fence := c.codexSteerFence
	parts := strings.Split(ans.request, "/")
	if fence.epoch == "" || len(parts) != 4 {
		return false
	}
	epoch, seq := parts[2], parts[3]
	if epoch == fence.epoch {
		n, err := strconv.ParseUint(seq, 10, 64)
		return err == nil && n <= fence.last
	}
	// Another epoch is a later attach only if it is the running one.
	p, ok := c.proc.(interface{ steerRequests() (string, uint64) })
	if !ok {
		return false
	}
	current, _ := p.steerRequests()
	return epoch != current
}

// resyncCodexSteers counts every steer written so far as answered. It is an
// assignment, since an interrupt of an older daemon was counted too and can
// have put the cursor ahead.
func (c *conv) resyncCodexSteers() {
	if p, ok := c.proc.(interface{ steerRequests() (string, uint64) }); ok {
		c.codexSteerFence.epoch, c.codexSteerFence.last = p.steerRequests()
	}
	c.steerAnswers, c.codexSteersHeld = c.steerSeq, false
	rec := c.record()
	seq, held := max(rec.SteerAnswerSeq, c.eventSeq), rec.CodexWorkerTurn.echoes().Held
	if rec.SteerAnswers == c.steerAnswers && rec.SteerAnswerSeq == seq && !held {
		return
	}
	c.update(func(rec *Record) {
		rec.SteerAnswers, rec.SteerAnswerSeq = c.steerAnswers, seq
		if held {
			e := rec.CodexWorkerTurn.echoes()
			e.Held = false
			rec.CodexWorkerTurn = rec.CodexWorkerTurn.withEchoes(e)
		}
	})
}

// reconcileCodexWorkerSteers settles the pending steers by the items of the
// open worker turn as Codex saved them. The turn must be the expected one, and
// complete. It runs in the loop, before that turn's TurnEnd.
//
// Steers the turn took get their ordinary receipt. On nil the rest were not
// taken, and the TurnEnd requeues them. On an error only the steers that the
// history cannot decide are still pending, for failCodexWorkerRecovery. The
// error holds no message text.
func (c *conv) reconcileCodexWorkerSteers(items []codexItem) error {
	if !c.codexWorker() {
		return nil
	}
	rec := c.record()
	turnID := rec.codexWorkerTurnID()
	var plan codexSteerPlan
	if turnID == "" {
		plan = undecidedCodexSteers(c.steered, "the turn has no recorded identity")
	} else {
		echoes := rec.CodexWorkerTurn.echoes()
		plan = planCodexSteers(c.steered, echoes, echoes.Settled == rec.settledSteers(), items)
	}
	for _, t := range plan.taken {
		c.editCodexEchoes(turnID, func(e codexEchoes) codexEchoes { return e.with(codexEcho{ID: t.item}) })
		if i := c.steeredIndex(t.seq); i >= 0 {
			c.steerTakenAt(i, false)
		}
	}
	c.resyncCodexSteers()
	if len(plan.undecided) == 0 {
		return nil
	}
	for _, seq := range plan.untaken {
		if i := c.steeredIndex(seq); i >= 0 {
			c.requeueSteer(i)
		}
	}
	return fmt.Errorf("the saved history does not settle %d pending steer(s): %s", len(plan.undecided), plan.reason)
}

func (c *conv) steeredIndex(seq int) int {
	return slices.IndexFunc(c.steered, func(s steeredReport) bool { return s.Seq == seq })
}

// codexSteerPlan sorts pending steer sequences by what a turn's history shows.
type codexSteerPlan struct {
	taken              []codexTakenSteer
	untaken, undecided []int
	reason             string // why the first undecided one is
}

type codexTakenSteer struct {
	seq  int
	item string
}

func undecidedCodexSteers(steered []steeredReport, reason string) codexSteerPlan {
	plan := codexSteerPlan{reason: reason}
	for _, s := range steered {
		plan.undecided = append(plan.undecided, s.Seq)
	}
	return plan
}

// planCodexSteers decides every pending steer before any is acted on. complete
// means echoes covers every steer settled so far. Steers with the same text
// are told apart only by count, so the earliest ones are the taken ones.
func planCodexSteers(steered []steeredReport, echoes codexEchoes, complete bool, items []codexItem) codexSteerPlan {
	type message struct{ id, text string }
	var messages []message
	position, shown := map[string]int{}, map[string]bool{}
	for _, item := range items {
		if item.Type != "userMessage" {
			continue
		}
		if _, repeated := position[item.ID]; repeated || item.ID == "" {
			return undecidedCodexSteers(steered, "it has a missing or repeated message id")
		}
		text := codexshard.UserMessageText(item.Content)
		position[item.ID], shown[text] = len(messages), true
		messages = append(messages, message{item.ID, text})
	}
	if len(messages) == 0 {
		return undecidedCodexSteers(steered, "it shows no input")
	}
	keys, firstKept := map[string]string{}, len(messages)
	for _, echo := range echoes.Items {
		at, ok := position[echo.ID]
		if !ok {
			return undecidedCodexSteers(steered, "it omits a message the worker already received")
		}
		keys[echo.ID], firstKept = echo.Key, min(firstKept, at)
	}

	pending, byDigest := map[string]int{}, map[string]string{}
	for _, s := range steered {
		if pending[s.Text]++; pending[s.Text] == 1 {
			byDigest[codexshard.PreMaskID(s.Text)] = s.Text
		}
	}
	matched, doubt := map[string][]string{}, map[string]string{}
	// The first message is the turn's own prompt, whatever its text.
	for i, m := range messages[1:] {
		key, recorded := keys[m.id]
		if recorded && key == "" {
			continue
		}
		text := m.text
		if recorded {
			text = byDigest[key]
		} else if strings.Contains(m.text, codexMask) {
			for candidate := range pending {
				if candidate == m.text || shown[candidate] || !maskedFrom(m.text, candidate) {
					continue
				}
				const reason = "a message in it is masked and cannot be matched"
				doubt[candidate], doubt[m.text] = reason, reason
			}
		}
		if pending[text] == 0 {
			continue
		}
		matched[text] = append(matched[text], m.id)
		if !complete || echoes.Truncated && i+1 < firstKept {
			doubt[text] = "a matching message may be an input that was already applied"
		}
	}
	guidance := map[string]int{}
	for _, digest := range echoes.Guidance {
		guidance[byDigest[digest]]++
	}
	for text, g := range guidance {
		if n := len(matched[text]); doubt[text] == "" && n > 0 && n < pending[text]+g {
			doubt[text] = "a matching message may be compaction guidance"
		}
	}

	plan := codexSteerPlan{}
	for _, s := range steered {
		ids, reason := matched[s.Text], doubt[s.Text]
		switch {
		case reason != "":
			if plan.undecided = append(plan.undecided, s.Seq); plan.reason == "" {
				plan.reason = reason
			}
		case len(ids) > 0:
			plan.taken = append(plan.taken, codexTakenSteer{seq: s.Seq, item: ids[0]})
			matched[s.Text] = ids[1:]
		default:
			plan.untaken = append(plan.untaken, s.Seq)
		}
	}
	return plan
}

// maskedFrom reports whether masking parts of text can have produced masked.
func maskedFrom(masked, text string) bool {
	parts := strings.Split(masked, codexMask)
	first, last := parts[0], parts[len(parts)-1]
	if len(text) < len(first)+len(last) || !strings.HasPrefix(text, first) || !strings.HasSuffix(text, last) {
		return false
	}
	text = text[len(first) : len(text)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		_, rest, ok := strings.Cut(text, part)
		if !ok {
			return false
		}
		text = rest
	}
	return true
}
