'use strict';
function attachFrontendDumpShortcut(contents, dashboard) {
  if (!contents || typeof contents.on !== 'function') return;
  contents.on('before-input-event', (event, input) => {
    if (!input || input.type !== 'keyDown' || input.isAutoRepeat || input.key !== 'F12' ||
        !input.control || input.alt || input.shift || input.meta) return;
    if (!dashboard || dashboard.isDestroyed?.() || typeof dashboard.executeJavaScript !== 'function') return;
    event.preventDefault();
    // The shared page action uses the native clipboard bridge and its own concurrency guard.
    dashboard.executeJavaScript('window.frontendDumpTrigger?.()').catch(() => {});
  });
}
module.exports = { attachFrontendDumpShortcut };
