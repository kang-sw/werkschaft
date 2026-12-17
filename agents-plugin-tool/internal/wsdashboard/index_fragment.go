package wsdashboard

import (
	"context"
	"errors"
	"fmt"
)

// fragmentRow fences a detail read across waits. Compare entry only by identity.
// A deferred replacement can retain the indexRow handle, while a registration
// notification can update the same entry without advancing Session.Rev.
type fragmentRow struct {
	entry                 *indexEntry
	sequence              uint64
	project, registeredAt string
	agent, hosted         bool
	hidden, unlisted      bool
	pending               bool
}

func (x *Index) fragmentRow(id string) fragmentRow {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.fragmentRowLocked(id)
}

func (x *Index) fragmentRowLocked(id string) fragmentRow {
	// Only this ID's listener sequence matters here. Reclaiming another
	// session advances registrationFloor without changing this row.
	row := fragmentRow{entry: x.sessions[id], sequence: x.registrations[id].sequence}
	if row.entry != nil {
		s := row.entry.session
		row.project, row.registeredAt = s.Project, s.RegisteredAt
		row.agent, row.hosted = s.Agent, s.Hosted
		row.hidden, row.unlisted = s.Hidden, s.Unlisted
		row.pending = row.entry.pendingHydration
	}
	return row
}

// A demand belongs to the index. Closing done publishes row and err to all
// waiters, including those that joined before the row lane was available.
type fragmentDemand struct {
	done   chan struct{}
	row    fragmentRow
	err    error
	failed bool // guarded by Index.mu, includes a joined background failure
}

// awaitFragment leaves absence (including archive lookup) to the page reader.
// Only a pending row enters admission. A replacement gets its own result even
// if the preceding generation failed while this caller was waiting.
func (x *Index) awaitFragment(ctx context.Context, id string) (fragmentRow, error) {
	var completed *fragmentDemand
	for {
		if err := ctx.Err(); err != nil {
			return x.fragmentRow(id), err
		}
		x.mu.Lock()
		row := x.fragmentRowLocked(id)
		if !row.pending {
			x.mu.Unlock()
			return row, nil
		}
		if completed != nil && completed.row == row && completed.err != nil {
			x.mu.Unlock()
			return row, completed.err
		}
		d, wake := x.admitFragmentLocked(id, row)
		x.mu.Unlock()
		if wake == nil {
			return row, context.Canceled
		}
		select {
		case <-ctx.Done():
			return row, ctx.Err()
		case <-x.flushC:
			return row, context.Canceled
		case <-x.hydrationStop:
			return row, context.Canceled
		case <-wake:
			completed = d // nil on a capacity wake
		}
	}
}

// Caller holds mu. Count producers before launch, separately from readSem,
// which is acquired inside the lane. Never reserve an ID while at capacity.
func (x *Index) admitFragmentLocked(id string, row fragmentRow) (*fragmentDemand, <-chan struct{}) {
	x.lanesMu.Lock()
	defer x.lanesMu.Unlock()
	if x.closing || x.closed {
		return nil, nil
	}
	select {
	case <-x.hydrationStop:
		return nil, nil
	default:
	}
	if d := x.fragmentDemands[id]; d != nil {
		return d, d.done
	}
	if len(x.fragmentDemands) >= maxConcurrentReads {
		if x.fragmentCapacity == nil {
			x.fragmentCapacity = make(chan struct{})
		}
		return nil, x.fragmentCapacity
	}
	if x.fragmentDemands == nil {
		x.fragmentDemands = make(map[string]*fragmentDemand)
	}
	d := &fragmentDemand{done: make(chan struct{}), row: row}
	x.fragmentDemands[id] = d
	x.inflight++
	go x.runFragmentDemand(id, d)
	return d, d.done
}

func (x *Index) runFragmentDemand(id string, d *fragmentDemand) {
	defer func() {
		if recover() != nil {
			d.err = errors.New("session hydration panicked")
		}
		x.mu.Lock()
		delete(x.fragmentDemands, id)
		close(d.done)
		if x.fragmentCapacity != nil {
			close(x.fragmentCapacity)
			x.fragmentCapacity = nil
		}
		x.lanesMu.Lock()
		x.inflight--
		if x.inflight == 0 {
			x.idle.Broadcast()
		}
		x.lanesMu.Unlock()
		x.mu.Unlock()
	}()
	d.err = x.withPendingLane(id, func() error {
		var previous uint64
		for attempt := 0; ; attempt++ {
			x.mu.Lock()
			row := x.fragmentRowLocked(id)
			seq := x.registrationSequenceLocked(id)
			failed := d.failed
			x.mu.Unlock()
			if row != d.row {
				return nil // waiters recheck completion or replacement
			}
			// An unrelated reclamation can fence a successful read of an
			// untouched registration. Allow one new sample in that case only.
			if failed || attempt > 1 || (attempt == 1 && seq == previous) {
				return fmt.Errorf("session %s hydration pending retry", id)
			}
			select {
			case <-x.flushC:
				return context.Canceled
			case <-x.hydrationStop:
				return context.Canceled
			default:
			}
			previous = seq
			x.readLaneForLocked(id, true, AllLiveStores, nil, nil, &d.row)
		}
	})
}

// Record a genuine lane error independently of the global floor. While the
// lane is held only a listener can replace this registration, and it always
// installs a new per-ID sequence. A later demand can retry normally.
func (x *Index) retryLaneRead(id string, seq uint64) {
	x.retryRegistration(id, seq)
	x.mu.Lock()
	defer x.mu.Unlock()
	if d := x.fragmentDemands[id]; d != nil {
		if (d.row.sequence == 0 || d.row.sequence == seq) && x.fragmentRowLocked(id) == d.row {
			d.failed = true
		}
	}
}
