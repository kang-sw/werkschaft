// Run by TestRailArchiveTrashBrowser against a disposable dashboard daemon.
const assert = require('node:assert/strict');
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { closeFixture, preview, capture } = require('./rail-close-browser-helpers.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base] = process.argv.slice(2);
const POP = '.rfpop:not([hidden])';
const popRow = (id) => `${POP} .rs[data-rid="${id}"]`;
const DEVENV = '#r-rail .rws[data-ws$="/devenv"]';


async function where(page, id) {
  return page.evaluate((rid) => {
    // Persistence checks explicitly demand the otherwise lazy fold sources.
    for (const group of document.querySelectorAll('#r-rail .wsbody, #r-rail .rwt')) {
      window.WsRail.foldSource(group, 'arch');
      window.WsRail.foldSource(group, 'del');
    }
    const r = document.querySelector('#r-rail .rs[data-rid="' + rid + '"]');
    if (!r) return '';
    const fold = r.closest('.rended');
    return fold ? fold.getAttribute('data-k') : 'live';
  }, id);
}

async function popIds(page) {
  return page.evaluate(() =>
    [...document.querySelectorAll('.rfpop:not([hidden]) .rflist .rs')]
      .filter((r) => !r.hidden)
      .map((r) => r.getAttribute('data-rid'))
  );
}

async function openFold(page, k) {
  const btn = page.locator(`${DEVENV} .rfh[data-k="${k}"]`);
  if ((await btn.getAttribute('aria-expanded')) !== 'true') {
    await btn.click();
  }
  await page.locator(`${POP} .rftab[data-k="${k}"][aria-selected="true"]`).waitFor();
}

async function resolvedTokenColor(page, token) {
  return page.evaluate((tok) => {
    const probe = document.createElement('span');
    probe.style.color = `var(${tok})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const ctx = await browser.newContext({
      viewport: { width: 1680, height: 900 },
      colorScheme: 'dark',
      locale: 'en-US',
    });
    await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
    const page = await ctx.newPage();
    applyDefaultTimeouts(page);
    const plans = {
      archptr: {
        target: { id: 'archptr', label: 'Arch Pointer', state: 'archived' },
        affected: [
          { id: 'deep', label: 'Nested worker', state: 'permission' },
          { id: 'worker', label: 'Attached worker', state: 'idle' },
        ],
        excluded: [{ id: 'ended', label: 'Previous worker', state: 'closed' }],
      },
      archkbd: { target: { id: 'archkbd', label: 'Arch Keyboard', state: 'archived' } },
      archfail: {
        target: { id: 'archfail', label: 'Arch Fail', state: 'archived' },
        affected: [
          { id: 'done', label: 'Finished worker', state: 'idle' },
          { id: 'blocked', label: 'Blocked worker', state: 'running' },
        ],
        outcome: { closed: ['done'], failed: ['blocked'], unattempted: ['archfail'] },
      },
    };
    const calls = await closeFixture(page, plans, true);
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.goto(base + '/s/livesess');
    await page.locator('#r-rail .rs[data-rid="livesess"]').waitFor();
    assert.equal(
      await page.evaluate(() => document.documentElement.hasAttribute('data-sysopen')),
      true,
      'local fixture page sets data-sysopen'
    );

    await openFold(page, 'arch');
    assert.deepEqual(
      (await popIds(page)).sort(),
      ['archfail', 'archkbd', 'archptr'],
      'archive tab lists all three archived rows'
    );

    // 1. Hover reveals red danger .d-rarchive-trash inline in .dracts alongside .drcopy & .drarch.unarch.
    const ptrRow = page.locator(popRow('archptr'));
    const ptrTrash = ptrRow.locator('.dracts .d-rarchive-trash');
    await page.mouse.move(5, 5);
    assert.equal(await ptrRow.locator('.d-rhover').isVisible(), false, '.d-rhover hidden at rest');

    await ptrRow.hover();
    await ptrRow.locator('.d-rhover').waitFor();
    const failColor = await resolvedTokenColor(page, '--wb-fail');
    const rowInspect = await ptrRow.evaluate((el) => {
      const hover = el.querySelector('.d-rhover');
      const acts = el.querySelector('.dracts');
      const copy = acts.querySelector('.drcopy');
      const unarch = acts.querySelector('.drarch.unarch');
      const trash = acts.querySelector('.d-rarchive-trash');
      const ren = acts.querySelector('.drren');
      const stop = acts.querySelector('.drstop');
      const rect = (n) => (n ? n.getBoundingClientRect().toJSON() : null);
      return {
        hoverDisplay: getComputedStyle(hover).display,
        actsDisplay: getComputedStyle(acts).display,
        hasRen: !!ren,
        hasStop: !!stop,
        copyBox: rect(copy),
        unarchBox: rect(unarch),
        trashBox: rect(trash),
        trashColor: getComputedStyle(trash).color,
        trashMode: trash.getAttribute('data-hold-mode'),
        trashHoldBtn: trash.classList.contains('d-hold-btn'),
      };
    });
    assert.ok(
      rowInspect.hoverDisplay === 'flex' || rowInspect.hoverDisplay === 'inline-flex',
      '.d-rhover revealed on row hover: ' + rowInspect.hoverDisplay
    );
    assert.ok(
      rowInspect.actsDisplay === 'flex' || rowInspect.actsDisplay === 'inline-flex',
      '.dracts displayed inline: ' + rowInspect.actsDisplay
    );
    assert.equal(rowInspect.hasRen, false, 'popup archived row omits .drren');
    assert.equal(rowInspect.hasStop, false, 'archived row omits .drstop');
    assert.ok(rowInspect.copyBox.width > 0 && rowInspect.unarchBox.width > 0 && rowInspect.trashBox.width > 0);
    assert.ok(rowInspect.copyBox.right <= rowInspect.unarchBox.left + 1, '.drcopy precedes .drarch.unarch without overlap');
    assert.ok(rowInspect.unarchBox.right <= rowInspect.trashBox.left + 1, '.drarch.unarch precedes .d-rarchive-trash without overlap');
    assert.ok(Math.abs(rowInspect.unarchBox.top - rowInspect.trashBox.top) <= 2, 'actions align on one row');
    assert.equal(rowInspect.trashColor, failColor, '.d-rarchive-trash uses red danger token (--wb-fail)');
    assert.equal(rowInspect.trashMode, null);
    assert.equal(rowInspect.trashHoldBtn, false);
    assert.match(await ptrTrash.getAttribute('aria-label'), /Close permanently.*Arch Pointer/);

    // A live layout change replaces the popup copies while the modal is open.
    await ptrTrash.click();
    const dialog = await preview(page, plans.archptr);
    await capture(page, 'archived-trash');
    const opener = await ptrTrash.elementHandle();
    assert.equal(await page.evaluate(async () => (await fetch('/rail/layout', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ op: 'star', rid: 'livesess' }),
    })).status), 200);
    await page.waitForFunction(el => !el.isConnected, opener);
    await preview(page, plans.archptr);
    await page.keyboard.press('Escape');
    await dialog.waitFor({ state: 'detached' });
    await page.locator(popRow('archptr') + ' .d-rarchive-trash:focus').waitFor();
    assert.deepEqual(calls, ['archptr/close-preview']);
    assert.equal(await where(page, 'archptr'), 'arch');

    await ptrTrash.click();
    await preview(page, plans.archptr);
    await dialog.locator('.danger').click();
    await page.locator('#wstoasts .wstoast', { hasText: /Completed permanent close.*Arch Pointer/ }).waitFor();
    // Normal SSE rail refresh updates counts, removes row from Archive popup, and moves row into Deleted.
    await waitUntil('archptr moved Archive -> Deleted via normal rail refresh', async () =>
      (await where(page, 'archptr')) === 'del' &&
      !(await popIds(page)).includes('archptr')
    );
    assert.equal(await page.locator(`${DEVENV} .rfh[data-k="arch"]`).getAttribute('data-count'), '2', 'arch count decremented');
    assert.equal(await page.locator(`${DEVENV} .rfh[data-k="del"]`).getAttribute('data-count'), '1', 'del count incremented');

    await page.locator(`${POP} .rftab[data-k="del"]`).click();
    await page.locator(`${POP} .rftab[data-k="del"][aria-selected="true"]`).waitFor();
    assert.ok((await popIds(page)).includes('archptr'), 'Deleted tab lists archptr after rail refresh');
    assert.equal(await page.locator(`${popRow('archptr')}.ended`).count(), 1, 'archptr has .ended class in Deleted');
    assert.equal(await page.locator(`${popRow('archptr')} .d-rarchive-trash`).count(), 0, 'Deleted row has no archive trash button');

    // Tab reveals actions. Space previews, Cancel returns focus, Enter previews again.
    await page.locator(`${POP} .rftab[data-k="arch"]`).click();
    await page.locator(`${POP} .rftab[data-k="arch"][aria-selected="true"]`).waitFor();
    await page.mouse.move(5, 5); // clear hover so keyboard focus is exercised cleanly

    const kbdRow = page.locator(popRow('archkbd'));
    const kbdTrash = kbdRow.locator('.dracts .d-rarchive-trash');
    await page.locator(POP + ' .rfq').focus();
    for (let i = 0; i < 30; i++) {
      await page.keyboard.press('Tab');
      if (await kbdRow.locator('.rl').evaluate(e => e === document.activeElement)) break;
    }
    assert.equal(await kbdRow.locator('.rl').evaluate(e => e.matches(':focus-visible')), true, 'Tab gives row keyboard-visible focus');
    for (let i = 0; i < 20; i++) {
      if (await kbdTrash.evaluate((e) => e === document.activeElement)) break;
      await page.keyboard.press('Tab');
    }
    assert.equal(
      await kbdTrash.evaluate((e) => e === document.activeElement),
      true,
      'Tab reaches .d-rarchive-trash inside archived popup row'
    );
    assert.equal(await kbdRow.locator('.d-rhover').isVisible(), true, 'keyboard focus reveals .d-rhover');

    await page.keyboard.press('Space');
    await preview(page, plans.archkbd);
    await dialog.locator('.pbtn:not(.danger)').click();
    await dialog.waitFor({ state: 'detached' });
    assert.ok(await kbdTrash.evaluate(el => el === document.activeElement));
    assert.deepEqual(calls.filter(c => c.startsWith('archkbd/')), ['archkbd/close-preview']);
    await page.keyboard.press('Enter');
    await preview(page, plans.archkbd);
    await dialog.locator('.danger').press('Enter');
    await page.locator('#wstoasts .wstoast', { hasText: /Completed permanent close.*Arch Keyboard/ }).waitFor();
    await waitUntil('archkbd moved Archive -> Deleted via normal rail refresh', async () =>
      (await where(page, 'archkbd')) === 'del' &&
      !(await popIds(page)).includes('archkbd')
    );
    assert.equal(await page.locator(`${DEVENV} .rfh[data-k="arch"]`).getAttribute('data-count'), '1');
    assert.equal(await page.locator(`${DEVENV} .rfh[data-k="del"]`).getAttribute('data-count'), '2');

    // The real 500 carries no failed ID. Only the outcome identifies the failed worker.
    const failRow = page.locator(popRow('archfail'));
    await failRow.hover();
    await failRow.locator('.d-rarchive-trash').click();
    await preview(page, plans.archfail);
    const failed = page.waitForResponse('**/agents/archfail/close');
    await dialog.locator('.danger').click();
    assert.equal((await failed).status(), 500);
    await dialog.locator('[data-group="failed"]').waitFor();
    assert.match(await dialog.innerText(), /close refused by fixture/);
    assert.equal(await dialog.locator('.danger').count(), 0);
    for (const [group, ids] of Object.entries(plans.archfail.outcome)) {
      const items = dialog.locator('[data-group="' + group + '"] li');
      assert.deepEqual(await items.evaluateAll(rows => rows.map(row => row.dataset.rid)), ids);
    }
    await dialog.locator('.pbtn').click();
    await dialog.waitFor({ state: 'detached' });
    await failRow.locator('.d-rarchive-trash:enabled:not([aria-disabled])').waitFor({ state: 'attached' });
    assert.equal(await where(page, 'archfail'), 'arch');
    assert.deepEqual(calls.filter(c => !c.endsWith('-preview')), [
      'archptr/close', 'archptr/close-outcome', 'archkbd/close', 'archkbd/close-outcome',
      'archfail/close', 'archfail/close-outcome',
    ]);

    // 7. Persistence across page reload.
    await page.reload();
    await page.locator('#r-rail .rs[data-rid="livesess"]').waitFor();
    assert.equal(await where(page, 'archptr'), 'del');
    assert.equal(await where(page, 'archkbd'), 'del');
    assert.equal(await where(page, 'archfail'), 'arch');

    assert.deepEqual(errors, [], 'zero uncaught page errors');
    console.log('rail archive trash browser acceptance passed');
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
