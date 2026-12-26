const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const { readAssetSource } = require('./testdata/asset-source.cjs');

const winSrc = readAssetSource('wsdashboard', 'dashboard-audit-window.js');
const ctrlSrc = readAssetSource('wsdashboard', 'dashboard-audit.js');

const enTable = JSON.parse(fs.readFileSync(__dirname + '/../wsi18n/tables/en.json', 'utf8'));
// The shipped English strings, for assertions on composed metric text.
const enT = (key, ...args) => (enTable[key] || key).replace(/\{(\d+)\}/g, (_, i) => String(args[Number(i)]));
const settle = async () => { for (let i = 0; i < 100; i++) await Promise.resolve(); };
const jsonAnswer = (body) => ({ ok: true, status: 200, async json() { return JSON.parse(JSON.stringify(body)); } });

function loadAuditWindowHelpers() {
  const ctx = {
    Math,
    Number,
    String,
    Array,
    Object,
    JSON,
    Map,
    Set,
    isFinite,
    wsT(key, a, b) {
      let s = key;
      if (a !== undefined) s += ':' + a;
      if (b !== undefined) s += ':' + b;
      return s;
    }
  };
  vm.createContext(ctx);
  // Extract pure helper functions from dashboard-audit-window.js before auBuildWindowDOM.
  const endIdx = winSrc.indexOf('  function auBuildWindowDOM(');
  vm.runInContext(winSrc.slice(0, endIdx), ctx);
  // The meta grid shares this predicate with the fetch fragment of the same bundle.
  const sumIdx = ctrlSrc.indexOf('  function auIsResultSummary(');
  vm.runInContext(ctrlSrc.slice(sumIdx, ctrlSrc.indexOf('\n  }\n', sumIdx) + 4), ctx);
  return ctx;
}

test('auFmtBytes and auFmtSpan format ranges cleanly', () => {
  const h = loadAuditWindowHelpers();
  assert.equal(h.auFmtBytes(0), '0 B');
  assert.equal(h.auFmtBytes(512), '512 B');
  assert.equal(h.auFmtBytes(2048), '2.0 KB');
  assert.equal(h.auFmtBytes(2 * 1024 * 1024), '2.0 MB');
  assert.equal(h.auFmtSpan(0), '');
  assert.equal(h.auFmtSpan(45), '<0.1s');
  assert.equal(h.auFmtSpan(1250), '1.3s');
  assert.equal(h.auFmtSpan(15000), '15s');
  assert.equal(h.auFmtSpan(75000), '1m 15s');
});

test('Decision (610): token growth deduplicates parallel request_id siblings and skips nulls', () => {
  const h = loadAuditWindowHelpers();
  const seen = Object.create(null);

  // Parallel calls share request_id: first gets +delta, second gets "·".
  const first = h.auTokenGrowthDisplay({ request_id: 'req-1', ctx_before: 10000, ctx_after: 12400 }, seen);
  assert.equal(first.text, '+2.4k');
  assert.equal(first.sibling, false);
  assert.equal(first.delta, 2400);

  const second = h.auTokenGrowthDisplay({ request_id: 'req-1', ctx_before: 10000, ctx_after: 12400 }, seen);
  assert.equal(second.text, '·');
  assert.equal(second.sibling, true);
  assert.equal(second.delta, null);

  // Missing ctx_before or ctx_after produces blank regardless of request_id.
  const nullBefore = h.auTokenGrowthDisplay({ request_id: 'req-2', ctx_before: null, ctx_after: 12400 }, seen);
  assert.equal(nullBefore.text, '');
  const nullAfter = h.auTokenGrowthDisplay({ request_id: 'req-3', ctx_before: 12400, ctx_after: null }, seen);
  assert.equal(nullAfter.text, '');
});

test('auRenderBodyContent handles redactions, stored_trunc, seam seen-cut, search hits, and loadmore', () => {
  const h = loadAuditWindowHelpers();
  // Head = "line1 ***\n" (10 bytes), Tail = "tail line here\n" (15 bytes), original 100 bytes.
  // Redaction at byte offset 6 in head ("***"), seen cut at exact seam (10 bytes).
  const ev = {
    id: 'ev1',
    model_seen: true,
    in: 'line1 ***\ntail line here\n',
    redactions: [{ field: 'in', offset: 6, rule: 'api-key', length: 32, count: 1 }],
    stored_trunc: { in: { original_bytes: 100, head_bytes: 10, tail_bytes: 15 } },
    seen: { in: 10 },
    truncated: true,
    range: { in: { offset: 25, total: 200 } }
  };
  const res = h.auRenderBodyContent(ev, 'in', { search: 'tail', activeMatch: 0, wrap: true, matches: { in: { spans: [{ line: 2, start: 0, end: 4 }] } } });
  assert.equal(res.matchCount, 1);
  assert.ok(res.html.includes('class="au-code au-wrap"'));
  assert.ok(res.html.includes('🔒 api-key · 32B'));
  assert.ok(res.html.includes('au-trunc-row'));
  assert.ok(res.html.includes('au-seencut-badge'));
  assert.ok(res.html.includes('au-unseen'));
  assert.ok(res.html.includes('class="au-hit au-hit-cur"'));
  assert.ok(res.html.includes('data-au-more="in"'));
});

test('auRenderRawTab differentiates mapped envelopes from other events', () => {
  const h = loadAuditWindowHelpers();
  const mapped = h.auRenderRawTab({ id: 'e1', kind: 'tool_call', harness: 'claude', in: 'foo', raw: 'ignored' }, {});
  assert.ok(mapped.html.includes('js.audit.raw.normalized.title'));
  assert.ok(!mapped.plainText.includes('ignored'));

  const other = h.auRenderRawTab({ id: 'e2', kind: 'other', harness: 'pi', raw: '{"raw":true}' }, {});
  assert.ok(other.html.includes('js.audit.raw.other.title'));
  assert.equal(other.plainText, '{"raw":true}');
});

test('controller module has valid syntax and exposes WsAudit surface', () => {
  const fn = new Function(winSrc + '\n' + ctrlSrc);
  assert.equal(typeof fn, 'function');
  assert.ok(ctrlSrc.includes('AU_PIN_MAX = 4'));
  assert.ok(ctrlSrc.includes('AU_PIN_STEP = 24'));
});

function loadAuditControllerHarness(fetchImpl) {
  function makeEl(tag) {
    const attrs = Object.create(null);
    const cls = new Set();
    const listeners = Object.create(null);
    const el = {
      tagName: String(tag || 'DIV').toUpperCase(),
      children: [],
      parentNode: null,
      style: {},
      hidden: false,
      tabIndex: 0,
      textContent: '',
      title: '',
      value: '',
      isConnected: true,
      classList: {
        add: (...names) => names.forEach(n => cls.add(n)),
        remove: (...names) => names.forEach(n => cls.delete(n)),
        toggle: (n, f) => { if (f === undefined) f = !cls.has(n); if (f) cls.add(n); else cls.delete(n); return f; },
        contains: (n) => cls.has(n)
      },
      set className(v) { cls.clear(); String(v || '').split(/\s+/).filter(Boolean).forEach(n => cls.add(n)); },
      get className() { return Array.from(cls).join(' '); },
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return k in attrs ? attrs[k] : null; },
      removeAttribute(k) { delete attrs[k]; },
      hasAttribute(k) { return k in attrs; },
      toggleAttribute(k, f) { if (f) attrs[k] = ''; else delete attrs[k]; return !!f; },
      appendChild(child) { child.parentNode = el; el.children.push(child); return child; },
      removeChild(child) { el.children = el.children.filter(c => c !== child); child.parentNode = null; return child; },
      addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
      dispatchEvent(ev) {
        ev.target = ev.target || el;
        (listeners[ev.type] || []).slice().forEach(fn => fn(ev));
      },
      focus() { doc.activeElement = el; },
      select() {},
      contains(other) {
        let cur = other;
        while (cur) { if (cur === el) return true; cur = cur.parentNode; }
        return false;
      },
      matches(sel) {
        for (const part of String(sel).split(',').map(s => s.trim())) {
          if (part === '.au-win' && cls.has('au-win')) return true;
          if (part === '.au-scrim' && cls.has('au-scrim')) return true;
          if (part === '.au-sheet-backdrop' && cls.has('au-sheet-backdrop')) return true;
          if (part === '.au-row[data-call]' && cls.has('au-row') && ('data-call' in attrs)) return true;
          if (part === '.au-row[data-call]:not([data-au-hydrated])' && cls.has('au-row') && ('data-call' in attrs) && !('data-au-hydrated' in attrs)) return true;
          if (part === 'summary' && el.tagName === 'SUMMARY') return true;
          if (part === 'a[href]' && el.tagName === 'A' && ('href' in attrs)) return true;
          if (part === 'article.mail-block' && el.tagName === 'ARTICLE' && cls.has('mail-block')) return true;
          if (part === '.au-hid[data-event-id]' && cls.has('au-hid') && ('data-event-id' in attrs)) return true;
          if (part === '.au-do-head[data-do-group]' && cls.has('au-do-head') && ('data-do-group' in attrs)) return true;
          if (part === '.au-open-call[data-call]' && cls.has('au-open-call') && ('data-call' in attrs)) return true;
          if (part === '.au-lens' && cls.has('au-lens')) return true;
          if (part === '.mbody' && cls.has('mbody')) return true;
          if (part === '.wake-body' && cls.has('wake-body')) return true;
          if (part === '.mpeer' && cls.has('mpeer')) return true;
          if (part === '.mfirst' && cls.has('mfirst')) return true;
          if (part === 'time' && el.tagName === 'TIME') return true;
          if (part === '.au-tok' && cls.has('au-tok')) return true;
        }
        return false;
      },
      closest(sel) {
        let cur = el;
        while (cur) { if (cur.matches && cur.matches(sel)) return cur; cur = cur.parentNode; }
        return null;
      },
      querySelector(sel) { return el.querySelectorAll(sel)[0] || null; },
      querySelectorAll(sel) {
        const out = [];
        const parts = String(sel).split(',').map(s => s.trim());
        const visit = (node) => {
          for (const c of node.children || []) {
            if (sel === '.au-row[data-call]' && c.matches(sel)) out.push(c);
            else if (sel === '#convo .au-row[data-call]:not([data-au-hydrated])' && c.matches('.au-row[data-call]:not([data-au-hydrated])')) out.push(c);
            else if (sel === '.au-mk use') {
              if (c.classList && c.classList.contains('au-mk')) {
                for (const sub of c.querySelectorAll('use')) out.push(sub);
              }
            }
            else if (parts.some(p => (p === 'time' && c.tagName === 'TIME') || (p.startsWith('.') && c.classList && c.classList.contains(p.slice(1).split(/[\s\[]/)[0])))) out.push(c);
            else if (sel === 'use' && c.tagName === 'USE') out.push(c);
            visit(c);
          }
        };
        visit(el);
        return out;
      },
      getBoundingClientRect() { return { left: 40, top: 60, width: 600, height: 500, right: 640, bottom: 560 }; },
      set innerHTML(_) {}
    };
    return el;
  }

  const root = makeEl('HTML');
  root.setAttribute('data-rid', 's1');
  const body = makeEl('BODY');
  const convo = makeEl('DIV');
  convo.id = 'convo';
  body.appendChild(convo);
  root.appendChild(body);
  const docListeners = Object.create(null);
  const doc = {
    documentElement: root,
    body,
    activeElement: body,
    createElement: makeEl,
    querySelector: (s) => s === '#convo' ? convo : null,
    addEventListener(type, fn) { (docListeners[type] = docListeners[type] || []).push(fn); },
    dispatchEvent(ev) {
      for (const fn of (docListeners[ev.type] || []).slice()) fn(ev);
    }
  };
  const ctx = {
    Math, Number, String, Array, Object, JSON, Map, Set, Promise, Error, isFinite, URL,
    encodeURIComponent, setTimeout, clearTimeout,
    innerWidth: 1440,
    innerHeight: 900,
    CustomEvent: function (name) { this.type = name; },
    wsT: (k) => k,
    toast: () => {},
    fetch: fetchImpl,
    addEventListener() {},
    removeEventListener() {},
    $: (id) => id === 'convo' ? convo : null,
    q: (sel, base) => (base || doc.body).querySelectorAll(sel),
    root, doc, rid: 's1'
  };
  ctx.window = ctx;
  ctx.document = doc;
  vm.createContext(ctx);
  vm.runInContext(winSrc + '\n' + ctrlSrc, ctx);
  return { ctx, doc, convo, makeEl };
}

function makeCallRow(makeEl, cid) {
  const row = makeEl('LI');
  row.className = 'au-row au-done';
  row.setAttribute('data-call', cid);
  for (const c of ['au-mk', 'au-tool', 'au-args', 'au-att', 'au-dur', 'au-tok']) {
    const sp = makeEl('SPAN');
    sp.className = c;
    row.appendChild(sp);
  }
  return row;
}

test('audit JSON display formats objects and arrays and preserves source-coordinate views', () => {
  const h = loadAuditWindowHelpers();
  for (const value of [{ nested: { text: '<safe>' } }, [1, { ok: true }]]) {
    const source = JSON.stringify(value);
    for (const field of ['in', 'out']) {
      const result = h.auRenderBodyContent({ [field]: source }, field, {});
      assert.equal(result.plainText, JSON.stringify(value, null, 2));
      assert.ok(result.html.includes('au-wrap'));
      assert.ok(result.html.includes('data-line="2"'));
      assert.ok(!result.html.includes('<safe>'));
    }
    assert.equal(h.auRenderBodyContent({ in: JSON.stringify(source) }, 'in', {}).plainText, JSON.stringify(value, null, 2));
    for (const opts of [{ search: 'nested' }, { matches: { in: { spans: [] } } }]) {
      assert.equal(h.auRenderBodyContent({ in: source }, 'in', opts).plainText, source);
    }
    assert.equal(h.auRenderBodyContent({ raw: source }, 'raw', {}).plainText, source);
    assert.equal(h.auRenderBodyContent({ in: source, seen: { in: 2 } }, 'in', {}).plainText, source);
  }
  for (const source of [' prose\ntext ', '{invalid}', '42', 'true', '"hello"', '{"a":1}\n{"b":2}', '{"big":"' + 'x'.repeat(262144) + '"}']) {
    assert.equal(h.auRenderBodyContent({ in: source }, 'in', {}).plainText, source);
  }
});

test('audit JSON preserves numeric tokens and bounds depth and expanded output', () => {
  const h = loadAuditWindowHelpers();
  const source = '{"id":9007199254740993,"amount":1e400,"zero":-0,"decimal":0.123456789012345678901,"escaped":"\\u0061"}';
  const expected = '{\n  "id": 9007199254740993,\n  "amount": 1e400,\n  "zero": -0,\n  "decimal": 0.123456789012345678901,\n  "escaped": "\\u0061"\n}';
  for (const body of [source, JSON.stringify(source)]) {
    const result = h.auRenderBodyContent({ in: body }, 'in', {});
    assert.equal(result.plainText, expected, 'Copy receives exact displayed tokens');
    for (const token of ['9007199254740993', '1e400', '-0', '0.123456789012345678901', '\\u0061']) {
      assert.ok(result.html.includes(token));
    }
  }
  const deep = '['.repeat(1000) + '0' + ']'.repeat(1000);
  const wide = '['.repeat(63) + '[' + Array(5000).fill('0').join(',') + ']' + ']'.repeat(63);
  for (const body of [deep, wide, JSON.stringify(deep)]) {
    assert.equal(h.auPrettyJSON(body), body);
    assert.equal(h.auRenderBodyContent({ in: body }, 'in', {}).plainText, body);
  }
  for (const invalid of ['[01]', '[1,]', '{"a" 1}', '["\\x00"]']) assert.equal(h.auPrettyJSON(invalid), invalid);
  assert.equal(h.auPrettyJSON('[]'), '[]');
  assert.equal(h.auPrettyJSON('{}'), '{}');
});

test('audit windows start wrapped and explicit wrap off remains off on rerender', () => {
  const h = loadAuditControllerHarness(() => new Promise(() => {}));
  h.ctx.WsAudit.openEvent('wrap');
  const win = h.ctx.WsAudit.windows()[0];
  assert.equal(win.wrap, true);
  const btn = h.makeEl('BUTTON');
  btn.className = 'au-wrap-btn';
  btn.matches = (sel) => sel === '.au-wrap-btn';
  win.el.appendChild(btn);
  const panel = h.makeEl('DIV');
  panel.className = 'au-panel';
  let html = '';
  Object.defineProperty(panel, 'innerHTML', { set(value) { html = value; } });
  win.el.appendChild(panel);
  win.activeEnvelope = { in: '{"ok":true}' };
  win.loading = false;
  h.ctx.auRenderWindowBody(win);
  assert.equal(btn.getAttribute('aria-pressed'), 'true');
  assert.ok(html.includes('au-wrap'));
  win.el.dispatchEvent({ type: 'click', target: btn });
  assert.equal(win.wrap, false);
  assert.equal(btn.getAttribute('aria-pressed'), 'false');
  assert.ok(!html.includes('au-wrap'));
  h.ctx.auRenderWindowBody(win);
  assert.equal(win.wrap, false);
  win.pinned = true;
  h.ctx.WsAudit.openEvent('second');
  assert.equal(h.ctx.WsAudit.windows().length, 2);
  assert.equal(h.ctx.WsAudit.windows()[1].wrap, true);
});

test('hydration pages backward across before cursors and refreshes forward via after cursor', async () => {
  const urls = [];
  const pages = {
    '': {
      events: [{ id: 'e2', seq: 2, kind: 'tool_call', call_id: 'c2', duration_ms: 100, request_id: 'r2', ctx_before: 1000, ctx_after: 1500 }],
      before: 'e2', after: 'e2', end: false
    },
    'before=e2': {
      events: [{ id: 'e1', seq: 1, kind: 'tool_call', call_id: 'c1', duration_ms: 50, request_id: 'r1', ctx_before: 500, ctx_after: 1000 }],
      before: 'e1', after: 'e1', end: true
    },
    'after=e2': {
      events: [{ id: 'e3', seq: 3, kind: 'tool_call', call_id: 'c3', duration_ms: 25, request_id: 'r3', ctx_before: 1500, ctx_after: 2000 }],
      before: 'e3', after: 'e3', end: false
    }
  };
  const h = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    assert.ok(url.includes('kinds=tool_call,tool_result&n=500'), 'requests tool_call,tool_result with n=500: ' + url);
    const u = new URL('http://localhost' + url);
    const key = u.searchParams.get('before') ? 'before=' + u.searchParams.get('before')
      : u.searchParams.get('after') ? 'after=' + u.searchParams.get('after') : '';
    return { ok: true, status: 200, async json() { return pages[key]; } };
  });

  const r1 = makeCallRow(h.makeEl, 'c1');
  const r2 = makeCallRow(h.makeEl, 'c2');
  const rMissing = makeCallRow(h.makeEl, 'c_missing');
  h.convo.appendChild(r1);
  h.convo.appendChild(r2);
  h.convo.appendChild(rMissing);

  await h.ctx.WsAudit.hydrate();
  assert.equal(urls.length, 2, 'walks initial page then before cursor page');
  assert.equal(r1.getAttribute('data-au-hydrated'), '1');
  assert.equal(r2.getAttribute('data-au-hydrated'), '1');
  assert.equal(rMissing.getAttribute('data-au-hydrated'), '1', 'marks remaining unmatched rows only after state.end=true');

  // Append a live call row and verify forward refresh uses after=e2 (newest, not e1)
  const r3 = makeCallRow(h.makeEl, 'c3');
  h.convo.appendChild(r3);
  await h.ctx.WsAudit.hydrate();
  assert.equal(urls.length, 3);
  assert.ok(urls[2].includes('&after=e2'), 'live refresh uses after=e2: ' + urls[2]);
  assert.equal(r3.getAttribute('data-au-hydrated'), '1');
});

test('scheduleHydration refreshes live rows when st.end is true and after empty initial session', async () => {
  // Case 1: initial fetch ends with end:true, then live row c2 arrives via scheduleHydration()
  const urls1 = [];
  const h1 = loadAuditControllerHarness(async (url) => {
    urls1.push(url);
    const u = new URL('http://localhost' + url);
    if (u.searchParams.get('after') === 'e1') {
      return {
        ok: true, status: 200,
        async json() {
          return {
            events: [{ id: 'e2', seq: 2, kind: 'tool_call', call_id: 'c2', duration_ms: 42 }],
            before: 'e2', after: 'e2', end: false
          };
        }
      };
    }
    return {
      ok: true, status: 200,
      async json() {
        return {
          events: [{ id: 'e1', seq: 1, kind: 'tool_call', call_id: 'c1', duration_ms: 15 }],
          before: 'e1', after: 'e1', end: true
        };
      }
    };
  });
  const c1 = makeCallRow(h1.makeEl, 'c1');
  h1.convo.appendChild(c1);
  h1.ctx.WsAudit.scheduleHydration();
  await new Promise((r) => setTimeout(r, 20));
  assert.equal(urls1.length, 1);
  assert.equal(c1.getAttribute('data-au-hydrated'), '1');

  const c2 = makeCallRow(h1.makeEl, 'c2');
  h1.convo.appendChild(c2);
  h1.ctx.WsAudit.scheduleHydration();
  assert.equal(c2.getAttribute('data-au-hydrated'), null, 'scheduleHydration must not pre-mark unmatched live row before forward walk');
  await new Promise((r) => setTimeout(r, 20));
  assert.equal(urls1.length, 2, 'forward after= fetch executes for newly appended live row');
  assert.ok(urls1[1].includes('&after=e1'), 'forward walk uses after=e1: ' + urls1[1]);
  assert.equal(c2.getAttribute('data-au-hydrated'), '1');
  assert.equal(c2.querySelector('.au-dur').textContent, '<0.1s');
  assert.equal(c2.querySelector('.au-dur').title, '42 ms');

  // Case 2: initial fetch returns events:[], end:true (empty session), then live row c1 arrives
  const urls2 = [];
  let callIdx = 0;
  const h2 = loadAuditControllerHarness(async (url) => {
    urls2.push(url);
    callIdx++;
    if (callIdx === 1) {
      return { ok: true, status: 200, async json() { return { events: [], before: '', after: '', end: true }; } };
    }
    return {
      ok: true, status: 200,
      async json() {
        return {
          events: [{ id: 'e10', seq: 1, kind: 'tool_call', call_id: 'c1', duration_ms: 88 }],
          before: 'e10', after: 'e10', end: true
        };
      }
    };
  });
  const seed = makeCallRow(h2.makeEl, 'c_seed');
  h2.convo.appendChild(seed);
  h2.ctx.WsAudit.scheduleHydration();
  await new Promise((r) => setTimeout(r, 20));
  assert.equal(urls2.length, 1);
  assert.equal(seed.getAttribute('data-au-hydrated'), '1');

  const liveRow = makeCallRow(h2.makeEl, 'c1');
  h2.convo.appendChild(liveRow);
  h2.ctx.WsAudit.scheduleHydration();
  await new Promise((r) => setTimeout(r, 20));
  assert.equal(urls2.length, 2, 'empty initial session fetches fresh latest page when live row arrives');
  assert.equal(liveRow.getAttribute('data-au-hydrated'), '1');
  assert.equal(liveRow.querySelector('.au-dur').textContent, '<0.1s');
  assert.equal(liveRow.querySelector('.au-dur').title, '88 ms');
});

test('hydration leaves rows unhydrated on 503 so retry succeeds, and resets once on 410 stale cursor', async () => {
  let attempt = 0;
  const urls = [];
  const h = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    attempt++;
    if (attempt === 1) {
      return { ok: false, status: 503, async text() { return 'unavailable'; } };
    }
    if (attempt === 2) {
      return {
        ok: true, status: 200,
        async json() { return { events: [], before: 'stale', after: 'stale', end: false }; }
      };
    }
    if (attempt === 3 && url.includes('before=stale')) {
      return { ok: false, status: 410, async text() { return 'stale_cursor'; } };
    }
    return {
      ok: true, status: 200,
      async json() {
        return {
          events: [{ id: 'e10', seq: 10, kind: 'tool_call', call_id: 'c10', duration_ms: 80 }],
          before: 'e10', after: 'e10', end: true
        };
      }
    };
  });

  const r10 = makeCallRow(h.makeEl, 'c10');
  h.convo.appendChild(r10);

  // First attempt hits 503 -> must NOT mark hydrated
  await h.ctx.WsAudit.hydrate();
  assert.equal(r10.getAttribute('data-au-hydrated'), null, '503 leaves row unhydrated for retry');

  // Retry hits empty page 1 + 410 stale cursor -> resets cursors cleanly and fetches page fresh
  await h.ctx.WsAudit.hydrate();
  assert.equal(r10.getAttribute('data-au-hydrated'), '1', 'retry succeeds after 503 and single 410 reset');
});

test('Decision (605) & (3822): ArrowLeft/ArrowRight stay scoped to .au-win while Escape closes unpinned .au-win globally', () => {
  const h = loadAuditControllerHarness(async () => ({ ok: true, status: 200, async json() { return { call: null, events: [] }; } }));
  const r1 = makeCallRow(h.makeEl, 'c1');
  h.convo.appendChild(r1);
  h.ctx.WsAudit.openCall('c1', r1);
  assert.equal(h.ctx.WsAudit.windows().length, 1);

  const outsideTarget = h.makeEl('TEXTAREA');
  let prevented = false;
  h.doc.dispatchEvent({ type: 'keydown', key: 'ArrowRight', target: outsideTarget, preventDefault() { prevented = true; } });
  h.doc.dispatchEvent({ type: 'keydown', key: 'ArrowLeft', target: outsideTarget, preventDefault() { prevented = true; } });
  assert.equal(prevented, false, 'Arrows outside .au-win do not preventDefault');
  assert.equal(h.ctx.WsAudit.windows().length, 1);

  // Pressing Escape outside .au-win closes an unpinned audit window immediately.
  let stopped = false;
  h.doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: outsideTarget, preventDefault() { prevented = true; }, stopImmediatePropagation() { stopped = true; } });
  assert.equal(prevented, true);
  assert.equal(stopped, true);
  assert.equal(h.ctx.WsAudit.windows().length, 0, 'Escape outside .au-win closes unpinned audit window');

  // Reopen and pin: Escape outside keeps pinned window open, Escape inside closes it.
  h.ctx.WsAudit.openCall('c1', r1);
  const win = h.ctx.WsAudit.windows()[0];
  win.pinned = true;
  prevented = false;
  h.doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: outsideTarget, preventDefault() { prevented = true; }, stopPropagation() {} });
  assert.equal(prevented, false, 'Escape outside keeps pinned audit window open');
  assert.equal(h.ctx.WsAudit.windows().length, 1);

  stopped = false;
  h.doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: win.el, preventDefault() { prevented = true; }, stopImmediatePropagation() { stopped = true; } });
  assert.equal(prevented, true);
  assert.equal(stopped, true);
  assert.equal(h.ctx.WsAudit.windows().length, 0, 'Escape inside pinned .au-win closes it');
});

test('openEvent auto-selects out for non-tool_call out-only envelopes unless opts.tab is set', async () => {
  const envs = {
    'ev-rem': { id: 'ev-rem', kind: 'system_reminder', subkind: 'policy', out: 'Check captures.' },
    'ev-sub': { id: 'ev-sub', kind: 'subagent', subkind: 'spawn', in: '{"role":"verifier"}' },
    'ev-other': { id: 'ev-other', kind: 'other', subkind: 'custom', raw: '{}' },
    'ev-call': { id: 'ev-call', kind: 'tool_call', subkind: 'Read', call_id: 'c1', out: 'unused' },
    'ev-trunc-out': { id: 'ev-trunc-out', kind: 'thinking', stored_trunc: { out: { original_bytes: 20, head_bytes: 10, tail_bytes: 10 } } }
  };
  const h = loadAuditControllerHarness(async (url) => {
    const id = decodeURIComponent(url.split('/').pop());
    const ev = envs[id];
    if (!ev) return { ok: false, status: 404, async text() { return 'missing'; } };
    return { ok: true, status: 200, async json() { return ev; } };
  });

  h.ctx.WsAudit.openEvent('ev-rem');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'out');

  h.ctx.WsAudit.openEvent('ev-sub');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'in');

  h.ctx.WsAudit.openEvent('ev-other');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'raw');

  h.ctx.WsAudit.openEvent('ev-call');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'in');

  h.ctx.WsAudit.openEvent('ev-trunc-out');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'out');

  h.ctx.WsAudit.openEvent('ev-rem', { tab: 'in' });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'in');
});

test('openEvent auto-selects out for compaction with output (even when in is present) and meta when output is absent', async () => {
  const envs = {
    'cmp-both': { id: 'cmp-both', kind: 'compaction', subkind: 'manual', in: '{"trigger":"manual"}', out: '<compaction-checkpoint>summary</compaction-checkpoint>' },
    'cmp-meta-only': { id: 'cmp-meta-only', kind: 'compaction', subkind: 'compact_boundary', meta: { trigger: 'auto' } },
    'cmp-fail-out': { id: 'cmp-fail-out', kind: 'system', subkind: 'compact_failed', in: 'ctx', out: 'prompt too long' }
  };
  const h = loadAuditControllerHarness(async (url) => {
    const id = decodeURIComponent(url.split('/').pop());
    const ev = envs[id];
    if (!ev) return { ok: false, status: 404, async text() { return 'missing'; } };
    return { ok: true, status: 200, async json() { return ev; } };
  });

  h.ctx.WsAudit.openEvent('cmp-both');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'out');

  h.ctx.WsAudit.openEvent('cmp-meta-only');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'meta');

  h.ctx.WsAudit.openEvent('cmp-fail-out');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(h.ctx.WsAudit.windows()[0].tab, 'out');
});


test('cached hidden event invalidates pending tool lookup and envelope responses', async () => {
  const pending = [];
  const h = loadAuditControllerHarness((url) => new Promise((resolve) => pending.push({ url, resolve })));
  h.ctx.WsAudit.openEvent('hidden');
  pending.shift().resolve({ ok: true, async json() { return { id: 'hidden', kind: 'thinking', out: 'cached' }; } });
  await new Promise((r) => setTimeout(r, 0));
  const win = h.ctx.WsAudit.windows()[0];
  const row = makeCallRow(h.makeEl, 'late');
  h.convo.appendChild(row);
  h.ctx.WsAudit.openCall('late', row);
  const token = win.reqToken;
  h.ctx.WsAudit.openEvent('hidden');
  assert.ok(win.reqToken > token);
  for (const req of pending.splice(0)) req.resolve({ ok: true, async json() {
    return { call: { id: 'tool', kind: 'tool_call', call_id: 'late' }, events: [] };
  } });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(win.activeEnvelope.id, 'hidden');
  h.ctx.WsAudit.openEvent('uncached');
  assert.equal(win.activeEnvelope, null);
  assert.equal(win.resultLoading, false);
  assert.equal(win.resultEnvelope, null);
  h.ctx.WsAudit.openEvent('hidden');
  for (const req of pending.splice(0)) req.resolve({ ok: true, async json() { return { id: 'uncached', kind: 'other' }; } });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(win.activeEnvelope.id, 'hidden');
});

test('estimated compaction renders banner, localized meta row, and au-est window status', async () => {
  const h = loadAuditWindowHelpers();
  const estEv = {
    id: 'cmp-est',
    kind: 'compaction',
    subkind: 'auto',
    harness: 'agy',
    at: '2026-11-24T00:00:00.000000000Z',
    model_seen: true,
    meta: { estimated: true, inferred_by: 'usage_drop', pre_tokens: 180000, post_tokens: 30000 }
  };
  const body = h.auRenderBodyContent(estEv, 'in', {});
  assert.ok(body.html.includes('au-banner'));
  assert.ok(body.html.includes('js.audit.compaction.estimated.title'));
  assert.ok(body.html.includes('js.audit.compaction.estimated.note'));
  assert.ok(body.html.includes('js.audit.part.empty'));

  const explicit = h.auRenderBodyContent({ id: 'cmp-exp', kind: 'compaction', subkind: 'auto', model_seen: true }, 'in', {});
  assert.ok(!explicit.html.includes('js.audit.compaction.estimated.title'));

  const meta = h.auRenderMetaGrid({ activeEnvelope: estEv });
  assert.ok(meta.includes('>js.audit.meta.estimated<'));
  assert.ok(meta.includes('>js.audit.meta.yes<'));
  assert.ok(meta.includes('>meta.inferred_by<'));
  assert.ok(!meta.includes('>meta.estimated<'));

  const pending = [];
  const ctrl = loadAuditControllerHarness((url) => new Promise((resolve) => pending.push({ url, resolve })));
  ctrl.ctx.WsAudit.openEvent('cmp-est');
  const win = ctrl.ctx.WsAudit.windows()[0];
  const statEl = ctrl.makeEl('SPAN');
  statEl.className = 'au-wstatus';
  win.el.appendChild(statEl);
  pending.shift().resolve({ ok: true, status: 200, async json() { return estEv; } });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(statEl.textContent, 'js.audit.compaction.estimated');
  assert.equal(statEl.className, 'au-wstatus au-est');
  assert.equal(statEl.hidden, false);
});

test('estimated context size formats (in+out)/4 uniformly across parallel calls and upgrades error icons', async () => {
  const h = loadAuditWindowHelpers();
  h.wsT = enT;
  assert.equal(h.auEstContextTokens(0, 0), 0);
  assert.equal(h.auEstContextText(0, 0), '');
  assert.equal(h.auEstContextTokens(1, 0), 1);
  assert.equal(h.auEstContextText(1, 0), '+1');
  assert.equal(h.auEstContextTokens(100, 68), 42);
  assert.equal(h.auEstContextText(100, 68), '+42');
  assert.equal(h.auEstContextText(2048, 5325), '+1.8k');
  assert.equal(h.auEstContextText(0, 480000), '+120k');
  assert.equal(h.auEstContextText(0, 4800000), '+1.2M');
  assert.equal(
    h.auEstContextTitle(2048, 5325, null),
    'Est. ~1.8k tok (in 2.0 KB + out 5.2 KB)'
  );
  assert.equal(
    h.auEstContextTitle(2048, 5325, { ctx_before: 12000, ctx_after: 14500 }),
    'Request ctx +2.5k (12000 → 14500, shared across parallel calls) · Est. ~1.8k tok (in 2.0 KB + out 5.2 KB)'
  );

  // Hydration: parallel siblings sharing request_id BOTH get +(in+out)/4 (no "·"),
  // real ctx_before -> ctx_after appends to tooltip, and tool_result error swaps #i-check -> #i-x.
  const ctrl = loadAuditControllerHarness(async () => ({
    ok: true, status: 200,
    async json() {
      return {
        events: [
          { id: 'e1', seq: 1, kind: 'tool_call', call_id: 'p1', request_id: 'req-1', in_bytes: 2048, ctx_before: 10000, ctx_after: 12500 },
          { id: 'e2', seq: 2, kind: 'tool_call', call_id: 'p2', request_id: 'req-1', in_bytes: 400, ctx_before: 10000, ctx_after: 12500 },
          { id: 'e3', seq: 3, kind: 'tool_result', call_id: 'p1', out_bytes: 5325 },
          { id: 'e4', seq: 4, kind: 'tool_result', call_id: 'p2', out_bytes: 800, subkind: 'error' }
        ],
        before: 'e1', after: 'e4', end: true
      };
    }
  }));

  const makeRowWithIcon = (cid) => {
    const row = makeCallRow(ctrl.makeEl, cid);
    row.classList.add('au-done');
    const mk = row.querySelector('.au-mk');
    const svg = ctrl.makeEl('SVG');
    const use = ctrl.makeEl('USE');
    use.setAttribute('href', '#i-check');
    svg.appendChild(use);
    mk.appendChild(svg);
    return row;
  };
  const r1 = makeRowWithIcon('p1');
  const r2 = makeRowWithIcon('p2');
  ctrl.convo.appendChild(r1);
  ctrl.convo.appendChild(r2);

  ctrl.ctx.wsT = enT;
  await ctrl.ctx.WsAudit.hydrate();
  assert.equal(r1.querySelector('.au-tok').textContent, '~+1.8k est.');
  assert.equal(r1.querySelector('.au-tok').classList.contains('au-sib'), false);
  assert.equal(r1.querySelector('.au-tok').title, 'Request ctx +2.5k (10000 → 12500, shared across parallel calls) · Est. ~1.8k tok (in 2.0 KB + out 5.2 KB)');
  assert.equal(r1.querySelector('.au-mk use').getAttribute('href'), '#i-check');

  assert.equal(r2.querySelector('.au-tok').textContent, '~+300 est.', 'parallel sibling shows own +(in+out)/4, not dot placeholder');
  assert.equal(r2.querySelector('.au-tok').classList.contains('au-sib'), false);
  assert.equal(r2.querySelector('.au-tok').title, 'Request ctx +2.5k (10000 → 12500, shared across parallel calls) · Est. ~300 tok (in 400 B + out 800 B)');
  assert.equal(r2.classList.contains('au-fail'), true);
  assert.equal(r2.classList.contains('au-done'), false);
  assert.equal(r2.querySelector('.au-mk use').getAttribute('href'), '#i-x', 'error hydration swaps check icon to x');
});

test('hydration keeps walking backward when tool_result precedes tool_call across pages', async () => {
  const urls = [];
  const ctrl = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    if (!url.includes('before=')) {
      return {
        ok: true, status: 200,
        async json() {
          return {
            events: [{ id: 'e2', seq: 2, kind: 'tool_result', call_id: 'split-1', out_bytes: 800 }],
            before: 'e2', after: 'e2', end: false
          };
        }
      };
    }
    return {
      ok: true, status: 200,
      async json() {
        return {
          events: [{ id: 'e1', seq: 1, kind: 'tool_call', call_id: 'split-1', in_bytes: 400, duration_ms: 1500 }],
          before: 'e1', after: 'e1', end: true
        };
      }
    };
  });
  const r = makeCallRow(ctrl.makeEl, 'split-1');
  r.classList.add('au-done');
  ctrl.convo.appendChild(r);

  ctrl.ctx.wsT = enT;
  await ctrl.ctx.WsAudit.hydrate();
  assert.equal(urls.length, 2, 'must walk backward to fetch matching tool_call');
  assert.equal(r.querySelector('.au-tok').textContent, '~+300 est.');
  assert.equal(r.querySelector('.au-tok').title, 'Est. ~300 tok (in 400 B + out 800 B)');
  assert.equal(r.querySelector('.au-dur').textContent, '1.5s');
  assert.equal(r.getAttribute('data-au-hydrated'), '1');
});

test('activity row polish CSS contracts: duration clipping, empty tok hiding, and trace palette tokens', () => {
  const dashCSS = ['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css']
    .map(name => fs.readFileSync(__dirname + '/assets/' + name, 'utf8')).join('');
  const convCSS = readAssetSource('wsdashboard', 'dashboard-conv-trace.css');
  const auditCSS = fs.readFileSync(__dirname + '/assets/dashboard-audit.css', 'utf8');

  assert.ok(convCSS.includes('grid-template-columns: var(--conv-row-icon, 16px) minmax(0, 1fr) auto;'),
    'unified 3-column operational trace grid must let trailing metadata grow without clipping');
  assert.ok(auditCSS.includes('justify-content: flex-end;'), '.au-right must right-align items');
  assert.ok(/\.au-tok:empty\s*\{\s*display:\s*none;\s*\}/.test(auditCSS), '.au-tok:empty must collapse cleanly');

  for (const tok of ['--conv-trace-fg:', '--conv-trace-dim:', '--conv-trace-accent:']) {
    const count = dashCSS.split(tok).length - 1;
    assert.equal(count, 3, tok + ' must be defined in light :root, @media dark, and [data-theme="dark"]');
  }
});

test('tool and mail summaries open Audit UI directly without toggling details, .au-lens is hidden, and outside click dismisses', () => {
  const h = loadAuditControllerHarness(async () => ({ ok: true, status: 200, async json() { return { call: null, events: [] }; } }));
  let isCollapsed = true;
  h.ctx.window.getSelection = () => ({ isCollapsed });

  const callDet = h.makeEl('DETAILS');
  callDet.className = 'au-call-details';
  const callSum = h.makeEl('SUMMARY');
  callSum.className = 'conv-row au-row au-done';
  callSum.setAttribute('data-call', 'call-1');
  const toolLbl = h.makeEl('SPAN');
  toolLbl.className = 'au-tool';
  toolLbl.textContent = 'Read';
  callSum.appendChild(toolLbl);
  callDet.appendChild(callSum);
  h.convo.appendChild(callDet);

  // Drag selection on tool summary cancels toggle and does not open Audit UI.
  isCollapsed = false;
  let prevented = false;
  h.doc.dispatchEvent({ type: 'click', target: toolLbl, preventDefault() { prevented = true; } });
  assert.equal(prevented, true, 'non-collapsed selection prevents accidental summary toggle');
  assert.equal(h.ctx.WsAudit.windows().length, 0);
  isCollapsed = true;

  // Clicking tool summary prevents native details toggle and immediately opens Audit UI.
  prevented = false;
  h.doc.dispatchEvent({ type: 'click', target: toolLbl, preventDefault() { prevented = true; } });
  assert.equal(prevented, true, 'tool summary click prevents native details toggle');
  assert.equal(h.ctx.WsAudit.windows().length, 1);
  assert.equal(h.ctx.WsAudit.windows()[0].callId, 'call-1');

  // Mail details click smoothly switches Audit UI via openInline without toggling details.
  const mailDet = h.makeEl('DETAILS');
  mailDet.className = 'mailline turn-trigger recv';
  mailDet.setAttribute('data-at', '2026-12-13T07:00:00Z');
  const mailSum = h.makeEl('SUMMARY');
  mailSum.className = 'conv-row';
  const peerLink = h.makeEl('A');
  peerLink.className = 'mpeer';
  peerLink.setAttribute('href', '/s/peer-1');
  peerLink.textContent = 'peer-lead';
  const mfirst = h.makeEl('SPAN');
  mfirst.className = 'mfirst';
  mfirst.textContent = 'hello preview';
  const timeEl = h.makeEl('TIME');
  timeEl.textContent = '16:00';
  mailSum.appendChild(peerLink);
  mailSum.appendChild(mfirst);
  mailSum.appendChild(timeEl);
  const mbody = h.makeEl('DIV');
  mbody.className = 'mbody';
  mbody.textContent = 'Full mail body text';
  mailDet.appendChild(mailSum);
  mailDet.appendChild(mbody);
  h.convo.appendChild(mailDet);

  prevented = false;
  h.doc.dispatchEvent({ type: 'click', target: mfirst, preventDefault() { prevented = true; } });
  assert.equal(prevented, true, 'mail summary click prevents native details toggle');
  assert.equal(h.ctx.WsAudit.windows().length, 1);
  const mailWin = h.ctx.WsAudit.windows()[0];
  assert.equal(mailWin.activeEnvelope.kind, 'mail');
  assert.equal(mailWin.activeEnvelope.subkind, 'recv');
  assert.equal(mailWin.activeEnvelope.in, 'Full mail body text');
  assert.equal(mailWin.activeEnvelope.meta.peer_link, '/s/peer-1');
  assert.equal(mailSum.classList.contains('au-sel'), true, 'active mail trigger gets .au-sel');

  // Clicking neutral area inside #convo closes unpinned Audit UI in a single click.
  const neutral = h.makeEl('DIV');
  h.convo.appendChild(neutral);
  h.doc.dispatchEvent({ type: 'click', target: neutral, preventDefault() {} });
  assert.equal(h.ctx.WsAudit.windows().length, 0, 'neutral click inside #convo closes unpinned .au-win');
  assert.equal(mailSum.classList.contains('au-sel'), false, 'closing .au-win clears .au-sel');

  // Clicking peer <a> link inside mail summary lets link navigation work without preventDefault.
  prevented = false;
  h.doc.dispatchEvent({ type: 'click', target: peerLink, preventDefault() { prevented = true; } });
  assert.equal(prevented, false, 'peer link click is not hijacked');
  assert.equal(h.ctx.WsAudit.windows().length, 0);

  // Enter/Space on tool summary opens Audit UI directly and prevents native toggle.
  prevented = false;
  h.doc.dispatchEvent({ type: 'keydown', key: 'Enter', target: callSum, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(h.ctx.WsAudit.windows().length, 1);
  assert.equal(h.ctx.WsAudit.windows()[0].callId, 'call-1');

  // Pointer drag/resize starting inside .au-win and releasing outside must NOT dismiss .au-win.
  const openWinEl = h.ctx.WsAudit.windows()[0].el;
  h.doc.dispatchEvent({ type: 'pointerdown', target: openWinEl });
  h.doc.dispatchEvent({ type: 'pointerup', target: neutral });
  h.doc.dispatchEvent({ type: 'click', target: neutral, preventDefault() {} });
  assert.equal(h.ctx.WsAudit.windows().length, 1, 'drag/resize release outside .au-win keeps unpinned window open');
  h.doc.dispatchEvent({ type: 'pointerdown', target: neutral });
  h.doc.dispatchEvent({ type: 'click', target: neutral, preventDefault() {} });
  assert.equal(h.ctx.WsAudit.windows().length, 0, 'subsequent real outside click closes unpinned window');

  // CSS contract: .au-lens is hidden and 24px right clearance padding is removed.
  const rowsCSS = fs.readFileSync(__dirname + '/assets/dashboard-audit-rows.css', 'utf8');
  assert.match(rowsCSS, /\.au-lens\s*\{\s*display:\s*none\s*!important;\s*\}/);
  assert.doesNotMatch(rowsCSS, /padding-inline-end:\s*24px/);
});

test('JSON syntax is escaped, typed and absent from raw, search and bounded fallbacks', () => {
  const h = loadAuditWindowHelpers();
  const source = '{"<key>":"<img src=x onerror=alert(1)>&", "n":-1.25,"yes":true,"nil":null}';
  const result = h.auRenderBodyContent({ in: source }, 'in', {});
  for (const kind of ['key', 'string', 'number', 'literal', 'punct']) assert.match(result.html, new RegExp('au-json-' + kind));
  assert.doesNotMatch(result.html, /<img|<key>/);
  assert.match(result.html, /&lt;img/);
  assert.match(result.html, /&amp;/);
  assert.equal(result.plainText, JSON.stringify(JSON.parse(source), null, 2));
  for (const [body, field, opts] of [[source, 'raw', {}], [source, 'in', { search: 'key' }], ['[1,]', 'in', {}], ['<script>', 'in', {}], ['["' + 'x'.repeat(262144) + '"]', 'in', {}]]) {
    const fallback = h.auRenderBodyContent({ [field]: body }, field, opts);
    assert.doesNotMatch(fallback.html, /au-json-|<script>/);
    assert.equal(fallback.plainText, body);
  }
});

test('audit display preserves independent .au-att badge and call inspector links through real hydration helper', async () => {
  const urls = [];
  const attachedForC1 = ['ev-sig-think', 'ev-silent-hook', 'ev-info-hook'];
  const attachedForC3 = ['ev-hook-started', 'ev-hook-quiet'];
  const h = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    const u = new URL('http://localhost' + url);
    if (u.searchParams.get('call') === 'c1') {
      return {
        ok: true,
        status: 200,
        async json() {
          return {
            call: { id: 'e1', seq: 1, kind: 'tool_call', call_id: 'c1', attached: attachedForC1 },
            events: [
              { id: 'ev-sig-think', seq: 2, kind: 'thinking', parent_id: 'c1', signature_only: true, thinking_empty: true },
              { id: 'ev-silent-hook', seq: 3, kind: 'hook', parent_id: 'c1', hook: { phase: 'completed', status: 'completed', silent_success: true } },
              { id: 'ev-info-hook', seq: 4, kind: 'hook', parent_id: 'c1', hook: { phase: 'completed', status: 'failed', exit_code: 2, message: 'failed check' } }
            ]
          };
        }
      };
    }
    if (u.searchParams.get('after') === 'e3') {
      return {
        ok: true,
        status: 200,
        async json() {
          return {
            events: [
              { id: 'e4', seq: 5, kind: 'tool_call', call_id: 'c3', duration_ms: 30, attached: attachedForC3 }
            ],
            before: 'e4',
            after: 'e4',
            end: false
          };
        }
      };
    }
    return {
      ok: true,
      status: 200,
      async json() {
        return {
          events: [
            { id: 'e1', seq: 1, kind: 'tool_call', call_id: 'c1', in_bytes: 400, duration_ms: 50, attached: attachedForC1 },
            { id: 'e2', seq: 2, kind: 'tool_result', call_id: 'c1', out_bytes: 800 },
            { id: 'e3', seq: 3, kind: 'tool_call', call_id: 'c2', in_bytes: 200, duration_ms: 20, attached: [] }
          ],
          before: 'e1',
          after: 'e3',
          end: true
        };
      }
    };
  });

  const r1 = makeCallRow(h.makeEl, 'c1');
  r1.querySelector('.au-att').hidden = true;
  const r2 = makeCallRow(h.makeEl, 'c2');
  r2.querySelector('.au-att').hidden = false;
  h.convo.appendChild(r1);
  h.convo.appendChild(r2);

  await h.ctx.WsAudit.hydrate();
  assert.equal(r1.getAttribute('data-au-hydrated'), '1');
  assert.equal(r1.querySelector('.au-att').hidden, false);
  assert.equal(r1.querySelector('.au-att').textContent, '+3');
  assert.equal(r1.querySelector('.au-tok').textContent, '~+300 est.');
  assert.equal(r2.getAttribute('data-au-hydrated'), '1');
  assert.equal(r2.querySelector('.au-att').hidden, true);
  assert.equal(r2.querySelector('.au-att').textContent, '');

  // Live row whose attached events are all suppressed in conversation stream still keeps its .au-att badge.
  const r3 = makeCallRow(h.makeEl, 'c3');
  r3.querySelector('.au-att').hidden = true;
  h.convo.appendChild(r3);
  h.ctx.WsAudit.scheduleHydration();
  await new Promise((r) => setTimeout(r, 0));
  assert.ok(urls.some((u) => u.includes('&after=e3')), 'scheduleHydration walked forward for live row');
  assert.equal(r3.getAttribute('data-au-hydrated'), '1');
  assert.equal(r3.querySelector('.au-att').hidden, false);
  assert.equal(r3.querySelector('.au-att').textContent, '+2');

  // Call inspector retains all attached events even when some are suppressed from inline stream.
  h.ctx.WsAudit.openCall('c1', r1);
  await new Promise((r) => setTimeout(r, 0));
  const win = h.ctx.WsAudit.windows()[0];
  assert.deepEqual(Array.from(win.callSummary.attached), attachedForC1);
  assert.deepEqual(Array.from(win.linkedEvents.map((e) => e.id)), attachedForC1);
});

// Each yield lets the pending fetch chain advance; the bound only stops a hang.
async function until(cond, what) {
  for (let i = 0; i < 1000 && !cond(); i++) await new Promise(setImmediate);
  assert.ok(cond(), what);
}
const okAnswer = (body) => ({ ok: true, status: 200, async json() { return body; } });
const failAnswer = (status, body) => ({ ok: false, status, async text() { return body || ''; } });
const callEvent = { id: 'in1', call_id: 'c1', kind: 'tool_call' };
const resultEvent = { id: 'r1', call_id: 'c1', kind: 'tool_result' };

function inspector(lookup, envelope) {
  const lookups = [], envelopes = [];
  const h = loadAuditControllerHarness(async (url) => {
    if (url.includes('/events?call=')) {
      lookups.push(url);
      return lookup(url.endsWith('include_archived=1'), lookups.length);
    }
    envelopes.push(url);
    return envelope ? envelope(url) : okAnswer({ ...callEvent, in: 'x' });
  });
  const win = () => h.ctx.WsAudit.windows()[0];
  const open = async () => {
    h.ctx.WsAudit.openCall('c1');
    await until(() => !win().loading, 'call lookup settled');
  };
  const click = (selector) => {
    const btn = h.makeEl('BUTTON');
    btn.matches = (sel) => sel === selector;
    win().el.appendChild(btn);
    win().el.dispatchEvent({ type: 'click', target: btn });
  };
  return { h, lookups, envelopes, win, open, click };
}

test('inspector asks RAW once for a call it holds', async () => {
  const s = inspector(() => okAnswer({ call: callEvent, events: [callEvent, resultEvent] }));
  await s.open();
  assert.equal(s.lookups.length, 1);
  assert.ok(s.lookups[0].endsWith('call=c1&include_archived=0'), s.lookups[0]);
});

test('inspector falls back to the archive and keeps call and result', async () => {
  const s = inspector((archived) => okAnswer(archived ? { call: callEvent, events: [callEvent, resultEvent] } : { call: null, events: [] }));
  await s.open();
  assert.equal(s.lookups.length, 2);
  assert.ok(s.lookups[1].endsWith('include_archived=1'), s.lookups[1]);
  assert.equal(s.win().primaryEventId, 'in1');
  assert.equal(s.win().resultEventId, 'r1');
  assert.equal(s.win().partialCall, false);
});

test('inspector keeps the empty state for a complete miss', async () => {
  const s = inspector(() => okAnswer({ call: null, events: [] }));
  await s.open();
  assert.equal(s.win().emptyState, true);
  assert.equal(s.win().errorState, null);
});

for (const [body, incomplete] of [['{"error":"event not retained","incomplete":true}', true], ['{"error":"event not retained"}', false]]) {
  test('an event 404 offers a retry only when the scan was incomplete=' + incomplete, async () => {
    const s = inspector(() => okAnswer({ call: null, events: [] }), () => failAnswer(404, body));
    s.h.ctx.WsAudit.openEvent('gone');
    await until(() => s.win().errorState, 'event error state');
    const html = s.h.ctx.auRenderWindowError(s.win().errorState);
    assert.equal(s.win().errorState.incomplete, incomplete);
    assert.equal(html.includes('data-au-retry'), incomplete);
    assert.ok(html.includes(incomplete ? 'js.audit.err.incomplete.title' : 'js.audit.err.gone.title'), html);
  });
}

test('an incomplete call answer with nothing to show is a retryable error', async () => {
  const s = inspector((archived) => okAnswer({ call: null, events: [], incomplete: archived }));
  await s.open();
  assert.equal(s.win().emptyState, false);
  assert.equal(s.win().errorState.incomplete, true);
  assert.ok(s.h.ctx.auRenderWindowError(s.win().errorState).includes('data-au-retry'));
  s.click('[data-au-retry]');
  await until(() => s.lookups.length === 4 && !s.win().loading, 'retry asked again');
});

test('an incomplete call answer with events shows them beside a retry', async () => {
  const s = inspector((archived, n) => okAnswer(n > 2 ? { call: callEvent, events: [callEvent] }
    : { call: null, events: [resultEvent], incomplete: archived }));
  const banner = () => s.win().el.querySelector('.au-partial');
  s.h.ctx.WsAudit.openCall('c1');
  for (const name of ['au-panel', 'au-partial', 'au-cut']) {
    const el = s.h.makeEl('DIV');
    el.className = name;
    s.win().el.appendChild(el);
  }
  await until(() => !s.win().loading && s.win().activeEnvelope, 'events shown');
  assert.equal(s.win().partialCall, true);
  assert.equal(s.win().linkedEvents.length, 1);
  assert.equal(banner().hidden, false);
  s.click('[data-au-retry-call]');
  await until(() => s.lookups.length === 3 && !s.win().loading && s.win().activeEnvelope, 'retry resolved');
  assert.equal(s.win().partialCall, false);
  assert.equal(banner().hidden, true);
});

test('a failed archive lookup keeps RAW events with a retry, or errors without any', async () => {
  const withEvents = inspector((archived) => archived ? failAnswer(503) : okAnswer({ call: null, events: [resultEvent] }));
  await withEvents.open();
  assert.equal(withEvents.win().partialCall, true);
  assert.equal(withEvents.win().errorState, null);
  const bare = inspector((archived) => archived ? failAnswer(503) : okAnswer({ call: null, events: [] }));
  await bare.open();
  assert.equal(bare.win().errorState.status, 503);
  assert.equal(bare.win().emptyState, false);
});

const hydrationPage = (events, more) => okAnswer({ events, before: '', after: '', end: true, ...more });
const called = (id, callId) => ({ id, seq: 1, kind: 'tool_call', call_id: callId, duration_ms: 5 });
function hydration(answer, callIds) {
  const urls = [];
  const h = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    const q = new URL('http://localhost' + url).searchParams;
    return answer(q.get('before'), q.get('after'));
  });
  const rows = callIds.map((id) => {
    const row = makeCallRow(h.makeEl, id);
    h.convo.appendChild(row);
    return row;
  });
  const add = (id) => {
    const row = makeCallRow(h.makeEl, id);
    h.convo.appendChild(row);
    return row;
  };
  return { h, urls, rows, add };
}

test('backward hydration continues over an incomplete empty page', async () => {
  const s = hydration((before) => before === 'cur1' ? hydrationPage([called('e1', 'c1')])
    : hydrationPage([], { before: 'cur1', end: false, incomplete: true }), ['c1', 'c_missing']);
  await s.h.ctx.WsAudit.hydrate();
  assert.equal(s.urls.length, 2);
  assert.ok(s.rows.every((r) => r.getAttribute('data-au-hydrated') === '1'));
});

for (const [label, stuck] of [['a repeated cursor', 'cur1'], ['a missing cursor', '']]) {
  test('backward hydration never reports the end on ' + label, async () => {
    const s = hydration((before, after) => {
      if (after) return hydrationPage([], { after });
      return hydrationPage([], { before: before ? stuck : 'cur1', after: 'a1', end: false, incomplete: true });
    }, ['c_missing']);
    await s.h.ctx.WsAudit.hydrate();
    assert.equal(s.urls.length, 2);
    assert.equal(s.rows[0].getAttribute('data-au-hydrated'), null);
    await s.h.ctx.WsAudit.hydrate();
    assert.ok(s.urls[s.urls.length - 1].includes('before=cur1'), 'cursor kept for the next pass');
    assert.equal(s.rows[0].getAttribute('data-au-hydrated'), null);
  });
}

test('forward hydration continues over an incomplete empty page', async () => {
  const s = hydration((before, after) => {
    if (after === 'a1') return hydrationPage([], { after: 'a2', incomplete: true });
    if (after === 'a2') return hydrationPage([called('e2', 'c2')], { after: 'e2' });
    return hydrationPage([called('e1', 'c1')], { before: 'e1', after: 'a1' });
  }, ['c1']);
  await s.h.ctx.WsAudit.hydrate();
  const late = s.add('c2');
  await s.h.ctx.WsAudit.hydrate();
  assert.equal(s.urls.length, 3);
  assert.equal(late.getAttribute('data-au-hydrated'), '1');
});

for (const [label, cursor] of [['a repeated cursor', 'a1'], ['a missing cursor', '']]) {
  test('forward hydration stops unknown on ' + label, async () => {
    const s = hydration((before, after) => after ? hydrationPage([], { after: cursor, incomplete: true })
      : hydrationPage([called('e1', 'c1')], { before: 'e1', after: 'a1' }), ['c1']);
    await s.h.ctx.WsAudit.hydrate();
    const late = s.add('c2');
    await s.h.ctx.WsAudit.hydrate();
    assert.equal(s.urls.length, 2);
    assert.equal(late.getAttribute('data-au-hydrated'), null);
  });
}

for (const [label, call, lookups] of [['holding the call', callEvent, 1], ['without the call', null, 2]]) {
  test('a cut call answer ' + label + ' shows its events and offers no retry', async () => {
    const s = inspector(() => okAnswer({ call, events: [resultEvent], incomplete: true, truncated: true }));
    s.h.ctx.WsAudit.openCall('c1');
    // The harness has no template parser, so check that the real one holds them.
    const template = winSrc.slice(winSrc.indexOf('function auBuildWindowDOM('));
    for (const name of ['au-panel', 'au-partial', 'au-cut']) {
      assert.ok(template.includes(`<div class="${name}"`), name);
      const el = s.h.makeEl('DIV');
      el.className = name;
      s.win().el.appendChild(el);
    }
    await until(() => !s.win().loading && s.win().activeEnvelope, 'events shown');
    assert.equal(s.lookups.length, lookups);
    assert.equal(s.win().linkedEvents.length, 1);
    assert.equal(s.win().el.querySelector('.au-cut').hidden, false);
    assert.equal(s.win().el.querySelector('.au-partial').hidden, true);
  });
}

test('a cut call answer with nothing left says so without a retry', async () => {
  const s = inspector(() => okAnswer({ call: null, events: [], incomplete: true, truncated: true }));
  await s.open();
  assert.equal(s.win().emptyState, false);
  const html = s.h.ctx.auRenderWindowError(s.win().errorState);
  assert.ok(html.includes('js.audit.call.truncated'), html);
  assert.equal(html.includes('data-au-retry'), false);
});

test('a cut RAW answer beside a failed archive lookup keeps the retry', async () => {
  const s = inspector((archived) => archived ? failAnswer(503)
    : okAnswer({ call: null, events: [resultEvent], incomplete: true, truncated: true }));
  await s.open();
  assert.equal(s.win().partialCall, true);
  assert.equal(s.win().cutCall, false);
});

const positioned = (name, cursor, position) => ({ [name]: cursor, incomplete: true, cursor_position: position });
function cursorsOf(urls, name) {
  return urls.map((u) => {
    const q = new URL('http://localhost' + u).searchParams;
    return [q.get(name), q.get('cursor_position')];
  });
}

test('backward hydration sends each cursor with the position it came with', async () => {
  let n = 0;
  const pages = [
    { ...positioned('before', 'x', 'p1'), end: false },
    { ...positioned('before', 'x', 'p2'), end: false },
    { before: 'y', end: false },
    { ...positioned('before', 'y', 'p3'), end: false },
    { ...positioned('before', 'y', 'p3'), end: false }
  ];
  const s = hydration(() => hydrationPage([], pages[n++]), ['c_missing']);
  await s.h.ctx.WsAudit.hydrate();
  assert.deepEqual(cursorsOf(s.urls, 'before'),
    [[null, null], ['x', 'p1'], ['x', 'p2'], ['y', null], ['y', 'p3']]);
});

test('forward hydration continues while the position moves and stops when both repeat', async () => {
  let n = 0;
  const pages = [
    { before: 'e1', after: 'a' },
    positioned('after', 'x', 'p1'),
    positioned('after', 'x', 'p2'),
    positioned('after', 'x', 'p2')
  ];
  const s = hydration(() => hydrationPage(n === 0 ? [called('e1', 'c1')] : [], pages[n++]), ['c1']);
  await s.h.ctx.WsAudit.hydrate();
  s.add('c2');
  await s.h.ctx.WsAudit.hydrate();
  assert.deepEqual(cursorsOf(s.urls, 'after'), [[null, null], ['a', null], ['x', 'p1'], ['x', 'p2']]);
});

test('a stale hydration cursor restarts without its position', async () => {
  const urls = [];
  const h = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    if (urls.length === 2) return failAnswer(410);
    return hydrationPage([], urls.length === 1 ? { ...positioned('before', 'x', 'p1'), end: false } : {});
  });
  h.convo.appendChild(makeCallRow(h.makeEl, 'c_missing'));
  await h.ctx.WsAudit.hydrate();
  assert.deepEqual(cursorsOf(urls, 'before'), [[null, null], ['x', 'p1'], [null, null]]);
});

// --- encoded-payload collapse (shared vectors with the ephemeral popup) ---
const vectors = JSON.parse(fs.readFileSync(__dirname + '/testdata/audit-encoded-payload-vectors.json', 'utf8')).cases;
const vector = (name) => vectors.find(c => c.name === name).input;
const blob = vector('bare run of 1024 chars');
const dataPayload = vector('data url with 128 payload chars').split(',')[1];
const chips = (html) => (html.match(/data-au-b64-toggle/g) || []).length;

function loadInspectorWithWindow() {
  const h = loadAuditWindowHelpers();
  h.RegExp = RegExp;
  h.window = {};
  const start = winSrc.indexOf('  var WsDoInspect = (function () {');
  const end = winSrc.indexOf('\n  })();', start) + '\n  })();'.length;
  vm.runInContext(winSrc.slice(start, end) + '\nthis.WsDoInspect = WsDoInspect;', h);
  return h;
}

test('encoded ranges match the shared vectors', () => {
  const h = loadAuditWindowHelpers();
  assert.ok(vectors.length >= 25);
  for (const c of vectors) {
    assert.deepEqual(JSON.parse(JSON.stringify(h.auEncodedRanges(c.input))), c.ranges, c.name);
  }
});

test('body view collapses runs behind a chip and keeps plainText exact', () => {
  const h = loadAuditWindowHelpers();
  const body = 'see data:image/png;base64,' + dataPayload + ' and\n' + blob;
  const res = h.auRenderBodyContent({ id: 'b', in: body, model_seen: true }, 'in', {});
  assert.equal(res.plainText, body);
  assert.equal(chips(res.html), 2);
  assert.ok(res.html.includes('data:image/png;base64,<span class="au-b64" data-au-b64="collapsed">'));
  assert.ok(res.html.includes('class="au-red au-b64-chip" data-au-b64-toggle aria-expanded="false"'));
  assert.ok(res.html.includes('>base64 · 128 B · show</button><span class="au-b64-raw" hidden>' + dataPayload + '</span>'));
  assert.ok(res.html.includes('>base64 · 1.0 KB · show</button>'));
  assert.ok(res.html.includes('<span class="au-b64-raw" hidden>' + blob + '</span>'));
});

test('pretty JSON collapses only its highlighted strings', () => {
  const h = loadAuditWindowHelpers();
  const source = JSON.stringify({ img: 'data:image/png;base64,' + dataPayload, raw: blob });
  const highlight = {};
  const pretty = h.auPrettyJSON(source, highlight);
  assert.equal(pretty, h.auPrettyJSON(source));
  assert.ok(pretty.includes(blob) && pretty.includes(dataPayload));
  const html = highlight.lines.join('\n');
  assert.equal(chips(html), 2);
  assert.ok(html.includes('&quot;data:image/png;base64,<span class="au-b64"'));
  const res = h.auRenderBodyContent({ id: 'j', in: source, model_seen: true }, 'in', {});
  assert.equal(res.plainText, pretty);
  assert.equal(chips(res.html), 2);
});

test('ws/do inspector collapses code, blobs and return value without mutating Copy data', () => {
  const h = loadInspectorWithWindow();
  const code = 'const a = "data:image/png;base64,' + dataPayload + '";\nconst b = `' + blob + '`;\nws.blob("k"); ws.blob("j");';
  const blobs = { k: blob, j: JSON.stringify({ d: blob }) };
  const win = { toolLabel: 'ws/do', wrap: true };
  const res = h.WsDoInspect.render({ subkind: 'ws/do', in: JSON.stringify({ code, blobs }) }, 'in', win);
  assert.equal(chips(res.html), 4);
  assert.equal(res.plainText, code);
  assert.equal(res.wsdo.code, code);
  assert.equal(res.wsdo.blobs.k, blob);
  assert.equal(res.wsdo.blobs.j, blobs.j);

  for (const value of [JSON.stringify({ d: blob }), 'text ' + blob]) {
    const out = h.WsDoInspect.render({ subkind: 'ws/do', out: value }, 'out', win);
    assert.equal(chips(out.html), 1);
    assert.equal(out.wsdo.ret, value);
    assert.equal(out.plainText, value);
  }
});

test('delegated window click toggles a chip', () => {
  const start = ctrlSrc.indexOf('  function auToggleB64(');
  const end = ctrlSrc.indexOf('  function auEnsureWindow(');
  assert.ok(start >= 0 && end > start);
  const ctx = vm.createContext({ auFocusWindow() {}, auBindWindowDragResize() {} });
  vm.runInContext(ctrlSrc.slice(start, end), ctx);
  const listeners = {};
  ctx.auAttachWindowEvents({ el: { addEventListener(type, fn) { listeners[type] = fn; }, querySelector: () => null } });
  const attrs = { 'aria-expanded': 'false', 'data-au-b64-alt': 'hide it' };
  const box = { setAttribute(k, v) { this[k] = v; } };
  const raw = { hidden: true };
  const btn = { textContent: 'show it', parentNode: box, nextSibling: raw,
    getAttribute: (k) => attrs[k], setAttribute(k, v) { attrs[k] = v; } };
  const click = () => listeners.click({ target: { closest: (sel) => sel === '[data-au-b64-toggle]' ? btn : null } });
  click();
  assert.deepEqual([raw.hidden, btn.textContent, attrs['aria-expanded'], box['data-au-b64']], [false, 'hide it', 'true', 'expanded']);
  click();
  assert.deepEqual([raw.hidden, btn.textContent, attrs['aria-expanded'], box['data-au-b64']], [true, 'show it', 'false', 'collapsed']);
});

test('estimate label falls back without a translation and zero-byte rows still carry real ctx', async () => {
  const ctrl = loadAuditControllerHarness(async () => jsonAnswer({
    events: [
      { id: 'e1', seq: 1, kind: 'tool_call', call_id: 'z', request_id: 'r', ctx_before: 100, ctx_after: 2100 },
      { id: 'e2', seq: 2, kind: 'tool_call', call_id: 'k', ctx_before: 100, ctx_after: 200 }
    ],
    before: 'e1', after: 'e2', end: true
  }));
  assert.equal(ctrl.ctx.WsAudit.formatEstLabel('+1.8k'), '~+1.8k est.');
  ctrl.ctx.wsT = enT;
  const empty = makeCallRow(ctrl.makeEl, 'z');
  const ssr = makeCallRow(ctrl.makeEl, 'k');
  ssr.querySelector('.au-tok').textContent = '+7';
  ctrl.convo.appendChild(empty);
  ctrl.convo.appendChild(ssr);
  await ctrl.ctx.WsAudit.hydrate();
  assert.equal(empty.querySelector('.au-tok').textContent, '');
  assert.equal(empty.querySelector('.au-tok').title, 'Request ctx +2.0k (100 → 2100, shared across parallel calls)');
  assert.equal(empty.getAttribute('data-au-ctx-pending'), null);
  assert.equal(ssr.querySelector('.au-tok').textContent, '+7', 'no byte estimate keeps the server text');
  assert.equal(ssr.querySelector('.au-tok').title, 'Request ctx +100 (100 → 200, shared across parallel calls)');
});

test('meta grid separates real ctx, byte estimate, outer bytes, inner bytes and images', () => {
  const h = loadAuditWindowHelpers();
  h.wsT = enT;
  const rowsOf = (html) => [...html.matchAll(/<span class="au-k">([^<]*)<\/span><span class="au-v">([^<]*)<\/span>/g)].map((m) => [m[1], m[2]]);
  const values = (rows, key) => rows.filter((r) => r[0] === key).map((r) => r[1]);
  const outer = {
    callId: 'do-1',
    activeEnvelope: { id: 'e1', kind: 'tool_call', call_id: 'do-1', in_bytes: 2048 },
    resultEnvelope: { id: 'e2', kind: 'tool_result', call_id: 'do-1', out_bytes: 5325, meta: { image_count: 2, image_bytes: 1536 } },
    callSummary: { ctx_before: 10000, ctx_after: 12500 },
    linkedEvents: [
      { id: 'i1', kind: 'tool_call', subkind: 'fs.read', call_id: 'in-1', parent_id: 'do-1', orig_in_bytes: 100 },
      { id: 'i2', kind: 'tool_result', subkind: 'fs.read', call_id: 'in-1', parent_id: 'do-1', orig_out_bytes: 4096, image_count: 9 },
      { id: 'i3', kind: 'tool_call', subkind: 'git.log', call_id: 'in-2', orig_in_bytes: 999 },
      { id: 'i4', kind: 'tool_call', subkind: 'git.log', call_id: 'in-3', parent_id: 'other', orig_in_bytes: 999 }
    ]
  };
  const rows = rowsOf(h.auRenderMetaGrid(outer));
  assert.deepEqual(values(rows, 'Request context (shared)'), ['+2.5k (10000 → 12500 · shared across parallel calls)']);
  assert.deepEqual(values(rows, 'Estimated tokens (bytes)'), ['~+1.8k est. (in 2.0 KB + out 5.2 KB)']);
  assert.deepEqual(values(rows, 'Outer payload bytes'), ['in 2.0 KB · out 5.2 KB']);
  assert.deepEqual(values(rows, 'Inner ws/do bytes'), ['fs.read: in 100 B · out 4.0 KB'], 'only parent_id matches, never summed into outer');
  assert.deepEqual(values(rows, 'Images'), ['2 (1.5 KB)']);
  assert.ok(!rows.some((r) => r[0].startsWith('meta.')), 'metric meta keys are not repeated');

  const inner = rowsOf(h.auRenderMetaGrid({
    inspectEventId: 'i2',
    activeEnvelope: { id: 'i2', kind: 'tool_result', meta: { orig_out_bytes: 2048, image_count: 1 } },
    activeSummary: { ctx_before: 5 }
  }));
  assert.deepEqual(values(inner, 'Inner ws/do bytes'), ['out 2.0 KB']);
  assert.deepEqual(values(inner, 'Images'), ['1'], 'unknown image bytes show the count alone');
  assert.deepEqual(values(inner, 'Request context (shared)'), ['5 → —']);
  assert.deepEqual(values(inner, 'Outer payload bytes'), [], 'unknown sizes are omitted, never zero');
  assert.deepEqual(values(inner, 'Estimated tokens (bytes)'), []);
});

test('linked events and do-group rows label inner bytes', () => {
  const h = loadAuditWindowHelpers();
  h.wsT = enT;
  const html = h.auRenderLinkedEventsTab({ linkedEvents: [
    { id: 'i1', kind: 'tool_call', orig_in_bytes: 100 },
    { id: 'i2', kind: 'tool_result' }
  ] });
  assert.equal(html.split('inner ').length - 1, 1);
  assert.ok(html.includes('<span class="au-evmeta">inner in 100 B</span>'));
  assert.equal(h.auInnerBadge([{ orig_in_bytes: 100 }, { orig_out_bytes: 2048 }]),
    '<span class="au-evmeta">inner in 100 B · out 2.0 KB</span>');

  const ctrl = loadAuditControllerHarness(async () => jsonAnswer({}));
  ctrl.ctx.wsT = enT;
  ctrl.ctx.WsAudit.openEvent('x');
  const win = ctrl.ctx.WsAudit.windows()[0];
  const panel = addPanel(ctrl, win);
  Object.assign(win, { loading: false, errorState: null, tab: 'events', groupCalls: [
    { id: 'c1', events: [{ kind: 'tool_call', subkind: 'fs.read', orig_in_bytes: 100 }, { kind: 'tool_result', orig_out_bytes: 2048 }] },
    { id: 'c2', events: [{ kind: 'tool_call', subkind: 'fs.list' }] }
  ] });
  ctrl.ctx.WsAudit.renderWindow(win);
  assert.ok(panel.innerHTML.includes('<span class="au-evmeta">inner in 100 B · out 2.0 KB</span></button>'));
  assert.equal(panel.innerHTML.split('au-evmeta').length - 1, 1);
});

function addPanel(ctrl, win) {
  const panel = ctrl.makeEl('DIV');
  panel.className = 'au-panel';
  let html = '';
  Object.defineProperty(panel, 'innerHTML', { get: () => html, set: (v) => { html = v; } });
  win.el.appendChild(panel);
  return panel;
}

test('live conversation events re-read unresolved request ctx without polling (9569)', async () => {
  const urls = [];
  let resolved = false;
  const call = (id, extra) => Object.assign({ id: 'e-' + id, seq: 1, kind: 'tool_call', call_id: id, in_bytes: 400 }, extra);
  const summaries = () => ({
    c1: call('c1', { request_id: 'r1', ctx_before: resolved ? 10000 : null, ctx_after: resolved ? 12500 : null }),
    c2: call('c2', { seq: 2, ctx_before: null, ctx_after: null }),
    c3: call('c3', { seq: 3, ctx_before: null, ctx_after: null })
  });
  const ctrl = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    const u = new URL('http://localhost' + url);
    if (u.pathname.includes('/audit/event/')) return jsonAnswer({ id: 'e-c1', kind: 'tool_call', call_id: 'c1', in_bytes: 400 });
    const id = u.searchParams.get('call');
    if (id) return jsonAnswer({ call: summaries()[id], events: [] });
    if (u.searchParams.get('after')) return jsonAnswer({ events: [summaries().c3], before: 'e-c3', after: 'e-c3', end: false });
    return jsonAnswer({ events: [summaries().c1, summaries().c2], before: 'e-c1', after: 'e-c2', end: true });
  });
  ctrl.ctx.wsT = enT;
  const lookups = () => urls.filter((u) => u.includes('?call=')).map((u) => new URL('http://localhost' + u).searchParams.get('call'));
  const emit = (type, detail) => ctrl.doc.dispatchEvent({ type, detail });
  const r1 = makeCallRow(ctrl.makeEl, 'c1');
  const r2 = makeCallRow(ctrl.makeEl, 'c2');
  ctrl.convo.appendChild(r1);
  ctrl.convo.appendChild(r2);
  await ctrl.ctx.WsAudit.hydrate();
  assert.equal(r1.getAttribute('data-au-ctx-pending'), '1');
  assert.equal(r2.getAttribute('data-au-ctx-pending'), null, 'no request_id means never re-read');

  ctrl.ctx.WsAudit.openCall('c1', r1);
  await settle();
  const win = ctrl.ctx.WsAudit.windows()[0];
  const panel = addPanel(ctrl, win);
  win.tab = 'meta';
  urls.length = 0;

  // A new forward event triggers one more look at the unresolved call.
  const r3 = makeCallRow(ctrl.makeEl, 'c3');
  ctrl.convo.appendChild(r3);
  await ctrl.ctx.WsAudit.hydrate();
  await settle();
  assert.deepEqual(lookups(), ['c1']);
  assert.equal(r1.getAttribute('data-au-ctx-pending'), '1', 'still unresolved, and nothing retries by itself');

  resolved = true;
  urls.length = 0;
  emit('ws-entries-merged', {});
  emit('ws-entries-merged', {});
  await settle();
  assert.deepEqual(lookups(), ['c1'], 'in-flight reads coalesce');
  assert.ok(r1.querySelector('.au-tok').title.startsWith('Request ctx +2.5k (10000 → 12500'), 'cached summary replaced by id');
  assert.equal(r1.getAttribute('data-au-ctx-pending'), null);
  assert.equal(win.callSummary.ctx_after, 12500);
  assert.ok(panel.innerHTML.includes('+2.5k (10000 → 12500 · shared across parallel calls)'), 'open meta grid refreshes');

  urls.length = 0;
  emit('ws-entries-merged', {});
  emit('ws-call-details-updated', { el: { querySelector: () => r2 }, completed: true, fromHydration: true });
  await ctrl.ctx.WsAudit.hydrate();
  await settle();
  assert.deepEqual(urls, [], 'resolved rows, hydration echoes and hydrated rows cause no request');

  emit('ws-call-summary-synced', { el: { querySelector: () => r2 }, completed: true });
  await settle();
  assert.deepEqual(lookups(), ['c2'], 'a completed call is re-read whatever its ctx state');
  assert.equal(urls.length, 1);
});

// --- review repairs: meta unknown output, live result refresh, ctx re-reads ---
const metaRows = (html) => [...html.matchAll(/<span class="au-k">([^<]*)<\/span><span class="au-v">([^<]*)<\/span>/g)].map((m) => [m[1], m[2]]);
const metaValue = (html, key) => metaRows(html).filter((r) => r[0] === key).map((r) => r[1]);

test('meta grid never reports unknown tool_call output as zero bytes', () => {
  const h = loadAuditControllerHarness(async () => jsonAnswer({})).ctx;
  h.wsT = enT;
  const html = h.auRenderMetaGrid({
    callId: 'c1',
    activeEnvelope: { id: 'e1', kind: 'tool_call', call_id: 'c1', in_bytes: 2048, out_bytes: 0 },
    linkedEvents: []
  });
  assert.deepEqual(metaValue(html, 'Outer payload bytes'), ['in 2.0 KB']);
  assert.deepEqual(metaValue(html, 'Estimated tokens (bytes)'), ['~+512 est. (in 2.0 KB)']);
  assert.ok(!html.includes('out 0 B'), html);
});

test('an open meta window picks up a result delivered by a live completion', async () => {
  let done = false;
  const envelopes = [];
  const call = { id: 'e1', seq: 1, kind: 'tool_call', call_id: 'c1', in_bytes: 2048 };
  const result = { id: 'e2', seq: 2, kind: 'tool_result', call_id: 'c1', out_bytes: 4096, image_count: 2, image_bytes: 1536 };
  const ctrl = loadAuditControllerHarness(async (url) => {
    if (url.includes('/audit/event/')) {
      envelopes.push(url.split('/audit/event/')[1]);
      return jsonAnswer(url.endsWith('/e2') ? { id: 'e2', kind: 'tool_result', call_id: 'c1', out_bytes: 4096 }
        : { id: 'e1', kind: 'tool_call', call_id: 'c1', in_bytes: 2048, out_bytes: 0 });
    }
    return jsonAnswer({ call, events: done ? [call, result] : [call] });
  });
  ctrl.ctx.wsT = enT;
  const row = makeCallRow(ctrl.makeEl, 'c1');
  ctrl.convo.appendChild(row);
  ctrl.ctx.WsAudit.openCall('c1', row);
  await settle();
  const win = ctrl.ctx.WsAudit.windows()[0];
  const panel = addPanel(ctrl, win);
  win.tab = 'meta';
  ctrl.ctx.WsAudit.renderWindow(win);
  assert.deepEqual(metaValue(panel.innerHTML, 'Outer payload bytes'), ['in 2.0 KB']);
  assert.ok(!panel.innerHTML.includes('out 0 B'));
  assert.deepEqual(envelopes, ['e1']);

  done = true;
  ctrl.doc.dispatchEvent({ type: 'ws-call-summary-synced', detail: { el: { querySelector: () => row }, completed: true } });
  await settle();
  assert.deepEqual(envelopes, ['e1', 'e2'], 'the result envelope is fetched');
  assert.equal(win.resultEventId, 'e2');
  assert.equal(win.resultEnvelope.id, 'e2');
  assert.deepEqual(metaValue(panel.innerHTML, 'Outer payload bytes'), ['in 2.0 KB · out 4.0 KB']);
  assert.deepEqual(metaValue(panel.innerHTML, 'Estimated tokens (bytes)'), ['~+1.5k est. (in 2.0 KB + out 4.0 KB)']);
  assert.deepEqual(metaValue(panel.innerHTML, 'Images'), ['2 (1.5 KB)']);
});

// Rows for the given call summaries, hydrated once; lookups() lists re-reads.
async function ctxRereads(events, answer) {
  const urls = [];
  const ctrl = loadAuditControllerHarness(async (url) => {
    urls.push(url);
    const id = new URL('http://localhost' + url).searchParams.get('call');
    if (id) return jsonAnswer(await answer(id));
    return jsonAnswer({ events, before: events[0].id, after: events[events.length - 1].id, end: true });
  });
  ctrl.ctx.wsT = enT;
  const rows = {};
  for (const ev of events) {
    rows[ev.call_id] = makeCallRow(ctrl.makeEl, ev.call_id);
    ctrl.convo.appendChild(rows[ev.call_id]);
  }
  await ctrl.ctx.WsAudit.hydrate();
  await settle();
  const lookups = () => urls.filter((u) => u.includes('?call=')).map((u) => new URL('http://localhost' + u).searchParams.get('call'));
  const emit = async (type, id) => {
    ctrl.doc.dispatchEvent({ type, detail: id ? { el: { querySelector: () => rows[id] }, completed: true } : {} });
    await settle();
  };
  return { rows, urls, lookups, emit, pending: (id) => rows[id].getAttribute('data-au-ctx-pending') };
}
const ctxCall = (n, extra) => Object.assign({ id: 'e-c' + n, seq: n, kind: 'tool_call', call_id: 'c' + n, request_id: 'r' + n, ctx_before: null, ctx_after: null }, extra);

test('a row a later resolved request leaves unresolvable stops being re-read', async () => {
  const events = [ctxCall(1, { ctx_before: 1000 }), ctxCall(2, { ctx_before: 2000, ctx_after: 2500 })];
  const s = await ctxRereads(events, (id) => ({ call: events.find((e) => e.call_id === id), events: [] }));
  assert.equal(s.pending('c1'), '1');
  await s.emit('ws-entries-merged');
  await s.emit('ws-entries-merged');
  await s.emit('ws-entries-merged');
  assert.deepEqual(s.lookups(), ['c1']);
  assert.equal(s.pending('c1'), null);
  await s.emit('ws-call-summary-synced', 'c1');
  assert.deepEqual(s.lookups(), ['c1', 'c1'], 'an explicit completion still reads');
});

test('a completing call re-reads only itself, not its pending siblings', async () => {
  const events = [ctxCall(1), ctxCall(2)];
  const s = await ctxRereads(events, (id) => ({ call: events.find((e) => e.call_id === id), events: [] }));
  await s.emit('ws-call-summary-synced', 'c2');
  assert.deepEqual(s.lookups(), ['c2']);
});

test('a completion during an in-flight read reads once more and applies it', async () => {
  const held = [];
  const s = await ctxRereads([ctxCall(1)], () => new Promise((resolve) => held.push(resolve)));
  await s.emit('ws-entries-merged');
  await s.emit('ws-call-summary-synced', 'c1');
  assert.equal(held.length, 1, 'coalesced');
  held[0]({ call: ctxCall(1), events: [] });
  await settle();
  assert.equal(held.length, 2, 'one follow-up read');
  held[1]({ call: ctxCall(1, { ctx_before: 100, ctx_after: 2100 }), events: [] });
  await settle();
  assert.equal(held.length, 2);
  assert.equal(s.pending('c1'), null);
  assert.ok(s.rows.c1.querySelector('.au-tok').title.startsWith('Request ctx +2.0k (100 → 2100'));
});

test('a sweep reads the newest eight pending rows, then reaches the older ones', async () => {
  const events = Array.from({ length: 10 }, (_, i) => ctxCall(i + 1));
  const s = await ctxRereads(events, (id) => ({
    call: Object.assign({}, events.find((e) => e.call_id === id), { ctx_before: 10, ctx_after: 20 }), events: []
  }));
  await s.emit('ws-entries-merged');
  assert.deepEqual(s.lookups(), ['c3', 'c4', 'c5', 'c6', 'c7', 'c8', 'c9', 'c10']);
  s.urls.length = 0;
  await s.emit('ws-entries-merged');
  assert.deepEqual(s.lookups(), ['c1', 'c2']);
});

test('large and malformed data-URL headers stay lossless with exact ranges', () => {
  const h = loadAuditWindowHelpers();
  const payload = 'QUJDREVG'.repeat(262144); // 2 MiB, single case: no bare run
  const mixed = 'aB3d'.repeat(524288);
  const short = 'QUJD'.repeat(64);
  const long = 'data:image/png;' + 'k=v;'.repeat(80) + 'base64,';
  const cases = [
    ['valid header', 'data:image/png;base64,' + payload, [[22, payload.length, 'data']]],
    ['missing comma', 'data:image/png;base64 ' + short, []],
    ['missing ;base64', 'data:image/png,' + short, []],
    ['bad MIME', 'data:imagepng;base64,' + short, []],
    ['header over 256 chars', long + short, []],
    ['dense data: prefixes', 'data:'.repeat(400000), []],
    ['bare run after malformed header', 'data:image/png;base64 ' + mixed, [[22, mixed.length, 'bare']]]
  ];
  for (const [name, input, want] of cases) {
    const ranges = JSON.parse(JSON.stringify(h.auEncodedRanges(input)));
    assert.deepEqual(ranges, want.map(([start, len, kind]) => ({ start, end: start + len, kind })), name);
    let at = 0, joined = '';
    for (const r of ranges) { joined += input.slice(at, r.start) + input.slice(r.start, r.end); at = r.end; }
    assert.ok(joined + input.slice(at) === input, name);
  }
});
