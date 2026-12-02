#!/usr/bin/env node
// Optional rendered acceptance; use an existing Playwright installation.
// PLAYWRIGHT_MODULE=/absolute/path/to/playwright/index.mjs node scripts/verify-werkschaft-site.mjs
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { extname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import vm from 'node:vm';
import { CORE_ASSETS, resolveRelease, serialize } from './build-werkschaft-release-data.mjs';

const playwrightModule = process.env.PLAYWRIGHT_MODULE || 'playwright';
const { chromium } = await import(playwrightModule.startsWith('/') ? pathToFileURL(playwrightModule).href : playwrightModule);
const evidenceDir = process.env.WS_SITE_EVIDENCE || join(tmpdir(), 'werkschaft-site-verification');
await mkdir(evidenceDir, { recursive: true });
const siteRoot = fileURLToPath(new URL('../site/', import.meta.url));
const currentSource = await readFile(join(siteRoot, 'release-data.js'), 'utf8');
const sandbox = { window: {} };
vm.runInNewContext(currentSource, sandbox);
const current = sandbox.window.WS_RELEASE;
const fixtureTag = 'v0.55.0';
const fixture = (await resolveRelease({ tag_name: fixtureTag, published_at: '2099-01-01T00:00:00Z',
  assets: [...Object.values(CORE_ASSETS), 'Werkschaft-SHA256SUMS'].map((name, i) => ({
    name, state: 'uploaded', size: 12345678 + i, digest: 'sha256:' + String(i + 1).repeat(64),
    browser_download_url: `https://github.com/kang-sw/werkschaft/releases/download/${fixtureTag}/${name}`,
  })) })).data;
const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png' };
const server = createServer(async (req, res) => {
  try {
    const pathname = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
    const file = resolve(siteRoot, '.' + (pathname === '/' ? '/index.html' : pathname));
    if (!file.startsWith(siteRoot)) { res.writeHead(403).end(); return; }
    res.setHeader('Content-Type', mime[extname(file)] || 'application/octet-stream');
    res.end(await readFile(file));
  } catch { res.writeHead(404).end(); }
});
await new Promise((ready) => server.listen(0, '127.0.0.1', ready));
const base = `http://127.0.0.1:${server.address().port}`;
let browser;
const results = [];
try {
  browser = await chromium.launch({ headless: true });
  // Check the real sticky release boundary, not just which tab remains active
  // after its preview has already started leaving the viewport.
  for (const viewport of [{ width: 1440, height: 1000 }, { width: 900, height: 700 }, { width: 390, height: 844 }]) {
    for (const lang of ['en', 'ko']) {
      for (const reducedMotion of ['reduce', 'no-preference']) {
        const name = `storyboard-${viewport.width}-${lang}-${reducedMotion}`;
        const context = await browser.newContext({ viewport, locale: lang, reducedMotion });
        const page = await context.newPage();
        await page.goto(base + '/index.html', { waitUntil: 'networkidle' });
        await page.locator(`[data-lang="${lang}"]`).click();
        if (viewport.width >= 900) {
          const geometry = await page.evaluate(() => {
            const chapters = [...document.querySelectorAll('.feat-chap')].map((c) => {
              const r = c.getBoundingClientRect();
              return r.top + scrollY + r.height / 2;
            });
            const deck = document.querySelector('.feat-deck').getBoundingClientRect();
            const stage = document.querySelector('.feat-stage-wrap');
            const top = parseFloat(getComputedStyle(stage).top);
            return { chapters, top, release: deck.bottom + scrollY - stage.offsetHeight - top, focal: innerHeight * 0.44 };
          });
          const mids = geometry.chapters;
          const start = (mids[3] + mids[4]) / 2 - geometry.focal;
          const siblingDwell = (mids[4] - mids[2]) / 2;
          const dwell = geometry.release - start;
          assert.ok(dwell >= siblingDwell * 0.95, `${name}: final sticky dwell ${dwell} vs sibling ${siblingDwell}`);
          // Sample both ends of the final reading interval using actual scroll
          // events and animation frames, including normal-motion choreography.
          for (const fraction of [0.05, 0.95]) {
            await page.evaluate(async (y) => {
              scrollTo({ top: y, behavior: 'instant' });
              await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
            }, start + siblingDwell * fraction);
            assert.equal(await page.locator('.feat-chap[aria-current="step"]').getAttribute('data-title-key'), 'feat.5.t', name);
            const top = await page.locator('.feat-stage-wrap').evaluate((el) => el.getBoundingClientRect().top);
            assert.ok(Math.abs(top - geometry.top) <= 1, `${name}: preview unstuck at ${fraction}`);
          }
        } else {
          assert.equal(await page.locator('.feat-stage-wrap').evaluate((el) => getComputedStyle(el).position), 'static', name);
          await page.locator('.feat-chap').nth(4).click();
          assert.equal(await page.locator('.feat-chap').nth(4).getAttribute('aria-current'), 'step', name);
          assert.equal(await page.locator('.feat-panel.is-active').count(), 1, name);
          assert.equal(await page.locator('.feat-panel.is-active #fp-vrm-fig').count(), 1, name);
        }
        console.log(`PASS ${name}: balanced final sticky dwell / mobile selection`);
        await context.close();
      }
    }
  }
  for (const [scenario, data] of [['actual', current], ['complete-fixture', fixture]]) {
    for (const [size, viewport] of [['desktop', { width: 1440, height: 1000 }], ['mobile', { width: 390, height: 844 }]]) {
      for (const lang of ['en', 'ko']) {
        for (const os of ['mac', 'win', 'lin']) {
          const name = `${scenario}-${size}-${lang}-${os}`;
          const context = await browser.newContext({ viewport, locale: lang, reducedMotion: 'reduce' });
          const page = await context.newPage();
          const errors = [];
          page.on('pageerror', (error) => errors.push(error.message));
          page.on('console', (message) => { if (message.type() === 'error') errors.push(message.text()); });
          page.on('response', (response) => { if (response.status() >= 400) errors.push(`${response.status()} ${response.url()}`); });
          await page.addInitScript(({ platform }) => {
            Object.defineProperty(navigator, 'platform', { get: () => platform });
            Object.defineProperty(navigator, 'userAgentData', { get: () => ({ platform }) });
          }, { platform: { mac: 'MacIntel', win: 'Win32', lin: 'Linux x86_64' }[os] });
          if (scenario === 'complete-fixture') await page.route('**/release-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body: serialize(data) }));
          await page.goto(base + '/index.html#download', { waitUntil: 'networkidle' });
          assert.equal(await page.locator('.dl-os-tab[aria-selected="true"]').getAttribute('data-os'), os, name + ' OS detection');
          assert.equal(await page.locator('html').getAttribute('lang'), lang);
          assert.equal(await page.locator('#hero-ver').textContent(), data.version);
          // Exercise every selection in-page as well as the initial detection.
          for (const nextOS of ['mac', 'win', 'lin', os]) await page.locator(`.dl-os-tab[data-os="${nextOS}"]`).click();
          // Language changes preserve the selected OS and its link states.
          await page.locator(`[data-lang="${lang === 'en' ? 'ko' : 'en'}"]`).click();
          await page.locator(`[data-lang="${lang}"]`).click();
          assert.equal(await page.locator('html').getAttribute('lang'), lang);
          assert.equal(await page.locator('.dl-os-tab[aria-selected="true"]').getAttribute('data-os'), os);
          const primaryKey = { mac: 'macDmg', win: 'winSetup', lin: 'linuxAppImage' }[os];
          const keys = os === 'win' ? [primaryKey, 'winPortable', 'winMsi'] : [primaryKey];
          for (const key of keys) {
            const button = page.locator(`[data-format="${key}"]`);
            if (data.assets[key]) {
              assert.equal(await button.getAttribute('href'), data.assets[key].url, name + ' ' + key);
            } else {
              assert.equal(await button.isDisabled(), true, name + ' disabled ' + key);
              assert.equal(await button.getAttribute('href'), null);
              assert.ok((await button.textContent()).includes(lang === 'en' ? 'Unavailable' : '미제공'));
            }
          }
          const links = await page.locator('#download a[href*="/releases/download/"]').evaluateAll((nodes) => nodes.map((n) => n.href));
          assert.ok(links.every((link) => link.includes(`/download/${data.version}/`)), name + ' one release');
          assert.ok(!links.some((link) => /ws-mcp|app\.tar\.gz|install\.sh/.test(link)), name + ' GUI only');
          assert.equal(await page.locator('#download a[href$="Werkschaft-SHA256SUMS"]').count(), data.assets.sha256sums ? 1 : 0);
          await page.locator('#dl-pol-btn').click();
          assert.equal(await page.locator('#dl-pol-body').isVisible(), true);
          for (const detail of await page.locator('#download details').all()) await detail.locator('summary').click();
          const overflow = await page.evaluate(() => ({ viewport: innerWidth, page: document.documentElement.scrollWidth,
            download: document.getElementById('download').scrollWidth, box: document.getElementById('download').clientWidth }));
          assert.ok(overflow.page <= overflow.viewport + 1, name + ' page overflow ' + JSON.stringify(overflow));
          assert.ok(overflow.download <= overflow.box + 1, name + ' download overflow ' + JSON.stringify(overflow));
          const text = await page.locator('#download').textContent();
          assert.doesNotMatch(text, /dl\.(?:unavailable|unknown|win|mac|lin|sums|not)|\{(?:file|ver)\}/, name + ' translated labels');
          assert.deepEqual(errors, [], name + ' browser errors');
          const screenshot = join(evidenceDir, name + '.png');
          // Hide the fixed navigation in component captures so it cannot be
          // composited over a different part of a tall download section.
          // Full-page captures below retain the real navigation.
          await page.locator('#download').screenshot({ path: screenshot, style: '#site-nav { visibility: hidden !important; }' });
          if (scenario === 'actual' && lang === 'en' && os === 'win') {
            await page.goto(base, { waitUntil: 'networkidle' });
            await page.screenshot({ path: join(evidenceDir, `actual-${size}-frontpage.png`), fullPage: true });
          }
          results.push({ name, links, overflow, errors, screenshot });
          console.log(`PASS ${name}: ${links.length} asset links; disabled=${keys.filter((key) => !data.assets[key]).join(',') || 'none'}; no errors/overflow`);
          await context.close();
        }
      }
    }
  }
  for (const scenario of ['missing-data', 'no-javascript']) {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 }, javaScriptEnabled: scenario !== 'no-javascript' });
    const page = await context.newPage();
    if (scenario === 'missing-data') await page.route('**/release-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body: '/* unavailable */' }));
    await page.goto(base + '/index.html#download', { waitUntil: 'networkidle' });
    assert.equal(await page.locator('#download a[href*="/releases/download/"]').count(), 0);
    assert.equal(await page.locator('#download a[href$="/releases/latest"]').count(), 1);
    // A full-page capture avoids Playwright's element stabilization/scrolling
    // path when JavaScript (and the page's choreography initialization) is off.
    if (scenario === 'no-javascript') {
      await page.screenshot({ path: join(evidenceDir, scenario + '.png'), fullPage: true, timeout: 10000 });
    } else {
      await page.locator('#download').screenshot({ path: join(evidenceDir, scenario + '.png') });
    }
    results.push({ name: scenario, links: [], errors: [] });
    console.log(`PASS ${scenario}: no guessed asset links; GitHub Latest available`);
    await context.close();
  }
  await writeFile(join(evidenceDir, 'results.json'), JSON.stringify(results, null, 2) + '\n');
  console.log(`PASS ${results.length} rendered states; evidence: ${evidenceDir}`);
} finally {
  if (browser) await browser.close();
  await new Promise((closed) => server.close(closed));
}
