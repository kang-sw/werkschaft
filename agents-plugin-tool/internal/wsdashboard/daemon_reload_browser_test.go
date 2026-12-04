package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Exercises the production assets handler and toast surface across real page reloads.
func TestDaemonReloadToastBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("requires Chromium")
	}
	read := func(name string) string {
		b, err := os.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	stream := read("dashboard-stream.js")
	helpers := stream[strings.Index(stream, "  var lastBootId"):strings.Index(stream, "  var mainStream")]
	handler := stream[strings.Index(stream, "    function onAssets"):strings.Index(stream, "    // A WebSocket handshake")]
	drafts := read("dashboard-drafts.js")
	frameAPI := drafts[strings.Index(drafts, "    window.wsPrepareSessionLeave"):strings.Index(drafts, "    window.wsCanCacheSession")]
	// The frame runs the production prepare/finish API against real IndexedDB
	// transactions. Explicit gates control completion; no scheduler sleeps.
	frameHTML := `<textarea id="frame-draft"></textarea><script>
 var draftUnsaved=false,draftDetached=false,draftTimer=null;
 var outboxInFlight=()=>false, behavior="", started=false, finished=false, releaseSave;
 var db, input=document.querySelector("#frame-draft");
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
 await page.evaluate(()=>onAssets({id:"a",bootId:"second",version:"1.2.3"}));
 assert(await page.locator(".wstoast").count()===1,"restart toast");
 const box=await page.locator(".wstoasts").evaluate(e=>{let s=getComputedStyle(e);return [s.right,s.bottom,s.zIndex]});
 assert(JSON.stringify(box)===JSON.stringify(["16px","18px","91"]),"bottom right "+box);
 await page.evaluate(()=>onAssets({id:"a",bootId:"second"}));
 assert(await page.locator(".wstoast").count()===1,"deduplicate");
 await Promise.all([page.waitForNavigation(),page.evaluate(()=>onAssets({id:"b",bootId:"third",version:"2.0"}))]);
 assert(await page.locator(".wstoast").count()===1,"reload marker toast");
 assert(await page.evaluate(()=>sessionStorage.getItem("ws.dashboard.reloadedToast"))===null,"consumed");
 await page.reload();
 assert(await page.locator(".wstoast").count()===0,"once");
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
 await page.evaluate(()=>{sessionStorage.setItem(ASSETS_TRIED,"d");onAssets({id:"d",bootId:"sixth"})});
 assert(await page.locator(".wst-act").textContent()==="Reload","tried-assets action");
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
 await Promise.all([page.waitForNavigation(),page.evaluate(()=>shOn.el.contentWindow.releaseSave())]);
 await page.evaluate(()=>document.querySelector("#session-frame").contentWindow.draftReady);
 assert(await page.locator("#session-frame").contentFrame().locator("#frame-draft").inputValue()==="framed precious draft","frame draft recovered after navigation");
 console.log("PASS framed throw/reject/aborted transaction/missing API, delayed persistence, draft recovery after shell reload");
 console.log("PASS initial, same boot, restart, bottom-right, deduplication, auto-reload once, draft-held action, stale marker");
 }finally{await browser.close()}
 })().catch(e=>{console.error(e);process.exit(1)});
 `, srv.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
