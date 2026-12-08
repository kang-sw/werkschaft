package wsindex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type timeoutFetchRunner struct {
	inner     Runner
	cancel    context.CancelFunc
	tip, temp string
	cleanup   bool
}

func (r *timeoutFetchRunner) Run(ctx context.Context, dir string, cmd Command) ([]byte, error) {
	if cmd.Remote && remoteSubcommand(cmd) == "fetch" {
		for _, a := range cmd.Args {
			if strings.HasPrefix(a, "+"+RemoteRef+":") {
				r.temp = strings.TrimPrefix(a, "+"+RemoteRef+":")
				// Simulate git landing the ref immediately before its deadline.
				_, err := r.inner.Run(context.Background(), dir, Command{Args: []string{"update-ref", r.temp, r.tip}})
				if err != nil {
					return nil, err
				}
			}
		}
		r.cancel()
		return nil, context.DeadlineExceeded
	}
	if !cmd.Remote && len(cmd.Args) == 3 && cmd.Args[0] == "update-ref" && cmd.Args[1] == "-d" && cmd.Args[2] == r.temp {
		deadline, ok := ctx.Deadline()
		if ctx.Err() != nil || !ok || time.Until(deadline) > 2*time.Second {
			return nil, errors.New("cleanup needs a detached two-second context")
		}
		r.cleanup = true
	}
	return r.inner.Run(ctx, dir, cmd)
}
func TestFetchTipTimeoutCleansScratchAndStaleLocks(t *testing.T) {
	h := newHarness(t)
	clone := h.clone("a", "a@example.com")
	h.initIndex(clone)
	c := clone.client()
	dir := filepath.Join(c.commonDir, filepath.FromSlash(fetchTempPrefix))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old.lock", "old-ref", "fresh.lock", "fresh-ref"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("scratch"), 0o644); err != nil {
			t.Fatal(err)
		}
		at := h.clock.Now()
		if strings.HasPrefix(name, "old") {
			at = at.Add(-staleFetchLockAge)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	// A neighboring namespace is never part of the recovery sweep.
	neighbor := filepath.Join(c.commonDir, filepath.FromSlash(localPrefix), "keep.lock")
	writeFile(t, neighbor, "keep")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &timeoutFetchRunner{inner: c.runner, cancel: cancel, tip: gitT(t, clone.root, "rev-parse", CacheRef)}
	c.runner = r
	_, state, err := c.fetchTip(ctx, ctx)
	if err == nil || state != RemoteUnreachable || !r.cleanup {
		t.Fatalf("timeout=%v state=%v cleanup=%v", err, state, r.cleanup)
	}
	if oid, ok, err := c.refOID(context.Background(), r.temp); err != nil || ok {
		t.Fatalf("scratch leaked: %s %v %v", oid, ok, err)
	}
	for _, name := range []string{"old.lock", "old-ref", "fresh.lock", "fresh-ref"} {
		_, err := os.Stat(filepath.Join(dir, name))
		if strings.HasPrefix(name, "old") {
			if !os.IsNotExist(err) {
				t.Fatalf("%s was not swept: %v", name, err)
			}
		} else if err != nil {
			t.Fatalf("active %s removed: %v", name, err)
		}
	}
	if _, err := os.Stat(neighbor); err != nil {
		t.Fatal("neighbor removed", err)
	}
}

func TestFetchCleanupDoesNotSweepCachedReads(t *testing.T) {
	h := newHarness(t)
	clone := h.clone("a", "a@example.com")
	h.initIndex(clone)
	c := clone.client()
	if _, err := c.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.commonDir, filepath.FromSlash(fetchTempPrefix), "old.lock")
	writeFile(t, path, "stale")
	old := h.clock.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	calls := clone.runner.remoteCount()
	for _, read := range []func(context.Context) (View, error){c.ReadCached, c.Read} {
		if _, err := read(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatal("cached read swept scratch locks", err)
		}
	}
	if clone.runner.remoteCount() != calls {
		t.Fatal("cached reads reached remote")
	}
	// A successful fetch also leaves recovery sweeps off the hot path.
	if _, state, err := c.fetchTip(context.Background(), context.Background()); err != nil || state != RemotePresent {
		t.Fatalf("fetch=%v %v", state, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("successful fetch swept stale locks", err)
	}
}

// The CAS-loss classification is pinned on literal porcelain output so it
// holds whatever git version the suite runs under: the integration races
// only exercise the phrasing of the local git.
func TestPushStatusClassification(t *testing.T) {
	const src = "0123456789abcdef0123456789abcdef01234567"
	line := func(status string) string {
		return "To origin\n!\t" + src + ":" + RemoteRef + "\t" + status + "\nDone\n"
	}
	for _, tc := range []struct {
		name, status string
		lost         bool
	}{
		{"client lease check", "[rejected] (stale info)", true},
		{"non-fast-forward", "[rejected] (non-fast-forward)", true},
		{"fetch first", "[rejected] (fetch first)", true},
		{"receive-pack before 2.51", "[remote rejected] (failed to update ref)", true},
		{"lock detail", "[remote rejected] (cannot lock ref 'x': is at 1 but expected 2)", true},
		{"receive-pack batch commit failure", "[remote rejected] (failed to update refs)", true},
		{"receive-pack 2.51+ moved tip", "[remote rejected] (incorrect old value provided)", true},
		{"receive-pack 2.51+ deleted tip", "[remote rejected] (reference does not exist)", true},
		{"receive-pack 2.51+ create race", "[remote rejected] (reference already exists)", true},
		{"hook", "[remote rejected] (pre-receive hook declined)", false},
		{"hidden ref", "[remote rejected] (deny updating a hidden ref)", false},
		// The other permanent ref_transaction_error_msg reasons: a lost race
		// never produces them, so no casLossPhrases entry may match them.
		{"refname conflict", "[remote rejected] (refname conflict)", false},
		{"invalid new value", "[remote rejected] (invalid new value provided)", false},
		{"expected symref", "[remote rejected] (expected symref but found regular ref)", false},
		{"case conflict", "[remote rejected] (reference conflict due to case-insensitive filesystem)", false},
	} {
		status, ok := porcelainStatus(line(tc.status))
		if !ok || status != tc.status {
			t.Fatalf("%s: porcelainStatus = %q, %v", tc.name, status, ok)
		}
		if got := isCASLoss(status); got != tc.lost {
			t.Errorf("%s: isCASLoss(%q) = %v, want %v", tc.name, status, got, tc.lost)
		}
	}
	if _, ok := porcelainStatus(line("[rejected] (stale info)") + "!\t" + src + ":refs/heads/other\t[rejected]\n"); !ok {
		t.Fatal("the index ref's status was not found beside another ref's")
	}
	if _, ok := porcelainStatus("!\t" + src + ":refs/heads/other\t[rejected] (stale info)\n"); ok {
		t.Fatal("another ref's rejection was read as the index ref's")
	}
}
