package wswhiteboard

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func panelPriorFixtureState() State {
	at := func(sec int) string {
		return stateNow.Add(time.Duration(sec) * time.Second).Format(time.RFC3339Nano)
	}
	return State{
		EntrySeq:     10,
		PanelCounter: 4,
		LoadedAt:     "2026-12-30T00:00:00.000Z",
		Topics: []TopicDoc{
			{
				Name: "alpha",
				Entries: []Entry{
					{ID: "e1", Kind: EntryPanel, PanelID: "p1", Text: "p1-v1", At: at(1)},
					{ID: "e2", Kind: EntryAgent, Text: "status log", At: at(2)},
					{ID: "e3", Kind: EntryPanel, PanelID: "p2", Text: "p2-v1", At: at(3), Mockup: &MockupMeta{Root: "index.html", SHA256: "abc"}},
					{ID: "e4", Kind: EntryPanel, PanelID: "p1", Text: "p1-v2", At: at(4)},
					{ID: "e5", Kind: EntryPanel, PanelID: "p1", Text: "p1-v3", At: at(5)},
					{ID: "e6", Kind: EntryPanel, PanelID: "p2", Text: "p2-v2", At: at(6)},
					{ID: "e7", Kind: EntryPanel, PanelID: "p3", Text: "p3-new-only", At: at(7)},
				},
			},
			{
				Name: "beta",
				Entries: []Entry{
					{ID: "e8", Kind: EntryPanel, PanelID: "p4", Text: "p4-v1", At: at(8)},
					{ID: "e9", Kind: EntryAgent, Role: EntryRoleReply, Text: "reply", At: at(9)},
					{ID: "e10", Kind: EntryPanel, PanelID: "p4", Text: "p4-v2", At: at(10)},
				},
			},
		},
	}
}

func TestPanelPriorBatchedColdLookupAndCache(t *testing.T) {
	s := panelPriorFixtureState()
	var o displayObserver
	var logs []string
	var logMu sync.Mutex
	opts := o.options()
	opts.Logf = func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, opts)
	if b.full {
		t.Fatal("expected cold BoardDB open")
	}

	reqP1V2 := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e4"}
	reqP1V3 := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e5"}
	reqP1V1 := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e1"}
	reqP2V2 := PanelPriorRequest{Topic: "alpha", PanelID: "p2", EntryID: "e6"}
	reqP3New := PanelPriorRequest{Topic: "alpha", PanelID: "p3", EntryID: "e7"}
	reqP4V2 := PanelPriorRequest{Topic: "beta", PanelID: "p4", EntryID: "e10"}
	reqMissingTopic := PanelPriorRequest{Topic: "missing", PanelID: "p1", EntryID: "e5"}
	reqInvalidID := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "bad"}
	reqEmptyPanel := PanelPriorRequest{Topic: "alpha", PanelID: "", EntryID: "e5"}

	reqs := []PanelPriorRequest{
		reqP1V2, reqP1V3, reqP1V1, reqP2V2, reqP3New,
		reqP4V2, reqMissingTopic, reqInvalidID, reqEmptyPanel,
	}
	got := b.LookupPanelPriors(reqs)

	// Exactly 2 SQLite queries: 1 for alpha, 1 for beta.
	if q := o.count("panel-prior-lookup"); q != 2 {
		t.Fatalf("panel-prior-lookup queries = %d, want 2 (1 per topic)", q)
	}
	if b.full || o.count("entries-full-load") != 0 {
		t.Fatal("LookupPanelPriors unexpectedly loaded full history")
	}

	want := map[PanelPriorRequest]PanelPriorRevision{
		reqP1V2:         {EntryID: "e1", Text: "p1-v1", HasPrior: true},
		reqP1V3:         {EntryID: "e4", Text: "p1-v2", HasPrior: true},
		reqP1V1:         {HasPrior: false},
		reqP2V2:         {EntryID: "e3", Text: "p2-v1", HasPrior: true, Mockup: true},
		reqP3New:        {HasPrior: false},
		reqP4V2:         {EntryID: "e8", Text: "p4-v1", HasPrior: true},
		reqMissingTopic: {HasPrior: false},
		reqInvalidID:    {HasPrior: false},
		reqEmptyPanel:   {HasPrior: false},
	}
	for req, w := range want {
		if got[req] != w {
			t.Fatalf("req %+v: got %+v, want %+v", req, got[req], w)
		}
	}

	// Expected fallbacks stay silent.
	logMu.Lock()
	if len(logs) != 0 {
		t.Fatalf("expected zero logs for normal lookups/fallbacks, got %v", logs)
	}
	logMu.Unlock()

	// Verify EXPLAIN QUERY PLAN uses entries_topic_seq.
	var planLines []string
	rows, err := b.db.Query(
		`EXPLAIN QUERY PLAN SELECT e.entry_id, e.entry_seq, e.entry_json, p.body` +
			` FROM entries e LEFT JOIN panels p ON p.entry_id = e.entry_id` +
			` WHERE e.topic_dir = 't1' AND e.entry_seq < 10` +
			` AND json_extract(CAST(e.entry_json AS TEXT), '$.kind') = 'panel'` +
			` AND json_extract(CAST(e.entry_json AS TEXT), '$.panel_id') IN ('p1','p2')` +
			` ORDER BY e.entry_seq DESC`,
	)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v", err)
	}
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			rows.Close()
			t.Fatalf("scan plan: %v", err)
		}
		planLines = append(planLines, detail)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("plan rows err: %v", err)
	}
	_ = rows.Close()
	if !strings.Contains(strings.Join(planLines, "\n"), "entries_topic_seq") {
		t.Fatalf("expected entries_topic_seq index in query plan, got:\n%s", strings.Join(planLines, "\n"))
	}

	// Repeat call on same generation serves purely from LRU cache (0 new SQL queries).
	gotAgain := b.LookupPanelPriors(reqs)
	if q := o.count("panel-prior-lookup"); q != 2 {
		t.Fatalf("repeat lookup issued SQL queries: total %d, want 2", q)
	}
	for req, w := range want {
		if gotAgain[req] != w {
			t.Fatalf("cached req %+v: got %+v, want %+v", req, gotAgain[req], w)
		}
	}

	// Warm / projection lookup after Snapshot uses full-memory fast path (0 new SQL queries).
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if projGot := p.LookupPanelPriors([]PanelPriorRequest{reqP1V3, reqP2V2, reqP4V2}); projGot[reqP1V3] != want[reqP1V3] || projGot[reqP2V2] != want[reqP2V2] || projGot[reqP4V2] != want[reqP4V2] {
		t.Fatalf("projection lookup mismatch: %+v", projGot)
	}
	if q := o.count("panel-prior-lookup"); q != 2 {
		t.Fatalf("projection cache hit issued SQL queries: total %d, want 2", q)
	}

	// Commit a new revision: generation bumps, lookup syncs to memory fast path (0 SQL).
	if err := b.Update(func(st *State) error {
		st.EntrySeq++
		id := fmt.Sprintf("e%d", st.EntrySeq)
		doc := folderDoc(st, "alpha")
		doc.Entries = append(doc.Entries, Entry{
			ID:      id,
			Kind:    EntryPanel,
			PanelID: "p1",
			Text:    "p1-v4",
			At:      stateNow.Add(20 * time.Second).Format(time.RFC3339Nano),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	beforeWarm := o.count("panel-prior-lookup")
	reqP1V4 := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e11"}
	gotWarm := b.LookupPanelPriors([]PanelPriorRequest{reqP1V4})
	if o.count("panel-prior-lookup") != beforeWarm {
		t.Fatalf("warm full-memory BoardDB issued SQL queries: %d -> %d", beforeWarm, o.count("panel-prior-lookup"))
	}
	if gotWarm[reqP1V4] != (PanelPriorRevision{EntryID: "e5", Text: "p1-v3", HasPrior: true}) {
		t.Fatalf("warm lookup got %+v", gotWarm[reqP1V4])
	}

	// Old projection closure still reflects its immutable generation.
	oldGot := p.LookupPanelPriors([]PanelPriorRequest{reqP1V3})
	if oldGot[reqP1V3] != want[reqP1V3] {
		t.Fatalf("old projection lookup changed: %+v", oldGot[reqP1V3])
	}
}

func TestPanelPriorProjectStateAgreement(t *testing.T) {
	s := panelPriorFixtureState()
	p := ProjectState(s, 2)
	req := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e5"}
	reqMock := PanelPriorRequest{Topic: "alpha", PanelID: "p2", EntryID: "e6"}
	reqNew := PanelPriorRequest{Topic: "alpha", PanelID: "p3", EntryID: "e7"}
	got := p.LookupPanelPriors([]PanelPriorRequest{req, reqMock, reqNew})
	if got[req] != (PanelPriorRevision{EntryID: "e4", Text: "p1-v2", HasPrior: true}) {
		t.Fatalf("ProjectState req: got %+v", got[req])
	}
	if got[reqMock] != (PanelPriorRevision{EntryID: "e3", Text: "p2-v1", HasPrior: true, Mockup: true}) {
		t.Fatalf("ProjectState mockup req: got %+v", got[reqMock])
	}
	if got[reqNew].HasPrior {
		t.Fatalf("ProjectState new panel should not have prior: %+v", got[reqNew])
	}
	// filterTopics retains priorLookup.
	filtered := p.filterTopics([]string{"alpha"})
	if fg := filtered.LookupPanelPriors([]PanelPriorRequest{req}); fg[req] != got[req] {
		t.Fatalf("filtered projection lost priorLookup: %+v", fg[req])
	}
}

func TestPanelPriorEarlyStopAndSQLiteErrorLogging(t *testing.T) {
	// Build a topic with many older revisions of p1 to confirm early exit stops
	// scanning rows once the requested revision is satisfied.
	s := State{
		EntrySeq:     0,
		PanelCounter: 1,
		LoadedAt:     "2026-12-30T00:00:00.000Z",
		Topics:       []TopicDoc{{Name: "many"}},
	}
	for i := 1; i <= 25; i++ {
		s.EntrySeq++
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
			ID:      fmt.Sprintf("e%d", s.EntrySeq),
			Kind:    EntryPanel,
			PanelID: "p1",
			Text:    fmt.Sprintf("rev-%d", i),
			At:      stateNow.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		})
	}
	var o displayObserver
	var logs []string
	var logMu sync.Mutex
	opts := o.options()
	opts.Logf = func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, opts)

	req := PanelPriorRequest{Topic: "many", PanelID: "p1", EntryID: "e25"}
	got := b.LookupPanelPriors([]PanelPriorRequest{req})
	if got[req] != (PanelPriorRevision{EntryID: "e24", Text: "rev-24", HasPrior: true}) {
		t.Fatalf("got %+v, want e24/rev-24", got[req])
	}
	if o.rows["panel-prior-lookup"] != 1 {
		t.Fatalf("expected early stop after 1 scanned row, scanned %d", o.rows["panel-prior-lookup"])
	}

	// Simulate an unexpected SQLite failure by dropping the panels table.
	if _, err := b.db.Exec(`DROP TABLE panels`); err != nil {
		t.Fatal(err)
	}
	reqErr := PanelPriorRequest{Topic: "many", PanelID: "p1", EntryID: "e20"}
	gotErr := b.LookupPanelPriors([]PanelPriorRequest{reqErr})
	if _, present := gotErr[reqErr]; present {
		t.Fatalf("failed lookup should not synthesize HasPrior:false result: %+v", gotErr[reqErr])
	}
	logMu.Lock()
	if len(logs) == 0 || !strings.Contains(logs[0], "whiteboard panel prior lookup many:") {
		t.Fatalf("expected logged SQLite error, got %v", logs)
	}
	logMu.Unlock()

	// Ensure failed lookup was NOT cached in the LRU.
	b.mu.Lock()
	_, cached := b.panelPriorLookup.getLocked(reqErr)
	b.mu.Unlock()
	if cached {
		t.Fatal("failed DB lookup poisoned the LRU cache")
	}
}

func TestPanelPriorCacheLRUEvictionBounds(t *testing.T) {
	c := newBoardPanelPriorLookup(1, 2, 1024)
	r1 := PanelPriorRequest{Topic: "t", PanelID: "p1", EntryID: "e2"}
	r2 := PanelPriorRequest{Topic: "t", PanelID: "p2", EntryID: "e3"}
	r3 := PanelPriorRequest{Topic: "t", PanelID: "p3", EntryID: "e4"}
	v := PanelPriorRevision{EntryID: "e1", Text: "body", HasPrior: true}

	c.putLocked(r1, v)
	c.putLocked(r2, v)
	if _, ok := c.getLocked(r1); !ok {
		t.Fatal("expected r1 hit")
	}
	// r1 promoted; inserting r3 evicts r2.
	c.putLocked(r3, v)
	if _, ok := c.getLocked(r2); ok {
		t.Fatal("expected r2 to be evicted")
	}
	if _, ok := c.getLocked(r1); !ok {
		t.Fatal("expected promoted r1 to remain")
	}
	if entries, bytes := c.size(); entries != 2 || bytes != panelPriorCacheCost(r1, v)+panelPriorCacheCost(r3, v) {
		t.Fatalf("unexpected entry-cap size: %d/%d", entries, bytes)
	}

	// Byte cap: oversized entry is not retained, and adding a fitting entry evicts older ones.
	oneCost := panelPriorCacheCost(r1, v)
	bc := newBoardPanelPriorLookup(1, 10, 2*oneCost-1)
	bc.putLocked(r1, v)
	bc.putLocked(r2, v)
	if entries, bytes := bc.size(); entries != 1 || bytes != oneCost {
		t.Fatalf("unexpected byte-cap size: %d/%d want 1/%d", entries, bytes, oneCost)
	}
	huge := PanelPriorRevision{EntryID: "e1", Text: strings.Repeat("x", 4*oneCost), HasPrior: true}
	bc.putLocked(r3, huge)
	if _, ok := bc.getLocked(r3); ok {
		t.Fatal("oversized entry should not be retained")
	}
	if entries, _ := bc.size(); entries != 1 {
		t.Fatalf("oversized put disturbed retained entry count: %d", entries)
	}
}
