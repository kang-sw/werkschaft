'use strict';
// Runtime package archives for `ws-mcp runtime fetch`: read one the way the Go
// unpacker does (internal/wsruntimeupdate/unpack.go, stage.go validatePackage)
// so CI never publishes an archive the fetcher would refuse, and write one
// with exactly that layout (`pack`).
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const crypto = require('node:crypto');
const { TarParser } = require('../electron/tar-reader.cjs');

const MAX_ARCHIVE = 256 * 1024 * 1024; // Go maxArchiveBytes
const MAX_EXPANDED = 1024 * 1024 * 1024; // Go defaultUnpackLimits
const MAX_ENTRIES = 20000;
const MAX_JSON = 4 * 1024 * 1024;
const MAX_NAME = 1024;

function formatOf(file) {
  if (/\.(tar\.gz|tgz)$/i.test(file)) return 'tar.gz';
  if (/\.zip$/i.test(file)) return 'zip';
  throw new Error(`Cannot tell the archive format of ${file} (want .tar.gz, .tgz or .zip)`);
}

function binaryName(platform) { return platform.startsWith('windows-') ? 'ws-mcp.exe' : 'ws-mcp'; }

// Go entryPath: "" is the archive root; anything unsafe throws.
function entryPath(name) {
  let clean = name;
  while (clean.startsWith('./')) clean = clean.slice(2);
  clean = clean.replace(/\/$/, '');
  if (clean === '' || clean === '.') return '';
  if (Buffer.byteLength(name) > MAX_NAME || clean.startsWith('/') || /[\\:\0]/.test(clean) ||
      clean.split('/').some(part => part === '' || part === '.' || part === '..')) {
    throw new Error(`Unsafe archive entry ${JSON.stringify(name)}`);
  }
  if (clean.split('/').some(windowsUnsafeSegment)) {
    throw new Error(`Unsafe archive entry ${JSON.stringify(name)} (name not portable to Windows)`);
  }
  return clean;
}

// Go windowsUnsafeSegment: a trailing "." or " ", or a reserved device base
// name (before the first ".", trailing spaces dropped, case-insensitive).
function windowsUnsafeSegment(part) {
  if (part.endsWith('.') || part.endsWith(' ')) return true;
  const base = part.split('.')[0].replace(/ +$/, '').toUpperCase();
  return /^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|(COM|LPT)[1-9¹²³])$/.test(base);
}

// Collects what validatePackage reads; other files are only counted.
class Collector {
  constructor(binary) {
    this.binary = binary;
    this.files = new Map(); // rel -> { executable, sha256, data? }
    this.folded = new Set();
    this.entries = 0;
    this.expanded = 0;
  }
  entry(name, kind, executable) {
    if (++this.entries > MAX_ENTRIES) throw new Error(`Runtime archive has more than ${MAX_ENTRIES} entries`);
    const rel = entryPath(name);
    if (kind === 'dir') return null;
    if (kind !== 'file') throw new Error(`Runtime archive entry ${JSON.stringify(name)} is not a regular file or directory`);
    if (rel === '') throw new Error(`Unsafe archive entry ${JSON.stringify(name)}`);
    // The Go extractor's O_EXCL refuses duplicates, including case-folded ones
    // on Windows and macOS volumes.
    if (this.folded.has(rel.toLowerCase())) throw new Error(`Runtime archive repeats ${rel}`);
    this.folded.add(rel.toLowerCase());
    const keep = rel === `${this.binary}.metadata.json` || rel === 'runtime.json';
    const hash = rel === this.binary ? crypto.createHash('sha256') : null;
    const chunks = [];
    let size = 0;
    const record = { executable, sha256: null, data: null };
    this.files.set(rel, record);
    return {
      write: chunk => {
        size += chunk.length;
        this.expanded += chunk.length;
        if (this.expanded > MAX_EXPANDED) throw new Error(`Runtime archive expands beyond ${MAX_EXPANDED} bytes`);
        if (hash) hash.update(chunk);
        if (keep && size <= MAX_JSON) chunks.push(Buffer.from(chunk));
      },
      end: () => {
        if (hash) record.sha256 = hash.digest('hex');
        if (keep) {
          if (size > MAX_JSON) throw new Error(`${rel} is larger than ${MAX_JSON} bytes`);
          record.data = Buffer.concat(chunks);
        }
      },
    };
  }
}

async function readTarGz(file, collector) {
  const typeOf = type => type === '5' ? 'dir' : (type === '0' || type === '\0') ? 'file' : 'other';
  const parser = new TarParser({ entry: entry => collector.entry(entry.name, typeOf(entry.type), (entry.mode & 0o111) !== 0) });
  const gunzip = fs.createReadStream(file).pipe(zlib.createGunzip());
  for await (const chunk of gunzip) await parser.push(chunk);
  if (!parser.done) await parser.finish();
}

function readZip(file, collector) {
  const buf = fs.readFileSync(file);
  const eocd = buf.lastIndexOf(Buffer.from([0x50, 0x4b, 0x05, 0x06]));
  if (eocd < 0 || eocd + 22 > buf.length) throw new Error('Runtime archive is not a zip file');
  const count = buf.readUInt16LE(eocd + 10);
  let at = buf.readUInt32LE(eocd + 16);
  if (count === 0xffff || at === 0xffffffff) throw new Error('Zip64 runtime archives are not supported');
  for (let i = 0; i < count; i++) {
    if (at + 46 > buf.length || buf.readUInt32LE(at) !== 0x02014b50) throw new Error('Corrupt zip central directory');
    const creator = buf[at + 5], flags = buf.readUInt16LE(at + 8), method = buf.readUInt16LE(at + 10);
    const crc = buf.readUInt32LE(at + 16), csize = buf.readUInt32LE(at + 20), usize = buf.readUInt32LE(at + 24);
    const nameLen = buf.readUInt16LE(at + 28), extraLen = buf.readUInt16LE(at + 30), commentLen = buf.readUInt16LE(at + 32);
    const external = buf.readUInt32LE(at + 38), local = buf.readUInt32LE(at + 42);
    const name = buf.toString(flags & 0x800 ? 'utf8' : 'latin1', at + 46, at + 46 + nameLen);
    at += 46 + nameLen + extraLen + commentLen;
    // Go zip FileHeader.Mode: Unix creators carry st_mode in the high bits.
    const unix = creator === 3 || creator === 19 ? external >>> 16 : 0;
    const type = unix & 0o170000;
    const isDir = name.endsWith('/') || type === 0o040000 || (!unix && (external & 0x10));
    const kind = isDir ? 'dir' : (type === 0 || type === 0o100000) ? 'file' : 'other';
    const writer = collector.entry(name, kind, (unix & 0o111) !== 0);
    if (!writer) continue;
    if (flags & 1) throw new Error(`Encrypted zip entry ${name}`);
    if (buf.readUInt32LE(local) !== 0x04034b50) throw new Error('Corrupt zip local header');
    const start = local + 30 + buf.readUInt16LE(local + 26) + buf.readUInt16LE(local + 28);
    const raw = buf.subarray(start, start + csize);
    let data;
    if (method === 0) data = raw;
    else if (method === 8) data = zlib.inflateRawSync(raw, { maxOutputLength: Math.max(1, usize) });
    else throw new Error(`Unsupported zip compression method ${method} for ${name}`);
    if (data.length !== usize || zlib.crc32(data) !== crc) throw new Error(`Corrupt zip entry ${name}`);
    writer.write(data);
    writer.end();
  }
}

function json(record, label) {
  try { return JSON.parse(record.data.toString('utf8')); } catch { throw new Error(`Runtime package ${label} is not valid JSON`); }
}

function versionCore(value) {
  const parts = String(value ?? '').trim().split('-', 1)[0].split('.');
  return parts.length === 3 && parts.every(part => /^\d+$/.test(part)) ? parts.map(Number).join('.') : null;
}

// Reads an archive and applies the Go fetcher's validatePackage checks plus
// the shell's own gates on the package contract (runtime-candidates.cjs).
async function inspectArchive(file, { platform, format = formatOf(file), version, mcpProtocol }) {
  const stat = fs.lstatSync(file);
  if (!stat.isFile() || stat.size === 0 || stat.size > MAX_ARCHIVE) {
    throw new Error(`Runtime archive must be a regular file of 1..${MAX_ARCHIVE} bytes: ${file}`);
  }
  const binary = binaryName(platform);
  const collector = new Collector(binary);
  try {
    if (format === 'tar.gz') await readTarGz(file, collector);
    else if (format === 'zip') readZip(file, collector);
    else throw new Error(`Unsupported runtime archive format ${format}`);
    const bin = collector.files.get(binary);
    const meta = collector.files.get(`${binary}.metadata.json`);
    const contract = collector.files.get('runtime.json');
    if (!bin) throw new Error(`Runtime package is missing ${binary} at the archive root`);
    if (!meta) throw new Error(`Runtime package is missing ${binary}.metadata.json`);
    if (!contract) throw new Error('Runtime package is missing runtime.json');
    const metadata = json(meta, `${binary}.metadata.json`);
    if (metadata?.schema_version !== 1) throw new Error('Runtime binary metadata schema_version must be 1');
    if (metadata.version !== version) throw new Error(`Runtime binary metadata version ${JSON.stringify(metadata.version)} does not match ${version}`);
    if (typeof metadata.binary_sha256 !== 'string' || !/^[a-f0-9]{64}$/.test(metadata.binary_sha256)) {
      throw new Error('Runtime binary metadata has no valid binary_sha256');
    }
    if (Object.hasOwn(metadata, 'mcp_protocol') && metadata.mcp_protocol !== mcpProtocol) {
      throw new Error('Runtime binary metadata mcp_protocol does not match the manifest');
    }
    if (bin.sha256 !== metadata.binary_sha256) throw new Error('Runtime binary does not match its metadata binary_sha256');
    const runtime = json(contract, 'runtime.json');
    // The shell refuses a staged package whose contract disagrees (examineStaged).
    if (runtime?.mcp_protocol !== mcpProtocol) throw new Error('runtime.json mcp_protocol does not match the manifest');
    if (versionCore(runtime.plugin_version) !== versionCore(version)) throw new Error('runtime.json plugin_version does not match the manifest version');
    // The fetcher marks the binary executable itself, so its archive mode is free.
    return { entries: collector.entries, expanded: collector.expanded, files: [...collector.files.keys()].sort() };
  } catch (error) { throw new Error(`${path.basename(file)} (${platform}): ${error.message}`); }
}

// --- writing -------------------------------------------------------------

function walk(root) {
  const out = [];
  (function visit(dir, rel) {
    for (const name of fs.readdirSync(dir).sort()) {
      const file = path.join(dir, name), relative = rel ? `${rel}/${name}` : name, stat = fs.lstatSync(file);
      if (stat.isDirectory()) { out.push({ rel: relative, dir: true }); visit(file, relative); }
      else if (stat.isFile()) out.push({ rel: relative, file, executable: (stat.mode & 0o111) !== 0 });
      else throw new Error(`Runtime package contains a link or special file: ${file}`);
    }
  })(root, '');
  for (const item of out) entryPath(item.rel);
  return out;
}

function tarHeader(name, size, mode, type) {
  const block = Buffer.alloc(512);
  let prefix = '', base = name;
  if (Buffer.byteLength(name) > 100) {
    const cut = name.lastIndexOf('/', 155);
    if (cut <= 0 || Buffer.byteLength(name.slice(cut + 1)) > 100) throw new Error(`Path too long for tar: ${name}`);
    prefix = name.slice(0, cut); base = name.slice(cut + 1);
  }
  block.write(base, 0, 100, 'utf8');
  block.write(mode.toString(8).padStart(7, '0'), 100, 'ascii');
  block.write('0000000', 108, 'ascii');
  block.write('0000000', 116, 'ascii');
  block.write(size.toString(8).padStart(11, '0'), 124, 'ascii');
  block.write('00000000000', 136, 'ascii'); // mtime 0: reproducible archives
  block.fill(0x20, 148, 156);
  block.write(type, 156, 'ascii');
  block.write('ustar\0', 257, 'latin1');
  block.write('00', 263, 'ascii');
  block.write(prefix, 345, 155, 'utf8');
  let sum = 0;
  for (const byte of block) sum += byte;
  block.write(sum.toString(8).padStart(6, '0') + '\0 ', 148, 'ascii');
  return block;
}

// Canonical gzip with stored DEFLATE blocks for byte-pinned fixtures. Native
// zlib builds choose different compression streams (even at the same level).
// Write the blocks and OS-neutral header ourselves; release packs still use
// native compression by default.
function storedGzip(data) {
  const parts = [Buffer.from('1f8b08000000000000ff', 'hex')];
  for (let at = 0; at < data.length || at === 0; at += 65535) {
    const size = Math.min(65535, data.length - at);
    const block = Buffer.alloc(5);
    block[0] = at + size === data.length ? 1 : 0;
    block.writeUInt16LE(size, 1);
    block.writeUInt16LE(size ^ 0xffff, 3);
    parts.push(block, data.subarray(at, at + size));
  }
  const trailer = Buffer.alloc(8);
  trailer.writeUInt32LE(zlib.crc32(data), 0);
  trailer.writeUInt32LE(data.length >>> 0, 4);
  return Buffer.concat([...parts, trailer]);
}

function packTarGz(items, compress) {
  const parts = [];
  for (const item of items) {
    if (item.dir) { parts.push(tarHeader(`${item.rel}/`, 0, 0o755, '5')); continue; }
    const data = fs.readFileSync(item.file);
    parts.push(tarHeader(item.rel, data.length, item.executable ? 0o755 : 0o644, '0'), data, Buffer.alloc((512 - data.length % 512) % 512));
  }
  parts.push(Buffer.alloc(1024));
  const data = Buffer.concat(parts);
  return compress ? zlib.gzipSync(data, { level: 9 }) : storedGzip(data);
}

function packZip(items, compress = true) {
  const locals = [], central = [];
  let offset = 0;
  for (const item of items) {
    const name = Buffer.from(item.dir ? `${item.rel}/` : item.rel, 'utf8');
    const data = item.dir ? Buffer.alloc(0) : fs.readFileSync(item.file);
    const body = item.dir || !compress ? data : zlib.deflateRawSync(data, { level: 9 });
    const mode = item.dir ? 0o040755 : (item.executable ? 0o100755 : 0o100644);
    const crc = zlib.crc32(data), method = item.dir || !compress ? 0 : 8;
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0); local.writeUInt16LE(20, 4); local.writeUInt16LE(0x800, 6);
    local.writeUInt16LE(method, 8); local.writeUInt16LE(0x21, 12); // 1980-01-01 00:00
    local.writeUInt32LE(crc, 14); local.writeUInt32LE(body.length, 18); local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(name.length, 26);
    const entry = Buffer.alloc(46);
    entry.writeUInt32LE(0x02014b50, 0); entry.writeUInt16LE(0x0314, 4); entry.writeUInt16LE(20, 6);
    entry.writeUInt16LE(0x800, 8); entry.writeUInt16LE(method, 10); entry.writeUInt16LE(0x21, 14);
    entry.writeUInt32LE(crc, 16); entry.writeUInt32LE(body.length, 20); entry.writeUInt32LE(data.length, 24);
    entry.writeUInt16LE(name.length, 28);
    entry.writeUInt32LE(((mode << 16) | (item.dir ? 0x10 : 0)) >>> 0, 38); entry.writeUInt32LE(offset, 42);
    locals.push(local, name, body);
    central.push(entry, name);
    offset += 30 + name.length + body.length;
  }
  const directory = Buffer.concat(central);
  if (offset > 0xffffffff || items.length > 0xfffe) throw new Error('Runtime package is too large for a zip archive');
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0); end.writeUInt16LE(items.length, 8); end.writeUInt16LE(items.length, 10);
  end.writeUInt32LE(directory.length, 12); end.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, directory, end]);
}

// Writes the package directory `root` (its contents at the archive root) to
// `output` in the format its extension names. Refuses links and overwrites;
// the platform's daemon binary is always stored executable. `compress: false`
// gives byte-pinned fixtures canonical STORE encoding independent of zlib.
function packArchive(root, output, { platform, compress = true } = {}) {
  const items = walk(root);
  if (platform) for (const item of items) if (item.rel === binaryName(platform)) item.executable = true;
  const bytes = formatOf(output) === 'zip' ? packZip(items, compress) : packTarGz(items, compress);
  fs.writeFileSync(output, bytes, { flag: 'wx' });
  return { entries: items.length, size: bytes.length };
}

module.exports = { MAX_ARCHIVE, formatOf, binaryName, entryPath, inspectArchive, packArchive, tarHeader, walk, packZip };
