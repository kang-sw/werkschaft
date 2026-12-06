const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const code = fs.readFileSync(path.join(__dirname, '../assets/dashboard-shader-pack-feed.js'), 'utf8');
const catalogPath = '/api/scenery/packs';
const settle = () => new Promise(setImmediate);
const plain = value => JSON.parse(JSON.stringify(value));
function deferred() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return {promise, resolve, reject};
}
function entry(rev = 'a', extras = {}) {
  return {id:'midwater', name:'Midwater', rev, layer:'official', slots:['companionStage'],
    shadows:[], files:['shader-pack.json', 'world.glsl', 'mesh.json', 'noise.png', 'foam.webp'], ...extras};
}
function catalog(devFolders = 0, packs = [entry()]) {
  return {rev:'catalog', devFolders, packs, errors:[]};
}
function response(body, status = 200) {
  return {ok:status >= 200 && status < 300, status,
    json:async () => typeof body === 'string' ? JSON.parse(body) : body,
    text:async () => typeof body === 'string' ? body : JSON.stringify(body),
    blob:async () => ({body})};
}
function boot(options = {}) {
  const timers = new Map();
  const calls = [], streams = [], channels = [], decoded = [], revoked = [], images = [];
  let current = catalog();
  let handler = async url => {
    if (url === catalogPath) return response(current);
    if (url.includes('/shader-pack.json')) return response('{"schema":"ws-shader-pack/v1"}');
    if (url.includes('mesh.json')) return response('{"positions":[]}');
    return response(url.includes('.glsl') ? 'void main() {}' : 'image bytes');
  };
  const w = {
    fetch:(url, init) => { calls.push({url, init}); return handler(url, init); },
    location:{protocol:options.protocol || "http:", host:"localhost:1234"},
    setTimeout:(fn, delay) => { const id = {}; timers.set(id, {fn, delay}); return id; },
    clearTimeout:id => timers.delete(id),
    WebSocket:class {
      constructor(url) { this.url = url; this.sent = []; this.closed = false; streams.push(this); }
      send(value) { this.sent.push(JSON.parse(value)); }
      emit(name, value = null) { this.raw(name, JSON.stringify(value)); }
      raw(name, data) { let value; try { value = JSON.parse(data); } catch (_) { this.onmessage({data}); return; } this.onmessage({data:JSON.stringify({event:name, data:value})}); }
      close() { this.closed = true; }
    },
    BroadcastChannel:class {
      constructor(name) { this.name = name; this.messages = []; this.closed = false; channels.push(this); }
      postMessage(value) { this.messages.push(value); }
      receive(value = {type:'catalog'}) { this.onmessage({data:value}); }
      close() { this.closed = true; }
    },
    createImageBitmap:async (blob, decodeOptions) => {
      const image = {bitmap:true, blob};
      decoded.push({blob, options:plain(decodeOptions), image}); return image;
    },
    URL:{createObjectURL:blob => 'blob:' + blob.body, revokeObjectURL:url => revoked.push(url)},
    Image:class {
      constructor() { images.push(this); }
      set src(value) { this.url = value; if (options.imageFailure) this.onerror(); else this.onload(); }
    }
  };
  if (options.fallbackImages) delete w.createImageBitmap;
  if (options.noChannel) delete w.BroadcastChannel;
  w.top = w;
  const module = {exports:{}};
  vm.runInNewContext(code, {window:w, module});
  return {timers, retry:() => { const [id, timer] = timers.entries().next().value; timers.delete(id); timer.fn(); return timer.delay; }, w, feed:w.WsShaderPackFeed, module, calls, streams, channels, decoded, revoked, images,
    setCatalog:value => { current = value; }, setHandler:value => { handler = value; },
    catalogCalls:() => calls.filter(call => call.url === catalogPath).length};
}

test('script is lazy, exports the contract and shares the top-window instance in either load order', () => {
  const h = boot();
  assert.equal(h.calls.length, 0); assert.equal(h.streams.length, 0); assert.equal(h.channels.length, 0);
  assert.equal(h.feed.catalog(), null); assert.equal(h.calls.length, 0);
  assert.equal(h.module.exports, h.feed);
  assert.deepEqual(Object.keys(h.feed).sort(), ['acquire', 'catalog', 'load', 'refresh', 'resolve', 'subscribe']);
  const frame = {top:h.w}, module = {exports:{}};
  vm.runInNewContext(code, {window:frame, module});
  assert.equal(frame.WsShaderPackFeed, h.feed); assert.equal(module.exports, h.feed);
  vm.runInNewContext(code, {window:frame});
  assert.equal(frame.WsShaderPackFeed, h.feed);
  const top = {}, child = {top};
  vm.runInNewContext(code, {window:child});
  assert.equal(child.WsShaderPackFeed, top.WsShaderPackFeed);
  top.top = top;
  vm.runInNewContext(code, {window:top});
  assert.equal(top.WsShaderPackFeed, child.WsShaderPackFeed);
  const isolated = {};
  Object.defineProperty(isolated, 'top', {get() { throw new Error('cross origin'); }});
  vm.runInNewContext(code, {window:isolated});
  assert.equal(typeof isolated.WsShaderPackFeed.resolve, 'function');
});

test('resolve, subscribe, acquire and refresh share one initial flight; first catalog notifies before resolution', async () => {
  const h = boot(), pending = deferred(), seen = [], cat = catalog();
  h.setHandler(() => pending.promise);
  assert.equal(h.feed.resolve('companionStage', 'midwater'), undefined);
  const off = h.feed.subscribe(value => seen.push(value)), release = h.feed.acquire();
  const one = h.feed.refresh(), two = h.feed.refresh();
  assert.equal(one, two);
  await Promise.resolve();
  assert.equal(h.catalogCalls(), 1); assert.equal(seen.length, 0);
  assert.equal(h.calls[0].init.cache, 'no-store');
  const done = one.then(value => { assert.equal(seen.length, 1); assert.equal(seen[0].catalog, value); return value; });
  pending.resolve(response(cat));
  assert.equal(await done, cat);
  assert.equal(seen[0].type, 'catalog'); assert.equal(h.feed.catalog(), cat);
  assert.equal(h.feed.resolve('companionStage', 'midwater'), cat.packs[0]);
  assert.equal(h.feed.resolve('gallery', 'midwater'), null);
  assert.equal(h.feed.resolve('companionStage', 'missing'), null);
  await settle(); assert.equal(h.catalogCalls(), 1);
  off(); release();
});

test('each lazy entry point can independently start the first catalog', async () => {
  for (const method of ['resolve', 'subscribe', 'acquire', 'refresh']) {
    const h = boot(), seen = [];
    let cleanup;
    if (method === 'resolve') h.feed.resolve('gallery', 'missing');
    else if (method === 'subscribe') cleanup = h.feed.subscribe(value => seen.push(value));
    else if (method === 'acquire') cleanup = h.feed.acquire();
    else await h.feed.refresh();
    await settle();
    assert.equal(h.catalogCalls(), 1, method); assert.ok(h.feed.catalog(), method);
    if (method === 'subscribe') assert.equal(seen[0].type, 'catalog');
    if (cleanup) cleanup();
  }
});

test('loads all revision-tagged files, decodes images without conversion, and caches a promise per pack revision', async () => {
  const h = boot(), pack = entry('r /?'), first = h.feed.load(pack);
  assert.equal(h.feed.load({...pack}), first);
  const source = await first;
  assert.equal(h.catalogCalls(), 0);
  assert.deepEqual(plain(source.manifest), {schema:'ws-shader-pack/v1'});
  assert.equal(source.manifestText, '{"schema":"ws-shader-pack/v1"}');
  assert.equal(source.id, pack.id); assert.equal(source.rev, pack.rev); assert.equal(source.layer, pack.layer);
  assert.deepEqual(plain(source.text), {'world.glsl':'void main() {}', 'mesh.json':'{"positions":[]}'});
  assert.deepEqual(Object.keys(source.images).sort(), ['foam.webp', 'noise.png']);
  assert.equal(source.images['noise.png'], h.decoded.find(item => item.blob.body === 'image bytes').image);
  assert.equal(h.decoded.length, 2);
  h.decoded.forEach(item => assert.deepEqual(item.options, {premultiplyAlpha:'none', colorSpaceConversion:'none'}));
  assert.deepEqual(h.calls.map(call => call.url).sort(), [
    '/api/scenery/packs/midwater/shader-pack.json?rev=r%20%2F%3F',
    ...['world.glsl', 'mesh.json', 'noise.png', 'foam.webp'].map(file => '/api/scenery/packs/midwater/files/' + file + '?rev=r%20%2F%3F')
  ].sort());
  assert.equal(await h.feed.load(pack), source); assert.equal(h.calls.length, 5);
  const second = h.feed.load(entry('next'));
  assert.notEqual(second, first); assert.equal((await second).rev, 'next'); assert.equal(h.calls.length, 10);
  const oldAgain = h.feed.load(pack);
  assert.notEqual(oldAgain, first); await oldAgain; assert.equal(h.calls.length, 15);
  await h.feed.load(entry('encoded', {id:'name /?', files:['shader-pack.json', 'a /?.glsl']}));
  assert.equal(h.calls.at(-1).url, '/api/scenery/packs/name%20%2F%3F/files/a%20%2F%3F.glsl?rev=encoded');
});

test('byte-identical overrides and removals load the current layer rather than cached source identity', async () => {
  const h = boot(), official = entry('same');
  const first = h.feed.load(official);
  assert.equal((await first).layer, 'official');
  assert.equal(h.feed.load({...official}), first, 'same identity still deduplicates');
  const override = h.feed.load({...official, layer:'dev'});
  assert.notEqual(override, first);
  assert.equal((await override).layer, 'dev');
  const restored = h.feed.load(official);
  assert.notEqual(restored, override);
  assert.equal((await restored).layer, 'official');
  assert.equal(h.calls.length, 15, 'one complete load per layer transition');
});

test('fallback image decoding revokes object URLs on both success and failure', async () => {
  const h = boot({fallbackImages:true}), source = await h.feed.load(entry());
  assert.equal(h.images.length, 2); assert.equal(h.revoked.length, 2);
  assert.equal(source.images['noise.png'], h.images[0]); assert.equal(h.images[0].url, h.revoked[0]);
  const bad = boot({fallbackImages:true, imageFailure:true});
  await assert.rejects(bad.feed.load(entry()), /failed to decode/);
  assert.equal(bad.revoked.length, 2);
});

test('failed HTTP, network, JSON and decode loads are evicted and retryable', async () => {
  for (const failure of ['http', 'network', 'manifest', 'decode']) {
    const h = boot();
    if (failure === 'http') h.setHandler(async () => response({error:'specific route error'}, 404));
    if (failure === 'network') h.setHandler(async () => { throw new Error('offline'); });
    if (failure === 'manifest') h.setHandler(async () => response('{broken'));
    if (failure === 'decode') h.w.createImageBitmap = async () => { throw new Error('decode error'); };
    const first = h.feed.load(entry());
    await assert.rejects(first, failure === 'http' ? /midwater: specific route error/ : undefined);
    const second = h.feed.load(entry()); assert.notEqual(second, first);
    await assert.rejects(second);
    h.setHandler(async url => response(url.includes('shader-pack.json') ? '{}' : 'bytes'));
    h.w.createImageBitmap = async () => ({bitmap:true});
    assert.equal((await h.feed.load(entry())).id, 'midwater');
  }
});

test('an old failed flight cannot evict the newer cached revision, and mutable entries are captured at load time', async () => {
  const h = boot(), pending = deferred(), pack = entry('old', {files:['shader-pack.json']});
  h.setHandler(url => url.endsWith('rev=old') ? pending.promise : Promise.resolve(response('{}')));
  const old = h.feed.load(pack);
  pack.rev = 'new'; pack.layer = 'dev';
  const newer = h.feed.load(pack);
  assert.equal((await newer).layer, 'dev');
  pending.resolve(response({error:'gone'}, 404));
  await assert.rejects(old, /gone/);
  assert.equal(h.feed.load(pack), newer);
  const captured = entry('before', {files:['shader-pack.json']});
  const source = h.feed.load(captured); captured.rev = 'after'; captured.layer = 'installed';
  assert.equal((await source).rev, 'before'); assert.equal((await source).layer, 'official');
});

test('409 on manifest or multiple files names the pack, refreshes catalog once, and does not cache rejection', async () => {
  for (const manifestConflict of [true, false]) {
    const h = boot(), next = catalog(0, [entry('new')]);
    h.setHandler(async url => {
      if (url === catalogPath) return response(next);
      if (url.includes('shader-pack.json') && !manifestConflict) return response('{}');
      return response({error:'shader pack revision changed'}, 409);
    });
    const first = h.feed.load(entry());
    await assert.rejects(first, /midwater: shader pack revision changed/);
    await settle(); assert.equal(h.catalogCalls(), 1); assert.equal(h.feed.catalog(), next);
    const retry = h.feed.load(entry()); assert.notEqual(retry, first);
    await assert.rejects(retry); await settle(); assert.equal(h.catalogCalls(), 2);
  }
});

test('catalog failures propagate on refresh, stay lazy-safe, and permit a later retry', async () => {
  const h = boot();
  h.setHandler(async () => response({error:'catalog unavailable'}, 503));
  h.feed.resolve('gallery', 'missing');
  await assert.rejects(h.feed.refresh(), /catalog unavailable/);
  assert.equal(h.feed.catalog(), null);
  h.setHandler(async () => response(catalog()));
  await h.feed.refresh(); assert.equal(h.catalogCalls(), 2);
  h.setHandler(async () => ({ok:false, status:502, json:async () => { throw new Error('not JSON'); }}));
  await assert.rejects(h.feed.refresh(), /request failed \(502\)/);
  assert.ok(h.feed.catalog());
});

test('WebSocket requires Dev folders and an acquire; release, refreshed catalog and stale callbacks respect lifetime', async () => {
  const h = boot(), off = h.feed.subscribe(() => {});
  await h.feed.refresh(); assert.equal(h.streams.length, 0);
  const release = h.feed.acquire(); assert.equal(h.streams.length, 0);
  h.setCatalog(catalog(1)); await h.feed.refresh();
  assert.equal(h.streams.length, 1); assert.equal(h.streams[0].url, 'ws://localhost:1234/api/scenery/packs/events');
  const extra = h.feed.acquire(); release(); release(); assert.equal(h.streams[0].closed, false);
  extra(); extra(); assert.equal(h.streams[0].closed, true);
  h.streams[0].emit('scenery-pack-catalog', {rev:'stale'});
  await settle(); assert.equal(h.catalogCalls(), 2);
  const again = h.feed.acquire(); assert.equal(h.streams.length, 2);
  h.setCatalog(catalog(0)); await h.feed.refresh(); assert.equal(h.streams[1].closed, true);
  again(); off();
  const early = boot(), pending = deferred();
  early.setHandler(() => pending.promise);
  const drop = early.feed.acquire(); drop(); pending.resolve(response(catalog(1)));
  await settle(); assert.equal(early.streams.length, 0);
  const subscriberOnly = boot(); subscriberOnly.setCatalog(catalog(1));
  const unsubscribe = subscriberOnly.feed.subscribe(() => {});
  await settle(); assert.equal(subscriberOnly.streams.length, 0); unsubscribe();
});

test('revision applies authoritative inventory before notification; error and catalog events fan out and malformed JSON is ignored', async () => {
  const h = boot(), cat = catalog(1), seen = [];
  h.setCatalog(cat);
  const release = h.feed.acquire(), off = h.feed.subscribe(value => {
    if (value.type === 'revision') {
      assert.equal(h.feed.resolve('companionStage', 'midwater').rev, 'b');
      assert.equal(h.feed.resolve('companionStage', 'midwater').layer, 'dev');
    }
    seen.push(value);
  });
  await h.feed.refresh();
  const s = h.streams[0], revision = {id:'midwater', rev:'b', layer:'dev', previousRev:'a', files:['world.glsl']};
  h.setCatalog(catalog(1, [entry('b', {layer:'dev'})]));
  s.emit('scenery-pack', revision);
  await settle();
  assert.equal(cat.packs[0].rev, 'a'); assert.deepEqual(plain(seen.at(-1)), {type:'revision', event:revision});
  const error = {id:'midwater', file:'world.glsl', message:'invalid shader'};
  s.emit('scenery-pack-error', error); assert.deepEqual(plain(seen.at(-1)), {type:'error', event:error});
  const before = seen.length, calls = h.catalogCalls();
  for (const name of ['scenery-pack', 'scenery-pack-error', 'scenery-pack-catalog']) {
    s.raw(name, '{broken'); s.raw(name, 'null');
  }
  await settle(); assert.equal(seen.length, before); assert.equal(h.catalogCalls(), calls);
  const next = catalog(1, [entry('c')]); h.setCatalog(next);
  s.emit('scenery-pack-catalog', {rev:'new'});
  await settle(); assert.equal(h.catalogCalls(), calls + 1); assert.equal(seen.at(-1).catalog, next);
  release(); off();
});

test('unregistering the final Dev folder retires a connecting socket and closes it only after open', async () => {
  const h = boot(); h.setCatalog(catalog(1));
  const release = h.feed.acquire(); await h.feed.refresh();
  const socket = h.streams[0]; socket.readyState = 0;
  h.setCatalog(catalog(0)); await h.feed.refresh();
  assert.equal(socket.closed, false, 'do not abort the WebSocket handshake');
  const count = h.catalogCalls();
  socket.emit('scenery-pack-catalog', {rev:'retired'}); await settle();
  assert.equal(h.catalogCalls(), count, 'retired stream cannot publish');
  socket.readyState = 1; socket.onopen(); assert.equal(socket.closed, true);
  socket.onclose(); assert.equal(h.timers.size, 0, 'closing retired socket cannot reconnect');
  release();
});

test('an open after errors refreshes once to catch missed revisions without refreshing on initial open', async () => {
  const h = boot(); h.setCatalog(catalog(1));
  const release = h.feed.acquire(); await settle();
  const s = h.streams[0]; s.onopen(); await settle(); assert.equal(h.catalogCalls(), 1);
  s.emit("ping"); assert.deepEqual(s.sent, [{event:"pong"}]);
  s.onerror(); s.onclose(); assert.equal(h.timers.size, 1);
  assert.equal(h.retry(), 1000);
  h.streams[1].onopen(); h.streams[1].onopen();
  await settle(); assert.equal(h.catalogCalls(), 2);
  h.streams[1].onclose(); release(); assert.equal(h.timers.size, 0); s.onopen(); await settle(); assert.equal(h.catalogCalls(), 2);
});

test('public refresh broadcasts, receiving tabs refresh without rebroadcast, and zero owners close channels', async () => {
  const h = boot(), off = h.feed.subscribe(() => {});
  await settle(); const channel = h.channels[0];
  assert.equal(channel.name, 'ws-shader-pack-catalog'); assert.equal(channel.messages.length, 0);
  await h.feed.refresh(); assert.deepEqual(plain(channel.messages), [{type:'catalog'}]);
  const next = catalog(0, [entry('other-tab')]); h.setCatalog(next);
  channel.receive(); await settle();
  assert.equal(h.catalogCalls(), 3); assert.equal(h.feed.catalog(), next); assert.equal(channel.messages.length, 1);
  const release = h.feed.acquire(); off(); off(); assert.equal(channel.closed, false);
  release(); release(); assert.equal(channel.closed, true);
  await h.feed.refresh(); const temporary = h.channels.at(-1);
  assert.notEqual(temporary, channel); assert.equal(temporary.messages.length, 1); assert.equal(temporary.closed, true);
  const again = h.feed.acquire(); assert.equal(h.channels.at(-1).closed, false); again();
  assert.equal(h.channels.at(-1).closed, true);
  const noChannel = boot({noChannel:true}); await noChannel.feed.refresh(); assert.ok(noChannel.feed.catalog());
});

test('throwing listeners are isolated and repeated callbacks have independent, idempotent subscriptions', async () => {
  const h = boot(); let count = 0;
  const bad = h.feed.subscribe(() => { throw new Error('listener failed'); });
  const listener = () => { count++; }, one = h.feed.subscribe(listener), two = h.feed.subscribe(listener);
  await h.feed.refresh(); assert.equal(count, 2);
  one(); one(); await h.feed.refresh(); assert.equal(count, 3);
  two(); bad(); assert.equal(h.channels[0].closed, true);
});

test('secure page uses wss and retries back off until open; no folders cancel pending retry', async () => {
 const h = boot({protocol:'https:'}); h.setCatalog(catalog(1));
 const release = h.feed.acquire(); await settle();
 assert.equal(h.streams[0].url, 'wss://localhost:1234/api/scenery/packs/events');
 h.streams[0].onclose(); assert.equal(h.retry(), 1000);
 h.streams[1].onclose(); assert.equal(h.retry(), 2000);
 h.streams[2].onclose();
 h.setCatalog(catalog(0)); await h.feed.refresh();
 assert.equal(h.timers.size, 0); release();
});

test('revision file additions load once after catalog and never reuse an incomplete inventory', async () => {
  const h = boot(); h.setCatalog(catalog(1));
  const release = h.feed.acquire(); await h.feed.refresh();
  const pending = deferred(), seen = [], loads = [];
  let identity = 'a';
  const off = h.feed.subscribe(value => {
    seen.push(value.type);
    const pack = h.feed.resolve('companionStage', 'midwater');
    if (pack.rev !== identity) { identity = pack.rev; loads.push(h.feed.load(pack)); }
  });
  h.setHandler(async url => url === catalogPath ? pending.promise :
    response(url.includes('shader-pack.json') ? {passes:[{frag:'new.glsl'}]} : 'new shader'));
  const next = entry('b', {files:['shader-pack.json', 'new.glsl']});
  h.streams[0].emit('scenery-pack', {id:'midwater', rev:'b', layer:'official', files:['new.glsl']});
  await Promise.resolve();
  assert.equal(h.feed.resolve('companionStage', 'midwater').rev, 'a');
  assert.equal(loads.length, 0);
  pending.resolve(response(catalog(1, [next]))); await settle();
  h.streams[0].emit('scenery-pack-catalog', {}); await settle();
  assert.equal(loads.length, 1);
  assert.equal((await loads[0]).text['new.glsl'], 'new shader');
  assert.equal(h.calls.filter(c => c.url.includes('/files/new.glsl')).length, 1);
  assert.deepEqual(seen.slice(0, 2), ['catalog', 'revision']);
  const incomplete = await h.feed.load({...next, files:['shader-pack.json']});
  const complete = await h.feed.load(next);
  assert.notEqual(complete, incomplete); assert.equal(complete.text['new.glsl'], 'new shader');
  release(); off();
});

test('failed revision catalog leaves old inventory until a later catalog reconciles', async () => {
  const h = boot(); h.setCatalog(catalog(1));
  const release = h.feed.acquire(); await h.feed.refresh();
  const seen = [], off = h.feed.subscribe(value => seen.push(value.type));
  h.setHandler(async () => response({}, 503));
  h.streams[0].emit('scenery-pack', {id:'midwater', rev:'b', layer:'official'});
  await settle(); assert.equal(h.feed.resolve('companionStage', 'midwater').rev, 'a');
  assert.deepEqual(seen, []);
  h.setHandler(async () => response(catalog(1, [entry('b')])));
  h.streams[0].emit('scenery-pack-catalog', {}); await settle();
  assert.equal(h.feed.resolve('companionStage', 'midwater').rev, 'b');
  assert.deepEqual(seen, ['catalog']); release(); off();
});

test('revision during a stale catalog flight waits for fresh inventory before publishing', async () => {
  const h = boot(); h.setCatalog(catalog(1));
  const release = h.feed.acquire(); await h.feed.refresh();
  const stale = deferred(), fresh = deferred(), seen = [];
  let requests = 0;
  h.setHandler(() => ++requests === 1 ? stale.promise : fresh.promise);
  const off = h.feed.subscribe(value => seen.push(value));
  const flight = h.feed.refresh();
  await Promise.resolve();
  const revision = {id:'midwater', rev:'b', layer:'official', files:['new.glsl']};
  h.streams[0].emit('scenery-pack', revision);
  h.streams[0].emit('scenery-pack-catalog', {rev:'changed'});
  stale.resolve(response(catalog(1)));
  await settle();
  assert.equal(requests, 2, 'event must not deduplicate onto a pre-event response');
  assert.equal(h.feed.resolve('companionStage', 'midwater').rev, 'a');
  assert.equal(seen.length, 0, 'do not publish the stale response');
  const next = catalog(1, [entry('b', {files:['shader-pack.json', 'new.glsl']})]);
  fresh.resolve(response(next));
  await flight; await settle();
  assert.deepEqual(seen.map(value => value.type), ['catalog', 'revision']);
  assert.equal(seen[0].catalog, next);
  assert.deepEqual(plain(seen[1].event), revision);
  assert.deepEqual(plain(h.feed.resolve('companionStage', 'midwater').files), next.packs[0].files);
  release(); off();
});

test('catalog invalidation during a failed flight retries and applies removal', async () => {
  const h = boot(); h.setCatalog(catalog(1));
  const release = h.feed.acquire(); await h.feed.refresh();
  const stale = deferred(), next = catalog(0, []);
  let requests = 0;
  h.setHandler(() => ++requests === 1 ? stale.promise : Promise.resolve(response(next)));
  const flight = h.feed.refresh();
  await Promise.resolve();
  h.streams[0].emit('scenery-pack-catalog', {rev:'removed'});
  stale.reject(new Error('old request disconnected'));
  assert.equal(await flight, next);
  assert.equal(requests, 2);
  assert.equal(h.feed.resolve('companionStage', 'midwater'), null);
  assert.equal(h.streams[0].closed, true);
  release();
});
