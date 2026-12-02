'use strict';
// drag.rs port: native drag-out of the file explorer's rows. The pinned
// dashboard page calls `wsDaemonNativeDrag.start(ticket)`; the shell redeems
// the ticket with the daemon itself (`runtime.redeemDrag`, loopback with the
// bearer the page never holds), checks every answered path once more
// (absolute, existing, NUL-free, bounded) and begins an OS drag with
// `webContents.startDrag({ files, icon })`, copy only.
//
// Why a path never comes from the page: the request carries a ticket and
// nothing else. The daemon issued it after its clipboard-copy gate
// (containment, symlinks, denylist) and re-checks the entries when redeemed,
// so a script can only drag what the daemon would have put on the clipboard.
//
// Result shapes (drag-bridge.js): { ok: true } | { ok: false, error } with
// error ∈ bad_ticket | bad_request | busy | drag_unavailable | ticket_refused.
// Electron's startDrag reports no drop outcome, so `not_dropped` is never sent:
// the promise settles once the OS drag has begun (macOS) or ended (Windows).

const nodeFs = require('node:fs');
const nodePath = require('node:path');
const { jsonBytes, isPlainObject, onlyKeys, logger } = require('./bridge-util.cjs');

const MAX_MESSAGE = 160;
// The daemon's cap on one drag's paths (`fsClipboardMax`).
const MAX_PATHS = 500;
const TICKET = /^[0-9a-f]{32}$/;
// The longest a drag may hold the in-flight slot before it is taken over.
const MAX_DRAG_MS = 120000;
const ICON_SIZE = 64;

// The request: a bare ticket string, or { ticket, id? } and nothing else.
// Returns { ticket, id? }, or { error } when the request is refused.
function parseDragRequest(payload) {
  if (typeof payload === 'string') return TICKET.test(payload) ? { ticket: payload } : { error: 'bad_ticket' };
  if (!isPlainObject(payload) || jsonBytes(payload) > MAX_MESSAGE || !onlyKeys(payload, ['ticket', 'id'])) {
    return { error: 'bad_request' };
  }
  if (payload.id !== undefined && (!Number.isSafeInteger(payload.id) || payload.id <= 0)) return { error: 'bad_request' };
  if (typeof payload.ticket !== 'string' || !TICKET.test(payload.ticket)) return { error: 'bad_ticket' };
  return payload.id === undefined ? { ticket: payload.ticket } : { ticket: payload.ticket, id: payload.id };
}

// drag.rs `checked_paths`: at least one, at most MAX_PATHS, each absolute,
// NUL-free and naming an existing entry now; anything else refuses the drag.
function checkedPaths(paths, { fs = nodeFs, path = nodePath } = {}) {
  if (!Array.isArray(paths) || paths.length === 0 || paths.length > MAX_PATHS) return null;
  for (const entry of paths) {
    if (typeof entry !== 'string' || !entry || entry.includes('\0') || !path.isAbsolute(entry)) return null;
    try {
      if (!fs.existsSync(entry)) return null;
    } catch {
      return null;
    }
  }
  return paths.slice();
}

// The single in-flight drag slot. A slot held past MAX_DRAG_MS, or from an
// earlier page generation (`epoch`), is stale and taken over; releasing a
// token that is no longer the holder's frees nothing.
class DragSlot {
  constructor(now = Date.now) {
    this.now = now;
    this.held = null;
    this.next = 1;
  }
  tryAcquire(epoch, at = this.now()) {
    if (this.held && this.held.epoch === epoch && at - this.held.since < MAX_DRAG_MS) return null;
    const token = this.next++;
    this.held = { token, since: at, epoch };
    return token;
  }
  release(token) {
    if (this.held && this.held.token === token) this.held = null;
  }
}

function createDragger({ runtime, nativeImage, app, fs = nodeFs, path = nodePath, now = Date.now, iconPath, log } = {}) {
  const say = logger(log);
  const slot = new DragSlot(now);
  const fallbackIcon = iconPath || nodePath.join(__dirname, '..', 'icons', 'icon.png');

  const usable = (image) => image && !(typeof image.isEmpty === 'function' && image.isEmpty());

  // The drag image: the first file's system icon, else the app icon.
  async function icon(first) {
    if (app && typeof app.getFileIcon === 'function') {
      try {
        const image = await app.getFileIcon(first, { size: 'normal' });
        if (usable(image)) return image;
      } catch {}
    }
    if (nativeImage && typeof nativeImage.createFromPath === 'function') {
      try {
        let image = nativeImage.createFromPath(fallbackIcon);
        if (usable(image) && typeof image.resize === 'function') image = image.resize({ width: ICON_SIZE, height: ICON_SIZE });
        if (usable(image)) return image;
      } catch {}
    }
    return null;
  }

  // Begins a drag from `webContents` (the asking dashboard) in page
  // generation `epoch`.
  async function start(webContents, payload, epoch = 0) {
    const request = parseDragRequest(payload);
    if (request.error) return { ok: false, error: request.error };
    const token = slot.tryAcquire(epoch);
    if (token === null) return { ok: false, error: 'busy' };
    try {
      if (!runtime || typeof runtime.redeemDrag !== 'function' || !webContents || typeof webContents.startDrag !== 'function') {
        return { ok: false, error: 'drag_unavailable' };
      }
      let answered;
      try {
        answered = await runtime.redeemDrag(request.ticket);
      } catch {
        return { ok: false, error: 'ticket_refused' };
      }
      const files = checkedPaths(answered, { fs, path });
      if (!files) return { ok: false, error: 'ticket_refused' };
      const image = await icon(files[0]);
      if (!image) return { ok: false, error: 'drag_unavailable' };
      if (typeof webContents.isDestroyed === 'function' && webContents.isDestroyed()) return { ok: false, error: 'drag_unavailable' };
      webContents.startDrag({ file: files[0], files, icon: image });
      return { ok: true };
    } catch (error) {
      say('Native drag failed: ' + (error && error.message ? error.message : String(error)));
      return { ok: false, error: 'drag_unavailable' };
    } finally {
      slot.release(token);
    }
  }

  return { start, slot };
}

module.exports = { MAX_MESSAGE, MAX_PATHS, MAX_DRAG_MS, TICKET, parseDragRequest, checkedPaths, DragSlot, createDragger };
