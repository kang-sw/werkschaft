// Offline VM contract only: no server, browser, executable probe or child process.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const tick = () => new Promise(setImmediate);
// at is the address frame f shows or is loading: the shell loads a page in
// the frame with contentWindow.location.replace (no joint history entry).
const at = f => (f.pending || f.contentWindow.location.href).replace(/^https?:\/\/[^/]+/, '');
const { readAssetSource } = require('./asset-source.cjs');

function fixture(cacheLimit = 0, deepHash = '', opts = {}) {
  const go = fs.readFileSync(path.join(__dirname, '../shell_frame_test.go'), 'utf8');
  const harness = go.match(/const shellGlueHarness = `([\s\S]*?)\n`/)[1];
  const js = readAssetSource('wsdashboard', 'dashboard.js');
  new vm.Script(js); // Also parse the complete shipped fragment concatenation.
  const glue = readAssetSource('wsdashboard', 'dashboard-shell-companion.js') + js.match(/\n  var shFrames = \[\][\s\S]*?\n  \/\/ shFrameInit wires/)[0];
  const init = js.match(/\n  function shShellInit\(\) \{[\s\S]*?\n  \}\n/)[0];
  let clock = 0, timerId = 0;
  const timers = new Map();
  const context = vm.createContext({ URL, console,
    CustomEvent: function CustomEvent(type, init) { this.type = type; this.detail = init && init.detail; },
    setTimeout(fn, ms) { const id = ++timerId; timers.set(id, {fn, at: clock + ms}); return id; },
    clearTimeout(id) { timers.delete(id); }
  });
  context.advance = ms => {
    clock += ms;
    for (const [id, timer] of timers) if (timer.at <= clock) { timers.delete(id); timer.fn(); }
  };
  context.timerCount = () => timers.size;
  vm.runInContext(harness + historyHarness + readAssetSource('wsdashboard', 'dashboard-desktop-caps.js') + readAssetSource('wsdashboard', 'shell.js') + `
    window.productionCacheLimit = window.WsShell.cacheLimit;
    ${cacheLimit === null ? '' : `window.WsShell.cacheLimit = ${cacheLimit};`}
    root.getAttribute = function (key) { return attrs[key] || null; };
    function cacheSafety(frame) {
      frame.contentWindow.location.reload = function () { frame.reloads = (frame.reloads || 0) + 1; };
      frame.contentWindow.wsCanCacheSession = function () { frame.saved++; return !frame.unsafe && !frame.tool && !frame.draft; };
      frame.contentWindow.wsPrepareSessionLeave = function () {
        frame.prepared = (frame.prepared || 0) + 1;
        return frame.delay || !!frame.draft;
      };
      frame.contentWindow.wsFinishSessionLeave = function () { frame.finished = true; };
      return frame;
    }
    var decisions = [];
    function wsT(k) { return k; }
    window.wsConfirm = function (message) { return new Promise(function (done) { decisions.push(done); }); };
    var OriginalFrame = Frame;
    Frame = function (src) { return cacheSafety(new OriginalFrame(src)); };
    Frame.prototype = OriginalFrame.prototype;
    var originalLoad = Frame.prototype.load;
    Frame.prototype.load = function () {
      if (!this.holdHeader)
        from(this.contentWindow, {wsShell: 'head', html: '', qs: '', pad: 0, top: 40});
      originalLoad.call(this);
    };
    cacheSafety(first);
  ` + '\n(function () {\n' + glue + init + `
    first.contentDocument.readyState = 'complete';
    ${opts.initialURL ? `first.contentDocument.URL = ${JSON.stringify(opts.initialURL)};` : ''}
    ${opts.initialHref ? `first.contentWindow.location.href = ${JSON.stringify(opts.initialHref)};` : ''}
    ${deepHash ? `
    // The shell page's own address carries a hash, which lands as a
    // fragment-only src change: the loaded document stays, no load follows.
    location.hash = ${JSON.stringify(deepHash)};
    Object.defineProperty(first, 'src', { get: function () { return this._src; }, set: function (v) { this._src = v; } });` : ''}
    shShellInit();
    shOn.head = {html: '', qs: '', pad: 0, top: 40};
    window.testShell = {
      open: shOpen,
      reload: shReload,
      count: function () { return shFrames.length; },
      current: function () { return shOn && shOn.el; },
      camGen: function () { return shOn.camGen || 0; },
      countCamSync: function () {
        var sync = shCamSync, calls = { n: 0 };
        shCamSync = function () { calls.n++; sync(); };
        return calls;
      },
      pending: function () { return shWant && shWant.el; }
    };
  })();`, context);
  return context;
}
// Model actual history entries and traversal, not just the address bar.
const historyHarness = `
var entries = [{url: location.href, state: null}], position = 0;
function address(url) { var u = new URL(url, ORIGIN); location.pathname = u.pathname; location.search = u.search; location.hash = u.hash; }
history = {
  get state() { return entries[position].state; },
  pushState: function (state, title, url) {
    pushed.push(url); entries.splice(position + 1); entries.push({url: new URL(url, ORIGIN).href, state: state}); position++; address(entries[position].url);
  },
  replaceState: function (state, title, url) { entries[position] = {url: new URL(url, ORIGIN).href, state: state}; address(entries[position].url); },
  deferred: false, traversals: [],
  go: function (delta) {
    var next = position + delta;
    if (next < 0 || next >= entries.length || next === position) return;
    function traverse() {
      position = next; address(entries[position].url);
      listeners.popstate.forEach(function (fn) { fn({state: history.state}); });
    }
    if (this.deferred) this.traversals.push(traverse); else traverse();
  },
  flush: function () { while (this.traversals.length) this.traversals.shift()(); }
};
function historyPaths() { return entries.map(function (e) { var u = new URL(e.url); return u.pathname + u.hash; }); }

`;
function plain(value) { return JSON.parse(JSON.stringify(value)); }
async function answer(c, accepted) {
  await tick();
  const decide = c.decisions.shift();
  assert.ok(decide, 'there is an open confirmation');
  decide(accepted);
  await tick();
}
// A deep link's hash reaches the already-loaded initial frame as a
// fragment-only navigation, which fires no load: the frame still hears that it
// is the shown one, once.
async function testDeepLinkedInitialFrame() {
  const c = fixture(0, '#files'), first = c.first;
  assert.deepEqual(plain(first.got), ['sync', 'settings', 'shown:true']);
  assert.equal(first.src, '/s/a?frame=1#files');
  assert.equal(c.window.testShell.current(), first);
  first.load();
  assert.equal(first.got.filter(m => m === 'shown:true').length >= 1, true, 'a load that does follow repeats the notice harmlessly');
}
async function runBase() {
  const c = fixture(), s = c.window.testShell, first = c.first;
  const pure = fs.readFileSync(path.join(__dirname, '../shell_browser_test.go'), 'utf8').match(/const shellJSCases = `([\s\S]*?)\n`/)[1];
  vm.runInContext(pure, c);
  assert.deepEqual(plain(c.bad), []);
  assert.equal(s.current(), first);
  // The frame the shell page loaded with already finished loading, so no load
  // event will tell it that it is the shown one: the shell does.
  assert.deepEqual(plain(first.got), ['sync', 'settings', 'shown:true']);
  c.from(first.contentWindow, { wsShell: 'head', html: '<b>a</b>', qs: '', pad: 0, top: 40 });
  assert.deepEqual(plain(c.log), ['swap:head:<b>a</b>']);
  for (const [source, origin, data] of [
    [first.contentWindow, 'http://evil:1', { wsShell: 'nav', href: '/s/evil' }],
    [{}, c.ORIGIN, { wsShell: 'nav', href: '/s/evil' }],
    [first.contentWindow, c.ORIGIN, { wsShell: 'head', html: 1, qs: '', pad: 0, top: 40 }],
  ]) c.from(source, data, origin);
  assert.deepEqual(plain(c.pushed), []);

  first.draft = true;
  c.click('/s/b');
  assert.equal(first.prepared, 1);
  assert.equal(first.inert, true);
  assert.equal(s.current(), first);
  assert.equal(c.frameOf('/s/b'), undefined);
  await answer(c, false);
  assert.equal(first.inert, false);
  assert.equal(first.removed, false);
  assert.equal(c.location.pathname, '/s/a');
  s.open('/s/a#files', true);
  assert.equal(first.contentWindow.location.hash, '#files');
  assert.equal(first.prepared, 1, 'same-session routes need no new decision');

  c.click('/s/b');
  await answer(c, true);
  assert.equal(first.finished, true);
  assert.equal(first.removed, true);
  const b = c.frameOf('/s/b');
  b.load();
  assert.equal(s.current(), b);
  assert.deepEqual(plain(b.got), ['settings', 'shown:true']);
  const head = c.log.length;
  c.from(first.contentWindow, { wsShell: 'nav', href: '/s/stray' });
  c.from(first.contentWindow, { wsShell: 'head', html: '<b>stale</b>', qs: '', pad: 0, top: 40 });
  first.load();
  assert.equal(c.log.length, head);
  assert.equal(s.current(), b);

  for (let i = 0; i < 10; i++) {
    await switchTo(c, '/s/n' + i);
    assert.equal(s.count(), 1);
  }
  c.click('/s/loading');
  await tick();
  const superseded = c.frameOf('/s/loading');
  c.click('/s/latest');
  await tick();
  assert.equal(superseded.removed, true);
  superseded.load();
  c.frameOf('/s/latest').load();
  assert.equal(s.current(), c.frameOf('/s/latest'));
  assert.equal(c.click('/s/other', { ctrlKey: true }), false);
  assert.equal(c.click('/tracker/other'), false);
  assert.equal(c.click('https://example.com/'), false);
}
async function switchTo(c, path) {
  c.click(path);
  await tick();
  const next = c.frameOf(path);
  next.load();
  return next;
}
async function testHistoryCancellation() {
  const c = fixture(), s = c.window.testShell;
  const b = await switchTo(c, '/s/b');
  b.draft = true;
  c.history.go(-1);
  assert.deepEqual(plain(c.historyPaths()), ['/s/a', '/s/b'], 'pending Back preserves both entries');
  await answer(c, false);
  assert.equal(c.position, 1);
  assert.equal(s.current(), b);
  c.history.go(-1);
  await answer(c, true);
  c.frameOf('/s/a').load();
  c.history.go(1);
  await tick();
  c.frameOf('/s/b').load();
  assert.equal(s.current(), c.frameOf('/s/b'));
  const last = await switchTo(c, '/s/c');
  last.draft = true;
  c.history.go(-1);
  await tick();
  c.history.go(-1);
  await answer(c, true);
  assert.equal(s.current(), last, 'a decision for the first Back cannot approve the second destination');
  await answer(c, false);
  assert.equal(c.position, 2);
  assert.deepEqual(plain(c.historyPaths()), ['/s/a', '/s/b', '/s/c']);
}
async function testRapidPickAndDelayedSave() {
  const c = fixture(), a = c.first;
  let finish;
  a.delay = new Promise(resolve => { finish = resolve; });
  a.draft = true;
  c.click('/s/b');
  c.click('/s/c');
  assert.equal(c.decisions.length, 0);
  assert.equal(c.frameOf('/s/b'), undefined);
  assert.equal(a.removed, false);
  a.delay = null;
  finish(true);
  await tick();
  assert.equal(a.prepared, 2, 'only the latest pick may ask after the delayed save');
  await answer(c, true);
  assert.ok(c.frameOf('/s/c'));
  assert.equal(c.frameOf('/s/b'), undefined);
}
async function testRestoreTimeout() {
  const c = fixture(), b = await switchTo(c, '/s/b');
  b.draft = true;
  c.history.go(-1);
  c.history.go = () => {}; // A joint frame traversal may emit no shell popstate.
  await answer(c, false);
  c.window.testShell.open('/s/c', true);
  c.advance(999);
  assert.equal(b.prepared, 1);
  b.draft = false;
  c.advance(1);
  await tick();
  assert.equal(b.prepared, 2);
  assert.ok(c.frameOf('/s/c'));
}
function cachedSwitch(c, path) {
  c.click(path);
  const next = c.window.testShell.pending();
  if (next) next.load();
  return c.window.testShell.current();
}
function testCacheReuse() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  assert.equal(c.window.productionCacheLimit, 1, 'production bound is a code constant');
  a.contentWindow.localReadingState = { value: 'not rebuilt' };
  c.click('/s/b');
  assert.equal(a.inert, true, 'no new edit can race cache admission during a cold destination load');
  const b = s.pending(); assert.ok(b); b.load();
  assert.equal(a.removed, false); assert.equal(s.count(), 2);
  assert.equal(a.got.at(-1), 'shown:false');
  b.contentWindow.typed = 'persisted draft';
  const returned = cachedSwitch(c, '/s/a');
  assert.equal(returned, a); assert.equal(a.inert, false);
  assert.equal(a.contentWindow.localReadingState.value, 'not rebuilt');
  assert.equal(s.count(), 2); assert.equal(b.removed, false);
  assert.ok(a.got.includes('theme')); assert.equal(a.got.at(-1), 'shown:true');
  s.open('/s/a#files', true); assert.equal(a.contentWindow.location.hash, '#files');
  assert.equal(s.current(), a);
  const pushes = c.pushed.length;
  c.history.go(-2); assert.equal(s.current(), b, 'Back reuses the same Window');
  c.history.go(1); assert.equal(s.current(), a, 'Forward reuses the same Window');
  assert.equal(c.pushed.length, pushes);
  assert.equal(b.contentWindow.typed, 'persisted draft');
}
// Production CACHE_LIMIT = 1: the unmodified shipped bound. Every session
// shows in the one frame: a safe page that cannot swap loads the next page
// itself in that same frame, never a second iframe.
function testProductionLimitOne() {
  const c = fixture(null), s = c.window.testShell, a = c.first;
  assert.equal(c.window.WsShell.cacheLimit, 1);
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true });
  const saved = a.saved;
  c.click('/s/b');
  assert.equal(s.count(), 1, 'never a second session frame');
  assert.equal(s.current(), a); assert.equal(s.pending(), null);
  assert.equal(at(a), '/s/b?frame=1', 'the one frame loads the next page');
  assert.ok(a.saved > saved, 'the outgoing draft and view are saved first');
  assert.equal(c.location.pathname, '/s/b');
  a.load();
  assert.equal(s.current(), a); assert.equal(s.count(), 1);
  assert.equal(a.got.at(-1), 'shown:true', 'the reloaded frame hears it is shown');
  c.click('/s/a');
  assert.equal(s.count(), 1); assert.equal(at(a), '/s/a?frame=1');
  a.load();
  assert.equal(s.current(), a); assert.equal(a.removed, false);
}
// A frame that says swap in ready is asked to swap the next session in
// place (shell message swap): the frame's document stays, the shell's
// address moves at once. swapped ok:false, or no answer in SH_SWAP_MS,
// loads the next page in the same frame instead.
async function testSwapInPlace() {
  const c = fixture(null), s = c.window.testShell, a = c.first;
  a.contentWindow.wsCanSwapSession = function () { return !a.draft; };
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true, swap: 1 });
  a.got.length = 0;
  c.click('/s/b'); await tick();
  assert.deepEqual(plain(a.got), ['swap'], 'the shown frame is asked to swap');
  assert.equal(at(a), '/s/a?frame=1', 'a swap loads nothing');
  assert.equal(s.count(), 1); assert.equal(s.current(), a);
  assert.equal(c.location.pathname, '/s/b');
  c.from(a.contentWindow, { wsShell: 'swapped', ok: true, rid: 'b' });
  c.advance(5000);
  assert.equal(at(a), '/s/a?frame=1', 'a landed swap never times out into a load');
  // A late or foreign swapped is ignored.
  c.from(a.contentWindow, { wsShell: 'swapped', ok: false, rid: 'zzz' });
  assert.equal(at(a), '/s/a?frame=1');
  // The page of another kind answers 409: the frame loads it itself.
  a.got.length = 0;
  c.click('/s/c'); await tick();
  assert.deepEqual(plain(a.got), ['swap']);
  c.from(a.contentWindow, { wsShell: 'swapped', ok: false, rid: 'c' });
  assert.equal(a.inert, false, 'failed swap releases input before reload');
  a.contentWindow.location.replace(c.ORIGIN + '/s/c?frame=1');
  a.load();
  assert.equal(s.current(), a); assert.equal(s.count(), 1);
  assert.equal(c.location.pathname, '/s/c');
  // The reloaded page is an older one (no swap in ready): the next pick
  // loads in the same frame at once.
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true });
  a.got.length = 0;
  c.click('/s/d');
  assert.equal(a.got.includes('swap'), false, 'a page that cannot swap is never asked to');
  assert.equal(at(a), '/s/d?frame=1'); assert.equal(s.count(), 1);
  a.load();
  // A frame that never answers is loaded after SH_SWAP_MS.
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true, swap: 1 });
  c.click('/s/e'); await tick();
  assert.equal(at(a), '/s/d?frame=1');
  c.advance(3999); assert.equal(at(a), '/s/d?frame=1');
  c.advance(1); assert.equal(at(a), '/s/e?frame=1', 'a silent swap falls back to a load');
  assert.equal(s.count(), 1);
  assert.equal(a.inert, false, 'timeout fallback releases input');
  a.inert = true; a.load();
  assert.equal(a.inert, false, 'load repairs active input');
  a.inert = true;
  c.from(a.contentWindow, { wsShell: 'ready', swap: 1 });
  assert.equal(a.inert, false, 'ready repairs active input');
  // A frame holding a draft is not offered a swap: it is left the usual way.
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true, swap: 1 });
  a.draft = true; a.got.length = 0;
  c.click('/s/f');
  assert.equal(a.got.includes('swap'), false, 'a draft is never swapped away');
  assert.equal(at(a), '/s/e?frame=1');
}
// The swap messages are known shell kinds with typed fields.
function testSwapKinds() {
  const c = fixture(null), msg = c.window.WsShell.message;
  assert.ok(msg({ wsShell: 'swap', rid: 'b', path: '/s/b', hash: '', anchor: '' }));
  assert.equal(msg({ wsShell: 'swap', rid: 1, path: '/s/b', hash: '', anchor: '' }), null);
  assert.ok(msg({ wsShell: 'swapped', ok: false, rid: 'b' }));
  assert.equal(msg({ wsShell: 'swapped', ok: 'yes', rid: 'b' }), null);
}
function testCacheEvictionAndRaces() {
  const c = fixture(2), s = c.window.testShell, a = c.first;
  const b = cachedSwitch(c, '/s/b');
  const third = cachedSwitch(c, '/s/c');
  assert.equal(a.removed, true); assert.equal(s.count(), 2);
  assert.equal(cachedSwitch(c, '/s/b'), b, 'hit updates recency');
  const fourth = cachedSwitch(c, '/s/d');
  assert.equal(third.removed, true); assert.equal(b.removed, false); assert.equal(s.count(), 2);
  const log = c.log.length;
  c.from(a.contentWindow, {wsShell: 'nav', href: '/s/stray'}); a.load();
  assert.equal(c.log.length, log); assert.equal(s.current(), fourth);
  c.click('/s/loading'); const superseded = s.pending();
  c.click('/s/latest'); assert.equal(superseded.removed, true);
  const latest = s.pending(); superseded.load(); latest.load();
  assert.equal(s.current(), latest); assert.equal(s.count(), 2);
  // Cancelling a loading pick by returning to the current page unlocks it.
  c.click('/s/unused'); const unused = s.pending(); c.click('/s/latest');
  assert.equal(unused.removed, true); assert.equal(latest.inert, false);
}
async function testCacheAdmissionExpiry() {
  for (const cancel of [false, true]) {
    const c = fixture(5), s = c.window.testShell, a = c.first;
    c.click('/s/b');
    const ready = s.pending();
    a.draft = true;
    ready.load();
    assert.equal(s.current(), a, 'eligibility is checked again before hiding');
    assert.equal(a.got.includes('shown:false'), false);
    assert.equal(a.inert, true);
    await tick();
    a.draft = false;
    c.from(ready.contentWindow, { wsShell: 'head', html: '<b>ready</b>', qs: '', pad: 0, top: 40 });
    assert.equal(s.current(), a, 'a late header cannot bypass an open draft decision after a save');
    await answer(c, !cancel);
    if (cancel) {
      assert.equal(c.location.pathname, '/s/a');
      assert.equal(s.current(), a);
      assert.equal(a.removed, false);
      assert.equal(a.inert, false);
      assert.equal(ready.removed, true);
      ready.load();
      assert.equal(s.current(), a);
    } else {
      assert.equal(a.removed, true);
      assert.equal(s.current(), ready, 'keep the ready destination after acceptance');
    }
  }
  const c = fixture(5), a = c.first;
  a.tool = true;
  c.click('/s/b');
  await tick();
  assert.equal(c.decisions.length, 0, 'clean tool pages are loaded fresh without a draft decision');
  assert.equal(a.removed, true);
}
function testHeaderReadiness() {
  for (const headFirst of [false, true]) {
    const c = fixture(5), s = c.window.testShell, a = c.first;
    c.from(a.contentWindow, {wsShell: 'head', html: '<b>old</b>', qs: '', pad: 0, top: 40});
    c.click('/s/b');
    const b = s.pending();
    b.holdHeader = true;
    const header = {wsShell: 'head', html: '<b>new</b>', qs: '', pad: 0, side: 24, top: 40};
    if (headFirst) c.from(b.contentWindow, header); else b.load();
    assert.equal(s.current(), a, 'both document load and header are required');
    assert.equal(c.top.style.minHeight, '40px');
    assert.equal(c.log.at(-1), 'swap:head:<b>old</b>', 'do not clear the old header');
    if (headFirst) b.load(); else c.from(b.contentWindow, header);
    assert.equal(s.current(), b);
    assert.equal(c.log.includes('swap:head:<b>new</b>'), true);
    assert.equal(c.top.style['--sh-stage-side'], '24px');
    assert.equal(a.got.at(-1), 'shown:false');
    assert.equal(c.timerCount(), 0, 'a real header cancels its fallback');
  }
}
async function testHeaderFallback() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  c.from(a.contentWindow, {wsShell: 'head', html: '<b>old</b>', qs: '', pad: 0, top: 40});
  c.click('/s/b');
  const b = s.pending(); b.holdHeader = true; b.load();
  c.advance(399);
  assert.equal(s.current(), a, 'keep old pixels during the bounded wait');
  c.advance(1);
  assert.equal(s.current(), b, 'a loaded page that never posts head must still appear');
  assert.equal(c.top.style.minHeight, '40px', 'fallback keeps the header box');
  assert.equal(c.log.at(-1), 'swap:head:', 'fallback removes stale session controls');
  assert.equal(c.timerCount(), 0);
  assert.equal(cachedSwitch(c, '/s/a'), a);
  assert.equal(cachedSwitch(c, '/s/b'), b, 'a fallback-shown cached page needs no second wait');
  c.from(b.contentWindow, {wsShell: 'head', html: '<b>late</b>', qs: '', pad: 0, top: 40});
  assert.equal(c.log.at(-1), 'swap:head:<b>late</b>', 'a late header still repairs the chrome');

  c.click('/s/superseded');
  const superseded = s.pending(); superseded.holdHeader = true; superseded.load();
  assert.equal(c.timerCount(), 1);
  c.click('/s/latest');
  assert.equal(superseded.removed, true);
  assert.equal(c.timerCount(), 0, 'superseding a pending destination cancels its timer');
  const latest = s.pending(); latest.load(); c.advance(400);
  assert.equal(s.current(), latest, 'a discarded timeout cannot regain authority');

  const d = fixture(5), ds = d.window.testShell, old = d.first;
  d.click('/s/unsafe');
  const target = ds.pending(); target.holdHeader = true; target.load();
  old.draft = true; d.advance(400);
  assert.equal(ds.current(), old, 'fallback still rechecks native leave eligibility');
  await answer(d, false); d.advance(400);
  assert.equal(target.removed, true);
  assert.equal(ds.current(), old, 'Stay cancels a headerless destination too');
}
function testPendingRepick() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  c.click('/s/b');
  const b = s.pending(), count = s.count();
  assert.ok(b);
  c.click('/s/b');
  assert.equal(s.pending(), b, 'repick keeps the pending iframe');
  assert.equal(b.removed, false);
  assert.equal(s.count(), count, 'no new iframe is started');
  assert.equal(c.framesBox.kids.filter(f => f.src.indexOf('/s/b?') === 0).length, 1);
  s.open('/s/b#files', true);
  assert.equal(s.pending(), b);
  assert.equal(b.removed, false);
  b.load();
  assert.equal(b.contentWindow.location.hash, '#files', 'a differing hash lands once ready');
  assert.equal(s.current(), b);
  const d = fixture(5), ds = d.window.testShell;
  d.click('/s/b');
  const pb = ds.pending();
  d.click('/s/c');
  assert.equal(pb.removed, true, 'a different path still drops the pending iframe');
  assert.notEqual(ds.pending(), pb);
}
async function testLoadedPendingRepick() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  s.open('/s/b#one', true);
  const b = s.pending();
  s.open('/s/b#two', true);
  assert.equal(s.pending(), b);
  a.draft = true; // the source acquires a draft while B loads
  b.load();
  await tick();
  assert.equal(s.current(), a, 'B waits on the unsaved-edit guard');
  assert.equal(c.decisions.length, 1);
  c.history.go(-1); // Back to B#one while the guard is open
  await tick();
  await answer(c, true);
  await tick();
  assert.equal(s.pending() === b || s.current() === b, true, 'the loaded pending page is not abandoned');
  if (s.current() !== b) {
    await answer(c, true);
    await tick();
  }
  assert.equal(s.current(), b, 'the loaded destination is shown, not left hidden');
}
function testInitialAboutBlankGuard() {
  for (const opts of [{ initialURL: 'about:blank' }, { initialHref: 'about:blank' }]) {
    const c = fixture(0, '', opts), first = c.first;
    assert.deepEqual(plain(first.got), ['sync'], 'uncommitted about:blank must not receive settings or shown:true');
    c.from(first.contentWindow, { wsShell: 'ready', hideAck: true });
    assert.deepEqual(plain(first.got), ['sync', 'settings', 'shown:true'], 'real document ready delivers settings and shown:true');
    first.load();
    assert.deepEqual(plain(first.got), ['sync', 'settings', 'shown:true'], 'following load is deduplicated');
  }
}
function testInPlaceReloadResendsShown() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  assert.deepEqual(plain(a.got), ['sync', 'settings', 'shown:true']);
  a.got.length = 0;
  // Simulate in-place location.reload() (e.g. onAssets or modeChanged) of active shOn.
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true });
  assert.deepEqual(plain(a.got), ['settings', 'shown:true'], 'reloaded active frame receives fresh settings and shown:true');
  a.load();
  assert.deepEqual(plain(a.got), ['settings', 'shown:true'], 'following load is deduplicated after reload ready');

  // Inactive cached frame posting ready must NOT receive shown:true.
  const b = cachedSwitch(c, '/s/b');
  assert.equal(s.current(), b);
  a.got.length = 0;
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true });
  assert.deepEqual(plain(a.got), ['settings'], 'inactive cached frame ready does not receive shown:true');
}
// A frame repeats ready on every sync (a window resize sends one). Only a new
// document, or a ready without a docId, starts a new camera generation.
function testReadyBumpsCameraOnlyForNewDocument() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  const calls = s.countCamSync();
  const ready = extra => {
    const gen = s.camGen(), synced = calls.n;
    a.got.length = 0;
    c.from(a.contentWindow, { wsShell: 'ready', hideAck: true, ...extra });
    assert.ok(calls.n > synced, 'every ready re-derives the camera button');
    assert.deepEqual(plain(a.got), ['settings', 'shown:true'], 'every ready re-sends settings and shown:true');
    return s.camGen() - gen;
  };
  assert.equal(ready({ docId: 'd1' }), 1, 'first ready of a document');
  assert.equal(ready({ docId: 'd1' }), 0, 'repeated ready of the same document');
  assert.equal(ready({ docId: 'd1' }), 0);
  assert.equal(ready({ docId: 'd2' }), 1, 'a reloaded document');
  for (const extra of [{}, {}, { docId: '' }, { docId: '' }, { docId: 7 }, { docId: 7 }]) {
    assert.equal(ready(extra), 1, 'no usable docId: ' + JSON.stringify(extra));
  }
  assert.equal(ready({ docId: 'd2' }), 1, 'a docId is forgotten after a ready without one');
  s.reload();
  a.got.length = 0;
  assert.equal(ready({ docId: 'd2' }), 1, 'a shell reload forgets the docId');
}
function testShReloadResetsFlags() {
  // Case 1: reload followed by ready + load (deduplicated).
  const c1 = fixture(5), s1 = c1.window.testShell, a1 = c1.first;
  a1.got.length = 0;
  s1.reload();
  assert.equal(a1.reloads, 1);
  c1.from(a1.contentWindow, { wsShell: 'ready', hideAck: true });
  assert.deepEqual(plain(a1.got), ['settings', 'shown:true']);
  a1.load();
  assert.deepEqual(plain(a1.got), ['settings', 'shown:true'], 'load after ready on shReload is deduplicated');

  // Case 2: load-only fallback without ready.
  const c2 = fixture(5), s2 = c2.window.testShell, a2 = c2.first;
  a2.got.length = 0;
  s2.reload();
  assert.equal(a2.reloads, 1);
  a2.load();
  assert.deepEqual(plain(a2.got), ['settings', 'shown:true'], 'load-only fallback on shReload still delivers settings and shown:true');
}
function testHandoffGatingOnReady() {
  const c = fixture(5), s = c.window.testShell, a = c.first;
  c.from(a.contentWindow, { wsShell: 'ready', hideAck: true });
  c.click('/s/b');
  const b = s.pending();
  assert.ok(b);
  c.from(b.contentWindow, { wsShell: 'head', html: '<b>b</b>', qs: '', pad: 0, top: 40 });
  c.from(b.contentWindow, { wsShell: 'ready', hideAck: true });
  assert.equal(s.current(), b);
  assert.deepEqual(plain(b.got), ['settings'], 'handoff gates shown:true until outgoing frame acks hide');
  // A second ready or load while handoff is still pending must not bypass the gate.
  c.from(b.contentWindow, { wsShell: 'ready', hideAck: true });
  b.load();
  assert.equal(b.got.includes('shown:true'), false, 'ready and load during active handoff remain gated');
  // Outgoing frame acknowledges hide (first shShow token is 1) -> shown:true fires once.
  c.from(a.contentWindow, { wsShell: 'hidden-ack', token: 1 });
  assert.equal(c.timerCount(), 0);
  assert.equal(b.got.filter(m => m === 'shown:true').length, 1, 'hidden-ack releases shown:true once');
}
async function testAsyncSwapGate() {
  const c = fixture(null), a = c.first;
  c.from(a.contentWindow, { wsShell: 'ready', swap: 1 });
  const gates = [];
  a.contentWindow.wsPrepareSessionSwap = () => new Promise(resolve => gates.push(resolve));
  a.contentWindow.wsCanSwapSession = () => { throw new Error('legacy predicate used'); };
  a.got.length = 0;
  c.click('/s/b');
  assert.equal(a.inert, true, 'freeze from gate start');
  c.click('/s/c');
  gates[0](true); await tick();
  assert.equal(a.got.includes('swap'), false, 'stale success cannot dispatch');
  assert.equal(a.inert, true, 'stale result cannot release current freeze');
  gates[1](true); await tick();
  assert.equal(c.location.pathname, '/s/c');
  assert.equal(a.inert, true, 'keep frozen until commit');
  c.from(a.contentWindow, { wsShell: 'swapped', ok: true, rid: 'c' });
  assert.equal(a.inert, false);
  for (const result of [false, new Error('failed')]) {
    const d = fixture(null), frame = d.first;
    d.from(frame.contentWindow, { wsShell: 'ready', swap: 1 });
    frame.draft = true;
    frame.contentWindow.wsPrepareSessionSwap = () => result instanceof Error ? Promise.reject(result) : Promise.resolve(result);
    d.click('/s/b'); await tick();
    assert.equal(frame.got.includes('swap'), false);
    assert.equal(frame.prepared, 1, 'failed gate enters shLeave');
    assert.equal(d.decisions.length, 1, 'leave retains prompt');
  }
}
async function testGateReloadRace() {
  const c = fixture(null), a = c.first;
  c.from(a.contentWindow, { wsShell: 'ready', swap: 1 });
  let finish;
  a.contentWindow.wsPrepareSessionSwap = () => new Promise(resolve => { finish = resolve; });
  c.click('/s/b');
  assert.equal(a.inert, true);
  // A replacement document without swap support forces the second pick to reload.
  c.from(a.contentWindow, { wsShell: 'ready' });
  a.inert = true;
  c.click('/s/c');
  assert.equal(a.inert, false, 'concurrent reload clears the old gate');
  finish(true); await tick();
  assert.equal(a.inert, false, 'aborted gate leaves the reload interactive');
}
const cases = {
  'concurrent gate and reload cannot strand inert': testGateReloadRace,
  'async swap gate freezes input, ignores supersession and falls back to leave': testAsyncSwapGate,
  'shShellInit ignores uncommitted about:blank and activates on real ready': testInitialAboutBlankGuard,
  'in-place reload of active frame re-sends settings and shown:true': testInPlaceReloadResendsShown,
  'only a new document ready bumps the camera generation': testReadyBumpsCameraOnlyForNewDocument,
  'shReload resets per-document flags for ready and load-only reload': testShReloadResetsFlags,
  'shHandoff gating on ready remains intact until hidden-ack': testHandoffGatingOnReady,
  'repick of an already loaded pending destination still shows it': testLoadedPendingRepick,
  'repick of the pending destination keeps its iframe': testPendingRepick,
  'header handoff waits for load and head in either order': testHeaderReadiness,
  'headerless destinations have a bounded and cancellable fallback': testHeaderFallback,
  'a deep-linked, already loaded initial frame hears that it is shown': testDeepLinkedInitialFrame,
  'fresh frames, same-session routes and stale events': runBase,
  'Stay restores Back/Forward history and stale decisions cannot navigate': testHistoryCancellation,
  'rapid picks wait for the save and confirm only their current destination': testRapidPickAndDelayedSave,
  'missing restoration popstate times out and flushes navigation': testRestoreTimeout,
  'bounded cache reuses documents, hashes and history': testCacheReuse,
  'production limit 1 shows every session in the one frame': testProductionLimitOne,
  'a swap-capable frame swaps in place; 409, legacy and silent frames load in it': testSwapInPlace,
  'swap and swapped are typed shell kinds': testSwapKinds,
  'cache LRU eviction, stale authority and superseded loads': testCacheEvictionAndRaces,
  'late draft state during a cold load keeps the source until consent': testCacheAdmissionExpiry
};
module.exports = async function () { for (const run of Object.values(cases)) await run(); };
if (require.main === module) {
  const test = require('node:test');
  for (const [name, run] of Object.entries(cases)) test(name, run);
}
