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

// Selection is read-only even when discovery reported no daemon. Only the Go
// starter can join launcher-start.lock and arbitrate against a late winner.
// The caller holds publisher ownership through canonical image verification;
// a missing/differing canonical instead uses the immutable package starter.
function selectWindowsBinary(candidate, bin) {
  const canonical = path.join(bin, 'ws-mcp-dashboard.exe');
  try {
    if (hashFile(canonical) === candidate.binarySha256.toLowerCase()) return canonical;
  } catch {}
  return candidate.binary;
}

module.exports = { EXLOCK, hashFile, acquirePublisher, selectWindowsBinary };
