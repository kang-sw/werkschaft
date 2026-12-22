import { ExtDockHub } from './ext-chat/hub.ts';

// The top handles belong to the Tracker strip, which mounts after this module.
function mount(): boolean {
  const handles = document.getElementById('tkhandles');
  if (!handles || !document.documentElement.hasAttribute('data-sysopen')) return false;
  new ExtDockHub(handles); return true;
}
if (!mount()) {
  const observer = new MutationObserver(() => { if (mount()) observer.disconnect(); });
  observer.observe(document.body, { childList: true, subtree: true });
  window.addEventListener('pagehide', () => observer.disconnect(), { once: true });
}
