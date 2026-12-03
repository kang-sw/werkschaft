'use strict';
const { DASHBOARD } = require('./ipc-channels.cjs');
function attachCompanionShortcut(contents, dashboard, platform = process.platform) {
  if (!contents || typeof contents.on !== 'function') return;
  contents.on('before-input-event', (event, input) => {
    if (!input || input.type !== 'keyDown' || !(input.control || (platform === 'darwin' && input.meta)) || input.alt || input.shift || (input.code !== 'Digit1' && input.key !== '1')) return;
    if (!dashboard || (typeof dashboard.isDestroyed === 'function' && dashboard.isDestroyed()) || typeof dashboard.send !== 'function') return;
    // Suppress Chromium's keydown too, so the DOM handler cannot toggle twice.
    if (event && typeof event.preventDefault === 'function') event.preventDefault();
    try { dashboard.send(DASHBOARD.COMPANION_SHORTCUT); } catch {}
  });
}
module.exports = { attachCompanionShortcut };
