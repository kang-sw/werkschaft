package mcp

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func biSnapshotJSON(t *testing.T, snap *boardIndexSnapshot) string {
	t.Helper()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 4096 || !utf8.ValidString(string(raw)) {
		t.Fatalf("snapshot JSON = %d bytes, want <=4096 valid UTF-8: %.200s", len(raw), raw)
	}
	return string(raw)
}

func biAssertBounded(t *testing.T, index wswhiteboard.BoardIndex, touched map[string]bool, readTool string) *boardIndexSnapshot {
	t.Helper()
	snap := executeBoardIndex(index, touched)
	biSnapshotJSON(t, snap)
	txt := snap.text()
	if !strings.HasPrefix(txt, "\nboard_index:\n") || len(txt) > 4096 || !utf8.ValidString(txt) {
		t.Fatalf("text() = %d bytes valid=%v prefix %.40q", len(txt), utf8.ValidString(txt), txt)
	}
	restored := renderBoardIndex(index, readTool)
	escaped := wscompact.EscapeFramingCloseTags(restored)
	if len(escaped) > 4096 || !utf8.ValidString(escaped) {
		t.Fatalf("escaped restore = %d bytes valid=%v", len(escaped), utf8.ValidString(escaped))
	}
	if restored != "" && !strings.HasPrefix(restored, "\n### Whiteboard topics\n") {
		t.Fatalf("restore prefix = %.60q", restored)
	}
	return snap
}

func biMarker(s, label string) int {
	m := regexp.MustCompile(`\+(\d+) more ` + label).FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func biSmallIndex() wswhiteboard.BoardIndex {
	return wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "alpha", Title: "Alpha Topic", State: "researching",
			Panels:    []wswhiteboard.IndexPanel{{ID: "p1", Title: "First"}},
			OpenItems: []wswhiteboard.IndexItem{{ID: 1, Kind: "policy", Title: "Pick one"}}},
		{Topic: "beta", Title: "Beta", State: "open",
			Panels:    []wswhiteboard.IndexPanel{{ID: "p7", Title: "Beta panel"}},
			OpenItems: []wswhiteboard.IndexItem{{ID: 2, Kind: "check", Title: "Verify it"}}},
	}}
}

func TestBoardIndexExecuteGroupingTextAndRestore(t *testing.T) {
	t.Parallel()
	snap := biAssertBounded(t, biSmallIndex(), map[string]bool{"alpha": true}, "ws/whiteboard.explore")
	if len(snap.Touched) != 1 || snap.Touched[0].Topic != "alpha" || snap.Touched[0].Title != "Alpha Topic" ||
		snap.Touched[0].State != "researching" || len(snap.Touched[0].Panels) != 1 || snap.Touched[0].Panels[0].ID != "p1" ||
		len(snap.Touched[0].OpenItems) != 1 || snap.Touched[0].OpenItems[0].ID != 1 || snap.Touched[0].OpenItems[0].Kind != "policy" {
		t.Fatalf("touched = %+v", snap.Touched)
	}
	if len(snap.OtherOpen) != 1 || snap.OtherOpen[0].Topic != "beta" || len(snap.OtherOpen[0].OpenItemIDs) != 1 || snap.OtherOpen[0].OpenItemIDs[0] != 2 {
		t.Fatalf("other_open = %+v", snap.OtherOpen)
	}
	wantText := "\nboard_index:\n" +
		"- alpha [researching] (touched) Alpha Topic panels=p1=First items=(01)policy:Pick one\n" +
		"- beta [open] (other) Beta items=(02)\n"
	if got := snap.text(); got != wantText {
		t.Fatalf("text =\n%q\nwant\n%q", got, wantText)
	}
	wantRestore := "\n### Whiteboard topics\n" +
		"- alpha [researching] Alpha Topic panels=p1=First items=(01)policy:Pick one\n" +
		"- beta [open] Beta panels=p7=Beta panel items=(02)check:Verify it\n"
	if got := renderBoardIndex(biSmallIndex(), "ws/whiteboard.explore"); got != wantRestore {
		t.Fatalf("restore =\n%q\nwant\n%q", got, wantRestore)
	}
}

func TestBoardIndexAgentCodecs(t *testing.T) {
	t.Parallel()
	idx := biSmallIndex()
	touched := map[string]bool{"alpha": true}
	plain := biSnapshotJSON(t, executeBoardIndex(idx, touched))
	if strings.Contains(plain, "agents") {
		t.Fatalf("unlinked index gained agent fields: %s", plain)
	}
	idx.Topics[0].Agents = []wswhiteboard.IndexAgent{{ReplyID: "a", Role: "code review"}, {ReplyID: "b"}}
	idx.Topics[1].Agents = []wswhiteboard.IndexAgent{{ReplyID: "c", Role: "design"}}
	idx.Topics[1].OmittedAgents = 7
	snap := biAssertBounded(t, idx, touched, "ws")
	raw := biSnapshotJSON(t, snap)
	const field = `,"agents":[{"id":"id:a","role":"code review"},{"id":"id:b"}]`
	if strings.Replace(raw, field, "", 1) != plain {
		t.Fatalf("unexpected JSON link fields: %s", raw)
	}
	const segment = " agents=id:a=code review,id:b\n"
	if text := snap.text(); !strings.Contains(text, segment) || strings.Count(text, "agents") != 1 {
		t.Fatalf("unexpected link text: %s", text)
	}
	if restored := renderBoardIndex(idx, "ws"); !strings.Contains(restored, segment) ||
		!strings.Contains(restored, " agents=id:c=design +7 more agents\n") {
		t.Fatalf("unexpected restored links: %s", restored)
	}
	// A reader from before the link fields still sees the same topic and item.
	var legacy struct {
		Touched []struct {
			Topic     string
			OpenItems []boardIndexItem `json:"open_items"`
		}
	}
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil || len(legacy.Touched) != 1 ||
		legacy.Touched[0].Topic != "alpha" || !slices.Equal(legacy.Touched[0].OpenItems, snap.Touched[0].OpenItems) {
		t.Fatalf("legacy reader: %+v, %v", legacy, err)
	}
}

func TestBoardIndexAgentBudget(t *testing.T) {
	t.Parallel()
	idx := biSmallIndex()
	idx.Topics = idx.Topics[:1]
	first := &idx.Topics[0]
	first.OmittedAgents = 11
	for i := 0; i < 250; i++ {
		first.Agents = append(first.Agents, wswhiteboard.IndexAgent{
			ReplyID: fmt.Sprintf("child%03d", i), Role: "界<&</session>",
		})
	}
	total := len(first.Agents) + first.OmittedAgents
	touched := map[string]bool{"alpha": true}
	snap := biAssertBounded(t, idx, touched, "ws")
	got := indexTopicByStem(t, snap.Touched, "alpha")
	if len(got.Panels) != 1 || len(got.OpenItems) != 1 || len(got.Agents) == 0 ||
		got.OmittedAgents <= first.OmittedAgents || len(got.Agents)+got.OmittedAgents != total {
		t.Fatalf("links displaced higher-priority details or lost omissions: %+v", got)
	}
	for i, a := range got.Agents {
		if a.ID != "id:"+first.Agents[i].ReplyID || a.Role != first.Agents[i].Role {
			t.Fatalf("wrong link %d: %+v", i, a)
		}
	}
	restore := renderBoardIndex(idx, "ws")
	for _, text := range []string{snap.text(), restore} {
		kept := strings.Count(text, "id:child")
		if kept == 0 || kept >= len(first.Agents) || kept+biMarker(text, "agents") != total || !strings.Contains(text, " panels=p1=First items=(01)policy:Pick one agents=id:child000=") {
			t.Fatalf("wrong text link priority/omissions: %.180s", text)
		}
	}
	again := executeBoardIndex(idx, touched)
	if biSnapshotJSON(t, again) != biSnapshotJSON(t, snap) || again.text() != snap.text() || renderBoardIndex(idx, "ws") != restore {
		t.Fatal("repeated linked index changed")
	}
}

func TestBoardIndexExecuteEmpty(t *testing.T) {
	t.Parallel()
	for _, touched := range []map[string]bool{nil, {}} {
		snap := executeBoardIndex(wswhiteboard.BoardIndex{}, touched)
		if snap.Touched == nil || len(snap.Touched) != 0 {
			t.Fatalf("touched = %#v, want non-nil empty", snap.Touched)
		}
		if got := biSnapshotJSON(t, snap); got != `{"touched":[]}` {
			t.Fatalf("empty JSON = %s", got)
		}
		if got := snap.text(); got != "\nboard_index:\n" {
			t.Fatalf("empty text = %q", got)
		}
		if got := renderBoardIndex(wswhiteboard.BoardIndex{}, "ws/whiteboard.explore"); got != "" {
			t.Fatalf("empty restore = %q, want no section", got)
		}
	}
	var nilSnap *boardIndexSnapshot
	if got := nilSnap.text(); got != "\nboard_index:\n" {
		t.Fatalf("nil text = %q", got)
	}
	// An omitted-only board still renders its restore tail.
	idx := wswhiteboard.BoardIndex{OmittedTopics: 3}
	got := renderBoardIndex(idx, "ws/whiteboard.explore")
	if want := "\n### Whiteboard topics\n+3 more open topics — call ws/whiteboard.explore\n"; got != want {
		t.Fatalf("omitted-only restore = %q, want %q", got, want)
	}
}

func TestBoardIndexGroupingOrderLabelAndClosed(t *testing.T) {
	t.Parallel()
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "other1", Title: "Other One", State: "open"},
		{Topic: "alpha", Title: "Alpha Topic", State: "researching"},
		{Topic: "other2", Title: "Other Two", State: "open"},
		{Topic: "closedone", Title: "Closed One", State: "closed"},
	}}
	snap := executeBoardIndex(idx, map[string]bool{"Alpha Topic": true, "closedone": true})
	var touchedStems, otherStems []string
	for _, tp := range snap.Touched {
		touchedStems = append(touchedStems, tp.Topic)
	}
	for _, tp := range snap.OtherOpen {
		otherStems = append(otherStems, tp.Topic)
	}
	if fmt.Sprint(touchedStems) != "[alpha closedone]" || fmt.Sprint(otherStems) != "[other1 other2]" {
		t.Fatalf("grouping touched=%v other=%v", touchedStems, otherStems)
	}
	if len(snap.Touched) != 2 || snap.Touched[1].State != "closed" {
		t.Fatalf("closed touched = %+v", snap.Touched)
	}
	// A touched key equal to a stem wins over another topic's label.
	idx2 := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "alpha", Title: "Alpha", State: "open"},
		{Topic: "beta", Title: "alpha", State: "open"},
	}}
	snap2 := executeBoardIndex(idx2, map[string]bool{"alpha": true})
	if len(snap2.Touched) != 1 || snap2.Touched[0].Topic != "alpha" {
		t.Fatalf("stem-priority grouping = %+v / %+v", snap2.Touched, snap2.OtherOpen)
	}
}

func TestBoardIndexRepeatedSpaceKeysAndLabels(t *testing.T) {
	t.Parallel()
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "alpha  beta", Title: "Alpha  Beta", State: "open",
			OpenItems: []wswhiteboard.IndexItem{{ID: 2, Kind: "check", Title: "Verify"}}},
		{Topic: "gamma", Title: "Gamma  Label", State: "open"},
		{Topic: "delta", Title: "Delta\nTitle  X", State: "open"},
	}}
	// Raw keys keep their repeated spaces: the double-space stem and the
	// double-space label alias both count as touched, while the
	// single-space spelling does not.
	snap := biAssertBounded(t, idx, map[string]bool{"alpha  beta": true, "Gamma  Label": true}, "ws/whiteboard.explore")
	if len(snap.Touched) != 2 || snap.Touched[0].Topic != "alpha  beta" || snap.Touched[1].Topic != "gamma" ||
		len(snap.OtherOpen) != 1 || snap.OtherOpen[0].Topic != "delta" {
		t.Fatalf("repeated-space grouping = touched=%+v other=%+v", snap.Touched, snap.OtherOpen)
	}
	raw := biSnapshotJSON(t, snap)
	if !strings.Contains(raw, `"topic":"alpha  beta"`) || !strings.Contains(raw, `"title":"Delta Title  X"`) {
		t.Fatalf("JSON lost raw spacing: %s", raw)
	}
	// Execute text: one line per topic, group-tagged, canonical IDs, and
	// only the newline in delta's title replaced (its double space stays).
	wantText := "\nboard_index:\n" +
		"- alpha  beta [open] (touched) Alpha  Beta items=(02)check:Verify\n" +
		"- gamma [open] (touched) Gamma  Label\n" +
		"- delta [open] (other) Delta Title  X\n"
	if got := snap.text(); got != wantText {
		t.Fatalf("text =\n%q\nwant\n%q", got, wantText)
	}
	// Restore text carries no group tags.
	if restored := renderBoardIndex(idx, "ws/whiteboard.explore"); strings.Contains(restored, "(touched)") || strings.Contains(restored, "(other)") {
		t.Fatalf("restore leaked execute group tags: %q", restored)
	}
	snap2 := executeBoardIndex(idx, map[string]bool{"Gamma Label": true})
	if len(snap2.Touched) != 0 || len(snap2.OtherOpen) != 3 {
		t.Fatalf("single-space alias matched gamma: touched=%+v other=%+v", snap2.Touched, snap2.OtherOpen)
	}
}

func TestBoardIndexOmittedCountsCarriedThrough(t *testing.T) {
	t.Parallel()
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "alpha", Title: "Alpha", State: "open", OmittedPanels: 5, OmittedOpenItems: 4,
			Panels:    []wswhiteboard.IndexPanel{{ID: "p1", Title: "One"}, {ID: "p2", Title: "Two"}},
			OpenItems: []wswhiteboard.IndexItem{{ID: 1, Kind: "policy", Title: "Ask"}}},
		{Topic: "beta", Title: "Beta", State: "open", OmittedOpenItems: 3,
			OpenItems: []wswhiteboard.IndexItem{{ID: 2, Kind: "check", Title: "A"}, {ID: 3, Kind: "check", Title: "B"}}},
	}}
	snap := biAssertBounded(t, idx, map[string]bool{"alpha": true}, "ws/whiteboard.explore")
	tp := snap.Touched[0]
	if tp.OmittedPanels != 5 || tp.OmittedOpenItems != 4 || len(tp.Panels) != 2 || len(tp.OpenItems) != 1 {
		t.Fatalf("touched omissions = %+v", tp)
	}
	other := snap.OtherOpen[0]
	if other.OmittedOpenItems != 3 || len(other.OpenItemIDs) != 2 {
		t.Fatalf("other omissions = %+v", other)
	}
	txt := snap.text()
	if biMarker(txt, "panels") != 5 || biMarker(txt, "open items") != 4 {
		t.Fatalf("text markers: %q", txt)
	}
	restored := renderBoardIndex(idx, "ws/whiteboard.explore")
	if biMarker(restored, "panels") != 5 || biMarker(restored, "open items") != 4 {
		t.Fatalf("restore markers: %q", restored)
	}
	raw := biSnapshotJSON(t, snap)
	if !strings.Contains(raw, `"omitted_panels":5`) || !strings.Contains(raw, `"omitted_open_items":4`) || !strings.Contains(raw, `"omitted_open_items":3`) {
		t.Fatalf("JSON omission fields: %s", raw)
	}
}

func TestBoardIndexEscapingMultibyteBounded(t *testing.T) {
	t.Parallel()
	esc := strings.Repeat("界<>&\"\\\u2028", 400)
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "esc", Title: "T" + esc, State: "open",
			Panels:    []wswhiteboard.IndexPanel{{ID: "p<1", Title: esc}},
			OpenItems: []wswhiteboard.IndexItem{{ID: 9, Kind: "pol&icy", Title: esc}}},
		{Topic: "plain", Title: strings.Repeat("가", 2000), State: "open"},
	}}
	snap := biAssertBounded(t, idx, map[string]bool{"esc": true}, "ws/whiteboard.explore")
	raw := biSnapshotJSON(t, snap)
	if !strings.Contains(raw, `\u003c`) || !strings.Contains(raw, `\u0026`) {
		t.Fatalf("JSON HTML escaping missing: %.300s", raw)
	}
	if !json.Valid([]byte(raw)) {
		t.Fatalf("invalid JSON: %.300s", raw)
	}
}

func TestBoardIndexOversizedTitlesBounded(t *testing.T) {
	t.Parallel()
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "big1", Title: strings.Repeat("界", 3000), State: "open",
			Panels:    []wswhiteboard.IndexPanel{{ID: "p1", Title: strings.Repeat("x", 5000)}},
			OpenItems: []wswhiteboard.IndexItem{{ID: 1, Kind: "check", Title: strings.Repeat("가", 5000)}}},
		{Topic: "big2", Title: strings.Repeat("y", 5000), State: "open"},
	}}
	snap := biAssertBounded(t, idx, map[string]bool{"big1": true}, "ws/whiteboard.explore")
	if len(snap.Touched) != 1 || snap.Touched[0].Topic != "big1" || len(snap.OtherOpen) != 1 || snap.OtherOpen[0].Topic != "big2" {
		t.Fatalf("identities lost: touched=%+v other=%+v", snap.Touched, snap.OtherOpen)
	}
	for _, rep := range []string{snap.text(), renderBoardIndex(idx, "ws/whiteboard.explore")} {
		if strings.Count(rep, "\n- ") != 2 {
			t.Fatalf("want one line per topic: %q", rep)
		}
		if strings.Contains(rep, "\n") && strings.Count(rep, "\n") != strings.Count(rep, "\n- ")+2 {
			// heading line plus one newline per topic line (restore has no tail here)
			if !strings.HasSuffix(rep, "\n") {
				t.Fatalf("unterminated lines: %q", rep)
			}
		}
	}
}

func TestBoardIndexManyRowsNestedOmissions(t *testing.T) {
	t.Parallel()
	big := wswhiteboard.IndexTopic{Topic: "big", Title: "Big", State: "open", OmittedPanels: 3, OmittedOpenItems: 2}
	for i := 0; i < 200; i++ {
		big.Panels = append(big.Panels, wswhiteboard.IndexPanel{ID: fmt.Sprintf("p%03d", i), Title: strings.Repeat("panel-title-", 3)})
		big.OpenItems = append(big.OpenItems, wswhiteboard.IndexItem{ID: i + 1, Kind: "check", Title: strings.Repeat("item-title-", 3)})
	}
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{big}}
	for i := 0; i < 19; i++ {
		idx.Topics = append(idx.Topics, wswhiteboard.IndexTopic{Topic: fmt.Sprintf("t%02d", i), Title: "T", State: "open"})
	}
	snap := biAssertBounded(t, idx, map[string]bool{"big": true}, "ws/whiteboard.explore")
	if snap.OmittedTopics != 5 {
		t.Fatalf("omitted topics = %d, want 5 (20 input topics capped at 15)", snap.OmittedTopics)
	}
	tp := snap.Touched[0]
	if len(tp.Panels)+tp.OmittedPanels != 203 || len(tp.OpenItems)+tp.OmittedOpenItems != 202 {
		t.Fatalf("JSON kept+omitted panels %d+%d items %d+%d", len(tp.Panels), tp.OmittedPanels, len(tp.OpenItems), tp.OmittedOpenItems)
	}
	if tp.OmittedPanels == 0 || tp.OmittedOpenItems == 0 {
		t.Fatalf("expected nested omissions: %+v", tp)
	}
	txt := snap.text()
	if biMarker(txt, "topics") != 5 || biMarker(txt, "panels") != tp.OmittedPanels || biMarker(txt, "open items") != tp.OmittedOpenItems {
		t.Fatalf("text markers do not match JSON omissions: %q", txt)
	}
	restored := renderBoardIndex(idx, "ws/whiteboard.explore")
	if !strings.HasSuffix(restored, "+5 more open topics — call ws/whiteboard.explore\n") {
		t.Fatalf("restore tail: %q", restored)
	}
	panelHits := len(regexp.MustCompile(`p\d{3}=`).FindAllString(restored, -1))
	itemHits := len(regexp.MustCompile(`\(\d+\)check:`).FindAllString(restored, -1))
	if panelHits+biMarker(restored, "panels") != 203 || itemHits+biMarker(restored, "open items") != 202 {
		t.Fatalf("restore kept+omitted panels %d+%d items %d+%d", panelHits, biMarker(restored, "panels"), itemHits, biMarker(restored, "open items"))
	}
	if got := strings.Count(restored, "\n- "); got > 15 {
		t.Fatalf("restore topic lines = %d, want <=15", got)
	}
}

func TestBoardIndexOtherOpenItemIDsOmitted(t *testing.T) {
	t.Parallel()
	// Search a panel-title length whose kept panels fill the JSON budget
	// so the other topic's item IDs drop entirely; the omission count
	// must still be carried on the summary.
	found := false
	for length := 800; length < 1400 && !found; length++ {
		idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
			{Topic: "big", Title: "Big", State: "open",
				Panels: []wswhiteboard.IndexPanel{
					{ID: "p1", Title: strings.Repeat("x", length)},
					{ID: "p2", Title: strings.Repeat("x", length)},
					{ID: "p3", Title: strings.Repeat("x", length)},
					{ID: "p4", Title: strings.Repeat("x", length)},
					{ID: "p5", Title: strings.Repeat("x", length)},
				}},
			{Topic: "other", Title: "Other", State: "open", OmittedOpenItems: 2,
				OpenItems: []wswhiteboard.IndexItem{
					{ID: 1, Kind: "check", Title: "A"}, {ID: 2, Kind: "check", Title: "B"},
					{ID: 3, Kind: "check", Title: "C"}, {ID: 4, Kind: "check", Title: "D"},
					{ID: 5, Kind: "check", Title: "E"},
				}},
		}}
		snap := biAssertBounded(t, idx, map[string]bool{"big": true}, "ws/whiteboard.explore")
		other := snap.OtherOpen[0]
		if len(other.OpenItemIDs)+other.OmittedOpenItems != 7 {
			t.Fatalf("len=%d omitted=%d, want total 7", len(other.OpenItemIDs), other.OmittedOpenItems)
		}
		found = len(other.OpenItemIDs) == 0 && other.OmittedOpenItems == 7
	}
	if !found {
		t.Fatal("no panel length in range dropped every other_open item ID")
	}
}

func TestBoardIndexHeldKeys(t *testing.T) {
	t.Parallel()
	idx := biSmallIndex()
	idx.Topics[0].OpenItems[0].Held = true
	idx.Topics[1].OpenItems[0].Held = true
	snap := biAssertBounded(t, idx, map[string]bool{"alpha": true}, "ws/whiteboard.explore")
	raw := biSnapshotJSON(t, snap)
	if !strings.Contains(raw, `"held":true`) || !strings.Contains(raw, `"held_item_ids":[2]`) {
		t.Fatalf("held keys missing: %s", raw)
	}
	txt := snap.text()
	if !strings.Contains(txt, "(01)[held]policy:Pick one") || !strings.Contains(txt, "items=(02)[held]\n") {
		t.Fatalf("held markers missing:\n%s", txt)
	}
	// Unheld items carry neither key.
	plain := biSnapshotJSON(t, biAssertBounded(t, biSmallIndex(), map[string]bool{"alpha": true}, "ws/whiteboard.explore"))
	if strings.Contains(plain, "held") {
		t.Fatalf("unheld snapshot carries held keys: %s", plain)
	}
}

func TestBoardIndexHeldItemIDsBudgetExact(t *testing.T) {
	t.Parallel()
	// Sweep the touched panel size across the budget edge: the held keys
	// must be charged exactly, so every iteration stays within the cap
	// while some iteration keeps only part of the held IDs.
	partial := false
	for length := 800; length < 1400; length++ {
		idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
			{Topic: "big", Title: "Big", State: "open",
				Panels: []wswhiteboard.IndexPanel{
					{ID: "p1", Title: strings.Repeat("x", length)},
					{ID: "p2", Title: strings.Repeat("x", length)},
					{ID: "p3", Title: strings.Repeat("x", length)},
					{ID: "p4", Title: strings.Repeat("x", length)},
					{ID: "p5", Title: strings.Repeat("x", length)},
				},
				OpenItems: []wswhiteboard.IndexItem{{ID: 9, Kind: "policy", Title: "T", Held: true}}},
			{Topic: "other", Title: "Other", State: "open",
				OpenItems: []wswhiteboard.IndexItem{
					{ID: 1, Held: true}, {ID: 2}, {ID: 3, Held: true},
					{ID: 4, Held: true}, {ID: 5}, {ID: 6, Held: true},
				}},
		}}
		snap := biAssertBounded(t, idx, map[string]bool{"big": true}, "ws/whiteboard.explore")
		other := snap.OtherOpen[0]
		for _, id := range other.HeldItemIDs {
			if id%3 == 2 || !slices.Contains(other.OpenItemIDs, id) {
				t.Fatalf("length %d: held_item_ids %v not a held subset of open_item_ids %v", length, other.HeldItemIDs, other.OpenItemIDs)
			}
		}
		if n := len(other.HeldItemIDs); n > 0 && n < 4 {
			partial = true
		}
	}
	if !partial {
		t.Fatal("no panel length kept only part of the held item IDs")
	}
}

func TestBoardIndexFramingCloseTagsBounded(t *testing.T) {
	t.Parallel()
	taggy := strings.Repeat("x</session>y</ws-restore>z</Session >", 30)
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "taggy", Title: taggy + "</session", State: "open",
			Panels:    []wswhiteboard.IndexPanel{{ID: "p1", Title: taggy}, {ID: "p2", Title: "</"}},
			OpenItems: []wswhiteboard.IndexItem{{ID: 1, Kind: "check", Title: taggy + "</"}, {ID: 2, Kind: "check", Title: "</tool-call>"}}},
		{Topic: "next", Title: "</session>", State: "open"},
	}}
	snap := biAssertBounded(t, idx, map[string]bool{"taggy": true}, "ws/whiteboard.explore")
	restored := renderBoardIndex(idx, "ws/whiteboard.explore")
	if tp := snap.Touched[0]; len(tp.OpenItems)+tp.OmittedOpenItems != 2 || len(tp.Panels)+tp.OmittedPanels != 2 {
		t.Fatalf("small framing case changed totals: %+v", tp)
	}
	if !strings.Contains(restored, "</session>") {
		t.Fatalf("restore should carry raw titles (caller escapes): %q", restored)
	}
	// Many framing tags: the escaped expansion itself must fit.
	many := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "many", Title: strings.Repeat("</session>", 300), State: "open",
			Panels: []wswhiteboard.IndexPanel{{ID: "p1", Title: strings.Repeat("</session>", 300)}}},
	}}
	biAssertBounded(t, many, nil, "ws/whiteboard.explore")
}

func TestBoardIndexOversizedStemBounded(t *testing.T) {
	t.Parallel()
	longStem := strings.Repeat("界", 2000)
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: longStem, Title: "Long", State: "open"},
		{Topic: "small", Title: "Small", State: "open"},
	}}
	snap := biAssertBounded(t, idx, map[string]bool{longStem: true}, "ws/whiteboard.explore")
	// The oversized identity cannot fit even alone: dropped whole and
	// counted, while the small topic survives.
	if len(snap.Touched) != 0 || len(snap.OtherOpen) != 1 || snap.OtherOpen[0].Topic != "small" || snap.OmittedTopics != 1 {
		t.Fatalf("oversized stem omission = touched=%+v other=%+v omitted=%d", snap.Touched, snap.OtherOpen, snap.OmittedTopics)
	}
	restored := renderBoardIndex(idx, "ws/whiteboard.explore")
	if !strings.HasPrefix(restored, "\n### Whiteboard topics\n- small") || !strings.HasSuffix(restored, "+1 more open topics — call ws/whiteboard.explore\n") {
		t.Fatalf("restore oversized stem: %.120q", restored)
	}
	// Fifteen huge stems: identities alone exceed the budget, so whole
	// topics drop and are counted.
	var many []wswhiteboard.IndexTopic
	for i := 0; i < 15; i++ {
		many = append(many, wswhiteboard.IndexTopic{Topic: strings.Repeat("界", 500) + fmt.Sprint(i), Title: "T", State: "open"})
	}
	snap = biAssertBounded(t, wswhiteboard.BoardIndex{Topics: many}, nil, "ws/whiteboard.explore")
	if got := len(snap.Touched) + len(snap.OtherOpen); got >= 15 || snap.OmittedTopics != 15-got {
		t.Fatalf("kept=%d omitted=%d, want kept+omitted=15 with kept<15", got, snap.OmittedTopics)
	}
}

func TestBoardIndexRestoreReadToolForms(t *testing.T) {
	t.Parallel()
	idx := wswhiteboard.BoardIndex{Topics: []wswhiteboard.IndexTopic{
		{Topic: "one", Title: "One", State: "open"},
	}, OmittedTopics: 2}
	for tool, wantSuffix := range map[string]string{
		"ws/whiteboard.explore": "+2 more open topics — call ws/whiteboard.explore\n",
		"acme":                  "+2 more open topics — call acme/whiteboard.explore\n",
		"":                      "+2 more open topics — call ws/whiteboard.explore\n",
	} {
		if got := renderBoardIndex(idx, tool); !strings.HasSuffix(got, wantSuffix) {
			t.Fatalf("readTool %q suffix = %q, want %q", tool, got, wantSuffix)
		}
	}
}

func TestBoardIndexDeterministic(t *testing.T) {
	t.Parallel()
	idx := biSmallIndex()
	idx.Topics[0].OmittedPanels = 7
	touched := map[string]bool{"beta": true, "alpha": true, "ghost": true}
	first := biSnapshotJSON(t, executeBoardIndex(idx, touched))
	for i := 0; i < 3; i++ {
		if got := biSnapshotJSON(t, executeBoardIndex(idx, touched)); got != first {
			t.Fatalf("nondeterministic JSON")
		}
		if a, b := renderBoardIndex(idx, "ws"), renderBoardIndex(idx, "ws"); a != b {
			t.Fatalf("nondeterministic restore")
		}
	}
}
