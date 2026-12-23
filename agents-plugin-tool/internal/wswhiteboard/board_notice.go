package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type noticeCoverage struct {
	TopicDir string `json:"topic_dir"`
	RunID    string `json:"run_id"`
	ETAEntry string `json:"eta_entry"`
}

type boardNotice struct {
	V           int              `json:"v"`
	ReplyID     string           `json:"reply_id"`
	SentAt      string           `json:"sent_at"`
	Reasons     []string         `json:"reasons"`
	HourlyEpoch string           `json:"hourly_epoch,omitempty"`
	Revision    string           `json:"revision,omitempty"`
	Covered     []noticeCoverage `json:"covered"`
}

// overdueRenudgeCooldown is the least time between two overdue nudges that
// cover the same run and ETA entry of a topic after the board changed. A new
// run, a new ETA entry, or the hourly clock is not held by it.
const overdueRenudgeCooldown = 10 * time.Minute

type noticePlan struct {
	receipt        boardNotice
	topic, message string
	next           time.Time
}

func eligibleState(v TopicStateView) bool {
	return v.State != nil && (v.State.Value == StateImplementing || v.State.Value == StateWaiting)
}

// Epochs follow numeric global history, including closed topics. Neither topic
// order, equal timestamps nor late imported recaps can establish an epoch.
func (s *State) hourlyEpoch() (string, time.Time) {
	return hourlyEpochFromEvents(s.stateEvents())
}

func parseAnyBoardNotice(e Entry) (boardNotice, time.Time, bool) {
	var n boardNotice
	if len(e.BoardNotice) == 0 || json.Unmarshal(e.BoardNotice, &n) != nil || n.V != 1 || len(n.Reasons) == 0 {
		return n, time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, n.SentAt)
	if canonical, ok := stateTimestamp(at); err != nil || !ok || canonical != n.SentAt || n.SentAt != e.At {
		return n, time.Time{}, false
	}
	for i, reason := range n.Reasons {
		if reason != "hourly" && reason != "overdue" || slices.Contains(n.Reasons[:i], reason) {
			return n, time.Time{}, false
		}
	}
	if slices.Contains(n.Reasons, "hourly") && folderNumber(n.HourlyEpoch, "e") == 0 {
		return n, time.Time{}, false
	}
	for _, c := range n.Covered {
		if !folderDirID(c.TopicDir) || folderNumber(c.RunID, "e") == 0 || folderNumber(c.ETAEntry, "e") == 0 {
			return n, time.Time{}, false
		}
	}
	return n, at, true
}

func parseBoardNotice(e Entry, reply string) (boardNotice, bool) {
	n, _, ok := parseAnyBoardNotice(e)
	if !ok || n.ReplyID != reply {
		return n, false
	}
	return n, true
}

const (
	maxCachedReplyStates = 64
	replyBloomWords      = 16
	replyBloomBits       = replyBloomWords * 64
	replyBloomProbes     = 4
)

func replyBloomHashes(reply string) (uint64, uint64) {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h1 := uint64(offset64)
	h2 := uint64(0x9e3779b97f4a7c15) ^ uint64(len(reply))
	for i := 0; i < len(reply); i++ {
		b := uint64(reply[i])
		h1 ^= b
		h1 *= prime64
		h2 ^= b + 0x9e3779b97f4a7c15 + (h2 << 6) + (h2 >> 2)
		h2 *= 0xbf58476d1ce4e5b9
	}
	h1 ^= h1 >> 30
	h1 *= 0xbf58476d1ce4e5b9
	h1 ^= h1 >> 27
	h1 *= 0x94d049bb133111eb
	h1 ^= h1 >> 31

	h2 ^= h2 >> 30
	h2 *= 0xbf58476d1ce4e5b9
	h2 ^= h2 >> 27
	h2 *= 0x94d049bb133111eb
	h2 ^= h2 >> 31
	h2 |= 1
	return h1, h2
}

func addReplyBloom(bits *[replyBloomWords]uint64, reply string) {
	h1, h2 := replyBloomHashes(reply)
	for k := uint64(0); k < replyBloomProbes; k++ {
		bit := (h1 + k*h2) & (replyBloomBits - 1)
		bits[bit>>6] |= uint64(1) << (bit & 63)
	}
}

func replyBloomMayContain(bits *[replyBloomWords]uint64, reply string) bool {
	h1, h2 := replyBloomHashes(reply)
	for k := uint64(0); k < replyBloomProbes; k++ {
		bit := (h1 + k*h2) & (replyBloomBits - 1)
		if bits[bit>>6]&(uint64(1)<<(bit&63)) == 0 {
			return false
		}
	}
	return true
}

type coveredReceipt struct {
	id       int
	revision string
	sent     time.Time
}

type activeRunKey struct {
	runID    string
	etaEntry string
}

type unblockedReceiptKey struct {
	topic       string
	declaration string
}

type replyNoticeState struct {
	covered        map[noticeCoverage]coveredReceipt
	hourly         time.Time
	hourlyID       int
	hourlyRevision string
	maxNoticeSent  time.Time
	hasNoticeSent  bool
	unblockedSent  map[unblockedReceiptKey]struct{}
}

type waitingCandidate struct {
	topic       string
	label       string
	decl        waitingDeclaration
	ticketStems []string
	targetsText string
}

type parsedStateEvents struct {
	topicStates         map[string]TopicStateView
	waitingDecls        map[string]waitingDeclaration
	hourlyEpoch         string
	hourlyAt            time.Time
	openOwnerAsks       map[string]int
	waitingCandidates   []waitingCandidate
	activeRuns          map[activeRunKey]struct{}
	activeWaitingDecls  map[string]struct{}
	replies             map[string]replyNoticeState
	repliesOverflowed   bool
	evictedRepliesBloom [replyBloomWords]uint64

	fallbackMu         sync.Mutex
	fallbackReplies    map[string]replyNoticeState
	replyFallbackScans uint64
}

func foldBoardNoticeIntoReply(rs *replyNoticeState, id int, n boardNotice, sent time.Time, epoch string, activeRuns map[activeRunKey]struct{}) {
	if !rs.hasNoticeSent || sent.After(rs.maxNoticeSent) {
		rs.maxNoticeSent = sent
		rs.hasNoticeSent = true
	}
	// Every full overdue section covers its entries, including hourly-only sends.
	for _, c := range n.Covered {
		if _, active := activeRuns[activeRunKey{runID: c.RunID, etaEntry: c.ETAEntry}]; !active {
			continue
		}
		if rs.covered == nil {
			rs.covered = map[noticeCoverage]coveredReceipt{}
		}
		if id > rs.covered[c].id {
			rs.covered[c] = coveredReceipt{id: id, revision: n.Revision, sent: sent}
		}
	}
	if n.HourlyEpoch == epoch && slices.Contains(n.Reasons, "hourly") {
		if sent.After(rs.hourly) {
			rs.hourly = sent
		}
		if id > rs.hourlyID {
			rs.hourlyID, rs.hourlyRevision = id, n.Revision
		}
	}
}

func foldUnblockedIntoReply(rs *replyNoticeState, r unblockedReceipt, activeWaitingDecls map[string]struct{}) {
	if _, active := activeWaitingDecls[r.Declaration]; !active {
		return
	}
	if rs.unblockedSent == nil {
		rs.unblockedSent = map[unblockedReceiptKey]struct{}{}
	}
	rs.unblockedSent[unblockedReceiptKey{topic: r.Topic, declaration: r.Declaration}] = struct{}{}
}

func (p *parsedStateEvents) replyState(s *State, reply string) replyNoticeState {
	if rs, ok := p.replies[reply]; ok {
		return rs
	}
	if !p.repliesOverflowed || s == nil {
		return replyNoticeState{}
	}
	if !replyBloomMayContain(&p.evictedRepliesBloom, reply) {
		return replyNoticeState{}
	}
	p.fallbackMu.Lock()
	defer p.fallbackMu.Unlock()
	if rs, ok := p.fallbackReplies[reply]; ok {
		return rs
	}
	p.replyFallbackScans++
	var rs replyNoticeState
	for _, doc := range s.Topics {
		for _, e := range doc.Entries {
			if e.Kind != EntrySystem || e.Imported || e.ItemID != 0 {
				continue
			}
			if len(e.BoardNotice) > 0 {
				if n, sent, ok := parseAnyBoardNotice(e); ok && n.ReplyID == reply {
					foldBoardNoticeIntoReply(&rs, folderNumber(e.ID, "e"), n, sent, p.hourlyEpoch, p.activeRuns)
				}
			}
			if len(e.UnblockedReceipt) > 0 {
				if r, ok := parseUnblockedReceipt(e); ok && r.ReplyID == reply {
					foldUnblockedIntoReply(&rs, r, p.activeWaitingDecls)
				}
			}
		}
	}
	if p.fallbackReplies == nil {
		p.fallbackReplies = make(map[string]replyNoticeState)
	} else if len(p.fallbackReplies) >= maxCachedReplyStates {
		clear(p.fallbackReplies)
	}
	p.fallbackReplies[reply] = rs
	return rs
}

func buildParsedStateEvents(s *State) *parsedStateEvents {
	events := s.stateEvents()
	fold := foldTopicStateEvents(events)
	epoch, at := fold.hourlyEpoch, fold.hourlyAt
	topicStates := fold.states
	waitingDecls := fold.waiting
	openOwnerAsks := s.openOwnerAsks()

	var activeRuns map[activeRunKey]struct{}
	for topic, v := range topicStates {
		if s.topicClosed(topic) || !eligibleState(v) || v.State.Value != StateImplementing || v.State.Run == nil {
			continue
		}
		if activeRuns == nil {
			activeRuns = map[activeRunKey]struct{}{}
		}
		activeRuns[activeRunKey{runID: v.State.Run.ID, etaEntry: v.State.Entry}] = struct{}{}
	}

	waitingCandidates, activeWaitingDecls := buildWaitingCandidates(s, topicStates, waitingDecls, openOwnerAsks)

	var (
		lastSeen          map[string]int
		replies           map[string]replyNoticeState
		repliesOverflowed bool
		evictedBloom      [replyBloomWords]uint64
	)
	for i, event := range events {
		e := event.entry
		if len(e.BoardNotice) > 0 {
			if n, sent, ok := parseAnyBoardNotice(e); ok {
				if lastSeen == nil {
					lastSeen = map[string]int{}
					replies = map[string]replyNoticeState{}
				}
				lastSeen[n.ReplyID] = i
				rs := replies[n.ReplyID]
				foldBoardNoticeIntoReply(&rs, folderNumber(e.ID, "e"), n, sent, epoch, activeRuns)
				replies[n.ReplyID] = rs
			}
		}
		if len(e.UnblockedReceipt) > 0 {
			if r, ok := parseUnblockedReceipt(e); ok {
				if lastSeen == nil {
					lastSeen = map[string]int{}
					replies = map[string]replyNoticeState{}
				}
				lastSeen[r.ReplyID] = i
				rs := replies[r.ReplyID]
				foldUnblockedIntoReply(&rs, r, activeWaitingDecls)
				replies[r.ReplyID] = rs
			}
		}
	}
	if len(lastSeen) > maxCachedReplyStates {
		repliesOverflowed = true
		type replyOrder struct {
			id      string
			lastIdx int
		}
		ranked := make([]replyOrder, 0, len(lastSeen))
		for id, idx := range lastSeen {
			ranked = append(ranked, replyOrder{id: id, lastIdx: idx})
		}
		slices.SortFunc(ranked, func(a, b replyOrder) int {
			if a.lastIdx != b.lastIdx {
				return b.lastIdx - a.lastIdx
			}
			return strings.Compare(b.id, a.id)
		})
		kept := make(map[string]replyNoticeState, maxCachedReplyStates)
		for _, item := range ranked[:maxCachedReplyStates] {
			kept[item.id] = replies[item.id]
		}
		for _, item := range ranked[maxCachedReplyStates:] {
			addReplyBloom(&evictedBloom, item.id)
		}
		replies = kept
	}

	return &parsedStateEvents{
		topicStates:         topicStates,
		waitingDecls:        waitingDecls,
		hourlyEpoch:         epoch,
		hourlyAt:            at,
		openOwnerAsks:       openOwnerAsks,
		waitingCandidates:   waitingCandidates,
		activeRuns:          activeRuns,
		activeWaitingDecls:  activeWaitingDecls,
		replies:             replies,
		repliesOverflowed:   repliesOverflowed,
		evictedRepliesBloom: evictedBloom,
	}
}

type boardStateEventsCache struct {
	generation int
	full       bool
	parsed     *parsedStateEvents
}

type noticePlanCacheHeader struct {
	generation     int
	full           bool
	noticeRevision string
	topicDirsRev   uint64
}

type cachedNoticePlan struct {
	notBefore time.Time
	next      time.Time
}

func (b *BoardDB) stateEventsCacheLocked() *parsedStateEvents {
	if b.stateEventsCache != nil && b.stateEventsCache.generation == b.generation && b.stateEventsCache.full == b.full {
		return b.stateEventsCache.parsed
	}
	parsed := buildParsedStateEvents(b.state)
	b.stateEventsCache = &boardStateEventsCache{
		generation: b.generation,
		full:       b.full,
		parsed:     parsed,
	}
	b.stateEventsComputes++
	return parsed
}

func sooner(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func (s *State) planNotice(reply string, dirs map[string]string, now time.Time, revisions ...string) noticePlan {
	var revision string
	if len(revisions) > 0 {
		revision = revisions[0]
	}
	if revision == "" {
		revision = s.boardRevision()
	}
	if _, ok := stateTimestamp(now); !ok {
		return noticePlan{receipt: boardNotice{V: 1, ReplyID: reply, Revision: revision, Covered: []noticeCoverage{}}}
	}
	return s.planNoticeFromParsed(reply, dirs, now, revision, buildParsedStateEvents(s))
}

func (s *State) planNoticeFromParsed(reply string, dirs map[string]string, now time.Time, revision string, parsed *parsedStateEvents) noticePlan {
	if revision == "" {
		revision = s.boardRevision()
	}
	now = now.Round(0)
	p := noticePlan{receipt: boardNotice{V: 1, ReplyID: reply, Revision: revision, Covered: []noticeCoverage{}}}
	if _, ok := stateTimestamp(now); !ok {
		return p
	}
	if parsed == nil {
		parsed = buildParsedStateEvents(s)
	}
	views := parsed.topicStates
	epoch, activation := parsed.hourlyEpoch, parsed.hourlyAt
	// A matching older receipt is not evidence that the current revision was
	// notified: authority can return to an earlier fingerprint after a revert.
	// Retain only the newest receipt for each covered run and hourly epoch.
	rs := parsed.replyState(s, reply)
	covered := rs.covered
	hourly := rs.hourly
	hourlyID := rs.hourlyID
	hourlyRevision := rs.hourlyRevision
	future := rs.hasNoticeSent && rs.maxNoticeSent.After(now)
	topics := make([]string, 0, len(dirs))
	for topic := range dirs {
		if !s.topicClosed(topic) {
			topics = append(topics, topic)
		}
	}
	sort.Slice(topics, func(i, j int) bool { return dirs[topics[i]] < dirs[topics[j]] })
	var overdue []string
	trigger, eligible := false, false
	for _, topic := range topics {
		v := views[topic]
		if !eligibleState(v) {
			continue
		}
		eligible = true
		if p.topic == "" {
			p.topic = topic
		}
		if v.State.Value != StateImplementing {
			continue
		}
		run := v.State.Run
		deadline, _ := time.Parse(time.RFC3339Nano, run.DeadlineAt)
		start, _ := time.Parse(time.RFC3339Nano, run.StartedAt)
		if start.After(now) {
			future = true
		}
		if now.Before(deadline) {
			p.next = sooner(p.next, deadline)
			continue
		}
		overdue = append(overdue, topic)
		c := noticeCoverage{dirs[topic], run.ID, v.State.Entry}
		p.receipt.Covered = append(p.receipt.Covered, c)
		switch prior := covered[c]; {
		case prior.id == 0:
			// A new run or ETA entry crossing its deadline is always news.
			p.next = sooner(p.next, now)
			trigger = true
		case prior.revision != p.receipt.Revision:
			// Still the same overdue run and ETA: a board edit re-arms the
			// nudge only once the cooldown since its last receipt has passed,
			// so a burst of edits cannot produce a burst of identical nudges.
			// The receipt is already in this in-memory state; no I/O. A receipt
			// stamped in the future is clock skew, not a cooldown: it is ignored
			// so it cannot suppress the nudge until real time catches up.
			if until := prior.sent.Add(overdueRenudgeCooldown); !prior.sent.After(now) && until.After(now) {
				p.next = sooner(p.next, until)
				continue
			}
			p.next = sooner(p.next, now)
			trigger = true
		}
	}
	if trigger {
		p.receipt.Reasons = append(p.receipt.Reasons, "overdue")
	}
	if eligible && epoch != "" && (hourlyID == 0 || hourlyRevision != p.receipt.Revision) {
		due := activation.Add(time.Hour)
		if !hourly.IsZero() {
			due = hourly.Add(time.Hour)
		}
		p.next = sooner(p.next, due)
		if !now.Before(due) {
			p.receipt.Reasons = append(p.receipt.Reasons, "hourly")
			p.receipt.HourlyEpoch = epoch
		}
	}
	if len(p.receipt.Reasons) == 0 {
		return p
	}
	p.receipt.SentAt, _ = stateTimestamp(now)
	var b strings.Builder
	fmt.Fprintf(&b, "Whiteboard lead nudge (%s).\n", strings.Join(p.receipt.Reasons, ", "))
	if slices.Contains(p.receipt.Reasons, "hourly") {
		b.WriteString("Open topics:\n")
		for _, topic := range topics {
			value := "absent"
			if v := views[topic]; v.State != nil {
				value = v.State.Value
			} else if v.Diagnostic != nil {
				value = "unknown (" + v.Diagnostic.Code + ")"
			}
			fmt.Fprintf(&b, "- %s: %s\n", s.TopicLabel(topic), value)
		}
	}
	b.WriteString("Overdue topics:\n")
	if len(overdue) == 0 {
		b.WriteString("- none\n")
	}
	for _, topic := range overdue {
		run := views[topic].State.Run
		fmt.Fprintf(&b, "- %s; owner %s; initial/current ETA %d/%d minutes; elapsed %d ms; extensions %d\n", s.TopicLabel(topic), run.Owner, run.InitialETAMinutes, run.ETAMinutes, runElapsed(run, now), run.ExtensionCount)
		if idx := s.topicDocIndex(topic); idx >= 0 {
			for _, e := range s.Topics[idx].Entries {
				if e.Kind != EntrySystem || e.Imported || e.ItemID != 0 || len(e.TopicState) == 0 {
					continue
				}
				r, code := parseTopicState(e)
				if code == "" && r.Op == "extend" && r.Run.ID == run.ID {
					fmt.Fprintf(&b, "  - extension to %d minutes: %s\n", r.Run.ETAMinutes, r.Reason)
				}
			}
		}
	}
	if future {
		b.WriteString("Clock diagnostic: future stored timestamp; elapsed is clamped at zero and notification clocks are not advanced early.\n")
	}
	b.WriteString("Reconcile declared work state and ETA with actual progress; keep unfinished, unworked topics actionable for the owner.")
	p.message = b.String()
	return p
}

// Notify replays authority and decides, enqueues, wakes, then records under the
// existing board lock. Callbacks MUST be low-level: no session mutex, key write,
// nested board open, render or delivery wait. eligible re-reads direct process/
// identity evidence immediately before enqueue. The caller resolves paths first.
// The optional ticket resolver also runs under this lock and must do bounded,
// read-only lookup without acquiring session or board locks.
// PID reuse is not authenticated; exit/stop can race the enqueue. Already queued
// mail retains the transport's ordinary wake behavior, not a delivery-time gate.
func (f FolderStore) Notify(reply string, now time.Time, eligible func() bool, enqueue func(string) error, wake func(), tickets ...TicketResolver) (next time.Time, err error) {
	present := false
	for _, name := range []string{"meta.json", "pending.json", "committed.json"} {
		if _, statErr := wsstate.Stat(filepath.Join(f.Dir, name)); statErr == nil {
			present = true
			break
		} else if !os.IsNotExist(statErr) {
			return next, statErr
		}
	}
	if !present {
		return next, nil
	}
	_, _, err = SharedFolderCache.openRevision(f, nil, func(before *State, meta *folderSession) error {
		if before == nil || meta == nil {
			return nil
		}
		dirs := map[string]string{}
		for _, ref := range meta.Topics {
			dirs[ref.Key] = ref.Dir
		}
		work := before.clone()
		var changed bool
		next, changed, err = mutateBoardNotice(work, dirs, reply, now, eligible, enqueue, wake, f.hit, tickets...)
		if err != nil || !changed {
			return err
		}
		intent, err := f.plan(meta, before, work)
		if err != nil {
			return err
		}
		if err := f.commit(intent); err != nil {
			return err
		}
		next = work.planNotice(reply, dirs, now).next
		return nil
	})
	return next, err
}

// PeekNotify reports the next scheduled deadline and whether reply currently
// has a due lead notice or unblocked item at now, without mutating board state
// or invoking delivery callbacks. Callers can skip preparing delivery gates
// while due is false, then construct them outside the board lock and call
// Notify when due is true.
func (b *BoardDB) PeekNotify(reply string, now time.Time, tickets ...TicketResolver) (next time.Time, due bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return time.Time{}, false, fmt.Errorf("whiteboard board DB is closed")
	}
	if !b.notifyCandidateLocked() {
		return time.Time{}, false, nil
	}
	if err := b.ensureFullLocked(); err != nil {
		return time.Time{}, false, err
	}
	parsed := b.stateEventsCacheLocked()
	rev := b.noticeRevisionLocked()
	header := noticePlanCacheHeader{
		generation:     b.generation,
		full:           b.full,
		noticeRevision: rev,
		topicDirsRev:   b.topicDirsRev,
	}
	if b.noticePlanHeader != header || b.noticePlans == nil {
		b.noticePlanHeader = header
		b.noticePlans = map[string]cachedNoticePlan{}
	}
	nowWall := now.Round(0)
	if utcYear := nowWall.UTC().Year(); utcYear < 0 || utcYear > 9999 {
		next = time.Time{}
	} else if cached, ok := b.noticePlans[reply]; ok && !nowWall.Before(cached.notBefore) && (cached.next.IsZero() || nowWall.Before(cached.next)) {
		next = cached.next
	} else if _, tsOK := stateTimestamp(nowWall); !tsOK {
		next = time.Time{}
	} else {
		delete(b.noticePlans, reply)
		b.planNoticeComputes++
		p := b.state.planNoticeFromParsed(reply, b.topicDirs, nowWall, rev, parsed)
		next = p.next
		if p.message != "" {
			return next, true, nil
		}
		if len(b.noticePlans) >= 64 {
			clear(b.noticePlans)
		}
		b.noticePlans[reply] = cachedNoticePlan{notBefore: nowWall, next: p.next.Round(0)}
	}
	var resolver TicketResolver
	if len(tickets) > 0 {
		resolver = tickets[0]
	}
	if len(b.state.planUnblockedFromParsed(reply, b.topicDirs, resolver, parsed)) > 0 {
		return next, true, nil
	}
	return next, false, nil
}

func (b *BoardDB) Notify(reply string, now time.Time, eligible func() bool, enqueue func(string) error, wake func(), tickets ...TicketResolver) (next time.Time, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return next, fmt.Errorf("whiteboard board DB is closed")
	}
	if !b.notifyCandidateLocked() {
		return next, nil
	}
	if err := b.ensureFullLocked(); err != nil {
		return next, err
	}
	revision := b.noticeRevisionLocked()
	sent := false
	var failedWork *State
	err = b.updateLockedCoW(func(work *State) error {
		next, sent, err = mutateBoardNoticeRevision(work, b.topicDirs, reply, now, eligible, enqueue, wake, b.hit, revision, tickets...)
		if err == nil && sent {
			failedWork = work
		}
		return err
	})
	if err == nil && sent && b.state != nil {
		// Plan from the committed state: the receipts appended above are
		// authority-neutral, so the commit advanced the memo pointer and
		// noticeRevisionLocked returns the cached hash without rehashing.
		// planNotice builds parsed events directly (no BoardDB event cache),
		// preserving the PeekNotify compute counters.
		next = b.state.planNotice(reply, b.topicDirs, now, b.noticeRevisionLocked()).next
	} else if err != nil && sent && failedWork != nil {
		// The mutate (and its enqueue/wake) succeeded but the commit failed:
		// failedWork is set only on that path (a mutate error leaves it nil),
		// so err here is the tx error. Preserve the legacy post-receipt
		// next from the failed work instead of the pre-receipt plan returned
		// by mutate. This replan runs only on the tx-error path, so the
		// success path keeps the committed-memo plan above with no extra
		// scan; failedWork is dropped below and never retained past Notify
		// (the board lock is still held; the failed work was never published).
		next = failedWork.planNotice(reply, b.topicDirs, now).next
	}
	failedWork = nil
	return next, err
}

func mutateBoardNotice(work *State, dirs map[string]string, reply string, now time.Time, eligible func() bool, enqueue func(string) error, wake func(), hit func(string) error, tickets ...TicketResolver) (next time.Time, changed bool, err error) {
	return mutateBoardNoticeRevision(work, dirs, reply, now, eligible, enqueue, wake, hit, "", tickets...)
}

func mutateBoardNoticeRevision(work *State, dirs map[string]string, reply string, now time.Time, eligible func() bool, enqueue func(string) error, wake func(), hit func(string) error, revision string, tickets ...TicketResolver) (next time.Time, changed bool, err error) {
	p := work.planNotice(reply, dirs, now, revision)
	next = p.next
	var resolver TicketResolver
	if len(tickets) > 0 {
		resolver = tickets[0]
	}
	unblocked := work.planUnblocked(reply, dirs, resolver)
	send := func(message string) (bool, error) {
		if message == "" || !eligible() {
			return false, nil
		}
		if err := enqueue(message); err != nil {
			return false, err
		}
		wake()
		return true, hit("notice-enqueued")
	}
	if sent, e := send(p.message); e != nil {
		return next, false, e
	} else if sent {
		data, e := json.Marshal(p.receipt)
		if e != nil {
			return next, false, e
		}
		work.appendEntry(p.topic, Entry{Kind: EntrySystem, Text: "Lead nudge sent: " + strings.Join(p.receipt.Reasons, ", "), BoardNotice: data}, now)
		changed = true
	}
	for _, ready := range unblocked {
		if sent, e := send(ready.message); e != nil {
			return next, false, e
		} else if sent {
			work.appendUnblocked(ready, now)
			changed = true
		}
	}
	return next, changed, nil
}
