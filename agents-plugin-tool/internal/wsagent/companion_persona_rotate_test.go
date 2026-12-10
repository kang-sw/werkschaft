package wsagent

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func newBrainRotateTestRunner(t *testing.T, root, backendName string, src CompanionPromptSource) (*Runner, *wsCompactBackend, string) {
	t.Helper()
	cfgOpts := wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	keys := &fakeLeadKeys{}
	b := &wsCompactBackend{}
	builtin := BuiltinBackendRegistrations()[backendName]
	reg := BackendRegistration{
		Backend:          b,
		Permission:       builtin.Permission,
		Lifecycle:        builtin.Lifecycle,
		Catalog:          builtin.Catalog,
		NativeCompaction: builtin.NativeCompaction,
		LeadProfile:      builtin.LeadProfile,
		PermissionModes:  builtin.PermissionModes,
		Profiles:         builtin.Profiles,
	}
	restoreFn := func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
		return "<ws-restore cause=\"" + string(cause) + "\">\nkey=" + wsKey + "\n</ws-restore>\n", nil
	}
	runner := NewRunner(Options{
		Dir:           t.TempDir(),
		Config:        cfgOpts,
		Keys:          &fakeKeys{},
		LeadKeys:      keys,
		Holders:       newFakeHolders(t),
		Log:           os.Stderr,
		RestoreBundle: restoreFn,
		Backends:      map[string]BackendRegistration{backendName: reg},
	})
	runner.SetCompanionPromptSource(src)
	runner.Start(nil)
	t.Cleanup(runner.Close)

	st, err := runner.CreateLead(backendName, root, LeadOptions{
		CompanionRole:         companionRoleWork,
		CompanionSystemPrompt: src.BrainPromptHead(root),
	})
	if err != nil {
		t.Fatal(err)
	}
	return runner, b, st.ID
}

func readStartInstructions(t *testing.T, spec StartSpec) string {
	t.Helper()
	raw, err := os.ReadFile(spec.Instructions)
	if err != nil {
		t.Fatalf("read instructions %q: %v", spec.Instructions, err)
	}
	return string(raw)
}

func TestCompanionBrainPersonaRefreshAndRotateIdle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := &fakePromptSource{head: brainHead("Aria")}
	runner, b, id := newBrainRotateTestRunner(t, root, BackendClaude, src)

	// Start the Brain with one user turn and settle it idle.
	if _, err := runner.Send(id, "hello Aria"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "initial brain send", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "sess-1", Live: &wslive.Event{Kind: wslive.KindTurnStart}}
	p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "Hi from Aria"}}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "initial brain turn settled", func() bool {
		st, _ := runner.Get(id)
		return st.Status == StatusIdle
	})

	// Switch persona to Bea while Brain is idle.
	src.setHead(brainHead("Bea"))
	rotated, err := runner.RefreshAndRotateCompanionPrompt(id)
	if err != nil || !rotated {
		t.Fatalf("RefreshAndRotateCompanionPrompt(idle) = (%v, %v), want (true, nil)", rotated, err)
	}

	starts, _, procs := b.snapshot()
	if len(procs) != 2 {
		t.Fatalf("expected 2 processes after mechanical rotation, got %d", len(procs))
	}
	p1.mu.Lock()
	p1Closed := p1.closed
	p1Cmds := append([]wsinbox.Command(nil), p1.commands...)
	p1Sends := append([]string(nil), p1.sends...)
	p1.mu.Unlock()
	if !p1Closed {
		t.Fatal("old Brain process was not closed during mechanical rotation")
	}
	if len(p1Cmds) != 0 {
		t.Fatalf("mechanical rotation must not invoke native /compact, got commands: %+v", p1Cmds)
	}
	if len(p1Sends) != 1 {
		t.Fatalf("mechanical rotation must run 0 LLM summarization turns, got %d sends on old proc", len(p1Sends))
	}
	if starts[1].SessionID != "" {
		t.Fatalf("rotated Brain must start fresh session (empty SessionID), got %q", starts[1].SessionID)
	}
	instr2 := readStartInstructions(t, starts[1])
	if !strings.Contains(instr2, "You are Bea,") || strings.Contains(instr2, "You are Aria,") {
		t.Fatalf("rotated instructions.md did not switch to Bea:\n%s", instr2)
	}
	// resume == false: idle Brain must NOT autonomously emit a chat turn.
	p2 := procs[1]
	p2.mu.Lock()
	p2SendsBefore := len(p2.sends)
	p2.mu.Unlock()
	if p2SendsBefore != 0 {
		t.Fatalf("idle rotated Brain autonomously sent %d turns (want 0 with resume=false)", p2SendsBefore)
	}
	// Next user turn receives <ws-restore cause="compaction"> + <compaction-checkpoint>
	// with prior dialog and NO per-turn Companion voice reminder.
	if _, err := runner.Send(id, "next question"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "post-rotation turn sent", func() bool {
		p2.mu.Lock()
		defer p2.mu.Unlock()
		return len(p2.sends) == 1
	})
	p2.mu.Lock()
	nextPrompt := p2.sends[0]
	p2.mu.Unlock()
	for _, want := range []string{`<ws-restore cause="compaction">`, `<compaction-checkpoint role="lead">`, "hello Aria", "next question"} {
		if !strings.Contains(nextPrompt, want) {
			t.Fatalf("post-rotation turn missing %q:\n%s", want, nextPrompt)
		}
	}
	if strings.Contains(nextPrompt, "Companion voice") {
		t.Fatalf("post-rotation turn must not inject Companion voice reminder:\n%s", nextPrompt)
	}
}

func TestCompanionBrainPersonaRefreshAndRotateMidTurnAndCoalesce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := &fakePromptSource{head: brainHead("Aria")}
	runner, b, id := newBrainRotateTestRunner(t, root, BackendClaude, src)

	// Start a turn and leave it running.
	if _, err := runner.Send(id, "working on something"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "mid-turn send", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "sess-mid", Live: &wslive.Event{Kind: wslive.KindTurnStart}}
	waitWSCompact(t, "turn running", func() bool {
		st, _ := runner.Get(id)
		return st.Status == StatusRunning
	})

	// Rapidly switch persona 3 times while the turn is running.
	for _, name := range []string{"Bea", "Cleo", "Dina"} {
		src.setHead(brainHead(name))
		rotated, err := runner.RefreshAndRotateCompanionPrompt(id)
		if err != nil || !rotated {
			t.Fatalf("RefreshAndRotateCompanionPrompt(%s) = (%v, %v), want (true, nil)", name, rotated, err)
		}
	}

	// Emit a tool boundary mid-turn: escalateHardOverflow must NOT interrupt
	// the running turn for a queued persona promptRefresh.
	p1.events <- Event{ToolBoundary: true}
	time.Sleep(40 * time.Millisecond)

	_, _, procsMid := b.snapshot()
	if len(procsMid) != 1 {
		t.Fatalf("mid-turn persona switch rotated prematurely: procs=%d", len(procsMid))
	}

	// Now settle the turn: exactly ONE mechanical rotation runs at the idle
	// boundary, picking up the latest persona (Dina), with resume=false.
	p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done"}}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "single coalesced rotation at turn end", func() bool {
		_, _, procs := b.snapshot()
		return len(procs) == 2
	})

	starts, _, procs := b.snapshot()
	if len(procs) != 2 {
		t.Fatalf("expected exactly 2 processes after coalesced mid-turn switches, got %d", len(procs))
	}
	instr2 := readStartInstructions(t, starts[1])
	if !strings.Contains(instr2, "You are Dina,") || strings.Contains(instr2, "You are Aria,") || strings.Contains(instr2, "You are Bea,") {
		t.Fatalf("coalesced rotation did not load latest persona Dina:\n%s", instr2)
	}
	p2 := procs[1]
	p2.mu.Lock()
	p2Sends := len(p2.sends)
	p2.mu.Unlock()
	if p2Sends != 0 {
		t.Fatalf("mid-turn rotated Brain must not auto-resume (got %d sends)", p2Sends)
	}
}

func TestCompanionBrainPersonaRefreshWhileAsleepAndFingerprintNoOp(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := &fakePromptSource{head: brainHead("Aria")}
	runner, b, id := newBrainRotateTestRunner(t, root, BackendClaude, src)

	// 1. Asleep / not started yet (c.proc == nil): updates Record.CompanionSystemPrompt
	//    without error and without spawning a process.
	src.setHead(brainHead("Bea"))
	rotated, err := runner.RefreshAndRotateCompanionPrompt(id)
	if err != nil || rotated {
		t.Fatalf("RefreshAndRotateCompanionPrompt(asleep) = (%v, %v), want (false, nil)", rotated, err)
	}
	rec, ok := runner.CompanionRecord(id)
	if !ok || !strings.Contains(rec.CompanionSystemPrompt, "You are Bea,") {
		t.Fatalf("asleep refresh did not update persisted prompt: ok=%v prompt=%q", ok, rec.CompanionSystemPrompt)
	}
	if _, _, procs := b.snapshot(); len(procs) != 0 {
		t.Fatalf("asleep refresh must not spawn a process, got %d", len(procs))
	}

	// 2. Wake Brain, settle idle, then call RefreshAndRotateCompanionPrompt
	//    with the SAME persona head: fingerprint guard makes it a no-op.
	if _, err := runner.Send(id, "wake"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "wake send", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "sess-keep", Live: &wslive.Event{Kind: wslive.KindTurnStart}}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "wake settled", func() bool {
		st, _ := runner.Get(id)
		return st.Status == StatusIdle
	})

	rotated, err = runner.RefreshAndRotateCompanionPrompt(id)
	if err != nil || rotated {
		t.Fatalf("unchanged fingerprint must be no-op, got (%v, %v)", rotated, err)
	}
	if _, _, procs := b.snapshot(); len(procs) != 1 {
		t.Fatalf("unchanged fingerprint rotated Brain: procs=%d", len(procs))
	}
}

type fakeDurableBrainBackend struct {
	mu           sync.Mutex
	starts       []StartSpec
	instructions []string
	procs        []*fakeDurableBrainProc
}

func (b *fakeDurableBrainBackend) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	return b.Start(ctx, spec)
}

func (b *fakeDurableBrainBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	raw, _ := os.ReadFile(spec.Instructions)
	p := &fakeDurableBrainProc{events: make(chan Event, 32)}
	b.mu.Lock()
	b.starts = append(b.starts, spec)
	b.instructions = append(b.instructions, string(raw))
	b.procs = append(b.procs, p)
	b.mu.Unlock()
	return p, nil
}

type fakeDurableBrainProc struct {
	events       chan Event
	mu           sync.Mutex
	sends        []string
	lastTurnID   string
	compactCalls int
	closed       bool
}

func (p *fakeDurableBrainProc) Events() <-chan Event { return p.events }
func (p *fakeDurableBrainProc) Send(text string) error {
	p.mu.Lock()
	p.sends = append(p.sends, text)
	p.mu.Unlock()
	return nil
}
func (p *fakeDurableBrainProc) submitTurn(id, text string, _ []durableSteer, _ bool) error {
	p.mu.Lock()
	p.lastTurnID = id
	p.sends = append(p.sends, text)
	p.mu.Unlock()
	return nil
}
func (p *fakeDurableBrainProc) turnID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastTurnID
}
func (p *fakeDurableBrainProc) Interrupt() error      { return nil }
func (p *fakeDurableBrainProc) SetModel(string) error { return nil }
func (p *fakeDurableBrainProc) SetEffort(string) error {
	return nil
}
func (p *fakeDurableBrainProc) compactWithSummary(*wscompact.LeadDraft) error {
	p.mu.Lock()
	p.compactCalls++
	p.mu.Unlock()
	return nil
}
func (p *fakeDurableBrainProc) Close() error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.events)
	}
	p.mu.Unlock()
	return nil
}

func TestCompanionBrainPersonaRefreshWerkDurableBackend(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := &fakePromptSource{head: brainHead("Aria")}
	fb := &fakeDurableBrainBackend{}
	builtin := BuiltinBackendRegistrations()[BackendWerk]
	reg := BackendRegistration{
		Backend:          fb,
		ProcessKind:      ProcessDurable,
		Permission:       builtin.Permission,
		Lifecycle:        builtin.Lifecycle,
		Catalog:          builtin.Catalog,
		LeadProfile:      builtin.LeadProfile,
		PermissionModes:  builtin.PermissionModes,
		Profiles:         builtin.Profiles,
		PlaybookCommands: true,
	}
	runner := NewRunner(Options{
		Dir:      t.TempDir(),
		Config:   wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()},
		Keys:     &fakeKeys{},
		LeadKeys: &fakeLeadKeys{},
		DaemonMCP: func(string) (MCPCommand, error) {
			return MCPCommand{Env: map[string]string{}}, nil
		},
		Log:      os.Stderr,
		Backends: map[string]BackendRegistration{BackendWerk: reg},
	})
	runner.SetEndpoint("http://127.0.0.1:1")
	runner.SetCompanionPromptSource(src)
	runner.Start(nil)
	t.Cleanup(runner.Close)

	st, err := runner.CreateLead(BackendWerk, root, LeadOptions{
		CompanionRole:         companionRoleWork,
		CompanionSystemPrompt: src.BrainPromptHead(root),
		Model:                 "test-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Send(st.ID, "hello werk"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "werk initial turn", func() bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		if len(fb.procs) == 0 {
			return false
		}
		fb.procs[0].mu.Lock()
		defer fb.procs[0].mu.Unlock()
		return len(fb.procs[0].sends) == 1
	})
	fb.mu.Lock()
	p1 := fb.procs[0]
	wantSID := fb.starts[0].SessionID
	fb.mu.Unlock()
	if wantSID == "" {
		wantSID = "werk-sess-1"
	}
	p1.events <- Event{SessionID: wantSID, TurnID: p1.turnID(), Live: &wslive.Event{Kind: wslive.KindTurnStart}}
	p1.events <- Event{TurnID: p1.turnID(), TurnEnd: true}
	waitWSCompact(t, "werk idle", func() bool {
		s, _ := runner.Get(st.ID)
		return s.Status == StatusIdle
	})

	// Persona change on durable Werk restarts the loop on the same SessionID
	// with updated instructions.md, 0 LLM calls, and 0 compactWithSummary calls.
	src.setHead(brainHead("Bea"))
	rotated, err := runner.RefreshAndRotateCompanionPrompt(st.ID)
	if err != nil || !rotated {
		t.Fatalf("RefreshAndRotateCompanionPrompt(werk) = (%v, %v), want (true, nil)", rotated, err)
	}

	fb.mu.Lock()
	starts := append([]StartSpec(nil), fb.starts...)
	instrs := append([]string(nil), fb.instructions...)
	procs := append([]*fakeDurableBrainProc(nil), fb.procs...)
	fb.mu.Unlock()
	if len(procs) != 2 {
		t.Fatalf("expected 2 durable loop starts after persona refresh, got %d", len(procs))
	}
	if starts[1].SessionID != wantSID {
		t.Fatalf("werk durable restart must preserve SessionID %q, got %q", wantSID, starts[1].SessionID)
	}
	if !strings.Contains(instrs[1], "You are Bea,") || strings.Contains(instrs[1], "You are Aria,") {
		t.Fatalf("werk restarted instructions.md did not update to Bea:\n%s", instrs[1])
	}
	p1.mu.Lock()
	compactCalls := p1.compactCalls
	p1.mu.Unlock()
	if compactCalls != 0 {
		t.Fatalf("werk persona refresh must not invoke compactWithSummary (got %d)", compactCalls)
	}
	procs[1].mu.Lock()
	p2Sends := len(procs[1].sends)
	procs[1].mu.Unlock()
	if p2Sends != 0 {
		t.Fatalf("werk restarted idle Brain must not emit autonomous turn (got %d sends)", p2Sends)
	}
}
