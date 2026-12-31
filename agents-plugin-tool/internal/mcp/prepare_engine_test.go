package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// --- injector ---

// prepareTestPalette holds the rules in order and tools named t00, t01, ...
// whose declarations are toolBytes long.
func prepareTestPalette(tools, toolBytes int, rules ...[2]string) *PreparePalette {
	p := &PreparePalette{
		Parts:   map[string]PreparePart{},
		Bundles: map[string]PrepareStepBundle{}, Tools: map[string]PrepareToolEntry{},
	}
	for _, rule := range rules {
		p.addPart(rule[0], rule[1])
	}
	for i := range tools {
		p.setTool(fmt.Sprintf("t%02d", i), strings.Repeat("d", toolBytes))
	}
	return p
}

func (p *PreparePalette) setTool(name, dts string) {
	if _, ok := p.Tools[name]; !ok {
		p.ToolOrder = append(p.ToolOrder, name)
	}
	p.Tools[name] = PrepareToolEntry{Name: name, DTS: dts, Hash: prepareContentHash(dts)}
}

func (p *PreparePalette) setPart(id, text string) {
	p.Parts[id] = PreparePart{ID: id, Text: text, Hash: prepareContentHash(text), ByteLen: len(text)}
}

func prepareAllow(rules, tools []string) PrepareSelectorOutput {
	return PrepareSelectorOutput{IntentStatus: PrepareIntentAllow, RuleIDs: rules, UnlockTools: tools}
}

// injectPrepare runs one turn and checks what holds for every reply.
func injectPrepare(t *testing.T, ledger *PrepareLedger, in prepareInjection) PrepareResponse {
	t.Helper()
	if in.FallbackMode == "" {
		in.FallbackMode = PrepareFallbackNone
	}
	resp, err := injectPrepareResponse(ledger, in)
	if err != nil {
		t.Fatal(err)
	}
	scratch := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "testroot", ReplyID: "testworker"}
	resp, err = spillPrepareResponse(resp, scratch, "ws")
	if err != nil {
		t.Fatal(err)
	}
	checkPrepareResponse(t, resp)
	return readPrepareTestPayload(t, resp)
}

func checkPrepareResponse(t *testing.T, resp PrepareResponse) {
	t.Helper()
	data := mustMarshalJSON(t, resp)
	if resp.PayloadPath == "" && len(data) > PrepareResponseByteCap {
		t.Fatalf("oversized inline response: %d bytes", len(data))
	}
	for _, field := range []string{"rules_verbatim", "schemas_verbatim", "notes"} {
		if !strings.Contains(data, `"`+field+`":[`) {
			t.Fatalf("%s is not an array: %s", field, data)
		}
	}
	if resp.PayloadPath != "" && (len(resp.RulesVerbatim)+len(resp.SchemasVerbatim)+len(resp.Notes)+len(resp.Rationale) != 0) {
		t.Fatal("manifest contains bulk payload")
	}
	var schemas []string
	for _, schema := range resp.SchemasVerbatim {
		schemas = append(schemas, schema.Tool)
	}
	if resp.PayloadPath == "" && !slices.Equal(schemas, resp.UnlockedTools) {
		t.Fatalf("schemas %q do not pair with unlocked tools %q", schemas, resp.UnlockedTools)
	}
	if resp.Truncated || len(resp.DeferredRuleIDs)+len(resp.DeferredTools) > 0 {
		t.Fatalf("truncated = %t with deferred %q %q", resp.Truncated, resp.DeferredRuleIDs, resp.DeferredTools)
	}
	if resp.IntentStatus != PrepareIntentAllow && len(resp.UnlockedTools) > 0 {
		t.Fatalf("%s unlocked %q", resp.IntentStatus, resp.UnlockedTools)
	}
}

func prepareRuleIDs(resp PrepareResponse) []string {
	ids := []string{}
	for _, rule := range resp.RulesVerbatim {
		ids = append(ids, rule.ID)
	}
	return ids
}

func expectPrepareIDs(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if len(got)+len(want) > 0 && !slices.Equal(got, want) {
		t.Fatalf("%s = %q, want %q", what, got, want)
	}
}

func TestPrepareBudgetSingleDelivery(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("governing rule text ", 700)
	p := prepareTestPalette(30, 600, [2]string{"big", big}, [2]string{"small", "short rule"})
	ledger := newPrepareLedger(4, "")
	in := prepareInjection{Palette: p, Selection: prepareAllow([]string{"big", "small"}, p.ToolOrder)}
	first := injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "rules", prepareRuleIDs(first), "big", "small")
	expectPrepareIDs(t, "tools", first.UnlockedTools, p.ToolOrder...)
	if first.PayloadPath == "" || first.RulesVerbatim[0].Text != big || first.Epoch != 4 || len(ledger.PendingRuleIDs)+len(ledger.PendingTools) != 0 {
		t.Fatalf("delivery mismatch: %+v ledger %+v", first, ledger)
	}
	if len(ledger.DeliveredSections) != 2 || len(ledger.DeliveredSchemas) != 30 {
		t.Fatal("full delivery missing from ledger")
	}
	second := injectPrepare(t, &ledger, in)
	if second.PayloadPath != "" || len(second.RulesVerbatim)+len(second.SchemasVerbatim) != 0 {
		t.Fatalf("repeated delivery: %+v", second)
	}
}

func TestPrepareDeferredOrderAndPaletteRecheck(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("x", 4500)
	p := prepareTestPalette(2, 100, [2]string{"r1", text + "1"}, [2]string{"r2", text + "2"}, [2]string{"r3", text + "3"}, [2]string{"r4", text + "4"})
	for _, tc := range []struct {
		name, intent, step, want string
	}{
		{"oldest pending first", "go on", "", "r1"},
		{"named in intent", "send r3.", "", "r3"},
		{"named in step", "go on", "need r2, please", "r2"},
		{"longer token is another ID", "read r3x and pre-r2", "", "r1"},
	} {
		ledger := newPrepareLedger(0, "")
		ledger.PendingRuleIDs = []string{"r1.2", "gone", "r2", "r3"}
		resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: prepareAllow([]string{"r4"}, nil), Intent: tc.intent, Step: tc.step})
		if ids := prepareRuleIDs(resp); len(ids) != 4 || ids[0] != tc.want {
			t.Errorf("%s: rules = %q, want %q", tc.name, ids, tc.want)
		}
		if !slices.Equal(ledger.PendingRuleIDs, []string{"gone"}) {
			t.Errorf("%s: pending = %q", tc.name, ledger.PendingRuleIDs)
		}
	}

	ledger := newPrepareLedger(0, "")
	ledger.PendingTools = []string{"dropped", "t01"}
	resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: prepareAllow(nil, []string{"t00"})})
	expectPrepareIDs(t, "unlocked", resp.UnlockedTools, "t01", "t00")
	expectPrepareIDs(t, "pending tools", ledger.PendingTools, "dropped")
}

func TestPrepareDeferredToolsSurviveBlockAndRedirect(t *testing.T) {
	t.Parallel()
	p := prepareTestPalette(3, 100, [2]string{"r1", "one"})
	for _, status := range []string{PrepareIntentBlock, PrepareIntentRedirect} {
		ledger := newPrepareLedger(0, "")
		ledger.UnlockedTools = []string{"t02"}
		ledger.PendingTools = []string{"t00"}
		resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: PrepareSelectorOutput{IntentStatus: status, RuleIDs: []string{"r1"}, UnlockTools: []string{"t01"}}})
		if data := mustMarshalJSON(t, resp); !strings.Contains(data, `"unlocked_tools":[]`) || !strings.Contains(data, `"schemas_verbatim":[]`) {
			t.Fatalf("%s: %s", status, data)
		}
		expectPrepareIDs(t, "rules", prepareRuleIDs(resp), "r1")
		expectPrepareIDs(t, "active tools", resp.ActiveUnlockedTools, "t02")
		expectPrepareIDs(t, "pending tools", ledger.PendingTools, "t00")
		resp = injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: prepareAllow(nil, nil)})
		expectPrepareIDs(t, "drained tools", resp.UnlockedTools, "t00")
	}
}

func TestPrepareForceRedeliverAndDedup(t *testing.T) {
	t.Parallel()
	p := prepareTestPalette(2, 50, [2]string{"r1", "one"}, [2]string{"r2", "two"})
	p.Bundles["b"] = PrepareStepBundle{ID: "b", RuleIDs: []string{"r2"}, UnlockTools: []string{"t01"}, FlowOverview: "1. flow"}
	in := prepareInjection{Palette: p, Selection: prepareAllow([]string{"r1", "made-up"}, []string{"t00", "made.up"})}
	in.Selection.StepBundleIDs = []string{"b", "made-up"}
	in.Selection.NoteKeys = []string{"some-note"}
	ledger := newPrepareLedger(7, "")

	resp := injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "rules", prepareRuleIDs(resp), "r1", "r2")
	expectPrepareIDs(t, "tools", resp.UnlockedTools, "t00", "t01")
	if resp.FlowOverview != "1. flow" || resp.Truncated || len(ledger.PendingRuleIDs)+len(ledger.PendingTools) != 0 {
		t.Fatalf("resp = %+v, ledger = %+v", resp, ledger)
	}

	resp = injectPrepare(t, &ledger, in)
	if len(resp.RulesVerbatim)+len(resp.SchemasVerbatim) != 0 || resp.FlowOverview != "" {
		t.Fatalf("unchanged text sent again: %+v", resp)
	}
	expectPrepareIDs(t, "active tools", resp.ActiveUnlockedTools, "t00", "t01")

	p.setPart("r2", "two changed")
	p.setTool("t00", "changed")
	resp = injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "changed rules", prepareRuleIDs(resp), "r2")
	expectPrepareIDs(t, "changed tools", resp.UnlockedTools, "t00")

	ledger.PendingRuleIDs, ledger.PendingTools = []string{"r2"}, []string{"t01"}
	ledger.DeliveredNotes["repo:n"] = "h"
	in.ForceRedeliver, in.Selection = true, prepareAllow([]string{"r1"}, []string{"t00"})
	resp = injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "forced rules", prepareRuleIDs(resp), "r2", "r1")
	expectPrepareIDs(t, "forced tools", resp.UnlockedTools, "t01", "t00")
	expectPrepareIDs(t, "kept unlocks", ledger.UnlockedTools, "t00", "t01")
	if ledger.Epoch != 7 || len(ledger.DeliveredNotes)+len(ledger.PendingRuleIDs)+len(ledger.PendingTools) != 0 || len(ledger.DeliveredSections) != 2 {
		t.Fatalf("ledger = %+v", ledger)
	}
}

// Delivery preserves escaping, long model text, and complete active-tool lists.
func TestPrepareBudgetExtremes(t *testing.T) {
	t.Parallel()
	escaped := strings.Repeat("<é한🙂`", 1800)
	p := prepareTestPalette(400, 40, [2]string{"escaped", escaped})
	var rules []string
	for i := range 300 {
		id := fmt.Sprintf("rule-with-a-long-identifier-%03d", i)
		p.addPart(id, "text")
		rules = append(rules, id)
	}
	ledger := newPrepareLedger(0, "")
	ledger.UnlockedTools = slices.Clone(p.ToolOrder)
	selection := prepareAllow(append([]string{"escaped"}, rules...), p.ToolOrder)
	selection.SituationalNote = strings.Repeat("\x01<", 4000)
	selection.FlowOverview = strings.Repeat("\"", 4000)
	resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: selection, Diagnostics: []string{"kept diagnostic"}})
	if resp.PayloadPath == "" || resp.RulesVerbatim[0].Text != escaped || resp.FlowOverview != selection.FlowOverview || !strings.HasPrefix(resp.SituationalNote, selection.SituationalNote+"\nkept diagnostic") {
		t.Fatal("full content changed during delivery")
	}
	if len(resp.ActiveUnlockedTools) != 400 || len(ledger.DeliveredSections) != 301 || len(ledger.PendingRuleIDs)+len(ledger.PendingTools) != 0 {
		t.Fatalf("incomplete response: %d active tools, %d delivered rules", len(resp.ActiveUnlockedTools), len(ledger.DeliveredSections))
	}
}

func TestPrepareInjectorBoundsSelectorTextByEncodedSize(t *testing.T) {
	t.Parallel()
	text := "a\"\\\n\t<>&é한😀\u2028\x01z"
	for limit := range 60 {
		got := clipPrepareEncoded(text, limit)
		if size := len(mustMarshalJSON(t, got)) - 2; size > limit || !strings.HasPrefix(text, got) || !utf8.ValidString(got) {
			t.Fatalf("limit %d: %q takes %d bytes", limit, got, size)
		}
	}
	if got := clipPrepareEncoded(text, 60); got != text {
		t.Fatalf("clipped to %q", got)
	}
}

// Each real signature is delivered verbatim, using a file whenever needed.
func TestPrepareBudgetDeliversEveryRealTool(t *testing.T) {
	t.Parallel()
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow, extras: true}.open(t)
	p := mustPreparePalette(t, s, key)
	for name, tool := range p.Tools {
		ledger := newPrepareLedger(0, "")
		resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, Selection: prepareAllow(nil, []string{name})})
		if len(resp.SchemasVerbatim) != 1 || resp.SchemasVerbatim[0].DTS != tool.DTS {
			t.Fatalf("signature changed: %s", name)
		}
	}
}

// --- runner ---

func mustAcquirePrepare(t *testing.T, r *PrepareRunner, clock PrepareClock, key string) *prepareTurn {
	t.Helper()
	turn, err := r.acquire(context.Background(), clock, clock.Now().Add(time.Hour), key)
	if err != nil {
		t.Fatal(err)
	}
	return turn
}

func waitPrepareWaiters(t *testing.T, r *PrepareRunner, key string, want int) {
	t.Helper()
	wstestutil.Wait(t, "queued prepare calls", func() (bool, string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		n := 0
		if session := r.sessions[key]; session != nil {
			n = len(session.waiters)
		}
		return n == want, fmt.Sprintf("%d queued, want %d", n, want)
	})
}

func TestPrepareRunnerServesInArrivalOrder(t *testing.T) {
	t.Parallel()
	r, clock := NewPrepareRunner(), newPrepareFakeClock()
	held := mustAcquirePrepare(t, r, clock, "k")
	mustAcquirePrepare(t, r, clock, "other").release(clock.Now()) // another session does not wait

	const callers = 4
	var mu sync.Mutex
	var order []int
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			turn, err := r.acquire(context.Background(), clock, clock.Now().Add(time.Hour), "k")
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
			turn.release(clock.Now())
		}()
		waitPrepareWaiters(t, r, "k", i+1)
	}
	held.release(clock.Now())
	wg.Wait()
	if !slices.Equal(order, []int{0, 1, 2, 3}) {
		t.Fatalf("order = %v", order)
	}
	if clock.activeTimers() != 0 {
		t.Fatal("a queue timer is still running")
	}
}

func TestPrepareRunnerWaitEnds(t *testing.T) {
	t.Parallel()
	r, clock := NewPrepareRunner(), newPrepareFakeClock()
	held := mustAcquirePrepare(t, r, clock, "k")
	wait := func(ctx context.Context, end func()) error {
		result := make(chan error, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, err := r.acquire(ctx, clock, clock.Now().Add(time.Minute), "k")
			result <- err
		}()
		waitPrepareWaiters(t, r, "k", 1)
		wstestutil.Wait(t, "queue timer", func() (bool, string) { return clock.activeTimers() == 1, "" })
		end()
		wstestutil.WaitSignal(t, "queued call to give up", done)
		return <-result
	}
	if err := wait(context.Background(), func() { clock.Advance(time.Minute) }); !errors.Is(err, errPrepareQueueDeadline) {
		t.Fatalf("deadline: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := wait(ctx, cancel); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := r.acquire(context.Background(), clock, clock.Now(), "k"); !errors.Is(err, errPrepareQueueDeadline) {
		t.Fatalf("spent deadline: %v", err)
	}
	waitPrepareWaiters(t, r, "k", 0)
	held.release(clock.Now())
	mustAcquirePrepare(t, r, clock, "k").release(clock.Now())
	if session := r.sessions["k"]; session.refs != 0 || session.locked || r.idle.Len() != 1 {
		t.Fatalf("session = %+v, idle %d", session, r.idle.Len())
	}
}

func TestPrepareRunnerBoundsSessionsAndHistory(t *testing.T) {
	t.Parallel()
	r, clock := NewPrepareRunner(), newPrepareFakeClock()
	held := mustAcquirePrepare(t, r, clock, "held")
	for i := range prepareRunnerMaxSessions + 10 {
		mustAcquirePrepare(t, r, clock, fmt.Sprint("s", i)).release(clock.Now())
	}
	if len(r.sessions) != prepareRunnerMaxSessions || r.sessions["held"] == nil || r.sessions["s0"] != nil {
		t.Fatalf("%d sessions, held %v, oldest %v", len(r.sessions), r.sessions["held"], r.sessions["s0"])
	}
	clock.Advance(prepareRunnerIdleTTL)
	held.release(clock.Now())
	if len(r.sessions) != 1 {
		t.Fatalf("%d sessions after the idle TTL", len(r.sessions))
	}

	turn := mustAcquirePrepare(t, r, clock, "held")
	defer func() { turn.release(clock.Now()) }()
	turn.begin(3)
	for i := range prepareHistoryMaxTurns + 5 {
		turn.record(3, fmt.Sprint("turn ", i))
	}
	if history := turn.begin(3); len(history) != prepareHistoryMaxTurns || history[0] != "turn 5" {
		t.Fatalf("history = %q", history)
	}
	for range prepareHistoryMaxTurns {
		turn.record(3, strings.Repeat("y", 3*prepareHistoryTurnMaxByte))
	}
	if size := len(strings.Join(turn.begin(3), "")); size > prepareHistoryMaxBytes {
		t.Fatalf("history holds %d bytes", size)
	}
	if history := turn.begin(4); len(history) != 0 {
		t.Fatalf("history crossed an epoch: %q", history)
	}
	turn.record(4, "kept")
	r.NotifyReset("held", 5)
	r.NotifyReset("absent", 5)
	if history := turn.begin(5); len(history) != 0 || r.sessions["absent"] != nil {
		t.Fatalf("history after a reset: %q", history)
	}
}

func TestPrepareRunnerParsesSelectorOutput(t *testing.T) {
	t.Parallel()
	const good = `{"intent_status":"ALLOW","rule_ids":["r"],"unlock_tools":[],"situational_note":""}`
	for _, text := range []string{good, "\n" + good + "\n", "```json\n" + good + "\n```", "```\n" + good + "```"} {
		if out, err := parsePrepareSelectorOutput(text); err != nil || !slices.Equal(out.RuleIDs, []string{"r"}) {
			t.Errorf("%q: %+v, %v", text, out, err)
		}
	}
	for _, text := range []string{
		"", "null", "[" + good + "]", good + good, good + " done", "Here: " + good, "```json\n" + good, "```go\n" + good + "\n```",
		`{}`, `{"intent_status":"allow"}`, `{"intent_status":"MAYBE"}`, `{"intent_status":"ALLOW","rule_ids":"r"}`,
	} {
		if out, err := parsePrepareSelectorOutput(text); err == nil {
			t.Errorf("%q accepted as %+v", text, out)
		}
	}

	var schema struct {
		Required             []string                   `json:"required"`
		AdditionalProperties bool                       `json:"additionalProperties"`
		Properties           map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(prepareSelectorSchema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"intent_status", "flow_overview", "current_step", "rule_ids", "step_bundle_ids", "unlock_tools", "note_keys", "rationale_queries", "situational_note"} {
		if !strings.Contains(prepareSelectorSystemPrompt, `"`+name+`"`) {
			t.Errorf("selector prompt lacks top-level key %q", name)
		}
	}
	if !strings.Contains(prepareSelectorSystemPrompt, `"flow_overview":"string"`) || strings.Contains(prepareSelectorSystemPrompt, `"flow_overview":["string"]`) {
		t.Error("selector prompt does not describe flow_overview as a string")
	}
	if schema.AdditionalProperties {
		t.Error("selector schema allows additional top-level properties")
	}
	var fields map[string]json.RawMessage
	full := PrepareSelectorOutput{FlowOverview: "x", CurrentStep: "x", StepBundleIDs: []string{"x"}, NoteKeys: []string{"x"}, RationaleQueries: []PrepareRationaleQuery{{}}}
	if err := json.Unmarshal([]byte(mustMarshalJSON(t, full)), &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		if schema.Properties[name] == nil || !slices.Contains(schema.Required, name) {
			t.Errorf("schema lacks %s", name)
		}
	}
	if len(schema.Properties) != len(fields) || len(schema.Required) != len(fields) {
		t.Errorf("schema has %d properties, %d required, want %d", len(schema.Properties), len(schema.Required), len(fields))
	}
	var rationale struct {
		Type                 string                     `json:"type"`
		AdditionalProperties bool                       `json:"additionalProperties"`
		Required             []string                   `json:"required"`
		Properties           map[string]json.RawMessage `json:"properties"`
	}
	var rationaleArray struct {
		Items json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(schema.Properties["rationale_queries"], &rationaleArray); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rationaleArray.Items, &rationale); err != nil {
		t.Fatal(err)
	}
	if rationale.Type != "object" || rationale.AdditionalProperties || len(rationale.Required) != 0 {
		t.Fatalf("rationale item contract = %+v", rationale)
	}
	for _, name := range []string{"query", "paths", "site", "pickaxe"} {
		if rationale.Properties[name] == nil {
			t.Errorf("rationale item lacks %s", name)
		}
	}
}

// --- engine ---

// prepareRig is a server in shadow mode whose Selector is a test function.
type prepareRig struct {
	s       *Server
	key     string
	clock   *prepareFakeClock
	records *testRecordReader

	mu    sync.Mutex
	calls []PrepareAttemptRequest
}

func newPrepareRig(t *testing.T) *prepareRig {
	t.Helper()
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow}.open(t)
	bindPrepareTestCapabilities(t, s, key)
	r := &prepareRig{s: s, key: key, clock: newPrepareFakeClock(), records: newTestRecordReader()}
	s.recordReader, s.prepareClock = r.records, r.clock
	setPrepareSlots(t, s.sessionConfigOptions(key))
	setPrepareMode(t, s, key, PrepareModeShadow, wsconfig.ScopeGlobal)
	return r
}

// bindPrepareTestScratch models the daemon's binding from recorded ancestry.
// Tests for unavailable capabilities deliberately do not call this helper.
func bindPrepareTestScratch(t *testing.T, s *Server, key string) {
	t.Helper()
	root := key
	for {
		entry, found := s.lookupSession(root)
		if !found {
			t.Fatalf("scratch ancestor %q is missing", root)
		}
		if entry.parent == "" {
			break
		}
		root = entry.parent
	}
	if s.fileWrites == nil {
		s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	}
	s.fileWrites.Scratch = wsfs.ScratchBinding{
		CacheRoot:   wstestutil.CanonicalTempDir(t),
		RootReplyID: wsmailbox.ReplyID(root), ReplyID: wsmailbox.ReplyID(key),
	}
}

func bindPrepareTestCapabilities(t *testing.T, s *Server, key string) {
	t.Helper()
	bindPrepareTestScratch(t, s, key)
	if s.conversation == "" {
		s.conversation = wsmailbox.ReplyID(key)
	}
	s.nativeReadsRemoved = true
}

func (r *prepareRig) setCaller(backend, model string) {
	r.records.Set(wsagent.Record{ReplyID: wsmailbox.ReplyID(r.key), WSKey: r.key, Backend: backend, Model: model, Effort: "high"})
}

func (r *prepareRig) selector(run func(ctx context.Context, n int, req PrepareAttemptRequest) (string, error)) {
	r.s.prepareExecutor = func(ctx context.Context, req PrepareAttemptRequest) (string, error) {
		r.mu.Lock()
		r.calls = append(r.calls, req)
		n := len(r.calls)
		r.mu.Unlock()
		return run(ctx, n, req)
	}
}

func (r *prepareRig) steps() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	steps := []string{}
	for _, call := range r.calls {
		steps = append(steps, call.Candidate.Step)
	}
	return steps
}

func (r *prepareRig) raw(ctx context.Context, args map[string]any) response {
	return r.rawAs(ctx, r.key, args)
}

func (r *prepareRig) rawAs(ctx context.Context, key string, args map[string]any) response {
	args["session_key"] = key
	return r.s.callTool(ctx, doRequest(json.RawMessage("1"), prepareTool, args, nil))
}

func (r *prepareRig) parse(t *testing.T, resp response) PrepareResponse {
	t.Helper()
	text := doResponseText(resp)
	var out PrepareResponse
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("reply is not JSON: %v\n%s", err, text)
	}
	checkPrepareResponse(t, out)
	return readPrepareTestPayload(t, out)
}

func (r *prepareRig) call(t *testing.T, args map[string]any) PrepareResponse {
	t.Helper()
	return r.parse(t, r.raw(context.Background(), args))
}

const prepareTestReply = `{"intent_status":"ALLOW","rule_ids":["risk-rubric"],"step_bundle_ids":[],"unlock_tools":["git.status"],"situational_note":"selector-note"}`

func prepareReplies(text string) func(context.Context, int, PrepareAttemptRequest) (string, error) {
	return func(context.Context, int, PrepareAttemptRequest) (string, error) { return text, nil }
}

func TestPrepareEngineTurnAndHistory(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("claude", "claude-self")
	r.selector(prepareReplies(prepareTestReply))
	got := r.call(t, map[string]any{"intent": "first-intent", "step": "first-step"})
	if got.FallbackMode != PrepareFallbackNone || got.SituationalNote != "selector-note" {
		t.Fatalf("resp = %+v", got)
	}
	expectPrepareIDs(t, "rules", prepareRuleIDs(got), "risk-rubric")
	expectPrepareIDs(t, "tools", got.UnlockedTools, "git.status")
	p := mustPreparePalette(t, r.s, r.key)
	if got.RulesVerbatim[0].Text != p.Parts["risk-rubric"].Text || got.SchemasVerbatim[0].DTS != p.Tools["git.status"].DTS {
		t.Fatal("text is not verbatim")
	}
	req := r.calls[0]
	if req.SessionKey != r.key || req.Remaining != DefaultPrepareTimeout || req.MarkStarted == nil || !json.Valid(req.Schema) || req.SystemPrompt != prepareSelectorSystemPrompt {
		t.Fatalf("request = %+v", req)
	}
	for _, want := range []string{"first-intent", "first-step", "risk-rubric", "git.status", "ticket-execution"} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(req.Prompt+req.SystemPrompt, r.key) {
		t.Error("the session key reached the Selector")
	}

	// force_redeliver keeps the history and the unlocked tools.
	got = r.call(t, map[string]any{"intent": "second-intent", "force_redeliver": true})
	if !strings.Contains(r.calls[1].Prompt, "first-intent") || len(got.RulesVerbatim) != 1 || got.Epoch != 0 {
		t.Fatalf("history or redelivery lost: %+v", got)
	}

	// A reset through the store alone, as the restore renderer does it.
	if _, _, err := r.s.sessions.resetPrepareLedger(r.key, "token", false); err != nil {
		t.Fatal(err)
	}
	got = r.call(t, map[string]any{"intent": "third-intent"})
	if prompt := r.calls[2].Prompt; strings.Contains(prompt, "first-intent") || strings.Contains(prompt, "second-intent") {
		t.Fatal("history crossed a compaction")
	}
	if got.Epoch != 1 || len(got.RulesVerbatim) != 1 {
		t.Fatalf("resp after reset = %+v", got)
	}

	// The hook clears it at once.
	if _, _, err := r.s.resetPrepareLedger(r.key, "token-2"); err != nil {
		t.Fatal(err)
	}
	if session := r.s.prepareRunner.sessions[r.key]; session.epoch != 2 || len(session.history) != 0 {
		t.Fatalf("session after the hook = %+v", session)
	}
}

// A reset that commits while the Selector runs wins: the reply and the ledger
// carry the new epoch.
func TestPrepareEngineResetDuringSelection(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) {
		_, _, err := r.s.resetPrepareLedger(r.key, "mid-call")
		return prepareTestReply, err
	})
	got := r.call(t, map[string]any{"intent": "x"})
	ledger := mustPrepareLedger(t, r.s.sessions, r.key)
	if got.Epoch != 1 || ledger.Epoch != 1 || ledger.LastResetToken != "mid-call" || len(ledger.DeliveredSections) != 1 {
		t.Fatalf("epoch %d, ledger %+v", got.Epoch, ledger)
	}
}

func TestPrepareEngineReplyCarriesNoBadge(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.selector(prepareReplies(prepareTestReply))
	call := func(name string, args map[string]any) string {
		args["session_key"] = r.key
		return doResponseText(r.s.callTool(context.Background(), doRequest(json.RawMessage("1"), name, args, nil)))
	}
	call("mailbox.send", map[string]any{"to": "id:" + wsmailbox.ReplyID(r.key), "content": "hello"})
	if text := call("runtime.read", map[string]any{}); !strings.Contains(text, "unread 1") {
		t.Fatalf("precondition: a text reply carries the badge: %s", text)
	}
	r.call(t, map[string]any{"intent": "x"})
}

func TestPrepareEngineRejectsBadCalls(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.selector(prepareReplies(prepareTestReply))
	resp := r.raw(context.Background(), map[string]any{"intent": "  "})
	if result, _ := resp.Result.(map[string]any); result["isError"] != true || len(r.steps()) != 0 {
		t.Fatalf("blank intent: %+v", resp)
	}
}

func TestPrepareEngineChain(t *testing.T) {
	t.Parallel()
	failing := func(context.Context, int, PrepareAttemptRequest) (string, error) { return "", errors.New("quota") }
	for _, tc := range []struct {
		name, backend, model string
		run                  func(context.Context, int, PrepareAttemptRequest) (string, error)
		want                 []string
		fallback             string
		wantRepairSchema     bool
	}{
		{"hosted caller is the last step", "claude", "claude-self", failing,
			[]string{PrepareStepSmall, PrepareStepMedium, PrepareStepCallerSelf}, PrepareFallbackExhausted, false},
		{"no recorded model, no caller step", "claude", "", failing,
			[]string{PrepareStepSmall, PrepareStepMedium}, PrepareFallbackExhausted, false},
		{"one local repair", "claude", "claude-self", func(_ context.Context, n int, _ PrepareAttemptRequest) (string, error) {
			if n == 1 {
				return "not json", nil
			}
			return prepareTestReply, nil
		}, []string{PrepareStepSmall, PrepareStepSmall}, PrepareFallbackNone, true},
		{"repair, then the next candidate", "claude", "claude-self", func(_ context.Context, n int, _ PrepareAttemptRequest) (string, error) {
			switch n {
			case 1:
				return "", fmt.Errorf("pool: %w", wsagent.ErrInvalidJSONResponse)
			case 2:
				return "", wsagent.ErrSchemaViolation
			}
			return prepareTestReply, nil
		}, []string{PrepareStepSmall, PrepareStepSmall, PrepareStepMedium}, PrepareFallbackNone, true},
		{"transport failure is not repaired", "claude", "claude-self", func(_ context.Context, n int, _ PrepareAttemptRequest) (string, error) {
			if n == 1 {
				return "", errors.New("spawn failed")
			}
			return prepareTestReply, nil
		}, []string{PrepareStepSmall, PrepareStepMedium}, PrepareFallbackNone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			r.setCaller(tc.backend, tc.model)
			var requests []PrepareAttemptRequest
			r.selector(func(ctx context.Context, n int, req PrepareAttemptRequest) (string, error) {
				requests = append(requests, req)
				return tc.run(ctx, n, req)
			})
			got := r.call(t, map[string]any{"intent": "x"})
			expectPrepareIDs(t, "steps", r.steps(), tc.want...)
			if got.FallbackMode != tc.fallback {
				t.Fatalf("fallback = %q, want %q", got.FallbackMode, tc.fallback)
			}
			if tc.wantRepairSchema {
				if len(requests) < 2 || !strings.Contains(requests[1].Prompt, string(prepareSelectorSchema)) {
					t.Fatal("repair prompt does not include the Selector JSON Schema")
				}
			}
		})
	}
	t.Run("external caller", func(t *testing.T) {
		t.Parallel()
		r := newPrepareRig(t)
		r.s.observeHarness("test", "claude")
		r.selector(failing)
		r.call(t, map[string]any{"intent": "x"})
		if steps := r.steps(); len(steps) == 0 || slices.Contains(steps, PrepareStepCallerSelf) {
			t.Fatalf("steps = %q", steps)
		}
	})
}

func TestPrepareEngineCallerCancelStops(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("claude", "claude-self")
	ctx, cancel := context.WithCancel(context.Background())
	r.selector(func(attempt context.Context, _ int, _ PrepareAttemptRequest) (string, error) {
		cancel()
		wstestutil.WaitSignal(t, "attempt cancellation", attempt.Done())
		return "", errors.New("transport closed")
	})
	resp := r.raw(ctx, map[string]any{"intent": "x"})
	if result, _ := resp.Result.(map[string]any); result["isError"] != true || doResponseText(resp) != context.Canceled.Error() {
		t.Fatalf("resp = %+v", resp)
	}
	if steps := r.steps(); len(steps) != 1 {
		t.Fatalf("steps after a cancel = %q", steps)
	}
	if ledger := mustPrepareLedger(t, r.s.sessions, r.key); ledger.UpdatedAt != "" {
		t.Fatalf("a canceled call changed the ledger: %+v", ledger)
	}
	if session := r.s.prepareRunner.sessions[r.key]; session.locked || session.refs != 0 {
		t.Fatal("a canceled call kept its turn")
	}
}

// --- deterministic fallback ---

func TestPrepareFallbackDeterministic(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{PrepareFallbackNoPool, PrepareFallbackExhausted} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			if mode == PrepareFallbackExhausted {
				r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) { return "", errors.New("down") })
			}
			got := r.call(t, map[string]any{"intent": "Modify .done/foo.md"})
			block := matchPrepareKeywordRules("Modify .done/foo.md", "", mustPreparePalette(t, r.s, r.key)).Block
			if got.FallbackMode != mode || got.IntentStatus != PrepareIntentBlock || block == nil ||
				!strings.Contains(got.SituationalNote, block.Keyword) || !strings.Contains(got.SituationalNote, block.RuleID) {
				t.Fatalf("resp = %+v", got)
			}
			if len(got.RulesVerbatim) == 0 {
				t.Fatal("the cited rule is missing")
			}

			got = r.call(t, map[string]any{"intent": "do not modify .done tickets"})
			if got.FallbackMode != mode || got.IntentStatus != PrepareIntentAllow {
				t.Fatalf("negated intent: %+v", got)
			}

			// Many matching bundles still unlock only a few tools, and asking
			// again unlocks no more.
			intent := map[string]any{"intent": "review the ticket, commit, release, and delegate the merge", "force_redeliver": true}
			for range 2 {
				got = r.call(t, intent)
				if got.IntentStatus != PrepareIntentAllow || len(got.UnlockedTools) > PrepareFallbackMaxTools || len(got.RulesVerbatim) == 0 {
					t.Fatalf("hint match: %s unlocked %q with %d rules", got.IntentStatus, got.UnlockedTools, len(got.RulesVerbatim))
				}
			}
		})
	}
}

func TestPrepareFallbackDeliversLegacyPendingWithBoundedHints(t *testing.T) {
	t.Parallel()
	p := prepareTestPalette(20, 20)
	ledger := newPrepareLedger(0, "")
	ledger.PendingTools = slices.Clone(p.ToolOrder[:5])
	resp := injectPrepare(t, &ledger, prepareInjection{Palette: p, FallbackMode: PrepareFallbackNoPool, Selection: prepareAllow(nil, p.ToolOrder[5:])})
	expectPrepareIDs(t, "unlocked", resp.UnlockedTools, p.ToolOrder[:5+PrepareFallbackMaxTools]...)
	expectPrepareIDs(t, "deferred", resp.DeferredTools)
}

// Asking again moves on to the tools the cap left out.
func TestPrepareFallbackProgressesPastDeliveredTools(t *testing.T) {
	t.Parallel()
	p := prepareTestPalette(20, 20)
	ledger := newPrepareLedger(0, "")
	in := prepareInjection{Palette: p, FallbackMode: PrepareFallbackNoPool, Selection: prepareAllow(nil, p.ToolOrder)}
	for from := 0; from < 20; from += PrepareFallbackMaxTools {
		resp := injectPrepare(t, &ledger, in)
		expectPrepareIDs(t, "unlocked", resp.UnlockedTools, p.ToolOrder[from:min(from+PrepareFallbackMaxTools, 20)]...)
	}
	expectPrepareIDs(t, "nothing left", injectPrepare(t, &ledger, in).UnlockedTools)
}

func TestPrepareFallbackMatchesSpelledOutIDs(t *testing.T) {
	t.Parallel()
	p := prepareTestPalette(0, 0, [2]string{"alpha#beta-gamma", "x"}, [2]string{"alpha#other", "x"})
	p.addPart("chunky", strings.Repeat(strings.Repeat("w ", 1000)+"\n\n", 4))
	out := deterministicPrepareSelection("Beta gamma of ALPHA", "chunky", p, prepareKeywordMatch{})
	expectPrepareIDs(t, "rules", out.RuleIDs, "alpha#beta-gamma", "chunky")
	if out = deterministicPrepareSelection("nothing", "", p, prepareKeywordMatch{}); out.IntentStatus != PrepareIntentAllow || len(out.RuleIDs) != 0 {
		t.Fatalf("unmatched intent: %+v", out)
	}
}

// --- budget clamp ---

func TestPrepareClampToClientCap(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, backend, timeout string
		want                   time.Duration
		notice                 []string // tokens of the notice; nil for none
	}{
		{"default on a 180s cap", "agy", "", 170 * time.Second, []string{"180s", "170s"}},
		{"300s on a 180s cap", "agy", "300", 170 * time.Second, []string{"180s", "170s", "300s"}},
		{"120s on a 180s cap", "agy", "120", 120 * time.Second, nil},
		{"600s on a 600s cap", "codex", "600", 590 * time.Second, []string{"600s", "590s"}},
		{"default on a 600s cap", "codex", "", 180 * time.Second, nil},
		{"backend without a cap", "fixture", "600", 600 * time.Second, nil},
		{"unidentified caller", "", "600", 600 * time.Second, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			if tc.backend != "" {
				r.setCaller(tc.backend, "")
			}
			if tc.timeout != "" {
				setPrepareConfig(t, r.s, r.key, wsconfig.ItemPrepareTimeoutSec, tc.timeout)
			}
			budget, notice := r.s.prepareBudget(r.key, r.s.resolvePrepareCaller(r.key))
			if budget != tc.want || (notice != "") != (tc.notice != nil) {
				t.Fatalf("budget = %s, notice %q", budget, notice)
			}
			for _, token := range tc.notice {
				if !strings.Contains(notice, token) {
					t.Errorf("notice %q lacks %s", notice, token)
				}
			}
		})
	}
}

func TestPrepareClampAloneKeepsSelectorAnswer(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("claude", "claude-self")
	setPrepareConfig(t, r.s, r.key, wsconfig.ItemPrepareTimeoutSec, "600")
	setPrepareMode(t, r.s, r.key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	r.selector(prepareReplies(prepareTestReply))
	got := r.call(t, map[string]any{"intent": "x"})
	if got.FallbackMode != PrepareFallbackNone || r.calls[0].Remaining != 590*time.Second {
		t.Fatalf("fallback %q with %s", got.FallbackMode, r.calls[0].Remaining)
	}
	lines := strings.Split(got.SituationalNote, "\n")
	if len(lines) != 2 || lines[0] != "selector-note" || !strings.Contains(lines[1], "590s") {
		t.Fatalf("note order = %q", lines)
	}

	r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) { return "", errors.New("down") })
	got = r.call(t, map[string]any{"intent": "Modify .done/foo.md"})
	lines = strings.Split(got.SituationalNote, "\n")
	if got.IntentStatus != PrepareIntentBlock || len(lines) < 2 || !strings.Contains(lines[0], ".done") || !strings.Contains(lines[1], "590s") {
		t.Fatalf("BLOCK note order = %q", lines)
	}
}

func TestPrepareClampCallerLookupFailure(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.s.recordReader = nil // the lookup now needs a daemon, and none runs
	if _, _, err := r.s.callerRecord(r.key); err == nil {
		t.Fatal("precondition: the caller lookup fails")
	}
	r.selector(prepareReplies(prepareTestReply))
	setPrepareConfig(t, r.s, r.key, wsconfig.ItemPrepareTimeoutSec, "600")
	got := r.call(t, map[string]any{"intent": "x"})
	lines := strings.Split(got.SituationalNote, "\n")
	if len(lines) != 2 || lines[0] != "selector-note" || !strings.Contains(lines[1], "600s") || r.calls[0].Remaining != 600*time.Second {
		t.Fatalf("note %q, budget %s", lines, r.calls[0].Remaining)
	}

	r.s.recordHarness("test", "agy")
	if budget, _ := r.s.prepareBudget(r.key, r.s.resolvePrepareCaller(r.key)); budget != 170*time.Second {
		t.Fatalf("budget with a detected harness = %s", budget)
	}
}

func TestPrepareClampExhaustionStaysInBudget(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("agy", "")
	started := make(chan struct{})
	r.selector(func(ctx context.Context, _ int, req PrepareAttemptRequest) (string, error) {
		req.MarkStarted()
		close(started)
		<-ctx.Done()
		return "", context.Cause(ctx)
	})
	begin := r.clock.Now()
	result, done := r.start(map[string]any{"intent": "x"})
	wstestutil.WaitSignalOr(t, "selector start", started, result)
	r.clock.Advance(170 * time.Second)
	wstestutil.WaitSignal(t, "fallback reply", done)
	got := r.parse(t, <-result)
	if got.FallbackMode != PrepareFallbackExhausted || !strings.Contains(got.SituationalNote, "170s") || r.clock.Now().Sub(begin) != 170*time.Second {
		t.Fatalf("resp = %+v", got)
	}
	if steps := r.steps(); len(steps) != 1 {
		t.Fatalf("steps = %q", steps)
	}
}

// start runs a call in the background. done closes once result holds it.
func (r *prepareRig) start(args map[string]any) (result chan response, done chan struct{}) {
	return r.startAs(context.Background(), r.key, args)
}

func (r *prepareRig) startAs(ctx context.Context, key string, args map[string]any) (result chan response, done chan struct{}) {
	result, done = make(chan response, 1), make(chan struct{})
	go func() {
		defer close(done)
		result <- r.rawAs(ctx, key, args)
	}()
	return result, done
}

// Two calls share one session. The second gets only what its own deadline has
// left after the wait, and no Selector run at all when nothing is left.
func TestPrepareConcurrentCallsShareTheDeadline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		wait     time.Duration
		finish   bool // the first call ends by itself after wait
		fallback string
	}{
		{"wait shortens the budget", 50 * time.Second, true, PrepareFallbackNone},
		{"wait spends the budget", 170 * time.Second, false, PrepareFallbackExhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			r.setCaller("agy", "")
			started, finish := make(chan struct{}), make(chan struct{})
			r.selector(func(ctx context.Context, n int, req PrepareAttemptRequest) (string, error) {
				req.MarkStarted()
				if n > 1 {
					return prepareTestReply, nil
				}
				close(started)
				select {
				case <-finish:
					return prepareTestReply, nil
				case <-ctx.Done():
					return "", context.Cause(ctx)
				}
			})
			firstResult, firstDone := r.start(map[string]any{"intent": "first"})
			wstestutil.WaitSignalOr(t, "first selector start", started, firstResult)
			timers := r.clock.activeTimers()
			secondResult, secondDone := r.start(map[string]any{"intent": "second"})
			waitPrepareWaiters(t, r.s.prepareTurns(), r.key, 1)
			wstestutil.Wait(t, "queue timer", func() (bool, string) { return r.clock.activeTimers() > timers, "" })
			r.clock.Advance(tc.wait)
			if tc.finish {
				close(finish)
			}
			wstestutil.WaitSignal(t, "first reply", firstDone)
			wstestutil.WaitSignal(t, "second reply", secondDone)
			r.parse(t, <-firstResult)
			second := r.parse(t, <-secondResult)
			if second.FallbackMode != tc.fallback {
				t.Fatalf("second fallback = %q, want %q", second.FallbackMode, tc.fallback)
			}
			var served []PrepareAttemptRequest
			for _, call := range r.calls {
				if strings.Contains(call.Prompt, "\nIntent:\nsecond\n") {
					served = append(served, call)
				}
			}
			if !tc.finish {
				if len(served) != 0 {
					t.Fatalf("the Selector ran with no time left: %d calls", len(served))
				}
				return
			}
			if len(served) != 1 || served[0].Remaining != 120*time.Second || !strings.Contains(served[0].Prompt, "first") {
				t.Fatalf("second call = %+v", served)
			}
		})
	}
}

// --- selector lanes ---

func mustAcquireLane(t *testing.T, r *PrepareRunner, clock PrepareClock) int {
	t.Helper()
	lane, err := r.acquireLane(context.Background(), clock, clock.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return lane
}

func waitLaneWaiters(t *testing.T, r *PrepareRunner, want int) {
	t.Helper()
	wstestutil.Wait(t, "calls queued for a lane", func() (bool, string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.laneWaiters) == want, fmt.Sprintf("%d queued, want %d", len(r.laneWaiters), want)
	})
}

func expectLanesFree(t *testing.T, r *PrepareRunner) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.Contains(r.lanes, true) || len(r.laneWaiters) != 0 {
		t.Fatalf("lanes held %v, %d waiters", r.lanes, len(r.laneWaiters))
	}
}

func TestPrepareRunnerLanesAreBoundedAndFair(t *testing.T) {
	t.Parallel()
	r, clock := NewPrepareRunner(), newPrepareFakeClock()
	for want := 1; want <= prepareSelectorMaxLanes; want++ {
		if lane := mustAcquireLane(t, r, clock); lane != want {
			t.Fatalf("lane = %d, want %d", lane, want)
		}
	}
	var granted [2]chan int
	for i := range granted {
		granted[i] = make(chan int, 1)
		go func() {
			lane, err := r.acquireLane(context.Background(), clock, clock.Now().Add(time.Hour))
			if err != nil {
				t.Error(err)
			}
			granted[i] <- lane
		}()
		waitLaneWaiters(t, r, i+1)
	}
	for i, lane := range []int{3, 1} {
		r.releaseLane(lane)
		if got := <-granted[i]; got != lane {
			t.Fatalf("waiter %d got lane %d, want %d", i, got, lane)
		}
	}
	r.releaseLane(2)
	if lane := mustAcquireLane(t, r, clock); lane != 2 {
		t.Fatalf("reused lane = %d", lane)
	}
	for lane := 1; lane <= prepareSelectorMaxLanes; lane++ {
		r.releaseLane(lane)
	}
	expectLanesFree(t, r)
	if _, err := r.acquireLane(context.Background(), clock, clock.Now()); !errors.Is(err, errPrepareLaneDeadline) {
		t.Fatalf("spent deadline: %v", err)
	}
}

// prepareHookClock runs onTimer once a call is queued and about to wait.
type prepareHookClock struct {
	*prepareFakeClock
	onTimer func()
}

func (c prepareHookClock) NewTimer(d time.Duration) PrepareTimer {
	c.onTimer()
	return c.prepareFakeClock.NewTimer(d)
}

// The lane arrives and the caller leaves before the wait begins, so select may
// take either. No lane is lost whichever it takes.
func TestPrepareRunnerLaneHandoffRacesCancel(t *testing.T) {
	t.Parallel()
	r, clock := NewPrepareRunner(), newPrepareFakeClock()
	r.laneCap = 1
	for range 100 {
		held := mustAcquireLane(t, r, clock)
		ctx, cancel := context.WithCancel(context.Background())
		lane, err := r.acquireLane(ctx, prepareHookClock{clock, func() {
			r.releaseLane(held)
			cancel()
		}}, clock.Now().Add(time.Hour))
		if err == nil {
			r.releaseLane(lane)
		} else if !errors.Is(err, context.Canceled) || lane != 0 {
			t.Fatalf("lane %d, %v", lane, err)
		}
		expectLanesFree(t, r)
	}
}

// addSession mints an unrelated session with the same Selector chain.
func (r *prepareRig) addSession(t *testing.T) string {
	t.Helper()
	key, err := r.s.sessions.mint(r.s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	r.records.Set(wsagent.Record{ReplyID: wsmailbox.ReplyID(key), WSKey: key, Backend: "claude"})
	return key
}

// Session A holds its Selector turn past the startup cap while session B runs
// one from start to end on the same candidate, both on the real pool.
func TestPrepareConcurrentSessionsUseTheirOwnLanes(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.clock.now = time.Now() // the pool reads the real clock
	r.setCaller("claude", "")
	other := r.addSession(t)
	entered, release := make(chan struct{}), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	backend := &dynamicRouterFakeBackend{replyFn: func(prompt string) (string, error) {
		if strings.Contains(prompt, "\nIntent:\nslow\n") {
			close(entered)
			<-release
		}
		return `{"intent_status":"ALLOW","flow_overview":"","current_step":"","rule_ids":[],"step_bundle_ids":[],"unlock_tools":[],"note_keys":[],"rationale_queries":[],"situational_note":""}`, nil
	}}
	pool := wsagent.NewEphemeralPool(wsagent.EphemeralPoolOptions{
		Backends:    map[string]wsagent.Backend{wsagent.BackendClaude: backend},
		ScratchRoot: t.TempDir(), SweepInterval: -1,
	})
	t.Cleanup(func() { free(); _ = pool.Close() })
	r.s.ephemeralPool = pool
	r.selector(func(ctx context.Context, _ int, req PrepareAttemptRequest) (string, error) {
		if req.SessionKey == r.key {
			req.MarkStarted() // the fake model reports no activity before its reply
		}
		return r.s.executePrepareAttempt(ctx, req)
	})

	slow, slowDone := r.start(map[string]any{"intent": "slow"})
	wstestutil.WaitSignalOr(t, "slow turn", entered, slow)
	r.clock.Advance(DefaultPrepareStartupCap + time.Second)
	quick, quickDone := r.startAs(context.Background(), other, map[string]any{"intent": "quick"})
	wstestutil.WaitSignal(t, "quick reply during the slow turn", quickDone)
	free()
	wstestutil.WaitSignal(t, "slow reply", slowDone)
	for _, result := range []chan response{slow, quick} {
		if got := r.parse(t, <-result); got.FallbackMode != PrepareFallbackNone {
			t.Fatalf("resp = %+v", got)
		}
	}
	expectPrepareIDs(t, "steps", r.steps(), PrepareStepSmall, PrepareStepSmall)
	if a, b := r.calls[0], r.calls[1]; a.Lane == "" || b.Lane == "" || a.Lane == b.Lane || a.Candidate != b.Candidate {
		t.Fatalf("lanes %q and %q for %+v and %+v", a.Lane, b.Lane, a.Candidate, b.Candidate)
	}
	if pool.SlotCount() != 2 {
		t.Fatalf("%d pool slots", pool.SlotCount())
	}
	expectLanesFree(t, r.s.prepareTurns())
}

func TestPrepareLaneWaitSparesTheStartupCap(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("claude", "")
	other := r.addSession(t)
	runner := r.s.prepareTurns()
	runner.laneCap = 1
	entered, release := make(chan struct{}), make(chan struct{})
	r.selector(func(_ context.Context, n int, req PrepareAttemptRequest) (string, error) {
		if n == 1 {
			req.MarkStarted()
			close(entered)
			<-release
		}
		return prepareTestReply, nil
	})
	first, firstDone := r.start(map[string]any{"intent": "first"})
	wstestutil.WaitSignalOr(t, "first selector start", entered, first)
	timers := r.clock.activeTimers()
	second, secondDone := r.startAs(context.Background(), other, map[string]any{"intent": "second"})
	waitLaneWaiters(t, runner, 1)
	wstestutil.Wait(t, "lane timer", func() (bool, string) { return r.clock.activeTimers() > timers, "" })
	wait := DefaultPrepareStartupCap + time.Second
	r.clock.Advance(wait)
	waitLaneWaiters(t, runner, 1)
	if steps := r.steps(); len(steps) != 1 {
		t.Fatalf("steps while the lane is held = %q", steps)
	}
	close(release)
	wstestutil.WaitSignal(t, "first reply", firstDone)
	wstestutil.WaitSignal(t, "second reply", secondDone)
	for _, result := range []chan response{first, second} {
		if got := r.parse(t, <-result); got.FallbackMode != PrepareFallbackNone {
			t.Fatalf("resp = %+v", got)
		}
	}
	expectPrepareIDs(t, "steps", r.steps(), PrepareStepSmall, PrepareStepSmall)
	if call := r.calls[1]; call.SessionKey != other || call.Lane != r.calls[0].Lane || call.Remaining != DefaultPrepareTimeout-wait {
		t.Fatalf("second call = %+v", call)
	}
	expectLanesFree(t, runner)
}

func TestPrepareLaneWaitEnds(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	r.setCaller("claude", "")
	r.selector(prepareReplies(prepareTestReply))
	runner := r.s.prepareTurns()
	runner.laneCap = 1
	held := mustAcquireLane(t, runner, r.clock)
	wait := func(ctx context.Context, end func()) response {
		result, done := r.startAs(ctx, r.key, map[string]any{"intent": "x"})
		waitLaneWaiters(t, runner, 1)
		wstestutil.Wait(t, "lane timer", func() (bool, string) { return r.clock.activeTimers() == 1, "" })
		end()
		wstestutil.WaitSignal(t, "reply", done)
		waitLaneWaiters(t, runner, 0)
		return <-result
	}
	ctx, cancel := context.WithCancel(context.Background())
	resp := wait(ctx, cancel)
	if result, _ := resp.Result.(map[string]any); result["isError"] != true || doResponseText(resp) != context.Canceled.Error() {
		t.Fatalf("cancel: %+v", resp)
	}
	if ledger := mustPrepareLedger(t, r.s.sessions, r.key); ledger.UpdatedAt != "" {
		t.Fatalf("a canceled call changed the ledger: %+v", ledger)
	}
	got := r.parse(t, wait(context.Background(), func() { r.clock.Advance(DefaultPrepareTimeout) }))
	if got.FallbackMode != PrepareFallbackExhausted || len(r.steps()) != 0 {
		t.Fatalf("deadline: fallback %q after %q", got.FallbackMode, r.steps())
	}

	runner.releaseLane(held)
	expectLanesFree(t, runner)
	if got := r.call(t, map[string]any{"intent": "x"}); got.FallbackMode != PrepareFallbackNone {
		t.Fatalf("after the lane is free: %+v", got)
	}
	expectLanesFree(t, runner)
}

// --- production wiring ---

func TestPrepareEngineRunsOnEphemeralPool(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	backend := &dynamicRouterFakeBackend{replyFn: func(string) (string, error) {
		return `{"intent_status":"ALLOW","flow_overview":"","current_step":"","rule_ids":["risk-rubric"],"step_bundle_ids":[],"unlock_tools":[],"note_keys":[],"rationale_queries":[],"situational_note":"pool-note"}`, nil
	}}
	pool := wsagent.NewEphemeralPool(wsagent.EphemeralPoolOptions{
		Backends:    map[string]wsagent.Backend{wsagent.BackendClaude: backend},
		ScratchRoot: t.TempDir(), SweepInterval: -1,
	})
	t.Cleanup(func() { _ = pool.Close() })
	r.s.ephemeralPool, r.s.prepareClock = pool, nil
	r.setCaller("claude", "")
	for range 2 {
		got := r.call(t, map[string]any{"intent": "x"})
		if got.FallbackMode != PrepareFallbackNone || got.SituationalNote != "pool-note" {
			t.Fatalf("resp = %+v", got)
		}
	}
	if backend.startCount() != 2 {
		t.Fatalf("%d processes for 2 one-shot calls", backend.startCount())
	}
	calls := pool.CallLog().List("").Calls
	if len(calls) != 2 || calls[0].Role != "prepare-selector" || calls[0].Tier != PrepareStepSmall || calls[0].Session != wsmailbox.ReplyID(r.key) || calls[0].Model != "claude-small" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestPrepareRunnerSharedAcrossServers(t *testing.T) {
	t.Parallel()
	shared := NewPrepareRunner()
	open := func() *Server {
		s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Env: parallelMailboxEnv(t), PrepareRunner: shared})
		t.Cleanup(s.Close)
		return s
	}
	if a, b := open(), open(); a.prepareTurns() != shared || b.prepareTurns() != shared {
		t.Fatal("servers do not share the runner")
	}
	turn := mustAcquirePrepare(t, shared, newPrepareFakeClock(), "k")
	turn.record(1, "old")
	open().onPrepareReset("k", 2)
	if history := turn.begin(2); len(history) != 0 {
		t.Fatalf("history = %q", history)
	}
}

func TestPrepareVisibilityMemoIsBounded(t *testing.T) {
	t.Parallel()
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow}.open(t)
	bindPrepareTestCapabilities(t, s, key)
	setPrepareMode(t, s, key, PrepareModeShadow, wsconfig.ScopeGlobal)
	s.codeCatalog.mu.Lock()
	s.codeCatalog.prepareModes = map[string]prepareModeMemo{}
	for i := range prepareModeMemoMax {
		s.codeCatalog.prepareModes[fmt.Sprint("stale-", i)] = prepareModeMemo{}
	}
	s.codeCatalog.mu.Unlock()
	for range 2 {
		if !s.prepareListed(key) {
			t.Fatal("prepare is not listed")
		}
		if n := len(s.codeCatalog.prepareModes); n > prepareModeMemoMax || n == 0 {
			t.Fatalf("memo holds %d entries", n)
		}
	}
}

// readPrepareTestPayload reads the real spill and reconstructs its content for
// existing verbatim/dedup assertions. It parses fences independently of the
// renderer and checks metadata against the actual persisted bytes.
func readPrepareTestPayload(t *testing.T, resp PrepareResponse) PrepareResponse {
	t.Helper()
	if resp.PayloadPath == "" {
		return resp
	}
	data, err := os.ReadFile(resp.PayloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != resp.PayloadBytes || strings.Count(string(data), "\n") != resp.PayloadLines || !utf8.Valid(data) {
		t.Fatal("manifest does not describe the persisted UTF-8 payload")
	}
	var sections []string
	text := string(data)
	for text != "" {
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		if strings.HasPrefix(line, "## ") {
			sections = append(sections, strings.TrimPrefix(line, "## "))
		}
		if !strings.HasPrefix(line, "### ") {
			continue
		}
		kind, identity, ok := strings.Cut(strings.TrimPrefix(line, "### "), ": ")
		if !ok || !strings.HasPrefix(text, "\n") {
			t.Fatalf("malformed payload heading: %q", line)
		}
		fence, body, ok := strings.Cut(text[1:], "\n")
		if !ok || len(fence) < 3 || strings.Trim(fence, "`") != "" {
			t.Fatal("invalid payload fence")
		}
		content, after, ok := strings.Cut(body, "\n"+fence+"\n")
		if !ok {
			t.Fatal("unclosed payload fence")
		}
		text = after
		var id string
		if kind != "Note" {
			if err := json.Unmarshal([]byte(identity), &id); err != nil {
				t.Fatal(err)
			}
		}
		switch kind {
		case "Rule":
			resp.RulesVerbatim = append(resp.RulesVerbatim, PrepareRuleVerbatim{ID: id, Text: content})
		case "Schema":
			resp.SchemasVerbatim = append(resp.SchemasVerbatim, PrepareSchemaVerbatim{Tool: id, DTS: content})
		case "Note":
			var id []string
			if err := json.Unmarshal([]byte(identity), &id); err != nil || len(id) != 2 {
				t.Fatalf("invalid note identity: %s", identity)
			}
			resp.Notes = append(resp.Notes, PrepareNoteItem{Layer: id[0], Key: id[1], Value: content})
		case "Rationale":
			resp.Rationale = append(resp.Rationale, PrepareRationaleItem{Commit: id, Summary: content})
		default:
			t.Fatalf("unknown payload item: %s", kind)
		}
	}
	if !slices.Equal(sections, resp.PayloadSections) {
		t.Fatalf("sections %v, want %v", sections, resp.PayloadSections)
	}
	schemas := []string{}
	for _, schema := range resp.SchemasVerbatim {
		schemas = append(schemas, schema.Tool)
	}
	expectPrepareIDs(t, "persisted schemas", schemas, resp.UnlockedTools...)
	return resp
}
