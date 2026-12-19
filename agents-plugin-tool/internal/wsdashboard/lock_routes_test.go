package wsdashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type routeLockService struct {
	wakeLockService
	fenceErr error
	fenced   lockAction
}

func (s *routeLockService) RemoteFence(_ context.Context, profile, lane, domain string) error {
	s.fenced = lockAction{Domain: domain, Lane: lane, Profile: profile}
	return s.fenceErr
}

type cancelLockService struct {
	*routeLockService
	canceled  string
	cancelErr error
}

func (s *cancelLockService) CancelQueuedLock(domain string) error {
	s.canceled = domain
	return s.cancelErr
}

func lockRequest(d *Daemon, method, path, body, addr, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	r.RemoteAddr = addr
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	d.handleLocks(w, r)
	return w
}
func lockActionJSON(domain, profile string) string {
	data, _ := json.Marshal(lockAction{Domain: domain, Lane: "heavy", Profile: profile})
	return string(data)
}
func assertLockCode(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct{ Code string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(w.Body.String(), err)
	}
	if w.Code != status || body.Code != code || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response = %d %s %s", w.Code, w.Header(), w.Body.String())
	}
}

func TestLockRoutesGuardsBodiesAndFenceErrors(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	svc := &routeLockService{wakeLockService: wakeLockService{p}}
	d := &Daemon{}
	d.SetLockService(svc)
	id := "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"
	valid := lockActionJSON(id, "")
	for _, path := range []string{"/api/locks", "/api/locks/fence", "/api/locks/cancel"} {
		method := http.MethodPost
		if path == "/api/locks" {
			method = http.MethodGet
		}
		w := lockRequest(d, method, path, valid, "192.0.2.1:123", "http://127.0.0.1")
		if w.Code != 404 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, origin := range []string{"", "http://foreign.invalid"} {
		w := lockRequest(d, http.MethodPost, "/api/locks/fence", valid, "127.0.0.1:12", origin)
		if w.Code != 403 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
			t.Fatal(w.Code, w.Header())
		}
	}
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/locks", nil)
	r.RemoteAddr = "127.0.0.1:12"
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	d.handleLocks(w, r)
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
	w = lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "http://foreign.invalid")
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{"", "null", "{}", valid + " {}", valid + strings.Repeat(" ", 1<<20),
		lockActionJSON(strings.ToUpper(id), ""), lockActionJSON(id, "-bad"),
		fmt.Sprintf(`{"domain":%q,"lane":"../bad"}`, id)} {
		assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/fence", body, "127.0.0.1:12", "http://127.0.0.1"), 400, "bad_request")
	}
	original := localLockFence
	t.Cleanup(func() { localLockFence = original })
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{wslock.ErrAccessDenied, 409, "uac_elevation_required"},
		{wslockview.ErrUnknownAttempt, 404, "not_found"},
		{context.DeadlineExceeded, 504, "timeout"},
		{errors.New("fixture fence failure"), 409, "fence_failed"},
	} {
		localLockFence = func(context.Context, *wslockview.Projector, string, string) error { return tc.err }
		assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/fence", valid, "127.0.0.1:12", "http://127.0.0.1"), tc.status, tc.code)
	}
	localLockFence = original
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/fence", valid, "127.0.0.1:12", "http://127.0.0.1"), 404, "not_found")
	svc.fenceErr = fmt.Errorf("worker: %w", wslockremote.ErrAccessDenied)
	w = lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(id, "build"), "127.0.0.1:12", "http://127.0.0.1")
	assertLockCode(t, w, 409, "uac_elevation_required")
	if svc.fenced != (lockAction{Domain: id, Lane: "heavy", Profile: "build"}) {
		t.Fatal(svc.fenced)
	}
	if !strings.Contains(w.Body.String(), "higher integrity level") || !strings.Contains(w.Body.String(), "elevated shell") {
		t.Fatal(w.Body.String())
	}
	svc.fenceErr = nil
	w = lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(id, "build"), "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	d.SetLockService(nil)
	assertLockCode(t, lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", ""), 503, "unavailable")
}

func TestLockDashboardDomainFixture(t *testing.T) {
	if os.Getenv("WSLOCK_DASHBOARD_FIXTURE") != "1" {
		return
	}
	if err := wslock.InitializeSupervisor(); err != nil {
		os.Exit(2)
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}
func dashboardLockDomain(t *testing.T) wslock.Domain {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockDashboardDomainFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_DASHBOARD_FIXTURE=1")
	// Caller-owned pipes: the Unix domain waiter may reap concurrently, so
	// exec-owned StdoutPipe/StdinPipe ends would race Wait's pipe closing.
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		t.Fatal(err)
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	d, err := wslock.StartDomain(cmd, uuid.NewString())
	// The start attempt duplicated the child ends into the supervisor;
	// drop the parent copies on every path so EOF is driven only by the
	// held parent ends (stdinW/stdoutR).
	_ = stdinR.Close()
	_ = stdoutW.Close()
	if err != nil {
		_ = stdinW.Close()
		_ = stdoutR.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	var line string
	var readErr error
	joined := false
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = stdinW.Close()
		if runtime.GOOS == "windows" {
			// Windows retains caller-owned Wait (exactly once); on Unix the
			// domain waiter is the sole reaper and must not be raced.
			_ = cmd.Wait()
		}
		_ = stdoutR.Close()
		if !joined {
			<-done
			joined = true
		}
		_ = d.Close()
	})
	go func() { line, readErr = bufio.NewReader(stdoutR).ReadString('\n'); close(done) }()
	wstestutil.WaitSignal(t, "dashboard domain ready", done)
	joined = true
	if line != "ready\n" || readErr != nil {
		t.Fatal(line, readErr)
	}
	return d
}
func publishDashboardHolder(t *testing.T, root, lane string) (wslock.Domain, *wslock.Lock) {
	t.Helper()
	d := dashboardLockDomain(t)
	l, err := wslock.New(filepath.Join(root, lane), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := l.Acquire(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = lease.Release()
		_ = l.Close()
	})
	return d, l
}

func TestLockRoutesShapeAndQueuedCancel(t *testing.T) {
	root := t.TempDir()
	holder, _ := publishDashboardHolder(t, root, "heavy")
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	svc := &cancelLockService{routeLockService: &routeLockService{wakeLockService: wakeLockService{p}}}
	d := &Daemon{}
	d.SetLockService(svc)
	remote := uuid.NewString()
	p.Track(remote, execjob.LockMeta{ExecID: "exec_remote", Owner: "lead", Lane: "heavy", Profile: "build"})
	if err = p.Wake(wslockview.WakeMeta{Domain: remote, Lane: "heavy", Profile: "build", Remote: json.RawMessage(`{"state":"queued","position":2,"lanes":{"heavy":{}}}`)}); err != nil {
		t.Fatal(err)
	}
	w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	var view locksView
	if err = json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !view.CanFence || view.Summary.Active != 1 || view.Summary.RemoteActive != 0 || view.Summary.Queued != 1 || len(view.Active) != 1 || len(view.Queued) != 1 || len(view.Hosts) != 2 || view.History == nil {
		t.Fatal(w.Code, w.Body.String())
	}
	a := view.Active[0]
	if a.Liveness != "alive" || a.AttemptID != holder.Identity().Domain || a.PID == 0 || a.State != "running" || a.SeenAt == 0 || !a.External {
		t.Fatal(a)
	}
	for _, key := range []string{"ID", "Identity", "Liveness"} {
		if strings.Contains(w.Body.String(), `"`+key+`"`) {
			t.Fatal("protocol fields leaked", w.Body.String())
		}
	}
	waiting := make(chan struct{})
	var once sync.Once
	domain := dashboardLockDomain(t)
	l, err := wslock.New(filepath.Join(root, "heavy"), wslock.Options{Event: func(e wslock.Event) {
		if e.Kind == "waiting" {
			once.Do(func() { close(waiting) })
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _, _ = l.Acquire(ctx, domain); close(done) }()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "queued fixture joined", done)
		_ = l.Close()
	})
	wstestutil.WaitSignal(t, "queued fixture published", waiting)
	id := domain.Identity().Domain
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1"), 409, "not_cancelable")
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(holder.Identity().Domain, ""), "127.0.0.1:12", "http://127.0.0.1"), 409, "not_queued")
	p.Track(id, execjob.LockMeta{ExecID: "exec_waiter", Owner: "lead", Lane: "heavy"})
	w = lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 || svc.canceled != id {
		t.Fatal(w.Code, w.Body.String(), svc.canceled)
	}
	w = lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(remote, "build"), "127.0.0.1:12", "http://127.0.0.1")
	assertLockCode(t, w, 409, "not_queued")
	if svc.canceled != id {
		t.Fatal("remote Dequeue reached the stop service", svc.canceled)
	}
	state, _ := p.State()
	for _, queued := range d.locksView(state, nil).Queued {
		if queued.Profile != "" && queued.Cancelable {
			t.Fatal("remote Dequeue is enabled", queued)
		}
	}
	// The route snapshot still says queued; the atomic admission boundary
	// reports that acquisition won before cancellation reached it.
	svc.cancelErr = wslock.ErrNotQueued
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1"), 409, "not_queued")

	d.SetLockService(svc.routeLockService)
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1"), 503, "unavailable")
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(uuid.NewString(), ""), "127.0.0.1:12", "http://127.0.0.1"), 404, "not_found")
}

func TestLockViewEmptyArraysAndLiveness(t *testing.T) {
	d := &Daemon{}
	missing := filepath.Join(t.TempDir(), "missing-sys_lock_profile.json")
	d.localLockLanes.profilePath = func() (string, error) { return missing, nil }
	for _, live := range []wslock.Liveness{wslock.Alive, wslock.Unknown} {
		v := d.locksView(wslockview.State{Lanes: []wslockview.Lane{{Name: "heavy", Holders: []wslockview.Attempt{{Attempt: wslock.Attempt{Phase: "held", Liveness: live}}}}}}, errors.New("retained view"))
		if v.Queued == nil || v.History == nil || v.Active[0].Liveness != map[wslock.Liveness]string{wslock.Alive: "alive", wslock.Unknown: "unknown"}[live] || v.Error != "retained view" {
			t.Fatal(v)
		}
	}
	v := d.locksView(wslockview.State{}, nil)
	data, _ := json.Marshal(v)
	if v.Active == nil || v.Queued == nil || v.History == nil || len(v.Hosts) != 1 || strings.Contains(string(data), "null") {
		t.Fatal(string(data))
	}
}

func TestLockViewWave2aCapacityParityMultiSlotAndExclusive(t *testing.T) {
	d := &Daemon{}
	missing := filepath.Join(t.TempDir(), "missing-sys_lock_profile.json")
	d.localLockLanes.profilePath = func() (string, error) { return missing, nil }
	state := wslockview.State{
		Lanes: []wslockview.Lane{
			{
				Name:     "single",
				Capacity: 1,
				Holders: []wslockview.Attempt{
					{Domain: "a-single", Lane: "single", Attempt: wslock.Attempt{ID: "a-single", Phase: "held", Liveness: wslock.Alive, Capacity: 1}},
				},
			},
			{
				Name:     "multi",
				Capacity: 3,
				Holders: []wslockview.Attempt{
					{
						Domain:  "a-m0",
						Lane:    "multi",
						Details: wslockview.Details{JobBreakaway: true},
						Notice:  "wslock: job_breakaway enabled",
						Attempt: wslock.Attempt{ID: "a-m0", Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 0, Slots: []int{0}, Priority: wslock.PriorityUser},
					},
					{
						Domain:  "a-m2",
						Lane:    "multi",
						Attempt: wslock.Attempt{ID: "a-m2", Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 2, Slots: []int{2}},
					},
					{
						// Unspecified slot must be assigned to the free #1 track without overlapping #0 or #2.
						Domain:  "a-m1",
						Lane:    "multi",
						Attempt: wslock.Attempt{ID: "a-m1", Phase: "held", Liveness: wslock.Alive, Capacity: 3},
					},
				},
				Waiters: []wslockview.Attempt{
					{Domain: "q-m", Lane: "multi", Attempt: wslock.Attempt{ID: "q-m", Phase: "waiting", Liveness: wslock.Alive, Position: 1, Capacity: 3, Exclusive: true, Priority: wslock.PriorityUser}},
				},
			},
			{
				Name:     "excl",
				Capacity: 2,
				Holders: []wslockview.Attempt{
					{Domain: "a-excl", Lane: "excl", Attempt: wslock.Attempt{ID: "a-excl", Phase: "held", Liveness: wslock.Alive, Capacity: 2, Exclusive: true, Priority: wslock.PriorityUser}},
				},
			},
		},
	}
	v := d.locksView(state, nil)
	data, err := json.Marshal(v)
	if err != nil || strings.Contains(string(data), "null") {
		t.Fatalf("marshal error=%v data=%s", err, string(data))
	}
	if len(v.Hosts) != 1 {
		t.Fatalf("hosts=%+v", v.Hosts)
	}
	// Lanes sort alphabetically: default, excl (#0,#1), multi (#0,#1,#2), single (compact key "single").
	slots := v.Hosts[0].Slots
	if len(slots) != 7 {
		t.Fatalf("expected 7 slot rows, got %+v", slots)
	}
	if slots[0].Key != "default" || slots[0].Lane != "default" || slots[0].Capacity != 1 || slots[0].SlotIndex != nil {
		t.Fatalf("default slot = %+v", slots[0])
	}
	if slots[1].Key != "excl#0" || slots[1].Lane != "excl" || slots[1].Capacity != 2 || slots[1].SlotIndex == nil || *slots[1].SlotIndex != 0 ||
		slots[2].Key != "excl#1" || slots[2].SlotIndex == nil || *slots[2].SlotIndex != 1 {
		t.Fatalf("excl slots = %+v", slots[1:3])
	}
	if slots[3].Key != "multi#0" || slots[4].Key != "multi#1" || slots[5].Key != "multi#2" || slots[3].Capacity != 3 {
		t.Fatalf("multi slots = %+v", slots[3:6])
	}
	if slots[6].Key != "single" || slots[6].Lane != "single" || slots[6].Capacity != 1 || slots[6].SlotIndex != nil {
		t.Fatalf("capacity-1 parity broken: %+v", slots[6])
	}
	byID := map[string]lockTimelineItem{}
	for _, it := range v.Active {
		byID[it.AttemptID] = it
	}
	if s := byID["a-single"]; s.Slot != "single" || s.Lane != "single" || s.SlotIndex != nil || s.Capacity != 1 {
		t.Fatalf("single item = %+v", s)
	}
	if m0 := byID["a-m0"]; m0.Slot != "multi#0" || m0.Lane != "multi" || m0.SlotIndex == nil || *m0.SlotIndex != 0 || m0.Priority != wslock.PriorityUser || !m0.JobBreakaway || m0.Notice != "wslock: job_breakaway enabled" {
		t.Fatalf("m0 = %+v", m0)
	}
	if m1 := byID["a-m1"]; m1.Slot != "multi#1" || m1.SlotIndex == nil || *m1.SlotIndex != 1 {
		t.Fatalf("m1 = %+v", m1)
	}
	if m2 := byID["a-m2"]; m2.Slot != "multi#2" || m2.SlotIndex == nil || *m2.SlotIndex != 2 {
		t.Fatalf("m2 = %+v", m2)
	}
	if ex := byID["a-excl"]; ex.Slot != "excl#0" || ex.SlotIndex == nil || *ex.SlotIndex != 0 || !ex.Exclusive || len(ex.Slots) != 2 || ex.Slots[0] != 0 || ex.Slots[1] != 1 {
		t.Fatalf("excl = %+v", ex)
	}
	if len(v.Queued) != 1 || v.Queued[0].Slot != "multi" || v.Queued[0].SlotIndex != nil || v.Queued[0].Capacity != 3 || !v.Queued[0].Exclusive || v.Queued[0].Priority != wslock.PriorityUser {
		t.Fatalf("queued = %+v", v.Queued)
	}
}

func TestLockRoutesFallbackFenceAndQueuedCancel(t *testing.T) {
	lockActionJSON := func(domain, profile string) string {
		data, _ := json.Marshal(lockAction{Domain: domain, Lane: "default", Profile: profile})
		return string(data)
	}
	root := t.TempDir()
	holder, _ := publishDashboardHolder(t, root, "default")
	p, err := wslockview.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	svc := &cancelLockService{routeLockService: &routeLockService{wakeLockService: wakeLockService{p}}}
	d := &Daemon{}
	d.SetLockService(svc)
	remote := uuid.NewString()
	p.Track(remote, execjob.LockMeta{ExecID: "exec_remote", Owner: "lead", Lane: "default", Profile: "build"})
	if err = p.Wake(wslockview.WakeMeta{Domain: remote, Lane: "default", Profile: "build", Details: wslockview.Details{RequestedLane: "heavy", LaneFallback: true}, Remote: json.RawMessage(`{"state":"queued","position":2,"lanes":{"default":{}}}`)}); err != nil {
		t.Fatal(err)
	}
	if err := p.Wake(wslockview.WakeMeta{Domain: holder.Identity().Domain, Lane: "default", Details: wslockview.Details{RequestedLane: "heavy", LaneFallback: true}}); err != nil {
		t.Fatal(err)
	}
	w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	var view locksView
	if err = json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !view.CanFence || view.Summary.Active != 1 || view.Summary.RemoteActive != 0 || view.Summary.Queued != 1 || len(view.Active) != 1 || len(view.Queued) != 1 || len(view.Hosts) != 2 || view.History == nil {
		t.Fatal(w.Code, w.Body.String())
	}
	a := view.Active[0]
	if a.Lane != "default" || a.RequestedLane != "heavy" || !a.LaneFallback {
		t.Fatal(a)
	}
	q := view.Queued[0]
	if q.Lane != "default" || q.RequestedLane != "heavy" || !q.LaneFallback {
		t.Fatal(q)
	}
	remoteAction, _ := json.Marshal(lockAction{Domain: q.AttemptID, Lane: q.Lane, Profile: q.Profile})
	if w := lockRequest(d, http.MethodPost, "/api/locks/fence", string(remoteAction), "127.0.0.1:12", "http://127.0.0.1"); w.Code != 204 || svc.fenced.Lane != "default" {
		t.Fatal(w.Code, svc.fenced)
	}
	if a.Liveness != "alive" || a.AttemptID != holder.Identity().Domain || a.PID == 0 || a.State != "running" || a.SeenAt == 0 || !a.External {
		t.Fatal(a)
	}
	for _, key := range []string{"ID", "Identity", "Liveness"} {
		if strings.Contains(w.Body.String(), `"`+key+`"`) {
			t.Fatal("protocol fields leaked", w.Body.String())
		}
	}
	waiting := make(chan struct{})
	var once sync.Once
	domain := dashboardLockDomain(t)
	l, err := wslock.New(filepath.Join(root, "default"), wslock.Options{Event: func(e wslock.Event) {
		if e.Kind == "waiting" {
			once.Do(func() { close(waiting) })
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _, _ = l.Acquire(ctx, domain); close(done) }()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "queued fixture joined", done)
		_ = l.Close()
	})
	wstestutil.WaitSignal(t, "queued fixture published", waiting)
	id := domain.Identity().Domain
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1"), 409, "not_cancelable")
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(holder.Identity().Domain, ""), "127.0.0.1:12", "http://127.0.0.1"), 409, "not_queued")
	if err := p.Wake(wslockview.WakeMeta{Domain: id, Lane: "default", Details: wslockview.Details{RequestedLane: "heavy", LaneFallback: true}}); err != nil {
		t.Fatal(err)
	}
	p.Track(id, execjob.LockMeta{ExecID: "exec_waiter", Owner: "lead", Lane: "default"})
	queuedState, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	var queuedAction string
	for _, it := range d.locksView(queuedState, nil).Queued {
		if it.AttemptID == id {
			if it.Lane != "default" || it.RequestedLane != "heavy" || !it.LaneFallback {
				t.Fatal(it)
			}
			raw, _ := json.Marshal(lockAction{Domain: it.AttemptID, Lane: it.Lane, Profile: it.Profile})
			queuedAction = string(raw)
		}
	}
	if queuedAction == "" {
		t.Fatal("missing local fallback waiter")
	}
	w = lockRequest(d, http.MethodPost, "/api/locks/cancel", queuedAction, "127.0.0.1:12", "http://127.0.0.1")
	if w.Code != 204 || svc.canceled != id {
		t.Fatal(w.Code, w.Body.String(), svc.canceled)
	}
	w = lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(remote, "build"), "127.0.0.1:12", "http://127.0.0.1")
	assertLockCode(t, w, 409, "not_queued")
	if svc.canceled != id {
		t.Fatal("remote Dequeue reached the stop service", svc.canceled)
	}
	state, _ := p.State()
	for _, queued := range d.locksView(state, nil).Queued {
		if queued.Profile != "" && queued.Cancelable {
			t.Fatal("remote Dequeue is enabled", queued)
		}
	}
	// The route snapshot still says queued; the atomic admission boundary
	// reports that acquisition won before cancellation reached it.
	svc.cancelErr = wslock.ErrNotQueued
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1"), 409, "not_queued")

	// The holder still holds the lane and the waiter is still queued: assert
	// the missing LockCanceler path deterministically before fencing frees it.
	d.SetLockService(svc.routeLockService)
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(id, ""), "127.0.0.1:12", "http://127.0.0.1"), 503, "unavailable")
	d.SetLockService(svc)

	stateForFence, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range d.locksView(stateForFence, nil).Active {
		if it.AttemptID == holder.Identity().Domain {
			body, _ := json.Marshal(lockAction{Domain: it.AttemptID, Lane: it.Lane})
			if w := lockRequest(d, http.MethodPost, "/api/locks/fence", string(body), "127.0.0.1:12", "http://127.0.0.1"); w.Code != 204 {
				t.Fatal(w.Code, w.Body.String())
			}
		}
	}
	requestedDir, err := wslock.LaneDir(root, "heavy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(requestedDir); !os.IsNotExist(err) {
		t.Fatalf("requested lane directory exists: %v", err)
	}
	assertLockCode(t, lockRequest(d, http.MethodPost, "/api/locks/cancel", lockActionJSON(uuid.NewString(), ""), "127.0.0.1:12", "http://127.0.0.1"), 404, "not_found")
}
