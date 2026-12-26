package wsagent

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// agy_worker_recycle_test.go exercises the real runner paths behind the
// parked-entry lifecycle: a sharded AGY worker on the fake shard holders
// is idle-stopped through stopProcessEvidence, parked with its capability
// revoked, and restarted through the real AgyBackend.Start (attach,
// finalize after startChild, Started, open, activation). The identity
// wrapper supplies the proven physical-host tuple the production hub
// exposes, keyed to the fake shard buckets.

type recycleShardIdentityHolders struct {
	*shardFakeHolders
	mu             sync.Mutex
	missing        bool
	genOverride    string
	tenantOverride string
	pidOverride    int
}

func (h *recycleShardIdentityHolders) setMissing(m bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.missing = m
}

func (h *recycleShardIdentityHolders) setGen(g string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.genOverride = g
}

func (h *recycleShardIdentityHolders) setTenant(t string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tenantOverride = t
}

func (h *recycleShardIdentityHolders) setPID(p int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pidOverride = p
}

func (h *recycleShardIdentityHolders) ShardHostIdentity(id string) (string, string, int, bool) {
	h.mu.Lock()
	missing, genO, tenO, pidO := h.missing, h.genOverride, h.tenantOverride, h.pidOverride
	h.mu.Unlock()
	if missing {
		return "", "", 0, false
	}
	h.shardFakeHolders.shardMu.Lock()
	key, ok := h.holderShardKey[id]
	bucket, bok := h.shardBuckets[key]
	h.shardFakeHolders.shardMu.Unlock()
	if !ok || !bok {
		return "", "", 0, false
	}
	gen := cmp.Or(genO, bucket.gen)
	tenant := cmp.Or(tenO, "tenant-"+bucket.gen)
	pid := bucket.pid
	if pidO > 0 {
		pid = pidO
	}
	return gen, tenant, pid, true
}

// recycleCloseErrorProc wraps a worker process to inject an independent
// Close failure: the underlying close still runs (so the holder stands
// released with a nil StopError), but Close reports err.
type recycleCloseErrorProc struct {
	Process
	holderProcess
	err error
}

func (p *recycleCloseErrorProc) Close() error {
	_ = p.Process.Close()
	return p.err
}

func newRecycleAgyHarness(t *testing.T, shard bool) (*leadHarness, *agyShardACPResponder, *shardFakeHolders, *recycleShardIdentityHolders) {
	t.Helper()
	var wrap *recycleShardIdentityHolders
	h, acp, shardHost, _ := newAgyShardHarness(t, shard, func(o *Options) {
		wrap = &recycleShardIdentityHolders{shardFakeHolders: o.Holders.(*shardFakeHolders)}
		o.Holders = wrap
	})
	if wrap == nil {
		t.Fatal("identity wrapper was not installed by the harness option")
	}
	return h, acp, shardHost, wrap
}

func recycleCompleteTurn(t *testing.T, h *leadHarness, shardHost *shardFakeHolders, id, holder string) {
	t.Helper()
	eventually(t, "the worker prompt", func() bool { return len(agyPromptIDs(h, holder)) >= 1 })
	ids := agyPromptIDs(h, holder)
	shardHost.out(holder, `{"jsonrpc":"2.0","id":"`+ids[len(ids)-1]+`","result":{"stopReason":"end_turn"}}`)
	h.idle(id)
	h.quiesce(id)
}

func recycleSpawnCompletedWorker(t *testing.T, h *leadHarness, shardHost *shardFakeHolders) (string, string) {
	t.Helper()
	id, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	recycleCompleteTurn(t, h, shardHost, id, holder)
	rec := h.record(id)
	if rec.MCPToken == "" || rec.Capability == "" || rec.SessionID == "" {
		t.Fatalf("completed worker record = token %v association %v session %q, want all set", rec.MCPToken != "", rec.Capability != "", rec.SessionID)
	}
	return id, holder
}

func recycleFakeTokens(acp *agyShardACPResponder) []string {
	acp.agyFake.mu.Lock()
	defer acp.agyFake.mu.Unlock()
	return slices.Clone(acp.agyFake.tokens)
}

func recycleStopEvidence(t *testing.T, h *leadHarness, id, reason string) error {
	t.Helper()
	c := h.runner.conv(id)
	if c == nil {
		t.Fatalf("conversation %s is not resident", id)
	}
	var err error
	if !c.do(func() { err = c.stopProcessEvidence(reason) }) {
		t.Fatalf("conversation %s loop ended before stopProcessEvidence(%q)", id, reason)
	}
	h.quiesce(id)
	return err
}

func recycleRestart(t *testing.T, h *leadHarness, id string) string {
	t.Helper()
	h.send(id, "turn again")
	holder := h.holder(id)
	eventually(t, "the restarted worker prompt", func() bool { return len(agyPromptIDs(h, holder)) >= 1 })
	return holder
}

func recycleParkViaIdleStop(t *testing.T, h *leadHarness, id string) (string, string, *mcpToken) {
	t.Helper()
	rec := h.record(id)
	tok, capTok := rec.MCPToken, boundCapability(h.runner, id)
	if tok == "" || capTok == "" {
		t.Fatalf("pre-park token=%v capability=%v, want both set", tok != "", capTok != "")
	}
	entry := recycleEntryOf(h.runner, tok)
	if entry == nil {
		t.Fatal("no live entry before the idle stop")
	}
	if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
		t.Fatalf("stopProcessEvidence(idle_timeout): %v", err)
	}
	eventually(t, "the parked record", func() bool {
		r2, err := h.readRecord(id)
		return err == nil && r2.Capability == "" && r2.MCPToken == tok && r2.HolderID == ""
	})
	got := recycleEntryOf(h.runner, tok)
	if got != entry {
		t.Fatal("idle stop did not retain the same live entry")
	}
	if got.state != mcpAdmitParked {
		t.Fatal("entry is not parked after the idle stop")
	}
	if _, _, err := h.runner.tokenHolder(capTok); err == nil {
		t.Fatal("the pre-park capability still resolves after the idle stop")
	}
	return tok, capTok, entry
}

func recycleAssertTerminalVoid(t *testing.T, h *leadHarness, id string, entry *mcpToken) {
	t.Helper()
	if entry == nil {
		t.Fatal("no entry captured before teardown")
	}
	eventually(t, "the terminal record wipe", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.MCPToken == "" && rec.Capability == ""
	})
	if recycleEntryOf(h.runner, entry.token) != nil {
		t.Fatal("terminal teardown left the entry resolvable")
	}
	if !recycleClosed(entry.void) {
		t.Fatal("terminal teardown did not close the entry void channel")
	}
	if rel := entry.admit(id); rel != nil {
		rel()
		t.Fatal("admitted a call after terminal teardown")
	}
	if _, _, ok := h.runner.ResolveMCPToken(entry.token); ok {
		t.Fatal("token resolves after terminal teardown")
	}
}

func TestAgyWorkerMCPRecycleIdleStopReusesSameHostBearer(t *testing.T) {
	t.Parallel()
	h, acp, shardHost, _ := newRecycleAgyHarness(t, true)
	id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
	c := h.runner.conv(id)
	rec1 := h.record(id)
	tok1, cap1 := rec1.MCPToken, boundCapability(h.runner, id)
	if tok1 == "" || cap1 == "" {
		t.Fatalf("worker token=%v capability=%v, want both issued before the park", tok1 != "", cap1 != "")
	}
	if rec1.Capability == "" || rec1.Capability == cap1 || rec1.MCPEnv[EnvPiToken] != rec1.Capability {
		t.Fatalf("worker record association=%v live=%v same in mcp_env=%v, want one nonce in both fields",
			rec1.Capability != "", rec1.Capability == cap1, rec1.MCPEnv[EnvPiToken] == rec1.Capability)
	}
	entry := recycleEntryOf(h.runner, tok1)
	if entry == nil || entry.binding == nil || entry.binding.Admit == nil {
		t.Fatal("worker entry carries no admission binding")
	}
	if !entry.tupleOK || entry.tuple.pid != rec1.HostPID {
		t.Fatalf("launch tuple = %+v ok=%v, want a launch-time proof at pid %d", entry.tuple, entry.tupleOK, rec1.HostPID)
	}
	connectedBefore := entry.connected
	if !recycleClosed(connectedBefore) {
		t.Fatal("the fake AGY handshake did not close Connected on the first launch")
	}
	if rel := entry.admit(id); rel == nil {
		t.Fatal("admit refused the running worker")
	} else {
		rel()
	}

	// An admitted call defers the park whole: the process keeps serving
	// and the entry stays active.
	held := entry.admit(id)
	if held == nil {
		t.Fatal("admit refused before the busy-park check")
	}
	if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
		t.Fatalf("busy idle stop: %v", err)
	}
	var busyState string
	c.do(func() {
		switch {
		case c.proc == nil:
			busyState = "no-process"
		case entry.state != mcpAdmitActive:
			busyState = "not-active"
		default:
			busyState = "serving"
		}
	})
	if busyState != "serving" {
		t.Fatalf("idle stop with an admitted call left the worker %q, want serving", busyState)
	}
	held()
	held()

	// During the real Close the entry is already parked: admission and
	// forwarding fail closed while housekeeping resolution still works.
	// The EOF input hook holds proc.Close at a deterministic barrier.
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseClose := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseClose)
	t.Cleanup(func() { shardHost.set(func() { shardHost.onInput = nil }) })
	shardHost.set(func() {
		shardHost.onInput = func(_ string, _ []byte, eof bool) {
			if !eof {
				return
			}
			enterOnce.Do(func() { close(entered) })
			<-release
		}
	})
	stopDone := make(chan struct{})
	var stopErr error
	go func() {
		c.do(func() { stopErr = c.stopProcessEvidence("idle_timeout") })
		close(stopDone)
	}()
	wait(t, "the close to reach the holder EOF barrier", entered)
	if rel := entry.admit(id); rel != nil {
		rel()
		t.Fatal("admit succeeded during Close")
	}
	if _, _, ok := entry.credentials(id); ok {
		t.Fatal("forwarding credentials handed out during Close")
	}
	if _, _, ok := h.runner.ResolveMCPToken(tok1); !ok {
		t.Fatal("housekeeping resolution refused during Close")
	}
	releaseClose()
	wstestutil.WaitSignal(t, "the idle stop to finish through Close", stopDone)
	if stopErr != nil {
		t.Fatalf("idle stop through the barrier: %v", stopErr)
	}
	h.quiesce(id)
	shardHost.set(func() { shardHost.onInput = nil })

	// Parked settlement: capability revoked, bearer and entry retained.
	recParked := h.record(id)
	if recParked.Capability != "" || recParked.MCPToken != tok1 || recParked.MCPURL == "" || len(recParked.MCPEnv) == 0 {
		t.Fatalf("parked record = association %v same bearer %v url %q env %d entries, want the association cleared and MCP fields retained",
			recParked.Capability != "", recParked.MCPToken == tok1, recParked.MCPURL, len(recParked.MCPEnv))
	}
	if _, _, err := h.runner.tokenHolder(cap1); err == nil {
		t.Fatal("revoked capability resolves while parked")
	}
	if rel := entry.admit(id); rel != nil {
		rel()
		t.Fatal("admit succeeded while parked")
	}
	if _, _, ok := entry.credentials(id); ok {
		t.Fatal("forwarding credentials handed out while parked")
	}
	// Live grants are served (and changeable) on the parked token; it is
	// the same hello the restart will reuse.
	var convDir string
	c.do(func() { convDir = c.dir })
	hello, _, ok := h.runner.ResolveMCPToken(tok1)
	if !ok || hello.FileWrites == nil || hello.FileWrites.Grants == nil {
		t.Fatal("parked hello carries no live grants closure")
	}
	parkGrants := capabilityGrants{BaseLevel: PermissionReadOnly, Active: []capabilityGrant{
		{ID: "gp", By: "lead", Paths: []GrantPath{{Path: "/while-parked", Access: GrantAccessRead}}},
	}}
	if err := h.runner.writePermissionGrants(id, convDir, PermissionWorkdirWrite, parkGrants); err != nil {
		t.Fatalf("write grants while parked: %v", err)
	}
	if roots := hello.FileWrites.Grants().ReadRoots; !slices.Equal(roots, []string{"/while-parked"}) {
		t.Fatalf("parked token grants = %v, want the live [/while-parked]", roots)
	}

	// Restart on the same physical host: session/resume with the
	// identical bearer, a fresh capability, and the same live entry.
	holder2 := recycleRestart(t, h, id)
	if holder2 == holder {
		t.Fatal("restart reused the virtual holder id, want a fresh gs- child")
	}
	rec2 := h.record(id)
	if rec2.MCPToken != tok1 {
		t.Fatalf("restarted record bearer set=%v, want the retained one", rec2.MCPToken != "")
	}
	cap2 := boundCapability(h.runner, id)
	if cap2 == "" || cap2 == cap1 {
		t.Fatalf("restarted capability set=%v reused=%v, want a fresh one issued at launch", cap2 != "", cap2 == cap1)
	}
	if rec2.Capability == "" || rec2.Capability == rec1.Capability || rec2.Capability == cap2 || rec2.MCPEnv[EnvPiToken] != rec2.Capability {
		t.Fatalf("restarted association set=%v reused=%v live=%v same in mcp_env=%v, want one fresh nonce in both fields",
			rec2.Capability != "", rec2.Capability == rec1.Capability, rec2.Capability == cap2, rec2.MCPEnv[EnvPiToken] == rec2.Capability)
	}
	if rec2.HostPID != rec1.HostPID {
		t.Fatalf("restart HostPID = %d, want the same physical host %d", rec2.HostPID, rec1.HostPID)
	}
	if got := recycleEntryOf(h.runner, tok1); got != entry {
		t.Fatal("the restart did not reuse the retained live entry in place")
	}
	if entry.state != mcpAdmitActive {
		t.Fatal("reused entry is not active after the verified restart")
	}
	if entry.connected != connectedBefore || recycleClosed(entry.void) {
		t.Fatal("reuse replaced the Connected channel or closed void")
	}
	if got := recycleFakeTokens(acp); !slices.Equal(got, []string{tok1, tok1}) {
		t.Fatalf("%d bearers sent to AGY, want the identical token on both turns", len(got))
	}
	captures := acp.sessionCaptures()
	if len(captures) < 2 || captures[0].method != "session/new" || captures[1].method != "session/resume" {
		t.Fatalf("session captures = %+v, want new then resume on the same host", captures)
	}
	if capGot, _, ok := entry.credentials(id); !ok || capGot != cap2 {
		t.Fatalf("forwarding credentials after reuse: fresh=%v ok=%v, want the fresh capability", capGot == cap2, ok)
	}
	if rel := entry.admit(id); rel == nil {
		t.Fatal("admit refused after the verified restart")
	} else {
		rel()
	}
	// A grant revoked after reuse stops being served by the reused token.
	if err := h.runner.writePermissionGrants(id, convDir, PermissionWorkdirWrite, capabilityGrants{BaseLevel: PermissionReadOnly}); err != nil {
		t.Fatalf("revoke grants after reuse: %v", err)
	}
	hello, _, ok = h.runner.ResolveMCPToken(tok1)
	if !ok || hello.FileWrites == nil {
		t.Fatal("reused hello lost its grants closure")
	}
	if roots := hello.FileWrites.Grants().ReadRoots; len(roots) != 0 {
		t.Fatalf("revoked grants still served after reuse: %v", roots)
	}
	recycleCompleteTurn(t, h, shardHost, id, holder2)
}

func TestAgyWorkerMCPRecycleSupersededLabelVoidsInsteadOfParking(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		inflight bool
	}{
		{name: "idle", inflight: false},
		{name: "in-flight call", inflight: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, _, shardHost, _ := newRecycleAgyHarness(t, true)
			id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
			rec := h.record(id)
			entry := recycleEntryOf(h.runner, rec.MCPToken)
			if entry == nil {
				t.Fatal("no entry before superseded-core stop")
			}
			capTok := boundCapability(h.runner, id)
			if capTok == "" {
				t.Fatal("no live capability before superseded-core stop")
			}
			var release func()
			if tc.inflight {
				release = entry.admit(id)
				if release == nil {
					t.Fatal("could not admit the in-flight call")
				}
			}

			c := h.runner.conv(id)
			var stopErr error
			if !c.do(func() {
				stopErr = c.stopProcessLabelled("idle_timeout", supersededStopLabel)
			}) {
				t.Fatal("conversation loop ended before superseded-core stop")
			}
			if stopErr != nil {
				t.Fatalf("superseded-core stop: %v", stopErr)
			}
			if entry.state == mcpAdmitParked {
				t.Fatal("superseded-core stop parked the MCP entry")
			}
			if !recycleClosed(entry.void) {
				t.Fatal("superseded-core stop deferred terminal MCP voiding")
			}
			if _, _, err := h.runner.tokenHolder(capTok); err == nil {
				t.Fatal("superseded-core stop left the capability resolvable")
			}
			if release != nil {
				release()
			}
			recycleAssertTerminalVoid(t, h, id, entry)
		})
	}
}

func TestAgyWorkerMCPRecycleTerminalTeardowns(t *testing.T) {
	t.Parallel()

	t.Run("kill reason on a live process", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		if err := recycleStopEvidence(t, h, id, "kill"); err != nil {
			t.Fatalf("stopProcessEvidence(kill): %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("empty reason on a live process", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		if err := recycleStopEvidence(t, h, id, ""); err != nil {
			t.Fatalf("stopProcessEvidence(\"\"): %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("idle stop during an open turn", func(t *testing.T) {
		t.Parallel()
		h, _, _, _ := newRecycleAgyHarness(t, true)
		id, _ := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		if entry == nil {
			t.Fatal("no entry during the open turn")
		}
		if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
			t.Fatalf("stopProcessEvidence during turn: %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("idle stop after a failed last turn", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		c := h.runner.conv(id)
		c.do(func() {
			_ = c.update(func(rec *Record) { rec.LastTurn = turnStamp(999, TurnFailed) })
		})
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
			t.Fatalf("stopProcessEvidence after failed turn: %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("nil process stop after park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		if err := recycleStopEvidence(t, h, id, "explicit_stop"); err != nil {
			t.Fatalf("nil-process stop: %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("finishClose after park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		c := h.runner.conv(id)
		c.do(func() { c.finishClose() })
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("holder stopError failure voids the park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		shardHost.set(func() { shardHost.stopErr = errors.New("holder busy") })
		t.Cleanup(func() { shardHost.set(func() { shardHost.stopErr = nil }) })
		err := recycleStopEvidence(t, h, id, "idle_timeout")
		if err == nil {
			t.Fatal("stopProcessEvidence hid the holder stop failure")
		}
		recycleAssertTerminalVoid(t, h, id, entry)
		rec := h.record(id)
		if rec.HolderID != holder {
			t.Fatalf("record HolderID = %q after the failed release, want the retained %q", rec.HolderID, holder)
		}
	})
	t.Run("harness switch rollback after park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		prev := h.record(id)
		c := h.runner.conv(id)
		c.do(func() {
			// The switch window defers record writes; rollback flushes the
			// dirty record it restored, which is what persists the wipe.
			c.recordDirty = true
			c.rollbackHarnessSwitch(&harnessSwitchState{prevRec: prev}, "")
		})
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("dead binding cleanup after park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		c := h.runner.conv(id)
		root := h.record(id).Root
		var derr error
		c.do(func() { derr = c.closeDeadBinding(deadCheckoutRefusal(root)) })
		if derr != nil {
			t.Fatalf("closeDeadBinding: %v", derr)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
		rec := h.record(id)
		if rec.DeadBindingClosure == nil {
			t.Fatal("dead-binding closure record carries no closure stamp")
		}
	})
	t.Run("process close error alone voids despite a released holder", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		closeErr := errors.New("injected close failure")
		c := h.runner.conv(id)
		wrapped := false
		c.do(func() {
			if hp, ok := c.proc.(holderProcess); ok {
				c.proc = &recycleCloseErrorProc{Process: c.proc, holderProcess: hp, err: closeErr}
				wrapped = true
			}
		})
		if !wrapped {
			t.Fatal("the worker process is not holder-backed; cannot inject the Close failure")
		}
		err := recycleStopEvidence(t, h, id, "idle_timeout")
		if !errors.Is(err, closeErr) {
			t.Fatalf("stopProcessEvidence error = %v, want the injected Close failure", err)
		}
		// The holder stands released (nil StopError), so the Close error
		// alone is the independent cause of the terminal void.
		recycleAssertTerminalVoid(t, h, id, entry)
		if rec := h.record(id); rec.HolderID != "" {
			t.Fatalf("record HolderID = %q, want the holder released despite the Close failure", rec.HolderID)
		}
	})
	t.Run("nil process requestStop after park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		c := h.runner.conv(id)
		c.do(func() { c.requestStop("explicit_stop") })
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("nil process letGo after park", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		_, _, entry := recycleParkViaIdleStop(t, h, id)
		c := h.runner.conv(id)
		c.do(func() { c.letGo() })
		recycleAssertTerminalVoid(t, h, id, entry)
	})
	t.Run("closeAfterReport excludes retention", func(t *testing.T) {
		t.Parallel()
		h, _, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		c := h.runner.conv(id)
		c.do(func() {
			_ = c.update(func(rec *Record) { rec.CloseAfterReport = true })
		})
		entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
		if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
			t.Fatalf("stopProcessEvidence with CloseAfterReport: %v", err)
		}
		recycleAssertTerminalVoid(t, h, id, entry)
	})
}

func TestAgyWorkerMCPRecycleRestartMismatchAndOpenFailure(t *testing.T) {
	t.Parallel()

	assertFreshRestart := func(t *testing.T, h *leadHarness, acp *agyShardACPResponder, shardHost *shardFakeHolders, id, tok1 string, entry1 *mcpToken) string {
		t.Helper()
		holder2 := recycleRestart(t, h, id)
		rec := h.record(id)
		if rec.MCPToken == "" || rec.MCPToken == tok1 {
			t.Fatalf("fresh restart bearer set=%v parked one=%v, want a newly minted bearer", rec.MCPToken != "", rec.MCPToken == tok1)
		}
		if !recycleClosed(entry1.void) || recycleEntryOf(h.runner, tok1) != nil {
			t.Fatal("the parked candidate survived a mismatched restart")
		}
		if got := recycleFakeTokens(acp); len(got) != 2 || got[0] != tok1 || got[1] != rec.MCPToken {
			t.Fatalf("%d bearers sent to AGY, want the parked one and then the recorded fresh one", len(got))
		}
		recycleCompleteTurn(t, h, shardHost, id, holder2)
		return holder2
	}

	t.Run("identity missing at restart", func(t *testing.T) {
		t.Parallel()
		h, acp, shardHost, wrap := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		tok1, _, entry1 := recycleParkViaIdleStop(t, h, id)
		wrap.setMissing(true)
		assertFreshRestart(t, h, acp, shardHost, id, tok1, entry1)
	})
	t.Run("host identity replaced at restart", func(t *testing.T) {
		t.Parallel()
		h, acp, shardHost, wrap := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		tok1, _, entry1 := recycleParkViaIdleStop(t, h, id)
		wrap.setGen("gen-replaced")
		assertFreshRestart(t, h, acp, shardHost, id, tok1, entry1)
	})
	t.Run("startChild pid mismatch at restart", func(t *testing.T) {
		t.Parallel()
		h, acp, shardHost, wrap := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		tok1, _, entry1 := recycleParkViaIdleStop(t, h, id)
		wrap.setPID(9999)
		assertFreshRestart(t, h, acp, shardHost, id, tok1, entry1)
	})
	t.Run("physical host drained while parked", func(t *testing.T) {
		t.Parallel()
		h, acp, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		oldPID := h.record(id).HostPID
		tok1, _, entry1 := recycleParkViaIdleStop(t, h, id)
		shardHost.shardMu.Lock()
		shardHost.shardBuckets = map[wsholder.ShardKey]shardBucket{}
		shardHost.shardMu.Unlock()
		holder2 := recycleRestart(t, h, id)
		if got := h.record(id).HostPID; got == oldPID {
			t.Fatalf("restart kept HostPID %d after the host drain", got)
		}
		rec := h.record(id)
		if rec.MCPToken == tok1 || !recycleClosed(entry1.void) {
			t.Fatal("drained-host restart reused the parked bearer or left it unvoided")
		}
		if got := recycleFakeTokens(acp); len(got) != 2 || got[1] != rec.MCPToken {
			t.Fatalf("%d bearers sent after the drain, want the parked one and then the recorded fresh one", len(got))
		}
		recycleCompleteTurn(t, h, shardHost, id, holder2)
	})

	openFailure := func(t *testing.T, method string) {
		t.Helper()
		h, acp, shardHost, _ := newRecycleAgyHarness(t, true)
		id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
		tok1, _, entry1 := recycleParkViaIdleStop(t, h, id)
		var fail atomic.Bool
		fail.Store(true)
		acp.mu.Lock()
		acp.onMethod = func(_, m string, _ json.RawMessage) (string, string, bool, bool) {
			if m == method && fail.Load() {
				return "", "injected open failure", true, true
			}
			return "", "", false, false
		}
		acp.mu.Unlock()
		h.send(id, "turn with failing open")
		eventually(t, "the failed start to revoke the selected entry", func() bool {
			rec, err := h.readRecord(id)
			return err == nil && rec.MCPToken == "" && recycleEntryOf(h.runner, tok1) == nil
		})
		if !recycleClosed(entry1.void) {
			t.Fatal("the selected parked entry survived the failed open")
		}
		if _, _, ok := h.runner.ResolveMCPToken(tok1); ok {
			t.Fatal("the failed open left the selected bearer resolvable")
		}
		fail.Store(false)
		holder2 := recycleRestart(t, h, id)
		rec := h.record(id)
		if rec.MCPToken == "" || rec.MCPToken == tok1 {
			t.Fatalf("post-failure restart bearer set=%v parked one=%v, want a fresh bearer", rec.MCPToken != "", rec.MCPToken == tok1)
		}
		if got := recycleFakeTokens(acp); !slices.Equal(got, []string{tok1, rec.MCPToken}) {
			t.Fatalf("%d bearers sent to AGY, want the parked token once and the fresh token after recovery", len(got))
		}
		recycleCompleteTurn(t, h, shardHost, id, holder2)
	}
	t.Run("initialize failure before open revokes", func(t *testing.T) {
		t.Parallel()
		openFailure(t, "initialize")
	})
	t.Run("session resume failure during open revokes", func(t *testing.T) {
		t.Parallel()
		openFailure(t, "session/resume")
	})
}

func TestAgyWorkerMCPRecycleNonShardWorkerVoidsOnIdleStop(t *testing.T) {
	t.Parallel()
	h, _, shardHost, _ := newRecycleAgyHarness(t, false)
	id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
	if len(holder) >= 3 && holder[:3] == "gs-" {
		t.Fatalf("non-shard harness produced shard holder %q", holder)
	}
	entry := recycleEntryOf(h.runner, h.record(id).MCPToken)
	if entry == nil {
		t.Fatal("no entry for the non-shard worker")
	}
	if err := recycleStopEvidence(t, h, id, "idle_timeout"); err != nil {
		t.Fatalf("non-shard idle stop: %v", err)
	}
	recycleAssertTerminalVoid(t, h, id, entry)
}
