package wsrationale

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestThreadLimitDefaultAndMaximum(t *testing.T) {
	// Two distinct pointers per stem make a record cap observable even
	// when it would happen to finish a whole pointer group.
	var records []Record
	for i := range 150 {
		stem := fmt.Sprintf("260101-feat-t%d", i)
		for j := range 2 {
			records = append(records, Record{Kind: "commit", Hash: fixtureHash(2*i + j), Stems: []string{stem}})
		}
	}
	for _, order := range []string{"time", "relevance"} {
		for _, tc := range []struct{ limit, want int }{{0, 12}, {500, 100}} {
			t.Run(fmt.Sprintf("%s/%d", order, tc.limit), func(t *testing.T) {
				for _, detail := range []string{DetailCompact, DetailFull} {
					got := testAssemble(records, Options{Order: order, Detail: detail, Limit: tc.limit}, "", "")
					wantNote := fmt.Sprintf("%d threads past limit", 150-tc.want)
					cursor := ""
					if order == "time" {
						cursor = "|0|" + fixtureHash(2*tc.want-1)
					}
					if len(got.Threads) != tc.want || totalRecords(got) != 2*tc.want || !got.Truncated ||
						!slices.Equal(got.Omitted, []string{wantNote}) || got.NextBefore != cursor {
						t.Fatalf("%s: threads=%d records=%d truncated=%t omitted=%v cursor=%q",
							detail, len(got.Threads), totalRecords(got), got.Truncated, got.Omitted, got.NextBefore)
					}
				}
			})
		}
	}
}

// Both orders rank A1/B1/A2/B2/C1/C2/D1. Pointers run backwards, and
// relevance must override the time order even within the same day.
func interleavedRecords(order string) []Record {
	var records []Record
	for i, stem := range []string{"a", "b", "a", "b", "c", "c", "d"} {
		ts := int64(1767225607 - i)
		if order == "relevance" {
			ts = int64(1767225601 + i)
		}
		records = append(records, Record{
			Kind: "commit", Hash: fmt.Sprintf("h%d", 7-i), Date: "2026-01-01", committerUnix: ts,
			Score: float64(7 - i), Stems: []string{"260101-feat-" + stem}, Text: stem,
		})
	}
	slices.Reverse(records)
	return records
}

func TestInterleavedThreadLimit(t *testing.T) {
	for _, order := range []string{"time", "relevance"} {
		t.Run(order, func(t *testing.T) {
			records := interleavedRecords(order)
			opts := Options{Order: order, Limit: 1}
			// A and B recur after a different key. C repeats in the omitted
			// tail, and its two records must count as a single thread there.
			for i, tc := range []struct {
				hashes  string
				omitted int
				cursor  string
			}{
				{"h7", 3, "2026-01-01|1767225607|h7"},
				{"h6", 3, "2026-01-01|1767225606|h6"},
				{"h5", 3, "2026-01-01|1767225605|h5"},
				{"h4", 2, "2026-01-01|1767225604|h4"},
				{"h3h2", 1, "2026-01-01|1767225602|h2"},
				{"h1", 0, ""},
			} {
				got := testAssemble(records, opts, "", "")
				var hashes string
				for _, r := range pageRecords(got) {
					hashes += r.Hash
				}
				var notes []string
				if tc.omitted > 0 {
					notes = []string{fmt.Sprintf("%d threads past limit", tc.omitted)}
				}
				cursor := tc.cursor
				if order == "relevance" {
					cursor = ""
				}
				if len(got.Threads) != 1 || hashes != tc.hashes || got.Truncated != (tc.omitted > 0) ||
					!slices.Equal(got.Omitted, notes) || got.NextBefore != cursor {
					t.Fatalf("page %d: %+v", i, got)
				}
				if order == "relevance" {
					break // only time pages emit a continuation
				}
				opts.Before = got.NextBefore
			}
		})
	}
}

func TestInterleavedThreadByteBudget(t *testing.T) {
	const budget = 760
	for _, order := range []string{"time", "relevance"} {
		for _, tc := range []struct {
			cut, cursor, rest string
			partial           int
		}{
			{"h5", "2026-01-01|1767225606|h6", "h5h4h3h2h1", 2},
			// A2 is the last retained record, even though B1 displays last.
			{"h4", "2026-01-01|1767225605|h5", "h4h3h2h1", 1},
		} {
			t.Run(order+"/"+tc.cut, func(t *testing.T) {
				records := interleavedRecords(order)
				for i := range records {
					if records[i].Hash == tc.cut {
						// A single compact quote must overflow both encodings.
						records[i].Text = strings.Repeat("🌐", 200)
					}
				}
				opts := Options{Order: order, Limit: 3}
				res := testAssemble(records, opts, "", "")
				wantNotes := []string{
					"1 threads past limit", "1 threads omitted by byte budget",
					fmt.Sprintf("%d threads partially trimmed by byte budget", tc.partial),
				}
				cursor := tc.cursor
				wantPointers := []string{"h7", "h6"}
				if tc.cut == "h4" {
					wantPointers = []string{"h7", "h5", "h6"}
				}
				if order == "relevance" {
					cursor = ""
					if tc.cut == "h4" {
						wantPointers = []string{"h5", "h7", "h6"}
					}
				}
				text := FormatTextBounded(res, budget)
				footer := "omitted: scanned 0 commits; " + strings.Join(wantNotes, "; ") + "\n"
				if cursor != "" {
					footer = "next_before: " + cursor + "\n" + footer
				}
				if len(text) > budget || !strings.HasSuffix(text, footer) || strings.Contains(text, "next_before:") != (cursor != "") {
					t.Fatalf("text summary: %s", text)
				}
				var textPointers []string
				for _, line := range strings.Split(text, "\n") {
					if strings.HasPrefix(line, "  2026-01-01 ") {
						textPointers = append(textPointers, strings.Fields(line)[1])
					}
				}
				data := FormatJSONBounded(res, budget)
				var got jsonResult
				if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated || got.NextBefore != cursor ||
					!slices.Equal(got.Omitted, wantNotes) || len(got.Threads) != 2 {
					t.Fatalf("JSON summary: %s", data)
				}
				var pointers []string
				for _, th := range got.Threads {
					for _, r := range th.Records {
						pointers = append(pointers, r.Pointer)
					}
				}
				if !slices.Equal(textPointers, wantPointers) || !slices.Equal(pointers, wantPointers) {
					t.Fatalf("text=%v JSON=%v want %v", textPointers, pointers, wantPointers)
				}
				if order == "time" {
					next := testAssemble(records, Options{Before: got.NextBefore}, "", "")
					var rest string
					for _, r := range pageRecords(next) {
						rest += r.Hash
					}
					if rest != tc.rest || next.Truncated {
						t.Fatalf("after %q: got %s, want %s", got.NextBefore, rest, tc.rest)
					}
				}
			})
		}
	}
}
