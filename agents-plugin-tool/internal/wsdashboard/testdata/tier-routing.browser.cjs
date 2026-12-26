// Run by TestTierRoutingUIBrowser against the production settings backend:
// the graph view, previews, and saves are the daemon's own. The new-session
// popover's /support/choices and /agents routes are answered here (no runner
// is part of the fixture); its named tiers are the bundles the daemon's
// graph view lists, resolved as the daemon reports them.
// argv: <login link> <shots dir|"">
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { createTierRoutingHelpers, checkFloatingInspectors, checkPointerModes, checkVisualGraph, checkDynamicRouting } = require('./tier-routing-browser-helpers.cjs');
const [login, shots, projectPath, ws1ID, wt1ID] = process.argv.slice(2);
const shot = name => shots ? path.join(shots, name) : undefined;
const SIZES = ['small', 'medium', 'large', 'xlarge'];
// Objects from the page's realm compare by shape only through JSON.
const plain = value => JSON.parse(JSON.stringify(value));
const nextFrames = target => target.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1800 }, locale: 'en-US', serviceWorkers: 'block' });
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource|serviceWorker/.test(m.text())) errors.push('console: ' + m.text()); });
    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const card = frame.locator('[data-tier-routing]');
    const theme = async v => {
      await page.locator(`#gmenu [data-theme-set="${v}"]`).dispatchEvent('click');
      await waitUntil(`settings iframe theme ${v}`, () => frame.locator('html').evaluate((el, want) => el.dataset.theme === want, v));
    };
    await theme('light');
    const { view, badge, setScope, drag, save, openExceptions, pickTier } = createTierRoutingHelpers(page, origin, frame, card, ws1ID, wt1ID);
    const nodeOf = (v, name) => v.nodes.find(n => n.name === name);
    const routeOf = (v, name, size) => nodeOf(v, name).routes.find(r => r.size === size);
    const traceOf = (v, name, size) => routeOf(v, name, size).trace;
    async function openSettings() {
      await frame.locator('[data-settings-section=tier_routing]').click();
      await card.locator('.node').first().waitFor();
      await waitUntil('tier routing card finishes loading', async () => {
        const state = await card.evaluate(el => ({
          skeleton: !!el.querySelector('.skel'),
          nodes: el.querySelectorAll('.node').length,
          dock: !!el.querySelector('.dock .dinfo'),
          frame: !!el.querySelector('.gscroll .frame')
        }));
        return (!state.skeleton && state.nodes > 0 && state.dock && state.frame) ? true : { ok: false, detail: JSON.stringify(state) };
      });
      await nextFrames(card);
    }
    async function openEditor(selector) {
      if (await modal.count()) await modal.locator('.bm-cancel-btn').click();
      const current = card.locator('[data-tier-inspector]');
      if (await current.count()) await current.locator('.close').click();
      await card.locator(selector).click();
    }
    const toast = () => card.locator('.toast.on');
    const dirtyOn = () => card.locator('.dock .dirty.on');

    const matrix = card.locator('[data-bundle-matrix=global]');
    const panel = card.locator('[data-tier-inspector]');
    const bundle = name => matrix.locator('[data-bundle="' + name + '"]');
    const matrixRow = name => matrix.locator('tbody tr:has([data-bundle="' + name + '"])');
    const modal = card.locator('dialog.bm-dialog[open]');
    const slot = size => modal.locator('[data-editor-row="' + size + '"]');
    const previewResponse = () => page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST');
    const waitPreview = async action => {
      const pending = previewResponse();
      await action();
      const res = await pending;
      assert.equal(res.status(), 200, await res.text());
      await nextFrames(card);
    };
    const apply = async () => {
      assert.equal(await modal.locator('.bm-apply-btn').isEnabled(), true, await modal.textContent());
      const preview = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST');
      await modal.locator('.bm-apply-btn').click();
      assert.equal((await preview).status(), 200);
      await modal.waitFor({ state: 'hidden' });
      await dirtyOn().waitFor();
      // The daemon preview replaces the matrix and its reference metadata.
      await card.locator('.dock .tr-save:enabled').waitFor();
    };
    async function holdDelete(button) {
      const box = await button.boundingBox();
      assert.ok(box, 'delete button is visible');
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      // Exercise the real 1500ms hold threshold in Chromium.
      await waitUntil('delete hold reaches ready state', async () => {
        const state = await button.evaluate(el => ({ state: el.getAttribute('data-hold-state'), ready: el.classList.contains('d-hold-ready') }));
        return (state.state === 'ready' && state.ready) ? true : { ok: false, detail: JSON.stringify(state) };
      });
      await page.mouse.up();
    }
    const closePanel = () => panel.locator('.close').click();
    async function captureComparison(name) {
      if (!shots) return;
      const dialog = page.locator('#workflow-settings');
      const height = await dialog.evaluate(el => {
        const previous = el.style.height;
        el.style.height = 'calc(100% - 32px)';
        return previous;
      });
      const scrollTop = await card.evaluate(el => el.closest('.scontent').scrollTop);
      try {
        await card.evaluate(el => el.scrollIntoView({ block: 'start' }));
        await card.screenshot({ path: shot(name) });
      } finally {
        await dialog.evaluate((el, previous) => { el.style.height = previous; }, height);
        await card.evaluate((el, previous) => { el.closest('.scontent').scrollTop = previous; }, scrollTop);
      }
    }
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [
      { harness: 'claude', available: true, models: [{ id: 'haiku' }, { id: 'claude-sonnet-4-6' }, { id: 'opus' },
        ...Array.from({ length: 12 }, (_, i) => ({ id: 'claude-extra-' + i }))], efforts: ['low', 'medium', 'high', 'max'] },
      { harness: 'codex', available: true, models: [{ id: 'gpt-5.6-luna' }, { id: 'openai-codex/gpt-5.6-luna', display_name: 'Codex: Luna Pro' }], efforts: ['low', 'medium', 'high'] },
      { harness: 'pi-rpc', available: true, models: [{ id: 'openai-codex/gpt-5.6-luna' }], efforts: ['low', 'medium', 'high'] },
      { harness: 'werk', available: true, models: [{ id: 'openrouter/openai/gpt-6-luna-pro' }], efforts: ['low', 'medium', 'high'] }
    ] } }));
    await openSettings();
    // Force horizontal overflow so this interaction remains deterministic on
    // wide Chromium runners, then exercise native scrollLeft panning and all
    // pointer cleanup paths.
    const gscroll = card.locator('.gscroll');
    const forceOverflow = () => gscroll.evaluate(el => {
      const frame = el.querySelector('.frame');
      frame.style.width = Math.max(el.clientWidth + 800, 2000) + 'px';
      el.scrollLeft = 0;
      return { clientWidth: el.clientWidth, scrollWidth: el.scrollWidth };
    });
    const overflow = await forceOverflow();
    assert.ok(overflow.scrollWidth > overflow.clientWidth, JSON.stringify(overflow));
    const panState = () => gscroll.evaluate(el => ({ scrollLeft: el.scrollLeft, panning: el.classList.contains('tr-gscroll-panning') }));
    const backgroundPoint = () => gscroll.evaluate(el => {
      const rect = el.getBoundingClientRect();
      const blocked = '.node, .brow, .term, .tchip, .port, .pin, .whit, .dlg, button, select, option, input, textarea, a, .insp, .colhd, .sublbl, [role="listbox"], [role="option"]';
      for (let y = rect.top + 12; y < rect.top + el.clientHeight - 8; y += 12) {
        for (let x = rect.left + 12; x < rect.left + el.clientWidth - 8; x += 24) {
          const target = document.elementFromPoint(x, y);
          if (target && target.closest('.gscroll') === el && !target.closest(blocked)) return { x, y };
        }
      }
      throw new Error('no pannable background point');
    });
    const dispatchPan = async (type, pointerId, x, y) => gscroll.dispatchEvent(type, { button: 0, pointerType: 'mouse', pointerId, clientX: x, clientY: y, bubbles: true });
    const blankX = 400, blankY = 400;
    const iframeBox = await page.locator('#workflow-settings[open] #workflow-settings-card > iframe').boundingBox();
    assert.ok(iframeBox, 'settings iframe is visible for real mouse coordinates');
    const realLocalPoint = await backgroundPoint();
    const realPoint = { x: iframeBox.x + realLocalPoint.x, y: iframeBox.y + realLocalPoint.y };
    await page.mouse.move(realPoint.x, realPoint.y);
    await page.mouse.down();
    await page.mouse.move(realPoint.x - 120, realPoint.y);
    assert.equal((await panState()).panning, true, 'real mouse background drag enters pan mode');
    assert.ok((await panState()).scrollLeft > 0, 'real mouse background drag updates native scrollLeft');
    await page.mouse.up();
    assert.equal((await panState()).panning, false, 'real mouse pointerup removes pan mode');
    for (const selector of ['.colhd', '.sublbl']) {
      const headingIndex = await card.evaluate((el, sel) => {
        const g = el.querySelector('.gscroll'), gr = g.getBoundingClientRect();
        const nodes = [...el.querySelectorAll(sel)];
        const index = nodes.findIndex(node => {
          const walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
          while (walker.nextNode()) if (walker.currentNode.textContent.trim()) return true;
          return false;
        });
        if (index < 0) return index;
        const node = nodes[index], walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
        let text;
        while (walker.nextNode()) if (walker.currentNode.textContent.trim()) { text = walker.currentNode; break; }
        const range = document.createRange();
        range.selectNodeContents(text);
        const r = range.getBoundingClientRect();
        g.scrollLeft = Math.max(0, Math.min(g.scrollWidth - g.clientWidth, g.scrollLeft + r.left - gr.left - 20));
        return index;
      }, selector);
      assert.ok(headingIndex >= 0, selector + ' has text for native selection');
      const heading = card.locator(selector).nth(headingIndex);
      const headingLocalBox = await heading.evaluate(el => {
        const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        let text;
        while (walker.nextNode()) {
          if (walker.currentNode.textContent.trim()) { text = walker.currentNode; break; }
        }
        if (!text) return null;
        const range = document.createRange();
        range.selectNodeContents(text);
        const r = range.getBoundingClientRect();
        return { x: r.x, y: r.y, width: r.width, height: r.height };
      });
      assert.ok(headingLocalBox, selector + ' is visible for native text selection');
      const headingBox = { x: iframeBox.x + headingLocalBox.x, y: iframeBox.y + headingLocalBox.y, width: headingLocalBox.width, height: headingLocalBox.height };
      const before = await panState();
      await page.mouse.move(headingBox.x + 1, headingBox.y + headingBox.height / 2);
      await page.mouse.down();
      await page.mouse.move(headingBox.x + headingBox.width - 1, headingBox.y + headingBox.height / 2, { steps: 8 });
      const draggingSelection = await heading.evaluate(() => window.getSelection().toString());
      await page.mouse.up();
      assert.equal((await panState()).scrollLeft, before.scrollLeft, selector + ' drag leaves scrollLeft unchanged');
      const selected = await heading.evaluate(el => ({
        text: window.getSelection().toString(),
        content: el.textContent
      }));
      assert.ok(draggingSelection.trim() || selected.text.trim(), selector + ' remains text-selectable');
      await heading.evaluate(() => window.getSelection().removeAllRanges());
    }
    await dispatchPan('pointerdown', 701, blankX, blankY);
    await dispatchPan('pointermove', 701, blankX - 120, blankY);
    assert.equal((await panState()).panning, true, 'background drag enters pan mode');
    assert.ok((await panState()).scrollLeft > 0, 'background drag updates native scrollLeft');
    await gscroll.evaluate(el => el.addEventListener('click', () => { el.dataset.panClickSeen = '1'; }));
    await dispatchPan('pointerup', 701, blankX - 120, blankY);
    assert.equal((await panState()).panning, false, 'pointerup removes pan mode');
    await gscroll.dispatchEvent('click', { bubbles: true });
    assert.equal(await gscroll.getAttribute('data-pan-click-seen'), null, 'a completed pan suppresses its trailing click');
    const assertCleanup = async (endType, pointerId) => {
      await dispatchPan('pointerdown', pointerId, blankX, blankY);
      await dispatchPan('pointermove', pointerId, blankX - 80, blankY);
      assert.equal((await panState()).panning, true, endType + ' starts from a background drag');
      await dispatchPan(endType, pointerId, blankX - 80, blankY);
      const after = await panState();
      assert.equal(after.panning, false, endType + ' removes pan mode');
      const stopped = after.scrollLeft;
      await dispatchPan('pointermove', pointerId, blankX - 140, blankY);
      assert.equal((await panState()).scrollLeft, stopped, endType + ' stops panning');
      const control = card.locator('.whit').first();
      await card.evaluate(el => el.addEventListener('click', () => { el.dataset.panControlClickSeen = '1'; }, { once: true }));
      await control.dispatchEvent('pointerdown', { button: 0, pointerType: 'mouse', pointerId: 730 + pointerId, clientX: 400, clientY: 400, bubbles: true });
      await control.dispatchEvent('click', { bubbles: true });
      assert.equal(await card.getAttribute('data-pan-control-click-seen'), '1', endType + ' preserves an immediate foreground click');
      await card.evaluate(el => el.removeAttribute('data-pan-control-click-seen'));
    };
    await assertCleanup('pointercancel', 702);
    await assertCleanup('lostpointercapture', 703);
    await openEditor('[data-node=review]');
    assert.ok((await forceOverflow()).scrollWidth > (await gscroll.evaluate(el => el.clientWidth)), 'foreground checks retain horizontal overflow');
    const noPanTarget = async (target, label) => {
      const before = await panState();
      await target.dispatchEvent('pointerdown', { button: 0, pointerType: 'mouse', pointerId: 710, clientX: 400, clientY: 400, bubbles: true });
      await target.dispatchEvent('pointermove', { button: 0, pointerType: 'mouse', pointerId: 710, clientX: 280, clientY: 400, bubbles: true });
      await target.dispatchEvent('pointerup', { button: 0, pointerType: 'mouse', pointerId: 710, clientX: 280, clientY: 400, bubbles: true });
      const after = await panState();
      assert.equal(after.panning, false, label + ' is not hijacked');
      assert.equal(after.scrollLeft, before.scrollLeft, label + ' leaves scrollLeft unchanged');
    };
    await noPanTarget(panel, 'floating inspector (.insp)');
    if (await panel.count()) await panel.locator('.close').click();
    await noPanTarget(card.locator('[data-node=review]'), 'foreground node drag');
    await noPanTarget(card.locator('.whit').first(), '.whit click');
    await setScope('project');
    await card.locator('[data-bare] select').first().waitFor();
    await forceOverflow();
    await noPanTarget(card.locator('[data-bare] select').first(), 'foreground select');
    await setScope('global');
    await openEditor('[data-node=review]');
    await forceOverflow();
    await dispatchPan('pointerdown', 720, blankX, blankY);
    await dispatchPan('pointerup', 720, blankX, blankY);
    await gscroll.dispatchEvent('click', { bubbles: true });
    assert.equal((await panState()).panning, false, 'sub-threshold background click does not enter pan mode');
    assert.equal(await panel.count(), 0, 'sub-threshold background click still closes the floating inspector');
    console.log('pan: native scrollLeft drag, pointerup/cancel/lost capture cleanup, foreground exclusions, click suppression');
    const visualTruncations = await checkVisualGraph({ page, frame, card, origin, view, theme, openSettings, openEditor, closePanel, captureComparison, shot, drag });
    const roleHelp = card.locator('.node.kind-role[data-single-source]').first();
    const roleTip = card.locator('.tr-tip');
    await roleHelp.hover();
    await roleTip.waitFor({state: 'visible'});
    const geometry = await roleHelp.evaluate(el => {
      const tip = el.closest('.tr-card').querySelector('.tr-tip');
      const r = el.getBoundingClientRect(), t = tip.getBoundingClientRect();
      return {left: t.left, anchorLeft: r.left, top: t.top, bottom: t.bottom,
        anchorTop: r.top, anchorBottom: r.bottom, tipWidth:t.width, vw:innerWidth, pointerEvents: getComputedStyle(tip).pointerEvents};
    });
    assert.ok(Math.abs(geometry.left - Math.max(8, Math.min(geometry.anchorLeft + 14, geometry.vw - geometry.tipWidth - 8))) < 1);
    assert.ok(Math.abs(geometry.top - geometry.anchorBottom - 6) < 1 ||
      Math.abs(geometry.anchorTop - geometry.bottom - 6) < 1);
    assert.equal(geometry.pointerEvents, 'none');
    const helpText = await roleTip.locator('.tt-desc').textContent();
    assert.ok(helpText.trim());
    assert.equal(await roleHelp.locator('[data-port]').first().evaluate(el => getComputedStyle(el).pointerEvents), 'none', 'single output tooth is not a hover target');
    await roleHelp.click();
    assert.equal(await roleTip.isVisible(), false);
    assert.equal(await card.locator('aside.insp .playbook-description').textContent(), helpText);
    assert.equal(await card.locator('aside.insp').evaluate(el => el.children[1].className), 'playbook-description');
    await closePanel();
    for (const name of ['caller', 'lead']) {
      assert.equal(await card.locator('[data-node="' + name + '"]').count(), 1);
      assert.equal(await matrix.locator('[data-bundle="' + name + '-bundle"]').count(), 1);
    }
    assert.deepEqual(await matrix.locator('thead th').allTextContents(), ['Bundle', 'S', 'M', 'L', 'XL', 'Refs', 'Action']);
    assert.match(await matrixRow('cost-saver').locator('.tag.caller-pill').textContent(), /caller/i);
    assert.equal(await matrixRow('opus-max').locator('td[colspan="4"]').count(), 1);
    assert.ok(await matrix.locator('.hb.sm[data-h]').count());
    for (const cls of ['.tag.bundle', '.tag.mine', '.tag.caller-pill']) assert.ok(await matrix.locator(cls).count(), cls);
    assert.match(await matrixRow('cost-saver').locator('.tag').allTextContents().then(xs => xs.join(' ')), /low|medium|high/);
    assert.equal(await frame.locator('.bm-chip, .bm-effort-pill').count(), 0);
    await bundle('cost-saver').click();
    await modal.waitFor();
    assert.deepEqual(await modal.locator('[data-editor-row]').evaluateAll(rows => rows.map(row => row.dataset.editorRow)), SIZES);
    assert.match(await slot('large').locator('.tag.caller-pill').textContent(), /caller/i);
    assert.ok(await modal.locator('.tag.bundle').count());
    assert.equal(await modal.locator('.tr-delete').isDisabled(), true);
    assert.match(await modal.locator('.bm-delete-reason').textContent(), /referenc|budget-review/i);
    assert.match(traceOf(await view('global'), 'budget-review', 'large'), /claude\.large \[caller_sink\]/);
    await modal.locator('.bm-cancel-btn').click();
    await bundle('opus-max').click();
    assert.equal(await slot('*').locator('.tr-bundle-model').inputValue(), 'opus');
    assert.equal(await modal.locator('.bm-single-preview').isVisible(), true);
    assert.ok(await modal.locator('.hb.sm[data-h]').count());
    assert.ok(await modal.locator('.tag.mine').count());
    assert.match(await modal.locator('.bm-single-preview .tag').allTextContents().then(xs => xs.join(' ')), /high/);
    await modal.locator('.bm-cancel-btn').click();
    await matrix.locator('.addb').click();
    const newHarness = slot('*').locator('.tr-bundle-harness');
    assert.equal(await newHarness.locator('option[value=pi-rpc]').count(), 1, 'New offers pi-rpc');
    assert.equal(await newHarness.locator('option[value=pi]').count(), 0, 'New excludes retired pi');
    await modal.locator('.bm-cancel-btn').click();

    // Capture clean seeded states before any bundle mutations.
    if (shots) {
      for (const mode of ['light', 'dark']) {
        await theme(mode);
        await matrix.screenshot({ path: shot('prod-matrix-' + mode + '.png'), animations: 'disabled' });
        await bundle('opus-max').click();
        await modal.waitFor();
        await page.locator('#workflow-settings').screenshot({ path: shot('prod-modal-single-' + mode + '.png'), animations: 'disabled' });
        await modal.locator('.bm-cancel-btn').click();
        await bundle('pi-fast-mix').click();
        await slot('small').locator('.bm-row-copy').click();
        await slot('medium').locator('.bm-row-paste:enabled').waitFor();
        await page.locator('#workflow-settings').screenshot({ path: shot('prod-modal-multi-copy-' + mode + '.png'), animations: 'disabled' });
        await modal.locator('.bm-cancel-btn').click();
      }
      await theme('light');
    }

    // Modal-local edits become one page draft on Apply, then real persisted
    // single/multi shapes survive Save and a full browser reload.
    await bundle('opus-max').click();
    await slot('*').locator('.tr-bundle-model').fill('claude-sonnet-4-6');
    await slot('*').locator('.tr-bundle-effort').selectOption('medium');
    assert.equal((await view('global')).stored.bundles['opus-max'].model, 'opus', 'typing stays modal-local');
    await apply();
    await save();
    const singleSaved = { harness: 'claude', model: 'claude-sonnet-4-6', effort: 'medium' };
    assert.deepEqual((await view('global')).stored.bundles['opus-max'], singleSaved);
    assert.equal((await view('global')).stored.bundles['opus-max'].slots, undefined);

    await bundle('cost-saver').click();
    await slot('small').locator('.tr-bundle-harness').selectOption('codex');
    const longModel = 'openai-codex/gpt-5.6-luna';
    await slot('small').locator('.tr-bundle-model').fill('openai-codex');
    const popup = modal.locator('.ws-model-pop[data-ready]');
    const longOption = popup.locator('.ws-model-option[role=option] .ws-model-secondary', { hasText: longModel });
    await longOption.waitFor();
    assert.ok(await popup.evaluate(el => el.getBoundingClientRect().width) >= 380, 'model popup is at least 380px wide');
    assert.equal(await longOption.evaluate(el => el.scrollWidth <= el.clientWidth + 1), true, 'long model ID is not truncated');
    assert.equal(await popup.locator('.ws-model-primary').textContent(), 'Codex: Luna Pro');
    if (shots) await page.screenshot({ path: shot('bundle-modal-multi-picker.png'), animations: 'disabled' });
    await longOption.click();
    await slot('small').locator('.tr-bundle-model:focus[aria-expanded=false]').waitFor();
    assert.equal(await popup.count(), 0);
    await slot('small').locator('.tr-bundle-effort').selectOption('high');
    await slot('medium').locator('.tr-bundle-effort').selectOption('low');
    assert.equal(await modal.locator('.bm-row-paste:enabled').count(), 0, 'Paste waits for a copied row');
    await slot('small').locator('.bm-row-copy').click();
    await slot('medium').locator('.bm-row-paste').click();
    assert.equal(await slot('medium').locator('.tr-bundle-model').inputValue(), longModel);
    assert.equal(await slot('medium').locator('.tr-bundle-effort').inputValue(), 'high');
    await slot('medium').locator('.tr-bundle-model').fill('gpt-5.6-luna');
    await slot('medium').locator('.tr-bundle-effort').selectOption('low');
    await slot('small').locator('.bm-drag-handle').press('ArrowDown');
    assert.equal(await slot('medium').locator('.bm-drag-handle').evaluate(el => el === document.activeElement), true, 'focus follows the moved row');
    assert.equal(await slot('small').locator('.tr-bundle-model').inputValue(), 'gpt-5.6-luna');
    assert.equal(await slot('medium').locator('.tr-bundle-model').inputValue(), longModel);
    await slot('medium').locator('.bm-drag-handle').press('ArrowUp');
    assert.equal(await slot('small').locator('.tr-bundle-model').inputValue(), longModel);
    for (const size of SIZES.slice(1)) await slot(size).locator('.bm-row-paste').click();
    for (const size of SIZES) {
      assert.equal(await slot(size).locator('.tr-bundle-model').inputValue(), longModel);
      assert.equal(await slot(size).locator('.tr-bundle-effort').inputValue(), 'high');
    }
    await slot('large').getByRole('button', { name: /Reset .* to caller/ }).click();
    assert.equal(await slot('large').locator('.tag.caller-pill').isVisible(), true);
    await slot('large').locator('.bm-row-paste').click();
    assert.equal(await slot('large').locator('.tr-bundle-model').inputValue(), longModel, 'a row pastes into an unset tier');
    await slot('large').getByRole('button', { name: /Reset .* to caller/ }).click();
    await slot('large').getByRole('button', { name: '+ Assign', exact: true }).click();
    await slot('large').locator('.tr-bundle-model').fill(longModel);
    await slot('large').locator('.tr-bundle-effort').selectOption('high');
    await apply();
    await save();
    const multiSaved = { slots: Object.fromEntries(SIZES.map(size => [size, { harness: 'codex', model: longModel, effort: 'high' }])) };
    assert.deepEqual((await view('global')).stored.bundles['cost-saver'], multiSaved);
    assert.equal((await view('global')).stored.bundles['cost-saver'].harness, undefined);
    assert.equal((await view('global')).stored.bundles['cost-saver'].model, undefined);
    await page.reload();
    await openSettings();
    assert.deepEqual((await view('global')).stored.bundles['opus-max'], singleSaved);
    assert.deepEqual((await view('global')).stored.bundles['cost-saver'], multiSaved);
    assert.equal(await frame.locator('.bm-chip, .bm-effort-pill').count(), 0);

    await bundle('opus-max').click();
    await modal.locator('.bm-clone-btn').click();
    assert.equal(await modal.locator('.bm-name-input').inputValue(), 'opus-max-copy');
    await apply();
    await bundle('opus-max-copy').waitFor();
    await bundle('opus-max-copy').click();
    assert.equal(await modal.locator('.tr-delete').isEnabled(), true);
    await holdDelete(modal.locator('.tr-delete'));
    await modal.waitFor({ state: 'hidden' });
    await bundle('opus-max-copy').waitFor({ state: 'detached' });
    // Delete removes the draft bundle, without silently saving other edits.
    assert.equal((await view('global')).stored.bundles['opus-max-copy'], undefined);
    assert.equal(await card.locator('.tr-discard').isDisabled(), true, 'adding then deleting a draft clone returns to saved state');
    console.log('bundles: exact single/multi save-reload shapes, copy/paste/move/clear/assign, long models, refused deletion and real hold deletion');

    // 1. Layout: the cards are one line each and nothing overflows sideways,
    // on desktop and a narrow viewport; retired pi stays hidden.
    const overflowCases = [];
    for (const [width, height] of [[1440, 1800], [820, 1400], [420, 1400]]) {
      await page.setViewportSize({ width, height });
      await nextFrames(card);
      const metrics = await card.evaluate(el => {
        const content = el.closest('.scontent') || document.documentElement;
        const heights = Array.from(el.querySelectorAll('.node')).map(n => Math.round(n.getBoundingClientRect().height));
        return {
          overflow: content.scrollWidth - content.clientWidth,
          docOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          cardOverflow: el.scrollWidth - el.clientWidth,
          max: Math.max(...heights), count: heights.length,
          offenders: Array.from(el.querySelectorAll('*')).filter(n => {
            if (n.closest('.gscroll, .bm-scroll')) return false;
            const box = n.getBoundingClientRect(), parent = el.getBoundingClientRect();
            return box.right > parent.right + 1 && getComputedStyle(n).position !== 'fixed';
          }).slice(0, 12).map(n => ({ cls:n.className, text:n.textContent.slice(0,80), right:n.getBoundingClientRect().right, cardRight:el.getBoundingClientRect().right }))

        };
      });
      assert.ok(metrics.count > 5, `nodes render: ${JSON.stringify(metrics)}`);
      assert.ok(metrics.max <= 44, `a one-line card is taller than 44px at ${width}: ${JSON.stringify(metrics)}`);
      if (metrics.overflow > 1 || metrics.docOverflow > 1 || metrics.cardOverflow > 1) overflowCases.push({ width, ...metrics });
    }
    await page.setViewportSize({ width: 1440, height: 1800 });
    await nextFrames(card);
    assert.equal(await card.locator('[data-id="h:pi"]').count(), 0, 'retired pi has no terminal');
    assert.equal(await card.locator('[data-tier-caller=pi]').count(), 0, 'retired pi is no caller');
    assert.equal(await card.locator('[data-tier-caller], [data-tier-lead]').count(), 0, 'simulation selectors are removed');
    assert.equal(await card.locator('[data-id="h:pi-rpc"]').count(), 1, 'pi-rpc always appears in the palette');
    assert.equal(await card.locator('[data-node=lead-explore].kind-user .dot').count(), 1, 'custom group uses its kind glyph');
    assert.equal(await card.locator('.node .tag.mine, .node .caller-pill, .node .bdg').count(), 0, 'resting nodes omit redundant text badges');
    assert.equal(await card.locator('[data-node=review] .tag.caller-pill').count(), 0, 'pointed group omits Caller pill');
    // A role's size rows follow "Inherit default (*)" and never offer "Caller (no pointer)".
    const followMode = card.locator('[data-tier-inspector] [data-exception=small] [data-mode=follow]');
    await openEditor('[data-node=ticket-reviewer-design]');
    await openExceptions();
    assert.equal(await followMode.getAttribute('title'), 'Inherit default (*)');
    const roleExcOpts = await (await pickTier('small')).locator('option').evaluateAll(os => os.map(o => ({ v: o.value, t: o.textContent })));
    assert.deepEqual(roleExcOpts[0], { v: '', t: 'Choose a target…' });
    assert.equal(roleExcOpts.some(o => o.v === 'none:' || /Caller \(no pointer\)/.test(o.t)), false, 'role per-size dropdown never offers Caller (no pointer)');
    // Empty custom group keeps Caller wording on its * and per-size slots + caller hint.
    await openEditor('[data-node=lead-explore]');
    await card.locator('[data-tier-inspector] .tr-caller-hint').waitFor();
    assert.match(await card.locator('[data-tier-inspector] .prow select').first().locator('option[value="caller:"]').textContent(), /Caller/);
    assert.equal(await card.locator('[data-tier-inspector] .prow select').first().locator('option[value="harness:pi-rpc"]').count(), 1, 'pi-rpc is offered in pointer-target dropdowns');
    assert.equal(await card.locator('[data-tier-inspector] .prow select').first().locator('option[value="harness:pi"]').count(), 0, 'retired pi is hidden from pointer-target dropdowns');
    await openExceptions();
    assert.equal(await followMode.getAttribute('title'), 'Caller (no pointer)');
    await card.locator('[data-tier-inspector] .close').click();
    if (overflowCases.length) console.log('layout overflow evidence: ' + JSON.stringify(overflowCases));
    console.log('layout: one-line cards at 1440/820/420, pi hidden');

    // 2. Scope model: global shows no bare card; project inherits and shows it.
    let v = await view('global');
    assert.equal(await badge(), null);
    assert.equal(await card.locator('[data-tier-bare]').count(), 0, 'bare is project-only');
    assert.equal(await card.locator('[data-tier-reset]').getAttribute('data-tier-reset'), 'global');
    assert.equal(await card.locator('.node').count(), v.nodes.length, 'one card per daemon node');
    await setScope('project');
    assert.equal(await badge(), null);
    assert.equal(await card.locator('[data-tier-bare]').count(), 1, 'project scope shows the bare card');
    assert.equal(await card.locator('[data-bare]').count(), 4, 'four bare rows');
    assert.match(await card.locator('[data-tier-scope-ident]').getAttribute('title'), /Project.*Global.*Package defaults/);
    assert.equal(await card.locator('[data-tier-reset=project]').isDisabled(), true, 'nothing to reset while inheriting');
    const pv = await view('project');
    assert.equal(pv.scope, 'project');
    assert.equal(pv.inherits, true);
    assert.equal((await view('global')).project_override, undefined, 'no shadow notice without a project value');
    await card.screenshot({ path: shot('project-inherit-light.png') });
    assert.equal(await matrix.locator('.addb').count(), 0);
    await bundle('cost-saver').click();
    await modal.waitFor();
    assert.equal(await modal.locator('input:enabled, select:enabled').count(), 0);
    assert.equal(await modal.locator('.bm-apply-btn, .bm-clone-btn, .tr-delete').count(), 0);
    await modal.locator('.bm-jump').click();
    await modal.locator('.bm-rename-trigger').waitFor();
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    assert.equal(await modal.locator('.bm-modal-title').textContent(), 'cost-saver');
    assert.equal(await slot('small').locator('.tr-bundle-model').isEnabled(), true);
    assert.equal(await badge(), null);
    await slot('small').locator('.tr-bundle-harness').selectOption('claude');
    const model = slot('small').locator('.tr-bundle-model');
    const options = popup.locator('.ws-model-option[role=option] .ws-model-primary');
    await model.fill('clson46');
    await options.first().waitFor();
    assert.deepEqual(await options.allTextContents(), ['claude-sonnet-4-6']);
    await model.press('ArrowDown');
    assert.equal(await model.getAttribute('aria-activedescendant'), await popup.getByRole('option').getAttribute('id'));
    await model.press('Enter');
    assert.equal(await popup.count(), 0);
    assert.equal(await model.evaluate(el => el === document.activeElement), true);
    await apply();
    await save();
    assert.equal((await view('global')).stored.bundles['cost-saver'].slots.small.model, 'claude-sonnet-4-6');
    await bundle('cost-saver').click();
    await slot('small').getByRole('button', { name: /Reset .* to caller/ }).click();
    assert.match(await slot('small').locator('.tag.caller-pill').textContent(), /caller/i);
    await modal.locator('.bm-cancel-btn').click();
    assert.equal(await dirtyOn().count(), 0, 'Cancel leaves page draft unchanged');
    await setScope('project');
    console.log('scope: global has no bare card; project inherits and shows it with the precedence tooltip');

    // 3. Silent copy-on-first-edit: one drag in the inheriting project
    // overrides it, undo returns to inheriting, and the second edit saves.
    const review = card.locator('[data-node=review]');
    await drag(review, card.locator('[data-drop="harness:claude:*"]'));
    assert.equal(await badge(), 'override', 'the first edit overrides silently');
    await dirtyOn().waitFor();
    await card.locator('.tr-undo').click();
    await waitUntil('undo returns project to inheriting', async () => {
      const state = await card.evaluate(el => ({ override: !!el.querySelector('[data-tier-attention="override"]'), dirty: !!el.querySelector('.dock .dirty.on') }));
      return (!state.override && !state.dirty) ? true : { ok: false, detail: JSON.stringify(state) };
    });
    assert.equal(await badge(), null, 'undo of the first edit returns to inheriting');
    assert.equal(await dirtyOn().count(), 0);
    await drag(review, card.locator('[data-drop="harness:claude:*"]'));
    assert.equal(await badge(), 'override');
    await save();
    assert.equal(await badge(), 'override');
    let proj = await view('project');
    assert.ok(!proj.inherits);
    assert.ok(proj.stored);
    assert.match(traceOf(proj, 'review', 'large'), /claude\.\*|claude\.large/);
    assert.match(traceOf(await view('global'), 'review', 'large'), /codex/, 'the global graph is untouched');
    console.log('copy-on-edit: silent override, undo, save wrote the project layer only');

    // 4. Bare rows: inline selector, drag a port onto a size chip, x reset.
    const row = size => card.locator(`[data-bare=${size}]`);
    await waitPreview(() => row('small').locator('select').selectOption('codex.medium'));
    await waitUntil('bare small row shows codex.medium', async () => (await row('small').locator('select').inputValue()) === 'codex.medium');
    await row('large').scrollIntoViewIfNeeded();
    assert.deepEqual(await row('large').locator('.port').evaluate(el => {
      const r = el.getBoundingClientRect(), hit = el.ownerDocument.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return [getComputedStyle(el).pointerEvents, !!(hit && hit.closest('.port'))];
    }), ['none', false], 'bare port stays a mounted anchor that never wins a hit test');
    await drag(row('large').locator('.bn'), card.locator('[data-drop="harness:codex:small"]'));
    await waitUntil('bare large row shows codex.small', async () => (await row('large').locator('select').inputValue()) === 'codex.small');
    assert.equal(await row('large').locator('select').inputValue(), 'codex.small', 'a port drag onto a size chip pins the bare size');
    assert.equal(await row('small').locator('select').inputValue(), 'codex.medium');
    await waitPreview(() => row('small').locator('button.x').click());
    await waitUntil('bare small row resets to caller default', async () => (await row('small').locator('select').inputValue()) === '');
    assert.equal(await row('small').locator('select').inputValue(), '', 'x resets a bare row to the caller default');
    await save();
    proj = await view('project');
    assert.deepEqual(proj.bare.filter(b => b.pointer).map(b => [b.size, b.pointer]), [['large', 'codex.small']]);
    await card.screenshot({ path: shot('project-bare-light.png') });
    console.log('bare: inline select, port drag onto a chip, x reset, saved');


    await checkDynamicRouting({ page, card, origin, view, row, drag, save, openEditor, panel, closePanel, openSettings, setScope, pickTier, ws1ID, wt1ID, shot });

    // 5. Staged reset to global: undoable, committed by Save.
    await waitPreview(() => card.locator('[data-tier-reset=project]').click());
    await waitUntil('project reset stages inheriting', async () => {
      const state = await card.evaluate(el => ({ override: !!el.querySelector('[data-tier-attention="override"]'), dirty: !!el.querySelector('.dock .dirty.on') }));
      return (!state.override && state.dirty) ? true : { ok: false, detail: JSON.stringify(state) };
    });
    assert.equal(await badge(), null, 'reset stages inheriting');
    assert.equal(await dirtyOn().count(), 1, 'the reset is an unsaved draft');
    assert.ok(!(await view('project')).inherits, 'nothing is written before Save');
    await card.locator('.tr-undo').click();
    await waitUntil('undo restores the project override', async () => (await badge()) === 'override');
    assert.equal(await badge(), 'override', 'undo restores the override');
    await waitPreview(() => card.locator('[data-tier-reset=project]').click());
    await waitUntil('project reset stages inheriting again', async () => (await badge()) === null && await dirtyOn().count() === 1);
    await save();
    assert.equal(await badge(), null);
    proj = await view('project');
    assert.ok(!proj.stored);
    assert.equal(proj.inherits, true);
    console.log('reset: staged, undone, then saved by unsetting the project layer');

    // 6. Global graph: card drops onto a harness card and a size chip, with
    // the cycle refusal and Esc cancellation.
    await setScope('global');
    await drag(card.locator('[data-node=explore]'), card.locator('[data-drop="harness:claude:*"]'));
    await drag(card.locator('[data-node=review]'), card.locator('[data-drop="harness:claude:medium"]'));
    assert.equal(await badge(), null);
    await dirtyOn().waitFor();
    await save();
    v = await view('global');
    assert.match(traceOf(v, 'explore', 'large'), /claude\.large/);
    assert.match(traceOf(v, 'review', 'large'), /claude\.medium/, 'a size chip pins the size');
    // Cycle: g1 onto g2, then g2 onto g1; reserved tier name refusal; initial target select.
    await openEditor('.tr-add-group');
    await card.locator('.grp-form input').fill('small');
    await card.locator('.grp-form input').press('Enter');
    await card.locator('.grp-form .grp-err').waitFor();
    assert.match(await card.locator('.grp-form .grp-err').textContent(), /reserved/i);
    await card.locator('.grp-form input').fill('grp-codex');
    await card.locator('.grp-form .grp-target').selectOption('codex.*');
    await waitPreview(() => card.locator('.grp-form input').press('Enter'));
    await card.locator('[data-node=grp-codex]').waitFor();
    assert.equal(await card.locator('[data-node=grp-codex] .tag.caller-pill').count(), 0);
    for (const name of ['grp-a', 'grp-b']) {
      await openEditor('.tr-add-group');
      await card.locator('.grp-form input').fill(name);
      await waitPreview(() => card.locator('.grp-form input').press('Enter'));
      await card.locator(`[data-node=${name}]`).waitFor();
    }
    await drag(card.locator('[data-node=grp-a]'), card.locator('[data-drop="node:grp-b"]'));
    await card.locator('.wire[data-source="n:grp-a"][data-target="n:grp-b"]').waitFor({ state: 'attached' });
    await drag(card.locator('[data-node=grp-b]'), card.locator('[data-drop="node:grp-a"]'));
    await toast().waitFor();
    assert.match(await toast().textContent(), /cycle/i, 'a cycle drop is refused with the reason');
    await waitUntil('cycle refusal shake animation clears', async () => {
      const shaking = await card.locator('.shake').count();
      return shaking === 0 ? true : { ok: false, detail: 'cycle refusal target is still shaking' };
    });
    // Esc cancels a drag in flight: nothing changes.
    const before = await card.locator('.dock .dirty .dinfo').textContent();
    await drag(card.locator('[data-node=grp-b]'), card.locator('[data-drop="harness:codex:*"]'), { cancel: true });
    await nextFrames(card);
    assert.equal(await card.locator('.dock .dirty .dinfo').textContent(), before, 'Esc cancels the drag');
    await card.locator('.tr-discard').click();
    await waitUntil('discard clears the drag draft', async () => (await dirtyOn().count()) === 0);
    console.log('drag: harness card and size chip drops, cycle refused with a toast, Esc cancels');

    // 6b. A save in one scope refreshes the other scope's inherited base: the
    // Project view reads the global graph saved above without a reload.
    await setScope('project');
    assert.equal(await badge(), null);
    await openEditor('[data-node=explore]');
    await card.locator('[data-tier-inspector] .tlines').waitFor();
    const inherited = await card.locator('[data-tier-inspector] .tlines').textContent();
    assert.match(inherited, /claude/, 'the project view inherits the global graph just saved');
    assert.doesNotMatch(inherited, /codex/, 'no stale pre-save base in the project view');
    assert.match(traceOf(await view('project'), 'explore', 'large'), /claude\.large/);
    await setScope('global');
    console.log('cross-scope: a global save shows in the inheriting project view at once');

    await checkFloatingInspectors({ page, frame, card, panel, slot, openEditor, openSettings, theme, shot });
    await checkPointerModes({ page, frame, card, panel, origin, view, save, setScope, openEditor, openSettings, openExceptions, pickTier, theme, shot });

    // 7b. Global reset restores packaged routes while keeping custom bundles:
    // preview, undo, save via set, and persistence after a full reload; project
    // inheritance stays untouched.
    await setScope('global');
    const beforeReset = plain((await view('global')).stored);
    assert.ok(beforeReset.nodes && Object.keys(beforeReset.nodes).length, 'seed has route overrides');
    const globalReset = card.locator('[data-tier-reset=global]');
    assert.equal(await globalReset.isDisabled(), false);
    assert.match(await globalReset.getAttribute('title'), /custom bundles/i);
    const previewReset = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST');
    await globalReset.click();
    assert.equal((await previewReset).status(), 200);
    await dirtyOn().waitFor();
    assert.equal(await badge(), null);
    await card.locator('.tr-undo').click();
    await dirtyOn().waitFor({ state: 'detached' });
    assert.equal(await dirtyOn().count(), 0, 'undo restores the saved routes');
    assert.deepEqual(plain((await view('global')).stored), beforeReset, 'undo wrote nothing');
    await globalReset.click();
    await dirtyOn().waitFor();
    const setReset = page.waitForResponse(r => /\/api\/config\/set$/.test(new URL(r.url()).pathname));
    const rereadReset = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing' && r.request().method() === 'GET');
    await card.locator('.dock .tr-save').click();
    const resetResponse = await setReset;
    assert.equal(resetResponse.status(), 200, await resetResponse.text());
    await rereadReset;
    await dirtyOn().waitFor({ state: 'detached' });
    const afterReset = plain((await view('global')).stored);
    assert.deepEqual(Object.keys(afterReset), ['bundles'], 'routes cleared, bundles kept');
    assert.deepEqual(afterReset.bundles, beforeReset.bundles, 'custom bundles retained exactly');
    assert.equal(await card.locator('[data-tier-reset=global]').isDisabled(), true, 'retained bundles alone disable reset');
    assert.match(await card.locator('[data-tier-reset=global]').getAttribute('title'), /already use the packaged defaults/i);
    await page.reload();
    await openSettings();
    const reloadedReset = plain((await view('global')).stored);
    assert.deepEqual(reloadedReset, afterReset, 'retained bundles persist after reload');
    assert.equal(await matrix.locator('[data-bundle="cost-saver"]').count(), 1, 'custom bundle remains in the matrix');
    await setScope('project');
    assert.equal(await badge(), null, 'project still inherits global routing');
    assert.equal(await card.locator('[data-tier-reset=project]').isDisabled(), true, 'nothing to reset while inheriting');
    const projectAfterReset = await view('project');
    assert.equal(projectAfterReset.inherits, true);
    assert.equal(projectAfterReset.stored, undefined, 'global reset creates no project override');
    await setScope('global');
    // Restore the pre-reset graph so the remaining cases keep their seed routes.
    const restoreReset = await page.request.post(origin + '/api/config/set', {
      headers: { Origin: origin },
      data: { scope: 'global', key: 'agent.tier_routing', selectors: {}, revision: (await view('global')).revision, value: beforeReset }
    });
    assert.equal(restoreReset.status(), 200, await restoreReset.text());
    await page.reload();
    await openSettings();
    assert.deepEqual(plain((await view('global')).stored), beforeReset, 'seed routes restored for later cases');
    console.log('reset: global clears routes, keeps custom bundles, previews, undoes, saves via set, persists after reload; project still inherits');

    // 8. Dark theme: both scopes render without console errors.
    await theme('dark');
    await nextFrames(card);
    await card.screenshot({ path: shot('inspector-floating-dark.png') });
    await setScope('project');
    await card.screenshot({ path: shot('project-dark.png') });
    await setScope('global');
    await theme('light');

    // 8b. Retired pi and the project override. A project value holding stored
    // pi routes loads; the editor never offers pi, keeps the labelled retired
    // option and terminal for what is stored, and a stale pi caller falls back.
    const projectWrite = async (path, value) => {
      const data = { scope: 'project', target: ws1ID, context: { worktree: wt1ID, session: '' }, key: 'agent.tier_routing', selectors: {}, revision: (await view('project')).revision };
      if (value !== undefined) data.value = value;
      const res = await page.request.post(origin + path, { headers: { Origin: origin }, data });
      assert.equal(res.status(), 200, await res.text());
    };
    // Simulate configuration written by an older release before Project
    // bundle creation was forbidden. Use the real backend for all UI saves.
    fs.mkdirSync(path.dirname(projectPath), { recursive: true });
    fs.writeFileSync(projectPath, JSON.stringify({ structured_overrides: { 'agent.tier_routing': {
      nodes: { review: { '*': 'pi.*' }, 'pi-user': { '*': 'pi-bundle' },
        'opus-max': { '*': 'claude.*' }, 'project-budget': { '*': 'cost-saver:*', medium: 'cost-saver:small' },
        dangling: { '*': 'missing-bundle:small' } },
      bundles: { 'pi-bundle': { harness: 'pi', model: 'pi-model' } }
    } } }));
    await page.evaluate(() => localStorage.setItem('ws.settings.tierCaller', 'pi'));
    await page.reload();
    await openSettings();
    assert.equal(await card.locator('[data-tier-caller=pi]').count(), 0, 'a stale pi caller is not offered');
    const shownCaller = (await view('project', 'pi')).harness;
    assert.notEqual(shownCaller, 'pi', 'the daemon resets a retired caller');
    assert.equal(await card.locator('[data-tier-caller], [data-tier-lead]').count(), 0, 'stale caller storage never restores simulation controls');
    assert.equal(await card.locator('[data-id="h:pi"]').count(), 0, 'global stores no pi route');
    await setScope('project');
    assert.equal(await badge(), 'override');
    assert.equal(await card.locator('[data-id="h:pi"] [data-tier-retired=pi]').count(), 1, 'the stored pi route keeps its retired terminal');
    assert.equal(await card.locator('[data-bundle-matrix=legacy] [data-bundle=pi-bundle]').count(), 1, 'the stored pi bundle loads');
    assert.match(await card.locator('[data-bundle-matrix=legacy]').textContent(), /legacy/i);
    assert.match(await matrixRow('opus-max').locator('.tr-warning').textContent(), /shadow/i);
    assert.match(await card.locator('[data-node=opus-max] .tr-warning').textContent(), /shadow/i);
    assert.equal(await card.locator('[data-node=dangling] .unavail-mark').count(), 1, 'dangling edge warning stays on the resting node');
    await openEditor('[data-node=dangling]');
    assert.match(await panel.locator('.tr-dangling select').first().getAttribute('title'), /missing-bundle/);
    await openEditor('[data-node=project-budget]');
    assert.equal(await panel.locator('[data-exception=medium] select').last().inputValue(), 'small');
    await openEditor('[data-bundle-matrix=legacy] [data-bundle=pi-bundle]');
    const bh = modal.locator('.tr-bundle-harness');
    await bh.waitFor();
    assert.equal(await bh.inputValue(), 'pi');
    assert.equal(await bh.isDisabled(), true);
    assert.match(await bh.locator('option[value=pi]').textContent(), /^pi \(.+\)$/);
    assert.equal(await modal.locator('.tr-delete').isDisabled(), true, 'pi-user reference prevents deletion');
    assert.match(await bh.locator('option[value=pi]').textContent(), /pi \(retired → werk\)/);
    assert.equal(await modal.locator('input:enabled, select:enabled, .bm-apply-btn, .bm-clone-btn').count(), 0);
    // A stored pi pointer keeps its labelled retired option; other nodes never get one.
    await openEditor('[data-node=review]');
    const primary = card.locator('[data-tier-inspector] .prow select').first();
    await primary.waitFor();
    assert.equal(await primary.inputValue(), 'harness:pi');
    assert.match(await primary.locator('option[value="harness:pi"]').textContent(), /^pi \(.+\)$/);
    const smallTier = await pickTier('small');
    await waitPreview(() => smallTier.selectOption('harness:claude'));
    await openEditor('[data-node=explore]');
    await card.locator('[data-tier-inspector] .prow select').first().waitFor();
    assert.equal(await card.locator('[data-tier-inspector] select option[value="harness:pi"]').count(), 0, 'pi is no target for a node that does not store it');
    await save();
    proj = await view('project');
    assert.deepEqual(plain(proj.stored.nodes.review), { '*': 'pi.*', small: 'claude.*' }, 'the pi pointer survives an edit and save');
    assert.deepEqual(plain(proj.stored.bundles['pi-bundle']), { harness: 'pi', model: 'pi-model' }, 'the legacy bundle survives a pointer save');
    assert.deepEqual(plain(proj.stored.nodes['pi-user']), { '*': 'pi-bundle' });
    assert.equal(await card.locator('[data-id="h:pi"] [data-tier-retired=pi]').count(), 1);
    // Rename is staged until Apply + Save. Global references are rewritten and the
    // loaded Project references remain visible as dangling pointers.
    await setScope('global');
    await openEditor('[data-bundle-matrix=global] [data-bundle=cost-saver]');
    const globalBeforeRename = await view('global');
    const concurrent = plain(globalBeforeRename.stored);
    concurrent.bundles['opus-max'].effort = 'high';
    const otherWrite = await page.request.post(origin + '/api/config/set', {
      headers: { Origin: origin },
      data: { scope: 'global', key: 'agent.tier_routing', selectors: {}, revision: globalBeforeRename.revision, value: concurrent }
    });
    assert.equal(otherWrite.status(), 200, await otherWrite.text());
    async function renameBudget() {
      await modal.locator('.bm-rename-trigger').click();
      await modal.locator('.bm-name-input').fill('budget-mix');
      assert.equal(await modal.locator('.bm-name-input').evaluate(el => el === document.activeElement), true, 'Apply is clicked directly from the focused rename input');
      await apply();
      await bundle('budget-mix').waitFor();
      assert.equal((await view('global')).stored.bundles['budget-mix'], undefined, 'Apply does not persist rename');
      const reply = page.waitForResponse(r => r.url().endsWith('/api/config/set') && r.request().method() === 'POST');
      await card.locator('.dock .tr-save').click();
      return reply;
    }
    const refused = await renameBudget();
    assert.equal(refused.status(), 409, await refused.text());
    assert.equal(refused.request().postDataJSON().revision, globalBeforeRename.revision);
    assert.deepEqual(refused.request().postDataJSON().bundle_rename, { from: 'cost-saver', to: 'budget-mix' });
    await card.locator('.note[role=alert]').waitFor();
    await dirtyOn().waitFor();
    assert.equal(await bundle('budget-mix').count(), 1, 'conflict keeps staged renamed draft');
    assert.equal((await view('global')).stored.bundles['opus-max'].effort, 'high');
    await card.locator('.tr-discard').click();
    await card.locator('.note[role=alert]').waitFor({ state: 'hidden' });
    assert.equal(await modal.count(), 0, 'Discard leaves no open bundle dialog');
    await bundle('cost-saver').waitFor();
    await openEditor('[data-bundle-matrix=global] [data-bundle=cost-saver]');
    const renamed = await renameBudget();
    assert.equal(renamed.status(), 200, await renamed.text());
    assert.equal((await view('global')).stored.bundles['opus-max'].effort, 'high');
    assert.equal((await renamed.json()).project_references_left.length, 2);
    await bundle('budget-mix').waitFor();
    assert.equal((await view('global')).stored.nodes['budget-review']['*'], 'budget-mix:*');
    assert.equal((await view('project')).stored.nodes['project-budget'].medium, 'cost-saver:small');
    // A new bundle never offers pi, even with stored pi routes around.
    await openEditor('.addb');
    const nh = modal.locator('.tr-bundle-harness');
    await nh.waitFor();
    assert.equal(await nh.locator('option[value=pi]').count(), 0, 'a new bundle does not offer pi');
    assert.equal(await nh.locator('option[value=pi-rpc]').count(), 1, 'a new bundle offers pi-rpc');
    assert.ok(await nh.locator('option').count() > 1);
    await openEditor('[data-node=explore]');
    console.log('pi: stale caller reset, no pi offered, stored pi route and bundle kept through edit and save');
    await setScope('project');
    await openEditor('[data-node=project-budget]');
    assert.equal(await panel.locator('.tr-dangling').count(), 2);

    // Remove the legacy bundle after its inbound pointer has been removed.
    await openEditor('[data-node=pi-user]');
    await panel.locator('.tr-delete').click();
    // The preview replaces the graph and its inbound reference metadata together.
    await card.locator('.node[data-node=pi-user]').waitFor({ state: 'detached' });
    await openEditor('[data-bundle-matrix=legacy] [data-bundle=pi-bundle]');
    assert.equal(await modal.locator('.tr-delete').isEnabled(), true);
    await holdDelete(modal.locator('.tr-delete'));
    await modal.waitFor({ state: 'hidden' });
    await save();
    assert.equal(await card.locator('[data-bundle-matrix=legacy]').count(), 0);
    console.log('Project legacy, shadow, dangling, and Global rename cases passed');

    // A stale Project revision names itself and keeps the draft.
    await setScope('global');
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 1, 'the global view notes the project override at once');
    assert.ok((await view('global')).project_override, 'the daemon reports the override');
    await setScope('project');
    // Another writer changes the project value behind the page's revision.
    const elsewhere = plain((await view('project')).stored);
    elsewhere.nodes['other-writer'] = { '*': 'claude.*' };
    await projectWrite('/api/config/set', elsewhere);
    await openEditor('[data-node=explore]');
    const mediumTier = await pickTier('medium');
    await waitPreview(() => mediumTier.selectOption('harness:codex'));
    const conflict = page.waitForResponse(r => /\/api\/config\/(set|reset)$/.test(new URL(r.url()).pathname));
    await card.locator('.dock .tr-save').click();
    assert.equal((await conflict).status(), 409, 'a stale revision is refused');
    await card.locator('[role=alert]').first().waitFor();
    const alertText = await card.locator('[role=alert]').first().textContent();
    assert.ok(alertText.trim() && !/^js\./.test(alertText.trim()), `the refusal reads as text: ${alertText}`);
    await dirtyOn().waitFor();
    await card.locator('.tr-discard').click();
    await waitUntil('discard after stale conflict reloads clean draft', async () => (await dirtyOn().count()) === 0);
    await waitPreview(() => card.locator('[data-tier-reset=project]').click());
    await waitUntil('project reset stages inheriting after conflict', async () => (await badge()) === null && await dirtyOn().count() === 1);
    await save();
    assert.equal(await badge(), null);
    await setScope('global');
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 0, 'resetting the project clears the global override note');
    assert.equal((await view('global')).project_override, undefined);
    await page.evaluate(() => localStorage.removeItem('ws.settings.tierCaller'));
    console.log('override: global notes the project value, stale revision refused with text, reset clears it');

    // 9. After a reload the drawn graph matches the daemon's.
    await page.reload();
    await openSettings();
    v = await view('global');
    assert.equal(await card.locator('.node').count(), v.nodes.length);


    // Ordinary caller/lead bundle names remain in the user namespace too.
    // Replace the empty nodes with bundles, then render and save an unrelated edit.
    const named = plain(v.stored);
    for (const name of ['caller', 'lead']) {
      assert.deepEqual(named.nodes[name], {});
      delete named.nodes[name];
      named.bundles[name] = {harness:'claude', model:'sonnet'};
    }
    const namedWrite = await page.request.post(origin + '/api/config/set', {
      headers:{Origin:origin}, data:{scope:'global',key:'agent.tier_routing',selectors:{},revision:v.revision,value:named}
    });
    assert.equal(namedWrite.status(), 200, await namedWrite.text());
    await page.reload();
    await openSettings();
    for (const name of ['caller', 'lead']) assert.equal(await matrix.locator('[data-bundle="' + name + '"]').count(), 1);
    await openEditor('[data-node=review]');
    const xlargeTier = await pickTier('xlarge');
    await waitPreview(() => xlargeTier.selectOption('lead:@lead'));
    await save();
    v = await view('global');
    for (const name of ['caller', 'lead']) assert.deepEqual(v.stored.bundles[name], {harness:'claude',model:'sonnet'});
    console.log('namespace: ordinary caller/lead nodes and bundles survive real saves');

    // 9a. The dirty save bar floats as a centered Material pill while the card
    // bottom stays below the .scontent fold, the 1px sentinel docks it flat
    // again with zero height jump (0-dH), and leaving the card carries it away.
    await page.setViewportSize({ width: 1440, height: 640 });
    await nextFrames(card);
    const dockBox = () => card.evaluate(el => {
      const dock = el.querySelector('.dock');
      const on = el.querySelector('.dirty.on');
      const sentinel = el.querySelector('.tr-dock-sentinel');
      const scontent = el.closest('.scontent');
      const r = n => { const b = n.getBoundingClientRect(); return { top: b.top, bottom: b.bottom, left: b.left, right: b.right, width: b.width, height: b.height }; };
      const sr = scontent.getBoundingClientRect(), ds = getComputedStyle(dock);
      return {
        float: dock.classList.contains('tr-dock-float'), position: ds.position, stickyBottom: ds.bottom,
        dockPointer: ds.pointerEvents, onPointer: on ? getComputedStyle(on).pointerEvents : null,
        dockBg: ds.backgroundColor, dockShadow: ds.boxShadow,
        card: r(el), scontent: { top: sr.top, bottom: sr.bottom, left: sr.left, right: sr.right, height: sr.height },
        sentinel: r(sentinel), dock: r(dock), on: on && r(on),
      };
    });
    const scrollToTop = () => frame.locator('.scontent').evaluate(el => { el.scrollTop = 0; });
    const scrollToBottom = () => frame.locator('.scontent').evaluate(el => { el.scrollTop = el.scrollHeight; });
    // Precondition: the tall graph card overflows the settings scrollport.
    let m = await dockBox();
    assert.ok(m.card.height > m.scontent.height, 'the tier card is taller than the scrollport: ' + JSON.stringify(m.card) + ' vs ' + m.scontent.height);
    // Clean: flat at the card bottom, never floating, even with the fold above it.
    assert.equal(m.float, false, 'a clean bar never floats');
    assert.equal(m.position, 'static');
    assert.equal(await card.locator('.dirty.on').count(), 0, 'the clean bar shows the saved state');
    assert.match(await card.locator('.dock .dinfo').textContent(), /Saved/);
    assert.equal(await card.locator('.dock .tr-save').isEnabled(), false, 'clean Save is disabled');
    assert.ok(Math.abs(m.dock.bottom - (m.card.bottom - 1)) <= 2, 'the clean dock rests flat at the card bottom: ' + JSON.stringify(m.dock) + ' vs ' + JSON.stringify(m.card));
    // Dirty: change the first node editor's pointer to dirty the bar.
    const nodeNames = await card.locator('.node[data-node]').evaluateAll(ns => ns.map(n => n.getAttribute('data-node')));
    let edited = false;
    for (const name of nodeNames) {
      await openEditor(`[data-node="${name}"]`);
      const sel = panel.locator('.prow select').first();
      if (!await sel.count()) continue;
      const cur = await sel.inputValue();
      const opts = await sel.locator('option').evaluateAll(os => os.map(o => o.value));
      const alt = opts.find(v => v && v !== cur);
      if (!alt) continue;
      await sel.selectOption(alt);
      edited = true;
      break;
    }
    assert.ok(edited, 'a graph editor pointer changed to dirty the bar');
    await dirtyOn().waitFor();
    await closePanel();
    await nextFrames(card);
    // Dirty + mid-section: the transparent wrapper sticks and the capsule floats.
    await scrollToTop();
    await waitUntil('dirty dock floats while its sentinel is below the fold', async () => {
      const state = await card.evaluate(el => ({ float: !!el.querySelector('.dock.tr-dock-float'), position: getComputedStyle(el.querySelector('.dock')).position }));
      return (state.float && state.position === 'sticky') ? true : { ok: false, detail: JSON.stringify(state) };
    });
    m = await dockBox();
    assert.equal(m.float, true, 'a dirty bar floats while the card bottom is below the fold');
    assert.equal(m.position, 'sticky');
    assert.equal(m.stickyBottom, '14px');
    assert.equal(m.dockPointer, 'none', 'the wrapper side margins stay click-through');
    assert.equal(m.onPointer, 'auto', 'the capsule takes pointer events');
    assert.equal(m.dockBg, 'rgba(0, 0, 0, 0)', 'the floating wrapper is transparent');
    assert.equal(m.dockShadow, 'none');
    assert.ok(m.on && m.on.width < m.card.width - 40, 'the pill is narrower than the card: ' + JSON.stringify(m.on) + ' vs ' + m.card.width);
    const centerX = (m.scontent.left + m.scontent.right) / 2;
    assert.ok(Math.abs((m.on.left + m.on.right) / 2 - centerX) <= 2, 'the pill floats centered in the scrollport');
    assert.ok(m.dock.bottom <= m.scontent.bottom + 1 && m.dock.bottom >= m.scontent.top, 'the floating bar stays inside the scrollport');
    assert.ok(m.sentinel.top >= m.scontent.bottom - 1, 'the sentinel is still below the fold while floating');
    // Clickability: the capsule hit-tests to itself, the wrapper margin does not.
    const hit = await card.evaluate(el => {
      const on = el.querySelector('.dirty.on'), dock = el.querySelector('.dock');
      const ob = on.getBoundingClientRect(), db = dock.getBoundingClientRect();
      const at = (x, y) => { const n = document.elementFromPoint(x, y); return { inOn: !!(n && n.closest('.dirty.on')), inDock: !!(n && n.closest('.dock')), tag: n ? n.tagName.toLowerCase() : null, cls: n ? String(n.className || '') : '' }; };
      return { capsule: at((ob.left + ob.right) / 2, ob.bottom - 4), margin: at(db.left + 6, (ob.top + ob.bottom) / 2) };
    });
    assert.equal(hit.capsule.inOn, true, 'the floating capsule hit-tests to itself: ' + JSON.stringify(hit));
    assert.equal(hit.margin.inDock, false, 'the wrapper side margin is click-through');
    const floatPillHeight = m.on.height, floatDockHeight = m.dock.height;
    // Dirty + sentinel visible: the bar docks flat in its natural bottom slot.
    await scrollToBottom();
    await waitUntil('dirty dock docks flat once its sentinel is visible', async () => {
      const state = await card.evaluate(el => ({ float: !!el.querySelector('.dock.tr-dock-float'), position: getComputedStyle(el.querySelector('.dock')).position }));
      return (!state.float && state.position === 'static') ? true : { ok: false, detail: JSON.stringify(state) };
    });
    m = await dockBox();
    assert.equal(m.float, false, 'the visible sentinel docks the bar flat');
    assert.equal(m.position, 'static');
    assert.ok(m.sentinel.top < m.scontent.bottom && m.sentinel.bottom > m.scontent.top, 'the sentinel is visible when docked');
    assert.ok(Math.abs(m.dock.bottom - (m.card.bottom - 1)) <= 2, 'the dirty bar docks flat at the card bottom');
    assert.ok(Math.abs(m.on.height - floatPillHeight) <= 1, '0-dH: the capsule height is identical floating and docked (' + floatPillHeight + ' vs ' + m.on.height + ')');
    assert.ok(Math.abs(m.dock.height - floatDockHeight) <= 1, '0-dH: the dock height is identical floating and docked');
    assert.equal(m.onPointer, 'auto', 'the docked capsule stays clickable');
    // Leaving the card: max scroll carries the bar out of view with .tr-card.
    if (m.card.bottom <= m.scontent.top + 1) {
      assert.ok(m.dock.bottom <= m.scontent.top + 1, 'the bar scrolls out of view with the card');
      console.log('sticky bar: the card scrolled fully out and the bar left with it');
    } else {
      assert.ok(Math.abs(m.dock.bottom - (m.card.bottom - 1)) <= 2, 'the bar never leaves the card bounds at max scroll');
      console.log('sticky bar: card is the section tail; the bar stays bound to its bottom');
    }
    // Discard the draft so the section stays clean for what follows.
    await card.locator('.tr-discard').click();
    await waitUntil('discard restores the clean docked bar', async () => {
      const state = await card.evaluate(el => ({ dirty: !!el.querySelector('.dirty.on'), float: !!el.querySelector('.dock.tr-dock-float'), saveDisabled: !!el.querySelector('.dock .tr-save:disabled') }));
      return (!state.dirty && !state.float && state.saveDisabled) ? true : { ok: false, detail: JSON.stringify(state) };
    });
    assert.equal(await card.locator('.dirty.on').count(), 0, 'discard restores the clean docked bar');
    assert.equal((await dockBox()).float, false, 'the cleaned bar never floats');
    await page.setViewportSize({ width: 1440, height: 1800 });
    await nextFrames(card);
    console.log('sticky bar: clean docked, dirty floating pill, sentinel docking 0-dH, card-bounds exit');

    // 9b. Builtin read-only view exposes + Group and jumps into Global group creation.
    await frame.locator('[data-settings-precedence] [data-settings-scope=builtin]').click();
    await card.locator('.tr-add-group-ro').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('[data-tier-open-scope=global]').count(), 1);
    await openEditor('.tr-add-group-ro');
    await card.locator('.grp-form input').waitFor();
    await card.locator('.node').first().waitFor();
    await card.locator('.grp-form button', { hasText: 'Cancel' }).click();

    // 10. The new-session picker offers the saved bundles.
    await page.unroute('**/support/choices');
    const tiers = v.bundles.flatMap(b => b.slots
      ? SIZES.filter(size => b.slots[size]).map(size => ({ name: b.name + ':' + size, ...b.slots[size] }))
      : [{ name: b.name, ...b.route }]);
    const MODES = ['auto', 'default', 'acceptEdits', 'plan'];
    const choices = {
      harnesses: [
        { harness: 'claude', lead: true, available: true, models: [{ id: 'claude-opus-4-6' }, { id: 'sonnet-4.6' }], efforts: ['low', 'medium', 'high', 'max'], permission_modes: MODES, permission_levels: ['read-only', 'workdir-write', 'full'] },
        { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5.5' }, { id: 'gpt-5.5-mini' }], efforts: ['low', 'medium', 'high'], permission_modes: ['read-only', 'workspace-write'], permission_levels: ['read-only', 'workdir-write', 'full'] }
      ],
      last: {},
      tiers
    };
    const posts = [];
    await page.route('**/support/choices', route => route.fulfill({ json: choices, headers: { 'Cache-Control': 'no-store' } }));
    await page.route('**/agents/leads**', route => {
      posts.push({ path: new URL(route.request().url()).pathname, body: route.request().postDataJSON() });
      return route.fulfill({ status: 500, body: 'fixture: not starting a session' });
    });
    await page.goto(origin + '/');
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
    }
    await page.locator('#rail .rnew').first().click();
    const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator('.pmsec') });
    await pop.waitFor();
    const picker = pop.locator('[data-tier-picker]');
    await picker.waitFor();
    await waitUntil('tier picker is ready', () => picker.evaluate(el => !el.disabled && el.getBoundingClientRect().width > 0));
    await nextFrames(pop);
    await picker.click();
    const names = ['', ...tiers.map(t => t.name)];
    assert.deepEqual(await pop.locator('.ns-tier .ns-cb-list li[role="option"]').evaluateAll(os => os.map(o => o.getAttribute('data-val'))), names);
    await page.keyboard.press('Escape');
    const pick = tiers.find(t => t.name === 'deep-design');
    await picker.click();
    await pop.locator(`.ns-tier .ns-cb-list li[data-val="${pick.name}"]`).dispatchEvent('mousedown');
    assert.equal(await pop.locator('[data-harness=claude]').getAttribute('aria-checked'), 'true');
    assert.equal(await pop.locator('[data-model-input]').inputValue(), pick.model);
    await pop.locator('.ns-cta.go').click();
    await waitUntil('new-session launch request is captured', () => posts.length === 1 ? true : { ok: false, detail: JSON.stringify(posts) });
    assert.equal(posts.length, 1, JSON.stringify(posts));
    assert.equal(posts[0].body.model, pick.model);
    assert.equal(posts[0].body.tier_bundle, pick.name);
    assert.equal('tier' in posts[0].body, false, 'the launch carries concrete fields, no tier token');
    assert.equal('tier_resolution' in posts[0].body, false, 'resolution stays out of the launch payload');
    console.log('picker: saved bundles fill harness/model/effort; launch stays concrete');

    assert.deepEqual(overflowCases, [], 'horizontal overflow stays in graph scroller');
    assert.deepEqual(errors, []);
    console.log('acceptance: all bundle/modal/matrix, graph interactions, picker, overflow and console checks passed');
    assert.deepEqual(visualTruncations, [], 'zero truncated names in every width and theme');
    console.log('tier routing UI cases passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
