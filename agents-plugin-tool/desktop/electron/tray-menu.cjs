'use strict';
// Ports desktop/src/tray.rs (the tray icon and its menu) and main.rs
// install_menu (the app menu's Connection submenu and View additions).
// Electron objects come by injection; nothing here requires 'electron'.
//
// Menu item ids keep the Tauri ids, so main.cjs's action routing reads like
// main.rs on_menu_event / menu_action.

const CHECK_LABEL = 'Check for Updates…';

const TRAY = Object.freeze({
  SHOW: 'tray_show',
  CHECK_UPDATES: 'tray_check_updates',
  CLOSE: 'tray_close',
  FULL_QUIT: 'tray_full_quit',
});
const TRAY_LABELS = Object.freeze({
  SHOW: 'Show Werkschaft',
  CLOSE: 'Close Werkschaft',
  FULL_QUIT: 'Quit Werkschaft and Stop the Background…',
});

const MENU = Object.freeze({
  TRACE_TOGGLE: 'trace_toggle',
  RETRY: 'retry',
  RELOAD: 'reload',
  FORCE_RELOAD: 'force_reload',
  REPLACE_DAEMON: 'replace_daemon',
  COPY_LOGIN: 'copy_login',
  CHECK_UPDATES: 'check_updates',
  DEVTOOLS: 'devtools',
  DEVTOOLS_F12: 'devtools_f12',
  ZOOM_RESET: 'zoom_reset',
  ZOOM_IN: 'zoom_in',
  ZOOM_IN_SHIFTED: 'zoom_in_shifted',
  ZOOM_OUT: 'zoom_out',
});

// The exit kinds close.rs's Exit enum names.
const Exit = Object.freeze({ Close: 'close', FullQuit: 'full-quit' });

// tray.rs action(id).
function action(id) {
  switch (id) {
    case TRAY.SHOW: return { kind: 'show' };
    case TRAY.CHECK_UPDATES: return { kind: 'check-updates' };
    case TRAY.CLOSE: return { kind: 'exit', exit: Exit.Close };
    case TRAY.FULL_QUIT: return { kind: 'exit', exit: Exit.FullQuit };
    default: return null;
  }
}

// A left click restores the window, except on macOS, where the menu bar
// convention opens the menu instead.
function menuOnLeftClick(platform) {
  return platform === 'darwin';
}

function restores(platform, button) {
  return !menuOnLeftClick(platform) && button === 'left';
}

function devtoolsItem(platform) {
  return platform === 'darwin'
    ? { label: 'Toggle Developer Tools', accelerator: 'Cmd+Alt+I' }
    : { label: 'Open Developer Tools', accelerator: 'Ctrl+Shift+I' };
}

function traceItem(snapshot, click) {
  const phase = snapshot?.phase;
  const busy = phase === 'starting' || phase === 'stopping';
  const label = phase === 'recording' ? 'Stop and Save Perfetto Trace' : phase === 'starting' ? 'Starting Perfetto Trace…' : phase === 'stopping' ? 'Saving Perfetto Trace…' : 'Start Perfetto Trace';
  return { id: MENU.TRACE_TOGGLE, label: label + ' (Ctrl+F9)', enabled: !!snapshot && !busy, click: () => click(MENU.TRACE_TOGGLE) };
}

function trayTemplate(updateLabel, click, traceState = null) {
  const item = (id, label) => ({ id, label, click: () => click(id) });
  return [
    item(TRAY.SHOW, TRAY_LABELS.SHOW),
    item(TRAY.CHECK_UPDATES, updateLabel),
    { label: 'Diagnostics', submenu: [traceItem(traceState, click)] },
    { type: 'separator' },
    item(TRAY.CLOSE, TRAY_LABELS.CLOSE),
    item(TRAY.FULL_QUIT, TRAY_LABELS.FULL_QUIT),
  ];
}

// The platform default menus Tauri's Menu::default built, as Electron roles,
// with the View submenu carrying the shell's own items (no Electron reload or
// zoom roles: the shell's zoom is persisted and shared, see zoom.cjs).
// The developer tools items (and their F12 accelerator) are there only when
// `devTools` (main-policy devToolsAllowed) says so.
function appMenuTemplate({ platform, updateLabel, click, devTools = false, traceState = null }) {
  const item = (id, label, accelerator) => ({ id, label, accelerator, click: (_item, window) => click(id, window) });
  const devtools = devtoolsItem(platform);
  const viewItems = [
    ...(devTools === true ? [
      item(MENU.DEVTOOLS, devtools.label, devtools.accelerator),
      item(MENU.DEVTOOLS_F12, devtools.label, 'F12'),
      { type: 'separator' },
    ] : []),
    item(MENU.RELOAD, 'Reload', 'CmdOrCtrl+R'),
    item(MENU.FORCE_RELOAD, 'Force Reload', 'CmdOrCtrl+Shift+R'),
    { type: 'separator' },
    item(MENU.ZOOM_RESET, 'Actual Size', 'CmdOrCtrl+0'),
    item(MENU.ZOOM_IN, 'Zoom In', 'CmdOrCtrl+='),
    item(MENU.ZOOM_IN_SHIFTED, 'Zoom In', 'CmdOrCtrl+Shift+='),
    item(MENU.ZOOM_OUT, 'Zoom Out', 'CmdOrCtrl+-'),
  ];
  const connection = {
    label: 'Connection',
    submenu: [
      item(MENU.RETRY, 'Retry'),
      item(MENU.REPLACE_DAEMON, 'Replace daemon (same core)'),
      item(MENU.COPY_LOGIN, 'Copy Browser Login Link to Clipboard'),
      { type: 'separator' },
      // Reachable when the dashboard cannot load: the label becomes
      // "Restart to Update (vX.Y.Z)" once an update is ready.
      item(MENU.CHECK_UPDATES, updateLabel),
    ],
  };
  if (platform === 'darwin') {
    return [
      { role: 'appMenu' },
      { role: 'fileMenu' },
      { role: 'editMenu' },
      { label: 'View', submenu: [{ role: 'togglefullscreen' }, { type: 'separator' }, ...viewItems] },
      { role: 'windowMenu' },
      connection,
      { label: 'Diagnostics', submenu: [traceItem(traceState, click)] },
    ];
  }
  return [
    { role: 'fileMenu' },
    { role: 'editMenu' },
    { role: 'windowMenu' },
    connection,
    { label: 'Diagnostics', submenu: [traceItem(traceState, click)] },
    { label: 'View', submenu: viewItems },
  ];
}

function trayImage({ nativeImage, iconPath, platform }) {
  if (!nativeImage || !iconPath) return null;
  try {
    let image = nativeImage.createFromPath(iconPath);
    if (!image || image.isEmpty()) return null;
    if (platform === 'darwin') image = image.resize({ width: 18, height: 18 });
    return image;
  } catch {
    return null;
  }
}

/**
 * installMenus({ Menu, Tray, nativeImage, platform, iconPath, initialLabel, onAction, log, devTools })
 *   onAction(id, focusedWindow?) receives every app menu and tray item id.
 *   devTools: whether the View menu carries the developer tools items.
 * -> { relabelUpdate(label), destroy(), tray }
 */
function installMenus({ Menu, Tray, nativeImage, platform = process.platform, iconPath, initialLabel = CHECK_LABEL, onAction,
  log = () => {}, devTools = false }) {
  let label = initialLabel || CHECK_LABEL;
  let tray = null;
  let destroyed = false;
  let idleImage = null;
  let meeting = false;
  let traceState = null;
  const tooltip = () => {
    const trace = traceState && traceState.phase !== 'idle';
    if (tray) tray.setToolTip('Werkschaft' + (meeting ? ' — Meeting recording' : '') + (trace ? ' — Perfetto trace ' + traceState.phase : ''));
  };
  const click = (id, window) => {
    try {
      onAction(id, window);
    } catch (error) {
      log(`Menu action ${id} failed: ${error.message || error}`);
    }
  };

  const buildAppMenu = () => {
    Menu.setApplicationMenu(Menu.buildFromTemplate(appMenuTemplate({ platform, updateLabel: label, click, devTools, traceState })));
  };
  const buildTrayMenu = () => {
    if (tray) tray.setContextMenu(Menu.buildFromTemplate(trayTemplate(label, click, traceState)));
  };

  buildAppMenu();
  if (Tray) {
    try {
      const image = trayImage({ nativeImage, iconPath, platform }) || (nativeImage ? nativeImage.createEmpty() : undefined);
      idleImage = image;
      tray = new Tray(image);
      tray.setToolTip('Werkschaft');
      buildTrayMenu();
      if (!menuOnLeftClick(platform)) {
        tray.on('click', () => {
          if (restores(platform, 'left')) click(TRAY.SHOW);
        });
      }
    } catch (error) {
      log(`Could not install the tray icon: ${error.message || error}`);
      try { tray?.destroy(); } catch {}
      tray = null;
    }
  }

  return {
    get tray() { return tray; },
    setRecording(active, image) {
      if (destroyed || !tray) return;
      meeting = active;
      tooltip();
      const next = active ? image : idleImage;
      if (next) tray.setImage(next);
    },
    setTraceState(snapshot) {
      if (destroyed) return;
      traceState = snapshot;
      tooltip();
      buildAppMenu();
      buildTrayMenu();
    },
    // Native menus do not repaint a changed label everywhere; rebuild both.
    relabelUpdate(next) {
      const text = typeof next === 'string' && next ? next : CHECK_LABEL;
      if (destroyed || text === label) return;
      label = text;
      buildAppMenu();
      buildTrayMenu();
    },
    destroy() {
      destroyed = true;
      if (tray) {
        try { tray.destroy(); } catch {}
      }
      tray = null;
    },
  };
}

// updates.rs menu_label, for callers without a ShellUpdater label.
function menuLabel(ready) {
  return ready ? `Restart to Update (v${ready})` : CHECK_LABEL;
}

module.exports = {
  CHECK_LABEL, TRAY, TRAY_LABELS, MENU, Exit,
  action, menuOnLeftClick, restores, devtoolsItem, trayTemplate, appMenuTemplate, installMenus, menuLabel,
};
