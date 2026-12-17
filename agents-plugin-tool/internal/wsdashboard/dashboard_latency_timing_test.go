//go:build timing

package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestDashboardLatencyTrace measures handler wall time in process, excluding
// socket delivery. Compare runs on the same host with -count=1 -v. No SLA.
func TestDashboardLatencyTrace(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	for _, key := range []string{
		"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
		"XDG_DATA_HOME", "WS_CACHE_HOME", "TMPDIR", "TEMP", "TMP", "WS_SHARD_LOG_DIR",
	} {
		t.Setenv(key, home)
	}
	for _, key := range []string{
		"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "GH_CONFIG_DIR",
		"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "KUBECONFIG",
	} {
		t.Setenv(key, "")
	}
	t.Logf("host=%s/%s go=%s transport=httptest.ResponseRecorder", runtime.GOOS, runtime.GOARCH, runtime.Version())
	t.Run("fragment-cancel", traceCancelledFragment)
	t.Run("usage-cold", traceColdUsage)
	t.Run("git-marks", traceGitMarks)
}

// No listener, startup probes or background Git watcher. The published
// session is visible to both the switch reader and Git admission.
func latencyDaemon(t *testing.T, project string) *Daemon {
	t.Helper()
	stats := &streamStats{}
	d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats),
		snapshots: &SnapshotCache{}, entries: newEntryCache(), harnesses: testHarnessTraits()}
	d.cache = newPageCache(d.broker, stats)
	d.index = NewIndex(IndexOptions{Dir: d.dir})
	t.Cleanup(d.index.Close)
	session := liveSession("livesession", project, time.Now())
	session.HasBoard = false
	d.index.sessions[session.ReplyID] = &indexEntry{session: session}
	d.index.publishRowsForTest()
	return d
}

// Keep the dependency gated across a fixed amount of synthetic work. The
// channel ordering is the observation. Neither the hold nor the handler's
// elapsed time estimates a production render or provider round trip.
func traceGatedHandler(t *testing.T, entered <-chan struct{}, release func(), handler func()) {
	t.Helper()
	done := make(chan struct{})
	var elapsed time.Duration
	defer func() {
		release()
		wstestutil.WaitSignal(t, "handler joined", done)
	}()
	go func() {
		start := time.Now()
		handler()
		elapsed = time.Since(start)
		close(done)
	}()
	wstestutil.WaitSignal(t, "handler reached dependency", entered)
	start := time.Now()
	var block [64 << 10]byte
	h := sha256.New()
	for range 512 {
		h.Write(block[:])
	}
	before := false
	select {
	case <-done:
		before = true
	default:
	}
	hold := time.Since(start)
	release()
	wstestutil.WaitSignal(t, "handler returned", done)
	t.Logf("handler=%v returned_before_release=%t synthetic_hold=%v workload=sha256-32MiB", elapsed, before, hold)
}

func traceCancelledFragment(t *testing.T) {
	d := latencyDaemon(t, t.TempDir())
	if _, err := loadDashboardAssets(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/s/livesession/fragment", nil).WithContext(ctx)
	lang, _ := requestLang(req)
	src := d.sessionPageSource("livesession", lang, requestTheme(req))
	p := d.cache.acquire(src.key)
	defer d.cache.release(src.key, p)

	// Another viewer owns the real shared render. Cancel only the switch
	// waiter, at its flight boundary, and let the producer finish normally.
	entered, release, published := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	render := src.render
	src.render = func(prev *liveRender) pageRender {
		close(entered)
		<-release
		return render(prev)
	}
	cancelled := make(chan struct{})
	var at, returned time.Time
	d.cache.onFlightWait = sync.OnceFunc(func() {
		at = time.Now()
		cancel()
		close(cancelled)
	})
	var producer pageRender
	go func() {
		producer, _ = d.cache.get(p, src, false)
		close(published)
	}()
	defer func() {
		unblock()
		wstestutil.WaitSignal(t, "producer joined", published)
	}()
	wstestutil.WaitSignal(t, "producer owns render", entered)
	w := httptest.NewRecorder()
	traceGatedHandler(t, cancelled, unblock, func() {
		d.handleSessionFragment(w, req, "livesession")
		returned = time.Now()
	})
	wstestutil.WaitSignal(t, "producer published", published)
	if w.Code != http.StatusOK && w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected fragment status %d", w.Code)
	}
	if !producer.ok || producer.err != nil || producer.regions == nil {
		t.Fatalf("shared producer failed: %v / %v", producer.err, producer.assetErr)
	}
	t.Logf("GET %s assets=warm session=live/no-board cancel_to_return=%v status=%d body_bytes=%d renders=%d Server-Timing=%s",
		req.URL.Path, returned.Sub(at), w.Code, w.Body.Len(), d.stats.SessionRenders.Load(), w.Header().Get("Server-Timing"))
}

func traceColdUsage(t *testing.T) {
	s := usageTestStore(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	defer s.close(ctx)
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls atomic.Int32
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(weeklyUsageBody))}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	d := &Daemon{planUsage: s}
	req := httptest.NewRequest(http.MethodGet, "/rail/usage", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	traceGatedHandler(t, entered, unblock, func() { d.handlePlanUsage(w, req) })
	var body struct{ Entries []planUsageEntry }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Entries) != 1 || body.Entries[0].Harness != "codex" {
		t.Fatalf("cold usage: %d %s", w.Code, w.Body)
	}
	wstestutil.Wait(t, "fake Codex result published", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.gpt.Windows) == 1 && s.gpt.Windows[0].Percent == 41, s.gpt.Status
	})
	first := body.Entries[0]
	t.Logf("GET %s cache=cold fake_codex_probes=%d pending=%t windows=%d completed_percent=41", req.URL.Path, calls.Load(), first.Pending, len(first.Windows))
}

func traceGitMarks(t *testing.T) {
	// Ignore inherited worktree, index, config and trace destinations. Keep
	// setup out of Trace2 and put every trace outside the measured directory.
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := wstestutil.CanonicalTempDir(t)
	setupOverlayRepo(t, root)
	d := latencyDaemon(t, root)
	c := &d.fsGitMarks
	var seconds atomic.Int64
	c.now = func() time.Time { return time.Unix(seconds.Load(), 0) }
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	const path = "/s/livesession/fs/git-marks"
	t.Logf("GET %s viewer=local repo=setupOverlayRepo clock=fake Git=real/Trace2", path)
	for _, step := range []struct {
		state string
		sec   int64
	}{
		{"cold", 0}, {"warm", 0}, {"eligible-stale", 2},
		// Hard even if a background refresh republished at second two.
		{"hard", 5},
	} {
		seconds.Store(step.sec)
		if step.state == "eligible-stale" {
			// External edit, invisible until the next load. The hard read
			// must see it whether or not stale refresh was available.
			writeFile(t, filepath.Join(root, "external"), "new\n")
		}
		c.mu.Lock()
		before := maps.Clone(c.entries)
		c.mu.Unlock()
		trace := filepath.Join(t.TempDir(), "git.jsonl")
		writeFile(t, trace, "")
		t.Setenv("GIT_TRACE2_EVENT", filepath.ToSlash(trace))
		req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil).WithContext(ctx)
		req.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		start := time.Now()
		d.handleFSGitMarks(w, req, "livesession")
		elapsed := time.Since(start)

		// One key, one generation. Join any background work before reading
		// the trace or advancing the clock. Keep it out of handler time.
		c.mu.Lock()
		var done <-chan struct{}
		for _, flight := range c.flights {
			done = flight.done
		}
		c.mu.Unlock()
		if done != nil {
			wstestutil.WaitSignal(t, "Git refresh joined", done)
		}
		settled := time.Since(start)
		var a fsGitMarksAnswer
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil || !a.GitAllowed || !a.Repo || a.Marks["modified"].Status != "M" || !a.Marks["ignored.log"].Ignored {
			t.Fatalf("%s marks: %d %s", step.state, w.Code, w.Body)
		}
		external := a.Marks["external"].Status
		if step.state == "hard" && external != "U" {
			t.Fatal("hard read missed external change")
		}
		// Count keys lost across the request separately from updates to
		// the same key, including a hard expiry followed by a reload.
		c.mu.Lock()
		entries, bytes := len(c.entries), c.bytes
		evictions := 0
		for key := range before {
			if c.entries[key] == nil {
				evictions++
			}
		}
		c.mu.Unlock()
		n := traceGitStarts(t, trace)
		if (step.state == "cold" || step.state == "hard") && n == 0 {
			t.Fatalf("%s: no Git starts captured", step.state)
		}
		t.Logf("state=%s clock_s=%d handler=%v settled=%v refresh_in_flight_at_sample=%t git_processes=%d marks=%d external=%q cache_bytes=%d entries=%d evictions=%d",
			step.state, step.sec, elapsed, settled, done != nil, n, len(a.Marks), external, bytes, entries, evictions)
	}
}

func traceGitStarts(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	n := 0
	for {
		var event struct{ Event string }
		if err := decoder.Decode(&event); err == io.EOF {
			return n
		} else if err != nil {
			t.Fatal(err)
		}
		if event.Event == "start" {
			n++
		}
	}
}
