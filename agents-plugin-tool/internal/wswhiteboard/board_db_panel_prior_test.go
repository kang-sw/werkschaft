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
	reqFutureID := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e99"}

	reqs := []PanelPriorRequest{
		reqP1V2, reqP1V3, reqP1V1, reqP2V2, reqP3New,
		reqP4V2, reqMissingTopic, reqInvalidID, reqEmptyPanel, reqFutureID,
	}

	// Metadata-only lookup: 1 batched query per topic on entries table, 0 body queries.
	metaGot := b.LookupPanelPriorMeta(reqs)
	if q := o.count("panel-prior-meta-lookup"); q != 2 {
		t.Fatalf("panel-prior-meta-lookup queries = %d, want 2 (1 per topic)", q)
	}
	if q := o.count("panel-prior-body-lookup"); q != 0 {
		t.Fatalf("panel-prior-body-lookup queries on meta lookup = %d, want 0", q)
	}
	if metaGot[reqP1V3] != (PanelPriorRevision{EntryID: "e4", HasPrior: true}) {
		t.Fatalf("meta reqP1V3 = %+v", metaGot[reqP1V3])
	}
	if metaGot[reqP2V2] != (PanelPriorRevision{EntryID: "e3", HasPrior: true, Mockup: true}) {
		t.Fatalf("meta reqP2V2 = %+v", metaGot[reqP2V2])
	}
	if metaGot[reqFutureID].HasPrior {
		t.Fatalf("maxID guard failed for future entry e99: %+v", metaGot[reqFutureID])
	}

	// Full lookup reuses cached meta (0 new meta queries) and issues 1 batched body query.
	got := b.LookupPanelPriors(reqs)
	if q := o.count("panel-prior-meta-lookup"); q != 2 {
		t.Fatalf("panel-prior-meta-lookup queries after full lookup = %d, want 2", q)
	}
	if q := o.count("panel-prior-body-lookup"); q != 1 {
		t.Fatalf("panel-prior-body-lookup queries = %d, want 1", q)
	}
	if b.full || o.count("entries-full-load") != 0 {
		t.Fatal("LookupPanelPriors unexpectedly loaded full history")
	}

	want := map[PanelPriorRequest]PanelPriorRevision{
		reqP1V2:         {EntryID: "e1", Text: "p1-v1", HasPrior: true},
		reqP1V3:         {EntryID: "e4", Text: "p1-v2", HasPrior: true},
		reqP1V1:         {HasPrior: false},
		reqP2V2:         {EntryID: "e3", Text: "", HasPrior: true, Mockup: true},
		reqP3New:        {HasPrior: false},
		reqP4V2:         {EntryID: "e8", Text: "p4-v1", HasPrior: true},
		reqMissingTopic: {HasPrior: false},
		reqInvalidID:    {HasPrior: false},
		reqEmptyPanel:   {HasPrior: false},
		reqFutureID:     {HasPrior: false},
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
		`EXPLAIN QUERY PLAN SELECT e.entry_id, e.entry_seq, e.entry_json` +
			` FROM entries e` +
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

	// Repeat call on same generation serves purely from LRU caches (0 new SQL queries).
	gotAgain := b.LookupPanelPriors(reqs)
	if q := o.count("panel-prior-meta-lookup"); q != 2 {
		t.Fatalf("repeat lookup issued meta SQL queries: total %d, want 2", q)
	}
	if q := o.count("panel-prior-body-lookup"); q != 1 {
		t.Fatalf("repeat lookup issued body SQL queries: total %d, want 1", q)
	}
	for req, w := range want {
		if gotAgain[req] != w {
			t.Fatalf("cached req %+v: got %+v, want %+v", req, gotAgain[req], w)
		}
	}

	// Projection lookup at same generation hits cache (0 new SQL queries).
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if projGot := p.LookupPanelPriors([]PanelPriorRequest{reqP1V3, reqP2V2, reqP4V2}); projGot[reqP1V3] != want[reqP1V3] || projGot[reqP2V2] != want[reqP2V2] || projGot[reqP4V2] != want[reqP4V2] {
		t.Fatalf("projection lookup mismatch: %+v", projGot)
	}
	if projMeta := p.LookupPanelPriorMeta([]PanelPriorRequest{reqP1V3, reqFutureID}); projMeta[reqP1V3] != (PanelPriorRevision{EntryID: "e4", HasPrior: true}) || projMeta[reqFutureID].HasPrior {
		t.Fatalf("projection meta mismatch: %+v", projMeta)
	}
	if o.count("panel-prior-meta-lookup") != 2 || o.count("panel-prior-body-lookup") != 1 {
		t.Fatalf("projection cache hit issued SQL queries: meta=%d body=%d", o.count("panel-prior-meta-lookup"), o.count("panel-prior-body-lookup"))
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
	beforeMeta := o.count("panel-prior-meta-lookup")
	beforeBody := o.count("panel-prior-body-lookup")
	reqP1V4 := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e11"}
	gotWarm := b.LookupPanelPriors([]PanelPriorRequest{reqP1V4})
	if o.count("panel-prior-meta-lookup") != beforeMeta || o.count("panel-prior-body-lookup") != beforeBody {
		t.Fatalf("warm full-memory BoardDB issued SQL queries")
	}
	if gotWarm[reqP1V4] != (PanelPriorRevision{EntryID: "e5", Text: "p1-v3", HasPrior: true}) {
		t.Fatalf("warm lookup got %+v", gotWarm[reqP1V4])
	}

	// Old projection closure still reflects its immutable generation (and maxID=10).
	oldGot := p.LookupPanelPriors([]PanelPriorRequest{reqP1V3, reqP1V4})
	if oldGot[reqP1V3] != want[reqP1V3] || oldGot[reqP1V4].HasPrior {
		t.Fatalf("old projection lookup changed or leaked future entry: %+v", oldGot)
	}
}

func TestPanelPriorMetaCacheSurvivesLargeBodies(t *testing.T) {
	largeBody := strings.Repeat("L", 900<<10) // ~900 KiB each; 3 panels > 2 MiB bodyCache cap
	at := func(sec int) string {
		return stateNow.Add(time.Duration(sec) * time.Second).Format(time.RFC3339Nano)
	}
	s := State{
		EntrySeq:     6,
		PanelCounter: 3,
		LoadedAt:     "2026-12-30T00:00:00.000Z",
		Topics: []TopicDoc{{
			Name: "big",
			Entries: []Entry{
				{ID: "e1", Kind: EntryPanel, PanelID: "p1", Text: largeBody, At: at(1)},
				{ID: "e2", Kind: EntryPanel, PanelID: "p2", Text: largeBody, At: at(2)},
				{ID: "e3", Kind: EntryPanel, PanelID: "p3", Text: largeBody, At: at(3)},
				{ID: "e4", Kind: EntryPanel, PanelID: "p1", Text: "cur-1", At: at(4)},
				{ID: "e5", Kind: EntryPanel, PanelID: "p2", Text: "cur-2", At: at(5)},
				{ID: "e6", Kind: EntryPanel, PanelID: "p3", Text: "cur-3", At: at(6)},
			},
		}},
	}
	var o displayObserver
	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, o.options())
	reqs := []PanelPriorRequest{
		{Topic: "big", PanelID: "p1", EntryID: "e4"},
		{Topic: "big", PanelID: "p2", EntryID: "e5"},
		{Topic: "big", PanelID: "p3", EntryID: "e6"},
	}

	got := b.LookupPanelPriors(reqs)
	if len(got) != 3 {
		t.Fatalf("got %d priors, want 3", len(got))
	}
	metaQueries := o.count("panel-prior-meta-lookup")
	bodyQueries := o.count("panel-prior-body-lookup")
	if metaQueries != 1 || bodyQueries != 1 {
		t.Fatalf("initial queries meta=%d body=%d, want 1/1", metaQueries, bodyQueries)
	}

	// bodyCache evicted e1 because 3 * 900 KiB > 2 MiB, but metaCache MUST still hit with 0 SQL.
	metaAgain := b.LookupPanelPriorMeta(reqs)
	if o.count("panel-prior-meta-lookup") != metaQueries || o.count("panel-prior-body-lookup") != bodyQueries {
		t.Fatalf("meta lookup after >2MiB body eviction issued SQL queries: meta=%d->%d body=%d->%d",
			metaQueries, o.count("panel-prior-meta-lookup"), bodyQueries, o.count("panel-prior-body-lookup"))
	}
	for i, req := range reqs {
		wantID := fmt.Sprintf("e%d", i+1)
		if !metaAgain[req].HasPrior || metaAgain[req].EntryID != wantID {
			t.Fatalf("metaAgain[%+v] = %+v, want %s", req, metaAgain[req], wantID)
		}
	}
}

func TestPanelPriorProjectStateAgreement(t *testing.T) {
	s := panelPriorFixtureState()
	p := ProjectState(s, 2)
	req := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e5"}
	reqMock := PanelPriorRequest{Topic: "alpha", PanelID: "p2", EntryID: "e6"}
	reqNew := PanelPriorRequest{Topic: "alpha", PanelID: "p3", EntryID: "e7"}
	reqFuture := PanelPriorRequest{Topic: "alpha", PanelID: "p1", EntryID: "e99"}
	got := p.LookupPanelPriors([]PanelPriorRequest{req, reqMock, reqNew, reqFuture})
	if got[req] != (PanelPriorRevision{EntryID: "e4", Text: "p1-v2", HasPrior: true}) {
		t.Fatalf("ProjectState req: got %+v", got[req])
	}
	if got[reqMock] != (PanelPriorRevision{EntryID: "e3", Text: "p2-v1", HasPrior: true, Mockup: true}) {
		t.Fatalf("ProjectState mockup req: got %+v", got[reqMock])
	}
	if got[reqNew].HasPrior || got[reqFuture].HasPrior {
		t.Fatalf("ProjectState new/future panel should not have prior: new=%+v future=%+v", got[reqNew], got[reqFuture])
	}
	meta := p.LookupPanelPriorMeta([]PanelPriorRequest{req, reqFuture})
	if meta[req] != (PanelPriorRevision{EntryID: "e4", HasPrior: true}) || meta[reqFuture].HasPrior {
		t.Fatalf("ProjectState meta mismatch: %+v", meta)
	}
	// filterTopics retains priorLookup and priorMetaLookup.
	filtered := p.filterTopics([]string{"alpha"})
	if fg := filtered.LookupPanelPriors([]PanelPriorRequest{req}); fg[req] != got[req] {
		t.Fatalf("filtered projection lost priorLookup: %+v", fg[req])
	}
	if fm := filtered.LookupPanelPriorMeta([]PanelPriorRequest{req}); fm[req] != meta[req] {
		t.Fatalf("filtered projection lost priorMetaLookup: %+v", fm[req])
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
	if o.rows["panel-prior-meta-lookup"] != 1 {
		t.Fatalf("expected early stop after 1 scanned meta row, scanned %d", o.rows["panel-prior-meta-lookup"])
	}
	if o.rows["panel-prior-body-lookup"] != 1 {
		t.Fatalf("expected 1 scanned body row, scanned %d", o.rows["panel-prior-body-lookup"])
	}

	// Simulate an unexpected SQLite failure by dropping the panels table.
	if _, err := b.db.Exec(`DROP TABLE panels`); err != nil {
		t.Fatal(err)
	}
	reqErr := PanelPriorRequest{Topic: "many", PanelID: "p1", EntryID: "e20"}
	gotErr := b.LookupPanelPriors([]PanelPriorRequest{reqErr})
	if _, present := gotErr[reqErr]; present {
		t.Fatalf("failed body lookup should not synthesize partial result: %+v", gotErr[reqErr])
	}
	logMu.Lock()
	if len(logs) == 0 || !strings.Contains(logs[0], "whiteboard panel prior body lookup:") {
		t.Fatalf("expected logged SQLite error, got %v", logs)
	}
	logMu.Unlock()

	// Ensure failed body lookup was NOT cached in bodyCache.
	b.mu.Lock()
	_, cached := b.panelPriorLookup.getBodyLocked("e19")
	b.mu.Unlock()
	if cached {
		t.Fatal("failed DB body lookup poisoned bodyCache")
	}
}

func TestPanelPriorCacheLRUEvictionBounds(t *testing.T) {
	c := newBoardPanelPriorLookup(1, 10, 2, 1024, 2, 1024)
	r1 := PanelPriorRequest{Topic: "t", PanelID: "p1", EntryID: "e2"}
	r2 := PanelPriorRequest{Topic: "t", PanelID: "p2", EntryID: "e3"}
	r3 := PanelPriorRequest{Topic: "t", PanelID: "p3", EntryID: "e4"}
	m := PanelPriorMeta{EntryID: "e1", HasPrior: true}

	c.putMetaLocked(r1, m)
	c.putMetaLocked(r2, m)
	if _, ok := c.getMetaLocked(r1); !ok {
		t.Fatal("expected r1 meta hit")
	}
	// r1 promoted; inserting r3 evicts r2.
	c.putMetaLocked(r3, m)
	if _, ok := c.getMetaLocked(r2); ok {
		t.Fatal("expected r2 meta to be evicted")
	}
	if _, ok := c.getMetaLocked(r1); !ok {
		t.Fatal("expected promoted r1 meta to remain")
	}
	if entries, bytes := c.metaCache.size(); entries != 2 || bytes != panelPriorMetaCost(r1, m)+panelPriorMetaCost(r3, m) {
		t.Fatalf("unexpected meta entry-cap size: %d/%d", entries, bytes)
	}

	// Body byte cap: oversized body is not retained, and adding a fitting body evicts older ones.
	body := "body"
	oneCost := panelPriorBodyCost("e1", body)
	bc := newBoardPanelPriorLookup(1, 10, 10, 4096, 10, 2*oneCost-1)
	bc.putBodyLocked("e1", body)
	bc.putBodyLocked("e2", body)
	if entries, bytes := bc.bodyCache.size(); entries != 1 || bytes != oneCost {
		t.Fatalf("unexpected body byte-cap size: %d/%d want 1/%d", entries, bytes, oneCost)
	}
	bc.putBodyLocked("e3", strings.Repeat("x", 4*oneCost))
	if _, ok := bc.getBodyLocked("e3"); ok {
		t.Fatal("oversized body should not be retained")
	}
	if entries, _ := bc.bodyCache.size(); entries != 1 {
		t.Fatalf("oversized body put disturbed retained entry count: %d", entries)
	}
	// Meta cache stays completely untouched by body eviction.
	bc.putMetaLocked(r1, m)
	bc.putBodyLocked("e4", body)
	if _, ok := bc.getMetaLocked(r1); !ok {
		t.Fatal("body cache eviction disturbed meta cache")
	}
}
