// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/runtime-update.test.cjs
// The runtime update notice (dashboard-runtime-update.js) over the shared
// toast stack (toast.js): shown while a runtime is pending, a minor-change
// warning, [Restart service] calling apply() only on a click, errors, hidden
// while applying, the close button dismissing the version, rebuilt only when
// what it shows changes, and nothing without the bridge.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ASSETS = path.join(__dirname, '..', 'assets');
const read = name => fs.readFileSync(path.join(ASSETS, name), 'utf8');
const TOAST = read('toast.js');
const CAPS = read('dashboard-desktop-caps.js');
const NOTICE = read('dashboard-runtime-update.js');

// A DOM just wide enough for toast.js; created counts element creations.
function fakeDocument() {
  const doc = { created: 0 };
  function element(tag) {
    doc.created++;
    const listeners = {};
    const el = {
      tagName: tag.toUpperCase(), children: [], parentNode: null, attrs: {}, textContent: '', className: '',
      classList: { add(c) { el.className = (el.className + ' ' + c).trim(); } },
      setAttribute(k, v) { el.attrs[k] = String(v); },
      hasAttribute(k) { return Object.prototype.hasOwnProperty.call(el.attrs, k); },
      addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
      click() { (listeners.click || []).slice().forEach(fn => fn({ type: 'click' })); },
      appendChild(c) { return el.insertBefore(c, null); },
      insertBefore(c, ref) {
        if (c.parentNode) c.parentNode.removeChild(c);
        const i = ref ? el.children.indexOf(ref) : -1;
        if (i < 0) el.children.push(c); else el.children.splice(i, 0, c);
        c.parentNode = el;
        return c;
      },
      removeChild(c) { el.children.splice(el.children.indexOf(c), 1); c.parentNode = null; return c; },
      get firstChild() { return el.children[0] || null; },
    };
    return el;
  }
  doc.createElement = element;
  doc.body = element('body');
  doc.documentElement = element('html');
  doc.created = 0;
  return doc;
}

function all(el, cls, out = []) {
  for (const c of el.children) {
    if ((' ' + c.className + ' ').includes(' ' + cls + ' ')) out.push(c);
    all(c, cls, out);
  }
  return out;
}

function fakeBridge(initial) {
  const b = {
    current: initial === undefined ? { pending: null, applying: false, error: null } : initial,
    listeners: [], applied: 0, dismissed: 0, result: { ok: true }, unsubscribed: 0,
    state() { return Promise.resolve(b.current); },
    onChange(cb) { b.listeners.push(cb); return () => { b.unsubscribed++; }; },
    apply() { b.applied++; return Promise.resolve(b.result); },
    dismiss() { b.dismissed++; },
    emit(s) { b.current = s; b.listeners.forEach(cb => cb(s)); },
  };
  return b;
}

const CAPS_ON = { shell: 'electron', apiVersion: 1, shellVersion: '0.55.0', features: ['runtime-update.v1'] };

// page loads the scripts into a fresh top window; opts.caps (default
// CAPS_ON; null for none) and opts.bridge set what the shell provides.
function page(opts = {}) {
  const doc = fakeDocument();
  const win = { document: doc, setTimeout, clearTimeout, Date, addEventListener() {}, __wsRuntimeUpdateNoAuto: opts.noAuto !== false };
  win.window = win;
  win.top = win;
  if (opts.caps !== null) win.__wsDesktopCaps = opts.caps || CAPS_ON;
  if (opts.bridge) win.werkschaftDesktop = { runtimeUpdate: opts.bridge };
  if (opts.wsT) win.wsT = opts.wsT;
  if (opts.loginGate) doc.documentElement.setAttribute('data-login-gate', '');
  const ctx = vm.createContext(win);
  for (const src of [TOAST, CAPS, NOTICE]) vm.runInContext(src, ctx);
  return { win, doc, toasts: () => all(doc.body, 'wstoast') };
}

const flush = () => new Promise(resolve => setImmediate(resolve));
const pending = (version, current, extra) => ({ pending: { version, current, channel: 'stable', minorChange: false, ...extra }, applying: false, error: null });
const text = t => all(t, 'wst-body')[0].textContent;
const button = (t, cls) => all(t, cls)[0];

test('no notice without the runtime update bridge or capability', async () => {
  const cases = [
    { caps: null },
    { bridge: null },
    { caps: { ...CAPS_ON, features: ['update.v1'] }, bridge: fakeBridge(pending('0.55.1', '0.55.0')) },
    { caps: CAPS_ON, bridge: { state() {} } },
    { loginGate: true, bridge: fakeBridge(pending('0.55.1', '0.55.0')) },
  ];
  for (const c of cases) {
    const p = page(c);
    assert.equal(p.win.WsRuntimeUpdate.mount(p.win), null, JSON.stringify(Object.keys(c)));
    await flush();
    assert.equal(p.toasts().length, 0);
  }
  const framed = page({ bridge: fakeBridge(pending('0.55.1', '0.55.0')) });
  framed.win.top = {};
  assert.equal(framed.win.WsRuntimeUpdate.mount(framed.win), null, 'only the top frame shows it');
});

test('a pending runtime shows one notice with Restart service and a close button', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  assert.ok(p.win.WsRuntimeUpdate.mount(p.win));
  assert.equal(p.toasts().length, 0, 'the state arrives asynchronously');
  await flush();
  const [t] = p.toasts();
  assert.equal(p.toasts().length, 1);
  assert.equal(text(t), 'Werkschaft background service v0.55.1 is ready.');
  assert.match(t.className, /\binfo\b/);
  assert.equal(button(t, 'wst-act').textContent, 'Restart service');
  assert.equal(button(t, 'wst-x').attrs['aria-label'], 'Close');
  assert.equal(bridge.applied, 0, 'showing never applies');
});

test('the shell auto-mount follows the capability fallback when no declaration exists', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ caps: null, bridge, noAuto: false });
  await flush();
  assert.equal(p.toasts().length, 1, 'with only the global, runtime-update.v1 reads on');
});

test('a minor change warns about sessions on the previous minor', async () => {
  const bridge = fakeBridge(pending('0.56.0', '0.55.3'));
  const p = page({ bridge });
  p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  const [t] = p.toasts();
  assert.equal(text(t), 'Werkschaft background service v0.56.0 is ready. Minor version change (v0.55 -> v0.56): sessions still on v0.55 must update or restart their plugin.');
  assert.match(t.className, /\bwarn\b/);
  bridge.emit(pending('0.55.4', '0.55.3', { minorChange: true }));
  assert.match(text(p.toasts()[0]), /Minor version change/, 'the shell\'s minorChange flag also warns');
  bridge.emit(pending('0.55.5', '0.55.3'));
  assert.doesNotMatch(text(p.toasts()[0]), /Minor/);
  assert.equal(p.win.WsRuntimeUpdate.minorChanged({ version: '1.0.0', current: '0.99.9' }), true);
  assert.equal(p.win.WsRuntimeUpdate.minorChanged({ version: 'v0.55.1-rc.1', current: '0.55.0' }), false);
  assert.equal(p.win.WsRuntimeUpdate.minorChanged(null), false);
});

test('only a click applies; a failed apply shows its error with the action again', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  bridge.result = { ok: false, error: 'user-activation' };
  const p = page({ bridge });
  p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  bridge.emit(pending('0.55.1', '0.55.0'));
  assert.equal(bridge.applied, 0);
  button(p.toasts()[0], 'wst-act').click();
  assert.equal(bridge.applied, 1, 'apply runs inside the click');
  assert.equal(p.toasts().length, 0, 'the toast closes on the click');
  await flush();
  const [t] = p.toasts();
  assert.equal(text(t), 'Werkschaft background service v0.55.1 is ready. Background service update failed: user-activation');
  assert.match(t.className, /\bwarn\b/);
  button(t, 'wst-act').click();
  await flush();
  assert.equal(bridge.applied, 2);
  assert.equal(p.toasts().length, 1, 'the same failure shows again');
});

test('the state\'s error shows; applying hides the notice', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  bridge.emit({ ...pending('0.55.1', '0.55.0'), applying: true });
  assert.equal(p.toasts().length, 0, 'hidden while applying');
  bridge.emit({ ...pending('0.55.1', '0.55.0'), error: 'health check failed; rolled back' });
  assert.equal(text(p.toasts()[0]), 'Werkschaft background service v0.55.1 is ready. Background service update failed: health check failed; rolled back');
  bridge.emit({ pending: null, applying: false, error: null });
  assert.equal(p.toasts().length, 0, 'nothing pending, nothing shown');
});

test('the close button dismisses this version only', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  button(p.toasts()[0], 'wst-x').click();
  assert.equal(bridge.dismissed, 1);
  assert.equal(bridge.applied, 0);
  assert.equal(p.toasts().length, 0);
  bridge.emit(pending('0.55.1', '0.55.0'));
  assert.equal(p.toasts().length, 0, 'the dismissed version stays hidden');
  bridge.emit(pending('0.55.2', '0.55.0'));
  assert.equal(p.toasts().length, 1, 'a newer version shows again');
});

test('the notice is rebuilt only when what it shows changes', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  const first = p.toasts()[0], created = p.doc.created;
  bridge.emit(pending('0.55.1', '0.55.0'));
  bridge.emit({ ...pending('0.55.1', '0.55.0'), pending: { ...pending('0.55.1', '0.55.0').pending, channel: 'stable' } });
  assert.equal(p.toasts()[0], first, 'same element kept');
  assert.equal(p.doc.created, created, 'no DOM work for an unchanged notice');
});

test('stack eviction allows the unchanged notice to reappear without dismissing the version', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  const notice = p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  const first = p.toasts()[0];
  for (let i = 0; i < 3; i++) p.win.WsToast.show('other ' + i, { sticky: true });
  assert.equal(first.parentNode, null);
  assert.equal(bridge.dismissed, 0, 'eviction is not user dismissal');
  assert.equal(p.toasts().length, 3, 'eviction never synchronously reshow-loops');
  bridge.emit(pending('0.55.1', '0.55.0'));
  const next = p.toasts().find(t => text(t).includes('Werkschaft background service'));
  assert.ok(next);
  button(next, 'wst-x').click();
  bridge.emit(pending('0.55.1', '0.55.0'));
  assert.equal(p.toasts().some(t => text(t).includes('Werkschaft background service')), false);
  assert.equal(bridge.dismissed, 1);
  notice.destroy();
});

test('a change before the first state() answer wins over it', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  p.win.WsRuntimeUpdate.mount(p.win);
  bridge.emit({ pending: null, applying: false, error: null });
  await flush();
  assert.equal(p.toasts().length, 0, 'the stale state() answer is ignored');
});

test('strings come from the client table when it has them', async () => {
  const table = { 'js.runtimeupdate.ready': 'Laufzeit v{0} bereit.', 'js.runtimeupdate.restart': 'Daemon neu starten', 'js.runtimeupdate.close': 'Schließen' };
  const requested = [];
  const wsT = (key, ...args) => { requested.push(key); return (table[key] || key).replace(/\{(\d+)\}/g, (m, i) => args[i]); };
  const bridge = fakeBridge(pending('0.56.0', '0.55.0'));
  const p = page({ bridge, wsT });
  p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  const [t] = p.toasts();
  assert.match(text(t), /^Laufzeit v0\.56\.0 bereit\. Minor version change/, 'a missing key falls back to English');
  assert.equal(button(t, 'wst-act').textContent, 'Daemon neu starten');
  assert.ok(requested.includes('js.runtimeupdate.close'), 'the close label is looked up via js.runtimeupdate.close');
  assert.equal(requested.includes('js.card.close'), false, 'the old js.card.close key is no longer requested');
  assert.equal(button(t, 'wst-x').attrs['aria-label'], 'Schließen');
});

test('destroy closes the notice and unsubscribes', async () => {
  const bridge = fakeBridge(pending('0.55.1', '0.55.0'));
  const p = page({ bridge });
  const n = p.win.WsRuntimeUpdate.mount(p.win);
  await flush();
  n.destroy();
  assert.equal(p.toasts().length, 0);
  assert.equal(bridge.unsubscribed, 1);
});
