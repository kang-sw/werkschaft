'use strict';
// downloads.rs port: downloads from the pinned dashboard origin, saved to the
// user's Downloads folder. A request from any other origin is refused (the
// navigation boundary), an accepted one gets a sanitized, never-overwriting
// path, and its end is announced natively.
//
// Electron hands every download its own DownloadItem whose 'done' event
// names it, so the Rust ledger's ambiguous-URL bookkeeping is unnecessary:
// each item reserves one path and releases exactly that one when it ends.
// The HOLD expiry stays as a backstop against an item that never reports.

const nodeFs = require('node:fs');
const nodePath = require('node:path');
const { isDashboardUrl, logger } = require('./bridge-util.cjs');
const { createNotifier } = require('./notify.cjs');

const FALLBACK_NAME = 'download';
// The longest file name kept, in UTF-8 bytes; filesystems allow 255.
const NAME_MAX = 200;
// How long a reservation is held without its completion arriving.
const HOLD_MS = 600 * 1000;
// The most " (n)" suffixes tried before the download is refused.
const SUFFIX_MAX = 100;
const EXT_MAX = 16;

const bytes = (text) => Buffer.byteLength(text, 'utf8');
// Rust `char::is_control` (Cc) plus the characters Windows forbids.
const FORBIDDEN = /[\u0000-\u001F\u007F-\u009F<>:"|?*]/gu;

// downloads.rs `accepts`: the pinned dashboard origin only.
function accepts(url, pinned) {
  return isDashboardUrl(url, pinned);
}

// Windows device names, judged by the name up to its first dot.
function isReservedDevice(stem) {
  const upper = stem.replace(/\s+$/u, '').toUpperCase();
  return ['CON', 'PRN', 'AUX', 'NUL'].includes(upper) || /^(COM|LPT)[1-9]$/.test(upper);
}

// Splits at the last dot (not a leading one); an extension longer than
// EXT_MAX bytes counts as none, and ".tar.X" stays together.
function splitExtension(name) {
  const dot = name.lastIndexOf('.');
  if (dot <= 0) return [name, ''];
  const stem = name.slice(0, dot);
  const ext = name.slice(dot);
  if (bytes(ext) > EXT_MAX) return [name, ''];
  if (stem.toLowerCase().endsWith('.tar')) {
    const base = stem.slice(0, stem.length - 4);
    if (base) return [base, name.slice(base.length)];
  }
  return [stem, ext];
}

// `stem` + `tail` within `limit` bytes, cutting the stem by code point.
function clip(stem, tail, limit) {
  let room = Math.max(0, limit - bytes(tail));
  let out = '';
  for (const ch of stem) {
    const size = bytes(ch);
    if (size > room) break;
    room -= size;
    out += ch;
  }
  return out + tail;
}

// Reduces `name` to one path component safe on macOS and Windows, or null
// when nothing usable is left.
function sanitize(name) {
  if (typeof name !== 'string') return null;
  const leaf = name.split(/[/\\]/).pop() || '';
  let cleaned = leaf.replace(FORBIDDEN, '');
  // No hidden files, and no trailing dot or space, which Windows drops.
  cleaned = cleaned.replace(/^\.+/u, '').replace(/[. ]+$/u, '').replace(/^\s+/u, '');
  if (!cleaned) return null;
  if (isReservedDevice(cleaned.split('.')[0])) cleaned = '_' + cleaned;
  const [stem, ext] = splitExtension(cleaned);
  cleaned = clip(stem, ext, NAME_MAX).replace(/[. ]+$/u, '');
  if (!cleaned) return null;
  // Truncation can uncover a reserved device name as well as trailing dots.
  if (isReservedDevice(cleaned.split('.')[0])) cleaned = '_' + cleaned;
  return cleaned;
}

// Byte-wise percent decoding; a malformed escape stays as typed.
function percentDecode(segment) {
  const out = [];
  const raw = Buffer.from(segment, 'utf8');
  for (let at = 0; at < raw.length;) {
    if (raw[at] === 0x25 && at + 2 < raw.length && /^[0-9A-Fa-f]{2}$/.test(raw.subarray(at + 1, at + 3).toString('latin1'))) {
      out.push(parseInt(raw.subarray(at + 1, at + 3).toString('latin1'), 16));
      at += 3;
    } else {
      out.push(raw[at]);
      at += 1;
    }
  }
  return Buffer.from(out).toString('utf8');
}

// downloads.rs `pick_name`: the suggested name, else the URL's last path
// segment, else "download".
function pickName(suggested, url) {
  const given = suggested ? sanitize(suggested) : null;
  if (given) return given;
  try {
    const segment = new URL(String(url)).pathname.split('/').pop() || '';
    const fromUrl = sanitize(percentDecode(segment));
    if (fromUrl) return fromUrl;
  } catch {}
  return FALLBACK_NAME;
}

// `folder/name`, or the first free `folder/stem (n).ext` for n from 1; null
// when every number up to SUFFIX_MAX is taken.
function uniquePath(folder, name, taken, path = nodePath) {
  const first = path.join(folder, name);
  if (!taken(first)) return first;
  const [stem, ext] = splitExtension(name);
  for (let n = 1; n <= SUFFIX_MAX; n++) {
    const candidate = path.join(folder, clip(stem, ` (${n})${ext}`, NAME_MAX));
    if (!taken(candidate)) return candidate;
  }
  return null;
}

// The reservations of downloads accepted and not yet finished, so two
// downloads never pick one name.
class Reservations {
  constructor(now = Date.now) {
    this.now = now;
    this.held = new Map(); // key -> { path, at }
  }
  expire(at = this.now()) {
    for (const [key, entry] of this.held) if (at - entry.at >= HOLD_MS) this.held.delete(key);
  }
  isReserved(path) {
    for (const entry of this.held.values()) if (entry.path === path) return true;
    return false;
  }
  // Reserves a free path for `key`; `exists` tells whether a file is there.
  begin(key, folder, name, exists, path = nodePath) {
    const at = this.now();
    this.expire(at);
    const chosen = uniquePath(folder, name, (candidate) => exists(candidate) || this.isReserved(candidate), path);
    if (chosen) this.held.set(key, { path: chosen, at });
    return chosen;
  }
  finish(key) {
    const entry = this.held.get(key);
    this.held.delete(key);
    this.expire();
    return entry ? entry.path : null;
  }
}

function installDownloads({ session, getPinnedUrl, app, shell, Notification, platform, aumid, paths, log, fs = nodeFs, path = nodePath, now = Date.now, timers, notifier } = {}) {
  const say = logger(log);
  const reservations = new Reservations(now);
  const notes = notifier || createNotifier({ Notification, platform, app, aumid, log, timers });
  let next = 1;
  void paths;

  const announce = (success, detail, file) => {
    const onClick = success && file && shell && typeof shell.showItemInFolder === 'function'
      ? () => shell.showItemInFolder(file)
      : undefined;
    notes.show(success ? 'Download complete' : 'Download failed', detail || '', { onClick })
      .then((shown) => { if (!shown) say('Could not show the download notification'); })
      .catch(() => {});
  };

  const exists = (candidate) => {
    try { return fs.existsSync(candidate); } catch { return true; }
  };

  function onWillDownload(event, item) {
    let url = '';
    try { url = item.getURL(); } catch {}
    let pinned = null;
    try { pinned = typeof getPinnedUrl === 'function' ? getPinnedUrl() : null; } catch {}
    if (!accepts(url, pinned)) {
      event.preventDefault();
      return;
    }
    let folder;
    try {
      folder = app.getPath('downloads');
    } catch {
      folder = null;
    }
    if (!folder) {
      event.preventDefault();
      announce(false, 'The Downloads folder is unavailable');
      return;
    }
    let suggested = '';
    try { suggested = item.getFilename(); } catch {}
    const name = pickName(suggested, url);
    const key = next++;
    const chosen = reservations.begin(key, folder, name, exists, path);
    if (!chosen) {
      event.preventDefault();
      announce(false, name);
      return;
    }
    item.setSavePath(chosen);
    item.once('done', (_event, state) => {
      const file = reservations.finish(key) || chosen;
      announce(state === 'completed', path.basename(file), file);
    });
  }

  if (session && typeof session.on === 'function') session.on('will-download', onWillDownload);
  return {
    reservations,
    onWillDownload,
    dispose() {
      if (session && typeof session.removeListener === 'function') session.removeListener('will-download', onWillDownload);
    },
  };
}

module.exports = {
  FALLBACK_NAME, NAME_MAX, HOLD_MS, SUFFIX_MAX,
  accepts, sanitize, pickName, uniquePath, splitExtension, clip, percentDecode, isReservedDevice,
  Reservations, installDownloads,
};
