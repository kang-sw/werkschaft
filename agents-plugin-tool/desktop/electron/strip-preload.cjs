'use strict';
// Preload of the Windows title strip page (ui/strip.html). A sandboxed preload
// may require only 'electron', so the channel names are repeated here;
// test/window-chrome.test.cjs asserts they equal window-chrome.cjs's
// STRIP_CHANNELS. The page gets a few fixed commands and two listeners;
// main accepts them from the strip's own webContents only.
const { contextBridge, ipcRenderer } = require('electron');

const CHANNELS = Object.freeze({
  POPUP: 'ws:strip:popup', // invoke { menu, x, y } -> resolves when the menu closes
  MINIMIZE: 'ws:strip:minimize', // send
  TOGGLE_MAXIMIZE: 'ws:strip:toggle-maximize', // send
  CLOSE: 'ws:strip:close', // send
  STATE: 'ws:strip:state', // main -> page: state patch
  OPEN: 'ws:strip:open', // main -> page: menu name (keyboard)
});

const listen = (channel) => (callback) => {
  if (typeof callback !== 'function') return;
  ipcRenderer.on(channel, (_event, value) => {
    try { callback(value); } catch {}
  });
};

contextBridge.exposeInMainWorld('werkschaftStripNative', Object.freeze({
  popup: (menu, x, y) => ipcRenderer.invoke(CHANNELS.POPUP, { menu: String(menu), x: Number(x), y: Number(y) }).catch(() => {}),
  minimize: () => ipcRenderer.send(CHANNELS.MINIMIZE),
  toggleMaximize: () => ipcRenderer.send(CHANNELS.TOGGLE_MAXIMIZE),
  close: () => ipcRenderer.send(CHANNELS.CLOSE),
  onState: listen(CHANNELS.STATE),
  onOpenMenu: listen(CHANNELS.OPEN),
}));

// A sandboxed preload has no `module`; the tests load this file under Node.
if (typeof module !== 'undefined' && module.exports) module.exports = { CHANNELS };
