package wsdashboard

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func fragmentCall(n int, id, parent string) wslive.RingRecord {
	return ringRecord(n, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: id, ParentID: parent, Name: "ws/fs.read", InBytes: 40, OutBytes: 80})})
}

func fragmentHistory(t *testing.T, ring []wslive.RingRecord) *keyedRows {
	t.Helper()
	raw := string(renderIdleHistory(t, ring, "en")[regionEntries].HTML)
	rows := splitEntryRows(raw)
	if rows == nil {
		t.Fatal("entries do not split")
	}
	want := make([]string, len(ring))
	for i, r := range ring {
		want[i] = r.Name
	}
	if !reflect.DeepEqual(rows.order, want) {
		t.Fatalf("ring order=%v want=%v", rows.order, want)
	}
	return rows
}

func TestDoFragmentsContiguous(t *testing.T) {
	ring := []wslive.RingRecord{fragmentCall(1, "do-7-1", "outer"), fragmentCall(2, "do-7-2", "outer"), fragmentCall(3, "do-7-3", "outer"),
		ringRecord(4, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "outer", Name: "ws/do"})})}
	rows := fragmentHistory(t, ring)
	group := ring[0].Name + ":do-7"
	first := rows.rows[ring[0].Name].HTML
	for _, want := range []string{`data-do-group="` + group + `"`, `data-do-frag="` + group + `"`, "3 calls", "0.3s", "&#43;90"} {
		if !strings.Contains(first, want) {
			t.Errorf("head missing %q: %s", want, first)
		}
	}
	for i, r := range ring {
		raw := rows.rows[r.Name].HTML
		if strings.Count(raw, "au-do-head") != map[bool]int{true: 1, false: 0}[i == 0] {
			t.Errorf("entry %d head: %s", i, raw)
		}
		id := []string{"do-7-1", "do-7-2", "do-7-3", "outer"}[i]
		if !strings.Contains(raw, `data-call="`+id+`"`) {
			t.Errorf("entry %d lost call %s", i, id)
		}
		if strings.Count(raw, `data-call="`+id+`"`) != 2 {
			t.Errorf("entry %d duplicate or missing call", i)
		} // row + inspector button
		if i == 3 {
			if !strings.Contains(raw, `class="au-do-group" data-do-id="`+group+`"`) {
				t.Errorf("outer unlinked: %s", raw)
			}
		} else if !strings.Contains(raw, `class="au-do-child" data-do-id="`+group+`"`) {
			t.Errorf("child unlinked: %s", raw)
		}
	}
}

func TestDoFragmentsSeparatorsAndIdentity(t *testing.T) {
	separators := []wslive.RingEntry{
		dashboardEffect("between"), {Kind: wslive.RingMail, Peer: "peer"}, {Kind: wslive.RingReply, Text: "between"},
		{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "other", Name: "Read"})},
		{Kind: wslive.RingWake}, {Kind: wslive.RingCard}, {Kind: wslive.RingUI}, {Kind: wslive.RingTurn},
		{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "do-8-1", ParentID: "different", Name: "Read"})},
	}
	for _, sep := range separators {
		for _, parent := range []string{"", "outer"} {
			t.Run(string(sep.Kind)+"/"+parent+"/"+doSeq(sepCallID(sep)), func(t *testing.T) {
				ring := []wslive.RingRecord{fragmentCall(1, "do-7-1", parent), ringRecord(2, sep), fragmentCall(3, "do-7-2", parent)}
				// Card/UI entries need their payload to render an entry. Verify chronology
				// through ConvEntry for those kinds; normal visible separators via HTML.
				cv := historyView(ring, "", PageContent{}, sessionLookup{}).Conversation
				if len(cv.Entries) != 3 {
					t.Fatal("entry lost")
				}
				var raw [2]string
				for j, i := range []int{0, 2} {
					raw[j] = renderNamed(t, "entry", cv.Entries[i])
				}
				first, last := ring[0].Name+":do-7", ring[2].Name+":do-7"
				group := first
				if parent == "" || sep.Kind == wslive.RingTurn {
					group = last
				}
				for j, key := range []string{first, last} {
					if strings.Count(raw[j], "au-do-head") != 1 || !strings.Contains(raw[j], `data-do-frag="`+key+`"`) {
						t.Errorf("fragment %d: %s", j, raw[j])
					}
				}
				if !strings.Contains(raw[1], `data-do-group="`+group+`"`) {
					t.Errorf("identity: %s", raw[1])
				}
				if sep.Kind != wslive.RingCard && sep.Kind != wslive.RingUI {
					fragmentHistory(t, ring)
				}
			})
		}
	}
}

func sepCallID(e wslive.RingEntry) string {
	if e.Tools != nil && len(e.Tools.Batches) > 0 && len(e.Tools.Batches[0].CallArgs) > 0 {
		return e.Tools.Batches[0].CallArgs[0].ID
	}
	return ""
}

func TestDoFragmentsUsageAndParentCompatibility(t *testing.T) {
	for _, parent := range []string{"", "outer", "different"} {
		t.Run(parent, func(t *testing.T) {
			ring := []wslive.RingRecord{fragmentCall(1, "do-7-1", "outer"),
				ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 0, Usage: &wslive.TokenUsage{Input: 10}}}),
				fragmentCall(3, "do-7-2", parent)}
			rows := fragmentHistory(t, ring)
			first, last := rows.rows[ring[0].Name].HTML, rows.rows[ring[2].Name].HTML
			if parent == "different" {
				if !strings.Contains(last, `data-do-group="`+ring[2].Name+`:do-7"`) {
					t.Fatal("incompatible parent merged")
				}
			} else if strings.Contains(last, "au-do-head") || !strings.Contains(first, "2 calls") {
				t.Fatalf("usage-only entry split compatible fragment: %s / %s", first, last)
			}
		})
	}
}

func TestDoFragmentHeadCacheAndWindow(t *testing.T) {
	ring := []wslive.RingRecord{fragmentCall(1, "do-7-1", "outer"), fragmentCall(2, "do-7-2", "outer"), fragmentCall(3, "do-7-3", "outer")}
	before := historyView(ring[:1], "", PageContent{}, sessionLookup{}).Conversation.Entries[0]
	after := historyView(ring, "", PageContent{}, sessionLookup{}).Conversation.Entries[0]
	if entryCacheKey(before) == entryCacheKey(after) {
		t.Fatal("suffix growth left head cache stale")
	}
	cache := newEntryCache()
	render := func(records []wslive.RingRecord) string {
		t.Helper()
		v := historyView(records, "", PageContent{}, sessionLookup{})
		result, err := renderSessionRegions(v, cache)
		if err != nil {
			t.Fatal(err)
		}
		return string(result[regionEntries].HTML)
	}
	render(ring[:1])
	if raw := render(ring); !strings.Contains(raw, "3 calls") {
		t.Fatal("cache reused old aggregate")
	}
	// A window may omit the head; facts still derive from the complete ring.
	cv := historyView(ring, "", PageContent{}, sessionLookup{}).Conversation
	if raw := renderNamed(t, "entry", cv.Entries[1]); strings.Contains(raw, "au-do-head") {
		t.Fatal("window synthesized continuation head")
	}
	changed := after
	changed.DoOuter = map[string]string{"outer": "another"}
	if entryCacheKey(changed) == entryCacheKey(after) {
		t.Fatal("outer identity missing from cache")
	}
}

func TestDoFragmentsSeparatedOuter(t *testing.T) {
	ring := []wslive.RingRecord{fragmentCall(1, "do-7-1", "outer"), ringRecord(2, dashboardEffect("between")),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "outer", Name: "ws/do"})})}
	rows := fragmentHistory(t, ring)
	outer := rows.rows[ring[2].Name].HTML
	if strings.Contains(outer, "au-do-head") || strings.Contains(outer, `data-call="do-7-1"`) || !strings.Contains(outer, `class="au-do-group" data-do-id="`+ring[0].Name+`:do-7"`) {
		t.Fatalf("outer moved or unlinked: %s", outer)
	}
}

func TestDoFragmentsLearnParentAndScopeOuter(t *testing.T) {
	ring := []wslive.RingRecord{
		fragmentCall(1, "do-7-1", "outer"),
		ringRecord(2, dashboardEffect("separator")),
		fragmentCall(3, "do-7-2", ""),
		fragmentCall(4, "do-7-3", ""),
		fragmentCall(5, "do-7-4", "outer"),
		ringRecord(6, wslive.RingEntry{Kind: wslive.RingTurn}),
		ringRecord(7, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "outer", Name: "ws/do"})}),
	}
	rows := fragmentHistory(t, ring)
	group := ring[0].Name + ":do-7"
	for _, i := range []int{2, 3, 4} {
		raw := rows.rows[ring[i].Name].HTML
		if !strings.Contains(raw, `data-do-id="`+group+`"`) {
			t.Errorf("late parent did not resolve entry %d: %s", i, raw)
		}
	}
	if raw := rows.rows[ring[2].Name].HTML; !strings.Contains(raw, "3 calls") || !strings.Contains(raw, `data-do-parent="outer"`) {
		t.Errorf("head missing suffix facts: %s", raw)
	}
	if raw := rows.rows[ring[6].Name].HTML; strings.Contains(raw, "au-do-group") {
		t.Errorf("outer linked across turn: %s", raw)
	}
}

func TestDoFragmentsHistoricalSummaryContinuation(t *testing.T) {
	summary := func(ids ...string) *wslive.ToolSummary {
		calls := make([]wslive.ToolCallArgs, 0, len(ids))
		for _, id := range ids {
			calls = append(calls, wslive.ToolCallArgs{ID: id, ParentID: "outer", Name: "ws/fs.read", InBytes: 40})
		}
		return flatSummary(calls...)
	}
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingTools, Tools: summary("do-7-1", "do-7-2")}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: summary("do-7-3", "do-7-4")}),
	}
	rows := fragmentHistory(t, ring)
	if raw := rows.rows[ring[0].Name].HTML; strings.Count(raw, "au-do-head") != 1 || !strings.Contains(raw, "4 calls") || !strings.Contains(raw, `data-do-frag="`+ring[0].Name+`:do-7"`) {
		t.Errorf("head: %s", raw)
	}
	if raw := rows.rows[ring[1].Name].HTML; strings.Contains(raw, "au-do-head") || strings.Count(raw, `class="au-do-child"`) != 2 {
		t.Errorf("continuation: %s", raw)
	}
}
