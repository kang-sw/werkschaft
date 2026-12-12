'use strict';
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');

// libuv uv/win.h: exclusive sharing mode. Node versions that omit this from
// fs.constants still pass numeric flags to libuv unchanged.
const EXLOCK = fs.constants.UV_FS_O_EXLOCK ?? 0x10000000;
const LOCK_BACKOFF_MS = 10; // Contention backoff only; launch owns the deadline.

function hashFile(file) {
  const fd = fs.openSync(file, 'r');
  try {
    const hash = crypto.createHash('sha256'), buf = Buffer.allocUnsafe(64 * 1024);
    let n;
    while ((n = fs.readSync(fd, buf, 0, buf.length, null)) > 0) hash.update(buf.subarray(0, n));
    return hash.digest('hex');
  } finally { fs.closeSync(fd); }
}

async function acquirePublisher(bin, { timers, now, deadline, io = fs }) {
  io.mkdirSync(bin, { recursive: true });
  for (;;) {
    if (now() >= deadline) throw new Error('Publisher lock launch deadline exceeded');
    try {
      const fd = io.openSync(path.join(bin, 'ws-mcp-dashboard.publish.lock'),
        fs.constants.O_RDWR | fs.constants.O_CREAT | EXLOCK, 0o600);
      let held = true;
      return () => { if (held) { held = false; io.closeSync(fd); } };
    } catch (error) {
      if (!['EBUSY', 'EACCES', 'EPERM'].includes(error.code)) throw error;
      await new Promise(resolve => timers.setTimeout(resolve, Math.min(LOCK_BACKOFF_MS, Math.max(0, deadline - now()))));
    }
  }
}

function cleanupAsides(bin, log, io = fs) {
  for (const entry of io.readdirSync(bin, { withFileTypes: true })) {
    if (!entry.isFile() || !/^ws-mcp-dashboard\.exe\.ws-mcp-dashboard\..+\.tmp\.old$/.test(entry.name)) continue;
    try { io.unlinkSync(path.join(bin, entry.name)); }
    catch (error) { log('dashboard: retained executable aside ' + path.join(bin, entry.name) + ': ' + error.message); }
  }
}

// Files are executable blobs, not a state store. Publication is startup-only.
function selectWindowsBinary(candidate, bin, identity, log = () => {}, io = fs) {
  const sum = candidate.binarySha256.toLowerCase();
  const canonical = path.join(bin, 'ws-mcp-dashboard.exe');
  let existing = null;
  try { existing = hashFile(canonical); } catch {}
  if (existing === sum) return canonical;
  // Only the live-daemon upgrade case retains a transient runtime-package
  // starter. Go arbitrates before publishing; a losing build never publishes.
  if (existing && identity !== null && identity !== undefined) return candidate.binary;
  cleanupAsides(bin, log, io);
  const temp = path.join(bin, 'ws-mcp-dashboard.' + crypto.randomBytes(12).toString('hex') + '.tmp');
  const aside = canonical + '.' + path.basename(temp) + '.old';
  let moved = false;
  try {
    io.copyFileSync(candidate.binary, temp, fs.constants.COPYFILE_EXCL);
    if (hashFile(temp) !== sum) throw new Error('Canonical executable source hash mismatch');
    try { io.renameSync(canonical, aside); moved = true; }
    catch (error) { if (error.code !== 'ENOENT') throw error; }
    try { io.renameSync(temp, canonical); }
    catch (error) {
      if (moved) {
        try { io.renameSync(aside, canonical); }
        catch (rollback) { throw new AggregateError([error, rollback], 'Canonical publish and rollback failed'); }
      }
      throw error;
    }
  } finally {
    try { io.unlinkSync(temp); } catch (error) { if (error.code !== 'ENOENT') log('dashboard: retained executable temp ' + temp + ': ' + error.message); }
  }
  cleanupAsides(bin, log, io);
  return canonical;
}

module.exports = { EXLOCK, hashFile, acquirePublisher, selectWindowsBinary };
