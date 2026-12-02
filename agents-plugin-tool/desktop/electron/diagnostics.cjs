'use strict';
// diagnostics.rs: what a failed or fallback daemon start reports. The recovery
// page payload (`window.__werkschaftRecovery`), the fallback notice, Copy
// Diagnostics and the shell log all read this one record. Every free-text
// field is redacted before it is stored.

// The bounded `daemon-start` stderr capture.
const STDERR_TAIL = 16 * 1024;

// Where the last-known-good fallback stands for this start (kebab-case, as
// serde renders LkgState).
const LkgState = Object.freeze({
  NOT_TRIED: 'not-tried', // a daemon was running, or the start failed before selection
  NONE: 'none', // no health-verified stage is recorded
  BLOCKED: 'blocked', // every recorded stage is below daemon-minor-floor, or it is unreadable
  INVALID: 'invalid', // every eligible stage failed its in-place revalidation
  FAILED: 'failed', // the stage launched but did not become healthy
  RUNNING: 'running', // the stage is serving
});

function defaultHome(env = process.env) {
  const home = (env.HOME || '') || env.USERPROFILE || '';
  return home.length > 3 ? home : null;
}

// The structured diagnostic of one start, in the exact field order and
// camelCase names diagnostics.rs serializes (None => null).
function createDiagnostics(reason, { logPath = null, home, platform = process.platform, env } = {}) {
  const homeDir = home === undefined ? defaultHome(env) : home;
  return {
    reason: String(reason),
    variant: null,
    tree: null,
    path: null,
    detail: null,
    bundledVersion: null,
    lkg: LkgState.NOT_TRIED,
    lkgVersion: null,
    minorFloor: null,
    floorBlocked: false,
    exitCode: null,
    stderrTail: null,
    logPath: logPath == null ? null : redactWith(String(logPath), homeDir, platform),
  };
}

// The last `max` bytes of `bytes` as text, starting on a character boundary.
function tail(bytes, max) {
  const buffer = Buffer.isBuffer(bytes) ? bytes : Buffer.from(bytes || '');
  let start = Math.max(0, buffer.length - max);
  while (start < buffer.length && (buffer[start] & 0xc0) === 0x80) start++;
  return buffer.subarray(start).toString('utf8');
}

// Adds a starter's exit code and the redacted tail of its stderr.
function starter(diagnostics, exitCode, stderr, { home, platform = process.platform, env } = {}) {
  const homeDir = home === undefined ? defaultHome(env) : home;
  diagnostics.exitCode = exitCode == null ? null : exitCode;
  const text = tail(stderr, STDERR_TAIL);
  diagnostics.stderrTail = text.trim() ? redactWith(text, homeDir, platform) : null;
  return diagnostics;
}

// The text Copy Diagnostics puts on the clipboard (serde_json pretty).
function report(diagnostics) {
  return JSON.stringify(diagnostics, null, 2);
}

const SECRET_KEYS = ['token', 'secret', 'password', 'cookie', 'bearer', 'auth', 'credential', 'api_key', 'apikey', 'access_key'];

const isAlnum = c => /^[A-Za-z0-9]$/.test(c);
const isHex = c => /^[0-9A-Fa-f]$/.test(c);

function replacePath(text, home, platform) {
  if (platform !== 'win32') return text.split(home).join('~');
  const lower = text.toLowerCase(), needle = home.toLowerCase();
  let out = '', start = 0, found;
  while ((found = lower.indexOf(needle, start)) >= 0) {
    out += text.slice(start, found) + '~';
    start = found + needle.length;
  }
  return out + text.slice(start);
}

function valueEnd(text) {
  const match = /[\s"',};&]/.exec(text);
  return match ? match.index : text.length;
}

// The length of a secret key and its separator at the start of `text`.
function secretKey(text) {
  const lower = text.slice(0, 40).toLowerCase();
  let name = 0;
  while (name < lower.length && /[a-z0-9_-]/.test(lower[name])) name++;
  const key = lower.slice(0, name);
  if (!SECRET_KEYS.some(secret => key.endsWith(secret) || key.startsWith(secret))) return null;
  let separator = 0;
  while (name + separator < lower.length && `"' :=`.includes(lower[name + separator])) separator++;
  const between = lower.slice(name, name + separator);
  const assigned = /[=:]/.test(between) || (key === 'bearer' && between === ' ');
  return assigned ? name + separator : null;
}

// Redacts credentials and the home directory from diagnostic text.
function redactWith(input, home, platform = process.platform) {
  let text = String(input);
  if (home) {
    text = replacePath(text, home, platform);
    const slashed = home.replace(/\\/g, '/');
    if (slashed !== home) text = replacePath(text, slashed, platform);
  }
  let out = '';
  let rest = text;
  while (rest.length) {
    const skip = secretKey(rest);
    if (skip !== null) {
      const key = rest.slice(0, skip), after = rest.slice(skip);
      out += key;
      const last = key[key.length - 1];
      let value;
      if (last === '"' || last === "'") {
        const close = after.indexOf(last);
        value = close >= 0 ? close : after.length;
      } else value = valueEnd(after);
      const scheme = after.slice(0, value).toLowerCase();
      if ((scheme === 'bearer' || scheme === 'basic') && after[value] === ' ') {
        value += 1 + valueEnd(after.slice(value + 1));
      }
      if (value > 0) out += '[REDACTED]';
      rest = after.slice(value);
      continue;
    }
    let hex = 0;
    while (hex < rest.length && isHex(rest[hex])) hex++;
    if (hex >= 32 && !(out.length && isAlnum(out[out.length - 1]))) {
      out += '[REDACTED]';
      rest = rest.slice(hex);
      continue;
    }
    let word = 1;
    if (isAlnum(rest[0])) {
      while (word < rest.length && isAlnum(rest[word])) word++;
    } else if (rest.codePointAt(0) > 0xffff) word = 2;
    out += rest.slice(0, word);
    rest = rest.slice(word);
  }
  return out;
}

function redact(text, { env = process.env, platform = process.platform } = {}) {
  return redactWith(text, defaultHome(env), platform);
}

module.exports = { STDERR_TAIL, LkgState, createDiagnostics, starter, report, tail, redact, redactWith, defaultHome };
