package holderhub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// Permanent cutover-quarantine fixtures (261223) for holder remnants.
//
// Safety boundary: every record written here is malformed JSON, so
// core.Discover classifies it unsupported BEFORE any PID/socket probe
// (discovery.go only attaches/probes when record validation succeeds).
// The dead-pending class needs a validated record and therefore a real
// Discover PID query; there is no injected seam for it, so it is
// deliberately not exercised here — it needs a seam (see report).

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
