'use strict';
// Additional test-only session preload. The real production preload still
// owns every normal camera operation. This private main-to-preload route
// sends deliberately invalid replies from a real secondary renderer.
const { ipcRenderer } = require('electron');
ipcRenderer.on('camera-acceptance:stale', (_event, payload) => {
  ipcRenderer.send('ws:window-camera:prepared', payload);
  ipcRenderer.send('ws:window-camera:result', { ...payload, snapshot: 'foreign' });
  ipcRenderer.send('camera-acceptance:stale-sent', { id: payload.id, token: payload.token });
});
