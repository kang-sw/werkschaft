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
	"testing"
	"time"
)

// Only frame mounting and message transport are supplied by the harness.
// Documents follow the real Apply -> renderPanel -> framedDoc path.
func TestWSViewBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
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
	cases["mixed"] = "```mermaid\nflowchart LR\nX[Static X]-->Y[Static Y]\n```\n\n" + cases["s1"] + "\n\n" + cases["class"]
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for name, source := range cases {
		state := &State{}
		mustApply(t, state, wsViewPanelCommand(source))
		e := wsViewStoredPanel(t, state)
		p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
		panel := p.panelHTML("plan", EntryView{Entry: e}, assets)
		pages["/"+name] = `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;background:#15171c}iframe{display:block;border:0;width:100%;height:1800px}</style></head><body>` + string(panel) + `<script>
window.events=[];window.mode=new URLSearchParams(location.search).get("hidden");window.tone=new URLSearchParams(location.search).get("theme")||"dark";
var src=document.querySelector("[data-srcdoc]"),frameKey=src.dataset.docKey,frame=document.createElement("iframe");frame.id="frame";frame.setAttribute("sandbox",src.dataset.sandbox);frame.srcdoc=src.dataset.srcdoc;src.replaceWith(frame);
if(mode==="display")frame.style.display="none";if(mode==="zero"){frame.style.width="0";frame.style.height="0";}
window.reveal=()=>{mode="";frame.style.display="block";frame.style.width="100%";frame.style.height="1800px";frame.contentWindow.postMessage({docKey:frameKey,wbDoc:"size"},"*")};
window.switchTheme=(tone)=>{window.tone=tone;document.body.style.background=tone==="light"?"#ffffff":"#15171c";frame.contentWindow.postMessage({docKey:frameKey,wbDoc:"theme",theme:tone},"*")};
window.addEventListener("message",e=>{if(e.source!==frame.contentWindow)return;events.push(e.data);if(e.data.wbDoc==="height"){frame.contentWindow.postMessage({docKey:frameKey,wbDoc:"theme",theme:tone},"*");if(!mode)frame.style.height=Math.max(200,e.data.height+8)+"px";}});
frame.onload=()=>{switchTheme(tone);frame.contentWindow.postMessage({docKey:frameKey,wbDoc:"size"},"*");};
</script></body></html>`
	}
	mermaidName, mermaid := MermaidAsset()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if page, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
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
