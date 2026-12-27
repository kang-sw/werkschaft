package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardPublishesAfterWorkerRejoinBeforeClosedPresentation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, _ := workerRecoveryHarness(t, BackendClaude)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	h.runner.SetEndpoint(fmt.Sprintf("http://127.0.0.1:%d", port))
	worker, _ := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	token := h.record(worker).MCPToken
	if token == "" {
		t.Fatal("worker started without a persisted bearer")
	}
	h.runner.Close()
	h.holders.restart()

	const retained = 64
	dir := h.opts.Dir
	for i := range retained {
		id := fmt.Sprintf("closed%04d", i)
		session := wsdashboard.SessionDir(dir, id)
		if err := os.MkdirAll(session, 0o700); err != nil {
			t.Fatal(err)
		}
		rec := Record{ReplyID: id, WSKey: "fixture", Root: h.root, Backend: BackendClaude,
			ClosedAt: h.opts.Now().UTC().Format(time.RFC3339), Parent: &ParentRef{Kind: ParentConversation, ReplyID: worker}}
		if err := writeRecord(session, rec); err != nil {
			t.Fatal(err)
		}
		snapshot, err := json.Marshal(wslive.Snapshot{ReplyID: id})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wslive.SnapshotPath(session), snapshot, 0o600); err != nil {
			t.Fatal(err)
		}
		evidence := wslive.ObservedRecord{ModelObservation: wslive.ModelObservation{
			ID: "fixture-response", Model: "fixture-observed", Source: "claude.assistant", At: 1,
		}}
		if err := wslive.WriteObserved(session, []wslive.ObservedRecord{evidence}); err != nil {
			t.Fatal(err)
		}
	}
	scanning, releaseScan := h.gateScan()
	hydrating, hydrate := make(chan struct{}), make(chan struct{})
	var reading, release sync.Once
	releaseHydration := func() { release.Do(func() { close(hydrate) }) }
	h.opts.closedSnapshotRead = func(string) { reading.Do(func() { close(hydrating); <-hydrate }) }
	runner := NewRunner(h.opts)
	var daemon *wsdashboard.Daemon
	started := make(chan struct{})
	home := t.TempDir()
	go func() {
		daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: home, Port: port, Agents: runner})
		close(started)
	}()
	defer func() {
		releaseScan()
		releaseHydration()
		<-started
		if daemon != nil {
			daemon.Close()
		}
	}()
	wait(t, "holder scan", scanning)
	if _, err := wsdashboard.ReadEndpoint(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("endpoint was visible before bearer restore: %v", err)
	}
	releaseScan()
	wait(t, "daemon startup", started)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range runner.Children(ParentRef{Kind: ParentConversation, ReplyID: worker}) {
		runner.scheduleClosedHydration(row.ID)
	}
	wait(t, "on-demand closed presentation read", hydrating)
	if hello, _, ok := runner.ResolveMCPToken(token); !ok || hello.Conversation != worker {
		t.Fatal("initially published daemon did not restore the held worker")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	if _, err := wsdashboard.Health(ctx, client, daemon.Endpoint()); err != nil {
		t.Fatalf("health with presentation blocked: %v", err)
	}
	parent := ParentRef{Kind: ParentConversation, ReplyID: worker}
	if rows := runner.Children(parent); len(rows) != retained || rows[0].Observed != nil {
		t.Fatalf("pending child rail: got %d rows", len(rows))
	}
	releaseHydration()
	eventually(t, "observations in the child rail", func() bool {
		for _, row := range runner.Children(parent) {
			if row.Observed == nil || row.Observed.Model != "fixture-observed" {
				return false
			}
		}
		return true
	})
}

// A surviving worker's request that arrives while the daemon still starts
// waits for the startup, however long, and never spends the runner's bounded
// rejoin wait: a miss would force a needless tool-table check on the worker.
func TestHeldWorkerRequestOutlastsRejoinWaitDuringStartup(t *testing.T) {
	previous := mcpRejoinWait
	mcpRejoinWait = 20 * time.Millisecond
	t.Cleanup(func() { mcpRejoinWait = previous })
	h, _ := workerRecoveryHarness(t, BackendClaude)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	h.runner.SetEndpoint(fmt.Sprintf("http://127.0.0.1:%d", port))
	worker, _ := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	token := h.record(worker).MCPToken
	if token == "" {
		t.Fatal("worker started without a persisted bearer")
	}
	h.runner.Close()
	h.holders.restart()

	scanning, releaseScan := h.gateScan()
	runner := NewRunner(h.opts)
	proxy := &workerSwapProxy{}
	home := t.TempDir()
	var daemon *wsdashboard.Daemon
	started := make(chan struct{})
	go func() {
		defer close(started)
		daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: h.opts.Dir, Home: home, Port: port, Version: h.opts.DaemonVersion, Agents: runner, Proxy: proxy})
	}()
	defer func() {
		releaseScan()
		<-started
		if daemon != nil {
			daemon.Close()
		}
	}()
	wstestutil.WaitSignal(t, "holder scan", scanning)
	hint, hintErr := wsdashboard.ReadStartupHint(h.opts.Dir)
	if hintErr != nil {
		t.Fatalf("startup hint while the worker rejoins: %v", hintErr)
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	written := make(chan struct{})
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { close(written) }})
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(hint.Port)+wsdashboard.ProxyHTTPPath,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if reqErr != nil {
		t.Fatal(reqErr)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	code := make(chan int, 1)
	go func() {
		resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}).Do(req)
		if err != nil {
			t.Errorf("held worker request: %v", err)
			code <- 0
			return
		}
		resp.Body.Close()
		code <- resp.StatusCode
	}()
	wstestutil.WaitSignal(t, "worker request sent", written)
	<-wstestutil.ShortTimeoutTimer(t, 10*mcpRejoinWait).C
	select {
	case got := <-code:
		t.Fatalf("worker request answered %d while the daemon still started", got)
	default:
	}
	runner.mu.Lock()
	misses := len(runner.mcpWaitMisses)
	runner.mu.Unlock()
	if misses != 0 {
		t.Fatalf("slow startup recorded %d rejoin misses", misses)
	}
	releaseScan()
	wstestutil.WaitSignal(t, "daemon startup", started)
	if err != nil {
		t.Fatal(err)
	}
	if got := <-code; got != http.StatusOK {
		t.Fatalf("held worker request = %d, want 200", got)
	}
	if hellos := proxy.takeHellos(); len(hellos) != 1 || hellos[0].Conversation != worker {
		t.Fatalf("held request hellos = %+v, want one for %s", hellos, worker)
	}
}

// TestInterruptedPreservesRetainedDurableTurn pins the scoped guard the
// cutover settlement relies on: interrupted() settles an ordinary open
// turn — including one carrying a DurableTurn — exactly as before, except
// for a consented cutover candidate whose serving gate is still open,
// where the retained durable input must not be settled (it resumes
// through resumeDurableTurn after serving instead). The protection
// lapses the moment serving closes and never applies to non-candidates.
func TestInterruptedPreservesRetainedDurableTurn(t *testing.T) {
	t.Parallel()
	newConv := func(t *testing.T) *conv {
		t.Helper()
		c, _ := restoreQueuedMailWorker(t, ProcessDurable, Record{
			ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
			Parent: &leadParent, TurnOpen: true, TurnMark: 1,
			DurableTurn: &durableTurnInput{ID: "running", Text: "initial"},
		})
		return c
	}
	protect := func(c *conv, serving chan struct{}, ids ...string) {
		c.r.startupMu.Lock()
		c.r.serving = serving
		c.r.startupMu.Unlock()
		c.r.setCutoverCandidates(ids)
	}
	settled := func(t *testing.T, c *conv) {
		t.Helper()
		if c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Result.Status != TurnInterrupted {
			t.Fatalf("interrupted did not settle as ordinary process loss: %+v last=%+v", c.rec, c.rec.LastTurn)
		}
	}

	t.Run("ordinary start settles", func(t *testing.T) {
		c := newConv(t)
		c.interrupted()
		settled(t, c)
	})
	t.Run("protected candidate retains", func(t *testing.T) {
		c := newConv(t)
		protect(c, make(chan struct{}), c.rec.ReplyID)
		c.interrupted()
		if !c.rec.TurnOpen || c.rec.DurableTurn == nil || c.rec.DurableTurn.ID != "running" || c.rec.LastTurn != nil {
			t.Fatalf("interrupted settled retained durable input during cutover: %+v", c.rec)
		}
	})
	t.Run("protection lapses at serving", func(t *testing.T) {
		c := newConv(t)
		serving := make(chan struct{})
		protect(c, serving, c.rec.ReplyID)
		close(serving)
		c.interrupted()
		settled(t, c)
	})
	t.Run("non-candidate settles during cutover", func(t *testing.T) {
		c := newConv(t)
		protect(c, make(chan struct{}), "someone-else")
		c.interrupted()
		settled(t, c)
	})
}

// The startup sweep reads an orphan worker holder whose exit acknowledgement
// is pending as ended, so the closed record forgets it.
func TestStartupOrphanExitAckPending(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		err   error
		ended bool
	}{
		{"pending", wsholder.ErrExitAckPending, true},
		{"joined failure", ackPendingJoined(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, rec, path := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			holder := hosts.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: rec.ReplyID})
			rec.HolderID = holder
			setHolderStopErr(hosts, tc.err)
			if !r.closeAtStart(rec) {
				t.Fatal("close failed")
			}
			hosts.Scan()
			r.holdersScanned(nil)
			saved := lifecyclePersisted(t, r, rec.ReplyID, tc.ended)
			if (saved.HolderID == "") != tc.ended || hosts.opCount("stop "+holder) != 1 {
				t.Fatalf("saved holder=%q ops=%v, want ended=%v", saved.HolderID, hosts.opList(), tc.ended)
			}
			if tc.ended {
				assertDiscardMissing(t, path)
			} else {
				assertDiscardPresent(t, path)
			}
		})
	}
}
