package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDowngradeSettledChildRequiresAttributedSettlement(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 20, 12, 0, 5, 0, time.UTC)
	child := Record{HolderID: "holder", HandedOffAt: "fence", TurnOpen: true, TurnStartedAt: at.Add(-time.Second).UnixMilli(), Parent: &ParentRef{Kind: ParentConversation, ReplyID: "parent"}}
	parent := Record{Sends: 1, LastActiveAt: at.Format(time.RFC3339), LastTurn: turnStamp(1, TurnDone)}
	if !downgradeSettledChild(child, parent) {
		t.Fatal("ordered settled parent must retire its fenced open child")
	}
	for _, tc := range []struct {
		name string
		edit func(*Record, *Record)
	}{
		{"lead parent", func(c, p *Record) { c.Parent = &ParentRef{Kind: ParentLead} }},
		{"unfenced", func(c, p *Record) { c.HandedOffAt = "" }},
		{"no holder", func(c, p *Record) { c.HolderID = "" }},
		{"idle child", func(c, p *Record) { c.TurnOpen = false }},
		{"unknown child start", func(c, p *Record) { c.TurnStartedAt = 0 }},
		{"mail woken later", func(c, p *Record) { c.TurnStartedAt = at.Add(time.Second).UnixMilli() }},
		{"equal", func(c, p *Record) { c.TurnStartedAt = at.UnixMilli() }},
		{"same second", func(c, p *Record) { c.TurnStartedAt = at.Add(123 * time.Millisecond).UnixMilli() }},
		{"held mail", func(c, p *Record) { p.Mail = []string{"pending"} }},
		{"queued input", func(c, p *Record) { p.Queued = []QueuedInput{{Text: "pending"}} }},
		{"pending send", func(c, p *Record) { p.Sends = 2 }},
		{"parent open", func(c, p *Record) { p.TurnOpen = true }},
		{"non-terminal status", func(c, p *Record) { p.LastTurn = turnStamp(1, TurnRunning) }},
		{"no terminal", func(c, p *Record) { p.LastTurn = nil }},
		{"bad stamp", func(c, p *Record) { p.LastActiveAt = "bad" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, p := child, parent
			tc.edit(&c, &p)
			if downgradeSettledChild(c, p) {
				t.Fatal("ambiguous or current work must be adopted")
			}
		})
	}
}

func TestWorkerHolderOwnership(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPi} {
		t.Run(backend, func(t *testing.T) {
			rec := Record{Backend: backend, ReplyID: "child", Root: "/root", Cwd: "/work", HostPID: 123, Capability: "secret"}
			meta := holderSession{Kind: holderKindAgentWorker, Backend: backend, ReplyID: "child", Cwd: "/work", Capability: capabilityHash("secret")}
			child := wsholder.ChildStatus{PID: 123}
			if !workerHolderMatches(rec, meta, &child) {
				t.Fatal("matching worker rejected")
			}
			for _, tc := range []struct {
				name string
				edit func(*holderSession, *wsholder.ChildStatus)
			}{
				{"kind", func(m *holderSession, c *wsholder.ChildStatus) { m.Kind = holderKindLead }},
				{"backend", func(m *holderSession, c *wsholder.ChildStatus) { m.Backend = "foreign" }},
				{"reply", func(m *holderSession, c *wsholder.ChildStatus) { m.ReplyID = "foreign" }},
				{"cwd", func(m *holderSession, c *wsholder.ChildStatus) { m.Cwd = "/foreign" }},
				{"capability", func(m *holderSession, c *wsholder.ChildStatus) { m.Capability = "foreign" }},
				{"pid", func(m *holderSession, c *wsholder.ChildStatus) { c.PID = 456 }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					m, c := meta, child
					tc.edit(&m, &c)
					if workerHolderMatches(rec, m, &c) {
						t.Fatal("foreign holder accepted")
					}
				})
			}
			meta.Kind, meta.Backend = holderKindPiWorker, ""
			if workerHolderMatches(rec, meta, &child) {
				t.Fatal("a retired Pi descriptor was accepted for recovery")
			}
		})
	}
}

func TestDowngradeRetirementPersistsSleepingWorker(t *testing.T) {
	testDowngradeRetirement(t, "")
}

func TestDowngradeRetirementRetriesStop(t *testing.T) {
	for _, outcome := range []string{"retry", "already gone", "queued mail", "user stop", "queued then user stop", "close", "parent close"} {
		t.Run(outcome, func(t *testing.T) { testDowngradeRetirement(t, outcome) })
	}
}

func TestShardDowngradeRetirementIncompleteStop(t *testing.T) {
	testDowngradeRetirement(t, "shard incomplete")
}

// The held child exited while its shard still owes the acknowledgement: the
// first attempt retires it, with no error and no heartbeat retry.
func TestDowngradeRetirementExitAckPending(t *testing.T) {
	testDowngradeRetirement(t, "exit ack pending")
}

func TestCrossHarnessRetirementExitAckPending(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendAgy)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	crossHarnessAgyNextDaemon(t, h, id)
	h.holders.set(func() { h.holders.stopErr = wsholder.ErrExitAckPending })
	h.startAt("http://127.0.0.1:1")
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	wstestutil.Wait(t, "the record to forget the holder", func() (bool, string) {
		rec := h.record(id)
		return rec.HolderID == "" && !rec.TurnOpen && rec.ClosedAt != "" && len(got.lead()) == 1,
			fmt.Sprintf("holder=%q turnOpen=%v closedAt=%q mails=%+v", rec.HolderID, rec.TurnOpen, rec.ClosedAt, got.lead())
	})
	if st := h.state(id); st.Process || st.Error != wantAgyCrossHarnessRefusal {
		t.Fatalf("state = %+v, want only the cross-harness refusal", st)
	}
	if h.holders.opCount("stop "+holder) != 1 || h.holders.opCount("launch") != 1 {
		t.Fatalf("an ended child was stopped again or relaunched: %v", h.holders.opList())
	}
}

func testDowngradeRetirement(t *testing.T, stopError string) {
	t.Helper()
	exitAckPending := stopError == "exit ack pending"
	if exitAckPending {
		stopError = ""
	}
	h, reports := newHeldWorkerHarness(t)
	worker, holder := spawnRecoveryWorker(t, h)
	h.runner.Close()
	h.holders.restart()
	if stopError == "shard incomplete" {
		const shard = "gs-downgrade-1"
		rekeyShardWorkers(t, h, 4104, []struct {
			convID  string
			oldID   string
			shardID string
		}{{worker.ID, holder, shard}})
		holder = shard
	}
	child := h.record(worker.ID)
	now := h.opts.Now().UTC().Truncate(time.Second)
	child.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "zzparent"}
	child.TurnStartedAt = now.Add(-2 * time.Second).UnixMilli()
	parent := Record{ReplyID: "zzparent", Root: h.root, Backend: BackendClaude, Profile: AgentWorkerProfile(BackendClaude), WSKey: "parent-key", Parent: &leadParent,
		ResolvedDefinition: child.ResolvedDefinition, CreatedAt: now.Format(time.RFC3339), LastActiveAt: now.Format(time.RFC3339), Sends: 1, Drained: 1,
		LastTurn: turnStamp(1, TurnDone)}
	for _, rec := range []Record{child, parent} {
		if err := writeRecord(wsdashboard.SessionDir(h.dir, rec.ReplyID), rec); err != nil {
			t.Fatal(err)
		}
	}
	// A hosted worker has an explicit level in the current format. Match
	// the child's authority so the retried stop can be followed by a wake.
	if err := writePermissionSelection(wsdashboard.SessionDir(h.dir, parent.ReplyID), PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			if state, err := h.runner.Get(worker.ID); err == nil {
				t.Logf("worker status=%s, launch error=%q", state.Status, state.Error)
			}
		}
	}()
	// Completion accumulated during downgrade must never publish a second report.
	h.holders.out(holder, recoveryWorkerReply("late result")...)
	if exitAckPending {
		h.holders.set(func() { h.holders.stopErr = wsholder.ErrExitAckPending })
	}
	if stopError != "" {
		h.opts.heartbeat = time.Hour
		h.holders.set(func() { h.holders.stopErr = errors.New("fixture stop failure") })
	}
	h.start()
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	if stopError != "" {
		c := h.runner.conv(worker.ID)
		c.do(func() {
			if !c.workerRetiring || !c.replaying || c.proc == nil || c.events != nil || !strings.Contains(c.lastErr, "fixture stop failure") {
				t.Error("failed retirement lost its retryable association or exposed replay")
			}
		})
		if rec := h.record(worker.ID); rec.HolderID != holder || !rec.TurnOpen || len(reports.list()) != 0 {
			t.Fatal("failed stop prematurely retired or published the child")
		}
		if stopError == "shard incomplete" {
			// A retry can lose sight of a previously matched virtual child.
			// Even a plain unknown result needs a complete absence check.
			retry := func() {
				t.Helper()
				if !c.do(c.heartbeat) {
					t.Fatal("retiring worker loop ended")
				}
				rec := h.record(worker.ID)
				if rec.HolderID != holder || !rec.TurnOpen || rec.HandedOffAt == "" ||
					len(reports.list()) != 0 || h.holders.opCount("launch") != 1 {
					t.Fatalf("retired or replaced an unresolved shard: holder=%q ops=%v", rec.HolderID, h.holders.opList())
				}
			}
			h.holders.set(func() { h.holders.stopErr = fmt.Errorf("retry: %w", wsholder.ErrUnknownHolderIncomplete) })
			retry()
			h.holders.vanish(holder)
			h.holders.set(func() { h.holders.incomplete = true })
			retry()
			h.holders.set(func() { h.holders.incomplete = false })
		}
		if stopError == "queued mail" {
			h.send(worker.ID, "wake after stop succeeds")
			c.do(func() {
				if !c.replaying || len(c.inboxC) != 0 || c.rec.HolderID != holder {
					t.Error("fixture did not consume the inbox signal while replay blocked kick")
				}
			})
		}
		if stopError == "user stop" {
			// A user's Stop while the retirement retries goes through the
			// holder's own stop, never the detached stream's Close.
			st, err := h.runner.Stop(worker.ID)
			if err != nil {
				t.Fatal(err)
			}
			if h.holders.opCount("stop "+holder) != 2 || !strings.Contains(st.Error, "fixture stop failure") {
				t.Fatalf("the user's Stop did not retry the holder's stop: %v, error %q", h.holders.opList(), st.Error)
			}
			if rec := h.record(worker.ID); rec.HolderID != holder || !rec.TurnOpen || len(reports.list()) != 0 {
				t.Fatal("a failed user Stop forgot the holder or published the child")
			}
			c.do(func() {
				if !c.workerRetiring || !c.replaying || c.proc == nil {
					t.Error("a failed user Stop disarmed the retirement retry")
				}
			})
			c.do(c.heartbeat)
			if h.holders.opCount("stop "+holder) != 3 {
				t.Fatalf("the heartbeat no longer retries: %v", h.holders.opList())
			}
			h.holders.set(func() { h.holders.stopErr = nil })
			if _, err := h.runner.Stop(worker.ID); err != nil {
				t.Fatal(err)
			}
			if h.holders.opCount("stop "+holder) != 4 || h.record(worker.ID).HolderID != "" {
				t.Fatalf("the succeeding user Stop did not retire the child: %v", h.holders.opList())
			}
		}
		if stopError == "queued then user stop" {
			// Input queued while the retirement retries stays held when a
			// deliberate Stop ends the holder: only the next send wakes it.
			h.send(worker.ID, "held until the next send")
			c.do(func() {
				if !c.replaying || c.rec.HolderID != holder {
					t.Error("queued input disturbed the failing retirement")
				}
			})
			h.holders.set(func() { h.holders.stopErr = nil })
			if _, err := h.runner.Stop(worker.ID); err != nil {
				t.Fatal(err)
			}
			if h.holders.opCount("stop "+holder) != 2 || h.record(worker.ID).HolderID != "" {
				t.Fatalf("the user's Stop did not retire the child: %v", h.holders.opList())
			}
			launches := h.holders.opCount("launch")
			c.do(c.heartbeat)
			c.do(func() {})
			if rec := h.record(worker.ID); rec.HolderID != "" || rec.TurnOpen || h.holders.opCount("launch") != launches {
				t.Fatalf("a deliberate Stop relaunched the child for input queued during the retry: %+v, ops %v", rec, h.holders.opList())
			}
			h.send(worker.ID, "the next send")
			wstestutil.Wait(t, "the next send wakes the held input", func() (bool, string) {
				rec := h.record(worker.ID)
				return rec.HolderID != "" && rec.HolderID != holder && rec.TurnOpen && rec.TurnMark > child.TurnMark,
					fmt.Sprintf("rec=%+v", rec)
			})
			if len(reports.list()) != 0 || h.holders.opCount("stop "+holder) != 2 {
				t.Fatal("the deliberate Stop duplicated the old report or stop")
			}
			return
		}
		if stopError == "close" || stopError == "parent close" {
			// A close (and a parent's cascade) while the retirement retries
			// stops the holder first; a failure refuses the close and keeps
			// the conversation, its holder, and the heartbeat retry.
			target := worker.ID
			if stopError == "parent close" {
				target = "zzparent"
			}
			_, err := h.runner.CloseConversation(target)
			if !errors.Is(err, errHolderNotEnded) || !strings.Contains(err.Error(), "fixture stop failure") {
				t.Fatalf("close error = %v", err)
			}
			if h.holders.opCount("stop "+holder) != 2 {
				t.Fatalf("the close did not retry the holder's stop: %v", h.holders.opList())
			}
			if h.runner.conv(worker.ID) == nil || h.runner.conv("zzparent") == nil {
				t.Fatal("a refused close dropped a conversation from the runner")
			}
			if rec := h.record(worker.ID); rec.HolderID != holder || !rec.TurnOpen || rec.ClosedAt != "" || len(reports.list()) != 0 {
				t.Fatalf("a refused close forgot the holder, closed, or published: %+v", rec)
			}
			if h.record("zzparent").ClosedAt != "" {
				t.Fatal("the cascade closed the parent over a child it could not close")
			}
			c.do(func() {
				if !c.workerRetiring || !c.replaying || c.proc == nil || c.closed {
					t.Error("a refused close disarmed the retirement retry")
				}
			})
			c.do(c.heartbeat)
			if h.holders.opCount("stop "+holder) != 3 {
				t.Fatalf("the heartbeat no longer retries: %v", h.holders.opList())
			}
			h.holders.set(func() { h.holders.stopErr = nil })
			if _, err := h.runner.CloseConversation(target); err != nil {
				t.Fatal(err)
			}
			if h.holders.opCount("stop "+holder) != 4 || h.runner.conv(worker.ID) != nil {
				t.Fatalf("the close did not retire and close the child: %v", h.holders.opList())
			}
			if rec := h.record(worker.ID); rec.HolderID != "" || rec.TurnOpen || rec.ClosedAt == "" {
				t.Fatalf("closed child = %+v", rec)
			}
			if stopError == "parent close" && (h.runner.conv("zzparent") != nil || h.record("zzparent").ClosedAt == "") {
				t.Fatal("the cascade did not close the parent once the child closed")
			}
			if _, err := h.runner.CloseConversation(target); err == nil {
				t.Fatal("a closed conversation closed again")
			}
			if h.holders.opCount("stop "+holder) != 4 || len(reports.list()) != 0 {
				t.Fatalf("closed twice or published: %v, reports %+v", h.holders.opList(), reports.list())
			}
			return
		}
		h.holders.set(func() { h.holders.stopErr = nil })
		if stopError == "already gone" {
			if err := h.holders.Stop(holder); err != nil {
				t.Fatal(err)
			}
		}
		c.do(c.heartbeat)
		if stopError == "queued mail" {
			wstestutil.Wait(t, "queued input wakes without restart", func() (bool, string) {
				rec := h.runner.conv(worker.ID).record()
				return rec.HolderID != "" && rec.HolderID != holder && rec.TurnOpen && rec.TurnMark > child.TurnMark,
					fmt.Sprintf("rec=%+v", rec)
			})
			if len(reports.list()) != 0 || h.holders.opCount("stop "+holder) != 2 {
				t.Fatal("retirement wake duplicated the old report or stop")
			}
			return
		}
	}
	wstestutil.Wait(t, "silent retirement", func() (bool, string) {
		holderID := h.record(worker.ID).HolderID
		return holderID == "", fmt.Sprintf("holder=%q", holderID)
	})
	assertSleeping := func() {
		rec := h.record(worker.ID)
		if rec.TurnOpen || rec.TurnStartedAt != 0 || rec.HolderID != "" || rec.HostPID != 0 || rec.HolderSeq != 0 || rec.HandedOffAt != "" || rec.ClosedAt != "" || rec.LastTurn != nil || rec.Voided != child.TurnMark {
			t.Fatalf("retirement did not preserve sleeping shape: %+v", rec)
		}
		var voided uint64
		if c := h.runner.conv(worker.ID); c != nil {
			c.do(func() {
				c.mu.Lock()
				voided = c.voided
				c.mu.Unlock()
			})
		}
		if voided != child.TurnMark {
			t.Fatalf("loop c.voided = %d, want %d", voided, child.TurnMark)
		}
		if len(reports.list()) != 0 {
			t.Fatalf("retirement reported again: %+v", reports.list())
		}
	}
	assertSleeping()
	wantStops := 1
	switch stopError {
	case "":
	case "user stop":
		// Retired once: a later Stop or heartbeat stops nothing more.
		if _, err := h.runner.Stop(worker.ID); err != nil {
			t.Fatal(err)
		}
		c := h.runner.conv(worker.ID)
		c.do(c.heartbeat)
		assertSleeping()
		wantStops = 4
	default:
		wantStops = 2
	}
	if stops := h.holders.opCount("stop " + holder); exitAckPending {
		// The still-listed holder may also be asked by the orphan sweep.
		if stops == 0 || h.state(worker.ID).Error != "" {
			t.Fatalf("pending retirement: stops=%d error=%q", stops, h.state(worker.ID).Error)
		}
	} else if stops != wantStops {
		t.Fatalf("retirement stop attempts: %v", h.holders.opList())
	}
	h.restart()
	wstestutil.WaitSignal(t, "second scan", h.runner.rejoined)
	assertSleeping()
	h.send(worker.ID, "wake again")
	wstestutil.Wait(t, "sleeping child wakes", func() (bool, string) {
		rec := h.record(worker.ID)
		return rec.HolderID != "" && rec.HolderID != holder && rec.TurnOpen, fmt.Sprintf("rec=%+v", rec)
	})
}

func TestWorkerMCPRestoreRequiresExactTuple(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"valid", "holder", "url", "environment", "token", "harness env", "association", "association, no draw", "environment value alone"} {
		t.Run(mutation, func(t *testing.T) {
			r := NewRunner(Options{Dir: t.TempDir(), Backends: map[string]BackendRegistration{BackendCodex: {WorkerHTTPMCP: true}}})
			r.SetEndpoint("http://127.0.0.1:1")
			rec := Record{ReplyID: "child", Backend: BackendCodex, Root: "/root", HolderID: "holder", HostPID: 123, MCPToken: "existing-token", MCPURL: r.mcpURL(), MCPHolder: "holder", MCPEnv: map[string]string{EnvAgentSessionKey: "child-key"}}
			workerEnv := []string{"PATH=/usr/bin", "HOME=/home/test"}
			switch mutation {
			case "holder":
				rec.MCPHolder = "foreign"
			case "url":
				rec.MCPURL = "http://foreign"
			case "environment":
				rec.MCPEnv = nil
			case "token":
				rec.MCPToken = ""
			case "harness env":
				workerEnv = nil
			case "association, no draw":
				r.random = &failingDraw{fail: 1}
				fallthrough
			case "association":
				rec.Capability = "synthetic-association"
				rec.MCPEnv[EnvPiToken], rec.MCPEnv[EnvPiEndpoint] = rec.Capability, "http://previous-daemon"
			case "environment value alone":
				rec.MCPEnv[EnvPiToken], rec.MCPEnv[EnvPiEndpoint] = "synthetic-old-token", "http://previous-daemon"
			}
			saved := maps.Clone(rec.MCPEnv)
			valid := mutation == "valid" || mutation == "association"
			c := &conv{r: r, rec: rec, workerMCPEnv: workerEnv}
			c.restoreWorkerMCP(r.restoreToken(rec))
			hello, _, ok := r.ResolveMCPToken("existing-token")
			if ok != valid || c.mcpStale == valid {
				t.Fatalf("tuple %s: restored=%v stale=%v", mutation, ok, c.mcpStale)
			}
			if ok {
				token, endpoint := boundCapability(r, "child"), ""
				if token != "" {
					endpoint = "http://127.0.0.1:1"
				}
				if (token != "") != (rec.Capability != "") || (token != "" && token == rec.Capability) ||
					hello.Env[EnvPiToken] != token || hello.Env[EnvPiEndpoint] != endpoint {
					t.Fatalf("restored hello: bound token=%v association=%v in hello=%v endpoint=%q, want a fresh token and the current endpoint for an association only",
						token != "", token == rec.Capability, hello.Env[EnvPiToken] == token, hello.Env[EnvPiEndpoint])
				}
				if !maps.Equal(c.rec.MCPEnv, saved) {
					t.Fatal("restoring the hello changed the saved environment")
				}
				if hello.Env[EnvAgentSessionKey] != "child-key" {
					t.Fatal("restored hello lost its worker binding")
				}
				if hello.Env["PATH"] != "/usr/bin" || hello.Env["HOME"] != "/home/test" {
					t.Fatalf("restored hello lost harness env: PATH=%q HOME=%q", hello.Env["PATH"], hello.Env["HOME"])
				}
				if c.workerMCPEnv == nil {
					t.Fatal("restoreWorkerMCP cleared workerMCPEnv eagerly")
				}
			}
		})
	}
}

type statusFailHost struct {
	HolderHost
	fail  *atomic.Bool
	calls *atomic.Int32
}

func (h statusFailHost) Status(id string) (wsholder.AttachInfo, error) {
	h.calls.Add(1)
	if h.fail.Load() {
		return wsholder.AttachInfo{}, errors.New("status timeout")
	}
	return h.HolderHost.Status(id)
}

func TestHeldWorkerReattachStatusRetryPreservesMCPEnv(t *testing.T) {
	home := t.TempDir()
	basePath := "/test/reattach-bin"
	// Explicit fixture commands prepend their executable directory at launch.
	wantPath := filepath.Dir(fakeHarness(BackendClaude)) + string(os.PathListSeparator) + basePath

	h, _ := workerRecoveryHarness(t, BackendClaude)
	// Keep the explicit package override for the daemon replacement scenario.
	h.opts.environ = nil
	h.runner.opts.environ = nil
	prevEnviron := environ
	environ = func() []string { return []string{"PATH=" + basePath, "HOME=" + home, "USERPROFILE=" + home} }
	t.Cleanup(func() { environ = prevEnviron })
	id, _ := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	token := h.record(id).MCPToken
	if token == "" {
		t.Fatal("held worker has no persisted MCP token")
	}

	h.runner.Close()
	h.holders.restart()
	h.opts.heartbeat = time.Hour
	failStatus := &atomic.Bool{}
	failStatus.Store(true)
	statusCalls := &atomic.Int32{}
	h.opts.Holders = statusFailHost{HolderHost: h.holders, fail: failStatus, calls: statusCalls}
	h.startAt("http://127.0.0.1:1")
	wait(t, "initial holder scan", h.runner.rejoined)

	c := h.runner.conv(id)
	eventually(t, "first Holders.Status failure reset replayAsked", func() bool {
		if statusCalls.Load() < 1 {
			return false
		}
		var ready bool
		c.do(func() { ready = c.replaying && !c.replayAsked && c.workerRejoined && len(c.workerMCPEnv) > 0 })
		return ready
	})

	hello1, voidCh, ok := h.runner.ResolveMCPToken(token)
	if !ok {
		t.Fatal("MCP token was not restored on first checkReattach pass")
	}
	if hello1.Env["PATH"] != wantPath || hello1.Env["HOME"] != home {
		t.Fatalf("first restore env: PATH=%q HOME=%q", hello1.Env["PATH"], hello1.Env["HOME"])
	}

	// Retry checkReattach via heartbeat while Holders.Status still fails:
	// restoreWorkerMCP must not re-run or void the restored token.
	c.do(c.heartbeat)
	eventually(t, "second Holders.Status attempt failed", func() bool {
		if statusCalls.Load() < 2 {
			return false
		}
		var ready bool
		c.do(func() { ready = c.replaying && !c.replayAsked })
		return ready
	})
	select {
	case <-voidCh:
		t.Fatal("heartbeat retry voided the restored MCP token")
	default:
	}

	// Clear the status failure and let the next heartbeat finish replay.
	failStatus.Store(false)
	c.do(c.heartbeat)
	eventually(t, "replay completes after Holders.Status recovers", func() bool {
		var done bool
		c.do(func() { done = !c.replaying })
		return done
	})
	select {
	case <-voidCh:
		t.Fatal("successful retry voided the restored MCP token")
	default:
	}

	hello2, _, ok := h.runner.ResolveMCPToken(token)
	if !ok {
		t.Fatal("MCP token missing after retry succeeded")
	}
	if hello2.Env["PATH"] != wantPath || hello2.Env["HOME"] != home {
		t.Fatalf("post-retry env: PATH=%q HOME=%q", hello2.Env["PATH"], hello2.Env["HOME"])
	}
	if count := strings.Count(h.log.String(), "agent "+id+": worker MCP rejoin: restored"); count != 1 {
		t.Fatalf("worker MCP restored %d times, want 1", count)
	}

	// Stopping the process clears the loop-owned rejoin flag and captured env.
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "stop cleared worker rejoin state", func() bool {
		var cleared bool
		c.do(func() { cleared = c.proc == nil && !c.workerRejoined && c.workerMCPEnv == nil })
		return cleared
	})
}

func TestDowngradeLeadParentAdoptsLateWorkerReport(t *testing.T) {
	t.Parallel()
	h, reports := workerRecoveryHarness(t, BackendCodex)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
	h.runner.Close()
	h.holders.restart()
	child := h.record(id)
	now := h.opts.Now().UTC().Truncate(time.Second)
	child.Parent = &ParentRef{Kind: ParentLead, ReplyID: "zzlead"}
	child.TurnStartedAt = now.Add(-2 * time.Second).UnixMilli()
	parent := Record{ReplyID: "zzlead", Lead: true, Root: h.root, Backend: BackendClaude,
		Profile: LeadProfileClaude, WSKey: "parent-key", CreatedAt: child.CreatedAt,
		LastActiveAt: now.Format(time.RFC3339), TurnMark: 1, Sends: 1, Drained: 1,
		LastTurn: turnStamp(1, TurnDone)}
	for _, rec := range []Record{child, parent} {
		if err := writeRecord(wsdashboard.SessionDir(h.dir, rec.ReplyID), rec); err != nil {
			t.Fatal(err)
		}
	}
	h.startAt("http://127.0.0.1:1")
	wstestutil.WaitSignal(t, "lead-parent rejoin", h.runner.rejoined)
	lead := h.runner.conv(parent.ReplyID)
	// Hosted leads never hold derived pending-work state; startup restores the
	// minimal LastTurn settlement stamp without retiring the ParentLead child.
	lead.do(func() {
		if lead.holding || lead.settled.n != 1 || lead.settled.Status != TurnDone {
			t.Errorf("lead state unexpected: holding=%v settled=%+v", lead.holding, lead.settled)
		}
	})
	if rec := h.record(id); rec.HolderID != holder || rec.HostPID != child.HostPID || !rec.TurnOpen {
		t.Fatal("lead-parent child was retired instead of adopted")
	}
	if rec := h.record(parent.ReplyID); rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || h.holders.opCount("stop") != 0 {
		t.Fatal("lead lost its settlement stamp or stopped the child")
	}
	completeRecoveryWorker(t, h, BackendCodex, holder)
	wstestutil.Wait(t, "one late lead child mail", func() (bool, string) {
		mails := reports.list()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if rep := reports.list()[0]; rep.recipient != child.Parent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != "held result" {
		t.Fatalf("late child mail: %+v", rep)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "held result" {
		t.Fatalf("late Wait: %+v, err=%v", res, err)
	}
	if rec, st := h.record(id), h.state(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("settled child state: rec=%+v st=%+v", rec, st)
	}
	h.quiesce(id)
	if len(reports.list()) != 1 || h.record(parent.ReplyID).LastTurn == nil || h.record(parent.ReplyID).LastTurn.Result.Status != TurnDone {
		t.Fatal("late child completion duplicated mail or rewrote the lead stamp")
	}
}

func TestWorkerOwnershipMismatchNeverStopsForeignHolder(t *testing.T) {
	h, _ := newHeldWorkerHarness(t)
	worker, holder := spawnRecoveryWorker(t, h)
	h.runner.Close()
	h.holders.restart()
	h.holders.set(func() {
		var meta holderSession
		if err := json.Unmarshal(h.holders.holders[holder].session, &meta); err != nil {
			t.Fatal(err)
		}
		meta.Cwd = "/foreign"
		raw, _ := json.Marshal(meta)
		h.holders.holders[holder].session = raw
	})
	// Oversized unvalidated output would make the mapper kill this foreign
	// holder if transport replay were allowed before the association check.
	previousLimit := maxLineBytes
	maxLineBytes = 1024
	t.Cleanup(func() { maxLineBytes = previousLimit })
	h.holders.out(holder, strings.Repeat("x", 2048))
	h.start()
	wait(t, "ownership scan", h.runner.rejoined)
	eventually(t, "ownership rejected", func() bool { return h.record(worker.ID).HolderID == "" })
	if h.holders.opCount("stop") != 0 {
		t.Fatalf("foreign holder stopped: %v", h.holders.opList())
	}
	if rec := h.record(worker.ID); rec.HandedOffAt != "" || rec.Capability != "" || rec.TurnOpen {
		t.Fatal("rejected association retained an active capability or fence")
	}
}

func TestWorkerAttachRegistersNoMCPBeforeOwnership(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, backend)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			h.runner.Close()
			h.holders.restart()
			h.holders.set(func() {
				var meta holderSession
				if err := json.Unmarshal(h.holders.holders[holder].session, &meta); err != nil {
					t.Fatal(err)
				}
				meta.Cwd = "/foreign"
				raw, _ := json.Marshal(meta)
				h.holders.holders[holder].session = raw
			})
			entered, release := h.gateScan()
			defer release()
			h.startAt("http://127.0.0.1:1")
			wait(t, "blocked ownership scan", entered)
			assertNoTokens := func() {
				h.runner.mu.Lock()
				defer h.runner.mu.Unlock()
				if len(h.runner.mcpTokens) != 0 || len(h.runner.mcpTokenOf) != 0 {
					t.Error("unvalidated attach registered an MCP bearer")
				}
			}
			assertNoTokens()
			release()
			wait(t, "ownership scan", h.runner.rejoined)
			eventually(t, "ownership rejection", func() bool { return h.runner.conv(id).record().HolderID == "" })
			assertNoTokens()
			if h.holders.opCount("stop") != 0 {
				t.Fatal("ownership rejection stopped foreign holder")
			}
		})
	}
}

// startFailBackend fails Start while fail is set, as a harness whose command
// lookup fails for a moment (a Windows npm shim replaced during an update).
type startFailBackend struct {
	Backend
	fail *atomic.Bool
}

func (b startFailBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if b.fail.Load() {
		return nil, errors.New("agy backend: exec: \"agy\": executable file not found in %PATH%")
	}
	return b.Backend.Start(ctx, spec)
}

// A held worker whose rejoin cannot start its backend does not stay in replay
// with no process: its open turn fails once the scan completes, and later
// input restarts the worker after the harness has returned.
func TestHeldWorkerRejoinStartFailureAllowsRestart(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendAgy)
	fail := &atomic.Bool{}
	reg := h.opts.Backends[BackendAgy]
	reg.Backend = startFailBackend{Backend: reg.Backend, fail: fail}
	h.opts.Backends[BackendAgy] = reg
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")

	fail.Store(true)
	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	wstestutil.Wait(t, "the failed rejoin settled the open turn", func() (bool, string) {
		mails := got.list()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if mail := got.list()[0]; mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": ") || !strings.Contains(mail.env.Content, "executable file not found") {
		t.Fatalf("failed rejoin child mail: %+v", mail)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnFailed || !strings.Contains(res.Error+res.Message, "executable file not found") {
		t.Fatalf("failed rejoin Wait: %+v, err=%v", res, err)
	}
	if rec, st := h.record(id), h.state(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || st.Holding {
		t.Fatalf("failed rejoin settled state: rec=%+v st=%+v", rec, st)
	}
	c := h.runner.conv(id)
	var replaying, turn bool
	c.do(func() { replaying, turn = c.replaying, c.turn })
	if replaying || turn {
		t.Fatalf("after a failed rejoin: replaying=%v turn=%v", replaying, turn)
	}

	fail.Store(false)
	h.send(id, "again")
	wstestutil.Wait(t, "a new holder for the restarted worker", func() (bool, string) {
		rec := h.record(id)
		return rec.HolderID != "" && rec.HolderID != holder, fmt.Sprintf("holder=%q", rec.HolderID)
	})
	next := h.holder(id)
	wstestutil.Wait(t, "the restarted worker's prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, next))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})
}

// A held agy worker restored mid internal compaction prompt with a steered
// report not yet taken, whose rejoin cannot start its backend, still gets the
// end-of-process cleanup: the steered report goes to the next turn and that
// turn's result settles instead of being discarded as internal.
func TestHeldWorkerRejoinFailureClearsRestoredTurnState(t *testing.T) {
	t.Parallel()
	for _, steered := range []bool{false, true} {
		t.Run(fmt.Sprintf("steered=%v", steered), func(t *testing.T) { heldWorkerRejoinFailureClears(t, steered) })
	}
}

func heldWorkerRejoinFailureClears(t *testing.T, steered bool) {
	h, got := workerRecoveryHarness(t, BackendAgy)
	fail := &atomic.Bool{}
	reg := h.opts.Backends[BackendAgy]
	reg.Backend = startFailBackend{Backend: reg.Backend, fail: fail}
	h.opts.Backends[BackendAgy] = reg
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	completeRecoveryWorker(t, h, BackendAgy, holder)
	wstestutil.Wait(t, "the first turn settled", func() (bool, string) {
		mails := got.list()
		open := h.record(id).TurnOpen
		return len(mails) == 1 && !open, fmt.Sprintf("mails=%d open=%v", len(mails), open)
	})

	fail.Store(true)
	// A crash leaves the idle worker held, so the next daemon rejoins it.
	detachFinishedAtShutdown(h)
	h.runner.Close()
	rec := h.record(id)
	if rec.HolderID == "" {
		t.Fatal("the idle held worker kept no holder")
	}
	rec.TurnStartedAt = time.Now().UnixMilli() // an internal compaction prompt in flight
	if steered {
		rec.Steered = []steeredReport{{Text: "steered report", Seq: 1}}
		rec.SteerSeq = 1
	}
	if !h.runner.internalPrompt(rec) {
		t.Fatal("the edited record is not an internal agy prompt")
	}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
		t.Fatal(err)
	}
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	c := h.runner.conv(id)
	wstestutil.Wait(t, "the failed rejoin ended the recovery", func() (bool, string) {
		var failed bool
		// The requeued steered report may already have tried a start that
		// failed the same way, so lastErr is either failure.
		c.do(func() { failed = !c.replaying && !c.turn && c.proc == nil && c.lastErr != "" && len(c.steered) == 0 })
		return failed, fmt.Sprintf("failed=%v", failed)
	})

	fail.Store(false)
	h.send(id, "again")
	wstestutil.Wait(t, "a new holder for the restarted worker", func() (bool, string) {
		r := h.record(id)
		return r.HolderID != "" && r.HolderID != holder, fmt.Sprintf("holder=%q", r.HolderID)
	})
	next := h.holder(id)
	completed := 0
	wstestutil.Wait(t, "the steered report and the new message settled", func() (bool, string) {
		prompts := agyPromptIDs(h, next)
		for ; completed < len(prompts); completed++ {
			h.holders.out(next,
				`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"after rejoin"}}}}`,
				jsonLine(map[string]any{"jsonrpc": "2.0", "id": prompts[completed], "result": map[string]any{"stopReason": "end_turn"}}))
		}
		inputs := strings.Join(h.holders.inputs(next, ""), "\n")
		if steered && !strings.Contains(inputs, "steered report") || !strings.Contains(inputs, "again") {
			return false, fmt.Sprintf("inputs=%q", inputs)
		}
		last := got.list()
		r := h.record(id)
		st := h.state(id)
		if len(last) < 2 || r.TurnOpen || st.Holding {
			return false, fmt.Sprintf("mails=%d open=%v holding=%v", len(last), r.TurnOpen, st.Holding)
		}
		tail := last[len(last)-1]
		return tail.recipient == leadParent.ReplyID && tail.env.From == "" && tail.env.ReplyTo == wsmailbox.ReplyIDPrefix+id &&
				strings.Contains(tail.env.Content, "after rejoin") && r.LastTurn != nil && r.LastTurn.Result.Status == TurnDone,
			fmt.Sprintf("tail=%+v rec=%+v", tail, r)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || !strings.Contains(res.Message, "after rejoin") {
		t.Fatalf("post-rejoin Wait: %+v, err=%v", res, err)
	}
}

// TestWorkerMCPTokenWaitsForStartupRejoin: a graceful replace serves the MCP
// route before the first holder scan restored the surviving workers'
// bearers. A request with a persisted worker's token in that window waits for
// the scan and then resolves, instead of a hard 401 the harness would take
// for "this server needs auth" and drop for the rest of its process; a token
// never registered is refused 401 immediately without waiting for the scan.
func TestWorkerMCPTokenWaitsForStartupRejoin(t *testing.T) {
	t.Parallel()
	h, _ := workerRecoveryHarness(t, BackendCodex, true)
	id, _ := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
	token := h.record(id).MCPToken
	if token == "" {
		t.Fatal("worker has no persisted MCP token")
	}
	h.runner.Close()
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	h.startAt("http://127.0.0.1:1")
	wait(t, "the startup scan to be held open", entered)

	// The route's decision, as wsdashboard.handleProxyHTTP takes it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		tok := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		if _, _, ok := h.runner.ResolveMCPToken(tok); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	post := func(tok string) <-chan int {
		out := make(chan int, 1)
		go func() {
			req, _ := http.NewRequest(http.MethodPost, srv.URL, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				out <- -1
				return
			}
			resp.Body.Close()
			out <- resp.StatusCode
		}()
		return out
	}
	restored, stranger := post(token), post("never-registered-token")
	select {
	case code := <-stranger:
		if code != http.StatusUnauthorized {
			t.Fatalf("unknown token answered %d while the startup scan was open, want 401", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("unknown token waited instead of returning 401 immediately")
	}
	select {
	case code := <-restored:
		t.Fatalf("a restored worker's request answered %d while the startup scan was open", code)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	select {
	case code := <-restored:
		if code != http.StatusOK {
			t.Errorf("restored token answered %d, want %d", code, http.StatusOK)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restored token's request never answered after the scan")
	}
	wait(t, "rejoin", h.runner.rejoined)
	// Past the rejoin an unknown token is refused at once.
	begin := time.Now()
	if _, _, ok := h.runner.ResolveMCPToken("another-unknown"); ok || time.Since(begin) > time.Second {
		t.Fatalf("after the rejoin an unknown token resolved (%v) or waited (%v)", ok, time.Since(begin))
	}
}

func TestHeldWorkerMCPLogsMissedStartupWait(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendClaude)
	id, _ := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	token := h.record(id).MCPToken
	if token == "" {
		t.Fatal("held worker has no saved bearer")
	}
	h.runner.Close()
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	previous := mcpRejoinWait
	mcpRejoinWait = 20 * time.Millisecond
	t.Cleanup(func() { mcpRejoinWait = previous })
	h.startAt("http://127.0.0.1:1")
	wait(t, "the startup scan to be held open", entered)

	if _, _, reason := h.runner.ResolveMCPTokenWithReason(token); reason != "rejoin wait expired" {
		t.Fatalf("miss during rejoin: %q", reason)
	}
	release()
	wait(t, "rejoin", h.runner.rejoined)
	if _, _, reason := h.runner.ResolveMCPTokenWithReason(token); reason != "" {
		t.Fatalf("lookup after rejoin: %q", reason)
	}
	log := h.log.String()
	if !strings.Contains(log, "agent "+id+": worker MCP rejoin: missed wait before restoration") {
		t.Fatal("late restoration did not record the worker's missed wait")
	}
	if strings.Contains(log, token) {
		t.Fatal("rejoin diagnostics exposed a bearer")
	}
}

// TestMCPTokenRestoredBetweenLookupAndWait: a token the first lookup misses
// and the startup rejoin then restores, closing rejoined before the wait
// begins, resolves; it is not refused for a rejoin that is already done.
func TestMCPTokenRestoredBetweenLookupAndWait(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir()})
	r.started.Store(true)
	r.SetEndpoint("http://127.0.0.1:7")
	r.registerPendingMCPRecovery("c1", "restored-token")
	restore := mcpAfterMiss
	t.Cleanup(func() { mcpAfterMiss = restore })
	var session *MCPSession
	mcpAfterMiss = func() {
		// The rejoin restores the token and finishes in the gap.
		session = r.attachMCP("c1", "restored-token", map[string]string{"X": "1"}, "/w", 1, BackendCodex)
		session.Started(nil, 1)
		r.finishMCPRejoin()
	}
	begin := time.Now()
	if _, _, ok := r.ResolveMCPToken("restored-token"); !ok {
		t.Fatal("a token restored between the lookup and the wait was refused")
	}
	if time.Since(begin) > time.Second {
		t.Fatalf("an already-finished rejoin was waited for: %v", time.Since(begin))
	}
}

// TestPendingMCPTokenSurvivesStartupPublicationWhileReattachIncomplete verifies
// that closing r.rejoined (startup publication) does NOT wipe pending MCP
// recovery entries for workers whose reattach is still incomplete (e.g.
// incomplete holder census). Requests arriving after startup publication still
// wait and succeed 200 once the worker reattaches, while unknown tokens fail
// 401 immediately.
func TestPendingMCPTokenSurvivesStartupPublicationWhileReattachIncomplete(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendCodex, true)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
	token := h.record(id).MCPToken
	if token == "" {
		t.Fatal("worker has no persisted MCP token")
	}
	h.runner.Close()
	h.holders.restart()
	// Hide the holder during the initial startup scan under an incomplete census
	// so startup publication (r.rejoined) completes while the worker is still reattaching.
	var hide atomic.Bool
	hide.Store(true)
	h.opts.Holders = &hideHolderListing{HolderHost: h.holders, hideID: holder, hide: &hide}
	h.opts.heartbeat = time.Hour
	h.startAt("http://127.0.0.1:1")
	wait(t, "startup publication (rejoined)", h.runner.rejoined)

	// After startup publication, an unknown token must still fail 401 immediately.
	begin := time.Now()
	if _, _, reason, attemptID, transient := h.runner.ResolveMCPTokenContext(context.Background(), "unknown-after-pub"); reason != "token unknown" || attemptID != "" || transient || time.Since(begin) > time.Second {
		t.Fatalf("unknown token after publication = (reason=%q attempt=%q transient=%v elapsed=%v)", reason, attemptID, transient, time.Since(begin))
	}

	// Meanwhile, the still-recovering worker's persisted token MUST remain pending
	// and wait cleanly until the holder census completes and restores it.
	entered := make(chan struct{})
	prevHook := mcpAfterMiss
	mcpAfterMiss = func() { close(entered) }
	t.Cleanup(func() { mcpAfterMiss = prevHook })

	type res struct {
		reason    string
		attemptID string
		transient bool
	}
	done := make(chan res, 1)
	go func() {
		_, _, reason, attemptID, transient := h.runner.ResolveMCPTokenContext(context.Background(), token)
		done <- res{reason: reason, attemptID: attemptID, transient: transient}
	}()
	wait(t, "post-publication pending recovery wait", entered)

	// Complete the holder census and run heartbeat -> checkReattach -> restoreWorkerMCP.
	hide.Store(false)
	c := h.runner.conv(id)
	if c == nil || !c.do(c.heartbeat) {
		t.Fatal("worker conversation unavailable for recovery heartbeat")
	}
	got := waitValue(t, "post-publication pending token resolution", done)
	if got.reason != "" || got.transient || !strings.HasPrefix(got.attemptID, "rec-") {
		t.Fatalf("post-publication restored token = %+v, want success with rec- attempt ID", got)
	}
}

func TestDowngradeRetirementReconcilesCoveredSendsOnly(t *testing.T) {
	setupDowngradePair := func(t *testing.T, editChild func(*Record)) (*leadHarness, *reports, State, string, Record) {
		t.Helper()
		h, reports := newHeldWorkerHarness(t)
		worker, holder := spawnRecoveryWorker(t, h)
		h.runner.Close()
		h.holders.restart()
		child := h.record(worker.ID)
		now := h.opts.Now().UTC().Truncate(time.Second)
		child.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "zzparent"}
		child.TurnStartedAt = now.Add(-2 * time.Second).UnixMilli()
		if editChild != nil {
			editChild(&child)
		}
		parent := Record{ReplyID: "zzparent", Root: h.root, Backend: BackendClaude, Profile: AgentWorkerProfile(BackendClaude), WSKey: "parent-key", Parent: &leadParent,
			ResolvedDefinition: child.ResolvedDefinition, CreatedAt: now.Format(time.RFC3339), LastActiveAt: now.Format(time.RFC3339), Sends: 1, Drained: 1,
			LastTurn: turnStamp(1, TurnDone)}
		for _, rec := range []Record{child, parent} {
			if err := writeRecord(wsdashboard.SessionDir(h.dir, rec.ReplyID), rec); err != nil {
				t.Fatal(err)
			}
		}
		if err := writePermissionSelection(wsdashboard.SessionDir(h.dir, parent.ReplyID), PermissionWorkdirWrite); err != nil {
			t.Fatal(err)
		}
		return h, reports, worker, holder, child
	}

	t.Run("later queued input preserved", func(t *testing.T) {
		h, reports, worker, holder, child := setupDowngradePair(t, func(rec *Record) {
			rec.TurnMark = 1
			rec.Drained = 2
			rec.Sends = 2
			rec.Queued = []QueuedInput{{Text: "later queued work", After: 1}}
		})
		h.holders.out(holder, recoveryWorkerReply("late result")...)
		h.start()
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
		wstestutil.Wait(t, "later queued input launches new turn", func() (bool, string) {
			rec := h.record(worker.ID)
			return rec.HolderID != "" && rec.HolderID != holder && rec.TurnOpen && rec.TurnMark > child.TurnMark && rec.Voided == 1,
				fmt.Sprintf("rec=%+v", rec)
		})
		if len(reports.list()) != 0 {
			t.Fatalf("unexpected notice before queued turn settled: %+v", reports.list())
		}
	})

	t.Run("later held send cancelled emits notice", func(t *testing.T) {
		h, reports, worker, _, _ := setupDowngradePair(t, nil)
		h.opts.heartbeat = time.Hour
		h.holders.set(func() { h.holders.stopErr = errors.New("fixture stop failure") })
		h.start()
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)

		h.send(worker.ID, "later cancelled work")
		inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, worker.ID))
		held, err := wsinbox.Held(inbox)
		if err != nil || len(held) != 1 {
			t.Fatalf("held inbox = %v, err=%v", held, err)
		}
		if _, err := wsinbox.Cancel(inbox, held[0].Name); err != nil {
			t.Fatal(err)
		}
		h.runner.InboxChanged(worker.ID)
		h.holders.set(func() { h.holders.stopErr = nil })
		c := h.runner.conv(worker.ID)
		c.do(c.heartbeat)

		wstestutil.Wait(t, "genuine cancelled notice delivered", func() (bool, string) {
			mails := reports.list()
			return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
		})
		notice := reports.list()[0]
		if notice.recipient != "zzparent" || notice.env.Label != wsmailbox.SystemLabel || !strings.Contains(notice.env.Content, "exited before normal settlement (cancelled)") {
			t.Fatalf("unexpected cancel notice: %+v", notice)
		}
		if rec := h.record(worker.ID); rec.Voided != 1 {
			t.Fatalf("Voided = %d, want 1", rec.Voided)
		}
	})

	t.Run("later held send closed emits notice", func(t *testing.T) {
		h, reports, worker, _, _ := setupDowngradePair(t, nil)
		h.opts.heartbeat = time.Hour
		h.holders.set(func() { h.holders.stopErr = errors.New("fixture stop failure") })
		h.start()
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)

		h.send(worker.ID, "later unsettled work")
		h.holders.set(func() { h.holders.stopErr = nil })
		if _, err := h.runner.CloseConversation(worker.ID); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "genuine close notice delivered", func() (bool, string) {
			mails := reports.list()
			return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
		})
		notice := reports.list()[0]
		if notice.recipient != "zzparent" || notice.env.Label != wsmailbox.SystemLabel || !strings.Contains(notice.env.Content, "exited before normal settlement (closed)") {
			t.Fatalf("unexpected close notice: %+v", notice)
		}
		if rec := h.record(worker.ID); rec.Voided != 1 {
			t.Fatalf("Voided = %d, want 1", rec.Voided)
		}
	})

	t.Run("legacy drained without turn mark", func(t *testing.T) {
		h, reports, worker, _, _ := setupDowngradePair(t, func(rec *Record) {
			rec.TurnMark = 0
			rec.Drained = 1
			rec.Sends = 1
		})
		h.start()
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
		wstestutil.Wait(t, "legacy drained retirement persisted", func() (bool, string) {
			rec := h.record(worker.ID)
			return rec.HolderID == "" && !rec.TurnOpen && rec.Voided == 1, fmt.Sprintf("rec=%+v", rec)
		})
		if _, err := h.runner.CloseConversation(worker.ID); err != nil {
			t.Fatal(err)
		}
		if len(reports.list()) != 0 {
			t.Fatalf("unexpected notice for legacy drained retirement: %+v", reports.list())
		}
	})
}

func TestWorkerHoldingSurvivesRestart(t *testing.T) {
	testHoldingWorkerRestart(t, false)
}

// Both cases use live holder ownership and a later parent settlement, so the
// pre-upgrade timestamp heuristic would retire this genuine open grandchild
// if the holding parent retained a terminal stamp.
func testHoldingWorkerRestart(t *testing.T, ephemeral bool) {
	t.Helper()
	h, reports := configureHeldWorkerHarness(t)
	h.opts.Keys = webResearchKeys{h.opts.Keys.(*fakeKeys)}
	var seconds atomic.Int64
	base := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	h.opts.Now = func() time.Time { return base.Add(time.Duration(seconds.Load()) * time.Second) }
	h.start()
	var parentID, parentHolder string
	if ephemeral {
		res, err := h.runner.AgentSpawnPlaybook(
			LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config),
			AgentPlaybookSpawnRequest{Playbook: "probe", Prompt: "delegate then wait", Authority: "workdir-write", Owned: NewOwnedTurn(true)},
			func(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
				_, err := resolve("medium")
				return AgentPlaybook{Role: "worker", Bind: func(string) string { return "Delegate work and wait for its result." }}, err
			})
		if err != nil {
			t.Fatal(err)
		}
		parentID = agentID(res.Address)
		parentHolder = h.holder(parentID)
		h.holders.out(parentHolder, stateLine(HarnessRunning), initLine("parent-s1", "dontAsk"))
		eventually(t, "parent stream persisted", func() bool { return h.record(parentID).HolderSeq > 0 })
	} else {
		parent, holder := spawnRecoveryWorker(t, h)
		parentID, parentHolder = parent.ID, holder
	}
	res, err := h.runner.AgentSpawn(h.runner.holderCaller(h.record(parentID)),
		AgentSpawnRequest{Prompt: "grandchild work", Tier: "claude.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	childID := agentID(res.Address)
	childHolder := h.holder(childID)
	h.holders.out(childHolder, stateLine(HarnessRunning), initLine("grandchild-s1", "dontAsk"))
	eventually(t, "grandchild stream persisted", func() bool { return h.record(childID).HolderSeq > 0 })
	seconds.Store(5)
	h.holders.out(parentHolder, recoveryWorkerReply("waiting for grandchild")...)
	eventually(t, "parent holding after successful turn", func() bool {
		rec, st := h.record(parentID), h.state(parentID)
		return !rec.TurnOpen && st.Status == StatusIdle && st.Holding
	})
	h.runner.conv(parentID).do(func() {})
	assertWaiting := func() {
		t.Helper()
		parent, err := readRecord(wsdashboard.SessionDir(h.dir, parentID))
		if err != nil {
			t.Fatal(err)
		}
		child := h.record(childID)
		if parent.LastTurn != nil || parent.CloseAfterReport != ephemeral {
			t.Fatalf("waiting parent persisted terminal/close state: %+v", parent)
		}
		settled, err := time.Parse(time.RFC3339, parent.LastActiveAt)
		if err != nil || !time.UnixMilli(child.TurnStartedAt).Before(settled) {
			t.Fatalf("fixture lacks distinct ordered timestamps: child=%d parent=%q", child.TurnStartedAt, parent.LastActiveAt)
		}
		if downgradeSettledChild(child, parent) {
			t.Fatal("waiting parent retired genuine grandchild")
		}
		// This is the old reader's decisive predicate as well.
		oldWouldRetire := child.heldWorker() && child.TurnOpen && child.TurnStartedAt != 0 &&
			!parent.TurnOpen && parent.LastTurn != nil && parent.Sends <= parent.LastTurn.Mark &&
			len(parent.Mail) == 0 && len(parent.Queued) == 0
		if oldWouldRetire {
			t.Fatal("old reader sees waiting parent as settled")
		}
		if !child.TurnOpen || child.HolderID != childHolder {
			t.Fatalf("grandchild lost live holder: %+v", child)
		}
	}
	assertWaiting()
	detachFinishedAtShutdown(h)
	h.runner.Close()
	h.holders.restart()
	h.start()
	wait(t, "restart holder scan", h.runner.rejoined)
	h.runner.conv(parentID).do(func() {})
	h.runner.conv(childID).do(func() {})
	assertWaiting()
	if h.state(parentID).Status == StatusClosed || h.holders.opCount("stop "+childHolder) != 0 {
		t.Fatal("restart closed waiting parent or stopped genuine grandchild")
	}
	if len(reports.lead()) != 0 {
		t.Fatal("holding parent reported before child completion")
	}
	h.holders.out(childHolder, recoveryWorkerReply("grandchild complete")...)
	eventually(t, "grandchild terminal", func() bool { return !h.record(childID).TurnOpen })
	eventually(t, "parent wakes for child result", func() bool { return h.record(parentID).TurnOpen })
	seconds.Store(10)
	h.holders.out(parentHolder, recoveryWorkerReply("actual final")...)
	if ephemeral {
		eventually(t, "ephemeral closes after actual terminal", func() bool { return h.state(parentID).Status == StatusClosed })
	} else {
		eventually(t, "parent terminal", func() bool { return h.record(parentID).LastTurn != nil })
	}
}
