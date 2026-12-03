'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const read = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');

function harness({standalone = false, frames = false} = {}) {
  const messages = [], events = [], toasts = [], reset = [], boots = [], timers = new Map();
  const listeners = {doc: {}, window: {}};
  let nextTimer = 0;
  const box = {contains: n => n.scope === 'entries'};
  const liveBox = {contains: n => n.scope === 'live'};
  const parent = {postMessage: (message, origin) => messages.push({message, origin})};
  const doc = {addEventListener(type, fn) { (listeners.doc[type] ||= []).push(fn); }};
  const context = {
    doc, navigator: {userActivation: {isActive: true}}, location: {origin: 'https://host.test', hash: ''},
    entriesBox: () => box, region: name => name === 'convlive' ? liveBox : null,
    rid: 'session-one', TextEncoder, console,
    setTimeout(fn, ms) { assert.equal(ms, 150); timers.set(++nextTimer, fn); return nextTimer; },
    clearTimeout(id) { timers.delete(id); }, onSessionReset: fn => reset.push(fn), onSessionBoot: fn => boots.push(fn),
    toast: text => toasts.push(text), wsT: key => key,
    CustomEvent: class {
      constructor(type, opts) { this.type = type; Object.assign(this, opts); this.defaultPrevented = false; }
      preventDefault() { if (this.cancelable) this.defaultPrevented = true; }
    },
    parent, getSelection: () => ({isCollapsed: true}),
    addEventListener(type, fn) { (listeners.window[type] ||= []).push(fn); },
    dispatchEvent(ev) { events.push(ev); (listeners.window[ev.type] || []).forEach(fn => fn(ev)); return !ev.defaultPrevented; },
  };
  context.window = context;
  if (standalone) context.parent = context;
  vm.createContext(context);
  vm.runInContext(read('dashboard-conv-actions.js'), context);

  const attrs = {'data-ws-act': 'document.focus', 'data-ws-act-params': '{"target":"chapter"}'};
  const btn = {
    scope: 'entries', textContent: '\u2060Fallback',
    getAttribute: key => attrs[key] ?? null,
    querySelector: () => ({textContent: '\u2060  Focus chapter '}),
    closest: selector => selector === 'button.wsact[data-ws-act]' ? btn : null,
  };
  const click = (overrides = {}) => {
    const ev = {target: btn, button: 0, isTrusted: true, preventDefault() { this.defaultPrevented = true; }, ...overrides};
    (listeners.doc.click || []).forEach(fn => fn(ev));
    return ev;
  };
  const message = ev => (listeners.window.message || []).forEach(fn => fn(ev));
  const ack = (handled, overrides = {}) => message({
    source: context.parent, origin: context.location.origin,
    data: {wsHostAction: 'ack', requestId: messages.at(-1)?.message.requestId, handled}, ...overrides,
  });
  const expire = () => { const pending = [...timers.values()]; timers.clear(); pending.forEach(fn => fn()); };
  const plain = x => JSON.parse(JSON.stringify(x));

  const frameAttrs = {'data-doc': 'entry:e1', 'data-doc-key': 'entry:e1'};
  const frame = {isConnected: true, scope: 'entries', contentWindow: {}, getAttribute: key => frameAttrs[key]};
  if (frames) {
    // Load the actual frame resolver and both complete relay modules.
    Object.assign(context, {
      postDoc() { throw Error('action relay must not post back to the document frame'); },
      inBoard: f => f.scope === 'board',
      q: selector => selector === 'iframe.doc-frame' ? [frame] : [],
    });
    vm.runInContext(read('dashboard-conversation-frames.js') + '\n' + read('dashboard-frames.js'), context);
  }
  const relay = (overrides = {}, envelope = {}) => {
    // Structured cloning creates recipient-realm plain objects in a browser.
    const data = vm.runInContext('JSON.parse(' + JSON.stringify(JSON.stringify({
      wbDoc: 'act', docKey: 'entry:e1', action: 'document.focus', params: {target: 'chapter'}, label: ' Focus chapter ', ...overrides,
    })) + ')', context);
    message({source: frame.contentWindow, data, ...envelope});
  };
  return {context, messages, events, toasts, timers, reset, btn, attrs, click, ack, expire, plain, relay, frame, frameAttrs};
}

test('direct clicks require trusted unmodified primary activation, collapsed selection and conversation scope', () => {
  for (const guard of [
    h => h.click({isTrusted: false}), h => h.click({isTrusted: undefined}), h => h.click({button: 1}),
    ...['metaKey','ctrlKey','shiftKey','altKey'].map(key => h => h.click({[key]: true})),
    h => { h.context.getSelection = () => ({isCollapsed: false}); h.click(); },
    h => { h.context.navigator.userActivation.isActive = false; h.click(); },
    h => { h.context.navigator.userActivation.isActive = 1; h.click(); },
    h => { h.btn.scope = 'board'; h.click(); },
  ]) {
    const h = harness(); guard(h);
    assert.equal(h.events.length, 0); assert.equal(h.messages.length, 0); assert.equal(h.toasts.length, 0);
  }
  for (const scope of ['entries','live']) {
    const h = harness(); h.btn.scope = scope;
    // Direct clicks remain usable when this optional browser API is absent.
    delete h.context.navigator.userActivation; h.context.getSelection = () => null; h.click();
    assert.equal(h.events[0].type, 'ws:act'); assert.equal(h.events[0].cancelable, true);
    assert.deepEqual(h.plain(h.events[0].detail), {action:'document.focus',params:{target:'chapter'},label:'Focus chapter',rid:'session-one'});
  }
});

test('direct params default safely, labels lose joiners, invalid action IDs never dispatch', () => {
  for (const raw of ['{', 'null', '[]', '"string"', '17', undefined]) {
    const h = harness(); h.attrs['data-ws-act-params'] = raw; h.btn.querySelector = () => null; h.click();
    assert.deepEqual(h.plain(h.events[0].detail.params), {});
    assert.equal(h.events[0].detail.label, 'Fallback');
  }
  for (const action of ['', 'Bad.name', 'a'.repeat(65), 'x y', null]) {
    const h = harness(); h.attrs['data-ws-act'] = action; h.click(); assert.equal(h.events.length, 0);
  }
});

test('canceling the local action event suppresses parent invocation and all fallback work', () => {
  const h = harness();
  h.context.addEventListener('ws:act', ev => ev.preventDefault()); h.click(); h.expire();
  assert.equal(h.messages.length, 0); assert.equal(h.toasts.length, 0); assert.equal(h.timers.size, 0);
});

test('parent receives pinned invocation; handled acknowledgement consumes its timer once', () => {
  const h = harness(); h.click();
  assert.deepEqual(h.plain(h.messages[0]), {
    message: {wsHostAction:'invoke',requestId:'wsact-1',action:'document.focus',params:{target:'chapter'},label:'Focus chapter',rid:'session-one'},
    origin: 'https://host.test',
  });
  assert.equal(h.timers.size, 1); h.ack(true); h.ack(false); h.expire();
  assert.equal(h.timers.size, 0); assert.equal(h.toasts.length, 0);
  h.context.rid = 'session-two'; h.click();
  assert.equal(h.messages[1].message.requestId, 'wsact-2'); assert.equal(h.messages[1].message.rid, 'session-two');
});

test('declined acknowledgement and standalone pages show the localized fallback immediately', () => {
  const h = harness(); h.click(); h.ack(false);
  assert.equal(h.timers.size, 0); assert.deepEqual(h.toasts, ['js.conv.act.no_host']);
  h.expire(); assert.equal(h.toasts.length, 1);
  const s = harness({standalone: true}); s.click();
  assert.equal(s.messages.length, 0); assert.equal(s.timers.size, 0); assert.deepEqual(s.toasts, ['js.conv.act.no_host']);
});

test('wrong origin, source, request ID and malformed acknowledgements cannot consume pending fallback', () => {
  for (const overrides of [
    {origin: 'https://other.test'}, {source: {}},
    {data: {wsHostAction:'ack', requestId:'unknown', handled:true}},
    {data: {wsHostAction:'ack', requestId:'wsact-1', handled:'true'}},
  ]) {
    const h = harness(); h.click(); h.ack(true, overrides);
    assert.equal(h.timers.size, 1); assert.equal(h.toasts.length, 0);
    h.expire(); assert.deepEqual(h.toasts, ['js.conv.act.no_host']);
  }
});

test('session reset clears all pending ack timers and ignores stale acknowledgements', () => {
  const h = harness(); h.click(); h.click(); assert.equal(h.timers.size, 2);
  h.reset.forEach(fn => fn()); assert.equal(h.timers.size, 0);
  h.ack(false); h.expire(); assert.equal(h.toasts.length, 0);
  h.click(); assert.equal(h.messages.at(-1).message.requestId, 'wsact-3');
});

test('frame relay resolves a connected conversation source and document key before dispatch', () => {
  const h = harness({frames:true}); h.relay();
  assert.deepEqual(h.plain(h.events[0].detail), {action:'document.focus',params:{target:'chapter'},label:'Focus chapter',rid:'session-one'});
  assert.equal(h.messages.length, 1);
  for (const block of [
    h => { h.frame.scope = 'board'; h.relay(); },
    h => { h.frame.scope = 'elsewhere'; h.relay(); },
    h => { h.frame.isConnected = false; h.relay(); },
    h => h.relay({}, {source: {}}),
    h => h.relay({docKey:'wrong'}),
    h => { h.frameAttrs['data-doc'] = 'wrong'; h.relay(); },
  ]) {
    const h = harness({frames:true}); block(h);
    assert.equal(h.events.length, 0); assert.equal(h.messages.length, 0);
  }
});

test('both frame gates require strictly active userActivation; absent API fails closed', () => {
  for (const activation of [undefined, {}, {isActive:false}, {isActive:1}, {isActive:'true'}, {isActive:true}]) {
    const h = harness({frames:true}); h.context.navigator.userActivation = activation;
    assert.equal(h.context.convoFrameAllowed({wbDoc:'act'}), activation?.isActive === true);
    h.relay(); assert.equal(h.events.length, activation?.isActive === true ? 1 : 0);
  }
});

test('frame relay rejects malformed action, params and label payloads before dispatch', () => {
  for (const payload of [
    {action:'Bad.action'}, {action:''}, {action:'a'.repeat(65)}, {action:3},
    {params:null}, {params:[]}, {params:'{}'}, {params:{a:3}}, {params:{a:{}}},
    {params:Object.fromEntries(Array.from({length:9}, (_,i) => ['p'+i,'x']))},
    {params:{a:'x'.repeat(257)}}, {params:{a:'😀'.repeat(257)}},
    {params:{a:'é'.repeat(256),b:'é'.repeat(256)}},
    {label:undefined}, {label:10}, {label:'x'.repeat(121)}, {label:'😀'.repeat(121)},
  ]) {
    const h = harness({frames:true}); h.relay(payload);
    assert.equal(h.events.length, 0, JSON.stringify(payload));
  }
  const h = harness({frames:true}); h.relay({params:{a:'😀'.repeat(120)}, label:'😀'.repeat(120)});
  assert.equal(h.events.length, 1, 'limits count Unicode code points, bytes count UTF-8');
});

test('doc-frame relays only trusted unmodified action clicks and preserves its document identity', () => {
  const source = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/doc-frame.js'), 'utf8');
  const start = source.indexOf('  d.addEventListener("click", function (ev) {');
  assert.notEqual(start,-1);
  const handler = source.slice(start,source.indexOf('\n  });',start)+6);
  const post = source.match(/  function post\(m\) \{[^\n]+\}/)[0];
  assert.match(source, /closest\("\.wsv-canvas-shell, \.wsv-zoom-overlay, \.wbref, \.wsact"\)/);
  for (const variant of [
    'pointer', 'keyboard', 'no-activation-api', 'selected', 'inactive', 'truthy-activation',
    'untrusted', 'middle', 'metaKey', 'ctrlKey', 'shiftKey', 'altKey', 'bad-params', 'label-fallback',
  ]) {
    let click;
    const sent = [];
    const attrs = {'data-ws-act':'document.focus','data-ws-act-params':'{"target":"chapter"}'};
    const btn = {
      textContent:'\u2060Focus chapter', getAttribute:key=>attrs[key],
      querySelector:()=>({textContent:'\u2060Focus chapter'}),
      closest:selector=>selector==='button.wsact[data-ws-act]' ? btn : null,
    };
    const context = {
      d:{addEventListener(type,fn){assert.equal(type,'click');click=fn;}},
      docKey:'entry:e1', window:{
        getSelection:()=>({isCollapsed:variant!=='selected'}),
        parent:{postMessage:(m,origin)=>sent.push({m,origin})},
      },
      navigator:{userActivation:{isActive:true}},
    };
    const ev = {isTrusted:true,button:0,target:btn,detail:variant==='keyboard'?0:1,preventDefault(){}};
    if (variant==='inactive') context.navigator.userActivation.isActive=false;
    if (variant==='truthy-activation') context.navigator.userActivation.isActive=1;
    if (variant==='no-activation-api') delete context.navigator.userActivation;
    if (variant==='untrusted') ev.isTrusted=false;
    if (variant==='middle') ev.button=1;
    if (variant.endsWith('Key')) ev[variant]=true;
    if (variant==='bad-params') attrs['data-ws-act-params']='[]';
    if (variant==='label-fallback') btn.querySelector=()=>null;
    vm.runInNewContext(post+'\n'+handler,context); click(ev);
    const accepted=['pointer','keyboard','no-activation-api','bad-params','label-fallback'].includes(variant);
    assert.equal(sent.length,accepted?1:0,variant);
    if (accepted) assert.deepEqual(JSON.parse(JSON.stringify(sent[0].m)), {
      wbDoc:'act',action:'document.focus',params:variant==='bad-params'?{}:{target:'chapter'},label:'Focus chapter',docKey:'entry:e1',
    });
  }
});
