package wslive

import (
	"path/filepath"
	"sync"
)

var ringOrders = struct {
	sync.Mutex
	active map[string]*ringOrder
}{active: make(map[string]*ringOrder)}

type ringOrder struct {
	mu   sync.Mutex
	refs int
}

// RetainRingOrder returns the process-local ordering mutex for a ring directory
// and a release for its reference. Unlock the mutex before releasing the reference.
// Only active holders/waiters retain entries; idle directories consume no memory.
// Paths use the same lexical identity as the ring store, with no filesystem I/O.
func RetainRingOrder(dir string) (*sync.Mutex, func()) {
	dir = filepath.Clean(dir)
	ringOrders.Lock()
	order := ringOrders.active[dir]
	if order == nil {
		order = &ringOrder{}
		ringOrders.active[dir] = order
	}
	order.refs++
	ringOrders.Unlock()
	return &order.mu, func() {
		ringOrders.Lock()
		order.refs--
		if order.refs == 0 {
			delete(ringOrders.active, dir)
		}
		ringOrders.Unlock()
	}
}

// LockRingOrder orders hosted reducer application through ring persistence with
// external appends in the same daemon. Acquire before registration, conversation
// generation, slot ownership or ring-store locks; never acquire from inside them.
// This does not order harness events the daemon has not read yet.
func LockRingOrder(dir string) func() {
	mu, release := RetainRingOrder(dir)
	mu.Lock()
	return func() { mu.Unlock(); release() }
}
