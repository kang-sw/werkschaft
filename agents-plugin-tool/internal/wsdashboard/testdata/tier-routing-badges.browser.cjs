// Run by TestTierRoutingBadgesBrowser against the production settings backend:
// the Global bundle modal's badge editor stages a custom 2-character badge,
// the page Save persists it through /api/config/set, and the canonical span.hb
// carriers (modal preview, Global matrix, Project matrix, lead tier picker)
// paint it with the CSS ::before text, a contrast-safe foreground, and the
// bundle title. Rename moves it; delete drops it.
// argv: <login link> <shots dir|""> <ws1ID> <wt1ID>
const assert = require('node:assert/strict');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { createTierRoutingHelpers } = require('./tier-routing-browser-helpers.cjs');
const [login, shots, ws1ID, wt1ID] = process.argv.slice(2);
const shot = name => shots ? path.join(shots, name) : undefined;
const plain = value => JSON.parse(JSON.stringify(value));

// carrier reads what Chromium renders for a span.hb: attributes, the ::before
// text, the inset ring/box-shadow, and the WCAG contrast of the computed foreground on the background.
async function carrier(locator) {
  return locator.evaluate(el => {
    const rgb = s => (s.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
    const lin = c => { c /= 255; return c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
    const lum = ([r, g, b]) => 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
    const cs = getComputedStyle(el), before = getComputedStyle(el, '::before');
    const l1 = lum(rgb(cs.backgroundColor)), l2 = lum(rgb(cs.color));
    return {
      cls: el.className, h: el.getAttribute('data-h'), text: el.getAttribute('data-hb-text'),
      hbBg: el.getAttribute('data-hb-bg'),
      inlineBg: el.style.getPropertyValue('--hb-bg').trim(),
      inlineFg: el.style.getPropertyValue('--hb-fg').trim(),
      bundle: el.getAttribute('data-tier-bundle'), tier: el.getAttribute('data-tier-bundle-tier'),
      title: el.getAttribute('title'), aria: el.getAttribute('aria-label'),
      content: before.content, bg: cs.backgroundColor, fg: cs.color,
      boxShadow: cs.boxShadow, opacity: cs.opacity,
      contrast: (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05),
      width: el.getBoundingClientRect().width
    };
  });
}
async function probeNative(scope, h) {
  return scope.evaluate((el, harness) => {
    const doc = el.ownerDocument || el;
    const probe = doc.createElement('span');
    probe.className = 'hb sm';
    probe.dataset.h = harness;
    el.appendChild(probe);
    const cs = getComputedStyle(probe), before = getComputedStyle(probe, '::before');
    const res = {
      content: before.content, bg: cs.backgroundColor, fg: cs.color,
      boxShadow: cs.boxShadow, opacity: cs.opacity
    };
    probe.remove();
    return res;
  }, h);
}
function assertBadge(c, { h, slug, tier = null, text = null, bg = null, fg = null, content = null, native = null, displayHarness = h }, label) {
  assert.ok(c.cls.split(/\s+/).includes('hb'), label + ': canonical span.hb ' + c.cls);
  assert.equal(c.h, h, label + ': data-h keeps the actual harness');
  assert.equal(c.text, text, label + ': data-hb-text');
  assert.equal(c.bundle, slug, label + ': data-tier-bundle');
  assert.equal(c.tier, tier, label + ': data-tier-bundle-tier');
  if (text !== null) {
    assert.equal(c.content, JSON.stringify(text), label + ': ::before renders the badge text');
  } else if (content !== null || native) {
    assert.equal(c.content, content || native.content, label + ': ::before renders the native glyph');
  }
  if (bg !== null) {
    assert.equal(c.hbBg, '1', label + ': data-hb-bg');
    assert.equal(c.bg, bg, label + ': background');
    assert.equal(c.fg, fg, label + ': foreground');
    assert.ok(c.contrast >= 4.5, label + ': contrast ' + c.contrast);
    assert.equal(c.boxShadow, 'none', label + ': custom bg clears box-shadow');
    assert.equal(c.opacity, '1', label + ': custom bg sets opacity 1');
  } else {
    assert.equal(c.hbBg, null, label + ': no data-hb-bg');
    assert.equal(c.inlineBg, '', label + ': no --hb-bg');
    assert.equal(c.inlineFg, '', label + ': no --hb-fg');
    if (native) {
      assert.equal(c.bg, native.bg, label + ': native background');
      assert.equal(c.fg, native.fg, label + ': native foreground');
      assert.equal(c.boxShadow, native.boxShadow, label + ': native box-shadow');
      assert.equal(c.opacity, native.opacity, label + ': native opacity');
    }
  }
  assert.equal(c.title, slug + ' bundle · runs on ' + displayHarness, label + ': title');
  assert.ok(c.width > 0, label + ': visible');
}
function assertDefault(c, h, label, native = null) {
  assert.equal(c.h, h, label + ': data-h');
  assert.equal(c.text, null, label + ': no custom text');
  assert.equal(c.hbBg, null, label + ': no data-hb-bg');
  assert.equal(c.inlineBg, '', label + ': no --hb-bg');
  assert.equal(c.inlineFg, '', label + ': no --hb-fg');
  assert.equal(c.bundle, null, label + ': no bundle marker');
  assert.equal(c.tier, null, label + ': no tier marker');
  if (native) {
    assert.equal(c.content, native.content, label + ': native glyph');
    assert.equal(c.bg, native.bg, label + ': native background');
    assert.equal(c.fg, native.fg, label + ': native foreground');
    assert.equal(c.boxShadow, native.boxShadow, label + ': native box-shadow');
    assert.equal(c.opacity, native.opacity, label + ': native opacity');
  } else {
    assert.notEqual(c.content, '"OM"', label + ': default glyph');
  }
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1800 }, locale: 'en-US', serviceWorkers: 'block' });
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    // This suite checks the flat baseline, including suppression of native insets.
    await page.addInitScript(() => localStorage.setItem('ws_dashboard_hb_style', 's0'));
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource|serviceWorker/.test(m.text())) errors.push('console: ' + m.text()); });
    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const settingsURL = page.url();
    const theme = v => page.locator(`#gmenu [data-theme-set="${v}"]`).dispatchEvent('click');
    await theme('light');
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const card = frame.locator('[data-tier-routing]');
    const { view, setScope, save } = createTierRoutingHelpers(page, origin, frame, card, ws1ID, wt1ID);
    const matrix = card.locator('[data-bundle-matrix=global]');
    const modal = card.locator('dialog.bm-dialog[open]');
    const editor = modal.locator('.bm-badge');
    const preview = editor.locator('.bm-badge-preview');
    const rowBadge = name => matrix.locator('tbody tr:has([data-bundle="' + name + '"]) .hb').first();
    const choices = { harnesses: [
      { harness: 'claude', available: true, models: [{ id: 'haiku' }, { id: 'opus' }], efforts: ['low', 'medium', 'high', 'max'] },
      { harness: 'codex', available: true, models: [{ id: 'gpt-5.6-luna' }], efforts: ['low', 'medium', 'high'] }
    ] };
    await page.route('**/support/choices', route => route.fulfill({ json: choices }));
    async function openSettings() {
      await frame.locator('[data-settings-section=tier_routing]').click();
      await card.locator('.node').first().waitFor();
    }
    async function openBundle(name) {
      await matrix.locator('[data-bundle="' + name + '"]').click();
      await modal.waitFor();
    }
    async function apply() {
      const button = modal.locator('.bm-apply-btn');
      assert.equal(await button.isEnabled(), true, await modal.textContent());
      const previewPost = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST');
      await button.click();
      assert.equal((await previewPost).status(), 200);
      await modal.waitFor({ state: 'hidden' });
      await card.locator('.dock .tr-save:enabled').waitFor();
    }
    async function holdDelete(button) {
      const box = await button.boundingBox();
      assert.ok(box, 'delete button is visible');
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      await button.and(modal.locator('[data-hold-state="ready"]')).waitFor();
      await page.mouse.up();
    }
    const BLUE = { bg: 'rgb(36, 87, 197)', fg: 'rgb(255, 255, 255)' };
    const SUN = { bg: 'rgb(244, 208, 63)', fg: 'rgb(0, 0, 0)' };

    await openSettings();
    await setScope('global');
    assert.deepEqual(plain((await view('global')).badges || {}), {}, 'no badge seeded');
    assertDefault(await carrier(rowBadge('opus-max')), 'claude', 'matrix before');

    // 1. Text + preset, then a custom hex; inline validation blocks Apply.
    await openBundle('opus-max');
    await editor.waitFor();
    assert.equal(await editor.locator('.bm-badge-swatch').count(), 8);
    assert.equal(await editor.locator('.bm-badge-reset').isDisabled(), true);
    await editor.locator('.bm-badge-text').fill('O');
    assert.equal(await modal.locator('.bm-apply-btn').isDisabled(), true, 'one character is refused');
    assert.match(await editor.locator('.bm-badge-err').textContent(), /exactly 2 letters or digits/);
    await editor.locator('.bm-badge-text').fill('OM');
    assert.equal(await editor.locator('.bm-badge-err').isHidden(), true);
    await editor.locator('.bm-badge-swatch[data-color="#2457c5"]').click();
    assert.equal(await editor.locator('.bm-badge-swatch[data-color="#2457c5"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await editor.locator('.bm-badge-hex').inputValue(), '#2457c5');
    assert.equal(await editor.locator('.bm-badge-picker').inputValue(), '#2457c5');
    assertBadge(await carrier(preview), { h: 'claude', slug: 'opus-max', text: 'OM', ...BLUE }, 'preview preset');
    await editor.locator('.bm-badge-hex').fill('#f4d0');
    assert.equal(await modal.locator('.bm-apply-btn').isDisabled(), true, 'partial hex is refused');
    assert.match(await editor.locator('.bm-badge-err').textContent(), /#RRGGBB/);
    await editor.locator('.bm-badge-hex').fill('F4D03F');
    assert.equal(await editor.locator('.bm-badge-picker').inputValue(), '#f4d03f', 'bare hex syncs the native picker');
    assert.equal(await editor.locator('.bm-badge-swatch[aria-pressed="true"]').count(), 0);
    assertBadge(await carrier(preview), { h: 'claude', slug: 'opus-max', text: 'OM', ...SUN }, 'preview custom hex');
    // Compact row: the 2-character and hex fields keep their own widths.
    const widths = await editor.evaluate(el => ['.bm-badge-text', '.bm-badge-hex', '.bm-badge-row'].map(s => el.querySelector(s).getBoundingClientRect()));
    assert.ok(widths[0].width <= 48 && widths[1].width <= 90, 'compact fields ' + JSON.stringify(widths));
    assert.ok(widths[2].height <= 32, 'one row at 1440px ' + JSON.stringify(widths[2]));
    const singleHb = modal.locator('.bm-single-preview .hb').first();
    if (await singleHb.count()) assertBadge(await carrier(singleHb), { h: 'claude', slug: 'opus-max', text: 'OM', ...SUN }, 'modal summary');
    if (shots) {
      for (const mode of ['light', 'dark']) {
        await theme(mode);
        await frame.locator('html[data-theme="' + mode + '"]').waitFor();
        assertBadge(await carrier(preview), { h: 'claude', slug: 'opus-max', text: 'OM', ...SUN }, 'preview ' + mode);
        await page.locator('#workflow-settings').screenshot({ path: shot('badge-modal-' + mode + '.png'), animations: 'disabled' });
        await editor.screenshot({ path: shot('badge-editor-' + mode + '.png'), animations: 'disabled' });
      }
      await theme('light');
    }
    assert.deepEqual(plain((await view('global')).badges || {}), {}, 'nothing persists before Save');
    await apply();
    assertBadge(await carrier(rowBadge('opus-max')), { h: 'claude', slug: 'opus-max', text: 'OM', ...SUN }, 'matrix staged');
    assert.deepEqual(plain((await view('global')).badges || {}), {}, 'Apply stages into the page draft only');
    await save();
    assert.deepEqual(plain((await view('global')).badges), { 'opus-max': { text: 'OM', color: '#f4d03f' } });
    console.log('badge: text, preset and custom hex staged, previewed and saved');

    // 2. Reload proves the stored badge paints the matrix and seeds the editor.
    await page.goto(settingsURL);
    await theme('light');
    await openSettings();
    await setScope('global');
    assertBadge(await carrier(rowBadge('opus-max')), { h: 'claude', slug: 'opus-max', text: 'OM', ...SUN }, 'matrix after reload');
    if (shots) await matrix.screenshot({ path: shot('badge-matrix-light.png'), animations: 'disabled' });
    // A native <option> cannot hold a span: the reference select carries one beside it.
    await card.locator('[data-node=explore]').click();
    const refSelect = card.locator('[data-tier-inspector] .prow select').first();
    // The preview replaces the inspector after the outgoing badge already becomes visible.
    const oldSelect = await refSelect.elementHandle();
    await refSelect.selectOption('bundle:opus-max');
    await oldSelect.waitForElementState('hidden');
    const refBadge = card.locator('[data-tier-inspector] .prow .tr-ref-badge').first();
    await refBadge.waitFor();
    assertBadge(await carrier(refBadge), { h: 'claude', slug: 'opus-max', text: 'OM', ...SUN }, 'inspector reference select');
    if (shots) await card.locator('[data-tier-inspector]').screenshot({ path: shot('badge-ref-select-light.png'), animations: 'disabled' });
    await card.locator('[data-tier-inspector] .close').click();
    await card.locator('[data-tier-inspector]').waitFor({ state: 'detached' });
    await card.locator('.tr-discard').click();
    await openBundle('opus-max');
    assert.equal(await editor.locator('.bm-badge-text').inputValue(), 'OM');
    assert.equal(await editor.locator('.bm-badge-hex').inputValue(), '#f4d03f');

    // 3. Rename moves the badge with the bundle.
    await modal.locator('.bm-rename-trigger').click();
    await modal.locator('.bm-name-input').fill('opus-top');
    assertBadge(await carrier(preview), { h: 'claude', slug: 'opus-top', text: 'OM', ...SUN }, 'preview renamed');
    await apply();
    assertBadge(await carrier(rowBadge('opus-top')), { h: 'claude', slug: 'opus-top', text: 'OM', ...SUN }, 'matrix renamed');
    await save();
    assert.deepEqual(plain((await view('global')).badges), { 'opus-top': { text: 'OM', color: '#f4d03f' } });
    console.log('badge: rename moves the badge');

    // 4. Project scope: no editor, Global badge by flat slug.
    await setScope('project');
    assertBadge(await carrier(rowBadge('opus-top')), { h: 'claude', slug: 'opus-top', text: 'OM', ...SUN }, 'project matrix');
    await openBundle('opus-top');
    assert.equal(await editor.count(), 0, 'project modal shows no badge editor');
    if (shots) await page.locator('#workflow-settings').screenshot({ path: shot('badge-project-modal-light.png'), animations: 'disabled' });
    await modal.locator('.bm-cancel-btn').click();
    await setScope('global');
    console.log('badge: project scope shows the Global badge without an editor');

    // 4b. Multi-tier per-slot badge editor on cost-saver: mode/picker without text input, custom + harness + inherit preview, no overflow, then Cancel.
    const GREEN = { bg: 'rgb(29, 115, 72)', fg: 'rgb(255, 255, 255)' };
    const RED = { bg: 'rgb(192, 38, 45)', fg: 'rgb(255, 255, 255)' };
    const native = {
      claude: await probeNative(card, 'claude'),
      codex: await probeNative(card, 'codex'),
      agy: await probeNative(card, 'agy'),
      'pi-rpc': await probeNative(card, 'pi-rpc'),
      werk: await probeNative(card, 'werk')
    };
    assert.equal(native.claude.content, '"Cl"');
    assert.equal(native.codex.content, '"Co"');
    assert.equal(native.agy.content, '"Ag"');
    assert.equal(native['pi-rpc'].content, '"Pi"');
    assert.match(native['pi-rpc'].boxShadow, /rgb\(90, 90, 90\).*inset/);

    async function assertModalNoOverflow() {
      const issues = await modal.evaluate(dlg => {
        const dlgRect = dlg.getBoundingClientRect();
        const scroller = dlg.querySelector('.bm-edit-scroll');
        const out = [];
        if (dlg.scrollWidth > dlg.clientWidth + 1) out.push('dialog scrollWidth ' + dlg.scrollWidth + ' > ' + dlg.clientWidth);
        if (scroller && scroller.scrollWidth > scroller.clientWidth + 1) out.push('scroller scrollWidth ' + scroller.scrollWidth + ' > ' + scroller.clientWidth);
        dlg.querySelectorAll('.bm-grid-row').forEach(row => {
          const name = row.dataset.editorRow, rr = row.getBoundingClientRect();
          if (rr.right > dlgRect.right + 1 || rr.left < dlgRect.left - 1) out.push(name + ' row outside dialog');
          if (row.scrollWidth > row.clientWidth + 1) out.push(name + ' row scrollWidth ' + row.scrollWidth + ' > ' + row.clientWidth);
          // One line: every cell crosses the row's vertical middle and none overlaps the next.
          const mid = (rr.top + rr.bottom) / 2, cells = Array.from(row.children).map(c => c.getBoundingClientRect());
          cells.forEach((c, i) => {
            if (c.top > mid || c.bottom < mid) out.push(name + ' cell ' + i + ' is off the row line');
            if (i && c.left < cells[i - 1].right - 1) out.push(name + ' cell ' + i + ' overlaps the previous one');
          });
        });
        return out;
      });
      assert.deepEqual(issues, [], 'multi-tier rows stay on one line without horizontal overflow');
    }

    await openBundle('cost-saver');
    await editor.waitFor();
    assert.equal(await modal.locator('.bm-tier-badge-text').count(), 0, 'per-tier editor renders mode selector and color picker only (no text input)');

    const tierChip = size => modal.locator('[data-editor-row="' + size + '"] .bm-tier-badge-chip');
    const tierPreview = size => tierChip(size).locator('.bm-tier-badge-preview');
    // tierPop opens the row's badge popover unless it is the open one. An open
    // one may cover the next row's chip, so it closes first.
    const tierPop = async size => {
      const box = modal.locator('.bm-tier-badge-pop[data-size="' + size + '"]');
      if (!await box.count()) {
        if (await modal.locator('.bm-tier-badge-pop').count()) await page.keyboard.press('Escape');
        await tierChip(size).click();
      }
      await box.waitFor();
      return box;
    };
    await tierChip('small').waitFor();
    await tierChip('medium').waitFor();
    await tierChip('xlarge').waitFor();
    assert.equal(await modal.locator('[data-editor-row="large"] .bm-tier-badge-chip').count(), 0, 'unset large slot has no tier badge chip');

    // State 1: unset bundle + inherit shows native harness styles and hides custom color picker.
    assertDefault(await carrier(tierPreview('small')), 'claude', 'multi-tier small initial native', native.claude);
    assertDefault(await carrier(tierPreview('medium')), 'codex', 'multi-tier medium initial native', native.codex);
    assertDefault(await carrier(tierPreview('xlarge')), 'agy', 'multi-tier xlarge initial native', native.agy);
    assert.equal(await (await tierPop('small')).locator('.bm-tier-badge-color').isHidden(), true, 'inherit mode hides custom color picker');

    await editor.locator('.bm-badge-text').fill('CS');
    await editor.locator('.bm-badge-swatch[data-color="#2457c5"]').click();

    await (await tierPop('small')).locator('.bm-tier-badge-mode').selectOption('custom');
    await (await tierPop('small')).locator('.bm-tier-badge-color').waitFor({ state: 'visible' });
    await (await tierPop('small')).locator('.bm-tier-badge-color').fill('#1d7348');
    assertBadge(await carrier(tierPreview('small')), { h: 'claude', slug: 'cost-saver', tier: 'small', text: 'CS', ...GREEN }, 'multi-tier small custom preview');

    // State 3: bundle set + harness mode keeps bundle text while inheriting native harness colors/borders.
    await (await tierPop('medium')).locator('.bm-tier-badge-mode').selectOption('harness');
    assert.equal(await (await tierPop('medium')).locator('.bm-tier-badge-color').isHidden(), true, 'harness mode hides custom color picker');
    assertBadge(await carrier(tierPreview('medium')), { h: 'codex', slug: 'cost-saver', tier: 'medium', text: 'CS', native: native.codex }, 'multi-tier medium harness preview');

    // State 2: bundle set + inherit follows bundle text and bundle color.
    assert.equal(await (await tierPop('xlarge')).locator('.bm-tier-badge-color').isHidden(), true, 'inherit mode hides custom color picker');
    assertBadge(await carrier(tierPreview('xlarge')), { h: 'agy', slug: 'cost-saver', tier: 'xlarge', text: 'CS', ...BLUE }, 'multi-tier xlarge inherit preview');

    // Escape closes only the popover and returns focus to its chip.
    await tierPop('xlarge');
    await page.keyboard.press('Escape');
    assert.equal(await modal.locator('.bm-tier-badge-pop').count(), 0, 'Escape closes the popover');
    assert.equal(await modal.count(), 1, 'Escape keeps the dialog open');
    assert.equal(await tierChip('xlarge').evaluate(el => el === el.ownerDocument.activeElement), true, 'focus returns to the chip');

    // A real pointer drag marks the gap and inserts; the opposite key restores the order.
    const order = () => modal.locator('[data-editor-row]').evaluateAll(rows => rows.map(r => { const s = r.querySelector('.tr-bundle-harness'); return s ? s.value : ''; }));
    const handle = size => modal.locator('[data-editor-row="' + size + '"] .bm-drag-handle');
    const before = await order();
    const from = await handle('small').boundingBox();
    const target = await modal.locator('[data-editor-row="medium"]').boundingBox();
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(from.x + from.width / 2, target.y + target.height - 4, { steps: 4 });
    await modal.locator('.bm-drop-marker').waitFor({ state: 'visible' });
    if (shots) await page.locator('#workflow-settings').screenshot({ path: shot('badge-multi-tier-drag-light.png'), animations: 'disabled' });
    await page.mouse.up();
    await modal.locator('.bm-drop-marker').waitFor({ state: 'detached' });
    assert.deepEqual(await order(), [before[1], before[0], before[2], before[3]], 'drop inserts small after medium');
    await handle('medium').press('ArrowUp');
    assert.deepEqual(await order(), before, 'the keyboard moves it back');

    await assertModalNoOverflow();
    if (shots) await page.locator('#workflow-settings').screenshot({ path: shot('badge-multi-tier-modal-light.png'), animations: 'disabled' });

    await modal.locator('.bm-cancel-btn').click();
    await modal.waitFor({ state: 'hidden' });
    assert.equal(await card.locator('.dock .tr-save').isDisabled(), true, 'cancel leaves page draft clean');
    assert.deepEqual(plain((await view('global')).tier_badges || {}), {}, 'cancel leaves stored tier_badges intact');
    console.log('badge: multi-tier editor previews custom, harness and inherit without text input or overflow');

    // 5. The dashboard lead tier picker paints rows whose bundle has a badge.
    const tiers = [
      { name: 'opus-top', bundle: 'opus-top', harness: 'claude', model: 'opus', effort: 'high' },
      { name: 'deep-design', bundle: 'deep-design', harness: 'claude', model: 'claude-opus-4-6', effort: 'high' }
    ];
    await page.unroute('**/support/choices');
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [
      { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }, { id: 'claude-opus-4-6' }], efforts: ['low', 'medium', 'high'], permission_modes: ['auto', 'default'], permission_levels: ['read-only', 'workdir-write', 'full'] }
    ], last: {}, tiers }, headers: { 'Cache-Control': 'no-store' } }));
    await page.goto(origin + '/');
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
    }
    await page.locator('#rail .rnew').first().click();
    const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator('.pmsec') });
    await pop.waitFor();
    const picker = pop.locator('[data-tier-picker]');
    await picker.waitFor();
    await picker.click();
    const pickRow = pop.locator('.ns-tier .ns-cb-list li[data-val="opus-top"] .hb');
    await pickRow.waitFor();
    assertBadge(await carrier(pickRow), { h: 'claude', slug: 'opus-top', text: 'OM', ...SUN }, 'tier picker row');
    assert.equal(await pop.locator('.ns-tier .ns-cb-list li[data-val="deep-design"] .hb[data-hb-text]').count(), 0, 'rows without a badge stay plain');
    if (shots) await pop.screenshot({ path: shot('badge-tier-picker-light.png'), animations: 'disabled' });
    await page.keyboard.press('Escape');
    console.log('badge: lead tier picker row carries the custom badge');

    // 6. Delete drops the badge.
    await page.route('**/support/choices', route => route.fulfill({ json: choices }));
    await page.goto(settingsURL);
    await theme('light');
    await openSettings();
    await setScope('global');
    await openBundle('opus-top');
    await holdDelete(modal.locator('.tr-delete'));
    await modal.waitFor({ state: 'hidden' });
    await card.locator('.dock .tr-save:enabled').waitFor();
    await save();
    assert.deepEqual(plain((await view('global')).badges || {}), {}, 'delete prunes the stored badge');
    assert.equal(await matrix.locator('.hb[data-hb-text]').count(), 0);
    console.log('badge: delete drops the badge');

    // 7. Real save & reload across all 4 computed .hb states:
    //    - cost-saver (bundle unset + custom -> native Cl/Co/Ag + custom bg + WCAG AA ink)
    //    - pi-fast-mix (bundle set + harness on pi-rpc -> bundle text + native pi-rpc ring; inherit -> bundle text + color)
    const matrixSlot = (name, colNth) => matrix.locator('tbody tr:has([data-bundle="' + name + '"]) td:nth-child(' + colNth + ') .hb');

    // 7a. Unset bundle + custom mode on Cl/Co/Ag (cost-saver).
    await openBundle('cost-saver');
    await editor.waitFor();
    assert.equal(await modal.locator('.bm-tier-badge-text').count(), 0);
    assert.equal(await editor.locator('.bm-badge-reset').isDisabled(), true, 'bundle badge remains unset');
    await (await tierPop('small')).locator('.bm-tier-badge-mode').selectOption('custom');
    await (await tierPop('small')).locator('.bm-tier-badge-color').waitFor({ state: 'visible' });
    await (await tierPop('small')).locator('.bm-tier-badge-color').fill('#1d7348');
    await (await tierPop('medium')).locator('.bm-tier-badge-mode').selectOption('custom');
    await (await tierPop('medium')).locator('.bm-tier-badge-color').waitFor({ state: 'visible' });
    await (await tierPop('medium')).locator('.bm-tier-badge-color').fill('#f4d03f');
    await (await tierPop('xlarge')).locator('.bm-tier-badge-mode').selectOption('custom');
    await (await tierPop('xlarge')).locator('.bm-tier-badge-color').waitFor({ state: 'visible' });
    await (await tierPop('xlarge')).locator('.bm-tier-badge-color').fill('#c0262d');
    assertBadge(await carrier(tierPreview('small')), { h: 'claude', slug: 'cost-saver', tier: 'small', native: native.claude, ...GREEN }, 'unset bundle small custom Cl + green');
    assertBadge(await carrier(tierPreview('medium')), { h: 'codex', slug: 'cost-saver', tier: 'medium', native: native.codex, ...SUN }, 'unset bundle medium custom Co + sun');
    assertBadge(await carrier(tierPreview('xlarge')), { h: 'agy', slug: 'cost-saver', tier: 'xlarge', native: native.agy, ...RED }, 'unset bundle xlarge custom Ag + red');
    await assertModalNoOverflow();
    if (shots) await page.locator('#workflow-settings').screenshot({ path: shot('badge-multi-tier-unset-custom-modal-light.png'), animations: 'disabled' });
    await apply();

    // 7b. Set bundle + harness mode on pi-rpc (pi-fast-mix) preserving inset ring, plus inherit on werk.
    await openBundle('pi-fast-mix');
    await editor.waitFor();
    assert.equal(await modal.locator('.bm-tier-badge-text').count(), 0);
    await tierChip('small').waitFor();
    await tierChip('large').waitFor();
    assertDefault(await carrier(tierPreview('small')), 'pi-rpc', 'pi-fast-mix small initial native ring', native['pi-rpc']);
    const piPreview = await carrier(tierPreview('small'));
    if (piPreview.title !== null) assert.equal(piPreview.title, 'Pi', 'pi-fast-mix native preview title');
    if (piPreview.aria !== null) assert.equal(piPreview.aria, 'Pi', 'pi-fast-mix native preview aria-label');
    await editor.locator('.bm-badge-text').fill('PF');
    await editor.locator('.bm-badge-swatch[data-color="#2457c5"]').click();
    await (await tierPop('small')).locator('.bm-tier-badge-mode').selectOption('harness');
    assert.equal(await (await tierPop('small')).locator('.bm-tier-badge-color').isHidden(), true, 'pi-rpc harness mode hides custom color picker');
    assertBadge(await carrier(tierPreview('small')), { h: 'pi-rpc', slug: 'pi-fast-mix', tier: 'small', text: 'PF', native: native['pi-rpc'], displayHarness: 'Pi' }, 'pi-fast-mix small harness retains pi-rpc ring');
    assertBadge(await carrier(tierPreview('large')), { h: 'werk', slug: 'pi-fast-mix', tier: 'large', text: 'PF', ...BLUE }, 'pi-fast-mix large inherit uses bundle color');
    await assertModalNoOverflow();
    if (shots) await page.locator('#workflow-settings').screenshot({ path: shot('badge-multi-tier-pirpc-modal-light.png'), animations: 'disabled' });
    await apply();
    await save();

    const savedView = await view('global');
    assert.deepEqual(plain(savedView.badges || {}), { 'pi-fast-mix': { text: 'PF', color: '#2457c5' } });
    assert.deepEqual(plain(savedView.tier_badges || {}), {
      'cost-saver': {
        small: { mode: 'custom', color: '#1d7348' },
        medium: { mode: 'custom', color: '#f4d03f' },
        xlarge: { mode: 'custom', color: '#c0262d' }
      },
      'pi-fast-mix': {
        small: { mode: 'harness' }
      }
    });

    // 7c. Reload proves all 4 states survive persistence on the matrix and modal.
    await page.goto(settingsURL);
    await theme('light');
    await openSettings();
    await setScope('global');
    assertDefault(await carrier(rowBadge('deep-design')), 'claude', 'state 1 native default after reload', native.claude);
    assertBadge(await carrier(matrixSlot('pi-fast-mix', 4)), { h: 'werk', slug: 'pi-fast-mix', tier: 'large', text: 'PF', ...BLUE }, 'state 2 matrix pi-fast-mix large inherit after reload');
    assertBadge(await carrier(matrixSlot('pi-fast-mix', 2)), { h: 'pi-rpc', slug: 'pi-fast-mix', tier: 'small', text: 'PF', native: native['pi-rpc'], displayHarness: 'Pi' }, 'state 3 matrix pi-fast-mix small harness ring after reload');
    assertBadge(await carrier(matrixSlot('cost-saver', 2)), { h: 'claude', slug: 'cost-saver', tier: 'small', native: native.claude, ...GREEN }, 'state 4 matrix cost-saver small Cl + green after reload');
    assertBadge(await carrier(matrixSlot('cost-saver', 3)), { h: 'codex', slug: 'cost-saver', tier: 'medium', native: native.codex, ...SUN }, 'state 4 matrix cost-saver medium Co + sun after reload');
    assertBadge(await carrier(matrixSlot('cost-saver', 5)), { h: 'agy', slug: 'cost-saver', tier: 'xlarge', native: native.agy, ...RED }, 'state 4 matrix cost-saver xlarge Ag + red after reload');

    await openBundle('cost-saver');
    assert.equal(await (await tierPop('small')).locator('.bm-tier-badge-mode').inputValue(), 'custom');
    assert.equal(await (await tierPop('small')).locator('.bm-tier-badge-color').inputValue(), '#1d7348');
    assertBadge(await carrier(tierPreview('small')), { h: 'claude', slug: 'cost-saver', tier: 'small', native: native.claude, ...GREEN }, 'reloaded cost-saver small modal preview');
    await modal.locator('.bm-cancel-btn').click();
    await modal.waitFor({ state: 'hidden' });

    await openBundle('pi-fast-mix');
    assert.equal(await (await tierPop('small')).locator('.bm-tier-badge-mode').inputValue(), 'harness');
    assert.equal(await (await tierPop('small')).locator('.bm-tier-badge-color').isHidden(), true);
    assertBadge(await carrier(tierPreview('small')), { h: 'pi-rpc', slug: 'pi-fast-mix', tier: 'small', text: 'PF', native: native['pi-rpc'], displayHarness: 'Pi' }, 'reloaded pi-fast-mix small modal preview');
    await modal.locator('.bm-cancel-btn').click();
    await modal.waitFor({ state: 'hidden' });

    // 7d. Lead tier picker renders persisted partial badges (color-only Co + sun, text-only PF + pi-rpc ring).
    await page.unroute('**/support/choices');
    await page.route('**/support/choices', route => route.fulfill({ json: {
      harnesses: [
        { harness: 'claude', lead: true, available: true, models: [{ id: 'claude-opus-4-6' }], efforts: ['high'], permission_modes: ['auto'], permission_levels: ['read-only', 'workdir-write', 'full'] },
        { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5.6-luna' }], efforts: ['medium'], permission_modes: ['danger-full-access'], permission_levels: ['read-only', 'workdir-write', 'full'] },
        { harness: 'pi-rpc', lead: true, available: true, models: [{ id: 'openai-codex/gpt-5.6-luna' }], efforts: ['low'], permission_modes: ['auto'], permission_levels: ['read-only', 'workdir-write', 'full'] }
      ],
      last: {},
      tiers: [
        { name: 'cost-saver-med', bundle: 'cost-saver', tier_bundle_tier: 'medium', harness: 'codex', model: 'gpt-5.6-luna', effort: 'medium' },
        { name: 'pi-fast-mix-small', bundle: 'pi-fast-mix', tier_bundle_tier: 'small', harness: 'pi-rpc', model: 'openai-codex/gpt-5.6-luna', effort: 'low' },
        { name: 'deep-design', bundle: 'deep-design', harness: 'claude', model: 'claude-opus-4-6', effort: 'high' }
      ]
    }, headers: { 'Cache-Control': 'no-store' } }));
    await page.goto(origin + '/');
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
    }
    await page.locator('#rail .rnew').first().click();
    const pop7 = page.locator('.rpop:not([hidden])').filter({ has: page.locator('.pmsec') });
    await pop7.waitFor();
    const picker7 = pop7.locator('[data-tier-picker]');
    await picker7.waitFor();
    await picker7.click();
    const pickCostMed = pop7.locator('.ns-tier .ns-cb-list li[data-val="cost-saver-med"] .hb');
    const pickPiSmall = pop7.locator('.ns-tier .ns-cb-list li[data-val="pi-fast-mix-small"] .hb');
    await pickCostMed.waitFor();
    await pickPiSmall.waitFor();
    const bodyRoot = page.locator('body');
    const rootNativeCodex = await probeNative(bodyRoot, 'codex');
    const rootNativePiRpc = await probeNative(bodyRoot, 'pi-rpc');
    assertBadge(await carrier(pickCostMed), { h: 'codex', slug: 'cost-saver', tier: 'medium', native: rootNativeCodex, ...SUN }, 'picker cost-saver medium color-only Co + sun');
    assertBadge(await carrier(pickPiSmall), { h: 'pi-rpc', slug: 'pi-fast-mix', tier: 'small', text: 'PF', native: rootNativePiRpc }, 'picker pi-fast-mix small text-only PF + pi-rpc ring');
    assert.equal(await pop7.locator('.ns-tier .ns-cb-list li[data-val="deep-design"] .hb').count(), 0, 'unbadged tier keeps no badge');
    await page.keyboard.press('Escape');
    console.log('badge: multi-tier real save, reload, all 4 computed states, pi-rpc ring, and picker passed');

    assert.deepEqual(errors, []);
    console.log('tier routing badge cases passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
