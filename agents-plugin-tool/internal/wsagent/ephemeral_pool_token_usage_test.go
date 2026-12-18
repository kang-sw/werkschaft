package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func tokenUsageBackend(events ...Event) Backend {
	return &fakeEphemeralBackend{newProc: func(_ StartSpec, id int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(id, true)
		p.onSend = func(p *fakeEphemeralProcess, _ string) {
			// The script fits in the fake's buffer. Serialize it with Close
			// in case the caller's wait budget expires during Send.
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.closed {
				return
			}
			for _, ev := range events {
				p.events <- ev
			}
		}
		return p
	}}
}

func TestEphemeralPoolTokenUsageTerminalOutcomes(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	schema := json.RawMessage(`{"type":"object","required":["answer"]}`)
	turnErr := errors.New("model failed")
	for _, tc := range []struct {
		name    string
		schema  json.RawMessage
		reply   string
		status  EphemeralCallStatus
		wantErr error
	}{
		{"plain", nil, "done", EphemeralStatusSucceeded, nil},
		{"schema", schema, `{"answer":"done"}`, EphemeralStatusSucceeded, nil},
		{"rejected", schema, `{"other":"done"}`, EphemeralStatusFailed, ErrSchemaViolation},
		{"failed", nil, "", EphemeralStatusFailed, turnErr},
		{"inference_timeout", nil, "", EphemeralStatusTimedOut, ErrInferenceTimeout},
		{"cancelled", nil, "", EphemeralStatusCancelled, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			req := EphemeralRequest{
				Acquire:        AcquireSpec{Harness: BackendCodex, AccountSlotID: "default", Model: " slot "},
				Prompt:         "question",
				ResponseSchema: tc.schema,
				Attribution:    EphemeralAttribution{Session: "caller"},
			}
			events := []Event{
				{SessionID: "native", TokenUsages: []TokenUsageDelta{
					{Model: " alpha ", Input: 10, Output: 2, CacheRead: 4, CacheWrite: 1,
						Harness: BackendClaude, AccountKey: "foreign", ProjectRoot: "project",
						EventID: "event", ReplyID: "reply", RootReplyID: "root", ParentID: "parent", AgentID: "agent"},
					{Model: "beta", Input: 5, Output: 6},
				}},
				{TokenUsages: []TokenUsageDelta{
					{Model: "alpha", Input: 3, Output: -1, CacheRead: 7, CacheWrite: 2},
					{Model: "  ", CacheWrite: 8},
					{Model: "unused"},
				}},
			}
			switch tc.wantErr {
			case ErrInferenceTimeout, context.Canceled:
				req.InferenceTimeout = time.Minute
				events = append(events, Event{ModelContent: true})
			case turnErr:
				events = append(events, Event{TurnEnd: true, TurnErrorVal: turnErr})
			default:
				events = append(events, Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: tc.reply, Final: true}, TurnEnd: true})
			}

			var mu sync.Mutex
			var got []TokenUsageDelta
			pool := NewEphemeralPool(EphemeralPoolOptions{
				Backends:    map[string]Backend{BackendCodex: tokenUsageBackend(events...)},
				ScratchRoot: t.TempDir(), SweepInterval: -1,
				Now:                func() time.Time { return now },
				ResolveAccountSlot: func(string, string) (string, error) { return "", nil },
				OnTokenUsage: func(d TokenUsageDelta) {
					mu.Lock()
					got = append(got, d)
					mu.Unlock()
				},
			})
			// Only ModelContent arms the inference timer. Both earlier usage
			// events have been consumed before we cancel or fire it.
			pool.newPhaseTimer = func(d time.Duration) ephemeralPhaseTimer {
				timer := &fakeEphemeralPhaseTimer{duration: d, ch: make(chan time.Time, 1)}
				if tc.wantErr == context.Canceled {
					cancel()
				} else {
					timer.fire()
				}
				return timer
			}
			reply, err := pool.Execute(ctx, req)
			if !errors.Is(err, tc.wantErr) || (err == nil && reply != tc.reply) {
				t.Errorf("Execute = (%q, %v), want error %v", reply, err, tc.wantErr)
			}

			want := []TokenUsageDelta{
				{At: now, Harness: BackendCodex, Model: "alpha", Input: 13, Output: 2, CacheRead: 11, CacheWrite: 3},
				{At: now, Harness: BackendCodex, Model: "beta", Input: 5, Output: 6},
				{At: now, Harness: BackendCodex, Model: "slot", CacheWrite: 8},
			}
			mu.Lock()
			if len(got) != len(want) {
				t.Errorf("callbacks at Execute return = %+v, want %d", got, len(want))
			}
			mu.Unlock()
			// Close joins asynchronous timeout/cancellation recovery.
			if err := pool.Close(); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) {
				t.Fatalf("callbacks after cleanup = %+v, want %d", got, len(want))
			}
			for _, d := range want {
				if !slices.Contains(got, d) {
					t.Errorf("missing isolated delta %+v in %+v", d, got)
				}
			}
			calls := pool.CallLog().List("caller").Calls
			total := EphemeralCallUsage{Input: 18, Output: 8, CacheRead: 11, CacheWrite: 11}
			if len(calls) != 1 || calls[0].Status != tc.status || calls[0].Usage == nil || *calls[0].Usage != total ||
				calls[0].Flags.Rejected != (tc.wantErr == ErrSchemaViolation) {
				t.Fatalf("audit = %+v, want %s with usage %+v", calls, tc.status, total)
			}
		})
	}
}

func TestEphemeralPoolTokenUsagePiRPCHookSanitizesAndDeliversExactlyOnce(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	observed := time.UnixMilli(1700000000123)
	total := 0.00001126
	costInput := 0.0001776
	costOutput := 0.000009
	costRead := 0.00003072
	costWrite := 0.0
	providerTrue := true
	providerFalse := false
	zero := 0.0
	events := []Event{
		{TokenUsages: []TokenUsageDelta{
			{
				Provider: "", EventKind: piUsageEventMessage, Harness: "foreign", AccountKey: "foreign-account",
				ProjectRoot: "/foreign/project", ReplyID: "foreign-reply", RootReplyID: "foreign-root",
				AgentID: "foreign-agent", ParentID: "foreign-parent", EventID: "sha256:message",
				At: observed, Model: "", Input: 296, Output: 3, CacheRead: 256, CacheWrite: 0,
				Cost: wsmeta.ReportedCost{Total: &total, Input: &costInput, Output: &costOutput, CacheRead: &costRead, CacheWrite: &costWrite, TotalFromProvider: &providerTrue},
			},
			{
				Provider: "openrouter", EventKind: piUsageEventCompaction, Harness: "foreign", AccountKey: "foreign-account",
				ProjectRoot: "/foreign/project2", ReplyID: "foreign-reply2", RootReplyID: "foreign-root2",
				AgentID: "foreign-agent2", ParentID: "foreign-parent2", EventID: "sha256:compaction",
				Model: "custom/compaction-model", Input: 0, Output: 0, CacheRead: 0, CacheWrite: 0,
				Cost: wsmeta.ReportedCost{Total: &zero, TotalFromProvider: &providerFalse},
			},
		}},
		{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}, TurnEnd: true},
	}
	dir := t.TempDir()
	var mu sync.Mutex
	var got []TokenUsageDelta
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:    map[string]Backend{BackendPiRPC: tokenUsageBackend(events...)},
		ScratchRoot: dir, SweepInterval: -1,
		Now:                func() time.Time { return now },
		ResolveAccountSlot: func(string, string) (string, error) { return dir, nil },
		OnTokenUsage: func(d TokenUsageDelta) {
			mu.Lock()
			got = append(got, d)
			mu.Unlock()
		},
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	reply, err := pool.Execute(ctx, EphemeralRequest{
		Acquire:     AcquireSpec{Harness: BackendPiRPC, AccountSlotID: "client-a", Model: " slot-model ", Provider: " openrouter "},
		Prompt:      "question",
		Attribution: EphemeralAttribution{Session: "caller"},
	})
	if err != nil || reply != "done" {
		t.Fatalf("Execute = (%q, %v), want done", reply, err)
	}
	if closeErr := pool.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("callbacks = %+v, want exactly 2 (message + compaction, no aggregate)", got)
	}
	firstCost := wsmeta.ReportedCost{Total: &total, Input: &costInput, Output: &costOutput, CacheRead: &costRead, CacheWrite: &costWrite, TotalFromProvider: &providerTrue}
	wantFirst := TokenUsageDelta{
		Provider: "openrouter", EventKind: piUsageEventMessage, Cost: firstCost,
		At: observed, Harness: BackendPiRPC, AccountKey: "client-a", Model: "slot-model",
		Input: 296, Output: 3, CacheRead: 256, CacheWrite: 0, EventID: "sha256:message", SourceEventTokenUsage: true,
	}
	if !reflect.DeepEqual(got[0], wantFirst) {
		t.Fatalf("first callback = %+v, want %+v", got[0], wantFirst)
	}
	secondCost := wsmeta.ReportedCost{Total: &zero, TotalFromProvider: &providerFalse}
	wantSecond := TokenUsageDelta{
		Provider: "openrouter", EventKind: piUsageEventCompaction, Cost: secondCost,
		At: now, Harness: BackendPiRPC, AccountKey: "client-a", Model: "custom/compaction-model",
		EventID: "sha256:compaction", SourceEventTokenUsage: true,
	}
	if !reflect.DeepEqual(got[1], wantSecond) {
		t.Fatalf("second callback = %+v, want %+v", got[1], wantSecond)
	}
	calls := pool.CallLog().List("caller").Calls
	wantUsage := EphemeralCallUsage{Input: 296, Output: 3, CacheRead: 256}
	if len(calls) != 1 || calls[0].Status != EphemeralStatusSucceeded || calls[0].Usage == nil || *calls[0].Usage != wantUsage {
		t.Fatalf("audit calls = %+v, want one succeeded call with usage %+v", calls, wantUsage)
	}
}

type ephemeralPiStreamChild struct {
	proc    *pirpcProcess
	onWrite func([]byte)
}

func (c *ephemeralPiStreamChild) name() string { return "pi-ephemeral-stream-stub" }
func (c *ephemeralPiStreamChild) write(line []byte) error {
	if c.onWrite != nil {
		c.onWrite(line)
	}
	return nil
}
func (c *ephemeralPiStreamChild) kill() {}
func (c *ephemeralPiStreamChild) stop(<-chan struct{}) {
	if c.proc != nil {
		c.proc.streamProcess.finish(nil)
	}
}

type ephemeralFixedBackend struct{ proc Process }

func (b ephemeralFixedBackend) Start(context.Context, StartSpec) (Process, error) {
	return b.proc, nil
}

func TestEphemeralPoolTokenUsagePiRPCDegenerationDrainsQueuedUsage(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	observed := time.UnixMilli(1700000001234)
	total := 0.00001126
	costInput := 0.0001776
	costOutput := 0.000009
	costRead := 0.00003072
	costWrite := 0.0
	providerTrue := true
	failed := strings.Repeat("failed-ephemeral-payload ", 128)
	messageEnd := degenerationLine(t, map[string]any{
		"type": "message_end",
		"message": map[string]any{
			"role": "assistant", "responseId": "gen-ephemeral-degen",
			"provider": "openrouter", "model": "deepseek/deepseek-v4.1-flash-1214",
			"timestamp": 1700000001234, "stopReason": "aborted", "errorMessage": "Request aborted",
			"content": []map[string]string{{"type": "text", "text": failed}},
			"usage": map[string]any{
				"input": 296, "output": 3, "cacheRead": 256, "cacheWrite": 0, "totalTokens": 555,
				"cost": map[string]any{
					"input": costInput, "output": costOutput, "cacheRead": costRead, "cacheWrite": costWrite,
					"total": total, "totalFromProvider": true,
				},
			},
		},
	})
	for _, settlement := range []bool{false, true} {
		name := "no_settlement"
		if settlement {
			name = "with_settlement"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			m := newPiRPCMapper("pi-ephemeral-degen", "", true)
			m.provider = "openrouter"
			m.model = "deepseek/deepseek-v4.1-flash-1214"
			proc := &pirpcProcess{streamProcess: newStreamProcess(m, pirpcProtocol{}), m: m, epoch: "test"}
			child := &ephemeralPiStreamChild{proc: proc}
			var fed sync.Once
			child.onWrite = func(line []byte) {
				var req struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(line, &req) != nil || req.ID == "" {
					return
				}
				fed.Do(func() {
					proc.feed([]byte(`{"type":"agent_start"}`), 0, false)
					proc.feed([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), 0, false)
					proc.feed(degenerationUpdate(t, "text_delta", strings.Repeat("و", 2048)), 0, false)
					proc.feed(messageEnd, 0, false)
					if settlement {
						proc.feed([]byte(`{"type":"agent_settled","aborted":true}`), 0, false)
					}
				})
				proc.answer(req.ID, controlAnswer{ok: true})
			}
			proc.child = child
			var mu sync.Mutex
			var got []TokenUsageDelta
			pool := NewEphemeralPool(EphemeralPoolOptions{
				Backends:    map[string]Backend{BackendPiRPC: ephemeralFixedBackend{proc: proc}},
				ScratchRoot: dir, SweepInterval: -1,
				Now:                func() time.Time { return now },
				ResolveAccountSlot: func(string, string) (string, error) { return dir, nil },
				OnTokenUsage: func(d TokenUsageDelta) {
					mu.Lock()
					got = append(got, d)
					mu.Unlock()
				},
			})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			reply, err := pool.Execute(ctx, EphemeralRequest{
				Acquire:     AcquireSpec{Harness: BackendPiRPC, AccountSlotID: "client-a", Model: " slot-model ", Provider: " openrouter "},
				Prompt:      "question",
				Attribution: EphemeralAttribution{Session: "caller"},
			})
			if err == nil || err.Error() != degenerationAbortedError || reply != "" {
				t.Fatalf("Execute = (%q, %v), want empty reply and %s", reply, err, degenerationAbortedError)
			}
			if closeErr := pool.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			mu.Lock()
			callbacks := append([]TokenUsageDelta(nil), got...)
			mu.Unlock()
			wantCost := wsmeta.ReportedCost{
				Total: &total, Input: &costInput, Output: &costOutput, CacheRead: &costRead, CacheWrite: &costWrite,
				TotalFromProvider: &providerTrue,
			}
			want := TokenUsageDelta{
				Provider: "openrouter", EventKind: piUsageEventMessage, Cost: wantCost,
				At: observed, Harness: BackendPiRPC, AccountKey: "client-a",
				Model: "openrouter/deepseek/deepseek-v4.1-flash-1214",
				Input: 296, Output: 3, CacheRead: 256, CacheWrite: 0,
				EventID:               piUsageStableEventID(piUsageEventMessage, "openrouter", "gen-ephemeral-degen", ""),
				SourceEventTokenUsage: true,
			}
			if len(callbacks) != 1 || !reflect.DeepEqual(callbacks[0], want) {
				t.Fatalf("callbacks after cleanup = %+v, want exactly [%+v]", callbacks, want)
			}
			calls := pool.CallLog().List("caller").Calls
			wantUsage := EphemeralCallUsage{Input: 296, Output: 3, CacheRead: 256}
			if len(calls) != 1 || calls[0].Status != EphemeralStatusFailed ||
				calls[0].ErrorCode == nil || *calls[0].ErrorCode != EphemeralErrTurnFailed ||
				calls[0].Usage == nil || *calls[0].Usage != wantUsage {
				t.Fatalf("audit calls after cleanup = %+v, want one failed call with usage %+v", calls, wantUsage)
			}
		})
	}
}

func TestEphemeralPoolTokenUsageResolvedSlotPolicy(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	run := func(t *testing.T, harness string, lifecycle LifecyclePolicy, proc Process, events []Event) ([]TokenUsageDelta, string, error) {
		t.Helper()
		dir := t.TempDir()
		var mu sync.Mutex
		var got []TokenUsageDelta
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:    map[string]Backend{harness: &fakeEphemeralBackend{}},
			ScratchRoot: dir, SweepInterval: -1,
			Now:                func() time.Time { return now },
			ResolveAccountSlot: func(string, string) (string, error) { return dir, nil },
			OnTokenUsage: func(d TokenUsageDelta) {
				mu.Lock()
				got = append(got, d)
				mu.Unlock()
			},
		})
		req := EphemeralRequest{Acquire: AcquireSpec{Harness: harness, Model: "slot-model"}, Prompt: "question"}
		key := pool.resolveSlotKey(req.Acquire)
		slot := &ephemeralSlot{key: key, lastUsed: now, idleTTL: DefaultEphemeralIdleTTL,
			ephemeralGeneration: ephemeralGeneration{proc: proc, lifecycle: lifecycle}}
		if fake, ok := proc.(*fakeEphemeralProcess); ok {
			fake.onSend = func(p *fakeEphemeralProcess, _ string) {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.closed {
					return
				}
				for _, ev := range events {
					p.events <- ev
				}
			}
		}
		pool.mu.Lock()
		pool.slots[key] = slot
		pool.mu.Unlock()
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		reply, err := pool.Execute(ctx, req)
		mu.Lock()
		callbacks := append([]TokenUsageDelta(nil), got...)
		mu.Unlock()
		if p, ok := proc.(*pirpcProcess); ok {
			close(p.events)
			close(p.exited)
		}
		if closeErr := pool.Close(); closeErr != nil && proc != nil {
			if _, isPi := proc.(*pirpcProcess); !isPi {
				t.Fatal(closeErr)
			}
		}
		return callbacks, reply, err
	}
	t.Run("non_pi_resolved_source_slot_no_second_aggregate", func(t *testing.T) {
		proc := newFakeEphemeralProcess(1, true)
		callbacks, reply, err := run(t, "source-key", LifecyclePolicy{SourceEventTokenUsage: true}, proc, []Event{
			{TokenUsages: []TokenUsageDelta{{Model: "m", Input: 11, Output: 2, Cost: wsmeta.ReportedCost{Total: usageCostTestFloat(0.25), TotalFromProvider: usageCostTestBool(true)}}}},
			{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}, TurnEnd: true},
		})
		if err != nil || reply != "done" {
			t.Fatalf("Execute = (%q, %v), want done", reply, err)
		}
		if len(callbacks) != 1 {
			t.Fatalf("callbacks = %+v, want one source event and no second aggregate", callbacks)
		}
		if !callbacks[0].SourceEventTokenUsage || callbacks[0].Harness != "source-key" || callbacks[0].Input != 11 {
			t.Fatalf("source callback = %+v", callbacks[0])
		}
	})
	t.Run("pirpc_process_under_aggregate_slot_emits_one_aggregate", func(t *testing.T) {
		m := newPiRPCMapper("pi-s1", "", true)
		proc := &pirpcProcess{streamProcess: newStreamProcess(m, pirpcProtocol{}), m: m, epoch: "test"}
		pushed := false
		proc.child = &pirpcStubChild{onWrite: func(line []byte) {
			var req struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(line, &req) == nil && req.ID != "" {
				proc.answer(req.ID, controlAnswer{ok: true})
			}
			if !pushed {
				pushed = true
				proc.events <- Event{TokenUsages: []TokenUsageDelta{{Model: "m", Input: 7, Output: 3}}}
				proc.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}}
				proc.events <- Event{TurnEnd: true}
			}
		}}
		callbacks, reply, err := run(t, "aggregate-key", LifecyclePolicy{}, proc, nil)
		if err != nil || reply != "done" {
			t.Fatalf("Execute = (%q, %v), want done", reply, err)
		}
		if len(callbacks) != 1 {
			t.Fatalf("callbacks = %+v, want one aggregate and no source override", callbacks)
		}
		if callbacks[0].SourceEventTokenUsage || callbacks[0].Harness != "aggregate-key" || callbacks[0].Input != 7 || callbacks[0].Output != 3 {
			t.Fatalf("aggregate callback = %+v", callbacks[0])
		}
	})
}

func usageCostTestFloat(v float64) *float64 { return &v }
func usageCostTestBool(v bool) *bool        { return &v }

func TestEphemeralPoolTokenUsageMissingModelAndEmptyDeltas(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		usage []TokenUsageDelta
		want  *EphemeralCallUsage
	}{
		{"nil", nil, nil},
		{"zero", []TokenUsageDelta{{}, {Model: "ignored", Input: -1}}, nil},
		{"missing_model", []TokenUsageDelta{{CacheRead: 9}}, &EphemeralCallUsage{CacheRead: 9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var got []TokenUsageDelta
			pool := NewEphemeralPool(EphemeralPoolOptions{
				Backends:    map[string]Backend{BackendCodex: tokenUsageBackend(Event{TokenUsages: tc.usage, TurnEnd: true})},
				ScratchRoot: dir, SweepInterval: -1,
				ResolveAccountSlot: func(string, string) (string, error) { return dir, nil },
				OnTokenUsage:       func(d TokenUsageDelta) { got = append(got, d) },
			})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			_, err := pool.Execute(ctx, EphemeralRequest{
				Acquire: AcquireSpec{Harness: BackendCodex, AccountSlotID: "client-a"}, Prompt: "question",
			})
			if closeErr := pool.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if err != nil {
				t.Fatal(err)
			}
			calls := pool.CallLog().List("").Calls
			if len(calls) != 1 {
				t.Fatalf("audit = %+v", calls)
			}
			if tc.want == nil {
				if len(got) != 0 || calls[0].Usage != nil {
					t.Fatalf("empty usage emitted %+v, audit = %+v", got, calls[0].Usage)
				}
				return
			}
			if len(got) != 1 || got[0].Model != "" || got[0].AccountKey != "client-a" || got[0].CacheRead != 9 ||
				calls[0].Usage == nil || *calls[0].Usage != *tc.want {
				t.Fatalf("missing model usage = %+v, audit = %+v", got, calls[0].Usage)
			}
		})
	}
}
