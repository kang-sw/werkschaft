'use strict';
// Shared fixtures for the shell updater tests (no tests of its own).
const crypto = require('node:crypto');
const zlib = require('node:zlib');
const feed = require('../electron/update-feed.cjs');

const base64 = (text) => Buffer.from(text).toString('base64');

// Tauri updater 2.14.1's public vector: signs the bytes "test" as version 2.0.0.
const TAURI_KEY = base64([
  'untrusted comment: minisign public key: A49EF4746FA6E6D7',
  'RWTX5qZvdPSepDGWg2bz8n6ArQnBMwgQK1geVosorcbLzcunD+KJ+cYe',
].join('\n'));
const TAURI_SIGNATURE = base64([
  'untrusted comment: signature from tauri secret key',
  'RUTX5qZvdPSepPF2zsjvP/L/TQtBLRnWRvaq+4omK1UEugtQp/USrGiI1v762sDy3id3aor7bRC9ETyeot6lMHHrWoZ5hjUM1Qc=',
  'trusted comment: timestamp:1791649051\tfile:payload\tversion:2.0.0',
  'DDq2CLOEl5cQmC2eJRHlnZPVViOZsu1CjpPKQoei4A/XBfkDqGO0B+QMrcrHgEQ5qV3mne75tdFWhJpqUXh9AA==',
].join('\n'));

// An evaluation-style key pair in minisign text form, prehashed like Tauri.
function makeKey() {
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ed25519');
  const raw = Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url');
  const id = crypto.randomBytes(8);
  const pubkey = base64(['untrusted comment: minisign public key: test',
    Buffer.concat([Buffer.from('Ed'), id, raw]).toString('base64')].join('\n'));
  const sign = (bytes, version, signId = id) => {
    const sig = crypto.sign(null, crypto.createHash('blake2b512').update(bytes).digest(), privateKey);
    const comment = `timestamp:1\tfile:payload\tversion:${version}`;
    return base64(['untrusted comment: signature from test key',
      Buffer.concat([Buffer.from('ED'), signId, sig]).toString('base64'),
      `trusted comment: ${comment}`,
      crypto.sign(null, Buffer.concat([sig, Buffer.from(comment)]), privateKey).toString('base64')].join('\n'));
  };
  return { pubkey, sign };
}

// --- tar building ---
function octal(value, length) {
  return value.toString(8).padStart(length - 1, '0') + '\0';
}

function header({ name, type = '0', size = 0, mode = 0o644, linkname = '' }) {
  const block = Buffer.alloc(512);
  block.write(name, 0, 100, 'utf8');
  block.write(octal(mode, 8), 100, 'ascii');
  block.write(octal(0, 8), 108, 'ascii');
  block.write(octal(0, 8), 116, 'ascii');
  block.write(octal(size, 12), 124, 'ascii');
  block.write(octal(0, 12), 136, 'ascii');
  block.write('        ', 148, 'ascii');
  block.write(type, 156, 'ascii');
  block.write(linkname, 157, 100, 'utf8');
  block.write('ustar\0', 257, 'latin1');
  block.write('00', 263, 'ascii');
  let sum = 0;
  for (const byte of block) sum += byte;
  block.write(octal(sum, 7) + ' ', 148, 'ascii');
  return block;
}

function pad(data) {
  const rest = data.length % 512;
  return rest ? Buffer.concat([data, Buffer.alloc(512 - rest)]) : data;
}

// entries: { name, data?, mode?, type?: 'file'|'dir'|'symlink'|'hardlink'|'fifo', linkname?, pax? }
function tar(entries) {
  const blocks = [];
  for (const entry of entries) {
    if (entry.pax) {
      const body = Buffer.from(Object.entries(entry.pax).map(([k, v]) => {
        const record = ` ${k}=${v}\n`;
        let length = record.length + 1;
        while (String(length).length + record.length !== length) length = String(length).length + record.length;
        return `${length}${record}`;
      }).join(''));
      blocks.push(header({ name: 'PaxHeader', type: 'x', size: body.length }), pad(body));
    }
    const type = { file: '0', dir: '5', symlink: '2', hardlink: '1', fifo: '6' }[entry.type || 'file'];
    const data = Buffer.from(entry.data || '');
    blocks.push(header({ name: entry.name, type, size: type === '0' ? data.length : 0,
      mode: entry.mode ?? (type === '5' ? 0o755 : 0o644), linkname: entry.linkname || '' }));
    if (type === '0' && data.length) blocks.push(pad(data));
  }
  blocks.push(Buffer.alloc(1024));
  return Buffer.concat(blocks);
}

const PLIST = (exe) => `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>dev.werkschaft.desktop</string>
  <key>CFBundleExecutable</key>
  <string>${exe}</string>
</dict></plist>
`;

function appEntries({ exe = 'Werkschaft', marker = 'new' } = {}) {
  return [
    { name: 'Werkschaft.app/', type: 'dir' },
    { name: 'Werkschaft.app/Contents/', type: 'dir' },
    { name: 'Werkschaft.app/Contents/Info.plist', data: PLIST(exe) },
    { name: 'Werkschaft.app/Contents/MacOS/', type: 'dir' },
    { name: 'Werkschaft.app/Contents/MacOS/Werkschaft', data: `#!/bin/sh\necho ${marker}\n`, mode: 0o755 },
    { name: 'Werkschaft.app/Contents/Frameworks/Lib.framework/Versions/A/Lib', data: 'lib', mode: 0o755 },
    { name: 'Werkschaft.app/Contents/Frameworks/Lib.framework/Versions/Current', type: 'symlink', linkname: 'A' },
    { name: 'Werkschaft.app/Contents/Frameworks/Lib.framework/Lib', type: 'symlink', linkname: 'Versions/Current/Lib' },
  ];
}

const targz = (entries) => zlib.gzipSync(tar(entries));

// --- release feed ---
const MAC = feed.PLATFORMS.app;
const sha256 = (bytes) => crypto.createHash('sha256').update(bytes).digest('hex');

function release(tag, { prerelease = /-canary\./.test(tag), draft = false, platform = MAC, complete = true } = {}) {
  const names = complete ? [feed.MANIFEST, platform.asset, `${platform.asset}.sig`] : [];
  return { tag_name: tag, prerelease, draft, html_url: 'ignored',
    assets: names.map(name => ({ name, browser_download_url: feed.assetUrl(feed.GITHUB, tag, name) })) };
}

function manifest(version, bytes, signature, platform = MAC) {
  return { version, notes: '', platforms: { [platform.target]: {
    url: feed.assetUrl(feed.GITHUB, `v${version}`, platform.asset), signature, sha256: sha256(bytes), size: bytes.length,
  } } };
}

// A fetch over a route table: url -> Response | () => Response | { json } | { bytes }.
function fakeFetch(routes, calls = []) {
  return async (url, init = {}) => {
    calls.push({ url, init });
    let route = routes[url];
    if (typeof route === 'function') route = await route(url, init);
    if (route === undefined) return new Response('missing', { status: 404 });
    if (route instanceof Response || (route && typeof route.status === 'number')) return route;
    if ('json' in route) return new Response(JSON.stringify(route.json), { status: 200, headers: { 'content-type': 'application/json' } });
    return new Response(route.bytes, { status: 200 });
  };
}

// Manual timers: fire(ms) runs and awaits the callbacks registered with that delay.
function fakeTimers() {
  let next = 1;
  const pending = new Map();
  return {
    pending,
    setTimeout(fn, ms) { const id = next++; pending.set(id, { fn, ms }); return id; },
    clearTimeout(id) { pending.delete(id); },
    delays() { return [...pending.values()].map(t => t.ms).sort((a, b) => a - b); },
    async fire(ms) {
      const due = [...pending].filter(([, t]) => ms === undefined || t.ms === ms);
      for (const [id] of due) pending.delete(id);
      await Promise.all(due.map(([, t]) => t.fn()));
      return due.length;
    },
  };
}

module.exports = {
  base64, TAURI_KEY, TAURI_SIGNATURE, makeKey, tar, targz, header, appEntries, PLIST, MAC, sha256, release,
  manifest, fakeFetch, fakeTimers,
};
