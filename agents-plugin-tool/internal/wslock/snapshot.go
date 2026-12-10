package wslock

import (
	"context"
	"os"
	"path/filepath"
)

// Attempt is display metadata for one active protocol record.
type Attempt struct {
	Tier      string     `json:"tier,omitempty"`
	Workspace *Workspace `json:",omitempty"`
	ID        string
	Ticket    uint64
	Phase     string
	Identity  Identity
	Liveness  Liveness
	Suspected bool
	Position  int
	Capacity  int
	Slot      int
	Slots     []int
	Exclusive bool
	Priority  string
}
type Snapshot struct {
	Dir      string
	Boot     string
	Attempts []Attempt
	Capacity int
}

// Snapshot returns protocol order without fencing, killing, or reaping attempts.
// list's existing foreign-boot/done GC still applies. Known peer records are
// cached: unchanged snapshots perform no file opens or reads. Alive peers use
// mtime stats to sample suspicion; OS probes retain their platform semantics.
//
// A vanished record is skipped. Unreadable/malformed peer records and domain
// open failures are displayed as Unknown with a zero identity: inspection is
// display-only, so it is safe to retain uncertainty without trusting that JSON.
// Directory/protocol-name errors still fail the snapshot.
func (l *Lock) Snapshot(ctx context.Context) (Snapshot, error) {
	result := Snapshot{Dir: l.dir, Boot: l.boot, Attempts: []Attempt{}, Capacity: 1}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	entries, err := l.list()
	if err != nil {
		return result, err
	}
	position := 0
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		attempt := Attempt{ID: e.id, Ticket: e.ticket, Phase: e.phase, Liveness: Unknown}
		p, err := l.loadPeer(e)
		if os.IsNotExist(err) {
			continue
		}
		if err == nil {
			attempt.Tier = p.metadata().Tier
			attempt.Workspace = p.workspaceIdentity()
			meta := p.metadata()
			attempt.Capacity, attempt.Slot, attempt.Slots = meta.Capacity, meta.Slot, append([]int(nil), meta.Slots...)
			attempt.Exclusive, attempt.Priority = meta.Exclusive, meta.Priority
			if attempt.Capacity < 1 {
				attempt.Capacity = 1
			}
			if attempt.Priority == "" {
				attempt.Priority = PriorityNormal
			}
			if attempt.Capacity > result.Capacity {
				result.Capacity = attempt.Capacity
			}
			attempt.Identity = p.identity
			attempt.Liveness = p.domain.Probe()
			if attempt.Liveness == Alive {
				l.io.stats.Add(1)
				info, statErr := statFile(filepath.Join(l.dir, e.name))
				// ENOENT after a loaded record is a generation rename. Preserve
				// the cached peer and its concrete or conservatively unknown slots.
				if statErr == nil {
					p.suspicionMu.Lock()
					attempt.Suspected = p.suspicion.sample(l.options.Now(), info.ModTime().UnixNano(), l.options.SuspectAfter)
					p.suspicionMu.Unlock()
				} else if !os.IsNotExist(statErr) {
					attempt.Liveness = Unknown
				}
			}
		}
		if e.phase == "waiting" {
			position++
			attempt.Position = position
		}
		result.Attempts = append(result.Attempts, attempt)
	}
	return result, nil
}
