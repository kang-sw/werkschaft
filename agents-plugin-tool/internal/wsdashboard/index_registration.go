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
	// Retain sequences after removal: a concurrent Refresh can hold a sequence
	// from its listing before acquiring any lane. An idle lane alone cannot
	// prove that resetting this sequence is safe from an ABA on re-registration.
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
	state.sequence++
	entry := x.sessions[id]
	if reg == nil {
		if entry != nil {
			state.removed = entry
			state.changed = true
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
		entry.session = next
		entry.retry = true
		entry.dirStampPersisted = false
		delete(x.readErrors, id)
	}
	x.registrations[id] = state
	x.mu.Unlock()
	if reg != nil && entry == nil {
		return // Unindexed writes retain the ordinary discovery path.
	}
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
	return x.registrations[id].sequence
}

func (x *Index) retryRegistration(id string, seq uint64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.registrations[id].sequence != seq {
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
	return ReadRegistration(d.dir, replyID)
}
