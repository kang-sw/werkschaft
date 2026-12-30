const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const test = require("node:test");
const { execFileSync } = require("node:child_process");
const { readAssetSource } = require("./testdata/asset-source.cjs");
const base = process.env.WS_LOAF_BASE;
const splitDashboardAssets = {
  "dashboard-audit-rows.js": ["dashboard-audit-rows.js", "dashboard-audit-rows-sync.js", "dashboard-audit-rows-pop.js"],
  "dashboard-jank.js": ["dashboard-jank-core.js", "dashboard-jank-ingest.js", "dashboard-jank.js"],
  "dashboard-stream.js": ["dashboard-stream.js", "dashboard-stream-patches.js", "dashboard-stream-reload.js", "dashboard-stream-connect.js"],
  "dashboard-board.js": ["dashboard-board-swap.js", "dashboard-board.js"],
  "dashboard-board-json.js": ["dashboard-board-json.js", "dashboard-board-json-apply.js"],
  "dashboard-board-staging.js": ["dashboard-board-staging-keep.js", "dashboard-board-staging.js"],
  "dashboard-board-stub.js": ["dashboard-board-stub.js", "dashboard-board-stub-fill.js"],
  "dashboard-board-gesture.js": ["dashboard-board-gesture.js", "dashboard-board-gesture-frame.js"],
  "dashboard-convo-scroll.js": ["dashboard-convo-scroll-core.js", "dashboard-convo-scroll.js"],
  "dashboard-conv-navigation.js": ["dashboard-conv-navigation-history.js", "dashboard-conv-navigation.js"],
  "dashboard-ticketmap-viewb.js": ["dashboard-ticketmap-viewb.js", "dashboard-ticketmap-viewb-layout.js"],
  "dashboard-frames.js": ["dashboard-frames.js", "dashboard-frames-nav.js", "dashboard-frames-remount.js"],
};
function source(file, whiteboard = false) {
  if (!base) return readAssetSource(whiteboard ? "wswhiteboard" : "wsdashboard", file);
  const dir = "agents-plugin-tool/internal/" + (whiteboard ? "wswhiteboard" : "wsdashboard") + "/assets/";
  const show = (name) => execFileSync("git", ["show", base + ":" + dir + name], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
  if (!whiteboard && splitDashboardAssets[file]) {
    try {
      return splitDashboardAssets[file].map(show).join("");
    } catch {
      // Fall back to the pre-split monolithic asset when WS_LOAF_BASE predates the split.
    }
  }
  return execFileSync("git", ["show", base + ":" + dir + file], { encoding: "utf8" });
}
function fn(file, name) {
  const m = source(file).match(new RegExp("^(  +)function " + name + "\\([^\\n]*\\{[\\s\\S]*?^\\1\\}", "m"));
  assert.ok(m, name); return m[0];
}
function scheduler(extra = {}) {
  let seq = 0, hidden = false, paused = false;
  const frames = new Map(), idle = new Map(), listeners = new Map();
  const c = {
    doc: { get hidden() { return hidden; }, addEventListener(n, f) { listeners.set(n,f); } },
    root: {hasAttribute: () => paused, getAttribute: () => null},
    requestAnimationFrame(f) { frames.set(++seq,f); return seq; },
    cancelAnimationFrame(id) { frames.delete(id); },
    requestIdleCallback(f) { idle.set(++seq,f); return seq; },
    cancelIdleCallback(id) { idle.delete(id); },
    setTimeout() { throw Error("unexpected timer"); }, clearTimeout() {},
    ...extra
  };
  c.doc ||= {}; c.doc.addEventListener = (n,f) => listeners.set(n,f);
  c.window = c; vm.createContext(c);
  vm.runInContext(source("dashboard-session-scope.js"), c);
  vm.runInContext(source("dashboard-stream-input.js"), c);
  const tick = map => { const due = [...map.values()]; map.clear(); due.forEach(f => f()); };
  if (!c.sessionAfterPaint) c.sessionAfterPaint=f=>f();
  return {c, frames, idle, frame: () => tick(frames), slice: () => tick(idle),
    reset() { vm.runInContext("sessionEpoch++; sessionDispose(); sessionRun(sessionResetHooks);", c); },
    hidden(v) { hidden = v; listeners.get("visibilitychange")(); },
    paused(v) { paused = v; c.afterPaintWake(); }
  };
}
test("recorded-size swap parses board once and seeds an immutable incoming snapshot", async () => {
  let parses = 0, serialized = 0, canonical;
  function topic(key) { return {nodeType:1, tagName:"SECTION", children:[], classList:{contains:x=>x==="topic"},
    getAttribute:k=>k==="data-topic"?key:k==="data-th"?"hash":null, hasAttribute:k=>k==="data-topic",
    cloneNode() { return topic(key); }}; }
  const board = {children:[], setAttribute(){}, getAttribute:()=>"b1",
    set innerHTML(v) { parses++; this.children=[topic("one")]; },
    get innerHTML() { serialized++; return "<section>live modified</section>"; },
    replaceChildren(f) {this.children=f.childNodes;}};
  const tasks = [];
  const c = {swapGen: 1, sessionCurrent: () => () => true, setTimeout: f => tasks.push(f), wsLayoutFlush() {}, swapStepBegin: () => null, region:()=>board, wsLayoutInstance:{holdFrames:()=>()=>{}}, root:{setAttribute(){},removeAttribute(){}}, SWAP_ROOT:[], doc:{title:""},
    swapStep:(_op,f)=>f(), frag(html) {parses++; return {childNodes:[topic("one")], cloneNode(){return {childNodes:this.childNodes.map(n=>n.cloneNode())};}};},
    q:()=>[], $:()=>null, streamInputSeedFragment(){}, bindSession(_boot,input) {c.boardSeed(input); canonical=c.boardRendered;},
    bootSession(){board.children[0].changed=true;}, sessionRun(){}, sessionBootHooks:[],
    wsWritePhase(){}, connect(){}, swapBoot:false, window:{}, syncSpinnerPhases(){},
    boardSeen:{}, boardLatest:null, boardRendered:null};
  vm.createContext(c);
  for (const n of ["topicKey","topicSeen","boardInputFull","boardSeed"]) vm.runInContext(fn("dashboard-board.js",n),c);
  vm.runInContext(fn("dashboard-session-swap.js","applySwapContent"),c);
  const applied = c.applySwapContent({boot:{root:{}},regions:{board:{html:"x".repeat(329*1024),h:"b1"}}});
  assert.equal(parses,1); assert.equal(serialized,0);
  assert.notEqual(canonical.topics.one,board.children[0]);
  assert.equal(canonical.topics.one.changed,undefined);
  while (tasks.length) { tasks.shift()(); await Promise.resolve(); }
  await applied;
});
function queueWorld() {
  let hidden = false, dirty = true, forced = 0;
  const applied = [], reads = [], hashes = {}, dom = {};
  const read = n => {reads.push(n); if(dirty){forced++;dirty=false;}};
  const c = {hiddenRegions:{}, pageHidden:()=>hidden, tlHold(){},
    region(name) {return dom[name] ||= {getAttribute:()=>hashes[name], querySelector:()=>null, setAttribute(k,v){hashes[name]=v; dirty=true;}, set innerHTML(v){dirty=true;applied.push([name,v]);}};},
    window:{}, WsJank:null, boardReturnTimer:0, deferred:null, railGate:null, WsRail:null,
    labelEditing:()=>false, headHeld:null, scrollState(){read("scroll");return {};},
    restoreScroll(){}, doc:{activeElement:null}, pinned:()=>false, boardRead:f=>f(),
    syncSpinnerPhases(){}, restoreOpen(){}, fmtTimes(){}, sweepOutImgs(){},
    live:false, TAB:{}, TL_REGIONS:{}, sseOn:true, labelSwapped(){}, leadSwapped(){}, gpSwapped(){}, apScan(){},
    boardPending:{}, boardSeen:{}, boardOwn:{}, boardImmediate:{}, boardUserCloses:new Map(), boardFailed:null, boardJsonActive:false,
    treeRendered:null, entryRendered:null, panelRendered:null,
  };
  const s=scheduler(c); Object.assign(c,s.c); // use the scope's context directly below
  const ctx=s.c;
  for(const n of ["prepareSwap","swap","boardSwapIsolated","boardRestoreSwap","boardInputHash","boardKeepFailed","boardApplyError","applyRegions","topicKey"]) if (source("dashboard-board.js").includes("function "+n+"(")) vm.runInContext(fn("dashboard-board.js",n),ctx);
  for(const n of ["boardChoiceResets","boardCanonicalItem"]) if (source("dashboard.js").includes("function "+n+"(")) vm.runInContext(fn("dashboard.js",n),ctx);
  const stream=source("dashboard-stream.js");
  const start=stream.indexOf("  var pendingRegions =");
  if(start>=0) vm.runInContext(stream.slice(start,stream.indexOf("  var ASSETS_TRIED",start)),ctx);
  else {ctx.queueRegionApply=ev=>ctx.swap(ev.name,ev.hash,ev.html);ctx.flushRegionApplies=()=>{};ctx.pendingVisibility=()=>{};}
  return {...s, applied, reads, hashes, setHidden(v){hidden=v;ctx.pendingVisibility();},
    get forced(){return forced;}};
}
test("burst keeps latest per region and preserves last-arrival order across tasks",()=>{
  const w=queueWorld(),c=w.c;
  for(let i=0;i<40;i++){c.queueRegionApply({name:"sessions",hash:"s"+i,html:"s"+i});c.queueRegionApply({name:"git",hash:"g"+i,html:"g"+i});}
  assert.equal(w.applied.length,0); assert.equal(w.frames.size,1);
  w.frame();
  assert.deepEqual(w.applied,[["sessions","s39"]]);
  w.frame();
  assert.deepEqual(w.applied,[["sessions","s39"],["git","g39"]]);
  assert.equal(w.forced,2);
});
test("board math hydrates inserted roots during apply, after all region preparations",()=>{
  const w=queueWorld(),c=w.c,log=[],inserted=[{}];
  Object.assign(c,{boardLatest:null,boardRendered:null,boardOffered:null,boardRelease:false,ctext:null,mpend:null,
    boardInputFull:html=>html,boardStageInput:html=>html,
    readAnswers:()=>null,frameHeights:()=>null,captureBoardHistory:()=>null,anchorCards:()=>[],
    boardKeep:()=>({h:{apply:()=>log.push("keep"),end:()=>log.push("end")}}),
    morphBoard:()=>{log.push("morph");return inserted;},q:()=>[],
    mermaid:roots=>{assert.equal(roots,inserted);log.push("mermaid");},
    math:roots=>{assert.equal(roots,inserted);log.push("math");}});
  for(const n of ["bandBoard","watchBoard","setFrameHeights","mountFrames","writeAnswers","indexFrames",
    "bindCapsuleNotes","syncChips","applySent","anchorSettle","boardRecordPending","boardPendingBadge",
    "boardHoldIndicators","boardReturnApply","boardApplied"])c[n]=()=>{};
  const apply=c.prepareSwap("board","b1","incoming");
  c.prepareSwap("sessions","s1","session");
  assert.deepEqual(log,[],"preparation never morphs or hydrates math");
  assert.equal(w.applied.length,0);
  apply();apply.dispose();
  assert.deepEqual(log,["morph","mermaid","math","keep","end"]);
});
test("mode flush observes latest region DOM; reset drops queued work",()=>{
  const w=queueWorld(),c=w.c;
  c.queueRegionApply({name:"sessions",hash:"new",html:"new"});
  c.flushRegionApplies(); assert.equal(w.hashes.sessions,"new");
  c.queueRegionApply({name:"sessions",hash:"obsolete",html:"obsolete"});
  w.reset(); w.frame(); assert.equal(w.hashes.sessions,"new");
  assert.match(fn("dashboard-stream.js","connect"),/flushRegionApplies\(\);[\s\S]*var boardHeld/);
  assert.match(source("dashboard-stream.js"),/ev.name === "mode"\) \{\s*flushRegionApplies\(\)/);
});
test("hide/show and reconnect never apply an older pending update after a newer held one",()=>{
  const w=queueWorld(),c=w.c;
  c.tlCount=c.tlShown=()=>{}; c.tlHeld={};
  vm.runInContext(fn("dashboard-session-swap.js","showRegions"),c);
  c.queueRegionApply({name:"sessions",hash:"old",html:"old"});
  c.hiddenRegions.sessions={hash:"new",html:"new"};
  w.setHidden(true);
  w.setHidden(false); c.showRegions(); w.frame();
  assert.deepEqual(w.applied,[["sessions","new"]]);
  c.queueRegionApply({name:"sessions",hash:"reconnect",html:"reconnect"});
  c.flushRegionApplies(); // actual connect calls this before held()/baseline capture
  c.queueRegionApply({name:"sessions",hash:"after",html:"after"}); w.frame();
  assert.deepEqual(w.applied.slice(-2),[["sessions","reconnect"],["sessions","after"]]);
});
test("boot overview, audit, and diagrams wait for paint and separate idle slices; reset cancels them",()=>{
  const log=[], w=scheduler({swapStep:(_n,f)=>f(),cardBoard:{},WsCards:{bound:()=>true},live:false,gmenu:null,worktree:false});
  const c=w.c;
  for(const n of ["setLayout","setInput","setExtraMotion","setTab","setCtab","revealPanes",
    "restoreOpen","postDoc","boardGestureInit","bindCapsuleNotes","bandBoard","mountFramesPaced",
    "boardRestoreReload","applySent","startDraftRecovery","tlCount","apScan","syncBadge","fmtTimes",
    "pinConvo","restoreSessionView","nearTop"]) c[n]=()=>{};
  Object.assign(c,{q:()=>[],$:()=>null,boardBoxes:()=>[],hostedPage:false,handedPage:false,
    region:()=>null,mode:"live",swapBoot:true,ConvoScroll:{pinPhased(){}},location:{hash:""},
    mountBoardOverview:()=>log.push("overview"),rid:"new",
    auRowsRid:"",auScheduleReconcile:()=>log.push("audit"),auReconcileRows:()=>log.push("audit"),auInitialSync:()=>{}});
  vm.runInContext(fn("dashboard-audit-rows.js","auBootRows"),c);
  c.wbMermaidFile="/mermaid.js";
  let reveal;
  const attrs=new Map();
  const pre={isConnected:true,matches:()=>true,style:{},textContent:"graph TD",
    hasAttribute:k=>attrs.has(k),setAttribute:(k,v)=>attrs.set(k,v),replaceChildren(){}};
  c.doc.createElement=()=>({setAttribute(){}});
  c.q=(selector,r)=>r===c.doc?[pre]:[];
  c.doc.querySelector=()=>pre;
  c.IntersectionObserver=function(){};
  c.wbHistory={watch(_node,o){reveal=o.onChange;return {unwatch(){}};}};
  c.mermaid={};c.wbMermaid=()=>log.push("mermaid");
  const richRender=source("dashboard-conv-rich-render.js");
  vm.runInContext(richRender,c);
  vm.runInContext(fn("dashboard-lifecycle.js","bootSession"),c);
  c.bootSession(); c.auBootRows();
  assert.deepEqual(log,[]);
  w.frame();assert.deepEqual(log,[]);w.frame();w.slice();assert.deepEqual(log,["overview"]);
  w.frame();w.frame();w.slice();assert.deepEqual(log,["overview"]);
  reveal({visible:false});assert.deepEqual(log,["overview"]);
  reveal({visible:true,rect:{height:80}});
  assert.equal(attrs.has("data-loading"),true);
  w.frame();w.frame();w.slice();assert.deepEqual(log,["overview","audit"]);
  w.frame();w.frame();w.slice();assert.deepEqual(log,["overview","audit","mermaid"]);
  c.bootSession();c.auBootRows();w.reset();w.frame();w.slice();
  assert.deepEqual(log,["overview","audit","mermaid"]);
});
test("deferred tasks suspend while hidden or paused, resume on signals, and leave no frame loop",()=>{
  const log=[],w=scheduler();
  w.c.sessionAfterPaint(()=>log.push("overview"));
  w.c.sessionAfterPaint(()=>log.push("audit"));
  assert.deepEqual(log,[]); w.frame(); assert.deepEqual(log,[]); w.frame();
  assert.equal(w.idle.size,1); w.slice(); assert.deepEqual(log,["overview"]);
  w.paused(true); w.frame(); w.frame(); assert.equal(w.idle.size,0);
  w.paused(false); w.frame();w.frame();w.slice(); assert.deepEqual(log,["overview","audit"]);
  w.c.sessionAfterPaint(()=>log.push("obsolete")); w.reset(); w.frame();w.slice();
  assert.deepEqual(log,["overview","audit"]);assert.equal(w.frames.size,0);assert.equal(w.idle.size,0);
  w.hidden(true);w.c.sessionAfterPaint(()=>log.push("shown"));assert.equal(w.frames.size,0);
  w.hidden(false);w.frame();w.frame();w.slice();assert.equal(log.at(-1),"shown");
});
// The capture's center line: band top 20 (padTop) to bottom 900, so y = 460.
function captureWorld(cards,hits,styles){
  const col={id:"bcol",classList:{contains:()=>false},contains:()=>true,clientWidth:500,clientHeight:900,clientTop:0,getBoundingClientRect:()=>({top:0,bottom:900,left:0,right:500,width:500})};
  const c={anchorSized:{padTop:20},anchorRailInset:()=>0,anchorBotReserve:()=>0,window:{innerHeight:0},
    BoardViewport:{visibleNodes:()=>cards.slice(40,50)},doc:{elementsFromPoint:()=>hits},
    anchorOwner(n){for(let p=n;p;p=p.parentElement)if(cards.includes(p))return p;return null;},
    anchorId:n=>String(cards.indexOf(n)),
    getComputedStyle(n){if(styles)styles.set(n,(styles.get(n)||0)+1);return {display:"block",visibility:"visible",position:"static"};}};
  vm.createContext(c);for(const n of ["boardReadingProbe","boardReadingEligible","anchorBand","boardReadingBand","boardReadingAsk","boardReadingCapture"])vm.runInContext(fn("dashboard-board-anchor.js",n),c);
  return {c,col};
}
test("reading capture off any card takes the nearest drawn card and memoizes ancestor probes",()=>{
  const styles=new Map(),rects=new Map(),shared={hasAttribute:()=>false,tagName:"DIV"};
  const cards=Array.from({length:80},(_,i)=>({isConnected:true,parentElement:shared,tagName:"SECTION",children:[],
    hasAttribute:()=>false,getAttribute:()=>null,getClientRects:()=>[1],
    getBoundingClientRect(){rects.set(i,(rects.get(i)||0)+1);const top=(i-45)*100+463;return {top,bottom:top+90,height:90};}}));
  const {c,col}=captureWorld(cards,[],styles);shared.parentElement=col;
  const saved=c.boardReadingCapture(col);
  assert.equal(saved.key,"45");assert.equal(saved.chain.length,1);assert.equal(saved.chain[0].card,true);
  assert.equal(styles.get(shared),1,"the shared ancestor style is probed once");
  assert.ok([...rects.values()].every(n=>n===1));assert.equal(rects.size,10,"only the drawn band is measured");
});


test("real stream handlers patch every baseline and observe every ask while only the final rail reaches DOM",()=>{
  const w=queueWorld(),c=w.c,observed=[],merges=[],paths=[];
  let events;
  Object.assign(c,{shell:false,framed:false,shHidden:false,worktree:false,mode:"live",rid:"s1",
    boardLatest:null,railRendered:null,railAttention:{observe(rows,_rid,baseline){observed.push([rows.slice(),baseline]);}},
    railMinGen:0,railHoverUpdates:null,wsAdmissionCapture(){},railScrollTop:()=>12,railFocus:()=>null,
    railMarks(){},railScrollTo(){},railRefocus(){},tlHold(){},boardReturnTimer:0,
    connected(){},trackerLost(){},syncBadge(){},liveMode:true,boardInputFull:()=>null,
    held:()=>JSON.stringify(w.hashes),location:{pathname:"/s/s1"},
    openStream(path,on){events=on.events;paths.push(path);return {close(){}};},
    WsRail:{
      staleRail:()=>false,
      rowInputFull:html=>({rows:[html],parsed:{rows:[html]}}),
      rowInputPatch(base,ev){return {rows:base.rows.concat(ev.rows)};},
      rowInputAttentionRows:input=>input.rows,
      rowInputSignals:input=>({rows:input.rows}),
      mergeRows(_el,_old,next){merges.push(next.rows.slice());return true;},
      rowInputHTML:input=>JSON.stringify(input.rows)
    },
    frag:html=>({rows:JSON.parse(html)}),
    q:(_selector,fragment)=>fragment.rows,
    apScan(){},modeChanged(){assert.equal(w.hashes.rail,"r3");}
  });
  c.WebSocket=function(){};
  const stream=source("dashboard-stream.js"),start=stream.indexOf("  var ASSETS_TRIED");
  vm.runInContext(stream.slice(start),c);
  c.connect();
  events.region({name:"rail",hash:"r0",html:"baseline"});
  events["rail-rows"]({hash:"r1",rows:["ask-open"]});
  events["rail-rows"]({hash:"r2",rows:["ask-close"]});
  assert.equal(merges.length,0);
  assert.deepEqual(observed.map(x=>Array.from(x[0])),[["baseline"],["baseline","ask-open"],["baseline","ask-open","ask-close"]]);
  assert.equal(observed[0][1],true);
  w.frame();assert.deepEqual(merges,[["baseline","ask-open","ask-close"]]);
  events["rail-rows"]({hash:"r3",rows:["mode-before"]});
  events.region({name:"mode",hash:"m1",html:"session"});
  assert.equal(w.hashes.rail,"r3");
  events["rail-rows"]({hash:"r4",rows:["reconnect-before"]});
  c.connect();
  assert.match(paths.at(-1),/r4/);
  w.frame();assert.equal(merges.length,3,"old queued callbacks cannot repeat an apply");
});

test("a failed region prepare/apply does not discard later regions or the event forcing a flush",()=>{
  const w=queueWorld(),c=w.c,log=[],errors=[];
  c.console={error(...args){errors.push(args);}};
  let socket;
  c.location={protocol:"http:",host:"localhost"};
  c.WebSocket=function(){socket=this;};
  c.prepareSwap=(name)=>{
    if(name==="bad-prepare")throw Error("prepare");
    const apply=()=>{log.push(name);if(name==="bad-apply")throw Error("apply");};
    apply.dispose=()=>log.push("dispose:"+name);
    return apply;
  };
  vm.runInContext(fn("dashboard-stream.js","openStream"),c);
  c.openStream("/events",{events:{"conv-reveal"(){log.push("conv-reveal");}}});
  for(const name of ["bad-prepare","bad-apply","good"])c.queueRegionApply({name,hash:"h",html:"x"});
  assert.doesNotThrow(()=>socket.onmessage({data:JSON.stringify({event:"conv-reveal",data:{}})}));
  assert.deepEqual(log,["bad-apply","dispose:bad-apply","good","dispose:good","conv-reveal"]);
  assert.equal(errors.length,2);
  w.frame();assert.equal(log.at(-1),"conv-reveal");
});

test("reading capture skips zero-box/maximized hits and keeps the innermost node with its id ancestor",()=>{
  const shared={hasAttribute:()=>false,tagName:"DIV"};
  const cards=Array.from({length:80},(_,i)=>({isConnected:true,parentElement:shared,tagName:"SECTION",children:[],
    hasAttribute:k=>k==="data-max"&&i===40,getAttribute:()=>null,getClientRects:()=>i>=50?[]:[1],
    getBoundingClientRect:()=>({top:(i-45)*100+400,bottom:(i-44)*100+400,height:100})}));
  const el=(parent,id,top,h)=>{const n={parentElement:parent,tagName:"DIV",children:[],id,hasAttribute:()=>false,getAttribute:k=>k==="id"?id:null,
    getClientRects:()=>[1],getBoundingClientRect:()=>({top,bottom:top+h,height:h})};parent.children.push(n);return n;};
  const maxed=el(cards[40],"",400,800),zero=el(cards[50],"",455,10);zero.getClientRects=()=>[];
  const inner=el(cards[45],"outer",400,100),leaf=el(inner,"",450,20);
  const {c,col}=captureWorld(cards,[maxed,zero,leaf,inner,cards[45]]);shared.parentElement=col;
  const saved=c.boardReadingCapture(col);
  assert.equal(saved.key,"45");
  assert.equal(saved.chain[0].node,leaf);assert.equal(saved.chain[0].rel,50);
  assert.equal(saved.chain[1].node,inner);assert.equal(saved.chain[1].id,"outer");assert.equal(saved.chain[1].entry,null);
  assert.equal(saved.chain[2].card,true);
});

test("user jump reads visibility before publishing button changes",()=>{
  const reads=[],writes=[],log=[];
  const btn={hidden:true,getAttribute:()=>null,setAttribute(){log.push("attribute");},title:""};
  const c={convo:{getBoundingClientRect(){log.push("rect");return {top:0,bottom:400};},querySelectorAll:()=>[]},
    userJumpBtn:btn,userJumpFrame:0,ensureUserJump:()=>btn,visible(){log.push("visible");return true;},
    userJumpTarget:()=>({dir:"down"}),sessionCurrent:()=>()=>true,wsT:k=>k,
    requestAnimationFrame:f=>reads.push(f),wsReadPhase:f=>reads.push(f),wsWritePhase:f=>writes.push(f)};
  vm.createContext(c);
  for(const n of ["updateUserJump","scheduleUserJump"])vm.runInContext(fn("dashboard-conv-navigation.js",n),c);
  c.scheduleUserJump();assert.deepEqual(log,[]);
  reads.shift()();assert.deepEqual(log,["visible","rect"]);assert.equal(btn.hidden,true);
  writes.shift()();assert.equal(btn.hidden,false);assert.equal(log.at(-1),"attribute");
});

test("shared visibility watchers initialize all scroll owners after later geometry reads",()=>{
  const reads=[],writes=[],log=[];
  let dirty=false;
  function read(name) { assert.equal(dirty,false,'read after owner write: '+name); log.push(name); }
  const c={document:{body:{},documentElement:{}},addEventListener(){},removeEventListener(){},
    wsReadPhase:f=>reads.push(f),wsWritePhase:f=>writes.push(f),
    IntersectionObserver:class {observe(){} unobserve(){}},
    requestAnimationFrame:f=>reads.push(f)};
  c.window=c;vm.createContext(c);
  vm.runInContext(source("stream-view.js",true),c);
  const kit=c.viewKit(c);
  const scrollers=[12,34].map(top=>({isConnected:true,id:"",wbScrollOwner:true,
    classList:{contains:k=>k==="gal-pbody"},
    get scrollTop(){read('top');return top;},
    style:{get overflowAnchor(){return '';},set overflowAnchor(v){dirty=true;log.push('owner:'+v);}},
    addEventListener(){},removeEventListener(){}}));
  for(const s of scrollers)kit.watch({isConnected:true,parentElement:s,checkVisibility(){read('visibility');return true;}});
  while(reads.length)reads.shift()();
  read('later session geometry');
  assert.equal(scrollers[0].wbViewOwner,undefined);
  while(writes.length)writes.shift()();
  assert.deepEqual(scrollers.map(s=>s.wbViewOwner.wrote),[12,34]);
  assert.equal(log.filter(x=>x==='top').length,2,'owner construction does not reread after writes');
  scrollers.forEach(s=>s.isConnected=false);kit.sweep();
  assert.ok(scrollers.every(s=>!s.wbViewOwner),'disconnected owners still retire');
});

test("swap view restore skips unchanged numeric scroll assignments using the read snapshot",()=>{
  const reads=[],writes=[],placed=[];
  let phase='read';
  function pane(id,top){return {id,get scrollTop(){assert.equal(phase,'read');return top;},set scrollTop(v){placed.push([id,v]);}};}
  const panes={same:pane('same',0),changed:pane('changed',8)},document=pane('document',0);
  const c={shell:false,swapBoot:true,sessionViewReady:false,location:{pathname:'/s/new',hash:''},
    sessionViews:()=>[{page:'/s/new',panes:{same:0,changed:19},top:0,board:[]}],
    PANES:['same','changed'],paneScroll:{},$:id=>panes[id],visible:()=>true,
    restoreSessionConversation(){},sessionBoardReloadPending:()=>false,
    doc:{scrollingElement:document},window:{},
    wsReadPhase:f=>reads.push(f),wsWritePhase:f=>writes.push(f)};
  vm.createContext(c);
  for(const n of ['placeSessionScroll','restoreSessionView'])vm.runInContext(fn('dashboard-session-view.js',n),c);
  c.restoreSessionView();while(reads.length)reads.shift()();
  phase='write';while(writes.length)writes.shift()();
  assert.deepEqual(placed,[['changed',19]]);
  assert.equal(c.sessionViewReady,true);
});

test("shell resync joins the final boot read pass with the incoming title before writes",async ()=>{
  const log=[],frames=[],tasks=[];
  const c={swapGen:1,sessionCurrent:()=>()=>true,swapStepBegin:()=>null,window:{},doc:{title:'old'},root:{},SWAP_ROOT:[],region:()=>null,
    swapSlot(){},$:()=>null,streamInputSeedFragment(){}, bindSession(){},sessionBootHooks:[],
    requestAnimationFrame:f=>(frames.push(f),frames.length),cancelAnimationFrame(){},
    swapStep:(_name,f)=>f(),setTimeout:f=>tasks.push(f),
    bootSession(){log.push('boot');c.wsWritePhase(()=>log.push('write'));},
    sessionRun(){log.push('hooks');},connect(){log.push('connect');}};
  c.window=c;vm.createContext(c);
  vm.runInContext(source('../../wswhiteboard/assets/layout-phase.js'),c);
  vm.runInContext(fn('dashboard-session-swap.js','applySwapContent'),c);
  const applied=c.applySwapContent({boot:{title:'incoming'},regions:{}},()=>{
    log.push('resync:'+c.doc.title);
    c.wsReadPhase(()=>log.push('header read'));
  });
  assert.deepEqual(log,['boot']);
  while(tasks.length){tasks.shift()();await Promise.resolve();}
  await applied;
  assert.deepEqual(log,['boot','resync:incoming','header read','write','connect']);
});

test("hosted rail measurements and stopped callbacks cannot publish during later geometry reads",()=>{
  const reads=[],writes=[];
  const go=fs.readFileSync(path.join(__dirname,'../wswhiteboard/rail_offsets_test.go'),'utf8');
  const prelude=go.match(/const railPrelude = `([\s\S]*?)\n`/)[1];
  const c=vm.createContext({});vm.runInContext(prelude,c);
  c.window.wsReadPhase=f=>reads.push(f);c.window.wsWritePhase=f=>writes.push(f);
  // Keep captured callbacks runnable to exercise the stale guards after cancellation.
  const cancelled=new Set();
  c.window.wsLayoutScheduler={cancelOwner:owner=>cancelled.add(owner)};
  vm.runInContext(source('rail.js',true),c);
  c.writes.length=0;
  while(reads.length)reads.shift()();
  assert.equal(c.writes.length,0,'sticky offsets wait behind geometry readers');
  assert.ok(writes.length);
  while(writes.length)writes.shift()();
  assert.ok(c.writes.length,'measured offsets publish');
  c.window.wbRail.refresh();while(reads.length)reads.shift()();
  c.window.wbRail.off();const afterOff=c.writes.length;
  while(writes.length)writes.shift()();
  assert.equal(c.writes.length,afterOff,'retained writes cannot touch the retired board');
  vm.runInContext(source('rail.js',true),c);
  c.window.wbRail.off();while(reads.length)reads.shift()();
  assert.equal(cancelled.size,2,'each rail retires its own scheduler jobs');
  assert.equal(writes.length,0,'retained setup observes cancellation');
});

test("hosted pill measurements publish after readers and retained steps stop at teardown",()=>{
  const reads=[],writes=[];
  const go=fs.readFileSync(path.join(__dirname,'../wswhiteboard/pill_segments_test.go'),'utf8');
  const prelude=go.match(/const pillSegPrelude = `([\s\S]*?)\n`/)[1];
  const c=vm.createContext({});vm.runInContext(prelude,c);
  vm.runInContext(`
    Object.defineProperty(E.prototype,'parentNode',{get:function(){return this.parent;}});
    E.prototype.removeChild=function(n){this.children.splice(this.children.indexOf(n),1);n.parent=null;};
  `,c);
  const keys=new Map();
  c.window.wsReadPhase=f=>reads.push(f);
  c.window.wsWritePhase=(f,o)=>{keys.set(f,o&&o.key);writes.push(f);};
  vm.runInContext(source('pill.js',true),c);
  while(reads.length)reads.shift()();
  const before=vm.runInContext('JSON.stringify(shown(pill(0)))',c);
  assert.equal(before,'null','initial pill labels have not published in the read phase');
  while(writes.length)writes.shift()();
  assert.notEqual(vm.runInContext('JSON.stringify(shown(pill(0)))',c),before);
  c.window.wbPill.update();while(reads.length)reads.shift()();
  c.window.wbPill.off();while(writes.length)writes.shift()();
  assert.equal(c.host.children.length,0,'queued publication cannot resurrect removed wrappers');
  vm.runInContext(source('pill.js',true),c);
  c.window.wbPill.off();while(reads.length)reads.shift()();
  assert.equal(c.host.children.length,0,'retained setup observes cancellation');
  // The pill source bundles pill-pager.js, a separate surface that wbPill.off
  // does not own: its initial scan and measure commit stay queued here.
  const pagerKeys=new Set(['ask-pager-scan','ask-jump-commit']);
  assert.equal(writes.filter(f=>!pagerKeys.has(keys.get(f))).length,0);
});

test("mermaid processed pre bypasses admission/spinner across reset, preserves mid-load guard, and unwatches sync onChange",()=>{
  const w=scheduler(),c=w.c;
  const scripts=[];
  let wbMermaidCalls=0,unwatchCalls=0;
  function makePre(svgText,processed){
    const attrs=new Map();
    if(processed)attrs.set("data-processed","true");
    return {
      isConnected:true,matches:()=>true,style:{},innerHTML:svgText,textContent:svgText,
      hasAttribute:k=>attrs.has(k),getAttribute:k=>attrs.get(k)??null,
      setAttribute:(k,v)=>attrs.set(k,String(v)),removeAttribute:k=>attrs.delete(k),
      replaceChildren(node){this.innerHTML=node&&node.className?`<span class="${node.className}"></span>`:"";}
    };
  }
  c.wbMermaidFile="/mermaid.js";
  c.wbMermaid=()=>{wbMermaidCalls++;};
  c.doc.createElement=tag=>{
    if(tag==="script"){const s={tag,src:"",onload:null,onerror:null,remove(){}};return s;}
    return {className:"",setAttribute(){}};
  };
  c.doc.head={appendChild(s){scripts.push(s);}};
  c.IntersectionObserver=function(){};
  c.q=()=>[];
  const richRender=source("dashboard-conv-rich-render.js");
  vm.runInContext("(function(){\n"+richRender+"\nwindow.__testMermaid=mermaid;\n})();",c);
  const runMermaid=c.__testMermaid;

  // 1. Synchronous watch onChange still triggers unwatch, and mid-load session reset preserves mermaidLoading.
  const fresh=makePre("graph TD; A-->B",false);
  c.wbHistory={watch(_node,o){o.onChange({visible:true,rect:{height:75}});return {unwatch(){unwatchCalls++;}};}};
  runMermaid(fresh);
  w.frame();w.frame();w.slice();
  assert.equal(unwatchCalls,1,"sync onChange must still unwatch the observer");
  assert.equal(fresh.style.minHeight,"75px");
  w.frame();w.frame();w.slice();
  assert.equal(scripts.length,1,"first mermaid script load started");

  // Reset session mid-load: second mermaidDraw must not append a duplicate script, and first onload still triggers wbMermaid.
  w.reset();
  const second=makePre("graph TD; C-->D",false);
  runMermaid(second);
  w.frame();w.frame();w.slice();
  w.frame();w.frame();w.slice();
  assert.equal(scripts.length,1,"session reset mid-load must not cause duplicate script load");
  c.mermaid={};
  scripts[0].onload();
  assert.equal(wbMermaidCalls,1,"onload after session reset still runs wbMermaid");

  // 2. Processed <pre> (cloned or retained across session reset) bypasses admission and never gets replaced with a spinner.
  const drawn=makePre("<svg>drawn</svg>",true);
  drawn.setAttribute("data-wb-src","graph TD; X-->Y");
  drawn.setAttribute("data-wb-tone","dark");
  assert.equal(c.wbMermaidAllowed(drawn),true,"processed pre bypasses admission");
  runMermaid(drawn);
  w.frame();w.frame();w.slice();
  assert.equal(drawn.innerHTML,"<svg>drawn</svg>","processed pre SVG must not be replaced by spinner");
  assert.equal(drawn.hasAttribute("data-loading"),false);
});

test("mermaid async watch completion followed by session reset calls unwatch once and failed script load resets mermaidLoading",()=>{
  const w=scheduler(),c=w.c;
  const scripts=[];
  let unwatchCalls=0,onChangeCb=null;
  function makePre(svgText){
    const attrs=new Map();
    return {
      isConnected:true,matches:()=>true,style:{},innerHTML:svgText,textContent:svgText,
      hasAttribute:k=>attrs.has(k),getAttribute:k=>attrs.get(k)??null,
      setAttribute:(k,v)=>attrs.set(k,String(v)),removeAttribute:k=>attrs.delete(k),
      replaceChildren(node){this.innerHTML=node&&node.className?`<span class="${node.className}"></span>`:"";}
    };
  }
  c.wbMermaidFile="/mermaid.js";
  c.wbMermaid=()=>{};
  c.doc.createElement=tag=>{
    if(tag==="script"){return {tag,src:"",onload:null,onerror:null,remove(){}};}
    return {className:"",setAttribute(){}};
  };
  c.doc.head={appendChild(s){scripts.push(s);}};
  c.IntersectionObserver=function(){};
  c.q=()=>[];
  c.wbHistory={watch(_node,o){onChangeCb=o.onChange;return {unwatch(){unwatchCalls++;}};}};
  const richRender=source("dashboard-conv-rich-render.js");
  vm.runInContext("(function(){\n"+richRender+"\nwindow.__testMermaid=mermaid;\n})();",c);

  const pre=makePre("graph TD; A-->B");
  c.__testMermaid(pre);
  w.frame();w.frame();w.slice();
  assert.equal(typeof onChangeCb,"function","watch registered onChange");
  assert.equal(unwatchCalls,0,"not unwatched before async completion");

  onChangeCb({visible:true,rect:{height:64}});
  assert.equal(unwatchCalls,1,"async completion unwatches once");

  // Failed script load resets mermaidLoading so a later draw retries.
  w.frame();w.frame();w.slice();
  assert.equal(scripts.length,1,"script load started");
  scripts[0].onerror();

  // Session reset after async completion must not call unwatch a second time.
  w.reset();
  assert.equal(unwatchCalls,1,"session reset after async completion must not call unwatch again");

  // Retry after failed script load appends a new script.
  const retryPre=makePre("graph TD; C-->D");
  c.__testMermaid(retryPre);
  w.frame();w.frame();w.slice();
  onChangeCb({visible:true,rect:{height:48}});
  w.frame();w.frame();w.slice();
  assert.equal(scripts.length,2,"failed script load resets mermaidLoading so retry appends script");
});

test("board stage crumbs accumulate per node without changing reads or call order", () => {
  function run(instrumented) {
    const w = queueWorld(), c = w.c, log = [];
    let clock = 0;
    const call = name => () => { log.push(name); clock += 3; };
    const nodes = [
      { tagName: "TEMPLATE", hasAttribute: () => true },
      { tagName: "SECTION", __wbVirtualTaken: {history: {}, openDetails: {}, frameH: {}, answers: {}, scrollTop: 9} },
      { tagName: "SECTION" }
    ];
    const frames = nodes.map(() => ({}));
    Object.assign(c, {
      performance: {now: () => clock}, Date, boardLatest: null, boardRendered: null,
      boardOffered: null, boardRelease: false, ctext: {}, mpend: null,
      boardInputFull: x => x, boardStageInput: x => x,
      readAnswers: call("readAnswers"), frameHeights: call("frameHeights"),
      captureBoardHistory: call("captureBoardHistory"), anchorCards: call("anchorCards"),
      boardKeep: () => { call("boardKeep")(); return {h: {apply: call("keep.apply"), end: call("keep.end")}}; },
      morphBoard: () => { call("morphBoard")(); return nodes; },
      q: (sel, n) => sel === ".doc-frame" ? [frames[nodes.indexOf(n)]] : [],
      wbHistory: Object.fromEntries(["sweep","init","restore","refreshImages"].map(n => [n, call("history."+n)])),
      WsCards: {decorate: call("decorate")},
      WsPanelCard: {sync: call("panel.sync")}, wbForm: call("form"),
      WsOverview: {refresh: call("overview.refresh")}
    });
    for (const n of ["bandBoard","watchBoard","virtualRestoreOpen","restoreOpen","fmtTimes","sweepOutImgs",
      "setFrameHeights","mountFrames","writeAnswers","indexFrames","bindCapsuleNotes","mermaid","math",
      "syncChips","syncMarkers","renderImgs","applySent","syncWbUpdateItems","anchorSettle",
      "boardRecordPending","boardPendingBadge","boardHoldIndicators","boardReturnApply","boardApplied",
      "restoreScroll"]) c[n] = call(n);
    if (instrumented) { vm.runInContext(source("dashboard-jank.js"), c); c.WsJank.start(); }
    else c.performance.now = () => { throw Error("absent recorder must never read the clock"); };
    c.applyRegions([{name: "board", hash: "b1", html: "incoming"},
      {name: "sessions", hash: "s1", html: "session"}]);
    return {w, c, log, frames, nodes};
  }
  const baseline = run(false), measured = run(true);
  assert.deepEqual(measured.log, baseline.log);
  assert.equal(measured.w.forced, baseline.w.forced);
  assert.equal(measured.w.forced, 1);
  assert.deepEqual(measured.w.reads, baseline.w.reads);
  assert.equal(measured.w.hashes.board, "b1");
  assert.equal(measured.w.hashes.sessions, "s1");
  assert.equal(measured.nodes[1].scrollTop, 9);
  assert.ok(measured.frames.slice(1).every(f => f.wbKeep));
  const crumbs = Array.from(measured.c.WsJank.getCrumbs()).filter(c => c.op === "apply");
  assert.deepEqual(crumbs.map(c => c.phase), ["capture","morph","history","disclosure","frames","answers","decoration","post","settle"]);
  const expected = {capture:15, morph:15, history:18, disclosure:27, frames:15, answers:9, decoration:6, post:36, settle:27};
  for (const crumb of crumbs) {
    assert.equal(crumb.kind, "board");
    assert.equal(crumb.region, "board");
    assert.equal(crumb.durMs, expected[crumb.phase], crumb.phase);
    if (/^(history|disclosure|frames|answers|decoration)$/.test(crumb.phase)) assert.equal(crumb.count, 3);
  }
});
test("accumulated stage records one sanitized breadcrumb and never owns a stall", () => {
  const c = vm.createContext({performance: {now: () => 50}, Date});
  vm.runInContext(source("dashboard-jank.js"), c);
  c.WsJank.start();
  c.WsJank.stage("board", {op:"apply",region:"board",phase:"history",count:7,secret:"omit"}, 12, 900);
  const crumbs = c.WsJank.getCrumbs();
  assert.equal(crumbs.length, 1);
  assert.equal(crumbs[0].durMs, 900);
  assert.equal(crumbs[0].ts, 12);
  assert.equal(crumbs[0].phase, "history");
  assert.equal(crumbs[0].secret, undefined);
  assert.equal(c.WsJank.count(), 0);
  assert.equal(c.WsJank.now(), 50);
});


test("board region incarnation is current before history restore and older markers preserve it", () => {
  const w=queueWorld(),c=w.c,restored=[];
  let incarnation="old", incoming="new", marker=null;
  c.root.setAttribute=(k,v)=>{if(k==="data-board-incarnation")incarnation=v;};
  Object.assign(c,{boardLatest:null,boardRendered:null,boardOffered:null,boardRelease:false,ctext:null,mpend:null,
    boardInputFull:x=>x,boardStageInput:x=>x,
    readAnswers:()=>null,frameHeights:()=>null,captureBoardHistory:()=>null,anchorCards:()=>[],
    boardKeep:()=>({h:{apply(){},end(){}}}),q:()=>[],
    morphBoard:()=>{marker=incoming===null?null:{getAttribute:()=>incoming};return [{tagName:"SECTION"}];},
    wbHistory:{sweep(){},init(){},restore(){restored.push(incarnation);},refreshImages(){}}});
  for(const n of ["bandBoard","watchBoard","setFrameHeights","mountFrames","writeAnswers","indexFrames",
    "bindCapsuleNotes","syncChips","applySent","anchorSettle","boardRecordPending","boardPendingBadge",
    "boardHoldIndicators","boardReturnApply","boardApplied","mermaid","math"])c[n]=()=>{};
  c.region("board").querySelector=sel=>{assert.equal(sel,'template[data-history-images][data-board-incarnation]');return marker;};
  c.applyRegions([{name:"board",hash:"one",html:"incoming"}]);
  assert.equal(incarnation,"new");assert.deepEqual(restored,["new"]);
  incoming=null;c.applyRegions([{name:"board",hash:"two",html:"legacy"}]);
  assert.equal(incarnation,"new");assert.deepEqual(restored,["new","new"]);
  assert.match(source("dashboard-session-swap.js"),/var SWAP_ROOT = \[[^;]*"data-board-incarnation"/);
});
