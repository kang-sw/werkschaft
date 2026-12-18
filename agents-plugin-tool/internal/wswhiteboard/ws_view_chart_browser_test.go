//go:build browser

package wswhiteboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Chart specs shared by the cases below; each exercises a different Vega-Lite
// shape (single bar view, temporal line, layered view with a legend-bound
// interactive selection).
const (
	chartBarSpec     = `{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"phase":"Parse","ms":12},{"phase":"Plan","ms":19},{"phase":"Render","ms":28},{"phase":"Paint","ms":9}]},"mark":"bar","encoding":{"x":{"field":"phase","type":"nominal","sort":null},"y":{"field":"ms","type":"quantitative","title":"ms"},"tooltip":[{"field":"phase"},{"field":"ms"}]}}`
	chartLineSpec    = `{"data":{"values":[{"t":"2026-12-01","p50":120},{"t":"2026-12-02","p50":132},{"t":"2026-12-03","p50":118},{"t":"2026-12-04","p50":141},{"t":"2026-12-05","p50":127}]},"mark":{"type":"line","point":true},"encoding":{"x":{"field":"t","type":"temporal","title":"day"},"y":{"field":"p50","type":"quantitative","title":"p50 ms"}}}`
	chartLayeredSpec = `{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"day":1,"series":"p50 latency","ms":110},{"day":1,"series":"p95 latency","ms":240},{"day":2,"series":"p50 latency","ms":118},{"day":2,"series":"p95 latency","ms":262},{"day":3,"series":"p50 latency","ms":104},{"day":3,"series":"p95 latency","ms":231},{"day":4,"series":"p50 latency","ms":121},{"day":4,"series":"p95 latency","ms":270}]},"layer":[{"params":[{"name":"pick","select":{"type":"point","fields":["series"]},"bind":"legend"}],"mark":"line","encoding":{"x":{"field":"day","type":"quantitative"},"y":{"field":"ms","type":"quantitative"},"color":{"field":"series","type":"nominal"},"opacity":{"condition":{"param":"pick","value":1},"value":0.25}}},{"mark":"point","encoding":{"x":{"field":"day","type":"quantitative"},"y":{"field":"ms","type":"quantitative"},"color":{"field":"series","type":"nominal"}}},{"mark":{"type":"rule","strokeDash":[4,4]},"encoding":{"y":{"datum":200}}}]}`
	chartHrefSpec    = `{"data":{"values":[{"k":"evil","v":3,"link":"javascript:window.__pwned=1"},{"k":"safe","v":5,"link":"https://chart-href.invalid/ok"}]},"mark":"bar","encoding":{"x":{"field":"k","type":"nominal"},"y":{"field":"v","type":"quantitative"},"href":{"field":"link"}}}`
)

// TestWSViewChartBrowser drives real <v:chart> frames (Apply -> panelHTML ->
// frameDocument) through one Chromium launch. The harness supplies only frame
// mounting, the wbDoc theme/height transport, the (4847) harness-imposed CSP
// with throwing Function/eval stubs, and a Remote Chat srcdoc built by the
// generated remote-chat bundle's own buildViewSrcdoc under VIEW_FRAME_CSP.
func TestWSViewChartBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	assets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.viewJSFile.name == "" || assets.chartJSFile.name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("ws-view-classic.mjs / ws-view-vega-lite-classic.mjs not built; frontend build has not run")
		}
		t.Skip("ws-view-classic.mjs / ws-view-vega-lite-classic.mjs not built; frontend build has not run")
	}
	// Both formats pass schema validation. Vega logs the spreadsheet format
	// error at runtime even when runAsync resolves.
	const axisSpec = `{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"k":"A","v":1.5},{"k":"B","v":2.5}]},"mark":"bar","encoding":{"x":{"field":"v","type":"quantitative","axis":{"format":".2f"}},"y":{"field":"k","type":"nominal"}}}`
	cases := map[string]string{
		"axis": `<ws:view>
<v:chart title="Valid axis">` + axisSpec + `</v:chart>
<v:chart title="Invalid axis">` + strings.Replace(axisSpec, ".2f", "#,##0.00", 1) + `</v:chart>
</ws:view>`,
		"currency": `<ws:view><v:article title="Pricing"><v:beat num="01" title="Cost">
<v:em>$1.26</v:em> per request, <v:metric label="Unit" value="$0.268"/>
<v:chart title="Spend">` + chartBarSpec + `</v:chart>
</v:beat></v:article></ws:view>`,
		"charts": "<ws:view>\n<v:chart title=\"Latency by phase\">\n" + chartBarSpec + "\n</v:chart>\n" +
			"<v:chart title=\"Daily p50\">\n" + chartLineSpec + "\n</v:chart>\n" +
			"<v:chart title=\"p50 vs p95\" height=\"260\">\n" + chartLayeredSpec + "\n</v:chart>\n</ws:view>",
		"bad": "<ws:view>\n<v:chart title=\"Broken JSON\">\n{\"mark\": \"bar\", \"data\": {\"values\": [1, 2,]\n</v:chart>\n" +
			"<v:chart title=\"Remote data\">\n{\"data\":{\"url\":\"https://chart-data.invalid/rows.json\"},\"mark\":\"bar\",\"encoding\":{\"x\":{\"field\":\"a\",\"type\":\"nominal\"},\"y\":{\"field\":\"b\",\"type\":\"quantitative\"}}}\n</v:chart>\n" +
			"<v:chart title=\"Hostile bind\">\n{\"params\":[{\"name\":\"x\",\"value\":\"1\",\"bind\":{\"input\":\"image\",\"src\":\"https://chart-bind.invalid/p.png\",\"onerror\":\"window.__pwned=1\"}}],\"data\":{\"values\":[{\"a\":\"x\",\"b\":1}]},\"mark\":\"bar\",\"encoding\":{\"x\":{\"field\":\"a\",\"type\":\"nominal\"},\"y\":{\"field\":\"b\",\"type\":\"quantitative\"}}}\n</v:chart>\n</ws:view>",
		"href": "<ws:view>\n<v:chart title=\"Links\">\n" + chartHrefSpec + "\n</v:chart>\n</ws:view>",
		"hidden": "<ws:view state=\"tab=table\">\n<v:tabs state=\"tab\"><v:tab value=\"table\" label=\"Table\"><v:card title=\"Rows\">Plain rows first.</v:card></v:tab>" +
			"<v:tab value=\"chart\" label=\"Chart\"><v:chart title=\"Deferred\">\n" + chartBarSpec + "\n</v:chart></v:tab></v:tabs>\n</ws:view>",
		"plain": "<ws:view>\n<v:card title=\"No charts\">Plain <b>card</b> without a chart.</v:card>\n<v:metric label=\"Rows\" value=\"42\"/>\n</ws:view>",
	}
	pages := map[string]string{}
	for name, source := range cases {
		state := &State{}
		mustApply(t, state, wsViewPanelCommand(source))
		p := &pageData{}
		panel := string(p.panelHTML("plan", EntryView{Entry: wsViewStoredPanel(t, state)}, assets))
		if want := name != "plain"; strings.Contains(panel, "wb-vega-lite-") != want {
			t.Fatalf("%s: chart bundle reference = %v, want %v", name, !want, want)
		}
		pages["/"+name] = chartHostPage(panel)
	}
	// Remote Chat: expose the bundle's own srcdoc builder and CSP constant to the
	// harness page. The bundle is the production artifact; only an export line is
	// appended so no Remote Chat code is reimplemented here.
	remotePath := filepath.Join("..", "wsdashboard", "assets", "generated", "remote-chat.mjs")
	remote, err := os.ReadFile(remotePath)
	if err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal(err)
		}
		t.Skip("remote-chat.mjs not built; frontend build has not run")
	}
	if !strings.Contains(string(remote), "function buildViewSrcdoc(") || !strings.Contains(string(remote), "var VIEW_FRAME_CSP =") {
		t.Fatal("remote-chat.mjs no longer declares buildViewSrcdoc / VIEW_FRAME_CSP at module scope; update the harness export shim")
	}
	remoteModule := string(remote) + "\nexport { buildViewSrcdoc as __chartTestBuildViewSrcdoc, VIEW_FRAME_CSP as __chartTestViewFrameCSP };\n"
	remoteSource, err := json.Marshal("<ws:view>\n<v:card title=\"Summary\">Before the chart.</v:card>\n<v:chart title=\"Latency by phase\">\n" + chartBarSpec + "\n</v:chart>\n</ws:view>")
	if err != nil {
		t.Fatal(err)
	}
	pages["/remote"] = `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;background:#141518}iframe{display:block;border:0;width:360px;height:640px}</style></head><body><script type="module">
import { __chartTestBuildViewSrcdoc as build, __chartTestViewFrameCSP as csp } from "/__remote-chat.mjs";
const frame = document.createElement("iframe");
frame.id = "frame";
frame.setAttribute("sandbox", "allow-scripts");
frame.srcdoc = build(` + string(remoteSource) + `, { theme: "dark", lang: "en" });
window.remoteCSP = csp;
window.events = [];
window.addEventListener("message", e => { if (e.source === frame.contentWindow) events.push(e.data); });
document.body.appendChild(frame);
window.frameMounted = true;
</script></body></html>`
	harnessPre := `(function(){var w=window;w.__csp=[];w.__errors=[];
document.addEventListener("securitypolicyviolation",function(e){w.__csp.push({d:e.violatedDirective,b:e.blockedURI,s:e.sample||""})});
w.addEventListener("error",function(e){w.__errors.push(String(e.message||e.error))});
w.addEventListener("unhandledrejection",function(e){w.__errors.push("rejection: "+String(e.reason&&e.reason.name||"")+" "+String(e.reason&&e.reason.message||e.reason))});
w.addEventListener("message",function(e){if(!e.data||e.data.chartHarnessProbe!==1)return;var r={},F=w.__harnessOrig?w.__harnessOrig.Function:Function;
try{F("return 1")();r.eval="ran"}catch(x){r.eval=x.name}
fetch(new URL("/__csp-probe",document.baseURI).href).then(function(){r.connect="ran"},function(x){r.connect=x.name}).then(function(){w.__probe=r})});})();`
	// The positive control runs from a page task (a host postMessage), because
	// DevTools-initiated evaluation is exempt from the document CSP.
	// Installed only after wb-vega-lite-*.js has executed, so bundle-import
	// idioms cannot false-fail; any later Function/eval use from page code
	// throws EvalError. Playwright's own evaluation driver (UtilityScript /
	// InjectedScript, which calls globalThis.eval) is passed through so the test
	// can still read frame state; product code never runs on that stack.
	harnessStub := `(function(){var w=window,F=Function,E=w.eval;w.__evalStubHits=[];w.__harnessOrig={Function:F,eval:E};
w.__wbVegaLiteLoadedBeforeStub=!!w.__wbVegaLite;
function driver(){return /UtilityScript|InjectedScript|__playwright/.test(String(new Error().stack))}
var stub=function(){if(driver())return F.apply(this,arguments);w.__evalStubHits.push("Function");throw new EvalError("harness stub: Function is forbidden")};
stub.prototype=F.prototype;
Object.defineProperty(F.prototype,"constructor",{value:stub,writable:true,configurable:true});
w.Function=stub;w.eval=function(x){if(driver())return E(x);w.__evalStubHits.push("eval");throw new EvalError("harness stub: eval is forbidden")};})();`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if page, ok := pages[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		switch r.URL.Path {
		case "/__chart-pre.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(harnessPre))
			return
		case "/__chart-stub.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(harnessStub))
			return
		case "/__remote-chat.mjs":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(remoteModule))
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/ws-view-chart.browser.cjs", srv.URL, assets.chartJSFile.name, os.Getenv("WS_VIEW_CHART_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("ws:view chart Chromium: %v", err)
	}
}

// chartHostPage mounts the panel's real frame document. Query parameters pick
// the frame width (w), theme, and whether the (4847) harness CSP is injected
// (csp=1): script-src admits exactly the served asset origin plus sha256
// hashes of any inline bootstrap the frame carries (no 'unsafe-eval', no
// 'self' because the sandboxed srcdoc frame is opaque-origin), connect-src
// 'none'. The throwing Function/eval stub script is inserted directly after the
// wb-vega-lite script tag.
func chartHostPage(panel string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;background:#15171c}iframe{display:block;border:0;height:900px}</style></head><body><div id="host">` + panel + `</div><script>
window.events=[];
(async function(){
const q=new URLSearchParams(location.search);
window.tone=q.get("theme")||"dark";
const width=q.get("w")||"760",csp=q.get("csp")==="1";
const src=document.querySelector("[data-srcdoc]"),key=src.dataset.docKey;
async function sha(text){const d=await crypto.subtle.digest("SHA-256",new TextEncoder().encode(text));let s="";for(const b of new Uint8Array(d))s+=String.fromCharCode(b);return "'sha256-"+btoa(s)+"'";}
let doc=src.dataset.srcdoc;
window.frameSrcdoc=doc;
if(csp){
 const inline=[...doc.matchAll(/<script>([\s\S]*?)<\/script>/g)].map(m=>m[1]);
 const hashes=await Promise.all(inline.map(sha));
 const policy=["script-src "+[location.origin].concat(hashes).join(" "),"connect-src 'none'","object-src 'none'"].join("; ");
 window.harnessPolicy=policy;
 const withMeta=doc.replace("<head>","<head><meta http-equiv=\"Content-Security-Policy\" content=\""+policy+"\"><script src=\"/__chart-pre.js\"><\/script>");
 const withStub=withMeta.replace(/(<script src="wb-vega-lite-[0-9a-f]{12}\.js"><\/script>)/,"$1<script src=\"/__chart-stub.js\"><\/script>");
 window.harnessInjected=withMeta!==doc&&withStub!==withMeta;
 doc=withStub;
}
const frame=document.createElement("iframe");frame.id="frame";frame.style.width=width+"px";
frame.setAttribute("sandbox",src.dataset.sandbox);frame.srcdoc=doc;src.replaceWith(frame);
function post(data){frame.contentWindow.postMessage(Object.assign({docKey:key},data),"*")}
window.switchTheme=t=>{window.tone=t;document.body.style.background=t==="light"?"#f3f3f0":"#15171c";post({wbDoc:"theme",theme:t})};
window.setFrameWidth=w=>{frame.style.width=w+"px"};
window.addEventListener("message",e=>{if(e.source!==frame.contentWindow)return;events.push(e.data);if(e.data.wbDoc==="height"){post({wbDoc:"theme",theme:tone});frame.style.height=Math.max(200,e.data.height+8)+"px"}});
frame.onload=()=>{switchTheme(tone);post({wbDoc:"size"})};
window.frameMounted=true;
})();
</script></body></html>`
}
