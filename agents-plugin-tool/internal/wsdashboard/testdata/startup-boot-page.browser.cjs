// Run by the TestStartupBootPage*Browser tests: argv is the origin whose daemon
// restarts, WS_STARTUP_BOOT_FIXTURE its control origin and the page's timings.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');

const [base] = process.argv.slice(2);
const cfg = JSON.parse(process.env.WS_STARTUP_BOOT_FIXTURE);
const A = '/s/livesession', B = '/s/livepeer';

async function control(name, value = '') {
  const res = await fetch(`${cfg.control}/${name}?v=${encodeURIComponent(value)}`);
  assert.equal(res.status, 204, `fixture control ${name}`);
}

// recorder runs in every document before its own scripts, over the fake clock.
// The delays a boot page arms tell when a poll was answered and what follows.
function recorder() {
  const rec = window.__rec = { id: String(Math.random()), delays: [], fetches: 0, errors: [], messages: [] };
  const arm = window.setTimeout, load = window.fetch;
  window.setTimeout = function (fn, ms, ...rest) { rec.delays.push(ms); return arm.call(window, fn, ms, ...rest); };
  window.fetch = function (...args) { rec.fetches++; return load.apply(window, args); };
  window.addEventListener('error', e => rec.errors.push(String(e.message)));
  window.addEventListener('unhandledrejection', e => rec.errors.push(String(e.reason)));
  document.addEventListener('securitypolicyviolation', e => rec.errors.push('CSP ' + e.violatedDirective));
  window.addEventListener('message', e => {
    if (e.data && e.data.wsShell) rec.messages.push({ kind: e.data.wsShell, shown: e.data.shown, fromParent: e.source === window.parent });
  });
}

async function open(browser, theme) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: 'block' });
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
  const page = await context.newPage();
  applyDefaultTimeouts(page);
  await page.clock.install();
  await page.addInitScript(recorder);
  const t = { page, theme, errors: [], navigations: [] };
  page.on('pageerror', e => t.errors.push(e.message));
  page.on('response', res => {
    if (res.request().isNavigationRequest()) t.navigations.push({ path: new URL(res.url()).pathname, status: res.status() });
  });
  return t;
}

// pause stops the page's clock: from here timers fire only through runFor. The
// clock still runs during the call and must not pass the target, so it jumps.
async function pause(page) { await page.clock.pauseAt(await page.evaluate(() => Date.now() + 10_000)); }

// probe evaluates in target, or answers null while target is between documents.
async function probe(target, fn, arg) {
  try { return await target.evaluate(fn, arg); } catch (e) {
    if (/Execution context was destroyed|Cannot find context|Frame was detached|frame got detached/i.test(e.message)) return null;
    throw e;
  }
}

const readBoot = stallMs => {
  const el = id => document.getElementById(id);
  if (!el('startup-boot') || document.readyState !== 'complete' || !window.__rec) return null;
  return {
    id: window.__rec.id, errors: window.__rec.errors, fetches: window.__rec.fetches,
    polls: window.__rec.delays.filter(ms => ms !== stallMs),
    stage: el('startup-stage').dataset.stage, label: el('startup-stage').textContent, step: el('startup-step').textContent,
    mode: el('startup-progress').dataset.mode, now: el('startup-progress').getAttribute('aria-valuenow'),
    fill: el('startup-progress-fill').style.width, hint: !el('startup-hint').hidden,
    background: getComputedStyle(document.body).backgroundColor, width: el('startup-boot').getBoundingClientRect().width,
  };
};
const boot = target => probe(target, readBoot, cfg.stallMs);

// booted waits for a boot document other than id whose first poll was answered.
async function booted(target, id) {
  let state;
  await waitUntil('a boot page that answered its first poll', async () => {
    state = await boot(target);
    return { ok: !!state && state.id !== id && state.polls.length > 0, detail: JSON.stringify(state) };
  });
  return state;
}

// polled fires the armed poll and waits for its answer, which arms the next
// one. It answers null when the page reloaded instead.
async function polled(page, target, before) {
  await page.clock.runFor(before.polls.at(-1));
  let state;
  await waitUntil('the poll answer or a reload', async () => {
    const doc = await probe(target, () => window.__rec && window.__rec.id);
    if (doc && doc !== before.id) { state = null; return true; }
    state = await boot(target);
    return { ok: !!state && state.id === before.id && state.polls.length > before.polls.length, detail: JSON.stringify(state) };
  });
  return state;
}

// shown describes the frame the production shell shows, or answers null while
// that frame has no document element yet.
const shown = page => page.evaluate(() => {
  const s = window.WsShellState && window.WsShellState(), on = s && s.on;
  if (!on) return null;
  const w = on.el.contentWindow, d = on.el.contentDocument, box = on.el.getBoundingClientRect();
  if (!d || !d.documentElement) return null;
  return {
    rid: on.rid, ready: on.ready, settingsSent: on.settingsSent, shownSent: on.shownSent, inert: on.el.inert,
    frames: document.querySelectorAll('#frames > iframe').length, wanted: !!s.want, visible: box.width > 0 && box.height > 0,
    mark: window.__mark, address: location.pathname,
    doc: w.__rec && w.__rec.id, docRid: d.documentElement.getAttribute('data-rid'), boot: !!d.getElementById('startup-boot'),
    swappable: typeof w.wsPrepareSessionSwap === 'function', messages: (w.__rec && w.__rec.messages) || [],
    ready_: window.__rec.messages.filter(m => m.kind === 'ready').length,
  };
});

// session waits until the shell drives rid's real page: it posted ready, and
// got the shell's settings and shown messages in the document now loaded.
async function session(page, rid) {
  let state;
  await waitUntil('the real session page of ' + rid, async () => {
    state = await probe({ evaluate: () => shown(page) });
    const got = kind => !!state && state.messages.some(m => m.fromParent && m.kind === kind && (kind !== 'shown' || m.shown === true));
    return { ok: !!state && state.rid === rid && state.docRid === rid && !state.boot && state.swappable && state.ready && !state.inert &&
      !state.wanted && got('settings') && got('shown'), detail: JSON.stringify(state) };
  });
  return state;
}

const frameAt = (page, pathname) => {
  const frame = page.frames().find(f => f !== page.mainFrame() && f.parentFrame() === page.mainFrame() && new URL(f.url()).pathname === pathname);
  assert.ok(frame, 'no shell frame at ' + pathname);
  return frame;
};
async function shellFrame(page, pathname) {
  await waitUntil('the shell frame at ' + pathname, () => page.frames().some(f => f.parentFrame() === page.mainFrame() && f.url().startsWith(base + pathname)));
  return frameAt(page, pathname);
}

// restartUnderFrame has the shell reload its session frame into a restarting
// daemon, with the clock paused.
async function restartUnderFrame(t) {
  const { page } = t;
  await page.goto(base + A);
  await session(page, 'livesession');
  await page.evaluate(() => { window.__mark = 'same shell'; });
  await pause(page);
  await control('restart', 'agents');
  t.navigations.length = 0;
  await page.evaluate(() => window.WsShellHost.reloadFrame());
  const frame = await shellFrame(page, A);
  return { frame, state: await booted(frame) };
}

async function shot(t, name) {
  if (!cfg.shots) return;
  fs.mkdirSync(cfg.shots, { recursive: true });
  await t.page.screenshot({ path: path.join(cfg.shots, `${name}-${t.theme}.png`) });
}

function clean(t, state) {
  assert.deepEqual(t.errors, [], 'uncaught page errors');
  if (state) assert.deepEqual(state.errors, [], 'boot page errors and CSP violations');
}

const BACKGROUND = { dark: 'rgb(20, 21, 24)', light: 'rgb(243, 243, 240)' };
const pick = (page, href) => page.evaluate(href => {
  const a = document.createElement('a');
  a.href = href;
  document.body.append(a); a.click(); a.remove();
}, href);

const scenarios = {
  async recovery(browser) {
    for (const theme of ['dark', 'light']) {
      const t = await open(browser, theme), { page } = t;
      let { frame, state } = await restartUnderFrame(t);
      const view = await shown(page);
      assert.deepEqual([view.boot, view.visible, view.inert, view.rid, view.mark], [true, true, false, 'livesession', 'same shell'], 'the shell shows the boot page in its frame');
      assert.deepEqual(t.navigations, [{ path: A, status: 503 }]);
      assert.deepEqual([state.stage, state.step, state.mode, state.now, state.hint], ['agents', `4 / ${cfg.total}`, 'determinate', '4', true]);
      assert.equal(state.background, BACKGROUND[theme], 'the inline style applies under the page CSP');
      assert.ok(state.width > 200, 'the card has a box: ' + state.width);
      assert.deepEqual(state.polls, [cfg.pollMs]);
      await shot(t, 'shell-frame');

      const waiting = async (stage, step, mode) => {
        state = await polled(page, frame, state);
        assert.ok(state, 'reloaded while the daemon was not ready');
        assert.deepEqual([state.stage, state.step, state.mode, state.polls.at(-1)], [stage, step, mode, cfg.pollMs]);
      };
      await control('stage', 'server');
      await waiting('server', `5 / ${cfg.total}`, 'determinate');
      const measured = state.label;
      await control('stage', 'cutover');
      await waiting('cutover', '', 'indeterminate');
      assert.notEqual(state.label, measured, 'a cutover shows the generic copy');
      assert.deepEqual([state.now, state.fill], [null, '']);
      await control('unreachable', 'on');
      await waiting('', '', 'indeterminate');
      await control('unreachable', 'off');
      await control('abort');
      await waiting('cutover', '', 'indeterminate');
      // The successor of the aborted daemon answers on the same origin.
      await control('restart', 'index');
      await waiting('index', `6 / ${cfg.total}`, 'determinate');
      clean(t, state);

      await control('ready');
      state = await polled(page, frame, state);
      assert.ok(state, 'reloaded on the first 200');
      assert.deepEqual([state.stage, state.polls.at(-1)], ['ready', cfg.minMs]);
      assert.equal(t.navigations.length, 1, 'no reload before the delay is over');
      const before = await shown(page);
      await page.clock.resume();
      const real = await session(page, 'livesession');
      assert.notEqual(real.doc, before.doc);
      assert.ok(real.ready_ > before.ready_, 'the real page posted ready');
      assert.deepEqual([real.mark, real.frames, real.address], ['same shell', 1, A], 'the shell was not reloaded');
      assert.deepEqual(t.navigations, [{ path: A, status: 503 }, { path: A, status: 200 }], 'one reload recovers the frame');
      clean(t);
      await page.context().close();
    }
    console.log('PASS boot page in the shell frame: stages, cutover, lost connection, abort, one reload, ready/settings/shown');
  },

  async switch(browser) {
    // The daemon is still starting: B's frame gets a boot page of its own.
    let t = await open(browser, 'dark'), page = t.page;
    const first = await restartUnderFrame(t);
    clean(t, first.state);
    await pick(page, B);
    const frame = await shellFrame(page, B);
    const state = await booted(frame);
    assert.equal(page.frames().some(f => f.url().startsWith(base + A)), false, "A's boot frame is gone");
    clean(t, state);
    await control('ready');
    await page.clock.resume();
    let real = await session(page, 'livepeer');
    assert.deepEqual([real.mark, real.frames, real.address], ['same shell', 1, B]);
    assert.deepEqual(t.navigations, [{ path: A, status: 503 }, { path: B, status: 503 }, { path: B, status: 200 }]);
    clean(t);
    await page.context().close();

    // The daemon is ready before A's boot page noticed: B loads directly.
    t = await open(browser, 'light'); page = t.page;
    await restartUnderFrame(t);
    await control('ready');
    await pick(page, B);
    await shellFrame(page, B);
    assert.equal(page.frames().some(f => f.url().startsWith(base + A)), false, "A's boot frame is gone");
    await page.clock.resume();
    real = await session(page, 'livepeer');
    assert.deepEqual([real.mark, real.frames, real.address], ['same shell', 1, B]);
    assert.deepEqual(t.navigations, [{ path: A, status: 503 }, { path: B, status: 200 }], "A's boot page never reloads");
    clean(t);
    await page.context().close();
    console.log('PASS switching sessions leaves the boot page before and after the daemon is ready');
  },

  async backoff(browser) {
    const t = await open(browser, 'light'), { page } = t;
    await control('restart', 'agents');
    await control('flapping', 'on');
    await pause(page);
    await page.goto(base + A);
    let state = await booted(page);
    assert.equal(state.background, BACKGROUND.light);
    await shot(t, 'tab');

    // held readies the daemon and answers how long /health stayed 200 before
    // the page reloaded onto the next startup.
    const held = async () => {
      await control('ready');
      const id = state.id;
      let ms = 0;
      state = await polled(page, page, state);
      while (state) {
        assert.equal(state.stage, 'ready');
        ms += state.polls.at(-1);
        state = await polled(page, page, state);
      }
      state = await booted(page, id);
      assert.equal(state.stage, 'agents', 'the reload landed on the next startup');
      return ms;
    };
    const count = () => page.evaluate(key => sessionStorage.getItem(key).split(':')[0], cfg.storeKey);
    for (let i = 0; i < 5; i++) {
      assert.equal(await held(), cfg.minMs * 2 ** i, `reload ${i + 1}`);
      assert.equal(await count(), String(i + 1));
      assert.equal(t.navigations.length, i + 2, 'one navigation per reload');
    }
    await page.clock.fastForward(cfg.resetMs);
    await waitUntil('the poll after the quiet minute', async () => {
      const next = await boot(page);
      const ok = !!next && next.id === state.id && next.polls.length > state.polls.length;
      if (ok) state = next;
      return ok;
    });
    assert.equal(await held(), cfg.minMs, 'a quiet minute resets the delay');
    assert.equal(await count(), '1');
    assert.ok(t.navigations.every(n => n.path === A && n.status === 503), JSON.stringify(t.navigations));
    clean(t, state);

    // The daemon stays up: the tab becomes the real shell and session.
    const reloads = t.navigations.length;
    await control('flapping', 'off');
    await control('ready');
    await page.clock.resume();
    await session(page, 'livesession');
    assert.deepEqual(t.navigations.slice(reloads), [{ path: A, status: 200 }, { path: A, status: 200 }], 'the shell and its frame load once');
    clean(t);
    await page.context().close();
    console.log('PASS rapid reloads back off 500/1000/2000/4000/8000 ms, reset after a quiet minute, and recover');
  },

  async opaque(browser) {
    const t = await open(browser, 'dark'), { page } = t;
    await page.goto(base + A);
    await session(page, 'livesession');
    await pause(page);
    await control('restart', 'agents');
    t.navigations.length = 0;
    // As a preview card does, the session page holds an opaque-origin frame.
    const src = A + '/fs/cap/boot-fixture/index.html';
    await frameAt(page, A).evaluate(src => new Promise(resolve => {
      const el = document.createElement('iframe');
      el.setAttribute('sandbox', 'allow-scripts');
      el.addEventListener('load', resolve, { once: true });
      el.src = src;
      document.body.append(el);
    }), src);
    const frame = page.frames().find(f => f.url() === base + src);
    assert.ok(frame, 'the sandboxed frame loaded');
    const opaque = () => frame.evaluate(() => {
      let storage = 'readable';
      try { void window.sessionStorage; } catch (e) { storage = e.name; }
      return { origin: window.origin, storage, delays: window.__rec.delays, fetches: window.__rec.fetches };
    });
    const state = await boot(frame);
    assert.ok(state, 'the frame shows the boot page');
    assert.deepEqual([state.stage, state.step, state.mode, state.hint, state.background], ['agents', `4 / ${cfg.total}`, 'determinate', false, BACKGROUND.dark]);
    // The script would poll before the load event. With no request and no timer
    // outstanding, nothing is left that could poll or reload later.
    const inert = { origin: 'null', storage: 'SecurityError', delays: [], fetches: 0 };
    assert.deepEqual(await opaque(), inert);
    await control('ready');
    await page.clock.fastForward(cfg.resetMs);
    assert.deepEqual(await opaque(), inert, 'still inert once the daemon is ready');
    assert.equal((await boot(frame)).id, state.id, 'the frame kept its document');
    assert.deepEqual(t.navigations, [{ path: src, status: 503 }]);
    clean(t, state);
    await page.context().close();
    console.log('PASS an opaque-origin boot frame neither errors, polls nor reloads');
  },
};

(async () => {
  const browser = await chromium.launch({ headless: true });
  try { await scenarios[cfg.scenario](browser); } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
