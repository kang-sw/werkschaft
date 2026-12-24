'use strict';
// Plain CmdOrCtrl+R routing for native WebContentsView browser cards and nested
// dashboard subframes (sandboxed previews, DOM web cards, mockups, srcdoc
// panels). Depth-0 shell and depth-1 same-origin ?frame=1 dashboard children
// are left untouched so DOM keydown reaches xterm, composer, cards, and board.
const { DASHBOARD } = require('./ipc-channels.cjs');
const navigation = require('./navigation.cjs');

const { Destination } = navigation;
const DASHBOARD_CHILD_PATH = /^(?:\/|\/s\/[a-z0-9]{1,64}|\/w\/.+|\/insights|\/settings)$/;
const attachedNative = new WeakSet();
const attachedDashboard = new WeakSet();

function isCardReloadShortcut(input, platform = process.platform) {
  if (!input || input.type !== 'keyDown' || input.isAutoRepeat) return false;
  if (String(input.key || '').toLowerCase() !== 'r') return false;
  if (platform === 'darwin') {
    return input.meta === true && !input.control && !input.shift && !input.alt;
  }
  return input.control === true && !input.meta && !input.shift && !input.alt;
}

// CmdOrCtrl+R ('reload') or CmdOrCtrl+Shift+R ('force-reload'), else null.
function isReloadShortcut(input, platform = process.platform) {
  if (!input || input.type !== 'keyDown' || input.isAutoRepeat) return null;
  if (String(input.key || '').toLowerCase() !== 'r') return null;
  if (input.alt) return null;
  const mod = platform === 'darwin'
    ? input.meta === true && !input.control
    : input.control === true && !input.meta;
  if (!mod) return null;
  return input.shift ? 'force-reload' : 'reload';
}

function isDestroyed(thing) {
  if (!thing || typeof thing !== 'object') return true;
  if (typeof thing.isDestroyed === 'function') {
    try { return thing.isDestroyed() === true; } catch { return true; }
  }
  return false;
}

function isDestroyedFrame(frame) {
  if (!frame || typeof frame !== 'object') return true;
  try {
    if (frame.detached === true) return true;
    if (typeof frame.isDestroyed === 'function' && frame.isDestroyed() === true) return true;
    return false;
  } catch {
    return true;
  }
}

function frameDepth(frame, mainFrame) {
  if (!frame || !mainFrame || frame === mainFrame) return -1;
  if (isDestroyedFrame(frame) || isDestroyedFrame(mainFrame)) return -1;
  try {
    const seen = new Set([frame]);
    let cur = frame.parent;
    let depth = 1;
    while (cur) {
      if (isDestroyedFrame(cur)) return -1;
      if (cur === mainFrame) return depth;
      if (seen.has(cur)) return -1;
      seen.add(cur);
      cur = cur.parent;
      depth += 1;
    }
    return -1;
  } catch {
    return -1;
  }
}

function isPinnedMainFrame(contents, pin) {
  const pinnedOrigin = navigation.originOf(pin);
  if (!pinnedOrigin || isDestroyed(contents)) return false;
  let mainFrame;
  try { mainFrame = contents.mainFrame; } catch { return false; }
  if (isDestroyedFrame(mainFrame)) return false;
  try {
    if (typeof mainFrame.origin === 'string' && mainFrame.origin !== pinnedOrigin) return false;
    if (typeof mainFrame.url !== 'string' || navigation.destination(mainFrame.url, pin) !== Destination.Dashboard) {
      return false;
    }
    if (typeof contents.getURL === 'function') {
      if (navigation.destination(contents.getURL(), pin) !== Destination.Dashboard) return false;
    }
    return true;
  } catch {
    return false;
  }
}

function isDashboardFrameChild(frame, pin) {
  const pinnedOrigin = navigation.originOf(pin);
  if (!pinnedOrigin || isDestroyedFrame(frame)) return false;
  try {
    if (typeof frame.origin === 'string' && frame.origin !== pinnedOrigin) return false;
    if (typeof frame.url !== 'string' || !frame.url) return false;
    if (navigation.destination(frame.url, pin) !== Destination.Dashboard) return false;
    const parsed = new URL(frame.url);
    return parsed.searchParams.get('frame') === '1' && DASHBOARD_CHILD_PATH.test(parsed.pathname);
  } catch {
    return false;
  }
}

function shouldInterceptSubframeReload(contents, pin) {
  if (!isPinnedMainFrame(contents, pin)) return false;
  let mainFrame;
  let focusedFrame;
  try {
    mainFrame = contents.mainFrame;
    focusedFrame = contents.focusedFrame;
  } catch {
    return false;
  }
  const depth = frameDepth(focusedFrame, mainFrame);
  if (depth < 1) return false;
  if (depth >= 2) return true;
  return !isDashboardFrameChild(focusedFrame, pin);
}

function attachNativeCardReload(contents, { platform = process.platform, allowed = () => true } = {}) {
  if (!contents || typeof contents.on !== 'function' || attachedNative.has(contents)) return false;
  contents.on('before-input-event', (event, input) => {
    if (!isCardReloadShortcut(input, platform)) return;
    if (isDestroyed(contents) || !allowed()) return;
    if (event && typeof event.preventDefault === 'function') event.preventDefault();
    if (typeof contents.reload === 'function') contents.reload();
  });
  attachedNative.add(contents);
  return true;
}

// While the dashboard is unhealthy (unresponsive, crashed, failed, or off the
// Dashboard destination), CmdOrCtrl+R / CmdOrCtrl+Shift+R go to the main-process
// recovery path instead; preventDefault also suppresses the native
// CmdOrCtrl+Shift+R menu accelerator so the reload is delivered once.
function attachDashboardCardReload(contents, { platform = process.platform, getPin = () => null,
  isUnhealthy = () => false, onUnhealthyReload } = {}) {
  if (!contents || typeof contents.on !== 'function' || attachedDashboard.has(contents)) return false;
  contents.on('before-input-event', (event, input) => {
    const kind = isReloadShortcut(input, platform);
    if (kind && typeof onUnhealthyReload === 'function' && unhealthy(isUnhealthy)) {
      if (event && typeof event.preventDefault === 'function') event.preventDefault();
      try { onUnhealthyReload(kind); } catch {}
      return;
    }
    if (!isCardReloadShortcut(input, platform)) return;
    const pin = typeof getPin === 'function' ? getPin() : getPin;
    if (!shouldInterceptSubframeReload(contents, pin)) return;
    if (typeof contents.send !== 'function') return;
    if (event && typeof event.preventDefault === 'function') event.preventDefault();
    try { contents.send(DASHBOARD.CARD_RELOAD); } catch {}
  });
  attachedDashboard.add(contents);
  return true;
}

function unhealthy(isUnhealthy) {
  try { return typeof isUnhealthy === 'function' && !!isUnhealthy(); } catch { return false; }
}

module.exports = {
  isCardReloadShortcut,
  isReloadShortcut,
  isDashboardFrameChild,
  shouldInterceptSubframeReload,
  attachNativeCardReload,
  attachDashboardCardReload,
};
