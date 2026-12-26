package wsauditstore

import "context"

// archiveScanSlots bounds the page attempts that read archives at the same
// time, store-wide, and so the archived lines, index scratch and decoded
// records they hold together.
const archiveScanSlots = 4

// archiveSlot is one page attempt's claim on a store slot. It is taken at the
// first archive open, so an attempt served by RAW, the live ring or cached
// metadata never waits, and kept until the attempt ends. A nil claim, for
// readers that are not page attempts, is unlimited.
//
// Slots cannot deadlock. An attempt waits for one without holding a lock, and
// takes no second one. A holder waits only on the writer, to publish learned
// coverage, and neither the writer (retention, eviction and the drain in Close
// included) nor any lock holder waits for a slot. Close ends the waiting scans
// before it waits for the running ones.
type archiveSlot struct {
	slots   chan struct{}
	waiting func() // test seam: every slot was taken
	held    bool
}

func (s *Store) newArchiveSlot() *archiveSlot {
	return &archiveSlot{slots: s.archiveSlots, waiting: s.opts.archiveSlotWaiting}
}

func (a *archiveSlot) acquire(ctx context.Context) error {
	if a == nil || a.held {
		return nil
	}
	select {
	case a.slots <- struct{}{}:
		a.held = true
		return ctx.Err()
	default:
	}
	if a.waiting != nil {
		a.waiting()
	}
	select {
	case a.slots <- struct{}{}:
		a.held = true
	case <-ctx.Done():
	}
	return ctx.Err()
}

func (a *archiveSlot) release() {
	if a.held {
		a.held = false
		<-a.slots
	}
}
