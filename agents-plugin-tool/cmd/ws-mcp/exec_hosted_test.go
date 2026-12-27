package main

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
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// allowSessions is a HostedSessions that runs every call at once.
type allowSessions struct{}

func (allowSessions) Owner(id string) (execjob.HostedOwner, error) {
	return execjob.HostedOwner{ID: id, Gen: 1, Lead: true}, nil
}
func (allowSessions) Approve(context.Context, string, execjob.HostedCall) (bool, error) {
	return false, nil
}
func (allowSessions) LockExecAuthority(string) (func(), error) { return func() {}, nil }
func (allowSessions) Immediate(string) (bool, error)           { return true, nil }
func (allowSessions) Notify(string, uint64, string, string) (execjob.NoticeOutcome, error) {
	return execjob.NoticeAccepted, nil
}
func (allowSessions) StopNote(string) string                    { return "" }
func (allowSessions) Hand(string, uint64, string, string) error { return nil }

// TestHostedExecOverTheTokenRouteFollowsTheBinding: a session the daemon
// reaches over its per-session token route gets the hosted exec tools, owned
// by the conversation that token names; the same request without a bound
// conversation is refused.
func TestHostedExecOverTheTokenRouteFollowsTheBinding(t *testing.T) {
	for _, bound := range []bool{true, false} {
		t.Run(map[bool]string{true: "bound", false: "unbound"}[bound], func(t *testing.T) {
			root := t.TempDir()
			hello := wsdashboard.ProxyHello{
				Protocol: wsdashboard.ProxyProtocol, Mode: wsdashboard.ProxyModeMCP, Cwd: root, ProjectRoot: root,
				OwnerPID: os.Getpid(), Harness: "claude", Version: "0.50.2",
				Env: map[string]string{
					"WS_CACHE_HOME": t.TempDir(), "WS_CONFIG_HOME": t.TempDir(),
					"WS_MCP_NO_DASHBOARD": "1", "WS_MCP_ALLOWED_TOOLS": "exec.list",
					wsagent.EnvPiToken: "", wsagent.EnvPiEndpoint: "",
				},
			}
			if bound {
				hello.Conversation = "bound-conversation"
			}
			agents := &httpTokenAgents{token: "exec-session-token", void: make(chan struct{}), hello: hello}
			state := t.TempDir()
			store, err := execjob.OpenHostedStore(filepath.Join(state, hostedExecStoreName))
			if err != nil {
				t.Fatal(err)
			}
			holders := wsholder.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName)})
			t.Cleanup(holders.Close)
			hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: execjob.HolderManager{Manager: holders}, Store: store, Sessions: allowSessions{}, ExitDir: filepath.Join(state, hostedExecExitsName)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hosted.Close() })
			host := &proxyHost{logw: io.Discard}
			host.exec.Store(hosted)
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "0.50.2", LockWait: 200 * time.Millisecond, Proxy: host, Agents: agents})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			url := "http://127.0.0.1:" + strconv.Itoa(d.Endpoint().Port) + wsdashboard.ProxyHTTPPath
			client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}}
			post := func(body string) string {
				t.Helper()
				req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+agents.token)
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				raw, _ := io.ReadAll(resp.Body)
				return string(raw)
			}
			post(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.326"}}}`)
			raw := post(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"exec.list","arguments":{}}}`)
			var r struct {
				Result struct {
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
					IsError bool `json:"isError"`
				} `json:"result"`
			}
			if err := json.Unmarshal([]byte(raw), &r); err != nil || len(r.Result.Content) == 0 {
				t.Fatalf("exec.list reply = %s (%v)", raw, err)
			}
			text := r.Result.Content[0].Text
			if bound && (r.Result.IsError || !strings.Contains(text, "no exec jobs")) {
				t.Fatalf("bound session: %s", raw)
			}
			if !bound && (!r.Result.IsError || !strings.Contains(text, "runs only in a session the dashboard hosts")) {
				t.Fatalf("unbound session: %s", raw)
			}
		})
	}
}

// TestHostedExecLinkRoutesExecHoldersOnly: before the jobs bind, an exec
// holder's records and exit are dropped without reaching the lead exit
// hook, and every other holder kind keeps that hook. The bound link's
// routing to the jobs runs with real holders in
// TestHostedExecSurvivesAnOldDaemonAndReopens and openHostedExecDaemon's
// tests.
func TestHostedExecLinkRoutesExecHoldersOnly(t *testing.T) {
	link := &hostedExecLink{}
	var nextCalls []string
	next := func(desc wsholder.Descriptor, _ wsholder.Exit) error {
		nextCalls = append(nextCalls, desc.ID)
		return nil
	}
	hook := link.onExit(next)
	execDesc := wsholder.Descriptor{ID: "h000000000001", Session: json.RawMessage(`{"kind":"exec","exec_id":"exec_a-b-c"}`)}
	leadDesc := wsholder.Descriptor{ID: "h000000000002", Session: json.RawMessage(`{"kind":"lead","reply_id":"x"}`)}
	link.HolderEvent(execDesc.ID, wsholder.Event{Event: "output", Seq: 1, Data: []byte("x")})
	if err := hook(execDesc, wsholder.Exit{Reason: "stop"}); err != nil {
		t.Fatal(err)
	}
	if err := hook(leadDesc, wsholder.Exit{Reason: "stop"}); err != nil {
		t.Fatal(err)
	}
	if len(nextCalls) != 1 || nextCalls[0] != leadDesc.ID {
		t.Fatalf("the lead hook saw %q", nextCalls)
	}
}

// A Core exec holder's exit is retried while the hosted exec store may still
// bind, but once opening it failed no store ever will: the exit is then
// acknowledged rather than failing forever (an unacknowledged child would
// also keep a fenced full stop from draining its Core generation).
func TestHostedExecLinkAcksCoreExecExitWhenStoreUnavailable(t *testing.T) {
	link := &hostedExecLink{}
	hook := link.onExit(func(wsholder.Descriptor, wsholder.Exit) error { return nil })
	coreExec := wsholder.Descriptor{ID: "gc-0123456789abcdef-1", Session: json.RawMessage(`{"kind":"exec","exec_id":"exec_a-b-c"}`)}
	if err := hook(coreExec, wsholder.Exit{Reason: "stop"}); err == nil {
		t.Fatal("a Core exec exit was acknowledged before the store could bind")
	}
	// The state directory is a file, so the hosted store cannot open.
	state := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(state, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if h := openHostedExecWithHolders(state, nil, nil, link, io.Discard, nil); h != nil {
		t.Fatal("hosted exec opened under a file")
	}
	if err := hook(coreExec, wsholder.Exit{Reason: "stop"}); err != nil {
		t.Fatalf("Core exec exit still fails with the store unavailable: %v", err)
	}
}

// An unusable machine lock root (Windows: an unresolvable LocalAppData known
// folder) costs only the lock projection; plain hosted exec stays available.
func TestHostedExecOpensWithoutLockProjection(t *testing.T) {
	old := newHostedLockProjection
	newHostedLockProjection = func() (*wslockview.Projector, error) {
		return nil, errors.New("fixture lock root unavailable")
	}
	t.Cleanup(func() { newHostedLockProjection = old })
	state := t.TempDir()
	readyCalled := false
	d := &wsdashboard.Daemon{}
	d.SetLockProfiles([]string{"secondary", "builder"})
	link := &hostedExecLink{locksReady: func() { readyCalled = true }, lockHosts: d.LockHosts}
	d.SetLockService(link)
	holders := wsholdertest.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName)})
	t.Cleanup(holders.Close)
	var log lockedBuffer
	h := openHostedExecWithHolders(state, holders, nil, link, &log, nil)
	if h == nil {
		t.Fatalf("hosted exec unavailable after a lock-root failure: %s", log.String())
	}
	t.Cleanup(func() { _ = h.Close() })
	if readyCalled || link.unavailable.Load() || link.LockProjection() != nil || h.Locks() != nil {
		t.Fatalf("ready=%v unavailable=%v projection=%v locks=%v", readyCalled, link.unavailable.Load(), link.LockProjection(), h.Locks())
	}
	if hosts := h.LockHosts(); len(hosts) != 3 || hosts[0] != (execjob.LockHost{Profile: "local"}) || hosts[1] != (execjob.LockHost{Profile: "builder"}) || hosts[2] != (execjob.LockHost{Profile: "secondary"}) {
		t.Fatalf("missing sorted unknown hosts: %+v", hosts)
	}
	d.SetLockProfiles(nil)
	if hosts := h.LockHosts(); len(hosts) != 0 {
		t.Fatalf("removed profiles: %+v", hosts)
	}
	if !strings.Contains(log.String(), "fixture lock root unavailable") {
		t.Fatalf("lock projection failure not logged: %s", log.String())
	}
}

// Even if SetLockService ran before openHostedExecWithHolders, publishing
// link.locks triggers locksReady and wakes an already-open rail SSE stream.
func TestHostedExecLocksReadyWakesPreboundRailStream(t *testing.T) {
	old := newHostedLockProjection
	lockRoot := t.TempDir()
	newHostedLockProjection = func() (*wslockview.Projector, error) { return wslockview.New(lockRoot) }
	t.Cleanup(func() { newHostedLockProjection = old })

	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Port: 0, Version: version, Log: io.Discard, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	link := &hostedExecLink{locksReady: d.LockServiceChanged}
	d.SetLockService(link)

	credReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/auth/cookie", nil)
	credReq.RemoteAddr = "127.0.0.1:12345"
	credReq.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	credRec := httptest.NewRecorder()
	d.Handler().ServeHTTP(credRec, credReq)
	var cookie struct{ Name, Value string }
	if err := json.Unmarshal(credRec.Body.Bytes(), &cookie); err != nil || credRec.Code != http.StatusOK || cookie.Name == "" {
		t.Fatalf("browser credential: %d %s (%v)", credRec.Code, credRec.Body, err)
	}

	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/rail/events", d.Endpoint().Port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	type sseMsg struct{ name, data string }
	events := make(chan sseMsg, 64)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		s := bufio.NewScanner(resp.Body)
		var ev sseMsg
		for s.Scan() {
			line := s.Text()
			if line == "" {
				if ev.name != "" {
					events <- ev
				}
				ev = sseMsg{}
			} else if strings.HasPrefix(line, "event: ") {
				ev.name = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				ev.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	t.Cleanup(func() {
		_ = resp.Body.Close()
		wstestutil.WaitSignal(t, "rail SSE reader joined", readerDone)
	})

	waitEvent := func(want string, minRev uint64, matchRev bool) uint64 {
		t.Helper()
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatal("rail SSE closed")
				}
				if ev.name != want {
					continue
				}
				if !matchRev {
					return 0
				}
				var v struct {
					Revision uint64 `json:"rev"`
					Remote   int    `json:"remote"`
				}
				if err := json.Unmarshal([]byte(ev.data), &v); err != nil {
					t.Fatal(err)
				}
				if v.Revision >= minRev {
					return v.Revision
				}
			case <-timer.C:
				t.Fatalf("missing %s event", want)
			}
		}
	}
	// The initial region event is flushed only after lockStream.send armed its watch.
	waitEvent("region", 0, false)

	state := t.TempDir()
	holders := wsholdertest.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName)})
	t.Cleanup(holders.Close)
	h := openHostedExecWithHolders(state, holders, nil, link, io.Discard, nil)
	if h == nil {
		t.Fatal("openHostedExecWithHolders returned nil")
	}
	t.Cleanup(func() { _ = h.Close() })

	firstRev := waitEvent("locks", 0, true)
	link.LockProjection().Track(uuid.NewString(), execjob.LockMeta{ExecID: "exec_hosted_wake", Lane: "heavy", Profile: "build"})
	nextRev := waitEvent("locks", firstRev+1, true)
	if nextRev <= firstRev {
		t.Fatalf("expected revision advance after Track, got %d <= %d", nextRev, firstRev)
	}
}

// TestHostedExecSurvivesAnOldDaemonAndReopens is the T0 holder check: a new
// daemon starts a job under a holder with an exit copy and goes; an older
// daemon, which knows no exec holders, attaches it, and its stop and
// generic cleanup remove the holder's directory with exit.json and persist
// nothing; the new daemon then reopens and reads the job's terminal status
// from the exit copy.
func TestHostedExecSurvivesAnOldDaemonAndReopens(t *testing.T) {
	skipWithoutPOSIXShell(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	state := t.TempDir()
	holdersDir := filepath.Join(state, wsholder.DirName)
	exits := filepath.Join(state, hostedExecExitsName)
	open := func() (*execjob.Hosted, *wsholdertest.Host, *hostedExecLink) {
		link := &hostedExecLink{}
		m := wsholdertest.New(wsholder.Options{Dir: holdersDir, Python: python, OnExit: link.onExit(func(wsholder.Descriptor, wsholder.Exit) error { return nil })})
		m.AddSink(link)
		store, err := execjob.OpenHostedStore(filepath.Join(state, hostedExecStoreName))
		if err != nil {
			t.Fatal(err)
		}
		h, err := execjob.NewHosted(execjob.HostedOptions{Holders: m, Store: store, Sessions: allowSessions{}, ExitDir: exits, Window: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		link.hosted.Store(h)
		h.Start()
		return h, m, link
	}
	newDaemon, newHolders, _ := open()
	root := t.TempDir()
	v, err := newDaemon.Launch(context.Background(), make(chan struct{}), execjob.HostedLaunch{Owner: "lead", Tool: "exec.shell", Root: root, Cwd: root, Argv: []string{"/bin/sh", "-c", "sleep 30"}, Environ: os.Environ()})
	if err != nil || v.Outcome != execjob.OutcomeConverted {
		t.Fatalf("launch = %+v, %v", v, err)
	}
	// The new daemon goes; its job's holder keeps running.
	_ = newDaemon.Close()
	newHolders.Close()

	// The older daemon: a plain manager whose exit hook persists only lead
	// holders (cmd/ws-mcp persistHolderExit before exec holders existed).
	old := wsholder.New(wsholder.Options{Dir: holdersDir, Python: python, OnExit: func(desc wsholder.Descriptor, exit wsholder.Exit) error {
		var s struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(desc.Session, &s) != nil || s.Kind != "lead" {
			return nil
		}
		t.Fatalf("the old daemon persisted an exec holder")
		return nil
	}})
	old.Scan()
	var attached bool
	for _, info := range old.List().Holders {
		if info.ID == v.HolderID && info.Attached {
			attached = true
		}
	}
	if !attached {
		t.Fatalf("the old daemon did not attach the job's holder: %+v", old.List())
	}
	// The old daemon's stop (its holder drawer's) and generic cleanup.
	if err := old.Stop(v.HolderID); err != nil {
		t.Fatal(err)
	}
	old.Close()
	if _, err := os.Stat(filepath.Join(holdersDir, v.HolderID)); !os.IsNotExist(err) {
		t.Fatalf("the old cleanup left the holder directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(exits, v.ID+".json")); err != nil {
		t.Fatalf("the exit copy did not survive the old cleanup: %v", err)
	}

	reopened, reopenedHolders, _ := open()
	t.Cleanup(func() {
		_ = reopened.Close()
		reopenedHolders.Close()
	})
	got, err := reopened.Get("lead", v.ID)
	if err != nil || got.State != execjob.HostedExited || got.Signal == nil || got.Notice != execjob.NoticeDelivered {
		t.Fatalf("reopened job = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(exits, v.ID+".json")); !os.IsNotExist(err) {
		t.Fatalf("the consumed exit copy stays: %v", err)
	}
}

// hostedExecDaemon is one daemon generation's hosted exec jobs over the
// holders directory of state, with real session holders.
type hostedExecDaemon struct {
	hosted   *execjob.Hosted
	holders  *wsholdertest.Host
	sessions *recordingSessions
}

// recordingSessions runs every call at once and records the notices.
type recordingSessions struct {
	allowSessions
	notices chan string
}

func (s *recordingSessions) Notify(id string, gen uint64, eventID, text string) (execjob.NoticeOutcome, error) {
	s.notices <- eventID + "|" + text
	return execjob.NoticeAccepted, nil
}

func openHostedExecDaemon(t *testing.T, state string, window time.Duration) *hostedExecDaemon {
	t.Helper()
	sessions := &recordingSessions{notices: make(chan string, 8)}
	return openHostedExecDaemonWith(t, state, window, sessions)
}

// openHostedExecDaemonWith is openHostedExecDaemon over the given sessions.
func openHostedExecDaemonWith(t *testing.T, state string, window time.Duration, owner execjob.HostedSessions) *hostedExecDaemon {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	link := &hostedExecLink{}
	m := wsholdertest.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName), Python: python, OnExit: link.onExit(func(wsholder.Descriptor, wsholder.Exit) error { return nil })})
	m.AddSink(link)
	// The manager scans, and attaches, before the jobs bind: as in the
	// daemon, where the first scan runs inside StartDaemon.
	m.Scan()
	store, err := execjob.OpenHostedStore(filepath.Join(state, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	sessions, _ := owner.(*recordingSessions)
	h, err := execjob.NewHosted(execjob.HostedOptions{Holders: m, Store: store, Sessions: owner, ExitDir: filepath.Join(state, hostedExecExitsName), Window: window})
	if err != nil {
		t.Fatal(err)
	}
	link.hosted.Store(h)
	h.Start()
	return &hostedExecDaemon{hosted: h, holders: m, sessions: sessions}
}

func (d *hostedExecDaemon) close() {
	_ = d.hosted.Close()
	d.holders.Close()
}

func (d *hostedExecDaemon) stopAll() {
	for _, info := range d.holders.List().Holders {
		_ = d.holders.Stop(info.ID)
	}
}

func waitNotice(t *testing.T, d *hostedExecDaemon, what string) string {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case n := <-d.sessions.notices:
		return n
	case <-timer.C:
		t.Fatalf("no notice: %s", what)
		return ""
	}
}

// TestHostedExecChildEndsUnderAnOldDaemon: the job's child ends while an
// older daemon holds its holder (which then lingers, attached, as that
// daemon never stops an exec holder); the reopened new daemon attaches it
// before its jobs bind, replays its ring, and ends the job with the exit
// record, one notice, and the holder's stop.
func TestHostedExecChildEndsUnderAnOldDaemon(t *testing.T) {
	skipWithoutPOSIXShell(t)
	state := t.TempDir()
	first := openHostedExecDaemon(t, state, 100*time.Millisecond)
	root := t.TempDir()
	v, err := first.hosted.Launch(context.Background(), make(chan struct{}), execjob.HostedLaunch{Owner: "lead", Tool: "exec.shell", Root: root, Cwd: root, Argv: []string{"/bin/sh", "-c", "sleep 0.6; echo done-under-old"}, Environ: os.Environ()})
	if err != nil || v.Outcome != execjob.OutcomeConverted {
		t.Fatalf("launch = %+v, %v", v, err)
	}
	first.close()
	old := wsholder.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName)})
	old.Scan()
	wstestutil.Wait(t, "the child ends under the old daemon", func() (bool, string) {
		listing := old.List()
		for _, info := range listing.Holders {
			if info.ID == v.HolderID && info.Child != nil && info.Child.State == "exited" {
				return true, ""
			}
		}
		return false, fmt.Sprintf("%+v", listing)
	})
	old.Close() // detaches; the holder lingers

	second := openHostedExecDaemon(t, state, 100*time.Millisecond)
	t.Cleanup(func() {
		second.stopAll()
		second.close()
	})
	n := waitNotice(t, second, "the replayed exit")
	if !strings.HasPrefix(n, "exec:"+v.ID+":exit|") || !strings.Contains(n, "exited with code 0") || !strings.Contains(n, "done-under-old") {
		t.Fatalf("notice = %s", n)
	}
	waitFor(t, "the ended job's holder to go", func() bool {
		for _, info := range second.holders.List().Holders {
			if info.ID == v.HolderID {
				return false
			}
		}
		return true
	})
}

// TestHarnessKillSurvivalFixture is the producer side of the harness-kill
// survival check: the job runs under its own holder, not under the harness
// process that asked for it, so stopping that harness (here an
// independently stoppable stand-in process) leaves the job running, and the
// job's end still produces its owner's completion notice for the next
// harness process to take.
func TestHarnessKillSurvivalFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	skipWithoutPOSIXShell(t)
	state := t.TempDir()
	d := openHostedExecDaemon(t, state, 100*time.Millisecond)
	t.Cleanup(func() {
		d.stopAll()
		d.close()
	})
	harness := exec.Command("sleep", "60")
	if err := harness.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = harness.Process.Kill(); _ = harness.Wait() })
	root := t.TempDir()
	v, err := d.hosted.Launch(context.Background(), make(chan struct{}), execjob.HostedLaunch{Owner: "lead", Tool: "exec.run", Root: root, Cwd: root, Argv: []string{"/bin/sh", "-c", "sleep 1; echo survived"}, Environ: os.Environ(), Async: true})
	if err != nil || v.Outcome != execjob.OutcomeAsync {
		t.Fatalf("launch = %+v, %v", v, err)
	}
	if err := harness.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = harness.Wait()
	if got, _ := d.hosted.Get("lead", v.ID); got.State != execjob.HostedRunning {
		t.Fatalf("the job did not outlive its harness: %+v", got)
	}
	n := waitNotice(t, d, "the surviving job's end")
	if !strings.HasPrefix(n, "exec:"+v.ID+":exit|") || !strings.Contains(n, "survived") {
		t.Fatalf("notice = %s", n)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		return cond(), what
	})
}

// skipWithoutPOSIXShell skips a fixture whose job is a /bin/sh script: the
// holder spawns argv directly, and a Windows runner has no /bin/sh.
func skipWithoutPOSIXShell(t *testing.T) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("fixture runs a /bin/sh job; Windows has no /bin/sh")
	}
}
