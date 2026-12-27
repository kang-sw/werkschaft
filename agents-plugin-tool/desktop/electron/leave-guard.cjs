'use strict';
// The native Leave/Stay confirmation behind a page's beforeunload veto.
//
// Electron cancels a close, reload or navigation silently when the page's
// beforeunload handler vetoes it, unless a 'will-prevent-unload' listener
// asks the user. This module owns that listener for every dashboard view
// (main and secondary windows) and browser card, and the async confirmation
// the main process shows before a healthy menu/tray reload or reopen.
//
// createLeaveGuard({ dialog, log, t, parentFor(contents), release(contents) })
//   -> { attach(contents, { view }), confirm(contents, { action }),
//        markLeave(contents), clear(contents), marked(contents) }
//
// - The will-prevent-unload handler is synchronous on purpose: Electron
//   honors event.preventDefault() (= leave anyway) only when it is called
//   inside the handler, so the dialog is dialog.showMessageBoxSync.
// - markLeave is a one-shot per-webContents "already confirmed" mark: the
//   main process sets it right before it reloads a page the user already
//   agreed to leave, and the handler consumes it without a second dialog.
//   It is cleared by a main-frame cross-document did-start-navigation (the
//   unload went ahead; Chromium starts the navigation only after
//   beforeunload settled), by the contents' destruction or renderer loss
//   (render-process-gone), and by clear().
// - Fails closed: only the Leave button leaves. Esc, the close box, a
//   dialog that cannot be shown or any unexpected answer is Stay, and Stay
//   releases a document the draft handshake may have left inert.

const STAY = 0;
const LEAVE = 1;

function createLeaveGuard({ dialog, log, t, parentFor, release } = {}) {
  const attached = new WeakSet();
  const marks = new WeakSet();
  const say = (line) => { try { if (typeof log === 'function') log(line); } catch {} };
  const gone = (contents) => {
    try { return !contents || (typeof contents.isDestroyed === 'function' && contents.isDestroyed()); } catch { return true; }
  };
  const text = (key) => { try { return t(key); } catch { return key; } };
  const options = () => ({
    type: 'warning', title: text('leave.title'), message: text('leave.message'),
    buttons: [text('common.stay'), text('common.leave')], defaultId: STAY, cancelId: STAY, noLink: true,
  });
  const parent = (contents) => {
    try {
      const window = typeof parentFor === 'function' ? parentFor(contents) : null;
      return window && !(typeof window.isDestroyed === 'function' && window.isDestroyed()) ? window : null;
    } catch {
      return null;
    }
  };
  const describe = (error) => (error && error.message ? error.message : String(error));
  const releaseDocument = (contents) => {
    try { if (typeof release === 'function' && !gone(contents)) release(contents); } catch {}
  };

  function onPreventUnload(contents, view, event) {
    if (gone(contents)) return;
    if (marks.has(contents)) {
      marks.delete(contents);
      event.preventDefault();
      return;
    }
    let reason;
    try {
      const window = parent(contents);
      const response = window ? dialog.showMessageBoxSync(window, options()) : dialog.showMessageBoxSync(options());
      if (response === LEAVE) {
        event.preventDefault();
        return;
      }
      reason = response === STAY ? 'stay' : `answer ${response}`;
    } catch (error) {
      reason = `dialog failed: ${describe(error)}`;
    }
    releaseDocument(contents);
    say(`Leave guard (${view}): the page stays (${reason})`);
  }

  function attach(contents, { view = 'page' } = {}) {
    if (!contents || typeof contents.on !== 'function' || attached.has(contents)) return;
    attached.add(contents);
    contents.on('will-prevent-unload', (event) => onPreventUnload(contents, view, event));
    // Both the event-object signature (Electron >= 30) and the legacy
    // positional (event, url, isInPlace, isMainFrame) one.
    contents.on('did-start-navigation', (details, _url, inPlace, mainFrame) => {
      const isMain = details && typeof details.isMainFrame === 'boolean' ? details.isMainFrame : mainFrame;
      const same = details && typeof details.isSameDocument === 'boolean' ? details.isSameDocument : inPlace;
      if (isMain && !same) marks.delete(contents);
    });
    contents.on('destroyed', () => marks.delete(contents));
    // A renderer that died between Leave and its unload never consumes the
    // mark; a later, unrelated veto in the replacement renderer must ask.
    contents.on('render-process-gone', () => marks.delete(contents));
  }

  async function confirm(contents, { action = 'leave' } = {}) {
    let reason;
    try {
      if (gone(contents)) {
        reason = 'page closed';
      } else {
        const window = parent(contents);
        const answer = window ? await dialog.showMessageBox(window, options()) : await dialog.showMessageBox(options());
        const response = answer ? answer.response : undefined;
        if (response === LEAVE) return true;
        reason = response === STAY ? 'stay' : `answer ${response}`;
      }
    } catch (error) {
      reason = `dialog failed: ${describe(error)}`;
    }
    say(`Leave guard: ${action} cancelled (${reason})`);
    return false;
  }

  return {
    attach,
    confirm,
    markLeave: (contents) => { if (!gone(contents)) marks.add(contents); },
    clear: (contents) => { if (contents) marks.delete(contents); },
    marked: (contents) => !!contents && marks.has(contents),
  };
}

module.exports = { createLeaveGuard, STAY, LEAVE };
