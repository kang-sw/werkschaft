'use strict';
// Small helpers the native bridges share: the dashboard-origin test of
// navigation.rs (`destination(url, pin) == Dashboard`), bounded payload checks
// and fire-and-forget sends that never throw into Electron's event loop.

// navigation.rs `classify` reduced to the one answer the bridges need: is
// `url` a page of the pinned dashboard origin? Credentials in the URL, any
// scheme but http(s) (blob:, data:, file:, about:) and a missing pin all say no.
function isDashboardUrl(url, pinned) {
  const pin = pinOrigin(pinned);
  if (!pin) return false;
  let parsed;
  try {
    parsed = url instanceof URL ? url : new URL(String(url));
  } catch {
    return false;
  }
  if (parsed.username || parsed.password) return false;
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return false;
  if (!parsed.hostname) return false;
  return parsed.origin === pin;
}

// The origin of a pin given as a URL string, an origin string, a URL or a
// RuntimeManager pin object ({ url, origin }).
function pinOrigin(pinned) {
  if (!pinned) return null;
  const raw = typeof pinned === 'object' && !(pinned instanceof URL)
    ? (pinned.origin || pinned.url)
    : pinned;
  if (!raw) return null;
  try {
    const parsed = new URL(String(raw));
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    return parsed.origin;
  } catch {
    return null;
  }
}

// The byte length of a payload as JSON text, the unit the Rust bridges capped
// their messages in. Infinity for anything JSON cannot carry.
function jsonBytes(value) {
  try {
    const text = JSON.stringify(value);
    return text === undefined ? Infinity : Buffer.byteLength(text, 'utf8');
  } catch {
    return Infinity;
  }
}

const isPlainObject = (value) =>
  value !== null && typeof value === 'object' && !Array.isArray(value) &&
  (Object.getPrototypeOf(value) === Object.prototype || Object.getPrototypeOf(value) === null);

// True when `value` is a plain object whose keys all appear in `allowed`
// (serde's deny_unknown_fields).
function onlyKeys(value, allowed) {
  return isPlainObject(value) && Object.keys(value).every((key) => allowed.includes(key));
}

// Sends to a renderer without ever throwing: a destroyed webContents (window
// closed meanwhile) simply gets nothing.
function safeSend(webContents, channel, payload) {
  try {
    if (!webContents || (typeof webContents.isDestroyed === 'function' && webContents.isDestroyed())) return false;
    webContents.send(channel, payload);
    return true;
  } catch {
    return false;
  }
}

function currentUrl(webContents) {
  try {
    if (!webContents || (typeof webContents.isDestroyed === 'function' && webContents.isDestroyed())) return '';
    return String(webContents.getURL() || '');
  } catch {
    return '';
  }
}

const logger = (log) => {
  if (typeof log === 'function') return log;
  if (log && typeof log.info === 'function') return (...args) => log.info(...args);
  if (log && typeof log.log === 'function') return (...args) => log.log(...args);
  return () => {};
};

module.exports = { isDashboardUrl, pinOrigin, jsonBytes, isPlainObject, onlyKeys, safeSend, currentUrl, logger };
