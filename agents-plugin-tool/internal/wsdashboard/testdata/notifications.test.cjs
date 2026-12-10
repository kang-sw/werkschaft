// Harness-free: node internal/wsdashboard/testdata/notifications.test.cjs
// Approval delivery and routine update suppression in a VM, with
// fake rows, browser notifications, toasts, and Werkschaft bridge.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const tick = () => new Promise(setImmediate);

const railWindow = {};
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../assets/rail.js'), 'utf8'), { window: railWindow });
const WsRail = railWindow.WsRail;

// row is a fake rail row: rid, then busy (busy by its own work: data-busy
// and data-active), job (busy only through a worktree exec job: data-busy
// alone), asks, child (its parent's group marks it data-g), ended,
// stopped, ms (last-tool time), msg (last message), who (the message's
// author label), ap (an approval's tool).
function row(rid, o = {}) {
  const attrs = { 'data-rid': rid };
  if (o.asks !== undefined) attrs['data-asks'] = o.asks;
  if (o.busy || o.job) attrs['data-busy'] = '1';
  if (o.busy) attrs['data-active'] = '1';
  if (o.child) attrs['data-g'] = '/repo';
  if (o.parent) attrs['data-kids'] = '1';
  if (o.ap) { attrs['data-ap'] = '1'; attrs['data-ap-tool'] = o.ap; attrs['data-ap-args'] = o.args || ''; }
  const classes = new Set(['rs']);
  if (o.ended) classes.add('ended');
  if (o.stopped) classes.add('stopped');
  const group = { querySelector: () => ({ textContent: o.project || 'proj' }) };
  return {
    attrs,
    getAttribute: k => (k in attrs ? attrs[k] : null),
    setAttribute: (k, v) => { attrs[k] = v; },
    removeAttribute: k => { delete attrs[k]; },
    classList: { contains: k => classes.has(k), add: k => classes.add(k), remove: k => classes.delete(k) },
    closest: () => group,
    querySelector(sel) {
      if (sel === '.drbody' && o.compact) return { getAttribute: () => o.msg || '' };
      if (sel === 'time.when.t') return o.ms ? { getAttribute: () => String(o.ms) } : null;
      if (sel === '.drmsg .s2') {
        if (o.compact) return null;
        if (!o.msg) return null;
        const by = o.who ? { textContent: o.who } : null;
        return { textContent: (o.who || '') + o.msg, querySelector: () => by };
      }
      return null;
    }
  };
}
// Arrays from the VM's realm fail deepEqual against this realm's [].
const none = (events, message) => assert.equal(events.length, 0, message);
// busy sets r busy by its own work, busy only through an exec job (job),
// or not busy.
const busy = (r, on, job) => {
  if (on) r.setAttribute('data-busy', '1'); else r.removeAttribute('data-busy');
  if (on && !job) r.setAttribute('data-active', '1'); else r.removeAttribute('data-active');
};

// --- delivery: the lifecycle block in a VM ------------------------------------
const lifecycle = fs.readFileSync(path.join(__dirname, '../assets/dashboard-notifications.js'), 'utf8');
const start = lifecycle.indexOf('  // --- notifications ---');
const end = lifecycle.indexOf('  if (hostedPage) {\n    doc.addEventListener("click"');
assert.ok(start >= 0 && end > start, 'notification block found');
new vm.Script(readAssetSource('wsdashboard', 'dashboard.js')); // the shipped concatenation parses
for (const [file, call] of [
  ['dashboard-board.js', 'apScan(el, "rail")'], ['dashboard-board.js', 'apScan(el, name)'],
  ['dashboard-stream.js', 'apScan(railFrag || frag(ev.html), ev.name)'], ['dashboard-stream.js', 'apScan(railFrag, "rail", true)']
]) assert.ok(fs.readFileSync(path.join(__dirname, '../assets', file), 'utf8').includes(call), file + ' calls ' + call);

function page(opts = {}) {
  const shown = [], toasts = [], native = [], gone = [], listeners = {};
  function Notification(title, o) {
    this.title = title; this.body = o.body; this.tag = o.tag; this.close = () => {};
    shown.push(this);
  }
  Notification.permission = opts.permission || 'default';
  Notification.requestPermission = () => {};
  const window = {
    Notification, focus() {},
    WsToast: { show: (text, o) => toasts.push({ text, o }) }
  };
  if (opts.secondary) window.werkschaftSecondary = true;
  if (opts.bridge) window.werkschaftNotify = { notify: (title, body, tag) => { native.push({ title, body, tag }); return opts.bridge(); } };
  const doc = {
    hidden: !!opts.hidden, focused: opts.focused !== false,
    hasFocus() { return this.focused; },
    addEventListener: (type, fn) => { listeners[type] = fn; }
  };
  const ctx = vm.createContext({
    window, doc, WsRail, Promise, framed: !!opts.framed, rid: opts.rid || 'viewed',
    root: { hasAttribute: () => true },
    wsT: (k, ...a) => k + '(' + a.join(',') + ')',
    wsTn: (k, n) => k + (n === 1 ? '.one' : '.other') + '(' + n + ')',
    toolLabel: t => t, saveDraft() {}, go: href => gone.push(href),
    q: (sel, el) => el.querySelectorAll(sel)
  });
  vm.runInContext(lifecycle.slice(start, end), ctx);
  const region = rows => ({
    querySelectorAll: sel => sel === '[data-ap]' ? rows.filter(r => r.attrs['data-ap']) : sel === '.rs[data-rid]' ? rows : []
  });
  return {
    shown, toasts, native, gone, doc, window,
    scan: (rows, name = 'rail') => ctx.apScan(region(rows), name),
    baseline: rows => ctx.apScan(region(rows), 'rail', true),
    show: () => { doc.hidden = false; listeners.visibilitychange(); }
  };
}
(async () => {
  for (const bridge of [undefined, () => true, () => false]) {
    for (const permission of ['default', 'granted', 'denied']) {
      for (const state of [{}, { hidden: true }, { focused: false }]) {
        const p = page({ bridge, permission, ...state });
        const r = row('s1', { busy: true, asks: '1' });
        p.scan([r]);
        busy(r, false); p.scan([r]); await tick();
        assert.equal(p.native.length + p.shown.length + p.toasts.length, 0, 'idle stays silent');
        r.setAttribute('data-asks', '1 2'); p.scan([r]); await tick();
        assert.equal(p.native.length + p.shown.length + p.toasts.length, 0, 'ask stays silent');
        p.show(); await tick();
        assert.equal(p.native.length + p.shown.length + p.toasts.length, 0, 'visibility flush stays silent');
      }
    }
  }
  let p;
  // Approvals keep their selection and tag, now native first.
  p = page({ bridge: () => Promise.resolve(true), permission: 'granted' });
  const w = row('w', { asks: '' });
  p.scan([w]);
  w.attrs['data-ap'] = '1'; w.attrs['data-ap-tool'] = 'Bash'; w.attrs['data-ap-args'] = 'ls';
  p.scan([w]); await tick();
  assert.deepEqual({ ...p.native[0] }, { title: 'js.notif.title(proj/w)', body: 'Bash · ls', tag: 'ws-approval:w\nBash\nls' });
  assert.equal(p.shown.length, 0, 'approval native true: no browser duplicate');
  w.attrs['data-ap-args'] = 'pwd';
  p.baseline([w]); p.scan([w]); await tick();
  assert.deepEqual(p.native.map(n => n.tag), ['ws-approval:w\nBash\nls', 'ws-approval:w\nBash\npwd'], 'a reconnect rail still notifies a new wait, once');
  p = page({ bridge: () => Promise.resolve(false), permission: 'granted', rid: 'w' });
  const v = row('w', { asks: '' }); p.scan([v]);
  v.attrs['data-ap'] = '1'; v.attrs['data-ap-tool'] = 'Bash'; p.scan([v]); await tick();
  assert.equal(p.native.length + p.shown.length, 0, 'the viewed session\'s own wait stays suppressed');
  p = page({ bridge: () => Promise.resolve(false), permission: 'granted' });
  const x = row('x', { asks: '' }); p.scan([x], 'sessions');
  x.attrs['data-ap'] = '1'; x.attrs['data-ap-tool'] = 'Edit'; p.scan([x], 'sessions'); await tick();
  assert.equal(p.shown[0].tag, 'ws-approval:x\nEdit\n', 'an index sessions wait falls back to the browser');

  p.shown[0].onclick();
  assert.deepEqual(p.gone, ['/s/x'], 'approval click opens its session');
  p = page({ hidden: true });
  const held = row('held'); p.scan([held]);
  held.attrs['data-ap'] = '1'; p.scan([held]); await tick();
  assert.equal(p.toasts.length, 0, 'approval toast held while hidden');
  p.show();
  assert.equal(p.toasts.length, 1, 'approval toast flushed when visible');
  p.toasts[0].o.onClick();
  assert.deepEqual(p.gone, ['/s/held']);
  console.log('notifications: ok');
})().catch(e => { console.error(e); process.exit(1); });
