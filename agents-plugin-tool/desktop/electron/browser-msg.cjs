'use strict';
// The request messages the dashboard's top frame sends over the browser bridge
// (`ws:browser`, { op, ...fields }): a bounded set of operations on isolated
// browser cards, each naming a card by an id the page chose. A port of the
// Tauri shell's desktop/src/browser/msg.rs: a message that does not match
// exactly (unknown op or field, wrong type, out-of-range number, oversized) is
// dropped whole.

const { MAX_URL } = require('./browser-guard.cjs');

/** The Tauri transport's message prefix; kept so the size limit is the same. */
const PREFIX = 'werkschaft:browser:';
/** The longest request message accepted, in bytes (prefix + JSON). */
const MAX_MESSAGE = 4096;
const MAX_ID = 64;
const MAX_OFFSET = 100000;
const MAX_EXTENT = 20000;
const ID = /^[A-Za-z0-9_-]+$/;

/** Each operation's fields: allowed, and which of them are required. */
const OPS = Object.freeze({
  open: { allowed: ['id', 'url', 'bounds', 'visible'], required: ['id', 'url', 'bounds'] },
  navigate: { allowed: ['id', 'url'], required: ['id', 'url'] },
  setBounds: { allowed: ['id', 'bounds'], required: ['id', 'bounds'] },
  setVisible: { allowed: ['id', 'visible'], required: ['id', 'visible'] },
  goBack: { allowed: ['id'], required: ['id'] },
  goForward: { allowed: ['id'], required: ['id'] },
  reload: { allowed: ['id'], required: ['id'] },
  close: { allowed: ['id'], required: ['id'] },
});

const has = (object, key) => Object.prototype.hasOwnProperty.call(object, key);

function plain(value) {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

/**
 * A card's rectangle in the dashboard page's CSS pixels, from the top-left of
 * its viewport, or null when it is not exactly { x, y, w, h } in range.
 */
function bounds(value) {
  if (!plain(value)) return null;
  const keys = Object.keys(value);
  if (keys.length !== 4 || !['x', 'y', 'w', 'h'].every((k) => has(value, k))) return null;
  const { x, y, w, h } = value;
  if (![x, y, w, h].every((v) => typeof v === 'number' && Number.isFinite(v))) return null;
  if (Math.abs(x) > MAX_OFFSET || Math.abs(y) > MAX_OFFSET) return null;
  if (w < 0 || w > MAX_EXTENT || h < 0 || h > MAX_EXTENT) return null;
  return { x, y, w, h };
}

function validId(id) {
  return typeof id === 'string' && id.length > 0 && id.length <= MAX_ID && ID.test(id);
}

/**
 * Validates one bridge message. Returns `{ request }` — a frozen
 * `{ op, id, url?, bounds?, visible? }` — or `{ reason }` naming why it was
 * dropped. Never throws.
 */
function parseRequest(op, fields) {
  try {
    if (typeof op !== 'string' || !has(OPS, op)) return { reason: 'op' };
    const message = fields === undefined ? {} : fields;
    if (!plain(message)) return { reason: 'shape' };
    let text;
    try {
      text = JSON.stringify({ ...message, op });
    } catch (e) {
      return { reason: 'shape' };
    }
    if (Buffer.byteLength(PREFIX + text, 'utf8') > MAX_MESSAGE) return { reason: 'size' };
    const spec = OPS[op];
    for (const key of Object.keys(message)) {
      if (key === 'op') {
        if (message.op !== op) return { reason: 'op' };
      } else if (!spec.allowed.includes(key)) {
        return { reason: 'field' };
      }
    }
    for (const key of spec.required) {
      if (!has(message, key)) return { reason: 'missing' };
    }
    if (!validId(message.id)) return { reason: 'id' };
    const request = { op, id: message.id };
    if (spec.allowed.includes('url')) {
      if (typeof message.url !== 'string' || Buffer.byteLength(message.url, 'utf8') > MAX_URL) {
        return { reason: 'url' };
      }
      request.url = message.url;
    }
    if (spec.allowed.includes('bounds')) {
      const rect = bounds(message.bounds);
      if (!rect) return { reason: 'bounds' };
      request.bounds = Object.freeze(rect);
    }
    if (spec.allowed.includes('visible')) {
      const visible = has(message, 'visible') ? message.visible : true;
      if (typeof visible !== 'boolean') return { reason: 'visible' };
      request.visible = visible;
    }
    return { request: Object.freeze(request) };
  } catch (e) {
    return { reason: 'shape' };
  }
}

module.exports = { PREFIX, MAX_MESSAGE, MAX_ID, MAX_OFFSET, MAX_EXTENT, OPS, parseRequest };
