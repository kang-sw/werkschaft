package wsremote

import "context"

// Optional maintenance seam on BridgeMailbox so legacy or browser-only test
// fakes keep compiling while room-capable stores retry persisted local sibling
// deliveries independently inside the Bridge actor.
type bridgeRoomLocalMailbox interface {
	PendingRoomLocalCount() int
	DeliverPendingRoomLocal(context.Context) error
}

type bridgeRoomLocalRetry struct {
	mailbox bridgeRoomLocalMailbox
	retry   bridgeRetry
}

// PendingRoomLocalCount reports how many persisted local room sibling
// deliveries remain queued for the current account binding. Reads stay
// RAM-only when the binding is unchanged.
func (s *Store) PendingRoomLocalCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return 0
	}
	n := 0
	for _, ev := range s.rooms.events {
		n += len(ev.Pending)
	}
	return n
}

func (b *Bridge) initRoomLocalRetry() {
	m, ok := b.opts.Mailbox.(bridgeRoomLocalMailbox)
	if !ok {
		return
	}
	b.roomSync.local = bridgeRoomLocalRetry{mailbox: m}
}

func (b *Bridge) scheduleRoomLocalRetry(reset bool) {
	r := b.roomSync.local.retry
	if reset || r.delay == 0 {
		r.delay = b.opts.RetryInitial
	} else {
		r.delay = min(r.delay*2, b.opts.RetryMax)
	}
	r.next = b.opts.Now().Add(r.delay)
	b.roomSync.local.retry = r
}

func (b *Bridge) drainRoomLocal() {
	m := b.roomSync.local.mailbox
	if m == nil || b.ctx == nil || b.ctx.Err() != nil {
		return
	}
	before := m.PendingRoomLocalCount()
	if before == 0 {
		b.roomSync.local.retry = bridgeRetry{}
		return
	}
	if now := b.opts.Now(); !b.roomSync.local.retry.next.IsZero() && now.Before(b.roomSync.local.retry.next) {
		return
	}
	if err := m.DeliverPendingRoomLocal(b.ctx); err != nil {
		if b.ctx.Err() != nil {
			return
		}
		after := m.PendingRoomLocalCount()
		if after == 0 {
			b.roomSync.local.retry = bridgeRetry{}
			return
		}
		b.warn("remote room local delivery retry deferred")
		b.scheduleRoomLocalRetry(after < before)
		return
	}
	b.roomSync.local.retry = bridgeRetry{}
}
