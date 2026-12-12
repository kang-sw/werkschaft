package wsagent

// execPresentationState coalesces presentation-only invalidations without
// retaining per-root projections or coupling them to the rail edge revision.
// All fields are guarded by r.mu. At most one dispatch goroutine is active.
type execPresentationState struct {
	changed func()
	dirty   bool
	running bool
}

// SetExecPresentationChanged binds the opaque execjobs observer. It is safe
// to replace or clear during use. Callbacks run outside runner locks and must
// return promptly. Close joins any dispatch already admitted under r.mu.
func (r *Runner) SetExecPresentationChanged(changed func()) {
	r.mu.Lock()
	r.execPresentation.changed = changed
	r.execPresentationChangedLocked()
	r.mu.Unlock()
}

// Mutations may hold runner locks. Queue only; never call the observer here.
func (r *Runner) execPresentationChangedLocked() {
	s := &r.execPresentation
	if r.closing || s.changed == nil {
		return
	}
	s.dirty = true
	if s.running {
		return
	}
	s.running = true
	r.wg.Add(1)
	go r.dispatchExecPresentation()
}

func (r *Runner) dispatchExecPresentation() {
	defer r.wg.Done()
	for {
		r.mu.Lock()
		s := &r.execPresentation
		if r.closing || !s.dirty || s.changed == nil {
			s.running, s.dirty = false, false
			r.mu.Unlock()
			return
		}
		changed := s.changed
		s.dirty = false
		r.mu.Unlock()
		changed()
	}
}
