package wsdashboard

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type lockEventCounts struct{ Held, Live, Queued, Remote int }
type lockEventView struct {
	Revision uint64
	Counts   lockEventCounts
}

func nextLocksEvent(t *testing.T, events <-chan sseEvent, above uint64, initial bool) lockEventView {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 10*time.Second)))
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("rail stream closed")
			}
			if ev.name != "locks" {
				continue
			}
			var v struct {
				Revision                   uint64 `json:"rev"`
				Held, Live, Queued, Remote int
			}
			if err := json.Unmarshal([]byte(ev.data), &v); err != nil {
				t.Fatal(err)
			}
			if initial || v.Revision > above {
				var keys map[string]any
				_ = json.Unmarshal([]byte(ev.data), &keys)
				if len(keys) != 5 {
					t.Fatal("unexpected locks event fields", ev.data)
				}
				return lockEventView{Revision: v.Revision, Counts: lockEventCounts{Held: v.Held, Live: v.Live, Queued: v.Queued, Remote: v.Remote}}
			}
		case <-timer.C:
			t.Fatal("missing locks event")
		}
	}
}

func TestLockHistoryRailInsertAndEnrichmentWithoutGET(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := startPageFixture(t)
	f.d.SetLockService(wakeLockService{p})
	h, err := wslockhistory.Open(filepath.Join(t.TempDir(), wslockhistory.StoreName), wslockhistory.WithOnChange(f.d.LockHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	f.d.SetLockHistory(h)
	events := openSSE(t, f.base+"/rail/events")
	first := nextLocksEvent(t, events, 0, true)
	w := releaseLockWake(t, f.d, fmtLockWake(uuid.NewString(), "released", ",\"exit_code\":0"))
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	inserted := nextLocksEvent(t, events, first.Revision, false)
	ops := h.Ops()
	w = releaseLockWake(t, f.d, fmtLockWake(h.Snapshot().Entries[0].AttemptID, "released", ",\"outcome\":\"fenced\""))
	if w.Code != 204 || h.Ops() != ops+1 {
		t.Fatal(w.Code, h.Ops())
	}
	nextLocksEvent(t, events, inserted.Revision, false)
}

func TestLockWakeAloneAndDroppedWakeRailFallback(t *testing.T) {
	root := t.TempDir()
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := startPageFixture(t)
	f.d.SetLockService(wakeLockService{p})
	events := openSSE(t, f.base+"/rail/events")
	first := nextLocksEvent(t, events, 0, true)
	domain, _ := publishDashboardHolder(t, root, "heavy")
	// This controller has no hosted job and sends only endpoint bearer auth.
	body, _ := json.Marshal(LockWakeBody{Domain: domain.Identity().Domain, Lane: "heavy", Event: "held"})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, strings.NewReader(string(body)))
	req.RemoteAddr = "127.0.0.1:12"
	req.Header.Set("Authorization", "Bearer "+f.d.Endpoint().Token)
	out := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(out, req)
	if out.Code != 204 {
		t.Fatal(out.Code, out.Body.String())
	}
	woken := nextLocksEvent(t, events, first.Revision, false)
	if woken.Counts.Held != 1 || woken.Counts.Live != 1 {
		t.Fatal(woken)
	}
	// Publishing without a wake leaves the cached revision untouched.
	_, _ = publishDashboardHolder(t, root, "light")
	if p.Revision() != woken.Revision {
		t.Fatal("publication polled behind the stream")
	}
	beforeHUD := f.d.execRev.Load()
	out = lockRequest(f.d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	var v locksView
	if err := json.Unmarshal(out.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if out.Code != 200 || len(v.Active) != 2 || v.Summary.Active != 2 || v.Revision <= woken.Revision {
		t.Fatal(out.Code, out.Body.String())
	}
	fallback := nextLocksEvent(t, events, woken.Revision, false)
	if fallback.Counts.Held != 2 || f.d.execRev.Load() <= beforeHUD {
		t.Fatal(fallback, "HUD was not invalidated")
	}
}

func TestLockRailStreamIdleTouchesNoFiles(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := startPageFixture(t)
	d := f.d
	d.SetLockService(wakeLockService{p})
	events := openSSE(t, f.base+"/rail/events")
	nextLocksEvent(t, events, 0, true)
	d.index.Settle()
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/rail/events", nil)
	w := httptest.NewRecorder()
	sink := newSSESink(w, r, w)
	stream := d.newLockStream(true)
	if !stream.send(sink) {
		t.Fatal("initial send")
	}
	size := w.Body.Len()
	wake := stream.wake()
	before := wsstate.FileIOCounters()["file_io_total"]
	// The initial send established the open subscription. Re-entering the
	// idle sender must read only memory, retain the same wake, and send nothing.
	for i := 0; i < 1000; i++ {
		if !stream.send(sink) || stream.wake() != wake {
			t.Fatal("idle watch changed")
		}
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - before; ops != 0 {
		t.Fatal("idle file operations", ops)
	}
	if w.Body.Len() != size {
		t.Fatal("idle stream emitted duplicate revision")
	}
	select {
	case <-wake:
		t.Fatal("idle watch ready")
	default:
	}
	t.Log("1000 idle SSE summary reads: 0 instrumented file operations, 0 events")
	// Suppressed rail streams never subscribe or emit, including after changes.
	hidden := d.newLockStream(false)
	remote := uuid.NewString()
	p.Track(remote, execjob.LockMeta{ExecID: "exec_remote", Lane: "heavy", Profile: "build"})
	if !hidden.send(sink) || hidden.wake() != nil || w.Body.Len() != size {
		t.Fatal("nonlocal lock event leaked")
	}
	if err = p.Close(); err != nil {
		t.Fatal(err)
	}
	if !stream.send(sink) || stream.wake() != nil {
		t.Fatal("closed projector retained a ready channel")
	}
}

// A rail SSE opened before SetLockService binds automatically once the service
// is installed, and delivers both the initial summary and later lock updates.
func TestLockStreamRebindsWhenOpenedBeforeSetLockService(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := startPageFixture(t)
	events := openSSE(t, f.base+"/rail/events")
	wstestutil.Wait(t, "rail stream registered lockService watcher", func() (bool, string) {
		f.d.lockServiceMu.Lock()
		defer f.d.lockServiceMu.Unlock()
		return f.d.lockServiceCh != nil, "lockServiceCh still nil"
	})
	f.d.SetLockService(wakeLockService{p})
	first := nextLocksEvent(t, events, 0, true)
	if first.Counts.Live != 0 || first.Counts.Held != 0 {
		t.Fatalf("unexpected initial counts before Track: %+v", first)
	}
	p.Track(uuid.NewString(), execjob.LockMeta{ExecID: "exec_rebind", Lane: "heavy", Profile: "build"})
	live := nextLocksEvent(t, events, first.Revision, false)
	if live.Counts.Remote != 1 {
		t.Fatalf("expected remote count 1 after Track, got %+v", live)
	}
}

type delayedProjectorLockService struct {
	p          atomic.Pointer[wslockview.Projector]
	sawNilOnce sync.Once
	sawNil     chan struct{}
}

func (s *delayedProjectorLockService) LockProjection() *wslockview.Projector {
	p := s.p.Load()
	if p == nil && s.sawNil != nil {
		s.sawNilOnce.Do(func() { close(s.sawNil) })
	}
	return p
}
func (s *delayedProjectorLockService) RemoteFence(context.Context, string, string, string) error {
	return nil
}
func (s *delayedProjectorLockService) RemoteSnapshot(context.Context, string, string) (json.RawMessage, error) {
	return nil, nil
}

// A rail SSE opened after SetLockService while LockProjection is still nil
// wakes when the projector is published, delivering initial and subsequent
// lock events without reloading the stream.
func TestLockStreamWakesWhenNilProjectorPublishes(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := startPageFixture(t)
	svc := &delayedProjectorLockService{sawNil: make(chan struct{})}
	f.d.SetLockService(svc)
	events := openSSE(t, f.base+"/rail/events")
	wstestutil.WaitSignal(t, "rail stream observed installed service nil projector", svc.sawNil)
	wstestutil.Wait(t, "rail stream armed lockService watcher", func() (bool, string) {
		f.d.lockServiceMu.Lock()
		defer f.d.lockServiceMu.Unlock()
		return f.d.lockServiceCh != nil, "lockServiceCh still nil"
	})
	svc.p.Store(p)
	f.d.LockServiceChanged()
	first := nextLocksEvent(t, events, 0, true)
	if first.Counts.Live != 0 || first.Counts.Held != 0 {
		t.Fatalf("unexpected initial counts before Track: %+v", first)
	}
	p.Track(uuid.NewString(), execjob.LockMeta{ExecID: "exec_late_pub", Lane: "heavy", Profile: "build"})
	live := nextLocksEvent(t, events, first.Revision, false)
	if live.Counts.Remote != 1 {
		t.Fatalf("expected remote count 1 after Track, got %+v", live)
	}
}

// Local shell pages render #locks-trigger cleanly during startup before
// SetLockService, while non-local LAN viewers never receive the trigger.
func TestShellRendersLocksTriggerBeforeSetLockService(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.LAN = true
		o.bindHost = "127.0.0.1"
	})
	code, shell := get(t, f.base+"/s/livesession")
	if code != http.StatusOK {
		t.Fatalf("local shell status = %d, want 200", code)
	}
	if !strings.Contains(shell, `<button type="button" class="lk-trigger" id="locks-trigger" data-state="idle"`) {
		t.Fatalf("local shell before SetLockService omitted #locks-trigger")
	}
	// The capsule splits into a local and a remote chip; each carries its own
	// numeric count and the local one keeps the legacy #lk-pill-label hook.
	for _, want := range []string{
		`<span class="lk-chip local" data-side="local" data-busy="false">`,
		`<span class="lk-chip remote" data-side="remote" data-busy="false">`,
		`<span class="lk-n" id="lk-pill-label">0</span>`,
	} {
		if !strings.Contains(shell, want) {
			t.Fatalf("lock trigger did not render %q", want)
		}
	}
	for _, gone := range []string{`class="lk-label"`, `class="lk-dot"`, `>Lock 0<`} {
		if strings.Contains(shell, gone) {
			t.Fatalf("lock trigger still renders the retired %q", gone)
		}
	}
	if !strings.Contains(shell, `title="Execution locks (`) || !strings.Contains(shell, `aria-label="Execution locks"`) {
		t.Fatalf("lock trigger lost its accessible title and label")
	}
	lanToken, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	wLan := serve(f.d, viewer{peer: "192.0.2.8:7777", host: "dashboard.example", cookie: lanToken}, http.MethodGet, "/s/livesession", "")
	if wLan.Code != http.StatusOK {
		t.Fatalf("LAN shell status = %d, want 200", wLan.Code)
	}
	if strings.Contains(wLan.Body.String(), `id="locks-trigger"`) {
		t.Fatalf("non-local viewer shell HTML rendered #locks-trigger")
	}
}

// The same local and rail gate is applied before the sender is constructed.
func TestLockRailEventNotSentToLANOrSessionStream(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := startPageFixture(t, func(o *DaemonOptions) { o.LAN = true; o.bindHost = "127.0.0.1" })
	f.d.SetLockService(wakeLockService{p})
	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := authRequest(http.MethodGet, "/rail/events", "").WithContext(ctx)
	req.RemoteAddr = "192.0.2.8:9999"
	req.Host = "dashboard.example"
	req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	rec := &lockFlushRecorder{syncFlushRecorder: syncFlushRecorder{header: make(http.Header)}, flushed: make(chan struct{})}
	done := make(chan struct{})
	go func() { defer close(done); f.d.Handler().ServeHTTP(rec, req) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "LAN stream joined", done) }()
	wstestutil.WaitSignal(t, "LAN stream flushed initial state", rec.flushed)
	cancel()
	wstestutil.WaitSignal(t, "LAN stream ended", done)
	if strings.Contains(rec.snapshot(), "event: locks") {
		t.Fatal("LAN locks event leaked")
	}
	local := startPageFixture(t)
	local.d.SetLockService(wakeLockService{p})
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	req2 := authRequest(http.MethodGet, "/s/livesession/events", "").WithContext(ctx2)
	req2.AddCookie(authCookie(t, local.d))
	rec2 := &lockFlushRecorder{syncFlushRecorder: syncFlushRecorder{header: make(http.Header)}, flushed: make(chan struct{})}
	done2 := make(chan struct{})
	go func() { defer close(done2); local.d.Handler().ServeHTTP(rec2, req2) }()
	defer func() { cancel2(); wstestutil.WaitSignal(t, "session stream joined", done2) }()
	wstestutil.WaitSignal(t, "session stream flushed", rec2.flushed)
	cancel2()
	wstestutil.WaitSignal(t, "session stream ended", done2)
	if strings.Contains(rec2.snapshot(), "event: locks") {
		t.Fatal("session locks event leaked")
	}
}

type lockFlushRecorder struct {
	syncFlushRecorder
	flushed chan struct{}
}

func (r *lockFlushRecorder) Flush() {
	r.syncFlushRecorder.Flush()
	select {
	case <-r.flushed:
	default:
		close(r.flushed)
	}
}
