package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// recapGroupXML is a recap-only wb:topic group. Tests whose subject is not
// the topic recap append it so a panel/state/close batch stays warning-free.
func recapGroupXML(topic, recap string) string {
	return fmt.Sprintf(`<wb:topic name=%q recap=%q></wb:topic>`, topic, recap)
}

// recapWarnings returns the missing-recap warnings in out.
func recapWarnings(out Outcome) []string {
	var got []string
	for _, w := range out.Warnings {
		if strings.Contains(w, "without a topic recap") {
			got = append(got, w)
		}
	}
	return got
}

func TestTopicRecapSetChangeNoOpClear(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t" recap="first"><wb:log>start</wb:log></wb:topic>`)
	set := topicEntry(t, st, "t")
	if set.Recap != "first" || set.RecapChanged != st.Seq || set.RecapAt != testNow.Format(time.RFC3339) {
		t.Fatalf("set: %+v (seq %d)", set, st.Seq)
	}

	mustApply(t, st, `<wb:topic name="t" recap="  first  "></wb:topic>`)
	if got := topicEntry(t, st, "t"); got.Recap != "first" || got.RecapChanged != set.RecapChanged || got.RecapAt != set.RecapAt {
		t.Fatalf("unchanged recap must be a no-op: %+v, was %+v", got, set)
	}

	mustApply(t, st, `<wb:topic name="t" recap="second"></wb:topic>`)
	changed := topicEntry(t, st, "t")
	if changed.Recap != "second" || changed.RecapChanged != st.Seq || changed.RecapChanged <= set.RecapChanged {
		t.Fatalf("change: %+v", changed)
	}

	// A batch that leaves and returns to the starting recap keeps its marks.
	mustApply(t, st, `<wb:topic name="t" recap="third"></wb:topic><wb:topic name="t" recap="second"></wb:topic>`)
	if got := topicEntry(t, st, "t"); got.Recap != "second" || got.RecapChanged != changed.RecapChanged || got.RecapAt != changed.RecapAt {
		t.Fatalf("batch-start restore: %+v, want marks of %+v", got, changed)
	}

	mustApply(t, st, `<wb:topic name="t" recap=""></wb:topic>`)
	if got := topicEntry(t, st, "t"); got.Recap != "" || got.RecapChanged != 0 || got.RecapAt != "" {
		t.Fatalf("clear: %+v", got)
	}
	if len(topicEntry(t, st, "t").Entries) == 0 {
		t.Fatal("clearing the recap must keep the topic's history")
	}

	// Attribute absent leaves the recap untouched.
	mustApply(t, st, `<wb:topic name="t" recap="kept"></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>more</wb:log></wb:topic><wb:topic name="t" label="Renamed"></wb:topic>`)
	if got := st.TopicRecap("t"); got != "kept" {
		t.Fatalf("absent attribute changed the recap: %q", got)
	}
}

func TestTopicRecapOnlyGroup(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:log>start</wb:log></wb:topic>`)
	out := mustApply(t, st, `<wb:topic name="t" recap="only a recap"></wb:topic>`)
	if out.Accepted != 1 || st.TopicRecap("t") != "only a recap" {
		t.Fatalf("recap-only group: accepted %d, recap %q", out.Accepted, st.TopicRecap("t"))
	}
	if !strings.Contains(strings.Join(out.Summaries, "\n"), "topic updated: t (recap)") {
		t.Fatalf("summary must report the recap change: %q", out.Summaries)
	}
	wantProblems(t, refused(t, st, `<wb:topic name="ghost" recap="nothing"></wb:topic>`), "names no topic to set a recap on")
	wantProblems(t, refused(t, st, `<wb:topic name="ghost" recap=""></wb:topic>`), "names no topic to set a recap on")

	// A recap on a new topic is fine when the group carries a command.
	mustApply(t, st, `<wb:topic name="fresh" recap="new topic"><wb:log>first</wb:log></wb:topic>`)
	if st.TopicRecap("fresh") != "new topic" {
		t.Fatalf("new topic recap = %q", st.TopicRecap("fresh"))
	}
	// A recap on a closed topic does not reopen it.
	mustApply(t, st, `<wb:topic name="fresh" recap="done and dusted"><wb:close/></wb:topic>`)
	mustApply(t, st, `<wb:topic name="fresh" recap="post-close note"></wb:topic>`)
	if !st.topicClosed("fresh") || st.TopicRecap("fresh") != "post-close note" {
		t.Fatalf("closed recap: closed %v, recap %q", st.topicClosed("fresh"), st.TopicRecap("fresh"))
	}
}

func TestTopicRecapRecency(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="a" recap="a1"><wb:log>a</wb:log></wb:topic><wb:topic name="b" recap="b1"><wb:log>b</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:topic name="b"><wb:log>b again</wb:log></wb:topic>`)
	before := topicEntry(t, st, "a").Recency()
	mustApply(t, st, `<wb:topic name="a" recap="a1"></wb:topic>`)
	if got := topicEntry(t, st, "a").Recency(); got != before {
		t.Fatalf("unchanged recap moved recency %d -> %d", before, got)
	}
	mustApply(t, st, `<wb:topic name="a" recap="a2"></wb:topic>`)
	if got := topicEntry(t, st, "a").Recency(); got != st.Seq || got <= before {
		t.Fatalf("changed recap recency = %d, want %d", got, st.Seq)
	}
	mustApply(t, st, `<wb:topic name="a" recap=""></wb:topic>`)
	if got := topicEntry(t, st, "a").RecapChanged; got != 0 {
		t.Fatalf("clear left RecapChanged %d", got)
	}
}

func TestTopicRecapHeadPrecedence(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="stored" recap="Stored **recap**"><wb:log>Latest log line</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:topic name="legacy"><wb:log>Legacy **head**</wb:log></wb:topic>`)
	recapAt := topicEntry(t, st, "stored").RecapAt
	for name, layout := range layouts() {
		view := BuildView(st, ViewInput{Layout: layout, ReplyID: "r", Location: time.UTC})
		var stored, legacy TopicView
		for _, tv := range view.Topics {
			switch tv.Name {
			case "stored":
				stored = tv
			case "legacy":
				legacy = tv
			}
		}
		if stored.Summary() != "Stored **recap**" || !stored.TopicRecap() || stored.SummaryHead() != nil || stored.Head == nil || !stored.HeadSummary() {
			t.Fatalf("%s stored: summary %q recap %v head %+v", name, stored.Summary(), stored.TopicRecap(), stored.Head)
		}
		if stored.RecapAt != recapAt {
			t.Fatalf("%s stored recap time = %q, want %q", name, stored.RecapAt, recapAt)
		}
		if legacy.Summary() != "Legacy **head**" || legacy.TopicRecap() || legacy.SummaryHead() == nil || legacy.SummaryHead().ID != legacy.Head.ID {
			t.Fatalf("%s legacy fallback: summary %q head %+v", name, legacy.Summary(), legacy.SummaryHead())
		}
		out := render(t, view)
		block := recapBlock(t, out, "stored")
		wantAll(t, block, `class="tsub"><div class="trecap">`, `<strong>recap</strong>`)
		if strings.Contains(block, `class="rtext md" title="Latest log line"`) {
			t.Fatalf("%s: head entry shown instead of stored recap: %s", name, block)
		}
		wantAll(t, recapBlock(t, out, "legacy"), `class="tsub"><div class="trecap" data-entry="`+legacy.Head.ID+`"`, `<strong>head</strong>`)
	}
	refs := NewReferenceLookup(st)
	if got := refs[referenceKey("topic", "stored")].Summary; !strings.Contains(got, "Stored") {
		t.Fatalf("wref summary = %q, want the stored recap", got)
	}
	if got := refs[referenceKey("topic", "legacy")].Summary; !strings.Contains(got, "Legacy") {
		t.Fatalf("wref fallback summary = %q", got)
	}
	text := queryText(t, st, `{"depth":"topics"}`)
	wantText(t, "query recap", text, []string{"recap " + recapAt + ": Stored **recap**"}, nil)
}

func TestTopicRecapMissingWarnings(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="a" recap="a"><wb:log>a</wb:log></wb:topic><wb:topic name="b" recap="b"><wb:log>b</wb:log></wb:topic>`)

	// Panel, state, and close each warn, once per topic per apply.
	out := mustApply(t, st, `<wb:topic name="a"><wb:panel name="state" title="r">p1</wb:panel><wb:panel name="state" title="r2">p2</wb:panel><wb:state value="waiting"/></wb:topic><wb:topic name="b"><wb:close/></wb:topic>`)
	got := recapWarnings(out)
	if len(got) != 2 || !strings.HasPrefix(got[0], "topic a: panel/state updated") || !strings.HasPrefix(got[1], "topic b: close updated") || !strings.Contains(got[0], `<wb:topic name="a" recap="..."></wb:topic>`) {
		t.Fatalf("warnings = %q", got)
	}
	if st.topicClosed("b") != true || topicEntry(t, st, "a").Recap != "a" {
		t.Fatal("a warning must never refuse or alter the batch")
	}

	// A recap attribute on any of the topic's groups, even repeating the
	// stored text, silences it.
	out = mustApply(t, st, `<wb:topic name="a" recap="a"></wb:topic><wb:topic name="a"><wb:panel name="state" title="r3">p3</wb:panel></wb:topic>`)
	if got := recapWarnings(out); len(got) != 0 {
		t.Fatalf("recap present still warned: %q", got)
	}
	// Log lines and body-only commands do not warn.
	out = mustApply(t, st, `<wb:topic name="a"><wb:log>just a log</wb:log></wb:topic>`)
	if got := recapWarnings(out); len(got) != 0 {
		t.Fatalf("log warned: %q", got)
	}
}

func TestTopicRecapMissingWarningsCap(t *testing.T) {
	st := &State{}
	var batch strings.Builder
	for i := range recapWarningCap + 4 {
		fmt.Fprintf(&batch, `<wb:topic name="t%02d"><wb:panel name="state" title="r">p</wb:panel></wb:topic>`, i)
	}
	out := mustApply(t, st, batch.String())
	got := recapWarnings(out)
	if len(got) != recapWarningCap || !strings.HasPrefix(got[0], "topic t00:") {
		t.Fatalf("got %d warnings (%q), want %d", len(got), got, recapWarningCap)
	}
}

func TestTopicRecapNoOpStateDoesNotWarn(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="a" recap="a"><wb:log>a</wb:log></wb:topic>`)
	out := mustApply(t, st, `<wb:topic name="a"><wb:state value="waiting"/></wb:topic>`)
	if got := recapWarnings(out); len(got) != 1 || !strings.Contains(got[0], "state updated") {
		t.Fatalf("a real state change must warn: %q", got)
	}
	out = mustApply(t, st, `<wb:topic name="a"><wb:state value="waiting"/></wb:topic>`)
	if got := recapWarnings(out); len(got) != 0 {
		t.Fatalf("a state that changed nothing must not warn: %q", got)
	}
}

func TestTopicRecapNoWarningForStatusAuthor(t *testing.T) {
	st := statusBoard(t)
	out, problems := Apply(st, `<wb:topic name="work"><wb:panel name="rep" title="Phase">ok</wb:panel></wb:topic>`, statusEnv())
	if len(problems) > 0 || out.Accepted == 0 {
		t.Fatalf("status write: accepted %d, problems %v", out.Accepted, problems)
	}
	if got := recapWarnings(out); len(got) != 0 {
		t.Fatalf("a sub-lead cannot set a topic recap, so it must not be told to: %q", got)
	}
}

func TestPanelRecapAliasWarningCap(t *testing.T) {
	st := &State{}
	var batch strings.Builder
	for i := range panelAliasWarningCap + 4 {
		fmt.Fprintf(&batch, `<wb:topic name="t%02d"><wb:panel name="p" recap="Legacy">x</wb:panel></wb:topic>`, i)
	}
	out := mustApply(t, st, batch.String())
	if got := titleWarnings(out); len(got) != panelAliasWarningCap {
		t.Fatalf("got %d alias warnings, want %d", len(got), panelAliasWarningCap)
	}
}

func TestQueryTopicRecapJSONFields(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t" recap="the recap"><wb:log>start</wb:log></wb:topic>`)
	raw, err := json.Marshal(makeQueryTopic(st, "t", nil, false, TopicStateView{}))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["recap"] != "the recap" || got["recap_at"] != testNow.Format(time.RFC3339) {
		t.Fatalf("query JSON recap fields = %v / %v (%s)", got["recap"], got["recap_at"], raw)
	}
}

func TestTopicRecapBoardDBRoundTrip(t *testing.T) {
	dir := t.TempDir()
	makeLegacyBoard(t, dir, &State{})
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	apply := func(commands string) {
		t.Helper()
		if _, problems, _, err := board.Apply(commands, testEnv(), nil); err != nil || len(problems) > 0 {
			t.Fatalf("Apply(%s): %v %v", commands, problems, err)
		}
	}
	apply(`<wb:topic name="t"><wb:log>start</wb:log></wb:topic>`)
	rev := board.Revision()
	apply(`<wb:topic name="t" recap="persisted recap"></wb:topic>`)
	if board.Revision() == rev {
		t.Fatal("a recap-only change must produce a new revision")
	}
	want := topicEntry(t, board.State(), "t")
	if want.Recap != "persisted recap" || want.RecapChanged == 0 || want.RecapAt == "" {
		t.Fatalf("stored: %+v", want)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	got := topicEntry(t, reopened.State(), "t")
	if got.Recap != want.Recap || got.RecapChanged != want.RecapChanged || got.RecapAt != want.RecapAt {
		t.Fatalf("reopened: %+v, want %+v", got, want)
	}
	projection, _, held := reopened.DisplayProjection()
	if projection == nil {
		t.Fatal("no display projection")
	}
	view := BuildProjectedView(projection, ViewInput{ReplyID: "r", Held: held, Location: time.UTC})
	found := false
	for _, tv := range view.Topics {
		if tv.Name == "t" {
			found = true
			if tv.Summary() != "persisted recap" || !tv.TopicRecap() || tv.RecapAt != want.RecapAt {
				t.Fatalf("display summary = %q (recap at %q)", tv.Summary(), tv.RecapAt)
			}
		}
	}
	if !found {
		t.Fatal("topic t missing from the projected view")
	}
}

// TestTopicRecapOlderBinaryWriteSafety pins the T1 contract: the stored topic
// recap reuses the legacy TopicDoc keys (recap, recap_changed, recap_at)
// that every older binary already decodes, so an older reader keeps the
// value, and an older writer, whose grammar cannot touch the recap, keeps it
// across its own updates.
func TestTopicRecapOlderBinaryWriteSafety(t *testing.T) {
	typ := reflect.TypeOf(TopicDoc{})
	for field, tag := range map[string]string{"Recap": "recap,omitempty", "RecapChanged": "recap_changed,omitempty", "RecapAt": "recap_at,omitempty"} {
		f, ok := typ.FieldByName(field)
		if !ok || f.Tag.Get("json") != tag {
			t.Fatalf("TopicDoc.%s json tag = %q, want %q (older binaries read this key)", field, f.Tag.Get("json"), tag)
		}
	}

	st := &State{}
	mustApply(t, st, `<wb:topic name="t" recap="new-shape recap"><wb:log>start</wb:log></wb:topic>`)
	data := mustMarshal(t, st)

	// An older binary decodes the topic with the fields it knew; unknown keys
	// are ignored and the recap key is one it knows.
	type olderTopicDoc struct {
		Name         string            `json:"name"`
		Body         string            `json:"body"`
		Changed      int               `json:"changed"`
		ChangedAt    string            `json:"changed_at,omitempty"`
		Recap        string            `json:"recap,omitempty"`
		RecapChanged int               `json:"recap_changed,omitempty"`
		RecapAt      string            `json:"recap_at,omitempty"`
		Entries      []json.RawMessage `json:"entries,omitempty"`
	}
	var older struct {
		Seq    int             `json:"seq"`
		Topics []olderTopicDoc `json:"topics"`
	}
	if err := json.Unmarshal(data, &older); err != nil {
		t.Fatal(err)
	}
	if len(older.Topics) != 1 || older.Topics[0].Recap != "new-shape recap" || older.Topics[0].RecapAt == "" {
		t.Fatalf("older reader lost the recap: %+v", older.Topics)
	}

	// An older writer's batches carry no recap attribute: every update path
	// it has (log, panel, body, label, tickets, close) must keep the recap,
	// and the round-tripped document keeps the key intact.
	want := topicEntry(t, st, "t")
	mustApply(t, st, `<wb:topic name="t"><wb:log>older log</wb:log><wb:panel name="state" title="s">older panel</wb:panel></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t" tickets="261231-feat-older-link"></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:close/></wb:topic>`)
	got := topicEntry(t, st, "t")
	if got.Recap != want.Recap || got.RecapChanged != want.RecapChanged || got.RecapAt != want.RecapAt {
		t.Fatalf("recapless writes altered the recap: %+v, want %+v", got, want)
	}
	var loaded State
	if err := json.Unmarshal(mustMarshal(t, st), &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.TopicRecap("t") != want.Recap {
		t.Fatalf("round trip recap = %q", loaded.TopicRecap("t"))
	}
}
