package wsagent

import (
	"context"
)

type choiceRefresh struct {
	done  chan struct{}
	dirty bool
}

// RefreshChoices invalidates and warms one harness after an explicit account or
// binary change. Callers run it in the background and publish their existing
// account-change event when it returns. Concurrent refreshes share the listing;
// a change arriving during that listing schedules one follow-up with fresh state.
func (s *Support) RefreshChoices(harness string) {
	if s == nil || s.opts.Runner == nil {
		return
	}
	if harness == "" {
		for name := range s.opts.Runner.opts.Backends {
			s.RefreshChoices(name)
		}
		return
	}
	s.refreshMu.Lock()
	if active := s.refresh[harness]; active != nil {
		active.dirty = true
		s.refreshMu.Unlock()
		<-active.done
		return
	}
	if s.refresh == nil {
		s.refresh = map[string]*choiceRefresh{}
	}
	active := &choiceRefresh{done: make(chan struct{})}
	s.refresh[harness] = active
	s.refreshMu.Unlock()
	for {
		s.refreshHarnessChoices(harness)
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
}

func (s *Support) refreshHarnessChoices(harness string) {
	reg, ok := s.opts.Runner.opts.Backends[harness]
	if !ok {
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
	s.harnessChoices(ctx, harness, reg.Backend, cl, true)
}
