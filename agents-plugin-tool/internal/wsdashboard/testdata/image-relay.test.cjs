'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const read = name => readAssetSource('wsdashboard', name);
const postDoc = read('dashboard-layout-answers.js').match(/^  function postDoc\([\s\S]*?^  \}/m)[0];
const source = [read('dashboard-session-scope.js'), postDoc, read('dashboard-frames.js'),
  read('dashboard-session-swap.js'), read('dashboard-frontend-dump-collect.js')].join('\n');
const image = (n, rid = 'old') => '/s/' + rid + '/image?path=%2Ftmp%2F' + n + '.png&v=12.3';
const attachment = '/s/old/attachment/0123456789abcdef-1.png';
const flush = () => new Promise(resolve => setImmediate(resolve));

// Both the headers and the body can outlive abort. Release them independently
// so a late promise is observable even after a new session has bound.
function dashboard({ cap = false } = {}) {
  const observers = [], boots = [];
  const requests = [], frames = [], events = {}, messages = [], fragments = [], navigation = [];
  const doc = { addEventListener(type, fn) { (events[type] ||= []).push(fn); } };
  const c = vm.createContext({
    doc, AbortController, URL, performance, framed: true, worktree: '', mode: 'live', rid: 'old', shHidden: false,
    root: { getAttribute: () => 'kind' }, history: { replaceState() {} }, region: () => null,
    location: { href: 'https://host/s/old', replace: url => navigation.push(url), reload: () => navigation.push('reload') },
    WsShell: { src: m => m.path }, pageHidden: () => doc.hidden || c.shHidden,
    addEventListener(type, fn) { if (type === 'message') messages.push(fn); },
    inBoard: f => f.isConnected, convoFrame: () => false, routerFrame: () => false,
    q: sel => sel.startsWith('iframe.doc-frame') ? frames.filter(f => f.isConnected) : [],
    boardLandingRetire() {}, frameCapReset() {}, frameNext: {}, topicRO: null,
    setTimeout() { return 1; }, clearTimeout() {}, shPost() {}, waitForCancelLeave: async () => {},
    resetSession() { c.sessionEpoch++; c.disposeDocFrames(); },
    fetch(url, options) {
      const headers = Promise.withResolvers();
      if (url.includes('/fragment?')) {
        fragments.push({ url, options, answer: rid => headers.resolve({
          ok: true, json: async () => ({ v: 1, kind: 'kind', boot: { rid } })
        }) });
      } else {
        const body = Promise.withResolvers();
        const req = { url, options, body, reject: headers.reject, reading: false,
          respond(type = 'image/png', extra = {}) {
            headers.resolve({ ok: true, headers: { get: () => type },
              blob() { req.reading = true; return body.promise; }, ...extra });
          },
          complete() { req.respond(); body.resolve(new Blob([url], { type: 'image/png' })); }
        };
        requests.push(req);
      }
      return headers.promise;
    }
  });
  c.window = c;
  vm.runInContext(source, c);
  if (cap) {
    doc.body = {};
    c.onSessionBoot = fn => boots.push(fn);
    c.requestAnimationFrame = () => 1;
    c.MutationObserver = class {
      constructor(fn) { this.fn = fn; observers.push(this); }
      observe() { this.live = true; }
      disconnect() { this.live = false; }
    };
    vm.runInContext(read('dashboard-frame-cap.js'), c);
  }
  c.applySwap = a => { c.rid = a.boot.rid; return true; };
  c.sessionAfterPaint = fn => { c.afterPaint = fn; };
  function frame(...allowed) {
    const key = 'frame-' + frames.length;
    const attrs = { 'data-doc-key': key, 'data-doc': key, 'data-relay': allowed.join(' ') };
    const replies = [];
    const f = { attrs, replies, isConnected: true, getAttribute: name => attrs[name],
      contentWindow: { postMessage(m) { replies.push(m); } }, remove() { f.isConnected = false; },
      nodeType: 1, matches: sel => sel === 'iframe.doc-frame',
      ask(id = 0, href = allowed[id], docKey = key, source = f.contentWindow) {
        for (const fn of messages) fn({ source, data: { wbDoc: 'img', href, id, docKey } });
      } };
    frames.push(f);
    c.frameWins.set(f.contentWindow, f);
    return f;
  }
  function hidden(value) {
    doc.hidden = value;
    for (const fn of events['ws-page-visibility']) fn();
  }
  // Register frames as mountFrame does, then deliver child removals to the
  // frame cap's one live observer without going through unmountFrame. The page
  // load runs no boot hooks; a swap does (boot).
  function track() { frames.filter(f => f.isConnected).forEach(f => c.frameCapMount(f)); }
  function boot() { boots.forEach(fn => fn()); }
  const live = () => observers.filter(o => o.live);
  function removed(...rows) {
    assert.equal(live().length, 1);
    live()[0].fn([{ type: 'childList', addedNodes: [], removedNodes: rows }]);
  }
  return { c, frame, hidden, track, boot, live, observers, removed, requests, fragments, navigation, state: () => ({ ...c.WsImageRelayState() }),
    swap: rid => c.swapSession({ rid, path: '/s/' + rid }) };
}

test('three slots span headers and bodies, with FIFO refill on success and errors', async () => {
  const { frame, requests, state } = dashboard();
  const urls = Array.from({ length: 6 }, (_, i) => image(i));
  const f = frame(...urls);
  urls.forEach((_, i) => f.ask(i));
  assert.deepEqual(requests.map(r => r.url), urls.slice(0, 3));
  for (const r of requests) r.respond();
  await flush();
  assert.ok(requests.every(r => r.reading));
  assert.equal(requests.length, 3);
  assert.equal(state().queued, 3);
  requests[1].body.reject(Error('body'));
  await flush();
  assert.equal(requests[3].url, urls[3]);
  requests[3].reject(Error('fetch'));
  await flush();
  assert.equal(requests[4].url, urls[4]);
  requests[0].complete();
  await flush();
  assert.equal(requests[5].url, urls[5]);
  requests.forEach(r => r.complete());
  await flush();
  assert.deepEqual(f.replies.map(m => m.id), [0, 2, 4, 5]);
  assert.equal(state().active, 0);
  assert.equal(state().subscribers, 0);
});

test('a normalized URL fans out only to independently allowed frame IDs', async () => {
  const { frame, requests, state } = dashboard();
  const url = image(1), equivalent = url.replaceAll('%2F', '%2f');
  const a = frame(url), b = frame(equivalent), denied = frame(image(2));
  denied.ask(0, url);
  a.ask('0', url);
  a.ask(0, url, 'forged');
  a.ask(0, url, a.attrs['data-doc'], {});
  assert.equal(requests.length, 0);
  a.ask(); a.ask(); b.ask(); b.ask(1, equivalent);
  denied.ask(2, url);
  assert.equal(requests.length, 1);
  assert.equal(state().subscribers, 3);
  assert.equal(requests[0].url, url);
  assert.equal(requests[0].options.credentials, 'same-origin');
  assert.equal(requests[0].options.redirect, 'error');
  requests[0].complete();
  await flush();
  assert.equal(denied.replies.length, 0);
  assert.deepEqual(b.replies.map(m => m.id), [0, 1]);
  assert.equal(b.replies[0].blob, a.replies[0].blob);
  assert.equal(a.replies[0].docKey, a.attrs['data-doc']);
  assert.equal(a.replies[0].wbDoc, 'img');
  a.ask();
  assert.equal(requests.length, 1);
  frame(url).ask();
  assert.equal(requests.length, 2, 'completed blobs are not cached');
});

test('an unlisted route, foreign session image, bad status, redirect or non-image never reaches a frame', async () => {
  const { frame, requests } = dashboard();
  for (const url of [image(1, 'other'), 'https://other/image.png', attachment + '.txt', '/s/old/file?path=x.png']) {
    frame(url).ask();
  }
  assert.equal(requests.length, 0);
  for (const [type, extra] of [['text/html', {}], ['image/', {}], ['image/png', { ok: false }], ['image/png', { redirected: true }]]) {
    const a = frame(attachment), b = frame(attachment);
    a.ask(); b.ask();
    const req = requests.at(-1);
    req.respond(type, extra);
    await flush();
    assert.equal(req.reading, false);
    assert.equal(a.replies.length + b.replies.length, 0);
  }
  assert.equal(requests.length, 4);
});

test('queue dispatch and reply recheck connection, window, document and allowlist', async () => {
  const { c, frame, requests, state } = dashboard();
  for (let n = 0; n < 3; n++) frame(image(n)).ask();
  const stale = [f => f.remove(), f => c.frameWins.delete(f.contentWindow),
    f => { f.contentWindow = {}; }, f => { f.attrs['data-doc-key'] = 'other'; },
    f => { f.attrs['data-doc'] = 'other'; }, f => { f.attrs['data-relay'] = ''; }];
  const queued = stale.map((_, i) => frame(image(i + 3)));
  const shared = stale.map(() => frame(attachment)), valid = frame(attachment);
  for (const f of [...queued, ...shared, valid]) f.ask();
  stale.forEach((change, i) => change(queued[i]));
  requests[0].complete();
  await flush();
  assert.equal(requests[3].url, attachment);
  assert.equal(state().queued, 0);
  assert.equal(state().subscribers, 3 + shared.length);
  stale.forEach((change, i) => change(shared[i]));
  requests[3].complete();
  await flush();
  assert.equal(valid.replies.length, 1);
  for (const f of [...queued, ...shared]) {
    assert.equal(f.replies.length, 0);
    assert.equal(f.wbRelayAsked[0], undefined);
  }
});

test('a moved frame can reuse its ID before the previous Window settles', async () => {
  const { c, frame, requests, state } = dashboard();
  const f = frame(image(1));
  f.ask();
  const replies = [];
  f.contentWindow = { postMessage: m => replies.push(m) };
  c.frameWins.set(f.contentWindow, f);
  f.ask();
  assert.equal(requests[0].options.signal.aborted, true);
  assert.equal(requests.length, 2);
  requests[0].complete();
  await flush();
  assert.equal(replies.length, 0);
  assert.equal(state().subscribers, 1);
  requests[1].complete();
  await flush();
  assert.equal(replies.length, 1);
});

test('a cancelled fetch permits retry and terminal ID history stays bounded', async () => {
  const { c, frame, requests } = dashboard();
  const f = frame(image(0));
  f.ask();
  requests[0].reject(Object.assign(Error(), { name: 'AbortError' }));
  await flush();
  assert.equal(f.wbRelayAsked[0], undefined);
  const limit = c.RELAY_SUBSCRIBER_LIMIT;
  for (let i = 0; i < limit; i++) f.ask(i, image(0));
  requests[1].complete();
  await flush();
  f.ask(limit, image(0));
  requests[2].complete();
  await flush();
  assert.equal(Object.keys(f.wbRelayAsked).length, limit);
  assert.equal(f.wbRelayAsked[0], undefined);
  assert.equal(f.wbRelayAsked[limit], true);
});

test('switch pauses before draft save through fragment application, including visibility wakes', async () => {
  const { c, frame, hidden, requests, fragments, state, swap } = dashboard();
  const saved = Promise.withResolvers(), applied = Promise.withResolvers(), saves = [];
  c.saveDraft = () => { saves.push([c.rid, c.sessionEpoch, state().paused, requests[0].options.signal.aborted]); return saved.promise; };
  c.applySwap = a => { c.rid = a.boot.rid; return applied.promise; };
  const old = frame(image(0), image(1), image(2), image(3));
  for (let i = 0; i < 4; i++) old.ask(i);
  requests[0].respond();
  await flush();
  assert.equal(requests[0].reading, true);
  swap('next');
  assert.deepEqual(saves, [['old', 0, true, true]]);
  assert.ok(requests.every(r => r.options.signal.aborted));
  assert.deepEqual(state(), { generation: 1, paused: true, active: 3, queued: 0, subscribers: 0, aborts: 3, drops: 0 });
  assert.deepEqual(Object.keys(old.wbRelayAsked), []);
  old.ask();
  assert.equal(old.wbRelayAsked[0], undefined);
  assert.equal(state().drops, 1);
  assert.equal(fragments.length, 0);
  saved.resolve(true);
  await flush();
  assert.equal(c.sessionEpoch, 1);
  assert.equal(fragments.length, 1);
  assert.equal(old.isConnected, false);
  old.ask();
  frame(image('late')).ask();
  assert.equal(state().subscribers, 0);
  fragments[0].answer('next');
  await flush();
  const next = frame(image(0, 'next'), image(1, 'next'), image(2, 'next'));
  assert.equal(c.rid, 'next');
  hidden(true); hidden(false);
  next.ask();
  assert.equal(next.wbRelayAsked[0], undefined);
  assert.equal(state().paused, true);
  applied.resolve(true);
  await flush();
  assert.equal(state().paused, false);
  for (let i = 0; i < 3; i++) next.ask(i);
  assert.equal(requests.length, 3);
  assert.equal(state().queued, 3);
  requests[1].reject(Error('abort'));
  await flush();
  assert.equal(requests.length, 4);
  assert.equal(state().active, 3);
  requests[0].complete(); requests[2].complete();
  await flush();
  assert.equal(requests.length, 6);
  assert.equal(old.replies.length, 0);
  assert.equal(state().active, 3);
  requests.slice(3).forEach(r => r.complete());
  await flush();
  assert.equal(state().active, 0);
  assert.deepEqual(next.replies.map(m => m.id), [0, 1, 2]);
});

test('a surviving frame retries after hide, and a late old body cannot erase the replacement job', async () => {
  const { c, frame, hidden, requests, state } = dashboard();
  const f = frame(image(0));
  f.ask();
  requests[0].respond();
  await flush();
  hidden(true);
  f.ask();
  assert.equal(f.wbRelayAsked[0], undefined);
  assert.equal(state().aborts, 1);
  hidden(false);
  assert.equal(f.replies.pop().wbDoc, 'size');
  f.ask();
  assert.equal(state().active, 2);
  requests[0].complete();
  await flush();
  assert.equal(f.replies.length, 0);
  assert.equal(state().active, 1);
  assert.equal(state().subscribers, 1);
  assert.equal(f.wbRelayAsked[0], true);
  frame(image(0)).ask();
  assert.equal(requests.length, 2);
  requests[1].complete();
  await flush();
  assert.equal(f.replies.length, 1);
  assert.deepEqual({ ...c.WsDumpCollect.perfOf(c).imageRelay }, state());
});

test('unmount removes pending subscriptions immediately and aborts only the last owner', async () => {
  const { c, frame, requests, state } = dashboard();
  const a = frame(image(0), image(3)), b = frame(image(0));
  a.ask(); b.ask();
  frame(image(1)).ask(); frame(image(2)).ask(); a.ask(1);
  assert.equal(state().queued, 1);
  c.unmountFrame(a, true);
  assert.equal(state().queued, 0);
  assert.equal(state().subscribers, 3);
  assert.equal(requests[0].options.signal.aborted, false);
  c.unmountFrame(b, true);
  assert.equal(requests[0].options.signal.aborted, true);
  assert.equal(state().subscribers, 2);
  const replacement = frame(image(0));
  replacement.ask();
  requests[1].complete();
  await flush();
  requests[0].complete();
  await flush();
  assert.equal(state().subscribers, 2);
  requests[3].complete();
  await flush();
  assert.equal(replacement.replies.length, 1);
  c.disposeDocFrames();
  assert.equal(requests[2].options.signal.aborted, true);
  assert.equal(state().subscribers, 0);
  assert.equal(state().active, 1);
});

test('direct row removal drops orphaned subscriptions at mutation delivery', async () => {
  const { c, frame, track, removed, requests, state } = dashboard({ cap: true });
  const board = frame(image(0), image(3)), convo = frame(image(0));
  c.convoFrame = f => f === convo && f.isConnected;
  c.convoFrameAllowed = () => true;
  const lone = frame(image(1)), moved = frame(image(2));
  track();
  board.ask(); convo.ask(); lone.ask(); moved.ask(); board.ask(1);
  assert.equal(requests.length, 3);
  assert.equal(state().queued, 1);

  removed(moved);
  assert.equal(state().subscribers, 5, 'a moved frame is still connected');

  board.remove();
  removed(board);
  assert.equal(state().queued, 0, 'the queued orphan leaves the queue');
  assert.equal(state().subscribers, 3);
  assert.equal(requests[0].options.signal.aborted, false, 'the conversation still shares it');
  assert.deepEqual(Object.keys(board.wbRelayAsked), []);

  convo.remove(); lone.remove();
  removed(convo, lone);
  assert.deepEqual(requests.map(r => r.options.signal.aborted), [true, true, false]);
  assert.equal(state().subscribers, 1);
  assert.equal(state().active, 3, 'an aborted body holds its slot until it settles');
  removed(convo, lone);
  assert.equal(state().aborts, 2);

  const replacement = frame(image(0));
  replacement.ask();
  assert.equal(requests.length, 3);
  assert.equal(state().queued, 1);
  board.isConnected = true;
  board.ask(1);
  assert.equal(state().queued, 2, 'a returning frame can ask again');
  requests[0].complete();
  await flush();
  assert.equal(requests[3].url, image(0));
  requests[1].reject(Object.assign(Error(), { name: 'AbortError' }));
  await flush();
  assert.equal(requests[4].url, image(3));
  requests.slice(2).forEach(r => r.complete());
  await flush();
  assert.equal(state().active, 0);
  assert.equal(state().subscribers, 0);
  assert.deepEqual([replacement, board, moved].map(f => f.replies.length), [1, 1, 1]);
  assert.equal(convo.replies.length + lone.replies.length, 0);
});

test('one live removal observer serves the page load and each swap', () => {
  const { c, frame, track, boot, live, observers, removed, requests } = dashboard({ cap: true });
  const first = frame(image(0)), kept = frame(image(2));
  track();
  assert.equal(live().length, 1, 'mounting alone installs it');
  first.ask(); first.remove(); removed(first);
  assert.equal(requests[0].options.signal.aborted, true);

  // The swap's reset tears it down; its mounts and boot hooks share one more.
  kept.remove();
  c.frameCapReset();
  assert.equal(live().length, 0);
  const next = frame(image(1));
  track(); boot(); boot();
  assert.equal(live().length, 1);
  assert.equal(observers.length, 2);
  next.ask(); next.remove(); removed(next);
  assert.equal(requests[1].options.signal.aborted, true);
});

test('overflow bounds queued URLs and shared subscribers separately without suppressing a retry', async () => {
  const { c, frame, requests, state } = dashboard();
  const last = c.RELAY_QUEUE_LIMIT + 3;
  for (let i = 0; i < last; i++) frame(image(i)).ask();
  const another = frame(image(last));
  another.ask();
  assert.equal(state().queued, c.RELAY_QUEUE_LIMIT);
  assert.equal(another.wbRelayAsked[0], undefined);
  assert.equal(state().drops, 1);
  requests[1].complete();
  await flush();
  another.ask();
  assert.equal(another.wbRelayAsked[0], true);
  const fan = frame(image(0));
  const limit = c.RELAY_SUBSCRIBER_LIMIT - state().subscribers;
  for (let i = 0; i <= limit; i++) fan.ask(i, image(0));
  assert.equal(state().subscribers, c.RELAY_SUBSCRIBER_LIMIT);
  assert.equal(state().drops, 2);
  assert.equal(fan.wbRelayAsked[limit], undefined);
  assert.equal(requests.length, 4);
  requests[2].complete();
  await flush();
  fan.ask(limit, image(0));
  assert.equal(fan.wbRelayAsked[limit], true);
  assert.equal(state().drops, 2);
});

test('supersede, cancel and shell fallback keep a stale fragment from reopening admission', async () => {
  const { c, swap, frame, fragments, requests, navigation, state } = dashboard();
  swap('one');
  frame(image(0)).ask();
  assert.equal(requests.length, 0, 'a switch can precede the first relay');
  await flush();
  swap('two');
  await flush();
  fragments[0].answer('one');
  await flush();
  assert.equal(state().paused, true);
  await swap('');
  fragments[1].answer('two');
  await flush();
  assert.deepEqual(navigation, ['reload']);
  assert.equal(state().paused, true);
  const shell = dashboard();
  const f = shell.frame(image(0));
  f.ask();
  await shell.c.wsPrepareCancelLeave('three');
  assert.equal(shell.requests[0].options.signal.aborted, true);
  assert.equal(f.wbRelayAsked[0], undefined);
  f.ask();
  assert.equal(shell.requests.length, 1);
});
