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
test('messenger toggles and respects pin; focus works for legacy and Brain', () => {
  const S = { mounted:true, popup:{}, openState:false, inputEl:{focus:()=>focus++} };
  let focus = 0, brain = 0;
  const ctx = vm.createContext({ S, postToBrainFrame:()=>brain++,
    open:()=>{S.openState=true; return true;}, close:()=>{S.openState=false; return true;} });
  vm.runInContext(block(read('dashboard-companion-messenger-control.js'), '    function focusComposer()', '    function open('), ctx);
  ctx.keyboardToggle(); assert.ok(S.openState);
  ctx.keyboardToggle(); assert.ok(!S.openState);
  S.openState = true; S.pinned = true; ctx.keyboardToggle();
  assert.ok(S.openState); assert.equal(focus, 1);
  S.brainMode = true; ctx.keyboardToggle(); assert.equal(brain, 1);
  S.mounted = false; ctx.keyboardToggle(); assert.equal(brain, 1);
});
test('focus message is admitted by shell schema', () => {
  const ctx = vm.createContext({window:{}});
  vm.runInContext(read('shell.js'), ctx);
  assert.ok(ctx.window.WsShell.message({wsShell:'companion-focus'}));
});
test('settings and doc-frame shortcut listeners guard typing and composition', () => {
  const docSource = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/doc-frame.js'), 'utf8');
  for (const source of [
    block(read('dashboard-settings.js'), '  document.addEventListener("keydown", function (e)', '  document.addEventListener("keydown", function (e) {
    if (e.defaultPrevented || e.isComposing || e.keyCode === 229 || !e.ctrlKey'),
    block(docSource, '  d.addEventListener("keydown", function (e) {\n    if (e.defaultPrevented || e.isComposing || e.keyCode === 229 || e.ctrlKey', '  // Like the session document')
  ]) {
    let handler, posts = 0;
    const doc = {addEventListener:(_, fn)=>handler=fn};
    const ctx = vm.createContext({document:doc, d:doc, root:{hasAttribute:()=>false},
      send:()=>posts++, post:()=>posts++});
    vm.runInContext(source, ctx);
    assert.equal(typeof handler, 'function');
    handler(event()); assert.equal(posts, 1);
    for (const attrs of [{isComposing:true}, {keyCode:229}, {defaultPrevented:true},
      {ctrlKey:true}, {altKey:true}, {metaKey:true}, {target:{closest:()=>({})}}]) {
      handler(event(attrs)); assert.equal(posts, 1);
    }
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
  const ctx = vm.createContext({m:{wsShell:'companion-focus'}, shHidden:false, compact:true, ctext:{focus:()=>focus++}});
  vm.runInContext(src, ctx); assert.equal(focus, 1);
  ctx.shHidden = true; vm.runInContext(src, ctx); assert.equal(focus, 1);
  ctx.shHidden = false; ctx.compact = false; vm.runInContext(src, ctx); assert.equal(focus, 1);
});
