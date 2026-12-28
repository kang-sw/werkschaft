'use strict';
// Windows OS overlay and Linux frameless custom controls, with a legacy strip fallback negotiated per document.
const nodePath = require('node:path');
const { pathToFileURL } = require('node:url');
const { safeSend, logger } = require('./bridge-util.cjs');
const { UNRESPONSIVE_THRESHOLD_MS, createFailureCap } = require('./renderer-recovery.cjs');

const STRIP_HEIGHT = 34;
const CAPTION_WIDTH = 46;
const COORD_MAX = 16384;
// The menu labels, in strip order. F10 and a lone Alt open the first.
const MENUS = Object.freeze(['File', 'Edit', 'Window', 'Connection', 'View', 'Diagnostics']);
const BACKGROUND = Object.freeze({ dark: '#141518', light: '#f3f3f0' });
const STRIP_CHANNELS = Object.freeze({
  POPUP: 'ws:strip:popup',
  MINIMIZE: 'ws:strip:minimize',
  TOGGLE_MAXIMIZE: 'ws:strip:toggle-maximize',
  CLOSE: 'ws:strip:close',
  STATE: 'ws:strip:state',
  OPEN: 'ws:strip:open',
});
const UI_DIR = nodePath.join(__dirname, '..', 'ui');
const PAGE = nodePath.join(UI_DIR, 'strip.html');
const PRELOAD = nodePath.join(__dirname, 'strip-preload.cjs');

// The BrowserWindow options the main window needs for unified/legacy chrome.
function windowOptions({ platform = process.platform } = {}) {
  if (platform === 'win32') return { titleBarStyle: 'hidden', titleBarOverlay: { height: STRIP_HEIGHT } };
  if (platform === 'linux') return { frame: false };
  return {};
}

// Whether setMenuBarVisibility(true) shows a usable native menu row: only on a
// framed Windows/Linux window with a visible title bar. With today's
// windowOptions this is always false for the owned strip (win32 hidden
// titlebar, linux frameless); it stays as the (7360) forward hook, and the
// dashboard Alt/F10 popup is the effective fallback.
function nativeMenuBarEffective({ platform = process.platform, options = windowOptions({ platform }) } = {}) {
  if (platform !== 'win32' && platform !== 'linux') return false;
  const value = options || {};
  return !(value.frame === false || value.titleBarStyle === 'hidden' || value.titleBarStyle === 'hiddenInset');
}

// The menu Alt plus `letter` opens: each menu's first letter, all distinct.
function mnemonicMenu(letter) {
  if (typeof letter !== 'string' || letter.length !== 1) return null;
  const upper = letter.toUpperCase();
  return MENUS.find((menu) => menu.startsWith(upper)) || null;
}

// Opens the File menu when Alt is pressed and released with no other key
// between, as a native menu bar does. Any other key cancels.
class AltTap {
  constructor() { this.pending = false; }
  altDown(repeat) { if (!repeat) this.pending = true; }
  otherKey() { this.pending = false; }
  altUp() {
    const tap = this.pending;
    this.pending = false;
    return tap;
  }
}

// strip_msg.rs State: what the strip page shows. `update` answers the patch
// of changed keys (null when nothing changed).
class StripState {
  constructor(title = 'Werkschaft', { customCaps = false } = {}) {
    this.value = { maximized: false, focused: true, title, theme: null, customCaps: customCaps === true };
  }
  json() { return { ...this.value }; }
  update(change) {
    const before = this.json();
    change(this.value);
    const patch = {};
    for (const [key, value] of Object.entries(this.value)) if (before[key] !== value) patch[key] = value;
    return Object.keys(patch).length ? patch : null;
  }
}

// A popup request from the page: a known menu at finite in-window logical
// coordinates, or null.
function parsePopup(payload) {
  if (!payload || typeof payload !== 'object') return null;
  const { menu, x, y } = payload;
  const within = (v) => typeof v === 'number' && Number.isFinite(v) && v >= 0 && v <= COORD_MAX;
  if (!MENUS.includes(menu) || !within(x) || !within(y)) return null;
  return { menu, x: Math.round(x), y: Math.round(y) };
}

// The key handling of the dashboard and the strip (before-input-event):
// answers the menu to open, if any, given the AltTap state.
function menuForInput(tap, input) {
  if (!input || typeof input !== 'object') return null;
  const key = String(input.key || '');
  if (input.type === 'keyDown') {
    if (key === 'Alt') {
      tap.altDown(input.isAutoRepeat === true);
      return null;
    }
    tap.otherKey();
    if (key === 'F10' && !input.control && !input.shift && !input.alt && !input.meta) return MENUS[0];
    if (input.alt && !input.control && !input.meta && !input.shift) {
      const letter = /^Key([A-Z])$/.exec(String(input.code || ''));
      return mnemonicMenu(letter ? letter[1] : key);
    }
    return null;
  }
  if (input.type === 'keyUp' && key === 'Alt') return tap.altUp() ? MENUS[0] : null;
  return null;
}

// The application menu's submenu labelled `name` ('&File' counts as 'File').
function applicationSubmenu(Menu, name) {
  try {
    const menu = Menu && typeof Menu.getApplicationMenu === 'function' ? Menu.getApplicationMenu() : null;
    const item = menu && menu.items.find((entry) => entry.submenu && String(entry.label || '').replace(/&/g, '') === name);
    return item ? item.submenu : null;
  } catch {
    return null;
  }
}

function attachTitleStrip({
  window, WebContentsView, ipcMain, Menu, platform = process.platform,
  isTitlebarSender = () => false, onMenu, onMinimize, onTraceInput, log, preload = PRELOAD, page = PAGE,
  timers = { setTimeout, clearTimeout }, now = Date.now, unresponsiveMs = UNRESPONSIVE_THRESHOLD_MS,
  menuBarEffective = nativeMenuBarEffective({ platform, options: windowOptions({ platform }) }), onFallback, onLayout,
} = {}) {
  if (platform !== 'win32' && platform !== 'linux') return null;
  if (!window || !WebContentsView || !ipcMain) throw new TypeError('attachTitleStrip needs window, WebContentsView and ipcMain');
  const say = logger(log);
  // Suppress the native menu row without enabling Electron's Alt auto-hide path.
  try { window.setMenuBarVisibility(false); } catch {}
  const pageUrl = pathToFileURL(page).href;
  let unified = false;
  let attached = false;
  let reported = false;
  let menuAnchor = null;
  let failedOver = false;
  let disposed = false;
  let theme = null;
  let title = 'Werkschaft';
  try { title = window.getTitle() || title; } catch {}
  const state = new StripState(title, { customCaps: platform === 'linux' });
  try {
    state.value.maximized = !!window.isMaximized();
    state.value.focused = typeof window.isFocused === 'function' ? !!window.isFocused() : true;
  } catch {}

  const view = new WebContentsView({
    webPreferences: {
      preload, contextIsolation: true, sandbox: true, nodeIntegration: false,
      // Internal title strip only: app-menu inspection targets the dashboard.
      devTools: false, spellcheck: false, webviewTag: false, navigateOnDragDrop: false,
    },
  });
  const strip = view.webContents;
  const detachTrace = onTraceInput?.(strip);
  require('./companion-shortcut.cjs').attachCompanionShortcut(strip, window.webContents, platform);
  require('./frontend-dump-shortcut.cjs').attachFrontendDumpShortcut(strip, window.webContents);
  const dashboardContents = () => window.webContents || null;
  const focusDashboard = () => {
    try { const contents = dashboardContents(); if (contents && !contents.isDestroyed()) contents.focus(); } catch {}
  };
  const paint = (theme) => {
    try { view.setBackgroundColor(BACKGROUND[theme === 'light' ? 'light' : 'dark']); } catch {}
  };
  paint(null);

  const send = (channel, value) => safeSend(strip, channel, value);
  const update = (change) => {
    const patch = state.update(change);
    if (patch) send(STRIP_CHANNELS.STATE, patch);
  };

  // The title row's height may have changed: whatever sits below re-reads topInset.
  const notifyLayout = () => {
    if (typeof onLayout === 'function') { try { onLayout(); } catch {} }
  };

  // A hidden child can still contribute a native Windows drag region. Keep
  // the fallback detached until a document needs it, and remove it entirely
  // for unified chrome. The dashboard stays in the window's own webContents.
  function layout() {
    const fallback = !unified && reported && !failedOver;
    try {
      if (fallback && !attached) {
        window.contentView.addChildView(view);
        attached = true;
      } else if (!fallback && attached) {
        window.contentView.removeChildView(view);
        attached = false;
      }
    } catch (error) { say(`Could not update the title strip: ${error && error.message ? error.message : error}`); }
    if (attached) {
      try {
        const bounds = window.getContentBounds();
        view.setBounds({ x: 0, y: 0, width: Math.max(0, bounds.width), height: STRIP_HEIGHT });
      } catch {}
    }
    notifyLayout();
  }

  const titlebarState = () => {
    let zoom = 1;
    try { zoom = dashboardContents().getZoomFactor() || 1; } catch {}
    // Linux caption controls are page DOM and scale with zoom; Windows OS overlay stays in DIPs.
    const inset = platform === 'linux' ? 3 * CAPTION_WIDTH : 3 * CAPTION_WIDTH / zoom;
    return { inset, height: 36, maximized: state.value.maximized };
  };
  function syncTitlebar() {
    const value = titlebarState();
    if (platform === 'win32') {
      let zoom = 1;
      try { zoom = dashboardContents().getZoomFactor() || 1; } catch {}
      const tone = theme === 'light' ? 'light' : 'dark';
      try { window.setTitleBarOverlay({
        height: unified ? Math.round(36 * zoom) : STRIP_HEIGHT,
        color: unified ? (tone === 'dark' ? '#111216' : '#e7e7e2') : BACKGROUND[tone],
        symbolColor: tone === 'dark' ? '#a2a6ad' : '#5f646b',
      }); } catch {}
    }
    if (unified) safeSend(dashboardContents(), 'ws:titlebar:state', value);
    notifyLayout();
    return value;
  }

  // Hardening: a fixed bundled document. No navigation away, no new windows,
  // no zoom, no context menu (the page prevents it as well).
  const listeners = [];
  const listen = (emitter, name, fn) => {
    if (!emitter || typeof emitter.on !== 'function') return;
    emitter.on(name, fn);
    listeners.push([emitter, name, fn]);
  };
  try { strip.setWindowOpenHandler(() => ({ action: 'deny' })); } catch {}
  // Electron's setVisualZoomLevelLimits resolves against RenderFrameMain and
  // rejects asynchronously if the frame is swapped or disposed first; suppress
  // only expected transient disposal/destroyed errors and re-apply on load.
  const isTransientZoomError = (error) => {
    try { if (strip.isDestroyed()) return true; } catch { return true; }
    const message = String(error && error.message ? error.message : error || '');
    return /render frame was disposed|frame.*disposed|object has been destroyed|was destroyed/i.test(message);
  };
  const reportZoomError = (error) => {
    if (isTransientZoomError(error)) return;
    say(`Could not lock the title strip zoom: ${error && error.message ? error.message : error}`);
  };
  const applyZoomLimits = () => {
    try { if (strip.isDestroyed()) return; } catch { return; }
    try { Promise.resolve(strip.setVisualZoomLevelLimits(1, 1)).catch(reportZoomError); } catch (error) { reportZoomError(error); }
  };
  applyZoomLimits();
  listen(strip, 'will-navigate', (event, url) => {
    const target = typeof url === 'string' ? url : event && event.url;
    if (target !== pageUrl) event.preventDefault();
  });
  listen(strip, 'will-redirect', (event) => event.preventDefault());
  listen(strip, 'zoom-changed', () => { try { strip.setZoomLevel(0); } catch {} });
  listen(strip, 'did-finish-load', () => {
    applyZoomLimits();
    send(STRIP_CHANNELS.STATE, state.json());
  });

  // Recovery (261224): a crashed, hung or failed strip renderer is reloaded
  // into a fresh renderer up to 3 times a minute (did-finish-load resends the
  // state); past that the strip is dropped for good and the native menu row
  // (where effective) or the dashboard Alt/F10 popup takes over.
  const reportLoadError = (error) => say(`Could not load the title strip: ${error && error.message ? error.message : error}`);
  const loadStrip = () => {
    try { Promise.resolve(strip.loadFile(page)).catch(reportLoadError); } catch (error) { reportLoadError(error); }
  };
  const cap = createFailureCap({ now });
  let hangTimer = null;
  const clearHang = () => {
    if (hangTimer === null) return;
    const id = hangTimer;
    hangTimer = null;
    try { timers.clearTimeout(id); } catch {}
  };
  function stripFailure(reason, detail = reason) {
    if (disposed || failedOver) return;
    clearHang();
    if (cap.record()) {
      say(`Title strip renderer ${detail}; reloading it`);
      loadStrip();
      return;
    }
    failedOver = true;
    layout();
    // Free the dropped renderer; send/safeSend and dispose skip a destroyed strip.
    try { if (!strip.isDestroyed()) strip.close(); } catch {}
    // menuBarEffective is false for every owned strip today (see
    // nativeMenuBarEffective); the popup in openMenu is the live fallback.
    if (menuBarEffective) { try { window.setMenuBarVisibility(true); } catch {} }
    say(`Title strip renderer ${detail} again; using the ${menuBarEffective ? 'native menu bar' : 'in-window menu popup'}`);
    if (typeof onFallback === 'function') { try { onFallback(reason); } catch {} }
  }
  listen(strip, 'render-process-gone', (_event, details) =>
    stripFailure('render-process-gone', `gone (${(details && details.reason) || 'unknown'})`));
  listen(strip, 'did-fail-load', (_event, errorCode, description, _url, isMainFrame) => {
    if (isMainFrame !== true || !errorCode || errorCode === -3) return;
    stripFailure('did-fail-load', `failed to load (${errorCode} ${description || ''})`.trim());
  });
  listen(strip, 'unresponsive', () => {
    if (disposed || failedOver || hangTimer !== null) return;
    hangTimer = timers.setTimeout(() => {
      hangTimer = null;
      if (disposed || failedOver) return;
      // The resulting render-process-gone counts and recreates.
      try { strip.forcefullyCrashRenderer(); } catch (error) {
        say(`Could not restart the hung title strip: ${error && error.message ? error.message : error}`);
        stripFailure('unresponsive');
      }
    }, unresponsiveMs);
  });
  listen(strip, 'responsive', clearHang);

  // Keys: a lone Alt tap, F10 and Alt+letter open a menu, from either view.
  const tap = new AltTap();
  const onKey = (event, input) => {
    const menu = menuForInput(tap, input);
    if (menu) {
      if (event && typeof event.preventDefault === 'function') event.preventDefault();
      openMenu(menu);
    }
  };
  listen(strip, 'before-input-event', onKey);
  const dash = dashboardContents();
  if (dash && dash !== strip) listen(dash, 'before-input-event', onKey);

  listen(window, 'resize', layout);
  listen(window, 'maximize', () => { update((s) => { s.maximized = true; }); layout(); syncTitlebar(); });
  listen(window, 'unmaximize', () => { update((s) => { s.maximized = false; }); layout(); syncTitlebar(); });
  listen(window, 'focus', () => update((s) => { s.focused = true; }));
  listen(window, 'blur', () => update((s) => { s.focused = false; }));
  listen(window, 'enter-full-screen', layout);
  listen(window, 'leave-full-screen', layout);

  // A report is accepted only from this view's current top frame. Local
  // pages use a separate init channel; the dashboard is pinned by ws:init.
  const fromDashboard = (event) => {
    try {
      const wc = dashboardContents();
      return !!wc && !wc.isDestroyed() && !!event && event.sender === wc && event.senderFrame === wc.mainFrame &&
        (localUrls.includes(event.senderFrame.url) || isTitlebarSender(event.senderFrame.url));
    } catch { return false; }
  };
  const localUrls = ['index.html', 'python-missing.html'].map((name) => pathToFileURL(nodePath.join(UI_DIR, name)).href);
  const localInit = (event) => {
    event.returnValue = fromDashboard(event) && localUrls.includes(event.senderFrame.url) ? { platform } : null;
  };
  ipcMain.on('ws:titlebar:local-init', localInit);
  const anchorReport = (event, point) => {
    if (fromDashboard(event) && unified && point && [point.x, point.y].every((v) => Number.isFinite(v) && v >= 0 && v <= COORD_MAX)) menuAnchor = { x: point.x, y: point.y };
  };
  const themeReport = (event, value) => {
    if (!fromDashboard(event) || !['dark', 'light'].includes(value)) return;
    theme = value;
    paint(value);
    update((s) => { s.theme = value; });
    syncTitlebar();
  };
  ipcMain.on('ws:titlebar:anchor', anchorReport);
  ipcMain.on('ws:titlebar:theme', themeReport);
  ipcMain.handle('ws:titlebar:report', (event, marker) => {
    if (!fromDashboard(event)) return null;
    reported = true;
    unified = marker === true;
    layout();
    return { platform, unified, ...syncTitlebar() };
  });
  ipcMain.handle('ws:titlebar:popup', (event, payload) => {
    if (!fromDashboard(event) || !unified) return false;
    if (!payload || ![payload.x, payload.y].every((v) => Number.isFinite(v) && v >= 0 && v <= COORD_MAX)) return false;
    const menu = Menu && Menu.getApplicationMenu();
    if (!menu) return false;
    let zoom = 1;
    try { zoom = dashboardContents().getZoomFactor() || 1; } catch {}
    focusDashboard();
    menu.popup({ window, x: Math.round(payload.x * zoom), y: Math.round(payload.y * zoom) });
    return true;
  });
  // did-navigate is main-frame, cross-document commit only. A provisional
  // navigation may be cancelled, become a download, or return 204: in those
  // cases the current document and its unified attribute remain alive.
  // The preload reports at DOMContentLoaded, after this commit notification.
  // BrowserCards are closed by wireContents on cross-document navigation
  // start, so no surviving cards need an offset update here.
  listen(dash, 'did-navigate', () => {
    unified = false;
    reported = false;
    menuAnchor = null;
    theme = null;
    layout();
    syncTitlebar();
  });
  listen(dash, 'dom-ready', () => {
    if (!reported) { unified = false; reported = true; layout(); }
    syncTitlebar();
  });

  // Commands, from the strip's own webContents only.
  const fromStrip = (event) => {
    try {
      return !!event && event.sender === strip && (!event.senderFrame || event.senderFrame === strip.mainFrame);
    } catch {
      return false;
    }
  };
  const menuFor = (name) => {
    if (typeof onMenu === 'function') {
      try {
        const menu = onMenu(name);
        if (menu && typeof menu.popup === 'function') return menu;
      } catch {}
    }
    return applicationSubmenu(Menu, name);
  };
  const actions = {
    minimize: () => {
      if (typeof onMinimize === 'function') { try { onMinimize('minimized'); } catch {} }
      focusDashboard();
      window.minimize();
    },
    'toggle-maximize': () => {
      focusDashboard();
      if (window.isMaximized()) window.unmaximize();
      else window.maximize();
    },
    // The window's usual close path, which hides the app to the tray.
    close: () => window.close(),
  };
  ipcMain.handle('ws:titlebar:command', (event, command) => {
    if (platform !== 'linux' || !unified || !fromDashboard(event)) return false;
    const fn = typeof command === 'string' && Object.prototype.hasOwnProperty.call(actions, command) ? actions[command] : null;
    if (!fn) return false;
    try { fn(); return true; } catch (error) {
      say(`Titlebar command ${command} failed: ${error && error.message ? error.message : error}`);
      return false;
    }
  });
  const handlers = {
    [STRIP_CHANNELS.MINIMIZE]: actions.minimize,
    [STRIP_CHANNELS.TOGGLE_MAXIMIZE]: actions['toggle-maximize'],
    [STRIP_CHANNELS.CLOSE]: actions.close,
  };
  const onCommand = {};
  for (const [channel, fn] of Object.entries(handlers)) {
    onCommand[channel] = (event) => {
      if (!fromStrip(event)) return;
      try { fn(); } catch (error) { say(`Title strip command failed: ${error && error.message ? error.message : error}`); }
    };
    ipcMain.on(channel, onCommand[channel]);
  }
  ipcMain.handle(STRIP_CHANNELS.POPUP, (event, payload) => {
    if (!fromStrip(event)) return false;
    const request = parsePopup(payload);
    if (!request) return false;
    const menu = menuFor(request.menu);
    if (!menu) return false;
    // The Edit items act on whatever has the keyboard focus, so that is the
    // dashboard while the menu is open and after it closes.
    focusDashboard();
    return new Promise((resolve) => {
      try {
        menu.popup({ window, x: request.x, y: request.y, callback: () => { focusDashboard(); resolve(true); } });
      } catch (error) {
        say(`Could not open the ${request.menu} menu: ${error && error.message ? error.message : error}`);
        focusDashboard();
        resolve(false);
      }
    });
  });

  // Opens a menu from the keyboard: the page measures its label and asks for
  // the popup like a click does. Once the strip failed over, the dashboard
  // pops the application submenu itself below the strip's former row.
  function openMenu(name) {
    if (!MENUS.includes(name)) return false;
    if (!unified && failedOver) {
      let menu = menuFor(name);
      try { if (!menu && Menu && typeof Menu.getApplicationMenu === 'function') menu = Menu.getApplicationMenu(); } catch {}
      if (!menu || typeof menu.popup !== 'function') return false;
      focusDashboard();
      try { menu.popup({ window, x: 0, y: STRIP_HEIGHT }); } catch (error) {
        say(`Could not open the ${name} menu: ${error && error.message ? error.message : error}`);
        return false;
      }
      return true;
    }
    if (unified) {
      const menu = Menu && Menu.getApplicationMenu();
      if (!menu) return false;
      focusDashboard();
      const anchor = menuAnchor || { x: 0, y: 36 };
      const zoom = dashboardContents().getZoomFactor?.() || 1;
      menu.popup({ window, x: Math.round(anchor.x * zoom), y: Math.round(anchor.y * zoom) });
      return true;
    }
    return send(STRIP_CHANNELS.OPEN, name);
  }

  layout();
  syncTitlebar();
  loadStrip();

  return {
    view,
    state,
    get failedOver() { return failedOver; },
    // The title row's height in DIP: the fallback strip, or the page's own row.
    get topInset() {
      if (disposed) return 0;
      if (attached) return STRIP_HEIGHT;
      if (!unified || failedOver) return 0;
      let zoom = 1;
      try { zoom = dashboardContents().getZoomFactor() || 1; } catch {}
      return Math.round(36 * zoom);
    },
    layout,
    openMenu,
    syncTitlebar,
    setTitle: (text) => { if (typeof text === 'string') update((s) => { s.title = text; }); },
    setTheme: (next) => {
      const value = next === 'light' || next === 'dark' ? next : null;
      theme = value;
      update((s) => { s.theme = value; });
      paint(value);
      syncTitlebar();
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      clearHang();
      detachTrace?.();
      ipcMain.removeListener('ws:titlebar:local-init', localInit);
      ipcMain.removeListener('ws:titlebar:anchor', anchorReport);
      ipcMain.removeListener('ws:titlebar:theme', themeReport);
      ipcMain.removeHandler('ws:titlebar:report');
      ipcMain.removeHandler('ws:titlebar:popup');
      ipcMain.removeHandler('ws:titlebar:command');
      for (const [channel, fn] of Object.entries(onCommand)) { try { ipcMain.removeListener(channel, fn); } catch {} }
      try { ipcMain.removeHandler(STRIP_CHANNELS.POPUP); } catch {}
      for (const [emitter, name, fn] of listeners) {
        try { (emitter.removeListener || emitter.off).call(emitter, name, fn); } catch {}
      }
      try { if (attached) window.contentView.removeChildView(view); } catch {}
      attached = false;
      try { if (!strip.isDestroyed()) strip.close(); } catch {}
    },
  };
}

module.exports = {
  STRIP_HEIGHT, CAPTION_WIDTH, MENUS, BACKGROUND, STRIP_CHANNELS,
  windowOptions, nativeMenuBarEffective, mnemonicMenu, AltTap, StripState, parsePopup, menuForInput, applicationSubmenu, attachTitleStrip,
};
