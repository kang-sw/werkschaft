// args: base-url. The panel header contract over {standalone, paired} x
// {natural, sticky}. Header body (title, mail mark): opens a closed panel,
// scrolls an open one to the top, never folds. Chevron: the only fold/reopen
// control, persisted across reload. A closed panel cannot stick, so in the
// sticky cells the fold starts from a stuck head and the reopen from rest.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil, applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2];
const errors = [];

function cell(p, kind, position) {
  const label = `${kind} ${position}`;
  const panelSel = kind === 'paired' ? '.wb-paired-b > div.entry-panel' : '.wb-entry:not(.wb-paired-b) > details.entry-panel:not(.msg)';
  const headSel = panelSel + (kind === 'paired' ? ' > .entry-panel-head' : ' > summary');
  const chevron = p.locator(headSel + ' > .pchev');
  const frames = () => p.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  const state = () => p.evaluate(([panelSel, headSel]) => {
    const panel = document.querySelector(panelSel), head = document.querySelector(headSel);
    const tophead = panel.closest('section.topic').querySelector(':scope > .tophead');
    const records = JSON.parse(localStorage.getItem('ws.whiteboard.panels.v2') || '[]');
    const record = records.find(r => r.key.endsWith('/' + panel.id));
    const body = panel.querySelector(':scope > .entry-body');
    const expanded = head.tagName === 'BUTTON' ? head.getAttribute('aria-expanded') : panel.querySelector(':scope > summary > .pchev').getAttribute('aria-expanded');
    return {
      open: panel.tagName === 'DETAILS' ? panel.open : panel.hasAttribute('data-open'),
      body: body.checkVisibility(), expanded,
      stuck: head.classList.contains('wb-panel-stuck'),
      folded: record ? record.folded : null,
      // Distance of the article from its resting place under the topic head.
      offset: panel.parentElement.getBoundingClientRect().top - tophead.offsetHeight - (parseFloat(getComputedStyle(tophead).getPropertyValue('--wb-rail-top')) || 0),
    };
  }, [panelSel, headSel]);
  const ready = () => waitUntil(`${label}: rail installed`, () => p.evaluate(() => !!document.querySelector('.wb-rail .topic > .tophead')));
  async function reload() {
    await p.reload();
    await ready();
  }
  async function expectOpen(open, what) {
    await waitUntil(`${label}: ${what}`, async () => {
      const s = await state();
      return { ok: s.open === open && s.body === open && s.expanded === String(open), detail: JSON.stringify(s) };
    });
  }
  const expectFolded = (folded, what) => waitUntil(`${label}: ${what}`, async () => {
    const s = await state();
    return { ok: s.folded === folded, detail: JSON.stringify(s) };
  });
  // place leaves an open panel away from its resting place: below it for the
  // natural cells, scrolled past it with a stuck head for the sticky ones.
  async function place() {
    const delta = position === 'sticky' ? 200 : -120;
    await p.evaluate(([panelSel, delta]) => {
      const panel = document.querySelector(panelSel);
      const tophead = panel.closest('section.topic').querySelector(':scope > .tophead');
      const top = scrollY + panel.parentElement.getBoundingClientRect().top - tophead.offsetHeight;
      scrollTo({ top: top + delta, behavior: 'instant' });
    }, [panelSel, delta]);
    await waitUntil(`${label}: placed`, async () => {
      const s = await state();
      const ok = position === 'sticky' ? s.stuck && s.offset < -100 : !s.stuck && s.offset > 60;
      return { ok, detail: JSON.stringify(s) };
    });
    await frames();
  }
  async function expectScrolledOpen(what) {
    await waitUntil(`${label}: ${what} scrolls the article to the top`, async () => {
      const s = await state();
      return { ok: Math.abs(s.offset) <= 2, detail: JSON.stringify(s) };
    });
    await frames();
    await expectOpen(true, `${what} keeps the panel open`);
  }
  // Focus without the browser's own scroll, so the key alone moves the page.
  async function press(selector, key) {
    await p.locator(selector).evaluate(n => n.focus({ preventScroll: true }));
    assert.equal(await p.locator(selector).evaluate(n => n === document.activeElement), true, `${label}: ${selector} takes focus`);
    await p.keyboard.press(key);
  }
  async function fold() {
    await chevron.click();
    await expectOpen(false, 'chevron folds');
    await expectFolded(true, 'fold persisted');
  }
  return { label, panelSel, headSel, chevron, state, ready, reload, expectOpen, expectFolded, place, expectScrolledOpen, press, fold, frames };
}

async function run(p, kind, position) {
  const c = cell(p, kind, position);
  await c.ready();
  await c.expectOpen(true, 'starts open');
  const targets = [c.headSel + ' .entry-recap', c.headSel + ' > .pmark'];

  // Open header body: never folds, scrolls to the top, writes no fold.
  for (const target of targets) {
    await c.place();
    await p.locator(target).click();
    await c.expectScrolledOpen(`click on ${target}`);
    assert.notEqual((await c.state()).folded, true, `${c.label}: header body writes no fold`);
  }

  // Chevron: folds, survives reload, reopens and survives reload.
  await c.place();
  await c.fold();
  await c.reload();
  await c.expectOpen(false, 'fold survives reload');
  await c.chevron.click();
  await c.expectOpen(true, 'chevron reopens');
  await c.expectFolded(false, 'reopen persisted');
  await c.reload();
  await c.expectOpen(true, 'reopen survives reload');

  // Closed header body: opens and clears the persisted fold.
  for (const target of targets) {
    await c.place();
    await c.fold();
    await c.reload();
    await c.expectOpen(false, 'folded before header-body open');
    await p.locator(target).click();
    await c.expectOpen(true, `closed click on ${target} opens`);
    await c.expectFolded(false, 'header-body open clears the fold');
    await c.reload();
    await c.expectOpen(true, 'header-body open survives reload');
  }

  // Keyboard. The paired chevron is a span inside the head button and cannot
  // take focus, so paired keyboard folding is deferred until the chevron is
  // its own button in .entry-panel-tools.
  const heads = kind === 'paired' ? [c.headSel] : [c.headSel, c.headSel + ' > .pmark'];
  for (const key of ['Enter', 'Space']) {
    for (const head of heads) {
      await c.place();
      await c.press(head, key);
      await c.expectScrolledOpen(`${key} on ${head}`);
      await c.fold();
      await c.press(head, key);
      await c.expectOpen(true, `${key} on closed ${head} opens`);
      await c.expectFolded(false, `${key} open clears the fold`);
    }
    if (kind === 'standalone') {
      await c.place();
      await c.press(c.headSel + ' > .pchev', key);
      await c.expectOpen(false, `${key} on the chevron folds`);
      await c.expectFolded(true, `${key} fold persisted`);
      await c.press(c.headSel + ' > .pchev', key);
      await c.expectOpen(true, `${key} on the chevron reopens`);
      await c.expectFolded(false, `${key} reopen persisted`);
    }
  }

  // Sibling header actions never fold. Controls the standalone page or the
  // stuck row hides are activated through the DOM.
  const tools = kind === 'paired' ? c.panelSel + ' > .entry-panel-tools' : c.headSel;
  for (const control of ['.pfmention', '.d-max', '.d-min', '.mref']) {
    await c.place();
    const action = p.locator(`${tools} ${control}`);
    assert.equal(await action.count(), 1, `${c.label}: ${control} present`);
    if (await action.isVisible()) await action.click();
    else await action.evaluate(n => n.click());
    await c.frames();
    await c.expectOpen(true, `${control} never folds`);
    assert.notEqual((await c.state()).folded, true, `${c.label}: ${control} writes no fold`);
    await p.evaluate(() => {
      window.BoardPopupComposer?.shared().close('header-contract');
      history.replaceState(null, '', location.pathname);
    });
  }
}

(async () => {
  const b = await chromium.launch();
  try {
    for (const kind of ['standalone', 'paired']) for (const position of ['natural', 'sticky']) {
      // A new page is a new context: no folds carry between cells.
      const p = await b.newPage({ viewport: { width: 1280, height: 900 } });
      applyDefaultTimeouts(p);
      p.on('pageerror', e => errors.push(e.message));
      await p.goto(base + '/');
      await run(p, kind, position);
      console.log(`${kind} ${position}: ok`);
      await p.close();
    }
  } finally {
    await b.close();
  }
  assert.deepEqual(errors, [], 'page errors');
})().catch(e => { console.error(e); process.exit(1); });
