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
// exist; a card that stays off screen for `IDLE_TTL` is closed (its card
// opens it again when shown), so a page nobody sees does not keep running.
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
// Dropped from the Tauri port: the worker thread and main-thread dispatch
// (Electron calls are main-thread and non-reentrant-safe), the settle timer
// after history moves (Electron reports in-page navigations), the WebView2
// frame guard and WKWebView data-store identifier (one partition does both).

const guard = require('./browser-guard.cjs');
const crash = require('./crash-diagnostics.cjs');
const { parseRequest } = require('./browser-msg.cjs');
const { Slot, coalesce, visibilityChange, Pool } = require('./browser-batch.cjs');

const PARTITION = 'persist:ws-browser';
const MAX_TITLE = 200;
/** How long a card may stay off screen before it is closed, in ms. */
const IDLE_TTL = 60 * 1000;
/** How often the idle cards are looked for, in ms. */
const TICK = 5 * 1000;
/** The most queued requests applied in one batch. */
const BATCH = 256;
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

/** Whether the dashboard wants the card on screen: shown, and sized. */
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
   * @param {Function} [o.openExternal] accepted for the contract; popups load in the card (browser.rs parity)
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
      let focused = null;
      for (const [, child] of this._pool.drain()) {
        // Read before the first close of a shown card.
        if (child.shown === true && focused === null) focused = this._wasFocused();
        this._retire(child, 'closed');
      }
      // Input returns to the dashboard once, and only if a shown card could have held it.
      if (focused !== null) this._refocus(focused);
      this._stopSweep();
    } catch (e) {
      this._log(`browser: closeAll failed: ${e && e.message}`);
    }
  }

  /** Follows the dashboard's zoom factor for later placements (zoom.rs level; 1 = 100%). */
  setZoom(level) {
    this._zoom = Number.isFinite(level) && level > 0 ? level : null;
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

  /** Closes the cards off screen for `IDLE_TTL` (also run every `TICK`). */
  sweep(now = this._now()) {
    const seen = this._windowShown();
    const idle = [];
    for (const [id, child] of this._pool.entries()) {
      if (asked(child) && seen) {
        child.idleSince = null;
        continue;
      }
      if (child.idleSince === null) child.idleSince = now;
      if (now - child.idleSince >= IDLE_TTL) idle.push(id);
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
      default: return undefined;
    }
  }

  // --- requests ------------------------------------------------------------

  _open(r) {
    const { id } = r;
    const parsed = guard.parse(r.url, this._pin());
    if (parsed.code) return this._say({ id, event: 'error', code: parsed.code });
    const href = parsed.url.href;
    if (this._pool.contains(id)) {
      this._navigate(id, href);
      this._setBounds(id, r.bounds);
      return this._setVisible(id, r.visible);
    }
    const ses = this._profile();
    if (!ses) return this._say({ id, event: 'error', code: 'profile_unavailable' });
    const rect = this._place(r.bounds);
    let child;
    try {
      const view = new this._View({ webPreferences: { ...WEB_PREFERENCES, session: ses } });
      child = {
        id, view, wc: view.webContents, url: href, title: '', loading: true,
        back: false, forward: false, rect, visible: r.visible, shown: null, idleSince: null,
        blockedNow: null, crashed: false, unresponsive: false,
      };
      this._wire(child);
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
    if (evicted) this._closeShown(evicted[1], 'evicted');
    this._applyVisibility(child);
    this._load(child, href);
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
    this._load(child, href);
    this._announce(child);
  }

  _setBounds(id, bounds) {
    const rect = this._place(bounds);
    const child = this._pool.touch(id);
    if (!child) return;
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
    const focused = hiding && this._wasFocused();
    if (this._applyVisibility(child) === false) this._refocus(focused);
  }

  _step(id, op) {
    const child = this._pool.touch(id);
    if (!child) return;
    const wc = child.wc;
    const history = wc.navigationHistory;
    if (op === 'reload') {
      const wasCrashed = child.crashed;
      child.crashed = false;
      child.unresponsive = false;
      if (wasCrashed) {
        child.loading = true;
        if (typeof wc.getURL === 'function' && (!wc.getURL() || wc.getURL() === 'about:blank') && child.url) {
          this._load(child, child.url);
        } else {
          wc.reload();
        }
        this._announce(child);
      } else {
        wc.reload();
      }
      return;
    }
    if (child.crashed) return;
    if (op === 'goBack') (history && history.goBack ? history.goBack() : wc.goBack());
    else (history && history.goForward ? history.goForward() : wc.goForward());
  }

  _close(id) {
    if (!this._pool.touch(id)) return;
    this._closeShown(this._pool.remove(id), 'closed');
    if (!this._pool.size) this._stopSweep();
  }

  /** Retires one card, giving input back if it was shown and the window focused. */
  _closeShown(child, reason) {
    const wasShown = child.shown === true;
    const focused = wasShown && this._wasFocused();
    this._retire(child, reason);
    if (wasShown) this._refocus(focused);
  }

  /**
   * Shows or hides the card as the dashboard asked, and starts or ends its
   * time off screen. The view is touched only when that changes; the shown
   * state is recorded only once applied, so a failure is tried again.
   */
  _applyVisibility(child) {
    const want = asked(child);
    if (want) child.idleSince = null;
    else if (child.idleSince === null) child.idleSince = this._now();
    const change = visibilityChange(child.shown, want && !this._suppressed);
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

  // --- the card's page -----------------------------------------------------

  _wire(child) {
    const wc = child.wc;
    require('./companion-shortcut.cjs').attachCompanionShortcut(wc, this._dashboard);
    const live = () => this._pool.peek(child.id) === child;
    const focusedLive = () => live() && !child.crashed && child.shown && typeof wc.isFocused === 'function' && wc.isFocused();
    require('./card-reload-shortcut.cjs').attachNativeCardReload(wc, {
      platform: this._platform,
      allowed: focusedLive,
    });
    this._onTraceInput?.(wc, focusedLive);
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
    };
    wc.on('did-start-loading', loading(true));
    wc.on('did-stop-loading', loading(false));
    wc.on('did-navigate', () => live() && !child.crashed && this._refresh(child));
    wc.on('did-navigate-in-page', (_event, _url, isMainFrame) => {
      if (isMainFrame !== false && live() && !child.crashed) this._refresh(child);
    });
    wc.on('did-fail-load', (_event, code, _description, _url, isMainFrame) => {
      if (isMainFrame !== false && code !== -3 && live() && !child.crashed) this._refresh(child);
    });
    wc.on('page-title-updated', (_event, title) => {
      if (!live() || child.crashed) return;
      child.title = guard.clip(typeof title === 'string' ? title : '', MAX_TITLE);
      this._refresh(child);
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

  /** Reads the engine's own URL and history flags, then reports them. */
  _refresh(child) {
    const wc = child.wc;
    try {
      const url = wc.getURL();
      if (typeof url === 'string' && url) child.url = guard.clip(url, guard.MAX_URL);
      const history = wc.navigationHistory;
      child.back = !!(history && history.canGoBack ? history.canGoBack() : wc.canGoBack && wc.canGoBack());
      child.forward = !!(history && history.canGoForward ? history.canGoForward() : wc.canGoForward && wc.canGoForward());
    } catch (e) {
      this._log(`browser: state read failed: ${e && e.message}`);
    }
    this._announce(child);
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
    });
  }

  /** Closes the card and tells its card; giving input back is the caller's. */
  _retire(child, reason) {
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
    let zoom = this._zoom;
    if (zoom === null) {
      try {
        zoom = this._dashboard && this._dashboard.getZoomFactor ? this._dashboard.getZoomFactor() : 1;
      } catch (e) {
        zoom = 1;
      }
    }
    let offset = { x: 0, y: 0 };
    try {
      const at = this._contentOffset();
      const x = Array.isArray(at) ? at[0] : at && at.x;
      const y = Array.isArray(at) ? at[1] : at && at.y;
      offset = { x: Number.isFinite(x) ? x : 0, y: Number.isFinite(y) ? y : 0 };
    } catch (e) { /* no offset */ }
    return place(bounds, zoom, offset);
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
  TICK,
  BATCH,
  MAX_TITLE,
  WEB_PREFERENCES,
  place,
  configureProfile,
};
