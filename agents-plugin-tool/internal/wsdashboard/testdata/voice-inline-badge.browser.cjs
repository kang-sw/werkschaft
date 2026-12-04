// Chromium acceptance for inline pinned composer voice-input badge in .wsc-editor:
// pin ordering at child index 0, zero #cchips height, inline line-1 alignment,
// placeholder rendering, click-before/on-pin caret normalization, typing & paste at
// offset 0 staying after the pin, Backspace-at-0 & [data-unvoice-input] removal.
// Run: WS_PLAYWRIGHT_MODULE=<abs playwright> node testdata/voice-inline-badge.browser.cjs <base>
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
assert.ok(base, 'usage: voice-inline-badge.browser.cjs <base>');

const errors = [];

async function openSession(browser, theme, compact) {
  const context = await browser.newContext({
    viewport: { width: compact ? 420 : 1280, height: 900 },
    locale: 'en-US',
    reducedMotion: 'reduce'
  });
  if (theme === 'light') await context.addCookies([{ name: 'ws_dashboard_theme', value: 'light', url: base }]);
  await context.addInitScript(() => {
    window.WsTextFile = window.WsTextFile || {
      isValidTextAttachmentName: () => false,
      textAttachmentBaseName: (s) => s,
      cleanTextFileName: (s) => s,
      countTextFileLines: () => 0,
      decodeUtf8PrefixTrimmed: () => '',
      decodeUtf8Fatal: () => '',
      skipTextFile: () => -1
    };
  });
  const host = await context.newPage();
  host.setDefaultTimeout(15000);
  host.on('pageerror', (e) => {
    errors.push(`${theme}${compact ? ' compact' : ''}: ${e.message}`);
  });
  await host.route('**/__inline-voice-host', (r) => r.fulfill({
    contentType: 'text/html',
    body: '<!doctype html><body style="margin:0"><iframe id="session" style="position:absolute;inset:0;width:100%;height:100%;border:0"></iframe></body>'
  }));
  await host.goto(base + '/__inline-voice-host');
  const page = await (await host.locator('#session').elementHandle()).contentFrame();
  await page.goto(base + '/s/livesession?frame=1' + (compact ? '&compact=1' : ''));
  await page.locator('#ctext + .wsc-editor').waitFor({ state: 'visible' });
  await host.evaluate(() => document.getElementById('session').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
  await page.waitForFunction(() => !!(window.WsComposer && window.WsComposer.setVoiceInput && document.getElementById('ctext')?.wsc));
  assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-theme')), theme);
  return { context, host, page };
}

async function verifyTheme(host, page, theme, compact) {
  const label = `${theme}${compact ? ' compact' : ''}`;
  const ed = page.locator('#ctext + .wsc-editor');
  const pin = page.locator('#ctext + .wsc-editor > .vox-input-chip.wsc-voice-pin');

  const baselineHeight = await ed.evaluate((n) => n.getBoundingClientRect().height);

  // 1. Activate voice input -> inline pin mounts at child 0 inside .wsc-editor, #cchips stays collapsed.
  await page.evaluate(() => window.WsComposer.setVoiceInput(true));
  await pin.waitFor({ state: 'visible' });
  assert.equal(await page.locator('#cchips > .vox-input-chip').count(), 0, label + ': no chip in #cchips');

  const emptyState = await page.evaluate(() => {
    const editor = document.querySelector('#ctext + .wsc-editor');
    const cchips = document.getElementById('cchips');
    const chip = editor.firstElementChild;
    const afterCs = getComputedStyle(editor, '::after');
    return {
      isFirstChild: editor.firstChild === chip,
      ce: chip.getAttribute('contenteditable'),
      pinAttr: chip.getAttribute('data-wsc-pin'),
      dataEmpty: editor.getAttribute('data-empty'),
      cchipsHeight: cchips ? cchips.getBoundingClientRect().height : 0,
      edHeight: editor.getBoundingClientRect().height,
      afterContent: afterCs.content,
      placeholder: editor.getAttribute('data-placeholder')
    };
  });
  assert.equal(emptyState.isFirstChild, true, label + ': pin at child index 0');
  assert.equal(emptyState.ce, 'false', label + ': non-editable inline chip');
  assert.equal(emptyState.pinAttr, 'voice', label + ': data-wsc-pin=voice');
  assert.equal(emptyState.dataEmpty, '1', label + ': empty state flagged');
  assert.equal(emptyState.cchipsHeight, 0, label + ': #cchips zero height');
  assert.ok(emptyState.afterContent && emptyState.afterContent !== 'none', label + ': ::after displays placeholder');
  if (!compact) assert.ok(Math.abs(emptyState.edHeight - baselineHeight) <= 1, `${label}: empty pin keeps baseline height (${emptyState.edHeight} vs ${baselineHeight})`);
  assert.equal(emptyState.afterContent, JSON.stringify(emptyState.placeholder), label + ': ::after displays placeholder');

  // 2. Clicking left of / directly on the badge icon sets caret at logical offset 0 (after pin).
  const chipBox = await pin.locator('.vox-badge').boundingBox();
  await host.mouse.click(chipBox.x - 2, chipBox.y + chipBox.height / 2);
  let caretState = await page.evaluate(() => {
    const ed = document.querySelector('#ctext + .wsc-editor');
    const sel = window.getSelection();
    return {
      focused: document.activeElement === ed,
      start: document.getElementById('ctext').selectionStart,
      beforePin: sel.rangeCount > 0 && sel.anchorNode === ed && sel.anchorOffset === 0
    };
  });
  assert.equal(caretState.focused, true, label + ': click focuses editor');
  assert.equal(caretState.start, 0, label + ': caret at logical 0');
  assert.equal(caretState.beforePin, false, label + ': caret not before child 0');

  // 3. Typing at offset 0 inserts strictly after the badge on line 1, aligned vertically.
  await host.keyboard.type('hello');
  const typedState = await page.evaluate(() => {
    const ed = document.querySelector('#ctext + .wsc-editor');
    const chip = ed.firstElementChild;
    const tr = document.createRange();
    tr.selectNodeContents(ed.lastChild);
    const chipRect = chip.getBoundingClientRect();
    const textRect = tr.getBoundingClientRect();
    return {
      value: document.getElementById('ctext').value,
      firstIsPin: ed.firstChild === chip && chip.classList.contains('wsc-voice-pin'),
      dataEmpty: ed.getAttribute('data-empty'),
      edHeight: ed.getBoundingClientRect().height,
      pinMidY: chipRect.top + chipRect.height / 2,
      textMidY: textRect.top + textRect.height / 2,
      sameRow: Math.abs(chipRect.top - textRect.top) < chipRect.height
    };
  });
  assert.equal(typedState.value, 'hello', label + ': typed text recorded');
  assert.equal(typedState.firstIsPin, true, label + ': pin remains firstChild after typing');
  assert.equal(typedState.dataEmpty, null, label + ': data-empty cleared once typed');
  assert.equal(Math.round(typedState.edHeight), compact ? 30 : 38, label + ': single-line height unchanged with inline badge');
  assert.equal(typedState.sameRow, true, label + ': pin and line-1 text share row');
  assert.ok(Math.abs(typedState.pinMidY - typedState.textMidY) <= 3, `${label}: inline alignment delta too large (${typedState.pinMidY} vs ${typedState.textMidY})`);

  // 4. Pasting at offset 0 inserts after the badge and never drifts the badge into text.
  await page.evaluate(() => {
    const ed = document.querySelector('#ctext + .wsc-editor');
    document.getElementById('ctext').setSelectionRange(0, 0);
    const dt = new DataTransfer();
    dt.setData('text/plain', 'pasted ');
    ed.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
  });
  const pasted = await page.evaluate(() => {
    const ed = document.querySelector('#ctext + .wsc-editor');
    return {
      value: document.getElementById('ctext').value,
      firstIsPin: ed.firstChild && ed.firstChild.nodeType === 1 && ed.firstChild.classList.contains('wsc-voice-pin')
    };
  });
  assert.equal(pasted.value, 'pasted hello', label + ': paste at offset 0 stays after pin');
  assert.equal(pasted.firstIsPin, true, label + ': pin remains firstChild after paste');

  // 5. Home/offset-0 Backspace deletes ONLY the voice badge, preserving text after it.
  await page.evaluate(() => document.getElementById('ctext').setSelectionRange(0, 0));
  await host.keyboard.press('Backspace');
  await pin.waitFor({ state: 'detached' });
  assert.equal(await page.evaluate(() => window.WsComposer.getVoiceInput()), false, label + ': Backspace@0 removes badge');
  assert.equal(await page.evaluate(() => document.getElementById('ctext').value), 'pasted hello', label + ': text preserved on Backspace@0');
  assert.equal(await page.locator('#cchips > .vox-input-chip').count(), 0);

  // 6. Re-enable voice badge + click compact × button cleanly removes it while keeping text.
  await page.evaluate(() => window.WsComposer.setVoiceInput(true));
  await pin.waitFor({ state: 'visible' });
  await pin.locator('[data-unvoice-input]').click();
  await pin.waitFor({ state: 'detached' });
  assert.equal(await page.evaluate(() => window.WsComposer.getVoiceInput()), false, label + ': × click removes badge');
  assert.equal(await page.evaluate(() => document.getElementById('ctext').value), 'pasted hello');

  // 7. Clearing text back to empty while pinned keeps placeholder cleanly on line 1.
  await page.evaluate(() => window.WsComposer.setVoiceInput(true));
  await pin.waitFor({ state: 'visible' });
  await ed.focus();
  await host.keyboard.press('ControlOrMeta+a');
  await host.keyboard.press('Backspace');
  await page.waitForFunction(() => document.getElementById('ctext').value === '');
  const emptyAgain = await page.evaluate(() => {
    const ed = document.querySelector('#ctext + .wsc-editor');
    return {
      firstIsPin: ed.firstChild && ed.firstChild.nodeType === 1 && ed.firstChild.classList.contains('wsc-voice-pin'),
      dataEmpty: ed.getAttribute('data-empty'),
      edHeight: ed.getBoundingClientRect().height
    };
  });
  assert.equal(emptyAgain.firstIsPin, true, label + ': pin remains at 0 after clearing text');
  assert.equal(emptyAgain.dataEmpty, '1', label + ': placeholder reappears after clearing text');
  assert.ok(Math.abs(emptyAgain.edHeight - emptyState.edHeight) <= 1, `${label}: no stray <br> line wrap (${emptyAgain.edHeight} vs ${emptyState.edHeight})`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      for (const compact of [false, true]) {
        const { context, host, page } = await openSession(browser, theme, compact);
        await verifyTheme(host, page, theme, compact);
        await context.close();
      }
    }
    assert.deepEqual(errors, [], 'no page errors');
    console.log('voice inline badge browser: ok');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err && err.stack || err);
  if (errors.length) console.error('page errors:\n' + errors.join('\n'));
  process.exit(1);
});
