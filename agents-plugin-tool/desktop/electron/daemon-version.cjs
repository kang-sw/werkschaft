'use strict';
// daemon.rs version_core / version_text: the numeric core of a daemon version.

const MAX_SAFE = 2 ** 53 - 1;

// 'v' prefix allowed; an optional non-empty `-suffix` of [A-Za-z0-9.-];
// exactly three digit-only parts, each a safe integer. Anything else is null.
function versionCore(version) {
  if (typeof version !== 'string') return null;
  let text = version.startsWith('v') ? version.slice(1) : version;
  const dash = text.indexOf('-');
  if (dash >= 0) {
    const suffix = text.slice(dash + 1);
    if (!suffix || !/^[A-Za-z0-9.-]+$/.test(suffix)) return null;
    text = text.slice(0, dash);
  }
  const parts = text.split('.');
  if (parts.length !== 3) return null;
  const core = [];
  for (const part of parts) {
    if (!/^[0-9]+$/.test(part)) return null;
    const number = Number(part);
    if (!Number.isSafeInteger(number) || number > MAX_SAFE) return null;
    core.push(number);
  }
  return core;
}

function versionText(core) {
  return `${core[0]}.${core[1]}.${core[2]}`;
}

// Lexicographic compare of two cores: -1, 0 or 1.
function compareCore(a, b) {
  for (let index = 0; index < 3; index++) {
    if (a[index] !== b[index]) return a[index] < b[index] ? -1 : 1;
  }
  return 0;
}

function sameCore(a, b) {
  return !!a && !!b && compareCore(a, b) === 0;
}

module.exports = { versionCore, versionText, compareCore, sameCore };
