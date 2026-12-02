// Run by TestSelectionQuickSendBrowser against a disposable, source-built session.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
    const tab = await context.newPage(), sent = [], errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    tab.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/message')) sent.push(r); });
    const view = tab.frameLocator('iframe.sframe.on');
    const frameEl = tab.locator('iframe.sframe.on');
    await tab.goto(base + '/s/livesession');
    await frameEl.waitFor({ state: 'visible' });
    const page = await (await frameEl.elementHandle()).contentFrame();
    await page.locator('#ctext + .wsc-editor').waitFor({ state: 'visible' });
    const message = () => tab.waitForRequest(r => r.method() === 'POST' && r.url().endsWith('/s/livesession/message'));
    const bundles = view.locator('#ctext + .wsc-editor .wsc-mention');
    const input = view.getByRole('textbox', { name: 'Note about this selection (optional)' });
    const pop = view.locator('[data-wbmention-pop]');
    const bundleCount = n => page.waitForFunction(k => document.querySelectorAll('#ctext + .wsc-editor .wsc-mention').length === k, n);

    // 1. Selecting alone tags nothing; typing a memo tags live; the chord sends it.
    await page.locator('#bcol').waitFor({ state: 'attached' });
    const quote = page.locator('#bcol').getByText('Selectable quote text').first();
    await quote.scrollIntoViewIfNeeded();
    await quote.click({ clickCount: 3 });
    await input.waitFor({ state: 'visible' });
    assert.equal(await bundles.count(), 0, 'selection alone never tags');
    await input.fill('quick memo');
    await bundleCount(1);
    assert.equal(await pop.isVisible(), true, 'popover stays open while typing');
    await input.fill('quick memo 2');
    assert.equal(await bundles.count(), 1, 'later edits update the same bundle');
    assert.equal(sent.length, 0, 'no tag button, no send yet');
    let req = message();
    await tab.keyboard.press('Control+Shift+Enter');
    let body = (await req).postDataJSON();
    assert.match(body.text, /<wb:selection>[\s\S]*Selectable quote text[\s\S]*<\/wb:selection>/);
    assert.match(body.text, /<wb:comment>quick memo 2<\/wb:comment>/);
    assert.equal((body.text.match(/<wb:selection>/g) || []).length, 1, 'exactly one selection');
    await pop.waitFor({ state: 'hidden' });

    // 2. Clearing the memo or Escape removes the automatic bundle again.
    await bundleCount(0);
    await quote.click({ clickCount: 3 });
    await input.waitFor({ state: 'visible' });
    await input.fill('scratch');
    await bundleCount(1);
    await input.fill('');
    await bundleCount(0);
    await pop.waitFor({ state: 'hidden' });
    await quote.click({ clickCount: 3 });
    await input.waitFor({ state: 'visible' });
    await input.fill('scratch');
    await bundleCount(1);
    await input.press('Escape');
    await bundleCount(0);
    await pop.waitFor({ state: 'hidden' });

    // 3. Focus on a board option, not a text field: the chord still sends the answer.
    const options = page.locator('#bcol .opt[data-opt]');
    await options.first().waitFor({ state: 'attached' });
    await options.first().scrollIntoViewIfNeeded();
    await options.first().click();
    assert.equal(await page.evaluate(() => /^(TEXTAREA|INPUT)$/.test(document.activeElement.tagName) && document.activeElement.type !== 'radio' && document.activeElement.type !== 'checkbox'), false, 'focus is not in a text field');
    req = message();
    await tab.keyboard.press('Control+Shift+Enter');
    body = (await req).postDataJSON();
    assert.equal(body.chips.length, 1, 'the clicked option posts as one answer chip');
    const afterAnswers = sent.length;

    // 4. The messenger keeps its own keys. A pending answer proves the chord
    // would send; the control press below sends it, so a send from the
    // messenger would leave the control with nothing to send and time out.
    await options.nth(2).click();
    await page.evaluate(() => {
      const box = document.createElement('div'); box.id = 'companion-messenger';
      const field = document.createElement('input'); field.id = 'messenger-stand-in';
      box.appendChild(field); document.body.appendChild(box); field.focus();
    });
    await tab.keyboard.press('Control+Shift+Enter');
    assert.equal(sent.length, afterAnswers, 'messenger focus does not send the session');
    await options.nth(2).focus();
    req = message();
    await tab.keyboard.press('Control+Shift+Enter');
    body = (await req).postDataJSON();
    assert.ok(body.chips.length >= 1, 'the pending answer was still unsent');
    assert.equal(sent.length, afterAnswers + 1);
    assert.deepEqual(errors, []);
    console.log('PASS live mention tag + chord send, board-option chord send, messenger isolation');
    await context.close();
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
