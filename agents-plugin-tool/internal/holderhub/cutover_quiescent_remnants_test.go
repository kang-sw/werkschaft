package holderhub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Permanent cutover-quarantine fixtures (261223) for holder remnants.
//
// Safety boundary: every record written here is malformed JSON, so
// core.Discover classifies it unsupported BEFORE any PID/socket probe
// (discovery.go only attaches/probes when record validation succeeds).
// The dead-pending class is exercised separately in
// TestCutoverQuarantineRemnantsDeadPending through the per-call
// cutoverDiscoverFunc seam with synthetic Discovered rows only.

func cqWriteHolderBytes(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func cqRemnantPaths(remnants []CutoverHolderRemnant) []string {
	out := make([]string, len(remnants))
	for i, r := range remnants {
		out[i] = r.Path
	}
	return out
}

// Corrupt records in both roots (live core, legacy shard) plan as movable
// remnants, sorted by path, with root/kind/reason recorded — and planning
// itself is read-only (bytes untouched, inert lock files ignored).
func TestCutoverQuarantineRemnantsCorruptBothRootsReadOnly(t *testing.T) {
	state := t.TempDir()
	liveCore := filepath.Join(state, "live", "holders-go", "aaa-corrupt.json")
	legacyShard := filepath.Join(state, "holders-go", "shards", "bbb-corrupt.json")
	cqWriteHolderBytes(t, liveCore, []byte("{broken-live"))
	cqWriteHolderBytes(t, legacyShard, []byte("{}"))
	cqWriteHolderBytes(t, filepath.Join(state, "live", "holders-go", "core-x.owner.lock"), nil)

	remnants, err := PlanCutoverHolderRemnants(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	paths := cqRemnantPaths(remnants)
	want := []string{liveCore, legacyShard}
	sort.Strings(want)
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("remnant paths = %v, want sorted %v", paths, want)
	}
	byPath := map[string]CutoverHolderRemnant{}
	for _, r := range remnants {
		byPath[r.Path] = r
		if r.Reason != CutoverRemnantCorrupt {
			t.Fatalf("remnant %+v reason = %q, want corrupt", r, r.Reason)
		}
	}
	if r := byPath[liveCore]; r.Root != "live" || r.Kind != "core" {
		t.Fatalf("live remnant = %+v, want live/core", r)
	}
	if r := byPath[legacyShard]; r.Root != "legacy" || r.Kind != "shard" {
		t.Fatalf("legacy remnant = %+v, want legacy/shard", r)
	}
	for path, wantBytes := range map[string]string{liveCore: "{broken-live", legacyShard: "{}"} {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != wantBytes {
			t.Fatalf("planning mutated %s: %q err=%v", path, raw, err)
		}
	}
}

// Empty namespaces plan nothing; rerunning a corrupt plan after the files
// are removed (simulating a completed quarantine move) converges to empty.
func TestCutoverQuarantineRemnantsEmptyAndConverges(t *testing.T) {
	state := t.TempDir()
	remnants, err := PlanCutoverHolderRemnants(context.Background(), state)
	if err != nil || len(remnants) != 0 {
		t.Fatalf("empty namespaces = %v err=%v, want no-op", remnants, err)
	}
	p := filepath.Join(state, "holders-go", "gone.json")
	cqWriteHolderBytes(t, p, []byte("{broken"))
	if remnants, err := PlanCutoverHolderRemnants(context.Background(), state); err != nil || len(remnants) != 1 {
		t.Fatalf("one corrupt remnant = %v err=%v, want 1", remnants, err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	remnants, err = PlanCutoverHolderRemnants(context.Background(), state)
	if err != nil || len(remnants) != 0 {
		t.Fatalf("after move plan = %v err=%v, want converged empty (restart idempotence)", remnants, err)
	}
}

// Cancellation and bad arguments fail closed with no remnants and leave
// the corrupt evidence untouched.
func TestCutoverQuarantineRemnantsCancelledAndArguments(t *testing.T) {
	state := t.TempDir()
	p := filepath.Join(state, "holders-go", "x.json")
	cqWriteHolderBytes(t, p, []byte("{broken"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	remnants, err := PlanCutoverHolderRemnants(ctx, state)
	if !errors.Is(err, context.Canceled) || len(remnants) != 0 {
		t.Fatalf("canceled plan = %v err=%v, want canceled/no remnants", remnants, err)
	}
	if _, err := PlanCutoverHolderRemnants(context.Background(), ""); err == nil {
		t.Fatal("empty dir accepted")
	}
	if raw, err := os.ReadFile(p); err != nil || string(raw) != "{broken" {
		t.Fatalf("record after canceled plan = %q err=%v, want untouched", raw, err)
	}
}

// A symlinked record entry is unsafe: the whole plan refuses, returns no
// remnants, and the link target is never read as a holder record.
func TestCutoverQuarantineRemnantsSymlinkEntryRefuses(t *testing.T) {
	state := t.TempDir()
	target := filepath.Join(state, "target.json")
	cqWriteHolderBytes(t, target, []byte("{broken-target"))
	linkDir := filepath.Join(state, "holders-go")
	if err := os.MkdirAll(linkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	holderPreflightSymlink(t, target, filepath.Join(linkDir, "linked.json"))
	remnants, err := PlanCutoverHolderRemnants(context.Background(), state)
	if err == nil || len(remnants) != 0 {
		t.Fatalf("symlinked namespace plan = %v err=%v, want refusal/no remnants", remnants, err)
	}
	if raw, rerr := os.ReadFile(target); rerr != nil || string(raw) != "{broken-target" {
		t.Fatalf("link target = %q err=%v, want untouched", raw, rerr)
	}
}

// TestCutoverQuarantineRemnantsDeadPending exercises the dead-pending
// class through the per-call discovery seam only: every Discovered row
// below is synthetic canned data returned by the injected fake, so no
// real core.Discover runs, no PID or socket is ever probed (not even a
// made-up one), and writeCutoverStopDeadRecord — which would publish a
// validated record for a real Discover PID query — is deliberately not
// used. Live (authenticated) and indeterminate (validated but neither
// authenticated nor proven dead) rows must refuse the whole plan and
// never be reported as movable remnants.
func TestCutoverQuarantineRemnantsDeadPending(t *testing.T) {
	fakeFor := func(state string, rows map[string][]core.Discovered, calls *int) cutoverDiscoverFunc {
		return func(_ context.Context, opts core.DiscoveryOptions) ([]core.Discovered, error) {
			*calls++
			root := "legacy"
			if rel, err := filepath.Rel(state, opts.CacheDir); err == nil && rel == "live" {
				root = "live"
			}
			got, ok := rows[root+"/"+opts.Kind]
			if !ok {
				return nil, fmt.Errorf("synthetic discover: unexpected namespace %s/%s (cacheDir %q)", root, opts.Kind, opts.CacheDir)
			}
			return got, nil
		}
	}

	t.Run("dead pending movable in both roots alongside corrupt", func(t *testing.T) {
		state := t.TempDir()
		liveCore := filepath.Join(state, "live", "holders-go", "dead-core.json")
		legacyShard := filepath.Join(state, "holders-go", "shards", "dead-shard.json")
		legacyCorrupt := filepath.Join(state, "holders-go", "corrupt-core.json")
		cqWriteHolderBytes(t, liveCore, []byte("synthetic-dead-core-bytes"))
		cqWriteHolderBytes(t, legacyShard, []byte("synthetic-dead-shard-bytes"))
		cqWriteHolderBytes(t, legacyCorrupt, []byte("synthetic-corrupt-bytes"))

		calls := 0
		fake := fakeFor(state, map[string][]core.Discovered{
			"live/core": {
				{Name: "dead-core.json", Supported: true, Dead: true},
			},
			"legacy/shard": {
				{Name: "dead-shard.json", Supported: true, Dead: true},
			},
			"legacy/core": {
				{Name: "corrupt-core.json", Supported: false},
			},
		}, &calls)

		remnants, err := planCutoverHolderRemnants(context.Background(), state, fake)
		if err != nil {
			t.Fatal(err)
		}
		if calls != 3 {
			t.Fatalf("synthetic discover calls = %d, want 3 (only non-empty namespaces)", calls)
		}
		want := []string{liveCore, legacyCorrupt, legacyShard}
		sort.Strings(want)
		if got := cqRemnantPaths(remnants); !reflect.DeepEqual(got, want) {
			t.Fatalf("remnant paths = %v, want sorted %v", got, want)
		}
		byPath := map[string]CutoverHolderRemnant{}
		for _, r := range remnants {
			byPath[r.Path] = r
		}
		if r := byPath[liveCore]; r.Root != "live" || r.Kind != "core" || r.Reason != CutoverRemnantDeadPending {
			t.Fatalf("live dead remnant = %+v, want live/core dead-pending", r)
		}
		if r := byPath[legacyShard]; r.Root != "legacy" || r.Kind != "shard" || r.Reason != CutoverRemnantDeadPending {
			t.Fatalf("legacy dead remnant = %+v, want legacy/shard dead-pending", r)
		}
		if r := byPath[legacyCorrupt]; r.Root != "legacy" || r.Kind != "core" || r.Reason != CutoverRemnantCorrupt {
			t.Fatalf("legacy corrupt remnant = %+v, want legacy/core corrupt", r)
		}
		// Planning is read-only: synthetic evidence bytes stay in place.
		for path, wantBytes := range map[string]string{
			liveCore: "synthetic-dead-core-bytes", legacyShard: "synthetic-dead-shard-bytes", legacyCorrupt: "synthetic-corrupt-bytes",
		} {
			if raw, err := os.ReadFile(path); err != nil || string(raw) != wantBytes {
				t.Fatalf("planning mutated %s: %q err=%v", path, raw, err)
			}
		}
	})

	t.Run("live holder never movable", func(t *testing.T) {
		state := t.TempDir()
		p := filepath.Join(state, "holders-go", "live.json")
		cqWriteHolderBytes(t, p, []byte("synthetic-live-bytes"))
		calls := 0
		fake := fakeFor(state, map[string][]core.Discovered{
			"legacy/core": {{Name: "live.json", Supported: true, Authenticated: true}},
		}, &calls)
		remnants, err := planCutoverHolderRemnants(context.Background(), state, fake)
		if !errors.Is(err, ErrCutoverNotQuiescent) || len(remnants) != 0 {
			t.Fatalf("live plan = %v err=%v, want not-quiescent/no remnants", remnants, err)
		}
		if raw, rerr := os.ReadFile(p); rerr != nil || string(raw) != "synthetic-live-bytes" {
			t.Fatalf("live record after refused plan = %q err=%v, want untouched", raw, rerr)
		}
	})

	t.Run("indeterminate sibling blocks dead remnant", func(t *testing.T) {
		state := t.TempDir()
		dead := filepath.Join(state, "holders-go", "dead.json")
		indeterminate := filepath.Join(state, "holders-go", "indeterminate.json")
		cqWriteHolderBytes(t, dead, []byte("synthetic-dead-bytes"))
		cqWriteHolderBytes(t, indeterminate, []byte("synthetic-indeterminate-bytes"))
		calls := 0
		fake := fakeFor(state, map[string][]core.Discovered{
			"legacy/core": {
				{Name: "dead.json", Supported: true, Dead: true},
				// Validated, but neither authenticated nor proven dead:
				// a live socket or unproven identity. Never movable,
				// and it fails the whole plan so the dead sibling is
				// not moved either.
				{Name: "indeterminate.json", Supported: true},
			},
		}, &calls)
		remnants, err := planCutoverHolderRemnants(context.Background(), state, fake)
		if !errors.Is(err, ErrCutoverNotQuiescent) || len(remnants) != 0 {
			t.Fatalf("indeterminate plan = %v err=%v, want not-quiescent/no remnants", remnants, err)
		}
		if _, statErr := os.Stat(dead); statErr != nil {
			t.Fatalf("dead record after refused plan: %v, want untouched", statErr)
		}
		if _, statErr := os.Stat(indeterminate); statErr != nil {
			t.Fatalf("indeterminate record after refused plan: %v, want untouched", statErr)
		}
	})

	if _, err := planCutoverHolderRemnants(context.Background(), t.TempDir(), nil); err == nil {
		t.Fatal("nil synthetic discover accepted, want fail-closed")
	}
}
