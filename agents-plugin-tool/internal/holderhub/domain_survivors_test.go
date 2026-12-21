package holderhub

import (
	"github.com/kang-sw/devenv/internal/wsholder"
	"testing"
)

func TestFullStopCountsDomainSurvivorOnce(t *testing.T) {
	legacy := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	h := New(Options{Legacy: legacy})
	defer h.Close()
	called := 0
	h.SetDomainSurvivors(func() []wsholder.StopFailure {
		called++
		_ = h.Snapshot() // Callback cannot run under the hub mutex.
		return []wsholder.StopFailure{{Info: wsholder.Info{ID: "ended"}, LockDomain: "unknown", Error: "domain emptiness is unknown"}}
	})
	result, release := h.StopAllFenced()
	if called != 1 || len(result.Remaining) != 1 || result.Remaining[0].LockDomain != "unknown" {
		t.Fatalf("calls=%d result=%+v", called, result)
	}
	if !h.stopping {
		t.Fatal("full-stop launch fence dropped")
	}
	release()
	if h.stopping {
		t.Fatal("partial stop did not reopen admission")
	}
}

// fullStopProbeEntries is the mixed census the opt-in filter must classify:
// exactly one positively marked durable remote-unverified entry, plus
// unmarked, malformed-marker and non-probe-shaped failures that must all
// stay fail-closed.
func fullStopProbeEntries() []wsholder.StopFailure {
	marked := func(id, domain, profile, cleanup string) wsholder.StopFailure {
		return wsholder.StopFailure{
			Info:                     wsholder.Info{ID: id},
			LockDomain:               domain,
			LockProfile:              profile,
			RemoteCleanupState:       cleanup,
			RemoteUnverifiedTerminal: true,
			Error:                    "the locked job's containment domain is not proven empty",
		}
	}
	return []wsholder.StopFailure{
		marked("ended-remote", "dom-marked", "builder", ""),
		{Info: wsholder.Info{ID: "unmarked-remote"}, LockDomain: "dom-unmarked", LockProfile: "builder", Error: "not proven empty"},
		marked("marked-acked", "dom-acked", "builder", "acked"),
		marked("marked-garbage-cleanup", "dom-garbage", "builder", "bogus"),
		marked("marked-bad-profile", "dom-bad-profile", "bad profile!", ""),
		marked("marked-local-profile", "dom-local-profile", "local", ""),
		marked("marked-no-domain", "", "builder", ""),
		marked("marked-no-profile", "dom-no-profile", "", ""),
		{Info: wsholder.Info{ID: "live-attached", Attached: true}, Error: "the holder still runs after the stop"},
		{Info: wsholder.Info{ID: "local-domain"}, LockDomain: "dom-local", Error: "not proven empty"},
	}
}

func newDomainSurvivorHub(t *testing.T, entries func() []wsholder.StopFailure) *Hub {
	t.Helper()
	legacy := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	h := New(Options{Legacy: legacy})
	t.Cleanup(func() { h.Close() })
	h.SetDomainSurvivors(entries)
	return h
}

func remainingIDs(result wsholder.StopAllResult) map[string]bool {
	ids := map[string]bool{}
	for _, failure := range result.Remaining {
		ids[failure.ID] = true
	}
	return ids
}

// TestFullStopIgnoreUnverifiedRemoteFiltersOnlyMarkedProbeEntries pins the
// opt-in: only the positively marked probe entry is filtered, while live,
// local, unknown, orphan-shaped and malformed-marker failures remain.
func TestFullStopIgnoreUnverifiedRemoteFiltersOnlyMarkedProbeEntries(t *testing.T) {
	h := newDomainSurvivorHub(t, fullStopProbeEntries)
	result, release := h.StopAllFencedIgnoreUnverifiedRemote()
	if !h.stopping {
		t.Fatal("opt-in full-stop launch fence dropped")
	}
	wantKept := []string{"unmarked-remote", "marked-acked", "marked-garbage-cleanup", "marked-bad-profile", "marked-local-profile", "marked-no-domain", "marked-no-profile", "live-attached", "local-domain"}
	got := remainingIDs(result)
	if len(result.Remaining) != len(wantKept) {
		t.Fatalf("remaining=%+v, want %d kept failures", result.Remaining, len(wantKept))
	}
	for _, id := range wantKept {
		if !got[id] {
			t.Fatalf("remaining missing kept failure %q: %+v", id, result.Remaining)
		}
	}
	if got["ended-remote"] {
		t.Fatalf("marked probe entry was not filtered: %+v", result.Remaining)
	}
	release()
	if h.stopping {
		t.Fatal("partial opt-in stop did not reopen admission")
	}
}

// TestFullStopIgnoreUnverifiedRemoteEmptiesMarkedOnlyRemaining pins that a
// census of only marked entries filters to an empty Remaining, so the hub
// proceeds past the early Remaining return toward generation shutdown
// instead of reporting a partial stop.
func TestFullStopIgnoreUnverifiedRemoteEmptiesMarkedOnlyRemaining(t *testing.T) {
	h := newDomainSurvivorHub(t, func() []wsholder.StopFailure {
		return []wsholder.StopFailure{fullStopProbeEntries()[0]}
	})
	result, release := h.StopAllFencedIgnoreUnverifiedRemote()
	defer release()
	if len(result.Remaining) != 0 {
		t.Fatalf("remaining=%+v, want marked-only census filtered empty", result.Remaining)
	}
}

// TestFullStopDefaultKeepsMarkedProbeEntries pins the fail-closed default:
// the same marked entry blocks a plain StopAllFenced.
func TestFullStopDefaultKeepsMarkedProbeEntries(t *testing.T) {
	h := newDomainSurvivorHub(t, fullStopProbeEntries)
	result, release := h.StopAllFenced()
	defer release()
	if got := remainingIDs(result); !got["ended-remote"] || len(result.Remaining) != 10 {
		t.Fatalf("default remaining=%+v, want all 10 probe entries kept", result.Remaining)
	}
}
