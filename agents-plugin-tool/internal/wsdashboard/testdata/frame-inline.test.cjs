const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const CSS = 'wb-frame-0123456789ab.css', JS = 'wb-frame-abcdef012345.js';
const SRCDOC = '<!doctype html><html><head><link rel="stylesheet" href="' + CSS + '"></head><body><p>x</p><script src="' + JS + '"></script></body></html>';

// load runs the real dashboard-frame-inline.js in a vm with a fake fetch.
function load(files, opts = {}) {
  const calls = [];
  const window = {};
  const context = {
    window, Map, Date, Promise, URL, clearTimeout() {}, setTimeout() { return 1; },
    doc: { baseURI: 'http://127.0.0.1:1/s/page' },
    fetch(url, init) {
      calls.push([url, init]);
      const name = url.split('/').pop(), f = files[name];
      if (opts.reject) return Promise.reject(new Error('net'));
      if (!f) return Promise.resolve({ ok: false, headers: { get: () => '' }, text: async () => '' });
      return Promise.resolve({ ok: f.ok !== false, headers: { get: () => f.type }, text: async () => f.body });
    },
  };
  window.fetch = context.fetch;
  vm.createContext(context);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-frame-inline.js'), context);
  return { context, window, calls };
}
const tick = () => new Promise((r) => setImmediate(r));
const good = { [CSS]: { type: 'text/css', body: 'p{color:red}' }, [JS]: { type: 'text/javascript', body: 'window.k=1;' } };

test('a cold asset keeps the original srcdoc, starts one fetch, and a later mount inlines both', async () => {
  const { window, calls } = load(good);
  assert.equal(window.wbFrameSrcdoc(SRCDOC), SRCDOC, 'cold: unchanged, never blocks the mount');
  assert.equal(calls.length, 2);
  await tick(); await tick();
  const out = window.wbFrameSrcdoc(SRCDOC);
  assert.ok(out.includes('<style>p{color:red}</style>'));
  assert.ok(out.includes('<script>window.k=1;</script>'));
  assert.ok(!out.includes('wb-frame-'), 'no external reference remains');
  assert.equal(calls[0][1].credentials, 'same-origin');
});

test('one fetch per URL however many frames mount', async () => {
  const { window, calls } = load(good);
  for (let i = 0; i < 30; i++) window.wbFrameSrcdoc(SRCDOC);
  await tick(); await tick();
  for (let i = 0; i < 30; i++) window.wbFrameSrcdoc(SRCDOC);
  assert.equal(calls.length, 2, 'css and js fetched once each');
});

test('closing tags and the comment opener cannot leave their element', async () => {
  const { window } = load({
    [CSS]: { type: 'text/css', body: '/* </STYLE><b> */ p{}' },
    [JS]: { type: 'text/javascript', body: 'var s="</script><i>"; var c="<!-- x";' },
  });
  window.wbFrameSrcdoc(SRCDOC); await tick(); await tick();
  const out = window.wbFrameSrcdoc(SRCDOC);
  assert.equal((out.match(/<\/style/gi) || []).length, 1, 'only the wrapper closes the style');
  assert.equal((out.match(/<\/script/gi) || []).length, 1, 'only the wrapper closes the script');
  assert.ok(!out.includes('<!--'), 'no comment opener inside the script');
  assert.ok(out.includes('<\\/STYLE>') && out.includes('<\\/script>') && out.includes('<\\!--'));
});

test('a failed or non-asset response falls back to the files by name and retries only after a pause', async () => {
  let r = load({}, { reject: true });
  r.window.wbFrameSrcdoc(SRCDOC); await tick(); await tick();
  assert.equal(r.window.wbFrameSrcdoc(SRCDOC), SRCDOC, 'network failure: original srcdoc');
  const n = r.calls.length; r.window.wbFrameSrcdoc(SRCDOC);
  assert.equal(r.calls.length, n, 'negative cache suppresses an immediate refetch');
  r = load({ [CSS]: { type: 'text/html', body: '<html>login</html>' }, [JS]: { type: 'text/javascript', body: 'x', ok: false } });
  r.window.wbFrameSrcdoc(SRCDOC); await tick(); await tick();
  assert.equal(r.window.wbFrameSrcdoc(SRCDOC), SRCDOC, 'wrong content type or non-2xx is never inlined');
});

test('only the exact framedDoc tags are replaced, never author markup', async () => {
  const { window, calls } = load(good);
  const author = '<p><link rel="stylesheet" href="https://evil/x.css"><script src="wb-frame-zzzz.js"></script><script src="/s/' + JS + '"></script><link rel="stylesheet" href="wb-frame-0123456789ab.css" media="x"></p>';
  assert.equal(window.wbFrameSrcdoc(author), author);
  assert.equal(calls.length, 0, 'lookalikes cause no fetch');
  assert.equal(window.wbFrameSrcdoc('<p>plain</p>'), '<p>plain</p>');
  assert.equal(window.wbFrameSrcdoc(undefined), undefined);
});

test('frameInlineWait settles on the missing assets only and is null once warm', async () => {
  const { window, context, calls } = load(good);
  const p = { getAttribute: (k) => (k === 'data-srcdoc' ? SRCDOC : null) };
  const wait = vm.runInContext('frameInlineWait', context)(p);
  assert.ok(wait, 'cold document has an outstanding wait');
  await wait;
  assert.equal(vm.runInContext('frameInlineWait', context)(p), null, 'warm: nothing to wait for');
  assert.equal(vm.runInContext('frameInlineWait', context)({ getAttribute: () => '<p>x</p>' }), null);
  assert.equal(calls.length, 2);
});

test('host assets are inlined in the shell page: none may hold a literal closing script tag or comment opener', () => {
  // The shell page carries these files as inline <script> text, so a literal
  // "</script" in a string ends the whole script early (ticket 261123 Phase 3
  // soak: every frame stayed a placeholder).
  for (const [pkg, name] of [['wsdashboard', 'dashboard-frame-inline.js'], ['wsdashboard', 'dashboard-frames.js'], ['wsdashboard', 'dashboard-shell-bridge.js'], ['wswhiteboard', 'panel-diff.js'], ['wswhiteboard', 'doc-frame.js']]) {
    const src = readAssetSource(pkg, name);
    assert.ok(!/<\/script/i.test(src), name + ' holds a literal </script');
    assert.ok(!/<!--/.test(src), name + ' holds a literal <!--');
  }
});

test('frames.js mounts the inlined srcdoc with the sandbox unchanged and never allows same-origin', () => {
  const frames = readAssetSource('wsdashboard', 'dashboard-frames.js');
  assert.match(frames, /typeof frameSrcdoc === "function" \? frameSrcdoc\(sd\) : sd/);
  const all = ['dashboard-frame-inline.js', 'dashboard-frames.js'].map((n) => readAssetSource('wsdashboard', n)).join('\n').replace(/^\s*\/\/.*$/gm, '');
  assert.ok(!/allow-same-origin/.test(all), 'inlining adds no sandbox capability');
  const diff = readAssetSource('wswhiteboard', 'panel-diff.js');
  assert.match(diff, /wbFrameSrcdoc/);
});

// mountSlice's one-time cold wait, run from the real dashboard-frames.js.
function sliceCtx(wait) {
  const mounted = [], timers = [], posts = [];
  const context = {
    frames: [],
    shHidden: false, shStaged: false, mountList: [], mountTask: false, mountTimer: 0, mountGen: 0, frameSizes: new Map(), frameSizeFrame: 0,
    performance: { now: () => 0 }, setTimeout(fn) { timers.push(fn); return timers.length; }, clearTimeout() {}, cancelAnimationFrame() {}, frameShown: () => true, frameNear: () => true, mountFrame(p) { mounted.push(p); }, frameInlineWait: wait,
    q(selector) { return selector.includes('data-mockup-src') ? [] : context.frames; }, postDoc(f, m) { posts.push([f, m.wbDoc, m.paused]); }, frameReveal() {},
  };
  vm.createContext(context);
  const src = readAssetSource('wsdashboard', 'dashboard-frames.js');
  const fn = (n) => src.match(new RegExp('\\n  function ' + n + '\\([\\s\\S]*?\\n  \\}\\n'))[0];
  vm.runInContext(fn('mountSlice') + fn('syncMockupFrames') + fn('pauseDocFrames'), context);
  return { context, mounted, timers, posts };
}

test('mountSlice waits once for cold frame assets, then mounts whether the fetch worked or failed', async () => {
  for (const settle of ['resolve', 'reject']) {
    let release, calls = 0;
    const { context, mounted } = sliceCtx(() => { calls++; return calls === 1 ? new Promise((res, rej) => { release = settle === 'resolve' ? res : rej; }) : null; });
    context.mountList = ['a', 'b'];
    context.mountSlice();
    assert.deepEqual(mounted, [], 'nothing mounts while the assets are pending');
    assert.equal(context.mountTask, true, 'the pending wait holds the mount task');
    release(settle === 'reject' ? new Error('x') : undefined);
    await tick();
    assert.deepEqual(mounted, ['a', 'b'], 'mounting resumes after the wait (' + settle + ')');
    assert.equal(calls, 2, 'the wait is asked again after it settles');
  }
});

test('a hide during the cold wait drops the list and the stale resume starts nothing', async () => {
  // Only the first ask is cold; with the mountGen guard removed the stale
  // resume would see a warm cache and mount the show's list ('c') itself.
  let release, asks = 0;
  const { context, mounted } = sliceCtx(() => (++asks === 1 ? new Promise((res) => { release = res; }) : null));
  context.mountList = ['a'];
  context.mountSlice();
  context.shHidden = true; context.pauseDocFrames(true);
  context.shHidden = false; context.pauseDocFrames(false);
  context.mountList = ['c']; // a show's own paced mount list
  release();
  await tick();
  assert.deepEqual(mounted, [], 'the stale callback does not run a second slice chain');
  assert.equal(asks, 1, 'the stale callback never asked again');
  assert.equal(context.mountList.length, 1, 'the new list is untouched by the stale callback');
  context.mountSlice();
  assert.deepEqual(mounted, ['c'], "the show's own chain mounts its list exactly once");
});

test('a show asks every live frame to report its height, even one that missed the pause', () => {
  const { context, posts } = sliceCtx(() => null);
  const loading = { id: 'loading' }, paused = { id: 'paused' };
  context.frames = [loading, paused];
  context.pauseDocFrames(true);
  assert.deepEqual(posts.map((p) => p[1] + ':' + p[2]), ['pause:true', 'pause:true'], 'a hide only pauses');
  posts.length = 0;
  context.pauseDocFrames(false);
  assert.deepEqual(posts.map((p) => [p[0].id, p[1]]),
    [['loading', 'pause'], ['loading', 'size'], ['paused', 'pause'], ['paused', 'size']],
    'each frame gets pause:false then a size request, paused or not');
});

test('fetched asset text with replacement patterns is inlined verbatim', async () => {
  const body = 'var a="$$ $& $` $\' $1";';
  const { window } = load({ [CSS]: { type: 'text/css', body: 'p::after{content:"$$ $& $`"}' }, [JS]: { type: 'text/javascript', body } });
  window.wbFrameSrcdoc(SRCDOC); await tick(); await tick();
  const out = window.wbFrameSrcdoc(SRCDOC);
  assert.ok(out.includes('<script>' + body + '</script>'), 'script text is not treated as a replacement pattern');
  assert.ok(out.includes('<style>p::after{content:"$$ $& $`"}</style>'), 'style text is not treated as a replacement pattern');
});
