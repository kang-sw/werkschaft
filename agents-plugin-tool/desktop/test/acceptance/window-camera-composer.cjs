'use strict';
// The leave-guard scenarios of window-camera.electron.cjs click the session
// composer with real input, so it must be on screen first. The session draft
// is shared and restores its tab: a narrow window can come back on the board,
// where the composer stays mounted without a layout.

// Runs in the renderer's shell document, serialized, so it must stay
// self-contained. Reads whether real input can reach the composer now and,
// with showConversation, presses the page's own main tab control when a ready
// page shows another tab. Reports names, flags and geometry only: never text,
// draft content or addresses.
function composerState(showConversation) {
  const frame = document.querySelector('iframe.sframe.on');
  const doc = frame?.contentDocument || null, view = doc?.defaultView || null;
  const find = selector => doc?.querySelector(selector) || null;
  const grid = find('#grid'), gallery = find('#conv-gal'), field = find('#ctext');
  const editor = field?.wsc?.editor || null;
  const box = e => {
    if (!e) return null;
    const r = e.getBoundingClientRect();
    return [r.x, r.y, r.width, r.height].map(n => Math.round(n));
  };
  const cls = e => (e.getAttribute('class') || '').slice(0, 80);
  const shown = e => e.checkVisibility({ visibilityProperty: true });
  const describe = e => e && { cls: cls(e), display: view.getComputedStyle(e).display, visible: shown(e), rect: box(e) };
  const name = e => e && { tag: e.tagName, cls: cls(e) };

  const tab = grid ? (grid.getAttribute('data-tab') || '').slice(0, 20) : null;
  const mainPage = gallery ? (gallery.getAttribute('data-cv-active') || 'main') === 'main' : null;
  const inert = { frame: !!frame?.closest('[inert]'), grid: grid ? !!grid.inert : null, editor: !!editor?.closest('[inert]') };
  const booted = !!grid && !!editor && doc.readyState !== 'loading' && typeof view.wsPrepareSessionLeave === 'function';
  const live = booted && !inert.frame && !inert.grid && !inert.editor;

  let point = null, hit = null, switched = false;
  const r = live && shown(editor) ? editor.getBoundingClientRect() : null;
  if (r && r.width > 0 && r.height > 0) {
    // Centre of the part inside the frame's viewport, then into shell pixels.
    const left = Math.max(r.x, 0), right = Math.min(r.x + r.width, view.innerWidth);
    const top = Math.max(r.y, 0), bottom = Math.min(r.y + r.height, view.innerHeight);
    if (right > left && bottom > top) {
      const x = (left + right) / 2, y = (top + bottom) / 2, o = frame.getBoundingClientRect();
      const at = { x: o.x + (frame.clientLeft + x) * (o.width / frame.offsetWidth),
        y: o.y + (frame.clientTop + y) * (o.height / frame.offsetHeight) };
      const outer = document.elementFromPoint(at.x, at.y), inner = doc.elementFromPoint(x, y);
      hit = { shell: name(outer), session: name(inner) };
      if (outer === frame && inner && editor.contains(inner)) point = at;
    }
  } else if (live && showConversation && (tab !== 'convo' || mainPage === false)) {
    const main = find('#conv-sys-group [data-tab-id="main"]');
    if (main) { main.click(); switched = true; }
  }
  return { point, switched, tab, mainPage, booted, readyState: doc?.readyState || null, inert,
    visibility: document.visibilityState, focus: { shell: document.hasFocus(), session: !!doc?.hasFocus() },
    viewport: { shell: [innerWidth, innerHeight], session: view && [view.innerWidth, view.innerHeight] },
    frame: box(frame), field: describe(field), editor: describe(editor), hit };
}
const read = showConversation => `(${composerState})(${showConversation})`;

// js, until and activated are the harness's own; raise(win) brings a window to
// the front. Waits are condition polls under until()'s budget only.
function sessionComposer({ js, until, activated, raise }) {
  // Everything reported was already read by the wait, so a failure sends no
  // further IPC to a renderer that may be stuck.
  async function explained(win, seen, work) {
    try { return await work(); }
    catch (error) {
      const contents = win.isDestroyed() ? null : win.webContents;
      const native = contents ? { visible: win.isVisible(), minimized: win.isMinimized(), focused: win.isFocused(),
        contentsFocused: contents.isFocused(), loading: contents.isLoading(), zoom: contents.getZoomFactor() } : { destroyed: true };
      throw new Error(error.message + '; composer=' + JSON.stringify({ native, renderer: seen.state }), { cause: error });
    }
  }
  function reachable(win, label, input) {
    const seen = { state: null }, target = win.webContents;
    return explained(win, seen, () => until(label, async () => {
      const state = seen.state = await js(target, read(true));
      if (!input) return state.point;
      // Real input needs the window; another app can take activation back.
      if (!win.isFocused()) raise(win);
      if (!state.focus.shell) target.focus();
      return win.isFocused() && state.focus.shell && state.point;
    }));
  }
  return {
    // The conversation is showing and its editor has a point input can reach.
    ready: (win, label) => reachable(win, label, false),
    // One real click on the composer, at a point read just before it, gives
    // the session frame sticky user activation.
    async activate(win, label) {
      const target = win.webContents;
      const point = await reachable(win, label + ' session composer reachable', true);
      const zoom = target.getZoomFactor(), x = Math.round(point.x * zoom), y = Math.round(point.y * zoom);
      target.sendInputEvent({ type: 'mouseMove', x, y });
      target.sendInputEvent({ type: 'mouseDown', x, y, button: 'left', clickCount: 1 });
      target.sendInputEvent({ type: 'mouseUp', x, y, button: 'left', clickCount: 1 });
      const seen = { state: null };
      await explained(win, seen, () => until(label + ' session frame activated', async () => {
        if (await activated(target)) return true;
        seen.state = await js(target, read(false));
        return false;
      }));
    },
  };
}

module.exports = { sessionComposer };
