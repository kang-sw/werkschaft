package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Production constructor, consumer, durable store and real holder image.
// Only the session authority is replaced.
type cutoverFixture struct {
	t      *testing.T
	dir    string
	host   wsagent.HolderHost
	hub    *holderhub.Hub
	legacy *wsholdertest.Host
	jobs   *execjob.Hosted
	events *cutoverEvents
	closed bool
}
type cutoverEvents struct {
	mu   sync.Mutex
	byID map[string][]wsholder.Event
}

func (s *cutoverEvents) HolderEvent(id string, e wsholder.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[id] = append(s.byID[id], e)
}
func (s *cutoverEvents) snapshot(id string) []wsholder.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wsholder.Event(nil), s.byID[id]...)
}
func cutoverIdentity(t *testing.T, stamp string) core.ExecutableIdentity {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX pipe fixture; native Windows acceptance is separate")
	}
	id, err := core.HashExecutable(buildDashboardTestBin(t, stamp), nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
func newCutoverFixture(t *testing.T, dir string, identity core.ExecutableIdentity, observe core.Observer) *cutoverFixture {
	t.Helper()
	f := &cutoverFixture{t: t, dir: dir, events: &cutoverEvents{byID: map[string][]wsholder.Event{}}}
	// Replacement detaches clients via close(false); final teardown must still
	// stop the detached generation, including when the successor never opens.
	t.Cleanup(func() {
		if identity.Path != "" {
			cleanupHolderGeneration(t, dir, identity, nil)
		} else {
			h := wsholdertest.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName)})
			go h.Run()
			h.Scan()
			h.StopAll()
			h.Close()
		}
	})
	link := &hostedExecLink{}
	var hostedHolders execjob.HostedHolders
	if identity.Path == "" {
		f.legacy = wsholdertest.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName), OnExit: link.onExit(persistHolderExit(dir))})
		f.legacy.AddSink(link)
		f.host = f.legacy
		hostedHolders = f.legacy
		go f.legacy.Run()
	} else {
		f.hub = newDashboardHoldersWithCore(dir, io.Discard, link, core.EnsureOptions{CacheDir: dir, Executable: identity, Observe: observe})
		f.host, hostedHolders = f.hub, f.hub
	}
	f.host.AddSink(f.events)
	store, err := execjob.OpenHostedStore(filepath.Join(dir, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	f.jobs, err = execjob.NewHosted(execjob.HostedOptions{Holders: hostedHolders, Store: store, Sessions: allowSessions{}, ExitDir: filepath.Join(dir, hostedExecExitsName), Log: io.Discard})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	link.hosted.Store(f.jobs)
	f.jobs.Start()
	t.Cleanup(func() { f.close(true) })
	return f
}
func (f *cutoverFixture) close(stop bool) {
	if f.closed {
		return
	}
	f.closed = true
	if stop {
		var r wsholder.StopAllResult
		var release func()
		if f.hub != nil {
			r, release = f.hub.StopAllFenced()
		} else {
			r, release = f.legacy.StopAllFenced()
		}
		release()
		if len(r.Remaining) > 0 {
			f.t.Errorf("fixture survivors: %+v", r.Remaining)
		}
	}
	if f.hub != nil {
		f.hub.Close()
	} else {
		f.legacy.Close()
	}
	_ = f.jobs.Close()
}
func (f *cutoverFixture) launch(line string, async, open bool) execjob.HostedView {
	f.t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(f.t, 30*time.Second))
	defer cancel()
	v, err := f.jobs.Launch(ctx, nil, execjob.HostedLaunch{Owner: "lead", Tool: "exec.run", Root: f.dir, Cwd: f.dir, Argv: []string{"/bin/sh", "-c", line}, Environ: os.Environ(), Async: async, StdinOpen: open, Window: 20 * time.Second})
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}
func (f *cutoverFixture) ended(id string, code int) execjob.HostedView {
	f.t.Helper()
	var v execjob.HostedView
	wstestutil.WaitFor(f.t, 10*time.Second, "durable exec exit", func() (bool, string) {
		var err error
		v, err = f.jobs.Get("lead", id)
		return err == nil && v.Terminal(), fmt.Sprintf("%+v %v", v, err)
	})
	if v.State != execjob.HostedExited || v.ExitCode == nil || *v.ExitCode != code {
		f.t.Fatalf("exit: %+v", v)
	}
	return v
}
func (f *cutoverFixture) pipe(kind string) (string, int) {
	f.t.Helper()
	session, _ := json.Marshal(map[string]string{"kind": kind})
	id, err := f.host.LaunchWith(wsholder.LaunchSpec{Session: session})
	if err != nil {
		f.t.Fatal(err)
	}
	st, err := f.host.Spawn(id, wsholder.SpawnSpec{Argv: []string{"/bin/sh", "-c", "printf 'ready\\n'; while IFS= read -r line; do printf '%s\\n' $line; done"}, Cwd: f.dir, Mode: "pipe"})
	if err != nil {
		f.t.Fatal(err)
	}
	f.waitOutput(id, "ready\n")
	return id, st.PID
}
func (f *cutoverFixture) waitOutput(id, want string) {
	f.t.Helper()
	wstestutil.Wait(f.t, "pipe output "+want, func() (bool, string) {
		var b bytes.Buffer
		for _, e := range f.events.snapshot(id) {
			if e.Event == "output" {
				b.Write(e.Data)
			}
		}
		return strings.Contains(b.String(), want), b.String()
	})
}
func cutoverRecords(t *testing.T, dir string) []core.Record {
	t.Helper()
	d, err := core.Discover(context.Background(), core.DiscoveryOptions{CacheDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	var out []core.Record
	for _, x := range d {
		if x.Err != nil {
			t.Fatal(x.Err)
		}
		out = append(out, x.Record)
	}
	return out
}
func cutoverRaw(id string) string {
	p := strings.LastIndexByte(id, '-')
	return strings.TrimPrefix(id[:p], "gc-") + ":" + id[p+1:]
}
func cutoverAcked(t *testing.T, dir, id string) {
	t.Helper()
	raw := cutoverRaw(id)
	for _, r := range cutoverRecords(t, dir) {
		if !strings.HasPrefix(raw, r.ID+":") {
			continue
		}
		c, err := core.Attach(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		wstestutil.Wait(t, "persisted child acknowledgement", func() (bool, string) {
			st, err := c.Status(context.Background(), raw)
			return err == nil && st.Acked, fmt.Sprintf("%+v %v", st, err)
		})
		return
	}
	t.Fatal("child generation missing")
}
func TestProductionCoreCutover(t *testing.T) {
	identity := cutoverIdentity(t, "")
	dir := t.TempDir()
	f := newCutoverFixture(t, dir, identity, nil)
	lead, leadPID := f.pipe("lead")
	worker, workerPID := f.pipe("agent-worker")
	syncJob := f.launch("printf 'out\\n'; printf 'err\\n' >&2; exit 7", false, false)
	if syncJob.Outcome != execjob.OutcomeDone {
		t.Fatalf("sync outcome: %+v", syncJob)
	}
	f.ended(syncJob.ID, 7)
	cutoverAcked(t, dir, syncJob.HolderID)
	asyncJob := f.launch("printf 'waiting\\n'; read -r line; printf '%s\\n' $line; exit 3", true, true)
	if asyncJob.Outcome != execjob.OutcomeAsync {
		t.Fatalf("async outcome: %+v", asyncJob)
	}
	if _, err := f.jobs.Write("lead", asyncJob.ID, []byte("answer\n"), true); err != nil {
		t.Fatal(err)
	}
	f.ended(asyncJob.ID, 3)
	_, tail, err := f.jobs.Tail("lead", asyncJob.ID, 4096)
	if err != nil || string(tail.Data) != "waiting\nanswer\n" || tail.Start != 0 || tail.Written != 15 {
		t.Fatalf("tail %+v %v", tail, err)
	}
	records := cutoverRecords(t, dir)
	if len(records) != 1 {
		t.Fatalf("generations: %d", len(records))
	}
	c, err := core.Attach(context.Background(), records[0])
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for id, kind := range map[string]string{lead: "lead", worker: "worker", asyncJob.HolderID: "exec"} {
		st, err := c.Status(context.Background(), cutoverRaw(id))
		if err != nil || st.Kind != kind {
			t.Fatalf("kind %s: %+v %v", id, st, err)
		}
	}
	for _, info := range f.hub.List().Holders {
		if info.ID == lead && (info.PID != leadPID || info.PID == records[0].PID) {
			t.Fatalf("lead metric %+v", info)
		}
		if info.ID == worker && (info.PID != workerPID || info.PID == records[0].PID) {
			t.Fatalf("worker metric %+v", info)
		}
	}
	for _, name := range []string{"holders", "exec-exits"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("legacy state %s: %v", name, err)
		}
	}
	for _, job := range []execjob.HostedView{syncJob, asyncJob} {
		var end int64
		for _, ev := range f.events.snapshot(job.HolderID) {
			if ev.Event != "output" {
				continue
			}
			if ev.CombinedOffset == nil || *ev.CombinedOffset != end {
				t.Fatalf("offset %+v want %d", ev, end)
			}
			end += int64(len(ev.Data))
		}
	}
	t.Logf("production Core=%d children lead=%d worker=%d; sync exit=7 async exit=3; zero Python holder namespace/exit copies", records[0].PID, leadPID, workerPID)
}
func TestProductionCoreRestartGenerationsAndOrphanSweep(t *testing.T) {
	identity := cutoverIdentity(t, "")
	dir := t.TempDir()
	f := newCutoverFixture(t, dir, identity, nil)
	lead, _ := f.pipe("lead")
	worker, _ := f.pipe("agent-worker")
	job := f.launch("printf 'before\\n'; read -r line; printf '%s\\n' $line; exit 9", true, true)
	f.waitOutput(job.HolderID, "before\n")
	survivor := f.launch("read -r line; printf '%s\n' $line; exit 4", true, true)
	records := cutoverRecords(t, dir)
	f.close(false)
	p, err := os.FindProcess(job.PID)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Kill(); err != nil {
		t.Fatal(err)
	}
	identity2 := cutoverIdentity(t, "0.54.2-cutover-fixture")
	g := newCutoverFixture(t, dir, identity2, nil)
	wstestutil.Wait(t, "disconnected exec durable exit", func() (bool, string) {
		v, err := g.jobs.Get("lead", job.ID)
		return err == nil && v.Terminal() && v.Signal != nil, fmt.Sprintf("%+v %v", v, err)
	})
	cutoverAcked(t, dir, job.HolderID)
	for _, id := range []string{lead, worker} {
		if err := g.host.Input(id, []byte("after\n"), false); err != nil {
			t.Fatal(err)
		}
		g.waitOutput(id, "after\n")
	}
	if _, err := g.jobs.Write("lead", survivor.ID, []byte("live-exec\n"), true); err != nil {
		t.Fatal(err)
	}
	g.ended(survivor.ID, 4)
	cutoverAcked(t, dir, survivor.HolderID)

	newChild, _ := g.pipe("agent-worker")
	if strings.HasPrefix(newChild, "gc-"+records[0].ID+"-") {
		t.Fatal("new hash reused old generation")
	}
	if got := cutoverRecords(t, dir); len(got) != 2 {
		t.Fatalf("generations=%d", len(got))
	}
	orphan, err := g.hub.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage("{\"kind\":\"exec\",\"exec_id\":\"exec_unowned\"}")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.hub.Spawn(orphan, wsholder.SpawnSpec{Argv: []string{"/bin/sh", "-c", "read -r line"}, Cwd: dir, Mode: "pipe"}); err != nil {
		t.Fatal(err)
	}
	g.close(false)
	h := newCutoverFixture(t, dir, identity2, nil)
	_ = h
	cutoverAcked(t, dir, orphan)
	t.Log("live lead/worker reattached, disconnected exec persisted, two binary generations, unowned exec stopped/acked")
}
func TestProductionLegacyDrain(t *testing.T) {
	identity := cutoverIdentity(t, "")
	dir := t.TempDir()
	old := newCutoverFixture(t, dir, core.ExecutableIdentity{}, nil)
	lead, _ := old.pipe("lead")
	worker, _ := old.pipe("agent-worker")
	job := old.launch("printf 'old\\n'; read -r line; printf '%s\\n' $line; exit 6", true, true)
	old.waitOutput(job.HolderID, "old\n")
	old.close(false)
	f := newCutoverFixture(t, dir, identity, nil)
	for _, id := range []string{lead, worker} {
		if err := f.host.Input(id, []byte("drained\n"), false); err != nil {
			t.Fatal(err)
		}
		f.waitOutput(id, "drained\n")
	}
	if _, err := f.jobs.Write("lead", job.ID, []byte("drained\n"), true); err != nil {
		t.Fatal(err)
	}
	f.ended(job.ID, 6)
	for _, id := range []string{lead, worker} {
		if err := f.host.Stop(id); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("pre-cutover Python lead/worker/exec reattached, replayed, stopped through production Hub")
}
func TestProductionHolderHTTPPartialAndStop(t *testing.T) {
	identity := cutoverIdentity(t, "")
	dir := t.TempDir()
	f := newCutoverFixture(t, dir, identity, nil)
	a, pid := f.pipe("lead")
	b, _ := f.pipe("agent-worker")
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Holders: f.hub, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	request := cutoverHTTP(t, d)
	status, body := request("GET", "/holders")
	if status != 200 || !bytes.Contains(body, []byte(a)) || !bytes.Contains(body, []byte(b)) {
		t.Fatalf("holders %d %s", status, body)
	}
	status, body = request("GET", "/holders/metrics")
	if status != 200 || !bytes.Contains(body, []byte(fmt.Sprintf("\"pid\":%d", pid))) {
		t.Fatalf("metrics %d %s", status, body)
	}
	status, body = request("POST", "/holders/"+a+"/stop")
	if status != 204 {
		t.Fatalf("stop %d %s", status, body)
	}
	cutoverAcked(t, dir, a)
	st, err := f.host.Status(b)
	if err != nil || st.Child.State != "running" {
		t.Fatalf("sibling %+v %v", st, err)
	}
	bad := filepath.Join(dir, "holders-go", "unknown.json")
	if err := os.WriteFile(bad, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	status, body = request("POST", "/shutdown/all")
	if status != 409 || !bytes.Contains(body, []byte("remaining")) {
		t.Fatalf("partial %d %s", status, body)
	}
	f.pipe("agent-worker")
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	f.close(false)
	g := newCutoverFixture(t, dir, identity, nil)
	r, release := g.hub.StopAllFenced()
	release()
	if len(r.Remaining) != 0 {
		t.Fatalf("full stop %+v", r)
	}
	g.close(false)
	t.Log("HTTP listing/child metrics/target stop/partial 409/accepting launch verified")
}

// Flood while detached, then hold the child alive until replay is verified.
// The TCP handshake belongs to the fixture, not holder state storage.
func TestProductionCoreDetachedTail(t *testing.T) {
	identity := cutoverIdentity(t, "")
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	for _, mode := range []string{"stdout", "runs"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			f := newCutoverFixture(t, dir, identity, nil)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			script := "import socket,sys,os\ns=socket.create_connection(sys.argv[1].rsplit(':',1));s.sendall(b'ready\\n');s.recv(1)\nfor i in range(4096):\n os.write(2 if sys.argv[2]=='runs' and i%2 else 1,b'x\\n'*512)\ns.sendall(b'done\\n');s.recv(1)\n"
			// create_connection expects an integer TCP port.
			script = strings.Replace(script, "sys.argv[1].rsplit(':',1)", "(sys.argv[1].rsplit(':',1)[0],int(sys.argv[1].rsplit(':',1)[1]))", 1)
			id, err := f.host.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage("{\"kind\":\"exec\"}")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.host.Spawn(id, wsholder.SpawnSpec{Argv: []string{python, "-u", "-c", script, listener.Addr().String(), mode}, Cwd: dir, Mode: "pipe"}); err != nil {
				t.Fatal(err)
			}
			if tcp, ok := listener.(*net.TCPListener); ok {
				_ = tcp.SetDeadline(wstestutil.Deadline(t, 10*time.Second))
			}
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(wstestutil.Deadline(t, 20*time.Second))
			reader := bufio.NewReader(conn)
			if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("ready %q %v", line, err)
			}
			f.close(false)
			if _, err := conn.Write([]byte("g")); err != nil {
				t.Fatal(err)
			}
			if line, err := reader.ReadString('\n'); err != nil || line != "done\n" {
				t.Fatalf("flood %q %v", line, err)
			}
			g := newCutoverFixture(t, dir, identity, nil)
			const total = 4 << 20
			wstestutil.Wait(t, "last MiB replayed", func() (bool, string) {
				evs := g.events.snapshot(id)
				var end int64
				for _, ev := range evs {
					if ev.Event == "output" && ev.CombinedOffset != nil {
						end = *ev.CombinedOffset + int64(len(ev.Data))
					}
				}
				return end == total, fmt.Sprintf("end=%d events=%d", end, len(evs))
			})
			var retained []byte
			var end int64 = -1
			for _, ev := range g.events.snapshot(id) {
				if ev.Event != "output" {
					continue
				}
				if ev.CombinedOffset == nil {
					t.Fatal("missing absolute offset")
				}
				if end >= 0 && *ev.CombinedOffset != end {
					t.Fatalf("gap inside retained window %d -> %d", end, *ev.CombinedOffset)
				}
				end = *ev.CombinedOffset + int64(len(ev.Data))
				retained = append(retained, ev.Data...)
			}
			if len(retained) < 1<<20 || !bytes.Equal(retained[len(retained)-(1<<20):], bytes.Repeat([]byte("x\n"), 1<<19)) {
				t.Fatalf("retained raw bytes=%d", len(retained))
			}
			if _, err := conn.Write([]byte("q")); err != nil {
				t.Fatal(err)
			}
			cutoverAcked(t, dir, id)
			t.Logf("mode=%s raw=%d replay=%d contiguous tail>=1MiB", mode, total, len(retained))
		})
	}
}

func cutoverHTTP(t *testing.T, d *wsdashboard.Daemon) func(string, string) (int, []byte) {
	t.Helper()
	base := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}
	// Obtain the normal machine-issued localhost browser credential.
	authReq, _ := http.NewRequest("POST", base+"/auth/cookie", nil)
	authReq.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	resp, err := client.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	var credential struct{ Name, Value string }
	if err = json.NewDecoder(resp.Body).Decode(&credential); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cookies := []*http.Cookie{{Name: credential.Name, Value: credential.Value}}
	request := func(method, path string) (int, []byte) {
		t.Helper()
		r, _ := http.NewRequest(method, base+path, nil)
		r.Header.Set("Origin", base)
		r.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	return request
}

func TestProductionHolderHTTPFullStop(t *testing.T) {
	identity := cutoverIdentity(t, "")
	dir := t.TempDir()
	old := newCutoverFixture(t, dir, core.ExecutableIdentity{}, nil)
	legacyID, _ := old.pipe("agent-worker")
	old.close(false)
	f := newCutoverFixture(t, dir, identity, nil)
	const reply = "fullquitlead"
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: reply, Hosted: true}); err != nil {
		t.Fatal(err)
	}
	session, _ := json.Marshal(map[string]string{"kind": "lead", "reply_id": reply})
	lead, err := f.hub.LaunchWith(wsholder.LaunchSpec{Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.hub.Spawn(lead, wsholder.SpawnSpec{Argv: []string{"/bin/sh", "-c", "printf 'ready\n'; read -r line"}, Cwd: dir, Mode: "pipe"}); err != nil {
		t.Fatal(err)
	}
	job := f.launch("read -r line", true, true)
	records := cutoverRecords(t, dir)
	c, err := core.Attach(context.Background(), records[0])
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Holders: f.hub, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	request := cutoverHTTP(t, d)
	status, body := request("GET", "/holders")
	if status != 200 || !bytes.Contains(body, []byte(legacyID)) || !bytes.Contains(body, []byte(lead)) {
		t.Fatalf("merged listing %d %s", status, body)
	}
	status, body = request("POST", "/shutdown/all")
	if status != 202 || !bytes.Contains(body, []byte("shutting_down")) {
		t.Fatalf("full stop %d %s", status, body)
	}
	f.close(false)
	row, err := wsdashboard.ReadRegistration(dir, reply)
	if err != nil || row.HostExitCode == nil || row.HostExitSignal == nil || row.HostStoppedAt == "" {
		t.Fatalf("lead exit %+v %v", row, err)
	}
	// Read the durable store after the HTTP ack; the daemon has detached jobs.
	rows, err := execjob.OpenHostedStore(filepath.Join(dir, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	persisted, err := rows.Load()
	if err != nil {
		t.Fatal(err)
	}
	var ended bool
	for _, r := range persisted {
		if r.ID == job.ID {
			ended = r.State == execjob.HostedExited
		}
	}
	if !ended {
		t.Fatalf("exec exit not durable: %+v", persisted)
	}
	for _, id := range []string{lead, job.HolderID} {
		st, err := c.Status(context.Background(), cutoverRaw(id))
		// Shutdown may already have closed the observer connection; success itself
		// is only returned by Core after finalInventory proved every exit acked.
		if err == nil && !st.Acked {
			t.Fatalf("unacked %s: %+v", id, st)
		}
	}
	f.close(false)
	t.Log("HTTP full quit stopped legacy and Core; lead registration and exec terminal row persisted")
}

func TestProductionCoreMCPExec(t *testing.T) {
	identity := cutoverIdentity(t, "")
	for _, owner := range []string{"lead", "worker"} {
		t.Run(owner, func(t *testing.T) {
			root, state := t.TempDir(), t.TempDir()
			if output, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
				t.Fatalf("fixture git init: %s %v", output, err)
			}
			f := newCutoverFixture(t, state, identity, nil)
			hello := wsdashboard.ProxyHello{Protocol: wsdashboard.ProxyProtocol, Mode: wsdashboard.ProxyModeMCP, Cwd: root, ProjectRoot: root, OwnerPID: os.Getpid(), Harness: "claude", Version: "0.54.2", Conversation: owner,
				Env: map[string]string{"WS_CACHE_HOME": t.TempDir(), "WS_CONFIG_HOME": t.TempDir(), "WS_MCP_NO_DASHBOARD": "1", "WS_MCP_NO_AGENT": "0", "WS_MCP_ALLOWED_TOOLS": "ferrule,exec.run,exec.write,exec.list", wsagent.EnvPermissionLevel: "", wsagent.EnvPiToken: "", wsagent.EnvPiEndpoint: ""}}
			hello.Env["PATH"] = os.Getenv("PATH")
			hello.Env["HOME"] = t.TempDir()
			agents := &httpTokenAgents{token: "core-exec-token", void: make(chan struct{}), hello: hello}
			proxy := &proxyHost{logw: io.Discard}
			proxy.exec.Store(f.jobs)
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "0.54.2", Proxy: proxy, Agents: agents, Log: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			url := fmt.Sprintf("http://127.0.0.1:%d%s", d.Endpoint().Port, wsdashboard.ProxyHTTPPath)
			client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}
			seq := 0
			post := func(method string, params any) string {
				t.Helper()
				seq++
				raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": seq, "method": method, "params": params})
				req, _ := http.NewRequest("POST", url, bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+agents.token)
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				raw, err = io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				var decoded struct {
					Error  any
					Result struct {
						IsError bool
						Content []struct{ Text string }
					}
				}
				if err = json.Unmarshal(raw, &decoded); err != nil || decoded.Error != nil || decoded.Result.IsError {
					t.Fatalf("MCP %s: %s (%v)", method, raw, err)
				}
				var texts []string
				for _, c := range decoded.Result.Content {
					texts = append(texts, c.Text)
				}
				return strings.Join(texts, "\n")
			}
			post("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "claude-code", "version": "2.1.326"}})
			login := post("tools/call", map[string]any{"name": "ferrule", "arguments": map[string]any{"root": root}})
			var key string
			for _, line := range strings.Split(login, string(rune(10))) {
				if value, ok := strings.CutPrefix(line, "session_key: "); ok {
					key = strings.TrimSpace(value)
				}
			}
			if key == "" {
				t.Fatalf("no session key: %s", login)
			}

			call := func(name string, args map[string]any) string {
				args["session_key"] = key
				return post("tools/call", map[string]any{"name": name, "arguments": args})
			}
			text := call("exec.run", map[string]any{"exe": "/bin/sh", "args": []string{"-c", "printf 'mcp-sync\n'; exit 7"}})
			if !strings.Contains(text, "mcp-sync") {
				t.Fatalf("sync output %s", text)
			}
			views, _ := f.jobs.List(owner)
			if len(views) != 1 || views[0].ExitCode == nil || *views[0].ExitCode != 7 {
				t.Fatalf("sync %+v", views)
			}
			syncID := views[0].ID
			text = call("exec.run", map[string]any{"exe": "/bin/sh", "args": []string{"-c", "read -r line; printf '%s\n' $line; exit 3"}, "async": true, "stdin_open": true})
			if !strings.Contains(text, "started async") {
				t.Fatalf("async response %s", text)
			}
			views, _ = f.jobs.List(owner)
			var async execjob.HostedView
			for _, v := range views {
				if v.ID != syncID {
					async = v
				}
			}
			if async.ID == "" || !strings.HasPrefix(async.HolderID, "gc-") {
				t.Fatalf("async %+v", views)
			}
			call("exec.write", map[string]any{"exec_id": async.ID, "data": "mcp-async\n", "eof": true})
			wstestutil.Wait(t, "MCP async terminal", func() (bool, string) {
				v, e := f.jobs.Get(owner, async.ID)
				return e == nil && v.Terminal() && v.ExitCode != nil && *v.ExitCode == 3, fmt.Sprintf("%+v %v", v, e)
			})
			_, tail, err := f.jobs.Tail(owner, async.ID, 4096)
			if err != nil || string(tail.Data) != "mcp-async\n" {
				t.Fatalf("async output %+v %v", tail, err)
			}
			t.Log("authenticated token-bound exec.run sync and async plus exec.write use Core")
		})
	}
}
