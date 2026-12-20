// Run by TestRailTreeStopBrowser against disposable fixture sessions.
// argv: daemon base URL, control server URL, optional absolute screenshot dir.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, control, shots] = process.argv.slice(2);

const row = (id) => `#r-rail .rs[data-rid="${id}"]`;
const menu = '.rpop.rmenu:not([hidden])';

async function openPage(browser, opts = {}) {
  const lang = opts.lang || 'ko';
  const ctx = await browser.newContext({
    viewport: { width: 1680, height: 900 },
    locale: lang === 'ko' ? 'ko-KR' : 'en-US',
    colorScheme: opts.scheme || 'light',
    reducedMotion: opts.reducedMotion || 'no-preference',
  });
  await ctx.addCookies([{ name: 'ws_dashboard_lang', value: lang, url: base }]);
  const page = await ctx.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto(base + '/s/saferow');
  await page.waitForFunction(() => !!window.WsRail && !!window.WsHoldConfirm);
  await page.locator(row('saferow')).waitFor({ state: 'attached' });
  if (!(await page.locator(row('saferow')).isVisible())) {
    await page.locator('#railbtn').click();
    await page.locator(row('saferow')).waitFor();
  }
  return { ctx, page, errors };
}

// rail.stop.* are server-rendered template keys, so they are not in the
// client wsT table (which carries js.* only); expect the localized table text.
const RAIL = {
  ko: {
    safe: '절전 · 유휴 세션 클릭해 중지 (실행 중인 하위 에이전트·작업 없음)',
    tree: '트리 중지 · 1.5초 길게 눌러 이 세션과 살아 있는 하위 에이전트·실행 중 작업을 모두 종료 (세션 재개 가능)',
    unsafe: '중지 · 길게 눌러 실행 중인 프로세스 종료',
  },
  en: {
    safe: 'Sleep · click to stop an idle session with no active subagents or tasks',
    tree: 'Stop tree · hold 1.5s to stop this session and all live subagents and running tasks (sessions stay resumable)',
    unsafe: 'Stop · hold to end active process',
  },
};

async function strings(page) {
  const client = await page.evaluate(() => ({
    lang: (window.wsI18n && window.wsI18n.lang) || '',
    hint: wsT('js.hold.hint'),
    leadStop: wsT('js.lead.stop'),
    leadStopNote: wsT('js.lead.stop.note'),
    partial: wsT('js.rail.stop.tree.partial', 1),
    unsupported: wsT('js.rail.stop.tree.unsupported'),
  }));
  const rail = RAIL[client.lang];
  assert.ok(rail, 'known dashboard language: ' + client.lang);
  return { ...rail, ...client };
}

function stopInfo(page, id) {
  return page.locator(row(id) + ' .drstop').evaluate((el) => {
    const use = el.querySelector('use');
    return {
      cls: el.className,
      safe: el.getAttribute('data-safe'),
      tree: el.getAttribute('data-tree'),
      mode: el.getAttribute('data-hold-mode'),
      title: el.getAttribute('title'),
      aria: el.getAttribute('aria-label'),
      hint: el.getAttribute('data-hold-hint'),
      icon: use ? (use.getAttribute('href') || use.getAttribute('xlink:href')) : '',
    };
  });
}

async function interceptStop(page, id, respond) {
  const pattern = `**/agents/${id}/stop`;
  const posts = [];
  await page.route(pattern, async (route) => {
    const body = route.request().postDataJSON();
    posts.push(body);
    await respond(route, body, posts.length);
  });
  return { posts, release: () => page.unroute(pattern) };
}

async function openMenu(page, id) {
  await page.locator(row(id) + ' .rid').click({ button: 'right' });
  await page.locator(menu).waitFor();
}

async function clearToasts(page) {
  await page.evaluate(() => {
    const box = document.getElementById('wstoasts');
    if (box) box.replaceChildren();
  });
}

async function toastText(page) {
  const loc = page.locator('.wstoast').first();
  await loc.waitFor();
  return (await loc.textContent()).trim();
}

async function holdRailStop(page, id, route, startCount) {
  const rowLoc = page.locator(row(id));
  await rowLoc.hover();
  const ctl = rowLoc.locator('.drstop');
  await ctl.focus();
  await page.keyboard.press('Space');
  assert.equal(route.posts.length, startCount, 'a single press on a hold control sends nothing');
  await page.keyboard.down('Space');
  await waitUntil('hold reaches ready', async () => (await ctl.getAttribute('data-hold-state')) === 'ready');
  await page.keyboard.up('Space');
  await waitUntil('held stop posted', () => route.posts.length === startCount + 1);
  return ctl;
}

async function captureControls(page) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  for (const [id, name] of [
    ['saferow', 'rail-tree-stop-safe'],
    ['treerow', 'rail-tree-stop-tree'],
    ['unsaferow', 'rail-tree-stop-busy'],
  ]) {
    await page.locator(row(id)).hover();
    await page.locator(row(id) + ' .d-rhover').waitFor({ state: 'visible' });
    await page.locator('#r-rail').screenshot({ path: path.join(shots, name + '.png'), animations: 'disabled' });
  }
  await page.mouse.move(5, 5);
  await openMenu(page, 'saferow');
  await page.locator(menu + ' .lmenu-life .spact[data-safe]').waitFor();
  await page.screenshot({ path: path.join(shots, 'rail-tree-stop-menu.png'), animations: 'disabled' });
  await page.keyboard.press('Escape');
  await waitUntil('row menu closed', async () => (await page.locator(menu).count()) === 0);
}

async function behaviour(browser) {
  // Markup, controls screenshot, safe 1-click, and tree hold.
  {
    const { ctx, page, errors } = await openPage(browser);
    try {
      const s = await strings(page);
      assert.ok(s.safe.includes('절전'), 'Korean rail.stop.safe');
      assert.ok(s.tree.includes('트리 중지'), 'Korean rail.stop.tree');
      assert.ok(s.unsafe.includes('중지'), 'Korean rail.stop.unsafe');
      assert.equal(s.leadStop, '이 프로세스만 끄기');

      const safe = await stopInfo(page, 'saferow');
      assert.match(safe.cls, /\bd-stop-safe\b/);
      assert.equal(safe.safe, '1');
      assert.equal(safe.tree, '0');
      assert.equal(safe.mode, 'radial');
      assert.equal(safe.title, s.safe);
      assert.equal(safe.aria, s.safe);
      assert.equal(safe.hint, s.tree);
      assert.equal(safe.icon, '#i-moon');

      for (const [id, label] of [['treerow', 'live idle child'], ['execrow', 'live subtree agent exec']]) {
        const tree = await stopInfo(page, id);
        assert.match(tree.cls, /\bd-stop-unsafe\b/, label + ' hold class');
        assert.equal(tree.safe, '0', label + ' data-safe');
        assert.equal(tree.tree, '1', label + ' data-tree');
        assert.equal(tree.title, s.tree, label + ' title');
        assert.equal(tree.aria, s.tree, label + ' aria');
        assert.equal(tree.hint, null, label + ' no hint override');
        assert.equal(tree.icon, '#i-stop', label + ' stop icon');
      }

      const busy = await stopInfo(page, 'unsaferow');
      assert.match(busy.cls, /\bd-stop-unsafe\b/);
      assert.equal(busy.safe, '0');
      assert.equal(busy.tree, '0');
      assert.equal(busy.title, s.unsafe);
      assert.equal(busy.aria, s.unsafe);
      assert.equal(busy.hint, null);
      assert.equal(busy.icon, '#i-stop');

      await captureControls(page);

      const safeRoute = await interceptStop(page, 'saferow', (route) => route.fulfill({
        status: 200,
        json: { id: 'saferow', can_control: true, process: false, tree_stopped: true, stopped: ['saferow'] },
      }));
      await page.locator(row('saferow')).hover();
      await page.locator(row('saferow') + ' .drstop').click();
      await waitUntil('safe 1-click posted', () => safeRoute.posts.length === 1);
      assert.deepEqual(safeRoute.posts[0], { safe_only: true, tree: true }, 'safe rail click asks for atomic tree-safe stop');
      await safeRoute.release();

      const treeRoute = await interceptStop(page, 'treerow', (route) => route.fulfill({
        status: 200,
        json: { id: 'treerow', can_control: true, process: false, tree_stopped: true, stopped: ['treerow', 'child'] },
      }));
      await holdRailStop(page, 'treerow', treeRoute, 0);
      assert.deepEqual(treeRoute.posts, [{ tree: true }], 'tree-active row requires hold and posts tree:true');
      await treeRoute.release();
      assert.deepEqual(errors, [], 'no page errors in markup/click/hold');
    } finally {
      await ctx.close();
    }
  }

  // Partial failure toast on the live subtree agent-exec row.
  {
    const { ctx, page, errors } = await openPage(browser);
    try {
      const s = await strings(page);
      await clearToasts(page);
      const route = await interceptStop(page, 'execrow', (r) => r.fulfill({
        status: 200,
        json: {
          id: 'execrow', can_control: true, process: false, tree_stopped: true,
          failed: [{ id: 'exec-child', stage: 'process', error: 'wedged holder' }],
        },
      }));
      await holdRailStop(page, 'execrow', route, 0);
      assert.deepEqual(route.posts, [{ tree: true }]);
      await waitUntil('partial failure toast appears', async () => (await page.locator('.wstoast').count()) > 0);
      assert.equal(await toastText(page), s.partial, 'partial failure toast names the failed count');
      assert.ok(!(await page.locator('.wstoast').first().textContent()).includes(s.unsupported));
      await route.release();
      assert.deepEqual(errors, [], 'no page errors in partial failure');
    } finally {
      await ctx.close();
    }
  }

  // Older server HTTP 200 without tree_stopped must warn instead of claiming success.
  {
    const { ctx, page, errors } = await openPage(browser);
    try {
      const s = await strings(page);
      await clearToasts(page);
      const route = await interceptStop(page, 'treerow', (r) => r.fulfill({
        status: 200,
        json: { id: 'treerow', can_control: true, process: false },
      }));
      await holdRailStop(page, 'treerow', route, 0);
      assert.deepEqual(route.posts, [{ tree: true }]);
      await waitUntil('unsupported tree-stop toast appears', async () => (await page.locator('.wstoast').count()) > 0);
      assert.equal(await toastText(page), s.unsupported, 'older server response shows reload/unsupported warning');
      await route.release();
      assert.deepEqual(errors, [], 'no page errors in unsupported response');
    } finally {
      await ctx.close();
    }
  }

  // Context menu keeps single-process stop: 1-click {safe_only:true}, self-busy hold {}.
  {
    const { ctx, page, errors } = await openPage(browser);
    try {
      const s = await strings(page);
      const safeRoute = await interceptStop(page, 'saferow', (r) => r.fulfill({
        status: 200,
        json: { id: 'saferow', can_control: true, process: false },
      }));
      await openMenu(page, 'saferow');
      const safeStop = page.locator(menu + ' .lmenu-life .spact[data-safe]');
      await safeStop.waitFor();
      assert.equal(await safeStop.getAttribute('data-safe'), '1');
      let text = await safeStop.textContent();
      assert.ok(text.includes(s.leadStop), 'context menu names Stop this process only');
      assert.ok(text.includes(s.leadStopNote), 'context menu note explains subagents continue');
      await safeStop.click();
      await waitUntil('context menu 1-click posted', () => safeRoute.posts.length === 1);
      assert.deepEqual(safeRoute.posts[0], { safe_only: true }, 'context menu 1-click stays self-only safe');
      await page.locator(menu).waitFor({ state: 'hidden' });
      await safeRoute.release();

      const busyRoute = await interceptStop(page, 'unsaferow', (r) => r.fulfill({
        status: 200,
        json: { id: 'unsaferow', can_control: true, process: false },
      }));
      await openMenu(page, 'unsaferow');
      const busyStop = page.locator(menu + ' .lmenu-life .spact[data-safe="0"]');
      await busyStop.waitFor();
      text = await busyStop.textContent();
      assert.ok(text.includes(s.leadStop));
      assert.ok(text.includes(s.leadStopNote));
      assert.ok(text.includes(s.hint), 'self-busy menu note carries hold hint');
      await busyStop.focus();
      await page.keyboard.press('Space');
      assert.equal(busyRoute.posts.length, 0, 'single press on self-busy menu stop sends nothing');
      await page.keyboard.down('Space');
      await waitUntil('menu hold reaches ready', async () => (await busyStop.getAttribute('data-hold-state')) === 'ready');
      await page.keyboard.up('Space');
      await waitUntil('context menu hold posted', () => busyRoute.posts.length === 1);
      assert.deepEqual(busyRoute.posts, [{}], 'context menu self-busy hold posts legacy empty body');
      await page.locator(menu).waitFor({ state: 'hidden' });
      await busyRoute.release();
      assert.deepEqual(errors, [], 'no page errors in context menu');
    } finally {
      await ctx.close();
    }
  }

  // Rail 409 flips only .drstop, leaves context menu 1-click safe, and drops stale override.
  {
    const { ctx, page, errors } = await openPage(browser);
    try {
      const s = await strings(page);
      const route = await interceptStop(page, 'saferow', async (r, body, n) => {
        if (n === 1) {
          await r.fulfill({ status: 409, contentType: 'text/plain', body: 'session no longer safe to stop' });
          return;
        }
        await r.fulfill({ status: 200, json: { id: 'saferow', can_control: true, process: false, safe_stop: true } });
      });
      await page.locator(row('saferow')).hover();
      const railStop = page.locator(row('saferow') + ' .drstop');
      await railStop.click();
      await waitUntil('rail safe stop refused', () => route.posts.length === 1);
      assert.deepEqual(route.posts[0], { safe_only: true, tree: true });
      await waitUntil('rail 409 flips button to hold', async () => {
        const info = await stopInfo(page, 'saferow');
        return info.safe === '0' && /\bd-stop-unsafe\b/.test(info.cls) && info.icon === '#i-stop';
      });
      const flipped = await stopInfo(page, 'saferow');
      assert.equal(flipped.title, s.tree, '409 title uses localized tree hold hint');
      assert.equal(flipped.aria, s.tree, '409 aria-label uses localized tree hold hint');
      assert.notEqual(flipped.title, s.safe);
      assert.notEqual(flipped.title, 'rail.stop.tree');
      await waitUntil('409 hold hint toast appears', async () => (await page.locator('.wstoast').count()) > 0);
      assert.ok((await toastText(page)).includes(s.hint), '409 hints the hold gesture');

      await railStop.focus();
      await page.keyboard.press('Space');
      assert.equal(route.posts.length, 1, 'single press after 409 sends nothing');

      // The rail-scoped override must not disable context-menu single-process 1-click.
      await openMenu(page, 'saferow');
      const menuStop = page.locator(menu + ' .lmenu-life .spact[data-safe="1"]');
      await menuStop.waitFor();
      assert.ok((await menuStop.textContent()).includes(s.leadStop));
      await menuStop.click();
      await waitUntil('context menu safe stop posted after rail 409', () => route.posts.length === 2);
      assert.deepEqual(route.posts[1], { safe_only: true }, 'context menu remains self-only 1-click');
      await page.locator(menu).waitFor({ state: 'hidden' });

      // Fresh server markup that already renders hold-to-stop clears the stale override;
      // a later fresh safe moon must stay safe instead of being re-flipped.
      let resp = await fetch(control + '?saferow_live_tree=1');
      assert.equal(resp.status, 204);
      const layout = (body) => page.evaluate(async (body) => {
        const r = await fetch('/rail/layout', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        });
        return { status: r.status, body: await r.json() };
      }, body);
      let answer = await layout({ op: 'star', rid: 'saferow' });
      assert.equal(answer.status, 200);
      assert.equal(answer.body.applied, true);
      await waitUntil('fresh hold markup arrives', async () => {
        const info = await stopInfo(page, 'saferow');
        return info.tree === '1' && info.safe === '0' && /\bd-stop-unsafe\b/.test(info.cls) && info.title === s.tree;
      });

      resp = await fetch(control + '?saferow_live_tree=0');
      assert.equal(resp.status, 204);
      answer = await layout({ op: 'unstar', rid: 'saferow' });
      assert.equal(answer.status, 200);
      assert.equal(answer.body.applied, true);
      await waitUntil('fresh safe markup stays safe after stale override cleanup', async () => {
        const info = await stopInfo(page, 'saferow');
        return info.tree === '0' && info.safe === '1' && /\bd-stop-safe\b/.test(info.cls) && info.title === s.safe;
      });
      await route.release();
      assert.deepEqual(errors, [], 'no page errors in 409/override cleanup');
    } finally {
      await ctx.close();
    }
  }

  // Reduced-motion radial hold skips the animation but still confirms the tree stop.
  {
    const { ctx, page, errors } = await openPage(browser, { reducedMotion: 'reduce' });
    try {
      const route = await interceptStop(page, 'treerow', (r) => r.fulfill({
        status: 200,
        json: { id: 'treerow', can_control: true, process: false, tree_stopped: true, stopped: ['treerow'] },
      }));
      await page.locator(row('treerow')).hover();
      const ctl = page.locator(row('treerow') + ' .drstop');
      await ctl.focus();
      await page.keyboard.down('Space');
      await waitUntil('reduced-motion hold active', async () => (await ctl.getAttribute('data-hold-state')) === 'holding');
      const active = await ctl.evaluate((el) => {
        const p = getComputedStyle(el, '::before');
        return { animationName: p.animationName, opacity: p.opacity, transform: p.transform };
      });
      assert.equal(active.animationName, 'none', 'reduced motion disables radial animation');
      // The later dashboard-rail-leads.css reduced-motion rule keeps a static
      // dim fill while holding (opacity .45) and fills fully when ready.
      assert.notEqual(active.opacity, '0', 'reduced motion shows a static visible fill');
      assert.match(active.transform, /^matrix\(1, 0, 0, 1, 0, 0\)$/, 'reduced motion uses full-scale static fill');
      await waitUntil('reduced-motion hold ready', async () => (await ctl.getAttribute('data-hold-state')) === 'ready');
      const ready = await ctl.evaluate((el) => {
        const p = getComputedStyle(el, '::before');
        return { animationName: p.animationName, opacity: p.opacity };
      });
      assert.equal(ready.animationName, 'none', 'reduced motion ready state has no animation');
      assert.equal(ready.opacity, '1', 'reduced motion ready state shows the full fill');
      await page.keyboard.up('Space');
      await waitUntil('reduced-motion hold posted', () => route.posts.length === 1);
      assert.deepEqual(route.posts, [{ tree: true }]);
      await route.release();
      assert.deepEqual(errors, [], 'no page errors in reduced motion');
    } finally {
      await ctx.close();
    }
  }

  // English copy of changed labels against the real menu selector.
  {
    const { ctx, page, errors } = await openPage(browser, { lang: 'en' });
    try {
      const s = await strings(page);
      assert.equal(s.leadStop, 'Stop this process only');
      assert.ok(s.safe.includes('Sleep'), 'English safe title');
      assert.ok(s.tree.includes('Stop tree'), 'English tree title');
      assert.equal((await stopInfo(page, 'saferow')).title, s.safe);
      assert.equal((await stopInfo(page, 'treerow')).title, s.tree);
      await openMenu(page, 'saferow');
      const stop = page.locator(menu + ' .lmenu-life .spact[data-safe="1"]');
      await stop.waitFor();
      const text = await stop.textContent();
      assert.ok(text.includes('Stop this process only'), 'English menu label');
      assert.ok(text.includes('Subagents and running tasks keep going'), 'English note clarifies single-process stop');
      assert.deepEqual(errors, [], 'no page errors in English menu');
    } finally {
      await ctx.close();
    }
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await behaviour(browser);
    console.log('rail tree-stop acceptance passed');
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
