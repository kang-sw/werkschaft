'use strict';
// The dashboard preload. Sandboxed: it may require only 'electron' (and a few
// builtins), so it repeats the channel names of ipc-channels.cjs
// (test/preload.test.cjs asserts both lists stay equal).
//
// It ports the Tauri bridge scripts desktop/src/*-bridge.js. Their gates hold
// here: nothing is exposed unless the main process answers ws:init (only for
// the pinned dashboard's top frame), the page is that frame at that origin,
// and the page is not the daemon's login gate (<html data-login-gate>).
//
// Timing: the dashboard reads window.__wsDesktopCaps "before the page's
// scripts run" (dashboard-desktop-caps.js) and waits for each bridge's ready
// event otherwise. The gate attribute is on <html>, which does not exist when
// a preload runs, so the preload watches for <html> to be inserted (a
// microtask the parser delivers before the first script executes) and falls
// back to DOMContentLoaded, the moment the Tauri shell injected its bridges.
//
// Unavoidable differences from the Tauri scripts (contextBridge semantics):
// - Values cross worlds as copies, functions as proxies. Whether the main
//   world copy is frozen is contextBridge's choice; the exposed properties
//   themselves are read-only, as Object.defineProperty made them.
// - The native -> page entry points (__werkschaftUpdateStatus,
//   __werkschaftBrowserState, __werkschaftCaptureResult, __werkschaftDragResult,
//   __werkschaftNotifyResult, __werkschaftSpeechEvent) are not exposed: the
//   main process answers through IPC instead of page evaluation.
// - A callback passed twice is two proxies, so a Set no longer dedupes it.
const { contextBridge, ipcRenderer, webUtils } = require('electron');

const CHANNELS = Object.freeze({
  TITLEBAR_ANCHOR: 'ws:titlebar:anchor',
  TITLEBAR_THEME: 'ws:titlebar:theme',
  TITLEBAR_REPORT: 'ws:titlebar:report',
  TITLEBAR_POPUP: 'ws:titlebar:popup',
  TITLEBAR_COMMAND: 'ws:titlebar:command',
  TITLEBAR_STATE: 'ws:titlebar:state',

  TRACE_STATE: 'ws:trace:state',
  TRACE_TOGGLE: 'ws:trace:toggle',
  TRACE_CHANGED: 'ws:trace:changed',
  DUMP_COPY: 'ws:dump:copy',
  FRONTEND_BREADCRUMBS: 'ws:frontend:breadcrumbs',
  COMPANION_SHORTCUT: 'ws:companion-shortcut',
  CARD_RELOAD: 'ws:card-reload',
  INIT: 'ws:init',
  FOLDER_PICK: 'ws:folder:pick',
  WEBCARD_ADMIT: 'ws:webcard:admit',
  WEBCARD_REVOKE: 'ws:webcard:revoke',
  BROWSER: 'ws:browser',
  BROWSER_STATE: 'ws:browser-state',
  NOTIFY_CLICK: 'ws:notify-click',
  NOTIFY_CLEAR_ATTENTION: 'ws:notify-clear-attention',
  NOTIFY: 'ws:notify',
  CAMERA_READY: 'ws:window-camera:ready',
  CAMERA_LIST: 'ws:window-camera:list',
  CAMERA_ARM: 'ws:window-camera:arm',
  CAMERA_CAPTURE: 'ws:window-camera:capture',
  CAMERA_CANCEL: 'ws:window-camera:cancel',
  CAMERA_COLLECT: 'ws:window-camera:collect',
  CAMERA_PREPARED: 'ws:window-camera:prepared',
  CAMERA_RESULT: 'ws:window-camera:result',
  CAMERA_EVENT: 'ws:window-camera:event',
  CAMERA_COPY: 'ws:window-camera:copy',
  CAPTURE: 'ws:capture',
  DRAG: 'ws:drag',
  THEME: 'ws:theme',
  AUDIO_DUCK: 'ws:audio-duck',
  MEETING_RECORDING: 'ws:meeting-recording',
  SPEECH: 'ws:speech',
  SPEECH_EVENT: 'ws:speech-event',
  UPDATE: 'ws:update',
  UPDATE_STATUS: 'ws:update-status',
  UPDATE_NOTICE_READY: 'ws:update-notice:ready',
  UPDATE_NOTICE: 'ws:update-notice',
  UPDATE_NOTICE_ACK: 'ws:update-notice:ack',
  DASHBOARD_READY: 'ws:dashboard-ready',
  RUNTIME_STATE: 'ws:runtime-update:state',
  RUNTIME_APPLY: 'ws:runtime-update:apply',
  RUNTIME_DISMISS: 'ws:runtime-update:dismiss',
  RUNTIME_CHANGED: 'ws:runtime-update:changed',
  LOGIN_COPY: 'ws:login:copy',
  DAEMON_INFO: 'ws:daemon:info',
  DAEMON_REPLACE: 'ws:daemon:replace',
});

const expose = (key, value) => contextBridge.exposeInMainWorld(key, value);
const isTop = () => {
  try { return window === window.top; } catch { return false; }
};
const activated = () => navigator.userActivation?.isActive === true;
const loginGate = () => document.documentElement.hasAttribute('data-login-gate');

// One bounded request: settles once, with `onTimeout` after `ms`, with
// `failed` when the main process refuses, else with `accept(result)`.
function request(channel, payload, ms, onTimeout, failed, accept) {
  return new Promise((resolve) => {
    let done = false;
    let timer = null;
    const settle = (value) => {
      if (done) return;
      done = true;
      if (timer !== null) clearTimeout(timer);
      resolve(value);
    };
    timer = setTimeout(() => settle(onTimeout), ms);
    try {
      ipcRenderer.invoke(channel, payload).then((result) => settle(accept(result)), () => settle(failed));
    } catch (e) {
      settle(failed);
    }
  });
}

function installCaps(caps) {
  const features = Object.freeze(Array.isArray(caps?.features) ? caps.features.filter((f) => typeof f === 'string') : []);
  const frozen = Object.freeze({
    shell: String(caps?.shell ?? 'electron'),
    apiVersion: Number(caps?.apiVersion ?? 1),
    shellVersion: String(caps?.shellVersion ?? ''),
    platform: String(caps?.platform ?? ''),
    features,
  });
  expose('__wsDesktopCaps', frozen);
  return frozen;
}

// update-bridge.js + the contract's runtimeUpdate / login / daemon.
function installDesktop(init) {
  const onCompanionShortcut = (callback) => {
    ipcRenderer.on(CHANNELS.COMPANION_SHORTCUT, () => callback());
  };
  const cardReloadListeners = new Set();
  ipcRenderer.on(CHANNELS.CARD_RELOAD, () => {
    if (!isTop() || location.origin !== init.origin || loginGate()) return;
    for (const callback of [...cardReloadListeners]) {
      try { callback(); } catch {}
    }
  });
  const onCardReload = (callback) => {
    if (typeof callback !== 'function') return () => false;
    cardReloadListeners.add(callback);
    return () => cardReloadListeners.delete(callback);
  };
  const copyDumpPath = (path) => ipcRenderer.invoke(CHANNELS.DUMP_COPY, path).then((ok) => ok === true, () => false);
  const channel = init.update?.channel ?? null;
  const send = (command) => {
    if (navigator.userActivation?.isActive === false) return;
    ipcRenderer.send(CHANNELS.UPDATE, command);
  };
  let status = { state: 'phase', phase: init.update?.phase ?? { phase: 'unchecked' } };
  let listener;
  ipcRenderer.on(CHANNELS.UPDATE_STATUS, (_event, next) => {
    status = next;
    if (listener) listener(status);
  });
  // Notices the main process holds until a subscriber has run without
  // throwing. They are not a `status` that a later subscriber starts from.
  const delivered = new Set();
  ipcRenderer.on(CHANNELS.UPDATE_NOTICE, (_event, notice) => {
    if (!listener || !isTop() || location.origin !== init.origin || loginGate()) return;
    if (!notice || typeof notice.id !== 'string') return;
    if (!delivered.has(notice.id)) {
      try { listener(notice.status); } catch { return; }
      delivered.add(notice.id);
    }
    ipcRenderer.send(CHANNELS.UPDATE_NOTICE_ACK, notice.id);
  });
  const update = Object.freeze({
    channel: () => Object.freeze(channel),
    check: () => send('check'),
    checkCanary: () => send('canary'),
    backToStable: () => send('stable-return'),
    download: () => send('download'),
    skip: () => send('skip'),
    restart: () => send('restart'),
    onStatus: (callback) => {
      if (typeof callback !== 'function') return;
      listener = callback;
      callback(status);
      ipcRenderer.send(CHANNELS.UPDATE_NOTICE_READY);
    },
  });

  const runtimeListeners = new Set();
  ipcRenderer.on(CHANNELS.RUNTIME_CHANGED, (_event, state) => {
    if (!state || typeof state !== 'object') return;
    for (const callback of [...runtimeListeners]) {
      try { callback(state); } catch (e) {}
    }
  });
  const refused = () => Promise.resolve({ ok: false, error: 'user-activation' });
  const runtimeUpdate = Object.freeze({
    state: () => ipcRenderer.invoke(CHANNELS.RUNTIME_STATE),
    onChange: (callback) => {
      if (typeof callback !== 'function') return () => false;
      runtimeListeners.add(callback);
      return () => runtimeListeners.delete(callback);
    },
    apply: () => (activated() ? ipcRenderer.invoke(CHANNELS.RUNTIME_APPLY) : refused()),
    dismiss: () => {
      ipcRenderer.send(CHANNELS.RUNTIME_DISMISS);
    },
  });
  const login = Object.freeze({
    copyLink: () => ipcRenderer.invoke(CHANNELS.LOGIN_COPY).then((copied) => copied === true, () => false),
  });
  const daemon = Object.freeze({
    info: () => ipcRenderer.invoke(CHANNELS.DAEMON_INFO),
    replace: () => (activated() ? ipcRenderer.invoke(CHANNELS.DAEMON_REPLACE) : refused()),
  });

  const trace = {};
  if (init.caps?.features?.includes('trace-capture.v1')) {
    const listeners = new Set();
    ipcRenderer.on(CHANNELS.TRACE_CHANGED, (_event, snapshot) => {
      for (const callback of [...listeners]) {
        try { callback(snapshot); } catch {}
      }
    });
    trace.traceCapture = Object.freeze({
      state: () => ipcRenderer.invoke(CHANNELS.TRACE_STATE).catch(() => null),
      toggle: () => activated() ? ipcRenderer.invoke(CHANNELS.TRACE_TOGGLE).catch(() => null) : Promise.resolve(null),
      onChange: (callback) => {
        if (typeof callback !== 'function') return () => false;
        listeners.add(callback);
        return () => listeners.delete(callback);
      },
    });
  }
  // An unconfigured updater (init.update null) exposes no `update` at all.
  expose('werkschaftDesktop', Object.freeze(init.update ? { update, runtimeUpdate, login, daemon, onCompanionShortcut, onCardReload, copyDumpPath, ...trace } : { runtimeUpdate, login, daemon, onCompanionShortcut, onCardReload, copyDumpPath, ...trace }));
  if (init.update) window.dispatchEvent(new Event('werkschaft-update-ready'));
}

// notify-bridge.js: resolves true once the shell showed the notification.
function installNotify() {
  const text = (value, limit) =>
    Array.from(String(value ?? ''), (c) => (c.length === 1 && c >= '\uD800' && c <= '\uDFFF' ? '�' : c))
      .slice(0, limit)
      .join('');
  const notify = (title, body, tag, opts) => {
    const extra = {};
    if (opts && typeof opts === 'object' && (Object.getPrototypeOf(opts) === Object.prototype || Object.getPrototypeOf(opts) === null)) {
      for (const key of ['urgency', 'sessionId', 'topic']) {
        if (opts[key] !== undefined) extra[key] = opts[key];
      }
    }
    return request(
    CHANNELS.NOTIFY,
    { title: text(title, 200), body: text(body, 1000), tag: text(tag, 300), ...extra },
    // A shell that does not answer counts as a failed native delivery.
    10000, false, false, (shown) => shown === true,
  );
  };
  const listeners = new Set();
  ipcRenderer.on(CHANNELS.NOTIFY_CLICK, (_event, notice) => {
    for (const cb of [...listeners]) {
      try { cb({ tag: notice.tag, sessionId: notice.sessionId, topic: notice.topic }); } catch {}
    }
  });
  const onClick = (cb) => {
    if (typeof cb !== 'function') return () => false;
    listeners.add(cb);
    return () => listeners.delete(cb);
  };
  const clearAttention = () => ipcRenderer.send(CHANNELS.NOTIFY_CLEAR_ATTENTION);
  expose('werkschaftNotify', Object.freeze({ notify, onClick, clearAttention }));
}

// capture-bridge.js.
function installCapture() {
  const unavailable = { ok: false, error: 'screenshot_unavailable' };
  const isPlainObject = (value) => {
    if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
    const prototype = Object.getPrototypeOf(value);
    return prototype === null || Object.getPrototypeOf(prototype) === null;
  };
  const capture = (opts) => {
    const rect = opts && isPlainObject(opts.rect) ? opts.rect : null;
    const payload = rect ? {
      rect: { x: rect.x, y: rect.y, width: rect.width, height: rect.height },
    } : {};
    return request(CHANNELS.CAPTURE, payload, 15000, { ok: false, error: 'timeout' }, unavailable,
    (result) => (result && typeof result === 'object' ? result : unavailable));
  };
  expose('wsDaemonNativeCapture', Object.freeze({ capture }));
  try { document.dispatchEvent(new CustomEvent('ws-daemon-native-capture-ready')); } catch (e) {}
}

const DASHBOARD_PATH = /^(?:\/|\/s\/[a-z0-9]{1,64}|\/w\/.+|\/insights|\/settings)$/;

// Tells the main process that a real dashboard document has loaded, not the
// login gate, a file preview or an error answer from the same origin.
function installDashboardReady(origin) {
  const report = () => {
    const root = document.documentElement, url = new URL(location.href);
    if (!isTop() || url.origin !== origin || loginGate() || url.searchParams.has('login')) return;
    if (!root.getAttribute('data-mode') || !root.hasAttribute('data-assets') || !DASHBOARD_PATH.test(url.pathname)) return;
    ipcRenderer.send(CHANNELS.DASHBOARD_READY);
  };
  if (document.readyState === 'complete') report();
  else window.addEventListener('load', report, { once: true });
}

// Only the isolated preload vouches for the document after the login gate.
// A same-origin file preview or other daemon response is not a dashboard.
function installWindowCamera(init) {
  const secondary = init.secondary === true;
  if (!secondary && !init.caps?.features?.includes('capture.window.v1')) return;
  const root = document.documentElement;
  const mode = root.getAttribute('data-mode');
  const studio = secondary && location.pathname === '/companion/studio' && mode === 'rig-studio';
  const eligible = () => {
    if (!isTop() || location.origin !== init.origin || loginGate() || new URL(location.href).searchParams.has('login')) return false;
    if (studio) return location.pathname === '/companion/studio';
    return !!mode && root.hasAttribute('data-assets') &&
      DASHBOARD_PATH.test(location.pathname);
  };
  if (!eligible()) return;
  const maxBytes = 2 * 1024 * 1024;
  let collector;
  const api = {
    onCollect(fn) {
      if (typeof fn !== 'function') return () => {};
      collector = fn;
      return () => { if (collector === fn) collector = null; };
    },
  };
  ipcRenderer.on(CHANNELS.CAMERA_COLLECT, async (_event, { id, token }) => {
    if (!eligible()) return;
    // Confirm the shell hid its controls even when DOM collection stalls.
    // Schedule before invoking it so the second frame precedes the DOM walk.
    const prepared = () => {
      if (!eligible() || (!secondary && root.getAttribute('data-camera-chrome') !== 'hidden')) return;
      ipcRenderer.send(CHANNELS.CAMERA_PREPARED, {
        id, token, width: window.innerWidth, height: window.innerHeight, density: window.devicePixelRatio,
      });
    };
    if (secondary) prepared();
    else window.requestAnimationFrame(() => window.requestAnimationFrame(prepared));
    let snapshot = null;
    try {
      const raw = await collector?.(id);
      if (raw && Array.isArray(raw.nodes) && raw.nodes.length <= 1500) {
        const json = JSON.stringify(raw);
        if (json.length <= maxBytes && new TextEncoder().encode(json).length <= maxBytes) snapshot = json;
      }
    } catch {}
    if (eligible()) ipcRenderer.send(CHANNELS.CAMERA_RESULT, { id, token, snapshot });
  });
  if (!secondary) {
    const SHORTCUT_GRANT_MS = 5000;
    const listeners = new Set();
    // Main calls preventDefault on the in-app freeze shortcut, so the page
    // receives no transient user activation for that key press. Hold a bounded
    // single-use stand-in grant for the target main named.
    let grant = null;
    const takeGrant = (target) => {
      if (!grant) return false;
      const current = grant;
      if (performance.now() >= current.until) {
        grant = null;
        return false;
      }
      if (current.target !== target) return false;
      grant = null;
      return true;
    };
    ipcRenderer.on(CHANNELS.CAMERA_EVENT, (_event, payload) => {
      if (!eligible()) return;
      if (payload?.type === 'shortcut' && Number.isSafeInteger(payload.target)) {
        grant = { target: payload.target, until: performance.now() + SHORTCUT_GRANT_MS };
      }
      for (const fn of [...listeners]) {
        try { fn(payload); } catch {}
      }
    });
    api.onEvent = (fn) => {
      if (typeof fn !== 'function') return () => {};
      listeners.add(fn);
      return () => listeners.delete(fn);
    };
    api.list = () => eligible() ? ipcRenderer.invoke(CHANNELS.CAMERA_LIST) : Promise.resolve([]);
    api.arm = (id, target) => activated() && eligible() && typeof id === 'string' && id.length <= 128 && Number.isSafeInteger(target)
      ? ipcRenderer.invoke(CHANNELS.CAMERA_ARM, { id, target }) : Promise.resolve(false);
    api.capture = (id, target) => {
      if (!eligible() || typeof id !== 'string' || id.length > 128 || !Number.isSafeInteger(target)) {
        return Promise.resolve(false);
      }
      const usedGrant = takeGrant(target);
      if (!activated() && !usedGrant) return Promise.resolve(false);
      return ipcRenderer.invoke(CHANNELS.CAMERA_CAPTURE, { id, target });
    };
    api.cancel = (id) => {
      if (eligible() && typeof id === 'string' && id.length <= 128) ipcRenderer.send(CHANNELS.CAMERA_CANCEL, id);
    };
    // No user activation: main preventDefaults the relayed copy chord, so the
    // page never sees that key press. Main checks the sender and review stage.
    const tag = (value) => Object.prototype.toString.call(value);
    api.copy = (payload) => {
      const unavailable = { ok: false, code: 'unavailable' };
      const png = payload && typeof payload === 'object' ? payload.png : undefined;
      const text = payload && typeof payload === 'object' ? payload.text : undefined;
      const bytes = ArrayBuffer.isView(png) ? tag(png) === '[object Uint8Array]' : tag(png) === '[object ArrayBuffer]';
      if (!eligible() || !bytes || (text !== undefined && typeof text !== 'string')) return Promise.resolve(unavailable);
      return ipcRenderer.invoke(CHANNELS.CAMERA_COPY, text === undefined ? { png } : { png, text })
        .then((result) => (result && typeof result === 'object' ? result : unavailable), () => unavailable);
    };
  }
  expose('wsWindowCamera', Object.freeze(api));
  const ready = () => {
    if (eligible() && (!studio || document.querySelector('#studioApp'))) ipcRenderer.send(CHANNELS.CAMERA_READY);
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready, { once: true });
  else ready();
}

// drag-bridge.js: the page names a daemon ticket, never a path.
function installDrag() {
  const unavailable = { ok: false, error: 'drag_unavailable' };
  const start = (ticket) => {
    if (typeof ticket !== 'string' || !/^[0-9a-f]{32}$/.test(ticket)) {
      return Promise.resolve({ ok: false, error: 'bad_ticket' });
    }
    // The shell answers every request it accepts; this only bounds one it
    // dropped, so no promise outlives a minute.
    return request(CHANNELS.DRAG, { ticket }, 60000, { ok: false, error: 'timeout' }, unavailable,
      (result) => (result && typeof result === 'object' ? result : unavailable));
  };
  expose('wsDaemonNativeDrag', Object.freeze({ start }));
  try { document.dispatchEvent(new CustomEvent('ws-daemon-native-drag-ready')); } catch (e) {}
}

// browser-bridge.js.
function installBrowser() {
  const listeners = new Set();
  ipcRenderer.on(CHANNELS.BROWSER_STATE, (_event, state) => {
    if (!state || typeof state !== 'object' || typeof state.id !== 'string') return;
    for (const listener of [...listeners]) {
      try { listener(state); } catch (e) {}
    }
  });
  const send = (op, fields) => {
    try {
      ipcRenderer.send(CHANNELS.BROWSER, { op, ...fields });
      return true;
    } catch (e) {
      return false;
    }
  };
  const rect = (b) => ({ x: +b.x || 0, y: +b.y || 0, w: +b.w || 0, h: +b.h || 0 });
  const api = {
    // cardKey and covered are browser.v2: a call without a key keeps the exact
    // browser.v1 message, which is all an older dashboard ever sends.
    open: (id, url, bounds, visible = true, cardKey, covered = false) => send('open', {
      id, url, bounds: rect(bounds), visible: !!visible,
      ...(cardKey === undefined || cardKey === null ? {} : { cardKey, covered: !!covered }),
    }),
    navigate: (id, url) => send('navigate', { id, url }),
    setBounds: (id, bounds) => send('setBounds', { id, bounds: rect(bounds) }),
    setVisible: (id, visible) => send('setVisible', { id, visible: !!visible }),
    goBack: (id) => send('goBack', { id }),
    goForward: (id) => send('goForward', { id }),
    reload: (id) => send('reload', { id }),
    close: (id) => send('close', { id }),
    // browser.v2. The main process validates every value (browser-msg.cjs).
    setCover: (id, covered) => send('setCover', { id, covered: !!covered }),
    snapshotReady: (id, gen) => send('snapshotReady', { id, gen }),
    setPageZoom: (id, zoomPercent) => send('setPageZoom', { id, zoomPercent }),
    resetPageZoom: (id) => send('resetPageZoom', { id }),
    stop: (id) => send('stop', { id }),
    hardReload: (id) => send('hardReload', { id }),
    edit: (id, action) => send('edit', { id, action }),
    openExternal: (id, url) => send('openExternal', { id, url }),
    discard: (cardKey) => send('discard', { cardKey }),
    onState: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  expose('wsDaemonNativeBrowser', Object.freeze(api));
  try { document.dispatchEvent(new CustomEvent('ws-daemon-native-browser-ready')); } catch (e) {}
}

// speech-bridge.js; installed only when the shell loaded a native backend.
function installSpeech() {
  const sanitizeLocale = (locale) => {
    if (typeof locale !== 'string') return undefined;
    const trimmed = locale.trim();
    if (!trimmed) return undefined;
    return trimmed.slice(0, 35);
  };
  const send = (op, locale) => {
    const payload = { op };
    const clean = sanitizeLocale(locale);
    if (clean) payload.locale = clean;
    try {
      ipcRenderer.invoke(CHANNELS.SPEECH, payload).catch(() => {});
      return true;
    } catch (e) {
      return false;
    }
  };
  ipcRenderer.on(CHANNELS.SPEECH_EVENT, (_event, detail) => {
    if (!detail || typeof detail !== 'object') return;
    window.dispatchEvent(new CustomEvent('ws-native-speech', { detail }));
  });
  expose('werkschaftSpeech', Object.freeze({
    status: (locale) => send('status', locale),
    start: (locale) => send('start', locale),
    stop: () => send('stop'),
    cancel: () => send('cancel'),
  }));
  window.dispatchEvent(new CustomEvent('ws-native-speech-bridge'));
}

function installMeetingRecording() {
  expose('werkschaftMeetingRecording', Object.freeze({
    start: () => ipcRenderer.invoke(CHANNELS.MEETING_RECORDING, { op: 'start' }),
    heartbeat: (token) => ipcRenderer.invoke(CHANNELS.MEETING_RECORDING, { op: 'heartbeat', token }),
    stop: (token) => ipcRenderer.invoke(CHANNELS.MEETING_RECORDING, { op: 'stop', token }),
  }));
}

function installAudioDuck() {
  expose('werkschaftAudioDuck', Object.freeze({
    duck: (percent) => ipcRenderer.invoke(CHANNELS.AUDIO_DUCK, { op: 'duck', percent }),
    heartbeat: (token) => ipcRenderer.invoke(CHANNELS.AUDIO_DUCK, { op: 'heartbeat', token }),
    restore: (token) => ipcRenderer.invoke(CHANNELS.AUDIO_DUCK, { op: 'restore', token }),
  }));
}

// theme-bridge.js: reports the resolved theme ('light' | 'dark') on change.
function installTheme() {
  const root = document.documentElement;
  let last = '';
  const report = () => {
    const theme = root.getAttribute('data-theme') === 'light' ? 'light' : 'dark';
    if (theme === last) return;
    last = theme;
    try {
      ipcRenderer.send(CHANNELS.THEME, theme);
    } catch (e) {
      last = '';
    }
  };
  expose('werkschaftThemeBridge', true);
  new MutationObserver(report).observe(root, { attributes: true, attributeFilter: ['data-theme'] });
  report();
}

function installFolderDrop() {
  contextBridge.exposeInMainWorld('werkschaftFolderDrop', Object.freeze({
    pathFor(file) {
      try {
        const p = webUtils.getPathForFile(file);
        return typeof p === 'string' ? p : '';
      } catch { return ''; }
    },
  }));
}

// The sandbox cannot import the main-process validator. Enforce the wire
// format on both sides, including the size before any redaction reduces it.
const encoder = new TextEncoder();
const utf8Bytes = value => encoder.encode(value).length;
const breadcrumbKinds = new Set([
  'console.error', 'console.warn', 'resource-error', 'error', 'unhandledrejection',
  'csp', 'webgl', 'canvas', 'lifecycle', 'boot', 'intervention', 'unclean-exit',
]);
const breadcrumbLimits = { message: 2048, source: 512, session: 128, tab: 128 };
const breadcrumbFields = ['seq', 't', 'kind', ...Object.keys(breadcrumbLimits)];

// Check the flat schema before serialization. Never walk arbitrary nested
// data or let an accessor/toJSON change the batch after the byte check.
function breadcrumbRecord(value, keys) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  if (proto !== null && proto !== Object.prototype) return false;
  return Reflect.ownKeys(value).every(key => {
    const field = Object.getOwnPropertyDescriptor(value, key);
    return keys.includes(key) && field.enumerable && Object.hasOwn(field, 'value');
  });
}

function validBreadcrumbs(batch, previous) {
  if (!breadcrumbRecord(batch, ['entries', 'fatal']) || !Object.hasOwn(batch, 'entries') ||
      (Object.hasOwn(batch, 'fatal') && typeof batch.fatal !== 'boolean')) return false;
  const { entries } = batch;
  if (!Array.isArray(entries) || Object.getPrototypeOf(entries) !== Array.prototype ||
      !entries.length || entries.length > 32 ||
      Reflect.ownKeys(entries).length !== entries.length + 1) return false;
  for (let i = 0; i < entries.length; i++) {
    const entry = Object.getOwnPropertyDescriptor(entries, i)?.value;
    if (!breadcrumbRecord(entry, breadcrumbFields) ||
        !['seq', 't', 'kind', 'message'].every(key => Object.hasOwn(entry, key)) ||
        !Number.isSafeInteger(entry.seq) || entry.seq <= previous ||
        !Number.isSafeInteger(entry.t) || entry.t <= 0 || entry.t > 8_640_000_000_000_000 ||
        !breadcrumbKinds.has(entry.kind)) return false;
    for (const [key, max] of Object.entries(breadcrumbLimits)) {
      if (!Object.hasOwn(entry, key)) continue;
      const value = entry[key];
      if (typeof value !== 'string' || value.length > max || utf8Bytes(value) > max) return false;
    }
    previous = entry.seq;
  }
  return utf8Bytes(JSON.stringify(batch)) <= 65_536;
}

function scrubBreadcrumb(value, max) {
  // Mask the entire field for ambiguous headers, assignments and embedded
  // credentials. Keep safe surrounding prose for ordinary URL references.
  let text = value.replace(/[\x00-\x1f\x7f\u2028\u2029]/g, ' ')
    .replace(/(?:[a-z][a-z0-9+.-]{0,30}:)?\/\/[^\s"'<>]+|(?:data|blob):[^\s"'<>]+|[?#][^\s"'<>]+/gi, '[url]');
  if (/\b(?:bearer|basic|digest)\s+\S|(?:^|[\s"(/])[^\s:@/]+:[^\s@/]+@|<(?:input|script|style)\b/i.test(text) ||
      /(?:token|secret|passw|pwd|auth|cookie|bearer|credential|signature|ticket|session[-_. ]?(?:key|link)|(?:api|access|private)[-_. ]?key|code_challenge|(?:user|device)_?code|verifier|ws_dashboard_(?:localhost|screenshot_render))[\w.-]*\\*["']?\s*[:=]/i.test(text) ||
      /(?:^|[^a-z0-9])(?:session|login|key|link|sig|code|(?:state|otp|private)(?:[-_. ][\w.-]*)?)\\*["']?\s*[:=]/i.test(text)) return '[redacted]';
  text = text.replace(/\beyJ[\w-]+\.[\w-]+\.[\w-]*/g, '[jwt]')
    .replace(/\b(?:sk-[\w-]{16,}|ghp_\w{20,}|AIza[\w-]{20,})/g, '[redacted]')
    .replace(/[a-f0-9]{32,}/gi, '[hex]');
  return utf8Bytes(text) <= max ? text : '[redacted]';
}

function installFrontendLog(origin) {
  const eligible = () => {
    const url = new URL(location.href);
    return isTop() && location.origin === origin && !loginGate() &&
      !url.searchParams.has('login') && url.searchParams.get('frame') !== '1' &&
      DASHBOARD_PATH.test(url.pathname);
  };
  if (!eligible()) return;

  // Send the leading delta promptly. Keep only the newest bounded batch
  // while throttled, with one wakeup only when there is something to send.
  let pending = [], bytes = 0, fatal = false, previous = 0;
  let timer = null, lastSend = -Infinity, lastFatal = -Infinity;
  function send() {
    if (timer !== null) clearTimeout(timer);
    timer = null;
    const batch = { entries: pending.map(item => item.entry) };
    if (fatal) batch.fatal = true;
    pending = [];
    bytes = 0;
    fatal = false;
    try {
      if (!eligible()) return;
      lastSend = performance.now();
      if (batch.fatal) lastFatal = lastSend;
      ipcRenderer.send(CHANNELS.FRONTEND_BREADCRUMBS, batch);
    } catch {} // Diagnostics must never trigger a new frontend error.
  }
  function mirror(batch) {
    try {
      if (!eligible() || !validBreadcrumbs(batch, previous)) return;
      for (const item of batch.entries) {
        const entry = { seq: item.seq, t: item.t, kind: item.kind };
        for (const [key, max] of Object.entries(breadcrumbLimits)) {
          if (Object.hasOwn(item, key)) entry[key] = scrubBreadcrumb(item[key], max);
        }
        const size = utf8Bytes(JSON.stringify(entry)) + 1; // including the comma
        pending.push({ entry, size });
        bytes += size;
        previous = entry.seq;
      }
      fatal ||= batch.fatal === true;
      const overhead = fatal ? '{"entries":[],"fatal":true}'.length : '{"entries":[]}'.length;
      while (pending.length > 32 || bytes - 1 + overhead > 65_536) bytes -= pending.shift().size;
      const now = performance.now();
      const delay = 100 - (now - lastSend);
      if (delay <= 0 || (fatal && now - lastFatal >= 10_000)) send();
      else if (timer === null) timer = setTimeout(send, delay);
    } catch {} // Treat uncloneable or malformed input as an invalid batch.
  }
  expose('werkschaftFrontendLog', Object.freeze({ mirror }));
}

function installWebcard(init, caps) {
  const live = () => isTop() && location.origin === init.origin && !loginGate();
  if (caps.features.includes('folder-picker.v1')) {
    expose('werkschaftFolderPicker', Object.freeze({
      pick: async () => {
        if (!live() || !activated()) return { canceled: true };
        try {
          const result = await ipcRenderer.invoke(CHANNELS.FOLDER_PICK);
          if (!live() || result?.canceled !== false || typeof result.path !== 'string' || !result.path) return { canceled: true };
          return { canceled: false, path: result.path };
        } catch { return { canceled: true }; }
      },
    }));
    window.dispatchEvent(new Event('werkschaft-folder-picker-ready'));
  }
  if (caps.features.includes('webcard-subframe.v1')) {
    const invoke = async (channel, pair) => {
      if (!live() || typeof pair?.id !== 'string' || typeof pair?.origin !== 'string') return false;
      try {
        const result = await ipcRenderer.invoke(channel, { id: pair.id, origin: pair.origin });
        return live() && result === true;
      } catch { return false; }
    };
    expose('werkschaftWebcard', Object.freeze({
      admit: pair => invoke(CHANNELS.WEBCARD_ADMIT, pair),
      revoke: pair => invoke(CHANNELS.WEBCARD_REVOKE, pair),
    }));
    window.dispatchEvent(new Event('werkschaft-webcard-ready'));
  }
}

function installAll(init) {
  installFrontendLog(init.origin);
  const caps = installCaps(init.caps);
  // The update bridge first: the daemon notice offers its check.
  installDesktop(init);
  installNotify();
  installCapture();
  installDrag();
  installBrowser();
  if (caps.features.includes('folder-drop.v1')) installFolderDrop();
  installWebcard(init, caps);
  if (caps.features.includes('speech.v1')) installSpeech();
  if (caps.features.includes('audio-duck.v1')) installAudioDuck();
  if (caps.features.includes('meeting-recording.v1')) installMeetingRecording();
  installTheme();
  installDashboardReady(init.origin);
}

function installTitlebar() {
  let live = false;
  let latest = null;
  const supportedPlatform = (value) => value === 'win32' || value === 'linux';
  const publish = (value) => {
    if (!live || !value) return;
    const detail = { inset: value.inset, height: value.height, maximized: value.maximized };
    if (latest && JSON.stringify(latest) === JSON.stringify(detail)) return;
    latest = detail;
    window.dispatchEvent(new CustomEvent('ws-titlebar-change', { detail }));
  };
  const command = (name) => {
    if (!live || navigator.userActivation?.isActive !== true) return Promise.resolve(false);
    return ipcRenderer.invoke(CHANNELS.TITLEBAR_COMMAND, name).catch(() => false);
  };
  ipcRenderer.on(CHANNELS.TITLEBAR_STATE, (_event, value) => publish(value));
  contextBridge.exposeInMainWorld('__wsDesktopTitlebar', Object.freeze({
    popup: (point) => {
      if (!live || navigator.userActivation?.isActive !== true) return Promise.resolve(false);
      return ipcRenderer.invoke(CHANNELS.TITLEBAR_POPUP, { x: point?.x, y: point?.y }).catch(() => false);
    },
    minimize: () => command('minimize'),
    toggleMaximize: () => command('toggle-maximize'),
    close: () => command('close'),
  }));
  const report = () => {
    const marker = !!document.querySelector?.('meta[name="ws-unified-titlebar"][content="1"]');
    ipcRenderer.invoke(CHANNELS.TITLEBAR_REPORT, marker).then((answer) => {
      if (!answer?.unified || !supportedPlatform(answer.platform)) return;
      document.documentElement.setAttribute('data-desktop-titlebar', answer.platform);
      live = true;
      publish(answer);
      const anchor = () => {
        const button = document.querySelector('#desktop-menu, #desktop-app-menu, .desktop-app-menu, .local-titlebar button, [data-titlebar-menu]');
        if (!button) return;
        const rect = button.getBoundingClientRect();
        ipcRenderer.send(CHANNELS.TITLEBAR_ANCHOR, { x: rect.left, y: rect.bottom });
      };
      anchor();
      window.addEventListener('resize', anchor);
      const root = document.documentElement;
      const theme = () => ipcRenderer.send(CHANNELS.TITLEBAR_THEME,
        root.getAttribute('data-theme') === 'light' ? 'light' : 'dark');
      new MutationObserver(theme).observe(root, { attributes: true, attributeFilter: ['data-theme'] });
      theme();
    }, () => {});
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', report, { once: true });
  else report();
}

function start() {
  let init = null;
  try {
    init = ipcRenderer.sendSync(CHANNELS.INIT);
  } catch (e) {
    return;
  }
  if (!init || typeof init !== 'object' || typeof init.origin !== 'string') return;
  if (!isTop() || location.origin !== init.origin) return;
  if (init.secondary === true) {
    // notify.rs mark_secondary: the page only learns it is a secondary.
    expose('werkschaftSecondary', true);
  }
  if (!init.secondary && (init.caps?.platform === 'win32' || init.caps?.platform === 'linux')) installTitlebar();
  let decided = false;
  let observer = null;
  const decide = () => {
    if (decided || !document.documentElement) return;
    decided = true;
    if (observer) observer.disconnect();
    if (location.origin !== init.origin || loginGate()) return;
    installWindowCamera(init);
    if (init.secondary) {
      installCaps(init.caps);
      installCapture();
      if (init.audioDuck === true) installAudioDuck();
      if (init.meetingRecording === true) installMeetingRecording();
    } else installAll(init);
  };
  if (document.documentElement) {
    decide();
    return;
  }
  try {
    observer = new MutationObserver(decide);
    observer.observe(document, { childList: true });
  } catch (e) {}
  document.addEventListener('DOMContentLoaded', decide, { once: true });
}

start();
