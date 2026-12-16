package wsagent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type shardCensusHolders struct {
	HolderHost
	mu         sync.Mutex
	incomplete bool
	hideID     string
	extras     []wsholder.Info
}

func (s *shardCensusHolders) setState(incomplete bool, hideID string, extras ...wsholder.Info) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incomplete = incomplete
	s.hideID = hideID
	s.extras = append([]wsholder.Info(nil), extras...)
}

func (s *shardCensusHolders) List() wsholder.Listing {
	out := s.HolderHost.List()
	s.mu.Lock()
	incomplete := s.incomplete
	hideID := s.hideID
	extras := append([]wsholder.Info(nil), s.extras...)
	s.mu.Unlock()
	if incomplete {
		out.Incomplete = true
	}
	if hideID != "" {
		filtered := make([]wsholder.Info, 0, len(out.Holders))
		for _, info := range out.Holders {
			if info.ID == hideID {
				continue
			}
			filtered = append(filtered, info)
		}
		out.Holders = filtered
	}
	out.Holders = append(out.Holders, extras...)
	return out
}

func rekeyShardWorkers(t *testing.T, h *leadHarness, sharedPID int, bindings []struct {
	convID  string
	oldID   string
	shardID string
}) {
	t.Helper()
	h.holders.mu.Lock()
	for _, b := range bindings {
		fh := h.holders.holders[b.oldID]
		if fh == nil {
			h.holders.mu.Unlock()
			t.Fatalf("missing fake holder %s", b.oldID)
		}
		delete(h.holders.holders, b.oldID)
		fh.id = b.shardID
		fh.pid = sharedPID
		h.holders.holders[b.shardID] = fh
		for i, id := range h.holders.order {
			if id == b.oldID {
				h.holders.order[i] = b.shardID
				break
			}
		}
	}
	h.holders.mu.Unlock()

	for _, b := range bindings {
		rec := h.record(b.convID)
		rec.HolderID = b.shardID
		rec.MCPHolder = b.shardID
		rec.HostPID = sharedPID
		if err := writeRecord(wsdashboard.SessionDir(h.dir, b.convID), rec); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShardHolderGenerationAndFailedPlaceholderFiltering(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		id      string
		wantGen string
		wantOK  bool
	}{
		{id: "gc-genA-1", wantGen: "genA", wantOK: true},
		{id: "gs-shardA-1", wantGen: "shardA", wantOK: true},
		{id: "gs-boot001-genB-42", wantGen: "boot001-genB", wantOK: true},
		{id: "gp-ptyA-1", wantGen: "", wantOK: false},
		{id: "h1", wantGen: "", wantOK: false},
		{id: "gs-", wantGen: "", wantOK: false},
		{id: "gs-shardA-", wantGen: "", wantOK: false},
		{id: "gs-shardA-abc", wantGen: "", wantOK: false},
		{id: "gs--1", wantGen: "", wantOK: false},
	} {
		gen, ok := holderGeneration(tc.id)
		if gen != tc.wantGen || ok != tc.wantOK {
			t.Fatalf("holderGeneration(%q) = (%q, %v), want (%q, %v)", tc.id, gen, ok, tc.wantGen, tc.wantOK)
		}
	}

	for _, tc := range []struct {
		name string
		info wsholder.Info
		want bool
	}{
		{name: "failed core placeholder", info: wsholder.Info{ID: "genA", PID: 5000}, want: true},
		{name: "failed shard placeholder", info: wsholder.Info{ID: "shardA", PID: 6000}, want: true},
		{name: "unattached gc child excluded", info: wsholder.Info{ID: "gc-genA-1", PID: 5000}, want: false},
		{name: "unattached gs child excluded", info: wsholder.Info{ID: "gs-shardA-1", PID: 6000}, want: false},
		{name: "unattached gp pty child excluded", info: wsholder.Info{ID: "gp-ptyA-1", PID: 7000}, want: false},
		{name: "attached generation excluded", info: wsholder.Info{ID: "shardA", PID: 6000, Attached: true}, want: false},
		{name: "child status present excluded", info: wsholder.Info{ID: "shardA", Child: &wsholder.ChildStatus{PID: 4001}}, want: false},
		{name: "session payload present excluded", info: wsholder.Info{ID: "shardA", Session: json.RawMessage(`{}`)}, want: false},
		{name: "empty id excluded", info: wsholder.Info{PID: 6000}, want: false},
	} {
		if got := isFailedHolderGeneration(tc.info); got != tc.want {
			t.Fatalf("isFailedHolderGeneration(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	aliveShard := func(pid int) bool { return pid == 6000 }
	inv := wsholder.Listing{
		Incomplete: true,
		Holders: []wsholder.Info{
			{ID: "shardA", PID: 6000},
			{ID: "shardB", PID: 6001},
			{ID: "gp-ptyA-1", PID: 6002},
		},
	}
	if !matchingFailedGenerationPIDAlive("gs-shardA-1", inv, aliveShard) {
		t.Fatal("expected alive matching shard holder PID to report true")
	}
	if matchingFailedGenerationPIDAlive("gs-shardB-1", inv, aliveShard) {
		t.Fatal("expected dead matching shard holder PID to report false")
	}
	if matchingFailedGenerationPIDAlive("gp-ptyA-1", inv, func(int) bool { return true }) {
		t.Fatal("expected gp- PTY ID to remain excluded from generation matching")
	}
}

func TestShardIncompleteCensusCoversHolderRules(t *testing.T) {
	t.Parallel()
	aliveAll := func(int) bool { return true }
	deadAll := func(int) bool { return false }

	// Complete census absence proves virtual session gone even when shared HostPID
	// and a same-PID sibling remain alive.
	completeWithSamePIDSibling := wsholder.Listing{
		Incomplete: false,
		Holders: []wsholder.Info{
			{ID: "gs-shardA-2", PID: 4001, Attached: true, Child: &wsholder.ChildStatus{State: "running", PID: 4001}},
		},
	}
	if incompleteCensusCoversHolder("gs-shardA-1", 4001, completeWithSamePIDSibling, aliveAll) {
		t.Fatal("complete census deferred absence despite missing gs-shardA-1")
	}

	// Matching failed shard holder placeholder:
	// - Alive shard holder PID protects virtual session even when shared hostPID appears dead.
	// - Dead shard holder PID + dead hostPID settles immediately.
	// - Dead shard holder PID + live shared hostPID stays conservative on ambiguous scan.
	matchingShardAliveHolder := wsholder.Listing{
		Incomplete: true,
		Holders: []wsholder.Info{
			{ID: "shardA", PID: 6000, Attached: false},
		},
	}
	onlyShardHolderAlive := func(pid int) bool { return pid == 6000 }
	if !incompleteCensusCoversHolder("gs-shardA-1", 4001, matchingShardAliveHolder, onlyShardHolderAlive) {
		t.Fatal("matching live shard holder PID did not protect gs-shardA-1 during incomplete scan")
	}
	if incompleteCensusCoversHolder("gs-shardA-1", 4001, matchingShardAliveHolder, deadAll) {
		t.Fatal("provably dead shard holder and shared PID did not settle immediately")
	}
	onlyHostAlive := func(pid int) bool { return pid == 4001 }
	if !incompleteCensusCoversHolder("gs-shardA-1", 4001, matchingShardAliveHolder, onlyHostAlive) {
		t.Fatal("ambiguous incomplete scan with live shared PID failed to stay conservative")
	}

	// Unrelated failed generation with attached same-PID sibling:
	// - Live shared PID or unknown liveness stays conservative (never duplicates).
	// - Dead shared PID settles immediately.
	unrelatedWithSibling := wsholder.Listing{
		Incomplete: true,
		Holders: []wsholder.Info{
			{ID: "gs-shardA-2", PID: 4001, Attached: true, Child: &wsholder.ChildStatus{State: "running", PID: 4001}},
			{ID: "shardB", PID: 6001, Attached: false},
		},
	}
	if !incompleteCensusCoversHolder("gs-shardA-1", 4001, unrelatedWithSibling, aliveAll) {
		t.Fatal("attached same-PID sibling overrode incomplete scan while shared PID is alive")
	}
	if !incompleteCensusCoversHolder("gs-shardA-1", 4001, unrelatedWithSibling, nil) {
		t.Fatal("attached same-PID sibling overrode incomplete scan with unknown liveness")
	}
	if incompleteCensusCoversHolder("gs-shardA-1", 4001, unrelatedWithSibling, deadAll) {
		t.Fatal("dead shared PID waited on unrelated failed shard generation")
	}

	// Unattached gp- entry must not be mistaken for an unrelated failed generation
	// placeholder that allows settling; incomplete scan still protects gs-shardA-1.
	onlyPTYExcluded := wsholder.Listing{
		Incomplete: true,
		Holders: []wsholder.Info{
			{ID: "gp-ptyA-1", PID: 7000, Attached: false},
		},
	}
	if !incompleteCensusCoversHolder("gs-shardA-1", 4001, onlyPTYExcluded, deadAll) {
		t.Fatal("gp- entry was treated as failed generation placeholder")
	}
}

func TestShardCompleteCensusAbsenceSettlesSessionWithSamePIDSibling(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendAgy, true)
	id1, h1 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	id2, h2 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	h.runner.Close()
	h.holders.restart()

	const sharedPID = 4099
	rekeyShardWorkers(t, h, sharedPID, []struct {
		convID  string
		oldID   string
		shardID string
	}{
		{convID: id1, oldID: h1, shardID: "gs-shardA-1"},
		{convID: id2, oldID: h2, shardID: "gs-shardA-2"},
	})
	tok2 := h.record(id2).MCPToken

	// gs-shardA-1 exited while daemon was down; gs-shardA-2 keeps sharedPID alive.
	h.holders.vanish("gs-shardA-1")
	h.opts.Alive = func(pid int) bool { return pid == sharedPID }
	h.opts.heartbeat = time.Hour
	h.startAt("http://127.0.0.1:1")
	wait(t, "complete shard scan", h.runner.rejoined)

	// Absent virtual session settles immediately despite sharedPID still running.
	wstestutil.Wait(t, "absent shard session settled", func() (bool, string) {
		rec1 := h.record(id1)
		if rec1.HolderID == "" && rec1.HostPID == 0 && !rec1.TurnOpen {
			return true, "settled"
		}
		return false, rec1.HolderID
	})
	if h.holders.opCount("stop gs-shardA-1") != 0 || h.holders.opCount("stop gs-shardA-2") != 0 {
		t.Fatalf("unexpected stop calls on shared shard: %v", h.holders.opList())
	}

	// Sibling gs-shardA-2 stays attached, restores MCP, and completes its turn.
	rec2 := h.record(id2)
	if rec2.HolderID != "gs-shardA-2" || rec2.HostPID != sharedPID || !rec2.TurnOpen {
		t.Fatalf("same-PID sibling disrupted: %+v", rec2)
	}
	if _, _, ok := h.runner.ResolveMCPToken(tok2); !ok {
		t.Fatal("same-PID sibling MCP token was not restored")
	}
	completeRecoveryWorker(t, h, BackendAgy, "gs-shardA-2")
	wstestutil.Wait(t, "sibling turn completed", func() (bool, string) {
		turn := h.record(id2).LastTurn
		for _, rep := range got.list() {
			if rep.env.ReplyTo == AgentAddress(id2) && turn != nil && turn.Result.Status == TurnDone {
				return true, "done"
			}
		}
		return false, "waiting"
	})
}

func TestShardIncompleteScanPreservesRunningVirtualSessionAndSettlesWhenGone(t *testing.T) {
	t.Parallel()

	t.Run("matching_shard_holder_pid_alive_past_deadline_never_duplicates", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendAgy, true)
		id1, h1 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		id2, h2 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		h.runner.Close()
		h.holders.restart()

		const sharedPID = 4101
		const shardHolderPID = 6101
		rekeyShardWorkers(t, h, sharedPID, []struct {
			convID  string
			oldID   string
			shardID string
		}{
			{convID: id1, oldID: h1, shardID: "gs-shardA-1"},
			{convID: id2, oldID: h2, shardID: "gs-shardA-2"},
		})
		tok1 := h.record(id1).MCPToken
		launches := h.holders.opCount("launch")

		census := &shardCensusHolders{HolderHost: h.holders}
		census.setState(true, "gs-shardA-1", wsholder.Info{ID: "shardA", PID: shardHolderPID, Attached: false})
		h.opts.Holders = census

		var clockMu sync.Mutex
		now := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
		h.opts.Now = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		// Even if sharedPID probe reports false, alive matching shard holder PID keeps it protected.
		h.opts.Alive = func(pid int) bool { return pid == shardHolderPID }
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "incomplete shard scan", h.runner.rejoined)

		if _, err := h.runner.Send(id1, "follow-up while scan ambiguous"); err != nil {
			t.Fatal(err)
		}
		c1 := h.runner.conv(id1)
		if c1 == nil || !c1.do(c1.heartbeat) {
			t.Fatal("worker loop missing during ambiguous incomplete scan")
		}

		clockMu.Lock()
		now = now.Add(workerRejoinIncompleteWait + 10*time.Second)
		clockMu.Unlock()
		if !c1.do(c1.heartbeat) || !c1.do(c1.heartbeat) {
			t.Fatal("worker loop ended past incomplete-census deadline")
		}
		rec1 := h.record(id1)
		if rec1.HolderID != "gs-shardA-1" || rec1.HostPID != sharedPID || !rec1.TurnOpen {
			t.Fatalf("live matching shard holder settled prematurely: %+v", rec1)
		}
		if n := h.holders.opCount("launch"); n != launches {
			t.Fatalf("ambiguous scan launched duplicate session: %v", h.holders.opList())
		}
		if len(got.list()) != 0 {
			t.Fatalf("ambiguous scan prematurely settled turn: %+v", got.list())
		}

		// Census recovers: virtual session reattaches without duplicating and restores MCP.
		census.setState(false, "")
		if !c1.do(c1.heartbeat) {
			t.Fatal("worker loop ended on census recovery")
		}
		wstestutil.Wait(t, "reattached gs-shardA-1 restores MCP", func() (bool, string) {
			_, _, ok := h.runner.ResolveMCPToken(tok1)
			if ok {
				return true, "restored"
			}
			return false, "pending"
		})
		if n := h.holders.opCount("launch"); n != launches {
			t.Fatalf("census recovery launched duplicate session: %v", h.holders.opList())
		}
	})

	t.Run("same_pid_sibling_and_unrelated_generation_never_duplicate_running_session", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendAgy, true)
		id1, h1 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		id2, h2 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		h.runner.Close()
		h.holders.restart()

		const sharedPID = 4102
		rekeyShardWorkers(t, h, sharedPID, []struct {
			convID  string
			oldID   string
			shardID string
		}{
			{convID: id1, oldID: h1, shardID: "gs-shardA-1"},
			{convID: id2, oldID: h2, shardID: "gs-shardA-2"},
		})
		tok1, tok2 := h.record(id1).MCPToken, h.record(id2).MCPToken
		launches := h.holders.opCount("launch")

		// Hide gs-shardA-1 under an incomplete census where same-PID sibling gs-shardA-2
		// is attached and an unrelated generation shardB failed.
		census := &shardCensusHolders{HolderHost: h.holders}
		census.setState(true, "gs-shardA-1", wsholder.Info{ID: "shardB", PID: 6102, Attached: false})
		h.opts.Holders = census

		var clockMu sync.Mutex
		now := time.Date(2026, 12, 15, 1, 5, 0, 0, time.UTC)
		h.opts.Now = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		h.opts.Alive = func(pid int) bool { return pid == sharedPID }
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "ambiguous incomplete shard scan", h.runner.rejoined)

		if _, _, ok := h.runner.ResolveMCPToken(tok2); !ok {
			t.Fatal("attached same-PID sibling failed to restore MCP")
		}
		if _, err := h.runner.Send(id1, "queued during sibling ambiguous scan"); err != nil {
			t.Fatal(err)
		}
		c1 := h.runner.conv(id1)
		clockMu.Lock()
		now = now.Add(workerRejoinIncompleteWait + 5*time.Second)
		clockMu.Unlock()
		if !c1.do(c1.heartbeat) {
			t.Fatal("worker loop ended during ambiguous sibling scan")
		}
		if rec1 := h.record(id1); rec1.HolderID != "gs-shardA-1" || !rec1.TurnOpen {
			t.Fatalf("still-running virtual session settled under ambiguous sibling scan: %+v", rec1)
		}
		if n := h.holders.opCount("launch"); n != launches {
			t.Fatalf("ambiguous sibling scan launched duplicate: %v", h.holders.opList())
		}

		// Census recovers: gs-shardA-1 reattaches cleanly.
		census.setState(false, "")
		if !c1.do(c1.heartbeat) {
			t.Fatal("worker loop ended on census recovery")
		}
		wstestutil.Wait(t, "recovered gs-shardA-1 restores MCP", func() (bool, string) {
			_, _, ok := h.runner.ResolveMCPToken(tok1)
			if ok {
				return true, "restored"
			}
			return false, "pending"
		})
	})

	t.Run("bounded_wait_settles_when_matching_and_host_pids_proven_gone", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendAgy, true)
		id1, h1 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		h.runner.Close()
		h.holders.restart()

		const sharedPID = 4103
		rekeyShardWorkers(t, h, sharedPID, []struct {
			convID  string
			oldID   string
			shardID string
		}{
			{convID: id1, oldID: h1, shardID: "gs-shardA-1"},
		})
		launches := h.holders.opCount("launch")
		h.holders.vanish("gs-shardA-1")

		// Matching failed shard placeholder with PID=0 (e.g. discovery error without
		// recorded holder PID) waits up to workerRejoinIncompleteWait, then settles
		// once sharedPID is provably dead.
		census := &shardCensusHolders{HolderHost: h.holders}
		census.setState(true, "", wsholder.Info{ID: "shardA", PID: 0, Attached: false})
		h.opts.Holders = census

		var clockMu sync.Mutex
		now := time.Date(2026, 12, 15, 1, 10, 0, 0, time.UTC)
		h.opts.Now = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		h.opts.Alive = func(int) bool { return false }
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "initial incomplete shard scan", h.runner.rejoined)

		c1 := h.runner.conv(id1)
		if !c1.do(c1.heartbeat) {
			t.Fatal("worker ended before incomplete wait")
		}
		clockMu.Lock()
		now = now.Add(workerRejoinIncompleteWait - time.Second)
		clockMu.Unlock()
		if !c1.do(c1.heartbeat) {
			t.Fatal("worker ended before bounded deadline")
		}
		if rec := h.record(id1); rec.HolderID != "gs-shardA-1" || !rec.TurnOpen {
			t.Fatalf("settled before bounded incomplete deadline: %+v", rec)
		}
		if n := h.holders.opCount("launch"); n != launches {
			t.Fatalf("launched before bounded incomplete deadline: %v", h.holders.opList())
		}

		clockMu.Lock()
		now = now.Add(2 * time.Second)
		clockMu.Unlock()
		if !c1.do(c1.heartbeat) {
			t.Fatal("worker ended at bounded deadline")
		}
		if rec := h.record(id1); rec.HolderID != "" || rec.HostPID != 0 {
			t.Fatalf("proven-dead shard session did not settle past bounded deadline: %+v", rec)
		}
		if !strings.Contains(h.log.String(), "settling as gone") {
			t.Fatalf("expected bounded settlement log, got: %s", h.log.String())
		}
	})
}

func TestShardWorkerHolderMatchesTokenAndIdentity(t *testing.T) {
	t.Parallel()

	t.Run("shared_pid_ownership_matrix", func(t *testing.T) {
		const sharedPID = 4201
		rec1 := Record{Backend: BackendAgy, ReplyID: "w1", Root: "/root", Cwd: "/work/1", HostPID: sharedPID, Capability: "tok-1"}
		rec2 := Record{Backend: BackendAgy, ReplyID: "w2", Root: "/root", Cwd: "/work/2", HostPID: sharedPID, Capability: "tok-2"}
		meta1 := holderSession{Kind: holderKindAgentWorker, Backend: BackendAgy, ReplyID: "w1", Cwd: "/work/1", Capability: capabilityHash("tok-1")}
		meta2 := holderSession{Kind: holderKindAgentWorker, Backend: BackendAgy, ReplyID: "w2", Cwd: "/work/2", Capability: capabilityHash("tok-2")}
		child := &wsholder.ChildStatus{PID: sharedPID}

		if !workerHolderMatches(rec1, meta1, child) || !workerHolderMatches(rec2, meta2, child) {
			t.Fatal("valid shared-PID virtual workers rejected")
		}
		if workerHolderMatches(rec1, meta2, child) || workerHolderMatches(rec2, meta1, child) {
			t.Fatal("shared-PID sibling identity/token cross-matched")
		}
		for _, tc := range []struct {
			name string
			edit func(*holderSession, **wsholder.ChildStatus)
		}{
			{name: "wrong capability token", edit: func(m *holderSession, _ **wsholder.ChildStatus) { m.Capability = capabilityHash("wrong-token") }},
			{name: "empty capability token", edit: func(m *holderSession, _ **wsholder.ChildStatus) { m.Capability = "" }},
			{name: "wrong reply id", edit: func(m *holderSession, _ **wsholder.ChildStatus) { m.ReplyID = "w2" }},
			{name: "wrong cwd", edit: func(m *holderSession, _ **wsholder.ChildStatus) { m.Cwd = "/work/other" }},
			{name: "wrong backend", edit: func(m *holderSession, _ **wsholder.ChildStatus) { m.Backend = BackendCodex }},
			{name: "wrong kind", edit: func(m *holderSession, _ **wsholder.ChildStatus) { m.Kind = holderKindLead }},
			{name: "wrong pid", edit: func(_ *holderSession, c **wsholder.ChildStatus) { *c = &wsholder.ChildStatus{PID: sharedPID + 1} }},
			{name: "nil child", edit: func(_ *holderSession, c **wsholder.ChildStatus) { *c = nil }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := meta1
				c := child
				tc.edit(&m, &c)
				if workerHolderMatches(rec1, m, c) {
					t.Fatalf("mismatched %s accepted", tc.name)
				}
			})
		}
	})

	t.Run("runner_rejects_mismatched_shard_token_without_stopping_shared_host", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendAgy, true)
		id1, h1 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		id2, h2 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		h.runner.Close()
		h.holders.restart()

		const sharedPID = 4202
		rekeyShardWorkers(t, h, sharedPID, []struct {
			convID  string
			oldID   string
			shardID string
		}{
			{convID: id1, oldID: h1, shardID: "gs-shardA-1"},
			{convID: id2, oldID: h2, shardID: "gs-shardA-2"},
		})
		tok2 := h.record(id2).MCPToken

		// Tamper with gs-shardA-1's capability token while keeping sharedPID identical.
		h.holders.set(func() {
			var meta holderSession
			if err := json.Unmarshal(h.holders.holders["gs-shardA-1"].session, &meta); err != nil {
				t.Fatal(err)
			}
			meta.Capability = capabilityHash("stale-or-foreign-token")
			raw, _ := json.Marshal(meta)
			h.holders.holders["gs-shardA-1"].session = raw
		})

		h.startAt("http://127.0.0.1:1")
		wait(t, "shard ownership scan", h.runner.rejoined)

		wstestutil.Wait(t, "mismatched shard session rejected", func() (bool, string) {
			rec := h.record(id1)
			if rec.HolderID == "" && !rec.TurnOpen {
				return true, "rejected"
			}
			return false, rec.HolderID
		})
		if h.holders.opCount("stop gs-shardA-1") != 0 || h.holders.opCount("stop gs-shardA-2") != 0 {
			t.Fatalf("ownership mismatch stopped shard holder: %v", h.holders.opList())
		}
		if rec2 := h.record(id2); rec2.HolderID != "gs-shardA-2" || !rec2.TurnOpen {
			t.Fatalf("valid sibling gs-shardA-2 affected by w1 mismatch: %+v", rec2)
		}
		if _, _, ok := h.runner.ResolveMCPToken(tok2); !ok {
			t.Fatal("valid sibling gs-shardA-2 did not restore MCP token")
		}
	})
}

func TestShardOrphanRejoinMCPRecovery(t *testing.T) {
	t.Parallel()
	h, _ := workerRecoveryHarness(t, BackendAgy, true)
	id1, h1 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	id2, h2 := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	h.runner.Close()
	h.holders.restart()

	const sharedPID = 4301
	rekeyShardWorkers(t, h, sharedPID, []struct {
		convID  string
		oldID   string
		shardID string
	}{
		{convID: id1, oldID: h1, shardID: "gs-shardA-1"},
		{convID: id2, oldID: h2, shardID: "gs-shardA-2"},
	})
	rec1 := h.record(id1)
	tok1, tok2 := rec1.MCPToken, h.record(id2).MCPToken
	if tok1 == "" || tok2 == "" {
		t.Fatalf("expected persisted MCP tokens, got tok1=%q tok2=%q", tok1, tok2)
	}

	// Simulate an orphaned virtual shard session temporarily unlisted in an
	// incomplete census while sibling gs-shardA-2 is attached on sharedPID.
	census := &shardCensusHolders{HolderHost: h.holders}
	census.setState(true, "gs-shardA-1", wsholder.Info{ID: "shardA", PID: 6301, Attached: false})
	h.opts.Holders = census
	h.opts.Alive = func(pid int) bool { return pid == sharedPID || pid == 6301 }
	h.opts.heartbeat = time.Hour
	h.startAt("http://127.0.0.1:1")
	wait(t, "startup publication with orphaned shard session", h.runner.rejoined)

	// Sibling gs-shardA-2 already restored its MCP bearer; unknown tokens fail immediately.
	if _, _, ok := h.runner.ResolveMCPToken(tok2); !ok {
		t.Fatal("same-PID sibling MCP token missing after startup scan")
	}
	if _, _, reason, _, transient := h.runner.ResolveMCPTokenContext(context.Background(), "unknown-shard-token"); reason != "token unknown" || transient {
		t.Fatalf("unknown token = (reason=%q transient=%v), want token unknown", reason, transient)
	}

	// Orphan gs-shardA-1's persisted token stays pending across startup publication
	// until the shard census completes and restores it.
	entered := make(chan struct{})
	prevHook := mcpAfterMiss
	mcpAfterMiss = func() { close(entered) }
	t.Cleanup(func() { mcpAfterMiss = prevHook })

	type resolveResult struct {
		sessionKey string
		reason     string
		attemptID  string
		transient  bool
	}
	done := make(chan resolveResult, 1)
	go func() {
		hello, _, reason, attemptID, transient := h.runner.ResolveMCPTokenContext(context.Background(), tok1)
		done <- resolveResult{sessionKey: hello.Env[EnvAgentSessionKey], reason: reason, attemptID: attemptID, transient: transient}
	}()
	wstestutil.WaitSignal(t, "shard orphan pending MCP recovery wait", entered)

	census.setState(false, "")
	c1 := h.runner.conv(id1)
	if c1 == nil || !c1.do(c1.heartbeat) {
		t.Fatal("orphaned shard worker loop unavailable for recovery heartbeat")
	}
	got := waitValue(t, "orphaned shard worker MCP recovery", done)
	if got.reason != "" || got.transient || !strings.HasPrefix(got.attemptID, "rec-") {
		t.Fatalf("orphaned shard MCP recovery = %+v, want success with rec- attempt ID", got)
	}
	if got.sessionKey != rec1.WSKey {
		t.Fatalf("restored MCP hello session key = %q, want %q", got.sessionKey, rec1.WSKey)
	}
}
