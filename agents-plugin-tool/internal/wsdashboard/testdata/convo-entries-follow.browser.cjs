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
  return { top: c.scrollTop, height: c.scrollHeight, client: c.clientHeight, gap: c.scrollHeight - c.clientHeight - c.scrollTop, mode: c.dataset.scroll,
    jump: document.getElementById('convo-bottom-btn').classList.contains('is-shown') };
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
  assert(g.gap <= 1 && g.mode === 'follow' && !g.jump, `${why}: at the bottom and following: ${JSON.stringify(g)}`);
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
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, locale: 'en-US' });
    await context.addInitScript(() => {
      window.sessionSockets = [];
      window.WebSocket = class extends WebSocket {
        constructor(...args) {
          super(...args);
          if (new URL(this.url).pathname === '/s/livesession/events') window.sessionSockets.push(this);
        }
      };
    });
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

    const regressions = [];
    async function checkFollow(label) {
      const g = await geometry(f);
      console.log(label + ' ' + JSON.stringify(g));
      if (g.mode !== 'follow' || g.gap > 1 || g.jump) regressions.push(label);
      if (g.jump) await f.locator('#convo-bottom-btn').click();
      if (g.mode !== 'follow' && !g.jump) await mode(f, 'follow');
    }

    // Use real WebSocket updates and the server-rendered live summary, ticker and mail.
    await call('stage=tool');
    const turn = f.locator('#r-convlive .d-turn-live');
    await turn.waitFor();
    await f.waitForFunction(() => document.querySelector('#r-convlive .activity')?.textContent.includes('mcp_ws_mailbox_send'));
    await f.locator('#bgbadge').waitFor();
    await frames(f, 5);
    await checkFollow('live tool and mail');
    const beforeComposer = await atBottom(f, 'after tool update');
    const editor = f.locator('#composer .wsc-editor');
    await editor.fill(Array.from({ length: 12 }, (_, i) => 'draft line ' + i).join('\n'));
    const afterComposer = await atBottom(f, 'composer grows during live tool');
    assert(afterComposer.client < beforeComposer.client - 40, JSON.stringify({ beforeComposer, afterComposer }));
    await editor.fill('');
    await atBottom(f, 'composer shrinks');

    // A layout flush after closing a real live turn clamps the browser. Reopening it
    // before scroll dispatch restores the old max, but the clamped offset persists.
    await turn.evaluate(t => { t.open = true; });
    await atBottom(f, 'expanded live tool and mail');
    const clamp = await turn.evaluate(t => {
      const c = document.getElementById('convo');
      const top = c.scrollTop, client = c.clientHeight, height = c.scrollHeight;
      t.open = false;
      const clamped = c.scrollTop;
      t.open = true;
      return { top, clamped, client, height, after: c.scrollHeight };
    });
    assert(clamp.top - clamp.clamped > 20 && clamp.height === clamp.after, JSON.stringify(clamp));
    await frames(f, 5);
    await checkFollow('live turn clamp followed by regrowth');

    // The new stream data must reach the DOM while a one-pixel wheel is still
    // in the recovery window. Freeze Date while the real stream and frames run.
    await f.locator('#convo').hover();
    const jitterAt = Date.now();
    await page.clock.setFixedTime(jitterAt);
    await page.mouse.wheel(0, -1);
    await mode(f, 'reading');
    const jitter = await geometry(f);
    assert(jitter.gap >= 0 && jitter.gap <= 2, JSON.stringify(jitter));
    await call('stage=growth');
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-growth'));
    await frames(f);
    const pending = await geometry(f);
    assert(pending.mode === 'reading' && pending.gap > 2 && !pending.jump, JSON.stringify(pending));
    await page.clock.setSystemTime(Math.max(Date.now(), jitterAt + 1000));
    await mode(f, 'follow');
    await checkFollow('live reply arrives during wheel jitter recovery');
    assert.deepEqual(regressions, [], 'live update lost bottom-follow');

    // Files beside the conversation is a conversation-gallery page now.
    await f.evaluate(() => window.WsCards.convo.focusKind('explorer', true));
    await f.locator('#convo').waitFor({ state: 'hidden' });
    await call('stage=reply');
    await f.waitForFunction(() => document.getElementById('r-convlive').textContent.includes('TAIL-reply'));
    await f.locator('#conv-sys-group [data-tab-id="main"]').click();
    await atBottom(f, 'reveal with newer reply');

    const oldSocketCount = await f.evaluate(() => {
      const sockets = window.sessionSockets;
      const active = sockets.filter(s => s.readyState === WebSocket.OPEN);
      if (active.length !== 1) throw new Error('expected one active session stream');
      active[0].close();
      return sockets.length;
    });
    await call('stage=cancelled');
    await f.waitForFunction(count => window.sessionSockets.length > count &&
      document.getElementById('r-convlive').textContent.includes('TAIL-cancelled'), oldSocketCount);
    await atBottom(f, 'reconnect applies the newer snapshot');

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
