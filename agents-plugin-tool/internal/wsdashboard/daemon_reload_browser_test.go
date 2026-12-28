//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercises the production assets handler and toast surface across real page reloads.
func TestDaemonReloadToastBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	read := func(name string) string {
		b, err := os.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	stream := read("dashboard-stream-reload.js") + read("dashboard-stream-connect.js")
	helpers := stream[strings.Index(stream, "  var lastBootId"):strings.Index(stream, "  var mainStream")]
	handler := stream[strings.Index(stream, "    function onAssets"):strings.Index(stream, "    // A WebSocket handshake")]
	drafts := read("dashboard-drafts-recovery.js")
	frameAPI := drafts[strings.Index(drafts, "    window.wsPrepareSessionLeave"):strings.Index(drafts, "    window.wsCanCacheSession")]
	// The frame runs the production prepare/finish API against real IndexedDB
	// transactions. Explicit gates control completion; no scheduler sleeps.
	frameHTML := `<textarea id="frame-draft"></textarea><script>
 var draftUnsaved=false,draftDetached=false,draftTimer=null;
 var outboxInFlight=()=>false, outboxUnsent=()=>false, behavior="", started=false, finished=false, releaseSave;
 var db, input=document.querySelector("#frame-draft");
 // wsFinishSessionLeave clears this session's unload journal; the record lives
 // in sessionStorage so it outlasts the shell reload that follows.
 var rid="reload-frame";
 function clearOwnUnloadJournal(id){sessionStorage.setItem("fixture.clearedJournal",id)}
 // The prepare API re-captures the draft around each write and reads its answers.
 function readDraft(){return {text:input.value,answers:{}}}
 var draftReady=new Promise((resolve,reject)=>{
   var req=indexedDB.open("reload-drafts",1);
   req.onupgradeneeded=()=>req.result.createObjectStore("drafts");
   req.onerror=()=>reject(req.error);
   req.onsuccess=()=>{
     db=req.result;
     var get=db.transaction("drafts").objectStore("drafts").get("text");
     get.onsuccess=()=>{input.value=get.result||"";resolve()};
     get.onerror=()=>reject(get.error);
   };
 });
 function saveDraft() {
   started=true;
   if(behavior==="throw"){finished=true;throw Error("synchronous persistence failure")}
   if(behavior==="reject"){finished=true;return Promise.reject(Error("rejected persistence"))}
   return (behavior==="delay"?new Promise(r=>releaseSave=r):Promise.resolve()).then(()=>new Promise(resolve=>{
     var tx=db.transaction("drafts","readwrite");
     tx.objectStore("drafts").put(input.value,"text");
     tx.oncomplete=()=>{draftUnsaved=false;finished=true;resolve(true)};
     tx.onabort=()=>{draftUnsaved=true;finished=true;resolve(false)};
     if(behavior==="abort")tx.abort();
   }));
 }
 ` + frameAPI + `</script>`
	html := `<html data-assets="a"><body><div id="dash-banner" hidden></div><textarea id="draft"></textarea><iframe id="session-frame" src="/frame"></iframe><style>` + read("dashboard-menus.css") + `</style><script>` + read("toast.js") + `
 var root=document.documentElement, shell=false, shOn=null, draftDetached=false;
 var wsT=(key,v)=>key==="js.web.reload"?"Reload":"Daemon reloaded"+(v?" ("+v+")":"");
 var holdsDraft=()=>!!document.querySelector("#draft").value, shDrafts=()=>false;
 var banner=t=>{let b=document.querySelector("#dash-banner");b.hidden=false;b.textContent=t};
 var boardSaveReload=()=>{};
 var draftReady=Promise.resolve();
 var saveDraft=()=>Promise.resolve(true);
 ` + helpers + handler + `
 onAssets({id:"a",bootId:"first"});
 </script></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/frame" {
			w.Write([]byte(frameHTML))
			return
		}
		w.Write([]byte(html))
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "-e", `
 const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
 (async()=>{
 const browser=await chromium.launch({headless:true});
 try {
 const page=await browser.newPage();
 const assert=(v,m)=>{if(!v)throw Error(m)};
 await page.goto(process.argv[1]);
 assert(await page.locator(".wstoast").count()===0,"initial silent");
 await page.evaluate(()=>onAssets({id:"a",bootId:"first"}));
 assert(await page.locator(".wstoast").count()===0,"same boot silent");
 // Same-asset bootId change forces reload when clean and shows post-reload toast once.
 await Promise.all([page.waitForNavigation(),page.evaluate(()=>onAssets({id:"a",bootId:"second",version:"1.2.3"}))]);
 assert(await page.locator(".wstoast").count()===1,"restart reload toast");
 const box=await page.locator(".wstoasts").evaluate(e=>{let s=getComputedStyle(e);return [s.right,s.bottom,s.zIndex]});
 assert(JSON.stringify(box)===JSON.stringify(["16px","18px","91"]),"bottom right "+box);
 assert(await page.evaluate(()=>sessionStorage.getItem("ws.dashboard.reloadedToast"))===null,"consumed");
 await page.reload();
 assert(await page.locator(".wstoast").count()===0,"once");
 // Different-asset bootId change also reloads and shows post-reload toast once.
 await Promise.all([page.waitForNavigation(),page.evaluate(()=>onAssets({id:"b",bootId:"third",version:"2.0"}))]);
 assert(await page.locator(".wstoast").count()===1,"reload marker toast");
 assert(await page.evaluate(()=>sessionStorage.getItem("ws.dashboard.reloadedToast"))===null,"consumed again");
 await page.reload();
 assert(await page.locator(".wstoast").count()===0,"once again");
 // Held draft defers reload, retains draft, shows banner + reload action, and survives failed save.
 await page.fill("#draft","precious draft");
 await page.evaluate(()=>onAssets({id:"c",bootId:"fourth"}));
 assert(await page.inputValue("#draft")==="precious draft","draft retained");
 assert(await page.locator("#dash-banner").isVisible(),"banner retained");
 assert(await page.locator(".wst-act").textContent()==="Reload","reload action");
 await page.evaluate(()=>{saveDraft=()=>{window.failedSaveCalled=true;return Promise.resolve(false)}});
 await page.click(".wst-act");
 await page.waitForFunction(()=>window.failedSaveCalled);
 assert(await page.inputValue("#draft")==="precious draft","failed save retained");
 await page.evaluate(()=>{saveDraft=()=>Promise.resolve(true);onAssets({id:"c",bootId:"fifth"})});
 await Promise.all([page.waitForNavigation(),page.click(".wst-act")]);
 // Loop-guard keys by (id, bootId): exact repeat banners, fresh bootId reloads.
 await page.evaluate(()=>{sessionStorage.setItem(ASSETS_TRIED,"d:sixth");onAssets({id:"d",bootId:"sixth"})});
 assert(await page.locator("#dash-banner").isVisible(),"tried-assets banner");
 assert(await page.locator(".wst-act").textContent()==="Reload","tried-assets action");
 await Promise.all([page.waitForNavigation(),page.evaluate(()=>onAssets({id:"d",bootId:"seventh",version:"2.1"}))]);
 assert(await page.locator(".wstoast").count()===1,"fresh bootId reloaded despite older ASSETS_TRIED");
 await page.evaluate(()=>sessionStorage.setItem("ws.dashboard.reloadedToast",JSON.stringify({timestamp:Date.now()-31000})));
 await page.reload();
 assert(await page.locator(".wstoast").count()===0,"stale marker silent");

 // An actual same-origin frame persists its draft across shell navigation.
 await page.evaluate(async()=>{
   var frame=document.querySelector("#session-frame");
   await frame.contentWindow.draftReady;
   shell=true;shOn={el:frame};shDrafts=()=>true;
   frame.contentWindow.input.value="framed precious draft";
 });
 for(const failure of ["throw","reject","abort","missing"]) {
   await page.evaluate(failure=>{
     var f=shOn.el.contentWindow;f.behavior=failure;f.started=false;f.finished=false;
     if(failure==="missing") f.wsPrepareSessionLeave=null;
     onAssets({id:"framed",bootId:failure});
   },failure);
   await page.click(".wst-act");
   if(failure!=="missing") await page.waitForFunction(()=>shOn.el.contentWindow.finished);
   assert(await page.evaluate(()=>!draftDetached&&!shOn.el.contentWindow.draftDetached),"preparation failure stays attached "+failure);
   assert(await page.locator("#session-frame").contentFrame().locator("#frame-draft").inputValue()==="framed precious draft","frame draft retained "+failure);
 }
 // Restore the production API by reloading only the fixture frame, then gate
 // an IndexedDB write so the shell must wait for successful completion.
 await page.locator("#session-frame").evaluate(el=>el.contentWindow.location.reload());
 await page.waitForFunction(()=>typeof document.querySelector("#session-frame").contentWindow.wsPrepareSessionLeave==="function");
 await page.evaluate(async()=>{
   var f=shOn.el.contentWindow;await f.draftReady;
   f.input.value="framed precious draft";f.behavior="delay";
   onAssets({id:"framed",bootId:"delayed"});
 });
 await page.click(".wst-act");
 await page.waitForFunction(()=>shOn.el.contentWindow.started);
 assert(await page.evaluate(()=>!draftDetached&&!shOn.el.contentWindow.draftDetached),"waits for frame persistence");
 assert(await page.evaluate(()=>sessionStorage.getItem("fixture.clearedJournal"))===null,"unload journal kept until leave finishes");
 await Promise.all([page.waitForNavigation(),page.evaluate(()=>shOn.el.contentWindow.releaseSave())]);
 assert(await page.evaluate(()=>sessionStorage.getItem("fixture.clearedJournal"))==="reload-frame","leave clears own unload journal");
 await page.evaluate(()=>document.querySelector("#session-frame").contentWindow.draftReady);
 assert(await page.locator("#session-frame").contentFrame().locator("#frame-draft").inputValue()==="framed precious draft","frame draft recovered after navigation");
 console.log("PASS framed throw/reject/aborted transaction/missing API, delayed persistence, draft recovery after shell reload");
 console.log("PASS initial, same boot, same-id boot reload, bottom-right, auto-reload once, draft-held action, (id,bootId) loop-guard, stale marker");
 }finally{await browser.close()}
 })().catch(e=>{console.error(e);process.exit(1)});
 `, srv.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}

// TestDaemonReloadShellBannerAndSkewGuardBrowser renders the real production
// shell template, CSS, and WebSocket stream client in Chromium to verify:
//   - a daemon swap while a framed session holds a draft reveals a visible,
//     properly positioned #dash-banner (and reload button) without overlapping
//     the topbar or docked rail in dark and light themes;
//   - post-swap region and rail-rows payloads never mutate #rail while skewed;
//   - clearing the framed session's draft triggers the deferred shell reload
//     automatically and shows the post-reload confirmation toast once.
func TestDaemonReloadShellBannerAndSkewGuardBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)

	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	initialAssetsID := assets.data.ID

	var mu sync.Mutex
	conns := map[*websocket.Conn]struct{}{}
	currentBoot := "boot-1"
	currentID := initialAssetsID
	currentVersion := "0.55.0"
	railHTML := `<div class="r-rail" id="r-rail"><div class="rail-session-panel"><div class="rlist" id="rlist"><a class="rs" data-rid="s1" href="/s/s1"><span class="rn">Pre-swap session</span></a></div></div></div>`
	initialRail := renderedRegion{HTML: template.HTML(railHTML), Hash: "rail-h1"}

	broadcast := func(event string, data any) {
		mu.Lock()
		list := make([]*websocket.Conn, 0, len(conns))
		for c := range conns {
			list = append(list, c)
		}
		mu.Unlock()
		for _, c := range list {
			_ = websocket.JSON.Send(c, map[string]any{"event": event, "data": data})
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"entries":[],"memos":[],"writable":true}`)
			return
		}
		page, err := renderShellPage(shellPageData{
			Lang:    "en",
			Src:     "/fixture-frame",
			Title:   "Shell daemon swap fixture",
			regions: regionSet{regionRail: initialRail},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	})
	mux.HandleFunc("/fixture-frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><body>
<textarea id="frame-draft"></textarea>
<script>
  var input = document.getElementById("frame-draft");
  window.wsHoldsDraft = function () { return !!input.value; };
  window.wsSaveBoardReload = function () {};
  window.wsPrepareSessionLeave = function () { return Promise.resolve(false); };
  window.wsFinishSessionLeave = function () {};
  window.wsMarkAssetsSkewed = function () { window.__frameSkewed = true; };
</script></body></html>`)
	})
	mux.Handle("/rail/events", websocket.Handler(func(ws *websocket.Conn) {
		mu.Lock()
		conns[ws] = struct{}{}
		boot, id, ver := currentBoot, currentID, currentVersion
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(conns, ws)
			mu.Unlock()
		}()
		_ = websocket.JSON.Send(ws, map[string]any{"event": "assets", "data": map[string]any{"id": id, "bootId": boot, "version": ver}})
		_ = websocket.JSON.Send(ws, map[string]any{"event": "region", "data": map[string]any{"name": "rail", "hash": initialRail.Hash, "html": initialRail.HTML}})
		_ = websocket.JSON.Send(ws, map[string]any{"event": "memos", "data": map[string]any{"sentinel": "boot-ready:" + boot}})
		var msg map[string]any
		for {
			if err := websocket.JSON.Receive(ws, &msg); err != nil {
				return
			}
		}
	}))
	mux.HandleFunc("/test/swap", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if b := r.URL.Query().Get("boot"); b != "" {
			currentBoot = b
		}
		if id := r.URL.Query().Get("id"); id != "" {
			currentID = id
		}
		if v := r.URL.Query().Get("version"); v != "" {
			currentVersion = v
		}
		boot, id, ver := currentBoot, currentID, currentVersion
		mu.Unlock()
		broadcast("assets", map[string]any{"id": id, "bootId": boot, "version": ver})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/test/push-skewed-rail", func(w http.ResponseWriter, r *http.Request) {
		broadcast("region", map[string]any{
			"name": "rail",
			"hash": "rail-skew-region",
			"html": `<div class="r-rail" id="r-rail"><div class="rail-session-panel"><div class="rlist" id="rlist"><a class="rs" data-rid="s1" href="/s/s1"><svg><use href="#i-rail-exec"/></svg><span class="d-ebn-sub">SKEWED-REGION-HTML</span></a></div></div></div>`,
		})
		broadcast("rail-rows", map[string]any{
			"hash":  "rail-skew-rows",
			"order": []string{"s1"},
			"rows":  []map[string]any{{"key": "s1", "hash": "k-skew", "html": `<a class="rs" data-rid="s1" href="/s/s1"><svg><use href="#i-rail-exec"/></svg><span class="d-ebn-sub">SKEWED-RAIL-ROWS</span></a>`}},
		})
		// Sentinel event delivered in order on the same WebSocket so the browser
		// knows both skewed payloads have been processed without any sleep.
		broadcast("memos", map[string]any{"sentinel": "after-skew"})
		w.WriteHeader(http.StatusNoContent)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "-e", `
 const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
 (async()=>{
 const browser=await chromium.launch({headless:true});
 try {
 const page=await browser.newPage({viewport:{width:1680,height:960}});
 const assert=(v,m)=>{if(!v)throw Error(m)};
 const pageErrors=[];
 page.on("pageerror",e=>{pageErrors.push(e.message);console.error("PAGEERROR:",e.message,e.stack)});
 page.on("console",m=>{if(m.type()==="error")console.error("CONSOLE:",m.text())});
 await page.addInitScript(()=>{
   if(!window.WsTextFile){
     window.WsTextFile=Object.fromEntries([
       "isValidTextAttachmentName","textAttachmentBaseName","cleanTextFileName",
       "countTextFileLines","decodeUtf8PrefixTrimmed","decodeUtf8Fatal",
       "parseTextBlocks","stripTextBlocks","planSendTextBudget","skipTextFile"
     ].map(n=>[n,()=>""]));
   }
   window.__sentinels=[];
   document.addEventListener("ws-memos",e=>{if(e.detail&&e.detail.sentinel)window.__sentinels.push(e.detail.sentinel)});
 });
 await page.goto(process.argv[1]);
 // Wait deterministically for the shell WebSocket stream to deliver initial assets+rail and the frame to load.
 await page.waitForFunction(()=>window.__sentinels.includes("boot-ready:boot-1"),null,{timeout:8000});
 await page.waitForFunction(()=>typeof document.querySelector(".frames iframe.on")?.contentWindow?.wsHoldsDraft==="function");
 assert(await page.locator("#dash-banner").isHidden(),"banner initially hidden");
 assert(await page.evaluate(()=>!document.documentElement.hasAttribute("data-dash-banner")),"no data-dash-banner initially");

 // Enter an unsent draft inside the framed session.
 const frame=page.frameLocator(".frames iframe.on");
 await frame.locator("#frame-draft").fill("unsent framed work");

 // Trigger a same-assets daemon swap (new bootId) while the frame holds a draft.
 await page.evaluate(()=>fetch("/test/swap?boot=boot-2&version=0.55.1"));
 await page.locator("#dash-banner").waitFor({state:"visible"});
 await page.locator("#dash-banner .dash-banner-btn").waitFor({state:"visible"});

 // Verify banner geometry and interactive clickability in dark and light themes at >=1600px and <1600px.
 const checkLayout=async(label)=>{
   const m=await page.evaluate(()=>{
     const b=document.getElementById("dash-banner");
     const top=document.querySelector(".dwrap > .top");
     const rail=document.getElementById("rail");
     const br=b.getBoundingClientRect(), tr=top.getBoundingClientRect(), rr=rail.getBoundingClientRect();
     return {
       hasAttr: document.documentElement.hasAttribute("data-dash-banner"),
       pe: getComputedStyle(b).pointerEvents,
       b: {top:br.top,bottom:br.bottom,left:br.left,right:br.right,w:br.width,h:br.height},
       topBottom: tr.bottom,
       railRight: rr.right,
       frameSkewed: !!document.querySelector(".frames iframe.on")?.contentWindow?.__frameSkewed
     };
   });
   assert(m.hasAttr,label+": data-dash-banner missing");
   assert(m.pe==="auto",label+": banner pointer-events="+m.pe);
   assert(m.b.w>100 && m.b.h>20,label+": bad banner size "+JSON.stringify(m.b));
   assert(m.b.top>=m.topBottom-1,label+": banner overlaps topbar "+m.b.top+" < "+m.topBottom);
   assert(m.frameSkewed,label+": child frame was not marked skewed");
   return m;
 };
 const wideDark=await checkLayout("wide-dark");
 assert(wideDark.b.left>=wideDark.railRight-1,"wide-dark: banner overlaps docked rail "+wideDark.b.left+" < "+wideDark.railRight);
 await page.evaluate(()=>document.documentElement.setAttribute("data-theme","light"));
 const wideLight=await checkLayout("wide-light");
 assert(wideLight.b.left>=wideLight.railRight-1,"wide-light: banner overlaps docked rail");
 await page.setViewportSize({width:1280,height:800});
 await checkLayout("narrow-light");
 await page.evaluate(()=>document.documentElement.setAttribute("data-theme","dark"));
 await checkLayout("narrow-dark");

 // Push post-swap region + rail-rows HTML and verify #rail ignores both while skewed.
 await page.evaluate(()=>new Promise(resolve=>{
   document.addEventListener("ws-memos",function onM(e){
     if(e.detail && e.detail.sentinel==="after-skew"){
       document.removeEventListener("ws-memos",onM);
       resolve();
     }
   });
   fetch("/test/push-skewed-rail");
 }));
 const railHTML=await page.locator("#rail").innerHTML();
 assert(railHTML.includes("Pre-swap session"),"pre-swap rail must remain intact");
 assert(!railHTML.includes("SKEWED-REGION-HTML"),"skewed region HTML leaked into #rail");
 assert(!railHTML.includes("SKEWED-RAIL-ROWS"),"skewed rail-rows HTML leaked into #rail");
 assert(!railHTML.includes("#i-rail-exec"),"skewed sprite symbol leaked into #rail");

 // Clearing the framed draft must trigger the deferred shell reload automatically.
 await Promise.all([
   page.waitForNavigation(),
   frame.locator("#frame-draft").fill("")
 ]);
 await page.waitForFunction(()=>window.__sentinels.includes("boot-ready:boot-2"));
 assert(await page.locator("#dash-banner").isHidden(),"banner hidden after deferred reload");
 assert(await page.evaluate(()=>!document.documentElement.hasAttribute("data-dash-banner")),"data-dash-banner cleared after reload");
 await page.locator(".wstoast").waitFor({state:"visible"});

 // Staged shell-owned window.wsSettingsRepoDrafts must also defer daemon swap with #dash-banner and auto-reload when cleared.
 await page.evaluate(()=>{
   window.wsSettingsRepoDrafts=new Map([["wt-1",new Map([['["workflow.lang",[]]',{action:"set",key:"workflow.lang",value:"ko"}]])]]);
 });
 await page.evaluate(()=>fetch("/test/swap?boot=boot-3&version=0.55.2"));
 await page.locator("#dash-banner").waitFor({state:"visible"});
 await page.locator("#dash-banner .dash-banner-btn").waitFor({state:"visible"});
 await Promise.all([
   page.waitForNavigation(),
   page.evaluate(()=>{
     window.wsSettingsRepoDrafts.get("wt-1").clear();
     document.dispatchEvent(new Event("ws-draft-changed"));
   })
 ]);
 await page.waitForFunction(()=>window.__sentinels.includes("boot-ready:boot-3"));
 assert(await page.locator("#dash-banner").isHidden(),"banner hidden after repo-draft reload");
 assert(await page.evaluate(()=>!document.documentElement.hasAttribute("data-dash-banner")),"data-dash-banner cleared after repo-draft reload");
 await page.locator(".wstoast").waitFor({state:"visible"});
 assert(pageErrors.length===0,"unexpected page errors: "+pageErrors.join("; "));
 console.log("PASS shell #dash-banner visibility/layout (dark+light, wide+narrow), #rail skew guard, deferred auto-reload on framed draft and wsSettingsRepoDrafts clear");
 }finally{await browser.close()}
 })().catch(e=>{console.error(e);process.exit(1)});
 `, srv.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
