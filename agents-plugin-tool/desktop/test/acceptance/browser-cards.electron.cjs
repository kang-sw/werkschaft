'use strict';
// Native browser-card checks of window-camera.electron.cjs: real cards opened
// through the dashboard's own chrome and relay, against the production
// BrowserCards. Not a harness of its own; it only runs inside that one.
//
// Evidence never holds a still, selected text, form input or page state: the
// trace keeps names, generations and numbers only. A failed query tells what
// failure() lets through, never its source, an address or a page's words.
const assert = require('node:assert/strict');
const vm = require('node:vm');

const ORIGIN = 'https://browser-card.invalid';
const DEMO = 'synthetic demo value';
// Pure channels, far from both dashboard themes. Pixels are BGRA.
const PAGE = { css: '#00ffff', bgra: [255, 255, 0, 255] };
const EDGE = { css: '#ff00ff', bgra: [255, 0, 255, 255] };
// The page's link, in its own CSS pixels.
const LINK = { left: 20, top: 20, width: 160, height: 30 };
const MENU = ['back', 'forward', 'reload', 'copy', 'cut', 'paste', 'copy-link', 'open-link', 'open-link-system', 'copy-page'];
/** Covers tried before one must hide on the slot's answer instead of the time limit. */
const COVER_TRIES = 3;

/**
 * The synthetic site. `respond` answers its requests and leaves every other
 * host to the caller (undefined); `state.broken` fails `/alpha/broken` the way
 * a lost connection does.
 */
function browserPages() {
  const state = { broken: false };
  function respond(request) {
    const url = new URL(request.url);
    if (url.origin !== ORIGIN) return undefined;
    if (url.pathname === '/alpha/broken' && state.broken) return Response.error();
    const form = url.pathname === '/alpha/form';
    const html = `<!doctype html><title>Synthetic card</title><style>
      html{background:${PAGE.css};${form ? '' : 'overflow:hidden'}} body{margin:0;${form ? 'height:4000px' : ''}}
      a{position:absolute;left:${LINK.left}px;top:${LINK.top}px;width:${LINK.width}px;height:${LINK.height}px}
      input{position:absolute;left:20px;top:900px}</style>
      <a href="${ORIGIN}/linked">synthetic link</a>${form ? '<form><input id="field" name="field"></form>' : ''}`;
    return new Response(html, { headers: { 'content-type': 'text/html; charset=utf-8', 'cache-control': 'no-store' } });
  }
  return { state, respond };
}

/** What the trace keeps of one event main sent to the dashboard. */
function traceEvent(payload) {
  const kept = { event: payload.event };
  for (const name of ['id', 'gen', 'code', 'reason', 'zoomPercent', 'x', 'y']) {
    if (payload[name] !== undefined) kept[name] = payload[name];
  }
  if (payload.event === 'snapshot') {
    kept.jpeg = typeof payload.dataUrl === 'string' && payload.dataUrl.startsWith('data:image/jpeg;base64,');
  }
  return kept;
}

/** Whether the view hid only after the slot answered for the still it was sent. */
function hidOnAnswer(trace) {
  const hide = trace.findIndex((e) => e.visible === false);
  const ready = trace.findIndex((e) => e.op === 'snapshotReady');
  if (ready < 0 || hide < ready) return false;
  const sent = trace.findIndex((e) => e.event === 'snapshot' && e.jpeg && e.gen === trace[ready].gen);
  return sent >= 0 && sent < ready;
}

/** Asserts that a show was announced before it and confirmed after it, as one generation. */
function assertReveal(trace) {
  const show = trace.findIndex((e) => e.visible === true);
  const reveal = trace.findLastIndex((e, i) => e.event === 'reveal' && i < show);
  const shown = trace.findIndex((e, i) => e.event === 'shown' && i > show);
  assert(reveal >= 0 && show > reveal && shown > show, JSON.stringify(trace));
  assert.equal(trace[shown].gen, trace[reveal].gen);
}

// The engine's own wording around code names. Any other message may quote a page.
const ENGINE_MESSAGES = [
  /^(?:[\w$.[\]]|\(\.\.\.\)|\(intermediate value\)){1,120} is not (?:a constructor|a function|iterable|defined)/,
  /^Cannot (?:read|set) properties of (?:undefined|null)(?: \((?:reading|setting) '[\w$-]{1,60}'\))?/,
  /^Failed to (?:execute|construct) '\w{1,60}'(?: on '\w{1,60}')?/,
  /^Illegal invocation$/,
];
// What can go wrong around a query. The shared until() waits through the first.
const TRANSPORT_FAILURES = ['Render frame was disposed', 'Object has been destroyed', 'could not be cloned',
  'Script failed to execute', 'stalled at'];
const STATE_NAMES = ['frame', 'web', 'bridge', 'card', 'disposed', 'bar', 'slot', 'child', 'open', 'focus', 'active', 'loaded', 'field'];
const MAX_FRAMES = 4;

/** The bounded, redacted report of a query that failed: what threw, where, and which handles were there. */
function failure({ name, message, stack, state } = {}) {
  const kind = /^[A-Za-z]{0,40}(?:Error|Exception)$/.test(name) ? name : 'Error';
  const text = typeof message === 'string' ? message : '';
  const known = ENGINE_MESSAGES.map((shape) => shape.exec(text)?.[0]).find(Boolean);
  const frames = [];
  for (const line of (typeof stack === 'string' ? stack : '').split('\n')) {
    const at = /^\s+at (?:(.+) \()?(.*):(\d{1,7}):(\d{1,7})\)?$/.exec(line);
    if (!at || frames.length === MAX_FRAMES) continue;
    const caller = /^(?:async |new )?[\w$.<>]{1,60}$/.test(at[1] || '') ? at[1] + ' ' : '';
    const file = /(?:^|\/)([\w.-]{1,60}\.[cm]?js)$/.exec(at[2].split(/[?#]/)[0])?.[1] || 'query';
    frames.push(`${caller}${file}:${at[3]}:${at[4]}`);
  }
  const seen = {};
  for (const key of STATE_NAMES) if (typeof state?.[key] === 'boolean') seen[key] = state[key];
  return { ok: false, error: `${kind}: ${known || `message withheld (${text.length} characters)`}`, stack: frames, state: seen };
}

/**
 * Wraps one expression so that the renderer answers instead of throwing:
 * Electron replaces a thrown error with a line that names nothing. The
 * expression runs at once, so a user gesture still covers it, and a promise is
 * awaited. `probes` maps names of STATE_NAMES to expressions, read only after a
 * failure and only as booleans.
 */
function querySource(expression, probes) {
  return `(async () => {
    try { return { ok: true, value: await (${expression}
    ) }; } catch (error) {
      const has = (read) => { try { return !!read(); } catch { return false; } };
      const text = (read) => { try { return String(read() ?? ''); } catch { return ''; } };
      const name = text(() => error.name), message = text(() => error.message), stack = text(() => error.stack);
      // The stack repeats the message first; one that does not cannot be split from it.
      const head = name + (message && ': ' + message);
      return { ok: false, name: name.slice(0, 80), message: message.slice(0, 2000),
        stack: stack.startsWith(head) ? stack.slice(head.length, head.length + 4000) : '',
        state: { ${Object.entries(probes).map(([key, probe]) => `${key}: has(() => ${probe})`).join(', ')} } };
    } })()`;
}

/** The parts both checks share. `ctx` is documented by its caller, window-camera.electron.cjs. */
function cardTools(ctx) {
  const { wc, main, cards, until, receiver } = ctx;
  // An expression, not a name: `new` would bind to the call inside it.
  const frame = `${receiver}.defaultView`;
  const cardOf = (name) => `${frame}.wsCardAcceptance[${JSON.stringify(name)}]`;
  const childOf = (name) => cards._pool.entries().map(([, child]) => child)
    .find((child) => new URL(child.url).pathname.split('/')[1] === name);
  const trace = [];
  const views = new WeakSet();
  const onState = (payload) => trace.push(traceEvent(payload));
  const onRequest = (op, fields) => trace.push({ op, id: fields?.id, gen: fields?.gen, fields: Object.keys(fields || {}).sort() });
  ctx.traffic.on('state', onState);
  ctx.traffic.on('request', onRequest);

  // Observes the real view without changing what it is told.
  function watchView(child) {
    if (views.has(child.view)) return;
    views.add(child.view);
    const setVisible = child.view.setVisible.bind(child.view);
    child.view.setVisible = (visible) => {
      trace.push({ visible, id: child.id });
      return setVisible(visible);
    };
  }
  const since = (from, child) => trace.slice(from).filter((e) => e.id === child.id);

  function probes(target, name) {
    if (target !== wc) {
      return { loaded: `document.readyState === 'complete'`, focus: 'document.hasFocus()', field: `document.querySelector('#field')` };
    }
    const page = { frame, web: `${frame}.WsWeb.ready()`, bridge: 'WsNativeBrowser.ready()', focus: 'document.hasFocus()' };
    if (!name) return page;
    const card = cardOf(name);
    return { ...page, card, disposed: `${card}.disposed`, bar: `${card}.w.bar`, slot: `${card}.w.ext.c.slot`,
      child: `${card}.w.ext.c`, open: `${card}.w.ext.live()`, active: `${card}.w.bar === ${frame}.document.activeElement` };
  }
  /**
   * Every question to a page goes through here. `expression` is one expression
   * (statements go in a function); `label` names it in a failure.
   * @param {object} [o] target: the webContents asked, default the dashboard;
   *   card: the card's name, whose handles a failure reports; gesture: as a user gesture
   */
  async function query(label, expression, { target = wc, card, gesture = false } = {}) {
    const fail = (report) => { throw new Error(`card query failed: ${label}; ${JSON.stringify(report)}`); };
    const source = querySource(expression, probes(target, card));
    // Only a source that does not parse is beyond its own try/catch.
    try { new vm.Script(source); }
    catch { fail({ ...failure(), error: 'SyntaxError: not one expression' }); }
    let answer;
    try { answer = await ctx.js(target, source, gesture); }
    catch (error) {
      // The message quotes the source and the address, so only its kind is kept.
      const kind = TRANSPORT_FAILURES.find((known) => String(error?.message).includes(known));
      fail({ ...failure(), error: 'transport: ' + (kind || 'unknown') });
    }
    if (answer?.ok !== true) fail(failure(answer || undefined));
    return answer.value;
  }
  const paint = (target) => query('two frames',
    'new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true))))', { target });

  async function settled(name) {
    const child = await until(name + ' card shown and loaded', () => {
      const found = childOf(name);
      return found && found.shown === true && !found.loading && found;
    });
    watchView(child);
    await until(name + ' card placed', async () => {
      const before = JSON.stringify(child.bounds);
      await paint(wc); await paint(wc);
      return child.shown === true && JSON.stringify(child.bounds) === before;
    });
    return child;
  }
  async function open(name) {
    assert.equal(await query('open ' + name, `(() => {
      const f = ${frame};
      f.wsCardAcceptance = f.wsCardAcceptance || {};
      const card = f.WsWeb.open({ url: ${JSON.stringify(`${ORIGIN}/${name}`)} });
      f.wsCardAcceptance[${JSON.stringify(name)}] = card;
      return !!card;
    })()`, { card: name, gesture: true }), true, name + ' card opened by the session page');
    return settled(name);
  }
  async function address(name, url) {
    await query('enter an address in ' + name, `(() => { const { bar } = ${cardOf(name)}.w, page = bar.ownerDocument.defaultView;
      bar.value = ${JSON.stringify(url)};
      bar.dispatchEvent(new page.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
      return true; })()`, { card: name, gesture: true });
  }
  /** Presses an element of the session frame, one of the `card`, with real input. */
  async function click(label, element, card) {
    await ctx.focusMain();
    const point = await query('find ' + label, `(() => { const e = ${element}, f = document.querySelector('iframe.sframe.on');
      if (!e || !e.getClientRects().length) return null;
      const o = f.getBoundingClientRect(), r = e.getBoundingClientRect();
      return { x: o.x + f.clientLeft + r.x + r.width / 2, y: o.y + f.clientTop + r.y + r.height / 2 }; })()`, { card });
    assert(point, 'laid out: ' + label);
    const zoom = wc.getZoomFactor(), x = Math.round(point.x * zoom), y = Math.round(point.y * zoom);
    wc.sendInputEvent({ type: 'mouseMove', x, y });
    wc.sendInputEvent({ type: 'mouseDown', x, y, button: 'left', clickCount: 1 });
    wc.sendInputEvent({ type: 'mouseUp', x, y, button: 'left', clickCount: 1 });
  }
  async function focusCard(child) {
    await ctx.focusMain();
    child.wc.focus();
    await until('card has the keyboard', () => main.isFocused() && child.wc.isFocused());
  }
  async function closeCards() {
    await query('close every card', `(() => { const f = ${frame};
      Object.values(f.wsCardAcceptance || {}).forEach((card) => { if (card && !card.disposed) card.close(); });
      delete f.wsCardAcceptance; return true; })()`);
    await until('every card view retired', () => cards.ids().length === 0);
  }
  function dispose() {
    ctx.traffic.off('state', onState);
    ctx.traffic.off('request', onRequest);
  }
  return { frame, cardOf, childOf, trace, since, query, paint, settled, open, address, click, focusCard, closeCards, dispose };
}

// One wheel notch for the pinned Electron 45.3.2 (Chromium 156.0.8078.100),
// not offscreen. WebContents::SendInputEvent (Electron 45-x-y
// shell/browser/api/electron_api_web_contents.cc) sends a mouseWheel as Began
// and then a synthetic Ended that clears the delta but keeps the ticks.
// WebContentsImpl::HandleWheelEvent (Chromium
// content/browser/web_contents/web_contents_impl.cc) rounds the summed ticks,
// ties away from zero, into zoom steps, so half a tick here is one step. macOS
// gets no such zoom report and keeps the whole tick.
function sendWheelNotch(wc, sign, mod, platform = process.platform) {
  wc.sendInputEvent({ type: 'mouseWheel', x: 60, y: 90, deltaX: 0, deltaY: 120 * sign,
    wheelTicksX: 0, wheelTicksY: platform === 'darwin' ? sign : sign / 2, canScroll: true, modifiers: [mod] });
}

// Runs the cleanup on every path; its own failure never hides the check's.
async function withCleanup(work, cleanup) {
  let done = false;
  try {
    await work();
    done = true;
  } finally {
    try { await cleanup(); }
    catch (error) {
      if (done) throw error;
      console.error('browser card cleanup failed', error.message);
    }
  }
}

/**
 * Both phases of browser.v2 on the current shell and preload.
 * @param {object} ctx window-camera.electron.cjs helpers for its present main window:
 *   main, wc, cards; pages (browserPages()); traffic, an emitter of 'state'
 *   (payload) and 'request' (op, fields); external, the addresses handed to the
 *   recording stand-in for the system browser; and js, until, pixel,
 *   press, focusMain, freeze, cancelReview, step, pass, skipped, receiver
 */
async function checkBrowserCards(ctx) {
  const { main, wc, cards, until, pixel, pass, step, pages, external } = ctx;
  const tools = cardTools(ctx);
  const { frame, cardOf, childOf, trace, since, query, paint, settled, open, address, click, focusCard, closeCards } = tools;
  const mod = process.platform === 'darwin' ? 'meta' : 'control';
  const slot = (name) => `${cardOf(name)}.w.ext.c.slot`;
  const bar = (name, selector) => `${cardOf(name)}.w.bar.parentElement.querySelector(${JSON.stringify(selector)})`;
  const stills = (name) => query('stills of ' + name, `[...${slot(name)}.querySelectorAll(':scope > img.wc-snapshot')].map((i) => ({
    complete: i.complete, width: i.naturalWidth, height: i.naturalHeight }))`, { card: name });
  const visible = (child) => child.shown === true && child.view.getVisible() === true;
  const hidden = (child) => child.shown === false && child.view.getVisible() === false;
  const chord = (child, keyCode) => {
    for (const type of ['keyDown', 'keyUp']) child.wc.sendInputEvent({ type, keyCode, modifiers: [mod] });
  };
  /** Several frames of both documents and one turn of main's queue. */
  async function drained() {
    await paint(wc); await paint(wc); await paint(wc);
    cards.flush();
  }

  // Raises and lowers a real cover, and proves the order of hide and show.
  async function coverCycle(name, child, raise, lower) {
    for (let attempt = 1; attempt <= COVER_TRIES; attempt++) {
      let from = trace.length;
      await raise();
      await until(name + ' covered card hidden', () => hidden(child));
      const answered = hidOnAnswer(since(from, child));
      if (answered) {
        const drawn = await stills(name);
        assert.equal(drawn.length, 1, 'one still in the slot');
        assert(drawn[0].complete && drawn[0].width > 0 && drawn[0].height > 0, 'the still is decoded');
      }
      from = trace.length;
      await lower();
      await until(name + ' card revealed', () => visible(child) && since(from, child).some((e) => e.event === 'shown'));
      assertReveal(since(from, child));
      await until(name + ' still dropped after the reveal', async () => (await stills(name)).length === 0);
      // A slow host may reach the shell's time limit first, which hides without
      // the slot's answer. That is allowed, but proves nothing about the order.
      if (answered) return { attempt };
    }
    return assert.fail(`no cover of ${COVER_TRIES} hid on the slot's answer`);
  }

  await withCleanup(async () => {
    await ctx.focusMain();
    wc.setZoomFactor(1.25);
    await paint(wc);
    await until('session page offers web cards', () => query('web cards ready', `!!${frame}.WsWeb?.ready() && WsNativeBrowser.ready()`));
    assert.equal(await query('browser.v2 spoken', 'WsNativeBrowser.v2()'), true, 'current shell and preload speak browser.v2');

    let alpha = await open('alpha');
    const key = alpha.key;
    assert.equal(typeof key, 'string');
    const opened = trace.find((e) => e.op === 'open' && e.id === alpha.id);
    assert(opened.fields.includes('cardKey') && opened.fields.includes('covered'), JSON.stringify(opened));

    await step('browser card composite', async () => {
      const box = alpha.bounds;
      assert(box.w >= 120 && box.h >= 100, JSON.stringify(box));
      // A dashboard frame round the card: a hole, a shift or a wrong scale of
      // the composite shows at its edges.
      await query('frame the card', `(() => { const e = document.createElement('div'); e.id = 'native-card-edge';
        e.style.cssText = 'position:fixed;pointer-events:none;z-index:2147483647;background:${EDGE.css};' +
          'left:${box.x - 8}px;top:${box.y - 8}px;width:${box.w + 16}px;height:${box.h + 16}px';
        document.body.append(e); return true; })()`);
      await settled('alpha');
      assert.deepEqual(alpha.bounds, box, 'the marker moved nothing');
      await ctx.focusMain();
      const from = trace.length;
      const capture = await ctx.freeze();
      assert(hidden(alpha), 'card hidden under the review');
      const view = await query('viewport', '({ width: innerWidth, height: innerHeight, density: devicePixelRatio })');
      const png = Buffer.from(capture.png_base64, 'base64');
      const at = (x, y, colour) => pixel(png, x * view.density, y * view.density, colour);
      const midX = box.x + box.w / 2, midY = box.y + box.h / 2;
      const inside = [[box.x + 4, midY], [midX, box.y + 4], [box.x + box.w - 5, midY], [midX, box.y + box.h - 5], [midX, midY]];
      const outside = [[box.x - 4, midY], [midX, box.y - 4], [box.x + box.w + 4, midY], [midX, box.y + box.h + 4]]
        .filter(([x, y]) => x > 1 && y > 1 && x < view.width - 2 && y < view.height - 2);
      assert(outside.length >= 2, JSON.stringify({ box, view }));
      for (const [x, y] of inside) at(x, y, PAGE.bgra);
      for (const [x, y] of outside) at(x, y, EDGE.bgra);
      ctx.savePng('browser-card-composite', png);
      const back = trace.length;
      await ctx.cancelReview();
      await until('card back after the review', () => visible(alpha) && since(back, alpha).some((e) => e.event === 'shown'));
      assertReveal(since(back, alpha));
      assert(since(from, alpha).some((e) => e.event === 'snapshot' && e.jpeg), 'the review left a still in the slot');
      await query('unframe the card', `document.querySelector('#native-card-edge').remove()`);
      pass('8.browser-card-composite', { hostZoom: wc.getZoomFactor(), density: view.density, bounds: box,
        inside: inside.length, outside: outside.length });
    });

    await step('browser card overlap', async () => {
      await settled('alpha');
      const { bounds } = alpha;
      const tip = `document.querySelector('#native-card-tip')`;
      const over = `left:${Math.round(bounds.x + 20)}px;top:${Math.round(bounds.y + 20)}px`;
      assert(bounds.x > 14 || bounds.y > 14, 'the corner is clear of the card');
      const from = trace.length;
      const zoom = wc.getZoomFactor();
      wc.sendInputEvent({ type: 'mouseMove', x: 4, y: 4 });
      wc.sendInputEvent({ type: 'mouseMove', x: Math.round((bounds.x - 6) * zoom), y: Math.round((bounds.y - 6) * zoom) });
      await query('add a tooltip', `(() => { const e = document.createElement('div'); e.id = 'native-card-tip'; e.setAttribute('role', 'tooltip');
        e.style.cssText = 'position:fixed;left:0;top:0;width:12px;height:12px;z-index:2147483647;background:#000';
        document.body.append(e); return true; })()`);
      await drained();
      const touched = since(from, alpha).filter((e) => e.visible !== undefined || e.op === 'setCover' || e.event);
      assert.deepEqual(touched, [], 'hover and a tooltip beside the card leave it alone');
      assert(visible(alpha));
      const overlap = await coverCycle('alpha', alpha,
        () => query('move the tooltip over the card', `(() => { ${tip}.style.cssText += ';${over}'; return true; })()`),
        () => query('move the tooltip away', `(() => { ${tip}.style.cssText += ';left:0;top:0'; return true; })()`));
      await query('remove the tooltip', `${tip}.remove()`);
      const modal = await coverCycle('alpha', alpha,
        () => query('open a dialog', `(() => { const d = document.createElement('dialog'); d.id = 'native-card-dialog'; d.textContent = 'Synthetic dialog';
          document.body.append(d); d.showModal(); return true; })()`),
        () => query('close the dialog', `(() => { const d = document.querySelector('#native-card-dialog'); d.close(); d.remove(); return true; })()`));
      pass('8.browser-card-overlap-and-modal-still', { overlapAttempt: overlap.attempt, modalAttempt: modal.attempt });
    });

    await step('browser card idle', async () => {
      await query('count layout reads', `(() => { for (const w of [window, ${frame}]) {
        const read = w.wsReadPhase;
        w.wsCardIdle = { read, count: 0 };
        w.wsReadPhase = function (fn, job) {
          if (job && ['geometry', 'toolbar', 'context'].includes(job.key)) w.wsCardIdle.count++;
          return read.apply(this, arguments);
        }; } return true; })()`);
      const count = () => query('layout reads', `[window.wsCardIdle.count, ${frame}.wsCardIdle.count]`);
      // The counters must see work before their silence means anything.
      await query('resize both pages', `(() => { for (const w of [window, ${frame}]) w.dispatchEvent(new Event('resize')); return true; })()`);
      await until('counters see geometry work', async () => (await count()).every((n) => n > 0));
      await until('an open card costs nothing while idle', async () => {
        const before = [await count(), trace.length];
        await query('twenty frames', `new Promise((done) => { let n = 20; const next = () => (n-- ? requestAnimationFrame(next) : done(true)); next(); })`);
        return JSON.stringify([await count(), trace.length]) === JSON.stringify(before);
      });
      await restoreCounters();
      pass('8.browser-card-idle', { frames: 20, layoutReads: 0, requests: 0, events: 0 });
    });

    await step('browser card narrow fold', async () => {
      const items = `[...${bar('alpha', '.wc-native')}.querySelectorAll('.wc-mode, .ibtn')].map((e) => e.hidden)`;
      const folded = () => query('folded bar items', items, { card: 'alpha' });
      const before = await folded();
      assert.deepEqual(before.slice(1), [false, false], 'Back and Forward stand in a wide bar');
      const resize = (width) => query('set the card width', `(() => { ${cardOf('alpha')}.el.style.width = '${width}'; return true; })()`, { card: 'alpha' });
      await resize('200px');
      await until('narrow bar folds', async () => (await folded()).every(Boolean));
      await settled('alpha');
      const menu = bar('alpha', '.wc-overflow');
      const rows = `[...${menu}.querySelectorAll(':scope > button')].filter((e) => !e.hidden).map((e) => e.className)`;
      let listed;
      const menuCover = await coverCycle('alpha', alpha, async () => {
        await click('the overflow button', bar('alpha', '.wc-more'), 'alpha');
        await until('overflow menu open', () => query('overflow menu open', `!${menu}.hidden`, { card: 'alpha' }));
        listed = await query('overflow menu rows', rows, { card: 'alpha' });
      }, async () => {
        ctx.press('Escape');
        await until('overflow menu closed', () => query('overflow menu closed', `${menu}.hidden`, { card: 'alpha' }));
      });
      for (const row of ['wc-back', 'wc-forward', 'wc-hard-reload', 'wc-system']) assert(listed.includes(row), row + ' in ' + listed);
      await resize('');
      await until('wide bar unfolds', async () => (await folded()).slice(1).every((hides) => hides === false));
      pass('9.browser-card-narrow-fold', { rows: listed, coverAttempt: menuCover.attempt });
    });

    await step('browser card context menu and address key', async () => {
      await settled('alpha');
      const point = { x: LINK.left + 40, y: LINK.top + 10 };
      const menu = `${frame}.document.querySelector('.wc-context[role="menu"]')`;
      async function openMenu() {
        await focusCard(alpha);
        const from = trace.length;
        for (const type of ['mouseDown', 'mouseUp']) alpha.wc.sendInputEvent({ type, ...point, button: 'right', clickCount: 1 });
        await until('context menu open with a focused item', () => query('context menu focus', `!!${menu} && ${menu}.contains(${frame}.document.activeElement)`, { card: 'alpha' }));
        await until('card hidden under its menu', () => hidden(alpha));
        return since(from, alpha).find((e) => e.event === 'context-menu');
      }
      const event = await openMenu();
      const zoom = wc.getZoomFactor();
      assert(Math.abs(event.x - point.x / zoom) <= 1 && Math.abs(event.y - point.y / zoom) <= 1, JSON.stringify({ event, point, zoom }));
      assert.deepEqual(await query('context menu items', `[...${menu}.children].map((e) => e.className)`, { card: 'alpha' }), MENU.map((name) => 'wc-' + name));
      await until('dashboard has the keyboard', () => query('dashboard focus', 'document.hasFocus()'));
      ctx.press('Escape');
      const menuGone = () => query('context menu gone', `!${menu}`, { card: 'alpha' });
      await until('Escape closes the menu', menuGone);
      await until('Escape returns the keyboard to the card', () => visible(alpha) && alpha.wc.isFocused());

      await openMenu();
      external.length = 0;
      await click('the system browser item', `${menu}.querySelector('.wc-open-link-system')`, 'alpha');
      await until('link handed to the system browser stand-in', () => external.length === 1);
      assert(external.length === 1 && external[0] === `${ORIGIN}/linked`, 'exactly the link was handed over');
      await until('menu closed by its item', async () => visible(alpha) && await menuGone());
      assert.equal(new URL(alpha.url).pathname, '/alpha', 'the card stayed on its page');

      await focusCard(alpha);
      chord(alpha, 'L');
      const field = `${cardOf('alpha')}.w.bar`;
      await until('address key selects the address', () => query('address selected', `document.hasFocus() && ${frame}.document.activeElement === ${field} &&
        ${field}.selectionStart === 0 && ${field}.selectionEnd === ${field}.value.length && ${field}.value.length > 0`, { card: 'alpha' }));
      pass('9.browser-card-context-menu-and-address-key', { mod, x: event.x, y: event.y, items: MENU.length });
    });

    await step('browser card load failure', async () => {
      const panel = `${slot('alpha')}.querySelector(':scope > .wc-failure[role="alert"]')`;
      pages.state.broken = true;
      const from = trace.length;
      await address('alpha', `${ORIGIN}/alpha/broken`);
      await until('failure explained in the slot', () => query('failure panel ready', `!!${panel} && !${panel}.querySelector('.wc-retry').disabled`, { card: 'alpha' }));
      await until('error page never shown', () => hidden(alpha));
      const failed = since(from, alpha).find((e) => e.event === 'load-failed');
      assert(Number.isInteger(failed.code) && failed.code < 0 && failed.code !== -3, JSON.stringify(failed));
      pages.state.broken = false;
      await click('the retry button', `${panel}.querySelector('.wc-retry')`, 'alpha');
      await until('retry shows the page', async () => visible(alpha) && !alpha.loading && await query('failure panel gone', `!${panel}`, { card: 'alpha' }));
      assert.equal(new URL(alpha.url).pathname, '/alpha/broken');
      await until('load indicator at rest', () => query('load indicator', `${bar('alpha', '.wc-status')}.dataset.loading === 'false'`, { card: 'alpha' }));
      pass('9.browser-card-load-failure-retry', { code: failed.code });
    });

    // Left on a scrolled form at 110 %, then folded away: the oldest card.
    await step('browser card page state', async () => {
      await address('alpha', `${ORIGIN}/alpha/form`);
      await until('form page', () => new URL(alpha.url).pathname === '/alpha/form' && !alpha.loading && visible(alpha));
      await query('zoom in', `${bar('alpha', '.wc-zoom-in')}.click()`, { card: 'alpha' });
      await until('own zoom', () => alpha.zoomPercent === 110);
      await query('scroll the form', 'scrollTo(0, 600)', { target: alpha.wc });
      await paint(alpha.wc);
      await query('fill the form', `(() => { document.querySelector('#field').value = ${JSON.stringify(DEMO)}; return true; })()`, { target: alpha.wc });
      await until('engine recorded the form', () => {
        const { navigationHistory: history } = alpha.wc;
        const state = Buffer.from(history.getEntryAtIndex(history.getActiveIndex())?.pageState || '', 'base64');
        return state.includes(Buffer.from(DEMO, 'utf16le')) || state.includes(DEMO);
      });
      await query('fold the card', `(() => { ${cardOf('alpha')}.fold(true); return true; })()`, { card: 'alpha' });
      await until('folded card hidden', () => hidden(alpha));
    });

    await step('browser card isolated zoom', async () => {
      const beta = await open('beta');
      const density = (child) => query('page density', 'devicePixelRatio', { target: child.wc });
      const base = await density(beta), other = await density(alpha), host = wc.getZoomFactor();
      assert.equal(beta.zoomPercent, 100, 'a card of the same site starts at its own zoom');
      assert(Math.abs(other / base - 1.1) < 0.02, JSON.stringify({ base, other }));
      await focusCard(beta);
      chord(beta, '=');
      await until('zoom key', () => beta.zoomPercent === 110);
      await until('zoom reaches the page', async () => Math.abs(await density(beta) / base - 1.1) < 0.02);
      await until('zoom shown in the bar', () => query('zoom chip', `!${bar('beta', '.wc-zoom-chip')}.hidden && ${bar('beta', '.wc-zoom-chip')}.textContent === '110%'`, { card: 'beta' }));
      chord(beta, '0');
      await until('zoom reset', () => beta.zoomPercent === 100);
      pass('8.browser-card-isolated-zoom-keys', { mod, base, other });

      const sources = { 'before-mouse-event': 0, 'zoom-changed': 0 };
      const onMouse = (_event, input) => { if (input.type === 'mouseWheel') sources['before-mouse-event']++; };
      const onChanged = () => { sources['zoom-changed']++; };
      beta.wc.on('before-mouse-event', onMouse);
      beta.wc.on('zoom-changed', onChanged);
      const heard = () => sources['before-mouse-event'] + sources['zoom-changed'];
      // One notch, then enough frames for a second report of it to arrive.
      async function notch(sign) {
        sendWheelNotch(beta.wc, sign, mod);
        for (let i = 0; i < 20; i++) await paint(beta.wc);
      }
      try {
        beta.wc.sendInputEvent({ type: 'mouseMove', x: 60, y: 90 });
        await notch(1);
        if (!heard()) {
          skipped('no source reported an injected wheel notch');
        } else {
          // Injected wheels turn the other way on Aura, so either neighbor may come first.
          const first = beta.zoomPercent;
          assert([90, 110].includes(first), `one notch is one step, got ${first} from ${JSON.stringify(sources)}`);
          const once = { ...sources };
          await notch(-1);
          const second = Object.fromEntries(Object.entries(sources).map(([name, count]) => [name, count - once[name]]));
          const counts = JSON.stringify({ first: once, second });
          assert.equal(beta.zoomPercent, 100, `the opposite notch undoes it, from ${counts}`);
          // With Windows' zoom report as the only source, a second one is a second step.
          for (const heardNow of [once, second]) {
            if (process.platform === 'win32' && !heardNow['before-mouse-event']) {
              assert.equal(heardNow['zoom-changed'], 1, `one report a notch, got ${counts}`);
            }
          }
          pass('8.browser-card-isolated-zoom-wheel', { mod, first, sources: once, second,
            deduped: once['before-mouse-event'] > 0 && once['zoom-changed'] > 0 });
        }
      } finally {
        beta.wc.off('before-mouse-event', onMouse);
        beta.wc.off('zoom-changed', onChanged);
      }
      function skipped(reason) { ctx.skipped('8.browser-card-isolated-zoom-wheel', reason, { mod, platform: process.platform }); }
      assert.equal(wc.getZoomFactor(), host, 'the dashboard kept its zoom');
      assert.equal(alpha.zoomPercent, 110, 'the other card kept its zoom');
    });

    await step('browser card eviction and restore', async () => {
      const from = trace.length, evicted = alpha;
      await open('gamma');
      await open('delta');
      await until('oldest card evicted', () => since(from, evicted).some((e) => e.event === 'closed'));
      assert.equal(since(from, evicted).find((e) => e.event === 'closed').reason, 'evicted');
      assert.equal(cards.ids().length, 3);
      assert.equal(childOf('alpha'), undefined);
      await query('reopen the evicted card', `(() => { const card = ${cardOf('alpha')}; card.fold(false); card.show(); return ${frame}.WsWeb.reload(card); })()`, { card: 'alpha', gesture: true });
      alpha = await settled('alpha');
      assert.notEqual(alpha.id, evicted.id);
      assert.equal(alpha.key, key, 'the card kept its key');
      assert.equal(alpha.zoomPercent, 110);
      assert.equal(new URL(alpha.url).pathname, '/alpha/form');
      const restored = await until('scroll and form restored', async () => {
        const page = await query('restored page', `({ same: document.querySelector('#field')?.value === ${JSON.stringify(DEMO)}, y: Math.round(scrollY) })`, { target: alpha.wc });
        return page.same && Math.abs(page.y - 600) <= 2 && page;
      });
      assert.equal(alpha.back, true, 'history restored');
      // Main knows of the history before the bar does, and a disabled button drops its click.
      const back = `${bar('alpha', '.wc-native')}.querySelector('.ibtn')`;
      await until('Back offered', () => query('Back offered', `!${back}.disabled`, { card: 'alpha' }));
      await query('press Back', `${back}.click()`, { card: 'alpha' });
      await until('Back walks the restored history', () => new URL(alpha.url).pathname === '/alpha/broken' && !alpha.loading && alpha.forward);
      pass('9.browser-card-eviction-restore', { scrollY: restored.y, form: true, zoomPercent: alpha.zoomPercent });
    });

    await step('browser card close', async () => {
      await closeCards();
      await until('closed cards keep nothing', () => cards._retired.size === 0);
      pass('9.browser-card-close-discards');
    });
  }, async () => {
    try {
      pages.state.broken = false;
      if (wc.isDestroyed()) return;
      await restoreCounters();
      await query('remove the added elements', `document.querySelectorAll('#native-card-edge, #native-card-tip, #native-card-dialog').forEach((e) => e.remove())`);
      if (cards.ids().length) await closeCards();
      wc.setZoomFactor(1);
      await paint(wc);
    } finally { tools.dispose(); }
  });

  async function restoreCounters() {
    await query('stop counting layout reads', `(() => { for (const w of [window, ${frame}]) {
      if (w?.wsCardIdle) { w.wsReadPhase = w.wsCardIdle.read; delete w.wsCardIdle; } } return true; })()`);
  }
}

/** The current shell under a preload from before browser.v2: the older card, and nothing more. */
async function checkLegacyPreload(ctx) {
  const { wc, cards, until, pass, step } = ctx;
  const tools = cardTools(ctx);
  const { frame, trace, query, open, closeCards } = tools;
  await withCleanup(() => step('browser card under the older preload', async () => {
    await until('session page offers web cards', () => query('web cards ready', `!!${frame}.WsWeb?.ready() && WsNativeBrowser.ready()`));
    assert.deepEqual(await query('older bridge', `({ caps: WsDesktopCaps.has('browser.v2'), cover: typeof wsDaemonNativeBrowser.setCover, v2: WsNativeBrowser.v2() })`),
      { caps: true, cover: 'undefined', v2: false });
    const child = await open('legacy');
    assert.equal(child.key, null);
    const sent = trace.find((e) => e.op === 'open' && e.id === child.id);
    assert(!sent.fields.includes('cardKey') && !sent.fields.includes('covered'), JSON.stringify(sent));
    const told = trace.filter((e) => e.id === child.id && e.event);
    assert(told.length > 0 && told.every((e) => (e.event === 'state' || e.event === 'focus') && e.zoomPercent === undefined && e.gen === undefined),
      JSON.stringify(told));
    await closeCards();
    pass('8.browser-card-legacy-preload', { events: told.length });
  }), async () => {
    try { if (!wc.isDestroyed() && cards.ids().length) await closeCards(); }
    finally { tools.dispose(); }
  });
}

module.exports = { ORIGIN, DEMO, browserPages, traceEvent, hidOnAnswer, assertReveal, cardTools, sendWheelNotch, checkBrowserCards, checkLegacyPreload };
