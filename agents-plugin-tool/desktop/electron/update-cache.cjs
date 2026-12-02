'use strict';
// updates/cache.rs parity. The skipped version lives in <updates>/preferences.json
// ({"schema_version":1,"skipped":"x.y.z"|null}) instead of preferences.sqlite:
// read once when opened, written only when it changes. The staged package keeps
// cache.rs's exact layout: u32 LE metadata length, metadata JSON, payload bytes.
const nodeFs = require('node:fs');
const path = require('node:path');
const { MAX_PAYLOAD } = require('./update-feed.cjs');

const MAX_METADATA = (1 << 20) + 1024;
const SCHEMA_VERSION = 1;

function invalid() {
  const error = new Error('Invalid staged shell update');
  error.code = 'EINVALIDDATA';
  return error;
}

class Cache {
  constructor(directory, fsp, skipped) {
    this.directory = directory;
    this.fsp = fsp;
    this.preferences = path.join(directory, 'preferences.json');
    this.stage = path.join(directory, 'staged-package');
    this._skipped = skipped;
  }

  static async open(directory, { fs = nodeFs } = {}) {
    const fsp = fs.promises;
    await fsp.mkdir(directory, { recursive: true });
    let skipped = null;
    try {
      const value = JSON.parse(await fsp.readFile(path.join(directory, 'preferences.json'), 'utf8'));
      if (value && value.schema_version === SCHEMA_VERSION && typeof value.skipped === 'string') skipped = value.skipped;
    } catch (error) {
      // A missing file is a fresh install; a corrupt one only loses the skip.
      if (error.code !== 'ENOENT' && !(error instanceof SyntaxError)) throw error;
    }
    return new Cache(directory, fsp, skipped);
  }

  skipped() { return this._skipped; }

  async skip(version) {
    if (this._skipped === version) return;
    const partial = `${this.preferences}.partial`;
    await this.fsp.writeFile(partial, JSON.stringify({ schema_version: SCHEMA_VERSION, skipped: version }) + '\n');
    await this.fsp.rename(partial, this.preferences);
    this._skipped = version;
  }

  async discardStage() {
    await this.fsp.rm(this.stage, { force: true });
  }
}

// -> null when nothing is staged, else { metadata, offset }. Throws on a
// corrupt header.
async function loadHeader(file, { fs = nodeFs } = {}) {
  let handle;
  try {
    handle = await fs.promises.open(file, 'r');
  } catch (error) {
    if (error.code === 'ENOENT') return null;
    throw error;
  }
  try {
    const header = Buffer.alloc(4);
    if ((await handle.read(header, 0, 4, 0)).bytesRead !== 4) throw invalid();
    const size = header.readUInt32LE(0);
    if (size === 0 || size > MAX_METADATA) throw invalid();
    const metadata = Buffer.alloc(size);
    if ((await handle.read(metadata, 0, size, 4)).bytesRead !== size) throw invalid();
    let parsed;
    try { parsed = JSON.parse(metadata.toString('utf8')); } catch { throw invalid(); }
    if (!parsed || typeof parsed !== 'object' || typeof parsed.action !== 'string' || !('manifest' in parsed)) throw invalid();
    return { metadata: { action: parsed.action, manifest: parsed.manifest }, offset: 4 + size };
  } finally {
    await handle.close();
  }
}

// Exactly `size` payload bytes after the header, or an error.
async function loadBytes(file, offset, size, { fs = nodeFs } = {}) {
  if (!Number.isSafeInteger(size) || size < 1 || size > MAX_PAYLOAD) throw invalid();
  const handle = await fs.promises.open(file, 'r');
  try {
    const bytes = Buffer.alloc(size + 1);
    let read = 0;
    for (;;) {
      const { bytesRead } = await handle.read(bytes, read, bytes.length - read, offset + read);
      if (!bytesRead) break;
      read += bytesRead;
      if (read === bytes.length) break;
    }
    if (read !== size) throw invalid();
    return bytes.subarray(0, size);
  } finally {
    await handle.close();
  }
}

async function stage(file, metadata, bytes, { fs = nodeFs } = {}) {
  const encoded = Buffer.from(JSON.stringify({ action: metadata.action, manifest: metadata.manifest }));
  if (encoded.length > MAX_METADATA) throw invalid();
  const fsp = fs.promises;
  const partial = `${file}.partial`;
  try {
    const handle = await fsp.open(partial, 'w');
    try {
      const header = Buffer.alloc(4);
      header.writeUInt32LE(encoded.length, 0);
      await handle.writeFile(Buffer.concat([header, encoded]));
      // FileHandle.writeFile continues at the current position and loops
      // until every byte is written.
      await handle.writeFile(bytes);
      await handle.sync();
    } finally {
      await handle.close();
    }
    await fsp.rename(partial, file);
  } catch (error) {
    await fsp.rm(partial, { force: true }).catch(() => {});
    throw error;
  }
}

module.exports = { MAX_METADATA, SCHEMA_VERSION, Cache, loadHeader, loadBytes, stage };
