package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the session, SQLite and mailbox roots across runner lifetimes. Only
// the harness process is fake. In particular the parent owns a real CAS row.
type executeRecovery struct {
	*executeFixture
	db          *wsmeta.Store
	opts        wsagent.Options
	quota       *executeQuotaControl
	closeStores func()
}

// executeQuotaControl is the mutable strict-admission / legacy-backfill /
// clock / slot-auth evidence behind the runner hooks. The strict
// QuotaAdmissionForSlot evidence and the legacy QuotaResetAtForSlot backfill
// are independent: a reset-only callback never populates Exhausted. Tests
// configure entries keyed by (backend, normalized slot, model); a zero now
// keeps the real clock so unrelated recovery tests are unaffected.
type executeQuotaControl struct {
	mu          sync.Mutex
	now         time.Time
	admission   map[string]wslive.QuotaAdmission
	legacyReset map[string]int64
	slots       *wscred.AccountSlotRegistry
	authDirs    map[string]bool
	authCalls   []string
}

func executeQuotaKey(backend, slotID, model string) string {
	return backend + "|" + wscred.NormalizeAccountSlotID(slotID) + "|" + model
}

func newExecuteQuotaControl() *executeQuotaControl {
	c := &executeQuotaControl{
		admission:   map[string]wslive.QuotaAdmission{},
		legacyReset: map[string]int64{},
	}
	// Preserved fixture behavior for TestWhiteboardExecuteRecoveryQuota: the
	// spent model is confirmed-exhausted through the strict hook, while the
	// legacy post-429 backfill independently returns the same future reset.
	spentReset := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	c.legacyReset[executeQuotaKey(wsagent.BackendClaude, "", "spent-model")] = spentReset
	c.legacyReset[executeQuotaKey(wsagent.BackendCodex, "", "spent-model")] = spentReset
	c.admission[executeQuotaKey(wsagent.BackendClaude, "", "spent-model")] = wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: spentReset}
	c.admission[executeQuotaKey(wsagent.BackendCodex, "", "spent-model")] = wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: spentReset}
	return c
}

func (c *executeQuotaControl) nowFn() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func (c *executeQuotaControl) setNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func (c *executeQuotaControl) admissionFor(backend, slotID, model string) wslive.QuotaAdmission {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.admission[executeQuotaKey(backend, slotID, model)]
}

func (c *executeQuotaControl) setAdmission(backend, slotID, model string, adm wslive.QuotaAdmission) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.admission[executeQuotaKey(backend, slotID, model)] = adm
}

func (c *executeQuotaControl) deleteAdmission(backend, slotID, model string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.admission, executeQuotaKey(backend, slotID, model))
}

func (c *executeQuotaControl) legacyResetFor(backend, slotID, model string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.legacyReset[executeQuotaKey(backend, slotID, model)]
}

func (c *executeQuotaControl) setLegacyReset(backend, slotID, model string, resetMs int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.legacyReset[executeQuotaKey(backend, slotID, model)] = resetMs
}

// slotAuthPreflight is the known-logged-in fixture: with no configured dirs
// it preserves the permissive default; once authDirs is set it approves only
// registered slot config dirs and records every call.
func (c *executeQuotaControl) slotAuthPreflight(backend, configDir string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authDirs == nil {
		return nil
	}
	c.authCalls = append(c.authCalls, backend+"|"+configDir)
	if c.authDirs[configDir] {
		return nil
	}
	return fmt.Errorf("fixture_slot_unauthenticated")
}

func (c *executeQuotaControl) authCallSnapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.authCalls...)
}

func newExecuteRecovery(t *testing.T) *executeRecovery {
	t.Helper()
	return newExecuteRecoveryWithControl(t, nil)
}

func newExecuteRecoveryWithControl(t *testing.T, configure func(*executeQuotaControl)) *executeRecovery {
	t.Helper()
	quota := newExecuteQuotaControl()
	if configure != nil {
		configure(quota)
	}
	base := &exploreTestFixture{piFixture: agentLeadFixture(t, wsManifests(), nil),
		backend: &mcpResearchBackend{started: make(chan mcpResearchStart, 8)}, clock: &mcpResearchClock{registered: make(chan *mcpResearchTimer, 8)}}
	useResourceFixture(t, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	f := &executeRecovery{executeFixture: &executeFixture{exploreTestFixture: base, dir: dir}, quota: quota}
	resources, err := f.server.rsrcRoot()
	if err != nil {
		t.Fatal(err)
	}
	regs := map[string]wsagent.BackendRegistration{}
	for _, name := range []string{wsagent.BackendClaude, wsagent.BackendCodex} {
		reg := wsagent.BuiltinBackendRegistrations()[name]
		reg.Backend, reg.WorkerHTTPMCP = f.backend, false
		reg.Lifecycle.WorkerCompactionWSOnly = true
		regs[name] = reg
	}
	f.opts = wsagent.Options{Dir: dir, ExplicitHome: t.TempDir(), Backends: regs,
		Now:          quota.nowFn,
		AccountSlots: quota.slots,
		Config:       wsconfig.Options{RepoRoot: f.root}, ParkIdleChildren: true,
		TierRoles:         func() ([]wsconfig.TierRole, error) { return packagedTierRoles(resources) },
		SlotAuthPreflight: quota.slotAuthPreflight,
		WSMCP:             func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
		// Strict cached admission is independent of the legacy post-429
		// reset backfill: neither hook reads the other's evidence.
		QuotaAdmissionForSlot: quota.admissionFor,
		QuotaResetAtForSlot:   quota.legacyResetFor,
		ChildMailStore:        func() wsmailbox.Store { return wsmailbox.Paths{}.Store() },
	}
	f.start(t, true)
	return f
}

func (f *executeRecovery) start(t *testing.T, first bool) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	db, err := wsmeta.Open(f.dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
	boards := NewWhiteboardStores(f.dir, nil)
	f.boards = boards
	f.closeStores = sync.OnceFunc(func() {
		drainMCPBackground(t)
		for _, closeStore := range []func() error{boards.Close, db.Close, wsmailbox.ClosePersistent} {
			if err := closeStore(); err != nil {
				t.Error(err)
			}
		}
	})
	t.Cleanup(f.closeStores)
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	id := wsmailbox.ReplyID(f.key)
	if first {
		if _, err := db.Cutover(ctx, wsmeta.CutoverOptions{Validate: map[string]wsmeta.LegacyValidator{"agent_record": wsagent.ValidateLegacyRecord}}); err != nil {
			t.Fatal(err)
		}
		lead := wsagent.Record{
			SchemaVersion: 1, Lead: true, WSKey: f.key, ReplyID: id, Root: canonicalRootForTest(t, f.root),
			Backend: wsagent.BackendClaude, Profile: wsagent.LeadProfileClaude,
			CreatedAt: time.Now().UTC().Format(time.RFC3339), BoardSidecarEnabled: true,
		}
		raw, err := json.Marshal(lead)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.PutRecord(ctx, id, "", raw); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := db.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := NewAgentKeyStore()
	f.opts.Keys, f.opts.LeadKeys = keys, keys
	r := wsagent.NewRunner(f.opts)
	r.SetMeta(db, snap)
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	if err := r.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	f.host = &exploreTestHost{Runner: r, spawned: make(chan exploreTestSpawn, 8)}
	// Leave the synthetic record empty and route binding writes to the runner.
	f.owner = &executeHost{exploreTestHost: f.host}
	f.server = f.connect(t, id, map[string]string{envHostedSession: "1", envHostedSessionKey: f.key}, true)
	f.server.agents = f.host
	f.server.whiteboardExecuteTimer = f.clock.timer
}

func (f *executeRecovery) restart(t *testing.T) {
	t.Helper()
	f.host.Close()
	f.closeStores()
	f.start(t, false)
}

func (f *executeRecovery) row(t *testing.T, id string) wsagent.Record {
	t.Helper()
	var raw json.RawMessage
	if _, durable := f.opts.Backends[wsagent.BackendWerk]; durable && id == wsmailbox.ReplyID(f.key) {
		row, ok, err := f.db.DurableAgentRecord(context.Background(), id)
		if err != nil || !ok {
			t.Fatalf("durable SQLite row %s: found=%v err=%v", id, ok, err)
		}
		raw = row.JSON
	} else {
		row, ok, err := f.db.Record(context.Background(), id)
		if err != nil || !ok {
			t.Fatalf("SQLite row %s: found=%v err=%v", id, ok, err)
		}
		raw = row.JSON
	}
	var rec wsagent.Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func (f *executeRecovery) bound(t *testing.T, w *executeWorker) wsagent.Record {
	t.Helper()
	lead := f.row(t, wsmailbox.ReplyID(f.key))
	rec := f.row(t, w.id)
	if !lead.BoardSidecarEnabled || lead.BoardSidecarKey != w.key || !rec.BoardSidecarFor(f.key, w.key) || rec.ClosedAt != "" {
		t.Fatal("durable executor identity changed")
	}
	return rec
}

func (f *executeRecovery) continued(t *testing.T, w *executeWorker, call *mcpResearchCall) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-call.done:
		t.Fatalf("continuation rejected: %+v", call.result)
	case <-ctx.Done():
		t.Fatal("waiting for restarted process")
	case start := <-f.backend.started:
		w.mcpResearchStart = start
	}
	wstestutil.WaitSignal(t, "new process receives next request", w.proc.inputSent)
	if w.spec.WSMCP.Env[wsagent.EnvAgentSessionKey] != w.key || len(f.host.spawned) != 0 {
		t.Fatal("continuation spawned a replacement")
	}
	w.Server = f.connect(t, w.id, w.spec.WSMCP.Env, false)
	// A compaction checkpoint can quote an earlier request in its dialog.
	request := f.bound(t, w).BoardSidecarRequest
	inputs := w.proc.sent()
	if request == "" || request == w.request || len(inputs) != 1 {
		t.Fatalf("wrong active dispatch after recovery: %q", inputs)
	}
	start := strings.Index(inputs[0], "request_id "+request+"\n")
	if start < 0 || verifyLiteralIntentPrompt(t, inputs[0][start:], []string{"plan"}, executeArgs()["intents"].(map[string]string)) != request {
		t.Fatalf("wrong active dispatch after recovery: %q", inputs)
	}
	w.request = request
}

func completeRecoveryCall(t *testing.T, w *executeWorker, call *mcpResearchCall) {
	t.Helper()
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	got := executeResult(t, call.await(t), false)
	if got.RequestID != w.request || got.AgentID != "id:"+w.id || got.Status != "noop" || got.Results["plan"].Status != "noop" {
		t.Fatal(got)
	}
}

func TestWhiteboardExecuteRecoveryReuse(t *testing.T) {
	f := newExecuteRecovery(t)
	ctx := context.Background()
	before := wsstate.FileIOTotal()
	call := f.execute(t, ctx, executeArgs())
	w := f.worker(t, call)
	completeRecoveryCall(t, w, call)
	first := wsstate.FileIOTotal() - before
	before = wsstate.FileIOTotal()
	call = f.execute(t, ctx, executeArgs())
	w.next(t)
	completeRecoveryCall(t, w, call)
	t.Logf("wrapper file operations per noop (process-wide): first=%d reuse=%d", first, wsstate.FileIOTotal()-before)
	if len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 2 {
		t.Fatal("warm call did not reuse the process")
	}
	prior := w.request
	f.restart(t)
	f.bound(t, w)
	if f.boards.Revision(f.root, f.key) != 0 || len(f.backend.snapshot()) != 1 {
		t.Fatal("cold recovery opened a board or launched a process")
	}
	call = f.execute(t, ctx, executeArgs())
	f.continued(t, w, call)
	if inputs := w.proc.sent(); len(inputs) != 1 || strings.Contains(inputs[0], prior) {
		t.Fatalf("replayed previous request: %q", inputs)
	}
	busy := executeResult(t, f.execute(t, ctx, executeArgs()).await(t), true)
	if busy.Status != "failed" || !strings.Contains(busy.Error, "busy") {
		t.Fatal(busy)
	}
	completeRecoveryCall(t, w, call)
	f.bound(t, w)
	f.boards.mu.Lock()
	pending := len(f.boards.executions)
	f.boards.mu.Unlock()
	if pending != 0 || len(f.backend.snapshot()) != 2 || len(w.proc.sent()) != 1 {
		t.Fatalf("retained %d reservations or submitted extra work", pending)
	}
}

func (f *executeRecovery) awaitSettlement(t *testing.T, w *executeWorker) {
	t.Helper()
	wstestutil.Wait(t, "executor settled", func() (bool, string) {
		f.boards.mu.Lock()
		pending := len(f.boards.executions)
		f.boards.mu.Unlock()
		rec, ok := f.host.RecordByReplyID(w.id)
		return ok && pending == 0 && rec.LastTurn != nil && !rec.TurnOpen && rec.BoardSidecarRequest == "", fmt.Sprintf("pending=%d turn=%v", pending, rec.TurnOpen)
	})
}

func (f *executeRecovery) mail(t *testing.T, w *executeWorker, want string) boardExecuteResult {
	t.Helper()
	mail, err := NewLeadMailbox(f.dir).Drain(f.root, f.key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want == "" {
		if len(mail) != 0 {
			t.Fatalf("unexpected mail: %+v", mail)
		}
		return boardExecuteResult{}
	}
	if len(mail) != 1 || mail[0].Sender != w.id {
		t.Fatalf("mail: %+v", mail)
	}
	start := strings.Index(mail[0].Text, "{")
	var got boardExecuteResult
	if start < 0 || json.Unmarshal([]byte(mail[0].Text[start:]), &got) != nil || got.Status != want || got.RequestID != w.request || got.AgentID != "id:"+w.id || got.Error == "" {
		t.Fatalf("wrong failure: %q", mail[0].Text)
	}
	return got
}

func TestWhiteboardExecuteRecoveryInterrupted(t *testing.T) {
	for _, mode := range []string{"restart", "interrupted", "failed"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteRecovery(t)
			ctx := context.Background()
			args := executeArgs()
			args["async"] = true
			args["intents"].(map[string]string)["later"] = "Add a second topic."
			call := f.execute(t, ctx, args)
			w := f.worker(t, call)
			f.detach(t, call, w, false)
			mcpResearchText(t, w.update("plan", executeCommands), false)
			revision := f.boards.Revision(f.root, f.key)
			rec := f.bound(t, w)
			if revision == 0 || rec.BoardSidecarRequest != w.request || !rec.BoardSidecarJSON || rec.BoardSidecarMark == 0 || !rec.TurnOpen {
				t.Fatal("request or accepted change not checkpointed")
			}
			if strings.Contains(rec.BoardSidecarInterruption, "Add a") || strings.Contains(rec.BoardSidecarInterruption, "Plan") ||
				strings.Contains(rec.BoardSidecarInterruption, "First") || strings.Contains(rec.BoardSidecarInterruption, "<wb:") {
				t.Fatal("checkpoint included authored content")
			}
			switch mode {
			case "restart":
				f.restart(t)
			case "interrupted":
				w.interrupt()
			case "failed":
				w.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "fixture failure"}
			}
			f.awaitSettlement(t, w)
			got := f.mail(t, w, "partial")
			item := got.Results["plan"]
			if len(got.Results) != 2 || got.Results["later"].Status != "failed" || item.Status != "partial" ||
				!slices.Equal(item.IDs, []int{41}) || !slices.Equal(item.Panels, []string{"p1"}) || !slices.Equal(item.Entries, []string{"e3"}) {
				t.Fatalf("lost committed or outstanding intent: %+v", got)
			}
			if f.bound(t, w).BoardSidecarInterruption != "" {
				t.Fatal("terminal checkpoint retained interruption report")
			}
			f.restart(t)
			f.mail(t, w, "")
			if len(f.backend.snapshot()) != 1 || f.boards.Revision(f.root, f.key) != 0 {
				t.Fatal("recovery replayed a process or eagerly reopened the board")
			}
			previous := w.request
			call = f.execute(t, ctx, executeArgs())
			f.continued(t, w, call)
			if inputs := w.proc.sent(); len(inputs) != 1 || strings.Contains(inputs[0], previous) {
				t.Fatalf("replayed orphaned prompt: %q", inputs)
			}
			if !responseIsError(w.rpc("whiteboard.update", map[string]any{"commands": "intent " + previous + " plan\n" + executeCommands})) {
				t.Fatal("accepted interrupted request again")
			}
			if text := mcpResearchText(t, w.rpc("whiteboard.query", map[string]any{"panel": "p1"}), false); !strings.Contains(text, "Plan") || f.boards.Revision(f.root, f.key) != revision {
				t.Fatalf("accepted board edit lost or repeated: %s", text)
			}
			mcpResearchText(t, w.update("plan", `<wb:topic name="design"><wb:add class="check"><wb:title>Next</wb:title></wb:add></wb:topic>`), false)
			w.proc.reply(`{"plan":"done"}`)
			if got := executeResult(t, call.await(t), false); got.Status != "completed" || !slices.Equal(got.Results["plan"].IDs, []int{42}) {
				t.Fatal(got)
			}
			f.host.Close()
			f.mail(t, w, "")
		})
	}
}

func TestWhiteboardExecuteRecoveryBeforeCommit(t *testing.T) {
	f := newExecuteRecovery(t)
	args := executeArgs()
	args["async"] = true
	args["intents"].(map[string]string)["other"] = "Review the plan."
	call := f.execute(t, context.Background(), args)
	w := f.worker(t, call)
	f.detach(t, call, w, false)
	f.restart(t)
	f.awaitSettlement(t, w)
	got := f.mail(t, w, "failed")
	if len(got.Results) != 2 || got.Results["plan"].Status != "failed" || got.Results["other"].Status != "failed" {
		t.Fatalf("missing uncommitted intent: %+v", got)
	}
}

func TestWhiteboardExecuteRecoveryText(t *testing.T) {
	f := newExecuteRecovery(t)
	args := executeArgs()
	delete(args, "format")
	args["async"] = true
	call := f.execute(t, context.Background(), args)
	w := f.worker(t, call)
	if text := mcpResearchText(t, call.await(t), false); !strings.Contains(text, "status: in_flight") {
		t.Fatal(text)
	}
	mcpResearchText(t, w.update("plan", executeCommands), false)
	mcpResearchText(t, w.update("plan", `<wb:topic name="design"><wb:add class="check"><wb:title>Next</wb:title></wb:add></wb:topic>`), false)
	want := f.bound(t, w).BoardSidecarInterruption
	if !strings.Contains(want, "status: partial\nrequest_id: "+w.request+"\nagent_id: id:"+w.id) ||
		!strings.Contains(want, "plan: partial (41) (42) panels=p1 entries=e3") {
		t.Fatalf("missing cumulative evidence before restart: %q", want)
	}
	f.restart(t)
	f.awaitSettlement(t, w)
	mail, err := NewLeadMailbox(f.dir).Drain(f.root, f.key, nil)
	if err != nil || len(mail) != 1 || mail[0].Sender != w.id || !strings.HasSuffix(mail[0].Text, want) {
		t.Fatalf("interruption mail: %+v, %v", mail, err)
	}
	f.restart(t)
	f.mail(t, w, "")
}

type failingCheckpointHost struct{ *executeHost }

func (h failingCheckpointHost) CheckpointBoardSidecar(_, _, _, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return fmt.Errorf("storage failure for %s", h.lead.WSKey)
}

func TestWhiteboardExecuteCheckpointFailure(t *testing.T) {
	f := newExecuteFixture(t)
	f.server.agents = failingCheckpointHost{f.owner}
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	text := mcpResearchText(t, w.update("plan", executeCommands), true)
	if !strings.Contains(text, "checkpoint failed") || !strings.Contains(text, "do not resend") ||
		!strings.Contains(text, "(41)") || strings.Contains(text, f.key) {
		t.Fatalf("wrong acknowledgement: %q", text)
	}
	w.proc.reply(`{"plan":"done"}`)
	got := executeResult(t, call.await(t), false)
	item := got.Results["plan"]
	if got.Status != "partial" || item.Status != "partial" || !strings.Contains(item.Error, "checkpoint failed") ||
		!slices.Equal(item.IDs, []int{41}) || !slices.Equal(item.Panels, []string{"p1"}) || !slices.Equal(item.Entries, []string{"e3"}) {
		t.Fatalf("lost evidence after checkpoint failure: %+v", got)
	}
	f.checkDelivery(t, w, 0)
}

func TestBoardIntentRecoveryBound(t *testing.T) {
	intents := make(map[string]any)
	for i := range 32 {
		intents[fmt.Sprintf("%048d", i)] = "Do not persist this instruction."
	}
	p, _, _, err := parseBoardExecution("owner", map[string]any{"intents": intents, "format": "json"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range p.items {
		item.changed = true
		for i := range 33 {
			item.IDs = append(item.IDs, i+1)
			item.Entries = append(item.Entries, fmt.Sprintf("e%019d", i))
			item.Panels = append(item.Panels, fmt.Sprintf("p%019d", i))
		}
	}
	report := p.interruptionLocked()
	var got boardExecuteResult
	if len(report) > 96<<10 || json.Unmarshal([]byte(report), &got) != nil || len(got.Results) != 32 ||
		!strings.Contains(got.Error, "truncated") || strings.Contains(report, "persist this instruction") {
		t.Fatalf("invalid bounded checkpoint: bytes=%d keys=%d error=%q", len(report), len(got.Results), got.Error)
	}
	for key, item := range got.Results {
		if item.Status != "partial" || len(item.IDs) == 0 || item.IDs[0] != 1 || len(p.items[key].IDs) != 33 {
			t.Fatal("checkpoint truncation lost an intent or modified live evidence")
		}
	}
}

type boardSummaryPool struct{ calls atomic.Int32 }

func (*boardSummaryPool) SupportsHarness(string) bool { return true }

func (p *boardSummaryPool) Execute(context.Context, wsagent.EphemeralRequest) (string, error) {
	p.calls.Add(1)
	return `{"current_work":"board plan","next_step":"continue"}`, nil
}

func TestWhiteboardExecuteRecoveryRotation(t *testing.T) {
	f := newExecuteRecovery(t)
	pool := &boardSummaryPool{}
	f.host.SetCompactionSummary(wsagent.CompactionSummaryWiring{
		Pool: pool, Stage: wsagent.SupervisorStage{
			Role: wsagent.CompactionSummaryRole, Size: "medium", SystemPrompt: "Summarize the history.",
			Schema: json.RawMessage(`{"type":"object"}`),
		},
	})
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled)
	ctx := context.Background()
	call := f.execute(t, ctx, executeArgs())
	w := f.worker(t, call)
	completeRecoveryCall(t, w, call)
	for _, step := range []struct{ route, backend, tier string }{
		{"", wsagent.BackendClaude, "medium"},
		{"claude.small", wsagent.BackendClaude, "small"},
		{"codex.medium", wsagent.BackendCodex, "medium"},
	} {
		if step.route == "" {
			resume := false
			result := f.host.Compact(w.key, "", &resume)
			if result.Status != "queued" || !strings.Contains(result.Reason, "ws-managed") {
				t.Fatalf("compact: %+v", result)
			}
			wstestutil.Wait(t, "worker checkpoint published", func() (bool, string) {
				rec, ok := f.host.RecordByReplyID(w.id)
				return ok && rec.PendingCompaction != nil && rec.PendingCompaction.Note != "", fmt.Sprintf("present=%v", ok)
			})
		} else {
			resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
			routing := fmt.Sprintf(`{"nodes":{"whiteboard-executor":{"*":%q}}}`, step.route)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(routing), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
		}
		// Ordinary compaction and route changes exercise the pool; an
		// unchanged route reuses the existing checkpoint without inference.
		before := pool.calls.Load()
		if before == 0 {
			t.Fatal("ordinary worker compaction did not use the summary pool")
		}
		call = f.execute(t, ctx, executeArgs())
		f.continued(t, w, call)
		if n := pool.calls.Load() - before; step.route == "" && n != 0 || step.route != "" && n == 0 {
			t.Errorf("route %q started %d pooled summaries during dispatch", step.route, n)
		}
		rec := f.bound(t, w)
		if rec.Backend != step.backend || rec.Tier != step.tier || rec.RootLeadHarness != wsagent.BackendClaude || !strings.Contains(w.proc.sent()[0], `<ws-restore cause="compaction">`) {
			t.Fatalf("route %q: backend=%s tier=%s root=%s input=%q", step.route, rec.Backend, rec.Tier, rec.RootLeadHarness, w.proc.sent())
		}
		completeRecoveryCall(t, w, call)
	}
	if len(f.backend.snapshot()) != 4 {
		t.Fatal("unexpected rotation count")
	}
	f.host.Close()
	f.mail(t, w, "")
}

func TestWhiteboardExecuteRecoveryQuota(t *testing.T) {
	for _, async := range []bool{false, true} {
		t.Run(fmt.Sprintf("async=%v", async), func(t *testing.T) {
			f := newExecuteRecovery(t)
			ctx := context.Background()
			setTier := func(model, effort string) {
				t.Helper()
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.server.configOptions(), "medium", "", model, wsagent.BackendClaude, effort); err != nil {
					t.Fatal(err)
				}
			}
			setTier("original-model", "low")
			args := executeArgs()
			args["async"] = async
			call := f.execute(t, ctx, args)
			w := f.worker(t, call)
			if async {
				f.detach(t, call, w, false)
			}
			reset := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
			w.proc.events <- wsagent.Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "quota", ResetsAt: reset}}
			w.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "usage limit"}
			if !async {
				if got := executeResult(t, call.await(t), false); got.Status != "failed" || got.RequestID != w.request || got.Error == "" {
					t.Fatal(got)
				}
			}
			f.awaitSettlement(t, w)
			original := f.bound(t, w)
			if !original.BoardSidecarQuota || original.BoardSidecarResetAt != reset || original.Model != "original-model" {
				t.Fatalf("quota=%v reset=%d model=%s", original.BoardSidecarQuota, original.BoardSidecarResetAt, original.Model)
			}
			if async {
				f.mail(t, w, "failed")
			}
			f.restart(t)
			f.mail(t, w, "")
			for _, target := range []struct{ model, effort string }{
				{"original-model", "low"}, {"original-model", "high"}, {"spent-model", "high"},
			} {
				setTier(target.model, target.effort)
				got := executeResult(t, f.execute(t, ctx, args).await(t), true)
				if got.Status != "failed" || !strings.Contains(got.Error, "usage limit") {
					t.Fatalf("target %+v: %+v", target, got)
				}
				if target.model == "spent-model" {
					spawn := receiveMCPResearch(t, "replacement admission rejected", f.host.spawned)
					if spawn.err == nil || spawn.res.Address != "" {
						t.Fatal("created a spent replacement")
					}
				}
				rec := f.bound(t, w)
				if !rec.BoardSidecarQuota || rec.AccountSlotID != original.AccountSlotID || rec.PendingAccountSlotID != "" || len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
					t.Fatal("unusable route replaced or moved the executor")
				}
			}
			setTier("usable-model", "high")
			call = f.execute(t, ctx, executeArgs())
			next := f.worker(t, call)
			rec := f.bound(t, next)
			if rec.Model != "usable-model" || next.id == w.id || rec.BoardSidecarQuota || rec.AccountSlotID != original.AccountSlotID || rec.PendingAccountSlotID != "" || len(f.backend.snapshot()) != 2 {
				t.Fatal("usable route failed to replace the child on its original account")
			}
			completeRecoveryCall(t, next, call)
			f.host.Close()
			f.mail(t, w, "")
		})
	}
}

func cachedBoardSidecar(t *testing.T, s *sessionStore, key string) (boardSidecarCacheEntry, bool) {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatal(err)
	}
	return s.sidecarCacheFor(d).load(sidecarCacheKey(d.cacheRoot(), key), sidecarGeneration(key).Load())
}

func (f *executeRecovery) committed(t *testing.T) *executeWorker {
	t.Helper()
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	if _, ok := cachedBoardSidecar(t, w.sessions, w.key); !ok {
		t.Fatal("worker marker is not warm")
	}
	return w
}

func checkRecoveryAuthority(t *testing.T, w *executeWorker, want bool) {
	t.Helper()
	entry, found, _ := w.sessions.inspect(w.key)
	_, active := w.boardSidecarFor(w.key, entry)
	if !found || active != want || w.boardDiscoveryFor(w.key, entry).visible("whiteboard.update") != want {
		t.Fatalf("active=%v want=%v", active, want)
	}
	query := w.rpc("whiteboard.query", map[string]any{"panel": "p1"})
	if !want {
		if !responseIsError(query) {
			t.Fatal("revoked executor still has query access")
		}
		return
	}
	if !strings.Contains(mcpResearchText(t, query, false), "Plan") {
		t.Fatal("original panel missing")
	}
}

func TestWhiteboardExecuteRecoveryTransfer(t *testing.T) {
	for _, commit := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed=%v", commit), func(t *testing.T) {
			f := newExecuteRecovery(t)
			w := f.committed(t)
			candidate, _, err := NewAgentKeyStore().MintBoardSidecarChild(canonicalRootForTest(t, f.root), f.key)
			if err != nil {
				t.Fatal(err)
			}
			// Stop at the marker/binding boundary. The new record is not published
			// until after the binding CAS. Both markers are deliberately cached.
			entry, ok, _ := w.sessions.inspect(candidate)
			if !ok {
				t.Fatal("candidate missing")
			}
			checkWinner := func(after bool) {
				t.Helper()
				checkRecoveryAuthority(t, w, !after)
				if _, bound := w.boundBoardSidecar(candidate, entry); bound != after {
					t.Fatalf("candidate bound=%v after=%v", bound, after)
				}
				if _, active := w.boardSidecarFor(candidate, entry); active {
					t.Fatal("unpublished candidate gained authority")
				}
				if cached, ok := cachedBoardSidecar(t, w.sessions, w.key); !ok || cached.boardKey != f.key {
					t.Fatal("old marker was not cached")
				}
				if f.row(t, w.id).ClosedAt != "" {
					t.Fatal("retirement masked binding revocation")
				}
			}
			checkWinner(false)
			if commit {
				if err := f.host.BindBoardSidecar(f.key, w.key, candidate); err != nil {
					t.Fatal(err)
				}
				checkWinner(true)
			}
			f.restart(t)
			lead := f.row(t, wsmailbox.ReplyID(f.key))
			if (f.row(t, w.id).ClosedAt != "") != commit {
				t.Fatal("startup retired the wrong executor")
			}
			w.Server = f.connect(t, w.id, w.spec.WSMCP.Env, false)
			checkRecoveryAuthority(t, w, !commit)
			call := f.execute(t, context.Background(), executeArgs())
			if commit {
				if lead.BoardSidecarKey != candidate {
					t.Fatal("lost committed transfer")
				}
				next := f.worker(t, call)
				if next.key == candidate || next.key == w.key {
					t.Fatal("reused uncommitted or revoked identity")
				}
				checkRecoveryAuthority(t, next, true)
				f.bound(t, next)
				completeRecoveryCall(t, next, call)
			} else {
				if lead.BoardSidecarKey != w.key {
					t.Fatal("uncommitted marker displaced predecessor")
				}
				f.continued(t, w, call)
				completeRecoveryCall(t, w, call)
			}
		})
	}
}

func TestWhiteboardExecuteRecoveryPrunedKey(t *testing.T) {
	for _, marked := range []bool{true, false} {
		t.Run(fmt.Sprintf("marker=%v", marked), func(t *testing.T) {
			f := newExecuteRecovery(t)
			w := f.committed(t)
			sessions := f.server.sessions
			if owner, ok := sessions.boardSidecarBoardKey(w.key); !ok || owner != f.key {
				t.Fatal("missing cached identity")
			}
			if marked {
				// A durable row plus live binding continues the same child after
				// a cold process start; nothing is replayed from the old turn.
				f.restart(t)
				call := f.execute(t, context.Background(), executeArgs())
				f.continued(t, w, call)
				entry, found, _ := newSessionStore().inspect(w.key)
				if !found || entry.parent != f.key || entry.scope != roleLead || len(f.backend.snapshot()) != 2 {
					t.Fatal("marked credential was not continued in place")
				}
				f.bound(t, w)
				checkRecoveryAuthority(t, w, true)
				completeRecoveryCall(t, w, call)
				return
			}
			// Lost durable proof: the old row is gone and must not be restored
			// from a stale cache; the ordinary unavailable-child path replaces it.
			sessionTestDelete(t, sessions, w.key)
			if _, found, transient := sessions.inspect(w.key); found || transient {
				t.Fatal("key still present")
			}
			call := f.execute(t, context.Background(), executeArgs())
			next := f.worker(t, call)
			if _, found, _ := newSessionStore().inspect(w.key); found || next.key == w.key {
				t.Fatal("warm marker restored an unmarked identity")
			}
			f.bound(t, next)
			checkRecoveryAuthority(t, next, true)
			completeRecoveryCall(t, next, call)
		})
	}
}

func TestWhiteboardExecuteRecoveryClosure(t *testing.T) {
	for _, mode := range []string{"expired", "closed child", "closed owner"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteRecovery(t)
			w := f.committed(t)
			id := w.id
			if mode == "expired" {
				f.opts.ChildWaitingDays = 1
				now := time.Now().UTC()
				f.opts.Now = func() time.Time { return now.Add(48 * time.Hour) }
				f.restart(t)
				w.Server = f.connect(t, w.id, w.spec.WSMCP.Env, false)
			} else {
				if mode == "closed owner" {
					id = wsmailbox.ReplyID(f.key)
				}
				if _, err := f.host.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
			}
			checkRecoveryAuthority(t, w, false)
			if f.row(t, w.id).ClosedAt == "" {
				t.Fatal("old child still open")
			}
			call := f.execute(t, context.Background(), executeArgs())
			if mode == "closed owner" {
				if !responseIsError(call.await(t)) || len(f.host.spawned) != 0 || len(f.backend.snapshot()) != 1 {
					t.Fatal("closed owner dispatched more work")
				}
				return
			}
			next := f.worker(t, call)
			if next.key == w.key || next.id == w.id {
				t.Fatal("reused retired worker")
			}
			f.bound(t, next)
			checkRecoveryAuthority(t, next, true)
			checkRecoveryAuthority(t, w, false)
			completeRecoveryCall(t, next, call)
		})
	}
}

func TestWhiteboardExecuteRecoveryWrongParent(t *testing.T) {
	f := newExecuteRecovery(t)
	w := f.committed(t)
	var key sessionKeyRecord
	if err := json.Unmarshal(sessionTestRow(t, w.sessions, w.key).identity, &key); err != nil {
		t.Fatal(err)
	}
	key.Parent = "other-board-owner"
	changed, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, w.sessions, w.key, `UPDATE sessions SET identity = ? WHERE key = ?`, changed, w.key)
	checkRecoveryAuthority(t, w, false)
	resp := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if resp.Status != "failed" || !strings.Contains(resp.Error, "binding unavailable") {
		t.Fatal(resp)
	}
	after := sessionTestRow(t, w.sessions, w.key).identity
	if string(after) != string(changed) || len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 1 || len(f.host.spawned) != 0 {
		t.Fatal("conflicting identity was repaired or replaced")
	}
	f.bound(t, w)
}

func TestWhiteboardExecuteRecoveryPrunedKeyGuards(t *testing.T) {
	for _, mode := range []string{"stale cache", "warm key", "wrong policy", "wrong marker", "malformed marker", "legacy", "scope", "root", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			cacheRoot, _ := lineageCacheHome(t)
			records := boundLineageRecords(t, cacheRoot)
			root := t.TempDir()
			keys := NewAgentKeyStore()
			keys.ShareSessionRecords(records)
			store := newSessionStore()
			store.records = records
			board, err := keys.store.mint(root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			child, credential, err := keys.MintBoardSidecarChild(root, board)
			if err != nil {
				t.Fatal(err)
			}
			lead := wsagent.Record{WSKey: board, ReplyID: wsmailbox.ReplyID(board), Root: root, Lead: true,
				BoardSidecarEnabled: true, BoardSidecarKey: child}
			rec := wsagent.Record{WSKey: child, ReplyID: wsmailbox.ReplyID(child), Root: root,
				Parent:   &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead.ReplyID},
				Playbook: whiteboardExecutorPlaybook, PlaybookCredential: &credential}
			d, err := store.dirs()
			if err != nil {
				t.Fatal(err)
			}
			if owner, ok := store.boardSidecarBoardKey(child); !ok || owner != board {
				t.Fatal("missing sidecar marker")
			}
			if owner, ok := store.policyParentOf(d, child); !ok || owner != board {
				t.Fatal("missing policy marker")
			}
			if mode == "warm key" {
				if _, found, _ := store.inspect(child); !found {
					t.Fatal("missing original key")
				}
			}
			originalIdentity := sessionTestRow(t, store, child).identity
			switch mode {
			case "stale cache", "warm key":
				sessionTestDelete(t, store, child)
				if _, found, transient := store.inspect(child); found || transient {
					t.Fatal("expected missing credential")
				}
				s := &Server{sessions: store, recordReader: newTestRecordReader(lead, rec)}
				if err := s.recoverBoardExecutorKey(board, child, rec); !errors.Is(err, wsagent.ErrBoardSidecarUnavailable) {
					t.Fatalf("missing proof = %v, want ErrBoardSidecarUnavailable", err)
				}
				if _, found, _ := newSessionStore().inspect(child); found {
					t.Fatal("cache masked a missing credential")
				}
				if owner, marked := store.boardSidecarBoardKey(child); marked && owner == board {
					t.Fatal("stale marker cache survived deletion")
				}
				return
			case "wrong policy":
				sessionTestExec(t, store, child, `UPDATE sessions SET policy_parent = 'other' WHERE key = ?`, child)
			case "wrong marker":
				sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{"child_key":"other","board_key":"other"}`), child)
			case "malformed marker":
				sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{`), child)
			case "legacy":
				sessionTestDelete(t, store, child)
				if err := os.MkdirAll(d.legacy, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(d.legacyPath(child), []byte(`{"schema_version":1,"root":"`+root+`","scope":"delegate"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				sessionTestExec(t, store, child, `UPDATE session_meta SET value = '0' WHERE key = ?`, sessionMetaImportComplete)
				if err := store.withSessionDB(d, func(db *sessionDB) error {
					db.complete.Store(false)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "scope":
				credential.Scope = string(roleDelegate)
			case "root":
				rec.Root = t.TempDir()
			case "revoked":
				lead.BoardSidecarKey = "replacement"
			}
			s := &Server{sessions: store, recordReader: newTestRecordReader(lead, rec)}
			err = s.recoverBoardExecutorKey(board, child, rec)
			if err != errBoardExecutorBinding {
				t.Fatalf("expected binding refusal, got %v", err)
			}
			if mode == "legacy" {
				if owner, marked := store.boardSidecarBoardKey(child); marked && owner == board {
					t.Fatal("conflicting legacy identity granted sidecar proof")
				}
				return
			}
			if after := sessionTestRow(t, store, child).identity; string(after) != string(originalIdentity) {
				t.Fatal("conflicting identity was repaired")
			}
		})
	}
}

func TestWhiteboardExecuteRecoveryMissingRunner(t *testing.T) {
	for _, mode := range []string{"valid proof", "lost proof", "malformed marker", "wrong policy"} {
		t.Run(mode, func(t *testing.T) {
			cacheRoot, _ := lineageCacheHome(t)
			records := boundLineageRecords(t, cacheRoot)
			root := t.TempDir()
			keys := NewAgentKeyStore()
			keys.ShareSessionRecords(records)
			store := newSessionStore()
			store.records = records
			board, err := keys.store.mint(root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			child, _, err := keys.MintBoardSidecarChild(root, board)
			if err != nil {
				t.Fatal(err)
			}
			lead := wsagent.Record{WSKey: board, ReplyID: wsmailbox.ReplyID(board), Root: root, Lead: true,
				BoardSidecarEnabled: true, BoardSidecarKey: child}
			switch mode {
			case "lost proof":
				sessionTestDelete(t, store, child)
			case "malformed marker":
				sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{`), child)
			case "wrong policy":
				sessionTestExec(t, store, child, `UPDATE sessions SET policy_parent = 'other-board' WHERE key = ?`, child)
			}
			// The runner has no record for the child; only the durable SQL
			// credential and live lead binding may authorize replacement.
			s := &Server{sessions: store, recordReader: newTestRecordReader(lead)}
			err = s.recoverBoardExecutorKey(board, child, wsagent.Record{})
			switch mode {
			case "valid proof":
				if err != nil {
					t.Fatalf("missing runner with valid proof = %v, want nil replacement path", err)
				}
			case "lost proof":
				if !errors.Is(err, wsagent.ErrBoardSidecarUnavailable) {
					t.Fatalf("lost proof = %v, want ErrBoardSidecarUnavailable", err)
				}
			default:
				if err != errBoardExecutorBinding {
					t.Fatalf("conflicting evidence = %v, want errBoardExecutorBinding", err)
				}
			}
		})
	}
}
