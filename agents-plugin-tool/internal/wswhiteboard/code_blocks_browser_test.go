//go:build browser

package wswhiteboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func wrapCodeBlockFrameHost(bodyHTML string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><style>
html,body{margin:0;background:#15171c}
#host{width:100%}
iframe{display:block;border:0;width:100%;height:1800px}
</style></head><body><div id="host">` + bodyHTML + `<textarea id="paste-probe" style="position:fixed;bottom:0;left:0;width:80px;height:24px;opacity:0"></textarea></div><script>
window.events=[];
window.tone=new URLSearchParams(location.search).get("theme")||"dark";
var src=document.querySelector("[data-srcdoc]"),frameKey=src.dataset.docKey,frame=document.createElement("iframe");
frame.id="frame";
frame.setAttribute("sandbox",src.dataset.sandbox);
frame.srcdoc=src.dataset.srcdoc;
src.replaceWith(frame);
function post(data){frame.contentWindow.postMessage(Object.assign({docKey:frameKey},data),"*");}
window.switchTheme=t=>{window.tone=t;document.body.style.background=t==="light"?"#ffffff":"#15171c";post({wbDoc:"theme",theme:t});};
window.addEventListener("message",e=>{if(e.source!==frame.contentWindow)return;events.push(e.data);if(e.data.wbDoc==="height"){post({wbDoc:"theme",theme:tone});frame.style.height=Math.max(200,e.data.height+8)+"px";}});
frame.onload=()=>{switchTheme(tone);post({wbDoc:"size",maximized:false});};
</script></body></html>`
}

// TestCodeBlocksBrowser exercises production Go syntax rendering, page-code.css,
// code.js, and compiled ws-view-classic.mjs inside opaque-origin sandboxed
// srcdoc frames in headless Chromium.
func TestCodeBlocksBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	pwModule := wstestutil.RequirePlaywrightEnv(t, "CODE_BLOCK_PLAYWRIGHT_MODULE")
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.viewJSFile.name == "" {
		t.Fatal("ws-view-classic.mjs not built; frontend build has not run")
	}

	const goFence = "```go\n" +
		"package main\n\n" +
		"/* multiline comment\n\n" +
		"   spanning across blank line */\n" +
		"import \"fmt\"\n\n" +
		"func buildGreeting(count int) string {\n" +
		"\tif count <= 0 {\n" +
		"\t\treturn \"hello from an intentionally very long wrapped Go string literal that definitely exceeds three hundred pixels in narrow layout\"\n" +
		"\t}\n" +
		"\treturn fmt.Sprintf(\"count=%d ok=%v len=%d\", count, true, len(\"abc\"))\n" +
		"}\n" +
		"```\n"

	const xmlFence = "```xml\n" +
		"<!-- xml comment -->\n" +
		"<v:card title=\"Alpha\" id=\"42\">Body</v:card>\n" +
		"```\n"

	const cFence = "```c\n" +
		"#include <stdio.h>\n\n" +
		"int main(void) {\n" +
		"\tprintf(\"ok %d\\n\", 7);\n" +
		"\treturn 0;\n" +
		"}\n" +
		"```\n"

	const diffFence = "```diff\n" +
		"@@ -1,2 +1,2 @@\n" +
		"-old line before change\n" +
		"+new line after change with enough extra text to wrap cleanly inside a three hundred pixel viewport\n" +
		"```\n"

	const shFence = "```sh\n" +
		"echo \"single line\"\n" +
		"```\n"

	const plainFence = "```\n" +
		"plain line one\n\n" +
		"plain line three with an intentionally long unhighlighted segment that wraps cleanly inside a narrow 300px frame without horizontal overflow\n" +
		"```\n"

	const longLangFence = "```very-long-custom-language-badge-truncation-check\n" +
		"token_a\n" +
		"token_b\n" +
		"```\n"

	const rawTSPre = `<pre><code class="language-ts"><span class="wb-hl-k">const</span> <span class="wb-hl-nf">fn</span> = () =&gt; <span class="wb-hl-c">/* raw start` + "\n\n" + `<span class="wb-hl-s">nested` + "\n" + `end</span> */</span> <span class="wb-hl-s">"raw pre code long string that wraps cleanly across multiple lines inside narrow 300px frame"</span>;</code></pre>`
	const rawPlainPre = `<pre><code>raw alpha` + "\n\n" + `raw gamma</code></pre>`
	const rawSinglePre = `<pre><code>raw single</code></pre>`

	wsViewSource := "<ws:view>\n<v:article title=\"Code blocks acceptance\">\n\n" +
		goFence + "\n" +
		xmlFence + "\n" +
		cFence + "\n" +
		diffFence + "\n" +
		shFence + "\n" +
		plainFence + "\n" +
		longLangFence + "\n" +
		rawTSPre + "\n\n" +
		rawPlainPre + "\n\n" +
		rawSinglePre + "\n" +
		"</v:article>\n</ws:view>"

	wsState := &State{}
	mustApply(t, wsState, wsViewPanelCommand(wsViewSource))
	wsEntry := wsViewStoredPanel(t, wsState)
	p := &pageData{}
	wsPanel := p.panelHTML("plan", EntryView{Entry: wsEntry}, assets)

	regularBody := "# Regular Markdown Code Blocks\n\n" +
		goFence + "\n" +
		xmlFence + "\n" +
		cFence + "\n" +
		diffFence + "\n" +
		shFence + "\n" +
		plainFence + "\n" +
		"<pre><code>regular raw line 1\n\nregular raw line 3</code></pre>\n"
	regState := &State{
		Seq:    2,
		Topics: []TopicDoc{{Name: "doc", Body: regularBody, Changed: 2}},
	}
	regRegions, err := RenderRegions(BuildView(regState, ViewInput{Layout: LayoutFull, ReplyID: "cb-reg"}))
	if err != nil {
		t.Fatal(err)
	}

	mixedSource := "Regular markdown block before view:\n\n" +
		goFence + "\n" +
		"<ws:view>\n<v:article title=\"Mixed view\">\n\n" +
		goFence + "\n" +
		"</v:article>\n</ws:view>"
	mixedState := &State{}
	mustApply(t, mixedState, wsViewPanelCommand(mixedSource))
	mixedEntry := wsViewStoredPanel(t, mixedState)
	mixedPanel := (&pageData{}).panelHTML("plan", EntryView{Entry: mixedEntry}, assets)

	pages := map[string]string{
		"/ws-view":    wrapCodeBlockFrameHost(string(wsPanel)),
		"/regular-md": wrapCodeBlockFrameHost(string(regRegions.Board)),
		"/mixed":      wrapCodeBlockFrameHost(string(mixedPanel)),
	}

	mermaidName, mermaid := MermaidAsset()
	katexName, katex := KaTeXAsset()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if page, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == mermaidName {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write(mermaid)
			return
		}
		if name == katexName {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write(katex)
			return
		}
		if data, kind, ok := FrameAsset(name); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/code-blocks.browser.cjs", srv.URL, pwModule)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("code-blocks Chromium: %v", err)
	}
}
