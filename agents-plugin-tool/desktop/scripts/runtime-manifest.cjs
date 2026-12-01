'use strict';
// Builds and signs the runtime feed `ws-mcp runtime fetch` reads
// (internal/wsruntimeupdate): `ws-mcp-runtime.json` plus its minisign
// `ws-mcp-runtime.json.sig`, whose trusted comment binds `version:<version>`.
//
//   node scripts/runtime-manifest.cjs pack --package <dir> --platform <key> --output <file.tar.gz|file.zip>
//   node scripts/runtime-manifest.cjs generate --version <v> --channel stable|canary \
//     --mcp-protocol <p> --min-shell-api <n> --url-base <https://.../> --output <dir> \
//     --archive <platform>=<file> [--archive ...] [--published-at <RFC3339>] [--timestamp <unix>]
//   node scripts/runtime-manifest.cjs verify --dir <dir> --version <v> --channel <c> [--archive ...]
//
// Signing key: WERKSCHAFT_RUNTIME_SIGNING_KEY (+ _PASSWORD), else the updater's
// TAURI_SIGNING_PRIVATE_KEY (+ TAURI_SIGNING_PRIVATE_KEY_PASSWORD). The value is
// the base64 Tauri/minisign secret key, its text, or an absolute path to a file
// holding either (decoded by scripts/minisign.cjs, the shared signer). When the
// matching public key is set (WERKSCHAFT_RUNTIME_PUBLIC_KEY for the runtime key,
// WERKSCHAFT_UPDATER_PUBLIC_KEY for the Tauri key) the secret key must match it.
// `verify` uses --pubkey, else WERKSCHAFT_RUNTIME_PUBLIC_KEY, else
// WERKSCHAFT_UPDATER_PUBLIC_KEY.
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { parseArgs } = require('node:util');
const minisign = require('./minisign.cjs');
const { publicKey, verifySignature } = require('./release-signature.cjs');
const { MAX_ARCHIVE, formatOf, inspectArchive, packArchive } = require('./runtime-archive.cjs');

const MANIFEST = 'ws-mcp-runtime.json';
const CHANNELS = ['stable', 'canary'];
const MAX_MANIFEST = 1 << 20; // Go maxManifestBytes
// Go releaseVersionRE: semver core, optional prerelease, no build metadata.
const ID = '(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)';
const VERSION_RE = new RegExp(`^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(-${ID}(\\.${ID})*)?$`);

function checkVersion(version, channel) {
  if (typeof version !== 'string' || version.length > 64 || !VERSION_RE.test(version) ||
      version.split('-', 1)[0].split('.').some(part => Number(part) >= 2 ** 53)) {
    throw new Error(`Invalid runtime version ${JSON.stringify(version)} (want X.Y.Z[-prerelease])`);
  }
  if (!CHANNELS.includes(channel)) throw new Error(`Unknown runtime channel ${JSON.stringify(channel)} (want stable or canary)`);
  if (channel === 'stable' && version.includes('-')) throw new Error('A stable runtime version has no prerelease suffix');
}

function parseArchives(values = []) {
  const seen = new Set();
  return values.map(value => {
    const at = value.indexOf('=');
    const platform = value.slice(0, at), file = value.slice(at + 1);
    if (at < 1 || !file || !/^[a-z0-9]+-[a-z0-9]+$/.test(platform)) {
      throw new Error(`Use --archive <goos>-<goarch>=<file>, got ${JSON.stringify(value)}`);
    }
    if (seen.has(platform)) throw new Error(`Duplicate archive for ${platform}`);
    seen.add(platform);
    return { platform, file: path.resolve(file), format: formatOf(file) };
  });
}

function checkURL(raw) {
  let url;
  try { url = new URL(raw); } catch { throw new Error(`Invalid URL ${raw}`); }
  const host = url.hostname.replace(/^\[|\]$/g, '').toLowerCase();
  const loopback = host === 'localhost' || host === '::1' || /^127\.\d+\.\d+\.\d+$/.test(host);
  if (url.protocol !== 'https:' && !(url.protocol === 'http:' && loopback)) {
    throw new Error(`Runtime URLs must use https (plain http only for loopback): ${raw}`);
  }
  return url;
}

async function measure(file) {
  const sha = crypto.createHash('sha256');
  let size = 0;
  for await (const chunk of fs.createReadStream(file)) { size += chunk.length; sha.update(chunk); }
  if (!size || size > MAX_ARCHIVE) throw new Error(`Runtime archive must be 1..${MAX_ARCHIVE} bytes: ${file}`);
  return { sha256: sha.digest('hex'), size };
}

function signingKey(env) {
  const own = (env.WERKSCHAFT_RUNTIME_SIGNING_KEY || '').trim();
  const [name, value, password, pubName] = own
    ? ['WERKSCHAFT_RUNTIME_SIGNING_KEY', own, env.WERKSCHAFT_RUNTIME_SIGNING_KEY_PASSWORD, 'WERKSCHAFT_RUNTIME_PUBLIC_KEY']
    : ['TAURI_SIGNING_PRIVATE_KEY', env.TAURI_SIGNING_PRIVATE_KEY, env.TAURI_SIGNING_PRIVATE_KEY_PASSWORD, 'WERKSCHAFT_UPDATER_PUBLIC_KEY'];
  if (!String(value ?? '').trim()) throw new Error('Set WERKSCHAFT_RUNTIME_SIGNING_KEY or TAURI_SIGNING_PRIVATE_KEY');
  let key;
  try { key = minisign.secretKey(value, password ?? ''); } catch (error) { throw new Error(`${name}: ${error.message}`); }
  const expected = String(env[pubName] ?? '').trim();
  if (expected) {
    try { minisign.assertKeyPair(key, publicKey(expected)); } catch { throw new Error(`${name} does not match ${pubName}`); }
  }
  return { key, pub: minisign.encodePublicKey(key) };
}

function blake(bytes) { return crypto.createHash('blake2b512').update(bytes).digest(); }

async function generate({ version, channel, mcpProtocol, minShellAPI, urlBase, output, archives, publishedAt, timestamp, inspect = true, env = process.env }) {
  checkVersion(version, channel);
  if (typeof mcpProtocol !== 'string' || !mcpProtocol.trim() || mcpProtocol !== mcpProtocol.trim()) throw new Error('--mcp-protocol is required');
  if (!Number.isSafeInteger(minShellAPI) || minShellAPI < 0) throw new Error('--min-shell-api must be a non-negative integer');
  if (!archives.length) throw new Error('At least one --archive is required');
  const base = checkURL(urlBase.endsWith('/') ? urlBase : `${urlBase}/`);
  const published = publishedAt ?? new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
  if (published && Number.isNaN(Date.parse(published))) throw new Error(`Invalid --published-at ${published}`);
  const stamp = timestamp ?? Math.floor(Date.now() / 1000);
  if (!Number.isSafeInteger(stamp) || stamp < 0) throw new Error('--timestamp must be a unix time');
  const { key, pub } = signingKey(env);

  const platforms = {};
  const sorted = [...archives].sort((a, b) => a.platform < b.platform ? -1 : a.platform > b.platform ? 1 : 0);
  for (const { platform, file, format } of sorted) {
    if (Object.hasOwn(platforms, platform)) throw new Error(`Duplicate archive for ${platform}`);
    if (inspect) await inspectArchive(file, { platform, format, version, mcpProtocol });
    const { sha256, size } = await measure(file);
    const url = new URL(encodeURIComponent(path.basename(file)), base).href;
    checkURL(url);
    platforms[platform] = { url, sha256, size, format };
  }
  const manifest = { schema_version: 1, channel, version, mcp_protocol: mcpProtocol, min_shell_api: minShellAPI,
    ...(published ? { published_at: published } : {}), platforms };
  const bytes = Buffer.from(JSON.stringify(manifest, null, 2) + '\n', 'utf8');
  if (bytes.length > MAX_MANIFEST) throw new Error('Runtime manifest exceeds 1 MiB');
  // Trusted comment: timestamp:<stamp>\tfile:ws-mcp-runtime.json\tversion:<version>.
  const sig = Buffer.from(minisign.signatureText(key, blake(bytes), { version, fileName: MANIFEST, timestamp: stamp }))
    .toString('base64');
  verifySignature(publicKey(pub), sig, blake(bytes), version); // never publish what the verifier refuses

  fs.mkdirSync(output, { recursive: true });
  const manifestPath = path.join(output, MANIFEST), sigPath = `${manifestPath}.sig`;
  fs.writeFileSync(manifestPath, bytes, { flag: 'wx' });
  fs.writeFileSync(sigPath, sig, { flag: 'wx' });
  return { manifestPath, sigPath, publicKey: pub, manifest };
}

// Re-checks a published feed directory the way the Go fetcher reads it.
async function verify({ dir, version, channel, pubkey, archives = [], inspect = true }) {
  checkVersion(version, channel);
  const bytes = fs.readFileSync(path.join(dir, MANIFEST));
  const sig = fs.readFileSync(path.join(dir, `${MANIFEST}.sig`), 'utf8').trim();
  if (bytes.length > MAX_MANIFEST || sig.length > 16 << 10) throw new Error('Runtime manifest or signature is too large');
  verifySignature(publicKey(String(pubkey ?? '').trim()), sig, blake(bytes), version);
  const manifest = JSON.parse(bytes.toString('utf8'));
  if (manifest.schema_version !== 1 || manifest.version !== version || manifest.channel !== channel ||
      !Number.isSafeInteger(manifest.min_shell_api) || manifest.min_shell_api < 0 || typeof manifest.mcp_protocol !== 'string') {
    throw new Error('Runtime manifest fields do not match');
  }
  for (const [platform, entry] of Object.entries(manifest.platforms || {})) {
    checkURL(entry.url);
    if (!/^[a-f0-9]{64}$/.test(entry.sha256) || !['tar.gz', 'zip'].includes(entry.format) ||
        !(entry.size === undefined || (Number.isSafeInteger(entry.size) && entry.size >= 0 && entry.size <= MAX_ARCHIVE))) {
      throw new Error(`Invalid runtime manifest entry ${platform}`);
    }
  }
  for (const { platform, file, format } of archives) {
    const entry = manifest.platforms?.[platform];
    const { sha256, size } = await measure(file);
    if (!entry || entry.sha256 !== sha256 || entry.size !== size || entry.format !== format) {
      throw new Error(`Archive ${path.basename(file)} does not match the manifest entry for ${platform}`);
    }
    if (inspect) await inspectArchive(file, { platform, format, version, mcpProtocol: manifest.mcp_protocol });
  }
  return manifest;
}

async function main(argv = process.argv.slice(2), env = process.env) {
  const [command, ...rest] = argv;
  const { values } = parseArgs({ args: rest, options: {
    version: { type: 'string' }, channel: { type: 'string' }, 'mcp-protocol': { type: 'string' },
    'min-shell-api': { type: 'string' }, 'url-base': { type: 'string' }, output: { type: 'string' },
    archive: { type: 'string', multiple: true }, 'published-at': { type: 'string' }, timestamp: { type: 'string' },
    'skip-inspect': { type: 'boolean' }, dir: { type: 'string' }, pubkey: { type: 'string' },
    package: { type: 'string' }, platform: { type: 'string' },
  } });
  const archives = parseArchives(values.archive);
  if (command === 'pack') {
    if (!values.package || !values.platform || !values.output) throw new Error('Use pack --package <dir> --platform <key> --output <file>');
    const result = packArchive(path.resolve(values.package), path.resolve(values.output), { platform: values.platform });
    console.log(`Wrote ${values.output} (${result.entries} entries, ${result.size} bytes)`);
  } else if (command === 'generate') {
    for (const name of ['version', 'channel', 'mcp-protocol', 'min-shell-api', 'url-base', 'output']) {
      if (values[name] == null) throw new Error(`--${name} is required`);
    }
    const result = await generate({ version: values.version, channel: values.channel, mcpProtocol: values['mcp-protocol'],
      minShellAPI: /^\d+$/.test(values['min-shell-api']) ? Number(values['min-shell-api']) : NaN,
      urlBase: values['url-base'], output: path.resolve(values.output), archives, publishedAt: values['published-at'],
      timestamp: values.timestamp == null ? undefined : (/^\d+$/.test(values.timestamp) ? Number(values.timestamp) : NaN),
      inspect: !values['skip-inspect'], env });
    console.log(`Wrote ${result.manifestPath} and ${path.basename(result.sigPath)} for ${values.version} (${Object.keys(result.manifest.platforms).join(', ')})`);
    console.log(`Public key: ${result.publicKey}`);
  } else if (command === 'verify') {
    if (!values.dir || !values.version || !values.channel) throw new Error('Use verify --dir <dir> --version <v> --channel <c>');
    const pubkey = values.pubkey || env.WERKSCHAFT_RUNTIME_PUBLIC_KEY || env.WERKSCHAFT_UPDATER_PUBLIC_KEY;
    await verify({ dir: path.resolve(values.dir), version: values.version, channel: values.channel, pubkey, archives,
      inspect: !values['skip-inspect'] });
    console.log(`Verified ${MANIFEST} for ${values.version}`);
  } else {
    throw new Error('Usage: runtime-manifest.cjs pack|generate|verify (see the header of scripts/runtime-manifest.cjs)');
  }
}

if (require.main === module) {
  main().catch(error => { console.error(error.message); process.exitCode = 1; });
}
module.exports = { MANIFEST, checkVersion, parseArchives, generate, verify, main };
