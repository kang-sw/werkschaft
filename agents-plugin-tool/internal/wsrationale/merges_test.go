package wsrationale

import (
	"context"
	"strings"
	"testing"
)

func mergeBoolPtr(b bool) *bool { return &b }

// mergeCommitRecord builds one hand-authored commit record for merge-policy
// fixtures. stem is the record's sole thread stem; committerUnix stays zero,
// so distinct dates alone determine time order.
func mergeCommitRecord(i, parents int, stem, date, text string, paths []string) Record {
	return Record{
		Kind:        "commit",
		Hash:        fixtureHash(i),
		ParentCount: parents,
		Date:        date,
		Text:        text,
		Paths:       paths,
		Stems:       []string{stem},
	}
}

func containedHashes(records []Record) []string {
	out := make([]string, len(records))
	for i, rec := range records {
		out[i] = rec.Hash
	}
	return out
}

const mergeFixtureStem = "260101-feat-merge-fixture"

// TestMergePolicyDefaultExcludesWithPaths covers decision (6541): with paths
// set (even combined with query, since and kinds), merges are excluded by
// default, BM25 still uses the original corpus, all other candidate filters
// run before counting, and the hint counts distinct excluded hashes.
func TestMergePolicyDefaultExcludesWithPaths(t *testing.T) {
	paths := []string{"src/a.go"}
	records := []Record{
		mergeCommitRecord(0, 1, mergeFixtureStem, "2026-03-04", "alpha nonmerge rationale", paths),
		// Two bullets from one merge commit: counted once.
		mergeCommitRecord(1, 2, mergeFixtureStem, "2026-03-03", "alpha merge rationale one", paths),
		mergeCommitRecord(1, 2, mergeFixtureStem, "2026-03-03", "alpha merge rationale two", paths),
		// Excluded by the paths filter, so not counted.
		mergeCommitRecord(2, 2, mergeFixtureStem, "2026-03-02", "alpha merge other path", []string{"src/other.go"}),
		// Excluded by the query (score 0), so not counted.
		mergeCommitRecord(3, 2, mergeFixtureStem, "2026-03-01", "gamma unrelated merge", paths),
		{Kind: "ticket", Stem: mergeFixtureStem, Section: "Decisions", Date: "2026-03-05",
			Text: "alpha ticket rationale", Paths: paths, Stems: []string{mergeFixtureStem}},
	}
	res := testAssemble(records, Options{
		Query: "alpha",
		Paths: paths,
		Kinds: []string{"commit", "ticket"},
		Limit: 10,
	}, "2026-03-01", "")

	page := pageRecords(res)
	for _, rec := range page {
		if isMergeRecord(rec) {
			t.Fatalf("merge survived paths-default exclusion: %+v", rec)
		}
	}
	if len(page) != 2 {
		t.Fatalf("survivors = %v, want nonmerge + ticket", containedHashes(page))
	}
	if !containsOmit(res.Omitted, mergeExcludedNote(1)) {
		t.Fatalf("omitted = %v, want hint %q", res.Omitted, mergeExcludedNote(1))
	}

	// BM25 statistics use the original corpus (all records, merges included).
	stats, err := newBM25(context.Background(), records)
	if err != nil {
		t.Fatal(err)
	}
	want := stats.score(tokenize("alpha"), records[0])
	found := false
	for _, rec := range page {
		if rec.Hash == records[0].Hash {
			found = true
			if rec.Score != want {
				t.Fatalf("nonmerge score = %v, want original-corpus BM25 %v", rec.Score, want)
			}
		}
	}
	if !found {
		t.Fatal("nonmerge survivor missing from page")
	}
}

// TestMergePolicyExplicitOverridesAndModeDefaults covers the explicit *bool
// override in both directions and the non-paths default (include).
func TestMergePolicyExplicitOverridesAndModeDefaults(t *testing.T) {
	paths := []string{"src/a.go"}
	makeRecords := func() []Record {
		return []Record{
			mergeCommitRecord(0, 1, mergeFixtureStem, "2026-03-02", "alpha nonmerge rationale", paths),
			mergeCommitRecord(1, 2, mergeFixtureStem, "2026-03-03", "alpha merge rationale", paths),
		}
	}
	hasMerge := func(res Result) bool {
		for _, rec := range pageRecords(res) {
			if isMergeRecord(rec) {
				return true
			}
		}
		return false
	}

	// Paths mode, explicit true: merges included, no hint.
	res := testAssemble(makeRecords(), Options{Paths: paths, IncludeMerges: mergeBoolPtr(true)}, "", "")
	if !hasMerge(res) {
		t.Fatal("paths + include_merges:true excluded the merge")
	}
	if containsOmit(res.Omitted, mergeExcludedNote(1)) {
		t.Fatalf("omitted = %v, want no merge hint", res.Omitted)
	}

	// Query-only mode, omitted: merges included by default, no hint.
	res = testAssemble(makeRecords(), Options{Query: "alpha"}, "", "")
	if !hasMerge(res) {
		t.Fatal("query-only default excluded the merge")
	}
	if containsOmit(res.Omitted, mergeExcludedNote(1)) {
		t.Fatalf("omitted = %v, want no merge hint", res.Omitted)
	}

	// Query-only mode, explicit false: merges excluded with hint.
	res = testAssemble(makeRecords(), Options{Query: "alpha", IncludeMerges: mergeBoolPtr(false)}, "", "")
	if hasMerge(res) {
		t.Fatal("query-only + include_merges:false kept the merge")
	}
	if !containsOmit(res.Omitted, mergeExcludedNote(1)) {
		t.Fatalf("omitted = %v, want hint %q", res.Omitted, mergeExcludedNote(1))
	}
}

// TestMergeExclusionZeroSurvivorsAndNoHintWhenNoneExcluded ensures the hint
// still appears when every candidate was an excluded merge, and that no hint
// is emitted when nothing was excluded.
func TestMergeExclusionZeroSurvivorsAndNoHintWhenNoneExcluded(t *testing.T) {
	paths := []string{"src/a.go"}
	mergesOnly := []Record{
		mergeCommitRecord(1, 2, mergeFixtureStem, "2026-03-03", "alpha merge one", paths),
		mergeCommitRecord(1, 2, mergeFixtureStem, "2026-03-03", "alpha merge two", paths),
		mergeCommitRecord(2, 3, mergeFixtureStem, "2026-03-02", "alpha octopus merge", paths),
	}
	res := testAssemble(mergesOnly, Options{Paths: paths}, "", "")
	if len(res.Threads) != 0 {
		t.Fatalf("threads = %+v, want none", res.Threads)
	}
	if !containsOmit(res.Omitted, mergeExcludedNote(2)) {
		t.Fatalf("omitted = %v, want hint %q", res.Omitted, mergeExcludedNote(2))
	}
	if text := FormatText(res); !strings.Contains(text, mergeExcludedNote(2)) {
		t.Fatalf("zero-survivor text missing hint:\n%s", text)
	}
	if js := FormatJSON(res); !strings.Contains(js, mergeExcludedNote(2)) {
		t.Fatalf("zero-survivor JSON missing hint: %s", js)
	}

	nonMergeOnly := []Record{
		mergeCommitRecord(0, 1, mergeFixtureStem, "2026-03-03", "alpha regular", paths),
	}
	res = testAssemble(nonMergeOnly, Options{Paths: paths}, "", "")
	if len(res.Omitted) != 0 {
		t.Fatalf("omitted = %v, want none when no merges were excluded", res.Omitted)
	}
}

// TestMergeExclusionKeepsPageSlotsAndCursor ensures excluded merges do not
// occupy pageLen thread slots and do not shift the next_before cursor.
func TestMergeExclusionKeepsPageSlotsAndCursor(t *testing.T) {
	paths := []string{"src/a.go"}
	records := []Record{
		mergeCommitRecord(0, 2, "260101-feat-a", "2026-03-05", "alpha merge only thread", paths),
		mergeCommitRecord(1, 1, "260102-feat-b", "2026-03-04", "alpha thread b", paths),
		mergeCommitRecord(2, 1, "260103-feat-c", "2026-03-03", "alpha thread c", paths),
	}
	res := testAssemble(records, Options{Paths: paths, Order: "time", Limit: 1}, "", "")
	if len(res.Threads) != 1 || res.Threads[0].Stem != "260102-feat-b" {
		t.Fatalf("threads = %+v, want only thread b on the first page", res.Threads)
	}
	if !containsOmit(res.Omitted, "1 threads past limit") {
		t.Fatalf("omitted = %v, want only thread c past the limit", res.Omitted)
	}
	if !containsOmit(res.Omitted, mergeExcludedNote(1)) {
		t.Fatalf("omitted = %v, want merge hint", res.Omitted)
	}
	if want := cursorOf(records[1]); res.NextBefore != want {
		t.Fatalf("next_before = %q, want %q", res.NextBefore, want)
	}
}

// TestMergePresentationPartitionWithinThreadOnly covers decision (6542) at
// page assembly: merges demote within their thread only, cross-thread order
// follows the thread's best record as before, and global seq is unchanged.
func TestMergePresentationPartitionWithinThreadOnly(t *testing.T) {
	const stemB = "260102-feat-b"
	records := []Record{
		mergeCommitRecord(0, 2, mergeFixtureStem, "2026-03-06", "newest merge", nil),
		mergeCommitRecord(1, 1, mergeFixtureStem, "2026-03-05", "newer nonmerge", nil),
		mergeCommitRecord(2, 2, mergeFixtureStem, "2026-03-04", "older merge", nil),
		mergeCommitRecord(3, 0, mergeFixtureStem, "2026-03-03", "older nonmerge", nil),
		mergeCommitRecord(4, 1, stemB, "2026-03-02", "other thread", nil),
	}
	res := testAssemble(records, Options{Order: "time", IncludeMerges: mergeBoolPtr(true)}, "", "")
	if len(res.Threads) != 2 || res.Threads[0].Stem != mergeFixtureStem || res.Threads[1].Stem != stemB {
		t.Fatalf("thread order changed: %+v", res.Threads)
	}
	wantThread := []string{fixtureHash(1), fixtureHash(3), fixtureHash(0), fixtureHash(2)}
	if got := containedHashes(res.Threads[0].Records); strings.Join(got, ",") != strings.Join(wantThread, ",") {
		t.Fatalf("thread records = %v, want nonmerges then merges %v", got, wantThread)
	}
	// Global seq order (page/cursor order) is the original time order.
	wantSeq := []string{fixtureHash(0), fixtureHash(1), fixtureHash(2), fixtureHash(3), fixtureHash(4)}
	if got := containedHashes(pageRecords(res)); strings.Join(got, ",") != strings.Join(wantSeq, ",") {
		t.Fatalf("seq order = %v, want %v", got, wantSeq)
	}
}

// TestShownRecordsMergePriorityBeforeQuoteSelection covers the relevance
// re-sort in shownRecords: merge priority must apply before the compact
// quote cap selects records, and again after the display time sort.
func TestShownRecordsMergePriorityBeforeQuoteSelection(t *testing.T) {
	scored := func(i, parents int, date string, score float64) Record {
		rec := mergeCommitRecord(i, parents, mergeFixtureStem, date, "record", nil)
		rec.Score = score
		return rec
	}

	// Relevance: three high-scored merges must not starve the two
	// non-merges out of the 3-quote cap.
	relevanceRes := Result{order: "relevance", Threads: []Thread{{Stem: mergeFixtureStem, Records: []Record{
		scored(0, 2, "2026-03-05", 10),
		scored(1, 2, "2026-03-04", 9),
		scored(2, 2, "2026-03-03", 8),
		scored(3, 1, "2026-03-02", 2),
		scored(4, 1, "2026-03-01", 1),
	}}}}
	v := newView(relevanceRes)
	shown, total := v.shownRecords(relevanceRes.Threads[0])
	if total != 5 || len(shown) != 3 {
		t.Fatalf("shown=%d total=%d, want 3 of 5", len(shown), total)
	}
	want := []string{fixtureHash(3), fixtureHash(4), fixtureHash(0)}
	if got := containedHashes(shown); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("relevance shown = %v, want %v", got, want)
	}
	// shownRecords works on copies: the source thread keeps its order.
	if got := relevanceRes.Threads[0].Records[0].Hash; got != fixtureHash(0) {
		t.Fatalf("source thread mutated by shownRecords: first hash %v", got)
	}

	// Time order with a hand-built, unpartitioned thread: the cap still
	// prefers non-merges over the newer merge.
	timeRes := Result{order: "time", Threads: []Thread{{Stem: mergeFixtureStem, Records: []Record{
		scored(0, 2, "2026-03-05", 0),
		scored(1, 1, "2026-03-04", 0),
		scored(2, 2, "2026-03-03", 0),
		scored(3, 1, "2026-03-02", 0),
	}}}}
	v = newView(timeRes)
	shown, total = v.shownRecords(timeRes.Threads[0])
	if total != 4 || len(shown) != 3 {
		t.Fatalf("shown=%d total=%d, want 3 of 4", len(shown), total)
	}
	want = []string{fixtureHash(1), fixtureHash(3), fixtureHash(0)}
	if got := containedHashes(shown); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("time shown = %v, want %v", got, want)
	}
}

// TestBytePrefixRegroupPartitionsMerges ensures a byte-bounded retained
// prefix is regrouped with the same presentation partition, seq intact.
func TestBytePrefixRegroupPartitionsMerges(t *testing.T) {
	mk := func(i, parents, seq int, date string) Record {
		rec := mergeCommitRecord(i, parents, mergeFixtureStem, date, "record", nil)
		rec.seq = seq
		return rec
	}
	res := Result{order: "time", Threads: []Thread{{Stem: mergeFixtureStem, Records: []Record{
		mk(0, 2, 0, "2026-03-05"),
		mk(1, 1, 1, "2026-03-04"),
		mk(2, 2, 2, "2026-03-03"),
		mk(3, 1, 3, "2026-03-02"),
	}}}}
	b := newUnitBounder(res)
	prefix := b.build(3)
	if len(prefix.Threads) != 1 {
		t.Fatalf("prefix threads = %d, want 1", len(prefix.Threads))
	}
	got := prefix.Threads[0].Records
	wantHashes := []string{fixtureHash(1), fixtureHash(0), fixtureHash(2)}
	wantSeqs := []int{1, 0, 2}
	if strings.Join(containedHashes(got), ",") != strings.Join(wantHashes, ",") {
		t.Fatalf("prefix hashes = %v, want %v", containedHashes(got), wantHashes)
	}
	for i, rec := range got {
		if rec.seq != wantSeqs[i] {
			t.Fatalf("prefix seq[%d] = %d, want %d (seq must survive regrouping)", i, rec.seq, wantSeqs[i])
		}
	}
}

// TestFloorSummaryPreservesMergeHint ensures the minimal-budget floor keeps
// the past-limit count and the merge-exclusion hint while still dropping
// other notes, and that the hint survives inside the compact byte ceiling.
func TestFloorSummaryPreservesMergeHint(t *testing.T) {
	mk := func(i, seq int, date string) Record {
		rec := mergeCommitRecord(i, 1, mergeFixtureStem, date, "record", nil)
		rec.seq = seq
		return rec
	}
	res := Result{order: "time", Threads: []Thread{{Stem: mergeFixtureStem, Records: []Record{
		mk(0, 0, "2026-03-05"),
		mk(1, 1, "2026-03-04"),
	}}}, Omitted: []string{"2 threads past limit", mergeExcludedNote(3), "some other dropped note"}}
	b := newUnitBounder(res)
	out := b.floorSummary(0, noteTextClipped)
	if !containsOmit(out.Omitted, mergeExcludedNote(3)) {
		t.Fatalf("floor omitted = %v, want merge hint preserved", out.Omitted)
	}
	if !containsOmit(out.Omitted, "2 threads past limit") {
		t.Fatalf("floor omitted = %v, want past-limit count preserved", out.Omitted)
	}
	if containsOmit(out.Omitted, "some other dropped note") {
		t.Fatalf("floor omitted = %v, want unrelated notes still dropped", out.Omitted)
	}
	if text := FormatText(out); !strings.Contains(text, mergeExcludedNote(3)) {
		t.Fatalf("floor text missing merge hint:\n%s", text)
	}

	// Oversized first group at the compact ceiling: the clipped floor must
	// fit within 4096 bytes and still carry the hint.
	big := Result{Threads: []Thread{{Stem: mergeFixtureStem, Records: []Record{
		mergeCommitRecord(0, 1, mergeFixtureStem, "2026-03-05", strings.Repeat("x", 10000), nil),
	}}}, Omitted: []string{mergeExcludedNote(1)}}
	text := FormatTextBounded(big, CompactByteCeiling)
	if len(text) > CompactByteCeiling {
		t.Fatalf("bounded text = %d bytes, want <= %d", len(text), CompactByteCeiling)
	}
	if !strings.Contains(text, mergeExcludedNote(1)) {
		t.Fatalf("bounded text missing merge hint:\n%.200s", text)
	}
}
