package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const hcHour = HarnessUsageBucketMs

func hcF(v float64) *float64 { return &v }
func hcB(v bool) *bool       { return &v }

func hcOpen(t *testing.T, dir string, opts Options) *Store {
	t.Helper()
	opts.CheckpointIdle = -1
	s, err := Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cutover(context.Background(), CutoverOptions{}); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func hcEvent(id, reply string, ts int64) HarnessCostEvent {
	return HarnessCostEvent{
		SessionTokenUsageTurn: SessionTokenUsageTurn{
			EventID: id, TsMs: ts, RootReplyID: "root", ReplyID: reply,
			AgentID: "agent", ParentID: "parent", Harness: "pi-rpc",
			AccountKey: "acct", Model: "openrouter/x",
			InputTokens: 10, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4, Turns: 1,
		},
		Provider: "openrouter", ProjectRoot: "/proj", EventKind: "message",
	}
}

func hcFlush(t *testing.T, s *Store, f HarnessTokenUsageFlush, wantErr error) {
	t.Helper()
	err := s.FlushHarnessTokenUsage(context.Background(), f)
	if wantErr == nil && err != nil {
		t.Fatalf("FlushHarnessTokenUsage: %v", err)
	}
	if wantErr != nil && !errors.Is(err, wantErr) {
		t.Fatalf("FlushHarnessTokenUsage error = %v, want %v", err, wantErr)
	}
}

func hcCount(t *testing.T, s *Store, table string, where string, args ...any) int {
	t.Helper()
	q := "SELECT COUNT(*) FROM " + table
	if where != "" {
		q += " WHERE " + where
	}
	var n int
	err := s.read(context.Background(), func(db querier) error {
		return db.QueryRowContext(context.Background(), q, args...).Scan(&n)
	})
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

type hcCostRow struct {
	EventID                                     string
	TsMs                                        int64
	RootReplyID, ReplyID, AgentID, ParentID     string
	Harness, AccountKey, Provider, Model        string
	ProjectRoot, EventKind                      string
	Input, Output, CacheRead, CacheWrite, Turns int64
	CostTotal, CostInput, CostOutput            sql.NullFloat64
	CostCacheRead, CostCacheWrite               sql.NullFloat64
	TotalFromProvider                           sql.NullInt64
	Provenance                                  string
	EventCount                                  int64
}

func hcCostRows(t *testing.T, s *Store) []hcCostRow {
	t.Helper()
	var out []hcCostRow
	err := s.read(context.Background(), func(db querier) error {
		rows, err := db.QueryContext(context.Background(), `SELECT event_id, ts_ms,
			root_reply_id, reply_id, agent_id, parent_id, harness, account_key,
			provider, model, project_root, event_kind,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns,
			cost_total_usd, cost_input_usd, cost_output_usd, cost_cache_read_usd, cost_cache_write_usd,
			total_from_provider, provenance, event_count
			FROM harness_cost_events ORDER BY event_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r hcCostRow
			if err := rows.Scan(&r.EventID, &r.TsMs, &r.RootReplyID, &r.ReplyID, &r.AgentID, &r.ParentID,
				&r.Harness, &r.AccountKey, &r.Provider, &r.Model, &r.ProjectRoot, &r.EventKind,
				&r.Input, &r.Output, &r.CacheRead, &r.CacheWrite, &r.Turns,
				&r.CostTotal, &r.CostInput, &r.CostOutput, &r.CostCacheRead, &r.CostCacheWrite,
				&r.TotalFromProvider, &r.Provenance, &r.EventCount); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func hcFindCost(t *testing.T, rows []hcCostRow, id string) hcCostRow {
	t.Helper()
	for _, r := range rows {
		if r.EventID == id {
			return r
		}
	}
	t.Fatalf("missing cost row %q in %+v", id, rows)
	return hcCostRow{}
}

type hcDailyRow struct {
	DayStart                                      int64
	Harness, AccountKey, Provider, Model, Project string
	Provenance                                    string
	CostTotal                                     float64
	Input, Output, CacheRead, CacheWrite          int64
	EventCount                                    int64
	UpdatedAt                                     int64
}

func hcCostDailyRows(t *testing.T, s *Store) []hcDailyRow {
	t.Helper()
	var out []hcDailyRow
	err := s.read(context.Background(), func(db querier) error {
		rows, err := db.QueryContext(context.Background(), `SELECT day_start, harness, account_key,
			provider, model, project_root, provenance, cost_total_usd,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, event_count, updated_at
			FROM harness_cost_daily ORDER BY day_start, harness, account_key, provider, model, project_root, provenance`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r hcDailyRow
			if err := rows.Scan(&r.DayStart, &r.Harness, &r.AccountKey, &r.Provider, &r.Model, &r.Project,
				&r.Provenance, &r.CostTotal, &r.Input, &r.Output, &r.CacheRead, &r.CacheWrite, &r.EventCount, &r.UpdatedAt); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func hcShare(usd float64, events, in, out, cr, cw int64) CostShare {
	return CostShare{USD: usd, Events: events, Input: in, Output: out, CacheRead: cr, CacheWrite: cw}
}

func hcAttr(provider, pi CostShare) CostAttribution {
	return CostAttribution{ProviderActual: provider, PiEstimate: pi}
}

func hcLoadBuckets(t *testing.T, s *Store, since int64) []HarnessTokenUsageBucket {
	t.Helper()
	rows, err := s.LoadHarnessTokenUsage(context.Background(), since)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func hcLoadDaily(t *testing.T, s *Store, since int64) []HarnessTokenUsageDaily {
	t.Helper()
	rows, err := s.LoadHarnessTokenUsageDaily(context.Background(), since)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func hcTurns(t *testing.T, s *Store, reply string) []SessionTokenUsageTurn {
	t.Helper()
	rows, err := s.LoadSessionTokenUsageTurns(context.Background(), SessionTokenUsageQuery{ReplyIDs: []string{reply}})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func hcSnapshot(t *testing.T, s *Store, reply string, since int64) SessionTokenUsageSnapshot {
	t.Helper()
	snap, err := s.LoadSessionTokenUsageSnapshot(context.Background(), reply, since)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func hcRange(t *testing.T, s *Store, start, end int64) []SessionTokenUsageRangeRow {
	t.Helper()
	rows, err := s.LoadSessionTokenUsageRange(context.Background(), start, end)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func hcPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var details []string
	err := s.read(context.Background(), func(db querier) error {
		rows, err := db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				return err
			}
			details = append(details, detail)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(details, "\n")
}

func TestHarnessCostRawFlushProvenanceAndAttributionReads(t *testing.T) {
	ctx := context.Background()
	s := hcOpen(t, t.TempDir(), Options{})
	base := int64(20000)*UsageDayMs + 12*hcHour // aligned hour/day, KST-independent UTC base

	// Same dimensions/day/model/bucket; only provenance and presence differ.
	provider1 := hcEvent("provider-1", "r1", base)
	provider1.Cost = ReportedCost{Total: hcF(0.0625), Input: hcF(0.25), Output: hcF(0.125),
		CacheRead: hcF(0.0625), CacheWrite: hcF(0.03125), TotalFromProvider: hcB(true)}
	provider2 := hcEvent("provider-2", "r1", base+10*60*1000)
	provider2.SessionTokenUsageTurn.InputTokens, provider2.OutputTokens, provider2.CacheReadTokens, provider2.CacheWriteTokens = 5, 1, 1, 2
	provider2.Cost = ReportedCost{Total: hcF(0.03125), TotalFromProvider: hcB(true)}
	piFalse := hcEvent("pi-false", "r1", base+20*60*1000)
	piFalse.InputTokens, piFalse.OutputTokens, piFalse.CacheReadTokens, piFalse.CacheWriteTokens = 1, 2, 3, 4
	piFalse.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(false)}
	piNil := hcEvent("pi-nil", "r1", base+30*60*1000)
	piNil.InputTokens, piNil.OutputTokens, piNil.CacheReadTokens, piNil.CacheWriteTokens = 2, 2, 2, 2
	piNil.Cost = ReportedCost{Total: hcF(0.5)}
	missing := hcEvent("missing", "r1", base+40*60*1000)
	missing.InputTokens, missing.OutputTokens, missing.CacheReadTokens, missing.CacheWriteTokens = 7, 7, 7, 7
	missing.Cost = ReportedCost{Input: hcF(0.5), Output: hcF(0.25), TotalFromProvider: hcB(true)}

	// Attributed() itself keeps total authority and never folds components.
	if got := provider1.Attributed(); got != hcAttr(hcShare(0.0625, 1, 10, 2, 3, 4), CostShare{}) {
		t.Fatalf("provider Attributed = %+v", got)
	}
	if got := missing.Attributed(); got != (CostAttribution{}) {
		t.Fatalf("missing-total Attributed = %+v", got)
	}

	f := HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{provider1, provider2, piFalse, piNil, missing}}
	hcFlush(t, s, f, nil)

	if got := hcCount(t, s, "harness_cost_seen", ""); got != 5 {
		t.Fatalf("seen = %d", got)
	}
	rows := hcCostRows(t, s)
	if len(rows) != 5 {
		t.Fatalf("cost rows = %d: %+v", len(rows), rows)
	}
	r := hcFindCost(t, rows, "provider-1")
	if r.Provenance != HarnessCostProvenanceProviderActual || r.CostTotal.Float64 != 0.0625 ||
		r.CostInput.Float64 != 0.25 || r.CostOutput.Float64 != 0.125 ||
		r.CostCacheRead.Float64 != 0.0625 || r.CostCacheWrite.Float64 != 0.03125 ||
		r.TotalFromProvider.Int64 != 1 || !r.TotalFromProvider.Valid {
		t.Fatalf("provider detail = %+v", r)
	}
	if r = hcFindCost(t, rows, "pi-false"); r.Provenance != HarnessCostProvenancePiEstimate ||
		!r.TotalFromProvider.Valid || r.TotalFromProvider.Int64 != 0 {
		t.Fatalf("pi-false detail = %+v", r)
	}
	if r = hcFindCost(t, rows, "pi-nil"); r.Provenance != HarnessCostProvenancePiEstimate || r.TotalFromProvider.Valid {
		t.Fatalf("pi-nil nullable flag detail = %+v", r)
	}
	if r = hcFindCost(t, rows, "missing"); r.Provenance != HarnessCostProvenanceNone ||
		r.CostTotal.Valid || !r.TotalFromProvider.Valid || r.TotalFromProvider.Int64 != 1 ||
		r.CostInput.Float64 != 0.5 || r.CostOutput.Float64 != 0.25 {
		t.Fatalf("missing total detail = %+v", r)
	}

	daily := hcCostDailyRows(t, s)
	if len(daily) != 3 {
		t.Fatalf("cost daily rows = %+v", daily)
	}
	byProv := map[string]hcDailyRow{}
	for _, d := range daily {
		if d.DayStart != FloorUTCDayStart(base) || d.Harness != "pi-rpc" || d.AccountKey != "acct" ||
			d.Provider != "openrouter" || d.Model != "openrouter/x" || d.Project != "/proj" {
			t.Fatalf("daily key = %+v", d)
		}
		byProv[d.Provenance] = d
	}
	wantDaily := map[string]struct {
		usd             float64
		in, out, cr, cw int64
		events          int64
	}{
		HarnessCostProvenanceProviderActual: {0.09375, 15, 3, 4, 6, 2},
		HarnessCostProvenancePiEstimate:     {0.75, 3, 4, 5, 6, 2},
		HarnessCostProvenanceNone:           {0, 7, 7, 7, 7, 1},
	}
	for prov, w := range wantDaily {
		d := byProv[prov]
		if d.CostTotal != w.usd || d.Input != w.in || d.Output != w.out || d.CacheRead != w.cr ||
			d.CacheWrite != w.cw || d.EventCount != w.events {
			t.Errorf("daily %s = %+v, want %+v", prov, d, w)
		}
	}

	wantAttr := hcAttr(hcShare(0.09375, 2, 15, 3, 4, 6), hcShare(0.75, 2, 3, 4, 5, 6))
	buckets := hcLoadBuckets(t, s, 0)
	if len(buckets) != 1 {
		t.Fatalf("buckets = %+v", buckets)
	}
	b := buckets[0]
	if b.BucketStart != FloorHarnessBucketStart(base) || b.InputTokens != 25 || b.OutputTokens != 14 ||
		b.CacheReadTokens != 16 || b.CacheWriteTokens != 19 || b.Turns != 5 || b.Attribution != wantAttr {
		t.Fatalf("bucket tokens/attribution = %+v", b)
	}
	drows := hcLoadDaily(t, s, 0)
	if len(drows) != 1 {
		t.Fatalf("token daily = %+v", drows)
	}
	d := drows[0]
	if d.DayStart != FloorUTCDayStart(base) || d.InputTokens != 25 || d.OutputTokens != 14 ||
		d.CacheReadTokens != 16 || d.CacheWriteTokens != 19 || d.Turns != 5 || d.Attribution != wantAttr {
		t.Fatalf("token daily tokens/attribution = %+v", d)
	}
	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sk := HarnessTokenUsageKey{BucketStart: FloorHarnessBucketStart(base), Harness: "pi-rpc", AccountKey: "acct", Model: "openrouter/x"}
	if snap.HarnessTokenUsageBuckets[sk].Attribution != wantAttr {
		t.Fatalf("snapshot bucket attribution = %+v", snap.HarnessTokenUsageBuckets[sk])
	}
	dk := HarnessTokenUsageDailyKey{DayStart: FloorUTCDayStart(base), Harness: "pi-rpc", AccountKey: "acct", Model: "openrouter/x", ProjectRoot: "/proj"}
	if snap.HarnessTokenUsageDaily[dk].Attribution != wantAttr {
		t.Fatalf("snapshot daily attribution = %+v", snap.HarnessTokenUsageDaily[dk])
	}

	turns := hcTurns(t, s, "r1")
	if len(turns) != 5 {
		t.Fatalf("session turns = %+v", turns)
	}
	wantTurnAttr := map[string]CostAttribution{
		"provider-1": hcAttr(hcShare(0.0625, 1, 10, 2, 3, 4), CostShare{}),
		"provider-2": hcAttr(hcShare(0.03125, 1, 5, 1, 1, 2), CostShare{}),
		"pi-false":   hcAttr(CostShare{}, hcShare(0.25, 1, 1, 2, 3, 4)),
		"pi-nil":     hcAttr(CostShare{}, hcShare(0.5, 1, 2, 2, 2, 2)),
		"missing":    {},
	}
	for _, turn := range turns {
		if turn.Attribution != wantTurnAttr[turn.EventID] {
			t.Errorf("turn %s attribution = %+v, want %+v", turn.EventID, turn.Attribution, wantTurnAttr[turn.EventID])
		}
	}
	ss := hcSnapshot(t, s, "r1", base)
	if len(ss.Totals) != 1 || ss.Totals[0].Attribution != wantAttr ||
		ss.Totals[0].InputTokens != 25 || ss.Totals[0].OutputTokens != 14 || len(ss.Rows) != 5 {
		t.Fatalf("snapshot = %+v", ss)
	}
	for _, row := range ss.Rows {
		if row.Attribution != wantTurnAttr[row.EventID] {
			t.Errorf("snapshot row %s attribution = %+v", row.EventID, row.Attribution)
		}
	}
	rr := hcRange(t, s, base, base+hcHour)
	if len(rr) != 1 || rr[0].Attribution != wantAttr || rr[0].InputTokens != 25 || rr[0].OutputTokens != 14 {
		t.Fatalf("range attribution = %+v", rr)
	}
	for _, id := range []string{"provider-1", "provider-2", "pi-false", "pi-nil", "missing"} {
		seen, err := s.HarnessCostSeen(ctx, id)
		if err != nil || !seen {
			t.Fatalf("HarnessCostSeen(%s) = %v, %v", id, seen, err)
		}
	}
	if seen, err := s.HarnessCostSeen(ctx, "unknown"); err != nil || seen {
		t.Fatalf("HarnessCostSeen(unknown) = %v, %v", seen, err)
	}
}

func TestHarnessCostZeroTokenAnonymousAndAllProjections(t *testing.T) {
	s := hcOpen(t, t.TempDir(), Options{})
	base := int64(20000)*UsageDayMs + 13*hcHour
	zero := hcEvent("zero", "rz", base)
	zero.InputTokens, zero.OutputTokens, zero.CacheReadTokens, zero.CacheWriteTokens, zero.Turns = 0, 0, 0, 0, 0
	zero.Model = "openrouter/zero"
	zero.Cost = ReportedCost{Total: hcF(0), TotalFromProvider: hcB(true)}
	anon := hcEvent("anon", "", base+hcHour)
	anon.RootReplyID, anon.AgentID, anon.ParentID, anon.AccountKey = "", "", "", ""
	anon.InputTokens, anon.OutputTokens, anon.CacheReadTokens, anon.CacheWriteTokens = 4, 5, 6, 7
	anon.Model = "openrouter/anon"
	anon.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{zero, anon}}, nil)

	rows := hcCostRows(t, s)
	z := hcFindCost(t, rows, "zero")
	if z.Provenance != HarnessCostProvenanceProviderActual || z.CostTotal.Float64 != 0 ||
		z.Input+z.Output+z.CacheRead+z.CacheWrite != 0 || z.Turns != 1 {
		t.Fatalf("zero-token detail = %+v", z)
	}
	a := hcFindCost(t, rows, "anon")
	if a.ReplyID != "" || a.RootReplyID != "" || a.AgentID != "" || a.ParentID != "" || a.CostTotal.Float64 != 0.25 {
		t.Fatalf("anonymous detail = %+v", a)
	}
	if got := hcCount(t, s, "session_token_usage_turns", "event_id IN ('zero','anon')"); got != 1 {
		t.Fatalf("anonymous event created a session row or zero event dropped: count=%d", got)
	}
	zeroAttr := hcAttr(hcShare(0, 1, 0, 0, 0, 0), CostShare{})
	turns := hcTurns(t, s, "rz")
	if len(turns) != 1 || turns[0].EventID != "zero" || turns[0].Attribution != zeroAttr ||
		turns[0].InputTokens+turns[0].OutputTokens+turns[0].CacheReadTokens+turns[0].CacheWriteTokens != 0 {
		t.Fatalf("zero session turn = %+v", turns)
	}
	ss := hcSnapshot(t, s, "rz", base)
	if len(ss.Totals) != 1 || ss.Totals[0].Attribution != zeroAttr || len(ss.Rows) != 1 ||
		ss.Rows[0].Attribution != zeroAttr {
		t.Fatalf("zero snapshot = %+v", ss)
	}
	zr := hcRange(t, s, base, base+1)
	if len(zr) != 1 || zr[0].Attribution != zeroAttr {
		t.Fatalf("zero range = %+v", zr)
	}
	anonAttr := hcAttr(hcShare(0.25, 1, 4, 5, 6, 7), CostShare{})
	zd := hcLoadDaily(t, s, 0)
	if len(zd) != 2 {
		t.Fatalf("zero/anon daily = %+v", zd)
	}
	gotDaily := map[string]CostAttribution{}
	for _, d := range zd {
		gotDaily[d.Model] = d.Attribution
	}
	if gotDaily["openrouter/zero"] != zeroAttr || gotDaily["openrouter/anon"] != anonAttr {
		t.Fatalf("daily attribution = %+v", gotDaily)
	}
	zb := hcLoadBuckets(t, s, 0)
	if len(zb) != 2 {
		t.Fatalf("zero/anon buckets = %+v", zb)
	}
	gotBucket := map[string]CostAttribution{}
	for _, b := range zb {
		gotBucket[b.Model] = b.Attribution
	}
	if gotBucket["openrouter/zero"] != zeroAttr || gotBucket["openrouter/anon"] != anonAttr {
		t.Fatalf("bucket attribution = %+v", gotBucket)
	}
	if got := hcCount(t, s, "session_token_usage_turns", "reply_id = ''"); got != 0 {
		t.Fatalf("anonymous Pi session rows = %d", got)
	}
}

func TestHarnessCostTransactionAtomicityFaultRetryAndReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	boom := errors.New("fixture before commit")
	reject := false
	commits := 0
	s := hcOpen(t, dir, Options{
		Observe: func(stage string) {
			if stage == "before-commit" {
				commits++
			}
		},
		Fault: func(stage string) error {
			if stage == "before-commit" && reject {
				return boom
			}
			return nil
		},
	})
	base := int64(20000)*UsageDayMs + 14*hcHour
	ev := hcEvent("atomic", "r", base)
	ev.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}
	accepted := map[string]bool{"stale": true}

	reject = true
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted}, boom)
	if !reflect.DeepEqual(accepted, map[string]bool{"stale": true}) {
		t.Fatalf("failed flush mutated accepted map: %v", accepted)
	}
	for _, table := range []string{"harness_cost_seen", "harness_cost_events", "harness_cost_daily",
		"harness_token_usage_buckets", "harness_token_usage_daily", "session_token_usage_turns"} {
		if got := hcCount(t, s, table, ""); got != 0 {
			t.Fatalf("failed flush left %d %s rows", got, table)
		}
	}

	// A mid-transaction trigger failure after the cost writes must roll back all tables.
	reject = false
	if err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER hc_reject BEFORE INSERT ON session_token_usage_turns BEGIN SELECT RAISE(ABORT, 'fixture'); END`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted}); err == nil {
		t.Fatal("expected session trigger rejection")
	}
	rows := hcCostRows(t, s)
	if len(rows) != 0 || len(accepted) != 1 || !accepted["stale"] {
		t.Fatalf("trigger rollback rows=%+v accepted=%v", rows, accepted)
	}
	for _, table := range []string{"harness_cost_seen", "harness_cost_events", "harness_cost_daily",
		"harness_token_usage_buckets", "harness_token_usage_daily", "session_token_usage_turns"} {
		if got := hcCount(t, s, table, ""); got != 0 {
			t.Fatalf("trigger rollback left %d %s rows", got, table)
		}
	}
	if err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DROP TRIGGER hc_reject`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	commits = 0
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents: []HarnessCostEvent{ev, ev}, AcceptedCostIDs: accepted,
	}, nil)
	if commits != 1 {
		t.Fatalf("successful flush used %d commits, want 1", commits)
	}
	if !reflect.DeepEqual(accepted, map[string]bool{"atomic": true}) {
		t.Fatalf("accepted IDs = %v", accepted)
	}
	counts := func() []int {
		return []int{
			hcCount(t, s, "harness_cost_seen", ""),
			hcCount(t, s, "harness_cost_events", ""),
			hcCount(t, s, "harness_cost_daily", ""),
			hcCount(t, s, "harness_token_usage_buckets", ""),
			hcCount(t, s, "harness_token_usage_daily", ""),
			hcCount(t, s, "session_token_usage_turns", ""),
		}
	}
	want := []int{1, 1, 1, 1, 1, 1}
	if got := counts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("committed counts = %v, want %v", got, want)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = hcOpen(t, dir, Options{})
	replayAccepted := map[string]bool{"stale2": true}
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: replayAccepted}, nil)
	if len(replayAccepted) != 0 {
		t.Fatalf("replay accepted = %v", replayAccepted)
	}
	if got := counts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen replay changed counts: %v, want %v", got, want)
	}
	ev2 := hcEvent("atomic-2", "r", base+hcHour)
	ev2.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev2}, AcceptedCostIDs: replayAccepted}, nil)
	if !reflect.DeepEqual(replayAccepted, map[string]bool{"atomic-2": true}) {
		t.Fatalf("new event accepted = %v", replayAccepted)
	}
	if got := hcLoadBuckets(t, s, 0); len(got) != 2 || got[0].Attribution.ProviderActual.USD != 0.125 || got[1].Attribution.ProviderActual.USD != 0.25 {
		t.Fatalf("reopen buckets = %+v", got)
	}
}

func TestHarnessCostRetentionLateBoundaryPruningAndSeenExpiry(t *testing.T) {
	now := int64(20000)*UsageDayMs + 12*hcHour
	cutoff35 := FloorHarnessBucketStart(now - 35*24*hcHour)
	cutoff180 := FloorUTCDayStart(now - 180*UsageDayMs)

	t.Run("late arrivals boundary detail prune reopen replay", func(t *testing.T) {
		dir := t.TempDir()
		s := hcOpen(t, dir, Options{})
		mk := func(id, reply string, ts int64, usd float64) HarnessCostEvent {
			e := hcEvent(id, reply, ts)
			e.Cost = ReportedCost{Total: hcF(usd), TotalFromProvider: hcB(true)}
			return e
		}
		recent := mk("recent", "r-recent", now, 0.125)
		late := mk("late", "r-late", now-40*24*hcHour, 0.25)
		boundary := mk("boundary", "r-boundary", cutoff180, 0.5)
		before := mk("before-boundary", "r-before", cutoff180-1, 0.75)
		accepted := map[string]bool{}
		hcFlush(t, s, HarnessTokenUsageFlush{
			CostEvents: []HarnessCostEvent{recent, late, boundary, before}, AcceptedCostIDs: accepted,
			PruneBeforeMs: cutoff35, SessionPruneBeforeMs: cutoff35, DailyPruneBeforeMs: cutoff180,
		}, nil)
		if !reflect.DeepEqual(accepted, map[string]bool{"recent": true, "late": true, "boundary": true}) {
			t.Fatalf("accepted = %v", accepted)
		}
		if got := hcCount(t, s, "harness_cost_seen", "event_id='before-boundary'"); got != 0 {
			t.Fatalf("rejected boundary event got seen row")
		}
		rows := hcCostRows(t, s)
		if len(rows) != 3 {
			t.Fatalf("cost rows = %+v", rows)
		}
		if rr := hcFindCost(t, rows, "recent"); rr.EventID != "recent" {
			t.Fatalf("recent not detail: %+v", rr)
		}
		for _, id := range []string{"late", "boundary"} {
			found := false
			for _, r := range rows {
				if strings.HasPrefix(r.EventID, HarnessCostCarryPrefix) && r.ReplyID == "r-"+id && r.EventCount == 1 {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing carry for %s: %+v", id, rows)
			}
		}
		if got := hcCount(t, s, "harness_cost_events", "event_id='recent'"); got != 1 {
			t.Fatalf("recent detail count = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_daily", "day_start=?", cutoff180); got != 1 {
			t.Fatalf("aligned 180d boundary daily row = %d", got)
		}
		if got := hcCount(t, s, "harness_token_usage_daily", "day_start=?", cutoff180); got != 1 {
			t.Fatalf("aligned 180d token daily row = %d", got)
		}
		buckets := hcLoadBuckets(t, s, 0)
		if len(buckets) != 1 || buckets[0].BucketStart != now || buckets[0].Attribution.ProviderActual.USD != 0.125 {
			t.Fatalf("retained near bucket = %+v", buckets)
		}
		daily := hcLoadDaily(t, s, cutoff180)
		if len(daily) != 3 {
			t.Fatalf("daily rows from cutoff = %+v", daily)
		}
		// Late/boundary costs are in daily provenance rows and on session carry totals.
		for _, tc := range []struct {
			reply string
			usd   float64
		}{{"r-late", 0.25}, {"r-boundary", 0.5}} {
			ss := hcSnapshot(t, s, tc.reply, cutoff35)
			if len(ss.Totals) != 1 || ss.Totals[0].Attribution.ProviderActual.USD != tc.usd ||
				ss.Totals[0].Attribution.ProviderActual.Events != 1 || len(ss.Rows) != 0 {
				t.Fatalf("late snapshot %s = %+v", tc.reply, ss)
			}
			turns := hcTurns(t, s, tc.reply)
			if len(turns) != 1 || !turns[0].IsCarry() || turns[0].Attribution.ProviderActual.USD != tc.usd {
				t.Fatalf("late turns %s = %+v", tc.reply, turns)
			}
		}

		// Advance detail cutoff past the recent event: fold detail and carry, then replay idempotently.
		cutoffNew := FloorHarnessBucketStart(now + hcHour)
		hcFlush(t, s, HarnessTokenUsageFlush{
			PruneBeforeMs: cutoffNew, SessionPruneBeforeMs: cutoffNew, DailyPruneBeforeMs: cutoff180,
		}, nil)
		if got := hcCount(t, s, "harness_cost_events", "substr(event_id,1,6) <> 'carry:'"); got != 0 {
			t.Fatalf("detail rows not pruned = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_events", "event_id='recent'"); got != 0 {
			t.Fatalf("recent detail survived = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_events", "event_count=1"); got != 3 {
			t.Fatalf("carry rows after prune = %d", got)
		}
		if got := hcCount(t, s, "session_token_usage_turns", "event_id='recent'"); got != 0 {
			t.Fatalf("recent legacy detail survived = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_seen", "event_id='recent'"); got != 1 {
			t.Fatalf("seen lost during detail prune = %d", got)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = hcOpen(t, dir, Options{})
		accepted = map[string]bool{"stale": true}
		hcFlush(t, s, HarnessTokenUsageFlush{
			CostEvents: []HarnessCostEvent{recent}, AcceptedCostIDs: accepted,
			PruneBeforeMs: cutoffNew, SessionPruneBeforeMs: cutoffNew, DailyPruneBeforeMs: cutoff180,
		}, nil)
		if len(accepted) != 0 {
			t.Fatalf("post-prune replay accepted = %v", accepted)
		}
		if got := hcCount(t, s, "harness_cost_events", "event_count=1"); got != 3 {
			t.Fatalf("post-prune replay doubled carry = %d", got)
		}
		ss := hcSnapshot(t, s, "r-recent", cutoffNew)
		if len(ss.Totals) != 1 || ss.Totals[0].Attribution.ProviderActual.USD != 0.125 ||
			ss.Totals[0].Attribution.ProviderActual.Events != 1 {
			t.Fatalf("recent carry snapshot after prune = %+v", ss)
		}
	})

	t.Run("seen expiry original time replay rejection", func(t *testing.T) {
		dir := t.TempDir()
		s := hcOpen(t, dir, Options{})
		oldTs := now - 190*24*hcHour
		ev := hcEvent("expired", "r-old", oldTs)
		ev.Cost = ReportedCost{Total: hcF(0.5), TotalFromProvider: hcB(true)}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}}, nil)
		if got := hcCount(t, s, "harness_cost_seen", "event_id='expired'"); got != 1 {
			t.Fatalf("seed seen = %d", got)
		}
		hcFlush(t, s, HarnessTokenUsageFlush{
			PruneBeforeMs: cutoff35, SessionPruneBeforeMs: cutoff35, DailyPruneBeforeMs: cutoff180,
		}, nil)
		if got := hcCount(t, s, "harness_cost_seen", "event_id='expired'"); got != 0 {
			t.Fatalf("seen not expired = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_daily", ""); got != 0 {
			t.Fatalf("expired daily retained = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_events", "event_count=1"); got != 1 {
			t.Fatalf("all-time carry lost = %d", got)
		}
		if got := hcCount(t, s, "session_token_usage_turns", "substr(event_id,1,6)='carry:'"); got != 1 {
			t.Fatalf("session carry lost = %d", got)
		}
		accepted := map[string]bool{"keep": true}
		hcFlush(t, s, HarnessTokenUsageFlush{
			CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted,
			PruneBeforeMs: cutoff35, SessionPruneBeforeMs: cutoff35, DailyPruneBeforeMs: cutoff180,
		}, nil)
		if len(accepted) != 0 {
			t.Fatalf("expired original-time replay accepted = %v", accepted)
		}
		if got := hcCount(t, s, "harness_cost_events", "event_count=1"); got != 1 {
			t.Fatalf("expired replay duplicated carry = %d", got)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = hcOpen(t, dir, Options{})
		hcFlush(t, s, HarnessTokenUsageFlush{
			CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted,
			PruneBeforeMs: cutoff35, SessionPruneBeforeMs: cutoff35, DailyPruneBeforeMs: cutoff180,
		}, nil)
		if got := hcCount(t, s, "harness_cost_events", "event_count=1"); got != 1 || len(accepted) != 0 {
			t.Fatalf("post-reopen expired replay changed data: rows=%d accepted=%v", got, accepted)
		}
	})
}

func TestHarnessCostCarryGroupingDistinctFieldsAndUnicodeKeys(t *testing.T) {
	base := int64(20000)*UsageDayMs + 15*hcHour
	cutoff := base + 100*hcHour
	lateTs := cutoff - 2*hcHour

	t.Run("root reply agent parent and every grouping field stay distinct", func(t *testing.T) {
		s := hcOpen(t, t.TempDir(), Options{})
		baseEv := hcEvent("base", "reply", lateTs)
		baseEv.InputTokens, baseEv.OutputTokens, baseEv.CacheReadTokens, baseEv.CacheWriteTokens = 1, 1, 1, 1
		baseEv.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}
		events := []HarnessCostEvent{baseEv}
		mutate := []func(*HarnessCostEvent){
			func(e *HarnessCostEvent) { e.RootReplyID = "root2" },
			func(e *HarnessCostEvent) { e.ReplyID = "reply2" },
			func(e *HarnessCostEvent) { e.AgentID = "agent2" },
			func(e *HarnessCostEvent) { e.ParentID = "parent2" },
			func(e *HarnessCostEvent) { e.Harness = "harness2" },
			func(e *HarnessCostEvent) { e.AccountKey = "account2" },
			func(e *HarnessCostEvent) { e.Provider = "provider2" },
			func(e *HarnessCostEvent) { e.Model = "model2" },
			func(e *HarnessCostEvent) { e.ProjectRoot = "/proj2" },
			func(e *HarnessCostEvent) { e.EventKind = "compaction" },
			func(e *HarnessCostEvent) {
				e.Cost.Total = hcF(0.125)
				e.Cost.TotalFromProvider = hcB(false)
			},
		}
		reset := hcEvent("", "reply", lateTs)
		reset.InputTokens, reset.OutputTokens, reset.CacheReadTokens, reset.CacheWriteTokens = 1, 1, 1, 1
		reset.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}
		for i, m := range mutate {
			e := reset
			e.EventID = "v" + string(rune('a'+i))
			m(&e)
			events = append(events, e)
		}
		// Same dimensions merge (including mixed nullable provider flag -> NULL),
		// while distinct provenance remains a separate row.
		dup := baseEv
		dup.EventID = "dup"
		dup.TsMs = lateTs + 60*1000
		dup.InputTokens, dup.OutputTokens, dup.CacheReadTokens, dup.CacheWriteTokens = 2, 2, 2, 2
		dup.Cost.Total = hcF(0.25)
		events = append(events, dup)
		piNil := events[11]
		piNil.EventID = "pi-nil-merge"
		piNil.TsMs = lateTs + 120*1000
		piNil.InputTokens, piNil.OutputTokens, piNil.CacheReadTokens, piNil.CacheWriteTokens = 2, 2, 2, 2
		piNil.Cost.Total = hcF(0.5)
		piNil.Cost.TotalFromProvider = nil
		events = append(events, piNil)
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: events, PruneBeforeMs: cutoff, SessionPruneBeforeMs: cutoff}, nil)

		rows := hcCostRows(t, s)
		if len(rows) != 12 {
			t.Fatalf("distinct carry rows = %d, want 12: %+v", len(rows), rows)
		}
		baseFields := func(r hcCostRow) bool {
			return r.RootReplyID == "root" && r.ReplyID == "reply" && r.AgentID == "agent" &&
				r.ParentID == "parent" && r.Harness == "pi-rpc" && r.AccountKey == "acct" &&
				r.Provider == "openrouter" && r.Model == "openrouter/x" &&
				r.ProjectRoot == "/proj" && r.EventKind == "message"
		}
		for _, r := range rows {
			if !strings.HasPrefix(r.EventID, HarnessCostCarryPrefix) {
				t.Fatalf("expected carry row, got %+v", r)
			}
			wantCount := int64(1)
			if baseFields(r) && r.Provenance == HarnessCostProvenanceProviderActual {
				wantCount = 2
				if r.CostTotal.Float64 != 0.375 || r.Input != 3 || r.Output != 3 || r.CacheRead != 3 || r.CacheWrite != 3 {
					t.Fatalf("merged provider carry = %+v", r)
				}
			}
			if baseFields(r) && r.Provenance == HarnessCostProvenancePiEstimate {
				wantCount = 2
				if r.CostTotal.Float64 != 0.625 || r.TotalFromProvider.Valid {
					t.Fatalf("merged pi carry nullable flag/total = %+v", r)
				}
			}
			if r.EventCount != wantCount {
				t.Fatalf("carry event_count = %+v, want %d", r, wantCount)
			}
		}
		ss := hcSnapshot(t, s, "reply", cutoff)
		var main SessionTokenUsageTurn
		for _, total := range ss.Totals {
			if total.Harness == "pi-rpc" && total.AccountKey == "acct" && total.Model == "openrouter/x" {
				main = total
			}
		}
		if got := main.Attribution; got.ProviderActual.USD != 1.125 || got.ProviderActual.Events != 8 ||
			got.PiEstimate.USD != 0.625 || got.PiEstimate.Events != 2 {
			t.Fatalf("session carry attribution collapse = %+v, totals=%+v", got, ss.Totals)
		}
	})

	t.Run("Go late carry key matches SQL fold key for unicode fields", func(t *testing.T) {
		s := hcOpen(t, t.TempDir(), Options{})
		cutoffA := cutoff + 200*hcHour
		u := hcEvent("late-unicode", "응답", cutoffA-hcHour)
		u.RootReplyID, u.AgentID, u.ParentID = "루트🙂", "에이전트", "부모"
		u.Harness, u.AccountKey, u.Provider, u.Model = "파이", "계정", "제공자", "모델"
		u.ProjectRoot, u.EventKind = "/프로젝트/한글", "message"
		u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens = 1, 1, 1, 1
		u.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{u}, PruneBeforeMs: cutoffA, SessionPruneBeforeMs: cutoffA}, nil)
		v := u
		v.EventID = "detail-unicode"
		v.TsMs = cutoffA + 30*60*1000
		v.Cost.Total = hcF(0.25)
		v.InputTokens, v.OutputTokens, v.CacheReadTokens, v.CacheWriteTokens = 2, 2, 2, 2
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{v}, PruneBeforeMs: cutoffA, SessionPruneBeforeMs: cutoffA}, nil)
		if got := hcCount(t, s, "harness_cost_events", "substr(event_id,1,6) <> 'carry:'"); got != 1 {
			t.Fatalf("detail before fold = %d", got)
		}
		cutoffB := cutoffA + hcHour
		hcFlush(t, s, HarnessTokenUsageFlush{PruneBeforeMs: cutoffB, SessionPruneBeforeMs: cutoffB}, nil)
		rows := hcCostRows(t, s)
		if len(rows) != 1 || !strings.HasPrefix(rows[0].EventID, HarnessCostCarryPrefix) {
			t.Fatalf("Go/SQL unicode carry keys diverged: %+v", rows)
		}
		r := rows[0]
		if r.EventCount != 2 || r.CostTotal.Float64 != 0.375 || r.Input != 3 || r.Output != 3 ||
			r.CacheRead != 3 || r.CacheWrite != 3 || r.TsMs != v.TsMs || r.ReplyID != "응답" {
			t.Fatalf("unicode merged carry = %+v", r)
		}
		ss := hcSnapshot(t, s, "응답", cutoffB)
		if len(ss.Totals) != 1 || ss.Totals[0].Attribution.ProviderActual.USD != 0.375 ||
			ss.Totals[0].Attribution.ProviderActual.Events != 2 {
			t.Fatalf("unicode session carry attribution = %+v", ss)
		}
	})
}

func TestHarnessCostLegacyHourPruneKeepsSessionDetailAttribution(t *testing.T) {
	ctx := context.Background()
	s := hcOpen(t, t.TempDir(), Options{})
	ts := int64(20000)*UsageDayMs + 16*hcHour
	ev := hcEvent("legacy-hour", "legacy", ts)
	ev.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}}, nil)
	if got := len(hcLoadBuckets(t, s, 0)); got != 1 {
		t.Fatalf("seed buckets = %d", got)
	}
	// Legacy bucket-only writer prunes hours without pruning session turns.
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, ts+hcHour, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got := hcLoadBuckets(t, s, 0); len(got) != 0 {
		t.Fatalf("legacy hour prune kept bucket: %+v", got)
	}
	rows := hcCostRows(t, s)
	if len(rows) != 1 || rows[0].EventID != "legacy-hour" {
		t.Fatalf("legacy hour prune folded/deleted cost detail: %+v", rows)
	}
	wantAttr := hcAttr(hcShare(0.25, 1, 10, 2, 3, 4), CostShare{})
	turns := hcTurns(t, s, "legacy")
	if len(turns) != 1 || turns[0].IsCarry() || turns[0].EventID != "legacy-hour" || turns[0].Attribution != wantAttr {
		t.Fatalf("session detail after legacy hour prune = %+v", turns)
	}
	ss := hcSnapshot(t, s, "legacy", ts-1)
	if len(ss.Totals) != 1 || ss.Totals[0].Attribution != wantAttr ||
		len(ss.Rows) != 1 || ss.Rows[0].Attribution != wantAttr {
		t.Fatalf("snapshot after legacy hour prune = %+v", ss)
	}
	rr := hcRange(t, s, ts, ts+hcHour)
	if len(rr) != 1 || rr[0].Attribution != wantAttr {
		t.Fatalf("range after legacy hour prune = %+v", rr)
	}
	daily := hcLoadDaily(t, s, 0)
	if len(daily) != 1 || daily[0].Attribution != wantAttr {
		t.Fatalf("daily after legacy hour prune = %+v", daily)
	}
}

func TestHarnessCostLegacyDenominatorAdmissionAndOrphanDetail(t *testing.T) {
	t.Run("pre-existing legacy turn blocks cost duplicate without doubling tokens", func(t *testing.T) {
		s := hcOpen(t, t.TempDir(), Options{})
		base := int64(20000)*UsageDayMs + 18*hcHour
		legacy := SessionTokenUsageTurn{
			EventID: "legacy-existing", TsMs: base, RootReplyID: "root", ReplyID: "r-legacy",
			AgentID: "r-legacy", ParentID: "parent", Harness: "pi-rpc", AccountKey: "acct",
			Model: "openrouter/x", InputTokens: 7, OutputTokens: 3, CacheReadTokens: 2, CacheWriteTokens: 1, Turns: 1,
		}
		hcFlush(t, s, HarnessTokenUsageFlush{SessionTurns: []SessionTokenUsageTurn{legacy}}, nil)
		if seen, err := s.HarnessCostSeen(context.Background(), "legacy-existing"); err != nil || !seen {
			t.Fatalf("legacy turn seen = %v, %v", seen, err)
		}
		ev := hcEvent("legacy-existing", "r-legacy", base)
		ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens = 99, 99, 99, 99
		ev.Cost = ReportedCost{Total: hcF(0.5), TotalFromProvider: hcB(true)}
		accepted := map[string]bool{"stale": true}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted}, nil)
		if len(accepted) != 0 {
			t.Fatalf("legacy denominator duplicate accepted = %v", accepted)
		}
		if got := hcCostRows(t, s); len(got) != 0 {
			t.Fatalf("legacy denominator duplicate wrote cost rows: %+v", got)
		}
		if got := hcCount(t, s, "harness_cost_daily", ""); got != 0 {
			t.Fatalf("legacy denominator duplicate wrote cost daily = %d", got)
		}
		if got := hcCount(t, s, "harness_cost_seen", "event_id='legacy-existing'"); got != 1 {
			t.Fatalf("seen gate not recorded = %d", got)
		}
		turns := hcTurns(t, s, "r-legacy")
		if len(turns) != 1 || turns[0].InputTokens != 7 || turns[0].Attribution != (CostAttribution{}) {
			t.Fatalf("legacy denominator changed: %+v", turns)
		}
		if got := hcCount(t, s, "harness_token_usage_buckets", ""); got != 0 {
			t.Fatalf("legacy denominator duplicate derived bucket = %d", got)
		}
	})

	t.Run("orphan cost detail attaches to older-binary pruned session carry", func(t *testing.T) {
		ctx := context.Background()
		s := hcOpen(t, t.TempDir(), Options{})
		base := int64(20000)*UsageDayMs + 19*hcHour
		ev := hcEvent("orphan", "r-orphan", base)
		ev.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}}, nil)
		// Simulate only the legacy session table having been pruned by an older binary.
		carryID := SessionTokenUsageCarryEventID("r-orphan", "pi-rpc", "acct", "openrouter/x")
		if err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `DELETE FROM session_token_usage_turns WHERE event_id='orphan'`); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO session_token_usage_turns (`+sessionUsageColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				carryID, base, "root", "r-orphan", "agent", "parent", "pi-rpc", "acct", "openrouter/x",
				10, 2, 3, 4, 1)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		wantAttr := hcAttr(hcShare(0.25, 1, 10, 2, 3, 4), CostShare{})
		turns := hcTurns(t, s, "r-orphan")
		if len(turns) != 1 || !turns[0].IsCarry() || turns[0].Attribution != wantAttr {
			t.Fatalf("orphan turn attribution = %+v", turns)
		}
		ss := hcSnapshot(t, s, "r-orphan", base)
		if len(ss.Totals) != 1 || ss.Totals[0].Attribution != wantAttr || len(ss.Rows) != 0 {
			t.Fatalf("orphan snapshot = %+v", ss)
		}
		if got := hcLoadBuckets(t, s, 0); len(got) != 1 || got[0].Attribution != wantAttr {
			t.Fatalf("orphan bucket = %+v", got)
		}
		// Range reads stay detail-only: the pruned/anonymous event does not leak.
		if got := hcRange(t, s, base, base+1); len(got) != 0 {
			t.Fatalf("orphan leaked into range: %+v", got)
		}
	})
}

func hcTableColumns(t *testing.T, s *Store, table string) []string {
	t.Helper()
	var out []string
	err := s.read(context.Background(), func(db querier) error {
		rows, err := db.QueryContext(context.Background(), "PRAGMA table_info("+table+")")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var cid int
			var name, typ string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
				return err
			}
			out = append(out, name+":"+typ+":"+string(rune('0'+notnull))+":"+string(rune('0'+pk)))
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHarnessCostIndexedExpiryLegacySchemaAndReimportCompat(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	var stored string
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&stored)
	}); err != nil || stored != "1" {
		t.Fatalf("stored schema version = %q, err=%v", stored, err)
	}
	for _, table := range keyedTables {
		switch table {
		case "harness_cost_events", "harness_cost_seen", "harness_cost_daily",
			"session_token_usage_turns", "harness_token_usage_buckets", "harness_token_usage_daily":
			t.Fatalf("additive/in-use ledger table %s must stay outside keyedTables", table)
		}
	}
	for _, tc := range []struct {
		name, query string
		args        []any
		want        string
	}{
		{"probe", harnessCostExpiryProbeSQL, []any{int64(100)}, "idx_harness_cost_events_expiry"},
		{"fold", harnessCostCarryFoldSQL, []any{HarnessCostCarryPrefix, int64(100)}, "idx_harness_cost_events_expiry"},
		{"delete", harnessCostExpiryDeleteSQL, []any{int64(100)}, "idx_harness_cost_events_expiry"},
		{"seen-delete", `DELETE FROM harness_cost_seen WHERE ts_ms < ?`, []any{int64(100)}, "idx_harness_cost_seen_expiry"},
		{"daily-delete", `DELETE FROM harness_cost_daily WHERE day_start < ?`, []any{int64(100)}, "sqlite_autoindex_harness_cost_daily_1"},
	} {
		plan := hcPlan(t, s, tc.query, tc.args...)
		if !strings.Contains(plan, tc.want) || strings.Contains(plan, "SCAN ") {
			t.Errorf("%s expiry plan lacks %s or scans:\n%s", tc.name, tc.want, plan)
		}
	}

	wantLegacy := map[string][]string{
		"session_token_usage_turns": {
			"event_id:TEXT:0:1", "ts_ms:INTEGER:1:0", "root_reply_id:TEXT:1:0", "reply_id:TEXT:1:0",
			"agent_id:TEXT:1:0", "parent_id:TEXT:1:0", "harness:TEXT:1:0", "account_key:TEXT:1:0",
			"model:TEXT:1:0", "input_tokens:INTEGER:1:0", "output_tokens:INTEGER:1:0",
			"cache_read_tokens:INTEGER:1:0", "cache_write_tokens:INTEGER:1:0", "turns:INTEGER:1:0",
		},
		"harness_token_usage_buckets": {
			"bucket_start:INTEGER:1:1", "harness:TEXT:1:2", "account_key:TEXT:1:3", "model:TEXT:1:4",
			"input_tokens:INTEGER:1:0", "output_tokens:INTEGER:1:0", "cache_read_tokens:INTEGER:1:0",
			"cache_write_tokens:INTEGER:1:0", "turns:INTEGER:1:0", "updated_at:INTEGER:1:0",
		},
		"harness_token_usage_daily": {
			"day_start:INTEGER:1:1", "harness:TEXT:1:2", "account_key:TEXT:1:3", "model:TEXT:1:4",
			"project_root:TEXT:1:5", "input_tokens:INTEGER:1:0", "output_tokens:INTEGER:1:0",
			"cache_read_tokens:INTEGER:1:0", "cache_write_tokens:INTEGER:1:0", "turns:INTEGER:1:0",
			"updated_at:INTEGER:1:0",
		},
	}
	for table, want := range wantLegacy {
		got := hcTableColumns(t, s, table)
		gotCopy := append([]string(nil), got...)
		wantCopy := append([]string(nil), want...)
		sort.Strings(gotCopy)
		sort.Strings(wantCopy)
		if !reflect.DeepEqual(gotCopy, wantCopy) {
			t.Fatalf("legacy schema %s changed:\ngot  %v\nwant %v", table, got, want)
		}
	}

	base := int64(20000)*UsageDayMs + 17*hcHour
	ev := hcEvent("compat", "r-compat", base)
	ev.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}}, nil)
	// Old writer path: legacy bucket/daily/session writes without cost tables.
	oldTurn := SessionTokenUsageTurn{
		EventID: "old-turn", TsMs: base + 10*60*1000, RootReplyID: "root", ReplyID: "r-old",
		AgentID: "r-old", ParentID: "parent", Harness: "h", Model: "m",
		InputTokens: 2, OutputTokens: 3, CacheReadTokens: 4, CacheWriteTokens: 5, Turns: 1,
	}
	if err := s.AddHarnessTokenUsageBuckets(ctx,
		[]HarnessTokenUsageBucket{{BucketStart: base, Harness: "h", AccountKey: "k", Model: "m", InputTokens: 1}},
		0, []HarnessTokenUsageDaily{{DayStart: FloorUTCDayStart(base), Harness: "h", AccountKey: "k", Model: "m", InputTokens: 1}}, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionTurns: []SessionTokenUsageTurn{oldTurn}}); err != nil {
		t.Fatal(err)
	}
	beforeCost := hcCostRows(t, s)
	beforeDaily := hcCostDailyRows(t, s)
	// Exercise the exact reimport clear-list.
	if err := s.write(ctx, durable, func(tx *sql.Tx) error {
		for _, table := range keyedTables {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := hcCostRows(t, s); !reflect.DeepEqual(got, beforeCost) {
		t.Fatalf("reimport clear changed cost events: before=%+v after=%+v", beforeCost, got)
	}
	if got := hcCostDailyRows(t, s); !reflect.DeepEqual(got, beforeDaily) {
		t.Fatalf("reimport clear changed cost daily")
	}
	if got := hcCount(t, s, "harness_cost_seen", ""); got != 1 {
		t.Fatalf("reimport clear lost seen rows = %d", got)
	}
	if got := hcCount(t, s, "session_token_usage_turns", ""); got != 2 {
		t.Fatalf("reimport clear lost legacy session rows = %d", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = hcOpen(t, dir, Options{})
	if got := hcCostRows(t, s); !reflect.DeepEqual(got, beforeCost) {
		t.Fatalf("reopen cost events = %+v", got)
	}
	// Old reader projections still round-trip the legacy tables untouched.
	if got := hcLoadBuckets(t, s, 0); len(got) != 2 {
		t.Fatalf("legacy bucket read after reopen = %+v", got)
	}
	if got := hcLoadDaily(t, s, 0); len(got) != 2 {
		t.Fatalf("legacy daily read after reopen = %+v", got)
	}
	if got := hcTurns(t, s, "r-old"); len(got) != 1 || got[0].EventID != "old-turn" {
		t.Fatalf("legacy session read after reopen = %+v", got)
	}
	wantAttr := hcAttr(hcShare(0.25, 1, 10, 2, 3, 4), CostShare{})
	ss := hcSnapshot(t, s, "r-compat", base-1)
	if len(ss.Totals) != 1 || ss.Totals[0].Attribution != wantAttr {
		t.Fatalf("cost attribution after reimport/reopen = %+v", ss)
	}
}
