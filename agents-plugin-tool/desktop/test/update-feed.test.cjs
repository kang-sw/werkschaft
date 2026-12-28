'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const test = require('node:test');
const f = require('../electron/update-feed.cjs');
const { TAURI_KEY, TAURI_SIGNATURE, makeKey, MAC, release, manifest, fakeFetch, fakeTimers, sha256 } = require('./update-fixtures.cjs');

const API = `${f.GITHUB_API}/repos/${f.REPO}/releases`;
const v = (text) => f.parseSemver(text);
const newFeed = (fetch, extra = {}) => new f.Feed({ platform: MAC, fetch, pubkey: TAURI_KEY, ...extra });

test('constants match updates/feed.rs', () => {
  assert.equal(f.REPO, 'kang-sw/werkschaft');
  assert.equal(f.EVALUATION, 'http://127.0.0.1:43137');
  assert.equal(f.MANIFEST, 'werkschaft-tauri-update.json');
  assert.equal(f.MAX_JSON, 4 << 20);
  assert.equal(f.MAX_PAYLOAD, 256 << 20);
  assert.equal(f.PAGES, 30);
  assert.equal(f.PAGE_SIZE, 10);
  assert.equal(f.DOWNLOAD_TIMEOUT_MS, 300_000);
  assert.equal(f.PORTABLE_DOWNLOAD_TIMEOUT_MS, 1_800_000);
  assert.equal(f.releasePage('1.2.3'), 'https://github.com/kang-sw/werkschaft/releases/tag/v1.2.3');
});

test('platform keys follow the installed bundle type', () => {
  assert.equal(f.platformFor('app', 'darwin', 'arm64').target, 'darwin-aarch64');
  assert.equal(f.platformFor('app', 'darwin', 'x64'), null);
  assert.equal(f.platformFor('nsis', 'win32', 'x64').target, 'windows-x86_64-nsis');
  assert.equal(f.platformFor('msi', 'win32', 'x64').asset, 'Werkschaft-win32-x64.msi');
  assert.deepEqual(f.platformFor('portable', 'win32', 'x64'), {
    bundle: 'portable', target: 'windows-x86_64-portable', asset: 'Werkschaft-win32-x64-portable.zip',
  });
  assert.deepEqual(f.platformFor('appimage', 'linux', 'x64'), {
    bundle: 'appimage', target: 'linux-x86_64-appimage', asset: 'Werkschaft-linux-x64.AppImage',
  });
  assert.equal(f.platformFor('appimage', 'linux', 'arm64'), null);
  assert.equal(f.platformFor('portable', 'linux', 'x64'), null);
  assert.equal(f.platformFor('msi', 'win32', 'arm64'), null);
  assert.equal(f.platformFor(null, 'darwin', 'arm64'), null);
  assert.equal(f.platformFor('nsis', 'darwin', 'arm64'), null);
});

test('only stable and canary.N release versions, no build metadata or leading zeros', () => {
  assert.ok(f.releaseVersion('1.2.0'));
  assert.ok(f.releaseVersion('1.2.0-canary.10'));
  for (const bad of ['1.2.0-canary.01', '1.2.0-canary.1+build', '1.2.1-beta.1', '01.2.0', '1.2', 'v1.2.0', '1.2.0-canary.x']) {
    assert.equal(f.releaseVersion(bad), null, bad);
  }
  assert.ok(f.compareSemver(v('1.2.0-canary.10'), v('1.2.0-canary.9')) > 0);
  assert.ok(f.compareSemver(v('1.2.0'), v('1.2.0-canary.99')) > 0);
  assert.equal(f.isCanary(v('0.55.0-canary.3')), true);
  assert.equal(f.isCanary(v('0.55.0')), false);
});

test('only an explicit return allows an older stable', () => {
  const stable = v('1.2.0'), newer = v('1.2.1-canary.1'), same = v('1.2.0-canary.99');
  assert.equal(f.matches('stable', stable, newer), false);
  assert.equal(f.matches('stable', stable, same), true);
  assert.equal(f.matches('stable-return', stable, newer), true);
  assert.equal(f.matches('stable-return', newer, same), false);
  assert.equal(f.matches('stable-return', stable, stable), false);
  assert.equal(f.matches('stable', newer, stable), false);
  assert.equal(f.matches('canary', newer, stable), true);
  assert.equal(f.actionLabel('stable'), null);
  assert.equal(f.actionLabel('stable-return'), 'stable-return');
});

test('strict channels and page-local canary order', () => {
  const draft = { ...release('v1.3.0-canary.1'), draft: true };
  const page = [
    release('v1.5.0-canary.1', { prerelease: false }),
    release('v1.4.0-canary.1', { complete: false }),
    draft,
    release('v1.2.0-canary.9'),
    release('v1.2.0-canary.10'),
    release('v1.2.1-beta.1', { prerelease: true }),
  ].map(f.parseRelease);
  assert.equal(f.format(f.bestCanary(page, MAC)), '1.2.0-canary.10');
  assert.ok(page.every(r => f.eligible(r, MAC, false) === null));
  assert.ok(f.eligible(f.parseRelease(release('v1.2.0')), MAC, false));
  // Assets of another platform do not make a release eligible.
  assert.equal(f.eligible(f.parseRelease(release('v1.2.0', { platform: f.PLATFORMS.nsis })), MAC, false), null);
  assert.ok(f.eligible(f.parseRelease(release('v1.2.0', { platform: f.PLATFORMS.nsis })), f.PLATFORMS.nsis, false));
  assert.throws(() => f.parseRelease({ tag_name: 'v1', prerelease: 'no', draft: false }), /metadata is invalid/);
});

test('the manifest needs the exact platform url, checksum, size and signature', () => {
  const target = v('1.2.0');
  const data = { url: f.assetUrl(f.GITHUB, 'v1.2.0', MAC.asset), sha256: 'a'.repeat(64), signature: 'sig', size: 100 };
  const wrap = (entry) => ({ platforms: { [MAC.target]: entry } });
  assert.ok(f.manifestEntry(wrap(data), target, MAC));
  for (const field of ['url', 'sha256', 'size', 'signature']) {
    const missing = { ...data };
    delete missing[field];
    assert.throws(() => f.manifestEntry(wrap(missing), target, MAC), /integrity/, field);
  }
  for (const wrong of [{ url: 'https://example.com/app.tar.gz' }, { sha256: 'A'.repeat(64) }, { size: 0 },
    { size: f.MAX_PAYLOAD + 1 }, { size: 1.5 }, { signature: ' ' }, { signature: 'x'.repeat(4097) }]) {
    assert.throws(() => f.manifestEntry(wrap({ ...data, ...wrong }), target, MAC), /integrity/, JSON.stringify(wrong).slice(0, 40));
  }
  assert.ok(f.manifestEntry(wrap({ ...data, size: f.MAX_PAYLOAD }), target, MAC));
  assert.throws(() => f.manifestEntry(wrap(data), target, f.PLATFORMS.nsis), /integrity/);
});

test('stable check selects the latest release and its manifest', async () => {
  const bytes = Buffer.from('payload');
  const calls = [];
  const feed = newFeed(fakeFetch({
    [`${API}/latest`]: { json: release('v1.3.0') },
    [f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)]: { json: manifest('1.3.0', bytes, 'sig') },
  }, calls));
  const { offer, limited } = await feed.check('stable', '1.2.0');
  assert.equal(limited, false);
  assert.equal(offer.version, '1.3.0');
  assert.equal(offer.action, 'stable');
  assert.equal(offer.size(), bytes.length);
  assert.equal(calls[0].init.headers['User-Agent'], 'werkschaft-desktop');
  assert.equal(calls[0].init.headers.Accept, 'application/json');
  assert.equal(calls[0].init.redirect, 'manual');
  assert.equal((await feed.check('stable', '1.3.0')).offer, null);
  // A newer canary never takes a stable offer; 404 means no release.
  assert.equal((await feed.check('stable', '1.3.1-canary.1')).offer, null);
  assert.deepEqual(await newFeed(fakeFetch({})).check('stable', '1.0.0'), { offer: null, limited: false });
});

test('stable check refuses a release with a manifest but broken assets or mismatched versions', async () => {
  const broken = { ...release('v1.3.0'), assets: release('v1.3.0').assets.slice(0, 1) };
  await assert.rejects(newFeed(fakeFetch({ [`${API}/latest`]: { json: broken } })).check('stable', '1.2.0'),
    /missing valid update assets/);
  const feed = newFeed(fakeFetch({
    [`${API}/latest`]: { json: release('v1.3.0') },
    [f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)]: { json: manifest('1.3.1', Buffer.from('x'), 'sig') },
  }));
  await assert.rejects(feed.check('stable', '1.2.0'), /versions differ/);
  await assert.rejects(newFeed(fakeFetch({ [`${API}/latest`]: new Response('{', { status: 200 }) })).check('stable', '1.2.0'),
    /metadata is invalid/);
  await assert.rejects(newFeed(fakeFetch({ [`${API}/latest`]: new Response('no', { status: 500 }) })).check('stable', '1.2.0'),
    /refused the request/);
});

test('canary check pages through at most 30 full pages', async () => {
  const filler = (page) => Array.from({ length: f.PAGE_SIZE }, (_, i) => release(`v0.${page}.${i}`));
  const routes = {};
  for (let page = 1; page <= f.PAGES; page++) routes[`${API}?per_page=${f.PAGE_SIZE}&page=${page}`] = { json: filler(page) };
  const calls = [];
  assert.deepEqual(await newFeed(fakeFetch(routes, calls)).check('canary', '1.0.0'), { offer: null, limited: true });
  assert.equal(calls.length, f.PAGES);
  // A short page ends the search without the limit.
  routes[`${API}?per_page=${f.PAGE_SIZE}&page=3`] = { json: filler(3).slice(0, 5) };
  assert.deepEqual(await newFeed(fakeFetch(routes)).check('canary', '1.0.0'), { offer: null, limited: false });
  // The first page holding an eligible canary decides.
  const bytes = Buffer.from('canary');
  routes[`${API}?per_page=${f.PAGE_SIZE}&page=2`] = { json: [...filler(2).slice(1), release('v1.1.0-canary.2')] };
  routes[f.assetUrl(f.GITHUB, 'v1.1.0-canary.2', f.MANIFEST)] = { json: manifest('1.1.0-canary.2', bytes, 'sig') };
  const found = await newFeed(fakeFetch(routes)).check('canary', '1.0.0');
  assert.equal(found.offer.version, '1.1.0-canary.2');
  assert.equal(found.offer.action, 'canary');
  // An older canary than the running one is no offer.
  assert.equal((await newFeed(fakeFetch(routes)).check('canary', '1.1.0')).offer, null);
  await assert.rejects(newFeed(fakeFetch({})).check('canary', '1.0.0'), /release list is missing/);
});

test('canary selection is first-matching-page at PAGE_SIZE boundaries, not global', async () => {
  const filler = (page) => Array.from({ length: f.PAGE_SIZE }, (_, i) => release(`v0.${page}.${i}`));
  const bytes = Buffer.from('canary');
  const page1 = `${API}?per_page=${f.PAGE_SIZE}&page=1`;
  const page2 = `${API}?per_page=${f.PAGE_SIZE}&page=2`;
  const page3 = `${API}?per_page=${f.PAGE_SIZE}&page=3`;
  const manifestRoute = (version) => ({ json: manifest(version, bytes, 'sig') });
  // Eligible in the last slot of page 1 beats a higher canary on page 2,
  // and page 2 is never fetched.
  const firstCalls = [];
  const firstRoutes = {
    [page1]: { json: [...filler(1).slice(0, f.PAGE_SIZE - 1), release('v1.1.0-canary.2')] },
    [page2]: { json: [release('v1.9.0-canary.9')] },
    [f.assetUrl(f.GITHUB, 'v1.1.0-canary.2', f.MANIFEST)]: manifestRoute('1.1.0-canary.2'),
    [f.assetUrl(f.GITHUB, 'v1.9.0-canary.9', f.MANIFEST)]: manifestRoute('1.9.0-canary.9'),
  };
  const first = await newFeed(fakeFetch(firstRoutes, firstCalls)).check('canary', '1.0.0');
  assert.equal(first.offer.version, '1.1.0-canary.2');
  assert.deepEqual(firstCalls.map(call => call.url),
    [page1, f.assetUrl(f.GITHUB, 'v1.1.0-canary.2', f.MANIFEST)]);
  // Eligible in the first slot of page 2 (after a full page 1) beats a
  // higher canary on page 3, and page 3 is never fetched.
  const secondCalls = [];
  const secondRoutes = {
    [page1]: { json: filler(1) },
    [page2]: { json: [release('v1.2.0-canary.1'), ...filler(2).slice(0, f.PAGE_SIZE - 1)] },
    [page3]: { json: [release('v1.9.0-canary.9')] },
    [f.assetUrl(f.GITHUB, 'v1.2.0-canary.1', f.MANIFEST)]: manifestRoute('1.2.0-canary.1'),
    [f.assetUrl(f.GITHUB, 'v1.9.0-canary.9', f.MANIFEST)]: manifestRoute('1.9.0-canary.9'),
  };
  const second = await newFeed(fakeFetch(secondRoutes, secondCalls)).check('canary', '1.0.0');
  assert.equal(second.offer.version, '1.2.0-canary.1');
  assert.deepEqual(secondCalls.map(call => call.url),
    [page1, page2, f.assetUrl(f.GITHUB, 'v1.2.0-canary.1', f.MANIFEST)]);
});

test('a >1 MiB multi-asset canary page succeeds and selection continues to the next page', async () => {
  const multiAsset = (tag) => {
    const base = release(tag);
    const assets = [...base.assets];
    for (let i = assets.length; i < 33; i++) {
      assets.push({ name: `extra-${i}.bin`, padding: 'x'.repeat(4096),
        browser_download_url: f.assetUrl(f.GITHUB, tag, `extra-${i}.bin`) });
    }
    return { ...base, assets };
  };
  const page1 = Array.from({ length: f.PAGE_SIZE }, (_, i) => multiAsset(`v0.1.${i}`));
  const serialized = Buffer.byteLength(JSON.stringify(page1));
  assert.ok(serialized > (1 << 20), `page1 serialized ${serialized} bytes`);
  assert.ok(serialized < f.MAX_JSON, `page1 serialized ${serialized} bytes`);
  const page1Url = `${API}?per_page=${f.PAGE_SIZE}&page=1`;
  const page2Url = `${API}?per_page=${f.PAGE_SIZE}&page=2`;
  const calls = [];
  const routes = {
    [page1Url]: { json: page1 },
    [page2Url]: { json: [release('v1.1.0-canary.2')] },
    [f.assetUrl(f.GITHUB, 'v1.1.0-canary.2', f.MANIFEST)]:
      { json: manifest('1.1.0-canary.2', Buffer.from('canary'), 'sig') },
  };
  const found = await newFeed(fakeFetch(routes, calls)).check('canary', '1.0.0');
  assert.equal(found.offer.version, '1.1.0-canary.2');
  assert.deepEqual(calls.slice(0, 2).map(call => call.url), [page1Url, page2Url]);
});

test('JSON overflow by advertised content-length reports advertised bytes with a stripped diagnostic', async () => {
  const url = 'https://user:SECRET-PASS@api.github.com/repos/kang-sw/werkschaft/releases/latest?token=SECRET-QUERY#SECRET-FRAGMENT';
  const over = newFeed(fakeFetch({ [url]: new Response('SECRET-BODY', { status: 200,
    headers: { 'content-length': String(f.MAX_JSON + 1) } }) }));
  const error = await over.json(url).catch(e => e);
  assert.equal(error.message, 'The update response exceeded its expected size.');
  assert.deepEqual(error.updateDiagnostic, { host: 'api.github.com',
    pathname: '/repos/kang-sw/werkschaft/releases/latest',
    limitBytes: f.MAX_JSON, observedBytes: f.MAX_JSON + 1 });
  const serialized = `${error.message} ${JSON.stringify(error.updateDiagnostic)}`;
  for (const secret of ['SECRET-PASS', 'SECRET-QUERY', 'SECRET-FRAGMENT', 'SECRET-BODY', 'user:']) {
    assert.ok(!serialized.includes(secret), secret);
  }
  // Exactly at the limit is not a header overflow: it falls through to parsing.
  const atLimit = newFeed(fakeFetch({ [url]: new Response('x', { status: 200,
    headers: { 'content-length': String(f.MAX_JSON) } }) }));
  const atError = await atLimit.json(url).catch(e => e);
  assert.equal(atError.message, 'The update metadata is invalid.');
  assert.equal(atError.updateDiagnostic, undefined);
});

test('JSON overflow by streamed chunks reports cumulative bytes including the offending chunk, stripped', async () => {
  const url = 'https://user:SECRET-PASS@api.github.com/repos/kang-sw/werkschaft/releases?per_page=10&page=1&token=SECRET-QUERY#SECRET-FRAGMENT';
  const chunk = Buffer.alloc(1 << 20);
  let yielded = 0, closed = false;
  const body = { async *[Symbol.asyncIterator]() {
    try { for (;;) { yielded++; yield chunk; } } finally { closed = true; }
  } };
  const feed = newFeed(async () => ({ status: 200, headers: new Headers(), body }));
  const error = await feed.json(url).catch(e => e);
  assert.equal(error.message, 'The update response exceeded its expected size.');
  assert.deepEqual(error.updateDiagnostic, { host: 'api.github.com',
    pathname: '/repos/kang-sw/werkschaft/releases',
    limitBytes: f.MAX_JSON, observedBytes: f.MAX_JSON + (1 << 20) });
  assert.equal(yielded, 5);
  assert.equal(closed, true);
  const serialized = `${error.message} ${JSON.stringify(error.updateDiagnostic)}`;
  for (const secret of ['SECRET-PASS', 'SECRET-QUERY', 'SECRET-FRAGMENT', 'user:', 'per_page']) {
    assert.ok(!serialized.includes(secret), secret);
  }
});

test('stable-return offers the lower stable only to a canary build', async () => {
  const routes = {
    [`${API}/latest`]: { json: release('v1.2.0') },
    [f.assetUrl(f.GITHUB, 'v1.2.0', f.MANIFEST)]: { json: manifest('1.2.0', Buffer.from('x'), 'sig') },
  };
  assert.equal((await newFeed(fakeFetch(routes)).check('stable-return', '1.3.0-canary.1')).offer.action, 'stable-return');
  assert.equal((await newFeed(fakeFetch(routes)).check('stable-return', '1.2.0')).offer, null);
});

test('redirects: https-only and at most 5 hops; the evaluation feed follows none', async () => {
  const url = `${API}/latest`;
  const hop = (n) => `https://objects.example/${n}`;
  const routes = { [url]: new Response(null, { status: 302, headers: { location: hop(1) } }) };
  for (let n = 1; n <= 5; n++) routes[hop(n)] = () => new Response(null, { status: 302, headers: { location: hop(n + 1) } });
  routes[hop(5)] = () => ({ json: release('v1.0.0') });
  assert.equal((await newFeed(fakeFetch(routes)).check('stable', '1.0.0')).offer, null);
  routes[hop(5)] = () => new Response(null, { status: 302, headers: { location: hop(6) } });
  routes[hop(6)] = () => ({ json: release('v1.0.0') });
  await assert.rejects(newFeed(fakeFetch(routes)).check('stable', '1.0.0'), /Could not reach/);
  const insecure = { [url]: new Response(null, { status: 301, headers: { location: 'http://plain.example/x' } }) };
  await assert.rejects(newFeed(fakeFetch(insecure)).check('stable', '1.0.0'), /Could not reach/);
  const evalUrl = `${f.EVALUATION}/repos/${f.REPO}/releases/latest`;
  const evaluation = newFeed(fakeFetch({ [evalUrl]: new Response(null, { status: 302, headers: { location: `${f.EVALUATION}/x` } }) }),
    { evaluation: true });
  await assert.rejects(evaluation.check('stable', '1.0.0'), /Could not reach/);
});

test('HTTP failures name the status, rate limits are distinct, and 404 stays null', async () => {
  const url = `${API}/latest`;
  const check = (response) => newFeed(fakeFetch({ [url]: response })).check('stable', '1.0.0');
  const message = async (response) => (await check(response).catch(error => error)).message;
  // The raw body (here carrying a secret) never reaches the message.
  assert.equal(await message(new Response('secret-body', { status: 429 })),
    'GitHub API rate limit exceeded (HTTP 429). Retry later.');
  assert.equal(await message(new Response('secret-body', { status: 403, headers: { 'x-ratelimit-remaining': '0' } })),
    'GitHub API rate limit exceeded (HTTP 403). Retry later.');
  assert.equal(await message(new Response('secret-body', { status: 403 })),
    'The update server refused the request (HTTP 403).');
  assert.equal(await message(new Response('secret-body', { status: 403, headers: { 'x-ratelimit-remaining': '2' } })),
    'The update server refused the request (HTTP 403).');
  assert.equal(await message(new Response('secret-body', { status: 401 })),
    'The update server refused the request (HTTP 401).');
  assert.equal(await message(new Response('secret-body', { status: 500 })),
    'The update server refused the request (HTTP 500).');
  assert.equal((await check(new Response('missing', { status: 404 }))).offer, null);
});

test('request failures: ETIMEDOUT is a timeout, other network errors are not', async () => {
  const timeout = Object.assign(new Error('request timed out'), { code: 'ETIMEDOUT' });
  const timedOut = newFeed(async () => { throw timeout; });
  await assert.rejects(timedOut.check('stable', '1.0.0'), { message: 'Timed out contacting the update feed.' });
  const raw = new Error('getaddrinfo failed https://api.github.com/repos/kang-sw/werkschaft/releases/latest?token=secret');
  const unreachable = newFeed(async () => { throw raw; });
  const error = await unreachable.check('stable', '1.0.0').catch(e => e);
  assert.equal(error.message, 'Could not reach the update feed.');
  assert.ok(!error.message.includes('secret'));
});

test('download is capped by the offer size, by header and by stream (abort)', async () => {
  const feed = newFeed(null);
  const offer = { version: '1.3.0', size: () => f.MAX_PAYLOAD };
  const url = f.assetUrl(f.GITHUB, 'v1.3.0', MAC.asset);
  feed.fetch = fakeFetch({ [url]: new Response('x', { status: 200, headers: { 'content-length': String(f.MAX_PAYLOAD + 1) } }) });
  await assert.rejects(feed.download(offer), /exceeded its expected size/);
  // A body that never ends: 1 MiB chunks of one shared buffer, no real allocation.
  const chunk = Buffer.alloc(1 << 20);
  let yielded = 0, closed = false;
  const body = { async *[Symbol.asyncIterator]() {
    try { for (;;) { yielded++; yield chunk; } } finally { closed = true; }
  } };
  let signal;
  feed.fetch = async (_url, init) => { signal = init.signal; return { status: 200, headers: new Headers(), body }; };
  await assert.rejects(feed.download(offer), /exceeded its expected size/);
  assert.equal(yielded, 257);
  assert.equal(closed, true);
  assert.equal(signal.aborted, true);
  feed.fetch = fakeFetch({});
  await assert.rejects(feed.download(offer), /update file is missing/);
});

test('timeouts: 15 s for metadata, 300 s for the download, and a stalled body', async () => {
  const timers = fakeTimers();
  const feed = newFeed(async (_url, init) => new Promise((_, reject) => init.signal.addEventListener('abort', () => reject(new Error('aborted')))),
    { timers });
  const checking = feed.check('stable', '1.0.0');
  await new Promise(setImmediate);
  assert.deepEqual(timers.delays(), [15_000, 15_000]);
  await timers.fire(15_000);
  await assert.rejects(checking, /Timed out contacting the update feed\./);
  assert.equal(timers.pending.size, 0);
  // Headers arrive, then the body stalls until the 300 s limit.
  const offer = { version: '1.3.0', size: () => 10 };
  const never = { [Symbol.asyncIterator]: () => ({ next: () => new Promise(() => {}), return: async () => ({ done: true }) }) };
  feed.fetch = async () => ({ status: 200, headers: new Headers(), body: never });
  const downloading = feed.download(offer);
  await new Promise(setImmediate);
  assert.ok(timers.delays().includes(300_000));
  await timers.fire(300_000);
  await assert.rejects(downloading, /download was interrupted/);
});

test('Offer.verify: checksum, the Tauri vector, a generated key, and the bound version', () => {
  const restore = (version, signature, bytes, pubkey = TAURI_KEY) => new f.Feed({ platform: MAC, fetch: null, pubkey })
    .restore({ action: 'stable-return', manifest: manifest(version, bytes, signature) }, '2.0.1-canary.1');
  const test = Buffer.from('test');
  restore('2.0.0', TAURI_SIGNATURE, test).verify(test);
  assert.throws(() => restore('2.0.0', TAURI_SIGNATURE, test).verify(Buffer.from('tes')), /checksum/);
  assert.throws(() => restore('2.0.0', TAURI_SIGNATURE, test).verify(Buffer.from('tAst')), /checksum/);
  assert.throws(() => restore('2.0.0', 'invalid-signature', test).verify(test), /signature could not be verified/);
  // Matching checksum, but the payload is not what the key signed.
  const tampered = Buffer.from('tesT');
  assert.throws(() => restore('2.0.0', TAURI_SIGNATURE, tampered).verify(tampered), /signature could not be verified/);
  const key = makeKey();
  const bytes = Buffer.from('generated payload');
  restore('2.0.0', key.sign(bytes, '2.0.0'), bytes, key.pubkey).verify(bytes);
  // Signed for another version, by another key, or with a mismatched key id.
  assert.throws(() => restore('2.0.0', key.sign(bytes, '2.0.2'), bytes, key.pubkey).verify(bytes), /signature/);
  assert.throws(() => restore('2.0.0', makeKey().sign(bytes, '2.0.0'), bytes, key.pubkey).verify(bytes), /signature/);
  assert.throws(() => restore('2.0.0', key.sign(bytes, '2.0.0', Buffer.alloc(8)), bytes, key.pubkey).verify(bytes), /signature/);
  assert.throws(() => restore('2.0.0', TAURI_SIGNATURE, test, key.pubkey).verify(test), /signature/);
});

test('restore drops an offer the running version no longer wants', () => {
  const feed = newFeed(null);
  const metadata = { action: 'stable', manifest: manifest('1.3.0', Buffer.from('x'), 'sig') };
  assert.equal(feed.restore(metadata, '1.2.0').version, '1.3.0');
  assert.equal(feed.restore(metadata, '1.3.0'), null);
  assert.throws(() => feed.restore({ action: 'stable', manifest: { version: '1.3.0+x' } }, '1.2.0'), /version is invalid/);
  assert.throws(() => feed.restore({ action: 'bogus', manifest: metadata.manifest }, '1.2.0'), /metadata is invalid/);
});

test('real fetch against a 127.0.0.1 server (evaluation mode, streamed body)', async (t) => {
  const key = makeKey();
  const bytes = Buffer.alloc(200_000, 7);
  const body = Buffer.from(JSON.stringify(manifest('1.3.0', bytes, key.sign(bytes, '1.3.0'))));
  const server = http.createServer((req, res) => {
    if (req.url === `/repos/${f.REPO}/releases/latest`) return res.end(JSON.stringify(release('v1.3.0')));
    if (req.url === `/${f.REPO}/releases/download/v1.3.0/${f.MANIFEST}`) return res.end(body);
    if (req.url === `/${f.REPO}/releases/download/v1.3.0/${MAC.asset}`) {
      res.write(bytes.subarray(0, 100_000));
      return setImmediate(() => res.end(bytes.subarray(100_000)));
    }
    res.statusCode = 404;
    res.end();
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const feed = new f.Feed({ platform: MAC, fetch: globalThis.fetch, pubkey: key.pubkey, evaluation: true });
  feed.api = feed.assets = `http://127.0.0.1:${server.address().port}`;
  const { offer } = await feed.check('stable', '1.2.0');
  const downloaded = await feed.download(offer);
  assert.equal(sha256(downloaded), sha256(bytes));
  offer.verify(downloaded);
});

test('revision equality routes only eligible targets to runtime with zero shell requests', async () => {
  const revision = '0123456789abcdef';
  for (const [action, current, target] of [
    ['stable', '1.2.0', '1.3.0'], ['stable', '1.2.0', '1.4.0'],
    ['canary', '1.2.0', '1.4.0-canary.2'], ['stable-return', '1.4.0-canary.2', '1.3.0'],
  ]) {
    const calls = [];
    const data = { ...manifest(target, Buffer.from('test'), TAURI_SIGNATURE), shellRevision: revision };
    // No shell integrity is needed to take the runtime-only route.
    data.platforms = {};
    const releaseURL = action === 'canary' ? API + `?per_page=${f.PAGE_SIZE}&page=1` : API + '/latest';
    const targetRelease = release('v' + target);
    const routes = { [releaseURL]: { json: action === 'canary' ? [targetRelease] : targetRelease },
      [f.assetUrl(f.GITHUB, 'v' + target, f.MANIFEST)]: { json: data } };
    const result = await newFeed(fakeFetch(routes, calls), { shellRevision: revision }).check(action, current);
    assert.equal(result.offer, null);
    assert.deepEqual(result.runtime, { action, version: target });
    assert.equal(calls.length, 2);
    assert.equal(calls.some(call => call.url.endsWith(MAC.asset)), false);
    assert.equal(newFeed(fakeFetch({}), { shellRevision: revision }).restore({ action, manifest: data }, current), null);
  }
  const calls = [];
  const routes = { [API + '/latest']: { json: release('v1.2.0') } };
  assert.equal((await newFeed(fakeFetch(routes, calls), { shellRevision: revision }).check('stable', '1.3.0')).offer, null);
  assert.equal(calls.length, 1, 'ineligible releases never reach revision comparison');
});

test('different or missing revisions retain signed shell offers, including stable-return and old installed shells', async () => {
  for (const platform of Object.values(f.PLATFORMS)) {
    for (const installed of [undefined, '0123456789abcdef']) {
      for (const published of [undefined, 'fedcba9876543210']) {
        const data = manifest('1.2.0', Buffer.from('test'), TAURI_SIGNATURE, platform);
        if (published !== undefined) data.shellRevision = published;
        const feed = newFeed(fakeFetch({}), { platform, shellRevision: installed });
        const offer = feed.restore({ action: 'stable-return', manifest: data }, '1.4.0-canary.2');
        assert.equal(offer.version, '1.2.0');
        assert.equal(offer.integrity.url.endsWith(platform.asset), true);
        assert.throws(() => offer.verify(Buffer.from('test')), /signature/, 'legacy version-bound signature still checked');
      }
    }
  }
  const feed = newFeed(fakeFetch({}), { shellRevision: '0123456789abcdef' });
  assert.throws(() => feed.restore({ action: 'stable', manifest: {
    ...manifest('2.0.0', Buffer.from('test'), TAURI_SIGNATURE), shellRevision: 'invalid',
  } }, '1.2.0'), /revision is invalid/);
});

// Timers on a hand-advanced clock, so a transfer can span many minutes.
function virtualTimers() {
  let now = 0, next = 1;
  const pending = new Map();
  return {
    now: () => now,
    setTimeout(fn, ms) { const id = next++; pending.set(id, { fn, at: now + ms }); return id; },
    clearTimeout(id) { pending.delete(id); },
    advance(ms) {
      now += ms;
      for (const [id, timer] of [...pending].sort((a, b) => a[1].at - b[1].at)) {
        if (timer.at <= now && pending.delete(id)) timer.fn();
      }
    },
  };
}

// A response body fed by hand. `pulled()` resolves once the feed is waiting for
// the next chunk, by which time it has re-armed its read timeout.
function handBody() {
  let give = null, waiting = null;
  const body = {
    [Symbol.asyncIterator]: () => ({
      next: () => new Promise((resolve) => { give = resolve; waiting?.(); waiting = null; }),
      return: async () => ({ done: true }),
    }),
  };
  const settle = (result) => { const resolve = give; give = null; resolve(result); };
  return {
    body,
    pulled: () => give ? Promise.resolve() : new Promise((resolve) => { waiting = resolve; }),
    push: () => settle({ done: false, value: Buffer.from('x') }),
    end: () => settle({ done: true }),
  };
}

// One transfer through a hand-fed body: `progressUntil(at)` delivers a chunk
// every 14 s, inside the 15 s read timeout, then stops the clock at `at`.
function transfer(platform, start) {
  const timers = virtualTimers();
  const hand = handBody();
  let signal;
  const feed = newFeed(async (url, options) => {
    signal = options.signal;
    return { status: 200, headers: { get: () => null }, body: hand.body };
  }, { platform, timers });
  const result = start(feed);
  result.catch(() => {});
  return {
    ...hand, timers, result,
    aborted: () => signal.aborted,
    async progressUntil(at) {
      await hand.pulled();
      while (at - timers.now() >= 14_000) {
        timers.advance(14_000);
        assert.equal(signal.aborted, false, `aborted at ${timers.now()} ms`);
        hand.push();
        await hand.pulled();
      }
      timers.advance(at - timers.now());
    },
  };
}

const PORTABLE = f.platformFor('portable', 'win32', 'x64');
const payload = (feed) => feed.download({ version: '1.2.3', size: () => 1024 });

test('a progressing portable download passes 300 s and completes', async () => {
  const run = transfer(PORTABLE, payload);
  await run.progressUntil(1_799_999);
  assert.equal(run.aborted(), false);
  run.end();
  assert.equal((await run.result).length, Math.floor(1_799_999 / 14_000));
});

test('a progressing portable download ends at 1800 s', async () => {
  const run = transfer(PORTABLE, payload);
  await run.progressUntil(1_799_999);
  assert.equal(run.aborted(), false);
  run.timers.advance(1);
  assert.equal(run.aborted(), true);
  await assert.rejects(run.result, /download was interrupted/);
});

test('a stalled portable download ends 15 s after its last chunk', async () => {
  const run = transfer(PORTABLE, payload);
  await run.progressUntil(420_000);
  run.push();
  await run.pulled();
  run.timers.advance(14_999);
  assert.equal(run.aborted(), false);
  run.timers.advance(1);
  assert.equal(run.aborted(), true);
  await assert.rejects(run.result, /download was interrupted/);
});

test('every other shell format keeps the 300 s download ceiling', async () => {
  const others = Object.values(f.PLATFORMS).filter(p => p !== f.PLATFORMS.portable);
  assert.equal(others.length, 4);
  for (const platform of others) {
    const run = transfer(platform, payload);
    await run.progressUntil(299_999);
    assert.equal(run.aborted(), false, platform.target);
    run.timers.advance(1);
    assert.equal(run.aborted(), true, platform.target);
    await assert.rejects(run.result, /download was interrupted/);
  }
});

test('portable metadata keeps the 15 s total limit while progressing', async () => {
  const run = transfer(PORTABLE, feed => feed.json(API));
  await run.progressUntil(14_999);
  run.push();
  await run.pulled();
  assert.equal(run.aborted(), false);
  run.timers.advance(1);
  assert.equal(run.aborted(), true);
  await assert.rejects(run.result, /download was interrupted/);
});
