'use strict';

// Electron's application-menu accelerator does not provide a reliable toggle
// when focus is inside a dashboard iframe or the DevTools window. Handle the
// shortcut on the relevant WebContents instead.
const attached = new WeakSet();

function isShortcut(input, platform = process.platform) {
  if (!input || input.type !== 'keyDown') return false;
  const key = String(input.key || '').toUpperCase();
  if (key === 'F12') {
    return !input.control && !input.shift && !input.alt && !input.meta;
  }
  if (key !== 'I') return false;
  if (platform === 'darwin') {
    return input.meta === true && input.alt === true && !input.control && !input.shift;
  }
  return input.control === true && input.shift === true && !input.alt && !input.meta;
}

function toggle(contents, event) {
  if (!contents) return false;
  if (typeof contents.isDevToolsOpened === 'function' && contents.isDevToolsOpened()) {
    if (typeof contents.closeDevTools === 'function') contents.closeDevTools();
  } else if (typeof contents.openDevTools === 'function') {
    contents.openDevTools({ mode: 'detach' });
  } else {
    return false;
  }
  if (event && typeof event.preventDefault === 'function') event.preventDefault();
  return true;
}

function attach(contents, { platform = process.platform, toggleContents = contents } = {}) {
  if (!contents || typeof contents.on !== 'function' || attached.has(contents)) return false;
  contents.on('before-input-event', (event, input) => {
    if (!isShortcut(input, platform)) return;
    if (input.isAutoRepeat === true) {
      if (event && typeof event.preventDefault === 'function') event.preventDefault();
      return;
    }
    toggle(toggleContents, event);
  });
  attached.add(contents);
  return true;
}

module.exports = { attach, isShortcut, toggle };
