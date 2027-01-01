package wsagent

import (
	"fmt"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// runner_park.go keeps waiting spawned children out of memory.
//
// A child that finished its turn and holds no process is "waiting" for up to
// DefaultChildWaitingDays, and a parent may wake it with a message at any
// point of that window. Holding a conversation loop, its mail watch and its
// 30 s ticker for every one of them cost thousands of file operations a
// second on a daemon with hundreds of historical children. A waiting child
// is therefore parked: its loop ends, its record stays in r.closed (so every
// read of a record sees it) with r.parked set, and its agent.json and
// registration.json stay on disk without ended_at. A mail to its address, a
// send, or any control that needs its loop rehydrates it (unpark) from the
// record, which is the same load a daemon start performs.

// ParkedMailWatcher is the optional LeadMail extension a parked child's mail
// wake needs: WatchParked calls changed once when the mailbox of key holds
// mail (and at registration, when it already does), until stop is called. It
// holds no goroutine of its own per child and writes no file. A LeadMail
// that does not implement it keeps its children resident.
type ParkedMailWatcher interface {
	WatchParked(root, key string, changed func()) (stop func())
}

// canParkLocked reports whether the runner can wake a parked child.
func (r *Runner) canPark() bool {
	if r.opts.Mail == nil {
		return true
	}
	_, ok := r.opts.Mail.(ParkedMailWatcher)
	return ok
}

// recordParkable reports whether a record's child is quiet enough to hold no
// loop: spawned, open, no process or holder, no turn, and no input, mail,
// steer, or compaction in flight. It reads the record alone. An open union
// segment (ActivityStartedAt != 0) is not parkable: a parked record has no
// loop to settle it, and BindExecJobs revives only exec owners, so a segment
// whose waits did not survive the restart (no exec, no child, no background
// task) would strand forever. The resident loop settles it once the actual
// inventory is known, then the child can park normally on a later pass.
func (r *Runner) recordParkable(rec Record) bool {
	if rec.CompanionHandoffHeld || rec.CompanionHandoffSource != "" || rec.CloseAfterReport || rec.Lead || rec.Parent == nil || rec.ClosedAt != "" || rec.handedOff() || rec.HolderID != "" ||
		rec.ActivityStartedAt != 0 ||
		rec.TurnOpen || rec.BoardSidecarRequest != "" || rec.DurableTurn != nil || rec.PendingCompaction != nil || rec.QuotaContinuation != nil || rec.WSToolLoss != nil {
		return false
	}
	if r.durableProcess(rec.Backend) {
		return false
	}
	mark := rec.Voided
	if rec.LastTurn != nil {
		mark = max(mark, rec.LastTurn.Mark)
	}
	return rec.Sends <= mark && len(rec.Queued)+len(rec.Mail)+len(rec.Reports)+len(rec.Steered) == 0
}

// coldParkable picks the open records a daemon start lists parked instead of
// serving: quiet children (recordParkable) that no resident record needs
// above them: a parent stays resident while any of its children does.
func (r *Runner) coldParkable(open []Record, dead map[string]*admissionRefusal, orphans map[string]bool) map[string]bool {
	if !r.parkEnabled() || !r.canPark() {
		return nil
	}
	cold := map[string]bool{}
	for _, rec := range open {
		if dead[rec.ReplyID] == nil && !orphans[rec.ReplyID] && r.recordParkable(rec) {
			cold[rec.ReplyID] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, rec := range open {
			if cold[rec.ReplyID] || rec.Parent == nil || rec.Parent.Kind != ParentConversation {
				continue
			}
			if cold[rec.Parent.ReplyID] {
				cold[rec.Parent.ReplyID] = false
				delete(cold, rec.Parent.ReplyID)
				changed = true
			}
		}
	}
	return cold
}

// loadParked lists open, quiet record rec at Start with no loop: its mail is
// watched by the runner's one parked watch and nothing else of it runs.
func (r *Runner) loadParked(rec Record, resolved ...resolvedAgentBinding) {
	var binding resolvedAgentBinding
	if len(resolved) > 0 {
		binding = resolved[0]
	} else {
		binding = resolveBindingPaths(rec, resolveWorktreePath)
	}
	// Validate the cursor in memory, but keep the durable record until wake.
	// Repairing every inactive record here makes restore writes scale with history.
	validated := rec
	loadedCur, _ := r.reconcileLoadedSlotProvenance(&validated)
	st := r.parkedState(rec)
	r.mu.Lock()
	gen := r.registerParkedLocked(rec)
	if r.parkedSlotCursor == nil {
		r.parkedSlotCursor = map[string]slotCursor{}
	}
	r.parkedSlotCursor[rec.ReplyID] = loadedCur
	if r.closedRows == nil {
		r.closedRows = map[string]State{}
	}
	r.storeHydratedClosedLocked(rec, st)
	r.noteParkedWorktreeBindingLocked(rec.ReplyID, binding.root, binding.cwd, binding.rootResolved, binding.cwdResolved)
	r.mu.Unlock()
	r.watchParked(rec, gen)
}

// parkedOwnerSentinel is stored in Runner.liveOwners for parked children so
// OwnsLive can answer true without acquiring r.mu or any conversation lock.
var parkedOwnerSentinel = new(struct{})

// registerParkedLocked puts rec in the closed set as a parked child and
// returns its updated incarnation generation.
func (r *Runner) registerParkedLocked(rec Record) uint64 {
	r.storeHydratedClosedLocked(rec, r.parkedState(rec))
	if r.parked == nil {
		r.parked = map[string]bool{}
	}
	r.parked[rec.ReplyID] = true
	if r.convGen == nil {
		r.convGen = map[string]uint64{}
	}
	r.convGen[rec.ReplyID]++
	gen := r.convGen[rec.ReplyID]
	if rec.ClosedAt == "" {
		r.liveOwners.Store(rec.ReplyID, parkedOwnerSentinel)
	} else {
		r.liveOwners.Delete(rec.ReplyID)
	}
	r.indexChildLocked(rec)
	return gen
}

// watchParked installs rec's parked mail watch for parked incarnation gen.
func (r *Runner) watchParked(rec Record, gen uint64) {
	r.parkedWatchMu.Lock()
	defer r.parkedWatchMu.Unlock()
	w, ok := r.opts.Mail.(ParkedMailWatcher)
	if !ok || rec.WSKey == "" {
		return
	}
	r.mu.Lock()
	skip := r.closing || !r.parked[rec.ReplyID] || r.unparking[rec.ReplyID] != nil || r.convGen[rec.ReplyID] != gen
	r.mu.Unlock()
	if skip {
		return
	}
	id := rec.ReplyID
	stop := w.WatchParked(rec.Root, rec.WSKey, func() {
		r.mu.Lock()
		if r.closing || !r.parked[id] || r.unparking[id] != nil || r.convGen[id] != gen {
			r.mu.Unlock()
			return
		}
		r.wg.Add(1)
		r.mu.Unlock()
		go func() {
			defer r.wg.Done()
			r.unparkIfGen(id, gen)
		}()
	})
	r.mu.Lock()
	if r.parkStop == nil {
		r.parkStop = map[string]func(){}
	}
	if !r.closing && r.parked[id] && r.unparking[id] == nil && r.convGen[id] == gen && r.parkStop[id] == nil {
		r.parkStop[id] = stop
		stop = nil
	}
	r.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// historicalWatchTarget holds only the lightweight identity a historical mail
// watch needs, avoiding a full Record allocation per historical summary.
type historicalWatchTarget struct {
	id, root, key string
}

// maxHistoricalWatchRetries bounds recovery of a one-shot historical mail
// watcher whose wake could not read the cold record or raced another
// transition. Each pending entry is re-armed by the existing parked-expiry
// heartbeat sweep, at most this many consecutive attempts while its
// generation and live historical state are unchanged; permanently failing IO
// drops the entry instead of spinning.
const maxHistoricalWatchRetries = 3

type historicalWatchRetryEntry struct {
	target   historicalWatchTarget
	gen      uint64
	failures int
}

func (r *Runner) setHistoricalWatchRetryLocked(target historicalWatchTarget, gen uint64, failures int) {
	if r.closing || target.id == "" || failures > maxHistoricalWatchRetries {
		if e, ok := r.historicalWatchRetry[target.id]; ok && e.gen == gen {
			delete(r.historicalWatchRetry, target.id)
		}
		return
	}
	if r.historicalWatchRetry == nil {
		r.historicalWatchRetry = map[string]historicalWatchRetryEntry{}
	}
	r.historicalWatchRetry[target.id] = historicalWatchRetryEntry{target: target, gen: gen, failures: failures}
}

// retryHistoricalWatches re-arms pending one-shot historical watches from the
// periodic sweep. It never hydrates a record itself; the re-armed watcher
// fires again when mail is still pending and wakeHistoricalWithGen validates
// the live generation before reading.
func (r *Runner) retryHistoricalWatches() {
	r.mu.Lock()
	if r.closing {
		clear(r.historicalWatchRetry)
		r.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(r.historicalWatchRetry))
	for id := range r.historicalWatchRetry {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		r.installHistoricalWatch(historicalWatchTarget{id: id}, true)
	}
}

// finishHistoricalWatchWake records a bounded retry when a one-shot historical
// watcher wake hit a cold read failure or contended transition. Stale, closed,
// retired or re-generated callbacks never schedule resurrection.
func (r *Runner) finishHistoricalWatchWake(target historicalWatchTarget, gen uint64, baseFailures int, result historicalWakeResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		if e, ok := r.historicalWatchRetry[target.id]; ok && e.gen == gen {
			delete(r.historicalWatchRetry, target.id)
		}
		return
	}
	switch result {
	case historicalWakeResultWoken:
		delete(r.historicalWatchRetry, target.id)
	case historicalWakeResultRetry:
		s, known := r.closedIndex[target.id]
		if !known || !s.historical || s.retiredHistory || retainedPiBackend(s.state.Backend) ||
			s.state.ClosedAt != "" || s.state.HandedOffAt != "" ||
			r.convs[target.id] != nil || r.parked[target.id] || r.convGen[target.id] != gen {
			if e, ok := r.historicalWatchRetry[target.id]; ok && e.gen == gen {
				delete(r.historicalWatchRetry, target.id)
			}
			return
		}
		r.setHistoricalWatchRetryLocked(target, gen, baseFailures+1)
	default:
		if e, ok := r.historicalWatchRetry[target.id]; ok && e.gen == gen {
			delete(r.historicalWatchRetry, target.id)
		}
		if s, known := r.closedIndex[target.id]; !known || !s.historical || s.retiredHistory || retainedPiBackend(s.state.Backend) {
			delete(r.historicalWatchRetry, target.id)
		}
	}
}

// watchHistoricalAssociations installs one-shot parked mail watches for open
// historical associations after startup migration and loops are ready. Idle
// records keep their durable bytes untouched and start nothing; real pending
// or later mailbox work wakes them fresh under a new holder.
func (r *Runner) watchHistoricalAssociations() {
	if r == nil || r.opts.Mail == nil {
		return
	}
	if _, ok := r.opts.Mail.(ParkedMailWatcher); !ok {
		return
	}
	r.mu.Lock()
	targets := make([]historicalWatchTarget, 0)
	for id, summary := range r.closedIndex {
		if !summary.historical || summary.retiredHistory || summary.state.ClosedAt != "" || summary.state.HandedOffAt != "" || retainedPiBackend(summary.state.Backend) || summary.wsKey == "" ||
			r.convs[id] != nil || r.parked[id] || r.unparking[id] != nil {
			continue
		}
		targets = append(targets, historicalWatchTarget{id: id, root: summary.state.Root, key: summary.wsKey})
	}
	r.mu.Unlock()
	sort.Slice(targets, func(i, j int) bool { return targets[i].id < targets[j].id })
	for _, target := range targets {
		r.watchHistorical(target)
	}
}

// watchHistorical installs target's one-shot parked mail watch for its current
// historical incarnation generation. The callback captures only the identity
// and generation, never a full historical Record; wakeHistorical hydrates the
// body lazily if it has cooled out of memory.
func (r *Runner) watchHistorical(target historicalWatchTarget) {
	r.installHistoricalWatch(target, false)
}

// installHistoricalWatch installs one historical one-shot mail watcher. In
// recovery mode it consumes the pending retry entry whose generation must
// still match and re-arms with its bounded failure count. It holds
// parkedWatchMu only around watcher registration; record I/O runs in the
// wake goroutine outside all locks.
func (r *Runner) installHistoricalWatch(target historicalWatchTarget, recovery bool) {
	r.parkedWatchMu.Lock()
	defer r.parkedWatchMu.Unlock()
	w, hasWatcher := r.opts.Mail.(ParkedMailWatcher)
	r.mu.Lock()
	baseFailures := 0
	var expectedGen uint64
	if recovery {
		entry, ok := r.historicalWatchRetry[target.id]
		if !ok {
			r.mu.Unlock()
			return
		}
		target = entry.target
		baseFailures = entry.failures
		expectedGen = entry.gen
		if baseFailures > maxHistoricalWatchRetries {
			delete(r.historicalWatchRetry, target.id)
			r.mu.Unlock()
			return
		}
	}
	id := target.id
	if !hasWatcher || target.key == "" || id == "" {
		delete(r.historicalWatchRetry, id)
		r.mu.Unlock()
		return
	}
	if r.closing || r.convs[id] != nil || r.parked[id] || !r.historicalLocked(id) {
		delete(r.historicalWatchRetry, id)
		r.mu.Unlock()
		return
	}
	s, known := r.closedIndex[id]
	if !known || !s.historical || s.retiredHistory || retainedPiBackend(s.state.Backend) ||
		s.state.ClosedAt != "" || s.state.HandedOffAt != "" || s.wsKey == "" {
		delete(r.historicalWatchRetry, id)
		r.mu.Unlock()
		return
	}
	if recovery && r.convGen[id] != expectedGen {
		delete(r.historicalWatchRetry, id)
		r.mu.Unlock()
		return
	}
	if r.unparking[id] != nil || r.expiring[id] != nil {
		// Another transition owns id; keep a pending recovery for a later
		// sweep, but do not install a competing watcher now.
		r.mu.Unlock()
		return
	}
	var staleStop func()
	if recovery {
		delete(r.historicalWatchRetry, id)
		staleStop = r.parkStop[id]
		delete(r.parkStop, id)
	} else {
		delete(r.historicalWatchRetry, id)
	}
	if r.convGen == nil {
		r.convGen = map[string]uint64{}
	}
	r.convGen[id]++
	gen := r.convGen[id]
	fired := false // guarded by r.mu
	r.mu.Unlock()
	if staleStop != nil {
		staleStop()
	}
	stop := w.WatchParked(target.root, target.key, func() {
		r.mu.Lock()
		fired = true
		if r.closing || r.convs[id] != nil || r.parked[id] || r.convGen[id] != gen || !r.historicalLocked(id) {
			if e, ok := r.historicalWatchRetry[id]; ok && e.gen == gen {
				delete(r.historicalWatchRetry, id)
			}
			r.mu.Unlock()
			return
		}
		if r.unparking[id] != nil || r.expiring[id] != nil {
			// The one-shot subscription is already gone; preserve a bounded
			// recovery in case the competing transition fails.
			r.setHistoricalWatchRetryLocked(target, gen, baseFailures+1)
			r.mu.Unlock()
			return
		}
		stale := r.parkStop[id]
		delete(r.parkStop, id)
		r.wg.Add(1)
		r.mu.Unlock()
		go func() {
			defer r.wg.Done()
			if stale != nil {
				stale()
			}
			_, result := r.wakeHistoricalWithGenStatus(id, gen, true)
			r.finishHistoricalWatchWake(target, gen, baseFailures, result)
		}()
	})
	r.mu.Lock()
	install := !fired && !r.closing && r.convs[id] == nil && !r.parked[id] && r.unparking[id] == nil &&
		r.convGen[id] == gen && r.historicalLocked(id) && r.parkStop[id] == nil
	if install {
		if r.parkStop == nil {
			r.parkStop = map[string]func(){}
		}
		r.parkStop[id] = stop
		stop = nil
	} else if recovery && !fired && !r.closing && r.convs[id] == nil && !r.parked[id] &&
		r.convGen[id] == gen && r.historicalLocked(id) {
		r.setHistoricalWatchRetryLocked(target, gen, baseFailures)
	}
	r.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// dropParkedLocked forgets id's parked state and stops its mail watch.
// Dropping a parked incarnation is terminal (closed/archive/purge), so a
// retained parked MCP entry is voided with it, never left resolvable.
// The void is scoped to an actually parked incarnation: callers also
// reach this helper for ids whose rows merely became droppable while a
// live conversation still owns the MCP entry, and that entry must not
// be voided from under it.
func (r *Runner) dropParkedLocked(id string) {
	if r.parked[id] {
		r.voidMCPLocked(id)
	}
	delete(r.parkedMailFlush, id)
	delete(r.parked, id)
	delete(r.parkedSlotCursor, id)
	delete(r.historicalWatchRetry, id)
	r.liveOwners.CompareAndDelete(id, parkedOwnerSentinel)
	if stop := r.parkStop[id]; stop != nil {
		delete(r.parkStop, id)
		go stop()
	}
}

// isParked reports whether id is a parked child.
func (r *Runner) isParked(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.parked[id]
}

// unpark rehydrates parked child id (a no-op returning the open
// conversation, or nil when id is neither open nor parked). Concurrent
// callers wait for the one rehydration.
func (r *Runner) unpark(id string) *conv {
	return r.unparkWithGen(id, 0, false)
}

// retryUnpark follows a stale incarnation outside runner and conversation
// locks. The retry count is zero-based per target. Bound repeated heartbeat
// races even if a new incarnation parks before each admission.
const maxParkRetries = 3

func (r *Runner) retryUnpark(id string, retries int) *conv {
	if retries >= maxParkRetries {
		return nil
	}
	// unpark can return a resident conversation even during shutdown.
	select {
	case <-r.quit:
		return nil
	default:
		return r.unpark(id)
	}
}

func (r *Runner) atParkBoundary(point string, c *conv) {
	if hook := r.opts.parkRace; hook != nil {
		hook(point, c)
	}
}

// unparkIfGen rehydrates parked child id only while it still belongs to
// parked incarnation gen, so a delayed watch callback from an earlier parked
// generation never spuriously wakes a later parked generation.
func (r *Runner) unparkIfGen(id string, gen uint64) *conv {
	return r.unparkWithGen(id, gen, true)
}

func (r *Runner) unparkWithGen(id string, gen uint64, checkGen bool) *conv {
	c, _ := r.unparkForCompanionHandoff(id, gen, checkGen, false)
	return c
}

// A companion handoff rehydrates with its no-start gate already published.
// Even a failed durable write leaves the resident actor held for a retry.
func (r *Runner) unparkForCompanionHandoff(id string, gen uint64, checkGen, hold bool) (*conv, error) {
	for {
		r.mu.Lock()
		if c := r.convs[id]; c != nil {
			r.mu.Unlock()
			if checkGen {
				return nil, nil
			}
			return c, nil
		}
		if !r.parked[id] || r.closed[id].CloneIncomplete || (checkGen && r.convGen[id] != gen) {
			r.mu.Unlock()
			return nil, nil
		}
		if ch := r.unparking[id]; ch != nil {
			r.mu.Unlock()
			if checkGen {
				return nil, nil
			}
			<-ch
			continue
		}
		if r.closing {
			r.mu.Unlock()
			return nil, nil
		}
		select {
		case <-r.quit:
			r.mu.Unlock()
			return nil, nil
		default:
		}
		ch := make(chan struct{})
		if r.unparking == nil {
			r.unparking = map[string]chan struct{}{}
		}
		r.unparking[id] = ch
		rec := r.closed[id]
		parkedCur := r.parkedSlotCursor[id]
		stop := r.parkStop[id]
		delete(r.parkStop, id)
		r.mu.Unlock()
		slot := r.permissionSlot(id, wsdashboard.SessionDir(r.opts.Dir, id))
		// Wait for a parked revoke that already passed its ownership check.
		// Publishing unparking above fences later revokes through startup.
		slot.grantRendezvous.Lock()
		slot.grantRendezvous.Unlock()
		if stop != nil {
			stop()
		}
		if _, repaired := r.reconcileLoadedSlotProvenance(&rec); repaired {
			_ = r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec)
		}
		harnessTarget, harnessCur := r.effectiveHarnessSlotTarget(rec.Backend)
		initCur := maxSlotCursor(parkedCur, harnessCur)
		if harnessTarget != "" && harnessCur.after(parkedCur) {
			allowDirect := rec.SessionID == "" && r.slotTargetAuthPreflight(rec, harnessTarget) == nil
			if applyAdoptedAccountSlotToRecord(&rec, harnessTarget, true, allowDirect, harnessCur.rev) {
				_ = r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec)
			}
		}
		var holdErr error
		if hold {
			rec.CompanionHandoffHeld = true
			holdErr = r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec)
		}
		// startConvWithCursor enables syncSlotOnStart so c.loop() reconciles
		// any broadcast that landed between snapshotting harnessCur above and
		// inserting c into r.convs BEFORE entering select (before c.do returns
		// and before any inbox/mail/first-turn kick can execute).
		c := r.startConvWithCursor(rec, nil, false, nil, nil, initCur, true, true)
		r.mu.Lock()
		closed := r.closing
		delete(r.unparking, id)
		r.mu.Unlock()
		close(ch)
		if closed {
			return nil, nil
		}
		if c != nil && c.hasHeldInbox() {
			// Kick any inbox entry already on disk when rehydrating (e.g., a
			// dashboard post that landed right before or during parking).
			c.signalInbox()
		}
		return c, holdErr
	}
}

// unparkAll rehydrates every parked child among ids.
func (r *Runner) unparkIDs(ids []string) {
	for _, id := range ids {
		r.unpark(id)
	}
}

// wakeHistorical rehydrates an open historical association into a real
// conversation loop for real fresh work. The old holder association and
// credentials stay in the record until the loop's fresh launch retires the
// holder and mints new ones; no stale attach or bearer recovery runs here.
func (r *Runner) wakeHistorical(id string) *conv {
	return r.wakeHistoricalWithGen(id, 0, false)
}

// wakeHistoricalIfGen rehydrates a historical association only while it still
// belongs to watch incarnation gen, so a delayed watch callback from an earlier
// historical generation never spuriously wakes a later one.
func (r *Runner) wakeHistoricalIfGen(id string, gen uint64) *conv {
	return r.wakeHistoricalWithGen(id, gen, true)
}

func (r *Runner) wakeHistoricalWithGen(id string, gen uint64, checkGen bool) *conv {
	c, _ := r.wakeHistoricalWithGenStatus(id, gen, checkGen)
	return c
}

type historicalWakeResult int

const (
	historicalWakeResultStale historicalWakeResult = iota
	historicalWakeResultWoken
	historicalWakeResultRetry
)

func (r *Runner) wakeHistoricalWithGenStatus(id string, gen uint64, checkGen bool) (*conv, historicalWakeResult) {
	for {
		r.mu.Lock()
		if c := r.convs[id]; c != nil {
			delete(r.historicalWatchRetry, id)
			r.mu.Unlock()
			if checkGen {
				return nil, historicalWakeResultStale
			}
			return c, historicalWakeResultWoken
		}
		s, known := r.closedIndex[id]
		if !known || !s.historical || s.retiredHistory || retainedPiBackend(s.state.Backend) {
			delete(r.historicalWatchRetry, id)
			r.mu.Unlock()
			return nil, historicalWakeResultStale
		}
		if checkGen && (r.convGen[id] != gen || r.parked[id]) {
			if e, ok := r.historicalWatchRetry[id]; ok && e.gen == gen {
				delete(r.historicalWatchRetry, id)
			}
			r.mu.Unlock()
			return nil, historicalWakeResultStale
		}
		if ch := r.unparking[id]; ch != nil {
			r.mu.Unlock()
			if checkGen {
				return nil, historicalWakeResultRetry
			}
			<-ch
			continue
		}
		if r.closing {
			delete(r.historicalWatchRetry, id)
			r.mu.Unlock()
			return nil, historicalWakeResultStale
		}
		select {
		case <-r.quit:
			r.mu.Unlock()
			return nil, historicalWakeResultStale
		default:
		}
		ch := make(chan struct{})
		if r.unparking == nil {
			r.unparking = map[string]chan struct{}{}
		}
		r.unparking[id] = ch
		rec, resident := r.closed[id]
		if resident {
			if !rec.historicalAssociation || rec.CloneIncomplete {
				delete(r.unparking, id)
				r.mu.Unlock()
				close(ch)
				return nil, historicalWakeResultStale
			}
		} else {
			// A cold historical body hydrates on demand outside r.mu. The
			// summary revision and incarnation guards are rechecked after I/O
			// so a concurrent edit or lifecycle change never resurrects a
			// stale record.
			r.mu.Unlock()
			loaded, rev, ok := r.loadClosedRecordWithRev(id)
			r.mu.Lock()
			current, still := r.closedIndex[id]
			valid := ok && still && current.historical && !current.retiredHistory &&
				!retainedPiBackend(current.state.Backend) &&
				current.openGen == s.openGen && current.state.ClosedAt == s.state.ClosedAt &&
				current.state.HandedOffAt == s.state.HandedOffAt && current.rev == rev &&
				loaded.historicalAssociation && !loaded.CloneIncomplete &&
				r.convs[id] == nil && !r.closing &&
				(!checkGen || (r.convGen[id] == gen && !r.parked[id]))
			if !valid {
				delete(r.unparking, id)
				retry := ok && still && current.historical && !current.retiredHistory &&
					!retainedPiBackend(current.state.Backend) &&
					current.openGen == s.openGen && current.state.ClosedAt == s.state.ClosedAt &&
					current.state.HandedOffAt == s.state.HandedOffAt &&
					loaded.historicalAssociation && !loaded.CloneIncomplete &&
					r.convs[id] == nil && !r.closing &&
					(!checkGen || (r.convGen[id] == gen && !r.parked[id]))
				result := historicalWakeResultStale
				if !ok && still && current.historical && !current.retiredHistory &&
					!retainedPiBackend(current.state.Backend) &&
					current.openGen == s.openGen && current.state.ClosedAt == s.state.ClosedAt &&
					current.state.HandedOffAt == s.state.HandedOffAt &&
					r.convs[id] == nil && !r.closing &&
					(!checkGen || (r.convGen[id] == gen && !r.parked[id])) {
					result = historicalWakeResultRetry
				}
				r.mu.Unlock()
				close(ch)
				if retry {
					continue
				}
				return nil, result
			}
			rec = loaded
		}
		stop := r.parkStop[id]
		delete(r.parkStop, id)
		r.mu.Unlock()
		// Serialize historical wake startup with passive grant removal. The
		// published unparking marker makes removals wait or reclassify; this
		// rendezvous keeps a committed notice from arriving after startup.
		slot := r.permissionSlot(id, wsdashboard.SessionDir(r.opts.Dir, id))
		slot.grantRendezvous.Lock()
		slot.grantRendezvous.Unlock()
		if stop != nil {
			stop()
		}
		r.clearPendingMCPRecovery(id)
		if _, repaired := r.reconcileLoadedSlotProvenance(&rec); repaired {
			_ = r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec)
		}
		_, harnessCur := r.effectiveHarnessSlotTarget(rec.Backend)
		c := r.startConvWithCursor(rec, nil, false, nil, nil, harnessCur, true, true)
		r.mu.Lock()
		closed := r.closing
		delete(r.unparking, id)
		if c != nil && !closed {
			delete(r.historicalWatchRetry, id)
		}
		r.mu.Unlock()
		close(ch)
		if closed {
			return nil, historicalWakeResultStale
		}
		if c != nil && c.hasHeldInbox() {
			c.signalInbox()
		}
		if c == nil {
			return nil, historicalWakeResultStale
		}
		return c, historicalWakeResultWoken
	}
}

// parkedRecords lists the parked children's records, ordered by reply-id.
func (r *Runner) parkedRecords() []Record {
	r.mu.Lock()
	out := make([]Record, 0, len(r.parked))
	for id := range r.parked {
		if rec, ok := r.closed[id]; ok {
			out = append(out, rec)
		}
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ReplyID < out[j].ReplyID })
	return out
}

// parkedState is the presentation of a parked child: a waiting one.
func (r *Runner) parkedState(rec Record) State {
	st := closedState(rec)
	st.Status, st.ClosedAt = StatusIdle, ""
	st.IsChild = true
	st.Lifecycle = wsdashboard.SessionChildWaiting
	return st
}

// OwnsLive reports whether this daemon's runner serves session id as an open
// conversation: resident or parked. The index reads liveness of such a
// session from here, so its registration.json heartbeat is never rewritten.
//
// Lock-free: acquires neither r.mu nor c.mu so Index.effective and inbox
// write paths can never deadlock against Runner or conversation locks.
func (r *Runner) OwnsLive(id string) bool {
	var prev any
	for {
		v, ok := r.liveOwners.Load(id)
		if !ok {
			return false
		}
		if v == parkedOwnerSentinel {
			return true
		}
		c, ok := v.(*conv)
		if !ok || c == nil {
			return false
		}
		if !c.closedOrParked.Load() {
			return true
		}
		// If c just transitioned live -> parked (maybePark stores
		// parkedOwnerSentinel in liveOwners before setting c.closedOrParked)
		// or was replaced by a newer *conv generation, re-read liveOwners
		// once so the handoff never produces a transient false negative.
		if v == prev {
			return false
		}
		prev = v
	}
}

func (c *conv) isParkedOut() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.parkedOut
}

// parkEligibleLocked reports whether the conversation may leave memory now.
// It runs in the loop with c.mu held.
func (c *conv) parkEligibleLocked() bool {
	if c.silent != nil {
		return false
	}
	rec := &c.rec
	if c.companionHold.Load() || c.migrationHold.Load() || c.boardReplace.Load() != nil || c.pendingSettlement != nil || c.closed || c.parkedOut || c.noPark > 0 || c.releasedCheckout != "" || c.hidden || c.proc != nil || c.turn || c.spawnPending || c.wakeRefused || c.expiring ||
		c.replaying || c.holding || c.compacting || c.compactCommand || c.compactInternalTurn || c.cmpActive ||
		c.bgTasks != 0 || c.held != 0 || len(c.approvals) != 0 || len(c.steered) != 0 || c.isForeign() {
		return false
	}
	if c.idle != nil || c.actionTimer != nil || c.bgGraceTimer != nil || c.spawnTimer != nil || c.leverC != nil ||
		c.compactC != nil || c.modelWaitC != nil || c.modelWaitFallbackC != nil || c.modelWaitDrainC != nil || c.modelWaitCancelC != nil || c.modelWaitBackoffC != nil || c.quotaC != nil ||
		c.mailDebounce.timerC != nil || c.live.streamTimerC() != nil {
		return false
	}
	if len(c.inboxC) != 0 || len(c.mailC) != 0 || len(c.spawnC) != 0 || len(c.reqs) != 0 {
		return false
	}
	if !c.childWaitingLocked() {
		return false
	}
	if c.r.execLive(rec.ReplyID) > 0 {
		return false
	}
	return c.r.recordParkable(*rec) && c.releasedLocked() == ""
}

// maybePark runs in the loop on each heartbeat: a waiting child with nothing
// pending leaves memory. It reports whether the loop must end.
func (c *conv) maybePark() bool {
	r := c.r
	if !r.parkEnabled() || !r.canPark() || !r.startupReady() || !r.publicationReady() {
		return false
	}
	c.mu.Lock()
	ok := c.parkEligibleLocked()
	rec := c.rec
	c.mu.Unlock()
	if !ok || !r.noOpenChildren(rec.ReplyID) {
		return false
	}
	// Order with a send that is writing its inbox now: wmu is its first lock.
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.recordDirty {
		if err := c.persistRecord(); err != nil {
			return false
		}
	}
	// The presentation is taken before the runner's lock (c.mu is below it).
	st := c.memoryState()
	st.Lifecycle = wsdashboard.SessionChildWaiting
	// The runner's lock comes first, as everywhere that holds both. TryLock
	// prevents parking from blocking on a contended c.mu while holding r.mu;
	// if c.mu is busy, abort and retry on the next heartbeat.
	r.mu.Lock()
	if !c.mu.TryLock() {
		r.mu.Unlock()
		return false
	}
	if !c.parkEligibleLocked() || r.convs[c.rec.ReplyID] != c || r.unparking[c.rec.ReplyID] != nil || r.hasOpenChildLocked(c.rec.ReplyID) {
		c.mu.Unlock()
		r.mu.Unlock()
		return false
	}
	rec = c.rec
	// Store parkedOwnerSentinel in liveOwners (via registerParkedLocked)
	// BEFORE marking c.closedOrParked=true so a concurrent lock-free OwnsLive
	// never observes a false negative across the live -> parked handoff.
	gen := r.registerParkedLocked(rec)
	if r.parkedSlotCursor == nil {
		r.parkedSlotCursor = map[string]slotCursor{}
	}
	r.parkedSlotCursor[rec.ReplyID] = c.harnessSlotCursor
	c.parkedGen = gen
	c.parkedOut = true
	c.syncStateLocked()
	r.removeResidentLocked(c, rec)
	if r.escalations != nil {
		r.escalations.forgetRoot(rec.ReplyID)
	}
	if r.closedRows == nil {
		r.closedRows = map[string]State{}
	}
	r.storeHydratedClosedLocked(rec, st)
	r.noteParkedWorktreeBindingLocked(rec.ReplyID, c.canonRoot, c.canonCwd, c.canonRootResolved, c.canonCwdResolved)
	c.mu.Unlock()
	r.mu.Unlock()
	r.watchParked(rec, gen)
	return true
}

// parkEnabled is Options.ParkIdleChildren: the daemon turns it on.
func (r *Runner) parkEnabled() bool { return r.opts.ParkIdleChildren }

// noOpenChildren reports that id has no resident child conversation.
func (r *Runner) noOpenChildren(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.hasOpenChildLocked(id)
}

func (r *Runner) hasOpenChildLocked(id string) bool {
	if r.pendingSpawns[ParentRef{Kind: ParentConversation, ReplyID: id}] > 0 {
		return true
	}
	for child := range r.childrenIndex[ParentRef{Kind: ParentConversation, ReplyID: id}] {
		if r.convs[child] != nil || r.unparking[child] != nil {
			return true
		}
	}
	return false
}

// sweepParkedExpiry is the runner's one periodic sweep over parked children:
// those past agent.child_waiting_days are deleted as an awake child's own
// heartbeat deletes it, and their descendants with them. It reads memory.
// The same tick also reaps parked-retained MCP entries whose physical
// shard host is gone (sweepDeadParkedMCP), whether or not idle children
// park out of memory: the tick itself is unconditional, and the reap is
// bounded by the live parked MCP entries alone.
func (r *Runner) sweepParkedExpiry() {
	r.pruneClosedCache()
	if !r.startupReady() {
		return
	}
	r.sweepDeadParkedMCP()
	now := r.opts.Now()
	expiry := r.childWaitingExpiry()
	for _, rec := range r.parkedRecords() {
		at := lastActive(rec)
		if at.IsZero() || now.Sub(at) < expiry {
			continue
		}
		r.expireLater(rec.ReplyID)
	}
	r.sweepHistoricalExpiry()
}

// parkSweepTick runs shared maintenance without holding Runner locks. Append
// handle expiry also serves writers with no resident conversation, so it must
// run independently of startup readiness and child parking.
func (r *Runner) parkSweepTick(now time.Time, expire func(time.Time) error) {
	if err := expire(now); err != nil {
		r.logf("live append handle idle expiry: %.512s\n", err.Error())
	}
	r.flushChildMailCleanup()
	r.sweepParkedExpiry()
}

// startParkSweeper ticks shared maintenance and the parked expiry sweep.
func (r *Runner) startParkSweeper() {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			clear(r.historicalWatchRetry)
			r.mu.Unlock()
		}()
		interval := max(r.opts.heartbeat, time.Second)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				r.parkSweepTick(now, wslive.ExpireIdleAppendHandles)
			case <-r.quit:
				return
			}
		}
	}()
}

type parkedBinding struct {
	rec       Record
	root, cwd string
}

// parkedBindingsLocked snapshots records and their retained paths under r.mu.
func (r *Runner) parkedBindingsLocked() []parkedBinding {
	parked := make([]parkedBinding, 0, len(r.parked))
	for id := range r.parked {
		rec, ok := r.closed[id]
		if !ok {
			continue
		}
		s := r.closedIndex[id]
		parked = append(parked, parkedBinding{rec: rec, root: s.worktreeRoot, cwd: s.worktreeCwd})
	}
	return parked
}

// boundParkedConvs rehydrates and returns the parked children whose canonical
// root or working directory lies in target, for a checkout release.
//
// It reads the canonical paths retained when each record was parked or loaded
// (closedIndex, noteParkedWorktreeBindingLocked), so a resolved binding costs
// no file I/O per query and keeps its park-time symlink resolution until
// unpark re-resolves it, as a resident conversation's canonRoot/canonCwd do.
// Only an unretained slot (an unresolved path, or no closedIndex entry) is
// resolved here, memoized for this query only and never on failure.
func (r *Runner) boundParkedConvs(target string) []*conv {
	r.mu.Lock()
	parked := r.parkedBindingsLocked()
	r.mu.Unlock()
	return r.boundParkedSnapshot(target, parked)
}

// boundParkedSnapshot resolves and rehydrates a snapshot outside r.mu.
func (r *Runner) boundParkedSnapshot(target string, parked []parkedBinding) []*conv {
	sort.Slice(parked, func(i, j int) bool { return parked[i].rec.ReplyID < parked[j].rec.ReplyID })
	resolve := memoizeResolvedWorktreePath()
	var out []*conv
	for _, p := range parked {
		root, cwd := p.root, p.cwd
		if root == "" {
			root = resolve(p.rec.Root)
		}
		if !worktreePathContains(target, root) {
			if cwd == "" {
				cwd = resolve(p.rec.workDir())
			}
			if !worktreePathContains(target, cwd) {
				continue
			}
		}
		if c := r.unpark(p.rec.ReplyID); c != nil {
			out = append(out, c)
		}
	}
	return out
}

func (r *Runner) logPark(format string, args ...any) {
	fmt.Fprintf(r.opts.Log, format+"\n", args...)
}

// OwnsParked is consumed only by the dashboard index's startup snapshot
// cold/retry decision. It acquires neither runner nor conversation locks.
func (r *Runner) OwnsParked(id string) bool {
	owner, ok := r.liveOwners.Load(id)
	return ok && owner == parkedOwnerSentinel
}
