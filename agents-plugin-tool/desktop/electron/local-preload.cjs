'use strict';
// Preload of the bundled local pages (ui/index.html, the connect/recovery
// view, and ui/python-missing.html). A sandboxed preload may require only
// 'electron', so the channel names are repeated here; test/local-pages.test.cjs
// asserts they equal local-pages.cjs's LOCAL_CHANNELS.
//
// Exposes, on the connect view only:
//   werkschaftLocal = { action(act), onRecovery(cb), onNotice(cb) }
//   werkschaftDesktop = { update }   // update-bridge.js API, when the shell has an updater
// and dispatches 'werkschaft-update-ready' once the DOM is ready. Main admits
// every command only from the main window's connect view while no dashboard
// is pinned (updates.rs Origin::Local).
const { contextBridge, ipcRenderer } = require('electron');

const CHANNELS = Object.freeze({
  INIT: 'ws:local:init', // sendSync -> null | { update: null | { channel, status } }
  ACTION: 'ws:local:action', // send 'retry' | 'open-logs' | 'copy-diagnostics'
  UPDATE: 'ws:local:update', // send update command
  RECOVERY: 'ws:local:recovery', // main -> page: Diagnostics object | null
  NOTICE: 'ws:local:notice', // main -> page: notice text
  UPDATE_STATUS: 'ws:local:update-status', // main -> page: update status
});

// The page acts on a click only while the click's user activation is live.
const activated = () => !(globalThis.navigator && navigator.userActivation && navigator.userActivation.isActive === false);

function install() {
  if (globalThis.top !== globalThis.self) return;
  let init = null;
  try { init = ipcRenderer.sendSync(CHANNELS.INIT); } catch { init = null; }
  if (!init || typeof init !== 'object') return;

  // The last value of each push, replayed to a callback registered later, so
  // a payload sent before the page's script ran is not lost.
  const latest = {};
  const listeners = {};
  const relay = (channel) => {
    ipcRenderer.on(channel, (_event, value) => {
      latest[channel] = { value };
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
  relay(CHANNELS.NOTICE);
  relay(CHANNELS.UPDATE_STATUS);

  contextBridge.exposeInMainWorld('werkschaftLocal', Object.freeze({
    action: (act) => {
      if (!activated()) return;
      ipcRenderer.send(CHANNELS.ACTION, String(act));
    },
    onRecovery: subscribe(CHANNELS.RECOVERY),
    onNotice: subscribe(CHANNELS.NOTICE),
  }));

  const offer = init.update;
  if (!offer || typeof offer !== 'object') return;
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
