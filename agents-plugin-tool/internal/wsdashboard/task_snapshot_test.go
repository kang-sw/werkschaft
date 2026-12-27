package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstasks"
)

const taskHelperEnv = "WSDASHBOARD_TASK_HELPER"

// TestTaskHelperProcess is the child that startTaskHelper runs.
func TestTaskHelperProcess(t *testing.T) {
	if os.Getenv(taskHelperEnv) == "" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// startTaskHelper runs a child process until the test ends.
func startTaskHelper(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTaskHelperProcess$")
	cmd.Env = append(os.Environ(), taskHelperEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

// taskFixture is a daemon with just the state that the route needs. Nothing
// samples in the background.
func taskFixture(t *testing.T) *Daemon {
	t.Helper()
	d := &Daemon{dir: t.TempDir(), log: io.Discard}
	t.Cleanup(d.tasks.Close)
	return d
}

func taskRequest(t *testing.T, d *Daemon, query string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+TaskSnapshotPath+query, nil)
	r.RemoteAddr = "127.0.0.1:1234"
	value, err := d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	r.AddCookie(&http.Cookie{Name: localhostCookieName, Value: value})
	return r
}

func taskBody(t *testing.T, d *Daemon, query string) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	d.handleTaskSnapshot(w, taskRequest(t, d, query))
	if w.Code != http.StatusOK {
		t.Fatalf("%q: %d %s", query, w.Code, w.Body)
	}
	if h := w.Header(); h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", h)
	}
	return w.Body.Bytes()
}

func decodeTask[T any](t *testing.T, body []byte) (v T) {
	t.Helper()
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

func wantTaskKeys(t *testing.T, what string, raw json.RawMessage, want ...string) {
	t.Helper()
	var got []string
	for key := range decodeTask[map[string]json.RawMessage](t, raw) {
		got = append(got, key)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s keys = %v, want %v", what, got, want)
	}
}

func TestTaskSnapshotGuards(t *testing.T) {
	d := taskFixture(t)
	holders := &taskFakeHolders{taskListOnlyHolders: taskListOnlyHolders{t: t}}
	d.holders = holders
	screenshot, revoke, err := d.screenshotAuth.mint(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	for _, tc := range []struct {
		name, query string
		change      func(*http.Request)
		status      int
		code        string
	}{
		{"non-local peer", "", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:123" }, 403, "forbidden"},
		{"non-local host", "", func(r *http.Request) { r.Host = "dash.invalid" }, 403, "forbidden"},
		{"post", "", func(r *http.Request) { r.Method = http.MethodPost }, 405, "method_not_allowed"},
		{"head", "", func(r *http.Request) { r.Method = http.MethodHead }, 405, "method_not_allowed"},
		{"cross-site", "", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 405, "method_not_allowed"},
		{"foreign origin", "", func(r *http.Request) { r.Header.Set("Origin", "https://foreign.invalid") }, 405, "method_not_allowed"},
		{"anonymous", "", func(r *http.Request) { r.Header.Del("Cookie") }, 401, "login_required"},
		{"screenshot only", "", func(r *http.Request) {
			r.Header.Del("Cookie")
			r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: screenshot})
		}, 401, "login_required"},
		{"processes", "?processes=true", func(*http.Request) {}, 400, "bad_processes"},
		{"history", "?processes=0&history=2", func(*http.Request) {}, 400, "bad_history"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := taskRequest(t, d, tc.query)
			tc.change(r)
			w := httptest.NewRecorder()
			d.handleTaskSnapshot(w, r)
			answer := decodeTask[struct{ Code, Error string }](t, w.Body.Bytes())
			if w.Code != tc.status || answer.Code+answer.Error != tc.code || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("got %d %v: %s", w.Code, w.Header(), w.Body)
			}
		})
	}
	if holders.snapshots != 0 {
		t.Fatal("a refused request collected processes")
	}
	r := taskRequest(t, d, "?processes=0")
	r.Header.Set("Origin", "http://127.0.0.1")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	if d.handleTaskSnapshot(w, r); w.Code != http.StatusOK {
		t.Fatalf("same origin: %d %s", w.Code, w.Body)
	}
}

func TestTaskSnapshotPublicHandler(t *testing.T) {
	for _, mode := range []struct {
		name    string
		options []func(*DaemonOptions)
	}{{"loopback", nil}, {"lan", []func(*DaemonOptions){lanMode}}} {
		t.Run(mode.name, func(t *testing.T) {
			f := startPageFixture(t, mode.options...)
			var token string
			if f.d.lan {
				token = readLANToken(t, f.dir)
			}
			screenshot, revoke, err := f.d.screenshotAuth.mint(time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			defer revoke()
			const remote, local = "192.0.2.1:1234", "127.0.0.1:1234"
			for _, tc := range []struct {
				name   string
				v      viewer
				method string
				want   int
			}{
				{"remote anonymous", viewer{peer: remote, host: "localhost"}, http.MethodGet, http.StatusForbidden},
				{"remote token", viewer{peer: remote, host: "localhost", query: token}, http.MethodGet, http.StatusForbidden},
				{"remote cookie", viewer{peer: remote, host: "localhost", cookie: token}, http.MethodGet, http.StatusForbidden},
				{"remote with the local login", viewer{peer: remote, host: "localhost", cookie: token, localCookie: true}, http.MethodGet, http.StatusForbidden},
				{"local anonymous", viewer{peer: local, host: "localhost"}, http.MethodGet, http.StatusUnauthorized},
				{"local post", viewer{peer: local, host: "localhost", localCookie: true}, http.MethodPost, http.StatusMethodNotAllowed},
				{"local authenticated", viewer{peer: local, host: "localhost", localCookie: true}, http.MethodGet, http.StatusOK},
			} {
				rec := serve(f.d, tc.v, tc.method, TaskSnapshotPath, "")
				if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s: %d %v %s", tc.name, rec.Code, rec.Header(), rec.Body)
				}
			}
			// The guard admits this cookie, so only the route can refuse it.
			r := httptest.NewRequest(http.MethodGet, "http://localhost"+TaskSnapshotPath, nil)
			r.RemoteAddr = local
			r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: screenshot})
			if accessExempt(r) || !f.d.screenshotRenderAuthenticated(r) {
				t.Fatal("the request does not test the route's own login check")
			}
			rec := httptest.NewRecorder()
			if f.d.Handler().ServeHTTP(rec, r); rec.Code != http.StatusUnauthorized {
				t.Fatalf("screenshot: %d %s", rec.Code, rec.Body)
			}

			// Host-only keeps process data out of the answer.
			response, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: http.MethodGet, Path: TaskSnapshotPath,
				Query: map[string]string{"processes": "0"}})
			if err != nil || response.Status != http.StatusOK {
				t.Fatalf("curl=%+v err=%v", response, err)
			}
			wantTaskKeys(t, "curl", []byte(response.Body), "capabilities", "host")

			f.d.Close()
			w := httptest.NewRecorder()
			if f.d.handleTaskSnapshot(w, taskRequest(t, f.d, "")); w.Code != http.StatusServiceUnavailable {
				t.Fatalf("after Close: %d %s", w.Code, w.Body)
			}
		})
	}
}

// A start that fails after the full handler is live must close the collector.
func TestTaskSnapshotStartupRollback(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	var d *Daemon
	served := 0
	hooks := holderCutoverStartHooks{afterStartupResources: func(started *Daemon) { d = started }}
	started, err := startDaemonWithHooks(DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Version: "0.56.0-dev", Harnesses: testHarnessTraits(),
		writeEndpointFn: func(string, Endpoint) error {
			w := httptest.NewRecorder()
			d.handleTaskSnapshot(w, taskRequest(t, d, "?processes=0&history=1"))
			served = w.Code
			return errors.New("no endpoint")
		}}, func(*planUsageStore) {}, hooks)
	if started != nil {
		started.Close()
	}
	if err == nil || served != http.StatusOK {
		t.Fatalf("err=%v, status before the rollback=%d", err, served)
	}
	if _, err := d.tasks.Snapshot(false, false, nil, nil); !errors.Is(err, wstasks.ErrClosed) {
		t.Fatalf("after the rollback: %v", err)
	}
}

func TestTaskSnapshotShape(t *testing.T) {
	d := taskFixture(t)
	job, agent := startTaskHelper(t), startTaskHelper(t)
	holders := &taskFakeHolders{taskListOnlyHolders: taskListOnlyHolders{t: t}, listing: wsholder.Listing{Holders: []wsholder.Info{
		{ID: "holder-job", PID: job, Session: taskSession("exec"), Child: runningChild(job, 0)},
		{ID: "holder-agent", PID: agent, Session: taskSession("lead"), Child: runningChild(agent, 0)},
	}}}
	d.holders = holders
	const secret = "task-secret-argument"
	bindTaskExec(d, taskFakeExec{rows: []execjob.HostedJobRow{{ID: "exec_a", HolderID: "holder-job", PID: job,
		Argv: []string{"tool", secret}, Command: secret, Cwd: secret, CallReason: secret}}})

	hostOnly := taskBody(t, d, "?processes=0")
	wantTaskKeys(t, "host-only", hostOnly, "capabilities", "host")
	if holders.snapshots != 0 {
		t.Fatal("a host-only request collected processes")
	}
	wantTaskKeys(t, "host-only history", taskBody(t, d, "?processes=0&history=1"), "capabilities", "host", "history")

	body := taskBody(t, d, "")
	wantTaskKeys(t, "snapshot", body, "capabilities", "host", "processes", "total_processes", "truncated", "attribution", "process_status", "process_ts")
	if strings.Contains(string(body), secret) {
		t.Fatal("the answer contains command data")
	}
	raw := decodeTask[struct {
		Capabilities, Host json.RawMessage
		Processes          []map[string]json.RawMessage
	}](t, body)
	wantTaskKeys(t, "capabilities", raw.Capabilities, "disk", "gpu", "vram", "handles")
	wantTaskKeys(t, "host", raw.Host, "os", "core_count", "daemon_pid", "daemon_threads", "daemon_handles", "uptime_s", "cpu_pct",
		"mem_pct", "mem_used_bytes", "mem_total_bytes", "swap_used_bytes", "swap_total_bytes", "disk_read_bps", "disk_write_bps",
		"ts", "core_pct", "net_rx_bps", "net_tx_bps", "status")
	// An exact list, so that a new field cannot leak a command line unnoticed.
	columns := []string{"pid", "ppid", "name", "state", "role", "summary", "child_count", "cpu_pct", "rss_bytes", "io_read_bps", "io_write_bps", "handles", "status"}
	for _, row := range raw.Processes {
		delete(row, "root") // optional
		if len(row) != len(columns) {
			t.Fatalf("process row = %v", row)
		}
		for _, column := range columns {
			if _, ok := row[column]; !ok {
				t.Fatalf("process row lacks %s: %v", column, row)
			}
		}
	}

	snapshot := decodeTask[wstasks.Snapshot](t, body)
	if snapshot.Status != "ok" || snapshot.Total < 3 || len(snapshot.Processes) == 0 || len(snapshot.Processes) > 200 || snapshot.Host.DaemonPID != os.Getpid() {
		t.Fatalf("snapshot = %+v", snapshot.Tree)
	}
	// The job has no lock domain, so an earlier reparented child would be missed.
	if snapshot.Attribution != "degraded" || holders.snapshots != 1 {
		t.Fatalf("attribution=%s after %d reads", snapshot.Attribution, holders.snapshots)
	}
	roles := map[int]string{}
	for _, p := range snapshot.Processes {
		roles[p.PID] = p.Role
	}
	if roles[os.Getpid()] != "ws-mcp" || roles[job] != "exec" || roles[agent] != "agent" {
		t.Fatalf("daemon=%q job=%q agent=%q", roles[os.Getpid()], roles[job], roles[agent])
	}
}

// TestTaskSnapshotHistoryNativeBuckets reads the ring over HTTP. The dashboard's
// 24h view of the same ring averages 120s groups, which must not happen here.
func TestTaskSnapshotHistoryNativeBuckets(t *testing.T) {
	d := taskFixture(t)
	sampler := &metricsFakeSampler{}
	m := newLockMetricsManager(sampler, realLockMetricsClock())
	t.Cleanup(m.close)
	d.lockMetrics = m
	profiles, locks := []string{"box"}, &taskLockService{}
	d.lockProfiles.Store(&profiles)
	bindTaskLocks(d, locks)

	step := wsostelemetry.RingBucket.Milliseconds()
	ring, seeded := m.hosts[lockMetricsLocalHost].ring, map[int64]wsostelemetry.SeriesPoint{}
	// Two minutes back and five ahead, so the window is full wherever the
	// request falls. The values are exact in the ring's float32.
	base := time.Now().UnixMilli() / step
	for i := int64(0); i < 84; i++ {
		p := wsostelemetry.SeriesPoint{TS: (base - 24 + i) * step, CPUPct: float64(i) + 0.25, MemPct: float64(i) + 0.5,
			DiskReadBps: float64(1000 + i*i), DiskWriteBps: float64(9000 + i*i)}
		ring.Put(p)
		seeded[p.TS] = p
	}

	server := httptest.NewServer(d.Handler())
	defer server.Close()
	get := func(query string) []byte {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+TaskSnapshotPath+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		value, err := d.localhostCookieValue()
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: value})
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %v %v: %s", resp.StatusCode, resp.Header, err, body)
		}
		return body
	}

	before := time.Now().UnixMilli() / step
	snapshot := decodeTask[wstasks.Snapshot](t, get("?history=1"))
	after := time.Now().UnixMilli() / step
	h := snapshot.History
	if h == nil || snapshot.Tree == nil || h.StepMS != 5000 || h.DiskValidityKnown || len(h.Live) != 1 || len(h.Aggregate) != 12 {
		t.Fatalf("history = %+v", h)
	}
	if last := h.Aggregate[11].TS / step; last < before || last > after {
		t.Fatalf("last bucket %d is not between %d and %d", last, before, after)
	}
	for i, p := range h.Aggregate {
		if i > 0 && p.TS != h.Aggregate[i-1].TS+step {
			t.Fatalf("bucket %d at %d follows %d", i, p.TS, h.Aggregate[i-1].TS)
		}
		if want, ok := seeded[p.TS]; !ok || p != want {
			t.Fatalf("bucket %d = %+v, want the seeded %+v", i, p, want)
		}
	}

	wantTaskKeys(t, "history without processes", get("?processes=0&history=1"), "capabilities", "host", "history")
	wantTaskKeys(t, "default", get(""), "capabilities", "host", "processes", "total_processes", "truncated", "attribution", "process_status", "process_ts")

	// No request took a metrics sample, woke the modal or reached for a remote.
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(sampler.calls()) != 0 || len(m.active) != 0 || !m.modalAt.IsZero() || len(m.remotes) != 0 || len(m.cache) != 0 || locks.projections != 0 {
		t.Fatalf("samples=%v active=%d modal=%v remotes=%d cache=%d projections=%d",
			sampler.calls(), len(m.active), m.modalAt, len(m.remotes), len(m.cache), locks.projections)
	}
}
