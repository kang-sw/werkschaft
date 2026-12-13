//go:build browser

package wswhiteboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func panelDiffEdgeFixture() View {
	st := &State{Topics: []TopicDoc{{Name: "edges"}}}
	for i, pair := range [][2]string{
		{"all removed", ""},
		{"- keep\n- gone a\n- gone b", "- keep"},
		{"```go\nx := 1\nkeep := true\n```", "```go\nx := 2\nkeep := true\n```"},
		{"- **parent** old\n  - child", "- **parent** changed\n  - child"},
		{"first\n\nsecond", "first"},
		{"<div><ul><li>old</li></ul></div>", "<div><ul><li>new</li></ul></div>"},
	} {
		for _, body := range pair {
			entries := &st.Topics[0].Entries
			*entries = append(*entries, Entry{ID: fmt.Sprintf("e%d", len(*entries)+1), Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", i+1), Recap: fmt.Sprintf("edge %d", i+1), Text: body})
		}
	}
	return BuildView(st, ViewInput{Layout: LayoutFull})
}

func panelDiffSubblockFixture() View {
	st := &State{Topics: []TopicDoc{{Name: "subblock"}}}
	addPair := func(panelID string, pair [2]string) {
		for _, body := range pair {
			entries := &st.Topics[0].Entries
			*entries = append(*entries, Entry{
				ID:      fmt.Sprintf("e%d", len(*entries)+1),
				Kind:    EntryPanel,
				PanelID: panelID,
				Recap:   "Subblock " + panelID,
				Text:    body,
			})
		}
	}
	// p1 (e2): Single <v:beat> edit + <v:article> Markdown paragraph word-diff + unchanged sibling beat + card bullet list
	beatOld := "<ws:view><v:article title=\"Architecture\">\n<v:beat id=\"b1\" num=\"01\" title=\"Overview\">\nOld intro paragraph with **bold** text.\n\n<v:card title=\"Spec card\"><ul><li>First bullet</li><li>Second bullet</li></ul></v:card>\n</v:beat>\n<v:beat id=\"b2\" num=\"02\" title=\"Unchanged\">\nSibling beat stays untouched.\n</v:beat>\n</v:article></ws:view>"
	beatCur := strings.Replace(beatOld, "Old intro paragraph", "New intro paragraph", 1)
	addPair("p1", [2]string{beatOld, beatCur})

	// p2 (e4): Added & removed <v:card> / <v:callout> / <v:step> + escaped <pre> in .pdg-gone
	stepsOld := `<ws:view><v:steps><v:step id="s1" num="01" title="Keep step"><v:card title="Keep card"><p>Stays intact</p></v:card><v:card title="Gone card"><p>Removed card body</p></v:card></v:step><v:step id="s2" num="02" title="Gone step"><p>Removed step body</p></v:step></v:steps></ws:view>`
	stepsCur := `<ws:view><v:steps><v:step id="s1" num="01" title="Keep step"><v:card title="Keep card"><p>Stays intact</p></v:card><v:callout title="Added callout"><p>Fresh callout body</p></v:callout></v:step><v:step id="s3" num="03" title="Added step"><v:card title="Added card"><p>New card body</p></v:card></v:step></v:steps></ws:view>`
	addPair("p2", [2]string{stepsOld, stepsCur})

	// p3 (e6): Mixed edit (<v:card> + <v:tab label> + <v:kv>)
	mixedOld := `<ws:view><v:tabs state="t"><v:tab value="a" label="Old Tab"><v:card title="Edit card"><p>Old card body</p></v:card><v:kv k="Mode" v="old"/></v:tab><v:tab value="b" label="Second"><p>Other tab body</p></v:tab></v:tabs></ws:view>`
	mixedCur := `<ws:view><v:tabs state="t"><v:tab value="a" label="New Tab"><v:card title="Edit card"><p>New card body</p></v:card><v:kv k="Mode" v="new"/></v:tab><v:tab value="b" label="Second"><p>Other tab body</p></v:tab></v:tabs></ws:view>`
	addPair("p3", [2]string{mixedOld, mixedCur})

	// p4 (e8): Hidden containers — inactive <v:tab>, false <v:when>, closed <v:drawer>
	hiddenOld := `<ws:view state="showWhen=;openDrawer="><v:tabs state="tab"><v:tab value="first" label="Tab One"><p>First tab visible content with height</p></v:tab><v:tab value="second" label="Tab Two"><v:card title="Hidden card"><p>Old hidden tab text</p></v:card></v:tab></v:tabs><v:trigger ws-toggle="showWhen">Toggle When</v:trigger><v:when expr="showWhen"><v:card title="When card"><p>Old when text</p></v:card></v:when><v:trigger ws-toggle="openDrawer">Toggle Drawer</v:trigger><v:drawer title="Details Drawer" when="openDrawer"><v:card title="Drawer card"><p>Old drawer text</p></v:card></v:drawer></ws:view>`
	hiddenCur := strings.ReplaceAll(hiddenOld, "Old ", "New ")
	addPair("p4", [2]string{hiddenOld, hiddenCur})

	// p5 (e10): Opaque <v:mermaid> edit
	mmdOld := "<ws:view><v:card title=\"Before\"><p>Unchanged intro</p></v:card><v:mermaid height=\"340\">\nflowchart LR\n  A[Alpha] --> B[Beta]\n</v:mermaid></ws:view>"
	mmdCur := strings.Replace(mmdOld, "B[Beta]", "B[Gamma]", 1)
	addPair("p5", [2]string{mmdOld, mmdCur})

	// p6 (e12): <v:deep> expand/collapse reflow + downstream card
	deepOld := `<ws:view><v:deep summary="Deep details"><p>Old deep line 1</p><p>Deep line 2 for height</p><p>Deep line 3 for height</p><p>Deep line 4 for height</p></v:deep><v:card title="Downstream card"><p>Old downstream text</p></v:card></ws:view>`
	deepCur := strings.ReplaceAll(deepOld, "Old ", "New ")
	addPair("p6", [2]string{deepOld, deepCur})

	// p7 (e14): Author-supplied data-wsv-diff spoof (paired edit on <p> only; spoofed <v:card> must not be marked)
	spoofOld := `<ws:view><v:card title="Untouched card"><p>Same card</p></v:card><p>Old note</p></ws:view>`
	spoofCur := `<ws:view data-wsv-diff='{"items":[{"k":"new","loc":"v:card[0]"}]}'><v:card data-wsv-diff='{"items":[{"k":"mod","loc":""}]}' title="Untouched card"><p>Same card</p></v:card><p>New note</p></ws:view>`
	addPair("p7", [2]string{spoofOld, spoofCur})

	// p8 (e15): Single-version panel with spoofed data-wsv-diff (zero marks)
	st.Topics[0].Entries = append(st.Topics[0].Entries, Entry{
		ID:      "e15",
		Kind:    EntryPanel,
		PanelID: "p8",
		Recap:   "Spoof single",
		Text:    `<ws:view data-wsv-diff='{"items":[{"k":"new","loc":"v:card[0]"}]}'><v:card data-wsv-diff='{"items":[{"k":"mod","loc":""}]}' title="Spoof only"><p>No diff here</p></v:card></ws:view>`,
	})

	// p9 (e17): Root-residue whole-view div.wsv-mount mark (loc: "")
	resOld := `<ws:view state="mode=a"><v:card title="Stable card"><p>Same content</p></v:card></ws:view>`
	resCur := `<ws:view state="mode=b"><v:card title="Stable card"><p>Same content</p></v:card></ws:view>`
	addPair("p9", [2]string{resOld, resCur})

	v := BuildView(st, ViewInput{Layout: LayoutFull})
	v.Lang = "en"
	return v
}

// Uses real rendered three/four-version boards; only the streaming transport
// and the dashboard's frame mounting are supplied by the Chromium harness.
func TestPanelDiffBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	pages := map[string]string{}
	for _, name := range []string{"/", "/live", "/framed", "/edge", "/ws-view", "/ws-view-subblock"} {
		v := panelDiffFixture(t, name == "/live")
		if name == "/edge" {
			v = panelDiffEdgeFixture()
		}
		if name == "/ws-view" {
			v = panelDiffViewFixture()
		}
		if name == "/ws-view-subblock" {
			v = panelDiffSubblockFixture()
		}
		regions, err := RenderRegions(v)
		if err != nil {
			t.Fatal(err)
		}
		shared, err := PageAssets()
		if err != nil {
			t.Fatal(err)
		}
		pages[name] = `<!DOCTYPE html><html><head><style>` + string(shared.CSS) + `</style></head><body>` + string(shared.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(v.Lang)) + `</script><script>` + string(shared.AnswersScript) + `</script><script>(function(){` + string(shared.FormScript) + `})();</script></body></html>`
	}
	mermaidName, mermaid := MermaidAsset()
	katexName, katex := KaTeXAsset()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.URL.Path == "/"+mermaidName || r.URL.Path == "/"+katexName {
			w.Header().Set("Content-Type", "application/javascript")
			if r.URL.Path == "/"+mermaidName {
				_, _ = w.Write(mermaid)
			} else {
				_, _ = w.Write(katex)
			}
			return
		}
		if page, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		if data, kind, ok := FrameAsset(strings.TrimPrefix(r.URL.Path, "/")); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/panel-diff.browser.cjs", srv.URL, os.Getenv("WS_PANEL_DIFF_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("panel diff Chromium: %v", err)
	}
}
