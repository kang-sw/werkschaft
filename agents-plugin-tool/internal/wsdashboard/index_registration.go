package wsdashboard

import (
	"path/filepath"
	"sync"
)

// Writers can hold LockRegistration. Notifications never enter a session lane,
// call the source/runner, or persist anything; only the trailing reread does.
var registrationListeners = struct {
	sync.Mutex
	byDir map[string]map[*Index]struct{}
}{byDir: map[string]map[*Index]struct{}{}}

type indexRegistration struct {
	// Sequences come from the index generation, never a reusable per-row counter.
	// Reclaimed rows compare against the floor so unlaned sweep errors cannot
	// survive removal and re-registration (ABA).
	sequence uint64
	removed  *indexEntry
	changed  bool
}

func (x *Index) listenRegistrations() {
	registrationListeners.Lock()
	defer registrationListeners.Unlock()
	dir := filepath.Clean(x.opts.Dir)
	if registrationListeners.byDir[dir] == nil {
		registrationListeners.byDir[dir] = map[*Index]struct{}{}
	}
	registrationListeners.byDir[dir][x] = struct{}{}
}

func (x *Index) unlistenRegistrations() {
	registrationListeners.Lock()
	defer registrationListeners.Unlock()
	dir := filepath.Clean(x.opts.Dir)
	delete(registrationListeners.byDir[dir], x)
	if len(registrationListeners.byDir[dir]) == 0 {
		delete(registrationListeners.byDir, dir)
	}
}

func notifyRegistration(dir, id string, reg *Registration) {
	registrationFallbacks.invalidate(dir, id)
	if reg == nil {
		forgetRegistration(RegistrationPath(dir, id))
	}
	registrationListeners.Lock()
	defer registrationListeners.Unlock()
	for x := range registrationListeners.byDir[filepath.Clean(dir)] {
		x.registrationChanged(id, reg)
	}
}

func (x *Index) registrationChanged(id string, reg *Registration) {
	x.mu.Lock()
	if x.registrations == nil {
		x.registrations = map[string]indexRegistration{}
	}
	state := x.registrations[id]
	x.registrationGen++
	state.sequence = x.registrationGen
	entry := x.sessions[id]
	if reg == nil {
		if entry != nil {
			state.removed = entry
			state.changed = true
			x.sortedRows = nil
			delete(x.sessions, id)
		}
		delete(x.readErrors, id)
	} else if entry != nil {
		entry.raw = reg.clone()
		next := entry.session
		next.Registration = reg.clone()
		same := next
		same.HeartbeatAt = entry.session.HeartbeatAt
		if !same.equal(entry.session) {
			state.changed = true
		}
		// Session/Sessions project liveness and runner closure outside x.mu.
		// Their callbacks must never run while a writer holds its row lock.
		x.setSessionLocked(entry, next)
		entry.retry = true
		entry.dirStampPersisted = false
		delete(x.readErrors, id)
	}
	x.registrations[id] = state
	x.mu.Unlock()
	// In-process writers discover new IDs through this bounded nudge too;
	// the periodic backstop only checks rows already held by the index.
	x.scheduleRegistrationRead(id)
}

func (x *Index) scheduleRegistrationRead(id string) {
	if x.registrationReread != nil {
		x.registrationReread(id)
	} else {
		x.Reread(id)
	}
}

func (x *Index) registrationSequence(id string) uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.registrationSequenceLocked(id)
}

// registrationSequenceLocked is the common fence for reads, errors and persistence.
// The caller holds x.mu.
func (x *Index) registrationSequenceLocked(id string) uint64 {
	if state, ok := x.registrations[id]; ok {
		return state.sequence
	}
	return x.registrationFloor
}

type registrationSnapshot struct {
	sequences map[string]uint64
	floor     uint64
}

func (s registrationSnapshot) sequence(id string) uint64 {
	if seq, ok := s.sequences[id]; ok {
		return seq
	}
	return s.floor
}

func (x *Index) snapshotRegistrations() registrationSnapshot {
	x.mu.Lock()
	defer x.mu.Unlock()
	snapshot := registrationSnapshot{sequences: make(map[string]uint64, len(x.registrations)), floor: x.registrationFloor}
	for id := range x.registrations {
		snapshot.sequences[id] = x.registrationSequenceLocked(id)
	}
	return snapshot
}

// reclaimRegistration runs under the session lane, after persistence and both
// removal hooks. Keep pending listener work visible so Refresh can join its lane.
func (x *Index) reclaimRegistration(id string, seq uint64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	state, ok := x.registrations[id]
	if !ok || x.registrationSequenceLocked(id) != seq || state.removed != nil || state.changed ||
		x.sessions[id] != nil || x.readErrors[id] || x.indexDeletes[id] {
		return
	}
	x.lanesMu.Lock()
	defer x.lanesMu.Unlock()
	if x.lanes[id] == nil {
		return
	}
	delete(x.registrations, id)
	x.registrationGen++
	x.registrationFloor = x.registrationGen
}

func (x *Index) retryRegistration(id string, seq uint64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.registrationSequenceLocked(id) != seq {
		return
	}
	x.readErrors[id] = true
	if entry := x.sessions[id]; entry != nil {
		entry.retry = true
	}
}

// Registration returns a private copy of the indexed file registration. Runner
// heartbeat and closure overlays belong to Session, never this raw lookup.
func (x *Index) Registration(replyID string) (Registration, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if entry := x.sessions[replyID]; entry != nil {
		return entry.raw.clone(), true
	}
	return Registration{}, false
}

// Registration returns the daemon's indexed raw registration, when available.
func (d *Daemon) Registration(dir, replyID string) (Registration, bool) {
	if d == nil || d.index == nil || filepath.Clean(dir) != filepath.Clean(d.dir) {
		return Registration{}, false
	}
	return d.index.Registration(replyID)
}

func (d *Daemon) readIndexedRegistration(replyID string) (Registration, error) {
	if reg, ok := d.Registration(d.dir, replyID); ok {
		return reg, nil
	}
	return d.registrationFallback(replyID, false)
}

// ReadIndexedRegistration uses this daemon's index and archive only for
// its own directory. Final delivery checks must use ReadRegistrationFresh.
func (d *Daemon) ReadIndexedRegistration(dir, replyID string) (Registration, error) {
	if d == nil || filepath.Clean(dir) != filepath.Clean(d.dir) {
		return ReadRegistration(dir, replyID)
	}
	return d.readIndexedRegistration(replyID)
}
