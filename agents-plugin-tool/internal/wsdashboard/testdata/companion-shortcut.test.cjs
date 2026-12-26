const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const read = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
const bridge = readAssetSource('wsdashboard', 'dashboard-shell-bridge.js');
function block(src, start, end) { return src.slice(src.indexOf(start), src.indexOf(end, src.indexOf(start))); }
function event(extra = {}) {
  return { code: 'Space', key: ' ', shiftKey: true, target: { closest: () => null },
    preventDefault() { this.defaultPrevented = true; }, ...extra };
}
test('shell/session shortcut guards, forwarding, hidden frames and disabled host', () => {
  let handler, calls = 0, posts = 0;
  const ctx = vm.createContext({
    doc: { addEventListener: (kind, fn) => { handler = fn; } },
    shell: true, framed: false, shHidden: false, shSettingsEntry: null,
    window: { WsCompanionMessenger: { isMounted: () => true, keyboardToggle: () => calls++ } },
    shPost: () => posts++
  });
  vm.runInContext(block(bridge, '  function companionShortcut()', '  if (shell && window.WsShell)'), ctx);
  const good = event(); handler(good); assert.equal(calls, 1); assert.ok(good.defaultPrevented);
  for (const attrs of [{ctrlKey:true}, {altKey:true}, {metaKey:true}, {shiftKey:false},
    {isComposing:true}, {keyCode:229}, {defaultPrevented:true},
    {target:{isContentEditable:true}}, {target:{closest:()=>({})}}]) {
    handler(event(attrs)); assert.equal(calls, 1);
  }
  ctx.shell = false; ctx.framed = true;
  handler(event()); assert.equal(posts, 1);
  ctx.shHidden = true; const hidden = event(); handler(hidden);
  assert.equal(posts, 1); assert.equal(hidden.defaultPrevented, undefined);
  ctx.shell = true; ctx.window.WsCompanionMessenger.isMounted = () => false;
  handler(event()); assert.equal(calls, 1);
});
test('messenger toggles and respects pin; focus routes to Brain', () => {
  const S = { mounted:true, popup:{}, openState:false, brainMode:true };
  let brain = 0;
  const ctx = vm.createContext({ S, postToBrainFrame:()=>brain++,
    open:()=>{S.openState=true; return true;}, close:()=>{S.openState=false; return true;} });
  vm.runInContext(block(read('dashboard-companion-messenger-control.js'), '    function focusComposer()', '    function open('), ctx);
  ctx.keyboardToggle(); assert.ok(S.openState);
  ctx.keyboardToggle(); assert.ok(!S.openState);
  S.openState = true; S.pinned = true; ctx.keyboardToggle();
  assert.ok(S.openState); assert.equal(brain, 1);
  ctx.keyboardToggle(); assert.equal(brain, 2);
  S.mounted = false; ctx.keyboardToggle(); assert.equal(brain, 2);
});
test('focus message is admitted by shell schema', () => {
  const ctx = vm.createContext({window:{}});
  vm.runInContext(read('shell.js'), ctx);
  assert.ok(ctx.window.WsShell.message({wsShell:'companion-focus'}));
});
test('settings and doc-frame companion shortcuts preserve editable and terminal guards', () => {
  const docSource = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/doc-frame.js'), 'utf8');
  for (const [source, marker, end] of [
    [read('dashboard-settings.js'), '  document.addEventListener("keydown", function (e)', '  if (modal) document.addEventListener'],
    [docSource, '  d.addEventListener("keydown", function (e) {\n\n    if (!e.defaultPrevented', '  // Like the session document']
  ]) {
    const handlers = [], posts = [];
    const doc = {addEventListener:(_, fn)=>handlers.push(fn)};
    vm.runInNewContext(block(source, marker, end), {document:doc, d:doc, window:{},
      root:{hasAttribute:()=>false}, send:(kind,m)=>{ if (m) posts.push(m.key); else assert.equal(kind, "press"); }, post:m=>posts.push(m.wbDoc)});
    const fire = e => handlers.forEach(fn=>fn(e));
    fire(event()); assert.deepEqual(posts, ['companion']);
    const input = {closest:s=>s.includes('input') ? {} : null};
    fire(event({target:input})); assert.equal(posts.length, 1);
    fire(event({key:'1', code:'Digit1', ctrlKey:true, shiftKey:false, target:input}));
    assert.deepEqual(posts, ['companion','companion']);
    fire(event({key:'1', code:'Digit1', ctrlKey:true, shiftKey:false, target:{closest:()=>({})}}));
    assert.equal(posts.length, 2);
  }
});
test('doc relay admits visible current frames and rejects hidden/pending frames', () => {
  let listener, calls = 0;
  const f = {getAttribute:()=> 'key', getClientRects:()=>[{}]};
  const ctx = vm.createContext({ window:{addEventListener:(_,fn)=>listener=fn},
    convoFrame:()=>false, routerFrame:()=>false, docFrame:()=>f, shHidden:false, companionShortcut:()=>calls++ });
  const src = readAssetSource('wsdashboard', 'dashboard-frames.js');
  vm.runInContext(block(src, '  window.addEventListener("message", function (e) {\n    var f = docFrame(e.source)', '  // A swap re-creates a changed topic'), ctx);
  const msg = {data:{docKey:'key', wbDoc:'companion'}};
  listener(msg); assert.equal(calls, 1);
  ctx.shHidden = true; listener(msg); assert.equal(calls, 1);
  ctx.shHidden = false; f.wbNext = true; listener(msg); assert.equal(calls, 1);
  f.wbNext = false; f.getClientRects = ()=>[]; listener(msg); assert.equal(calls, 1);
});
test('compact Brain shortcut receiver validates origin/source and ignores closed frame', () => {
  const src = read('dashboard-companion-messenger-control.js');
  const listener = src.match(/global\.addEventListener\?\.\("message", event => \{[\s\S]*?\n      \}, sig\);/)[0];
  let handler, calls = 0;
  const frame = {};
  const S = {brainFrame:{contentWindow:frame}, openState:true};
  vm.runInNewContext(listener, {
    global:{addEventListener:(_,fn)=>handler=fn}, S, sig:{},
    currentOrigin:()=> 'http://localhost', docRef:()=>null, CustomEvent:class {},
    keyboardToggle:()=>calls++, settingsShortcut:()=>false
  });
  const msg = {origin:'http://localhost', source:frame, data:{wsShell:'key', key:'companion'}};
  handler(msg); assert.equal(calls, 1);
  handler({...msg, source:{}}); handler({...msg, origin:'http://elsewhere'});
  S.openState = false; handler(msg); assert.equal(calls, 1);
});
test('compact focus receiver only focuses the visible compact composer', () => {
  let focus = 0;
  const branch = block(bridge, '      } else if (m.wsShell === "companion-focus") {', '      } else if (m.wsShell === "search") {');
  const src = branch.replace('      } else if', 'if') + '\n}';
  const hostGuard = block(bridge, '  function shCompactHostClosed()', '  // Locale changes');
  const ctx = vm.createContext({m:{wsShell:'companion-focus'}, shHidden:false, compact:true, window:{parent:{WsCompanionMessenger:{isOpen:()=>true}}}, ctext:{focus:()=>focus++}});
  vm.runInContext(hostGuard, ctx);
  vm.runInContext(src, ctx); assert.equal(focus, 1);
  ctx.window.parent.WsCompanionMessenger.isOpen = () => false;
  vm.runInContext(src, ctx); assert.equal(focus, 1);
  ctx.window.parent.WsCompanionMessenger.isOpen = () => true;
  ctx.shHidden = true; vm.runInContext(src, ctx); assert.equal(focus, 1);
  ctx.shHidden = false; ctx.compact = false; vm.runInContext(src, ctx); assert.equal(focus, 1);
});
test('shell Ctrl+1 stays independent while command chords toggle one owner', () => {
  const handlers = [], posted = [];
  let calls = 0, toggles = 0;
  const doc = {activeElement:null, addEventListener:(kind, fn, capture)=>handlers.push({fn,capture}), removeEventListener(){}};
  const ctx = vm.createContext({doc, shell:true, framed:false, shHidden:false, shSettingsEntry:null,
    shOn:null, shCompactHostClosed:()=>false,
    window:{WsCompanionMessenger:{isMounted:()=>true,keyboardToggle:()=>calls++}},
    shPost:(kind,m)=>posted.push(m), shSend(){}});
  const owner = require('./command-shortcut-fixture.cjs').install(ctx);
  vm.runInContext(block(bridge, '  function companionShortcut()', '  if (shell && window.WsShell)'), ctx);
  owner.registerHandler({open(){},toggle(){toggles++;},close(){},isOpen:()=>false});
  const fire = e => {handlers.filter(h=>h.capture).forEach(h=>{if(!e.stopped)h.fn(e);}); handlers.filter(h=>!h.capture).forEach(h=>{if(!e.stopped)h.fn(e);});};
  const key = attrs => event({shiftKey:false,stopImmediatePropagation(){this.stopped=true;},...attrs});
  const editor = {closest:s=>s.includes('input') ? {} : null};
  const one = key({key:'1',code:'Digit1',ctrlKey:true,target:editor});
  fire(one); assert.equal(calls,1); assert.ok(one.defaultPrevented);
  for (const attrs of [{ctrlKey:true}, {ctrlKey:true,key:'k',code:'KeyK'}, {metaKey:true,key:'k',code:'KeyK'}]) {
    fire(key({...attrs,target:editor}));
  }
  assert.equal(toggles,3);
  for(const selector of ['.xterm','.tm-host']) {
    fire(key({ctrlKey:true,target:{closest:s=>s.includes(selector)?{}:null}}));
  }
  assert.equal(toggles,3); assert.equal(calls,1);
  ctx.shell=false; ctx.framed=true;
  fire(key({ctrlKey:true})); assert.equal(posted[0].key,'command-modal'); assert.equal(posted[0].mode,'toggle');
});
test('doc command transport reuses matcher while terminals keep native keys', () => {
  const source = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/doc-frame.js'),'utf8');
  const start = source.indexOf('  // Sandboxed document frames');
  const end = source.indexOf('  d.addEventListener("keydown", function (e) {',start);
  let handler; const posts=[];
  const doc={documentElement:{hasAttribute:()=>false},activeElement:null,addEventListener:(_,fn)=>handler=fn,removeEventListener(){}};
  const ctx=vm.createContext({window:{},d:doc,root:{hasAttribute:()=>false},post:m=>posts.push(m)});
  require('./command-shortcut-fixture.cjs').install(ctx);
  vm.runInContext(source.slice(start,end),ctx);
  const e=event({ctrlKey:true,shiftKey:false,stopImmediatePropagation(){}});
  handler(e); assert.ok(e.defaultPrevented); assert.equal(posts[0].wbDoc,'command-modal');
  const term=event({ctrlKey:true,shiftKey:false,target:{closest:()=>({})}});
  handler(term); assert.ok(!term.defaultPrevented);
});

test('nested doc Escape relays only after inner handlers leave it unhandled', () => {
  const source = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/doc-frame.js'), 'utf8');
  const relay = block(source, '  // Relay only an unhandled Escape', '})();');
  let handler, posts = 0, paused = false;
  const ctx = vm.createContext({
    focusedDiagram: false,
    d: {documentElement: {hasAttribute: () => paused}},
    window: {
      addEventListener: (type, fn, capture) => { assert.equal(type, 'keydown'); assert.notEqual(capture, true); handler = fn; },
      WsCommandShortcut: {hasTerminalFocus: e => !!e.target?.terminal}
    },
    post: m => { assert.equal(m.wbDoc, 'escape'); posts++; }
  });
  vm.runInContext(relay, ctx);
  handler(event({key:'Escape'})); assert.equal(posts, 1);
  for (const attrs of [{key:'k'}, {key:'Escape', defaultPrevented:true},
    {key:'Escape', isComposing:true}, {key:'Escape', keyCode:229},
    {key:'Escape', target:{terminal:true}}]) handler(event(attrs));
  ctx.focusedDiagram = true; handler(event({key:'Escape'}));
  ctx.focusedDiagram = false; paused = true; handler(event({key:'Escape'}));
  assert.equal(posts, 1, 'handled, focused, paused, IME and terminal Escapes stay inside the frame');
});

test('nested mini Escape transport requires current visible frame identity and user activation', () => {
  let handler, calls = 0;
  const child = {};
  const frame = {getAttribute: () => 'key', getClientRects: () => [{}]};
  const ctx = vm.createContext({
    window: {addEventListener: (_, fn) => handler = fn, WsMiniFrameEmitter: {escape: () => calls++}},
    navigator: {userActivation: {isActive:true}},
    docFrame: source => source === child ? frame : null, convoFrame: () => true, routerFrame: () => false, shHidden:false
  });
  const convo = read('dashboard-conversation-frames.js');
  vm.runInContext(block(convo, '  function convoFrameAllowed(m)', '  function convoBandDrop'), ctx);
  const receiver = readAssetSource('wsdashboard', 'dashboard-frames.js');
  vm.runInContext(block(receiver, '  window.addEventListener("message", function (e) {\n    var f = docFrame(e.source)', '  // A swap re-creates a changed topic'), ctx);
  const msg = {source:child, data:{docKey:'key', wbDoc:'escape'}};
  assert.equal(ctx.convoFrameAllowed(msg.data), true);
  handler(msg); assert.equal(calls, 1);
  ctx.navigator.userActivation.isActive = false;
  assert.equal(ctx.convoFrameAllowed(msg.data), false);
  handler(msg); ctx.navigator.userActivation.isActive = true;
  handler({...msg, source:{}}); handler({...msg, data:{...msg.data, docKey:'stale'}});
  ctx.shHidden = true; handler(msg); ctx.shHidden = false;
  frame.wbNext = true; handler(msg); frame.wbNext = false;
  frame.hidden = true; handler(msg); frame.hidden = false;
  frame.getClientRects = () => []; handler(msg);
  assert.equal(calls, 1, 'hidden, pending, stale, foreign and unactivated relays are rejected');
});

test('doc Escape restores the holding maximized panel before the mini chat relay', () => {
  let handler, restored = false, escapes = 0;
  const restores = [];
  const child = {};
  const frame = {getAttribute: () => 'key', getClientRects: () => [{}]};
  const ctx = vm.createContext({
    window: {addEventListener: (_, fn) => handler = fn, WsMiniFrameEmitter: {escape: () => escapes++},
      WsCards: {restoreMaxedFrame: f => { restores.push(f); return restored; }}},
    navigator: {userActivation: {}},
    docFrame: source => source === child ? frame : null, convoFrame: () => false, routerFrame: () => false, shHidden:false
  });
  const receiver = readAssetSource('wsdashboard', 'dashboard-frames.js');
  vm.runInContext(block(receiver, '  window.addEventListener("message", function (e) {\n    var f = docFrame(e.source)', '  // A swap re-creates a changed topic'), ctx);
  const msg = {source:child, data:{docKey:'key', wbDoc:'escape'}};
  const fire = (hasBeenActive, isActive, result, m = msg) => {
    ctx.navigator.userActivation = {hasBeenActive, isActive};
    restored = result; restores.length = 0; escapes = 0;
    handler(m);
    return [restores.length, escapes];
  };
  assert.deepEqual(fire(true, false, true), [1, 0]);
  assert.equal(restores[0], frame);
  assert.deepEqual(fire(true, true, true), [1, 0]);
  assert.deepEqual(fire(false, false, true), [0, 0], 'untouched page');
  assert.deepEqual(fire(true, true, false), [1, 1]);
  assert.deepEqual(fire(true, false, false), [1, 0]);
  const rejected = () => assert.deepEqual(fire(true, true, true), [0, 0]);
  ctx.shHidden = true; rejected(); ctx.shHidden = false;
  frame.wbNext = true; rejected(); frame.wbNext = false;
  frame.hidden = true; rejected(); frame.hidden = false;
  frame.getClientRects = () => []; rejected(); frame.getClientRects = () => [{}];
  assert.deepEqual(fire(true, true, true, {...msg, source:{}}), [0, 0]);
  assert.deepEqual(fire(true, true, true, {...msg, data:{...msg.data, docKey:'stale'}}), [0, 0]);
});
test('sheet restores only the maximized node that holds the frame', () => {
  const frame = {}, calls = [];
  const holder = {el:{contains: f => f === frame}};
  const ctx = vm.createContext({maxed:holder, maximize: c => calls.push(c)});
  vm.runInContext(block(read('cards-sheet.js'), '  function restoreMaxedFrame(f)', '  doc.addEventListener("keydown"'), ctx);
  assert.equal(ctx.restoreMaxedFrame(null), false);
  assert.equal(ctx.restoreMaxedFrame({}), false);
  ctx.maxed = null; assert.equal(ctx.restoreMaxedFrame(frame), false);
  assert.deepEqual(calls, []);
  ctx.maxed = holder; assert.equal(ctx.restoreMaxedFrame(frame), true);
  assert.deepEqual(calls, [null]);
});
