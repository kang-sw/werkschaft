package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"html"
	"reflect"
	"strings"
	"testing"

	oldboard "github.com/kang-sw/devenv/internal/wswhiteboard/testdata/pre_reply"
)

func replyXML(attrs, body string) string {
	return `<wb:topic name="a"><wb:reply` + attrs + `>` + body + `</wb:reply></wb:topic>`
}

func lastReply(t *testing.T, st *State) Entry {
	t.Helper()
	for _, e := range entries(t, st, "a") {
		if e.IsReply() {
			return e
		}
	}
	t.Fatal("reply missing")
	return Entry{}
}

func TestReplyMarkdownAndLiteralBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, source, stored string }{
		{"paragraphs", "First 雪🙂\n\nSecond **answer** with *emphasis* and [link](https://example.com).", ""},
		{"blocks", "- first\n- second\n\n> quote\n\n1. ordered", ""},
		{"wref", `See <ws:wref q="1"/> and <ws:wref topic="a">the topic</ws:wref>.`, ""},
		{"span", "Use `<ws:view>` or `<wb:change>`.", ""},
		{"fence", "```xml\n<wb:change><wb:old>x</wb:old></wb:change>\n<ws:view/>\n```", ""},
		{"indented prose", "\n    Plain answer\n", "Plain answer"},
		{"entity", `Use &lt;ws:view&gt; and &#60;wb:chat&gt;.`, `Use &lt;ws:view> and &lt;wb:chat>.`},
		{"raw", `<wb:raw><ws:view> &lt;literal&gt;</wb:raw>`, `&lt;ws:view> &lt;literal&gt;`},
		{"CDATA", `<![CDATA[<wb:change> <ws:wref q="1"/>]]>`, `&lt;wb:change> &lt;ws:wref q="1"/>`},
		{"raw in span", "`<wb:raw><wb:change></wb:raw>`", "`<wb:change>`"},
		{"CDATA in fence", "```\n<![CDATA[<ws:view>]]>\n```", "```\n<ws:view>\n```"},
		{"entity in code", "`&lt;ws:view&gt;`", "`<ws:view>`"},
		{"literal split opener", `<wb:raw><</wb:raw>ws:view>`, `&lt;ws:view>`},
		{"literal safe HTML", `<![CDATA[<b>documentation</b>]]>`, `&lt;b>documentation&lt;/b>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, replyXML(` about="  Why 雪?  "`, tc.source))
			e := lastReply(t, st)
			want := tc.stored
			if want == "" {
				want = tc.source
			}
			if !e.IsReply() || e.IsLog() || e.About != "Why 雪?" || e.Text != want || e.PanelID != "" || e.Recap != "" || st.PanelCounter != 0 {
				t.Fatalf("reply = %+v, want %q", e, want)
			}
			if e.unknown != nil {
				t.Fatal("known metadata retained as unknown")
			}
			// The same renderer used by the board never activates documented tags.
			if tc.stored != "" && strings.Contains(string((&pageData{}).Block(e.Text)), "<ws:view") {
				t.Fatal("literal became active")
			}
		})
	}
	st := &State{}
	mustApply(t, st, replyXML("", "plain"))
	if lastReply(t, st).About != "" {
		t.Fatal("about is not optional")
	}
}

func TestReplyRefusalsPreserveOrderedSiblingLogContract(t *testing.T) {
	cases := map[string]string{
		"empty":           replyXML("", " \n\t"),
		"name":            replyXML(` name="x"`, "answer"),
		"recap":           replyXML(` recap="x"`, "answer"),
		"src":             replyXML(` src="x"`, "answer"),
		"id":              replyXML(` id="e1"`, "answer"),
		"duplicate about": replyXML(` about="x" about="y"`, "answer"),
		"about newline":   replyXML(` about="why&#10;now"`, "answer"),
		"about CR":        replyXML(` about="why&#13;now"`, "answer"),
		"about UTF8":      replyXML(` about="`+string([]byte{255})+`"`, "answer"),
		"about overflow":  replyXML(` about="`+strings.Repeat("a", 1025)+`"`, "answer"),
		"body UTF8":       replyXML("", string([]byte{255})),
		"body overflow":   replyXML("", strings.Repeat("a", 65537)),
		"escape overflow": replyXML("", `<wb:raw>`+strings.Repeat("<", 20000)+`</wb:raw>`),
		"sentinel":        replyXML("", "reserved ﷐"),
		"entity sentinel": replyXML("", "reserved &#64976;"),
		"change":          replyXML("", `<wb:change><wb:old>x</wb:old><wb:new>y</wb:new></wb:change>`),
		"chat":            replyXML("", `<wb:chat>answer</wb:chat>`),
		"panel":           replyXML("", `<wb:panel recap="x">answer</wb:panel>`),
		"view":            replyXML("", `<ws:view src="x"/>`),
		"indented view":   replyXML("", "    <ws:view/>"),
		"non-wref":        replyXML("", `<ws:other>answer</ws:other>`),
		"HTML":            replyXML("", `<b>answer</b>`),
		"HTML block":      replyXML("", `<div>answer</div>`),
		"image":           replyXML("", `![image](https://example.com/x.png)`),
		"reference image": replyXML("", "![image][x]\n\n[x]: https://example.com/x.png"),
		"heading":         replyXML("", "# durable document"),
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, logXML("a", "ready")+`<wb:topic name="a"><wb:close/></wb:topic>`)
			before := st.clone()
			out, ps := Apply(st, bad, Env{Now: testNow})
			if len(ps) == 0 || out.Accepted != 0 || !reflect.DeepEqual(st, before) {
				t.Fatalf("rejected reply mutated board: %+v %v", out, ps)
			}
			// Delimited validation errors reject just that command. Existing valid
			// siblings commit; uncertain parser boundaries still reject the batch.
			want := before.clone()
			mustApply(t, want, logXML("a", "valid sibling"))
			out, ps = Apply(st, bad+logXML("a", "valid sibling"), Env{Now: testNow})
			if len(ps) == 0 || !reflect.DeepEqual(st, want) {
				t.Fatalf("ordered sibling differs: %+v %v", out, ps)
			}
		})
	}
}

func TestReplyParserUncertainBoundaryRejectsSibling(t *testing.T) {
	for _, body := range []string{`<![CDATA[unfinished`, `<wb:raw>unfinished`, "```\n</wb:reply>\n<wb:change>"} {
		st := &State{}
		mustApply(t, st, logXML("a", "ready"))
		before := st.clone()
		_, ps := Apply(st, replyXML("", body)+logXML("a", "sibling"), Env{Now: testNow})
		if len(ps) == 0 || !reflect.DeepEqual(st, before) {
			t.Fatalf("uncertain boundary accepted: %v", ps)
		}
	}
}

func TestReplyEffectsQueryAndStatusReaders(t *testing.T) {
	st := &State{}
	mustApply(t, st, logXML("a", "status"))
	log, _ := st.LatestAgent("a")
	mustApply(t, st, `<wb:topic name="a"><wb:close/></wb:topic>`)
	out, ps := Apply(st, replyXML(` about="owner inquiry"`, "First 雪\n\n- answer\n- see <ws:wref topic=\"a\"/>"), Env{Now: testNow})
	if len(ps) != 0 {
		t.Fatal(ps)
	}
	e := lastReply(t, st)
	if st.topicClosed("a") {
		t.Fatal("reply did not reopen")
	}
	var found bool
	for _, f := range out.Effects {
		if f.EntryID == e.ID {
			found = true
			if f.Kind != "log" || f.Field != "text" || f.Role != EntryRoleReply || f.About != e.About || f.After != e.Text || f.PanelID != "" {
				t.Fatalf("effect: %+v", f)
			}
		}
	}
	if !found {
		t.Fatal("no committed reply effect")
	}
	if got, _ := st.LatestAgent("a"); got.ID != log.ID {
		t.Fatal("reply became latest log")
	}
	if got := st.Topics[0].LatestSummary(); got == nil || got.ID != log.ID {
		t.Fatal("reply became status recap")
	}
	if got := NewReferenceLookup(st)[referenceKey("topic", "a")].Summary; got != "status" {
		t.Fatalf("reference recap: %q", got)
	}
	for _, raw := range []string{fmt.Sprintf(`{"entry":%q}`, e.ID), `{"topic":"a","entries":"all"}`, `{"topic":"a","entries":"log","kind":"agent","text":"inquiry"}`} {
		result := queryText(t, st, raw)
		for _, want := range []string{"reply", "owner inquiry", "First 雪"} {
			if !strings.Contains(result, want) {
				t.Fatalf("query %s missing %s: %s", raw, want, result)
			}
		}
	}
	if got := queryResult(t, st, `{"topic":"a","entries":"panel"}`); len(got.Topics[0].Panels) != 0 {
		t.Fatal("reply became panel")
	}
	if strings.Contains(strings.Join(out.Summaries, "\n"), "logged") || !strings.Contains(strings.Join(out.Summaries, "\n"), "replied 1") {
		t.Fatalf("summary counts: %v", out.Summaries)
	}
}

func TestReplySQLiteRestartSnapshotAndOldReaderRetention(t *testing.T) {
	dir := t.TempDir()
	st := &State{}
	mustApply(t, st, replyXML(` about="Why?"`, "First 雪\n\n- one\n- two"))
	board := openTestBoardDB(t, dir, st, BoardDBOptions{})
	want := lastReply(t, board.State())
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	board = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	// Mirror the old reader on detached state: it treats role/about as unknown
	// members. Its ordinary append leaves the retained entry row byte-for-byte.
	var stored []byte
	if err := board.db.QueryRow(`SELECT entry_json FROM entries WHERE entry_id=?`, want.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var old oldboard.Entry
	if err := json.Unmarshal(stored, &old); err != nil {
		t.Fatal(err)
	}
	retained, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var next Entry
	if err := json.Unmarshal(retained, &next); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(next, want) {
		t.Fatalf("old round trip lost metadata: %+v", next)
	}
	if err := board.Update(func(s *State) error {
		// Reconstruct this retained record through the pre-reply decoder, then
		// append an ordinary old-supported command through the same delta writer.
		s.Topics[0].Entries[0] = next
		_, p := Apply(s, logXML("a", "old supported update"), Env{Now: testNow})
		if len(p) > 0 {
			return fmt.Errorf("%v", p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var after []byte
	if err := board.db.QueryRow(`SELECT entry_json FROM entries WHERE entry_id=?`, want.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if string(after) != string(stored) {
		t.Fatal("old update rewrote immutable entry")
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	board = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if got := lastReply(t, board.State()); !reflect.DeepEqual(got, want) {
		t.Fatal("restart lost reply")
	}
	exported, err := board.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	dest := openTestBoardDB(t, t.TempDir(), &State{}, BoardDBOptions{})
	path := writeArchive(t, t.TempDir()+"/board.zip", exported)
	if _, _, err := dest.LoadArchive(path, testNow); err != nil {
		t.Fatal(err)
	}
	if got := lastReply(t, dest.State()); !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot lost reply: %+v", got)
	}
}

func TestReplyExactCapsAndAuditMetadata(t *testing.T) {
	st := &State{}
	body, about := strings.Repeat("雪", 21845)+"x", strings.Repeat("雪", 341)+"x"
	mustApply(t, st, replyXML(` about="`+about+`"`, body))
	e := lastReply(t, st)
	if len(e.Text) != 65536 || len(e.About) != 1024 {
		t.Fatal("exact caps did not round trip")
	}
	// A bare memory-only board cannot read disk. Audit history retains the
	// reply role alongside its bounded text, without inventing a status recap.
	b := &BoardDB{state: st, generation: 1}
	doc := readAudit(t, b, "a")
	if len(doc.Topics) != 1 || len(doc.Topics[0].Logs) == 0 {
		t.Fatal("audit omitted reply")
	}
	got := doc.Topics[0].Logs[0]
	if got.Role != EntryRoleReply || got.About != about || got.Kind != EntryAgent {
		t.Fatalf("audit lost metadata: %+v", got)
	}
	if st.Topics[0].LatestSummary() != nil {
		t.Fatal("reply-only topic gained a status recap")
	}
}

// TestReplyWrefRawActiveEscapedInert pins the reply→pill contract end to end
// through Apply and the real reply render path (entryData.ReplyHTML →
// Page.Block): a raw <ws:wref/> is stored as an active reference and renders
// as a navigating pill for a resolved panel or a muted data-missing span for
// an unresolved one, while the XML-escaped &lt;ws:wref/&gt; stays inert
// literal text that never navigates. The escaped form is applied against a
// state where its target resolves, so a broken escape would navigate and
// fail the negative assertion.
func TestReplyWrefRawActiveEscapedInert(t *testing.T) {
	render := func(body string) (Entry, string) {
		st := &State{}
		mustApply(t, st, `<wb:topic name="a"><wb:panel name="state" recap="r">draft</wb:panel><wb:reply>`+body+`</wb:reply></wb:topic>`)
		e := lastReply(t, st)
		p := &pageData{View: View{References: NewReferenceLookup(st)}}
		return e, string(p.EntryOf(EntryView{Entry: e}).ReplyHTML())
	}
	t.Run("raw active", func(t *testing.T) {
		const source = `Live <ws:wref p="1"/> and lost <ws:wref p="999"/>.`
		e, out := render(source)
		if e.Text != source {
			t.Fatalf("stored = %q", e.Text)
		}
		wantAll(t, out, `<a class="wbref" data-kind="p" href="#p1" data-wb-nav="p1" data-wb-topic="topic-61"`, `<span class="wbref" data-kind="p" data-missing="true"`, ">p999<")
		wantNone(t, out, `data-wb-nav="p999"`, "<ws:wref", "WSWREFTOKEN")
	})
	t.Run("escaped inert", func(t *testing.T) {
		e, out := render(`Example &lt;ws:wref p="1"/&gt; stays text.`)
		if !strings.Contains(e.Text, `&lt;ws:wref p="1"/>`) {
			t.Fatalf("stored = %q", e.Text)
		}
		wantAll(t, out, "Example", "stays text")
		wantNone(t, out, "data-wb-nav", "<ws:wref", "WSWREFTOKEN")
		if got := html.UnescapeString(out); !strings.Contains(got, `<ws:wref p="1"/>`) {
			t.Fatalf("literal text vanished: %q", out)
		}
	})
}
