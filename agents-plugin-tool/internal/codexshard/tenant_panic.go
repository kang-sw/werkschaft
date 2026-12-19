package codexshard

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// The handler belongs to Core and captures only safe function names while the
// originating panic is still on this stack. Never format its value or payload.
type tenantPanicBoundary struct {
	mu         sync.RWMutex
	handler    func()
	registered bool
	failed     atomic.Bool
	waitFailed atomic.Bool
}

func (b *tenantPanicBoundary) set(handler func()) {
	b.mu.Lock()
	b.handler = handler
	if handler != nil {
		b.registered = true
	}
	b.mu.Unlock()
}

func (b *tenantPanicBoundary) report(value any) {
	b.mu.RLock()
	handler, registered := b.handler, b.registered
	b.mu.RUnlock()
	if handler == nil && !registered {
		panic(value) // Standalone adapters keep their original panic behavior.
	}
	b.failed.Store(true)
	// A timer may already be runnable after successful CloseHost unregisters
	// Core. Retain no callback, but keep that formerly hosted origin contained.
	if handler != nil {
		handler()
	}
}

// call is used around callbacks and native operations whose caller must keep
// settling its barriers after a panic. Adapter locks must already be released.
func (b *tenantPanicBoundary) call(call func()) (ok bool) {
	defer func() {
		if value := recover(); value != nil {
			b.report(value)
		}
	}()
	call()
	return true
}

var errTenantPanic = errors.New("codexshard: tenant operation panicked")

// tenantLock tracks only the current goroutine's critical section. Unwind it
// before recovering, including router panics, so Core cleanup can take host.mu.
type tenantLock struct {
	mu   *sync.Mutex
	held bool
}

func (l *tenantLock) Lock()   { l.mu.Lock(); l.held = true }
func (l *tenantLock) Unlock() { l.held = false; l.mu.Unlock() }
func (l *tenantLock) release() {
	if l.held {
		l.Unlock()
	}
}

// SetTenantPanicHandler registers Core's optional panic boundary.
func (h *host) SetTenantPanicHandler(handler func()) { h.tenantPanic.set(handler) }

func (h *host) recoverTenant() {
	if value := recover(); value != nil {
		h.tenantPanic.report(value)
		h.failTenant()
	}
}

func (h *host) recoverTenantError(err *error) {
	if value := recover(); value != nil {
		h.tenantPanic.report(value)
		*err = errTenantPanic
		h.failTenant()
	}
}

func (h *host) tenantCall(call func()) bool {
	if h.tenantPanic.call(call) {
		return true
	}
	h.failTenant()
	return false
}

func (h *host) tenantError(call func() error) error {
	var err error
	if !h.tenantCall(func() { err = call() }) {
		return errTenantPanic
	}
	return err
}

func (h *host) failTenant() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.proc == nil {
		// A native Start panic has no process or pumps to join. Startup still
		// owns its gate until this failure has been reported to Core.
		h.stopLocked()
		return
	}
	// failLocked launches its owner outside mu; that owner drains before exits
	// and settles failing even if native cleanup panics.
	h.failLocked("tenant_panic", -1)
}

func (h *host) finishStart(done chan struct{}) {
	if done == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starting = nil
	close(done)
}

func (h *host) startPumps(proc wsholdergo.Process) {
	go h.writeInput(proc)
	go h.readOutput(proc)
	go h.readDiagnostics(proc)
	go h.wait(proc)
}
