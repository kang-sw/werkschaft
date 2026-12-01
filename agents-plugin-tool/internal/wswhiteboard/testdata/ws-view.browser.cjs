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
  const frame=await(await page.$("#frame")).contentFrame();await frame.waitForSelector(".wsv-view",{state:"attached"});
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
  await page.evaluate(()=>switchTheme("light"));await f.waitForFunction(()=>document.documentElement.dataset.theme==="light");await pause(650);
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
 assert.match(await missing.locator(".wsv-glass-popover").textContent(),/Missing detail/);
 assert.equal(await missing.locator('.wsv-tile[data-ws-active="true"],.wsv-slot-dim').count(),0,"flow typo opens overview without dimming");
 assert.equal(warnings.filter(x=>x==="ws:view unresolved target: Typo").length,1);
 await noOverlap(missing);
 // q/p/topic/e chips traverse the existing doc-frame forwarding from every
 // detail surface and from structured cards/narratives without node stepping.
 for(const width of [640,1280]){
  const f=await open("refs",width);await ready(f,2);
  const shell=f.locator(".wsv-canvas-shell").first();
  await shell.locator(".wsv-tile").first().click();await pause(400);
  const detail=width===640?shell.locator(".wsv-glass-popover"):shell.locator(".wsv-side-sheet");
  for(const surface of [f.locator(".wsv-card").first(),detail,f.locator(".wsv-beat").first()]){
   for(const id of ["item-123","p3","topic-706c616e","e12"]){
    const chip=surface.locator('[data-wb-nav="'+id+'"]');
    assert.equal(await chip.count(),1,"resolver shape retained");
    for(const mode of ["click","Enter","Space"]){
     await page.evaluate(()=>{events.length=0});
     const count=await shell.locator(".wsv-dock-count").textContent();
     if(mode==="click")await chip.click();else await chip.press(mode);
     await pause(60);
     const messages=await page.evaluate(()=>events.filter(x=>x.wbDoc==="jump"||x.wbDoc==="view"));
     assert.equal(messages.length,1);assert.equal(messages[0].wbDoc,"jump");assert.equal(messages[0].id,id);
     assert.equal(await shell.locator(".wsv-dock-count").textContent(),count,"chip does not step");
    }
   }
   const missing=surface.locator('.wbref[data-missing="true"]');
   await page.evaluate(()=>{events.length=0});await missing.click();await pause(60);
   assert.equal(await page.evaluate(()=>events.filter(x=>x.wbDoc==="jump"||x.wbDoc==="view").length),0);
  }
  await noOverlap(f);console.log("CHIPS",width,"click/Enter/Space q/p/topic/e passed");
 }
 let control=await open("s1");await ready(control);
 const shell=control.locator(".wsv-canvas-shell");
 // A redraw preserves detail DOM identity and adds no child-list operations.
 await control.evaluate(()=>{
  window.detailBefore=document.querySelector(".wsv-glass-popover").firstElementChild;
  window.detailMutations=0;new MutationObserver(ms=>{detailMutations+=ms.filter(m=>m.type==="childList").length}).observe(document.querySelector(".wsv-glass-popover"),{childList:true});
 });
 await page.evaluate(()=>switchTheme("light"));await pause(800);
 assert.equal(await control.evaluate(()=>detailBefore===document.querySelector(".wsv-glass-popover").firstElementChild),true);
 assert.equal(await control.evaluate(()=>detailMutations),0,"unchanged detail subtree");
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
 assert.equal(await shell.getAttribute("data-detail-open"),"false");
 await shell.locator('[data-cam="zoom"]').click();assert.equal(await control.locator(".wsv-zoom-overlay").isVisible(),true);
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
 await browser.close();console.log("ws-view browser probe complete");
})().catch(e=>{console.error(e);process.exit(1)});
