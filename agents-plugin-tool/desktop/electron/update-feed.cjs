'use strict';
// updates/feed.rs parity: GitHub release selection, the signed update
// manifest, bounded downloads, and the payload's checksum + version-bound
// minisign verification (desktop/scripts/release-signature.cjs).
const { createHash } = require('node:crypto');
const { publicKey, verifySignature } = require('../scripts/release-signature.cjs');
// Electron's BoringSSL has no BLAKE2b digest; see blake2b.cjs.
const { blake2b512 } = require('./blake2b.cjs');

const REPO = 'kang-sw/werkschaft';
const GITHUB = 'https://github.com';
const GITHUB_API = 'https://api.github.com';
const EVALUATION = 'http://127.0.0.1:43137';
const MANIFEST = 'werkschaft-tauri-update.json';
const MAX_JSON = 4 << 20;
const MAX_PAYLOAD = 256 * 1024 * 1024;
const PAGES = 30;
const PAGE_SIZE = 10;
const JSON_TIMEOUT_MS = 15_000;
const DOWNLOAD_TIMEOUT_MS = 300_000;
// The portable ZIP gets a longer ceiling so a slow but progressing transfer can
// finish; the read timeout below still ends a stalled one.
const PORTABLE_DOWNLOAD_TIMEOUT_MS = 1_800_000;
// reqwest's read_timeout: the longest wait for the response or the next chunk.
const READ_TIMEOUT_MS = 15_000;
const MAX_REDIRECTS = 5;
const USER_AGENT = 'werkschaft-desktop';

const validShellRevision = value => typeof value === 'string' && /^[0-9a-f]{16}$/.test(value);

const ACTIONS = Object.freeze({ STABLE: 'stable', CANARY: 'canary', STABLE_RETURN: 'stable-return' });

// Platform::installed: the bundle the running shell was installed from.
const PLATFORMS = Object.freeze({
  app: Object.freeze({ bundle: 'app', target: 'darwin-aarch64', asset: 'Werkschaft-darwin-arm64.app.tar.gz' }),
  nsis: Object.freeze({ bundle: 'nsis', target: 'windows-x86_64-nsis', asset: 'Werkschaft-win32-x64-setup.exe' }),
  msi: Object.freeze({ bundle: 'msi', target: 'windows-x86_64-msi', asset: 'Werkschaft-win32-x64.msi' }),
  portable: Object.freeze({ bundle: 'portable', target: 'windows-x86_64-portable', asset: 'Werkschaft-win32-x64-portable.zip' }),
  appimage: Object.freeze({ bundle: 'appimage', target: 'linux-x86_64-appimage', asset: 'Werkschaft-linux-x64.AppImage' }),
});

function platformFor(bundle, platform, arch) {
  if (bundle === 'app' && platform === 'darwin' && arch === 'arm64') return PLATFORMS.app;
  if (['nsis', 'msi', 'portable'].includes(bundle) && platform === 'win32' && arch === 'x64') return PLATFORMS[bundle];
  if (bundle === 'appimage' && platform === 'linux' && arch === 'x64') return PLATFORMS.appimage;
  return null;
}

// --- semver (the subset of the semver crate feed.rs relies on) ---
const NUM = '(0|[1-9]\\d*)';
const IDENT = '[0-9A-Za-z-]+';
const SEMVER = new RegExp(`^${NUM}\\.${NUM}\\.${NUM}(?:-(${IDENT}(?:\\.${IDENT})*))?(?:\\+(${IDENT}(?:\\.${IDENT})*))?$`);
const U64_MAX = (1n << 64n) - 1n;

function parseSemver(text) {
  const m = typeof text === 'string' ? SEMVER.exec(text) : null;
  if (!m) return null;
  const core = m.slice(1, 4).map(BigInt);
  if (core.some(n => n > U64_MAX)) return null;
  const pre = m[4] ? m[4].split('.') : [];
  // semver rejects leading zeros in numeric pre-release identifiers.
  if (pre.some(id => /^\d+$/.test(id) && (id.length > 1 && id[0] === '0'))) return null;
  return { core, pre, build: m[5] ? m[5].split('.') : [], text };
}

function compareIdents(a, b) {
  for (let i = 0; i < Math.min(a.length, b.length); i++) {
    const x = a[i], y = b[i];
    const xn = /^\d+$/.test(x), yn = /^\d+$/.test(y);
    if (xn && yn) {
      const d = BigInt(x) - BigInt(y);
      if (d !== 0n) return d < 0n ? -1 : 1;
    } else if (xn !== yn) {
      return xn ? -1 : 1;
    } else if (x !== y) {
      return x < y ? -1 : 1;
    }
  }
  return Math.sign(a.length - b.length);
}

function compareSemver(a, b) {
  for (let i = 0; i < 3; i++) if (a.core[i] !== b.core[i]) return a.core[i] < b.core[i] ? -1 : 1;
  // A pre-release sorts before its release; the semver crate also orders build.
  if (a.pre.length !== b.pre.length && (!a.pre.length || !b.pre.length)) return a.pre.length ? -1 : 1;
  const pre = compareIdents(a.pre, b.pre);
  if (pre) return pre;
  if (a.build.length !== b.build.length && (!a.build.length || !b.build.length)) return a.build.length ? 1 : -1;
  return compareIdents(a.build, b.build);
}

function isCanary(v) {
  return !!v && v.pre.length === 2 && v.pre[0] === 'canary' && /^\d+$/.test(v.pre[1]) && BigInt(v.pre[1]) <= U64_MAX;
}

// feed.rs `version`: stable or canary.N, never build metadata.
function releaseVersion(text) {
  const v = parseSemver(text);
  return v && !v.build.length && (!v.pre.length || isCanary(v)) ? v : null;
}

function format(v) {
  return `${v.core.join('.')}${v.pre.length ? `-${v.pre.join('.')}` : ''}${v.build.length ? `+${v.build.join('.')}` : ''}`;
}

function actionLabel(action) {
  return action === ACTIONS.STABLE ? null : action;
}

function matches(action, version, current) {
  switch (action) {
    case ACTIONS.STABLE: return !version.pre.length && compareSemver(version, current) > 0;
    case ACTIONS.CANARY: return isCanary(version) && compareSemver(version, current) > 0;
    case ACTIONS.STABLE_RETURN: return !version.pre.length && isCanary(current);
    default: return false;
  }
}

function assetUrl(root, tag, asset) {
  return `${root}/${REPO}/releases/download/${tag}/${asset}`;
}

function releasePage(version) {
  return `${GITHUB}/${REPO}/releases/tag/v${version}`;
}

// --- GitHub release metadata (serde shapes; unknown fields ignored) ---
const INVALID = 'The update metadata is invalid.';

function parseRelease(value) {
  if (!value || typeof value !== 'object' || Array.isArray(value) || typeof value.tag_name !== 'string' ||
      typeof value.prerelease !== 'boolean' || typeof value.draft !== 'boolean') throw new Error(INVALID);
  const assets = value.assets === undefined ? [] : value.assets;
  if (!Array.isArray(assets) || assets.some(a => !a || typeof a.name !== 'string' ||
      typeof a.browser_download_url !== 'string')) throw new Error(INVALID);
  return { tag: value.tag_name, prerelease: value.prerelease, draft: value.draft, assets };
}

function hasAsset(release, name) {
  const expected = assetUrl(GITHUB, release.tag, name);
  return release.assets.some(a => a.name === name && a.browser_download_url === expected);
}

function eligible(release, platform, prerelease) {
  if (!release.tag.startsWith('v')) return null;
  const value = releaseVersion(release.tag.slice(1));
  return value && !release.draft && release.prerelease === prerelease && isCanary(value) === prerelease &&
    hasAsset(release, MANIFEST) && hasAsset(release, platform.asset) && hasAsset(release, `${platform.asset}.sig`)
    ? value : null;
}

function bestCanary(releases, platform) {
  let best = null;
  for (const release of releases) {
    const value = eligible(release, platform, true);
    if (value && (!best || compareSemver(value, best) > 0)) best = value;
  }
  return best;
}

function manifestEntry(manifest, target, platform) {
  const data = manifest && typeof manifest === 'object' && manifest.platforms && typeof manifest.platforms === 'object'
    ? manifest.platforms[platform.target] : undefined;
  const ok = data && typeof data === 'object' && typeof data.url === 'string' && typeof data.signature === 'string' &&
    typeof data.sha256 === 'string' && Number.isSafeInteger(data.size) && data.size >= 0 &&
    data.url === assetUrl(GITHUB, `v${format(target)}`, platform.asset) &&
    data.size >= 1 && data.size <= MAX_PAYLOAD && /^[0-9a-f]{64}$/.test(data.sha256) &&
    Buffer.byteLength(data.signature) >= 1 && Buffer.byteLength(data.signature) <= 4096 && data.signature.trim() !== '';
  if (!ok) throw new Error('The release is missing valid update integrity data.');
  return { url: data.url, signature: data.signature, sha256: data.sha256, size: data.size };
}

class Offer {
  constructor({ action, version, metadata, integrity, key }) {
    this.action = action;
    this.version = version;
    this.metadata = metadata;
    this.integrity = integrity;
    this.key = key;
  }

  size() { return this.integrity.size; }

  // Throws the feed.rs message on a checksum or signature mismatch.
  verify(bytes) {
    if (bytes.length !== this.integrity.size ||
        createHash('sha256').update(bytes).digest('hex') !== this.integrity.sha256) {
      throw new Error('The update file did not match its release checksum.');
    }
    try {
      if (!this.key) throw new Error('no key');
      verifySignature(this.key, this.integrity.signature, blake2b512(bytes), this.version);
    } catch {
      throw new Error('The update signature could not be verified.');
    }
  }
}

function timeoutError() {
  const error = new Error('timeout');
  error.code = 'ETIMEDOUT';
  return error;
}

// Safe overflow context for the local log: host and pathname only (URL
// parsing drops credentials, query, and fragment), plus the byte limit and
// observed size. Never attach headers, the raw URL, or the response body.
// Header overflow reports the advertised length; stream overflow reports
// cumulative bytes including the offending chunk (see Feed.read).
function updateDiagnostic(url, limitBytes, observedBytes) {
  let host = '';
  let pathname = '';
  try {
    const parsed = new URL(url);
    host = parsed.host;
    pathname = parsed.pathname;
  } catch {}
  return Object.freeze({ host, pathname, limitBytes, observedBytes });
}

function sizeError(url, limitBytes, observedBytes) {
  const error = new Error('The update response exceeded its expected size.');
  error.updateDiagnostic = updateDiagnostic(url, limitBytes, observedBytes);
  return error;
}

class Feed {
  constructor({ platform, fetch, pubkey, shellRevision, evaluation = false, timers = { setTimeout, clearTimeout } }) {
    this.platform = platform;
    this.shellRevision = validShellRevision(shellRevision) ? shellRevision : null;
    this.fetch = fetch;
    this.timers = timers;
    this.evaluation = !!evaluation;
    this.api = this.evaluation ? EVALUATION : GITHUB_API;
    this.assets = this.evaluation ? EVALUATION : GITHUB;
    try { this.key = publicKey(String(pubkey || '').trim()); } catch { this.key = null; }
  }

  // reqwest client policy: production is https-only with at most 5 redirects;
  // the evaluation feed is loopback-only and follows none.
  async request(url, accept, signal) {
    let current = url;
    for (let hop = 0; ; hop++) {
      const parsed = new URL(current);
      if (!this.evaluation && parsed.protocol !== 'https:') throw new Error('insecure');
      const response = await this.fetch(current, {
        method: 'GET', redirect: 'manual', signal,
        headers: { 'User-Agent': USER_AGENT, Accept: accept },
      });
      if (response.status < 300 || response.status >= 400) return response;
      const location = response.headers?.get?.('location');
      try { await response.body?.cancel?.(); } catch {}
      if (this.evaluation || !location || hop >= MAX_REDIRECTS) throw new Error('redirect');
      current = new URL(location, current).href;
    }
  }

  async read(url, accept, max, timeoutMs) {
    const controller = new AbortController();
    const { setTimeout: set, clearTimeout: clear } = this.timers;
    let reason = null;
    const abort = (why) => { if (!reason) { reason = why; controller.abort(); } };
    const total = set(() => abort('timeout'), timeoutMs);
    let idle = set(() => abort('timeout'), READ_TIMEOUT_MS);
    const touch = () => { clear(idle); idle = set(() => abort('timeout'), READ_TIMEOUT_MS); };
    // An aborted fetch may never settle in a fake; race it with the abort.
    const aborted = new Promise((_, reject) => controller.signal.addEventListener('abort', () => reject(timeoutError())));
    aborted.catch(() => {});
    let reader = null;
    try {
      let response;
      try {
        response = await Promise.race([this.request(url, accept, controller.signal), aborted]);
      } catch (error) {
        // An abort can win the race before the timeoutError rejection does,
        // so check both the recorded abort reason and the error code.
        if (reason === 'timeout' || error?.code === 'ETIMEDOUT') {
          throw new Error('Timed out contacting the update feed.');
        }
        throw new Error('Could not reach the update feed.');
      }
      if (response.status === 404) {
        try { await response.body?.cancel?.(); } catch {}
        return null;
      }
      if (!(response.status >= 200 && response.status < 300)) {
        try { await response.body?.cancel?.(); } catch {}
        // Fixed classification only: never surface the response body or its
        // headers beyond the rate-limit signal itself.
        if (response.status === 429 ||
            (response.status === 403 && response.headers?.get?.('x-ratelimit-remaining') === '0')) {
          throw new Error(`GitHub API rate limit exceeded (HTTP ${response.status}). Retry later.`);
        }
        throw new Error(`The update server refused the request (HTTP ${response.status}).`);
      }
      const length = Number(response.headers?.get?.('content-length'));
      const diagnosticUrl = typeof response.url === 'string' && response.url ? response.url : url;
      if (Number.isFinite(length) && length > max) {
        abort('size');
        throw sizeError(diagnosticUrl, max, length);
      }
      touch();
      const chunks = [];
      let size = 0;
      reader = response.body ? chunkReader(response.body) : null;
      while (reader) {
        let next;
        try {
          next = await Promise.race([reader.next(), aborted]);
        } catch {
          throw new Error('The update download was interrupted.');
        }
        if (next.done) break;
        const value = next.value;
        const chunk = Buffer.isBuffer(value) ? value : Buffer.from(value.buffer, value.byteOffset, value.byteLength);
        if (chunk.length > max - size) {
          abort('size');
          throw sizeError(diagnosticUrl, max, size + chunk.length);
        }
        size += chunk.length;
        chunks.push(chunk);
        touch();
      }
      reader = null;
      return Buffer.concat(chunks, size);
    } finally {
      clear(total);
      clear(idle);
      if (reader) { try { await reader.cancel(); } catch {} }
      abort('done');
    }
  }

  async json(url) {
    const bytes = await this.read(url, 'application/json', MAX_JSON, JSON_TIMEOUT_MS);
    if (bytes == null) return null;
    try { return JSON.parse(bytes.toString('utf8')); } catch { throw new Error(INVALID); }
  }

  // -> { offer: Offer|null, limited: boolean }; throws feed.rs messages.
  async check(action, currentText) {
    const current = parseSemver(currentText);
    if (!current) throw new Error('The installed version is invalid.');
    const root = `${this.api}/repos/${REPO}/releases`;
    let selected = null;
    if (action === ACTIONS.CANARY) {
      let limited = true;
      for (let page = 1; page <= PAGES; page++) {
        const list = await this.json(`${root}?per_page=${PAGE_SIZE}&page=${page}`);
        if (list == null) throw new Error('The release list is missing.');
        if (!Array.isArray(list)) throw new Error(INVALID);
        const releases = list.map(parseRelease);
        selected = bestCanary(releases, this.platform);
        if (selected || releases.length < PAGE_SIZE) { limited = false; break; }
      }
      if (!selected) return { offer: null, limited };
    } else {
      const raw = await this.json(`${root}/latest`);
      const release = raw == null ? null : parseRelease(raw);
      if (release && hasAsset(release, MANIFEST) && !release.prerelease && !release.draft &&
          !eligible(release, this.platform, false)) {
        throw new Error('The stable release is missing valid update assets.');
      }
      selected = release ? eligible(release, this.platform, false) : null;
    }
    if (!selected || !matches(action, selected, current)) return { offer: null, limited: false };
    const target = format(selected);
    const manifest = await this.json(assetUrl(this.assets, `v${target}`, MANIFEST));
    if (manifest == null) throw new Error('The update manifest is missing.');
    if (!manifest || typeof manifest !== 'object' || manifest.version !== target) {
      throw new Error('The release and update versions differ.');
    }
    if (this.sameShell(manifest)) {
      return { offer: null, runtime: { action, version: target }, limited: false };
    }
    return { offer: this.restore({ action, manifest }, currentText), limited: false };
  }

  sameShell(manifest) {
    if (manifest.shellRevision !== undefined && !validShellRevision(manifest.shellRevision)) {
      throw new Error('The shell revision is invalid.');
    }
    return !!this.shellRevision && this.shellRevision === manifest.shellRevision;
  }

  // A validated offer from staged metadata, or null when it no longer applies.
  restore(metadata, currentText) {
    const current = parseSemver(currentText);
    const manifest = metadata && metadata.manifest;
    const target = manifest && typeof manifest === 'object' ? releaseVersion(manifest.version) : null;
    if (!target || !current) throw new Error('The update version is invalid.');
    if (!Object.values(ACTIONS).includes(metadata.action)) throw new Error('The signed update metadata is invalid.');
    if (!matches(metadata.action, target, current)) return null;
    if (this.sameShell(manifest)) return null;
    const integrity = manifestEntry(manifest, target, this.platform);
    return new Offer({ action: metadata.action, version: format(target),
      metadata: { action: metadata.action, manifest }, integrity, key: this.key });
  }

  async download(offer) {
    const bytes = await this.read(assetUrl(this.assets, `v${offer.version}`, this.platform.asset),
      'application/octet-stream', offer.size(),
      this.platform.target === PLATFORMS.portable.target ? PORTABLE_DOWNLOAD_TIMEOUT_MS : DOWNLOAD_TIMEOUT_MS);
    if (bytes == null) throw new Error('The update file is missing.');
    return bytes;
  }
}

// A web ReadableStream (fetch) or any async iterable (test fakes).
function chunkReader(body) {
  if (typeof body.getReader === 'function') {
    const reader = body.getReader();
    return { next: () => reader.read(), cancel: () => reader.cancel() };
  }
  const iterator = body[Symbol.asyncIterator]();
  return { next: () => iterator.next(), cancel: async () => { await iterator.return?.(); } };
}

module.exports = {
  REPO, GITHUB, GITHUB_API, EVALUATION, MANIFEST, MAX_JSON, MAX_PAYLOAD, PAGES, PAGE_SIZE,
  JSON_TIMEOUT_MS, DOWNLOAD_TIMEOUT_MS, PORTABLE_DOWNLOAD_TIMEOUT_MS, READ_TIMEOUT_MS, MAX_REDIRECTS, ACTIONS, PLATFORMS,
  platformFor, parseSemver, compareSemver, releaseVersion, isCanary, format, actionLabel, matches,
  assetUrl, releasePage, parseRelease, eligible, bestCanary, manifestEntry, Offer, Feed,
};
