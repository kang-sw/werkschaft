// Runs with the production functions and fake WebSocket supplied by Go.
var assert = require('node:assert/strict');
var parses = [];
var mini = require('./testdata/rail-test-dom.cjs').makeMiniDOM(html => parses.push(html));
Object.assign(doc, mini.doc);
var TREE_SLOT = /<!--ws-tree-row-(\d+)-->/g, ENTRY_SLOT = /<!--ws-entry-row-(\d+)-->/g, PANEL_SLOT = /<!--ws-panel-row-(\d+)-->/g;
var mode='session', rid='r1', worktree='', modeHash='', liveMode=false, sseOn=true;
var treeRendered=null, entryRendered=null, panelRendered=null, boardRendered=null, boardSeen={}, hiddenRegions={};
var boardPending={}, boardOffered=null, boardRelease=false, boardReturnTimer=0, deferred=null, railGate=null, WsRail=null;
var live=false, TL_REGIONS={}, TAB={}, ctext=null, mpend=null, convoSwapping=0;
var frames=[];
var resets=[];
function onSessionReset(fn) { resets.push(fn); }
function sessionRaf(fn) { frames.push(fn); }
function frame() { var f=frames; frames=[]; f.forEach(fn=>fn()); }
function q(sel, root) { return root ? Array.from(root.querySelectorAll(sel)) : []; }
function frag(html) { var n=doc.createElement('div'); n.innerHTML=html; var f=doc.createDocumentFragment(); Array.from(n.childNodes).forEach(c=>f.appendChild(c)); return f; }
var regions={};
function region(name) { return regions[name]; }
function held() { return ''; }
function trackerLost() {} function trackerNudge() {} function syncBadge() {} function modeChanged() {} function banner() {}
function tlHold() {} function tlCount() {} function tlShown() {} var tlHeld={};
function scrollState() { return []; } function restoreScroll() {} function pinned() { return false; }
function restoreOpen() {} function fmtTimes() {} function sweepOutImgs() {} function syncSpinnerPhases() {}
function panelReaderState() { return {}; } function restorePanelReader() {} function wpSync() {}
function drawerWait() {} function agSwapped() {} function outboxSync() {}
var ConvoScroll={captureAnchor:()=>({}),restoreAnchor(){}};
function entriesBox() { return null; } function histReset() {} function firstEntryEl() { return null; }
function emitAuditEvent() {} function mermaid() {} function math() {}
// Conversation residency/restore helpers live outside the sliced stream client.
function hydrateRestoreBundles() {} function convoResidencyClear() {} function evictEntries() { return false; } function syncPairedToolRows() {} function queueConvoResidency() {}
function convoEntrySpacer(node) { return !!(node.hasAttribute && node.hasAttribute("data-convo-spacer")); }
var convoEntryHTML = null;
function boardSwapIsolated(hash, input, still, explicit, { batch, forced }) {
  var apply = prepareSwap("board", hash, input, still, forced);
  if (apply) batch.push(function () { try { apply(); } finally { apply.dispose(); } });
}
function boardRead(fn) { return fn(); } function readAnswers() {} function frameHeights() {} function captureBoardHistory() {}
function anchorCards() {} function boardKeep() { return null; } function boardStageInput(i) { return i; }
function morphBoard(el, input) { el.replaceChildren(...boardNodes(input)); return Array.from(el.children); }
function bandBoard() {} function watchBoard() {} function setFrameHeights() {} function mountFrames() {} function writeAnswers() {}
function indexFrames() {} function bindCapsuleNotes() {} function syncChips() {} function applySent() {} function anchorSettle() {}
function boardRecordPending() {} function boardPendingBadge() {} function boardHoldIndicators() {} function boardReturnApply() {} function boardApplied() {}

function runRegion(name) {
  var full, row, event, key;
  if (name==='tree') { row=v=>'<div class="agent"><details data-key="agent-a">'+v+'</details></div>'; full=v=>'<main>'+row(v)+'</main>'; event='tree-rows'; key='agent-a'; }
  if (name==='entries') { row=v=>'<article data-entry="e1">'+v+'</article>'; full=v=>'<header class="thead">entries</header><div class="centries">'+row(v)+'</div>'; event='entry-rows'; key='e1'; }
  if (name==='panels') { row=v=>'<details class="panel" id="p-a">'+v+'</details>'; full=row; event='panel-rows'; key='p-a'; }
  if (name==='board') { row=v=>'<section class="topic" data-topic="a" data-th="'+v+'">'+v+'</section>'; full=row; event='board-topics'; key='a'; }
  var el=regions[name]=doc.createElement('div'); el.setAttribute('data-h','old');
  connect(); var socket=sockets[0];
  var serializations=0, serialize=name==='tree'?treeInputHTML:name==='entries'?entryInputHTML:name==='panels'?panelInputHTML:null;
  treeInputHTML=entryInputHTML=panelInputHTML=()=>{serializations++;throw Error('apply serialized input');};
  socket.msg('region',{name,hash:'one',html:full('one')});
  socket.msg('region',{name,hash:'two',html:full('two')});
  socket.msg('region',{name,hash:'three',html:full('three')});
  assert.equal(parses.length,0,'onRegion retains raw payloads');
  assert.equal(pendingRegions.get(name).html,full('three'));
  frame();
  assert.deepEqual(parses,[full('three')],'one actual full-region parser write');
  assert.equal(serializations,0);
  assert.equal(el.innerHTML,full('three'));
  var installed=streamInputGet(name);
  if (serialize) { assert.equal(installed.shellNode.node,null); assert.equal(installed.rows[key].node,null); }
  // A later full followed by a delta must resolve that full exactly once.
  parses=[];
  socket.msg('region',{name,hash:'base',html:full('base')});
  socket.msg(event,name==='board'?{hash:'patched',order:[key],topics:[{key,hash:'patched',html:row('patched')}]}:{hash:'patched',order:[key],rows:[{key,hash:'patched',html:row('patched')}]});
  var patched=streamInputGet(name);
  var canonical=serialize?serialize(patched):full('patched');
  assert.equal(pendingRegions.get(name).html,patched,'pending apply and delta share the resolved input');
  assert.deepEqual(parses,[full('base'),row('patched')],'one full and one delta-row parser write');
  frame();
  assert.equal(socket.closed,false,'delta does not reconnect');
  assert.equal(el.innerHTML,canonical);
  assert.equal(parses.length,2,'apply consumes cached parsed nodes');
  assert.equal(serializations,0);
  // Force a whole install after nodes were consumed and live DOM was mutated.
  if (serialize) {
    assert.equal(patched.shellNode.node,null); assert.equal(patched.rows[key].node,null);
    el.firstElementChild.setAttribute('data-reader-mutated','yes');
    treeRendered=entryRendered=panelRendered=null;
    swap(name,'remount',patched);
    assert.equal(el.innerHTML,canonical,'consumed rows rebuild from canonical strings');
    assert.equal(patched.shellNode.node,null); assert.equal(patched.rows[key].node,null);
  }
  // An equal-hash full establishes its canonical baseline without remounting.
  var kept=el.firstElementChild;
  el.setAttribute('data-h','same');
  socket.msg('region',{name,hash:'same',html:full('patched')});
  frame();
  assert.equal(el.firstElementChild,kept);
  assert.equal(streamBaselines[name].hash,'same');
  assert.equal(serializations,0);
  resets.forEach(fn=>fn());
  assert.deepEqual(Object.keys(streamBaselines),[],'session reset forgets transport baselines');
  assert.deepEqual(bad,[]);
}

function runHiddenRegion(name, reconnect) {
  var html=name==='tree'?'<main><div class="agent"><details data-key="agent-a">hidden</details></div></main>':'<section class="topic" data-topic="a" data-th="hidden">hidden</section>';
  var selector=name==='tree'?'.agent':'section.topic';
  var el=regions[name]=doc.createElement('div'); el.setAttribute('data-h','old');
  TL_REGIONS[name]=true;
  connect(); doc.hidden=true;
  sockets[0].msg('region',{name,hash:'hidden',html});
  assert.deepEqual(parses,[html]);
  var input=streamInputGet(name), scratch=tlHeld[name].root.querySelector(selector);
  var canonicalNode=name==='tree'?input.rows['agent-a'].node:input.topics.a;
  assert.notEqual(scratch,canonicalNode,'notification scratch is a clone');
  scratch.setAttribute('data-notification-only','yes');
  assert.equal(canonicalNode.hasAttribute('data-notification-only'),false);
  assert.equal(el.children.length,0,'hidden page holds its DOM');
  if (reconnect) connect();
  doc.hidden=false; showRegions(); frame();
  assert.deepEqual(parses,[html],'hidden observer and apply share exactly one full parse');
  assert.equal(el.innerHTML,html);
  assert.notEqual(el.querySelector(selector),scratch);
  assert.equal(streamInputGet(name),reconnect && name==='tree'?null:input);
  if (name==='tree') { assert.equal(el.querySelector(selector),canonicalNode); assert.equal(input.rows['agent-a'].node,null); }
  assert.deepEqual(bad,[]);
}
