'use strict';
// capture.rs port: native viewport screenshot of the pinned dashboard. The
// page calls `wsDaemonNativeCapture.capture()`; the shell captures the live
// dashboard surface (webContents.capturePage) as PNG and answers the exact
// result shape capture-bridge.js resolved with:
//   { ok: true, png_base64 } | { ok: false, error }
// error ∈ busy | screenshot_unavailable | payload_too_large | bad_request.

const { jsonBytes, isPlainObject, onlyKeys, logger } = require('./bridge-util.cjs');

// The longest request accepted, in bytes of its JSON form.
const MAX_MESSAGE = 256;
// The daemon's /api/daemon/bridge-reply cap (8 MiB).
const MAX_PNG_BYTES = 8 << 20;
const PNG_MAGIC = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const COORD_MAX = 16384;

// The request: nothing, {}, or { id?, rect? }. `id` is the page-side request
// id the Tauri bridge carried (positive integer); `rect` an optional region
// { x, y, width, height } in page CSS px, scaled to view DIP by shell zoom.
// Anything else is refused (null).
function parseCaptureRequest(payload) {
  if (payload === undefined || payload === null) return {};
  if (!isPlainObject(payload) || !onlyKeys(payload, ['id', 'rect']) || jsonBytes(payload) > MAX_MESSAGE) return null;
  const out = {};
  if (payload.id !== undefined) {
    if (!Number.isSafeInteger(payload.id) || payload.id <= 0) return null;
    out.id = payload.id;
  }
  if (payload.rect !== undefined) {
    const rect = payload.rect;
    if (!onlyKeys(rect, ['x', 'y', 'width', 'height'])) return null;
    const value = (key, min) => (Number.isFinite(rect[key]) && rect[key] >= min && rect[key] <= COORD_MAX ? Math.round(rect[key]) : null);
    const r = { x: value('x', 0), y: value('y', 0), width: value('width', 1), height: value('height', 1) };
    if (Object.values(r).some((v) => v === null)) return null;
    out.rect = r;
  }
  return out;
}

// capture.rs `encode_png_result`: PNG magic and the 8 MiB cap, then base64.
function encodePngResult(png) {
  if (!Buffer.isBuffer(png)) return { ok: false, error: 'screenshot_unavailable' };
  if (png.length > MAX_PNG_BYTES) return { ok: false, error: 'payload_too_large' };
  if (png.length < PNG_MAGIC.length || !png.subarray(0, PNG_MAGIC.length).equals(PNG_MAGIC)) {
    return { ok: false, error: 'screenshot_unavailable' };
  }
  return { ok: true, png_base64: png.toString('base64') };
}

function captureRect(rect, webContents) {
  let zoom = 1;
  try {
    const value = webContents && typeof webContents.getZoomFactor === 'function'
      ? webContents.getZoomFactor()
      : 1;
    if (Number.isFinite(value) && value > 0) zoom = value;
  } catch {}
  const x = Math.floor(rect.x * zoom);
  const y = Math.floor(rect.y * zoom);
  return {
    x,
    y,
    width: Math.ceil((rect.x + rect.width) * zoom) - x,
    height: Math.ceil((rect.y + rect.height) * zoom) - y,
  };
}

function createCapturer({ log } = {}) {
  const say = logger(log);
  let inFlight = false;

  // Captures `webContents` (the asking dashboard's own surface).
  async function capture(webContents, payload) {
    const request = parseCaptureRequest(payload);
    if (!request) return { ok: false, error: 'bad_request' };
    if (inFlight) return { ok: false, error: 'busy' };
    inFlight = true;
    try {
      if (!webContents || typeof webContents.capturePage !== 'function') return { ok: false, error: 'screenshot_unavailable' };
      const image = request.rect
        ? await webContents.capturePage(captureRect(request.rect, webContents))
        : await webContents.capturePage();
      if (!image || (typeof image.isEmpty === 'function' && image.isEmpty())) return { ok: false, error: 'screenshot_unavailable' };
      return encodePngResult(image.toPNG());
    } catch (error) {
      say('Native capture failed: ' + (error && error.message ? error.message : String(error)));
      return { ok: false, error: 'screenshot_unavailable' };
    } finally {
      inFlight = false;
    }
  }

  return { capture, busy: () => inFlight };
}

module.exports = { MAX_MESSAGE, MAX_PNG_BYTES, PNG_MAGIC, parseCaptureRequest, encodePngResult, createCapturer };
