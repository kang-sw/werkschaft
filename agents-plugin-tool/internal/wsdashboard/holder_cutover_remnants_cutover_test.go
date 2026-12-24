package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Permanent cutover-quarantine fixtures (261223) for holder remnants and
// the hosted-exec store. Go holder records here are malformed JSON only,
// which core.Discover rejects before any PID/socket probe; no valid
// (dead-pending) record is ever written in this file.

func cqWriteBytes(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func cqBatchEntriesByMetaSource(batch *wsquarantine.Batch, source string) []wsquarantine.Entry {
	var out []wsquarantine.Entry
	for _, e := range batch.Entries() {
		if e.Meta["source"] == source {
			out = append(out, e)
		}
	}
	return out
}

func cqRequireAuditedBatch(t *testing.T, batch *wsquarantine.Batch) {
	t.Helper()
	if dir := batch.Dir(); !strings.Contains(filepath.Base(dir), "20261223T000000") {
		t.Fatalf("batch dir = %q, want timestamped prefix", dir)
	}
	raw, err := os.ReadFile(filepath.Join(batch.Dir(), wsquarantine.AuditFileName))
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if lines := strings.Count(strings.TrimSpace(string(raw)), "\n") + 1; lines != len(batch.Entries()) {
		t.Fatalf("audit lines = %d entries = %d, want equal", lines, len(batch.Entries()))
	}
}

// Legacy Python remnants (descriptor file, holder directory, symlink)
// and a corrupt Go holder record move intact byte-exact; the inert
// staged-scripts directory and unrelated files stay; rerun converges.
func TestCutoverQuarantineHoldersLegacyPythonAndCorruptGo(t *testing.T) {
	dir := t.TempDir()
	goBad := filepath.Join(dir, "live", "holders-go", "bad.json")
	cqWriteBytes(t, goBad, []byte("{broken-go-holder"))
	pyFile := filepath.Join(dir, "holders", "legacy-descriptor")
	pyBytes := []byte("legacy-python-descriptor-bytes")
	cqWriteBytes(t, pyFile, pyBytes)
	pyDirInner := filepath.Join(dir, "holders", "legacy-holder-dir", "inner.txt")
	cqWriteBytes(t, pyDirInner, []byte("inner-bytes"))
	script := filepath.Join(dir, "holders", "bin", "staged-script.sh")
	cqWriteBytes(t, script, []byte("#!/bin/sh\n# inert\n"))
	keep := filepath.Join(dir, "keep.txt")
	cqWriteBytes(t, keep, []byte("unrelated-keep"))
	linkTarget := filepath.Join(dir, "py-link-target.txt")
	cqWriteBytes(t, linkTarget, []byte("py-link-sentinel"))
	pyLink := filepath.Join(dir, "holders", "legacy-link")
	holderCutoverSymlink(t, linkTarget, pyLink)

	batch := cqDashBatch(dir)
	if err := quarantineCutoverHolders(context.Background(), dir, batch); err != nil {
		t.Fatal(err)
	}
	cqRequireAuditedBatch(t, batch)
	for _, gone := range []string{goBad, pyFile, pyDirInner, pyLink} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s err = %v, want moved to quarantine", gone, err)
		}
	}
	for path, want := range map[string]string{
		script:     "#!/bin/sh\n# inert\n",
		keep:       "unrelated-keep",
		linkTarget: "py-link-sentinel",
	} {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
			t.Fatalf("retained %s = %q err=%v, want untouched %q", path, raw, err, want)
		}
	}
	preserved := map[string]bool{}
	for _, e := range batch.Entries() {
		if e.Kind == wsquarantine.KindFile || e.Kind == wsquarantine.KindDirectory {
			raw, err := os.ReadFile(filepath.Join(batch.Dir(), filepath.FromSlash(e.Dest), "inner.txt"))
			if err == nil {
				preserved[string(raw)] = true
				continue
			}
			raw, err = os.ReadFile(filepath.Join(batch.Dir(), filepath.FromSlash(e.Dest)))
			if err != nil {
				t.Fatalf("read preserved %s: %v", e.Dest, err)
			}
			preserved[string(raw)] = true
		}
	}
	for _, want := range []string{"{broken-go-holder", string(pyBytes), "inner-bytes"} {
		if !preserved[want] {
			t.Fatalf("preserved bytes %v missing %q", preserved, want)
		}
	}
	if got := cqBatchEntriesByMetaSource(batch, "legacy-python-holder"); len(got) != 3 {
		t.Fatalf("legacy python entries = %d, want 3 (file, dir, link): %+v", len(got), batch.Entries())
	}
	if got := cqBatchEntriesByMetaSource(batch, "go-holder-record"); len(got) != 1 || got[0].Meta["class"] != "unsupported-or-unreadable" {
		t.Fatalf("go entries = %+v, want one corrupt go-holder-record", got)
	}

	again := cqDashBatch(dir)
	if err := quarantineCutoverHolders(context.Background(), dir, again); err != nil {
		t.Fatal(err)
	}
	if len(again.Entries()) != 0 || again.Dir() != "" {
		t.Fatalf("restart rerun entries=%v dir=%q, want converged no-op", again.Entries(), again.Dir())
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("inert scripts dir lost on rerun: %v", err)
	}
}

// A corrupt hosted-exec DB plus sidecars moves as ONE group with
// byte-exact members and an audit entry; afterwards the store is cleanly
// missing and a rerun stages empty.
func TestCutoverQuarantineHostedCorruptGroupMovesTogether(t *testing.T) {
	dir := t.TempDir()
	members := map[string][]byte{
		"exec-jobs.db":         []byte("corrupt-db-bytes"),
		"exec-jobs.db-wal":     []byte("corrupt-wal-bytes"),
		"exec-jobs.db-shm":     []byte("corrupt-shm-bytes"),
		"exec-jobs.db-journal": []byte("corrupt-journal-bytes"),
	}
	for name, raw := range members {
		cqWriteBytes(t, filepath.Join(dir, name), raw)
	}
	batch := cqDashBatch(dir)
	if err := quarantineCutoverHosted(context.Background(), dir, batch); err != nil {
		t.Fatal(err)
	}
	cqRequireAuditedBatch(t, batch)
	entries := cqBatchEntriesByMetaSource(batch, "hosted-exec-store")
	if len(entries) != 1 || entries[0].Kind != wsquarantine.KindGroup || len(entries[0].Members) != 4 {
		t.Fatalf("hosted entries = %+v, want one group of 4 members", batch.Entries())
	}
	for _, m := range entries[0].Members {
		base := filepath.Base(m.Source)
		if _, err := os.Stat(filepath.Join(dir, base)); !os.IsNotExist(err) {
			t.Fatalf("source %s err=%v, want moved", base, err)
		}
		raw, err := os.ReadFile(filepath.Join(batch.Dir(), filepath.FromSlash(m.Dest)))
		if err != nil || string(raw) != string(members[base]) {
			t.Fatalf("member %s preserved = %q err=%v, want byte-exact %q", base, raw, err, members[base])
		}
	}
	if _, err := execjob.PlanHostedCutover(context.Background(), dir); err != nil {
		t.Fatalf("clean restage after group move: %v", err)
	}
	again := cqDashBatch(dir)
	if err := quarantineCutoverHosted(context.Background(), dir, again); err != nil {
		t.Fatal(err)
	}
	if len(again.Entries()) != 0 || again.Dir() != "" {
		t.Fatalf("restart rerun entries=%v dir=%q, want no-op", again.Entries(), again.Dir())
	}
}

// A healthy hosted store with a running row is retained untouched for
// normal staging (no group move, no batch dir).
func TestCutoverQuarantineHostedHealthyRunningRetained(t *testing.T) {
	dir := t.TempDir()
	holderCutoverWriteHostedExec(t, dir, execjob.HostedRunning)
	dbPath := filepath.Join(dir, "exec-jobs.db")
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	batch := cqDashBatch(dir)
	if err := quarantineCutoverHosted(context.Background(), dir, batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Entries()) != 0 || batch.Dir() != "" {
		t.Fatalf("healthy running entries=%v dir=%q, want retained/no-op", batch.Entries(), batch.Dir())
	}
	if after, err := os.ReadFile(dbPath); err != nil || string(after) != string(before) {
		t.Fatalf("healthy db err=%v changed=%v, want byte-identical", err, string(after) != string(before))
	}
	plan, err := execjob.PlanHostedCutover(context.Background(), dir)
	if err != nil || len(plan.RunningIDs()) != 1 {
		t.Fatalf("restage plan=%+v err=%v, want running row staged", plan, err)
	}
}

// Cancellation and argument errors for both remnant steps move nothing.
func TestCutoverQuarantineRemnantsCancelledAndArguments(t *testing.T) {
	dir := t.TempDir()
	pyFile := filepath.Join(dir, "holders", "legacy-descriptor")
	cqWriteBytes(t, pyFile, []byte("py-bytes"))
	dbPath := filepath.Join(dir, "exec-jobs.db")
	cqWriteBytes(t, dbPath, []byte("corrupt-db"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := quarantineCutoverHolders(ctx, dir, cqDashBatch(dir)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled holders err = %v, want context.Canceled", err)
	}
	if err := quarantineCutoverHosted(ctx, dir, cqDashBatch(dir)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled hosted err = %v, want context.Canceled", err)
	}
	for p, want := range map[string]string{pyFile: "py-bytes", dbPath: "corrupt-db"} {
		if raw, err := os.ReadFile(p); err != nil || string(raw) != want {
			t.Fatalf("%s after cancel = %q err=%v, want untouched", p, raw, err)
		}
	}
	if err := quarantineCutoverHolders(context.Background(), "", cqDashBatch(dir)); err == nil {
		t.Fatal("holders: empty dir accepted")
	}
	if err := quarantineCutoverHolders(context.Background(), dir, nil); err == nil {
		t.Fatal("holders: nil batch accepted")
	}
	if err := quarantineCutoverHosted(context.Background(), "", cqDashBatch(dir)); err == nil {
		t.Fatal("hosted: empty dir accepted")
	}
	if err := quarantineCutoverHosted(context.Background(), dir, nil); err == nil {
		t.Fatal("hosted: nil batch accepted")
	}
}
