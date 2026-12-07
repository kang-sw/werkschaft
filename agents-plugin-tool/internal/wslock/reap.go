package wslock

import (
	"context"
	"os"
)

// ReapIfDead performs G3 cleanup only for an OS-proven dead supervisor. Alive
// and Unknown holders retain their records and are never automatically fenced.
// A successful enumeration retires missing cached handles regardless of probe.
func (l *Lock) ReapIfDead(ctx context.Context, id string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	entries, err := l.list()
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.id != id {
			continue
		}
		p, err := l.loadPeer(e)
		if os.IsNotExist(err) {
			l.discardPeer(id)
			return false, nil
		}
		if err != nil {
			// As with Snapshot, an unreadable identity remains Unknown.
			// A failed open or decode never proves that it is dead.
			return false, nil
		}
		if p.domain.Probe() != Dead {
			return false, nil
		}
		// inspect rechecks liveness and shares Acquire's fence + Empty proof.
		_, removed, err := l.inspect(ctx, e)
		if removed && err == nil {
			l.discardPeer(id)
		}
		return removed, classifyAccessDenied(err)
	}
	l.discardPeer(id)
	return false, nil
}
