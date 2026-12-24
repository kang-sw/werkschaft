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
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func closeSummaryPoolOnce(p *controlledSummaryPool) func() {
	var once sync.Once
	return func() { once.Do(func() { close(p.release) }) }
}

func TestMigrationSnapshotFoldOutcomes(t *testing.T) {
	t.Run("completed note reuse no call", func(t *testing.T) {
		h, pool, id, _ := startSnapshotFoldFixture(t)
		defer closeSummaryPoolOnce(pool)()
		c := h.runner.resident(id)
		wantNote := "<compaction-checkpoint role=\"lead\">\n<summary>completed note verbatim</summary>\n</compaction-checkpoint>"
		var updateErr error
		if !c.do(func() {
			updateErr = c.update(func(rec *Record) {
				rec.PendingCompaction = &PendingCompaction{Note: compactionRestoreMarker + wantNote, Stage: compactStageCompleted}
			})
		}) || updateErr != nil {
			t.Fatalf("seed completed note: %v", updateErr)
		}
		frozen, _, err := c.freezeMigration(context.Background(), nil)
		if err != nil {
			t.Fatalf("freeze: %v", err)
		}
		if frozen.ReusedNote != wantNote {
			t.Fatalf("reused note = %q, want %q", frozen.ReusedNote, wantNote)
		}
		got, fallback, err := h.runner.foldMigration(context.Background(), frozen, false)
		if err != nil || fallback || got != wantNote {
			t.Fatalf("reuse fold = %q fallback=%v err=%v", got, fallback, err)
		}
		select {
		case req := <-pool.called:
			t.Fatalf("completed note called pool: %+v", req)
		default:
		}
	})

	t.Run("zero delta no call", func(t *testing.T) {
		h, pool, id, _ := startSnapshotFoldFixture(t)
		defer closeSummaryPoolOnce(pool)()
		prior := emptyWorkerSummary()
		prior.Prose[0] = "prior summary prose preserved"
		frozen := &migrationSnapshot{
			Version:      migrationSnapshotVersion,
			Source:       Record{ReplyID: id, Lead: true},
			HasDelta:     false,
			PriorSummary: prior,
			Audit:        migrationAuditSnapshot{Available: true, OK: true},
		}
		got, fallback, err := h.runner.foldMigration(context.Background(), frozen, false)
		if err != nil || fallback {
			t.Fatalf("zero delta fold fallback=%v err=%v", fallback, err)
		}
		if !strings.Contains(got, "prior summary prose preserved") || !strings.Contains(got, "<compaction-checkpoint") {
			t.Fatalf("zero delta checkpoint missing prior summary:\n%s", got)
		}
		select {
		case req := <-pool.called:
			t.Fatalf("zero delta called pool: %+v", req)
		default:
		}
	})

	t.Run("cancel propagates", func(t *testing.T) {
		h, pool, id, _ := startSnapshotFoldFixture(t)
		c := h.runner.resident(id)
		frozen, _, err := c.freezeMigration(context.Background(), nil)
		if err != nil {
			t.Fatalf("freeze: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var got string
		var fallback bool
		var foldErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			got, fallback, foldErr = h.runner.foldMigration(ctx, frozen, false)
		}()
		awaitSummaryRequest(t, pool)
		cancel()
		wstestutil.WaitSignal(t, "canceled fold to exit", done)
		if !errors.Is(foldErr, context.Canceled) || fallback || got != "" {
			t.Fatalf("canceled fold = %q fallback=%v err=%v", got, fallback, foldErr)
		}
		close(pool.release)
	})

	for _, tc := range []struct {
		name string
		set  func(*controlledSummaryPool)
	}{
		// Retries recover a single failure, so these fail every attempt.
		{"live failure fallback", func(p *controlledSummaryPool) {
			p.err = errors.New("live fold failure")
		}},
		{"live timeout fallback", func(p *controlledSummaryPool) {
			p.err = ErrResponseStartTimeout
		}},
		{"rejection fallback", func(p *controlledSummaryPool) {
			p.raw = `{}`
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, pool, id, _ := startSnapshotFoldFixture(t)
			c := h.runner.resident(id)
			frozen, _, err := c.freezeMigration(context.Background(), nil)
			if err != nil {
				t.Fatalf("freeze: %v", err)
			}
			tc.set(pool)
			close(pool.release)
			got, fallback, err := h.runner.foldMigration(context.Background(), frozen, false)
			if err != nil || !fallback {
				t.Fatalf("fallback fold fallback=%v err=%v", fallback, err)
			}
			if !strings.Contains(got, "<compaction-checkpoint") || strings.Contains(got, "pooled unique checkpoint") {
				t.Fatalf("fallback checkpoint = %q", got)
			}
		})
	}
}

func startSnapshotFoldFixture(t *testing.T) (*leadHarness, *controlledSummaryPool, string, string) {
	t.Helper()
	h, _ := newCarryoverWSFixture(t, "")
	pool := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool)
	id, holder := h.runLead("pre-freeze task alpha")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-snap", "auto"),
		replyLine("u1", "pre-freeze answer beta"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(id)
	return h, pool, id, holder
}

func TestMigrationSnapshotControlledFoldRouteAndLimits(t *testing.T) {
	h, pool, id, holder := startSnapshotFoldFixture(t)
	close(pool.release)
	c := h.runner.resident(id)
	if c == nil {
		t.Fatal("missing source conversation")
	}

	beforeRec := c.record()
	beforeRingRecords := c.readRingRecords()
	var beforeSummaryPending *pendingRotation
	var beforeCompactCommand bool
	var beforeCmpCount int
	var beforeCmpGeneration uint64
	var beforeTurnGen uint64
	var beforeSends, beforePageInputs uint64
	var beforeCompState wscompact.CompactionState
	var beforeLivePhase string
	if !c.do(func() {
		beforeSummaryPending = c.summaryPending
		beforeCompactCommand = c.compactCommand
		beforeCmpCount = c.cmpCount
		beforeCmpGeneration = c.cmpGeneration
		beforeTurnGen = c.turnGen.Load()
		beforeSends, beforePageInputs = c.sends, c.pageInputs
		beforeCompState = c.r.compactionState(c.rec.ReplyID)(time.Time{})
		beforeLivePhase = c.live.st.Snapshot(c.r.opts.Now().UnixMilli()).Lead.Phase
	}) {
		t.Fatal("source loop closed before snapshot")
	}

	frozen, snap, err := c.freezeMigration(context.Background(), nil)
	if err != nil {
		t.Fatalf("freezeMigration: %v", err)
	}
	if frozen == nil || frozen.Version != migrationSnapshotVersion || frozen.Source.ReplyID != id || frozen.Dir == "" {
		t.Fatalf("frozen snapshot = %+v", frozen)
	}
	if !frozen.HasDelta || len(frozen.Ring) == 0 {
		t.Fatalf("frozen delta/ring = %v/%d, want delta with ring", frozen.HasDelta, len(frozen.Ring))
	}
	if !frozen.Route.Enabled || frozen.Route.Spec.Harness == "" || frozen.Route.Tier == "" || len(frozen.Route.Schema) == 0 {
		t.Fatalf("frozen route = %+v, want enabled route", frozen.Route)
	}
	if !json.Valid(frozen.Route.Schema) || strings.TrimSpace(frozen.Route.Spec.SystemPrompt) == "" {
		t.Fatalf("frozen route schema/prompt = %q/%q", frozen.Route.Schema, frozen.Route.Spec.SystemPrompt)
	}
	if snap.source != c || snap.sends != beforeSends || snap.pageInputs != beforePageInputs || snap.turnGen != beforeTurnGen {
		t.Fatalf("frozen turn snapshot = %+v, want source generation preserved", snap)
	}
	if beforeSummaryPending != nil || beforeCompactCommand {
		t.Fatalf("source rotation already active before freeze: pending=%v command=%v", beforeSummaryPending, beforeCompactCommand)
	}

	raw, err := frozen.marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(raw) == 0 || len(raw) > migrationSnapshotMaxBytes {
		t.Fatalf("marshaled bytes = %d, cap %d", len(raw), migrationSnapshotMaxBytes)
	}
	decoded, err := decodeMigrationSnapshot(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Version != frozen.Version || decoded.Source.ReplyID != frozen.Source.ReplyID ||
		decoded.ReusedNote != frozen.ReusedNote || decoded.HasDelta != frozen.HasDelta ||
		len(decoded.Ring) != len(frozen.Ring) || decoded.Route.Enabled != frozen.Route.Enabled ||
		decoded.Route.Spec != frozen.Route.Spec || decoded.Route.Tier != frozen.Route.Tier ||
		string(decoded.Route.Schema) != string(frozen.Route.Schema) {
		t.Fatalf("decoded snapshot differs from frozen")
	}

	checkpoint, fallback, err := h.runner.foldMigration(context.Background(), frozen, false)
	if err != nil {
		t.Fatalf("foldMigration: %v", err)
	}
	if fallback {
		t.Fatal("controlled pooled fold unexpectedly used mechanical fallback")
	}
	if !strings.Contains(checkpoint, "pooled unique checkpoint") || !strings.Contains(checkpoint, "<compaction-checkpoint") {
		t.Fatalf("checkpoint missing pooled summary:\n%s", checkpoint)
	}
	req := awaitSummaryRequest(t, pool)
	if req.Acquire.Harness != frozen.Route.Spec.Harness ||
		req.Acquire.Model != frozen.Route.Spec.Model ||
		req.Acquire.Effort != frozen.Route.Spec.Effort ||
		req.Acquire.Provider != frozen.Route.Spec.Provider ||
		req.Acquire.AccountSlotID != frozen.Route.Spec.AccountSlotID ||
		req.Acquire.Mode != frozen.Route.Spec.Mode ||
		req.Acquire.SystemPrompt != frozen.Route.Spec.SystemPrompt ||
		!req.Acquire.summaryConsumer {
		t.Fatalf("pool acquire = %+v, want frozen route spec %+v", req.Acquire, frozen.Route.Spec.acquireSpec())
	}
	if req.ResponseStartTimeout != pooledSummaryResponseStartBudget || req.InferenceTimeout != pooledSummaryInferenceBudget || req.Timeout != 0 {
		t.Fatalf("pool budgets = %v/%v/%v, want %v/%v/0", req.ResponseStartTimeout, req.InferenceTimeout, req.Timeout,
			pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget)
	}
	if string(req.ResponseSchema) != string(frozen.Route.Schema) ||
		req.Attribution.Tier != frozen.Route.Tier || req.Attribution.Session != id || req.Attribution.Role != summaryRolePrimary {
		t.Fatalf("pool request route = schema=%s attribution=%+v", req.ResponseSchema, req.Attribution)
	}
	if frozen.Route.Spec.Mode != PureOneShot {
		t.Fatalf("frozen acquire mode = %q, want %q", frozen.Route.Spec.Mode, PureOneShot)
	}

	replayed, replayedFallback, err := h.runner.foldMigration(context.Background(), decoded, false)
	if err != nil || replayedFallback {
		t.Fatalf("decoded fold: fallback=%v err=%v", replayedFallback, err)
	}
	if replayed != checkpoint {
		t.Fatalf("decoded fold output differs from original:\n--- original ---\n%s\n--- decoded ---\n%s", checkpoint, replayed)
	}
	awaitSummaryRequest(t, pool)

	// Limits: version/unset/nil refusals and decode cap/validation.
	if _, err := (*migrationSnapshot)(nil).marshal(); err == nil {
		t.Fatal("nil snapshot marshaled")
	}
	if _, err := (&migrationSnapshot{}).marshal(); err == nil {
		t.Fatal("unversioned snapshot marshaled")
	}
	overCap := make([]byte, migrationSnapshotMaxBytes+1)
	if _, err := decodeMigrationSnapshot(overCap); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("over-cap decode err = %v, want cap refusal", err)
	}
	if _, err := decodeMigrationSnapshot(nil); err == nil {
		t.Fatal("empty snapshot decoded")
	}
	var wrongVersion migrationSnapshot
	if err := json.Unmarshal(raw, &wrongVersion); err != nil {
		t.Fatal(err)
	}
	wrongVersion.Version = migrationSnapshotVersion + 1
	wrongRaw, err := json.Marshal(&wrongVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeMigrationSnapshot(wrongRaw); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("wrong-version decode err = %v, want version refusal", err)
	}
	badSource := *frozen
	badSource.Source = Record{}
	badSourceRaw, err := json.Marshal(&badSource)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeMigrationSnapshot(badSourceRaw); err == nil || !strings.Contains(err.Error(), "source record") {
		t.Fatalf("missing-source decode err = %v", err)
	}
	badAudit := *frozen
	badAudit.Audit.Available = !badAudit.Audit.Available
	badAuditRaw, err := json.Marshal(&badAudit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeMigrationSnapshot(badAuditRaw); err == nil || !strings.Contains(err.Error(), "availability") {
		t.Fatalf("inconsistent-audit decode err = %v", err)
	}
	badStatus := *frozen
	badStatus.Audit.Status = "bogus"
	badStatusRaw, err := json.Marshal(&badStatus)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeMigrationSnapshot(badStatusRaw); err == nil || !strings.Contains(err.Error(), "status") {
		t.Fatalf("invalid-status decode err = %v", err)
	}
	missingEvidence := &migrationSnapshot{
		Version:  migrationSnapshotVersion,
		Source:   Record{ReplyID: id},
		HasDelta: true,
	}
	missingEvidenceRaw, err := json.Marshal(missingEvidence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeMigrationSnapshot(missingEvidenceRaw); err == nil || !strings.Contains(err.Error(), "missing frozen evidence") {
		t.Fatalf("missing-evidence decode err = %v", err)
	}
	badRoute := *frozen
	badRoute.Route = migrationSummaryRoute{Enabled: true, Spec: migrationAcquireSpec{Harness: BackendClaude}, Schema: json.RawMessage(`{"type":"object"}`)}
	badRoute.Route.Spec.Harness = ""
	badRouteRaw, err := json.Marshal(&badRoute)
	if err != nil {
		t.Fatal(err)
	}
	decodedBadRoute, err := decodeMigrationSnapshot(badRouteRaw)
	if err != nil {
		t.Fatalf("invalid route should disable route, got err=%v", err)
	}
	if decodedBadRoute.Route.Enabled || decodedBadRoute.Route.Spec.Harness != "" || len(decodedBadRoute.Route.Schema) != 0 {
		t.Fatalf("invalid route not disabled: %+v", decodedBadRoute.Route)
	}
	invalidSchemaRoute := migrationSummaryRoute{Enabled: true, Spec: migrationAcquireSpec{Harness: BackendClaude}, Schema: json.RawMessage(`{`)}
	invalidSchemaSnap := *frozen
	invalidSchemaSnap.Route = invalidSchemaRoute
	if err := invalidSchemaSnap.validateDecoded(); err != nil {
		t.Fatalf("validateDecoded invalid schema: %v", err)
	}
	if invalidSchemaSnap.Route.Enabled || invalidSchemaSnap.Route.Spec.Harness != "" || len(invalidSchemaSnap.Route.Schema) != 0 {
		t.Fatalf("invalid schema route not disabled: %+v", invalidSchemaSnap.Route)
	}
	if got, _, err := h.runner.foldMigration(context.Background(), decodedBadRoute, false); err != nil || !strings.Contains(got, "<dialog>") {
		t.Fatalf("disabled-route fold = fallback checkpoint err=%v:\n%s", err, got)
	}
	// No extra pool call was made by the disabled-route fold.
	select {
	case req := <-pool.called:
		t.Fatalf("disabled route called pool: %+v", req)
	default:
	}

	// Source holder, rotation state, ring, audit evidence and live phase stayed unchanged.
	afterRec := c.record()
	if afterRec.HolderID != beforeRec.HolderID || afterRec.SessionID != beforeRec.SessionID ||
		afterRec.PendingCompaction != nil || afterRec.WSKey != beforeRec.WSKey {
		t.Fatalf("source record mutated: before=%+v after=%+v", beforeRec, afterRec)
	}
	if !reflect.DeepEqual(c.readRingRecords(), beforeRingRecords) {
		t.Fatal("source ring mutated by snapshot/fold")
	}
	rotationLiveStateMutated := false
	if !c.do(func() {
		if c.summaryPending != beforeSummaryPending || c.compactCommand != beforeCompactCommand ||
			c.cmpCount != beforeCmpCount || c.cmpGeneration != beforeCmpGeneration ||
			c.turnGen.Load() != beforeTurnGen || c.sends != beforeSends || c.pageInputs != beforePageInputs ||
			!reflect.DeepEqual(c.r.compactionState(c.rec.ReplyID)(time.Time{}), beforeCompState) ||
			c.live.st.Snapshot(c.r.opts.Now().UnixMilli()).Lead.Phase != beforeLivePhase {
			rotationLiveStateMutated = true
		}
	}) {
		t.Fatal("source loop closed after fold")
	}
	if rotationLiveStateMutated {
		t.Fatalf("source rotation/live state mutated")
	}
	if h.holder(id) != holder {
		t.Fatalf("source holder changed from %q to %q", holder, h.holder(id))
	}
	_ = holder
}

// TestMigrationSnapshotFitSerializedBudgetTightSingleAuditSlack pins the
// minimum-slack boundary for a snapshot whose only variable collection is
// audit events: one retained event pays the collection framing slack, and
// trimming must still encode within the requested budget after the partial
// status fields and truncated marker are recorded.
func TestMigrationSnapshotFitSerializedBudgetTightSingleAuditSlack(t *testing.T) {
	s := &migrationSnapshot{
		Version:  migrationSnapshotVersion,
		Source:   Record{ReplyID: "tight-audit", Lead: true},
		HasDelta: true,
		Audit: migrationAuditSnapshot{
			Available: true,
			OK:        true,
			Status:    wscompact.EvidenceAvailable,
			Events: []wsaudit.Envelope{
				{ID: "old", Seq: 1, Kind: wsaudit.KindAssistantText, Out: "older event dropped"},
				{ID: "new", Seq: 2, Kind: wsaudit.KindAssistantText, Out: "newest retained event"},
			},
		},
		Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable},
	}
	base := *s
	base.Audit.Events = nil
	baseRaw, err := json.Marshal(&base)
	if err != nil {
		t.Fatal(err)
	}
	newest, err := json.Marshal(s.Audit.Events[len(s.Audit.Events)-1])
	if err != nil {
		t.Fatal(err)
	}
	// Exactly the production charge for one retained event in one collection.
	budget := len(baseRaw) + 1 + len(newest) + migrationSnapshotSliceOverhead
	if err := s.fitSerializedBudget(budget); err != nil {
		t.Fatalf("fitSerializedBudget(%d): %v", budget, err)
	}
	if len(s.Audit.Events) != 1 || s.Audit.Events[0].ID != "new" {
		t.Fatalf("retained events = %+v, want newest only", s.Audit.Events)
	}
	if !s.Audit.Truncated || s.Audit.Status != wscompact.EvidencePartial || s.Audit.Reason != migrationSnapshotBudgetReason ||
		s.Tools.Status != wscompact.EvidencePartial || s.Tools.Reason != migrationSnapshotBudgetReason {
		t.Fatalf("partial status = audit{truncated=%v status=%q reason=%q} tools{status=%q reason=%q}",
			s.Audit.Truncated, s.Audit.Status, s.Audit.Reason, s.Tools.Status, s.Tools.Reason)
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > budget {
		t.Fatalf("encoded snapshot = %d bytes > budget %d (base %d, newest %d, slack %d)",
			len(encoded), budget, len(baseRaw), len(newest), budget-len(baseRaw)-(1+len(newest)))
	}
}

func migrationBudgetElementSize(t *testing.T, item any) int {
	t.Helper()
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("measure budget element: %v", err)
	}
	return len(raw)
}

func migrationBudgetBaseRaw(t *testing.T, s *migrationSnapshot) []byte {
	t.Helper()
	base := *s
	base.Ring = nil
	base.Audit.Events = nil
	base.Tools.Records = nil
	raw, err := json.Marshal(&base)
	if err != nil {
		t.Fatalf("measure budget base: %v", err)
	}
	return raw
}

// TestMigrationSnapshotFitSerializedBudgetAggregate covers the aggregate
// serialized budget repair: JSON escaping expansion, duplicated tool bodies,
// the 512-record/4MiB tool limits, preserved prior cut/ring markers, and a
// scaled budget whose encoded output must still marshal and decode cleanly.
func TestMigrationSnapshotFitSerializedBudgetAggregate(t *testing.T) {
	t.Run("escaping duplicated bodies prior cut ring marshal decode", func(t *testing.T) {
		escaped := strings.Repeat("quoted \"value\" \\ slash\nline\ttab <tag>&\x01 ", 12)
		prior := emptyWorkerSummary()
		prior.Prose[0] = "prior preference alpha"
		prior.Prose[3] = "prior current work beta"
		cut := &wsaudit.Envelope{
			V: wsaudit.SchemaVersion, ID: "prior-cut", Seq: 1, Session: "budget-src", Harness: BackendClaude,
			Kind: wsaudit.KindCompaction, At: time.Unix(1, 0).UTC(), ModelSeen: true, Out: "prior cut output",
		}
		ring := []wslive.RingRecord{
			{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "old ring " + strings.Repeat("r", 300)}, Name: "r0", At: time.Unix(10, 0).UTC()},
			{RingEntry: wslive.RingEntry{Kind: wslive.RingCompact, Trigger: wslive.TriggerManual}, Name: "r1", At: time.Unix(11, 0).UTC()},
			{RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: "newest ring " + strings.Repeat("n", 200)}, Name: "r2", At: time.Unix(12, 0).UTC()},
		}
		events := []wsaudit.Envelope{
			{
				V: wsaudit.SchemaVersion, ID: "old-event", Seq: 2, Session: "budget-src", Harness: BackendClaude,
				Kind: wsaudit.KindAssistantText, At: time.Unix(2, 0).UTC(), ModelSeen: true,
				Out: "old event " + strings.Repeat("e", 300),
			},
			{
				V: wsaudit.SchemaVersion, ID: "new-event", Seq: 3, Session: "budget-src", Harness: BackendClaude,
				Kind: wsaudit.KindToolResult, At: time.Unix(3, 0).UTC(), ModelSeen: true, Subkind: "bash", CallID: "call-new", Out: escaped,
			},
		}
		tools := []wscompact.ToolEvidence{
			{Kind: wscompact.ToolEvidenceCall, ID: "old-tool", Seq: 1, At: time.Unix(1, 0).UTC(), Tool: "bash", Body: "old tool " + strings.Repeat("t", 300)},
			{Kind: wscompact.ToolEvidenceResult, ID: "new-tool", Seq: 3, At: time.Unix(3, 0).UTC(), CallID: "call-new", Tool: "bash", Body: escaped},
		}
		route := migrationSummaryRoute{
			Enabled: true,
			Spec: migrationAcquireSpec{
				AccountSlotID: "slot-next", Harness: BackendClaude, Model: "claude-nondefault", Effort: "high",
				Provider: "provider-x", Mode: PureOneShot, MaxTurns: 2, MaxTokens: 1234,
				SystemPrompt: "nondefault summary prompt", IdleTTL: time.Minute,
			},
			Tier: "medium", Schema: json.RawMessage(`{"type":"object"}`),
		}
		s := &migrationSnapshot{
			Version: migrationSnapshotVersion,
			Source: Record{
				ReplyID: "budget-src", Lead: true, WSKey: "wskey-\"escaped\"\\secret\n",
				Model: "source-model", Effort: "high", Provider: "source-provider", AccountSlotID: "slot-next", Tier: "medium", Root: "/tmp/root",
			},
			Dir: "/tmp/dir", TurnRotations: 2, HasDelta: true, BoundKnown: true, BoundSeq: 3,
			PriorSummary: prior, SummaryState: `{"agenda":{"work":"state value"}}`, HeldMail: "<held-mail>- held</held-mail>",
			InitialPrompt: "initial \"escaped\"\n", LatestInstruction: "latest instruction", Ticket: "261218-ticket",
			State: wscompact.CompactionState{ChildrenInFlight: []string{"child-1"}},
			Audit: migrationAuditSnapshot{
				Compaction: cut, Events: events, Available: true, OK: true, Cut: true, Status: wscompact.EvidenceAvailable,
			},
			Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: tools},
			Ring:  ring, Route: route,
		}
		baseRaw := migrationBudgetBaseRaw(t, s)
		ringSizes := []int{
			migrationBudgetElementSize(t, ring[0]),
			migrationBudgetElementSize(t, ring[1]),
			migrationBudgetElementSize(t, ring[2]),
		}
		toolSizes := []int{migrationBudgetElementSize(t, tools[0]), migrationBudgetElementSize(t, tools[1])}
		eventSizes := []int{migrationBudgetElementSize(t, events[0]), migrationBudgetElementSize(t, events[1])}
		reserved := (1 + ringSizes[1] + migrationSnapshotSliceOverhead) + (1 + ringSizes[2]) +
			(1 + toolSizes[1] + migrationSnapshotSliceOverhead) + (1 + eventSizes[1] + migrationSnapshotSliceOverhead)
		const slack = 256
		oldRingCharge := 1 + ringSizes[0]
		if slack >= oldRingCharge {
			t.Fatalf("fixture slack %d must be below old ring charge %d", slack, oldRingCharge)
		}
		if slack+toolSizes[1] < oldRingCharge {
			t.Fatalf("fixture duplicate tool body %d must expose an undercount against old ring charge %d", toolSizes[1], oldRingCharge)
		}
		budget := len(baseRaw) + reserved + slack
		if err := s.fitSerializedBudget(budget); err != nil {
			t.Fatalf("fitSerializedBudget(%d): %v", budget, err)
		}
		if len(s.Ring) != 2 || s.Ring[0].Name != "r1" || s.Ring[1].Name != "r2" {
			t.Fatalf("ring after trim = %+v, want prior cut r1 + newest r2", s.Ring)
		}
		if len(s.Tools.Records) != 1 || s.Tools.Records[0].ID != "new-tool" {
			t.Fatalf("tools after trim = %+v, want newest new-tool", s.Tools.Records)
		}
		if len(s.Audit.Events) != 1 || s.Audit.Events[0].ID != "new-event" {
			t.Fatalf("audit events after trim = %+v, want newest new-event", s.Audit.Events)
		}
		if s.Audit.Compaction == nil || s.Audit.Compaction.ID != "prior-cut" {
			t.Fatalf("prior audit cut lost: %+v", s.Audit.Compaction)
		}
		if !s.Audit.Truncated || s.Audit.Status != wscompact.EvidencePartial || s.Audit.Reason != migrationSnapshotBudgetReason ||
			s.Tools.Status != wscompact.EvidencePartial || s.Tools.Reason != migrationSnapshotBudgetReason {
			t.Fatalf("partial status = audit{truncated=%v status=%q reason=%q} tools{status=%q reason=%q}",
				s.Audit.Truncated, s.Audit.Status, s.Audit.Reason, s.Tools.Status, s.Tools.Reason)
		}
		if !s.HasDelta {
			t.Fatal("trimming cleared HasDelta")
		}
		if !reflect.DeepEqual(s.Route, route) {
			t.Fatalf("trimming changed route: got %+v want %+v", s.Route, route)
		}
		encoded, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) > budget {
			t.Fatalf("encoded snapshot = %d bytes > budget %d", len(encoded), budget)
		}
		raw, err := s.marshal()
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if len(raw) > budget {
			t.Fatalf("marshaled snapshot = %d bytes > budget %d", len(raw), budget)
		}
		decoded, err := decodeMigrationSnapshot(raw)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !reflect.DeepEqual(decoded.Route, s.Route) || decoded.HasDelta != s.HasDelta ||
			!decoded.Audit.Truncated || decoded.Audit.Status != s.Audit.Status || decoded.Audit.Reason != s.Audit.Reason ||
			decoded.Tools.Status != s.Tools.Status || decoded.Tools.Reason != s.Tools.Reason ||
			decoded.Audit.Compaction == nil || decoded.Audit.Compaction.ID != "prior-cut" {
			t.Fatalf("decoded snapshot lost trimmed metadata: route=%+v delta=%v audit=%+v tools=%+v",
				decoded.Route, decoded.HasDelta, decoded.Audit, decoded.Tools)
		}
		if len(decoded.Ring) != 2 || decoded.Ring[0].Name != "r1" || decoded.Ring[1].Name != "r2" ||
			len(decoded.Tools.Records) != 1 || decoded.Tools.Records[0].Body != escaped ||
			len(decoded.Audit.Events) != 1 || decoded.Audit.Events[0].Out != escaped {
			t.Fatalf("decoded escaped evidence mismatch: ring=%+v tools=%+v events=%+v", decoded.Ring, decoded.Tools.Records, decoded.Audit.Events)
		}
		if err := decoded.fitSerializedBudget(budget); err != nil {
			t.Fatalf("re-fit decoded snapshot: %v", err)
		}
		replayed, err := json.Marshal(decoded)
		if err != nil {
			t.Fatal(err)
		}
		if len(replayed) > budget || len(decoded.Ring) != 2 || len(decoded.Tools.Records) != 1 || len(decoded.Audit.Events) != 1 {
			t.Fatalf("re-fit changed trimmed snapshot: bytes=%d budget=%d ring=%d tools=%d events=%d",
				len(replayed), budget, len(decoded.Ring), len(decoded.Tools.Records), len(decoded.Audit.Events))
		}
	})

	t.Run("tool evidence caps above 512 records and 4MiB", func(t *testing.T) {
		makeEvent := func(i int, out string) wsaudit.Envelope {
			return wsaudit.Envelope{
				V: wsaudit.SchemaVersion, ID: fmt.Sprintf("tool-%03d", i), Seq: uint64(i + 1),
				Session: "tool-src", Harness: BackendClaude, Kind: wsaudit.KindToolResult,
				At: time.Unix(int64(i+1), 0).UTC(), ModelSeen: true, Subkind: "bash", Out: out,
			}
		}
		events := make([]wsaudit.Envelope, 520)
		for i := range events {
			events[i] = makeEvent(i, "small tool result")
		}
		got := migrationToolEvidence(wsauditstore.CompactionWindow{Available: true, Events: events}, wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable})
		if len(got.Records) != 512 || got.Records[0].ID != "tool-008" || got.Records[len(got.Records)-1].ID != "tool-519" {
			t.Fatalf("512-record tool cap = %d records (%q..%q), want tool-008..tool-519",
				len(got.Records), firstToolEvidenceID(got.Records), lastToolEvidenceID(got.Records))
		}
		if got.Status != wscompact.EvidencePartial || got.Reason != "audit-window-incomplete" {
			t.Fatalf("512-record tool status = %q/%q, want partial/audit-window-incomplete", got.Status, got.Reason)
		}
		big := strings.Repeat("x", 1<<20)
		bigEvents := []wsaudit.Envelope{
			makeEvent(0, big), makeEvent(1, big), makeEvent(2, big), makeEvent(3, big),
		}
		gotBig := migrationToolEvidence(wsauditstore.CompactionWindow{Available: true, Events: bigEvents}, wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable})
		if len(gotBig.Records) != 3 || gotBig.Records[0].ID != "tool-001" || gotBig.Records[2].ID != "tool-003" {
			t.Fatalf("4MiB tool byte cap = %d records (%q..%q), want newest three tool-001..tool-003",
				len(gotBig.Records), firstToolEvidenceID(gotBig.Records), lastToolEvidenceID(gotBig.Records))
		}
		if gotBig.Status != wscompact.EvidencePartial || gotBig.Reason != "audit-window-incomplete" {
			t.Fatalf("4MiB tool status = %q/%q, want partial/audit-window-incomplete", gotBig.Status, gotBig.Reason)
		}
	})

	t.Run("snapshot trims above 512 tool records under scaled budget", func(t *testing.T) {
		records := make([]wscompact.ToolEvidence, 520)
		for i := range records {
			records[i] = wscompact.ToolEvidence{
				Kind: wscompact.ToolEvidenceResult, ID: fmt.Sprintf("snap-tool-%03d", i), Seq: 1,
				At: time.Unix(1, 0).UTC(), Tool: "bash",
				Body: "tool body \"escaped\" \\ " + strings.Repeat("y", 120),
			}
		}
		route := migrationSummaryRoute{
			Enabled: true,
			Spec:    migrationAcquireSpec{Harness: BackendClaude, Model: "claude-route", Mode: PureOneShot, SystemPrompt: "summary system prompt"},
			Tier:    "medium", Schema: json.RawMessage(`{"type":"object"}`),
		}
		s := &migrationSnapshot{
			Version: migrationSnapshotVersion, Source: Record{ReplyID: "tool-budget", Lead: true}, HasDelta: true,
			Audit: migrationAuditSnapshot{Available: true, OK: true, Status: wscompact.EvidenceAvailable},
			Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: records},
			Route: route,
		}
		baseRaw := migrationBudgetBaseRaw(t, s)
		sizes := make([]int, len(records))
		for i := range records {
			sizes[i] = migrationBudgetElementSize(t, records[i])
		}
		for _, size := range sizes {
			if size != sizes[len(sizes)-1] {
				t.Fatal("fixture tool record sizes must match for deterministic retention count")
			}
		}
		const keep = 4
		budget := len(baseRaw) + (1 + sizes[len(sizes)-1] + migrationSnapshotSliceOverhead) + (keep-1)*(1+sizes[len(sizes)-1])
		if err := s.fitSerializedBudget(budget); err != nil {
			t.Fatalf("fitSerializedBudget(%d): %v", budget, err)
		}
		if len(s.Tools.Records) != keep || s.Tools.Records[0].ID != "snap-tool-516" || s.Tools.Records[keep-1].ID != "snap-tool-519" {
			t.Fatalf("trimmed tool records = %d (%q..%q), want snap-tool-516..snap-tool-519",
				len(s.Tools.Records), firstToolEvidenceID(s.Tools.Records), lastToolEvidenceID(s.Tools.Records))
		}
		if !s.Audit.Truncated || s.Audit.Status != wscompact.EvidencePartial || s.Audit.Reason != migrationSnapshotBudgetReason ||
			s.Tools.Status != wscompact.EvidencePartial || s.Tools.Reason != migrationSnapshotBudgetReason || !s.HasDelta || !reflect.DeepEqual(s.Route, route) {
			t.Fatalf("trimmed snapshot metadata = audit{%v %q %q} tools{%q %q} delta=%v route=%+v",
				s.Audit.Truncated, s.Audit.Status, s.Audit.Reason, s.Tools.Status, s.Tools.Reason, s.HasDelta, s.Route)
		}
		encoded, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) > budget {
			t.Fatalf("encoded snapshot = %d bytes > budget %d", len(encoded), budget)
		}
		raw, err := s.marshal()
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := decodeMigrationSnapshot(raw)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(decoded.Tools.Records) != keep || decoded.Tools.Records[0].ID != "snap-tool-516" || !decoded.Audit.Truncated || !decoded.HasDelta {
			t.Fatalf("decoded trimmed tool snapshot = records=%d first=%q truncated=%v delta=%v",
				len(decoded.Tools.Records), firstToolEvidenceID(decoded.Tools.Records), decoded.Audit.Truncated, decoded.HasDelta)
		}
	})

	t.Run("budget too small for any evidence refuses", func(t *testing.T) {
		s := &migrationSnapshot{
			Version: migrationSnapshotVersion, Source: Record{ReplyID: "too-small", Lead: true}, HasDelta: true,
			Audit: migrationAuditSnapshot{
				Available: true, OK: true, Status: wscompact.EvidenceAvailable,
				Events: []wsaudit.Envelope{{ID: "only", Seq: 1, Kind: wsaudit.KindAssistantText, Out: "one event"}},
			},
			Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable},
		}
		budget := len(migrationBudgetBaseRaw(t, s))
		if err := s.fitSerializedBudget(budget); err == nil || !strings.Contains(err.Error(), "cannot retain any evidence") {
			t.Fatalf("fitSerializedBudget(%d) err = %v, want cannot retain any evidence", budget, err)
		}
	})
}

func firstToolEvidenceID(records []wscompact.ToolEvidence) string {
	if len(records) == 0 {
		return ""
	}
	return records[0].ID
}

func lastToolEvidenceID(records []wscompact.ToolEvidence) string {
	if len(records) == 0 {
		return ""
	}
	return records[len(records)-1].ID
}

func startMigrationReplayFixture(t *testing.T) (*leadHarness, *controlledSummaryPool, string) {
	t.Helper()
	h, store := newCarryoverWSFixture(t, "")
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "medium", "", "claude-nondefault-medium", BackendClaude, "high"); err != nil {
		t.Fatalf("set nondefault tier: %v", err)
	}
	pool := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool)
	w := h.runner.compactionSummaryWiring()
	w.Stage.SystemPrompt = "Nondefault migration summary prompt."
	w.State = func(string) string {
		return `{"agenda":{"next":"nondefault state agenda"},"todos":[{"title":"nondefault state todo"}]}`
	}
	h.runner.SetCompactionSummary(w)
	NotifyCompactionConfigChanged()

	id, holder := h.runLead("pre-freeze task alpha")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-replay", "auto"),
		replyLine("u1", "pre-freeze answer beta"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(id)

	c := h.runner.resident(id)
	if c == nil {
		t.Fatal("missing replay source conversation")
	}
	var updateErr error
	if !c.do(func() {
		updateErr = c.update(func(rec *Record) {
			rec.Model = "claude-source-model"
			rec.Effort = "high"
			rec.Provider = "source-provider"
			rec.AccountSlotID = "slot-next"
			rec.Tier = "medium"
			rec.Mail = []string{"held mail body: confirm route"}
			rec.InitialPrompt = "replay initial prompt marker"
			rec.LatestInstruction = "replay latest instruction marker"
		})
	}) || updateErr != nil {
		t.Fatalf("seed replay record: %v", updateErr)
	}

	prior := emptyWorkerSummary()
	prior.Prose[0] = "prior preference alpha"
	prior.Prose[3] = "prior current work beta"
	meta, ok := wscompact.EncodeCompactionSummaryMeta(prior)
	if !ok {
		t.Fatal("encode prior summary metadata")
	}
	if err := store.Append(context.Background(), wsaudit.Envelope{
		V: wsaudit.SchemaVersion, ID: "prior-replay-cut", Seq: 1000, At: time.Now().UTC(),
		Session: id, Harness: BackendClaude, Kind: wsaudit.KindCompaction,
		Out:  wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Prose: prior.Prose}),
		Meta: map[string]any{wsaudit.MetaCompactionSummary: meta},
	}); err != nil {
		t.Fatalf("append prior replay cut: %v", err)
	}
	if err := store.Flush(context.Background()); err != nil {
		t.Fatalf("flush prior replay cut: %v", err)
	}
	return h, pool, id
}

// TestMigrationSnapshotReplayFullRequest compares the complete original and
// rehydrated fold requests under a nondefault known account/route with
// nonempty state, held mail and prior summary inputs.
func TestMigrationSnapshotReplayFullRequest(t *testing.T) {
	h, pool, id := startMigrationReplayFixture(t)
	release := closeSummaryPoolOnce(pool)
	defer release()
	release()

	c := h.runner.resident(id)
	frozen, _, err := c.freezeMigration(context.Background(), nil)
	if err != nil {
		t.Fatalf("freezeMigration: %v", err)
	}
	if !frozen.HasDelta || frozen.ReusedNote != "" {
		t.Fatalf("frozen replay delta/reuse = %v/%q, want delta without reused note", frozen.HasDelta, frozen.ReusedNote)
	}
	if !frozen.Route.Enabled || frozen.Route.Spec.Harness != BackendClaude || frozen.Route.Spec.Model != "claude-nondefault-medium" ||
		frozen.Route.Spec.Effort != "high" || frozen.Route.Spec.AccountSlotID != "slot-next" || frozen.Route.Spec.ImplicitDefault ||
		frozen.Route.Spec.Mode != PureOneShot || frozen.Route.Spec.SystemPrompt != "Nondefault migration summary prompt." ||
		frozen.Route.Tier != "medium" || string(frozen.Route.Schema) != `{"type":"object"}` {
		t.Fatalf("frozen nondefault route = %+v", frozen.Route)
	}
	if frozen.SummaryState == "" || frozen.HeldMail == "" || frozen.PriorSummary == nil ||
		frozen.PriorSummary.Prose[0] != "prior preference alpha" || frozen.PriorSummary.Prose[3] != "prior current work beta" {
		t.Fatalf("frozen nonempty inputs = state=%q mail=%q prior=%+v", frozen.SummaryState, frozen.HeldMail, frozen.PriorSummary)
	}

	originalCheckpoint, originalFallback, err := h.runner.foldMigration(context.Background(), frozen, false)
	if err != nil || originalFallback {
		t.Fatalf("original fold = fallback=%v err=%v", originalFallback, err)
	}
	if !strings.Contains(originalCheckpoint, "pooled unique checkpoint") {
		t.Fatalf("original checkpoint missing pooled summary:\n%s", originalCheckpoint)
	}
	originalReq := awaitSummaryRequest(t, pool)

	raw, err := frozen.marshal()
	if err != nil {
		t.Fatalf("marshal frozen: %v", err)
	}
	decoded, err := decodeMigrationSnapshot(raw)
	if err != nil {
		t.Fatalf("decode frozen: %v", err)
	}
	replayedCheckpoint, replayedFallback, err := h.runner.foldMigration(context.Background(), decoded, false)
	if err != nil || replayedFallback {
		t.Fatalf("replayed fold = fallback=%v err=%v", replayedFallback, err)
	}
	replayedReq := awaitSummaryRequest(t, pool)

	if originalCheckpoint != replayedCheckpoint {
		t.Fatalf("replayed checkpoint differs:\n--- original ---\n%s\n--- replayed ---\n%s", originalCheckpoint, replayedCheckpoint)
	}
	if originalReq.Prompt == "" || originalReq.Prompt != replayedReq.Prompt {
		t.Fatalf("replayed prompt differs (original len=%d replayed len=%d)", len(originalReq.Prompt), len(replayedReq.Prompt))
	}
	if originalReq.Acquire != replayedReq.Acquire ||
		originalReq.Timeout != replayedReq.Timeout ||
		originalReq.ResponseStartTimeout != replayedReq.ResponseStartTimeout ||
		originalReq.InferenceTimeout != replayedReq.InferenceTimeout ||
		originalReq.Attribution != replayedReq.Attribution ||
		!reflect.DeepEqual(originalReq.ResponseSchema, replayedReq.ResponseSchema) {
		t.Fatalf("replayed request differs:\noriginal=%+v\nreplayed=%+v", originalReq, replayedReq)
	}
	if originalReq.Acquire.AccountSlotID != "slot-next" || originalReq.Acquire.implicitDefault ||
		originalReq.Acquire.Model != "claude-nondefault-medium" || originalReq.Acquire.Effort != "high" ||
		originalReq.Acquire.Harness != BackendClaude || originalReq.Acquire.SystemPrompt != "Nondefault migration summary prompt." ||
		originalReq.Attribution.Tier != "medium" || originalReq.Attribution.Session != id || originalReq.Attribution.Role != summaryRolePrimary {
		t.Fatalf("original request route = acquire=%+v attribution=%+v", originalReq.Acquire, originalReq.Attribution)
	}
	for _, want := range []string{
		"nondefault state agenda", "nondefault state todo", "held mail body: confirm route",
		"prior preference alpha", "prior current work beta", "pre-freeze task alpha", "pre-freeze answer beta",
	} {
		if !strings.Contains(originalReq.Prompt, want) {
			t.Fatalf("original prompt missing %q:\n%s", want, originalReq.Prompt)
		}
	}
	if frozen.Audit.Compaction == nil || frozen.Audit.Compaction.ID != "prior-replay-cut" {
		t.Fatalf("frozen prior audit cut = %+v, want prior-replay-cut", frozen.Audit.Compaction)
	}
}

// TestMigrationSnapshotDecodedFoldCancellation verifies a rehydrated snapshot
// propagates context cancellation instead of falling back mechanically.
func TestMigrationSnapshotDecodedFoldCancellation(t *testing.T) {
	h, pool, id, _ := startSnapshotFoldFixture(t)
	release := closeSummaryPoolOnce(pool)
	defer release()
	c := h.runner.resident(id)
	frozen, _, err := c.freezeMigration(context.Background(), nil)
	if err != nil {
		t.Fatalf("freezeMigration: %v", err)
	}
	raw, err := frozen.marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	decoded, err := decodeMigrationSnapshot(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got string
	var fallback bool
	var foldErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, fallback, foldErr = h.runner.foldMigration(ctx, decoded, false)
	}()
	awaitSummaryRequest(t, pool)
	cancel()
	wstestutil.WaitSignal(t, "decoded canceled fold to exit", done)
	if !errors.Is(foldErr, context.Canceled) || fallback || got != "" {
		t.Fatalf("decoded canceled fold = %q fallback=%v err=%v", got, fallback, foldErr)
	}
}

type observedSummaryPool struct {
	*controlledSummaryPool
	cache  wscompact.WindowCache
	window int64
}

func (p *observedSummaryPool) summaryWindowCache() *wscompact.WindowCache { return &p.cache }

func (p *observedSummaryPool) probeSummaryWindow(context.Context, AcquireSpec) (int64, error) {
	return p.window, nil
}

// TestMigrationSnapshotFoldPassCapFallback drives the read-only fold beyond its
// pass cap with a small observed window and verifies the deterministic
// mechanical fallback result without accepting discarded intermediate passes.
func TestMigrationSnapshotFoldPassCapFallback(t *testing.T) {
	h, pool, id, _ := startSnapshotFoldFixture(t)
	release := closeSummaryPoolOnce(pool)
	defer release()
	observed := &observedSummaryPool{controlledSummaryPool: pool, window: 20_000}
	w := h.runner.compactionSummaryWiring()
	w.Pool = observed
	h.runner.SetCompactionSummary(w)
	NotifyCompactionConfigChanged()

	c := h.runner.resident(id)
	frozen, _, err := c.freezeMigration(context.Background(), nil)
	if err != nil {
		t.Fatalf("freezeMigration: %v", err)
	}
	if !frozen.Route.Enabled {
		t.Fatalf("frozen route disabled: %+v", frozen.Route)
	}
	events := make([]wsaudit.Envelope, 40)
	for i := range events {
		events[i] = wsaudit.Envelope{
			V: wsaudit.SchemaVersion, ID: fmt.Sprintf("pass-event-%02d", i), Seq: uint64(i + 1),
			Session: id, Harness: BackendClaude, Kind: wsaudit.KindAssistantText,
			At: time.Unix(int64(i+1), 0).UTC(), ModelSeen: true,
			Out: fmt.Sprintf("pass-event-%02d ", i) + strings.Repeat("z", 1500),
		}
	}
	frozen.Audit = migrationAuditSnapshot{Events: events, Available: true, OK: true, Status: wscompact.EvidenceAvailable}
	frozen.HasDelta = true

	results := make([]summaryPoolResult, summaryFoldMaxPasses+4)
	for i := range results {
		results[i] = summaryPoolResult{raw: fmt.Sprintf(`{"current_work":"accepted pass result %d"}`, i+1)}
	}
	reset := func() {
		pool.mu.Lock()
		pool.requests = nil
		pool.results = append([]summaryPoolResult(nil), results...)
		pool.mu.Unlock()
	}
	reset()
	release()

	first, firstFallback, err := h.runner.foldMigration(context.Background(), frozen, false)
	if err != nil || !firstFallback {
		t.Fatalf("pass-cap fold = fallback=%v err=%v", firstFallback, err)
	}
	if !strings.Contains(first, "<compaction-checkpoint") || !strings.Contains(first, "<dialog>") ||
		strings.Contains(first, "accepted pass result") {
		t.Fatalf("pass-cap fallback checkpoint mismatch:\n%s", first)
	}
	pool.mu.Lock()
	calls := len(pool.requests)
	pool.mu.Unlock()
	if calls == 0 || calls >= summaryFoldMaxPasses {
		t.Fatalf("pass-cap pool calls = %d, want 1..%d", calls, summaryFoldMaxPasses-1)
	}

	reset()
	second, secondFallback, err := h.runner.foldMigration(context.Background(), frozen, false)
	if err != nil || !secondFallback {
		t.Fatalf("second pass-cap fold = fallback=%v err=%v", secondFallback, err)
	}
	if second != first {
		t.Fatalf("pass-cap fallback not deterministic:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}
