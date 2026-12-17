package wsrationale

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestJSONLargePathRecords(t *testing.T) {
	var paths []string
	for i := 0; i < 708; i++ {
		paths = append(paths, fmt.Sprintf("internal/long-directory-name/component-%04d/implementation.go", i))
	}
	res := Result{}
	for i := 0; i < 30; i++ {
		res.Threads = append(res.Threads, Thread{Stem: fmt.Sprint(i), Records: []Record{{Kind: "commit", Hash: fmt.Sprintf("abcdef%02d", i), Paths: paths, Text: "decision"}}})
	}
	// Compact: no per-record paths; each thread carries a capped sample plus
	// total_paths, so 30 high-fanout threads fit the 32 KiB budget whole.
	for _, budget := range []int{32767, 1024, 512} {
		data := FormatJSONBounded(res, budget)
		var got jsonResult
		if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) == 0 || got.Truncated != (budget < 32767) {
			t.Fatalf("compact budget %d: %s", budget, data)
		}
		for _, th := range got.Threads {
			if len(th.Paths) > maxThreadPaths || (len(th.Paths) > 0 && th.TotalPaths != 708) {
				t.Fatalf("compact budget %d thread paths: %+v", budget, th)
			}
			for _, rec := range th.Records {
				if rec.Paths != nil || rec.Stems != nil {
					t.Fatalf("compact budget %d emitted record paths/stems: %s", budget, data)
				}
			}
		}
	}
	// Full: per-record paths are restored; one 708-path record outweighs every
	// budget, so the first unit is emitted with its fields clipped.
	res.detail = DetailFull
	for _, budget := range []int{32767, 1024, 512} {
		data := FormatJSONBounded(res, budget)
		var got jsonResult
		if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) != 1 || !got.Truncated || !strings.Contains(strings.Join(got.Omitted, ";"), "paths/stems clipped") {
			t.Fatalf("full budget %d: %s", budget, data)
		}
	}
	if len(res.Threads[0].Records[0].Paths) != 708 {
		t.Fatal("input mutated")
	}
}

func TestJSONCombinedPayloadFloor(t *testing.T) {
	huge := strings.Repeat("界\"", 10000)
	res := Result{Threads: []Thread{{Records: []Record{{Kind: "commit", Hash: "top", Paths: []string{huge}, Stems: []string{huge}, Text: huge}}}}}
	for budget := 0; budget <= 2048; budget++ {
		data := FormatJSONBounded(res, budget)
		if len(data) > budget || (budget > 0 && !json.Valid([]byte(data))) {
			t.Fatalf("budget %d: %q", budget, data)
		}
		if budget >= 512 {
			var got jsonResult
			if json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) == 0 || len(got.Threads[0].Records) == 0 {
				t.Fatalf("floor %d: %s", budget, data)
			}
		}
		if len(FormatTextBounded(res, budget)) > budget {
			t.Fatalf("text budget %d", budget)
		}
	}
}

func TestJSONMetadataFloorPreservesIdentityAndCounts(t *testing.T) {
	for _, tc := range []struct{ kind, hash, stem, section, pointer string }{
		{"commit", "abcdef", "", "", "abcdef"},
		{"ticket", "", "260701-feat-floor", "Decisions", "260701-feat-floor#Decisions"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			huge := strings.Repeat("x", 10000)
			res := Result{ScannedCommits: 100, Omitted: []string{huge}, Threads: []Thread{
				{Stem: tc.stem, Title: huge, Records: []Record{
					{Kind: tc.kind, Hash: tc.hash, Stem: tc.stem, Section: tc.section, Subject: huge, Date: huge, Text: "decision"},
					{Kind: "commit", Hash: "second", Text: "another decision"},
				}},
				{Stem: "260102-feat-other", Records: []Record{{Kind: "commit", Hash: "third"}}},
			}}
			data := FormatJSONBounded(res, 512)
			var got jsonResult
			if len(data) > 512 || json.Unmarshal([]byte(data), &got) != nil {
				t.Fatalf("invalid budget: %s", data)
			}
			if !got.Truncated || got.ScannedCommits != 100 || len(got.Threads) != 1 || len(got.Threads[0].Records) != 1 {
				t.Fatalf("floor: %s", data)
			}
			if got.Threads[0].Records[0].Pointer != tc.pointer || got.NextBefore != "" {
				t.Fatalf("pointer: %s", data)
			}
			// The oversized date makes the cursor too large even after
			// dropping the thread label. The pointer and counts still fit.
			if !slices.Equal(got.Omitted, []string{"1 threads omitted by byte budget", "1 threads partially trimmed by byte budget", noteFloor}) {
				t.Fatalf("accounting: %s", data)
			}
			if res.Threads[0].Records[0].Subject != huge || res.Omitted[0] != huge {
				t.Fatal("input mutated")
			}
		})
	}
}

func TestOversizedGroupFloorContinuation(t *testing.T) {
	records := commitRecords(rawCommit{hash: "latest", date: "2026-01-02", committerUnix: 1767312000, subject: strings.Repeat("x", 5<<10), body: "## AI Context\n- first\n- second\n"})
	records = append(records, Record{Kind: "commit", Hash: "older", Date: "2026-01-01", Text: "older", Stems: []string{"260101-feat-older"}})
	for _, tc := range []struct {
		name         string
		count, limit int
		cursor       string
		extraNote    string
	}{
		{"terminal", 2, 1, "", ""},
		{"byteCut", 3, 3, "2026-01-02|1767312000|latest", "1 threads omitted by byte budget"},
		{"limitCut", 3, 1, "2026-01-02|1767312000|latest", "1 threads past limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := testAssemble(records[:tc.count], Options{Limit: tc.limit}, "", "")
			res.ScannedCommits = 17
			data := FormatJSONBounded(res, CompactByteCeiling-1)
			var got jsonResult
			if len(data) >= CompactByteCeiling || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated ||
				got.NextBefore != tc.cursor || got.ScannedCommits != 17 || !containsOmit(got.Omitted, noteFloor) {
				t.Fatalf("wrong floor: %s", data)
			}
			var want []string
			if tc.extraNote != "" {
				want = append(want, tc.extraNote)
			}
			want = append(want, "1 threads partially trimmed by byte budget", noteFloor)
			if !slices.Equal(got.Omitted, want) || len(got.Threads) != 1 || len(got.Threads[0].Records) != 1 || got.Threads[0].Records[0].Pointer != "latest" {
				t.Fatalf("floor represents only the first bullet: %s", data)
			}
			if got.NextBefore != "" {
				next := testAssemble(records, Options{Before: got.NextBefore}, "", "")
				if totalRecords(next) != 1 || !allRecordTexts(next)["older"] {
					t.Fatalf("cursor reached %+v", next)
				}
			}
		})
	}
}

func TestFullTextGroupFloor(t *testing.T) {
	records := commitRecords(rawCommit{hash: fixtureHash(0), date: "2026-02-02", body: "## AI Context\n" + strings.Repeat("- bullet\n", 1500)})
	records = append(records, Record{Kind: "commit", Hash: "older", Date: "2026-02-01", Stems: []string{"260201-feat-older"}})
	res := testAssemble(records, Options{Detail: DetailFull, Limit: 1}, "", "")
	res.ScannedCommits = 42
	text := FormatTextBounded(res, 32768)
	cursor := "2026-02-02|0|" + fixtureHash(0)
	want := "next_before: " + cursor + "\nomitted: scanned 42 commits; 1 threads past limit; 1 threads omitted by byte budget; " + noteTextClipped + "\n"
	if text != want || len(text) > 32768 {
		t.Fatalf("text floor: %q", text)
	}
	// Force the fallback to discard optional notes while preserving counts.
	res.Omitted = append(res.Omitted, strings.Repeat("x", 1<<10))
	if got := FormatTextBounded(res, len(text)); got != want {
		t.Fatalf("fallback lost counts or cursor: %q", got)
	}
	if got := FormatTextBounded(res, len(text)-1); got != "omitted:\n" {
		t.Fatalf("smaller floor: %q", got)
	}
}

func TestTrimRebuildsThreadMetadata(t *testing.T) {
	const stem = "260101-feat-a"
	records := testBuildRecords([]rawCommit{{hash: "new", date: "2026-01-02", paths: []string{"new.go"}, body: "## AI Context\n- kept " + stem + "\n"}},
		[]rawTicket{{stem: stem, title: strings.Repeat("x", 5<<10), status: "ready", paths: []string{"old.go"}, body: "## Decisions\n- old\n"}})
	res := testAssemble(records, Options{}, "", "")
	data := FormatJSONBounded(res, CompactByteCeiling-1)
	var got jsonResult
	if json.Unmarshal([]byte(data), &got) != nil || len(got.Threads) != 1 || got.NextBefore != "2026-01-02|0|new" {
		t.Fatalf("trim: %s", data)
	}
	th := got.Threads[0]
	if !got.Truncated || !slices.Equal(got.Omitted, []string{"1 threads partially trimmed by byte budget"}) ||
		th.Status != nil || th.Title != nil || len(th.Paths) != 1 || th.Paths[0] != "new.go" || len(th.Records) != 1 || th.Records[0].Text != "kept "+stem {
		t.Fatalf("discarded metadata: %s", data)
	}
	next := pageRecords(testAssemble(records, Options{Before: got.NextBefore}, "", ""))
	if len(next) != 1 || next[0].Pointer() != stem+"#Decisions" {
		t.Fatalf("wrong continuation: %+v", next)
	}
}

func TestDetailArrayPresence(t *testing.T) {
	records := testBuildRecords([]rawCommit{{hash: "abc", paths: []string{"a.go"}, body: "## AI Context\n- stemless\n"}},
		[]rawTicket{{stem: "260101-feat-other", body: "## Decisions\n- pathless\n"}})
	for _, detail := range []string{DetailCompact, DetailFull} {
		t.Run(detail, func(t *testing.T) {
			res := testAssemble(records, Options{Detail: detail}, "", "")
			data := FormatJSONBounded(res, CompactByteCeiling-1)
			var got struct {
				Threads []struct{ Records []map[string]json.RawMessage }
			}
			if err := json.Unmarshal([]byte(data), &got); err != nil || len(got.Threads) != 2 {
				t.Fatalf("wrong shape: %s", data)
			}
			for _, th := range got.Threads {
				rec := th.Records[0]
				for _, key := range []string{"paths", "stems"} {
					raw, ok := rec[key]
					empty := key == "paths" && string(rec["kind"]) == "\"ticket\"" || key == "stems" && string(rec["kind"]) == "\"commit\""
					if ok != (detail == DetailFull) || ok && empty && string(raw) != "[]" {
						t.Fatalf("wrong %s: %s", key, data)
					}
				}
			}
		})
	}
}

func TestFittingFullDetail(t *testing.T) {
	paths := []string{"a", "b", "c", "d", "e", "f"}
	quote := strings.Repeat("x", 6000)
	res := testAssemble([]Record{{Kind: "commit", Hash: "abc", Text: quote, Paths: paths}}, Options{Detail: DetailFull}, "", "")
	data := FormatJSONBounded(res, 32767)
	var got jsonResult
	if data != FormatJSON(res) || json.Unmarshal([]byte(data), &got) != nil || got.Truncated || got.Threads[0].Records[0].Text != quote ||
		len(got.Threads[0].Paths) != 5 || got.Threads[0].TotalPaths != 6 {
		t.Fatalf("fitting full JSON lost detail, %d bytes", len(data))
	}
	if text := FormatTextBounded(res, 32768); !strings.Contains(text, "paths: a b c d e f\n") || strings.Contains(text, "+1 more") {
		t.Fatal("full text lost paths")
	}
}

func TestJSONMeasureMatchesWire(t *testing.T) {
	records := walkFixture(12, 2, "界\"\\\n<&")
	for _, detail := range []string{DetailCompact, DetailFull} {
		t.Run(detail, func(t *testing.T) {
			res := testAssemble(records, Options{Detail: detail, Limit: 32}, "", "")
			res.Site = &SiteSummary{Changes: 4}
			b := newUnitBounder(res)
			measure := jsonMeasure(32767)
			check := func(r Result) {
				t.Helper()
				if got, want := measure(r), len(FormatJSON(r)); got != want {
					t.Fatalf("%d records: measured %d bytes, marshaled %d", totalRecords(r), got, want)
				}
			}
			check(res)
			for _, end := range b.starts[1:] {
				check(b.build(end))
			}
		})
	}
}

func TestFormatJSONWithin(t *testing.T) {
	// Caller-built results can reuse seq (here all zero) across records
	// with very different costs. Split a multibyte rune across byte 4096.
	escaped := "界\"\\\n<&>\u2028\u2029\xff"
	paths := []string{"src/" + escaped, "two", "three", "four", "five", "six"}
	stems := []string{"alpha", "beta"}
	res := Result{
		Omitted: []string{escaped, "another"},
		Site:    &SiteSummary{Changes: 1},
		Threads: []Thread{
			{Stem: "alpha", Title: escaped, Records: []Record{
				{Kind: "commit", Hash: "abc", Paths: paths, Stems: stems, Text: "short"},
				{Kind: "commit", Hash: "abc", Paths: paths, Stems: stems, OtherStems: stems[1:],
					Subject: escaped, Text: strings.Repeat("x", 4095) + escaped, Score: 0.125},
			}},
			{Stem: "beta", Records: []Record{{Kind: "ticket", Stem: "beta", Section: "Decisions", Text: escaped}}},
		},
	}
	for _, detail := range []string{DetailFull, DetailCompact} {
		t.Run(detail, func(t *testing.T) {
			res.detail = detail
			want := FormatJSON(res)
			if got, ok := FormatJSONWithin(res, len(want)); !ok || got != want {
				t.Fatalf("exact fit: ok=%v, got %d bytes, want identical %d bytes", ok, len(got), len(want))
			}
			for _, budget := range []int{len(want) - 1, 0, -1} {
				if got, ok := FormatJSONWithin(res, budget); ok || got != "" {
					t.Fatalf("budget %d: ok=%v, returned %d bytes", budget, ok, len(got))
				}
			}
		})
	}
}

func TestFullJSONSharedPathGroup(t *testing.T) {
	paths := make([]string, 128)
	for i := range paths {
		paths[i] = fmt.Sprintf("src/%060d.go", i)
	}
	records := commitRecords(rawCommit{hash: "first", date: "2026-01-02", paths: paths,
		body: "## AI Context\n" + strings.Repeat("- shared\n", 64)})
	records = append(records, Record{Kind: "commit", Hash: "next", Date: "2026-01-01"})
	res := testAssemble(records, Options{Detail: DetailFull, Limit: 100}, "", "")
	data := FormatJSONBounded(res, 32767)
	var got jsonResult
	if len(data) > 32767 || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated ||
		got.NextBefore != "2026-01-02|0|first" || !containsOmit(got.Omitted, noteFieldsClipped) ||
		len(got.Threads) != 1 || len(got.Threads[0].Records) != 64 {
		t.Fatalf("bad group summary: %d bytes, %v, cursor %q", len(data), got.Omitted, got.NextBefore)
	}
	for _, r := range got.Threads[0].Records {
		if r.Pointer != "first" || r.Text != "shared" || r.Paths == nil || len(*r.Paths) != 0 {
			t.Fatalf("unexpected record after dropping paths: %+v", r)
		}
	}
	if len(res.Threads[0].Records[0].Paths) != len(paths) {
		t.Fatal("clipping mutated shared input")
	}
}

func TestCompactClipVisibleQuotes(t *testing.T) {
	const budget = CompactByteCeiling - 1
	hidden := strings.Repeat("z", 64<<10)
	quote := strings.Repeat("<", 199) + "界"
	var records []Record
	for _, text := range []string{quote, quote, quote, hidden} {
		records = append(records, Record{Kind: "commit", Hash: "group", Text: text, Subject: strings.Repeat("s", 100), Paths: []string{"src/a"}})
	}
	res := testAssemble(records, Options{}, "", "")
	clipped, ok := newUnitBounder(res).clipFirst(budget, true)
	if !ok || clipped.Threads[0].Records[3].Text != hidden {
		t.Fatal("clipping touched the hidden quote")
	}
	data := FormatJSONBounded(res, budget)
	var got jsonResult
	if len(data) > budget || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated || got.NextBefore != "" ||
		len(got.Threads) != 1 || got.Threads[0].TotalRecords != 4 || len(got.Threads[0].Records) != 3 ||
		len(got.Threads[0].Paths) != 1 || !containsOmit(got.Omitted, noteTextClipped) {
		t.Fatalf("bad compact clip: %d bytes, %v", len(data), got.Omitted)
	}
	for _, rec := range got.Threads[0].Records {
		if rec.Text == "" || rec.Text == quote || !strings.HasPrefix(quote, rec.Text) {
			t.Fatalf("wrong displayed quote: %q", rec.Text)
		}
	}
}
