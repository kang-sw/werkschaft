const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assets = path.join(__dirname, '../../wswhiteboard/assets');
function fixture() {
  const listeners = {}, documentListeners = {};
  class Node {
    constructor(tag) {
      this.tagName = tag; this.children = []; this.attrs = {}; this.handlers = {}; this.style = {};
      this.style.setProperty = (k, v) => { this.style[k] = v; };
      this.classes = new Set();
      this.classList = { add: k => this.classes.add(k), remove: k => this.classes.delete(k), toggle: (k, on) => on ? this.classes.add(k) : this.classes.delete(k) };
      this.isConnected = true; this.messages = [];
      this.contentWindow = { postMessage: m => this.messages.push(m) };
    }
    setAttribute(k, v) { this.attrs[k] = v; }
    getAttribute(k) { return this.attrs[k] ?? null; }
    hasAttribute(k) { return k in this.attrs; }
    appendChild(n) { this.children.push(n); n.parentNode = this; }
    remove() { this.parentNode.children = this.parentNode.children.filter(n => n !== this); }
    addEventListener(k, fn) { this.handlers[k] = fn; }
    closest() { return null; }
    focus() { doc.activeElement = this; }
  }
  const source = new Node('iframe');
  source.setAttribute('srcdoc', 'diagram'); source.setAttribute('sandbox', 'allow-scripts'); source.setAttribute('data-doc-key', 'key');
  const doc = { body: new Node('body'), documentElement: new Node('html'), createElement: tag => new Node(tag),
    querySelectorAll: () => [source], dispatchEvent() {}, addEventListener: (k, fn) => { documentListeners[k] = fn; } };
  doc.body.appendChild(source);
  const win = { innerWidth: 1600, addEventListener: (k, fn) => { listeners[k] = fn; } };
  vm.runInNewContext(fs.readFileSync(path.join(assets, 'viewer.js'), 'utf8'), {
    document: doc, window: win, Event: class {}, MutationObserver: class { observe() {} disconnect() {} }
  });
  function open() {
    listeners.message({ source: source.contentWindow, data: { wbDoc: 'diagram-open', docKey: 'key', requestId: 1, snapshot: { diagramIndex: 0 } } });
    const overlay = doc.body.children.at(-1), sheet = overlay.children[0], bar = sheet.children[0], frame = sheet.children[1];
    frame.handlers.load();
    return { overlay, sheet, bar, frame, width: bar.children[1], exit: bar.children[2] };
  }
  return { open, win, listeners, documentListeners, doc, source };
}
test('diagram sheet sizing, threshold, toggle, refit and reopen reset', () => {
  const f = fixture(); let m = f.open();
  assert.equal(m.sheet.className, 'wsv-fullscreen-sheet');
  assert.equal(m.sheet.style['--sheet-inset'], '160px');
  assert.equal(m.width.hidden, false); assert.equal(m.width.getAttribute('aria-pressed'), 'false');
  // This fixture has no dashboard sprite: all icon geometry must ship in the button.
  assert.doesNotMatch(m.width.innerHTML, /<use|#l-/);
  for (const attribute of ['viewBox="0 0 24 24"', 'fill="none"', 'stroke="currentColor"',
    'stroke-width="1.8"', 'stroke-linecap="round"', 'stroke-linejoin="round"', 'aria-hidden="true"']) {
    assert(m.width.innerHTML.includes(attribute), attribute);
  }
  for (const geometry of ['M15 3h6v6', 'm21 3-7 7', 'm3 21 7-7', 'M9 21H3v-6']) {
    assert(m.width.innerHTML.includes('<path d="' + geometry + '"/>'), geometry);
  }
  for (const width of [1312, 1313, 900, 2000]) {
    f.win.innerWidth = width; f.listeners.resize();
    assert.equal(m.width.hidden, width <= 1312);
    assert.equal(m.frame.messages.at(-1).wbDoc, 'diagram-refit');
  }
  m.width.handlers.click();
  assert.equal(m.width.getAttribute('aria-pressed'), 'true');
  assert(m.sheet.classes.has('wsv-fullscreen-extended'));
  assert.equal(m.sheet.style['--sheet-inset'], '16px');
  assert.equal(m.frame.messages.at(-1).wbDoc, 'diagram-refit');
  m.width.handlers.click();
  assert.equal(m.width.getAttribute('aria-pressed'), 'false');
  assert(!m.sheet.classes.has('wsv-fullscreen-extended'));
  m.width.handlers.click(); m.exit.handlers.click(); m = f.open();
  assert.equal(m.width.getAttribute('aria-pressed'), 'false');
  assert(!m.sheet.classes.has('wsv-fullscreen-extended'));
});
test('inside clicks remain open; scrim, Escape and close restore focus', () => {
  const f = fixture(); let m = f.open();
  for (const target of [m.sheet, m.bar, m.frame, m.width]) {
    m.overlay.handlers.click({ target }); assert(f.doc.body.children.includes(m.overlay));
  }
  m.overlay.handlers.click({ target: m.overlay });
  assert(!f.doc.body.children.includes(m.overlay)); assert.equal(f.doc.activeElement, f.source);
  m = f.open();
  f.documentListeners.keydown({ key: 'Escape', preventDefault() {}, stopPropagation() {} });
  assert(!f.doc.body.children.includes(m.overlay)); assert.equal(f.doc.activeElement, f.source);
  m = f.open(); m.exit.handlers.click(); assert(!f.doc.body.children.includes(m.overlay));
});
test('sheet CSS geometry and sandbox refit use existing camera fit', () => {
  const css = fs.readFileSync(path.join(assets, 'page-sticky.css'), 'utf8');
  assert.match(css, /padding: 52px 16px 12px/); assert.match(css, /background: var\(--scrim\)/);
  assert.match(css, /max-width: 1280px/); assert.match(css, /wsv-fullscreen-extended \{ max-width: none/);
  assert.match(css, /@media \(max-width: 640px\).*padding: 46px 8px 8px/);
  const frame = fs.readFileSync(path.join(assets, 'doc-frame.js'), 'utf8');
  const branch = frame.match(/else if \(e.data.wbDoc === "diagram-refit"[\s\S]*?\n    }/)[0];
  let fitted = 0;
  vm.runInNewContext(branch.replace(/^else /, ''), { e: { data: { wbDoc: 'diagram-refit' } }, focusedDiagram: true,
    d: { querySelector: sel => { assert.equal(sel, '.wsv-focused-diagram [data-cam="fit"]'); return { click: () => fitted++ }; } } });
  assert.equal(fitted, 1);
});
