const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, rid] = process.argv.slice(2);
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph|\/api\/voice\/capabilities|frame-ancestors.*\[::1\]|Failed to load resource: the server responded with a status of (403 \(Forbidden\)|404 \(Not Found\)).*\/fs\/(stat|outside)/;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function until(fn, label, ms = 12000) {
  const end = Date.now() + ms;
  let lastErr = null;
  while (Date.now() < end) {
    try {
      const v = await fn();
      if (v) return v;
    } catch (e) {
      lastErr = e;
    }
    await sleep(25);
  }
  throw new Error('timed out: ' + label + (lastErr ? ' (' + lastErr.message + ')' : ''));
}

async function waitFrame(tab) {
  const loc = tab.locator('iframe.sframe.on');
  await loc.waitFor({ state: 'attached', timeout: 15000 });
  return until(async () => {
    const h = await loc.elementHandle();
    const frame = h && await h.contentFrame();
    if (!frame || frame.isDetached()) return false;
    const ready = await frame.evaluate(() => !!(
      window.WsFiles && window.WsFiles.ready && window.WsFiles.ready() &&
      window.WsPreview && window.WsCards &&
      document.querySelector('a[data-wl="file"]')
    ));
    return ready ? frame : false;
  }, 'session frame ready with WsFiles/WsPreview and file links', 15000);
}

async function ensureConvoVisible(frame) {
  const btn = frame.locator('#tabbar [data-tab="convo"]');
  if (await btn.isVisible().catch(() => false)) await btn.click();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
    ctx.setDefaultTimeout(12000);

    const statRequests = [];
    const errors = [];
    ctx.on('request', (req) => {
      if (req.url().includes('/fs/stat')) statRequests.push(req.url());
    });

    const tab = await ctx.newPage();
    tab.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
    tab.on('console', (m) => {
      if (m.type() !== 'error') return;
      const msg = m.text() + ' ' + ((m.location && m.location().url) || '');
      if (!BASELINE.test(msg)) errors.push('console: ' + msg);
    });

    await tab.goto(base + '/s/' + encodeURIComponent(rid), { waitUntil: 'domcontentloaded' });
    const frame = await waitFrame(tab);

    await ensureConvoVisible(frame);
    await frame.locator('a[data-wl="file"]', { hasText: 'In-root folder' }).waitFor({ state: 'visible' });
    assert.equal(statRequests.length, 0, 'page load and reply render must perform 0 fs/stat fetches');

    // 1. Primary click on in-root folder opens Explorer at docs/guide containing intro.md.
    const statCount0 = statRequests.length;
    await frame.locator('a[data-wl="file"]', { hasText: 'In-root folder' }).click();
    await until(() => statRequests.length > statCount0, 'in-root folder fs/stat probe');
    const inRootProbe = new URL(statRequests[statRequests.length - 1]);
    assert.equal(inRootProbe.searchParams.get('path'), 'docs/guide');
    await frame.locator('[data-kind="explorer"]').waitFor({ state: 'visible' });
    await frame.locator('[data-kind="explorer"]', { hasText: 'intro.md' }).waitFor({ state: 'visible' });

    // 2. Right-click ~/notes/sub folder probes root=~/notes&path=sub, shows Preview + Sysopen + Copyabs, hides New tab.
    await ensureConvoVisible(frame);
    const statCount1 = statRequests.length;
    await frame.locator('a[data-wl="file"]', { hasText: 'Tilde folder' }).click({ button: 'right' });
    await until(() => statRequests.length > statCount1, 'tilde folder fs/stat probe');
    const tildeProbe = new URL(statRequests[statRequests.length - 1]);
    assert.equal(tildeProbe.searchParams.get('root'), '~/notes');
    assert.equal(tildeProbe.searchParams.get('path'), 'sub');

    const menu = frame.locator('.lmenu');
    await menu.waitFor({ state: 'visible' });
    const labels = await menu.locator('button').allTextContents();
    assert.deepEqual(labels, ['Preview', 'Open with system', 'Copy absolute path']);
    assert.ok(!labels.includes('Open in new tab'));

    await menu.locator('button', { hasText: 'Preview' }).click();
    await frame.locator('[data-kind="explorer"]', { hasText: 'readme.md' }).waitFor({ state: 'visible' });

    // 3. Primary click on ~/ opens explorer at ~ showing tilde-doc.md.
    await ensureConvoVisible(frame);
    const statCount2 = statRequests.length;
    await frame.locator('a[data-wl="file"]', { hasText: 'Tilde home' }).click();
    await until(() => statRequests.length > statCount2, 'tilde home fs/stat probe');
    const homeProbe = new URL(statRequests[statRequests.length - 1]);
    assert.equal(homeProbe.searchParams.get('root'), '~');
    assert.equal(homeProbe.searchParams.get('path'), '');
    await frame.locator('[data-kind="explorer"]', { hasText: 'tilde-doc.md' }).waitFor({ state: 'visible' });

    // 4. Primary click on ~/tilde-doc.md opens preview card with file text.
    await ensureConvoVisible(frame);
    const statCount3 = statRequests.length;
    await frame.locator('a[data-wl="file"]', { hasText: 'Tilde file' }).click();
    await until(() => statRequests.length > statCount3, 'tilde file fs/stat probe');
    const fileProbe = new URL(statRequests[statRequests.length - 1]);
    assert.equal(fileProbe.searchParams.get('root'), '~');
    assert.equal(fileProbe.searchParams.get('path'), 'tilde-doc.md');
    await frame.locator('[data-kind="preview"]', { hasText: 'Hello tilde file' }).waitFor({ state: 'visible' });

    // 5. Protected path (~/.ssh/id_rsa) shows distinct 403 protected message in preview card.
    await ensureConvoVisible(frame);
    await frame.locator('a[data-wl="file"]', { hasText: 'Protected key' }).click();
    await until(async () => {
      const txt = await frame.locator('[data-kind="preview"] .pv-none p').first().textContent().catch(() => '');
      return txt && txt.trim() === 'Protected system or credential path cannot be opened';
    }, '403 protected preview message');

    // 6. Missing outside path shows 404 gone message distinct from protected.
    await ensureConvoVisible(frame);
    await frame.locator('a[data-wl="file"]', { hasText: 'Missing outside' }).click();
    await until(async () => {
      const txt = await frame.locator('[data-kind="preview"] .pv-none p').first().textContent().catch(() => '');
      return txt && txt.trim() === 'This file is no longer available. Reopen it from the board.';
    }, '404 gone preview message');

    // 7. Protected outside HTML -> Open in new tab (openOutsideTab) shows protected toast.
    await ensureConvoVisible(frame);
    await frame.locator('a[data-wl="file"]', { hasText: 'Protected html' }).click({ button: 'right' });
    await frame.locator('.lmenu button', { hasText: 'Open in new tab' }).click();
    await until(async () => {
      const txt = await frame.evaluate(() => document.body.innerText || '');
      return txt.includes('Protected system or credential path cannot be opened');
    }, '403 protected toast on openOutsideTab');

    assert.deepEqual(errors, [], 'unexpected browser errors: ' + errors.join('; '));
    console.log('link-folder.browser.cjs OK (stat probes=' + statRequests.length + ')');
  } finally {
    await browser.close();
  }
})();
