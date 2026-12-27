// Run by TestSelectionNoteBrowser against disposable, source-built sessions.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);

async function select(page, start, end = start) {
  await page.evaluate(([a, b]) => {
    const first = document.querySelector(a).firstChild, last = document.querySelector(b).firstChild;
    const r = document.createRange();
    r.setStart(first, 0); r.setEnd(last, last.length);
    const s = getSelection(); s.removeAllRanges(); s.addRange(r);
  }, [start, end]);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [1440, 420]) {
      const context = await browser.newContext({ viewport: { width, height: 900 }, locale: 'en-US' });
      const tab = await context.newPage(), sent = [], errors = [];
      let page;
      const view = tab.frameLocator('iframe.sframe.on');
      async function activePage() {
        const el = tab.locator('iframe.sframe.on');
        await el.waitFor({ state: 'visible' });
        page = await (await el.elementHandle()).contentFrame();
        await page.locator('#ctext + .wsc-editor').waitFor({ state: 'attached' });
      }
      async function goSession(id) { await tab.goto(base + '/s/' + id); await activePage(); }
      tab.on('pageerror', e => errors.push(e.message));
      tab.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/message')) sent.push(r.postDataJSON()); });
      await fetch(updates + '?reset=1');
      await goSession('livesession');
      await page.locator('#quote-first').waitFor({ state: 'attached' });
      // Use the existing board tab control at narrow widths.
      if (!(await page.locator('#quote-first').isVisible())) await page.locator('#conv-right-group [data-cv-right="board"]').click();
      const pop = view.locator('.bpc-pop'), input = view.locator('.bpc-flow .wsc-editor');
      const val = l => l.evaluate(e => ('value' in e) ? e.value : e.textContent);
      const bundles = view.locator('#ctext + .wsc-editor .wsc-mention');
      const attach = view.locator('.bpc-apply'), chips = bundles;
      const bundleData = i => bundles.nth(i).evaluate(el => JSON.parse(el.getAttribute('data-wsc-payload')).selection);
      const composer = view.locator('#ctext + .wsc-editor'), backing = view.locator('#ctext');
      async function boardVisible() {
        if (!await page.locator('#quote-first').isVisible()) await page.locator('#conv-right-group [data-cv-right="board"]').click();
      }
      async function mainVisible() {
        if (!await composer.isVisible()) await page.locator('#conv-sys-group [data-tab-id="main"]').click();
      }
      async function memo() {
        await view.locator('.wbsel-chip').waitFor({state:'visible'});
        await view.locator('[data-wbsel-memo]').click();
        await input.waitFor({state:'visible'});
      }
      // A native pointer selection, followed by input focus that collapses it.
      await page.locator('#quote-first').click({ clickCount: 3 });
      await memo();
      await input.waitFor({ state: 'visible' });
      await input.fill('first note');
      // Exercise the visible contenteditable with real pointer events. The
      // backing textarea is hidden, so a mousedown guard that checks it would
      // prevent both native caret placement and drag selection.
      // The popup scales up as it enters; glyph boxes hold once that ends.
      await pop.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
      const nativeText = await input.evaluate(el => {
        const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        const node = walker.nextNode();
        if (!node) throw new Error('expected note text node');
        const text = node.nodeValue;
        function charBox(index) {
          const r = document.createRange();
          r.setStart(node, index); r.setEnd(node, index + 1);
          const box = r.getBoundingClientRect();
          return { left: box.left, right: box.right, y: box.top + box.height / 2 };
        }
        return { text, chars: Array.from({ length: text.length }, (_, i) => charBox(i)) };
      });
      assert.equal(nativeText.text, 'first note');
      const caretPoint = nativeText.chars[5];
      await tab.mouse.click((caretPoint.left + caretPoint.right) / 2, caretPoint.y);
      const caret = await input.evaluate(el => {
        const sel = getSelection();
        if (!sel || !sel.rangeCount || !sel.isCollapsed || !el.contains(sel.anchorNode)) return null;
        const r = document.createRange(); r.selectNodeContents(el); r.setEnd(sel.anchorNode, sel.anchorOffset);
        return { offset: r.toString().length };
      });
      assert(caret && caret.offset > 0 && caret.offset < nativeText.text.length, 'mouse click moves the native caret');
      const dragStart = nativeText.chars[1], dragEnd = nativeText.chars[7];
      // A tenth into the glyph stays clear of its midpoint, where the caret
      // would land after it, however narrow the glyph is.
      console.log(`drag start glyph edges: left=${dragStart.left} right=${dragStart.right}`);
      await tab.mouse.move(dragStart.left + (dragStart.right - dragStart.left) * 0.1, dragStart.y);
      await tab.mouse.down();
      await tab.mouse.move(dragEnd.right - 1, dragEnd.y, { steps: 6 });
      await tab.mouse.up();
      const dragged = await input.evaluate(el => {
        const sel = getSelection();
        return sel && el.contains(sel.anchorNode) && el.contains(sel.focusNode) ? sel.toString() : '';
      });
      assert.equal(dragged, 'irst no', 'mouse drag selects a note substring');
      const rect = await pop.boundingBox();
      assert(rect.x >= 0 && rect.x + rect.width <= width && rect.y >= 0 && rect.y + rect.height <= 900, 'popover fits viewport');
      // IME Enter/Escape, Safari's post-composition 229, and a pointer click
      // during composition must neither attach nor send. OS candidate UI is
      // outside this synthetic browser event contract.
      await input.dispatchEvent('compositionstart', { data: '가' });
      await input.dispatchEvent('keydown', { key: 'Enter', isComposing: true, keyCode: 229 });
      await input.dispatchEvent('keydown', { key: 'Escape', isComposing: true });
      await attach.click();
      // Draft autosave may run during composition; guards preserve the
      // popup and prevent duplicate bundles.
      assert((await chips.count()) <= 1, 'composition never duplicates draft');
      assert.equal(await pop.isVisible(), true);
      await input.dispatchEvent('compositionend', { data: '가' });
      await attach.focus();
      await attach.dispatchEvent('keydown', { key: 'Enter', keyCode: 229 });
      assert((await chips.count()) <= 1);
      await input.focus();
      await input.press('End'); await input.press('Enter');
      assert((await chips.count()) <= 1, 'note Enter never duplicates draft');
      await input.fill('first note');
      await select(page, '#quote-next');
      await fetch(updates);

      assert.equal(await val(input), 'first note', 'source update keeps note');
      await attach.click();
      assert.equal(await chips.count(), 1);
      assert.equal(await bundles.count(), 1);
      assert.match(await backing.inputValue(), /\[mention:/, 'selection has an inline anchor');
      assert.equal((await bundleData(0)).mentions[0].entry, 'e7', 'source update and changed selection never retarget captured quote');
      assert.match(JSON.stringify(await bundleData(0)), /First immutable quote[\s\S]*first note/);
      assert.equal(sent.length, 0, 'attachment is not send');
      // Reset the source, then capture two immutable entries in DOM order.
      await page.locator('#quote-updated').waitFor({state:'visible'});
      await fetch(updates + '?reset=1');
      await page.locator('#quote-first').waitFor({ state: 'visible' });
      await select(page, '#quote-first', '#quote-next');
      await memo();
      await input.fill('one note for both'); await attach.click();
      assert.equal(await chips.count(), 2);
      assert.equal(await bundles.count(), 2, 'one push, one bundle, even across two entries');
      assert.equal((await bundleData(1)).mentions.length, 2);
      assert.match((await bundleData(1)).comment, /one note for both/);
      assert.match(await backing.inputValue(), /\[mention:/);
      // The production sandbox bridge dispatches a real selection report.
      // Its untrusted payload may not claim different topic/entry provenance.
      const frameEl = page.locator('iframe.doc-frame').first();
      if (!(await frameEl.count())) {
        await page.locator('section.topic[data-topic="Plan"] .entry-panel-head').first().click();
      }
      await page.locator('section.topic[data-topic="Plan"]').scrollIntoViewIfNeeded();
      await page.locator('iframe.doc-frame').first().waitFor();
      const frameHandle = await page.locator('iframe.doc-frame').first().elementHandle();
      await frameHandle.evaluate(f => { f.setAttribute('data-entry', 'e9'); f.setAttribute('data-entry-item', '4'); });
      const frame = await frameHandle.contentFrame();
      await frame.locator('.doc-body').waitFor();
      await frame.evaluate(() => {
        const r = document.createRange(); r.selectNodeContents(document.querySelector('.doc-body'));
        const s = getSelection(); s.removeAllRanges(); s.addRange(r);
      });
      await memo();
      await input.fill('sandbox note');
      await frame.evaluate(() => parent.postMessage({wbDoc:'sel', docKey:'wrong', topic:'forged', entry:'e999', text:'forged selection'}, '*'));
      // Removing the source while the note is held must not discard it.
      await frameHandle.evaluate(f => f.remove());
      await tab.setViewportSize({ width: width - 10, height: 900 });
      await attach.click();
      assert.equal(await chips.count(), 3);
      assert.equal(await bundles.count(), 3);
      assert.match(JSON.stringify(await bundleData(2)), /Sandbox selection text[\s\S]*sandbox note/);
      assert.match(await backing.inputValue(), /\[mention:/);
      let text = '';
      // Keyboard selection and the legacy empty-note attachment.
      await page.locator('#quote-next').scrollIntoViewIfNeeded();
      // Establish a native document selection before extending it with keys;
      // programmatic collapse on a non-editable paragraph is not a caret.
      await page.locator('#quote-next').click({ clickCount: 2, position: { x: 10, y: 10 } });
      for (let i = 0; i < ' immutable quote'.length; i++) await tab.keyboard.press('Shift+ArrowRight');
      await view.locator('.wbsel-chip').waitFor({state:'visible'});
      await view.locator('[data-wbsel-quote]').click();
      assert.equal(await chips.count(), 4);
      assert.equal(await bundles.count(), 4);
      assert.match(await backing.inputValue(), /\[mention:/, 'empty note still adds an inline source');
      // Repeated action cannot duplicate an attachment.
      await view.locator('[data-wbsel-quote]').dispatchEvent('click');
      assert.equal(await chips.count(), 4);
      // Session navigation saves only this session's draft, then restores all
      // contexts as editable text and all source locators independently.
      await goSession('boardsession');
      assert.equal(await page.locator('#ctext').inputValue(), '');
      assert.equal(await page.locator('#ctext + .wsc-editor .wsc-mention').count(), 0);
      await goSession('livesession');
      assert.match(await backing.inputValue(), /\[mention:/);
      assert.equal(await chips.count(), 4);
      assert.equal(await bundles.count(), 4);
      await mainVisible();
      text = 'typed beside the groups';
      await composer.press('End'); await composer.type(text);
      await tab.reload(); await activePage();
      assert((await backing.inputValue()).includes(text), 'ordinary edits survive draft restore');
      assert.equal(await chips.count(), 4);
      assert.equal(sent.length, 0);
      const postPromise = tab.waitForRequest(r => r.method() === 'POST' && r.url().endsWith('/message'));
      await page.locator('#csend').click();
      await page.waitForFunction(() => document.querySelector('#ctext').value === '' && !document.querySelector('#ctext + .wsc-editor .wsc-mention'));
      await postPromise;
      assert.equal(sent.length, 1);
      assert.deepEqual(sent[0].mentions || [], [], 'sources travel inside their selection groups');
      const groups = [...sent[0].text.matchAll(/<wb:selection>\n([\s\S]*?)<\/wb:selection>/g)].map(m => m[1]);
      assert.equal(groups.length, 4, 'one selection element per push');
      assert.match(groups[0], /<wb:mention topic="review" id="3" entry="e7">First immutable quote<\/wb:mention>\n<wb:comment>first note<\/wb:comment>/);
      assert.match(groups[1], /entry="e7">First immutable quote<\/wb:mention>\n<wb:mention topic="review" entry="e8">Second immutable quote<\/wb:mention>\n<wb:comment>one note for both<\/wb:comment>/);
      assert.match(groups[2], /<wb:mention topic="Plan" id="4" entry="e9">Sandbox selection text<\/wb:mention>\n<wb:comment>sandbox note<\/wb:comment>/);
      assert.match(groups[3], /entry="e8">[^<]*<\/wb:mention>\n<wb:comment><\/wb:comment>/);
      assert.equal(sent[0].text.replace(/<wb:selection>[\s\S]*?<\/wb:selection>\s*/g, '').trim(), text, 'typed text stays outside the groups');
      await mainVisible();
      const cancel = page.locator('#r-convlive [data-cancel]').last();
      await cancel.waitFor({ state: 'attached' });
      await cancel.evaluate(el => el.click());
      await page.waitForFunction(() => document.querySelectorAll('#ctext + .wsc-editor .wsc-mention').length === 4);
      assert((await backing.inputValue()).includes(text), 'cancel restores prose beside inline selection capsules');
      assert.equal((await bundleData(0)).mentions[0].entry, 'e7', 'cancel restores selection metadata');
      // An untouched memo closes without adding a new attachment.
      await boardVisible();
      await select(page, '#quote-next'); await memo();
      await input.press('Escape'); assert.equal(await pop.isVisible(), false);
      assert.equal(await bundles.count(), 4);
      await select(page, '#quote-first');
      await page.evaluate(() => getSelection().removeAllRanges());
      await view.locator('.wbsel-chip').waitFor({state:'hidden'});
      // Departure snapshots the open popup without requiring Close or Apply.
      await boardVisible();
      await select(page, '#quote-first'); await memo();
      await goSession('boardsession'); await goSession('livesession');
      // The draft restores after the editor attaches.
      await bundles.nth(3).waitFor({ state: 'attached' });
      assert.equal(await bundles.count(), 4, 'untouched departure adds no capsule');
      await boardVisible();
      // Substitute only the microphone transcript boundary, retaining attachField
      // and its real onVoiceCommitted callback into the popup/draft adapter.
      await page.evaluate(() => {
        const attach = WsVoiceInput.attachField;
        WsVoiceInput.attachField = function(el, opts) {
          const handle = attach(el, opts);
          window.selectionVoiceCommit = text => opts.onVoiceCommitted(text);
          return handle;
        };
      });
      await select(page, '#quote-first'); await memo();
      await input.fill('new departure voice memo');
      await page.evaluate(() => selectionVoiceCommit('new departure voice memo'));
      await goSession('boardsession'); await goSession('livesession');
      assert.equal(await bundles.count(), 5, 'open new memo survives session departure once');
      assert.equal((await bundleData(4)).comment, 'new departure voice memo');
      await mainVisible(); await bundles.nth(4).click();
      await input.waitFor({state:'visible'});
      assert.equal(await input.textContent(), 'new departure voice memo');
      await tab.reload(); await activePage();
      assert.equal(await bundles.count(), 5, 'untouched voiced existing popup stays one capsule');
      await mainVisible(); await bundles.nth(4).click();
      await input.waitFor({state:'visible'});
      assert.equal(await input.textContent(), 'new departure voice memo');
      await input.fill('existing departure edit');
      await tab.reload(); await activePage();
      assert.equal(await bundles.count(), 5, 'open existing edit restores without duplication');
      assert.equal((await bundleData(4)).comment, 'existing departure edit');
      await mainVisible();
      const departurePost = tab.waitForRequest(r=>r.method()==='POST' && r.url().endsWith('/message'));
      await page.locator('#csend').click(); await departurePost;
      assert.equal(sent.length, 2);
      assert.equal(sent[1].voiceInput, true, 'departure/reload retains voice provenance');
      assert.match(sent[1].text, /existing departure edit/);
      const departureCancel = page.locator('#r-convlive [data-cancel]').last();
      await departureCancel.waitFor({state:'attached'}); await departureCancel.evaluate(el=>el.click());
      await page.waitForFunction(()=>document.querySelectorAll('#ctext + .wsc-editor .wsc-mention').length===5);
      assert.equal((await bundleData(4)).comment, 'existing departure edit', 'cancel restores departed edit');
      assert.deepEqual(errors, []);
      console.log(`PASS ${width}px: pointer/keyboard, focus, IME guards, ordered entries, source update/removal, sandbox bridge, editable draft/session isolation, separate send, bounds and dismissal`);
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
