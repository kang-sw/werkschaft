// Chromium acceptance for the quick-launch cards on the empty pinned page
// (.gal-plus, gal-launch.js): the cards render and respect the page's
// gating, each card runs its toolbar flow and pins the card it makes, the
// narrow views (the always-open narrow gallery, a phone width) lay the cards
// out inside the page, dragging a topic onto the page still pins, a drag
// cancelled or dropped outside leaves the cards clickable, and no page or
// console error shows in either theme. The terminal list/create routes are
// answered here: no shell starts. Run by TestGalleryLaunchBrowser (same daemon
// fixture as TestGalleryBrowser).
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const TID = 't-launch';

async function until(fn, what, ms = 8000) {
  const limit = Date.now() + ms;
  for (;;) {
    let v;
    try { v = await fn(); } catch (e) { v = false; }
    if (v) return v;
    if (Date.now() > limit) throw new Error('timed out: ' + what);
    await new Promise(r => setTimeout(r, 40));
  }
}
async function center(loc) {
  const b = await loc.boundingBox();
  assert(b, 'no box');
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
}
async function grip(loc) {
  await loc.scrollIntoViewIfNeeded();
  let last = '';
  return until(async () => {
    const found = await loc.evaluate(el => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => {
      const r = el.getBoundingClientRect(), y = r.top + r.height / 2, good = [];
      for (let x = r.left + 4; x < r.right - 4; x += 4) {
        const hit = document.elementFromPoint(x, y);
        if (hit && el.contains(hit) && !hit.closest('button, a, input, textarea, select, summary, label, .topic-state')) good.push(x);
      }
      const want = r.left + Math.min(24, r.width / 4);
      good.sort((a, b) => Math.abs(a - want) - Math.abs(b - want));
      done(good.length ? { dx: good[0] - r.left, dy: r.height / 2 } : null);
    }))));
    const b = await loc.boundingBox();
    if (!found || !b) { last = ''; return false; }
    const pt = { x: b.x + found.dx, y: b.y + found.dy }, key = JSON.stringify([pt.x, pt.y, b.width, b.height]);
    if (key !== last) { last = key; return false; }
    return pt;
  }, 'a stable non-control header grip');
}
async function frameOf(tab) {
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor({ state: 'visible' });
  return (await host.elementHandle()).contentFrame();
}
async function seed(context) {
  await context.addInitScript(() => {
    try {
      if (localStorage.getItem('launch-seeded')) return;
      localStorage.setItem('launch-seeded', '1');
      localStorage.setItem('ws.dashboard.cards.livesession', '{}');
      localStorage.removeItem('ws.dashboard.layout');
    } catch (e) { /* opaque-origin frames */ }
  });
}
// The daemon's terminal list is empty; a create answers one fresh terminal
// and its socket is a silent stub.
async function routeTerminal(context, posts) {
  await context.route(/\/s\/livesession\/terminals(\?.*)?$/, route => {
    if (route.request().method() === 'GET') return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) });
    posts.push(route.request().postDataJSON());
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ id: TID, cwd: '/tmp/launchterm', started_at: 2 }) });
  });
  await context.routeWebSocket(new RegExp('/terminals/' + TID + '/ws'), ws => { ws.onMessage(() => {}); ws.send(JSON.stringify({ t: 'hello' })); });
}
// The fixture daemon has no tracker store or ticket graph: those two 404s are
// its baseline, not this page's.
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph/;
const bad = m => m.type() === 'error' && !BASELINE.test(m.text() + ' ' + m.location().url);
async function open(context, errors) {
  const tab = await context.newPage();
  tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
  tab.on('console', m => { if (bad(m)) errors.push('console: ' + m.text() + ' ' + m.location().url); });
  await tab.goto(base + '/s/livesession');
  const page = await frameOf(tab);
  page.on('console', m => { if (bad(m)) errors.push('frame console: ' + m.text() + ' ' + m.location().url); });
  await page.locator('section.topic[data-topic="alpha"]').waitFor({ state: 'attached' });
  await page.waitForFunction(() => window.WsCards && window.WsCards.gallery && window.WsCards.gallery());
  return { tab, page };
}
const rec = page => page.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession') || '{}'));
const leaves = page => page.evaluate(() => {
  const g = JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession') || '{}').gallery;
  return g ? g.pages.map(p => window.WsGallery.leaves(p.root)) : [];
});
const plusDot = page => page.locator('#bgal .gal-dot.empty');
const launch = (page, id) => page.locator(`#bgal .gal-plus [data-launch="${id}"]`);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const done = [];
  try {
    await sceneryAcceptance(browser, done);
    await require('./gallery-dock.browser.cjs')({browser,base,open,seed,routeTerminal,plusDot,done});
    for (const theme of ['dark', 'light']) {
      // ---- wide: render, gating, styling, the three flows ----
      {
        const errors = [], posts = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await routeTerminal(context, posts);
        await seed(context);
        const { tab, page } = await open(context, errors);
        await plusDot(page).click();
        await until(() => page.evaluate(() => document.querySelector('#bgal .gal-plus').hasAttribute('data-active')), 'the + page shows');
        await until(() => launch(page, 'term').isVisible(), 'terminal card renders');
        for (const id of ['term', 'files', 'web', 'scratchpad']) assert.equal(await launch(page, id).isVisible(), true, id + ' card visible');
        const plusText = await page.locator('#bgal .gal-plus').innerText();
        assert.doesNotMatch(plusText, /drag a panel or card here/i, 'no resting drag hint');
        assert.doesNotMatch(plusText, /Drop here to pin/, 'one drag hint at rest: the drop line is hidden');
        assert.equal(await page.locator('#bgal .gal-plus [data-launch]:visible').count(), 4, 'exactly the four built-in kinds');

        if (process.env.WS_GALLERY_SHOTS) await tab.screenshot({ path: process.env.WS_GALLERY_SHOTS + '/launch-' + theme + '.png' });
        // Borderless tonal surface, a lift on hover, a focus ring from the keyboard.
        const look = () => launch(page, 'term').evaluate(el => {
          const s = getComputedStyle(el), p = getComputedStyle(el.closest('.gal-plus'));
          return { border: s.borderTopWidth, shadow: s.boxShadow, bg: s.backgroundColor, pageBg: p.backgroundColor, radius: s.borderRadius };
        });
        const rest = await look();
        assert.equal(rest.border, '0px', theme + ': borderless card');
        assert.equal(rest.shadow, 'none', theme + ': tiles share the dock elevation');
        assert.notEqual(rest.bg, rest.pageBg, theme + ': the card is a tonal step off the page');
        assert.equal(rest.radius, '10px');
        await launch(page, 'term').hover();
        await until(async () => (await look()).bg !== rest.bg, theme + ': hover wash');
        await tab.mouse.move(5, 5);
        await launch(page, 'term').focus();
        await tab.keyboard.press('Tab');
        await tab.keyboard.press('Shift+Tab');
        assert.match(await launch(page, 'term').evaluate(el => getComputedStyle(el).outlineStyle), /solid|auto/, theme + ': focus ring');

        // Terminal: the toolbar's create route runs, the card is pinned.
        await launch(page, 'term').click();
        await until(async () => JSON.stringify(await leaves(page)).includes('"c:'), theme + ': terminal card pinned');
        assert.equal(posts.length, 1, 'one create request');
        assert.equal(posts[0].folder, 'worktree');
        const termRec = (await rec(page)).cards.find(c => c.kind === 'terminal');
        assert.ok(termRec && termRec.pinned, 'the terminal card is stored pinned');
        assert.equal(await page.locator('#bgal .gal-pane [data-card]').count() >= 1, true, 'the card stands in a pane');

        // Back on +: the cards are still there for the next one. Files, then web.
        await plusDot(page).click();
        await until(() => launch(page, 'files').isVisible(), 'cards stay after a pin');
        await launch(page, 'files').click();
        await until(async () => (await leaves(page)).length === 2, theme + ': explorer pinned on its own page');
        assert.ok((await rec(page)).cards.some(c => c.kind === 'explorer' && c.pinned), 'explorer stored pinned');

        await plusDot(page).click();
        await until(() => launch(page, 'web').isVisible(), 'web card after two pins');
        assert.equal(await page.locator('#bgal .gal-plus #gal-launch-form').isVisible(), false, 'form closed at rest');
        await launch(page, 'web').click();
        await until(() => page.locator('#bgal .gal-plus #gal-launch-form .gl-in').isVisible(), 'inline URL form');
        await page.locator('#bgal .gal-plus #gal-launch-form .gl-in').fill('');
        await tab.keyboard.press('Enter');
        assert.equal((await leaves(page)).length, 2, 'an empty target opens nothing');
        await tab.keyboard.press('Escape');
        assert.equal(await page.locator('#bgal .gal-plus #gal-launch-form').isVisible(), false, 'Escape closes the form');
        await launch(page, 'web').click();
        await page.locator('#bgal .gal-plus #gal-launch-form .gl-in').fill('http://localhost:1/launch.html');
        await tab.keyboard.press('Enter');
        await until(async () => (await leaves(page)).length === 3, theme + ': web card pinned');
        assert.ok((await rec(page)).cards.some(c => c.kind === 'web' && c.pinned), 'web card stored pinned');
        assert.deepEqual(errors, [], theme + ': no page or console errors');
        done.push(theme + ' wide: render, styling, terminal/files/web quick-launch and pin');
        await context.close();
      }

      // ---- gating: a page without the terminal capability hides only its card ----
      {
        const errors = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await seed(context);
        await context.route(/\/s\/livesession\/terminals(\?.*)?$/, route => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) }));
        const { page } = await open(context, errors);
        await plusDot(page).click();
        await until(() => launch(page, 'files').isVisible(), 'files card renders');
        // A kind that is not mounted shows no card: take the terminal toolbar button away.
        await page.evaluate(() => {
          const b = document.querySelector('.board-action.tnew');
          window.__tnew = { b, parent: b.parentNode };
          b.remove();
          window.WsCards.refreshLaunch();
        });
        assert.equal(await launch(page, 'term').isVisible(), false, theme + ': no dead terminal button');
        assert.equal(await launch(page, 'files').isVisible(), true);
        await page.evaluate(() => { window.__tnew.parent.appendChild(window.__tnew.b); window.WsCards.refreshLaunch(); });
        assert.equal(await launch(page, 'term').isVisible(), true, theme + ': it returns when the capability does');
        assert.deepEqual(errors, [], theme + ': no errors while gating');
        done.push(theme + ' gating: capability toggles its own card');
        await context.close();
      }

      // ---- drag and drop onto + still pins; the cards dim while a drag runs ----
      {
        const errors = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await routeTerminal(context, []);
        await seed(context);
        const { tab, page } = await open(context, errors);
        await plusDot(page).click();
        await until(() => launch(page, 'term').isVisible(), 'cards on + before the drag');
        const from = await grip(page.locator('section.topic[data-topic="alpha"] > .tophead > .tbar'));
        await tab.mouse.move(from.x, from.y);
        await tab.mouse.down();
        await tab.mouse.move(from.x + 14, from.y + 14, { steps: 4 });
        await until(() => page.evaluate(() => document.documentElement.hasAttribute('data-bdrag')), 'drag running');
        const dim = await launch(page, 'term').evaluate(el => +getComputedStyle(el.closest('.gl-dock')).opacity);
        assert.ok(dim < 1, theme + ': cards step back while dragging');
        const at = await center(page.locator('#bgal .gal-plus'));
        await tab.mouse.move(at.x, at.y, { steps: 8 });
        assert.equal(await page.evaluate(() => document.querySelector('#bgal .gal-plus').classList.contains('drop')), true, 'the page lights as the drop target');
        await tab.mouse.up();
        await until(async () => JSON.stringify(await leaves(page)) === '[["t:alpha"]]', theme + ': drop on the + page docks alpha');
        assert.deepEqual(errors, [], theme + ': no errors after the drop');
        done.push(theme + ' drag-and-drop onto the + page still pins');
        await context.close();
      }

      // ---- narrow: the cards stay inside the page; a quick-launch still pins ----
      for (const vp of [{ width: 1400, height: 900, mobile: false }, { width: 420, height: 860, mobile: true }]) {
        const errors = [];
        const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, hasTouch: vp.mobile, isMobile: vp.mobile, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await routeTerminal(context, []);
        await seed(context);
        const { tab, page } = await open(context, errors);
        assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-gal')), 'narrow', theme + ' ' + vp.width + ': the narrow gallery');
        // A phone shows one column: the strip mirrors the rail (hidden) but
        // its + opens the persistent Conversation launcher page there.
        if (vp.mobile) {
          await until(() => page.evaluate(() => document.getElementById('grid').hasAttribute('data-cv-unified') && getComputedStyle(document.querySelector('#bgal > .gal-rail')).display === 'none'), theme + ' 420: one column hides the rail');
          await page.locator('#conv-tab-add').tap();
          const pop = page.locator('#conv-pages > #conv-plus.gal-plus');
          await until(() => pop.locator('.gl-card[data-launch="files"]').isVisible(), 'cards in the strip + page');
          const inView = await pop.evaluate(p => { const r = p.getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && [...p.querySelectorAll('.gl-card')].every(c => c.hidden || c.getBoundingClientRect().right <= r.right + 0.5); });
          assert.equal(inView, true, theme + ' 420: the launcher and its cards stay in view');
          await pop.locator('.gl-card[data-launch="files"]').tap();
          await until(() => page.evaluate(() => window.WsCards.convo.tabs().some(t => t.root && window.WsGallery.leaves(t.root).some(l => l.startsWith('c:')))), theme + ' 420: explorer pinned from the strip + page');
          assert.deepEqual(errors, [], theme + ' 420: no errors in one column');
          done.push(theme + ' one column 420: the rail hidden; the strip + page launches');
          await context.close();
          continue;
        }
        await until(() => page.locator('#bgal .gal-rail').isVisible(), 'the narrow rail');
        assert.equal(await page.locator('#bgal[data-narrow]').count(), 1, 'data-narrow on the gallery');
        await plusDot(page).click();
        await until(() => page.evaluate(() => document.querySelector('#bgal .gal-plus').hasAttribute('data-active')), 'the + page shows');
        await until(() => launch(page, 'term').isVisible(), 'cards on the narrow + page');
        const fit = await page.evaluate(() => {
          const plus = document.querySelector('#bgal .gal-plus'), pr = plus.getBoundingClientRect();
          const cards = [...plus.querySelectorAll('.gl-card')].filter(c => !c.hidden).map(c => c.getBoundingClientRect());
          return {
            count: cards.length,
            inside: cards.every(r => r.left >= pr.left - 0.5 && r.right <= pr.right + 0.5 && r.width > 100),
            hOverflow: plus.scrollWidth > plus.clientWidth + 1,
            columns: new Set(cards.map(r => Math.round(r.left))).size,
            plusWidth: Math.round(pr.width)
          };
        });
        assert.equal(fit.count, 4, 'four cards');
        assert.equal(fit.inside, true, theme + ' ' + vp.width + ': every card lies inside the page and keeps a usable width');
        assert.equal(fit.hOverflow, false, 'no horizontal overflow');
        const hint = await page.locator('#bgal .gal-plus .gl-hint').count();
        assert.equal(hint, 0, 'no resting drag hint in the narrow view');
        await launch(page, 'files').click();
        await until(async () => JSON.stringify(await leaves(page)).includes('"c:'), theme + ' ' + vp.width + ': explorer pinned from the narrow page');
        assert.deepEqual(errors, [], theme + ' ' + vp.width + ': no errors in the narrow view');
        done.push(theme + ' narrow ' + vp.width + ': cards fit the page (' + fit.columns + ' col, page ' + fit.plusWidth + 'px) and launch');
        await context.close();
      }

      // ---- a drag cancelled or dropped outside: nothing pins, state clears, cards still launch ----
      {
        const errors = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await routeTerminal(context, []);
        await seed(context);
        const { tab, page } = await open(context, errors);
        await page.evaluate(() => { document.addEventListener('pointermove', e => { window.__pid = e.pointerId; }, true); });
        await plusDot(page).click();
        await until(() => launch(page, 'files').isVisible(), 'cards on + before the aborted drags');
        const state = () => page.evaluate(() => {
          const plus = document.querySelector('#bgal .gal-plus'), card = plus.querySelector('[data-launch="files"]'), cs = getComputedStyle(card);
          return { bdrag: document.documentElement.hasAttribute('data-bdrag'), drop: plus.classList.contains('drop'), pe: cs.pointerEvents, opacity: +getComputedStyle(card.closest('.gl-dock')).opacity, hint: plus.querySelector('.gl-hint') ? 'block' : 'none', dropLine: getComputedStyle(plus.querySelector('.gl-drop')).display };
        });
        const settled = { bdrag: false, drop: false, pe: 'auto', opacity: 1, hint: 'none', dropLine: 'none' };
        const startDrag = async () => {
          const from = await grip(page.locator('section.topic[data-topic="alpha"] > .tophead > .tbar'));
          await tab.mouse.move(from.x, from.y);
          await tab.mouse.down();
          await tab.mouse.move(from.x + 14, from.y + 14, { steps: 4 });
          await until(() => page.evaluate(() => document.documentElement.hasAttribute('data-bdrag')), 'drag running');
          const at = await center(page.locator('#bgal .gal-plus'));
          await tab.mouse.move(at.x, at.y, { steps: 8 });
          const live = await state();
          assert.equal(live.drop, true, 'the page lights as the drop target');
          assert.equal(live.pe, 'none', 'cards ignore the pointer during the drag');
          assert.equal(live.hint, 'none', 'the quiet hint steps aside');
          assert.notEqual(live.dropLine, 'none', 'the drop line shows during the drag');
        };

        // 1. pointercancel while over the page
        await startDrag();
        await page.evaluate(() => document.dispatchEvent(new PointerEvent('pointercancel', { pointerId: window.__pid, pointerType: 'mouse', bubbles: true })));
        await until(async () => JSON.stringify(await state()) === JSON.stringify(settled), theme + ': pointercancel clears data-bdrag, .drop and the dimmed cards');
        assert.equal(JSON.stringify(await leaves(page)), '[]', 'a cancelled drag pins nothing');
        await tab.mouse.up();

        // 2. released outside every target
        await startDrag();
        await tab.mouse.move(8, 8, { steps: 8 });
        assert.equal((await state()).drop, false, 'the page unlights once the pointer leaves it');
        await tab.mouse.up();
        await until(async () => JSON.stringify(await state()) === JSON.stringify(settled), theme + ': a drop outside clears the drag state');
        assert.equal(JSON.stringify(await leaves(page)), '[]', 'a drop outside pins nothing');

        // the cards are live again
        await launch(page, 'files').click();
        await until(async () => JSON.stringify(await leaves(page)).includes('"c:'), theme + ': a card still launches after the aborted drags');
        assert.deepEqual(errors, [], theme + ': no errors across the aborted drags');
        done.push(theme + ' aborted drag (pointercancel, drop outside): state clears and the cards stay clickable');
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
  console.log(done.map(d => 'ok  ' + d).join('\n'));
})().catch(e => { console.error(e); process.exit(1); });

async function sceneryAcceptance(browser, done) {
  const ticks = page => page.evaluate(() => new Promise(resolve => {
    let n = 6; function tick() { if (--n) requestAnimationFrame(tick); else resolve(); } requestAnimationFrame(tick);
  }));
  for (const mode of ['dark','light','reduced','unavailable']) {
    console.log('start - Center scenery '+mode);
    const context = await browser.newContext({viewport:{width:1280,height:800},reducedMotion:'no-preference'});
    await seed(context); await routeTerminal(context,[]);
    await context.addInitScript(unavailable => {
      window.__gl={active:0,lost:0}; const seen=new WeakSet(), original=HTMLCanvasElement.prototype.getContext;
      HTMLCanvasElement.prototype.getContext=function(type,...args) {
        if(type==='webgl2' && unavailable) return null;
        const gl=original.call(this,type,...args);
        if(type==='webgl2' && gl && !seen.has(gl)) {
          seen.add(gl); window.__gl.active++;
          const ext=gl.getExtension('WEBGL_lose_context');
          if(ext) { const lose=ext.loseContext.bind(ext); let lost=false;
            ext.loseContext=()=>{if(!lost){lost=true;window.__gl.active--;window.__gl.lost++;}lose();};
          }
        }
        return gl;
      };
    },mode==='unavailable');
    const errors=[], requests=[];
    context.on('request',r=>{if(/gallery-scenery-.*\.mjs/.test(r.url())) requests.push(r.url());});
    const {tab,page}=await open(context,errors);
    if(mode==='reduced') await tab.emulateMedia({reducedMotion:'reduce'});
    await page.evaluate(theme=>document.documentElement.setAttribute('data-theme',theme),mode==='light'?'light':'dark');
    await plusDot(page).click();
    const toggle=page.locator('#bgal .gal-plus .gl-scenery-toggle'), canvas=page.locator('#bgal .gal-plus canvas');
    await toggle.waitFor(); assert.equal(requests.length,0); assert.equal(await page.evaluate(()=>window.__gl.active),0);
    await toggle.click();
    if(mode==='unavailable') {
      await page.waitForFunction(()=>document.querySelector('#bgal .gal-plus .gl-scenery-toggle').getAttribute('aria-pressed')==='false');
      assert.equal(await canvas.count(),0); assert.deepEqual(errors,[]); await context.close(); continue;
    }
    await page.waitForFunction(()=>+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames>=1);
    assert.ok(requests.length>0); assert.equal(await page.evaluate(()=>window.__gl.active),1);
    const frames=()=>canvas.evaluate(el=>{ if(el.getAttribute('data-scenery-frames')!==null) throw new Error('frame attribute must be absent'); return el.__wsSceneryStats.frames; });
    if(mode==='reduced') {
      // ResizeObserver and the weather bridge may each redraw the static frame.
      // Once those startup updates settle, reduced motion must stay frame-free.
      await ticks(page); const settledFrames=await frames();
      await ticks(page); assert.equal(await frames(),settledFrames);
    } else {
      await page.waitForFunction(()=>+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames>=3);
      assert.ok((await canvas.screenshot()).length>10000,'nonblank rendered scenery');
      for(const cls of ['gl-card','gl-scenery-pill']) assert.ok(await page.locator('#bgal .gal-plus .'+cls).first().evaluate(el=>{
        const s=getComputedStyle(el),r=el.getBoundingClientRect();return r.width>0&&r.height>0&&s.color!==s.backgroundColor&&s.opacity!=='0';
      }),'readable surfaces in '+mode);
      if(process.env.WS_SCENERY_CAPTURES) await tab.screenshot({path:require('node:path').join(process.env.WS_SCENERY_CAPTURES,'gal-plus-'+mode+'.png')});
      const before=await canvas.evaluate(el=>[el.dataset.scenerySeed,el.dataset.sceneryArchetype]);
      await page.locator('#bgal .gal-plus .gl-scenery-reseed').click();
      const after=await canvas.evaluate(el=>[el.dataset.scenerySeed,el.dataset.sceneryArchetype]);
      assert.notEqual(before[0],after[0]); assert.notEqual(before[1],after[1]);
      await page.evaluate(()=>document.documentElement.setAttribute('data-bdrag',''));
      await page.waitForFunction(()=>Math.abs(+getComputedStyle(document.querySelector('#bgal .gal-plus .gl-scenery-bg')).opacity-.35)<.01);
      assert.equal(await page.locator('#bgal .gal-plus .gl-scenery-bar').evaluate(el=>getComputedStyle(el).pointerEvents),'none');
      await page.evaluate(()=>document.documentElement.removeAttribute('data-bdrag'));
      for(const gate of ['root','hidden','hold','gallery-inert','inactive','page-inert']) {
        const set=paused=>page.evaluate(({gate,paused})=>{
          const root=document.documentElement,gal=document.querySelector('#bgal'),plus=gal.querySelector('.gal-plus');
          if(gate==='root'){root.toggleAttribute('data-animation-paused',paused);document.dispatchEvent(new Event('ws-page-visibility'));}
          if(gate==='hidden'){Object.defineProperty(document,'hidden',{configurable:true,value:paused});document.dispatchEvent(new Event('visibilitychange'));}
          if(gate==='hold')gal.toggleAttribute('data-session-hold',paused);
          if(gate==='gallery-inert')gal.toggleAttribute('inert',paused);
          if(gate==='inactive')plus.toggleAttribute('data-active',!paused);
          if(gate==='page-inert')plus.toggleAttribute('inert',paused);
        },{gate,paused});
        await set(true); await ticks(page); const n=await frames(); await ticks(page); assert.equal(await frames(),n,gate+': zero FPS');
        await set(false); await page.waitForFunction(n=>+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames>+n,n);
      }
      if(mode==='dark') {
        await tab.emulateMedia({reducedMotion:'reduce'});
        await ticks(page); const nr=await frames(); await ticks(page); assert.equal(await frames(),nr,'live reduced-motion: zero FPS');
        await tab.emulateMedia({reducedMotion:'no-preference'});
        await page.waitForFunction(n=>+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames>+n,nr);
      }
    }
    await toggle.click(); assert.equal(await canvas.count(),0);
    assert.deepEqual(await page.evaluate(()=>window.__gl),{active:0,lost:1});
    if(mode==='dark') {
      await toggle.click(); await page.waitForFunction(()=>+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames>0);
      await canvas.evaluate(el=>el.dispatchEvent(new Event('webglcontextlost',{cancelable:true})));
      await page.waitForFunction(()=>!document.querySelector('#bgal .gal-plus').hasAttribute('data-scenery'));
      assert.equal(await canvas.count(),0);
      // The persistent Conversation launcher shares the scenery lifecycle:
      // an inactive tab keeps its canvas but schedules no animation frames.
      console.log('start - Conversation scenery lifecycle');
      await page.locator('#conv-tab-add').click();
      const convToggle=page.locator('#conv-plus .gl-scenery-toggle'), convCanvas=page.locator('#conv-plus canvas');
      await convToggle.click();
      await page.waitForFunction(()=>+document.querySelector('#conv-plus canvas')?.__wsSceneryStats?.frames>=3);
      const convNode=await convCanvas.elementHandle();
      await page.locator('#conv-sys-group [data-tab-id="main"]').click();
      await ticks(page);
      const paused=await convCanvas.evaluate(el=>el.__wsSceneryStats.frames);
      await ticks(page);
      assert.equal(await convCanvas.evaluate(el=>el.__wsSceneryStats.frames),paused,'Conversation main tab pauses hidden scenery');
      await page.locator('#conv-tab-add').click();
      assert.equal(await convCanvas.evaluate((el,old)=>el===old,convNode),true,'Conversation scenery canvas survives tab switches');
      await page.waitForFunction(n=>+document.querySelector('#conv-plus canvas')?.__wsSceneryStats?.frames>+n,paused);
      await convToggle.click();
      assert.equal(await convCanvas.count(),0,'Conversation scenery toggle releases its canvas');
      done.push('Conversation scenery advances, pauses on main, resumes with the same canvas, and disposes');
      console.log('ok - Conversation scenery lifecycle');
    }
    assert.deepEqual(errors,[],mode+': no uncaught errors'); done.push('scenery '+mode); console.log('ok - Center scenery '+mode); await context.close();
  }
}
