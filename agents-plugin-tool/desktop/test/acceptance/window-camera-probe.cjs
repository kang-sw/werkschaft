'use strict';
// Additional test-only session preload. The real production preload still
// owns every normal camera operation. This private main-to-preload route
// sends deliberately invalid replies from a real secondary renderer.
const { ipcRenderer } = require('electron');
let fenceNext = false;
ipcRenderer.on('camera-acceptance:fence-next', () => {
  fenceNext = true;
  ipcRenderer.send('camera-acceptance:fence-ready');
});
ipcRenderer.on('ws:window-camera:collect', (_event, payload) => {
  if (!fenceNext) return;
  fenceNext = false;
  // Hold only this test's collecting renderer until the other real renderer
  // has sent its forged replies. The production preload still prepares and
  // collects normally after the fence; no result or pixels are substituted.
  ipcRenderer.sendSync('camera-acceptance:collect-boundary', payload);
});
ipcRenderer.on('camera-acceptance:stale', (_event, payload) => {
  ipcRenderer.send('ws:window-camera:prepared', payload);
  ipcRenderer.send('ws:window-camera:result', { ...payload, snapshot: 'foreign' });
  ipcRenderer.send('camera-acceptance:stale-sent');
});
