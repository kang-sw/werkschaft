'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {create} = require('../assets/dashboard-scenery-manager.js');

class Element extends EventTarget {
  constructor(tag = 'div') {
    super(); this.tagName = tag.toUpperCase(); this.attrs = new Map(); this.children = []; this.style = {};
  }
  setAttribute(k, v) { this.attrs.set(k, v); }
  getAttribute(k) { return this.attrs.get(k) ?? null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  appendChild(child) { this.children.push(child); child.parentNode = this; }
  remove() { this.parentNode?.children.splice(this.parentNode.children.indexOf(this), 1); }
  querySelector() { return null; }
}
const flush = () => new Promise(resolve => setImmediate(resolve));
function fixture(groundId = 'pasture', {registry = true} = {}) {
  const win = new EventTarget(), doc = new EventTarget(), host = new Element();
  doc.documentElement = new Element('html'); doc.createElement = tag => new Element(tag);
  const listeners = new Set(), engineListeners = new Set(), calls = [], sources = [], loads = [], leases = [];
  let resolved, mountOptions, mounts = 0, requestedGround = groundId, disposed = false, holdLoad = null, holdApply = null, pack = null, packEpoch = 0;
  const feed = {
    resolve(slot, scene) { calls.push(['resolve', slot, scene]); return resolved; },
    subscribe(fn) { calls.push(['subscribe']); listeners.add(fn); return () => listeners.delete(fn); },
    load(entry) { loads.push(entry); calls.push(['load', entry.rev]); return holdLoad ? holdLoad(entry) : Promise.resolve(entry); },
    acquire() { const lease = {released:false}; leases.push(lease); return () => { assert.equal(lease.released, false); lease.released = true; }; },
  };
  win.WsShaderPackFeed = feed;
  const handle = {
    setPresentation() {}, setActive() {}, applyWeatherState() {}, isReady: () => true, dispose() { disposed = true; },
    setShaderPack(source) {
      sources.push(source);
      const epoch = ++packEpoch;
      if (!source) pack = null;
      const result = holdApply ? holdApply(source) : Promise.resolve(source ? {ok:true, id:source.id, layer:source.layer, rev:source.rev} : null);
      return result.then(outcome => { if (epoch === packEpoch && outcome?.ok) pack = source; return outcome; });
    },
    getStats: () => ({pack}),
    onShaderPackEvent(fn) { engineListeners.add(fn); return () => engineListeners.delete(fn); },
  };
  const manager = create({window:win, document:doc, portal:false});
  function publish(patch = {}) {
    manager.setPresentation({rid:'r1', slotId:'gallery', on:true, visible:true, host,
      rect:{left:0, top:0, width:320, height:180}, ...patch},
    {options:{groundId:requestedGround, loadScenery:async () => {
      const module = {mount(options) { mountOptions = options; mounts++; return handle; }};
      if (registry) module.defaultGroundRegistry = {has: id => ['pasture', 'neutral'].includes(id)};
      return module;
    }}});
  }
  const entry = rev => ({id:groundId, layer:'dev', rev});
  return {manager, doc, win, calls, sources, loads, leases, listeners, engineListeners, handle, publish, entry,
    get mountOptions() { return mountOptions; }, get mounts() { return mounts; },
    request(id) { requestedGround = id; publish(); }, get disposed() { return disposed; },
    get held() { return leases.filter(l => !l.released).length; },
    resolve(value) { resolved = value; },
    event(type, value) { for (const fn of listeners) fn({type, event:value}); },
    engine(event) {
      if (event.type === 'quarantine') { pack = null; packEpoch++; }
      for (const fn of engineListeners) fn(event);
    },
    holdLoad(fn) { holdLoad = fn; }, holdApply(fn) { holdApply = fn; },
    async mount() { publish(); await manager.ensureMounted(); await flush(); },
  };
}
test('no feed calls before mounting; pre-catalog mount stays legacy and first catalog applies the gallery pack', async () => {
  const f = fixture(); assert.deepEqual(f.calls, []);
  f.publish({on:false}); await flush(); assert.deepEqual(f.calls, []);
  await f.mount(); assert.equal(f.mountOptions.groundId, 'pasture'); assert.deepEqual(f.sources, []); assert.equal(f.held, 0);
  assert.deepEqual(f.calls.find(c => c[0] === 'resolve'), ['resolve','gallery','pasture']);
  f.resolve(f.entry('one')); f.event('catalog'); await flush();
  assert.equal(f.sources.at(-1).rev, 'one'); assert.equal(f.held, 1);
  f.resolve(null); f.event('catalog'); await flush();
  assert.equal(f.sources.at(-1), null); assert.equal(f.held, 0);
  f.manager.dispose(); assert.equal(f.listeners.size, 0); assert.equal(f.engineListeners.size, 0);
});
test('neutral selection, revision reload, unchanged catalog and unrelated revision retain one lease', async () => {
  const f = fixture('neutral'); f.resolve(f.entry('one')); await f.mount();
  assert.equal(f.mountOptions.groundId, 'neutral'); assert.deepEqual(f.calls.find(c => c[0] === 'resolve'), ['resolve','gallery','neutral']);
  assert.equal(f.held, 1);
  f.event('catalog'); f.event('revision', {id:'other', rev:'two'}); await flush(); assert.equal(f.loads.length, 1);
  f.resolve(f.entry('two')); f.event('revision', {id:'neutral', rev:'two'}); await flush();
  assert.equal(f.sources.at(-1).rev, 'two'); assert.equal(f.held, 1); assert.equal(f.leases.length, 1);
  f.manager.dispose(); assert.equal(f.held, 0);
});
test('acquire waits for the pack to apply; suspension releases subscription and lease, resume re-resolves', async () => {
  const f = fixture(); let apply;
  f.holdApply(source => new Promise(resolve => { apply = () => resolve({ok:true, ...source}); }));
  f.resolve(f.entry('one')); await f.mount();
  assert.equal(f.held, 0); apply(); await flush(); assert.equal(f.held, 1);
  f.manager.setActive(false); assert.equal(f.listeners.size, 0); assert.equal(f.held, 0);
  f.manager.setActive(true); await flush(); assert.equal(f.listeners.size, 1); assert.equal(f.held, 1); assert.equal(f.loads.length, 1);
  f.manager.setOverlayYield(true); assert.equal(f.listeners.size, 0); assert.equal(f.held, 0);
  f.manager.setOverlayYield(false); await flush(); assert.equal(f.listeners.size, 1); assert.equal(f.held, 1); assert.equal(f.loads.length, 1);
  f.manager.dispose(); assert.equal(f.held, 0);
});
test('generation guards discard transport results after removal, suspension and disposal', async () => {
  for (const stop of ['remove', 'suspend', 'dispose']) {
    const f = fixture(); let finish;
    f.holdLoad(entry => new Promise(resolve => { finish = () => resolve(entry); }));
    f.resolve(f.entry('one')); await f.mount();
    if (stop === 'remove') { f.resolve(null); f.event('catalog'); }
    if (stop === 'suspend') f.manager.setActive(false);
    if (stop === 'dispose') f.manager.dispose();
    finish(); await flush();
    assert.equal(f.sources.filter(Boolean).length, 0, stop); assert.equal(f.held, 0);
    f.manager.dispose();
  }
});
test('newer revisions win a transport race; a failed reload keeps the applied pack lease and quarantine releases it', async () => {
  const f = fixture(), finish = new Map(); f.resolve(f.entry('one')); await f.mount();
  f.holdLoad(entry => new Promise(resolve => finish.set(entry.rev, () => resolve(entry))));
  f.resolve(f.entry('two')); f.event('revision', {id:'pasture'});
  f.resolve(f.entry('three')); f.event('revision', {id:'pasture'});
  finish.get('three')(); await flush(); finish.get('two')(); await flush();
  assert.deepEqual(f.sources.filter(Boolean).map(s => s.rev), ['one', 'three']);
  f.holdLoad(null); f.holdApply(() => Promise.resolve({ok:false, issues:[]}));
  f.resolve(f.entry('broken')); f.event('revision', {id:'pasture'}); await flush(); assert.equal(f.held, 1);
  f.engine({type:'quarantine'}); assert.equal(f.held, 0);
  f.manager.dispose();
});
test('quarantine between transaction resolution and its promise callback cannot reacquire the feed', async () => {
  const f = fixture(); let finish;
  f.holdApply(source => new Promise(resolve => { finish = () => resolve({ok:true, ...source}); }));
  f.resolve(f.entry('one')); await f.mount();
  finish(); f.engine({type:'quarantine'}); await flush();
  assert.equal(f.held, 0); assert.equal(f.leases.length, 0); f.manager.dispose();
});
function overlayStub(win) {
  const log = {created: [], track: [], source: [], events: [], disposed: 0};
  win.WsShaderPackOverlay = {create(options) {
    const element = new Element('div');
    log.created.push(options); log.element = element;
    return {element, track: e => log.track.push(e && e.rev), source: s => log.source.push(s.rev),
      event: e => log.events.push(e), dispose: () => { log.disposed++; }};
  }};
  return log;
}
test('the status overlay sits beside the aria-hidden background and receives identity, sources and every event kind', async () => {
  const f = fixture(), log = overlayStub(f.win); let cleared = 0;
  f.handle.clearQuarantine = () => { cleared++; };
  f.resolve(f.entry('one')); await f.mount();
  assert.equal(log.created.length, 1);
  const overlayHost = log.element.parentNode, bg = f.mountOptions.host;
  assert.equal(overlayHost.getAttribute('aria-hidden'), null);
  assert.ok(overlayHost.className.includes('ws-scenery-overlay'));
  assert.equal(bg.getAttribute('aria-hidden'), 'true');
  assert.ok(overlayHost.parentNode && overlayHost.parentNode === bg.parentNode, 'local mode appends beside the background in the launcher host');
  assert.equal(overlayHost.hidden, false, 'a live scene shows the overlay host');
  assert.deepEqual(log.track, ['one']); assert.deepEqual(log.source, ['one']);
  f.engine({type: 'error', id: 'pasture', layer: 'dev', rev: 'one', issues: []});
  f.event('error', {id: 'pasture', file: 'out.glsl', message: 'bad'});
  assert.deepEqual(log.events.map(e => e.type), ['error', 'error']);
  assert.equal(log.events[1].event.file, 'out.glsl');
  f.holdLoad(() => Promise.reject(new Error('transport')));
  f.resolve(f.entry('two')); f.event('revision', {id: 'pasture'}); await flush();
  assert.deepEqual(log.track, ['one', 'two']);
  assert.equal(log.events.at(-1).message, 'transport');
  log.created[0].reload(); assert.equal(cleared, 1);
  assert.equal(log.created[0].quarantined(), false, 'an applied pack is drawing');
  f.engine({type: 'quarantine', id: 'pasture', layer: 'dev', rev: 'one', reason: 'slow-frames'});
  assert.equal(log.events.at(-1).type, 'quarantine');
  assert.equal(log.created[0].quarantined(), true, 'a quarantined host hides its pack');
  f.manager.dispose();
  assert.equal(log.disposed, 1); assert.equal(overlayHost.parentNode.children.includes(overlayHost), false);
});

test('reload-no-source releases leases despite stale stats, preserves explicitNull across repeated nulls, and re-adds cleanly', async () => {
  const f = fixture(), log = overlayStub(f.win);
  f.resolve(f.entry('one')); await f.mount();
  assert.equal(f.held, 1);
  // Simulate stale getStats().pack still non-null when reload-no-source arrives.
  f.engine({type: 'reload-no-source'});
  assert.equal(f.held, 0, 'reload-no-source must release the lease even if stats still report a pack');
  assert.equal(f.leases.length, 1);
  assert.deepEqual(log.events.at(-1), {type: 'reload-no-source'});

  f.resolve(null); f.event('catalog'); f.event('catalog'); await flush();
  assert.equal(f.held, 0);
  assert.equal(f.loads.length, 1);
  // A late committed event while explicitNull is active cannot reacquire from stale stats.
  f.engine({type: 'committed', id: 'pasture', layer: 'dev', rev: 'one'});
  assert.equal(f.held, 0);
  assert.equal(f.leases.length, 1);

  f.resolve(f.entry('one')); f.event('catalog'); await flush();
  assert.equal(f.loads.length, 2);
  assert.equal(f.sources.at(-1).rev, 'one');
  assert.equal(f.held, 1);
  assert.equal(f.leases.length, 2);
  f.manager.dispose();
  assert.equal(f.held, 0);
});

test('quarantine followed by removal, repeated nulls, and reload-no-source settles overlay and allows exact re-add', async () => {
  const f = fixture(), log = overlayStub(f.win);
  let cleared = 0;
  f.handle.clearQuarantine = () => { cleared++; f.engine({type: 'reload-no-source'}); };
  f.resolve(f.entry('one')); await f.mount();
  assert.equal(f.held, 1);
  f.engine({type: 'quarantine', id: 'pasture', layer: 'dev', rev: 'one', reason: 'slow-frames'});
  assert.equal(f.held, 0);
  assert.equal(log.created[0].quarantined(), true);

  f.resolve(null); f.event('catalog'); f.event('catalog'); await flush();
  assert.equal(log.track.at(-1), null);
  assert.equal(f.held, 0);
  assert.equal(f.loads.length, 1);

  log.created[0].reload();
  assert.equal(cleared, 1);
  assert.deepEqual(log.events.at(-1), {type: 'reload-no-source'});
  assert.equal(f.held, 0);

  f.resolve(f.entry('one')); f.event('catalog'); await flush();
  assert.equal(f.loads.length, 2);
  assert.equal(f.held, 1);
  assert.equal(log.track.at(-1), 'one');
  assert.equal(log.created[0].quarantined(), false);
  f.manager.dispose();
  assert.equal(f.held, 0);
});

test('an unknown ground id looks up the default ground pack, warns once and never remounts onto the same ground', async t => {
  const warn = t.mock.method(console, 'warn', () => {});
  const f = fixture('retired-ground'); await f.mount();
  assert.equal(f.mountOptions.groundId, 'retired-ground', 'the renderer receives the id as requested');
  assert.deepEqual(f.calls.find(c => c[0] === 'resolve'), ['resolve','gallery','pasture']);
  assert.equal(warn.mock.callCount(), 1);
  const message = warn.mock.calls[0].arguments.join(' ');
  assert.ok(message.includes('retired-ground') && message.includes('pasture'));
  for (const id of ['pasture', 'another-retired-ground', 'retired-ground']) {
    f.request(id); await f.manager.ensureMounted(); await flush();
  }
  assert.equal(f.mounts, 1); assert.equal(f.disposed, false);
  f.request('neutral'); await f.manager.ensureMounted(); await flush();
  assert.equal(f.mounts, 2);
  f.manager.dispose();
});
test('a scenery module without a ground registry still mounts the requested id', async t => {
  const warn = t.mock.method(console, 'warn', () => {});
  const f = fixture('retired-ground', {registry: false}); await f.mount();
  assert.equal(f.mounts, 1); assert.equal(f.mountOptions.groundId, 'retired-ground');
  assert.deepEqual(f.calls.find(c => c[0] === 'resolve'), ['resolve','gallery','retired-ground']);
  assert.equal(warn.mock.callCount(), 0);
  f.manager.dispose();
});
