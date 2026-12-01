package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

// pricingCatalog reads the active immutable RAM snapshot; it never refreshes.
func (s *planUsageStore) pricingCatalog() wspricing.Catalog {
	if s != nil && s.pricing != nil {
		return s.pricing.Catalog()
	}
	return wspricing.Builtin()
}

// startPricing runs only during daemon initialization, before publication.
// The one startup cache read uses the already held metadata handle. Joining
// probes on shutdown keeps its HTTP request and WAL write inside store life.
func (s *planUsageStore) startPricing() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.pricing != nil {
		return
	}
	opts := wspricingcache.Options{}
	if s.meta != nil {
		opts.Store = s.meta
	}
	s.pricing = wspricingcache.New(s.lifetimeCtx, opts)
	s.probes.Add(1)
	go func() {
		defer s.probes.Done()
		s.pricing.Run(s.lifetimeCtx)
	}()
}
