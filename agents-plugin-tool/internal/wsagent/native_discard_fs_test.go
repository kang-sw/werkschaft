package wsagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Security helpers require canonical roots. macOS t.TempDir can use /var,
// whose /private/var alias is resolved by explicit discard and rejected by
// orphan discovery. Resolve the fixture before adding any test symlinks.
func nativeDiscardTempDir(t *testing.T) string {
	t.Helper()
	return wstestutil.CanonicalTempDir(t)
}

func TestNativeDiscardManagedSlotResolution(t *testing.T) {
	t.Parallel()
	root := filepath.Join(nativeDiscardTempDir(t), "slots")
	spec := DiscardSpec{SessionID: "session", AccountSlotID: "slot-a", ManagedSlotsRoot: root}
	if _, dirs, err := resolveManagedHarnessSlotDirs(BackendClaude, spec); err != nil || len(dirs) != 0 {
		t.Fatalf("missing root: dirs=%v err=%v", dirs, err)
	}
	a, b := filepath.Join(root, BackendClaude, "slot-a"), filepath.Join(root, BackendClaude, "slot-b")
	writeDiscardFile(t, filepath.Join(a, "projects", "repo", "session.jsonl"))
	writeDiscardFile(t, filepath.Join(b, "projects", "repo", "session.jsonl"))
	spec.SlotConfigDir = a
	harnessRoot, dirs, err := resolveManagedHarnessSlotDirs(BackendClaude, spec)
	if err != nil || harnessRoot != filepath.Join(root, BackendClaude) || len(dirs) != 1 || dirs[0] != a {
		t.Fatalf("dedup: root=%q dirs=%v err=%v", harnessRoot, dirs, err)
	}
	spec.SearchAllManagedSlots = true
	_, dirs, err = resolveManagedHarnessSlotDirs(BackendClaude, spec)
	if err != nil || len(dirs) != 2 {
		t.Fatalf("all: dirs=%v err=%v", dirs, err)
	}
	spec.AccountSlotID, spec.SlotConfigDir, spec.SearchAllManagedSlots = "../escape", "", false
	if _, dirs, err := resolveManagedHarnessSlotDirs(BackendClaude, spec); err != nil || len(dirs) != 0 {
		t.Fatalf("malformed slot must not escape: dirs=%v err=%v", dirs, err)
	}
	for _, backend := range []nativeSessionDiscarder{AgyBackend{}, ClaudeBackend{}, CodexBackend{}} {
		if err := backend.DiscardNativeSession(context.Background(), DiscardSpec{SessionID: "", ManagedSlotsRoot: root}); err != nil {
			t.Fatalf("empty session: %v", err)
		}
		if err := backend.DiscardNativeSession(context.Background(), DiscardSpec{SessionID: "session"}); err != nil {
			t.Fatalf("no managed root: %v", err)
		}
	}
}

func TestNativeDiscardRemovalBoundaries(t *testing.T) {
	t.Parallel()
	slot, outside := t.TempDir(), t.TempDir()
	file := filepath.Join(outside, "session.jsonl")
	dir := filepath.Join(outside, "session")
	writeDiscardFile(t, file)
	writeDiscardFile(t, filepath.Join(dir, "data"))
	if err := removeManagedFile(slot, file); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedDir(slot, dir); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedDir(slot, slot); err != nil {
		t.Fatal(err)
	}
	assertDiscardPresent(t, file)
	assertDiscardPresent(t, dir)
	assertDiscardPresent(t, slot)
	// A real directory at an expected transcript filename must produce an
	// error rather than being recursively removed or silently swallowed.
	badFile := filepath.Join(slot, "projects", "session.jsonl")
	writeDiscardFile(t, filepath.Join(badFile, "data"))
	if err := removeManagedFile(slot, badFile); err == nil {
		t.Fatal("expected wrong-file-type error")
	}
	assertDiscardPresent(t, filepath.Join(badFile, "data"))
}

func TestNativeDiscardManagedRootAlias(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	slot := filepath.Join(root, BackendClaude, "slot-a")
	file := filepath.Join(slot, "projects", "repo", "session.jsonl")
	writeDiscardFile(t, file)
	alias := filepath.Join(t.TempDir(), "slots")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := (ClaudeBackend{}).DiscardNativeSession(context.Background(), DiscardSpec{
		SessionID: "session", ManagedSlotsRoot: alias, SlotConfigDir: filepath.Join(alias, BackendClaude, "slot-a"),
	}); err != nil {
		t.Fatal(err)
	}
	assertDiscardMissing(t, file)
}

func TestNativeDiscardLinkedSessionDirectory(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendAgy, BackendClaude} {
		t.Run(backend, func(t *testing.T) {
			root := t.TempDir()
			slot := filepath.Join(root, backend, "slot-a")
			outside := t.TempDir()
			file := filepath.Join(outside, "subagent.jsonl")
			writeDiscardFile(t, file)
			link := filepath.Join(slot, "projects", "repo", "session")
			var d nativeSessionDiscarder = ClaudeBackend{}
			if backend == BackendAgy {
				d = AgyBackend{}
				link = filepath.Join(slot, ".gemini", "antigravity-cli", "brain", "session")
			}
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if err := d.DiscardNativeSession(context.Background(), DiscardSpec{SessionID: "session", SlotConfigDir: slot, ManagedSlotsRoot: root}); err != nil {
				t.Fatal(err)
			}
			assertDiscardPresent(t, file)
			assertDiscardPresent(t, link)
		})
	}
}
