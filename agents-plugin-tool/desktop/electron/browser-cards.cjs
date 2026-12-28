'use strict';
// The isolated browser of the Web Card under Electron: child WebContentsViews
// that show an external http(s) page over a card's body. A port of the Tauri
// shell's desktop/src/browser.rs (+ browser/{batch,guard,msg,pool,profile}.rs).
//
// main.cjs hears only the dashboard's pinned top frame (`isDashboard(e)`) and
// hands each `ws:browser` message to `handle(op, fields)`; no card page is
// ever given the bridge. A card is a WebContentsView of the dashboard window
// with its own persistent partition (`persist:ws-browser`, never the
// dashboard's session or cookies), no preload, sandboxed, no node, every
// permission denied, downloads refused, and a navigation guard
// (browser-guard.cjs) on every frame, redirect and popup. At most `MAX_LIVE`
// exist; a card that stays off screen for `IDLE_TTL` (`KEYED_IDLE_TTL` with a
// `cardKey`) is closed (its card opens it again when shown), so a page nobody
// sees does not keep running.
//
// Requests are queued and drained in batches of at most `BATCH` on the next
// timer turn, applying only each card's latest placement between structural
// requests (browser-batch.cjs): an open fences every card, since it may evict
// the least recently used one. A new card is built before the least recently
// used one is closed, so a failed build costs no live page.
//
// Hiding or closing a shown card gives keyboard input back to the dashboard
// webContents only when the window was focused before the hide (read first),
// and never focuses the window itself (that activates the app on macOS).
//
// A card opened with a stable `cardKey` also speaks browser.v2; one opened
// without it gets exactly the older behavior and state shapes, because its
// dashboard cannot draw what replaces a hidden view. For a keyed card:
//   - `covered` (an overlay of the dashboard stands over it) is temporary and
//     apart from `visible`, so a covered card never idles. The view stays up
//     until the slot has drawn a still of it (`snapshot`, answered by
//     `snapshotReady`) or `COVER_TIMEOUT` passes.
//   - `reveal` precedes every show and `shown` follows it once the view is up,
//     so the slot keeps the still in between. `snapshot-cleared` drops a still
//     whose page went away.
//   - Every one of these events takes the next generation (`shown` repeats its
//     reveal's), so the slot and main both ignore anything older.
//   - The page zoom is the card's own (browser-zoom.cjs).
//   - `load-failed` tells that the page could not load; the view stays hidden,
//     whatever covers it, until a page commits. A `loading` state after it is a
//     retry under way.
//   - `context-menu` hands the dashboard what its own menu needs, `focus` tells
//     that the user went into the card, and `focus-address` follows Ctrl/Cmd+L
//     once the dashboard has the keyboard.
//   - A card retired by the shell keeps its zoom and page history in memory
//     (browser-history.cjs) for the next open under its key.
//
// Dropped from the Tauri port: the worker thread and main-thread dispatch
// (Electron calls are main-thread and non-reentrant-safe), the settle timer
// after history moves (Electron reports in-page navigations), the WebView2
// frame guard and WKWebView data-store identifier (one partition does both).

const guard = require('./browser-guard.cjs');
const crash = require('./crash-diagnostics.cjs');
const { parseRequest } = require('./browser-msg.cjs');
const { Slot, coalesce, visibilityChange, Pool } = require('./browser-batch.cjs');
const { DEFAULT_ZOOM, zoomLevel, stepZoom, keyStep, WheelZoom, RetiredCards } = require('./browser-zoom.cjs');
const { COVER_TIMEOUT, readPage, encodeJpeg, dataUrl } = require('./browser-snapshots.cjs');
const { readHistory, restorable } = require('./browser-history.cjs');
const { browserKey } = require('./browser-shortcuts.cjs');

const PARTITION = 'persist:ws-browser';
const MAX_TITLE = 200;
/** How long a card may stay off screen before it is closed, in ms. */
const IDLE_TTL = 60 * 1000;
/** The same for a card opened with a `cardKey`, whose dashboard tells covers from hides. */
const KEYED_IDLE_TTL = 15 * 60 * 1000;
/** How often the idle cards are looked for, in ms. */
const TICK = 5 * 1000;
/** The most queued requests applied in one batch. */
const BATCH = 256;
const MAX_SELECTION = 1024;
const MAX_DESCRIPTION = 200;
/** How long an edit waits for the menu's cover to end, in ms. */
const EDIT_WAIT = 1000;
/** Invalid messages logged before the rest are dropped silently. */
const MAX_LOGGED = 20;

const WEB_PREFERENCES = Object.freeze({
  sandbox: true,
  contextIsolation: true,
  nodeIntegration: false,
  nodeIntegrationInSubFrames: false,
  nodeIntegrationInWorker: false,
  webviewTag: false,
  webSecurity: true,
  allowRunningInsecureContent: false,
  // Untrusted browser cards are utility views; inspection targets the dashboard.
  devTools: false,
  navigateOnDragDrop: false,
  safeDialogs: true,
  spellcheck: false,
});

function slotOf(job) {
  const r = job.request;
  if (r.op === 'setBounds') return Slot.bounds(r.id);
  if (r.op === 'setVisible') return Slot.visible(r.id, r.visible);
  if (r.op === 'open') return Slot.all();
  // Names no card id; a live card it closes needs no placement kept.
  if (r.op === 'discard') return Slot.free();
  return Slot.fence(r.id);
}

/**
 * The page's CSS pixels to the window's DIP: the dashboard zoom scales them,
 * and the dashboard view may sit below the window's top (`offset`).
 */
function place(bounds, zoom, offset) {
  const z = Number.isFinite(zoom) && zoom > 0 ? zoom : 1;
  return { x: offset.x + bounds.x * z, y: offset.y + bounds.y * z, w: bounds.w * z, h: bounds.h * z };
}

function usable(rect) {
  return rect.w >= 1 && rect.h >= 1;
}

function sameRect(a, b) {
  return !!a && !!b && a.x === b.x && a.y === b.y && a.w === b.w && a.h === b.h;
}

/** An Electron Rectangle (integers) for a placed rect. */
function toRectangle(rect) {
  return {
    x: Math.round(rect.x),
    y: Math.round(rect.y),
    width: Math.max(1, Math.round(rect.w)),
    height: Math.max(1, Math.round(rect.h)),
  };
}

/** The address the guard allows for `raw`, whole, or '' (never a shortened one). */
function allowedHref(raw, pin) {
  const { url } = guard.parse(raw, pin);
  return url && url.href.length <= guard.MAX_URL ? url.href : '';
}

/** One line of page text, bounded: no control characters, no broken surrogates. */
function plainText(value, limit) {
  const text = typeof value === 'string' ? value.slice(0, limit * 2) : '';
  return guard.clip(text.replace(/[\x00-\x1f\x7f-\x9f]+/g, ' ').toWellFormed(), limit);
}

/** Whether the dashboard wants the card on screen: shown, and sized. A cover does not count. */
function asked(child) {
  return child.visible && usable(child.rect);
}

/** Points `ses` at the isolated profile's policy: deny every permission, refuse downloads. */
function configureProfile(ses) {
  ses.setPermissionRequestHandler?.((_wc, _permission, callback) => callback(false));
  ses.setPermissionCheckHandler?.(() => false);
  ses.setDevicePermissionHandler?.(() => false);
  // A card's downloads have no destination (the Tauri children had no
  // download handler); only the dashboard's own origin downloads.
  ses.on?.('will-download', (event) => event.preventDefault());
}

class BrowserCards {
  /**
   * @param {object} o
   * @param {object} o.window BaseWindow/BrowserWindow hosting the dashboard (`contentView` hosts the cards)
   * @param {Function} o.WebContentsView electron.WebContentsView
   * @param {object} o.session electron.session (`fromPartition`)
   * @param {Function} o.emitState (state) => void, forwarded to `__werkschaftBrowserState`
   * @param {Function} [o.openExternal] (url) => void, for a keyed card's link the user sends to the system
   *   browser; popups load in the card (browser.rs parity)
   * @param {Function|object} [o.log]
   * @param {object} [o.timers] { setTimeout, clearTimeout, now? }
   * @param {Function} [o.now] ms clock; default timers.now or Date.now
   * @param {object} [o.dashboard] the dashboard webContents; default window.webContents
   * @param {Function} [o.onCameraInput] (dashboard, event, input) for focused live cards
   * @param {Function} [o.dashboardUrl] () => pinned dashboard URL; default dashboard.getURL()
   * @param {Function} [o.contentOffset] () => { x, y } of the dashboard view in the window (DIP)
   * @param {Function} [o.onRendererIncident] (contents, details) => void on card gone/unresponsive
   * @param {Function} [o.attachLeaveGuard] (contents) => void for each card page (will-prevent-unload)
   * @param {Function} [o.onChildViewAdded] (view) => void after a card joined the window, above every sibling
   */
  constructor(o = {}) {
    this._window = o.window;
    this._platform = o.platform || process.platform;
    this._onCameraInput = o.onCameraInput;
    this._onTraceInput = o.onTraceInput;
    this._onRendererIncident = typeof o.onRendererIncident === 'function' ? o.onRendererIncident : null;
    this._attachLeaveGuard = typeof o.attachLeaveGuard === 'function' ? o.attachLeaveGuard : null;
    this._onChildViewAdded = typeof o.onChildViewAdded === 'function' ? o.onChildViewAdded : null;
    this._suppressedReasons = new Set();
    this._View = o.WebContentsView;
    this._sessionApi = o.session;
    this._emitState = typeof o.emitState === 'function' ? o.emitState : () => {};
    this._openExternal = o.openExternal;
    this._logger = o.log;
    this._timers = o.timers || { setTimeout, clearTimeout };
    this._now = o.now || (typeof this._timers.now === 'function' ? () => this._timers.now() : Date.now);
    this._dashboard = o.dashboard || (o.window && o.window.webContents) || null;
    this._dashboardUrl = typeof o.dashboardUrl === 'function'
      ? o.dashboardUrl
      : () => (this._dashboard && typeof this._dashboard.getURL === 'function' ? this._dashboard.getURL() : null);
    this._contentOffset = typeof o.contentOffset === 'function' ? o.contentOffset : () => ({ x: 0, y: 0 });
    this._pool = new Pool();
    this._retired = new RetiredCards();
    // The one edit waiting for its card to be uncovered: { child, action, at }.
    this._edit = null;
    this._gen = 0;
    this._built = 0;
    this._queue = [];
    this._epoch = 0;
    this._drainTimer = null;
    this._sweepTimer = null;
    this._zoom = null;
    this._session = undefined;
    this._logged = 0;
  }

  /** Queues one bridge request; an invalid one is dropped (and logged). Never throws. */
  handle(op, fields) {
    try {
      const { request, reason } = parseRequest(op, fields);
      if (!request) {
        this._invalid(op, reason);
        return false;
      }
      this._queue.push({ epoch: this._epoch, request });
      this._schedule();
      return true;
    } catch (e) {
      this._log(`browser: request failed: ${e && e.message}`);
      return false;
    }
  }

  /** Applies every queued request now, batch by batch. */
  flush() {
    while (this._queue.length) this._drainOnce();
  }

  /**
   * Closes every card: the dashboard page was replaced or its window goes.
   * Requests queued by the page that went are dropped.
   */
  closeAll() {
    try {
      this._epoch += 1;
      this._queue.length = 0;
      const children = this._pool.drain().map(([, child]) => child);
      // Read before the first close; input returns to the dashboard once, and
      // only if a shown card could have held it.
      const focused = children.some((child) => child.shown === true && this._holdsFocus(child));
      for (const child of children) this._retire(child, 'closed');
      this._retired.clear();
      this._refocus(focused);
      this._stopSweep();
    } catch (e) {
      this._log(`browser: closeAll failed: ${e && e.message}`);
    }
  }

  /**
   * Follows the dashboard's zoom factor (zoom.rs level; 1 = 100%). Live cards
   * move now: a slot whose CSS box did not change sends no new placement.
   */
  setZoom(level) {
    this._zoom = Number.isFinite(level) && level > 0 ? level : null;
    for (const [, child] of this._pool.entries()) this._move(child, child.bounds);
  }

  get _suppressed() { return this._suppressedReasons.size > 0; }

  suppressForCamera(suppress) {
    return this.setSuppressed('camera', !!suppress);
  }

  // Keep the dashboard's desired visibility, placements and idle leases live
  // while an overlay (camera review, daemon reload) owns input; cards show
  // again once no reason is left. Includes cards opened meanwhile. Answers
  // false when a card could not be hidden.
  setSuppressed(reason, suppress) {
    if (suppress) this._suppressedReasons.add(reason);
    else this._suppressedReasons.delete(reason);
    let hidden = true;
    for (const [, child] of this._pool.entries()) {
      this._applyVisibility(child);
      if (child.shown !== false) hidden = false;
    }
    return !suppress || hidden;
  }

  /**
   * Starts reading every shown card's pixels, before this returns, for the
   * window camera. One entry per card, bottom to top:
   *   rect      its place from the dashboard view's top-left, in DIP
   *   image     Promise of a NativeImage, or null when the read failed; it
   *             never rejects, and the caller bounds the wait
   *   fallback  the last still of the same page as a JPEG Buffer, or null
   *   current() whether the card still shows the page that was read; ask before
   *             using the image or the fallback
   *   publish(image) puts the image (or, without a usable one, the last still)
   *             in a keyed card's slot; call it right before suppressForCamera(true)
   */
  captureForCamera() {
    const offset = this._offset();
    return this._pool.entries()
      .map(([, child]) => child)
      .filter((child) => child.shown === true)
      // Views join the window once, on top, so build order is paint order.
      .sort((a, b) => a.order - b.order)
      .map((child) => {
        const at = toRectangle(child.rect);
        const page = child.page;
        const current = () => this._live(child) && child.page === page;
        return {
          rect: { x: at.x - offset.x, y: at.y - offset.y, width: at.width, height: at.height },
          image: child.crashed ? Promise.resolve(null) : readPage(child.wc),
          fallback: child.still,
          current,
          publish: (image) => {
            if (child.key === null || !current()) return;
            const jpeg = encodeJpeg(image) || child.still;
            if (!jpeg) return;
            this._still(child, jpeg);
            // It also serves a cover that is waiting for its own still.
            if (child.freeze) child.freeze.gen = child.gen;
          },
        };
      });
  }

  /** Menu accelerators target the focused native view, including on macOS. */
  focusedContents() {
    for (const [, child] of this._pool.entries()) {
      const wc = child.wc;
      if (child.shown && !child.crashed && wc && !wc.isDestroyed() && wc.isFocused()) return wc;
    }
    return null;
  }

  /** Ids of the live cards, least recently used first. */
  ids() {
    return this._pool.ids();
  }

  /** Closes the cards off screen for their time to live (also run every `TICK`). */
  sweep(now = this._now()) {
    const seen = this._windowShown();
    const idle = [];
    for (const [id, child] of this._pool.entries()) {
      if (asked(child) && seen) {
        child.idleSince = null;
        continue;
      }
      if (child.idleSince === null) child.idleSince = now;
      if (now - child.idleSince >= (child.key === null ? IDLE_TTL : KEYED_IDLE_TTL)) idle.push(id);
    }
    for (const id of idle) {
      const child = this._pool.remove(id);
      // No focus: nothing the user sees changes, and a hidden window stays hidden.
      if (child) this._retire(child, 'idle');
    }
    if (!this._pool.size) this._stopSweep();
  }

  // --- queue ---------------------------------------------------------------

  _schedule() {
    if (this._drainTimer !== null) return;
    this._drainTimer = this._timers.setTimeout(() => {
      this._drainTimer = null;
      this._drainOnce();
      if (this._queue.length) this._schedule();
    }, 0);
  }

  _drainOnce() {
    const jobs = this._queue.splice(0, BATCH);
    for (const job of coalesce(jobs, slotOf)) {
      // The page that asked may have been replaced while the job waited.
      if (job.epoch !== this._epoch) continue;
      try {
        this._request(job.request);
      } catch (e) {
        this._log(`browser: ${job.request.op} failed: ${e && e.message}`);
      }
    }
  }

  _request(r) {
    switch (r.op) {
      case 'open': return this._open(r);
      case 'navigate': {
        const parsed = guard.parse(r.url, this._pin());
        if (parsed.code) return this._say({ id: r.id, event: 'error', code: parsed.code });
        return this._navigate(r.id, parsed.url.href);
      }
      case 'setBounds': return this._setBounds(r.id, r.bounds);
      case 'setVisible': return this._setVisible(r.id, r.visible);
      case 'goBack':
      case 'goForward':
      case 'reload': return this._step(r.id, r.op);
      case 'close': return this._close(r.id);
      case 'setCover': return this._setCover(r.id, r.covered);
      case 'snapshotReady': return this._snapshotReady(r.id, r.gen);
      case 'setPageZoom': return this._setPageZoom(this._keyed(r.id), r.zoomPercent);
      case 'resetPageZoom': return this._setPageZoom(this._keyed(r.id), DEFAULT_ZOOM);
      case 'stop': return this._stop(r.id);
      case 'hardReload': return this._keyed(r.id) && this._step(r.id, r.op);
      case 'edit': return this._requestEdit(this._keyed(r.id), r.action);
      case 'openExternal': return this._sendOut(this._keyed(r.id), r.url);
      case 'discard': return this._discard(r.cardKey);
      default: return undefined;
    }
  }

  // --- requests ------------------------------------------------------------

  _open(r) {
    const { id } = r;
    const parsed = guard.parse(r.url, this._pin());
    if (parsed.code) return this._say({ id, event: 'error', code: parsed.code });
    const href = parsed.url.href;
    const known = this._pool.peek(id);
    if (known) {
      this._navigate(id, href);
      // A view keeps the key it was built with; another card's cover is not its own.
      if (known.key !== null && r.cardKey === known.key && r.covered !== undefined) known.covered = r.covered;
      this._setBounds(id, r.bounds);
      return this._setVisible(id, r.visible);
    }
    const ses = this._profile();
    if (!ses) return this._say({ id, event: 'error', code: 'profile_unavailable' });
    const rect = this._place(r.bounds);
    const key = r.cardKey === undefined ? null : r.cardKey;
    const kept = key === null ? undefined : this._retired.get(key);
    let child;
    try {
      const view = new this._View({ webPreferences: { ...WEB_PREFERENCES, session: ses } });
      child = {
        id, view, wc: view.webContents, url: href, title: '', loading: true,
        back: false, forward: false, rect, visible: r.visible, shown: null, idleSince: null,
        blockedNow: null, crashed: false, unresponsive: false,
        bounds: r.bounds,
        order: (this._built += 1),
        // Counts the pages shown, so pixels read from one are never used for the next.
        page: 0,
        // browser.v2, all inert while key is null.
        key,
        covered: key !== null && r.covered === true,
        zoomPercent: kept ? kept.zoomPercent : DEFAULT_ZOOM,
        // The last generation told to the slot, and whether it holds a still.
        gen: 0,
        framed: false,
        // The last still of this page (JPEG Buffer).
        still: null,
        // A cover waiting to hide the view: { gen, timer }, gen 0 before its still is sent.
        freeze: null,
        // The load that failed and has no page after it yet: { url, code, description, told }.
        failed: null,
      };
      this._wire(child);
      this._applyPageZoom(child);
      view.setBounds(toRectangle(rect));
      // Hidden until the first visibility is applied, so it never flashes.
      if (typeof view.setVisible === 'function') view.setVisible(false);
      this._host().addChildView(view);
      try { this._onChildViewAdded?.(view); } catch {}
    } catch (e) {
      this._log(`browser: could not create a card: ${e && e.message}`);
      if (child) this._destroy(child);
      return this._say({ id, event: 'error', code: 'create_failed' });
    }
    // Built first: a failure left the pool, and its pages, as they were.
    const evicted = this._pool.insert(id, child);
    if (key !== null) this._retired.drop(key);
    if (evicted) this._closeShown(evicted[1], 'evicted');
    this._applyVisibility(child);
    const history = kept ? restorable(kept.history, href, this._pin()) : null;
    if (history) this._restore(child, href, history);
    else this._load(child, href);
    this._announce(child);
    this._ensureSweep();
    return undefined;
  }

  _navigate(id, href) {
    const child = this._pool.touch(id);
    if (!child) return;
    child.crashed = false;
    child.unresponsive = false;
    child.url = href;
    child.loading = true;
    this._pageGone(child);
    this._load(child, href);
    this._announce(child);
  }

  _setBounds(id, bounds) {
    const child = this._pool.touch(id);
    if (child) this._move(child, bounds);
  }

  /** Places the card at its slot's CSS box, under the dashboard's zoom of now. */
  _move(child, bounds) {
    const rect = this._place(bounds);
    child.bounds = bounds;
    if (!sameRect(child.rect, rect)) {
      child.rect = rect;
      try {
        child.view.setBounds(toRectangle(rect));
      } catch (e) {
        this._log(`browser: setBounds failed: ${e && e.message}`);
      }
    }
    this._applyVisibility(child);
  }

  _setVisible(id, visible) {
    const child = this._pool.touch(id);
    if (!child) return;
    child.visible = visible;
    // Only a card that was shown and now hides could have held input; the
    // window's focus is read before the hide.
    const hiding = child.shown === true && !asked(child);
    const focused = hiding && this._holdsFocus(child);
    if (this._applyVisibility(child) === false) this._refocus(focused);
  }

  /** The live card `id` names when it speaks browser.v2, without changing its place. */
  _keyed(id) {
    const child = this._pool.peek(id);
    return child && child.key !== null ? child : undefined;
  }

  _live(child) {
    return this._pool.peek(child.id) === child;
  }

  _setCover(id, covered) {
    const child = this._keyed(id);
    if (!child || child.covered === covered) return;
    child.covered = covered;
    // Usually hides later; a crashed page has no still to wait for.
    const focused = child.shown === true && this._holdsFocus(child);
    if (this._applyVisibility(child) === false) this._refocus(focused);
  }

  /** The slot has drawn a still: hide the view under it, if it is still the wanted one. */
  _snapshotReady(id, gen) {
    const child = this._keyed(id);
    if (child && child.freeze && child.freeze.gen === gen && child.gen === gen) this._hideCovered(child);
  }

  _setPageZoom(child, percent) {
    if (!child || child.crashed || child.zoomPercent === percent) return;
    child.zoomPercent = percent;
    this._applyPageZoom(child);
    this._announce(child);
  }

  _stepPageZoom(child, step) {
    this._setPageZoom(child, stepZoom(child.zoomPercent, step));
  }

  /** Puts the card's own zoom on its page, apart from every other card of the site. */
  _applyPageZoom(child) {
    if (child.key === null) return;
    const wc = child.wc;
    try {
      if (typeof wc.getZoomMode !== 'function' || wc.getZoomMode() !== 'isolated') wc.setZoomMode('isolated');
      const level = zoomLevel(child.zoomPercent);
      if (typeof wc.getZoomLevel !== 'function' || Math.abs(wc.getZoomLevel() - level) > 0.001) wc.setZoomLevel(level);
    } catch (e) {
      this._log(`browser: page zoom failed: ${e && e.message}`);
    }
  }

  _stop(id) {
    const child = this._keyed(id);
    if (child && !child.crashed) child.wc.stop();
  }

  _step(id, op) {
    const child = this._pool.touch(id);
    if (!child) return;
    const wc = child.wc;
    const history = wc.navigationHistory;
    if (op === 'reload' || op === 'hardReload') {
      const wasCrashed = child.crashed;
      child.crashed = false;
      child.unresponsive = false;
      if (wasCrashed) child.loading = true;
      const lost = this._uncommitted(child, wasCrashed);
      if (lost) this._load(child, lost);
      else if (op === 'hardReload') wc.reloadIgnoringCache();
      else wc.reload();
      if (wasCrashed) this._announce(child);
      return;
    }
    if (child.crashed) return;
    if (op === 'goBack') (history && history.goBack ? history.goBack() : wc.goBack());
    else (history && history.goForward ? history.goForward() : wc.goForward());
  }

  /** The address a reload must load anew because the engine holds no entry for it, or ''. */
  _uncommitted(child, wasCrashed) {
    const at = typeof child.wc.getURL === 'function' ? child.wc.getURL() : null;
    if (child.failed) return at === child.failed.url ? '' : allowedHref(child.failed.url, this._pin());
    return wasCrashed && (at === '' || at === 'about:blank') ? child.url : '';
  }

  /** The user closed the card `key` names: nothing of it is kept, and no view of it stays. */
  _discard(key) {
    this._retired.drop(key);
    for (const [id, child] of this._pool.entries()) if (child.key === key) this._close(id);
  }

  /** Opens a link of the card in the system browser, if the card itself might open it. */
  _sendOut(child, raw) {
    if (!child) return;
    const { url, code } = guard.parse(raw, this._pin());
    if (code) {
      this._blocked(child, raw, code);
      return;
    }
    // Never logged with the failure: an address can carry private parts.
    const failed = () => this._log('browser: could not open a link externally');
    try {
      Promise.resolve(this._openExternal?.(url.href)).catch(failed);
    } catch (e) {
      failed();
    }
  }

  _close(id) {
    const child = this._pool.remove(id);
    if (!child) {
      // The user closed a card whose view was retired while the request came.
      this._retired.dropId(id);
      return;
    }
    this._closeShown(child, 'closed');
    if (!this._pool.size) this._stopSweep();
  }

  /** Retires one card, giving input back if it was shown and the window focused. */
  _closeShown(child, reason) {
    const wasShown = child.shown === true;
    const focused = wasShown && this._holdsFocus(child);
    this._retire(child, reason);
    if (wasShown) this._refocus(focused);
  }

  /**
   * Shows or hides the card as the dashboard asked, and starts or ends its
   * time off screen. The view is touched only when that changes; the shown
   * state is recorded only once applied, so a failure is tried again. A cover
   * alone hides later, once the slot has its still (`_freeze`); every other
   * reason hides now. A failed load hides like that too, but the card is still
   * wanted, so it does not idle. Answers the change applied, or null.
   */
  _applyVisibility(child) {
    const want = asked(child);
    if (want) child.idleSince = null;
    else if (child.idleSince === null) child.idleSince = this._now();
    if (want && !this._suppressed && !child.covered && !child.failed) {
      const change = this._show(child);
      this._finishEdit(child);
      return change;
    }
    if (!want || this._suppressed) this._dropEdit(child);
    if (!want) this._cancelFreeze(child);
    else if (child.shown === true && !this._suppressed && !child.crashed && !child.failed) {
      if (!child.freeze) {
        this._freeze(child);
        return null;
      }
      if (child.freeze.timer !== null) return null;
    }
    return this._hide(child);
  }

  _show(child) {
    if (child.key === null) return this._setShown(child, true);
    // A cover that ends before its hide tells the slot too: a still may be on its way there.
    const cancelled = this._cancelFreeze(child);
    if (child.shown === true && !cancelled && !child.framed) return null;
    this._tellSlot(child, 'reveal');
    const change = this._setShown(child, true);
    if (child.shown === true) {
      child.framed = false;
      this._say({ id: child.id, event: 'shown', gen: child.gen });
    }
    return change;
  }

  _hide(child) {
    const change = this._setShown(child, false);
    const freeze = child.freeze;
    if (freeze && child.shown === false) {
      this._clearFreezeTimer(freeze);
      // Without a still yet, the read already under way may fill the empty slot.
      if (freeze.gen) child.freeze = null;
    }
    return change;
  }

  _setShown(child, want) {
    const change = visibilityChange(child.shown, want);
    if (change === null) return null;
    try {
      child.view.setVisible(change);
    } catch (e) {
      this._log(`browser: setVisible failed: ${e && e.message}`);
      return null;
    }
    child.shown = change;
    return change;
  }

  // --- covers ----------------------------------------------------------------

  /** Reads a covered card's page, and hides its view once the slot drew it or time is up. */
  _freeze(child) {
    const freeze = { gen: 0, timer: null };
    child.freeze = freeze;
    freeze.timer = this._timers.setTimeout(() => {
      freeze.timer = null;
      if (child.freeze !== freeze) return;
      // An older still of the same page beats an empty slot.
      if (!child.framed && child.still) this._still(child, child.still);
      this._hideCovered(child);
    }, COVER_TIMEOUT);
    readPage(child.wc).then((image) => {
      if (child.freeze === freeze) this._frozen(child, freeze, image);
    });
  }

  _frozen(child, freeze, image) {
    const jpeg = encodeJpeg(image);
    if (jpeg) this._still(child, jpeg);
    else if (!child.framed && child.still) this._still(child, child.still);
    if (child.shown === true && child.framed && freeze.timer !== null) {
      freeze.gen = child.gen;
      return;
    }
    // Hidden already, out of time, or nothing to wait for.
    this._cancelFreeze(child);
    if (child.shown === true) this._hideCovered(child);
  }

  /** Hides a covered card's view; input goes back only if that card held it. */
  _hideCovered(child) {
    const focused = child.shown === true && this._holdsFocus(child);
    if (this._hide(child) === false) this._refocus(focused);
  }

  _cancelFreeze(child) {
    const freeze = child.freeze;
    if (!freeze) return false;
    this._clearFreezeTimer(freeze);
    child.freeze = null;
    return true;
  }

  _clearFreezeTimer(freeze) {
    if (freeze.timer !== null) this._timers.clearTimeout(freeze.timer);
    freeze.timer = null;
  }

  /** Sends the slot a still of the card's page and keeps it as the last one. */
  _still(child, jpeg) {
    child.still = jpeg;
    child.framed = true;
    this._tellSlot(child, 'snapshot', { dataUrl: dataUrl(jpeg) });
  }

  _tellSlot(child, event, fields) {
    this._gen += 1;
    child.gen = this._gen;
    this._say({ id: child.id, event, gen: child.gen, ...fields });
  }

  /** The page the card showed is going or gone: nothing read from it is used any more. */
  _pageGone(child) {
    child.page += 1;
    this._dropEdit(child);
    if (child.key === null) return;
    child.still = null;
    this._cancelFreeze(child);
    if (child.framed || child.covered) {
      child.framed = false;
      this._tellSlot(child, 'snapshot-cleared');
    }
    if (child.covered) this._hideCovered(child);
  }

  // --- failed loads ----------------------------------------------------------

  /** The slot explains the failure in place of the engine's error page, which is never shown. */
  _loadFailed(child, code, description, url) {
    child.failed = {
      // Whole or not at all: Retry and Open Externally use it.
      url: typeof url === 'string' && url.length <= guard.MAX_URL ? url : '',
      code: Number.isInteger(code) ? code : 0,
      description: plainText(description, MAX_DESCRIPTION),
      told: false,
    };
    child.loading = false;
    this._refresh(child);
    this._tellFailure(child);
    const focused = child.shown === true && this._holdsFocus(child);
    if (this._applyVisibility(child) === false) this._refocus(focused);
  }

  _tellFailure(child) {
    const { url, code, description } = child.failed;
    child.failed.told = true;
    this._say({ id: child.id, event: 'load-failed', url, code, description });
  }

  // --- editing from the dashboard's menu ---------------------------------------

  /**
   * Gives the card the keyboard, then copies, cuts or pastes in it. The menu
   * that asks covers the card, so the edit waits for that cover to end; it is
   * dropped when the page goes, the card hides for another reason, another
   * card takes over, or `EDIT_WAIT` passes.
   */
  _requestEdit(child, action) {
    this._edit = null;
    if (!child || child.crashed || child.failed || this._suppressed || !asked(child)) return;
    this._edit = { child, action, at: this._now() };
    if (!child.covered) this._finishEdit(child);
  }

  _finishEdit(child) {
    const edit = this._edit;
    if (!edit || edit.child !== child) return;
    this._edit = null;
    if (child.shown !== true || this._now() - edit.at > EDIT_WAIT) return;
    // Focusing a page also raises its window on some platforms.
    if (!this._wasFocused()) return;
    try {
      child.wc.focus();
      if (edit.action !== 'focus') child.wc[edit.action]();
    } catch (e) {
      this._log(`browser: ${edit.action} failed: ${e && e.message}`);
    }
  }

  _dropEdit(child) {
    if (this._edit && this._edit.child === child) this._edit = null;
  }

  // --- the card's page -----------------------------------------------------

  _wire(child) {
    const wc = child.wc;
    require('./companion-shortcut.cjs').attachCompanionShortcut(wc, this._dashboard);
    const live = () => this._live(child);
    const focusedLive = () => live() && !child.crashed && child.shown && typeof wc.isFocused === 'function' && wc.isFocused();
    require('./card-reload-shortcut.cjs').attachNativeCardReload(wc, {
      platform: this._platform,
      allowed: focusedLive,
    });
    this._onTraceInput?.(wc, focusedLive);
    if (child.key !== null) {
      this._wireZoom(child, focusedLive);
      this._wireKeys(child, focusedLive);
      this._wireMenu(child);
    }
    this._wireFocus(child);
    if (this._attachLeaveGuard) {
      try { this._attachLeaveGuard(wc); } catch (e) { this._log(`browser: leave guard failed: ${e && e.message}`); }
    }
    if (this._onCameraInput) wc.on('before-input-event', (event, input) => {
      if (focusedLive()) this._onCameraInput(this._dashboard, event, input);
    });
    // A popup is never a window: an allowed one loads in the card.
    wc.setWindowOpenHandler((details) => {
      try {
        const url = details && details.url;
        if (live() && !child.crashed) {
          const code = guard.check(typeof url === 'string' ? url : '', this._pin());
          if (code) this._blocked(child, url, code);
          else this._navigate(child.id, new URL(url).href);
        }
      } catch (e) {
        this._log(`browser: popup failed: ${e && e.message}`);
      }
      return { action: 'deny' };
    });
    // Every navigation of every frame, redirects included; fails closed.
    const onNavigation = (event, maybeUrl) => {
      const url = event && typeof event.url === 'string' ? event.url : maybeUrl;
      const code = guard.allowsNavigation(typeof url === 'string' ? url : '', this._pin());
      if (!code) return;
      if (event && typeof event.preventDefault === 'function') event.preventDefault();
      if (live() && !child.crashed) this._blocked(child, url, code);
    };
    wc.on('will-frame-navigate', onNavigation);
    wc.on('will-navigate', onNavigation);
    wc.on('will-redirect', onNavigation);
    wc.on('will-attach-webview', (event) => event.preventDefault());
    wc.on('select-bluetooth-device', (event, _devices, callback) => {
      event.preventDefault();
      if (typeof callback === 'function') callback('');
    });
    wc.on('render-process-gone', (_event, details) => {
      if (!live() || child.crashed) return;
      child.crashed = true;
      child.unresponsive = false;
      child.loading = false;
      this._pageGone(child);
      this._incident('render-process-gone', child, crash.loss(details), true);
      this._say({ id: child.id, event: 'error', code: 'renderer-crashed' });
    });
    wc.on('unresponsive', () => {
      if (!live() || child.crashed || child.unresponsive) return;
      child.unresponsive = true;
      this._incident('unresponsive', child, { reason: 'unresponsive', exitCode: null }, true);
    });
    wc.on('responsive', () => {
      if (!live() || child.crashed) return;
      child.unresponsive = false;
      this._incident('responsive', child, { reason: 'responsive', exitCode: null }, false);
    });
    const loading = (value) => () => {
      if (!live() || child.crashed) return;
      child.loading = value;
      this._refresh(child);
      if (!child.failed) return;
      // A retry the user stopped ends with no failure of its own: tell the last one again.
      if (value) child.failed.told = false;
      else if (!child.failed.told) this._tellFailure(child);
    };
    wc.on('did-start-loading', loading(true));
    wc.on('did-stop-loading', loading(false));
    // Both ends of a navigation: pixels read between them are the old page's.
    wc.on('did-start-navigation', (details, _url, inPlace, isMain) => {
      const main = details && details.isMainFrame !== undefined ? details.isMainFrame : isMain;
      const same = details && details.isSameDocument !== undefined ? details.isSameDocument : inPlace;
      if (main && !same && live()) this._pageGone(child);
    });
    wc.on('did-navigate', () => {
      if (!live() || child.crashed) return;
      this._pageGone(child);
      this._applyPageZoom(child);
      this._refresh(child);
      if (!child.failed) return;
      child.failed = null;
      this._applyVisibility(child);
    });
    wc.on('did-navigate-in-page', (_event, _url, isMainFrame) => {
      if (isMainFrame === false || !live() || child.crashed) return;
      // The same document at another address may show something else entirely.
      // Its origin, and so the guard's verdict, cannot have changed.
      this._pageGone(child);
      this._refresh(child);
    });
    wc.on('did-fail-load', (_event, code, description, url, isMainFrame) => {
      if (isMainFrame === false || code === -3 || !live() || child.crashed) return;
      // The engine's error page replaced the document without a did-navigate.
      this._pageGone(child);
      if (child.key === null) this._refresh(child);
      else this._loadFailed(child, code, description, url);
    });
    wc.on('page-title-updated', (_event, title) => {
      if (!live() || child.crashed) return;
      child.title = guard.clip(typeof title === 'string' ? title : '', MAX_TITLE);
      this._refresh(child);
    });
  }

  /**
   * The zoom keys and Ctrl/Cmd+wheel of a card's own page. Cancelling the key
   * here also keeps it from the menu accelerators, which zoom the dashboard.
   */
  _wireZoom(child, focused) {
    const wc = child.wc;
    const wheel = new WheelZoom(this._platform, this._now);
    const reachable = () => this._live(child) && !child.crashed && child.shown === true;
    wc.on('before-input-event', (event, input) => {
      const step = keyStep(input, this._platform);
      if (!step || !focused()) return;
      event.preventDefault();
      this._stepPageZoom(child, step);
    });
    wc.on('before-mouse-event', (event, input) => {
      const zoom = reachable() ? wheel.mouse(input) : null;
      if (!zoom) return;
      event.preventDefault();
      if (zoom.step) this._stepPageZoom(child, zoom.step);
    });
    wc.on('zoom-changed', (_event, direction) => {
      const step = reachable() ? wheel.changed(direction) : null;
      if (step) this._stepPageZoom(child, step);
    });
  }

  /** Ctrl/Cmd+L, Back and Forward; a held key acts once. */
  _wireKeys(child, focused) {
    child.wc.on('before-input-event', (event, input) => {
      const key = browserKey(input, this._platform);
      if (!key || !focused()) return;
      event.preventDefault();
      if (input.isAutoRepeat) return;
      if (key !== 'address') {
        this._step(child.id, key);
        return;
      }
      this._edit = null;
      // The dashboard's page can only focus its field once it has the keyboard.
      this._refocus(true);
      this._say({ id: child.id, event: 'focus-address' });
    });
  }

  /** A right click: the dashboard draws the menu, from what it could not know itself. */
  _wireMenu(child) {
    child.wc.on('context-menu', (_event, params) => {
      if (!params || !this._live(child) || child.crashed || child.shown !== true || child.covered) return;
      const pin = this._pin();
      const zoom = this._dashboardZoom();
      const at = (value, extent) => (Number.isFinite(value) ? Math.min(Math.max(value / zoom, 0), extent) : 0);
      this._refreshHistory(child);
      this._say({
        id: child.id,
        event: 'context-menu',
        // From the card's top-left, in the dashboard page's CSS pixels.
        x: at(params.x, child.bounds.w),
        y: at(params.y, child.bounds.h),
        linkUrl: allowedHref(params.linkURL, pin),
        pageUrl: allowedHref(params.pageURL, pin),
        selectionText: plainText(params.selectionText, MAX_SELECTION),
        isEditable: params.isEditable === true,
        canGoBack: child.back,
        canGoForward: child.forward,
      });
    });
  }

  /**
   * Tells when the user goes into the card, which the dashboard page cannot
   * see: by focus, and by a click in a card that already has it.
   */
  _wireFocus(child) {
    const wc = child.wc;
    const entered = () => {
      if (!this._live(child) || child.crashed || child.shown !== true) return;
      if (this._edit && this._edit.child !== child) this._edit = null;
      if (child.key !== null) this._say({ id: child.id, event: 'focus' });
    };
    wc.on('focus', entered);
    if (child.key === null) return;
    wc.on('before-mouse-event', (_event, input) => {
      if (input && input.type === 'mouseDown' && wc.isFocused()) entered();
    });
  }

  _incident(event, child, details, notify = false) {
    const wc = child.wc;
    const fields = {
      view: 'webcard',
      processType: 'renderer',
      id: wc && typeof wc.id === 'number' ? wc.id : null,
      cardId: crash.scrubText(child.id),
      ...details,
    };
    crash.incident((msg) => this._log(msg), event, fields);
    if (notify && this._onRendererIncident) {
      try {
        this._onRendererIncident(wc, { event, ...fields });
      } catch (e) {
        this._log(`browser: onRendererIncident failed: ${e && e.message}`);
      }
    }
  }

  /** Reports a refused navigation once, however many engine events name it. */
  _blocked(child, url, code) {
    const shown = guard.clip(typeof url === 'string' ? url : '', guard.MAX_URL);
    if (child.blockedNow === shown) return;
    child.blockedNow = shown;
    queueMicrotask(() => {
      child.blockedNow = null;
    });
    this._say({ id: child.id, event: 'blocked', url: shown, code });
  }

  _load(child, href) {
    try {
      const pending = child.wc.loadURL(href);
      // A load superseded by the next one rejects (ERR_ABORTED): not an error.
      if (pending && typeof pending.catch === 'function') pending.catch(() => {});
    } catch (e) {
      this._log(`browser: loadURL failed: ${e && e.message}`);
    }
  }

  /**
   * Loads a new view from the history its card kept, instead of `href`, the
   * active entry of it. A load that then fails reports itself like any other;
   * only a history the engine refused before it began to load anything falls
   * back to `href`.
   */
  _restore(child, href, history) {
    const { page } = child;
    const refused = () => {
      if (!this._live(child) || child.page !== page) return;
      // The message is not logged: it may quote the entry.
      this._log('browser: a card history could not be restored');
      const { url, code } = guard.parse(href, this._pin());
      if (url) this._load(child, url.href);
      else this._blocked(child, href, code);
    };
    try {
      Promise.resolve(child.wc.navigationHistory.restore(history)).catch(refused);
    } catch (e) {
      refused();
    }
  }

  /** Reads the engine's own URL and history flags, then reports them. */
  _refresh(child) {
    try {
      const url = child.wc.getURL();
      if (typeof url === 'string' && url) child.url = guard.clip(url, guard.MAX_URL);
    } catch (e) {
      this._log(`browser: state read failed: ${e && e.message}`);
    }
    this._refreshHistory(child);
    this._announce(child);
  }

  _refreshHistory(child) {
    const wc = child.wc;
    try {
      const history = wc.navigationHistory;
      child.back = !!(history && history.canGoBack ? history.canGoBack() : wc.canGoBack && wc.canGoBack());
      child.forward = !!(history && history.canGoForward ? history.canGoForward() : wc.canGoForward && wc.canGoForward());
    } catch (e) {
      this._log(`browser: history read failed: ${e && e.message}`);
    }
  }

  _announce(child) {
    this._say({
      id: child.id,
      event: 'state',
      url: child.url,
      title: child.title,
      loading: child.loading,
      canGoBack: child.back,
      canGoForward: child.forward,
      ...(child.key === null ? {} : { zoomPercent: child.zoomPercent }),
    });
  }

  /**
   * Closes the card and tells its card; giving input back is the caller's. A
   * keyed card retired by the shell keeps its zoom and history for the next
   * open; one the user closed keeps nothing.
   */
  _retire(child, reason) {
    this._dropEdit(child);
    this._cancelFreeze(child);
    child.still = null;
    if (child.key !== null) {
      if (reason === 'closed') this._retired.drop(child.key);
      else {
        this._retired.put(child.key, {
          id: child.id, zoomPercent: child.zoomPercent, history: readHistory(child.wc, this._pin()),
        });
      }
    }
    this._destroy(child);
    this._say({ id: child.id, event: 'closed', reason });
  }

  _destroy(child) {
    try {
      this._host().removeChildView(child.view);
    } catch (e) { /* the window may be gone */ }
    try {
      const wc = child.wc;
      if (wc && !(wc.isDestroyed && wc.isDestroyed())) {
        if (typeof wc.close === 'function') wc.close();
        else if (typeof wc.destroy === 'function') wc.destroy();
      }
    } catch (e) {
      this._log(`browser: close failed: ${e && e.message}`);
    }
  }

  _say(payload) {
    try {
      this._emitState(payload);
    } catch (e) {
      this._log(`browser: emitState failed: ${e && e.message}`);
    }
  }

  // --- environment ---------------------------------------------------------

  _profile() {
    if (this._session !== undefined) return this._session;
    try {
      const ses = this._sessionApi.fromPartition(PARTITION);
      configureProfile(ses);
      this._session = ses;
    } catch (e) {
      this._log(`browser: the isolated browser is unavailable: ${e && e.message}`);
      this._session = null;
    }
    return this._session;
  }

  _host() {
    return this._window.contentView;
  }

  _pin() {
    try {
      const url = this._dashboardUrl();
      return typeof url === 'string' && url ? url : null;
    } catch (e) {
      return null;
    }
  }

  _place(bounds) {
    return place(bounds, this._dashboardZoom(), this._offset());
  }

  /** The dashboard's zoom factor of now; 1 when it cannot be read. */
  _dashboardZoom() {
    if (this._zoom !== null) return this._zoom;
    try {
      const zoom = this._dashboard && this._dashboard.getZoomFactor ? this._dashboard.getZoomFactor() : 1;
      return Number.isFinite(zoom) && zoom > 0 ? zoom : 1;
    } catch (e) {
      return 1;
    }
  }

  /** Where the dashboard view starts in the window, in DIP. */
  _offset() {
    try {
      const at = this._contentOffset();
      const x = Array.isArray(at) ? at[0] : at && at.x;
      const y = Array.isArray(at) ? at[1] : at && at.y;
      return { x: Number.isFinite(x) ? x : 0, y: Number.isFinite(y) ? y : 0 };
    } catch (e) {
      return { x: 0, y: 0 };
    }
  }

  _gone() {
    const w = this._window;
    return !w || (typeof w.isDestroyed === 'function' && w.isDestroyed());
  }

  /** Whether the window is focused now; only a window known to be focused counts. */
  _wasFocused() {
    try {
      return !this._gone() && typeof this._window.isFocused === 'function' && this._window.isFocused() === true;
    } catch (e) {
      return false;
    }
  }

  /**
   * Whether hiding the card would take the keyboard from the window. A keyed
   * card is asked itself, so hiding it never disturbs another card in use.
   */
  _holdsFocus(child) {
    if (!this._wasFocused()) return false;
    if (child.key === null || typeof child.wc.isFocused !== 'function') return true;
    try {
      return child.wc.isFocused() === true;
    } catch (e) {
      return false;
    }
  }

  /** Gives input back to the dashboard webContents, never focusing the window. */
  _refocus(focused) {
    if (!focused || this._gone()) return;
    try {
      const d = this._dashboard;
      if (d && !(d.isDestroyed && d.isDestroyed()) && typeof d.focus === 'function') d.focus();
    } catch (e) { /* nothing to give back to */ }
  }

  /** Whether the user can see the window: not hidden (tray) and not minimized. */
  _windowShown() {
    if (this._gone()) return false;
    const read = (name, fallback) => {
      try {
        const fn = this._window[name];
        return typeof fn === 'function' ? fn.call(this._window) === true : fallback;
      } catch (e) {
        return fallback;
      }
    };
    return read('isVisible', true) && !read('isMinimized', false);
  }

  _ensureSweep() {
    if (this._sweepTimer !== null || !this._pool.size) return;
    this._sweepTimer = this._timers.setTimeout(() => {
      this._sweepTimer = null;
      this.sweep();
      this._ensureSweep();
    }, TICK);
  }

  _stopSweep() {
    if (this._sweepTimer === null) return;
    try {
      this._timers.clearTimeout(this._sweepTimer);
    } catch (e) { /* already fired */ }
    this._sweepTimer = null;
  }

  _invalid(op, reason) {
    this._logged += 1;
    if (this._logged <= MAX_LOGGED) {
      const name = typeof op === 'string' ? op.slice(0, 32) : typeof op;
      this._log(`browser: dropped an invalid ${name} request (${reason})`);
      if (this._logged === MAX_LOGGED) this._log('browser: further invalid requests are dropped silently');
    }
  }

  _log(message) {
    try {
      const l = this._logger;
      if (typeof l === 'function') l(message);
      else if (l && typeof l.warn === 'function') l.warn(message);
      else if (l && typeof l.info === 'function') l.info(message);
    } catch (e) { /* logging never throws into main */ }
  }
}

module.exports = {
  BrowserCards,
  PARTITION,
  IDLE_TTL,
  KEYED_IDLE_TTL,
  TICK,
  BATCH,
  MAX_TITLE,
  WEB_PREFERENCES,
  place,
  configureProfile,
};
