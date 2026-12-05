const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const read = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
const bridge = read('dashboard-shell-bridge.js');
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
    vm.runInNewContext(block(source, marker, end), {document:doc, d:doc,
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
    convoFrame:()=>false, docFrame:()=>f, shHidden:false, companionShortcut:()=>calls++ });
  const src = read('dashboard-frames.js');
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
test('shell Ctrl+1 works in editors; capture Ctrl+Space emits only cancelable hook', () => {
  const handlers = [], emitted = [], posted = [];
  let calls = 0;
  const doc = {addEventListener:(kind, fn, capture)=>handlers.push({fn,capture}), dispatchEvent:e=>emitted.push(e)};
  const ctx = {doc, shell:true, framed:false, shHidden:false, shSettingsEntry:null,
    CustomEvent:class {constructor(type, options) {this.type=type; Object.assign(this, options);}},
    window:{WsCompanionMessenger:{isMounted:()=>true,keyboardToggle:()=>calls++}},
    shPost:(kind,m)=>posted.push(m.key), shSearch:()=>assert.fail('search must not open'),
    tkSearch:()=>assert.fail('search must not open')};
  vm.runInNewContext(block(bridge, '  function companionShortcut()', '  if (shell && window.WsShell)'), ctx);
  const fire = e => {handlers.filter(h=>h.capture).forEach(h=>h.fn(e)); handlers.filter(h=>!h.capture).forEach(h=>h.fn(e));};
  const editor = {closest:s=>s.includes('input') ? {} : null};
  const one = event({key:'1',code:'Digit1',ctrlKey:true,shiftKey:false,target:editor});
  fire(one); assert.equal(calls,1); assert.ok(one.defaultPrevented);
  const space = event({ctrlKey:true,shiftKey:false,target:editor});
  fire(space); assert.ok(space.defaultPrevented); assert.equal(emitted.length,1);
  assert.equal(emitted[0].type,'ws-ctrl-space'); assert.equal(emitted[0].cancelable,true);
  for (const attrs of [{key:'1',code:'Digit1'}, {key:' ',code:'Space'}]) {
    const term=event({...attrs,ctrlKey:true,shiftKey:false,target:{closest:()=>({})}});
    fire(term); assert.ok(!term.defaultPrevented);
  }
  assert.equal(calls,1); assert.equal(emitted.length,1);
  ctx.shell=false; ctx.framed=true;
  fire(event({ctrlKey:true,shiftKey:false})); assert.deepEqual(posted,['ctrl-space']);
});
test('doc Ctrl+Space relays hook while terminals retain native keys', () => {
  const source = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/doc-frame.js'),'utf8');
  const start = source.indexOf('  // Ctrl+K and Cmd+K');
  const end = source.indexOf('  d.addEventListener("keydown", function (e) {',source.indexOf('  d.addEventListener("keydown", function (e) {',start)+1);
  let handler; const posts=[];
  vm.runInNewContext(source.slice(start,end),{d:{addEventListener:(_,fn)=>handler=fn},post:m=>posts.push(m.wbDoc)});
  const e=event({ctrlKey:true,shiftKey:false}); handler(e); assert.ok(e.defaultPrevented); assert.deepEqual(posts,['ctrl-space']);
  const term=event({ctrlKey:true,shiftKey:false,target:{closest:()=>({})}});handler(term);assert.ok(!term.defaultPrevented);
});
