//go:build browser

package wswhiteboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Only frame mounting and message transport are supplied by the harness.
// Documents follow the real Apply -> renderPanel -> framedDoc path.
func TestWSViewBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	refDir := "../../../ai-docs/assets/mockups/261201/wb-diagram-syntax"
	index, err := os.ReadFile(filepath.Join(refDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{}
	for _, id := range []string{"s1", "s2", "s3"} {
		re := regexp.MustCompile(`(?s)<script[^>]*id="tpl-` + id + `"[^>]*>(.*?)</script>`)
		m := re.FindSubmatch(index)
		if m == nil {
			t.Fatal("reference template", id)
		}
		cases[id] = strings.TrimSpace(string(m[1]))
	}
	chips := `<ws:wref q="123">Question</ws:wref> <ws:wref p="3"/> <ws:wref topic="plan"/> <ws:wref e="12"/> <ws:wref q="999"/>`
	cases["phrasing"] = `<ws:view>
<v:compare>
 <v:card title="Inline">See <ws:wref q="123">Plan</ws:wref> today.</v:card>
 <v:card title="Mixed">See <ws:wref q="123">Plan</ws:wref> today.<ul><li>Next step</li></ul></v:card>
</v:compare>
<v:compare>
 <v:card title="Actions"><v:trigger>Open report</v:trigger> <v:trigger>View details</v:trigger> <v:trigger>Compare</v:trigger> <v:trigger>Export</v:trigger></v:card>
 <v:card title="Status"><v:badge tone="green">Ready</v:badge> <v:badge tone="blue">In progress</v:badge> <v:badge tone="amber">Needs review</v:badge> <v:badge>Draft</v:badge></v:card>
</v:compare>
</ws:view>`
	cases["refs"] = "<ws:view>\n<v:card title=\"Links\">" + chips + `</v:card>
<v:mermaid height="500">
flowchart LR
 A-->B
 <v:node for="A" title="Alpha" subtitle="open detail">` + chips + `</v:node>
 <v:node for="B" title="Beta">Second</v:node>
</v:mermaid>
<v:mermaid height="500">
flowchart LR
 C-->D
 <v:beat focus="C" title="First">` + chips + `</v:beat>
 <v:beat focus="D" title="Second">Done</v:beat>
</v:mermaid>
</ws:view>`
	cases["security"] = `<ws:view><v:card title="Safe"><b>Allowed bold</b><em>Allowed emphasis</em><x-unknown>Unwrapped</x-unknown><script>window.ATTACK=1</script><img src=x onerror="window.ATTACK=2"><a href="javascript:window.ATTACK=3">bad link</a><a href="data:text/html,bad">data link</a><iframe srcdoc="<script>window.ATTACK=4</script>">iframe content</iframe><style>body{display:none}</style><form>form content</form><span style="color:red" onclick="window.ATTACK=5" data-wb-nav="item-123">forged</span><a class="wbref" data-wb-nav="javascript:x">forged chip</a></v:card></ws:view>`
	native := map[string][3]string{
		"state":    {"stateDiagram-v2\n[*] --> Idle\nIdle --> Busy\nBusy --> [*]", "Idle", "Busy"},
		"class":    {"classDiagram\nAnimal <|-- Duck\nclass Animal\nclass Duck", "Animal", "Duck"},
		"er":       {"erDiagram\nCUSTOMER ||--o{ ORDER : places", "CUSTOMER", "ORDER"},
		"sequence": {"sequenceDiagram\nparticipant Alice\nparticipant Bob\nAlice->>Bob: Hello", "Alice", "Bob"},
		"gantt":    {"gantt\ndateFormat YYYY-MM-DD\nsection Work\nFirst :a1, 2026-01-01, 3d\nSecond :a2, after a1, 2d", "a1", "a2"},
	}
	for name, n := range native {
		cases[name] = fmt.Sprintf("<ws:view><v:mermaid height=\"480\">\n%s\n<v:node for=\"%s\" title=\"First\"><b>Detail</b></v:node><v:node for=\"%s\" title=\"Second\">Other</v:node><v:node for=\"Typo\" title=\"Missing\">Missing detail</v:node><v:scene title=\"First lens\" focus=\"%s\"/><v:scene title=\"Second lens\" focus=\"%s\"/></v:mermaid></ws:view>", n[0], n[1], n[2], n[1], n[2])
	}
	for name, src := range map[string]string{"timeline": "timeline\ntitle History\n2025 : Start\n2026 : Ship", "git": "gitGraph\ncommit\ncommit", "pie": "pie title Share\n\"A\" : 60\n\"B\" : 40", "mindmap": "mindmap\n root((Root))\n  Alpha\n  Beta"} {
		cases[name] = "<ws:view><v:mermaid height=\"480\">\n" + src + "\n<v:beat focus=\"OverviewA\" title=\"First\">Narrative one</v:beat><v:beat focus=\"OverviewB\" title=\"Second\">Narrative two</v:beat></v:mermaid></ws:view>"
	}
	cases["missing"] = `<ws:view><v:mermaid height="480">
flowchart LR
 A-->B
 <v:node for="A" title="Alpha">Detail A</v:node>
 <v:node for="Typo" title="Missing">Missing detail</v:node>
</v:mermaid></ws:view>`
	cases["declarations"] = `<ws:view><v:mermaid height="480">
flowchart LR
1 -- sends --> 2
<v:node for="1" title="One">First detail</v:node>
<v:node for="2" title="Two">Second detail</v:node>
<v:node for="sends" title="Label typo">Unresolved label detail</v:node>
</v:mermaid></ws:view>`
	cases["cards3tier"] = `<ws:view><v:article title="3-tier Option A cards">
Intro note with $E = mc^2$.
<v:mermaid height="560" title="3-tier Option A cards">
flowchart TD
  A --> B
  A --> C
  B --> D
  C --> D
  <v:node for="A" title="긴 한국어 제목과 English Title이 줄바꿈 없이 잘리지 않고 자연스럽게 표시되는 진입 단계" summary="Multi-line Tier 2 summary explaining the incoming request pipeline, validation latency, and state handoff." badge="Step 1" tone="blue">
    <v:kv k="Protocol" v="JSON-RPC 2.0" mono/>
    <v:kv k="Budget" v="12 ms p95" mono/>
    <ul>
      <li>Validates <code>session_key</code> and workspace lease before dispatch.</li>
      <li>Reference <ws:wref q="123">Question</ws:wref> and <a href="#item-123">Anchor link</a> inline.</li>
    </ul>
    <p>Inline math: <span class="ws-math ws-math-inline" data-ws-math="inline">E = mc^2</span>.</p>
  </v:node>
  <v:node for="B" title="Explicit Width &amp; Min-Height Floor" summary="Explicit w=420 and h=260 floor should never truncate." badge="Wide" tone="green" w="420" h="260">
    <p>Short Tier 3 body inside a taller explicit floor card.</p>
  </v:node>
  <v:node for="C" title="Compact Two-Tier Card" summary="No Tier 3 body so the recessed well is omitted cleanly." badge="Compact" tone="amber"/>
  <v:node for="D" title="Tall Unconstrained Aggregator Card" summary="Auto-measured offscreen height expands Dagre spacing with zero overlap." badge="Sink" tone="purple">
    <v:kv k="Merge" v="Deterministic serial plan" mono/>
    <v:kv k="Retries" v="Bounded 3 passes" mono/>
    <ul>
      <li>Collects branch diffs and verifies clean worktree state.</li>
      <li>Runs full unit and Chromium Playwright geometry sweeps.</li>
      <li>Emits final structured report with <code>box.w</code> and <code>box.h</code>.</li>
    </ul>
    <v:callout tone="blue" title="Invariant">Zero click gating for flowchart cards; native SVG diagrams keep detail panels.</v:callout>
  </v:node>
</v:mermaid>
</v:article></ws:view>`
	// Auto-height cases use the real Mermaid renderer and doc-frame sizing.
	for name, config := range map[string]struct {
		attrs string
		ranks int
		beats bool
	}{
		"auto-small":       {"", 2, false},
		"auto-token":       {` height=" AuTo "`, 2, false},
		"auto-medium":      {"", 4, false},
		"auto-tall":        {"", 15, false},
		"auto-explicit":    {` height="480"`, 4, false},
		"auto-explicit-px": {` height="480px"`, 4, false},
		"auto-beats":       {"", 4, true},
	} {
		var source strings.Builder
		fmt.Fprintf(&source, "<ws:view><v:article title=\"Height acceptance\"><v:mermaid%s>\n", config.attrs)
		direction := "TD"
		if strings.HasPrefix(name, "auto-explicit") {
			direction = "LR"
		}
		fmt.Fprintf(&source, "flowchart %s\n", direction)
		for i := 0; i < config.ranks-1; i++ {
			fmt.Fprintf(&source, " N%d --> N%d\n", i, i+1)
		}
		for i := 0; i < config.ranks; i++ {
			fmt.Fprintf(&source, `<v:node for="N%d" title="Step %d"/>`, i, i+1)
		}
		if config.beats {
			source.WriteString(`<v:beat title="First" focus="N0">First narrative.</v:beat><v:beat title="Last" focus="N3">Last narrative.</v:beat>`)
		}
		source.WriteString("</v:mermaid></v:article></ws:view>")
		cases[name] = source.String()
	}
	orbital, err := os.ReadFile("testdata/ws-view-orbital-article.md")
	if err != nil {
		t.Fatal(err)
	}
	cases["orbital"] = string(orbital)
	for _, lock := range []string{"true", "false"} {
		cases["depth-lock-"+lock] = `<ws:view><v:article title="Disclosure" depth-lock="` + lock + `"><v:deep summary="Lazy math">$E=mc^2$</v:deep></v:article></ws:view>`
		if warnings := viewSchemaWarnings(cases["depth-lock-"+lock]); len(warnings) != 0 {
			t.Fatalf("depth-lock=%s schema warnings: %v", lock, warnings)
		}
	}
	cases["article-extras"] = `<ws:view>
<v:article title="Article extras">
Direct article ` + "`inline`" + ` text.
<v:beat num="01" title="Editorial beat"><v:lead>Readable **Markdown** ` + "`thesis`" + `.</v:lead>

- Kept bullet with <v:em tone="ok">semantic emphasis</v:em>.

</v:beat>
<v:steps>
<v:step title="First step" tone="warn">Run ` + "`go test`" + ` with **flag**.</v:step>
<v:step title="Second step" tone="accent">Second step.</v:step>
<v:step num="09" title="Explicit step" tone="danger">Explicit number.</v:step>
</v:steps>
<v:callout title="Inline callout" tone="blue">Pass ` + "`-count=1`" + ` flag.</v:callout>
<v:deep summary="Inline deep" open>Check ` + "`deep`" + ` mode.</v:deep>
<v:card title="Inline card">Use ` + "`card`" + ` layout.</v:card>
<v:side>Side ` + "`inline`" + ` note.</v:side>
<v:box>Box ` + "`inline`" + ` note.</v:box>
<v:metric label="Energy" value="13.6" unit="eV" delta="−2.0" tone="ok"/>
<v:future-block>Kept inner text</v:future-block>

$\href{javascript:alert(1)}{bad}\htmlData{x=1}{y}$

<v:term label="Unsafe term" title="Inert SVG" formula="E=mc^2">
<svg viewBox="0 0 110 70" onload="window.ATTACK=8"><circle cx="30" cy="30" r="10" href="javascript:window.ATTACK=7" xlink:href="javascript:window.ATTACK=6"/><foreignObject><script>window.ATTACK=9</script></foreignObject></svg>

<a href="javascript:window.ATTACK=10">x</a>
</v:term>

<p>before <v:term label="Block definition"><p>definition</p><svg viewBox="0 0 10 10"><circle r="2"/></svg></v:term> after</p>

<p>Self <v:term label="Bound" title="x > 0" formula="x > 0"/> then <v:term label="Next" title="p > q"><p>Second body</p></v:term> end</p>

<v:mermaid height="320">
flowchart LR
 A-->B
<v:beat focus="A" title="Camera one">First camera beat</v:beat>
<v:beat focus="B" title="Camera two">Second camera beat</v:beat>
</v:mermaid>
</v:article>
</ws:view>`
	plain := "# H1\n\n## H2\n\n### H3\n\n#### H4\n\n##### H5\n\n###### H6\n\n한국어 문장은 단어를 보존하고 패널의 전체 너비를 사용합니다. 긴 설명도 자연스럽게 읽습니다.\n\n"
	compact := `<div class="opt"><div class="md"><h2>Compact option</h2><p>Small paragraph</p><p>Second paragraph</p></div></div>`
	cases["plain-math-md"] = plain + "$E = mc^2$\n\n$$\\int_0^\\infty e^{-x}\\,dx = 1$$\n\nCurrency $5 and $10\n\n" + compact
	cases["plain-nomath-md"] = plain + "Plain prose without formulas.\n\n" + compact
	cases["mixed"] = "```mermaid\nflowchart LR\nX[Static X]-->Y[Static Y]\n```\n\n" + cases["s1"] + "\n\n" + cases["class"]
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.viewJSFile.name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("ws-view-classic.mjs not built; frontend build has not run")
		}
		t.Skip("ws-view-classic.mjs not built; frontend build has not run")
	}
	pages := map[string]string{}
	for name, source := range cases {
		state := &State{}
		mustApply(t, state, wsViewPanelCommand(source))
		e := wsViewStoredPanel(t, state)
		p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
		panel := p.panelHTML("plan", EntryView{Entry: e}, assets)
		pages["/"+name] = `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;background:#15171c}#host{height:100vh;overflow:auto}iframe{display:block;border:0;width:100%;height:1800px}</style></head><body><div id="host">` + string(panel) + `<div style="height:1600px" aria-hidden="true"></div></div><script>
window.events=[];window.mode=new URLSearchParams(location.search).get("hidden");window.tone=new URLSearchParams(location.search).get("theme")||"dark";
window.maximized=new URLSearchParams(location.search).get("max")==="1";
var host=document.getElementById("host"),src=document.querySelector("[data-srcdoc]"),frameKey=src.dataset.docKey,frame=document.createElement("iframe");frame.id="frame";frame.setAttribute("sandbox",src.dataset.sandbox);frame.srcdoc=src.dataset.srcdoc;src.replaceWith(frame);
function post(data){frame.contentWindow.postMessage(Object.assign({docKey:frameKey},data),"*")}
function size(){post({wbDoc:"size",maximized})}
window.scrollHostTo=y=>{host.scrollTop=y};
if(maximized)frame.style.height="560px";
if(mode==="display")frame.style.display="none";if(mode==="zero"){frame.style.width="0";frame.style.height="0";}
window.reveal=()=>{mode="";frame.style.display="block";frame.style.width="100%";frame.style.height=maximized?"560px":"1800px";size()};
window.switchTheme=t=>{window.tone=t;document.body.style.background=t==="light"?"#ffffff":"#15171c";post({wbDoc:"theme",theme:t})};
window.addEventListener("message",e=>{if(e.source!==frame.contentWindow)return;events.push(e.data);if(e.data.wbDoc==="height"){post({wbDoc:"theme",theme:tone});if(!mode&&!maximized)frame.style.height=Math.max(200,e.data.height+8)+"px"}});
frame.onload=()=>{switchTheme(tone);size()};
</script></body></html>`
	}
	mermaidName, mermaid := MermaidAsset()
	katexName, katex := KaTeXAsset()
	var katexHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if page, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		if r.URL.Path == "/__katex-hits" {
			_, _ = fmt.Fprint(w, katexHits.Load())
			return
		}
		if r.URL.Path == "/__katex-reset" {
			katexHits.Store(0)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/orbital-reference/") {
			http.StripPrefix("/orbital-reference/", http.FileServer(http.Dir("../../../ai-docs/assets/mockups/261202/ws-view-orbital-v2"))).ServeHTTP(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == katexName {
			katexHits.Add(1)
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write(katex)
			return
		}
		if name == mermaidName || r.URL.Path == "/reference/mermaid.min.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write(mermaid)
			return
		}
		if data, kind, ok := FrameAsset(name); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		if r.URL.Path == "/reference/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(index)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/reference/") {
			http.ServeFile(w, r, filepath.Join(refDir, filepath.Base(r.URL.Path)))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/ws-view.browser.cjs", srv.URL, os.Getenv("WS_VIEW_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("ws:view Chromium: %v", err)
	}
}
