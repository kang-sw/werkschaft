'use strict';
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, controls] = process.argv.slice(2);
const shots = process.env.WS_BOARD_HOLD_SHOTS;
const topic = 'section.topic[data-topic="alpha"]';
const entry = ['wb-entry-arrival', 'wb-entry-dots'], edit = ['wb-card-wash'];

// Resolve the served script, including anonymous observer/finish callbacks.
// The shared scroll transaction legitimately takes its own read snapshot.
async function motionSource(cdp) {
  const scripts = [];
  cdp.on('Debugger.scriptParsed', s => { if (s.url.startsWith(base)) scripts.push(s); });
  await cdp.send('Debugger.enable');
  try {
    for (const s of scripts) {
      const { scriptSource } = await cdp.send('Debugger.getScriptSource', { scriptId: s.scriptId });
      const lines = scriptSource.split('\n');
      const start = lines.findIndex(l => l.includes('var boardMotionActive ='));
      const end = lines.findIndex(l => l.includes('function boardJsonHydrate('));
      if (start >= 0 && end > start) return { url: s.url, first: s.startLine + start + 1, last: s.startLine + end };
    }
    assert.fail('no dashboard motion code in served assets');
  } finally { await cdp.send('Debugger.disable'); }
}

// Runs only in the dashboard document. Retain no target, callback, or animation
// in the probe. Even a canceled effect that never paints must be accounted for.
function instrument(source) {
  const p = window.motion = {
    ids: [], stops: 0, finishes: [], listeners: 0, observes: 0, disconnects: 0, peak: 0,
    reads: [], scheduled: [], elements: [], blink: 0, markers: 0, weak: [], sample: false,
  };
  function fromMotion() {
    return new Error().stack.split('\n').some(line => {
      const at = line.lastIndexOf(source.url + ':');
      if (at < 0) return false;
      const n = parseInt(line.slice(at + source.url.length + 1), 10);
      return n >= source.first && n <= source.last;
    });
  }
  for (const [proto, names] of [
    [Document.prototype, ['createElement', 'createElementNS']],
    [Element.prototype, ['getBoundingClientRect', 'getClientRects', 'clientHeight', 'clientWidth',
      'scrollTop', 'scrollLeft', 'scrollWidth', 'scrollHeight']],
    [HTMLElement.prototype, ['offsetHeight', 'offsetWidth', 'offsetTop', 'offsetLeft']],
    [window, ['getComputedStyle', 'requestAnimationFrame', 'setInterval', 'setTimeout']],
  ]) {
    for (const name of names) {
      const d = Object.getOwnPropertyDescriptor(proto, name);
      const key = d.get ? 'get' : 'value', original = d[key];
      d[key] = function (...args) {
        if (fromMotion()) {
          const log = name.startsWith('create') ? p.elements : /^(request|set)/.test(name) ? p.scheduled : p.reads;
          log.push(name);
        }
        return original.apply(this, args);
      };
      Object.defineProperty(proto, name, d);
    }
  }
  for (const method of ['addEventListener', 'removeEventListener']) {
    const original = EventTarget.prototype[method];
    EventTarget.prototype[method] = function (type, fn, ...rest) {
      if (fromMotion()) {
        if (method === 'addEventListener') {
          p.listeners++;
          p.weak.push(new WeakRef(fn));
        } else p.listeners--;
      }
      return original.call(this, type, fn, ...rest);
    };
  }
  // The shell suppresses motion until the reconnect grace period ends.
  // Observe the dashboard's own cancellation on either exit path.
  const schedule = window.setTimeout, clear = window.clearTimeout;
  window.setTimeout = function (fn, ...args) {
    const id = schedule(fn, ...args);
    if (fn.name === 'boardReturnEnd') p.returnTimer = id;
    return id;
  };
  window.clearTimeout = function (id) {
    if (id === p.returnTimer) p.returnTimer = null;
    return clear(id);
  };
  const observers = new WeakSet();
  window.IntersectionObserver = class extends IntersectionObserver {
    constructor(...args) {
      super(...args);
      if (fromMotion()) {
        observers.add(this);
        p.weak.push(new WeakRef(this));
      }
    }
    observe(node) {
      if (observers.has(this)) {
        p.observes++;
        p.peak = Math.max(p.peak, p.observes - p.disconnects);
      }
      return super.observe(node);
    }
    disconnect() {
      if (observers.delete(this)) p.disconnects++;
      return super.disconnect();
    }
  };
  new MutationObserver(records => {
    for (const r of records) {
      if (r.attributeName === 'class' &&
          (r.target.classList.contains('wb-log-blink') || /\bwb-log-blink\b/.test(r.oldValue))) p.blink++;
      if (r.attributeName === 'data-wb-motion' && r.oldValue === null) p.markers++;
    }
  }).observe(document, { subtree: true, attributes: true, attributeOldValue: true, attributeFilter: ['class', 'data-wb-motion'] });
  const animate = Element.prototype.animate, cancel = Animation.prototype.cancel;
  Element.prototype.animate = function (frames, options) {
    const a = animate.call(this, frames, options);
    if (fromMotion() || this.hasAttribute('data-wb-motion')) {
      p.ids.push(a.id);
      p.weak.push(new WeakRef(a));
      // Hold an actual compositor sample for screenshots and causal cancellation.
      // A separate delivery runs from start to finish at its native rate.
      if (p.sample) {
        a.pause();
        a.currentTime = a.effect.getTiming().duration / 5;
      }
    }
    return a;
  };
  Animation.prototype.cancel = function () {
    if (p.ids.includes(this.id)) {
      if (this.playState === 'finished') p.finishes.push(this.id);
      if (!this.oncancel && !this.onfinish) p.stops++;
    }
    return cancel.call(this);
  };
}

async function run(browser) {
  const tab = await browser.newPage({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'no-preference' });
  applyDefaultTimeouts(tab);
  const cdp = await tab.context().newCDPSession(tab);
  const errors = [], sockets = [], layouts = [];
  tab.on('pageerror', e => errors.push(e.message));
  tab.on('websocket', socket => {
    if (socket.url().includes('/s/boardsession/events?') && socket.url().includes('board_json_v1')) sockets.push(socket);
  });
  await tab.goto(base + '/s/boardsession');
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor();
  const page = await (await host.elementHandle()).contentFrame();
  const alpha = page.locator(topic);
  const send = message => host.evaluate((el, m) => el.contentWindow.postMessage(m, location.origin), message);
  const publish = async op => assert.equal((await fetch(controls + '?op=' + op)).status, 204);
  async function settled() {
    await page.evaluate(() => { window.stableFrames = 0; });
    await page.waitForFunction(() => {
      const p = wsLayoutScheduler.pending(), s = WsBoardScroll;
      const idle = s.ready() && !s.active() && !s.scrolling() && !s.keeping() &&
        !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.holds && !p.flushing;
      window.stableFrames = idle ? stableFrames + 1 : 0;
      return stableFrames >= 3;
    });
  }
  const state = () => page.evaluate(() => {
    const p = window.motion;
    const { snapshots, deltas, patched, slow, fallback } = __wsBoardJsonStats;
    return { snapshots, deltas, patched, slow, fallback, pending: WsBoardState().pending.length,
      ids: p.ids, stops: p.stops, finishes: p.finishes, markers: p.markers, blink: p.blink,
      observes: p.observes, disconnects: p.disconnects, peak: p.peak, listeners: p.listeners,
      reads: p.reads, scheduled: p.scheduled, elements: p.elements, active: document.querySelectorAll('[data-wb-motion], .wb-log-blink').length,
      effects: document.getAnimations().filter(a => a.id.startsWith('wb-') || a.animationName === 'wb-log-arrival').length,
    };
  });
  const clean = async (label, expected) => {
    const s = await state();
    assert.deepEqual(s.ids, expected, label);
    assert.deepEqual([s.active, s.effects, s.listeners, s.blink, s.pending], [0, 0, 0, 0, 0], label);
    assert.equal(s.stops, s.ids.length, label + ' clears both animation handlers');
    assert.equal(s.observes, s.disconnects, label);
    assert.equal(s.peak, 1);
    assert.deepEqual(s.reads, []);
    assert.deepEqual(s.scheduled, []);
    assert.deepEqual(s.elements, []);
    return s;
  };
  let layers = [], peak = 0;
  cdp.on('LayerTree.layerTreeDidChange', event => {
    layers = event.layers || [];
    peak = Math.max(peak, layers.length);
  });
  // A taller board and a new session can have different scrolling layers.
  // Follow the actual effect targets (including pseudo-elements) across
  // those changes without keeping remote handles alive through collection.
  const targets = new Set();
  async function trackTarget() {
    const { result } = await cdp.send('Runtime.evaluate', {
      expression: 'document.querySelector("iframe.sframe.on").contentDocument.querySelector("[data-wb-motion]")',
    });
    try {
      const { node } = await cdp.send('DOM.describeNode', { objectId: result.objectId });
      targets.add(node.backendNodeId);
      for (const pseudo of node.pseudoElements || []) targets.add(pseudo.backendNodeId);
    } finally {
      await cdp.send('Runtime.releaseObject', { objectId: result.objectId });
    }
  }
  async function layerReasons() {
    const counts = {};
    for (const { layerId } of layers) {
      const { compositingReasonIds } = await cdp.send('LayerTree.compositingReasons', { layerId });
      for (const reason of compositingReasonIds) counts[reason] = (counts[reason] || 0) + 1;
    }
    return counts;
  }
  const marks = [];
  cdp.on('Tracing.dataCollected', ({ value }) => {
    for (const e of value) {
      if (e.name === 'Layout') layouts.push(e.args?.beginData?.stackTrace || []);
      if (e.name === 'TimeStamp') marks.push(e.args?.data?.message);
    }
  });
  const expected = [];
  async function update(op, ids, sample = true) {
    const before = await state();
    const old = await alpha.getAttribute('data-th');
    await page.evaluate(hold => { motion.sample = hold; }, sample);
    await publish(op);
    await page.waitForFunction(n => __wsBoardJsonStats.deltas > n, before.deltas);
    await page.waitForFunction(({ topic, old }) => {
      const section = document.querySelector(topic);
      return section && section.dataset.th !== old;
    }, { topic, old });
    await settled();
    const after = await state();
    assert.deepEqual([after.deltas - before.deltas, after.patched - before.patched,
      after.slow - before.slow, after.fallback - before.fallback], [1, 1, 0, 0], op);
    expected.push(...ids);
    assert.deepEqual(after.ids, expected, op);
    assert.equal(after.observes - before.observes, ids.length ? 1 : 0, op);
    assert.equal(after.markers - before.markers, ids.length ? 1 : 0, op);
    if (!ids.length) return clean(op, expected);
    if (sample) {
      assert.deepEqual([after.active, after.effects, after.listeners], [1, ids.length, 1], op);
      await trackTarget();
    }
  }
  async function finish(ids, resume = true) {
    if (resume) await page.evaluate(() => {
      for (const a of document.getAnimations()) if (motion.ids.includes(a.id)) a.play();
    });
    await page.waitForFunction(n => motion.stops >= n, expected.length);
    await settled();
    const s = await clean('finished', expected);
    assert.ok(ids.includes(s.finishes.at(-1)), 'natural completion drives cleanup');
  }
  async function sample(theme, kind, ids) {
    const before = layers.length;
    peak = before;
    // A new log lands inside a closed 1-line fold run, which the motion
    // watcher skips (details:not([open])); a reply arrival stays exposed.
    await update(kind === 'entry' ? 'reply-append' : 'motion-edit', ids);
    const sample = await page.evaluate(() => {
      const target = document.querySelector('[data-wb-motion]');
      const style = getComputedStyle(target), pseudo = getComputedStyle(target, '::after');
      const effects = document.getAnimations().filter(a => a.effect.target === target).map(a => {
        const timing = a.effect.getTiming();
        const keys = a.effect.getKeyframes().map(k => Object.keys(k)
          .filter(prop => !['offset', 'computedOffset', 'easing', 'composite'].includes(prop)).sort());
        return [a.id, a.effect.pseudoElement, timing.duration, timing.iterations, a.playbackRate, keys];
      });
      return { effects, id: target.id, kind: target.dataset.wbMotion, theme: document.documentElement.dataset.theme,
        primary: style.getPropertyValue('--wb-primary').trim(), opacity: Number(style.opacity),
        dy: new DOMMatrix(style.transform).m42, overlay: Number(pseudo.opacity), color: pseudo.backgroundColor,
        dots: (pseudo.backgroundImage.match(/radial-gradient/g) || []).length,
        row: target.matches('.wb-entry.agent') && !!target.querySelector('.wb-reply'), card: target.matches('.card.policy'),
        text: target.textContent.trim(), pointer: pseudo.pointerEvents };
    });
    console.log(theme, kind, JSON.stringify(sample));
    assert.equal(sample.theme, theme);
    assert.equal(sample.kind, kind);
    assert.equal(sample.pointer, 'none');
    assert.ok(sample.overlay > 0 && sample.overlay < 1);
    const slide = ['opacity', 'transform'], wash = ['opacity'];
    if (kind === 'entry') {
      assert.deepEqual(sample.effects, [
        [ids[0], null, 200, 1, 1, [slide, slide]], [ids[1], '::after', 200, 1, 1, [slide, slide]],
      ]);
      assert.ok(sample.row && /Append \d+/.test(sample.text));
      assert.ok(sample.opacity > 0.55 && sample.opacity < 1 && sample.dy > -3 && sample.dy < 0);
      assert.equal(sample.dots, 4);
    } else {
      assert.deepEqual(sample.effects, [[ids[0], '::after', 500, 1, 1, [wash, wash]]]);
      assert.ok(sample.card && sample.id === 'item-1' && /Choose release \d+/.test(sample.text));
      assert.equal(sample.dots, 0);
      const expectedColor = await page.evaluate(() => {
        const probe = document.createElement('span');
        probe.style.backgroundColor = 'color-mix(in srgb, var(--wb-primary) 14%, transparent)';
        document.body.append(probe);
        const color = getComputedStyle(probe).backgroundColor;
        probe.remove();
        return color;
      });
      assert.equal(sample.color, expectedColor);
    }
    if (shots) await tab.screenshot({ path: path.join(shots, 'board-motion-' + theme + '-' + kind + '.png') });
    await finish(ids);
    await waitUntil('motion compositor layers retired', () => ({
      ok: layers.length > 0 && layers.length <= before, detail: JSON.stringify({ before, peak, after: layers.length }),
    }));
    console.log('layers', { before, peak, after: layers.length });
    return sample.primary;
  }
  try {
    await page.waitForFunction(() => window.WsBoardAnchor?.select && window.__wsBoardJsonStats?.snapshots === 1);
    await alpha.evaluate(n => WsBoardAnchor.select(n, { smooth: false }));
    await alpha.locator('#item-1.card.policy').waitFor();
    await alpha.getByText('Initial log', { exact: false }).first().waitFor();
    await settled();
    assert.equal(sockets.length, 1);
    const source = await motionSource(cdp);
    console.log('motion source', source);
    await page.evaluate(instrument, source);
    await cdp.send('LayerTree.enable');
    await waitUntil('initial layer tree', () => layers.length > 0);
    await cdp.send('Tracing.start', { categories: 'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack', transferMode: 'ReportEvents' });
    const primary = [];
    for (const theme of ['dark', 'light']) {
      await send({ wsShell: 'theme', theme });
      await page.waitForFunction(t => document.documentElement.dataset.theme === t, theme);
      await settled();
      primary.push(await sample(theme, 'entry', entry));
      assert.equal(await sample(theme, 'modified', edit), primary.at(-1));
    }
    assert.notEqual(primary[0], primary[1]);
    // The next log would fold the oldest log. Continue with replies so the
    // same fixture exercises keyed delivery without a history transition.
    console.log('initial layer reasons', layers.length, await layerReasons());
    await update('repeat', entry, false);
    await finish(entry, false);
    await update('anchor-burst', []);
    await update('motion-edit', edit);
    await tab.emulateMedia({ reducedMotion: 'reduce' });
    await page.waitForFunction(() => matchMedia('(prefers-reduced-motion: reduce)').matches && motion.listeners === 0);
    await clean('reduced during effect', expected);
    await update('repeat', []);
    await update('motion-edit', []);
    await tab.emulateMedia({ reducedMotion: 'no-preference' });
    await page.waitForFunction(() => !matchMedia('(prefers-reduced-motion: reduce)').matches);
    await settled();

    // Hiding synchronously drops the socket. A missed arrival must come
    // back as a snapshot, with no observer or delayed blink on reveal.
    await update('repeat', entry);
    const before = await state();
    const rows = () => alpha.locator('.wb-entry').count();
    const count = await rows();
    await page.evaluate(() => wsHideFrame());
    await clean('hide', expected);
    await waitUntil('hidden dashboard socket closed', () => sockets.at(-1).isClosed());
    await publish('repeat');
    assert.equal(await rows(), count);
    await send({ wsShell: 'shown', shown: true });
    await page.waitForFunction(n => __wsBoardJsonStats.snapshots > n, before.snapshots);
    await waitUntil('missed entry restored', async () => (await rows()) === count + 1);
    await settled();
    assert.equal(sockets.length, 2);
    await page.waitForFunction(() => motion.returnTimer === null);
    const resumed = await clean('reconnect', expected);
    assert.equal(resumed.observes, before.observes);
    assert.equal(resumed.markers, before.markers);

    await update('repeat', entry);
    const evicted = await alpha.evaluate(section => {
      const target = section.querySelector('[data-wb-motion]');
      motion.weak.push(new WeakRef(target));
      const v = WsBoardVirtual;
      if (!v.collapse(section)) throw Error('visible topic refused explicit eviction');
      const cached = v.searchRoots(section).map(n => n.outerHTML).join('');
      const restored = v.hydrate(section, { manual: true, immediate: true });
      return { restored, serialized: cached.includes('id="' + target.id + '"'),
        marker: cached.includes('data-wb-motion'), detached: !target.isConnected, clean: !target.hasAttribute('data-wb-motion') };
    });
    assert.deepEqual(evicted, { restored: true, serialized: true, marker: false, detached: true, clean: true });
    await settled();
    await clean('evicted and restored', expected);

    await update('motion-edit', edit);
    const outgoing = await page.locator('[data-wb-motion]').elementHandle();
    await outgoing.evaluate(n => { motion.weak.push(new WeakRef(n)); });
    const swap = rid => send({ wsShell: 'swap', rid, path: '/s/' + rid, hash: '', anchor: '' });
    const snapshots = (await state()).snapshots;
    await swap('livesession');
    await page.waitForFunction(n => !n.isConnected && WsSessionState().rid === 'livesession', outgoing);
    assert.equal(await outgoing.evaluate(n => n.hasAttribute('data-wb-motion')), false);
    await outgoing.dispose();
    await clean('session B', expected);
    await swap('boardsession');
    await page.waitForFunction(n => WsSessionState().rid === 'boardsession' && __wsBoardJsonStats.snapshots > n, snapshots);
    await alpha.evaluate(n => WsBoardAnchor.select(n, { smooth: false }));
    await alpha.locator('#item-1').waitFor();
    await settled();
    await page.waitForFunction(() => !motion.returnTimer);
    await clean('session A restored', expected);
    // Change only the card title for a same-content-size cancellation pair.
    const baseline = layers.length;
    peak = baseline;
    await update('motion-edit', edit);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
    await settled();
    const final = await clean('pagehide', expected);
    const targetLayers = () => layers.filter(layer => targets.has(layer.backendNodeId));
    console.log('session return layer reasons', layers.length, await layerReasons(), 'targets', targets.size, 'remaining', targetLayers().length);
    await waitUntil('compositor layers after cancellation and session return', () => ({
      ok: layers.length > 0 && layers.length <= baseline && !targetLayers().length,
      detail: JSON.stringify({ baseline, after: layers.length }),
    }));
    console.log('cancellation layers', { baseline, peak, after: layers.length, targetLayers: targetLayers().length });

    // Every log folds into a closed 1-line run ((7595)=a, (8405)), so a new
    // log no longer moves an exposed older row behind a fold: it opens a
    // fresh run after the replies, patched in place with no history slow
    // path and no hold. The keyed owner commits the folded arrival once (a
    // new fold-run member counts as an arrival for the unread count); its one
    // motion watch stops without playing, since the row is folded.
    await page.evaluate(() => {
      const s = WsBoardScroll, commit = s.commitUpdate;
      motion.commits = [];
      s.commitUpdate = function (token) {
        if (token?.reason === 'board') motion.commits.push(token.arrivals);
        return commit.apply(this, arguments);
      };
    });
    const historyBefore = await page.evaluate(() => __wsBoardJsonStats.slowReasons.history);
    await publish('append');
    await page.waitForFunction(n => __wsBoardJsonStats.deltas > n && motion.commits.length, final.deltas);
    await settled();
    const held = await state();
    console.log('folded log arrival', { slow: held.slow - final.slow, fallback: held.fallback - final.fallback,
      pending: held.pending, commits: await page.evaluate(() => motion.commits) });
    assert.deepEqual([held.slow - final.slow, held.fallback - final.fallback, held.pending], [0, 0, 0]);
    assert.equal(await page.evaluate(() => __wsBoardJsonStats.slowReasons.history), historyBefore);
    assert.deepEqual(await page.evaluate(() => motion.commits), [1]);
    const newest = alpha.locator('details.wb-lfold').last();
    assert.equal(await newest.evaluate(d => d.open), false, 'the new log lands in a closed fold run');
    assert.match(await newest.locator('.wb-fpv').innerText(), /Append \d+/);
    assert.equal(await newest.locator('.wb-entry.current').count(), 1);
    assert.equal(await alpha.locator('.system-run #e1').count(), 1);
    const folded = await clean('folded log arrival', expected);
    assert.equal(folded.observes, final.observes + 1);
    await page.evaluate(() => console.timeStamp('board-motion-end'));
    const traced = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
    await cdp.send('Tracing.end');
    await traced;
    assert.ok(marks.includes('board-motion-end') && layouts.length > 0, 'nonempty dashboard trace');
    const forced = layouts.filter(stack => stack.length);
    const motionLayouts = forced.filter(stack => stack.some(f =>
      f.url === source.url && f.lineNumber >= source.first && f.lineNumber <= source.last));
    assert.deepEqual(motionLayouts, []);
    await cdp.send('HeapProfiler.collectGarbage');
    const weak = await page.evaluate(() => ({ total: motion.weak.length,
      retained: motion.weak.flatMap(ref => ref.deref() ? [ref.deref().constructor.name] : []) }));
    console.log('motion evidence', JSON.stringify({ final, weak, sockets: sockets.length,
      layouts: layouts.length, scriptLayouts: forced.length, motionLayouts: motionLayouts.length }));
    // Each animation, each observer and its pagehide listener, plus both
    // detached targets from topic eviction and session reset.
    assert.equal(weak.total, folded.ids.length + 2 * folded.observes + 2);
    assert.deepEqual(weak.retained, []);
    assert.deepEqual(errors, []);
  } catch (error) {
    console.error('motion diagnostics', errors, await page.evaluate(() => ({
      stats: window.__wsBoardJsonStats, ids: window.motion?.ids, observes: window.motion?.observes,
      listeners: window.motion?.listeners, state: window.WsBoardScroll?.state(),
      rows: [...document.querySelectorAll('.wb-entry, #item-1')].map(n => [n.id, n.className, n.dataset.wbMotion, n.textContent.slice(0, 60)]),
    })));
    throw error;
  }
}

(async () => {
  const browser = await chromium.launch();
  try { await run(browser); } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
