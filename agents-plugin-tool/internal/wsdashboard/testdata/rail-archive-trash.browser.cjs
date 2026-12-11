// Run by TestRailArchiveTrashBrowser against a disposable dashboard daemon.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base] = process.argv.slice(2);
const POP = '.rfpop:not([hidden])';
const popRow = (id) => `${POP} .rs[data-rid="${id}"]`;
const DEVENV = '#r-rail .rws[data-ws$="/devenv"]';

async function until(page, what, fn, ms = 8000) {
  const end = Date.now() + ms;
  for (;;) {
    if (await fn()) return;
    if (Date.now() > end) throw new Error('timed out waiting for ' + what);
    await page.waitForTimeout(50);
  }
}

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
    // Count at the synchronous fetch boundary; canceled holds cannot queue a
    // close before the assertion, independently of Playwright request delivery.
    await page.addInitScript(() => {
      window.archiveTrashCloseCalls = 0;
      const fetch = window.fetch;
      window.fetch = function (url, opts) {
        if (opts?.method === 'POST' && /\/agents\/[^/]+\/close$/.test(String(url))) {
          window.archiveTrashCloseCalls++;
        }
        return fetch.apply(this, arguments);
      };
    });
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));

    const closeRequests = [];
    page.on('request', (req) => {
      if (req.method() === 'POST' && /\/agents\/[^/]+\/close$/.test(req.url())) {
        closeRequests.push(req.url());
      }
    });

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
    const cardColor = await resolvedTokenColor(page, '--wb-card');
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
    assert.equal(rowInspect.trashMode, 'radial', 'uses radial hold mode');
    assert.equal(rowInspect.trashHoldBtn, true, 'carries .d-hold-btn');

    // 2. Short click sends NO POST /agents/archptr/close.
    await ptrTrash.click();
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), 0, 'short click must not POST /close');
    assert.equal(await where(page, 'archptr'), 'arch', 'short click keeps row in arch');

    // 3. Pointer cancellations (early release, pointer leave, Escape) send NO POST /close.
    const ptrBox = await ptrTrash.boundingBox();
    assert.ok(ptrBox && ptrBox.width > 0 && ptrBox.height > 0, 'trash button has bounding box');
    const px = ptrBox.x + ptrBox.width / 2;
    const py = ptrBox.y + ptrBox.height / 2;

    // Down and up share one browser task: the real hold timer cannot fire
    // between them even when the test runner or browser is heavily loaded.
    const earlyPointer = await ptrTrash.evaluate((el) => {
      const box = el.getBoundingClientRect();
      const init = { bubbles: true, button: 0, isPrimary: true, pointerId: 1,
        clientX: box.x + box.width / 2, clientY: box.y + box.height / 2 };
      el.dispatchEvent(new PointerEvent('pointerdown', init));
      const holding = el.getAttribute('data-hold-state');
      const rowHolding = el.closest('.rs').classList.contains('d-holding');
      const ready = el.classList.contains('d-hold-ready');
      el.dispatchEvent(new PointerEvent('pointerup', init));
      el.click(); // exercise suppression of the trailing click
      return { holding, rowHolding, ready, cleared: !el.hasAttribute('data-hold-state'),
        active: el.classList.contains('d-hold-active') };
    });
    assert.deepEqual(earlyPointer,
      { holding: 'holding', rowHolding: true, ready: false, cleared: true, active: false });
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), 0,
      'early release must not reach close fetch');
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), 0, 'early release must not POST /close');
    assert.equal(await where(page, 'archptr'), 'arch');

    // 3b. Pointer leave cancels hold.
    await page.mouse.move(px, py);
    await page.mouse.down();
    await ptrRow.locator('.d-rarchive-trash[data-hold-state="holding"]').waitFor();
    await page.mouse.move(ptrBox.x - 40, py, { steps: 3 });
    await until(page, 'pointer leave cancels hold', async () =>
      (await ptrTrash.getAttribute('data-hold-state')) === null
    );
    await page.mouse.up();
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), 0, 'pointer leave cancel must not POST /close');
    assert.equal(await where(page, 'archptr'), 'arch');

    // 3c. Escape cancels hold without closing the fold popup.
    await ptrRow.hover();
    await page.mouse.move(px, py);
    await page.mouse.down();
    await ptrRow.locator('.d-rarchive-trash[data-hold-state="holding"]').waitFor();
    await page.keyboard.press('Escape');
    await until(page, 'Escape cancels hold', async () =>
      (await ptrTrash.getAttribute('data-hold-state')) === null
    );
    await page.mouse.up();
    assert.equal(await page.locator(POP).count(), 1, 'Escape during hold cancels hold only, keeps fold popup open');
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), 0, 'Escape cancel must not POST /close');

    // 4. Long hold (1500ms ready) then release POSTs /agents/archptr/close and normal SSE rail refresh moves Archive -> Deleted.
    await ptrRow.hover();
    await page.mouse.move(px, py);
    await page.mouse.down();
    await ptrRow.locator('.d-rarchive-trash[data-hold-state="holding"].d-hold-active').waitFor();
    await ptrRow.locator('.d-rarchive-trash[data-hold-state="ready"].d-hold-ready').waitFor({ timeout: 5000 });
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), 0, 'ready state waits for release before POSTing /close');
    assert.equal(
      await ptrTrash.evaluate((e) => getComputedStyle(e).color),
      cardColor,
      'ready state flips icon ink to --wb-card over --wb-fail fill'
    );

    const closePtrRespP = page.waitForResponse(
      (r) => r.url().endsWith('/agents/archptr/close') && r.request().method() === 'POST'
    );
    await page.mouse.up();
    const closePtrResp = await closePtrRespP;
    assert.equal(closePtrResp.status(), 200, 'POST /agents/archptr/close succeeded');

    // Normal SSE rail refresh updates counts, removes row from Archive popup, and moves row into Deleted.
    await until(page, 'archptr moved Archive -> Deleted via normal rail refresh', async () =>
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

    // 5. Keyboard path: Tab focus reveals .d-rhover, short Space no POST, Escape/early-keyup cancel, 1500ms ready then release moves Archive -> Deleted.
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

    // 5a. Short Space press sends no POST.
    const countBeforeKbd = closeRequests.length;
    await page.keyboard.press('Space');
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), countBeforeKbd, 'short Space press must not POST /close');

    // 5b. Keyboard Enter hold + Escape cancel.
    await page.keyboard.down('Enter');
    await kbdRow.locator('.d-rarchive-trash[data-hold-state="holding"]').waitFor();
    await page.keyboard.press('Escape');
    await until(page, 'Escape cancels keyboard hold', async () =>
      (await kbdTrash.getAttribute('data-hold-state')) === null
    );
    await page.keyboard.up('Enter');
    assert.equal(await page.locator(POP).count(), 1, 'Escape during keyboard hold keeps popup open');
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), countBeforeKbd, 'Escape cancel during Enter hold sends no POST');

    // 5c. Enter down/up share one browser task, before any timer callback.
    const earlyEnter = await kbdTrash.evaluate((el) => {
      el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      const holding = el.getAttribute('data-hold-state');
      const ready = el.classList.contains('d-hold-ready');
      el.dispatchEvent(new KeyboardEvent('keyup', { key: 'Enter', bubbles: true }));
      return { holding, ready, cleared: !el.hasAttribute('data-hold-state') };
    });
    assert.deepEqual(earlyEnter, { holding: 'holding', ready: false, cleared: true });
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), countBeforeKbd,
      'early Enter keyup must not reach close fetch');
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), countBeforeKbd, 'early Enter keyup sends no POST');
    assert.equal(await where(page, 'archkbd'), 'arch');

    // 5d. Keyboard Space hold until 1500ms ready then keyup confirms and moves Archive -> Deleted.
    await page.keyboard.down('Space');
    await kbdRow.locator('.d-rarchive-trash[data-hold-state="holding"].d-hold-active').waitFor();
    await kbdRow.locator('.d-rarchive-trash[data-hold-state="ready"].d-hold-ready').waitFor({ timeout: 5000 });
    assert.equal(await page.evaluate(() => window.archiveTrashCloseCalls), countBeforeKbd, 'keyboard ready waits for keyup before POSTing /close');

    const closeKbdRespP = page.waitForResponse(
      (r) => r.url().endsWith('/agents/archkbd/close') && r.request().method() === 'POST'
    );
    await page.keyboard.up('Space');
    const closeKbdResp = await closeKbdRespP;
    assert.equal(closeKbdResp.status(), 200, 'POST /agents/archkbd/close succeeded');

    await until(page, 'archkbd moved Archive -> Deleted via normal rail refresh', async () =>
      (await where(page, 'archkbd')) === 'del' &&
      !(await popIds(page)).includes('archkbd')
    );
    assert.equal(await page.locator(`${DEVENV} .rfh[data-k="arch"]`).getAttribute('data-count'), '1');
    assert.equal(await page.locator(`${DEVENV} .rfh[data-k="del"]`).getAttribute('data-count'), '2');

    // 6. 500 error recovery: toast is shown, button re-enables, row remains in Archive.
    const failRow = page.locator(popRow('archfail'));
    const failTrash = failRow.locator('.dracts .d-rarchive-trash');
    await failRow.hover();
    const failBox = await failTrash.boundingBox();
    await page.mouse.move(failBox.x + failBox.width / 2, failBox.y + failBox.height / 2);
    await page.mouse.down();
    await failRow.locator('.d-rarchive-trash[data-hold-state="ready"].d-hold-ready').waitFor({ timeout: 5000 });
    const closeFailRespP = page.waitForResponse(
      (r) => r.url().endsWith('/agents/archfail/close') && r.request().method() === 'POST'
    );
    await page.mouse.up();
    assert.equal((await closeFailRespP).status(), 500);
    await page.locator('#wstoasts .wstoast').first().waitFor();
    await until(page, 'archfail trash button re-enabled after 500', async () =>
      !(await failTrash.isDisabled())
    );
    assert.equal(await where(page, 'archfail'), 'arch', '500 failure keeps archfail in Archive');

    // 7. Persistence across page reload.
    await page.reload();
    await page.locator('#r-rail .rs[data-rid="livesess"]').waitFor();
    assert.equal(await where(page, 'archptr'), 'del');
    assert.equal(await where(page, 'archkbd'), 'del');
    assert.equal(await where(page, 'archfail'), 'arch');

    assert.deepEqual(errors, [], 'zero uncaught page errors');
    console.log('rail archive trash hold browser acceptance passed');
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
