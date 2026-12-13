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
	mu    sync.Mutex
	refs  int
	retry *ringRetry
}

// RetainRingOrder returns the process-local ordering mutex for a ring directory
// and a release for its reference. Unlock the mutex before releasing the reference.
// Only active holders/waiters and pending retries retain entries; idle directories
// consume no memory.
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

// ringRetry holds no entries of its own; its owner retains a bounded tool suffix.
type ringRetry struct {
	flush func() error
}

// RegisterRingRetry exposes an owner's retained completions to external writers.
// Call while holding LockRingOrder, before releasing a failed append's fence.
// The returned cancellation must run on owner teardown under the same fence.
func RegisterRingRetry(dir string, flush func() error) func() {
	_, release := RetainRingOrder(dir)
	dir = filepath.Clean(dir)
	retry := &ringRetry{flush: flush}
	ringOrders.Lock()
	ringOrders.active[dir].retry = retry
	ringOrders.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			ringOrders.Lock()
			if order := ringOrders.active[dir]; order != nil && order.retry == retry {
				order.retry = nil
			}
			ringOrders.Unlock()
			release()
		})
	}
}

// HasRingRetry reports a retained completion suffix. The caller holds
// LockRingOrder so the result remains stable until its append finishes.
func HasRingRetry(dir string) bool {
	ringOrders.Lock()
	defer ringOrders.Unlock()
	order := ringOrders.active[filepath.Clean(dir)]
	return order != nil && order.retry != nil
}

// FlushRingRetry drains retained completions before an external append. Hold
// LockRingOrder and no registration, generation, slot or ring-store locks:
// the owner takes those fences itself. An error forbids the later append.
func FlushRingRetry(dir string) error {
	ringOrders.Lock()
	order := ringOrders.active[filepath.Clean(dir)]
	var retry *ringRetry
	if order != nil {
		retry = order.retry
	}
	ringOrders.Unlock()
	if retry == nil {
		return nil
	}
	return retry.flush()
}
