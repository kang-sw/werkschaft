// Unit tests for the Frontend dump modules: ZIP payload, redaction, per-frame SecurityError
// isolation, ring cap and snapshot structure. The modules run in vm contexts with fake windows.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');
const zlib = require('node:zlib');
const { readAssetSource } = require('./asset-source.cjs');
const { shortTimeoutMs } = require('../../wstestutil/js/testwait.cjs');

const assets = path.join(__dirname, '..', 'assets');
const read = (n) => fs.readFileSync(path.join(assets, n), 'utf8');

function load(file, globals, tail) {
  const ctx = vm.createContext(Object.assign({ TextEncoder, TextDecoder, setTimeout, clearTimeout, CompressionStream, Response, console }, globals));
  if (file === 'dashboard-frontend-dump.js') vm.runInContext(read('dashboard-frontend-dump-core.js'), ctx, { filename: 'dashboard-frontend-dump-core.js' });
  vm.runInContext(readAssetSource('wsdashboard', file) + (tail || ''), ctx, { filename: file });
  return ctx;
}

// parseZip reads the central directory like an unzip tool and inflates each entry.
function parseZip(buf) {
  const eocd = buf.length - 22;
  assert.equal(buf.readUInt32LE(eocd), 0x06054b50, 'EOCD signature');
  const n = buf.readUInt16LE(eocd + 10), cdSize = buf.readUInt32LE(eocd + 12), cdOff = buf.readUInt32LE(eocd + 16);
  assert.equal(cdOff + cdSize, eocd, 'central directory ends at EOCD');
  const out = {};
  let p = cdOff;
  for (let i = 0; i < n; i++) {
    assert.equal(buf.readUInt32LE(p), 0x02014b50, 'central header signature');
    const flags = buf.readUInt16LE(p + 8), method = buf.readUInt16LE(p + 10), crc = buf.readUInt32LE(p + 16);
    const csize = buf.readUInt32LE(p + 20), usize = buf.readUInt32LE(p + 24), nlen = buf.readUInt16LE(p + 28);
    const lho = buf.readUInt32LE(p + 42), name = buf.slice(p + 46, p + 46 + nlen).toString('utf8');
    assert.equal(flags & 0x0800, 0x0800, 'UTF-8 name flag');
    assert.equal(buf.readUInt32LE(lho), 0x04034b50, 'local header signature');
    const lnlen = buf.readUInt16LE(lho + 26), lelen = buf.readUInt16LE(lho + 28), start = lho + 30 + lnlen + lelen;
    const body = buf.slice(start, start + csize);
    const data = method === 8 ? zlib.inflateRawSync(body) : body;
    assert.equal(data.length, usize, name + ' size');
    assert.equal(zlib.crc32 ? zlib.crc32(data) : crc, crc, name + ' crc');
    out[name] = { data, method };
    p += 46 + nlen;
  }
  return out;
}

test('zip: deflate and store round-trip with UTF-8 names and CRC', async () => {
  const ctx = load('dashboard-frontend-dump-zip.js', {}, ';this.Z = WsDumpZip;');
  const big = 'hello 한글 '.repeat(500);
  const files = [{ name: 'dom/frame-0-ab.html', data: big }, { name: '한글.json', data: '{"a":1}' }, { name: 'bin.dat', data: new Uint8Array([0, 1, 2, 255]) }];
  const zipped = Buffer.from(await ctx.Z.build(files, { date: new Date(2026, 10, 29, 10, 34, 56) }));
  const parsed = parseZip(zipped);
  assert.deepEqual(Object.keys(parsed), ['dom/frame-0-ab.html', '한글.json', 'bin.dat']);
  assert.equal(parsed['dom/frame-0-ab.html'].method, 8, 'large text is deflated');
  assert.equal(parsed['한글.json'].method, 0, 'tiny entries are stored');
  assert.equal(parsed['dom/frame-0-ab.html'].data.toString('utf8'), big);
  assert.deepEqual([...parsed['bin.dat'].data], [0, 1, 2, 255]);
  const stored = parseZip(Buffer.from(await ctx.Z.build(files, { store: true })));
  assert.ok(Object.values(stored).every((e) => e.method === 0));
  assert.equal(ctx.Z.crc32(new TextEncoder().encode('123456789')), 0xCBF43926);
});

const collectCtx = () => load('dashboard-frontend-dump-collect.js', {}, ';this.C = WsDumpCollect;');

test('redaction: urls, bearer, jwt, hex, attributes and storage values', () => {
  const C = collectCtx().C;
  const url = C.scrub('/auth/exchange?token=abc123&x=1&code=zz#key=k1 and /s/r?auth=Q&api_key=Z&mytoken=9');
  for (const leaked of ['abc123', 'zz', 'k1', '=Q', '=Z', '=9']) assert.ok(!url.includes(leaked), leaked + ' leaked: ' + url);
  assert.ok(url.includes('x=1'), 'benign params survive');
  assert.ok(!C.scrub('Authorization: Bearer abcDEF123.456_-').includes('abcDEF'));
  assert.equal(C.scrub('eyJhbGciOiJI.eyJzdWIiOiIx.sig'), '[jwt]');
  assert.equal(C.scrub('id ' + 'a'.repeat(40)), 'id [hex]');
  const html = C.scrubHtml('<div data-token="SECRET1" data-auth-link=\'SECRET2\' class="k"><img src="data:image/png;base64,' + 'A'.repeat(500) + '"><a href="/x?token=SECRET3">x</a></div>');
  for (const leaked of ['SECRET1', 'SECRET2', 'SECRET3', 'AAAAAAAAAA']) assert.ok(!html.includes(leaked), leaked + ' leaked: ' + html);
  assert.ok(html.includes('class="k"') && html.includes('[omitted'));
  assert.match(C.redactValue('ws.auth.token', 'plain-secret'), /^\[redacted len=12\]$/);
  assert.match(C.redactValue('cookie-jar', 'x'), /redacted/);
  const nested = C.redactValue('prefs', JSON.stringify({ theme: 'dark', api_key: 'KEYVAL', deep: { password: 'PW', ok: 1 } }));
  assert.ok(!nested.includes('KEYVAL') && !nested.includes('PW') && nested.includes('dark'));
  assert.equal(C.redactValue('theme', 'dark'), 'dark');
});

test('redaction: extended names, text-position params, key:value forms', () => {
  const C = collectCtx().C;
  const urls = C.scrub('/a?session_key=SK1&api-key=AK2&access_key=AC3&state=ST4&code_challenge=CC5&device_code=DC6&user_code=UC7&verifier=VF8&otp=OT9&private=PR0&page=2');
  for (const leaked of ['SK1', 'AK2', 'AC3', 'ST4', 'CC5', 'DC6', 'UC7', 'VF8', 'OT9', 'PR0']) assert.ok(!urls.includes(leaked), leaked + ' leaked: ' + urls);
  assert.ok(urls.includes('page=2'), 'benign params survive');
  // Parameters in free text: start of string and after whitespace.
  for (const [text, secret] of [['password=PW1 next', 'PW1'], ['session_key=SK2', 'SK2'], ['boom token=TK3 x', 'TK3'], ['login state=ST5', 'ST5'], ['retry device_code=DC9\nverifier=VF9', 'DC9'], ['x\nverifier=VF9', 'VF9']]) {
    assert.ok(!C.scrub(text).includes(secret), secret + ' leaked from ' + JSON.stringify(text));
  }
  // key: value and key=value, bare or quoted, as produced by brief()/console serialization.
  for (const [text, secret] of [['token: TK4', 'TK4'], ['{token: TK5}', 'TK5'], ['{"api_key": "AK6", "ok": 1}', 'AK6'], ["password = 'PW7'", 'PW7'], ['secret:SC8,', 'SC8'], ['session-key: SK9', 'SK9'], ['Authorization: Basic QWxhZGRpbg==', 'QWxhZGRpbg'], ['access_token="AT1"', 'AT1']]) {
    assert.ok(!C.scrub(text).includes(secret), secret + ' leaked from ' + JSON.stringify(text));
  }
  assert.equal(C.scrub('{"api_key": "AK6", "ok": 1}'), '{"api_key": "[redacted]", "ok": 1}', 'quotes and structure are kept');
  assert.equal(C.scrub('estate=1 footprint=2 statement: ok'), 'estate=1 footprint=2 statement: ok', 'short names match whole names only');
  assert.equal(C.scrub(C.scrub('token=T1 password: P2')), C.scrub('token=T1 password: P2'), 'scrubbing is idempotent');
  // The same names redact storage keys and attribute names.
  assert.match(C.redactValue('oauth-state', 'S'), /redacted/);
  assert.match(C.redactValue('device_code', 'S'), /redacted/);
  assert.equal(C.redactValue('estate', 'plain'), 'plain');
});

test('redaction: sensitive input values are stripped from dumped DOM', () => {
  const C = collectCtx().C;
  const html = C.scrubHtml([
    '<input type="password" value="PWA">',
    '<input value="PWB" class="x" type=password>',
    "<input id='f' VALUE='PWC' type = 'Password' />",
    '<input name="api_key" value="KEYD" type="text">',
    '<input value="TOKE" id="csrf-token">',
    '<input name="city" value="Seoul" type="text">',
    '<input type="text" name="q" value="a > b">',
  ].join('\n'));
  for (const leaked of ['PWA', 'PWB', 'PWC', 'KEYD', 'TOKE']) assert.ok(!html.includes(leaked), leaked + ' leaked: ' + html);
  assert.ok(html.includes('value="Seoul"') && html.includes('value="a > b"'), 'benign inputs keep their value: ' + html);
  assert.ok(html.includes('type="password"') && html.includes('name="api_key"'), 'other attributes survive');
});

test('scrubHtml: inline script/style bodies become a compact placeholder, attributes stay', () => {
  const C = collectCtx().C;
  const js = 'var secretish = 1;'.repeat(100000);
  const css = '.a{color:red}'.repeat(50000);
  const html = C.scrubHtml('<head><script id="boot" data-k="v">' + js + '</script><style media="all">' + css + '</style><script src="/x.js"></script><script type="application/json">{"a":"b"}</script></head><body>kept</body>');
  assert.ok(html.length < 400, 'bloat removed: ' + html.length + ' bytes');
  assert.ok(html.includes('<script id="boot" data-k="v">/* [inline ' + js.length + ' chars] */</script>'), html);
  assert.ok(html.includes('<style media="all">/* [inline ' + css.length + ' chars] */</style>'), html);
  assert.ok(html.includes('<script src="/x.js"></script>'), 'empty script is untouched');
  assert.ok(html.includes('<script type="application/json">/* [inline 9 chars] */</script>'), 'json script body is stripped too');
  assert.ok(html.includes('<body>kept</body>'), 'page markup after the stripped blocks survives');
});

test('storage: values redacted, cookie values never dumped', () => {
  const C = collectCtx().C;
  const mk = (o) => ({ get length() { return Object.keys(o).length; }, key: (i) => Object.keys(o)[i], getItem: (k) => o[k] });
  const win = { localStorage: mk({ 'ws-theme': 'dark', 'auth-token': 'LOCALSECRET', 'session-link': 'https://h/?token=LINKSECRET' }), get sessionStorage() { throw new Error('denied'); }, document: { cookie: 'sid=COOKIEVAL; other=2' } };
  const json = C.toJson(C.storageOf(win));
  for (const leaked of ['LOCALSECRET', 'LINKSECRET', 'COOKIEVAL']) assert.ok(!json.includes(leaked), leaked + ' leaked');
  const s = JSON.parse(json);
  assert.equal(s.localStorage.items['ws-theme'].value, 'dark');
  assert.deepEqual(s.cookies.names, ['sid', 'other']);
  assert.match(s.sessionStorage.error, /denied/, 'one failing storage does not hide the other sections');
});

function el(tag, extra) {
  return Object.assign({ tagName: tag.toUpperCase(), id: '', className: '', attributes: [], childElementCount: 0, getBoundingClientRect: () => ({ x: 1, y: 2, width: 30, height: 40 }) }, extra);
}
function fakeWindow(opts) {
  opts = opts || {};
  const frames = opts.frames || [], topics = opts.topics || [];
  const doc = {
    readyState: 'complete', visibilityState: 'visible', hidden: false, title: 'Dash', lang: 'en', dir: '', compatMode: 'CSS1Compat', referrer: '', cookie: '', hasFocus: () => true, activeElement: el('body'),
    documentElement: { lang: 'en', dir: '', className: '', attributes: [{ name: 'data-animation-paused', value: '1' }], dataset: { animationPaused: '1' }, outerHTML: '<html><body>' + (opts.html || 'shell') + '</body></html>' },
    body: el('body', { className: 'dash', childElementCount: 3 }), scripts: [{ src: 'http://h/s/dashboard-aa.js?token=T0K', async: false, defer: false, type: '' }, { text: 'inline()', type: '' }],
    styleSheets: [{ href: 'http://h/s/dashboard-bb.css', disabled: false, media: { mediaText: '' }, ownerNode: el('link'), get cssRules() { throw Object.assign(new Error('blocked'), { name: 'SecurityError' }); } }],
    fonts: { status: 'loaded', size: 0, forEach() {} }, getAnimations: () => [{ playState: 'running', animationName: 'spin', constructor: { name: 'CSSAnimation' }, effect: { target: el('span') } }],
    querySelector: sel => sel === 'section.topic[data-topic]' ? topics[0] : null, getElementsByTagName: () => [1, 2, 3, 4],
    querySelectorAll: (sel) => (sel === '#frames iframe' ? frames : sel === 'section.topic[data-topic]' ? topics : []),
  };
  return {
    document: doc, location: { href: 'http://127.0.0.1:1/s/r1?token=ABCDEF' }, navigator: { userAgent: 'UA', platform: 'P', language: 'en', languages: ['en'], hardwareConcurrency: 8, onLine: true },
    screen: { width: 1, height: 2 }, innerWidth: 100, innerHeight: 50, devicePixelRatio: 2, visualViewport: null, isSecureContext: false,
    getComputedStyle: () => ({ display: 'block', getPropertyValue: () => '' }), matchMedia: () => ({ matches: false }),
    performance: { timeOrigin: 1, now: () => 5, memory: { usedJSHeapSize: 1, totalJSHeapSize: 2, jsHeapSizeLimit: 3 }, getEntriesByType: (t) => (t === 'resource' ? [{ name: 'http://h/a.js?token=Q', initiatorType: 'script', startTime: 1, duration: 2, responseStatus: 404, transferSize: 0, encodedBodySize: 0, decodedBodySize: 0, nextHopProtocol: 'h2' }, { name: 'http://h/ok.css', initiatorType: 'link', startTime: 1, duration: 2, responseStatus: 200, transferSize: 9, encodedBodySize: 5, decodedBodySize: 9 }] : []) },
    WsFrontendLog: { snapshot: () => ({ cap: 500, total: 2, dropped: 0, entries: [{ seq: 1, kind: 'console.error', msg: 'boom ?token=LOGSECRET' }, { seq: 2, kind: 'lifecycle', name: 'load' }] }) },
    WsShellState: opts.shell, werkschaftDesktop: opts.desktop, WsJank: undefined,
  };
}

test('board snapshot copies only hashes, pending reasons, flags and known scalar counters', async () => {
  const C = collectCtx().C, win = fakeWindow();
  const secret = 'SECRET topic body', entry = 'SECRET entry body';
  const topic = { body: secret, entries: [{ body: entry }] };
  const boardAfterApply = [{ retry() {}, body: secret }];
  boardAfterApply.overviewNav = { retry() {}, body: secret };
  const boardPending = { alpha: 'failed', beta: 'edit', gamma: 'selection', delta: true };
  win.__wsBoardJsonStats = {
    snapshots: 3, retries: 1, cache: () => entry, body: secret, patched: entry, slow: Infinity,
    deltas: 5, deferred: 6, fallback: 7, rejections: 8, downgrades: 9, inserted: 10, mutations: 11, adopted: 12,
    extraCount: 77, slowReasons: {
      overview: 0, coalesced: 2, shell: 1, projection: { body: entry }, arbitrary: 9, missing: 3,
      virtual: 4, framePending: 5, order: 6, removed: 7, panelVersion: 8, history: 9,
    },
  };
  win.WsOverview = { active: () => true, previewNode: () => ({ textContent: secret }) };
  const accessor = read('dashboard-lifecycle.js').match(/  window\.WsBoardState = function \(\) \{[\s\S]*?\n  \};/)[0];
  vm.runInNewContext(accessor, {
    window: win, boardAfterApply, boardPending, hostSelectionHeld: true,
    boardRendered: { topics: { alpha: topic } }, boardLatest: { hash: 'new', html: { topics: { alpha: topic } } },
    boardFailed: { hash: 'failed', html: entry }, boardJsonInput: { projections: { alpha: topic } },
    region: key => key === 'board' ? { getAttribute: name => name === 'data-h' ? 'old' : secret } : null,
  });
  const expected = {
    renderedHash: 'old', latestHash: 'new', pending: [
      { key: 'alpha', reason: 'failed' }, { key: 'beta', reason: 'edit' },
      { key: 'gamma', reason: 'selection' }, { key: 'delta', reason: 'pending' },
    ],
    overviewOn: true, afterApplyKeys: ['0', 'overviewNav'], hostSelectionHeld: true,
    jsonStats: {
      snapshots: 3, retries: 1, deltas: 5, deferred: 6, fallback: 7, rejections: 8, downgrades: 9,
      inserted: 10, mutations: 11, adopted: 12,
      slowReasons: {
        overview: 0, coalesced: 2, shell: 1, missing: 3, virtual: 4, framePending: 5,
        order: 6, removed: 7, panelVersion: 8, history: 9,
      },
    },
  };
  const snapshot = C.docSnapshot(win, false).board;
  // Compare the actual nested fields and types before JSON can omit functions,
  // undefined properties or silently coerce non-finite counters to null.
  assert.deepEqual(structuredClone(snapshot), expected);
  assert.doesNotMatch(JSON.stringify(snapshot), /SECRET/);
  snapshot.pending[0].reason = 'edit';
  snapshot.pending[1].key = 'replaced';
  snapshot.afterApplyKeys.length = 0;
  snapshot.jsonStats.snapshots = 100;
  snapshot.jsonStats.slowReasons.coalesced = 100;
  assert.deepEqual(boardPending, { alpha: 'failed', beta: 'edit', gamma: 'selection', delta: true });
  assert.equal(boardAfterApply.length, 1);
  assert.equal(win.__wsBoardJsonStats.snapshots, 3);
  assert.equal(win.__wsBoardJsonStats.slowReasons.coalesced, 2);
  assert.deepEqual(structuredClone(win.WsBoardState()), expected);
  assert.deepEqual(structuredClone(C.docSnapshot(win, false).board), expected);
  const res = await C.collectAll(win, { healthMs: 0 });
  const frames = res.files.find(f => f.name === 'frames.json').data;
  assert.doesNotMatch(frames, /SECRET/);
  assert.deepEqual(JSON.parse(frames).shell.board, expected);
  boardAfterApply.overviewNav = null;
  assert.deepEqual([...win.WsBoardState().afterApplyKeys], ['0']);
  win.WsBoardState = () => { throw Error(secret); };
  const failed = C.docSnapshot(win, false);
  assert.ok(failed.errors.some(e => e.section === 'board'));
  assert.doesNotMatch(JSON.stringify(failed), /SECRET/);
  assert.equal(failed.doc.readyState, 'complete');
  delete win.WsBoardState;
  assert.equal(C.docSnapshot(win, false).board, null);
});

test('topic hydration prioritizes failed stubs, bounds layout reads and exposes no authored data', async () => {
  const C = collectCtx().C, selector = 'section.topic[data-topic]';
  let reads = 0;
  const topics = Array.from({length:40}, (_, i) => {
    const attrs = {'data-topic':'private-slug-' + i, 'data-th':'private-hash', title:'private-title'};
    if (i === 38) Object.assign(attrs, {'data-wb-pending-frame':'1','data-wb-residency-paused':'1'});
    if (i === 39) Object.assign(attrs, {'data-wb-virtual':'','data-wb-stub':'','data-wb-stub-failed':'1'});
    return el('section', {attributes:Object.entries(attrs).map(([name,value])=>({name,value})),
      getAttribute:k=>attrs[k] ?? null, hasAttribute:k=>Object.hasOwn(attrs,k), textContent:'private-text',
      getBoundingClientRect() { reads++; return {x:0,y:i,width:120,height:700}; }});
  });
  const win = fakeWindow({topics});
  const absent = C.docSnapshot(win, false).topic_hydration;
  assert.equal(absent.unavailable, 'unknown');
  assert.equal(absent.samples.length, 32);
  assert.equal(absent.samples[0].stub, true);
  reads = 0;
  win.WsBoardStubAvailability = nodes => ({unavailable:1,flags:nodes.map(s=>s.hasAttribute('data-wb-stub'))});
  const res = await C.collectAll(win, {healthMs:0});
  const shell = JSON.parse(res.files.find(f=>f.name==='frames.json').data).shell;
  assert.equal(shell.counts[selector], 40);
  assert.equal(shell.keyElements[selector].matches, 40);
  assert.equal(shell.keyElements[selector].attrs['data-topic'], 'private-slug-0');
  assert.equal(shell.keyElements['.wb-topic'], undefined);
  const {samples, ...counts} = shell.topic_hydration;
  assert.deepEqual(counts, {total:40,stub:1,virtual:1,paused:1,pending:1,unavailable:1});
  assert.equal(samples.length, 32);
  assert.equal(reads, 33, 'one representative and only the final sample measured');
  assert.deepEqual(samples[0], {stub:true,virtual:true,paused:false,pending:false,unavailable:true,
    rect:{x:0,y:39,w:120,h:700},style:{display:'block'}});
  assert.equal(samples[1].pending && samples[1].paused, true);
  assert.doesNotMatch(JSON.stringify(shell.topic_hydration), /private-|data-|attrs|textContent|html/i);
});

test('collectAll: a cross-origin iframe throwing SecurityError is isolated, others survive', async () => {
  const C = collectCtx().C;
  const good = fakeWindow({ html: 'FRAMEDOM <a href="/x?token=FRAMESECRET">' });
  const goodEl = el('iframe', { className: 'sframe on', attributes: [{ name: 'src', value: '/s/r1?frame=1' }], getAttribute: (n) => (n === 'src' ? '/s/r1?frame=1' : null), contentWindow: good });
  const badEl = el('iframe', { className: 'sframe', attributes: [{ name: 'src', value: 'https://other.example/' }], getAttribute: () => 'https://other.example/' });
  Object.defineProperty(badEl, 'contentWindow', { get() { throw Object.assign(new Error('Blocked a frame with origin'), { name: 'SecurityError' }); } });
  const deadEl = el('iframe', { className: 'sframe', getAttribute: () => null, contentWindow: { get document() { throw Object.assign(new Error('cross-origin'), { name: 'SecurityError' }); } } });
  const shell = fakeWindow({ frames: [goodEl, badEl, deadEl], shell: () => ({ cacheLimit: 5, rid: 'r1', order: [{ el: goodEl, rid: 'r1', path: '/s/r1', loaded: true }], on: { el: goodEl, rid: 'r1' }, want: null, leaving: null }) });
  const res = await C.collectAll(shell, { healthMs: 0, now: () => new Date('2026-11-29T01:34:56Z') });
  const names = res.files.map((f) => f.name);
  for (const n of ['summary.json', 'console.json', 'frames.json', 'performance.json', 'styles-and-assets.json', 'storage.json', 'dom/shell.html', 'dom/frame-0-r1.html']) assert.ok(names.includes(n), n + ' missing from ' + names);
  assert.equal(names.filter((n) => n.startsWith('dom/frame-')).length, 1, 'only the readable frame has a DOM file');
  const byName = Object.fromEntries(res.files.map((f) => [f.name, f.data]));
  const frames = JSON.parse(byName['frames.json']);
  assert.equal(frames.frames.length, 3);
  assert.match(frames.frames[1].innerError, /SecurityError/);
  assert.match(frames.frames[2].innerError, /SecurityError/);
  assert.equal(frames.frames[0].inner.doc.readyState, 'complete');
  assert.equal(frames.frames[0].rid, 'r1');
  assert.equal(frames.frames[0].active, true);
  assert.equal(frames.cache.cacheLimit, 5);
  const summary = JSON.parse(byName['summary.json']);
  assert.equal(summary.schema, 'werkschaft.frontend-dump.v1');
  assert.equal(summary.counts.frames, 3);
  assert.equal(summary.counts.framesInspected, 1);
  assert.deepEqual(Array.from(summary.files).sort(), Array.from(names).sort());
  const perf = JSON.parse(byName['performance.json']);
  assert.equal(perf.shell.resources.suspectCount, 1, '404 resource flagged');
  assert.equal(perf.shell.resources.entries[0].status, 404);
  const assetsJson = JSON.parse(byName['styles-and-assets.json']);
  assert.match(assetsJson.shell.stylesheets[0].rulesError, /SecurityError/, 'cross-origin sheet rules fail alone');
  const all = res.files.map((f) => f.data).join('\n');
  for (const leaked of ['FRAMESECRET', 'LOGSECRET', 'ABCDEF', 'T0K']) assert.ok(!all.includes(leaked), leaked + ' leaked');
  assert.match(byName['dom/frame-0-r1.html'], /FRAMEDOM/);
  const consoleJson = JSON.parse(byName['console.json']);
  assert.equal(consoleJson.shell.entries[0].kind, 'console.error');
  assert.equal(consoleJson.frames.length, 1);
});

test('collectAll companion: strict whitelist keeps safe legacy and new sections, drops authored, secret, deep and wide data', async () => {
  const C = collectCtx().C;
  const bare = await C.collectAll(fakeWindow(), { healthMs: 0 });
  assert.equal(bare.summary.companion, null, 'no companion bundle on the page');

  const win = fakeWindow();
  const wide = {};
  for (let i = 0; i < 40; i++) wide['k' + i] = i;
  const overlay1 = { id: 'overlay-secret-1', key: 'clip-secret-1', clip: 'clip-secret-1', duration: 2.5, time: 1.25, loop: true, weight: 0.75, speed: 1, holding: false, fadingOut: false, finished: false, slot: { secret: 'SLOTSECRET' } };
  const baseLane = { id: 'base', key: 'base-key-secret', clip: 'base-clip-secret', duration: 4, time: 0.5, loop: true, weight: 1, speed: 1.5, holding: true, fadingOut: false, finished: false };
  const overlay2 = { id: 'overlay-secret-2', key: 'clip-secret-2', clip: 'clip-secret-2', duration: 1, time: 1, loop: false, weight: 0, speed: 1, holding: false, fadingOut: true, finished: true };
  const layers = [overlay1, baseLane, overlay2];
  win.WsCompanion = {
    debugStage: () => ({
      pack: 'PACKSECRET', renderer: 'RENDERERSECRET',
      stage: { frameActive: true, idleTimerActive: false, lastVrmRenderAt: -Infinity, lastVrmRenderAgeMs: NaN, leaseActive: true, hasMixerState: true, mixerSeq: 42, hasBaseClip: true, secret: 'STAGESECRET' },
      vrm: {
        pose: 'pose-secret', gesture: 'gesture-secret', expression: 'expression-secret',
        activeSentinel: 'idle',
        activeClip: { key: 'active-clip-secret', clip: 'active-clip-secret', schema: 'ws-companion-clip/v2', isSentinel: false, duration: 4, time: 0.5, loop: true, weight: 1, holding: true, fadingOut: false, suspended: false, layers },
        layers,
        mixerFault: { rev: 'REVSECRET', sig: 'SIGSECRET', message: 'fault ?token=DUMPSECRET', at: 321 },
        contextLost: true, paused: false, framesRendered: 987,
        secretExtra: 'VRMSECRET', spawns: { secret: 'SPAWNSECRET' },
      },
    }),
    stateMachine: {
      status: () => ({ packId: 'PACKIDSECRET', status: 'fallback', reason: 'reason secret ?token=DUMPSECRET', extra: 'EXTRASECRET', deep: { gone: 'DEEPSECRET' } }),
      isUpdateActive: () => false,
      diagnostics: () => ({
        attachment: { mode: 'static', packId: 'PACKIDSECRET', updateAuthority: false, recoveryCount: 2, recoveryPending: true, recoveryWindowUsed: 3, recoveryWindowMax: 12, autoWakePending: true, packFailed: false, packReason: 'pack reason secret', defaultMode: false, defaultFailed: true, defaultPermanentFailure: false, failureReason: 'failure reason secret', ready: false, hostStatus: 'fallback', overtimeSecret: 'OVERTIMESECRET' },
        lastFault: { kind: 'static fallback, recovery exhausted', message: 'startup timeout ?token=DUMPSECRET', recoverable: true, atMs: 1234 },
        spawns: { intent: 3, mixer: 2, last: { deep: { deeper: { deepest: { gone: 'SPAWNSECRET' } } } }, wide },
        signals: { droppedMarks: 7, secretSignal: 'SIGNALSECRET' },
        extraDiag: 'DIAGSECRET',
      }),
      recoverySnapshot: () => ({
        conductor: { generationId: 9, strikes: 2, paused: true, inflight: false, pendingUpdatesCount: 4, pendingAck: true, lastAckAgeMs: 250, startupBudgetMs: 3000, secret: 'CONDSECRET', etag: 'ETAGSECRET' },
        history: [
          { atMs: 100, kind: 'fault', target: 'primary', reason: 'host-strike', recoverable: true, recoveryCount: 1, action: 'fallback', hostReason: 'call-timeout' },
          { atMs: Infinity, kind: 'kind-secret', target: 'target-secret', reason: 'reason-secret', recoverable: 'yes', recoveryCount: 2.5, action: 'action-secret', extra: 'HISTORYSECRET' },
          { atMs: 300, kind: 'visibility', target: 'static', reason: 'none', recoverable: true, recoveryCount: 0, action: 'retry' },
        ],
        extra: 'RECSECRET',
      }),
    },
  };
  const res = await C.collectAll(win, { healthMs: 0 });
  const summary = JSON.parse(res.files.find((f) => f.name === 'summary.json').data);
  const co = summary.companion;
  const pretty = JSON.stringify({ companion: co }, null, 1);
  for (const leaked of ['DUMPSECRET', 'PACKIDSECRET', 'PACKSECRET', 'EXTRASECRET', 'DEEPSECRET', 'SPAWNSECRET', 'SIGNALSECRET', 'DIAGSECRET', 'OVERTIMESECRET', 'CONDSECRET', 'ETAGSECRET', 'HISTORYSECRET', 'RECSECRET', 'STAGESECRET', 'VRMSECRET', 'SLOTSECRET', 'REVSECRET', 'SIGSECRET', 'pose-secret', 'clip-secret-1', 'base-key-secret', 'overlay-secret-1', 'pack reason secret', 'failure reason secret', 'k39', '"wide"', 'deepest']) {
    assert.ok(!pretty.includes(leaked), leaked + ' leaked into companion');
    assert.ok(!res.files.some((f) => String(f.data).includes(leaked)), leaked + ' leaked into dump files');
  }
  assert.ok(Buffer.byteLength(pretty, 'utf8') < 10000, 'companion snapshot stays below 10 KB pretty-printed');
  assert.deepEqual(Object.keys(co), ['status', 'updateActive', 'diagnostics', 'stage', 'rig', 'conductor', 'history']);
  // Legacy sections: safe existing keys survive, dynamic text is marked.
  assert.deepEqual(co.status, { packId: '[redacted]', status: 'fallback', reason: '[redacted]' });
  assert.equal(co.updateActive, false);
  assert.deepEqual(Object.keys(co.diagnostics), ['spawns', 'signals', 'attachment', 'lastFault']);
  assert.deepEqual(co.diagnostics.spawns, { intent: 3, mixer: 2, last: '[redacted]' });
  assert.deepEqual(co.diagnostics.signals, { droppedMarks: 7 });
  assert.deepEqual(Object.keys(co.diagnostics.attachment), ['packId', 'mode', 'updateAuthority', 'recoveryCount', 'recoveryPending', 'recoveryWindowUsed', 'recoveryWindowMax', 'autoWakePending', 'packFailed', 'packReason', 'defaultMode', 'defaultFailed', 'defaultPermanentFailure', 'failureReason', 'ready', 'hostStatus']);
  assert.equal(co.diagnostics.attachment.mode, 'static');
  assert.equal(co.diagnostics.attachment.packId, '[redacted]');
  assert.equal(co.diagnostics.attachment.packReason, '[redacted]');
  assert.equal(co.diagnostics.attachment.failureReason, '[redacted]');
  assert.equal(co.diagnostics.attachment.recoveryCount, 2);
  assert.equal(co.diagnostics.attachment.recoveryPending, true);
  assert.equal(co.diagnostics.attachment.recoveryWindowUsed, 3);
  assert.equal(co.diagnostics.attachment.recoveryWindowMax, 12);
  assert.equal(co.diagnostics.attachment.autoWakePending, true);
  assert.equal(co.diagnostics.attachment.defaultFailed, true);
  assert.equal(co.diagnostics.attachment.hostStatus, 'fallback');
  assert.deepEqual(co.diagnostics.lastFault, { kind: 'static fallback, recovery exhausted', message: '[redacted]', recoverable: true, atMs: 1234 });
  // Stage: the never-rendered sentinel and non-finite ages serialize as null.
  assert.deepEqual(co.stage, { frameActive: true, idleTimerActive: false, lastVrmRenderAt: null, lastVrmRenderAgeMs: null, leaseActive: true, hasMixerState: true, mixerSeq: 42, hasBaseClip: true });
  // Rig: authored labels are markers; base is the lane with id "base"
  // (here the second lane), never assumed to be the first.
  assert.deepEqual(Object.keys(co.rig), ['pose', 'gesture', 'expression', 'activeClip', 'layers', 'mixerFault', 'contextLost', 'paused', 'framesRendered', 'mixer']);
  assert.equal(co.rig.pose, '[redacted]');
  assert.equal(co.rig.gesture, '[redacted]');
  assert.equal(co.rig.expression, '[redacted]');
  assert.deepEqual(co.rig.activeClip, { duration: 4, time: 0.5, loop: true, weight: 1, holding: true, fadingOut: false, suspended: false });
  assert.deepEqual(co.rig.mixerFault, { atMs: 321 });
  assert.equal(co.rig.contextLost, true);
  assert.equal(co.rig.paused, false);
  assert.equal(co.rig.framesRendered, 987);
  assert.deepEqual(Object.keys(co.rig.mixer), ['schema', 'isSentinel', 'base', 'overlays']);
  assert.equal(co.rig.mixer.schema, 'clip-v2');
  assert.equal(co.rig.mixer.isSentinel, true, 'isSentinel derives from a non-empty vrm.activeSentinel');
  assert.equal(co.rig.layers.length, 3);
  assert.deepEqual(Object.keys(co.rig.layers[0]), ['id', 'key', 'clip', 'duration', 'time', 'loop', 'weight', 'speed', 'holding', 'fadingOut', 'finished']);
  assert.equal(co.rig.layers[0].id, '[redacted]');
  assert.equal(co.rig.layers[0].key, '[redacted]');
  assert.equal(co.rig.layers[0].duration, 2.5);
  assert.equal(co.rig.mixer.base.id, 'base');
  assert.equal(co.rig.mixer.base.duration, 4);
  assert.equal(co.rig.mixer.overlays.length, 2);
  assert.equal(co.rig.mixer.overlays[0].id, '[redacted]');
  assert.equal(co.rig.mixer.overlays[1].finished, true);
  // Conductor and history: exact shapes, closed internal codes only.
  assert.deepEqual(co.conductor, { generationId: 9, strikes: 2, paused: true, inflight: false, pendingUpdatesCount: 4, pendingAck: true, lastAckAgeMs: 250, startupBudgetMs: 3000 });
  assert.deepEqual(co.history[0], { atMs: 100, kind: 'fault', target: 'primary', reason: 'host-strike', recoverable: true, recoveryCount: 1, action: 'fallback', hostReason: 'call-timeout' });
  assert.deepEqual(co.history[1], { atMs: null, kind: '[redacted]', target: '[redacted]', reason: '[redacted]', recoverable: false, recoveryCount: 0, action: '[redacted]' });
  assert.deepEqual(co.history[2], { atMs: 300, kind: 'visibility', target: 'static', reason: 'none', recoverable: true, recoveryCount: 0, action: 'retry' });
});

test('pins: clip-v2 source schema string and recovery retry bounds', () => {
  // The dump collector maps the exact source schema string to the fixed
  // output code 'clip-v2' (asserted in the collectAll companion test
  // above); pin the source literal so a rename there fails here instead
  // of silently nulling the mixer schema in dumps.
  assert.match(read('dashboard-companion-clip-v2.js'), /const v2Schema = "ws-companion-clip\/v2";/);
  // warnFault formats retry <count>/<RECOVERY_DELAYS_MS.length> after
  // scheduleRecovery increments the count, so 1/4..4/4 are the only
  // real retry forms the collector may pass through.
  assert.match(read('dashboard-companion-state-machine.js'), /const RECOVERY_DELAYS_MS = \[1000, 4000, 15000, 60000\];/);
});

test('collectAll companion: closed lastFault retry literals, oversized/digit-secret kinds redacted, history preserved', () => {
  const C = collectCtx().C;
  const plain = (o) => JSON.parse(JSON.stringify(o));
  const snapshot = (kind, historyKind) => {
    const win = { WsCompanion: { stateMachine: {
      status: () => ({ packId: 'p', status: 'active', reason: '' }),
      isUpdateActive: () => false,
      diagnostics: () => ({ attachment: { mode: 'static' }, lastFault: { kind, message: 'm', recoverable: true, atMs: 7 }, spawns: { intent: 0, mixer: 0, last: null }, signals: null }),
      recoverySnapshot: () => ({ conductor: null, history: [{ atMs: 9, kind: historyKind, target: 'primary', reason: 'none', recoverable: true, recoveryCount: 1, action: 'retry' }] }),
    } } };
    return plain(C.companionOf(win));
  };
  for (const ok of ['static fallback', 'static fallback, retry 1/4', 'static fallback, retry 2/4', 'static fallback, retry 3/4', 'static fallback, retry 4/4', 'static fallback, recovery exhausted', 'fallback to the default conductor', 'pack script replaced by the default conductor']) {
    const co = snapshot(ok, 'fault');
    assert.equal(co.diagnostics.lastFault.kind, ok, ok);
    assert.deepEqual(co.history, [{ atMs: 9, kind: 'fault', target: 'primary', reason: 'none', recoverable: true, recoveryCount: 1, action: 'retry' }]);
  }
  const digitSecret = '9876543210'.repeat(30);
  const oversized = 'static fallback, retry ' + digitSecret + '/' + digitSecret;
  for (const bad of [oversized, 'static fallback, retry 5/4', 'static fallback, retry 0/4', 'static fallback, retry 1/5', 'static fallback, retry 12/34', 'static fallback, retry 1/4' + digitSecret]) {
    const co = snapshot(bad, 'fault');
    assert.equal(co.diagnostics.lastFault.kind, '[redacted]', bad.slice(0, 40));
    assert.ok(!JSON.stringify(co).includes(digitSecret), 'digit secret leaked');
    assert.ok(!JSON.stringify(co).includes(bad), 'injected kind leaked');
    // History is preserved even when the lastFault kind is rejected.
    assert.deepEqual(co.history, [{ atMs: 9, kind: 'fault', target: 'primary', reason: 'none', recoverable: true, recoveryCount: 1, action: 'retry' }]);
  }
  // Oversized history enum strings are likewise redacted, entry preserved.
  const co = snapshot('static fallback, retry 4/4', 'fault' + 'x'.repeat(100));
  assert.equal(co.diagnostics.lastFault.kind, 'static fallback, retry 4/4');
  assert.equal(co.history.length, 1);
  assert.equal(co.history[0].kind, '[redacted]');
});

test('collectAll companion: closed hostReason codes and auto-wake pass verbatim, absent is omitted, unknown and prototype keys redact', () => {
  const C = collectCtx().C;
  const plain = (o) => JSON.parse(JSON.stringify(o));
  const entry = (extra) => Object.assign({ atMs: 9, kind: 'timer', target: 'static', reason: 'recovery-window-exhausted', recoverable: true, recoveryCount: 4, action: 'auto-wake' }, extra);
  const snapshot = (history, attachment) => {
    const win = { WsCompanion: { stateMachine: {
      status: () => ({ packId: 'p', status: 'active', reason: '' }),
      isUpdateActive: () => false,
      diagnostics: () => ({ attachment: attachment || { mode: 'static' }, lastFault: null, spawns: { intent: 0, mixer: 0, last: null }, signals: null }),
      recoverySnapshot: () => ({ conductor: null, history }),
    } } };
    return plain(C.companionOf(win));
  };
  // All 14 closed codes (261223 (6754)) pass through verbatim.
  const codes = ['bridge-timeout', 'worker-start-timeout', 'init-timeout', 'hard-stall', 'call-timeout', 'self-budget', 'handler-throw', 'protocol-no-duration', 'protocol-error', 'invalid-intent', 'invalid-mixer-state', 'script-oversize', 'bridge-hello-failed', 'worker-ready-failed'];
  let co = snapshot(codes.map((hostReason, i) => entry({ atMs: i + 1, hostReason })));
  assert.equal(co.history.length, 14);
  assert.deepEqual(co.history.map((e) => e.hostReason), codes);
  assert.ok(co.history.every((e) => e.action === 'auto-wake'), 'auto-wake is a closed history action');
  assert.deepEqual(Object.keys(co.history[0]), ['atMs', 'kind', 'target', 'reason', 'recoverable', 'recoveryCount', 'action', 'hostReason']);
  // Absent on non-host entries and older snapshots: the field is omitted,
  // including an explicit undefined; every other field is unchanged.
  co = snapshot([entry({}), entry({ hostReason: undefined })]);
  assert.equal(co.history.length, 2);
  for (const e of co.history) {
    assert.equal('hostReason' in e, false, 'absent hostReason is omitted, not nulled');
    assert.deepEqual(e, { atMs: 9, kind: 'timer', target: 'static', reason: 'recovery-window-exhausted', recoverable: true, recoveryCount: 4, action: 'auto-wake' });
  }
  // Unknown values degrade to the fixed marker and never leak, including
  // prototype keys that a plain-object allowlist would wrongly admit via
  // Object.prototype, and non-string shapes.
  const badValues = ['bogus-secret', 'HOSTREASONSECRET', '', 'toString', 'constructor', '__proto__', 'hasOwnProperty', 'valueOf', 'prototype', 'x'.repeat(100), null, 42, true, {}, []];
  for (const bad of badValues) {
    const got = snapshot([entry({ hostReason: bad })]);
    assert.equal(got.history.length, 1, String(bad));
    assert.equal(got.history[0].hostReason, '[redacted]', String(bad));
    if (typeof bad === 'string' && bad.length > 1) assert.ok(!JSON.stringify(got).includes(bad), bad + ' leaked');
  }
  assert.equal({}.hostReason, undefined, 'prototype keys did not pollute Object.prototype');
  // History stays capped at 16 entries, keeping the first 16 read.
  co = snapshot(Array.from({ length: 20 }, (_, i) => entry({ atMs: i, hostReason: codes[i % codes.length] })));
  assert.equal(co.history.length, 16);
  assert.deepEqual(co.history.map((e) => e.atMs), [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15]);
  assert.deepEqual(co.history.map((e) => e.hostReason), [...codes, codes[0], codes[1]]);
});

test('collectAll companion: attachment recovery-window telemetry passes through and defaults to 0/0/false on old or invalid snapshots', () => {
  const C = collectCtx().C;
  const plain = (o) => JSON.parse(JSON.stringify(o));
  const snapshot = (attachment) => {
    const win = { WsCompanion: { stateMachine: {
      status: () => ({ packId: 'p', status: 'active', reason: '' }),
      isUpdateActive: () => false,
      diagnostics: () => ({ attachment, lastFault: null, spawns: { intent: 0, mixer: 0, last: null }, signals: null }),
      recoverySnapshot: () => ({ conductor: null, history: [] }),
    } } };
    return plain(C.companionOf(win));
  };
  const telemetry = (co) => ({ recoveryWindowUsed: co.diagnostics.attachment.recoveryWindowUsed, recoveryWindowMax: co.diagnostics.attachment.recoveryWindowMax, autoWakePending: co.diagnostics.attachment.autoWakePending });
  // Valid values pass through count/bool unchanged.
  let co = snapshot({ mode: 'static', recoveryWindowUsed: 5, recoveryWindowMax: 12, autoWakePending: true });
  assert.deepEqual(telemetry(co), { recoveryWindowUsed: 5, recoveryWindowMax: 12, autoWakePending: true });
  assert.deepEqual(Object.keys(co.diagnostics.attachment), ['packId', 'mode', 'updateAuthority', 'recoveryCount', 'recoveryPending', 'recoveryWindowUsed', 'recoveryWindowMax', 'autoWakePending', 'packFailed', 'packReason', 'defaultMode', 'defaultFailed', 'defaultPermanentFailure', 'failureReason', 'ready', 'hostStatus']);
  // Older snapshots without the fields default cleanly.
  co = snapshot({ mode: 'static' });
  assert.deepEqual(telemetry(co), { recoveryWindowUsed: 0, recoveryWindowMax: 0, autoWakePending: false }, 'absent telemetry defaults to 0/0/false');
  // Invalid shapes degrade through the same count/bool helpers.
  for (const bad of [
    { recoveryWindowUsed: -1, recoveryWindowMax: 2.5, autoWakePending: 'yes' },
    { recoveryWindowUsed: '5', recoveryWindowMax: null, autoWakePending: 1 },
    { recoveryWindowUsed: NaN, recoveryWindowMax: Infinity, autoWakePending: undefined },
    { recoveryWindowUsed: 1.5, recoveryWindowMax: -12, autoWakePending: {} },
  ]) {
    co = snapshot({ mode: 'static', ...bad });
    assert.deepEqual(telemetry(co), { recoveryWindowUsed: 0, recoveryWindowMax: 0, autoWakePending: false }, JSON.stringify(bad));
  }
  // Legitimate zeros and the largest safe count pass through via count().
  co = snapshot({ mode: 'static', recoveryWindowUsed: 0, recoveryWindowMax: 0, autoWakePending: false });
  assert.deepEqual(telemetry(co), { recoveryWindowUsed: 0, recoveryWindowMax: 0, autoWakePending: false });
  co = snapshot({ mode: 'static', recoveryWindowUsed: 9007199254740991, recoveryWindowMax: 9007199254740991, autoWakePending: true });
  assert.deepEqual(telemetry(co), { recoveryWindowUsed: 9007199254740991, recoveryWindowMax: 9007199254740991, autoWakePending: true });
});

test('collectAll companion: worst-case hostReason snapshot stays below 10000 bytes pretty-printed', () => {
  const C = collectCtx().C;
  const plain = (o) => JSON.parse(JSON.stringify(o));
  const huge = 1.7976931348623157e308;
  const max = 9007199254740991;
  const layers = [];
  for (let i = 0; i < 16; i++) layers.push({ id: i === 0 ? 'base' : 'overlay-' + i, key: 'k', clip: 'c', duration: huge, time: huge, loop: true, weight: huge, speed: huge, holding: true, fadingOut: true, finished: true });
  const history = [];
  for (let i = 0; i < 16; i++) history.push({ atMs: max, kind: 'visibility', target: 'fallback', reason: 'conductor-requested-fallback', recoverable: true, recoveryCount: max, action: 'auto-wake', hostReason: 'worker-start-timeout' });
  const win = fakeWindow();
  win.WsCompanion = {
    debugStage: () => ({
      stage: { frameActive: true, idleTimerActive: true, lastVrmRenderAt: max, lastVrmRenderAgeMs: max, leaseActive: true, hasMixerState: true, mixerSeq: max, hasBaseClip: true },
      vrm: { pose: 'pose-secret', gesture: 'gesture-secret', expression: 'expression-secret', activeSentinel: 'idle', activeClip: { schema: 'ws-companion-clip/v2', duration: huge, time: huge, loop: true, weight: huge, holding: true, fadingOut: true, suspended: true }, layers, mixerFault: { at: max }, contextLost: true, paused: true, framesRendered: max },
    }),
    stateMachine: {
      status: () => ({ packId: 'PACKSECRET', status: 'fallback', reason: 'reason-secret' }),
      isUpdateActive: () => true,
      diagnostics: () => ({
        attachment: { mode: 'fallback', packId: 'PACKSECRET', updateAuthority: true, recoveryCount: max, recoveryPending: true, recoveryWindowUsed: max, recoveryWindowMax: max, autoWakePending: true, packFailed: true, packReason: 'pack-secret', defaultMode: true, defaultFailed: true, defaultPermanentFailure: true, failureReason: 'failure-secret', ready: true, hostStatus: 'fallback' },
        lastFault: { kind: 'pack script replaced by the default conductor', message: 'fault-secret', recoverable: true, atMs: max },
        spawns: { intent: max, mixer: max, last: 'spawn-secret' }, signals: { droppedMarks: max },
      }),
      recoverySnapshot: () => ({ conductor: { generationId: max, strikes: max, paused: true, inflight: true, pendingUpdatesCount: max, pendingAck: true, lastAckAgeMs: max, startupBudgetMs: max }, history }),
    },
  };
  const co = plain(C.companionOf(win));
  const pretty = JSON.stringify({ companion: co }, null, 1);
  assert.ok(Buffer.byteLength(pretty, 'utf8') < 10000, 'worst-case companion stays below 10 KB pretty-printed');
  assert.ok(Array.isArray(co.history) && co.history.length > 0 && co.history.length <= 16, 'history retained within its cap');
  assert.ok(co.history.every((e) => e.hostReason === 'worker-start-timeout' && e.action === 'auto-wake'), 'retained entries keep the longest closed code');
  assert.equal(co.diagnostics.attachment.recoveryWindowUsed, max);
  assert.equal(co.diagnostics.attachment.recoveryWindowMax, max);
  assert.equal(co.diagnostics.attachment.autoWakePending, true);
  for (const leaked of ['PACKSECRET', 'pose-secret', 'pack-secret', 'failure-secret', 'fault-secret', 'spawn-secret']) assert.ok(!pretty.includes(leaked), leaked + ' leaked');
});

test('collectAll companion: throwing probes and a throwing WsCompanion getter leak no raw error text', async () => {
  const C = collectCtx().C;
  const plain = (o) => JSON.parse(JSON.stringify(o));
  // Legacy-only runtime: the new sections are unavailable, not invented.
  const legacyWin = fakeWindow();
  legacyWin.WsCompanion = { stateMachine: {
    status: () => ({ packId: 'p', status: 'active', reason: '' }),
    isUpdateActive: () => true,
    diagnostics: () => ({ attachment: { mode: 'pack', recoveryCount: 0 }, lastFault: null, spawns: { intent: 0, mixer: 0, last: null }, signals: null }),
  } };
  const legacy = plain(C.companionOf(legacyWin));
  assert.deepEqual(Object.keys(legacy), ['status', 'updateActive', 'diagnostics', 'stage', 'rig', 'conductor', 'history']);
  assert.equal(legacy.stage, null);
  assert.equal(legacy.rig, null);
  assert.equal(legacy.conductor, null);
  assert.equal(legacy.history, null);
  assert.equal(legacy.diagnostics.attachment.mode, 'pack');

  const win = fakeWindow();
  win.WsCompanion = {
    debugStage() { throw new Error('DEBUGSTAGEBOOMSECRET'); },
    stateMachine: {
      status() { throw new Error('STATUSBOOMSECRET'); },
      isUpdateActive() { throw new Error('UPDATEBOOMSECRET'); },
      diagnostics() { throw new Error('DIAGBOOMSECRET'); },
      recoverySnapshot() { throw new Error('RECOVERYBOOMSECRET'); },
    },
  };
  const res = await C.collectAll(win, { healthMs: 0 });
  const co = plain(res.summary.companion);
  assert.deepEqual(co.status, { error: 'unavailable' });
  assert.equal(co.updateActive, null);
  assert.deepEqual(co.diagnostics, { error: 'unavailable' });
  assert.deepEqual(co.stage, { error: 'unavailable' });
  assert.deepEqual(co.rig, { error: 'unavailable' });
  assert.deepEqual(co.conductor, { error: 'unavailable' });
  assert.deepEqual(co.history, { error: 'unavailable' });
  const joined = res.files.map((f) => String(f.data)).join('\n');
  for (const leaked of ['STATUSBOOMSECRET', 'UPDATEBOOMSECRET', 'DIAGBOOMSECRET', 'DEBUGSTAGEBOOMSECRET', 'RECOVERYBOOMSECRET', 'threw']) assert.ok(!joined.includes(leaked), leaked + ' leaked');

  Object.defineProperty(win, 'WsCompanion', { configurable: true, get() { throw new Error('getter boom GETTERSECRET'); } });
  const hostile = await C.collectAll(win, { healthMs: 0 });
  assert.deepEqual(plain(hostile.summary.companion), { error: 'unavailable' });
  const parsed = JSON.parse(hostile.files.find((f) => f.name === 'summary.json').data);
  assert.deepEqual(parsed.companion, { error: 'unavailable' });
  assert.ok(parsed.failedSections.some((s) => s.section === 'companion' && s.error === 'unavailable'), 'failedSections keeps a fixed companion diagnostic');
  const hostileJoined = hostile.files.map((f) => String(f.data)).join('\n');
  assert.ok(!hostileJoined.includes('GETTERSECRET') && !hostileJoined.includes('getter boom'), 'raw getter text must not appear anywhere');
  assert.deepEqual(plain(C.companionOf(win)), { error: 'unavailable' }, 'companionOf never throws, even without a ctx');
});

test('collectAll companion: arrays are bounded before copying, cyclic and non-finite data is neutralized, and the size cap is deterministic', async () => {
  const C = collectCtx().C;
  const plainJson = (o) => JSON.stringify(o);
  const huge = 1.7976931348623157e308;
  let layerBeyond = 0, historyBeyond = 0;
  const layers = [];
  for (let i = 0; i < 6000; i++) layers.push({ id: 'overlay-' + i + '-LAYERSECRET', key: 'k', clip: 'LAYERSECRET', duration: huge, time: huge, loop: true, weight: huge, speed: huge, holding: false, fadingOut: false, finished: false });
  layers[0] = { id: 'base', key: 'k', clip: 'c', duration: Infinity, time: NaN, loop: true, weight: huge, speed: huge, holding: false, fadingOut: false, finished: false };
  layers[0].self = layers[0];
  for (let i = 16; i < 80; i++) Object.defineProperty(layers, String(i), { configurable: true, get() { layerBeyond++; return { id: 'x', clip: 'LAYERSECRET' }; } });
  const history = [];
  for (let i = 0; i < 6000; i++) history.push({ atMs: huge, kind: 'fault', target: 'primary', reason: 'none', recoverable: true, recoveryCount: 9007199254740991, action: 'fallback' });
  history[0].self = history[0];
  for (let i = 16; i < 80; i++) Object.defineProperty(history, String(i), { configurable: true, get() { historyBeyond++; return { atMs: 1, kind: 'fault', target: 'primary', reason: 'HISTORYSECRET', recoverable: true, recoveryCount: 0, action: 'retry' }; } });
  const attachment = { mode: 'static', recoveryCount: 1 };
  attachment.self = attachment;
  const vrm = { pose: 'p', gesture: '', expression: null, activeSentinel: '', activeClip: { schema: 'other-schema', duration: NaN, time: Infinity, loop: false, weight: 0, holding: false, fadingOut: false }, layers, mixerFault: null, contextLost: false, paused: true, framesRendered: Infinity, self: null };
  vrm.self = vrm;
  const win = fakeWindow();
  win.WsCompanion = {
    debugStage: () => ({ stage: { frameActive: false, idleTimerActive: true, lastVrmRenderAt: NaN, lastVrmRenderAgeMs: -Infinity, leaseActive: false, hasMixerState: true, mixerSeq: NaN, hasBaseClip: false }, vrm }),
    stateMachine: {
      status: () => ({ packId: 'p', status: 'toString', reason: 'r' }),
      isUpdateActive: () => false,
      diagnostics: () => ({ attachment, lastFault: { kind: 'static fallback, retry 2/4', message: 'm', recoverable: false, atMs: -5 }, spawns: { intent: 0, mixer: 0, last: null }, signals: null }),
      recoverySnapshot: () => ({ conductor: { generationId: 9007199254740991, strikes: 0, paused: false, inflight: false, pendingUpdatesCount: 0, pendingAck: false, lastAckAgeMs: -5, startupBudgetMs: NaN }, history }),
    },
  };
  const first = C.companionOf(win);
  const second = C.companionOf(win);
  assert.equal(layerBeyond, 0, 'layer elements past the cap are never read');
  assert.equal(historyBeyond, 0, 'history elements past the cap are never read');
  const json = plainJson({ companion: first });
  assert.equal(json, plainJson({ companion: second }), 'snapshot is deterministic');
  assert.ok(Buffer.byteLength(JSON.stringify({ companion: first }, null, 1), 'utf8') < 10000, 'pretty-printed companion stays below 10 KB');
  assert.ok(!json.includes('LAYERSECRET') && !json.includes('HISTORYSECRET') && !json.includes('"toString"'), 'hostile strings are absent');
  const co = JSON.parse(json).companion;
  assert.ok(co.rig.layers.length <= 16, 'layers bounded');
  assert.ok(co.rig.mixer.overlays.length <= 16, 'overlays bounded');
  assert.ok(Array.isArray(co.history) && co.history.length <= 16, 'history bounded');
  assert.equal(co.rig.mixer.base.id, 'base');
  assert.equal(co.rig.mixer.base.duration, null, 'non-finite duration serializes as null');
  assert.equal(co.rig.framesRendered, 0);
  assert.equal(co.rig.mixer.schema, null, 'only the exact clip-v2 schema passes');
  assert.equal(co.rig.mixer.isSentinel, false, 'empty activeSentinel is not a sentinel');
  assert.equal(co.stage.lastVrmRenderAt, null);
  assert.equal(co.stage.lastVrmRenderAgeMs, null);
  assert.equal(co.stage.mixerSeq, 0);
  assert.equal(co.conductor.lastAckAgeMs, null);
  assert.equal(co.conductor.startupBudgetMs, null);
  assert.equal(co.status.status, '[redacted]');
  assert.equal(co.diagnostics.lastFault.kind, 'static fallback, retry 2/4');
  assert.equal(co.diagnostics.lastFault.atMs, null);
});

test('collectAll: key elements use the real companion selectors', async () => {
  const C = collectCtx().C;
  const win = fakeWindow();
  const seen = [];
  win.document.querySelector = () => null;
  win.document.querySelectorAll = (sel) => { seen.push(sel); return []; };
  const res = await C.collectAll(win, { healthMs: 0 });
  const frames = JSON.parse(res.files.find((f) => f.name === 'frames.json').data);
  const keys = Object.keys(frames.shell.keyElements);
  assert.ok(keys.includes('.ws-companion'), '.ws-companion is queried');
  assert.ok(keys.includes('#rail-companion-slot'), '#rail-companion-slot is queried');
  assert.ok(!keys.includes('#companion-stage'), 'stale #companion-stage selector is gone');
  assert.ok(seen.includes('.ws-companion') && seen.includes('#rail-companion-slot'));
});

test('collectAll: every collector failing still yields a complete bundle', async () => {
  const C = collectCtx().C;
  const bomb = new Proxy({}, { get() { throw new Error('boom'); } });
  const win = { document: bomb, location: { href: 'http://h/' }, performance: bomb, navigator: bomb, screen: bomb, get WsFrontendLog() { throw new Error('boom'); } };
  const res = await C.collectAll(win, { healthMs: 0 });
  assert.equal(res.files.filter((f) => f.name.endsWith('.json')).length, 6);
  assert.ok(res.summary.failedSections.length > 0, 'errors are recorded per section');
  res.files.filter((f) => f.name.endsWith('.json')).forEach((f) => JSON.parse(f.data));
});

test('capture ring: cap 500, drops oldest, records errors, rejections, resource failures and csp', () => {
  const listeners = {};
  const docL = {};
  const win = {
    console: { error() {}, warn() {} }, performance: { now: () => 7 },
    addEventListener: (n, f) => { (listeners[n] = listeners[n] || []).push(f); }, HTMLCanvasElement: function () {},
  };
  win.window = win;
  const document = { visibilityState: 'visible', hasFocus: () => true, addEventListener: (n, f) => { (docL[n] = docL[n] || []).push(f); } };
  const calls = [];
  win.console.error = (...a) => calls.push(a);
  const proto = win.HTMLCanvasElement.prototype;
  proto.getContext = function (t) { return { isContextLost: () => true, t }; };
  const ctx = vm.createContext(Object.assign(win, { document, WeakMap }));
  vm.runInContext(read('dashboard-frontend-capture.js'), ctx);
  for (let i = 0; i < 700; i++) win.console.error('msg', i, { a: 1 });
  assert.equal(calls.length, 700, 'original console.error still called');
  const snap = win.WsFrontendLog.snapshot();
  assert.equal(snap.cap, 500);
  assert.equal(snap.entries.length, 500);
  assert.ok(snap.dropped >= 200 && snap.total >= 700);
  assert.match(snap.entries[snap.entries.length - 1].msg, /msg 699/);
  assert.ok(snap.entries.every((e, i, a) => !i || e.seq === a[i - 1].seq + 1), 'chronological order');
  win.WsFrontendLog.clear();
  listeners.error[0]({ target: { nodeType: 1, nodeName: 'SCRIPT', src: 'http://h/s/dashboard-x.js?token=SECRET' } });
  listeners.error[0]({ target: win, message: 'ReferenceError: x', filename: 'a.js', lineno: 3, colno: 4, error: { stack: 'stack' } });
  listeners.unhandledrejection[0]({ reason: new Error('nope') });
  docL.securitypolicyviolation[0]({ violatedDirective: 'script-src', blockedURI: 'inline', sourceFile: '', lineNumber: 1 });
  const kinds = Array.from(win.WsFrontendLog.snapshot().entries, (e) => e.kind);
  assert.deepEqual(kinds, ['resource-error', 'error', 'unhandledrejection', 'csp']);
  const canvas = new win.HTMLCanvasElement();
  assert.equal(win.WsFrontendLog.contextOf(canvas), null);
  canvas.getContext('webgl');
  assert.deepEqual(JSON.parse(JSON.stringify(win.WsFrontendLog.contextOf(canvas))), { type: 'webgl', lost: true });
});

test('capture script is idempotent', () => {
  const win = { console: {}, performance: { now: () => 1 }, addEventListener() {} };
  win.window = win;
  const ctx = vm.createContext(Object.assign(win, { document: { addEventListener() {}, visibilityState: 'visible', hasFocus: () => true }, WeakMap }));
  vm.runInContext(read('dashboard-frontend-capture.js'), ctx);
  const first = win.WsFrontendLog;
  vm.runInContext(read('dashboard-frontend-capture.js'), ctx);
  assert.equal(win.WsFrontendLog, first);
});

test('orchestrator: daemon disk save first, blob in browsers and daemon echo in the desktop webview as fallbacks', async () => {
  const mods = ['dashboard-frontend-dump-zip.js', 'dashboard-frontend-dump-collect.js', 'dashboard-frontend-dump-core.js', 'dashboard-frontend-dump.js'];
  // The blob URL revoke timer is 60s long in production; unref it so the test process can exit.
  const quietTimeout = (f, ms) => { const h = setTimeout(f, ms); if (ms > 1000) h.unref(); return h; };
  const ctx = vm.createContext({ TextEncoder, TextDecoder, setTimeout: quietTimeout, clearTimeout, CompressionStream, Response, console });
  mods.forEach((m) => vm.runInContext(readAssetSource('wsdashboard', m), ctx, { filename: m }));
  vm.runInContext('this.D = WsFrontendDump;', ctx);
  assert.equal(ctx.D.fileName(new Date(2026, 0, 2, 3, 4, 5)), 'werkschaft-frontend-dump-20260102-030405.zip');
  // save: 'decline' (404 like a remote viewer), 'error' (500, a real failure that rejects), 'reject' (network), 'ok' (daemon wrote a file),
  // 'legacy' (an answer without a path, which is not proof of a file).
  const run = async (desktop, failBlob, save = 'decline', ua = '') => {
    const clicks = [], posts = [], blobs = [];
    const win = fakeWindow();
    win.document.createElement = () => ({ style: {}, click() { clicks.push([this.href, this.download]); }, remove() {} });
    win.document.body.appendChild = () => {};
    win.document.getElementById = () => null;
    win.URL = { createObjectURL: (b) => { if (failBlob) throw new Error('no blob'); blobs.push(b); return 'blob:x'; }, revokeObjectURL() {} };
    win.Blob = function (parts, o) { this.parts = parts; this.type = o.type; };
    win.fetch = async (url, init) => {
      posts.push([url, init && init.method, init && init.body && init.body.length]);
      if (/[?&]save=1/.test(url)) {
        if (save === 'reject') throw new Error('network');
        if (save === 'decline') return { ok: false, status: 404, json: async () => { throw new Error('no json'); } };
        if (save === 'error') return { ok: false, status: 500, json: async () => ({}) };
        if (save === 'ok') return { ok: true, json: async () => ({ path: '/Users/me/Downloads/dump.zip', name: 'dump.zip' }) };
        return { ok: true, json: async () => ({ id: 'abc' }) };
      }
      return { ok: true, json: async () => ({ id: 'abc' }) };
    };
    if (desktop) win.werkschaftDesktop = Object.freeze({});
    if (ua) win.navigator = { userAgent: ua };
    const r = await ctx.D.run(win, { healthMs: 0 });
    return { r, clicks, posts, blobs };
  };
  const web = await run(false, false);
  assert.equal(web.r.via, 'blob');
  assert.equal(web.clicks.length, 1);
  assert.equal(web.clicks[0][0], 'blob:x');
  assert.match(web.clicks[0][1], /^werkschaft-frontend-dump-\d{8}-\d{6}\.zip$/);
  assert.equal(web.posts.length, 1, 'the disk save is tried first and declined');
  assert.match(web.posts[0][0], /^\/api\/frontend-dump\?save=1&name=werkschaft-frontend-dump-/);
  const desk = await run(true, false);
  assert.equal(desk.r.via, 'daemon');
  assert.equal(desk.blobs.length, 0, 'desktop never uses blob: downloads');
  assert.match(desk.posts[1][0], /^\/api\/frontend-dump\?name=werkschaft-frontend-dump-/);
  assert.equal(desk.posts[1][1], 'POST');
  assert.equal(desk.clicks[0][0], '/api/frontend-dump?id=abc');
  const fallback = await run(false, true);
  assert.equal(fallback.r.via, 'daemon', 'a blob failure falls back to the daemon echo');

  // Root cause of the "saved, nothing in Downloads" report: a desktop build without the update bridge has no
  // werkschaftDesktop, so it took the blob: path, which the shell drops silently. The daemon write needs no
  // such detection, and the shell is also recognised by its user agent and by the WebView2 host object.
  const disk = await run(false, false, 'ok');
  assert.equal(disk.r.via, 'disk');
  assert.equal(disk.r.path, '/Users/me/Downloads/dump.zip');
  assert.equal(disk.clicks.length, 0, 'a daemon-written file needs no download click');
  assert.equal(disk.blobs.length, 0, 'a daemon-written file never touches blob: URLs');
  assert.equal(disk.posts.length, 1);
  assert.equal(disk.posts[0][2] > 0, true, 'the zip is the body');
  // A real daemon failure must surface as a failure, never as a blob download that claims "saved".
  for (const [ua, desktop] of [['', false], ['Mozilla/5.0 (Macintosh) Werkschaft/1.2.3', false], ['', true]]) {
    for (const status of [500, 413, 415, 403, 429]) {
      const win = fakeWindow();
      let clicks = 0, blobs = 0;
      win.document.createElement = () => ({ style: {}, click() { clicks++; }, remove() {} });
      win.document.body.appendChild = () => {};
      win.document.getElementById = () => null;
      win.URL = { createObjectURL() { blobs++; return 'blob:x'; }, revokeObjectURL() {} };
      win.Blob = function () {};
      win.fetch = async () => ({ ok: false, status, json: async () => ({}) });
      if (desktop) win.werkschaftDesktop = Object.freeze({});
      if (ua) win.navigator = { userAgent: ua };
      await assert.rejects(ctx.D.run(win, { healthMs: 0 }), new RegExp('daemon ' + status));
      assert.equal(clicks + blobs, 0, 'a refused save (' + status + ') must not fall back to a download');
    }
  }
  // Declines fall back cleanly: a network error, in a browser and in the desktop shell.
  const web2 = await run(false, false, 'reject');
  assert.equal(web2.r.via, 'blob');
  const desk2 = await run(false, false, 'reject', 'Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 (KHTML, like Gecko) Werkschaft/1.2.3');
  assert.equal(desk2.r.via, 'daemon', 'the shell user agent alone selects the daemon echo');
  assert.equal(desk2.blobs.length, 0);
  const legacy = await run(false, false, 'legacy');
  assert.equal(legacy.r.via, 'blob', 'an old daemon answering 200 without a path is not a saved file: fall back');
  const wv2 = await run(false, false, 'decline');
  assert.equal(wv2.r.via, 'blob');
  const winWin = fakeWindow();
  winWin.chrome = { webview: {} };
  winWin.document.createElement = () => ({ style: {}, click() {}, remove() {} });
  winWin.document.body.appendChild = () => {};
  winWin.document.getElementById = () => null;
  winWin.fetch = async (url) => /save=1/.test(url) ? { ok: false, status: 404 } : { ok: true, json: async () => ({ id: 'w' }) };
  winWin.URL = { createObjectURL() { throw new Error('blob must not be used'); }, revokeObjectURL() {} };
  assert.equal((await ctx.D.run(winWin, { healthMs: 0 })).via, 'daemon', 'a WebView2 host selects the daemon echo');

  // A zip over the daemon's 48 MiB cap is refused client-side, before any upload.
  vm.runInContext('WsDumpZip.build = function () { return Promise.resolve(new Uint8Array(48 * 1024 * 1024 + 1)); };', ctx);
  const posts = [];
  const win = fakeWindow();
  win.werkschaftDesktop = Object.freeze({});
  win.fetch = async (url) => { posts.push(url); return { ok: true, json: async () => ({ id: 'x' }) }; };
  await assert.rejects(ctx.D.run(win, { healthMs: 0 }), /48 MiB/);
  assert.equal(posts.length, 0, 'oversize dump never reaches the daemon');
});

test('result toast never claims a save it cannot know about', () => {
  const ctx = vm.createContext({ console, wsT: (k, a) => k + (a === undefined ? '' : '|' + a) });
  vm.runInContext(read('dashboard-frontend-dump-core.js'), ctx, { filename: 'dashboard-frontend-dump-core.js' });
  vm.runInContext(read('dashboard-frontend-dump.js'), ctx, { filename: 'dashboard-frontend-dump.js' });
  vm.runInContext('this.F = fdumpResult;', ctx);
  assert.equal(ctx.F({ via: 'disk', path: '/Users/me/Downloads/a.zip' }), 'js.fdump.savedas|/Users/me/Downloads/a.zip');
  const long = '/Users/someone/' + 'x'.repeat(80) + '/werkschaft-frontend-dump-20261129-100000.zip';
  const text = ctx.F({ via: 'disk', path: long });
  assert.ok(text.endsWith('werkschaft-frontend-dump-20261129-100000.zip') && text.includes('|…'), text);
  assert.equal(ctx.F({ via: 'blob' }), 'js.fdump.saved');
  assert.equal(ctx.F({ via: 'daemon' }), 'js.fdump.started', 'a desktop echo can only claim the download started');
  assert.equal(ctx.F(undefined), 'js.fdump.started');
});

test('new frontend dump assets stay under the 40,960 byte file limit', () => {
  for (const f of ['dashboard-frontend-capture.js', 'dashboard-frontend-dump-zip.js', 'dashboard-frontend-dump-collect.js', 'dashboard-frontend-dump-core.js', 'dashboard-frontend-dump.js', 'dashboard-lifecycle.js', 'dashboard-shell-host.js', 'dashboard-shell-controls.js']) {
    assert.ok(fs.statSync(path.join(assets, f)).size < 40960, f + ' is ' + fs.statSync(path.join(assets, f)).size + ' bytes');
  }
});

test('shared action copies full paths, guards overlap, gives visible feedback and isolates modifiers', async () => {
  const listeners = {}, copies = [], notices = [], sub = {};
  const win = { navigator: { clipboard: { writeText: async (text) => copies.push(text) } },
    addEventListener: (key, cb) => { listeners[key] = cb; }, WsToast: { show: (text) => notices.push(text) } };
  win.top = win;
  const ctx = load('dashboard-frontend-dump.js', { window: win, root: { hasAttribute: () => true },
    doc: { getElementById: () => ({ querySelector: () => sub }) }, wsT: (key, arg) => key + (arg || '') });
  let finish, runs = 0;
  ctx.WsFrontendDump.run = () => { runs++; return new Promise((resolve) => { finish = resolve; }); };
  const first = ctx.frontendDumpTrigger();
  assert.equal(ctx.frontendDumpTrigger(), first);
  await Promise.resolve();
  const path = '/Downloads/' + 'long/'.repeat(30) + 'dump.zip';
  finish({ via: 'disk', path });
  await first;
  assert.deepEqual(copies, [path]);
  assert.match(sub.textContent, /copied/);
  assert.ok(notices.length >= 2);
  ctx.WsFrontendDump.run = async () => { runs++; return { via: 'blob' }; };
  await ctx.frontendDumpTrigger();
  assert.deepEqual(copies, [path]);
  const before = runs;
  for (const extra of [{ctrlKey:false}, {shiftKey:true}, {altKey:true}, {metaKey:true}, {repeat:true}]) {
    listeners.keydown({ key:'F12', ctrlKey:true, preventDefault() { throw Error('wrong shortcut'); }, ...extra });
  }
  assert.equal(runs, before);
  listeners.keydown({key:'F12', ctrlKey:true, preventDefault() {}});
  await ctx.frontendDumpPending;
  assert.equal(runs, before + 1);
});

for (const scenario of [
  { name: 'native success bypasses rejected page clipboard', native: 'ok', browser: 'reject', order: ['native'], copied: true },
  { name: 'native refusal falls through to browser', native: 'false', browser: 'ok', order: ['native', 'browser'], copied: true },
  { name: 'native rejection falls through to browser', native: 'reject', browser: 'ok', order: ['native', 'browser'], copied: true },
  { name: 'missing native uses browser', browser: 'ok', order: ['browser'], copied: true },
  { name: 'rejected browser uses textarea', browser: 'reject', legacy: true, order: ['browser', 'textarea'], copied: true },
  { name: 'missing browser uses textarea', legacy: true, order: ['textarea'], copied: true },
  { name: 'all refusals retain saved feedback', native: 'false', browser: 'reject', legacy: false, order: ['native', 'browser', 'textarea'], copied: false },
  { name: 'textarea exception retains saved feedback', browser: 'reject', legacy: 'throw', order: ['browser', 'textarea'], copied: false },
]) test('clipboard action: ' + scenario.name, async () => {
  const path = '/Downloads/' + 'untruncated/'.repeat(40) + 'dump.zip';
  const order = [], notices = [], sub = {};
  let removed = false, restored = false, selected = false, area;
  const active = { focus() { restored = true; } };
  const win = { addEventListener() {}, navigator: {}, WsToast: { show: (text) => notices.push(text) } };
  win.top = win;
  function attempt(kind, mode, text) {
    order.push(kind);
    assert.equal(text, path);
    if (mode === 'reject') return Promise.reject(Error('clipboard denied'));
    return Promise.resolve(mode === 'ok');
  }
  if (scenario.native) win.werkschaftDesktop = { copyDumpPath: (text) => attempt('native', scenario.native, text) };
  if (scenario.browser) win.navigator.clipboard = { writeText: (text) => attempt('browser', scenario.browser, text) };
  const doc = {
    activeElement: active,
    getElementById: () => ({ querySelector: () => sub }),
    createElement(tag) {
      assert.equal(tag, 'textarea');
      area = { style: {}, select() { selected = true; }, remove() { removed = true; } };
      return area;
    },
    body: { appendChild(el) { assert.equal(el, area); } },
    execCommand(command) {
      assert.equal(command, 'copy');
      assert.ok(selected);
      order.push('textarea');
      assert.equal(area.value, path);
      if (scenario.legacy === 'throw') throw Error('copy denied');
      return scenario.legacy;
    }
  };
  const ctx = load('dashboard-frontend-dump.js', {
    window: win, doc, root: { hasAttribute: () => true },
    wsT: (key, arg) => key + (arg || ''),
    setTimeout: () => 1, clearTimeout() {}
  });
  ctx.WsFrontendDump.run = async () => ({ via: 'disk', path });
  const result = await ctx.frontendDumpTrigger();
  assert.equal(result.path, path);
  assert.equal(result.copied, scenario.copied);
  assert.deepEqual(order, scenario.order);
  const key = scenario.copied ? 'js.fdump.copied' : 'js.fdump.savedas';
  assert.ok(sub.textContent.startsWith(key), sub.textContent);
  assert.ok(notices.at(-1).startsWith(key));
  assert.ok(!sub.textContent.includes(path), 'long path truncation is display only');
  if (order.includes('textarea')) { assert.ok(removed); assert.ok(restored); }
});

test('board dump relay requires active user activation and a visible current frame', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-frames.js');
  const start = source.indexOf('  window.addEventListener("message",');
  const end = source.indexOf('\n  // A swap', start);
  assert.ok(start >= 0 && end > start);
  for (const activation of [true, false, undefined]) {
    for (const visibility of ['visible', 'hidden', 'next', 'unlaid', 'shell-hidden']) {
      const events = [];
      let handler;
      const frame = {
        hidden: visibility === 'hidden', wbNext: visibility === 'next',
        getAttribute: () => 'key', getClientRects: () => visibility === 'unlaid' ? [] : [{}]
      };
      vm.runInNewContext(source.slice(start, end), {
        window: { addEventListener: (name, fn) => { handler = fn; } },
        navigator: { userActivation: activation === undefined ? undefined : { isActive: activation } },
        docFrame: () => frame, convoFrame: () => false, routerFrame: () => false,
        shHidden: visibility === 'shell-hidden',
        doc: { dispatchEvent: e => events.push(e) },
        KeyboardEvent: function (type, options) { Object.assign(this, { type }, options); }
      });
      handler({ source: {}, data: { wbDoc: 'frontend-dump', docKey: 'key' } });
      assert.equal(events.length, activation !== false && visibility === 'visible' ? 1 : 0,
        String(activation) + '/' + visibility);
      if (events.length) assert.equal(events[0].key, 'F12');
    }
  }
});

// Exercise the classic script in a page-shaped VM; assertions observe mounted
// controls and subscriptions rather than matching implementation source strings.
function tracePage({ feature = true, api, child = false, sysopen = true } = {}) {
  function element() {
    const children = [], selectors = new Map(), attrs = {}, events = {};
    return { children, attrs, hidden: false,
      setAttribute(k, v) { attrs[k] = v; },
      addEventListener(k, fn) { events[k] = fn; },
      click() { events.click?.(); },
      querySelector(k) {
        if (k.startsWith('#')) return children.find(c => c.id === k.slice(1)) || null;
        if (k === '.gn') return null;
        if (!selectors.has(k)) selectors.set(k, { textContent: '' });
        return selectors.get(k);
      },
      insertBefore(e) { children.push(e); }, appendChild(e) { children.push(e); },
    };
  }
  const card = element(), slot = element(), events = {};
  const win = { WsDesktopCaps: { has: () => feature }, werkschaftDesktop: { traceCapture: api },
    addEventListener(k, fn) { events[k] = fn; } };
  win.top = child ? {} : win;
  const ctx = vm.createContext({ window: win, WsFrontendDump: {},
    doc: { createElement: element, getElementById: id => id === 'slot-bot-left' ? slot : null },
    root: { hasAttribute: () => sysopen },
    gmenu: { querySelector: () => card }, wsT: (key, arg) => key + (arg ? ':' + arg : ''),
  });
  vm.runInContext(read('dashboard-frontend-dump.js'), ctx);
  ctx.traceMenuMount();
  return { ctx, win, card, slot, events, menu: () => card.children.find(c => c.id === 'trace-open'),
    rec: () => slot.children.find(c => c.id === 'trace-rec') };
}
const traceFlush = async () => {
  // Drain the fixed promise chain used by state/toggle delivery, without a timer.
  for (let i = 0; i < 8; i++) await Promise.resolve();
};

test('trace UI does nothing in browsers, missing features/methods and child dashboards', async () => {
  let calls = 0;
  const api = { state() { calls++; }, toggle() { calls++; }, onChange() { calls++; return () => {}; } };
  for (const options of [{ api: undefined }, { api, feature: false }, { api, child: true },
    ...['state', 'toggle', 'onChange'].map(k => ({ api: { ...api, [k]: undefined } }))]) {
    const p = tracePage(options);
    await traceFlush();
    p.ctx.traceToggle();
    assert.equal(p.menu(), undefined);
    assert.equal(p.rec(), undefined);
  }
  assert.equal(calls, 0);
});

test('trace controls keep event revisions ahead of stale reads, block busy actions and teardown late replies', async () => {
  let event, readResolve, toggleResolve, toggles = 0, subscriptions = 0, offs = 0;
  const api = {
    state: () => new Promise(r => { readResolve = r; }),
    toggle: () => { toggles++; return new Promise(r => { toggleResolve = r; }); },
    onChange(fn) { event = fn; subscriptions++; return () => { offs++; }; },
  };
  const p = tracePage({ api });
  await traceFlush();
  assert.equal(subscriptions, 1);
  p.ctx.traceMenuMount();
  assert.equal(subscriptions, 1);
  event({ phase: 'recording', revision: 4 });
  readResolve({ phase: 'idle', revision: 1 });
  await traceFlush();
  assert.equal(p.rec().hidden, false);
  assert.equal(p.menu().attrs['data-trace-phase'], 'recording');
  for (const bad of [null, {}, { phase: 'unknown', revision: 10 }, { phase: 'idle', revision: NaN },
    { phase: 'idle', revision: 3 }, { phase: 'idle', revision: 4 }]) event(bad);
  assert.equal(p.rec().hidden, false);
  p.rec().click(); p.menu().click(); await traceFlush();
  assert.equal(toggles, 1, 'visible recording control stops through the bridge exactly once');
  event({ phase: 'stopping', revision: 5 });
  assert.equal(p.menu().attrs['aria-disabled'], 'true');
  assert.equal(p.rec().attrs['aria-disabled'], 'true');
  p.rec().click(); p.menu().click();
  await traceFlush(); assert.equal(toggles, 1);
  toggleResolve({ phase: 'idle', revision: 6, outcome: 'saved', fileName: 'trace.pftrace' });
  await traceFlush();
  assert.equal(p.rec().hidden, true);
  assert.match(p.menu().querySelector('.gs').textContent, /trace.pftrace/);
  event({ phase: 'starting', revision: 7 });
  p.menu().click(); await traceFlush(); assert.equal(toggles, 1);
  p.events.pagehide();
  assert.equal(offs, 1);
  event({ phase: 'recording', revision: 99 });
  assert.equal(p.menu().attrs['data-trace-phase'], 'starting');
  p.ctx.traceToggle(); await traceFlush(); assert.equal(toggles, 1);
  p.events.pageshow({ persisted: true }); await traceFlush();
  assert.equal(subscriptions, 2);
  p.events.pagehide(); readResolve({ phase: 'idle', revision: 100 });
  await traceFlush();
  assert.equal(p.menu().attrs['data-trace-phase'], 'starting');
});

test('trace recording status mounts without opening the system menu', async () => {
  let event;
  const p = tracePage({ sysopen: false, api: {
    state: async () => ({ phase: 'idle', revision: 0 }), toggle() {},
    onChange(fn) { event = fn; return () => {}; },
  } });
  await traceFlush();
  assert.equal(p.menu(), undefined);
  assert.equal(p.rec().hidden, true);
  event({ phase: 'recording', revision: 1 });
  assert.equal(p.rec().hidden, false);
  assert.equal(p.rec().attrs['aria-label'], 'js.trace.stop');
});

function loadCaptureWithObserver(opts = {}) {
  const obsCalls = [];
  let deliver = null;
  function FakePerformanceObserver(cb) {
    deliver = (entries) => cb({ getEntries: () => entries });
    this.observe = (cfg) => {
      obsCalls.push(cfg);
      if (opts.throwObserve) throw new Error('unsupported');
    };
  }
  const win = {
    console: { error() {}, warn() {} },
    location: { href: 'http://127.0.0.1:29417/s/secret-rid/' },
    performance: { now: () => 7, timeOrigin: opts.timeOrigin !== undefined ? opts.timeOrigin : 1700000000000 },
    addEventListener() {},
    URL,
    PerformanceObserver: opts.noObserver ? undefined : FakePerformanceObserver,
  };
  win.window = win;
  const document = { visibilityState: 'visible', hasFocus: () => true, addEventListener() {} };
  const ctx = vm.createContext(Object.assign(win, { document, WeakMap }));
  vm.runInContext(read('dashboard-frontend-capture.js'), ctx);
  return { win, obsCalls, deliver: (entries) => deliver && deliver(entries) };
}

test('resourceRing: OR-union filter, fixed schema, redaction, O(1) circular cap 128, and clear', () => {
  const { win, obsCalls, deliver } = loadCaptureWithObserver({ timeOrigin: 10000 });
  assert.deepEqual(JSON.parse(JSON.stringify(obsCalls)), [{ type: 'resource', buffered: true }]);
  const beforeMain = win.WsFrontendLog.snapshot().total;
  const hex = 'abcdef0123456789abcdef0123456789abcdef01';
  const longPath = '/s/r1/board/topics/' + 'z'.repeat(240);
  deliver([
    // Branch (a): matching /s/{session}/(board/topics|topic|history|fragment) even when fast 200
    { entryType: 'resource', name: 'http://127.0.0.1:29417/s/reply-secret-1/board/topics?name=private-slug&token=TOK#h', responseStatus: 200, duration: 5.24, startTime: 120.4, transferSize: 512, initiatorType: 'fetch' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/s/reply-secret-2/topic?name=slug2', responseStatus: 200, duration: 3, startTime: 130, transferSize: 100, initiatorType: 'fetch' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/s/reply-secret-3/history', responseStatus: 200, duration: 4, startTime: 140, transferSize: 200, initiatorType: 'fetch' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/s/reply-secret-4/fragment?k=v', responseStatus: 200, duration: 6, startTime: 150, transferSize: 300, initiatorType: 'fetch' },
    // Branch (b): status >= 400 or aborted (responseStatus === 0 on non-omitted scheme with 0 bytes)
    { entryType: 'resource', name: 'http://127.0.0.1:29417/api/blob/' + hex + '?secret=S', responseStatus: 404, duration: 10, startTime: 160, transferSize: 0, initiatorType: 'img' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/api/cancel', responseStatus: 0, duration: 8, startTime: 170, transferSize: 0, initiatorType: 'fetch' },
    // Slow data: entry exercises omitted-scheme redaction via duration >= 200ms
    { entryType: 'resource', name: 'data:image/png;base64,SECRETBODY', responseStatus: 0, duration: 200, startTime: 175, transferSize: 0, initiatorType: 'img' },
    // Fast omitted schemes (data:, blob:), undefined responseStatus, and opaque byte-bearing responseStatus=0 are NOT aborted
    { entryType: 'resource', name: 'data:image/png;base64,FASTSECRET', responseStatus: 0, duration: 1, startTime: 176, transferSize: 0, initiatorType: 'img' },
    { entryType: 'resource', name: 'blob:http://127.0.0.1:29417/uuid-secret', responseStatus: 0, duration: 1, startTime: 177, transferSize: 0, initiatorType: 'img' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/static/opaque.js', responseStatus: 0, duration: 5, startTime: 178, transferSize: 128, initiatorType: 'script' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/static/no-status.js', duration: 5, startTime: 179, transferSize: 0, initiatorType: 'script' },
    // Branch (c): duration >= 200ms on non-matching fast-200-excluded path
    { entryType: 'resource', name: 'http://127.0.0.1:29417/static/slow.js?v=1', responseStatus: 200, duration: 200, startTime: 180, transferSize: 4096, initiatorType: 'script' },
    // Trailing-slash-free session URL (e.g. iframe src /s/<reply-id>?frame=1) redacts reply id
    { entryType: 'resource', name: 'http://127.0.0.1:29417/s/reply-secret-noslash?frame=1', responseStatus: 404, duration: 10, startTime: 185, transferSize: 0, initiatorType: 'iframe' },
    // Long path clip to 200 chars
    { entryType: 'resource', name: 'http://127.0.0.1:29417' + longPath, responseStatus: 200, duration: 1, startTime: 190, transferSize: 1, initiatorType: 'fetch' },
    // Excluded: fast 200 non-matching path (including /board/topics-other suffix)
    { entryType: 'resource', name: 'http://127.0.0.1:29417/static/fast.js', responseStatus: 200, duration: 199.9, startTime: 195, transferSize: 50, initiatorType: 'script' },
    { entryType: 'resource', name: 'http://127.0.0.1:29417/s/reply-secret-5/board/topics-other', responseStatus: 200, duration: 12, startTime: 196, transferSize: 50, initiatorType: 'fetch' },
    // Non-resource entry ignored
    { entryType: 'longtask', name: 'self', duration: 500, startTime: 199 },
  ]);
  const snap = win.WsFrontendLog.resourceSnapshot();
  assert.equal(snap.cap, 128);
  assert.equal(snap.total, 10);
  assert.equal(snap.dropped, 0);
  assert.equal(snap.entries.length, 10);
  assert.equal(win.WsFrontendLog.snapshot().total, beforeMain, 'resource entries never enter WsFrontendLog 500-entry ring');
  for (const e of snap.entries) {
    assert.deepEqual(Object.keys(e).sort(), ['durationMs', 'initiatorType', 'path', 'status', 't', 'transferSize']);
    assert.ok(!/[?#]/.test(e.path), 'no query or hash: ' + e.path);
    assert.ok(!e.path.includes('reply-secret'), 'session id redacted: ' + e.path);
    assert.ok(!e.path.includes('private-slug') && !e.path.includes('SECRET'), 'secrets redacted: ' + e.path);
    assert.ok(!e.path.includes(hex), 'hex redacted: ' + e.path);
    assert.ok(e.path.length <= 200, 'path clipped <= 200: ' + e.path.length);
  }
  assert.deepEqual(JSON.parse(JSON.stringify(snap.entries[0])), {
    t: 10120, path: '/s/{session}/board/topics', status: 200, durationMs: 5.2, transferSize: 512, initiatorType: 'fetch',
  });
  assert.equal(snap.entries[1].path, '/s/{session}/topic');
  assert.equal(snap.entries[2].path, '/s/{session}/history');
  assert.equal(snap.entries[3].path, '/s/{session}/fragment');
  assert.equal(snap.entries[4].path, '/api/blob/[hex]');
  assert.equal(snap.entries[5].status, 0);
  assert.equal(snap.entries[6].path, 'data:{omitted}');
  assert.equal(snap.entries[7].path, '/static/slow.js');
  assert.equal(snap.entries[7].durationMs, 200);
  assert.equal(snap.entries[8].path, '/s/{session}');
  assert.equal(snap.entries[9].path.length, 200);

  // Circular eviction beyond RES_CAP = 128
  win.WsFrontendLog.clear();
  assert.deepEqual(JSON.parse(JSON.stringify(win.WsFrontendLog.resourceSnapshot())), { cap: 128, total: 0, dropped: 0, entries: [] });
  deliver(Array.from({ length: 160 }, (_, i) => ({
    entryType: 'resource', name: 'http://127.0.0.1:29417/api/r/' + i, responseStatus: 500, duration: 1, startTime: i, transferSize: i, initiatorType: 'fetch',
  })));
  const full = win.WsFrontendLog.resourceSnapshot();
  assert.equal(full.cap, 128);
  assert.equal(full.total, 160);
  assert.equal(full.dropped, 32);
  assert.equal(full.entries.length, 128);
  assert.equal(full.entries[0].path, '/api/r/32', 'oldest retained entry');
  assert.equal(full.entries[127].path, '/api/r/159', 'newest retained entry');

  // Unsupported/throwing observer fails silently
  assert.equal(loadCaptureWithObserver({ noObserver: true }).win.WsFrontendLog.resourceSnapshot().entries.length, 0);
  assert.equal(loadCaptureWithObserver({ throwObserve: true }).win.WsFrontendLog.resourceSnapshot().entries.length, 0);
});

test('collectAll: shell-only /api/self/latency-log fetch, fail-open statuses, WsJank-absent attachment, and opt-out', async () => {
  const C = collectCtx().C;
  const fixedNow = () => new Date('2027-01-02T05:00:00.000Z');
  function setup(fetchImpl, extra = {}) {
    const calls = [], frameCalls = [];
    const frameWin = fakeWindow();
    frameWin.fetch = async (url) => { frameCalls.push(url); return { ok: true, status: 200, json: async () => ({}) }; };
    frameWin.WsFrontendLog = {
      snapshot: () => ({ cap: 500, total: 0, dropped: 0, entries: [] }),
      resourceSnapshot: () => ({ cap: 128, total: 1, dropped: 0, entries: [{ t: 1, path: '/s/{session}/board/topics', status: 200, durationMs: 12, transferSize: 50, initiatorType: 'fetch' }] }),
    };
    const frameEl = el('iframe', { className: 'sframe on', attributes: [{ name: 'src', value: '/s/r1' }], getAttribute: () => '/s/r1', contentWindow: frameWin });
    const shell = fakeWindow({ frames: [frameEl] });
    shell.AbortController = AbortController;
    shell.fetch = async (url, init) => {
      calls.push({ url, init });
      if (url === '/health') return { ok: true, status: 200, text: async () => 'ok' };
      return fetchImpl(url, init);
    };
    if (extra.withJank) shell.WsJank = { formatJSON: () => JSON.stringify({ schema: 'wsdashboard.jank.v1', stalls: [], serverLatency: { status: 'not_fetched', entries: [] } }) };
    if (extra.withResRing) shell.WsFrontendLog.resourceSnapshot = () => ({ cap: 128, total: 0, dropped: 0, entries: [] });
    return { shell, calls, frameCalls };
  }

  // 200 OK with WsJank present + resourceRing exported on shell and frame0
  {
    const { shell, calls, frameCalls } = setup(async () => ({
      ok: true, status: 200,
      json: async () => ({
        threshold_ms: 400, capacity: 10,
        entries: [{ route: '/s/{session}/board/topics?token=TOKSECRET', method: 'GET', status: 200, duration_ms: 512, completed_at: '2027-01-02T04:59:59.000Z', completed_at_ms: 1700000000000, session_label: 'demo', phases: { read: 12.345, __proto__: 99 }, extra: 'DROPME' }],
      }),
    }), { withJank: true, withResRing: true });
    const res = await C.collectAll(shell, { now: fixedNow });
    const perf = JSON.parse(res.files.find((f) => f.name === 'performance.json').data);
    const latCall = calls.find((c) => c.url === '/api/self/latency-log');
    assert.ok(latCall, 'fetched /api/self/latency-log');
    assert.equal(calls.filter((c) => c.url === '/api/self/latency-log').length, 1, 'fetched once');
    assert.equal(frameCalls.length, 0, 'never fetched from iframes');
    assert.equal(latCall.init.method, 'GET');
    assert.equal(latCall.init.credentials, 'same-origin');
    assert.equal(latCall.init.cache, 'no-store');
    assert.equal(latCall.init.headers.Accept, 'application/json');
    assert.ok(latCall.init.signal, 'passes AbortSignal');
    assert.equal(perf.shell.serverLatency.status, 'ok');
    assert.equal(perf.shell.serverLatency.httpStatus, 200);
    assert.equal(perf.shell.serverLatency.thresholdMs, 400);
    assert.equal(perf.shell.serverLatency.capacity, 10);
    assert.equal(perf.shell.serverLatency.fetchedAt, '2027-01-02T05:00:00.000Z');
    assert.equal(perf.shell.serverLatency.entries.length, 1);
    assert.equal(perf.shell.serverLatency.entries[0].durationMs, 512);
    assert.deepEqual(perf.shell.serverLatency.entries[0].phases, { read: 12.35 });
    assert.ok(!JSON.stringify(perf).includes('TOKSECRET') && !JSON.stringify(perf).includes('DROPME'));
    assert.deepEqual(perf.shell.jank.serverLatency, perf.shell.serverLatency);
    assert.equal(perf.shell.resourceRing.cap, 128);
    assert.equal(perf.frames[0].data.resourceRing.cap, 128);
    assert.equal(perf.frames[0].data.resourceRing.entries[0].path, '/s/{session}/board/topics');
  }

  // WsJank absent: still attaches perf.shell.serverLatency
  {
    const { shell } = setup(async () => ({ ok: true, status: 200, json: async () => ({ threshold_ms: 400, capacity: 10, entries: [] }) }));
    const res = await C.collectAll(shell, { now: fixedNow });
    const perf = JSON.parse(res.files.find((f) => f.name === 'performance.json').data);
    assert.equal(perf.shell.jank, null);
    assert.equal(perf.shell.serverLatency.status, 'ok');
    assert.deepEqual(perf.shell.serverLatency.entries, []);
  }

  // 404 -> unsupported, 403 -> forbidden, 500 -> error, invalid JSON -> error
  for (const [resp, want] of [
    [{ ok: false, status: 404, statusText: 'Not Found' }, { status: 'unsupported', httpStatus: 404, entries: [] }],
    [{ ok: false, status: 403, statusText: 'Forbidden' }, { status: 'forbidden', httpStatus: 403, error: 'forbidden', entries: [] }],
    [{ ok: false, status: 500, statusText: 'Boom' }, { status: 'error', httpStatus: 500, error: 'Boom', entries: [] }],
    [{ ok: true, status: 200, json: async () => { throw new SyntaxError('bad'); } }, { status: 'error', httpStatus: 200, error: 'invalid response', entries: [] }],
  ]) {
    const { shell } = setup(async () => resp);
    const res = await C.collectAll(shell, { healthMs: 0, fetchServerLatency: true });
    const perf = JSON.parse(res.files.find((f) => f.name === 'performance.json').data);
    assert.deepEqual(perf.shell.serverLatency, want);
  }

  // Timeout fail-open (aborts signal and resolves without rejecting collectAll)
  {
    let aborted = false;
    const { shell } = setup(async (_u, init) => new Promise((_res, rej) => {
      init.signal.addEventListener('abort', () => { aborted = true; rej(Object.assign(new Error('aborted'), { name: 'AbortError' })); });
    }));
    const res = await C.collectAll(shell, { healthMs: 0, fetchServerLatency: true, serverLatencyMs: shortTimeoutMs(30) });
    const perf = JSON.parse(res.files.find((f) => f.name === 'performance.json').data);
    assert.equal(aborted, true);
    assert.deepEqual(perf.shell.serverLatency, { status: 'timeout', httpStatus: 0, error: 'timeout', entries: [] });
  }

  // Network error fail-open
  {
    const { shell } = setup(async () => { throw new TypeError('offline'); });
    const res = await C.collectAll(shell, { healthMs: 0, fetchServerLatency: true });
    const perf = JSON.parse(res.files.find((f) => f.name === 'performance.json').data);
    assert.equal(perf.shell.serverLatency.status, 'error');
    assert.equal(perf.shell.serverLatency.httpStatus, 0);
    assert.match(perf.shell.serverLatency.error, /offline/);
  }

  // Offline-test opt-out: healthMs: 0 and fetchServerLatency: false skip fetch and leave perf.shell.jank untouched
  for (const opts of [{ healthMs: 0 }, { fetchServerLatency: false }]) {
    const { shell, calls } = setup(async () => { throw new Error('must not fetch'); }, { withJank: true });
    const res = await C.collectAll(shell, opts);
    const perf = JSON.parse(res.files.find((f) => f.name === 'performance.json').data);
    assert.equal(calls.filter((c) => c.url === '/api/self/latency-log').length, 0);
    assert.equal(perf.shell.serverLatency, undefined);
    assert.equal(perf.shell.jank.serverLatency.status, 'not_fetched');
  }
});

test('topic_hydration.stubMiss: attaches valid privacy-safe ring and ignores malformed payloads', () => {
  const C = collectCtx().C;
  const win = fakeWindow({ topics: [] });
  win.WsBoardStubAvailability = () => ({
    unavailable: 1,
    flags: [],
    stubMiss: {
      cap: 64, total: 1, dropped: 0,
      entries: [{ t: 123, reason: 'hash_mismatch', httpStatus: 200, hashMatched: false, retryCount: 1, failed: false, topic: 'PRIVATE_SLUG', dataTh: 'PRIVATE_HASH' }],
    },
  });
  const th = C.docSnapshot(win, false).topic_hydration;
  assert.deepEqual(JSON.parse(JSON.stringify(th.stubMiss)), {
    cap: 64, total: 1, dropped: 0,
    entries: [{ t: 123, reason: 'hash_mismatch', httpStatus: 200, hashMatched: false, retryCount: 1, failed: false }],
  });
  assert.doesNotMatch(JSON.stringify(th), /PRIVATE_SLUG|PRIVATE_HASH|dataTh/);

  win.WsBoardStubAvailability = () => ({ unavailable: 0, flags: [], stubMiss: { cap: 64, entries: 'bad' } });
  assert.equal(C.docSnapshot(win, false).topic_hydration.stubMiss, undefined);
});
