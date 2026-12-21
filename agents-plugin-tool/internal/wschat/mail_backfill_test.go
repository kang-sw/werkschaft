package wschat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// bfRuntime is a controllable Runtime for backfill tests: snapshot-only
// validation, a ping that can publish capabilities, and a scriptable
// HistoryFetch. fetchFn runs without the runtime lock held, so a blocked
// fetch never stalls Snapshot/Call bookkeeping.
type bfRuntime struct {
	mu       sync.Mutex
	snap     wsext.PluginSnapshot
	hasSnap  bool
	pingCaps []string
	calls    []string
	params   []wsext.HistoryFetchParams
	fetchFn  func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error)
	entered  chan struct{}
}

func newBfRuntime() *bfRuntime {
	return &bfRuntime{
		snap:    wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: CapabilityNames()},
		hasSnap: true,
		entered: make(chan struct{}, 64),
	}
}

func (r *bfRuntime) Snapshot(string) (wsext.PluginSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap, r.hasSnap
}

func (r *bfRuntime) Call(_ context.Context, _, method string, _, _ any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, method)
	if method == wsext.MethodExtPing && r.pingCaps != nil {
		r.snap.Capabilities = append([]string(nil), r.pingCaps...)
	}
	return nil
}

func (r *bfRuntime) SyncNow(context.Context, string, string, ...string) error { return nil }

func (r *bfRuntime) HistoryFetch(ctx context.Context, _ string, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	r.mu.Lock()
	r.params = append(r.params, p)
	fn := r.fetchFn
	r.mu.Unlock()
	select {
	case r.entered <- struct{}{}:
	default:
	}
	if fn != nil {
		return fn(ctx, p)
	}
	return wsext.HistoryFetchResult{}, nil
}

func (r *bfRuntime) BlobFetch(context.Context, string, string, string) (wsext.BlobFetchResult, error) {
	return wsext.BlobFetchResult{}, nil
}

func (r *bfRuntime) setFetchFn(fn func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fetchFn = fn
}

func (r *bfRuntime) fetched() []wsext.HistoryFetchParams {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]wsext.HistoryFetchParams(nil), r.params...)
}

func (r *bfRuntime) callCount(method string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c == method {
			n++
		}
	}
	return n
}

func bfNext(cursor string, fetched int) wsext.HistoryFetchResult {
	return wsext.HistoryFetchResult{NextCursor: &cursor, Fetched: fetched}
}

func bfTerminal(fetched int) wsext.HistoryFetchResult {
	return wsext.HistoryFetchResult{Fetched: fetched}
}

type bfFixture struct {
	cache   *wsext.CacheStore
	archive *wsmailarchive.Store
	svc     *Service
	rt      *bfRuntime
	runner  *MailBackfillRunner
	folder  wsmailarchive.Folder
}

func newBfFixture(t *testing.T, rt *bfRuntime) *bfFixture {
	t.Helper()
	if rt == nil {
		rt = newBfRuntime()
	}
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive, err := wsmailarchive.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	svc := NewService(cache, rt, nil, Options{MailArchive: archive})
	runner := NewMailBackfillRunner(svc, archive, MailBackfillOptions{PageLimit: 2, MinInterval: -1})
	t.Cleanup(func() { _ = runner.Close(context.Background()) })
	folder := wsmailarchive.Folder{PluginID: mailTestPlugin, WorkspaceExtID: "w", FolderExtID: "inbox"}
	mailSearchFolder(t, cache, mailTestPlugin, "w", "inbox", "inbox")
	return &bfFixture{cache: cache, archive: archive, svc: svc, rt: rt, runner: runner, folder: folder}
}

func bfWaitStatus(t *testing.T, runner *MailBackfillRunner, folder wsmailarchive.Folder, what string, pred func(wsmailarchive.MailBackfillState) bool) wsmailarchive.MailBackfillState {
	t.Helper()
	var last wsmailarchive.MailBackfillState
	var found bool
	wstestutil.Wait(t, what, func() (bool, string) {
		st, ok, err := runner.Status(context.Background(), folder)
		last, found = st, ok
		if err != nil {
			return false, err.Error()
		}
		return ok && pred(st), "status=" + st.Status + " cursor=" + st.OldestCursor
	})
	if !found {
		t.Fatalf("waiting for %s: row not found", what)
	}
	return last
}

func bfWaitIdle(t *testing.T, runner *MailBackfillRunner) {
	t.Helper()
	wstestutil.Wait(t, "backfill worker idle", func() (bool, string) {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		return runner.inFlight == nil && len(runner.queue) == 0, "worker busy"
	})
}

func bfCursors(params []wsext.HistoryFetchParams) []string {
	out := make([]string, len(params))
	for i, p := range params {
		out[i] = p.Cursor
	}
	return out
}

func TestBackfillRunnerPagesToCompletionWithExactCursors(t *testing.T) {
	fx := newBfFixture(t, nil)
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.WorkspaceID != "w" || p.ConversationExtID != "inbox" || p.Direction != "older" || p.Limit != 2 {
			t.Errorf("fetch params = %+v, want w/inbox older limit 2", p)
		}
		switch p.Cursor {
		case "":
			// Leading-space cursor must be preserved byte-exact end to end.
			return bfNext(" c1", 2), nil
		case " c1":
			return bfTerminal(3), nil
		default:
			t.Errorf("unexpected cursor %q", p.Cursor)
			return bfTerminal(0), nil
		}
	})

	st, err := fx.runner.Start(context.Background(), fx.folder)
	if err != nil || st.Status != wsmailarchive.BackfillStatusRunning {
		t.Fatalf("Start = %+v err=%v, want running", st, err)
	}
	st = bfWaitStatus(t, fx.runner, fx.folder, "backfill completed", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 5 || st.OldestCursor != " c1" {
		t.Fatalf("completed = %+v, want fetched 5 cursor %q (terminal count in same CAS)", st, " c1")
	}
	bfWaitIdle(t, fx.runner)
	params := fx.rt.fetched()
	if got := bfCursors(params); len(got) != 2 || got[0] != "" || got[1] != " c1" {
		t.Fatalf("fetch cursors = %q, want [%q %q]", got, "", " c1")
	}
}

func TestBackfillRunnerRetryAfterFailureKeepsCursor(t *testing.T) {
	fx := newBfFixture(t, nil)
	var calls atomic.Int32
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if calls.Add(1) == 1 {
			return wsext.HistoryFetchResult{}, errors.New("adapter exploded")
		}
		switch p.Cursor {
		case "":
			return bfNext("c1", 1), nil
		default:
			return bfTerminal(1), nil
		}
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	st := bfWaitStatus(t, fx.runner, fx.folder, "backfill errored", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusError
	})
	if st.OldestCursor != "" || st.FetchedCount != 0 || !strings.Contains(st.LastError, "adapter exploded") {
		t.Fatalf("errored = %+v, want unmoved cursor with reason", st)
	}
	bfWaitIdle(t, fx.runner)
	if n := len(fx.rt.fetched()); n != 1 {
		t.Fatalf("fetches before retry = %d, want 1 (no hot retry loop)", n)
	}

	if _, err := fx.runner.Resume(context.Background(), fx.folder); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	st = bfWaitStatus(t, fx.runner, fx.folder, "backfill completed after retry", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 2 {
		t.Fatalf("completed = %+v, want fetched 2", st)
	}
	if got := bfCursors(fx.rt.fetched()); len(got) != 3 || got[0] != "" || got[1] != "" || got[2] != "c1" {
		t.Fatalf("fetch cursors = %q, want failed page replayed [%q %q c1]", got, "", "")
	}
}

func TestBackfillRunnerResumeRunningAfterCheckpointRestart(t *testing.T) {
	fx := newBfFixture(t, nil)
	var c1Calls atomic.Int32
	fx.rt.setFetchFn(func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		switch p.Cursor {
		case "":
			return bfNext("c1", 2), nil
		case "c1":
			if c1Calls.Add(1) == 1 {
				// First post-checkpoint fetch is interrupted by Close.
				<-ctx.Done()
				return wsext.HistoryFetchResult{}, ctx.Err()
			}
			return bfTerminal(1), nil
		default:
			return bfTerminal(0), nil
		}
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	bfWaitStatus(t, fx.runner, fx.folder, "first page checkpointed", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusRunning && s.OldestCursor == "c1" && s.FetchedCount == 2
	})
	wstestutil.Wait(t, "second page fetch entered", func() (bool, string) {
		return len(fx.rt.fetched()) >= 2, "fetches pending"
	})
	// Simulate daemon shutdown/crash after the checkpoint: the runner is
	// closed (worker joined) while page 2 is in flight.
	if err := fx.runner.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st, found, err := fx.runner.Status(context.Background(), fx.folder)
	if err != nil || !found || st.Status != wsmailarchive.BackfillStatusRunning || st.OldestCursor != "c1" || st.FetchedCount != 2 {
		t.Fatalf("after close = %+v found=%v err=%v, want durable running at c1", st, found, err)
	}

	runner2 := NewMailBackfillRunner(fx.svc, fx.archive, MailBackfillOptions{PageLimit: 2, MinInterval: -1})
	t.Cleanup(func() { _ = runner2.Close(context.Background()) })
	resumed, err := runner2.ResumeRunning(context.Background())
	if err != nil || len(resumed) != 1 {
		t.Fatalf("ResumeRunning = %v err=%v, want 1 resumed", resumed, err)
	}
	st = bfWaitStatus(t, runner2, fx.folder, "backfill completed after restart", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 3 {
		t.Fatalf("completed = %+v, want fetched 3", st)
	}
	// Page 1 is never re-fetched; only the interrupted page 2 replays.
	if got := bfCursors(fx.rt.fetched()); len(got) != 3 || got[0] != "" || got[1] != "c1" || got[2] != "c1" {
		t.Fatalf("fetch cursors = %q, want [%q c1 c1]", got, "")
	}
}

func TestBackfillRunnerCancelBeforeCheckpointReplaysOnRestart(t *testing.T) {
	fx := newBfFixture(t, nil)
	var calls atomic.Int32
	fx.rt.setFetchFn(func(ctx context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return wsext.HistoryFetchResult{}, ctx.Err()
		}
		return bfTerminal(2), nil
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "first fetch entered", fx.rt.entered)
	if err := fx.runner.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st, found, err := fx.runner.Status(context.Background(), fx.folder)
	if err != nil || !found || st.Status != wsmailarchive.BackfillStatusRunning || st.OldestCursor != "" || st.FetchedCount != 0 {
		t.Fatalf("after cancel = %+v found=%v err=%v, want running unmoved", st, found, err)
	}

	runner2 := NewMailBackfillRunner(fx.svc, fx.archive, MailBackfillOptions{PageLimit: 2, MinInterval: -1})
	t.Cleanup(func() { _ = runner2.Close(context.Background()) })
	if _, err := runner2.ResumeRunning(context.Background()); err != nil {
		t.Fatalf("ResumeRunning: %v", err)
	}
	st = bfWaitStatus(t, runner2, fx.folder, "backfill completed after restart", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 2 {
		t.Fatalf("completed = %+v, want fetched 2 (interrupted page counted once, at commit)", st)
	}
	if got := bfCursors(fx.rt.fetched()); len(got) != 2 || got[0] != "" || got[1] != "" {
		t.Fatalf("fetch cursors = %q, want interrupted page replayed twice from [%q %q]", got, "", "")
	}
}

func TestBackfillRunnerPauseDuringInflightFetchPreservesPause(t *testing.T) {
	fx := newBfFixture(t, nil)
	release := make(chan struct{})
	var calls atomic.Int32
	fx.rt.setFetchFn(func(_ context.Context, _ wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if calls.Add(1) == 1 {
			<-release
			return bfNext("c1", 5), nil
		}
		return bfTerminal(1), nil
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "fetch entered", fx.rt.entered)
	st, err := fx.runner.Pause(context.Background(), fx.folder)
	if err != nil || st.Status != wsmailarchive.BackfillStatusPaused {
		t.Fatalf("Pause = %+v err=%v, want paused", st, err)
	}
	close(release)
	bfWaitIdle(t, fx.runner)

	st, found, err := fx.runner.Status(context.Background(), fx.folder)
	if err != nil || !found || st.Status != wsmailarchive.BackfillStatusPaused || st.OldestCursor != "" || st.FetchedCount != 0 {
		t.Fatalf("after in-flight release = %+v found=%v err=%v, want pause preserved unmoved uncounted", st, found, err)
	}
	if n := len(fx.rt.fetched()); n != 1 {
		t.Fatalf("fetches = %d, want exactly the one in-flight page", n)
	}

	if _, err := fx.runner.Resume(context.Background(), fx.folder); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	st = bfWaitStatus(t, fx.runner, fx.folder, "backfill completed after resume", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 1 {
		t.Fatalf("completed = %+v, want fetched 1 (discarded page never counted)", st)
	}
}

// TestBackfillRunnerRapidResumeDiscardsStaleInflightPage is the ABA
// regression: Pause AND Resume both complete while the first fetch is
// still blocked, so the folder is running again at the same cursor
// when the stale page returns. Its checkpoint, completion, or error
// must still be discarded (generation invalidated by the pause), the
// resumed generation's queued page must replay the same cursor, and
// the stale page must never be counted. This is deterministic: the
// resume fully returns before release, so the overlap is established
// by construction, not by scheduler luck. It complements
// TestBackfillRunnerPauseDuringInflightFetchPreservesPause, which
// waits for worker idle before resuming (the plain CAS-lost replay).
func TestBackfillRunnerRapidResumeDiscardsStaleInflightPage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		first func() (wsext.HistoryFetchResult, error)
	}{
		{
			name: "stale success does not checkpoint",
			first: func() (wsext.HistoryFetchResult, error) {
				return bfNext("c1", 5), nil
			},
		},
		{
			name: "stale error does not fail resumed generation",
			first: func() (wsext.HistoryFetchResult, error) {
				return wsext.HistoryFetchResult{}, errors.New("adapter exploded")
			},
		},
		{
			name: "stale terminal does not complete resumed generation",
			first: func() (wsext.HistoryFetchResult, error) {
				return bfTerminal(5), nil
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx := newBfFixture(t, nil)
			release := make(chan struct{})
			var calls atomic.Int32
			fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
				if calls.Add(1) == 1 {
					<-release
					return tt.first()
				}
				switch p.Cursor {
				case "":
					return bfNext("c1", 2), nil
				case "c1":
					return bfTerminal(1), nil
				default:
					return bfTerminal(0), nil
				}
			})

			if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "fetch entered", fx.rt.entered)
			st, err := fx.runner.Pause(context.Background(), fx.folder)
			if err != nil || st.Status != wsmailarchive.BackfillStatusPaused {
				t.Fatalf("Pause = %+v err=%v, want paused", st, err)
			}
			// Resume while the first fetch is STILL blocked: durable row
			// is running again at cursor "" and fresh work is queued
			// behind the stale in-flight page.
			st, err = fx.runner.Resume(context.Background(), fx.folder)
			if err != nil || st.Status != wsmailarchive.BackfillStatusRunning {
				t.Fatalf("Resume = %+v err=%v, want running", st, err)
			}
			close(release)

			st = bfWaitStatus(t, fx.runner, fx.folder, "backfill completed after rapid resume", func(s wsmailarchive.MailBackfillState) bool {
				return s.Status == wsmailarchive.BackfillStatusCompleted
			})
			if st.FetchedCount != 3 || st.OldestCursor != "c1" {
				t.Fatalf("completed = %+v, want fetched 3 at c1 (stale page never counted)", st)
			}
			bfWaitIdle(t, fx.runner)
			if got := bfCursors(fx.rt.fetched()); len(got) != 3 || got[0] != "" || got[1] != "" || got[2] != "c1" {
				t.Fatalf("fetch cursors = %q, want stale page replayed [%q %q c1]", got, "", "")
			}
		})
	}
}

// TestBackfillRunnerPauseAfterRapidResumeRemainsPausedUntilResume
// covers the queue-cleanup side of the same interleaving: a second
// Pause landing after a rapid Resume removes the resumed
// generation's queued work (the pause is the later intent), the stale
// in-flight page settles as a drop, and a later Resume still replays
// the page exactly once at commit.
func TestBackfillRunnerPauseAfterRapidResumeRemainsPausedUntilResume(t *testing.T) {
	fx := newBfFixture(t, nil)
	release := make(chan struct{})
	var calls atomic.Int32
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if calls.Add(1) == 1 {
			<-release
			return bfNext("c1", 5), nil
		}
		switch p.Cursor {
		case "":
			return bfNext("c1", 2), nil
		case "c1":
			return bfTerminal(1), nil
		default:
			return bfTerminal(0), nil
		}
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "fetch entered", fx.rt.entered)
	if _, err := fx.runner.Pause(context.Background(), fx.folder); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := fx.runner.Resume(context.Background(), fx.folder); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	st, err := fx.runner.Pause(context.Background(), fx.folder)
	if err != nil || st.Status != wsmailarchive.BackfillStatusPaused {
		t.Fatalf("second Pause = %+v err=%v, want paused", st, err)
	}
	close(release)
	bfWaitIdle(t, fx.runner)

	st, found, err := fx.runner.Status(context.Background(), fx.folder)
	if err != nil || !found || st.Status != wsmailarchive.BackfillStatusPaused || st.OldestCursor != "" || st.FetchedCount != 0 {
		t.Fatalf("after stale release = %+v found=%v err=%v, want pause preserved unmoved uncounted", st, found, err)
	}
	if n := len(fx.rt.fetched()); n != 1 {
		t.Fatalf("fetches = %d, want exactly the one stale in-flight page", n)
	}

	if _, err := fx.runner.Resume(context.Background(), fx.folder); err != nil {
		t.Fatalf("second Resume: %v", err)
	}
	st = bfWaitStatus(t, fx.runner, fx.folder, "backfill completed after second resume", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 3 {
		t.Fatalf("completed = %+v, want fetched 3 (only the replay counted)", st)
	}
	if got := bfCursors(fx.rt.fetched()); len(got) != 3 || got[0] != "" || got[1] != "" || got[2] != "c1" {
		t.Fatalf("fetch cursors = %q, want stale page replayed [%q %q c1]", got, "", "")
	}
}

func TestBackfillRunnerRepeatedCursorStopsUncounted(t *testing.T) {
	fx := newBfFixture(t, nil)
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.Cursor == "" {
			return bfNext("c1", 2), nil
		}
		return bfNext("c1", 7), nil
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	st := bfWaitStatus(t, fx.runner, fx.folder, "repeated cursor errored", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusError
	})
	if st.OldestCursor != "c1" || st.FetchedCount != 2 || !strings.Contains(st.LastError, "repeated") {
		t.Fatalf("errored = %+v, want stuck at c1 fetched 2 with repeated-cursor reason", st)
	}
	bfWaitIdle(t, fx.runner)
	if got := bfCursors(fx.rt.fetched()); len(got) != 2 {
		t.Fatalf("fetch cursors = %q, want exactly 2 fetches (no loop)", got)
	}
}

func TestBackfillRunnerValidationFailuresNeverFetch(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(rt *bfRuntime)
		seed   func(t *testing.T, fx *bfFixture)
		want   error
	}{
		{
			name: "missing folder",
			seed: func(_ *testing.T, _ *bfFixture) {},
			want: ErrMailBackfillNotMailFolder,
		},
		{
			name: "disabled plugin",
			mutate: func(rt *bfRuntime) {
				rt.snap.Enabled = false
			},
			want: ErrMailBackfillUnavailable,
		},
		{
			name: "unregistered plugin",
			mutate: func(rt *bfRuntime) {
				rt.hasSnap = false
			},
			want: ErrMailBackfillUnavailable,
		},
		{
			name: "missing sync_backfill",
			mutate: func(rt *bfRuntime) {
				rt.snap.Capabilities = []string{"chat", "mail"}
			},
			want: ErrMailBackfillUnavailable,
		},
		{
			name: "missing mail",
			mutate: func(rt *bfRuntime) {
				rt.snap.Capabilities = []string{"chat", "sync_backfill"}
			},
			want: ErrMailBackfillUnavailable,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := newBfRuntime()
			if tt.mutate != nil {
				tt.mutate(rt)
			}
			fx := newBfFixture(t, rt)
			folder := fx.folder
			if tt.seed != nil {
				// The fixture already seeds "inbox"; subtests that
				// need a missing folder target a different ID instead.
				folder.FolderExtID = "ghost"
			}
			_, err := fx.runner.Start(context.Background(), folder)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Start err = %v, want %v", err, tt.want)
			}
			if n := len(rt.fetched()); n != 0 {
				t.Fatalf("fetches = %d, want 0 (never fetch unvalidated)", n)
			}
			if _, found, getErr := fx.runner.Status(context.Background(), folder); getErr != nil || found {
				t.Fatalf("Status found=%v err=%v, want no durable row from rejected Start", found, getErr)
			}
		})
	}

	t.Run("channel conversation is not a mail folder", func(t *testing.T) {
		fx := newBfFixture(t, nil)
		chatUpsert(t, fx.cache, mailTestPlugin, chatRecord("chat.conversation", "chan", map[string]any{
			"kind": "channel_public", "display_name": "chan",
		}))
		folder := fx.folder
		folder.FolderExtID = "chan"
		if _, err := fx.runner.Start(context.Background(), folder); !errors.Is(err, ErrMailBackfillNotMailFolder) {
			t.Fatalf("Start err = %v, want ErrMailBackfillNotMailFolder", err)
		}
		if n := len(fx.rt.fetched()); n != 0 {
			t.Fatalf("fetches = %d, want 0", n)
		}
	})

	t.Run("spaced folder is a distinct scope", func(t *testing.T) {
		fx := newBfFixture(t, nil)
		// Only " inbox" exists as a mail_folder (fixture seeded "inbox").
		plain := fx.folder
		if _, err := fx.runner.Start(context.Background(), plain); err != nil {
			t.Fatalf("Start plain inbox: %v", err)
		}
		// The spaced folder has no mail_folder row: no aliasing to plain.
		spaced := fx.folder
		spaced.FolderExtID = " inbox"
		if _, err := fx.runner.Start(context.Background(), spaced); !errors.Is(err, ErrMailBackfillNotMailFolder) {
			t.Fatalf("Start spaced err = %v, want ErrMailBackfillNotMailFolder", err)
		}
		if err := fx.runner.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestBackfillRunnerSpacedFolderExactScope(t *testing.T) {
	fx := newBfFixture(t, nil)
	mailSearchFolder(t, fx.cache, mailTestPlugin, "w", " inbox", "inbox")
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.ConversationExtID != " inbox" {
			t.Errorf("fetch conversation = %q, want exact %q", p.ConversationExtID, " inbox")
		}
		return bfTerminal(4), nil
	})
	spaced := fx.folder
	spaced.FolderExtID = " inbox"
	if _, err := fx.runner.Start(context.Background(), spaced); err != nil {
		t.Fatalf("Start spaced: %v", err)
	}
	st := bfWaitStatus(t, fx.runner, spaced, "spaced backfill completed", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if st.FetchedCount != 4 || st.FolderExtID != " inbox" {
		t.Fatalf("completed = %+v, want spaced folder fetched 4", st)
	}
	if _, found, err := fx.runner.Status(context.Background(), fx.folder); err != nil || found {
		t.Fatalf("plain inbox Status found=%v err=%v, want untouched absence", found, err)
	}
}

func TestBackfillRunnerRoundRobinFairness(t *testing.T) {
	fx := newBfFixture(t, nil)
	mailSearchFolder(t, fx.cache, mailTestPlugin, "w", "sent", "sent")
	releaseInbox := make(chan struct{})
	var inboxFirst atomic.Int32
	fx.rt.setFetchFn(func(_ context.Context, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		if p.ConversationExtID == "inbox" && p.Cursor == "" && inboxFirst.Add(1) == 1 {
			<-releaseInbox
			return bfNext("c1", 1), nil
		}
		if p.Cursor == "" {
			return bfNext("c1", 1), nil
		}
		return bfTerminal(1), nil
	})

	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "inbox first fetch entered", fx.rt.entered)
	sent := fx.folder
	sent.FolderExtID = "sent"
	if _, err := fx.runner.Start(context.Background(), sent); err != nil {
		t.Fatalf("Start sent: %v", err)
	}
	close(releaseInbox)

	bfWaitStatus(t, fx.runner, fx.folder, "inbox completed", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	bfWaitStatus(t, fx.runner, sent, "sent completed", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	params := fx.rt.fetched()
	var order []string
	for _, p := range params {
		order = append(order, p.ConversationExtID+"/"+p.Cursor)
	}
	want := []string{"inbox/", "sent/", "inbox/c1", "sent/c1"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("fetch order = %v, want round-robin %v", order, want)
	}
}

func TestBackfillRunnerDeferredCapsPingTargetOnce(t *testing.T) {
	rt := newBfRuntime()
	rt.snap.Running = false
	rt.snap.Capabilities = nil
	rt.pingCaps = CapabilityNames()
	fx := newBfFixture(t, rt)
	fx.rt.setFetchFn(func(_ context.Context, _ wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
		return bfTerminal(1), nil
	})
	if _, err := fx.runner.Start(context.Background(), fx.folder); err != nil {
		t.Fatalf("Start with unknown caps (deferred): %v", err)
	}
	bfWaitStatus(t, fx.runner, fx.folder, "backfill completed", func(s wsmailarchive.MailBackfillState) bool {
		return s.Status == wsmailarchive.BackfillStatusCompleted
	})
	if n := rt.callCount(wsext.MethodExtPing); n != 1 {
		t.Fatalf("ext/ping calls = %d, want exactly 1 for the target plugin at fetch time", n)
	}
}

func TestBackfillRunnerConstructionAndResumeRunningLaunchNothing(t *testing.T) {
	fx := newBfFixture(t, nil)
	resumed, err := fx.runner.ResumeRunning(context.Background())
	if err != nil || len(resumed) != 0 {
		t.Fatalf("ResumeRunning = %v err=%v, want empty", resumed, err)
	}
	if n := len(fx.rt.fetched()); n != 0 {
		t.Fatalf("fetches = %d, want 0", n)
	}
	if n := rtCalls(fx.rt); n != 0 {
		t.Fatalf("adapter calls = %d, want 0 (no eager launch)", n)
	}
	fx.runner.mu.Lock()
	started := fx.runner.workerDone != nil
	fx.runner.mu.Unlock()
	if started {
		t.Fatal("worker started without Start/Resume/enqueue")
	}
}

func rtCalls(rt *bfRuntime) int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.calls)
}

func TestBackfillRunnerNilDepsFailClosed(t *testing.T) {
	runner := NewMailBackfillRunner(nil, nil, MailBackfillOptions{})
	folder := wsmailarchive.Folder{PluginID: mailTestPlugin, WorkspaceExtID: "w", FolderExtID: "inbox"}
	if _, err := runner.Start(context.Background(), folder); !errors.Is(err, ErrMailBackfillUnavailable) {
		t.Fatalf("Start err = %v, want ErrMailBackfillUnavailable", err)
	}
	if _, err := runner.ResumeRunning(context.Background()); !errors.Is(err, ErrMailBackfillUnavailable) {
		t.Fatalf("ResumeRunning err = %v, want ErrMailBackfillUnavailable", err)
	}
	if err := runner.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := runner.Start(context.Background(), folder); !errors.Is(err, ErrMailBackfillUnavailable) {
		t.Fatalf("Start after Close err = %v, want unavailable (nil deps checked first)", err)
	}
}

func TestBackfillRunnerStartAfterCloseRejected(t *testing.T) {
	fx := newBfFixture(t, nil)
	if err := fx.runner.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.runner.Start(context.Background(), fx.folder); !errors.Is(err, ErrMailBackfillClosed) {
		t.Fatalf("Start after Close err = %v, want ErrMailBackfillClosed", err)
	}
	if err := fx.runner.Close(context.Background()); err != nil {
		t.Fatalf("second Close err = %v, want idempotent nil", err)
	}
}
