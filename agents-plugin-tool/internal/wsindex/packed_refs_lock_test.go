package wsindex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// packedRefsLockRunner wraps an inner Runner to inject packed-refs.lock
// failures on update-ref --stdin and/or remote fetch commands while counting
// invocations. Negative fail counts fail every matching invocation.
type packedRefsLockRunner struct {
	inner              Runner
	commonDir          string
	failUpdateRefStdin int
	failFetch          int

	mu             sync.Mutex
	updateRefCalls int
	fetchCalls     int
	lsRemoteCalls  int
}

func (r *packedRefsLockRunner) Run(ctx context.Context, dir string, cmd Command) ([]byte, error) {
	isUpdateRefStdin := !cmd.Remote && len(cmd.Args) >= 2 && cmd.Args[0] == "update-ref" && cmd.Args[1] == "--stdin"
	sub := ""
	if cmd.Remote {
		sub = remoteSubcommand(cmd)
	}

	r.mu.Lock()
	var fail bool
	if isUpdateRefStdin {
		r.updateRefCalls++
		if r.failUpdateRefStdin != 0 {
			fail = true
			if r.failUpdateRefStdin > 0 {
				r.failUpdateRefStdin--
			}
		}
	}
	if cmd.Remote {
		switch sub {
		case "fetch":
			r.fetchCalls++
			if r.failFetch != 0 {
				fail = true
				if r.failFetch > 0 {
					r.failFetch--
				}
			}
		case "ls-remote":
			r.lsRemoteCalls++
		}
	}
	r.mu.Unlock()

	if fail {
		lockPath := filepath.Join(r.commonDir, packedRefsLockName)
		return nil, &GitError{
			Args:   cmd.Args,
			Stderr: fmt.Sprintf("fatal: cannot lock ref 'refs/%s-local/v1/cache': Unable to create '%s': File exists.", Namespace, lockPath),
			Err:    errors.New("exit status 128"),
		}
	}
	return r.inner.Run(ctx, dir, cmd)
}

func recordWait(c *Client) *[]time.Duration {
	var waits []time.Duration
	c.wait = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return ctx.Err()
	}
	return &waits
}

func createLockWithAge(t *testing.T, commonDir string, now time.Time, age time.Duration) string {
	t.Helper()
	lockPath := filepath.Join(commonDir, packedRefsLockName)
	writeFile(t, lockPath, "")
	mtime := now.Add(-age)
	if err := os.Chtimes(lockPath, mtime, mtime); err != nil {
		t.Fatalf("Chtimes(%s): %v", lockPath, err)
	}
	return lockPath
}

// 1. Transient packed-refs.lock on casRef recovers within bounded backoff.
func TestPackedRefsLockCasRefTransientRetry(t *testing.T) {
	for _, n := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("fail_%d", n), func(t *testing.T) {
			ctx := context.Background()
			h := newHarness(t)
			clone := h.clone("a", "a@example.com")
			h.initIndex(clone)
			c := clone.client()

			oldTip, ok, err := c.refOID(ctx, CacheRef)
			if err != nil || !ok {
				t.Fatalf("refOID(CacheRef) = %q, %v, %v", oldTip, ok, err)
			}
			newTip, err := c.writeIndexCommit(ctx, NewIndex(), oldTip, "next")
			if err != nil {
				t.Fatalf("writeIndexCommit: %v", err)
			}

			r := &packedRefsLockRunner{
				inner:              c.runner,
				commonDir:          c.commonDir,
				failUpdateRefStdin: n,
			}
			c.runner = r
			waits := recordWait(c)

			moved, err := c.casRef(ctx, CacheRef, newTip, oldTip)
			if err != nil || !moved {
				t.Fatalf("casRef = (%v, %v), want (true, nil)", moved, err)
			}
			gotTip, gotOK, err := c.refOID(ctx, CacheRef)
			if err != nil || !gotOK || gotTip != newTip {
				t.Fatalf("refOID after casRef = (%q, %v, %v), want %q", gotTip, gotOK, err, newTip)
			}
			if !slices.Equal(*waits, packedRefsLockBackoff[:n]) {
				t.Fatalf("waits = %v, want %v", *waits, packedRefsLockBackoff[:n])
			}
			if r.updateRefCalls != n+1 {
				t.Fatalf("updateRefCalls = %d, want %d", r.updateRefCalls, n+1)
			}
		})
	}
}

// 2. Transient packed-refs.lock on fetchTip retries without issuing ls-remote.
func TestPackedRefsLockFetchTipTransientRetry(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	clone := h.clone("a", "a@example.com")
	h.initIndex(clone)
	c := clone.client()
	wantTip := h.remoteTip()

	const failCount = 2
	r := &packedRefsLockRunner{
		inner:     c.runner,
		commonDir: c.commonDir,
		failFetch: failCount,
	}
	c.runner = r
	waits := recordWait(c)

	tip, state, err := c.fetchTip(ctx, ctx)
	if err != nil || state != RemotePresent || tip != wantTip {
		t.Fatalf("fetchTip = (%q, %v, %v), want (%q, %v, nil)", tip, state, err, wantTip, RemotePresent)
	}
	if r.lsRemoteCalls != 0 {
		t.Fatalf("lsRemoteCalls = %d, want 0", r.lsRemoteCalls)
	}
	if r.fetchCalls != failCount+1 {
		t.Fatalf("fetchCalls = %d, want %d", r.fetchCalls, failCount+1)
	}
	if !slices.Equal(*waits, packedRefsLockBackoff[:failCount]) {
		t.Fatalf("waits = %v, want %v", *waits, packedRefsLockBackoff[:failCount])
	}
}

// 3. Persistent lock in a normal repo emits the stale-lock diagnostic without
// masking it as CAS loss and without removing the lock file.
func TestPackedRefsLockPersistentNormalRepo(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	a := h.clone("a", "a@example.com")
	h.initIndex(a)

	b := h.clone("b", "b@example.com")
	c := b.client()
	if view, err := c.Read(ctx); err != nil || view.State != ViewFresh {
		t.Fatalf("initial Read = (%s, %v), want fresh", view.State, err)
	}
	// Advance origin so b's next sync must reconcile CacheRef via casRef.
	h.submit(a.client(), "261214-feat-advance")

	lockPath := createLockWithAge(t, c.commonDir, h.clock.Now(), 90*time.Second)
	if !filepath.IsAbs(lockPath) {
		t.Fatalf("lockPath %q is not absolute", lockPath)
	}

	r := &packedRefsLockRunner{
		inner:              c.runner,
		commonDir:          c.commonDir,
		failUpdateRefStdin: -1,
	}
	c.runner = r
	waits := recordWait(c)

	_, err := c.Write(ctx, WriteOp{
		Subject: "test packed-refs.lock",
		Mutate:  func(*Index) ([]string, error) { return nil, nil },
	})
	if err == nil {
		t.Fatal("Write succeeded despite persistent packed-refs.lock")
	}
	msg := err.Error()
	if strings.Contains(msg, "kept losing") {
		t.Fatalf("error masked as CAS loss: %s", msg)
	}
	for _, want := range []string{fmt.Sprintf("%q", lockPath), "age=1m30s", "not removed automatically"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	if wantCalls := len(packedRefsLockBackoff) + 1; r.updateRefCalls != wantCalls {
		t.Fatalf("updateRefCalls = %d, want %d", r.updateRefCalls, wantCalls)
	}
	if !slices.Equal(*waits, packedRefsLockBackoff) {
		t.Fatalf("waits = %v, want %v", *waits, packedRefsLockBackoff)
	}
	if _, statErr := os.Stat(lockPath); statErr != nil {
		t.Fatalf("lock file removed or unreadable: %v", statErr)
	}
}

// 4. Persistent lock in a linked worktree resolves to the main .git common dir.
func TestPackedRefsLockPersistentLinkedWorktree(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	mainClone := h.clone("a", "a@example.com")
	h.initIndex(mainClone)
	mainClient := mainClone.client()

	wt := mainClone.worktree("wt", "feat-wt")
	wtClient := wt.client()

	expectedCommon, err := filepath.EvalSymlinks(filepath.Join(mainClone.root, ".git"))
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	if filepath.Clean(wtClient.commonDir) != filepath.Clean(expectedCommon) || filepath.Clean(wtClient.commonDir) != filepath.Clean(mainClient.commonDir) {
		t.Fatalf("wtClient.commonDir = %q, mainClient.commonDir = %q, want %q", wtClient.commonDir, mainClient.commonDir, expectedCommon)
	}
	if strings.Contains(wtClient.commonDir, "worktrees") {
		t.Fatalf("wtClient.commonDir %q points inside worktrees", wtClient.commonDir)
	}

	lockPath := createLockWithAge(t, mainClient.commonDir, h.clock.Now(), 90*time.Second)

	r := &packedRefsLockRunner{
		inner:              wtClient.runner,
		commonDir:          wtClient.commonDir,
		failUpdateRefStdin: -1,
	}
	wtClient.runner = r
	recordWait(wtClient)

	tip, ok, err := wtClient.refOID(ctx, CacheRef)
	if err != nil || !ok {
		t.Fatalf("refOID(CacheRef) = (%q, %v, %v)", tip, ok, err)
	}
	newTip, err := wtClient.writeIndexCommit(ctx, NewIndex(), tip, "wt update")
	if err != nil {
		t.Fatalf("writeIndexCommit: %v", err)
	}
	moved, err := wtClient.casRef(ctx, CacheRef, newTip, tip)
	if err == nil || moved {
		t.Fatalf("casRef = (%v, %v), want (false, error)", moved, err)
	}
	msg := err.Error()
	if !strings.Contains(msg, fmt.Sprintf("%q", lockPath)) {
		t.Errorf("diagnostic %q does not name main lock %q", msg, lockPath)
	}
	fragment := filepath.Join(".git", "worktrees")
	escapedFragment := fmt.Sprintf("%q", fragment)
	if strings.Contains(msg, fragment) || strings.Contains(msg, escapedFragment[1:len(escapedFragment)-1]) {
		t.Errorf("diagnostic %q erroneously named per-worktree path", msg)
	}
	if !strings.Contains(msg, "not removed automatically") {
		t.Errorf("diagnostic %q missing manual-removal guidance", msg)
	}
	if _, statErr := os.Stat(lockPath); statErr != nil {
		t.Fatalf("main lock file removed or unreadable: %v", statErr)
	}
}

// 5. Real git update-ref delete against an actual packed-refs.lock is
// classified as packed-refs.lock contention and diagnosed without fault injection.
func TestPackedRefsLockRealGitDeleteClassification(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	clone := h.clone("a", "a@example.com")
	h.initIndex(clone)
	c := clone.client()

	gitT(t, clone.root, "config", "core.packedRefsTimeout", "0")
	oldTip, ok, err := c.refOID(ctx, CacheRef)
	if err != nil || !ok {
		t.Fatalf("refOID(CacheRef) = (%q, %v, %v)", oldTip, ok, err)
	}

	lockPath := createLockWithAge(t, c.commonDir, h.clock.Now(), 30*time.Second)
	waits := recordWait(c)

	moved, err := c.casRef(ctx, CacheRef, "", oldTip)
	if err == nil || moved {
		t.Fatalf("casRef delete = (%v, %v), want (false, error)", moved, err)
	}
	if !isPackedRefsLock(err) {
		t.Fatalf("isPackedRefsLock(%v) = false, want true", err)
	}
	msg := err.Error()
	for _, want := range []string{fmt.Sprintf("%q", lockPath), "age=30s", "not removed automatically"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	if !slices.Equal(*waits, packedRefsLockBackoff) {
		t.Fatalf("waits = %v, want %v", *waits, packedRefsLockBackoff)
	}
	if _, statErr := os.Stat(lockPath); statErr != nil {
		t.Fatalf("lock file removed or unreadable: %v", statErr)
	}
	if gotTip, gotOK, err := c.refOID(ctx, CacheRef); err != nil || !gotOK || gotTip != oldTip {
		t.Fatalf("refOID after failed delete = (%q, %v, %v), want %q", gotTip, gotOK, err, oldTip)
	}
}

// 6. True CAS tip mismatch still returns (false, nil) with zero backoff waits.
func TestPackedRefsLockCASTipMismatchStillMiss(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	clone := h.clone("a", "a@example.com")
	h.initIndex(clone)
	c := clone.client()

	oldTip, ok, err := c.refOID(ctx, CacheRef)
	if err != nil || !ok {
		t.Fatalf("refOID(CacheRef) = (%q, %v, %v)", oldTip, ok, err)
	}
	wrongOld := gitT(t, clone.root, "rev-parse", "HEAD")
	if wrongOld == oldTip {
		t.Fatalf("unexpected equal OIDs: %s", wrongOld)
	}
	nextTip, err := c.writeIndexCommit(ctx, NewIndex(), oldTip, "candidate")
	if err != nil {
		t.Fatalf("writeIndexCommit: %v", err)
	}

	waits := recordWait(c)
	moved, err := c.casRef(ctx, CacheRef, nextTip, wrongOld)
	if moved || err != nil {
		t.Fatalf("casRef with wrong old oid = (%v, %v), want (false, nil)", moved, err)
	}
	if len(*waits) != 0 {
		t.Fatalf("waits = %v, want none", *waits)
	}
	if gotTip, gotOK, err := c.refOID(ctx, CacheRef); err != nil || !gotOK || gotTip != oldTip {
		t.Fatalf("CacheRef moved unexpectedly: (%q, %v, %v), want %q", gotTip, gotOK, err, oldTip)
	}
}

// 7. Context cancellation during backoff stops retries after the first attempt.
func TestPackedRefsLockCancelDuringBackoff(t *testing.T) {
	h := newHarness(t)
	clone := h.clone("a", "a@example.com")
	h.initIndex(clone)
	c := clone.client()

	oldTip, ok, err := c.refOID(context.Background(), CacheRef)
	if err != nil || !ok {
		t.Fatalf("refOID(CacheRef) = (%q, %v, %v)", oldTip, ok, err)
	}
	nextTip, err := c.writeIndexCommit(context.Background(), NewIndex(), oldTip, "next")
	if err != nil {
		t.Fatalf("writeIndexCommit: %v", err)
	}

	r := &packedRefsLockRunner{
		inner:              c.runner,
		commonDir:          c.commonDir,
		failUpdateRefStdin: -1,
	}
	c.runner = r

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var waits []time.Duration
	c.wait = func(wctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		cancel()
		return wctx.Err()
	}

	moved, err := c.casRef(ctx, CacheRef, nextTip, oldTip)
	if moved || err == nil {
		t.Fatalf("casRef = (%v, %v), want (false, error)", moved, err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !isPackedRefsLock(err) {
		t.Fatalf("isPackedRefsLock(%v) = false, want true", err)
	}
	if r.updateRefCalls != 1 {
		t.Fatalf("updateRefCalls = %d, want 1", r.updateRefCalls)
	}
	if !slices.Equal(waits, packedRefsLockBackoff[:1]) {
		t.Fatalf("waits = %v, want %v", waits, packedRefsLockBackoff[:1])
	}
}

// 8. Submit/Write surfaces the packed-refs.lock diagnostic without queuing a pending entry.
func TestPackedRefsLockSubmitWritePropagation(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	a := h.clone("a", "a@example.com")
	h.initIndex(a)

	b := h.clone("b", "b@example.com")
	cl := b.client()
	if view, err := cl.Read(ctx); err != nil || view.State != ViewFresh {
		t.Fatalf("initial Read = (%s, %v), want fresh", view.State, err)
	}
	// Advance origin so b's Submit must reconcile CacheRef via update-ref --stdin.
	h.submit(a.client(), "261214-feat-remote-advance")

	lockPath := createLockWithAge(t, cl.commonDir, h.clock.Now(), 2*time.Minute)
	r := &packedRefsLockRunner{
		inner:              cl.runner,
		commonDir:          cl.commonDir,
		failUpdateRefStdin: -1,
	}
	cl.runner = r
	recordWait(cl)

	sub := &Submission{
		Entry: PendingEntry{
			Op:       OpRegister,
			Stem:     "261214-feat-local-submit",
			Owner:    Owner{Email: "b@example.com", CloneID: "cb", Track: "develop"},
			Worktree: b.root,
		},
		Applier: &Applier{Now: h.clock.Now()},
	}
	res, _, err := cl.Submit(ctx, sub)
	if err == nil {
		t.Fatalf("Submit succeeded unexpectedly: %+v", res)
	}
	if res.Status == WritePending || res.Status == WriteUnreachable {
		t.Fatalf("res.Status = %q, must not be %q or %q", res.Status, WritePending, WriteUnreachable)
	}
	if !isPackedRefsLock(err) {
		t.Fatalf("isPackedRefsLock(%v) = false, want true", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "kept losing") {
		t.Fatalf("error masked as CAS loss: %s", msg)
	}
	for _, want := range []string{fmt.Sprintf("%q", lockPath), "age=2m0s", "not removed automatically"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	pending, perr := cl.Pending(ctx)
	if perr != nil || len(pending) != 0 {
		t.Fatalf("Pending = (%v, %v), want empty", pending, perr)
	}
	if _, statErr := os.Stat(lockPath); statErr != nil {
		t.Fatalf("lock file removed or unreadable: %v", statErr)
	}
}
