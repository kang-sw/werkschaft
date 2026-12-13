package wsholder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// scanConcurrency bounds parallel holder descriptor reads, attaches, and dead
// holder cleanups during Manager.scan so one stalled or reused-PID holder
// cannot block all others.
const scanConcurrency = 8

type scanEntryResult struct {
	id         string
	seen       bool
	incomplete bool
}

// Scanning the holders directory and attaching to holders: scan, cleanup, attach, and event delivery.

// Scan reads the holders directory and attaches to every holder this
// daemon is not attached to. A descriptor whose process is gone is removed
// with its directory, as is a directory left without a descriptor. So is one
// whose PID now belongs to another process: its endpoint does not answer and
// the process under the PID did not start when the descriptor says.
func (m *Manager) Scan() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.scan()
	m.wakeRun()
}

func (m *Manager) scan() {
	if m.isClosed() {
		return
	}
	incomplete := false
	dirs, err := os.ReadDir(m.opts.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.logf("scan: %v", err)
			incomplete = true
		}
		dirs = nil
	}
	valid := make([]string, 0, len(dirs))
	for _, d := range dirs {
		id := d.Name()
		if !d.IsDir() || !ValidID(id) {
			continue
		}
		valid = append(valid, id)
	}
	results := make([]scanEntryResult, len(valid))
	if len(valid) > 0 {
		workers := min(scanConcurrency, len(valid))
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(valid) {
						return
					}
					results[idx] = m.scanOne(valid[idx])
				}
			}()
		}
		wg.Wait()
	}
	seen := make(map[string]bool, len(results))
	for _, res := range results {
		if res.seen {
			seen[res.id] = true
		}
		if res.incomplete {
			incomplete = true
		}
	}
	// A holder whose directory vanished stays while attached (it rewrites
	// its descriptor) or while an active stop owns it; an idle unattached one
	// is forgotten.
	m.mu.Lock()
	for id, e := range m.entries {
		if !seen[id] && e.client == nil && e.stop == nil {
			delete(m.entries, id)
		}
	}
	m.incomplete = incomplete
	m.mu.Unlock()
}

func (m *Manager) scanOne(id string) scanEntryResult {
	m.mu.Lock()
	e := m.entries[id]
	stopping := e != nil && e.stop != nil
	m.mu.Unlock()
	if stopping {
		return scanEntryResult{id: id, seen: true}
	}
	dir := filepath.Join(m.opts.Dir, id)
	desc, err := ReadDescriptor(dir)
	if err != nil {
		info, statErr := os.Stat(dir)
		// A directory gone meanwhile is a holder that exited.
		removed := errors.Is(statErr, os.ErrNotExist)
		// Only a directory with no descriptor at all is an orphan to
		// clear once aged; one whose descriptor exists but does not read
		// or is invalid may still belong to a live holder, so it stays
		// and keeps the listing incomplete.
		missing := errors.Is(err, os.ErrNotExist)
		if statErr == nil && missing && time.Since(info.ModTime()) > orphanDirGrace {
			removed = os.RemoveAll(dir) == nil
		}
		return scanEntryResult{id: id, incomplete: !removed}
	}
	m.mu.Lock()
	e = m.entries[id]
	stopping = e != nil && e.stop != nil
	attached := e != nil && e.client != nil && e.desc.PID == desc.PID && e.desc.Port == desc.Port
	m.mu.Unlock()
	if stopping || attached {
		return scanEntryResult{id: id, seen: true}
	}
	if !m.opts.alive(desc.PID) {
		m.logf("holder %s (pid %d) is gone; removing its descriptor", id, desc.PID)
		if m.cleanup(desc, "unknown") == nil {
			return scanEntryResult{id: id, seen: false}
		}
		return scanEntryResult{id: id, seen: true, incomplete: true}
	}
	// A holder that died without removing its directory (a reboot, a
	// kill) leaves a descriptor whose PID the OS hands to another
	// process. Nothing could ever stop that entry, since the guarded
	// kill rightly refuses the stranger, so it is cleared here. Both
	// signs are required: a start mismatch alone is not proof on an OS
	// matched by wall clock, and a live holder answers its endpoint.
	if err := m.attach(desc); err != nil && attachCause(err) == CauseNoAnswer && !errors.Is(err, ErrDetached) &&
		errors.Is(m.sameProcess(desc), ErrStartTimeMismatch) {
		m.logf("holder %s is gone and pid %d belongs to another process; removing its descriptor", id, desc.PID)
		if m.cleanup(desc, "unknown") == nil {
			return scanEntryResult{id: id, seen: false}
		}
		return scanEntryResult{id: id, seen: true, incomplete: true}
	}
	return scanEntryResult{id: id, seen: true}
}

// cleanup persists an available exit before removing the holder directory.
// Old or abruptly killed holders may have no exit file.
func (m *Manager) cleanup(desc Descriptor, fallback string) error {
	return m.cleanupEntry(nil, desc, fallback)
}

func (m *Manager) validateCleanupTarget(expected *entry, desc Descriptor, dir string) (bool, error) {
	m.mu.Lock()
	cur := m.entries[desc.ID]
	var valid bool
	if expected != nil {
		valid = cur == expected && sameHolderIdentity(cur.desc, desc)
	} else {
		valid = cur == nil || (cur.stop == nil && sameHolderIdentity(cur.desc, desc))
	}
	m.mu.Unlock()
	if !valid {
		return false, nil
	}
	diskDesc, err := ReadDescriptor(dir)
	if err == nil {
		if !sameHolderIdentity(diskDesc, desc) {
			m.logf("holder %s: descriptor on disk changed (pid %d -> %d); skipping directory cleanup", desc.ID, desc.PID, diskDesc.PID)
			m.forgetIfMatching(expected, desc)
			return false, nil
		}
		return true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		m.logf("holder %s: revalidate descriptor: %v", desc.ID, err)
		return false, err
	}
	return true, nil
}

func (m *Manager) cleanupEntry(expected *entry, desc Descriptor, fallback string) error {
	dir := filepath.Join(m.opts.Dir, desc.ID)
	ok, err := m.validateCleanupTarget(expected, desc, dir)
	if !ok || err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "exit.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.logf("holder %s: read exit: %v", desc.ID, err)
		return err
	}
	exit := Exit{Reason: fallback, StoppedAt: time.Now().UTC().Format(time.RFC3339)}
	if err == nil {
		if err := json.Unmarshal(raw, &exit); err != nil {
			m.logf("holder %s: invalid exit: %v", desc.ID, err)
			return err
		}
	}
	ok, err = m.validateCleanupTarget(expected, desc, dir)
	if !ok || err != nil {
		return err
	}
	if m.opts.OnExit != nil {
		if err := m.opts.OnExit(desc, exit); err != nil {
			m.logf("holder %s: persist exit: %v", desc.ID, err)
			return err
		}
	}
	code, signal := "unknown", "none"
	if exit.ExitCode != nil {
		code = strconv.Itoa(*exit.ExitCode)
	}
	if exit.Signal != nil {
		signal = strconv.Itoa(*exit.Signal)
	}
	m.logf("stopped holder %s (pid %d) at %s: exit %s, signal %s, reason %s", desc.ID, desc.PID, exit.StoppedAt, code, signal, exit.Reason)
	ok, err = m.validateCleanupTarget(expected, desc, dir)
	if !ok || err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		m.logf("holder %s: remove directory: %v", desc.ID, err)
		return err
	}
	// If an attached holder died abruptly without delivering a protocol "exit"
	// frame, emit a synthetic exit once before forgetting the entry so consumers
	// settle instead of staying wedged as running. Never emit during Close,
	// never emit for an entry that never completed attach (e.g. a reused-PID
	// attach failure during Scan, which post-scan absence handling settles),
	// and dispatch asynchronously so opMu / Scan / Stop never deadlock on a
	// sink waiting for post-scan replay admission (e.g. attachReady).
	var sinks []Sink
	var ev Event
	emitExit := false
	var forgottenClient *Client
	m.mu.Lock()
	cur := m.entries[desc.ID]
	matches := cur != nil && sameHolderIdentity(cur.desc, desc) && (expected == nil && cur.stop == nil || cur == expected)
	if matches {
		if !m.closed && cur.everAttached && !cur.exitDelivered {
			cur.exitDelivered = true
			cur.child.State, cur.child.ExitCode, cur.child.Signal = "exited", exit.ExitCode, exit.Signal
			cur.child.Reason, cur.child.Detail, cur.child.StoppedAt = exit.Reason, exit.Detail, exit.StoppedAt
			sinks = m.sinks
			ev = Event{
				Event:     "exit",
				ExitCode:  exit.ExitCode,
				Signal:    exit.Signal,
				Reason:    exit.Reason,
				Detail:    exit.Detail,
				StoppedAt: exit.StoppedAt,
			}
			emitExit = true
		}
		delete(m.entries, desc.ID)
		forgottenClient = cur.client
	}
	m.mu.Unlock()
	if forgottenClient != nil {
		forgottenClient.Close()
	}
	if emitExit && len(sinks) > 0 {
		id := desc.ID
		go func() {
			for _, sink := range sinks {
				sink.HolderEvent(id, ev)
			}
		}()
	}
	return nil
}

func (m *Manager) forgetIfMatching(expected *entry, desc Descriptor) {
	m.mu.Lock()
	cur := m.entries[desc.ID]
	var forgottenClient *Client
	if cur != nil && sameHolderIdentity(cur.desc, desc) && (expected == nil && cur.stop == nil || cur == expected) {
		delete(m.entries, desc.ID)
		forgottenClient = cur.client
	}
	m.mu.Unlock()
	if forgottenClient != nil {
		forgottenClient.Close()
	}
}

func sameHolderIdentity(a, b Descriptor) bool {
	return a.ID == b.ID &&
		a.PID == b.PID &&
		a.Port == b.Port &&
		a.Token == b.Token &&
		a.StartedAt == b.StartedAt &&
		a.StartTicks == b.StartTicks
}

// handleDisconnect reacts promptly to a dropped holder connection without
// waiting for the periodic rescan. A live holder stays detached and
// reattachable; a dead PID is cleaned up under opMu so sinks receive a
// synthetic exit when no protocol exit frame arrived. A brief bounded recheck
// handles OS process teardown where the socket closes milliseconds before the
// PID leaves the process table.
func (m *Manager) handleDisconnect(desc Descriptor) {
	const (
		deadRecheckAttempts = 4
		deadRecheckInterval = 25 * time.Millisecond
	)
	for attempt := 0; ; attempt++ {
		if m.isClosed() {
			return
		}
		if !m.opts.alive(desc.PID) {
			break
		}
		if attempt >= deadRecheckAttempts {
			return
		}
		select {
		case <-m.stop:
			return
		case <-time.After(deadRecheckInterval):
		}
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.isClosed() || m.opts.alive(desc.PID) {
		return
	}
	m.mu.Lock()
	e := m.entries[desc.ID]
	stale := e == nil || e.client != nil || e.stop != nil || !sameHolderIdentity(e.desc, desc)
	m.mu.Unlock()
	if stale {
		return
	}
	m.logf("holder %s (pid %d) disconnected and is gone; removing its descriptor", desc.ID, desc.PID)
	_ = m.cleanupEntry(e, desc, "unknown")
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *Manager) isStopping() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopping
}

func (m *Manager) forget(id string) {
	m.mu.Lock()
	var client *Client
	if e := m.entries[id]; e != nil {
		client = e.client
		delete(m.entries, id)
	}
	m.mu.Unlock()
	if client != nil {
		client.Close()
	}
}

// attachCause is why a failed attach left the holder unattached.
func attachCause(err error) Cause {
	var attachErr *AttachError
	if errors.As(err, &attachErr) {
		return attachErr.Cause
	}
	return CauseNoAnswer
}

// attach attaches to the holder desc names and starts its record stream,
// after the last sequence this process saw from it. The outcome lands in
// the holder's entry.
func (m *Manager) attach(desc Descriptor) error {
	m.mu.Lock()
	e := m.entries[desc.ID]
	if e == nil {
		e = &entry{}
		m.entries[desc.ID] = e
	}
	if e.client != nil {
		old := e.client
		e.client = nil
		defer old.Close()
	}
	e.desc = desc
	from := uint64(0)
	if e.lastSeq > 0 {
		from = e.lastSeq + 1
	}
	m.mu.Unlock()

	id := desc.ID
	ctx, cancel := context.WithTimeout(context.Background(), attachDialTimeout+2*attachStepTimeout)
	defer cancel()
	audit := 0
	if m.opts.AuditChannel {
		audit = AuditVersion
	}
	client, info, err := AttachWith(ctx, desc, AttachOptions{Audit: audit}, func(ev Event) { m.event(id, ev) })
	if err != nil {
		cause := attachCause(err)
		m.mu.Lock()
		changed := e.cause != cause
		e.cause = cause
		m.mu.Unlock()
		if changed {
			m.logf("holder %s (pid %d) is unattached: %v", id, desc.PID, err)
		}
		return err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		client.Close()
		return ErrDetached
	}
	e.client, e.cause, e.child, e.everAttached = client, "", info.Child, true
	e.audit = Event{}
	if info.Audit > 0 {
		e.audit = Event{Event: EventAuditAttached, Next: info.NextSeq, Conn: info.Conn}
	}
	m.mu.Unlock()
	m.logf("attached to holder %s (pid %d, protocol %d)", id, desc.PID, info.Protocol)
	go func() {
		<-client.Done()
		shouldCheckDead := false
		m.mu.Lock()
		if e.client == client {
			e.client, e.cause, e.audit = nil, CauseNoAnswer, Event{}
			shouldCheckDead = !m.closed && e.stop == nil
		}
		m.mu.Unlock()
		if shouldCheckDead {
			m.handleDisconnect(desc)
		}
	}()
	if _, _, err := client.Replay(from); err != nil {
		client.Close()
		return err
	}
	return nil
}

// event records what an attached holder sent and passes it to the sink.
func (m *Manager) event(id string, ev Event) {
	var newlyLost uint64
	m.mu.Lock()
	if e := m.entries[id]; e != nil {
		switch ev.Event {
		case "output":
			if ev.Seq > e.lastSeq {
				e.lastSeq = ev.Seq
			}
		case "exit":
			if ev.Seq > e.lastSeq {
				e.lastSeq = ev.Seq
			}
			e.exitDelivered = true
			e.child.State, e.child.ExitCode, e.child.Signal = "exited", ev.ExitCode, ev.Signal
			e.child.Reason, e.child.Detail = ev.Reason, ev.Detail
		case "gap":
			// Only records this process never received are lost: a
			// replay a consumer asked for from an earlier sequence
			// (Client.Replay) reports again the ones long gone.
			from := ev.From
			if from <= e.lastSeq {
				from = e.lastSeq + 1
			}
			if ev.To > from {
				newlyLost = ev.To - from
				e.lost += newlyLost
			}
			if ev.To > 0 && ev.To-1 > e.lastSeq {
				e.lastSeq = ev.To - 1
			}
		}
	}
	sinks := m.sinks
	m.mu.Unlock()
	if newlyLost > 0 {
		m.logf("holder %s lost %d records before %d: they left its ring before the daemon received them", id, newlyLost, ev.To)
	}
	for _, sink := range sinks {
		sink.HolderEvent(id, ev)
	}
}

// AuditAttach returns the EventAuditAttached of holder id's current
// connection when it negotiated the audit channel. A consumer that starts
// receiving a holder's events after the attach (the client delivered that
// event before the consumer was listed) reads it here; the event may also
// reach it, so its handling must be idempotent per Conn.
func (m *Manager) AuditAttach(id string) (Event, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.entries[id]; e != nil && e.client != nil && e.audit.Event != "" {
		return e.audit, true
	}
	return Event{}, false
}
