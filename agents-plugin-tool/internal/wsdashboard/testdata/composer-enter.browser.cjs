// Run by TestComposerEnterNewlineBrowser: one Enter stores one newline on the
// real session page, checked against an editor the live Markdown renderer has
// already rewritten into span.wsmd-line.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const EDITOR = '.cfield .wsc-editor';

async function sessionFrame(page) {
  const handle = await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid:not([inert])').waitFor();
  await frame.locator(EDITOR).waitFor();
  return frame;
}
const state = (frame, field = '#ctext') => frame.evaluate(field => {
  const el = document.querySelector(field);
  return { value: el.value, sel: [el.selectionStart, el.selectionEnd] };
}, field);
async function expect(frame, value, at, label, field) {
  assert.deepEqual(await state(frame, field), { value, sel: [at, at] }, label);
}
// The renderer's frame was queued by the edit, so two later frames run after it.
const nextFrames = frame => frame.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
async function reconciled(frame, editor = EDITOR) {
  await nextFrames(frame);
  await frame.waitForFunction(editor => !document.querySelector(editor).querySelector('div'), editor);
}
// The precondition of the defect: the editor holds a rendered Markdown line.
async function rendered(frame, text, editor = EDITOR) {
  await frame.waitForFunction(({ editor, text }) =>
    [...document.querySelectorAll(editor + ' span.wsmd-line')].some(line => line.textContent === text), { editor, text });
}
async function fill(frame, value) {
  await frame.locator(EDITOR).fill(value);
  await frame.waitForFunction(value => document.querySelector('#ctext').value === value, value);
}
// Enter, check at once, then check again after the renderer has run.
async function pressExpect(frame, key, value, at, label, editor = EDITOR, field = '#ctext') {
  await frame.locator(editor).press(key);
  await expect(frame, value, at, label, field);
  await reconciled(frame, editor);
  await expect(frame, value, at, label + ' after reconcile', field);
}
async function inputMode(page, frame, mode) {
  const gear = page.locator('#gear');
  if (!await gear.isVisible()) await page.locator('#railbtn').click();
  await gear.click();
  await page.locator(`#gmenu [data-input="${mode}"]`).click();
  await page.keyboard.press('Escape');
  await placeholder(frame, mode);
}
async function placeholder(frame, mode) {
  await frame.waitForFunction(mode => document.getElementById('ctext').placeholder === window.wsT('js.hint.' + mode), mode);
}
async function sendWith(page, frame, key, editor = EDITOR) {
  const response = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/message');
  await frame.locator(editor).press(key);
  await response;
  await frame.waitForFunction(() => document.querySelector('#ctext').value === '');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
    const messages = [], commands = [];
    await context.route('**/s/livesession/message', async route => {
      messages.push(route.request().postDataJSON());
      await route.fulfill({ json: { id: `20261122T000000.000000000Z-0a0c0e${String(messages.length).padStart(2, '0')}` } });
    });
    await context.route('**/s/livesession/composer-exec', async route => {
      if (route.request().method() !== 'POST') {
        await route.fulfill({ json: { token: 'fixture-token', cards: [] } });
        return;
      }
      const body = route.request().postDataJSON();
      commands.push(body);
      await route.fulfill({ json: { id: body.submission_id, exec_id: 'exec-1' } });
    });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(base + '/s/livesession');
    let frame = await sessionFrame(page);
    await inputMode(page, frame, 'mod');

    // End of text, one and two Enters.
    await fill(frame, 'abc');
    await rendered(frame, 'abc');
    await pressExpect(frame, 'Enter', 'abc\n', 4, 'first Enter');
    await pressExpect(frame, 'Enter', 'abc\n\n', 5, 'second Enter');

    // Two Enters back to back.
    await fill(frame, 'rapid');
    await rendered(frame, 'rapid');
    await frame.locator(EDITOR).press('Enter');
    await frame.locator(EDITOR).press('Enter');
    await expect(frame, 'rapid\n\n', 7, 'rapid Enters');
    await reconciled(frame);
    await expect(frame, 'rapid\n\n', 7, 'rapid Enters after reconcile');

    // Styled line.
    await fill(frame, '**bold**');
    await frame.locator(EDITOR + ' .wsmd-marker').first().waitFor({ state: 'attached' });
    await rendered(frame, '**bold**');
    await pressExpect(frame, 'Enter', '**bold**\n', 9, 'styled line');

    // Mid-text.
    await fill(frame, 'abc');
    await rendered(frame, 'abc');
    await frame.evaluate(() => document.querySelector('#ctext').setSelectionRange(2, 2));
    await pressExpect(frame, 'Enter', 'ab\nc', 3, 'mid-text');

    // Empty composer.
    await fill(frame, '');
    await reconciled(frame);
    assert.equal(await frame.locator(EDITOR + ' span.wsmd-line').count(), 0);
    await pressExpect(frame, 'Enter', '\n', 1, 'empty, first Enter');
    await pressExpect(frame, 'Enter', '\n\n', 2, 'empty, second Enter');

    // Undo and redo.
    await fill(frame, 'abc');
    await rendered(frame, 'abc');
    await pressExpect(frame, 'Enter', 'abc\n', 4, 'Enter before undo');
    await pressExpect(frame, 'Control+z', 'abc', 3, 'undo');
    await pressExpect(frame, 'Control+Shift+z', 'abc\n', 4, 'redo');

    // Trailing blank lines survive a draft save and a reload.
    await fill(frame, 'draft keep');
    await rendered(frame, 'draft keep');
    await pressExpect(frame, 'Enter', 'draft keep\n', 11, 'draft, first Enter');
    await pressExpect(frame, 'Enter', 'draft keep\n\n', 12, 'draft, second Enter');
    await frame.evaluate(() => window.wsSaveSessionDraft());
    await page.reload();
    frame = await sessionFrame(page);
    await frame.waitForFunction(() => document.querySelector('#ctext').value === 'draft keep\n\n');
    await placeholder(frame, 'mod');
    await reconciled(frame);
    assert.equal((await state(frame)).value, 'draft keep\n\n', 'restored draft');

    // A send keeps line 1's indent and the inner blank lines and trims the
    // tail. Enter carries the line's indent onto each following line.
    await fill(frame, '  keep indent');
    await rendered(frame, '  keep indent');
    await pressExpect(frame, 'Enter', '  keep indent\n  ', 16, 'indented, first Enter');
    await pressExpect(frame, 'Enter', '  keep indent\n  \n  ', 19, 'indented, second Enter');
    await frame.locator(EDITOR).pressSequentially('mid');
    await pressExpect(frame, 'Enter', '  keep indent\n  \n  mid\n  ', 25, 'indented, third Enter');
    await pressExpect(frame, 'Enter', '  keep indent\n  \n  mid\n  \n  ', 28, 'indented, fourth Enter');
    assert.equal(messages.length, 0, 'plain Enter never sends in modifier mode');
    await sendWith(page, frame, 'Control+Enter');
    assert.deepEqual(messages.map(m => m.text), ['  keep indent\n  \n  mid']);

    // `!` shell mode: Enter falls through to the editor's own insert.
    await fill(frame, '!echo hi');
    await frame.locator('#composer[data-bang]').waitFor();
    // The renderer leaves a shell-mode editor's DOM alone, so the browser's own
    // line elements may stay; only the value is checked across frames.
    await frame.locator(EDITOR).press('Enter');
    await expect(frame, '!echo hi\n', 9, 'shell mode');
    await nextFrames(frame);
    await expect(frame, '!echo hi\n', 9, 'shell mode after a frame');
    const executed = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/composer-exec');
    await frame.locator(EDITOR).press('Control+Enter');
    await executed;
    await frame.waitForFunction(() => document.querySelector('#ctext').value === '');
    assert.deepEqual(commands.map(c => c.text), ['!echo hi\n'], 'only the send chord runs, with the raw text');
    assert.equal(messages.length, 1, 'a command is never sent as a message');

    // Enter-send mode: Shift+Enter is the newline.
    await inputMode(page, frame, 'enter');
    await fill(frame, 'shift line');
    await rendered(frame, 'shift line');
    await pressExpect(frame, 'Shift+Enter', 'shift line\n', 11, 'Shift+Enter');
    await frame.locator('#csend.is-multiline').waitFor();
    await pressExpect(frame, 'Enter', 'shift line\n\n', 12, 'Enter while auto-multiline');
    assert.equal(messages.length, 1, 'neither newline sends');
    await sendWith(page, frame, 'Control+Enter');
    assert.deepEqual(messages.slice(1).map(m => m.text), ['shift line']);

    await placeholder(frame, 'enter');
    await fill(frame, 'plain send');
    await rendered(frame, 'plain send');
    await sendWith(page, frame, 'Enter');
    assert.deepEqual(messages.slice(2).map(m => m.text), ['plain send']);

    // A WsInput without the composer's key handling: the editor inserts alone.
    await frame.evaluate(() => {
      const field = document.createElement('textarea');
      field.id = 'enter-probe';
      const host = document.createElement('div');
      host.id = 'enter-probe-host';
      host.style.cssText = 'position:fixed;top:40px;left:40px;width:400px;z-index:2147483647';
      host.append(field);
      document.body.append(host);
      window.__enterProbe = window.WsInput.attach(field, { keymap: 'mod-send', features: { markdown: true, capsules: true } });
    });
    const probe = '#enter-probe-host .wsc-editor';
    await frame.locator(probe).click();
    await frame.locator(probe).pressSequentially('memo');
    await rendered(frame, 'memo', probe);
    await pressExpect(frame, 'Enter', 'memo\n', 5, 'WsInput, first Enter', probe, '#enter-probe');
    await pressExpect(frame, 'Enter', 'memo\n\n', 6, 'WsInput, second Enter', probe, '#enter-probe');
    await frame.evaluate(() => {
      window.__enterProbe.destroy();
      document.getElementById('enter-probe-host').remove();
    });

    assert.deepEqual(errors, []);
    console.log('Composer Enter: one newline per press on every path.');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
