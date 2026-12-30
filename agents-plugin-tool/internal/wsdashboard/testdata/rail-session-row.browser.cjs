// TestRailSessionRowBrowser: real served UI against a disposable daemon.
// Only session creation is a canned agent-host boundary; no harness starts.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);
const row = id => `#r-rail .rs[data-rid="${id}"]`;
const menu = '.rpop.rmenu:not([hidden])';

async function until(fn, message) {
  for (let i = 0; i < 150; i++) {
    if (await fn()) return;
    await new Promise(r => setTimeout(r, 50));
  }
  assert.fail(message);
}
async function showRail(page) {
  await page.locator(row('plainrow')).waitFor({ state: 'attached' });
  if (!await page.locator(row('plainrow')).isVisible()) await page.locator('#railbtn').click();
  try { await page.locator(row('plainrow')).waitFor({ timeout: 5000 }); }
  catch (e) {
    await shot(page, 'failure-rail');
    console.error('RAIL STATE:', await page.evaluate(() => ({ root: document.documentElement.outerHTML.slice(0, 800), rail: document.querySelector('#rail').getBoundingClientRect().toJSON() })));
    throw e;
  }
}
async function shot(page, name) {
  if (!shots) return;
  // Keep the rename focused, but clear incidental hover cards and the
  // deliberately triggered failure toast before capturing owner evidence.
  const { width, height } = page.viewportSize();
  await page.mouse.move(width - 5, height - 5);
  await page.waitForFunction(() => !document.querySelector('.rpop.shp:not([hidden]), .wstoast'));
  await page.screenshot({ path: path.join(shots, name + '.png'), scale: 'css' });
}
async function openMenu(page, id, keyboard = false) {
  if (keyboard) {
    await page.locator(row(id) + ' .rl').focus();
    await page.keyboard.press('Shift+F10');
  } else await page.locator(row(id) + ' .rid').click({ button: 'right' });
  await page.locator(menu).waitFor();
}
async function checkStaleSafeStop(page, control, expectedPosts) {
  const posts = [];
  const routeName = '**/agents/plainrow/stop';
  await page.route(routeName, route => {
    const body = route.request().postDataJSON();
    posts.push(body);
    return posts.length === 1
      ? route.fulfill({ status: 409, body: 'session no longer safe to stop' })
      : route.fulfill({ status: 200, json: Object.assign({ id: 'plainrow', can_control: true, process: false }, body.tree ? { tree_stopped: true } : {}) });
  });
  await control.and(page.locator('[data-safe="1"]')).waitFor();
  await control.click();
  await until(() => posts.length > 0, 'safe Stop sent');
  assert.deepEqual(posts[0], expectedPosts[0], 'single-click Stop requests its admission body');
  await control.and(page.locator('[data-safe="0"]')).waitFor();
  await control.focus();
  await page.keyboard.press('Space');
  assert.equal(posts.length, 1, 'single press after refusal sends nothing');
  await page.keyboard.down('Space');
  await control.and(page.locator('[data-hold-state="ready"]')).waitFor();
  await page.keyboard.up('Space');
  await until(() => posts.length > 1, 'confirmed Stop sent');
  assert.deepEqual(posts, expectedPosts, 'only a completed hold can stop the now-busy session');
  await page.unroute(routeName);
}
async function promote(page, id, keyboard = false) {
  await openMenu(page, id, keyboard);
  const item = page.locator(menu).getByRole('menuitem', { name: '분대장으로 올리기', exact: true });
  await item.waitFor();
  if (keyboard) {
    // Navigate menu items with ArrowDown until the promote item has focus.
    for (let i = 0; i < 8; i++) {
      if (await item.evaluate(e => e === document.activeElement)) break;
      await page.keyboard.press('ArrowDown');
    }
    assert.equal(await item.evaluate(e => e === document.activeElement), true, 'keyboard reaches promote item');
    await page.keyboard.press('Enter');
  } else await item.click();
  await page.locator(menu).waitFor({ state: 'hidden' });
}
async function order(page) {
  return page.locator(row('plainrow')).evaluate(e => [...e.parentNode.children].filter(e => e.classList.contains('rs') && !e.classList.contains('ended')).map(e => e.dataset.rid));
}
async function create(page, label = '') {
  await showRail(page);
  await page.locator('#r-rail .rnew').first().click();
  if (label) await page.locator('.rpop:not([hidden]) .ns-label-in').fill(label);
  const response = page.waitForResponse(r => r.url().endsWith('/agents/leads') && r.request().method() === 'POST');
  await page.locator('.rpop:not([hidden]) .go').click();
  const r = await response;
  assert.equal(r.status(), 201);
  const { id } = await r.json();
  await page.waitForURL(base + '/s/' + id);
  return id;
}
async function settleNoAutoRename(page, id) {
  await page.waitForFunction(
    rid => document.documentElement.getAttribute('data-rid') === rid && !!document.querySelector('#r-head .sname'),
    id
  );
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  assert.equal(await page.locator('#r-rail .drinp, #r-head .sinp').count(), 0, 'new session does not enter rename mode');
  assert.equal(await page.evaluate(() => sessionStorage.getItem('ws.dashboard.renameNew')), null, 'no creation rename intent stored');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    if (shots) fs.mkdirSync(shots, { recursive: true });
    const errors = [];
    for (const theme of ['light', 'dark']) {
      const ctx = await browser.newContext({ viewport: { width: 1680, height: 900 }, locale: 'ko-KR', colorScheme: theme, reducedMotion: 'reduce' });
      await ctx.addCookies([
        { name: 'ws_dashboard_lang', value: 'ko', url: base },
        { name: 'ws_dashboard_theme', value: theme, url: base },
      ]);
      const page = await ctx.newPage();
      page.on('pageerror', e => { errors.push(theme + ': ' + e.message); console.error('PAGE ERROR:', e.message); });
      await page.goto(base + '/s/plainrow');
      await showRail(page);
      if (theme === 'light') {
        const stop = page.locator(row('plainrow') + ' .drstop');
        await page.locator(row('plainrow') + ' .rid').hover();
        await checkStaleSafeStop(page, stop, [{ safe_only: true, tree: true }, { tree: true }]);
      }
      if (theme === 'dark') {
        await page.route('**/agents/plainrow', route => route.fulfill({
          status: 200, json: { id: 'plainrow', can_control: true, process: true, safe_stop: true }
        }));
        await openMenu(page, 'plainrow');
        await checkStaleSafeStop(page, page.locator(menu + ' .lmenu-life .spact[data-safe]'), [{ safe_only: true }, {}]);
        await page.unroute('**/agents/plainrow');
      }
      assert.equal(await page.locator('#r-rail button.star, #r-rail .hstar, #r-rail [data-star]').count(), 0, 'no inline favorite button, star badge, or data-star');
      assert.equal(await page.locator('#r-rail .drinp, #r-head .sinp').count(), 0, 'opening an existing session does not rename');
      // Initial Squad Leader is the first active top-level eligible row (plainrow).
      assert.equal(await page.locator('#r-rail .sqb').count(), 0, 'obsolete .sqb removed');
      assert.equal(await page.locator('#r-rail .sq-ov').count(), 1, 'single authoritative Squad Leader overlay');
      const plainBadge = page.locator(row('plainrow') + ' .hiw > .sq-ov');
      await plainBadge.waitFor();
      assert.equal(await plainBadge.getAttribute('role'), 'img', 'badge exposes img role');
      assert.equal(await plainBadge.getAttribute('aria-label'), '분대장', 'badge aria-label in Korean');
      assert.ok((await plainBadge.getAttribute('title') || '').length > 0, 'badge carries explanatory tooltip');
      assert.equal(await plainBadge.locator('button').count(), 0, 'badge is display-only');
      assert.equal(await plainBadge.locator('svg path.glyph').count(), 1, 'badge uses 5-point star SVG');
      // Current Squad Leader omits the promotion item and shows leader overlay + pill in menu header; no retired .rmstar item exists.
      await openMenu(page, 'plainrow');
      assert.equal(await page.locator(menu + ' .rmpromote').count(), 0, 'current Squad Leader omits promote item');
      assert.equal(await page.locator(menu + ' .rmstar').count(), 0, 'retired favorite menu item absent');
      assert.equal(await page.locator(menu + ' .lmenu-id-top .hiw .sq-ov').count(), 1, 'menu header syncs Squad Leader overlay');
      assert.equal((await page.locator(menu + ' .lmenu-leader-pill').textContent()).trim(), '분대장', 'menu header shows localized Squad Leader pill');
      assert.equal(await page.locator(menu + ' .lmenu-id-top [id], ' + menu + ' .lmenu-id-top .remote-dot').count(), 0, 'menu header carries no id attributes or .remote-dot');
      await page.keyboard.press('Escape');
      // Verify recursive descendant [id] and .remote-dot sanitization in cloned menu header.
      await page.locator(row('plainrow')).evaluate(rs => {
        const hiw = rs.querySelector('.hiw');
        hiw.id = 'test-hiw-id';
        rs.querySelector('.hb').id = 'test-hb-id';
        rs.querySelector('.sq-ov').id = 'test-sq-id';
        const dot = document.createElement('span');
        dot.className = 'remote-dot';
        dot.id = 'test-dot-id';
        hiw.appendChild(dot);
      });
      await openMenu(page, 'plainrow');
      assert.equal(await page.locator(menu + ' .lmenu-id-top [id]').count(), 0, 'cloned menu header strips root and all descendant [id] attributes');
      assert.equal(await page.locator(menu + ' .lmenu-id-top .remote-dot').count(), 0, 'cloned menu header strips .remote-dot');
      assert.equal(await page.locator(menu + ' .lmenu-id-top .hiw .sq-ov').count(), 1, 'sanitized menu header retains .sq-ov');
      await page.keyboard.press('Escape');
      await page.locator(row('plainrow')).evaluate(rs => {
        rs.querySelector('.hiw').removeAttribute('id');
        rs.querySelector('.hb').removeAttribute('id');
        rs.querySelector('.sq-ov').removeAttribute('id');
        const dot = rs.querySelector('#test-dot-id');
        if (dot) dot.remove();
      });
      // Promote eligible non-leader (agentsrow) via row menu: posts existing move op before slot 0.
      await openMenu(page, 'agentsrow');
      assert.equal(await page.locator(menu + ' .lmenu-id-top .hiw .sq-ov').count(), 0, 'non-leader menu header omits overlay');
      assert.equal(await page.locator(menu + ' .lmenu-leader-pill').count(), 0, 'non-leader menu header omits leader pill');
      await page.keyboard.press('Escape');
      const promoReqs = [];
      const trackLayout = req => {
        if (req.url().endsWith('/rail/layout') && req.method() === 'POST') promoReqs.push(req.postDataJSON());
      };
      page.on('request', trackLayout);
      await promote(page, 'agentsrow');
      await until(async () => (await order(page))[0] === 'agentsrow', 'promoted row moves to slot 0');
      const agentsBadge = page.locator(row('agentsrow') + ' .hiw > .sq-ov');
      await agentsBadge.waitFor();
      assert.equal(await page.locator(row('plainrow') + ' .sq-ov').count(), 0, 'former leader loses Squad Leader overlay');
      assert.deepEqual(promoReqs.at(-1), { op: 'move', rid: 'agentsrow', before: 'plainrow' }, 'promotion posts move before first live top-level row');
      page.off('request', trackLayout);
      const gap = id => page.locator(row(id)).evaluate(e => e.querySelector('.rid').getBoundingClientRect().left - e.querySelector('.hb').getBoundingClientRect().right);
      assert.equal(await gap('plainrow'), 5, 'no-count gap equals mockup 5px');
      assert.equal(await gap('kidrow'), 5, 'child no-count gap equals mockup 5px');
      // C1: .sbn sits inside .rl directly after .rid (even on the Squad Leader); .rid gap stays 5px.
      assert.equal(await gap('agentsrow'), 5, 'C1 subagent badge keeps 5px gap');
      assert.equal(await gap('dotrow'), 5, 'C1 subagent badge keeps 5px gap on two-digit count');
      assert.equal(await page.locator(row('agentsrow') + ' .rl > .rid + .sbn').getAttribute('data-digits'), '1');
      assert.equal(await page.locator(row('dotrow') + ' .rl > .rid + .sbn').getAttribute('data-digits'), '2');
      assert.equal(await page.locator(row('agentsrow') + ' .sbn .d-sbn-sub').textContent(), '×3');
      assert.equal(await page.locator(row('dotrow') + ' .sbn .d-sbn-sub').textContent(), '×12');
      assert.equal(await page.locator(row('agentsrow') + ' .sbn use').getAttribute('href'), '#i-robot');
      assert.equal(await page.locator(row('dotrow') + ' .sbn use').getAttribute('href'), '#i-robot');
      await openMenu(page, 'agentsrow');
      assert.equal(await page.locator(menu + ' .rmpromote').count(), 0, 'newly promoted Squad Leader omits promote item');
      await page.keyboard.press('Escape');
      // A page refresh keeps the promoted Squad Leader and never starts rename.
      await page.reload();
      await showRail(page);
      await agentsBadge.waitFor();
      assert.equal(await page.locator('.drinp, #r-head .sinp').count(), 0);
      // Narrow docked rail widths: Squad Leader badge stays visible and unclipped in both light and dark themes.
      for (const railW of [200, 260]) {
        await page.evaluate(w => document.documentElement.style.setProperty('--rail-w', w + 'px'), railW);
        await page.mouse.move(1660, 895);
        const box = await page.locator(row('agentsrow')).evaluate(rs => {
          const rl = rs.querySelector('.rl').getBoundingClientRect();
          const sqov = rs.querySelector('.sq-ov').getBoundingClientRect();
          return { rl: { left: rl.left, right: rl.right, top: rl.top, bottom: rl.bottom }, sqov: { w: sqov.width, h: sqov.height, left: sqov.left, right: sqov.right, top: sqov.top, bottom: sqov.bottom } };
        });
        assert.ok(box.sqov.w >= 10 && box.sqov.h >= 10 && box.sqov.left >= box.rl.left - 0.5 && box.sqov.top >= box.rl.top - 0.5 && box.sqov.right <= box.rl.right + 0.5 && box.sqov.bottom <= box.rl.bottom + 0.5, `${theme}@${railW}px: .sq-ov visible and unclipped`);
        await shot(page, `narrow-${theme}-${railW}`);
      }
      await page.evaluate(() => document.documentElement.style.removeProperty('--rail-w'));
      // Overlay widths: leader badge + subagent counts, and open promotion menu on eligible non-leader.
      for (const width of [1280, 760]) {
        await page.setViewportSize({ width, height: 900 });
        await showRail(page);
        await page.mouse.move(width - 5, 895);
        await shot(page, `rows-${theme}-${width}`);
        await openMenu(page, 'plainrow');
        await shot(page, `menu-${theme}-${width}`);
        await page.keyboard.press('Escape');
      }
      // Child and archived rows are ineligible for promotion (rail-sources.js holds archived rows cold until the fold popup opens).
      await openMenu(page, 'kidrow');
      assert.equal(await page.locator(menu + ' .rmpromote, ' + menu + ' .rmstar').count(), 0, 'no child promote or favorite item');
      await page.keyboard.press('Escape');
      await page.locator('#r-rail .rfh[data-k="arch"]').first().click();
      const archivedInPop = page.locator('.rfpop:not([hidden]) .rs[data-rid="archivedrow"]');
      await archivedInPop.waitFor();
      assert.equal(await archivedInPop.getAttribute('data-squad-eligible'), null, 'archived rows are not squad-eligible');
      assert.equal(await archivedInPop.getAttribute('data-squad-leader'), null, 'archived rows cannot lead');
      assert.equal(await archivedInPop.getAttribute('data-star'), null, 'archived rows carry no retired data-star');
      assert.equal(await archivedInPop.locator('.sq-ov, .sqb, .hstar').count(), 0, 'archived rows carry no leader or star badge');
      await page.keyboard.press('Escape');
      await page.locator('.rfpop').waitFor({ state: 'hidden' });
      // Keyboard promotion transfers leadership back to plainrow.
      await promote(page, 'plainrow', true);
      await until(async () => (await order(page))[0] === 'plainrow', 'keyboard promotion moves plainrow to slot 0');
      await plainBadge.waitFor();
      assert.equal(await page.locator(row('agentsrow') + ' .sq-ov').count(), 0, 'keyboard promotion moves badge off agentsrow');
      // Refusal including old daemon layoutStars: optimistic move rolls back and surfaces toast.
      let release, refusalBody;
      await page.route('**/rail/layout', route => new Promise(resolve => {
        refusalBody = route.request().postDataJSON();
        release = async () => { await route.fulfill({ status: 409, contentType: 'application/json', body: '{"applied":false,"reason":"stars"}' }); resolve(); };
      }));
      await promote(page, 'agentsrow');
      await until(async () => typeof release === 'function', 'promotion POST in flight');
      assert.deepEqual(refusalBody, { op: 'move', rid: 'agentsrow', before: 'plainrow' }, 'refused promotion sent exact move op');
      assert.equal((await order(page))[0], 'agentsrow', 'optimistic move places agentsrow first before refusal');
      await release();
      await until(async () => (await order(page))[0] === 'plainrow', 'layoutStars refusal rolls back DOM order');
      await page.locator('#wstoasts .wstoast').first().waitFor();
      assert.equal(await page.locator(row('plainrow') + ' .sq-ov').count(), 1, 'plainrow remains Squad Leader after refusal');
      await page.unroute('**/rail/layout');
      // Wide rail: new row at the end, no auto-rename for blank or labeled
      // creation, and manual rename (.drren) remains intact.
      await page.setViewportSize({ width: 1680, height: 900 });
      let id = await create(page);
      await settleNoAutoRename(page, id);
      await page.locator(row(id)).waitFor();
      assert.equal((await order(page)).at(-1), id, 'new row appended at group end');
      assert.equal(await page.locator(row(id) + ' .rid').textContent(), id, 'blank label keeps reply-id');
      assert.equal(await page.locator(row(id) + ' .drren').getAttribute('data-label'), '', 'blank creation stores no label');
      // Another tab sees the session and also does not enter rename mode.
      const peer = await ctx.newPage();
      await peer.goto(base + '/s/' + id);
      await peer.locator('#r-head .sname').waitFor();
      assert.equal(await peer.locator('.drinp, #r-head .sinp').count(), 0, 'sessions created elsewhere do not rename');
      await peer.close();
      // Creating with a provided label also skips auto-rename and renders the label.
      id = await create(page, '모달 라벨');
      await settleNoAutoRename(page, id);
      // The streamed rail can paint the reply-id before the label, independently of the header.
      await page.locator(row(id) + ' .rid.lbl').waitFor();
      await page.locator('#r-head .snm.lbl').waitFor();
      assert.equal(await page.locator(row(id) + ' .rid').textContent(), '모달 라벨', 'provided label renders in rail');
      assert.equal(await page.locator('#r-head .snm').textContent(), '모달 라벨', 'provided label renders in header');
      // Manual rail rename (.drren) still opens, focuses, saves, and selects full existing label.
      await page.locator(row(id) + ' .rid').hover();
      await page.locator(row(id) + ' .drren').click();
      let input = page.locator(row(id) + ' .drinp');
      await input.waitFor();
      await until(() => input.evaluate(e => e === document.activeElement), 'manual rail rename focuses input');
      await input.fill('selected name');
      await input.press('Enter');
      await until(async () => await page.locator(row(id) + ' .rid').textContent() === 'selected name', 'rename saved');
      await page.locator(row(id) + ' .rid').hover();
      await page.locator(row(id) + ' .drren').click();
      input = page.locator(row(id) + ' .drinp');
      await input.waitFor();
      assert.deepEqual(await input.evaluate(e => [e.selectionStart, e.selectionEnd]), [0, 'selected name'.length], 'existing label fully selected');
      await input.press('Escape');
      await until(async () => await page.locator(row(id) + ' .drinp').count() === 0, 'Escape closes manual rail rename');
      // Collapsed rail: blank or labeled creation keeps rail closed and does not
      // enter header rename; manual header rename (.sren) still works.
      for (const width of [1280, 760]) {
        await page.setViewportSize({ width, height: 900 });
        id = await create(page);
        await settleNoAutoRename(page, id);
        assert.equal(await page.locator(row(id)).isVisible(), false, 'collapsed rail stays closed');
        assert.equal(await page.locator('#r-head .snm').textContent(), id, 'blank label keeps reply-id in header');
        id = await create(page, '접힌 라벨');
        await settleNoAutoRename(page, id);
        assert.equal(await page.locator(row(id)).isVisible(), false, 'collapsed rail stays closed');
        await page.locator('#r-head .snm.lbl').waitFor();
        assert.equal(await page.locator('#r-head .snm').textContent(), '접힌 라벨', 'provided label shows in header');
        await page.locator('#r-head .sren').click();
        input = page.locator('#r-head .sinp');
        await input.waitFor();
        await until(() => input.evaluate(e => e === document.activeElement), 'manual header rename focuses input');
        if (width === 1280) {
          await input.fill('저장한 세션');
          const saved = page.waitForResponse(r => r.url().endsWith('/s/' + id + '/label') && r.request().method() === 'POST');
          await input.press('Enter');
          assert.equal((await saved).status(), 200);
          await until(async () => await page.locator('#r-head .snm').textContent() === '저장한 세션', 'header rename saved');
        } else {
          await input.fill('discard on escape');
          await input.press('Escape');
          assert.equal(await page.locator('#r-head .snm').textContent(), '접힌 라벨', 'Escape keeps prior label');
        }
        await page.reload();
        await page.locator('#r-head .sname').waitFor();
        assert.equal(await page.locator('.drinp, #r-head .sinp').count(), 0, 'reload stays out of rename mode');
      }
      await ctx.close();
    }
    assert.deepEqual(errors, [], 'no browser page errors');
    console.log('PASS: squad leader badge/promotion/persistence/layoutStars rollback, 5px spacing, no auto-rename after create (blank/labeled, wide/header), manual rename intact');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
