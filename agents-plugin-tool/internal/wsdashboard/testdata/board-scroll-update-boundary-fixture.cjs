#!/usr/bin/env node
'use strict';
// Chromium fixture for update-boundary acceptance. Services unrelated to board
// geometry are adapters; board/history/frame/layout implementations are shipped sources.

const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');


const DEFAULT_PW = 'C:\\Users\\user\\AppData\\Local\\npm-cache\\_npx\\e41f203b7505f1fb\\node_modules\\playwright';
const pwPath = process.env.WS_PLAYWRIGHT_MODULE || (fs.existsSync(DEFAULT_PW) ? DEFAULT_PW : 'playwright');
const { chromium } = require(pwPath);

const WSD = path.join(__dirname, '../assets');
const WSW = path.join(__dirname, '../../wswhiteboard/assets');
const VIRTUAL_PARTS = [
  'dashboard-board-virtual-state.js',
  'dashboard-board-virtual.js',
  'dashboard-board-virtual-reconcile.js',
];
const TOOLBAR_PARTS = [
  'cards-toolbar.js',
  'cards-toolbar-swap.js',
];
const DASHBOARD_CORE_PARTS = [
  'dashboard.css',
  'dashboard-status.css',
  'dashboard-user-alert.css',
];
const DASHBOARD_JS_HEAD_PARTS = [
  'dashboard.js',
  'dashboard-layout-answers.js',
];
// Split board core and frame fragments (pages.go order); an overlay predating the split has the single file.
const BOARD_CORE_PARTS = {
  'dashboard-board.js': ['dashboard-board-swap.js', 'dashboard-board.js'],
  'dashboard-board-staging.js': ['dashboard-board-staging-keep.js', 'dashboard-board-staging.js'],
  'dashboard-board-stub.js': ['dashboard-board-stub.js', 'dashboard-board-stub-fill.js'],
  'dashboard-board-gesture.js': ['dashboard-board-gesture.js', 'dashboard-board-gesture-frame.js'],
  'dashboard-frames.js': ['dashboard-frames.js', 'dashboard-frames-nav.js', 'dashboard-frames-remount.js'],
};
const DASHBOARD_BOARD_PARTS = [
  'dashboard-board.css',
  'dashboard-board-controls.css',
];
const read = (dir, name) => {
  // Optional baseline overlay is test-only; ordinary suites always use WSD.
  const overlayDir = dir === WSD && process.env.WS_BOARD_NAV_ASSETS;
  if (dir === WSD && name === 'dashboard.css') {
    if (overlayDir) {
      if (DASHBOARD_CORE_PARTS.every(p => fs.existsSync(path.join(overlayDir, p)))) {
        return DASHBOARD_CORE_PARTS.map(p => fs.readFileSync(path.join(overlayDir, p), 'utf8')).join('');
      }
      const single = path.join(overlayDir, name);
      if (fs.existsSync(single)) return fs.readFileSync(single, 'utf8');
    }
    return DASHBOARD_CORE_PARTS.map(p => fs.readFileSync(path.join(WSD, p), 'utf8')).join('');
  }
  if (dir === WSD && name === 'dashboard.js') {
    if (overlayDir) {
      if (DASHBOARD_JS_HEAD_PARTS.every(p => fs.existsSync(path.join(overlayDir, p)))) {
        return DASHBOARD_JS_HEAD_PARTS.map(p => fs.readFileSync(path.join(overlayDir, p), 'utf8')).join('');
      }
      const single = path.join(overlayDir, name);
      if (fs.existsSync(single)) return fs.readFileSync(single, 'utf8');
    }
    return DASHBOARD_JS_HEAD_PARTS.map(p => fs.readFileSync(path.join(WSD, p), 'utf8')).join('');
  }
  if (dir === WSD && name === 'dashboard-board.css') {
    if (overlayDir) {
      if (DASHBOARD_BOARD_PARTS.every(p => fs.existsSync(path.join(overlayDir, p)))) {
        return DASHBOARD_BOARD_PARTS.map(p => fs.readFileSync(path.join(overlayDir, p), 'utf8')).join('');
      }
      const single = path.join(overlayDir, name);
      if (fs.existsSync(single)) return fs.readFileSync(single, 'utf8');
    }
    return readAssetSource('wsdashboard', name);
  }
  if (dir === WSD && BOARD_CORE_PARTS[name]) {
    const parts = BOARD_CORE_PARTS[name];
    if (overlayDir) {
      if (parts.every(p => fs.existsSync(path.join(overlayDir, p)))) {
        return parts.map(p => fs.readFileSync(path.join(overlayDir, p), 'utf8')).join('');
      }
      const single = path.join(overlayDir, name);
      if (fs.existsSync(single)) return fs.readFileSync(single, 'utf8');
    }
    return readAssetSource('wsdashboard', name);
  }
  if (dir === WSD && name === 'dashboard-board-virtual.js') {
    if (overlayDir) {
      if (VIRTUAL_PARTS.every(p => fs.existsSync(path.join(overlayDir, p)))) {
        return VIRTUAL_PARTS.map(p => fs.readFileSync(path.join(overlayDir, p), 'utf8')).join('');
      }
      const single = path.join(overlayDir, name);
      if (fs.existsSync(single)) return fs.readFileSync(single, 'utf8');
    }
    return readAssetSource('wsdashboard', name);
  }
  if (dir === WSD && name === 'cards-toolbar.js') {
    if (overlayDir) {
      if (TOOLBAR_PARTS.every(p => fs.existsSync(path.join(overlayDir, p)))) {
        return TOOLBAR_PARTS.map(p => fs.readFileSync(path.join(overlayDir, p), 'utf8')).join('');
      }
      const single = path.join(overlayDir, name);
      if (fs.existsSync(single)) return fs.readFileSync(single, 'utf8');
    }
    return readAssetSource('wsdashboard', name);
  }
  if (dir === WSW && (name === 'stream-navigation.js' || name === 'stream-view.js' || name === 'pill.js')) {
    return readAssetSource('wswhiteboard', name);
  }
  const overlay = overlayDir && path.join(overlayDir, name);
  return fs.readFileSync(overlay && fs.existsSync(overlay) ? overlay : path.join(dir, name), 'utf8');
};
function shipped(dir, file, name) {
  const source = read(dir, file), start = source.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  const end = source.indexOf('\n  }', start);
  return source.slice(start, end + 4);
}

// A log row of topic i: entry e<i*100+r>, as the server renders a timeline row.
const logRow = (i, r) => `<div class="timeline-row" data-row="${i}-${r}" data-from="${r}" data-to="${r}"><div class="wb-entry" id="e${i * 100 + r}" data-entry="e${i * 100 + r}" style="height:48px">Log ${i}.${r}</div></div>`;
const span = (a, b, f) => Array.from({ length: b - a + 1 }, (_, k) => f(a + k)).join('');
// A history whose rows [from, to] are live; earlier rows wait in the gap's template.
function historyHtml(i, from = 5, to = 9) {
  const gap = from > 1 ? `<div class="history-gap" data-count="${from - 1}" data-from="1" data-to="${from - 1}"><span class="gap-label">${from - 1}</span><span class="gap-sep"></span><span class="gap-range">1&#8211;${from - 1}</span><button data-load="up" hidden>Up</button><button data-load="down">Down</button><template data-history-gap>${span(1, from - 1, r => logRow(i, r))}</template></div>` : '';
  return `<div class="wb-history" data-history="topic-${i}"><div class="history-live">${gap}${span(from, to, r => logRow(i, r))}</div></div>`;
}
function topicHtml(i, opts = {}) {
  if ((opts.stubs || []).includes(i) && !opts.full) return `<section class="topic" id="topic-${i}" data-topic="topic-${i}" data-th="r${i}" data-wb-stub data-wb-virtual><div class="tophead"><div class="tbar"><span class="tname">Topic ${i}</span></div></div></section>`;
  const history = (opts.history || []).includes(i) ? historyHtml(i, opts.from, opts.to) : '';
  return `<section class="topic" id="topic-${i}" data-topic="topic-${i}" data-th="${opts.th || 'r' + i}">
      <div class="tophead"><div class="tbar"><span class="tname">Topic ${i}</span></div></div>
      <div class="tbody"><div class="before"><div class="spacer" style="height:100px"></div></div><div id="read-${i}" data-entry="e${i}" class="reading-line">Reading ${i}</div>${history}<div id="after-${i}" class="after" style="height:300px"></div></div></section>`;
}

function fixtureHtml(count, opts = {}) {
  const css = ['page.css', 'page-items.css', 'page-panels.css', 'page-stream.css', 'page-sticky.css']
    .map(f => (f === 'page-items.css' || f === 'page-stream.css') ? readAssetSource('wswhiteboard', f) : read(WSW, f)).concat(['dashboard.css', 'dashboard-layout.css', 'dashboard-board.css'].map(f => f === 'dashboard-layout.css' ? readAssetSource('wsdashboard', f) : read(WSD, f))).join('\n');
  const topics = Array.from({ length: count }, (_, i) => topicHtml(i, opts)).join('\n');
  return `<!doctype html><html data-mode="live" data-theme="light"><head><meta charset="utf-8"><style>
${css}
html, body { height: 100%; margin: 0; overflow: hidden; background: var(--wb-bg); color: var(--wb-fg); }
.dwrap { height: 100vh; display: flex; flex-direction: column; }
.dbody { flex: 1 1 0; min-height: 0; display: flex; }
.dgrid { width: 100%; }
#bcol { height: 100%; min-height: 0; overflow-y: auto; padding: 2px 12px 0 12px; }
/* A tall tail fills the initial 1000px window without separating the
   preceding entries that must be read together during a log update. */
.history-live > .timeline-row:last-child { min-height: 850px; }
section.topic { background: var(--wb-card); border-radius: var(--wb-radius); margin-bottom: 16px; }
</style></head><body class="dash live"><div class="dwrap"><div class="dbody"><main id="grid" class="dgrid live" data-tab="board"><header class="chead">Conversation</header><div class="convo">Conversation pane</div><footer class="composer">Composer</footer>
<div id="bcol" class="bcol"><div id="r-board" class="r-board" data-region="board">${topics}</div></div></main></div></div></body></html>`;
}

// History tests need the complete stream closure: a fold queues a rolling
// read and write on the same host that admitted the owner's rows.
function historySource(on) {
  if (on) return `
    window.wbForm = function () {
      if (!BoardScroll.owns($('bcol'))) throw Error('history before owner');
      if (window.wbHistory) return window.wbHistory.init(doc);
      ${readAssetSource('wswhiteboard', 'stream.js')}
    };`;
  return `
    var foldEpoch = 0, gaps = function () { return []; }, arm = function () {};
    var histories = function () { return q('.wb-history'); };
    var syncGapAttrs = function () {}, panelState = null, initialOps = null;
    var rollingHosts = new Map();
    var resume = function () {}, fillLater = function () {};
    function trackRolling() {} function restoreUnfolded() {} function rollingSweep() {}
    function pagePaused() { return false; }
    function queueRolling() {} function releasePending() {}
    var topicVisible = function () { return true; };
    ${shipped(WSW, 'stream-navigation.js', 'init')}
    window.wbForm = function () { init(doc); };`;
}

function bootstrap(opts = {}) {
  const anchorJs = ['dashboard-board-virtual.js', 'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js', 'dashboard-board-reveal.js']
    .map(f => read(WSD, f)).join('');
  return `(function () {
    var doc = document;
    ${opts.deadman ? `
    var nativeTimeout=window.setTimeout.bind(window);
    window.setTimeout=function(fn,ms){
      if(ms===2000){window.__fireDeadman=function(){fn();window.__deadmanFired=true;};return nativeTimeout(function(){},60000);}
      return nativeTimeout(fn,ms);
    };
    ` : ''}
    function $(id) { return doc.getElementById(id); }
    function q(s, box) { return Array.prototype.slice.call((box || doc).querySelectorAll(s)); }
    function region(name) { return doc.querySelector('[data-region="' + name + '"]'); }
    function topicKey(n) { return n && n.getAttribute ? n.getAttribute("data-topic") : null; }
    function reducedMotion() { return false; }
    var boardPending = {}, boardSnap = null, boardJsonActive = false;
    function boardFlushViewed() {}
    function wsT(k) { return k; }
    var resets = []; function onSessionReset(f) { resets.push(f); }
    var root=doc.documentElement, framed=false, rid='browser-session', shHidden=false;
    ${anchorJs}

    ${read(WSD, '../../wswhiteboard/assets/layout-phase.js')}
    ${read(WSW, 'stream-view.js')}
    var board = region('board');
    var kit = viewKit(window);
    var bandBoard = function () {};
    ${historySource(opts.history)}
    var keeps = 0, keep = kit.keep;
    kit.keep = function (n, opt) {
      if (!BoardScroll.owns($('bcol')) || kit.owner($('bcol')) !== BoardScroll) throw Error('history before owner');
      keeps++;
      return keep(n, Object.assign({}, opt, {scroller: $('bcol')}));
    };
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
    ${read(WSD,'dashboard-stream-input.js')}
    bootSession();
    ${shipped(WSD, 'cards-toolbar.js', 'captureFreeOffset')}
    ${shipped(WSD, 'cards-toolbar.js', 'suspendFreeNode')}
    ${shipped(WSD, 'cards-toolbar.js', 'restoreFreeNode')}
    ${shipped(WSD, 'cards-sheet.js', 'shrinkNode')}
    ${shipped(WSD, 'cards-sheet.js', 'sizeSheetFrames')}
    ${shipped(WSD, 'cards-sheet.js', 'shrink')}
    var sheetBtn = function () { return null; }, syncHoldAll = function () {};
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

    ${boundarySource(opts)}
  })();`;
}


// Application adapters supply unrelated services; update/morph/history/height/layout
// code below is loaded verbatim from the shipping classic-script fragments.
function boundarySource(opts = {}) {
  return `
    ${shipped(WSD,'dashboard.js','boardCanonicalItem')}
    ${shipped(WSD,'dashboard.js','boardChoiceResets')}
    ${shipped(WSD,'dashboard.js','boardRead')}
    function sessionRaf(fn){return requestAnimationFrame(fn);}
    function frag(html) { var t=doc.createElement('template');t.innerHTML=html;return t.content; }
    function editing(){return false;}
    function inBoard(n){return !!(n&&n.closest&&n.closest('section.topic,.bcard'));}
    function readAnswers(){return {};} function writeAnswers(){} function boardChoiceResetNotice(){} function queueDraft(){}
    function sweepOutImgs(){} function syncSpinnerPhases(){} function syncChips(){}
    function restoreScroll(){} function scrollState(){return [];}
    function postTheme(){} function forgetOpen(){}
    function convoFrame(){return false;} function convoFrameSwap(){} function convoFrameHeights(){}
    function routerFrame(){return false;} function routerFrameHeights(){}
    function convoFramesSync(){} function docHidden(){return false;}
    var deferred=null,boardOverviewHeld=null,boardDragHeld=null,ctext=null,mpend=null;
    var TAB={},TL_REGIONS={},mountList=[],mountTask=false;
    window.WsCards={
      toolbar:function(){return $("btoolbar");},
      docked:function(){return [];}, isDocked:function(n){return !!n.closest('.bgal');},
      weave:function(want){return {board:want,pins:[]};},
      settle:function(el,plan){
        Array.from(el.childNodes).forEach(function(n){if(plan.board.indexOf(n)<0)n.remove();});
        plan.board.forEach(function(n,i){if(el.childNodes[i]!==n)el.insertBefore(n,el.childNodes[i]||null);});
      }
    };
    ${read(WSD,'dashboard-board-staging.js')}
    ${read(WSD,'dashboard-board-sheetkeep.js')}
    ${read(WSD,'dashboard-board-stub.js')}
    function onSessionBoot(fn){window.addEventListener("load",fn);}
    ${read(WSD,'dashboard-frame-cap.js')}
    ${read(WSD,'dashboard-frames.js')}
    boardBoxes=function(){return [region('board')];};
    kit.keep=keep;
    // Keep board snapshot replay separate from the server-window morph.
    var stream=window.wbHistory;
    window.wbHistory=Object.assign({},stream||kit,{
      capture:function(){return {};}, prepare:function(){}, restore:function(){},
      init:stream ? stream.init : function(){window.wbForm();}, refreshImages:function(){}
    });
    ${opts.navigation ? `
    ${shipped(WSW,'stream-navigation.js','resolveTarget')}
    ${shipped(WSW,'stream-navigation.js','navigate')}
    window.wbHistory.navigate=navigate;
    // Extract the shipped handler, keeping its target map and apply adapter.
    // This exercises .oq-seg -> navigate -> kit.jump -> WsBoardAnchor.land.
    var d=doc, st={}, target={top:{},bot:{}}, pills={};
    ${shipped(WSW,'pill.js','click')}
    window.__pill=function(n){
      target.bot.item=n;
      var b=doc.createElement('button');b.className='oq-seg';b.setAttribute('data-k','item');
      b.style.cssText='position:fixed;right:0;top:0;z-index:9999';b.textContent='Unresolved';
      b.onclick=click('bot');doc.body.appendChild(b);return b;
    };
    window.addEventListener('message',function(e){
      if(e.data&&e.data.fixtureReady){var f=docFrame(e.source);if(f)f.dataset.ready='1';}
    });
    ` : ''}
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
      strand:function(i){
        var sec=$('topic-'+i), k=topicKey(sec), release=virtualHoldTarget(k);
        virtualHoldHeight(sec);
        sec.querySelector('.tbody').remove();
        sec.setAttribute('data-wb-virtual','1');
        virtualHydrate(sec,{fromReconcile:true});
        return release;
      },
      ${opts.navigation ? `
      landing:function(){return typeof boardLandingState==='function'?boardLandingState():null;},
      destination:function(){return typeof BoardViewport.destination==='function'?BoardViewport.destination():null;},
      remount:function(id){var n=$(id),p=n.tagName==='IFRAME'?unmountFrame(n):n;frameCapRelease(p);p.removeAttribute('data-ready');return mountFrame(p);},
      unmount:function(id){return unmountFrame($(id));},
      // Replay a stale negative IO report before reclamation, as on first landing.
      reclaimFrames:function(){frameCap.forEach(function(r){r.visible=false;});frameCapReclaim();return frameCap.size;},
      capSize:function(){return frameCap.size;},
      reclaimRecords:function(){
        // Seed a single LRU batch, oldest landing records first. This board
        // has no drafts, asks or outstanding loads to exempt other cold bodies.
        var input=boardLatest.html,landing=boardLandingState().keys.map(function(k){return k.slice(2);});
        var rest=input.order.filter(function(k){return !landing.includes(k);});
        var idle=rest.filter(function(k){return $(k).hasAttribute('data-wb-virtual')&&!virtualIsNearNode($(k));});
        virtualStore.clear();
        landing.concat(rest).forEach(function(k){
          var n=$(k),body=input.topics[k];
          n.removeAttribute('data-wb-stub');virtualEvictedMeta.delete(k);
          virtualStore.set(k,virtualScalarMeta(k,[body],{},n));
          boardBodyCache.set(k,{html:body.outerHTML,isFullSection:true});
        });
        // Replay a stale cold classification during this synchronous reclaim.
        // Otherwise mounted proximity alone would save every landing record.
        var before=virtualStore.size;
        landing.forEach(function(k){$(k).setAttribute('data-wb-virtual','1');$(k).setAttribute('data-state-filtered','');});
        try {virtualReclaim();} finally {
          landing.forEach(function(k){$(k).removeAttribute('data-wb-virtual');$(k).removeAttribute('data-state-filtered');});
        }
        return {before:before,idle:idle,
          retained:Array.from(virtualStore.keys()).filter(function(k){return boardBodyCache.has(k);}),
          evicted:idle.filter(function(k){return !virtualStore.has(k)&&!boardBodyCache.has(k)&&$(k).hasAttribute('data-wb-stub');})};
      },
      replace:function(i,height,stub){
        var old=$('topic-'+i),n=old.cloneNode(true),tok=BoardViewport.beginUpdate('fixture-replace');
        try {
          n.querySelector('.spacer').style.height=height+'px';
          n.querySelector('.reading-line').style.height=(height/2)+'px';
          if(stub){
            var body=n.querySelector('.tbody');n.removeChild(body);
            virtualStore.set('topic-'+i,{children:[body],history:null,scrollTop:0});
            n.setAttribute('data-wb-virtual','1');
          }
          old.replaceWith(n);anchorSettle(null);
          if(stub)virtualHydrate(n);
        } finally {BoardViewport.commitUpdate(tok);}
        return old.isConnected;
      },
      pill:function(id){return window.__pill($(id));},
      ` : ''}

      saveReading:function(){boardReadingSave();return boardReadingStore(null);},
      readingSaved:function(){return boardReadingStore(null);},
      restoreReading:function(){return boardReadingRestore();},
      historySnapshot:function(n){return stream.capture(n)[0];},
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
      line:function(){var col=$('bcol'),b=anchorBand(col,col.getBoundingClientRect());return b.top+Math.max(0,b.bot-b.top)/2;},
      // Lands n centered on the line, as an item navigation does.
      toLine:function(n){
        var col=$('bcol'),r=n.getBoundingClientRect(),c=col.getBoundingClientRect();
        return window.WsBoardAnchor.land(n,col.scrollTop+r.top+r.height/2-this.line(),false,r.top-c.top);
      },
      ro:function(entries){BoardViewport.recordCardSizes(entries,BoardViewport.generation());},
      observe:observe,
      capture:function(){return boardReadingCapture($('bcol'));},
      suspend:function(){shHidden=true;BoardScroll.suspend();},
      reveal:function(){shHidden=false;window.WsBoardAnchor.reveal();},
      frame:function(topic,key,kind){
        ${opts.navigation ? `
        var p=doc.createElement('div');p.className='doc-frame';
        p.setAttribute('data-doc',key);p.setAttribute('data-doc-key',key);
        p.setAttribute('data-sandbox','allow-scripts');
        p.style.cssText='height:40px;width:100%;border:0;display:block';
        p.setAttribute('data-srcdoc','<body style="margin:0"><script>onmessage=e=>{if(e.data.grow)parent.postMessage({wbDoc:"height",docKey:'+JSON.stringify(key)+',height:e.data.grow},"*");if(e.data.wheel)parent.postMessage({wbDoc:"wheel",docKey:'+JSON.stringify(key)+',dy:30,dx:0,mode:0},"*")};parent.postMessage({fixtureReady:true},"*");<\/script>Frame</body>');
        doc.querySelector(topic+' .before').appendChild(p);return mountFrame(p);
        ` : ''}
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

async function open(viewport, count = 30, opts = {}) {
  const browser = await chromium.launch({headless:true});
  const page = await browser.newPage({viewport});
  const errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('console',m=>{if(m.type()==='error' && /ResizeObserver/.test(m.text()))errors.push(m.text());});
  if(opts.url){await page.route('http://anchor.test/**',route=>route.fulfill({body:'<!doctype html>'}));await page.goto(opts.url);}
  await page.setContent(fixtureHtml(count, opts),{waitUntil:'load'});
  if(opts.savedReading) await page.evaluate(anchor=>{
    const key='ws.dashboard.board-card.'+location.pathname+location.search;
    sessionStorage.setItem('ws.dashboard.board-anchor.v1',JSON.stringify([{page:key,anchor}]));
    sessionStorage.setItem(key,anchor.key);
  },opts.savedReading);
  // Eviction can create stubs in every board. Serve their bodies immediately,
  // except explicit stub tests, which release their response via __stubOpen().
  await page.evaluate(({bodies, gated})=>{
    const gate=gated ? new Promise(r=>{window.__stubOpen=r;}) : Promise.resolve();
    window.__stubFetches=0;
    window.fetch=url=>{
      window.__stubFetches++;
      const names=new URLSearchParams(String(url).split('?')[1]||'').getAll('name');
      return gate.then(()=>({ok:true,json:()=>({topics:names.filter(n=>bodies[n]).map(n=>({name:n,hash:'r'+n.slice(6),html:bodies[n]}))})}));
    };
  },{gated:!!opts.stubs,bodies:Object.fromEntries(Array.from({length:count},(_,i)=>i).map(i=>['topic-'+i,topicHtml(i,{...opts,full:true}).replace('height:100px','height:'+(opts.stubGrowth||100)+'px')]))});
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
  await page.addScriptTag({content:bootstrap(opts)});
  await frames(page,8);
  if(errors.length){await browser.close();assert.deepEqual(errors,[],'shipping source bootstrap');}
  const reload=async()=>{
    await page.reload();
    await page.setContent(fixtureHtml(count,opts),{waitUntil:'load'});
    await page.addScriptTag({content:bootstrap(opts)});
    await frames(page,12);
  };
  return {browser,page,errors,reload};
}

async function landed(page,index=2,late=false) {
  await page.evaluate(i=>{
    WsBoardAnchor.select(document.getElementById('topic-'+i),{smooth:false});
    window.__reading='#read-'+i;
  },index);
  await frames(page,8);
  await page.evaluate(i=>{__fixture.toLine(document.getElementById('read-'+i));window.__landedAt=performance.now();},index);
  await frames(page,4);
  await page.waitForFunction(()=>!WsBoardScroll.active());
  if(late) {
    // Long after the landing: the held anchor alone still carries the reading.
    await page.waitForFunction(()=>performance.now()-window.__landedAt>1550,{},{timeout:5000});
    await page.waitForFunction(()=>WsBoardScroll.state()==='READING');
  }
}
// The reader looks at selector: it lands on the band's 50% line, so it (or the
// innermost element of it there) is what the center anchor holds.
async function reading(page,selector) {
  await page.evaluate(selector=>{
    window.__reading=selector;__fixture.toLine(document.querySelector(selector));
    // This helper establishes user reading after navigation. Keep toLine's
    // sticky destination intact for navigation tests that call it directly.
    document.getElementById('bcol').dispatchEvent(new WheelEvent('wheel',{deltaY:1,bubbles:true}));
    WsBoardViewport.flush();
  },selector);
  await frames(page,4);
  assert.ok(await page.evaluate(selector=>{const c=__fixture.capture();return !!c&&document.querySelector(selector).contains(c.chain[0].node);},selector),selector+' is on the center line');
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
    return {keys,invalid:visible.filter(n=>!Number.isFinite(parseFloat(n.style.top))).map(n=>n.id),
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
module.exports={open,frames,landed,reading,position,top,wheel,settled,integrity,mermaid,topicHtml,historyHtml,logRow};
