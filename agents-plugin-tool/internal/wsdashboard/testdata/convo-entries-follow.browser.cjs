// Bottom auto-follow in real Chromium on the production session page, driven by
// real appended ring entries (the #r-entries merge), burst appends and streaming
// reply growth; upward intent disengages it, reaching the bottom re-engages it.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.EFOLLOW_BASE, updates = process.env.EFOLLOW_UPDATES;
const shots = process.env.EFOLLOW_SHOTS;
console.log(`OWN node_pid=${process.pid}`);

const geometry = f => f.evaluate(() => {
  const c = document.getElementById('convo');
  return { top: c.scrollTop, height: c.scrollHeight, client: c.clientHeight, gap: c.scrollHeight - c.clientHeight - c.scrollTop, mode: c.getAttribute('data-scroll') };
});
const frames = (f, n = 3) => f.evaluate(k => new Promise(done => {
  const step = i => (i ? requestAnimationFrame(() => step(i - 1)) : done());
  step(k);
}), n);
const call = async q => assert.equal((await fetch(updates + '?' + q)).status, 204);
const mode = (f, m, timeout = 3000) => f.waitForFunction(x => document.getElementById('convo').getAttribute('data-scroll') === x, m, { timeout });
const atBottom = async (f, why) => {
  await frames(f);
  const g = await geometry(f);
  assert(g.gap <= 1 && g.mode === 'follow', `${why}: at the bottom and following: ${JSON.stringify(g)}`);
  return g;
};
const entry = async (f, tag) => {
  await call('stage=entry&tag=' + tag);
  await f.waitForFunction(t => document.getElementById('r-entries').textContent.includes(t), tag, { timeout: 10000 });
};

(async () => {
  const server = await chromium.launchServer({ headless: true });
  const pid = server.process().pid;
  console.log(`OWN chromium_pid=${pid}`);
  const browser = await chromium.connect(server.wsEndpoint());
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const evidence = {};
  try {
    await call('stage=initial');
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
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
    const f = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-initial'));
    await f.locator('#composer .wsc-editor').waitFor();
    await f.waitForFunction(() => { const c = document.getElementById('convo'); return c.scrollHeight - c.clientHeight - c.scrollTop <= 2; });
    await atBottom(f, 'initial');

    // (a) Appended entries while at the bottom: each real merge is followed.
    for (const tag of ['ENTRYA1', 'ENTRYA2', 'ENTRYA3']) {
      const before = await geometry(f);
      await entry(f, tag);
      const after = await atBottom(f, tag);
      assert(after.height > before.height + 60, `${tag}: the append really grew the content: ${JSON.stringify({ before, after })}`);
    }
    // A burst of appends (one frame apart) never leaves the bottom.
    for (let i = 0; i < 5; i++) { await call('stage=entry&tag=BURST' + i); await f.waitForTimeout(25); }
    await f.waitForFunction(() => document.getElementById('r-entries').textContent.includes('BURST4'), null, { timeout: 10000 });
    evidence.burst = await atBottom(f, 'burst');
    // Streaming growth of the live reply, and the two together.
    for (const s of ['reply', 'growth']) { const p = await geometry(f); await call('stage=' + s); await f.waitForFunction(x => document.getElementById('r-convlive').textContent.includes('TAIL-' + x), s); const g = await atBottom(f, s); assert(g.height > p.height + 100, s + ' really grows'); }
    await entry(f, 'ENTRYMIX');
    evidence.mixed = await atBottom(f, 'entry after growth');

    // (b) Scrolling up disengages: appends and growth leave the reader alone.
    await f.locator('#convo').hover();
    await page.mouse.wheel(0, -650);
    await mode(f, 'reading');
    await frames(f, 4);
    const held = await geometry(f);
    assert(held.gap > 300, 'really scrolled up: ' + JSON.stringify(held));
    await entry(f, 'ENTRYB1');
    await call('stage=cancelled');
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-cancelled'));
    await frames(f, 4);
    const reading = await geometry(f);
    // The new entry sits above the live reply: the anchor moves #convo down by
    // exactly what was inserted, so what the reader looks at never moves.
    assert(reading.mode === 'reading' && reading.gap > held.gap + 60 && reading.gap > 300, `reader is not pulled back: ${JSON.stringify({ held, reading })}`);

    // (c) Back at the bottom re-engages: the next append and growth follow again.
    await page.mouse.wheel(0, 100000);
    await mode(f, 'follow');
    await atBottom(f, 'wheel back down');
    await entry(f, 'ENTRYC1');
    evidence.rearmed = await atBottom(f, 're-engaged append');
    await call('stage=reply');
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-reply'));
    await atBottom(f, 're-engaged growth');

    // (d) A 1px upward wheel at the bottom (trackpad jitter) moves the view by a
    // pixel; once input is quiet the pane is at the bottom again and follows.
    await f.locator('#convo').hover();
    await page.mouse.wheel(0, -1);
    await mode(f, 'reading', 4000); // the intent is seen first, so the follow below is the re-arm
    await mode(f, 'follow', 4000);
    await entry(f, 'ENTRYD1');
    evidence.jitter = await atBottom(f, 'append after a 1px wheel jitter');
    await call('stage=growth');
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-growth'));
    await atBottom(f, 'growth after a 1px wheel jitter');

    // (e) A shrink that clamps the reader onto the bottom (the live reply
    // collapses below them) leaves them at the bottom: that is FOLLOW too.
    await page.mouse.wheel(0, -200);
    await mode(f, 'reading');
    await frames(f, 4);
    assert((await geometry(f)).gap > 150, 'scrolled up from the bottom');
    await call('stage=initial');
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-initial'));
    await mode(f, 'follow', 4000);
    await atBottom(f, 'clamped onto the bottom');
    await entry(f, 'ENTRYE1');
    evidence.clamped = await atBottom(f, 'append after the clamp');

    assert.deepEqual(errors, [], 'no page errors');
    assert.deepEqual(blocked, [], 'no external requests');
    console.log('PASS entries follow ' + JSON.stringify(evidence));
    await context.close();
  } finally {
    await browser.close();
    await server.close();
    assert.equal(server.process().exitCode === null && server.process().signalCode === null, false, 'owned Chromium exited');
    console.log(`OWN chromium_pid=${pid} exited`);
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
