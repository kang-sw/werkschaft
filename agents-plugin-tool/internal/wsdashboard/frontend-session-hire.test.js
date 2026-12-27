// Session hire approval fragment (dashboard-session-hire.js) in a vm sandbox
// with a small fake DOM: arrival toasts, the badge, queue ordering and the
// chip's preselect, approval-form prefill and owner edits, approve/reject
// bodies and replies, countdowns on an injected clock, the LAN note, and the
// root "can request sessions" switch.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { pathToFileURL } = require('node:url');

const fragmentSrc = fs.readFileSync(path.join(__dirname, 'assets/dashboard-session-hire.js'), 'utf8');
const builtModel = path.join(__dirname, 'assets/generated/session-hire-model-classic.mjs');
const modelSource = path.join(__dirname, '../../frontend/src/session-hire-model.ts');

// loadModel returns the model's exports: the classic build when the frontend
// was built, else the TypeScript source through Node's type stripping.
let modelCache = null;
async function loadModel() {
  if (modelCache) return modelCache;
  if (fs.existsSync(builtModel)) {
    const box = {};
    box.window = box;
    vm.runInNewContext(fs.readFileSync(builtModel, 'utf8'), box);
    modelCache = box.WsSessionHireModel;
  } else {
    modelCache = { ...(await import(pathToFileURL(modelSource).href)) };
  }
  return modelCache;
}

const plain = (v) => JSON.parse(JSON.stringify(v));

// --- fake DOM --------------------------------------------------------------------
function matchSimple(el, sel) {
  const m = /^([a-z0-9]*)((?:\.[\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i.exec(sel.trim());
  if (!m) throw new Error('unsupported selector: ' + sel);
  if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
  const parts = m[2].match(/\.[\w-]+|\[[\w-]+(?:="[^"]*")?\]/g) || [];
  return parts.every((p) => {
    if (p[0] === '.') return el.classList.contains(p.slice(1));
    const a = /^\[([\w-]+)(?:="([^"]*)")?\]$/.exec(p);
    return a[2] === undefined ? el.hasAttribute(a[1]) : el.getAttribute(a[1]) === a[2];
  });
}
// matchChain handles descendant combinators: "A B" is B under some A.
function matchChain(el, sel) {
  const parts = sel.trim().split(/\s+/);
  if (!matchSimple(el, parts.pop())) return false;
  let n = el.parentNode;
  while (parts.length) {
    while (n && !(n.tagName && matchSimple(n, parts[parts.length - 1]))) n = n.parentNode;
    if (!n) return false;
    parts.pop();
    n = n.parentNode;
  }
  return true;
}
function matches(el, sel) { return sel.split(',').some((s) => matchChain(el, s)); }

function makeDom() {
  const doc = { listeners: {}, activeElement: null };
  class El {
    constructor(tag) {
      this.tagName = String(tag).toUpperCase();
      this.nodeType = 1;
      this.children = [];
      this.parentNode = null;
      this.attrs = {};
      this.listeners = {};
      this.style = {};
      this.hidden = false;
      this.disabled = false;
      this.value = '';
      this.title = '';
      this._text = '';
      this._cls = new Set();
      const self = this;
      this.classList = {
        add(k) { self._cls.add(k); },
        remove(k) { self._cls.delete(k); },
        contains(k) { return self._cls.has(k); },
        toggle(k, on) { if (on === undefined ? !self._cls.has(k) : on) self._cls.add(k); else self._cls.delete(k); },
      };
    }
    set className(v) { this._cls = new Set(String(v).split(/\s+/).filter(Boolean)); }
    get className() { return [...this._cls].join(' '); }
    set id(v) { this.attrs.id = String(v); }
    get id() { return this.attrs.id || ''; }
    setAttribute(k, v) { if (k === 'class') this.className = v; else this.attrs[k] = String(v); }
    getAttribute(k) { return k === 'class' ? this.className : Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    removeAttribute(k) { delete this.attrs[k]; }
    appendChild(c) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      this.children.push(c);
      return c;
    }
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; }
      return c;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    get textContent() { return this._text + this.children.map((c) => c.textContent).join(''); }
    set textContent(v) {
      this.children.forEach((c) => { c.parentNode = null; });
      this.children.length = 0;
      this._text = v == null ? '' : String(v);
    }
    get isConnected() { let n = this; while (n.parentNode) n = n.parentNode; return n === doc.body; }
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
    descendants() { const out = []; const walk = (n) => n.children.forEach((c) => { out.push(c); walk(c); }); walk(this); return out; }
    querySelectorAll(sel) { return this.descendants().filter((n) => matches(n, sel)); }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    closest(sel) { for (let n = this; n; n = n.parentNode) if (n.tagName && matches(n, sel)) return n; return null; }
    addEventListener(type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); }
    fire(type, extra = {}) {
      const e = { type, target: this, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...extra };
      (this.listeners[type] || []).forEach((fn) => fn(e));
      return e;
    }
    click() { return this.fire('click'); }
    focus() { doc.activeElement = this; }
    getBoundingClientRect() { return { top: 0, left: 10, bottom: 20, right: 40, width: 30, height: 20 }; }
    scrollIntoView() {}
  }
  doc.createElement = (tag) => new El(tag);
  doc.body = new El('body');
  doc.getElementById = (id) => doc.body.descendants().find((n) => n.id === id) || null;
  doc.addEventListener = (type, fn) => { (doc.listeners[type] = doc.listeners[type] || []).push(fn); };
  doc.fire = (type, target, extra = {}) => {
    const e = { type, target, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...extra };
    (doc.listeners[type] || []).forEach((fn) => fn(e));
    return e;
  };
  return doc;
}

// --- sandbox ---------------------------------------------------------------------
const T0 = Date.parse('2026-12-12T10:00:00Z');
const min = (n) => n * 60 * 1000;
const iso = (ms) => new Date(ms).toISOString();

async function makeEnv(opts = {}) {
  const model = await loadModel();
  const doc = makeDom();
  const mk = (tag, cls, text) => { const e = doc.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; };
  const calls = [];
  const toasts = [];
  const timers = new Map();
  let timerSeq = 0;
  const rowsSets = [];
  let rowsChanged = null;
  let rpIds = 0;
  const store = new Map(Object.entries(opts.storage || {}));

  // Rail: one requester row R1 (alpha) and R2 (beta), with optional ghosts.
  const rail = doc.body.appendChild(mk('aside', 'rail'));
  rail.id = 'rail';
  const rows = {};
  for (const [rid, name] of [['R1', 'alpha'], ['R2', 'beta']]) {
    const row = rail.appendChild(mk('div', 'rs'));
    row.setAttribute('data-rid', rid);
    row.appendChild(mk('span', 'rid', name));
    const hb = row.appendChild(mk('span', 'hb'));
    hb.setAttribute('data-h', 'claude');
    row.appendChild(mk('span', 'rhc-mid', 'opus'));
    const chip = row.appendChild(mk('button', 'chip d-hire-chip', '1'));
    chip.setAttribute('data-hire-open', rid);
    rows[rid] = { row, chip };
  }
  const badge = doc.body.appendChild(mk('button', 'd-hire-badge'));
  badge.id = 'd-hire-badge';
  badge.setAttribute('data-hire-open', '');
  badge.hidden = true;
  function ghost(id, rid) {
    const g = rows[rid].row.appendChild(mk('div', 'd-hire-ghost', 'pending ' + id));
    g.setAttribute('data-hire-id', id);
    g.setAttribute('data-hire-requester', rid);
    return g;
  }
  (opts.ghosts || []).forEach(([id, rid]) => ghost(id, rid));

  const ctx = {
    doc,
    console,
    encodeURIComponent,
    WsSessionHireModel: opts.noModel ? undefined : model,
    innerWidth: 1280,
    addEventListener() {},
    localStorage: { getItem: (k) => (store.has(k) ? store.get(k) : null), setItem: (k, v) => store.set(k, String(v)) },
    setTimeout: (fn, ms) => { const id = ++timerSeq; timers.set(id, { fn, ms, kind: 'timeout' }); return id; },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: (fn, ms) => { const id = ++timerSeq; timers.set(id, { fn, ms, kind: 'interval' }); return id; },
    clearInterval: (id) => { timers.delete(id); },
    requestAnimationFrame: (fn) => { fn(); return 1; },
    mk,
    rpBtn: (cls, text) => { const b = mk('button', cls, text); b.type = 'button'; return b; },
    rpId: () => 'rpop-' + (++rpIds),
    wsT: (k, ...a) => (a.length ? k + '(' + a.join('|') + ')' : k),
    wsTn: (k, n) => k + '#' + n,
    toast: (t) => toasts.push(t),
    gIcon: (name) => mk('i', 'gi-' + name),
    tkFetch: (p, body, done) => calls.push({ path: p, body, done, answered: false }),
    leadChoices() {},
    leadHarnesses: () => [{ harness: 'claude' }, { harness: 'codex' }],
    leadModes: (k) => (k === 'claude' ? ['default', 'auto', 'plan'] : ['default', 'danger-full-access']),
    supHarness: (k) => ({ harness: k, lead: true, available: k !== 'agy' }),
    permHarness: (k) => k,
    leadModelKey: (m, p) => (p ? p + ' ' + m : m),
    leadModelPick: (v) => { const i = v.indexOf(' '); return i < 0 ? { provider: '', model: v } : { provider: v.slice(0, i), model: v.slice(i + 1) }; },
    leadRows(box, changed) {
      rowsChanged = changed;
      const R = {
        model: { value: '' }, effort: { value: '' }, mode: '', disabled: false,
        picker: { close() {}, dispose() {}, refresh() {}, open() {}, owns() { return false; } },
      };
      R.set = (h, o) => { rowsSets.push({ harness: h, ...o }); R.model.value = o.model; R.effort.value = o.effort; R.mode = o.mode; };
      R.free = () => R.mode;
      R.disable = (on) => { R.disabled = on; };
      return R;
    },
    MutationObserver: class { observe() {} },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(fragmentSrc, ctx, { filename: 'dashboard-session-hire.js' });
  if (opts.now !== undefined) vm.runInContext('hire.now = function () { return __now(); };', Object.assign(ctx, { __now: () => env.now }));

  const env = {
    ctx, doc, rail, rows, badge, calls, toasts, timers, rowsSets, model,
    now: opts.now,
    ghost,
    get hire() { return ctx.hire; },
    get rowsChanged() { return rowsChanged; },
    pending(p) { return calls.filter((c) => !c.answered && (typeof p === 'string' ? c.path === p : p.test(c.path))); },
    // answer replies to every pending call on path p (stale reads are
    // dropped by the fragment's own generation check).
    answer(p, status, v, text = '') {
      const due = env.pending(p);
      assert.ok(due.length > 0, 'a pending call on ' + p);
      due.forEach((c) => { c.answered = true; c.done(status, v, '', text); });
      return due;
    },
    run(js) { return vm.runInContext(js, ctx); },
    intervals() { return [...timers.values()].filter((t) => t.kind === 'interval'); },
    tick() { env.intervals().forEach((t) => t.fn()); },
    q(sel) { return doc.body.querySelector(sel); },
    qa(sel) { return doc.body.querySelectorAll(sel); },
  };
  return env;
}

const proposal = (over) => ({
  id: 'p1', requester: 'R1', root: '/repo/wt-a', reason: 'Split the flaky test triage', label: 'triage',
  harness: 'codex', model: 'gpt-5.5', effort: '', recovery_context: 'ctx 한글',
  created_at: iso(T0), expires_at: iso(T0 + min(10)), ...over,
});
const savedPopover = {
  'ws.dashboard.newSession': JSON.stringify({
    harness: 'claude',
    harnesses: {
      claude: { model: 'sonnet', effort: 'high', mode: 'plan', iso: 'default' },
      codex: { model: 'gpt-5', provider: '', effort: 'medium', mode: 'danger-full-access', iso: 'isolated' },
    },
  }),
};

// --- arrivals and the badge ----------------------------------------------------------
test('first-load ghosts do not toast; a later id toasts without taking focus', async () => {
  const env = await makeEnv({ ghosts: [['h1', 'R1'], ['h1', 'R1'], ['h2', 'R2']] });
  assert.equal(env.q('.d-hire-toast'), null, 'no toast for requests pending at load');
  assert.equal(env.badge.hidden, false);
  assert.equal(env.badge.textContent, 'js.hire.badge#2', 'badge counts distinct ids');
  assert.equal(env.pending('/session-hire').length, 0, 'first load reads nothing');

  const focused = env.doc.body.appendChild(env.ctx.mk('input', 'composer'));
  focused.focus();
  env.ghost('h3', 'R2');
  env.run('hireScan()');
  const t = env.q('.d-hire-toast');
  assert.ok(t, 'a new id toasts');
  assert.equal(t.getAttribute('data-hire-id'), 'h3');
  assert.equal(t.getAttribute('role'), 'status');
  assert.equal(t.querySelector('.d-hire-toast-title').textContent, 'js.hire.toast.title(beta)');
  assert.equal(env.doc.activeElement, focused, 'the toast never takes focus');
  assert.equal(env.q('.d-hire-modal'), null, 'the toast never opens the modal');
  assert.equal(env.badge.textContent, 'js.hire.badge#3');

  env.answer('/session-hire', 200, [proposal({ id: 'h3', requester: 'R2', label: 'docs', reason: 'Write   the docs' })]);
  assert.equal(t.querySelector('.d-hire-toast-line').textContent, 'js.hire.toast.line(docs|Write the docs)');

  const hide = [...env.timers.values()].find((x) => x.kind === 'timeout');
  assert.equal(hide.ms, 8000);
  hide.fn();
  assert.equal(env.q('.d-hire-toast'), null, 'the toast hides after 8s');

  env.run('hireScan()');
  assert.equal(env.q('.d-hire-toast'), null, 'a seen id does not toast again');
});

test('the toast is dismissible and Review opens the modal', async () => {
  const env = await makeEnv({ ghosts: [['h1', 'R1']] });
  env.ghost('h2', 'R1');
  env.run('hireScan()');
  env.q('.d-hire-toast .d-hire-x').click();
  assert.equal(env.q('.d-hire-toast'), null);
  assert.equal(env.timers.size, 0, 'dismiss clears the hide timer');

  env.ghost('h3', 'R1');
  env.run('hireScan()');
  env.q('.d-hire-toast-review').click();
  assert.equal(env.q('.d-hire-toast'), null);
  assert.ok(env.q('.d-hire-modal'), 'Review opens the modal');
});

test('the badge hides at zero', async () => {
  const env = await makeEnv({ ghosts: [['h1', 'R1']] });
  assert.equal(env.badge.hidden, false);
  env.qa('.d-hire-ghost').forEach((g) => g.remove());
  env.run('hireScan()');
  assert.equal(env.badge.hidden, true);
  assert.equal(env.badge.textContent, '');
});

test('without the model build the fragment stays off', async () => {
  const env = await makeEnv({ noModel: true, ghosts: [['h1', 'R1']] });
  assert.equal(Object.keys(env.doc.listeners).length, 0);
  assert.equal(env.badge.hidden, true);
  assert.equal(env.run('typeof hireToggleCard'), 'undefined');
  assert.equal(env.run('hireMenuItem(function () { throw new Error("no item") }, "R1", function () { return true; })'), null);
});

// --- queue -----------------------------------------------------------------------------
test('the queue lists oldest first and a chip preselects its requester', async () => {
  const env = await makeEnv({ ghosts: [['p1', 'R2'], ['p2', 'R1'], ['p3', 'R2']] });
  const list = [
    proposal({ id: 'p3', requester: 'R2', created_at: iso(T0 + min(2)) }),
    proposal({ id: 'p1', requester: 'R2', created_at: iso(T0) }),
    proposal({ id: 'p2', requester: 'R1', created_at: iso(T0 + min(1)) }),
  ];
  env.doc.fire('click', env.rows.R1.chip);
  const q = env.q('.d-hire-queue');
  assert.ok(q, 'the chip opens the queue');
  assert.equal(q.querySelector('.d-hire-q-note').textContent, 'js.hire.loading');
  env.answer('/session-hire', 200, list);
  const ids = q.querySelectorAll('.d-hire-q-row').map((r) => r.getAttribute('data-hire-id'));
  assert.deepEqual(ids, ['p1', 'p2', 'p3']);
  const sel = q.querySelectorAll('.d-hire-q-row.is-sel');
  assert.equal(sel.length, 1);
  assert.equal(sel[0].getAttribute('data-hire-id'), 'p2', "the chip picks its requester's oldest request");
  assert.equal(env.doc.activeElement, sel[0]);
  assert.equal(q.querySelector('.d-hire-q-note').hidden, true);

  env.doc.fire('click', env.badge);
  const q2 = env.q('.d-hire-queue');
  assert.notEqual(q2, q, 'the badge reopens the queue anchored on itself');
  env.answer('/session-hire', 200, list);
  assert.equal(q2.querySelectorAll('.is-sel').length, 0, 'the badge preselects nothing');

  env.doc.fire('keydown', env.doc.activeElement, { key: 'Escape' });
  assert.equal(env.q('.d-hire-queue'), null, 'Escape closes the queue');
  assert.equal(env.doc.activeElement, env.badge, 'focus returns to the opener');
  assert.equal(env.intervals().length, 0);
});

test('a viewer on another machine sees the local-only note', async () => {
  const env = await makeEnv({ ghosts: [['p1', 'R1']] });
  env.doc.fire('click', env.badge);
  env.answer('/session-hire', 404, {});
  const note = env.q('.d-hire-q-note');
  assert.equal(note.textContent, 'js.hire.lan');
  assert.equal(note.hidden, false);
  assert.ok(note.classList.contains('lan'));
  assert.equal(env.qa('.d-hire-q-row').length, 0);

  env.doc.fire('click', env.q('.d-hire-ghost'));
  env.answer('/session-hire', 404, {});
  assert.equal(env.q('.d-hire-m-note').textContent, 'js.hire.lan');
  assert.equal(env.q('.d-hire-m-body').hidden, true);
  assert.equal(env.q('.d-hire-m-ft').hidden, true, 'no approve or reject without the queue');
});

// --- modal -----------------------------------------------------------------------------
async function openModal(list, opts = {}) {
  const env = await makeEnv({ storage: savedPopover, now: T0, ...opts });
  env.run('hireModalOpen(' + JSON.stringify(list[0].id) + ', null)');
  env.answer('/session-hire', 200, list);
  return env;
}

test('the modal prefills from the request over the popover defaults', async () => {
  const env = await openModal([proposal()]);
  const seg = env.qa('.d-hire-hs [data-harness]');
  assert.deepEqual(seg.map((b) => b.getAttribute('data-harness')), ['claude', 'codex']);
  assert.equal(env.q('.d-hire-hs [data-harness="codex"]').getAttribute('aria-checked'), 'true');
  assert.equal(env.q('.d-hire-hs [data-harness="claude"]').getAttribute('aria-checked'), 'false');
  assert.deepEqual(plain(env.rowsSets.at(-1)), { harness: 'codex', model: 'gpt-5.5', effort: 'medium', mode: 'danger-full-access', provider: '' });
  assert.equal(env.q('.d-hire-label').value, 'triage');
  assert.equal(env.q('.d-hire-who').textContent, 'alpha');
  assert.equal(env.q('.d-hire-rid').textContent, 'id:R1');
  assert.equal(env.q('.d-hire-seen').textContent, 'claude · opus');
  assert.equal(env.q('.d-hire-reason').textContent, 'Split the flaky test triage');
  assert.equal(env.q('.d-hire-ctx').open, false, 'recovery context starts collapsed');
  assert.equal(env.q('.d-hire-ctx-n').textContent, 'js.hire.ctx.chars#6');
  assert.equal(env.q('.d-hire-path').textContent, '/repo/wt-a');
  assert.equal(env.q('.d-hire-pos').textContent, 'js.hire.pager(1|1)');
  const req = env.q('.d-hire-req');
  assert.equal(req.textContent, 'js.hire.requested(codex · gpt-5.5)');
  assert.equal(req.classList.contains('is-changed'), false);
  assert.equal(env.doc.activeElement, env.q('.d-hire-modal'));
});

test("the owner's edits win in the approve body", async () => {
  const env = await openModal([proposal(), proposal({ id: 'p2', created_at: iso(T0 + min(1)) })]);
  const R = env.hire.modal.rows;
  R.model.value = 'oai gpt-5';
  R.effort.value = 'low';
  env.rowsChanged();
  const label = env.q('.d-hire-label');
  label.value = '  mine  ';
  label.fire('input');
  assert.equal(env.q('.d-hire-req').textContent, 'js.hire.requested(codex · gpt-5.5) · js.hire.changed');
  assert.ok(env.q('.d-hire-req').classList.contains('is-changed'));

  // A redraw (choices refresh) keeps the owner's edits.
  env.run('hireModalDraw()');
  assert.equal(env.hire.modal.rows.model.value, 'oai gpt-5');

  env.q('.d-hire-approve').click();
  const [post] = env.pending('/session-hire/p1/approve');
  assert.deepEqual(plain(post.body), {
    harness: 'codex', provider: 'oai', model: 'gpt-5', effort: 'low', label: 'mine',
    permission_mode: 'danger-full-access', plugin_isolation: 'isolated',
  });
  assert.equal(env.q('.d-hire-approve').disabled, true, 'busy while the request runs');
  env.answer('/session-hire/p1/approve', 200, { session: 's-1', label: 'mine' });
  assert.deepEqual(env.toasts, ['js.hire.created(mine)']);
  assert.equal(env.hire.modal.p.id, 'p2', 'approval advances the pager');
  assert.equal(env.q('.d-hire-pos').textContent, 'js.hire.pager(1|1)');
  assert.equal(env.pending('/session-hire').length, 1, 'approval refetches the queue');
});

test('picking another harness re-prefills from its defaults', async () => {
  const env = await openModal([proposal()]);
  env.q('.d-hire-hs [data-harness="claude"]').click();
  assert.equal(env.q('.d-hire-hs [data-harness="claude"]').getAttribute('aria-checked'), 'true');
  assert.deepEqual(plain(env.rowsSets.at(-1)), { harness: 'claude', model: 'sonnet', effort: 'high', mode: 'plan', provider: '' });
  assert.ok(env.q('.d-hire-req').classList.contains('is-changed'));
  assert.equal(env.q('.d-hire-label').value, 'triage');
});

test('a held provider-qualified model submits with empty catalog choices', async () => {
  // The saved werk default carries a provider-qualified model; the harness
  // advertises no models, so the row must hold the value and submit it split.
  const storage = {
    'ws.dashboard.newSession': JSON.stringify({
      harness: 'werk',
      harnesses: { werk: { model: 'same', provider: 'openai', effort: 'high', mode: 'default', iso: 'default' } },
    }),
  };
  const env = await openModal([proposal({ harness: 'werk', model: '', effort: '' })], { storage });
  assert.equal(env.hire.modal.rows.model.value, 'openai same');
  env.q('.d-hire-approve').click();
  const [post] = env.pending('/session-hire/p1/approve');
  assert.deepEqual(plain(post.body), {
    harness: 'werk', provider: 'openai', model: 'same', effort: 'high', label: 'triage',
    permission_mode: 'default', plugin_isolation: 'default',
  });
});

test('reject sends the trimmed reason, or none', async () => {
  const env = await openModal([proposal(), proposal({ id: 'p2', created_at: iso(T0 + min(1)) })]);
  env.q('.d-hire-reject').click();
  assert.deepEqual(plain(env.pending('/session-hire/p1/reject')[0].body), { reason: '' });
  env.answer('/session-hire/p1/reject', 200, {});
  assert.deepEqual(env.toasts, ['js.hire.rejected']);
  assert.equal(env.hire.modal.p.id, 'p2');
  env.q('.d-hire-rreason').value = '  duplicate of p1 ';
  env.q('.d-hire-reject').click();
  assert.deepEqual(plain(env.pending('/session-hire/p2/reject')[0].body), { reason: 'duplicate of p1' });
  env.answer('/session-hire/p2/reject', 200, {});
  assert.equal(env.q('.d-hire-modal'), null, 'the last request settled closes the modal');
});

test('close is inert while approve is in flight; the outcome still lands', async () => {
  const env = await openModal([proposal(), proposal({ id: 'p2', created_at: iso(T0 + min(1)) })]);
  env.q('.d-hire-approve').click();
  env.pending('/session-hire/p1/approve');
  env.q('.d-hire-scrim').fire('keydown', { key: 'Escape' });
  env.q('.d-hire-scrim').fire('click');
  env.q('.d-hire-m-hd .d-hire-x').click();
  assert.ok(env.q('.d-hire-modal'), 'X, Escape and scrim do nothing while busy');
  env.answer('/session-hire/p1/approve', 200, { session: 's-1', label: 'mine' });
  assert.equal(env.toasts.length, 1, 'the outcome is surfaced');
  assert.equal(env.hire.modal.p.id, 'p2');
  env.q('.d-hire-m-hd .d-hire-x').click();
  assert.equal(env.q('.d-hire-modal'), null, 'close works again once idle');
});

test('a request closed elsewhere says so and refetches; other errors show inline', async () => {
  const env = await openModal([proposal()]);
  env.q('.d-hire-approve').click();
  env.answer('/session-hire/p1/approve', 409, { id: 'p1', status: 'rejected' });
  assert.equal(env.q('.d-hire-err').textContent, 'js.hire.closed');
  assert.equal(env.q('.d-hire-err').hidden, false);
  assert.equal(env.pending('/session-hire').length, 1, 'a 409 refetches the queue');
  env.answer('/session-hire', 200, [proposal()]);

  env.q('.d-hire-approve').click();
  env.answer('/session-hire/p1/approve', 400, {}, 'unknown harness\n');
  assert.equal(env.q('.d-hire-err').textContent, 'unknown harness');
  assert.ok(env.q('.d-hire-modal'), 'errors keep the modal open');
  env.q('.d-hire-reject').click();
  env.answer('/session-hire/p1/reject', 0, {});
  assert.equal(env.q('.d-hire-err').textContent, 'js.post.unreachable');
});

test('the countdown follows the injected clock and stops with the modal', async () => {
  const env = await openModal([proposal()]);
  const exp = env.q('.d-hire-exp');
  assert.equal(exp.textContent, 'js.hire.expires(10:00)');
  assert.equal(exp.classList.contains('soon'), false);
  assert.equal(env.intervals().length, 1, 'one countdown timer while open');

  env.now = T0 + min(6) + 500;
  env.tick();
  assert.equal(exp.textContent, 'js.hire.expires(04:00)');
  assert.ok(exp.classList.contains('soon'), 'under five minutes is soon');
  env.now = T0 + min(11);
  env.tick();
  assert.equal(exp.textContent, 'js.hire.expired');

  env.q('.d-hire-scrim').fire('keydown', { key: 'Escape' });
  assert.equal(env.q('.d-hire-modal'), null, 'Escape closes the modal');
  assert.equal(env.intervals().length, 0, 'the timer stops with the modal');
});

test('the close button and a scrim click close the modal', async () => {
  const env = await openModal([proposal()]);
  env.q('.d-hire-modal').fire('click');
  assert.ok(env.q('.d-hire-modal'), 'a click inside the box keeps it');
  env.q('.d-hire-scrim').fire('click');
  assert.equal(env.q('.d-hire-modal'), null);
  env.run('hireModalOpen("p1", null)');
  env.answer('/session-hire', 200, [proposal()]);
  env.q('.d-hire-m-hd .d-hire-x').click();
  assert.equal(env.q('.d-hire-modal'), null);
});

test('queue rows show countdowns that turn soon', async () => {
  const env = await makeEnv({ now: T0, ghosts: [['p1', 'R1']] });
  env.doc.fire('click', env.badge);
  env.answer('/session-hire', 200, [proposal({ expires_at: iso(T0 + min(3)) })]);
  const cd = env.q('.d-hire-q-row .d-hire-cd');
  assert.equal(cd.textContent, '03:00');
  assert.ok(cd.classList.contains('soon'));
  env.q('.d-hire-q-row').click();
  assert.equal(env.q('.d-hire-queue'), null, 'a row opens the modal in place of the queue');
  assert.ok(env.q('.d-hire-modal'));
});

// --- root switch -------------------------------------------------------------------------
// The item's description lives in .d-hire-mi-why, not in a native tooltip.
function assertWhy(item, key, hidden) {
  const why = item.querySelector('.d-hire-mi-why');
  assert.ok(why.id, 'the description has an id to point at');
  assert.equal(item.getAttribute('aria-describedby'), why.id);
  assert.equal(item.getAttribute('aria-label'), 'js.hire.root.title');
  assert.equal(item.title, '');
  assert.equal(why.textContent, key);
  assert.equal(why.hidden, hidden);
}

for (const [name, meta, key] of [
  ['nested', { enabled: false, locked: 'nested' }, 'js.hire.root.lock.nested'],
  ['hired', { enabled: false, hired: true, locked: 'hired' }, 'js.hire.root.lock.hired'],
  ['ended', { enabled: true, locked: 'ended' }, 'js.hire.root.lock.ended'],
]) {
  test('the root switch is disabled for a ' + name + ' session', async () => {
    const env = await makeEnv();
    const menu = env.doc.body.appendChild(env.ctx.mk('div', 'rmenu'));
    env.ctx.__menu = menu;
    const item = env.run('hireMenuItem(function (icon, text, fn) { var b = rpBtn("rmi", text); b.addEventListener("click", fn); return __menu.appendChild(b); }, "R1", function () { return true; })');
    assert.equal(item.hidden, true);
    env.answer('/s/R1/hiring', 200, meta);
    assert.equal(item.hidden, false);
    assert.equal(item.getAttribute('aria-disabled'), 'true');
    assert.equal(item.getAttribute('aria-checked'), 'false');
    assertWhy(item, key, false);
    item.click();
    assert.equal(env.pending('/s/R1/hiring').length, 0);
  });
}

test('the root switch is enabled for a plain root session and posts the flip', async () => {
  const env = await makeEnv();
  const menu = env.doc.body.appendChild(env.ctx.mk('div', 'rmenu'));
  env.ctx.__menu = menu;
  const item = env.run('hireMenuItem(function (icon, text, fn) { var b = rpBtn("rmi", text); b.addEventListener("click", fn); return __menu.appendChild(b); }, "R2", function () { return true; })');
  env.answer('/s/R2/hiring', 200, { enabled: false });
  assert.equal(item.hidden, false);
  assert.equal(item.hasAttribute('aria-disabled'), false);
  assert.equal(item.getAttribute('aria-checked'), 'false');
  assert.equal(item.querySelector('.d-hire-mi-sw').getAttribute('data-on'), 'false');
  assertWhy(item, 'js.hire.root.desc', true);
  item.click();
  assert.deepEqual(plain(env.pending('/s/R2/hiring')[0].body), { enabled: true });
  env.answer('/s/R2/hiring', 200, { enabled: true });
  assert.equal(item.getAttribute('aria-checked'), 'true');
  assert.equal(item.querySelector('.d-hire-mi-sw').getAttribute('data-on'), 'true');
  item.click();
  assert.deepEqual(plain(env.pending('/s/R2/hiring')[0].body), { enabled: false });
  env.answer('/s/R2/hiring', 409, {}, 'session is nested\n');
  assert.equal(env.toasts[env.toasts.length - 1], 'session is nested');
  assert.equal(item.getAttribute('aria-checked'), 'true', 'a refused flip keeps the state');

  const other = env.run('hireMenuItem(function (icon, text, fn) { var b = rpBtn("rmi", text); b.addEventListener("click", fn); return __menu.appendChild(b); }, "R3", function () { return true; })');
  assert.equal(other.hidden, true);
  env.answer('/s/R3/hiring', 200, { enabled: true });
  assert.equal(other.hidden, false);
  assert.equal(other.hasAttribute('aria-disabled'), false);
  assert.equal(other.getAttribute('aria-checked'), 'true');
  assert.equal(other.querySelector('.d-hire-mi-sw').getAttribute('data-on'), 'true');
  other.click();
  assert.deepEqual(plain(env.pending('/s/R3/hiring')[0].body), { enabled: false });

  const gone = env.run('hireMenuItem(function (icon, text, fn) { var b = rpBtn("rmi", text); b.addEventListener("click", fn); return __menu.appendChild(b); }, "R4", function () { return true; })');
  env.answer('/s/R4/hiring', 404, {});
  assert.equal(gone.hidden, true, 'a viewer on another machine gets no switch');
});
