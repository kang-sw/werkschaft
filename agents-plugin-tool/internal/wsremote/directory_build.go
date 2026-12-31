package wsremote

import "time"

// directoryBuildGate belongs to one actor. It limits provider work independently
// of outbound deltas, including revisions whose projection has no visible diff.
// The leading read never arms a timer; only deferred work needs a trailing wake.
type directoryBuildGate struct {
	now     func() time.Time
	after   func(time.Duration, func()) func()
	delay   time.Duration
	wake    chan struct{}
	rev     uint64
	valid   bool
	nextAt  time.Time
	pending bool
	stopFn  func()
	// A failed actor observes structural retries through the shared cache
	// watermark. An actor that has not failed still consumes its independent
	// structural signal, even if the other actor exhausted its own attempts.
	retryRev uint64
}

func newDirectoryBuildGate(opts BridgeOptions, delay time.Duration, wake chan struct{}) directoryBuildGate {
	return directoryBuildGate{now: opts.Now, after: opts.AfterFunc, delay: delay, wake: wake}
}

func (g *directoryBuildGate) dirty(rev uint64) bool {
	return !g.valid || g.rev != rev
}

func (g *directoryBuildGate) blocked() bool {
	return g.now().Before(g.nextAt)
}

func (g *directoryBuildGate) cancel() {
	if g.stopFn != nil {
		g.stopFn()
		g.stopFn = nil
	}
	g.pending = false
}

func (g *directoryBuildGate) deferBuild(emission *directoryDebouncer) {
	g.pending = true
	// An earlier emission deadline will read fresh state itself. Borrow that
	// physical wake without coupling the two independent deadlines.
	if emission.active && !emission.fireAt.After(g.nextAt) {
		if g.stopFn != nil {
			g.stopFn()
			g.stopFn = nil
		}
		return
	}
	if g.stopFn == nil {
		wake := g.wake
		g.stopFn = g.after(g.nextAt.Sub(g.now()), func() { signalBridge(wake) })
	}
}

// rearmPending restores a borrowed build wake when emission slides or resets.
func (g *directoryBuildGate) rearmPending(emission *directoryDebouncer) {
	if g.pending {
		g.deferBuild(emission)
	}
}

func (g *directoryBuildGate) observe(snap bridgeDirectorySnapshot, emission *directoryDebouncer) {
	changed := g.dirty(snap.rev) || snap.retryRev != 0
	g.cancel()
	g.rev, g.valid = snap.rev, true
	g.retryRev = snap.retryRev
	if changed {
		g.nextAt = g.now().Add(g.delay)
	}
	if snap.retryRev != 0 {
		g.deferBuild(emission)
	}
}

// takeDirectorySignals consumes each actor's own signals while holding the
// invalidation lock: a structural flag can never precede its revision bump.
// No builder holds this lock while acquiring Bridge.mu.
func (b *Bridge) takeDirectorySignals(mesh bool) (rev uint64, immediate, structural bool) {
	b.dirCache.mu.Lock()
	defer b.dirCache.mu.Unlock()
	rev = b.dirCache.rev
	var retryRev uint64
	if mesh {
		immediate, structural = b.mesh.dirImmediate.Swap(false), b.mesh.dirStructural.Swap(false)
		retryRev = b.mesh.dirBuild.retryRev
	} else {
		immediate, structural = b.directoryImmediate.Swap(false), b.directoryStructural.Swap(false)
		retryRev = b.dirBuild.retryRev
	}
	// Suppress only already-exhausted structural work for a failed actor.
	// New external revisions and lifecycle signals retain their bypass.
	if retryRev != 0 && rev <= b.dirCache.exhaustedRev {
		structural = false
	}
	return
}

func drainDirectoryWake(wake chan struct{}) {
	select {
	case <-wake:
	default:
	}
}

func (b *Bridge) stopDirectoryTimers() {
	b.dirBuild.cancel()
	b.resetDirDebounce()
	drainDirectoryWake(b.directoryWake)
	drainDirectoryWake(b.dirTimerWake)
}

func (e *MeshEngine) stopDirectoryTimers() {
	e.dirBuild.cancel()
	e.resetDirDebounce()
	drainDirectoryWake(e.wake)
	drainDirectoryWake(e.dirTimerWake)
}
