package wsrationale

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestMergeBytePrefixRegroupInterleavedThreads pins decision (6542) under a
// byte-bounded prefix with interleaved threads: the retained set is exactly
// the active-order (seq) prefix, each retained thread is re-partitioned
// non-merge-first, seq values survive regrouping, the dropped thread is
// accounted, and next_before is the cursor of the last retained record.
func TestMergeBytePrefixRegroupInterleavedThreads(t *testing.T) {
	const stemA, stemB, stemC = "260101-feat-a", "260102-feat-b", "260103-feat-c"
	mk := func(i, parents, seq int, stem string) Record {
		rec := mergeCommitRecord(i, parents, stem, fmt.Sprintf("2026-03-%02d", 20-i), fmt.Sprintf("record %d", i), nil)
		rec.seq = seq
		return rec
	}
	// Active (seq) order interleaves the threads: A-merge, B, A, B-merge,
	// A-merge, B, A, C-merge.
	recA0, recA2 := mk(0, 2, 0, stemA), mk(2, 1, 2, stemA)
	recA4, recA6 := mk(4, 2, 4, stemA), mk(6, 1, 6, stemA)
	recB1, recB3, recB5 := mk(1, 1, 1, stemB), mk(3, 2, 3, stemB), mk(5, 1, 5, stemB)
	recC7 := mk(7, 2, 7, stemC)
	res := Result{order: "time", Threads: []Thread{
		{Stem: stemA, Records: []Record{recA0, recA2, recA4, recA6}},
		{Stem: stemB, Records: []Record{recB1, recB3, recB5}},
		{Stem: stemC, Records: []Record{recC7}},
	}}

	prefix := newUnitBounder(res).build(5) // retain seq 0..4
	if len(prefix.Threads) != 2 || prefix.Threads[0].Stem != stemA || prefix.Threads[1].Stem != stemB {
		t.Fatalf("prefix threads = %+v, want [A B] in original order", prefix.Threads)
	}
	wantA := []string{fixtureHash(2), fixtureHash(0), fixtureHash(4)}
	if got := containedHashes(prefix.Threads[0].Records); strings.Join(got, ",") != strings.Join(wantA, ",") {
		t.Fatalf("prefix A hashes = %v, want non-merges first %v", got, wantA)
	}
	wantB := []string{fixtureHash(1), fixtureHash(3)}
	if got := containedHashes(prefix.Threads[1].Records); strings.Join(got, ",") != strings.Join(wantB, ",") {
		t.Fatalf("prefix B hashes = %v, want %v", got, wantB)
	}
	var seqs []int
	for _, th := range prefix.Threads {
		for _, rec := range th.Records {
			seqs = append(seqs, rec.seq)
		}
	}
	sort.Ints(seqs)
	if !slices.Equal(seqs, []int{0, 1, 2, 3, 4}) {
		t.Fatalf("retained seqs = %v, want the contiguous prefix 0..4", seqs)
	}
	if want := cursorOf(recA4); prefix.NextBefore != want {
		t.Fatalf("next_before = %q, want cursor of last retained record %q", prefix.NextBefore, want)
	}
	if !containsOmit(prefix.Omitted, "1 threads omitted by byte budget") ||
		!containsOmit(prefix.Omitted, "2 threads partially trimmed by byte budget") {
		t.Fatalf("prefix omitted = %v, want C omitted and A+B partial", prefix.Omitted)
	}
	// Regrouping works on copies: the source thread order is untouched.
	if got := containedHashes(res.Threads[0].Records); got[0] != fixtureHash(0) {
		t.Fatalf("source thread mutated by build: %v", got)
	}
}

// TestMergeShownRecordsInterleavedQuoteCap extends the single-thread quote
// cap coverage to interleaved threads: in compact mode each thread's cap is
// spent on its non-merges first, independently per thread; full detail
// renders every record, partitioned per thread.
func TestMergeShownRecordsInterleavedQuoteCap(t *testing.T) {
	const stemA, stemB = "260101-feat-a", "260102-feat-b"
	mk := func(i, parents int, stem string) Record {
		return mergeCommitRecord(i, parents, stem, fmt.Sprintf("2026-03-%02d", 20-i), "record", nil)
	}
	threads := []Thread{
		{Stem: stemA, Records: []Record{mk(0, 2, stemA), mk(1, 2, stemA), mk(2, 1, stemA), mk(3, 2, stemA), mk(4, 1, stemA)}},
		{Stem: stemB, Records: []Record{mk(10, 2, stemB), mk(11, 1, stemB), mk(12, 1, stemB), mk(13, 2, stemB)}},
	}

	compact := Result{order: "time", Threads: threads}
	v := newView(compact)
	wantCompact := [][]string{
		{fixtureHash(2), fixtureHash(4), fixtureHash(0)},    // A: both non-merges, then newest merge
		{fixtureHash(11), fixtureHash(12), fixtureHash(10)}, // B: both non-merges, then newest merge
	}
	for ti, th := range compact.Threads {
		shown, total := v.shownRecords(th)
		if total != len(th.Records) || len(shown) != maxQuotesPerThread {
			t.Fatalf("thread %d shown=%d total=%d, want cap %d of %d", ti, len(shown), total, maxQuotesPerThread, len(th.Records))
		}
		if got := containedHashes(shown); strings.Join(got, ",") != strings.Join(wantCompact[ti], ",") {
			t.Fatalf("thread %d compact shown = %v, want %v", ti, got, wantCompact[ti])
		}
	}

	full := Result{order: "time", detail: DetailFull, Threads: threads}
	vf := newView(full)
	wantFull := [][]string{
		{fixtureHash(2), fixtureHash(4), fixtureHash(0), fixtureHash(1), fixtureHash(3)},
		{fixtureHash(11), fixtureHash(12), fixtureHash(10), fixtureHash(13)},
	}
	for ti, th := range full.Threads {
		shown, total := vf.shownRecords(th)
		if total != len(th.Records) || len(shown) != total {
			t.Fatalf("full thread %d shown=%d total=%d, want all records", ti, len(shown), total)
		}
		if got := containedHashes(shown); strings.Join(got, ",") != strings.Join(wantFull[ti], ",") {
			t.Fatalf("full thread %d shown = %v, want %v", ti, got, wantFull[ti])
		}
	}
}

// TestMergeInterleavedBoundedWalkCompactAndFull walks byte-bounded pages
// (compact and full detail) over interleaved threads with merges included.
// boundedWalk asserts the (4167)/(4169)/(5701) contract per page: emitted
// records stay inside the retained active-order prefix, each cursor resumes
// at the first cut record, and across the walk every record is visited
// exactly once — zero skips, zero duplicates, monotonic cursors. The
// truncatedPages assertion proves the budget actually forced byte cuts.
func TestMergeInterleavedBoundedWalkCompactAndFull(t *testing.T) {
	stems := []string{"260101-feat-a", "260102-feat-b", "260103-feat-c"}
	var records []Record
	for i := 0; i < 14; i++ {
		parents := 1
		if i%3 == 0 {
			parents = 2
		}
		text := fmt.Sprintf("walk %02d %s mergefixturecommon", i, strings.Repeat("x", 110))
		records = append(records, mergeCommitRecord(i, parents, stems[i%len(stems)],
			fmt.Sprintf("2026-03-%02d", 20-i), text, []string{"src/a.go"}))
	}
	// Threads A and C carry 5 records each (over the compact quote cap) and
	// B carries 4; merges (every third active record) are interleaved into
	// each thread's presentation order.

	t.Run("compact", func(t *testing.T) {
		pages := boundedWalk(t, records, Options{
			Order: "time", Limit: 12, IncludeMerges: mergeBoolPtr(true),
		}, 1024)
		if pages == 0 {
			t.Fatal("1024-byte compact budget never cut a page; fixture too small to exercise the walk")
		}
	})
	t.Run("full", func(t *testing.T) {
		pages := boundedWalk(t, records, Options{
			Order: "time", Limit: 12, IncludeMerges: mergeBoolPtr(true), Detail: DetailFull,
		}, 1024)
		if pages == 0 {
			t.Fatal("1024-byte full budget never cut a page; fixture too small to exercise the walk")
		}
	})
}
