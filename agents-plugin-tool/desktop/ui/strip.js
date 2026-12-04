// The Windows title strip's page. It owns no state of its own: the shell
// pushes window state (werkschaftStripNative.onState, also callable as
// werkschaftStrip.set), and every action goes back to the shell through the
// few fixed commands of electron/strip-preload.cjs. The shell accepts them
// from this page's own webContents only. The window is dragged by the
// `-webkit-app-region: drag` leaf (titlebar.css); a double click there
// maximizes or restores natively.
(() => {
  'use strict';
  const root = document.documentElement;
  const native = window.werkschaftStripNative || null;
  const call = (name, ...args) => {
    try {
      return Promise.resolve(native && native[name] ? native[name](...args) : undefined).catch(() => {});
    } catch (e) {
      return Promise.resolve();
    }
  };

  const title = document.getElementById('title');
  const max = document.querySelector('.cap.max');
  const labels = Array.from(document.querySelectorAll('.menu'));
  let open = null;

  const popup = (label) => {
    if (open || !label) return;
    open = label;
    label.classList.add('is-open');
    const strip = document.getElementById('strip').getBoundingClientRect();
    const box = label.getBoundingClientRect();
    // The menu hangs from the label's left edge, at the strip's bottom edge.
    call('popup', label.dataset.menu, box.left, strip.bottom)
      .then(() => { open = null; label.classList.remove('is-open'); });
  };

  const bool = (v) => v === true;
  const set = (state) => {
    if (!state || typeof state !== 'object') return;
    if ('maximized' in state) {
      root.classList.toggle('maximized', bool(state.maximized));
      max.setAttribute('aria-label', bool(state.maximized) ? 'Restore' : 'Maximize');
    }
    if ('focused' in state) root.classList.toggle('unfocused', !bool(state.focused));
    if ('title' in state && typeof state.title === 'string') {
      title.textContent = state.title;
      title.title = state.title;
    }
    if ('theme' in state) {
      if (state.theme === 'light' || state.theme === 'dark') root.dataset.theme = state.theme;
      else delete root.dataset.theme;
    }
    if ('maxHover' in state) max.classList.toggle('is-hover', bool(state.maxHover));
    if ('maxPressed' in state) max.classList.toggle('is-pressed', bool(state.maxPressed));
    if ('customCaps' in state) root.classList.toggle('custom-caps', bool(state.customCaps));
  };
  const openMenu = (name) => popup(labels.find((l) => l.dataset.menu === name));
  Object.defineProperty(window, 'werkschaftStrip', { value: Object.freeze({ set, openMenu }) });
  if (native) {
    native.onState(set);
    native.onOpenMenu(openMenu);
  }

  const commands = { minimize: 'minimize', 'toggle-maximize': 'toggleMaximize', close: 'close' };
  labels.forEach((label) => label.addEventListener('mousedown', (e) => {
    if (e.button === 0) { e.preventDefault(); popup(label); }
  }));
  document.querySelectorAll('.cap').forEach((cap) => cap.addEventListener('click', (e) => {
    const command = commands[cap.dataset.cap];
    if (e.button === 0 && command) call(command);
  }));
  document.addEventListener('contextmenu', (e) => e.preventDefault());
})();
