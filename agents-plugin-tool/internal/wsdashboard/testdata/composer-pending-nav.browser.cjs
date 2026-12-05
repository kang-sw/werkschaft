// Run by TestComposerPendingNavigationBrowser against a disposable session.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));

    await tab.goto(base + '/s/livesession');
    const frameEl = tab.locator('iframe.sframe.on');
    await frameEl.waitFor({ state: 'visible' });
    const page = await (await frameEl.elementHandle()).contentFrame();

    const composer = page.locator('#ctext + .wsc-editor');
    await composer.waitFor({ state: 'visible' });
    await page.locator('#item-44').waitFor({ state: 'visible' });
    await page.locator('#e2').waitFor({ state: 'attached' });

    const alphaTopic = await page.locator('#item-44').evaluate(el => el.closest('section.topic[data-topic]').id);
    const betaTopic = await page.locator('#e2').evaluate(el => el.closest('section.topic[data-topic]').id);

    // 1. Pending inline answer capsule gets data-wb-topic / data-wb-nav and pointer cursor.
    await page.locator('#item-44 .opt[data-opt="a"]').click();
    const ansCap = composer.locator('.wsc-capsule[data-wsc-kind="answer"][data-wsc-key="44"]');
    await ansCap.waitFor({ state: 'visible' });
    assert.equal(await ansCap.getAttribute('data-wb-topic'), alphaTopic);
    assert.equal(await ansCap.getAttribute('data-wb-nav'), 'item-44');
    assert.equal(await ansCap.evaluate(el => getComputedStyle(el).cursor), 'pointer');

    // 2. Pending inline topic-note capsule gets data-wb-topic / data-wb-nav.
    await page.locator(`#${alphaTopic} button.wb-tbar-toggle`).click();
    await page.locator(`#${alphaTopic} button.tnote-toggle`).click();
    const tnoteEditor = page.locator(`#${alphaTopic} textarea.tnote + .wsc-editor`);
    await tnoteEditor.waitFor({ state: 'visible' });
    await tnoteEditor.click();
    await tab.keyboard.type('Alpha pending memo');
    const tnCap = composer.locator('.wsc-capsule[data-wsc-kind="topic-note"]');
    await tnCap.waitFor({ state: 'visible' });
    assert.equal(await tnCap.getAttribute('data-wb-topic'), alphaTopic);
    assert.equal(await tnCap.getAttribute('data-wb-nav'), alphaTopic);
    assert.equal(await tnCap.evaluate(el => getComputedStyle(el).cursor), 'pointer');

    // 3. Pending inline panel mention capsule gets data-wb-topic / data-wb-nav="p1".
    const pfBtn = page.locator(`#${alphaTopic} button.pfmention`).first();
    if (await pfBtn.count() > 0) {
      await pfBtn.click();
      const panelCap = composer.locator('.wsc-capsule[data-wsc-kind="mention"][data-wb-nav="p1"]');
      await panelCap.waitFor({ state: 'visible' });
      assert.equal(await panelCap.getAttribute('data-wb-topic'), alphaTopic);
      assert.equal(await panelCap.evaluate(el => getComputedStyle(el).cursor), 'pointer');
    }

    // 4. Pending inline selection mention capsule on Beta #e2 gets data-wb-topic / data-wb-nav="e2".
    await page.locator('#e2').evaluate(el => {
      const card = el.closest('section.topic[data-topic]');
      if (card) card.scrollIntoView({ behavior: 'instant', block: 'start' });
    });
    await page.evaluate(() => {
      const target = document.querySelector('#e2');
      const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT);
      const textNode = walker.nextNode();
      const r = document.createRange();
      r.setStart(textNode, 0);
      r.setEnd(textNode, Math.min(10, textNode.nodeValue.length));
      const s = getSelection();
      s.removeAllRanges();
      s.addRange(r);
    });
    const pop = page.locator('[data-wbmention-pop]');
    const mnote = pop.getByRole('textbox', { name: 'Note about this selection (optional)' });
    await mnote.waitFor({ state: 'visible' });
    await mnote.fill('Check Beta quote');
    await page.locator('[data-wbmention]').click();
    await pop.waitFor({ state: 'hidden' }).catch(() => {});
    const selCap = composer.locator('.wsc-capsule[data-wsc-kind="mention"][data-wb-nav="e2"]').last();
    await selCap.waitFor({ state: 'visible' });
    assert.equal(await selCap.getAttribute('data-wb-topic'), betaTopic);
    assert.equal(await selCap.getAttribute('data-wb-nav'), 'e2');

    // 5. Non-whiteboard /skill capsule never gets data-wb-nav.
    await composer.click();
    await composer.press('End');
    await page.evaluate(() => {
      const f = document.getElementById('ctext');
      const end = f.value.length;
      if (end && !/\s$/.test(f.value)) f.setRangeText(' /lrv', end, end, 'end');
      else f.setRangeText('/lrv', end, end, 'end');
      const start = f.value.lastIndexOf('/lrv');
      f.wsc.insert('skill', 'lead-review', 'lead-review', { start, end: start + 4 });
    });
    const skillCap = composer.locator('.wsc-capsule[data-wsc-kind="skill"]').first();
    await skillCap.waitFor({ state: 'visible' });
    assert.equal(await skillCap.getAttribute('data-wb-nav'), null);
    assert.equal(await skillCap.getAttribute('data-wb-topic'), null);

    // 6. Clicking answer capsule jumps to #item-44 cleanly.
    await page.locator('#e2').evaluate(el => el.scrollIntoView({ behavior: 'instant', block: 'center' }));
    await ansCap.click();
    await page.waitForFunction(() => document.activeElement && document.activeElement.id === 'item-44');

    // 7. Clicking panel mention capsule jumps to #p1 cleanly (when panel rendered).
    const panelCap = composer.locator('.wsc-capsule[data-wsc-kind="mention"][data-wb-nav="p1"]');
    if (await panelCap.count() > 0) {
      await page.locator('#e2').evaluate(el => el.scrollIntoView({ behavior: 'instant', block: 'center' }));
      await panelCap.click();
      await page.waitForFunction(() => document.activeElement && (document.activeElement.id === 'p1' || document.activeElement.id === 'e1'));
    }

    // 8. Clicking topic-note capsule jumps to Alpha and focuses Alpha's topic note editor.
    await tnCap.click();
    await page.waitForFunction(tid => {
      const top = document.getElementById(tid);
      return top && document.activeElement && top.contains(document.activeElement) && document.activeElement.classList.contains('wsc-editor');
    }, alphaTopic);

    // 9. Clicking selection capsule navigates to Beta #e2 AND opens selection popover without stealing mnote focus.
    await selCap.click();
    await mnote.waitFor({ state: 'visible' });
    assert.equal(await mnote.evaluate(el => el === document.activeElement || el.contains(document.activeElement)), true, 'selection popover note stays focused after jump');
    await page.evaluate(() => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });

    // 10. Clicking non-whiteboard /skill capsule leaves focus in the editor without navigating away.
    await skillCap.click();
    assert.equal(await composer.evaluate(el => el === document.activeElement || el.contains(document.activeElement)), true);

    // 11. Pointer drag across navigable answer capsule (>5px) does NOT trigger board jump.
    const ansBox = await ansCap.boundingBox();
    assert(ansBox, 'answer capsule has bounding box');
    await tab.mouse.move(ansBox.x + 2, ansBox.y + ansBox.height / 2);
    await tab.mouse.down();
    await tab.mouse.move(ansBox.x + ansBox.width + 24, ansBox.y + ansBox.height / 2, { steps: 4 });
    await tab.mouse.up();
    assert.notEqual(await page.evaluate(() => document.activeElement && document.activeElement.id), 'item-44', 'drag across capsule does not jump focus to #item-44');

    // 12. Backspace atomic removal still works inside .wsc-editor.
    await page.evaluate(() => {
      const f = document.getElementById('ctext');
      const r = f.wsc.snapshot().find(x => x.kind === 'skill');
      f.focus();
      f.setSelectionRange(r.end, r.end);
    });
    assert.equal(await composer.locator('.wsc-capsule[data-wsc-kind="skill"]').count(), 1);
    await composer.press('Backspace');
    assert.equal(await composer.locator('.wsc-capsule[data-wsc-kind="skill"]').count(), 0);

    // 13. Fallback #cchips strip: clicking chip body navigates, clicking × removes chip without jumping or stealing focus.
    await page.evaluate(([tid]) => {
      const strip = document.getElementById('cchips');
      const chip = document.createElement('span');
      chip.className = 'achip tchip';
      chip.setAttribute('data-tchip', 'Alpha');
      chip.setAttribute('data-wb-topic', tid);
      chip.setAttribute('data-wb-nav', tid);
      const text = document.createElement('span');
      text.className = 'anote';
      text.textContent = 'fallback memo';
      const x = document.createElement('button');
      x.type = 'button';
      x.className = 'unchip';
      x.setAttribute('data-untchip', 'Alpha');
      x.textContent = '×';
      x.addEventListener('click', () => chip.remove());
      chip.appendChild(text);
      chip.appendChild(x);
      strip.appendChild(chip);
    }, [alphaTopic]);
    await page.locator('#cchips .achip[data-tchip="Alpha"] .anote').click();
    await page.waitForFunction(tid => {
      const top = document.getElementById(tid);
      return top && document.activeElement && top.contains(document.activeElement);
    }, alphaTopic);
    await composer.focus();
    await page.evaluate(() => {
      document.querySelectorAll('.palette-flash').forEach(el => el.classList.remove('palette-flash'));
    });
    await page.locator('#cchips .achip[data-tchip="Alpha"] .unchip').click();
    assert.equal(await page.locator('#cchips .achip[data-tchip="Alpha"]').count(), 0, 'remove button removed fallback chip');
    assert.equal(await page.evaluate(() => {
      const board = document.querySelector('#board, .board');
      return !!(board && board.contains(document.activeElement)) || document.querySelectorAll('.palette-flash').length > 0;
    }), false, 'clicking fallback remove button did not jump or focus board');

    // Both colliding-looking names exist; a raw mention must jump to the literal name.
    await page.locator('#topic-41').waitFor({ state: 'attached' });
    await page.locator('#topic-746f7069632d3431').waitFor({ state: 'attached' });
    await page.evaluate(() => {
      document.getElementById('ctext').wsc.insertCapsule('mention', {
        key: 'literal-topic', anchor: '[mention:literal-topic]', label: 'literal topic', topic: 'topic-41'
      });
    });
    const literal = composer.locator('.wsc-capsule[data-wb-topic="topic-746f7069632d3431"]');
    assert.equal(await literal.getAttribute('data-wb-nav'), 'topic-746f7069632d3431');
    await literal.click();
    await page.waitForFunction(() => {
      const target = document.getElementById('topic-746f7069632d3431');
      return target.contains(document.activeElement);
    });

    assert.deepEqual(errors, []);
    console.log('PASS: composer pending whiteboard badge/capsule click navigation in Chromium');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exitCode = 1;
});
