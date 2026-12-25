const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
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

function preRouterWatchdogFixture({ preRouter = '1', available = true, liveMode = true, assetsSkewed = false, hasTrigger = true, hasDock = true, stack = 'plain' } = {}) {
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
      classList: {
        contains: name => node.className.split(' ').includes(name),
        add: name => { if (!node.className.split(' ').includes(name)) node.className = (node.className + ' ' + name).trim(); },
        remove: name => { node.className = node.className.split(' ').filter(c => c && c !== name).join(' '); },
      },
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
  const timers = new Map(), requests = [], warnings = [], oks = [], cancelCalls = [], prov = [];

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
        const ok = routerAvailable && id === 'lead-1';
        // 'nulled': the stack disappears right after the eligibility verdict.
        if (stack === 'nulled') context.routerStack = null;
        return ok;
      },
      ...(stack === 'full' ? {
        setProvisional(slot) { prov.push({ op: 'set', slot }); },
        clearProvisional(id) { prov.push({ op: 'clear', id }); },
      } : {}),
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
    prov,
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


const RID = n => '20261223T10000' + n + '.00000000' + n + 'Z-0000000' + n;

function routingFixture(stack = 'full', opts = {}) {
  const f = preRouterWatchdogFixture({ preRouter: '1', available: true, liveMode: true, ...opts, stack });
  const hidden = m => m.row.className.split(' ').includes('d-outbox-row--routing-hidden');
  const active = () => {
    const ids = new Set();
    for (const c of f.prov) { if (c.op === 'set') ids.add(c.slot.id); else ids.delete(c.id); }
    return [...ids];
  };
  const recovery = () => f.composer.children.find(c => c.className === 'd-outbox d-outbox-recovery') || null;
  const button = (label) => recovery().children[0].children.find(c => c.textContent === label);
  return Object.assign(f, { hidden, active, recovery, button });
}

test('routing: a router-eligible POST hides only its own row and shows a provisional card keyed by the captured id', async () => {
  const f = routingFixture();
  const m1 = await f.enqueue({ text: 'first' }, 'first question');
  const id1 = m1.recoveryID;
  assert.equal(f.prov.length, 1);
  assert.equal(f.prov[0].op, 'set');
  assert.equal(f.prov[0].slot.id, id1);
  assert.equal(m1.provisionalID, id1);
  assert.equal(f.prov[0].slot.summary, 'first question');
  assert.equal(typeof f.prov[0].slot.cancel, 'function');
  assert.equal(f.hidden(m1), true);
  assert.equal(f.outboxContainer().hidden, true, 'only a routing row exists: no empty strip');
  const m2 = await f.enqueue({ text: 'second' }, 'second');
  assert.equal(f.hidden(m2), false, 'queued entry stays visible');
  assert.equal(f.outboxContainer().hidden, false);
  assert.equal(f.prov.length, 1, 'queued entry has no card yet');
  f.requests[0].resolve(200, { id: RID(1), routed: true });
  await f.flushMicrotasks();
  assert.deepEqual(f.prov.slice(1, 2), [{ op: 'clear', id: id1 }]);
  // The queued entry is pumped next and gets its own card.
  assert.equal(f.prov[2].op, 'set');
  assert.equal(f.prov[2].slot.id, m2.recoveryID);
  assert.equal(f.hidden(m2), true);
  assert.equal(f.outboxContainer().hidden, true);
  assert.deepEqual(f.active(), [m2.recoveryID]);
});

test('routing: a Lead acknowledgement clears the card and the row', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'to lead' });
  assert.deepEqual(f.active(), [m.recoveryID]);
  f.requests[0].resolve(200, { id: RID(2), steered: false });
  await f.flushMicrotasks();
  assert.deepEqual(f.active(), []);
  assert.equal(m.acked, true);
  assert.equal(f.hidden(m), false);
  assert.equal(m.routingInFlight, false);
});

test('routing: HTTP failure returns the draft and leaves no hidden row or card', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'fails' });
  assert.deepEqual(f.active(), [m.recoveryID]);
  f.requests[0].resolve(500, 'boom');
  await f.flushMicrotasks();
  assert.deepEqual(f.active(), []);
  assert.equal(f.hidden(m), false);
  assert.equal(f.context.outbox.length, 0);
  assert.equal(f.outboxContainer().hidden, true);
});

test('routing: the 305s unknown watchdog clears the card and shows recovery controls; discard leaves nothing behind', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'silent' });
  f.advance(304999);
  assert.deepEqual(f.active(), [m.recoveryID]);
  f.advance(1);
  assert.equal(m.recoveryState, 'unknown');
  assert.deepEqual(f.active(), []);
  assert.equal(f.hidden(m), false);
  assert.ok(f.recovery() && f.recovery().hidden === false, 'recovery UI present');
  assert.ok(f.button('js.delivery.discard'));
  f.button('js.delivery.discard').click();
  assert.equal(f.context.outbox.length, 0);
  assert.deepEqual(f.active(), []);
  assert.equal(f.hidden(m), false);
});

test('routing: invalid acknowledgement ids clear the card and keep an unknown recovery', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'bad ack' });
  f.requests[0].resolve(200, { id: 'invalid' });
  await f.flushMicrotasks();
  assert.equal(m.recoveryState, 'unknown');
  assert.deepEqual(f.active(), []);
  assert.equal(f.hidden(m), false);
  assert.ok(f.recovery() && f.recovery().hidden === false);
});

test('routing: resend re-keys recoveryID; each card is cleared by the id it was set with', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'again' });
  const first = m.recoveryID;
  f.advance(305000);
  assert.deepEqual(f.active(), []);
  f.context.window.wsConfirm = async () => true;
  f.button('js.delivery.resend').click();
  await f.flushMicrotasks();
  assert.notEqual(m.recoveryID, first, 'resend re-keys');
  assert.equal(m.provisionalID, m.recoveryID);
  assert.deepEqual(f.active(), [m.recoveryID]);
  assert.equal(f.hidden(m), true);
  assert.deepEqual(f.prov.filter(c => c.op === 'clear').map(c => c.id), [first]);
  const second = m.provisionalID;
  // Re-key while still in flight: the clear must carry the id captured at set time.
  m.recoveryID = 'rekeyed-while-in-flight';
  f.requests[1].resolve(200, { id: RID(3), routed: true });
  await f.flushMicrotasks();
  assert.deepEqual(f.active(), []);
  assert.deepEqual(f.prov.filter(c => c.op === 'clear').map(c => c.id), [first, second]);
});

test('routing: a stack reset drops the card; the row returns visible with its cancel and a later settle has no extra clear', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'reset me' });
  assert.equal(f.hidden(m), true);
  assert.equal(f.outboxContainer().hidden, true);
  const clearsBefore = f.prov.filter(c => c.op === 'clear').length;
  f.prov[0].slot.dropped();
  assert.equal(f.hidden(m), false);
  assert.equal(f.outboxContainer().hidden, false);
  assert.equal(m.routingInFlight, false);
  assert.ok(!m.cancel, 'unhide is not a cancel');
  assert.equal(f.prov.filter(c => c.op === 'clear').length, clearsBefore, 'dropped issues no clear');
  assert.ok(m.row.children.length >= 3, 'cancel control intact');
  f.requests[0].resolve(200, { id: RID(4), routed: true });
  await f.flushMicrotasks();
  assert.equal(f.prov.filter(c => c.op === 'clear').length, clearsBefore, 'later settle issues no extra clear');
  assert.equal(f.hidden(m), false);
});

test('routing: a stale dropped from an earlier attempt does not un-hide the resend row', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'stale' });
  const staleDropped = f.prov[0].slot.dropped;
  f.advance(305000);
  f.context.window.wsConfirm = async () => true;
  f.button('js.delivery.resend').click();
  await f.flushMicrotasks();
  assert.equal(f.hidden(m), true);
  staleDropped();
  assert.equal(f.hidden(m), true);
  assert.equal(m.routingInFlight, true);
  assert.deepEqual(f.active(), [m.provisionalID]);
});

test('routing: a response after the outbox was detached cannot orphan the card', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'detached' });
  f.context.draftDetached = true;
  f.requests[0].resolve(200, { id: RID(4), routed: true });
  await f.flushMicrotasks();
  assert.deepEqual(f.active(), []);
  assert.equal(f.hidden(m), false);
});

test('routing: non-router sends never create a card or hide their row', async () => {
  const f = routingFixture('full', { preRouter: '0' });
  const m = await f.enqueue({ text: 'direct' });
  assert.equal(f.prov.length, 0);
  assert.equal(f.hidden(m), false);
  assert.equal(f.outboxContainer().hidden, false);
  f.requests[0].resolve(200, { id: RID(5), steered: false });
  await f.flushMicrotasks();
  assert.equal(f.prov.length, 0);
});

test('routing: fail-open keeps the row visible when routerStack is gone or lacks setProvisional', async () => {
  for (const stack of ['noSetter', 'nulled']) {
    const f = routingFixture(stack);
    const m = await f.enqueue({ text: 'visible ' + stack });
    assert.equal(f.requests[0].headers['X-WS-Router'], '1', stack);
    assert.equal(f.hidden(m), false, stack);
    assert.equal(f.outboxContainer().hidden, false, stack);
    assert.equal(m.routingInFlight, undefined, stack);
    assert.equal(f.prov.length, 0, stack);
    f.requests[0].resolve(200, { id: RID(6), routed: true });
    await f.flushMicrotasks();
    assert.equal(f.context.outbox.length, 0, stack);
  }
});

test('routing: the card cancel unrows via the sent branch; a Lead ack then cancels server-side', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'cancel me' });
  f.prov[0].slot.cancel();
  assert.equal(m.cancel, true);
  assert.deepEqual(f.active(), []);
  assert.equal(f.outboxContainer().hidden, true);
  assert.equal(f.hidden(m), false);
  f.requests[0].resolve(200, { id: RID(7), steered: false });
  await f.flushMicrotasks();
  assert.deepEqual(f.cancelCalls, [RID(7)]);
  assert.equal(f.requests[1].url, '/s/lead-1/cancel');
  assert.deepEqual(f.active(), []);
});

test('routing: a routed reply racing the card cancel leaves no card', async () => {
  const f = routingFixture();
  const m = await f.enqueue({ text: 'race' });
  f.prov[0].slot.cancel();
  f.requests[0].resolve(200, { id: RID(8), routed: true });
  await f.flushMicrotasks();
  assert.deepEqual(f.cancelCalls, []);
  assert.deepEqual(f.active(), []);
  assert.equal(f.context.outbox.length, 0);
  assert.equal(f.hidden(m), false);
});

test('routing: pausing every entry leaves no hidden row or orphan card', async () => {
  const f = routingFixture();
  const m1 = await f.enqueue({ text: 'one' });
  const m2 = await f.enqueue({ text: 'two' });
  f.advance(305000);
  assert.equal(m1.paused, true);
  assert.equal(m2.paused, true);
  assert.deepEqual(f.active(), []);
  assert.equal(f.hidden(m1) || f.hidden(m2), false);
  assert.equal(f.recovery().children.length, 2);
});

test('routing: the sweep clears any in-flight entry that is no longer posting', async () => {
  const mutate = [m => { m.recoveryState = 'queued'; }, m => { m.recoveryState = 'unknown'; }, m => { m.paused = true; }, m => { m.acked = true; }, m => { m.cancel = true; }];
  for (const change of mutate) {
    const f = routingFixture();
    const m = await f.enqueue({ text: 'sweep' });
    assert.equal(f.hidden(m), true);
    change(m);
    f.context.outboxShowRows();
    assert.deepEqual(f.active(), []);
    assert.equal(f.hidden(m), false);
    assert.equal(m.routingInFlight, false);
  }
  const f = routingFixture();
  const m = await f.enqueue({ text: 'posting stays' });
  f.context.outboxShowRows();
  f.context.showRecoveredDeliveries();
  assert.deepEqual(f.active(), [m.recoveryID]);
  assert.equal(f.hidden(m), true);
  // A posting entry mutated out of posting is cleared by the recovered-deliveries sweep alone.
  for (const change of [m => { m.recoveryState = 'unknown'; }, m => { m.paused = true; }]) {
    const g = routingFixture();
    const n = await g.enqueue({ text: 'recovered sweep' });
    assert.equal(g.hidden(n), true);
    change(n);
    g.context.showRecoveredDeliveries();
    assert.deepEqual(g.active(), []);
    assert.equal(g.hidden(n), false);
    assert.equal(n.routingInFlight, false);
  }
});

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

test('disabled, toggled, unavailable, commands, and direct Lead choices stay on 30s watchdog with no X-WS-Router', async () => {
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
    { name: 'explicit steer', opts: { preRouter: '1' }, body: { text: 'steer now', steer: true }, skip: 'direct_send', availCalls: 0 },
    { name: 'steer with attachments', opts: { preRouter: '1' }, body: { text: 'steer img', steer: true, images: [{ name: 'a.png', data: 'AA==', n: 1 }] }, skip: 'direct_send', availCalls: 0 },
    { name: 'direct_lead', opts: { preRouter: '1' }, body: { text: 'to lead', direct_lead: true }, skip: 'direct_send', availCalls: 0 },
    { name: 'card handoff', opts: { preRouter: '1' }, body: { text: 'follow up', router_card_id: 'card-1', direct_lead: true }, skip: 'direct_send', availCalls: 0 },
    { name: 'card handoff without text', opts: { preRouter: '1' }, body: { text: '', router_card_id: 'card-2', direct_lead: true }, skip: 'direct_send', availCalls: 0 },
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

test('attachments, quoted markup, short confirmations and quoted commands now reach the pre-router', async () => {
  const cases = [
    { name: 'images', body: { text: 'img', images: [{ name: 'a.png', data: 'AA==', n: 1 }] } },
    { name: 'refs', body: { text: 'ref', refs: ['att-1'] } },
    { name: 'refNums', body: { text: 'refnum', refNums: [1] } },
    { name: 'textFiles', body: { text: 'tf', textFiles: [{ name: 'a.txt', data: 'YQ==', n: 1 }] } },
    { name: 'textFileRefs', body: { text: 'tfr', textFileRefs: [{ ref: 'r1', n: 1 }] } },
    { name: 'files', body: { text: 'f', files: [{ name: 'a.bin', data: 'AA==', n: 1 }] } },
    { name: 'fileRefs', body: { text: 'fr', fileRefs: [{ ref: 'r2', n: 1 }] } },
    { name: 'picks', body: { text: 'p', picks: [{ selector: 'div', text: 'hi' }] } },
    { name: 'consoles', body: { text: 'c', consoles: [{ path: '/', lines: ['err'] }] } },
    { name: 'attachment only', body: { text: '', images: [{ name: 'a.png', data: 'AA==', n: 1 }] } },
    { name: 'textref markup', body: { text: 'see <textref id="1">x</textref>' } },
    { name: 'textfile markup', body: { text: 'see <textfile id="1">' } },
    { name: 'file tag markup', body: { text: 'see <file id="#1">' } },
    { name: 'ws colon markup', body: { text: '<ws:ucmd>' } },
    { name: 'ws dash markup', body: { text: '<ws-ambient>' } },
    { name: 'ok', body: { text: 'ok' } },
    { name: 'korean yes', body: { text: '네' } },
    { name: 'quoted command', body: { text: 'what does "/lead-review" do?' } },
    { name: '@lead prose', body: { text: '@lead please check this' } },
    { name: 'steer false', body: { text: 'plain', steer: false, direct_lead: false, router_card_id: '' } },
  ];
  for (const tc of cases) {
    const f = preRouterWatchdogFixture({ preRouter: '1' });
    const m = await f.enqueue(tc.body, tc.body.text || 'attachment');
    assert.equal(f.requests.length, 1, tc.name);
    assert.equal(f.requests[0].headers['X-WS-Router'], '1', tc.name + ' must carry X-WS-Router');
    assert.equal(f.availableCalls, 1, tc.name + ' checks availability once');
    const active = [...f.timers.values()];
    assert.equal(active.length, 1, tc.name);
    assert.equal(active[0].ms, 305000, tc.name + ' uses the 305s pre-router watchdog');
    const snap = f.diag.snapshot();
    assert.equal(snap.sent, 1, tc.name);
    assert.equal(snap.skips.file_send, 0, tc.name + ' no file_send skip');
    assert.equal(snap.skips.direct_send, 0, tc.name + ' no direct_send skip');
    f.advance(304999);
    assert.equal(m.paused, undefined, tc.name);
  }
});

const compactFixture = require('../compact-composer-fixture.cjs');

test('hold-to-steer and Ctrl+Shift+Enter send a steer that bypasses the router; a short press still routes', async () => {
  // The real composer wires both gestures to sendAndSteerAll, which sends
  // through sendMessageNow({ steer: true }).
  const keyboard = readAssetSource('wsdashboard', 'dashboard-composer-keyboard.js');
  assert.match(keyboard, /attachSendHold\(csend, \{[^]*?onFollowUp: function \(\) \{ sendMessage\(\);[^]*?onSteer: function \(\) \{ sendAndSteerAll\(\);/);
  assert.match(keyboard, /function sessionChord\(e\) \{[^]*?if \(!e\.shiftKey\) return;[^]*?sendAndSteerAll\(\);/);
  const send = readAssetSource('wsdashboard', 'dashboard-composer-send.js');
  assert.match(send, /if \(opts && opts\.steer\) body\.steer = true;/);

  const f = preRouterWatchdogFixture({ preRouter: '1' });
  let now = 0, next = 0;
  const timers = new Map();
  const win = compactFixture.load(['dashboard-compact-composer.js'], {
    setTimeout(fn, ms) { const id = ++next; timers.set(id, { fn, due: now + ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
  });
  const doc = compactFixture.makeDoc({});
  const button = compactFixture.makeNode('button', doc);
  button.getBoundingClientRect = () => ({ left: 10, top: 10, right: 110, bottom: 50 });
  doc.body.append(button);
  const sent = [];
  const steerAll = () => sent.push(f.enqueue({ text: 'held steer', steer: true }));
  win.WsCompactComposer.attachSendHold(button, {
    document: doc,
    isBusy: () => true,
    onFollowUp: () => sent.push(f.enqueue({ text: 'short follow-up' })),
    onSteer: steerAll,
  });
  const advance = ms => { now += ms; for (const [id, t] of [...timers]) if (t.due <= now) { timers.delete(id); t.fn(); } };
  const down = id => button.fire('pointerdown', { button: 0, isPrimary: true, pointerId: id });
  const up = id => doc.fire('pointerup', { pointerId: id, clientX: 50, clientY: 30 });

  down(1); advance(750); up(1);
  await Promise.all(sent);
  assert.equal(f.requests.length, 1);
  assert.equal(f.requests[0].body.steer, true);
  assert.equal(f.requests[0].headers['X-WS-Router'], undefined, 'held steer skips the router');
  assert.equal([...f.timers.values()][0].ms, 30000);
  assert.equal(f.diag.snapshot().skips.direct_send, 1);
  f.requests[0].resolve(200, { id: '20261225T000000.000000001Z-00000001', steered: true });
  await f.flushMicrotasks();

  down(2); advance(749); up(2);
  await Promise.all(sent);
  assert.equal(f.requests.length, 2);
  assert.equal(f.requests[1].body.steer, undefined);
  assert.equal(f.requests[1].headers['X-WS-Router'], '1', 'a short press is an ordinary routed send');
  f.requests[1].resolve(200, { id: '20261225T000000.000000002Z-00000002', routed: true });
  await f.flushMicrotasks();

  // Ctrl+Shift+Enter reaches the same sendAndSteerAll.
  steerAll();
  await Promise.all(sent);
  assert.equal(f.requests.length, 3);
  assert.equal(f.requests[2].body.steer, true);
  assert.equal(f.requests[2].headers['X-WS-Router'], undefined);
  assert.equal([...f.timers.values()][0].ms, 30000);
  assert.equal(f.diag.snapshot().skips.direct_send, 2);
  assert.equal(f.diag.snapshot().sent, 1);
});

// --- Explore card handoff: capsule -> POST -> cancel -> capsule -> resend ---
const restoreSource = readAssetSource('wsdashboard', 'dashboard-composer-restore.js');
const sendSource = readAssetSource('wsdashboard', 'dashboard-composer-send.js');
function sourceOf(src, name) {
  const start = src.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  return src.slice(start, src.indexOf('\n  }', start) + 4);
}

// A plain-text-backed capsule editor: each capsule is its anchor in
// ctext.value, located by row start/end as the real editor reports them.
function handoffComposer(ridValue = 'lead-1') {
  const ctext = {
    value: '', caps: [],
    setRangeText(text, start, end) {
      const delta = text.length - (end - start);
      this.caps = this.caps.filter(c => c.end <= start || c.start >= end);
      for (const c of this.caps) if (c.start >= end) { c.start += delta; c.end += delta; }
      this.value = this.value.slice(0, start) + text + this.value.slice(end);
    },
  };
  let seq = 0;
  const editor = {
    insertCapsule(kind, payload, options) {
      const at = options && typeof options.at === 'number' ? options.at : ctext.value.length;
      const anchor = payload.anchor + ' ';
      ctext.setRangeText(anchor, at, at);
      const row = { kind, key: kind + '-' + (++seq), start: at, end: at + payload.anchor.length, payload, options };
      ctext.caps.push(row);
      return row;
    },
    ordered() { return ctext.caps.slice().sort((a, b) => a.start - b.start).map(c => Object.assign({}, c)); },
  };
  ctext.wsc = editor;
  const ctx = vm.createContext({
    rid: ridValue, ctext, TextEncoder,
    wsT: k => k === 'js.router.handoff' ? 'Follow up with Lead' : k,
    inlineEditor: () => editor,
    inlineRows: kind => editor.ordered().filter(r => r.kind === kind),
    boardNoteMeta: () => ({}), topicNote: () => null, selectionPrefix: () => '',
    bselections: [], bmentions: [], wpicks: [], wconsoles: [], captureBlock: () => '',
    window: {},
  });
  vm.runInContext(restoreSource.slice(0, restoreSource.indexOf('  // validMentions')) + '\n' + sourceOf(sendSource, 'inlineSend'), ctx);
  return { ctx, ctext, editor };
}

test('sendMessageNow maps a handoff capsule to router_card_id with direct_lead and records it for cancel restore', () => {
  assert.match(sendSource, /var handoff = inlineData && inlineData\.handoff \|\| "";/);
  assert.match(sendSource, /if \(!t && !handoff && !list\.length/);
  assert.match(sendSource, /body\.router_card_id = handoff; body\.direct_lead = true;/);
  assert.match(sendSource, /router_card_id: handoff \|\| undefined/);
  assert.doesNotMatch(sendSource, /@lead /);
  assert.match(restoreSource, /wconsoles = \[\];\n\s*restoreHandoff\(list\);/);
});

test('card handoff click -> capsule -> POST direct to Lead; cancel restores the chip; resend carries it once; no stale card', async () => {
  const h = handoffComposer();
  // Router-stack click: compact chip, never "@lead" text, the gist as its title.
  const row = h.ctx.putHandoffCapsule({ id: 'card-7', label: 'Explore · where is foo', title: '[Explore] "where is foo" — bar' });
  assert.ok(row);
  assert.equal(row.payload.label, 'Explore · where is foo');
  assert.equal(row.payload.title, '[Explore] "where is foo" — bar');
  assert.equal(JSON.stringify(row.payload.handoff), JSON.stringify({ id: 'card-7', rid: 'lead-1' }));
  h.ctext.setRangeText('please continue', h.ctext.value.length, h.ctext.value.length);
  let data = h.ctx.inlineSend();
  assert.equal(data.handoff, 'card-7');
  assert.equal(data.text, 'please continue', 'the anchor never reaches the body text');
  assert.doesNotMatch(data.text, /@lead|\[handoff\]/);

  // A second click replaces the first capsule.
  h.ctx.putHandoffCapsule({ id: 'card-8' });
  assert.equal(h.editor.ordered().filter(r => r.kind === 'handoff').length, 1);
  assert.equal(h.ctx.inlineSend().handoff, 'card-8');
  assert.equal(h.editor.ordered()[0].payload.label, 'Follow up with Lead');
  h.ctx.putHandoffCapsule({ id: 'card-7' });

  // The POST built from it bypasses the router at the ordinary watchdog.
  const f = preRouterWatchdogFixture({ preRouter: '1' });
  const body = { text: data.text, router_card_id: data.handoff, direct_lead: true };
  const m = await f.enqueue(body);
  assert.equal(f.requests[0].headers['X-WS-Router'], undefined);
  assert.equal(f.requests[0].body.router_card_id, 'card-7');
  assert.equal(f.requests[0].body.direct_lead, true);
  assert.equal([...f.timers.values()][0].ms, 30000);
  m.back.router_card_id = 'card-7';

  // The send clears the composer; cancel returns user text plus router_card_id.
  h.ctext.setRangeText('', 0, h.ctext.value.length);
  assert.equal(h.ctx.inlineSend().handoff, '', 'no stale card after the send');
  const held = [{ text: 'please continue', router_card_id: 'card-7', sentAt: 5 }];
  h.ctext.setRangeText(held[0].text, 0, 0);
  h.ctx.restoreHandoff(held);
  const rows = h.editor.ordered();
  assert.equal(rows.length, 1);
  assert.equal(rows[0].kind, 'handoff');
  assert.equal(rows[0].start, 0, 'the restored chip leads the restored text');
  assert.equal(JSON.stringify(rows[0].options), JSON.stringify({ at: 0, preserveCaret: true }));
  data = h.ctx.inlineSend();
  assert.equal(data.handoff, 'card-7');
  assert.equal(data.text, 'please continue');

  // Resend goes direct again.
  const f2 = preRouterWatchdogFixture({ preRouter: '1' });
  await f2.enqueue({ text: data.text, router_card_id: data.handoff, direct_lead: true });
  assert.equal(f2.requests[0].headers['X-WS-Router'], undefined);
  assert.equal(f2.requests[0].body.router_card_id, 'card-7');

  // Restoring again (merged cancel) keeps a single chip; the newest card wins on an empty draft.
  h.ctx.restoreHandoff(held);
  assert.equal(h.editor.ordered().filter(r => r.kind === 'handoff').length, 1);
  h.ctext.setRangeText('', 0, h.ctext.value.length);
  h.ctx.restoreHandoff([{ text: 'a', router_card_id: 'card-old', sentAt: 1 }, { text: 'b', router_card_id: 'card-new', sentAt: 9 }, { command: 'plan', router_card_id: 'card-cmd', sentAt: 20 }]);
  assert.equal(h.ctx.inlineSend().handoff, 'card-new');
  h.ctext.setRangeText('', 0, h.ctext.value.length);
  h.ctx.restoreHandoff([{ text: 'plain' }, { text: 'bad', router_card_id: 'x'.repeat(257) }]);
  assert.equal(h.editor.ordered().length, 0, 'no card for plain or invalid restores');
});

test('a handoff capsule from another session never sends', () => {
  const h = handoffComposer('lead-2');
  const row = h.editor.insertCapsule('handoff', { label: 'x', anchor: '[handoff]', plain: 'x', handoff: { id: 'card-9', rid: 'lead-1' } });
  assert.ok(row);
  h.ctext.setRangeText('hello', h.ctext.value.length, h.ctext.value.length);
  const data = h.ctx.inlineSend();
  assert.equal(data.handoff, '');
  assert.equal(data.text, 'hello');
  assert.equal(h.ctx.putHandoffCapsule({ id: '' }), null, 'invalid ids are refused');
});

// --- Handoff fallback gist: prefix on send, one copy across cancel -> resend ---
test('handoff gist prefixes the text on send, never twice after a cancel, never foreign', async () => {
  assert.match(sendSource, /var gp = handoffGistPrefix\(inlineData\.handoffGist, t, handoffUsedBytes\(t, said, closing, plannedBytes\)\);\n\s*if \(gp\) body\.text = gp \+ t;/);
  const h = handoffComposer();
  const gist = '[Explore] "where is foo" — bar ';
  h.ctx.putHandoffCapsule({ id: 'card-7', label: 'Explore', gist });
  assert.equal(h.ctx.inlineSend().handoffGist, gist.trim());
  assert.equal(h.ctx.inlineSend().text, '', 'typed text stays the user text only');
  // Click -> POST including typed text.
  h.ctext.setRangeText('please continue', h.ctext.value.length, h.ctext.value.length);
  let data = h.ctx.inlineSend();
  assert.equal(h.ctx.handoffGistPrefix(data.handoffGist, data.text, 15) + data.text, gist.trim() + '\n\nplease continue');
  // Gist alone when nothing was typed: a meaningful body for older daemons.
  assert.equal(h.ctx.handoffGistPrefix(gist, '', 0), gist.trim());
  // Legacy daemon ignoring router_card_id still gets the gist in text.
  const f = preRouterWatchdogFixture({ preRouter: '1' });
  await f.enqueue({ text: gist.trim(), router_card_id: data.handoff, direct_lead: true });
  assert.equal(f.requests[0].body.text, gist.trim());

  // Cancel returns the prefixed text; the restored capsule has no gist, so resend carries one copy.
  h.ctext.setRangeText('', 0, h.ctext.value.length);
  const prefixed = gist.trim() + '\n\nplease continue';
  h.ctext.setRangeText(prefixed, 0, 0);
  h.ctx.restoreHandoff([{ text: prefixed, router_card_id: 'card-7', sentAt: 5 }]);
  data = h.ctx.inlineSend();
  assert.equal(data.handoff, 'card-7');
  assert.equal(data.handoffGist, '');
  assert.equal(h.ctx.handoffGistPrefix(data.handoffGist, data.text, 100) + data.text, prefixed);
  assert.equal(data.text.split('where is foo').length - 1, 1);

  // Foreign-session gist is never taken; a gist-less capsule sends no prefix.
  const g = handoffComposer('lead-2');
  g.editor.insertCapsule('handoff', { label: 'x', anchor: '[handoff]', plain: 'x', handoff: { id: 'card-9', rid: 'lead-1', gist: 'foreign' } });
  assert.equal(g.ctx.inlineSend().handoffGist, '');
  assert.equal(g.ctx.inlineSend().handoff, '');
});

test('handoff gist fits only the space left under the 64 KiB cap and never splits a surrogate', () => {
  const h = handoffComposer();
  const enc = new TextEncoder();
  const gist = 'a'.repeat(100);
  assert.equal(h.ctx.handoffGistPrefix(gist, 'x', 65536 - 2 - 8), 'a'.repeat(8) + '\n\n', 'only the remaining bytes after the separator');
  assert.equal(h.ctx.handoffGistPrefix(gist, 'x', 65536 - 2), '', 'no room means no gist, user text untouched');
  assert.equal(h.ctx.handoffGistPrefix(gist, 'x', 65536), '');
  const emoji = 'ab😀cd';
  const cut = h.ctx.handoffGistPrefix(emoji, '', 65536 - 3);
  assert.equal(cut, 'ab', 'a half emoji is dropped');
  assert.ok(!/[\uD800-\uDBFF]$/.test(cut));
  assert.ok(enc.encode(h.ctx.handoffGistPrefix(emoji, 'u', 65536 - 20)).length <= 20);
});

test('handoff gist budget keeps file-block reserves, indentation and promoted refs under the cap', () => {
  assert.match(sendSource, /plannedBytes = budget\.bytes;/);
  const enc = new TextEncoder();
  const generated = path.resolve(__dirname, '../assets/generated/textfile-classic.mjs');
  const win = {};
  if (fs.existsSync(generated)) vm.runInContext(fs.readFileSync(generated, 'utf8'), vm.createContext({ window: win, TextEncoder, TextDecoder }));
  const RESERVE = win.WsTextFile ? win.WsTextFile.TEXTFILE_BLOCK_RESERVE : 4096;
  const plan = win.WsTextFile ? i => win.WsTextFile.planSendTextBudget(i)
    : i => ({ ok: true, bytes: enc.encode(i.proseText.trim()).length + i.existingFileCount * RESERVE });
  const h = handoffComposer();
  const CAP = 65536;
  const send = (text, files) => {
    const b = plan({ proseText: text, mentions: [], closeReasons: [], inlineRefs: [], existingFileCount: files, imageCount: 0 });
    assert.ok(b.ok);
    return { b, used: h.ctx.handoffUsedBytes(text, [], [], b.bytes) };
  };
  const gist = 'g'.repeat(5000);
  // Near-limit text plus two file blocks: the text-only measure overflows, the planner total does not.
  const text = 'x'.repeat(CAP - 2 * RESERVE - 10);
  const { b, used } = send(text, 2);
  assert.equal(b.bytes, CAP - 10);
  const prefix = h.ctx.handoffGistPrefix(gist, text, used);
  assert.equal(prefix, 'g'.repeat(8) + '\n\n');
  assert.ok(enc.encode(prefix + text).length + 2 * RESERVE <= CAP, 'gist plus file reserves stays under the cap');
  assert.ok(enc.encode(h.ctx.handoffGistPrefix(gist, text, enc.encode(text).length) + text).length + 2 * RESERVE > CAP, 'text-only accounting would overflow');
  // No room left: no gist at all.
  const full = text + 'y'.repeat(10);
  assert.equal(h.ctx.handoffGistPrefix(gist, full, send(full, 2).used), '');
  // Leading indentation is trimmed by the planner but still travels with the text.
  const indented = '    ' + 'x'.repeat(CAP - 2 * RESERVE - 14);
  const ind = send(indented, 2);
  assert.equal(ind.used, ind.b.bytes + 4);
  const ip = h.ctx.handoffGistPrefix(gist, indented, ind.used);
  assert.ok(enc.encode(ip + indented).length + 2 * RESERVE <= CAP);
  // Promoted textrefs: the planner swaps a big inline body for one reserve; its total is what the gist respects.
  if (win.WsTextFile) {
    const pb = win.WsTextFile.planSendTextBudget({ proseText: 'hi', mentions: [], closeReasons: [], inlineRefs: [{ n: 1, body: 'z'.repeat(CAP) }], existingFileCount: 0, imageCount: 0 });
    assert.ok(pb.ok && pb.promoted.length === 1 && pb.keptInline.length === 0);
    const pu = h.ctx.handoffUsedBytes('hi', [], [], pb.bytes);
    assert.ok(pu >= RESERVE);
    const pg = h.ctx.handoffGistPrefix(gist, 'hi', pu);
    assert.ok(enc.encode(pg + 'hi').length + RESERVE <= CAP);
    assert.ok(pg.length > 2, 'room remains, so a gist is included');
  }
  // Planner missing: fall back to measuring the final text.
  assert.equal(h.ctx.handoffUsedBytes('héllo', [], [], null), 6);
  // Bounded and linear: a huge gist is cut once, on a code-point boundary.
  const huge = '😀'.repeat(400000);
  const cut = h.ctx.handoffGistPrefix(huge, 'u', CAP - 2 - 10);
  assert.equal(cut, '😀😀' + '\n\n');
});
