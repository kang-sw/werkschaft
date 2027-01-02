// Run by TestFrontendDumpBrowser against a disposable fixture daemon whose Downloads folder is a
// temp dir (argv[3]). Clicks Diagnostics -> Frontend dump in headless Chromium and validates the
// zip: shell and iframe DOM, early-captured console errors and failed resources, resource
// timings, redacted storage. Flows: the daemon disk save (POST ?save=1 -> 200, zip on disk, honest
// toast, no browser download), and with the save declined (404) the blob download and the
// desktop-webview daemon echo (never a blob: URL). SHOTS, when set, receives screenshots.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, downloads] = process.argv.slice(2);
assert.ok(downloads, 'usage: frontend-dump.browser.cjs <base> <downloads dir the daemon saves into>');
const SAVE_ROUTE = /\/api\/frontend-dump\?save=1/;
const declineSave = (r) => r.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
const shots = process.env.SHOTS || '';
const SECRET = 'TOPSECRETVALUE';

function parseZip(buf) {
  const eocd = buf.length - 22;
  assert.equal(buf.readUInt32LE(eocd), 0x06054b50, 'EOCD signature (not a valid zip)');
  const n = buf.readUInt16LE(eocd + 10), cdOff = buf.readUInt32LE(eocd + 16);
  const out = {};
  let p = cdOff;
  for (let i = 0; i < n; i++) {
    assert.equal(buf.readUInt32LE(p), 0x02014b50);
    const method = buf.readUInt16LE(p + 10), crc = buf.readUInt32LE(p + 16), csize = buf.readUInt32LE(p + 20), nlen = buf.readUInt16LE(p + 28);
    const lho = buf.readUInt32LE(p + 42), name = buf.slice(p + 46, p + 46 + nlen).toString('utf8');
    const start = lho + 30 + buf.readUInt16LE(lho + 26) + buf.readUInt16LE(lho + 28);
    const body = buf.slice(start, start + csize);
    const data = method === 8 ? zlib.inflateRawSync(body) : body;
    if (zlib.crc32) assert.equal(zlib.crc32(data), crc, name + ' crc');
    out[name] = data.toString('utf8');
    p += 46 + nlen;
  }
  return out;
}

async function openGear(page) {
  await page.locator('#gear').click();
  await page.locator('#gmenu').waitFor({ state: 'visible' });
}

async function prepare(page, errors) {
  applyDefaultTimeouts(page);
  page.on('pageerror', (e) => { if (!/E2E (rejection|uncaught) marker/.test(e.message)) errors.push(e.message); });
  await page.goto(base + '/s/livesession');
  await page.waitForFunction(() => { const f = document.querySelector('#frames iframe.on'); try { return f && f.contentDocument && f.contentDocument.readyState === 'complete' && f.contentDocument.querySelector('#convo, #r-board, .topic, body'); } catch (e) { return false; } });
  const frame = page.frames().find((f) => f !== page.mainFrame() && f.url().includes('/s/livesession'));
  assert.ok(frame, 'session iframe is present');
  // Errors the dump must have captured before it was ever opened.
  await page.evaluate((secret) => {
    console.error('E2E shell error marker', { n: 1 });
    localStorage.setItem('e2e-theme', 'dark');
    localStorage.setItem('e2e-auth-token', secret);
    localStorage.setItem('e2e-json', JSON.stringify({ ok: 1, api_key: secret }));
    document.cookie = 'e2e_cookie=' + secret + '; path=/';
  }, SECRET);
  await frame.evaluate(() => {
    // Keep this diagnostic fixture outside the board's live update region.
    const sec = document.createElement('section');
    sec.className = 'topic';
    Object.assign(sec.dataset, {topic:'dump-private-slug', th:'dump-private-rev', wbVirtual:'1', wbStub:'1', wbStubFailed:'1'});
    sec.textContent = 'dump-private-text';
    sec.style.minHeight = '416px';
    document.body.appendChild(sec);
    console.error('E2E frame error marker');
    const img = document.createElement('img');
    img.src = '/s/e2e-missing-asset.png?token=SECRETQUERY';
    document.body.appendChild(img);
    Promise.reject(new Error('E2E rejection marker'));
    setTimeout(() => { throw new Error('E2E uncaught marker'); }, 0);
  });
  await frame.waitForFunction(() => {
    const entries = window.WsFrontendLog.snapshot().entries;
    return entries.some(e => e.kind === 'resource-error' && e.url?.includes('e2e-missing-asset')) &&
      entries.some(e => e.kind === 'unhandledrejection' && e.msg.includes('E2E rejection marker')) &&
      entries.some(e => e.kind === 'error' && e.msg.includes('E2E uncaught marker'));
  });
  return frame;
}

function validate(files, label) {
  const names = Object.keys(files);
  for (const n of ['summary.json', 'console.json', 'frames.json', 'performance.json', 'styles-and-assets.json', 'storage.json', 'dom/shell.html']) assert.ok(names.includes(n), label + ': ' + n + ' missing (' + names + ')');
  const frameDom = names.filter((n) => /^dom\/frame-\d+-[A-Za-z0-9_-]+\.html$/.test(n));
  assert.ok(frameDom.length >= 1, label + ': iframe DOM present');
  assert.ok(files['dom/shell.html'].includes('id="gear"') && files['dom/shell.html'].includes('id="frames"'), 'shell DOM has the gear and frame host');
  assert.ok(files[frameDom[0]].includes('<html') && files[frameDom[0]].length > 500, 'frame DOM is real markup');
  const all = Object.values(files).join('\n');
  for (const leaked of [SECRET, 'SECRETQUERY']) assert.ok(!all.includes(leaked), label + ': ' + leaked + ' leaked into the dump');
  const summary = JSON.parse(files['summary.json']);
  assert.equal(summary.schema, 'werkschaft.frontend-dump.v1');
  assert.ok(summary.health && summary.health.ok === true, label + ': /health probe ok ' + JSON.stringify(summary.health));
  assert.ok(summary.counts.frames >= 1 && summary.counts.framesInspected >= 1);
  assert.ok(summary.env.userAgent && summary.env.devicePixelRatio, 'env metadata present');
  const cons = JSON.parse(files['console.json']);
  const shellMsgs = cons.shell.entries.map((e) => e.msg || '').join('\n');
  assert.ok(shellMsgs.includes('E2E shell error marker'), 'shell console.error captured');
  const frameEntries = cons.frames.flatMap((f) => (f.data && f.data.entries) || []);
  const kinds = frameEntries.map((e) => e.kind);
  assert.ok(frameEntries.some((e) => (e.msg || '').includes('E2E frame error marker')), 'frame console.error captured');
  assert.ok(kinds.includes('resource-error') && frameEntries.some((e) => e.kind === 'resource-error' && (e.url || '').includes('e2e-missing-asset.png')), 'failed image load captured as resource-error');
  assert.ok(frameEntries.some((e) => e.kind === 'unhandledrejection' && e.msg.includes('E2E rejection marker')), 'unhandled rejection captured');
  assert.ok(frameEntries.some((e) => e.kind === 'error' && e.msg.includes('E2E uncaught marker')), 'uncaught error captured');
  const perf = JSON.parse(files['performance.json']);
  assert.ok(perf.shell.resources.total > 0 && perf.shell.navigation.length === 1, 'shell resource/navigation timings');
  assert.ok(perf.frames.length >= 1 && perf.frames[0].data.resources.entries.some((r) => r.name.includes('e2e-missing-asset') && (r.status === 404 || r.suspect)), 'frame resource timings include the failed asset');
  for (const [rlabel, ring] of [['shell', perf.shell.resourceRing], ['frame0', perf.frames[0].data.resourceRing]]) {
    assert.ok(ring && ring.cap === 128 && typeof ring.total === 'number' && typeof ring.dropped === 'number' && Array.isArray(ring.entries), label + ': ' + rlabel + ' resourceRing shape');
    assert.ok(ring.entries.length <= 128, label + ': ' + rlabel + ' resourceRing bounded at 128');
    for (const e of ring.entries) {
      assert.deepEqual(Object.keys(e).sort(), ['durationMs', 'initiatorType', 'path', 'status', 't', 'transferSize'], label + ': ' + rlabel + ' resourceRing entry schema');
      assert.ok(typeof e.path === 'string' && !/[?#]/.test(e.path) && !/[0-9a-fA-F]{32,}/.test(e.path), label + ': ' + rlabel + ' resourceRing normalized privacy-safe path: ' + e.path);
      assert.ok(!/\/s\/livesession\//.test(e.path), label + ': ' + rlabel + ' resourceRing redacts session reply id: ' + e.path);
    }
  }
  assert.ok(perf.frames[0].data.resourceRing.entries.some((e) => e.path.includes('e2e-missing-asset') && (e.status === 404 || e.status === 0)), label + ': frame0 resourceRing captured failed asset');
  const srvLat = perf.shell.serverLatency;
  assert.ok(srvLat && typeof srvLat === 'object', label + ': shell serverLatency present');
  assert.notEqual(srvLat.status, 'not_fetched', label + ': shell serverLatency was fetched');
  assert.ok(['ok', 'unsupported', 'forbidden', 'timeout', 'error'].includes(srvLat.status), label + ': shell serverLatency valid status: ' + srvLat.status);
  assert.ok(Array.isArray(srvLat.entries), label + ': shell serverLatency entries array');
  if (perf.shell.jank && typeof perf.shell.jank === 'object') {
    assert.deepEqual(perf.shell.jank.serverLatency, srvLat, label + ': jank.serverLatency matches shell.serverLatency');
  }
  const frames = JSON.parse(files['frames.json']);
  const {counts, keyElements, topic_hydration: topics} = frames.frames[0].inner;
  const selector = 'section.topic[data-topic]';
  assert.ok(keyElements[selector].found && counts[selector] >= 1);
  assert.equal(topics.total, counts[selector]);
  assert.equal(typeof topics.unavailable, 'number', 'live frame exposes its read-only probe');
  assert.ok(topics.samples.length <= 32 && topics.samples.some(s => s.stub && s.virtual && !s.paused && s.rect && s.style));
  assert.doesNotMatch(JSON.stringify(topics), /dump-private-|data-topic|data-th|attrs/);
  if (topics.stubMiss !== undefined) {
    assert.ok(topics.stubMiss && topics.stubMiss.cap === 64 && typeof topics.stubMiss.total === 'number' && typeof topics.stubMiss.dropped === 'number' && Array.isArray(topics.stubMiss.entries), label + ': topic_hydration.stubMiss shape');
    assert.ok(topics.stubMiss.entries.length <= 64, label + ': topic_hydration.stubMiss bounded at 64');
    for (const e of topics.stubMiss.entries) {
      assert.deepEqual(Object.keys(e).sort(), ['failed', 'hashMatched', 'httpStatus', 'reason', 'retryCount', 't'], label + ': stubMiss entry schema');
    }
  }
  assert.ok(frames.shell.topic_hydration);
  assert.ok(frames.cache && frames.cache.cacheLimit >= 1 && frames.cache.lruOldestFirst.length >= 1, 'shell iframe cache snapshot');
  assert.ok(frames.frames[0].inner.doc.readyState && frames.frames[0].inner.keyElements['#composer'] !== undefined, 'frame inner inspection');
  assert.ok(frames.shell.keyElements['#gear'].found && frames.shell.keyElements['#frames'].found, 'shell key element rects');
  // Companion shell selectors (Phase 3): the stale #companion-stage entry is
  // gone; .ws-companion and #rail-companion-slot resolve as key elements.
  // Their found flags are asserted true on the mounted-stage fixture in
  // companion-recovery.browser.cjs; this fixture never mounts a stage, so
  // here they must at least resolve to well-formed entries.
  assert.equal(frames.shell.keyElements['#companion-stage'], undefined, label + ': stale #companion-stage selector removed');
  for (const sel of ['.ws-companion', '#rail-companion-slot']) {
    const entry = frames.shell.keyElements[sel];
    assert.ok(entry && typeof entry.found === 'boolean', label + ': shell keyElements resolves ' + sel + ' to an entry');
  }
  const companion = summary.companion;
  if (companion !== null && companion !== undefined) {
    assert.ok(typeof companion === 'object' && !companion.error, label + ': companion snapshot is present, not the unavailable marker');
    assert.deepEqual(Object.keys(companion).sort(), ['conductor', 'diagnostics', 'history', 'rig', 'stage', 'status', 'updateActive'], label + ': companion snapshot is the closed whitelist shape');
    assert.ok(Buffer.byteLength(JSON.stringify({ companion }, null, 1), 'utf8') < 10000, label + ': companion snapshot under the 10 KB budget');
    assert.ok(!JSON.stringify(companion).includes('ws-companion-clip/v2'), label + ': raw v2 schema string never reaches the dump (mapped to clip-v2)');
    if (companion.rig && companion.rig.mixer) assert.ok(companion.rig.mixer.schema === null || companion.rig.mixer.schema === 'clip-v2', label + ': rig.mixer.schema is null or the mapped clip-v2');
    if (Array.isArray(companion.history)) assert.ok(companion.history.length <= 16, label + ': companion history bounded at 16 entries');
    if (companion.stage && typeof companion.stage.mixerSeq === 'number') assert.ok(Number.isSafeInteger(companion.stage.mixerSeq) && companion.stage.mixerSeq >= 0, label + ': stage.mixerSeq is a safe count');
    if (companion.conductor && typeof companion.conductor.generationId === 'number') assert.ok(Number.isSafeInteger(companion.conductor.generationId) && companion.conductor.generationId >= 0, label + ': conductor.generationId is a safe count');
  }
  const storage = JSON.parse(files['storage.json']);
  assert.equal(storage.localStorage.items['e2e-theme'].value, 'dark');
  assert.match(storage.localStorage.items['e2e-auth-token'].value, /redacted/);
  assert.ok(storage.cookies.names.includes('e2e_cookie'), 'cookie names only');
  const assetsJson = JSON.parse(files['styles-and-assets.json']);
  assert.ok(assetsJson.shell.scripts.length > 0 && assetsJson.shell.stylesheets.length > 0 && assetsJson.shell.rootVars.count > 10, 'script/stylesheet/custom property inventory');
  assert.deepEqual(summary.failedSections.filter((s) => !/^(frame\.\d+\.|perf)/.test(s.section)), [], 'no unexpected section failures');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-fdump-'));
  try {
    // ---- plain browser tab, daemon disk save: POST ?save=1 writes the zip to Downloads ----
    const errors = [];
    const ctx = await browser.newContext({ viewport: { width: 1500, height: 900 }, locale: 'en-US', acceptDownloads: true });
    await ctx.addInitScript(() => { const orig = URL.createObjectURL; URL.createObjectURL = function () { window.__blobUsed = true; return orig.apply(this, arguments); }; });
    await ctx.addInitScript(() => {
      window.dumpCopies = [];
      Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text) => window.dumpCopies.push(text) }, configurable: true });
    });
    const page = await ctx.newPage();
    const posts = [], downloadEvents = [];
    page.on('request', (r) => { if (r.method() === 'POST' && r.url().includes('/api/frontend-dump')) posts.push(r.url()); });
    page.on('download', (d) => downloadEvents.push(d.url()));
    assert.ok(!fs.existsSync(downloads) || fs.readdirSync(downloads).length === 0, 'the temp Downloads folder starts empty');
    await prepare(page, errors);
    await openGear(page);
    const jank = page.locator('#jank-open'), btn = page.locator('#fdump-open');
    assert.equal(await btn.count(), 1, 'Frontend dump button mounted');
    const order = await page.evaluate(() => { const j = document.getElementById('jank-open'), d = document.getElementById('fdump-open'); return j.nextElementSibling === d; });
    assert.ok(order, 'dump button sits directly under the UI stall log');
    assert.match((await btn.innerText()).replace(/\s+/g, ' '), /Frontend dump/);
    const before = await page.locator('#gmenu .gmenu').first().boundingBox();
    const rowBefore = await btn.boundingBox();
    const jankBox = await jank.boundingBox();
    assert.ok(Math.abs(rowBefore.width - jankBox.width) < 1 && Math.abs(rowBefore.x - jankBox.x) < 1, 'row spans the same width as its neighbour');
    const look = await page.evaluate(() => ['jank-open', 'fdump-open'].map((id) => { const s = getComputedStyle(document.getElementById(id)); return [s.display, s.borderRadius, s.paddingLeft, s.fontSize, s.backgroundColor, s.borderTopWidth].join('|'); }));
    assert.equal(look[0], look[1], 'row styled like the UI stall log row');
    if (shots) await page.screenshot({ path: path.join(shots, 'frontend-dump-menu.png') });
    const [saveResp] = await Promise.all([page.waitForResponse((r) => SAVE_ROUTE.test(r.url()) && r.request().method() === 'POST'), btn.click()]);
    assert.equal(saveResp.status(), 200, 'the daemon save answered 200');
    const saved = await saveResp.json();
    assert.match(saved.name, /^werkschaft-frontend-dump-\d{8}-\d{6}\.zip$/);
    assert.equal(fs.realpathSync(path.dirname(saved.path)), fs.realpathSync(downloads), 'the daemon wrote into the (temp) Downloads folder, got ' + saved.path);
    const file = saved.path;
    await page.waitForFunction((path) => window.dumpCopies.includes(path), saved.path);
    assert.deepEqual(fs.readdirSync(downloads), [saved.name], 'exactly one zip landed on disk');
    assert.equal(fs.statSync(file).size, saved.bytes, 'the file on disk is the byte count the daemon reported');
    // The toast names the real file: "Saved: <path tail>", not the blind "Download started".
    await page.waitForFunction(() => /^Path copied: /.test(document.querySelector('#fdump-open .gs').innerText));
    const toast = (await page.locator('#fdump-open .gs').innerText()).replace(/\s+/g, ' ');
    assert.ok(toast.includes(saved.name), 'the toast names the saved file: ' + toast);
    assert.doesNotMatch(toast, /Download started|Saved to Downloads|failed/i);
    const after = await page.locator('#gmenu .gmenu').first().boundingBox();
    const rowAfter = await btn.boundingBox();
    console.log('menu height before/after click:', before.height, after.height, 'row:', rowBefore.height, rowAfter.height);
    // The honest "Saved: <path tail>" toast is longer than the idle caption and may wrap to one more
    // line in the narrow card; it must not grow past that, and the card settles back once it resets.
    assert.ok(after.height - before.height <= 24 && rowAfter.height - rowBefore.height <= 24, 'at most one extra line while the saved path shows');
    await page.waitForFunction(() => /^Save a diagnostics zip/.test(document.querySelector('#fdump-open .gs').innerText));
    const settled = await page.locator('#gmenu .gmenu').first().boundingBox(), rowSettled = await btn.boundingBox();
    assert.ok(Math.abs(before.height - settled.height) <= 1 && Math.abs(rowBefore.height - rowSettled.height) <= 1, 'no layout jump once the toast resets to idle');
    const files = parseZip(fs.readFileSync(file));
    validate(files, 'disk');
    assert.equal(posts.length, 1, 'one click posts exactly one save request: ' + posts);
    assert.ok(SAVE_ROUTE.test(posts[0]), 'the one post is the ?save=1 save: ' + posts[0]);
    assert.deepEqual(downloadEvents, [], 'a daemon save triggers no browser download');
    assert.equal(await page.evaluate(() => !!window.__blobUsed), false, 'a daemon save never creates a blob URL');
    assert.deepEqual(errors, [], 'no unexpected page errors: ' + errors);
    console.log('disk zip entries:', Object.keys(files).join(', '), '| bytes:', fs.statSync(file).size);
    await page.evaluate(() => {
      document.getElementById('gmenu').style.display = 'none';
      window.dumpRuns = 0;
      WsFrontendDump.run = async () => { window.dumpRuns++; return { via: 'disk', path: '/absolute/' + 'long/'.repeat(30) + 'dump.zip' }; };
    });

    async function shortcutIn(frame, label) {
      // A real focused input establishes which document receives Chromium's keydown.
      await frame.evaluate(() => {
        let input = document.getElementById('dump-shortcut-input');
        if (!input) {
          input = document.createElement('input'); input.id = 'dump-shortcut-input';
          input.style.cssText = 'position:fixed;top:20px;left:20px;z-index:2147483647';
          document.body.appendChild(input);
        }
        input.focus();
      });
      assert.equal(await frame.evaluate(() => document.activeElement.id), 'dump-shortcut-input', label);
      const before = await page.evaluate(() => window.dumpRuns);
      for (const key of ['F12', 'Control+Shift+F12', 'Alt+F12', 'Meta+F12'])
        await page.keyboard.press(key);
      await frame.evaluate(() => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', {
        key: 'F12', ctrlKey: true, repeat: true, bubbles: true, cancelable: true
      })));
      // Drain posted-message tasks before judging the negative cases.
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      assert.equal(await page.evaluate(() => window.dumpRuns), before, label + ' ignores modifiers and repeat');
      const copies = await page.evaluate(() => window.dumpCopies.length);
      await page.keyboard.press('Control+F12');
      await page.waitForFunction(({ runs, copies }) => window.dumpRuns === runs && window.dumpCopies.length === copies, { runs: before + 1, copies: copies + 1 });
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      assert.equal(await page.evaluate(() => window.dumpRuns), before + 1, label + ' runs exactly once');
      const observed = await page.evaluate(() => window.dumpCopies);
      assert.equal(observed.length, copies + 1, label + ' copies exactly once');
      assert.equal(observed.at(-1), '/absolute/' + 'long/'.repeat(30) + 'dump.zip', label + ' copies the complete non-empty path');
      assert.ok(await page.locator('#wstoasts').isVisible(), label + ' shows the existing toast with gear closed');
    }
    await shortcutIn(page.mainFrame(), 'shell');
    const sessionFrame = page.frames().find(f => f !== page.mainFrame() && f.url().includes('/s/livesession'));
    await shortcutIn(sessionFrame, 'session input');

    // Use the actual sandbox document script inside an indexed conversation body.
    // The host resolves the source iframe and docKey through its production relay.
    const docScript = ['layout-phase.js', 'chg.js', 'doc-frame.js'].map(name => fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets', name), 'utf8')).join('\n');
    await sessionFrame.evaluate((script) => {
      const iframe = document.createElement('iframe');
      iframe.className = 'doc-frame';
      iframe.id = 'dump-nested-document';
      iframe.setAttribute('data-doc', 'dump-test-doc');
      iframe.setAttribute('data-doc-key', 'dump-test-doc');
      iframe.setAttribute('sandbox', 'allow-scripts');
      iframe.style.cssText = 'position:fixed;top:60px;left:30px;width:400px;height:160px;z-index:2147483646';
      iframe.srcdoc = '<meta name="wb-doc-key" content="dump-test-doc"><body><div class="doc-body"><input id="nested-input"></div><script>' + script + '</scr' + 'ipt>';
      document.querySelector('.centries').appendChild(iframe);
    }, docScript);
    const nestedElement = await sessionFrame.locator('#dump-nested-document').elementHandle();
    const nestedFrame = await nestedElement.contentFrame();
    await nestedFrame.waitForSelector('#nested-input');
    await shortcutIn(nestedFrame, 'nested sandbox document');
    assert.deepEqual(errors, [], 'shortcut fixtures have no unexpected page errors');

    // Open the real settings modal through the shell navigation link.
    await page.evaluate(() => {
      const link = document.createElement('a');
      link.href = '/settings'; link.textContent = 'settings';
      document.body.appendChild(link); link.click(); link.remove();
    });
    await page.locator('#workflow-settings[open] iframe').waitFor();
    const settingsElement = await page.locator('#workflow-settings[open] iframe').elementHandle();
    const settingsFrame = await settingsElement.contentFrame();
    await settingsFrame.waitForSelector('[data-settings-view]');
    await shortcutIn(settingsFrame, 'settings input');
    await ctx.close();

    // ---- plain browser tab, save declined (404, a remote viewer): blob download, no echo ----
    const bctx = await browser.newContext({ viewport: { width: 1500, height: 900 }, locale: 'en-US', acceptDownloads: true });
    await bctx.route(SAVE_ROUTE, declineSave);
    const bpage = await bctx.newPage();
    const bposts = [];
    bpage.on('request', (r) => { if (r.method() === 'POST' && r.url().includes('/api/frontend-dump')) bposts.push(r.url()); });
    await prepare(bpage, []);
    await openGear(bpage);
    const [download] = await Promise.all([bpage.waitForEvent('download'), bpage.locator('#fdump-open').click()]);
    assert.match(download.suggestedFilename(), /^werkschaft-frontend-dump-\d{8}-\d{6}\.zip$/);
    const bfile = path.join(tmp, download.suggestedFilename());
    await download.saveAs(bfile);
    await bpage.waitForFunction(() => /Saved to Downloads/.test(document.getElementById('fdump-open').innerText));
    validate(parseZip(fs.readFileSync(bfile)), 'browser');
    assert.ok(bposts.length === 1 && SAVE_ROUTE.test(bposts[0]), 'a declined save falls back to a blob without the echo post: ' + bposts);
    assert.deepEqual(fs.readdirSync(downloads), [saved.name], 'a declined save writes nothing to Downloads');
    await bctx.close();

    // ---- desktop webview stand-in, save declined: blob: is refused there, so the daemon echo carries the zip ----
    const dctx = await browser.newContext({ viewport: { width: 1500, height: 900 }, locale: 'en-US', acceptDownloads: true });
    await dctx.route(SAVE_ROUTE, declineSave);
    await dctx.addInitScript(() => { window.werkschaftDesktop = Object.freeze({ platform: 'darwin' }); const orig = URL.createObjectURL; URL.createObjectURL = function () { window.__blobUsed = true; return orig.apply(this, arguments); }; });
    const dpage = await dctx.newPage();
    const dposts = [];
    dpage.on('request', (r) => { if (r.url().includes('/api/frontend-dump')) dposts.push(r.method() + ' ' + r.url().replace(base, '')); });
    await prepare(dpage, []);
    await openGear(dpage);
    const [ddl] = await Promise.all([dpage.waitForEvent('download'), dpage.locator('#fdump-open').click()]);
    assert.ok(ddl.url().startsWith(base + '/api/frontend-dump?id='), 'desktop download is a dashboard-origin URL, got ' + ddl.url());
    assert.match(ddl.suggestedFilename(), /^werkschaft-frontend-dump-\d{8}-\d{6}\.zip$/);
    const dfile = path.join(tmp, 'desktop-' + ddl.suggestedFilename());
    await ddl.saveAs(dfile);
    assert.equal(await dpage.evaluate(() => !!window.__blobUsed), false, 'desktop path never creates a blob URL');
    // The attachment GET is a download navigation Playwright reports as the download itself, not as a request.
    assert.ok(dposts.some((p) => p.startsWith('POST /api/frontend-dump?name=')), 'zip was posted to the daemon slot: ' + dposts);
    validate(parseZip(fs.readFileSync(dfile)), 'desktop');
    assert.deepEqual(fs.readdirSync(downloads), [saved.name], 'the echo fallback writes nothing to Downloads either');
    await dctx.close();
    console.log('frontend dump browser acceptance: ok');
  } finally {
    await browser.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
})().catch((e) => { console.error(e); process.exit(1); });
