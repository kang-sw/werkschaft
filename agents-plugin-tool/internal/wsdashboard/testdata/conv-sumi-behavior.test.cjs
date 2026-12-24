'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { parse, harness, callLi, liveRegionHtml, completedTurn } = require('./conv-live-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const asset = n => readAssetSource('wsdashboard', 'dashboard-' + n + '.js');
// The engine bridge (WsConvMotionCore) loads before the conv-motion adapter.
const motionCoreBridge = fs.readFileSync(path.join(__dirname, '../assets/generated/conv-motion-classic.mjs'), 'utf8');
function inspector() {
  const [convo] = parse('<div id="convo"><div data-entry="r0" data-at="2026-12-12T00:00:00Z"></div><div data-entry="r1" data-at="2026-12-12T00:00:02Z"><li class="au-do-child" data-do-id="r1:do-7"><summary class="au-row" data-call="do-7-1"></summary></li></div><div data-entry="mail" data-at="2026-12-12T00:00:03Z"></div><div data-entry="r2" data-at="2026-12-12T00:00:04Z"><li class="au-do-child" data-do-id="r1:do-7"><summary class="au-row" data-call="do-7-2"></summary></li><li class="au-do-child" data-do-id="other"><summary class="au-row" data-call="do-7-3"></summary></li></div></div>');
  const [head] = parse('<div class="au-do-head" data-do-group="r1:do-7"></div>');
  const events = [ ['do-7-1',1], ['do-7-2',3], ['do-7-3',3], ['do-7-1',9] ].map(([id,s],i) => ({id:'e'+i, call_id:id,kind:'tool_call',at:`2026-12-12T00:00:0${s}Z`, title:id}));
  const calls = [], win = {reqToken:0,el:{focus(){}}};
  const sandbox = { q:(sel,box)=>box.querySelectorAll(sel), $:()=>convo, auHydratedSessions:{s:{events}}, auSessionRid:()=> 's', auEnsureWindow:()=>win, auOpenCall:(id)=>calls.push(id),auSyncSelectedMarks(){},auRenderWindowBody(){},auCloseConvPop(){}};
  vm.runInNewContext(asset('audit-plan'),sandbox);
  const src=asset('audit');
  vm.runInNewContext(src.slice(src.indexOf('  function auDoGroupSelection('),src.indexOf('  function auOpenEvent(')),sandbox);
  return { sandbox, head, events, calls, win, convo };
}
test('unparented group uses exact DOM ids across continuation entries and bounds history',()=>{
 const h=inspector(); h.sandbox.auOpenDoGroup(h.head);
 assert.deepEqual(Array.from(h.win.linkedEvents,e=>e.id),['e0','e1']);
 assert.deepEqual(Array.from(h.win.groupCalls,c=>c.id),['do-7-1','do-7-2']);
 assert.equal(h.win.tab,'events');
});
test('missing loaded ids remain selectable through the existing per-call loader',()=>{
 const h=inspector(); h.events.splice(1,1); h.sandbox.auOpenDoGroup(h.head);
 assert.equal(h.win.groupCalls[1].events.length,0);
 const src=asset('audit'); const start=src.indexOf('      var groupCall ='); const end=src.indexOf('      var t = e.target;',start);
 let loaded=''; vm.runInNewContext('(function(e){'+src.slice(start,end)+'})', {win:h.win,auLoadCallIntoWindow:(w,id)=>loaded=id})({target:{closest:()=>({getAttribute:()=>h.win.groupCalls[1].id})}});
 assert.equal(loaded,'do-7-2');
});
test('parented head opens the real outer call without group hydration',()=>{
 const h=inspector(); h.head.setAttribute('data-do-parent','provider-id'); h.sandbox.auOpenDoGroup(h.head);
 assert.deepEqual(h.calls,['provider-id']); assert.equal(h.win.groupCalls,undefined);
});
test('Enter and Space activate group heads within the conversation',()=>{
 const src=asset('audit'); const start=src.indexOf('    if (!e.defaultPrevented && !e.ctrlKey'); const end=src.indexOf('    if ((e.key === "Enter"',start);
 for(const key of ['Enter',' ']) {let opened=0,prevented=0;
 const activate=vm.runInNewContext('(function(e){var t=e.target;'+src.slice(start,end)+'})',{auOpenDoGroup:()=>opened++});
 activate({key,target:{matches:()=>true,closest:()=>true},preventDefault:()=>prevented++});
 assert.equal(opened,1);assert.equal(prevented,1); }
});
function motion(){
 const noop=()=>{}; const frames=new Set(); let glides=0, reveals=0;
 const ctx=new Proxy({createLinearGradient:()=>({addColorStop:noop}),createRadialGradient:()=>({addColorStop:noop})},{get:(o,k)=>o[k]||noop});
 const Ws=vm.runInNewContext(motionCoreBridge+'\n'+asset('conv-motion')+';WsConvMotion',{ConvoScroll:{following:()=>true,glideToBottom:()=>glides++,finishGlide:noop}});
 const engine=Ws.createEngine({canvas:{getContext:()=>ctx,getBoundingClientRect:()=>({left:0,top:0,width:300,height:300})},enabled:true,convoVisible:true,requestAnimationFrame:()=>{frames.add(1);return 1},cancelAnimationFrame:id=>frames.delete(id)});
 function row(html){const [r]=parse(html);r.isRoot=true;r.animate=()=>{reveals++;return {cancel:noop}};r.getBoundingClientRect=()=>({left:10,top:10,width:100,height:20});return r;}
 return {engine,frames,row,counts:()=>({glides,reveals})};
}
test('history, reduced motion, keyed updates and live-to-ring call handoff never replay',()=>{
 const h=motion();const row=id=>h.row(`<summary class="au-row" data-call="${id}" data-sumi="tool"></summary>`);
 h.engine.syncEntries([row('history')],false);h.engine.syncEntries([row('history')],true);assert.equal(h.frames.size,0);
 h.engine.setReducedMotion(true);h.engine.syncEntries([row('off')],true);h.engine.setReducedMotion(false);h.engine.syncEntries([row('off')],true);assert.equal(h.frames.size,0);
 h.engine.syncEntries([row('handoff')],true);assert.equal(h.engine.getState().arrivals.length,1);
 h.engine.syncEntries([row('handoff')],true);assert.equal(h.engine.getState().arrivals.length,1);h.engine.destroy();
});
test('stream revisions, including replacement nodes, and final same-hash segment paint once',()=>{
 const h=motion();const live=hash=>h.row(`<div class="msg fromlead" data-live-seg="0" data-live-start="20"><div data-live-h="${hash}"></div></div>`);
 h.engine.syncEntries([live('partial')],true);h.engine.syncEntries([live('final')],true);
 h.engine.syncEntries([h.row('<div class="msg fromlead" data-entry="r20" data-reply-seg="0" data-reply-h="final"></div>')],true);
 assert.equal(h.engine.getState().arrivals.length,1);h.engine.destroy();
});

test('synthetic group head does not repaint when Go replaces its live anchor',()=>{
 const h=motion();
 function group(id) {
   const root=h.row(`<ol><li><div class="au-do-head" data-do-group="${id}" data-sumi="wsdo"></div></li><li class="au-do-child" data-do-id="${id}"><summary class="au-row" data-call="do-8-1" data-sumi="tool"></summary></li></ol>`);
   return root;
 }
 h.engine.syncEntries([group('live:do-8')],true);
 assert.equal(h.engine.getState().arrivals.length,2);
 h.engine.syncEntries([group('r20:do-8')],true);
 assert.equal(h.engine.getState().arrivals.length,2);
 h.engine.destroy();
});

// Exercise the region dispatcher with the real mutable key cache, merge and
// live-call graft, then forward its exact roots to the production motion engine.
for (const mode of ['delta', 'full']) test(`entries region ${mode} forwards fresh rows and suppresses handoff replay`, () => {
 const h = harness({}), m = motion(), observed = [];
 const src = asset('conversation');
 const fn = name => {
   const start = src.indexOf('  function ' + name + '(');
   const end = src.indexOf('\n  }\n', start);
   assert.ok(start >= 0 && end > start, name);
   return src.slice(start, end + 5);
 };
 Object.assign(h.sandbox, {
   keyedSame: (a,b) => a.join() === b.join(),
   keyedRowTake: row => parse(row.html)[0],
   keyedInputNodes: input => h.sandbox.frag('<div class="centries">' + input.order.map(k => input.rows[k].html).join('') + '</div>'),
   sweepOutImgs(){}, mermaid(){}, math(){}, histReset(){},
   convMotionSync(name, rows) {
     assert.equal(name, 'entries'); observed.push(Array.from(rows, n => n.getAttribute('data-entry')));
     m.engine.syncEntries(rows, true);
   },
 });
 vm.runInNewContext(['gapped', 'gappedKey', 'evictEntries', 'entryRowNode', 'mergeEntriesRegion'].map(fn).join('') + ';globalThis.mergeRegion=mergeEntriesRegion;', h.sandbox);
 const user = (key, text) => `<div class="msg user" data-sumi="user" data-entry="${key}">${text}</div>`;
 h.merge(user('r0', 'old'));
 const live = liveRegionHtml('1', [callLi('handoff')]);
 h.swapLive(live);
 const liveCall = h.convlive.querySelector('details.au-call-details');
 m.engine.syncEntries([h.convlive], false);
 const rows = {r0: {html:user('r0', 'changed')}, r1: {html:user('r1', 'new')}, r2: {html:completedTurn('r2', '2', [callLi('handoff')])}};
 const previous = {shell:'old', order:['r0'], rows:{r0:{html:user('r0','old')}}, entrySource:{}};
 const next = {shell:mode === 'delta' ? 'old' : 'new', order:['r0','r1','r2'], rows, delta:mode === 'delta', entrySource:previous.entrySource};
 try {
   h.sandbox.mergeRegion(h.sandbox.region('entries'), next, false, previous);
   assert.deepEqual(observed, [['r1','r2']], 'changed existing key must not be an arrival');
   assert.equal(h.box.children[0].textContent, 'changed', 'existing row really was replaced');
   assert.equal(h.box.querySelector('details.au-call-details'), liveCall, 'handoff graft keeps live call node');
   // getState().arrivals lists arrival kinds: only r1 (user) plays; the r2 tools handoff must not replay.
   assert.deepEqual(Array.from(m.engine.getState().arrivals), ['user'], 'handoff must reach engine without replay');
 } finally { m.engine.destroy(); }
});

for (const clearsFirst of [false, true]) test(`different-hash settlement reveals once (live clears first: ${clearsFirst})`, () => {
 const h=motion();
 const live=h.row('<div class="msg fromlead" data-live-seg="0" data-live-start="30"><div data-live-h="A">A</div></div>');
 h.engine.syncEntries([live],true);
 assert.deepEqual(h.counts(),{glides:1,reveals:1});
 if(clearsFirst){live.isRoot=false;h.engine.syncEntries([h.row('<div></div>')],true);}
 h.engine.syncEntries([h.row('<div class="msg fromlead" data-entry="r30" data-reply-seg="0" data-reply-h="AB">AB</div>')],true);
 assert.deepEqual(h.counts(),{glides:1,reveals:1},'settlement adds no reveal or glide');
 h.engine.syncEntries([live],true); // stale live revision must not re-arm suppression
 h.engine.syncEntries([h.row('<div class="msg fromlead" data-entry="r31" data-reply-seg="0" data-reply-h="AB">AB</div>')],true);
 assert.deepEqual(h.counts(),{glides:2,reveals:2},'next turn standalone reply animates');
 h.engine.destroy();
});
test('split settlement animates the new segment only',()=>{
 const h=motion();
 h.engine.syncEntries([h.row('<div class="msg fromlead" data-live-seg="0" data-live-start="40"><div data-live-h="A">A</div></div>')],true);
 const batch=h.row('<div data-entry="r40"><div class="msg fromlead" data-reply-seg="0" data-reply-h="A1">A1</div><div class="msg fromlead" data-reply-seg="1" data-reply-h="B2">B2</div></div>');
 const reveals=[];
 for(const r of batch.children) r.animate=()=>{reveals.push(r.getAttribute('data-reply-seg'));return {cancel(){}}};
 h.engine.syncEntries([batch],true);
 assert.deepEqual(reveals,['1']);
 assert.deepEqual(h.counts(),{glides:2,reveals:1});
 h.engine.destroy();
});

for(const boot of [false,true]) test(`history seed preserves pending handoff (boot: ${boot})`,()=>{
 const h=motion();
 const live=h.row('<div class="msg fromlead" data-live-seg="0" data-live-start="50"><div data-live-h="A">A</div></div>');
 h.engine.syncEntries([live],!boot);
 const initial=boot?0:1;
 assert.deepEqual(h.counts(),{glides:initial,reveals:initial});
 const oldUser=h.row('<div class="msg user" data-entry="old-user">older turn</div>');
 const oldReply=h.row('<div class="msg fromlead" data-entry="old-reply" data-reply-seg="0" data-reply-h="older">older reply</div>');
 h.engine.syncEntries([oldUser,oldReply,live],false);
 h.engine.syncEntries([h.row('<div class="msg fromlead" data-entry="r50" data-reply-seg="0" data-reply-h="AB">AB</div>')],true);
 assert.deepEqual(h.counts(),{glides:initial,reveals:initial},'history and settlement add no reveal or glide');
 h.engine.syncEntries([h.row('<div class="msg fromlead" data-entry="r51" data-reply-seg="0" data-reply-h="next">next turn</div>')],true);
 assert.deepEqual(h.counts(),{glides:initial+1,reveals:initial+1},'next standalone reply animates');
 h.engine.destroy();
});

test('fragment heads animate independently, survive run growth, and retain live handoff suppression', () => {
 const h=motion();
 function fragment(frag, call) {
   return h.row('<ol><li><div class="au-do-head" data-do-group="shared:do-8" data-do-frag="' + frag + '" data-sumi="wsdo"></div></li><li class="au-do-child" data-do-id="shared:do-8"><summary class="au-row" data-call="' + call + '" data-sumi="tool"></summary></li></ol>');
 }
 h.engine.syncEntries([fragment('001:8','do-8-1')], true);
 const first=h.engine.getState().arrivals.length;
 assert.equal(first,2);
 h.engine.syncEntries([fragment('001:8','do-8-1')], true);
 assert.equal(h.engine.getState().arrivals.length, first, 'growing head does not replay');
 h.engine.syncEntries([fragment('003:8','do-8-2')], true);
 assert.equal(h.engine.getState().arrivals.length, first+2, 'later fragment with same inspector ID is new');
 h.engine.syncEntries([h.row('<summary class="au-row" data-call="do-8-3" data-sumi="tool"></summary>')], false);
 h.engine.syncEntries([fragment('005:8','do-8-3')], true);
 assert.equal(h.engine.getState().arrivals.length, first+2, 'live call and its persisted fragment head do not replay');
 h.engine.destroy();
});
