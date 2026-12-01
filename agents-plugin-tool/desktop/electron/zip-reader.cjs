'use strict';
// Portable updates are signed opaque blobs (storage type 5). Accept ordinary
// stored/deflated ZIPs only; Windows names are checked even on a Unix host.
const nodeFs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');

const MAX_EXTRACTED = 2 * 1024 * 1024 * 1024;
const MAX_ENTRIES = 65534;
const fail = message => Object.assign(new Error(message), { code: 'EBADARCHIVE' });
const crcTable = Array.from({ length: 256 }, (_, n) => {
  for (let i = 0; i < 8; i++) n = (n >>> 1) ^ ((n & 1) ? 0xedb88320 : 0);
  return n >>> 0;
});
function crc32(bytes) {
  let crc = 0xffffffff;
  for (const byte of bytes) crc = (crc >>> 8) ^ crcTable[(crc ^ byte) & 255];
  return (crc ^ 0xffffffff) >>> 0;
}

function safeParts(name, topLevel) {
  const parts = name.replace(/\/$/, '').split('/');
  if (parts[0] !== topLevel || parts.some(part => !part || part === '.' || part === '..' ||
      /[\x00-\x1f\x7f\\:<>"|?*]/.test(part) || /[. ]$/.test(part) ||
      /^(con|conin\$|conout\$|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(?: *\.|$)/i.test(part))) {
    throw fail(`Unsafe ZIP path: ${name}`);
  }
  if (parts[1]?.toLowerCase() === 'portable-data') throw fail('Updates must not contain portable-data');
  return parts;
}

function zipEntries(bytes, { topLevel = 'Werkschaft' } = {}) {
  const range = (offset, length) => {
    if (offset < 0 || length < 0 || offset + length > bytes.length) throw fail('Truncated ZIP');
  };
  let end = -1;
  for (let i = bytes.length - 22; i >= Math.max(0, bytes.length - 65557); i--) {
    if (bytes.readUInt32LE(i) === 0x06054b50 && i + 22 + bytes.readUInt16LE(i + 20) === bytes.length) { end = i; break; }
  }
  if (end < 0) throw fail('Missing ZIP directory');
  const count = bytes.readUInt16LE(end + 10), size = bytes.readUInt32LE(end + 12), start = bytes.readUInt32LE(end + 16);
  if (bytes.readUInt32LE(end + 4) !== 0 || bytes.readUInt16LE(end + 8) !== count ||
      !count || count > MAX_ENTRIES || start + size !== end) throw fail('Unsupported ZIP directory (split or ZIP64)');
  const entries = [], names = new Map(), spellings = new Map(), spans = [];
  let at = start, total = 0;
  for (let n = 0; n < count; n++) {
    range(at, 46);
    if (bytes.readUInt32LE(at) !== 0x02014b50) throw fail('Invalid ZIP directory entry');
    const flags = bytes.readUInt16LE(at + 8), method = bytes.readUInt16LE(at + 10);
    const crc = bytes.readUInt32LE(at + 16), compressed = bytes.readUInt32LE(at + 20), length = bytes.readUInt32LE(at + 24);
    const nameLength = bytes.readUInt16LE(at + 28), extra = bytes.readUInt16LE(at + 30), comment = bytes.readUInt16LE(at + 32);
    const attrs = bytes.readUInt32LE(at + 38), local = bytes.readUInt32LE(at + 42);
    if ((flags & ~0x80e) || ![0, 8].includes(method) || bytes.readUInt16LE(at + 34) !== 0 ||
        [length, compressed, local].includes(0xffffffff)) throw fail('Unsupported ZIP entry');
    range(at + 46, nameLength + extra + comment);
    const rawName = bytes.subarray(at + 46, at + 46 + nameLength);
    let name;
    try { name = new TextDecoder('utf-8', { fatal: true }).decode(rawName); } catch { throw fail('Invalid ZIP filename'); }
    if (!(flags & 0x800) && rawName.some(byte => byte > 127)) throw fail('ZIP filenames must use UTF-8');
    const parts = safeParts(name, topLevel), directory = name.endsWith('/'), type = (attrs >>> 16) & 0xf000;
    if ((type && type !== (directory ? 0x4000 : 0x8000)) || (attrs & 0x400) ||
        (!directory && (attrs & 0x10)) || (directory && length !== 0)) throw fail('ZIP links and special files are not supported');
    const key = parts.join('/').toLowerCase();
    if (names.has(key)) throw fail('Duplicate ZIP path');
    for (let i = 1; i <= parts.length; i++) {
      const spelling = parts.slice(0, i).join('/'), folded = spelling.toLowerCase();
      if (spellings.has(folded) && spellings.get(folded) !== spelling) throw fail('Case-colliding ZIP path');
      spellings.set(folded, spelling);
    }
    names.set(key, directory);
    range(local, 30);
    if (local >= start || bytes.readUInt32LE(local) !== 0x04034b50 || bytes.readUInt16LE(local + 6) !== flags ||
        bytes.readUInt16LE(local + 8) !== method) throw fail('Invalid ZIP local header');
    const localName = bytes.readUInt16LE(local + 26), localExtra = bytes.readUInt16LE(local + 28);
    const data = local + 30 + localName + localExtra;
    range(local + 30, localName + localExtra);
    if (!rawName.equals(bytes.subarray(local + 30, local + 30 + localName)) || data + compressed > start) throw fail('ZIP headers disagree');
    if (!(flags & 8) && (bytes.readUInt32LE(local + 14) !== crc || bytes.readUInt32LE(local + 18) !== compressed ||
        bytes.readUInt32LE(local + 22) !== length)) throw fail('ZIP sizes disagree');
    spans.push([local, data + compressed]);
    total += length;
    if (total > MAX_EXTRACTED) throw fail('ZIP expands beyond its limit');
    entries.push({ parts, directory, method, crc, length, data: bytes.subarray(data, data + compressed) });
    at += 46 + nameLength + extra + comment;
  }
  if (at !== end) throw fail('ZIP directory size disagrees');
  spans.sort((a, b) => a[0] - b[0]);
  for (let i = 1; i < spans.length; i++) if (spans[i][0] < spans[i - 1][1]) throw fail('Overlapping ZIP entries');
  for (const entry of entries) {
    for (let i = 1; i < entry.parts.length; i++) {
      if (names.get(entry.parts.slice(0, i).join('/').toLowerCase()) === false) throw fail('ZIP path passes through a file');
    }
    if (entry.parts.length === 1 && !entry.directory) throw fail('ZIP root must be a directory');
  }
  return entries;
}

async function extractZip(bytes, root, { fs = nodeFs, topLevel = 'Werkschaft' } = {}) {
  const entries = zipEntries(bytes, { topLevel });
  const fsp = fs.promises, dirs = new Set();
  if (!(await fsp.lstat(root)).isDirectory() || (await fsp.readdir(root)).length) throw fail('ZIP staging directory must be empty');
  const ensureDir = async parts => {
    let dir = root;
    for (const part of parts) {
      dir = path.join(dir, part);
      if (!dirs.has(dir)) { await fsp.mkdir(dir); dirs.add(dir); }
    }
  };
  for (const entry of entries) {
    await ensureDir(entry.directory ? entry.parts : entry.parts.slice(0, -1));
    let data;
    try {
      data = entry.method === 0 ? entry.data : zlib.inflateRawSync(entry.data, { maxOutputLength: Math.max(1, entry.length) });
    } catch { throw fail('Invalid ZIP compressed data'); }
    if (data.length !== entry.length || crc32(data) !== entry.crc) throw fail('ZIP checksum or size disagrees');
    if (!entry.directory) await fsp.writeFile(path.join(root, ...entry.parts), data, { flag: 'wx', mode: 0o600 });
  }
  return { entries: entries.length };
}

module.exports = { MAX_EXTRACTED, crc32, safeParts, zipEntries, extractZip };
