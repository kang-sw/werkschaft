package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The fixture serves real routes and browser guards, with only discovery,
// installer execution, login command resolution and the opener replaced.
type hiFixture struct {
	d             *Daemon
	h             http.Handler
	local, remote *http.Cookie
	mu            sync.Mutex
	status        map[string]HarnessBinaryStatus
	rescans       map[string]int
	order         []string
	rescan        func(context.Context, string)
	runs          atomic.Int32
}

type hiSupport struct{ f *hiFixture }

func (s hiSupport) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
func (s hiSupport) InvalidateChoices(name string) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.order = append(s.f.order, "invalidate:"+name)
}

func newHIFixture(t *testing.T) *hiFixture {
	t.Helper()
	f := &hiFixture{status: map[string]HarnessBinaryStatus{}, rescans: map[string]int{}}
	d := &Daemon{
		dir: wstestutil.CanonicalTempDir(t), log: io.Discard, lan: true,
		stop: make(chan struct{}), endpoint: Endpoint{Port: 43210},
		harnesses: HarnessTraitSet{},
	}
	f.d = d
	d.harnessInstallRun = func(context.Context, string, func(string)) string {
		f.runs.Add(1)
		return "install_failed"
	}
	d.harnessAuthCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "", nil, errors.New("offline fixture: no login command")
	}
	d.openSystem = func(string) error { t.Error("unexpected opener"); return nil }
	d.support = hiSupport{f}
	d.accountChangedHook = func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.order = append(f.order, "account")
	}
	for _, name := range []string{"claude", "codex", "agy", "pi"} {
		f.status[name] = HarnessBinaryStatus{
			BinaryPath:         filepath.Join(d.dir, "private", name),
			ConfiguredOverride: filepath.Join(d.dir, "override", name),
			BinarySource:       "override", Version: "1.2.3",
			DiscoveredBinaries: []HarnessBinaryCandidate{{Path: filepath.Join(d.dir, "candidate", name), Source: "path"}},
		}
		d.harnesses[name] = HarnessTraits{Binary: &HarnessBinaryTraits{
			Status: func() HarnessBinaryStatus {
				f.mu.Lock()
				defer f.mu.Unlock()
				return f.status[name]
			},
			Launch: func() (string, []string, error) { return "", nil, errors.New("offline fixture") },
			Rescan: func(ctx context.Context) {
				f.mu.Lock()
				f.rescans[name]++
				f.order = append(f.order, "rescan:"+name)
				run := f.rescan
				f.mu.Unlock()
				if run != nil {
					run(ctx, name)
				}
			},
		}}
	}
	// The remote sign-in traits the codex and claude registrations declare.
	codex, claude := d.harnesses["codex"], d.harnesses["claude"]
	codex.RemoteLoginMode = wscred.SlotLoginModeDeviceAuth
	claude.SuppressRemoteLoginBrowser = true
	d.harnesses["codex"], d.harnesses["claude"] = codex, claude
	f.local = authCookie(t, d)
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	f.remote = &http.Cookie{Name: lanTokenCookie, Value: token}
	f.h = d.Handler()
	t.Cleanup(func() {
		d.harnessInstalls.shutdown()
		d.harnessAuth.stop()
		wstestutil.Wait(t, "fake login joined", func() (bool, string) {
			d.harnessAuth.mu.Lock()
			defer d.harnessAuth.mu.Unlock()
			return d.harnessAuth.cancel == nil, "login cancellation pending"
		})
		d.updates.shutdown()
	})
	return f
}

func (f *hiFixture) request(method, path, body string, remote bool) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr, r.Host = "127.0.0.1:50000", "127.0.0.1:43210"
	cookie := f.local
	if remote {
		r.RemoteAddr, r.Host = "192.0.2.20:50000", "192.0.2.10:43210"
		cookie = f.remote
	}
	r.AddCookie(cookie)
	r.Header.Set("Origin", "http://"+r.Host)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Content-Type", "application/json")
	return r
}

func (f *hiFixture) do(method, path, body string, remote bool, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	r := f.request(method, path, body, remote)
	for _, mod := range mods {
		mod(r)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func hiJSON(t *testing.T, w *httptest.ResponseRecorder, code int, out any) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache policy = %q", w.Header().Get("Cache-Control"))
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

func hiError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var e struct {
		OK    bool
		Error struct{ Code string }
	}
	hiJSON(t, w, status, &e)
	if e.OK || e.Error.Code != code {
		t.Fatalf("error = %s, want %q", w.Body, code)
	}
}

func hiAccepted(t *testing.T, w *httptest.ResponseRecorder) harnessInstallAttempt {
	t.Helper()
	var e struct {
		OK   bool
		Data harnessInstallReply
	}
	hiJSON(t, w, http.StatusAccepted, &e)
	if !e.OK || e.Data.InstallAttempt.Attempt == "" {
		t.Fatalf("invalid install envelope: %s", w.Body)
	}
	return e.Data.InstallAttempt
}

func hiProvider(t *testing.T, f *hiFixture, name string) harnessAuthSnapshot {
	t.Helper()
	var payload struct{ Providers []harnessAuthSnapshot }
	hiJSON(t, f.do("GET", "/api/account/harness-auth/status", "", false), 200, &payload)
	for _, p := range payload.Providers {
		if p.Harness == name {
			return p
		}
	}
	t.Fatalf("missing provider %q", name)
	return harnessAuthSnapshot{}
}

func hiDone(t *testing.T, f *hiFixture, name string) <-chan struct{} {
	t.Helper()
	m := &f.d.harnessInstalls
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.attempts[name]
	if a == nil {
		t.Fatalf("missing attempt for %q", name)
	}
	return a.done
}

func hiTerminal(t *testing.T, f *hiFixture, name, state, reason string) harnessInstallAttempt {
	t.Helper()
	wstestutil.WaitSignal(t, "install and rescan joined", hiDone(t, f, name))
	p := hiProvider(t, f, name)
	if p.InstallAttempt == nil {
		t.Fatal("missing retained attempt")
	}
	a := *p.InstallAttempt
	if a.State != state || a.Reason != reason || a.ElapsedMS < 0 {
		t.Fatalf("terminal = %+v", a)
	}
	if f.d.harnessOps.running(name) != "" {
		t.Fatal("per-harness reservation retained")
	}
	return a
}

func TestHarnessInstallValidation(t *testing.T) {
	f := newHIFixture(t)
	for _, action := range []string{"install", "install/cancel"} {
		path := "/api/harness/claude/" + action
		for i, body := range []string{"", "null", "[]", "true", "1", "\"x\"", "{", "{}{}", "{} trailing",
			`{"command":"fixture"}`, `{"shell":"sh"}`, `{"harness":"codex"}`,
			`{"x":1,"x":2}`, `{"x":{"y":1}}`, strings.Repeat(" ", updatesRequestMax+1) + "{}"} {
			t.Run(fmt.Sprintf("%s/body_%d", action, i), func(t *testing.T) {
				hiError(t, f.do("POST", path, body, false), 400, "invalid_request")
			})
		}
		for _, method := range []string{"GET", "PUT", "PATCH", "DELETE", "HEAD"} {
			t.Run(action+"/"+method, func(t *testing.T) {
				w := f.do(method, path, "{}", false)
				hiJSON(t, w, 405, nil)
				if w.Header().Get("Allow") != "POST" {
					t.Fatal("missing method contract")
				}
			})
		}
	}
	for _, path := range []string{"/api/harness/unknown/install", "/api/harness/pi/install", "/api/harness/claude/install/extra", "/api/harness/claude/install/cancel/extra", "/api/harness/CLAUDE/install"} {
		hiError(t, f.do("POST", path, "{}", false), 404, "not_found")
	}
	hiError(t, f.do("POST", "/api/harness/claude/install/cancel", " \n {} \t", false), 409, "no_active_install")
	if f.runs.Load() != 0 {
		t.Fatal("rejected request ran installer")
	}
}

func TestHarnessInstallAuthorization(t *testing.T) {
	f := newHIFixture(t)
	for _, action := range []string{"install", "install/cancel"} {
		for _, tc := range []struct {
			name   string
			remote bool
			mod    func(*http.Request)
			status int
		}{
			{"LAN", true, nil, 404},
			{"LAN peer with loopback Host", true, func(r *http.Request) { r.Host = "localhost:43210"; r.Header.Set("Origin", "http://"+r.Host) }, 404},
			{"loopback peer with LAN Host", true, func(r *http.Request) { r.RemoteAddr = "127.0.0.1:50000" }, 404},
			{"missing cookie", false, func(r *http.Request) { r.Header.Del("Cookie") }, 401},
			{"LAN cookie locally", false, func(r *http.Request) { r.Header.Del("Cookie"); r.AddCookie(f.remote) }, 401},
			{"cross origin", false, func(r *http.Request) { r.Header.Set("Origin", "http://other.invalid") }, 403},
			{"missing origin", false, func(r *http.Request) { r.Header.Del("Origin") }, 403},
			{"opaque origin", false, func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
			{"duplicate origin", false, func(r *http.Request) { r.Header.Add("Origin", "http://"+r.Host) }, 403},
			{"cross site", false, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
			{"agent", false, func(r *http.Request) { *r = *r.WithContext(context.WithValue(r.Context(), daemonCurlKey{}, true)) }, 403},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				var mods []func(*http.Request)
				if tc.mod != nil {
					mods = append(mods, tc.mod)
				}
				hiJSON(t, f.do("POST", "/api/harness/claude/"+action, "{}", tc.remote, mods...), tc.status, nil)
			})
		}
		r := f.request("POST", "/api/harness/claude/"+action, "{}", false)
		r = r.WithContext(context.WithValue(r.Context(), daemonCurlKey{}, true))
		w := httptest.NewRecorder()
		f.d.handleHarnessRoute(w, r)
		hiError(t, w, 403, "forbidden")
	}
	if f.runs.Load() != 0 {
		t.Fatal("forbidden request ran installer")
	}
}

func TestHarnessInstallLifecycle(t *testing.T) {
	f := newHIFixture(t)
	entered, release, emitted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	f.d.harnessInstallRun = func(ctx context.Context, name string, emit func(string)) string {
		close(entered)
		emit("downloaded fixture\n")
		close(emitted)
		select {
		case <-release:
			return ""
		case <-ctx.Done():
			return "cancelled"
		}
	}
	ctx, cancel := wstestutil.ShortTimeoutContext(t, time.Millisecond)
	t.Cleanup(cancel)
	a := hiAccepted(t, f.do("POST", "/api/harness/claude/install", "{}", false, func(r *http.Request) { *r = *r.WithContext(ctx) }))
	if a.State != "starting" {
		t.Fatalf("initial state = %q", a.State)
	}
	wstestutil.WaitSignal(t, "runner entered", entered)
	wstestutil.WaitSignal(t, "incremental output", emitted)
	wstestutil.WaitSignal(t, "browser request expired", ctx.Done())
	if ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("request expiry=%v", ctx.Err())
	}
	p := hiProvider(t, f, "claude")
	if p.Install == nil || !p.Install.CanRun || p.Install.HostOS != runtime.GOOS || p.Install.Shell == "" || p.Install.Command == "" {
		t.Fatalf("local install permission/preview = %+v", p.Install)
	}
	if p.InstallAttempt.State != "running" || p.InstallAttempt.LogTail != "downloaded fixture\n" || p.InstallAttempt.Attempt != a.Attempt {
		t.Fatalf("active status = %+v", p.InstallAttempt)
	}
	for _, name := range []string{"claude", "codex", "agy"} {
		hiError(t, f.do("POST", "/api/harness/"+name+"/install", "{}", false), 409, "install_in_progress")
	}
	for _, action := range []string{"stop", "update"} {
		body := "{}"
		if action == "stop" {
			body = `{"dry_run":true}`
		}
		hiError(t, f.do("POST", "/api/harness/claude/"+action, body, false), 409, "harness_busy")
	}
	hiError(t, f.do("POST", "/api/harness/codex/install/cancel", "{}", false), 409, "no_active_install")
	// A new handler simulates a page reload; retained progress belongs to the daemon.
	f.h = f.d.Handler()
	if hiProvider(t, f, "claude").InstallAttempt.Attempt != a.Attempt {
		t.Fatal("reload lost progress")
	}
	once.Do(func() { close(release) })
	terminal := hiTerminal(t, f, "claude", "succeeded", "")
	f.mu.Lock()
	order := append([]string(nil), f.order...)
	count := f.rescans["claude"]
	f.mu.Unlock()
	if count != 1 || !reflect.DeepEqual(order, []string{"rescan:claude", "invalidate:claude", "account"}) || f.d.accountRev.Load() != 1 {
		t.Fatalf("rescan/cache/account publication = %v, count=%d rev=%d", order, count, f.d.accountRev.Load())
	}
	if terminal.LogTail != "downloaded fixture\n" {
		t.Fatal("terminal lost log")
	}
	f.h = f.d.Handler()
	if got := hiProvider(t, f, "claude").InstallAttempt; *got != terminal {
		t.Fatalf("reload changed terminal = %+v", got)
	}
	hiError(t, f.do("POST", "/api/harness/claude/install/cancel", "{}", false), 409, "no_active_install")
	// An expired request also cannot prevent the next server-owned operation.
	f.d.harnessInstallRun = func(context.Context, string, func(string)) string { return "" }
	next := hiAccepted(t, f.do("POST", "/api/harness/claude/install", "{}", false))
	if next.Attempt == a.Attempt {
		t.Fatal("retry reused attempt")
	}
	hiTerminal(t, f, "claude", "succeeded", "")
}

func TestHarnessInstallTerminalReasons(t *testing.T) {
	for _, reason := range []string{"", "cancelled", "timeout", "network", "prompt_required", "install_failed", "unrecognized"} {
		t.Run("reason_"+reason, func(t *testing.T) {
			f := newHIFixture(t)
			f.d.harnessInstallRun = func(context.Context, string, func(string)) string { return reason }
			hiAccepted(t, f.do("POST", "/api/harness/codex/install", "{}", false))
			state, want := "failed", reason
			if reason == "" {
				state = "succeeded"
			}
			if reason == "cancelled" {
				state = "cancelled"
			}
			if reason == "unrecognized" {
				want = "install_failed"
			}
			hiTerminal(t, f, "codex", state, want)
			f.mu.Lock()
			rescans := f.rescans["codex"]
			f.mu.Unlock()
			wantRescans := 0
			if reason == "" {
				wantRescans = 1
			}
			if rescans != wantRescans {
				t.Fatalf("rescans=%d want=%d", rescans, wantRescans)
			}
		})
	}
}

func TestHarnessInstallCancellation(t *testing.T) {
	for _, duringRescan := range []bool{false, true} {
		t.Run(fmt.Sprintf("rescan_%v", duringRescan), func(t *testing.T) {
			f := newHIFixture(t)
			entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			block := func(ctx context.Context) {
				close(entered)
				<-ctx.Done()
				close(cancelled)
				<-release
			}
			if duringRescan {
				f.d.harnessInstallRun = func(context.Context, string, func(string)) string { return "" }
				f.rescan = func(ctx context.Context, _ string) { block(ctx) }
			} else {
				f.d.harnessInstallRun = func(ctx context.Context, _ string, _ func(string)) string { block(ctx); return "" }
			}
			start := hiAccepted(t, f.do("POST", "/api/harness/agy/install", "{}", false))
			wstestutil.WaitSignal(t, "cancellable boundary entered", entered)
			reply := hiAccepted(t, f.do("POST", "/api/harness/agy/install/cancel", "{}", false))
			if reply.State != "cancelling" || reply.Attempt != start.Attempt {
				t.Fatalf("cancel=%+v", reply)
			}
			wstestutil.WaitSignal(t, "job context cancelled", cancelled)
			hiError(t, f.do("POST", "/api/harness/codex/install", "{}", false), 409, "install_in_progress")
			if hiProvider(t, f, "agy").InstallAttempt.State != "cancelling" {
				t.Fatal("terminal published before work joined")
			}
			once.Do(func() { close(release) })
			hiTerminal(t, f, "agy", "cancelled", "cancelled")
			f.d.harnessInstallRun = func(context.Context, string, func(string)) string { return "network" }
			hiAccepted(t, f.do("POST", "/api/harness/codex/install", "{}", false))
			hiTerminal(t, f, "codex", "failed", "network")
		})
	}
}

func TestHarnessInstallConcurrentAdmission(t *testing.T) {
	f := newHIFixture(t)
	var calls atomic.Int32
	f.d.harnessInstallRun = func(ctx context.Context, _ string, _ func(string)) string {
		calls.Add(1)
		<-ctx.Done()
		return "cancelled"
	}
	const n = 18
	begin, joined := make(chan struct{}), make(chan struct{})
	replies := make(chan *httptest.ResponseRecorder, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		name := []string{"claude", "codex", "agy"}[i%3]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-begin
			replies <- f.do("POST", "/api/harness/"+name+"/install", "{}", false)
		}()
	}
	go func() { wg.Wait(); close(joined) }()
	close(begin)
	wstestutil.WaitSignal(t, "concurrent HTTP requests finished", joined)
	accepted := 0
	for i := 0; i < n; i++ {
		w := <-replies
		if w.Code == 202 {
			hiAccepted(t, w)
			accepted++
		} else {
			hiError(t, w, 409, "install_in_progress")
		}
	}
	if accepted != 1 {
		t.Fatalf("admitted=%d want=1", accepted)
	}
	wstestutil.Wait(t, "exactly one runner entered", func() (bool, string) { return calls.Load() == 1, fmt.Sprint(calls.Load()) })
	f.d.harnessInstalls.mu.Lock()
	name := f.d.harnessInstalls.active.name
	f.d.harnessInstalls.mu.Unlock()
	hiAccepted(t, f.do("POST", "/api/harness/"+name+"/install/cancel", "{}", false))
	hiTerminal(t, f, name, "cancelled", "cancelled")
	if calls.Load() > 1 {
		t.Fatalf("runner calls=%d", calls.Load())
	}
}

func TestHarnessInstallExistingOperation(t *testing.T) {
	for _, kind := range []string{harnessOpStop, harnessOpUpdate} {
		t.Run(kind, func(t *testing.T) {
			f := newHIFixture(t)
			op, _, busy := f.d.harnessOps.begin("claude", kind, false)
			if busy != "" {
				t.Fatal(busy)
			}
			t.Cleanup(func() { f.d.harnessOps.finish("claude", op, 200, updatesSuccess(nil)) })
			w := f.do("POST", "/api/harness/claude/install", "{}", false)
			hiError(t, w, 409, "harness_busy")
			var body struct {
				Error struct{ Details harnessBusyDetails }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error.Details.Operation != kind {
				t.Fatalf("busy detail=%s", w.Body)
			}
			if f.runs.Load() != 0 {
				t.Fatal("busy install started")
			}
			f.d.harnessInstallRun = func(context.Context, string, func(string)) string { return "network" }
			hiAccepted(t, f.do("POST", "/api/harness/codex/install", "{}", false))
			hiTerminal(t, f, "codex", "failed", "network")
		})
	}
}

func TestHarnessInstallShutdown(t *testing.T) {
	f := newHIFixture(t)
	f.d.done = make(chan struct{})
	f.d.server = &http.Server{}
	f.d.web = &webRegistry{stop: make(chan struct{}), transport: &http.Transport{}}
	f.d.listener = &hiListener{}
	f.d.lock = flock.New(filepath.Join(f.d.dir, "fixture.lock"))
	entered, cancelled, release, shutdown := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	f.d.harnessInstallRun = func(ctx context.Context, _ string, _ func(string)) string {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return ""
	}
	hiAccepted(t, f.do("POST", "/api/harness/claude/install", "{}", false))
	wstestutil.WaitSignal(t, "runner entered", entered)
	go func() { f.d.Close(); close(shutdown) }()
	wstestutil.WaitSignal(t, "shutdown cancelled job", cancelled)
	// The job is at its cancellation barrier, so shutdown cannot have joined it.
	select {
	case <-shutdown:
		t.Fatal("shutdown returned before runner")
	default:
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "shutdown joined installer", shutdown)
	hiTerminal(t, f, "claude", "cancelled", "cancelled")
	hiError(t, f.do("POST", "/api/harness/codex/install", "{}", false), 503, "daemon_stopping")
	if hiProvider(t, f, "codex").Install.CanRun {
		t.Fatal("shutdown still permits install")
	}
	f.d.harnessInstalls.shutdown() // Repeated close is safe.
}

func TestHarnessInstallLogTail(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		t.Run(fmt.Sprintf("oversized_%v", oversized), func(t *testing.T) {
			f := newHIFixture(t)
			emitted, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			chunk := strings.Repeat("界🙂x\n", 10000) + "done\n"
			f.d.harnessInstallRun = func(ctx context.Context, _ string, emit func(string)) string {
				if oversized {
					emit(chunk)
				} else {
					for _, r := range chunk {
						emit(string(r))
					}
				}
				close(emitted)
				select {
				case <-release:
					return ""
				case <-ctx.Done():
					return "cancelled"
				}
			}
			hiAccepted(t, f.do("POST", "/api/harness/claude/install", "{}", false))
			wstestutil.WaitSignal(t, "all log increments emitted", emitted)
			want := chunk[len(chunk)-(64<<10):]
			for len(want) > 0 && !utf8.RuneStart(want[0]) {
				want = want[1:]
			}
			a := hiProvider(t, f, "claude").InstallAttempt
			if a.LogTail != want || !utf8.ValidString(a.LogTail) || len(a.LogTail) > 64<<10 {
				t.Fatalf("tail bytes=%d want=%d valid=%v", len(a.LogTail), len(want), utf8.ValidString(a.LogTail))
			}
			f.h = f.d.Handler()
			if hiProvider(t, f, "claude").InstallAttempt.LogTail != want {
				t.Fatal("reload lost tail")
			}
			var remote map[string]any
			hiJSON(t, f.do("GET", "/api/account/harness-auth/status", "", true), 200, &remote)
			if strings.Contains(fmt.Sprint(remote), "done\n") || strings.Contains(fmt.Sprint(remote), "install_attempt") {
				t.Fatal("remote log disclosure")
			}
			once.Do(func() { close(release) })
			if hiTerminal(t, f, "claude", "succeeded", "").LogTail != want {
				t.Fatal("terminal changed tail")
			}
		})
	}
}

func TestHarnessInstallPreviewAndUnavailableDiscovery(t *testing.T) {
	f := newHIFixture(t)
	for _, name := range []string{"claude", "codex", "agy"} {
		p := hiProvider(t, f, name)
		preview, ok := wsharnessupdate.PreviewInstall(runtime.GOOS, name)
		if !ok || p.Install == nil || p.Install.InstallPreview != preview || !p.Install.CanRun {
			t.Fatalf("%s preview=%+v", name, p.Install)
		}
		if p.InstallAttempt != nil {
			t.Fatal("unstarted provider has progress")
		}
	}
	if hiProvider(t, f, "pi").Install != nil {
		t.Fatal("unsupported provider offers install")
	}
	f.d.harnesses["codex"].Binary.Rescan = nil
	if hiProvider(t, f, "codex").Install.CanRun {
		t.Fatal("missing discovery permits install")
	}
	hiError(t, f.do("POST", "/api/harness/codex/install", "{}", false), 409, "install_failed")
}

func TestHarnessInstallRescanRecovery(t *testing.T) {
	for _, kind := range []string{"discovered", "still_missing", "missing_override"} {
		t.Run(kind, func(t *testing.T) {
			f := newHIFixture(t)
			f.mu.Lock()
			f.status["claude"] = HarnessBinaryStatus{BinarySource: "missing"}
			f.mu.Unlock()
			f.d.harnessInstallRun = func(context.Context, string, func(string)) string { return "" }
			f.rescan = func(context.Context, string) {
				f.mu.Lock()
				defer f.mu.Unlock()
				switch kind {
				case "discovered":
					f.status["claude"] = HarnessBinaryStatus{BinaryPath: filepath.Join(f.d.dir, "installed", "claude"), BinarySource: "path", Version: "2.0.0"}
				case "missing_override":
					f.status["claude"] = HarnessBinaryStatus{BinarySource: "missing_override", ConfiguredOverride: filepath.Join(f.d.dir, "missing", "claude"), BinaryError: "missing_override"}
				}
			}
			hiAccepted(t, f.do("POST", "/api/harness/claude/install", "{}", false))
			hiTerminal(t, f, "claude", "succeeded", "")
			p := hiProvider(t, f, "claude")
			if p.Available != (kind == "discovered") {
				t.Fatalf("post-install discovery available=%v source=%s", p.Available, p.BinarySource)
			}
			if kind == "discovered" && p.Version != "2.0.0" {
				t.Fatal("status did not refresh discovery")
			}
			if kind == "missing_override" && (p.BinarySource != "missing_override" || p.ConfiguredOverride == "") {
				t.Fatal("broken override hidden")
			}
			if !p.Install.CanRun {
				t.Fatal("terminal discovery result removed install permission")
			}
		})
	}
}

type hiListener struct{}

func (*hiListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (*hiListener) Close() error              { return nil }
func (*hiListener) Addr() net.Addr            { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 43210} }
