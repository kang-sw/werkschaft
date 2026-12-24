package execjob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Permanent cutover-quarantine fixtures (261223) for the hosted-exec store
// set: classification only — nothing here moves or deletes a store file.

func cqHostedWrite(t *testing.T, dir, name string, raw []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func cqHostedSet(dir string) []string {
	db := filepath.Join(dir, hostedPreflightDBName)
	return []string{db, db + "-wal", db + "-shm", db + "-journal"}
}

// A garbage database plus every sidecar classifies as one coordinated
// set, in fixed db/-wal/-shm/-journal order, without mutating any byte.
func TestCutoverQuarantineHostedCorruptSetOrderAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	want := cqHostedSet(dir)
	for i, p := range want {
		cqHostedWrite(t, dir, filepath.Base(p), []byte{byte(i), 'x'})
	}
	before := hostedPreflightSnapshot(t, dir)
	got, err := PlanHostedCutoverQuarantine(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("quarantine paths = %v, want coordinated set %v", got, want)
	}
	if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("classification mutated store:\nbefore %v\nafter %v", before, after)
	}
}

// Orphaned sidecars without a database return just the sidecars that
// exist; a cleanly missing store returns nothing.
func TestCutoverQuarantineHostedOrphanSidecarsOnly(t *testing.T) {
	dir := t.TempDir()
	wal := cqHostedWrite(t, dir, hostedPreflightDBName+"-wal", []byte("orphan-wal"))
	shm := cqHostedWrite(t, dir, hostedPreflightDBName+"-shm", []byte("orphan-shm"))
	got, err := PlanHostedCutoverQuarantine(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{wal, shm}; !reflect.DeepEqual(got, want) {
		t.Fatalf("orphan paths = %v, want %v", got, want)
	}
	for _, p := range got {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("classification removed orphan %s: %v", p, err)
		}
	}
	missing := t.TempDir()
	got, err = PlanHostedCutoverQuarantine(context.Background(), missing)
	if err != nil || len(got) != 0 {
		t.Fatalf("missing store = %v err=%v, want clean no-op", got, err)
	}
}

// A healthy store with running rows is NOT quarantined: planning succeeds
// and the store stays byte-identical for normal staging/reconcile.
func TestCutoverQuarantineHostedHealthyRunningRetained(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	if err := store.Put(hostedPreflightRow("exec_running", HostedRunning)); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(hostedPreflightRow("exec_exited", HostedExited)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before := hostedPreflightSnapshot(t, dir)
	got, err := PlanHostedCutoverQuarantine(context.Background(), dir)
	if err != nil {
		t.Fatalf("healthy running store: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("healthy running paths = %v, want retained (nil)", got)
	}
	if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("healthy store changed:\nbefore %v\nafter %v", before, after)
	}
	plan, err := PlanHostedCutover(context.Background(), dir)
	if err != nil || !reflect.DeepEqual(plan.RunningIDs(), []string{"exec_running"}) {
		t.Fatalf("restage plan = %+v err=%v, want running row staged", plan, err)
	}
}

// A future-schema (incomplete/unsupported version) database is corrupt for
// quarantine purposes and returns its existing set.
func TestCutoverQuarantineHostedFutureSchemaCorrupt(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	if err := store.Put(hostedPreflightRow("exec_running", HostedRunning)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`PRAGMA user_version=2`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := PlanHostedCutoverQuarantine(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0] != filepath.Join(dir, hostedPreflightDBName) {
		t.Fatalf("future-schema paths = %v, want db-headed set", got)
	}
}

// Cancellation and bad arguments return no paths and touch nothing, even
// for a store that would otherwise classify corrupt.
func TestCutoverQuarantineHostedCancelledAndArguments(t *testing.T) {
	dir := t.TempDir()
	cqHostedWrite(t, dir, hostedPreflightDBName, []byte("not a sqlite database"))
	before := hostedPreflightSnapshot(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := PlanHostedCutoverQuarantine(ctx, dir)
	if !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("canceled = %v paths=%v err=%v, want canceled/no paths", got, got, err)
	}
	if _, err := PlanHostedCutoverQuarantine(context.Background(), ""); err == nil {
		t.Fatal("empty dir accepted")
	}
	if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("canceled classification mutated store:\nbefore %v\nafter %v", before, after)
	}
}

// A symlinked database path classifies corrupt (never followed) and the
// link target is left byte-identical.
func TestCutoverQuarantineHostedSymlinkDBNeverFollowed(t *testing.T) {
	dir := t.TempDir()
	target := cqHostedWrite(t, dir, "target.db", []byte("link-target-sentinel"))
	link := filepath.Join(dir, hostedPreflightDBName)
	hostedPreflightSymlink(t, target, link)
	got, err := PlanHostedCutoverQuarantine(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{link}; !reflect.DeepEqual(got, want) {
		t.Fatalf("symlink paths = %v, want %v", got, want)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "link-target-sentinel" {
		t.Fatalf("link target = %q err=%v, want untouched sentinel", raw, err)
	}
}
