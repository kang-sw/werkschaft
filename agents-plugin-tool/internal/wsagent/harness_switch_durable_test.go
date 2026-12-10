package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Capture the native ID at startLoop, before the actor can consume init events.
// The real Werk backend opens its journal at this same boundary.
type switchDurableBackend struct {
	mu     sync.Mutex
	starts []StartSpec
	procs  []*quotaProc
}

func (b *switchDurableBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return b.startLoop(ctx, spec)
}

func (b *switchDurableBackend) startLoop(_ context.Context, spec StartSpec) (Process, error) {
	p := newQuotaProc()
	b.mu.Lock()
	b.starts = append(b.starts, spec)
	b.procs = append(b.procs, p)
	b.mu.Unlock()
	return p, nil
}

func (b *switchDurableBackend) last(t *testing.T) (StartSpec, *quotaProc) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.starts) == 0 {
		t.Fatal("durable startLoop was not called")
	}
	return b.starts[len(b.starts)-1], b.procs[len(b.procs)-1]
}

func newDurableSwitchEnv(t *testing.T) (*switchTestEnv, *wsmeta.Store, *switchDurableBackend) {
	t.Helper()
	store, _ := openCutoverTestMeta(t, t.TempDir())
	backend := &switchDurableBackend{}
	env := newSwitchTestEnvWithStore(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendWerk]
		reg.Backend = backend
		regs[BackendWerk] = reg
	}, store)
	env.runner.SetEndpoint("http://127.0.0.1:1")
	return env, store, backend
}

func switchCommonRecord(t *testing.T, store *wsmeta.Store, id string) Record {
	t.Helper()
	row, ok, err := store.Record(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("common record: found=%v err=%v", ok, err)
	}
	var rec Record
	if err := json.Unmarshal(row.JSON, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func switchPrivateRecord(t *testing.T, store *wsmeta.Store, id string) (Record, bool) {
	t.Helper()
	rows, err := store.DurableAgentRecords(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ReplyID == id {
			var rec Record
			if err := json.Unmarshal(row.JSON, &rec); err != nil {
				t.Fatal(err)
			}
			return rec, true
		}
	}
	return Record{}, false
}

func restartSwitchRunner(t *testing.T, env *switchTestEnv, store *wsmeta.Store) {
	t.Helper()
	opts := env.runner.opts
	env.runner.Close()
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(opts)
	r.SetMeta(store, snap)
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	env.runner = r
}

func TestSwitchHarnessDurableAuthorityRoundTrip(t *testing.T) {
	env, store, backend := newDurableSwitchEnv(t)
	launches := 0
	reg := env.runner.opts.Backends[BackendWerk]
	reg.Backend = &switchDurableHookBackend{switchDurableBackend: backend, hook: func(spec StartSpec) error {
		// Use the real Werk journal reader at its native launch boundary.
		// Each switch into Werk must see an empty journal in this same directory.
		journal, items, err := werk.OpenStore(spec.Dir, spec.SessionID, nil)
		if err != nil {
			return err
		}
		defer journal.Close()
		if len(items) != 0 {
			return errors.New("switch replayed the retired Werk journal")
		}
		launches++
		return journal.Append(json.RawMessage(`{"role":"user","content":"first Werk context sentinel"}`))
	}}
	env.runner.opts.Backends[BackendWerk] = reg
	st := env.createLead(BackendClaude, LeadOptions{})
	c := env.runner.conv(st.ID)
	c.do(func() {
		if err := c.update(func(rec *Record) {
			rec.SessionID = "old-external"
			rec.OpenGen = 7
			rec.DurableClosedTurnID = "obsolete-turn"
			rec.DurableSteers = []durableSteer{{ID: "obsolete-steer"}}
			rec.DurableHeldReportID = "obsolete-report"
			rec.HeldTurn = &TurnResult{Message: "obsolete result"}
			rec.NativeDiscardedAt = "old-discard"
		}); err != nil {
			t.Error(err)
		}
	})
	before := c.record()
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendWerk}); err != nil {
		t.Fatal(err)
	}
	spec, _ := backend.last(t)
	private, ok := switchPrivateRecord(t, store, st.ID)
	if !ok || spec.SessionID == "" || private.SessionID != spec.SessionID || spec.SessionID == before.SessionID {
		t.Fatalf("staged native identity: start=%q private=%+v found=%v", spec.SessionID, private, ok)
	}
	if spec.closedTurnID != "" || spec.sessionSecret != before.WSKey || spec.Holder != nil {
		t.Fatal("durable startup inherited old context or holder")
	}
	if private.OpenGen != before.OpenGen || private.WSKey != before.WSKey || private.ReplyID != before.ReplyID {
		t.Fatal("switch changed stable conversation identity")
	}
	if private.DurableClosedTurnID != "" || private.DurableTurn != nil || len(private.DurableSteers) != 0 ||
		len(private.DurableInboxClaims) != 0 || private.DurableHeldReportID != "" || private.HeldTurn != nil || private.NativeDiscardedAt != "" {
		t.Fatalf("obsolete durable fields survived: %+v", private)
	}
	if private.PendingCompaction == nil {
		t.Fatal("durable target lost the checkpoint")
	}
	common := switchCommonRecord(t, store, st.ID)
	if !common.handedOff() || common.Backend != BackendWerk {
		t.Fatalf("common projection is runnable or stale: %+v", common)
	}

	restartSwitchRunner(t, env, store)
	c = env.runner.conv(st.ID)
	if c == nil || c.record().Backend != BackendWerk || c.record().SessionID != spec.SessionID {
		t.Fatal("restart did not restore the durable authority")
	}
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, ok := switchPrivateRecord(t, store, st.ID); ok {
		t.Fatal("external target left a stale durable authority")
	}
	common = switchCommonRecord(t, store, st.ID)
	if common.Backend != BackendCodex || common.handedOff() || common.SessionID != "" || common.OpenGen != before.OpenGen || common.WSKey != before.WSKey {
		t.Fatalf("external authority is invalid: %+v", common)
	}
	restartSwitchRunner(t, env, store)
	c = env.runner.conv(st.ID)
	if c == nil || c.record().Backend != BackendCodex {
		t.Fatal("restart revived the retired durable backend")
	}
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendWerk}); err != nil {
		t.Fatal(err)
	}
	second, proc := backend.last(t)
	if second.SessionID == spec.SessionID || second.SessionID == "" || launches != 2 {
		t.Fatal("round trip reused the previous Werk journal")
	}
	final := c.record()
	if final.OpenGen != before.OpenGen || final.WSKey != before.WSKey || final.ReplyID != before.ReplyID || second.Dir != spec.Dir {
		t.Fatal("round trip changed stable identity or journal directory")
	}
	// Prove the old journal still contains context; an empty second replay
	// must come from a fresh generation, not from deleting the old history.
	oldJournal, oldItems, err := werk.OpenStore(spec.Dir, spec.SessionID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := oldJournal.Close(); err != nil {
		t.Fatal(err)
	}
	if len(oldItems) != 1 {
		t.Fatalf("old journal fixture lost: %s", oldItems)
	}
	// No standalone Send is allowed during switch. The next user input enters
	// through durable admission and carries the persisted checkpoint.
	select {
	case sent := <-proc.sends:
		t.Fatalf("switch submitted a prompt before durable admission: %+v", sent)
	default:
	}
	if _, err := env.runner.Send(st.ID, "continue after durable handoff"); err != nil {
		t.Fatal(err)
	}
	sent := nextSwitchDurableSend(t, proc)
	if sent.TurnID == "" || !strings.Contains(sent.Text, "continue after durable handoff") || !strings.Contains(sent.Text, "<ws-restore") {
		t.Fatalf("durable handoff was not admitted with checkpoint: %+v", sent)
	}
}

func TestSwitchHarnessDurableStartFailureRevokesRetiredToken(t *testing.T) {
	env, store, _ := newDurableSwitchEnv(t)
	st := env.createLead(BackendClaude, LeadOptions{})
	env.sendAndSettle(st.ID, "source prompt", env.claude, "source-native")
	c := env.runner.conv(st.ID)
	before := c.record()
	if before.MCPToken == "" {
		t.Fatal("source did not receive an MCP token")
	}
	starts, _, _ := env.claude.snapshot()
	starts[len(starts)-1].MCPSession.Started(nil, 5001)
	_, void, ok := env.runner.ResolveMCPToken(before.MCPToken)
	if !ok {
		t.Fatal("source token is not live")
	}
	commonBefore := switchCommonRecord(t, store, st.ID)
	sourceMCP := env.runner.opts.WSMCP
	// Refuse before the target can attach MCP. Retirement itself must revoke
	// the source credential, independently of attachMCP's replacement logic.
	env.runner.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{}, errors.New("target environment unavailable") }
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendWerk}); err == nil {
		t.Fatal("expected target launch refusal")
	}
	if !isClosed(void) {
		t.Fatal("retired source MCP credential stayed live")
	}
	if _, _, ok := env.runner.ResolveMCPToken(before.MCPToken); ok {
		t.Fatal("rollback resurrected the retired credential")
	}
	after := c.record()
	if after.Backend != before.Backend || after.SessionID != before.SessionID || after.WSKey != before.WSKey || after.MCPToken != "" || after.HolderID != "" {
		t.Fatalf("rollback lost source identity or restored retired binding: %+v", after)
	}
	if _, ok := switchPrivateRecord(t, store, st.ID); ok {
		t.Fatal("failed start published a durable authority")
	}
	if got := switchCommonRecord(t, store, st.ID); !reflect.DeepEqual(switchAuthorityWithoutProcess(got), switchAuthorityWithoutProcess(commonBefore)) {
		t.Fatal("failed start changed the persisted authority")
	}
	assertSwitchProcessless(t, c)
	env.runner.opts.WSMCP = sourceMCP
	env.sendAndSettle(st.ID, "lazy recovery after refused Werk launch", env.claude, before.SessionID)
	resumed, _, _ := env.claude.snapshot()
	if len(resumed) != len(starts)+1 || resumed[len(resumed)-1].SessionID != before.SessionID {
		t.Fatal("failed launch did not lazily recover the source")
	}
}

func TestSwitchHarnessDurableReplacementTokenLifecycle(t *testing.T) {
	for _, sourceWerk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_source=%v", sourceWerk), func(t *testing.T) {
			env, _, durable := newDurableSwitchEnv(t)
			id, c, target := durableSwitchSource(t, env, sourceWerk)
			sourceToken := c.record().MCPToken
			if sourceWerk {
				spec, _ := durable.last(t)
				sourceToken = spec.MCPSession.Token
			}
			if sourceToken == "" {
				t.Fatal("source MCP token is empty")
			}
			_, sourceVoid, ok := env.runner.ResolveMCPToken(sourceToken)
			if !ok {
				t.Fatal("source MCP token is not live")
			}

			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
				t.Fatal(err)
			}
			var targetToken string
			if target == BackendWerk {
				spec, _ := durable.last(t)
				targetToken = spec.MCPSession.Token
			} else {
				starts, _, _ := env.codex.snapshot()
				spec := starts[len(starts)-1]
				spec.MCPSession.Started(nil, 5002)
				targetToken = spec.MCPSession.Token
			}
			if targetToken == "" {
				t.Fatal("replacement MCP token is empty")
			}
			if _, _, ok := env.runner.ResolveMCPToken(targetToken); !ok {
				t.Fatal("replacement MCP token is not live")
			}
			if !isClosed(sourceVoid) {
				t.Fatal("retired source MCP token stayed live")
			}
			if _, _, ok := env.runner.ResolveMCPToken(sourceToken); ok {
				t.Fatal("retired source MCP token still resolves")
			}
		})
	}
}

func TestSwitchHarnessDurablePostTransferRecordUpdate(t *testing.T) {
	for _, targetWerk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_target=%v", targetWerk), func(t *testing.T) {
			env, store, _ := newDurableSwitchEnv(t)
			id, _, target := durableSwitchSource(t, env, !targetWerk)
			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
				t.Fatal(err)
			}
			commonBefore := switchCommonRecord(t, store, id)
			const label = "post-transfer durable update"
			c := env.runner.conv(id)
			if err := c.update(func(rec *Record) { rec.Label = label }); err != nil {
				t.Fatal(err)
			}
			common := switchCommonRecord(t, store, id)
			private, present := switchPrivateRecord(t, store, id)
			if targetWerk {
				if !present || private.Label != label {
					t.Fatalf("Werk private record did not receive update: present=%v record=%+v", present, private)
				}
				if !reflect.DeepEqual(common, commonBefore) {
					t.Fatal("Werk update changed the handed-off common projection")
				}
			} else {
				if present || common.Label != label {
					t.Fatalf("external common record did not receive update: present=%v record=%+v", present, common)
				}
			}

			restartSwitchRunner(t, env, store)
			got := env.runner.conv(id).record()
			if got.Backend != target || got.Label != label {
				t.Fatalf("post-transfer update did not survive restart: %+v", got)
			}
		})
	}
}

func TestSupportChoicesDurableHarnessSwitchWithMeta(t *testing.T) {
	env, _, _ := newDurableSwitchEnv(t)
	support := NewSupport(SupportOptions{Runner: env.runner, Dir: env.dir, Config: env.runner.opts.Config})
	for _, h := range support.Choices(context.Background()).Harnesses {
		if h.Harness == BackendWerk {
			if !h.HarnessSwitch {
				t.Fatal("metadata-bound Werk omitted harness_switch")
			}
			return
		}
	}
	t.Fatal("Werk is absent")
}

func TestSwitchMiniBackendDurableAuthority(t *testing.T) {
	env, store, _ := newDurableSwitchEnv(t)
	owner := env.createLead(BackendClaude, LeadOptions{})
	mini := env.createLead(BackendClaude, LeadOptions{CompanionRole: CompanionRoleMiniAssistant, MiniOwnerReplyID: owner.ID, CompanionSystemPrompt: miniSystemPrompt(owner.ID)})
	before := env.runner.conv(mini.ID).record()
	for _, backend := range []string{BackendWerk, BackendCodex} {
		if _, err := env.runner.SwitchMiniBackend(context.Background(), mini.ID, HarnessSwitchSpec{Backend: backend}); err != nil {
			t.Fatal(err)
		}
		after := env.runner.conv(mini.ID).record()
		_, private := switchPrivateRecord(t, store, mini.ID)
		common := switchCommonRecord(t, store, mini.ID)
		if private != (backend == BackendWerk) || common.handedOff() != private || common.Backend != backend {
			t.Fatalf("mini switched with inconsistent authority: backend=%s private=%v common=%+v", backend, private, common)
		}
		if after.WSKey != before.WSKey || after.OpenGen != before.OpenGen || after.MiniOwnerReplyID != before.MiniOwnerReplyID {
			t.Fatal("mini switch lost stable identity")
		}
	}
}

func TestSwitchHarnessLiveDurableRetirement(t *testing.T) {
	env, store, backend := newDurableSwitchEnv(t)
	st := env.createLead(BackendClaude, LeadOptions{})
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendWerk}); err != nil {
		t.Fatal(err)
	}
	spec, proc := backend.last(t)
	_, void, ok := env.runner.ResolveMCPToken(spec.MCPSession.Token)
	if !ok {
		t.Fatal("durable source token is not live")
	}
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatal(err)
	}
	proc.mu.Lock()
	closed := proc.closed
	proc.mu.Unlock()
	if !closed || !isClosed(void) {
		t.Fatal("durable retirement left the loop or token live")
	}
	if _, exists := switchPrivateRecord(t, store, st.ID); exists {
		t.Fatal("durable authority survived live loop retirement")
	}
}
