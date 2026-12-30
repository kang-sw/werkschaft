'use strict';
// Port of desktop/src/navigation.rs: where a URL may load. The Tauri shell
// served its bundled pages from `tauri://localhost` (macOS) or
// `http://tauri.localhost` (Windows); Electron serves them as `file:` URLs
// under the app's `ui/` directory. Every one of those hosts and schemes stays
// reserved: only the exact connect and Python views are Local, anything else
// on them (another path, a query, a fragment, another port) is Block.

const Destination = Object.freeze({ Dashboard: 'Dashboard', Local: 'Local', Browser: 'Browser', Block: 'Block' });
const Popup = Object.freeze({ Secondary: 'Secondary', Browser: 'Browser', Block: 'Block' });

const CONNECT_VIEW = '/index.html';
const PYTHON_VIEW = '/python-missing.html';
const LOCAL_VIEWS = Object.freeze([CONNECT_VIEW, PYTHON_VIEW]);

// The bundled pages' base, without a trailing slash: `file:///…/ui` in
// Electron (set once at startup by main.cjs), the Tauri origin in ports of
// navigation.rs's own tests.
let currentLocalBase = 'file:///werkschaft-ui-unset';

function setLocalBase(base) {
  const parsed = parse(base);
  if (!parsed) throw new Error(`Invalid local page base: ${base}`);
  currentLocalBase = parsed.href.replace(/\/+$/, '');
  return currentLocalBase;
}

function localBase() {
  return currentLocalBase;
}

function parse(value) {
  if (value == null) return null;
  if (value instanceof URL) return value;
  try {
    return new URL(String(value));
  } catch {
    return null;
  }
}

function localView(path, base = currentLocalBase) {
  return `${base}${path}`;
}

// navigation.rs classify(url, dashboard, local_origin).
function classify(url, dashboard, base = currentLocalBase) {
  const target = parse(url);
  if (!target) return Destination.Block;
  if (target.username !== '' || target.password !== '') return Destination.Block;

  // Reserve both app hosts, including their alternate paths and ports, and
  // every file URL.
  if (target.protocol === 'tauri:' || target.protocol === 'file:' || target.hostname === 'tauri.localhost') {
    return LOCAL_VIEWS.some((path) => target.href === localView(path, base))
      ? Destination.Local
      : Destination.Block;
  }

  // Blob URLs can report the underlying HTTP origin, so check scheme first.
  if ((target.protocol !== 'http:' && target.protocol !== 'https:') || !target.hostname) {
    return Destination.Block;
  }
  const root = parse(dashboard);
  if (root && sameOrigin(target, root)) return Destination.Dashboard;
  return Destination.Browser;
}

function sameOrigin(a, b) {
  return (a.protocol === 'http:' || a.protocol === 'https:') && a.origin === b.origin;
}

function destination(url, dashboard, base = currentLocalBase) {
  return classify(url, dashboard, base);
}

function popup(url, dashboard, base = currentLocalBase) {
  switch (destination(url, dashboard, base)) {
    case Destination.Dashboard: return Popup.Secondary;
    case Destination.Browser: return Popup.Browser;
    default: return Popup.Block;
  }
}

// Sub-frames: about:blank / about:srcdoc, or the dashboard's own origin.
function frameAllowed(url, dashboard, base = currentLocalBase) {
  const raw = url instanceof URL ? url.href : String(url ?? '');
  return raw === 'about:blank' || raw === 'about:srcdoc' ||
    destination(url, dashboard, base) === Destination.Dashboard;
}

// Candidate shape only. A matching origin still needs a live daemon admission.
function webcardOrigin(url) {
  const target = parse(url);
  if (!target || target.protocol !== 'http:' || target.username || target.password) return null;
  const host = target.hostname;
  if (!['127.0.0.1', 'localhost', '[::1]'].includes(host) && !/^[0-9a-f]{24}\.localhost$/.test(host)) return null;
  return target.origin;
}

// The origin string bridges compare `location.origin` with, or null.
function originOf(url) {
  const parsed = parse(url);
  if (!parsed || (parsed.protocol !== 'http:' && parsed.protocol !== 'https:')) return null;
  return parsed.origin;
}

module.exports = {
  Destination, Popup, CONNECT_VIEW, PYTHON_VIEW, LOCAL_VIEWS,
  setLocalBase, localBase, localView, classify, destination, popup, frameAllowed, webcardOrigin, originOf, parse,
};
