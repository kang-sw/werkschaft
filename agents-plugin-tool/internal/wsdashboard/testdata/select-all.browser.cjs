// Run by TestScopedSelectAllBrowser against disposable, production-rendered pages.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, colorScheme: 'light', reducedMotion: 'reduce' });
    const tab = await context.newPage(), errors = [];
    tab.setDefaultTimeout(10000);
    tab.on('pageerror', e => errors.push(e.message));
    const clear = page => page.evaluate(() => { document.activeElement.blur(); getSelection().removeAllRanges(); });
    const selected = page => page.evaluate(() => getSelection().toString());
    const key = mod => tab.keyboard.press(mod + '+a');
    async function assertScope(page, selector, exact = true) {
      const result = await page.evaluate(selector => {
        const el = document.querySelector(selector), s = getSelection(), r = s.getRangeAt(0);
        return { text: s.toString(), expected: el.innerText, exact: r.startContainer === el && r.startOffset === 0 && r.endContainer === el && r.endOffset === el.childNodes.length };
      }, selector);
      assert.equal(result.exact, true, selector + ': range covers only the chosen block');
      // Selection omits trailing source newlines that innerText retains, and
      // serializes option-button paragraph breaks differently. Range endpoints
      // above still require the entire block, including its trailing nodes.
      const comparable = text => exact ? text.trimEnd() : text.trim().replace(/\s+/g, ' ');
      assert.equal(comparable(result.text), comparable(result.expected), selector + ': text excludes chrome and neighboring blocks');
    }
    async function clickSelect(page, selector, mod = 'Control', exact = true) {
      await clear(page);
      await page.locator(selector).first().click({ position: { x: 12, y: 12 } });
      await key(mod);
      await assertScope(page, selector, exact);
    }
    async function uncanceled(page, selector, attributes = {}) {
      assert.equal(await page.locator(selector).evaluate((el, attributes) => {
        const ev = new KeyboardEvent('keydown', { key: 'a', ctrlKey: true, bubbles: true, cancelable: true, ...attributes });
        el.dispatchEvent(ev);
        return ev.defaultPrevented;
      }, attributes), false, selector + ': retain native handling');
    }
    async function shot(name) {
      if (!shots) return;
      fs.mkdirSync(shots, { recursive: true });
      await tab.screenshot({ path: path.join(shots, name + '.png') });
    }

    // The dashboard is a real rail shell plus the normal session frame.
    await tab.goto(base + '/s/livesession');
    const frame = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForFunction(() => !!window.WsCards?.toolbar());
    await clickSelect(frame, '.msg.user .bub');
    await key('Meta');
    await assertScope(frame, '.msg.user .bub');
    await clickSelect(frame, '.cbody', 'Control', false);
    await frame.locator('#conv-strip').click({ position: { x: 5, y: 5 } });
    await key('Control');
    assert.equal(await selected(frame), '');
    await tab.locator('#railbtn').click();
    await tab.locator('.rhd').click({ position: { x: 5, y: 5 } });
    await key('Control');
    assert.equal(await selected(tab), '', 'outer rail never selects the page');
    await tab.keyboard.press('Escape');

    // Open rows retain native label activation while selecting their box-less text.
    async function seedHeld() {
      // Native checkbox activation is a draft answer and intentionally clears hold.
      // Reapply the daemon-held list through the production reconciliation entry.
      await frame.waitForFunction(() => !window.wbPill._holdPending['5']);
      await frame.evaluate(() => window.wbPill._applyServerHeld([5]));
      assert.equal(await frame.locator('#item-5').evaluate(el => el.classList.contains('wb-held')), true);
      assert.equal(await frame.locator('#item-5 .wb-hold-toggle').getAttribute('aria-pressed'), 'true');
      assert.equal(await frame.locator('#item-5').evaluate(el => getComputedStyle(el).boxShadow), 'none');
    }
    async function opacity(value) {
      await frame.waitForFunction(value => ['.head', '.item-body'].every(selector =>
        Math.abs(Number(getComputedStyle(document.querySelector('#item-5 ' + selector)).opacity) - value) < .015
      ), value);
    }
    async function heldAppearance(width) {
      await seedHeld();
      await frame.locator('#item-5').scrollIntoViewIfNeeded();
      await clear(frame);
      await tab.mouse.move(1, 1);
      await opacity(.4);
      await shot('held-idle-light-' + width);
      await frame.locator('#item-5 .head').hover({ position: { x: 28, y: 10 } });
      await opacity(.72);
      await tab.mouse.move(1, 1);
      await frame.locator('#item-5 input').focus();
      await opacity(.72);
      await clear(frame);
      await opacity(.4);
    }
    async function openRows(width) {
      await tab.setViewportSize({ width, height: 900 });
      await frame.locator('.dgrid').evaluate(el => el.setAttribute('data-tab', 'board'));
      await heldAppearance(width);
      for (const id of [2, 3, 4, 5]) {
        const row = '#item-' + id, box = frame.locator(row + ' input[type=checkbox]');
        for (const band of ['.head', '.item-body']) {
          await clear(frame);
          if (id === 5) await seedHeld();
          const before = await box.isChecked();
          await frame.locator(row + ' ' + band).click({ position: { x: 28, y: 10 } });
          assert.equal(await box.isChecked(), !before, row + band + ': native label toggles');
          console.log('open-row focus', width, row, band, await frame.evaluate(() => ({
            tag: document.activeElement.tagName, type: document.activeElement.type
          })));
          await key('Control');
          await assertScope(frame, row + ' .atext', false);
          await box.evaluate((el, checked) => { el.checked = checked; el.dispatchEvent(new Event('change', { bubbles: true })); }, before);
        }
        if (id === 5) await seedHeld();
        const geometry = await frame.locator(row).evaluate(el => {
          const rect = selector => el.querySelector(selector).getBoundingClientRect();
          const body = rect('.item-body'), actions = rect('.item-actions'), head = rect('.head');
          const bounds = el.getBoundingClientRect();
          return { right: body.right - actions.right, below: body.top - Math.max(actions.bottom, head.bottom),
            overflow: el.scrollWidth - el.clientWidth, actionLeft: actions.left - bounds.left,
            actionRight: bounds.right - actions.right, headRatio: head.width / bounds.width,
            // The header fills the row. Only title fragments sharing the controls' line must clear the float.
            overlap: Array.from(el.querySelector('.head .title').getClientRects()).some(r =>
              r.top < actions.bottom && r.bottom > actions.top && r.right > actions.left + 1),
            controlLines: Math.abs(rect('.wb-askjump').top - rect('.note-toggle').top),
            buttons: Array.from(el.querySelectorAll('.item-actions button')).map(b => {
              const r = b.getBoundingClientRect();
              return [r.width, r.height, b.matches('.wb-hold-toggle[aria-pressed="true"]')];
            }) };
        });
        assert.ok(Math.abs(geometry.right - 8) <= 1, row + ': actions inset 8px from body edge ' + JSON.stringify(geometry));
        console.log('row geometry', width, row, JSON.stringify(geometry));
        assert.ok(geometry.below >= -1, row + ': body below header and actions');
        assert.ok(geometry.overflow <= 1, row + ': no horizontal overflow');
        assert.ok(geometry.actionLeft >= 0 && geometry.actionRight >= -1, row + ': actions inside row');
        assert.ok(geometry.headRatio >= .99, row + ': header spans row');
        assert.equal(geometry.overlap, false, row + ': title clears floated actions');
        assert.ok(geometry.controlLines <= 4, row + ': controls share a line');
        for (const [w, h, release] of geometry.buttons) {
          assert.ok(Math.abs(h - 22) <= 1, row + ': action button is 22px high');
          if (release) assert.ok(w > 24, row + ': release button fits its label');
          else assert.ok(Math.abs(w - 24) <= 1, row + ': icon button is 24px wide');
        }
        const before = await box.isChecked();
        // Prevent navigation only; native label default behavior remains intact.
        await frame.locator(row + ' .links a').first().evaluate(el => el.addEventListener('click', e => e.preventDefault(), { once: true }));
        await frame.locator(row + ' .links a').first().click();
        assert.equal(await box.isChecked(), before, row + ': link does not toggle');
        await frame.locator(row + ' .note-toggle').click();
        assert.equal(await box.isChecked(), before, row + ': action does not toggle');
        await tab.keyboard.press('Escape');
      }
      // Fill the production pill slot without coupling selection to popup persistence.
      const pill = frame.locator('#item-5 > .bpc-pill-slot');
      await pill.evaluate(el => { el.textContent = 'Pending row note'; });
      const span = await pill.evaluate(el => {
        const a = el.getBoundingClientRect(), row = el.parentElement;
        const body = row.querySelector('.item-body').getBoundingClientRect();
        const bounds = row.getBoundingClientRect(), style = getComputedStyle(el);
        return { below: a.top - body.bottom, left: a.left - bounds.left,
          right: bounds.right - a.right, start: style.gridColumnStart, end: style.gridColumnEnd };
      });
      assert.equal(span.start, '1', 'pill starts at first grid column');
      assert.equal(span.end, '-1', 'pill spans through last grid column');
      assert.ok(span.below >= -1, 'pill follows body');
      assert.ok(span.left >= 30 && span.left <= 44, 'pill preserves text inset');
      assert.ok(Math.abs(span.right - 2) <= 1, 'pill reaches row edge with 2px inset: ' + JSON.stringify(span));
      await frame.locator('#item-2').scrollIntoViewIfNeeded();
      await shot('open-rows-light-' + width);
      await frame.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
      await shot('open-rows-dark-' + width);
      await frame.evaluate(() => document.documentElement.setAttribute('data-theme', 'light'));
      await pill.evaluate(el => { el.textContent = ''; });
    }
    const originalTab = await frame.locator('.dgrid').getAttribute('data-tab');
    const answeredRows = frame.locator('article[data-history-item="6"]');
    assert.ok(await answeredRows.count() > 0, 'answered check history rendered');
    for (const row of await answeredRows.all()) assert.notEqual(await row.evaluate(el => getComputedStyle(el).display), 'grid');
    for (const id of [2, 4]) assert.equal(await frame.locator('#item-' + id + ' .wb-askjump').count(), 1);
    await openRows(1280);
    await openRows(640);
    await openRows(350);
    await tab.setViewportSize({ width: 1280, height: 900 });
    await clear(frame);
    const hiddenBoxState = await frame.locator('#item-2 input').isChecked();
    await frame.locator('#item-2 .head').click({ position: { x: 28, y: 10 } });
    await frame.locator('#item-2').evaluate(el => el.parentElement.style.display = 'none');
    await clear(frame);
    await tab.mouse.move(1278, 898);
    await key('Control');
    assert.equal(await selected(frame), '', 'hidden open-row stale click is ignored');
    await frame.locator('#item-2').evaluate(el => el.parentElement.style.display = '');
    await frame.locator('#item-2 input').evaluate((el, checked) => {
      el.checked = checked; el.dispatchEvent(new Event('change', { bubbles: true }));
    }, hiddenBoxState);

    await frame.locator('.dgrid').evaluate((el, value) => {
      if (value === null) el.removeAttribute('data-tab'); else el.setAttribute('data-tab', value);
    }, originalTab);

    // Both the backing textarea and the rich composer retain native selection.
    await uncanceled(frame, '#ctext');
    const editor = frame.locator('#composer .wsc-editor');
    await editor.fill('Only the composer text');
    await uncanceled(frame, '#composer .wsc-editor');
    await key(process.platform === 'darwin' ? 'Meta' : 'Control');
    assert.equal(await selected(frame), 'Only the composer text');
    await frame.evaluate(() => {
      const ta = document.querySelector('#ctext'); ta.classList.remove('wsc-backing');
      ta.style.cssText = 'display:block;position:fixed;top:80px;left:300px;width:250px;height:50px;z-index:9999';
      ta.value = 'Textarea selection stays native'; ta.focus();
    });
    await key(process.platform === 'darwin' ? 'Meta' : 'Control');
    assert.deepEqual(await frame.locator('#ctext').evaluate(el => [el.selectionStart, el.selectionEnd]), [0, 'Textarea selection stays native'.length]);
    await frame.locator('#ctext').evaluate(el => el.style.cssText = '');

    // Preview content is the actual guarded file route and maximized card sheet.
    await clear(frame);
    await frame.evaluate(() => window.WsPreview.open('selection-scope.txt'));
    const preview = '.bcard[data-kind="preview"]';
    await frame.locator(preview + ' .pv-txt').waitFor();
    await clickSelect(frame, preview + ' .bc-body');
    await frame.locator(preview + ' .bc-max').click();
    await frame.locator(preview + '[data-max]').waitFor();
    await key('Control'); // toolbar focus must choose the pane, not the background
    await assertScope(frame, preview + ' .bc-body');
    await shot('file-preview-select-all-light-1280');
    await key('Meta');
    await assertScope(frame, preview + ' .bc-body');
    // Even a stale/programmatic selection behind an open sheet is rejected.
    await frame.evaluate(() => {
      const r = document.createRange(); r.selectNodeContents(document.querySelector('.msg.user .bub'));
      getSelection().removeAllRanges(); getSelection().addRange(r);
    });
    await key('Control');
    await assertScope(frame, preview + ' .bc-body');
    assert.notEqual(await frame.locator(preview + ' .bc-sub').evaluate(el => getComputedStyle(el).userSelect), 'none', 'file paths stay selectable');
    await frame.locator(preview + ' .bc-min').click();
    await frame.locator(preview + ' .bc-close').click();

    // Sandboxed topic documents keep their own select-all; no handler injected.
    const bodyFrame = await (await frame.locator('iframe.doc-frame').first().elementHandle()).contentFrame();
    await bodyFrame.locator('.doc-body').click();
    await uncanceled(bodyFrame, '.doc-body');
    await key(process.platform === 'darwin' ? 'Meta' : 'Control');
    assert.equal((await selected(bodyFrame)).trim(), await bodyFrame.locator('.doc-body').innerText());
    assert.equal(await bodyFrame.locator('script').evaluateAll(els => els.some(el => el.textContent.includes('var dialogs ='))), false);

    // Transient fixtures cover terminal ownership, removed/hidden blocks,
    // native top-layer dialogs and contentless custom modals.
    await frame.evaluate(() => {
      const box = document.createElement('div'); box.id = 'select-all-fixtures';
      box.style.cssText = 'position:fixed;top:100px;left:300px;z-index:10000;background:white';
      box.innerHTML = '<div class="bcard" data-kind="terminal"><div class="bc-body"><div class="tm-host" tabindex="0">Terminal text</div></div></div>' +
        '<input aria-label="Rename fixture" value="Rename field text"><div class="memo-text">Memo body only</div>';
      document.body.appendChild(box);
    });
    await uncanceled(frame, '.tm-host');
    await uncanceled(frame, '#select-all-fixtures input');
    await clickSelect(frame, '.memo-text');
    await frame.locator('.memo-text').evaluate(el => el.hidden = true);
    await clear(frame);
    await tab.mouse.move(1278, 898);
    await key('Control');
    assert.equal(await selected(frame), '', 'hidden stale click is ignored');
    await frame.locator('.memo-text').evaluate(el => el.remove());
    await key('Control');
    assert.equal(await selected(frame), '', 'detached stale click is ignored');
    await frame.evaluate(() => {
      const dlg = document.createElement('dialog'); dlg.id = 'selection-dialog';
      dlg.innerHTML = '<header>Dialog chrome</header><div class="doc-body">Dialog content only</div><button>Close</button>';
      document.body.appendChild(dlg); dlg.showModal();
    });
    await key('Control');
    await assertScope(frame, '#selection-dialog .doc-body');
    await frame.locator('#selection-dialog button').click();
    await key('Meta');
    await assertScope(frame, '#selection-dialog .doc-body');
    await frame.locator('#selection-dialog').evaluate(el => el.remove());
    await frame.evaluate(() => {
      const modal = document.createElement('div'); modal.id = 'empty-modal';
      modal.setAttribute('role', 'dialog'); modal.setAttribute('aria-modal', 'true');
      modal.style.cssText = 'position:fixed;inset:100px;background:white;z-index:10001';
      modal.textContent = 'No readable pane'; document.body.appendChild(modal);
    });
    await key('Control');
    assert.equal(await selected(frame), '', 'contentless modal never selects the background');
    await frame.locator('#empty-modal').evaluate(el => el.remove());
    await frame.locator('#select-all-fixtures').evaluate(el => el.remove());
    assert.deepEqual(errors, []);
    console.log('scoped select-all: dashboard bubble/composer/preview/shell; repeat and priority; dialogs; stale targets; terminal and sandbox exclusions: PASS');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
