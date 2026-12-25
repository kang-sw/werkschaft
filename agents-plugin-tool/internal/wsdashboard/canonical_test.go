package wsdashboard

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestCanonicalHolderRestoreDeferDecision(t *testing.T) {
	failure := errors.New("probe failed")
	for _, tc := range []struct {
		name, current, own           string
		free                         bool
		probeErr                     error
		restore, deferLaunch, probed bool
	}{
		{name: "same", current: "own", own: "own"},
		{name: "different with starter", current: "other", own: "own", deferLaunch: true, probed: true},
		{name: "different without starter", current: "other", own: "own", free: true, restore: true, probed: true},
		{name: "missing with starter", own: "own", deferLaunch: true, probed: true},
		{name: "missing without starter", own: "own", free: true, restore: true, probed: true},
		{name: "probe error", current: "other", own: "own", probeErr: failure, deferLaunch: true, probed: true},
		{name: "probe error on missing", own: "own", probeErr: failure, deferLaunch: true, probed: true},
		// An uncaptured own hash never counts as already published.
		{name: "empty own and current", deferLaunch: true, probed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := false
			restore, deferred, err := holderLaunchDecision(tc.current, tc.own, func() (bool, error) { probed = true; return tc.free, tc.probeErr })
			if restore != tc.restore || deferred != tc.deferLaunch || probed != tc.probed || !errors.Is(err, tc.probeErr) {
				t.Fatalf("got %v %v %v %v", restore, deferred, probed, err)
			}
		})
	}
}

func TestCanonicalCacheGCKeepsPublisherAndAsides(t *testing.T) {
	dir := t.TempDir()
	names := []string{"ws-mcp-dashboard.exe", "ws-mcp-dashboard.publish.lock", "ws-mcp-dashboard.exe.ws-mcp-dashboard.123.tmp.old"}
	for _, name := range names {
		gcFile(t, filepath.Join(dir, stagedBinDir, name), "keep", gcDays(90))
	}
	gcFile(t, filepath.Join(dir, stagedBinDir, "ws-mcp-dashboard-0123456789abcdef.exe"), "old", gcDays(90))
	if n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil); err != nil || n != 1 {
		t.Fatalf("prune=%d, %v", n, err)
	}
	for _, name := range names {
		if !gcPresent(filepath.Join(dir, stagedBinDir, name)) {
			t.Fatalf("removed %s", name)
		}
	}
}
