'use strict';
// A pure-Node gunzip + tar reader that extracts one signed `.app.tar.gz` into
// a staging directory. It refuses absolute, `..` and backslash paths, any
// entry outside the single expected top-level directory, links whose target
// leaves that directory, special files, and writes through an existing link.
// Like the tar crate tauri-plugin-updater unpacks with, it keeps permission
// bits (mode & 0o777) and ignores extended attributes (no quarantine copy).
const nodeFs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const { Readable } = require('node:stream');

const BLOCK = 512;
const MAX_META = 1 << 20;
// Decompressed ceiling: a defence against a runaway archive, far above a bundle.
const MAX_EXTRACTED = 4 * 1024 * 1024 * 1024;
// Be conservative on macOS too: the usual bundle volume is case-insensitive.
const archiveLinkKey = name => ['darwin', 'win32'].includes(process.platform) ? name.toLowerCase() : name;

function fail(message) {
  const error = new Error(message);
  error.code = 'EBADARCHIVE';
  return error;
}

function cstr(block, start, length) {
  const field = block.subarray(start, start + length);
  const end = field.indexOf(0);
  return field.subarray(0, end < 0 ? field.length : end).toString('utf8');
}

function numeric(block, start, length) {
  const field = block.subarray(start, start + length);
  if (field[0] & 0x80) {
    let value = BigInt(field[0] & 0x7f);
    for (let i = 1; i < field.length; i++) value = (value << 8n) | BigInt(field[i]);
    if (value > BigInt(Number.MAX_SAFE_INTEGER)) throw fail('Archive entry size is out of range');
    return Number(value);
  }
  const text = field.toString('ascii').replace(/[\0 ]+$/, '').replace(/^[ ]+/, '');
  if (!text) return 0;
  if (!/^[0-7]+$/.test(text)) throw fail('Archive header has an invalid number');
  return parseInt(text, 8);
}

function parseHeader(block) {
  const stored = numeric(block, 148, 8);
  let unsigned = 0, signed = 0;
  for (let i = 0; i < BLOCK; i++) {
    const byte = i >= 148 && i < 156 ? 0x20 : block[i];
    unsigned += byte;
    signed += byte > 127 ? byte - 256 : byte;
  }
  if (stored !== unsigned && stored !== signed) throw fail('Archive header checksum mismatch');
  let name = cstr(block, 0, 100);
  const magic = block.subarray(257, 263).toString('latin1');
  if (magic === 'ustar\0') {
    const prefix = cstr(block, 345, 155);
    if (prefix) name = `${prefix}/${name}`;
  }
  return {
    name, mode: numeric(block, 100, 8), size: numeric(block, 124, 12),
    type: String.fromCharCode(block[156] || 0x30), linkname: cstr(block, 157, 100),
  };
}

function parsePax(buffer) {
  const records = {};
  let at = 0;
  while (at < buffer.length) {
    const space = buffer.indexOf(0x20, at);
    if (space < 0) break;
    const length = Number(buffer.toString('ascii', at, space));
    if (!Number.isSafeInteger(length) || length <= space - at || at + length > buffer.length) {
      throw fail('Archive has an invalid extended header');
    }
    const record = buffer.toString('utf8', space + 1, at + length - 1);
    const eq = record.indexOf('=');
    if (eq > 0) records[record.slice(0, eq)] = record.slice(eq + 1);
    at += length;
  }
  return records;
}

// Pushes a tar stream through header/data states and hands each entry to
// `sink.entry(entry)`, which returns an optional writer for its data.
class TarParser {
  constructor(sink) {
    this.sink = sink;
    this.buf = Buffer.alloc(0);
    this.state = 'header';
    this.remaining = 0;
    this.pad = 0;
    this.meta = null;
    this.pending = {};
    this.writer = null;
    this.done = false;
  }

  async push(chunk) {
    this.buf = this.buf.length ? Buffer.concat([this.buf, chunk]) : chunk;
    while (!this.done) {
      if (this.state === 'header') {
        if (this.buf.length < BLOCK) return;
        const block = this.buf.subarray(0, BLOCK);
        this.buf = this.buf.subarray(BLOCK);
        await this.header(block);
      } else if (this.remaining > 0) {
        const n = Math.min(this.remaining, this.buf.length);
        if (!n) return;
        const part = this.buf.subarray(0, n);
        this.buf = this.buf.subarray(n);
        this.remaining -= n;
        if (this.meta) this.meta.push(part);
        else if (this.writer) await this.writer.write(part);
      } else if (this.pad > 0) {
        const n = Math.min(this.pad, this.buf.length);
        if (!n) return;
        this.buf = this.buf.subarray(n);
        this.pad -= n;
      } else {
        await this.endEntry();
      }
    }
    this.buf = Buffer.alloc(0);
  }

  async header(block) {
    if (block.every(byte => byte === 0)) {
      if (Object.keys(this.pending).length) throw fail('Archive ends inside an extended header');
      this.done = true;
      return;
    }
    const header = parseHeader(block);
    this.remaining = header.size;
    this.pad = (BLOCK - (header.size % BLOCK)) % BLOCK;
    this.state = 'data';
    if ('xgLK'.includes(header.type)) {
      if (header.size > MAX_META) throw fail('Archive extended header is too large');
      this.meta = [];
      this.metaType = header.type;
      return;
    }
    const pending = this.pending;
    this.pending = {};
    const entry = {
      name: pending.path ?? header.name,
      linkname: pending.linkpath ?? header.linkname,
      size: pending.size ?? header.size,
      mode: header.mode,
      type: header.type,
    };
    if (entry.size !== header.size) {
      this.remaining = entry.size;
      this.pad = (BLOCK - (entry.size % BLOCK)) % BLOCK;
    }
    this.writer = (await this.sink.entry(entry)) || null;
  }

  async endEntry() {
    if (this.meta) {
      const data = Buffer.concat(this.meta);
      this.meta = null;
      if (this.metaType === 'x') {
        const pax = parsePax(data);
        if ('path' in pax) this.pending.path = pax.path;
        if ('linkpath' in pax) this.pending.linkpath = pax.linkpath;
        if ('size' in pax) {
          if (!/^\d+$/.test(pax.size) || !Number.isSafeInteger(Number(pax.size))) throw fail('Archive has an invalid size');
          this.pending.size = Number(pax.size);
        }
      } else if (this.metaType === 'L') {
        this.pending.path = cstr(data, 0, data.length);
      } else if (this.metaType === 'K') {
        this.pending.linkpath = cstr(data, 0, data.length);
      }
    } else if (this.writer) {
      const writer = this.writer;
      this.writer = null;
      await writer.end();
    }
    this.state = 'header';
  }

  async finish() {
    if (this.state !== 'header' || this.buf.length || Object.keys(this.pending).length) {
      if (this.writer) await this.writer.abort?.();
      throw fail('The archive is truncated');
    }
  }
}

// Extracts entries below `root`, all under the one directory `topLevel`.
class SafeExtractor {
  constructor(root, topLevel, fs) {
    this.root = root;
    this.topLevel = topLevel;
    this.fsp = fs.promises;
    this.realDirs = new Set([root]);
    this.dirModes = new Map();
    this.files = new Set();
    this.links = new Set();
    this.linkTargets = new Map();
    this.total = 0;
    this.count = 0;
  }

  // Archive path -> its components below `root`, or null for the archive root.
  parts(name, what = 'entry') {
    if (name.includes('\0') || name.includes('\\')) throw fail(`Archive ${what} has an invalid path: ${name}`);
    if (name.startsWith('/')) throw fail(`Archive ${what} has an absolute path: ${name}`);
    const parts = name.split('/').filter(part => part !== '' && part !== '.');
    if (parts.includes('..')) throw fail(`Archive ${what} leaves the bundle: ${name}`);
    if (!parts.length) return null;
    if (parts[0] !== this.topLevel) throw fail(`Archive has an unexpected top-level entry: ${parts[0]}`);
    return parts;
  }

  async ensureDir(parts) {
    let current = this.root;
    for (const part of parts) {
      current = path.join(current, part);
      if (this.realDirs.has(current)) continue;
      let stat = null;
      try { stat = await this.fsp.lstat(current); } catch (error) { if (error.code !== 'ENOENT') throw error; }
      if (!stat) await this.fsp.mkdir(current, { mode: 0o755 });
      else if (!stat.isDirectory()) throw fail(`Archive path passes through a link or file: ${current}`);
      this.realDirs.add(current);
    }
    return current;
  }

  async entry(entry) {
    const parts = this.parts(entry.name);
    if (!parts) {
      if (entry.type !== '5') throw fail('Archive root entry is not a directory');
      return null;
    }
    this.count++;
    const target = path.join(this.root, ...parts);
    const parent = parts.slice(0, -1);
    // Windows can replace a dangling symlink even with open('wx'). Refuse
    // archive link replacements from memory before touching the filesystem.
    const linkKey = archiveLinkKey(target);
    if (this.links.has(linkKey)) throw fail(`Archive entry replaces a link: ${entry.name}`);
    switch (entry.type) {
      case '5': {
        await this.ensureDir(parts);
        this.dirModes.set(target, (entry.mode & 0o777) || 0o755);
        return null;
      }
      case '0': case '7': {
        await this.ensureDir(parent);
        this.total += entry.size;
        if (this.total > MAX_EXTRACTED) throw fail('The archive expands beyond its limit');
        const mode = entry.mode & 0o777;
        // 'wx' refuses existing files/directories; archive links were rejected above.
        const handle = await this.fsp.open(target, 'wx', 0o600);
        this.files.add(parts.join('/'));
        const fsp = this.fsp;
        return {
          write: async (buf) => { await handle.writeFile(buf); },
          end: async () => { await handle.close(); await fsp.chmod(target, mode); },
          abort: async () => { await handle.close().catch(() => {}); },
        };
      }
      case '2': {
        const link = entry.linkname;
        if (!link || link.includes('\0') || link.includes('\\') || link.startsWith('/')) throw fail(`Archive link escapes the bundle: ${entry.name}`);
        const resolved = path.posix.normalize(path.posix.join(parent.join('/'), link));
        if (resolved !== this.topLevel && !resolved.startsWith(`${this.topLevel}/`)) {
          throw fail(`Archive link escapes the bundle: ${entry.name} -> ${link}`);
        }
        await this.ensureDir(parent);
        await this.fsp.symlink(link, target);
        this.links.add(linkKey);
        this.linkTargets.set(archiveLinkKey(parts.join('/')), { name: parts.join('/'), link });
        return null;
      }
      case '1': {
        const from = this.parts(entry.linkname, 'link');
        if (!from || !this.files.has(from.join('/'))) throw fail(`Archive hard link has no extracted target: ${entry.name}`);
        await this.ensureDir(parent);
        await this.fsp.link(path.join(this.root, ...from), target);
        return null;
      }
      default:
        throw fail(`Archive entry type ${JSON.stringify(entry.type)} is not supported: ${entry.name}`);
    }
  }

  async finish() {
    if (!this.count) throw fail(`The archive holds no ${this.topLevel}`);
    // Resolve the completed archive graph, including forward references, before
    // accepting it. Expand links before processing '..', as the OS does.
    for (const { name } of this.linkTargets.values()) {
      const pending = name.split('/').reverse(), resolved = [];
      let followed = 0;
      while (pending.length) {
        const part = pending.pop();
        if (!part || part === '.') continue;
        if (part === '..') {
          if (resolved.length <= 1) throw fail(`Archive link escapes the bundle: ${name}`);
          resolved.pop();
          continue;
        }
        resolved.push(part);
        if (archiveLinkKey(resolved[0]) !== archiveLinkKey(this.topLevel)) throw fail(`Archive link escapes the bundle: ${name}`);
        const target = this.linkTargets.get(archiveLinkKey(resolved.join('/')));
        if (target) {
          if (++followed > 40) throw fail(`Archive link cycle or excessive chain: ${name}`);
          resolved.pop();
          const parts = target.link.split('/');
          for (let i = parts.length - 1; i >= 0; i--) pending.push(parts[i]);
        }
      }
    }
    // Deepest first, so a read-only directory never blocks its children.
    const dirs = [...this.dirModes].sort((a, b) => b[0].length - a[0].length);
    for (const [dir, mode] of dirs) await this.fsp.chmod(dir, mode);
  }
}

// Extracts a gzip'd tar (Buffer) into `root`, which must exist and be empty.
async function extractTarGz(bytes, root, { topLevel, fs = nodeFs } = {}) {
  if (!topLevel) throw new Error('extractTarGz needs topLevel');
  const extractor = new SafeExtractor(root, topLevel, fs);
  const parser = new TarParser(extractor);
  const gunzip = Readable.from([bytes]).pipe(zlib.createGunzip());
  try {
    for await (const chunk of gunzip) await parser.push(chunk);
    await parser.finish();
  } catch (error) {
    gunzip.destroy();
    if (parser.writer) await parser.writer.abort?.();
    throw error;
  }
  await extractor.finish();
  return { entries: extractor.count, bytes: extractor.total };
}

module.exports = { BLOCK, MAX_EXTRACTED, TarParser, SafeExtractor, extractTarGz, parseHeader, parsePax };
