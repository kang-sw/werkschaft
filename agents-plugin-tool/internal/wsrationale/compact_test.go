package wsrationale

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsprovenance"
)

// --- fixture helpers (no git: records come from commitRecords/hand-built) ---

func fixtureHash(i int) string { return fmt.Sprintf("%08x%032x", i+1, i+1) }

// recKey identifies one record across pages: pointer plus text.
func recKey(r Record) string { return r.Pointer() + "\x00" + r.Text }

func groupKey(r Record) string { return r.Date + "|" + r.Pointer() }

// pageRecords flattens a Result's records in page (seq) order.
func pageRecords(res Result) []Record {
	var out []Record
	for _, th := range res.Threads {
		out = append(out, th.Records...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

// walkFixture builds n commits, several per date, with 1-3 bullets each,
// spread over stemCount stems (threads), plus a two-bullet dated ticket
// section and a two-bullet undated one. filler pads every text to tune byte
// size.
func walkFixture(n, stemCount int, filler string) []Record {
	var records []Record
	for i := 0; i < n; i++ {
		var body strings.Builder
		body.WriteString("## AI Context\n")
		for j := 0; j <= i%3; j++ {
			fmt.Fprintf(&body, "- commit %d bullet %d for 260101-feat-s%d %s\n", i, j, i%stemCount, filler)
		}
		records = append(records, commitRecords(rawCommit{
			hash:  fixtureHash(i),
			date:  fmt.Sprintf("2026-02-%02d", 1+i/4), // four commits per date
			body:  body.String(),
			paths: []string{fmt.Sprintf("src/file%d.go", i)},
		})...)
	}
	for _, tc := range []struct{ stem, date string }{{"260102-feat-dated", "2026-02-03"}, {"260103-feat-undated", ""}} {
		for j := 0; j < 2; j++ {
			records = append(records, Record{Kind: "ticket", Stem: tc.stem, Section: "Decisions", Date: tc.date,
				Text: fmt.Sprintf("%s decision %d %s", tc.stem, j, filler), Stems: []string{tc.stem}})
		}
	}
	return records
}

// lenRest counts the records of every thread but the first.
func lenRest(res Result) int {
	n := 0
	for _, th := range res.Threads[1:] {
		n += len(th.Records)
	}
	return n
}

func countGroups(records []Record) map[string]int {
	out := map[string]int{}
	for _, r := range records {
		out[groupKey(r)]++
	}
	return out
}

// --- 1. canonical primary thread ---

func TestCanonicalPrimaryThread(t *testing.T) {
	const alpha, beta, gamma = "260101-feat-alpha", "260102-feat-beta", "260103-feat-gamma"
	commits := []rawCommit{
		// Touched ticket doc (beta) wins over Ticket Updates (gamma) and the
		// earlier AI Context mention (alpha).
		{hash: fixtureHash(0), date: "2026-03-03", paths: []string{"ai-docs/tickets/ready/" + beta + ".md", "src/x.go"},
			body: "## AI Context\n- touched doc while citing " + alpha + " and " + beta + "\n- second bullet\n\n## Ticket Updates\n- " + gamma + ": progress\n"},
		// No touched doc: Ticket Updates (gamma) beats first mention (alpha).
		{hash: fixtureHash(1), date: "2026-03-02", paths: []string{"src/y.go"},
			body: "## AI Context\n- cites " + alpha + " first\n\n## Ticket Updates\n- " + gamma + ": progress\n"},
		// Plain first mention.
		{hash: fixtureHash(2), date: "2026-03-01", paths: []string{"src/z.go"},
			body: "## AI Context\n- cites " + alpha + " then " + beta + "\n"},
	}
	records := testBuildRecords(commits, nil)
	if got := records[0].Stems; !reflect.DeepEqual(got, []string{beta, gamma, alpha}) {
		t.Fatalf("priority order: %v", got)
	}

	primary := func(res Result, wantRecords int) map[string]string { // hash -> thread stem
		out := map[string]string{}
		seen := map[string]bool{}
		for _, th := range res.Threads {
			for _, rec := range th.Records {
				if seen[recKey(rec)] {
					t.Fatalf("record %q appears twice: %+v", rec.Text, res.Threads)
				}
				seen[recKey(rec)] = true
				if prev, ok := out[rec.Hash]; ok && prev != th.Stem {
					t.Fatalf("one commit split across threads %s and %s", prev, th.Stem)
				}
				out[rec.Hash] = th.Stem
				want := otherStems(rec.Stems, th.Stem)
				if !reflect.DeepEqual(rec.OtherStems, want) {
					t.Fatalf("other stems of %q under %s: %v, want %v", rec.Text, th.Stem, rec.OtherStems, want)
				}
			}
			if len(th.Records) == 0 {
				t.Fatalf("ghost thread %q", th.Stem)
			}
		}
		if len(seen) != wantRecords {
			t.Fatalf("page holds %d records, want %d", len(seen), wantRecords)
		}
		return out
	}

	got := primary(testAssemble(records, Options{}, "", ""), len(records))
	want := map[string]string{fixtureHash(0): beta, fixtureHash(1): gamma, fixtureHash(2): alpha}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default primaries: %v, want %v", got, want)
	}

	// stems:[B] places every matching commit under B; no thread outside it.
	res := testAssemble(records, Options{Stems: []string{beta}}, "", "")
	got = primary(res, 4) // commit 0: two AI Context bullets + one Ticket Updates bullet
	if !reflect.DeepEqual(got, map[string]string{fixtureHash(0): beta, fixtureHash(2): beta}) {
		t.Fatalf("stems:[beta] primaries: %v", got)
	}
	res = testAssemble(records, Options{Stems: []string{alpha}}, "", "")
	for _, th := range res.Threads {
		if th.Stem != alpha {
			t.Fatalf("stems:[alpha] produced thread %q", th.Stem)
		}
	}
	if got := res.Threads[0].Records[0].OtherStems; !reflect.DeepEqual(got, []string{beta, gamma}) {
		t.Fatalf("stems:[alpha] other stems: %v", got)
	}

	// exclude_stem never yields a thread for the excluded stem.
	for _, excl := range []string{alpha, beta, gamma} {
		res := testAssemble(records, Options{ExcludeStem: excl}, "", "")
		primary(res, len(res.Threads[0].Records)+lenRest(res))
		for _, th := range res.Threads {
			if th.Stem == excl {
				t.Fatalf("exclude_stem %s yielded its thread", excl)
			}
		}
	}
	if got := primary(testAssemble(records, Options{ExcludeStem: beta}, "", ""), len(records)); got[fixtureHash(0)] != gamma || got[fixtureHash(2)] != alpha {
		t.Fatalf("exclude beta primaries: %v", got)
	}
}

// --- 2. pagination walk (order time) ---

func TestBeforePaginationWalkTime(t *testing.T) {
	records := walkFixture(14, 4, "")
	groups := countGroups(records)
	visited := map[string]int{}
	cursor := ""
	exceeded := false
	for iter := 0; ; iter++ {
		if iter > len(records) {
			t.Fatal("walk did not terminate")
		}
		res := testAssemble(records, Options{Order: "time", Limit: 2, Before: cursor}, "", "")
		page := pageRecords(res)
		if len(page) == 0 {
			t.Fatalf("empty page at cursor %q", cursor)
		}
		for key, n := range countGroups(page) {
			if n != groups[key] {
				t.Fatalf("page split group %s: %d of %d", key, n, groups[key])
			}
		}
		for _, r := range page {
			visited[recKey(r)]++
		}
		if len(res.Threads) > 2 {
			t.Fatalf("page has %d threads with limit 2", len(res.Threads))
		}
		exceeded = exceeded || len(page) > 2
		if res.NextBefore == "" {
			break
		}
		if want := cursorOf(page[len(page)-1]); res.NextBefore != want {
			t.Fatalf("next_before %q, want last record cursor %q", res.NextBefore, want)
		}
		cursor = res.NextBefore
	}
	if len(visited) != len(records) {
		t.Fatalf("visited %d of %d records", len(visited), len(records))
	}
	for key, n := range visited {
		if n != 1 {
			t.Fatalf("record %q visited %d times", key, n)
		}
	}
	if !exceeded {
		t.Fatal("no two-thread page contained more than two records; fixture lost its coverage")
	}
}

func TestBeforeDateOnlyAndParse(t *testing.T) {
	records := walkFixture(12, 4, "")
	res := testAssemble(records, Options{Before: "2026-02-02", Limit: maxLimit}, "", "")
	undated := 0
	for _, r := range pageRecords(res) {
		if r.Date >= "2026-02-02" {
			t.Fatalf("date-only before kept %s", r.Date)
		}
		if r.Date == "" {
			undated++
		}
	}
	if undated != 2 {
		t.Fatalf("undated records should pass a date-only cursor, got %d", undated)
	}

	for _, v := range []string{"", "2026-02-01", "2026-02-01|abc", "|260103-feat-undated#Decisions", "2026-02-01|a|b"} {
		if _, err := parseBefore(v); err != nil {
			t.Fatalf("parseBefore(%q): %v", v, err)
		}
	}
	if c, _ := parseBefore("2026-02-01|a|b"); c.date != "2026-02-01" || c.pointer != "a|b" {
		t.Fatalf("split at first |: %+v", c)
	}
	for _, v := range []string{"yesterday", "2026-13-01", "2026/02/01", "2026-02-01|", "not-a-date|abc"} {
		_, err := Query(context.Background(), wsgit.ExecRunner{}, t.TempDir(), Options{Before: v})
		if err == nil || !strings.Contains(err.Error(), "before must be YYYY-MM-DD or <YYYY-MM-DD>|<pointer>") {
			t.Fatalf("Before %q: want actionable error, got %v", v, err)
		}
	}
	if _, err := Query(context.Background(), wsgit.ExecRunner{}, t.TempDir(), Options{Detail: "verbose"}); err == nil ||
		!strings.Contains(err.Error(), `"compact"`) || !strings.Contains(err.Error(), `"full"`) {
		t.Fatalf("bad detail: %v", err)
	}
}

// --- 3. before under relevance ---

func TestBeforeRelevanceFiltersBeforeRanking(t *testing.T) {
	var records []Record
	for i := 0; i < 8; i++ {
		// Newer records score higher, so a post-ranking filter would let
		// limit spend its slots on records the cursor then discards.
		records = append(records, Record{Kind: "commit", Hash: fixtureHash(i), Date: fmt.Sprintf("2026-04-%02d", 1+i),
			Stems: []string{fmt.Sprintf("260401-feat-s%d", i)}, Text: strings.Repeat("elephant ", 1+i) + strings.Repeat("pad ", 8-i)})
	}
	res := testAssemble(records, Options{Query: "elephant", Before: "2026-04-05", Limit: 2}, "", "")
	page := pageRecords(res)
	if len(page) != 2 || page[0].Date != "2026-04-04" || page[1].Date != "2026-04-03" {
		t.Fatalf("relevance page after before filter: %+v", page)
	}
	if res.NextBefore != "" {
		t.Fatalf("relevance must not emit next_before: %q", res.NextBefore)
	}
	if !containsOmit(res.Omitted, "2 threads past limit") {
		t.Fatalf("limit counted filtered threads: %v", res.Omitted)
	}
}

// --- 4. compact defaults vs full detail ---

func TestCompactDefaultsAndFullDetail(t *testing.T) {
	const stem = "260105-feat-busy"
	long := strings.Repeat("界", 500)
	var records []Record
	prov := &wsprovenance.Provenance{Harness: "codex", Kind: "commit"}
	for i := 0; i < 20; i++ {
		text := fmt.Sprintf("decision %d", i)
		if i == 0 {
			text = long
		}
		paths := []string{fmt.Sprintf("docs/other%d.md", i), fmt.Sprintf("src/match%d.go", i)}
		stems := []string{stem}
		if i < 7 {
			stems = []string{stem, "260106-feat-side"}
		}
		records = append(records, Record{Kind: "commit", Hash: fixtureHash(i), Date: fmt.Sprintf("2026-05-%02d", 28-i),
			Text: text, Paths: paths, Stems: stems, Provenance: prov})
	}

	res := testAssemble(records, Options{}, "", "")
	if len(res.Threads) != 1 || totalRecords(res) != len(records) || res.Truncated || len(res.Omitted) != 0 || res.NextBefore != "" {
		t.Fatalf("one thread should fit the default limit: %+v", res)
	}
	text := FormatText(res)
	if !strings.Contains(text, fmt.Sprintf("thread: %s — 3 records +17 more\n", stem)) {
		t.Fatalf("compact header:\n%s", text)
	}
	if strings.Contains(text, "provenance:") || strings.Count(text, "\n  2026-") != maxQuotesPerThread {
		t.Fatalf("compact records/provenance:\n%s", text)
	}
	if !strings.Contains(text, "— "+strings.Repeat("界", compactQuoteCut)+" [also: 260106-feat-side]\n") {
		t.Fatalf("200-rune cut / also suffix:\n%s", text)
	}
	if strings.Contains(text, "next_before: ") {
		t.Fatalf("next_before line:\n%s", text)
	}

	var raw struct {
		Threads []struct {
			Paths        []string         `json:"paths"`
			TotalPaths   int              `json:"total_paths"`
			TotalRecords int              `json:"total_records"`
			Records      []map[string]any `json:"records"`
		} `json:"threads"`
		NextBefore string `json:"next_before"`
	}
	if err := json.Unmarshal([]byte(FormatJSON(res)), &raw); err != nil || len(raw.Threads) != 1 {
		t.Fatalf("compact JSON: %v", err)
	}
	th := raw.Threads[0]
	if th.TotalRecords != len(records) || len(th.Records) != maxQuotesPerThread || th.TotalPaths != 2*len(records) || len(th.Paths) != maxThreadPaths {
		t.Fatalf("compact thread counts: %+v", th)
	}
	for _, rec := range th.Records {
		for _, k := range []string{"paths", "stems", "provenance"} {
			if _, ok := rec[k]; ok {
				t.Fatalf("compact record carries %s: %v", k, rec)
			}
		}
		if _, ok := rec["other_stems"]; !ok {
			t.Fatalf("compact record lacks other_stems: %v", rec)
		}
	}
	if got := th.Records[0]["text"].(string); utf8.RuneCountInString(got) != compactQuoteCut {
		t.Fatalf("compact JSON text cut: %d runes", utf8.RuneCountInString(got))
	}
	if raw.NextBefore != res.NextBefore {
		t.Fatalf("JSON next_before %q", raw.NextBefore)
	}

	// Filter-matching paths lead the sample.
	filtered := testAssemble(records, Options{Paths: []string{"src"}}, "", "")
	if p := filtered.Threads[0].Paths; len(p) != 2*len(records) || !strings.HasPrefix(p[len(records)-1], "src/") || !strings.HasPrefix(p[len(records)], "docs/") {
		t.Fatalf("filter-first thread paths: %v", p)
	}

	full := testAssemble(records, Options{Detail: DetailFull}, "", "")
	if got := len(pageRecords(full)); got != len(records) {
		t.Fatalf("full keeps all records in the thread: %d", got)
	}
	ftext := FormatText(full)
	if !strings.Contains(ftext, fmt.Sprintf("— %d records\n", len(records))) || strings.Count(ftext, "provenance:") != len(records) || !strings.Contains(ftext, long) {
		t.Fatalf("full text:\n%s", ftext)
	}
	var fj jsonResult
	if err := json.Unmarshal([]byte(FormatJSON(full)), &fj); err != nil {
		t.Fatal(err)
	}
	ft := fj.Threads[0]
	if ft.TotalRecords != 0 || len(ft.Records) != len(records) || ft.Records[0].Text != long {
		t.Fatalf("full thread: total=%d records=%d", ft.TotalRecords, len(ft.Records))
	}
	for _, rec := range ft.Records {
		if rec.Paths == nil || len(*rec.Paths) != 2 || rec.Stems == nil || len(*rec.Stems) == 0 || rec.Provenance == nil {
			t.Fatalf("full record fields: %+v", rec)
		}
	}
}

// --- 5. byte bounding ---

// boundedWalk pages through records with the bounded JSON renderer, following
// next_before, and checks each page: the output fits, it represents exactly
// the records not past its cursor, and the next page resumes at the first
// cut record. Only compact pages may count hidden records as visits.
// It returns the number of byte-truncated pages.
func boundedWalk(t *testing.T, records []Record, opts Options, maxBytes int) int {
	t.Helper()
	full := opts.Detail == DetailFull
	want := map[string]int{}
	for _, r := range records {
		want[recKey(r)]++
	}
	visited := map[string]int{}
	cursor, expectFirst := "", ""
	truncatedPages := 0
	for iter := 0; ; iter++ {
		if iter > len(records) {
			t.Fatal("bounded walk did not terminate")
		}
		o := opts
		o.Before = cursor
		res := testAssemble(records, o, "", "")
		page := pageRecords(res)
		if expectFirst != "" && (len(page) == 0 || recKey(page[0]) != expectFirst) {
			t.Fatalf("cursor %q did not resume at the first cut record", cursor)
		}
		data := FormatJSONBounded(res, maxBytes)
		var got jsonResult
		if len(data) > maxBytes || json.Unmarshal([]byte(data), &got) != nil {
			t.Fatalf("bounded page invalid (%d bytes)", len(data))
		}
		notes := strings.Join(got.Omitted, ";")
		if strings.Contains(notes, "threads omitted by byte budget") || strings.Contains(notes, "threads partially trimmed by byte budget") {
			truncatedPages++
		}
		retained := page
		if got.NextBefore != "" {
			c, err := parseBefore(got.NextBefore)
			if err != nil {
				t.Fatal(err)
			}
			retained = nil
			for _, r := range page {
				if !c.keeps(r) {
					retained = append(retained, r)
				}
			}
			if len(retained) == 0 {
				t.Fatalf("cursor %q retained nothing", got.NextBefore)
			}
		}
		inRetained := map[string]bool{}
		for _, r := range retained {
			key := recKey(r)
			inRetained[key] = true
			if !full {
				visited[key]++
			}
		}
		represented := 0
		for _, th := range got.Threads {
			if full {
				if th.TotalRecords != 0 {
					t.Fatalf("full thread claims a hidden count: total_records=%d", th.TotalRecords)
				}
				represented += len(th.Records)
			} else {
				represented += max(th.TotalRecords, len(th.Records))
			}
			for _, jr := range th.Records {
				key := jr.Pointer + "\x00" + jr.Text
				if !inRetained[key] {
					t.Fatalf("emitted record %s past the cursor %q", jr.Pointer, got.NextBefore)
				}
				if full {
					visited[key]++
				}
			}
		}
		if represented != len(retained) {
			t.Fatalf("page represents %d records, cursor retains %d", represented, len(retained))
		}
		if got.NextBefore == "" {
			break
		}
		expectFirst = ""
		if len(retained) < len(page) {
			expectFirst = recKey(page[len(retained)])
		}
		cursor = got.NextBefore
	}
	if len(visited) != len(want) {
		t.Fatalf("visited %d distinct records, want %d", len(visited), len(want))
	}
	for key, n := range want {
		if visited[key] != n {
			t.Fatalf("record %.100q visited %d times, want %d", key, visited[key], n)
		}
	}
	return truncatedPages
}

func TestCompactByteCeiling(t *testing.T) {
	records := walkFixture(60, 60, strings.Repeat("x", 120))
	res := testAssemble(records, Options{Limit: maxLimit}, "", "")
	text := FormatTextBounded(res, CompactByteCeiling)
	if len(text) > CompactByteCeiling || !strings.Contains(text, "threads omitted by byte budget") || !strings.Contains(text, "\nnext_before: ") {
		t.Fatalf("compact text bound (%d bytes):\n%s", len(text), text)
	}
	assertEndsWithOmitted(t, text)
	data := FormatJSONBounded(res, CompactByteCeiling-1)
	var got jsonResult
	if len(data) > CompactByteCeiling-1 || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated || got.NextBefore == "" {
		t.Fatalf("compact JSON bound (%d bytes): %s", len(data), data)
	}
	if pages := boundedWalk(t, records, Options{Limit: maxLimit}, CompactByteCeiling-1); pages == 0 {
		t.Fatal("fixture never hit the byte ceiling")
	}
}

func TestFullDetailByteBoundPages(t *testing.T) {
	records := walkFixture(40, 4, strings.Repeat("y", 1500))
	if pages := boundedWalk(t, records, Options{Limit: maxLimit, Detail: DetailFull}, 32767); pages == 0 {
		t.Fatal("fixture never hit the 32 KiB bound")
	}
}

func TestOversizedGroupClippedAndSkipped(t *testing.T) {
	var body strings.Builder
	body.WriteString("## AI Context\n")
	for j := 0; j < 10; j++ {
		fmt.Fprintf(&body, "- giant bullet %d %s\n", j, strings.Repeat("z", 1000))
	}
	records := commitRecords(rawCommit{hash: fixtureHash(0), date: "2026-06-02", committerUnix: 1780358400, body: body.String()})
	records = append(records, commitRecords(rawCommit{hash: fixtureHash(1), date: "2026-06-01", body: "## AI Context\n- small follow-up\n"})...)

	for _, tc := range []struct {
		detail string
		budget int
	}{{DetailFull, CompactByteCeiling - 1}, {DetailCompact, 1024}} {
		res := testAssemble(records, Options{Detail: tc.detail}, "", "")
		data := FormatJSONBounded(res, tc.budget)
		var got jsonResult
		if len(data) > tc.budget || json.Unmarshal([]byte(data), &got) != nil {
			t.Fatalf("%s: invalid (%d bytes)", tc.detail, len(data))
		}
		if !got.Truncated || !containsOmit(got.Omitted, noteTextClipped) || got.NextBefore != "2026-06-02|1780358400|"+fixtureHash(0) {
			t.Fatalf("%s: clipped group summary: %s", tc.detail, data)
		}
		if !containsOmit(got.Omitted, "1 threads partially trimmed by byte budget") || strings.Contains(strings.Join(got.Omitted, ";"), "threads omitted") {
			t.Fatalf("%s: surviving thread counted incorrectly: %v", tc.detail, got.Omitted)
		}
		if len(got.Threads) != 1 || len(got.Threads[0].Records) == 0 || got.Threads[0].Records[0].Pointer != fixtureHash(0) {
			t.Fatalf("%s: first group not emitted: %s", tc.detail, data)
		}
		if tc.detail == DetailCompact && (got.Threads[0].TotalRecords != 10 || len(got.Threads[0].Records) != 3) {
			t.Fatalf("compact totals must cover only the first group: %s", data)
		}
		// Compact text caps the group at three 200-rune quotes and may fit
		// whole; full text cannot.
		if plain := FormatText(res); len(plain) > tc.budget {
			text := FormatTextBounded(res, tc.budget)
			if len(text) > tc.budget || !strings.Contains(text, "next_before: 2026-06-02|1780358400|"+fixtureHash(0)+"\n") || !strings.Contains(text, noteTextClipped) {
				t.Fatalf("%s: text clip:\n%s", tc.detail, text)
			}
		} else if tc.detail == DetailFull {
			t.Fatalf("full text of the giant group fits %d bytes; fixture lost coverage", tc.budget)
		}
		next := pageRecords(testAssemble(records, Options{Detail: tc.detail, Before: got.NextBefore}, "", ""))
		if len(next) != 1 || next[0].Hash != fixtureHash(1) {
			t.Fatalf("%s: cursor did not advance past the clipped group: %+v", tc.detail, next)
		}
	}
}

func TestRelevanceByteCeilingKeepsTopScored(t *testing.T) {
	var records []Record
	for i := 0; i < 40; i++ {
		k := 1 + i%30
		records = append(records, Record{Kind: "commit", Hash: fixtureHash(i), Date: fmt.Sprintf("2026-07-%02d", 1+i%28),
			Stems: []string{fmt.Sprintf("260107-feat-t%d", i)}, // one record per thread: nothing hidden
			Text:  strings.TrimSpace(strings.Repeat("alpha ", k) + strings.Repeat("filler ", 30-k))})
	}
	res := testAssemble(records, Options{Query: "alpha", Limit: maxLimit}, "", "")
	data := FormatJSONBounded(res, CompactByteCeiling-1)
	var got jsonResult
	if len(data) > CompactByteCeiling-1 || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated || got.NextBefore != "" {
		t.Fatalf("relevance bound: %s", data)
	}
	page := pageRecords(res)
	kept := map[string]bool{}
	for _, th := range got.Threads {
		for _, jr := range th.Records {
			kept[jr.Pointer] = true
		}
	}
	if len(kept) == 0 || len(kept) == len(page) {
		t.Fatalf("kept %d of %d", len(kept), len(page))
	}
	// page is in relevance order: the kept set must be exactly its prefix.
	for i, r := range page {
		if kept[r.Hash] != (i < len(kept)) {
			t.Fatalf("record at relevance rank %d (score %.3f) kept=%v; want the top %d", i, r.Score, kept[r.Hash], len(kept))
		}
	}
}

func TestInvalidSourceDateCursorRoundTrip(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"file": "x"}, "change\n\n## AI Context\n- dated\n")
	writeFile(t, root, "ai-docs/tickets/ready/260199-feat-other.md",
		"## Decisions\n- invalid stem\n")
	writeFile(t, root, "ai-docs/tickets/ready/260201-feat-heading.md",
		"### Result (abc) - 2026-02-31\n- invalid heading\n")

	opts := Options{Limit: 1}
	for i, want := range []string{"dated", "invalid stem", "invalid heading"} {
		res := query(t, root, opts)
		if totalRecords(res) != 1 || !allRecordTexts(res)[want] {
			t.Fatalf("page %d after %q: %+v", i, opts.Before, res)
		}
		if i == 1 && res.NextBefore != "|0|260199-feat-other#Decisions" || i == 2 && res.NextBefore != "" {
			t.Fatalf("page %d cursor %q", i, res.NextBefore)
		}
		opts.Before = res.NextBefore
	}
	if got := commitRecords(rawCommit{date: "2026-13-01", body: "## AI Context\n- invalid\n"}); len(got) != 1 || got[0].Date != "" {
		t.Fatalf("invalid commit date: %+v", got)
	}
}

func TestLimitTruncationBothOrders(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"file": "a"}, "old\n\n## AI Context\n- first 260101-feat-old\n")
	hash := commitFixture(t, root, "2026-01-02", map[string]string{"file": "b"}, "new\n\n## AI Context\n- second 260102-feat-new\n")
	unix := strings.TrimSpace(gitOut(t, root, "show", "-s", "--format=%ct", hash))
	cursor := "2026-01-02|" + unix + "|" + hash
	for _, order := range []string{"time", "relevance"} {
		t.Run(order, func(t *testing.T) {
			for _, before := range []string{"", cursor} {
				res := query(t, root, Options{Order: order, Limit: 1, Before: before})
				var got jsonResult
				data := FormatJSONBounded(res, CompactByteCeiling-1)
				wantCursor := ""
				if order == "time" && before == "" {
					wantCursor = cursor
				}
				if data != FormatJSON(res) || json.Unmarshal([]byte(data), &got) != nil || got.Truncated != (before == "") ||
					got.NextBefore != wantCursor || totalRecords(res) != 1 {
					t.Fatalf("before %q: %s", before, data)
				}
			}
		})
	}
}

func TestRelevanceWholeGroups(t *testing.T) {
	for _, second := range []float64{3, 1} {
		t.Run(fmt.Sprint(second), func(t *testing.T) {
			records := []Record{
				{Kind: "commit", Hash: "group", Score: 3, Text: "first"},
				{Kind: "commit", Hash: "group", Score: second, Text: "second"},
				{Kind: "commit", Hash: "middle", Stems: []string{"260101-feat-middle"}, Score: 2, Text: strings.Repeat("x", 1200)},
			}
			opts := Options{Order: "relevance", Detail: DetailFull, Limit: 1}
			page := testAssemble(records, opts, "", "")
			got := pageRecords(page)
			if len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" || !page.Truncated || page.NextBefore != "" {
				t.Fatalf("limit split group: %+v", page)
			}
			opts.Limit = 3
			res := testAssemble(records, opts, "", "")
			for _, high := range []bool{false, true} {
				if high {
					records[2].Score = 4
					records[2].Text = "leader"
					records[1].Text = strings.Repeat("y", 1200)
					res = testAssemble(records, opts, "", "")
				}
				data := FormatJSONBounded(res, 700)
				var bounded jsonResult
				if json.Unmarshal([]byte(data), &bounded) != nil || !bounded.Truncated || bounded.NextBefore != "" || len(bounded.Threads) != 1 {
					t.Fatalf("byte cut: %s", data)
				}
				rs := bounded.Threads[0].Records
				if high {
					if len(rs) != 1 || rs[0].Pointer != "middle" {
						t.Fatalf("partial lower group: %s", data)
					}
				} else if len(rs) != 2 || rs[0].Text != "first" || rs[1].Text != "second" {
					t.Fatalf("partial top group: %s", data)
				}
			}
		})
	}
}

func TestPermittedPrimaryBeforeLimit(t *testing.T) {
	const a, b, c = "260101-feat-a", "260102-feat-b", "260103-feat-c"
	records := []Record{
		{Kind: "commit", Hash: "new", Date: "2026-01-02", Stems: []string{a, b}},
		{Kind: "commit", Hash: "old", Date: "2026-01-01", Stems: []string{c}},
	}
	opts := Options{Stems: []string{a}, ExcludeStem: a, Limit: 1}
	if res := testAssemble(records, opts, "", ""); len(res.Threads) != 0 {
		t.Fatalf("contradictory filter: %+v", res)
	}
	opts.Stems = []string{a, c}
	if res := testAssemble(records, opts, "", ""); len(res.Threads) != 1 || res.Threads[0].Stem != c || res.Truncated {
		t.Fatalf("valid thread displaced: %+v", res)
	}
}

func TestGroupSharesSiblingStemsAndPaths(t *testing.T) {
	paths := []string{"a", "b"}
	records := commitRecords(rawCommit{hash: "shared", paths: paths, body: "## AI Context\n- 260101-feat-a 260102-feat-b 260103-feat-c\n" + strings.Repeat("- more\n", 100)})
	res := testAssemble(records, Options{Limit: 1}, "", "")
	page := pageRecords(res)
	if len(page) != 101 || len(page[0].OtherStems) != 2 {
		t.Fatalf("unexpected group size %d", len(page))
	}
	for _, rec := range page {
		if &rec.OtherStems[0] != &page[0].OtherStems[0] {
			t.Fatal("sibling list copied for another bullet")
		}
	}
	records[0].Paths = paths[:1]
	if got := unionPaths(records, nil); !reflect.DeepEqual(got, paths) {
		t.Fatalf("lost distinct path slice: %v", got)
	}
}
