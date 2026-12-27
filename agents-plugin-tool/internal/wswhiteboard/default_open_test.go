package wswhiteboard

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

var panelTagRE = regexp.MustCompile(`<details class="entry-panel[^"]*" data-key="entry:(e\d+)[^"]*"[^>]*>`)

// panelOpenTags maps each rendered panel card's entry ID to whether its
// details element defaults open.
func panelOpenTags(html string) map[string]bool {
	out := map[string]bool{}
	for _, m := range panelTagRE.FindAllStringSubmatch(html, -1) {
		out[m[1]] = strings.Contains(m[0], " open")
	}
	return out
}

// Every latest panel version of an open topic defaults open ((8291); (8406)
// supersedes the latest-three cap); a superseded version never auto-opens,
// and a closed topic opens none.
func TestDefaultOpenEveryLatestPanel(t *testing.T) {
	st := &State{}
	for i := 1; i <= 5; i++ {
		mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:panel name="n%d" title="panel %d">body %d</wb:panel><wb:log>after %d</wb:log></wb:topic>`, i, i, i, i))
	}
	mustApply(t, st, `<wb:topic name="t"><wb:panel name="n1" title="panel 1 again">body 1b</wb:panel></wb:topic>`)
	tv := topicView(t, st, LayoutFull, "t")
	var latest, historical int
	for _, page := range append([]EntryPage{tv.Stream}, tv.Older...) {
		for _, e := range pageEntries(page) {
			if e.Kind != EntryPanel {
				continue
			}
			if e.Historical {
				historical++
			} else {
				latest++
			}
			if e.Open != !e.Historical {
				t.Fatalf("panel %s historical=%v open=%v", e.ID, e.Historical, e.Open)
			}
		}
	}
	if latest != 5 || historical != 1 {
		t.Fatalf("latest %d historical %d", latest, historical)
	}
	open := 0
	for id, isOpen := range panelOpenTags(markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))) {
		if isOpen {
			open++
		} else if id != "e1" {
			t.Fatalf("latest panel %s rendered folded", id)
		}
	}
	if open != 5 {
		t.Fatalf("rendered open panels %d", open)
	}
	st.ClosedTopics = []string{"t"}
	closed := topicView(t, st, LayoutFull, "t")
	for _, page := range append([]EntryPage{closed.Stream}, closed.Older...) {
		for _, e := range pageEntries(page) {
			if e.Open {
				t.Fatalf("closed topic opened panel %s", e.ID)
			}
		}
	}
}

// A range slice opens exactly the panels the full view opens: the current
// versions, judged over the whole history rather than the loaded slice.
func TestDefaultOpenRangeRowsAgree(t *testing.T) {
	s := State{Seq: 99, PanelCounter: 6}
	d := TopicDoc{Name: "panels"}
	for version := 1; version <= 3; version++ {
		for panel := 1; panel <= 6; panel++ {
			s.EntrySeq++
			d.Entries = append(d.Entries, Entry{ID: fmt.Sprint("e", s.EntrySeq), Seq: version, At: stateNow.Format(time.RFC3339Nano), Kind: EntryPanel, PanelID: fmt.Sprint("p", panel), PanelName: fmt.Sprint("named", panel), Text: fmt.Sprint("body version ", version)})
		}
	}
	s.Topics = []TopicDoc{d}
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	seen := map[string]bool{}
	for cursor := 0; cursor < 18; cursor++ {
		rows, _, _, err := b.TopicRange("panels", cursor, 1, false)
		if err != nil {
			t.Fatal(err)
		}
		html, err := RenderRangeRows(rows, in, "en")
		if err != nil {
			t.Fatal(err)
		}
		for id, open := range panelOpenTags(string(html)) {
			seen[id] = true
			if want := folderNumber(id, "e") > 12; open != want {
				t.Fatalf("range cursor %d: panel %s open=%v, want %v", cursor, id, open, want)
			}
		}
	}
	if len(seen) != 18 {
		t.Fatalf("range walk rendered %d panels", len(seen))
	}
}
