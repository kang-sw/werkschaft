'use strict';

// One route per webContents. No menu accelerator competes with this handler.
const attached = new WeakMap();
function attachTraceShortcut(contents, toggle, allowed = () => true) {
  if (!contents || typeof toggle !== 'function') return () => {};
  if (attached.has(contents)) return attached.get(contents);
  let held = false;
  const reset = () => { held = false; };
  const input = (event, key) => {
    if (String(key?.key).toUpperCase() !== 'F9') return;
    if (key.type === 'keyUp') { reset(); return; }
    if (key.type !== 'keyDown' || !key.control || key.alt || key.meta || key.shift) return;
    if (!allowed()) return;
    event.preventDefault();
    if (held || key.isAutoRepeat) return;
    held = true;
    try { Promise.resolve(toggle()).catch(() => {}); } catch {}
  };
  const dispose = () => {
    contents.removeListener('before-input-event', input);
    contents.removeListener('blur', reset);
    contents.removeListener('destroyed', dispose);
    attached.delete(contents);
  };
  contents.on('before-input-event', input);
  contents.on('blur', reset);
  contents.on('destroyed', dispose);
  attached.set(contents, dispose);
  return dispose;
}
module.exports = { attachTraceShortcut };
