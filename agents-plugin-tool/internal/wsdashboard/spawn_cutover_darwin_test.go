package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCutoverDetachedDashboardRetainsStarterParent is the relay fallback
// variant: with the relay enabled and launchctl refusing the bootstrap, the
// dashboard starts directly as this starter's child, so the starter stays in
// its kernel parent chain for cutover. Exactly one child starts, the fallback
// is logged, the socket is gone, and only the refused job's own label is
// booted out. The fake launchctl on an isolated PATH never reaches launchd.
func TestCutoverDetachedDashboardRetainsStarterParent(t *testing.T) {
	r := newRelayFailureRig(t, 1)
	stubs := stubRelayHandoff(t, relayFailureNoProof(t))
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done, err := r.spawn(ctx, false)
	r.assertOneDirectChild(t, done, err, 1)
	job := r.readJob(t)
	r.assertOnlyOwnLabelBootedOut(t, job)
	assertSocketRetired(t, job)
	if _, signals := stubs.counts(); len(signals) != 0 {
		t.Fatalf("signals = %v", signals)
	}
}
