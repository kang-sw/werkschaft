const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const src = fs.readFileSync(__dirname + '/assets/dashboard-bootstrap-prompt.js', 'utf8');

class Element {
  constructor(tag) { this.tagName = tag; this.className = ''; this.textContent = ''; this.children = []; this.attrs = {}; this.parentNode = null; this.disabled = false; this.handlers = {}; }
  appendChild(el) { return this.insertBefore(el, null); }
  insertBefore(el, before) {
    this.children.splice(before ? this.children.indexOf(before) : this.children.length, 0, el);
    el.parentNode = this; return el;
  }
  remove() { this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(type, fn) { this.handlers[type] = fn; }
  click() { if (!this.disabled) this.handlers.click(); }
  querySelectorAll(sel) {
    assert.equal(sel, 'button');
    const out = [];
    (function walk(e) { e.children.forEach((c) => { if (c.tagName === 'button') out.push(c); walk(c); }); })(this);
    return out;
  }
  find(cls) {
    for (const c of this.children) {
      if (c.className.split(' ').includes(cls)) return c;
      const f = c.find(cls); if (f) return f;
    }
    return null;
  }
}

// setup runs the fragment in a page-like scope. answers is the queue of
// GET answers; calls records every fetch and every composer dispatch.
function setup({ answers = [], hosted = true, stored = {}, dismissStatus = 200 } = {}) {
  const convo = new Element('div'), qcbox = convo.appendChild(new Element('div'));
  const entries = new Element('div'), live = new Element('div');
  const calls = { fetch: [], command: [], plain: [], warn: [] };
  const storage = { ...stored };
  const timers = [], observers = [];
  class MutationObserver {
    constructor(cb) { this.cb = cb; }
    observe(el, opts) { observers.push({ el, cb: this.cb, opts }); }
  }
  const ctx = {
    rid: 'leadsession', hostedPage: hosted,
    doc: { createElement: (t) => new Element(t), addEventListener() {}, hidden: false },
    $: (id) => (id === 'convo' ? convo : id === 'qcbox' ? qcbox : id === 'r-entries' ? entries : id === 'r-convlive' ? live : null),
    region: () => null,
    // dashboard-session-scope.js helper: these suites cover the card after
    // admission; boot/idle/open admission is pinned by auxiliary-deferral.test.cjs.
    sessionAuxiliaryReady: () => true,
    wsT: (k, ...a) => (a.length ? k + ':' + a.join(':') : k),
    noteWarn: (t) => calls.warn.push(t),
    setTimeout: (fn) => { timers.push(fn); return timers.length; }, clearTimeout() {},
    window: {
      MutationObserver,
      sessionStorage: { getItem: (k) => (k in storage ? storage[k] : null), setItem: (k, v) => { storage[k] = String(v); } },
      wsComposerRunCommand: (n) => calls.command.push(n),
      wsComposerSendPlain: (t) => calls.plain.push(t),
    },
    fetch: (url, opts) => {
      calls.fetch.push({ url, method: (opts && opts.method) || 'GET', body: opts && opts.body });
      if (opts && opts.method === 'POST') return Promise.resolve({ ok: dismissStatus === 200, status: dismissStatus, text: () => Promise.resolve('nope') });
      const a = answers.length > 1 ? answers.shift() : answers[0];
      return Promise.resolve({ ok: true, json: () => Promise.resolve(a) });
    },
  };
  ctx.window.fetch = ctx.fetch;
  vm.createContext(ctx);
  vm.runInContext(src, ctx);
  const tick = () => new Promise((r) => setImmediate(r));
  return { ctx, convo, qcbox, entries, live, observers, calls, storage, timers, tick };
}

const SHOW_CMD = { show: true, mode: 'command', command: 'lead-bootstrap' };
const SHOW_MSG = { show: true, mode: 'message', message: 'Bootstrap via ws/playbook.read(name: "lead-bootstrap")' };

test('shows a three-action card before the question box and removes it when the daemon says bootstrapped', async () => {
  const h = setup({ answers: [SHOW_CMD, { show: false }] });
  h.ctx.bpCheck(false);
  await h.tick();
  const card = h.ctx.bpState.card;
  assert.ok(card && card.parentNode === h.convo);
  assert.equal(h.convo.children.indexOf(card), h.convo.children.indexOf(h.qcbox) - 1);
  assert.equal(card.find('bph').textContent, 'js.bootstrap.title');
  assert.equal(card.find('bpb').textContent, 'js.bootstrap.body');
  assert.deepEqual(card.querySelectorAll('button').map((b) => b.textContent), ['js.bootstrap.start', 'js.bootstrap.later', 'js.bootstrap.dismiss']);
  h.ctx.bpCheck(false);
  await h.tick();
  assert.equal(h.ctx.bpState.card, null, 'auto-hides once bootstrapped');
  assert.equal(h.convo.children.length, 1);
});

test('does nothing on a page that is not a hosted lead', async () => {
  const h = setup({ answers: [SHOW_CMD], hosted: false });
  h.ctx.bpCheck(false);
  await h.tick();
  assert.equal(h.calls.fetch.length, 0);
  assert.equal(h.ctx.bpState.card, null);
});

test('Later hides missing prompts for this tab only and leaves stale visible', async () => {
  const STALE_V52 = {
    show: true, kind: 'stale', installed_version: 50, shipped_version: 52,
    mode: 'command', command: 'lead-bootstrap',
  };
  const h = setup({ answers: [SHOW_CMD, SHOW_CMD, STALE_V52] });
  h.ctx.bpCheck(false);
  await h.tick();
  h.ctx.bpState.card.find('bp-later').click();
  assert.equal(h.ctx.bpState.card, null);
  assert.equal(h.storage['wsBootstrapPrompt:leadsession'], 'missing');
  h.ctx.bpCheck(false);
  await h.tick();
  assert.equal(h.ctx.bpState.card, null, 'missing mute suppresses later missing check');
  assert.equal(h.calls.fetch.filter((c) => c.method === 'POST').length, 0);

  // If the repo gets bootstrapped into a stale state in the same tab, the card surfaces.
  h.ctx.bpCheck(false);
  await h.tick();
  assert.ok(h.ctx.bpState.card, 'missing mute does not hide a later stale prompt in the same tab');
  assert.equal(h.ctx.bpState.card.attrs['data-kind'], 'stale');

  // Legacy "1" value in sessionStorage behaves identically to "missing".
  const legacyMissing = setup({ answers: [SHOW_CMD], stored: { 'wsBootstrapPrompt:leadsession': '1' } });
  legacyMissing.ctx.bpCheck(false);
  await legacyMissing.tick();
  assert.equal(legacyMissing.ctx.bpState.card, null);

  const legacyToStale = setup({ answers: [STALE_V52], stored: { 'wsBootstrapPrompt:leadsession': '1' } });
  legacyToStale.ctx.bpCheck(false);
  await legacyToStale.tick();
  assert.ok(legacyToStale.ctx.bpState.card, 'legacy "1" mute does not block stale prompts');

  const other = setup({ answers: [SHOW_CMD], stored: { 'wsBootstrapPrompt:othersession': '1' } });
  other.ctx.bpCheck(false);
  await other.tick();
  assert.ok(other.ctx.bpState.card, 'Later is keyed by the session');
});

test('repo dismissal POSTs to the daemon and removes the card; a refusal keeps it and warns', async () => {
  const h = setup({ answers: [SHOW_CMD] });
  h.ctx.bpCheck(false);
  await h.tick();
  h.ctx.bpState.card.find('bp-hide').click();
  await h.tick();
  const post = h.calls.fetch.find((c) => c.method === 'POST');
  assert.equal(post.url, '/s/leadsession/bootstrap-prompt/dismiss');
  assert.equal(h.ctx.bpState.card, null);

  const bad = setup({ answers: [SHOW_CMD], dismissStatus: 500 });
  bad.ctx.bpCheck(false);
  await bad.tick();
  bad.ctx.bpState.card.find('bp-hide').click();
  await bad.tick();
  assert.ok(bad.ctx.bpState.card, 'the card stays when the daemon refused');
  assert.ok(bad.ctx.bpState.card.querySelectorAll('button').every((b) => !b.disabled), 'buttons come back');
  assert.equal(bad.calls.warn.length, 1);
});

test('start runs the playbook command when the daemon names it', async () => {
  const h = setup({ answers: [SHOW_CMD] });
  h.ctx.bpCheck(false);
  await h.tick();
  h.ctx.bpState.card.find('bp-go').click();
  await h.tick();
  assert.deepEqual(h.calls.command, ['lead-bootstrap']);
  assert.deepEqual(h.calls.plain, []);
  assert.ok(h.calls.fetch.some((c) => c.url.endsWith('?fresh=1')), 'start re-checks afresh');
  assert.equal(h.ctx.bpState.card, null);
});

test('start sends the plain fallback message where no playbook command exists (Codex)', async () => {
  const h = setup({ answers: [SHOW_MSG] });
  h.ctx.bpCheck(false);
  await h.tick();
  h.ctx.bpState.card.find('bp-go').click();
  await h.tick();
  assert.deepEqual(h.calls.command, []);
  assert.equal(h.calls.plain.length, 1);
  assert.match(h.calls.plain[0], /playbook\.read\(name: "lead-bootstrap"\)/);
  assert.ok(!h.calls.plain[0].startsWith('/'));
});

test('a double click sends once, and a start on a repo bootstrapped meanwhile sends nothing', async () => {
  const h = setup({ answers: [SHOW_CMD] });
  h.ctx.bpCheck(false);
  await h.tick();
  const go = h.ctx.bpState.card.find('bp-go');
  go.click();
  assert.ok(h.ctx.bpState.card.querySelectorAll('button').every((b) => b.disabled), 'disabled at once');
  h.ctx.bpStart();
  await h.tick();
  assert.deepEqual(h.calls.command, ['lead-bootstrap']);

  const late = setup({ answers: [SHOW_CMD, { show: false }] });
  late.ctx.bpCheck(false);
  await late.tick();
  late.ctx.bpState.card.find('bp-go').click();
  await late.tick();
  assert.deepEqual(late.calls.command, []);
  assert.deepEqual(late.calls.plain, []);
});

test('a failed read keeps the card and a start falls back to the last answer', async () => {
  const h = setup({ answers: [SHOW_CMD] });
  h.ctx.bpCheck(false);
  await h.tick();
  const real = h.ctx.fetch;
  h.ctx.fetch = () => Promise.reject(new Error('offline'));
  h.ctx.bpCheck(false);
  await h.tick();
  assert.ok(h.ctx.bpState.card, 'a transient failure leaves the card');
  h.ctx.bpState.card.find('bp-go').click();
  await h.tick();
  assert.deepEqual(h.calls.command, ['lead-bootstrap']);
  h.ctx.fetch = real;
});

test('a start that could not send keeps the card, re-enables the buttons, warns, and leaves the tab unmuted', async () => {
  // no composer hook at all
  const h = setup({ answers: [SHOW_CMD] });
  h.ctx.bpCheck(false);
  await h.tick();
  delete h.ctx.window.wsComposerRunCommand;
  h.ctx.bpState.card.find('bp-go').click();
  await h.tick();
  assert.ok(h.ctx.bpState.card, 'the card stays');
  assert.ok(h.ctx.bpState.card.querySelectorAll('button').every((b) => !b.disabled), 'buttons come back');
  assert.equal(h.calls.warn.length, 1);
  assert.equal(h.storage['wsBootstrapPrompt:leadsession'], undefined, 'the tab is not muted');
  assert.equal(h.ctx.bpState.sending, false, 'a retry is possible');

  // the fresh read fails and no earlier answer exists
  const none = setup({ answers: [SHOW_CMD] });
  none.ctx.bpCheck(false);
  await none.tick();
  none.ctx.bpState.answer = null;
  none.ctx.fetch = () => Promise.reject(new Error('offline'));
  none.ctx.bpState.card.find('bp-go').click();
  await none.tick();
  assert.ok(none.ctx.bpState.card);
  assert.equal(none.calls.command.length + none.calls.plain.length, 0);
  assert.equal(none.calls.warn.length, 1);
  assert.equal(none.storage['wsBootstrapPrompt:leadsession'], undefined);

  // the composer hook throws
  const boom = setup({ answers: [SHOW_CMD] });
  boom.ctx.bpCheck(false);
  await boom.tick();
  boom.ctx.window.wsComposerRunCommand = () => { throw new Error('composer not ready'); };
  boom.ctx.bpState.card.find('bp-go').click();
  await boom.tick();
  assert.ok(boom.ctx.bpState.card);
  assert.equal(boom.calls.warn.length, 1);
  assert.equal(boom.storage['wsBootstrapPrompt:leadsession'], undefined);

  // a plain-message answer without the plain hook
  const plain = setup({ answers: [SHOW_MSG] });
  plain.ctx.bpCheck(false);
  await plain.tick();
  delete plain.ctx.window.wsComposerSendPlain;
  plain.ctx.bpState.card.find('bp-go').click();
  await plain.tick();
  assert.ok(plain.ctx.bpState.card);
  assert.equal(plain.calls.warn.length, 1);
});

test('while the card shows, a change in r-entries or r-convlive asks the daemon afresh and clears it once bootstrapped', async () => {
  const h = setup({ answers: [SHOW_CMD, { show: false }] });
  const watched = h.observers.filter((o) => o.el === h.entries || o.el === h.live);
  assert.equal(watched.length, 2, 'both regions are observed');
  const before = h.timers.length;
  watched.forEach((o) => o.cb()); // no card yet: nothing is scheduled
  assert.equal(h.timers.length, before, 'no card, no work');

  h.ctx.bpCheck(false);
  await h.tick();
  assert.ok(h.ctx.bpState.card);
  h.calls.fetch.length = 0;
  watched.find((o) => o.el === h.live).cb();
  assert.equal(h.timers.length, before + 1);
  h.timers[h.timers.length - 1]();
  await h.tick();
  assert.equal(h.calls.fetch.length, 1);
  assert.ok(h.calls.fetch[0].url.endsWith('?fresh=1'), 'the refresh is a fresh ask: ' + h.calls.fetch[0].url);
  assert.equal(h.ctx.bpState.card, null, 'the card clears when the repo is bootstrapped');

  // a plain schedule queued after a fresh one must not downgrade it
  const g = setup({ answers: [SHOW_CMD] });
  g.ctx.bpCheck(false);
  await g.tick();
  g.calls.fetch.length = 0;
  g.ctx.bpSchedule(true);
  g.ctx.bpSchedule();
  g.timers[g.timers.length - 1]();
  await g.tick();
  assert.ok(g.calls.fetch[0].url.endsWith('?fresh=1'));
});

test('a fresh check asked for during an in-flight plain one runs afresh once after it', async () => {
  const h = setup({ answers: [SHOW_MSG] });
  h.ctx.bpCheck(false);
  h.ctx.bpCheck(true); // busy: remembered, not dropped
  assert.equal(h.calls.fetch.length, 1);
  await h.tick();
  await h.tick();
  assert.equal(h.calls.fetch.length, 2, 'exactly one follow-up');
  assert.ok(!h.calls.fetch[0].url.endsWith('?fresh=1'));
  assert.ok(h.calls.fetch[1].url.endsWith('?fresh=1'), 'the follow-up keeps fresh=1: ' + h.calls.fetch[1].url);
  // a plain request during a busy one stays plain, and the memory resets
  const p = setup({ answers: [SHOW_MSG] });
  p.ctx.bpCheck(false);
  p.ctx.bpCheck(false);
  await p.tick();
  await p.tick();
  assert.equal(p.calls.fetch.length, 2);
  assert.ok(!p.calls.fetch[1].url.endsWith('?fresh=1'));
  assert.equal(p.ctx.bpState.againFresh, false);
  assert.equal(h.ctx.bpState.againFresh, false);
});

test('the composer exposes both start paths and the card CSS avoids :has(', () => {
  const pickers = fs.readFileSync(__dirname + '/assets/dashboard-composer-pickers.js', 'utf8');
  assert.match(pickers, /window\.wsComposerRunCommand = function \(name\) \{ submitCommand\(name, "", false\); \}/);
  assert.match(pickers, /window\.wsComposerSendPlain = function \(text\) \{[\s\S]*?outboxAdd\(\{ body: \{[^}]*text: text/);
  const css = fs.readFileSync(__dirname + '/assets/dashboard-bootstrap-prompt.css', 'utf8');
  assert.ok(!css.includes(':has('));
  assert.ok(css.includes('@media (max-width: 520px)'));
});

test('stale-version card displays versions, supports version-scoped Later and Dismiss, and sends lead-bootstrap CTA', async () => {
  const STALE_V52 = {
    show: true, kind: 'stale', installed_version: 50, shipped_version: 52,
    mode: 'command', command: 'lead-bootstrap',
  };
  const STALE_V53 = {
    show: true, kind: 'stale', installed_version: 50, shipped_version: 53,
    mode: 'command', command: 'lead-bootstrap',
  };
  const STALE_V0 = {
    show: true, kind: 'stale', installed_version: 0, shipped_version: 52,
    mode: 'command', command: 'lead-bootstrap',
  };

  // Renders v0000 properly when installed_version is 0.
  const z = setup({ answers: [STALE_V0] });
  z.ctx.bpCheck(false);
  await z.tick();
  assert.equal(z.ctx.bpState.card.find('bpb').textContent, 'js.bootstrap.stale.body:v0000:v0052');

  // Renders stale copy with installed/shipped version formatting and CTA sends /lead-bootstrap.
  const h = setup({ answers: [STALE_V52] });
  h.ctx.bpCheck(false);
  await h.tick();
  const card = h.ctx.bpState.card;
  assert.ok(card && card.parentNode === h.convo);
  assert.equal(card.attrs['data-kind'], 'stale');
  assert.equal(card.find('bph').textContent, 'js.bootstrap.stale.title');
  assert.equal(card.find('bpb').textContent, 'js.bootstrap.stale.body:v0050:v0052');
  assert.deepEqual(
    card.querySelectorAll('button').map((b) => b.textContent),
    ['js.bootstrap.stale.start', 'js.bootstrap.later', 'js.bootstrap.stale.dismiss:v0052'],
  );
  card.find('bp-go').click();
  await h.tick();
  assert.deepEqual(h.calls.command, ['lead-bootstrap']);
  assert.equal(h.storage['wsBootstrapPrompt:leadsession'], 'stale:52');
  assert.equal(h.ctx.bpState.card, null);

  // Version-scoped Later: stays hidden on reload for v0052, surfaces again when shipped advances to v0053.
  const later = setup({ answers: [STALE_V52, STALE_V52, STALE_V53] });
  later.ctx.bpCheck(false);
  await later.tick();
  later.ctx.bpState.card.find('bp-later').click();
  assert.equal(later.storage['wsBootstrapPrompt:leadsession'], 'stale:52');
  later.ctx.bpCheck(false);
  await later.tick();
  assert.equal(later.ctx.bpState.card, null, 'same shipped version stays muted after Later');

  const reloadedSame = setup({ answers: [STALE_V52], stored: { 'wsBootstrapPrompt:leadsession': 'stale:52' } });
  reloadedSame.ctx.bpCheck(false);
  await reloadedSame.tick();
  assert.equal(reloadedSame.ctx.bpState.card, null, 'reload keeps stale:52 muted in sessionStorage');

  const reloadedNewer = setup({ answers: [STALE_V53], stored: { 'wsBootstrapPrompt:leadsession': 'stale:52' } });
  reloadedNewer.ctx.bpCheck(false);
  await reloadedNewer.tick();
  assert.ok(reloadedNewer.ctx.bpState.card, 'newer shipped version v0053 unmutes after v0052 Later');
  assert.equal(reloadedNewer.ctx.bpState.card.find('bpb').textContent, 'js.bootstrap.stale.body:v0050:v0053');

  // Version-scoped permanent dismissal POSTs kind=stale + shipped_version.
  const dis = setup({ answers: [STALE_V52] });
  dis.ctx.bpCheck(false);
  await dis.tick();
  dis.ctx.bpState.card.find('bp-hide').click();
  await dis.tick();
  const post = dis.calls.fetch.find((c) => c.method === 'POST');
  assert.equal(post.url, '/s/leadsession/bootstrap-prompt/dismiss');
  assert.deepEqual(JSON.parse(post.body), { kind: 'stale', shipped_version: 52 });
  assert.equal(dis.ctx.bpState.card, null);
});
