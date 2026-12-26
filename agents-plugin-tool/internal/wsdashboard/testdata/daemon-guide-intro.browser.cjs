// Run by TestDaemonGuideIntroBrowser against an isolated real daemon fixture.
// argv: <daemonBase> <ctrlBase>; optional WS_GUIDE_SHOTS=<dir> keeps screenshots.
// Drives the ws/daemon.monitor start title card (single-fire, FLIP flight into
// the compact chip, clean cancel) and the chip / step HUD overlap avoidance
// against the search pill, the composer, and a spotlight, in headless Chromium.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, ctrl] = process.argv.slice(2);
const shots = process.env.WS_GUIDE_SHOTS || '';
if (shots) fs.mkdirSync(shots, { recursive: true });

async function ctrlJSON(p, body) {
  const res = await fetch(ctrl + p, body ? {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  } : undefined);
  assert.equal(res.status, 200, `${p} returned ${res.status}`);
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
    await new Promise(r => setTimeout(r, 40));
  }
  throw new Error(`timed out waiting for ${label}` + (lastErr ? `: ${lastErr.message}` : ''));
}
const highlight = body => ctrlJSON('/ctrl/highlight', body);
const monitor = body => ctrlJSON('/ctrl/monitor', body);
// Rects clear of each other by at least gap px (touching counts as clear at gap 0).
const clear = (a, b, gap = 0) => a.x + a.w + gap <= b.x || b.x + b.w + gap <= a.x || a.y + a.h + gap <= b.y || b.y + b.h + gap <= a.y;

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
    const context = await browser.newContext({ viewport: { width: 1280, height: 860 }, locale: 'en-US', serviceWorkers: 'block' });
    await stubRoutes(context);
    const page = await context.newPage();
    page.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    const theme = v => page.locator(`#gmenu [data-theme-set="${v}"]`).dispatchEvent('click');
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) problems.push('pageerror: ' + (e.stack || e.message)); });
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });
    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    const tabId = await page.evaluate(() => window.wsDaemonTabId);
    await waitFor('tab registered', async () => (await ctrlJSON('/ctrl/tabs')).tabs.some(t => t.tab_id === tabId && t.visible));
    assert.equal(await page.evaluate(() => typeof window.WsDaemonGuide?.intro?.stats), 'function', 'intro module is bundled');
    assert.equal(await page.evaluate(() => typeof window.WsDaemonGuide?.layout?.run), 'function', 'layout module is bundled');

    // Count every title card node that ever mounts, so a replay cannot hide.
    await page.evaluate(() => {
      window.__intros = 0;
      new MutationObserver(recs => {
        for (const r of recs) for (const n of r.addedNodes) if (n.nodeType === 1 && n.matches('.dg-intro')) window.__intros++;
      }).observe(document.body, { childList: true, subtree: true });
    });
    const intros = () => page.evaluate(() => window.__intros);
    const introNodes = () => page.locator('.dg-intro').count();
    const box = sel => page.evaluate(s => {
      const el = document.querySelector(s);
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { x: r.left, y: r.top, w: r.width, h: r.height };
    }, sel);
    const chipText = () => page.evaluate(() => {
      const c = document.querySelector('.dg-chip');
      return c ? { label: c.querySelector('.dg-chip-label').textContent, full: c.textContent, intro: c.hasAttribute('data-intro'), x: !c.querySelector('.dg-chip-x').hidden } : null;
    });
    const shot = async name => { if (shots) await page.screenshot({ path: path.join(shots, name) }); };
    const settled = async () => {
      await waitFor('title card gone', async () => (await introNodes()) === 0 && !(await page.evaluate(() => window.WsDaemonGuide.intro.stats().active)), 6000);
      await page.waitForTimeout(420);
    };

    // Per-frame samples of the title card, to prove the FLIP flight lands on the chip.
    await page.evaluate(() => {
      window.__samples = [];
      const tick = () => {
        const c = document.querySelector('.dg-intro-card');
        if (c) {
          const r = c.getBoundingClientRect(), s = document.querySelector('.dg-intro-sub');
          window.__samples.push({ cx: r.left + r.width / 2, cy: r.top + r.height / 2, w: r.width, sub: s ? +getComputedStyle(s).opacity : null });
        }
        requestAnimationFrame(tick);
      };
      requestAnimationFrame(tick);
    });

    // The shell's top-center search trigger and the composer both exist.
    const searchSel = '#tkqs, .top-center .tkqs-btn';
    const searchBox = await box(searchSel);
    assert.ok(searchBox && searchBox.w > 20, 'the shell search trigger is visible');
    console.log('search pill', JSON.stringify(searchBox));

    // --- 1. title card: pop-in, center placement, hold, FLIP flight, title-only chip.
    let res = await monitor({ action: 'start', title: 'Settings tour', subtitle: 'Find where everything lives', events: ['guide_step', 'guide_finished'] });
    assert.equal(res.ok, true, JSON.stringify(res));
    assert.equal(res.response.title, 'Settings tour');
    assert.equal(res.response.subtitle, 'Find where everything lives');
    const id1 = res.response.monitor_id;
    await page.locator('.dg-intro').waitFor();
    const card = page.locator('.dg-intro-card');
    assert.equal(await page.locator('.dg-intro-title').textContent(), 'Settings tour');
    assert.equal(await page.locator('.dg-intro-sub').textContent(), 'Find where everything lives');
    assert.equal(await page.evaluate(() => getComputedStyle(document.querySelector('.dg-intro')).pointerEvents), 'none', 'the card never traps clicks');
    assert.equal((await chipText()).intro, true, 'the chip is held back while the card plays');
    await page.waitForTimeout(520);
    const cb = await card.boundingBox();
    assert.ok(Math.abs(cb.x + cb.width / 2 - 640) < 4, 'card is centered horizontally');
    assert.ok(cb.y > 150 && cb.y + cb.height < 700, 'card sits in the middle of the screen');
    await shot('intro-center-dark.png');
    await settled();
    let chip = await chipText();
    assert.equal(chip.label, 'Settings tour');
    assert.equal(chip.intro, false);
    assert.equal(chip.x, true, 'stop action stays on the compact badge');
    assert.ok(!chip.full.includes('Find where everything lives'), 'no subtitle in the compact badge');
    assert.equal(await intros(), 1);
    const cbx = await box('.dg-chip');
    const samples = await page.evaluate(() => window.__samples);
    const first = samples[Math.floor(samples.length * 0.05)], last = samples[samples.length - 1];
    assert.ok(Math.abs(first.cx - 640) < 6, 'the card starts at the screen center');
    assert.ok(Math.hypot(last.cx - (cbx.x + cbx.w / 2), last.cy - (cbx.y + cbx.h / 2)) < 30, 'the flight lands on the chip ' + JSON.stringify({ last, cbx }));
    assert.ok(last.w < first.w * 0.7, 'the card shrinks toward the badge');
    assert.ok(last.sub < 0.05, 'the subtitle has faded out by landing');
    assert.ok(samples.some(s => s.cy < 360 && s.cy > 200 && s.w > first.w * 0.9), 'the card holds near the center before flying');
    assert.ok(clear(cbx, searchBox, 8), 'settled chip is clear of the search pill ' + JSON.stringify({ cbx, searchBox }));

    // --- 2. single fire: a reconnect or repeated push never replays the card.
    const push = id => page.evaluate(i => document.dispatchEvent(new CustomEvent('ws-daemon-guide-monitor', { detail: { active: true, monitors: [{ monitor_id: i, title: 'Settings tour', subtitle: 'again', events: ['guide_step'], expires_in_ms: 60000 }] } })), id);
    await push(id1);
    await push(id1);
    await page.waitForTimeout(250);
    assert.equal(await introNodes(), 0);
    assert.equal(await intros(), 1, 'same monitor id never replays');
    assert.equal((await chipText()).label, 'Settings tour');

    // --- 3. search pill spotlight: the chip glides off it and stays title-only.
    res = await highlight({ action: 'show', id: 'srch', target: { selector: '#tkqs' }, comment: 'Search with Cmd+K' });
    assert.equal(res.ok, true, JSON.stringify(res));
    const target = res.response.rect;
    await page.waitForTimeout(520);
    const moved = await box('.dg-chip');
    assert.ok(clear(moved, { x: target.x - 14, y: target.y - 14, w: target.width + 28, h: target.height + 28 }), 'chip clears the spotlight ' + JSON.stringify({ moved, target }));
    assert.ok(clear(moved, searchBox, 8), 'chip clears the search pill while highlighted');
    await shot('badge-settled-search-highlighted.png');
    await highlight({ action: 'clear_all' });

    // --- 4. stop mid-intro: the card, timers and chip vanish at once.
    res = await monitor({ action: 'start', title: 'Second tour', subtitle: 'Sub two', events: ['guide_step'] });
    const id2 = res.response.monitor_id;
    assert.notEqual(id2, id1);
    await page.locator('.dg-intro').waitFor();
    assert.equal(await page.locator('.dg-intro-title').textContent(), 'Second tour');
    await page.waitForTimeout(200);
    await monitor({ action: 'stop' });
    await waitFor('card and chip removed', async () => (await introNodes()) === 0 && (await page.locator('.dg-chip').count()) === 0, 2000);
    assert.deepEqual(await page.evaluate(() => window.WsDaemonGuide.intro.stats().active), false);
    await page.waitForTimeout(1800);
    assert.equal(await introNodes(), 0, 'no leaked timer re-creates the card');
    assert.equal(await intros(), 2);

    // --- 5. a replacement monitor mid-intro swaps the card, never stacks two.
    await monitor({ action: 'start', title: 'Third tour', subtitle: 'Sub three', events: ['guide_step'] });
    await page.locator('.dg-intro').waitFor();
    await page.waitForTimeout(150);
    await monitor({ action: 'start', title: 'Fourth tour', subtitle: 'Sub four', events: ['guide_step'] });
    await waitFor('fourth card', async () => (await page.locator('.dg-intro-title').allTextContents()).includes('Fourth tour'), 2000);
    assert.equal(await introNodes(), 1);
    await settled();
    assert.equal((await chipText()).label, 'Fourth tour');
    assert.equal(await intros(), 4);

    // --- 6. legacy caller: no title, no card, the existing stop label.
    await monitor({ action: 'start', events: ['guide_step'] });
    await page.locator('.dg-chip').waitFor();
    await page.waitForTimeout(300);
    chip = await chipText();
    assert.equal(chip.label, 'Guide monitoring · Stop');
    assert.equal(chip.x, false);
    assert.equal(await intros(), 4, 'no title, no card');

    // --- 7. light theme card, and reduced motion skips the flight.
    await theme('light');
    await monitor({ action: 'start', title: 'Light tour', subtitle: 'Bright and tidy', events: ['guide_step'] });
    await page.locator('.dg-intro').waitFor();
    await page.waitForTimeout(520);
    await shot('intro-center-light.png');
    await settled();
    await theme('dark');
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await monitor({ action: 'start', title: 'Calm tour', subtitle: 'No fly-in', events: ['guide_step'] });
    await waitFor('calm chip', async () => (await chipText())?.label === 'Calm tour');
    await page.waitForTimeout(300);
    assert.equal((await chipText()).intro, false);
    assert.equal(await introNodes(), 0);
    assert.equal(await intros(), 5, 'reduced motion mounts no card');
    await page.emulateMedia({ reducedMotion: 'no-preference' });

    // --- 8. step HUD: Previous button, composer clearance, spotlight avoidance.
    await page.evaluate(() => {
      const mk = (id, left, top, w, h, label) => {
        const b = document.createElement('button');
        b.id = id;
        b.textContent = label;
        b.style.cssText = `position:fixed;left:${left}px;top:${top}px;width:${w}px;height:${h}px;z-index:5`;
        document.body.appendChild(b);
      };
      mk('t1', 240, 300, 150, 32, 'Tour target one');
      mk('t2', 240, 380, 150, 32, 'Tour target two');
      mk('t3', 240, 460, 150, 32, 'Tour target three');
      mk('low', 520, 700, 240, 46, 'Low target');
    });
    // The composer bar the HUD must clear: the session's own, plus the shell
    // companion composer when it is present.
    const composerBoxes = () => page.evaluate(() => {
      const out = [];
      const add = (el, fr) => {
        const r = el.getBoundingClientRect();
        if (!(r.width > 0 && r.height > 0)) return;
        const o = fr ? fr.getBoundingClientRect() : { left: 0, top: 0 };
        out.push({ x: r.left + o.left, y: r.top + o.top, w: r.width, h: r.height, btns: [...el.querySelectorAll('button')].map(b => { const q = b.getBoundingClientRect(); return { x: q.left + o.left, y: q.top + o.top, w: q.width, h: q.height }; }).filter(q => q.w > 0) });
      };
      document.querySelectorAll('.ccomp, .composer').forEach(el => add(el, null));
      const fr = document.querySelector('.sframe.on');
      fr.contentDocument.querySelectorAll('.ccomp, .composer').forEach(el => add(el, fr));
      return out;
    });
    const comps = await composerBoxes();
    console.log('composers', JSON.stringify(comps.map(c => ({ x: c.x, y: c.y, w: c.w, h: c.h, btns: c.btns.length }))));
    assert.ok(comps.length > 0, 'a visible bottom composer exists');
    await monitor({ action: 'stop' });
    res = await highlight({ action: 'show', id: 'tour', steps: [{ selector: '#t1', message: 'One' }, { selector: '#t2', message: 'Two' }, { selector: '#low', message: 'Three', finish_label: 'Done' }] });
    assert.equal(res.ok, true, JSON.stringify(res));
    const hud = page.locator('.dg-hud');
    const prev = page.locator('.dg-hud-prev');
    await hud.waitFor();
    assert.equal(await prev.isHidden(), true, 'no Previous on the first step');
    const hudClear = async label => {
      await page.waitForTimeout(120);
      const h = await box('.dg-hud');
      const cs = await composerBoxes();
      for (const c of cs) {
        if (h.x < c.x + c.w && c.x < h.x + h.w) assert.ok(h.y + h.h <= c.y - 12 + 0.5, `${label}: HUD sits >= 12px above the composer ${JSON.stringify({ h, c: { x: c.x, y: c.y, w: c.w } })}`);
        for (const b of c.btns) assert.ok(clear(h, b), `${label}: HUD clears composer button ${JSON.stringify(b)}`);
      }
      return h;
    };
    await hudClear('step 1');
    await page.locator('.dg-hud-next').click();
    assert.equal(await prev.isVisible(), true, 'Previous shows from step 2');
    assert.equal(await prev.textContent(), 'Previous');
    assert.equal(await page.locator('.dg-hud-badge').textContent(), '2 / 3');
    const h2 = await hudClear('step 2 with Previous');
    assert.ok(h2.x >= 0 && h2.x + h2.w <= 1280, 'HUD stays inside the viewport');
    await shot('steps-prev-composer-clear.png');
    await prev.click();
    assert.equal(await page.locator('.dg-hud-badge').textContent(), '1 / 3');
    assert.equal(await page.locator('.dg-card-text').first().textContent(), 'One');
    assert.equal(await prev.isHidden(), true);
    await page.locator('.dg-hud-next').click();
    await page.locator('.dg-hud-next').click();
    // Step 3 spotlights a target low on the screen where the HUD would sit.
    await page.waitForTimeout(200);
    const low = await box('#low');
    const h3 = await hudClear('step 3');
    assert.ok(clear(h3, { x: low.x - 4, y: low.y - 4, w: low.w + 8, h: low.h + 8 }), 'HUD clears the highlighted target ' + JSON.stringify({ h3, low }));
    await page.locator('.dg-hud-finish').click();
    await waitFor('HUD gone', async () => (await page.locator('.dg-hud').count()) === 0);
    await page.waitForTimeout(120);
    assert.deepEqual(await page.evaluate(() => window.WsDaemonGuide.layout.stats()), { wired: false, watched: 0, observers: 0, raf_pending: false }, 'layout observers are released with the guide');

    assert.deepEqual(problems, [], 'no console or page errors');
    console.log('daemon guide intro browser test: ok');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e && e.stack || e);
  process.exit(1);
});
