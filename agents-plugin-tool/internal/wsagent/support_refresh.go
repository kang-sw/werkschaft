package wsagent

import (
	"context"
)

type choiceRefresh struct {
	done   chan struct{}
	dirty  bool
	forced bool
}

// RefreshChoices invalidates and warms one harness after an explicit account or
// binary change. Callers run it in the background and publish their existing
// account-change event when it returns. Concurrent refreshes share the listing;
// a change arriving during that listing schedules one follow-up with fresh state.
func (s *Support) RefreshChoices(harness string) {
	_ = s.refreshChoices(context.Background(), harness, false)
}

func (s *Support) refreshChoices(ctx context.Context, harness string, forced bool) error {
	if s == nil || s.opts.Runner == nil {
		return nil
	}
	if harness != "" && s.harnessDisabled(harness) {
		return nil
	}
	if harness == "" && !forced {
		for name := range s.opts.Runner.opts.Backends {
			if s.harnessDisabled(name) {
				continue
			}
			if err := s.refreshChoices(ctx, name, forced); err != nil {
				return err
			}
		}
		return nil
	}
	s.refreshMu.Lock()
	active := s.refresh[harness]
	if active != nil {
		if !forced || !active.forced {
			active.dirty = true
		}
		active.forced = active.forced || forced
	} else {
		if s.refresh == nil {
			s.refresh = map[string]*choiceRefresh{}
		}
		active = &choiceRefresh{done: make(chan struct{}), forced: forced}
		s.refresh[harness] = active
		go func() {
			for {
				s.refreshMu.Lock()
				force := active.forced
				s.refreshMu.Unlock()
				if harness == "" {
					for name := range s.opts.Runner.opts.Backends {
						if s.harnessDisabled(name) {
							continue
						}
						_ = s.refreshChoices(context.Background(), name, force)
					}
				} else {
					s.refreshHarnessChoices(harness, force)
				}
				s.refreshMu.Lock()
				if active.dirty {
					active.dirty = false
					s.refreshMu.Unlock()
					continue
				}
				delete(s.refresh, harness)
				close(active.done)
				s.refreshMu.Unlock()
				return
			}
		}()
	}
	s.refreshMu.Unlock()
	select {
	case <-active.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Support) refreshHarnessChoices(harness string, forced bool) {
	reg, ok := s.opts.Runner.opts.Backends[harness]
	if !ok || s.harnessDisabled(harness) {
		return
	}
	s.InvalidateChoices(harness)
	s.choicesMu.Lock()
	if s.warming == nil {
		s.warming = map[string]bool{}
	}
	s.warming[harness] = true
	s.choicesMu.Unlock()
	defer func() {
		s.choicesMu.Lock()
		delete(s.warming, harness)
		s.choicesMu.Unlock()
	}()
	available, _ := s.opts.Runner.supportBackendAvailability(harness, reg.Backend)
	cl, lists := reg.Backend.(ChoiceLister)
	if !available || !lists {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), choicesTimeout)
	defer cancel()
	if forced {
		ctx = withBypassCodexDiskCache(ctx)
	}
	s.harnessChoices(ctx, harness, reg.Backend, cl, true)
}
