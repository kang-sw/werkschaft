// TestOnboardingIntroBrowser. Serve the shell and Home from the test dashboard,
// including the real generated player. All Intro traffic stops at this context.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [login, shots] = process.argv.slice(2);
const origin = new URL(login).origin;
const { applyDefaultTimeouts, enterWorkflowModeHub, homeFrame, settle, stubRoutes, toc } =
  require('./onboarding-browser-helpers.cjs')(origin, shots);

const site = path.resolve(__dirname, '../../../../site');
const manifestPath = '/api/onboarding/intro/manifest';
const release = 'https://github.com/kang-sw/werkschaft/releases/download/';
const fallback = 'https://kang-sw.github.io/werkschaft/#tour';
const languages = ['en', 'ko', 'ja', 'zh-Hans', 'zh-Hant', 'es', 'fr', 'de', 'pt-BR', 'ru', 'it'];
const asset = name => '/api/onboarding/intro/asset?path=' + encodeURIComponent(name);

// Module-only CI checkouts can omit site/. Keep exercising image decoding
// and native WebVTT loading there with a small, equivalent media inventory.
function moduleTour() {
  const variants = {};
  for (const dub of ['ko', 'en', 'ja', 'zh-Hans']) {
    const name = 'werkschaft-tour-' + dub;
    variants[dub] = {
      durationSec: 300, poster: 'posters/' + name + '.jpg',
      media: { releaseTag: 'fixture', file: name + '.mp4', type: 'video/mp4' },
      captions: (dub === 'en' ? languages : [dub, 'en']).map(srclang => ({
        srclang, label: srclang, src: 'captions/' + name + '-' + srclang + '.vtt'
      }))
    };
  }
  return { id: 'tour', title: { en: 'Tour' }, summary: { en: 'Preview' }, defaultDub: 'en', variants };
}
const manifestFile = path.join(site, 'media.json');
const tour = fs.existsSync(manifestFile)
  ? JSON.parse(fs.readFileSync(manifestFile, 'utf8')).videos.find(v => v.id === 'product-tour')
  : moduleTour();
const assets = new Map();
function fixture(name, type) {
  assert.match(name, /^(posters|captions)\/[\w.-]+\.(jpg|vtt)$/);
  const file = path.join(site, name);
  const url = asset(name);
  if (fs.existsSync(file)) assets.set(url, { path: file, contentType: type });
  else if (type === 'text/vtt') assets.set(url, {
    contentType: type, body: 'WEBVTT\n\n00:00:00.000 --> 00:00:20.000\n' + name + '\n'
  });
  else assets.set(url, {
    contentType: 'image/png',
    body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'base64')
  });
  return url;
}
for (const variant of Object.values(tour.variants)) {
  variant.poster = fixture(variant.poster, 'image/jpeg');
  for (const track of variant.captions) track.src = fixture(track.src, 'text/vtt');
  variant.media.src = release + variant.media.releaseTag + '/' + variant.media.file;
}
const { ko, ja } = tour.variants;
const second = { id: 'second', title: { en: 'Second' }, summary: { en: 'Summary' }, defaultDub: 'ja', variants: { ja } };

// Silent 16x16 black VP9 in MP4, twelve keyframes five seconds apart.
// Headless Chromium can decode and seek this without proprietary codecs.
const movie = Buffer.from(
  'AAAAHGZ0eXBpc29tAAACAGlzb21pc28ybXA0MQAAAtptb292AAAAbG12aGQAAAAAAAAAAAAAAAAA' +
  'AAPoAADqYAABAAABAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAEAA' +
  'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAAACKXRyYWsAAABcdGtoZAAAAAMAAAAAAAAA' +
  'AAAAAAEAAAAAAADqYAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAA' +
  'AAAAAEAAAAAAEAAAABAAAAAAACRlZHRzAAAAHGVsc3QAAAAAAAAAAQAA6mAAAAAAAAEAAAAAAaFt' +
  'ZGlhAAAAIG1kaGQAAAAAAAAAAAAAAAAAAEAAAA8AAFXEAAAAAAAtaGRscgAAAAAAAAAAdmlkZQAA' +
  'AAAAAAAAAAAAAFZpZGVvSGFuZGxlcgAAAAFMbWluZgAAABR2bWhkAAAAAQAAAAAAAAAAAAAAJGRp' +
  'bmYAAAAcZHJlZgAAAAAAAAABAAAADHVybCAAAAABAAABDHN0YmwAAACoc3RzZAAAAAAAAAABAAAA' +
  'mHZwMDkAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAAAEAAQAEgAAABIAAAAAAAAAAEPTGF2YyBsaWJ2' +
  'cHgtdnA5AAAAAAAAAAAAAAAAAAAAAAAY//8AAAAUdnBjQwEAAAAACoICAgIAAAAAAApmaWVsAQAA' +
  'AAAQcGFzcAAAAAEAAAABAAAAFGJ0cnQAAAAAAAAALAAAAAAAAAAYc3R0cwAAAAAAAAABAAAADAAB' +
  'QAAAAAAcc3RzYwAAAAAAAAABAAAAAQAAAAwAAAABAAAAFHN0c3oAAAAAAAAAHAAAAAwAAAAUc3Rj' +
  'bwAAAAAAAAABAAADBgAAAD11ZHRhAAAANW1ldGEAAAAAAAAAIWhkbHIAAAAAAAAAAG1kaXJhcHBs' +
  'AAAAAAAAAAAAAAAACGlsc3QAAAAIZnJlZQAAAVhtZGF0gkmDQgAA8AD2ADgkHBhKAAAwYAAAEL//' +
  '/UiMAIJJg0IAAPAA9gA4JBwYSgAAMGAAABC///1IjACCSYNCAADwAPYAOCQcGEoAADBgAAAQv//9' +
  'SIwAgkmDQgAA8AD2ADgkHBhKAAAwYAAAEL///UiMAIJJg0IAAPAA9gA4JBwYSgAAMGAAABC///1I' +
  'jACCSYNCAADwAPYAOCQcGEoAADBgAAAQv//9SIwAgkmDQgAA8AD2ADgkHBhKAAAwYAAAEL///UiM' +
  'AIJJg0IAAPAA9gA4JBwYSgAAMGAAABC///1IjACCSYNCAADwAPYAOCQcGEoAADBgAAAQv//9SIwA' +
  'gkmDQgAA8AD2ADgkHBhKAAAwYAAAEL///UiMAIJJg0IAAPAA9gA4JBwYSgAAMGAAABC///1IjACC' +
  'SYNCAADwAPYAOCQcGEoAADBgAAAQv//9SIwA', 'base64');

async function intercept(context, problems) {
  // Only real shell assets and local state may reach the fixture daemon.
  // The Intro proxy, including any unexpected URL or parameter, stays offline.
  const local = new Set([
    '/', '/api/config/snapshot', '/api/config/set', '/api/release-notes',
    '/api/http-auth/requests', '/api/voice/capabilities', '/api/locks/metrics',
    '/api/daemon/grants', '/api/ext/chat/drawers', '/api/ext/chat/events'
  ]);
  const state = { videos: [tour], requests: [], movies: [], hold: '', pending: null, openingFallback: false };
  await context.route('**/*', async route => {
    const request = route.request();
    const url = new URL(request.url());
    const key = url.pathname + url.search;
    if (url.origin + key === fallback.split('#')[0] && request.isNavigationRequest() && state.openingFallback) {
      return route.fulfill({ contentType: 'text/html', body: '<main id="tour"></main>' });
    }
    if (url.href === ko.media.src && request.resourceType() === 'media') {
      state.movies.push(url.href);
      // Chromium treats a 200 response to its Range request as unseekable.
      const range = /^bytes=(\d+)-(\d*)$/.exec(request.headers().range || '');
      const start = range ? Number(range[1]) : 0;
      const end = range?.[2] ? Math.min(Number(range[2]), movie.length - 1) : movie.length - 1;
      const headers = { 'Accept-Ranges': 'bytes' };
      if (range) headers['Content-Range'] = 'bytes ' + start + '-' + end + '/' + movie.length;
      return route.fulfill({ contentType: 'video/mp4', status: range ? 206 : 200, headers,
        body: movie.subarray(start, end + 1) });
    }
    if (url.origin === origin) {
      if (key === manifestPath || assets.has(key)) {
        state.requests.push(key);
        if (state.hold === key) {
          state.pending = route;
          return;
        }
        if (key !== manifestPath) return route.fulfill(assets.get(key));
        return route.fulfill({ json: { schemaVersion: 1, videos: state.videos } });
      }
      if (url.pathname === '/support/choices') return route.fulfill({ json: { harnesses: [] } });
      if (url.pathname.startsWith('/api/updates')) return route.fulfill({ json: {} });
      if ((local.has(url.pathname) || url.pathname.startsWith('/s/')) && request.resourceType() !== 'media') {
        return route.continue();
      }
    }
    problems.push('blocked unexpected request ' + url.origin + url.pathname);
    return route.abort('blockedbyclient');
  });
  await stubRoutes(context);
  return state;
}

async function capture(page, home, name) {
  if (!shots) return;
  await page.mouse.move(0, 0);
  for (const theme of ['dark', 'light']) {
    await Promise.all([page, home].map(doc => doc.evaluate(t => document.documentElement.dataset.theme = t, theme)));
    await settle(page, home);
    await home.locator('.wob-stage').screenshot({
      path: path.join(shots, 'intro-' + name + '-' + theme + '.png'), animations: 'disabled'
    });
  }
}

async function selection(home, dub, cc, auto = false) {
  await home.locator('.wob-intro-player').waitFor();
  assert.equal(await home.locator('.wob-intro-dub[aria-pressed=true]').getAttribute('lang'), dub);
  assert.equal(await home.locator('.wob-intro-cc').inputValue(), cc);
  assert.equal(await home.locator('.wob-intro-auto-cc').evaluate(el => el.hidden), !auto);
  const tracks = dub === 'en' ? languages : [dub, 'en'];
  assert.deepEqual(await home.locator('.wob-intro-cc option').evaluateAll(opts => opts.map(o => o.value)), ['off', ...tracks]);
  assert.deepEqual(await home.locator('.wob-intro-player track').evaluateAll(els => els.map(e => e.srclang)), tracks);
  if (cc === 'off') {
    assert.ok(await home.locator('.wob-intro-caption').isHidden());
  } else {
    await home.waitForFunction(lang => {
      const track = document.querySelector('.wob-intro-player track[srclang="' + lang + '"]');
      const overlay = document.querySelector('.wob-intro-caption');
      return track?.readyState === HTMLTrackElement.LOADED && track.track.mode === 'hidden' &&
        !overlay.hidden && overlay.textContent && overlay.textContent === track.track.cues[0].text;
    }, cc);
  }
}

async function expand(page, home) {
  const full = home.locator('.wob-intro-full');
  await full.click();
  const expanded = home.locator('.wob-intro-player.is-expanded');
  await expanded.waitFor();
  const mode = await expanded.evaluate(el => {
    if (document.fullscreenElement === el) return 'fullscreen';
    const r = el.getBoundingClientRect();
    if (r.width >= innerWidth - 1 && r.height >= innerHeight - 1) return 'expanded';
  });
  assert.ok(mode, 'iframe player fills the available viewport');
  await page.keyboard.press('Escape');
  await home.waitForFunction(() => !document.fullscreenElement && !document.querySelector('.wob-intro-player.is-expanded') &&
    document.activeElement.matches('.wob-intro-full'));
  console.log('iframe ' + mode + ' exited to the fullscreen button');
}

async function playback(page, home, state) {
  const player = home.locator('.wob-intro-player');
  const video = player.locator('video');
  const paused = () => video.evaluate(v => v.paused);
  const controls = home.locator('.wob-intro-controls');
  const poster = home.locator('img.wob-intro-poster');
  const seek = home.locator('.wob-intro-seek');
  await expand(page, home);
  await player.press('ArrowRight');
  assert.equal(await seek.inputValue(), '5');
  await player.press('ArrowLeft');
  assert.equal(await seek.inputValue(), '0');
  assert.equal(await video.getAttribute('src'), null);
  assert.deepEqual(state.movies, []);

  // A local clock for the idle countdown leaves media time, animation frames,
  // shell polling and the controller's network requests running normally.
  await home.evaluate(() => {
    const schedule = window.setTimeout, cancel = window.clearTimeout;
    const timers = new Map();
    let next = -1;
    window.setTimeout = (fn, ms, ...args) => {
      if (ms !== 2500) return schedule(fn, ms, ...args);
      timers.set(--next, fn);
      return next;
    };
    window.clearTimeout = id => { if (!timers.delete(id)) cancel(id); };
    window.idleTimers = timers;
  });
  const [request] = await Promise.all([
    page.waitForRequest(req => req.url() === ko.media.src && req.resourceType() === 'media'),
    home.locator('.wob-intro-bigplay').click()
  ]);
  assert.equal(request.method(), 'GET');
  await poster.waitFor({ state: 'hidden' });
  assert.ok(await video.evaluate(v => !v.paused && v.videoWidth === 16 && !v.hasAttribute('crossorigin')));
  assert.ok(state.movies.length > 0);
  assert.equal(state.requests.filter(url => url === ko.poster).length, 1, 'selected poster reused until playback');

  const handle = await video.elementHandle();
  const refreshed = await home.evaluate(async original => {
    const c = WsOnboarding.controller();
    const before = c.state.snapshot;
    await c.revalidate();
    await c.settingsClosed();
    await c.load(c.token);
    return before !== c.state.snapshot && c.intro && original.isConnected && !original.paused;
  }, handle);
  assert.ok(refreshed, 'background refresh kept the playing media element');
  assert.equal(state.requests.filter(url => url === manifestPath).length, 2);
  await player.press('Space');
  // paused flips synchronously, but the player reacts to the queued pause event.
  await home.locator('.wob-intro-bigplay').waitFor();
  assert.ok(await paused());
  assert.ok(await video.evaluate(v => v.seekable.length && v.seekable.end(0) >= 15), 'fixture is seekable');
  const position = async () => {
    await home.waitForFunction(v => !v.seeking, handle);
    return video.evaluate(v => v.currentTime);
  };
  assert.equal(await home.evaluate(() => idleTimers.size), 0, 'pause pins controls');
  await seek.fill('10');
  assert.equal(await position(), 10);
  await player.press('ArrowRight');
  assert.equal(await position(), 15);
  await player.press('ArrowLeft');
  assert.equal(await position(), 10);
  assert.match(await home.locator('.wob-intro-time').textContent(), /^0:10 /);
  await player.press('k');
  await home.waitForFunction(() => {
    const v = document.querySelector('.wob-intro-player video');
    return !v.paused && !v.seeking && v.readyState >= 3;
  });
  await home.locator('.wob-intro-volume').fill('0.5');
  await home.locator('.wob-intro-mute').click();
  assert.ok(await video.evaluate(v => v.volume === 0.5 && v.muted));
  await home.locator('.wob-intro-cc').focus();
  assert.equal(await home.evaluate(() => idleTimers.size), 0, 'CC focus pins controls');
  await page.keyboard.press('Tab');
  assert.ok(await home.locator('.wob-intro-full').evaluate(el => el.matches(':focus-visible')));
  assert.equal(await home.evaluate(() => idleTimers.size), 0, 'keyboard focus pins controls');
  await player.focus();
  await player.dispatchEvent('pointermove');
  assert.equal(await home.evaluate(() => idleTimers.size), 1);
  await home.evaluate(() => {
    const [id, callback] = idleTimers.entries().next().value;
    idleTimers.delete(id);
    callback();
  });
  assert.ok(await player.evaluate(el => el.classList.contains('is-idle')));
  assert.ok(await controls.evaluate(el => el.inert));
  await player.dispatchEvent('pointermove');
  assert.ok(await controls.evaluate(el => !el.inert));

  const shown = async value => {
    await page.evaluate(shown => {
      document.querySelector('#frames iframe.sframe.on').contentWindow.postMessage({ wsShell: 'shown', shown }, location.origin);
    }, value);
    await home.waitForFunction(value => {
      const c = WsOnboarding.controller();
      return c.shown === value && !c.checking;
    }, value);
  };
  const visibility = value => home.evaluate(state => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: state });
    document.dispatchEvent(new Event('visibilitychange'));
    if (state === 'visible') delete document.visibilityState;
  }, value);
  await visibility('visible');
  // Deliver a redundant shown event while already playing. Wait for the
  // controller's new snapshot so the assertion cannot outrun the message.
  const snapshot = await home.evaluateHandle(() => WsOnboarding.controller().state.snapshot);
  await shown(true);
  await home.waitForFunction(previous => WsOnboarding.controller().state.snapshot !== previous, snapshot);
  assert.equal(await paused(), false);
  await shown(false);
  assert.ok(await paused());
  assert.equal(await home.evaluate(() => idleTimers.size), 0);
  await shown(true);
  assert.ok(await paused(), 'shown does not resume playback');
  await home.locator('.wob-intro-play').click();
  assert.equal(await paused(), false);
  await visibility('hidden');
  assert.ok(await paused());
  await visibility('visible');
  assert.ok(await paused(), 'visible does not resume playback');
  await player.press('k');
  await player.dispatchEvent('pointermove');
  assert.equal(await home.evaluate(() => idleTimers.size), 1);

  const before = await home.evaluateHandle(() => ({
    watchers: WsOnboarding.controller().watchers.slice(),
    mute: document.querySelector('.wob-intro-mute'),
    video: document.querySelector('.wob-intro-player video')
  }));
  await home.locator('.wob-intro-foot .wob-primary').click();
  await toc(home, 'harness').and(home.locator('[aria-current=step]')).waitFor();
  const released = await before.evaluate(({ watchers, mute, video }) => {
    const muted = video.muted;
    mute.click();
    return {
      unsubscribed: watchers.length > 0 && watchers.every(fn => !WsOnboarding.controller().watchers.includes(fn)),
      timers: idleTimers.size, listenersRemoved: muted === video.muted,
      released: !video.isConnected && video.paused && !video.hasAttribute('src') && !video.childElementCount
    };
  });
  assert.deepEqual(released, { unsubscribed: true, timers: 0, listenersRemoved: true, released: true });
}

async function korean(page, state) {
  await page.goto(login);
  const home = await homeFrame(page, { allowPage0: true });
  const intro = home.locator('.wob-toc-intro');
  await home.locator('.wob[data-view=page0]').waitFor();
  assert.ok(await intro.isHidden());
  await enterWorkflowModeHub(home);
  await home.locator('.wob[data-chapter=harness] .wob-harness').waitFor();
  assert.equal(await home.locator('html').getAttribute('data-lang'), 'ko');
  assert.equal(await toc(home, 'harness').getAttribute('aria-current'), 'step');
  assert.deepEqual(await home.locator('.wob-toc-item .wob-toc-n').allTextContents(), ['1', '2', '3', '4', '5', '6', '7']);
  assert.equal(await intro.locator('.wob-toc-n').textContent(), '');
  const badge = home.locator('[data-wob-rn=badge]');
  const side = home.locator('[data-wob-slot=release-notes]');
  const pin = home.locator('[data-wob-rn=popover] [data-wob-rn=pin]');
  await badge.waitFor();
  assert.ok(await side.isHidden());
  assert.deepEqual(state.requests, [], 'default Home never requested Intro');
  assert.deepEqual(state.movies, []);

  const loading = home.locator('.wob[data-intro] .wob-intro-loading[aria-busy=true]');
  state.hold = manifestPath;
  await intro.click();
  await waitUntil('pending manifest', () => !!state.pending);
  await loading.waitFor();
  assert.equal(await intro.getAttribute('aria-current'), 'page');
  assert.equal(await home.locator('.wob-toc-item[aria-current]').count(), 0);
  assert.deepEqual(state.requests, [manifestPath]);
  await capture(page, home, 'loading');
  state.hold = ko.poster;
  const manifest = state.pending;
  state.pending = null;
  await manifest.fulfill({ status: 504, body: '' });
  const error = home.locator('.wob-intro-error[role=alert]');
  await error.waitFor();
  const external = error.locator('a[target=_blank]');
  assert.equal(await external.getAttribute('href'), fallback);
  assert.match(await external.getAttribute('rel'), /\bnoopener\b/);
  await capture(page, home, 'error');
  state.openingFallback = true;
  const [popup] = await Promise.all([page.context().waitForEvent('page'), external.click()]);
  applyDefaultTimeouts(popup);
  await popup.locator('#tour').waitFor({ state: 'attached' });
  assert.equal(popup.url(), fallback);
  await popup.close();
  state.openingFallback = false;
  await error.locator('.wob-intro-retry').click();
  await waitUntil('pending Korean poster', () => !!state.pending);
  await loading.waitFor();
  assert.deepEqual(state.requests, [manifestPath, manifestPath, ko.poster]);
  assert.equal(await home.locator('.wob-intro-player').count(), 0);
  state.hold = '';
  await state.pending.fulfill(assets.get(ko.poster));
  state.pending = null;
  await selection(home, 'ko', 'off');
  await home.locator('.wob-intro.no-strip img.wob-intro-poster').waitFor();
  assert.equal(await home.locator('.wob-intro-strip').count(), 0);
  assert.ok(await side.isHidden() && await badge.isVisible());
  await capture(page, home, 'ready');
  await playback(page, home, state);
  assert.ok(await side.isHidden() && await badge.isVisible(), 'collapsed choice restored');

  // Abort a real in-flight fetch on chapter navigation, with Pin active
  // before Intro and unavailable even inside the popover during Intro.
  await badge.click();
  await pin.click();
  await side.waitFor();
  state.hold = manifestPath;
  await intro.click();
  await waitUntil('manifest to cancel', () => !!state.pending);
  await loading.waitFor();
  assert.ok(await side.isHidden());
  await badge.click();
  await home.locator('[data-wob-rn=popover]').waitFor();
  assert.ok(await pin.isHidden());
  await pin.evaluate(el => el.click());
  assert.ok(await side.isHidden(), 'suppressed Pin cannot reopen Release Notes');
  await badge.press('Escape');
  await Promise.all([
    page.waitForEvent('requestfailed', req => req === state.pending.request()),
    toc(home, 'workflow').click()
  ]);
  await side.waitFor();
  assert.equal(await toc(home, 'workflow').getAttribute('aria-current'), 'step');
  assert.equal(await home.locator('.wob[data-intro]').count(), 0);
  state.hold = '';
  state.pending = null;
}

// The shell around Home already clips at this width, so only Intro is measured.
async function compact(page, home) {
  await page.setViewportSize({ width: 480, height: 920 });
  await settle(page, home);
  const layout = await home.locator('.wob-intro').evaluate(intro => {
    const player = intro.querySelector('.wob-intro-player');
    const frame = player.getBoundingClientRect();
    const media = player.querySelector('video').getBoundingClientRect();
    const boxes = ['bigplay', 'seek', 'play', 'mute', 'time', 'cc', 'full'].map(name => {
      const el = player.querySelector('.wob-intro-' + name);
      el.scrollIntoView({ block: 'center' });
      const r = el.getBoundingClientRect(), p = player.getBoundingClientRect();
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return { name, hit: el.contains(hit), x: r.left - p.left, y: r.top - p.top, w: r.width, h: r.height };
    });
    const cc = player.querySelector('.wob-intro-cc');
    const pen = document.createElement('canvas').getContext('2d');
    pen.font = getComputedStyle(cc).font;
    return {
      width: frame.width, height: frame.height, mediaBottom: media.bottom - frame.top, boxes,
      // 18px leaves room for the native select arrow.
      ccRoom: cc.clientWidth - 18 - pen.measureText(cc.selectedOptions[0].text).width,
      // The video strip is the only box meant to scroll sideways.
      overflow: [intro, ...intro.querySelectorAll('*')].filter(el =>
        !el.matches('.wob-intro-strip, .wob-intro-thumb *, select, option, svg *') &&
        el.clientWidth && el.scrollWidth > el.clientWidth + 1).map(el => el.getAttribute('class')),
      cards: Array.from(intro.querySelectorAll('.wob-intro-card'), el => ({
        top: el.getBoundingClientRect().top, left: el.getBoundingClientRect().left,
        right: el.getBoundingClientRect().right,
        info: el.querySelector('.wob-intro-info').clientWidth
      }))
    };
  });
  console.log('compact Intro', JSON.stringify(layout));
  assert.ok(layout.width <= 200, 'the narrow fallback is in range');
  assert.deepEqual(layout.overflow, []);
  assert.ok(layout.ccRoom >= 0, 'selected caption language is not clipped');
  for (const [i, a] of layout.boxes.entries()) {
    assert.ok(a.hit, a.name + ' is unobstructed');
    assert.ok(a.w > 0 && a.x >= 0 && a.y >= 0 && a.x + a.w <= layout.width + 0.5 && a.y + a.h <= layout.height + 0.5,
      a.name + ' fits the player');
    if (a.name !== 'bigplay') assert.ok(a.y >= layout.mediaBottom - 0.5, a.name + ' sits below the media');
    for (const b of layout.boxes.slice(i + 1)) {
      assert.ok(a.x + a.w <= b.x + 0.5 || b.x + b.w <= a.x + 0.5 || a.y + a.h <= b.y + 0.5 || b.y + b.h <= a.y + 0.5,
        a.name + ' does not overlap ' + b.name);
    }
  }
  assert.ok(layout.cards.every(card => card.info >= 60), 'card text keeps a readable column');
  assert.ok(Math.abs(layout.cards[1].top - layout.cards[0].top) <= 0.5 &&
    layout.cards[1].left >= layout.cards[0].right, 'cards sit side by side');
  const reveal = await home.locator('.wob-intro-strip').evaluate(strip => {
    const last = strip.lastElementChild;
    const scrollable = strip.scrollWidth > strip.clientWidth + 1;
    last.scrollIntoView({ block: 'center', inline: 'end' });
    const s = strip.getBoundingClientRect(), r = last.getBoundingClientRect();
    const result = {
      scrollable, overflowX: getComputedStyle(strip).overflowX, scrolled: strip.scrollLeft,
      inside: r.left >= s.left - 0.5 && r.right <= s.right + 0.5,
      hit: last.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2))
    };
    strip.scrollLeft = 0;
    return result;
  });
  assert.ok(reveal.scrollable && reveal.overflowX === 'auto' && reveal.scrolled > 0, 'the strip scrolls horizontally');
  assert.ok(reveal.inside && reveal.hit, 'scrolling reveals the whole last card');
  const setup = await home.locator('.wob-intro-foot').evaluate(foot => {
    const button = foot.querySelector('.wob-primary');
    const f = foot.getBoundingClientRect(), b = button.getBoundingClientRect();
    return {
      left: b.left - f.left, right: f.right - b.right, top: b.top - f.top, bottom: f.bottom - b.bottom,
      spillX: button.scrollWidth - button.clientWidth, spillY: button.scrollHeight - button.clientHeight,
      footWidth: foot.clientWidth, width: b.width, height: b.height
    };
  });
  console.log('compact setup button', JSON.stringify(setup));
  assert.ok(Math.min(setup.left, setup.right, setup.top, setup.bottom) >= -0.5, 'setup button stays in its footer');
  assert.ok(setup.spillX <= 1 && setup.spillY <= 1, 'setup button text is not clipped');
  await expand(page, home);
  await capture(page, home, 'de-480');
  if (shots) {
    await home.locator('.wob-intro-player').evaluate(el => el.scrollIntoView({ block: 'center' }));
    await settle(page, home);
    await page.screenshot({ path: path.join(shots, 'intro-de-480-dashboard.png'), animations: 'disabled' });
  }
}

async function german(page, state) {
  await page.context().addCookies([{ name: 'ws_dashboard_lang', value: 'de', url: origin }]);
  await page.reload();
  const home = await homeFrame(page);
  assert.equal(await home.locator('html').getAttribute('data-lang'), 'de');
  state.videos = [tour, second];
  const intro = home.locator('.wob-toc-intro');
  const cc = home.locator('.wob-intro-cc');
  const cards = home.locator('.wob-intro-strip .wob-intro-card');
  await intro.click();
  await selection(home, 'en', 'de', true);
  assert.equal(await cards.count(), 2);
  assert.equal(await cards.first().getAttribute('aria-pressed'), 'true');
  assert.equal(await cards.last().getAttribute('title'), second.title.en);
  for (const width of [1024, 760]) {
    await page.setViewportSize({ width, height: 920 });
    await settle(page, home);
    const overflow = await home.locator('.wob-toc-intro .wob-toc-text, .wob-intro-dub, .wob-intro-row, ' +
      '.wob-intro-auto-cc, .wob-intro-foot .wob-primary, .wob-body, .dlanding').evaluateAll(els =>
      els.filter(el => el.scrollWidth > el.clientWidth + 1).map(el => [el.className, el.clientWidth, el.scrollWidth]));
    assert.deepEqual(overflow, [], 'German labels and controls fit at ' + width);
    console.log('player width at', width, await home.locator('.wob-intro-player').evaluate(el => el.clientWidth));
  }
  await compact(page, home);
  await page.setViewportSize({ width: 1440, height: 920 });
  await cc.selectOption('en');
  await selection(home, 'en', 'en');
  await home.locator('.wob-intro-dub[lang=ko]').click();
  await selection(home, 'ko', 'en');
  await cc.selectOption('ko');
  await selection(home, 'ko', 'ko');
  await home.locator('.wob-intro-dub[lang=ja]').click();
  await selection(home, 'ja', 'off');
  await home.locator('.wob-intro-dub[lang=ko]').click();
  await cc.selectOption('ko');
  await cards.last().click();
  await selection(home, 'ja', 'off');
  assert.equal(await cards.last().getAttribute('aria-pressed'), 'true');
  await cc.selectOption('en');
  await cards.first().click();
  await selection(home, 'ja', 'en');
  await toc(home, 'harness').click();
  state.videos = [second];
  await intro.click();
  await selection(home, 'ja', 'off');
}

(async () => {
  const browser = await chromium.launch({
    headless: true, args: ['--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE localhost']
  });
  try {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 920 }, locale: 'ko-KR', colorScheme: 'dark', serviceWorkers: 'block'
    });
    applyDefaultTimeouts(context);
    const problems = [];
    const state = await intercept(context, problems);
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: origin }]);
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on('pageerror', e => problems.push(e.message));
    await korean(page, state);
    const movieRequests = state.movies.length;
    await german(page, state);
    assert.equal(state.movies.length, movieRequests, 'dub, video and caption switches do not start streaming');
    assert.deepEqual(problems, []);
    console.log('Home Intro OK', {
      manifests: state.requests.filter(url => url === manifestPath).length,
      posters: state.requests.filter(url => url.includes('posters%2F')).length,
      captions: state.requests.filter(url => url.includes('captions%2F')).length,
      mp4: movieRequests, siteAssets: [...assets.values()].filter(a => a.path).length, shots: shots ? 9 : 0
    });
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err.stack || err);
  process.exitCode = 1;
});
