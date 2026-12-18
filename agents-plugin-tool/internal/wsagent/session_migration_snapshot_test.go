package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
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
		{"live failure fallback", func(p *controlledSummaryPool) {
			p.results = []summaryPoolResult{{err: errors.New("live fold failure")}}
		}},
		{"live timeout fallback", func(p *controlledSummaryPool) {
			p.results = []summaryPoolResult{{err: ErrResponseStartTimeout}}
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
	if !c.do(func() {
		if c.summaryPending != beforeSummaryPending || c.compactCommand != beforeCompactCommand ||
			c.cmpCount != beforeCmpCount || c.cmpGeneration != beforeCmpGeneration ||
			c.turnGen.Load() != beforeTurnGen || c.sends != beforeSends || c.pageInputs != beforePageInputs ||
			!reflect.DeepEqual(c.r.compactionState(c.rec.ReplyID)(time.Time{}), beforeCompState) ||
			c.live.st.Snapshot(c.r.opts.Now().UnixMilli()).Lead.Phase != beforeLivePhase {
			t.Fatalf("source rotation/live state mutated")
		}
	}) {
		t.Fatal("source loop closed after fold")
	}
	if h.holder(id) != holder {
		t.Fatalf("source holder changed from %q to %q", holder, h.holder(id))
	}
	_ = holder
}
