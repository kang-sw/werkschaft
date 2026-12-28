'use strict';
// Type 5 files shared by packaging, Electron and the Windows helper.
// The work directory is a sibling of the canonical installation. The
// independent userData copy survives both a partial swap and work cleanup.
const path = require('node:path');

const OWNED = 'resources/portable-owned.json';
const WORK_PREFIX = '.Werkschaft.update-';
const NONCE = /^[0-9a-f]{32}$/;
const BOOT_NONCE = 'WERKSCHAFT_PORTABLE_BOOT_NONCE';

function attemptPaths(target, userData, nonce) {
  if (typeof nonce !== 'string' || !NONCE.test(nonce)) throw new Error('Invalid portable update nonce');
  const p = target.includes('\\') ? path.win32 : path;
  const work = p.join(p.dirname(target), WORK_PREFIX + nonce);
  const records = p.join(userData, 'portable-updates', nonce);
  return {
    work, records, staged: p.join(work, 'unpacked', 'Werkschaft'),
    backup: p.join(work, 'previous'), helper: p.join(work, 'swap.ps1'),
    log: p.join(records, 'helper.log'),
  };
}

// Every decision about a launched helper is bound to this exact tuple.
// created is a decimal Windows FILETIME string to avoid numeric rounding.
function binding({ nonce, target, outgoing, incoming, work, pid, created }) {
  return { nonce, target, outgoing, incoming, work, pid, created };
}

class PortableError extends Error {
  constructor(reason, details = {}) {
    super(`Portable update failed (${reason})`);
    this.reason = reason;
    this.details = details;
  }
}

module.exports = { OWNED, WORK_PREFIX, NONCE, BOOT_NONCE, attemptPaths, binding, PortableError };
