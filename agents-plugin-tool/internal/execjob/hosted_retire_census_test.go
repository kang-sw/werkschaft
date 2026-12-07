package execjob

import (
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// Even if the census completes just after its lookup, an unknown-holder answer
// taken from an incomplete inventory cannot retire the orphan's identity.
func TestHostedRetirementKeepsIncompleteCensusIdentity(t *testing.T) {
	for _, raceComplete := range []bool{false, true} {
		t.Run(map[bool]string{false: "still-incomplete", true: "completes-after-lookup"}[raceComplete], func(t *testing.T) {
			fx := newHostedFixture(t, 0)
			defer fx.h.Close()
			fx.h.opts.Locks = &survivorProjection{empty: true}
			fx.h.lockOrphans = map[string]HostedJobRow{"unlisted": {ID: "exec_unowned", HolderID: "unlisted", LockDomain: "domain", LockLane: "build"}}
			fx.holders.incomplete = true
			if raceComplete {
				fx.holders.afterUnknownStop = func() {
					fx.holders.mu.Lock()
					fx.holders.incomplete = false
					fx.holders.mu.Unlock()
				}
			}
			err := fx.h.stopGone("unlisted")
			if !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) {
				t.Fatalf("incomplete-census retirement = %v; want retryable uncertainty", err)
			}
			if len(fx.h.lockOrphans) != 1 {
				t.Fatal("unproven holder absence discarded the domain identity")
			}
			fx.holders.mu.Lock()
			fx.holders.incomplete = false
			fx.holders.afterUnknownStop = nil
			fx.holders.mu.Unlock()
			if err = fx.h.stopGone("unlisted"); err != nil {
				t.Fatal(err)
			}
			if len(fx.h.lockOrphans) != 0 {
				t.Fatal("complete absence and empty domain did not retire identity")
			}
		})
	}
}
