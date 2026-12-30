const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const source = readAssetSource('wsdashboard', 'dashboard.js');
const streamInputSource = readAssetSource('wsdashboard', 'dashboard-stream-input.js');
const streamBlock = source.match(/\n  var sseOn = [\s\S]*?\n  \/\/ showRegions applies/)[0];

function streamWorld(opts = {}) {
  let now = 0;
  let timerId = 0;
  let randValue = opts.rand ?? 0.5;
  const timers = [];
  const sockets = [];
  const probes = [];
  const banners = [];
  const swaps = [];
  const handlers = {};

  const ctx = {
    shell: false,
    framed: false,
    shHidden: false,
    worktree: '',
    mode: 'session',
    rid: 'rid1',
    heldNow: 'board.1',
    doc: { addEventListener(type, fn) { handlers[type] = fn; } },
    AbortController,
    window: {},
    location: { protocol: 'http:', host: 'isolated.invalid' },
    q: () => [],
    wsT: k => k,
    trackerLost() {},
    boardReturnEnd() {},
    boardReturnShown() {},
    held: () => ctx.heldNow,
    banner: text => banners.push(text),
    pageHidden: () => false,
    swap: (...args) => swaps.push(args),
    hiddenRegions: {},
    boardLatest: null,
    boardReturnTimer: 0,
    boardReturnFresh: false,
    railAttention: null,
    WsRail: null,
    streamConnected: false,
    streamBaselines: Object.create(null),
    onSessionReset() {},
    sessionRaf(fn) { fn(); },
    flushRegionApplies() {},
    applyRegions(updates) { updates.forEach(ev => swaps.push([ev.name, ev.hash, ev.html])); },
    tlHold() {},
    apScan() {},
    boardSaveReload() {},
    boardInputFull: () => null,
    boardInputPatch: () => null,
    treeInputFull: () => null,
    entryInputFull: () => null,
    panelInputFull: () => null,
    Math: Object.assign(Object.create(Math), { random: () => randValue }),
    setTimeout(fn, delay) {
      const id = ++timerId;
      timers.push({ id, delay, at: now + delay, fn });
      return id;
    },
    clearTimeout(id) {
      const i = timers.findIndex(t => t.id === id);
      if (i >= 0) timers.splice(i, 1);
    },
    fetch(url, options) {
      let resolve;
      let reject;
      const promise = new Promise((a, b) => { resolve = a; reject = b; });
      probes.push({ url, options, resolve, reject, cancelled: false });
      return promise;
    },
    WebSocket: function (url) {
      this.url = url;
      this.close = () => { this.closed = true; if (this.onclose) this.onclose(); };
      this.fail = () => { if (this.onerror) this.onerror({}); if (this.onclose) this.onclose({}); };
      this.msg = (event, data = {}) => this.onmessage({ data: JSON.stringify({ event, data }) });
      sockets.push(this);
    },
  };
  ctx.window.WebSocket = ctx.WebSocket;
  vm.runInNewContext(streamInputSource + '\n' + streamBlock, ctx);
  ctx.connect();

  return {
    ctx,
    sockets,
    probes,
    banners,
    swaps,
    timers,
    setRand(v) { randValue = v; },
    shown(value) { ctx.shHidden = !value; handlers['ws-page-visibility'](); },
    advance(ms) {
      now += ms;
      for (;;) {
        const index = timers.findIndex(t => t.at <= now);
        if (index < 0) break;
        timers.splice(index, 1)[0].fn();
      }
    },
    async reply(status) {
      const probe = probes.at(-1);
      probe.resolve({
        status,
        ok: status >= 200 && status < 300,
        body: { cancel() { probe.cancelled = true; return Promise.resolve(); } },
      });
      for (let i = 0; i < 5; i++) await Promise.resolve();
    },
  };
}

test('the stream stays offline until open, including during an explicit reconnect', () => {
  const f = streamWorld(), ticks = [];
  f.ctx.syncTickTimer = () => ticks.push(f.ctx.sseOn);
  assert.equal(f.ctx.sseOn, false);
  f.sockets[0].onopen();
  assert.equal(f.ctx.sseOn, true);
  f.ctx.connect();
  assert.equal(f.sockets[0].closed, true);
  assert.equal(f.ctx.sseOn, false);
  f.ctx.connected(false); // A head swap can repeat the offline indication.
  f.sockets[1].onopen();
  assert.equal(f.ctx.sseOn, true);
  assert.deepEqual(ticks, [true, false, true]);
});

test('streamReconnectDelay computes exponential progression 1000..30000 and +/-25% jitter bounds', () => {
  const { ctx } = streamWorld();
  const mid = [0, 1, 2, 3, 4, 5, 6, 7].map(a => ctx.streamReconnectDelay(a, () => 0.5));
  assert.deepEqual(mid, [1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000]);

  const minJitter = [0, 1, 2, 3, 4, 5].map(a => ctx.streamReconnectDelay(a, () => 0));
  assert.deepEqual(minJitter, [750, 1500, 3000, 6000, 12000, 22500]);

  const maxJitter = [0, 1, 2, 3, 4, 5].map(a => ctx.streamReconnectDelay(a, () => 1));
  assert.deepEqual(maxJitter, [1250, 2500, 5000, 10000, 20000, 37500]);

  assert.equal(ctx.streamReconnectDelay(-3, () => 0.5), 1000);
  assert.equal(ctx.streamReconnectDelay(0, () => NaN), 1000);
});

test('close-path reconnects back off and do not reset on bare ws.onopen / stream open callback', () => {
  const w = streamWorld({ rand: 0.5 });
  const delays = [];

  for (const want of [1000, 2000, 4000, 8000, 16000, 30000, 30000]) {
    const sock = w.sockets.at(-1);
    sock.onopen(); // Bare socket open + stream open: callback must NOT reset backoff.
    sock.fail();
    assert.equal(w.timers.length, 1, 'single pending mainRetry timer');
    const scheduled = w.timers[0].delay;
    delays.push(scheduled);
    assert.equal(scheduled, want);
    w.advance(scheduled);
  }
  assert.deepEqual(delays, [1000, 2000, 4000, 8000, 16000, 30000, 30000]);
});

test('backoff resets on first applied stream frame or resumed ack, not on skewed/ignored frames', () => {
  const w = streamWorld({ rand: 0.5 });

  // Advance backoff twice (1000 -> 2000).
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 1000);
  w.advance(1000);
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 2000);
  w.advance(2000);

  // Healthy applied region frame resets attempt counter to 0.
  w.sockets.at(-1).onopen();
  w.sockets.at(-1).msg('region', { name: 'board', hash: 'b2', html: '<p>ok</p>' });
  assert.equal(w.swaps.length, 1);
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 1000, 'next drop after healthy region starts at base 1000ms');
  w.advance(1000);

  // Next drop without healthy frame backs off to 2000ms.
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 2000);
  w.advance(2000);

  // Resumed ack also resets attempt counter to 0.
  w.sockets.at(-1).onopen();
  w.sockets.at(-1).msg('resumed', { regions: ['board'] });
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 1000, 'next drop after resumed ack starts at base 1000ms');
  w.advance(1000);

  // If assets are skewed (with a draft held so page does not reload), regions are ignored and do not reset backoff.
  w.ctx.assetsSkewed = true;
  w.sockets.at(-1).msg('region', { name: 'board', hash: 'b3', html: '<p>skew</p>' });
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 2000, 'ignored frame while assetsSkewed must not reset backoff');
});

test('backoff resets on visibility recovery and immediate retry(connect, 0); retry guard stays intact', () => {
  const w = streamWorld({ rand: 0.5 });

  // Escalate to 2000ms.
  w.sockets.at(-1).fail();
  w.advance(1000);
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 2000);

  // Visibility hide cancels pending timer; visibility show resets attempt counter.
  w.shown(false);
  assert.equal(w.timers.length, 0);
  w.sockets.at(-1).fail();
  assert.equal(w.timers.length, 0, 'no retry scheduled while hidden');

  w.shown(true);
  assert.equal(w.timers.length, 0);
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 1000, 'visibility recovery resets backoff to base 1000ms');
  w.advance(1000);

  // Escalate again, then trigger immediate retry(connect, 0) via invalid board-topics patch.
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 2000);
  w.advance(2000);
  w.sockets.at(-1).msg('board-topics', {});
  assert.equal(w.timers.length, 1);
  assert.equal(w.timers[0].delay, 0, 'immediate retry keeps 0ms timing');
  w.advance(0);
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 1000, 'immediate retry(connect, 0) resets backoff to base 1000ms');
});

test('recheckGone keeps 3000ms probe timing and resets backoff when session recovers', async () => {
  const w = streamWorld({ rand: 0.5 });

  // Escalate backoff to 2000ms first.
  w.sockets.at(-1).fail();
  w.advance(1000);
  w.sockets.at(-1).fail();
  w.advance(2000);

  w.sockets.at(-1).msg('gone', {});
  assert.equal(w.timers[0].delay, 3000, 'gone probe keeps fixed 3000ms delay');
  w.advance(3000);
  assert.equal(w.probes.length, 1);
  await w.reply(503);
  assert.equal(w.timers[0].delay, 3000, 'transient probe failure keeps 3000ms cadence');
  w.advance(3000);
  await w.reply(200);
  w.sockets.at(-1).fail();
  assert.equal(w.timers[0].delay, 1000, 'recovery from recheckGone resets backoff to base 1000ms');
});
