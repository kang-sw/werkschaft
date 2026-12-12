'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { parse } = require('./conv-live-harness.cjs');
const asset = n => fs.readFileSync(path.join(__dirname, '../assets/dashboard-' + n + '.js'), 'utf8');
function inspector() {
  const [convo] = parse('<div id="convo"><div data-entry="r0" data-at="2026-12-12T00:00:00Z"></div><div data-entry="r1" data-at="2026-12-12T00:00:02Z"><li class="au-do-child" data-do-id="r1:do-7"><summary class="au-row" data-call="do-7-1"></summary></li></div><div data-entry="mail" data-at="2026-12-12T00:00:03Z"></div><div data-entry="r2" data-at="2026-12-12T00:00:04Z"><li class="au-do-child" data-do-id="r1:do-7"><summary class="au-row" data-call="do-7-2"></summary></li><li class="au-do-child" data-do-id="other"><summary class="au-row" data-call="do-7-3"></summary></li></div></div>');
  const [head] = parse('<div class="au-do-head" data-do-group="r1:do-7"></div>');
  const events = [ ['do-7-1',1], ['do-7-2',3], ['do-7-3',3], ['do-7-1',9] ].map(([id,s],i) => ({id:'e'+i, call_id:id,kind:'tool_call',at:`2026-12-12T00:00:0${s}Z`, title:id}));
  const calls = [], win = {reqToken:0,el:{focus(){}}};
  const sandbox = { q:(sel,box)=>box.querySelectorAll(sel), $:()=>convo, auHydratedSessions:{s:{events}}, auSessionRid:()=> 's', auEnsureWindow:()=>win, auOpenCall:(id)=>calls.push(id),auSyncSelectedMarks(){},auRenderWindowBody(){}};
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
 const noop=()=>{}; const frames=new Set();
 const ctx=new Proxy({createLinearGradient:()=>({addColorStop:noop}),createRadialGradient:()=>({addColorStop:noop})},{get:(o,k)=>o[k]||noop});
 const Ws=vm.runInNewContext(asset('conv-motion')+';WsConvMotion',{ConvoScroll:{following:()=>true,glideToBottom:noop,finishGlide:noop}});
 const engine=Ws.createEngine({canvas:{getContext:()=>ctx,getBoundingClientRect:()=>({left:0,top:0,width:300,height:300})},enabled:true,convoVisible:true,requestAnimationFrame:()=>{frames.add(1);return 1},cancelAnimationFrame:id=>frames.delete(id)});
 function row(html){const [r]=parse(html);r.isRoot=true;r.getBoundingClientRect=()=>({left:10,top:10,width:100,height:20});return r;}
 return {engine,frames,row};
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
