package wswhiteboard

import (
	"path/filepath"
	"strings"
	"testing"
)

// These bytes are authored source, not rendered HTML. In particular, entities,
// close-tag casing and escape-marker candidates must survive every store writer.
const wsViewStoredSource = `<ws:view state="tab=a">

<v:mermaid>
flowchart LR
A-->B

<v:node for="A"><details><summary>한글 &amp; detail</summary>
<details><summary>nested</summary><ws:wref q="123"/></details>
</details></v:node>
<v:beat focus="B"><ws:wref topic="plan">Plan</ws:wref></v:beat>
</v:mermaid>
<v:card><ws:wref p="1"/> <ws:wref e="1"/>
<code><ws:wref q="123"/></code>
<script>literal</ScRiPt> WSVEND WSVENDX <\/script
</v:card>
</ws:view>`

func wsViewPanelCommand(body string) string {
	return `<wb:topic name="plan"><wb:panel name="view" recap="view">` + "<![CDATA[" + body + "]]>" + `</wb:panel></wb:topic>`
}

func wsViewStoredPanel(t *testing.T, s *State) Entry {
	t.Helper()
	for _, topic := range s.Topics {
		if topic.Name == "plan" {
			for i := len(topic.Entries) - 1; i >= 0; i-- {
				if e := topic.Entries[i]; e.Kind == EntryPanel {
					return e
				}
			}
		}
	}
	t.Fatal("missing stored plan panel")
	return Entry{}
}

func checkWSViewStored(t *testing.T, s *State, want string) {
	t.Helper()
	if got := wsViewStoredPanel(t, s).Text; got != want {
		t.Fatalf("authored panel bytes changed:\ngot  %q\nwant %q", got, want)
	}
}

func TestWSViewXMLApplyPreservesSource(t *testing.T) {
	s := &State{}
	mustApply(t, s, wsViewPanelCommand(wsViewStoredSource))
	checkWSViewStored(t, s, wsViewStoredSource)
	raw := strings.ReplaceAll(wsViewStoredSource, "&amp;", "&")
	command := strings.ReplaceAll(strings.ReplaceAll(wsViewPanelCommand(raw), "<![CDATA[", ""), "]]>", "")
	mustApply(t, s, command)
	checkWSViewStored(t, s, raw)
}

func TestWSViewSQLiteSource(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "fresh"
		if legacy {
			name = "legacy-import"
		}
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "board")
			initial := &State{}
			mustApply(t, initial, wsViewPanelCommand(wsViewStoredSource))
			if legacy {
				makeLegacyBoard(t, dir, initial)
				initial = nil
			}
			b := openTestBoardDB(t, dir, initial, BoardDBOptions{})
			checkWSViewStored(t, b.State(), wsViewStoredSource)
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			b = openTestBoardDB(t, dir, nil, BoardDBOptions{})
			checkWSViewStored(t, b.State(), wsViewStoredSource)
			updated := strings.Replace(wsViewStoredSource, "A-->B", "A-->B\nB-->C", 1)
			if err := b.Update(func(s *State) error { mustApply(t, s, wsViewPanelCommand(updated)); return nil }); err != nil {
				t.Fatal(err)
			}
			checkWSViewStored(t, b.State(), updated)
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			b = openTestBoardDB(t, dir, nil, BoardDBOptions{})
			checkWSViewStored(t, b.State(), updated)
			var raw string
			entry := wsViewStoredPanel(t, b.State())
			if err := b.db.QueryRow("SELECT body FROM panels WHERE entry_id=?", entry.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if raw != updated {
				t.Fatalf("panels.body changed: got %q, want %q", raw, updated)
			}
		})
	}
}

func TestWSViewHistoricalCompatibility(t *testing.T) {
	old := historicalBoard(t)
	for _, origin := range []string{"old", "new"} {
		t.Run(origin+"-write", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "board")
			if origin == "old" {
				checkWSViewStored(t, old(t, dir, wsViewPanelCommand(wsViewStoredSource)).State, wsViewStoredSource)
			} else {
				b := openTestBoardDB(t, dir, &State{}, BoardDBOptions{})
				if err := b.Update(func(s *State) error { mustApply(t, s, wsViewPanelCommand(wsViewStoredSource)); return nil }); err != nil {
					t.Fatal(err)
				}
				if err := b.Close(); err != nil {
					t.Fatal(err)
				}
			}
			first := old(t, dir)
			checkWSViewStored(t, first.State, wsViewStoredSource)
			wantNone(t, first.HTML, `type="text/ws-view"`, `wb-ws-view-`)
			// Force the historical writer to rewrite the affected panel, then make an
			// unrelated write as well: neither may compile or normalize the raw body.
			edited := strings.Replace(wsViewStoredSource, "A-->B", `A-->B
B-->C`, 1)
			checkWSViewStored(t, old(t, dir, wsViewPanelCommand(edited)).State, edited)
			checkWSViewStored(t, old(t, dir, wsViewPanelCommand(wsViewStoredSource)).State, wsViewStoredSource)
			checkWSViewStored(t, old(t, dir, `<wb:topic name="unrelated"><wb:log>old update</wb:log></wb:topic>`).State, wsViewStoredSource)
			b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			s := b.State()
			checkWSViewStored(t, s, wsViewStoredSource)
			e := wsViewStoredPanel(t, s)
			p := &pageData{View: BuildView(s, ViewInput{ReplyID: "compat", Layout: LayoutFull})}
			got := capturedView(t, string(p.renderPanel(EntryView{Entry: e})))
			want, _ := resolveViewReferences(wsViewStoredSource, p.References)
			if got != want {
				t.Fatalf("re-upgrade capture changed source:\ngot %q\nwant %q", got, want)
			}
			wantAll(t, got, `data-wb-nav="p1"`, `data-wb-nav="topic-706c616e"`)
			t.Logf("aabd332e8 %s parse/store/read/panel write/unrelated write -> new reopen: raw source preserved, inert view and reference chips recovered", origin)
		})
	}
}
