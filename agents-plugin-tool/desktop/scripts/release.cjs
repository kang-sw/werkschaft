'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { createHash } = require('node:crypto');
const { parseArgs } = require('node:util');
const { publicKey, verifySignature } = require('./release-signature.cjs');
const { shellRevision, validShellRevision } = require('./shell-revision.cjs');

const FEED = 'werkschaft-tauri-update.json';
const CHECKSUMS = 'Werkschaft-SHA256SUMS';
const MAX_PAYLOAD = 256 * 1024 * 1024; // Matches the native updater download limit.
const PLATFORMS = {
  darwin: { arch: 'arm64', assets: { 'darwin-aarch64': 'Werkschaft-darwin-arm64.app.tar.gz' },
    downloads: ['Werkschaft-darwin-arm64.dmg'] },
  win32: { arch: 'x64', assets: { 'windows-x86_64-nsis': 'Werkschaft-win32-x64-setup.exe',
    'windows-x86_64-msi': 'Werkschaft-win32-x64.msi', 'windows-x86_64-portable': 'Werkschaft-win32-x64-portable.zip' } },
  linux: { arch: 'x64', assets: { 'linux-x86_64-appimage': 'Werkschaft-linux-x64.AppImage' } },
};

function payloadNames(platform) {
  return [...Object.values(PLATFORMS[platform].assets), ...(PLATFORMS[platform].downloads || [])];
}

function parseVersion(value) {
  const match = /^v?(\d+)\.(\d+)\.(\d+)(?:-canary\.(\d+))?$/.exec(String(value ?? '').trim());
  if (!match) return null;
  const numbers = match.slice(1).map(part => part == null ? null : Number(part));
  if (numbers.some(part => part != null && !Number.isSafeInteger(part))) return null;
  const core = numbers.slice(0, 3), canary = numbers[3];
  return { core, channel: canary == null ? 'stable' : 'canary', canary,
    version: `${core.join('.')}${canary == null ? '' : `-canary.${canary}`}` };
}

function releaseVersion(version) {
  const parsed = parseVersion(version);
  if (typeof version !== 'string' || parsed?.version !== version) {
    throw new Error('Tauri releases require an exact version X.Y.Z or X.Y.Z-canary.N');
  }
  return parsed;
}

async function measure(file) {
  if (!fs.lstatSync(file).isFile()) throw new Error(`Expected a regular release asset: ${file}`);
  const sha = createHash('sha256');
  const blake = createHash('blake2b512');
  let size = 0;
  for await (const chunk of fs.createReadStream(file)) {
    size += chunk.length;
    if (size > MAX_PAYLOAD) throw new Error(`Updater payload exceeds the download limit: ${file}`);
    sha.update(chunk);
    blake.update(chunk);
  }
  if (size === 0) throw new Error(`Empty release asset: ${file}`);
  return { sha256: sha.digest('hex'), size, digest: blake.digest() };
}

function writeJSON(file, value) {
  fs.writeFileSync(file, JSON.stringify(value, null, 2) + '\n', { flag: 'wx' });
}

async function inspectAssets(dir, platform, version, key) {
  const assets = {};
  const entries = {};
  for (const name of payloadNames(platform)) {
    const { digest, ...data } = await measure(path.join(dir, name));
    const signature = fs.readFileSync(path.join(dir, `${name}.sig`), 'utf8');
    if (signature.length > 4096) throw new Error(`Updater signature exceeds the feed limit: ${name}`);
    verifySignature(key, signature, digest, version);
    assets[name] = data;
    const target = Object.keys(PLATFORMS[platform].assets).find(target => PLATFORMS[platform].assets[target] === name);
    if (target) entries[target] = { url: `https://github.com/kang-sw/werkschaft/releases/download/v${version}/${name}`,
      signature, ...data };
  }
  return { assets, entries };
}

function checkNames(dir, expected) {
  const entries = fs.readdirSync(dir, { withFileTypes: true });
  const nonFiles = entries.filter(entry => !entry.isFile()).map(entry => entry.name).sort();
  const actual = entries.filter(entry => entry.isFile()).map(entry => entry.name).sort();
  const want = [...expected].sort();
  if (nonFiles.length || JSON.stringify(actual) !== JSON.stringify(want)) {
    const wantSet = new Set(want);
    const actualSet = new Set(actual);
    const unexpected = actual.filter(name => !wantSet.has(name));
    const missing = want.filter(name => !actualSet.has(name));
    const details = [
      unexpected.length ? `unexpected: ${unexpected.join(', ')}` : '',
      missing.length ? `missing: ${missing.join(', ')}` : '',
      nonFiles.length ? `non-files: ${nonFiles.join(', ')}` : '',
    ].filter(Boolean).join('; ');
    throw new Error(`Unexpected release files in ${dir}${details ? ` (${details})` : ''}`);
  }
}

function assetFiles(platform) {
  return payloadNames(platform).flatMap(name => [name, `${name}.sig`]);
}

async function checksumText(dir) {
  const names = Object.keys(PLATFORMS).flatMap(assetFiles).concat(FEED).sort();
  const lines = [];
  for (const name of names) {
    const { sha256 } = await measure(path.join(dir, name));
    lines.push(`${sha256}  ${name}\n`);
  }
  return lines.join('');
}

async function writePlatformManifest(dir, platform, version, key, revision = shellRevision()) {
  releaseVersion(version);
  if (!validShellRevision(revision)) throw new Error('Invalid shellRevision');
  checkNames(dir, assetFiles(platform));
  const { assets } = await inspectAssets(dir, platform, version, key);
  writeJSON(path.join(dir, 'platform.json'), { version, shellRevision: revision, assets });
}

async function combine(input, output, version, key) {
  releaseVersion(version);
  fs.mkdirSync(output);
  try {
    for (const [platform, { arch }] of Object.entries(PLATFORMS)) {
      const source = path.join(input, `tauri-${platform}-${arch}`);
      const files = assetFiles(platform);
      checkNames(source, [...files, 'platform.json']);
      for (const file of files) fs.copyFileSync(path.join(source, file), path.join(output, file));
    }
    const { feed } = await describeRelease(output, version, key, input);
    writeJSON(path.join(output, FEED), feed);
    fs.writeFileSync(path.join(output, CHECKSUMS), await checksumText(output), { flag: 'wx' });
  } catch (error) {
    fs.rmSync(output, { recursive: true, force: true });
    throw error;
  }
}

async function describeRelease(dir, version, key, input, revision) {
  const feed = { version, shellRevision: revision, platforms: {} };
  for (const [platform, { arch }] of Object.entries(PLATFORMS)) {
    const { assets, entries } = await inspectAssets(dir, platform, version, key);
    if (input) {
      const manifest = path.join(input, `tauri-${platform}-${arch}`, 'platform.json');
      const recordedBytes = fs.readFileSync(manifest, 'utf8');
      const recorded = JSON.parse(recordedBytes);
      if (!validShellRevision(recorded.shellRevision)) throw new Error('Invalid platform shellRevision');
      if (feed.shellRevision === undefined) feed.shellRevision = recorded.shellRevision;
      if (recorded.shellRevision !== feed.shellRevision) throw new Error('Platform shell revisions differ');
      if (recordedBytes !== JSON.stringify({ version, shellRevision: feed.shellRevision, assets }, null, 2) + '\n') {
        throw new Error(`Version, asset names or digests differ from ${manifest}`);
      }
    }
    Object.assign(feed.platforms, entries);
  }
  return { feed };
}

async function verifyRelease(dir, version, key) {
  const files = [FEED, CHECKSUMS, ...Object.keys(PLATFORMS).flatMap(platform => assetFiles(platform))];
  releaseVersion(version);
  checkNames(dir, files);
  const publishedBytes = fs.readFileSync(path.join(dir, FEED), 'utf8');
  const published = JSON.parse(publishedBytes);
  if (!validShellRevision(published.shellRevision)) throw new Error('Invalid feed shellRevision');
  const { feed } = await describeRelease(dir, version, key, null, published.shellRevision);
  if (publishedBytes !== JSON.stringify(feed, null, 2) + '\n') {
    throw new Error('Combined release feed differs from the payload');
  }
  if (fs.readFileSync(path.join(dir, CHECKSUMS), 'utf8') !== await checksumText(dir)) throw new Error('Release checksums differ');
}

async function main() {
  const { values } = parseArgs({ options: {
    input: { type: 'string' }, output: { type: 'string' }, version: { type: 'string' }, verify: { type: 'boolean' },
  } });
  if (!values.input || !values.version || (!values.verify && !values.output)) {
    throw new Error('Use --input <directory> --version <version> and either --output <directory> or --verify');
  }
  const key = publicKey((process.env.WERKSCHAFT_UPDATER_PUBLIC_KEY || '').trim());
  if (values.verify) await verifyRelease(values.input, values.version, key);
  else await combine(values.input, values.output, values.version, key);
  console.log(`Verified Tauri release assets for ${values.version}`);
}

if (require.main === module) {
  main().catch(error => { console.error(error.message); process.exitCode = 1; });
}
module.exports = { PLATFORMS, CHECKSUMS, payloadNames, releaseVersion, writePlatformManifest, combine, verifyRelease };
