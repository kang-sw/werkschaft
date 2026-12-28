#!/usr/bin/env node
// Optional rendered acceptance (headless only); use an existing Playwright installation.
// PLAYWRIGHT_MODULE=/absolute/path/to/node_modules/playwright node scripts/verify-werkschaft-site.mjs [scenario-regex]
// Node ESM ignores NODE_PATH, so the module directory is loaded through require.
// Needs ffmpeg with libvpx on PATH: the playable tour clip is generated per run and never committed.
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import vm from 'node:vm';
import { applyDefaultTimeouts } from '../agents-plugin-tool/internal/wstestutil/js/testwait.mjs';
import { CORE_ASSETS, resolveRelease, serialize } from './build-werkschaft-release-data.mjs';

const { chromium } = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE || 'playwright');
const only = new RegExp(process.argv[2] || '');
const evidenceDir = process.env.WS_SITE_EVIDENCE || join(tmpdir(), 'werkschaft-site-verification');
await mkdir(evidenceDir, { recursive: true });
const siteRoot = fileURLToPath(new URL('../site/', import.meta.url));
const siteText = (path) => readFile(join(siteRoot, path), 'utf8');

function runGlobal(source, name) {
  const sandbox = { window: {} };
  vm.runInNewContext(source, sandbox);
  // Cloned out of the vm realm, whose arrays deepStrictEqual rejects.
  return JSON.parse(JSON.stringify(sandbox.window[name]));
}
const current = runGlobal(await siteText('release-data.js'), 'WS_RELEASE');
const media = runGlobal(await siteText('media-data.js'), 'WS_MEDIA');
const { dict } = runGlobal(await siteText('i18n.js') + await siteText('changelog.js'), 'WS_I18N');
const fixtureTag = 'v0.55.0';
const fixture = (await resolveRelease({ tag_name: fixtureTag, published_at: '2099-01-01T00:00:00Z',
  assets: [...Object.values(CORE_ASSETS), 'Werkschaft-SHA256SUMS'].map((name, i) => ({
    name, state: 'uploaded', size: 12345678 + i, digest: 'sha256:' + String(i + 1).repeat(64),
    browser_download_url: `https://github.com/kang-sw/werkschaft/releases/download/${fixtureTag}/${name}`,
  })) })).data;
const REPO = 'https://github.com/kang-sw/werkschaft';
const LATEST = REPO + '/releases/latest';
const TOUR_KEYS = ['en', 'ko', 'ja', 'zh-Hans'];
const mediaBase = REPO + '/releases/download/v0.57.0-fixture/';
const publishedSrc = (entry) => {
  try { return typeof entry.src === 'string' && new URL(entry.src).protocol === 'https:'; } catch { return false; }
};

// The shipped manifest with one release URL per language, as after a release cut.
function withSources(extension, type) {
  const manifest = structuredClone(media);
  for (const entry of manifest.tour.languages) {
    entry.src = `${mediaBase}werkschaft-tour-${entry.key}.${extension}`;
    entry.type = type;
  }
  return manifest;
}
const publishedMedia = withSources('mp4', 'video/mp4');
const playableMedia = withSources('webm', 'video/webm');

// Mixed manifest: EN pending, KO/JA released (with captions, poster and duration
// on KO), ZH-Hans carrying an invalid non-https URL.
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

// Single byte ranges only. Malformed or multi-range headers fall back to the
// whole body; a range outside the body is a 416.
function rangeReply(body, type, header) {
  const headers = { 'Content-Type': type, 'Accept-Ranges': 'bytes' };
  const full = { status: 200, headers: { ...headers, 'Content-Length': String(body.length) }, body };
  const match = /^bytes=(\d*)-(\d*)$/.exec(header || '');
  if (!match || (!match[1] && !match[2])) return full;
  const [first, last] = [match[1], match[2]].map((value) => value ? Number(value) : null);
  if (first !== null && last !== null && first > last) return full;
  const start = first === null ? Math.max(0, body.length - last) : first;
  const end = first === null || last === null ? body.length - 1 : Math.min(last, body.length - 1);
  if (start > end) return { status: 416, headers: { ...headers, 'Content-Range': `bytes */${body.length}`, 'Content-Length': '0' }, body: Buffer.alloc(0) };
  return { status: 206, body: body.subarray(start, end + 1),
    headers: { ...headers, 'Content-Range': `bytes ${start}-${end}/${body.length}`, 'Content-Length': String(end + 1 - start) } };
}

const server = createServer(async (req, res) => {
  if (req.method !== 'GET' && req.method !== 'HEAD') { res.writeHead(405, { Allow: 'GET, HEAD' }).end(); return; }
  try {
    const pathname = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
    const file = resolve(siteRoot, '.' + (pathname === '/' ? '/index.html' : pathname));
    if (!file.startsWith(siteRoot)) { res.writeHead(403).end(); return; }
    const reply = rangeReply(await readFile(file), mime[extname(file)] || 'application/octet-stream', req.headers.range);
    res.writeHead(reply.status, reply.headers).end(req.method === 'HEAD' ? undefined : reply.body);
  } catch { res.writeHead(404).end(); }
});
await new Promise((ready) => server.listen(0, '127.0.0.1', ready));
const base = `http://127.0.0.1:${server.address().port}`;

const SIZES = { desktop: { width: 1440, height: 900 }, laptop: { width: 1280, height: 800 }, tablet: { width: 820, height: 1024 },
  mobile: { width: 390, height: 844 }, compact: { width: 360, height: 740 } };
const LANGS = ['en', 'ko'];
let browser;
const results = [];

// A still image long enough for every English cue, so seeks land on real cues.
let clip;
function tourClip() {
  clip ??= (async () => {
    const dir = await mkdtemp(join(tmpdir(), 'werkschaft-tour-clip-'));
    try {
      const seconds = media.tour.languages.find((entry) => entry.key === 'en').durationSec;
      const file = join(dir, 'tour.webm');
      await promisify(execFile)('ffmpeg', ['-v', 'error', '-loop', '1', '-framerate', '2', '-i', join(siteRoot, 'posters/werkschaft-tour-en.jpg'),
        '-t', String(seconds), '-vf', 'scale=320:180', '-an', '-c:v', 'libvpx', '-deadline', 'realtime', '-cpu-used', '8', '-b:v', '60k', '-g', '8', file]);
      return await readFile(file);
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  })();
  return clip;
}

// One isolated page per scenario. `run` returns the summary printed with PASS.
async function scenario(name, { viewport = SIZES.desktop, lang = 'en', motion = 'no-preference', os, js = true, touch = false }, run) {
  if (!only.test(name)) return;
  // The light system preference proves that only the dark theme exists.
  const context = await browser.newContext({ viewport, locale: lang, reducedMotion: motion, colorScheme: 'light', javaScriptEnabled: js,
    hasTouch: touch, isMobile: touch });
  applyDefaultTimeouts(context);
  const page = await context.newPage();
  const errors = [];
  const gates = new Map();
  // Nothing may reach the live network. Registered first: later routes win.
  await page.route((url) => url.origin !== base, (route) => {
    errors.push('unstubbed request ' + route.request().url());
    return route.abort();
  });
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => { if (message.type() === 'error') errors.push(message.text()); });
  page.on('response', (response) => { if (response.status() >= 400) errors.push(`${response.status()} ${response.url()}`); });
  if (os) {
    await page.addInitScript(({ platform }) => {
      Object.defineProperty(navigator, 'platform', { get: () => platform });
      Object.defineProperty(navigator, 'userAgentData', { get: () => ({ platform }) });
    }, { platform: { mac: 'MacIntel', win: 'Win32', lin: 'Linux x86_64' }[os] });
  }
  const layered = js && motion !== 'reduce' && viewport.width >= 768 && viewport.height >= 640;
  const shot = async (suffix, target = page, options = {}) => {
    const path = join(evidenceDir, `${name}${suffix ? '-' + suffix : ''}.png`);
    await target.screenshot({ path, ...options });
  };
  try {
    const summary = await run({ name, context, page, errors, gates, lang, viewport, layered, touch, shot });
    const overflow = await assertClean(page, errors, name, js);
    results.push({ name, summary, overflow });
    console.log(`PASS ${name}: ${summary}`);
  } finally {
    // Settle held routes first so a failed assertion reports itself.
    for (const gate of gates.values()) gate.release();
    await context.close();
  }
}

async function assertClean(page, errors, name, js) {
  const read = () => {
    const ids = [...document.querySelectorAll('[id]')].map((node) => node.id);
    return { viewport: innerWidth, page: document.documentElement.scrollWidth, duplicates: ids.filter((id, i) => ids.indexOf(id) !== i) };
  };
  // Without scripts the cockpit is a static shell whose repeated sprites are never pruned.
  const frames = js ? page.frames() : [page.mainFrame()];
  let overflow;
  for (const frame of frames) {
    const state = await frame.evaluate(read);
    const label = `${name} ${frame === page.mainFrame() ? 'page' : 'frame ' + frame.url()}`;
    assert.ok(state.page <= state.viewport + 1, `${label} overflow ${JSON.stringify(state)}`);
    assert.deepEqual(state.duplicates, [], label + ' duplicate ids');
    overflow ??= state;
  }
  assert.deepEqual(errors, [], name + ' browser errors');
  return overflow;
}

// Condition-based wait whose timeout names the expectation.
async function until(target, label, predicate, arg) {
  try {
    await target.waitForFunction(predicate, arg);
  } catch (error) {
    throw new Error(`${label}: ${error.message}`, { cause: error });
  }
}

const serveScript = (page, file, body) => page.route('**/' + file, (route) => route.fulfill({ contentType: 'text/javascript', body }));
const serveMedia = (page, manifest) => serveScript(page, 'media-data.js', 'window.WS_MEDIA = ' + JSON.stringify(manifest) + ';');

// Everything a visitor can read, including names exposed to assistive technology.
async function assertTranslated(page, name) {
  const copy = await page.evaluate(() => [document.title, document.body.textContent,
    ...[...document.querySelectorAll('[aria-label],[title],[placeholder]')].flatMap((node) => ['aria-label', 'title', 'placeholder'].map((key) => node.getAttribute(key) || ''))].join('\n'));
  assert.deepEqual(Object.keys(dict.en).filter((key) => key.includes('.') && copy.includes(key)), [], name + ' raw i18n keys');
  assert.doesNotMatch(copy, /\{(?:file|ver|lang|n|d|r|c)\}/, name + ' unfilled placeholders');
}

// Shared header, dark-only palette and in-place language switch.
async function assertChrome(page, name, lang, home) {
  const chrome = await page.evaluate(() => {
    const root = getComputedStyle(document.documentElement);
    return { links: [...document.querySelectorAll('#site-hdr a')].map((node) => node.getAttribute('href')),
      buttons: [...document.querySelectorAll('#site-hdr button')].map((node) => node.dataset.lang),
      current: document.querySelector('#site-hdr [aria-current="page"]').id,
      themeControls: document.querySelectorAll('#theme-toggle, [data-theme]').length,
      scheme: root.colorScheme, tokens: ['--wb-bg', '--wb-card', '--wb-muted', '--wb-fg', '--wb-pri'].map((key) => root.getPropertyValue(key).trim()) };
  });
  assert.deepEqual(chrome, { links: ['./index.html', './changelog.html', home ? '#download' : './index.html#download', REPO], buttons: ['ko', 'en'],
    current: home ? 'nav-home' : 'nav-changelog', themeControls: 0, scheme: 'dark',
    tokens: ['#141518', '#1e2024', '#2b2d32', '#e7e7e4', '#7aa2ff'] }, name + ' header and palette');
  const title = home ? 'title' : 'cl.title';
  for (const next of [lang === 'en' ? 'ko' : 'en', lang]) {
    await page.locator(`[data-lang="${next}"]`).click();
    const state = await page.evaluate(() => [document.documentElement.lang, document.title,
      ...[...document.querySelectorAll('[data-lang][aria-pressed="true"]')].map((node) => node.dataset.lang)]);
    assert.deepEqual(state, [next, dict[next][title], next], name + ' language ' + next);
    await assertTranslated(page, `${name} ${next}`);
  }
}

async function assertHero(page, name, lang) {
  const hero = await page.evaluate(() => {
    const node = document.getElementById('hero');
    const inner = node.querySelector('.hero-inner').getBoundingClientRect();
    return { controls: [...node.querySelectorAll('a, button')].map((link) => [link.getAttribute('href'), link.innerText.trim()]),
      text: node.innerText.split('\n').map((line) => line.trim()).filter(Boolean),
      height: node.getBoundingClientRect().height, viewport: innerHeight, offset: Math.abs((inner.left + inner.right) / 2 - document.documentElement.clientWidth / 2) };
  });
  const labels = [dict[lang]['hero.install'], dict[lang]['hero.tour'], 'GitHub'];
  assert.deepEqual(hero.controls, [['#download', labels[0]], ['#tour', labels[1]], [REPO, labels[2]]], name + ' three hero actions');
  assert.deepEqual(hero.text, labels, name + ' no other hero text');
  assert.ok(hero.height >= hero.viewport - 1 && hero.offset <= 1, name + ' full-height centered hero ' + JSON.stringify(hero));
}

// Stages 1-3 in document order without overlap, then the download stage. Reads
// geometry directly, so it also works while page scripts are disabled.
async function assertStacked(page, name) {
  const state = await page.evaluate(() => ({ active: document.documentElement.classList.contains('choreo-active'),
    blocks: ['#hero', '#app', '#tour', '#download'].map((id) => {
      const node = document.querySelector(id);
      const style = getComputedStyle(node);
      const content = node.querySelector('.hero-inner, .app-frame, .tour-shell, .dl-wrap').getBoundingClientRect();
      const box = node.getBoundingClientRect();
      return { id, top: box.top, bottom: box.bottom, contentTop: content.top, contentBottom: content.bottom,
        shown: style.visibility === 'visible' && style.opacity === '1' && !node.inert };
    }) }));
  assert.equal(state.active, false, name + ' static layout');
  state.blocks.forEach((block, i) => {
    assert.ok(block.shown && block.bottom - block.top > 100, `${name} ${block.id} is shown ${JSON.stringify(block)}`);
    assert.ok(block.contentTop >= block.top - 1 && block.contentBottom <= block.bottom + 1, `${name} ${block.id} holds its content ${JSON.stringify(block)}`);
    if (i) assert.ok(block.top >= state.blocks[i - 1].bottom - 1, `${name} ${block.id} overlaps the previous stage`);
  });
}

const untilLayer = (page, label, id) => until(page, `${label} settles on #${id}`, (active) => {
  if (Math.abs(document.getElementById('choreo-sticky').getBoundingClientRect().top) > 1) return false;
  return [...document.querySelectorAll('.stage-layer')].every((node) => {
    const style = getComputedStyle(node);
    return node.id === active ? !node.inert && style.visibility === 'visible' && Number(style.opacity) > 0.99
      : node.inert && style.visibility === 'hidden';
  });
}, id);

const scrollRunway = (page, fraction) => page.evaluate((part) => {
  const runway = document.getElementById('choreo-runway');
  scrollTo(0, Math.round(runway.offsetTop + part * (runway.offsetHeight - innerHeight)));
}, fraction);

async function assertLanded(page, label, hash, layered) {
  if (layered && ['#app', '#tour'].includes(hash)) {
    await untilLayer(page, label, hash.slice(1));
  } else {
    await until(page, `${label} lands on ${hash}`, ({ hash, layered }) => {
      const header = document.getElementById('site-hdr').getBoundingClientRect().bottom;
      const target = document.querySelector(hash);
      const heading = target.querySelector('h2, h3, .app-frame, .tour-shell').getBoundingClientRect();
      const atEnd = scrollY + innerHeight >= document.documentElement.scrollHeight - 2;
      const top = target.getBoundingClientRect().top;
      const placed = hash === '#download' ? top <= header + 6 : top <= header + 6 || atEnd;
      const clear = !layered || [...document.querySelectorAll('.stage-layer')].every((node) => node.inert && node.getBoundingClientRect().bottom <= 1);
      return location.hash === hash && placed && heading.top >= header && heading.top < innerHeight && clear;
    }, { hash, layered });
  }
  if (layered) assert.equal(await page.evaluate(() => document.activeElement.id), hash.slice(1), `${label} focuses ${hash}`);
}

async function assertChoreography({ page, name, shot }) {
  await untilLayer(page, name, 'hero');
  // Native scrolling: one wheel delta moves the page by exactly that delta.
  const travel = await page.evaluate(() => document.getElementById('choreo-runway').offsetHeight - innerHeight);
  await page.mouse.move(200, 300);
  await page.mouse.wheel(0, travel / 2);
  await until(page, name + ' native wheel scroll', (expected) => Math.abs(scrollY - expected) <= 1, travel / 2);
  await untilLayer(page, name, 'app');
  await shot('app');
  for (const [part, from, to] of [[0.205, 'hero', 'app'], [0.71, 'app', 'tour']]) {
    await scrollRunway(page, part);
    await until(page, `${name} crossfade ${from} -> ${to}`, (ids) => {
      const layers = [...document.querySelectorAll('.stage-layer')];
      const blended = layers.filter((node) => { const value = Number(getComputedStyle(node).opacity); return value > 0.05 && value < 0.95; });
      return blended.map((node) => node.id).join() === ids.join() && layers.filter((node) => !node.inert).length === 1;
    }, [from, to]);
  }
  await scrollRunway(page, 1);
  await untilLayer(page, name, 'tour');
  await shot('tour');
  await scrollRunway(page, 0);
  await untilLayer(page, name + ' reversed', 'hero');
}

async function tourState(page) {
  return page.evaluate(() => ({
    pressed: [...document.querySelectorAll('#tour-langs [aria-pressed="true"]')].map((node) => node.getAttribute('data-tour-lang')),
    videos: document.querySelectorAll('#tour-stage video').length,
    controls: document.querySelectorAll('.tour-controls, .tour-cc, .tour-caption-box').length,
    placeholder: Boolean(document.querySelector('#tour-stage .tour-ph')),
    chip: document.querySelector('#tour-stage .tour-ph-chip')?.textContent || '',
    title: document.querySelector('#tour-stage .tour-ph-t')?.textContent || '',
    link: document.querySelector('#tour-stage .tour-ph a')?.getAttribute('href') || '',
  }));
}

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

// One gate per published language: the empty 204 is held until release().
// Call before navigating, since tour.js mounts the page language during load.
async function gatePublished(page, manifest, gates) {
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
}

// Scenarios that do not inspect the player still answer a published source.
async function openShipped({ page, gates }, path) {
  await gatePublished(page, media, gates);
  for (const gate of gates.values()) gate.release();
  await page.goto(base + path, { waitUntil: 'load' });
}

// Holds the cockpit document, which keeps the page load event pending.
async function gateCockpit(page, gates) {
  const requested = deferred();
  const released = deferred();
  await page.route('**/stage2-cockpit.html', async (route) => {
    requested.resolve();
    await released.promise;
    await route.continue().catch(() => {});
  });
  gates.set('cockpit', { requested: requested.promise, release: released.resolve });
}

// Frame callbacks run in order, so a callback the page queued earlier has finished too.
const nextFrame = (page) => page.evaluate(() => new Promise((done) => { requestAnimationFrame(done); }));

const position = (page) => page.evaluate(() => ({ y: scrollY, focus: document.activeElement.id || document.activeElement.localName }));

// Opens a fragment link with the load event held, past the page's correction of the native scroll.
async function openHeld(page, name, hash, gate, layered) {
  await page.goto(base + '/index.html' + hash, { waitUntil: 'domcontentloaded' });
  await gate.requested;
  await nextFrame(page);
  await assertLanded(page, name, hash, layered);
}

// Lets the held load event finish, then returns the position after the next frame.
async function finishLoad(page, name, gates) {
  assert.notEqual(await page.evaluate(() => document.readyState), 'complete', name + ' load is still pending');
  for (const gate of gates.values()) gate.release();
  await page.waitForLoadState('load');
  await nextFrame(page);
  return position(page);
}

const clock = (seconds) => `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;

async function assertHeldPlayer(page, gate, entry, name) {
  // Losing the race to the error card means the request was never held.
  const held = await Promise.race([
    gate.requested.then(() => true),
    page.locator('#tour-stage .tour-ph').waitFor().then(() => false),
  ]);
  assert.ok(held, name + ' media request held ' + entry.key);
  const player = await page.evaluate(() => {
    const video = document.querySelector('#tour-stage video');
    const attrs = (node, keys) => keys.map((key) => node.getAttribute(key));
    const meta = document.getElementById('tour-meta');
    return {
      videos: document.querySelectorAll('#tour-stage video').length,
      placeholder: Boolean(document.querySelector('#tour-stage .tour-ph')),
      video: attrs(video, ['controls', 'playsinline', 'preload', 'poster', 'lang']),
      sources: [...video.querySelectorAll('source')].map((node) => attrs(node, ['src', 'type'])),
      tracks: [...video.querySelectorAll('track')].map((node) => [...attrs(node, ['src', 'srclang', 'label', 'kind']), node.hasAttribute('default')]),
      options: [...document.querySelectorAll('select.tour-cc option')].map((node) => node.value),
      seek: document.querySelector('.tour-seek').disabled, time: document.querySelector('.tour-time').textContent,
      meta: meta.textContent, metaHidden: meta.hidden,
    };
  });
  assert.deepEqual(player, { videos: 1, placeholder: false, video: [null, '', 'metadata', entry.poster, entry.htmlLang],
    sources: [[entry.src, entry.type]], tracks: entry.tracks.map((track) => [track.src, track.srclang, track.label, track.kind, track.default]),
    options: [...entry.tracks.map((track) => track.srclang), 'off'], seek: true, time: `0:00 / ${clock(entry.durationSec)}`,
    meta: `${entry.label} · ${clock(entry.durationSec)}`, metaHidden: false }, name + ' published player ' + entry.key);
}

// The tour switcher, driven by `manifest`. A null src expects the pending
// placeholder; a published src expects a player while its request is held, then
// the load-error placeholder.
async function assertTourSwitcher({ page, name, gates, lang, shot }, manifest) {
  const labels = await page.locator('#tour-langs [data-tour-lang]').evaluateAll((nodes) => nodes.map((node) => node.getAttribute('data-tour-lang')));
  assert.deepEqual(labels, TOUR_KEYS, name + ' tour switcher');
  assert.deepEqual((await tourState(page)).pressed, [lang], name + ' tour follows site language');
  // Page language first: tour.js keeps a failed language failed for the session.
  // zh-Hans stays last for the pick-survives check below.
  for (const key of [lang, ...TOUR_KEYS.filter((other) => other !== lang)]) {
    const entry = manifest.tour.languages.find((language) => language.key === key);
    const gate = gates.get(key);
    await page.locator(`#tour-langs [data-tour-lang="${key}"]`).click();
    if (gate) {
      await assertHeldPlayer(page, gate, entry, name);
      if (key === lang) await shot('held', page.locator('#tour'));
      gate.release();
      await page.locator('#tour-stage .tour-ph').waitFor();
    }
    assert.deepEqual(await tourState(page), { pressed: [key], videos: 0, controls: 0, placeholder: true, chip: entry.label,
      title: dict[lang][gate ? 'tour.err.t' : 'tour.ph.t'], link: manifest.tour.fallbackUrl }, name + ' placeholder ' + key);
    assert.equal(await page.locator('#tour-meta').isHidden(), true, name + ' meta ' + key);
  }
  // Site language and tour language are independent once the viewer picks one.
  const other = lang === 'en' ? 'ko' : 'en';
  await page.locator(`[data-lang="${other}"]`).click();
  const state = await tourState(page);
  assert.deepEqual([state.pressed, state.title], [['zh-Hans'], dict[other][gates.has('zh-Hans') ? 'tour.err.t' : 'tour.ph.t']], name + ' tour pick survives site language');
  await page.locator(`[data-lang="${lang}"]`).click();
}

async function cockpitFrames(page) {
  const shell = await (await page.locator('#ws-live-frame').elementHandle()).contentFrame();
  const board = await (await shell.waitForSelector('iframe.sframe', { state: 'attached' })).contentFrame();
  await board.locator('#convo').waitFor();
  return { shell, board };
}

async function assertCockpit({ page, name, viewport, shot }) {
  const { shell, board } = await cockpitFrames(page);
  const html = (await shell.content()) + (await board.content());
  for (const harness of ['claude', 'codex', 'agy', 'pi']) assert.ok(html.includes(`data-h="${harness}"`), `${name} ${harness} badge`);
  assert.equal(await shell.locator('#r-rail .rs').count(), 4, name + ' fixture sessions');

  const rail = (open) => until(shell, `${name} rail ${open ? 'opens' : 'closes'}`, (expected) => {
    const node = document.getElementById('rail');
    const box = node.getBoundingClientRect();
    // While it slides, the rail still covers the menu button, so wait for either end.
    const visible = getComputedStyle(node).visibility === 'visible';
    const settled = expected ? visible && box.left >= 0 && box.right <= innerWidth : !visible;
    return settled && document.getElementById('railbtn').getAttribute('aria-expanded') === String(expected);
  }, open);
  await shell.locator('#railbtn').click();
  await rail(true);
  await shot('rail', page.locator('#app-frame'));
  await shell.locator('#rscrim').click({ position: { x: await shell.evaluate(() => innerWidth) - 12, y: 300 } });
  await rail(false);
  await shell.locator('#railbtn').click();
  await rail(true);
  await shell.locator('#r-rail .rs .rid', { hasText: 'ledger-reconciliation' }).click();
  await rail(false);
  const picked = await shell.evaluate(() => ({ project: document.querySelector('.top .tph-r1').textContent, session: document.querySelector('.top .snm.lbl').textContent,
    current: document.querySelectorAll('#r-rail .rs.cur').length }));
  assert.ok(picked.project === 'billing-core' && picked.session === 'ledger-reconciliation' && picked.current === 1, `${name} session selection ${JSON.stringify(picked)}`);

  // On narrow frames the bar is clipped on its left, so press its visible right end.
  const toggleUsage = async () => {
    const toggle = shell.locator('.usage-toggle');
    const box = await toggle.boundingBox();
    await toggle.click({ position: { x: box.width - 24, y: box.height / 2 } });
  };
  const popovers = async (label, usage, agents) => {
    await shell.locator('div.rpop.usage-pop').waitFor({ state: usage ? 'visible' : 'hidden' });
    await board.locator('#agpop').waitFor({ state: agents ? 'visible' : 'hidden' });
    assert.deepEqual([await shell.locator('.usage-toggle').getAttribute('aria-expanded'), await board.locator('#sbadge').getAttribute('aria-expanded')],
      [String(usage), String(agents)], `${name} ${label}`);
  };
  await toggleUsage();
  await popovers('usage opens', true, false);
  const fit = await shell.evaluate(() => { const box = document.querySelector('div.rpop.usage-pop').getBoundingClientRect(); return [box.left, box.top, innerWidth - box.right, innerHeight - box.bottom]; });
  assert.ok(fit.every((gap) => gap >= 0), `${name} usage popover stays inside ${fit}`);
  await shell.locator('.up-axis-seg .up-as-opt[data-v="timeline"]').click();
  assert.equal(await shell.locator('.up-axis-seg .up-as-opt[data-v="timeline"]').getAttribute('aria-selected'), 'true', name + ' usage tab');
  await shot('usage', page.locator('#app-frame'));
  await page.keyboard.press('Escape');
  await popovers('Escape closes usage', false, false);
  await board.locator('#sbadge').click();
  await popovers('agent tree opens', false, true);
  await shot('agents', page.locator('#app-frame'));
  await toggleUsage();
  await popovers('usage replaces the agent tree', true, false);
  await shell.locator('#sse').click();
  await popovers('outside click closes usage', false, false);
  await board.locator('#agcompact').click();
  await popovers('compact island opens the agent tree', false, true);
  await page.keyboard.press('Escape');
  await popovers('Escape closes the agent tree', false, false);

  const width = await board.evaluate(() => innerWidth);
  const boardTab = board.locator('[data-cv-right="board"]');
  if (width >= 1100) {
    assert.ok(await board.locator('#convo').isVisible() && await board.locator('#bcol').isVisible() && await boardTab.isHidden(), name + ' split view');
  } else {
    assert.ok(await board.locator('#convo').isVisible() && await board.locator('#bcol').isHidden(), name + ' chat first');
    await boardTab.click();
    await board.locator('#bcol').waitFor();
    assert.ok(await board.locator('#convo').isHidden(), name + ' board replaces chat');
    assert.equal(await boardTab.getAttribute('aria-selected'), 'true', name + ' board tab');
  }
  const aligned = await board.evaluate(() => {
    const [column, gallery] = ['bcol', 'bgal'].map((id) => document.getElementById(id).getBoundingClientRect());
    return { width: column.width, gap: Math.max(Math.abs(column.left - gallery.left), Math.abs(column.width - gallery.width)),
      fit: document.querySelector('.board-toolbar').getAttribute('data-toolbar-fit') };
  });
  assert.ok(aligned.gap <= 1, `${name} pinned gallery follows the board ${JSON.stringify(aligned)}`);
  assert.equal(aligned.fit, aligned.width < 420 ? 'tight' : aligned.width < 540 ? 'dropdown' : aligned.width < 660 ? 'compact' : null, name + ' board toolbar');
  const option = (key) => board.locator(`#item-1 .opt[data-opt="${key}"]`);
  for (const [key, other] of [['b', 'a'], ['a', 'b']]) {
    await option(key).click();
    assert.deepEqual([await option(key).getAttribute('aria-pressed'), await option(other).getAttribute('aria-pressed'), await board.locator('#reply-text').inputValue()],
      ['true', 'false', `<wb:answers>\n01=${key}\n</wb:answers>`], `${name} policy option ${key}`);
  }
  await shot('board', page.locator('#app-frame'));
  if (width < 1100) {
    await board.locator('[data-tab-id="main"]').click();
    await board.locator('#convo').waitFor();
    assert.ok(await board.locator('#bcol').isHidden(), name + ' back to chat');
  }
  return `${viewport.width}px page -> ${width}px frame: rail, usage, agent tree, ${width < 1100 ? 'chat|board tabs' : 'split view'}, policy reply`;
}

function parseCues(vtt) {
  const seconds = (stamp) => stamp.split(':').reduce((total, part) => total * 60 + Number(part), 0);
  return vtt.trim().split(/\n\n+/).slice(1).map((block) => {
    const [timing, ...lines] = block.split('\n');
    const [start, end] = timing.split(' --> ').map(seconds);
    return { start, end, text: lines.join('\n') };
  });
}

// Whole seconds (the seek step) that sit well inside a cue of every given track.
function sharedCueSeconds(tracks, duration) {
  return Array.from({ length: Math.floor(duration) }, (_, second) => second)
    .filter((second) => tracks.every((cues) => cues.some((cue) => cue.start + 0.1 <= second && second <= cue.end - 0.1)));
}
const cueAt = (cues, second) => cues.find((cue) => cue.start <= second && second < cue.end).text;

async function assertCaption(page, label, srclang, text) {
  await until(page, `${label} caption "${text}"`, ({ srclang, text }) => {
    const box = document.querySelector('.tour-caption-box');
    return !box.hidden && box.lang === srclang && box.textContent === text && !box.getAnimations().length;
  }, { srclang, text });
  const look = await page.evaluate(() => {
    const box = document.querySelector('.tour-caption-box');
    const style = getComputedStyle(box);
    const [rect, stage, controls] = [box, document.getElementById('tour-stage'), document.querySelector('.tour-controls')].map((node) => node.getBoundingClientRect());
    return { em: [style.paddingLeft, style.paddingRight].map((value) => parseFloat(value) / parseFloat(style.fontSize)),
      background: style.backgroundColor, font: style.fontFamily.split(',')[0],
      inside: rect.left >= stage.left && rect.right <= stage.right && rect.top >= stage.top && rect.bottom <= controls.top && rect.width > 0,
      modes: Object.fromEntries([...document.querySelectorAll('.tour-video track')].map((node) => [node.srclang, node.track.mode])),
      selected: document.querySelector('select.tour-cc').value };
  });
  assert.ok(look.em.every((value) => Math.abs(value - 1) < 0.01), `${label} 1em inline padding ${look.em}`);
  assert.equal(look.background, 'rgba(10, 14, 24, 0.88)', label + ' caption box');
  assert.ok(look.inside, label + ' caption sits above the controls inside the stage');
  assert.equal(look.selected, srclang, label + ' subtitle selection');
  for (const [key, mode] of Object.entries(look.modes)) assert.equal(mode, key === srclang ? 'hidden' : 'disabled', `${label} ${key} track mode`);
  return look.font;
}

// The top bar only switches the dubbed video, and nothing of the player is cut
// off: by the fixed-height sticky stage when layered, else by the page width.
async function assertTourBar(page, name, layered) {
  const bar = await page.evaluate((layered) => {
    const box = (node) => { const { left, top, right, bottom } = node.getBoundingClientRect(); return { left, top, right, bottom }; };
    const top = document.querySelector('.tour-bar-top');
    const clip = layered ? box(document.getElementById('choreo-sticky')) : { left: 0, top: -Infinity, right: innerWidth, bottom: Infinity };
    if (layered) clip.top = document.getElementById('site-hdr').getBoundingClientRect().bottom;
    return { children: [...top.children].map((node) => node.id),
      controls: [...top.querySelectorAll('button, select, input, a, [tabindex]')].map((node) => [node.localName, node.dataset.tourLang]),
      pickers: [...document.querySelectorAll('#tour select')].map((node) => [node.className, Boolean(node.closest('.tour-controls'))]),
      clipped: ['.tour-shell', '.tour-bar-top', '#tour-stage', '.tour-controls', '#tour-meta', ...[...top.querySelectorAll('button')].map((node) => `[data-tour-lang="${node.dataset.tourLang}"]`)]
        .map((selector) => ({ selector, ...box(document.querySelector(selector)) }))
        .filter((rect) => rect.left < clip.left - 0.5 || rect.right > clip.right + 0.5 || rect.top < clip.top - 0.5 || rect.bottom > clip.bottom + 0.5) };
  }, layered);
  assert.deepEqual(bar, { children: ['tour-langs'], controls: TOUR_KEYS.map((key) => ['button', key]), pickers: [['tour-cc', true]], clipped: [] }, name + ' tour bar');
}

// Every control stays inside the stage, in one row and without overlap.
async function assertControlRow(page, label) {
  const bad = await page.evaluate(() => {
    const stage = document.getElementById('tour-stage').getBoundingClientRect();
    const row = document.querySelector('.tour-ctrl-row');
    const boxes = [...row.children, ...row.querySelectorAll('select'), document.querySelector('.tour-seek')]
      .map((node) => ({ name: node.className, inRow: node.parentElement === row, box: node.getBoundingClientRect() }));
    const found = boxes.filter(({ box }) => !box.width || !box.height || box.left < stage.left - 0.5 || box.right > stage.right + 0.5
      || box.top < stage.top - 0.5 || box.bottom > stage.bottom + 0.5).map(({ name, box }) => `${name} leaves the stage: ${box.left}..${box.right} in ${stage.left}..${stage.right}`);
    const inRow = boxes.filter((entry) => entry.inRow);
    inRow.slice(1).forEach(({ name, box }, i) => { if (box.left < inRow[i].box.right - 0.5) found.push(`${name} overlaps ${inRow[i].name}`); });
    if (row.scrollWidth > row.clientWidth) found.push(`row overflows: ${row.scrollWidth} > ${row.clientWidth}`);
    return found;
  });
  assert.deepEqual(bad, [], label + ' control row');
}

// Renders every cue in a copy of the caption box beside the real one. The copy
// is gone again before the page can paint or run any other script.
async function assertTwoLineCues(page, name, tracks) {
  const measure = (samples) => page.evaluate((samples) => {
    const real = document.querySelector('.tour-caption-box');
    const stage = document.getElementById('tour-stage').getBoundingClientRect();
    const copy = real.cloneNode(false);
    copy.hidden = false;
    real.after(copy);
    try {
      return samples.map(({ srclang, text }) => {
        copy.lang = srclang;
        copy.textContent = text;
        const style = getComputedStyle(copy);
        const box = copy.getBoundingClientRect();
        const height = box.height - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
        return { lines: Math.round(height / parseFloat(style.lineHeight) * 100) / 100,
          overflow: copy.scrollWidth > copy.clientWidth || copy.scrollHeight > copy.clientHeight || box.left < stage.left || box.right > stage.right || box.top < stage.top };
      });
    } finally {
      copy.remove();
    }
  }, samples);
  // The measurement itself has to tell two lines from three.
  assert.deepEqual((await measure(['a', 'a\nb', 'a\nb\nc'].map((text) => ({ srclang: 'en', text })))).map((look) => Math.round(look.lines)), [1, 2, 3], name + ' line measurement');
  const samples = tracks.flatMap(({ srclang, cues }) => cues.map(({ text }, i) => ({ srclang, text, cue: i + 1 })));
  const looks = await measure(samples);
  const bad = samples.flatMap(({ srclang, cue, text }, i) => (looks[i].lines > 2.05 || looks[i].overflow
    ? [`${srclang} cue ${cue}: ${looks[i].lines} lines${looks[i].overflow ? ', overflows' : ''}: ${JSON.stringify(text)}`] : []));
  assert.equal(looks.length, samples.length);
  assert.equal(bad.length, 0, `${name} captions over two lines or outside the box:\n${bad.join('\n')}`);
  assert.equal(await page.locator('.tour-caption-box').count(), 1, name + ' measuring copy removed');
  return samples.length;
}

const seekTo = (page, second) => page.locator('.tour-seek').fill(String(second));

// The English tour with an ephemeral clip over ranged https responses.
async function openPlayable({ page, name, layered }) {
  const body = await tourClip();
  const served = [];
  const srcs = playableMedia.tour.languages.map((entry) => entry.src);
  await page.route((url) => srcs.includes(url.href), (route) => {
    const range = route.request().headers().range;
    const { status, headers, body: part } = rangeReply(body, 'video/webm', range);
    served.push({ range, status });
    // A source swap may already have dropped the request.
    return route.fulfill({ status, headers, body: part }).catch(() => {});
  });
  await serveMedia(page, playableMedia);
  await page.goto(base + '/index.html#tour', { waitUntil: 'load' });
  await assertLanded(page, name, '#tour', layered);
  // Start from English in either page language, for its 11 subtitle tracks.
  await page.locator('#tour-langs [data-tour-lang="en"]').click();
  await until(page, name + ' metadata', () => document.querySelector('.tour-video').readyState >= 1 && !document.querySelector('.tour-seek').disabled);
  return served;
}

async function assertPlayback(s) {
  const { page, name, lang, viewport, layered, shot } = s;
  const served = await openPlayable(s);
  const cues = new Map();
  for (const entry of playableMedia.tour.languages) {
    for (const track of entry.tracks) cues.set(track.src, parseCues(await siteText(track.src)));
  }
  const [english, ...others] = playableMedia.tour.languages;
  const tracks = english.tracks.map((track) => ({ ...track, cues: cues.get(track.src) }));
  const opening = tracks[0].cues.slice(0, 2).map((cue) => cue.text);
  const t = dict[lang];
  assert.deepEqual(await page.locator('.tour-cc option').evaluateAll((nodes) => nodes.map((node) => [node.value, node.textContent])),
    [...tracks.map((track) => [track.srclang, track.label]), ['off', t['tour.off']]], name + ' subtitle choices');
  assert.equal(tracks.length, 11, name + ' English subtitle tracks');
  await assertTourBar(page, name, layered);

  // Playing through the first two cues proves that real cuechange events draw the box.
  await page.evaluate(() => {
    window.wsShown = [];
    const video = document.querySelector('.tour-video');
    video.textTracks[0].addEventListener('cuechange', () => {
      const text = document.querySelector('.tour-caption-box').textContent;
      if (text) window.wsShown.push(text);
    });
  });
  const play = page.locator('.tour-play');
  assert.equal(await play.getAttribute('aria-label'), t['tour.play'], name + ' play label');
  await play.click();
  await until(page, name + ' cuechange captions during playback', (expected) => expected.every((text, i) => window.wsShown[i] === text), opening);
  assert.equal(await play.getAttribute('aria-label'), t['tour.pause'], name + ' pause label');
  // The controls may have hidden while the opening cues played.
  await page.locator('.tour-video').hover();
  await play.click();
  await until(page, name + ' paused', () => document.querySelector('.tour-video').paused);

  // Pausing keeps every later comparison on a fixed frame.
  const seconds = sharedCueSeconds(tracks.map((track) => track.cues), english.durationSec);
  const [middle, last] = [seconds[Math.floor(seconds.length / 2)], seconds.at(-1)];
  assert.ok(middle > 60 && last > 240, `${name} shared cue seconds ${middle}, ${last}`);
  const fonts = [];
  for (const second of [middle, last]) {
    await seekTo(page, second);
    await until(page, `${name} seek ${second}`, (expected) => {
      const video = document.querySelector('.tour-video');
      return !video.seeking && Math.abs(video.currentTime - expected) < 0.01;
    }, second);
    assert.equal(await page.locator('.tour-time').textContent(), `${clock(second)} / ${clock(english.durationSec)}`, name + ' time');
    for (const track of tracks) {
      await page.locator('select.tour-cc').selectOption(track.srclang);
      fonts.push(await assertCaption(page, `${name} ${second}s`, track.srclang, cueAt(track.cues, second)));
      // Covers every native label, the longest one included.
      if (second === middle) await assertControlRow(page, `${name} ${track.srclang}`);
      if (second === middle) await shot('caption-' + track.srclang, page.locator('#tour-stage'));
      if (second === middle && track.srclang === 'en') await shot('stage', page.locator('#tour'));
    }
  }
  // Five caption fonts; the Latin and Cyrillic additions inherit the page font.
  assert.equal(new Set(fonts).size, 5, `${name} caption font priorities ${fonts}`);
  const fontOf = (srclang) => fonts[tracks.findIndex((track) => track.srclang === srclang)];
  assert.equal(new Set(['en', 'ko', 'ja', 'zh-Hans', 'zh-Hant'].map(fontOf)).size, 5, `${name} distinct caption fonts ${fonts}`);
  const pageFont = await page.evaluate(() => getComputedStyle(document.getElementById('tour-stage')).fontFamily.split(',')[0]);
  for (const srclang of ['es', 'fr', 'de', 'pt-BR', 'ru', 'it']) assert.equal(fontOf(srclang), pageFont, `${name} ${srclang} inherits the page font`);
  // The narrowest supported screen decides whether authored lines fit.
  const fitted = viewport.width === SIZES.compact.width ? await assertTwoLineCues(page, name, tracks) : 0;
  await page.locator('select.tour-cc').selectOption('off');
  await page.locator('.tour-caption-box').waitFor({ state: 'hidden' });
  assert.deepEqual(await page.evaluate(() => [[...document.querySelector('.tour-video').textTracks].map((track) => track.mode),
    document.querySelector('select.tour-cc').value]), [tracks.map(() => 'disabled'), 'off'], name + ' subtitles off');
  await assertControlRow(page, name + ' off');
  await page.locator('select.tour-cc').selectOption('ja');

  // Volume and mute.
  const audio = () => page.evaluate(() => { const video = document.querySelector('.tour-video'); return [video.volume, video.muted, Number(document.querySelector('.tour-volume').value), document.querySelector('.tour-mute').getAttribute('aria-label')]; });
  await page.locator('.tour-volume').fill('0.4');
  await until(page, name + ' volume', () => document.querySelector('.tour-video').volume === 0.4);
  await page.locator('.tour-mute').click();
  await until(page, name + ' mute', () => Number(document.querySelector('.tour-volume').value) === 0);
  assert.deepEqual(await audio(), [0.4, true, 0, t['tour.unmute']], name + ' muted');
  await page.locator('.tour-mute').click();
  await until(page, name + ' unmute', () => Number(document.querySelector('.tour-volume').value) === 0.4);
  assert.deepEqual(await audio(), [0.4, false, 0.4, t['tour.mute']], name + ' unmuted');

  // Container fullscreen keeps the caption box and the controls on screen.
  const full = page.locator('.tour-fullscreen');
  const ja = tracks.find((track) => track.srclang === 'ja');
  await full.click();
  await until(page, name + ' container fullscreen', () => {
    const box = document.getElementById('tour-stage').getBoundingClientRect();
    return document.fullscreenElement?.id === 'tour-stage' && Math.abs(box.width - innerWidth) <= 1 && Math.abs(box.height - innerHeight) <= 1;
  });
  await assertCaption(page, name + ' fullscreen', 'ja', cueAt(ja.cues, last));
  assert.equal(await full.getAttribute('aria-label'), t['tour.exit'], name + ' fullscreen label');
  // The box must be painted over the video, not just laid out over it.
  const covered = await page.evaluate(() => {
    const box = document.querySelector('.tour-caption-box');
    box.style.pointerEvents = 'auto';
    const rect = box.getBoundingClientRect();
    const hit = document.elementFromPoint((rect.left + rect.right) / 2, (rect.top + rect.bottom) / 2) === box;
    box.style.pointerEvents = '';
    return hit;
  });
  assert.ok(covered, name + ' fullscreen caption is on top');
  await shot('fullscreen');
  await full.click();
  await until(page, name + ' fullscreen exit', () => !document.fullscreenElement);
  if (layered) await untilLayer(page, name + ' after fullscreen', 'tour');
  else await assertLanded(page, name + ' after fullscreen', '#tour', layered);

  // The page language retranslates the controls without touching the video.
  const other = lang === 'en' ? 'ko' : 'en';
  await page.evaluate(() => { window.wsVideo = document.querySelector('.tour-video'); });
  await page.locator(`[data-lang="${other}"]`).click();
  assert.equal(await play.getAttribute('aria-label'), dict[other]['tour.play'], name + ' translated controls');
  await assertCaption(page, name + ' after page language', 'ja', cueAt(ja.cues, last));
  await page.locator(`[data-lang="${lang}"]`).click();

  for (const entry of others) {
    await page.locator(`#tour-langs [data-tour-lang="${entry.key}"]`).click();
    const track = entry.tracks.find((candidate) => candidate.default);
    const [second] = sharedCueSeconds([cues.get(track.src)], english.durationSec);
    await seekTo(page, second);
    await assertCaption(page, `${name} ${entry.key} video`, track.srclang, cueAt(cues.get(track.src), second));
    assert.deepEqual(await page.evaluate(() => [document.querySelector('.tour-video') === window.wsVideo, window.wsVideo.volume, document.querySelectorAll('select.tour-cc').length, document.querySelectorAll('select.tour-cc option').length]),
      [true, 0.4, 1, entry.tracks.length + 1], `${name} ${entry.key} swap keeps one player and its volume`);
  }
  assert.ok(served.length >= 4 && served.every((request) => request.status === 206 && request.range), `${name} ranged media ${JSON.stringify(served)}`);
  return `cuechange captions, ${tracks.length} EN tracks + Off, ${fitted ? `${fitted} cues within two lines, ` : ''}seek ${middle}s/${last}s, volume, fullscreen, 4 videos; ${served.length} ranged 206 responses`;
}

const TOUR_IDLE_MS = 2500;
// Page time is frozen while the idle controls are checked, so only runFor
// lets the idle timer advance. Video playback and CSS transitions stay real.
const freeze = (page) => page.clock.pauseAt(Date.now() + 3_600_000);

// Shown means painted and pressable. Hidden means a press reaches the video.
async function assertControls(page, label, shown) {
  await until(page, `${label}: controls ${shown ? 'shown' : 'hidden'}`, (expected) => {
    const stage = document.getElementById('tour-stage');
    const controls = stage.querySelector('.tour-controls');
    if (stage.getAnimations({ subtree: true }).length) return false;
    const { visibility, opacity } = getComputedStyle(controls);
    const box = controls.querySelector('.tour-play').getBoundingClientRect();
    const hit = document.elementFromPoint((box.left + box.right) / 2, (box.top + box.bottom) / 2);
    return expected ? visibility === 'visible' && opacity === '1' && controls.contains(hit)
      : visibility === 'hidden' && opacity === '0' && hit === stage.querySelector('.tour-video');
  }, shown);
  assert.equal(await page.locator('.tour-play').isVisible(), shown, `${label}: play button visibility`);
}
// Hiding a focused control blurs it, which can bring the bar straight back, so
// a brief hide counts as a failure too.
async function assertStays(page, label, ms) {
  const hides = () => page.evaluate(() => window.wsHides);
  const before = await hides();
  await page.clock.runFor(ms);
  await assertControls(page, label, true);
  assert.equal(await hides(), before, `${label}: never hidden`);
}
async function assertIdleHides(page, label) {
  await assertControls(page, label, true);
  await assertStays(page, `${label} before the idle time`, TOUR_IDLE_MS - 1);
  await page.clock.runFor(1);
  await assertControls(page, `${label} after the idle time`, false);
}
const assertHeld = (page, label) => assertStays(page, `${label} held`, TOUR_IDLE_MS * 10);

// The caption box once a cue is drawn and its transition has ended.
async function captionBox(page, label) {
  await until(page, label + ' caption', () => {
    const box = document.querySelector('.tour-caption-box');
    return !box.hidden && !box.getAnimations().length;
  });
  return page.evaluate(() => {
    const [box, stage, controls] = ['.tour-caption-box', '#tour-stage', '.tour-controls'].map((selector) => document.querySelector(selector).getBoundingClientRect());
    return { bottom: box.bottom, top: box.top, stageTop: stage.top, stageBottom: stage.bottom, controlsTop: controls.top, text: document.querySelector('.tour-caption-box').textContent };
  });
}

// One pass over every way to keep, lose and regain the controls. It starts and
// ends with the video playing and the controls hidden.
async function idleRound({ page, name, touch, shot }, mode, cdp) {
  const label = (text) => `${name} ${mode} ${text}`;
  const video = page.locator('.tour-video');
  const press = (selector) => (touch ? page.locator(selector).tap() : page.locator(selector).click());
  const center = async (selector) => {
    const box = await page.locator(selector).boundingBox();
    return [box.x + box.width / 2, box.y + box.height / 2];
  };
  // The upper part of the frame is clear of captions and controls.
  const tapVideo = async () => {
    const box = await video.boundingBox();
    const at = [box.x + box.width / 2, box.y + box.height / 4];
    await (touch ? page.touchscreen.tap(...at) : page.mouse.click(...at));
  };
  const reveal = async () => {
    if (touch) return tapVideo();
    const box = await video.boundingBox();
    await page.mouse.move(box.x + box.width / 3, box.y + box.height / 4);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 4);
  };
  const playing = (expected) => until(page, label(expected ? 'plays' : 'pauses'), (value) => window.wsTour.findLast((type) => ['play', 'pause'].includes(type)) === (value ? 'play' : 'pause')
    && document.querySelector('.tour-video').paused === !value, expected);
  const focused = () => page.evaluate(() => { const node = document.activeElement; return document.querySelector('.tour-controls').contains(node) ? node.className : ''; });

  // Captions follow the bar down and come back up with it.
  await reveal();
  await assertControls(page, label('revealed'), true);
  await playing(true);
  const above = await captionBox(page, label('shown'));
  await assertIdleHides(page, label('playing'));
  const below = await captionBox(page, label('hidden'));
  assert.ok(above.bottom <= above.controlsTop, `${label('caption clears the bar')} ${JSON.stringify(above)}`);
  assert.ok(below.bottom > below.controlsTop && below.bottom < below.stageBottom && below.top >= below.stageTop, `${label('caption uses the freed area')} ${JSON.stringify(below)}`);
  assert.equal(below.controlsTop, above.controlsTop, label('hiding keeps the layout'));
  await shot(mode + '-hidden', page.locator('#tour-stage'));
  await reveal();
  await assertControls(page, label('revealed again'), true);
  await playing(true);
  assert.equal((await captionBox(page, label('shown again'))).bottom, above.bottom, label('caption returns'));

  // Focus left behind by a pointer does not hold the bar.
  const muted = await page.evaluate(() => document.querySelector('.tour-video').muted);
  await press('.tour-mute');
  await until(page, label('mute'), (before) => window.wsTour.at(-1) === 'volumechange' && document.querySelector('.tour-video').muted !== before, muted);
  assert.equal(await focused(), 'tour-mute', label('pointer focus'));
  await assertIdleHides(page, label('pointer focus'));

  // Tab from the hidden state lands in the bar and holds it.
  await page.keyboard.press('Tab');
  assert.notEqual(await focused(), '', label('Tab reaches the hidden controls'));
  await assertControls(page, label('Tab'), true);
  await assertHeld(page, label('keyboard focus'));
  for (let steps = 0; await focused(); steps++) {
    assert.ok(steps < 7, label('Shift+Tab leaves the controls'));
    await page.keyboard.press('Shift+Tab');
  }
  await assertIdleHides(page, label('keyboard focus left'));

  // Mouse: the click pauses. Touch: the first tap reveals, the second pauses.
  if (touch) {
    // The browser can hit-test a tap again when synthesizing the mouse click.
    for (const selector of ['.tour-play', '.tour-seek']) {
      const tap = label(`first tap over hidden ${selector}`);
      const [x, y, start] = await page.locator(selector).evaluate((node) => {
        const box = node.getBoundingClientRect();
        // Aim far from the current position so an accidental seek fires input.
        const fraction = node.type === 'range' ? (node.valueAsNumber < node.max / 2 ? 0.8 : 0.2) : 0.5;
        return [box.left + box.width * fraction, box.top + box.height / 2, window.wsTour.length];
      });
      await page.touchscreen.tap(x, y);
      await assertControls(page, tap, true);
      assert.equal(await video.evaluate((node) => node.paused), false, tap);
      assert.deepEqual(await page.evaluate((from) => window.wsTour.slice(from), start), ['click'], tap);
      await assertIdleHides(page, tap);
    }
    await tapVideo();
    await assertControls(page, label('first tap'), true);
    await until(page, label('first tap click'), () => window.wsTour.at(-1) === 'click');
    assert.equal(await video.evaluate((node) => node.paused), false, label('first tap keeps playing'));
  }
  await tapVideo();
  await playing(false);
  await assertHeld(page, label('paused'));
  await tapVideo();
  await playing(true);
  await assertIdleHides(page, label('resumed'));

  // A held slider, also after the video has caught up with it.
  await reveal();
  await assertControls(page, label('before dragging'), true);
  const [x, y] = await center('.tour-seek');
  const finger = (type, ...points) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: points.map(([px, py]) => ({ x: px, y: py })) });
  const from = await page.evaluate(() => window.wsTour.length);
  const caughtUp = () => until(page, label('seek'), (start) => window.wsTour.slice(start).at(-1) === 'seeked' && !document.querySelector('.tour-video').seeking, from);
  if (touch) {
    await finger('touchStart', [x, y]);
    await finger('touchMove', [x + 40, y]);
  } else {
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 40, y);
  }
  await caughtUp();
  await assertHeld(page, label('dragging'));
  await (touch ? finger('touchEnd') : page.mouse.up());
  await caughtUp();
  await assertIdleHides(page, label('drag released'));

  // The caption picker holds the bar until a choice is made.
  await reveal();
  await assertControls(page, label('before picking'), true);
  await press('select.tour-cc');
  assert.equal(await focused(), 'tour-cc', label('picker focus'));
  await assertHeld(page, label('picker open'));
  const next = await page.locator('select.tour-cc').inputValue() === 'en' ? 'ja' : 'en';
  await page.locator('select.tour-cc').selectOption(next);
  await assertIdleHides(page, label('caption picked'));
  assert.equal(await page.locator('select.tour-cc').inputValue(), next, label('caption choice'));
}

async function assertIdleControls(s) {
  const { page, context, name, layered, touch } = s;
  await page.clock.install();
  await openPlayable(s);
  assert.equal(await page.evaluate(() => matchMedia('(pointer: coarse)').matches), touch, name + ' primary pointer');
  const english = playableMedia.tour.languages[0];
  const cues = await Promise.all(english.tracks.map(async (track) => parseCues(await siteText(track.src))));
  const seconds = sharedCueSeconds(cues, english.durationSec);
  await page.evaluate(() => {
    window.wsTour = [];
    window.wsHides = 0;
    const stage = document.getElementById('tour-stage');
    new MutationObserver((records) => {
      if (stage.classList.contains('is-controls-hidden') || records.some((record) => record.oldValue.includes('is-controls-hidden'))) window.wsHides++;
    }).observe(stage, { attributeFilter: ['class'], attributeOldValue: true });
    const video = document.querySelector('.tour-video');
    // Registered after the player's own listeners, so each entry is handled.
    for (const type of ['play', 'pause', 'seeking', 'seeked', 'volumechange', 'click']) video.addEventListener(type, () => window.wsTour.push(type));
    stage.querySelector('.tour-seek').addEventListener('input', () => window.wsTour.push('input'));
    // Slow playback keeps one cue on screen while the caption is measured.
    video.playbackRate = 0.0625;
  });
  await freeze(page);
  await seekTo(page, seconds[Math.floor(seconds.length / 2)]);
  await until(page, name + ' first seek', () => window.wsTour.at(-1) === 'seeked');
  await assertHeld(page, name + ' before playback');
  await (touch ? page.locator('.tour-play').tap() : page.locator('.tour-play').click());
  await until(page, name + ' playing', () => window.wsTour.at(-1) === 'play');
  await assertIdleHides(page, name + ' first play');

  const cdp = touch ? await context.newCDPSession(page) : null;
  await idleRound(s, 'inline', cdp);
  const toggle = async (expanded) => {
    const box = await page.locator('.tour-video').boundingBox();
    const at = [box.x + box.width / 2, box.y + box.height / 4];
    await (touch ? page.touchscreen.tap(...at) : page.mouse.move(...at));
    await assertControls(page, `${name} fullscreen button`, true);
    await (touch ? page.locator('.tour-fullscreen').tap() : page.locator('.tour-fullscreen').click());
    await until(page, `${name} fullscreen ${expanded}`, (expected) => {
      const { width, height } = document.getElementById('tour-stage').getBoundingClientRect();
      return expected ? document.fullscreenElement?.id === 'tour-stage' && Math.abs(width - innerWidth) <= 1 && Math.abs(height - innerHeight) <= 1
        : !document.fullscreenElement;
    }, expanded);
  };
  await toggle(true);
  await assertIdleHides(page, name + ' entered fullscreen');
  await idleRound(s, 'fullscreen', cdp);
  await toggle(false);
  await page.clock.resume();
  if (layered) await untilLayer(page, name + ' after fullscreen', 'tour');
  return `inline and fullscreen: idle hide, caption shift, Tab, ${touch ? 'first and second tap' : 'mouse click'}, pause, drag and picker holds`;
}

const OS_FORMATS = { mac: ['macDmg'], win: ['winSetup', 'winMsi', 'winPortable'], lin: ['linuxAppImage'] };
const VERIFY = { mac: (file) => `shasum -a 256 ${file}`, win: (file) => `Get-FileHash .\\${file} -Algorithm SHA256`, lin: (file) => `sha256sum ${file}` };

async function assertDownloads({ page, name, lang, viewport, shot }, data, os) {
  const t = dict[lang];
  const order = await page.locator('.dl-wrap > *').evaluateAll((nodes) => nodes.map((node) => ({ id: node.id || node.className, top: node.getBoundingClientRect().top, bottom: node.getBoundingClientRect().bottom })));
  assert.deepEqual(order.map((card) => card.id), ['dl-head', 'prebuilt-binaries', 'build-from-source', 'security'], name + ' card order');
  assert.ok(order.every((card, i) => !i || card.top >= order[i - 1].bottom), name + ' cards stack vertically');
  assert.equal(await page.locator('.dl-os-tab[aria-selected="true"]').getAttribute('data-os'), os, name + ' OS detection');
  assert.equal(await page.locator('#dl-release').textContent(), data.version, name + ' version');
  const summary = page.locator('#dl-verify-details summary');
  let links = [];
  // Every OS in page, ending on the detected one.
  for (const next of [...Object.keys(OS_FORMATS).filter((key) => key !== os), os]) {
    await page.locator(`.dl-os-tab[data-os="${next}"]`).click();
    // Language changes keep the selected OS.
    await page.locator(`[data-lang="${lang === 'en' ? 'ko' : 'en'}"]`).click();
    await page.locator(`[data-lang="${lang}"]`).click();
    assert.equal(await page.locator('.dl-os-tab[aria-selected="true"]').getAttribute('data-os'), next, `${name} ${next} survives language`);
    const keys = OS_FORMATS[next];
    const rows = await page.locator('#dl-stage [data-format]').evaluateAll((nodes) => nodes.map((node) => {
      const box = node.getBoundingClientRect();
      const row = node.parentElement;
      const style = getComputedStyle(row);
      return { key: node.dataset.format, href: node.getAttribute('href'), disabled: Boolean(node.disabled), text: node.textContent.trim(), color: getComputedStyle(node).backgroundColor,
        left: box.left, top: box.top, width: box.width, content: row.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight),
        nested: row.querySelectorAll('button button, button a, a button').length };
    }));
    assert.deepEqual(rows.map((row) => row.key), keys, `${name} ${next} formats`);
    for (const row of rows) {
      const asset = data.assets[row.key];
      assert.deepEqual([row.href, row.disabled, row.text, row.nested], asset ? [asset.url, false, asset.name, 0] : [null, true, t['dl.unavailable.short'], 0], `${name} ${row.key}`);
      if (asset) assert.equal(row.color, ['winMsi', 'winPortable'].includes(row.key) ? 'rgb(53, 78, 117)' : 'rgb(37, 99, 235)', `${name} ${row.key} color`);
      assert.ok(Math.abs(row.width - (viewport.width > 680 ? 314 : row.content)) <= 1, `${name} ${row.key} width ${JSON.stringify(row)}`);
      assert.ok(Math.abs(row.left - rows[0].left) <= 1, `${name} ${row.key} alignment`);
    }
    assert.ok(rows.every((row, i) => !i || row.top > rows[i - 1].top), `${name} ${next} vertical rows`);
    assert.equal(await page.locator('.dl-fmt-tag').count(), next === 'win' && data.assets.winSetup ? 1 : 0, `${name} ${next} recommended badge`);
    for (const key of keys.filter((candidate) => data.assets[candidate])) {
      const asset = data.assets[key];
      if (next === 'win') {
        await page.locator(`[data-win-fmt="${key}"]`).click();
        assert.equal(await page.locator('.dl-fmt-row[data-selected="true"] [data-format]').getAttribute('data-format'), key, `${name} ${key} row`);
      }
      assert.deepEqual([await page.locator('#dl-sha-val').textContent(), await page.locator('#dl-cmd').textContent()], [asset.sha256, VERIFY[next](asset.name)], `${name} ${key} verification`);
      if (!await page.locator('#dl-cmd').isVisible()) await summary.click();
      assert.equal(await page.locator('#dl-cmd').isVisible(), true, `${name} ${key} verification opens`);
      assert.equal(await page.locator('#dl-chmod').isVisible(), next === 'lin', `${name} ${key} chmod`);
      if (next === 'lin') assert.equal(await page.locator('#dl-chmod').textContent(), 'chmod +x ' + asset.name);
    }
    assert.equal(await page.locator('#dl-verify-details').isVisible(), keys.some((key) => data.assets[key]), `${name} ${next} verification availability`);
    assert.equal(await page.locator('#dl-sums').getAttribute('href'), data.assets.sha256sums?.url ?? null, name + ' SHA256SUMS');
    links = links.concat(await page.locator('#download a[href*="/releases/download/"]').evaluateAll((nodes) => nodes.map((node) => node.href)));
    if (next !== os || next === 'win') await shot(next, page.locator('#prebuilt-binaries'), { style: '#site-hdr { visibility: hidden !important; }' });
  }
  assert.ok(links.every((link) => link.includes(`/download/${data.version}/`)), name + ' one release');
  assert.ok(!links.some((link) => link.includes('app.tar.gz')), name + ' no updater archive');
  assert.doesNotMatch(await page.locator('#download').innerText(), /curl[^\n]*\|\s*(?:ba)?sh|install\.sh|ws-mcp/, name + ' no command-line installer');
  const box = await page.locator('#download').evaluate((node) => [node.scrollWidth, node.clientWidth]);
  assert.ok(box[0] <= box[1] + 1, `${name} download overflow ${box}`);
  await assertTranslated(page, name);
  return new Set(links).size;
}

async function assertCopy({ context, page, name, lang }) {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: base });
  for (const [button, source] of [['#bfs-copy-btn', '#bfs-prompt-text'], ['#dl-copy-sha', '#dl-sha-val'], ['#dl-copy-cmd', '#dl-cmd']]) {
    if (!await page.locator(button).isVisible()) await page.locator('#dl-verify-details summary').click();
    await page.locator(button).click();
    await until(page, `${name} ${button} feedback`, ({ button, copied }) => document.querySelector(button).textContent === copied, { button, copied: dict[lang]['dl.copied'] });
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), await page.locator(source).textContent(), `${name} ${button} clipboard`);
  }
  const prompt = await page.locator('#bfs-prompt-text').textContent();
  assert.ok(prompt === dict[lang]['bfs.prompt'] && prompt.includes(REPO) && !prompt.includes('\n'), name + ' source prompt');
  await until(page, name + ' copy button resets', (label) => document.querySelector('#dl-copy-cmd').textContent === label, dict[lang]['dl.copy']);
  const chips = await page.locator('.bfs-chip').evaluateAll((nodes) => nodes.map((node) => [node.textContent, node.classList.contains('is-opt')]));
  assert.deepEqual(chips, [['Go 1.23+', false], ['Node.js 24+', false], ['Python 3', false], ['Rust / Cargo 1.95+', true]], name + ' prerequisites');
}

try {
  browser = await chromium.launch({ headless: true });

  // Captions and posters: browsers skip unselected tracks, so fetch them all directly.
  if (only.test('tour-assets')) {
    const languages = media.tour.languages;
    const captions = languages.flatMap((entry) => entry.tracks.map((track) => track.src));
    const posters = languages.map((entry) => entry.poster).filter(Boolean);
    assert.deepEqual([new Set(captions).size, new Set(posters).size], [17, 4], 'tour asset counts');
    for (const [paths, type] of [[captions, mime['.vtt']], [posters, mime['.jpg']]]) {
      for (const path of paths) {
        const response = await fetch(new URL(path, base + '/index.html'));
        assert.deepEqual([response.status, response.headers.get('content-type')], [200, type], path);
        assert.ok((await response.arrayBuffer()).byteLength > 0, path + ' body');
      }
    }
    results.push({ name: 'tour-assets' });
    console.log(`PASS tour-assets: ${captions.length} captions + ${posters.length} posters served`);
  }

  if (only.test('server-ranges')) {
    const url = base + '/posters/werkschaft-tour-en.jpg';
    const file = await readFile(join(siteRoot, 'posters/werkschaft-tour-en.jpg'));
    const size = file.length;
    for (const [range, status, start, end] of [[null, 200, 0, size - 1], ['bytes=0-9', 206, 0, 9], ['bytes=100-', 206, 100, size - 1], ['bytes=-7', 206, size - 7, size - 1],
      [`bytes=5-${size + 50}`, 206, 5, size - 1], ['bytes=9-2', 200, 0, size - 1], ['bytes=0-1,4-5', 200, 0, size - 1], [`bytes=${size}-`, 416], ['bytes=-0', 416]]) {
      for (const method of ['GET', 'HEAD']) {
        const response = await fetch(url, { method, headers: range ? { Range: range } : {} });
        const label = `${method} ${range}`;
        const length = status === 416 ? 0 : end - start + 1;
        const contentRange = { 200: null, 206: `bytes ${start}-${end}/${size}`, 416: `bytes */${size}` }[status];
        assert.deepEqual([response.status, response.headers.get('accept-ranges'), response.headers.get('content-range'), response.headers.get('content-length')],
          [status, 'bytes', contentRange, String(length)], label);
        const expected = method === 'HEAD' || status === 416 ? Buffer.alloc(0) : file.subarray(start, end + 1);
        assert.ok(expected.equals(Buffer.from(await response.arrayBuffer())), label + ' body');
      }
    }
    assert.equal((await fetch(url, { method: 'POST' })).status, 405, 'POST');
    results.push({ name: 'server-ranges' });
    console.log('PASS server-ranges: GET/HEAD 200, 206, 416 and rejected methods');
  }

  // The shipped landing page: layered scrolling on roomy screens, static stack elsewhere.
  for (const [size, viewport] of Object.entries({ ...SIZES, short: { width: 1280, height: 600 } })) {
    for (const lang of LANGS) {
      for (const motion of ['no-preference', 'reduce']) {
        // Phones and short screens are static either way; keep one reduced phone pass.
        if (motion === 'reduce' && ['compact', 'short'].includes(size)) continue;
        await scenario(`landing-${size}-${lang}${motion === 'reduce' ? '-reduced' : ''}`, { viewport, lang, motion }, async (s) => {
          const { page, name, layered, shot } = s;
          await openShipped(s, '/index.html');
          await assertChrome(page, name, lang, true);
          await assertHero(page, name, lang);
          await shot('hero');
          if (layered) await assertChoreography(s);
          else await assertStacked(page, name);
          assert.equal(await page.locator('#ws-live-frame').getAttribute('title'), dict[lang]['app.title'], name + ' cockpit title');
          await page.locator('#cta-tour').click();
          await assertLanded(page, name, '#tour', layered);
          if (!media.tour.languages.some(publishedSrc)) await assertTourSwitcher(s, media);
          if (!layered) await shot('page', page, { fullPage: true });
          const published = media.tour.languages.filter(publishedSrc).length;
          return `${layered ? 'layered native scroll' : 'static stack'}, 3 hero actions, dark header, ${published} published tours, ${media.tour.languages.length - published} tour placeholders`;
        });
      }
    }
  }

  // Crossing a threshold switches the layout both ways without a reload.
  await scenario('landing-layout-switch', {}, async (s) => {
    const { page, name } = s;
    await openShipped(s, '/index.html');
    await scrollRunway(page, 0.5);
    await untilLayer(page, name, 'app');
    for (const [label, leave, back] of [
      ['narrow', () => page.setViewportSize({ width: 700, height: 900 }), () => page.setViewportSize(SIZES.desktop)],
      ['short', () => page.setViewportSize({ width: 1440, height: 600 }), () => page.setViewportSize(SIZES.desktop)],
      ['reduced motion', () => page.emulateMedia({ reducedMotion: 'reduce' }), () => page.emulateMedia({ reducedMotion: 'no-preference' })],
    ]) {
      await leave();
      await until(page, `${name} ${label} static`, () => !document.documentElement.classList.contains('choreo-active'));
      await assertStacked(page, `${name} ${label}`);
      await back();
      await until(page, `${name} ${label} layered`, () => document.documentElement.classList.contains('choreo-active'));
      await scrollRunway(page, 0.5);
      await untilLayer(page, `${name} after ${label}`, 'app');
    }
    return 'narrow, short and reduced motion fall back to the stack and return';
  });

  // Hash jumps: direct loads, in-page links, repeated links and history.
  for (const [label, options] of [['desktop', {}], ['tablet', { viewport: SIZES.tablet }], ['mobile', { viewport: SIZES.mobile }],
    ['short', { viewport: { width: 1280, height: 600 } }], ['reduced', { motion: 'reduce' }]]) {
    for (const hash of ['#app', '#tour', '#download', '#security']) {
      await scenario(`jump-${label}-${hash.slice(1)}`, options, async (s) => {
        const { page, name, layered } = s;
        await openShipped(s, '/index.html' + hash);
        await assertLanded(page, name + ' direct', hash, layered);
        if (hash === '#app') return 'direct load';
        const link = page.locator({ '#tour': '#cta-tour', '#download': '#hdr-dl', '#security': '.footer-links a[href="#security"]' }[hash]);
        for (const pass of ['first', 'repeated']) {
          // The hero link sits at the top; the other links stay reachable from anywhere.
          await page.evaluate(() => scrollTo(0, 0));
          if (layered) await untilLayer(page, `${name} ${pass}`, 'hero');
          if (pass === 'first') await page.evaluate(() => history.replaceState(null, '', location.pathname));
          await link.click();
          await assertLanded(page, `${name} ${pass} link`, hash, layered);
        }
        await page.evaluate(() => { location.hash = '#app'; });
        await assertLanded(page, name + ' leaves', '#app', layered);
        await page.goBack();
        await assertLanded(page, name + ' history', hash, layered);
        return 'direct load, link, repeated link and back';
      });
    }
  }

  // A slow cockpit or tour video delays the load event. The page must not move
  // a visitor who acted meanwhile, yet still correct an untouched fragment link.
  const wheel = async (page, name) => {
    const { y } = await position(page);
    await page.mouse.move(720, 450);
    await page.mouse.wheel(0, 700);
    await until(page, name + ' wheel scroll', (expected) => Math.abs(scrollY - expected) <= 1, y + 700);
  };
  for (const [label, hash, act] of [
    ['wheel', '#tour', wheel],
    // Over the cockpit the wheel event stays in the frame and only the scroll reaches the page.
    ['frame-wheel', '#app', wheel],
    ['media-wheel', '#tour', wheel],
    ['focus', '#download', async (page, name) => {
      await page.keyboard.press('Tab');
      await until(page, name + ' moves focus', () => !['download', ''].includes(document.activeElement.id));
    }],
  ]) {
    await scenario(`late-load-${label}`, {}, async (s) => {
      const { page, name, gates, layered } = s;
      const held = label === 'media-wheel' ? 'en' : 'cockpit';
      await serveMedia(page, held === 'en' ? publishedMedia : media);
      if (held === 'en') await gatePublished(page, publishedMedia, gates);
      else {
        await gatePublished(page, media, gates);
        for (const gate of gates.values()) gate.release();
        await gateCockpit(page, gates);
      }
      await openHeld(page, name, hash, gates.get(held), layered);
      await act(page, name);
      const before = await position(page);
      assert.deepEqual(await finishLoad(page, name, gates), before, name + ' keeps scroll and focus');
      return `held ${held}, position ${before.y} and focus kept`;
    });
  }

  await scenario('late-load-untouched', {}, async (s) => {
    const { page, name, gates, layered } = s;
    await serveMedia(page, media);
    await gatePublished(page, media, gates);
    for (const gate of gates.values()) gate.release();
    await gateCockpit(page, gates);
    await openHeld(page, name, '#tour', gates.get('cockpit'), layered);
    // Late content above the runway, without the browser's own scroll anchoring.
    await page.evaluate(() => {
      document.documentElement.style.overflowAnchor = document.body.style.overflowAnchor = 'none';
      const spacer = document.createElement('div');
      spacer.style.height = '300px';
      document.getElementById('choreo-runway').before(spacer);
    });
    const before = await position(page);
    assert.deepEqual(await finishLoad(page, name, gates), { y: before.y + 300, focus: 'tour' }, name + ' corrects late layout');
    await assertLanded(page, name + ' after late layout', '#tour', layered);
    return 'fresh link corrected after late layout';
  });

  for (const label of ['reload', 'history']) {
    await scenario(`late-load-restored-${label}`, {}, async (s) => {
      const { page, name, gates, layered } = s;
      await openShipped(s, '/index.html#tour');
      await assertLanded(page, name, '#tour', layered);
      await wheel(page, name);
      const { y } = await position(page);
      if (label === 'history') await page.goto(base + '/changelog.html', { waitUntil: 'load' });
      await gateCockpit(page, gates);
      await (label === 'history' ? page.goBack({ waitUntil: 'domcontentloaded' }) : page.reload({ waitUntil: 'domcontentloaded' }));
      // A page kept in the back/forward cache would skip loading entirely.
      assert.equal(await page.evaluate(() => performance.getEntriesByType('navigation')[0].type), label === 'history' ? 'back_forward' : 'reload');
      const after = await finishLoad(page, name, gates);
      // Nothing is focused: the active element is the body, whose id is `top`.
      assert.ok(Math.abs(after.y - y) <= 1 && after.focus === 'top', `${name} restores ${y}: ${JSON.stringify(after)}`);
      return `restored to ${after.y} without focus`;
    });
  }

  for (const [size, viewport] of Object.entries(SIZES)) {
    await scenario(`cockpit-${size}`, { viewport }, async (s) => {
      await openShipped(s, '/index.html#app');
      await assertLanded(s.page, s.name, '#app', s.layered);
      return assertCockpit(s);
    });
  }

  // The landing tour as it will run once the release cut publishes every src,
  // with each media request held and then failed.
  for (const size of ['desktop', 'mobile']) {
    for (const lang of LANGS) {
      await scenario(`tour-held-${size}-${lang}`, { viewport: SIZES[size], lang }, async (s) => {
        const { page, name, gates, layered } = s;
        await serveMedia(page, publishedMedia);
        await gatePublished(page, publishedMedia, gates);
        // A held media request delays the load event.
        await page.goto(base + '/index.html#tour', { waitUntil: 'domcontentloaded' });
        await assertLanded(page, name, '#tour', layered);
        // Without MP4 support the source is skipped and no request can be held.
        assert.notEqual(await page.evaluate(() => document.createElement('video').canPlayType('video/mp4')), '', name + ' needs a browser build that requests video/mp4');
        await assertTourSwitcher(s, publishedMedia);
        await assertTranslated(page, name);
        return `${gates.size} held players -> load-error placeholders`;
      });
    }
  }

  for (const [size, viewport] of Object.entries(SIZES)) {
    for (const lang of LANGS) {
      await scenario(`tour-playable-${size}-${lang}`, { viewport, lang }, assertPlayback);
    }
  }

  for (const [size, touch] of [['desktop', false], ['compact', true]]) {
    await scenario(`tour-idle-${size}-en`, { viewport: SIZES[size], touch }, assertIdleControls);
  }

  // A mixed manifest: real <video> markup, clean swaps, load-failure fallback.
  for (const size of ['desktop', 'mobile']) {
    await scenario(`tour-mixed-${size}`, { viewport: SIZES[size], motion: 'reduce' }, async ({ page, name, shot }) => {
      const mediaRequests = [];
      await serveMedia(page, mediaFixture);
      await page.route(mediaBase + '**', (route) => { mediaRequests.push(route.request().url()); return route.fulfill({ status: 204 }); });
      await page.route('**/tour-fixture/*.vtt', (route) => route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00.000 --> 00:02.000\nWerkschaft\n' }));
      await page.route('**/tour-fixture/poster.svg', (route) => route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 9"><rect width="16" height="9" fill="#222"/></svg>' }));
      await page.goto(base + '/index.html', { waitUntil: 'load' });
      const pending = await tourState(page);
      assert.deepEqual([pending.pressed, pending.videos], [['en'], 0], name + ' EN pending placeholder');
      // Snapshot synchronously inside the click task: the media resource
      // selection runs after it, so these reads are deterministic.
      const swap = await page.evaluate(() => {
        const read = () => {
          const video = document.querySelector('#tour-stage video');
          const meta = document.getElementById('tour-meta');
          return { node: video, video: ['controls', 'playsinline', 'preload', 'poster', 'lang'].map((key) => video.getAttribute(key)),
            sources: [...video.querySelectorAll('source')].map((node) => [node.getAttribute('src'), node.getAttribute('type')]),
            tracks: [...video.querySelectorAll('track')].map((node) => [node.getAttribute('src'), node.kind, node.srclang, node.label, node.default]),
            meta: meta.textContent, metaHidden: meta.hidden };
        };
        document.querySelector('#tour-langs [data-tour-lang="ko"]').click();
        const { node: first, ...ko } = read();
        document.querySelector('#tour-langs [data-tour-lang="ja"]').click();
        const { node: second, ...ja } = read();
        return { ko, ja, same: first === second };
      });
      assert.deepEqual(swap.ko, { video: [null, '', 'metadata', './tour-fixture/poster.svg', 'ko'], sources: [[mediaBase + 'werkschaft-tour-ko.mp4', 'video/mp4']],
        tracks: [['./tour-fixture/ko.vtt', 'subtitles', 'ko', '한국어', true], ['./tour-fixture/en.vtt', 'captions', 'en', 'English', false]],
        meta: '한국어 · 5:12', metaHidden: false }, name + ' KO video');
      assert.deepEqual(swap.ja, { video: [null, '', 'metadata', null, 'ja'], sources: [[mediaBase + 'werkschaft-tour-ja.mp4', 'video/mp4']],
        tracks: [['./tour-fixture/ja.vtt', 'subtitles', 'ja', '日本語', true]], meta: '日本語', metaHidden: false }, name + ' JA swap');
      assert.ok(swap.same, name + ' swap reuses one player');
      // The empty 204 media cannot play: the player falls back to the error placeholder.
      await page.locator('#tour-stage .tour-ph').waitFor();
      const failed = await tourState(page);
      assert.deepEqual([failed.videos, failed.chip, failed.title, failed.link], [0, '日本語', dict.en['tour.err.t'], LATEST], name + ' load failure');
      assert.equal(await page.locator('#tour-meta').isHidden(), true, name + ' meta');
      await page.locator('#tour-langs [data-tour-lang="zh-Hans"]').click();
      const zh = await tourState(page);
      assert.deepEqual([zh.videos, zh.chip, zh.title], [0, '简体中文', dict.en['tour.ph.t']], name + ' invalid src');
      await shot('', page.locator('#tour'));
      return `video markup + swap; ${mediaRequests.length} stubbed media requests; failure -> placeholder`;
    });
  }

  for (const [kind, body] of [['missing', '/* unavailable */'], ['malformed', 'window.WS_MEDIA = { tour: { languages: "nope", fallbackUrl: "javascript:alert(1)" } };']]) {
    await scenario(`tour-data-${kind}`, { viewport: SIZES.mobile }, async ({ page, name, shot }) => {
      await serveScript(page, 'media-data.js', body);
      await page.goto(base + '/index.html', { waitUntil: 'load' });
      const state = await tourState(page);
      assert.deepEqual([state.videos, state.placeholder, state.link], [0, true, LATEST], name);
      assert.equal(await page.locator('#tour-langs').isHidden(), true, name + ' no switcher');
      await shot('', page.locator('#tour'));
      return 'placeholder links GitHub Latest';
    });
  }

  // Stage 4: OS tabs, the 5 user-facing formats + SUMS, source build, signing policy.
  for (const [kind, data] of [['actual', current], ['complete', fixture]]) {
    for (const [size, viewport] of Object.entries(SIZES)) {
      for (const lang of LANGS) {
        for (const os of Object.keys(OS_FORMATS)) {
          await scenario(`download-${kind}-${size}-${lang}-${os}`, { viewport, lang, os }, async (s) => {
            if (kind === 'complete') await serveScript(s.page, 'release-data.js', serialize(data));
            await openShipped(s, '/index.html#download');
            await assertLanded(s.page, s.name, '#download', s.layered);
            const links = await assertDownloads(s, data, os);
            if (kind === 'complete' && os === 'win') {
              for (const [key, color] of [['winSetup', 'rgb(59, 116, 240)'], ['winMsi', 'rgb(63, 92, 136)'], ['winPortable', 'rgb(63, 92, 136)']]) {
                await s.page.locator(`[data-format="${key}"]`).hover();
                await until(s.page, `${s.name} ${key} hover`, ({ key, color }) => getComputedStyle(document.querySelector(`[data-format="${key}"]`)).backgroundColor === color, { key, color });
              }
              await assertCopy(s);
              await s.shot('', s.page.locator('#download'), { style: '#site-hdr { visibility: hidden !important; }' });
            }
            const missing = Object.values(OS_FORMATS).flat().filter((key) => !data.assets[key]);
            return `${links} asset links; disabled=${missing.join(',') || 'none'}`;
          });
        }
      }
    }
  }

  for (const [kind, body] of [['missing', '/* unavailable */'], ['malformed', 'window.WS_RELEASE = { version: "latest", assets: [] };']]) {
    for (const [size, viewport] of [['desktop', SIZES.desktop], ['mobile', SIZES.mobile]]) {
      await scenario(`download-data-${kind}-${size}`, { viewport }, async (s) => {
        const { page, name, layered, shot } = s;
        await serveScript(page, 'release-data.js', body);
        await openShipped(s, '/index.html#download');
        await assertLanded(page, name, '#download', layered);
        for (const [os, keys] of Object.entries(OS_FORMATS)) {
          await page.locator(`.dl-os-tab[data-os="${os}"]`).click();
          assert.deepEqual(await page.locator('#dl-stage [data-format]').evaluateAll((nodes) => nodes.map((node) => [node.dataset.format, node.disabled, node.textContent])),
            keys.map((key) => [key, true, dict.en['dl.unavailable.short']]), `${name} ${os}`);
        }
        assert.equal(await page.locator('#download a[href*="/releases/download/"]').count(), 0, name + ' no guessed links');
        assert.equal(await page.locator('#download a[href$="/releases/latest"]').count(), 1, name + ' single Latest fallback');
        assert.ok(await page.locator('#dl-sha').isHidden() && await page.locator('#dl-verify-details').isHidden(), name + ' no digest');
        await shot('', page.locator('#prebuilt-binaries'));
        return 'no guessed asset links; GitHub Latest available';
      });
    }
  }

  // Retired pages and deep links, with and without scripts.
  for (const [size, viewport] of [['desktop', SIZES.desktop], ['mobile', SIZES.mobile]]) {
    for (const [from, to, js] of [['install.html', '#download', true], ['install.html#security', '#security', true], ['docs.html', '', true],
      ['install.html', '#download', false], ['docs.html', '', false]]) {
      await scenario(`redirect-${size}-${from.replace('.html', '').replace('#', '-')}${js ? '' : '-no-js'}`, { viewport, js }, async (s) => {
        const { page, name, gates, layered } = s;
        await gatePublished(page, media, gates);
        for (const gate of gates.values()) gate.release();
        // The page redirects while parsing, so only wait for the commit here.
        await page.goto(`${base}/${from}`, { waitUntil: 'commit' });
        await page.waitForURL(`${base}/index.html${to}`, { waitUntil: 'load' });
        if (to && js) await assertLanded(page, name, to, layered);
        else assert.ok(await page.locator(to || '#hero').isVisible(), name + ' target');
        return `${from} -> index.html${to}`;
      });
    }
  }

  // Without scripts every stage stays readable and links to GitHub Latest.
  for (const [size, viewport] of [['desktop', SIZES.desktop], ['mobile', SIZES.mobile]]) {
    await scenario(`landing-no-js-${size}`, { viewport, js: false }, async (s) => {
      const { page, name, shot } = s;
      await openShipped(s, '/index.html');
      await assertStacked(page, name);
      await assertHero(page, name, 'en');
      assert.equal(await page.locator('#tour-stage video').count(), 0, name + ' no player');
      assert.ok(await page.locator(`#tour-stage a[href="${LATEST}"]`).isVisible() && await page.locator(`#dl-release[href="${LATEST}"]`).isVisible(), name + ' Latest links');
      assert.ok(await page.locator('#prebuilt-binaries noscript').isVisible(), name + ' download guidance');
      for (const control of ['#dl-tabs', '#dl-panel', '#bfs-copy-btn', '#tour-langs']) assert.ok(await page.locator(control).isHidden(), `${name} ${control} needs scripts`);
      assert.ok(await page.locator('#bfs-prompt-text').isVisible() && await page.locator('#security').isVisible(), name + ' source build and policy');
      await shot('', page, { fullPage: true });
      return 'stacked stages without overlap; Latest links, source prompt and policy';
    });
  }

  for (const [size, viewport] of Object.entries(SIZES)) {
    for (const lang of LANGS) {
      await scenario(`changelog-${size}-${lang}`, { viewport, lang }, async ({ page, name, shot }) => {
        await page.goto(base + '/changelog.html', { waitUntil: 'load' });
        await assertChrome(page, name, lang, false);
        assert.equal(await page.locator('.cl-h1').textContent(), dict[lang]['cl.h1'], name + ' heading');
        assert.deepEqual(await page.locator('.footer-links a').evaluateAll((nodes) => nodes.map((node) => node.getAttribute('href'))),
          ['./index.html#app', './index.html#tour', './index.html#download', './index.html#security', REPO], name + ' footer');
        const releases = page.locator('#cl-timeline .cl-rel');
        const total = await releases.count();
        assert.ok(total > 0, name + ' timeline rendered');
        await shot();
        await page.locator('.cl-cat[data-cat="fix"]').click();
        const types = await page.locator('.cl-type').evaluateAll((nodes) => [...new Set(nodes.map((node) => node.textContent))]);
        assert.deepEqual(types, ['fix'], name + ' category filter');
        await page.locator('#cl-search').fill('no-such-release-zzz');
        await page.locator('#cl-reset-btn').click();
        assert.equal(await releases.count(), total, name + ' filter reset');
        return `${total} releases, filters and language work`;
      });
    }
  }

  await scenario('changelog-links', {}, async (s) => {
    const { page, name, layered } = s;
    for (const [link, hash] of [['#hdr-dl', '#download'], ['.footer-links a[href$="#tour"]', '#tour'], ['.footer-links a[href$="#security"]', '#security']]) {
      await openShipped(s, '/changelog.html');
      await page.locator(link).click();
      await page.waitForURL(`${base}/index.html${hash}`, { waitUntil: 'load' });
      await assertLanded(page, name, hash, layered);
    }
    return 'header and footer links land on their stages';
  });

  assert.ok(results.length, `no scenario matches ${only}`);
  await writeFile(join(evidenceDir, 'results.json'), JSON.stringify(results, null, 2) + '\n');
  console.log(`PASS ${results.length} scenarios; evidence: ${evidenceDir}`);
} finally {
  if (browser) await browser.close();
  await new Promise((closed) => server.close(closed));
}
