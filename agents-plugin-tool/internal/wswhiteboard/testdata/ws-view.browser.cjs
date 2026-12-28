const assert = require("node:assert/strict");
const fs = require("node:fs"), path = require("node:path");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base=process.argv[2], shots=process.argv[3];
if(shots)fs.mkdirSync(shots,{recursive:true});
const pause=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{
 const browser=await chromium.launch({headless:true,args:["--no-sandbox"]});
 const page=await browser.newPage({viewport:{width:640,height:1200},deviceScaleFactor:1});
 const errors=[],warnings=[];
 page.on("pageerror",e=>errors.push(e.message));
 page.on("console",m=>{if(m.type()==="warning")warnings.push(m.text());});
 async function open(name,width=640,theme="dark",hidden=""){
  errors.length=0;warnings.length=0;await page.setViewportSize({width,height:1200});
  await page.goto(base+"/"+name+"?theme="+theme+"&hidden="+hidden);
  const frame=await(await page.$("#frame")).contentFrame();await frame.waitForSelector(name.startsWith("plain-")?".doc-body h6":".wsv-view",{state:"attached"});
  await frame.waitForFunction(t=>document.documentElement.getAttribute("data-theme")===t,theme);
  return frame;
 }
 async function ready(frame,count=1){
  await frame.waitForFunction(n=>document.querySelectorAll(".wsv-mmd-svg svg").length===n||document.querySelector(".wsv-mmd-err"),count,{timeout:20000});
  assert.equal(await frame.locator(".wsv-mmd-err").count(),0,await frame.locator(".wsv-mmd-err").allTextContents());
  await pause(450);assert.deepEqual(errors,[],"browser errors");
 }
 async function geometry(frame){
  return frame.evaluate(()=>Array.from(document.querySelectorAll(".wsv-canvas-shell")).map(shell=>{
   const tiles=Array.from(shell.querySelectorAll(".wsv-slot-item")).filter(t=>getComputedStyle(t).display!=="none");
   const boxes=tiles.map(t=>t.getBoundingClientRect());let stacked=0,overlap=0;
   boxes.forEach((a,i)=>boxes.slice(i+1).forEach(b=>{
    if(Math.hypot(a.x+a.width/2-b.x-b.width/2,a.y+a.height/2-b.y-b.height/2)<14)stacked++;
    const area=Math.max(0,Math.min(a.right,b.right)-Math.max(a.left,b.left))*Math.max(0,Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top));
    if(area/Math.min(a.width*a.height,b.width*b.height)>.35)overlap++;
   }));
   return{tiles:tiles.length,stacked,overlap,visibility:getComputedStyle(shell.querySelector(".wsv-slot-layer")).visibility,targets:Array.from(shell.querySelectorAll(".wsv-native-target")).map(x=>x.dataset.wsvTarget)};
  }));
 }
 async function snap(frame,name){if(shots)await frame.locator(".wsv-view").first().screenshot({path:path.join(shots,name+".png"),animations:"disabled"});}
 for(const theme of ["dark","light"]){
  const f=await open("phrasing",640,theme);
  const cards=f.locator(".wsv-compare-grid .wsv-card-body");
  assert.equal(await cards.nth(1).locator(":scope > ul").count(),1,"mixed card retains block sibling");
  const layout=await cards.locator("a.wbref").evaluateAll(chips=>chips.map(chip=>{
   const box=chip.getBoundingClientRect(), style=getComputedStyle(chip);
   const range=document.createRange();
   const center=rect=>rect.top+rect.height/2;
   const offsets=[chip.previousSibling,chip.nextSibling].map(text=>{
    range.selectNodeContents(text);
    return center(range.getBoundingClientRect())-center(box);
   });
   range.selectNodeContents(chip.querySelector(".wbref-lbl"));
   const intrinsic=range.getBoundingClientRect().width+chip.querySelector(".wbref-ico").getBoundingClientRect().width+
    parseFloat(style.columnGap)+parseFloat(style.paddingLeft)+parseFloat(style.paddingRight);
   return {offsets,width:box.width,intrinsic};
  }));
  assert.equal(layout.length,2);
  for(const {offsets,width,intrinsic} of layout){
   assert(offsets.every(d=>Math.abs(d)<4),"chip shares text line "+JSON.stringify(offsets));
   assert(intrinsic>0&&Math.abs(width-intrinsic)<2,"chip fits icon and label "+JSON.stringify({width,intrinsic}));
  }
  assert.deepEqual(errors,[]);
  console.log("PHRASING",theme,JSON.stringify(layout));
  await snap(f,"phrasing-"+theme);
 }
 await require("./ws-view-auto-height.browser.cjs")({page,open,ready});
 for(const name of ["state","class","er","sequence","gantt","timeline","git","pie","mindmap","missing","declarations"]){
  const f=await open(name);await ready(f);const g=await geometry(f);
  console.log("DIAGRAM",name,JSON.stringify({geometry:g,warnings}));
  if(["state","class","er","sequence","gantt"].includes(name))assert.equal(g[0].targets.length,2,name+" native adapters");
  else if(name==="missing")assert.equal(g[0].tiles,1,"typo creates no tile");
  assert.equal(g[0].stacked,0);assert.equal(g[0].overlap,0);await snap(f,name+"-dark-640");
 }
 async function noOverlap(frame){
  const pairs=await frame.evaluate(()=>{
   const visible=el=>el&&!el.hidden&&getComputedStyle(el).display!=="none"&&el.getBoundingClientRect().width>0;
   return Array.from(document.querySelectorAll(".wsv-canvas-shell")).flatMap(shell=>{
    const list=Array.from(shell.querySelectorAll(".wsv-nav-dock,.wsv-minimap,.wsv-glass-popover")).filter(visible);
    return list.flatMap((a,i)=>list.slice(i+1).map(b=>{
     const x=a.getBoundingClientRect(),y=b.getBoundingClientRect();
     return {a:a.className,b:b.className,area:Math.max(0,Math.min(x.right,y.right)-Math.max(x.left,y.left))*Math.max(0,Math.min(x.bottom,y.bottom)-Math.max(x.top,y.top))};
    }));
   });
  });
  for(const pair of pairs)assert.equal(pair.area,0,"overlay overlap "+JSON.stringify(pair));
 }
 // Native shapes retain their notation and can be opened through pointer and
 // keyboard paths; their computed accent wins over Mermaid's scoped CSS.
 for(const [name,ids] of Object.entries({state:["Idle","Busy"],class:["Animal","Duck"],er:["CUSTOMER","ORDER"],sequence:["Alice","Bob"],gantt:["a1","a2"]})){
  let f=await open(name);await ready(f);
  await f.locator('[data-wsv-target="'+ids[0]+'"]').dispatchEvent("click");await pause(300);
  assert.equal(await f.locator(".wsv-glass-popover:not([hidden])").count(),1,name+" pointer detail");
  assert.match(await f.locator(".wsv-glass-popover").textContent(),/Detail/);
  assert.equal(await f.locator(".wsv-glass-popover .wsv-detail-body > b").count(),1,"native detail stays unwrapped");
  const computed=await f.locator('[data-wsv-target="'+ids[0]+'"]').evaluate(el=>{
   const shape=el.matches("rect,polygon,path,circle,ellipse")?el:el.querySelector("rect,polygon,path,circle,ellipse");
   return {active:el.classList.contains("wsv-node-active"),width:getComputedStyle(shape).strokeWidth,fill:(el.matches("rect,polygon,path,circle,ellipse")?[el]:Array.from(el.querySelectorAll("rect,polygon,path,circle,ellipse"))).some(e=>e.style.getPropertyPriority("fill")==="important"),dim:Array.from(document.querySelectorAll(".wsv-node-dim")).map(e=>getComputedStyle(e).opacity)};
  });
  assert.equal(computed.active,true);assert.equal(computed.width,"1.5px");assert.equal(computed.fill,true,"native filled shape keeps subtle active tint");for(const opacity of computed.dim)assert.equal(opacity,"0.6");
  await f.locator('[data-wsv-target="'+ids[1]+'"]').press("Enter");await pause(250);
  assert.match(await f.locator(".wsv-glass-popover").textContent(),/Other/);
  await f.locator(".wsv-canvas-shell").focus();await f.locator(".wsv-canvas-shell").press("ArrowRight");await pause(250);
  assert.match(await f.locator(".wsv-glass-popover").textContent(),/Missing detail/);
  assert.equal(await f.locator(".wsv-node-active,.wsv-node-dim").count(),0,"unknown target overview");
  const warns=warnings.filter(x=>x==="ws:view unresolved target: Typo").length;
  if(name==="state"){
   await f.evaluate(()=>{
    window.detailBefore=document.querySelector(".wsv-glass-popover").firstElementChild;
    window.detailMutations=0;new MutationObserver(ms=>{detailMutations+=ms.filter(m=>m.type==="childList").length}).observe(document.querySelector(".wsv-glass-popover"),{childList:true});
   });
  }
  await page.evaluate(()=>switchTheme("light"));await f.waitForFunction(()=>document.documentElement.dataset.theme==="light");await pause(650);
  if(name==="state"){
   assert.equal(await f.evaluate(()=>detailBefore===document.querySelector(".wsv-glass-popover").firstElementChild),true,"native popover DOM identity preserved across theme redraw");
   assert.equal(await f.evaluate(()=>detailMutations),0,"unchanged native popover subtree");
  }
  assert.equal(warnings.filter(x=>x==="ws:view unresolved target: Typo").length,warns,"warn once across redraw");
  assert.equal(await f.locator(".wsv-native-target").count(),2);await noOverlap(f);
  assert.equal(await page.evaluate(()=>events.filter(x=>x.wbDoc==="view").length),0);
  console.log("NATIVE_INTERACTION",name,"passed");
 }
 for(const name of ["timeline","git","pie","mindmap"]){
  const f=await open(name);await ready(f);
  await f.locator(".wsv-canvas-shell").press("ArrowDown");
  assert.equal(await f.locator('.wsv-beat[data-ws-active="true"]').textContent().then(x=>x.includes("Narrative two")),true);
  assert.equal(await f.locator(".wsv-node-active,.wsv-node-dim,.wsv-slot-item").count(),0);
  console.log("OVERVIEW",name,"beat passed");
 }
 let missing=await open("missing");await ready(missing);
 await missing.locator(".wsv-canvas-shell").press("ArrowRight");await missing.locator(".wsv-canvas-shell").press("ArrowRight");await pause(300);
 assert.equal(await missing.locator(".wsv-glass-popover,.wsv-side-sheet").count(),0,"flowchart retires glass popover and side-sheet");
 assert.equal(await missing.locator('.wsv-tile[data-ws-active="true"],.wsv-slot-dim').count(),0,"flow typo opens overview without dimming");
 assert.equal(warnings.filter(x=>x==="ws:view unresolved target: Typo").length,1);
 await noOverlap(missing);
 // q/p/topic/e chips traverse the existing doc-frame forwarding from embedded
 // flowchart Tier 3 detail wells and from structured cards/narratives without node stepping.
 for(const width of [640,1280]){
  const f=await open("refs",width);await ready(f,2);
  const shell=f.locator(".wsv-canvas-shell").first();
  assert.equal(await shell.locator(".wsv-glass-popover,.wsv-side-sheet").count(),0,"flowchart embeds Tier 3 directly without popover or side-sheet");
  const tileA=shell.locator('.wsv-tile[data-node-id="A"]');
  const detail=tileA.locator(".wsv-tile-detail");
  assert.equal(await detail.locator(":scope > .wbref").count(),5,"tile detail stays unwrapped");
  for(const surface of [f.locator(".wsv-card").first(),detail,f.locator(".wsv-beat").first()]){
   for(const id of ["item-123","p3","topic-706c616e","e12"]){
    const chip=surface.locator('[data-wb-nav="'+id+'"]');
    assert.equal(await chip.count(),1,"resolver shape retained");
    for(const mode of ["click","Enter","Space"]){
     await page.evaluate(()=>{events.length=0});
     const count=await shell.locator(".wsv-dock-count").textContent();
     const wasActive=await tileA.getAttribute("data-ws-active");
     if(mode==="click")await chip.click();else await chip.press(mode);
     await pause(60);
     const messages=await page.evaluate(()=>events.filter(x=>x.wbDoc==="jump"||x.wbDoc==="view"));
     assert.equal(messages.length,1);assert.equal(messages[0].wbDoc,"jump");assert.equal(messages[0].id,id);
     assert.equal(await shell.locator(".wsv-dock-count").textContent(),count,"chip does not step");
     assert.equal(await tileA.getAttribute("data-ws-active"),wasActive,"chip inside Tier 3 does not toggle card selection");
    }
   }
   const missingChip=surface.locator('.wbref[data-missing="true"]');
   await page.evaluate(()=>{events.length=0});await missingChip.click();await pause(60);
   assert.equal(await page.evaluate(()=>events.filter(x=>x.wbDoc==="jump"||x.wbDoc==="view").length),0);
  }
  await noOverlap(f);console.log("CHIPS",width,"click/Enter/Space q/p/topic/e passed");
 }
 // Comprehensive 3-tier Option A (340px Tonal Inset) flowchart acceptance suite.
 {
  const f=await open("cards3tier",1280,"dark");await ready(f);
  await f.locator('.wsv-tile[data-node-id="A"] .wsv-tile-detail .ws-math math').first().waitFor({state:"attached"});
  await pause(300);
  const shell3=f.locator(".wsv-canvas-shell");
  assert.equal(await shell3.evaluate(el=>el.classList.contains("wsv-has-detail")),false,"flowchart shell has no wsv-has-detail");
  assert.equal(await shell3.locator(".wsv-glass-popover,.wsv-side-sheet,.wsv-tile-cue").count(),0,"no flowchart popover, side-sheet, or chevron cue");
  const inspectCards=()=>f.evaluate(()=>{
   const world=document.querySelector(".wsv-cam-world");
   const prevT=world.style.transform;
   world.style.transform="none";
   const items=Array.from(document.querySelectorAll(".wsv-slot-item")).map(item=>{
    const tile=item.querySelector(".wsv-tile");
    const title=tile.querySelector(".wsv-tile-title");
    const summary=tile.querySelector(".wsv-tile-summary");
    const detail=tile.querySelector(".wsv-tile-detail");
    const ir=item.getBoundingClientRect();
    const tr=tile.getBoundingClientRect();
    return {
     id:tile.getAttribute("data-node-id"),
     tag:tile.tagName,
     role:tile.getAttribute("role"),
     tabindex:tile.getAttribute("tabindex"),
     hasNestedButton:!!tile.querySelector("button"),
     boxW:Math.round(ir.width*100)/100,
     boxH:Math.round(ir.height*100)/100,
     left:ir.left,top:ir.top,right:ir.right,bottom:ir.bottom,
     tileW:Math.round(tr.width*100)/100,
     tileH:Math.round(tr.height*100)/100,
     scrollH:tile.scrollHeight,
     clientH:tile.clientHeight,
     titleWS:getComputedStyle(title).whiteSpace,
     titleTO:getComputedStyle(title).textOverflow,
     summaryWS:summary?getComputedStyle(summary).whiteSpace:"",
     summaryTO:summary?getComputedStyle(summary).textOverflow:"",
     hasDetail:!!detail,
     detailBg:detail?getComputedStyle(detail).backgroundColor:"",
     mathCount:detail?detail.querySelectorAll(".ws-math math").length:0
    };
   });
   world.style.transform=prevT;
   let overlapCount=0;
   for(let i=0;i<items.length;i++){
    for(let j=i+1;j<items.length;j++){
     const a=items[i],b=items[j];
     const ox=Math.max(0,Math.min(a.right,b.right)-Math.max(a.left,b.left));
     const oy=Math.max(0,Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top));
     if(ox*oy>0.5)overlapCount++;
    }
   }
   return {items,overlapCount};
  });
  const m=await inspectCards();
  const byId=Object.fromEntries(m.items.map(x=>[x.id,x]));
  assert.equal(m.overlapCount,0,"zero pairwise overlaps across 3-tier cards "+JSON.stringify(m));
  for(const c of m.items){
   assert.equal(c.tag,"DIV",c.id+" is non-button div");
   assert.equal(c.role,"button",c.id+" role=button");
   assert.equal(c.tabindex,"0",c.id+" tabindex=0");
   assert(c.scrollH<=c.clientH+2,c.id+" zero vertical clipping "+JSON.stringify(c));
   assert.notEqual(c.titleWS,"nowrap",c.id+" title wraps");
   assert.notEqual(c.titleTO,"ellipsis",c.id+" title does not truncate");
   assert.notEqual(c.summaryWS,"nowrap",c.id+" summary wraps");
   assert.notEqual(c.summaryTO,"ellipsis",c.id+" summary does not truncate");
  }
  assert(Math.abs(byId.A.boxW-340)<=2,"A default 340px width: "+byId.A.boxW);
  assert(Math.abs(byId.C.boxW-340)<=2,"C default 340px width: "+byId.C.boxW);
  assert(Math.abs(byId.D.boxW-340)<=2,"D default 340px width: "+byId.D.boxW);
  assert(Math.abs(byId.B.boxW-420)<=2,"B explicit 420px width: "+byId.B.boxW);
  assert(byId.B.boxH>=260,"B explicit 260px min-height floor: "+byId.B.boxH);
  assert.equal(byId.C.hasDetail,false,"C omits Tier 3 well when detailHtml empty");
  for(const id of ["A","B","D"]){
   assert.equal(byId[id].hasDetail,true,id+" renders Tier 3 well");
   assert.equal(byId[id].detailBg,"rgb(21, 23, 27)",id+" Option A dark well #15171b");
  }
  assert(byId.A.mathCount>=1,"KaTeX math hydrated inside Tier 3 well");
  // Click card A: active highlight, dimmed siblings (opacity 0.48), dock count updated, no popover/sheet.
  const tileA=shell3.locator('.wsv-tile[data-node-id="A"]');
  await tileA.locator(".wsv-tile-title").click();await pause(200);
  assert.equal(await tileA.getAttribute("data-ws-active"),"true");
  assert.equal(await shell3.locator(".wsv-slot-item.wsv-slot-dim").count(),3);
  // The dim is an opacity transition (--wsv-dur); read it once it has settled.
  await shell3.locator(".wsv-slot-item.wsv-slot-dim").evaluateAll(ns=>Promise.all(ns.flatMap(n=>n.getAnimations()).map(a=>a.finished.catch(()=>{}))));
  const dimOpacities=await shell3.locator(".wsv-slot-item.wsv-slot-dim").evaluateAll(ns=>ns.map(n=>getComputedStyle(n).opacity));
  for(const op of dimOpacities)assert.equal(op,"0.48","dimmed sibling opacity 0.48");
  assert.equal(await shell3.locator(".wsv-glass-popover,.wsv-side-sheet").count(),0);
  // Clicking <ws:wref> and <a href> inside Tier 3 does NOT toggle card selection.
  await page.evaluate(()=>{events.length=0});
  await tileA.locator('.wsv-tile-detail [data-wb-nav="item-123"]').click();await pause(60);
  assert.equal(await tileA.getAttribute("data-ws-active"),"true","wref click preserves card selection");
  assert.equal(await page.evaluate(()=>events.filter(x=>x.wbDoc==="jump"&&x.id==="item-123").length),1);
  await tileA.locator('.wsv-tile-detail a[href="#item-123"]:not(.wbref)').click();await pause(60);
  assert.equal(await tileA.getAttribute("data-ws-active"),"true","anchor click preserves card selection");
  // Fit overview fits all 4 cards inside viewport bounds with zero overlap; 100% restores crisp 1:1.
  await shell3.focus();await shell3.press("f");await pause(450);
  assert.equal(await shell3.locator('[data-dock="fit"]').getAttribute("data-mode"),"fit");
  const fitInfo=await f.evaluate(()=>{
   const vp=document.querySelector(".wsv-cam-viewport").getBoundingClientRect();
   const world=document.querySelector(".wsv-cam-world");
   const k=new DOMMatrixReadOnly(getComputedStyle(world).transform).a;
   const rects=Array.from(document.querySelectorAll(".wsv-slot-item")).map(el=>el.getBoundingClientRect());
   let outOfBounds=0,overlap=0;
   rects.forEach((r,i)=>{
    if(r.left<vp.left-2||r.right>vp.right+2||r.top<vp.top-2||r.bottom>vp.bottom+2)outOfBounds++;
    rects.slice(i+1).forEach(b=>{
     const ox=Math.max(0,Math.min(r.right,b.right)-Math.max(r.left,b.left));
     const oy=Math.max(0,Math.min(r.bottom,b.bottom)-Math.max(r.top,b.top));
     if(ox*oy>0.5)overlap++;
    });
   });
   return {k:Math.round(k*1000)/1000,outOfBounds,overlap};
  });
  assert(fitInfo.k>=0.14&&fitInfo.k<=1,"Fit scale within [0.14, 1]: "+JSON.stringify(fitInfo));
  assert.equal(fitInfo.outOfBounds,0,"all cards inside Fit viewport bounds "+JSON.stringify(fitInfo));
  assert.equal(fitInfo.overlap,0,"zero overlap in Fit mode "+JSON.stringify(fitInfo));
  await shell3.press("f");await pause(400);
  assert.equal(await shell3.locator('[data-dock="fit"]').getAttribute("data-mode"),"100");
  // Post-layout Tier 3 height growth across 4 separated batches triggers Dagre re-layout each time without exhausting a permanent budget.
  let prevBH=byId.B.boxH;
  for(const [idx,delta] of [200,90,90,90].entries()){
   await f.evaluate(({idx,delta})=>{
    const detail=document.querySelector('.wsv-tile[data-node-id="B"] .wsv-tile-detail');
    const extra=document.createElement("div");
    extra.style.height=delta+"px";
    extra.textContent="Async late-loaded Tier 3 block #"+(idx+1);
    detail.appendChild(extra);
   },{idx,delta});
   await f.waitForFunction(({prev,minInc})=>{
    const item=document.querySelector('.wsv-tile[data-node-id="B"]').closest(".wsv-slot-item");
    return item&&parseFloat(item.style.height)>=prev+minInc;
   },{prev:prevBH,minInc:50},{timeout:10000});
   await pause(150);
   const snapAfter=await inspectCards();
   const bNow=snapAfter.items.find(x=>x.id==="B");
   assert.equal(snapAfter.overlapCount,0,"zero overlap after Tier 3 growth batch #"+(idx+1)+" "+JSON.stringify(snapAfter));
   assert(bNow.scrollH<=bNow.clientH+2,"zero clipping after Tier 3 growth batch #"+(idx+1)+" "+JSON.stringify(bNow));
   prevBH=bNow.boxH;
  }
  const afterGrow=await inspectCards();
  const afterB=afterGrow.items.find(x=>x.id==="B");
  assert(afterB.boxH>=byId.B.boxH+300,"all 4 separated growth batches applied "+JSON.stringify({before:byId.B.boxH,after:afterB.boxH}));
  // Forced in-flight renderPending during a real queued Mermaid render must release the shared queue and never deadlock subsequent jobs.
  const queueRes=await f.evaluate(async()=>{
   const origRender=window.mermaid.render.bind(window.mermaid);
   let calls=0;
   let releaseFirst=null;
   const firstStarted=new Promise(r=>{ window.__firstStarted=r; });
   window.mermaid.render=function(id,src){
    calls++;
    if(calls===1){
     window.__firstStarted();
     return new Promise(r=>{ releaseFirst=r; }).then(()=>origRender(id,src));
    }
    return origRender(id,src);
   };
   try{
    const firstP=window.WsView.refreshTheme();
    await firstStarted;
    // Queue a second render while the first is in flight -> sets renderPending = true.
    window.WsView.refreshTheme();
    let independentRan=false;
    const indepP=window.__wbMermaid.enqueue(()=>{ independentRan=true; return "ok"; });
    releaseFirst();
    const timeout=new Promise((_,rej)=>setTimeout(()=>rej(new Error("mermaid queue deadlock")),8000));
    const res=await Promise.race([Promise.all([firstP,indepP]),timeout]);
    return {calls,independentRan,indepVal:res[1]};
   }finally{
    window.mermaid.render=origRender;
    delete window.__firstStarted;
   }
  });
  assert(queueRes.calls>=2,"in-flight renderPending ran follow-up render "+JSON.stringify(queueRes));
  assert.equal(queueRes.independentRan,true,"subsequent independent queued job completed "+JSON.stringify(queueRes));
  assert.equal(queueRes.indepVal,"ok");
  console.log("CARDS3TIER_QUEUE_AND_4BATCH_GROWTH",JSON.stringify(queueRes));
  console.log("CARDS3TIER_GEOMETRY",JSON.stringify({
   cards:m.items.map(x=>({id:x.id,boxW:x.boxW,boxH:x.boxH,scrollH:x.scrollH,clientH:x.clientH})),
   overlapCount:m.overlapCount,
   fitScale:fitInfo.k,
   afterGrowthB:{boxW:afterB.boxW,boxH:afterB.boxH,scrollH:afterB.scrollH,clientH:afterB.clientH,overlapCount:afterGrow.overlapCount}
  }));
  // Hidden-container reveal for 3-tier flowchart cards.
  const hiddenF=await open("cards3tier",1280,"dark","display");await pause(500);
  assert.equal(await hiddenF.locator(".wsv-mmd-svg svg").count(),0,"cards3tier defers while display:none");
  await page.evaluate(()=>reveal());await ready(hiddenF);
  const hg=await geometry(hiddenF);
  assert.equal(hg[0].tiles,4);assert.equal(hg[0].stacked,0);assert.equal(hg[0].overlap,0);assert.equal(hg[0].visibility,"visible");
  console.log("CARDS3TIER_HIDDEN_REVEAL",JSON.stringify(hg));
 }
 let control=await open("s1");await ready(control);
 const shell=control.locator(".wsv-canvas-shell");
 // A theme redraw preserves flowchart embedded Tier 3 DOM identity with zero childList mutations.
 await control.evaluate(()=>{
  window.detailBefore=document.querySelector(".wsv-tile .wsv-tile-detail").firstElementChild;
  window.detailMutations=0;new MutationObserver(ms=>{detailMutations+=ms.filter(m=>m.type==="childList").length}).observe(document.querySelector(".wsv-tile .wsv-tile-detail"),{childList:true});
 });
 await page.evaluate(()=>switchTheme("light"));await pause(800);
 assert.equal(await control.evaluate(()=>detailBefore===document.querySelector(".wsv-tile .wsv-tile-detail").firstElementChild),true);
 assert.equal(await control.evaluate(()=>detailMutations),0,"unchanged flowchart Tier 3 subtree");
 await page.evaluate(()=>document.querySelector("iframe").contentWindow.postMessage({docKey:frameKey,wbDoc:"pause",paused:true},"*"));await pause(80);
 assert.equal(await shell.locator(".wsv-edge-active").first().evaluate(e=>getComputedStyle(e).animationPlayState),"paused");
 await page.evaluate(()=>document.querySelector("iframe").contentWindow.postMessage({docKey:frameKey,wbDoc:"pause",paused:false},"*"));
 const transform=await shell.locator(".wsv-cam-world").getAttribute("style");
 await shell.evaluate(el=>{const input=document.createElement("input");el.appendChild(input);input.focus();});
 await control.locator(".wsv-canvas-shell input").press("ArrowRight");
 assert.equal(await shell.locator(".wsv-cam-world").getAttribute("style"),transform,"typing keys stay in input");
 await control.locator(".wsv-canvas-shell input").evaluate(e=>e.remove());
 await shell.focus();assert.equal(await shell.locator('[data-dock="fit"]').getAttribute("data-mode"),"100");
 await shell.press("f");await pause(400);assert.equal(await shell.locator('[data-dock="fit"]').getAttribute("data-mode"),"fit");
 assert.equal(await shell.locator(".wsv-minimap").isVisible(),false);
 const beforeFit=await shell.locator(".wsv-cam-world").getAttribute("style");await shell.press("ArrowRight");await pause(400);
 assert.equal(await shell.locator(".wsv-cam-world").getAttribute("style"),beforeFit,"Fit holds overview");
 await shell.press("f");await pause(400);await shell.press("Escape");await pause(300);
 assert.equal(await shell.locator('.wsv-tile[data-ws-active="true"]').count(),0,"Escape clears active flowchart card");
 assert.equal(await shell.locator(".wsv-glass-popover,.wsv-side-sheet").count(),0);
 await shell.locator('[data-cam="zoom"]').click();await control.locator(".wsv-zoom-overlay").waitFor({state:"visible"});
 await control.locator(".wsv-zoom-overlay").press("Escape");assert.equal(await control.locator(".wsv-zoom-overlay").isVisible(),false);
 // Static SVGs still reach the parent viewer while interactive ones do not.
 control=await open("mixed");await ready(control,2);await page.evaluate(()=>{events.length=0});
 await control.locator("pre.mermaid svg").click({force:true});await pause(100);
 assert.equal(await page.evaluate(()=>events.filter(x=>x.wbDoc==="view").length),1);
 console.log("CAMERA keyboard/Fit/zoom/static viewer passed");
 for(const name of ["s1","s2","s3"])for(const width of [640,1280])for(const theme of ["dark","light"]){
  const f=await open(name,width,theme);if(name!=="s3")await ready(f);else await pause(450);
  await snap(f,"production-"+name+"-"+theme+"-"+width);
  const g=await geometry(f);for(const x of g){assert.equal(x.stacked,0);assert.equal(x.overlap,0);assert.equal(x.visibility,"visible");}
  console.log("PARITY",name,width,theme,JSON.stringify(g));
 }
 let f=await open("security");await pause(500);
 assert.equal(await f.evaluate(()=>window.ATTACK),undefined,"inert capture");
 const content=await f.locator(".wsv-view").textContent();
 assert.match(content,/Allowed bold/);assert.match(content,/Allowed emphasis/);assert.match(content,/Unwrapped/);
 assert.doesNotMatch(content,/iframe content|form content|window.ATTACK/);
 assert.equal(await f.locator(".wsv-view script,.wsv-view iframe,.wsv-view style,.wsv-view form,.wsv-view [onerror],.wsv-view [onclick],.wsv-view [data-wb-nav]").count(),0);
 assert.equal(await f.locator(".wsv-view a[href]").count(),0);
 console.log("SECURITY passed");
 for(const hidden of ["display","zero"]){
  f=await open("mixed",640,"dark",hidden);await pause(700);
  assert.equal(await f.locator(".wsv-mmd-svg svg").count(),0,"defer hidden");
  assert.equal(await f.locator("pre.mermaid svg").count(),0,"static render must also defer");
  await page.evaluate(()=>reveal());await ready(f,2);
  const g=await geometry(f);assert.equal(g[0].tiles,5);
  for(const x of g){assert.equal(x.stacked,0);assert.equal(x.overlap,0);assert.equal(x.visibility,"visible");}
  assert.equal(await f.locator("pre.mermaid svg").count(),1);
  assert.match(await f.locator("pre.mermaid").getAttribute("data-wb-src"),/Static X/);
  await page.evaluate(()=>switchTheme("light"));await pause(700);
  assert.equal(await f.locator('pre.mermaid[data-wb-tone="light"] svg').count(),1);
  assert.equal(await f.locator(".wsv-native-target").count(),2);
  console.log("REVEAL",hidden,JSON.stringify(g));
 }
 for(const name of ["s1","s2","s3"])for(const width of [640,1280])for(const theme of ["dark","light"]){
  await page.setViewportSize({width:width+80,height:1600});await page.goto(base+"/reference/index.html");
  await page.evaluate(({name,width,theme})=>{
   document.documentElement.setAttribute("data-theme",theme);
   document.querySelector('[data-panel-width="'+(width===640?"narrow":"wide")+'"]').click();
   document.querySelector('[data-scene="'+name+'"]').click();
   // Reference's decorative frame has a 3px left border; match the
   // content width of the production iframe before component comparison.
   const wrap=document.querySelector("#panel-wrap");wrap.style.width=(width+3)+"px";wrap.style.maxWidth="none";
  },{name,width,theme});
  if(name!=="s3")await page.waitForFunction(()=>document.querySelector(".wsv-mmd-svg svg"));
  await pause(700);
  if(shots)await page.locator("#panel-mount .wsv-view").screenshot({path:path.join(shots,"reference-"+name+"-"+theme+"-"+width+".png"),animations:"disabled"});
 }
 // Article and plain Markdown acceptance uses fresh documents for lazy-load counts.
 async function katexReset(){await page.request.get(base+'/__katex-reset');}
 async function katexHits(){return Number(await (await page.request.get(base+'/__katex-hits')).text());}
 async function mathReady(frame,selector='.ws-math math') {await frame.locator(selector).first().waitFor({state:'attached'});}
 async function articleSnap(frame,name){
  if(!shots)return;
  // Expand only the test host for a complete article capture; content/CSS stay production.
  await page.evaluate(()=>{scrollHostTo(0);host.style.height='auto';host.style.overflow='visible';});
  await frame.locator('.wsv-view').screenshot({path:path.join(shots,name+'.png'),animations:'disabled'});
  await page.evaluate(()=>{host.style.height='100vh';host.style.overflow='auto';scrollHostTo(0);});
 }
 for(const name of ['s1','plain-nomath-md']){
  await katexReset();
  const doc=await open(name);
  if(name==='s1')await ready(doc);
  else await doc.locator('.doc-body > h6').waitFor();
  assert.equal(await katexHits(),0,name+' must not fetch KaTeX');
  assert.equal(await doc.locator('script[src*="wb-katex-"]').count(),0);
 }
 for(const name of ['plain-math-md','plain-nomath-md']){
  await katexReset();const doc=await open(name,480);
  const sizes=await doc.locator('.doc-body > :is(h1,h2,h3,h4,h5,h6)').evaluateAll(ns=>ns.map(n=>parseFloat(getComputedStyle(n).fontSize)));
  assert.equal(sizes.length,6);for(let i=1;i<sizes.length;i++)assert(sizes[i-1]>sizes[i],name+' headings '+sizes);
  const compact=await doc.locator('.opt .md').evaluate(n=>({body:getComputedStyle(n).fontSize,heading:getComputedStyle(n.querySelector('h2')).fontSize,
    margin:getComputedStyle(n.querySelector('h2')).marginBottom,paragraph:getComputedStyle(n.querySelector('p')).marginBottom}));
  assert.equal(compact.heading,compact.body);assert(parseFloat(compact.margin)<=4);assert(parseFloat(compact.paragraph)<=6);
  const prose=await doc.locator('.doc-body').evaluate(n=>({width:n.clientWidth,max:getComputedStyle(n).maxWidth,word:getComputedStyle(n).wordBreak,
    caps:[...document.styleSheets].flatMap(s=>{try{return [...s.cssRules]}catch{return []}}).filter(r=>r.selectorText&&/^\.md(?:\s+[ph][1-6]?)?$/.test(r.selectorText)).map(r=>r.style.maxWidth)}));
  assert.equal(prose.word,'keep-all');assert(prose.caps.every(s=>!s.includes('ch')));
  if(name==='plain-math-md'){
   await mathReady(doc);assert(await katexHits()>=1);assert.equal(await doc.locator('.ws-math math').count(),2);
   assert.match(await doc.locator('.doc-body').textContent(),/\$5 and \$10/);
  }else assert.equal(await katexHits(),0);
  console.log('LAYER1',name,JSON.stringify({sizes,compact,prose}));
 }
 await katexReset();let article=await open('orbital',880);await ready(article);await mathReady(article,'.wsv-deep-body math');assert(await katexHits()>=1);
 assert.equal(await article.locator('.wsv-art-root').count(),1);
 assert.deepEqual(await article.locator('.wsv-beat-section > .wsv-beat-head .wsv-beat-num').allTextContents(),['01','02','03','04']);
 assert.equal(await article.locator('.wsv-beat-lead').count(),5);
 assert.equal(await article.locator('.wsv-deep-rail').count(),4);
 assert.equal(await article.locator('.wsv-term-chip').count(),6);
 assert.equal(await article.locator('.wsv-compare-grid > .wsv-card').count(),2);
 assert.equal(await article.locator('.wsv-compare-grid li').count(),8);
 assert.equal(await article.locator('.wsv-figure svg').count(),1);
 assert.match(await article.locator('.wsv-figure').textContent(),/1s.*2p_z.*3d_z²/s);
 assert.match(await article.locator('.wsv-figure figcaption').textContent(),/z = 0 마디면/);
 assert.match(await article.locator('.wsv-callout').textContent(),/원자 속 전자는 선로를 도는 구슬이 아니라/);
 for(const tone of ['red','blue','green','amber'])assert(await article.locator('.wsv-em-'+tone).count()>0);
 assert.equal(await article.locator('.wsv-tile').count(),6);
 assert.equal(await article.locator('.wsv-scene-btn').count(),3);
 // The button has exactly a tonal dot and a label; all metadata stays in the card.
 const chip=article.locator('.wsv-term-chip').first();
 assert.deepEqual(await chip.evaluate(n=>({tags:[...n.children].map(x=>x.tagName),text:n.textContent})),{tags:['I','SPAN'],text:'라모르 복사'});
 assert.equal(await article.locator(['.wsv','depth','sticky'].join('-')).count(),0);
 for(let i=0;i<4;i++){
  const trigger=article.locator('.wsv-deep-trigger').nth(i);
  await trigger.click();
  assert.equal(await trigger.getAttribute('aria-expanded'),'true');
  assert.equal(await article.locator('.wsv-deep-rail[data-open="true"]').count(),i+1);
 }
 for(const trigger of await article.locator('.wsv-deep-trigger').all()) {
  await trigger.click();
  assert.equal(await trigger.getAttribute('aria-expanded'),'false');
 }
 assert.equal(await article.locator('.wsv-deep-rail[data-open="true"]').count(),0);
 await chip.hover();await article.locator('.wsv-term-popover:not([hidden])').waitFor();
 assert.equal(await chip.getAttribute('data-pinned'),'false');
 await article.locator('.wsv-term-popover').hover();await pause(250);
 assert(await article.locator('.wsv-term-popover').isVisible(),'hover bridge survives close timer');
 await chip.click();assert.equal(await chip.getAttribute('data-pinned'),'true');
 assert.equal(await article.locator('.wsv-term-pin-pill').count(),1);
 assert.match(await article.locator('.wsv-term-pop-hint').textContent(),/Esc/);
 await mathReady(article,'.wsv-term-popover math');
 assert.equal(await article.locator('.wsv-term-mini-svg svg').count(),1);
 const pop=await article.locator('.wsv-term-popover').boundingBox();assert(pop.x>=0&&pop.x+pop.width<=880);
 await chip.press('Escape');assert.equal(await chip.getAttribute('data-open'),'false');
 await chip.click();await article.locator('.wsv-art-h1').click();assert.equal(await chip.getAttribute('data-open'),'false');
 console.log('ARTICLE primitives, Markdown, tones, independent deep toggles, hover bridge, pin/Escape/outside and MathML passed');
 // Unknown tags keep their children; editorial and diagram beats remain distinct.
 let extras=await open('article-extras',880);await ready(extras);await mathReady(extras);
 assert.equal(await extras.locator('.wsv-beat-section:not(.wsv-step)').count(),1);
 assert.equal(await extras.locator('.wsv-beat').count(),2);
 assert.equal(await extras.locator('.wsv-beat-lead strong').textContent(),'Markdown');
 const inlineLayout=await extras.evaluate(()=>{
  const sameLine=el=>{
   const p=el.matches('p')?el:el.querySelector(':scope > p, :scope > div > p, :scope > .wsv-beat-prose-box > p, :scope > .wsv-deep-panel .wsv-deep-body > p, :scope > .wsv-card-body > p');
   if(!p)return{ok:false,reason:'missing <p> wrapper in '+el.className};
   const code=p.querySelector('code'),pr=p.getBoundingClientRect(),cr=code.getBoundingClientRect();
   return{ok:p.querySelectorAll('p').length===0&&cr.left>pr.left&&cr.top>=pr.top-2&&cr.bottom<=pr.bottom+2&&pr.height<38,height:pr.height,codeLeft:cr.left,pLeft:pr.left,codeTop:cr.top,pTop:pr.top,codeBottom:cr.bottom,pBottom:pr.bottom};
  };
  const targets={
   step:document.querySelector('.wsv-step'),
   callout:document.querySelector('.wsv-callout'),
   deep:document.querySelector('.wsv-deep-rail'),
   card:document.querySelector('.wsv-card'),
   lead:document.querySelector('p.wsv-beat-lead'),
   article:Array.from(document.querySelectorAll('.wsv-beats-stack > p')).find(n=>n.textContent.includes('Direct article')),
   side:Array.from(document.querySelectorAll('.wsv-beats-stack > p')).find(n=>n.textContent.includes('Side inline')),
   box:Array.from(document.querySelectorAll('.wsv-beats-stack > p')).find(n=>n.textContent.includes('Box inline')),
  };
  const res={};
  for(const [k,el] of Object.entries(targets)){
   if(!el)return{error:'missing '+k};
   res[k]=sameLine(el);
  }
  return res;
 });
 assert.equal(inlineLayout.error,undefined,JSON.stringify(inlineLayout));
 for(const [k,v] of Object.entries(inlineLayout))assert.equal(v.ok,true,k+' inline layout '+JSON.stringify(v));
 console.log('ARTICLE_EXTRAS inline-code layout',JSON.stringify(inlineLayout));
 assert.equal(await extras.locator('.wsv-scannable-list li').count(),1);
 assert.deepEqual(await extras.locator('.wsv-step .wsv-beat-num').allTextContents(),['01','02','09']);
 for(const [i,tone] of ['amber','blue','red'].entries())assert.match(await extras.locator('.wsv-step').nth(i).getAttribute('class'),new RegExp('wsv-tone-'+tone));
 for(const [selector,text] of Object.entries({label:'Energy',value:'13.6',unit:'eV',delta:'−2.0'}))assert.equal(await extras.locator('.wsv-metric-'+selector).textContent(),text);
 assert.match(await extras.locator('.wsv-metric').getAttribute('class'),/wsv-tone-green/);
 assert.match(await extras.locator('.wsv-art-root').textContent(),/Kept inner text/);
 assert.equal(await extras.evaluate(()=>document.getElementsByTagName('v:future-block').length),0);
 await extras.locator('.wsv-term-chip').first().click();await mathReady(extras,'.wsv-term-popover math');
 assert.equal(await extras.evaluate(()=>window.ATTACK),undefined);
 assert.equal(await extras.locator('a[href^="javascript:"],.wsv-term-popover foreignObject,.wsv-term-popover [onload]').count(),0);
 assert.equal(await extras.locator('.wsv-term-popover circle').count(),1,'safe SVG shape survives');
 assert.equal(await extras.locator('.wsv-term-popover circle').evaluate(n=>n.hasAttribute('href')||n.hasAttribute('xlink:href')),false);
 await extras.locator('.wsv-term-chip').first().press('Escape');
 const blockTerm=extras.locator('.wsv-term-chip').filter({hasText:'Block definition'});
 assert.equal(await blockTerm.evaluate(n=>n.parentElement.tagName),'P');
 assert.equal(await blockTerm.evaluate(n=>n.parentElement.textContent),'before Block definition after');
 assert.equal(await extras.locator('.wsv-art-root > p svg').count(),0,'definition SVG never leaks into prose');
 await blockTerm.click();
 assert.equal(await extras.locator('.wsv-term-popover p').textContent(),'definition');
 assert.equal(await extras.locator('.wsv-term-popover circle').count(),1);
 await blockTerm.press('Escape');
 const selfTerm=extras.locator('.wsv-term-chip').filter({hasText:'Bound'});
 const nextTerm=extras.locator('.wsv-term-chip').filter({hasText:'Next'});
 assert.equal(await selfTerm.evaluate(n=>n.parentElement.textContent),'Self Bound then Next end');
 await selfTerm.click();await mathReady(extras,'.wsv-term-popover math');
 assert.equal(await extras.locator('.wsv-term-pop-title').textContent(),'x > 0');
 assert.doesNotMatch(await extras.locator('.wsv-term-popover').textContent(),/Second body/);
 await selfTerm.press('Escape');
 await nextTerm.click();
 assert.equal(await extras.locator('.wsv-term-pop-title').textContent(),'p > q');
 assert.equal(await extras.locator('.wsv-term-popover p').textContent(),'Second body');
 console.log('ARTICLE_EXTRAS steps, metric, camera beats, unknown unwrap and KaTeX/SVG XSS passed');
 for(const width of [880,480,320])for(const theme of ['dark','light']){
  article=await open('orbital',width,theme);await ready(article);await mathReady(article);
  await articleSnap(article,'live-orbital-'+theme+'-'+width);
  if(width===880){
   await article.locator('.wsv-deep-trigger').first().click();await article.locator('.wsv-term-chip').first().click();
   await mathReady(article,'.wsv-term-popover math');
   await articleSnap(article,'live-orbital-'+theme+'-880-interactive');
  }
  if(width===320&&theme==='dark'){
   const term=article.locator('.wsv-term-chip').first();await term.hover();await pause(250);
   assert.equal(await article.locator('.wsv-term-popover:not([hidden]),.wsv-term-inline-card').count(),0,'narrow hover disabled');
   await term.click();await article.locator('.wsv-term-inline-card').waitFor();await mathReady(article,'.wsv-term-inline-card math');
   assert.equal(await article.locator('.wsv-term-popover:not([hidden])').count(),0);
   const titleLine=await article.locator('.wsv-term-inline-card').evaluate(n=>{
    const dot=n.querySelector('.wsv-term-pop-dot').getBoundingClientRect(),title=n.querySelector('.wsv-term-pop-title').getBoundingClientRect();
    return{dotTop:dot.top,dotBottom:dot.bottom,titleTop:title.top,titleBottom:title.bottom};
   });
   assert(titleLine.dotTop>=titleLine.titleTop&&titleLine.dotBottom<=titleLine.titleBottom,'tone dot shares the wrapped title line '+JSON.stringify(titleLine));
   await articleSnap(article,'live-orbital-dark-320-inline');
   await term.click();assert.equal(await article.locator('.wsv-term-inline-card').count(),0);
  }
 }
 // Both legacy attribute values compile to the same DOM and retain lazy math.
 const disclosureDOM=[];
 for(const lock of ['true','false']) {
  await katexReset();
  const doc=await open('depth-lock-'+lock,880);await ready(doc,0);
  assert.equal(await doc.locator(['.wsv','depth','sticky'].join('-')).count(),0);
  assert.equal(await doc.locator('[data-depth]').count(),0);
  await mathReady(doc,'.wsv-deep-body math');
  // Document initialization hydrates even hidden math. Restore an unhydrated
  // placeholder to exercise the disclosure's lazy retry with real KaTeX.
  await doc.locator('.wsv-deep-body .ws-math').evaluate(n=>{
   n.textContent=n.getAttribute('data-ws-tex');n.removeAttribute('data-math-rendered');
  });
  disclosureDOM.push(await doc.locator('.wsv-art-root').evaluate(n=>n.outerHTML));
  const initialHits=await katexHits();
  assert.equal(await doc.locator('.wsv-deep-body math').count(),0);
  const trigger=doc.locator('.wsv-deep-trigger');
  await trigger.click();await mathReady(doc,'.wsv-deep-body math');
  assert.equal(await trigger.getAttribute('aria-expanded'),'true');
  assert.equal(await doc.locator('.wsv-deep-rail').getAttribute('data-open'),'true');
  assert.equal(await katexHits(),initialHits,'opening uses the loaded math bundle');
  await trigger.click();
  assert.equal(await trigger.getAttribute('aria-expanded'),'false');
  assert.equal(await doc.locator('.wsv-deep-rail').getAttribute('data-open'),'false');
  await trigger.click();await mathReady(doc,'.wsv-deep-body math');
  assert.equal(await katexHits(),initialHits,'reopening reuses hydrated math');
 }
 assert.equal(disclosureDOM[0],disclosureDOM[1],'depth-lock values are DOM no-ops');
 console.log('ARTICLE depth-lock no-op DOM and lazy disclosure MathML passed');
 async function referenceSnap(name){
  const stage=page.locator('#stage-frame');
  const height=await stage.evaluate(n=>Math.ceil(n.getBoundingClientRect().height)+500);
  await page.setViewportSize({width:1100,height});
  await page.evaluate(()=>scrollTo(0,0));
  await page.locator('.studio-topbar').evaluate(n=>{n.style.visibility='hidden'});
  await stage.screenshot({path:path.join(shots,name+'.png'),animations:'disabled'});
  await page.locator('.studio-topbar').evaluate(n=>{n.style.visibility=''});
 }
 if(shots)for(const width of [880,480,320]){
  await page.setViewportSize({width:1100,height:1200});await page.goto(base+'/orbital-reference/index.html');
  await page.locator('[data-width="'+width+'"]').click();
  await page.locator('.art-root').waitFor();
  await page.locator('[data-depth="intuition"]').click();
  await referenceSnap('ref-orbital-dark-'+width);
  if(width===880){
   await page.locator('[data-deep-toggle="larmor"]').click();await page.locator('.term-chip').first().click();
   await page.locator('.term-popover:not([hidden])').waitFor();
   await referenceSnap('ref-orbital-dark-880-interactive');
  }
 }

 await browser.close();console.log("ws-view browser probe complete");
})().catch(e=>{console.error(e);process.exit(1)});
