package wsagent

import (
	"context"
	"sort"
	"sync"
)

type choiceRefresh struct {
	done     chan struct{}
	dirty    bool
	forced   bool
	catalogs bool
}

// RefreshChoices invalidates and warms one harness after an explicit account or
// binary change. Callers run it in the background and publish their existing
// account-change event when it returns. Concurrent refreshes share the listing;
// a change arriving during that listing schedules one follow-up with fresh state.
func (s *Support) RefreshChoices(harness string) {
	_ = s.refreshChoices(context.Background(), harness, false)
}

func (s *Support) refreshChoices(ctx context.Context, harness string, forced bool) error {
	return s.refreshChoicesInternal(ctx, harness, forced, forced)
}

// refreshChoicesNested joins a fan-out child refresh without invalidating the
// shared public catalogs again; the outer operation already did that once.
func (s *Support) refreshChoicesNested(ctx context.Context, harness string, forced bool) error {
	return s.refreshChoicesInternal(ctx, harness, forced, false)
}

func (s *Support) refreshChoicesInternal(ctx context.Context, harness string, forced, invalidateCatalogs bool) error {
	if s == nil || s.opts.Runner == nil {
		return nil
	}
	if harness != "" && s.harnessDisabled(harness) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.refreshMu.Lock()
	active := s.refresh[harness]
	if active != nil {
		if !forced || !active.forced {
			active.dirty = true
		}
		active.forced = active.forced || forced
		active.catalogs = active.catalogs || invalidateCatalogs
	} else {
		if s.refresh == nil {
			s.refresh = map[string]*choiceRefresh{}
		}
		active = &choiceRefresh{done: make(chan struct{}), forced: forced, catalogs: invalidateCatalogs}
		s.refresh[harness] = active
		go func() {
			for {
				s.refreshMu.Lock()
				force := active.forced
				catalogs := active.catalogs
				s.refreshMu.Unlock()
				if force && catalogs {
					s.invalidateChoiceCatalogs(harness)
				}
				if harness == "" {
					s.refreshAllHarnesses(force)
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

// invalidateChoiceCatalogs expires each distinct public catalog once for an
// explicit manual refresh, before any harness fan-out starts. Unforced
// account-change invalidations leave the public catalog untouched. Disabled
// harnesses are skipped, but an enabled Werk registration still expires the
// shared public catalog when Pi is disabled.
func (s *Support) invalidateChoiceCatalogs(harness string) {
	if harness != "" && s.harnessDisabled(harness) {
		return
	}
	seen := map[*openRouterCatalog]bool{}
	invalidate := func(backend Backend) {
		var catalog *openRouterCatalog
		switch b := backend.(type) {
		case PiRPCBackend:
			catalog = b.openRouterCatalog()
		case WerkBackend:
			if b.modelsURL == "" && b.httpClient == nil {
				catalog = &sharedOpenRouterCatalog
			}
		}
		if catalog != nil && !seen[catalog] {
			seen[catalog] = true
			catalog.invalidate()
		}
	}
	if harness == "" {
		for name, reg := range s.opts.Runner.opts.Backends {
			if s.harnessDisabled(name) {
				continue
			}
			invalidate(reg.Backend)
		}
		return
	}
	if reg, ok := s.opts.Runner.opts.Backends[harness]; ok {
		invalidate(reg.Backend)
	}
}

// refreshAllHarnesses starts every enabled harness independently and waits for
// them so one slow probe never delays another harness's refresh progress.
func (s *Support) refreshAllHarnesses(forced bool) {
	names := make([]string, 0, len(s.opts.Runner.opts.Backends))
	for name := range s.opts.Runner.opts.Backends {
		if s.harnessDisabled(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			_ = s.refreshChoicesNested(context.Background(), name, forced)
		}(name)
	}
	wg.Wait()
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
