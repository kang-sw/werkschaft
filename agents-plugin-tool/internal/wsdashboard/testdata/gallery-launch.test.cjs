// Quick-launch cards on the empty pinned page (assets/gal-launch.js): gating
// by each kind's ready(), the canonical flow each card runs and the pin of its
// card, the web card's inline form, and busy/error handling.
// Run: node --test testdata/gallery-launch.test.cjs (from internal/wsdashboard)
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

class El {
  constructor(tag) {
    this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.listeners = {};
    this.className = ''; this.hidden = false; this.disabled = false; this.value = ''; this.textContent = '';
    this.innerHTML = '';
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  removeAttribute(k) { delete this.attrs[k]; }
  hasAttribute(k) { return k in this.attrs; }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  appendChild(c) { this.children.push(c); return c; }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
  focus() { El.focused = this; }
  fire(t, e = {}) { (this.listeners[t] || []).forEach(fn => fn(Object.assign({ preventDefault() {}, stopPropagation() {} }, e))); }
  find(pred, out = []) { if (pred(this)) out.push(this); this.children.forEach(c => c.find(pred, out)); return out; }
}

function load() {
  global.document = { createElement: t => new El(t), querySelector: sel => (global.document.mounted || []).includes(sel) ? new El('button') : null };
  global.window = {};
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
  return { L, host, ui, pinned, toasts, log, card: id => ui.cards.find(c => c.attrs['data-launch'] === id) };
}

test('cards show only for ready kinds and the hint stays', () => {
  const s = setup({ term: true, files: false, web: false });
  assert.deepEqual(s.ui.cards.map(c => [c.attrs['data-launch'], c.hidden]), [['term', false], ['files', true], ['web', true]]);
  assert.equal(s.host.hasAttribute('data-launch'), true);
  const drop = s.host.find(e => e.className === 'gl-drop')[0], hint = s.host.find(e => e.className === 'gl-hint')[0];
  assert.equal(drop.textContent, T('js.pins.drop'));
  assert.equal(hint.textContent, T('js.pins.launch.hint'));
});

test('no ready kind: no dead buttons, launch marker off, drop text kept', () => {
  const s = setup({ term: false, files: false, web: false });
  assert.ok(s.ui.cards.every(c => c.hidden), 'every card hidden');
  assert.equal(s.host.find(e => e.className === 'gl-cards')[0].hidden, true);
  assert.equal(s.host.hasAttribute('data-launch'), false);
  assert.equal(s.host.find(e => e.className === 'gl-drop')[0].textContent, T('js.pins.drop'));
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
  assert.equal(fs.readFileSync(path.join(root, 'terminal.js'), 'utf8').includes('WsGalLaunch'), false, 'terminal.js stays untouched');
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
  assert.match(css, /\.gal-plus\.drop\[data-launch\] \.gl-drop \{ display: block; \}/, 'the drop line returns during a drag');
  assert.match(css, /var\(--wb-card\)/);
  assert.match(css, /focus-visible/);
});
