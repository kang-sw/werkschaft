function installWerkschaftDragBridge(origin) {
  if (window !== window.top || location.origin !== origin ||
      document.documentElement.hasAttribute('data-login-gate') || window.wsDaemonNativeDrag) return;
  const mac = window.webkit?.messageHandlers?.werkschaftDrag;
  const windows = window.chrome?.webview;
  const transport = mac || windows;
  if (!transport) return;
  const post = transport.postMessage.bind(transport);
  const pending = new Map();
  // Ids start past any an earlier page in this window used, so a late
  // answer meant for that page never settles one of this page's drags.
  let next = Date.now() * 1000;
  const settle = (id, result) => {
    const resolve = pending.get(id);
    if (!resolve) return;
    pending.delete(id);
    resolve(result && typeof result === 'object' ? result : { ok: false, error: 'drag_unavailable' });
  };
  Object.defineProperty(window, '__werkschaftDragResult', { value: settle });
  // start begins an OS drag session over the files a daemon ticket names
  // (files-dnd.js asks the daemon for it). The page never names a path: the
  // shell redeems the ticket with the daemon itself. The promise settles
  // when the session is over, a drop that took the files or not.
  const start = (ticket) => new Promise((resolve) => {
    if (typeof ticket !== 'string' || !/^[0-9a-f]{32}$/.test(ticket)) {
      resolve({ ok: false, error: 'bad_ticket' });
      return;
    }
    const id = ++next;
    pending.set(id, resolve);
    // The shell answers every message it accepts; this only bounds one it
    // dropped (a frame it does not serve), so no promise outlives a minute.
    setTimeout(() => settle(id, { ok: false, error: 'timeout' }), 60000);
    try {
      post('werkschaft:drag:' + JSON.stringify({ id, ticket }));
    } catch (e) {
      settle(id, { ok: false, error: 'drag_unavailable' });
    }
  });
  Object.defineProperty(window, 'wsDaemonNativeDrag', { value: Object.freeze({ start }) });
  try {
    document.dispatchEvent(new CustomEvent('ws-daemon-native-drag-ready'));
  } catch (e) {}
}
