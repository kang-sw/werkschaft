package wsagent

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// errMCPNSProbe is the probe turn's route resolution answer. It is the first
// step of continueBoardSidecar, so a continuation that returns it passed the
// MCP namespace gate and stopped before routing rotation, admission, enqueue
// or any record write: "proceeds" is observable without starting a process.
var errMCPNSProbe = errors.New("mcp namespace probe: continuation reached route resolution")

// registerMCPNSBackends registers the worker backends these fixtures stand
// behind fake commands: the production lifecycle policy of each, so AGY
// alone declares TokenBoundMCPNamespace.
func registerMCPNSBackends(t *testing.T, h *leadHarness) {
	t.Helper()
	h.opts.Backends[BackendAgy] = BackendRegistration{Backend: AgyBackend{Command: fakeHarness("agy")}, Permission: builtinPermission(BackendAgy),
		Lifecycle: builtinLifecycle(BackendAgy), WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendAgy), WorkerHTTPMCP: true, Catalog: AgyCatalog()}
	h.opts.Backends[BackendCodex] = BackendRegistration{Backend: CodexBackend{Command: fakeHarness("codex")}, Permission: builtinPermission(BackendCodex),
		Lifecycle: builtinLifecycle(BackendCodex), WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex), WorkerHTTPMCP: true}
	// The stall log check never reads the real agy log directory.
	h.opts.AgyLogDir = t.TempDir()
}

// setMCPNSMultiplexer writes agy.acp_multiplexer in the fixture's global
// config, the scope readShardEnabled resolves against.
func setMCPNSMultiplexer(t *testing.T, opts wsconfig.Options, on bool) {
	t.Helper()
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, strconv.FormatBool(on), wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

// newMCPNamespaceFixture is newBoardReplacementFixture over a whiteboard
// executor on backend, with the multiplexer setting written before the
// runner starts. Starting a runner over the seeded rows is the daemon
// restart path: nothing in-daemon remembers an MCP attach.
func newMCPNamespaceFixture(t *testing.T, backend string, multiplexer bool, mutateChild func(*Record)) *boardReplacementFixture {
	t.Helper()
	h := newLeadHarness(t)
	registerMCPNSBackends(t, h)
	setMCPNSMultiplexer(t, h.opts.Config, multiplexer)
	db, _ := openCutoverTestMeta(t, h.dir)
	f := &boardReplacementFixture{harness: h, db: db, board: "board-owner", childKey: "board-child", base: boardReplacementBase}
	leadID := wsmailbox.ReplyID(f.board)
	lead := Record{SchemaVersion: 1, Root: h.root, Lead: true, ReplyID: leadID, WSKey: f.board,
		Backend: BackendClaude, Profile: LeadProfileClaude, CreatedAt: "2026-12-20T00:00:00Z",
		BoardSidecarEnabled:      true,
		BoardSidecarKey:          f.childKey,
		BoardSidecarPromptDigest: f.base.BoundTo(f.childKey)}
	child := recoveryChild(h, f.board, f.childKey)
	child.Backend, child.Profile = backend, AgentWorkerProfile(backend)
	if mutateChild != nil {
		mutateChild(&child)
	}
	snap := seedSQLiteRecords(t, db, map[string][]byte{leadID: sidecarRow(t, lead), child.ReplyID: sidecarRow(t, child)})
	f.r = startRunnerOverStore(t, h.opts, db, snap)
	if f.lead = f.r.resident(leadID); f.lead == nil {
		t.Fatal("seeded lead is not resident")
	}
	got, err := f.r.open(child.ReplyID)
	if err != nil {
		t.Fatalf("open executor: %v", err)
	}
	f.child = got
	f.settleChild()
	wstestutil.Wait(t, "holder scan done", func() (bool, string) {
		return f.r.scanDone(), "scan not done"
	})
	f.settleChild()
	wstestutil.Wait(t, "startup wakes drained", func() (bool, string) {
		return len(f.child.mailC) == 0 && len(f.child.inboxC) == 0,
			fmt.Sprintf("mailC=%d inboxC=%d", len(f.child.mailC), len(f.child.inboxC))
	})
	f.settleChild()
	if rec := f.child.record(); rec.Backend != backend || rec.ClosedAt != "" {
		t.Fatalf("seeded executor = backend %q closed %q, want an open %s executor", rec.Backend, rec.ClosedAt, backend)
	}
	return f
}

// mcpNSProbeTurn is replacementTurn whose route resolution counts its calls
// and answers errMCPNSProbe.
func mcpNSProbeTurn(request string, resolved *atomic.Int32) *OwnedTurn {
	turn := NewPersistentTurn(false, nil, nil)
	turn.ConfigureBoardSidecar(request, false,
		func() string { return "status: failed\nrequest_id: " + request },
		nil,
		func(func(string) (string, error)) error { resolved.Add(1); return errMCPNSProbe },
		func(Record) error { return nil },
		func(string) error { return nil })
	return turn
}

// mcpNSHolderProc is a held process whose holder ID decides isShardHolder.
type mcpNSHolderProc struct {
	*fakeProc
	holder string
}

func (p mcpNSHolderProc) HolderInfo() (string, int, bool) { return p.holder, 4242, true }
func (mcpNSHolderProc) HolderKilled() bool                { return false }
func (mcpNSHolderProc) ReplayUntil(uint64, uint64)        {}
func (mcpNSHolderProc) StopError() error                  { return nil }
func (mcpNSHolderProc) Detach() bool                      { return true }

// stageMCPNSProc installs a stand-in live process on the executor loop (no
// process ever starts in these fixtures) and removes it before the runner
// closes.
func stageMCPNSProc(t *testing.T, f *boardReplacementFixture, holder string) {
	t.Helper()
	var proc Process = newDrainFakeProc()
	if holder != "" {
		proc = mcpNSHolderProc{fakeProc: newDrainFakeProc(), holder: holder}
	}
	f.child.do(func() { f.child.setStatus(func() { f.child.proc = proc }) })
	t.Cleanup(func() {
		f.child.do(func() {
			f.child.mcpStale = false
			f.child.setStatus(func() { f.child.proc = nil })
		})
	})
}

// attach runs noteMCPNamespaceAttach on the loop against the live record,
// as startWorkerOnSlot (restored=false) and restoreWorkerMCP (restored=true)
// do.
func mcpNSAttach(f *boardReplacementFixture, token string, shared, restored bool) {
	f.child.do(func() { f.child.noteMCPNamespaceAttach(f.child.record(), token, shared, restored) })
}

func mcpNSState(f *boardReplacementFixture) (ns mcpNamespaceState) {
	ns = f.r.mcpNamespaceOf(f.child.id)
	return ns
}

func mcpNSRefusalLine(f *boardReplacementFixture, trigger string) string {
	return fmt.Sprintf("agent %s: whiteboard executor MCP namespace rotated (%s); replacing", f.child.id, trigger)
}

// assertMCPNSProceeds drives ContinueBoardSidecar and requires it to pass
// the gate: route resolution ran and nothing was logged as a rotation.
func assertMCPNSProceeds(t *testing.T, f *boardReplacementFixture, step string) {
	t.Helper()
	const rotated = "whiteboard executor MCP namespace rotated"
	logged := strings.Count(f.harness.log.String(), rotated)
	var resolved atomic.Int32
	err := f.r.ContinueBoardSidecar(f.caller(), f.childKey, "dispatch", mcpNSProbeTurn("req-"+step, &resolved))
	if !errors.Is(err, errMCPNSProbe) || resolved.Load() != 1 {
		t.Fatalf("%s: ContinueBoardSidecar = %v (resolved %d), want the continuation to reach route resolution", step, err, resolved.Load())
	}
	if strings.Count(f.harness.log.String(), rotated) != logged {
		t.Fatalf("%s: proceeding continuation logged a rotation:\n%s", step, f.harness.log.String())
	}
}

// assertMCPNSRefused drives ContinueBoardSidecar and requires the rotation
// sentinel with trigger logged once more, before route resolution, with the
// executor record, inbox, owned turn and lead binding untouched.
func assertMCPNSRefused(t *testing.T, f *boardReplacementFixture, step, trigger string) {
	t.Helper()
	line := mcpNSRefusalLine(f, trigger)
	logged := strings.Count(f.harness.log.String(), line)
	before := f.child.record()
	sendsOf := func() (n uint64, owned bool) {
		f.child.do(func() {
			f.child.mu.Lock()
			n, owned = f.child.sends, f.child.owned != nil
			f.child.mu.Unlock()
		})
		return n, owned
	}
	sendsBefore, _ := sendsOf()
	var resolved atomic.Int32
	err := f.r.ContinueBoardSidecar(f.caller(), f.childKey, "dispatch", mcpNSProbeTurn("req-"+step, &resolved))
	if !errors.Is(err, ErrBoardSidecarMCPNamespaceRotated) {
		t.Fatalf("%s: ContinueBoardSidecar = %v, want ErrBoardSidecarMCPNamespaceRotated", step, err)
	}
	if resolved.Load() != 0 {
		t.Fatalf("%s: refused continuation resolved its route %d times", step, resolved.Load())
	}
	if got := strings.Count(f.harness.log.String(), line); got != logged+1 {
		t.Fatalf("%s: %q logged %d times, want %d:\n%s", step, line, got, logged+1, f.harness.log.String())
	}
	f.settleChild()
	after := f.child.record()
	if after.BoardSidecarRequest != "" || !reflect.DeepEqual(before, after) {
		t.Fatalf("%s: refusal mutated the executor record:\nbefore=%+v\nafter =%+v", step, before, after)
	}
	sends, owned := sendsOf()
	if owned || sends != sendsBefore {
		t.Fatalf("%s: refusal bound a turn (%v) or counted a send (%d -> %d)", step, owned, sendsBefore, sends)
	}
	held, err := wsinbox.Held(f.child.inbox)
	if err != nil || len(held) != 0 {
		t.Fatalf("%s: refusal enqueued inbox entries %+v (err %v)", step, held, err)
	}
	if key, digest := f.binding(t); key != f.childKey || digest != f.base.BoundTo(f.childKey) {
		t.Fatalf("%s: refusal changed the lead binding to (%q,%q)", step, key, digest)
	}
}

func withMCPNSSession(rec *Record) { rec.SessionID = "agy-resumed-session" }

// TestBoardSidecarMCPNamespaceRunningUnrotatedProceeds: a running AGY
// executor under the multiplexer, whose only attach is the current one,
// continues.
func TestBoardSidecarMCPNamespaceRunningUnrotatedProceeds(t *testing.T) {
	// No resumed session: a resumed one's first shared attach under a token
	// other than its persisted one latches (TestBoardSidecarMCPNamespaceLatch).
	f := newMCPNamespaceFixture(t, BackendAgy, true, nil)
	stageMCPNSProc(t, f, "gs-shared-1")
	mcpNSAttach(f, "tok-a", true, false)
	if ns := mcpNSState(f); ns.rotated || !ns.known || !ns.shared || ns.token != "tok-a" {
		t.Fatalf("attach state = %+v, want known shared tok-a, unlatched", ns)
	}
	assertMCPNSProceeds(t, f, "running")
}

// stageMCPNSCandidate installs a real parked retained candidate for
// conversation id holding token in the runner's #320 token tables, the exact
// shape canReuseMCPTokenLocked accepts, and removes it before the runner
// closes. mutate adjusts it before it is published.
func stageMCPNSCandidate(t *testing.T, f *boardReplacementFixture, token string, mutate func(*mcpToken)) *mcpToken {
	t.Helper()
	cand := &mcpToken{token: token, id: f.child.id, harness: BackendAgy, state: mcpAdmitParked,
		binding: &wsdashboard.WorkerMCPBinding{}, tupleOK: true, snapshotOK: true,
		void: make(chan struct{}), ready: make(chan struct{}), connected: make(chan struct{})}
	if mutate != nil {
		mutate(cand)
	}
	r := f.r
	r.mu.Lock()
	if r.mcpTokens == nil {
		r.mcpTokens = map[string]*mcpToken{}
	}
	if r.mcpTokenOf == nil {
		r.mcpTokenOf = map[string]string{}
	}
	r.mcpTokens[token] = cand
	r.mcpTokenOf[f.child.id] = token
	r.mu.Unlock()
	t.Cleanup(func() { unstageMCPNSCandidate(f.r, f.child.id, token) })
	return cand
}

func unstageMCPNSCandidate(r *Runner, id, token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.mcpTokens, token)
	if r.mcpTokenOf[id] == token {
		delete(r.mcpTokenOf, id)
	}
}

const mcpNSRecordedToken = "tok-recorded"

func withMCPNSToken(rec *Record) { rec.MCPToken = mcpNSRecordedToken }

func withMCPNSSessionAndToken(rec *Record) {
	withMCPNSSession(rec)
	withMCPNSToken(rec)
}

// TestBoardSidecarMCPNamespaceIdleStoppedPredicted: an AGY executor whose
// process stopped after an in-daemon shared attach, or that resumed history
// from a previous daemon under the multiplexer, would wake with a fresh
// token: refused (predicted) unless #320's real parked candidate still holds
// the recorded token and is eligible to be reused.
func TestBoardSidecarMCPNamespaceIdleStoppedPredicted(t *testing.T) {
	cases := []struct {
		name        string
		multiplexer bool
		mutate      func(*Record)
		attach      bool // an in-daemon shared attach before the stop
	}{
		{name: "known in-daemon token", multiplexer: false, mutate: withMCPNSToken, attach: true},
		{name: "resumed session id", multiplexer: true, mutate: withMCPNSSessionAndToken},
	}
	negatives := []struct {
		name   string
		token  string // candidate token, the recorded one when empty
		mutate func(*mcpToken)
		no     bool // no candidate at all
	}{
		{name: "no candidate", no: true},
		{name: "candidate token differs from record", token: "tok-other"},
		{name: "staged replacement pending", mutate: func(c *mcpToken) { c.staged = &mcpToken{} }},
		{name: "launch tuple unproven", mutate: func(c *mcpToken) { c.tupleOK = false }},
		{name: "policy snapshot unproven", mutate: func(c *mcpToken) { c.snapshotOK = false }},
		{name: "no binding", mutate: func(c *mcpToken) { c.binding = nil }},
		{name: "not parked", mutate: func(c *mcpToken) { c.state = mcpAdmitActive }},
		{name: "voided", mutate: func(c *mcpToken) { close(c.void) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMCPNamespaceFixture(t, BackendAgy, tc.multiplexer, tc.mutate)
			if tc.attach {
				// The process that attached has since idle-stopped:
				// c.proc stays nil.
				mcpNSAttach(f, "tok-a", true, false)
			}
			if got := f.child.record().MCPToken; got != mcpNSRecordedToken {
				t.Fatalf("fixture record token = %q, want %q", got, mcpNSRecordedToken)
			}
			assertMCPNSRefused(t, f, "stopped", mcpNamespacePredicted)

			stageMCPNSCandidate(t, f, mcpNSRecordedToken, nil)
			assertMCPNSProceeds(t, f, "warm reuse")
			unstageMCPNSCandidate(f.r, f.child.id, mcpNSRecordedToken)

			for _, neg := range negatives {
				if neg.no {
					assertMCPNSRefused(t, f, neg.name, mcpNamespacePredicted)
					continue
				}
				token := cmp.Or(neg.token, mcpNSRecordedToken)
				stageMCPNSCandidate(t, f, token, neg.mutate)
				assertMCPNSRefused(t, f, neg.name, mcpNamespacePredicted)
				unstageMCPNSCandidate(f.r, f.child.id, token)
			}
		})
	}
}

// TestBoardSidecarMCPNamespaceSurvivesEvictionPurgedOnDrop: the state lives
// on the Runner by reply ID, not on the conversation, so it outlives the
// conversation object; dropClosed (the purge path of a closed conversation)
// deletes it.
func TestBoardSidecarMCPNamespaceSurvivesEvictionPurgedOnDrop(t *testing.T) {
	f := newMCPNamespaceFixture(t, BackendAgy, true, withMCPNSSession)
	mcpNSAttach(f, "tok-a", true, false)
	mcpNSAttach(f, "tok-b", true, false)
	id := f.child.id
	want := mcpNamespaceState{token: "tok-b", shared: true, known: true, rotated: true}
	if ns := f.r.mcpNamespaceOf(id); ns != want {
		t.Fatalf("runner state = %+v, want %+v", ns, want)
	}
	// A fresh conversation object for the same reply ID (what re-creating an
	// evicted conversation yields) sees the same latch.
	fresh := &conv{r: f.r, id: id}
	if ns := fresh.r.mcpNamespaceOf(fresh.id); ns != want {
		t.Fatalf("state through a fresh conv = %+v, want %+v", ns, want)
	}
	// An unrelated closed conversation's purge leaves this one alone.
	f.r.dropClosed("unrelated-closed-id")
	if ns := f.r.mcpNamespaceOf(id); ns != want {
		t.Fatalf("unrelated purge changed state to %+v", ns)
	}
	// A closed conversation with no live descendants is dropped, entry too.
	gone := "closed-executor-id"
	c := &conv{r: f.r}
	c.noteMCPNamespaceAttach(Record{ReplyID: gone, Backend: BackendAgy}, "tok-x", true, false)
	if ns := f.r.mcpNamespaceOf(gone); !ns.known {
		t.Fatalf("seeded state = %+v, want known", ns)
	}
	if _, purged := f.r.dropClosed(gone); !purged {
		t.Fatal("dropClosed did not purge the closed conversation")
	}
	if ns := f.r.mcpNamespaceOf(gone); ns != (mcpNamespaceState{}) {
		t.Fatalf("state after dropClosed = %+v, want purged", ns)
	}
	f.r.mu.Lock()
	_, still := f.r.mcpNamespaces[gone]
	f.r.mu.Unlock()
	if still {
		t.Fatal("mcpNamespaces still holds the purged id")
	}
}

// TestBoardSidecarMCPNamespaceRecycleReuse pins the namespace gate against
// #320's real retained-token reuse on the AGY shard harness.
func TestBoardSidecarMCPNamespaceRecycleReuse(t *testing.T) {
	t.Parallel()
	rotation := func(c *conv) (trigger string, reusable bool) {
		c.do(func() {
			rec := c.record()
			trigger = c.boardMCPNamespaceRotation(rec)
			reusable = c.r.canReuseMCPToken(rec.ReplyID, rec.MCPToken)
		})
		return trigger, reusable
	}
	t.Run("reused parked token", func(t *testing.T) {
		t.Parallel()
		h, acp, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		c := h.runner.conv(id)
		tok1, _, _ := recycleParkViaIdleStop(t, h, id)
		if trigger, reusable := rotation(c); trigger != "" || !reusable {
			t.Fatalf("parked: trigger = %q reusable = %v, want proceed on a reusable candidate", trigger, reusable)
		}
		holder2 := recycleRestart(t, h, id)
		if got := h.record(id).MCPToken; got != tok1 {
			t.Fatalf("restart token = %q, want the parked %q reused", got, tok1)
		}
		if got := recycleFakeTokens(acp); len(got) != 2 || got[0] != tok1 || got[1] != tok1 {
			t.Fatalf("bearers sent to AGY = %v, want %q twice", got, tok1)
		}
		if ns := h.runner.mcpNamespaceOf(id); ns.rotated || !ns.known || !ns.shared || ns.token != tok1 {
			t.Fatalf("namespace state after reuse = %+v, want known shared unlatched on %q", ns, tok1)
		}
		if trigger, _ := rotation(c); trigger != "" {
			t.Fatalf("rotation after reuse = %q, want none", trigger)
		}
		recycleCompleteTurn(t, h, shardHost, id, holder2)
	})
	t.Run("host mismatch rotates", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, wrap := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		c := h.runner.conv(id)
		tok1, _, entry1 := recycleParkViaIdleStop(t, h, id)
		if trigger, reusable := rotation(c); trigger != "" || !reusable {
			t.Fatalf("parked: trigger = %q reusable = %v, want the candidate eligible before start", trigger, reusable)
		}
		wrap.setGen("gen-replaced")
		holder2 := recycleRestart(t, h, id)
		tok2 := h.record(id).MCPToken
		if tok2 == "" || tok2 == tok1 || !recycleClosed(entry1.void) {
			t.Fatalf("restart token = %q (parked %q, voided %v), want a fresh token and a voided candidate", tok2, tok1, recycleClosed(entry1.void))
		}
		if ns := h.runner.mcpNamespaceOf(id); !ns.rotated || ns.token != tok2 {
			t.Fatalf("namespace state after mismatch = %+v, want latched on %q", ns, tok2)
		}
		if trigger, _ := rotation(c); trigger != mcpNamespaceLatched {
			t.Fatalf("rotation after mismatch = %q, want %q", trigger, mcpNamespaceLatched)
		}
		recycleCompleteTurn(t, h, shardHost, id, holder2)
	})
	t.Run("no parked candidate predicted", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		c := h.runner.conv(id)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		// A terminal stop of the parked worker voids the candidate.
		if err := recycleStopEvidence(t, h, id, "explicit_stop"); err != nil {
			t.Fatalf("explicit stop: %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
		if ns := h.runner.mcpNamespaceOf(id); !ns.known || !ns.shared || ns.rotated {
			t.Fatalf("namespace state = %+v, want known shared unlatched", ns)
		}
		if trigger, reusable := rotation(c); trigger != mcpNamespacePredicted || reusable {
			t.Fatalf("no candidate: trigger = %q reusable = %v, want %q and not reusable", trigger, reusable, mcpNamespacePredicted)
		}
	})
}

// TestBoardSidecarMCPNamespaceRestartConfigReadOnce: after a daemon restart
// the resumed executor has no in-daemon attach, so the multiplexer setting
// decides, read once per conversation: a later config flip does not change
// the answer for that conversation.
func TestBoardSidecarMCPNamespaceRestartConfigReadOnce(t *testing.T) {
	t.Run("on then off", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, withMCPNSSession)
		if ns := mcpNSState(f); ns.known || ns.configRead {
			t.Fatalf("fresh runner namespace state = %+v, want empty", ns)
		}
		assertMCPNSRefused(t, f, "restart", mcpNamespacePredicted)
		if ns := mcpNSState(f); !ns.configRead || !ns.configShared || ns.known {
			t.Fatalf("after first refusal state = %+v, want cached shared config", ns)
		}
		setMCPNSMultiplexer(t, f.harness.opts.Config, false)
		var fresh bool
		f.child.do(func() { fresh = f.child.readShardEnabled() })
		if fresh {
			t.Fatal("config flip did not take: a fresh read still reports the multiplexer on")
		}
		assertMCPNSRefused(t, f, "restart cached", mcpNamespacePredicted)
		if ns := mcpNSState(f); !ns.configRead || !ns.configShared {
			t.Fatalf("second call re-read config: state = %+v", ns)
		}
	})
	t.Run("off then on", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, false, withMCPNSSession)
		assertMCPNSProceeds(t, f, "restart dedicated")
		if ns := mcpNSState(f); !ns.configRead || ns.configShared {
			t.Fatalf("after first call state = %+v, want cached dedicated config", ns)
		}
		setMCPNSMultiplexer(t, f.harness.opts.Config, true)
		assertMCPNSProceeds(t, f, "restart dedicated cached")
	})
}

// TestBoardSidecarMCPNamespaceRejoinRestoredAndStale: a rejoined live
// holder that restored its token continues; one whose route could not be
// restored (mcpStale) is refused (stale) only under a shard holder.
func TestBoardSidecarMCPNamespaceRejoinRestoredAndStale(t *testing.T) {
	t.Run("restored shard holder", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, withMCPNSSession)
		stageMCPNSProc(t, f, "gs-shared-1")
		// restoreWorkerMCP's success path; the restored token need not
		// match anything, a restored attach never latches.
		var shard bool
		f.child.do(func() {
			shard = f.child.isShardHolder()
			f.child.noteMCPNamespaceAttach(f.child.record(), "tok-restored", shard, true)
		})
		if !shard {
			t.Fatal("gs- holder stub is not a shard holder")
		}
		if ns := mcpNSState(f); ns.rotated || !ns.known || !ns.shared || ns.token != "tok-restored" {
			t.Fatalf("restored baseline = %+v", ns)
		}
		assertMCPNSProceeds(t, f, "restored")
	})
	t.Run("stale shard holder", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, withMCPNSSession)
		stageMCPNSProc(t, f, "gs-shared-1")
		// restoreWorkerMCP's failure path leaves only mcpStale; staged
		// directly because the real rejoin needs a holder replay.
		f.child.do(func() { f.child.mcpStale = true })
		assertMCPNSRefused(t, f, "stale", mcpNamespaceStale)
	})
	t.Run("stale dedicated holder", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, withMCPNSSession)
		stageMCPNSProc(t, f, "h-dedicated-1")
		f.child.do(func() { f.child.mcpStale = true })
		assertMCPNSProceeds(t, f, "stale dedicated")
	})
}

// TestBoardSidecarMCPNamespaceLatch: a later in-daemon attach under the
// multiplexer with another token, or a resumed session's first in-daemon
// shared attach under a token other than its restored one, latches; the
// latch refuses even a running process and the reuse seam. A restored
// attach never latches.
func TestBoardSidecarMCPNamespaceLatch(t *testing.T) {
	t.Run("token change while running", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, nil)
		stageMCPNSProc(t, f, "gs-shared-1")
		mcpNSAttach(f, "tok-a", true, false)
		assertMCPNSProceeds(t, f, "first attach")
		mcpNSAttach(f, "tok-b", true, false)
		if ns := mcpNSState(f); !ns.rotated || ns.token != "tok-b" {
			t.Fatalf("second attach state = %+v, want latched on tok-b", ns)
		}
		stageMCPNSCandidate(t, f, f.child.record().MCPToken, nil)
		assertMCPNSRefused(t, f, "latched", mcpNamespaceLatched)
		// Only replacement clears the latch: the same token again keeps it.
		mcpNSAttach(f, "tok-b", true, false)
		assertMCPNSRefused(t, f, "latched again", mcpNamespaceLatched)
	})
	t.Run("resumed first attach", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, withMCPNSSession)
		stageMCPNSProc(t, f, "gs-shared-1")
		if tok := f.child.record().MCPToken; tok == "tok-fresh" {
			t.Fatalf("seed token %q collides with the fresh token", tok)
		}
		mcpNSAttach(f, "tok-fresh", true, false)
		assertMCPNSRefused(t, f, "resumed latched", mcpNamespaceLatched)
	})
	t.Run("restored never latches", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, true, nil)
		stageMCPNSProc(t, f, "gs-shared-1")
		mcpNSAttach(f, "tok-a", true, false)
		mcpNSAttach(f, "tok-restored", true, true)
		mcpNSAttach(f, "tok-other", false, true)
		if ns := mcpNSState(f); ns.rotated {
			t.Fatalf("restored attach latched: %+v", ns)
		}
		assertMCPNSProceeds(t, f, "restored")
	})
}

// TestBoardSidecarMCPNamespaceUnboundBackendsNeverRefused: Claude and Codex
// do not declare TokenBoundMCPNamespace, so the stopped, resumed and
// would-be latched shapes all continue and record nothing.
func TestBoardSidecarMCPNamespaceUnboundBackendsNeverRefused(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			if builtinLifecycle(backend).TokenBoundMCPNamespace {
				t.Fatalf("%s declares TokenBoundMCPNamespace", backend)
			}
			f := newMCPNamespaceFixture(t, backend, true, withMCPNSSession)
			assertMCPNSProceeds(t, f, "restart")
			mcpNSAttach(f, "tok-a", true, false)
			mcpNSAttach(f, "tok-b", true, false)
			if ns := mcpNSState(f); ns != (mcpNamespaceState{}) {
				t.Fatalf("%s recorded namespace state %+v", backend, ns)
			}
			assertMCPNSProceeds(t, f, "idle stopped")
			stageMCPNSProc(t, f, "gs-shared-1")
			f.child.do(func() { f.child.mcpStale = true })
			assertMCPNSProceeds(t, f, "stale")
		})
	}
}

// TestBoardSidecarMCPNamespaceFreshExecutorProceeds: a freshly admitted AGY
// executor before its first turn has no history to strand, so it continues
// without even reading the multiplexer setting.
func TestBoardSidecarMCPNamespaceFreshExecutorProceeds(t *testing.T) {
	f := newMCPNamespaceFixture(t, BackendAgy, true, nil)
	assertMCPNSProceeds(t, f, "fresh")
	if ns := mcpNSState(f); ns != (mcpNamespaceState{}) {
		t.Fatalf("fresh executor namespace state = %+v, want untouched", ns)
	}
}

// TestBoardSidecarMCPNamespaceDedicatedMode: dedicated (1:1) processes keep a
// fixed tool name, so token changes between them never latch and a stopped
// dedicated executor continues; a mode change between in-daemon attaches
// latches in either direction.
func TestBoardSidecarMCPNamespaceDedicatedMode(t *testing.T) {
	t.Run("dedicated token change", func(t *testing.T) {
		f := newMCPNamespaceFixture(t, BackendAgy, false, withMCPNSSession)
		mcpNSAttach(f, "tok-a", false, false)
		mcpNSAttach(f, "tok-b", false, false)
		if ns := mcpNSState(f); ns.rotated || !ns.known || ns.shared {
			t.Fatalf("dedicated attaches state = %+v, want known dedicated, unlatched", ns)
		}
		// Stopped with a known dedicated mode: the config is never read.
		assertMCPNSProceeds(t, f, "stopped dedicated")
		if ns := mcpNSState(f); ns.configRead {
			t.Fatalf("known mode still read config: %+v", ns)
		}
	})
	for _, tc := range []struct {
		name          string
		first, second bool
	}{
		{"dedicated to shared", false, true},
		{"shared to dedicated", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMCPNamespaceFixture(t, BackendAgy, false, nil)
			mcpNSAttach(f, "tok-a", tc.first, false)
			mcpNSAttach(f, "tok-a", tc.second, false)
			assertMCPNSRefused(t, f, "mode change", mcpNamespaceLatched)
		})
	}
}

// TestBoardSidecarMCPNamespaceWorkerRestartLatches drives the real start
// hook (startWorkerOnSlot): an AGY worker started under the multiplexer
// records its attach, and a second in-daemon start of the same
// conversation draws a fresh Bearer token and latches rotation.
func TestBoardSidecarMCPNamespaceWorkerRestartLatches(t *testing.T) {
	h, _, _, _ := newAgyShardHarness(t, true, nil)
	id, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	if !strings.HasPrefix(holder, "gs-") {
		t.Fatalf("opt-in worker holder = %q, want a shard holder", holder)
	}
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("spawned worker is not resident")
	}
	var first mcpNamespaceState
	var firstToken string
	first = h.runner.mcpNamespaceOf(id)
	c.do(func() { firstToken = c.record().MCPToken })
	if !first.known || !first.shared || first.rotated || first.token == "" || first.token != firstToken {
		t.Fatalf("first start state = %+v (record token %q), want a known shared unlatched attach on the record token", first, firstToken)
	}
	var restartErr error
	var second mcpNamespaceState
	var trigger string
	c.do(func() {
		restartErr = c.restartProcess()
		trigger = c.boardMCPNamespaceRotation(c.record())
	})
	second = h.runner.mcpNamespaceOf(id)
	if restartErr != nil {
		t.Fatalf("restartProcess: %v", restartErr)
	}
	if !second.rotated || !second.known || !second.shared || second.token == first.token {
		t.Fatalf("second start state = %+v (first token %q), want a latched shared attach on a fresh token", second, first.token)
	}
	if trigger != mcpNamespaceLatched {
		t.Fatalf("rotation trigger after restart = %q, want %q", trigger, mcpNamespaceLatched)
	}
}

// TestBoardSidecarMCPNamespaceAttachTransitions pins noteMCPNamespaceAttach's
// state machine in isolation.
func TestBoardSidecarMCPNamespaceAttachTransitions(t *testing.T) {
	t.Parallel()
	type attach struct {
		token            string
		shared, restored bool
	}
	cases := []struct {
		name      string
		backend   string
		sessionID string
		mcpToken  string
		attaches  []attach
		want      mcpNamespaceState
	}{
		{name: "empty token ignored", backend: BackendAgy, attaches: []attach{{"", true, false}}},
		{name: "unbound backend ignored", backend: BackendClaude, sessionID: "s", attaches: []attach{{"a", true, false}, {"b", true, false}}},
		{name: "fresh first shared", backend: BackendAgy, attaches: []attach{{"a", true, false}},
			want: mcpNamespaceState{token: "a", shared: true, known: true}},
		{name: "resumed first shared other token latches", backend: BackendAgy, sessionID: "s", mcpToken: "old", attaches: []attach{{"a", true, false}},
			want: mcpNamespaceState{token: "a", shared: true, known: true, rotated: true}},
		{name: "resumed first shared same token", backend: BackendAgy, sessionID: "s", mcpToken: "a", attaches: []attach{{"a", true, false}},
			want: mcpNamespaceState{token: "a", shared: true, known: true}},
		{name: "resumed first dedicated", backend: BackendAgy, sessionID: "s", mcpToken: "old", attaches: []attach{{"a", false, false}},
			want: mcpNamespaceState{token: "a", known: true}},
		{name: "resumed first restored", backend: BackendAgy, sessionID: "s", mcpToken: "old", attaches: []attach{{"a", true, true}},
			want: mcpNamespaceState{token: "a", shared: true, known: true}},
		{name: "shared token change latches", backend: BackendAgy, attaches: []attach{{"a", true, false}, {"b", true, false}},
			want: mcpNamespaceState{token: "b", shared: true, known: true, rotated: true}},
		{name: "shared same token", backend: BackendAgy, attaches: []attach{{"a", true, false}, {"a", true, false}},
			want: mcpNamespaceState{token: "a", shared: true, known: true}},
		{name: "dedicated token change", backend: BackendAgy, attaches: []attach{{"a", false, false}, {"b", false, false}},
			want: mcpNamespaceState{token: "b", known: true}},
		{name: "dedicated to shared latches", backend: BackendAgy, attaches: []attach{{"a", false, false}, {"a", true, false}},
			want: mcpNamespaceState{token: "a", shared: true, known: true, rotated: true}},
		{name: "shared to dedicated latches", backend: BackendAgy, attaches: []attach{{"a", true, false}, {"a", false, false}},
			want: mcpNamespaceState{token: "a", known: true, rotated: true}},
		{name: "restored after shared never latches", backend: BackendAgy, attaches: []attach{{"a", true, false}, {"b", true, true}},
			want: mcpNamespaceState{token: "b", shared: true, known: true}},
		{name: "latch survives a matching attach", backend: BackendAgy, attaches: []attach{{"a", true, false}, {"b", true, false}, {"b", true, false}},
			want: mcpNamespaceState{token: "b", shared: true, known: true, rotated: true}},
	}
	r := &Runner{opts: Options{Backends: map[string]BackendRegistration{
		BackendAgy:    {Lifecycle: builtinLifecycle(BackendAgy)},
		BackendClaude: {Lifecycle: builtinLifecycle(BackendClaude)},
	}}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &conv{r: r}
			rec := Record{ReplyID: tc.name, Backend: tc.backend, SessionID: tc.sessionID, MCPToken: tc.mcpToken}
			for _, a := range tc.attaches {
				c.noteMCPNamespaceAttach(rec, a.token, a.shared, a.restored)
			}
			if got := r.mcpNamespaceOf(rec.ReplyID); got != tc.want {
				t.Fatalf("state = %+v, want %+v", got, tc.want)
			}
		})
	}
}
