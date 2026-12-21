package wsholder

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Stopping holders: Stop, StopAll, and the checks that a process is still its holder.

// Stop ends holder id and its child. An attached holder is asked through
// the protocol. One the daemon cannot attach to is killed with its process
// group (POSIX) or process tree (Windows), but only while the process under its PID still matches the start
// time its descriptor records, which guards against a reused PID;
// ErrStartTimeMismatch refuses the kill otherwise.
//
// Only short entry admission holds opMu; protocol stops, waits, guarded kills,
// and cleanup run outside opMu under per-holder deduplicated ownership so a
// stalled Stop cannot block Scan, Launch, or other holders.
func (m *Manager) Stop(id string) error {
	e, op, existing, desc, client, err := m.admitStop(id, true)
	if err != nil {
		return err
	}
	if existing != nil {
		<-existing.done
		return existing.err
	}
	return m.stopEntry(e, op, desc, client)
}

func (m *Manager) stopUnderOpMu(id string) error {
	e, op, existing, desc, client, err := m.admitStop(id, false)
	if err != nil {
		return err
	}
	if existing != nil {
		<-existing.done
		return existing.err
	}
	return m.stopEntry(e, op, desc, client)
}

func (m *Manager) admitStop(id string, acquireOpMu bool) (*entry, *stopOp, *stopOp, Descriptor, *Client, error) {
	if acquireOpMu {
		m.opMu.Lock()
	}
	m.mu.Lock()
	e := m.entries[id]
	incomplete := m.incomplete
	if e == nil {
		m.mu.Unlock()
		if acquireOpMu {
			m.opMu.Unlock()
		}
		if incomplete {
			return nil, nil, nil, Descriptor{}, nil, ErrUnknownHolderIncomplete
		}
		return nil, nil, nil, Descriptor{}, nil, ErrUnknownHolder
	}
	if e.stop != nil {
		existing := e.stop
		existing.waiters.Add(1)
		m.mu.Unlock()
		if acquireOpMu {
			m.opMu.Unlock()
		}
		return nil, nil, existing, Descriptor{}, nil, nil
	}
	op := &stopOp{done: make(chan struct{})}
	e.stop = op
	desc, client := e.desc, e.client
	m.mu.Unlock()
	if acquireOpMu {
		m.opMu.Unlock()
	}
	return e, op, nil, desc, client, nil
}

func (m *Manager) stopClock() stopClock {
	if m.opts.clock != nil {
		return m.opts.clock
	}
	return realStopClock{}
}

func (m *Manager) stopBudgets() (total, confirm time.Duration) {
	total = m.opts.stopWait
	if total <= 0 {
		total = stopWait
	}
	confirm = m.opts.stopKillConfirm
	if confirm <= 0 {
		confirm = min(stopKillConfirmWait, total/4)
	}
	if confirm >= total {
		confirm = total / 4
	}
	return total, confirm
}

func (m *Manager) pollInterval() time.Duration {
	if m.opts.stopPoll > 0 {
		return m.opts.stopPoll
	}
	return stopPollInterval
}

func (m *Manager) stopEntry(e *entry, op *stopOp, desc Descriptor, client *Client) (err error) {
	defer func() {
		m.mu.Lock()
		if cur := m.entries[desc.ID]; cur == e && cur.stop == op {
			cur.stop = nil
		} else if e.stop == op {
			e.stop = nil
		}
		op.err = err
		close(op.done)
		m.mu.Unlock()
	}()
	clock := m.stopClock()
	totalWait, confirmWait := m.stopBudgets()
	start := clock.now()
	deadline := start.Add(totalWait)
	gracefulDeadline := deadline.Add(-confirmWait)

	if client != nil {
		wasSame := hasProcessIdentity(desc) && m.opts.alive(desc.PID) && m.sameProcess(desc) == nil
		if m.stopViaProtocol(client, desc, gracefulDeadline, clock, wasSame) {
			return m.cleanupEntry(e, desc, "stop")
		}
	}
	if !m.opts.alive(desc.PID) {
		return m.cleanupEntry(e, desc, "unknown")
	}
	if err := m.sameProcess(desc); err != nil {
		if !m.opts.alive(desc.PID) {
			return m.cleanupEntry(e, desc, "unknown")
		}
		return err
	}
	// A detached locked controller must still receive its normal TERM grace:
	// its Setsid supervisor is outside the holder group killed below.
	if lockedSession(desc.Session) && clock.now().Before(gracefulDeadline) {
		if err := terminateHolder(desc.PID); err == nil && m.waitGoneUntil(desc, gracefulDeadline, clock, true) {
			return m.cleanupEntry(e, desc, "stop")
		}
		if err := m.sameProcess(desc); err != nil {
			if !m.opts.alive(desc.PID) {
				return m.cleanupEntry(e, desc, "stop")
			}
			return err
		}
	}
	if err := m.opts.kill(desc.PID); err != nil {
		m.logf("kill holder %s (pid %d): %v", desc.ID, desc.PID, err)
	}
	if !m.waitGoneUntil(desc, deadline, clock, true) {
		return fmt.Errorf("holder process %d did not end", desc.PID)
	}
	if err := m.cleanupEntry(e, desc, "killed"); err != nil {
		return err
	}
	m.logf("killed holder %s (pid %d) and its child", desc.ID, desc.PID)
	return nil
}

func (m *Manager) stopViaProtocol(client *Client, desc Descriptor, gracefulDeadline time.Time, clock stopClock, detectReuse bool) bool {
	remaining := gracefulDeadline.Sub(clock.now())
	if remaining <= 0 {
		client.Close()
		return false
	}
	timer := clock.newTimer(remaining)
	defer timer.stop()
	cancelCh := make(chan struct{})
	stopDone := make(chan error, 1)
	writeDeadline := time.Now().Add(remaining)
	go func() {
		stopDone <- client.stopBefore(cancelCh, writeDeadline)
	}()
	var stopErr error
	select {
	case stopErr = <-stopDone:
	case <-timer.channel():
		close(cancelCh)
		client.Close()
		<-stopDone
		return m.waitGoneUntil(desc, gracefulDeadline, clock, detectReuse)
	}
	if stopErr != nil {
		client.Close()
		return false
	}
	select {
	case <-client.Done():
	case <-timer.channel():
		client.Close()
	}
	if m.waitGoneUntil(desc, gracefulDeadline, clock, detectReuse) {
		return true
	}
	client.Close()
	return false
}

// stopAllRounds bounds StopAll's rescans for holders that appeared while
// it stopped the ones it knew.
const stopAllRounds = 3

// StopFailure is a holder or containment domain StopAll left running, and why.
type StopFailure struct {
	Info
	Error string `json:"error"`
	// LockDomain identifies a surviving locked-job domain, even after its holder ended.
	LockDomain string `json:"lock_domain,omitempty"`
	// The hosted census alone can identify a durable, known terminal remote
	// row with missing proof. Never infer eligibility from Error or Session.
	LockProfile              string `json:"lock_profile,omitempty"`
	RemoteCleanupState       string `json:"remote_cleanup_state,omitempty"`
	RemoteUnverifiedTerminal bool   `json:"remote_unverified_terminal,omitempty"`
}

// StopAllResult is StopAll's outcome: the holders it ended, and every
// holder or tracked lock domain still running afterwards. An empty Remaining is a
// complete stop.
type StopAllResult struct {
	Stopped   []string      `json:"stopped"`
	Remaining []StopFailure `json:"remaining"`
}

// StopAll ends every holder and its child, for a full quit. From its call
// no launch begins (ErrStopping), including one already queued behind
// opMu; a launch already running finishes first, since both hold opMu, so
// its holder is stopped too. Each round
// scans the holders directory, so a holder this manager is not attached to
// is found as well, and stops every holder not tried yet at once (Stop's
// protocol stop, or its guarded kill); a later round takes only the
// holders that appeared meanwhile. Remaining is then read from the
// directory and the process table, not from memory: every holder whose
// process still lives, with its stop's error when one was returned. After
// a complete stop launches stay refused, since the caller closes the
// manager next; with any holder remaining they are allowed again.
func (m *Manager) StopAll() StopAllResult {
	return m.stopAll(false)
}

// StopAllFenced holds the launch fence even after a partial holder stop.
// The Full Quit caller serializes attempts and releases the fence only
// when it keeps the daemon running.
func (m *Manager) StopAllFenced() (StopAllResult, func()) {
	result := m.stopAll(true)
	return result, func() { m.setStopping(false) }
}

func (m *Manager) stopAll(keepFence bool) StopAllResult {
	// Set before the wait, so a launch queued behind a running one is
	// refused, and again after it: a concurrent StopAll that left holders
	// may have allowed launches meanwhile.
	m.setStopping(true)
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.setStopping(true)
	tried := map[string]error{}
	for round := 0; round < stopAllRounds; round++ {
		m.scan()
		type stopTarget struct {
			id       string
			existing *stopOp
		}
		var targets []stopTarget
		m.mu.Lock()
		for id, e := range m.entries {
			if _, done := tried[id]; !done {
				if e.stop != nil {
					e.stop.waiters.Add(1)
				}
				targets = append(targets, stopTarget{id: id, existing: e.stop})
			}
		}
		m.mu.Unlock()
		if len(targets) == 0 {
			break
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].id < targets[j].id })
		errs := make([]error, len(targets))
		var wg sync.WaitGroup
		for i, target := range targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if target.existing != nil {
					<-target.existing.done
					errs[i] = target.existing.err
					return
				}
				errs[i] = m.stopUnderOpMu(target.id)
			}()
		}
		wg.Wait()
		for i, target := range targets {
			tried[target.id] = errs[i]
			if errs[i] != nil {
				m.logf("full stop: holder %s: %v", target.id, errs[i])
			}
		}
	}
	result := StopAllResult{Stopped: []string{}, Remaining: []StopFailure{}}
	m.mu.Lock()
	probe := m.domainSurvivors
	m.mu.Unlock()
	if probe != nil {
		result.AddDomainSurvivors(probe())
	}
	left := map[string]bool{}
	for _, failure := range result.Remaining {
		left[failure.ID] = true
	}
	for _, info := range m.survivors() {
		failure := StopFailure{Info: info, Error: "the holder still runs after the stop"}
		if err := tried[info.ID]; err != nil {
			failure.Error = err.Error()
		}
		left[info.ID] = true
		result.Remaining = append(result.Remaining, failure)
	}
	// A holder whose process is gone is stopped even when its stop reported
	// an error after the end (its exit record or directory cleanup failed,
	// logged above): the survivors, not the errors, decide what remains.
	for id := range tried {
		if !left[id] {
			result.Stopped = append(result.Stopped, id)
		}
	}
	sort.Strings(result.Stopped)
	if len(result.Remaining) > 0 {
		if !keepFence {
			m.setStopping(false)
		}
		m.logf("full stop incomplete: %d holder(s) remain", len(result.Remaining))
	}
	return result
}

func (m *Manager) setStopping(on bool) {
	m.mu.Lock()
	m.stopping = on
	m.mu.Unlock()
}

// survivors are the holders whose process lives, by id: every known entry
// and every descriptor in the holders directory whose PID is alive. It
// reads the directory itself, so a closed manager (whose scan does
// nothing) still answers truthfully.
func (m *Manager) survivors() []Info {
	byID := map[string]Info{}
	m.mu.Lock()
	for id, e := range m.entries {
		byID[id] = e.info()
	}
	m.mu.Unlock()
	dirs, err := os.ReadDir(m.opts.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.logf("full stop: read %s: %v", m.opts.Dir, err)
	}
	for _, d := range dirs {
		id := d.Name()
		if _, known := byID[id]; known || !d.IsDir() || !ValidID(id) {
			continue
		}
		if desc, err := ReadDescriptor(filepath.Join(m.opts.Dir, id)); err == nil {
			byID[id] = (&entry{desc: desc}).info()
		}
	}
	out := []Info{}
	for _, info := range byID {
		if m.opts.alive(info.PID) {
			out = append(out, info)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func hasProcessIdentity(desc Descriptor) bool {
	return desc.StartTicks != 0 || (desc.StartedAt > 0 && !math.IsNaN(desc.StartedAt) && !math.IsInf(desc.StartedAt, 0))
}

// sameProcess returns nil when the process under desc.PID is the holder
// that wrote desc, and the reason a kill is refused otherwise. The boot-clock
// start decides where the holder recorded one and the OS reports one; the
// wall-clock start, within startTimeTolerance, decides everywhere else.
func (m *Manager) sameProcess(desc Descriptor) error {
	if desc.PID <= 0 {
		return fmt.Errorf("invalid holder pid %d; not killed", desc.PID)
	}
	if desc.StartTicks != 0 {
		ticks, err := m.opts.procTicks(desc.PID)
		if err != nil {
			return fmt.Errorf("the start time of process %d could not be read, so it was not killed: %w", desc.PID, err)
		}
		if ticks != 0 {
			if ticks != desc.StartTicks {
				return ErrStartTimeMismatch
			}
			return nil
		}
	}
	if desc.StartedAt <= 0 || math.IsNaN(desc.StartedAt) || math.IsInf(desc.StartedAt, 0) {
		return ErrStartTimeMismatch
	}
	started, err := m.opts.procStart(desc.PID)
	if err != nil {
		return fmt.Errorf("the start time of process %d could not be read, so it was not killed: %w", desc.PID, err)
	}
	recorded := time.Unix(0, int64(desc.StartedAt*float64(time.Second)))
	if diff := started.Sub(recorded); math.Abs(float64(diff)) > float64(startTimeTolerance) {
		return ErrStartTimeMismatch
	}
	return nil
}

func (m *Manager) pidGone(desc Descriptor, detectReuse bool) bool {
	if !m.opts.alive(desc.PID) {
		return true
	}
	// Wall-clock mismatches can follow clock adjustments while the holder
	// is still alive. Only a boot-clock mismatch proves PID reuse here;
	// sameProcess may fall back to wall time when procTicks returns zero.
	if detectReuse && desc.StartTicks > 0 {
		if ticks, err := m.opts.procTicks(desc.PID); err == nil && ticks > 0 && ticks != desc.StartTicks {
			return true
		}
	}
	return false
}

// waitGoneUntil waits for desc's holder process to end (or, when detectReuse is
// set, for its PID to belong to a different process) up to deadline.
func (m *Manager) waitGoneUntil(desc Descriptor, deadline time.Time, clock stopClock, detectReuse bool) bool {
	if m.pidGone(desc, detectReuse) {
		return true
	}
	poll := m.pollInterval()
	var timer stopTimer
	defer func() {
		if timer != nil {
			timer.stop()
		}
	}()
	for {
		remaining := deadline.Sub(clock.now())
		if remaining <= 0 {
			return false
		}
		step := min(poll, remaining)
		if timer == nil {
			timer = clock.newTimer(step)
		} else {
			timer.reset(step)
		}
		<-timer.channel()
		if m.pidGone(desc, detectReuse) {
			return true
		}
	}
}
