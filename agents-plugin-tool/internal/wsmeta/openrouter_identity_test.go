package wsmeta

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openRouterFixtureFingerprint(seed string) string {
	sum := sha256.Sum256([]byte("wsmeta-openrouter-fixture:" + seed))
	return hex.EncodeToString(sum[:])
}

func openRouterIdentityRow(t *testing.T, rows []HarnessTokenUsageBucket, bucketStart int64, harness, model, fingerprint string) HarnessTokenUsageBucket {
	t.Helper()
	for _, r := range rows {
		if r.BucketStart == bucketStart && r.Harness == harness && r.Model == model && r.OpenRouterFingerprint == fingerprint {
			return r
		}
	}
	t.Fatalf("missing OpenRouter row bucket=%d harness=%s model=%s fingerprint=%q in %+v", bucketStart, harness, model, fingerprint, rows)
	return HarnessTokenUsageBucket{}
}

func openRouterCountIdentityRows(rows []HarnessTokenUsageBucket, bucketStart int64, harness, model string) int {
	n := 0
	for _, r := range rows {
		if r.BucketStart == bucketStart && r.Harness == harness && r.Model == model {
			n++
		}
	}
	return n
}

func openRouterDatabaseBytesContain(t *testing.T, dir, needle string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, DBName))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(data, []byte(needle))
}

func TestOpenRouterFingerprintValidationAndMalformedUnattributed(t *testing.T) {
	fpA := openRouterFixtureFingerprint("a")
	fpB := openRouterFixtureFingerprint("b")
	if !ValidOpenRouterFingerprint(fpA) || !ValidOpenRouterFingerprint(fpB) || fpA == fpB {
		t.Fatalf("fixture fingerprints invalid: %q %q", fpA, fpB)
	}
	rawSecret := "fixture-raw-openrouter-key-material"
	for _, bad := range []string{
		"", " ", fpA + " ", " " + fpA, strings.ToUpper(fpA),
		fpA[:63], fpA + "0", "g" + fpA[1:], "sha256:" + fpA, rawSecret,
	} {
		if ValidOpenRouterFingerprint(bad) {
			t.Fatalf("malformed fingerprint %q accepted", bad)
		}
	}

	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	base := int64(20000)*UsageDayMs + 12*hcHour
	mk := func(id, reply, kind, fp, provider string, input int64) HarnessCostEvent {
		ev := hcEvent(id, reply, base)
		ev.Model = "openrouter/vendor/model-a"
		ev.AccountKey = "slot-work"
		ev.EventKind = kind
		ev.Provider = provider
		ev.OpenRouterFingerprint = fp
		ev.InputTokens = input
		return ev
	}
	aMsg := mk("a-msg", "r-a", "message", fpA, ProviderOpenRouter, 10)
	aMsg.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}
	aComp := mk("a-comp", "r-a", "compaction", fpA, ProviderOpenRouter, 3)
	aComp.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(false)}
	bMsg := mk("b-msg", "r-b", "message", fpB, ProviderOpenRouter, 5)
	bMsg.Cost = ReportedCost{Total: hcF(0.5), TotalFromProvider: hcB(true)}
	legacy := mk("legacy", "r-old", "message", "", ProviderOpenRouter, 1)
	legacy.Cost = ReportedCost{Total: hcF(0.75), TotalFromProvider: hcB(true)}
	malformed := mk("malformed", "r-bad", "message", rawSecret, ProviderOpenRouter, 2)
	malformedUpper := mk("malformed-upper", "r-bad2", "message", strings.ToUpper(fpB), ProviderOpenRouter, 4)
	otherProvider := mk("other-provider", "r-openai", "message", fpA, "openai", 7)

	accepted := map[string]bool{}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:      []HarnessCostEvent{aMsg, aMsg, aComp, bMsg, legacy, malformed, malformedUpper, otherProvider},
		AcceptedCostIDs: accepted,
	}, nil)
	for _, id := range []string{"a-msg", "a-comp", "b-msg", "legacy", "malformed", "malformed-upper", "other-provider"} {
		if !accepted[id] {
			t.Fatalf("accepted missing %q: %v", id, accepted)
		}
	}
	if len(accepted) != 7 {
		t.Fatalf("accepted = %v, want 7 unique events", accepted)
	}
	// Replay of every event, including malformed identity, must change nothing.
	replay := map[string]bool{"stale": true}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:      []HarnessCostEvent{aMsg, aComp, bMsg, legacy, malformed, malformedUpper, otherProvider},
		AcceptedCostIDs: replay,
	}, nil)
	if len(replay) != 0 {
		t.Fatalf("replay accepted = %v", replay)
	}

	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	const modelA = "vendor/model-a"
	if got := openRouterCountIdentityRows(snap.OpenRouterUsage, 0, HarnessPiRPC, modelA); got != 3 {
		t.Fatalf("lifetime identity rows = %d, want 3 (fpA, fpB, unattributed): %+v", got, snap.OpenRouterUsage)
	}
	aRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelA, fpA)
	if aRow.InputTokens != 13 || aRow.OutputTokens != 4 || aRow.Turns != 2 {
		t.Fatalf("fpA lifetime = %+v", aRow)
	}
	wantA := hcAttr(hcShare(0.125, 1, 10, 2, 3, 4), hcShare(0.25, 1, 3, 2, 3, 4))
	if aRow.Attribution != wantA {
		t.Fatalf("fpA attribution = %+v, want %+v", aRow.Attribution, wantA)
	}
	bRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelA, fpB)
	if bRow.InputTokens != 5 || bRow.Turns != 1 || bRow.Attribution.ProviderActual.USD != 0.5 {
		t.Fatalf("fpB lifetime = %+v", bRow)
	}
	unattributed := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelA, "")
	if unattributed.InputTokens != 7 || unattributed.Turns != 3 || unattributed.Attribution.ProviderActual.USD != 0.75 ||
		unattributed.Attribution.ProviderActual.Events != 1 {
		t.Fatalf("unattributed lifetime = %+v", unattributed)
	}
	bucketStart := FloorWerkBucketStart(base)
	if got := openRouterCountIdentityRows(snap.OpenRouterUsage, bucketStart, HarnessPiRPC, modelA); got != 3 {
		t.Fatalf("detail identity rows = %d, want 3: %+v", got, snap.OpenRouterUsage)
	}
	for _, row := range snap.OpenRouterUsage {
		if row.AccountKey != "" {
			t.Fatalf("account key changed from collapsed projection: %+v", row)
		}
		if row.OpenRouterFingerprint != "" && !ValidOpenRouterFingerprint(row.OpenRouterFingerprint) {
			t.Fatalf("invalid snapshot fingerprint: %+v", row)
		}
	}
	encodedJSON, err := json.Marshal(aRow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedJSON), fpA) || strings.Contains(string(encodedJSON), "Fingerprint") {
		t.Fatalf("snapshot fingerprint leaked into JSON: %s", encodedJSON)
	}

	if got := hcCount(t, s, "harness_cost_event_kinds", ""); got != 3 {
		t.Fatalf("mapping rows = %d, want 3 (fpA/message, fpA/compaction, fpB/message)", got)
	}
	var encodedA string
	if err := s.read(context.Background(), func(q querier) error {
		return q.QueryRowContext(context.Background(),
			`SELECT encoded_kind FROM harness_cost_event_kinds WHERE event_kind = 'message' AND fingerprint = ?`, fpA,
		).Scan(&encodedA)
	}); err != nil {
		t.Fatal(err)
	}
	if encodedA == "message" || encodedA != openRouterEnrichedEventKind("message", fpA) ||
		strings.Contains(encodedA, fpA) || !strings.HasPrefix(encodedA, openRouterEventKindPrefix) {
		t.Fatalf("encoded kind = %q", encodedA)
	}
	rows := hcCostRows(t, s)
	rawKinds := map[string]string{}
	for _, r := range rows {
		rawKinds[r.EventID] = r.EventKind
		if r.EventID != "other-provider" && r.AccountKey != "slot-work" {
			t.Fatalf("bound slot account key changed on row %+v", r)
		}
	}
	if rawKinds["a-msg"] != encodedA {
		t.Fatalf("a-msg stored kind = %q, want %q", rawKinds["a-msg"], encodedA)
	}
	for _, id := range []string{"legacy", "malformed", "malformed-upper", "other-provider"} {
		if rawKinds[id] != "message" {
			t.Fatalf("%s stored kind = %q, want legacy message", id, rawKinds[id])
		}
	}
	if got := hcCount(t, s, "harness_cost_event_kinds", "fingerprint LIKE '%fixture-raw-openrouter-key-material%' OR event_kind LIKE '%fixture-raw-openrouter-key-material%' OR encoded_kind LIKE '%fixture-raw-openrouter-key-material%'"); got != 0 {
		t.Fatalf("raw secret stored in mapping rows = %d", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if openRouterDatabaseBytesContain(t, dir, rawSecret) {
		t.Fatal("raw secret persisted in SQLite database")
	}
}

func TestOpenRouterFingerprintAdmissionDetailExpiryCarryAndReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	base := int64(20000)*UsageDayMs + 12*hcHour
	fpA := openRouterFixtureFingerprint("detail-a")
	fpB := openRouterFixtureFingerprint("detail-b")
	mk := func(id, reply, kind, fp string, ts, input int64) HarnessCostEvent {
		ev := hcEvent(id, reply, ts)
		ev.Model = "openrouter/vendor/model-b"
		ev.AccountKey = "slot-bound"
		ev.ProjectRoot = "/proj-bound"
		ev.EventKind = kind
		ev.OpenRouterFingerprint = fp
		ev.InputTokens = input
		return ev
	}
	detailA := mk("detail-a", "r-a", "message", fpA, base, 10)
	detailA.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}
	detailAComp := mk("detail-a-comp", "r-a", "compaction", fpA, base+10*60*1000, 3)
	detailAComp.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(false)}
	detailB := mk("detail-b", "r-b", "message", fpB, base+20*60*1000, 5)
	detailB.Cost = ReportedCost{Total: hcF(0.5), TotalFromProvider: hcB(true)}
	legacy := mk("legacy", "r-legacy", "message", "", base+30*60*1000, 1)
	legacy.Cost = ReportedCost{Total: hcF(0.75), TotalFromProvider: hcB(true)}

	accepted := map[string]bool{}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:      []HarnessCostEvent{detailA, detailA, detailAComp, detailB, legacy},
		AcceptedCostIDs: accepted,
	}, nil)
	if len(accepted) != 4 {
		t.Fatalf("initial accepted = %v", accepted)
	}
	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const modelB = "vendor/model-b"
	detailBucket := FloorWerkBucketStart(base)
	if got := openRouterCountIdentityRows(snap.OpenRouterUsage, detailBucket, HarnessPiRPC, modelB); got != 3 {
		t.Fatalf("initial detail identity rows = %d, want 3: %+v", got, snap.OpenRouterUsage)
	}
	if r := openRouterIdentityRow(t, snap.OpenRouterUsage, detailBucket, HarnessPiRPC, modelB, fpA); r.InputTokens != 13 || r.Turns != 2 {
		t.Fatalf("initial fpA detail = %+v", r)
	}

	// Replay before pruning stays idempotent.
	replay := map[string]bool{}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:      []HarnessCostEvent{detailA, detailAComp, detailB, legacy},
		AcceptedCostIDs: replay,
	}, nil)
	if len(replay) != 0 {
		t.Fatalf("pre-prune replay accepted = %v", replay)
	}

	cutoff := FloorHarnessBucketStart(base + hcHour)
	lateA := mk("late-a", "r-a", "message", fpA, cutoff-30*1000, 7)
	lateA.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
	accepted = map[string]bool{}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:           []HarnessCostEvent{lateA},
		AcceptedCostIDs:      accepted,
		SessionPruneBeforeMs: cutoff,
	}, nil)
	if !accepted["late-a"] {
		t.Fatalf("late fingerprinted event not accepted: %v", accepted)
	}
	if got := hcCount(t, s, "harness_cost_events", "substr(event_id,1,6) <> 'carry:'"); got != 0 {
		t.Fatalf("expired detail rows remained = %d", got)
	}
	if got := hcCount(t, s, "harness_cost_events", "substr(event_id,1,6) = 'carry:'"); got != 4 {
		t.Fatalf("carry rows after fold = %d, want 4: %v", got, hcCostRows(t, s))
	}
	snap, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := openRouterCountIdentityRows(snap.OpenRouterUsage, 0, HarnessPiRPC, modelB); got != 3 {
		t.Fatalf("lifetime identity rows after carry = %d, want 3: %+v", got, snap.OpenRouterUsage)
	}
	if got := len(snap.OpenRouterUsage); got != 3 {
		t.Fatalf("snapshot rows after carry = %d, want only 3 lifetime rows: %+v", got, snap.OpenRouterUsage)
	}
	aRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelB, fpA)
	if aRow.InputTokens != 20 || aRow.Turns != 3 {
		t.Fatalf("fpA carried lifetime = %+v", aRow)
	}
	wantA := hcAttr(hcShare(0.375, 2, 17, 4, 6, 8), hcShare(0.25, 1, 3, 2, 3, 4))
	if aRow.Attribution != wantA {
		t.Fatalf("fpA carried attribution = %+v, want %+v", aRow.Attribution, wantA)
	}
	if bRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelB, fpB); bRow.InputTokens != 5 || bRow.Attribution.ProviderActual.USD != 0.5 {
		t.Fatalf("fpB carried lifetime = %+v", bRow)
	}
	if legacyRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelB, ""); legacyRow.InputTokens != 1 || legacyRow.Attribution.ProviderActual.USD != 0.75 {
		t.Fatalf("unattributed carried lifetime = %+v", legacyRow)
	}

	// A fresh detail bucket only contains its own fingerprint and joins lifetime separately.
	freshTs := cutoff + 3*hcHour
	freshB := mk("fresh-b", "r-fresh", "message", fpB, freshTs, 4)
	freshB.Cost = ReportedCost{Total: hcF(0.1), TotalFromProvider: hcB(true)}
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{freshB}}, nil)
	snap, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	freshBucket := FloorWerkBucketStart(freshTs)
	if got := openRouterCountIdentityRows(snap.OpenRouterUsage, freshBucket, HarnessPiRPC, modelB); got != 1 {
		t.Fatalf("fresh detail rows = %d, want 1: %+v", got, snap.OpenRouterUsage)
	}
	if row := openRouterIdentityRow(t, snap.OpenRouterUsage, freshBucket, HarnessPiRPC, modelB, fpB); row.InputTokens != 4 {
		t.Fatalf("fresh fpB detail = %+v", row)
	}
	if bRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelB, fpB); bRow.InputTokens != 9 || bRow.Turns != 2 {
		t.Fatalf("fpB lifetime after fresh = %+v", bRow)
	}

	// Replaying a pruned detail id stays blocked and leaves carry totals unchanged.
	replay = map[string]bool{}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:      []HarnessCostEvent{detailA},
		AcceptedCostIDs: replay,
	}, nil)
	if len(replay) != 0 {
		t.Fatalf("post-prune replay accepted = %v", replay)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap2.OpenRouterUsage) != len(snap.OpenRouterUsage) {
		t.Fatalf("reopened rows = %d, want %d", len(snap2.OpenRouterUsage), len(snap.OpenRouterUsage))
	}
	reopenedB := openRouterIdentityRow(t, snap2.OpenRouterUsage, 0, HarnessPiRPC, modelB, fpB)
	if reopenedB.InputTokens != 9 || reopenedB.Attribution != openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelB, fpB).Attribution {
		t.Fatalf("reopened fpB lifetime = %+v", reopenedB)
	}
	if reopenedFresh := openRouterIdentityRow(t, snap2.OpenRouterUsage, freshBucket, HarnessPiRPC, modelB, fpB); reopenedFresh.InputTokens != 4 {
		t.Fatalf("reopened fresh detail = %+v", reopenedFresh)
	}
}

func TestOpenRouterFingerprintOldBinaryReadWriteSimulation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	base := int64(20000)*UsageDayMs + 12*hcHour
	fpA := openRouterFixtureFingerprint("oldbin-a")
	fpB := openRouterFixtureFingerprint("oldbin-b")
	mk := func(id, reply, kind, fp string, ts, input int64, usd float64, providerActual bool) HarnessCostEvent {
		ev := hcEvent(id, reply, ts)
		ev.Model = "openrouter/vendor/model-c"
		ev.AccountKey = "slot-oldbin"
		ev.ProjectRoot = "/proj-oldbin"
		ev.EventKind = kind
		ev.OpenRouterFingerprint = fp
		ev.InputTokens = input
		ev.Cost = ReportedCost{Total: hcF(usd), TotalFromProvider: hcB(providerActual)}
		return ev
	}
	evA := mk("new-a", "r-a", "message", fpA, base, 10, 0.125, true)
	evB := mk("new-b", "r-b", "message", fpB, base+10*60*1000, 5, 0.25, false)
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{evA, evB}}, nil)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an older schema-1 binary: it knows nothing about the mapping
	// table and writes only harness_cost_events, then folds expired detail rows
	// through the unchanged opaque event_kind grouping SQL.
	raw, err := sql.Open("sqlite", filepath.Join(dir, DBName))
	if err != nil {
		t.Fatal(err)
	}
	oldEv := hcEvent("old-writer", "r-old", base+30*60*1000)
	oldEv.Model = "openrouter/vendor/model-c"
	oldEv.AccountKey = "slot-legacy"
	oldEv.ProjectRoot = "/proj-oldbin"
	oldEv.EventKind = "message"
	oldEv.InputTokens = 2
	oldEv.Cost = ReportedCost{Total: hcF(0.5), TotalFromProvider: hcB(true)}
	args := harnessCostEventArgs(oldEv.EventID, oldEv, HarnessCostProvenanceProviderActual, 1)
	if _, err := raw.Exec(`INSERT INTO harness_cost_events (`+harnessCostEventColumns+`) VALUES (`+harnessCostEventPlaceholders+`)`, args...); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT OR IGNORE INTO harness_cost_seen(event_id, ts_ms) VALUES (?, ?)`, oldEv.EventID, oldEv.TsMs); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	cutoff := FloorHarnessBucketStart(base + hcHour)
	if _, err := raw.Exec(harnessCostCarryFoldSQL, HarnessCostCarryPrefix, cutoff); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(harnessCostExpiryDeleteSQL, cutoff); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if got := hcCount(t, reopened, "harness_cost_events", "substr(event_id,1,6) = 'carry:'"); got != 3 {
		t.Fatalf("old-binary folded carry rows = %d, want 3: %v", got, hcCostRows(t, reopened))
	}
	if got := hcCount(t, reopened, "harness_cost_event_kinds", ""); got != 2 {
		t.Fatalf("mapping rows after old-binary fold = %d, want 2", got)
	}
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const modelC = "vendor/model-c"
	if got := openRouterCountIdentityRows(snap.OpenRouterUsage, 0, HarnessPiRPC, modelC); got != 3 {
		t.Fatalf("old-binary carry lifetime rows = %d, want 3 (fpA, fpB, unattributed): %+v", got, snap.OpenRouterUsage)
	}
	if got := len(snap.OpenRouterUsage); got != 3 {
		t.Fatalf("old-binary carry detail leaked into snapshot: %+v", snap.OpenRouterUsage)
	}
	if aRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelC, fpA); aRow.InputTokens != 10 || aRow.Attribution.ProviderActual.USD != 0.125 {
		t.Fatalf("fpA identity lost across old-binary fold = %+v", aRow)
	}
	if bRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelC, fpB); bRow.InputTokens != 5 || bRow.Attribution.PiEstimate.USD != 0.25 {
		t.Fatalf("fpB identity lost across old-binary fold = %+v", bRow)
	}
	if legacyRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelC, ""); legacyRow.InputTokens != 2 || legacyRow.Attribution.ProviderActual.USD != 0.5 {
		t.Fatalf("old-writer row not unattributed or legacy attribution changed = %+v", legacyRow)
	}

	// New binary continues after the old binary folded detail.
	afterTs := cutoff + 3*hcHour
	evA2 := mk("new-a2", "r-a2", "message", fpA, afterTs, 6, 0.375, true)
	accepted := map[string]bool{}
	hcFlush(t, reopened, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{evA2}, AcceptedCostIDs: accepted}, nil)
	if !accepted["new-a2"] {
		t.Fatalf("post-old-binary new event rejected: %v", accepted)
	}
	snap, err = reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if aRow := openRouterIdentityRow(t, snap.OpenRouterUsage, 0, HarnessPiRPC, modelC, fpA); aRow.InputTokens != 16 || aRow.Turns != 2 ||
		math.Abs(aRow.Attribution.ProviderActual.USD-0.5) > 1e-9 {
		t.Fatalf("post-old-binary fpA lifetime = %+v", aRow)
	}
	if detail := openRouterIdentityRow(t, snap.OpenRouterUsage, FloorWerkBucketStart(afterTs), HarnessPiRPC, modelC, fpA); detail.InputTokens != 6 {
		t.Fatalf("post-old-binary fpA detail = %+v", detail)
	}
}

func TestOpenRouterKeyBalancePersistencePruneStaleReopenAndSchemaV1(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	var storedVersion string
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&storedVersion)
	}); err != nil || storedVersion != "1" {
		t.Fatalf("stored schema version = %q, err=%v", storedVersion, err)
	}

	fpA := openRouterFixtureFingerprint("balance-a")
	fpB := openRouterFixtureFingerprint("balance-b")
	rawSecret := "fixture-raw-openrouter-key-balance-material"
	base := FloorWerkBucketStart(int64(20000)*UsageDayMs + 12*hcHour)
	oldBucket := FloorWerkBucketStart(base - 20*24*hcHour)
	keepBucket := base
	keepLater := base + WerkUsageBucketMs
	legacyBucket := base - WerkUsageBucketMs

	if err := s.UpsertOpenRouterBalanceBucket(ctx, OpenRouterBalanceBucket{
		BucketStart: legacyBucket, BalanceUSD: 100, TotalCredits: 200, TotalUsage: 100, TopupUSD: 5, UpdatedAt: legacyBucket + 100,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpA, OpenRouterBalanceBucket{
		BucketStart: oldBucket, BalanceUSD: 50, TotalCredits: 100, TotalUsage: 50, UpdatedAt: oldBucket + 100,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpA, OpenRouterBalanceBucket{
		BucketStart: keepBucket, BalanceUSD: 88, TotalCredits: 150, TotalUsage: 62, TopupUSD: 50, UpdatedAt: keepBucket + 5000,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpB, OpenRouterBalanceBucket{
		BucketStart: oldBucket, BalanceUSD: 40, TotalCredits: 80, TotalUsage: 40, UpdatedAt: oldBucket + 200,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpB, OpenRouterBalanceBucket{
		BucketStart: keepLater, BalanceUSD: 30, TotalCredits: 90, TotalUsage: 60, UpdatedAt: keepLater + 100,
	}, 0); err != nil {
		t.Fatal(err)
	}
	// Stale probe must not overwrite the newer row.
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpA, OpenRouterBalanceBucket{
		BucketStart: keepBucket, BalanceUSD: 10, TotalCredits: 20, TotalUsage: 10, UpdatedAt: keepBucket + 2000,
	}, 0); err != nil {
		t.Fatal(err)
	}
	// Equal/newer UpdatedAt advances the row.
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpA, OpenRouterBalanceBucket{
		BucketStart: keepBucket, BalanceUSD: 85, TotalCredits: 150, TotalUsage: 65, TopupUSD: 50, UpdatedAt: keepBucket + 8000,
	}, 0); err != nil {
		t.Fatal(err)
	}

	// Invalid fingerprints and malformed values commit nothing, including raw key-shaped input.
	for _, bad := range []string{"", " ", strings.ToUpper(fpA), strings.Repeat("a", 63), " " + fpA, fpA + "0", rawSecret} {
		if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, bad, OpenRouterBalanceBucket{
			BucketStart: keepLater, BalanceUSD: 999, TotalCredits: 999, TotalUsage: 999, UpdatedAt: keepLater + 9999,
		}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpA, OpenRouterBalanceBucket{
		BucketStart: keepLater, BalanceUSD: math.NaN(), TotalCredits: 10, UpdatedAt: keepLater + 9999,
	}, 0); err != nil {
		t.Fatal(err)
	}

	// Pruning advances for fpB and removes expired old buckets across keys.
	if err := s.UpsertOpenRouterKeyBalanceBucket(ctx, fpB, OpenRouterBalanceBucket{
		BucketStart: keepLater, BalanceUSD: 25, TotalCredits: 90, TotalUsage: 65, TopupUSD: 10, UpdatedAt: keepLater + 900,
	}, keepBucket); err != nil {
		t.Fatal(err)
	}
	if got := hcCount(t, s, "openrouter_key_balance_buckets", "bucket_start < ?", keepBucket); got != 0 {
		t.Fatalf("expired key balance buckets = %d, want 0", got)
	}

	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.OpenRouterBalanceBuckets) != 1 || len(snap.OpenRouterKeyBalances) != 2 {
		t.Fatalf("legacy=%+v keyed=%+v", snap.OpenRouterBalanceBuckets, snap.OpenRouterKeyBalances)
	}
	if _, ok := snap.OpenRouterBalanceBuckets[legacyBucket]; !ok {
		t.Fatalf("legacy singleton changed: %+v", snap.OpenRouterBalanceBuckets)
	}
	if _, ok := snap.OpenRouterBalanceBuckets[keepBucket]; ok {
		t.Fatalf("legacy singleton received keyed rows: %+v", snap.OpenRouterBalanceBuckets)
	}
	if len(snap.OpenRouterKeyBalances[fpA]) != 1 || len(snap.OpenRouterKeyBalances[fpB]) != 1 {
		t.Fatalf("keyed balances not pruned per key: %+v", snap.OpenRouterKeyBalances)
	}
	if _, ok := snap.OpenRouterKeyBalances[fpA][oldBucket]; ok {
		t.Fatalf("old bucket retained for fpA: %+v", snap.OpenRouterKeyBalances[fpA])
	}
	gotA := snap.OpenRouterKeyBalances[fpA][keepBucket]
	if math.Abs(gotA.BalanceUSD-85) > 1e-9 || math.Abs(gotA.TotalCredits-150) > 1e-9 ||
		math.Abs(gotA.TotalUsage-65) > 1e-9 || math.Abs(gotA.TopupUSD-50) > 1e-9 || gotA.UpdatedAt != keepBucket+8000 {
		t.Fatalf("stale/newest fpA bucket = %+v", gotA)
	}
	gotB := snap.OpenRouterKeyBalances[fpB][keepLater]
	if math.Abs(gotB.BalanceUSD-25) > 1e-9 || math.Abs(gotB.TopupUSD-10) > 1e-9 || gotB.UpdatedAt != keepLater+900 {
		t.Fatalf("fpB bucket = %+v", gotB)
	}
	for _, bad := range []string{"", strings.ToUpper(fpA), rawSecret} {
		if _, ok := snap.OpenRouterKeyBalances[bad]; ok {
			t.Fatalf("invalid fingerprint %q loaded", bad)
		}
	}
	for _, row := range snap.OpenRouterUsage {
		if row.OpenRouterFingerprint != "" {
			t.Fatalf("unexpected usage row %+v", row)
		}
	}
	if got := hcCount(t, s, "openrouter_balance_buckets", ""); got != 1 {
		t.Fatalf("legacy singleton rows = %d, want 1", got)
	}
	if got := hcCount(t, s, "openrouter_key_balance_buckets", ""); got != 2 {
		t.Fatalf("keyed balance rows = %d, want 2", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if openRouterDatabaseBytesContain(t, dir, rawSecret) {
		t.Fatal("raw secret persisted in SQLite database")
	}

	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap2.OpenRouterKeyBalances) != 2 || len(snap2.OpenRouterBalanceBuckets) != 1 {
		t.Fatalf("reopened maps legacy=%+v keyed=%+v", snap2.OpenRouterBalanceBuckets, snap2.OpenRouterKeyBalances)
	}
	if got := snap2.OpenRouterKeyBalances[fpA][keepBucket]; math.Abs(got.BalanceUSD-85) > 1e-9 || got.UpdatedAt != keepBucket+8000 {
		t.Fatalf("reopened fpA bucket = %+v", got)
	}
	if got := snap2.OpenRouterKeyBalances[fpB][keepLater]; math.Abs(got.BalanceUSD-25) > 1e-9 || got.UpdatedAt != keepLater+900 {
		t.Fatalf("reopened fpB bucket = %+v", got)
	}
}
