package wsdashboard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/html"
)

func TestSearchPaletteAssets(t *testing.T) {
	tracker, err := dashboardTestAsset("assets/tracker.js")
	if err != nil {
		t.Fatal(err)
	}
	page, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := dashboardTestAsset("assets/tracker.css")
	if err != nil {
		t.Fatal(err)
	}
	hostCSS, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}

	// Unified Command Search + Mini-Assistant modal styles & bridges exist.
	for _, want := range []string{".cq-back {", ".cq-modal {", "z-index: var(--z-modal, 70);", ".cq-hpick {", ".cq-qstrip {"} {
		if !strings.Contains(string(hostCSS), want) {
			t.Errorf("host CSS lacks unified command modal rule %q", want)
		}
	}
	for _, want := range []string{"window.WsBoardPaletteBridge", "paletteHydrateOnce", "paletteRows", "palettePick", "parsed.content.querySelector", `p.open = true`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("host lacks board hydration bridge hook %q", want)
		}
	}
	for _, want := range []string{"function trackerSearchAll(", "searchAll: trackerSearchAll", "openItem: function", "function qShortcut("} {
		if !strings.Contains(string(tracker), want) {
			t.Errorf("tracker lacks unified modal search adapter %q", want)
		}
	}
	for _, want := range []string{"prefers-reduced-motion: reduce", ".palette-flash { animation: none; }"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("tracker CSS lacks board jump flash rule %q", want)
		}
	}

	// The renderer stays host-agnostic: the file hooks never enter tracker.js.
	for _, forbidden := range []string{"WsPreview", "/fs/"} {
		if strings.Contains(string(tracker), forbidden) {
			t.Errorf("tracker reaches the page's %q itself", forbidden)
		}
	}
}

func TestSearchDrawerSplitOwnership(t *testing.T) {
	for _, tc := range []struct {
		logical string
		owner   string
		markers []string
	}{
		{"dashboard.js", "dashboard-drawer.js", []string{"function drMax()", "function drHeaderBottom()"}},
		{"dashboard.js", "dashboard-tracker-palette.js", []string{"window.WsBoardPaletteBridge", "function paletteHydrateOnce("}},
		{"dashboard.css", "dashboard-command-modal.css", []string{".cq-comp-slot {", ".cq-hpick {"}},
	} {
		whole, err := dashboardTestAsset("assets/" + tc.logical)
		if err != nil {
			t.Fatal(err)
		}
		owner, err := dashboardFS.ReadFile("assets/" + tc.owner)
		if err != nil {
			t.Fatal(err)
		}
		opening, err := dashboardFS.ReadFile("assets/" + tc.logical)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range tc.markers {
			if strings.Count(string(whole), marker) != 1 || !strings.Contains(string(owner), marker) || strings.Contains(string(opening), marker) {
				t.Errorf("%q must occur once, in %s rather than the opening fragment", marker, tc.owner)
			}
		}
	}
}

func TestSearchPaletteChromeDeletions(t *testing.T) {
	tracker, err := dashboardTestAsset("assets/tracker.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := dashboardTestAsset("assets/tracker.css")
	if err != nil {
		t.Fatal(err)
	}
	hostCSS, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	page, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}

	// Retired 5-cell legacy palette & top-pulled search drawer must be gone.
	for _, removed := range []string{"tkqpop", "tkqin", "dr-search-palette", "tkqscope", "tkqjump", "function qStrip(", "function qEnterJump(", "tkqanswer", "searchAsk", "searchAnswerMount", "js.search.askhint"} {
		if strings.Contains(string(tracker), removed) {
			t.Errorf("retired tracker palette symbol remains: %s", removed)
		}
	}
	for _, removed := range []string{".tk.tk-palette", ".tk-qgrid", `grid-template-areas: "board content tracker"`, ".tk-qanswer", ".with-answer", ".tk-qcite", ".tk-qsources"} {
		if strings.Contains(string(css), removed) {
			t.Errorf("retired 5-cell palette CSS remains: %s", removed)
		}
	}
	for _, removed := range []string{".dr-search-handle", ".dr-fold.search", ".drawer.open.search"} {
		if strings.Contains(string(hostCSS), removed) {
			t.Errorf("retired search drawer CSS remains: %s", removed)
		}
	}
	for _, removed := range []string{"DR_SEARCH", "function paletteSearch(", "function searchAnswerClient(", "/search-answers/"} {
		if strings.Contains(string(page), removed) {
			t.Errorf("retired search drawer/answer JS remains: %s", removed)
		}
	}
}

// This adapter fixture parses production templates without starting a browser or
// daemon. Native disclosure/scroll geometry remains a separate acceptance check.
func TestSearchPaletteRenderedEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	state := &wswhiteboard.State{}
	apply := func(commands string) {
		t.Helper()
		_, problems := wswhiteboard.Apply(state, commands, wswhiteboard.Env{Now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)})
		if len(problems) != 0 {
			t.Fatal(problems)
		}
	}
	apply(`<wb:topic name="stream"><wb:log>Older-page needle</wb:log><wb:state value="waiting"/><wb:state value="discussing"/></wb:topic>`)
	for i := 0; i < wswhiteboard.HistoryWindow+8; i++ {
		apply(`<wb:topic name="stream"><wb:log>Padding log line</wb:log></wb:topic>`)
	}
	apply(`<wb:topic name="stream"><wb:panel recap="Earlier panel recap"><p>Historical payload needle</p></wb:panel><wb:panel id="p1" recap="Latest panel recap"><p>Latest payload needle</p><script>forbiddenScriptNeedle()</script></wb:panel><wb:log>Live log needle</wb:log></wb:topic>`)
	apply(`<wb:topic name="body"><wb:body><p>Migrated body needle</p></wb:body></wb:topic>`)
	view := wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, Location: time.UTC})
	// The legacy alias now produces an imported panel. Keep an unconverted
	// view too, so search still exercises the topic-owned body fallback.
	view.Topics = append(view.Topics, wswhiteboard.TopicView{Name: "legacy", Label: "Legacy", Doc: "<p>Topic-owned body needle</p>"})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	type domNode struct {
		Tag      string            `json:"tag,omitempty"`
		Text     string            `json:"text,omitempty"`
		Attrs    map[string]string `json:"attrs,omitempty"`
		Children []*domNode        `json:"children,omitempty"`
		Content  []*domNode        `json:"content,omitempty"`
	}
	frames := map[string]*domNode{}
	var convert func(*html.Node) *domNode
	var parse func(string) *domNode
	parse = func(source string) *domNode {
		n, err := html.Parse(strings.NewReader(source))
		if err != nil {
			t.Fatal(err)
		}
		return convert(n)
	}
	convert = func(n *html.Node) *domNode {
		out := &domNode{}
		if n.Type == html.TextNode {
			out.Text = n.Data
		} else if n.Type == html.ElementNode {
			out.Tag, out.Attrs = n.Data, map[string]string{}
			for _, a := range n.Attr {
				out.Attrs[a.Key] = a.Val
				if (a.Key == "data-srcdoc" || a.Key == "srcdoc") && frames[a.Val] == nil {
					frames[a.Val] = &domNode{}
					frames[a.Val] = parse(a.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.CommentNode || c.Type == html.DoctypeNode {
				continue
			}
			if n.Data == "template" {
				out.Content = append(out.Content, convert(c))
			} else {
				out.Children = append(out.Children, convert(c))
			}
		}
		return out
	}
	fixture := struct {
		Root   *domNode            `json:"root"`
		Frames map[string]*domNode `json:"frames"`
	}{parse(string(regions.Board)), frames}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "board-dom.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, "testdata/search-palette.test.cjs", file).CombinedOutput()
	if err != nil {
		t.Fatalf("rendered entry cases failed: %v\n%s", err, out)
	}
}

func TestSearchPaletteBehavior(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/search-palette.test.cjs locally")
	}
	out, err := exec.Command(node, "testdata/search-palette.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("palette cases failed: %v\n%s", err, out)
	}
}
