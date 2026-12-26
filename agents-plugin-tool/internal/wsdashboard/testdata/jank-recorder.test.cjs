const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const ASSETS_DIR = path.join(__dirname, '..', 'assets');
const jankSource = readAssetSource('wsdashboard', 'dashboard-jank.js');
const shellSource = fs.readFileSync(path.join(ASSETS_DIR, 'shell.js'), 'utf8');

function createFakeDOM(opts = {}) {
  function makeEl(tag) {
    const el = {
      tagName: String(tag || 'DIV').toUpperCase(),
      id: '',
      className: '',
      type: '',
      tabIndex: 0,
      hidden: false,
      disabled: false,
      attrs: Object.create(null),
      children: [],
      parentNode: null,
      isConnected: true,
      listeners: Object.create(null),
      focused: false,
      _text: '',
      setAttribute(k, v) {
        this.attrs[k] = String(v);
        if (k === 'id') this.id = String(v);
      },
      getAttribute(k) {
        return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
      },
      hasAttribute(k) {
        return Object.prototype.hasOwnProperty.call(this.attrs, k);
      },
      appendChild(child) {
        child.parentNode = this;
        this.children.push(child);
        return child;
      },
      addEventListener(type, fn) {
        if (!this.listeners[type]) this.listeners[type] = [];
        this.listeners[type].push(fn);
      },
      dispatch(type, ev = {}) {
        const event = Object.assign({ target: this, preventDefault() {} }, ev);
        const list = this.listeners[type] || [];
        for (const fn of list) fn(event);
      },
      focus() {
        this.focused = true;
        doc.activeElement = this;
      },
      querySelectorAll(sel) {
        const cls = sel.startsWith('.') ? sel.slice(1) : null;
        const out = [];
        function walk(node) {
          for (const ch of node.children || []) {
            if (cls && String(ch.className || '').split(/\s+/).includes(cls)) out.push(ch);
            walk(ch);
          }
        }
        walk(this);
        return out;
      },
      querySelector(sel) {
        return this.querySelectorAll(sel)[0] || null;
      }
    };
    Object.defineProperty(el, 'textContent', {
      get() {
        if (this.children.length === 0) return this._text;
        return this._text + this.children.map((c) => c.textContent).join('');
      },
      set(v) {
        this._text = String(v == null ? '' : v);
        this.children = [];
      }
    });
    return el;
  }

  const root = makeEl('html');
  if (opts.mode) root.setAttribute('data-mode', opts.mode);
  if (opts.sysopen !== false) root.setAttribute('data-sysopen', '1');
  const body = makeEl('body');
  const triggerBtn = makeEl('button');
  triggerBtn.id = 'gear';
  body.appendChild(triggerBtn);

  const doc = {
    documentElement: root,
    body,
    activeElement: triggerBtn,
    createElement(tag) { return makeEl(tag); }
  };
  return { doc, body, triggerBtn };
}

function loadJankEnv(opts = {}) {
  let perfClock = typeof opts.startClock === 'number' ? opts.startClock : 1000;
  let wallClock = typeof opts.startWall === 'number' ? opts.startWall : 1700000000000;
  let observerRegistered = null;
  const { doc, body, triggerBtn } = createFakeDOM(opts);
  const toasts = [];

  class FakePerformanceObserver {
    constructor(cb) {
      this._cb = cb;
      observerRegistered = this;
      this.options = null;
      this.disconnected = false;
    }
    observe(options) {
      if (opts.throwOnObserve && opts.throwOnObserve.includes(options.type)) {
        throw new Error('unsupported type ' + options.type);
      }
      this.options = options;
    }
    disconnect() {
      this.disconnected = true;
    }
  }
  FakePerformanceObserver.supportedEntryTypes = opts.supportedEntryTypes !== undefined
    ? opts.supportedEntryTypes
    : ['long-animation-frame', 'longtask'];

  const ctx = {
    console,
    Math,
    Date: Object.assign(function (...a) { return a.length ? new Date(...a) : new Date(wallClock); }, { now: () => wallClock }),
    JSON,
    Array,
    Object,
    String,
    Number,
    RegExp,
    Error,
    isFinite,
    performance: { now: () => perfClock },
    WeakRef: opts.WeakRef || WeakRef,
    PerformanceObserver: opts.noObserver ? undefined : FakePerformanceObserver,
    document: doc,
    location: { pathname: opts.pathname || '/shell', origin: 'http://127.0.0.1:8080' },
    fetch: opts.fetch,
    AbortController: opts.AbortController,
    window: null,
    wsSourceMap: opts.sourceMap || null,
    WsToast: { show(msg) { toasts.push(msg); } },
    wsT(key, ...args) {
      return args.length ? key + ':' + args.join(',') : key;
    }
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(jankSource, ctx, { filename: 'dashboard-jank.js' });
  if (opts.withShell) {
    vm.runInNewContext(shellSource, ctx, { filename: 'shell.js' });
  }

  return {
    WsJank: ctx.WsJank,
    WsShell: ctx.WsShell,
    ctx,
    doc,
    body,
    triggerBtn,
    toasts,
    getObserver: () => observerRegistered,
    advance(ms) {
      perfClock += ms;
      wallClock += ms;
    },
    emitObserver(entries) {
      assert.ok(observerRegistered, 'expected registered PerformanceObserver');
      observerRegistered._cb({ getEntries: () => entries });
    }
  };
}

test('dashboard-jank.js preserves strict zero-IO, zero-timer, zero-layout-read invariants', () => {
  assert.doesNotMatch(jankSource, /\bsetInterval\b|\bsetTimeout\b|\brequestAnimationFrame\b/);
  assert.doesNotMatch(jankSource, /\blocalStorage\b|\bsessionStorage\b|\bindexedDB\b|\bXMLHttpRequest\b|\bEventSource\b|\bWebSocket\b/);
  // The only network I/O is the on-demand Latency Log snapshot/clear request.
  assert.equal((jankSource.match(/\bfetch\(/g) || []).length, 1);
  assert.match(jankSource, /var LATENCY_LOG_PATH = "\/api\/self\/latency-log";/);
  assert.match(jankSource, /fetch\(LATENCY_LOG_PATH, init\)/);
  assert.doesNotMatch(jankSource, /\bgetBoundingClientRect\b|\bgetClientRects\b|\boffsetHeight\b|\boffsetWidth\b|\bscrollHeight\b|\bgetComputedStyle\b/);
  assert.doesNotMatch(jankSource, /new\s+Error\s*\(/);
});

test('ignores frames, longtasks, and spans strictly below 400ms threshold', () => {
  const env = loadJankEnv();
  assert.equal(env.WsJank.mode(), 'loaf');
  assert.deepEqual(JSON.parse(JSON.stringify(env.getObserver().options)), { type: 'long-animation-frame', buffered: false });

  let notified = 0;
  env.WsJank.onChange(() => { notified++; });

  const tok = env.WsJank.begin('board', 'swap');
  env.advance(250);
  env.WsJank.end(tok, { region: 'board' });

  env.emitObserver([
    { entryType: 'long-animation-frame', startTime: 2000, duration: 399, blockingDuration: 349, scripts: [] },
    { entryType: 'longtask', startTime: 2600, duration: 399.9 }
  ]);

  assert.equal(env.WsJank.getStalls().length, 0);
  assert.equal(env.WsJank.getCrumbs().length, 1);
  assert.equal(notified, 0);
});

test('captures >= 400ms LoAF details, top 5 scripts sorted, and mapped source locations', () => {
  const env = loadJankEnv({
    mode: 'session',
    pathname: '/s/abc123def456',
    sourceMap: {
      scriptFile: 'dashboard-0123456789abcdef01234567.js',
      termFile: 'dashboard-fedcba9876543210fedcba98.js',
      totalChars: 600,
      totalLines: 30,
      files: [
        { file: 'dashboard.js', startChar: 0, endChar: 200, startLine: 1, endLine: 10 },
        { file: 'dashboard-board.js', startChar: 200, endChar: 600, startLine: 11, endLine: 30 }
      ]
    }
  });

  const tok = env.WsJank.begin('stream', 'ws.onmessage');
  env.advance(10);
  env.WsJank.end(tok, { event: 'region', bytes: 2048 });

  const scripts = [];
  for (let i = 0; i < 7; i++) {
    scripts.push({
      invoker: 'WS.onmessage',
      invokerType: 'event-listener',
      sourceURL: i === 6
        ? 'http://127.0.0.1:8080/s/dashboard-0123456789abcdef01234567.js?v=1'
        : 'http://127.0.0.1:8080/s/abc123def456',
      sourceFunctionName: 'fn' + i,
      sourceCharPosition: i === 6 ? 350 : 120,
      startTime: 2000 + i * 50,
      duration: 50 + i * 30,
      forcedStyleAndLayoutDuration: i === 6 ? 45 : 2,
      pauseDuration: i === 6 ? 12 : 0,
      windowAttribution: 'self'
    });
  }

  env.emitObserver([{
    entryType: 'long-animation-frame',
    startTime: 2000,
    duration: 512.4,
    blockingDuration: 462.4,
    renderStart: 2450,
    styleAndLayoutStart: 2480,
    firstUIEventTimestamp: 1980,
    scripts
  }]);

  const stalls = env.WsJank.getStalls();
  assert.equal(stalls.length, 1);
  const st = stalls[0];
  assert.equal(st.source, 'loaf');
  assert.equal(st.frameKind, 'session');
  assert.equal(st.durMs, 512.4);
  assert.equal(st.blockingMs, 462.4);
  assert.equal(st.renderMs, 62.4);
  assert.equal(st.forcedStyleMs, 32.4);
  assert.equal(st.renderTailMs, 32.4);
  assert.equal(st.scriptForcedStyleSumMs, 53);
  assert.equal(st.firstUIEventDeltaMs, 20);
  assert.equal(st.scripts.length, 5);
  assert.equal(st.scripts[0].fn, 'fn6');
  assert.equal(st.scripts[0].mappedFile, 'dashboard-board.js');
  assert.equal(st.scripts[0].charOffset, 150);
  assert.equal(st.scripts[0].durMs, 230);
  assert.equal(st.crumbs.length, 1);
  assert.equal(st.crumbs[0].event, 'region');
  assert.equal(st.crumbs[0].bytes, 2048);

  // Also verify terminal.js & exact line:col mapping
  const termLoc = env.WsJank.mapLocation({
    url: 'http://127.0.0.1:8080/s/dashboard-fedcba9876543210fedcba98.js',
    line: 261,
    col: 9
  });
  assert.equal(termLoc.loc, 'terminal.js:261:9');
  const bundleLineLoc = env.WsJank.mapLocation({
    url: 'http://127.0.0.1:8080/s/dashboard-0123456789abcdef01234567.js',
    line: 15,
    col: 4
  });
  assert.equal(bundleLineLoc.loc, 'dashboard-board.js:5:4');
});

test('falls back to longtask (buffered:false) when LoAF is unavailable', () => {
  const env = loadJankEnv({ supportedEntryTypes: ['longtask'] });
  assert.equal(env.WsJank.mode(), 'longtask');
  assert.deepEqual(JSON.parse(JSON.stringify(env.getObserver().options)), { type: 'longtask', buffered: false });

  env.emitObserver([{
    entryType: 'longtask',
    startTime: 3000,
    duration: 460,
    attribution: [{ name: 'self', containerType: 'window' }]
  }]);

  const stalls = env.WsJank.getStalls();
  assert.equal(stalls.length, 1);
  assert.equal(stalls[0].source, 'longtask');
  assert.equal(stalls[0].blockingMs, 410);
});

test('merges overlapping Layer C nested spans + subsequent LoAF into one stall while keeping disjoint stalls separate', () => {
  const relayed = [];
  const env = loadJankEnv({ startClock: 1000 });
  env.WsJank.setRelay((s) => relayed.push(s));

  const outer = env.WsJank.begin('stream', 'ws.onmessage');
  env.advance(10);
  const inner = env.WsJank.begin('board', 'morphBoard');
  env.advance(420);
  env.WsJank.end(inner, { count: 12 });
  env.advance(5);
  env.WsJank.end(outer, { event: 'region' });

  // Emits twice via relay with the EXACT same id, upserted on LoAF arrival.
  assert.equal(env.WsJank.getStalls().length, 1);
  const id = env.WsJank.getStalls()[0].id;
  assert.equal(relayed.length, 2);
  assert.equal(relayed[1].id, id);

  env.emitObserver([{
    entryType: 'long-animation-frame',
    startTime: 1000,
    duration: 440,
    blockingDuration: 390,
    scripts: [{ invoker: 'ws.onmessage', duration: 425, sourceURL: '/shell' }]
  }]);

  const stalls = env.WsJank.getStalls();
  assert.equal(stalls.length, 1);
  assert.equal(stalls[0].id, id);
  assert.deepEqual(JSON.parse(JSON.stringify(stalls[0].sources.sort())), ['loaf', 'span']);
  assert.equal(stalls[0].durMs, 440);
  assert.equal(stalls[0].scripts.length, 1);

  // Adjacent/disjoint subsequent stall starting right at end of previous (1440..1900) stays distinct.
  env.emitObserver([{
    entryType: 'long-animation-frame',
    startTime: 1440,
    duration: 460,
    blockingDuration: 410,
    scripts: []
  }]);
  assert.equal(env.WsJank.getStalls().length, 2);
});

test('keeps 128-slot crumb buffer and 10-stall FIFO buffer cleanly bounded', () => {
  const env = loadJankEnv();
  for (let i = 0; i < 200; i++) {
    env.WsJank.crumb('convo', 'op-' + i);
  }
  const crumbs = env.WsJank.getCrumbs();
  assert.equal(crumbs.length, 128);
  assert.equal(crumbs[0].op, 'op-72');
  assert.equal(crumbs[127].op, 'op-199');

  for (let s = 1; s <= 15; s++) {
    env.emitObserver([{
      entryType: 'long-animation-frame',
      startTime: s * 1000,
      duration: 400 + s,
      blockingDuration: 350 + s,
      scripts: []
    }]);
  }
  const stalls = env.WsJank.getStalls();
  assert.equal(stalls.length, 10);
  assert.equal(stalls[0].durMs, 406);
  assert.equal(stalls[9].durMs, 415);
  assert.equal(stalls[9].crumbs.length, 25);
});

test('cross-frame WsShell validation and shell ingest survive iframe pruning and scrub secrets', () => {
  const env = loadJankEnv({ withShell: true });
  assert.equal(env.WsShell.message({ wsShell: 'jank-stall', stall: null }), null);
  assert.equal(env.WsShell.message({ wsShell: 'jank-stall', stall: [] }), null);

  const iframe = loadJankEnv({
    mode: 'session',
    pathname: '/s/deadbeefcafebabe'
  });
  iframe.WsJank.setRelay((stall) => {
    const msg = env.WsShell.message({ wsShell: 'jank-stall', stall });
    assert.ok(msg, 'expected valid WsShell message');
    env.WsJank.ingest(msg.stall);
  });

  const secretTok = iframe.WsJank.begin('stream', {
    op: 'receiveRegion',
    event: 'Bearer super_secret_jwt_12345 C:\\Users\\alice\\secret.txt',
    prompt: 'PRIVATE CHAT CONTENT MUST BE DROPPED',
    ptyOutput: 'SECRET SHELL OUTPUT MUST BE DROPPED'
  });
  iframe.advance(450);
  iframe.WsJank.end(secretTok, {
    region: 'board',
    html: '<div>sensitive conversation DOM</div>',
    hex: '0123456789abcdef0123456789abcdef'
  });

  // Dispose iframe instance; shell still keeps the relayed stall.
  iframe.WsJank.clear();
  const topStalls = env.WsJank.getStalls();
  assert.equal(topStalls.length, 1);
  const raw = env.WsJank.formatJSON();
  assert.doesNotMatch(raw, /PRIVATE CHAT CONTENT|SECRET SHELL OUTPUT|sensitive conversation DOM|super_secret_jwt_12345|alice|deadbeefcafebabe|0123456789abcdef0123456789abcdef/);
  assert.match(raw, /Bearer <redacted>/);
  assert.match(raw, /<home>/);
});

test('modal UI handles empty state, stall selection, keyboard Escape, Copy Markdown/JSON, and Clear', () => {
  const env = loadJankEnv();
  const copied = [];
  let closedMenu = false;

  env.WsJank.openModal({
    copyText(txt, quiet) { copied.push({ txt, quiet }); },
    triggerEl: env.triggerBtn,
    closeMenu() { closedMenu = true; }
  });
  assert.equal(closedMenu, true);

  const scrim = env.body.querySelector('.d-jank-scrim');
  assert.ok(scrim && !scrim.hidden);
  const emptyBox = scrim.querySelector('.d-jank-empty');
  assert.equal(emptyBox.hidden, false);

  env.emitObserver([{
    entryType: 'long-animation-frame',
    startTime: 5000,
    duration: 615,
    blockingDuration: 565,
    scripts: [{ invoker: 'morphBoard', duration: 600, sourceURL: '/shell' }]
  }]);
  assert.equal(emptyBox.hidden, true);
  assert.equal(scrim.querySelectorAll('.d-jank-item').length, 1);

  const buttons = scrim.querySelectorAll('.d-jank-btn');
  buttons[0].dispatch('click'); // Copy Markdown
  buttons[1].dispatch('click'); // Copy JSON
  assert.equal(copied.length, 2);
  assert.match(copied[0].txt, /## Dashboard UI Stall Report/);
  assert.match(copied[1].txt, /"schema": "wsdashboard\.jank\.v1"/);
  assert.equal(env.toasts.length, 2);

  buttons[2].dispatch('click'); // Clear
  assert.equal(env.WsJank.count(), 0);
  assert.equal(emptyBox.hidden, false);

  const dialog = scrim.querySelector('.d-jank-modal');
  dialog.dispatch('keydown', { key: 'Escape' });
  assert.equal(scrim.hidden, true);
  assert.equal(env.triggerBtn.focused, true);
});

test('mapLocation resolves FrameScriptFile sub-files from frameFiles before frame-core fallback', () => {
  const env = loadJankEnv();
  const map = {
    scriptFile: 'dashboard-0123456789abcdef01234567.js',
    frameScriptFile: 'dashboard-fedcba9876543210fedcba98.js',
    files: [],
    frameFiles: [
      { file: 'pill.js', startChar: 100, endChar: 500, startLine: 10, endLine: 29 },
      { file: 'stream-view.js', startChar: 5000, endChar: 15000, startLine: 3102, endLine: 3601 },
      { file: 'cards.js', startChar: 20000, endChar: 30000, startLine: 4001, endLine: 4800 }
    ]
  };

  const byLine = env.WsJank.mapLocation({
    url: 'http://127.0.0.1:8080/s/dashboard-fedcba9876543210fedcba98.js',
    line: 3375,
    col: 9
  }, map);
  assert.equal(byLine.mappedFile, 'stream-view.js');
  assert.equal(byLine.localLine, 274);
  assert.equal(byLine.loc, 'stream-view.js:274:9');

  const byChar = env.WsJank.mapLocation({
    url: '/s/dashboard-fedcba9876543210fedcba98.js',
    charPos: 23655
  }, map);
  assert.equal(byChar.mappedFile, 'cards.js');
  assert.equal(byChar.charOffset, 3655);
  assert.ok(byChar.approxLine >= 200 && byChar.approxLine <= 400);
  assert.match(byChar.loc, /^cards\.js:~/);

  const fallback = env.WsJank.mapLocation({
    url: '/s/dashboard-fedcba9876543210fedcba98.js',
    line: 15
  }, { frameScriptFile: 'dashboard-fedcba9876543210fedcba98.js', files: [] });
  assert.equal(fallback.mappedFile, '');
  assert.equal(fallback.attribution, 'unmapped-inline');
});

test('100-399ms LoAF running counters do not evict >=400ms ring and surface in modal, exports, and shell relay', () => {
  const env = loadJankEnv({ withShell: true });
  assert.equal(env.WsShell.message({ wsShell: 'jank-minor', durMs: 'bad', topInvoker: 'x' }), null);

  for (let i = 0; i < 10; i++) {
    env.emitObserver([{
      entryType: 'long-animation-frame',
      startTime: 1000 + i * 1000,
      duration: 450 + i,
      blockingDuration: 400 + i,
      scripts: [{ invoker: 'heavyOp' + i, duration: 420 }]
    }]);
  }
  assert.equal(env.WsJank.count(), 10);
  const firstIdBefore = env.WsJank.getStalls()[0].id;

  // Sub-100ms stays ignored; 100-399ms updates counters without touching >=400ms stalls.
  env.emitObserver([
    { entryType: 'long-animation-frame', startTime: 20000, duration: 85, scripts: [{ invoker: 'ignored', duration: 80 }] },
    { entryType: 'long-animation-frame', startTime: 21000, duration: 112.4, scripts: [{ invoker: 'EventTarget.onmessage', sourceFunctionName: 'syncWbUpdateItems', duration: 105 }] },
    { entryType: 'long-animation-frame', startTime: 22000, duration: 248.6, scripts: [{ invoker: 'ResizeObserver.callback', duration: 220 }] },
    { entryType: 'longtask', startTime: 23000, duration: 180 }
  ]);

  assert.equal(env.WsJank.count(), 10);
  assert.equal(env.WsJank.getStalls()[0].id, firstIdBefore);

  const stats = JSON.parse(JSON.stringify(env.WsJank.getMinorStats()));
  assert.deepEqual({ count100to399: stats.count100to399, maxMs100to399: stats.maxMs100to399, topInvoker: stats.topInvoker }, {
    count100to399: 2,
    maxMs100to399: 248.6,
    topInvoker: 'ResizeObserver.callback'
  });

  // Relayed minor LoAF from iframe via WsShell increments shell counters.
  const minorMsg = env.WsShell.message({ wsShell: 'jank-minor', durMs: 310, topInvoker: 'writeAnswers' });
  assert.ok(minorMsg);
  assert.equal(env.WsJank.ingestMinor(minorMsg), true);

  const parsedJson = JSON.parse(env.WsJank.formatJSON());
  assert.deepEqual({ count100to399: parsedJson.minorLoaf.count100to399, maxMs100to399: parsedJson.minorLoaf.maxMs100to399, topInvoker: parsedJson.minorLoaf.topInvoker }, {
    count100to399: 3,
    maxMs100to399: 310,
    topInvoker: 'writeAnswers'
  });

  const md = env.WsJank.formatMarkdown();
  assert.match(md, /\*\*100-399ms LoAFs\*\*: 3 \(max 310ms, max invoker: `writeAnswers`\)/);

  // Open modal even with 0 >=400ms stalls: minor LoAF appears in subtitle and exports stay enabled.
  env.WsJank.clear();
  env.emitObserver([{ entryType: 'long-animation-frame', startTime: 30000, duration: 145, scripts: [{ invoker: 'outboxAcked', duration: 130 }] }]);
  env.WsJank.openModal({});
  const scrim = env.body.querySelector('.d-jank-scrim');
  const subText = scrim.querySelector('.d-jank-sub').textContent;
  assert.match(subText, /js\.jank\.minor\.summary:1,145,.*outboxAcked/);
  assert.equal(scrim.querySelectorAll('.d-jank-btn')[0].disabled, false);

  scrim.querySelectorAll('.d-jank-btn')[2].dispatch('click'); // Clear
  assert.deepEqual(((v) => ({ count100to399: v.count100to399, maxMs100to399: v.maxMs100to399, topInvoker: v.topInvoker }))(env.WsJank.getMinorStats()), {
    count100to399: 0,
    maxMs100to399: 0,
    topInvoker: ''
  });
});


function exactMap(source = 'x'.repeat(90) + '\nshort\nlast') {
  const body = source.replace(/\\n/g, '\n');
  const starts = [0];
  for (let i = 0; i < body.length; i++) if (body[i] === '\n') starts.push(i + 1);
  return { bundleHash: 'a'.repeat(64), inlineHash: 'b'.repeat(64),
    scriptFile: 'dashboard-' + 'a'.repeat(24) + '.js',
    inlineScriptFile: 'dashboard-inline-' + 'b'.repeat(24) + '.js',
    files: [{ file: 'precise.js', startChar: 0, endChar: body.length, startLine: 1, endLine: starts.length, lineStarts: starts }],
    inlineFiles: [{ file: 'inline.js', startChar: 0, endChar: body.length, startLine: 1, endLine: starts.length, lineStarts: starts }] };
}

function loaf(scripts, startTime = 2000, duration = 500) {
  return { entryType: 'long-animation-frame', startTime, duration, scripts };
}

test('exact UTF-16 line lookup happens on snapshot/export only, retains raw offsets and bundle identity', () => {
  const map = exactMap('a'.repeat(90) + '\n\u{1f600}\nlast');
  const lines = map.files[0].lineStarts;
  let reads = 0;
  Object.defineProperty(map.files[0], 'lineStarts', { get() { reads++; return lines; } });
  const env = loadJankEnv({ sourceMap: map });
  const relays = [];
  env.WsJank.setRelay((v) => relays.push(v));
  env.emitObserver([loaf([{ windowAttribution: 'self', sourceURL: '/s/' + map.scriptFile,
    sourceCharPosition: 94, duration: 450 }])]);
  assert.equal(reads, 0, 'observer and relay perform no line lookup');
  assert.equal(relays[0].scripts[0].rawCharOffset, 94);
  const script = env.WsJank.getStalls()[0].scripts[0];
  assert.ok(reads > 0);
  assert.equal(script.localLine, 3);
  assert.equal(script.loc, 'precise.js:3');
  assert.equal(script.approxLine, null);
  assert.equal(script.attribution, 'exact-bundle');
  assert.equal(script.sameWindow, true);
  assert.equal(script.rawCharOffset, 94);
  assert.equal(JSON.parse(env.WsJank.formatJSON()).bundle.hash, 'a'.repeat(64));
  assert.match(env.WsJank.formatMarkdown(), /precise\.js:3/);
});

test('inline source identity maps only the actual bundle, rejects page URLs, out of range and foreign resources', () => {
  const map = exactMap();
  const env = loadJankEnv({ sourceMap: map });
  const resolve = (url, charPos) => env.WsJank.mapLocation({ url, charPos });
  assert.equal(resolve('/s/' + map.inlineScriptFile, 91).attribution, 'exact-inline-bundle');
  assert.equal(resolve('/s/' + map.inlineScriptFile, 91).localLine, 2);
  for (const url of ['/s/arbitrary', '/shell', '', 'http://other.test/s/' + map.scriptFile,
    '/other/' + map.scriptFile]) {
    assert.equal(resolve(url, 91).mappedFile, '', url);
  }
  assert.equal(resolve('/s/' + map.inlineScriptFile, 100000).mappedFile, '');
  env.emitObserver([loaf([{ windowAttribution: 'self', sourceURL: 'http://other.test/s/' + map.scriptFile,
    sourceCharPosition: 91, duration: 450 }])]);
  assert.equal(env.WsJank.getStalls()[0].scripts[0].mappedFile, '', 'origin survives privacy scrubbing as a verification decision');
});

test('descendants never borrow observer map, same-origin descendants may use their own verified map', () => {
  const map = exactMap();
  const childMap = exactMap();
  childMap.bundleHash = 'c'.repeat(64);
  childMap.files[0].file = 'child.js';
  const env = loadJankEnv({ sourceMap: map });
  const scripts = [
    { windowAttribution: 'descendant', sourceURL: '/s/' + map.scriptFile, sourceCharPosition: 91, duration: 200 },
    { window: { __wsJankMap: childMap }, windowAttribution: 'descendant', sourceURL: '/s/' + childMap.scriptFile, sourceCharPosition: 91, duration: 220 },
    { windowAttribution: 'unknown', sourceURL: '/s/' + map.scriptFile, sourceCharPosition: 91, duration: 250 }
  ];
  env.emitObserver([loaf(scripts)]);
  const captured = env.WsJank.getStalls()[0].scripts;
  assert.equal(captured[0].attribution, 'unmapped-descendant');
  assert.equal(captured[1].mappedFile, 'child.js');
  assert.equal(captured[1].sameWindow, false);
  assert.equal(captured[2].attribution, 'unmapped-descendant');
  assert.equal(captured[2].mappedFile, '');
  assert.equal(captured[2].rawCharOffset, 91);
  const shell = loadJankEnv({ sourceMap: map });
  shell.WsJank.ingest(JSON.parse(JSON.stringify(env.WsJank.getStalls()[0])));
  assert.equal(shell.WsJank.getStalls()[0].scripts[1].mappedFile, '', 'different build on relay must not be reinterpreted');
});

test('minor histogram distinguishes frequency from longest frame and remains bounded with accurate overflow', () => {
  const env = loadJankEnv();
  for (let i = 0; i < 7; i++) env.emitObserver([loaf([{ invoker: 'frequent', duration: 100, forcedStyleAndLayoutDuration: i }], 2000 + i * 1000, 120)]);
  env.emitObserver([loaf([{ invoker: 'worst', duration: 300, forcedStyleAndLayoutDuration: 25 }], 20000, 390)]);
  let stats = env.WsJank.getMinorStats();
  assert.equal(stats.count, 8);
  assert.equal(stats.maxInvoker, 'worst');
  assert.equal(stats.maxMs, 390);
  assert.equal(stats.invokers[0].invoker, 'frequent');
  assert.equal(stats.invokers[0].count, 7);
  assert.equal(stats.invokers[0].totalMs, 840);
  assert.equal(stats.invokers[0].maxForcedStyleMs, 6);
  for (let i = 0; i < 1100; i++) env.emitObserver([loaf([{ invoker: 'new-' + i, duration: 110 }], 30000 + i * 1000, 120)]);
  stats = env.WsJank.getMinorStats();
  assert.equal(stats.count, 1108);
  assert.equal(stats.invokerWindowCount, 1024);
  assert.equal(stats.invokerSamplesDropped, 84);
  assert.equal(stats.invokers.length, 17);
  assert.equal(stats.invokers.reduce((sum, v) => sum + v.count, 0), 1024);
  assert.equal(stats.maxInvoker, 'worst');
  env.WsJank.clear();
  assert.equal(env.WsJank.getMinorStats().invokers.length, 0);
});

test('render tail is separate from real forced layout summed across captured scripts, including relays and merges', () => {
  const env = loadJankEnv();
  env.emitObserver([{ ...loaf(Array.from({ length: 8 }, (_, i) => ({ duration: 100 - i, forcedStyleAndLayoutDuration: 1 + i }))),
    renderStart: 2400, styleAndLayoutStart: 2450 }]);
  const s = env.WsJank.getStalls()[0];
  assert.equal(s.renderTailMs, 50);
  assert.equal(s.scriptForcedStyleSumMs, 15);
  assert.equal(s.forcedStyleMs, 50);
  assert.equal(s.allScriptForcedStyleSumMs, 36);
  assert.equal(s.capturedScriptCount, 5);
  assert.equal(s.totalScriptCount, 8);
  const shell = loadJankEnv();
  shell.WsJank.ingest(JSON.parse(JSON.stringify(s)));
  assert.equal(shell.WsJank.getStalls()[0].renderTailMs, 50);
  assert.equal(shell.WsJank.getStalls()[0].scriptForcedStyleSumMs, 15);
  env.emitObserver([loaf([], 4000)]);
  assert.equal(env.WsJank.getStalls()[1].scriptForcedStyleSumMs, 0);
  assert.equal(env.WsJank.getStalls()[1].renderTailMs, null);
});


test('phase timing and observer capture never probe DOM after recorder initialization', () => {
 const env = loadJankEnv();
 env.doc.documentElement.getAttribute = () => { throw new Error('timing touched DOM'); };
 const tok = env.WsJank.begin('swap', 'bootWrites');
 env.advance(7);
 env.WsJank.end(tok);
 env.emitObserver([loaf([], 4000)]);
 assert.equal(env.WsJank.getCrumbs()[0].durMs, 7);
 assert.equal(env.WsJank.count(), 1);
});


test('breadcrumb-only phase timing never notifies or renders even above the stall threshold', () => {
 const env = loadJankEnv();
 let notifications = 0;
 env.WsJank.onChange(() => { notifications++; });
 const tok = env.WsJank.begin('swap', 'bootBoard', true);
 env.advance(600);
 env.WsJank.end(tok);
 assert.equal(env.WsJank.count(), 0);
 assert.equal(env.WsJank.getCrumbs()[0].durMs, 600);
 assert.equal(notifications, 0);
});


test('an overlapping empty LoAF replaces captured scripts together with their forced-layout sum', () => {
 const env = loadJankEnv();
 env.emitObserver([loaf([{ duration: 450, forcedStyleAndLayoutDuration: 30 }])]);
 env.emitObserver([loaf([], 2050)]);
 const s = env.WsJank.getStalls()[0];
 assert.equal(s.scripts.length, 0);
 assert.equal(s.scriptForcedStyleSumMs, 0);
});


test('compact line deltas decode only on snapshot and reuse the cached index', () => {
 const map = exactMap();
 delete map.files[0].lineStarts;
 delete map.inlineFiles;
 let reads = 0;
 Object.defineProperty(map.files[0], 'lineCodes', { get() { reads++; return '3NG'; } });
 const env = loadJankEnv({ sourceMap: map });
 env.WsJank.setRelay(() => {});
 env.emitObserver([loaf([{ windowAttribution: 'self', sourceURL: '/s/' + map.inlineScriptFile, sourceCharPosition: 91, duration: 450 }])]);
 assert.equal(reads, 0);
 assert.equal(env.WsJank.getStalls()[0].scripts[0].localLine, 2);
 const after = reads;
 assert.ok(after > 0);
 assert.equal(env.WsJank.getStalls()[0].scripts[0].localLine, 2);
 assert.equal(reads, after);
 assert.equal(env.WsJank.mapLocation({ url: '/s/' + map.inlineScriptFile, charPos: 97 }).localLine, 3);
 assert.equal(reads, after);
});

test('foreign maps are weak and collection becomes an explicit unmapped descendant', () => {
 let alive = true;
 class FakeWeakRef { constructor(value) { this.value = value; } deref() { return alive ? this.value : undefined; } }
 const map = exactMap(), child = exactMap();
 child.bundleHash = 'c'.repeat(64);
 const env = loadJankEnv({ sourceMap: map, WeakRef: FakeWeakRef });
 const relays = [];
 env.WsJank.setRelay(s => relays.push(s));
 env.emitObserver([loaf([{ window: { __wsJankMap: child }, windowAttribution: 'descendant', sourceURL: '/s/' + child.scriptFile, sourceCharPosition: 91, duration: 450 }])]);
 assert.equal(typeof relays[0].scripts[0]._sourceMap.deref, 'function');
 assert.notEqual(relays[0].scripts[0]._sourceMap, child);
 assert.equal(env.WsJank.getStalls()[0].scripts[0].localLine, 2);
 alive = false;
 const sc = env.WsJank.getStalls()[0].scripts[0];
 assert.equal(sc.attribution, 'unmapped-descendant');
 assert.equal(sc.unmappedReason, 'map-collected');
 assert.equal(sc.mappedFile, '');
 assert.equal(sc.localLine, null);
});

test('dominant LoAF retains one consistent script and render metric group across overlapping lighter frames', () => {
 const env = loadJankEnv();
 env.emitObserver([{ ...loaf([{ invoker: 'heavy', duration: 500, forcedStyleAndLayoutDuration: 30 }], 2000, 600), styleAndLayoutStart: 2500, renderStart: 2400, blockingDuration: 20 }]);
 env.emitObserver([{ ...loaf([], 2050, 410), styleAndLayoutStart: 2450, renderStart: 2000, blockingDuration: 200 }]);
 const s = env.WsJank.getStalls()[0];
 assert.equal(s.durMs, 600);
 assert.equal(s.blockingMs, 20);
 assert.equal(s.renderMs, 200);
 assert.equal(s.scripts[0].invoker, 'heavy');
 assert.equal(s.renderTailMs, 100);
 assert.equal(s.scriptForcedStyleSumMs, 30);
 assert.equal(s.forcedStyleMs, 100, 'deprecated v1 metric keeps its old meaning');
});

test('content IDs survive the real Frontend dump privacy scrub and legacy v1 metrics stay visible', () => {
 const map = exactMap(); map.mapId = 'c'.repeat(24);
 const env = loadJankEnv({ sourceMap: map });
 vm.runInNewContext(readAssetSource('wsdashboard', 'dashboard-frontend-dump-collect.js'), env.ctx);
 const dump = JSON.parse(env.ctx.WsDumpCollect.toJson(JSON.parse(env.WsJank.formatJSON())));
 assert.equal(dump.bundle.id, 'a'.repeat(24));
 assert.equal(dump.bundle.inlineId, 'b'.repeat(24));
 assert.equal(dump.bundle.mapId, 'c'.repeat(24));
 env.WsJank.ingest({ id: 'old', source: 'loaf', durMs: 500, forcedStyleMs: 90, scripts: [] });
 assert.equal(env.WsJank.getStalls()[0].scriptForcedStyleSumMs, null);
 assert.match(env.WsJank.formatMarkdown(), /legacyV1StyleLayout=90ms/);
});


test('descendant resource-only changes use their own full map identity', () => {
 const local = exactMap(), child = exactMap();
 local.mapId = 'c'.repeat(24);
 child.mapId = 'd'.repeat(24);
 child.termFile = 'dashboard-' + 'e'.repeat(24) + '.js';
 child.resourceFiles = { [child.termFile]: [{ file: 'terminal.js', startChar: 0, endChar: 100, startLine: 1, endLine: 2, lineCodes: '3N' }] };
 const env = loadJankEnv({ sourceMap: local });
 env.emitObserver([loaf([{ window: { __wsJankMap: child }, windowAttribution: 'descendant', sourceURL: '/s/' + child.termFile, sourceCharPosition: 91, duration: 450 }])]);
 const script = env.WsJank.getStalls()[0].scripts[0];
 assert.equal(script.attribution, 'exact-bundle');
 assert.equal(script.mappedFile, 'terminal.js');
 assert.equal(script.localLine, 2);
 assert.equal(script.sameWindow, false);
});

test('content-addressed companion runtime identity survives capture and export without exposing session slugs', () => {
  const env = loadJankEnv({ sourceMap: exactMap() });
  const urls = ['companion-vrm-', 'companion-rig-studio-', 'companion-stage-window-', 'companion-clip-v2-']
    .map(stem => '/s/' + stem + '1234567890abcdef12345678.mjs');
  urls.push('/s/private-session/fragment', '/s/companion-vrm-private.mjs');
  env.emitObserver([loaf(urls.map(sourceURL => ({ windowAttribution: 'self', sourceURL, sourceCharPosition: 327217, duration: 200 })))]);
  const scripts = env.WsJank.getStalls()[0].scripts;
  for (const url of urls.slice(0, 4)) {
    const script = scripts.find(s => s.sourceURL === url);
    assert.ok(script, url);
    assert.equal(script.rawCharOffset, 327217);
    assert.equal(script.mappedFile, '', 'runtime never borrows dashboard source ranges');
  }
  const output = env.WsJank.formatJSON();
  assert.ok(output.includes(urls[0]));
  assert.ok(!output.includes('private-session'));
  assert.ok(!output.includes('companion-vrm-private'));
});

test('modal hidden layout guards and relative-time contract', () => {
  const css = fs.readFileSync(path.join(ASSETS_DIR, 'dashboard-jank.css'), 'utf8');
  assert.match(css, /\.d-jank-empty\[hidden\], \.d-jank-body\[hidden\] \{ display: none; \}/);
  const env = loadJankEnv();
  env.WsJank.ingest({id:'relative',wallTs:Date.now(),durMs:500,source:'loaf',scripts:[]});
  env.WsJank.openModal();
  const age = env.body.querySelector('.d-jank-relative');
  assert.ok(age.textContent);
  assert.equal(age.getAttribute('data-f'), 'relago');
  assert.ok(Number(age.getAttribute('data-ms')) > 0);
});

test('slice metadata attributes minor LoAFs and survives bounded shell relay without payload fields', () => {
  const env = loadJankEnv({ withShell: true });
  const names = ['applySessionFragment', 'fragmentWrites', 'bootSession', 'boot-hooks', 'post-swap', 'wsLayoutFlush',
    'boardStubInstall', 'boardStubFill', 'boardStubSettle', 'boardStubDocked',
    'conv-history:merge', 'conv-history:mermaid', 'conv-history:math', 'terminal:reconcile', 'terminal:open-missing'];
  for (const op of names) {
    const tok = env.WsJank.begin('slice', op, true);
    env.advance(2);
    env.WsJank.end(tok, { count: 2, slice: 3, remaining: 4, generation: 7, reason: 'restore', site: op,
      cancelled: true, deferred: true, contextCount: 1, html: 'PRIVATE' });
  }
  const relay = [];
  env.WsJank.setMinorRelay(rec => relay.push(rec));
  env.emitObserver([{ entryType: 'long-animation-frame', startTime: 1000, duration: 150, scripts: [{ invoker: 'Response.json.then', duration: 120 }] }]);
  assert.equal(env.WsJank.count(), 0);
  const recent = env.WsJank.getMinorStats().recent;
  assert.equal(recent.length, 1);
  assert.deepEqual(Array.from(recent[0].crumbs, c => c.op), names);
  const hook = recent[0].crumbs.find(c => c.op === 'boot-hooks');
  for (const [k, v] of Object.entries({ count: 2, slice: 3, remaining: 4, generation: 7, cancelled: true, deferred: true, contextCount: 1, reason: 'restore', site: 'boot-hooks' })) assert.equal(hook[k], v, k);
  assert.equal(hook.html, undefined);
  assert.match(env.WsJank.formatJSON(), /terminal:open-missing/);
  assert.match(env.WsJank.formatMarkdown(), /boot-hooks.*reason=restore.*cancelled=true/);
  const shell = loadJankEnv({ withShell: true });
  const validated = shell.WsShell.message({ wsShell: 'jank-minor', ...relay[0] });
  assert.ok(validated);
  assert.equal(shell.WsJank.ingestMinor(validated), true);
  assert.equal(shell.WsJank.getMinorStats().recent[0].crumbs.find(c => c.op === 'boot-hooks').cancelled, true);
  for (let i = 0; i < 20; i++) shell.WsJank.ingestMinor({ durMs: 150, topInvoker: 'next', crumbs: [null, 1, hook] });
  const retained = shell.WsJank.getMinorStats().recent;
  assert.equal(retained.length, 16);
  assert.equal(retained[0].crumbs.length, 1);
  retained[0].crumbs[0].reason = 'changed';
  assert.equal(shell.WsJank.getMinorStats().recent[0].crumbs[0].reason, 'restore', 'exports own their metadata');
  shell.WsJank.clear();
  assert.equal(shell.WsJank.getMinorStats().recent.length, 0);
});

test('stage markers retain cancellation and mount reasons without creating stalls', () => {
  const env = loadJankEnv();
  env.WsJank.stage('scenery', { op: 'init-stage', reason: 'launcher', contextCount: 1, slice: 2, remaining: 0, cancelled: false, deferred: true }, 1000, 600);
  const crumb = env.WsJank.getCrumbs()[0];
  assert.equal(crumb.reason, 'launcher');
  assert.equal(crumb.contextCount, 1);
  assert.equal(crumb.cancelled, false);
  assert.equal(crumb.deferred, true);
  assert.equal(env.WsJank.count(), 0);
});

test('stopped instrumentation returns before clock or metadata reads and reuses one frozen span', () => {
  const env=loadJankEnv();env.WsJank.stop();
  const poison=new Proxy({}, {get(){throw Error('metadata touched while stopped');}});
  env.ctx.performance.now=()=>{throw Error('clock touched while stopped');};
  env.ctx.Date.now=()=>{throw Error('wall clock touched while stopped');};
  const shared=env.WsJank.span('input',poison);
  assert.ok(Object.isFrozen(shared));
  for(let i=0;i<100;i++){
    assert.equal(env.WsJank.begin('input',poison),null);
    assert.equal(env.WsJank.span('input',poison),shared);
    env.WsJank.crumb('input',poison);env.WsJank.stage('input',poison,0,1);
    env.WsJank.end(null,poison);shared.end(poison);
  }
  assert.equal(env.WsJank.getCrumbs().length,0);
  for(const name of ['begin','span','crumb','stage'])
    assert.match(jankSource,new RegExp('function '+name+'\\([^]*?\\) \\{\\s*if \\(!started\\) return'));
});
test('observer-free harnesses start explicitly before collecting instrumentation',()=>{
  const env=loadJankEnv({noObserver:true});
  assert.equal(env.WsJank.begin('input','inactive'),null);
  env.WsJank.start();
  const tok=env.WsJank.begin('input','active',true);env.WsJank.end(tok);
  assert.equal(env.WsJank.getCrumbs()[0].op,'active');
});
test('element targets export only scrubbed structural fields with zero content or geometry reads',()=>{
  const env=loadJankEnv();
  const target={tagName:'DIV',id:'ctext',className:'wsc-editor '+ 'x'.repeat(140)};
  for(const key of ['textContent','value','innerText','innerHTML','outerHTML','getBoundingClientRect','offsetWidth'])
    Object.defineProperty(target,key,{get(){throw Error('private or geometry property '+key);}});
  const tok=env.WsJank.begin('input',{op:'div:oninput',target},true);env.advance(2);env.WsJank.end(tok);
  const crumb=env.WsJank.getCrumbs()[0];
  assert.deepEqual(Object.keys(crumb.target).sort(),['class','id','tag']);
  assert.equal(crumb.target.tag,'DIV');assert.equal(crumb.target.id,'ctext');assert.equal(crumb.target.class.length,96);
  env.emitObserver([{entryType:'long-animation-frame',startTime:1000,duration:150,scripts:[]}]);
  const recent=env.WsJank.getMinorStats().recent[0];
  assert.equal(recent.crumbs[0].target.id,'ctext');
  assert.match(env.WsJank.formatJSON(),/"target"/);
  assert.match(env.WsJank.formatMarkdown(),/ctext/);
});
test('only structured DOM invokers retain crumb-free minor frames and relay as additive v1 metadata',()=>{
  const env=loadJankEnv({withShell:true}),relay=[];
  env.WsJank.setMinorRelay(r=>relay.push(r));
  for(const invoker of ['Response.json.then','ResizeObserver.callback','private text','DIV#ctext.oninput','DIV.wsc-editor.oninput'])
    env.emitObserver([{entryType:'long-animation-frame',startTime:2000,duration:150,scripts:[{invoker,duration:120}]}]);
  let recent=env.WsJank.getMinorStats().recent;
  assert.equal(recent.length,2);assert.equal(recent[0].crumbs.length,0);
  assert.equal(recent[0].target.id,'ctext');assert.equal(recent[1].target.class,'wsc-editor');
  const receiver=loadJankEnv({withShell:true});
  assert.ok(receiver.WsShell.message({wsShell:'jank-minor',...relay[3]}));
  receiver.WsJank.ingestMinor(relay[3]);receiver.WsJank.ingestMinor({durMs:150,topInvoker:'legacy'});
  assert.equal(receiver.WsJank.getMinorStats().recent.length,1);
  for(let i=0;i<20;i++)receiver.WsJank.ingestMinor(relay[4]);
  recent=receiver.WsJank.getMinorStats().recent;
  assert.equal(recent.length,16);recent[0].target.class='mutated';
  assert.equal(receiver.WsJank.getMinorStats().recent[0].target.class,'wsc-editor');
  assert.equal(JSON.parse(receiver.WsJank.formatJSON()).schema,'wsdashboard.jank.v1');
});

// ---- Latency Log: Server tab (GET/DELETE /api/self/latency-log on demand) ----

function fakeFetch(handler) {
  const calls = [];
  const fn = (url, init) => {
    const call = { url, init: init || {}, method: (init && init.method) || 'GET' };
    calls.push(call);
    return Promise.resolve(handler(call, calls.length - 1));
  };
  fn.calls = calls;
  return fn;
}

function httpResponse(status, body) {
  return { status, ok: status >= 200 && status < 300, statusText: status === 200 ? 'OK' : 'Failure ' + status,
    json: () => (body === undefined ? Promise.reject(new SyntaxError('bad json')) : Promise.resolve(body)) };
}

function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

async function flush() {
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
}

const SERVER_ENTRY = { route: '/s/{session}/fragment', method: 'GET', status: 200, duration_ms: 512,
  completed_at: '2026-12-14T07:00:00.123Z', completed_at_ms: 1765695600123, session_label: 'lead-a', query: 'secret=1',
  queue_wait_ms: 1.239, attempts: 2, segments_visited: 3, archives_opened: 1, bytes_inflated: 4096,
  phases: { handler: 4.567, 'db-read': 2 } };

const OLDER_SERVER_ENTRY = { route: '/api/insights/jobs/{id}', method: 'post', status: 503, duration_ms: 1400,
  completed_at_ms: 1765695500000 };

function snapshot(entries) {
  return { threshold_ms: 400, capacity: 10, entries };
}

function modalParts(env) {
  const scrim = env.body.querySelector('.d-jank-scrim');
  const dialog = scrim.querySelector('.d-jank-modal');
  const btns = scrim.querySelectorAll('.d-jank-btn');
  const tabs = scrim.querySelectorAll('.d-jank-tab');
  return { scrim, dialog, copyMd: btns[0], copyJson: btns[1], clear: btns[2], close: btns[3],
    refresh: scrim.querySelector('.d-jank-refresh'), uiTab: tabs[0], serverTab: tabs[1],
    uiPanel: scrim.querySelector('.d-jank-panel-ui'), serverPanel: scrim.querySelector('.d-jank-panel-server'),
    tablist: scrim.querySelector('.d-jank-tabs') };
}

test('formatJSON stays synchronous before open: schema v1 with serverLatency not_fetched and zero fetch', () => {
  const fetch = fakeFetch(() => httpResponse(200, snapshot([SERVER_ENTRY])));
  const env = loadJankEnv({ fetch });
  env.WsJank.ingest({ id: 'pre', source: 'loaf', durMs: 500, scripts: [] });
  const parsed = JSON.parse(env.WsJank.formatJSON());
  assert.equal(parsed.schema, 'wsdashboard.jank.v1');
  assert.equal(parsed.stalls.length, 1);
  assert.deepEqual(parsed.serverLatency, { status: 'not_fetched', thresholdMs: 400, capacity: 10, entries: [] });
  const md = env.WsJank.formatMarkdown();
  assert.match(md, /## Dashboard UI Stall Report[\s\S]*## Server HTTP Latency[\s\S]*`not_fetched`/);
  vm.runInNewContext(readAssetSource('wsdashboard', 'dashboard-frontend-dump-collect.js'), env.ctx);
  const dump = JSON.parse(env.ctx.WsDumpCollect.toJson(JSON.parse(env.WsJank.formatJSON())));
  assert.equal(dump.serverLatency.status, 'not_fetched');
  assert.equal(fetch.calls.length, 0, 'exports never fetch');
});

test('opening fetches the snapshot once; ok state reaches JSON, Markdown and the Server tab', async () => {
  const fetch = fakeFetch(() => httpResponse(200, snapshot([SERVER_ENTRY, OLDER_SERVER_ENTRY])));
  const env = loadJankEnv({ fetch });
  env.WsJank.openModal({ triggerEl: env.triggerBtn });
  assert.equal(fetch.calls.length, 1);
  const call = fetch.calls[0];
  assert.equal(call.url, '/api/self/latency-log');
  assert.equal(call.method, 'GET');
  assert.equal(call.init.credentials, 'same-origin');
  assert.equal(call.init.cache, 'no-store');
  await flush();

  const json = JSON.parse(env.WsJank.formatJSON());
  assert.equal(json.schema, 'wsdashboard.jank.v1');
  assert.equal(json.serverLatency.status, 'ok');
  assert.equal(json.serverLatency.thresholdMs, 400);
  assert.equal(json.serverLatency.capacity, 10);
  assert.match(json.serverLatency.fetchedAt, /^\d{4}-\d\d-\d\dT/);
  assert.deepEqual(json.serverLatency.entries[0], { route: '/s/{session}/fragment', method: 'GET', status: 200, durationMs: 512,
    completedAt: '2026-12-14T07:00:00.123Z', completedAtMs: 1765695600123, sessionLabel: 'lead-a', queueWaitMs: 1.24,
    attempts: 2, segmentsVisited: 3, archivesOpened: 1, bytesInflated: 4096,
    phases: { handler: 4.57, 'db-read': 2 } });
  assert.equal(json.serverLatency.entries[1].method, 'POST');
  assert.equal(json.serverLatency.entries[1].sessionLabel, undefined);
  assert.deepEqual(Object.keys(json.serverLatency.entries[1]), ['route', 'method', 'status', 'durationMs', 'completedAt', 'completedAtMs']);
  assert.ok(!JSON.stringify(json).includes('secret=1'), 'unknown server fields are dropped');

  const md = env.WsJank.formatMarkdown();
  assert.match(md, /## Server HTTP Latency/);
  assert.match(md, /1\. \*\*512ms\*\* `GET \/s\/\{session\}\/fragment` -> 200 @ 2026-12-14T07:00:00\.123Z · session `lead-a`/);
  assert.match(md, /1\. \*\*512ms\*\* `GET \/s\/\{session\}\/fragment` -> 200 @ 2026-12-14T07:00:00\.123Z · session `lead-a` · queueWaitMs=1\.24ms · attempts=2 · segmentsVisited=3 · archivesOpened=1 · bytesInflated=4096 · handler=4\.57ms · db-read=2ms/);
  assert.match(md, /^2\. \*\*1400ms\*\* `POST \/api\/insights\/jobs\/\{id\}` -> 503 @ \d\d:\d\d:\d\d\.\d{3}$/m);

  const m = modalParts(env);
  assert.equal(m.uiPanel.hidden, false);
  assert.equal(m.serverPanel.hidden, true);
  m.serverTab.dispatch('click');
  assert.equal(m.serverTab.getAttribute('aria-selected'), 'true');
  assert.equal(m.uiTab.getAttribute('aria-selected'), 'false');
  assert.equal(m.serverPanel.hidden, false);
  assert.equal(m.uiPanel.hidden, true);
  const rows = m.serverPanel.querySelectorAll('.d-jank-srv-row');
  assert.equal(rows.length, 2);
  assert.match(rows[0].textContent, /512ms.*GET.*\/s\/\{session\}\/fragment.*200.*lead-a/);
  assert.doesNotMatch(rows[0].textContent, /queueWaitMs|handler=4\.57ms/);
  assert.ok(rows[1].querySelector('.d-jank-sev-crit'));
  assert.equal(fetch.calls.length, 1, 'switching tabs never fetches');
  m.refresh.dispatch('click');
  assert.equal(fetch.calls.length, 2);
  assert.equal(fetch.calls[1].method, 'GET');
});

test('sanitizes invalid server counters and bounded phase names in both exports', async () => {
  const phases = {};
  for (let i = 0; i < 34; i++) phases['phase' + String(i).padStart(2, '0')] = i + 0.125;
  phases['this-phase-name-is-way-too-long-for-the-export'] = 1;
  phases['not valid'] = 2;
  Object.defineProperty(phases, '__proto__', { value: 3, enumerable: true });
  Object.defineProperty(phases, 'constructor', { value: 4, enumerable: true });
  phases.invalidNaN = NaN;
  phases.invalidInfinity = Infinity;
  phases.invalidNegative = -1;
  phases.invalidString = '5';
  const invalid = { route: '/s/{session}/fragment', method: 'GET', status: 200, duration_ms: 512,
    completed_at_ms: 1765695600123, queue_wait_ms: NaN, attempts: Infinity, segments_visited: -1,
    archives_opened: '1', bytes_inflated: true, phases };
  const fetch = fakeFetch(() => httpResponse(200, snapshot([invalid])));
  const env = loadJankEnv({ fetch });
  env.WsJank.openModal({ triggerEl: env.triggerBtn });
  await flush();

  const json = JSON.parse(env.WsJank.formatJSON());
  const entry = json.serverLatency.entries[0];
  assert.deepEqual(Object.keys(entry), ['route', 'method', 'status', 'durationMs', 'completedAt', 'completedAtMs', 'phases']);
  assert.equal(Object.keys(entry.phases).length, 32);
  assert.equal(entry.phases.phase00, 0.13);
  assert.equal(entry.phases.phase31, 31.13);
  assert.equal(entry.phases['this-phase-name-is-way-too-long-for-the-export'], undefined);
  assert.equal(entry.phases['not valid'], undefined);
  assert.equal(Object.prototype.hasOwnProperty.call(entry.phases, '__proto__'), false);
  assert.equal(Object.prototype.hasOwnProperty.call(entry.phases, 'constructor'), false);

  const md = env.WsJank.formatMarkdown();
  assert.match(md, /phase00=0\.13ms/);
  assert.doesNotMatch(md, /not valid|this-phase-name-is-way-too-long|invalidNaN|invalidInfinity|invalidNegative|invalidString/);
});

test('a 404 from an older daemon degrades to unsupported without breaking the UI tab', async () => {
  const fetch = fakeFetch(() => httpResponse(404));
  const env = loadJankEnv({ fetch });
  env.WsJank.ingest({ id: 'ui-1', source: 'loaf', durMs: 700, scripts: [] });
  env.WsJank.openModal({});
  await flush();
  const json = JSON.parse(env.WsJank.formatJSON());
  assert.deepEqual(json.serverLatency, { status: 'unsupported', httpStatus: 404, entries: [] });
  assert.equal(json.stalls.length, 1);
  assert.match(env.WsJank.formatMarkdown(), /`unsupported` \(HTTP 404\)[\s\S]*does not support server latency logging/);
  const m = modalParts(env);
  assert.equal(m.scrim.querySelectorAll('.d-jank-item').length, 1);
  m.serverTab.dispatch('click');
  assert.match(m.serverPanel.textContent, /js\.jank\.server\.unsupported\.title|not available/);
  assert.equal(m.serverPanel.querySelectorAll('.d-jank-srv-row').length, 0);
  assert.equal(m.clear.disabled, true, 'nothing to clear on an unsupported daemon');
});

test('a 500 and a rejected DELETE land in the error state with status and message', async () => {
  const fetch = fakeFetch((call) => call.method === 'DELETE' ? httpResponse(403) : fetch.calls.length === 1 ? httpResponse(500) : httpResponse(200, snapshot([SERVER_ENTRY])));
  const env = loadJankEnv({ fetch });
  env.WsJank.openModal({});
  await flush();
  let json = JSON.parse(env.WsJank.formatJSON());
  assert.deepEqual(json.serverLatency, { status: 'error', httpStatus: 500, message: 'Failure 500', entries: [] });
  assert.match(env.WsJank.formatMarkdown(), /`error` \(HTTP 500\)[\s\S]*\*\*Message\*\*: Failure 500/);
  const m = modalParts(env);
  m.serverTab.dispatch('click');
  assert.match(m.serverPanel.textContent, /HTTP 500/);
  m.refresh.dispatch('click');
  await flush();
  assert.equal(JSON.parse(env.WsJank.formatJSON()).serverLatency.status, 'ok');
  m.clear.dispatch('click');
  await flush();
  assert.deepEqual(fetch.calls.map(c => c.method), ['GET', 'GET', 'DELETE']);
  json = JSON.parse(env.WsJank.formatJSON());
  assert.equal(json.serverLatency.status, 'error');
  assert.equal(json.serverLatency.httpStatus, 403);
});

test('Clear on the UI tab clears only local stalls and never sends DELETE', async () => {
  const fetch = fakeFetch(() => httpResponse(200, snapshot([SERVER_ENTRY])));
  const env = loadJankEnv({ fetch });
  env.WsJank.ingest({ id: 'ui-1', source: 'loaf', durMs: 700, scripts: [] });
  env.WsJank.openModal({});
  await flush();
  const m = modalParts(env);
  assert.equal(m.clear.disabled, false);
  m.clear.dispatch('click');
  await flush();
  assert.equal(env.WsJank.count(), 0);
  assert.deepEqual(fetch.calls.map(c => c.method), ['GET']);
  assert.equal(JSON.parse(env.WsJank.formatJSON()).serverLatency.entries.length, 1, 'server snapshot untouched');
});

test('Clear on the Server tab sends DELETE, refetches, and leaves local stalls intact', async () => {
  let cleared = false;
  const fetch = fakeFetch((call) => {
    if (call.method === 'DELETE') { cleared = true; return httpResponse(200, { ok: true, removed: 1 }); }
    return httpResponse(200, snapshot(cleared ? [] : [SERVER_ENTRY]));
  });
  const env = loadJankEnv({ fetch });
  env.WsJank.ingest({ id: 'ui-1', source: 'loaf', durMs: 700, scripts: [] });
  env.WsJank.openModal({});
  await flush();
  const m = modalParts(env);
  m.serverTab.dispatch('click');
  assert.equal(m.clear.disabled, false);
  m.clear.dispatch('click');
  await flush();
  assert.deepEqual(fetch.calls.map(c => c.method), ['GET', 'DELETE', 'GET']);
  assert.equal(fetch.calls[1].url, '/api/self/latency-log');
  const json = JSON.parse(env.WsJank.formatJSON());
  assert.equal(json.serverLatency.status, 'ok');
  assert.equal(json.serverLatency.entries.length, 0);
  assert.equal(env.WsJank.count(), 1, 'UI ring untouched');
  assert.match(env.WsJank.formatMarkdown(), /_No server requests >= 400ms recorded\._/);
  assert.equal(m.clear.disabled, true);
});

test('no fetch while closed; close aborts and late or superseded responses are ignored', async () => {
  const pending = [];
  const aborted = [];
  class FakeAbortController {
    constructor() { this.signal = { id: pending.length }; }
    abort() { aborted.push(this.signal.id); }
  }
  const fetch = fakeFetch(() => { const d = deferred(); pending.push(d); return d.promise; });
  const env = loadJankEnv({ fetch, AbortController: FakeAbortController });
  env.emitObserver([{ entryType: 'long-animation-frame', startTime: 5000, duration: 615, scripts: [] }]);
  assert.equal(fetch.calls.length, 0, 'recording stalls never fetches');

  env.WsJank.openModal({});
  assert.equal(fetch.calls.length, 1);
  env.WsJank.closeModal();
  assert.deepEqual(aborted, [0]);
  pending[0].resolve(httpResponse(200, snapshot([SERVER_ENTRY])));
  await flush();
  assert.equal(JSON.parse(env.WsJank.formatJSON()).serverLatency.status, 'not_fetched', 'late response after close is ignored');
  env.emitObserver([{ entryType: 'long-animation-frame', startTime: 9000, duration: 700, scripts: [] }]);
  await flush();
  assert.equal(fetch.calls.length, 1, 'nothing polls while closed');

  env.WsJank.openModal({});
  const m = modalParts(env);
  m.refresh.dispatch('click');
  assert.equal(fetch.calls.length, 3);
  pending[2].resolve(httpResponse(200, snapshot([])));
  await flush();
  pending[1].resolve(httpResponse(200, snapshot([SERVER_ENTRY])));
  await flush();
  const json = JSON.parse(env.WsJank.formatJSON());
  assert.equal(json.serverLatency.status, 'ok');
  assert.equal(json.serverLatency.entries.length, 0, 'superseded response never overwrites the newer snapshot');
});

test('scrim and dialog hidden stay synchronized and tabs expose tablist semantics with arrow keys', () => {
  const env = loadJankEnv();
  env.WsJank.openModal({ triggerEl: env.triggerBtn });
  const m = modalParts(env);
  assert.equal(m.scrim.hidden, false);
  assert.equal(m.dialog.hidden, false);
  assert.equal(m.tablist.getAttribute('role'), 'tablist');
  for (const [tab, panel] of [[m.uiTab, m.uiPanel], [m.serverTab, m.serverPanel]]) {
    assert.equal(tab.getAttribute('role'), 'tab');
    assert.equal(panel.getAttribute('role'), 'tabpanel');
    assert.equal(tab.getAttribute('aria-controls'), panel.id);
    assert.equal(panel.getAttribute('aria-labelledby'), tab.id);
  }
  assert.equal(m.uiTab.tabIndex, 0);
  assert.equal(m.serverTab.tabIndex, -1);
  m.tablist.dispatch('keydown', { key: 'ArrowRight' });
  assert.equal(m.serverTab.getAttribute('aria-selected'), 'true');
  assert.equal(m.serverTab.focused, true);
  assert.equal(m.serverTab.tabIndex, 0);
  m.tablist.dispatch('keydown', { key: 'Home' });
  assert.equal(m.uiTab.getAttribute('aria-selected'), 'true');

  m.dialog.dispatch('keydown', { key: 'Escape' });
  assert.equal(m.scrim.hidden, true);
  assert.equal(m.dialog.hidden, true);
  env.WsJank.openModal({});
  assert.equal(m.scrim.hidden, false);
  assert.equal(m.dialog.hidden, false);
  m.close.dispatch('click');
  assert.equal(m.scrim.hidden, true);
  assert.equal(m.dialog.hidden, true);
});

// A one-file map whose line index comes only from the supplied compact fields.
function codedMap(fields, endChar = 200000) {
  const map = exactMap();
  delete map.inlineFiles;
  map.files = [{ file: 'precise.js', startChar: 0, endChar, startLine: 1, endLine: 3, ...fields }];
  return map;
}

test('mixed-radix lineCodes decode exact line starts at digit boundaries', () => {
  const env = loadJankEnv();
  const cases = [[0, 'A'], [1, 'B'], [25, 'Z'], [26, '1A'], [91, '3N'], [935, 'zZ'], [936, '10A'], [100000, '2yuE']];
  for (const [delta, code] of cases) {
    const map = codedMap({ lineCodes: code });
    const at = charPos => env.WsJank.mapLocation({ url: '/s/' + map.scriptFile, charPos }, map);
    assert.equal(at(delta).localLine, 2, code);
    assert.equal(at(delta).attribution, 'exact-bundle', code);
    if (delta > 0) assert.equal(at(delta - 1).localLine, 1, code);
  }
  const single = codedMap({ lineCodes: '' });
  const script = env.WsJank.mapLocation({ url: '/s/' + single.scriptFile, charPos: 91 }, single);
  assert.equal(script.localLine, 1);
  assert.equal(script.attribution, 'exact-bundle');
});

test('malformed lineCodes degrade to approx-fallback instead of a wrong exact line', () => {
  const env = loadJankEnv();
  for (const code of ['0', '3', '3N,G', '3N0']) {
    const map = codedMap({ lineCodes: code }, 101);
    const script = env.WsJank.mapLocation({ url: '/s/' + map.scriptFile, charPos: 91 }, map);
    assert.equal(script.attribution, 'approx-fallback', code);
    assert.equal(script.localLine, null, code);
    assert.ok(script.loc.startsWith('precise.js:~'), code);
  }
});

function assertApproxFallback(script) {
  assert.equal(script.attribution, 'approx-fallback');
  assert.equal(script.localLine, null);
  assert.equal(typeof script.approxLine, 'number');
  assert.ok(script.approxLine >= 1);
  assert.match(script.loc, /^precise\.js:~\d+\+91$/);
}

function captureAt91(env, map) {
  env.emitObserver([loaf([{ windowAttribution: 'self', sourceURL: '/s/' + map.scriptFile, sourceCharPosition: 91, duration: 450 }])]);
  return env.WsJank.getStalls()[0].scripts[0];
}

test('mixed version: the current reader falls back on a v0.56.2 lineDeltas-only map', () => {
  const map = codedMap({ lineDeltas: '2j,6' }, 101);
  const env = loadJankEnv({ sourceMap: map });
  assertApproxFallback(env.WsJank.mapLocation({ url: '/s/' + map.scriptFile, charPos: 91 }));
  assertApproxFallback(captureAt91(env, map));
  assertApproxFallback(JSON.parse(env.WsJank.formatJSON()).stalls[0].scripts[0]);
});

// Frozen verbatim from v0.56.2 dashboard-jank-core.js; do not update.
const V0562_LINE_INDEX = `function lineIndex(entry) {
    if (entry._lineStarts) return entry._lineStarts;
    if (Array.isArray(entry.lineStarts)) return entry.lineStarts; // older metadata
    if (typeof entry.lineDeltas !== "string") return null;
    var index = [0], pos = 0;
    if (entry.lineDeltas) entry.lineDeltas.split(",").forEach(function (delta) { pos += parseInt(delta, 36); index.push(pos); });
    Object.defineProperty(entry, "_lineStarts", { value: index });
    return index;
  }`;

test('mixed version: the frozen v0.56.2 reader falls back on a lineCodes-only map', () => {
  const v0562LineIndex = vm.runInNewContext('(' + V0562_LINE_INDEX + ')');
  assert.equal(v0562LineIndex(codedMap({ lineCodes: '3NG' }, 101).files[0]), null);

  const pattern = /function lineIndex\(entry\) \{[\s\S]*?\n  \}/;
  assert.match(jankSource, pattern);
  const oldSource = jankSource.replace(pattern, () => V0562_LINE_INDEX);
  assert.notEqual(oldSource, jankSource);
  const loadOld = map => {
    const env = loadJankEnv({ sourceMap: map });
    vm.runInNewContext(oldSource, env.ctx, { filename: 'dashboard-jank-v0562.js' });
    env.WsJank = env.ctx.WsJank;
    return env;
  };

  const map = codedMap({ lineCodes: '3NG' }, 101);
  const env = loadOld(map);
  assertApproxFallback(env.WsJank.mapLocation({ url: '/s/' + map.scriptFile, charPos: 91 }));
  assertApproxFallback(captureAt91(env, map));
  assertApproxFallback(JSON.parse(env.WsJank.formatJSON()).stalls[0].scripts[0]);

  // The same harness still decodes its own format, so the fallback is not a harness defect.
  const oldMap = codedMap({ lineDeltas: '2j,6' }, 101);
  assert.equal(loadOld(oldMap).WsJank.mapLocation({ url: '/s/' + oldMap.scriptFile, charPos: 91 }).localLine, 2);
});
