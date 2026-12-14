package wsrationalecache

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mustLease(t *testing.T, what string, want bool, got bool, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if got != want {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestCloneLeaseRowCAS(t *testing.T) {
	clk := newFakeClock()
	m := newTestManager(t, "", Options{Now: clk.Now})
	ctx := context.Background()
	h, err := m.acquire(ctx, filepath.Join(t.TempDir(), "clone"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	st, ttl := h.st, time.Minute
	acq := func(owner string) (bool, error) { return st.acquireLease(ctx, cloneLeaseName, owner, clk.Now(), ttl) }
	renew := func(owner string) (bool, error) { return st.renewLease(ctx, cloneLeaseName, owner, clk.Now(), ttl) }
	rel := func(owner string) {
		t.Helper()
		if err := st.releaseLease(ctx, cloneLeaseName, owner); err != nil {
			t.Fatalf("release %s: %v", owner, err)
		}
	}

	ok, err := acq("a")
	mustLease(t, "a acquires absent row", true, ok, err)
	ok, err = acq("b")
	mustLease(t, "b acquires a's live row", false, ok, err)
	ok, err = acq("a")
	mustLease(t, "a re-acquires its own row", true, ok, err)
	ok, err = renew("b")
	mustLease(t, "b renews a's row", false, ok, err)
	rel("b") // non-owner release is a no-op
	ok, err = acq("b")
	mustLease(t, "b acquires after its no-op release", false, ok, err)

	clk.Advance(ttl) // expires_at <= now: takeover
	ok, err = acq("b")
	mustLease(t, "b takes over the expired row", true, ok, err)
	ok, err = renew("a")
	mustLease(t, "a renews after takeover", false, ok, err)
	rel("a")
	ok, err = acq("a")
	mustLease(t, "a acquires after its no-op release", false, ok, err)
	ok, err = renew("b")
	mustLease(t, "b renews its row", true, ok, err)
	rel("b")
	ok, err = acq("a")
	mustLease(t, "a acquires after b released", true, ok, err)
}

func TestMachineLeaseFileCAS(t *testing.T) {
	clk := newFakeClock()
	ctx := context.Background()
	l := newMachineLease(t.TempDir())
	ttl := time.Minute
	acq := func(owner string) (bool, error) { return l.acquire(ctx, owner, "clone-"+owner, clk.Now(), ttl) }
	renew := func(owner string) (bool, error) { return l.renew(ctx, owner, clk.Now(), ttl) }
	rel := func(owner string) {
		t.Helper()
		if err := l.release(ctx, owner); err != nil {
			t.Fatalf("release %s: %v", owner, err)
		}
	}

	ok, err := acq("a")
	mustLease(t, "a acquires absent lease", true, ok, err)
	raw, err := os.ReadFile(l.path)
	if err != nil {
		t.Fatal(err)
	}
	var rec machineRecord
	if err := json.Unmarshal(raw, &rec); err != nil || rec.Owner != "a" || rec.Clone != "clone-a" || rec.ExpiresAt != clk.Now().Add(ttl).UnixMilli() {
		t.Fatalf("record = %s (%v)", raw, err)
	}
	ok, err = acq("b")
	mustLease(t, "b acquires a's live lease", false, ok, err)
	ok, err = acq("a")
	mustLease(t, "a re-acquires its own lease", true, ok, err)
	rel("b")
	ok, err = renew("b")
	mustLease(t, "b renews a's lease", false, ok, err)

	clk.Advance(ttl)
	ok, err = acq("b")
	mustLease(t, "b takes over the expired lease", true, ok, err)
	ok, err = renew("a")
	mustLease(t, "a renews after takeover", false, ok, err)
	rel("a")
	ok, err = renew("b")
	mustLease(t, "b renews after a's no-op release", true, ok, err)
	rel("b")
	if _, err := os.Stat(l.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lease file after owner release: %v", err)
	}

	for name, content := range map[string]string{"corrupt": "{not json", "empty": "", "ownerless": `{"owner":"","expires_at":9999999999999}`} {
		if err := os.WriteFile(l.path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		ok, err = acq("c")
		mustLease(t, "c acquires a "+name+" record", true, ok, err)
		rel("c")
	}
}

// TestCloneLeaseBlocksBackfillAndReleasesMachineLease checks that a foreign
// per-clone lease stops a backfill after the machine lease was taken, and
// that the machine lease is released on that exit path.
func TestCloneLeaseBlocksBackfillAndReleasesMachineLease(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{Owner: "me", DeltaLimit: 1})
	root := makeRepo(t, 3)
	ctx := context.Background()
	dir := cloneDir(t, cacheHome, root)
	h, err := m.acquire(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := h.st.acquireLease(ctx, cloneLeaseName, "foreign", time.Now(), time.Hour)
	m.release(h)
	mustLease(t, "foreign takes the clone lease", true, ok, err)

	r := &countingRunner{}
	if err := m.Warm(ctx, r, root); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("Warm with a foreign clone lease: %v, want ErrLeaseHeld", err)
	}
	if n := len(r.logStdins()); n != 0 {
		t.Fatalf("blocked Warm fetched %d times", n)
	}
	if machineLeasePresent(t, cacheHome) {
		t.Fatal("machine lease left behind after the clone lease refused")
	}
	if n := leaseRows(t, m, dir); n != 1 {
		t.Fatalf("lease rows = %d, want only the foreign row", n)
	}

	h, err = m.acquire(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	err = h.st.releaseLease(ctx, cloneLeaseName, "foreign")
	m.release(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Warm(ctx, r, root); err != nil {
		t.Fatalf("Warm after the foreign release: %v", err)
	}
	if n := leaseRows(t, m, dir); n != 0 || machineLeasePresent(t, cacheHome) {
		t.Fatalf("leases after Warm: rows=%d machine=%v", n, machineLeasePresent(t, cacheHome))
	}
}

func TestDefaultOwnersDiffer(t *testing.T) {
	a, b := NewManager(Options{}), NewManager(Options{})
	defer a.Close()
	defer b.Close()
	if a.opts.Owner == "" || a.opts.Owner == b.opts.Owner {
		t.Fatalf("default owners %q and %q must be distinct and non-empty", a.opts.Owner, b.opts.Owner)
	}
}
