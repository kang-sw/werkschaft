package wsrationale

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCursorMixedVersions(t *testing.T) {
	for _, rec := range []Record{
		{Kind: "commit", Date: "2026-02-01", Hash: "123456", committerUnix: 1769904000},
		{Kind: "ticket", Date: "2026-02-01", Stem: "260201-feat-a", Section: "Result|one|two"},
		{Kind: "ticket", Stem: "260199-feat-b", Section: "Decisions|1|2"},
	} {
		// Old writer to current reader. A numeric pointer alone is still a pointer.
		legacy := rec.Date + "|" + rec.Pointer()
		c, err := parseBefore(legacy)
		if err != nil || !c.set || !c.composite || c.timestamped || c.date != rec.Date || c.pointer != rec.Pointer() {
			t.Fatalf("legacy cursor %q parsed as %+v, err=%v", legacy, c, err)
		}

		current := cursorOf(rec)
		c, err = parseBefore(current)
		if err != nil || !c.timestamped || c.date != rec.Date || c.unix != rec.committerUnix || c.pointer != rec.Pointer() || c.keeps(rec) {
			t.Fatalf("current cursor %q parsed as %+v, err=%v", current, c, err)
		}

		// Model the old reader's first-pipe split and date validation. Its
		// same-day predicate compares the entire suffix as pointer text.
		date, pointer, ok := strings.Cut(current, "|")
		if !ok || date != rec.Date || pointer == "" {
			t.Fatalf("old reader rejected %q", current)
		}
		if date != "" {
			if _, err := time.Parse("2006-01-02", date); err != nil {
				t.Fatal(err)
			}
		}
		want := strconv.FormatInt(rec.committerUnix, 10) + "|" + rec.Pointer()
		if pointer != want {
			t.Fatalf("old reader saw %q, want %q", pointer, want)
		}
	}
}

func TestBeforeCursorPredicatesBothOrders(t *testing.T) {
	const day = "2026-02-02"
	commit := func(hash, date string, ts int64, score float64) Record {
		return Record{Kind: "commit", Hash: hash, Date: date, committerUnix: ts, Score: score, Stems: []string{"260202-feat-" + hash}}
	}
	records := []Record{
		commit("f", "2026-02-03", 1, 9),
		commit("a", day, 10, 8),
		commit("b", day, 20, 7),
		commit("c", day, 20, 3),
		commit("d", day, 30, 2),
		commit("e", "2026-02-01", 40, 4),
		commit("g", "", 0, 5),
	}
	// The legacy pointer excludes a despite its older timestamp and keeps
	// d despite its newer timestamp. A timestamp cursor reverses both.
	for _, tc := range []struct {
		before, byTime, byRelevance string
	}{
		{day, "eg", "ge"},
		{day + "|b", "dceg", "gecd"},
		{day + "|20|b", "caeg", "agec"},
	} {
		for _, order := range []string{"time", "relevance"} {
			want := tc.byTime
			if order == "relevance" {
				want = tc.byRelevance
			}
			for _, limit := range []int{1, maxLimit} {
				res := testAssemble(records, Options{Before: tc.before, Order: order, Limit: limit}, "", "")
				var got string
				for _, r := range pageRecords(res) {
					got += r.Hash
				}
				if got != want[:min(limit, len(want))] {
					t.Errorf("%s before %q limit %d: got %q, want prefix of %q", order, tc.before, limit, got, want)
				}
			}
		}
	}
}

func TestTimestampThreadOrder(t *testing.T) {
	const day, alpha, beta = "2026-01-01", "260101-feat-alpha", "260101-feat-beta"
	records := []Record{
		{Kind: "ticket", Stem: alpha, Section: "Decisions", Date: day},
		{Kind: "commit", Hash: "a", Date: day, committerUnix: 10, Stems: []string{alpha}, Score: 2},
		{Kind: "commit", Hash: "b", Date: day, committerUnix: 20, Stems: []string{beta}, Score: 2},
		{Kind: "commit", Hash: "d", Date: day, committerUnix: 30, Stems: []string{alpha}, Score: 1},
		{Kind: "commit", Hash: "c", Date: day, committerUnix: 30, Stems: []string{alpha}, Score: 1},
	}
	// Time uses alpha's newest commit. Under relevance, beta wins the
	// score tie with alpha's older commit. Both display alpha in time order.
	for _, order := range []string{"time", "relevance"} {
		res := testAssemble(records, Options{Order: order}, "", "")
		want := []string{alpha, beta}
		if order == "relevance" {
			want = []string{beta, alpha}
		}
		if len(res.Threads) != 2 || res.Threads[0].Stem != want[0] || res.Threads[1].Stem != want[1] {
			t.Fatalf("%s: want thread order %v, got %+v", order, want, res.Threads)
		}
		th, _ := threadByStem(res, alpha)
		var got []string
		for _, r := range th.Records {
			got = append(got, r.Pointer())
		}
		if !reflect.DeepEqual(got, []string{"c", "d", "a", alpha + "#Decisions"}) {
			t.Errorf("%s: unexpected order within alpha: %v", order, got)
		}
	}
}

func TestUndatedCommitTimestamp(t *testing.T) {
	for _, date := range []string{"", "2026-13-01"} {
		records := commitRecords(rawCommit{hash: "abc", date: date, committerUnix: 1767225600, body: "## AI Context\n- undated\n"})
		if len(records) != 1 || records[0].Date != "" || records[0].committerUnix != 0 || cursorOf(records[0]) != "|0|abc" {
			t.Errorf("author date %q: expected undated commit with zero timestamp, got %+v", date, records)
		}
	}
}
