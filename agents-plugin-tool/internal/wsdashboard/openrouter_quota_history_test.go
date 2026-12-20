package wsdashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// SQLite/file persistence tests for the dedicated "openrouter" quota
// history namespace. Stores are real wsmeta SQLite stores reopened through
// the production snapshot path; no schema is hand-mirrored here. Legacy
// simulation replays the base (c261fb2c88) default/Codex/AgY validators
// against stored bodies and appends through MutateUsageHistory scoped to
// each legacy history key.

type orQuotaMetaEnv struct {
	t       *testing.T
	metaDir string
	dir     string
	s       *planUsageStore
	meta    *wsmeta.Store
	states  map[string]*openRouterKeyState
}

func orQuotaNewMetaEnv(t *testing.T) *orQuotaMetaEnv {
	t.Helper()
	e := &orQuotaMetaEnv{
		t: t, metaDir: filepath.Join(t.TempDir(), "dashboard"),
		dir: t.TempDir(), states: map[string]*openRouterKeyState{},
	}
	e.open()
	t.Cleanup(e.close)
	return e
}

func (e *orQuotaMetaEnv) open() {
	e.t.Helper()
	ctx := context.Background()
	meta, err := wsmeta.Open(e.metaDir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := meta.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		e.t.Fatal(err)
	}
	snap, err := meta.Load(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	s, err := newPlanUsageStoreFromMeta(e.dir, e.t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		e.t.Fatal(err)
	}
	e.meta, e.s, e.states = meta, s, map[string]*openRouterKeyState{}
}

func (e *orQuotaMetaEnv) close() {
	if e.s != nil {
		e.s.close(context.Background())
		e.s = nil
	}
	if e.meta != nil {
		_ = e.meta.Close()
		e.meta = nil
	}
}

func (e *orQuotaMetaEnv) reopen() {
	e.t.Helper()
	e.close()
	e.open()
}

// schemaDumpClosedReopen dumps sqlite_master while no wsmeta connection
// is open, then reopens the environment for continued use.
func (e *orQuotaMetaEnv) schemaDumpClosedReopen() string {
	e.t.Helper()
	e.close()
	dump := orQuotaSchemaDump(e.t, e.metaDir)
	e.open()
	return dump
}

func (e *orQuotaMetaEnv) snapshot() *wsmeta.Snapshot {
	e.t.Helper()
	snap, err := e.meta.Load(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return snap
}

func (e *orQuotaMetaEnv) state(fp string) *openRouterKeyState {
	st := e.states[fp]
	if st == nil {
		st = &openRouterKeyState{}
		e.states[fp] = st
	}
	return st
}

func (e *orQuotaMetaEnv) accept(fp string, snap wscred.OpenRouterUsageSnapshot, nowMs int64) {
	e.t.Helper()
	orQuotaAcceptLocked(e.t, e.s, e.state(fp), fp, snap, nowMs)
}

type orQuotaStoredRow struct {
	Seq      int64
	Harness  string
	Group    string
	Kind     string
	Source   string
	ResetsAt int64
	AsOf     int64
	Percent  float64
	Body     string
}

func orQuotaRows(snap *wsmeta.Snapshot, history string) []orQuotaStoredRow {
	var out []orQuotaStoredRow
	for _, row := range snap.UsageHistory[history].Samples {
		out = append(out, orQuotaStoredRow{
			Seq: row.Seq, Harness: row.Harness, Group: row.Group, Kind: row.Kind,
			Source: row.Source, ResetsAt: row.ResetsAt, AsOf: row.AsOf,
			Percent: row.Percent, Body: string(row.Body),
		})
	}
	return out
}

func orQuotaRowsForSlot(rows []orQuotaStoredRow, slotID string) []orQuotaStoredRow {
	var out []orQuotaStoredRow
	for _, row := range rows {
		if row.Group == slotID {
			out = append(out, row)
		}
	}
	return out
}

func orQuotaSchemaDump(t *testing.T, metaDir string) string {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(metaDir, wsmeta.DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout(10000)`); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name, tbl_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var typ, name, tbl string
		var sqlText sql.NullString
		if err := rows.Scan(&typ, &name, &tbl, &sqlText); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, typ+"\x00"+name+"\x00"+tbl+"\x00"+sqlText.String)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(parts, "\n")
}

func orQuotaAppendHistory(t *testing.T, meta *wsmeta.Store, history string, samples []planUsageSample) {
	t.Helper()
	var adds []wsmeta.UsageSample
	for _, v := range samples {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		adds = append(adds, wsmeta.UsageSample{
			Harness: v.Harness, Group: v.Group, Kind: v.Kind, Source: v.Source,
			ResetsAt: v.ResetsAt, AsOf: v.AsOf, Percent: v.Percent, Body: body,
		})
	}
	if _, err := meta.MutateUsageHistory(context.Background(), history, adds, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// Base-commit legacy validators, replayed against stored bodies only.
func orQuotaLegacyDefaultValid(v planUsageSample) bool {
	if v.Group != "" {
		return false
	}
	sourceOK := v.Harness == "claude" && v.Source == "Claude push" ||
		v.Harness == "codex" && (v.Source == "via Codex CLI" || v.Source == "via Pi")
	kindOK := v.Kind == "seven_day" || v.Harness == "claude" && v.Kind == "five_hour"
	return sourceOK && kindOK && v.AsOf > 0 && v.ResetsAt >= 0 && validUsage(v.Percent)
}

func orQuotaLegacyCodexValid(v planUsageSample) bool {
	if v.Group != "" {
		return false
	}
	sourceOK := v.Harness == "codex" && (v.Source == "via Codex CLI" || v.Source == "via Pi")
	return sourceOK && v.Kind == "five_hour" && v.AsOf > 0 && v.ResetsAt >= 0 && validUsage(v.Percent)
}

func orQuotaLegacyAgyValid(v planUsageSample) bool {
	if v.Group != "gemini" && v.Group != "claude_gpt" {
		return false
	}
	kindOK := v.Kind == "five_hour" || v.Kind == "seven_day"
	return v.Harness == "agy" && v.Source == "via agy CLI" && kindOK &&
		v.AsOf > 0 && v.ResetsAt >= 0 && validUsage(v.Percent)
}

func orQuotaDecodeRow(t *testing.T, row orQuotaStoredRow) planUsageSample {
	t.Helper()
	var v planUsageSample
	if err := json.Unmarshal([]byte(row.Body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func orQuotaSeedLegacyHistories(t *testing.T, e *orQuotaMetaEnv, base int64) {
	t.Helper()
	orQuotaAppendHistory(t, e.meta, wsmeta.UsageHistoryDefault, []planUsageSample{{
		Harness: "codex", Kind: "seven_day", Source: "via Pi",
		ResetsAt: base + int64(24*time.Hour/time.Millisecond), AsOf: base, Percent: 11,
	}})
	orQuotaAppendHistory(t, e.meta, wsmeta.UsageHistoryCodex, []planUsageSample{{
		Harness: "codex", Kind: "five_hour", Source: "via Codex CLI",
		ResetsAt: base + int64(time.Hour/time.Millisecond), AsOf: base, Percent: 22,
	}})
	orQuotaAppendHistory(t, e.meta, wsmeta.UsageHistoryAgy, []planUsageSample{{
		Harness: "agy", Group: "gemini", Kind: "five_hour", Source: "via agy CLI",
		ResetsAt: base + int64(time.Hour/time.Millisecond), AsOf: base, Percent: 33,
	}})
}

func orQuotaSeedUSD(t *testing.T, e *orQuotaMetaEnv, fps []string, base int64) {
	t.Helper()
	bucket := wsmeta.OpenRouterBalanceBucket{
		BucketStart: base, BalanceUSD: 42.5, TotalCredits: 100, TotalUsage: 57.5, TopupUSD: 3, UpdatedAt: base,
	}
	if err := e.meta.UpsertOpenRouterBalanceBucket(context.Background(), bucket, 0); err != nil {
		t.Fatal(err)
	}
	for _, fp := range fps {
		if err := e.meta.UpsertOpenRouterKeyBalanceBucket(context.Background(), fp, bucket, 0); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenRouterQuotaSQLitePersistenceReopenIsolationAndNoSecrets(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)

	orQuotaSeedLegacyHistories(t, e, base)
	orQuotaSeedUSD(t, e, []string{fpA, fpB}, base)
	snapBefore := e.snapshot()
	legacyDefault := orQuotaRows(snapBefore, wsmeta.UsageHistoryDefault)
	legacyCodex := orQuotaRows(snapBefore, wsmeta.UsageHistoryCodex)
	legacyAgy := orQuotaRows(snapBefore, wsmeta.UsageHistoryAgy)
	if len(legacyDefault) != 1 || len(legacyCodex) != 1 || len(legacyAgy) != 1 {
		t.Fatalf("seeded legacy rows missing: %d/%d/%d", len(legacyDefault), len(legacyCodex), len(legacyAgy))
	}
	schemaBefore := e.schemaDumpClosedReopen()

	e.accept(fpA, orQuotaSnapshot(base, 50, 38.6655, orQuotaResetString(base+int64(3*24*time.Hour/time.Millisecond))), base)
	e.accept(fpB, orQuotaSnapshot(base, 50, 5, orQuotaResetString(base+int64(2*24*time.Hour/time.Millisecond))), base)

	snap := e.snapshot()
	rows := orQuotaRows(snap, openRouterQuotaHistoryStoreKey)
	if len(rows) != 2 {
		t.Fatalf("quota rows = %+v, want 2", rows)
	}
	bySlot := map[string]orQuotaStoredRow{rows[0].Group: rows[0], rows[1].Group: rows[1]}
	rowA, okA := bySlot[slotA]
	rowB, okB := bySlot[slotB]
	if !okA || !okB {
		t.Fatalf("quota row groups = %q/%q, want slot ids", rows[0].Group, rows[1].Group)
	}
	for _, tc := range []struct {
		row    orQuotaStoredRow
		slotID string
		want   float64
	}{{rowA, slotA, 77.331}, {rowB, slotB, 10}} {
		v := orQuotaDecodeRow(t, tc.row)
		if tc.row.Harness != "openrouter" || tc.row.Kind != "seven_day" || tc.row.Source != "via OpenRouter" ||
			tc.row.Group != tc.slotID || tc.row.AsOf != base || tc.row.Percent != tc.want {
			t.Fatalf("stored columns = %+v decoded=%+v", tc.row, v)
		}
		if v != (planUsageSample{
			Harness: "openrouter", Group: tc.slotID, Kind: "seven_day", Source: "via OpenRouter",
			SlotID: tc.slotID, ResetsAt: tc.row.ResetsAt, AsOf: base, Percent: tc.want,
		}) {
			t.Fatalf("stored body = %+v", v)
		}
		for _, secret := range []string{orQuotaFakeKeyA, orQuotaFakeKeyB, fpA, fpB} {
			if strings.Contains(tc.row.Body, secret) {
				t.Fatalf("stored body leaked secret material: %s", tc.row.Body)
			}
		}
		// Per-history seqs start at 0 in wsmeta, so identity is proven by
		// the group/body above rather than by a nonzero seq.
	}
	if got := e.schemaDumpClosedReopen(); got != schemaBefore {
		t.Fatalf("quota writes changed SQLite schema:\nbefore:\n%s\nafter:\n%s", schemaBefore, got)
	}
	if got := orQuotaRows(snap, wsmeta.UsageHistoryDefault); !reflect.DeepEqual(got, legacyDefault) {
		t.Fatalf("default history mutated by quota writes: %+v vs %+v", got, legacyDefault)
	}
	if got := orQuotaRows(snap, wsmeta.UsageHistoryCodex); !reflect.DeepEqual(got, legacyCodex) {
		t.Fatalf("codex history mutated by quota writes: %+v", got)
	}
	if got := orQuotaRows(snap, wsmeta.UsageHistoryAgy); !reflect.DeepEqual(got, legacyAgy) {
		t.Fatalf("agy history mutated by quota writes: %+v", got)
	}
	if len(snap.OpenRouterBalanceBuckets) != 1 || len(snap.OpenRouterKeyBalances[fpA]) != 1 ||
		len(snap.OpenRouterKeyBalances[fpB]) != 1 {
		t.Fatalf("USD buckets changed by quota writes: singleton=%+v keyed=%+v",
			snap.OpenRouterBalanceBuckets, snap.OpenRouterKeyBalances)
	}

	// Real reopen: rows survive byte-for-byte, and a duplicate/conflicting
	// or older replay against the restored high-water writes nothing.
	e.reopen()
	if got := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, rows) {
		t.Fatalf("quota rows changed across reopen: %+v vs %+v", got, rows)
	}
	snapA := orQuotaSnapshot(base, 50, 38.6655, orQuotaResetString(base+int64(3*24*time.Hour/time.Millisecond)))
	e.accept(fpA, snapA, base)
	if st := e.state(fpA); st.quota.Kind != "seven_day" || st.quota.Percent != 77.331 || st.quota.AsOf != base {
		t.Fatalf("identical replay after reopen did not align window: %+v", st.quota)
	}
	e.accept(fpA, orQuotaSnapshot(base, 50, 1, orQuotaResetString(base+int64(3*24*time.Hour/time.Millisecond))), base)
	e.accept(fpA, orQuotaSnapshot(base-1000, 50, 1, orQuotaResetString(base+int64(3*24*time.Hour/time.Millisecond))), base)
	if got := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, rows) {
		t.Fatalf("replay after reopen appended rows: %+v", got)
	}
}

func TestOpenRouterQuotaSQLiteLegacyReadAppendWriteSimulation(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	orQuotaSeedLegacyHistories(t, e, base)
	orQuotaSeedUSD(t, e, []string{fpA, fpB}, base)
	e.accept(fpA, orQuotaValidSnapshot(base, 10), base)
	e.accept(fpB, orQuotaValidSnapshot(base, 20), base)

	snap := e.snapshot()
	quotaBefore := orQuotaRows(snap, openRouterQuotaHistoryStoreKey)
	if len(quotaBefore) != 2 {
		t.Fatalf("quota rows = %+v", quotaBefore)
	}
	// Old-binary reader replay: every legacy document validates under the
	// base validators, and no legacy document contains an OpenRouter row.
	validators := map[string]func(planUsageSample) bool{
		wsmeta.UsageHistoryDefault: orQuotaLegacyDefaultValid,
		wsmeta.UsageHistoryCodex:   orQuotaLegacyCodexValid,
		wsmeta.UsageHistoryAgy:     orQuotaLegacyAgyValid,
	}
	for history, valid := range validators {
		for _, row := range orQuotaRows(snap, history) {
			if row.Harness == "openrouter" {
				t.Fatalf("openrouter row leaked into legacy history %q", history)
			}
			if !valid(orQuotaDecodeRow(t, row)) {
				t.Fatalf("base validator rejected stored %s row %+v", history, row)
			}
		}
	}
	// The quota rows themselves are exactly what the legacy validators
	// reject, which is why they live in their own namespace.
	for _, row := range quotaBefore {
		v := orQuotaDecodeRow(t, row)
		if orQuotaLegacyDefaultValid(v) || orQuotaLegacyCodexValid(v) || orQuotaLegacyAgyValid(v) {
			t.Fatalf("quota sample unexpectedly legacy-valid: %+v", v)
		}
	}

	// Old-binary writers append one valid sample to each legacy document.
	at := base + int64(time.Minute/time.Millisecond)
	orQuotaAppendHistory(t, e.meta, wsmeta.UsageHistoryDefault, []planUsageSample{{
		Harness: "claude", Kind: "five_hour", Source: "Claude push",
		ResetsAt: at + int64(time.Hour/time.Millisecond), AsOf: at, Percent: 44,
	}})
	orQuotaAppendHistory(t, e.meta, wsmeta.UsageHistoryCodex, []planUsageSample{{
		Harness: "codex", Kind: "five_hour", Source: "via Pi",
		ResetsAt: at + int64(time.Hour/time.Millisecond), AsOf: at, Percent: 55,
	}})
	orQuotaAppendHistory(t, e.meta, wsmeta.UsageHistoryAgy, []planUsageSample{{
		Harness: "agy", Group: "claude_gpt", Kind: "seven_day", Source: "via agy CLI",
		ResetsAt: at + int64(24*time.Hour/time.Millisecond), AsOf: at, Percent: 66,
	}})

	snap = e.snapshot()
	if got := orQuotaRows(snap, openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, quotaBefore) {
		t.Fatalf("legacy writes changed quota rows:\nbefore %+v\nafter %+v", quotaBefore, got)
	}
	for history := range validators {
		if got := len(orQuotaRows(snap, history)); got != 2 {
			t.Fatalf("legacy history %q rows = %d, want seeded+appended", history, got)
		}
	}

	// New-version reopen restores quota rows and readable legacy memos
	// without any network call.
	e.reopen()
	if got := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, quotaBefore) {
		t.Fatalf("quota rows lost across legacy round-trip: %+v", got)
	}
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	if e.s.hist.err != nil || e.s.codexHist.err != nil || e.s.agyHist.err != nil {
		t.Fatalf("legacy memos errored after reopen: default=%v codex=%v agy=%v",
			e.s.hist.err, e.s.codexHist.err, e.s.agyHist.err)
	}
	if len(e.s.hist.file.Records) != 2 || len(e.s.codexHist.file.Records) != 2 || len(e.s.agyHist.file.Records) != 2 {
		t.Fatalf("legacy memo records = %d/%d/%d, want 2 each",
			len(e.s.hist.file.Records), len(e.s.codexHist.file.Records), len(e.s.agyHist.file.Records))
	}
}

func TestOpenRouterQuotaRestartClearedViaLatestUsageMarker(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)
	minute := int64(time.Minute / time.Millisecond)
	reset := base + int64(3*24*time.Hour/time.Millisecond)

	e.accept(fpA, orQuotaSnapshot(base, 50, 25, orQuotaResetString(reset)), base)
	clearAt := base + minute
	ineligible := orQuotaSnapshot(clearAt, 50, 25, orQuotaResetString(reset))
	ineligible.Key.LimitReset = "monthly"
	e.accept(fpA, ineligible, clearAt)
	// Marker-only key: ineligible with no prior sample.
	markerOnlyAt := base + 2*minute
	ineligibleB := orQuotaSnapshot(markerOnlyAt, 50, 25, orQuotaResetString(reset))
	ineligibleB.Key.Limit = nil
	e.accept(fpB, ineligibleB, markerOnlyAt)

	snap := e.snapshot()
	markers := map[string]int64{}
	for _, entry := range snap.LatestUsage[openRouterQuotaMarkerSource].Entries {
		var body struct {
			AsOf int64 `json:"asOf"`
		}
		if err := json.Unmarshal(entry.Body, &body); err != nil {
			t.Fatal(err)
		}
		markers[entry.Key] = body.AsOf
		for _, secret := range []string{orQuotaFakeKeyA, orQuotaFakeKeyB, fpA, fpB} {
			if strings.Contains(string(entry.Body), secret) || strings.Contains(entry.Key, secret) {
				t.Fatalf("marker leaked secret material: key=%q body=%s", entry.Key, entry.Body)
			}
		}
	}
	if markers[slotA] != clearAt || markers[slotB] != markerOnlyAt || len(markers) != 2 {
		t.Fatalf("latest-usage markers = %+v", markers)
	}
	if got := len(orQuotaRowsForSlot(orQuotaRows(snap, openRouterQuotaHistoryStoreKey), slotA)); got != 1 {
		t.Fatalf("cleared key samples = %d, want retained 1", got)
	}

	e.reopen()
	// The cleared window stays cleared after restart, on both keys.
	e.s.mu.Lock()
	k := e.s.ensureOpenRouterKeyedLocked()
	stA := e.s.ensureOpenRouterKeyStateLocked(k, fpA)
	k.sharedFP = fpA
	k.sharedConfig = true
	k.sharedGen = e.s.openRouterGen
	gotWindows := e.s.openRouterQuotaWindowsLocked(fpA, clearAt)
	e.s.mu.Unlock()
	if len(gotWindows) != 0 {
		t.Fatalf("restart resurrected cleared window: %+v", gotWindows)
	}
	_ = stA
	// Older and tie-conflicting eligible replays stay ignored; an identical
	// ineligible replay is a no-op. Fresh state objects prove the guard
	// comes from the persisted marker, not from session memory.
	e.accept(fpA, orQuotaSnapshot(base, 50, 1, orQuotaResetString(reset)), base)
	e.accept(fpA, orQuotaSnapshot(clearAt, 50, 1, orQuotaResetString(reset)), clearAt)
	e.accept(fpA, ineligible, clearAt)
	e.accept(fpB, orQuotaSnapshot(base, 50, 1, orQuotaResetString(reset)), base)
	rows := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if got := len(orQuotaRowsForSlot(rows, slotA)); got != 1 {
		t.Fatalf("pre-marker replays appended for A: %d rows %+v", got, rows)
	}
	if got := len(orQuotaRowsForSlot(rows, slotB)); got != 0 {
		t.Fatalf("marker-only key gained samples from older replay: %+v", rows)
	}
	// A newer eligible observation supersedes A's marker durably.
	next := clearAt + minute
	e.accept(fpA, orQuotaSnapshot(next, 50, 2, orQuotaResetString(reset)), next)
	snap = e.snapshot()
	rows = orQuotaRows(snap, openRouterQuotaHistoryStoreKey)
	if got := orQuotaRowsForSlot(rows, slotA); len(got) != 2 || got[1].AsOf != next {
		t.Fatalf("post-marker eligible rows = %+v", got)
	}
	for _, entry := range snap.LatestUsage[openRouterQuotaMarkerSource].Entries {
		if entry.Key == slotA {
			t.Fatalf("superseded marker persisted after newer eligible: %s", entry.Body)
		}
	}
}

func TestOpenRouterQuotaRetentionAgeBoundaryAndInactiveExpiry(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)
	resetIn := func(asOf int64) string {
		return orQuotaResetString(asOf + int64(2*time.Hour/time.Millisecond))
	}

	e.accept(fpA, orQuotaSnapshot(base, 50, 5, resetIn(base)), base)
	day35 := base + int64(35*24*time.Hour/time.Millisecond)
	// At exactly now-35d the A sample is still retained when B appends.
	e.accept(fpB, orQuotaSnapshot(day35, 50, 6, resetIn(day35)), day35)
	rows := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if got := orQuotaRowsForSlot(rows, slotA); len(got) != 1 || got[0].AsOf != base {
		t.Fatalf("exact 35d boundary sample dropped early: %+v", got)
	}
	// One millisecond later a valid B append physically expires inactive A.
	e.accept(fpB, orQuotaSnapshot(day35+1, 50, 7, resetIn(day35+1)), day35+1)
	rows = orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if got := orQuotaRowsForSlot(rows, slotA); len(got) != 0 {
		t.Fatalf("inactive key survived 35d expiry append: %+v", got)
	}
	if got := orQuotaRowsForSlot(rows, slotB); len(got) != 2 {
		t.Fatalf("active key rows after cross-key expiry = %+v", got)
	}
	e.reopen()
	rows = orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if len(orQuotaRowsForSlot(rows, slotA)) != 0 || len(orQuotaRowsForSlot(rows, slotB)) != 2 {
		t.Fatalf("post-reopen retention mismatch: %+v", rows)
	}
}

func TestOpenRouterQuotaRetentionCapPerKey(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)

	seeded := planUsageHistoryCap + 1
	var adds []planUsageSample
	for i := 0; i < seeded; i++ {
		asOf := base + int64(i)*1000
		adds = append(adds, planUsageSample{
			Harness: "openrouter", Group: slotA, Kind: "seven_day", Source: "via OpenRouter",
			SlotID: slotA, ResetsAt: asOf + int64(7*24*time.Hour/time.Millisecond),
			AsOf: asOf, Percent: float64(i % 100),
		})
	}
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, adds)
	e.accept(fpB, orQuotaValidSnapshot(base, 10), base)
	e.accept(fpB, orQuotaValidSnapshot(base+1000, 11), base+1000)
	if got := len(orQuotaRowsForSlot(orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey), slotA)); got != seeded {
		t.Fatalf("seeded physical rows = %d, want %d", got, seeded)
	}

	e.reopen()
	newAsOf := base + int64(seeded)*1000
	e.accept(fpA, orQuotaSnapshot(newAsOf, 50, 25, orQuotaResetString(newAsOf+int64(time.Hour/time.Millisecond))), newAsOf)
	rows := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	gotA := orQuotaRowsForSlot(rows, slotA)
	if len(gotA) != planUsageHistoryCap {
		t.Fatalf("capped physical rows = %d, want %d", len(gotA), planUsageHistoryCap)
	}
	if gotA[0].AsOf != base+2000 || gotA[len(gotA)-1].AsOf != newAsOf {
		t.Fatalf("cap kept wrong end: first=%d last=%d", gotA[0].AsOf, gotA[len(gotA)-1].AsOf)
	}
	if got := orQuotaRowsForSlot(rows, slotB); len(got) != 2 {
		t.Fatalf("neighbour key rows changed by A's cap: %+v", got)
	}
}

func TestOpenRouterQuotaCrossKeyIsolationAndNeighbors(t *testing.T) {
	base := orQuotaBase()
	s := orQuotaFileStore(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	fpC := wscred.OpenRouterFingerprint(orQuotaFakeKeyC)
	fpD := wscred.OpenRouterFingerprint("fixture-quota-key-delta")
	states := map[string]*openRouterKeyState{}
	accept := func(fp string, snap wscred.OpenRouterUsageSnapshot, nowMs int64) {
		st := states[fp]
		if st == nil {
			st = &openRouterKeyState{}
			states[fp] = st
		}
		orQuotaAcceptLocked(t, s, st, fp, snap, nowMs)
	}
	slot := func(fp string) string { return openRouterSlotID(fp) }
	resetR := base + int64(3*24*time.Hour/time.Millisecond)
	resetOther := base + int64(2*24*time.Hour/time.Millisecond)
	minute := int64(time.Minute / time.Millisecond)

	accept(fpA, orQuotaSnapshot(base, 50, 5, orQuotaResetString(resetR)), base)
	accept(fpB, orQuotaSnapshot(base, 50, 10, orQuotaResetString(resetR)), base)
	accept(fpC, orQuotaSnapshot(base, 50, 45, orQuotaResetString(resetOther)), base)
	step2 := base + minute
	accept(fpA, orQuotaSnapshot(step2, 50, 7.5, orQuotaResetString(resetR)), step2)
	accept(fpB, orQuotaSnapshot(step2, 50, 12.5, orQuotaResetString(resetR)), step2)

	for fp, want := range map[string]int{fpA: 2, fpB: 2, fpC: 1} {
		if got := orQuotaFileSamplesFor(t, s, slot(fp)); len(got) != want {
			t.Fatalf("samples for %s = %d, want %d (%+v)", slot(fp), len(got), want, got)
		}
	}
	// Neighbour selection: B's drawable history contains only B samples,
	// even though A shares B's reset and C is adjacent in time.
	historyFor := func(fp string, resetsAt int64, asOf int64, percent float64) []planUsageSample {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		entry := planUsageEntry{
			Group: slot(fp),
			Windows: []planUsageWindow{
				{Kind: "seven_day", Percent: percent, ResetsAt: resetsAt, AsOf: asOf},
			},
		}
		proj := s.openRouterQuotaHistoryLocked(entry, asOf)
		if proj == nil || proj.Status != "ok" {
			t.Fatalf("history projection = %+v", proj)
		}
		return proj.Samples
	}
	gotB := historyFor(fpB, resetR, step2, 25)
	if len(gotB) != 2 {
		t.Fatalf("B history = %+v", gotB)
	}
	for _, sample := range gotB {
		if sample.Group != slot(fpB) || sample.SlotID != slot(fpB) {
			t.Fatalf("B history leaked neighbour sample: %+v", sample)
		}
	}
	gotA := historyFor(fpA, resetR, step2, 15)
	if len(gotA) != 2 || gotA[0].Percent != 10 || gotA[1].Percent != 15 {
		t.Fatalf("A history = %+v", gotA)
	}

	// Ineligible A clears only A; B and C windows stay projected.
	clearAt := step2 + minute
	clearA := orQuotaSnapshot(clearAt, 50, 7.5, orQuotaResetString(resetR))
	clearA.Key.LimitReset = ""
	accept(fpA, clearA, clearAt)
	if states[fpA].quota.Kind != "" {
		t.Fatalf("A window not cleared: %+v", states[fpA].quota)
	}
	if states[fpB].quota.Kind != "seven_day" || states[fpB].quota.Percent != 25 ||
		states[fpC].quota.Kind != "seven_day" || states[fpC].quota.Percent != 90 {
		t.Fatalf("neighbour windows disturbed: B=%+v C=%+v", states[fpB].quota, states[fpC].quota)
	}
	if got := orQuotaFileSamplesFor(t, s, slot(fpA)); len(got) != 2 {
		t.Fatalf("A retained samples after clear = %+v", got)
	}
	// Rotation creates a new identity; it never relabels A's samples.
	accept(fpD, orQuotaSnapshot(step2, 50, 20, orQuotaResetString(resetR)), step2)
	if got := orQuotaFileSamplesFor(t, s, slot(fpD)); len(got) != 1 {
		t.Fatalf("rotated key samples = %+v", got)
	}
	if got := orQuotaFileSamplesFor(t, s, slot(fpA)); len(got) != 2 || got[1].Percent != 15 {
		t.Fatalf("rotation relabelled A samples: %+v", got)
	}
}

func TestOpenRouterQuotaFallbackFilePersistenceMarkerAndCorrupt(t *testing.T) {
	base := orQuotaBase()
	dir := t.TempDir()
	home := t.TempDir()
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA := openRouterSlotID(fpA)
	newStore := func() *planUsageStore {
		s := newPlanUsageStoreBase(dir, home, func(string) string { return "" })
		t.Cleanup(func() { s.close(context.Background()) })
		return s
	}
	path := filepath.Join(dir, openRouterQuotaHistoryCache)
	// Unknown top-level member must survive rewrites.
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"samples":[],"future_keep":{"x":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	readRaw := func() []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	markersIn := func(raw []byte) map[string]int64 {
		t.Helper()
		var doc struct {
			Watermarks map[string]int64 `json:"quota_watermarks"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Watermarks
	}

	s := newStore()
	stA := &openRouterKeyState{}
	orQuotaAcceptLocked(t, s, stA, fpA, orQuotaValidSnapshot(base, 25), base)
	raw := readRaw()
	if !strings.Contains(string(raw), `"future_keep":{"x":1}`) {
		t.Fatalf("unknown fallback field lost: %s", raw)
	}
	for _, secret := range []string{orQuotaFakeKeyA, fpA} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("fallback file leaked secret material: %s", raw)
		}
	}
	minute := int64(time.Minute / time.Millisecond)
	clearAt := base + minute
	ineligible := orQuotaValidSnapshot(clearAt, 25)
	ineligible.Key.LimitReset = "daily"
	orQuotaAcceptLocked(t, s, stA, fpA, ineligible, clearAt)
	rawAfterClear := readRaw()
	if markersIn(rawAfterClear)[slotA] != clearAt {
		t.Fatalf("fallback watermarks = %s", rawAfterClear)
	}
	if got := orQuotaFileSamplesFor(t, s, slotA); len(got) != 1 {
		t.Fatalf("fallback samples after clear = %+v", got)
	}

	// Reopen: the marker blocks older resurrections without touching bytes.
	s2 := newStore()
	orQuotaAcceptLocked(t, s2, &openRouterKeyState{}, fpA, orQuotaValidSnapshot(base, 1), base)
	if got := readRaw(); string(got) != string(rawAfterClear) {
		t.Fatalf("older replay after reopen rewrote fallback file")
	}
	next := clearAt + minute
	orQuotaAcceptLocked(t, s2, &openRouterKeyState{}, fpA, orQuotaValidSnapshot(next, 2), next)
	if got := orQuotaFileSamplesFor(t, s2, slotA); len(got) != 2 {
		t.Fatalf("fallback samples after superseding eligible = %+v", got)
	}
	if _, marked := markersIn(readRaw())[slotA]; marked {
		t.Fatalf("superseded marker retained in fallback file: %s", readRaw())
	}

	// The pinned legacy default-history writer operates on its own file and
	// leaves the quota fallback bytes untouched.
	quotaBytes := readRaw()
	pinned := &pinnedHistoryStore{dir: dir}
	pinned.pinnedHistoryAppend([]pinnedHistorySample{{
		Harness: "codex", Kind: "seven_day", Source: "via Pi",
		ResetsAt: next + int64(24*time.Hour/time.Millisecond), AsOf: next, Percent: 33,
	}}, next)
	h, err := pinned.pinnedHistoryRead()
	if err != nil || len(h.Records) != 1 {
		t.Fatalf("pinned legacy read = %+v err=%v", h, err)
	}
	if got := readRaw(); string(got) != string(quotaBytes) {
		t.Fatalf("legacy default writer changed quota fallback bytes")
	}

	// Corrupt fallback bytes are preserved, never overwritten by an append.
	corrupt := []byte("{not json")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := newStore()
	orQuotaAcceptLocked(t, s3, &openRouterKeyState{}, fpB, orQuotaValidSnapshot(base, 5), base)
	if got := readRaw(); string(got) != string(corrupt) {
		t.Fatalf("corrupt fallback file overwritten: %s", got)
	}
}
