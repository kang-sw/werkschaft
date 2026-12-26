#!/usr/bin/env node
// Optional rendered acceptance (headless only); use an existing Playwright installation.
// PLAYWRIGHT_MODULE=/absolute/path/to/playwright/index.mjs node scripts/verify-werkschaft-site.mjs
// Node ESM ignores NODE_PATH, so pass the module path explicitly when it is not resolvable.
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
function runGlobal(source, name) {
  const sandbox = { window: {} };
  vm.runInNewContext(source, sandbox);
  return sandbox.window[name];
}
const current = runGlobal(await readFile(join(siteRoot, 'release-data.js'), 'utf8'), 'WS_RELEASE');
// Cloned out of the vm realm, whose arrays deepStrictEqual rejects.
const media = structuredClone(runGlobal(await readFile(join(siteRoot, 'media-data.js'), 'utf8'), 'WS_MEDIA'));
const fixtureTag = 'v0.55.0';
const fixture = (await resolveRelease({ tag_name: fixtureTag, published_at: '2099-01-01T00:00:00Z',
  assets: [...Object.values(CORE_ASSETS), 'Werkschaft-SHA256SUMS'].map((name, i) => ({
    name, state: 'uploaded', size: 12345678 + i, digest: 'sha256:' + String(i + 1).repeat(64),
    browser_download_url: `https://github.com/kang-sw/werkschaft/releases/download/${fixtureTag}/${name}`,
  })) })).data;
const LATEST = 'https://github.com/kang-sw/werkschaft/releases/latest';
const TOUR_KEYS = ['en', 'ko', 'ja', 'zh-Hans'];
// Published-shape tour manifest: EN pending, KO/JA released (with captions,
// poster and duration on KO), ZH-Hans carrying an invalid non-https URL.
const mediaBase = 'https://github.com/kang-sw/werkschaft/releases/download/v0.57.0-fixture/';
const mediaFixture = { tour: { fallbackUrl: LATEST, defaultLang: 'en', languages: [
  { key: 'en', label: 'English', htmlLang: 'en', src: null, type: 'video/mp4', poster: null, durationSec: null, tracks: [] },
  { key: 'ko', label: '한국어', htmlLang: 'ko', src: mediaBase + 'werkschaft-tour-ko.mp4', type: 'video/mp4',
    poster: './tour-fixture/poster.svg', durationSec: 312, tracks: [
      { src: './tour-fixture/ko.vtt', srclang: 'ko', label: '한국어', kind: 'subtitles', default: true },
      { src: './tour-fixture/en.vtt', srclang: 'en', label: 'English', kind: 'captions', default: false }] },
  { key: 'ja', label: '日本語', htmlLang: 'ja', src: mediaBase + 'werkschaft-tour-ja.mp4', type: 'video/mp4',
    poster: null, durationSec: null, tracks: [{ src: './tour-fixture/ja.vtt', srclang: 'ja', label: '日本語', kind: 'subtitles', default: true }] },
  { key: 'zh-Hans', label: '简体中文', htmlLang: 'zh-Hans', src: 'http://insecure.example/zh.mp4', type: 'video/mp4', poster: null, durationSec: null, tracks: [] },
] } };

const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png',
  '.jpg': 'image/jpeg', '.vtt': 'text/vtt; charset=utf-8' };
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
const SIZES = [['desktop', { width: 1440, height: 1000 }], ['mobile', { width: 390, height: 844 }]];
const LANGS = ['en', 'ko'];
const THEMES = ['light', 'dark'];
let browser;
const results = [];

async function open({ viewport, lang = 'en', theme = 'dark', os, js = true }) {
  const context = await browser.newContext({ viewport, locale: lang, reducedMotion: 'reduce', javaScriptEnabled: js });
  const page = await context.newPage();
  const errors = [];
  // Nothing may reach the live network. Registered first: later routes win.
  await page.route((url) => url.origin !== base, (route) => {
    errors.push('unstubbed request ' + route.request().url());
    return route.abort();
  });
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => { if (message.type() === 'error') errors.push(message.text()); });
  page.on('response', (response) => { if (response.status() >= 400) errors.push(`${response.status()} ${response.url()}`); });
  await page.addInitScript(({ theme }) => { try { localStorage.setItem('ws-v2-theme', theme); } catch (e) {} }, { theme });
  if (os) {
    await page.addInitScript(({ platform }) => {
      Object.defineProperty(navigator, 'platform', { get: () => platform });
      Object.defineProperty(navigator, 'userAgentData', { get: () => ({ platform }) });
    }, { platform: { mac: 'MacIntel', win: 'Win32', lin: 'Linux x86_64' }[os] });
  }
  return { context, page, errors };
}

async function assertClean(page, errors, name) {
  const overflow = await page.evaluate(() => ({ viewport: innerWidth, page: document.documentElement.scrollWidth }));
  assert.ok(overflow.page <= overflow.viewport + 1, name + ' page overflow ' + JSON.stringify(overflow));
  assert.deepEqual(errors, [], name + ' browser errors');
  return overflow;
}

async function assertChrome(page, name, lang, theme) {
  assert.equal(await page.locator('html').getAttribute('lang'), lang, name + ' lang');
  assert.equal(await page.locator('html').getAttribute('data-theme'), theme, name + ' theme');
  assert.equal(await page.locator(`[data-lang="${lang}"]`).getAttribute('aria-pressed'), 'true', name + ' lang toggle');
  // Theme toggle flips and restores.
  await page.locator('#theme-toggle').click();
  assert.equal(await page.locator('html').getAttribute('data-theme'), theme === 'dark' ? 'light' : 'dark', name + ' theme toggle');
  await page.locator('#theme-toggle').click();
  assert.equal(await page.locator('html').getAttribute('data-theme'), theme, name + ' theme restore');
}

async function tourState(page) {
  return page.evaluate(() => ({
    pressed: [...document.querySelectorAll('#tour-langs [aria-pressed="true"]')].map((b) => b.getAttribute('data-tour-lang')),
    videos: document.querySelectorAll('#tour-stage video').length,
    placeholder: Boolean(document.querySelector('#tour-stage .tour-ph')),
    chip: document.querySelector('#tour-stage .tour-ph-chip')?.textContent || '',
    title: document.querySelector('#tour-stage .tour-ph-t')?.textContent || '',
    link: document.querySelector('#tour-stage .tour-ph a')?.getAttribute('href') || '',
  }));
}

const publishedSrc = (entry) => {
  try { return typeof entry.src === 'string' && new URL(entry.src).protocol === 'https:'; } catch { return false; }
};
// A held media request is in flight, so such a page never reaches 'load' or 'networkidle'.
const settled = (manifest) => manifest.tour.languages.some(publishedSrc) ? 'domcontentloaded' : 'networkidle';
// The shipped manifest with a distinct release URL per language, as after a release cut.
const publishedMedia = structuredClone(media);
for (const entry of publishedMedia.tour.languages) {
  entry.src = `https://github.com/kang-sw/werkschaft/releases/download/v0.57.0/werkschaft-tour-${entry.key}.mp4`;
}
const ERROR_TITLE = { en: 'Tour video could not be loaded', ko: '투어 영상을 불러오지 못했습니다' };

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

// One gate per published language: the empty 204 is held until release().
// Call before navigating, since tour.js mounts the page language during load.
async function gatePublished(page, manifest) {
  const gates = new Map();
  for (const entry of manifest.tour.languages.filter(publishedSrc)) {
    const requested = deferred();
    const released = deferred();
    const href = new URL(entry.src).href;
    await page.route((url) => url.href === href, async (route) => {
      requested.resolve();
      await released.promise;
      // A source swap or a closing context may already have dropped the request.
      await route.fulfill({ status: 204 }).catch(() => {});
    });
    gates.set(entry.key, { requested: requested.promise, release: released.resolve });
  }
  return gates;
}

// For scenarios that do not inspect the player: answer published media at once.
async function stubPublished(page, manifest) {
  for (const gate of (await gatePublished(page, manifest)).values()) gate.release();
}

async function assertHeldPlayer(page, gate, entry, name) {
  // Losing the race to the error card means the request was never held.
  const held = await Promise.race([
    gate.requested.then(() => true),
    page.locator('#tour-stage .tour-ph').waitFor().then(() => false),
  ]);
  assert.ok(held, name + ' media request held ' + entry.key);
  const player = await page.evaluate(() => {
    const video = document.querySelector('#tour-stage video');
    const meta = document.getElementById('tour-meta');
    return {
      videos: document.querySelectorAll('#tour-stage video').length,
      placeholder: Boolean(document.querySelector('#tour-stage .tour-ph')),
      controls: video?.getAttribute('controls'), playsinline: video?.getAttribute('playsinline'),
      preload: video?.getAttribute('preload'), poster: video?.getAttribute('poster'), lang: video?.getAttribute('lang'),
      sources: [...(video?.querySelectorAll('source') || [])].map((s) => [s.getAttribute('src'), s.getAttribute('type')]),
      tracks: [...(video?.querySelectorAll('track') || [])].map((t) => [t.getAttribute('src'), t.getAttribute('srclang'),
        t.getAttribute('label'), t.getAttribute('kind'), t.hasAttribute('default')]),
      meta: meta.textContent, metaHidden: meta.hidden,
    };
  });
  const seconds = entry.durationSec;
  const duration = seconds ? ` · ${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}` : '';
  assert.deepEqual(player, { videos: 1, placeholder: false, controls: '', playsinline: '', preload: 'metadata',
    poster: entry.poster, lang: entry.htmlLang, sources: [[entry.src, entry.type]],
    tracks: entry.tracks.map((t) => [t.src, t.srclang, t.label, t.kind, t.default]),
    meta: entry.label + duration, metaHidden: false }, name + ' published player ' + entry.key);
}

async function assertCueStyle(page, name) {
  const cue = await page.evaluate(() => [...document.styleSheets].flatMap((sheet) => [...sheet.cssRules])
    .filter((rule) => rule.selectorText === 'video.tour-video::cue')
    .map((rule) => [rule.style.backgroundColor, rule.style.color]));
  assert.deepEqual(cue, [['rgba(15, 23, 42, 0.88)', 'rgb(255, 255, 255)']], name + ' caption cue style');
}

// Landing page: nav, CTA contract and the tour switcher, driven by `manifest`.
// A null src expects the pending placeholder; a published src expects a player
// while its request is held, then the load-error placeholder.
async function landingScenario({ name, manifest, serveManifest, viewport, lang, theme }) {
  const { context, page, errors } = await open({ viewport, lang, theme });
  let gates = new Map();
  try {
    if (serveManifest) await page.route('**/media-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body: 'window.WS_MEDIA = ' + JSON.stringify(manifest) + ';' }));
    gates = await gatePublished(page, manifest);
    await page.goto(base + '/index.html', { waitUntil: settled(manifest) });
    // The page language is mounted by load; its switcher button is a no-op.
    // The error card also ends the wait, so assertHeldPlayer can report an unheld request.
    if (gates.has(lang)) await page.locator('#tour-stage video, #tour-stage .tour-ph').first().waitFor({ state: 'attached' });
    if (gates.size) {
      const canPlay = await page.evaluate(() => document.createElement('video').canPlayType('video/mp4'));
      // Without MP4 support the source is skipped and no request can be held.
      assert.notEqual(canPlay, '', name + ' needs a browser build that requests video/mp4');
    }
    await assertChrome(page, name, lang, theme);
    await assertCueStyle(page, name);
    for (const href of ['./install.html', './changelog.html']) assert.equal(await page.locator(`.links a[href="${href}"]`).count(), 1, name + ' nav ' + href);
    assert.equal(await page.locator('#download #hero-cta').getAttribute('href'), './install.html', name + ' CTA');
    assert.equal(await page.locator('#download a#security').getAttribute('href'), './install.html#security', name + ' policy link');
    assert.equal(await page.locator('#hero-ver').textContent(), current.version, name + ' version');
    const labels = await page.locator('#tour-langs [data-tour-lang]').evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-tour-lang')));
    assert.deepEqual(labels, TOUR_KEYS, name + ' tour switcher');
    assert.deepEqual((await tourState(page)).pressed, [lang], name + ' tour follows site language');
    // Page language first: tour.js keeps a failed language failed for the session.
    // zh-Hans stays last for the pick-survives check below.
    for (const key of [lang, ...TOUR_KEYS.filter((k) => k !== lang)]) {
      const entry = manifest.tour.languages.find((l) => l.key === key);
      const gate = gates.get(key);
      await page.locator(`#tour-langs [data-tour-lang="${key}"]`).click();
      assert.deepEqual((await tourState(page)).pressed, [key], name + ' pressed ' + key);
      if (gate) {
        await assertHeldPlayer(page, gate, entry, name);
        const capture = serveManifest && key === lang;
        if (capture) {
          // Decode the poster first so the capture shows it.
          await page.evaluate(async (src) => { const image = new Image(); image.src = src; await image.decode(); }, entry.poster);
          await page.locator('#tour').screenshot({ path: join(evidenceDir, name + '-player.png') });
        }
        gate.release();
        await page.locator('#tour-stage .tour-ph').waitFor();
        const failed = await tourState(page);
        assert.deepEqual([failed.videos, failed.pressed, failed.chip, failed.title, failed.link],
          [0, [key], entry.label, ERROR_TITLE[lang], manifest.tour.fallbackUrl], name + ' load failure ' + key);
        assert.equal(await page.locator('#tour-meta').isHidden(), true, name + ' meta ' + key);
        if (capture) await page.locator('#tour').screenshot({ path: join(evidenceDir, name + '-placeholder.png') });
      } else {
        const state = await tourState(page);
        assert.equal(state.videos, 0, name + ' no empty player ' + key);
        assert.ok(state.placeholder && state.chip === entry.label, name + ' placeholder ' + key);
        assert.equal(state.link, manifest.tour.fallbackUrl, name + ' fallback ' + key);
      }
    }
    // Site language and tour language are independent once the viewer picks one.
    const other = lang === 'en' ? 'ko' : 'en';
    await page.locator(`[data-lang="${other}"]`).click();
    assert.equal(await page.locator('html').getAttribute('lang'), other);
    assert.deepEqual((await tourState(page)).pressed, ['zh-Hans'], name + ' tour pick survives site language');
    if (gates.has('zh-Hans')) assert.equal((await tourState(page)).title, ERROR_TITLE[other], name + ' translated load failure');
    await page.locator(`[data-lang="${lang}"]`).click();
    const text = await page.locator('body').textContent();
    assert.doesNotMatch(text, /\b(?:tour|hero|cta|nav|ft|dl)\.[a-z0-9.]+\b/, name + ' translated labels');
    const overflow = await assertClean(page, errors, name);
    const screenshot = join(evidenceDir, name + '.png');
    await page.screenshot({ path: screenshot, fullPage: true });
    results.push({ name, overflow, errors, screenshot });
    console.log(`PASS ${name}: CTA -> install.html; 4 tour languages (${gates.size} held player -> load-error placeholder, ${TOUR_KEYS.length - gates.size} pending placeholder); no errors/overflow`);
  } finally {
    // Settle pending routes first so a failed assertion reports itself.
    for (const gate of gates.values()) gate.release();
    await context.close();
  }
}

try {
  browser = await chromium.launch({ headless: true });

  // Captions and posters: browsers skip non-default tracks, so fetch them all directly.
  {
    const languages = media.tour.languages;
    const captions = languages.flatMap((entry) => entry.tracks.map((track) => track.src));
    const posters = languages.map((entry) => entry.poster).filter(Boolean);
    assert.deepEqual([new Set(captions).size, new Set(posters).size], [8, 4], 'tour asset counts');
    for (const [paths, type] of [[captions, mime['.vtt']], [posters, mime['.jpg']]]) {
      for (const path of paths) {
        const response = await fetch(new URL(path, base + '/index.html'));
        assert.equal(response.status, 200, path);
        assert.equal(response.headers.get('content-type'), type, path);
        assert.ok((await response.arrayBuffer()).byteLength > 0, path + ' body');
      }
    }
    console.log(`PASS tour-assets: ${captions.length} captions + ${posters.length} posters served`);
  }


  // Landing page with the shipped manifest.
  for (const [size, viewport] of SIZES) {
    for (const lang of LANGS) {
      for (const theme of THEMES) {
        await landingScenario({ name: `landing-${size}-${lang}-${theme}`, manifest: media, viewport, lang, theme });
      }
    }
  }

  // The same scenario as it will run once the release cut publishes every src.
  for (const [size, viewport] of SIZES) {
    for (const lang of LANGS) {
      await landingScenario({ name: `landing-published-${size}-${lang}`, manifest: publishedMedia, serveManifest: true, viewport, lang, theme: 'dark' });
    }
  }

  // Landing page with a published-shape manifest: real <video> markup, clean swaps, load-failure fallback.
  for (const [size, viewport] of SIZES) {
    const name = `landing-media-fixture-${size}`;
    const { context, page, errors } = await open({ viewport, lang: 'en', theme: 'dark' });
    const mediaRequests = [];
    await page.route('**/media-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body: 'window.WS_MEDIA = ' + JSON.stringify(mediaFixture) + ';' }));
    await page.route(mediaBase + '**', (route) => { mediaRequests.push(route.request().url()); return route.fulfill({ status: 204 }); });
    await page.route('**/tour-fixture/*.vtt', (route) => route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00.000 --> 00:02.000\nWerkschaft\n' }));
    await page.route('**/tour-fixture/poster.svg', (route) => route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 9"><rect width="16" height="9" fill="#222"/></svg>' }));
    await page.goto(base + '/index.html', { waitUntil: 'networkidle' });
    assert.deepEqual((await tourState(page)).pressed, ['en'], name);
    assert.equal((await tourState(page)).videos, 0, name + ' EN pending placeholder');
    // Snapshot synchronously inside the click task: the media resource
    // selection runs after it, so these reads are deterministic.
    const swap = await page.evaluate(() => {
      const read = () => {
        const v = document.querySelector('#tour-stage video');
        if (!v) return null;
        return { node: v, controls: v.hasAttribute('controls'), playsinline: v.hasAttribute('playsinline'),
          preload: v.getAttribute('preload'), poster: v.getAttribute('poster'), lang: v.getAttribute('lang'),
          sources: [...v.querySelectorAll('source')].map((s) => [s.getAttribute('src'), s.getAttribute('type')]),
          tracks: [...v.querySelectorAll('track')].map((t) => [t.getAttribute('src'), t.kind, t.srclang, t.label, t.default]),
          meta: document.getElementById('tour-meta').textContent, metaHidden: document.getElementById('tour-meta').hidden };
      };
      document.querySelector('#tour-langs [data-tour-lang="ko"]').click();
      const ko = read();
      document.querySelector('#tour-langs [data-tour-lang="ja"]').click();
      const ja = read();
      const same = Boolean(ko && ja && ko.node === ja.node);
      const strip = (s) => s && Object.fromEntries(Object.entries(s).filter(([k]) => k !== 'node'));
      return { ko: strip(ko), ja: strip(ja), same, canPlayMp4: document.createElement('video').canPlayType('video/mp4') };
    });
    assert.deepEqual(swap.ko, { controls: true, playsinline: true, preload: 'metadata', poster: './tour-fixture/poster.svg', lang: 'ko',
      sources: [[mediaBase + 'werkschaft-tour-ko.mp4', 'video/mp4']],
      tracks: [['./tour-fixture/ko.vtt', 'subtitles', 'ko', '한국어', true], ['./tour-fixture/en.vtt', 'captions', 'en', 'English', false]],
      meta: '한국어 · 5:12', metaHidden: false }, name + ' KO video');
    assert.deepEqual(swap.ja, { controls: true, playsinline: true, preload: 'metadata', poster: null, lang: 'ja',
      sources: [[mediaBase + 'werkschaft-tour-ja.mp4', 'video/mp4']],
      tracks: [['./tour-fixture/ja.vtt', 'subtitles', 'ja', '日本語', true]], meta: '日本語', metaHidden: false }, name + ' JA swap');
    assert.ok(swap.same, name + ' swap reuses one player');
    // The stubbed (empty 204) media cannot play: the player falls back to the error placeholder.
    await page.locator('#tour-stage .tour-ph').waitFor();
    const failed = await tourState(page);
    assert.deepEqual([failed.videos, failed.chip, failed.title, failed.link], [0, '日本語', 'Tour video could not be loaded', LATEST], name + ' load failure');
    assert.equal(await page.locator('#tour-meta').isHidden(), true);
    await page.locator('#tour-langs [data-tour-lang="zh-Hans"]').click();
    const zh = await tourState(page);
    assert.deepEqual([zh.videos, zh.chip, zh.title], [0, '简体中文', 'Tour video coming soon'], name + ' invalid src');
    const overflow = await assertClean(page, errors, name);
    await page.locator('#tour').screenshot({ path: join(evidenceDir, name + '.png') });
    results.push({ name, overflow, errors, mediaRequests, canPlayMp4: swap.canPlayMp4 });
    console.log(`PASS ${name}: video markup + swap; ${mediaRequests.length} stubbed media requests (canPlayType mp4='${swap.canPlayMp4}'); failure -> placeholder`);
    await context.close();
  }

  // Landing page with missing or malformed media data.
  for (const [scenario, body] of [['missing', '/* unavailable */'], ['malformed', 'window.WS_MEDIA = { tour: { languages: "nope", fallbackUrl: "javascript:alert(1)" } };']]) {
    const name = `landing-media-${scenario}`;
    const { context, page, errors } = await open({ viewport: { width: 390, height: 844 } });
    await page.route('**/media-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body }));
    await page.goto(base + '/index.html', { waitUntil: 'networkidle' });
    const state = await tourState(page);
    assert.deepEqual([state.videos, state.placeholder, state.link], [0, true, LATEST], name);
    assert.equal(await page.locator('#tour-langs').isHidden(), true, name + ' no switcher');
    await assertClean(page, errors, name);
    await page.locator('#tour').screenshot({ path: join(evidenceDir, name + '.png') });
    results.push({ name, errors });
    console.log(`PASS ${name}: placeholder links GitHub Latest`);
    await context.close();
  }

  // Install page: OS tabs, the 5 user-facing formats + SUMS, signing policy.
  for (const [scenario, data] of [['actual', current], ['complete-fixture', fixture]]) {
    for (const [size, viewport] of SIZES) {
      for (const lang of LANGS) {
        for (const theme of THEMES) {
          for (const os of ['mac', 'win', 'lin']) {
            const name = `install-${scenario}-${size}-${lang}-${theme}-${os}`;
            const { context, page, errors } = await open({ viewport, lang, theme, os });
            if (scenario === 'complete-fixture') await page.route('**/release-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body: serialize(data) }));
            await page.goto(base + '/install.html', { waitUntil: 'networkidle' });
            assert.equal(await page.locator('.dl-os-tab[aria-selected="true"]').getAttribute('data-os'), os, name + ' OS detection');
            assert.equal(await page.locator('html').getAttribute('lang'), lang);
            assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
            assert.equal(await page.locator('.dl-meta-ver').textContent(), data.version);
            assert.equal(await page.locator('.links a[aria-current="page"]').getAttribute('href'), './install.html');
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
            const box = await page.evaluate(() => ({ download: document.getElementById('download').scrollWidth, box: document.getElementById('download').clientWidth }));
            assert.ok(box.download <= box.box + 1, name + ' download overflow ' + JSON.stringify(box));
            const text = await page.locator('body').textContent();
            assert.doesNotMatch(text, /dl\.(?:unavailable|unknown|win|mac|lin|sums|not|pol|pre)|inst\.|\{(?:file|ver)\}/, name + ' translated labels');
            const overflow = await assertClean(page, errors, name);
            const screenshot = join(evidenceDir, name + '.png');
            // Hide the sticky navigation in component captures so it cannot be
            // composited over a different part of a tall download section.
            await page.locator('#download').screenshot({ path: screenshot, style: '#site-nav { visibility: hidden !important; }' });
            if (scenario === 'actual' && os === 'win') {
              // Keep the sticky nav in flow at the document top so a scrolled full-page capture does not composite it mid-page.
              await page.screenshot({ path: join(evidenceDir, `install-${size}-${lang}-${theme}-page.png`), fullPage: true, style: '#site-nav { position: relative !important; }' });
            }
            results.push({ name, links, overflow, errors, screenshot });
            console.log(`PASS ${name}: ${links.length} asset links; disabled=${keys.filter((key) => !data.assets[key]).join(',') || 'none'}; no errors/overflow`);
            await context.close();
          }
        }
      }
    }
  }

  // Signing-policy deep links: install.html#security and the legacy index.html#security.
  for (const [size, viewport] of SIZES) {
    for (const path of ['/install.html#security', '/index.html#security']) {
      const name = `security-deeplink-${size}-${path.slice(1, path.indexOf('.'))}`;
      const { context, page, errors } = await open({ viewport });
      await stubPublished(page, media);
      // The legacy landing link redirects while parsing, so only wait for the commit here.
      // The redirect cancels landing requests, after which 'networkidle' may never arrive.
      await page.goto(base + path, { waitUntil: 'commit' });
      await page.waitForURL(/\/install\.html#security$/, { waitUntil: 'load' });
      await page.locator('#dl-pol-body').waitFor({ state: 'visible' });
      assert.equal(await page.locator('#dl-pol-btn').getAttribute('aria-expanded'), 'true', name);
      await assertClean(page, errors, name);
      results.push({ name, errors });
      console.log(`PASS ${name}: lands on install.html with the policy open`);
      await context.close();
    }
  }

  // Install page fallbacks: missing release data and no JavaScript.
  for (const scenario of ['missing-data', 'no-javascript']) {
    const name = `install-${scenario}`;
    const { context, page, errors } = await open({ viewport: { width: 390, height: 844 }, js: scenario !== 'no-javascript' });
    if (scenario === 'missing-data') await page.route('**/release-data.js', (route) => route.fulfill({ contentType: 'text/javascript', body: '/* unavailable */' }));
    await page.goto(base + '/install.html', { waitUntil: 'networkidle' });
    assert.equal(await page.locator('#download a[href*="/releases/download/"]').count(), 0);
    assert.equal(await page.locator('#download a[href$="/releases/latest"]').count(), 1);
    assert.equal(await page.locator('#security').count(), 1);
    await assertClean(page, errors, name);
    await page.screenshot({ path: join(evidenceDir, name + '.png'), fullPage: true });
    results.push({ name, links: [], errors });
    console.log(`PASS ${name}: no guessed asset links; GitHub Latest available`);
    await context.close();
  }

  // Landing page without JavaScript: static CTA and tour placeholder.
  {
    const name = 'landing-no-javascript';
    const { context, page, errors } = await open({ viewport: { width: 390, height: 844 }, js: false });
    await stubPublished(page, media);
    await page.goto(base + '/index.html', { waitUntil: settled(media) });
    assert.equal(await page.locator('#download a[href="./install.html"]').count(), 1);
    assert.equal(await page.locator('a#security[href="./install.html#security"]').count(), 1);
    assert.equal(await page.locator('#tour-stage video').count(), 0);
    assert.equal(await page.locator(`#tour-stage a[href="${LATEST}"]`).isVisible(), true);
    await assertClean(page, errors, name);
    await page.screenshot({ path: join(evidenceDir, name + '.png'), fullPage: true });
    results.push({ name, errors });
    console.log(`PASS ${name}: static CTA + tour placeholder`);
    await context.close();
  }

  // Retired docs page redirects to the landing page.
  {
    const name = 'docs-redirect';
    const { context, page, errors } = await open({ viewport: { width: 1440, height: 1000 } });
    await stubPublished(page, media);
    await page.goto(base + '/docs.html', { waitUntil: 'commit' });
    await page.waitForURL(/\/index\.html$/, { waitUntil: settled(media) });
    await page.locator('#hero-cta').waitFor();
    await assertClean(page, errors, name);
    results.push({ name, errors });
    console.log(`PASS ${name}: docs.html -> index.html`);
    await context.close();
  }

  // Changelog shares styles/app/i18n: chrome, toggles and layout must keep working.
  for (const [size, viewport] of SIZES) {
    for (const lang of LANGS) {
      for (const theme of THEMES) {
        const name = `changelog-${size}-${lang}-${theme}`;
        const { context, page, errors } = await open({ viewport, lang, theme });
        await page.goto(base + '/changelog.html', { waitUntil: 'networkidle' });
        await assertChrome(page, name, lang, theme);
        assert.equal(await page.locator('.cl-h1').textContent(), lang === 'en' ? 'Changelog' : '변경사항', name + ' i18n');
        const other = lang === 'en' ? 'ko' : 'en';
        await page.locator(`[data-lang="${other}"]`).click();
        assert.equal(await page.locator('.cl-h1').textContent(), other === 'en' ? 'Changelog' : '변경사항', name + ' lang switch');
        await page.locator(`[data-lang="${lang}"]`).click();
        assert.equal(await page.locator('.links a[aria-current="page"]').getAttribute('href'), './changelog.html');
        assert.ok(await page.locator('#cl-timeline > *').count() > 0, name + ' timeline rendered');
        const text = await page.locator('body').textContent();
        assert.doesNotMatch(text, /\b(?:cl|nav|ft|theme)\.[a-z0-9.]+\b/, name + ' translated labels');
        const overflow = await assertClean(page, errors, name);
        const screenshot = join(evidenceDir, name + '.png');
        await page.screenshot({ path: screenshot });
        results.push({ name, overflow, errors, screenshot });
        console.log(`PASS ${name}: nav/theme/lang work; no errors/overflow`);
        await context.close();
      }
    }
  }

  await writeFile(join(evidenceDir, 'results.json'), JSON.stringify(results, null, 2) + '\n');
  console.log(`PASS ${results.length} rendered states; evidence: ${evidenceDir}`);
} finally {
  if (browser) await browser.close();
  await new Promise((closed) => server.close(closed));
}
