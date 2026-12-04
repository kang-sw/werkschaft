package wsagent

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func (r *Runner) managedSlotsRoot() string {
	if r == nil || strings.TrimSpace(r.opts.Dir) == "" {
		return ""
	}
	return filepath.Join(r.opts.Dir, "slots")
}

func (r *Runner) stampClosedNativeDiscarded(id string, at time.Time) (bool, error) {
	eligible := func() bool {
		s, ok := r.closedIndex[id]
		return r.convs[id] == nil && ok && s.state.ClosedAt != "" && !s.record().nativeDiscardedForClose()
	}
	r.mu.Lock()
	ok := eligible()
	r.mu.Unlock()
	if !ok {
		return false, nil
	}
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return false, err
	}
	defer unlock()
	r.mu.Lock()
	ok = eligible()
	r.mu.Unlock()
	if !ok {
		return false, nil
	}
	rec, ok := r.loadClosedRecord(id)
	if !ok {
		return false, errUnknown
	}
	rec.NativeDiscardedAt = at.UTC().Format(time.RFC3339)
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
		return false, err
	}
	r.mu.Lock()
	if current, still := r.closedIndex[id]; still && current.openGen == rec.OpenGen && current.state.ClosedAt == rec.ClosedAt {
		current.nativeDiscardedAt = rec.NativeDiscardedAt
		r.closedIndex[id] = current
		r.bumpClosedRevLocked(id)
		if _, resident := r.closed[id]; resident {
			r.closed[id] = rec
		}
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return true, nil
}
