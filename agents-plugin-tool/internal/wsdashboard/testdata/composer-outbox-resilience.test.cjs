const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const source = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');
const section = source.match(/\n  \/\/ --- outbox [^]*?\n  function outboxSync\([^]*?\n  \}\n/)[0];

function fixture() {
  function el() {
    const node = { children: [], parentNode: null, attrs: {}, className: '',
      setAttribute(k, v) { this.attrs[k] = v; }, getAttribute(k) { return this.attrs[k]; },
      appendChild(child) { return this.insertBefore(child, null); },
      insertBefore(child, before) { if (child.parentNode) child.parentNode.removeChild(child); const i = this.children.indexOf(before); this.children.splice(i < 0 ? this.children.length : i, 0, child); child.parentNode = this; return child; },
      removeChild(child) { this.children.splice(this.children.indexOf(child), 1); child.parentNode = null; },
      addEventListener() {}, classList: { contains: name => node.className.split(' ').includes(name) } };
    Object.defineProperty(node, 'firstChild', { get() { return this.children[0]; } });
    return node;
  }
  let live = el(), user = '', now = 0, nextTimer = 0;
  const timers = new Map(), released = [];
  const context = vm.createContext({
    doc: { createElement: el, querySelector: s => s === '#r-convlive .clive' ? live : null },
    q: () => user ? [{ getAttribute: () => user }] : [],
    ctext: { value: '', closest: () => null }, imgs: [], imgTrash: {}, imgSeq: 0,
    textFiles: [], binFiles: [], txtSeq: 0, binSeq: 0,
    Date: { now: () => now }, Math, setTimeout: (fn, ms) => { const id = ++nextTimer; timers.set(id, { fn, at: now + ms }); return id; },
    clearTimeout: id => timers.delete(id), release: p => released.push(p),
    saveDraft: () => Promise.resolve(true), followConvo() {}, boardFlushViewed() {}, cancelComposerFlush() {}, pumpComposerFlush() {}, chipList: () => [], topicNotes: () => [],
    wsT: x => x, boardOwn: {}, draftDetached: false, noteWarn() {}, window: {}, preRouterEligible: () => false,
  });
  vm.runInContext(section + readAssetSource('wsdashboard', 'dashboard-composer-outbox-bubble.js'), context);
  function message() { return { body: {}, pics: [], own: [], user, back: { text: 'hello' }, row: el() }; }
  return { context, el, message, released, get live() { return live; }, replaceLive() { live = el(); },
    setUser(value) { user = value; }, advance(ms) { now += ms; for (const [id, timer] of [...timers]) if (timer.at <= now) { timers.delete(id); timer.fn(); } }, timers };
}

test('optimistic acknowledgement expires without another render', () => {
  const f = fixture(), m = f.message(); m.pics.push({ n: 1 }); f.context.outbox.push(m);
  f.context.outboxAcked(m, 'held');
  assert.equal(f.live.children.length, 1);
  f.advance(29999); assert.equal(f.live.children.length, 1);
  f.advance(1); assert.equal(f.live.children.length, 0); assert.equal(f.context.outbox.length, 0); assert.equal(f.released.length, 1);
});

test('server render and delivery before acknowledgement prevent a duplicate', () => {
  for (const mode of ['held', 'delivered', 'empty']) {
    const f = fixture(), m = f.message(); m.live = f.live; f.context.outbox.push(m);
    if (mode === 'held') { const held = f.el(); held.className = 'held'; held.setAttribute('data-entry', 'held'); f.live.appendChild(held); }
    if (mode === 'delivered') f.setUser('new-entry');
    if (mode === 'empty') f.replaceLive();
    f.context.outboxAcked(m, 'held');
    assert.equal(f.context.outbox.length, 0, mode);
    assert.equal(f.live.children.length, mode === 'held' ? 1 : 0, mode);
    assert.equal(f.timers.size, 0, mode);
  }
});

test('invalid acknowledgement ids retain an unknown recovery rather than an empty bubble', async () => {
  for (const response of [{}, { id: '' }, { id: '  ' }, { id: 'invalid' }, { id: {} }, { id: 42 }]) {
    const f = fixture(), m = f.message(); m.recoveryState = 'queued'; f.context.outbox.push(m);
    f.context.post = (route, body, done) => done(true, response);
    f.context.showRecoveredDeliveries = () => {};
    f.context.outboxPump();
    await Promise.resolve();
    assert.equal(m.paused, true); assert.equal(m.recoveryState, 'unknown');
    assert.equal(f.live.children.length, 0); assert.equal(f.context.outbox.length, 1);
  }
});

const inputSource = readAssetSource('wsdashboard', 'dashboard-composer-input.js');
const animationSource = readAssetSource('wsdashboard', 'dashboard-animation.js');

function preRouterWatchdogFixture({ preRouter = '1', available = true, liveMode = true, assetsSkewed = false, hasTrigger = true, hasDock = true } = {}) {
  function makeNode(tag) {
    const listeners = new Map();
    const node = {
      tagName: String(tag || 'div').toUpperCase(),
      id: '',
      children: [],
      parentNode: null,
      attrs: {},
      className: '',
      textContent: '',
      hidden: false,
      style: {},
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
      hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
      removeAttribute(k) { delete this.attrs[k]; },
      appendChild(child) { return this.insertBefore(child, null); },
      append(...nodes) { for (const n of nodes) this.appendChild(n); },
      replaceChildren(...nodes) {
        for (const c of this.children.splice(0)) c.parentNode = null;
        this.append(...nodes);
      },
      insertBefore(child, before) {
        if (child.parentNode) child.parentNode.removeChild(child);
        const i = this.children.indexOf(before);
        this.children.splice(i < 0 ? this.children.length : i, 0, child);
        child.parentNode = this;
        return child;
      },
      removeChild(child) {
        const i = this.children.indexOf(child);
        if (i >= 0) this.children.splice(i, 1);
        child.parentNode = null;
      },
      addEventListener(type, fn) {
        const list = listeners.get(type) || [];
        list.push(fn);
        listeners.set(type, list);
      },
      click() {
        for (const fn of (listeners.get('click') || []).slice()) fn({ target: this });
      },
      cloneNode() {
        const copy = makeNode(this.tagName);
        copy.className = this.className;
        copy.attrs = { ...this.attrs };
        return copy;
      },
      querySelector(sel) {
        for (const c of this.children) {
          if (sel === '[data-cancel]' && c.hasAttribute('data-cancel')) return c;
          if (sel === '.ws-spin-blocks' && c.className.split(' ').includes('ws-spin-blocks')) return c;
          const nested = c.querySelector(sel);
          if (nested) return nested;
        }
        return null;
      },
      classList: { contains: name => node.className.split(' ').includes(name) },
    };
    Object.defineProperty(node, 'firstChild', { get() { return this.children[0] || null; } });
    return node;
  }

  const composer = makeNode('div');
  const crow = makeNode('div');
  crow.className = 'crow';
  composer.appendChild(crow);
  const live = makeNode('div');
  const trigger = makeNode('button');
  trigger.id = 'session-controls-trigger';
  if (preRouter !== null) trigger.setAttribute('data-pre-router', preRouter);
  const dock = makeNode('div');
  dock.id = 'erouter-dock';
  const cancelTpl = makeNode('button');
  cancelTpl.setAttribute('data-cancel', '');
  const heldacts = { content: { querySelector: sel => sel === '[data-cancel]' ? cancelTpl : null } };

  let now = 0, nextTimer = 0, availableCalls = 0, routerAvailable = available, triggerPresent = hasTrigger, dockPresent = hasDock;
  const timers = new Map(), requests = [], warnings = [], oks = [], cancelCalls = [];

  const doc = {
    documentElement: makeNode('html'),
    createElement: makeNode,
    getElementById(id) {
      if (id === 'session-controls-trigger') return triggerPresent ? trigger : null;
      if (id === 'erouter-dock') return dockPresent ? dock : null;
      return null;
    },
    querySelector(sel) {
      if (sel === '#r-convlive .clive') return live;
      if (sel === '#heldacts') return heldacts;
      return null;
    },
  };
  const win = {
    CSS: null,
    fetch: true,
    WsCapsules: { skipAttachment: () => -1 },
    addEventListener() {},
  };
  const context = vm.createContext({
    window: win,
    doc,
    document: doc,
    root: doc.documentElement,
    rid: 'lead-1',
    compact: false,
    liveMode,
    assetsSkewed,
    routerStack: {
      available(id) {
        availableCalls++;
        return routerAvailable && id === 'lead-1';
      },
    },
    q: () => [],
    ctext: { value: '', closest: sel => sel === '.crow' ? crow : null, focus() {} },
    chl: null,
    imgs: [],
    imgTrash: {},
    imgSeq: 0,
    textFiles: [],
    binFiles: [],
    txtSeq: 0,
    binSeq: 0,
    Date: { now: () => now },
    Math,
    setTimeout(fn, ms) {
      const id = ++nextTimer;
      timers.set(id, { id, fn, ms, at: now + ms });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame: () => 0,
    cancelAnimationFrame() {},
    fetch(url, init) {
      return new Promise((resolve, reject) => {
        requests.push({
          url,
          headers: init.headers,
          body: JSON.parse(init.body),
          resolve(status, payload) {
            const text = typeof payload === 'string' ? payload : JSON.stringify(payload);
            resolve({ ok: status >= 200 && status < 300, status, text: () => Promise.resolve(text) });
          },
          reject,
        });
      });
    },
    release() {},
    saveDraft: () => Promise.resolve(true),
    followConvo() {},
    boardFlushViewed() {},
    cancelComposerFlush() {},
    pumpComposerFlush() {},
    chipList: () => [],
    topicNotes: () => [],
    wsT: (k, a) => a ? k + ':' + a : k,
    boardOwn: {},
    draftDetached: false,
    noteWarn: s => warnings.push(s),
    noteOk: s => oks.push(s),
    cancelOriginals: () => [],
    trackCancelResponse: fn => fn,
    cancelRestoreBooted: true,
    restoreHeld: () => true,
    queueCancelRestore() {},
    onSessionReset() {},
  });

  vm.runInContext(
    animationSource + '\n' + inputSource + '\n' + section + '\n' + readAssetSource('wsdashboard', 'dashboard-composer-outbox-bubble.js'),
    context,
  );
  // Spy cancelEntry calls while still running the real cancelEntry function.
  const origCancelEntry = context.cancelEntry;
  context.cancelEntry = (id, failed) => {
    cancelCalls.push(id);
    return origCancelEntry(id, failed);
  };

  async function flushMicrotasks() {
    for (let i = 0; i < 6; i++) await Promise.resolve();
  }

  function advance(ms) {
    now += ms;
    for (const [id, timer] of [...timers]) {
      if (timer.at <= now) {
        timers.delete(id);
        timer.fn();
      }
    }
  }

  async function enqueue(body, text = body.text || 'hello') {
    const m = { body, pics: [], tfiles: [], own: [], user: '', back: { text, chips: [], topics: [], mentions: [] } };
    context.outboxAdd(m);
    await flushMicrotasks();
    return m;
  }

  return {
    context,
    composer,
    trigger,
    live,
    timers,
    requests,
    warnings,
    cancelCalls,
    diag: win.WsRouterDiagnostics,
    enqueue,
    advance,
    flushMicrotasks,
    get availableCalls() { return availableCalls; },
    resetAvailableCalls() { availableCalls = 0; },
    setAvailable(v) { routerAvailable = v; },
    setPreRouter(v) {
      if (v === null) trigger.removeAttribute('data-pre-router');
      else trigger.setAttribute('data-pre-router', v);
    },
    setHasTrigger(v) { triggerPresent = v; },
    setHasDock(v) { dockPresent = v; },
    outboxContainer() { return composer.children.find(c => c.className === 'd-outbox') || null; },
  };
}

test('enabled live pre-router send uses single pre-timer eligibility check, 305s watchdog, spinner aria-busy, and X-WS-Router', async () => {
  const f = preRouterWatchdogFixture({ preRouter: '1', available: true, liveMode: true });
  const m = await f.enqueue({
    text: 'cold start question',
    images: [], refs: [], refNums: [], textFiles: [], textFileRefs: [], files: [], fileRefs: [], picks: [], consoles: [],
  });

  // Exactly ONE routerStack.available check before arming timer; reused in post().
  assert.equal(f.availableCalls, 1, 'pre-router eligibility must check routerStack.available only once');
  assert.equal(f.requests.length, 1);
  assert.equal(f.requests[0].headers['X-WS-Router'], '1');
  assert.equal(f.diag.snapshot().sent, 1);

  const activeTimers = [...f.timers.values()];
  assert.equal(activeTimers.length, 1);
  assert.equal(activeTimers[0].ms, 305000);

  // Real outbox spinner container keeps aria-busy="true" and cancel button visible past 30s.
  const box = f.outboxContainer();
  assert.ok(box, 'd-outbox container must mount');
  assert.equal(box.getAttribute('aria-busy'), 'true');
  assert.equal(box.hidden, false);
  assert.ok(m.row.querySelector('.ws-spin-blocks'), 'spinner blocks rendered');
  assert.ok(m.row.querySelector('[data-cancel]'), 'logical cancel button rendered');

  // Survives ordinary 30s timeout and stays alive up to 304999ms.
  f.advance(30000);
  assert.equal(m.paused, undefined);
  assert.equal(box.hidden, false);
  assert.equal(box.getAttribute('aria-busy'), 'true');
  f.advance(274999);
  assert.equal(m.paused, undefined);

  // Server responds right before 305000ms with a routed receipt -> cleans up cleanly.
  f.requests[0].resolve(200, { id: '20261223T100000.000000001Z-00000001', routed: true });
  await f.flushMicrotasks();
  assert.equal(f.timers.size, 0);
  assert.equal(f.context.outbox.length, 0);
  assert.equal(box.hidden, true);

  // Unanswered enabled pre-router send pauses as unknown at exactly 305000ms.
  const m2 = await f.enqueue({ text: 'board <wb:topic> query', chips: [{ id: '1', answer: 'a' }] });
  assert.equal(f.requests[1].headers['X-WS-Router'], '1');
  f.advance(304999);
  assert.equal(m2.paused, undefined);
  f.advance(1);
  assert.equal(m2.paused, true);
  assert.equal(m2.recoveryState, 'unknown');
  assert.equal(box.hidden, true);
});

test('logical outboxCancel works during 305s pre-router wait for both held and routed late replies', async () => {
  for (const routed of [false, true]) {
    const f = preRouterWatchdogFixture({ preRouter: '1', available: true, liveMode: true });
    const m = await f.enqueue({ text: 'cancel while pre-routing ' + routed });
    const box = f.outboxContainer();
    assert.equal(box.getAttribute('aria-busy'), 'true');
    assert.equal(box.hidden, false);

    // Advance past 30s (e.g. 120s into cold start), then click logical cancel.
    f.advance(120000);
    assert.equal(m.paused, undefined);
    const cancelBtn = m.row.querySelector('[data-cancel]');
    assert.ok(cancelBtn);
    cancelBtn.click();
    assert.equal(m.cancel, true);
    assert.equal(box.hidden, true);

    const id = '20261223T100000.000000002Z-00000002';
    f.requests[0].resolve(200, routed ? { id, routed: true } : { id, steered: false });
    await f.flushMicrotasks();

    if (routed) {
      assert.deepEqual(f.cancelCalls, [], 'routed reply needs no Lead /cancel');
      assert.equal(f.context.outbox.length, 0);
    } else {
      assert.deepEqual(f.cancelCalls, [id], 'ordinary held reply must trigger /cancel');
      assert.equal(f.requests.length, 2);
      assert.equal(f.requests[1].url, '/s/lead-1/cancel');
      assert.equal(f.live.children.length, 0);
    }
  }
});

test('disabled, toggled, unavailable, non-router commands, and every attachment type stay on 30s watchdog with no X-WS-Router', async () => {
  // 1. Live toggle OFF -> ON -> OFF on the same fixture.
  const toggleF = preRouterWatchdogFixture({ preRouter: '0', available: true, liveMode: true });
  const offMsg = await toggleF.enqueue({ text: 'initially disabled' });
  assert.equal(toggleF.requests[0].headers['X-WS-Router'], undefined);
  assert.equal([...toggleF.timers.values()][0].ms, 30000);
  assert.equal(toggleF.availableCalls, 0, 'disabled pre-router short-circuits before routerStack.available');
  assert.equal(toggleF.diag.snapshot().skips.router_unavailable, 1);
  toggleF.advance(29999);
  assert.equal(offMsg.paused, undefined);
  toggleF.advance(1);
  assert.equal(offMsg.paused, true);
  assert.equal(offMsg.recoveryState, 'unknown');
  toggleF.context.outboxDrop(offMsg);

  toggleF.setPreRouter('1');
  const onMsg = await toggleF.enqueue({ text: 'toggled on' });
  assert.equal(toggleF.requests[1].headers['X-WS-Router'], '1');
  assert.equal([...toggleF.timers.values()][0].ms, 305000);
  assert.equal(toggleF.availableCalls, 1);
  toggleF.requests[1].resolve(200, { id: '20261223T100000.000000003Z-00000003', routed: true });
  await toggleF.flushMicrotasks();
  assert.equal(toggleF.context.outbox.indexOf(onMsg), -1);

  toggleF.setPreRouter('0');
  toggleF.resetAvailableCalls();
  const offAgain = await toggleF.enqueue({ text: 'toggled off again' });
  assert.equal(toggleF.requests[2].headers['X-WS-Router'], undefined);
  assert.equal([...toggleF.timers.values()][0].ms, 30000);
  assert.equal(toggleF.availableCalls, 0);
  toggleF.advance(30000);
  assert.equal(offAgain.paused, true);
  assert.equal(offAgain.recoveryState, 'unknown');

  // 2. Non-eligible states and payloads all stay 30000ms with no X-WS-Router marker.
  const cases = [
    { name: 'missing trigger', opts: { hasTrigger: false }, body: { text: 'no trigger' }, skip: 'router_unavailable', availCalls: 0 },
    { name: 'routerStack unavailable', opts: { preRouter: '1', available: false }, body: { text: 'unavail' }, skip: 'router_unavailable', availCalls: 1 },
    { name: 'not live', opts: { preRouter: '1', liveMode: false }, body: { text: 'history' }, skip: 'not_live', availCalls: 0 },
    { name: 'assets skewed', opts: { preRouter: '1', assetsSkewed: true }, body: { text: 'skewed' }, skip: 'assets_skewed', availCalls: 0 },
    { name: 'command field', opts: { preRouter: '1' }, body: { command: 'plan', args: '' }, skip: 'direct_send', availCalls: 0 },
    { name: 'args field', opts: { preRouter: '1' }, body: { args: '--all' }, skip: 'direct_send', availCalls: 0 },
    { name: 'slash text', opts: { preRouter: '1' }, body: { text: ' /help' }, skip: 'direct_send', availCalls: 0 },
    { name: 'bang text', opts: { preRouter: '1' }, body: { text: '!ls' }, skip: 'direct_send', availCalls: 0 },
    { name: 'textref markup', opts: { preRouter: '1' }, body: { text: 'see <textref id="1">x</textref>' }, skip: 'direct_send', availCalls: 0 },
    { name: 'textfile markup', opts: { preRouter: '1' }, body: { text: 'see <textfile id="1">' }, skip: 'direct_send', availCalls: 0 },
    { name: 'file tag markup', opts: { preRouter: '1' }, body: { text: 'see <file id="#1">' }, skip: 'direct_send', availCalls: 0 },
    { name: 'ws colon markup', opts: { preRouter: '1' }, body: { text: '<ws:ucmd>' }, skip: 'direct_send', availCalls: 0 },
    { name: 'ws dash markup', opts: { preRouter: '1' }, body: { text: '<ws-ambient>' }, skip: 'direct_send', availCalls: 0 },
    { name: 'images', opts: { preRouter: '1' }, body: { text: 'img', images: [{ name: 'a.png', data: 'AA==', n: 1 }] }, skip: 'file_send', availCalls: 0 },
    { name: 'refs', opts: { preRouter: '1' }, body: { text: 'ref', refs: ['att-1'] }, skip: 'file_send', availCalls: 0 },
    { name: 'refNums', opts: { preRouter: '1' }, body: { text: 'refnum', refNums: [1] }, skip: 'file_send', availCalls: 0 },
    { name: 'textFiles', opts: { preRouter: '1' }, body: { text: 'tf', textFiles: [{ name: 'a.txt', data: 'YQ==', n: 1 }] }, skip: 'file_send', availCalls: 0 },
    { name: 'textFileRefs', opts: { preRouter: '1' }, body: { text: 'tfr', textFileRefs: [{ ref: 'r1', n: 1 }] }, skip: 'file_send', availCalls: 0 },
    { name: 'files', opts: { preRouter: '1' }, body: { text: 'f', files: [{ name: 'a.bin', data: 'AA==', n: 1 }] }, skip: 'file_send', availCalls: 0 },
    { name: 'fileRefs', opts: { preRouter: '1' }, body: { text: 'fr', fileRefs: [{ ref: 'r2', n: 1 }] }, skip: 'file_send', availCalls: 0 },
    { name: 'picks', opts: { preRouter: '1' }, body: { text: 'p', picks: [{ selector: 'div', text: 'hi' }] }, skip: 'file_send', availCalls: 0 },
    { name: 'consoles', opts: { preRouter: '1' }, body: { text: 'c', consoles: [{ path: '/', lines: ['err'] }] }, skip: 'file_send', availCalls: 0 },
  ];

  for (const tc of cases) {
    const f = preRouterWatchdogFixture(tc.opts);
    const m = await f.enqueue(tc.body);
    assert.equal(f.requests.length, 1, tc.name);
    assert.equal(f.requests[0].headers['X-WS-Router'], undefined, tc.name + ' must omit X-WS-Router');
    assert.equal(f.availableCalls, tc.availCalls, tc.name + ' availableCalls');
    const active = [...f.timers.values()];
    assert.equal(active.length, 1, tc.name);
    assert.equal(active[0].ms, 30000, tc.name + ' must use 30000ms watchdog');
    assert.equal(f.diag.snapshot().sent, 0, tc.name);
    assert.equal(f.diag.snapshot().skips[tc.skip], 1, tc.name + ' skip counter ' + tc.skip);
    f.advance(29999);
    assert.equal(m.paused, undefined, tc.name + ' still active at 29999ms');
    f.advance(1);
    assert.equal(m.paused, true, tc.name + ' pauses at 30000ms');
    assert.equal(m.recoveryState, 'unknown', tc.name + ' marks unknown at 30000ms');
  }
});
