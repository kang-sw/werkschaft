package wsremote

import (
	"context"
	"maps"
	"time"
)

const (
	defaultDirectoryDebounceDelay     = 3 * time.Second
	defaultDirectoryDebounceMax       = 5 * time.Second
	defaultMeshDirectoryDebounceDelay = 15 * time.Second
	defaultMeshDirectoryDebounceMax   = 30 * time.Second
)

func defaultAfterFunc(d time.Duration, fn func()) func() {
	t := time.AfterFunc(d, fn)
	return func() { t.Stop() }
}

func normalizeDirectoryDebounceOptions(opts *BridgeOptions) {
	if opts.AfterFunc == nil {
		opts.AfterFunc = defaultAfterFunc
	}
	if opts.DirectoryDebounceDelay <= 0 {
		opts.DirectoryDebounceDelay = defaultDirectoryDebounceDelay
	}
	if opts.DirectoryDebounceMax <= 0 {
		opts.DirectoryDebounceMax = defaultDirectoryDebounceMax
	}
	if opts.DirectoryDebounceMax < opts.DirectoryDebounceDelay {
		opts.DirectoryDebounceMax = opts.DirectoryDebounceDelay
	}
	if opts.MeshDirectoryDebounceDelay <= 0 {
		opts.MeshDirectoryDebounceDelay = defaultMeshDirectoryDebounceDelay
	}
	if opts.MeshDirectoryDebounceMax <= 0 {
		opts.MeshDirectoryDebounceMax = defaultMeshDirectoryDebounceMax
	}
	if opts.MeshDirectoryDebounceMax < opts.MeshDirectoryDebounceDelay {
		opts.MeshDirectoryDebounceMax = opts.MeshDirectoryDebounceDelay
	}
}

// directoryDebouncer coalesces rapid non-critical directory updates on an
// actor-owned loop using a bounded trailing deadline.
type directoryDebouncer struct {
	now     func() time.Time
	after   func(time.Duration, func()) func()
	delay   time.Duration
	maxWait time.Duration
	wake    chan struct{}

	active  bool
	firstAt time.Time
	fireAt  time.Time
	stopFn  func()
}

func newDirectoryDebouncer(opts BridgeOptions, delay, maxWait time.Duration, wake chan struct{}) directoryDebouncer {
	return directoryDebouncer{
		now:     opts.Now,
		after:   opts.AfterFunc,
		delay:   delay,
		maxWait: maxWait,
		wake:    wake,
	}
}

func (d *directoryDebouncer) due() bool {
	return d.active && !d.now().Before(d.fireAt)
}

// schedule arms or slides the trailing timer, clamped at firstAt+maxWait.
// It returns true when the deadline is already reached and the caller should
// flush immediately instead of arming another wait.
func (d *directoryDebouncer) schedule(now time.Time) bool {
	target := now.Add(d.delay)
	if !d.active {
		d.active = true
		d.firstAt = now
	}
	if maxAt := d.firstAt.Add(d.maxWait); maxAt.Before(target) {
		target = maxAt
	}
	if !target.After(now) {
		return true
	}
	// Keep an already-clamped timer running so sustained bursts do not reset a
	// timer already aimed at the max deadline.
	if d.stopFn != nil && target.Equal(d.fireAt) {
		return false
	}
	if d.stopFn != nil {
		d.stopFn()
	}
	d.fireAt = target
	wake := d.wake
	d.stopFn = d.after(target.Sub(now), func() {
		signalBridge(wake)
	})
	return false
}

func (d *directoryDebouncer) reset() {
	if d.stopFn != nil {
		d.stopFn()
		d.stopFn = nil
	}
	d.active = false
	d.firstAt = time.Time{}
	d.fireAt = time.Time{}
}

// hasDirectoryLifecycleChange reports structural, binding, status, or stopped
// transitions that must bypass directory debouncing.
func hasDirectoryLifecycleChange(before, after []SessionDirectoryEntry) bool {
	old := make(map[string]SessionDirectoryEntry, len(before))
	for _, entry := range before {
		old[entry.SessionReplyID] = entry
	}
	for _, entry := range after {
		prior, ok := old[entry.SessionReplyID]
		if !ok {
			return true
		}
		if prior.BindingMode != entry.BindingMode || prior.Status != entry.Status {
			return true
		}
		if (prior.TurnState == "stopped") != (entry.TurnState == "stopped") {
			return true
		}
		delete(old, entry.SessionReplyID)
	}
	return len(old) > 0
}

func cloneTurnMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	return maps.Clone(src)
}

func sameTurnMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	return maps.Equal(a, b)
}

func (b *Bridge) markDirectoryImmediate() {
	b.directoryImmediate.Store(true)
	if b.mesh != nil {
		b.mesh.dirImmediate.Store(true)
	}
}

func (b *Bridge) seedPublishedTurns(entries []SessionDirectoryEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, entry := range entries {
		if entry.TurnState != "" {
			if _, notified := b.turns[entry.SessionReplyID]; !notified {
				b.publishedTurns[entry.SessionReplyID] = entry.TurnState
			}
		}
	}
}

func (b *Bridge) snapshotTurns() map[string]string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return cloneTurnMap(b.turns)
}

func (b *Bridge) hasPendingTurns() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.pendingTurns) > 0
}

func (b *Bridge) consumePendingDirectoryTurns() (turnsSnapshot, pending map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	turnsSnapshot = cloneTurnMap(b.turns)
	pending = b.pendingTurns
	b.pendingTurns = map[string]string{}
	return turnsSnapshot, pending
}

func (b *Bridge) recordPublishedTurns(entries []SessionDirectoryEntry, turns map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, state := range turns {
		b.publishedTurns[id] = state
	}
	for _, entry := range entries {
		if _, pending := turns[entry.SessionReplyID]; !pending {
			if _, notified := b.turns[entry.SessionReplyID]; !notified {
				b.publishedTurns[entry.SessionReplyID] = entry.TurnState
			}
		}
	}
}

func (b *Bridge) flushBeforeOnlineSnapshot() {
	drainedWake := false
	select {
	case <-b.directoryWake:
		drainedWake = true
	default:
	}
	if b.dirDebounce.active || b.dirBuild.pending || drainedWake || b.hasPendingTurns() {
		b.publishDirectory()
	}
}

func (b *Bridge) flushPendingDirectoryOnShutdown(runCtx context.Context) {
	ctx, cancel := context.WithTimeout(runCtx, 500*time.Millisecond)
	defer cancel()
	_ = b.call(ctx, func() error {
		b.shutdownSendCtx = ctx
		defer func() { b.shutdownSendCtx = nil }()
		drainWake := false
		select {
		case <-b.directoryWake:
			drainWake = true
		default:
		}
		if b.dirDebounce.active || b.dirBuild.pending || drainWake {
			b.publishDirectory()
		}
		return nil
	})
	if b.mesh != nil {
		b.mesh.flushPendingDirectoryOnShutdown(ctx)
	}
}

func (b *Bridge) snapshotPendingTurns() (turns map[string]string, hasStopped bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if len(b.pendingTurns) == 0 {
		return nil, false
	}
	turns = cloneTurnMap(b.pendingTurns)
	for _, state := range turns {
		if state == "stopped" {
			hasStopped = true
			break
		}
	}
	return turns, hasStopped
}

func (b *Bridge) resetDirDebounce() {
	b.dirDebounce.reset()
	b.dirPendingEntries = nil
	b.dirPendingTurns = nil
	if b.dirBuild.pending {
		b.dirBuild.deferBuild(&b.dirDebounce)
	}
}

func (b *Bridge) handleDirectoryWake() {
	defer b.dirBuild.rearmPending(&b.dirDebounce)
	rev, immediate, structural := b.takeDirectorySignals(false)
	turns, hasStopped := b.snapshotPendingTurns()
	coalescedTurns := b.dirBuild.pending && !structural && len(turns) > 0 && sameTurnMap(b.dirPendingTurns, turns)
	if !immediate {
		immediate = b.daemonRoomFanout() != b.room.advertised ||
			b.attachmentCapable() != b.attachment.advertised ||
			hasStopped
	}
	// Coalesce wakes only after a real change has armed the timer. First
	// wakes and turn reverts need the directory diff to detect no-ops.
	if !immediate && !structural && b.dirDebounce.active && !b.dirDebounce.due() && len(turns) > 0 &&
		(!b.dirBuild.dirty(rev) || b.dirBuild.blocked()) {
		turnsChanged := !sameTurnMap(b.dirPendingTurns, turns)
		b.dirPendingTurns = turns
		// Even unchanged pending turns can accompany a new task revision.
		// Retain its build deadline before an emission-only early return.
		if b.dirBuild.dirty(rev) {
			b.dirBuild.deferBuild(&b.dirDebounce)
		}
		if !turnsChanged || !b.dirDebounce.schedule(b.opts.Now()) {
			return
		}
	}
	// A clean turn revert still needs an immediate diff so it can cancel the
	// emission timer. Other routine revisions (including no-turn/task-only
	// changes) share the same bounded provider gate.
	turnRevert := len(b.dirPendingTurns) > 0 && len(turns) == 0
	if !immediate && !structural && !turnRevert && !b.dirDebounce.due() &&
		b.dirBuild.dirty(rev) && b.dirBuild.blocked() {
		b.dirPendingTurns = turns
		b.dirBuild.deferBuild(&b.dirDebounce)
		return
	}
	snap := b.directorySnapshot()
	b.dirBuild.observe(snap, &b.dirDebounce)
	entries := snap.entries
	if !immediate {
		immediate = hasDirectoryLifecycleChange(b.lastDirectory, entries)
	}
	if immediate || b.dirDebounce.due() {
		b.publishDirectory()
		return
	}
	up, rm := DiffSessionDirectories(b.lastDirectory, entries)
	if len(up) == 0 && len(rm) == 0 && len(turns) == 0 {
		b.resetDirDebounce()
		return
	}
	if b.dirDebounce.active {
		upPending, rmPending := DiffSessionDirectories(b.dirPendingEntries, entries)
		if len(upPending) == 0 && len(rmPending) == 0 && sameTurnMap(b.dirPendingTurns, turns) || coalescedTurns {
			// Catching up a deferred build is not a new turn notification.
			// Carry its fresh projection without sliding emission a second time.
			b.dirPendingEntries = entries
			return
		}
	}
	b.dirPendingEntries = entries
	b.dirPendingTurns = turns
	if b.dirDebounce.schedule(b.opts.Now()) {
		b.publishDirectory()
	}
}
