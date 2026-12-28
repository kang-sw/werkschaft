'use strict';
// The main-process side of every dashboard page bridge (DASHBOARD channels of
// ipc-channels.cjs, all but ws:init, breadcrumbs and ws:dashboard-ready, which
// main.cjs answers). Each handler
// re-checks the main pinned-origin top frame (tracked shell frames for
// audio, recording, rect capture and camera responses), and validates the payload's shape and size
// as the Rust bridges did. User activation for arm/capture/apply/replace is
// enforced by the preload; this side only validates.
//
// installNativeBridges({ ipcMain, isDashboardSender, getMainWindow, runtime,
//   updater, cards, speech, audioDuck, Notification, clipboard, shell, dialog,
//   nativeImage, ClipboardItem, app, platform, aumid, paths, log, timers,
//   getWindows, getCards, screen, locale?, onTheme?, replaceDaemon?, now?, fs?, iconPath? })
//   -> { dispose(), camera, speechTeardown(reason), audioDuckRestore(reason), notifier, capturer, dragger }

const { DASHBOARD } = require('./ipc-channels.cjs');
const { jsonBytes, isPlainObject, safeSend, currentUrl, isDashboardUrl, logger } = require('./bridge-util.cjs');
const { parseNotice, createNotifier } = require('./notify.cjs');
const { createCapturer } = require('./capture.cjs');
const { createWindowCamera } = require('./window-camera.cjs');
const { createDragger } = require('./drag.cjs');
const { createSpeechForwarder } = require('./speech-forward.cjs');
const { createAudioDuckLeases } = require('./audio-duck-leases.cjs');

const { createMeetingRecording, recordingImage } = require('./meeting-recording.cjs');

const BROWSER_MAX = 4096;
const THEME_MAX = 32;
const UPDATE_MAX = 40;
const UPDATE_COMMANDS = Object.freeze(['check', 'canary', 'stable-return', 'download', 'skip', 'restart']);
const THEMES = Object.freeze(['light', 'dark']);
const THEME_PREFIX = 'werkschaft:theme:';

// strip_msg.rs `parse_theme`, widened to the Electron preload's shapes:
// 'light' | 'dark' | 'werkschaft:theme:light|dark' | { theme }. Exact match
// only; anything else (case, whitespace, 'auto') is null.
function parseTheme(payload) {
  if (jsonBytes(payload) > THEME_MAX) return null;
  let value = payload;
  if (isPlainObject(payload)) {
    if (Object.keys(payload).length !== 1) return null;
    value = payload.theme;
  }
  if (typeof value !== 'string') return null;
  if (value.startsWith(THEME_PREFIX)) value = value.slice(THEME_PREFIX.length);
  return THEMES.includes(value) ? value : null;
}

// The update bridge's command: one of UPDATE_COMMANDS, or null.
function parseUpdateCommand(payload) {
  if (typeof payload !== 'string' || payload.length > UPDATE_MAX) return null;
  return UPDATE_COMMANDS.includes(payload) ? payload : null;
}

// The browser bridge's request: { op, ...fields } within BROWSER_MAX bytes.
function parseBrowserRequest(payload) {
  if (!isPlainObject(payload) || typeof payload.op !== 'string' || !payload.op) return null;
  if (jsonBytes(payload) > BROWSER_MAX) return null;
  const { op, ...fields } = payload;
  return { op, fields };
}

const message = (error) => (error && error.message ? error.message : String(error));

function isMainWindowFocusedAndVisible(win) {
  return !!(win && !win.isDestroyed() && win.isVisible() && !win.isMinimized() && win.isFocused());
}

function installNativeBridges(options = {}) {
  const {
    ipcMain, isDashboardSender, isAudioDuckSender = isDashboardSender, isCaptureSender = isDashboardSender, getMainWindow, runtime, updater, cards, speech, audioDuck,
    Notification, clipboard, app, dock = app?.dock, platform = process.platform, aumid, log, timers,
    nativeImage, ClipboardItem, onTheme, replaceDaemon, now, fs, iconPath, traceCapture,
    locale = () => app?.getLocale?.(),
  } = options;
  if (!ipcMain || typeof isDashboardSender !== 'function') throw new TypeError('installNativeBridges needs ipcMain and isDashboardSender');
  const say = logger(log);
  const notifier = createNotifier({ Notification, platform, app, aumid, log, timers });
  const capturer = createCapturer({ log });
  const dragger = createDragger({ runtime, nativeImage, app, now, fs, iconPath, log });
  const speaker = createSpeechForwarder({ speech, log });
  const ducker = createAudioDuckLeases({ audioDuck, timers, log });
  const recordIcon = recordingImage(nativeImage);
  const recorder = createMeetingRecording({
    timers,
    setRecording(active) {
      try { options.setMeetingRecording?.(active, recordIcon); } catch {}
      if (platform === 'darwin') { try { dock?.setBadge?.(active ? '●' : ''); } catch {} }
      if (platform === 'win32') {
        try { getMainWindow()?.setOverlayIcon?.(active ? recordIcon : null, active ? 'Meeting recording' : ''); } catch {}
      }
    },
  });
  const handled = [];
  const listened = [];
  const unsubscribe = [];

  const allowed = (event) => {
    try { return isDashboardSender(event) === true; } catch { return false; }
  };
  const handle = (channel, refusal, fn, predicate = allowed) => {
    ipcMain.handle(channel, async (event, payload) => {
      if (!predicate(event)) return typeof refusal === 'function' ? refusal() : refusal;
      return fn(event, payload);
    });
    handled.push(channel);
  };
  const on = (channel, fn) => {
    const listener = (event, payload) => {
      if (!allowed(event)) return;
      try {
        const done = fn(event, payload);
        if (done && typeof done.catch === 'function') done.catch((error) => say(`${channel} failed: ${message(error)}`));
      } catch (error) {
        say(`${channel} failed: ${message(error)}`);
      }
    };
    ipcMain.on(channel, listener);
    listened.push([channel, listener]);
  };
  const subscribe = (emitter, name, fn) => {
    if (!emitter) return;
    if (typeof emitter.on === 'function') {
      emitter.on(name, fn);
      unsubscribe.push(() => {
        if (typeof emitter.off === 'function') emitter.off(name, fn);
        else if (typeof emitter.removeListener === 'function') emitter.removeListener(name, fn);
      });
    }
  };

  const mainWindow = () => {
    try {
      const window = typeof getMainWindow === 'function' ? getMainWindow() : null;
      return window && !(typeof window.isDestroyed === 'function' && window.isDestroyed()) ? window : null;
    } catch {
      return null;
    }
  };
  const pinned = () => {
    try { return runtime && typeof runtime.pinned === 'function' ? runtime.pinned() : null; } catch { return null; }
  };
  // Pushes to the main window's page only while it shows the pinned dashboard.
  const push = (channel, payload) => {
    const window = mainWindow();
    const contents = window && window.webContents;
    if (!contents || !isDashboardUrl(currentUrl(contents), pinned())) return false;
    return safeSend(contents, channel, payload);
  };
  const reveal = () => {
    const window = mainWindow();
    if (!window) return;
    try {
      if (typeof window.isMinimized === 'function' && window.isMinimized()) window.restore();
      window.show();
      window.focus();
    } catch {}
  };

  let bounceId = null;
  function clearAttention() {
    const win = mainWindow();
    if (win && typeof win.flashFrame === 'function') win.flashFrame(false);
    if (bounceId !== null && dock && typeof dock.cancelBounce === 'function') {
      dock.cancelBounce(bounceId);
      bounceId = null;
    }
  }

  const attachAttention = (win) => subscribe(win, 'focus', clearAttention);

  // Page generations per webContents: a navigation retires a drag slot held
  // by the previous document (drag.rs epoch takeover).
  const epochs = new WeakMap();
  const epochOf = (contents) => {
    if (!contents || typeof contents !== 'object') return 0;
    if (!epochs.has(contents)) {
      epochs.set(contents, 0);
      if (typeof contents.on === 'function') {
        contents.on('did-start-navigation', (first, url, inPlace, mainFrame) => {
          const details = first && typeof first === 'object' && 'isMainFrame' in first ? first : null;
          const isMain = details ? details.isMainFrame : mainFrame;
          const same = details ? details.isSameDocument : inPlace;
          if (isMain && !same) epochs.set(contents, (epochs.get(contents) || 0) + 1);
        });
      }
    }
    return epochs.get(contents);
  };

  // Controls retain the main-only gate. Only the private preload handshake
  // and replies from the exact collecting frame may come from a secondary.
  const camera = createWindowCamera({
    mainWindow, pinned, platform, timers, screen: options.screen, getCards: options.getCards,
    getWindows: options.getWindows, isTracked: isCaptureSender, clipboard, nativeImage, ClipboardItem,
    log, locale,
  });
  handle(DASHBOARD.CAMERA_LIST, () => [], camera.list);
  handle(DASHBOARD.CAMERA_ARM, false, camera.arm);
  handle(DASHBOARD.CAMERA_CAPTURE, false, camera.capture);
  handle(DASHBOARD.CAMERA_COPY, () => ({ ok: false, code: 'unavailable' }), camera.copy);
  on(DASHBOARD.CAMERA_CANCEL, camera.cancel);
  subscribe(ipcMain, DASHBOARD.CAMERA_READY, camera.ready);
  subscribe(ipcMain, DASHBOARD.CAMERA_PREPARED, camera.prepared);
  subscribe(ipcMain, DASHBOARD.CAMERA_RESULT, camera.result);
  subscribe(runtime, 'lost', camera.invalidate);
  subscribe(runtime, 'connected', camera.invalidate);

  // --- invoke channels -----------------------------------------------------
  handle(DASHBOARD.NOTIFY, false, (_event, payload) => {
    const notice = parseNotice(payload);
    if (!notice) return false;
    const win = mainWindow();
    if (notice.urgency !== undefined && !isMainWindowFocusedAndVisible(win)) {
      if (platform === 'win32' && win && typeof win.flashFrame === 'function') win.flashFrame(true);
      if (platform === 'darwin' && dock && typeof dock.bounce === 'function') {
        if (bounceId !== null && typeof dock.cancelBounce === 'function') dock.cancelBounce(bounceId);
        bounceId = dock.bounce(notice.urgency === 'alarm' ? 'critical' : 'informational');
      }
    }
    return notifier.notify(payload, { onClick: (clicked) => {
      clearAttention();
      reveal();
      push(DASHBOARD.NOTIFY_CLICK, { tag: clicked.tag, sessionId: clicked.sessionId || '', topic: clicked.topic || '' });
    } });
  });
  handle(DASHBOARD.CAPTURE, () => ({ ok: false, error: 'screenshot_unavailable' }), (event, payload) => capturer.capture(event.sender, payload), (event) => {
    try { return isCaptureSender(event) === true; } catch { return false; }
  });
  handle(DASHBOARD.DRAG, () => ({ ok: false, error: 'drag_unavailable' }), (event, payload) => dragger.start(event.sender, payload, epochOf(event.sender)));
  handle(DASHBOARD.MEETING_RECORDING, () => ({ ok: false, error: 'unauthorized' }),
    (event, payload) => recorder.handle(event.sender, payload), (event) => {
      try { return isAudioDuckSender(event) === true; } catch { return false; }
    });
  handle(DASHBOARD.AUDIO_DUCK, () => ({ ok: false, error: 'unauthorized' }), (event, payload) => ducker.handle(event.sender, payload), (event) => {
    try { return isAudioDuckSender(event) === true; } catch { return false; }
  });
  handle(DASHBOARD.SPEECH, () => ({ ok: false, error: 'speech_unavailable' }), (_event, payload) => speaker.handle(payload));
  handle(DASHBOARD.RUNTIME_STATE, null, () => {
    try { return runtime && typeof runtime.runtimeUpdateState === 'function' ? runtime.runtimeUpdateState() : null; } catch { return null; }
  });
  handle(DASHBOARD.RUNTIME_APPLY, () => ({ ok: false, error: 'unauthorized' }), async () => {
    if (!runtime || typeof runtime.applyPending !== 'function') return { ok: false, error: 'unavailable' };
    try {
      const result = await runtime.applyPending();
      return isPlainObject(result) ? result : { ok: result !== false };
    } catch (error) {
      return { ok: false, error: message(error) };
    }
  });

  if (traceCapture) {
    handle(DASHBOARD.TRACE_STATE, null, (_event, payload) =>
      !disposed && payload === undefined ? traceCapture.status() : null);
    handle(DASHBOARD.TRACE_TOGGLE, null, async (event, payload) => {
      if (disposed || payload !== undefined || !isMainWindowFocusedAndVisible(mainWindow())) return null;
      const frame = event.senderFrame;
      try {
        // Recheck the pinned top frame after crossing the renderer boundary.
        if (await frame.executeJavaScript('navigator.userActivation.isActive') !== true) return null;
        if (disposed || !allowed(event) || event.senderFrame !== frame || event.sender.mainFrame !== frame ||
            !isMainWindowFocusedAndVisible(mainWindow())) return null;
        return await traceCapture.toggle();
      } catch { return null; }
    });
  }
  handle(DASHBOARD.DUMP_COPY, false, (_event, path) => {
    if (!clipboard || typeof path !== 'string' || !path || path.length > 32768 || path.includes('\0')) return false;
    try { clipboard.writeText(path); return true; } catch { return false; }
  });
  handle(DASHBOARD.LOGIN_COPY, false, async (event) => {
    if (!runtime || typeof runtime.loginLink !== 'function' || !clipboard) return false;
    try {
      const link = await runtime.loginLink(event && event.sender ? currentUrl(event.sender) : null);
      if (typeof link !== 'string' || !link) return false;
      clipboard.writeText(link);
      return true;
    } catch (error) {
      say(`Could not copy the browser login link: ${message(error)}`);
      return false;
    }
  });
  handle(DASHBOARD.DAEMON_INFO, null, () => {
    const pin = pinned();
    if (!pin) return null;
    return { version: String(pin.version || ''), source: String(pin.source || '') };
  });
  handle(DASHBOARD.DAEMON_REPLACE, () => ({ ok: false, error: 'unauthorized' }), async (_event, payload) => {
    if (payload !== undefined && payload !== null && !(isPlainObject(payload) && Object.keys(payload).length === 0)) {
      return { ok: false, error: 'bad_request' };
    }
    try {
      if (typeof replaceDaemon === 'function') {
        const result = await replaceDaemon();
        return isPlainObject(result) ? result : { ok: result !== false };
      }
      if (!runtime || typeof runtime.connect !== 'function') return { ok: false, error: 'unavailable' };
      // main.cjs reloads the window on the 'connected' event.
      await runtime.connect('replace');
      return { ok: true };
    } catch (error) {
      return { ok: false, error: message(error) };
    }
  });

  // --- send channels -------------------------------------------------------
  on(DASHBOARD.NOTIFY_CLEAR_ATTENTION, clearAttention);
  on(DASHBOARD.BROWSER, (_event, payload) => {
    const request = parseBrowserRequest(payload);
    if (!request || !cards || typeof cards.handle !== 'function') return;
    cards.handle(request.op, request.fields);
  });
  on(DASHBOARD.THEME, (_event, payload) => {
    const theme = parseTheme(payload);
    if (theme && typeof onTheme === 'function') onTheme(theme);
  });
  on(DASHBOARD.UPDATE, (_event, payload) => {
    const command = parseUpdateCommand(payload);
    if (command && updater && typeof updater.command === 'function') return updater.command(command);
    return undefined;
  });
  // Held update notices (ShellUpdater.notices) go only to the main dashboard
  // document that subscribed to update statuses. One stays held until that
  // same document confirms that its subscriber ran.
  let noticeReader = null; // { contents, sent, forget }
  const forgetNoticeReader = () => {
    noticeReader?.contents.removeListener('did-navigate', noticeReader.forget);
    noticeReader = null;
  };
  unsubscribe.push(forgetNoticeReader);
  const sendNotices = () => {
    if (!noticeReader || typeof updater?.notices !== 'function' || mainWindow()?.webContents !== noticeReader.contents) return;
    for (const notice of updater.notices()) {
      if (!noticeReader.sent.has(notice.id) && push(DASHBOARD.UPDATE_NOTICE, notice)) noticeReader.sent.add(notice.id);
    }
  };
  on(DASHBOARD.UPDATE_NOTICE_READY, (event, payload) => {
    if (payload !== undefined) return;
    forgetNoticeReader();
    noticeReader = { contents: event.sender, sent: new Set(), forget: forgetNoticeReader };
    event.sender.on('did-navigate', forgetNoticeReader);
    sendNotices();
  });
  on(DASHBOARD.UPDATE_NOTICE_ACK, (event, id) => {
    if (typeof id === 'string' && noticeReader?.contents === event.sender && noticeReader.sent.has(id)) updater.acknowledgeNotice(id);
  });
  on(DASHBOARD.RUNTIME_DISMISS, () => {
    if (runtime && typeof runtime.dismissPending === 'function') runtime.dismissPending();
  });

  // --- main -> page pushes -------------------------------------------------
  subscribe(updater, 'status', (status) => push(DASHBOARD.UPDATE_STATUS, status));
  subscribe(updater, 'notice', sendNotices);
  subscribe(runtime, 'runtime-update', (state) => push(DASHBOARD.RUNTIME_CHANGED, state));
  if (speech && typeof speech.onEvent === 'function') {
    const off = speech.onEvent((event) => push(DASHBOARD.SPEECH_EVENT, event));
    if (typeof off === 'function') unsubscribe.push(off);
  }

  function attachAudioDuck(win) {
    const sender = win.webContents;
    const hooks = [];
    function listen(emitter, name, fn) {
      emitter.on(name, fn);
      hooks.push(() => emitter.removeListener(name, fn));
    }
    function detach() {
      for (const off of hooks.splice(0)) off();
      const index = unsubscribe.indexOf(detach);
      if (index >= 0) unsubscribe.splice(index, 1);
    }
    unsubscribe.push(detach);
    const restore = () => ducker.restore(sender, 'window');
    listen(win, 'closed', () => { ducker.forget(sender); detach(); });
    listen(win, 'blur', restore);
    listen(win, 'minimize', restore);
    listen(sender, 'will-navigate', (event) => {
      if (event?.isMainFrame !== false) restore();
    });
    listen(sender, 'did-start-navigation', (details, _url, inPlace, mainFrame) => {
      const main = typeof details?.isMainFrame === 'boolean' ? details.isMainFrame : mainFrame;
      const same = typeof details?.isSameDocument === 'boolean' ? details.isSameDocument : inPlace;
      if (main && !same) restore();
    });
    listen(sender, 'render-process-gone', restore);
  }

  let disposed = false;
  function dispose() {
    if (disposed) return;
    disposed = true;
    camera.invalidate();
    camera.dispose();
    ducker.dispose();
    recorder.dispose();
    for (const channel of handled) {
      try { ipcMain.removeHandler(channel); } catch {}
    }
    for (const [channel, listener] of listened) {
      try { ipcMain.removeListener(channel, listener); } catch {}
    }
    for (const off of unsubscribe.splice(0)) {
      try { off(); } catch {}
    }
  }

  return { dispose, camera, clearAttention, attachAttention, attachAudioDuck, speechTeardown: (reason) => speaker.teardown(reason), audioDuckRestore: (reason) => ['suspend', 'shutdown'].includes(reason) ? ducker.restoreAll(reason) : ducker.restore(mainWindow()?.webContents, reason), notifier, capturer, dragger };
}

module.exports = {
  installNativeBridges, parseTheme, parseUpdateCommand, parseBrowserRequest,
  UPDATE_COMMANDS, BROWSER_MAX, THEME_MAX, UPDATE_MAX,
};
