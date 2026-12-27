// Shared fakes for the Updates popover browser drivers
// (desktop-update.browser.cjs, updates-popover.browser.cjs). Nothing here
// reaches the network or a real updater: the Electron preload bridge is a
// page-side stub, and every /api/updates* and /api/harness/* request is
// answered by a Playwright route before it can reach the fixture daemon.

// An older shell's dashboard-preload.js: check/download/skip/restart and
// onStatus only (no canary, no stable return, no channel).
function olderBridge() {
  window.__calls = [];
  window.__emit = s => window.__listener && window.__listener(s);
  window.werkschaftDesktop = { update: {
    check() { window.__calls.push('check'); },
    download() { window.__calls.push('download'); },
    skip(v) { window.__calls.push('skip:' + v); },
    restart() { window.__calls.push('restart'); },
    onStatus(cb) { window.__listener = cb; window.__calls.push('subscribe'); },
  } };
}

// The current shell's preload: the payload-free canary and stable-return
// actions plus the running channel. Like preload.cjs, a command issued
// without transient user activation is dropped (recorded as dropped:<cmd>),
// and onStatus keeps one overwritten listener. running is what main's
// update-channel handler answers, or 'reject' for a failing query.
function currentBridge(running) {
  window.__calls = [];
  window.__emit = s => window.__listener && window.__listener(s);
  const gated = (name, fn) => (...args) => {
    if (navigator.userActivation && navigator.userActivation.isActive === false) { window.__calls.push('dropped:' + name); return; }
    window.__calls.push(name + (args.length && fn ? fn(args) : ''));
  };
  window.werkschaftDesktop = { update: {
    check: gated('check'),
    download: gated('download'),
    skip: gated('skip', args => ':' + args[0]),
    restart: gated('restart'),
    checkCanary: gated('checkCanary', () => ':args'),
    backToStable: gated('backToStable', () => ':args'),
    channel() { window.__calls.push('channel'); return running === 'reject' ? Promise.reject(new Error('x')) : Promise.resolve(running); },
    onStatus(cb) { window.__listener = cb; window.__calls.push('subscribe'); },
  } };
}

// Records every WsToast.show call (text and the sticky/kind options) while
// still showing the real toast, so stickiness is checked from the options
// toast.js honours instead of a fixed wait.
function toastSpy() {
  let real;
  window.__toasts = [];
  Object.defineProperty(window, 'WsToast', {
    configurable: true,
    get() { return real; },
    set(v) {
      real = v && { show(text, opts) {
        window.__toasts.push({ text: String(text), sticky: !!(opts && opts.sticky), kind: (opts && opts.kind) || '' });
        return v.show(text, opts);
      } };
    },
  });
}

const HOUR = 3600e3;

// The rev3 mockup's sample data (mock-api.js BASE) in the daemon's
// GET /api/updates shape: Claude and Codex updatable, AGY current.
function samplePayload(now, platform = 'windows') {
  const npm = 'C:\\Users\\dev\\AppData\\Roaming\\npm\\';
  return {
    checked_at: now - 2 * HOUR,
    check_error: '',
    remote_check_enabled: true,
    ttl_seconds: 86400,
    platform,
    harnesses: [
      { name: 'claude', label: 'Claude', available: true, current: '2.1.4', current_raw: '2.1.4 (Claude Code)', latest: '2.1.7',
        update_available: true, remote_check: 'ok', channel: 'npm', can_auto_update: platform === 'windows',
        cmd: 'npm i -g @anthropic-ai/claude-code@latest', binary_path: npm + 'claude.cmd',
        sessions: [{ id: 'reply-1', title: 'devenv · 통합 업데이트', kind: 'lead' }, { id: 'reply-2', title: 'wsdashboard 리팩터', kind: 'lead' }] },
      { name: 'codex', label: 'Codex', available: true, current: '0.19.0', current_raw: 'codex-cli 0.19.0', latest: '0.20.1',
        update_available: true, remote_check: 'ok', channel: 'npm', can_auto_update: platform === 'windows',
        cmd: 'npm i -g @openai/codex@latest', binary_path: npm + 'codex.cmd',
        sessions: [{ id: 'reply-3', title: 'ws-mcp 번들 검증', kind: 'lead' }] },
      { name: 'agy', label: 'AGY', available: true, current: '1.8.2', current_raw: 'agy 1.8.2', latest: '1.8.2',
        update_available: false, remote_check: 'ok', channel: 'unknown', can_auto_update: false,
        cmd: '', binary_path: '/Applications/Antigravity.app/Contents/Resources/bin/agy', sessions: [] },
    ],
  };
}

// A payload with nothing to update (the Desktop driver's harness card stays
// quiet so its counts are the desktop phase alone).
function quietPayload(now) {
  const p = samplePayload(now, 'darwin');
  for (const h of p.harnesses) { h.current = h.latest; h.update_available = false; }
  return p;
}

const ok = data => ({ status: 200, json: { ok: true, data } });
const fail = (status, code, details) => ({ status, json: { ok: false, error: { code, message: code, ...(details ? { details } : {}) } } });

function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

const isUpdatesPath = p => p === '/api/updates' || p.startsWith('/api/updates/') || p.startsWith('/api/harness/');

// Routes every update request of context to respond(entry), entry being
// { method, path, body }. log keeps every request in order. respond may
// return a promise (a held answer); the default answers GET and check with
// payload(), never a stop or an update.
async function fakeUpdatesApi(context, payload) {
  const api = {
    log: [],
    payload,
    respond(entry) {
      if (entry.method === 'GET' && entry.path === '/api/updates') return ok(api.payload());
      if (entry.method === 'POST' && entry.path === '/api/updates/check') return ok(api.payload());
      return fail(500, 'unexpected_in_test');
    },
    posts(path) { return api.log.filter(e => e.method === 'POST' && (!path || e.path === path)); },
    gets() { return api.log.filter(e => e.method === 'GET'); },
    mutations() { return api.log.filter(e => e.method === 'POST' && e.path.startsWith('/api/harness/') && !(e.body && e.body.dry_run === true)); },
  };
  await context.route(url => isUpdatesPath(new URL(url).pathname), async (route, request) => {
    const raw = request.postData();
    let body;
    try { body = raw ? JSON.parse(raw) : undefined; } catch { body = raw; }
    const entry = { method: request.method(), path: new URL(request.url()).pathname, body };
    api.log.push(entry);
    const r = await api.respond(entry);
    await route.fulfill({ status: r.status, contentType: 'application/json', headers: { 'cache-control': 'no-store' }, body: JSON.stringify(r.json) });
  });
  return api;
}

// Background shell endpoints the offline page fixture does not serve; their
// resource-status lines are fixture noise, not updates-popover errors.
const FIXTURE_BACKGROUND_PATHS = ['/api/config/snapshot', '/api/locks', '/api/alerts/history', '/support/choices', '/tracker/stores'];

// Collects page errors and console errors. A fake route that answers with
// an error status makes Chromium log "Failed to load resource" for that URL;
// those are expected only for the fake update routes and the fixture
// background paths above, and are kept apart.
function watchErrors(page, errors) {
  page.on('pageerror', e => errors.push('pageerror: ' + e.message));
  page.on('console', m => {
    if (m.type() !== 'error') return;
    const url = (m.location() && m.location().url) || '';
    let path = '';
    try { path = new URL(url).pathname; } catch { path = ''; }
    if ((isUpdatesPath(path) || FIXTURE_BACKGROUND_PATHS.includes(path)) && /Failed to load resource/.test(m.text())) return;
    errors.push('console: ' + m.text() + (url ? ' @ ' + url : ''));
  });
}

module.exports = { olderBridge, currentBridge, toastSpy, samplePayload, quietPayload, ok, fail, deferred, fakeUpdatesApi, watchErrors, HOUR };
