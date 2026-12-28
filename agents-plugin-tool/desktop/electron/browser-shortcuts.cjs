'use strict';
// The browser keys of a focused card (browser-cards.cjs) besides reload
// (card-reload-shortcut.cjs) and zoom (browser-zoom.cjs): the address field,
// Back and Forward.

const { commandOnly, typed } = require('./browser-zoom.cjs');

/**
 * What a `before-input-event` key asks for: 'address' (Ctrl/Cmd+L), 'goBack' or
 * 'goForward' (Alt+Left/Right; on macOS Cmd+[ and Cmd+], since Option+arrows
 * move by word in a page), or null. No other modifier may be held.
 */
function browserKey(input, platform) {
  if (!input || input.type !== 'keyDown' || input.shift) return null;
  const { control, meta, alt } = input;
  if (!alt && commandOnly(platform, control, meta)) {
    if (typed(input, 'l', 'KeyL')) return 'address';
    if (platform !== 'darwin') return null;
    if (typed(input, '[', 'BracketLeft')) return 'goBack';
    if (typed(input, ']', 'BracketRight')) return 'goForward';
    return null;
  }
  if (platform === 'darwin' || !alt || control || meta) return null;
  if (input.key === 'ArrowLeft') return 'goBack';
  if (input.key === 'ArrowRight') return 'goForward';
  return null;
}

module.exports = { browserKey };
