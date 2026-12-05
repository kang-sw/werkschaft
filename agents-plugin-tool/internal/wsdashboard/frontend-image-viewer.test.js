const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(require('node:path').join(__dirname, '../wswhiteboard/assets/viewer.js'), 'utf8');
function fixture(throws = false) {
  const timers = new Map(), listeners = {}, children = [], posted = [];
  function node() { return { style: {}, children: [], hidden: true, classList: { add() {}, remove() {} }, setAttribute() {}, removeAttribute() {}, addEventListener() {}, focus() {}, appendChild(el) { this.children.push(el); el.parentNode = this; }, contains() { return false; } }; }
  const body = node(); body.children = children;
  const document = { body, activeElement: null, documentElement: node(), createElement: node, querySelectorAll: () => [], addEventListener() {} };
  const parent = { postMessage(m) { if (throws) throw new Error('SecurityError'); posted.push(m); } };
  const window = { parent, addEventListener(k, cb) { listeners[k] = cb; } };
  vm.runInNewContext(source, { window, document, URL, location: { href: 'http://viewer.test/chat', origin: 'http://viewer.test' }, setTimeout(cb) { const id = timers.size + 1; timers.set(id, cb); return id; }, clearTimeout(id) { timers.delete(id); } });
  return { window, parent, posted, children, timers, message: data => listeners.message(data), expire() { for (const cb of [...timers.values()]) cb(); } };
}
test('unbridged iframe falls back locally, including postMessage SecurityError', () => {
  for (const throws of [false, true]) {
    const f = fixture(throws);
    assert.equal(f.window.WsWhiteboardViewer.open({ src: '/image.png' }), true);
    f.expire();
    assert.equal(f.children.at(-1).className, 'wbv');
    assert.equal(f.children.at(-1).hidden, false);
  }
});
test('only matching same-origin parent acknowledgement suppresses local fallback', () => {
  for (const valid of [false, true]) {
    const f = fixture(); f.window.WsWhiteboardViewer.open({ src: '/image.png' });
    const data = { wsImageViewer: 'ack', requestId: f.posted[0].requestId };
    f.message({ origin: valid ? 'http://viewer.test' : 'https://evil.test', source: f.parent, data });
    f.expire(); assert.equal(f.children.length, valid ? 0 : 1);
  }
});
