package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// foldStubBoard is one topic, "t", holding every row kind a fold run can meet
// or stop at, interleaved with topic "x" so entry numbers never step evenly.
func foldStubBoard() State {
	s := State{Seq: 40, Counter: 10, PanelCounter: 1, LoadedAt: "2026-12-28T00:00:00.000Z"}
	answered := stateNow.Add(time.Hour).Format(time.RFC3339Nano)
	s.Items = []Item{
		{ID: 1, Topic: "t", Class: ClassPolicy, Status: StatusAnswered, Title: "Pick", Options: []string{"One", "Two"}, Answer: "a", AnswerQuote: "one it is", AnsweredAt: answered},
		{ID: 2, Topic: "t", Class: ClassTechnical, Status: StatusAnswered, Title: "Settled without an event", Answer: "yes"},
		{ID: 3, Topic: "t", Class: ClassPolicy, Status: StatusOpen, Title: "Still open", Options: []string{"One", "Two"}},
		{ID: 4, Topic: "t", Class: ClassCheck, Status: StatusAnswered, Title: "Checked", Answer: "yes", AnsweredAt: answered},
		{ID: 5, Topic: "t", Class: ClassTechnical, Status: StatusAssumed, Title: "Assumed", Answer: "go"},
		{ID: 6, Topic: "t", Class: ClassTechnical, Status: StatusWithdrawn, Title: "Withdrawn"},
		{ID: 7, Topic: "t", Class: ClassTechnical, Status: StatusCommented, Title: "Commented", AnswerQuote: "why"},
		{ID: 8, Topic: "t", Class: ClassTechnical, Status: StatusAnswered, Title: "Converted settled", Answer: "done"},
		{ID: 9, Topic: "t", Class: ClassPolicy, Status: StatusOpen, Title: "Converted open"},
		{ID: 10, Topic: "t", Class: ClassCheck, Status: StatusOpen, Title: "Open check"},
	}
	topic, other := TopicDoc{Name: "t"}, TopicDoc{Name: "x"}
	add := func(e Entry) string {
		s.EntrySeq += 2 + s.EntrySeq%5
		e.ID = fmt.Sprint("e", s.EntrySeq)
		if e.At == "" {
			e.At = stateNow.Add(time.Duration(s.EntrySeq) * time.Minute).Format(time.RFC3339Nano)
		} else if e.At == "none" {
			e.At = ""
		}
		topic.Entries = append(topic.Entries, e)
		s.EntrySeq++
		beside := Entry{ID: fmt.Sprint("e", s.EntrySeq), Kind: EntrySystem, Seq: 100 + s.EntrySeq, Text: "beside", At: stateNow.Format(time.RFC3339Nano)}
		if e.Seq == 11 {
			beside.Seq, beside.Inputs = 11, json.RawMessage(`[{"inbox_id":"cross","excerpt":"cross-topic input"}]`)
		}
		other.Entries = append(other.Entries, beside)
		return e.ID
	}
	system := func(seq int, text string) { add(Entry{Kind: EntrySystem, Seq: seq, Text: text}) }
	event := func(seq, item int, text string) {
		add(Entry{Kind: EntrySystem, Seq: seq, ItemID: item, Text: fmt.Sprintf("Item {{%d}} %s", item, text)})
	}
	log := func(seq int, text string) { add(Entry{Kind: EntryAgent, Seq: seq, Text: text}) }
	hidden := func(seq, kind int) {
		e := hiddenStubEntry(kind)
		e.Seq = seq
		add(e)
	}

	add(Entry{Kind: EntrySystem, Seq: 1, Text: "Items added: policy {{1}}, technical {{2}}, policy {{3}}.", Inputs: json.RawMessage(`[{"inbox_id":"first","excerpt":"first input"}]`)})
	log(1, "start")
	// The header of a batch whose first record is hidden moves to its first
	// rendered entry.
	add(Entry{Kind: EntrySystem, Seq: 2, Text: "Panel [p1](#p1) added: hidden first", Inputs: json.RawMessage(`[{"inbox_id":"second","excerpt":"input above a hidden record","sent_at":1764288000000}]`)})
	log(2, "after a hidden record")
	log(2, "same batch")
	// An excerpt over a batch that changed nothing is not shown; a chip is.
	add(Entry{Kind: EntrySystem, Seq: 3, Text: "unchanged batch", Inputs: json.RawMessage(`[{"inbox_id":"third","excerpt":"not shown"}]`)})
	add(Entry{Kind: EntrySystem, Seq: 4, Text: "chip batch", Inputs: json.RawMessage(`[{"inbox_id":"fourth","excerpt":"not shown","chip_ids":["1"]}]`)})
	event(5, 4, "added [check].")
	event(5, 5, "added [technical].")
	event(5, 6, "added [technical].")
	event(5, 7, "added [technical].")
	event(5, 10, "added [check].")
	add(Entry{Kind: EntrySystem, Seq: 6, ItemID: 4, Text: "Item {{4}} answered [check]: yes", AnswerSentAt: stateNow.Add(9 * time.Hour).UnixMilli()})
	event(6, 1, "answered [policy]: a")
	event(7, 5, "assumed [technical]: go")
	event(7, 6, "withdrawn [technical].")
	event(7, 7, `user commented [technical]; owner quote: "why"`)
	hidden(8, 0)
	panel := add(Entry{Kind: EntryPanel, Seq: 8, PanelID: "p1", PanelName: "plan", Text: "first version"})
	add(Entry{Kind: EntryAgent, Role: EntryRoleReply, Seq: 8, ForPanel: "p1", ForEntry: panel, Text: "paired reply"})
	hidden(8, 1)
	log(8, "one")
	add(Entry{Kind: EntrySystem, Seq: 8, Text: "undated event", At: "none"})
	add(Entry{Kind: EntryAgent, Seq: 8, Text: "undated log", At: "none"})
	add(Entry{Kind: EntryAgent, Role: EntryRoleReply, Seq: 9, Text: "plain reply"})
	log(9, "two")
	hidden(9, 2)
	log(9, "three")
	add(Entry{Kind: EntryAgent, Role: "future-role", Seq: 10, Text: "a role this version does not know"})
	system(10, "only events here")
	system(10, "and here")
	log(11, `a "quoted" <b>bold</b> & more + `+strings.Repeat("雪 long ", 40))
	log(11, "after the cross-topic header")
	add(Entry{Kind: EntryPanel, Seq: 12, PanelID: "p1", Text: "second version"})
	for i := 0; i < 9; i++ {
		log(12, fmt.Sprint("tail log ", i))
		hidden(12, i)
	}
	log(13, "latest log, live on its own")
	system(14, "older than the live batch")
	system(14, "still older")
	system(15, "live batch")
	hidden(15, 2)
	system(15, "live batch end")
	s.Topics = []TopicDoc{topic, other}
	return s
}

// hiddenStubEntry is one of the three stored records no page renders.
func hiddenStubEntry(kind int) Entry {
	switch kind % 3 {
	case 0:
		return Entry{Kind: EntrySystem, Text: "Panel [p1](#p1) re-posted: hidden"}
	case 1:
		return Entry{Kind: EntrySystem, Text: "Stale topic nudge sent", BoardNotice: json.RawMessage(`{"stale_revision":"old"}`)}
	default:
		return Entry{Kind: EntrySystem, Text: dashboardAnswerRevisionPrefix + "hidden"}
	}
}

// longStubBoard is one run in topic "t": a foldable entry per hidden element,
// followed by that many hidden records, all interleaved with topic "x". The
// final log is live, so the run before it is never the protected live batch.
// It returns that log's entry number.
func longStubBoard(hidden []int) (State, int) {
	s := State{Seq: len(hidden) + 1, LoadedAt: "2026-12-28T00:00:00.000Z"}
	topic, other := TopicDoc{Name: "t"}, TopicDoc{Name: "x"}
	add := func(e Entry) {
		s.EntrySeq += 3
		e.ID, e.At = fmt.Sprint("e", s.EntrySeq), stateNow.Add(time.Duration(s.EntrySeq)*time.Second).Format(time.RFC3339Nano)
		topic.Entries = append(topic.Entries, e)
		s.EntrySeq++
		other.Entries = append(other.Entries, Entry{ID: fmt.Sprint("e", s.EntrySeq), Seq: e.Seq, Kind: EntrySystem, Text: "beside", At: e.At})
	}
	for i, n := range hidden {
		e := Entry{Kind: EntryAgent, Seq: i + 1, Text: fmt.Sprint("log ", i)}
		if i%4 == 3 {
			e.Kind, e.Text = EntrySystem, fmt.Sprint("event ", i)
		}
		add(e)
		for j := 0; j < n; j++ {
			e := hiddenStubEntry(j)
			e.Seq = i + 1
			add(e)
		}
	}
	// Carry an owner-input header on the final live entry so the contiguous
	// foldable tail stops here and keeps the preceding long run separate.
	add(Entry{Kind: EntryAgent, Seq: len(hidden) + 1, Text: "live", Inputs: json.RawMessage(`[{"inbox_id":"live","excerpt":"live input"}]`)})
	s.Topics = []TopicDoc{topic, other}
	return s, folderNumber(topic.Entries[len(topic.Entries)-1].ID, "e")
}

type stubMember struct {
	id, html, clock, route string
	items                  []string
	log                    bool
}

// stubRun is one row of the complete eager timeline. members is empty for a
// row that does not fold.
type stubRun struct {
	key, html string
	members   []stubMember
	fold      func(i, j int) string // the eager row of members i..j-1 alone
}

type stubOracle struct {
	runs []stubRun
	raw  []int             // every stored entry number of the topic
	at   map[string][2]int // rendered entry or row key: run, member
}

var renderedItemAnchor = regexp.MustCompile(`id="(item-[0-9]+)"`)

// newStubOracle takes runs, bodies, clocks and item anchors from the unpaged
// eager view, which shares no paging or stub code with a range answer.
func newStubOracle(t *testing.T, s *State, topic string, in ViewInput) *stubOracle {
	t.Helper()
	view := BuildView(s, in)
	view.Lang = "en"
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	p := pageDataBase(view, a)
	var tv TopicView
	for _, v := range append(slices.Clone(view.Topics), view.DeferredTopics...) {
		if v.Name == topic {
			tv = v
		}
	}
	p.prepareTopic(tv, a)
	exec := func(name string, row timelineRow) string {
		out, err := p.nodeTemplate(name, p.TimelineOf(row))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	o := &stubOracle{at: map[string][2]int{}}
	for _, e := range folderDoc(s, topic).Entries {
		o.raw = append(o.raw, folderNumber(e.ID, "e"))
	}
	for _, row := range runTimelineRows(tv) {
		run := stubRun{key: row.Key, html: exec("timelinerow", row)}
		for i, member := range row.Members {
			e := row.Page.Runs[0].Systems[i]
			m := stubMember{id: e.ID, html: exec("rowbody", member), clock: e.Clock, log: e.IsLog(), route: "0"}
			if e.Ms > 0 {
				_, offset := time.UnixMilli(e.Ms).In(in.Location).Zone()
				m.route = fmt.Sprintf("%d@%d", e.Ms, offset/60)
			}
			if m.log {
				m.route += "l"
			}
			for n, match := range renderedItemAnchor.FindAllStringSubmatch(m.html, -1) {
				m.items = append(m.items, match[1])
				m.route += ":,"[min(n, 1):][:1] + strings.TrimPrefix(match[1], "item-")
			}
			run.members = append(run.members, m)
			o.at[e.ID] = [2]int{len(o.runs), i}
		}
		if len(row.Members) == 0 {
			o.at[row.Key] = [2]int{len(o.runs), 0}
		}
		run.fold = func(i, j int) string {
			systems := row.Page.Runs[0].Systems[i:j:j]
			part := row
			part.Key, part.From, part.To = systems[0].ID, systems[0].Clock, systems[len(systems)-1].Clock
			part.Page = EntryPage{Count: j - i, Runs: []EntryRun{{Systems: systems}}}
			part.Members = row.Members[i:j:j]
			if i > 0 {
				part.Inputs = nil
			}
			return exec("timelinerow", part)
		}
		o.runs = append(o.runs, run)
	}
	return o
}

func (r stubRun) bodies(i, j int) string {
	var out strings.Builder
	for _, m := range r.members[i:j] {
		out.WriteString(m.html)
	}
	return out.String()
}

func (o *stubOracle) keys() []string {
	var out []string
	for _, run := range o.runs {
		if len(run.members) == 0 {
			out = append(out, run.key)
		}
		for _, m := range run.members {
			out = append(out, m.id)
		}
	}
	return out
}

// stubPart is one served row: members i..j-1 of a run, or a whole single row.
type stubPart struct {
	run, i, j int
	attrs     map[string]string
}

const stubRowOpen = `<div class="timeline-row" `

var (
	stubFoldTag  = regexp.MustCompile(`<details class="system-run wb-lfold" data-key="system:e[0-9]+" data-history-anchor="e[0-9]+"( data-stub="1"[^>]*)>`)
	stubAttr     = regexp.MustCompile(` ([a-z-]+)="([^"]*)"`)
	stubRowKey   = regexp.MustCompile(`^<div class="timeline-row" data-row="([^"]*)"`)
	stubPreview  = regexp.MustCompile(`<span class="wb-fpv">([^<]*)</span>`)
	eagerFoldTag = regexp.MustCompile(`<details class="system-run wb-lfold"[^>]*>`)
	plainFoldTag = regexp.MustCompile(`^<details class="system-run wb-lfold" data-key="system:(e[0-9]+)" data-history-anchor="(e[0-9]+)">$`)
)

// checkRow proves one served row: a stub is the eager row of exactly those
// members, minus their bodies, plus the documented attributes.
func (o *stubOracle) checkRow(t *testing.T, row string) stubPart {
	t.Helper()
	tag := stubFoldTag.FindStringSubmatchIndex(row)
	if tag == nil {
		key := stubRowKey.FindStringSubmatch(row)
		if key == nil {
			t.Fatalf("row has no key: %.200s", row)
		}
		at, ok := o.at[key[1]]
		if !ok || len(o.runs[at[0]].members) != 0 || row != o.runs[at[0]].html {
			t.Fatalf("single row %s differs from the eager row: %.400s", key[1], row)
		}
		return stubPart{run: at[0], j: 1}
	}
	attrs := map[string]string{}
	for _, m := range stubAttr.FindAllStringSubmatch(row[tag[2]:tag[3]], -1) {
		attrs[m[1]] = html.UnescapeString(m[2])
	}
	ids := strings.Fields(attrs["data-entries"])
	if len(ids) == 0 || len(ids) > foldStubMax {
		t.Fatalf("stub holds %d members", len(ids))
	}
	at, ok := o.at[ids[0]]
	run, i, j := o.runs[at[0]], at[1], at[1]+len(ids)
	if !ok || j > len(run.members) {
		t.Fatalf("stub %v is not inside one eager fold", ids)
	}
	want := map[string]string{"data-stub": "1", "data-first": ids[0], "data-last": ids[len(ids)-1], "data-count": strconv.Itoa(len(ids)),
		"data-from": run.members[i].clock, "data-to": run.members[j-1].clock, "data-preview": ""}
	var members, items, routes []string
	logs := 0
	for _, m := range run.members[i:j] {
		members, routes, items = append(members, m.id), append(routes, m.route), append(items, m.items...)
		if m.log {
			logs++
		}
	}
	want["data-entries"], want["data-routes"], want["data-items"] = strings.Join(members, " "), strings.Join(routes, " "), strings.Join(items, " ")
	want["data-log-count"] = strconv.Itoa(logs)
	eager, bodies := run.fold(i, j), run.bodies(i, j)
	if preview := stubPreview.FindStringSubmatch(eager); preview != nil {
		want["data-preview"] = html.UnescapeString(preview[1])
	}
	if !maps.Equal(attrs, want) {
		t.Fatalf("stub attributes\n got %v\nwant %v", attrs, want)
	}
	if strings.Count(eager, bodies) != 1 || row[:tag[2]]+row[tag[3]:] != strings.Replace(eager, bodies, "", 1) {
		t.Fatalf("stub %s..%s is not its eager row without members:\n%.900s", ids[0], ids[len(ids)-1], row)
	}
	return stubPart{run: at[0], i: i, j: j, attrs: attrs}
}

// expand reads members i..j-1 of a run through the expansion path.
func (o *stubOracle) expand(t *testing.T, b *BoardDB, in ViewInput, run, i, j int) {
	t.Helper()
	first, last := folderNumber(o.runs[run].members[i].id, "e"), folderNumber(o.runs[run].members[j-1].id, "e")
	rows, _, _, err := b.TopicFoldRange("t", first, last)
	if err != nil || rows == nil {
		t.Fatalf("fold e%d..e%d refused: %v", first, last, err)
	}
	got, err := RenderRangeRows(rows, in, "en")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != o.runs[run].bodies(i, j) {
		t.Fatalf("fold e%d..e%d differs from its eager members:\n%.900s", first, last, got)
	}
	if *rows.FirstSeq != first || *rows.LastSeq != last || rows.Remaining != slices.Index(o.raw, first) {
		t.Fatalf("fold e%d..e%d envelope %d..%d remaining %d", first, last, *rows.FirstSeq, *rows.LastSeq, rows.Remaining)
	}
}

// walk pages from cursor to the end of history and returns the pages' parts,
// oldest first. It proves raw cursor continuity, the unit limit, that a run is
// cut only by a cap, and that every stub expands to its own members.
func (o *stubOracle) walk(t *testing.T, b *BoardDB, in ViewInput, cursor, limit int, before bool) [][]stubPart {
	t.Helper()
	rest := slices.DeleteFunc(slices.Clone(o.raw), func(n int) bool { return before && n >= cursor || !before && n <= cursor })
	var pages [][]stubPart
	var prev *stubPart
	prevRaw := 0
	for {
		rows, _, _, err := b.TopicRangeStubs("t", cursor, limit, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(rest) == 0 {
			if rows.FirstSeq != nil || rows.LastSeq != nil || rows.Remaining != 0 {
				t.Fatalf("page past the end: %+v", rows)
			}
			return pages
		}
		raw := len(rows.projection.topics[0].Entries)
		if raw == 0 || raw > min(len(rest), rangeScanBudget) {
			t.Fatalf("page holds %d raw rows of %d", raw, len(rest))
		}
		span := rest[:raw]
		if before {
			span, rest = rest[len(rest)-raw:], rest[:len(rest)-raw]
		} else {
			rest = rest[raw:]
		}
		if *rows.FirstSeq != span[0] || *rows.LastSeq != span[raw-1] || rows.Remaining != len(rest) {
			t.Fatalf("page e%d..e%d remaining %d, want e%d..e%d remaining %d", *rows.FirstSeq, *rows.LastSeq, rows.Remaining, span[0], span[raw-1], len(rest))
		}
		markup, err := RenderRangeRows(rows, in, "en")
		if err != nil {
			t.Fatal(err)
		}
		var page []stubPart
		units := 0
		for n, row := range strings.Split(string(markup), stubRowOpen) {
			if n == 0 {
				if row != "" {
					t.Fatalf("markup outside rows: %.200s", row)
				}
				continue
			}
			part := o.checkRow(t, stubRowOpen+row)
			page = append(page, part)
			if !strings.HasPrefix(o.runs[part.run].key, "item-") {
				units++
			}
		}
		if units > limit || units < limit && len(rest) > 0 && raw < rangeScanBudget {
			t.Fatalf("page of limit %d has %d units, %d raw rows and %d left", limit, units, raw, len(rest))
		}
		for n := range page {
			part := page[n]
			if before {
				part = page[len(page)-1-n]
			}
			if prev != nil && prev.run == part.run {
				joined := prev.j == part.i
				if before {
					joined = part.j == prev.i
				}
				if !joined || prev.j-prev.i < foldStubMax && (n > 0 || prevRaw < rangeScanBudget) {
					t.Fatalf("run %d cut without reaching a cap: %d..%d then %d..%d", part.run, prev.i, prev.j, part.i, part.j)
				}
			}
			if part.attrs != nil {
				o.expand(t, b, in, part.run, part.i, part.j)
			}
			prev = &part
		}
		prevRaw = raw
		if before {
			pages, cursor = append([][]stubPart{page}, pages...), span[0]
		} else {
			pages, cursor = append(pages, page), span[raw-1]
		}
	}
}

func (o *stubOracle) partKeys(pages [][]stubPart) []string {
	var out []string
	for _, page := range pages {
		for _, part := range page {
			if part.attrs == nil {
				out = append(out, o.runs[part.run].key)
			} else {
				out = append(out, strings.Fields(part.attrs["data-entries"])...)
			}
		}
	}
	return out
}

func openStubBoard(t *testing.T, s State, resident bool, opts BoardDBOptions) *BoardDB {
	t.Helper()
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, opts)
	if resident {
		b.Snapshot()
	}
	return b
}

// The fixture must really hold the cases the walks below claim to cover.
func TestTopicRangeStubFixtureCoversEveryBoundary(t *testing.T) {
	s := foldStubBoard()
	o := newStubOracle(t, &s, "t", ViewInput{ReplyID: "fixture", Location: time.UTC})
	var headers, dated, undated, coalesced, eventless, kept int
	for _, run := range o.runs {
		if len(run.members) == 0 {
			if run.key == "item-8" {
				eventless++
			} else {
				kept++
			}
		} else if strings.Contains(run.html, `class="owner-input"`) {
			headers++
		}
		for _, m := range run.members {
			if m.route[0] == '0' {
				undated++
			} else {
				dated++
			}
			if slices.Equal(m.items, []string{"item-1", "item-2"}) {
				coalesced++
			}
			if slices.Contains(m.items, "item-3") || slices.Contains(m.items, "item-10") {
				t.Fatalf("open ask anchored inside a fold: %+v", m)
			}
		}
	}
	// Single rows: two panel versions, the plain reply and the unknown role.
	if headers != 4 || dated < 30 || undated != 2 || coalesced != 1 || eventless != 1 || kept != 4 {
		t.Fatalf("headers=%d dated=%d undated=%d coalesced=%d eventless=%d kept=%d", headers, dated, undated, coalesced, eventless, kept)
	}
	// After the second panel version, the contiguous foldable tail (tail logs,
	// latest log, and trailing system batches) coalesces into one live run.
	n := len(o.runs)
	if len(o.runs[n-2].members) != 0 || len(o.runs[n-1].members) != 14 {
		t.Fatalf("tail runs after panel: prev=%d last=%d", len(o.runs[n-2].members), len(o.runs[n-1].members))
	}
}

func TestTopicRangeStubWalksConserveHistory(t *testing.T) {
	s := foldStubBoard()
	for _, loc := range []*time.Location{time.UTC, time.FixedZone("KST", 9*3600), time.FixedZone("NST", -(3*3600 + 1800))} {
		in := ViewInput{ReplyID: "fixture", Location: loc}
		o := newStubOracle(t, &s, "t", in)
		for _, resident := range []bool{false, true} {
			b := openStubBoard(t, s, resident, BoardDBOptions{})
			for _, limit := range []int{1, 2, 3, 7, 50, 200} {
				for _, before := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/resident=%t/limit=%d/before=%t", loc, resident, limit, before), func(t *testing.T) {
						cursor := 0
						if before {
							cursor = s.EntrySeq + 1
						}
						if got := o.partKeys(o.walk(t, b, in, cursor, limit, before)); !slices.Equal(got, o.keys()) {
							t.Fatalf("walk lost or repeated rows\n got %v\nwant %v", got, o.keys())
						}
					})
				}
			}
			if !resident && b.full {
				t.Fatal("stub reads loaded the full history")
			}
		}
	}
}

// Any cursor, also one between two stored entries or inside a run, splits
// history into two walks that together hold every row once.
func TestTopicRangeStubArbitraryCutsConserveHistory(t *testing.T) {
	s := foldStubBoard()
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	o := newStubOracle(t, &s, "t", in)
	b := openStubBoard(t, s, true, BoardDBOptions{})
	for cursor := 1; cursor <= s.EntrySeq+1; cursor++ {
		older, newer := o.walk(t, b, in, cursor, 3, true), o.walk(t, b, in, cursor-1, 3, false)
		if got := o.partKeys(append(older, newer...)); !slices.Equal(got, o.keys()) {
			t.Fatalf("cut at %d lost or repeated rows\n got %v\nwant %v", cursor, got, o.keys())
		}
	}
}

func TestTopicRangeStubMemberCapAndScanBudget(t *testing.T) {
	dense := func(n int) []int { return make([]int, n) }
	sparse := dense(foldStubMax)
	for i := range sparse {
		sparse[i] = 2
	}
	for _, test := range []struct {
		name          string
		hidden        []int
		limit         int
		before, after string // stub member counts, pages separated by "|"
	}{
		{"sparse-200", sparse, 1, "200", "200|1"},
		{"one-over-the-cap", dense(foldStubMax + 1), 1, "1|200", "200|1|1"},
		{"dense-scan-budget", dense(1000), 200, "200|200 200 200 200", "200 200 200 200|200 1"},
		{"dense-unit-limit", dense(1000), 2, "200|200 200|200 200", "200 200|200 200|200 1"},
		{"raw-800", []int{rangeScanBudget - 2, 0}, 1, "2", "2|1"},
		{"raw-801", []int{rangeScanBudget - 1, 0}, 1, "1|1", "1|1|1"},
	} {
		s, live := longStubBoard(test.hidden)
		in := ViewInput{Location: time.UTC}
		o := newStubOracle(t, &s, "t", in)
		if len(o.runs) != 2 || len(o.runs[0].members) != len(test.hidden) {
			t.Fatalf("%s: fixture is not one run and a live row", test.name)
		}
		for _, resident := range []bool{false, true} {
			var seen displayObserver
			b := openStubBoard(t, s, resident, seen.options())
			for _, before := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/resident=%t/before=%t", test.name, resident, before), func(t *testing.T) {
					cursor, want := 0, test.after
					if before {
						cursor, want = live, test.before
					}
					var shape []string
					for _, page := range o.walk(t, b, in, cursor, test.limit, before) {
						var counts []string
						for _, part := range page {
							counts = append(counts, part.attrs["data-count"])
						}
						shape = append(shape, strings.Join(counts, " "))
					}
					if got := strings.Join(shape, "|"); got != want {
						t.Fatalf("stub members %q, want %q", got, want)
					}
				})
			}
			if !resident && seen.count("entries-full-load") != 0 {
				t.Fatalf("%s: stub reads loaded the full history", test.name)
			}
		}
	}
}

func TestTopicRangeStubReadsStayWithinScanBudget(t *testing.T) {
	s, live := longStubBoard(make([]int, 1000))
	for _, resident := range []bool{false, true} {
		var seen displayObserver
		b := openStubBoard(t, s, resident, seen.options())
		start := seen.readRows()
		rows, _, _, err := b.TopicRangeStubs("t", live, RangeLimitMax, true)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(rows.projection.topics[0].Entries); n != rangeScanBudget || rows.Remaining != 200 {
			t.Fatalf("page holds %d raw rows, %d remain", n, rows.Remaining)
		}
		seen.mu.Lock()
		decoded := seen.rows["entry-range-read"]
		seen.mu.Unlock()
		if want := map[bool]int{false: rangeScanBudget, true: 0}[resident]; decoded != want {
			t.Fatalf("resident=%t decoded %d raw rows, want %d", resident, decoded, want)
		}
		if resident && seen.readRows() != start {
			t.Fatal("resident stub read used SQLite")
		}
	}
}

func TestTopicRangeStubEmptyEnvelope(t *testing.T) {
	s := foldStubBoard()
	b := openStubBoard(t, s, false, BoardDBOptions{})
	for _, test := range []struct {
		topic  string
		cursor int
		before bool
	}{{"absent", 100, true}, {"t", 0, true}, {"t", 1, true}, {"t", s.EntrySeq, false}} {
		rows, _, _, err := b.TopicRangeStubs(test.topic, test.cursor, 50, test.before)
		if err != nil || rows == nil || rows.FirstSeq != nil || rows.LastSeq != nil || rows.Remaining != 0 {
			t.Fatalf("%+v => %+v %v", test, rows, err)
		}
		if markup, err := RenderRangeRows(rows, ViewInput{}, "en"); err != nil || markup != "" {
			t.Fatalf("%+v rendered %q %v", test, markup, err)
		}
	}
}

// Every pair of entry numbers on the board either names members of one run,
// and expands to exactly those, or is refused without an error. That covers
// hidden, foreign, missing and unfolded ends, and rows, owner headers and live
// edges between two valid ends.
func TestTopicRangeFoldAcceptsExactlyOneRun(t *testing.T) {
	s := foldStubBoard()
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	o := newStubOracle(t, &s, "t", in)
	b := openStubBoard(t, s, true, BoardDBOptions{})
	accepted, refused := 0, 0
	for first := -1; first <= s.EntrySeq+1; first++ {
		for last := first - 1; last <= s.EntrySeq+1; last++ {
			from, okFrom := o.at[fmt.Sprint("e", first)]
			to, okTo := o.at[fmt.Sprint("e", last)]
			if okFrom && okTo && last >= first && from[0] == to[0] && len(o.runs[from[0]].members) > 0 {
				accepted++
				o.expand(t, b, in, from[0], from[1], to[1]+1)
				continue
			}
			refused++
			if rows, _, _, err := b.TopicFoldRange("t", first, last); rows != nil || err != nil {
				t.Fatalf("e%d..e%d => %+v %v", first, last, rows, err)
			}
		}
	}
	t.Logf("accepted=%d refused=%d", accepted, refused)
	if accepted < len(o.keys()) || refused < accepted {
		t.Fatal("fixture exercised too few pairs")
	}
	for _, topic := range []string{"x", "absent"} {
		run := o.runs[slices.IndexFunc(o.runs, func(r stubRun) bool { return len(r.members) > 0 })]
		id := folderNumber(run.members[0].id, "e")
		if rows, _, _, err := b.TopicFoldRange(topic, id, id); rows != nil || err != nil {
			t.Fatalf("topic %s accepted another topic's entry: %+v %v", topic, rows, err)
		}
	}
	if markup, err := RenderRangeRows(nil, in, "en"); markup != "" || err != nil {
		t.Fatalf("refused fold rendered %q %v", markup, err)
	}
}

func TestTopicRangeFoldBounds(t *testing.T) {
	sparse := make([]int, foldStubMax)
	for i := range sparse {
		sparse[i] = 2
	}
	for _, test := range []struct {
		name    string
		hidden  []int
		ok      bool
		decoded int // raw rows a cold request may decode
	}{
		{"200-sparse-members", sparse, true, 3*foldStubMax - 2},
		{"201-members", make([]int, foldStubMax+1), false, foldStubMax + 1},
		{"800-raw-rows", []int{rangeScanBudget - 2, 0}, true, rangeScanBudget},
		{"801-raw-rows", []int{rangeScanBudget - 1, 0}, false, 0},
	} {
		for _, resident := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/resident=%t", test.name, resident), func(t *testing.T) {
				s, _ := longStubBoard(test.hidden)
				in := ViewInput{Location: time.UTC}
				o := newStubOracle(t, &s, "t", in)
				var seen displayObserver
				b := openStubBoard(t, s, resident, seen.options())
				members := o.runs[0].members
				first, last := folderNumber(members[0].id, "e"), folderNumber(members[len(members)-1].id, "e")
				if last-first <= foldStubMax {
					t.Fatal("fixture entry numbers are not sparse")
				}
				rows, _, _, err := b.TopicFoldRange("t", first, last)
				if err != nil || (rows != nil) != test.ok {
					t.Fatalf("rows=%v err=%v, want accepted=%t", rows, err, test.ok)
				}
				seen.mu.Lock()
				decoded := seen.rows["entry-range-read"]
				seen.mu.Unlock()
				if resident {
					test.decoded = 0
				}
				if decoded != test.decoded || !resident && seen.count("entries-full-load") != 0 {
					t.Fatalf("decoded %d raw rows, want %d", decoded, test.decoded)
				}
				if test.ok {
					o.expand(t, b, in, 0, 0, len(members))
				}
			})
		}
	}
}

func TestTopicRangeFoldClosedBoard(t *testing.T) {
	b := openStubBoard(t, foldStubBoard(), false, BoardDBOptions{})
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if rows, _, _, err := b.TopicFoldRange("t", 1, 2); rows != nil || err == nil {
		t.Fatal("closed board answered a fold")
	}
	if rows, _, _, err := b.TopicRangeStubs("t", 0, 1, false); rows != nil || err == nil {
		t.Fatal("closed board answered stubs")
	}
}

// Without the opt-in a page is the eager timeline, its fold tags carry only
// the two attributes older clients know, and stub or fold reads of the same
// board change neither those bytes nor the live page's.
func TestTopicRangeLegacyEagerBytes(t *testing.T) {
	s := foldStubBoard()
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	o := newStubOracle(t, &s, "t", in)
	eager := BuildView(&s, in)
	eager.Lang = "en"
	for _, resident := range []bool{false, true} {
		b := openStubBoard(t, s, resident, BoardDBOptions{})
		live := func() string {
			t.Helper()
			p, _, _, err := b.DisplayProjectionErr()
			if err != nil {
				t.Fatal(err)
			}
			lazy := in
			lazy.LazyHistory = true
			return render(t, BuildProjectedView(p, lazy))
		}
		page := func(cursor, limit int, before bool) string {
			t.Helper()
			rows, _, _, err := b.TopicRange("t", cursor, limit, before)
			if err != nil {
				t.Fatal(err)
			}
			markup, err := RenderRangeRows(rows, in, "en")
			if err != nil {
				t.Fatal(err)
			}
			if want := eagerRangeOracle(t, eager, "t", *rows.FirstSeq, *rows.LastSeq, rows.atStart); string(markup) != want {
				t.Fatalf("eager page cursor=%d limit=%d before=%t changed", cursor, limit, before)
			}
			return string(markup)
		}
		liveBytes := live()
		folds := 0
		for _, limit := range []int{1, 7, 50, 200} {
			for _, before := range []bool{false, true} {
				cursor := 0
				if before {
					cursor = s.EntrySeq + 1
				}
				first := page(cursor, limit, before)
				o.walk(t, b, in, cursor, limit, before)
				if page(cursor, limit, before) != first {
					t.Fatal("stub reads changed the eager answer")
				}
				for _, tag := range eagerFoldTag.FindAllString(first+liveBytes, -1) {
					folds++
					if m := plainFoldTag.FindStringSubmatch(tag); m == nil || m[1] != m[2] {
						t.Fatalf("eager fold tag changed: %s", tag)
					}
				}
			}
		}
		if folds == 0 || live() != liveBytes {
			t.Fatalf("live page changed, or no fold was compared (%d)", folds)
		}
	}
}
