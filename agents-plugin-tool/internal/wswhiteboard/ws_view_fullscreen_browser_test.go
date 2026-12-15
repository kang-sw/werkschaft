//go:build browser

package wswhiteboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWSViewFullscreenBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	const source = "```mermaid\nflowchart LR\nMarkdown-->Lightbox\n```\n\n" + `<ws:view state="tab=first">
<v:tabs state="tab"><v:tab value="first" label="First"/><v:tab value="second" label="Second"/></v:tabs>
<v:article title="Surrounding prose"><v:beat title="Before">Prose outside the diagram.
<v:mermaid title="Live flow">
flowchart LR
 A-->B
 <v:node for="A" title="Alpha">Live Alpha detail.</v:node>
 <v:node for="B" title="Beta">Live Beta detail.</v:node>
 <v:scene title="Overview"/>
 <v:scene title="Beta lens" focus="B"/>
</v:mermaid>
</v:beat></v:article>
<v:mermaid title="Native sequence" height="260">
sequenceDiagram
 participant Alice
 participant Bob
 Alice->>Bob: Hello
 <v:node for="Alice" title="Alice">Native Alice detail. <v:tabs state="tab"><v:tab value="first" label="First state"/><v:tab value="second" label="Restored state"/></v:tabs></v:node>
 <v:node for="Bob" title="Bob">Native Bob detail.</v:node>
</v:mermaid>
<v:mermaid title="Story">
flowchart LR
 C-->D
 <v:beat title="First beat" focus="C">First narrative.</v:beat>
 <v:beat title="Second beat" focus="D">Second narrative.</v:beat>
</v:mermaid>
</ws:view>`
	state := &State{}
	mustApply(t, state, wsViewPanelCommand(source))
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if a.viewJSFile.name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("ws-view-classic.mjs not built; frontend build has not run")
		}
		t.Skip("ws-view-classic.mjs not built; frontend build has not run")
	}
	p := &pageData{}
	panel := p.panelHTML("plan", EntryView{Entry: wsViewStoredPanel(t, state)}, a)
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	// Real panel renderer and shared viewer; only lazy mounting/height transport
	// are supplied here, as in the existing standalone ws:view browser fixture.
	page := `<!doctype html><html data-theme="dark"><head><style>` + string(assets.CSS) + `
body{margin:0}main{width:520px;height:480px;overflow:auto}.panel-card{contain:paint;overflow:hidden}</style></head><body><main>` + string(panel) + `</main><script>
const source=document.querySelector('[data-srcdoc]'),frame=document.createElement('iframe');
frame.className='doc-frame';for(const a of source.attributes)if(!['data-srcdoc','data-sandbox'].includes(a.name))frame.setAttribute(a.name,a.value);
frame.setAttribute('sandbox',source.dataset.sandbox);frame.srcdoc=source.dataset.srcdoc;source.replaceWith(frame);
window.addEventListener('message',e=>{if(e.source!==frame.contentWindow)return;const m=e.data;if(m.wbDoc==='height')frame.style.height=m.height+'px';});
window.events=[];window.addEventListener('message',e=>events.push(e.data));
</script><script>` + string(assets.ViewerScript) + `</script></body></html>`
	mermaidName, mermaid := MermaidAsset()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			body := page
			if r.URL.Query().Has("legacy") {
				body = strings.Replace(body, string(assets.ViewerScript), "", 1)
			}
			_, _ = w.Write([]byte(body))
			return
		}
		if strings.TrimPrefix(r.URL.Path, "/") == mermaidName {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write(mermaid)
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ws-view-fullscreen.browser.cjs", srv.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("standalone fullscreen Chromium: %v", err)
	}
}
