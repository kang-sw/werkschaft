const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, 'assets/dashboard-frames.js'), 'utf8');

test('mockup documents suspend outside viewport, on collapse and on page hide, then resume', () => {
  let callback, mutation;
  const listeners = {}, mounted = [], removed = [], observed = [];
  const parent = { nodeType: 1, hidden: false, getAttribute: () => null };
  const frame = { tagName: 'IFRAME', isConnected: true, parentNode: parent };
  const placeholder = { ...frame, tagName: 'DIV' };
  let nodes = [frame];
  const context = {
    root: {}, shHidden: false,
    doc: { hidden: false, addEventListener: (name, cb) => { listeners[name] = cb; } },
    window: {
      IntersectionObserver: function(cb) { callback = cb; this.observe = f => observed.push(f); },
      MutationObserver: function(cb) { mutation = cb; this.observe = () => {}; },
    },
    q: () => nodes,
    frameNear: () => true,
    unmountFrame: f => removed.push(f),
    mountFrame: f => mounted.push(f),
  };
  vm.runInNewContext(source.slice(0, source.indexOf('  // mountFrame replaces')), context);
  callback([{ target: frame, isIntersecting: false }]);
  assert.deepEqual(removed, [frame]);
  nodes = [placeholder];
  callback([{ target: placeholder, isIntersecting: true }]);
  assert.deepEqual(mounted, [placeholder]);
  nodes = [frame];
  parent.hidden = true;
  mutation();
  assert.equal(removed.length, 2);
  parent.hidden = false;
  context.doc.hidden = true;
  listeners.visibilitychange();
  assert.equal(removed.length, 3);
  nodes = [placeholder];
  listeners.visibilitychange();
  assert.equal(mounted.length, 1);
  context.doc.hidden = false;
  listeners.visibilitychange();
  assert.equal(mounted.length, 2);
  context.shHidden = true;
  callback([{ target: placeholder, isIntersecting: true }]);
  assert.equal(mounted.length, 2, 'hidden shell cannot mount');
  context.shHidden = false;
  placeholder.wbMockupVisible = false;
  mutation();
  assert.equal(mounted.length, 2, 'overscan sync must not remount an IO-suspended placeholder');
  placeholder.isConnected = false;
  callback([{ target: placeholder, isIntersecting: true }]);
  assert.equal(mounted.length, 2, 'stale observer entries cannot mount detached placeholders');
});

test('hidden history spinner and HUD pseudo-elements have effective pause selectors', () => {
  const css = fs.readFileSync(path.join(__dirname, '../wswhiteboard/assets/page-stream.css'), 'utf8');
  assert.match(css, /\.wb-history-placeholder\[hidden\] > \.wb-history-spin\s*\{ animation-play-state: paused/);
  assert.match(css, /:is\([^)]*data-wb-offwindow[^)]*\) \.history-gap[^\n]*::after/);
  assert.doesNotMatch(css, /:is\([^)]*::(?:before|after)/);
  const hud = fs.readFileSync(path.join(__dirname, 'assets/dashboard-composer.css'), 'utf8');
  assert.match(hud, /:is\(:root\[data-animation-paused\][^)]*\) \*::before/);
  assert.match(hud, /:is\(:root\[data-animation-paused\][^)]*\) \*::after/);
});

test('suspension destroys author runtime and remount preserves source, sandbox and height', () => {
  let current, serial = 0;
  const parent = { replaceChild(next) { current = next; next.parentNode = parent; } };
  function node(tag) {
    const attrs = new Map();
    return { tagName: tag.toUpperCase(), style: {}, contentWindow: tag === 'iframe' ? { runtime: ++serial } : null,
      get attributes() { return [...attrs].map(([name, value]) => ({ name, value })); },
      setAttribute(k, v) { attrs.set(k, v); },
      getAttribute(k) { return attrs.get(k) ?? null; },
      hasAttribute(k) { return attrs.has(k); },
    };
  }
  const frame = node('iframe');
  frame.parentNode = parent;
  frame.wbMockupVisible = false;
  frame.setAttribute('data-mockup-src', '/snapshot/index.html');
  frame.setAttribute('sandbox', 'allow-scripts');
  frame.setAttribute('style', 'height:400px');
  const ctx = {
    window: {}, doc: { hidden: false, createElement: node }, shHidden: false,
    mockupObserver: { unobserve() {} }, trackMockup() {}, frameWins: new Map(),
    frameSizes: new Map(), convoFrame: () => false, convoFrameSwap() {},
  };
  vm.createContext(ctx);
  const mount = source.slice(source.indexOf('  function mountFrame('), source.indexOf('  function mountFrames('));
  const unmount = source.slice(source.indexOf('  function unmountFrame('), source.indexOf("  // The board's scrollers"));
  vm.runInContext(mount + unmount, ctx);
  const placeholder = ctx.unmountFrame(frame);
  assert.equal(current.tagName, 'DIV');
  assert.equal(placeholder.getAttribute('style'), 'height:400px');
  assert.equal(placeholder.getAttribute('data-sandbox'), 'allow-scripts');
  assert.equal(ctx.mountFrame(placeholder), placeholder, 'overscan does not restart offscreen runtime');
  placeholder.wbMockupVisible = true;
  const resumed = ctx.mountFrame(placeholder);
  assert.equal(current, resumed);
  assert.equal(resumed.getAttribute('src'), '/snapshot/index.html');
  assert.equal(resumed.getAttribute('sandbox'), 'allow-scripts');
  assert.notEqual(resumed.contentWindow, frame.contentWindow, 'author runtime starts in a fresh document');
});
