// Quick-launch cards on the empty pinned page (assets/gal-launch.js): gating
// by each kind's ready(), the canonical flow each card runs and the pin of its
// card, the web card's inline form, and busy/error handling.
// Run: node --test testdata/gallery-launch.test.cjs (from internal/wsdashboard)
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAssetSource } = require('./asset-source.cjs');

class El {
  constructor(tag) {
    this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.listeners = {};
    this.className = ''; this.hidden = false; this.disabled = false; this.value = ''; this._tc = '';
    this.innerHTML = ''; this.style = {setProperty: (k,v) => {this.style[k] = String(v);}};
  }
  get textContent() { return this._tc; }
  set textContent(v) { this._tc = String(v == null ? '' : v); this.children.forEach(c => {c.parentNode = null;}); this.children = []; }
  setAttribute(k, v) { assert.notEqual(global.window?.wsLayoutScheduler?.phase(), "read"); this.attrs[k] = String(v); }
  removeAttribute(k) { assert.notEqual(global.window?.wsLayoutScheduler?.phase(), "read"); delete this.attrs[k]; }
  hasAttribute(k) { return k in this.attrs; }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  appendChild(c) { if (c.parentNode) c.remove(); this.children.push(c); c.parentNode = this; return c; }
  insertBefore(c, before) { if (c.parentNode) c.remove(); const i = this.children.indexOf(before); this.children.splice(i < 0 ? this.children.length : i, 0, c); c.parentNode = this; }
  remove() { if (this.parentNode) this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
  contains(node) { return this === node || this.children.some(c => c.contains(node)); }
  focus() { El.focused = this; }
  click() { this.fire('click'); }
  fire(t, e = {}) { (this.listeners[t] || []).forEach(fn => fn(Object.assign({ preventDefault() {}, stopPropagation() {} }, e))); if (!global.window.manualFrames) global.window.wsLayoutScheduler.flush(); }
  find(pred, out = []) { if (pred(this)) out.push(this); this.children.forEach(c => c.find(pred, out)); return out; }
}

function load() {
  global.document = { createElement(t) {
    const el = new El(t);
    el.getBoundingClientRect = () => ({left:0, top:0, width:80, height:32});
    return el;
  }, querySelector: sel => (global.document.mounted || []).includes(sel) ? new El('button') : null };
  const frames = new Map(); let frameID = 0;
  global.window = {document: global.document, wsLayoutPhaseAssert:"throw", setTimeout: fn => setImmediate(fn),
    addEventListener() {},
    requestAnimationFrame: fn => { frames.set(++frameID, fn); return frameID; },
    cancelAnimationFrame: id => frames.delete(id),
    runFrames() { const batch = [...frames.values()]; frames.clear(); batch.forEach(fn => fn()); },
    async settle() {
      // Loader microtasks -> afterPaint frame -> mount task -> notification write.
      await new Promise(setImmediate); this.runFrames();
      await new Promise(setImmediate); this.runFrames();
      await new Promise(setImmediate); this.runFrames();
    }};
  require('node:vm').runInNewContext(fs.readFileSync(path.resolve(__dirname, '../assets/dashboard-frontend-capture.js'), 'utf8'), {window:global.window, document: {addEventListener() {}}});
  require('node:vm').runInNewContext(fs.readFileSync(path.resolve(__dirname, '../../wswhiteboard/assets/layout-phase.js'), 'utf8'), {window:global.window, setTimeout, clearTimeout});
  require('node:vm').runInNewContext(fs.readFileSync(path.resolve(__dirname, '../../wswhiteboard/assets/activity-lease.js'), 'utf8'), {window:global.window});
  delete require.cache[require.resolve("../assets/dashboard-weather-feed.js")];
  delete require.cache[require.resolve("../assets/gal-launch-weather.js")];
  global.window.WsGalLaunchWeather = require("../assets/gal-launch-weather.js");
  delete require.cache[require.resolve('../assets/gal-launch.js')];
  return require('../assets/gal-launch.js');
}

const T = k => '<' + k + '>';
function setup(ready, extra = {}) {
  const L = load();
  const host = new El('div'), pinned = [], toasts = [];
  const log = [];
  const tools = L.TOOLS.map(t => Object.assign({}, t, { ready: () => ready[t.id] !== false }));
  const ui = L.attach(Object.assign({ host, t: T, icon: n => '<svg ' + n + '>', tools,
    pin: c => pinned.push(c), toast: s => toasts.push(s) }, extra));
  return { L, host, ui, pinned, toasts, log, card: id => ui.cards.find(c => c.attrs['data-tool'] === id) };
}

test('cards show only for ready kinds without a resting hint', () => {
  const s = setup({ term: true, files: false, web: false });
  assert.deepEqual(s.ui.cards.map(c => [c.attrs['data-launch'], c.hidden]), [['term', false], ['files', true], ['web', true]]);
  assert.equal(s.host.hasAttribute('data-launch'), true);
  const drop = s.host.find(e => e.className === 'gl-drop')[0], hint = s.host.find(e => e.className === 'gl-hint')[0];
  assert.equal(drop.children[0].textContent, T('js.pins.drop'));
  assert.equal(hint, undefined);
});

test('no ready kind: no dead buttons, launch marker off, drop text kept', () => {
  const s = setup({ term: false, files: false, web: false });
  assert.ok(s.ui.cards.every(c => c.hidden), 'every card hidden');
  assert.equal(s.host.find(e => e.className === 'gl-cards')[0].hidden, true);
  assert.equal(s.host.hasAttribute('data-launch'), false);
  assert.equal(s.host.find(e => e.className === 'gl-drop')[0].children[0].textContent, T('js.pins.drop'));
});

test('refresh follows a kind mounting later, and hides it again', () => {
  const ready = { term: false, files: false, web: false };
  const s = setup(ready);
  ready.files = true; s.ui.refresh();
  assert.equal(s.card('files').hidden, false);
  assert.equal(s.host.hasAttribute('data-launch'), true);
  ready.files = false; s.ui.refresh();
  assert.equal(s.card('files').hidden, true);
  assert.equal(s.host.hasAttribute('data-launch'), false);
});

// fakeCards mirrors WsCards' open sequence (cards-mount.js): every open
// numbers its card, and tick says which synchronous run opened it.
function fakeCards() {
  const st = { n: 0, list: [], tick: 0 };
  return {
    st,
    open(kind) { const c = { kind, openN: ++st.n, tick: st.tick }; st.list.push(c); return c; },
    mark: () => st.n,
    fresh(kind, since, sync) {
      let best = null;
      st.list.forEach(c => {
        if (c.kind !== kind || c.openN <= since || (sync && c.tick !== st.tick)) return;
        if (!best || c.openN > best.openN) best = c;
      });
      return best;
    }
  };
}

test('terminal card runs WsTerm.create and pins the card it opened', () => {
  const s = setup({});
  const C = global.window.WsCards = fakeCards(), calls = [];
  C.open('terminal');
  let made;
  global.window.WsTerm = { create: (body, done) => { calls.push(body); s.reply = () => { C.st.tick++; made = C.open('terminal'); done(null); }; } };
  s.card('term').fire('click');
  assert.deepEqual(calls, [{}]);
  assert.equal(s.card('term').disabled, true, 'busy while the shell starts');
  s.card('term').fire('click');
  assert.equal(calls.length, 1, 'a second click while busy does nothing');
  s.reply();
  assert.deepEqual(s.pinned, [made]);
  assert.equal(s.card('term').disabled, false);
  assert.equal(s.card('term').hasAttribute('data-busy'), false);
});

test('a terminal a reconcile opens during the create is not the one pinned', () => {
  const s = setup({});
  const C = global.window.WsCards = fakeCards();
  let made, restored;
  global.window.WsTerm = { create: (body, done) => { s.reply = () => { C.st.tick++; made = C.open('terminal'); done(null); }; } };
  s.card('term').fire('click');
  C.st.tick++; restored = C.open('terminal');
  C.st.tick++; C.open('terminal');
  s.reply();
  assert.equal(s.pinned.length, 1);
  assert.equal(s.pinned[0], made);
  assert.notEqual(s.pinned[0], restored);
});

test('a create that reused a card another path opened pins the newest opened since the click', () => {
  const s = setup({});
  const C = global.window.WsCards = fakeCards();
  C.open('terminal');
  let reused;
  global.window.WsTerm = { create: (body, done) => { s.reply = () => { C.st.tick++; done(null); }; } };
  s.card('term').fire('click');
  C.st.tick++; reused = C.open('terminal');
  s.reply();
  assert.deepEqual(s.pinned, [reused]);
});

test('a create that opened no card toasts and pins nothing', () => {
  const s = setup({});
  global.window.WsCards = fakeCards();
  global.window.WsCards.open('terminal');
  global.window.WsTerm = { create: (body, done) => done(null) };
  s.card('term').fire('click');
  assert.deepEqual(s.toasts, [T('js.pins.launch.failed')]);
  assert.deepEqual(s.pinned, []);
  assert.equal(s.card('term').disabled, false);
});

test('a flow that throws toasts and leaves the card usable', () => {
  const s = setup({});
  global.window.WsTerm = { create: () => { throw new Error('boom'); } };
  s.card('term').fire('click');
  assert.deepEqual(s.toasts, [T('js.pins.launch.failed')]);
  assert.equal(s.card('term').disabled, false);
  assert.equal(s.card('term').hasAttribute('data-busy'), false);
  global.window.WsFiles = { open: () => { throw new Error('boom'); }, defaultLocation: () => ({}) };
  s.card('files').fire('click');
  assert.equal(s.toasts.length, 2);
  assert.equal(s.card('files').disabled, false);
  assert.deepEqual(s.pinned, []);
});

test('terminal refusal toasts the text and pins nothing', () => {
  const s = setup({});
  global.window.WsTerm = { create: (b, done) => done('folder missing') };
  s.card('term').fire('click');
  assert.deepEqual(s.toasts, ['folder missing']);
  assert.deepEqual(s.pinned, []);
  assert.equal(s.card('term').disabled, false);
});

test('files card opens an explorer at the default location and pins it', () => {
  const s = setup({});
  const card = { id: 'e1' }, opened = [];
  global.window.WsFiles = { open: loc => { opened.push(loc); return card; }, defaultLocation: () => ({ root: '/wt', dir: '' }) };
  s.card('files').fire('click');
  assert.deepEqual(opened, [{ root: '/wt', dir: '' }]);
  assert.deepEqual(s.pinned, [card]);
});

test('a files open that returns no card toasts', () => {
  const s = setup({});
  global.window.WsFiles = { open: () => null, defaultLocation: () => ({}) };
  s.card('files').fire('click');
  assert.deepEqual(s.toasts, [T('js.pins.launch.failed')]);
  assert.deepEqual(s.pinned, []);
  assert.equal(s.card('files').disabled, false);
});

test('a gate that closed since the last refresh blocks the click', () => {
  const ready = { term: true };
  const s = setup(ready);
  let n = 0;
  global.window.WsTerm = { create: () => { n++; } };
  ready.term = false;
  s.card('term').fire('click');
  assert.equal(n, 0);
});

test('web card toggles an inline form; Enter opens the parsed target and pins', () => {
  const s = setup({});
  const card = { id: 'w1' }, opened = [];
  global.window.WsWeb = {
    target: v => v.trim() ? { url: v.trim() } : null,
    open: t => { opened.push(t); return card; }
  };
  assert.equal(s.ui.form.hidden, true);
  s.card('web').fire('click');
  assert.equal(s.ui.form.hidden, false);
  assert.equal(El.focused, s.ui.input);
  assert.equal(s.card('web').disabled, false, 'the form toggle never leaves the card busy');
  s.ui.input.value = '   ';
  s.ui.input.fire('keydown', { key: 'Enter' });
  assert.deepEqual(opened, [], 'an empty target opens nothing');
  s.ui.input.value = 'http://localhost:3000';
  s.ui.input.fire('keydown', { key: 'Enter', isComposing: true });
  assert.deepEqual(opened, [], 'IME composition does not submit');
  s.ui.input.fire('keydown', { key: 'Enter' });
  assert.deepEqual(opened, [{ url: 'http://localhost:3000' }]);
  assert.deepEqual(s.pinned, [card]);
  assert.equal(s.ui.form.hidden, true);
  assert.equal(s.ui.input.value, '');
});

test('web form: Escape closes it and the Open button submits; a second card click toggles it off', () => {
  const s = setup({});
  const card = { id: 'w2' };
  global.window.WsWeb = { target: v => ({ path: v }), open: () => card };
  s.card('web').fire('click');
  s.ui.input.fire('keydown', { key: 'Escape' });
  assert.equal(s.ui.form.hidden, true);
  s.card('web').fire('click');
  s.card('web').fire('click');
  assert.equal(s.ui.form.hidden, true);
  s.card('web').fire('click');
  s.ui.input.value = '/tmp/x.html';
  s.ui.form.find(e => e.className === 'gl-go')[0].fire('click');
  assert.deepEqual(s.pinned, [card]);
});

test('web open returning no card toasts and keeps the form; an invalid target only refocuses', () => {
  const s = setup({});
  global.window.WsWeb = { target: v => (v === 'bad' ? null : { url: v }), open: () => null };
  s.card('web').fire('click');
  s.ui.input.value = 'bad';
  El.focused = null;
  s.ui.input.fire('keydown', { key: 'Enter' });
  assert.deepEqual(s.toasts, [], 'an invalid target is not an error toast');
  assert.equal(El.focused, s.ui.input);
  assert.equal(s.ui.form.hidden, false);
  s.ui.input.value = 'http://localhost:1';
  s.ui.input.fire('keydown', { key: 'Enter' });
  assert.deepEqual(s.toasts, [T('js.pins.launch.failed')]);
  assert.deepEqual(s.pinned, []);
  assert.equal(s.ui.form.hidden, false, 'the form stays for another try');
  assert.equal(s.ui.input.value, 'http://localhost:1');
});

test('web button reports the form: aria-expanded/controls, Escape returns focus to it', () => {
  const s = setup({});
  global.window.WsWeb = { target: v => ({ v }), open: () => ({ id: 'w' }) };
  const web = s.card('web');
  assert.ok(s.ui.form.id, 'the form has an id');
  assert.equal(web.getAttribute('aria-controls'), s.ui.form.id);
  assert.equal(web.getAttribute('aria-expanded'), 'false');
  web.fire('click');
  assert.equal(web.getAttribute('aria-expanded'), 'true');
  s.ui.input.fire('keydown', { key: 'Escape' });
  assert.equal(web.getAttribute('aria-expanded'), 'false');
  assert.equal(El.focused, web, 'Escape hands focus back to the web card');
  web.fire('click');
  web.fire('click');
  assert.equal(web.getAttribute('aria-expanded'), 'false');
  assert.equal(s.card('term').getAttribute('aria-expanded'), null, 'only the web card is a disclosure');
});

test('each launcher instance owns its form ids, so two coexist', () => {
  const s = setup({});
  assert.equal(s.ui.form.id, 'gal-launch-form', 'the board gallery keeps its ids');
  assert.equal(s.ui.filesForm.id, 'gal-launch-files-form');
  const host = new El('div'), pinned = [];
  const tools = s.L.TOOLS.map(t => Object.assign({}, t, { ready: () => true }));
  const conv = s.L.attach({ host, t: T, icon: n => '<svg ' + n + '>', tools, idPrefix: 'conv-launch', pin: c => pinned.push(c) });
  assert.equal(conv.form.id, 'conv-launch-form');
  assert.equal(conv.filesForm.id, 'conv-launch-files-form');
  const web = conv.cards.find(c => c.attrs['data-launch'] === 'web');
  assert.equal(web.getAttribute('aria-controls'), 'conv-launch-form');
  assert.equal(s.card('web').getAttribute('aria-controls'), 'gal-launch-form');
  // The second instance pins through its own host callback only.
  global.window.WsWeb = { target: v => ({ url: v }), open: t => ({ id: 'w', t }) };
  web.fire('click');
  conv.input.value = 'http://localhost:1/x';
  conv.input.fire('keydown', { key: 'Enter' });
  assert.equal(pinned.length, 1);
  assert.equal(s.pinned.length, 0);
});

test('web kind going away closes an open form on refresh', () => {
  const ready = {};
  const s = setup(ready);
  global.window.WsWeb = {};
  s.card('web').fire('click');
  assert.equal(s.ui.form.hidden, false);
  ready.web = false; s.ui.refresh();
  assert.equal(s.ui.form.hidden, true);
  assert.equal(s.card('web').getAttribute('aria-expanded'), 'false');
});

test('default gates read the page modules: absent or unmounted means hidden', () => {
  const L = load();
  const [term, files, web] = L.TOOLS;
  assert.deepEqual([term.ready(), files.ready(), web.ready()], [false, false, false]);
  global.window.WsTerm = { create() {} };
  assert.equal(term.ready(), false, 'WsTerm without the toolbar button is not mounted');
  global.document.mounted = ['.board-action.tnew'];
  assert.equal(term.ready(), true);
  global.window.WsTerm = { create() {}, ready: () => true };
  global.window.WsFiles = { open() {}, ready: () => false };
  global.window.WsWeb = { open() {}, target() {}, ready: () => true };
  assert.deepEqual([term.ready(), files.ready(), web.ready()], [true, false, true]);
});

test('WsCards numbers each open and answers the newest of a kind opened since a mark', () => {
  const root = path.resolve(__dirname, '../assets');
  const mount = fs.readFileSync(path.join(root, 'cards-mount.js'), 'utf8');
  assert.match(mount, /c\.openN = \+\+openN;/);
  assert.match(mount, /mark: function \(\) \{ return openN; \}/);
  assert.match(mount, /fresh: function \(kind, since, sync\)/);
  assert.equal(readAssetSource('wsdashboard', 'terminal.js').includes('WsGalLaunch'), false, 'terminal.js stays untouched');
});

test('the web and files kinds expose the gates the launcher needs', () => {
  const root = path.resolve(__dirname, '../assets');
  const read = n => fs.readFileSync(path.join(root, n), 'utf8');
  assert.match(read('webcard.js'), /ready: function \(\) \{ return sessionActive && !!ui\.btn; \}/);
  assert.match(read('files-dom.js'), /defaultLocation: function/);
});

test('launch stylesheet is borderless, tokenised, and uses no :has()', () => {
  const css = fs.readFileSync(path.resolve(__dirname, '../assets/dashboard-gallery-launch.css'), 'utf8');
  assert.ok(!/:has\(/.test(css), 'no :has()');
  assert.ok(!/border:\s*[1-9]/.test(css), 'no border widths on cards');
  assert.ok(!/#[0-9a-f]{3,8}\b/i.test(css), 'canonical tokens, no hex colours');
  assert.ok(!/\b(rgba?|hsla?)\(/i.test(css), 'canonical tokens, no rgb()/hsl() colours');
  assert.match(css, /\.gal-plus\[data-launch\] \.gl-drop \{ display: none; \}/, 'one drag hint: the drop line hides while cards show');
  assert.match(css, /\.gal-plus\.drop \.gl-drop \{ display: grid;/, 'the drop line returns during a drag');
  assert.match(css, /var\(--wb-card\)/);
  assert.match(css, /focus-visible/);
});

test('WsGalLaunch.register / unregister / tools re-render active launchers immediately', () => {
  const L = load();
  const host = new El('div');
  const launched = [];
  const ui = L.attach({
    host, t: T, icon: n => '<svg ' + n + '>',
    globalEnabled: true, globalWritable: true,
    onLaunch: payload => { launched.push(payload); return { ok: true }; }
  });
  assert.ok(ui.cards.some(c => c.attrs['data-launch'] === 'scratchpad'), 'default attach includes scratchpad');
  assert.ok(L.tools().some(x => x.id === 'scratchpad'));

  L.register({
    id: 'repo-wb', kind: 'whiteboard', label: 'Repo Whiteboard', desc: 'Shared repo board',
    icon: 'file-text', global: true,
    launch: ctx => ctx.launch({ kind: 'whiteboard', data: { scope: 'repo' } })
  });
  const wb = ui.cards.find(c => c.attrs['data-launch'] === 'repo-wb');
  assert.ok(wb, 'late-registered tool appears immediately in active launcher');
  assert.equal(wb.hidden, false);
  wb.fire('click');
  assert.deepEqual(launched, [{ kind: 'whiteboard', data: { scope: 'repo' }, target: 'session' }]);

  ui.setTarget('global');
  assert.equal(ui.cards.find(c => c.attrs['data-launch'] === 'repo-wb').hidden, false, 'global: true tool visible in global mode');
  ui.cards.find(c => c.attrs['data-launch'] === 'repo-wb').fire('click');
  assert.deepEqual(launched[1], { kind: 'whiteboard', data: { scope: 'repo' }, target: 'global' });

  assert.equal(L.unregister('repo-wb'), true);
  assert.equal(ui.cards.find(c => c.attrs['data-launch'] === 'repo-wb'), undefined);
  assert.equal(L.unregister('repo-wb'), false);
  ui.destroy();
});

test('target switch preserves a session-only slot in Global and respects globalWritable', () => {
  const L = load();
  const host = new El('div');
  const launched = [];
  global.document.mounted = ['.board-action.tnew'];
  global.window.WsTerm = { create() {} };
  global.window.WsFiles = { open() {}, ready: () => true, defaultLocation: () => ({ root: '/wt', dir: '' }) };
  global.window.WsWeb = { open() {}, target: v => ({ url: v }), ready: () => true };

  const ui = L.attach({
    host, t: T, icon: n => '<svg ' + n + '>',
    globalEnabled: true, globalWritable: true, defaultRoot: '/Users/dev/repo',
    onGlobalLaunch: payload => { launched.push(payload); return { ok: true }; },
    onScratchpad: payload => { launched.push(payload); return { id: 'sp1' }; }
  });
  assert.equal(ui.getTarget(), 'session');
  const card = id => ui.cards.find(c => c.attrs['data-tool'] === id);
  assert.equal(card('term').hidden, false);
  assert.equal(card('scratchpad').hidden, false);

  // Scratchpad launches into session target.
  card('scratchpad').fire('click');
  assert.deepEqual(launched[0], { kind: 'scratchpad', data: { title: '', text: '' }, target: 'session' });

  // Switch to Global via target radio button.
  const globalBtn = host.find(e => e.attrs['data-target'] === 'global')[0];
  globalBtn.fire('click');
  assert.equal(ui.getTarget(), 'global');
  assert.equal(card('term').hidden, false, 'terminal keeps its slot in Global');
  assert.equal(card('term').getAttribute('aria-disabled'), 'true');
  assert.equal(card('term').hasAttribute('data-session-only'), true);
  assert.equal(card('term').disabled, false, 'click can explain session-only scope');
  ui.focus(); assert.notEqual(El.focused, card('term'), 'focus skips session-only');
  const beforeTermClick = launched.length;
  card('term').fire('click');
  assert.equal(launched.length, beforeTermClick, 'session-only slot launches nothing');
  assert.equal(card('files').hidden, false);
  assert.equal(card('web').hidden, false);
  assert.equal(card('scratchpad').hidden, false);

  // Scratchpad launches into global target.
  card('scratchpad').fire('click');
  assert.deepEqual(launched[1], { kind: 'scratchpad', data: { title: '', text: '' }, target: 'global' });

  // Global web form enforces http(s) / loopback URL-only and shows inline error for paths.
  card('web').fire('click');
  assert.equal(ui.form.hidden, false);
  ui.input.value = '/tmp/local.html';
  ui.input.fire('keydown', { key: 'Enter' });
  const errEl = host.find(e => e.className === 'gl-err')[0];
  assert.equal(errEl.hidden, false);
  assert.equal(errEl.textContent, T('js.pins.launch.web.url_only'));
  assert.equal(launched.length, 2);

  ui.input.value = 'localhost:5173/docs';
  ui.input.fire('keydown', { key: 'Enter' });
  assert.deepEqual(launched[2], { kind: 'web', data: { url: 'http://localhost:5173/docs' }, target: 'global' });
  assert.equal(ui.form.hidden, true);

  // Global files opens inline absolute-root form pre-filled with defaultRoot.
  card('files').fire('click');
  assert.equal(ui.filesForm.hidden, false);
  assert.equal(ui.filesInput.value, '/Users/dev/repo');
  ui.filesInput.value = 'relative/dir';
  ui.filesInput.fire('keydown', { key: 'Enter' });
  assert.equal(errEl.hidden, false);
  assert.equal(errEl.textContent, T('js.pins.launch.path_abs'));
  ui.filesInput.value = '/opt/workspace';
  ui.filesInput.fire('keydown', { key: 'Enter' });
  assert.deepEqual(launched[3], { kind: 'explorer', data: { root: '/opt/workspace', dir: '' }, target: 'global' });
  assert.equal(ui.filesForm.hidden, true);

  // browseReady: false hides web/files in global mode but keeps scratchpad.
  ui.setGlobalState({ browseReady: false });
  assert.equal(card('web').hidden, true);
  assert.equal(card('files').hidden, true);
  assert.equal(card('scratchpad').hidden, false);

  // writable: false disables Global radio and forces target back to session.
  ui.setGlobalState({ writable: false });
  assert.equal(ui.getTarget(), 'session');
  assert.equal(globalBtn.disabled, true);
  assert.equal(ui.setTarget('global'), 'session');
  ui.destroy();
});

test('legacy preset options enable Global while preset state is a harmless no-op', () => {
  for (const option of ['presets', 'onPresetLaunch', 'onSavePreset', 'onRemovePreset']) {
    const L = load(), host = new El('div'); let calls = 0;
    const ui = L.attach({host, t:T, icon:()=>'', tools:[],
      [option]: option === 'presets' ? [{id:'p',kind:'url',data:{url:'https://example.com'}}] : () => {calls++;}});
    assert.equal(ui.setTarget('global'), 'global', option + ' keeps Global capability');
    ui.setGlobalState({presets:[{id:'p2', kind:'folder', data:{root:'/repo'}}]});
    assert.equal(host.find(e=>/gl-preset/.test(e.className)).length, 0);
    assert.equal(host.hasAttribute('data-launch'), false, 'presets create no dead launcher');
    ui.reset(); ui.refresh(); ui.destroy();
    assert.equal(calls, 0, 'callbacks accepted without invocation');
  }
});

// Scenery fixtures model listener removal and observer delivery explicitly.
function scenery(plus = true, saved = null, loader, weather) {
  const L = load(), host = new El('div'), root = new El('html'), gal = new El('div');
  const reads = [], writes = [], observers = [], active = [], mounts = [];
  let loads = 0, disposed = 0, reseeds = 0;
  for (const e of [host, root, gal, global.document, global.window]) {
    e.listeners ||= {};
    e.addEventListener = El.prototype.addEventListener;
    e.removeEventListener = function(k, f) { this.listeners[k] = (this.listeners[k] || []).filter(x => x !== f); };
    e.fire = El.prototype.fire;
  }
  host.classList = { contains: c => plus && c === 'gal-plus' };
  host.closest = () => gal; host.setAttribute('data-active', '');
  root.setAttribute('data-sysopen', '1');
  global.document.documentElement = root;
  global.localStorage = { getItem: k => (reads.push(k), saved), setItem: (k,v) => writes.push([k,v]) };
  global.window.MutationObserver = class {
    constructor(fn) { this.fn = fn; this.targets = []; observers.push(this); }
    observe(e) { this.targets.push(e); } disconnect() { this.targets = []; }
  };
  global.window.IntersectionObserver = class {
    constructor(fn) { this.fn = fn; this.targets = []; observers.push(this); }
    observe(e) { this.targets.push(e); this.fn([{ target: e, isIntersecting: true }]); }
    disconnect() { this.targets = []; }
  };
  if (weather) weather(global.window);
  const applied = [];
  const handle = { applyWeatherState: v => applied.push(v), setActive: v => active.push(v), dispose: () => disposed++, reseed: () => reseeds++ };
  const ui = L.attach({ host, t: T, icon: () => '', loadScenery: () => {
    loads++; return loader ? loader() : { mount: o => (mounts.push(o), handle) };
  }});
  const reset = ui.reset; ui.reset = () => { reset(); global.window.wsLayoutScheduler.flush(); };
  global.window.wsLayoutScheduler.flush();
  const find = cls => host.find(e => e.className.split(' ').includes(cls))[0];
  return { host, root, gal, ui, reads, writes, observers, active, mounts, find, applied,
    toggle: () => find('gl-scenery-toggle').fire('click'), flush: () => global.window.settle(),
    counts: () => [loads, disposed, reseeds] };
}
test('scenery default OFF and ordinary hosts have no side effects', async () => {
  for (const plus of [true, false]) {
    const s = scenery(plus, plus ? null : '1');
    s.ui.refresh(); s.ui.reset(); await s.flush();
    assert.deepEqual(s.counts(), [0,0,0]); assert.deepEqual(s.writes, []);
    assert.equal(s.find('gl-scenery-bg'), undefined);
    assert.equal(s.host.find(e => e.tagName === 'CANVAS').length, 0);
    assert.equal(s.host.hasAttribute('data-scenery'), false);
    assert.equal(s.observers.length, 0); assert.deepEqual(global.document.listeners, {});
    if (plus) {
      assert.equal(s.find('gl-scenery-toggle').getAttribute('aria-pressed'), 'false');
      assert.equal(s.find('gl-scenery-toggle').textContent, T('js.pins.launch.scenery.on'));
      assert.equal(s.find('gl-scenery-reseed').hidden, true);
    } else { assert.deepEqual(s.reads, []); assert.equal(s.find('gl-scenery-bar'), undefined); }
    s.ui.destroy();
  }
});
test('scenery ON caches loader, gates visibility, reset preserves state and cleanup releases resources', async () => {
  for (const end of ['dispose', 'destroy', 'pagehide']) {
    const s = scenery(); s.toggle(); await s.flush();
    assert.deepEqual(s.writes, [['ws.gallery.scenery.v1','1']]);
    assert.equal(s.host.children[0], s.find('gl-scenery-bg'));
    assert.equal(s.host.children[0].textContent, '');
    assert.equal(s.host.children[0].children[0].tagName, 'CANVAS');
    assert.equal(s.host.children[0].children[0].textContent, '');
    assert.equal(s.host.hasAttribute('data-scenery'), true);
    assert.equal(s.mounts[0].host, s.host.children[0]); assert.equal(s.mounts[0].t, T);
    assert.equal(s.mounts[0].reduced, false); assert.equal(typeof s.mounts[0].onFallback, 'function');
    assert.equal(s.find('gl-scenery-toggle').getAttribute('aria-pressed'), 'true');
    assert.equal(s.find('gl-scenery-toggle').textContent, T('js.pins.launch.scenery.off'));
    assert.equal(s.find('gl-scenery-reseed').hidden, false);
    s.find('gl-scenery-reseed').fire('click'); assert.equal(s.counts()[2], 1);
    for (const [el, attr] of [[s.root,'data-animation-paused'],[s.gal,'data-session-hold'],[s.gal,'inert'],[s.host,'inert']]) {
      el.setAttribute(attr,''); s.ui.reset(); assert.equal(s.active.at(-1), false);
      el.removeAttribute(attr); s.ui.reset(); assert.equal(s.active.at(-1), true);
    }
    for (const event of ['visibilitychange','ws-page-visibility']) {
      global.document.hidden = true; global.document.fire(event); assert.equal(s.active.at(-1), false);
      global.document.hidden = false; global.document.fire(event); assert.equal(s.active.at(-1), true);
    }
    s.host.removeAttribute('data-active'); s.ui.reset(); assert.equal(s.active.at(-1), false);
    s.host.setAttribute('data-active',''); s.ui.reset(); assert.equal(s.active.at(-1), true);
    const io = s.observers.at(-1);
    io.fn([{target:s.host,isIntersecting:false}]); global.window.wsLayoutScheduler.flush(); assert.equal(s.active.at(-1),false);
    io.fn([{target:s.host,isIntersecting:true}]); global.window.wsLayoutScheduler.flush(); assert.equal(s.active.at(-1),true);
    const n = s.active.length; s.ui.refresh(); assert.equal(s.active.length, n);
    const mountedCanvas = s.host.children[0].children[0];
    s.toggle(); s.ui.reset(); assert.equal(s.host.hasAttribute('data-scenery'), false);
    assert.equal(s.active.at(-1), false, 'OFF suspends the cached renderer');
    assert.equal(s.counts()[1], 0, 'OFF never disposes');
    assert.equal(s.host.children[0].children[0], mountedCanvas, 'OFF retains the same canvas');
    s.toggle(); await s.flush(); assert.equal(s.counts()[0], 1);
    assert.equal(s.mounts.length, 1, 'ON reuses the mounted handle');
    assert.equal(s.host.children[0].children[0], mountedCanvas);
    if (end === 'pagehide') global.window.fire(end); else s.ui[end]();
    assert.equal(s.counts()[1], 1, 'only teardown disposes'); assert.equal(s.find('gl-scenery-bg'), undefined);
    assert.ok(s.observers.every(o => !o.targets.length));
    assert.ok(Object.values(global.document.listeners).every(a => !a.length));
    assert.ok(Object.values(global.window.listeners).every(a => !a.length));
  }
});
test('portal geometry follows ancestor transforms without observing unrelated transitions', async () => {
  const s = scenery(); s.toggle(); await s.flush();
  global.window.manualFrames = true;
  const queued = [];
  global.window.requestAnimationFrame = fn => (queued.push(fn), queued.length);
  global.document.fire('transitionend', {propertyName:'opacity', target:s.host});
  global.document.fire('transitionend', {propertyName:'transform', target:{contains:()=>false}});
  assert.equal(queued.length,0,'unrelated transitions schedule no launcher callbacks');
  global.document.fire('transitionend', {propertyName:'transform', target:{contains:el=>el===s.host}});
  assert.equal(queued.length,1,'ancestor transform publishes final geometry');
  queued.shift()();
  global.document.fire('transitioncancel', {propertyName:'transform', target:s.host});
  assert.equal(queued.length,1,'cancelled host transform also republishes geometry');
  queued.shift()(); s.ui.dispose();
});
test('rejected loader retries and mount fallback cleans the stage', async () => {
  let attempts = 0;
  const s = scenery(true, null, () => { attempts++; return Promise.reject(new Error('import failed')); });
  for (let i=0;i<2;i++) { s.toggle(); await s.flush(); assert.equal(s.find('gl-scenery-bg'), undefined); assert.equal(s.host.hasAttribute('data-scenery'), false); assert.equal(s.find('gl-scenery-toggle').getAttribute('aria-pressed'), 'false'); }
  assert.equal(attempts, 2); s.ui.dispose();
  const f = scenery(); f.toggle(); await f.flush(); f.mounts[0].onFallback();
  assert.equal(f.find('gl-scenery-bg'), undefined); assert.equal(f.host.hasAttribute('data-scenery'), false);
  assert.equal(f.find('gl-scenery-toggle').getAttribute('aria-pressed'), 'false');
  f.toggle(); await f.flush(); assert.equal(f.counts()[0], 2, 'fallback invalidates loader cache');
  f.ui.dispose(); delete global.localStorage;
});
test('scenery micro-chip lifts above dock via ResizeObserver when right gutter cannot fit localized chip', async () => {
  const ros = [];
  const s = scenery(true, null, null, w => {
    w.ResizeObserver = class {
      constructor(fn) { this.fn = fn; this.targets = []; ros.push(this); }
      observe(e) { this.targets.push(e); }
      disconnect() { this.targets = []; }
    };
  });
  const bar = s.find('gl-scenery-bar');
  s.host.clientWidth = 1240; bar.offsetWidth = 305;
  s.toggle(); await s.flush();
  assert.equal(s.host.hasAttribute('data-chip-above'), true, 'wide verbose chip lifts above dock at 1240px');
  bar.offsetWidth = 190; ros[0].fn(); global.window.wsLayoutScheduler.flush();
  assert.equal(s.host.hasAttribute('data-chip-above'), false, 'compact chip settles in bottom-right gutter');
  s.host.clientWidth = 1199; ros[0].fn(); global.window.wsLayoutScheduler.flush();
  assert.equal(s.host.hasAttribute('data-chip-above'), true, 'sub-1200px pane keeps chip above dock');
  s.toggle();
  assert.equal(s.host.hasAttribute('data-chip-above'), false, 'scenery OFF clears data-chip-above');
  assert.equal(ros[0].targets.length, 0, 'scenery OFF disconnects ResizeObserver');
  s.ui.dispose(); delete global.localStorage;
});

test('weather adapter preserves units, solar local clocks and precipitation defaults', () => {
  const {adaptState} = require('../assets/gal-launch-weather.js');
  const src = {enabled:true,wmoCode:63,weather:'rain',cloudCover:80,windSpeed:45,
    windDirection:130,snowCover:.2,visibilityKm:8,precipitation:0,season:'winter',
    sunrise:'2026-12-05T07:30:00+09:00',sunset:'2026-12-05T16:45:00+09:00',tod:'day'};
  const before = JSON.stringify(src), p = adaptState(src);
  assert.deepEqual(p, {tod:'day',wmoCode:63,weather:'rain',coverage:.8,windSpeed:30,windAngleDeg:130,
    snowCover:.2,visibilityKm:8,season:'winter',sunriseHour:7.5,sunsetHour:16.75,utcOffsetMin:540});
  assert.equal(adaptState({sunrise:'2026-12-05T07:00:00-05:00',sunset:'2026-12-05T17:00:00-05:00'}).utcOffsetMin,-300);
  assert.equal(adaptState({sunrise:'2026-12-05T07:00:00Z',sunset:'2026-12-05T17:00:00Z'}).utcOffsetMin,0);
  assert.ok(!('utcOffsetMin' in adaptState({sunrise:'2026-12-05T07:00:00',sunset:'2026-12-05T17:00:00'})));
  assert.equal(JSON.stringify(src), before);
  assert.equal(adaptState({...src,precipitation:5}).precipIntensity,.5);
  assert.equal(adaptState({...src,precipitation:50}).precipIntensity,1);
  for (const precipitation of [undefined,0,-1,NaN]) assert.ok(!('precipIntensity' in adaptState({...src,precipitation})));
  assert.ok(!('sunriseHour' in adaptState({sunrise:'bad'})));
  assert.ok(!('sunsetHour' in adaptState({sunset:'2026-12-05T24:90'})));
  assert.equal(adaptState({enabled:false}),null);
  assert.deepEqual(adaptState({wmoCode:2.5,windDirection:-30,visibilityKm:100,weather:'cloudy'}),
    {windAngleDeg:-30,visibilityKm:100,weather:'overcast'});
  assert.equal(adaptState({weather:'drizzle'}).weather,'rain');
  assert.equal(adaptState({weather:'storm'}).weather,'thunderstorm');
  assert.equal(adaptState({source:'disabled'}),null);
});
test('gallery city clock: DST offsets, Dec 24 solar windows and stored-choice validation', () => {
  const w = require('../assets/gal-launch-weather.js'), dec = new Date(Date.UTC(2026,11,24,3)), jul = new Date(Date.UTC(2026,6,1,12));
  assert.equal(w.utcOffsetMin('America/New_York', dec), -300); assert.equal(w.utcOffsetMin('America/New_York', jul), -240);
  assert.equal(w.utcOffsetMin('Australia/Sydney', dec), 660); assert.equal(w.utcOffsetMin('Asia/Seoul', jul), 540);
  assert.equal(w.utcOffsetMin('Not/AZone', dec), undefined);
  // Published Dec 24 times (city-local): Seoul 07:43-17:20, Reykjavik 11:22-15:30, Sydney 05:42-20:05.
  for (const [id, rise, set] of [['seoul',7+43/60,17+20/60],['reykjavik',11+22/60,15.5],['sydney',5+42/60,20+5/60]]) {
    const c = w.CITIES.find(x => x.id === id), s = w.sunWindow(c.lat, c.lon, dec, w.utcOffsetMin(c.tz, dec));
    assert.ok(Math.abs(s.sunriseHour-rise) <= 10/60, id+' sunrise '+s.sunriseHour); assert.ok(Math.abs(s.sunsetHour-set) <= 10/60, id+' sunset '+s.sunsetHour);
  }
  const june = w.sunWindow(64.1466, -21.9426, new Date(Date.UTC(2026,5,21,12)), 0);
  assert.ok(june.sunriseHour > 0 && june.sunriseHour < june.sunsetHour && june.sunsetHour < 24, 'kept inside the runtime-blend window');
  const feed = {wmoCode:61,coverage:.9,windSpeed:12,sunriseHour:7.7,sunsetHour:17.3,utcOffsetMin:540,season:'winter',style:'painterly'};
  assert.equal(w.localize(feed,'here','auto',dec), feed, 'current location + auto keeps the live payload');
  assert.equal(w.localize(null,'here','auto',dec), null);
  assert.deepEqual(w.localize(feed,'here','snow',dec), {style:'painterly',sunriseHour:7.7,sunsetHour:17.3,utcOffsetMin:540,season:'winter',weather:'snow'});
  const ny = w.localize(feed,'new-york','auto',dec);
  assert.equal(ny.weather,'clear'); assert.equal(ny.utcOffsetMin,-300); assert.ok(!('wmoCode' in ny) && !('season' in ny) && !('coverage' in ny));
  assert.equal(w.localize(null,'sydney','storm',dec).weather,'thunderstorm'); assert.equal(w.localize(null,'sydney','auto',dec).season,'summer');
  assert.equal(w.localize(feed,'tokyo','cloudy',dec).weather,'overcast');
  assert.equal(w.localize(feed,'tokyo','partly',dec).weather,'partly_cloudy'); assert.equal(w.localize(null,'sydney','partly',dec).weather,'partly_cloudy');
  assert.deepEqual(w.PRESET_IDS,['auto','clear','partly','cloudy','rain','snow','fog','storm'],'partly sits right after clear');
  assert.equal(w.LABELS.weather.partly,'js.pins.launch.scenery.weather.partly');
  for (const [kind, ids] of [['city',w.CITY_IDS],['weather',w.PRESET_IDS],['season',w.SEASON_IDS]])
    assert.deepEqual(ids.map(id => w.LABELS[kind][id]), ids.map(id => 'js.pins.launch.scenery.'+kind+'.'+id), kind);
  const store = {}, writes = [];
  global.localStorage = {getItem:k => k in store ? store[k] : null, setItem:(k,v) => {writes.push([k,v]); store[k] = v;}};
  assert.equal(w.placePreference('city'), 'here'); assert.equal(w.placePreference('weather'), 'auto');
  store['ws.gallery.sceneryCity.v1'] = 'atlantis'; store['ws.gallery.sceneryWeather.v1'] = 'hail';
  assert.equal(w.placePreference('city'), 'here'); assert.equal(w.placePreference('weather'), 'auto', 'unknown stored values fall back');
  w.placePreference('city','reykjavik'); w.placePreference('weather','fog'); w.placePreference('city','../x');
  assert.deepEqual(writes, [['ws.gallery.sceneryCity.v1','reykjavik'],['ws.gallery.sceneryWeather.v1','fog']]);
  assert.equal(w.placePreference('city'), 'reykjavik'); assert.equal(w.placePreference('weather'), 'fog');
  w.placePreference('weather','partly'); assert.equal(store['ws.gallery.sceneryWeather.v1'],'partly'); assert.equal(w.placePreference('weather'),'partly','partly round-trips through the stored preference');
  delete global.localStorage;
});
test('gallery season override: auto unchanged, explicit season wins over hemisphere, live season and snow', () => {
  const w = require('../assets/gal-launch-weather.js'), dec = new Date(Date.UTC(2026,11,24,3));
  assert.deepEqual(w.SEASON_IDS, ['auto','spring','summer','autumn','winter']);
  const feed = {wmoCode:61,weather:'rain',coverage:.9,windSpeed:12,sunriseHour:7.7,sunsetHour:17.3,utcOffsetMin:540,season:'winter',style:'painterly'};
  // auto (and a missing season argument) is byte-for-byte the previous behavior.
  for (const s of ['auto', undefined, 'monsoon']) {
    assert.equal(w.localize(feed,'here','auto',dec,s), feed, 'here + auto + '+s+' keeps the live payload');
    assert.deepEqual(w.localize(null,'sydney','auto',dec,s), w.localize(null,'sydney','auto',dec));
    assert.equal(w.localize(null,'sydney','auto',dec,s).season, 'summer', 'southern table still applies');
    assert.deepEqual(w.localize(feed,'here','snow',dec,s), {style:'painterly',sunriseHour:7.7,sunsetHour:17.3,utcOffsetMin:540,season:'winter',weather:'snow'});
  }
  // An explicit season beats the southern table (hemisphere-independent).
  const syd = w.localize(null,'sydney','auto',dec,'winter');
  assert.equal(syd.season,'winter'); assert.equal(syd.weather,'clear'); assert.equal(syd.utcOffsetMin,660);
  assert.equal(w.localize(null,'seoul','auto',dec,'summer').season,'summer');
  // Season only on the current location keeps the live weather and overlays the season.
  const live = w.localize(feed,'here','auto',dec,'spring');
  assert.notEqual(live, feed); assert.deepEqual(live, {...feed, season:'spring'}); assert.equal(feed.season,'winter','the feed payload is not mutated');
  assert.deepEqual(w.localize(null,'here','auto',dec,'autumn'), {season:'autumn'}, 'before the first delivery only the season is pinned');
  // An explicit season also beats the live feed season under a preset, and snow weather keeps the explicit season.
  assert.equal(w.localize(feed,'here','cloudy',dec,'autumn').season,'autumn');
  const snow = w.localize(feed,'here','snow',dec,'summer');
  assert.equal(snow.weather,'snow'); assert.equal(snow.season,'summer');
  assert.equal(w.localize(null,'reykjavik','snow',dec,'summer').season,'summer');
  // Persistence round-trip and invalid-id fallback.
  const store = {}, writes = [];
  global.localStorage = {getItem:k => k in store ? store[k] : null, setItem:(k,v) => {writes.push([k,v]); store[k] = v;}};
  assert.equal(w.placePreference('season'), 'auto');
  store['ws.gallery.scenerySeason.v1'] = 'monsoon'; assert.equal(w.placePreference('season'), 'auto', 'unknown stored seasons fall back');
  w.placePreference('season','spring'); w.placePreference('season','storm');
  assert.deepEqual(writes, [['ws.gallery.scenerySeason.v1','spring']]);
  assert.equal(w.placePreference('season'), 'spring');
  delete global.localStorage;
});
test('weather bridge is lazy, plus-only and driven by visibility and config events', async () => {
  let calls = [], channels = [], state = {enabled:false,source:'disabled'};
  function wire(w) {
    w.fetch = async url => { calls.push(url); return {ok:true,json:async()=>state}; };
    w.BroadcastChannel = class {
      constructor(name) { this.name=name; channels.push(this); }
      close() { this.closed=true; }
    };
  }
  const ordinary = scenery(false,'1',null,wire);
  await ordinary.flush(); assert.equal(calls.length,0); assert.equal(channels.length,0); ordinary.ui.dispose();
  const s = scenery(true,null,null,wire);
  global.window.fire('storage',{key:'ws.weather.config.changed.v1'});
  await s.flush(); assert.equal(calls.length,0); assert.equal(s.counts()[0],0);
  s.toggle(); await s.flush(); assert.equal(calls.length,1); assert.match(calls[0], /weather\/state\?tz=/);
  assert.equal(channels[0].name,'ws-weather-config'); assert.equal(s.applied.at(-1),null);
  const hint = s.find('gl-weather-hint');
  assert.equal(hint.getAttribute('href'),'/settings?section=scenery#settings-weather-card');
  assert.equal(hint.getAttribute('aria-label'),T('js.weather.hint')); assert.equal(hint.hidden,false);
  state={enabled:true,locationUnset:false,source:'fallback',wmoCode:63};
  channels[0].onmessage(); await s.flush(); assert.equal(s.applied.at(-1).wmoCode,63); assert.equal(hint.hidden,true);
  global.document.hidden=true; global.document.fire('visibilitychange');
  const count=calls.length; channels[0].onmessage(); await s.flush(); assert.equal(calls.length,count);
  global.document.hidden=false; global.document.fire('ws-page-visibility'); await s.flush(); assert.equal(calls.length,count+1);
  global.window.fire('storage',{key:'unrelated'}); await s.flush(); assert.equal(calls.length,count+1);
  state={enabled:true,locationUnset:true}; global.window.fire('storage',{key:'ws.weather.config.changed.v1'});
  await s.flush(); assert.equal(hint.hidden,false);
  s.toggle(); channels[0].onmessage(); await s.flush(); assert.equal(calls.length,count+2); assert.equal(hint.hidden,true);
  s.ui.dispose(); assert.equal(channels[0].closed,true); delete global.localStorage;
});
test('weather received before lazy mount is applied once mounted and stale requests cannot paint', async () => {
  let mount, reply, state={enabled:true,wmoCode:71};
  const applied=[];
  const s=scenery(true,null,()=>new Promise(r=>{mount=r;}),w=>{
    w.fetch=async()=>({ok:true,json:async()=>state});
  });
  s.toggle(); await s.flush();
  mount({mount:()=>({setActive(){},dispose(){},applyWeatherState:p=>applied.push(p)})});
  await s.flush(); assert.equal(applied.at(-1).wmoCode,71);
  global.window.fetch=()=>new Promise(r=>{reply=r;});
  global.window.fire('storage',{key:'ws.weather.config.changed.v1'}); await s.flush();
  s.toggle(); reply({ok:true,json:async()=>({enabled:false})}); await s.flush();
  assert.equal(applied.length,1); s.ui.dispose(); delete global.localStorage;
});
test('first framed scenery toggle publishes safely before the intersection sample',()=>{
  const L=load(),host=new El('div'),root=new El('html'),presentations=[];
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'};
  host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.localStorage={getItem:()=>null,setItem(){}};
  let intersect;
  global.window.IntersectionObserver=class {
    constructor(fn){intersect=fn;} observe(){} disconnect(){}
  };
  const ent={f:{rid:'r1'},loaded:true,el:{getBoundingClientRect:()=>({left:0,top:0,right:800,bottom:600})}};
  const shell=require('../assets/dashboard-scenery-manager.js').bindShell({
    window:{WsSceneryManager:{setPresentation:p=>presentations.push(p)},innerWidth:800,innerHeight:600},
    document:{documentElement:root},current:()=>ent,t:T,send(){}
  });
  global.window.parent={};
  global.window.WsShellBridgeScenery={attach:slotId=>({
    send:(op,payload)=>shell.message(ent,{rid:'r1',slotId,op,payload}),drop(){}
  })};
  const ui=L.attach({host,t:T,icon:()=>''});
  host.find(e=>e.className.includes('gl-scenery-toggle'))[0].click();
  assert.equal(presentations.length,1);
  assert.equal(presentations[0].on,true); assert.equal(presentations[0].visible,false);
  assert.equal(presentations[0].clip.width,0);
  intersect([{target:host,isIntersecting:true}]); global.window.wsLayoutScheduler.flush();
  assert.equal(presentations.at(-1).visible,true,'first measured presentation activates normally');
  ui.destroy(); delete global.localStorage;
});

test('framed launcher publishes through shell and handles inline forms in the frame without local mount',()=>{
  const L=load(), host=new El('div'), root=new El('html'), sends=[], launched=[], writes=[];
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:()=>null,setItem:(...v)=>writes.push(v)};
  let receive, dropped=false;
  global.window.WsShellBridgeScenery={attach:(slot,r)=>{
    assert.equal(slot,'board-gallery'); receive=r;
    return {send:(...v)=>sends.push(v),drop:()=>{dropped=true;}};
  }};
  global.window.WsSceneryManager={create:()=>{throw new Error('framed launcher must not mount locally');}};
  const ui=L.attach({host,t:T,icon:()=>'',globalEnabled:true,onGlobalLaunch:p=>{launched.push(p);return {ok:true};}});
  host.find(e=>e.className.includes('gl-scenery-toggle'))[0].click();
  global.window.wsLayoutScheduler.flush();
  assert.equal(sends[0][0],'presentation'); assert.equal(sends[0][1].rid,'r1');
  receive({state:'context-lost',contextLost:true,ready:false,portalOwner:'',yielded:false});
  assert.equal(host.hasAttribute('data-scenery'),true); assert.deepEqual(writes,[['ws.gallery.scenery.v1','1']]);
  receive({state:'ready',contextLost:false,ready:true,portalOwner:'board-gallery',yielded:false,seed:'7',archetype:'lake'});
  global.window.wsLayoutScheduler.flush();
  assert.equal(host.getAttribute('data-scenery-portal'),'1');
  assert.equal(host.getAttribute('data-scenery-seed'),'7');
  const card=id=>ui.cards.find(c=>c.attrs['data-tool']===id);
  host.find(e=>e.attrs['data-target']==='global')[0].click();
  card('web').click();
  assert.equal(ui.form.hidden,false);
  ui.input.value='https://example.com';
  assert.equal(ui.input.value,'https://example.com');
  ui.input.fire('keydown',{key:'Enter'});
  assert.equal(launched[0].data.url,'https://example.com'); assert.equal(ui.form.hidden,true);
  card('files').click(); assert.equal(ui.filesForm.hidden,false);
  ui.filesInput.value='/workspace';
  ui.filesInput.fire('keydown',{key:'Enter'});
  assert.equal(launched[1].data.root,'/workspace');
  card('web').click(); ui.input.fire('keydown',{key:'Escape'});
  assert.equal(ui.form.hidden,true);
  ui.destroy(); assert.equal(dropped,true); delete global.localStorage;
});

test('framed launcher measures plates against its surface and releases the backdrop only when it cannot paint',()=>{
  const L=load(), host=new El('div'), root=new El('html'), sends=[], ros=[];
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root; global.document.hidden=false;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:()=>null,setItem(){}};
  global.window.ResizeObserver=class {
    constructor(fn){this.fn=fn; this.targets=[]; ros.push(this);}
    observe(e){this.targets.push(e);} disconnect(){this.targets=[];}
  };
  let receive;
  global.window.WsShellBridgeScenery={attach:(slot,r)=>{receive=r; return {send:(...v)=>sends.push(v),drop(){}};}};
  const box=(left,top,width,height)=>()=>({left,top,width,height});
  host.getBoundingClientRect=box(100,40,800,600);
  const ui=L.attach({host,t:T,icon:()=>''});
  const find=cls=>host.find(e=>e.className.split(' ').includes(cls))[0];
  const dock=find('gl-dock'), bar=find('gl-scenery-bar');
  dock.getBoundingClientRect=box(130,500,740,120); bar.getBoundingClientRect=box(90,32,200,28);
  const flush=()=>global.window.wsLayoutScheduler.flush();
  find('gl-scenery-toggle').click(); flush();
  const last=()=>sends.filter(s=>s[0]==='presentation').at(-1)[1];
  assert.deepEqual(last().dockRect,{left:30,top:460,width:740,height:120});
  assert.deepEqual(last().barRect,{left:-10,top:-8,width:200,height:28});
  dock.getBoundingClientRect=box(130,460,740,160);
  ros[0].fn([{target:dock}]); flush();
  assert.deepEqual(last().dockRect,{left:30,top:420,width:740,height:160},'a height-only dock change moves its plate');

  const state={state:'ready',ready:true,contextLost:false,yielded:false,portalOwner:'board-gallery'};
  const show=patch=>{receive({...state,...patch}); flush();};
  const owns=()=>host.hasAttribute('data-scenery-portal'), paused=()=>host.hasAttribute('data-scenery-paused');
  show(); assert.equal(owns(),true); assert.equal(paused(),false);
  show({yielded:true}); assert.equal(owns(),true,'a pause keeps the shell backdrop'); assert.equal(paused(),true);
  assert.equal(dock.hidden,false); assert.equal(bar.hidden,false);
  show({portalOwner:'conv-plus'}); assert.equal(owns(),false);
  show(); assert.equal(owns(),true);
  global.document.fire=El.prototype.fire;
  global.document.hidden=true; global.document.fire('visibilitychange');
  assert.equal(owns(),false); assert.equal(last().visible,false);
  ui.destroy(); delete global.localStorage;
});

test('framed pickers close on a shell-document press and drop that listener',()=>{
  const L=load(), host=new El('div'), root=new El('html');
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  const shell=new El('document');
  for (const e of [global.window,global.document,shell]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={document:shell}; global.localStorage={getItem:()=>null,setItem(){}};
  global.window.WsShellBridgeScenery={attach:()=>({send(){},drop(){}})};
  global.document.defaultView=global.window;
  const ui=L.attach({host,t:T,icon:()=>''});
  const find=cls=>host.find(e=>e.className.split(' ').includes(cls))[0];
  find('gl-scenery-toggle').click(); global.window.wsLayoutScheduler.flush();
  const listening=()=>(shell.listeners.pointerdown || []).length;
  for (const [trigger,menu] of [['gl-scenery-pick','gl-scenery-menu'],['gl-scenery-place','gl-scenery-citymenu']]) {
    find(trigger).click(); assert.equal(find(menu).hidden,false); assert.equal(listening(),1);
    shell.fire('pointerdown',{target:new El('button')});
    assert.equal(find(menu).hidden,true,menu); assert.equal(listening(),0,menu);
  }
  ui.destroy(); delete global.localStorage;
});

test('framed ground picker persists the choice and publishes its ground id',()=>{
  const L=load(), host=new El('div'), root=new El('html'), sends=[], writes=[];
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:()=>null,setItem:(...v)=>writes.push(v)};
  global.window.WsShellBridgeScenery={attach:()=>({send:(...v)=>sends.push(v),drop(){}})};
  const ui=L.attach({host,t:T,icon:()=>''});
  const find=cls=>host.find(e=>e.className.split(' ').includes(cls))[0], item=g=>host.find(e=>e.getAttribute('data-ground')===g)[0];
  assert.equal(find('gl-scenery-ground').hidden,true,'the picker hides while scenery is off');
  find('gl-scenery-toggle').click(); global.window.wsLayoutScheduler.flush();
  const last=()=>sends.filter(s=>s[0]==='presentation').at(-1)[1];
  assert.equal(find('gl-scenery-ground').hidden,false); assert.equal(last().groundId,'pasture');
  assert.equal(find('gl-scenery-ground').children[0],find('gl-scenery-pick'));
  assert.equal(find('gl-scenery-bar').children.indexOf(find('gl-scenery-ground')),find('gl-scenery-bar').children.indexOf(find('gl-scenery-toggle'))-1,'picker sits left of the toggle');
  find('gl-scenery-pick').click(); assert.equal(find('gl-scenery-pick').getAttribute('aria-expanded'),'true'); assert.equal(find('gl-scenery-menu').hidden,false);
  find('gl-scenery-ground').fire('keydown',{key:'Escape'}); assert.equal(find('gl-scenery-menu').hidden,true);
  find('gl-scenery-pick').click();
  assert.equal(item('pasture').getAttribute('aria-checked'),'true');
  item('thaw').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','thaw']);
  assert.equal(find('gl-scenery-menu').hidden,true,'choosing closes the menu');
  assert.equal(item('thaw').getAttribute('aria-checked'),'true'); assert.equal(item('pasture').getAttribute('aria-checked'),'false');
  assert.equal(last().groundId,'thaw');
  assert.deepEqual(host.find(e=>e.getAttribute('data-menu')==='ground').map(e=>e.getAttribute('data-ground')),['pasture','gyeonghoeru','alps','thaw','granada','namsan','alhambra','gwangalli'],'menu order follows the registry ids');
  find('gl-scenery-pick').click(); item('gyeonghoeru').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','gyeonghoeru']); assert.equal(last().groundId,'gyeonghoeru');
  assert.equal(item('gyeonghoeru').getAttribute('aria-checked'),'true'); assert.equal(item('thaw').getAttribute('aria-checked'),'false');
  find('gl-scenery-pick').click(); item('alps').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','alps']); assert.equal(last().groundId,'alps');
  assert.equal(item('alps').getAttribute('aria-checked'),'true'); assert.equal(item('gyeonghoeru').getAttribute('aria-checked'),'false');
  find('gl-scenery-pick').click(); item('thaw').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','thaw']); assert.equal(last().groundId,'thaw');
  assert.equal(item('thaw').getAttribute('aria-checked'),'true'); assert.equal(item('alps').getAttribute('aria-checked'),'false');
  find('gl-scenery-pick').click(); item('granada').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','granada']); assert.equal(last().groundId,'granada');
  assert.equal(item('granada').getAttribute('aria-checked'),'true'); assert.equal(item('thaw').getAttribute('aria-checked'),'false');
  find('gl-scenery-pick').click(); item('namsan').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','namsan']); assert.equal(last().groundId,'namsan');
  assert.equal(item('namsan').getAttribute('aria-checked'),'true'); assert.equal(item('granada').getAttribute('aria-checked'),'false');
  find('gl-scenery-pick').click(); item('alhambra').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','alhambra']); assert.equal(last().groundId,'alhambra');
  assert.equal(item('alhambra').getAttribute('aria-checked'),'true'); assert.equal(item('namsan').getAttribute('aria-checked'),'false');
  find('gl-scenery-pick').click(); item('gwangalli').click(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(writes.at(-1),['ws.gallery.sceneryGround.v1','gwangalli']); assert.equal(last().groundId,'gwangalli');
  assert.equal(item('gwangalli').getAttribute('aria-checked'),'true'); assert.equal(item('alhambra').getAttribute('aria-checked'),'false');
  find('gl-scenery-toggle').click(); assert.equal(find('gl-scenery-ground').hidden,true);
  ui.destroy(); delete global.localStorage;
});

test('framed gallery weather unsubscribes while the shell pauses scenery and resubscribes on close',()=>{
  const L=load(), host=new El('div'), root=new El('html'), live=new Set();
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:()=>null,setItem(){}};
  global.window.WsWeatherFeed={subscribe(fn){live.add(fn); return ()=>live.delete(fn);}};
  let receive;
  global.window.WsShellBridgeScenery={attach:(slot,r)=>{receive=r; return {send(){},drop(){}};}};
  const ui=L.attach({host,t:T,icon:()=>''});
  host.find(e=>e.className.includes('gl-scenery-toggle'))[0].click(); global.window.wsLayoutScheduler.flush();
  assert.equal(live.size,1);
  const state={state:'ready',ready:true,contextLost:false,portalOwner:'board-gallery'};
  receive({...state,yielded:true}); assert.equal(live.size,0,'released before any queued write');
  global.window.wsLayoutScheduler.flush(); assert.equal(live.size,0);
  receive({...state,yielded:false}); assert.equal(live.size,1);
  global.window.wsLayoutScheduler.flush();
  ui.destroy(); assert.equal(live.size,0); delete global.localStorage;
});

test('framed gallery replays local weather after a pause when the feed delivers nothing',()=>{
  const L=load(), host=new El('div'), root=new El('html'), sends=[], live=new Set();
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:k=>k==='ws.gallery.sceneryCity.v1'?'reykjavik':null,setItem(){}};
  // A remote viewer: subscriptions never deliver.
  global.window.WsWeatherFeed={subscribe(fn){live.add(fn); return ()=>live.delete(fn);}};
  let receive, resync;
  global.window.WsShellBridgeScenery={attach:(slot,r,s)=>{receive=r; resync=s; return {send:(...v)=>sends.push(v),drop(){}};}};
  const ui=L.attach({host,t:T,icon:()=>''});
  const weather=()=>sends.filter(s=>s[0]==='weather').map(s=>s[1].weather);
  const flush=()=>global.window.wsLayoutScheduler.flush();
  const state={state:'ready',ready:true,contextLost:false,portalOwner:'board-gallery'};
  const pause=yielded=>{receive({...state,yielded}); flush();};
  const toggle=()=>{host.find(e=>e.className.includes('gl-scenery-toggle'))[0].click(); flush();};
  toggle();
  assert.equal(weather().length,1);
  pause(false); assert.equal(weather().length,1,'an unchanged sync does not re-apply');

  sends.length=0; toggle();
  assert.equal(live.size,0); assert.equal(weather().length,0,'nothing is applied while off');
  sends.length=0; toggle();
  assert.equal(weather().length,1,'turning scenery back on replays the local weather');
  assert.equal(weather()[0].utcOffsetMin,0);
  const ops=sends.map(s=>s[0]);
  assert.ok(ops.indexOf('presentation')>=0 && ops.indexOf('presentation')<ops.indexOf('weather'),'the slot is on again before its weather arrives');

  sends.length=0; pause(true); assert.equal(weather().length,0,'nothing is applied while paused');
  pause(false); assert.equal(weather().length,1,'closing the overlay replays the local weather');
  assert.equal(weather()[0].utcOffsetMin,0);

  pause(true); sends.length=0;
  root.setAttribute('data-rid','r2'); resync(); flush();
  assert.equal(sends.find(s=>s[0]==='presentation')[1].rid,'r2');
  assert.equal(weather().length,0,'a paused resync applies nothing');
  pause(false); assert.equal(weather().length,1,'the switched session gets the local weather on release');
  assert.equal(live.size,1);
  ui.destroy(); delete global.localStorage;
});

test('framed city badge persists city and weather and sends localized gallery weather',()=>{
  const L=load(), host=new El('div'), root=new El('html'), sends=[], store={};
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:k=>k in store?store[k]:null,setItem:(k,v)=>{store[k]=v;}};
  let resync;
  global.window.WsShellBridgeScenery={attach:(slot,r,s)=>{resync=s; return {send:(...v)=>sends.push(v),drop(){}};}};
  const ui=L.attach({host,t:T,icon:()=>''});
  const find=cls=>host.find(e=>e.className.split(' ').includes(cls))[0], item=(k,v)=>host.find(e=>e.getAttribute('data-'+k)===v)[0];
  const weather=()=>sends.filter(s=>s[0]==='weather').map(s=>s[1].weather);
  assert.equal(find('gl-scenery-city').hidden,true,'the badge hides while scenery is off');
  find('gl-scenery-toggle').click(); global.window.wsLayoutScheduler.flush();
  const badge=find('gl-scenery-place'), menu=find('gl-scenery-citymenu');
  assert.equal(find('gl-scenery-city').hidden,false); assert.equal(badge.getAttribute('data-scenery-menu'),'city');
  assert.equal(badge.textContent,'<js.pins.launch.scenery.city.here>'); assert.equal(item('city','here').getAttribute('aria-checked'),'true'); assert.equal(item('weather','auto').getAttribute('aria-checked'),'true');
  assert.equal(menu.children.length,3,'city, weather and season sections'); assert.equal(item('season','auto').getAttribute('aria-checked'),'true');
  badge.click(); assert.equal(menu.hidden,false); assert.equal(find('gl-scenery-menu').hidden,true);
  pressPicker(find('gl-scenery-pick')); assert.equal(menu.hidden,true,'opening the ground menu closes the city menu');
  pressPicker(badge); find('gl-scenery-city').fire('keydown',{key:'Escape'}); assert.equal(menu.hidden,true);
  const before=weather().length;
  badge.click(); item('city','reykjavik').click(); global.window.wsLayoutScheduler.flush();
  assert.equal(store['ws.gallery.sceneryCity.v1'],'reykjavik'); assert.equal(badge.textContent,'<js.pins.launch.scenery.city.reykjavik>'); assert.equal(menu.hidden,true);
  let last=weather().at(-1); assert.ok(weather().length>before,'a city choice re-sends the gallery weather');
  assert.equal(last.weather,'clear'); assert.equal(last.utcOffsetMin,0); assert.ok(last.sunriseHour>0 && last.sunriseHour<last.sunsetHour && last.sunsetHour<24);
  assert.deepEqual(host.find(e=>e.getAttribute('data-menu')==='weather').map(e=>e.getAttribute('data-weather')),['auto','clear','partly','cloudy','rain','snow','fog','storm'],'weather menu order');
  badge.click(); item('weather','partly').click(); global.window.wsLayoutScheduler.flush();
  assert.equal(store['ws.gallery.sceneryWeather.v1'],'partly'); assert.equal(weather().at(-1).weather,'partly_cloudy'); assert.equal(item('weather','partly').getAttribute('aria-checked'),'true');
  badge.click(); item('weather','storm').click(); global.window.wsLayoutScheduler.flush();
  assert.equal(store['ws.gallery.sceneryWeather.v1'],'storm'); assert.equal(badge.textContent,'<js.pins.launch.scenery.city.reykjavik> · <js.pins.launch.scenery.weather.storm>');
  assert.match(badge.getAttribute('aria-label'),/^<js\.pins\.launch\.scenery\.city\.pick>: /);
  last=weather().at(-1); assert.equal(last.weather,'thunderstorm'); assert.equal(item('weather','storm').getAttribute('aria-checked'),'true');
  badge.click(); item('season','summer').click(); global.window.wsLayoutScheduler.flush();
  assert.equal(store['ws.gallery.scenerySeason.v1'],'summer'); assert.equal(item('season','summer').getAttribute('aria-checked'),'true');
  assert.equal(badge.textContent,'<js.pins.launch.scenery.city.reykjavik> · <js.pins.launch.scenery.weather.storm> · <js.pins.launch.scenery.season.summer>');
  last=weather().at(-1); assert.equal(last.weather,'thunderstorm'); assert.equal(last.season,'summer');
  sends.length=0; resync(); global.window.wsLayoutScheduler.flush();
  assert.deepEqual(sends.map(s=>s[0]),['presentation','weather'],'a shell resync, as after a window resize, restores the slot and then its weather');
  assert.equal(weather().at(-1).weather,'thunderstorm'); assert.equal(weather().at(-1).season,'summer');
  // Another session frame stores a choice: this frame follows without a click.
  store['ws.gallery.sceneryGround.v1']='alps'; store['ws.gallery.scenerySeason.v1']='winter'; sends.length=0;
  for (const key of ['ws.gallery.sceneryGround.v1','ws.gallery.scenerySeason.v1']) for (const fn of global.window.listeners.storage) fn({key});
  global.window.wsLayoutScheduler.flush();
  assert.equal(sends.filter(s=>s[0]==='presentation').at(-1)[1].groundId,'alps'); assert.equal(weather().at(-1).season,'winter');
  assert.equal(item('ground','alps').getAttribute('aria-checked'),'true'); assert.equal(item('season','winter').getAttribute('aria-checked'),'true');
  badge.click(); item('season','summer').click(); global.window.wsLayoutScheduler.flush();
  badge.click(); item('city','here').click(); badge.click(); item('weather','auto').click(); global.window.wsLayoutScheduler.flush();
  assert.equal(badge.textContent,'<js.pins.launch.scenery.city.here> · <js.pins.launch.scenery.season.summer>','the season stays on the badge alone');
  last=weather().at(-1); assert.equal(last.season,'summer','a season-only choice still sends the season'); assert.ok(!('weather' in last) || last.weather!=='clear','season-only never forces clear');
  badge.click(); item('season','auto').click(); global.window.wsLayoutScheduler.flush();
  assert.equal(badge.textContent,'<js.pins.launch.scenery.city.here>');
  ui.destroy(); delete global.localStorage;
});

function pressPicker(target) {
  for (const fn of [...(global.document.listeners.pointerdown || [])]) fn({target});
  target.click();
}

test('framed pickers keep focus on the checked item and restore the trigger on Escape',()=>{
  const L=load(), host=new El('div'), root=new El('html');
  root.setAttribute('data-frame','1'); root.setAttribute('data-rid','r1');
  global.document.documentElement=root;
  host.className='gal-plus'; host.classList={contains:c=>c==='gal-plus'}; host.setAttribute('data-active','');
  for (const e of [global.window,global.document]) {
    e.listeners={}; e.addEventListener=El.prototype.addEventListener;
    e.removeEventListener=function(k,fn){this.listeners[k]=(this.listeners[k] || []).filter(x=>x!==fn);};
  }
  global.window.parent={}; global.localStorage={getItem:()=>null,setItem(){}};
  global.window.WsShellBridgeScenery={attach:()=>({send(){},drop(){}})};
  const ui=L.attach({host,t:T,icon:()=>''});
  const find=cls=>host.find(e=>e.className.split(' ').includes(cls))[0], item=(k,v)=>host.find(e=>e.getAttribute('data-'+k)===v)[0];
  find('gl-scenery-toggle').click(); global.window.wsLayoutScheduler.flush();
  pressPicker(find('gl-scenery-pick')); assert.equal(El.focused,item('ground','pasture'));
  pressPicker(find('gl-scenery-place')); assert.equal(El.focused,item('city','here'));
  find('gl-scenery-city').fire('keydown',{key:'Escape'}); assert.equal(El.focused,find('gl-scenery-place'));
  ui.destroy(); delete global.localStorage;
});

test('local ground picker reads the saved ground, opens by keyboard and remounts the shared renderer on change', async () => {
  const s = scenery(true, 'gyeonghoeru'); s.toggle(); await s.flush();
  const pick = s.find('gl-scenery-pick'), menu = s.find('gl-scenery-menu'), item = g => s.host.find(e => e.getAttribute('data-ground') === g)[0];
  assert.ok(s.reads.includes('ws.gallery.sceneryGround.v1'));
  assert.equal(s.mounts.length, 1); assert.equal(s.mounts[0].groundId, 'gyeonghoeru', 'a saved ground reaches the first mount');
  assert.equal(item('gyeonghoeru').getAttribute('aria-checked'), 'true');
  assert.equal(pick.getAttribute('aria-haspopup'), 'menu'); assert.equal(menu.getAttribute('role'), 'menu');
  assert.equal(pick.getAttribute('aria-controls'), menu.getAttribute('id'));
  pick.fire('click'); assert.equal(menu.hidden, false); assert.equal(El.focused, item('gyeonghoeru'), 'opening focuses the checked item');
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('alps'));
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('thaw'));
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('granada'));
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('namsan'));
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('alhambra'));
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('gwangalli'));
  global.document.activeElement = El.focused;
  s.find('gl-scenery-ground').fire('keydown', {key:'ArrowDown'}); assert.equal(El.focused, item('pasture'), 'ArrowDown wraps past the last ground');
  delete global.document.activeElement;
  s.find('gl-scenery-ground').fire('keydown', {key:'Escape'}); assert.equal(menu.hidden, true); assert.equal(El.focused, pick);
  assert.equal(pick.getAttribute('aria-expanded'), 'false');
  pick.fire('click'); item('pasture').fire('click'); await s.flush();
  assert.deepEqual(s.writes.at(-1), ['ws.gallery.sceneryGround.v1', 'pasture']); assert.equal(menu.hidden, true);
  assert.equal(s.mounts.length, 2); assert.equal(s.mounts[1].groundId, 'pasture'); assert.equal(s.counts()[1], 1, 'the old renderer is disposed once');
  assert.equal(s.mounts[1].host, s.mounts[0].host, 'the remount reuses the background host');
  s.ui.destroy();
});

test('the picker offers only registered grounds, default first, with labels taken from the translator', () => {
  const H = require('../assets/gal-launch-helpers.js');
  const {DEFAULT_GROUND_ID, defaultGroundRegistry} = require('../../../frontend/src/scenery/ground-registry.ts');
  assert.equal(H.SCENERY_GROUNDS[0], DEFAULT_GROUND_ID);
  assert.deepEqual(H.SCENERY_GROUNDS.filter(id => !defaultGroundRegistry.has(id)), []);
  load();
  const asked = [], picker = H.groundPicker(global.document, key => { asked.push(key); return T(key); }, 'labels', () => {});
  for (const id of H.SCENERY_GROUNDS) {
    const item = picker.el.find(e => e.getAttribute('data-ground') === id)[0];
    assert.equal(item.textContent, T('js.pins.launch.scenery.ground.' + id), id);
  }
  assert.ok(asked.includes('js.pins.launch.scenery.pick'));
});

test('a stored ground id that no longer exists reads as pasture without rewriting storage', t => {
  const H = require('../assets/gal-launch-helpers.js'), writes = [];
  const warn = t.mock.method(console, 'warn', () => {});
  global.localStorage = {getItem: () => 'meadow', setItem: (...v) => writes.push(v)};
  t.after(() => { delete global.localStorage; });
  assert.equal(H.groundPreference(), 'pasture');
  assert.deepEqual(writes, []);
  assert.equal(warn.mock.callCount(), 1);
  const message = warn.mock.calls[0].arguments.join(' ');
  assert.ok(message.includes('meadow') && message.includes('pasture'));
});

test('weather feed shares one flight, replays cache, invalidates and stops at zero subscribers', async () => {
  const vm = require('node:vm'), channels = [], events = new Map();
  let calls = 0, raw = {enabled:true,wmoCode:63};
  const doc = { documentElement: { hasAttribute: name => name === 'data-sysopen' } };
  const w = { document: doc, addEventListener:(k,f)=>events.set(k,f), removeEventListener:k=>events.delete(k),
    fetch:async()=>{ calls++; return {ok:true,json:async()=>raw}; },
    BroadcastChannel:class { constructor(name) { this.name=name; channels.push(this); } close() { this.closed=true; } } };
  const captureCode = fs.readFileSync(path.join(__dirname,'../assets/dashboard-frontend-capture.js'),'utf8');
  const capWin = { document: doc, addEventListener() {} };
  vm.runInNewContext(captureCode, {window:capWin, document:{addEventListener(){}}});
  w.wsIsLocalViewer = capWin.wsIsLocalViewer;
  const code = fs.readFileSync(path.join(__dirname,'../assets/dashboard-weather-feed.js'),'utf8');
  vm.runInNewContext(code, {window:w,Intl});
  const feed = w.WsWeatherFeed, left = [], right = [];
  await feed.refresh(); assert.equal(calls,0);
  const a = feed.subscribe(s=>left.push(s)), b = feed.subscribe(s=>right.push(s));
  await new Promise(setImmediate);
  assert.equal(calls,1); assert.equal(feed.subscriberCount(),2); assert.equal(left.at(-1),right.at(-1));
  const before = calls, c = feed.subscribe(()=>{}); assert.equal(calls,before);
  channels[0].onmessage(); await new Promise(setImmediate); assert.equal(calls,before+1);
  raw={enabled:false}; events.get('storage')({key:'ws.weather.config.changed.v1'});
  await new Promise(setImmediate); assert.equal(feed.getSnapshot().adapted,null);
  const disabledCalls = calls; const d = feed.subscribe(()=>{}); await new Promise(setImmediate); assert.equal(calls,disabledCalls);
  a(); b(); c(); d(); assert.equal(feed.subscriberCount(),0); assert.equal(events.size,0); assert.equal(channels[0].closed,true);
  await feed.refresh(); assert.equal(calls,disabledCalls); assert.equal(feed.getSnapshot(),null);
  const top = {WsWeatherFeed:feed}, frame = {top}; vm.runInNewContext(code,{window:frame}); assert.equal(frame.WsWeatherFeed,feed);
  vm.runInNewContext(code,{window:frame}); assert.equal(frame.WsWeatherFeed,feed);
  // HTTP non-ok and network errors emit a null/error fallback snapshot so subscribers reset stale weather.
  let mode = 'ok';
  w.fetch = async () => { calls++; if (mode === 'reject') throw new Error('offline'); return mode === 'http500' ? {ok:false} : {ok:true,json:async()=>({enabled:true,wmoCode:63})}; };
  const errs = []; const u = feed.subscribe(s=>errs.push(s)); await new Promise(setImmediate);
  assert.equal(errs.at(-1).adapted.wmoCode, 63);
  mode = 'http500'; await feed.refresh(); await new Promise(setImmediate);
  assert.equal(errs.at(-1).adapted, null); assert.equal(errs.at(-1).error, true); assert.equal(feed.getSnapshot(), null);
  mode = 'reject'; await feed.refresh(); await new Promise(setImmediate);
  assert.equal(errs.at(-1).adapted, null); assert.equal(errs.at(-1).error, true);
  u();
  feed._resetForTest();
});

test('weather feed skips /api/weather/state and listeners for non-local viewers', async () => {
  const vm = require('node:vm'), channels = [], events = new Map();
  let calls = 0;
  const doc = { documentElement: { hasAttribute: () => false } };
  const w = { document: doc, addEventListener:(k,f)=>events.set(k,f), removeEventListener:k=>events.delete(k),
    fetch:async()=>{ calls++; return {ok:true,json:async()=>({enabled:true,wmoCode:63})}; },
    BroadcastChannel:class { constructor(name) { this.name=name; channels.push(this); } close() { this.closed=true; } } };
  const captureCode = fs.readFileSync(path.join(__dirname,'../assets/dashboard-frontend-capture.js'),'utf8');
  const capWin = { document: doc, addEventListener() {} };
  vm.runInNewContext(captureCode, {window:capWin, document:{addEventListener(){}}});
  w.wsIsLocalViewer = capWin.wsIsLocalViewer;
  const code = fs.readFileSync(path.join(__dirname,'../assets/dashboard-weather-feed.js'),'utf8');
  vm.runInNewContext(code, {window:w,Intl});
  const feed = w.WsWeatherFeed, seen = [];
  const off = feed.subscribe(s => seen.push(s));
  await new Promise(setImmediate);
  await feed.refresh();
  assert.equal(calls, 0);
  assert.equal(channels.length, 0);
  assert.equal(events.size, 0);
  assert.deepEqual(seen, []);
  off();
  feed._resetForTest();
});

test('scenery scheduler coalesces reads, caches clips, invalidates and cancels on teardown', async () => {
  const phases = [], presentations = [];
  const s = scenery(true, null, null, w => {
    w.WsSceneryManager = {create: () => ({setPresentation: p => {
      phases.push(w.wsLayoutScheduler.phase()); presentations.push(p);
    }, unregister() {}, dispose() {}})};
  });
  let styles = 0, bounds = 0, frames = 0;
  const w = global.window, d = global.document, scheduler = w.wsLayoutScheduler;
  const ancestor = new El('section');
  s.host.parentElement = ancestor;
  w.getComputedStyle = () => { assert.equal(scheduler.phase(), 'read'); styles++; return {overflowX:'hidden', overflowY:'auto'}; };
  ancestor.getBoundingClientRect = s.host.getBoundingClientRect = () => {
    assert.equal(scheduler.phase(), 'read'); bounds++; return {left:10, top:20, right:310, bottom:220, width:300, height:200};
  };
  const raf = w.requestAnimationFrame;
  w.requestAnimationFrame = fn => {frames++; return raf(fn);};
  w.manualFrames = true;
  d.fire('scroll'); assert.equal(frames, 0); assert.equal(bounds, 0);
  s.toggle(); scheduler.flush();
  assert.equal(styles, 1); assert.equal(bounds, 2); assert.deepEqual(phases, ['write']);
  const before = frames;
  d.fire('scroll'); d.fire('scroll'); d.fire('scroll');
  assert.equal(bounds, 2, 'listeners read no geometry'); assert.equal(frames, before + 1);
  scheduler.flush(); assert.equal(styles, 1); assert.equal(bounds, 4);
  w.fire('resize'); scheduler.flush(); assert.equal(styles, 2);
  s.observers[0].fn([]); scheduler.flush(); assert.equal(styles, 3, 'DOM/layout mutation invalidates clips');
  s.host.removeAttribute('data-active'); s.observers[0].fn([]); scheduler.flush();
  const inactive = [styles,bounds,frames]; d.fire('scroll'); scheduler.flush();
  assert.deepEqual([styles,bounds,frames], inactive, 'inactive scroll does no queries or frame acquisition');
  s.host.setAttribute('data-active',''); s.observers[0].fn([]); scheduler.flush();
  d.fire('scroll'); const atDrop = bounds; s.ui.destroy(); scheduler.flush();
  assert.equal(bounds, atDrop); assert.equal(presentations.at(-1).visible, true);
  assert.equal(scheduler.violations.length, 0);
});

test('a queued scenery pointer sample cannot follow pointerleave or window blur', async () => {
  const pointers = [];
  const s = scenery(true, null, null, w => {
    w.WsSceneryManager = {create: () => ({setPresentation() {}, setPointer: (x, y) => pointers.push([x, y]), unregister() {}, dispose() {}})};
  });
  const w = global.window, scheduler = w.wsLayoutScheduler;
  s.host.getBoundingClientRect = () => ({left:0, top:0, right:200, bottom:100, width:200, height:100});
  s.toggle(); scheduler.flush();
  w.manualFrames = true;
  for (const end of [() => s.host.fire('pointerleave'), () => w.fire('blur')]) {
    pointers.length = 0;
    s.host.fire('pointermove', {clientX:150, clientY:25});
    assert.deepEqual(pointers, [], 'moves wait for the scheduler');
    end();
    scheduler.flush(); scheduler.flush();
    assert.deepEqual(pointers, [[null, null]], 'leave stays the final pointer update');
  }
  pointers.length = 0;
  s.host.fire('pointermove', {clientX:150, clientY:25});
  scheduler.flush(); scheduler.flush();
  assert.deepEqual(pointers, [[0.5, 0.5]], 'a move after leave publishes again');
  w.manualFrames = false;
  s.ui.destroy(); scheduler.flush();
  assert.equal(scheduler.violations.length, 0);
});

test('suspended scenery detaches every producer and wakes with one remeasure', async () => {
  const presentations = [], ros = [];
  const s = scenery(true, null, null, w => {
    w.WsSceneryManager = {create: () => ({setPresentation: p => presentations.push(p), unregister() {}, dispose() {}})};
    w.ResizeObserver = class {
      constructor(fn) { this.fn = fn; this.targets = []; ros.push(this); }
      observe(e) { this.targets.push(e); } unobserve(e) { this.targets = this.targets.filter(x => x !== e); }
      disconnect() { this.targets = []; }
    };
  });
  const w = global.window, d = global.document, scheduler = w.wsLayoutScheduler;
  let bounds = 0, frames = 0;
  w.getComputedStyle = () => ({overflowX:'visible', overflowY:'visible'});
  s.host.getBoundingClientRect = () => { bounds++; return {left:0, top:0, right:300, bottom:200, width:300, height:200}; };
  const raf = w.requestAnimationFrame;
  w.requestAnimationFrame = fn => { frames++; return raf(fn); };
  const lease = () => w.wsActivityLease.snapshot().owners['gal-launch'];
  const producers = () => [[d,'scroll'],[d,'transitionend'],[d,'transitioncancel'],[w,'resize'],[s.host,'click'],[s.host,'pointermove']]
    .reduce((n, [el, k]) => n + (el.listeners[k] || []).length, 0);
  s.toggle(); scheduler.flush();
  const [gate, geometry] = s.observers, io = s.observers.find(o => o instanceof w.IntersectionObserver), ro = ros[0];
  assert.equal(lease().activeLeases, 1);
  assert.equal(lease().listeners, 6); assert.equal(producers(), 6);
  assert.equal(lease().observers, 2, 'geometry MutationObserver plus the host/bar ResizeObserver');
  assert.ok(geometry.targets.length > 0); assert.equal(ro.targets.length, 2);
  const perMeasure = bounds; assert.ok(perMeasure > 0);
  assert.equal(presentations.at(-1).visible, true);
  const causes = [
    ['document hidden', () => { d.hidden = true; d.fire('visibilitychange'); }, () => { d.hidden = false; d.fire('visibilitychange'); }],
    ['launcher inactive', () => { s.host.removeAttribute('data-active'); gate.fn([]); }, () => { s.host.setAttribute('data-active', ''); gate.fn([]); }],
    ['off-screen', () => io.fn([{target:s.host, isIntersecting:false}]), () => io.fn([{target:s.host, isIntersecting:true}])],
  ];
  for (const [name, hide, show] of causes) {
    w.manualFrames = false;
    hide(); scheduler.flush();
    const held = lease(); assert.deepEqual([held.activeLeases, held.listeners, held.observers, held.timers, held.raf], [0,0,0,0,0], name + ': lease holds no resources');
    assert.equal(producers(), 0, name + ': scroll/resize/transition/pointer producers detached');
    assert.equal(geometry.targets.length, 0, name + ': geometry MutationObserver detached');
    assert.equal(ro.targets.length, 0, name + ': ResizeObserver detached');
    assert.equal(presentations.at(-1).visible, false, name + ': portal publishes hidden once');
    assert.ok(gate.targets.length > 0 && io.targets.length > 0, name + ': wake signals stay observed');
    assert.ok(d.listeners.visibilitychange.length > 0 && d.listeners['ws-page-visibility'].length > 0, name + ': visibility wake signals stay attached');
    w.manualFrames = true;
    const idle = [bounds, frames, presentations.length];
    for (let i = 0; i < 3; i++) d.fire('scroll');
    w.fire('resize'); s.host.fire('pointermove', {clientX:1, clientY:1});
    assert.deepEqual([bounds, frames, presentations.length], idle, name + ': producers run no reads, frames or writes');
    w.manualFrames = false;
    const before = [bounds, presentations.length];
    show(); scheduler.flush();
    assert.equal(bounds - before[0], perMeasure, name + ': wake remeasures exactly once');
    assert.equal(presentations.length - before[1], 1); assert.equal(presentations.at(-1).visible, true);
    assert.equal(lease().activeLeases, 1); assert.equal(producers(), 6); assert.equal(ro.targets.length, 2);
  }
  s.toggle(); scheduler.flush();
  assert.equal(lease(), undefined, 'scenery off disposes the lease');
  assert.ok(Object.values(d.listeners).every(a => !a.length), 'scenery off keeps no wake signals either');
  assert.ok(s.observers.every(o => !o.targets.length)); assert.equal(ro.targets.length, 0);
  s.ui.destroy(); scheduler.flush();
  assert.equal(scheduler.violations.length, 0);
});
