// Direct, post-GC checks for the session frame. No inspected object survives
// the sample, including the wrappers discovered by Runtime.queryObjects.
'use strict';

const assert = require('node:assert/strict');

// Called on the array of Node wrappers in the session's default world.
// A retained descendant can be the only wrapper for an entire detached tree.
function retainedCounts(listeners, token) {
  if (window.__cmp.doc !== token || !this.includes(document)) throw Error('wrong or incomplete session Node census');
  const control = new EventTarget();
  control.addEventListener('check', () => {});
  if (listeners(control).check?.length !== 1) throw Error('listener census unavailable');
  const trees = new Set();
  for (const node of this) {
    // Node.prototype's descendants include prototypes without a native Node.
    let connected;
    try { connected = node.isConnected; } catch { continue; }
    if (connected === false) trees.add(node.getRootNode());
  }
  const counts = {};
  for (const cls of ['topic-stream', 'history-gap']) {
    const roots = new Set(), seen = new Set();
    for (const tree of trees) {
      if (tree.matches?.('.' + cls)) roots.add(tree);
      if (tree.querySelectorAll) for (const el of tree.querySelectorAll('.' + cls)) roots.add(el);
    }
    // Count each listener once per class even under nested matching roots.
    // Include listeners on non-elements (e.g. a retained Text child).
    let total = 0;
    for (const root of roots) {
      const walk = document.createTreeWalker(root, NodeFilter.SHOW_ALL);
      do {
        const n = walk.currentNode;
        if (seen.has(n)) continue;
        seen.add(n);
        for (const list of Object.values(listeners(n))) total += list.length;
      } while (walk.nextNode());
    }
    counts[cls] = { roots: roots.size, listeners: total };
  }
  return counts;
}

// The frame URL can change in place and other frames can have the same URL.
// Require exactly one default context with the token read through Playwright.
async function measureRetained(cdp, docToken, diagnostic) {
  assert.ok(typeof docToken === 'string' && docToken, 'missing session document token');
  const contexts = [], objectGroup = 'composite-retention';
  const onContext = ({ context }) => { if (context.auxData?.isDefault) contexts.push(context.id); };
  const call = async (method, params) => {
    const { result, exceptionDetails } = await cdp.send(method, { ...params, objectGroup });
    assert.ok(!exceptionDetails, result?.description || method + ' failed');
    return result;
  };
  cdp.on('Runtime.executionContextCreated', onContext);
  try {
    await cdp.send('Runtime.enable');
    const matches = [];
    for (const contextId of contexts) {
      const token = await call('Runtime.evaluate', { contextId, expression: 'window.__cmp?.doc', returnByValue: true });
      if (token.value === docToken) matches.push(contextId);
    }
    assert.equal(matches.length, 1, 'unique session execution context');
    const contextId = matches[0];
    await cdp.send('HeapProfiler.collectGarbage');
    const proto = await call('Runtime.evaluate', { contextId, expression: 'Node.prototype' });
    const helper = await call('Runtime.evaluate', { contextId, expression: 'getEventListeners', includeCommandLineAPI: true });
    assert.equal(helper.type, 'function', 'DevTools listener enumeration available');
    const { objects } = await cdp.send('Runtime.queryObjects', { prototypeObjectId: proto.objectId, objectGroup });
    const params = { objectId: objects.objectId, returnByValue: true };
    const sample = await call('Runtime.callFunctionOn', { ...params, functionDeclaration: retainedCounts.toString(),
      arguments: [{ objectId: helper.objectId }, { value: docToken }] });
    assert.ok(sample.value, 'missing detached DOM sample');
    if (diagnostic) sample.value.diagnostic = (await call('Runtime.callFunctionOn', { ...params, functionDeclaration: diagnostic.toString() })).value;
    return sample.value;
  } finally {
    cdp.off('Runtime.executionContextCreated', onContext);
    try { await cdp.send('Runtime.releaseObjectGroup', { objectGroup }); }
    finally { await cdp.send('Runtime.disable'); }
  }
}

// Deliberate offenders only. Keep just a descendant to exercise discovery of
// a nested, wrapperless match. The listener case holds one tree from cycle 0.
function injectRetention({ inject, cycle }) {
  const match = /^(topic-stream|history-gap)-(root|listener)$/.exec(inject);
  if (!match || cycle < 0) return;
  const cmp = window.__cmp;
  const makeChild = () => {
    const outer = document.createElement('div');
    outer.innerHTML = '<div class="' + match[1] + '"><span></span></div>';
    return outer.querySelector('span');
  };
  if (match[2] === 'root') {
    if (cycle > 0) cmp.leak.push(makeChild());
  } else if (cycle === 0) cmp.leak.push(makeChild());
  else cmp.leak[0].addEventListener('click', () => {});
}

module.exports = { measureRetained, injectRetention };
