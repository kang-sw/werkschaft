package wsagent

import (
	"context"
	"time"
)

type supportChoiceFlight struct {
	done       chan struct{}
	cancel     context.CancelFunc
	slot       choiceCacheContext
	generation uint64
	revision   uint64
}

// InvalidateChoices expires memory state and cancels pending listings without
// waiting for their processes to exit. A superseded flight cannot publish.
func (s *Support) InvalidateChoices(harness string) {
	if s == nil {
		return
	}
	s.choicesMu.Lock()
	if s.choiceRev == nil {
		s.choiceRev = map[string]uint64{}
	}
	invalidate := func(name string) {
		s.choiceRev[name]++
		delete(s.cache, name)
		if flight := s.listings[name]; flight != nil {
			flight.cancel()
			delete(s.listings, name)
		}
		if s.opts.Runner != nil {
			s.clearHarnessReports(s.opts.Runner.opts.Backends[name].Backend)
		}
	}
	if harness == "" {
		names := map[string]bool{}
		for name := range s.cache {
			names[name] = true
		}
		for name := range s.listings {
			names[name] = true
		}
		if s.opts.Runner != nil {
			for name := range s.opts.Runner.opts.Backends {
				names[name] = true
			}
		}
		for name := range names {
			invalidate(name)
		}
	} else {
		invalidate(harness)
	}
	s.choicesMu.Unlock()
	s.pickerMu.Lock()
	if harness == "" {
		clear(s.pickerCache)
	} else {
		delete(s.pickerCache, harness)
	}
	s.pickerMu.Unlock()
}

// These helpers clear only in-memory reports and cancel probe contexts; they
// never wait for subprocess teardown or read account files.
func (s *Support) clearHarnessReports(backend Backend) {
	switch b := backend.(type) {
	case AgyBackend:
		clearAgyChoicesForHome(b.choicesSlotHome())
	case CodexBackend:
		clearCodexSessionChoices(b.resolvedCodexHome())
	case PiRPCBackend:
		ClearPiRPCChoices(b.resolvedPiHome())
		if catalog := b.openRouterCatalog(); catalog != nil {
			catalog.invalidate()
		}
	case WerkBackend:
		if b.modelsURL == "" && b.httpClient == nil {
			sharedOpenRouterCatalog.invalidate()
		}
	}
}

// harnessChoices coalesces one listing per harness and current account state.
// Background warmers may join a flight; selector readers return pending instead
// of waiting behind another request's process.
func (s *Support) harnessChoices(ctx context.Context, harness string, backend Backend, cl ChoiceLister, warm bool) (cachedChoices, bool) {
	for {
		s.choicesMu.Lock()
		generation := binaryGeneration.Load()
		if s.binarySeen != generation {
			clear(s.cache)
			s.binarySeen = generation
		}
		if !warm && s.warming[harness] {
			s.choicesMu.Unlock()
			return cachedChoices{}, false
		}
		slot := s.choiceContext(harness, backend)
		revision := s.choiceRev[harness]
		if reported, ok := cl.(sessionChoiceLister); ok {
			if models, efforts := reported.sessionChoices(); len(models) > 0 {
				s.choicesMu.Unlock()
				return cachedChoices{models: models, efforts: efforts}, true
			}
		}
		if c, ok := s.cache[harness]; ok && c.slotContext == slot && c.revision == revision && c.fresh(s.opts.Now()) {
			s.choicesMu.Unlock()
			return c, true
		}
		if flight := s.listings[harness]; flight != nil {
			if flight.slot == slot && flight.generation == generation && flight.revision == revision {
				s.choicesMu.Unlock()
				if !warm {
					return cachedChoices{}, false
				}
				select {
				case <-flight.done:
					continue
				case <-ctx.Done():
					return cachedChoices{}, false
				}
			}
			flight.cancel()
			delete(s.listings, harness)
		}
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), choicesTimeout)
		flight := &supportChoiceFlight{
			done: make(chan struct{}), cancel: cancel,
			slot: slot, generation: generation, revision: revision,
		}
		if s.listings == nil {
			s.listings = map[string]*supportChoiceFlight{}
		}
		s.listings[harness] = flight
		s.choicesMu.Unlock()

		var models []ModelChoice
		var efforts []string
		var observed time.Time
		var err error
		if source, ok := cl.(observedChoiceLister); ok {
			models, efforts, observed, err = source.choicesObserved(lctx, s.opts.Now)
		} else {
			models, efforts, err = cl.Choices(lctx)
		}
		cancel()
		entry := cachedChoices{
			slotContext: slot, binaryGeneration: generation, revision: revision,
			at: s.opts.Now(), models: models, efforts: efforts,
		}
		if !observed.IsZero() {
			entry.at = observed
		}
		if err != nil {
			entry.err = err.Error()
		}
		s.choicesMu.Lock()
		current := s.listings[harness] == flight
		valid := current && s.choiceRev[harness] == revision &&
			binaryGeneration.Load() == generation && s.choiceContext(harness, backend) == slot
		if current {
			delete(s.listings, harness)
		}
		if valid {
			s.cache[harness] = entry
		}
		close(flight.done)
		s.choicesMu.Unlock()
		return entry, valid
	}
}

// waitPickerListing joins exactly the flight used by nonblocking picker readers.
// It is used only after explicit Brain admission reports a capability miss, with
// no lifecycle, conversation or configuration lock held.
func (s *Support) waitPickerListing(ctx context.Context, harness string, lister ChoiceLister) {
	_, _, done := s.pickerListingFlight(harness, lister)
	if done == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, choicesTimeout)
	defer cancel()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// waitCompanionHarnessChoices keeps explicit requests cancellable even when
// they own the existing synchronous listing. The underlying flight retains its
// usual detached timeout and remains shared with ordinary selector callers.
func (s *Support) waitCompanionHarnessChoices(ctx context.Context, harness string, backend Backend, lister ChoiceLister) {
	ctx, cancel := context.WithTimeout(ctx, choicesTimeout)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.harnessChoices(ctx, harness, backend, lister, true)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
