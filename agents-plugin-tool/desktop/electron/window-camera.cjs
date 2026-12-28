'use strict';
// One short-lived generation. The renderer owns the review and its crops,
// the host owns target identity, keyboard input and the native readbacks: one
// of the target, and for the main window one of each browser card above it.
const { randomUUID } = require('node:crypto');
const { DASHBOARD } = require('./ipc-channels.cjs');
const { currentUrl, isDashboardUrl, logger, onlyKeys, pinOrigin, safeSend } = require('./bridge-util.cjs');
const { PNG_MAGIC } = require('./capture.cjs');
const { translate } = require('./i18n.cjs');
const { awaitCards, composeCards } = require('./window-camera-cards.cjs');

const COLLECT_MS = 750;
const ARM_MS = 120000;
const CAPTURE_MS = 2500; // finish before the shell restores chrome at 4 s
const COMPOSE_MS = 1500; // of CAPTURE_MS, kept free of card waits to draw and encode
const MAX_EDGE = 16384;
const MAX_PIXELS = 32 * 1024 * 1024;
const MAX_PNG = 64 * 1024 * 1024;
const MAX_SNAPSHOT = 2 * 1024 * 1024;
const MAX_COPY_PNG = 10 * 1024 * 1024; // frontend CAPTURE_IMAGE_MAX_BYTES
const MAX_COPY_TEXT = 64 * 1024;

// Logical Latin letters win over hardware positions on remapped layouts.
// Keep the physical fallback for IME and unavailable logical keys.
function letter(input, ch) {
  const latin = typeof input.key === 'string' && /^[a-z]$/i.test(input.key);
  return latin ? input.key.toLowerCase() === ch : input.code === 'Key' + ch.toUpperCase();
}

function shortcut(input, platform) {
  if (input?.type !== 'keyDown' || input.isAutoRepeat || input.isComposing || input.alt) return null;
  if (input.key === 'Escape' && !input.control && !input.meta && !input.shift) return 'cancel';
  if (!input.shift || !letter(input, 'a')) return null;
  if (input.control && !input.meta || platform === 'darwin' && input.meta && !input.control) return 'freeze';
  return null;
}

// Review-stage copy chords: Cmd+C on macOS, Ctrl+C elsewhere; Shift drops text.
function copyShortcut(input, platform) {
  if (input?.type !== 'keyDown' || input.isAutoRepeat || input.isComposing || input.alt || !letter(input, 'c')) return null;
  const chord = platform === 'darwin' ? input.meta && !input.control : input.control && !input.meta;
  if (!chord) return null;
  return input.shift ? 'image-only' : 'bundle';
}

function geometry(win, screen) {
  const bounds = win.getContentBounds();
  const { width, height } = bounds;
  const zoom = win.webContents.getZoomFactor();
  const scale = screen.getDisplayMatching(bounds).scaleFactor;
  if (![width, height, zoom, scale].every(v => Number.isFinite(v) && v > 0) ||
      Math.max(width, height) * Math.max(scale, 1 / zoom) > MAX_EDGE ||
      width * height * scale * scale > MAX_PIXELS) return null;
  return { width, height, zoom, scale };
}

// Signature plus the leading IHDR chunk: { width, height } or null.
function pngSize(png) {
  if (!Buffer.isBuffer(png) || png.length < 33 || !png.subarray(0, 8).equals(PNG_MAGIC) ||
      png.readUInt32BE(8) !== 13 || png.toString('ascii', 12, 16) !== 'IHDR') return null;
  const width = png.readUInt32BE(16), height = png.readUInt32BE(20);
  return width > 0 && height > 0 ? { width, height } : null;
}

const withinPixels = ({ width, height }) => width <= MAX_EDGE && height <= MAX_EDGE && width * height <= MAX_PIXELS;

function validPng(png, g) {
  const size = Buffer.isBuffer(png) && png.length <= MAX_PNG ? pngSize(png) : null;
  // Electron rounds fractional display scales at the DIP boundary.
  return !!size && withinPixels(size) &&
    Math.abs(size.width - g.width * g.scale) <= 1 && Math.abs(size.height - g.height * g.scale) <= 1;
}

// A copy PNG is a renderer crop with annotations, so it has no fixed
// geometry: only the shape and absolute bounds apply. Buffer or error code.
function copyPng(value) {
  let png;
  if (value instanceof Uint8Array) png = Buffer.from(value.buffer, value.byteOffset, value.byteLength);
  else if (value instanceof ArrayBuffer) png = Buffer.from(value);
  else return 'invalid-png';
  const size = pngSize(png);
  if (!size) return 'invalid-png';
  return png.length <= MAX_COPY_PNG && withinPixels(size) ? png : 'too-large';
}

function copyText(text) {
  return text === undefined || typeof text === 'string' && text.length <= MAX_COPY_TEXT &&
    Buffer.byteLength(text, 'utf8') <= MAX_COPY_TEXT && !text.includes('\u0000');
}

function rect(value) {
  return onlyKeys(value, ['x', 'y', 'width', 'height']) &&
    [value.x, value.y, value.width, value.height].every(Number.isFinite) &&
    value.width >= 0 && value.height >= 0;
}

function boundedText(value, max) {
  return typeof value === 'string' && value.length <= max * 2 && Array.from(value).length <= max;
}
const URL_TEXT = /(?:[a-z][a-z0-9+.-]*:\/\/|\b(?:blob|data|mailto):)/i;

// The untrusted half crosses IPC as bounded JSON. Drop malformed context
// rather than passing arbitrary fields (attributes, URLs, values) to review.
function snapshotOf(json, viewport) {
  if (typeof json !== 'string' || json.length > MAX_SNAPSHOT || Buffer.byteLength(json) > MAX_SNAPSHOT) return null;
  let value;
  try { value = JSON.parse(json); } catch { return null; }
  if (!onlyKeys(value, ['viewport', 'nodes', 'partial', 'truncated']) ||
      !onlyKeys(value.viewport, ['width', 'height']) || value.viewport.width !== viewport.width ||
      value.viewport.height !== viewport.height || typeof value.partial !== 'boolean' ||
      typeof value.truncated !== 'boolean' || !Array.isArray(value.nodes) || value.nodes.length > 1500) return null;
  const ids = new Set();
  for (const n of value.nodes) {
    if (!onlyKeys(n, ['id', 'parent', 'segment', 'text', 'rect', 'textRect', 'rank']) ||
        !Number.isSafeInteger(n.id) || ids.has(n.id) || !(n.parent === null || ids.has(n.parent)) ||
        !Number.isFinite(n.rank) || !boundedText(n.segment, 120) || URL_TEXT.test(n.segment) || !rect(n.rect) ||
        (n.text !== undefined && !boundedText(n.text, 200)) || (n.textRect !== undefined && !rect(n.textRect))) return null;
    if (n.text && URL_TEXT.test(n.text)) {
      delete n.text;
      delete n.textRect;
      value.partial = true;
    }
    ids.add(n.id);
  }
  return value;
}

function createWindowCamera({
  mainWindow, getWindows, getCards, isTracked, pinned, platform, screen, clipboard, nativeImage, ClipboardItem,
  log, locale,
  timers = { setTimeout, clearTimeout }, now = timers.now || (() => performance.now()),
}) {
  const say = logger(log);
  const documents = new WeakMap();
  const shortcuts = new Map();
  let active = null;

  function trusted(sender, frame, origin = pinOrigin(pinned())) {
    try {
      if (!frame || frame.detached || frame.parent || sender.isDestroyed() || frame !== sender.mainFrame ||
          !isTracked({ sender, senderFrame: frame })) return false;
      if (!origin || frame.origin !== origin || !isDashboardUrl(frame.url, origin) || currentUrl(sender) !== frame.url) return false;
      const url = new URL(frame.url);
      return !url.searchParams.has('login') &&
        /^(?:\/|\/s\/[a-z0-9]{1,64}|\/w\/.+|\/insights|\/settings|\/companion\/studio)$/.test(url.pathname);
    } catch { return false; }
  }

  function listenShortcut(wc) {
    if (shortcuts.has(wc)) return;
    const onInput = (event, key) => idleShortcut(wc, event, key);
    const off = () => {
      if (!shortcuts.delete(wc)) return;
      try { wc.removeListener('before-input-event', onInput); } catch {}
      try { wc.removeListener('destroyed', off); } catch {}
    };
    wc.on('before-input-event', onInput);
    wc.once('destroyed', off);
    shortcuts.set(wc, off);
  }

  function ready(event) {
    const wc = event.sender, frame = event.senderFrame;
    if (!trusted(wc, frame) || documents.get(wc) === frame) return;
    documents.set(wc, frame);
    // Even a same-origin reload may reuse a WebFrameMain.
    wc.once('did-navigate', () => documents.delete(wc));
    listenShortcut(wc);
  }

  function eligible(win) {
    try {
      if (!win || win.isDestroyed() || !win.isVisible() || win.isMinimized()) return false;
      const wc = win.webContents;
      return trusted(wc, documents.get(wc)) && !wc.isLoadingMainFrame();
    } catch { return false; }
  }

  function senderIs(event, win) {
    return !!win && event.sender === win.webContents && event.senderFrame === documents.get(event.sender) &&
      trusted(event.sender, event.senderFrame);
  }

  function targets() {
    return getWindows().filter(eligible).slice(0, 32);
  }

  function list(event) {
    const main = mainWindow();
    if (!senderIs(event, main) || !eligible(main)) return [];
    return targets().map(win => {
      const studio = new URL(win.webContents.mainFrame.url).pathname === '/companion/studio';
      return {
        id: win.id, source: win === main ? 'main' : 'secondary',
        label: win === main ? 'Werkschaft' : (studio ? 'Rig Studio #' : 'Werkschaft #') + win.id,
      };
    });
  }

  function end(s, reason, type = 'cancelled') {
    if (!s || s !== active) return;
    active = null;
    timers.clearTimeout(s.timer);
    timers.clearTimeout(s.captureTimer);
    s.settle?.(null);
    for (const off of s.cleanup) off();
    if (s.cards) s.cards.suppressForCamera(false);
    // Runtime loss clears the live pin first. Revoke the old review only
    // on its original shell document, never forward pixels on this path.
    if (reason && documents.get(s.owner) === s.receiver && trusted(s.owner, s.receiver, s.origin)) {
      safeSend(s.receiver, DASHBOARD.CAMERA_EVENT, { type, id: s.id, reason });
    }
  }

  const invalidate = () => end(active, 'invalidated');

  function dispose() {
    for (const off of [...shortcuts.values()]) off();
  }

  function cancel(event, id) {
    if (active && active.id === id && senderIs(event, mainWindow())) end(active);
  }

  function valid(s) {
    if (s !== active) return false;
    try {
      const g = geometry(s.target, screen);
      if (g && Object.keys(g).every(key => s.geometry[key] === g[key]) &&
          s.main === mainWindow() && getWindows().includes(s.target) &&
          eligible(s.main) && eligible(s.target) && s.owner.mainFrame === s.receiver &&
          s.wc.mainFrame === s.frame && s.origin === pinOrigin(pinned())) return true;
    } catch {}
    end(s, 'invalidated');
    return false;
  }

  function watch(s, emitter, name, fn) {
    emitter.on(name, fn);
    s.cleanup.push(() => emitter.removeListener(name, fn));
  }

  function begin(event, request, instant) {
    if (instant && active && active.stage !== 'armed') return null;
    const main = mainWindow();
    if (!onlyKeys(request, ['id', 'target']) || typeof request.id !== 'string' ||
        !/^[a-zA-Z0-9_-]{1,128}$/.test(request.id) || !Number.isSafeInteger(request.target) ||
        !senderIs(event, main) || !eligible(main)) return null;
    const target = targets().find(win => win.id === request.target);
    if (!target) return null;
    const wc = target.webContents;
    const s = { main, target, wc, owner: event.sender, receiver: event.senderFrame, frame: wc.mainFrame,
      origin: pinOrigin(pinned()), id: request.id, stage: 'armed', cleanup: [] };
    try {
      s.geometry = geometry(target, screen);
      if (!s.geometry) return null;
      end(active, active?.id === s.id ? null : 'superseded');
      active = s;
      const stop = () => end(s, 'invalidated');
      for (const win of new Set([main, target])) {
        for (const name of ['close', 'closed', 'hide', 'minimize']) watch(s, win, name, stop);
        for (const name of ['destroyed', 'render-process-gone']) watch(s, win.webContents, name, stop);
        watch(s, win.webContents, 'did-start-navigation', (details, _url, _same, isMain) => {
          if ((details.isMainFrame ?? isMain) || (win === target && s.stage === 'collecting')) stop();
        });
      }
      watch(s, target, 'resize', stop);
      watch(s, target, 'move', () => valid(s));
      watch(s, wc, 'zoom-changed', stop);
      watch(s, screen, 'display-metrics-changed', () => valid(s));
      watch(s, wc, 'before-input-event', (e, key) => input(s, e, key));
      return s;
    } catch {
      end(s);
      return null;
    }
  }

  function arm(event, request) {
    const s = begin(event, request, false);
    if (!s) return false;
    try {
      s.timer = timers.setTimeout(() => end(s, 'timeout'), ARM_MS);
      s.target.focus();
      s.wc.focus();
      return active === s;
    } catch {
      end(s);
      return false;
    }
  }

  function capture(event, request) {
    const s = begin(event, request, true);
    if (!s) return false;
    try {
      collect(s);
      return active === s && s.stage === 'collecting';
    } catch {
      end(s);
      return false;
    }
  }

  function idleShortcut(wc, event, key) {
    if (active || shortcut(key, platform) !== 'freeze') return;
    let receiver, target;
    try {
      const main = mainWindow();
      const win = getWindows().find(w => w && w.webContents === wc);
      if (!wc || !eligible(main) || !eligible(win) || wc.isDevToolsFocused()) return;
      receiver = documents.get(main.webContents);
      if (!trusted(main.webContents, receiver)) return;
      target = win.id;
    } catch { return; }
    event.preventDefault();
    safeSend(receiver, DASHBOARD.CAMERA_EVENT, { type: 'shortcut', target });
  }

  function cardInput(dashboard, event, key) {
    if (!active) return idleShortcut(dashboard, event, key);
    if (active.wc === dashboard && active.main === active.target) input(active, event, key);
  }

  function collect(s) {
    s.stage = 'collecting';
    s.token = randomUUID();
    s.deadline = now() + COLLECT_MS;
    timers.clearTimeout(s.timer);
    s.metadata = new Promise(resolve => { s.settle = resolve; });
    s.timer = timers.setTimeout(() => {
      s.settle(null);
      // Only a secondary can fall back to native geometry without a
      // confirmation. The main shell might still be painting its controls.
      if (!s.viewport) {
        if (s.main === s.target) end(s, 'chrome', 'failed');
        else freeze(s);
      }
    }, COLLECT_MS);
    if (!safeSend(s.frame, DASHBOARD.CAMERA_COLLECT, { id: s.id, token: s.token })) end(s, 'collect', 'failed');
  }

  // Registered on the owner (the shell holding the overlay), not the target:
  // preventDefault keeps the chord from the macOS Edit menu and Chromium's
  // Ctrl+Shift+C inspector. end() drains it with the rest of s.cleanup.
  function reviewInput(s, event, key) {
    if (s.stage !== 'review') return;
    const mode = copyShortcut(key, platform);
    if (!mode || !valid(s) || s.owner.isDevToolsFocused()) return;
    event.preventDefault();
    safeSend(s.receiver, DASHBOARD.CAMERA_EVENT, { type: 'copy', id: s.id, mode });
  }

  // Only the reviewing shell document may write, and only while it reviews.
  // Electron 45's main clipboard is the async ClipboardItem API: write()
  // takes an item array and rejects (never throws) on a malformed request.
  async function copy(event, payload) {
    const s = active;
    if (!clipboard || !nativeImage || !ClipboardItem || s?.stage !== 'review' || event.sender !== s.owner ||
        event.senderFrame !== s.receiver || !senderIs(event, mainWindow()) || !valid(s)) {
      return { ok: false, code: 'unavailable' };
    }
    if (!onlyKeys(payload, ['png', 'text'])) return { ok: false, code: 'invalid-png' };
    const png = copyPng(payload.png);
    if (typeof png === 'string') return { ok: false, code: png };
    const { text } = payload;
    if (!copyText(text)) return { ok: false, code: 'invalid-text' };
    let image;
    try { image = nativeImage.createFromBuffer(png); } catch { return { ok: false, code: 'invalid-png' }; }
    // An undecodable PNG write resolves without changing the clipboard, so
    // the decode check is the only guard against a silent no-op.
    if (!image || image.isEmpty()) return { ok: false, code: 'invalid-png' };
    try {
      // Image-only must not carry an empty text/plain slot.
      const record = { 'image/png': new Blob([png], { type: 'image/png' }) };
      if (text !== undefined) record['text/plain'] = text;
      await clipboard.write([new ClipboardItem(record)]);
    } catch { return { ok: false, code: 'write-failed' }; }
    return { ok: true };
  }

  function input(s, event, key) {
    if (s.stage === 'review') return;
    const action = shortcut(key, platform);
    if (!action || (action === 'freeze' && s.stage !== 'armed') || !valid(s) || s.wc.isDevToolsFocused()) return;
    event.preventDefault();
    if (action === 'cancel') return end(s, 'escape');
    collect(s);
  }

  function collecting(event, payload) {
    const s = active;
    if (s?.stage !== 'collecting' || payload?.id !== s.id || payload.token !== s.token ||
        event.sender !== s.wc || event.senderFrame !== s.frame || !trusted(s.wc, s.frame) || now() >= s.deadline) return null;
    return s;
  }

  function prepared(event, payload) {
    const s = collecting(event, payload);
    if (!s || s.captureTimer !== undefined) return;
    const { width, height, density } = payload;
    const g = s.geometry;
    if (![width, height].every(n => Number.isSafeInteger(n) && n > 0 && n <= MAX_EDGE) ||
        !Number.isFinite(density) || Math.abs(density - g.scale * g.zoom) > 0.001 ||
        Math.abs(width - g.width / g.zoom) > 1 || Math.abs(height - g.height / g.zoom) > 1) {
      return end(s, 'geometry', 'failed');
    }
    s.viewport = { width, height };
    freeze(s);
  }

  function result(event, payload) {
    const s = collecting(event, payload);
    if (!s) return;
    const json = payload.snapshot;
    s.settle(typeof json === 'string' && json.length <= MAX_SNAPSHOT ? json : null);
  }

  async function freeze(s) {
    if (s.stage !== 'collecting' || !valid(s)) return;
    const { width, height, zoom } = s.geometry;
    const viewport = s.viewport || { width: Math.round(width / zoom), height: Math.round(height / zoom) };
    const captureDeadline = Math.min(s.deadline, now()) + CAPTURE_MS;
    const remaining = captureDeadline - now();
    if (remaining <= 0) return end(s, 'timeout', 'failed');
    s.captureTimer = timers.setTimeout(() => end(s, 'timeout', 'failed'), remaining);
    try {
      // Start every readback as soon as controls are hidden. A slow frame can
      // delay review, but cannot change pixels already captured. Only the main
      // window hosts cards, and a stuck one gives up before the frame does.
      const cards = s.target === s.main && getCards?.()?.captureForCamera() || [];
      const pictures = cards.length ? awaitCards(cards, Math.max(0, remaining - COMPOSE_MS), timers) : null;
      if (pictures) s.cleanup.push(pictures.stop);
      const [image, json, images] = await Promise.all([s.wc.capturePage(), s.metadata, pictures?.done]);
      if (!valid(s)) return;
      if (now() >= captureDeadline) return end(s, 'timeout', 'failed');
      const composed = pictures ? composeCards({
        image, cards, images, scale: s.geometry.scale, nativeImage, withinPixels,
        label: translate(locale, 'camera.cardUnavailable'), log: say,
      }) : { png: image.toPNG(), stills: [] };
      if (!composed || !validPng(composed.png, s.geometry)) return end(s, 'pixels', 'failed');
      if (pictures && now() >= captureDeadline) return end(s, 'timeout', 'failed');
      const { png, stills } = composed;
      const frame = {
        id: s.id, target: s.target.id, source: s.target === s.main ? 'main' : 'secondary',
        viewport, png_base64: png.toString('base64'), snapshot: s.viewport ? snapshotOf(json, viewport) : null,
      };
      delete s.metadata;
      delete s.settle;
      timers.clearTimeout(s.timer);
      timers.clearTimeout(s.captureTimer);
      s.stage = 'review';
      if (!s.reviewKeys) {
        s.reviewKeys = true;
        watch(s, s.owner, 'before-input-event', (e, key) => reviewInput(s, e, key));
      }
      // The slots show these pictures while the views are hidden for review.
      cards.forEach((card, i) => card.publish(stills[i]));
      s.cards = getCards?.();
      if (s.cards && !s.cards.suppressForCamera(true)) return end(s, 'cards', 'failed');
      s.main.focus();
      s.owner.focus();
      if (valid(s) && !safeSend(s.receiver, DASHBOARD.CAMERA_EVENT, { type: 'frozen', frame })) end(s);
    } catch {
      end(s, 'capture', 'failed');
    }
  }

  return { list, arm, capture, cancel, copy, ready, prepared, result, cardInput, invalidate, dispose };
}

module.exports = { createWindowCamera };
