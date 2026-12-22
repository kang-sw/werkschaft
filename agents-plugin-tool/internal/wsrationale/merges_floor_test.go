package wsrationale

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestMergeHintGenuineBudgetFloorsTextAndJSON forces the real byte-budget
// floor paths (not floorSummary in isolation, and not ordinary compact
// 200-rune quote clipping): an oversized unrelated omitted note inflates
// every prefix and every clipFirst base beyond the 4096-byte ceiling, so
// only the floor — which drops unrelated notes but preserves the past-limit
// count and the merge-exclusion hint — can fit. Text must degrade to the
// next_before + omitted shell with no thread lines; JSON must degrade to
// the single-record floor with the first record's pointer and cursor.
// Tiny budgets keep their deliberate shells: "omitted:\n"/"" for text and
// "null"/"0"/"" for JSON.
func TestMergeHintGenuineBudgetFloorsTextAndJSON(t *testing.T) {
	hugeNote := strings.Repeat("u", 8192)
	mk := func(i, parents, seq int, date, text string) Record {
		rec := mergeCommitRecord(i, parents, "260105-feat-a", date, text, nil)
		rec.seq = seq
		return rec
	}
	first := mk(0, 2, 0, "2026-03-05", "merge first decision")
	second := mk(1, 1, 1, "2026-03-04", "regular second decision")
	second.Stem = "260106-feat-b"
	second.Stems = []string{"260106-feat-b"}
	res := Result{
		order:          "time",
		ScannedCommits: 42,
		Threads: []Thread{
			{Stem: "260105-feat-a", Records: []Record{first}},
			{Stem: "260106-feat-b", Records: []Record{second}},
		},
		Omitted: []string{"2 threads past limit", mergeExcludedNote(3), hugeNote},
	}
	cursor := cursorOf(first)

	// --- Text floor at the compact ceiling ---
	text := FormatTextBounded(res, CompactByteCeiling)
	wantText := "next_before: " + cursor + "\n" +
		"omitted: scanned 42 commits; 2 threads past limit; " + mergeExcludedNote(3) +
		"; 2 threads omitted by byte budget; " + noteTextClipped + "\n"
	if text != wantText {
		t.Fatalf("text floor = %q\nwant %q", text, wantText)
	}
	if len(text) > CompactByteCeiling || strings.Contains(text, "thread:") || strings.Contains(text, hugeNote) {
		t.Fatalf("text floor leaked a thread or the unrelated note (%d bytes):\n%s", len(text), text)
	}

	// --- JSON floor at the compact ceiling ---
	data := FormatJSONBounded(res, CompactByteCeiling)
	if len(data) > CompactByteCeiling {
		t.Fatalf("JSON floor = %d bytes, want <= %d", len(data), CompactByteCeiling)
	}
	var got jsonResult
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("JSON floor invalid: %v\n%s", err, data)
	}
	wantOmitted := []string{"2 threads past limit", mergeExcludedNote(3), "1 threads omitted by byte budget", noteFloor}
	if !got.Truncated || got.ScannedCommits != 42 || !slices.Equal(got.Omitted, wantOmitted) {
		t.Fatalf("JSON floor accounting = truncated=%v scanned=%d omitted=%v, want %v", got.Truncated, got.ScannedCommits, got.Omitted, wantOmitted)
	}
	if got.NextBefore != cursor {
		t.Fatalf("JSON floor next_before = %q, want first-record cursor %q", got.NextBefore, cursor)
	}
	if len(got.Threads) != 1 || len(got.Threads[0].Records) != 1 ||
		got.Threads[0].Records[0].Pointer != first.Pointer() || got.Threads[0].Records[0].Text != "" {
		t.Fatalf("JSON floor thread = %+v, want only the first record reduced to its pointer", got.Threads)
	}
	// The floor cursor resumes exactly at the second record: no skip, no dup.
	next := testAssemble([]Record{first, second},
		Options{Before: got.NextBefore, Order: "time", IncludeMerges: mergeBoolPtr(true)}, "", "")
	if page := pageRecords(next); len(page) != 1 || page[0].Hash != second.Hash {
		t.Fatalf("floor continuation = %v, want only the second record", containedHashes(page))
	}

	// --- Deliberate tiny-budget shells are preserved ---
	if got := FormatTextBounded(res, len("omitted:\n")); got != "omitted:\n" {
		t.Fatalf("text budget 9 = %q, want the omitted shell", got)
	}
	if got := FormatTextBounded(res, len("omitted:\n")-1); got != "" {
		t.Fatalf("text budget 8 = %q, want empty", got)
	}
	for _, tc := range []struct {
		budget int
		want   string
	}{{4, "null"}, {3, "0"}, {1, "0"}, {0, ""}} {
		if got := FormatJSONBounded(res, tc.budget); got != tc.want {
			t.Fatalf("JSON budget %d = %q, want %q", tc.budget, got, tc.want)
		}
	}

	// Bounding must not mutate the caller's Result.
	if len(res.Omitted) != 3 || res.Omitted[2] != hugeNote ||
		res.Threads[0].Records[0].Text != "merge first decision" {
		t.Fatal("budget bounding mutated the input Result")
	}
}
