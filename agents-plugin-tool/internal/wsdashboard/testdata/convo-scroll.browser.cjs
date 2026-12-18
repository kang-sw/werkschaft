// #convo scroll controller (ConvoScroll) in real Chromium on the production
// session page: wheel intent, swaps while reading, height changes above the
// viewport, composer growth while following, and re-arming at the bottom.
// Every case is a fresh page; the only network is the two fixture origins.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const base = process.env.SCROLL_BASE, updates = process.env.SCROLL_UPDATES;
const shots = process.env.SCROLL_SHOTS;
const only = process.env.SCROLL_ONLY ? process.env.SCROLL_ONLY.split(',') : null;
console.log(`OWN node_pid=${process.pid}`);

const geometry = f => f.evaluate(() => {
  const c = document.getElementById('convo');
  return { top: c.scrollTop, height: c.scrollHeight, client: c.clientHeight,
    gap: c.scrollHeight - c.clientHeight - c.scrollTop };
});
const modeOf = f => f.evaluate(() => document.getElementById('convo').getAttribute('data-scroll'));
const capsuleOn = f => f.evaluate(() => document.getElementById('convo-bottom-btn').classList.contains('is-shown'));
const frames = (f, n = 2) => f.evaluate(k => new Promise(done => {
  const step = i => (i ? requestAnimationFrame(() => step(i - 1)) : done());
  step(k);
}), n);
const stage = async (f, name) => {
  assert.equal((await fetch(updates + '?stage=' + name)).status, 204);
  await f.waitForFunction(s => document.getElementById('r-convlive').textContent.includes('TAIL-' + s), name);
  await frames(f);
};
// Recorders installed in the page. The resize probe is created after the
// controller's own ResizeObserver, so within a frame it sees what is painted.
const install = f => f.evaluate(() => {
  const c = document.getElementById('convo');
  const p = window.__probe = { painted: 0, scrolls: [] };
  const gap = () => c.scrollHeight - c.clientHeight - c.scrollTop;
  const ro = new ResizeObserver(() => { p.painted = Math.max(p.painted, gap()); });
  ['convo', 'r-entries', 'r-convlive', 'qcbox', 'apbox'].forEach(id => { const el = document.getElementById(id); if (el) ro.observe(el); });
  c.addEventListener('scroll', () => p.scrolls.push(c.scrollTop), { passive: true });
});
const probe = f => f.evaluate(() => window.__probe);
const reset = f => f.evaluate(() => { window.__probe.painted = 0; window.__probe.scrolls = []; });
const anchorProbe = f => f.evaluate(() => {
  const c = document.getElementById('convo'), r = c.getBoundingClientRect();
  const el = document.elementFromPoint(r.left + r.width / 2, r.top + 40);
  const row = el && el.closest('#r-convlive p, #r-convlive li, #r-convlive h1, #r-convlive h2, #r-convlive h3') || el;
  window.__anchor = row;
  return row.getBoundingClientRect().top - r.top;
});
const anchorOffset = f => f.evaluate(() => window.__anchor.getBoundingClientRect().top - document.getElementById('convo').getBoundingClientRect().top);
const hoverConvo = f => f.locator('#convo').hover();

async function open(browser, name) {
  await fetch(updates + '?stage=initial');
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
  applyDefaultTimeouts(context);
  const errors = [], blocked = [];
  await context.route('**/*', route => {
    const origin = new URL(route.request().url()).origin;
    if (origin === base || origin === updates) return route.continue();
    blocked.push(route.request().url());
    return route.abort();
  });
  const page = await context.newPage();
  page.on('pageerror', e => errors.push(e.message));
  await page.goto(base + '/s/livesession');
  const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await frame.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-initial'));
  await frame.locator('#composer .wsc-editor').waitFor();
  await frame.waitForFunction(() => { const c = document.getElementById('convo'); return c.scrollHeight - c.clientHeight - c.scrollTop <= 2; });
  await install(frame);
  return { context, page, frame, errors, blocked, name };
}

const cases = {
  // A -10px wheel (a trackpad's first tick) must unstick at once and stay unstuck.
  async slowWheelUnsticks({ page, frame }) {
    await hoverConvo(frame);
    assert.equal(await modeOf(frame), 'follow');
    await page.mouse.wheel(0, -10);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading', null, { timeout: 1000 });
    await frames(frame, 4);
    const held = await geometry(frame);
    assert(held.gap >= 5 && held.gap < 60, `a small step up: ${JSON.stringify(held)}`);
    for (const s of ['reply', 'growth', 'cancelled']) {
      await stage(frame, s);
      const g = await geometry(frame);
      assert(Math.abs(g.top - held.top) <= 1, `${s}: streaming growth never pulls the reader back: ${JSON.stringify({ held, g })}`);
      assert.equal(await modeOf(frame), 'reading');
    }
    assert.equal(await capsuleOn(frame), true, 'the jump capsule is offered');
  },

  // A board/rail/live swap, or a window resize, while reading never jerks scrollTop.
  async swapsWhileReadingDoNotJerk({ page, frame }) {
    await hoverConvo(frame);
    await page.mouse.wheel(0, -650);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
    await frames(frame, 6);
    const held = await geometry(frame);
    await reset(frame);
    for (const s of ['reply', 'growth']) await stage(frame, s);
    await frame.evaluate(() => window.dispatchEvent(new Event('resize')));
    await frames(frame, 3);
    await page.setViewportSize({ width: 1380, height: 880 });
    await frames(frame, 6);
    const p = await probe(frame), g = await geometry(frame);
    assert(p.scrolls.every(t => Math.abs(t - held.top) <= 1), `no scroll event ever moved the reader: ${JSON.stringify({ held, scrolls: p.scrolls })}`);
    assert(Math.abs(g.top - held.top) <= 1, `final position unchanged: ${JSON.stringify({ held, g })}`);
    assert.equal(await modeOf(frame), 'reading');
  },

  // Rows above the viewport change height in place: the reading anchor stays put.
  async heightChangesAboveKeepTheAnchor({ page, frame }) {
    await frame.evaluate(() => {
      // The real entries box; #r-entries itself is display:contents.
      const box = document.querySelector('#r-entries .centries') || document.getElementById('r-entries');
      const d = document.createElement('details');
      d.id = 'x-above'; d.setAttribute('data-entry', 'x-above');
      d.innerHTML = '<summary style="padding:8px">turn summary</summary><div id="x-body" style="height:900px">tools</div>';
      box.insertBefore(d, box.firstChild);
      const img = document.createElement('img'); img.id = 'x-img'; img.alt = '';
      box.insertBefore(img, box.firstChild);
    });
    await frames(frame, 3);
    await hoverConvo(frame);
    await page.mouse.wheel(0, -650);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
    await frames(frame, 6);
    const off = await anchorProbe(frame);
    const toggle = async (why, fn) => {
      await frame.evaluate(fn);
      await frames(frame, 4);
      const now = await anchorOffset(frame);
      assert(Math.abs(now - off) <= 1, `${why}: anchor moved ${off} -> ${now}`);
      assert.equal(await modeOf(frame), 'reading');
    };
    await toggle('expand above', () => { document.getElementById('x-above').open = true; });
    await toggle('collapse above', () => { document.getElementById('x-above').open = false; });
    await toggle('late image load above', () => {
      document.getElementById('x-img').src = 'data:image/svg+xml;utf8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="400" height="320"/>');
    });
    await toggle('in-place replacement above', () => {
      const old = document.getElementById('x-above'), fresh = old.cloneNode(true);
      fresh.open = true; old.replaceWith(fresh);
    });
    await toggle('shrink above', () => { document.getElementById('x-body').style.height = '120px'; });
    // A real click on a summary that is in view keeps that summary in place.
    await frame.evaluate(() => { document.getElementById('x-above').scrollIntoView({ block: 'center' }); });
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
    await frames(frame, 4);
    const before = await frame.evaluate(() => document.querySelector('#x-above > summary').getBoundingClientRect().top);
    await frame.locator('#x-above > summary').click();
    await frames(frame, 4);
    const after = await frame.evaluate(() => document.querySelector('#x-above > summary').getBoundingClientRect().top);
    assert(Math.abs(after - before) <= 1, `clicked summary stays: ${before} -> ${after}`);
  },

  // Keys and a scrollbar-less upward move while the stream changes layout every
  // 50ms: clicking text leaves focus on <body>, so #convo never sees the key.
  async keyboardUnsticksWhileStreaming({ page, frame }) {
    await frame.evaluate(() => {
      const box = document.querySelector('#r-convlive .clive') || document.getElementById('r-convlive');
      let n = 0;
      window.__streamPaused = false;
      window.__stream = setInterval(() => {
        if (window.__streamPaused) return;
        const p = document.createElement('p'); p.className = 'x-stream'; p.textContent = 'streamed line ' + (n++);
        box.appendChild(p);
      }, 50);
    });
    const pauseStream = () => frame.evaluate(() => { window.__streamPaused = true; });
    const resumeStream = () => frame.evaluate(() => { window.__streamPaused = false; });
    for (const key of ['ArrowUp', 'PageUp']) {
      // Pause the stream before picking and clicking the focus target: Playwright
      // auto-scrolls a moving target, which would enter READING before the key.
      await pauseStream();
      await frame.waitForFunction(() => {
        const c = document.getElementById('convo');
        return c.getAttribute('data-scroll') === 'follow' && c.scrollHeight - c.clientHeight - c.scrollTop <= 1;
      });
      const target = key === 'PageUp'
        ? frame.locator('#convo .x-stream:visible').last()
        : frame.locator('#convo').getByText('Conversation paragraph').last();
      await target.click();
      assert.equal(await frame.evaluate(() => document.activeElement.tagName), 'BODY', 'clicking text leaves focus on the page body');
      const baseline = await frame.evaluate(() => document.querySelectorAll('#convo .x-stream').length);
      await resumeStream();
      // The stream appends on a 50ms timer independently of rAF/ResizeObserver:
      // an append can land after rAF resolves and before a Node geometry snapshot,
      // ahead of the next frame's ResizeObserver pin. Require new stream progress
      // and return the FOLLOW bottom-gap geometry atomically from the predicate
      // that observes it, so the assertion cannot sample that transient.
      const wait = await frame.waitForFunction(({ baseline, progress }) => {
        const c = document.getElementById('convo');
        const streams = document.querySelectorAll('#convo .x-stream').length;
        if (streams - baseline < progress) return false;
        if (c.getAttribute('data-scroll') !== 'follow') return false;
        const top = c.scrollTop, height = c.scrollHeight, client = c.clientHeight;
        const gap = height - client - top;
        if (gap > 1) return false;
        return { top, height, client, gap, streams, progress: streams - baseline };
      }, { baseline, progress: 2 });
      const followed = await wait.jsonValue();
      await wait.dispose();
      assert(followed.gap <= 1, key + ': following the stream ' + JSON.stringify(followed));
      assert(followed.progress >= 2, key + ': stream advanced while following ' + JSON.stringify(followed));
      await page.keyboard.press(key);
      await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
      const streamed = await frame.locator('#convo .x-stream').count();
      await frame.waitForFunction(n => document.querySelectorAll('#convo .x-stream').length >= n, streamed + 10); // ten more layout changes from the stream
      const held = await geometry(frame);
      assert(held.gap > 5, `${key}: really scrolled up and the stream did not pull it back: ${JSON.stringify(held)}`);
      assert.equal(await modeOf(frame), 'reading', key);
      await frame.waitForFunction(n => document.querySelectorAll('#convo .x-stream').length >= n, streamed + 16); // six more
      const again = await geometry(frame);
      assert(again.top <= held.top + 1, `${key}: stayed up: ${JSON.stringify({ held, again })}`);
      await frame.locator('#convo-bottom-btn').click();
      await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'follow');
    }
    await frame.evaluate(() => clearInterval(window.__stream));
  },

  // Composer growth shrinks #convo's box; the bottom stays pinned with no cut-off frame.
  async composerGrowthKeepsTheBottom({ frame }) {
    const editor = frame.locator('#composer .wsc-editor');
    await editor.click();
    const before = await geometry(frame);
    await reset(frame);
    await editor.fill(Array.from({ length: 14 }, (_, i) => `composer line ${i}`).join('\n'));
    await frames(frame, 4);
    const grown = await geometry(frame), p = await probe(frame);
    assert(grown.client < before.client - 40, `the composer really grew: ${JSON.stringify({ before, grown })}`);
    assert(grown.gap <= 1, `bottom pinned after growth: ${JSON.stringify({ grown, mode: await modeOf(frame) })}`);
    assert(p.painted <= 1, `no painted frame was cut off (max gap ${p.painted})`);
    assert.equal(await modeOf(frame), 'follow');
    await stage(frame, 'reply');
    assert((await geometry(frame)).gap <= 1);
    await editor.fill('');
    await frames(frame, 4);
    assert((await geometry(frame)).gap <= 1, 'shrinking back keeps the bottom too');
    assert((await probe(frame)).painted <= 1);
  },

  // Reaching the bottom again re-arms FOLLOW by wheel, slow wheel, and the capsule.
  async reachingTheBottomRearms({ page, frame }) {
    await hoverConvo(frame);
    await page.mouse.wheel(0, -650);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
    await frames(frame, 4);
    assert.equal(await capsuleOn(frame), true);
    await page.mouse.wheel(0, 100000);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'follow', null, { timeout: 3000 });
    await frames(frame, 3);
    assert.equal(await capsuleOn(frame), false, 'capsule hidden at the bottom');
    await stage(frame, 'reply');
    assert((await geometry(frame)).gap <= 1, 're-armed FOLLOW follows new growth');

    await page.mouse.wheel(0, -10);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
    await frames(frame, 4);
    await page.mouse.wheel(0, 10);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'follow', null, { timeout: 3000 });
    assert.equal(await capsuleOn(frame), false, 'never READING at the bottom with the capsule hidden');

    await page.mouse.wheel(0, -650);
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'reading');
    await frames(frame, 4);
    await frame.locator('#convo-bottom-btn').click();
    await frame.waitForFunction(() => document.getElementById('convo').getAttribute('data-scroll') === 'follow');
    await frames(frame, 3);
    assert((await geometry(frame)).gap <= 1);
    await stage(frame, 'growth');
    assert((await geometry(frame)).gap <= 1, 'the capsule re-armed FOLLOW');
  },
};

(async () => {
  const server = await chromium.launchServer({ headless: true });
  const pid = server.process().pid;
  console.log(`OWN chromium_pid=${pid}`);
  const browser = await chromium.connect(server.wsEndpoint());
  if (shots) fs.mkdirSync(shots, { recursive: true });
  try {
    for (const [name, run] of Object.entries(cases)) {
      if (only && !only.includes(name)) continue;
      const env = await open(browser, name);
      try {
        await run(env);
        assert.deepEqual(env.errors, [], `${name}: no page errors`);
        assert.deepEqual(env.blocked, [], `${name}: no external requests`);
        console.log(`PASS ${name}`);
      } catch (error) {
        if (shots) await env.page.screenshot({ path: `${shots}/fail-${name}-${process.pid}.png` });
        console.error(`FAIL ${name}`);
        throw error;
      } finally { await env.context.close(); }
    }
  } finally {
    await browser.close();
    await server.close();
    assert.equal(server.process().exitCode === null && server.process().signalCode === null, false, 'owned Chromium exited');
    console.log(`OWN chromium_pid=${pid} exited`);
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
