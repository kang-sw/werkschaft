package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Hooks run at the native launch boundary, inside the switch's admission.
// They let tests stop exactly where Full Quit must drain, or arm a WAL fault
// only after source retirement and before the authority transfer.
type switchDurableHookBackend struct {
	*switchDurableBackend
	switchProviderFixture
	hook func(StartSpec) error
}

func (b *switchDurableHookBackend) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	if b.hook != nil {
		if err := b.hook(spec); err != nil {
			return nil, err
		}
	}
	return b.switchDurableBackend.startLoop(ctx, spec)
}
func (b *switchDurableHookBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return b.startLoop(ctx, spec)
}

type switchExternalHookBackend struct {
	*switchTestBackend
	switchProviderFixture
	hook func(StartSpec) error
}

func (b *switchExternalHookBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if b.hook != nil {
		if err := b.hook(spec); err != nil {
			return nil, err
		}
	}
	return b.switchTestBackend.Start(ctx, spec)
}

// Match the full provider-admission contract, including model choices.
type switchProviderFixture struct{}

func (switchProviderFixture) Executable() string { return "" }
func (switchProviderFixture) Choices(context.Context) ([]ModelChoice, []string, error) {
	return nil, nil, nil
}
func (switchProviderFixture) leadProviders() ([]string, string)      { return []string{"ok-prov"}, "" }
func (switchProviderFixture) leadCredentialGap() string              { return "" }
func (switchProviderFixture) admitLeadProvider(string, string) error { return nil }

var _ leadProviderAdmitter = (*switchDurableHookBackend)(nil)
var _ leadProviderAdmitter = (*switchExternalHookBackend)(nil)

func newDurableSwitchFaultEnv(t *testing.T, opts wsmeta.Options) (*switchTestEnv, *wsmeta.Store, *switchDurableBackend) {
	t.Helper()
	store, err := wsmeta.Open(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
		Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
	}); err != nil {
		t.Fatal(err)
	}
	backend := &switchDurableBackend{}
	env := newSwitchTestEnvWithStore(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendWerk]
		reg.Backend = backend
		regs[BackendWerk] = reg
	}, store)
	env.runner.SetEndpoint("http://127.0.0.1:1")
	return env, store, backend
}

func durableSwitchSource(t *testing.T, env *switchTestEnv, werk bool) (string, *conv, string) {
	t.Helper()
	st := env.createLead(BackendClaude, LeadOptions{})
	target := BackendWerk
	if werk {
		if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendWerk}); err != nil {
			t.Fatal(err)
		}
		target = BackendCodex
	} else {
		env.sendAndSettle(st.ID, "source context", env.claude, "source-native")
		starts, _, _ := env.claude.snapshot()
		starts[len(starts)-1].MCPSession.Started(nil, 5001)
	}
	return st.ID, env.runner.conv(st.ID), target
}

// Retiring a process clears its binding on disk. Every other source field,
// including journal, settings, checkpoint and stable identity, must survive.
func switchAuthorityWithoutProcess(rec Record) Record {
	rec.forgetMCP()
	rec.HolderID, rec.HostPID, rec.HolderSeq = "", 0, 0
	rec.ExecCutoverHolder, rec.NativeReadsRemovedHolder = "", ""
	return rec
}

func assertSwitchProcessless(t *testing.T, c *conv) {
	t.Helper()
	var live bool
	c.do(func() { live = c.proc != nil })
	if live {
		t.Fatal("rollback retained a target process")
	}
}
func assertSwitchProcClosed(t *testing.T, p Process) {
	t.Helper()
	closed := false
	switch p := p.(type) {
	case *quotaProc:
		p.mu.Lock()
		closed = p.closed
		p.mu.Unlock()
	case *wsCompactProc:
		p.mu.Lock()
		closed = p.closed
		p.mu.Unlock()
	default:
		t.Fatalf("unexpected fixture process %T", p)
	}
	if !closed {
		t.Fatal("retired process is still live")
	}
}
func nextSwitchDurableSend(t *testing.T, p *quotaProc) quotaSendRecord {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case sent := <-p.sends:
		return sent
	case <-timer.C:
		t.Fatal("durable turn was not admitted")
		return quotaSendRecord{}
	}
}

func TestSwitchHarnessDurableRollbackMatrix(t *testing.T) {
	for _, werk := range []bool{false, true} {
		for _, failure := range []string{"start", "audit", "transfer"} {
			// Werk has no auditCheckpointCommitter. Its success path must
			// skip the optional checkpoint; external targets can fail it.
			if failure == "audit" && !werk {
				continue
			}
			// Extend the existing external -> Werk start-failure test.
			if failure == "start" && !werk {
				continue
			}
			t.Run(fmt.Sprintf("werk_source=%v/%s", werk, failure), func(t *testing.T) {
				var armed atomic.Bool
				var faults atomic.Int32
				injected := errors.New("injected switch transfer before-commit")
				env, store, durable := newDurableSwitchFaultEnv(t, wsmeta.Options{Fault: func(stage string) error {
					if stage == "before-commit" && armed.Load() {
						faults.Add(1)
						return injected
					}
					return nil
				}})
				id, c, target := durableSwitchSource(t, env, werk)
				before := c.record()
				var sourceProc Process
				c.do(func() { sourceProc = c.proc })
				commonBefore := switchCommonRecord(t, store, id)
				privateBefore, privateWas := switchPrivateRecord(t, store, id)
				sourceToken := before.MCPToken
				if werk {
					sourceSpec, _ := durable.last(t)
					sourceToken = sourceSpec.MCPSession.Token
				}
				_, oldVoid, ok := env.runner.ResolveMCPToken(sourceToken)
				if !ok {
					t.Fatal("source token is not live")
				}
				var targetToken string
				hook := func(spec StartSpec) error {
					targetToken = spec.MCPSession.Token
					if failure == "start" {
						return errors.New("target launch refused")
					}
					if failure == "transfer" {
						armed.Store(true)
					}
					return nil
				}
				if werk {
					reg := env.runner.opts.Backends[target]
					reg.Backend = &switchExternalHookBackend{switchTestBackend: env.codex, hook: hook}
					env.runner.opts.Backends[target] = reg
					if failure == "audit" {
						env.codex.mu.Lock()
						env.codex.failAuditErr = errors.New("audit checkpoint refused")
						env.codex.mu.Unlock()
					}
				} else {
					reg := env.runner.opts.Backends[target]
					reg.Backend = &switchDurableHookBackend{switchDurableBackend: durable, hook: hook}
					env.runner.opts.Backends[target] = reg
				}
				err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target})
				armed.Store(false)
				if err == nil {
					t.Fatal("injected switch failure succeeded")
				}
				if failure == "transfer" && (!errors.Is(err, injected) || faults.Load() == 0) {
					t.Fatalf("did not reach transfer commit fault: %v (%d faults)", err, faults.Load())
				}
				if !isClosed(oldVoid) {
					t.Fatal("retired source token was not revoked")
				}
				for _, token := range []string{sourceToken, targetToken} {
					if _, _, ok := env.runner.ResolveMCPToken(token); ok {
						t.Fatal("retired MCP token resolves after rollback")
					}
				}
				assertSwitchProcessless(t, c)
				assertSwitchProcClosed(t, sourceProc)
				after := c.record()
				if after.Backend != before.Backend || after.SessionID != before.SessionID || after.WSKey != before.WSKey || after.MCPToken != "" {
					t.Fatalf("source identity was not restored: %+v", after)
				}
				common := switchCommonRecord(t, store, id)
				private, present := switchPrivateRecord(t, store, id)
				if present != privateWas {
					t.Fatalf("private authority presence changed: %v -> %v", privateWas, present)
				}
				if werk {
					if !reflect.DeepEqual(switchAuthorityWithoutProcess(private), switchAuthorityWithoutProcess(privateBefore)) {
						t.Fatalf("private source authority changed\nbefore=%+v\nafter=%+v", privateBefore, private)
					}
					if !reflect.DeepEqual(common, commonBefore) {
						t.Fatal("failed target changed common projection")
					}
				} else if !reflect.DeepEqual(switchAuthorityWithoutProcess(common), switchAuthorityWithoutProcess(commonBefore)) {
					t.Fatalf("common source authority changed\nbefore=%+v\nafter=%+v", commonBefore, common)
				}
				if failure != "start" {
					if werk {
						assertSwitchProcClosed(t, env.codex.latest())
					} else {
						_, p := durable.last(t)
						assertSwitchProcClosed(t, p)
					}
				}
				// A new user turn lazily starts the original source, with its native ID.
				if werk {
					durable.mu.Lock()
					beforeStarts := len(durable.starts)
					durable.mu.Unlock()
					if _, err := env.runner.Send(id, "recover source"); err != nil {
						t.Fatal(err)
					}
					wstestutil.Wait(t, "lazy durable source launch", func() (bool, string) {
						durable.mu.Lock()
						defer durable.mu.Unlock()
						return len(durable.starts) > beforeStarts, fmt.Sprintf("starts=%d before=%d", len(durable.starts), beforeStarts)
					})
					spec, p := durable.last(t)
					sent := nextSwitchDurableSend(t, p)
					if spec.SessionID != before.SessionID || sent.TurnID == "" {
						t.Fatal("source journal was not resumed through durable admission")
					}
					p.events <- Event{TurnID: sent.TurnID, TurnEnd: true}
					wstestutil.Wait(t, "recovered source idle", func() (bool, string) {
						rec := c.record()
						return rec.DurableTurn == nil, fmt.Sprintf("turn=%+v", rec.DurableTurn)
					})
				} else {
					env.sendAndSettle(id, "recover source", env.claude, before.SessionID)
				}
				if failure == "transfer" {
					// Remove the faulting hook; retry must transfer authority successfully.
					if werk {
						reg := env.runner.opts.Backends[target]
						reg.Backend = env.codex
						env.runner.opts.Backends[target] = reg
					} else {
						reg := env.runner.opts.Backends[target]
						reg.Backend = durable
						env.runner.opts.Backends[target] = reg
					}
					if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
						t.Fatalf("retry: %v", err)
					}
					_, private := switchPrivateRecord(t, store, id)
					if private == werk || switchCommonRecord(t, store, id).Backend != target {
						t.Fatal("retry did not transfer authority")
					}
				}
			})
		}
	}
}

func TestSwitchHarnessDurableFenceFirst(t *testing.T) {
	for _, werk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_source=%v", werk), func(t *testing.T) {
			env, store, durable := newDurableSwitchEnv(t)
			id, c, target := durableSwitchSource(t, env, werk)
			before := c.record()
			common := switchCommonRecord(t, store, id)
			private, present := switchPrivateRecord(t, store, id)
			var proc Process
			c.do(func() { proc = c.proc })
			starts := 0
			durable.mu.Lock()
			starts = len(durable.starts)
			durable.mu.Unlock()
			resume := env.runner.FenceDurableStarts()
			defer resume()
			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); !errors.Is(err, errDurableStopping) {
				t.Fatalf("fenced switch: %v", err)
			}
			c.do(func() {
				if c.proc != proc {
					t.Error("fence retired the source process")
				}
			})
			if !reflect.DeepEqual(c.record(), before) || !reflect.DeepEqual(switchCommonRecord(t, store, id), common) {
				t.Fatal("fence changed source record")
			}
			got, exists := switchPrivateRecord(t, store, id)
			if exists != present || !reflect.DeepEqual(got, private) {
				t.Fatal("fence committed a private target row")
			}
			durable.mu.Lock()
			afterStarts := len(durable.starts)
			durable.mu.Unlock()
			if starts != afterStarts {
				t.Fatal("fence launched a durable target")
			}
		})
	}
}

func TestSwitchHarnessDurableRollbackPersistsDeferredRecordUpdate(t *testing.T) {
	for _, sourceWerk := range []bool{true, false} {
		t.Run(fmt.Sprintf("werk_source=%v", sourceWerk), func(t *testing.T) {
			env, store, durable := newDurableSwitchEnv(t)
			id, c, target := durableSwitchSource(t, env, sourceWerk)
			c.flushRecord()
			before := c.record()
			commonBefore := switchCommonRecord(t, store, id)
			const label = "rollback deferred update"
			hook := func(StartSpec) error {
				if err := c.update(func(rec *Record) { rec.Label = label }); err != nil {
					return err
				}
				return errors.New("target launch refused after deferred update")
			}
			reg := env.runner.opts.Backends[target]
			if sourceWerk {
				reg.Backend = &switchExternalHookBackend{switchTestBackend: env.codex, hook: hook}
			} else {
				reg.Backend = &switchDurableHookBackend{switchDurableBackend: durable, hook: hook}
			}
			env.runner.opts.Backends[target] = reg

			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err == nil {
				t.Fatal("deferred-update target failure unexpectedly succeeded")
			}
			after := c.record()
			if after.Backend != before.Backend || after.Label != label {
				t.Fatalf("rollback lost source backend or deferred update: %+v", after)
			}
			common := switchCommonRecord(t, store, id)
			private, present := switchPrivateRecord(t, store, id)
			if present != sourceWerk {
				t.Fatalf("rollback left target-kind authority row: sourceWerk=%v present=%v", sourceWerk, present)
			}
			if sourceWerk {
				if private.Backend != BackendWerk || private.Label != label {
					t.Fatalf("Werk source row missed deferred update: %+v", private)
				}
				if !reflect.DeepEqual(common, commonBefore) {
					t.Fatal("rollback changed the handed-off common projection")
				}
			} else if common.Backend != before.Backend || common.Label != label {
				t.Fatalf("external source row missed deferred update: %+v", common)
			}

			restartSwitchRunner(t, env, store)
			got := env.runner.conv(id).record()
			if got.Backend != before.Backend || got.Label != label {
				t.Fatalf("rollback update did not survive restart: %+v", got)
			}
		})
	}
}

func TestSwitchHarnessDurableFenceDrainsSwitch(t *testing.T) {
	for _, werk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_source=%v", werk), func(t *testing.T) {
			env, store, durable := newDurableSwitchEnv(t)
			id, c, target := durableSwitchSource(t, env, werk)
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			hook := func(StartSpec) error { close(entered); <-release; return nil }
			reg := env.runner.opts.Backends[target]
			if werk {
				reg.Backend = &switchExternalHookBackend{switchTestBackend: env.codex, hook: hook}
			} else {
				reg.Backend = &switchDurableHookBackend{switchDurableBackend: durable, hook: hook}
			}
			env.runner.opts.Backends[target] = reg
			switched, fenced := make(chan struct{}), make(chan struct{})
			var switchErr error
			var resume func()
			// Cleanup always releases the backend before joining either goroutine.
			t.Cleanup(func() {
				unblock()
				wstestutil.WaitSignal(t, "switch cleanup", switched)
				wstestutil.WaitSignal(t, "fence cleanup", fenced)
				if resume != nil {
					resume()
				}
			})
			go func() {
				switchErr = env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target})
				close(switched)
			}()
			wstestutil.WaitSignal(t, "target launch admitted", entered)
			go func() { resume = env.runner.FenceDurableStarts(); close(fenced) }()
			wstestutil.Wait(t, "fence entered while switch owns admission", func() (bool, string) { v := env.runner.durableStopping.Load(); return v, fmt.Sprintf("stopping=%v", v) })
			// The backend is known blocked inside the admitted window and the fence
			// has set stopping. It cannot drain before that read admission releases.
			select {
			case <-fenced:
				t.Fatal("Full Quit drained a live switch")
			default:
			}
			unblock()
			wstestutil.WaitSignal(t, "switch completes without nested admission deadlock", switched)
			wstestutil.WaitSignal(t, "Full Quit drains completed transfer", fenced)
			if switchErr != nil {
				t.Fatal(switchErr)
			}
			if c.record().Backend != target {
				t.Fatal("switch did not finish")
			}
			private, present := switchPrivateRecord(t, store, id)
			if present == werk || (present && private.Backend != BackendWerk) {
				t.Fatal("fence drained inconsistent authority")
			}
			after := c.record()
			reverse := BackendWerk
			if !werk {
				reverse = BackendCodex
			}
			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: reverse}); !errors.Is(err, errDurableStopping) {
				t.Fatalf("switch after fence: %v", err)
			}
			if !reflect.DeepEqual(after, c.record()) {
				t.Fatal("post-drain switch changed source")
			}
		})
	}
}

func TestSwitchHarnessDurableOlderReaderUpdates(t *testing.T) {
	for _, werk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_target=%v", werk), func(t *testing.T) {
			env, store, _ := newDurableSwitchEnv(t)
			id, _, target := durableSwitchSource(t, env, !werk)
			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
				t.Fatal(err)
			}
			restartSwitchRunner(t, env, store)
			c := env.runner.conv(id)
			if c == nil || c.record().Backend != target {
				t.Fatal("restart selected stale authority")
			}
			rec := c.record()
			env.runner.Close()
			// These are the unchanged 0.55.5 writer paths: common member patch for
			// external sessions; private whole record upsert for Werk.
			if werk {
				projection := switchCommonRecord(t, store, id)
				if !projection.handedOff() {
					t.Fatal("common projection is runnable")
				}
				rec.Model = "older-durable-model"
				raw, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: id, Backend: BackendWerk, JSON: raw}); err != nil {
					t.Fatal(err)
				}
				// Give the projection an observably stale value to prove private precedence.
				if err := store.PatchRecord(context.Background(), id, map[string]json.RawMessage{"model": json.RawMessage(`"stale-projection-model"`)}); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, present := switchPrivateRecord(t, store, id); present {
					t.Fatal("old Werk row survived restart")
				}
				if err := store.PatchRecord(context.Background(), id, map[string]json.RawMessage{"model": json.RawMessage(`"older-external-model"`)}); err != nil {
					t.Fatal(err)
				}
			}
			restartSwitchRunner(t, env, store)
			got := env.runner.conv(id).record()
			want := "older-external-model"
			if werk {
				want = "older-durable-model"
			}
			if got.Backend != target || got.Model != want || got.WSKey != rec.WSKey || got.SessionID != rec.SessionID {
				t.Fatalf("old writer state lost: %+v", got)
			}
			if _, present := switchPrivateRecord(t, store, id); present != werk {
				t.Fatal("reopen recreated wrong authority")
			}
		})
	}
}

func TestSwitchHarnessDurableProcessless(t *testing.T) {
	for _, werk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_source=%v", werk), func(t *testing.T) {
			env, store, _ := newDurableSwitchEnv(t)
			id, _, target := durableSwitchSource(t, env, werk)
			restartSwitchRunner(t, env, store)
			c := env.runner.conv(id)
			assertSwitchProcessless(t, c)
			before := c.record()
			if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
				t.Fatal(err)
			}
			after := c.record()
			if after.Backend != target || after.WSKey != before.WSKey || after.ReplyID != before.ReplyID || after.OpenGen != before.OpenGen {
				t.Fatalf("processless handoff lost identity: %+v", after)
			}
			_, present := switchPrivateRecord(t, store, id)
			if present == werk {
				t.Fatal("processless handoff selected wrong authority")
			}
		})
	}
}

func TestSwitchHarnessDurableParityGuards(t *testing.T) {
	for _, werk := range []bool{false, true} {
		for _, guard := range []string{"durable_turn", "quota_continuation", "worker", "permission", "no_meta"} {
			t.Run(fmt.Sprintf("werk_source=%v/%s", werk, guard), func(t *testing.T) {
				env, store, _ := newDurableSwitchEnv(t)
				id, c, target := durableSwitchSource(t, env, werk)
				want := ErrConversationBusy
				switch guard {
				case "durable_turn":
					c.do(func() { c.update(func(rec *Record) { rec.DurableTurn = &durableTurnInput{ID: "active-turn"} }) })
				case "quota_continuation":
					c.do(func() {
						c.update(func(rec *Record) { rec.QuotaContinuation = &QuotaContinuation{Status: QuotaContinuationInFlight} })
					})
				case "worker":
					c.do(func() { c.update(func(rec *Record) { rec.Lead = false }) })
					want = ErrHarnessUnsupported
				case "permission":
					if err := env.runner.writePermissionSelection(id, c.dir, PermissionFull); err != nil {
						t.Fatal(err)
					}
					reg := env.runner.opts.Backends[target]
					reg.PermissionLevels = []PermissionLevel{PermissionReadOnly}
					env.runner.opts.Backends[target] = reg
				case "no_meta":
					env.runner.meta = nil
					defer func() { env.runner.meta = store }()
					want = ErrHarnessUnsupported
				}
				before := c.record()
				var proc Process
				c.do(func() { proc = c.proc })
				err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target})
				if guard == "permission" {
					if err == nil || !strings.Contains(err.Error(), "permission_level") {
						t.Fatalf("permission refused too late: %v", err)
					}
				} else if !errors.Is(err, want) {
					t.Fatalf("guard: %v, want %v", err, want)
				}
				c.do(func() {
					if c.proc != proc {
						t.Error("guard retired source")
					}
				})
				if !reflect.DeepEqual(before, c.record()) {
					t.Fatal("guard changed source record")
				}
				// Clear artificial busy fields before teardown can try recovering them.
				c.do(func() { c.mu.Lock(); c.rec.DurableTurn = nil; c.rec.QuotaContinuation = nil; c.mu.Unlock() })
			})
		}
	}
}

type switchRetireCheckProc struct {
	Process
	beforeClose func()
}

func (p *switchRetireCheckProc) Close() error {
	p.beforeClose()
	return p.Process.Close()
}

func TestSwitchHarnessDurableInboxClaims(t *testing.T) {
	env, _, _ := newDurableSwitchEnv(t)
	id, c, target := durableSwitchSource(t, env, true)
	var claims []wsinbox.Record
	c.do(func() {
		for _, text := range []string{"committed input", "orphan input"} {
			if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{text}}, env.now); err != nil {
				t.Error(err)
				return
			}
		}
		held, err := wsinbox.Held(c.inbox)
		if err != nil {
			t.Error(err)
			return
		}
		claims, err = wsinbox.ClaimInputs(c.inbox, held)
		if err != nil {
			t.Error(err)
			return
		}
		if len(claims) != 2 {
			t.Errorf("claims=%d", len(claims))
			return
		}
		if err := c.commitDurableRecord(func(rec *Record) { rec.DurableInboxClaims = []string{claims[0].Name} }, nil); err != nil {
			t.Error(err)
		}
		c.inboxClaimsAcked = false
		c.checkedOrphanClaims = true // Previously scanned while source was durable.
	})
	if len(claims) != 2 {
		t.FailNow()
	}
	c.do(func() {
		c.proc = &switchRetireCheckProc{Process: c.proc, beforeClose: func() {
			names, err := wsinbox.ClaimNames(c.inbox)
			if err != nil || len(names) != 1 || names[0] != claims[1].Name {
				t.Errorf("committed input not acknowledged before source retirement: names=%v err=%v", names, err)
			}
		}}
	})
	reg := env.runner.opts.Backends[target]
	reg.Backend = &switchExternalHookBackend{switchTestBackend: env.codex, hook: func(StartSpec) error {
		names, err := wsinbox.ClaimNames(c.inbox)
		if err != nil {
			return err
		}
		if len(names) != 1 || names[0] != claims[1].Name {
			return fmt.Errorf("committed claim not acknowledged before target launch: %v", names)
		}
		return nil
	}}
	env.runner.opts.Backends[target] = reg
	if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
		t.Fatal(err)
	}
	c.do(func() { c.kick() })
	wstestutil.Wait(t, "external orphan claim delivered", func() (bool, string) {
		sends, _ := env.codex.latest().sent()
		return len(sends) == 1 && strings.Contains(sends[0], claims[1].Entry.Text()), fmt.Sprintf("sends=%q", sends)
	})
	sends, _ := env.codex.latest().sent()
	if strings.Contains(sends[0], claims[0].Entry.Text()) {
		t.Fatal("already committed claim replayed")
	}
	wstestutil.Wait(t, "claims reach drained history", func() (bool, string) {
		names, err := wsinbox.ClaimNames(c.inbox)
		return err == nil && len(names) == 0, fmt.Sprintf("claims=%v err=%v", names, err)
	})
}

func TestSwitchHarnessDurablePruneBothRows(t *testing.T) {
	env, store, _ := newDurableSwitchEnv(t)
	st := env.createLead(BackendClaude, LeadOptions{})
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendWerk}); err != nil {
		t.Fatal(err)
	}
	if _, present := switchPrivateRecord(t, store, st.ID); !present {
		t.Fatal("missing private fixture")
	}
	_ = switchCommonRecord(t, store, st.ID)
	if _, err := env.runner.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "closed session can be pruned", func() (bool, string) {
		ok := env.runner.CanForgetClosed(st.ID)
		return ok, fmt.Sprintf("can forget=%v", ok)
	})
	if !env.runner.ForgetClosed(st.ID) {
		t.Fatal("normal prune refused closed switched session")
	}
	if _, present := switchPrivateRecord(t, store, st.ID); present {
		t.Fatal("prune retained private authority")
	}
	if _, present, err := store.Record(context.Background(), st.ID); err != nil || present {
		t.Fatalf("prune retained common projection: present=%v err=%v", present, err)
	}
}

func TestSwitchHarnessDurableTargetSettings(t *testing.T) {
	for _, werk := range []bool{false, true} {
		for _, override := range []bool{false, true} {
			t.Run(fmt.Sprintf("werk_target=%v/override=%v", werk, override), func(t *testing.T) {
				env, store, durable := newDurableSwitchEnv(t)
				id, c, target := durableSwitchSource(t, env, !werk)
				c.do(func() {
					if err := c.update(func(rec *Record) { rec.Model = "source-model"; rec.Effort = "high"; rec.Provider = "source-provider" }); err != nil {
						t.Error(err)
					}
				})
				var launched StartSpec
				hook := func(spec StartSpec) error { launched = spec; return nil }
				reg := env.runner.opts.Backends[target]
				if werk {
					reg.Backend = &switchDurableHookBackend{switchDurableBackend: durable, hook: hook}
				} else {
					reg.Backend = &switchExternalHookBackend{switchTestBackend: env.codex, hook: hook}
				}
				env.runner.opts.Backends[target] = reg
				profile, err := env.runner.resolve(LeadProfileFor(target, env.runner.opts.Backends), env.root)
				if err != nil {
					t.Fatal(err)
				}
				spec := HarnessSwitchSpec{Backend: target}
				model, effort, provider := profile.Definition.Model, profile.Definition.Effort, profile.Definition.Provider
				if override {
					spec.Model, spec.Effort, spec.Provider = "target-model", "low", "ok-prov"
					model, effort, provider = spec.Model, spec.Effort, spec.Provider
				}
				if err := env.runner.SwitchHarness(context.Background(), id, spec); err != nil {
					t.Fatal(err)
				}
				rec := switchCommonRecord(t, store, id)
				if werk {
					var present bool
					rec, present = switchPrivateRecord(t, store, id)
					if !present {
						t.Fatal("missing private record")
					}
				}
				if launched.Model != model || launched.Effort != effort || launched.Provider != provider {
					t.Fatalf("target launch settings=(%q,%q,%q), want (%q,%q,%q)", launched.Model, launched.Effort, launched.Provider, model, effort, provider)
				}
				if rec.Model != model || rec.Effort != effort || rec.Provider != provider {
					t.Fatalf("target record settings: %+v", rec)
				}
			})
		}
	}
}

func TestSwitchHarnessDurableInvalidatesColdApprovalParent(t *testing.T) {
	for _, sourceWerk := range []bool{false, true} {
		t.Run(fmt.Sprintf("werk_source=%v", sourceWerk), func(t *testing.T) {
			env, _, _ := newDurableSwitchEnv(t)
			id, c, target := durableSwitchSource(t, env, sourceWerk)
			r := env.runner
			before := c.record()
			staleProfile := &Profile{Backend: before.Backend}
			// Seed at the transfer boundary: source retirement can itself
			// persist a record and invalidate an earlier cache entry.
			c.do(func() {
				c.onPersistRecord = func(Record) error {
					r.coldApproval.mu.Lock()
					r.coldApproval.entries = map[string]coldApprovalParent{
						id: {rec: before, def: staleProfile, ok: true},
					}
					r.coldApproval.mu.Unlock()
					return nil
				}
			})
			if err := r.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: target}); err != nil {
				t.Fatal(err)
			}
			c.do(func() { c.onPersistRecord = nil })
			r.coldApproval.mu.Lock()
			_, retained := r.coldApproval.entries[id]
			r.coldApproval.mu.Unlock()
			if retained {
				t.Fatal("harness transfer retained stale cold approval inputs")
			}
			got, def, ok := r.coldApprovalParent(id)
			if !ok || got.Backend != target || def == staleProfile {
				t.Fatalf("cold approval lookup did not reload target: found=%v backend=%q", ok, got.Backend)
			}
		})
	}
}
