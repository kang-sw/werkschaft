'use strict';
(() => {
  const root = document.documentElement;
  const maxBtn = document.querySelector('.desktop-cap.max');
  let lastMaximized = null;
  window.addEventListener('ws-titlebar-change', (event) => {
    if (!root.hasAttribute('data-desktop-titlebar')) return;
    const detail = event.detail || {};
    const inset = Number(detail.inset);
    const value = inset + 'px';
    if (Number.isFinite(inset) && inset >= 0 && root.style.getPropertyValue('--desktop-caption-inset') !== value) {
      root.style.setProperty('--desktop-caption-inset', value);
    }
    if (typeof detail.maximized === 'boolean' && detail.maximized !== lastMaximized) {
      lastMaximized = detail.maximized;
      if (detail.maximized) root.setAttribute('data-desktop-maximized', '1');
      else root.removeAttribute('data-desktop-maximized');
      if (maxBtn) maxBtn.setAttribute('aria-label', detail.maximized ? 'Restore' : 'Maximize');
    }
  });
  const menuBtn = document.querySelector('#desktop-menu, .local-titlebar button');
  if (menuBtn) {
    menuBtn.addEventListener('click', (event) => {
      if (!root.hasAttribute('data-desktop-titlebar')) return;
      const rect = event.currentTarget.getBoundingClientRect();
      window.__wsDesktopTitlebar?.popup({ x: rect.left, y: rect.bottom });
    });
  }
  const commands = { minimize: 'minimize', 'toggle-maximize': 'toggleMaximize', close: 'close' };
  const caps = document.getElementById('desktop-caps');
  if (caps) {
    caps.addEventListener('click', (event) => {
      if (root.getAttribute('data-desktop-titlebar') !== 'linux' || !window.__wsDesktopTitlebar) return;
      const button = event.target && event.target.closest ? event.target.closest('.desktop-cap[data-cap]') : null;
      const fn = button ? commands[button.getAttribute('data-cap')] : null;
      if (fn && typeof window.__wsDesktopTitlebar[fn] === 'function') window.__wsDesktopTitlebar[fn]();
    });
  }
})();
