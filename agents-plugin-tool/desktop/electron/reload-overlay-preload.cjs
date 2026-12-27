'use strict';
// The sandbox cannot import reload-overlay.cjs. Keep the channel and action
// allowlists in sync with the main process.
const { contextBridge, ipcRenderer } = require('electron');

const CHANNELS = Object.freeze({
  INIT: 'ws:reload-overlay:init',
  STATE: 'ws:reload-overlay:state',
  ACTION: 'ws:reload-overlay:action',
});
const ACTIONS = Object.freeze(['retry', 'connect-view', 'reload-now']);

function install() {
  if (globalThis.top !== globalThis.self) return;
  let init;
  try { init = ipcRenderer.sendSync(CHANNELS.INIT); } catch { return; }
  if (!init || typeof init !== 'object') return;

  const initialState = init.state || null;
  let latest = initialState;
  const listeners = new Set();
  const notify = (callback) => {
    try { callback(latest); } catch {}
  };
  ipcRenderer.on(CHANNELS.STATE, (_event, state) => {
    latest = state;
    listeners.forEach(notify);
  });

  contextBridge.exposeInMainWorld('werkschaftReloadOverlay', Object.freeze({
    locale: typeof init.locale === 'string' && init.locale ? init.locale : 'en',
    strings: init.strings && typeof init.strings === 'object' ? init.strings : null,
    initialState,
    action(act) {
      if (globalThis.navigator?.userActivation?.isActive === false || !ACTIONS.includes(act)) return;
      ipcRenderer.send(CHANNELS.ACTION, act);
    },
    onState(callback) {
      if (typeof callback !== 'function') return;
      listeners.add(callback);
      notify(callback);
      return () => listeners.delete(callback);
    },
  }));
}

install();

if (typeof module !== 'undefined' && module.exports) module.exports = { CHANNELS, ACTIONS };
