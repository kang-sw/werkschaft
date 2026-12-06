const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(require('node:path').join(__dirname, '../wswhiteboard/assets/viewer.js'), 'utf8');
function fixture(throws = false, opts = {}) {
  const timers = new Map(), listeners = {}, docListeners = {}, children = [], posted = [], created = [];
  let stageSize = { w: opts.width ?? 1000, h: opts.height ?? 800 };
  function node(tag) {
    const ev = {};
    const el = {
      tagName: tag, style: {}, children: [], hidden: true,
      classList: { set: new Set(), add(c) { this.set.add(c); }, remove(c) { this.set.delete(c); } },
      setAttribute() {}, removeAttribute() {},
      addEventListener(k, cb) { (ev[k] ??= []).push(cb); },
      dispatch(k, e = {}) { for (const cb of ev[k] || []) cb(e); },
      setPointerCapture() {}, releasePointerCapture() {},
      getBoundingClientRect() { return { left: 0, top: 0, width: this.clientWidth, height: this.clientHeight }; },
      focus() {},
      appendChild(c) { this.children.push(c); c.parentNode = this; },
      querySelectorAll: () => [],
      contains() { return false; },
      get clientWidth() { return this.className === 'wbv-stage' ? stageSize.w : 0; },
      get clientHeight() { return this.className === 'wbv-stage' ? stageSize.h : 0; },
    };
    created.push(el);
    return el;
  }
  const body = node('body'); body.children = children;
  const document = {
    body, activeElement: null, documentElement: node('html'),
    createElement: node, querySelectorAll: () => [],
    addEventListener(k, cb) { (docListeners[k] ??= []).push(cb); },
  };
  const parent = opts.standalone ? null : { postMessage(m) { if (throws) throw new Error('SecurityError'); posted.push(m); } };
  const window = { parent, addEventListener(k, cb) { (listeners[k] ??= []).push(cb); } };
  window.parent = parent || window;
  vm.runInNewContext(source, { window, document, URL, location: { href: 'http://viewer.test/chat', origin: 'http://viewer.test' }, setTimeout(cb) { const id = timers.size + 1; timers.set(id, cb); return id; }, clearTimeout(id) { timers.delete(id); } });
  const dispatchAll = (map, k, e) => { for (const cb of map[k] || []) cb(e); };
  return {
    window, parent: window.parent, posted, children, timers, created,
    setStageSize(w, h) { stageSize = { w, h }; },
    message: data => dispatchAll(listeners, 'message', data),
    resize: () => dispatchAll(listeners, 'resize', {}),
    keydown: key => dispatchAll(docListeners, 'keydown', { key, preventDefault() {}, stopPropagation() {} }),
    expire() { for (const cb of [...timers.values()]) cb(); },
  };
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
test('viewer centers at fit, allows 50% overscroll pan at fit and zoomed scales, and recenters on reset/resize', () => {
  const f = fixture(false, { standalone: true, width: 1000, height: 800 });
  assert.equal(f.window.WsWhiteboardViewer.open({ src: 'http://viewer.test/img.png' }), true);
  const stage = f.created.find(el => el.className === 'wbv-stage');
  const content = f.created.find(el => el.className === 'wbv-content');
  const pct = f.created.find(el => el.className === 'wbv-pct');
  content.naturalWidth = 400; content.naturalHeight = 200;
  content.onload();
  assert.equal(pct.textContent, '100%');
  assert.equal(content.style.width, '400px');
  assert.equal(content.style.height, '200px');
  assert.equal(content.style.transform, 'translate(300px,300px)');

  const drag = (x0, y0, x1, y1) => {
    stage.dispatch('pointerdown', { pointerId: 1, pointerType: 'mouse', button: 0, clientX: x0, clientY: y0 });
    stage.dispatch('pointermove', { pointerId: 1, clientX: x1, clientY: y1 });
    stage.dispatch('pointerup', { pointerId: 1 });
  };
  // Fit scale (400x200 in 1000x800): margin = 0.5 * rendered => x in [100, 500], y in [200, 400].
  drag(500, 400, 650, 320);
  assert.equal(content.style.transform, 'translate(450px,220px)');
  drag(500, 400, 900, 100);
  assert.equal(content.style.transform, 'translate(500px,200px)');
  drag(500, 400, -400, 900);
  assert.equal(content.style.transform, 'translate(100px,400px)');

  f.keydown('ArrowLeft');
  assert.equal(content.style.transform, 'translate(160px,400px)');
  f.keydown('0');
  assert.equal(content.style.transform, 'translate(300px,300px)');

  // Zoom above viewport width: 1.25^6 ~= 3.8147 -> 400*s > 1000, 200*s < 800.
  for (let i = 0; i < 6; i++) f.keydown('+');
  const s = Math.pow(1.25, 6), cw = 400 * s, ch = 200 * s;
  const cx = (1000 - cw) / 2, cy = (800 - ch) / 2;
  const lx = (cw - 1000) / 2 + 0.5 * 1000;
  const ly = 0.5 * ch;
  drag(500, 400, 5000, -5000);
  assert.equal(content.style.transform, `translate(${cx + lx}px,${cy - ly}px)`);
  drag(500, 400, -5000, 5000);
  assert.equal(content.style.transform, `translate(${cx - lx}px,${cy + ly}px)`);

  f.keydown('0');
  f.setStageSize(1200, 600);
  f.resize();
  assert.equal(content.style.transform, 'translate(400px,200px)');
});
