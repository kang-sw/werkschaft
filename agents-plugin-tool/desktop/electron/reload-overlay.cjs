'use strict';
// Native WebContentsView translucent reload overlay displayed above an active
// dashboard during external or in-place background-service reloads so in-flight
// dashboard DOM and unsaved drafts remain intact.
//
// No direct 'electron' import: window, WebContentsView, and ipcMain are
// injected so Node unit tests exercise lifecycle, IPC gating, and z-order
// raising without launching Electron.

const nodePath = require('node:path');
const { pathToFileURL } = require('node:url');
const { safeSend, logger } = require('./bridge-util.cjs');
const { resolveLocale, splashStrings } = require('./i18n.cjs');

const OVERLAY_CHANNELS = Object.freeze({
  INIT: 'ws:reload-overlay:init', // sendSync -> null | { locale, strings, state }
  STATE: 'ws:reload-overlay:state', // main -> overlay: OverlayState
  ACTION: 'ws:reload-overlay:action', // overlay -> main: 'retry' | 'connect-view' | 'reload-now'
});
const OVERLAY_ACTIONS = Object.freeze(['retry', 'connect-view', 'reload-now']);
const OVERLAY_MODES = Object.freeze(['reloading', 'draining', 'indeterminate', 'failed', 'draft-veto']);

const UI_DIR = nodePath.join(__dirname, '..', 'ui');
const OVERLAY_PAGE = nodePath.join(UI_DIR, 'reload-overlay.html');
const OVERLAY_PRELOAD = nodePath.join(__dirname, 'reload-overlay-preload.cjs');

function normalizeOverlayState(input) {
  const src = input && typeof input === 'object' ? input : {};
  const mode = typeof src.mode === 'string' && OVERLAY_MODES.includes(src.mode) ? src.mode : 'reloading';
  const stage = typeof src.stage === 'string' && src.stage.trim() ? src.stage.trim() : null;
  const seq = Number.isInteger(src.seq) && src.seq >= 0 ? src.seq : null;
  const total = Number.isInteger(src.total) && src.total >= 0 ? src.total : null;
  const reason = typeof src.reason === 'string' && src.reason.trim() ? src.reason.trim().slice(0, 240) : null;
  const canConnectView = src.canConnectView !== false;
  const canReloadNow = src.canReloadNow !== false;
  return { mode, stage, seq, total, reason, canConnectView, canReloadNow };
}

function createReloadOverlay({
  window, WebContentsView, ipcMain, locale = 'en', onAction, onVisibilityChange,
  getTopInset = () => 0, log, page = OVERLAY_PAGE, preload = OVERLAY_PRELOAD,
} = {}) {
  if (!window || !WebContentsView || !ipcMain) {
    throw new TypeError('createReloadOverlay needs window, WebContentsView and ipcMain');
  }
  const say = logger(log);
  const pageUrl = pathToFileURL(page).href;
  let view = null;
  let wc = null;
  let visible = false;
  let attached = false;
  let disposed = false;
  let state = normalizeOverlayState({ mode: 'reloading' });

  const windowGone = () => {
    try { return !window || (typeof window.isDestroyed === 'function' && window.isDestroyed()); } catch { return true; }
  };
  const wcAlive = () => {
    try { return !!wc && !(typeof wc.isDestroyed === 'function' && wc.isDestroyed()); } catch { return false; }
  };
  const fromOverlay = (event) => {
    try {
      return !disposed && visible && wcAlive() && !!event && event.sender === wc &&
        (!event.senderFrame || event.senderFrame === wc.mainFrame);
    } catch { return false; }
  };

  function topInset() {
    try {
      const value = typeof getTopInset === 'function' ? getTopInset() : 0;
      return Number.isFinite(value) && value > 0 ? Math.round(value) : 0;
    } catch { return 0; }
  }

  function layout() {
    if (!visible || !attached || !view || windowGone()) return;
    let bounds;
    try { bounds = window.getContentBounds(); } catch { return; }
    if (!bounds) return;
    const inset = topInset();
    const width = Math.max(0, Math.round(bounds.width || 0));
    const height = Math.max(0, Math.round((bounds.height || 0) - inset));
    try { view.setBounds({ x: 0, y: inset, width, height }); } catch {}
  }

  function attachTop() {
    if (!view || windowGone() || !window.contentView) return;
    try {
      if (attached && typeof window.contentView.removeChildView === 'function') {
        window.contentView.removeChildView(view);
      }
      window.contentView.addChildView(view);
      attached = true;
    } catch (error) {
      say(`Could not attach reload overlay: ${error && error.message ? error.message : error}`);
    }
  }

  function pushState() {
    if (!visible || !wcAlive()) return false;
    return safeSend(wc, OVERLAY_CHANNELS.STATE, state);
  }

  function destroyView() {
    if (view && attached && !windowGone() && window.contentView) {
      try { window.contentView.removeChildView(view); } catch {}
    }
    attached = false;
    const target = wc;
    view = null;
    wc = null;
    if (target) {
      try {
        if (!(typeof target.isDestroyed === 'function' && target.isDestroyed())) {
          if (typeof target.close === 'function') target.close();
          else if (typeof target.destroy === 'function') target.destroy();
        }
      } catch {}
    }
  }

  function ensureView() {
    if (view && wcAlive()) return true;
    destroyView();
    try {
      view = new WebContentsView({
        webPreferences: {
          preload,
          contextIsolation: true,
          sandbox: true,
          nodeIntegration: false,
          nodeIntegrationInSubFrames: false,
          nodeIntegrationInWorker: false,
          devTools: false,
          spellcheck: false,
          webviewTag: false,
          navigateOnDragDrop: false,
        },
      });
      wc = view.webContents;
      // Transparent background so the overlay CSS translucent scrim reveals
      // the underlying live dashboard without clobbering DOM or drafts.
      if (typeof view.setBackgroundColor === 'function') {
        try { view.setBackgroundColor('#00000000'); } catch {}
      }
      try { wc.setWindowOpenHandler(() => ({ action: 'deny' })); } catch {}
      if (typeof wc.on === 'function') {
        wc.on('will-navigate', (event, url) => {
          const target = typeof url === 'string' ? url : event && event.url;
          if (target !== pageUrl && event && typeof event.preventDefault === 'function') event.preventDefault();
        });
        wc.on('will-redirect', (event) => {
          if (event && typeof event.preventDefault === 'function') event.preventDefault();
        });
        wc.on('did-finish-load', () => {
          pushState();
        });
      }
      if (typeof wc.loadFile === 'function') {
        Promise.resolve(wc.loadFile(page)).catch((error) => {
          say(`Could not load reload overlay: ${error && error.message ? error.message : error}`);
        });
      } else if (typeof wc.loadURL === 'function') {
        Promise.resolve(wc.loadURL(pageUrl)).catch((error) => {
          say(`Could not load reload overlay: ${error && error.message ? error.message : error}`);
        });
      }
      return true;
    } catch (error) {
      say(`Could not create reload overlay: ${error && error.message ? error.message : error}`);
      destroyView();
      return false;
    }
  }

  const onInit = (event) => {
    if (!fromOverlay(event)) {
      event.returnValue = null;
      return;
    }
    const loc = resolveLocale(locale);
    event.returnValue = {
      locale: loc,
      strings: splashStrings(loc),
      state,
    };
  };

  const onOverlayAction = (event, action) => {
    if (!fromOverlay(event) || !OVERLAY_ACTIONS.includes(action)) return;
    if (typeof onAction !== 'function') return;
    try {
      const done = onAction(action);
      if (done && typeof done.catch === 'function') {
        done.catch((error) => say(`Reload overlay action ${action} failed: ${error && error.message ? error.message : error}`));
      }
    } catch (error) {
      say(`Reload overlay action ${action} failed: ${error && error.message ? error.message : error}`);
    }
  };

  const windowListeners = [];
  const listenWindow = (name, fn) => {
    if (window && typeof window.on === 'function') {
      window.on(name, fn);
      windowListeners.push([name, fn]);
    }
  };
  for (const name of ['resize', 'maximize', 'unmaximize', 'enter-full-screen', 'leave-full-screen']) {
    listenWindow(name, layout);
  }
  ipcMain.on(OVERLAY_CHANNELS.INIT, onInit);
  ipcMain.on(OVERLAY_CHANNELS.ACTION, onOverlayAction);

  function notifyVisibility(next) {
    if (typeof onVisibilityChange !== 'function') return;
    try { onVisibilityChange(next); } catch {}
  }

  function show(nextState) {
    if (disposed || windowGone()) return false;
    state = normalizeOverlayState(nextState);
    const wasVisible = visible;
    if (!ensureView()) return false;
    visible = true;
    attachTop();
    layout();
    pushState();
    if (!wasVisible) notifyVisibility(true);
    return true;
  }

  function update(nextState) {
    if (disposed) return false;
    state = normalizeOverlayState(nextState);
    if (!visible) return false;
    pushState();
    return true;
  }

  function raise() {
    if (disposed || !visible || !view || windowGone()) return false;
    attachTop();
    layout();
    return true;
  }

  function hide() {
    const wasVisible = visible;
    visible = false;
    destroyView();
    if (wasVisible) notifyVisibility(false);
    return wasVisible;
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    hide();
    try { ipcMain.removeListener(OVERLAY_CHANNELS.INIT, onInit); } catch {}
    try { ipcMain.removeListener(OVERLAY_CHANNELS.ACTION, onOverlayAction); } catch {}
    for (const [name, fn] of windowListeners) {
      try { (window.removeListener || window.off).call(window, name, fn); } catch {}
    }
    windowListeners.length = 0;
  }

  return {
    show,
    update,
    raise,
    hide,
    layout,
    dispose,
    isVisible: () => visible,
    state: () => state,
    view: () => view,
  };
}

module.exports = {
  OVERLAY_CHANNELS,
  OVERLAY_ACTIONS,
  OVERLAY_MODES,
  OVERLAY_PAGE,
  OVERLAY_PRELOAD,
  normalizeOverlayState,
  createReloadOverlay,
};
