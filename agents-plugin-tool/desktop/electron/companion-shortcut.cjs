'use strict';
const { DASHBOARD } = require('./ipc-channels.cjs');
function attachCompanionShortcut(contents, dashboard, platform = process.platform) {
  contents.on('before-input-event', (event, input) => {
    if (input.type !== 'keyDown' || !(input.control || (platform === 'darwin' && input.meta)) || input.alt || input.shift || (input.code !== 'Digit1' && input.key !== '1')) return;
    // Suppress Chromium's keydown too, so the DOM handler cannot toggle twice.
    event.preventDefault();
    dashboard.send(DASHBOARD.COMPANION_SHORTCUT);
  });
}
module.exports = { attachCompanionShortcut };
