'use strict';
// daemon.rs version_core / version_text: the numeric core of a daemon version.

const MAX_SAFE = 2 ** 53 - 1;

// 'v' prefix allowed; an optional non-empty `-suffix` of [A-Za-z0-9.-];
// exactly three digit-only parts, each a safe integer. Anything else is null.
function versionCore(version) {
  if (typeof version !== 'string') return null;
  let text = version.startsWith('v') ? version.slice(1) : version;
  const plus = text.indexOf('+');
  if (plus >= 0) {
    if (!/^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*$/.test(text.slice(plus + 1))) return null;
    text = text.slice(0, plus);
  }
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

// A version for SemVer 2.0 precedence: { core, prerelease: [identifier] }, or
// null. Accepts everything versionCore accepts, plus `+build` metadata of
// [A-Za-z0-9.-], which precedence ignores.
function parseVersion(version) {
  if (typeof version !== 'string') return null;
  if (!/^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*))?(?:\+([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*))?$/.test(version)) return null;
  let text = version;
  const plus = text.indexOf('+');
  if (plus >= 0) {
    if (!/^[A-Za-z0-9.-]+$/.test(text.slice(plus + 1))) return null;
    text = text.slice(0, plus);
  }
  const core = versionCore(text);
  if (!core) return null;
  const bare = text.startsWith('v') ? text.slice(1) : text;
  const dash = bare.indexOf('-');
  const prerelease = dash >= 0 ? bare.slice(dash + 1).split('.') : [];
  if (prerelease.some(id => /^0[0-9]+$/.test(id))) return null;
  return { core, prerelease };
}

const NUMERIC = /^[0-9]+$/;

// Numeric identifiers compare by value at any length (no safe-integer limit).
function compareNumeric(a, b) {
  const x = a.replace(/^0+(?=.)/, ''), y = b.replace(/^0+(?=.)/, '');
  if (x.length !== y.length) return x.length < y.length ? -1 : 1;
  return x === y ? 0 : x < y ? -1 : 1;
}

// semver.org §11 for two prerelease identifier lists (both non-empty).
function comparePrerelease(a, b) {
  for (let index = 0; index < Math.min(a.length, b.length); index++) {
    const x = a[index], y = b[index];
    const xn = NUMERIC.test(x), yn = NUMERIC.test(y);
    let order;
    if (xn && yn) order = compareNumeric(x, y);
    else if (xn !== yn) order = xn ? -1 : 1; // numeric < alphanumeric
    else order = x === y ? 0 : x < y ? -1 : 1; // ASCII lexical
    if (order) return order;
  }
  return a.length === b.length ? 0 : a.length < b.length ? -1 : 1;
}

const parsed = value => (value && typeof value === 'object' && Array.isArray(value.core) && Array.isArray(value.prerelease)
  ? value : parseVersion(value));

// SemVer 2.0 precedence of two versions (strings, or parseVersion results):
// -1, 0 or 1; null when either does not parse. Cores compare numerically; on
// equal cores a release outranks any prerelease; build metadata is ignored.
// The Go runtime fetch (internal/wsruntimeupdate) applies the same rule.
function comparePrecedence(a, b) {
  const x = parsed(a), y = parsed(b);
  if (!x || !y) return null;
  const core = compareCore(x.core, y.core);
  if (core) return core;
  if (!x.prerelease.length || !y.prerelease.length) {
    return x.prerelease.length === y.prerelease.length ? 0 : x.prerelease.length ? -1 : 1;
  }
  return comparePrerelease(x.prerelease, y.prerelease);
}

module.exports = { versionCore, versionText, compareCore, sameCore, parseVersion, comparePrecedence };
