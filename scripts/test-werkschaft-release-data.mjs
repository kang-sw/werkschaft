import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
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

test('static onboarding stays GUI-only and resolves availability at Latest', () => {
  const html = readFileSync('site/index.html', 'utf8');
  assert.doesNotMatch(html, /v0\.53\.2|install\.sh|claude plugin|ws-mcp-linux|\.app\.tar\.gz/);
  const links = downloadLinks(html);
  assert.equal(links.length, 0);
  assert.match(html, /href="https:\/\/github.com\/kang-sw\/werkschaft\/releases\/latest">View available desktop downloads/);
  assert.match(html, /Windows x64 setup \(recommended\)/);
  assert.match(html, /Check GitHub Latest for the formats published/);
  for (const file of ['site/download.js', 'site/app.js', 'site/i18n.js', 'scripts/build-werkschaft-release-data.mjs']) {
    assert.doesNotMatch(readFileSync(file, 'utf8'), /v0\.53\.2/);
  }
});

test('docs and changelog static fallbacks use current download and signing copy', () => {
  for (const file of ['site/docs.html', 'site/changelog.html']) {
    const html = readFileSync(file, 'utf8');
    assert.equal(html.includes('v0.53.2'), false);
    assert.equal(html.includes('SignPath OSS (Windows)'), false);
    assert.match(html, /Code Signing Policy/);
  }
  assert.match(readFileSync('site/docs.html', 'utf8'), /Download Latest/);
});
