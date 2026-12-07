package wslock

import "context"

// ReapIfDead performs G3 cleanup only for an OS-proven dead supervisor. Alive
// and Unknown holders retain their records and are never automatically fenced.
// Snapshot loads an unseen peer without converting uncertain identity to death.
func (l *Lock) ReapIfDead(ctx context.Context, id string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	l.peersMu.Lock()
	p := l.peers[id]
	l.peersMu.Unlock()
	if p == nil {
		if _, err := l.Snapshot(ctx); err != nil {
			return false, err
		}
		l.peersMu.Lock()
		p = l.peers[id]
		l.peersMu.Unlock()
	}
	if p == nil || p.domain.Probe() != Dead {
		return false, nil
	}
	// inspect rechecks liveness and shares the fence + Empty proof + G3 path
	// used by Acquire. If a record vanished, it is already absent.
	entries, err := l.list()
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.id == id {
			_, removed, err := l.inspect(ctx, e)
			return removed, classifyAccessDenied(err)
		}
	}
	return false, nil
}
