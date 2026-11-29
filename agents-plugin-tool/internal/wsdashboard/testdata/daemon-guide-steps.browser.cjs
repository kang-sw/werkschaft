// Run by TestDaemonGuideStepsBrowser against an isolated real daemon fixture.
// argv: <daemonBase> <ctrlBase>
// Drives the hybrid tutorial (steps[], reflex bubbles, prep pulse, finish CTA,
// companion aura) through the real overlay in headless Chromium.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, ctrl] = process.argv.slice(2);

async function ctrlJSON(path, body) {
  const res = await fetch(ctrl + path, body ? {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  } : undefined);
  assert.equal(res.status, 200, `${path} returned ${res.status}`);
  return res.json();
}

async function waitFor(label, fn, timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs;
  let lastErr = null;
  while (Date.now() < deadline) {
    try {
      const val = await fn();
      if (val) return val;
    } catch (e) {
      lastErr = e;
    }
    await new Promise(r => setTimeout(r, 60));
  }
  throw new Error(`timed out waiting for ${label}` + (lastErr ? `: ${lastErr.message}` : ''));
}

const sleep = ms => new Promise(r => setTimeout(r, ms));
const highlight = body => ctrlJSON('/ctrl/highlight', body);

async function deliveries() {
  const { deliveries: list } = await ctrlJSON('/ctrl/deliveries');
  return (list || []).map(d => {
    const lines = d.body.split('\n');
    return JSON.parse(lines[lines.length - 1]);
  });
}
const hasEvent = (list, name, pred = () => true) =>
  list.some(p => (p.event === name || (p.events || []).includes(name)) && pred(p));

// The fixture daemon serves neither the usage rail nor the tracker list; stub
// them so the zero-console-error assertion only sees real faults.
async function stubRoutes(ctx) {
  await ctx.route(url => url.origin === base && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await ctx.route(url => url.origin === base && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const problems = [];
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 860 },
      colorScheme: 'dark',
      locale: 'en-US',
      serviceWorkers: 'block'
    });
    await stubRoutes(context);
    const page = await context.newPage();
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) problems.push('pageerror: ' + (e.stack || e.message)); });
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });

    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    const tabId = await page.evaluate(() => window.wsDaemonTabId);
    await waitFor('tab registered', async () => (await ctrlJSON('/ctrl/tabs')).tabs.some(t => t.tab_id === tabId && t.visible));
    assert.equal(await page.evaluate(() => typeof window.WsDaemonGuide?.highlight), 'function');
    assert.equal(await page.evaluate(() => typeof window.WsCompanion?.guideReflex?.onState), 'function', 'companion guide reflex is bundled');

    await page.evaluate(() => {
      const mk = (id, left, top, label) => {
        const b = document.createElement('button');
        b.id = id;
        b.textContent = label;
        b.style.cssText = `position:fixed;left:${left}px;top:${top}px;width:150px;height:32px;z-index:5`;
        document.body.appendChild(b);
      };
      mk('t1', 240, 300, 'Tour target one');
      mk('t2', 240, 380, 'Tour target two');
      mk('t3', 240, 460, 'Tour target three');
      window.__pageClicks = [];
      for (const id of ['t1', 't2', 't3']) document.getElementById(id).addEventListener('click', () => window.__pageClicks.push(id));
      // A companion root stands in when the stage is not mounted in this fixture.
      if (!document.querySelector('.ws-companion')) {
        const c = document.createElement('div');
        c.className = 'ws-companion';
        c.id = 'fake-companion';
        c.style.cssText = 'position:fixed;left:8px;bottom:8px;width:60px;height:60px';
        const hit = document.createElement('div');
        hit.className = 'ws-companion-hit';
        hit.style.cssText = 'width:60px;height:60px';
        c.appendChild(hit);
        document.body.appendChild(c);
      }
      window.__states = [];
      document.addEventListener('ws:guide-state', e => window.__states.push(e.detail));
    });

    const mon = await ctrlJSON('/ctrl/monitor', { action: 'start', events: ['guide_step', 'guide_finished'], debounce_ms: 400 });
    assert.equal(mon.ok, true, JSON.stringify(mon));
    const hud = page.locator('.dg-hud');
    const badge = () => page.locator('.dg-hud-badge').textContent();
    const states = () => page.evaluate(() => window.__states.map(s => s.state));
    const aura = () => page.evaluate(() => document.querySelector('.ws-companion').getAttribute('data-guide'));

    // --- 1. steps[]: HUD badge, off-target bubble, 0ms after-click and Next.
    let res = await highlight({
      action: 'show', id: 'tour',
      steps: [
        { selector: '#t1', message: 'Step one', after_click_message: 'Clicked one!', off_target_message: 'Click the highlighted button' },
        { selector: '#t2', message: 'Step two', next_label: 'Continue' },
        { selector: '#t3', message: 'Step three', finish_label: 'Finish now' }
      ]
    });
    assert.equal(res.ok, true, JSON.stringify(res));
    assert.equal(res.response.steps, 3);
    assert.equal(res.response.scope, 'shell');
    await hud.waitFor();
    assert.equal(await badge(), '1 / 3');
    assert.equal(await page.locator('.dg-hud-badge').getAttribute('aria-label'), 'Step 1 of 3');
    assert.equal(await page.locator('.dg-hud-next').textContent(), 'Next');
    assert.equal(await page.locator('.dg-hud-finish').isHidden(), true);
    assert.equal(await page.locator('.dg-card-text').first().textContent(), 'Step one');
    assert.equal(await aura(), 'active', 'companion aura follows the guide');
    const hudBox = await hud.boundingBox();
    assert.ok(hudBox.x >= 0 && hudBox.x + hudBox.width <= 1280 && hudBox.y + hudBox.height <= 860, 'HUD stays inside the viewport');

    // Off-target click (inside the session frame): a bubble at the cursor.
    await page.mouse.click(700, 520);
    const off = page.locator('.dg-bubble[data-kind="off"]');
    await off.waitFor();
    assert.equal(await off.textContent(), 'Click the highlighted button');
    let b = await off.boundingBox();
    assert.ok(Math.abs(b.x - 712) <= 3 && b.y + b.height <= 520 && b.y >= 8, 'bubble anchored at the cursor: ' + JSON.stringify(b));
    // Clamped at the viewport corner.
    await page.mouse.click(1276, 6);
    await waitFor('clamped bubble', async () => {
      const r = await page.locator('.dg-bubble[data-kind="off"]').boundingBox();
      return r && r.x + r.width <= 1280 - 7 && r.y >= 7 && r.x > 900;
    });
    // Clicks on the HUD and the card are not off-target clicks.
    await page.waitForFunction(() => !document.querySelector('.dg-bubble[data-kind="off"]'), null, { timeout: 5000 });
    await page.locator('.dg-hud-badge').click();
    await page.locator('.dg-card-text').first().click();
    await sleep(150);
    assert.equal(await page.locator('.dg-bubble').count(), 0, 'HUD / card clicks spawn no bubble');

    // after_click_message answers inside the click task itself (0ms).
    const sync = await page.evaluate(() => {
      const t = document.getElementById('t1');
      t.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 300, clientY: 316 }));
      const el = document.querySelector('.dg-bubble[data-kind="after"]');
      return { text: el && el.textContent, pageClicks: window.__pageClicks.slice() };
    });
    assert.equal(sync.text, 'Clicked one!', 'bubble exists in the same task as the click');
    assert.deepEqual(sync.pageClicks, ['t1'], 'the click still reaches the page');
    assert.equal(await badge(), '1 / 3', 'a target click on a next-step never advances by itself');

    // Static advance: step two is on screen in the same task as the Next click.
    const adv = await page.evaluate(() => {
      const spots = () => [...document.querySelectorAll('.dg-spot')].filter(s => !s.hidden).map(s => s.style.transform);
      const before = spots();
      document.querySelector('.dg-hud-next').click();
      return {
        before, after: spots(), badge: document.querySelector('.dg-hud-badge').textContent,
        card: document.querySelector('.dg-card-text').textContent, next: document.querySelector('.dg-hud-next').textContent
      };
    });
    assert.notDeepEqual(adv.before, adv.after, 'the spotlight moved synchronously');
    assert.equal(adv.badge, '2 / 3');
    assert.equal(adv.card, 'Step two');
    assert.equal(adv.next, 'Continue');
    assert.equal(await page.locator('.dg-spot:not([hidden])').count(), 1, 'one spotlight per script');
    await page.locator('.dg-hud-next').click();
    assert.equal(await badge(), '3 / 3');
    assert.equal(await page.locator('.dg-hud-next').isHidden(), true);
    const fin = page.locator('.dg-hud-finish');
    assert.equal(await fin.isVisible(), true);
    assert.equal((await fin.textContent()).trim(), 'Finish now');
    await sleep(900);
    assert.equal(hasEvent(await deliveries(), 'guide_step'), false, 'static steps never wake the brain');
    await fin.click();
    await page.waitForFunction(() => !document.querySelector('.dg-hud') && !document.querySelector('.dg-spot'));
    await waitFor('guide_finished reaches the caller', async () => hasEvent(await deliveries(), 'guide_finished', p => p.reason === 'finished' && p.step === 3 && p.total === 3 && p.highlight_id === 'tour'), 6000);
    const seq = await states();
    for (const s of ['start', 'off_target', 'after_click', 'advance', 'finish']) assert.ok(seq.includes(s), `state ${s} announced: ${seq}`);
    await waitFor('finish aura released', async () => (await aura()) === null, 4000);
    assert.equal(await page.evaluate(() => window.WsDaemonGuide.script()), null);

    // --- 2. Interaction step: the click returns control with a prep pulse.
    await sleep(900);
    res = await highlight({
      action: 'show', id: 'tour2',
      steps: [
        { selector: '#t1', message: 'Press it', interaction: 'click', next_prep_message: 'Opening the next screen…', after_click_message: 'Pressed!' },
        { selector: '#t2', message: 'Second' }
      ]
    });
    assert.equal(res.ok, true, JSON.stringify(res));
    assert.equal(await page.locator('.dg-hud-next').isHidden(), true, 'interaction steps have no Next');
    await page.locator('#t1').click();
    assert.equal(await page.locator('.dg-bubble[data-kind="after"]').textContent(), 'Pressed!');
    const status = page.locator('.dg-hud-status');
    await status.waitFor({ state: 'visible' });
    assert.equal((await page.locator('.dg-hud-status-text').textContent()).trim(), 'Opening the next screen…');
    assert.equal(await badge(), '1 / 2');
    assert.equal(await page.locator('.dg-spot:not([hidden])').count(), 0, 'spotlight released while preparing');
    assert.equal(await aura(), 'prep');
    const pulsing = await page.evaluate(() => document.getAnimations().filter(a => a.animationName === 'dg-work' && a.playState === 'running').length);
    assert.equal(pulsing, 1, 'working pulse runs while preparing');
    await waitFor('guide_step reaches the caller', async () => hasEvent(await deliveries(), 'guide_step', p => p.reason === 'click' && p.step === 1 && p.total === 2), 6000);
    // The brain answers with the next highlight: prep ends, no stale HUD.
    res = await highlight({ action: 'show', id: 'tour2', target: { selector: '#t2' }, comment: 'Now here' });
    assert.equal(res.ok, true, JSON.stringify(res));
    assert.equal(await page.locator('.dg-hud').count(), 0);
    assert.equal(await page.locator('.dg-spot:not([hidden])').count(), 1);
    assert.equal(await aura(), null);
    await highlight({ action: 'clear_all' });

    // --- 3. Single step: finish CTA with default label, × dismissal reason.
    res = await highlight({ action: 'show', id: 'solo', target: { selector: '#t3' }, comment: 'Last one', is_final: true });
    assert.equal(res.ok, true, JSON.stringify(res));
    assert.equal((await page.locator('.dg-hud-finish').textContent()).trim(), 'Finish tutorial');
    assert.equal(await page.locator('.dg-hud-badge').isHidden(), true);
    await sleep(900);
    await page.locator('.dg-card-close').click();
    await page.waitForFunction(() => !document.querySelector('.dg-hud'));
    await waitFor('dismissed reaches the caller', async () => hasEvent(await deliveries(), 'guide_finished', p => p.reason === 'dismissed'), 6000);

    // --- 4. Legacy single step: no HUD, no bubbles, spotlight stays.
    res = await highlight({ action: 'show', id: 'plain', target: { selector: '#t1' }, comment: 'Plain' });
    assert.equal(res.ok, true, JSON.stringify(res));
    assert.equal(await page.locator('.dg-hud').count(), 0);
    await page.locator('#t1').click();
    await sleep(150);
    assert.equal(await page.locator('.dg-bubble').count(), 0);
    assert.equal(await page.locator('.dg-spot:not([hidden])').count(), 1);
    await highlight({ action: 'clear_all' });
    await waitFor('layer settles', async () => (await page.evaluate(() => window.WsDaemonGuide.stats().slots)) === 0);

    // --- 5. Teardown: nothing left behind, finite animations only.
    await page.waitForFunction(() => document.getAnimations().filter(a => /^dg-|^ws-guide/.test(a.animationName || '') && a.playState === 'running').length === 0, null, { timeout: 5000 });
    assert.equal(await page.locator('.dg-hud, .dg-bubble, .dg-spot, .dg-card').count(), 0);
    assert.equal(await page.evaluate(() => window.WsDaemonGuide.script()), null);
    assert.equal(await aura(), null);

    // --- 6. A Korean shell shows the localized default CTA.
    await page.close();
    const ko = await browser.newContext({ viewport: { width: 1280, height: 860 }, colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block' });
    await stubRoutes(ko);
    const kp = await ko.newPage();
    kp.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) problems.push('pageerror(ko): ' + (e.stack || e.message)); });
    kp.on('console', m => { if (m.type() === 'error') problems.push('console.error(ko): ' + m.text()); });
    await kp.goto(base + '/s/livesession');
    await kp.frameLocator('.sframe.on').locator('#grid').waitFor();
    const koTab = await kp.evaluate(() => window.wsDaemonTabId);
    await waitFor('ko tab is the only live tab', async () => {
      const { tabs } = await ctrlJSON('/ctrl/tabs');
      const live = tabs.filter(t => t.visible);
      return live.length === 1 && live[0].tab_id === koTab;
    });
    const lang = await kp.evaluate(() => window.wsI18n && window.wsI18n.lang);
    if (lang === 'ko') {
      await kp.evaluate(() => {
        const b = document.createElement('button');
        b.id = 'k1';
        b.textContent = 'ko target';
        b.style.cssText = 'position:fixed;left:240px;top:300px;width:150px;height:32px;z-index:5';
        document.body.appendChild(b);
      });
      res = await highlight({ action: 'show', id: 'ko', steps: [{ selector: '#k1', message: '하나' }, { selector: '#k1', message: '둘' }] });
      assert.equal(res.ok, true, JSON.stringify(res));
      assert.equal((await kp.locator('.dg-hud-next').textContent()).trim(), '다음');
      await kp.locator('.dg-hud-next').click();
      assert.equal((await kp.locator('.dg-hud-finish').textContent()).trim(), '튜토리얼 끝내기');
      assert.equal(await kp.locator('.dg-hud-badge').textContent(), '2 / 2');
      await highlight({ action: 'clear_all' });
    } else {
      console.log('ko locale not negotiated by the fixture (lang=' + lang + '); localized CTA covered by the node test');
    }

    assert.deepEqual(problems, [], 'no console or page errors');
    console.log('daemon guide steps browser test: ok');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e && e.stack || e);
  process.exit(1);
});
