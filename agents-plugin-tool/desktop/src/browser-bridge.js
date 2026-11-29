function installWerkschaftBrowserBridge(origin) {
  // Only the dashboard's own top frame gets the bridge. The shell never injects
  // it into a browser child: a child is another webview with no script of ours.
  if (window !== window.top || location.origin !== origin ||
      document.documentElement.hasAttribute('data-login-gate') || window.wsDaemonNativeBrowser) return;
  const mac = window.webkit?.messageHandlers?.werkschaftBrowser;
  const windows = window.chrome?.webview;
  const transport = mac || windows;
  if (!transport) return;
  const post = transport.postMessage.bind(transport);
  const listeners = new Set();
  // The native side answers only this top frame, by this one entry point.
  Object.defineProperty(window, '__werkschaftBrowserState', {
    value: (state) => {
      if (!state || typeof state !== 'object' || typeof state.id !== 'string') return;
      for (const listener of [...listeners]) {
        try { listener(state); } catch (e) {}
      }
    },
  });
  const send = (op, fields) => {
    try {
      post('werkschaft:browser:' + JSON.stringify({ op, ...fields }));
      return true;
    } catch (e) {
      return false;
    }
  };
  const rect = (b) => ({ x: +b.x || 0, y: +b.y || 0, w: +b.w || 0, h: +b.h || 0 });
  const api = {
    open: (id, url, bounds, visible = true) => send('open', { id, url, bounds: rect(bounds), visible: !!visible }),
    navigate: (id, url) => send('navigate', { id, url }),
    setBounds: (id, bounds) => send('setBounds', { id, bounds: rect(bounds) }),
    setVisible: (id, visible) => send('setVisible', { id, visible: !!visible }),
    goBack: (id) => send('goBack', { id }),
    goForward: (id) => send('goForward', { id }),
    reload: (id) => send('reload', { id }),
    close: (id) => send('close', { id }),
    onState: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  Object.defineProperty(window, 'wsDaemonNativeBrowser', { value: Object.freeze(api) });
  try {
    document.dispatchEvent(new CustomEvent('ws-daemon-native-browser-ready'));
  } catch (e) {}
}
