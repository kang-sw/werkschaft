// Run by TestFrontendDumpBrowser against a disposable fixture daemon. Clicks Diagnostics ->
// Frontend dump in headless Chromium and validates the downloaded zip: shell and iframe DOM,
// early-captured console errors and failed resources, resource timings, redacted storage, and the
// desktop-webview path (daemon echo, never a blob: URL). SHOTS, when set, receives screenshots.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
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
  page.on('pageerror', (e) => { if (!/E2E (rejection|uncaught) marker/.test(e.message)) errors.push(e.message); });
  await page.goto(base + '/s/livesession');
  await page.waitForFunction(() => { const f = document.querySelector('#frames iframe.on'); try { return f && f.contentDocument && f.contentDocument.readyState === 'complete' && f.contentDocument.querySelector('#convo, #r-board, .topic, body'); } catch (e) { return false; } }, null, { timeout: 20000 });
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
    console.error('E2E frame error marker');
    const img = document.createElement('img');
    img.src = '/s/e2e-missing-asset.png?token=SECRETQUERY';
    document.body.appendChild(img);
    Promise.reject(new Error('E2E rejection marker'));
    setTimeout(() => { throw new Error('E2E uncaught marker'); }, 0);
  });
  await page.waitForTimeout(400);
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
  const frames = JSON.parse(files['frames.json']);
  assert.ok(frames.cache && frames.cache.cacheLimit >= 1 && frames.cache.lruOldestFirst.length >= 1, 'shell iframe cache snapshot');
  assert.ok(frames.frames[0].inner.doc.readyState && frames.frames[0].inner.keyElements['#composer'] !== undefined, 'frame inner inspection');
  assert.ok(frames.shell.keyElements['#gear'].found && frames.shell.keyElements['#frames'].found, 'shell key element rects');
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
    // ---- plain browser tab: blob download, no daemon round trip ----
    const errors = [];
    const ctx = await browser.newContext({ viewport: { width: 1500, height: 900 }, locale: 'en-US', acceptDownloads: true });
    const page = await ctx.newPage();
    const posts = [];
    page.on('request', (r) => { if (r.method() === 'POST' && r.url().includes('/api/frontend-dump')) posts.push(r.url()); });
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
    const [download] = await Promise.all([page.waitForEvent('download', { timeout: 20000 }), btn.click()]);
    assert.match(download.suggestedFilename(), /^werkschaft-frontend-dump-\d{8}-\d{6}\.zip$/);
    const file = path.join(tmp, download.suggestedFilename());
    await download.saveAs(file);
    await page.waitForFunction(() => /Saved/.test(document.getElementById('fdump-open').innerText), null, { timeout: 5000 });
    const after = await page.locator('#gmenu .gmenu').first().boundingBox();
    const rowAfter = await btn.boundingBox();
    console.log('menu height before/after click:', before.height, after.height, 'row:', rowBefore.height, rowAfter.height);
    assert.ok(Math.abs(before.height - after.height) <= 1 && Math.abs(rowBefore.height - rowAfter.height) <= 1, 'no layout jump between idle and saved states');
    const files = parseZip(fs.readFileSync(file));
    validate(files, 'browser');
    assert.equal(posts.length, 0, 'a browser tab saves from a blob without posting to the daemon');
    assert.deepEqual(errors, [], 'no unexpected page errors: ' + errors);
    console.log('browser zip entries:', Object.keys(files).join(', '), '| bytes:', fs.statSync(file).size);
    await ctx.close();

    // ---- desktop webview stand-in: blob: is refused there, so the daemon echo carries the zip ----
    const dctx = await browser.newContext({ viewport: { width: 1500, height: 900 }, locale: 'en-US', acceptDownloads: true });
    await dctx.addInitScript(() => { window.werkschaftDesktop = Object.freeze({ platform: 'darwin' }); const orig = URL.createObjectURL; URL.createObjectURL = function () { window.__blobUsed = true; return orig.apply(this, arguments); }; });
    const dpage = await dctx.newPage();
    const dposts = [];
    dpage.on('request', (r) => { if (r.url().includes('/api/frontend-dump')) dposts.push(r.method() + ' ' + r.url().replace(base, '')); });
    await prepare(dpage, []);
    await openGear(dpage);
    const [ddl] = await Promise.all([dpage.waitForEvent('download', { timeout: 20000 }), dpage.locator('#fdump-open').click()]);
    assert.ok(ddl.url().startsWith(base + '/api/frontend-dump?id='), 'desktop download is a dashboard-origin URL, got ' + ddl.url());
    assert.match(ddl.suggestedFilename(), /^werkschaft-frontend-dump-\d{8}-\d{6}\.zip$/);
    const dfile = path.join(tmp, 'desktop-' + ddl.suggestedFilename());
    await ddl.saveAs(dfile);
    assert.equal(await dpage.evaluate(() => !!window.__blobUsed), false, 'desktop path never creates a blob URL');
    // The attachment GET is a download navigation Playwright reports as the download itself, not as a request.
    assert.ok(dposts.some((p) => p.startsWith('POST /api/frontend-dump?name=')), 'zip was posted to the daemon slot: ' + dposts);
    validate(parseZip(fs.readFileSync(dfile)), 'desktop');
    await dctx.close();
    console.log('frontend dump browser acceptance: ok');
  } finally {
    await browser.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
})().catch((e) => { console.error(e); process.exit(1); });
