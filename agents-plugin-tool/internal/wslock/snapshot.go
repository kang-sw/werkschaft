package wslock

import (
	"context"
	"os"
	"path/filepath"
)

// Attempt is display metadata for one active protocol record.
type Attempt struct {
	ID        string
	Ticket    uint64
	Phase     string
	Identity  Identity
	Liveness  Liveness
	Suspected bool
	Position  int
}
type Snapshot struct {
	Dir      string
	Boot     string
	Attempts []Attempt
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
	result := Snapshot{Dir: l.dir, Boot: l.boot, Attempts: []Attempt{}}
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
			attempt.Identity = p.identity
			attempt.Liveness = p.domain.Probe()
			if attempt.Liveness == Alive {
				l.io.stats.Add(1)
				info, statErr := os.Stat(filepath.Join(l.dir, e.name))
				if os.IsNotExist(statErr) {
					continue
				}
				if statErr == nil {
					p.suspicionMu.Lock()
					attempt.Suspected = p.suspicion.sample(l.options.Now(), info.ModTime().UnixNano(), l.options.SuspectAfter)
					p.suspicionMu.Unlock()
				} else {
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
