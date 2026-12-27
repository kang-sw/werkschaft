'use strict';
// Preload of the bundled local pages (ui/index.html, the connect/recovery
// view, and ui/python-missing.html). A sandboxed preload may require only
// 'electron', so the channel names are repeated here; test/local-pages.test.cjs
// asserts they equal local-pages.cjs's LOCAL_CHANNELS.
//
// Exposes, on the connect view only:
//   werkschaftLocal = { locale, strings, action(act), onRecovery(cb), onStartupProgress(cb), onNotice(cb) }
//   werkschaftDesktop = { update }   // update-bridge.js API, when the shell has an updater
// and dispatches 'werkschaft-update-ready' once the DOM is ready. Main admits
// every command only from the main window's connect view while no dashboard
// is pinned (updates.rs Origin::Local).
const { contextBridge, ipcRenderer } = require('electron');

const CHANNELS = Object.freeze({
  TITLEBAR_ANCHOR: 'ws:titlebar:anchor',
  TITLEBAR_THEME: 'ws:titlebar:theme',
  TITLEBAR_INIT: 'ws:titlebar:local-init',
  TITLEBAR_REPORT: 'ws:titlebar:report',
  TITLEBAR_POPUP: 'ws:titlebar:popup',
  TITLEBAR_COMMAND: 'ws:titlebar:command',
  TITLEBAR_STATE: 'ws:titlebar:state',

  INIT: 'ws:local:init', // sendSync -> null | { update: null | { channel, status }, locale, strings }
  ACTION: 'ws:local:action', // send 'retry' | 'open-logs' | 'copy-diagnostics'
  UPDATE: 'ws:local:update', // send update command
  RECOVERY: 'ws:local:recovery', // main -> page: Diagnostics object | null
  STARTUP_PROGRESS: 'ws:local:startup-progress', // main -> page: { stage, seq, total, locale } | null
  NOTICE: 'ws:local:notice', // main -> page: notice text
  UPDATE_STATUS: 'ws:local:update-status', // main -> page: update status
});

const ACTIONS = Object.freeze(['retry', 'open-logs', 'copy-diagnostics']);

// The page acts on a click only while the click's user activation is live.
const activated = () => !(globalThis.navigator && navigator.userActivation && navigator.userActivation.isActive === false);

const supportedTitlebarPlatform = (value) => value === 'win32' || value === 'linux';

function installTitlebar() {
  let live = false;
  let latest = null;
  const publish = (value) => {
    if (!live || !value) return;
    const detail = { inset: value.inset, height: value.height, maximized: value.maximized };
    if (latest && JSON.stringify(latest) === JSON.stringify(detail)) return;
    latest = detail;
    window.dispatchEvent(new CustomEvent('ws-titlebar-change', { detail }));
  };
  const command = (name) => {
    if (!live || navigator.userActivation?.isActive !== true) return Promise.resolve(false);
    return ipcRenderer.invoke(CHANNELS.TITLEBAR_COMMAND, name).catch(() => false);
  };
  ipcRenderer.on(CHANNELS.TITLEBAR_STATE, (_event, value) => publish(value));
  contextBridge.exposeInMainWorld('__wsDesktopTitlebar', Object.freeze({
    popup: (point) => {
      if (!live || navigator.userActivation?.isActive !== true) return Promise.resolve(false);
      return ipcRenderer.invoke(CHANNELS.TITLEBAR_POPUP, { x: point?.x, y: point?.y }).catch(() => false);
    },
    minimize: () => command('minimize'),
    toggleMaximize: () => command('toggle-maximize'),
    close: () => command('close'),
  }));
  const report = () => {
    const marker = !!document.querySelector?.('meta[name="ws-unified-titlebar"][content="1"]');
    ipcRenderer.invoke(CHANNELS.TITLEBAR_REPORT, marker).then((answer) => {
      if (!answer?.unified || !supportedTitlebarPlatform(answer.platform)) return;
      document.documentElement.setAttribute('data-desktop-titlebar', answer.platform);
      live = true;
      publish(answer);
      const anchor = () => {
        const button = document.querySelector('#desktop-menu, #desktop-app-menu, .desktop-app-menu, .local-titlebar button, [data-titlebar-menu]');
        if (!button) return;
        const rect = button.getBoundingClientRect();
        ipcRenderer.send(CHANNELS.TITLEBAR_ANCHOR, { x: rect.left, y: rect.bottom });
      };
      anchor();
      window.addEventListener('resize', anchor);
      const root = document.documentElement;
      const theme = () => ipcRenderer.send(CHANNELS.TITLEBAR_THEME,
        root.getAttribute('data-theme') === 'light' ? 'light' : 'dark');
      new MutationObserver(theme).observe(root, { attributes: true, attributeFilter: ['data-theme'] });
      theme();
    }, () => {});
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', report, { once: true });
  else report();
}

function install() {
  if (globalThis.top !== globalThis.self) return;
  try {
    if ((typeof process === 'undefined' || supportedTitlebarPlatform(process.platform)) && supportedTitlebarPlatform(ipcRenderer.sendSync(CHANNELS.TITLEBAR_INIT)?.platform)) installTitlebar();
  } catch {}
  let init = null;
  try { init = ipcRenderer.sendSync(CHANNELS.INIT); } catch { init = null; }
  if (!init || typeof init !== 'object') return;

  // The last value of each push, replayed to a callback registered later, so
  // a payload sent before the page's script ran is not lost.
  const latest = {};
  const listeners = {};
  const isCrashPayload = (value) => !!(value && typeof value === 'object' && value.kind === 'renderer-crash-loop');
  const relay = (channel) => {
    ipcRenderer.on(channel, (_event, value) => {
      if (channel === CHANNELS.STARTUP_PROGRESS && isCrashPayload(latest[CHANNELS.RECOVERY]?.value)) {
        delete latest[CHANNELS.STARTUP_PROGRESS];
        return;
      }
      latest[channel] = { value };
      if (channel === CHANNELS.RECOVERY && value && typeof value === 'object') {
        delete latest[CHANNELS.STARTUP_PROGRESS];
      }
      const callback = listeners[channel];
      if (callback) { try { callback(value); } catch {} }
    });
  };
  const subscribe = (channel) => (callback) => {
    if (typeof callback !== 'function') return;
    listeners[channel] = callback;
    if (latest[channel]) { try { callback(latest[channel].value); } catch {} }
  };
  relay(CHANNELS.RECOVERY);
  relay(CHANNELS.STARTUP_PROGRESS);
  relay(CHANNELS.NOTICE);

  contextBridge.exposeInMainWorld('werkschaftLocal', Object.freeze({
    locale: typeof init.locale === 'string' ? init.locale : 'en',
    strings: init.strings && typeof init.strings === 'object' ? init.strings : null,
    action: (act) => {
      if (!activated()) return;
      if (typeof act !== 'string' || !ACTIONS.includes(act)) return;
      ipcRenderer.send(CHANNELS.ACTION, act);
    },
    onRecovery: subscribe(CHANNELS.RECOVERY),
    onStartupProgress: subscribe(CHANNELS.STARTUP_PROGRESS),
    onNotice: subscribe(CHANNELS.NOTICE),
  }));

  const offer = init.update;
  if (!offer || typeof offer !== 'object') return;
  relay(CHANNELS.UPDATE_STATUS);
  if (!latest[CHANNELS.UPDATE_STATUS]) latest[CHANNELS.UPDATE_STATUS] = { value: offer.status };
  const send = (command) => {
    if (!activated()) return;
    ipcRenderer.send(CHANNELS.UPDATE, command);
  };
  const channel = offer.channel && typeof offer.channel === 'object' ? Object.freeze({ ...offer.channel }) : offer.channel;
  const update = Object.freeze({
    channel: () => channel,
    check: () => send('check'),
    checkCanary: () => send('canary'),
    backToStable: () => send('stable-return'),
    download: () => send('download'),
    skip: () => send('skip'),
    restart: () => send('restart'),
    onStatus: subscribe(CHANNELS.UPDATE_STATUS),
  });
  contextBridge.exposeInMainWorld('werkschaftDesktop', Object.freeze({ update }));
  const ready = () => globalThis.dispatchEvent(new Event('werkschaft-update-ready'));
  if (globalThis.document && document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready, { once: true });
  else ready();
}

install();

// A sandboxed preload has no `module`; the tests load this file under Node.
if (typeof module !== 'undefined' && module.exports) module.exports = { CHANNELS };
