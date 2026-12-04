'use strict';
// notify.rs port: native notifications for the dashboard's attention events
// (a question to the user, a session's full-idle completion). The pinned
// dashboard page asks through `werkschaftNotify.notify(title, body, tag)`;
// the shell shows it once natively and answers whether it did, so the page
// falls back to its browser notification only when the native path failed.
// Only the main window's pinned dashboard top frame may ask (the caller's
// isDashboardSender check); secondary windows notify nothing.

const { jsonBytes, isPlainObject, logger } = require('./bridge-util.cjs');

// The longest request accepted, in bytes of its JSON form.
const MAX_MESSAGE = 8192;
const TITLE_MAX = 200;
const BODY_MAX = 1000;
const TAG_MAX = 300;
// Electron reports a refused toast ('failed', Windows) or a shown one
// ('show'); a show that reports neither within this long counts as shown,
// since `show()` itself accepted it.
const SHOW_WAIT_MS = 4000;
// Notifications kept referenced so a click handler outlives GC.
const LIVE_MAX = 32;

// Rust `char::is_control` is the Unicode Cc category: C0, DEL and C1.
const CONTROL = /[\u0000-\u0009\u000B-\u001F\u007F-\u009F]/gu;

// Trim, drop control characters except '\n', then cut by code point.
function clip(text, limit) {
  return Array.from(String(text).trim().replace(CONTROL, '').replace(/[\uD800-\uDFFF]/gu, '\uFFFD')).slice(0, limit).join('');
}

// notify.rs `parse`: the bounded notice, or null for anything malformed or
// missing a title or a tag.
function parseNotice(payload) {
  if (!isPlainObject(payload) || jsonBytes(payload) > MAX_MESSAGE) return null;
  const { title, body = '', tag } = payload;
  if (typeof title !== 'string' || typeof tag !== 'string' || typeof body !== 'string') return null;
  const notice = { title: clip(title, TITLE_MAX), body: clip(body, BODY_MAX), tag: clip(tag, TAG_MAX) };
  if (payload.urgency !== undefined) {
    if (typeof payload.urgency !== 'string') return null;
    notice.urgency = payload.urgency === 'alarm' ? 'alarm' : 'normal';
  }
  for (const [key, limit] of [['sessionId', 128], ['topic', 256]]) {
    if (payload[key] === undefined) continue;
    if (typeof payload[key] !== 'string') return null;
    notice[key] = clip(payload[key].replace(/\n/g, ''), limit);
  }
  return notice.title && notice.tag ? notice : null;
}

// The tags being shown now, so one event posted twice at once shows once. A
// tag leaves when its show returns, shown or not: nothing is remembered past
// the show, so a later event may repeat a tag and a failed show never blocks
// a later one.
class Showing {
  constructor() { this.tags = new Set(); }
  begin(tag) {
    if (this.tags.has(tag)) return false;
    this.tags.add(tag);
    return true;
  }
  end(tag) { this.tags.delete(tag); }
}

function createNotifier({ Notification, platform = process.platform, app, aumid, log, timers } = {}) {
  const say = logger(log);
  const clock = timers || { setTimeout, clearTimeout };
  const showing = new Showing();
  const live = new Set();
  // Windows toasts are attributed by AppUserModelID; identity.applyAppIdentity
  // sets it at startup, this repeats it in case the app was not given one.
  if (platform === 'win32' && aumid && app && typeof app.setAppUserModelId === 'function') {
    try { app.setAppUserModelId(aumid); } catch {}
  }

  const keep = (note) => {
    live.add(note);
    if (live.size > LIVE_MAX) live.delete(live.values().next().value);
  };

  // Shows one native notification; resolves whether it was shown.
  function show(title, body, { onClick, urgency } = {}) {
    return new Promise((resolve) => {
      let settled = false;
      let timer = null;
      let note = null;
      const settle = (shown) => {
        if (settled) return;
        settled = true;
        if (timer !== null) clock.clearTimeout(timer);
        if (!shown && note) live.delete(note);
        resolve(shown);
      };
      try {
        if (!Notification || (typeof Notification.isSupported === 'function' && !Notification.isSupported())) {
          settle(false);
          return;
        }
        note = new Notification({ title, body, ...(urgency === undefined ? {} : { urgency: urgency === 'alarm' ? 'critical' : 'normal' }) });
        keep(note);
        note.on('show', () => settle(true));
        note.on('failed', () => settle(false));
        note.on('close', () => live.delete(note));
        if (typeof onClick === 'function') {
          note.on('click', () => {
            live.delete(note);
            try { onClick(); } catch {}
          });
        }
        timer = clock.setTimeout(() => settle(true), SHOW_WAIT_MS);
        note.show();
      } catch {
        settle(false);
      }
    });
  }

  // The bridge request: resolves true when shown natively (or when the same
  // tag is being shown right now), false when the page should fall back.
  async function notify(payload, { onClick } = {}) {
    const notice = parseNotice(payload);
    if (!notice) return false;
    if (!showing.begin(notice.tag)) return true;
    let shown = false;
    try {
      shown = await show(notice.title, notice.body, { urgency: notice.urgency, onClick: typeof onClick === 'function' ? () => onClick(notice) : undefined });
    } finally {
      showing.end(notice.tag);
    }
    if (!shown) say('Could not show a native notification; the page falls back');
    return shown;
  }

  return { notify, show, live };
}

module.exports = { MAX_MESSAGE, TITLE_MAX, BODY_MAX, TAG_MAX, SHOW_WAIT_MS, parseNotice, clip, Showing, createNotifier };
