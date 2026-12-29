// Run by TestRailLifecycleDragBrowser against disposable fixture sessions.
// argv: base URL of the disposable dashboard daemon.
const assert = require('node:assert/strict');
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { closeFixture, preview, capture } = require('./rail-close-browser-helpers.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base] = process.argv.slice(2);
const row = (id) => `#r-rail .rs[data-rid="${id}"]`;
const DEVENV_MAIN = '#r-rail .rwt[data-g$="/devenv"]';
const DEVENV_SOLO = '#r-rail .rwt[data-g$="/devenv-solo"]';
const GAME = '#r-rail .rws[data-ws$="/game"]';

async function apiPost(page, url, body) {
  return page.evaluate(async ({ url, body }) => {
    const r = await fetch(url, {
      method: 'POST',
      headers: body !== undefined ? { 'Content-Type': 'application/json' } : {},
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    let data = null;
    try { data = await r.json(); } catch {}
    return { status: r.status, data };
  }, { url, body });
}

async function where(page, id) {
  return page.evaluate((id) => {
    for (const group of document.querySelectorAll('#r-rail .wsbody, #r-rail .rwt')) {
      window.WsRail.foldSource(group, 'arch');
      window.WsRail.foldSource(group, 'del');
    }
    const r = document.querySelector('#r-rail .rs[data-rid="' + id + '"]');
    if (!r) return '';
    const fold = r.closest('.rended');
    return fold ? fold.getAttribute('data-k') : 'live';
  }, id);
}


async function groupOrder(page, wtSel) {
  return page.evaluate((wtSel) => {
    const list = document.querySelector(wtSel + ' > .rsessions, ' + wtSel + ' > .wsbody > .rsessions');
    if (!list) return [];
    const out = [];
    for (const c of list.children) {
      if (c.classList.contains('rs')) out.push(c.getAttribute('data-rid'));
    }
    return out;
  }, wtSel);
}

async function box(page, sel) {
  const target = page.locator(sel).first();
  await target.waitFor();
  const b = await target.boundingBox();
  assert.ok(b, 'missing bounding box for ' + sel);
  return b;
}

async function showRail(page) {
  await page.locator(row('starlead')).waitFor({ state: 'attached' });
  await page.waitForFunction(() => !!window.WsRailClose && !!window.WsLabelFolders);
  if (!(await page.locator(row('starlead')).isVisible())) {
    await page.locator('#railbtn').click();
  }
  await page.locator(row('starlead')).waitFor();
  await page.addStyleTag({ content: '*{animation:none !important; transition:none !important}' });
}

// openFoldPopup opens the archived/deleted popup from a group's fold button
// and waits for the tab for k to be the selected one.
async function openFoldPopup(page, wtSel, k) {
  const btn = page.locator(`${wtSel} .rfh[data-k="${k}"]`);
  if ((await btn.getAttribute('aria-expanded')) !== 'true') await btn.click();
  await page.locator(`.rfpop:not([hidden]) .rftab[data-k="${k}"][aria-selected="true"]`).waitFor();
}
async function closeFoldPopup(page) {
  if (await page.locator('.rfpop:not([hidden])').count()) await page.keyboard.press('Escape');
  await page.locator('.rfpop').waitFor({ state: 'hidden' });
}
// life restores a row through the lifecycle API the popup buttons use, since
// the popup's rows are not drag sources.
async function life(page, id, act, body) {
  const r = await apiPost(page, '/agents/' + encodeURIComponent(id) + '/' + act, body || {});
  assert.ok(r.status >= 200 && r.status < 300, act + ' ' + id + ' -> ' + r.status);
}

// drag points from startSel (or row's .rid/.drgrip) past threshold so revealed
// 0/0 folds are laid out BEFORE evaluating targetFn(), then moves to targetFn().
async function drag(page, fromId, targetFn, { grip = false, inspect = null, diagonal = false } = {}) {
  const fb = await box(page, row(fromId) + (grip ? ' .drgrip' : ' .rid'));
  const sx = fb.x + fb.width / 2;
  const sy = fb.y + Math.min(fb.height / 2, 10);
  await page.mouse.move(sx, sy);
  await page.mouse.down();
  await page.mouse.move(sx + (diagonal ? 24 : 0), sy + 8, { steps: 2 });
  await page.locator('html.rdragging').waitFor({ state: 'attached' });
  const [tx, ty] = await targetFn();
  await page.mouse.move(tx, ty, { steps: 10 });
  const state = inspect ? await inspect() : null;
  await page.mouse.up();
  await page.locator('html.rdragging').waitFor({ state: 'detached' });
  return state;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, colorScheme: 'dark', locale: 'en-US' });
  await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
  const page = await ctx.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));

  try {
    await page.goto(base + '/');
    await showRail(page);

    for (const theme of ['dark', 'light']) {
      await page.evaluate((v) => document.documentElement.setAttribute('data-theme', v), theme);
      for (const group of [DEVENV_SOLO, GAME]) {
        const header = group === GAME ? ' > .wsbar' : ' > .wthd';
        const icons = page.locator(group + header + ' .rfh');
        assert.equal(await icons.count(), 2, group + ' fold controls');
        for (const icon of await icons.all()) {
          assert.equal((await icon.textContent()).trim(), '');
          assert.equal(await icon.getAttribute('data-count'), '0');
          if (group !== GAME) assert.ok(await icon.getAttribute('aria-label'));
          assert.equal(await icon.isVisible(), group !== GAME);
        }
        assert.equal(await page.locator(group + ' .rfold').count(), 0);
        if (group === GAME) {
          await page.locator(group + header).hover();
          assert.equal(await icons.first().isVisible(), false);
          await page.locator(group + ' .rmore').click();
          await page.locator('.rmi[data-k=arch][data-empty="1"]').click();
        } else await icons.first().click();
        await page.locator('.rfpop:not([hidden]) .rfnone:visible').waitFor();
        await closeFoldPopup(page);
      }
    }

    // Shell link body: horizontal-first movement must never hand off to URL drag.
    // This fixture serves the index rail; enable shell mode before scripts boot.
    await page.route(base + '/', async route => {
      const response = await route.fetch();
      await route.fulfill({ response, body: (await response.text()).replace('<html ', '<html data-shell="1" ') });
    });
    await page.reload();
    await showRail(page);
    assert.equal(await page.locator('html').getAttribute('data-shell') !== null, true);
    await page.evaluate(() => {
      document.querySelector('.rs[data-rid="solorow"]').classList.remove("stopped");
      window.__nativeCancels = 0;
      document.addEventListener('pointercancel', () => window.__nativeCancels++);
    });
    const archiveResponse = page.waitForResponse(r => r.url().endsWith('/agents/solorow/hide') && r.request().method() === 'POST');
    await drag(page, 'solorow', async () => {
      const b = await box(page, DEVENV_SOLO + ' > .wthd .rfh[data-k="arch"]');
      return [b.x + b.width / 2, b.y + b.height / 2];
    }, { diagonal: true });
    assert.equal((await archiveResponse).status(), 200);
    assert.equal(await page.evaluate(() => window.__nativeCancels), 0);
    await page.reload();
    await waitUntil('diagonal body archived', async () => (await where(page, 'solorow')) === 'arch');
    await life(page, 'solorow', 'unhide');


    await page.unroute(base + '/');
    await page.goto(base + '/');
    await showRail(page);

    await waitUntil('diagonal fixture restored', async () => (await where(page, 'solorow')) === 'live');

    // Seed parent-child, star, and game row order via /rail/layout, then reload cleanly.
    assert.equal((await apiPost(page, '/rail/layout', { op: 'star', rid: 'starlead' })).status, 200);
    assert.equal((await apiPost(page, '/rail/layout', { op: 'attach', rid: 'kidrow', parent: 'kidsrow' })).status, 200);
    assert.equal((await apiPost(page, '/rail/layout', { op: 'move', rid: 'gameone', before: 'gametwo' })).status, 200);
    await page.reload();
    await showRail(page);
    assert.equal(page.url(), base + '/');
    assert.equal((await groupOrder(page, GAME)).join(','), 'gameone,gametwo');

    const plans = {
      gametwo: { target: { id: 'gametwo', label: 'Game Two', state: 'idle' } },
      peer2: { target: { id: 'peer2', label: 'Peer Two', state: 'idle' } },
      delreopen: { target: { id: 'delreopen', label: 'Del Reopen', state: 'idle' } },
      bgrow: { target: { id: 'bgrow', label: 'BG Lead', state: 'running' } },
      kidrow: { target: { id: 'kidrow', label: 'Child Session', state: 'idle' } },
      kidsrow: {
        target: { id: 'kidsrow', label: 'Parent Lead', state: 'idle' },
        affected: [
          { id: 'nested', label: 'Nested worker', state: 'permission' },
          { id: 'kidrow', label: 'Child Session', state: 'idle' },
        ],
        excluded: [{ id: 'previous', label: 'Earlier worker', state: 'closed' }],
      },
    };
    const calls = await closeFixture(page, plans, true);
    const menu = page.locator('.rpop.rmenu:not([hidden]) .lmenu-life');
    async function menuClose(id) {
      await page.locator(row(id) + ' .rl').click({ button: 'right' });
      await menu.waitFor();
      return menu.locator('.spact.danger');
    }
    const childClose = await menuClose('kidrow');
    const childArchive = menu.locator('.spact.archive-child');
    assert.ok(await childArchive.isDisabled());
    const reason = await childArchive.locator('.gs').textContent();
    assert.match(reason, /Only hosted lead sessions.*Children stay attached/);
    assert.equal(await childArchive.getAttribute('aria-describedby'), await childArchive.locator('.gs').getAttribute('id'));
    await childArchive.locator('.gs').waitFor();
    assert.equal(await childArchive.locator('.gs').innerText(), reason);
    await capture(page, 'child-archive-reason');
    await childClose.click();
    const dialog = await preview(page, plans.kidrow);
    await dialog.locator('.pbtn:not(.danger)').click();
    await dialog.waitFor({ state: 'detached' });
    assert.deepEqual(calls, ['kidrow/close-preview']);
    assert.ok(await page.locator(row('kidrow') + ' .rl').evaluate(el => el === document.activeElement));

    const parentClose = await menuClose('kidsrow');
    assert.match(await menu.locator('.spact[data-hidden="false"] .gs').textContent(), /Parent Lead.*Children stay attached/);
    await parentClose.click();
    await preview(page, plans.kidsrow);
    await capture(page, 'parent-confirm');
    await page.keyboard.press('Escape');
    await dialog.waitFor({ state: 'detached' });
    assert.deepEqual(calls, ['kidrow/close-preview', 'kidsrow/close-preview']);

    const bar = page.locator(GAME + ' > .wsbar');
    const drops = bar.locator('.ws-drops');
    assert.equal(await page.locator(DEVENV_SOLO + ' .rficons').isVisible(), true);
    assert.equal(await drops.isVisible(), false);

    // Keep the point six pixels below the row inside this section.
    const buffer = await page.addStyleTag({ content: GAME + ' > .wsbody > .rsessions { padding-bottom: 12px }' });
    // Both write paths call fetch during drop dispatch. Observe them in the
    // page so the completed pointerup is a barrier even for a slow network.
    const writes = await page.evaluateHandle(() => {
      const fetch = window.fetch, posts = [];
      window.fetch = (url, init) => {
        if (init?.method === 'POST' && /\/(rail\/layout|label)$/.test(url)) posts.push(url);
        return fetch(url, init);
      };
      return () => { window.fetch = fetch; return posts; };
    });
    const bufDrag = await drag(page, 'gameone', async () => {
      const b = await box(page, row('gametwo'));
      return [b.x + b.width / 2, b.y + b.height + 6];
    }, {
      inspect: async () => {
        const unchanged = await page.evaluate(() => wsT('js.rail.drag.unchanged', 'Game One'));
        await page.locator('.drhint', { hasText: unchanged }).waitFor();
        return page.evaluate((g) => {
          const rs = document.querySelector(g + ' > .rsessions, ' + g + ' > .wsbody > .rsessions');
          const f = document.querySelector(g + ' .ws-drops');
          const l = document.querySelector('.rdrop');
          return {
            srcClass: rs.classList.contains('d-rlife-src'),
            foldDisplay: f ? getComputedStyle(f).display : '',
            archHighlight: !!document.querySelector(g + ' .rfh.d-rdrop-arch'),
            lineHidden: !l || l.hidden,
          };
        }, GAME);
      },
    });
    assert.deepEqual(await writes.evaluate(finish => finish()), [], 'active buffer posts no writes');
    await writes.dispose();
    await buffer.evaluate(el => el.remove());
    assert.equal(bufDrag.srcClass, true, 'source group gets d-rlife-src');
    assert.equal(await drops.isVisible(), false);
    assert.equal(bufDrag.foldDisplay, 'flex', '0/0 fold reveals for eligible hosted drag');
    assert.equal(bufDrag.archHighlight, false, '6px below last row stays in Active');
    assert.equal(bufDrag.lineHidden, true, 'active background has no insertion line');
    assert.deepEqual(await groupOrder(page, GAME), ['gameone', 'gametwo'], 'buffer preserves order');

    const layout = page.waitForResponse(r => r.url().endsWith('/rail/layout') && r.request().method() === 'POST');
    await drag(page, 'gameone', async () => {
      const b = await box(page, row('gametwo'));
      return [b.x + b.width / 2, b.y + b.height - 2];
    }, { inspect: () => page.locator('.rdrop').waitFor() });
    assert.equal((await layout).status(), 200, 'last row lower edge persists reorder');
    await waitUntil('gameone reordered after gametwo', async () => (await groupOrder(page, GAME)).join(',') === 'gametwo,gameone');

    // Both folds mark the exact target and suppress the insertion line.
    async function foldDrop(id, k, label, group = DEVENV_MAIN, shot) {
      const selector = group + (group === GAME ? ' > .wsbar' : ' > .wthd') + ' .rfh[data-k="' + k + '"]';
      await drag(page, id, async () => {
        const b = await box(page, selector);
        return [b.x + b.width / 2, b.y + b.height / 2];
      }, {
        inspect: async () => {
          await page.locator(selector + '.d-rdrop-' + k).waitFor();
          const hint = page.locator('.drhint[data-life="' + k + '"]');
          await hint.waitFor();
          const text = await hint.innerText();
          assert.ok(text.includes(label), text);
          assert.match(text, k === 'arch' ? /Archive \(hide\).*Children stay attached/ : /Close permanently.*descendants/);
          assert.equal(await page.locator('.rdrop:visible').count(), 0);
          assert.equal(await dialog.count(), 0);
          if (shot) await capture(page, shot);
        },
      });
    }
    async function closeDrop(id, shot, group = DEVENV_MAIN) {
      const { label } = plans[id].target;
      await foldDrop(id, 'del', label, group, shot);
      await preview(page, plans[id]);
      assert.equal(calls.at(-1), id + '/close-preview');
      await dialog.locator('.danger').click();
      await page.locator('#wstoasts .wstoast:first-child', { hasText: 'Completed permanent close for ' + label }).waitFor();
      assert.deepEqual(calls.slice(-2), [id + '/close', id + '/close-outcome']);
      await waitUntil(id + ' moved to Deleted', async () => (await where(page, id)) === 'del');
    }

    // Empty archive accepts a drop immediately.
    await foldDrop('solorow', 'arch', 'Solo Lead', DEVENV_SOLO, 'drag-archive');
    await page.locator('#wstoasts .wstoast', { hasText: /Archived .*Solo Lead.*Children stay attached/ }).waitFor();
    assert.equal(await dialog.count(), 0);
    await capture(page, 'archive-toast');
    await waitUntil('solorow moved to archived in solo worktree', async () => (await where(page, 'solorow')) === 'arch');

    async function assertRefused(id, targetSel, label) {
      const refused = await drag(page, id, async () => {
        if (targetSel.startsWith(GAME)) {
          assert.equal(await drops.isVisible(), true);
          assert.equal(await bar.locator('.ct').isVisible(), false);
          assert.equal(await bar.locator('.ws-tray').isVisible(), false);
        }
        const b = await box(page, targetSel);
        return [b.x + b.width / 2, b.y + b.height / 2];
      }, {
        inspect: () => page.evaluate((sel) => ({
          archDrop: !!document.querySelector(sel + '.d-rdrop-arch'),
          hintShown: (() => { const h = document.querySelector('.drhint'); return !!h && !h.hidden; })(),
        }), targetSel),
      });
      assert.equal(refused.archDrop, false, label + ' must not mark d-rdrop-arch');
      assert.equal(refused.hintShown, true, label + ' must reveal .drhint');
    }

    // Check cross-worktree refusal while DEVENV_SOLO still has solorow in arch (visible .rfold).
    await assertRefused('peer2', `${DEVENV_SOLO} > .wthd .rfh[data-k="arch"]`, 'cross-worktree');

    // 3. Restore solorow from the archived popup (its unarchive button) into
    // the 0-active-row group above .rfold.
    await openFoldPopup(page, DEVENV_SOLO, 'arch');
    await page.locator('.rfpop .rs[data-rid="solorow"]').hover();
    await page.locator('.rfpop .rs[data-rid="solorow"] .drarch.unarch').click();
    await page.locator('#wstoasts .wstoast', { hasText: /Unarchived .*Solo Lead/ }).waitFor();
    assert.equal(await dialog.count(), 0);
    await waitUntil('solorow restored to empty active list', async () => (await where(page, 'solorow')) === 'live');
    await page.locator('.rfpop:not([hidden]) .rfnone:visible').waitFor();
    await closeFoldPopup(page);
    assert.match(await page.locator(row('solorow')).getAttribute('class'), /\bstopped\b/, 'restored solorow stays asleep');
    assert.equal(page.url(), base + '/', 'restore never navigates to /s/<id>');

    // 4. Refusal hints (.drhint) and non-draggable blocked rows.
    await assertRefused('termrow', `${DEVENV_MAIN} > .wthd .rfh[data-k="arch"]`, 'non-hosted CLI row');
    await assertRefused('kidrow', `${DEVENV_MAIN} > .wthd .rfh[data-k="arch"]`, 'child row');
    await foldDrop('gameone', 'arch', 'Game One', GAME);
    await waitUntil('gameone archived', async () => (await where(page, 'gameone')) === 'arch');
    await bar.locator('.wstog').click();
    await page.mouse.move(900, 500);
    assert.equal(await bar.locator('.ct').isVisible(), true);
    await assertRefused('peer2', GAME + ' > .wsbar .rfh[data-k="arch"]', 'cross-workspace');
    assert.equal(await drops.isVisible(), false);
    assert.equal(await bar.locator('.ws-tray').isVisible(), true);
    await bar.locator('.wstog').click();
    await closeDrop('gametwo', undefined, GAME);
    await bar.hover();
    await bar.locator('.rmore').click();
    await page.locator('.rmi[data-k=del][data-count="1"]').click();
    await page.locator('.rfpop .rs[data-rid=gametwo]').waitFor();
    await page.locator('.rfpop .rftab[data-k=arch]').click();
    await page.locator('.rfpop .rs[data-rid=gameone]').waitFor();
    await life(page, 'gameone', 'unhide');
    await page.locator('.rfpop:not([hidden]) .rfnone:visible').waitFor();
    await closeFoldPopup(page);
    assert.ok(await bar.locator('.rmore').evaluate(b => b === document.activeElement));

    // A rail refresh updates the open menu without detaching keyboard focus.
    await bar.locator('.rmore').press('Enter');
    await page.locator('.ws-menu .rmi[data-k=del][data-count="1"]').waitFor();
    await life(page, 'gametwo', 'reopen', { hidden: true });
    await page.locator('.ws-menu .rmi[data-k=del][data-count="0"][data-empty="1"]').waitFor();
    await page.locator('.ws-menu .rmi[data-k=arch][data-count="1"]:focus').waitFor();
    assert.equal(await bar.getAttribute('data-menu-open'), '1');
    assert.equal(await bar.locator('.rmore').getAttribute('aria-expanded'), 'true');
    await page.keyboard.press('Escape');
    assert.ok(await bar.locator('.rmore').evaluate(b => b === document.activeElement));

    // Rows in the popup are not drag sources: no grip, and pressing and
    // dragging one never starts a lifecycle drag.
    await openFoldPopup(page, DEVENV_MAIN, 'del');
    const pr = (id) => `.rfpop .rs[data-rid="${id}"]`;
    assert.equal(await page.locator(pr('delblocked')).count(), 1, 'popup lists the deleted row');
    assert.equal(await page.locator(pr('delblocked') + ' .drgrip').count(), 0, 'popup rows carry no drag grip');
    const pb = await box(page, pr('delblocked') + ' .rid');
    await page.mouse.move(pb.x + pb.width / 2, pb.y + pb.height / 2);
    await page.mouse.down();
    await page.mouse.move(900, 500, { steps: 10 });
    const popDrag = await page.evaluate(() => document.documentElement.classList.contains('rdragging') || document.documentElement.classList.contains('rdragging-life'));
    await page.mouse.up();
    assert.equal(popDrag, false, 'dragging a popup row never starts a rail drag');
    assert.equal(await where(page, 'delblocked'), 'del', 'blocked deleted row stays in deleted fold');
    await closeFoldPopup(page);

    // 5. Bidirectional transitions & positioned restores (Active <-> Archived <-> Deleted).
    await closeDrop('peer2', 'drag-close');

    // Folded rows are not drag sources, so Archived <-> Deleted and the
    // restores run through the same lifecycle routes the drops post to.
    await life(page, 'delreopen', 'reopen', { hidden: true });
    await waitUntil('delreopen moved Deleted -> Archived (reopen {hidden: true})', async () => (await where(page, 'delreopen')) === 'arch');

    await life(page, 'delreopen', 'unhide');
    await waitUntil('delreopen restored Archived -> Active', async () => (await where(page, 'delreopen')) === 'live');

    await closeDrop('delreopen');

    await life(page, 'delreopen', 'reopen', { hidden: false });
    await waitUntil('delreopen restored Deleted -> Active', async () => (await where(page, 'delreopen')) === 'live');
    assert.match(await page.locator(row('delreopen')).getAttribute('class'), /\bstopped\b/, 'reopened delreopen stays asleep');
    assert.equal(await page.locator(row('delreopen') + ' .drgrip').getAttribute('data-proc'), null, 'reopened delreopen has no live process');
    assert.equal(page.url(), base + '/', 'Deleted -> Active restore never navigates to /s/<id>');

    // This page did not initiate the reopen through its own controls.
    // The streamed asleep row must accept both lifecycle actions again.
    await foldDrop('delreopen', 'arch', 'Del Reopen');
    await waitUntil('reopened lead accepts Archive', async () => (await where(page, 'delreopen')) === 'arch');
    await life(page, 'delreopen', 'unhide');
    await waitUntil('reopened lead restored after Archive', async () => (await where(page, 'delreopen')) === 'live');
    await closeDrop('delreopen');
    assert.deepEqual(calls.slice(-3), ['delreopen/close-preview', 'delreopen/close', 'delreopen/close-outcome']);
    await life(page, 'delreopen', 'reopen', { hidden: false });
    await waitUntil('delreopen restored after second close', async () => (await where(page, 'delreopen')) === 'live');

    // A live process still archives immediately. Background work and
    // descendants are disclosed in the same dialog as an idle leaf.
    await foldDrop('procrow', 'arch', 'Live Proc');
    await page.locator('#wstoasts .wstoast', { hasText: /Archived .*Live Proc.*Children stay attached/ }).waitFor();
    await waitUntil('procrow archived', async () => (await where(page, 'procrow')) === 'arch');

    await foldDrop('bgrow', 'del', 'BG Lead');
    await preview(page, plans.bgrow);
    await dialog.locator('.pbtn:not(.danger)').click();
    await dialog.waitFor({ state: 'detached' });
    assert.equal(await where(page, 'bgrow'), 'live');
    assert.equal(calls.at(-1), 'bgrow/close-preview');

    await closeDrop('kidsrow');
    assert.deepEqual(calls.filter(c => c.endsWith('/close')), ['gametwo/close', 'peer2/close', 'delreopen/close', 'delreopen/close', 'kidsrow/close']);

    // 7. The archived popup never shows as an inline list and the live row
    // still lands on the fold button (no inline list drop target remains);
    // then 500 error recovery and !data-can-control refusal.
    await openFoldPopup(page, DEVENV_MAIN, 'arch');
    assert.equal(await page.evaluate((m) => [...document.querySelectorAll(m + ' .rended')].every((l) => getComputedStyle(l).display === 'none'), DEVENV_MAIN), true, 'fold sources stay hidden while the popup is open');
    await closeFoldPopup(page);
    const listSnap = await drag(page, 'peer1', async () => {
      const b = await box(page, `${DEVENV_MAIN} > .wthd .rfh[data-k="arch"]`);
      return [b.x + b.width / 2, b.y + b.height / 2];
    }, {
      inspect: () => page.evaluate(() => ({
        archDrop: !!document.querySelector('.rfh.d-rdrop-arch'),
        popupOpen: !!document.querySelector('.rfpop:not([hidden])'),
        listDrop: !!document.querySelector('.d-rdrop-list'),
      })),
    });
    assert.equal(listSnap.archDrop, true, 'live row over the fold button marks d-rdrop-arch');
    assert.equal(listSnap.listDrop, false, 'no inline list drop target exists');
    assert.equal(listSnap.popupOpen, false);
    await waitUntil('peer1 moved into the archived fold', async () => (await where(page, 'peer1')) === 'arch');

    await drag(page, 'archfail', async () => {
      const b = await box(page, `${DEVENV_MAIN} > .wthd .rfh[data-k="arch"]`);
      return [b.x + b.width / 2, b.y + b.height / 2];
    });
    await page.locator('#wstoasts .wstoast', { hasText: 'Could not archive' }).waitFor();
    assert.equal(await where(page, 'archfail'), 'live', '500 failure keeps row active');

    await page.evaluate(() => document.documentElement.removeAttribute('data-can-control'));
    const noControl = await drag(page, 'archfail', async () => {
      const b = await box(page, `${DEVENV_MAIN} > .wthd .rfh[data-k="arch"]`);
      return [b.x + b.width / 2, b.y + b.height / 2];
    }, {
      inspect: () => page.evaluate(() => ({
        hintShown: (() => { const h = document.querySelector('.drhint'); return !!h && !h.hidden; })(),
        archDrop: !!document.querySelector('.rfh.d-rdrop-arch'),
      })),
    });
    assert.equal(noControl.archDrop, false, 'non-owner cannot target lifecycle drop');
    assert.equal(noControl.hintShown, true, 'non-owner receives .drhint control refusal');
    assert.equal(await where(page, 'archfail'), 'live');

    assert.equal(page.url(), base + '/', 'page stayed on / across all lifecycle drags');
    assert.deepEqual(errors, [], 'zero uncaught page errors');
    console.log('rail lifecycle drag acceptance passed');
  } finally {
    await ctx.close();
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
