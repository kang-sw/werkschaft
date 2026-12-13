// Composer cron capsule adapter (dashboard-cron.js) lifecycle over the shipped
// model bundle (generated/cron-capsule-model-classic.mjs) and the real
// activity lease: session reset and boot, the generation guard, stream wakes,
// denial, delete failures, and the visibility-paused ETA tick.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { makeEl, makeFakeDoc } = require('./session-test-dom.cjs');

const modelPath = path.join(__dirname, '..', 'assets', 'generated', 'cron-capsule-model-classic.mjs');

function modelSource() {
  try {
    return fs.readFileSync(modelPath, 'utf8');
  } catch (err) {
    if (err.code === 'ENOENT') assert.fail('missing ' + modelPath + ': run node frontend/build.mjs --install');
    throw err;
  }
}

const T0 = Date.UTC(2026, 2, 4, 10, 30, 0);

function job(id, offsetMs, extra) {
  return Object.assign({
    id, name: 'job-' + id, expr: '@hourly', tz: 'UTC', at: '', once: false,
    next_at: new Date(T0 + offsetMs).toISOString(), last_at: '', created_at: new Date(T0 - 60000).toISOString(),
    pending: false, dropped: 0, prompt: 'prompt ' + id,
  }, extra || {});
}

const flush = async () => { for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r)); };

// harness evaluates the adapter fragment in a fake page holding a hosted lead
// composer, with controllable fetch, clock and intervals.
function harness() {
  const root = makeEl('html');
  const doc = makeFakeDoc(root);
  const shell = makeEl('div', 'cshell');
  const badges = makeEl('div', 'cbadges');
  const wrap = makeEl('div', 'sbwrap');
  badges.appendChild(wrap);
  const composer = makeEl('form', 'composer');
  composer.setAttribute('data-cexec', '1');
  shell.appendChild(badges);
  shell.appendChild(composer);
  doc.body.appendChild(shell);

  const fetches = [];
  const intervals = new Map();
  let nextTimer = 0;
  let clock = T0;
  class FakeDate extends Date {
    constructor(...args) { if (args.length) super(...args); else super(clock); }
    static now() { return clock; }
  }
  const resetHooks = [], bootHooks = [];
  const ctx = {
    console, Promise, Object, Array, Map, Set, Number, String, JSON, Math, Error, Symbol, Intl,
    Date: FakeDate,
    doc, document: doc, composer, rid: 'A',
    $: id => doc.$(id),
    wsT: (k, ...args) => k + (args.length ? ':' + args.join(',') : ''),
    CAP_LINE: {},
    capLine: d => ['path', { d }],
    capSvg: () => null,
    xhLayout: () => {},
    onSessionReset: fn => resetHooks.push(fn),
    onSessionBoot: fn => bootHooks.push(fn),
    setInterval: (fn, ms) => { const id = ++nextTimer; intervals.set(id, { fn, ms }); return id; },
    clearInterval: id => { intervals.delete(id); },
    setTimeout: (fn, ms) => { const id = ++nextTimer; return id; },
    clearTimeout: () => {},
    fetch: (url, opts) => new Promise((resolve, reject) => fetches.push({ url, opts: opts || {}, resolve, reject })),
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(readAssetSource('wsdashboard', 'wb/activity-lease.js') + '\n' + modelSource() + '\n', ctx);
  assert.ok(ctx.WsCronCapsuleModel, 'the model bundle defines window.WsCronCapsuleModel');
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-cron.js'), ctx);

  const h = {
    ctx, doc, fetches, intervals,
    badge: () => doc.body.querySelector('#cronbadge'),
    pop: () => composer.querySelector('#cronpop'),
    count: () => h.badge().querySelector('.blabel').textContent,
    lists: () => fetches.filter(f => !f.opts.method),
    deletes: () => fetches.filter(f => f.opts.method === 'POST'),
    advance: ms => { clock += ms; },
    tick: () => { for (const t of [...intervals.values()]) t.fn(); },
    reset: rid => { ctx.rid = rid; resetHooks.forEach(fn => fn()); },
    boot: () => bootHooks.forEach(fn => fn()),
    open: () => { for (const fn of h.badge().listeners.click) fn(); },
    hide: hidden => {
      doc.hidden = hidden;
      doc.visibilityState = hidden ? 'hidden' : 'visible';
      (doc._listeners.visibilitychange || []).forEach(fn => fn());
    },
    async respond(f, status, body) {
      f.resolve({ status, ok: status >= 200 && status < 300, json: async () => body });
      await flush();
    },
  };
  return h;
}

test('boot lists the lead\'s jobs; a session reset clears the badge with the popover closed', async () => {
  const h = harness();
  assert.equal(h.lists().length, 1, 'the boot fetch');
  assert.equal(h.lists()[0].url, '/s/A/cron');
  await h.respond(h.lists()[0], 200, { rev: '5', jobs: [job('a', 3600e3), job('b', 7200e3)] });
  assert.equal(h.badge().hidden, false);
  assert.equal(h.count(), '2');
  assert.ok(h.badge().classList.contains('active'));
  assert.equal(h.pop().hidden, true, 'the popover stays closed');

  h.reset('B');
  assert.equal(h.count(), '0', 'the previous lead\'s count is gone at reset');
  assert.equal(h.badge().classList.contains('active'), false, 'no active state carries over');
  assert.ok(h.badge().classList.contains('idle'));
  h.boot();
  assert.equal(h.lists().length, 2);
  assert.equal(h.lists()[1].url, '/s/B/cron', 'boot reads the new lead');
  await h.respond(h.lists()[1], 200, { rev: '9', jobs: [job('c', 60e3)] });
  assert.equal(h.count(), '1');
});

test('a response from before a session switch is dropped by the generation guard', async () => {
  const h = harness();
  const late = h.lists()[0];
  h.reset('B');
  h.boot();
  assert.equal(h.lists().length, 2, 'the new session fetches while the old response is still out');
  await h.respond(late, 200, { rev: '3', jobs: [job('a', 60e3), job('b', 60e3), job('c', 60e3)] });
  assert.equal(h.count(), '0', 'the previous session\'s late list is ignored');
  await h.respond(h.lists()[1], 200, { rev: '4', jobs: [job('d', 60e3)] });
  assert.equal(h.count(), '1');
  assert.equal(h.lists().length, 2, 'the dropped response queues no extra fetch');
});

test('a stream wake refetches only on a different revision, once per in-flight fetch', async () => {
  const h = harness();
  await h.respond(h.lists()[0], 200, { rev: '5', jobs: [job('a', 60e3)] });
  h.ctx.cronWake('5');
  assert.equal(h.lists().length, 1, 'an equal revision is no change');
  h.ctx.cronWake('6');
  assert.equal(h.lists().length, 2, 'a different revision rereads the list');
  h.ctx.cronWake('7');
  h.ctx.cronWake('8');
  assert.equal(h.lists().length, 2, 'wakes during a fetch queue one refetch');
  await h.respond(h.lists()[1], 200, { rev: '6', jobs: [] });
  assert.equal(h.lists().length, 3, 'the queued refetch runs once the fetch ends');
  await h.respond(h.lists()[2], 200, { rev: '8', jobs: [job('b', 60e3), job('c', 60e3)] });
  assert.equal(h.count(), '2');
  assert.equal(h.lists().length, 3);
});

test('a denied list (404) hides the capsule and later wakes fetch nothing', async () => {
  const h = harness();
  await h.respond(h.lists()[0], 404, null);
  assert.equal(h.badge().hidden, true);
  h.ctx.cronWake('12');
  assert.equal(h.lists().length, 1);
});

test('a failed delete shows the error and rereads the list; a done one rereads too', async () => {
  const h = harness();
  await h.respond(h.lists()[0], 200, { rev: '5', jobs: [job('a', 60e3), job('b', 120e3)] });
  h.open();
  assert.equal(h.pop().hidden, false);
  assert.equal(h.pop().querySelectorAll('.cronp-row').length, 2);

  h.ctx.cronDelete('a');
  assert.equal(h.deletes().length, 1);
  assert.equal(h.deletes()[0].url, '/s/A/cron/a/delete');
  const btn = h.pop().querySelector('.cronp-del');
  assert.equal(btn.disabled, true, 'the row is busy while its delete is out');
  await h.respond(h.deletes()[0], 404, null);
  const err = h.pop().querySelector('.cronp-err');
  assert.equal(err.hidden, false);
  assert.match(err.textContent, /js\.cron\.delete\.failed \(404\)/);
  assert.equal(h.lists().length, 2, 'a failed delete rereads the list');
  await h.respond(h.lists()[1], 200, { rev: '6', jobs: [job('b', 120e3)] });
  assert.equal(h.pop().querySelectorAll('.cronp-row').length, 1, 'the gone row does not stick');

  h.ctx.cronDelete('b');
  await h.respond(h.deletes()[1], 200, { ok: true, rev: '7' });
  assert.equal(h.lists().length, 3, 'a done delete rereads the list');
  await h.respond(h.lists()[2], 200, { rev: '7', jobs: [] });
  assert.equal(h.count(), '0');
  assert.equal(h.pop().querySelector('.cronp-empty').hidden, false);
});

test('the 1 Hz ETA tick runs only while the popover is open and the page is visible', async () => {
  const h = harness();
  await h.respond(h.lists()[0], 200, { rev: '5', jobs: [job('a', 90e3)] });
  assert.equal(h.intervals.size, 0, 'no tick with the popover closed');
  h.open();
  assert.equal(h.intervals.size, 1, 'opening starts the tick');
  assert.equal(h.intervals.values().next().value.ms, 1000);
  const eta = h.pop().querySelector('.cronp-eta');
  const before = eta.textContent;
  h.advance(60e3);
  h.tick();
  assert.notEqual(eta.textContent, before, 'a tick refreshes the ETA');

  h.hide(true);
  assert.equal(h.intervals.size, 0, 'a hidden page stops the tick');
  h.advance(20e3);
  const hidden = eta.textContent;
  h.tick();
  assert.equal(eta.textContent, hidden);
  h.hide(false);
  assert.equal(h.intervals.size, 1, 'visible again resumes the tick');
  assert.notEqual(eta.textContent, hidden, 'resuming catches the ETA up at once');

  h.open();
  assert.equal(h.pop().hidden, true);
  assert.equal(h.intervals.size, 0, 'closing stops the tick');
});
