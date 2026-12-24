const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const source = fs.readFileSync(path.join(__dirname, 'assets/dashboard-frames.js'), 'utf8');

test('mockup documents suspend outside viewport, on collapse and on page hide, then resume', () => {
  let callback, mutation;
  const pending = [];
  const listeners = {}, mounted = [], removed = [], observed = [];
  const parent = { nodeType: 1, hidden: false, getAttribute: () => null };
  const frame = { tagName: 'IFRAME', isConnected: true, parentNode: parent, hasAttribute: name => name === 'data-mockup-src' };
  const classFrame = { tagName: 'IFRAME', className: 'doc-frame mockup-frame', isConnected: true, parentNode: parent };
  const placeholder = { ...frame, tagName: 'DIV' };
  let nodes = [classFrame];
  const context = {
    requestAnimationFrame: fn => { pending.push(fn); },
    root: {}, shHidden: false,
    doc: { hidden: false, addEventListener: (name, cb) => { listeners[name] = cb; } },
    window: {
      IntersectionObserver: function(cb) { callback = cb; this.observe = f => observed.push(f); this.unobserve = () => {}; },
      MutationObserver: function(cb) { mutation = cb; this.observe = () => {}; },
    },
    q: selector => nodes.filter(n => (n.className || '').includes('mockup-frame') ? selector.includes('mockup-frame') : selector.includes('[data-mockup-src]') && n.hasAttribute && n.hasAttribute('data-mockup-src')),
    frameNear: () => true, frameCapVisible() {},
    unmountFrame: f => removed.push(f),
    mountFrame: f => mounted.push(f),
  };
  vm.runInNewContext(source.slice(0, source.indexOf('  // mountFrame replaces')), context);
  assert.deepEqual(observed, [classFrame], 'initial class-only mockup is observed');
  callback([{ target: frame, isIntersecting: false }]);
  assert.deepEqual(removed, [frame]);
  nodes = [placeholder];
  callback([{ target: placeholder, isIntersecting: true }]);
  assert.deepEqual(mounted, [placeholder]);
  nodes = [frame];
  parent.hidden = true;
  mutation([{ type: "attributes" }]);
  mutation([{ type: "attributes" }]);
  assert.equal(pending.length, 1, "burst mutations queue one synchronization");
  assert.equal(removed.length, 1, "mutation callback performs no synchronous sync");
  pending.splice(0).forEach(fn => fn());
  assert.equal(removed.length, 2);
  parent.hidden = false;
  context.doc.hidden = true;
  listeners.visibilitychange();
  assert.equal(removed.length, 3);
  nodes = [classFrame];
  listeners.visibilitychange();
  assert.deepEqual(removed.slice(-1), [classFrame], 'bulk suspension includes class-only mockups');
  const heldNext = { ...classFrame, wbNext: true };
  const heldOut = { ...classFrame, wbOut: true };
  nodes = [heldNext, heldOut];
  const beforeHeld = removed.length;
  listeners.visibilitychange();
  callback([
    { target: heldNext, isIntersecting: false },
    { target: heldOut, isIntersecting: false },
  ]);
  assert.equal(removed.length, beforeHeld, 'visibility and IO suspension preserve held replacements');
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
  mutation([{ type: "attributes" }]);
  pending.splice(0).forEach(fn => fn());
  assert.equal(mounted.length, 2, 'overscan sync must not remount an IO-suspended placeholder');
  placeholder.isConnected = false;
  callback([{ target: placeholder, isIntersecting: true }]);
  assert.equal(mounted.length, 2, 'stale observer entries cannot mount detached placeholders');
});

test('hidden history spinner and HUD pseudo-elements have effective pause selectors', () => {
  const css = readAssetSource('wswhiteboard', 'page-stream.css');
  assert.match(css, /\.wb-history-placeholder\[hidden\] > \.wb-history-spin\s*\{ animation-play-state: paused/);
  assert.match(css, /:is\([^)]*data-wb-offwindow[^)]*\) \.history-gap[^\n]*::after/);
  assert.doesNotMatch(css, /:is\([^)]*::(?:before|after)/);
  const hud = fs.readFileSync(path.join(__dirname, 'assets/dashboard-composer.css'), 'utf8');
  assert.match(hud, /:is\(:root\[data-animation-paused\][^)]*\) \*::before/);
  assert.match(hud, /:is\(:root\[data-animation-paused\][^)]*\) \*::after/);
});

test('page-hide mockup suspension preserves only in-flight replacement frames', () => {
  const begin = source.indexOf('  function pauseDocFrames');
  const end = source.indexOf('  function wakeFrames', begin);
  const unmounted = [], revealed = [];
  const regular = { tagName: 'IFRAME', className: 'doc-frame mockup-frame' };
  const next = { tagName: 'IFRAME', className: 'doc-frame mockup-frame', wbNext: true };
  const out = { tagName: 'IFRAME', className: 'doc-frame mockup-frame', wbOut: true };
  const nodes = [regular, next, out];
  const context = {
    q: selector => selector.includes('iframe.doc-frame')
      ? nodes.filter(f => !selector.includes('[data-srcdoc]'))
      : [],
    unmountFrame: f => unmounted.push(f),
    syncMockupFrames: () => {},
    clearTimeout: () => {},
    mountTimer: 0, mountList: [], mountTask: false, mountGen: 0,
    frameSizeFrame: 0, cancelAnimationFrame: () => {},
    frameReveal: f => revealed.push(f),
    frameSizes: { clear: () => {} },
    frameNear: () => true, postDoc: () => {},
  };
  const pauseDocFrames = vm.runInNewContext(`(${source.slice(begin, end).trim()})`, context);
  pauseDocFrames(true);
  assert.deepEqual(unmounted, [regular]);
  assert.deepEqual(revealed, [next]);
  assert.equal(unmounted.includes(out), false);
});

test('held mockup replacement survives visibility and IO suspension before real reveal', () => {
  const framesSource = fs.readFileSync(path.join(__dirname, 'assets/dashboard-frames.js'), 'utf8');
  const stagingSource = fs.readFileSync(path.join(__dirname, 'assets/dashboard-board-staging.js'), 'utf8');
  const classes = new Map();
  function makeNode(tag, mockup = true) {
    const attrs = new Map();
    const node = {
      nodeType: 1, tagName: tag.toUpperCase(), isConnected: false, parentNode: null,
      hidden: false, children: [], style: {}, contentWindow: null,
      classList: {
        contains: name => classesFor(node).has(name),
        add(name) { classesFor(node).add(name); },
        remove(name) { classesFor(node).delete(name); },
      },
      addEventListener() {},
      setAttribute(name, value) { attrs.set(name, String(value)); },
      getAttribute(name) { return attrs.get(name) ?? null; },
      hasAttribute(name) { return attrs.has(name); },
      removeAttribute(name) { attrs.delete(name); },
      get attributes() { return [...attrs].map(([name, value]) => ({ name, value })); },
    };
    classes.set(node, new Set(mockup ? ['doc-frame', 'mockup-frame'] : []));
    return node;
  }
  function classesFor(node) { return classes.get(node); }
  const parent = makeNode('div', false);
  parent.isConnected = true;
  parent.appendChild = child => {
    parent.children.push(child); child.parentNode = parent; child.isConnected = true;
  };
  parent.removeChild = child => {
    const index = parent.children.indexOf(child);
    if (index >= 0) parent.children.splice(index, 1);
    child.parentNode = null; child.isConnected = false;
    return child;
  };
  parent.replaceChild = (next, previous) => {
    const index = parent.children.indexOf(previous);
    if (index >= 0) parent.children[index] = next;
    previous.parentNode = null; previous.isConnected = false;
    next.parentNode = parent; next.isConnected = true;
    return previous;
  };
  const oldFrame = makeNode('iframe');
  const nextFrame = makeNode('iframe');
  const regularFrame = makeNode('iframe');
  oldFrame.setAttribute('data-mockup-src', '/old.html');
  nextFrame.setAttribute('data-mockup-src', '/new.html');
  regularFrame.setAttribute('data-mockup-src', '/regular.html');
  parent.appendChild(oldFrame); parent.appendChild(nextFrame); parent.appendChild(regularFrame);
  let ioCallback, revealTimer;
  const listeners = {};
  const context = {
    root: parent, shHidden: false, frameNear: () => true,
    boardLandingRetire() {}, frameCapUnmount() {}, frameCapVisible() {},
    doc: {
      hidden: false, activeElement: null,
      addEventListener: (name, callback) => { listeners[name] = callback; },
      createElement: tag => makeNode(tag),
    },
    window: {
      IntersectionObserver: function (callback) {
        ioCallback = callback; this.observe = () => {}; this.unobserve = () => {};
      },
      MutationObserver: function () { this.observe = () => {}; },
      wbHistory: null, WsBoardScroll: null,
    },
    q: selector => parent.children.filter(node => {
      if (!selector.includes('iframe.doc-frame')) return false;
      if (node.tagName !== 'IFRAME' || !node.classList.contains('doc-frame')) return false;
      return selector.includes('mockup-frame')
        ? node.classList.contains('mockup-frame')
        : node.hasAttribute('data-mockup-src');
    }),
    convoFrame: () => false, convoFrameSwap: () => {}, frameSizes: new Map(), frameWins: new Map(), frameRevealMs: 0,
    postDoc: () => {}, setTimeout: callback => { revealTimer = callback; return 1; },
  };
  const mountEnd = framesSource.indexOf('  // mountFrame replaces');
  const unmountStart = framesSource.indexOf('  function unmountFrame');
  const unmountEnd = framesSource.indexOf('  // The board\'s scrollers', unmountStart);
  const nextStart = stagingSource.indexOf('  function frameNext');
  const nextEnd = stagingSource.indexOf('  function reducedMotion', nextStart);
  const exposed = `${framesSource.slice(0, mountEnd)}\n${framesSource.slice(unmountStart, unmountEnd)}\n${stagingSource.slice(nextStart, nextEnd)}\nthis.frameNext = frameNext; this.frameReveal = frameReveal;`;
  vm.runInNewContext(exposed, context);
  context.frameNext(nextFrame, oldFrame);
  context.doc.hidden = true;
  listeners.visibilitychange();
  ioCallback([
    { target: nextFrame, isIntersecting: false },
    { target: oldFrame, isIntersecting: false },
  ]);
  revealTimer();
  context.doc.hidden = false;
  listeners.visibilitychange();
  const liveFrames = parent.children.filter(node => node.tagName === 'IFRAME');
  assert.deepEqual(liveFrames, [nextFrame]);
  assert.equal(nextFrame.getAttribute('data-mockup-src'), '/new.html');
  assert.equal(nextFrame.classList.contains('doc-frame-next'), false);
  assert.equal(oldFrame.parentNode, null);
  assert.equal(parent.children.some(node => node.wbNext || node.wbOut || node.classList.contains('doc-frame-next')), false);
});

test('suspension destroys author runtime and remount preserves source, sandbox and height', () => {
  let callback, current, serial = 0, mutations;
  const observed = new Set();
  const parent = { replaceChild(next, previous) { previous.isConnected = false; current = next; next.parentNode = parent; next.isConnected = true; } };
  function node(tag, mockup = true) {
    const attrs = new Map();
    return { nodeType: 1, isConnected: true, className: mockup ? 'doc-frame mockup-frame' : 'doc-frame', classList: { contains: c => mockup && c === 'mockup-frame' }, matches: s => s.includes("[data-mockup-src]") ? attrs.has('data-mockup-src') : s.includes(".mockup-frame") ? mockup : false, tagName: tag.toUpperCase(), style: {}, contentWindow: tag === 'iframe' ? { runtime: ++serial } : null,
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
    requestAnimationFrame: fn => fn(),
    boardLandingRetire() {}, frameCapUnmount() {}, frameCapVisible() {},
    frameCapCanMount: () => true, frameCapMount() {},
    root: {},
    window: {
      IntersectionObserver: function(cb) { callback = cb; this.observe = f => observed.add(f); this.unobserve = f => observed.delete(f); },
      MutationObserver: function(cb) { mutations = cb; this.observe = () => {}; },
    },
    q: (selector, n) => {
      const out = [];
      const walk = node => (node.children || []).forEach(child => {
        if (!child.matches || child.matches(selector)) out.push(child);
        walk(child);
      });
      if (n) walk(n);
      return out;
    },
    doc: { hidden: false, createElement: node, addEventListener() {} }, shHidden: false,
    frameWins: new Map(),
    frameSizes: new Map(), convoFrame: () => false, convoFrameSwap() {},
  };
  vm.createContext(ctx);
  const mount = source.slice(source.indexOf('  function mountFrame('), source.indexOf('  function mountFrames('));
  const unmount = source.slice(source.indexOf('  function unmountFrame('), source.indexOf("  // The board's scrollers"));
  vm.runInContext(source.slice(0, source.indexOf('  // mountFrame replaces')) + mount + unmount, ctx);
  ctx.trackMockup(frame);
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
  assert.equal(observed.size, 1);
  let active = resumed;
  for (let i = 0; i < 20; i++) {
    const parked = ctx.unmountFrame(active);
    assert.equal(observed.size, 1, 'suspend releases iframe observation');
    parked.wbMockupVisible = true;
    active = ctx.mountFrame(parked);
    assert.equal(observed.size, 1, 'resume releases placeholder observation');
  }
  active.wbMockupVisible = false;
  const parked = ctx.unmountFrame(active);
  mutations([{ type: 'childList', removedNodes: [], addedNodes: [parked] }]);
  assert.equal(parked.wbMockupVisible, false, 'ordinary suspension keeps its offscreen state');
  const detached = { nodeType: 1, isConnected: false, matches: () => false, children: [parked] };
  parked.isConnected = false;
  mutations([{ type: 'childList', removedNodes: [detached], addedNodes: [] }]);
  assert.equal(observed.size, 0, 'virtualized detach releases observer targets');
  parked.isConnected = true;
  const restoredTree = { nodeType: 1, isConnected: true, matches: () => false, children: [parked] };
  mutations([{ type: 'childList', removedNodes: [], addedNodes: [restoredTree] }]);
  assert.equal(parked.wbMockupVisible, undefined, 'reattach clears stale offscreen visibility');
  assert.equal(observed.size, 1, 'reattach observes the placeholder before hydrate');
  callback([{ target: parked, isIntersecting: true }]);
  assert.equal(current.tagName, 'IFRAME', 'visible reattached placeholder remounts');
  assert.equal(observed.size, 1, 'remount keeps one observer target');
  const reattached = current;
  const srcOnly = node('iframe');
  srcOnly.parentNode = parent;
  srcOnly.setAttribute('src', '/snapshot/src-only.html');
  mutations([{ type: 'childList', removedNodes: [], addedNodes: [srcOnly] }]);
  assert.equal(observed.size, 2, 'class-only mockup is observed');
  callback([{ target: srcOnly, isIntersecting: false }]);
  assert.equal(current.getAttribute('data-mockup-src'), '/snapshot/src-only.html', 'src-only suspension keeps a remount source');
  const srcOnlyPlaceholder = current;
  callback([{ target: srcOnlyPlaceholder, isIntersecting: true }]);
  assert.equal(current.tagName, 'IFRAME', 'src-only mockup remounts when visible');
  assert.equal(current.getAttribute('src'), '/snapshot/src-only.html');
  const srcOnlyRemounted = current;
  const dataOnly = node('div', false);
  dataOnly.parentNode = parent;
  dataOnly.setAttribute('data-mockup-src', '/snapshot/data-only.html');
  dataOnly.wbMockupVisible = false;
  mutations([{ type: 'childList', removedNodes: [], addedNodes: [dataOnly] }]);
  const dataDetached = { nodeType: 1, isConnected: false, matches: () => false, children: [dataOnly] };
  dataOnly.isConnected = false;
  mutations([{ type: 'childList', removedNodes: [dataDetached], addedNodes: [] }]);
  assert.equal(observed.size, 2, 'data-only detach releases its observer target');
  dataOnly.isConnected = true;
  mutations([{ type: 'childList', removedNodes: [], addedNodes: [dataOnly] }]);
  assert.equal(dataOnly.wbMockupVisible, undefined, 'data-only reattach clears stale visibility');
  callback([{ target: dataOnly, isIntersecting: true }]);
  assert.equal(current.getAttribute('src'), '/snapshot/data-only.html', 'data-only mockup remounts when visible');
  const sync = node('div');
  sync.parentNode = parent;
  sync.isConnected = true;
  sync.setAttribute('data-mockup-src', '/snapshot/sync.html');
  sync.wbMockupVisible = false;
  sync.wbMockupDetached = true;
  assert.equal(ctx.mountFrame(sync), sync, 'hydrate does not synchronously restart an offscreen placeholder');
  assert.equal(sync.wbMockupVisible, undefined, 'hydrate refreshes stale visibility state');
  assert.equal(observed.size, 4, 'hydrate observes a placeholder before the mutation microtask');
  const detachedAgain = { nodeType: 1, isConnected: false, matches: () => false, children: [current, reattached, srcOnlyRemounted] };
  active.isConnected = false;
  current.isConnected = false;
  mutations([{ type: 'childList', removedNodes: [detachedAgain], addedNodes: [] }]);
  assert.equal(observed.size, 1, 'removed topic subtree releases only its own observer target');

});
