import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import vm from 'node:vm';
import { resolveRelease, serialize } from './build-werkschaft-release-data.mjs';

const REPO = 'kang-sw/werkschaft';
const names = [
  'Werkschaft-darwin-arm64.app.tar.gz', 'Werkschaft-darwin-arm64.dmg',
  'Werkschaft-win32-x64-setup.exe', 'Werkschaft-win32-x64.msi',
  'Werkschaft-win32-x64-portable.zip', 'Werkschaft-linux-x64.AppImage',
];
const fullInventory = [...names, ...names.map((name) => name + '.sig'),
  'werkschaft-tauri-update.json', 'Werkschaft-SHA256SUMS'];
function release(tag = 'v99.0.0', inventory = fullInventory) {
  return {
    tag_name: tag, draft: false, prerelease: false, published_at: '2099-01-01T00:00:00Z',
    assets: inventory.map((name, i) => ({ name, state: 'uploaded', size: 1024 + i,
      digest: 'sha256:' + (i + 1).toString(16).padStart(64, '0'),
      browser_download_url: `https://github.com/${REPO}/releases/download/${tag}/${name}` })),
  };
}
function readData(source) {
  const context = { window: {} };
  vm.runInNewContext(source, context);
  return JSON.parse(JSON.stringify(context.window.WS_RELEASE));
}
function tourNormalize() {
  const context = { window: {}, URL };
  vm.runInNewContext(readFileSync('site/tour.js', 'utf8'), context);
  return context.window.WsTour.normalize;
}
function assertTourConsumerRoundTrip(tour) {
  const normalized = JSON.parse(JSON.stringify(tourNormalize()({ tour })));
  assert.equal(normalized.fallbackUrl, tour.fallbackUrl);
  assert.equal(normalized.defaultLang, tour.defaultLang);
  assert.deepEqual(normalized.languages.map((l) => l.key), ['en', 'ko', 'ja', 'zh-Hans']);
  assert.equal(normalized.languages.length, tour.languages.length);
  for (const [index, raw] of tour.languages.entries()) {
    const actual = normalized.languages[index];
    assert.equal(actual.key, raw.key, `${raw.key} key`);
    assert.equal(actual.label, raw.label, `${raw.key} label`);
    assert.equal(actual.src, raw.src ?? '', `${raw.key} src`);
    assert.equal(actual.htmlLang, raw.htmlLang, `${raw.key} htmlLang`);
    assert.equal(actual.type, raw.type, `${raw.key} type`);
    assert.equal(actual.durationSec, raw.durationSec, `${raw.key} durationSec`);
    assert.equal(actual.poster, raw.poster ?? '', `${raw.key} poster`);
    // The manifest may come from a vm realm; compare plain copies.
    assert.deepEqual(actual.tracks, JSON.parse(JSON.stringify(raw.tracks)).map((tr) => ({
      src: tr.src, srclang: tr.srclang, label: tr.label, kind: tr.kind, isDefault: tr.default,
    })), `${raw.key} tracks`);
  }
  return normalized;
}
// Observed GitHub Latest API snapshot from 2026-12-01, independent of future
// workflow regeneration of site/release-data.js.
const current = {
  version: 'v0.54.2', repo: REPO, publishedAt: '2026-12-01T13:11:31Z',
  assets: {
    macUpdater: { name: names[0], size: 28911862, sha256: 'f35cb33f3c85c08ade94e2d59e8fb8ff9b856e20aa0b1a939e62754dd7489733' },
    winSetup: { name: names[2], size: 23345909, sha256: '7c0bb46c7e7bafdef4b46de9df968a7832f642e04dc92d9149d997e10bd49f53' },
    winMsi: { name: names[3], size: 30815015, sha256: 'ae6d2b68df84b2b4801f01e519e2172da785a4e0a866c37a7590c5d6fdaec397' },
  },
};
for (const a of Object.values(current.assets)) a.url = `https://github.com/${REPO}/releases/download/${current.version}/${a.name}`;
function currentAPI() {
  return { tag_name: current.version, published_at: current.publishedAt,
    assets: Object.values(current.assets).map((a) => ({ name: a.name, state: 'uploaded',
      size: a.size, digest: 'sha256:' + a.sha256, browser_download_url: a.url })) };
}

// Render the actual controller and translations with only its DOM boundary stubbed.
function mount(data, os = 'win', lang = 'en') {
  const listeners = new Map();
  const tabs = ['mac', 'win', 'lin'].map((key) => ({
    attributes: { 'data-os': key },
    getAttribute(name) { return this.attributes[name]; },
    setAttribute(name, value) { this.attributes[name] = value; },
    querySelector() { return null; },
    addEventListener(event, listener) { listeners.set(`${key}:${event}`, listener); },
  }));
  const stage = { innerHTML: '', addEventListener() {} };
  const root = { querySelectorAll: () => tabs };
  const context = { window: { WS_RELEASE: data }, navigator: {}, WeakMap,
    document: { getElementById: (id) => ({ download: root, 'dl-stage': stage })[id] } };
  for (const file of ['site/i18n.js', 'site/download.js']) vm.runInNewContext(readFileSync(file, 'utf8'), context);
  const i18n = context.window.WS_I18N;
  const missing = [];
  const t = (key, vars) => {
    if (!(key in i18n.dict[lang])) missing.push(key);
    return i18n.t(lang, key, vars);
  };
  const controller = context.window.WsDownload(() => t, os);
  controller.render();
  return { html: () => stage.innerHTML, missing,
    select: (key) => listeners.get(`${key}:click`)(), tabs };
}
function downloadLinks(html) {
  return [...html.matchAll(/href="(https:\/\/github.com\/kang-sw\/werkschaft\/releases\/download\/[^" ]+)"/g)].map((m) => m[1]);
}

test('complete future fixture has all 14 desktop artifacts, six payloads and one release', async () => {
  assert.equal(fullInventory.length, 14);
  const result = await resolveRelease(release());
  assert.deepEqual(result.missing, []);
  assert.deepEqual(Object.values(result.data.assets).map((a) => a.name).sort(), [...names, 'Werkschaft-SHA256SUMS'].sort());
  for (const a of Object.values(result.data.assets)) assert.ok(a.url.includes('/v99.0.0/'));
  for (const lang of ['en', 'ko']) {
    const view = mount(result.data, 'win', lang);
    for (const os of ['mac', 'win', 'lin']) {
      view.select(os);
      assert.equal(view.tabs.find((t) => t.attributes['aria-selected'] === 'true').attributes['data-os'], os);
      assert.doesNotMatch(view.html(), /disabled|ws-mcp-linux|app\.tar\.gz|curl|install\.sh|claude plugin/);
      for (const url of downloadLinks(view.html())) assert.ok(url.includes('/v99.0.0/'));
      assert.ok(downloadLinks(view.html()).some((url) => url.endsWith('Werkschaft-SHA256SUMS')));
    }
    assert.deepEqual(view.missing, []);
  }
});

test('current saved Latest uses real digests and disables only unpublished GUI formats', async () => {
  assert.equal(current.version, 'v0.54.2');
  assert.equal(current.publishedAt, '2026-12-01T13:11:31Z');
  assert.equal(current.assets.winSetup.sha256, '7c0bb46c7e7bafdef4b46de9df968a7832f642e04dc92d9149d997e10bd49f53');
  assert.equal(current.assets.winMsi.sha256, 'ae6d2b68df84b2b4801f01e519e2172da785a4e0a866c37a7590c5d6fdaec397');
  assert.equal(current.assets.winSetup.size, 23345909);
  assert.equal(current.assets.winMsi.size, 30815015);
  const result = await resolveRelease(currentAPI());
  assert.deepEqual(result.data, current);
  for (const lang of ['en', 'ko']) {
    const view = mount(current, 'win', lang);
    assert.match(view.html(), /data-format="winSetup" href="[^"]+setup.exe"/);
    assert.match(view.html(), /data-format="winMsi" href="[^"]+\.msi"/);
    assert.match(view.html(), /disabled aria-disabled="true" data-format="winPortable"/);
    assert.match(view.html(), /btn btn-primary" data-format="winSetup"/);
    assert.doesNotMatch(view.html(), /href="[^"]*SHA256SUMS/);
    assert.match(view.html(), new RegExp(current.assets.winSetup.sha256));
    assert.match(view.html(), new RegExp(current.assets.winMsi.sha256));
    assert.ok(view.html().includes('werkschaft-desktop.exe'));
    assert.ok(view.html().includes('portable-data'));
    assert.ok(view.html().includes(lang === 'en' ? 'Not in v0.54.2' : 'v0.54.2 미제공'));
    assert.ok(view.html().includes(lang === 'en' ? 'Werkschaft-SHA256SUMS is not included in v0.54.2' : 'v0.54.2에는 Werkschaft-SHA256SUMS가'));
    for (const os of ['mac', 'lin']) {
      view.select(os);
      assert.match(view.html(), /disabled aria-disabled="true"/);
      assert.equal(downloadLinks(view.html()).length, 0);
      assert.ok(view.html().includes(lang === 'en' ? 'not published in v0.54.2' : 'v0.54.2에는'));
    }
    assert.deepEqual(view.missing, []);
  }
});

test('simulated v0.55.0 release activates all 5 desktop downloads and guidance in en and ko', async () => {
  const result = await resolveRelease(release('v0.55.0'));
  assert.deepEqual(result.missing, []);
  const expectedFiles = [
    'Werkschaft-win32-x64-setup.exe',
    'Werkschaft-win32-x64-portable.zip',
    'Werkschaft-win32-x64.msi',
    'Werkschaft-darwin-arm64.dmg',
    'Werkschaft-linux-x64.AppImage',
  ];
  for (const lang of ['en', 'ko']) {
    const view = mount(result.data, 'win', lang);
    const seen = [];
    for (const os of ['win', 'mac', 'lin']) {
      view.select(os);
      const html = view.html();
      assert.doesNotMatch(html, /disabled|· Unavailable|· 미제공|\{(?:file|ver)\}|ws-mcp-linux|app\.tar\.gz/);
      seen.push(...downloadLinks(html));
      assert.ok(downloadLinks(html).some((url) => url.endsWith('/v0.55.0/Werkschaft-SHA256SUMS')));
      assert.ok(html.includes(lang === 'en' ? 'covers all desktop payloads' : '모든 데스크톱 패키지'));
    }
    view.select('win');
    const winHtml = view.html();
    assert.match(winHtml, /data-format="winSetup" href="[^"]+\/v0\.55\.0\/Werkschaft-win32-x64-setup\.exe"/);
    assert.match(winHtml, /data-format="winPortable" href="[^"]+\/v0\.55\.0\/Werkschaft-win32-x64-portable\.zip"/);
    assert.match(winHtml, /data-format="winMsi" href="[^"]+\/v0\.55\.0\/Werkschaft-win32-x64\.msi"/);
    assert.ok(winHtml.includes('werkschaft-desktop.exe'));
    assert.ok(winHtml.includes('portable-data'));
    assert.ok(winHtml.includes(lang === 'en' ? 'No installer · No admin' : '설치 없음 · 관리자 권한 불필요'));
    view.select('mac');
    assert.ok(view.html().includes('Werkschaft.app'));
    view.select('lin');
    assert.ok(view.html().includes('chmod +x'));
    for (const file of expectedFiles) {
      assert.ok(seen.some((url) => url.endsWith(`/v0.55.0/${file}`)), `${lang}: missing ${file}`);
    }
    assert.deepEqual(view.missing, []);
  }
});

test('partial Latest replaces an older complete snapshot; tag hint cannot mix releases', () => {
  const dir = mkdtempSync(join(tmpdir(), 'ws-release-test-'));
  try {
    const out = join(dir, 'release-data.js');
    const input = join(dir, 'latest.json');
    writeFileSync(out, serialize({ ...current, version: 'v0.53.2' }));
    writeFileSync(input, JSON.stringify(currentAPI()));
    const stdout = execFileSync(process.execPath, ['scripts/build-werkschaft-release-data.mjs',
      '--out', out, '--release-json', input, '--tag', 'v0.55.0'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
    assert.match(stdout, /Release v0.54.2/);
    assert.deepEqual(readData(readFileSync(out, 'utf8')), current);
    assert.doesNotMatch(readFileSync(out, 'utf8'), /v0\.53\.2|v0\.55\.0/);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('offline and network failure preserve the known current snapshot byte for byte', () => {
  const dir = mkdtempSync(join(tmpdir(), 'ws-release-offline-'));
  try {
    const out = join(dir, 'release-data.js');
    const stub = join(dir, 'offline.mjs');
    const source = serialize(current);
    writeFileSync(out, source);
    writeFileSync(stub, 'globalThis.fetch = async () => { throw new Error("test offline"); };');
    for (const args of [ ['scripts/build-werkschaft-release-data.mjs', '--offline', '--out', out],
      ['--import', stub, 'scripts/build-werkschaft-release-data.mjs', '--out', out] ]) {
      execFileSync(process.execPath, args, { stdio: ['ignore', 'pipe', 'pipe'] });
      assert.equal(readFileSync(out, 'utf8'), source);
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('absent or malformed release data disables downloads with no historical fallback', () => {
  for (const data of [undefined, { version: 'not-a-release', assets: current.assets }]) {
    const view = mount(data);
    for (const os of ['mac', 'win', 'lin']) {
      view.select(os);
      assert.equal(downloadLinks(view.html()).length, 0);
      assert.match(view.html(), /Release data is unavailable/);
      assert.doesNotMatch(view.html(), /v0\.53\.2|v0\.54\.2/);
    }
  }
});

test('mismatched release URL cannot borrow another release asset or digest', async () => {
  const api = release();
  api.assets.find((a) => a.name.endsWith('setup.exe')).browser_download_url = current.assets.winSetup.url;
  const result = await resolveRelease(api);
  assert.equal(result.data.assets.winSetup, undefined);
  const mixed = { ...current, assets: { ...current.assets,
    winSetup: { ...current.assets.winSetup, url: current.assets.winSetup.url.replace('v0.54.2', 'v0.53.2') } } };
  const view = mount(mixed);
  assert.match(view.html(), /disabled aria-disabled="true" data-format="winSetup"/);
  assert.ok(downloadLinks(view.html()).every((url) => url.includes('/v0.54.2/')));
});

test('same-release desktop sums/feed may fill a digest; native sums and other-version feed cannot', async () => {
  const api = release();
  const setup = api.assets.find((a) => a.name.endsWith('setup.exe'));
  setup.digest = null;
  const digest = 'b'.repeat(64);
  const sums = await resolveRelease(api, async (url) => url.endsWith('Werkschaft-SHA256SUMS')
    ? `${digest}  ${setup.name}\n` : '{}');
  assert.equal(sums.data.assets.winSetup.sha256, digest);
  api.assets = api.assets.filter((a) => a.name !== 'Werkschaft-SHA256SUMS');
  api.assets.push({ name: 'SHA256SUMS', state: 'uploaded', browser_download_url: 'https://example.test/native' });
  const feed = await resolveRelease(api, async (url) => {
    assert.ok(url.endsWith('werkschaft-tauri-update.json'));
    return JSON.stringify({ platforms: { windows: { url: setup.browser_download_url.replace('v99.0.0', 'v0.53.2'), sha256: digest } } });
  });
  assert.equal(feed.data.assets.winSetup, undefined);
  assert.equal(feed.data.assets.sha256sums, undefined);
});

test('draft/prerelease metadata is never promoted', async () => {
  for (const changes of [{ draft: true }, { prerelease: true }, { tag_name: 'v99.0.0-canary.1' }]) {
    assert.equal((await resolveRelease({ ...release(), ...changes })).skip, 'not a published stable release');
  }
});

// Legacy index.html storyboard/mockup and docs.html assets retired with the
// landing/install split; no page may load them again.
const REMOVED_ASSETS = ['stage-real.js', 'stage-real.css', 'stage-board.css', 'features.js', 'features.css',
  'companion-wave.png', 'docs.js', 'docs.css', 'docs-i18n.js'];
const STALE_VERSION = /\bv\d+\.\d+\.\d+\b/;
const LATEST = 'https://github.com/kang-sw/werkschaft/releases/latest';
function localRefs(html) {
  return [...html.matchAll(/(?:src|href)="\.\/([^"#?]*)/g)].map((m) => m[1]).filter(Boolean);
}
// Every data-i18n* key and data-title-key a page uses must resolve in EN and KO.
function pageKeys(html) {
  return [...html.matchAll(/data-(?:i18n|i18n-aria|i18n-ph|title-key)="([^"]+)"/g)].map((m) => m[1]);
}
function loadDict(files) {
  const context = { window: {}, document: {} };
  for (const file of files) vm.runInNewContext(readFileSync(file, 'utf8'), context);
  return context.window.WS_I18N.dict;
}

test('rendered download views never link the updater-only macOS archive', async () => {
  const complete = (await resolveRelease(release())).data;
  for (const data of [current, complete]) {
    assert.ok(data.assets.macUpdater, 'fixture carries the updater asset');
    for (const lang of ['en', 'ko']) {
      const view = mount(data, 'mac', lang);
      for (const os of ['mac', 'win', 'lin']) {
        view.select(os);
        assert.doesNotMatch(view.html(), /Werkschaft-darwin-arm64\.app\.tar\.gz|macUpdater/);
        assert.ok(downloadLinks(view.html()).every((url) => !url.endsWith('.app.tar.gz')));
      }
    }
  }
});

test('install page static fallback stays GUI-only and resolves availability at Latest', () => {
  const html = readFileSync('site/install.html', 'utf8');
  assert.doesNotMatch(html, /v0\.53\.2|install\.sh|claude plugin|ws-mcp-linux|\.app\.tar\.gz/);
  assert.doesNotMatch(html, STALE_VERSION);
  assert.equal(downloadLinks(html).length, 0);
  assert.equal(html.includes('/releases/download/'), false);
  assert.match(html, /href="https:\/\/github.com\/kang-sw\/werkschaft\/releases\/latest">View available desktop downloads/);
  assert.match(html, /Windows x64 setup \(recommended\)/);
  assert.match(html, /Check GitHub Latest for the formats published/);
  assert.match(html, /<section class="[^"]*" id="download"/);
  for (const os of ['mac', 'win', 'lin']) assert.match(html, new RegExp(`class="dl-os-tab" id="dl-tab-${os}"`));
  assert.match(html, /id="dl-stage"/);
  assert.match(html, /id="security"/);
  assert.match(html, /id="dl-pol-btn"/);
  assert.match(html, /Code Signing Policy/);
  assert.match(html, /class="dl-meta-ver"/);
  for (const asset of ['release-data.js', 'i18n.js', 'download.js', 'app.js', 'styles.css', 'download.css']) {
    assert.ok(localRefs(html).includes(asset), `install.html loads ${asset}`);
  }
  for (const file of ['site/download.js', 'site/app.js', 'site/i18n.js', 'scripts/build-werkschaft-release-data.mjs']) {
    assert.doesNotMatch(readFileSync(file, 'utf8'), /v0\.53\.2/);
  }
});

test('landing page links the install CTA, keeps legacy anchors, and loads no removed asset', () => {
  const html = readFileSync('site/index.html', 'utf8');
  assert.doesNotMatch(html, STALE_VERSION);
  assert.equal(html.includes('/releases/download/'), false);
  assert.doesNotMatch(html, /install\.sh|claude plugin|ws-mcp-linux|\.app\.tar\.gz|docs\.html/);
  // The Download CTA block owns id="download" so legacy #download links land on it.
  const cta = html.slice(html.indexOf('id="download"'));
  assert.ok(html.includes('id="download"'));
  assert.match(cta.slice(0, cta.indexOf('</p>')), /id="hero-cta" href="\.\/install\.html"/);
  assert.match(html, /<a id="security" href="\.\/install\.html#security">/);
  assert.match(html, /location\.replace\('\.\/install\.html#security'\)/);
  for (const href of ['./install.html', './changelog.html', 'https://github.com/kang-sw/werkschaft']) {
    assert.ok(html.includes(`href="${href}"`), `links ${href}`);
  }
  const refs = localRefs(html);
  for (const asset of REMOVED_ASSETS) assert.equal(refs.includes(asset), false, `index.html loads ${asset}`);
  for (const asset of ['media-data.js', 'tour.js', 'i18n.js', 'app.js']) assert.ok(refs.includes(asset), `index.html loads ${asset}`);
  // No-JS: the tour section is a placeholder linking GitHub Latest, never an empty player.
  const tour = html.slice(html.indexOf('id="tour-stage"'), html.indexOf('id="tour-meta"'));
  assert.ok(tour.includes(`href="${LATEST}"`));
  assert.equal(html.includes('<video'), false);
});

test('every page resolves its local assets and translation keys; no page loads a removed asset', () => {
  const dicts = {
    'site/index.html': loadDict(['site/i18n.js']),
    'site/install.html': loadDict(['site/i18n.js']),
    'site/changelog.html': loadDict(['site/i18n.js', 'site/changelog.js']),
  };
  for (const file of ['site/index.html', 'site/install.html', 'site/changelog.html', 'site/docs.html']) {
    const html = readFileSync(file, 'utf8');
    for (const ref of localRefs(html)) {
      assert.ok(existsSync(join('site', ref)), `${file} references missing ./${ref}`);
      assert.equal(REMOVED_ASSETS.includes(ref), false, `${file} loads removed ${ref}`);
    }
    if (!dicts[file]) continue;
    for (const key of pageKeys(html)) {
      for (const lang of ['en', 'ko']) assert.ok(key in dicts[file][lang], `${file}: ${lang} key ${key}`);
    }
  }
  for (const asset of REMOVED_ASSETS) assert.equal(existsSync(join('site', asset)), false, `site/${asset} removed`);
});

test('docs page is a static redirect stub to the landing page', () => {
  const html = readFileSync('site/docs.html', 'utf8');
  assert.match(html, /<meta http-equiv="refresh" content="0; url=\.\/index\.html">/);
  assert.match(html, /<link rel="canonical" href="https:\/\/kang-sw\.github\.io\/werkschaft\/">/);
  assert.match(html, /<a href="\.\/index\.html">/);
  assert.equal(/<script/i.test(html), false);
});

test('changelog static fallback uses current download and signing copy', () => {
  const html = readFileSync('site/changelog.html', 'utf8');
  assert.equal(html.includes('v0.53.2'), false);
  assert.equal(html.includes('SignPath OSS (Windows)'), false);
  assert.match(html, /Code Signing Policy/);
});

test('tour media manifest keeps four languages with pending or https sources', () => {
  const context = { window: {}, URL };
  vm.runInNewContext(readFileSync('site/media-data.js', 'utf8'), context);
  const tour = JSON.parse(JSON.stringify(context.window.WS_MEDIA)).tour;
  assertTourConsumerRoundTrip(tour);

  // A release-cut edit is validated in memory so this test remains green when
  // media-data.js changes from pending placeholders to published URLs.
  const publishedSource = readFileSync('site/media-data.js', 'utf8')
    .replaceAll('src: null', "src: 'https://github.com/kang-sw/werkschaft/releases/download/v0.57.0/werkschaft-tour.mp4'");
  const publishedContext = { window: {} };
  vm.runInNewContext(publishedSource, publishedContext);
  const published = assertTourConsumerRoundTrip(publishedContext.window.WS_MEDIA.tour);
  assert.equal(published.languages.every((l) => l.src.startsWith('https://')), true);
  const assets = (languages) => JSON.parse(JSON.stringify(languages.map((l) => [l.poster, l.tracks])));
  assert.deepEqual(assets(publishedContext.window.WS_MEDIA.tour.languages), assets(tour.languages));
});

function shippedTour() {
  const context = { window: {} };
  vm.runInNewContext(readFileSync('site/media-data.js', 'utf8'), context);
  return JSON.parse(JSON.stringify(context.window.WS_MEDIA)).tour;
}

test('tour manifest assets exist, are all referenced, and sources are pending or https', () => {
  const { languages } = shippedTour();
  const posters = new Set();
  const captions = new Set();
  for (const l of languages) {
    assert.ok(l.src === null || /^https:\/\//.test(l.src), `${l.key} src`);
    for (const [ref, set] of [[l.poster, posters], ...l.tracks.map((tr) => [tr.src, captions])]) {
      assert.match(ref, /^\.\/(posters|captions)\//, `${l.key} asset path`);
      assert.ok(existsSync(join('site', ref)), `${l.key} references missing ${ref}`);
      set.add(ref);
    }
    assert.ok(statSync(join('site', l.poster)).size > 0, `${l.key} poster is empty`);
  }
  assert.equal([...captions].filter((ref) => ref.endsWith('.vtt')).length, 8);
  assert.equal([...posters].filter((ref) => ref.endsWith('.jpg')).length, 4);
  for (const [dir, set] of [['captions', captions], ['posters', posters]]) {
    assert.deepEqual(readdirSync(join('site', dir)).map((name) => `./${dir}/${name}`).sort(), [...set].sort());
  }
});

// Strict subset of WebVTT the site ships: cues only, no settings, STYLE or NOTE.
function validateVtt(source, { maxLine, durationSec }) {
  const [header, ...blocks] = source.replace(/\r\n?/g, '\n').replace(/\n+$/, '').split(/\n{2,}/);
  assert.equal(header.replace(/^\uFEFF/, ''), 'WEBVTT', 'header');
  assert.ok(blocks.length, 'no cues');
  const stamp = '(\\d{2}):([0-5]\\d):([0-5]\\d)\\.(\\d{3})';
  const timing = new RegExp(`^${stamp} --> ${stamp}$`);
  const ms = ([h, m, s, f]) => ((Number(h) * 60 + Number(m)) * 60 + Number(s)) * 1000 + Number(f);
  let previousEnd = 0;
  for (const block of blocks) {
    const lines = block.split('\n');
    if (!lines[0].includes('-->')) lines.shift(); // optional cue identifier
    const match = timing.exec(lines.shift() ?? '');
    assert.ok(match, `bad timing line in cue: ${block}`);
    const start = ms(match.slice(1, 5));
    const end = ms(match.slice(5, 9));
    assert.ok(start < end, `empty interval: ${block}`);
    assert.ok(start >= previousEnd, `overlapping cue: ${block}`);
    previousEnd = end;
    assert.ok(lines.length >= 1 && lines.every((line) => line.trim()), `empty cue text: ${block}`);
    assert.ok(lines.length <= 2, `more than 2 lines: ${block}`);
    for (const line of lines) assert.ok([...line].length <= maxLine, `line over ${maxLine}: ${line}`);
  }
  assert.ok(previousEnd <= durationSec * 1000, 'cues run past the video');
}

test('tour captions are well-formed WebVTT within line and duration bounds', () => {
  const bounds = { en: 45, ko: 34, ja: 34, 'zh-Hans': 34 };
  let files = 0;
  for (const l of shippedTour().languages) {
    for (const tr of l.tracks) {
      assert.ok(tr.srclang in bounds, `no line bound for ${tr.srclang}`);
      const source = readFileSync(join('site', tr.src), 'utf8');
      assert.doesNotThrow(() => validateVtt(source, { maxLine: bounds[tr.srclang], durationSec: l.durationSec }), tr.src);
      files += 1;
    }
  }
  assert.equal(files, 8);
});

test('tour caption validator rejects malformed input', () => {
  const limits = { maxLine: 4, durationSec: 10 };
  const vtt = (...blocks) => ['WEBVTT', ...blocks].join('\n\n') + '\n';
  const cue = (start, end, body = 'ok') => `00:00:${start}.000 --> 00:00:${end}.000\n${body}`;
  // Four astral code points are eight UTF-16 units and still within the bound.
  assert.doesNotThrow(() => validateVtt(vtt(cue('01', '02', '𠀋𠀋𠀋𠀋'), cue('02', '10', 'a\nb')), limits));
  for (const [source, reason] of [
    [cue('01', '02'), /header/],
    [vtt('00:01.000 --> 00:02.000\nok'), /bad timing/],
    [vtt(`00:00:01.000 --> 00:00:02.000 line:0\nok`), /bad timing/],
    [vtt('STYLE\n::cue { color: red; }', cue('01', '02')), /bad timing/],
    [vtt(cue('02', '02')), /empty interval/],
    [vtt(cue('01', '03'), cue('02', '04')), /overlapping/],
    [vtt(cue('01', '02', '')), /empty cue text/],
    [vtt(cue('01', '02', 'a\nb\nc')), /more than 2 lines/],
    [vtt(cue('01', '02', 'abcde')), /line over 4/],
    [vtt(cue('01', '11')), /past the video/],
  ]) {
    assert.throws(() => validateVtt(source, limits), reason, source);
  }
});

test('tour caption cue style is high contrast', () => {
  const css = readFileSync('site/landing.css', 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].filter((m) => m[1].trim() === 'video.tour-video::cue');
  assert.equal(rules.length, 1, 'one standalone video.tour-video::cue rule');
  const declarations = Object.fromEntries(rules[0][2].split(';').filter((d) => d.includes(':'))
    .map((d) => [d.slice(0, d.indexOf(':')).trim(), d.slice(d.indexOf(':') + 1).trim()]));
  assert.equal(declarations['background-color'], 'rgba(15, 23, 42, 0.88)');
  assert.equal(declarations.color, '#ffffff');
});

// Only the DOM boundary is stubbed. A <track> child owns one TextTrack that is
// listed in its parent's textTracks; in-band tracks are listed with no element.
function fakeTourDom({ textTracks = true, trackEvents = true, inBand = [] } = {}) {
  const videos = [];
  function listenable(target) {
    target.listeners = {};
    target.addEventListener = (type, fn) => { (target.listeners[type] ??= []).push(fn); };
    target.dispatch = (type) => { for (const fn of target.listeners[type] ?? []) fn(); };
    return target;
  }
  function element(tag) {
    const attributes = {};
    const node = listenable({
      tagName: tag, children: [], parentNode: null, classList: { add() {}, remove() {} },
      get firstChild() { return this.children[0] ?? null; },
      get childElementCount() { return this.children.length; },
      setAttribute(name, value) { attributes[name] = String(value); },
      getAttribute(name) { return attributes[name] ?? null; },
      removeAttribute(name) { delete attributes[name]; },
      appendChild(child) {
        child.parentNode = this;
        this.children.push(child);
        if (child.track && this.textTracks) this.textTracks.push(child.track);
        return child;
      },
      removeChild(child) {
        this.children.splice(this.children.indexOf(child), 1);
        child.parentNode = null;
        if (child.track && this.textTracks) this.textTracks.splice(this.textTracks.indexOf(child.track), 1);
      },
      replaceChildren(...next) { this.children = []; for (const child of next) this.appendChild(child); },
      querySelectorAll(selector) { return this.children.filter((child) => child.tagName === selector); },
      pause() {}, load() {},
    });
    if (tag === 'track') node.track = { mode: 'disabled' };
    if (tag === 'video') {
      if (textTracks) {
        node.textTracks = inBand.slice();
        if (trackEvents) listenable(node.textTracks);
      }
      videos.push(node);
    }
    return node;
  }
  const roots = { 'tour-stage': element('div'), 'tour-langs': element('div'), 'tour-meta': element('p') };
  const document = { getElementById: (id) => roots[id], createElement: element,
    createElementNS: (ns, tag) => element(tag) };
  return { document, videos, roots };
}
function mountTour(options, pending = []) {
  const dom = fakeTourDom(options);
  const tour = shippedTour();
  for (const l of tour.languages) l.src = pending.includes(l.key) ? null : `https://example.test/${l.key}.mp4`;
  const context = { window: { WS_MEDIA: { tour } }, document: dom.document, URL };
  vm.runInNewContext(readFileSync('site/tour.js', 'utf8'), context);
  context.window.WsTour(() => (key) => key, () => 'en').render();
  const click = (key) => dom.roots['tour-langs'].children
    .find((b) => b.getAttribute('data-tour-lang') === key).dispatch('click');
  return { ...dom, click, stage: dom.roots['tour-stage'] };
}
const listenerCounts = (video) => [video.listeners.loadedmetadata?.length, video.textTracks.listeners.addtrack?.length];

test('tour player disables in-band text tracks only, with one listener each', () => {
  const early = { mode: 'showing' };
  const view = mountTour({ inBand: [early] });
  const [video] = view.videos;
  assert.equal(early.mode, 'disabled', 'present when fill() runs');

  const domTracks = video.querySelectorAll('track').map((node) => node.track);
  domTracks[0].mode = 'showing';
  domTracks[1].mode = 'hidden';
  for (const [target, type] of [[video, 'loadedmetadata'], [video.textTracks, 'addtrack']]) {
    const late = { mode: 'showing' };
    video.textTracks.push(late);
    target.dispatch(type);
    assert.equal(late.mode, 'disabled', type);
    assert.deepEqual(domTracks.map((tr) => tr.mode), ['showing', 'hidden'], type);
  }

  for (const key of ['ko', 'ja', 'zh-Hans', 'en']) {
    const stale = { mode: 'showing' };
    video.textTracks.push(stale);
    view.click(key);
    assert.equal(stale.mode, 'disabled', `switch to ${key}`);
    assert.equal(view.stage.firstChild, video, 'the same <video> is reused');
    assert.deepEqual(listenerCounts(video), [1, 1], `listeners after ${key}`);
  }
  assert.equal(view.videos.length, 1);
});

test('tour player ignores late track events after teardown', () => {
  const view = mountTour({}, ['ko']);
  const [video] = view.videos;
  view.click('ko');
  assert.notEqual(view.stage.firstChild, video);
  assert.doesNotThrow(() => {
    video.dispatch('loadedmetadata');
    video.textTracks.dispatch('addtrack');
  });
  view.click('en');
  assert.equal(view.videos.length, 2);
  assert.deepEqual(listenerCounts(view.videos[1]), [1, 1]);
});

test('tour player tolerates missing textTracks support', () => {
  for (const options of [{ textTracks: false }, { trackEvents: false, inBand: [{ mode: 'showing' }] }]) {
    const view = mountTour(options);
    const [video] = view.videos;
    view.click('ko');
    assert.doesNotThrow(() => video.dispatch('loadedmetadata'));
    assert.equal(view.stage.firstChild, video);
    assert.equal(video.querySelectorAll('track').length, 2);
  }
});

test('tour controller validation turns missing or invalid media into placeholders', () => {
  const normalize = (media) => JSON.parse(JSON.stringify(tourNormalize()(media)));
  for (const media of [undefined, null, 42, {}, { tour: { languages: 'nope' } }]) {
    assert.deepEqual(normalize(media), { fallbackUrl: LATEST, defaultLang: '', languages: [] });
  }
  const manifest = { window: {} };
  vm.runInNewContext(readFileSync('site/media-data.js', 'utf8'), manifest);
  const shipped = assertTourConsumerRoundTrip(manifest.window.WS_MEDIA.tour);
  const mixed = normalize({ tour: { fallbackUrl: 'http://insecure.test/', defaultLang: 'fr', languages: [
    { key: 'fr', label: 'Français', src: 'https://example.test/fr.mp4' },
    { key: 'en', label: 'English', src: 'http://example.test/en.mp4', poster: '../escape.png' },
    { key: 'ko', label: '한국어', src: 'javascript:alert(1)' },
    { key: 'ja', label: '日本語', src: 'https://example.test/ja.mp4', type: 'text/html', durationSec: -3,
      poster: './tour/ja.jpg', tracks: [
        { src: './tour/ja.vtt', srclang: 'ja', label: '日本語', kind: 'captions', default: true },
        { src: './tour/en.vtt', srclang: 'en', label: 'English', kind: 'bogus', default: true },
        { src: 'http://example.test/x.vtt', srclang: 'en' },
        { src: './tour/zz.vtt', srclang: '!!' },
      ] },
    { key: 'ja', label: 'duplicate', src: 'https://example.test/dup.mp4' },
  ] } });
  assert.equal(mixed.fallbackUrl, LATEST);
  assert.equal(mixed.defaultLang, 'en');
  assert.deepEqual(mixed.languages.map((l) => [l.key, l.src]), [['en', ''], ['ko', ''], ['ja', 'https://example.test/ja.mp4']]);
  const ja = mixed.languages[2];
  assert.equal(mixed.languages[0].poster, '');
  assert.deepEqual([ja.type, ja.durationSec, ja.poster], ['video/mp4', 0, './tour/ja.jpg']);
  assert.deepEqual(ja.tracks, [
    { src: './tour/ja.vtt', srclang: 'ja', label: '日本語', kind: 'captions', isDefault: true },
    { src: './tour/en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', isDefault: false },
  ]);
});
