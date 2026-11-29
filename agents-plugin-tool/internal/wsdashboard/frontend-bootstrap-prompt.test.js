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
  const calls = { fetch: [], command: [], plain: [], warn: [] };
  const storage = { ...stored };
  const timers = [];
  const ctx = {
    rid: 'leadsession', hostedPage: hosted,
    doc: { createElement: (t) => new Element(t), addEventListener() {}, hidden: false },
    $: (id) => (id === 'convo' ? convo : id === 'qcbox' ? qcbox : null),
    region: () => null,
    wsT: (k, a) => (a ? k + ':' + a : k),
    noteWarn: (t) => calls.warn.push(t),
    setTimeout: (fn) => { timers.push(fn); return timers.length; }, clearTimeout() {},
    window: {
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
  return { ctx, convo, qcbox, calls, storage, timers, tick };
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

test('Later hides for this tab only and never calls the daemon to persist', async () => {
  const h = setup({ answers: [SHOW_CMD] });
  h.ctx.bpCheck(false);
  await h.tick();
  h.ctx.bpState.card.find('bp-later').click();
  assert.equal(h.ctx.bpState.card, null);
  assert.equal(h.storage['wsBootstrapPrompt:leadsession'], '1');
  const fetches = h.calls.fetch.length;
  h.ctx.bpCheck(false);
  await h.tick();
  assert.equal(h.calls.fetch.length, fetches, 'a muted tab asks nothing');
  assert.equal(h.calls.fetch.filter((c) => c.method === 'POST').length, 0);
  assert.equal(setup({ answers: [SHOW_CMD], stored: { 'wsBootstrapPrompt:leadsession': '1' } }).ctx.bpState.card, null);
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

test('the composer exposes both start paths and the card CSS avoids :has(', () => {
  const pickers = fs.readFileSync(__dirname + '/assets/dashboard-composer-pickers.js', 'utf8');
  assert.match(pickers, /window\.wsComposerRunCommand = function \(name\) \{ submitCommand\(name, "", false\); \}/);
  assert.match(pickers, /window\.wsComposerSendPlain = function \(text\) \{[\s\S]*?outboxAdd\(\{ body: \{[^}]*text: text/);
  const css = fs.readFileSync(__dirname + '/assets/dashboard-bootstrap-prompt.css', 'utf8');
  assert.ok(!css.includes(':has('));
  assert.ok(css.includes('@media (max-width: 520px)'));
});
