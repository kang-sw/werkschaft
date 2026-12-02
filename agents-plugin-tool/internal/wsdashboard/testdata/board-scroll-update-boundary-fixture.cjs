#!/usr/bin/env node
'use strict';
// Chromium fixture for update-boundary acceptance. Services unrelated to board
// geometry are adapters; board/history/frame/layout implementations are shipped sources.

const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');


const DEFAULT_PW = 'C:\\Users\\user\\AppData\\Local\\npm-cache\\_npx\\e41f203b7505f1fb\\node_modules\\playwright';
const pwPath = process.env.WS_PLAYWRIGHT_MODULE || (fs.existsSync(DEFAULT_PW) ? DEFAULT_PW : 'playwright');
const { chromium } = require(pwPath);

const WSD = path.join(__dirname, '../assets');
const WSW = path.join(__dirname, '../../wswhiteboard/assets');
const read = (dir, name) => fs.readFileSync(path.join(dir, name), 'utf8');
function shipped(dir, file, name) {
  const source = read(dir, file), start = source.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  const end = source.indexOf('\n  }', start);
  return source.slice(start, end + 4);
}

function fixtureHtml(count) {
  const css = ['page.css', 'page-items.css', 'page-panels.css', 'page-stream.css', 'page-sticky.css']
    .map(f => read(WSW, f)).concat(['dashboard.css', 'dashboard-layout.css', 'dashboard-board.css'].map(f => read(WSD, f))).join('\n');
  const topics = Array.from({ length: count }, (_, i) => `<section class="topic" id="topic-${i}" data-topic="topic-${i}" data-th="r${i}">
      <div class="tophead"><div class="tbar"><span class="tname">Topic ${i}</span></div></div>
      <div class="tbody"><div class="before"><div class="spacer" style="height:100px"></div></div><div id="read-${i}" data-entry="e${i}" class="reading-line">Reading ${i}</div><div class="after" style="height:300px"></div></div></section>`).join('\n');
  return `<!doctype html><html data-mode="live" data-theme="light"><head><meta charset="utf-8"><style>
${css}
html, body { height: 100%; margin: 0; overflow: hidden; background: var(--wb-bg); color: var(--wb-fg); }
.dwrap { height: 100vh; display: flex; flex-direction: column; }
.dbody { flex: 1 1 0; min-height: 0; display: flex; }
.dgrid { width: 100%; }
#bcol { height: 100%; min-height: 0; overflow-y: auto; padding: 2px 12px 0 12px; }
section.topic { background: var(--wb-card); border-radius: var(--wb-radius); margin-bottom: 16px; }
</style></head><body class="dash live"><div class="dwrap"><div class="dbody"><main id="grid" class="dgrid live" data-tab="board"><header class="chead">Conversation</header><div class="convo">Conversation pane</div><footer class="composer">Composer</footer>
<div id="bcol" class="bcol"><div id="r-board" class="r-board" data-region="board">${topics}</div></div></main></div></div></body></html>`;
}

function bootstrap() {
  const anchorJs = ['dashboard-board-virtual.js', 'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js', 'dashboard-board-reveal.js']
    .map(f => read(WSD, f)).join('');
  return `(function () {
    var doc = document;
    function $(id) { return doc.getElementById(id); }
    function q(s, box) { return Array.prototype.slice.call((box || doc).querySelectorAll(s)); }
    function region(name) { return doc.querySelector('[data-region="' + name + '"]'); }
    function topicKey(n) { return n && n.getAttribute ? n.getAttribute("data-topic") : null; }
    function reducedMotion() { return false; }
    var boardPending = {}, boardSnap = null;
    function boardFlushViewed() {}
    function wsT(k) { return k; }
    var resets = []; function onSessionReset(f) { resets.push(f); }
    var root=doc.documentElement, framed=false, rid='browser-session', shHidden=false;
    ${anchorJs}

    ${read(WSD, 'dashboard-layout-phase.js')}
    ${read(WSW, 'stream-view.js')}
    var board = region('board');
    var kit = viewKit(window);
    var histories = function () { return q('.wb-history'); }, gaps = function () { return []; };
    var syncGapAttrs = function () {}, panelState = null, initialOps = null;
    var resume = function () {}, bandBoard = function () {};
    var fill = function () {}, progressBatch = function () {}, arm = function () {};
    ${shipped(WSW, 'stream-navigation.js', 'init')}
    var keeps = 0, keep = kit.keep;
    kit.keep = function (n, opt) {
      if (!BoardScroll.owns($('bcol')) || kit.owner($('bcol')) !== BoardScroll) throw Error('history before owner');
      keeps++;
      return keep(n, Object.assign({}, opt, {scroller: $('bcol')}));
    };
    window.wbForm = function () { init(doc); };
    var cardBoard = null, bootingPanes = false, live = false, worktree = false, gmenu = null;
    var mode = 'live', hostedPage = false, handedPage = false, swapBoot = false;
    var swapStep = function (_, f) { return f(); };
    var restoreOpen = function () {}, postDoc = function () {}, bindCapsuleNotes = function () {};
    var boardBoxes = function () { return []; }, mountFramesPaced = function () {};
    var boardRestoreReload = anchorInit, applySent = function () {}, startDraftRecovery = function () {};
    var tlCount = function () {}, apScan = function () {}, syncBadge = function () {}, fmtTimes = function () {};
    var mermaid = function () {}, math = function () {}, pinConvo = function () {}, restoreSessionView = function () {}, nearTop = function () {};
    ${shipped(WSD, 'dashboard-lifecycle.js', 'bootSession')}
    var history = doc.createElement('div');
    history.className = 'wb-history';
    history.innerHTML = '<div class="history-live">History</div>';
    $('topic-0').querySelector('.tbody').appendChild(history);
    var legacy = kit.owner($('bcol'));
    var cleanups = [];
    function sessionScoped(f) { cleanups.push(f); }
    ${read(WSD,'dashboard-board.js')}
    bootSession();
    ${shipped(WSD, 'cards-toolbar.js', 'captureFreeOffset')}
    ${shipped(WSD, 'cards-toolbar.js', 'suspendFreeNode')}
    ${shipped(WSD, 'cards-toolbar.js', 'restoreFreeNode')}
    ${shipped(WSD, 'cards-sheet.js', 'shrinkNode')}
    ${shipped(WSD, 'cards-sheet.js', 'sizeSheetFrames')}
    ${shipped(WSD, 'cards-sheet.js', 'shrink')}
    var sheetBtn = function () { return null; };
    var dg = null, raf = 0, over = function () {};
    ${shipped(WSD, 'cards-drag.js', 'autoScroll')}
    window.__board = {
      settle: function () { anchorSettle(null); },
      warm: function () {
        cleanups.splice(0).forEach(function (f) { f(); });
        resets.forEach(function (f) { f(); });
        history._wbHistoryBound = false;
        bootSession(); wsLayoutFlush();
        if (kit.owner($('bcol')) !== BoardScroll || !legacy.dead) throw Error('adoption/swap');
        return keeps;
      },
      inner: function (node) { kit.jump(node, {behavior:'instant', block:'start'}); },
      capture: captureFreeOffset, release: suspendFreeNode, restore: restoreFreeNode,
      maximize: function (node) { var t = {topic:true, el:node, freeOffset:captureFreeOffset(node)}; suspendFreeNode(node); node.setAttribute('data-max',''); return t; },
      minimize: function (t) { shrink(t); restoreFreeNode(t.el,t.freeOffset); },
      drag: function () { dg = {on:true, edge:1, scr:$('bcol')}; autoScroll(); dg=null; }
    };

    ${boundarySource()}
  })();`;
}


// Application adapters supply unrelated services; update/morph/history/height/layout
// code below is loaded verbatim from the shipping classic-script fragments.
function boundarySource() {
  return `
    ${shipped(WSD,'dashboard.js','boardRead')}
    function sessionRaf(fn){return requestAnimationFrame(fn);}
    function frag(html) { var t=doc.createElement('template');t.innerHTML=html;return t.content; }
    function editing(){return false;}
    function inBoard(n){return !!(n&&n.closest&&n.closest('section.topic,.bcard'));}
    function readAnswers(){return {};} function writeAnswers(){}
    function sweepOutImgs(){} function syncSpinnerPhases(){} function syncChips(){}
    function restoreScroll(){} function scrollState(){return [];}
    function postTheme(){} function forgetOpen(){}
    function convoFrame(){return false;} function convoFrameSwap(){} function convoFrameHeights(){}
    function convoFramesSync(){} function docHidden(){return false;}
    var deferred=null,boardOverviewHeld=null,boardDragHeld=null,ctext=null,mpend=null;
    var TAB={},TL_REGIONS={},mountList=[],mountTask=false;
    window.WsCards={
      docked:function(){return [];}, isDocked:function(n){return !!n.closest('.bgal');},
      weave:function(want){return {board:want,pins:[]};},
      settle:function(el,plan){
        Array.from(el.childNodes).forEach(function(n){if(plan.board.indexOf(n)<0)n.remove();});
        plan.board.forEach(function(n,i){if(el.childNodes[i]!==n)el.insertBefore(n,el.childNodes[i]||null);});
      }
    };
    ${read(WSD,'dashboard-board-staging.js')}
    ${read(WSD,'dashboard-frames.js')}
    boardBoxes=function(){return [region('board')];};
    kit.keep=keep;
    window.wbHistory=Object.assign({},kit,{
      capture:function(){return {};}, prepare:function(){}, restore:function(){},
      init:function(){window.wbForm();}, refreshImages:function(){}
    });
    window.__trace=[];window.__writes=[];window.__ro=[];
    var nativeSet=Object.getOwnPropertyDescriptor(Element.prototype,'scrollTop');
    var col=$('bcol'), nativeTo=col.scrollTo.bind(col);
    Object.defineProperty(col,'scrollTop',{configurable:true,
      get:function(){return nativeSet.get.call(this);},
      set:function(v){window.__writes.push({method:'set',v:v,t:performance.now(),state:BoardScroll.state(),frame:window.__frameStamp});window.__trace.push('outer');nativeSet.set.call(this,v);}
    });
    col.scrollTo=function(o){window.__writes.push({method:'scrollTo',v:o.top,t:performance.now(),state:BoardScroll.state(),frame:window.__frameStamp});window.__trace.push('outer');nativeTo(o);};
    var originalBegin=BoardScroll.beginUpdate, originalCommit=BoardScroll.commitUpdate;
    BoardScroll.beginUpdate=function(why){window.__trace.push('begin:'+why);return originalBegin.apply(BoardScroll,arguments);};
    BoardScroll.commitUpdate=function(t){window.__trace.push('commit');return originalCommit.call(BoardScroll,t);};
    var originalMorph=morphBoard;
    morphBoard=function(){window.__trace.push('morph');return originalMorph.apply(null,arguments);};
    var originalLayout=BoardViewport.flush;
    BoardViewport.flush=function(){window.__trace.push('layout');return originalLayout.apply(BoardViewport,arguments);};
    function observe(){} // BoardViewport owns the production bounded card observer.
    var originalSettle=anchorSettle;
    anchorSettle=function(){var out=originalSettle.apply(null,arguments);observe();return out;};
    window.__fixture={
      kit:kit,
      reset:function(){
        var fresh=boardInputFragment(boardLatest.html);
        cleanups.splice(0).forEach(function(f){f();});resets.forEach(function(f){f();});
        region('board').replaceChildren(fresh);rid+='-next';history._wbHistoryBound=false;
        boardSeed();bootSession();wsLayoutFlush();
      },
      settle:function(){anchorSettle(null);},
      update:function(html,hash){swap('board',hash,html,true);observe();},
      patch:function(ev){var next=boardInputPatch(boardLatest.html,ev);if(!next)throw Error('invalid keyed fixture input');swap('board',ev.hash,next,true);observe();},
      html:function(){return boardInputFragment(boardLatest.html);},
      keep:function(n,opt){return kit.keep(n,opt);},
      flush:function(){wsLayoutFlush();},
      pad:function(){return anchorRailInset($('bcol'))+anchorSized.padTop;},
      ro:function(entries){BoardViewport.recordCardSizes(entries,BoardViewport.generation());},
      observe:observe,
      capture:function(){return boardReadingCapture($('bcol'),$('bcol').scrollTop);},
      suspend:function(){shHidden=true;BoardScroll.suspend();},
      reveal:function(){shHidden=false;window.WsBoardAnchor.reveal();},
      frame:function(topic,key,kind){
        var f=doc.createElement('iframe');f.className='doc-frame'+(kind==='mockup'?' mockup-frame':'');
        f.setAttribute('data-doc',key);f.setAttribute('data-doc-key',key);
        if(kind==='mockup')f.setAttribute('data-mockup-src','about:blank');
        f.style.cssText='height:40px;width:100%;border:0;display:block';
        f.srcdoc='<body style="margin:0"><script>onmessage=e=>{if(e.data.grow)parent.postMessage({wbDoc:"height",docKey:'+JSON.stringify(key)+',height:e.data.grow},"*")};<\\/script>Frame</body>';
        doc.querySelector(topic+' .before').appendChild(f);indexFrames();return f;
      }
    };
  `;
}

const frames = (page, n = 4) => page.evaluate(count => new Promise(resolve => {
  let left=count;
  function tick(){if(--left<=0)resolve();else requestAnimationFrame(tick);}
  requestAnimationFrame(tick);
}), n);

async function open(viewport, count = 30) {
  const browser = await chromium.launch({headless:true});
  const page = await browser.newPage({viewport});
  const errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('console',m=>{if(m.type()==='error' && /ResizeObserver/.test(m.text()))errors.push(m.text());});
  await page.setContent(fixtureHtml(count),{waitUntil:'load'});
  await page.evaluate(()=>{
    const nativeRAF=window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame=callback=>nativeRAF(stamp=>{window.__frameStamp=stamp;callback(stamp);});
    const NativeRO=window.ResizeObserver;
    window.ResizeObserver=class extends NativeRO {
      constructor(callback) {
        super((entries,observer)=>{
          const ref=window.__reading&&document.querySelector(window.__reading);
          const before=ref&&ref.getBoundingClientRect().top,writes=(window.__writes||[]).length;
          callback(entries,observer);
          const after=ref&&ref.getBoundingClientRect().top;
          if(window.__ro)window.__ro.push({before,after,writes:window.__writes.length-writes,t:performance.now(),
            targets:entries.map(e=>e.target.id||e.target.className)});
        });
      }
    };
  });
  await page.addScriptTag({content:bootstrap()});
  await frames(page,8);
  if(errors.length){await browser.close();assert.deepEqual(errors,[],'shipping source bootstrap');}
  return {browser,page,errors};
}

async function landed(page,index=2,late=false) {
  await page.evaluate(i=>{
    WsBoardAnchor.select(document.getElementById('topic-'+i),{smooth:false});
    window.__reading='#read-'+i;
  },index);
  await frames(page,8);
  await page.evaluate(i=>{
    const n=document.getElementById('read-'+i),col=document.getElementById('bcol'),offset=__fixture.pad()+2;
    WsBoardAnchor.land(n,col.scrollTop+n.getBoundingClientRect().top-col.getBoundingClientRect().top-offset,false,offset);
    window.__landedAt=performance.now();
  },index);
  await frames(page,4);
  await page.waitForFunction(()=>!WsBoardScroll.active());
  if(late) {
    // Observe the actual landing-assistance deadline; this is acceptance of
    // post-TTL behavior, not a substitute for an event establishing readiness.
    await page.waitForFunction(()=>performance.now()-window.__landedAt>1550 && !WsBoardAnchor.pinning(),{},{timeout:5000});
    await page.waitForFunction(()=>WsBoardScroll.state()==='READING');
  }
}
async function reading(page,selector) {
  await page.evaluate(selector=>{
    window.__reading=selector;
    const n=document.querySelector(selector),col=document.getElementById('bcol');
    const h=window.__fixture.keep(n,{scroller:col,offset:n.getBoundingClientRect().top-col.getBoundingClientRect().top});
    h.apply();
  },selector);
  await frames(page,4);
}
const position=(page,selector)=>page.locator(selector).evaluate(n=>n.getBoundingClientRect().top);
const top=page=>page.locator('#bcol').evaluate(n=>n.scrollTop);
async function wheel(page,dy) {
  const box=await page.locator('#bcol').boundingBox();
  await page.mouse.move(box.x+box.width/2,box.y+Math.min(600,box.height-30));
  await page.mouse.wheel(0,dy);
}
async function settled(page) {
  await page.waitForFunction(()=>!WsBoardScroll.active() && WsBoardScroll.state()!=='JUMPING');
  await frames(page,8);
}
async function integrity(page) {
  const report=await page.evaluate(()=>{
    const list=WsBoardAnchor.windowInfo().list;
    const keys=list.map(n=>n.getAttribute('data-topic')||n.getAttribute('data-card'));
    const visible=WsBoardAnchor.visibleCards();
    return {keys,invalid:visible.filter(n=>!Number.isFinite(parseFloat((n.parentElement&&n.parentElement.hasAttribute('data-wb-slot-host')?n.parentElement:n).style.top))).map(n=>n.id),
      mounted:list.filter(n=>!n.hasAttribute('data-wb-offwindow')).length};
  });
  assert.equal(new Set(report.keys).size,report.keys.length,'unique accepted cards');
  assert.deepEqual(report.invalid,[],'every visible card has a finite canvas coordinate');
  assert.ok(report.mounted<=14,'bounded hydrated free-canvas window '+JSON.stringify(report));
}
async function mermaid(page) {
  await page.addScriptTag({path:path.join(WSW,'mermaid/mermaid.min.js')});
  await page.addScriptTag({path:path.join(WSW,'mermaid-init.js')});
}
module.exports={open,frames,landed,reading,position,top,wheel,settled,integrity,mermaid};
