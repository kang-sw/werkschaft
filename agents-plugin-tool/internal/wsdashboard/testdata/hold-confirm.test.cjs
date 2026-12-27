const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function makeHarness() {
  const timers = new Map();
  let nextTimerId = 1;
  let now = 10000;
  const window = new EventTarget();
  const document = Object.assign(new EventTarget(), { hidden: false });

  function makeClassList(initial = '') {
    const set = new Set(initial.split(/\s+/).filter(Boolean));
    return {
      add(...xs) { xs.forEach(x => set.add(x)); },
      remove(...xs) { xs.forEach(x => set.delete(x)); },
      toggle(x, on) {
        const next = on === undefined ? !set.has(x) : !!on;
        if (next) set.add(x); else set.delete(x);
        return next;
      },
      contains(x) { return set.has(x); },
      toArray() { return [...set]; }
    };
  }

  function makeEl(tag, cls = '', rect = { left: 10, top: 10, right: 110, bottom: 40, width: 100, height: 30 }) {
    const attrs = {};
    const styles = {};
    let text = '';
    const el = Object.assign(new EventTarget(), {
      tagName: tag.toUpperCase(),
      disabled: false,
      hidden: false,
      isConnected: true,
      parentNode: null,
      children: [],
      dataset: {},
      append(...nodes) { for (const node of nodes) this.appendChild(node); },
      classList: makeClassList(cls),
      style: {
        setProperty(k, v) { styles[k] = String(v); },
        removeProperty(k) { delete styles[k]; },
        getPropertyValue(k) { return styles[k] || ''; }
      },
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return k in attrs ? attrs[k] : null; },
      removeAttribute(k) { delete attrs[k]; },
      hasAttribute(k) { return k in attrs; },
      appendChild(child) { child.parentNode = this; this.children.push(child); return child; },
      remove() {
        if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(child => child !== this);
        this.parentNode = null;
        this.isConnected = false;
      },
      replaceChildren(...nodes) {
        for (const old of this.children) old.parentNode = null;
        this.children = [];
        for (const node of nodes) this.appendChild(node);
      },
      replaceChild(next, prev) {
        const i = this.children.indexOf(prev);
        if (i >= 0) {
          prev.parentNode = null;
          next.parentNode = this;
          this.children[i] = next;
        }
        return prev;
      },
      contains(other) {
        let cur = other;
        while (cur) {
          if (cur === this) return true;
          cur = cur.parentNode;
        }
        return false;
      },
      matches(sel) {
        if (sel.startsWith('.')) return this.classList.contains(sel.slice(1));
        return this.tagName.toLowerCase() === sel.toLowerCase();
      },
      closest(sel) {
        let cur = this;
        while (cur) {
          if (cur.matches && cur.matches(sel)) return cur;
          cur = cur.parentNode;
        }
        return null;
      },
      getBoundingClientRect() { return rect; },
      _rect: rect
    });
    Object.defineProperties(el, {
      firstChild: { get() { return this.children[0] || null; } },
      lastChild: { get() { return this.children[this.children.length - 1] || null; } },
      textContent: {
        get() { return text || this.children.map(c => c.textContent || '').join(''); },
        set(v) { text = String(v || ''); }
      }
    });
    return el;
  }

  const fakeSetTimeout = (fn, ms) => {
    const id = nextTimerId++;
    timers.set(id, { id, fn, due: now + (ms || 0) });
    return id;
  };
  const fakeClearTimeout = (id) => { timers.delete(id); };
  const advance = (ms) => {
    now += ms;
    while (true) {
      let next = null;
      for (const t of timers.values()) {
        if (t.due <= now && (!next || t.due < next.due)) next = t;
      }
      if (!next) break;
      timers.delete(next.id);
      next.fn();
    }
  };

  const vibrations = [];
  window.navigator = { vibrate: ms => vibrations.push(ms) };
  document.createElement = makeEl;
  document.createElementNS = (_, tag) => makeEl(tag);
  document.body = makeEl('body');
  const FakeDate = { now: () => now };
  const ctx = vm.createContext({
    window,
    document,
    Date: FakeDate,
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout
  });
  vm.runInContext(readAssetSource('wsdashboard', 'hold-confirm.js'), ctx);

  function fire(target, type, props = {}) {
    const ev = Object.assign(new Event(type, { bubbles: true, cancelable: true }), props);
    let stoppedImmediate = false;
    const origStopImm = ev.stopImmediatePropagation.bind(ev);
    ev.stopImmediatePropagation = () => { stoppedImmediate = true; origStopImm(); };
    Object.defineProperty(ev, '_stoppedImmediate', { get: () => stoppedImmediate });
    target.dispatchEvent(ev);
    return ev;
  }

  return { ctx, window, document, api: window.WsHoldConfirm, makeEl, advance, fire, timers, vibrations };
}

test('duration resolves once per gesture for progress and readiness, with confirmation only on matching release', () => {
  const h = makeHarness();
  const btn = h.makeEl('button');
  let duration = 500;
  const starts = [], confirmed = [];
  h.api.attach(btn, {
    duration(el) { starts.push(el); return duration; },
    onConfirm: (el, held) => confirmed.push([el, held]),
  });
  for (const [key, ms] of [['Enter', 500], [' ', 1500]]) {
    h.fire(btn, 'keydown', { key });
    duration = 1500;
    assert.equal(btn.style.getPropertyValue('--d-hold-dur'), ms + 'ms');
    h.advance(ms - 1);
    assert.equal(btn.getAttribute('data-hold-state'), 'holding');
    h.fire(btn, 'keydown', { key, repeat: true });
    h.advance(1);
    assert.equal(btn.getAttribute('data-hold-state'), 'ready');
    h.fire(h.window, 'keyup', { key: 'x' });
    assert.equal(confirmed.length, 0);
    h.fire(h.window, 'keyup', { key });
    h.fire(btn, 'click');
    assert.deepEqual(confirmed.splice(0), [[btn, true]]);
    assert.equal(btn.style.getPropertyValue('--d-hold-dur'), '');
  }
  assert.deepEqual(starts, [btn, btn]);
});

test('default, invalid and throwing durations retain the full silent 1500ms destructive hold', () => {
  for (const duration of [undefined, 0, -1, NaN, Infinity, 2147483648, () => 0, () => NaN, () => '500', () => { throw Error(); }]) {
    const h = makeHarness();
    const btn = h.makeEl('button');
    let confirms = 0;
    h.api.attach(btn, { duration, onConfirm: () => confirms++ });
    h.fire(btn, 'keydown', { key: ' ' });
    assert.equal(btn.style.getPropertyValue('--d-hold-dur'), '1500ms');
    h.advance(1499);
    h.fire(h.window, 'keyup', { key: ' ' });
    assert.equal(confirms, 0);
    assert.deepEqual(h.document.body.children, []);
    assert.deepEqual(h.vibrations, []);
    h.fire(btn, 'keydown', { key: 'Enter' });
    h.advance(1500);
    h.fire(h.window, 'keyup', { key: 'Enter' });
    assert.equal(confirms, 1);
  }
});

test('eligible rejection resolves copy before onCancel clears the snapshot and cleans up after 1600ms', () => {
  const h = makeHarness();
  const btn = h.makeEl('button');
  let snapshot = 'localized warning';
  const calls = [];
  h.api.attach(btn, {
    duration: 500,
    rejectText(el) { calls.push(el); return snapshot; },
    onCancel(_el, reason) { snapshot = ''; calls.push(reason); },
    onConfirm: () => calls.push('confirmed'),
  });
  h.fire(btn, 'pointerdown', { pointerId: 1 });
  h.advance(499);
  h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 50, clientY: 20 });
  h.fire(btn, 'click');
  assert.deepEqual(calls, [btn, 'early-release']);
  const badge = h.document.body.firstChild;
  assert.equal(badge.className, 'd-hold-reject-badge');
  assert.equal(badge.getAttribute('role'), 'status');
  assert.equal(badge.textContent, 'localized warning');
  assert.equal(btn.classList.contains('d-hold-rejected'), true);
  assert.deepEqual(h.vibrations, [40]);
  h.advance(1599);
  assert.equal(h.document.body.firstChild, badge);
  h.advance(1);
  assert.equal(btn.classList.contains('d-hold-rejected'), false);
  assert.equal(h.document.body.children.length, 0);
  assert.equal(h.timers.size, 0);

  h.fire(btn, 'keydown', { key: 'Enter' });
  h.fire(h.window, 'keyup', { key: 'Enter' });
  assert.deepEqual(calls, [btn, 'early-release', btn, 'early-release']);
  assert.equal(h.document.body.children.length, 0);
  assert.deepEqual(h.vibrations, [40]);
});

test('keyboard warning survives unavailable haptics, with one badge until retry, sync, blur or teardown', () => {
  for (const navigator of [{}, { vibrate() { throw Error('blocked'); } }]) {
    const h = makeHarness();
    h.window.navigator = navigator;
    const btn = h.makeEl('button');
    const ctrl = h.api.attach(btn, { duration: 500, rejectText: 'warning' });
    for (const dismiss of [ctrl.sync, () => h.fire(h.window, 'blur'), ctrl.destroy]) {
      for (let i = 0; i < 2; i++) {
        h.fire(btn, 'keydown', { key: ' ' });
        assert.equal(h.document.body.children.length, 0);
        h.fire(h.window, 'keyup', { key: ' ' });
        assert.equal(h.document.body.children.length, 1);
      }
      dismiss();
      assert.equal(h.document.body.children.length, 0);
      assert.equal(btn.classList.contains('d-hold-rejected'), false);
    }
    assert.equal(h.timers.size, 0);
  }
});

test('leaving, detaching, becoming busy or destroying a hold cancels silently even after readiness', () => {
  for (const ready of [false, true]) {
    for (const reason of ['leave', 'detach', 'busy', 'destroy']) {
      const h = makeHarness();
      const btn = h.makeEl('button');
      let confirms = 0;
      const ctrl = h.api.attach(btn, { duration: 500, rejectText: 'warning', onConfirm: () => confirms++ });
      h.fire(btn, 'pointerdown', { pointerId: 1 });
      h.advance(ready ? 500 : 499);
      if (reason === 'detach') btn.remove();
      if (reason === 'busy') btn.disabled = true;
      if (reason === 'destroy') ctrl.destroy();
      h.fire(h.window, 'pointerup', { pointerId: 1, clientX: reason === 'leave' ? 300 : 20, clientY: 20 });
      assert.equal(h.api.isHolding(), false);
      assert.equal(confirms, 0);
      assert.equal(h.document.body.children.length, 0);
      assert.deepEqual(h.vibrations, []);
    }
  }
});

test('pointer hold requires full duration and release inside bounds, and suppresses trailing click', () => {
  const h = makeHarness();
  const row = h.makeEl('div', 'rs');
  const btn = row.appendChild(h.makeEl('button', 'spact'));
  let starts = 0, readies = 0, confirms = 0, cancels = 0;
  const cancelReasons = [];

  h.api.attach(btn, {
    mode: 'bar',
    duration: 1500,
    onStart: () => starts++,
    onReady: () => readies++,
    onConfirm: () => confirms++,
    onCancel: (_el, reason) => { cancels++; cancelReasons.push(reason); }
  });

  // Early release before 1500ms cancels without confirming.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 1 });
  assert.equal(starts, 1);
  assert.equal(h.api.isHolding(), true);
  assert.equal(btn.classList.contains('d-hold-active'), true);
  assert.equal(row.classList.contains('d-holding'), true);
  h.advance(1499);
  assert.equal(readies, 0);
  h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 50, clientY: 20 });
  assert.equal(confirms, 0);
  assert.equal(cancels, 1);
  assert.deepEqual(cancelReasons, ['early-release']);
  assert.equal(h.api.isHolding(), false);
  assert.equal(h.api.wasJustCancelled(), true);
  assert.equal(row.classList.contains('d-holding'), false);

  // Full hold + release inside confirms once, and trailing click is suppressed.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 2 });
  h.advance(1500);
  assert.equal(readies, 1);
  assert.equal(btn.classList.contains('d-hold-ready'), true);
  assert.equal(btn.getAttribute('data-hold-state'), 'ready');
  h.fire(h.window, 'pointerup', { pointerId: 2, clientX: 50, clientY: 20 });
  assert.equal(confirms, 1);
  assert.equal(h.api.isHolding(), false);
  const clickEv = h.fire(btn, 'click');
  assert.equal(clickEv.defaultPrevented, true);
  assert.equal(confirms, 1);
});

test('pointer leaving bounds, pointercancel, Escape, and blur all cancel active hold', () => {
  const h = makeHarness();
  const btn = h.makeEl('button', 'spact');
  let confirms = 0, cancels = 0;
  h.api.attach(btn, {
    duration: 1500,
    rejectText: 'warning',
    onConfirm: () => confirms++,
    onCancel: () => cancels++
  });

  // Pointer moves outside bounds even after becoming ready -> cancels, release does not confirm.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 1 });
  h.advance(1500);
  h.fire(h.window, 'pointermove', { pointerId: 1, clientX: 500, clientY: 500 });
  assert.equal(h.api.isHolding(), false);
  assert.equal(cancels, 1);
  h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 50, clientY: 20 });
  assert.equal(confirms, 0);

  // pointercancel cancels.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 2 });
  h.advance(500);
  h.fire(h.window, 'pointercancel', { pointerId: 2 });
  assert.equal(cancels, 2);
  assert.equal(h.api.isHolding(), false);

  // Escape cancels and stops immediate propagation so popovers stay open.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 3 });
  const esc = h.fire(h.window, 'keydown', { key: 'Escape' });
  assert.equal(esc.defaultPrevented, true);
  assert.equal(esc._stoppedImmediate, true);
  assert.equal(cancels, 3);
  assert.equal(h.api.isHolding(), false);

  // Window blur cancels.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 4 });
  h.fire(h.window, 'blur');
  assert.equal(cancels, 4);

  // Document visibilitychange (hidden) cancels.
  h.fire(btn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 5 });
  h.document.hidden = true;
  h.fire(h.document, 'visibilitychange');
  assert.equal(cancels, 5);
  assert.equal(h.document.body.children.length, 0);
  assert.deepEqual(h.vibrations, []);
  assert.equal(confirms, 0);
});

test('keyboard Space/Enter hold ignores repeats, cancels on early keyup, confirms after 1500ms', () => {
  const h = makeHarness();
  const btn = h.makeEl('button', 'spact');
  let confirms = 0, cancels = 0;
  h.api.attach(btn, {
    duration: 1500,
    onConfirm: () => confirms++,
    onCancel: () => cancels++
  });

  // Early release of Space cancels.
  h.fire(btn, 'keydown', { key: ' ', repeat: false });
  assert.equal(h.api.isHolding(), true);
  h.fire(btn, 'keydown', { key: ' ', repeat: true });
  h.advance(1000);
  h.fire(h.window, 'keyup', { key: ' ' });
  assert.equal(confirms, 0);
  assert.equal(cancels, 1);

  // Full Enter hold confirms on keyup.
  h.fire(btn, 'keydown', { key: 'Enter', repeat: false });
  h.advance(1500);
  h.fire(h.window, 'keyup', { key: 'Enter' });
  assert.equal(confirms, 1);
  assert.equal(h.api.isHolding(), false);
});

test('shouldHold() === false runs immediately on single click with no hold', () => {
  const h = makeHarness();
  const btn = h.makeEl('button', 'spact');
  let safe = true, confirms = 0;
  const ctl = h.api.attach(btn, {
    shouldHold: () => !safe,
    onConfirm: () => confirms++
  });
  assert.equal(btn.classList.contains('d-hold-btn'), false);
  h.fire(btn, 'click');
  assert.equal(confirms, 1);

  // Switching to unsafe enables hold mode and blocks plain click.
  safe = false;
  ctl.sync();
  assert.equal(btn.classList.contains('d-hold-btn'), true);
  h.fire(btn, 'click');
  assert.equal(confirms, 1);
});

test('delegate routes safe .drstop to immediate click and unsafe .drstop to radial hold', () => {
  const h = makeHarness();
  const rail = h.makeEl('div', 'rail');
  const safeBtn = rail.appendChild(h.makeEl('button', 'drstop'));
  safeBtn.setAttribute('data-safe', '1');
  const unsafeBtn = rail.appendChild(h.makeEl('button', 'drstop'));
  unsafeBtn.setAttribute('data-safe', '0');

  const confirmed = [];
  let cancels = 0;
  h.api.delegate(rail, '.drstop', {
    mode: 'radial',
    shouldHold: el => el.getAttribute('data-safe') !== '1',
    onConfirm: el => confirmed.push(el),
    onCancel: () => cancels++
  });

  function fireOnRail(target, type, props = {}) {
    const ev = Object.assign(new Event(type, { bubbles: true, cancelable: true }), props);
    Object.defineProperty(ev, 'target', { value: target, configurable: true });
    rail.dispatchEvent(ev);
    return ev;
  }

  // Safe button fires on single click.
  fireOnRail(safeBtn, 'click');
  assert.deepEqual(confirmed, [safeBtn]);

  // Unsafe button ignores plain click.
  fireOnRail(unsafeBtn, 'click');
  assert.deepEqual(confirmed, [safeBtn]);

  // Unsafe button confirms after 1500ms pointer hold + release inside bounds.
  fireOnRail(unsafeBtn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 7 });
  assert.equal(unsafeBtn.getAttribute('data-hold-mode'), 'radial');
  assert.equal(h.api.isHolding(), true);
  h.advance(1500);
  h.fire(h.window, 'pointerup', { pointerId: 7, clientX: 50, clientY: 20 });
  assert.deepEqual(confirmed, [safeBtn, unsafeBtn]);
  assert.equal(cancels, 0);
});

test('compact Stop follows the running target, cancels on suspension and scopes pending requests by target', async () => {
  const h = makeHarness();
  h.window.wsT = key => key;
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-compact-composer.js'), h.ctx);
  const stops = [];
  const composer = h.window.WsCompactComposer.create(h.document, {
    toolbar: { stop: true },
    onStop: () => new Promise(resolve => stops.push(resolve)),
  });
  const btn = composer.stopBtn;
  const start = () => h.fire(btn, 'keydown', { key: 'Enter' });
  const release = () => {
    h.fire(h.window, 'keyup', { key: 'Enter' });
    h.fire(btn, 'click');
  };
  composer.setRunning(true);
  start(); h.advance(499); release();
  assert.equal(stops.length, 0);
  assert.equal(btn.classList.contains('d-hold-rejected'), true);
  assert.equal(h.document.body.firstChild.textContent, 'Hold 0.5s to interrupt');
  assert.deepEqual(h.vibrations, [40]);
  composer.setRunning(true, null);
  assert.equal(btn.hidden, true);
  assert.equal(composer.state.running, true);
  assert.equal(h.document.body.children.length, 0);
  composer.setRunning(true, 'A');
  start(); h.advance(500);
  composer.setRunning(true, 'B');
  release();
  assert.equal(stops.length, 0);
  start(); h.advance(250);
  composer.setRunning(true, 'B');
  h.advance(250);
  assert.equal(btn.getAttribute('data-hold-state'), 'ready');
  assert.equal(stops.length, 0);
  release();
  assert.equal(btn.disabled, true);
  start(); h.advance(500); release();
  assert.equal(stops.length, 1);
  composer.setRunning(true, 'A');
  assert.equal(btn.disabled, false);
  start(); h.advance(500); release();
  assert.equal(stops.length, 2);
  stops[0]();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(btn.disabled, true, 'B settling cannot unlock A');
  stops[1]();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(btn.disabled, false);
  start(); h.advance(500);
  composer.setRunning(false, 'A');
  release();
  assert.equal(stops.length, 2);
  composer.setRunning(true, 'A');
  start();
  composer.destroy();
  assert.equal(h.timers.size, 0);
  assert.equal(h.api.isHolding(), false);
});

test('rpSessMake keeps unsafe stop holds, archives immediately with child reasons, and routes close through requestRailClose', () => {
  const h = makeHarness();
  const leadsSrc = readAssetSource('wsdashboard', 'dashboard-lead-menu.js');
  const start = leadsSrc.indexOf('  var leadActions = new Set();\n  function rpSessMake(inRow) {');
  assert(start >= 0, 'rpSessMake block exists');
  // Find the closing "  }\n" of rpSessMake cleanly by slicing to P.close + return P.
  const retIdx = leadsSrc.indexOf('    return P;\n  }\n', start);
  assert(retIdx > start, 'rpSessMake end exists');
  const fnSrc = leadsSrc.slice(start, retIdx + '    return P;\n  }\n'.length);

  const posts = [], toasts = [], archiveToggles = [], closeRequests = [], popCloses = [];
  let confirmCalled = 0, closedPop = 0, subagentModalCalled = 0;

  function mk(tag, cls = '', text = '') {
    const el = h.makeEl(tag, cls || '');
    if (text) el.appendChild({ nodeType: 3, textContent: String(text), parentNode: el });
    return el;
  }
  function findClass(node, cls) {
    if (node.classList && node.classList.contains(cls)) return node;
    for (const c of (node.children || [])) {
      const hit = findClass(c, cls);
      if (hit) return hit;
    }
    return null;
  }
  const opener = mk('button', 'rc-rail-more');
  const rp = { P: null };
  const ctx = vm.createContext({
    window: Object.assign(h.window, {
      WsHoldConfirm: h.api,
      wsConfirm: () => { confirmCalled++; return Promise.resolve(true); }
    }),
    document: h.document,
    Set,
    Array,
    Number,
    String,
    Boolean,
    encodeURIComponent,
    rid: 'other',
    hostedPage: false,
    handedPage: false,
    lead: { st: null },
    subagentClosing: {},
    supChoices: null,
    mk,
    rpId: () => 'archive-note',
    rpPop: () => mk('div', 'rpop'),
    rpBtn: (cls, text) => mk('button', cls, text),
    wsT: k => k,
    wsTn: k => k,
    gIcon: name => { const s = mk('svg', 'i'); s.setAttribute('data-icon', name); return s; },
    luIcon: name => { const s = mk('svg', 'i'); s.setAttribute('data-icon', name); return s; },
    permSeg: () => ({ set: () => {} }),
    permLevels: () => [],
    permWithAuto: (harness, levels) => levels || [],
    permState: () => {},
    permCur: () => '',
    permMap: () => {},
    permFullDrop: () => {},
    permPreflight: () => {},
    permRefused: () => false,
    dashboardControlSupported: () => false,
    leadModes: () => [],
    leadChoices: () => {},
    leadDraw: () => {},
    leadFetch: () => {},
    tkFetch: () => {},
    archErr: (a, st, s) => s || 'HTTP ' + st,
    rp,
    rpLive: () => true,
    railPopBtn: () => opener,
    railPopClose: restore => { closedPop++; popCloses.push(restore); },
    railPopPlace: () => {},
    railMarks: () => {},
    railArchiveTarget: (id, st, inRow) => {
      const child = !!(st && st.is_child);
      const hidden = !child && !!(st && st.hidden);
      return {
        dm: { rid: id, section: hidden ? 'arch' : 'active', hosted: !!(st && st.lead), child },
        name: (st && (st.label || st.id)) || id,
        child,
        reason: child ? 'js.rail.archive.child' : '',
        busy: false
      };
    },
    railToggleArchive: (dm, name) => archiveToggles.push({ dm, name }),
    requestRailClose: (id, targetOpener, eligible) => closeRequests.push({ id, opener: targetOpener, eligible }),
    stopNeedsHold: new Set(),
    leadRows: () => ({
      model: { focus: () => {} },
      effort: {},
      picker: { close: () => {}, dispose: () => {}, refresh: () => {}, open: () => {} },
      set: () => {},
      own: () => {},
      inline: () => {},
      disable: () => {}
    }),
    leadGone: st => !st || st.status === 'closed',
    leadErr: (st, s) => s || 'HTTP ' + st,
    toast: msg => toasts.push(msg),
    railPost: (route, body, done) => {
      posts.push({ route, body });
      if (body.safe_only) {
        done(409, {}, 'session no longer safe to stop');
        return;
      }
      done(200, { id: 's1', status: 'running', lead: true, can_control: true, process: false, hidden: false, label: 'Lead One' }, '');
    },
    subagentClose: () => { subagentModalCalled++; }
  });
  vm.runInContext(fnSrc, ctx);
  const P = ctx.rpSessMake(true);
  rp.P = { sess: P };

  function findAction(container, key) {
    for (const c of container.children) {
      if (c.tagName === 'BUTTON' && c.textContent.includes(key)) return c;
      if (c.children) {
        const hit = findAction(c, key);
        if (hit) return hit;
      }
    }
    return null;
  }
  // A row menu places the session controls (P.life) in its own column.
  const menuRoot = { children: [P.el, P.life] };

  // 1. Safe stop: moon icon, single click posts immediately without hold or modal.
  P.rid = 's1';
  P.st = { id: 's1', backend: 'claude', status: 'running', lead: true, can_control: true, process: true, safe_stop: true, hidden: false, label: 'Lead One' };
  P.draw();
  assert.equal(findAction(menuRoot, 'js.lead.handoff'), null, 'deprecated handoff button is omitted from session menu');
  const stopBtn = findAction(menuRoot, 'js.lead.stop');
  assert(stopBtn, 'stop button exists');
  assert.equal(stopBtn.firstChild.getAttribute('data-icon'), 'moon');
  assert.equal(stopBtn.classList.contains('danger'), false);
  assert.equal(stopBtn.classList.contains('d-hold-btn'), false);
  h.fire(stopBtn, 'click');
  assert.equal(posts.length, 1);
  assert.equal(posts[0].route, '/agents/s1/stop');
  assert.equal(posts[0].body.safe_only, true);
  assert.equal(confirmCalled, 0);

  // 2. The refusal overrides the previously safe state immediately and keeps the hold.
  assert.equal(P.st.safe_stop, true);
  assert.equal(closedPop, 0);
  assert.equal(stopBtn.firstChild.getAttribute('data-icon'), 'stop');
  assert.equal(stopBtn.classList.contains('danger'), true);
  assert.equal(stopBtn.classList.contains('d-hold-btn'), true);
  h.fire(stopBtn, 'click');
  assert.equal(posts.length, 1, 'plain click on unsafe stop does not fire');
  h.fire(stopBtn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 1 });
  h.advance(1500);
  h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 50, clientY: 20 });
  assert.equal(posts.length, 2);
  assert.equal(posts[1].route, '/agents/s1/stop');
  assert.deepEqual(Object.keys(posts[1].body), []);
  assert.equal(confirmCalled, 0);

  // 3. Archive (hide/unhide) is immediate on plain click and dispatches with the target preview name.
  const archBtn = findAction(menuRoot, 'js.lead.archive');
  assert(archBtn, 'archive button exists');
  assert.equal(archBtn.classList.contains('d-hold-btn'), false);
  assert.equal(archBtn.classList.contains('archive-child'), false);
  assert.equal(archBtn.getAttribute('title'), null);
  assert.equal(archBtn.getAttribute('aria-describedby'), findClass(archBtn, 'gs').id);
  assert.equal(findClass(archBtn, 'gs').textContent, 'js.lead.archive.note');
  h.fire(archBtn, 'click');
  assert.equal(archiveToggles.length, 1);
  assert.deepEqual(JSON.parse(JSON.stringify(archiveToggles[0].dm)), { rid: 's1', section: 'active', hosted: true, child: false });
  assert.equal(archiveToggles[0].name, 'Lead One');
  assert.equal(posts.length, 2, 'archive does not post through the session action route');
  assert.equal(popCloses.at(-1), true);
  assert.equal(confirmCalled, 0);

  P.st = { id: 's1', backend: 'claude', status: 'running', lead: true, can_control: true, process: false, hidden: true, label: 'Lead One' };
  P.draw();
  assert.equal(archBtn.classList.contains('d-hold-btn'), false);
  assert.equal(archBtn.getAttribute('data-hidden'), 'true');
  assert.equal(archBtn.getAttribute('title'), null);
  assert.equal(findClass(archBtn, 'gs').textContent, 'js.lead.unarchive.note');
  h.fire(archBtn, 'click');
  assert.equal(archiveToggles.length, 2);
  assert.equal(archiveToggles[1].dm.section, 'arch');
  assert.equal(posts.length, 2);

  // 4. Child archive stays visible but disabled with its accessible reason and visible note.
  P.rid = 'child1';
  P.st = { id: 'child1', backend: 'claude', status: 'running', lead: false, can_control: true, process: true, is_child: true, hidden: false, label: 'Worker' };
  P.draw();
  const childArch = findAction(menuRoot, 'js.lead.archive');
  assert(childArch, 'child archive button remains visible');
  assert.equal(childArch.disabled, true);
  assert.equal(childArch.classList.contains('archive-child'), true);
  assert.equal(childArch.getAttribute('title'), null);
  assert.equal(childArch.getAttribute('aria-describedby'), findClass(childArch, 'gs').id);
  assert.equal(findClass(childArch, 'gs').textContent, 'js.rail.archive.child');
  assert.equal(findClass(childArch, 'gs').hidden, false);
  h.fire(childArch, 'click');
  assert.equal(archiveToggles.length, 2, 'disabled child archive cannot dispatch');

  // 5. Close is a plain click through requestRailClose, never a hold or direct close.
  const closeBtn = findAction(menuRoot, 'js.rail.close.accept');
  assert(closeBtn, 'close button exists');
  assert.equal(closeBtn.classList.contains('d-hold-btn'), false);
  h.fire(closeBtn, 'click');
  assert.equal(closeRequests.length, 1);
  assert.equal(closeRequests[0].id, 'child1');
  assert.equal(closeRequests[0].opener, opener);
  assert.equal(typeof closeRequests[0].eligible, 'function');
  assert.equal(closeRequests[0].eligible('child1'), true);
  assert.equal(closeRequests[0].eligible('other'), false);
  assert.equal(posts.length, 2);
  assert.equal(subagentModalCalled, 0);
  assert.equal(confirmCalled, 0);
  assert.equal(popCloses.at(-1), false);

  // Hold button markup and accessible ready state remain only on the unsafe stop control.
  const restartBtn = findAction(menuRoot, 'js.lead.restart');
  assert(restartBtn, 'restart button exists');
  assert.equal(findClass(restartBtn, 'gs-idle'), null, 'non-hold restart keeps plain .gs');
  assert.equal(findClass(restartBtn, 'gs-ready'), null, 'non-hold restart has no .gs-ready');
  assert.equal(findClass(closeBtn, 'gs-idle'), null, 'close is no longer a hold control');
  assert.equal(findClass(childArch, 'gs-idle'), null, 'archive is no longer a hold control');
  const stopIdle = findClass(stopBtn, 'gs-idle');
  const stopReady = findClass(stopBtn, 'gs-ready');
  assert(stopIdle && stopReady, 'unsafe stop hold has .gs-idle and .gs-ready');
  assert.equal(stopReady.textContent, 'js.hold.release');
  assert.equal(stopIdle.getAttribute('aria-hidden'), null);
  assert.equal(stopReady.getAttribute('aria-hidden'), 'true');
  h.fire(stopBtn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 3 });
  h.advance(1500);
  assert.equal(stopBtn.classList.contains('d-hold-ready'), true);
  assert.equal(stopIdle.getAttribute('aria-hidden'), 'true');
  assert.equal(stopReady.getAttribute('aria-hidden'), null);
  h.fire(h.window, 'pointermove', { pointerId: 3, clientX: 500, clientY: 500 });
  assert.equal(stopBtn.classList.contains('d-hold-ready'), false);
  assert.equal(stopIdle.getAttribute('aria-hidden'), null);
  assert.equal(stopReady.getAttribute('aria-hidden'), 'true');

  // CSS stacks .gs-idle/.gs-ready in the same 1/1 grid cell so height never shrinks on armed state.
  const railCss = readAssetSource('wsdashboard', 'dashboard.css');
  assert.match(railCss, /\.rpop\s+\.spact\s+\.gs\s*\{[^}]*display:\s*grid/);
  assert.match(railCss, /\.rpop\s+\.spact\s+\.gs\s*>\s*\.gs-idle,\s*\.rpop\s+\.spact\s+\.gs\s*>\s*\.gs-ready\s*\{[^}]*grid-area:\s*1\s*\/\s*1/);
});

test('rail archive/close lifecycle dispatch keeps archive immediate, routes trash and drag delete through close, and preserves stop holds', async () => {
  const railSrc = readAssetSource('wsdashboard', 'rail.js');
  const popSrc = readAssetSource('wsdashboard', 'dashboard-rail-popover-actions.js');
  const intSrc = readAssetSource('wsdashboard', 'dashboard-rail-interactions.js');

  function matchesSimple(el, part) {
    if (!el || el.nodeType !== 1) return false;
    let rest = part.trim();
    const nots = [...rest.matchAll(/:not\(([^)]*)\)/g)].map(m => m[1]);
    rest = rest.replace(/:not\([^)]*\)/g, '');
    for (const bad of nots) if (matchesSimple(el, bad)) return false;
    const idm = rest.match(/#([\w-]+)/);
    if (idm) {
      if (el.getAttribute('id') !== idm[1]) return false;
      rest = rest.replace(/#[\w-]+/g, '');
    }
    const tagm = rest.match(/^[a-zA-Z][\w-]*/);
    if (tagm) {
      if (el.tagName !== tagm[0].toUpperCase()) return false;
      rest = rest.replace(/^[a-zA-Z][\w-]*/, '');
    }
    for (const m of rest.matchAll(/\.([\w-]+)/g)) if (!el.classList.contains(m[1])) return false;
    rest = rest.replace(/\.[\w-]+/g, '');
    for (const m of rest.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)) {
      if (!el.hasAttribute(m[1])) return false;
      if (m[2] !== undefined && el.getAttribute(m[1]) !== m[2]) return false;
    }
    return true;
  }
  function makeEl(tag, cls = '', text = '') {
    const classes = new Set(cls.split(/\s+/).filter(Boolean));
    const attrs = {};
    const props = {};
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      parentNode: null,
      children: [],
      hidden: false,
      disabled: false,
      isConnected: true,
      _text: text,
      get className() { return [...classes].join(' '); },
      set className(v) { classes.clear(); String(v).split(/\s+/).filter(Boolean).forEach(c => classes.add(c)); },
      classList: {
        add(...xs) { xs.forEach(x => classes.add(x)); },
        remove(...xs) { xs.forEach(x => classes.delete(x)); },
        toggle(x, on) { const next = on === undefined ? !classes.has(x) : !!on; if (next) classes.add(x); else classes.delete(x); return next; },
        contains(x) { return classes.has(x); }
      },
      style: {
        setProperty(k, v) { props[k] = String(v); },
        removeProperty(k) { delete props[k]; },
        getPropertyValue(k) { return props[k] || ''; }
      },
      setAttribute(k, v) { attrs[k] = String(v); if (k === 'hidden') this.hidden = true; },
      getAttribute(k) { return k in attrs ? attrs[k] : null; },
      removeAttribute(k) { delete attrs[k]; if (k === 'hidden') this.hidden = false; },
      hasAttribute(k) { return k in attrs; },
      appendChild(child) { child.parentNode = this; this.children.push(child); return child; },
      remove() {
        if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this);
        this.parentNode = null;
        this.isConnected = false;
      },
      contains(other) { for (let c = other; c; c = c.parentNode) if (c === this) return true; return false; },
      get textContent() { return this.children.length ? this.children.map(c => c.textContent).join('') : this._text; },
      set textContent(v) { this.children = []; this._text = String(v); },
      get firstChild() { return this.children[0] || null; },
      matches(sel) {
        return String(sel).split(',').some(part => {
          const tokens = part.trim().split(/\s+/);
          if (!matchesSimple(this, tokens[tokens.length - 1])) return false;
          let cur = this.parentNode;
          for (let i = tokens.length - 2; i >= 0; i--) {
            while (cur && !matchesSimple(cur, tokens[i])) cur = cur.parentNode;
            if (!cur) return false;
            cur = cur.parentNode;
          }
          return true;
        });
      },
      closest(sel) {
        for (let cur = this; cur; cur = cur.parentNode) if (cur.matches && cur.matches(sel)) return cur;
        return null;
      },
      querySelectorAll(sel) {
        const out = [];
        const visit = node => {
          for (const c of node.children || []) {
            if (c.matches(sel)) out.push(c);
            visit(c);
          }
        };
        visit(this);
        return out;
      },
      querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
      getBoundingClientRect() { return this._rect || { left: 0, top: 0, right: 100, bottom: 30, width: 100, height: 30 }; }
    };
    return el;
  }

  const doc = {
    body: makeEl('body'),
    readyState: 'loading',
    addEventListener() {},
    removeEventListener() {},
    createElement: tag => makeEl(tag),
    querySelector(sel) { return doc.body.querySelector(sel); },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel); },
    elementFromPoint() { return null; }
  };
  const railEl = makeEl('div', 'rail');
  railEl.setAttribute('id', 'r-rail');
  doc.body.appendChild(railEl);
  const root = makeEl('html', '');
  root.setAttribute('data-sysopen', '');
  root.setAttribute('data-can-control', '');
  const head = makeEl('div', 'r-head');
  const rws = railEl.appendChild(makeEl('div', 'rws'));
  rws.setAttribute('data-ws', '/w');
  const rwt = rws.appendChild(makeEl('div', 'rwt'));
  rwt.setAttribute('data-g', '/w/wt');
  const sessions = rwt.appendChild(makeEl('div', 'rsessions'));
  const row = sessions.appendChild(makeEl('div', 'rs hosted-row'));
  row.setAttribute('data-rid', 'lead1');
  const grip = row.appendChild(makeEl('span', 'drgrip'));
  grip.setAttribute('data-host', '1');
  grip.setAttribute('data-proc', '1');
  const ren = row.appendChild(makeEl('button', 'drren'));
  ren.setAttribute('data-label', 'Full Lead Label');
  const link = row.appendChild(makeEl('a', 'rl'));
  link.setAttribute('href', '/s/lead1');
  const drarch = row.appendChild(makeEl('button', 'drarch'));
  drarch.setAttribute('data-act', 'hide');
  const secondRow = sessions.appendChild(makeEl('div', 'rs hosted-row'));
  secondRow.setAttribute('data-rid', 'lead2');
  const secondGrip = secondRow.appendChild(makeEl('span', 'drgrip'));
  secondGrip.setAttribute('data-host', '1');
  const secondRen = secondRow.appendChild(makeEl('button', 'drren'));
  secondRen.setAttribute('data-label', 'Second Lead');
  secondRow.appendChild(makeEl('a', 'rl'));
  const secondArch = secondRow.appendChild(makeEl('button', 'drarch'));
  secondArch.setAttribute('data-act', 'hide');
  const archFold = rwt.appendChild(makeEl('button', 'rfh'));
  archFold.setAttribute('data-k', 'arch');
  archFold._rect = { left: 0, top: 0, right: 50, bottom: 20, width: 50, height: 20 };
  const delFold = rwt.appendChild(makeEl('button', 'rfh'));
  delFold.setAttribute('data-k', 'del');
  delFold._rect = { left: 60, top: 0, right: 110, bottom: 20, width: 50, height: 20 };
  const renderedArch = rws.appendChild(makeEl('div', 'rended'));
  renderedArch.setAttribute('data-k', 'arch');
  const renderedDel = rws.appendChild(makeEl('div', 'rended'));
  renderedDel.setAttribute('data-k', 'del');
  function archivedRow(id, label) {
    const r = renderedArch.appendChild(makeEl('div', 'rs ended stopped archived hosted-row'));
    r.setAttribute('data-rid', id);
    const g = r.appendChild(makeEl('span', 'drgrip'));
    g.setAttribute('data-host', '1');
    const n = r.appendChild(makeEl('button', 'drren'));
    n.setAttribute('data-label', label);
    r.appendChild(makeEl('a', 'rl'));
    const trash = r.appendChild(makeEl('button', 'd-rarchive-trash'));
    return { r, trash, label };
  }
  const old1 = archivedRow('old1', 'Old One');
  const old2 = archivedRow('old2', 'Old Two');

  const toasts = [];
  const posts = [];
  const closeRequests = [];
  const popCloses = [];
  let activePopBtn = drarch;
  let closeGate = null;
  const window = {};
  const ctxObj = {
    window,
    document: doc,
    doc,
    root,
    railEl,
    head,
    q: (sel, el) => (el || doc).querySelectorAll(sel),
    region: sel => sel === 'rail' ? railEl : sel === 'head' ? head : null,
    CSS: { escape: s => String(s).replace(/["\\]/g, '\\$&') },
    wsT: (k, ...args) => args.length ? k + '(' + args.join(',') + ')' : k,
    leadErr: (st, s) => s || 'HTTP ' + st,
    toast: msg => toasts.push(msg),
    railMarks: () => {},
    railPopBtn: () => activePopBtn,
    railPopClose: restore => popCloses.push(restore),
    railBtn: makeEl('button', 'railbtn'),
    railName: r => (r && r.querySelector('.drren') && r.querySelector('.drren').getAttribute('data-label')) || (r && r.getAttribute('data-rid')) || '',
    railCloseRow: id => railEl.querySelectorAll('.rs').find(r => r.getAttribute('data-rid') === id) || null,
    railPost: (route, body, done, timeout) => posts.push({ route, body, done, timeout }),
    railExecLife: null,
    requestRailClose: (id, opener, eligible) => {
      const call = { id, opener, eligible };
      if (closeGate) {
        const promise = new Promise(resolve => { call.resolve = resolve; });
        closeGate.push(call);
        closeRequests.push(call);
        return promise;
      }
      closeRequests.push(call);
      return Promise.resolve();
    },
    rp: { P: null, kind: '', ws: '', btn: null },
    framed: false,
    shParentDoc: () => doc,
    shell: false,
    shOn: null,
    subagentClosing: {},
    stopNeedsHold: new Set(),
    leadActions: new Set(),
    lifeBusy: {},
    archBusy: '',
    stopBusy: '',
    lead: { st: null },
    rid: '',
    leadEpoch: 0,
    hostedPage: false,
    handedPage: false,
    leadFetch: () => {},
    connect: () => {},
    leadDraw: () => {},
    sessionCurrent: () => () => true,
    setTimeout: () => 0,
    clearTimeout: () => {},
    CustomEvent: function (type, opts) { this.type = type; this.detail = opts && opts.detail; }
  };
  const ctx = vm.createContext(ctxObj);
  vm.runInContext(railSrc, ctx);
  const WsRail = window.WsRail;
  assert.ok(WsRail && WsRail.lifecycleDrop && WsRail.lifecycleEligibility && WsRail.rowMeta);
  ctx.WsRail = WsRail;
  const popStart = popSrc.indexOf('  var stopBusy = "";');
  const popEnd = popSrc.indexOf('  // railForget takes');
  assert.ok(popStart >= 0 && popEnd > popStart, 'popover archive block exists');
  vm.runInContext(popSrc.slice(popStart, popEnd), ctx);
  const intStart = intSrc.indexOf('  var RD_SLOP = 5');
  const intEnd = intSrc.indexOf('  function rdDrop(item, z)');
  assert.ok(intStart >= 0 && intEnd > intStart, 'interaction lifecycle block exists');
  vm.runInContext(intSrc.slice(intStart, intEnd), ctx);

  // Source-level guard: only the unsafe stop retains a hold delegate; archived trash is a plain button.
  assert.match(intSrc, /WsHoldConfirm\.delegate\(railEl,\s*"\.drstop"/);
  assert.doesNotMatch(intSrc, /delegate\(railEl,\s*"\.d-rarchive-trash"/);

  // Real railArchiveTarget reads the current hosted row label and refuses children clearly.
  activePopBtn = drarch;
  let target = ctx.railArchiveTarget('lead1', { id: 'lead1', label: 'State Label', lead: true, can_control: true, hidden: false }, true);
  assert.equal(target.name, 'Full Lead Label');
  assert.equal(target.child, false);
  assert.equal(target.reason, '');
  assert.equal(target.busy, false);
  assert.equal(target.dm.rid, 'lead1');
  assert.equal(target.dm.section, 'active');
  assert.equal(target.dm.hosted, true);
  target = ctx.railArchiveTarget('lead1', { id: 'lead1', label: 'State Label', lead: true, can_control: true, hidden: false, is_child: true }, true);
  assert.equal(target.child, true);
  assert.equal(target.reason, 'js.rail.archive.child');
  target = ctx.railArchiveTarget('lead1', { id: 'lead1', label: 'State Label', lead: false, can_control: true, hidden: false }, true);
  assert.equal(target.reason, 'js.rail.drag.hosted');

  // Archive is immediate through railExecLife with busy controls and success toast.
  ctx.railArchive(drarch);
  assert.equal(posts.length, 1);
  assert.equal(posts[0].route, '/agents/lead1/hide');
  assert.deepEqual(JSON.parse(JSON.stringify(posts[0].body)), {});
  assert.equal(posts[0].timeout, 30000);
  assert.equal(drarch.disabled, false);
  assert.equal(drarch.getAttribute('aria-disabled'), 'true');
  assert.equal(drarch.getAttribute('aria-busy'), 'true');
  assert.equal(drarch.classList.contains('busy'), true);
  assert.equal(secondArch.disabled, true);
  assert.equal(closeRequests.length, 0);
  posts[0].done(200, { id: 'lead1' }, '');
  assert.deepEqual(toasts, ['js.rail.archive.success(Full Lead Label)']);
  assert.equal(drarch.getAttribute('aria-disabled'), null);
  assert.equal(drarch.classList.contains('busy'), false);
  assert.equal(secondArch.disabled, false);
  ctx.railArchive(drarch);
  posts[1].done(409, {}, '');
  assert.equal(toasts.at(-1), 'js.rail.archive.busy');
  ctx.railArchive(drarch);
  posts[2].done(500, {}, '');
  assert.equal(toasts.at(-1), 'js.rail.archive.failed');
  const postCountBeforeDrag = posts.length;

  // Drag over archive fold previews Archive (hide) and its target, then archives immediately.
  const d = { item: row, labels: undefined, noop: false, life: null, x: 5, y: 10 };
  ctx.rdRowOrLife(d, archFold, 5, 10, { top: 0, bottom: 100 });
  assert.equal(d.life.action, 'archive');
  assert.equal(d.life.targetSection, 'arch');
  assert.equal(d.life.sourceSection, 'active');
  assert.equal('risks' in d.life, false);
  assert.equal(archFold.classList.contains('d-rdrop-arch'), true);
  let hint = doc.body.querySelector('.drhint');
  assert.ok(hint, '.drhint created');
  assert.equal(hint.getAttribute('data-life'), 'arch');
  assert.equal(hint.style.getPropertyValue('--hint-x'), '19px');
  assert.equal(hint.style.getPropertyValue('--hint-y'), '26px');
  assert.match(hint.textContent, /js\.rail\.archive\.preview\(Full Lead Label\)/);
  ctx.rdDropLife(row, d.life);
  assert.equal(posts.length, postCountBeforeDrag + 1);
  assert.equal(posts.at(-1).route, '/agents/lead1/hide');
  assert.equal(closeRequests.length, 0);
  posts.at(-1).done(200, { id: 'lead1' }, '');

  // Drag over delete fold previews permanent Close and carries sourceSection in its plan.
  const deletePlan = WsRail.lifecycleDrop(WsRail.rowMeta(row), { section: 'del', groupKey: WsRail.groupKey(delFold) }, { canControl: true });
  assert.deepEqual(JSON.parse(JSON.stringify(deletePlan)), { action: 'delete', rid: 'lead1', targetSection: 'del' });
  const d2 = { item: row, labels: undefined, noop: false, life: null, x: 70, y: 10 };
  ctx.rdRowOrLife(d2, delFold, 70, 10, { top: 0, bottom: 100 });
  assert.deepEqual(JSON.parse(JSON.stringify(d2.life)), { action: 'delete', rid: 'lead1', targetSection: 'del', sourceSection: 'active' });
  assert.equal(delFold.classList.contains('d-rdrop-del'), true);
  hint = doc.body.querySelector('.drhint');
  assert.equal(hint.getAttribute('data-life'), 'del');
  assert.match(hint.textContent, /js\.rail\.close\.preview\(Full Lead Label\)/);
  const postsBeforeDelete = posts.length;
  ctx.rdDropLife(row, d2.life);
  assert.equal(closeRequests.length, 1);
  assert.equal(closeRequests[0].id, 'lead1');
  assert.equal(closeRequests[0].opener, link);
  assert.equal(typeof closeRequests[0].eligible, 'function');
  assert.equal(posts.length, postsBeforeDelete, 'drag delete does not post the legacy close itself');
  assert.equal(closeRequests[0].eligible('lead1'), true);
  renderedDel.appendChild(row);
  assert.equal(closeRequests[0].eligible('lead1'), false, 'eligibility refuses a row already in deleted section');
  row.remove();
  sessions.appendChild(row);

  // Archived trash is a plain click that opens the shared close modal with a focusable active control.
  closeGate = [];
  root.setAttribute('data-sysopen', '');
  root.setAttribute('data-can-control', '');
  const beforeTrashClose = closeRequests.length;
  const pending = ctx.railArchiveClose(old1.trash);
  assert.equal(closeRequests.length, beforeTrashClose + 1);
  const trashCall = closeRequests.at(-1);
  assert.equal(trashCall.id, 'old1');
  assert.equal(trashCall.opener, old1.trash);
  assert.equal(trashCall.eligible('old1'), true);
  assert.equal(old1.trash.disabled, false, 'active trash stays focusable while pending');
  assert.equal(old1.trash.getAttribute('aria-disabled'), 'true');
  assert.equal(old2.trash.disabled, true, 'other trash is disabled while pending');
  assert.equal(old1.trash.classList.contains('d-hold-btn'), false);
  root.removeAttribute('data-can-control');
  assert.equal(trashCall.eligible('old1'), false);
  root.setAttribute('data-can-control', '');
  trashCall.resolve();
  await pending;
  assert.equal(old1.trash.getAttribute('aria-disabled'), null);
  assert.equal(old2.trash.disabled, false);
});

test('radial hold ::before fills inherit button border-radius without scale(>1) or negative inset overshoot', () => {
  function cssRuleBody(src, selector) {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\s+/g, '\\s+');
    const m = src.match(new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^}]*)\\}`));
    assert.ok(m, `missing CSS rule ${selector}`);
    return m[1];
  }
  function assertNoOvershoot(body, label) {
    assert.doesNotMatch(body, /inset:\s*-/, `${label} must not use negative inset`);
    assert.doesNotMatch(body, /border-radius:\s*50%/, `${label} must not use border-radius: 50%`);
    for (const m of body.matchAll(/scale\(\s*([0-9.]+)\s*\)/g)) {
      assert.ok(Number(m[1]) <= 1, `${label} must not scale > 1 (got scale(${m[1]}))`);
    }
  }

  const ucmdCss = readAssetSource('wsdashboard', 'dashboard-composer-ucmd.css');
  // The popover's radial hold scales inside the button's own rounded box:
  // no clip-path circle, negative inset, 50% radius, or scale(>1).
  for (const sel of ['.ucmd-ibtn.is-hold', '.uc-tbtn.is-hold']) {
    const before = cssRuleBody(ucmdCss, sel + '::before');
    assert.match(before, /inset:\s*0\s*;/);
    assert.match(before, /border-radius:\s*inherit\s*;/);
    assert.match(before, /transform-origin:\s*center\s*;/);
    assert.match(before, /transform:\s*scale\(0\)\s*;/);
    assert.doesNotMatch(before, /clip-path:\s*circle\(/);
    assertNoOvershoot(before, sel + '::before');
    const active = cssRuleBody(ucmdCss, sel + '.d-hold-active::before');
    assert.match(active, /transform:\s*scale\(1\)\s*;/);
    assert.doesNotMatch(active, /clip-path:\s*circle\(/);
    assertNoOvershoot(active, sel + '.d-hold-active::before');
    const ready = cssRuleBody(ucmdCss, sel + '.d-hold-ready::before');
    assert.match(ready, /transform:\s*scale\(1\)\s*;/);
    assert.doesNotMatch(ready, /clip-path:\s*circle\(/);
    assertNoOvershoot(ready, sel + '.d-hold-ready::before');
  }

  const companionCss = readAssetSource('wsdashboard', 'dashboard-settings-companion.css');
  const companionRadial = cssRuleBody(companionCss, '.cs-panel .d-hold-btn[data-hold-mode="radial"]::before');
  assert.match(companionRadial, /inset:\s*0\s*;/);
  assert.match(companionRadial, /border-radius:\s*inherit\s*;/);
  assert.match(companionRadial, /transform:\s*scale\(0\)\s*;/);
  assert.doesNotMatch(companionRadial, /border-radius:\s*50%/);
  assert.doesNotMatch(companionRadial, /scale\(1\.4\)|scale\(1\.2\)/);
  const companionReady = cssRuleBody(companionCss, '.cs-panel .d-hold-btn[data-hold-mode="radial"].d-hold-ready::before');
  assert.match(companionReady, /transform:\s*scale\(1\)\s*;/);
  assert.doesNotMatch(companionReady, /scale\(1\.4\)|scale\(1\.2\)/);
  const companionRadialKf = companionCss.match(/@keyframes\s+cs-hold-radial\s*\{([^}]*)\}/);
  assert.ok(companionRadialKf, 'missing @keyframes cs-hold-radial');
  assert.match(companionRadialKf[1], /transform:\s*scale\(1\)\s*;/);
  assert.doesNotMatch(companionRadialKf[1], /scale\(1\.4\)|scale\(1\.2\)/);
  const companionReducedCss = companionCss.slice(companionCss.indexOf('@media (prefers-reduced-motion: reduce)'));
  const companionReduced = companionReducedCss.match(/\.cs-panel \.d-hold-btn\[data-hold-mode="radial"\]\.d-hold-active::before\s*\{([^}]*)\}/);
  assert.ok(companionReduced, 'missing reduced-motion radial hold rule');
  assert.match(companionReduced[1], /transform:\s*scale\(1\)\s*;/);
  assert.doesNotMatch(companionReduced[1], /scale\(1\.4\)|scale\(1\.2\)/);

  const railCss = readAssetSource('wsdashboard', 'dashboard.css');
  const railBefore = cssRuleBody(railCss, '.rail .drstop.d-stop-unsafe::before');
  assert.match(railBefore, /inset:\s*0\s*;/);
  assert.match(railBefore, /border-radius:\s*inherit\s*;/);
  assertNoOvershoot(railBefore, '.rail .drstop.d-stop-unsafe::before');
  const railReady = cssRuleBody(railCss, '.rail .drstop.d-stop-unsafe.d-hold-ready::before');
  assertNoOvershoot(railReady, '.rail .drstop.d-stop-unsafe.d-hold-ready::before');
  const radialKf = railCss.match(/@keyframes\s+d-hold-radial\s*\{([^}]*\{[^}]*\}[^}]*\{[^}]*\}[^}]*)\}/);
  assert.ok(radialKf, 'missing @keyframes d-hold-radial');
  assertNoOvershoot(radialKf[1], '@keyframes d-hold-radial');

  const acctCss = readAssetSource('wsdashboard', 'dashboard-settings-account.css');
  const acctBefore = cssRuleBody(acctCss, '.account-icon.d-hold-btn::before');
  assert.match(acctBefore, /inset:\s*0\s*;/);
  assert.match(acctBefore, /border-radius:\s*inherit\s*;/);
  assertNoOvershoot(acctBefore, '.account-icon.d-hold-btn::before');
  const acctReady = cssRuleBody(acctCss, '.account-icon.d-hold-ready::before');
  assertNoOvershoot(acctReady, '.account-icon.d-hold-ready::before');
});


test('sync cancellation suppresses only the canceled pointer gesture', () => {
  for (const exit of ['inside', 'outside', 'cancel', 'no-click', 'key', 'idle']) {
    const h = makeHarness(), btn = h.makeEl('button');
    let hold = true, confirms = 0;
    const ctrl = h.api.attach(btn, { shouldHold: () => hold, onConfirm: () => confirms++ });
    if (exit === 'key') h.fire(btn, 'keydown', { key: ' ' });
    else if (exit !== 'idle') h.fire(btn, 'pointerdown', { pointerId: 1 });
    hold = false;
    ctrl.sync();
    h.advance(200); // Suppression must survive arbitrarily long before release.
    if (exit === 'key') h.fire(h.window, 'keyup', { key: ' ' });
    else if (exit === 'cancel') h.fire(h.window, 'pointercancel', { pointerId: 1 });
    else if (exit !== 'idle') {
      h.fire(h.window, 'pointerup', { pointerId: 2, clientX: 50, clientY: 20 });
      h.fire(h.window, 'pointerup', { pointerId: 1, clientX: exit === 'outside' ? 500 : 50, clientY: 20 });
    }
    if (exit === 'inside') {
      h.fire(btn, 'click');
      assert.equal(confirms, 0, 'trailing browser click is suppressed');
    }
    if (exit === 'no-click') h.fire(btn, 'pointerdown', { pointerId: 3 });
    h.fire(btn, 'click');
    assert.equal(confirms, 1, exit + ': fresh click is allowed');
    assert.equal(btn.getAttribute('data-hold-state'), null);
  }
});


test('secondary pointerdown preserves the sync-canceled primary gesture', () => {
  for (const target of ['window', 'button']) {
    const h = makeHarness(), btn = h.makeEl('button');
    let hold = true, confirms = 0;
    const ctrl = h.api.attach(btn, { shouldHold: () => hold, onConfirm: () => confirms++ });
    h.fire(btn, 'pointerdown', { pointerId: 1, isPrimary: true });
    hold = false;
    ctrl.sync();
    h.fire(h.window, 'pointerdown', { pointerId: 2, isPrimary: false });
    if (target === 'button') h.fire(btn, 'pointerdown', { pointerId: 2, isPrimary: false });
    h.fire(h.window, 'pointerup', { pointerId: 2, clientX: 50, clientY: 20 });
    h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 50, clientY: 20 });
    h.fire(btn, 'click');
    assert.equal(confirms, 0, target + ': primary trailing click stays suppressed');
    h.fire(btn, 'pointerdown', { pointerId: 3, isPrimary: true });
    h.fire(h.window, 'pointerup', { pointerId: 3, clientX: 50, clientY: 20 });
    h.fire(btn, 'click');
    assert.equal(confirms, 1, 'fresh primary gesture remains usable');
  }
});

test('hold sets d-holding on .vgroup and prefers nested .vrow over .vgroup', () => {
  const h = makeHarness();
  const group = h.makeEl('section', 'vgroup');
  const head = group.appendChild(h.makeEl('div', 'vg-head'));
  const delBtn = head.appendChild(h.makeEl('button', 'vg-act'));
  const vrow = group.appendChild(h.makeEl('div', 'vrow'));
  const returnBtn = vrow.appendChild(h.makeEl('button', 'holdbtn'));
  let delConfirms = 0;

  h.api.attach(delBtn, { mode: 'radial', duration: 1000, onConfirm: () => delConfirms++ });
  h.api.attach(returnBtn, { mode: 'radial', duration: 600 });

  h.fire(delBtn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 1 });
  assert.equal(group.classList.contains('d-holding'), true);
  assert.equal(delBtn.style.getPropertyValue('--d-hold-dur'), '1000ms');
  h.advance(1000);
  h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 50, clientY: 20 });
  assert.equal(delConfirms, 1);
  assert.equal(group.classList.contains('d-holding'), false);

  h.fire(returnBtn, 'pointerdown', { button: 0, isPrimary: true, pointerId: 2 });
  assert.equal(vrow.classList.contains('d-holding'), true);
  assert.equal(group.classList.contains('d-holding'), false);
  h.fire(h.window, 'pointercancel', { pointerId: 2 });
  assert.equal(vrow.classList.contains('d-holding'), false);
});
