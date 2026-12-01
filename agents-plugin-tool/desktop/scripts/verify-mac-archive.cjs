'use strict';
// Verifies a Werkschaft-darwin-arm64.app.tar.gz without extracting it: one
// top-level Werkschaft.app/, the archived Info.plist naming the Werkschaft
// executable and identity, the executable present and executable, the
// bundle-type marker `app`, the packaged package.json's version and updater
// settings, the daemon resources, and an archive no larger than the updater's
// download limit (scripts/release.cjs MAX_PAYLOAD).
//
//   node scripts/verify-mac-archive.cjs <archive> [--version X.Y.Z[-canary.N]]
//     [--evaluation true|false] [--max-bytes N]
//   (WERKSCHAFT_UPDATER_PUBLIC_KEY, when set, must equal the app's updatePubkey.)
const fs = require('node:fs');
const zlib = require('node:zlib');
const { parseArgs } = require('node:util');
const { TarParser } = require('../electron/tar-reader.cjs');
const plist = require('./plist.cjs');

const MAX_ARCHIVE_BYTES = 256 * 1024 * 1024;
const TOP = 'Werkschaft.app';
const PLIST = `${TOP}/Contents/Info.plist`;
const EXECUTABLE = `${TOP}/Contents/MacOS/Werkschaft`;
const MARKER = `${TOP}/Contents/Resources/bundle-type`;
const MANIFEST = `${TOP}/Contents/Resources/app/package.json`;
const MAIN = `${TOP}/Contents/Resources/app/electron/main.cjs`;
const DAEMON = `${TOP}/Contents/Resources/daemon/`;
const CAPTURE = new Set([PLIST, MARKER, MANIFEST]);
const CAPTURE_LIMIT = 1 << 20;

function nonEmpty(value) {
  return typeof value === 'string' && value.trim() !== '';
}

// Reads the archive's entry table and the few small files it checks.
async function readArchive(archive) {
  const entries = new Map();
  const captured = new Map();
  const tops = new Set();
  const sink = {
    entry(entry) {
      const parts = entry.name.split('/').filter(part => part !== '' && part !== '.');
      if (!parts.length) return null;
      tops.add(parts[0]);
      const name = parts.join('/');
      entries.set(name, { type: entry.type, mode: entry.mode, size: entry.size });
      if (!CAPTURE.has(name) || !'07'.includes(entry.type)) return null;
      if (entry.size > CAPTURE_LIMIT) throw new Error(`${name} is too large`);
      const chunks = [];
      return { write: async (buf) => { chunks.push(Buffer.from(buf)); }, end: async () => { captured.set(name, Buffer.concat(chunks)); } };
    },
  };
  const parser = new TarParser(sink);
  const gunzip = fs.createReadStream(archive).pipe(zlib.createGunzip());
  for await (const chunk of gunzip) await parser.push(chunk);
  await parser.finish();
  return { entries, captured, tops };
}

// expect: { version?, pubkey?, evaluation?, requireDaemon? (default true), maxBytes? }
async function verifyMacArchive(archive, expect = {}) {
  const maxBytes = expect.maxBytes ?? MAX_ARCHIVE_BYTES;
  const size = fs.statSync(archive).size;
  if (size > maxBytes) throw new Error(`The macOS archive is ${size} bytes, above the ${maxBytes}-byte updater limit`);
  if (size === 0) throw new Error('The macOS archive is empty');
  const { entries, captured, tops } = await readArchive(archive);
  if (tops.size !== 1 || !tops.has(TOP)) {
    throw new Error(`The archive's only top-level entry must be ${TOP}/ (found: ${[...tops].join(', ') || 'none'})`);
  }
  const appleDouble = [...entries.keys()].find(name => name.split('/').some(part => part.startsWith('._')));
  if (appleDouble) throw new Error(`The archive carries AppleDouble metadata: ${appleDouble}`);

  if (!captured.has(PLIST)) throw new Error('The archive has no Werkschaft.app/Contents/Info.plist');
  const info = plist.parse(captured.get(PLIST));
  if (info.CFBundleExecutable !== 'Werkschaft') throw new Error(`Info.plist names executable ${info.CFBundleExecutable}, not Werkschaft`);
  if (info.CFBundleIdentifier !== 'dev.werkschaft.desktop') throw new Error(`Info.plist identifier is ${info.CFBundleIdentifier}`);
  if (info.CFBundleName !== 'Werkschaft' || info.CFBundleDisplayName !== 'Werkschaft') throw new Error('Info.plist name is not Werkschaft');
  if ('LSFileQuarantineEnabled' in info) throw new Error('Info.plist must not set LSFileQuarantineEnabled');
  if (!nonEmpty(info.NSMicrophoneUsageDescription)) throw new Error('Info.plist is missing NSMicrophoneUsageDescription');
  if (!nonEmpty(info.NSSpeechRecognitionUsageDescription)) throw new Error('Info.plist is missing NSSpeechRecognitionUsageDescription');
  const version = info.CFBundleShortVersionString;
  if (!nonEmpty(version) || info.CFBundleVersion !== version) throw new Error('Info.plist versions are missing or differ');
  if (expect.version !== undefined && version !== expect.version) throw new Error(`Info.plist version ${version} is not ${expect.version}`);

  const exe = entries.get(EXECUTABLE);
  if (!exe || exe.type !== '0' || !(exe.mode & 0o111)) throw new Error('The archive has no executable Contents/MacOS/Werkschaft');

  if (!captured.has(MARKER)) throw new Error('The archive has no Contents/Resources/bundle-type');
  const marker = captured.get(MARKER).toString('utf8').trim();
  if (marker !== 'app') throw new Error(`bundle-type is ${JSON.stringify(marker)}, not "app"`);

  if (!captured.has(MANIFEST) || !entries.has(MAIN)) throw new Error('The archive has no app sources under Contents/Resources/app');
  const manifest = JSON.parse(captured.get(MANIFEST).toString('utf8'));
  if (manifest.version !== version) throw new Error(`app package.json version ${manifest.version} differs from Info.plist ${version}`);
  const meta = manifest.werkschaft || {};
  if (typeof meta.updatePubkey !== 'string') throw new Error('app package.json has no werkschaft.updatePubkey');
  if (expect.pubkey !== undefined && meta.updatePubkey !== expect.pubkey) throw new Error('app package.json carries another updater public key');
  if (typeof meta.evaluation !== 'boolean') throw new Error('app package.json has no boolean werkschaft.evaluation');
  if (expect.evaluation !== undefined && meta.evaluation !== (expect.evaluation === true)) {
    throw new Error(`app package.json evaluation is ${meta.evaluation}, expected ${expect.evaluation === true}`);
  }
  if (expect.requireDaemon !== false && ![...entries.keys()].some(name => name.startsWith(DAEMON))) {
    throw new Error('The archive has no daemon resources');
  }
  return { size, entries: entries.size, version, evaluation: meta.evaluation };
}

async function main() {
  const { values, positionals } = parseArgs({ allowPositionals: true, options: {
    version: { type: 'string' }, evaluation: { type: 'string' }, 'max-bytes': { type: 'string' },
  } });
  if (positionals.length !== 1) throw new Error('Usage: node scripts/verify-mac-archive.cjs <archive> [--version V] [--evaluation true|false]');
  const expect = { version: values.version };
  if (values.evaluation !== undefined) expect.evaluation = values.evaluation === 'true';
  if (values['max-bytes'] !== undefined) expect.maxBytes = Number(values['max-bytes']);
  const pubkey = (process.env.WERKSCHAFT_UPDATER_PUBLIC_KEY || '').trim();
  if (pubkey) expect.pubkey = pubkey;
  const result = await verifyMacArchive(positionals[0], expect);
  console.log(`Verified macOS archive ${result.version}: ${result.entries} entries, ${result.size} bytes`);
}

if (require.main === module) main().catch(error => { console.error(error.message); process.exitCode = 1; });
module.exports = { MAX_ARCHIVE_BYTES, verifyMacArchive, readArchive };
