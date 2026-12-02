'use strict';
// strip.rs / strip_msg.rs / accelerator.rs port: the Windows title strip.
//
// On Windows the main window is frameless (windowOptions). A bundled page
// (ui/strip.html) in its own WebContentsView across the top 34 px draws the
// icon, the title, the menu labels and the caption buttons; the dashboard view
// fills the rest. This module builds that view, lays both out, pushes window
// state into the page and answers its few commands (STRIP_CHANNELS), from the
// strip's own webContents only. macOS and Linux keep the native title bar.
//
// Differences from the WebView2 strip: the window is dragged by CSS
// `-webkit-app-region: drag` (a native caption, so double-click maximizes and
// Aero Snap work), and the maximize button is page DOM, so the Windows 11
// Snap Layouts flyout on hover is not available.
//
// attachTitleStrip({ window, dashboard, WebContentsView, ipcMain, Menu,
//   platform, nativeTheme, onMenu, onMinimize, log, preload?, page? })
//   -> null (not Windows) | { view, setTitle, setTheme, openMenu,
//      contentOffset, layout, state, dispose }

const nodePath = require('node:path');
const { pathToFileURL } = require('node:url');
const { safeSend, logger } = require('./bridge-util.cjs');

const STRIP_HEIGHT = 34;
const CAPTION_WIDTH = 46;
const COORD_MAX = 16384;
// The menu labels, in strip order. F10 and a lone Alt open the first.
const MENUS = Object.freeze(['File', 'Edit', 'Window', 'Help', 'Connection', 'View']);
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

// The BrowserWindow options the main window needs for the strip.
function windowOptions({ platform = process.platform } = {}) {
  return platform === 'win32' ? { frame: false } : {};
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
  constructor(title = 'Werkschaft') {
    this.value = { maximized: false, focused: true, title, theme: null };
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
  window, dashboard, WebContentsView, ipcMain, Menu, platform = process.platform, nativeTheme,
  onMenu, onMinimize, log, preload = PRELOAD, page = PAGE,
} = {}) {
  if (platform !== 'win32') return null;
  if (!window || !WebContentsView || !ipcMain) throw new TypeError('attachTitleStrip needs window, WebContentsView and ipcMain');
  const say = logger(log);
  const pageUrl = pathToFileURL(page).href;
  const dark = () => { try { return !!(nativeTheme && nativeTheme.shouldUseDarkColors); } catch { return false; } };
  let title = 'Werkschaft';
  try { title = window.getTitle() || title; } catch {}
  const state = new StripState(title);
  try {
    state.value.maximized = !!window.isMaximized();
    state.value.focused = typeof window.isFocused === 'function' ? !!window.isFocused() : true;
  } catch {}

  const view = new WebContentsView({
    webPreferences: {
      preload, contextIsolation: true, sandbox: true, nodeIntegration: false,
      devTools: false, spellcheck: false, webviewTag: false, navigateOnDragDrop: false,
    },
  });
  const strip = view.webContents;
  const dashboardContents = () => (dashboard && dashboard.webContents) || window.webContents || null;
  const focusDashboard = () => {
    try { const contents = dashboardContents(); if (contents && !contents.isDestroyed()) contents.focus(); } catch {}
  };
  const paint = (theme) => {
    try { view.setBackgroundColor(BACKGROUND[theme || (dark() ? 'dark' : 'light')]); } catch {}
  };
  paint(null);

  const send = (channel, value) => safeSend(strip, channel, value);
  const update = (change) => {
    const patch = state.update(change);
    if (patch) send(STRIP_CHANNELS.STATE, patch);
  };

  // Layout: the strip across the top, the dashboard below it.
  function layout() {
    let bounds;
    try { bounds = window.getContentBounds(); } catch { return; }
    const width = Math.max(0, bounds.width);
    const height = Math.max(0, bounds.height);
    try { view.setBounds({ x: 0, y: 0, width, height: Math.min(STRIP_HEIGHT, height) }); } catch {}
    if (dashboard && typeof dashboard.setBounds === 'function') {
      try { dashboard.setBounds({ x: 0, y: STRIP_HEIGHT, width, height: Math.max(0, height - STRIP_HEIGHT) }); } catch {}
    }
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
  // rejects asynchronously if the frame is swapped or disposed first; swallow
  // transient rejections and re-apply once the strip finishes loading.
  const applyZoomLimits = () => {
    try { Promise.resolve(strip.setVisualZoomLevelLimits(1, 1)).catch(() => {}); } catch {}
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
  listen(window, 'maximize', () => { update((s) => { s.maximized = true; }); layout(); });
  listen(window, 'unmaximize', () => { update((s) => { s.maximized = false; }); layout(); });
  listen(window, 'focus', () => update((s) => { s.focused = true; }));
  listen(window, 'blur', () => update((s) => { s.focused = false; }));
  listen(window, 'enter-full-screen', layout);
  listen(window, 'leave-full-screen', layout);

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
  const handlers = {
    [STRIP_CHANNELS.MINIMIZE]: () => {
      if (typeof onMinimize === 'function') { try { onMinimize('minimized'); } catch {} }
      focusDashboard();
      window.minimize();
    },
    [STRIP_CHANNELS.TOGGLE_MAXIMIZE]: () => {
      focusDashboard();
      if (window.isMaximized()) window.unmaximize();
      else window.maximize();
    },
    // The window's usual close path, which hides the app to the tray.
    [STRIP_CHANNELS.CLOSE]: () => window.close(),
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
  // the popup like a click does.
  function openMenu(name) {
    if (!MENUS.includes(name)) return false;
    return send(STRIP_CHANNELS.OPEN, name);
  }

  try { window.contentView.addChildView(view); } catch (error) { say(`Could not add the title strip: ${error && error.message ? error.message : error}`); }
  layout();
  const reportLoadError = (error) => say(`Could not load the title strip: ${error && error.message ? error.message : error}`);
  try { Promise.resolve(strip.loadFile(page)).catch(reportLoadError); } catch (error) { reportLoadError(error); }

  let disposed = false;
  return {
    view,
    state,
    layout,
    openMenu,
    contentOffset: () => ({ x: 0, y: disposed ? 0 : STRIP_HEIGHT }),
    setTitle: (text) => { if (typeof text === 'string') update((s) => { s.title = text; }); },
    setTheme: (theme) => {
      const value = theme === 'light' || theme === 'dark' ? theme : null;
      update((s) => { s.theme = value; });
      paint(value);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      for (const [channel, fn] of Object.entries(onCommand)) { try { ipcMain.removeListener(channel, fn); } catch {} }
      try { ipcMain.removeHandler(STRIP_CHANNELS.POPUP); } catch {}
      for (const [emitter, name, fn] of listeners) {
        try { (emitter.removeListener || emitter.off).call(emitter, name, fn); } catch {}
      }
      try { window.contentView.removeChildView(view); } catch {}
      try { if (!strip.isDestroyed()) strip.close(); } catch {}
    },
  };
}

module.exports = {
  STRIP_HEIGHT, CAPTION_WIDTH, MENUS, BACKGROUND, STRIP_CHANNELS,
  windowOptions, mnemonicMenu, AltTap, StripState, parsePopup, menuForInput, applicationSubmenu, attachTitleStrip,
};
