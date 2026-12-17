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
// the dedicated completion channel on shutdown keeps its HTTP request and WAL write inside store life.
func (s *planUsageStore) startPricing(options ...wspricingcache.Options) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.pricing != nil {
		return
	}
	// Production enables both background catalogs; injected options are taken
	// explicitly as given so fixtures control their dependencies.
	opts := wspricingcache.Options{EnableOpenRouter: true}
	if len(options) > 0 {
		opts = options[0]
	}
	if opts.Store == nil && s.meta != nil {
		opts.Store = s.meta
	}
	s.pricing = wspricingcache.New(s.lifetimeCtx, opts)
	s.pricingDone = make(chan struct{})
	go func() {
		defer close(s.pricingDone)
		s.pricing.Run(s.lifetimeCtx)
	}()
}
