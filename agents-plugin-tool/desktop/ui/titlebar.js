'use strict';
window.addEventListener('ws-titlebar-change', (event) => {
  document.documentElement.style.setProperty('--desktop-caption-inset', event.detail.inset + 'px');
});
document.querySelector('.local-titlebar button').addEventListener('click', (event) => {
  const rect = event.currentTarget.getBoundingClientRect();
  window.__wsDesktopTitlebar?.popup({ x: rect.left, y: rect.bottom });
});
