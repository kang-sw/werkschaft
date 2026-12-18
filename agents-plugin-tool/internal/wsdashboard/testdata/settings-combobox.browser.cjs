// Run by TestSettingsComboboxBrowser against the real settings backend.
// Verifies the editable comboboxes on agents.tier and agent.tier_routing bundle dialog,
// lazy cached /support/choices loading, keyboard/mouse UX, dynamic backend switching,
// read-only parity, top-layer popup, and dark/light visual captures.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, shots, mode] = process.argv.slice(2);
const shot = name => shots ? path.join(shots, name) : undefined;

const openRouterID = 'openrouter/openai/gpt-6.2-' + 'reasoning-extended-'.repeat(12) + 'preview';
const CHOICES = {
  harnesses: [
    {
      harness: 'claude',
      available: true,
      models: [
        { id: 'default' },
        { id: 'sonnet' },
        { id: 'opus' },
        { id: 'haiku' },
        { id: 'claude-sonnet-4-6' },
        { id: 'claude-opus-4-6' }
      ],
      efforts: ['low', 'medium', 'high', 'xhigh', 'max']
    },
    {
      harness: 'codex',
      available: true,
      models: [
        { id: 'gpt-5.4' },
        { id: 'gpt-5.4-mini' },
        { id: 'gpt-5.3-codex' }
      ],
      efforts: ['none', 'minimal', 'low', 'medium', 'high', 'xhigh']
    },
    {
      harness: 'pi',
      available: true,
      models: [
        { id: 'anthropic/claude-sonnet-4-5', thinking: true },
        { id: 'anthropic/claude-opus-4-6', thinking: true },
        { id: 'openai/gpt-5.4', thinking: true },
        { id: 'google/gemini-2.5-flash', thinking: false },
        { id: openRouterID, display_name: 'OpenAI: Polaris', thinking: true }
      ],
      efforts: ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
    },
    {
      harness: 'agy',
      available: false,
      models: [],
      efforts: ['low', 'medium', 'high']
    }
  ],
  last: { harness: 'claude', model: '', effort: '' },
  tiers: []
};

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, locale: 'en-US', reducedMotion: 'reduce' });
    const page = await context.newPage();
    require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push('pageerror: ' + (e.stack || e.message)); });
    page.on('console', msg => {
      if (msg.type() === 'error') errors.push('console: ' + msg.text() + ' ' + msg.location().url);
    });

    let choicesRequests = 0;
    let endpointModels = [];
    await page.route('**/support/choices', async route => {
      // The dashboard backdrop fetches its own choices. Track the Settings iframe's cache.
      const source = route.request().frame();
      if (source.parentFrame() && new URL(source.url()).pathname === '/settings') choicesRequests++;
      const pickers = [{ harness: 'werk', available: true, models: endpointModels }];
      await route.fulfill({ json: { ...CHOICES, pickers }, headers: { 'Cache-Control': 'no-store' } });
    });

    // The modal backdrop polls these services even in the Settings-only fixture.
    await page.route('**/api/alerts/history', route => route.fulfill({ json: {
      rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: []
    } }));
    await page.route('**/api/locks?history=0', route => route.fulfill({ json: {
      rev: 0, can_fence: false, hosts: [], active: [], queued: [], history: [],
      summary: { active: 0, remote_active: 0, queued: 0, has_suspect: false, has_fencing: false }
    } }));
    await page.route('**/tracker/stores', route => route.fulfill({json: {rev: 1, stores: []}}));
    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const base = new URL(page.url()).origin;
    const legacySettingsURL = page.url();
    const frame = () => page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');

    async function setTheme(theme) {
      await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
      await page.goto(base + '/settings');
      await frame().locator('[data-settings-section=tiers]').click();
      await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
    }

    async function openBundle() {
      await frame().locator('[data-settings-section=tier_routing]').click();
      await frame().locator('[data-tier-routing] .bm-name-btn[data-bundle="deep-design"]').click();
    }

    async function assertBundleControls(row, catalog) {
      const model = row.locator('input.tr-bundle-model');
      assert.equal(await model.getAttribute('role'), 'combobox');
      assert.equal(await model.getAttribute('aria-autocomplete'), 'list');
      assert.equal(await row.locator('select.tr-bundle-harness').inputValue(), catalog.harness);
      const efforts = await row.locator('select.tr-bundle-effort option').evaluateAll(options => options.map(option => option.value));
      assert.deepEqual(efforts, ['', ...catalog.efforts]);
      assert.equal(await row.locator('.scb-btn').count(), 1, 'only Model uses the fuzzy combobox');
    }

    async function closeBundle() {
      await frame().locator('dialog.bm-dialog[open] .bm-cancel-btn').click();
      await frame().locator('dialog.bm-dialog[open]').waitFor({ state: 'hidden' });
      await frame().locator('[data-settings-section=tiers]').click();
      await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
    }

    async function checkNoOverflow() {
      const overflow = await frame().locator('body').evaluate(() => ({
        docX: document.documentElement.scrollWidth > window.innerWidth,
        stageX: (document.querySelector('.scontent')?.scrollWidth || 0) > (document.querySelector('.scontent')?.clientWidth || 1) + 1
      }));
      assert.equal(overflow.docX, false, 'horizontal overflow in settings frame');
      assert.equal(overflow.stageX, false, 'horizontal overflow in settings content');
    }

    if (mode && mode.startsWith('legacy-')) {
      await context.addCookies([{ name: 'ws_dashboard_theme', value: 'dark', url: base }]);
      await page.goto(legacySettingsURL);
      await frame().locator('[data-settings-section=tiers]').click();
      await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
      const banner = frame().locator('[data-settings-tier-legacy="1"]');
      const clearBtn = frame().locator('[data-settings-tier-legacy-clear="1"]');
      await banner.waitFor({ state: 'visible' });

      if (mode === 'legacy-project-only') {
        const text = await banner.textContent();
        assert.match(text, /legacy-project-small/, 'banner lists Project legacy override');
        assert.match(text, /Project/i, 'banner names Project scope');
        if (shots) {
          await page.screenshot({ path: shot(process.env.WS_LOOK_BEFORE ? '01-settings-banner-project-only.png' : '01-settings-banner-project-only-enabled.png') });
        }
        assert.equal(await clearBtn.isDisabled(), false, 'Project-only legacy cleanup button must be enabled with the clone selected');
        await clearBtn.click();
        await banner.waitFor({ state: 'detached' });
        if (shots) await page.screenshot({ path: shot('02-settings-banner-project-only-cleared.png') });
        await page.goto(legacySettingsURL);
        await frame().locator('[data-settings-section=tiers]').click();
        await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
        assert.equal(await banner.count(), 0, 'Project-only legacy banner stays gone after reload');
      } else if (mode === 'legacy-mixed') {
        const text = await banner.textContent();
        assert.match(text, /legacy-global-small/, 'banner lists Global legacy override');
        assert.match(text, /legacy-project-medium/, 'banner lists Project legacy override');
        if (shots) {
          await page.screenshot({ path: shot(process.env.WS_LOOK_BEFORE ? '02-settings-banner-mixed-scopes.png' : '03-settings-banner-mixed-scopes-enabled.png') });
        }
        assert.equal(await clearBtn.isDisabled(), false, 'mixed Global+Project legacy cleanup button must be enabled with the clone selected');
        await clearBtn.click();
        await banner.waitFor({ state: 'detached' });
        if (shots) await page.screenshot({ path: shot('04-settings-banner-mixed-scopes-cleared.png') });
        await page.goto(legacySettingsURL);
        await frame().locator('[data-settings-section=tiers]').click();
        await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
        assert.equal(await banner.count(), 0, 'mixed Global+Project legacy banner stays gone after reload');
      } else if (mode === 'legacy-global-and-builtin') {
        await frame().locator('[data-settings-scope=builtin]').click();
        await frame().locator('.builtin-banner').waitFor();
        await frame().locator('[data-settings-section=tiers]').click();
        await banner.waitFor({ state: 'visible' });
        assert.equal(await clearBtn.isDisabled(), true, 'builtin scope keeps legacy cleanup button disabled');
        await frame().locator('[data-settings-scope=global]').click();
        await frame().locator('[data-settings-section=tiers]').click();
        await banner.waitFor({ state: 'visible' });
        assert.equal(await clearBtn.isDisabled(), false, 'global-only legacy cleanup button is enabled');
        await clearBtn.click();
        await banner.waitFor({ state: 'detached' });
        await page.goto(legacySettingsURL);
        await frame().locator('[data-settings-section=tiers]').click();
        await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
        assert.equal(await banner.count(), 0, 'global-only legacy banner stays gone after reload');
      }
      assert.deepEqual(errors, [], 'unexpected console/page errors: ' + errors.join('; '));
      console.log('settings legacy cleanup passed (' + mode + ')');
      return;
    }

    // 1. Dark theme: tier matrix model combobox open + filtering + custom + backend switch + bundle modal
    await setTheme('dark');
    assert.equal(choicesRequests, 0, 'lazy: /support/choices must not be fetched before interacting with combobox');

    // Verify 5-harness tabs (claude, codex, agy on row 1; werk, pi-rpc on row 2; no default tab) and unconfigured Werk row presentation.
    const tabBuckets = await frame().locator('[data-bucket-key="agents.tier"]').evaluateAll(els => els.map(el => el.getAttribute('data-settings-bucket')));
    assert.deepEqual(tabBuckets, ['claude', 'codex', 'agy', 'werk', 'pi-rpc'], 'agents.tier exposes the harness tabs with no default tab');
    const tabBoxes = await frame().locator('[data-bucket-key="agents.tier"]').evaluateAll(els => els.map(el => {
      const r = el.getBoundingClientRect();
      return { bucket: el.getAttribute('data-settings-bucket'), left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width };
    }));
    const [claudeBox, codexBox, agyBox, werkBox, piBox] = tabBoxes;
    assert(Math.abs(claudeBox.top - codexBox.top) <= 2 && Math.abs(codexBox.top - agyBox.top) <= 2, 'row 1 cards share top');
    assert(claudeBox.right < codexBox.left && codexBox.right < agyBox.left, 'row 1 cards flow left-to-right');
    assert(Math.abs(claudeBox.width - codexBox.width) <= 2 && Math.abs(codexBox.width - agyBox.width) <= 2, 'row 1 cards have equal width');
    assert(werkBox.top > claudeBox.bottom && Math.abs(werkBox.top - piBox.top) <= 2, 'row 2 cards sit below row 1 and share top');
    assert(werkBox.right < piBox.left, 'row 2 cards flow left-to-right');
    assert(Math.abs(werkBox.width - piBox.width) <= 2, 'row 2 cards have equal width');
    assert(Math.abs(werkBox.left - claudeBox.left) <= 2 && Math.abs(piBox.right - agyBox.right) <= 2, 'row 2 spans full row 1 width');
    assert(werkBox.width > claudeBox.width + 10, 'row 2 cards span 3 columns vs row 1 2 columns');
    const starterTab = await frame().locator('[data-bucket-key="agents.tier"][aria-selected="true"]').getAttribute('data-settings-bucket');
    assert.ok(['claude', 'codex', 'agy', 'werk'].includes(starterTab), 'starter tab is one of the 4 harnesses: ' + starterTab);
    await frame().locator('[data-bucket-key="agents.tier"][data-settings-bucket="werk"]').click();
    const unconfiguredWerk = frame().locator('tbody.tier-entry[data-settings-tier=medium]');
    await unconfiguredWerk.waitFor();
    assert.equal(await unconfiguredWerk.getAttribute('data-tier-unconfigured'), '1', 'unconfigured Werk row carries data-tier-unconfigured="1"');
    assert.equal(await unconfiguredWerk.locator('input.scb-inp.is-unset').count(), 1, 'unconfigured Werk row model input carries .is-unset');
    assert.match(await unconfiguredWerk.textContent(), /Unconfigured/, 'unconfigured Werk row renders Unconfigured status');
    if (shots) await page.screenshot({ path: shot('05-settings-werk-unconfigured-row.png') });
    await frame().locator('[data-bucket-key="agents.tier"][data-settings-bucket="' + starterTab + '"]').click();

    const mediumRow = frame().locator('tbody.tier-entry[data-settings-tier=medium]');
    const mediumInputs = mediumRow.locator('input.scb-inp');
    const backendInp = mediumInputs.nth(0);
    const modelInp = mediumInputs.nth(1);
    const effortInp = mediumInputs.nth(2);

    assert.equal(await modelInp.getAttribute('role'), 'combobox');
    assert.equal(await modelInp.getAttribute('aria-autocomplete'), 'list');

    // Clicking chevron shows full unfiltered list even if a model is already filled
    const modelBtn = mediumRow.locator('.scb-btn').nth(1);
    await modelBtn.click();
    const popup = frame().locator('.ws-model-pop[data-ready]');
    const options = popup.locator('.ws-model-list[role=listbox] .ws-model-option[role=option]');
    const modelIDs = async () => {
      await options.first().waitFor();
      return options.evaluateAll(rows => rows.map(row => row.dataset.modelId));
    };
    const assertClosed = async input => {
      assert.equal(await frame().locator('.ws-model-pop').count(), 0);
      assert.equal(await input.getAttribute('aria-expanded'), 'false');
      assert.equal(await input.getAttribute('aria-activedescendant'), null);
      assert.equal(await input.evaluate(el => document.activeElement === el), true);
    };
    await options.first().waitFor();
    assert.equal(choicesRequests, 1, 'fetched /support/choices lazily on first open');
    assert.equal(await modelInp.getAttribute('aria-expanded'), 'true');
    const initialBackend = (await backendInp.inputValue()).trim().toLowerCase();
    const initialHarness = CHOICES.harnesses.find(h => h.harness === initialBackend);
    assert.ok(initialHarness, 'expected initial backend in CHOICES: ' + initialBackend);
    assert.deepEqual(await modelIDs(), initialHarness.models.map(m => m.id));
    assert.equal(await modelInp.getAttribute('aria-controls'), await popup.getByRole('listbox').getAttribute('id'));
    assert.equal(await popup.evaluate(el => el.parentElement === document.body && el.getBoundingClientRect().width >= 320), true);
    await checkNoOverflow();
    if (shots) await page.screenshot({ path: shot('tier-matrix-model-open-dark.png') });

    // Switch backend to claude & verify live filtering
    await backendInp.fill('claude');
    await modelInp.fill('son');
    const filteredIds = await modelIDs();
    assert.deepEqual(filteredIds, ['sonnet', 'claude-sonnet-4-6']);
    if (shots) await page.screenshot({ path: shot('tier-matrix-filter-custom-dark.png') });

    // Custom unlisted text stays and enables Save
    await modelInp.evaluate(el => el.addEventListener('change', () => { el.dataset.committed = el.value; }, { once: true }));
    await modelInp.fill('custom-unlisted-model');
    await popup.locator('.ws-model-empty[role=status]').waitFor();
    await modelInp.press('Enter');
    await assertClosed(modelInp);
    assert.equal(await modelInp.getAttribute('data-committed'), 'custom-unlisted-model');
    assert.equal(await modelInp.inputValue(), 'custom-unlisted-model');
    assert.equal(await mediumRow.locator('.save-btn').isDisabled(), false, 'Save button enabled');

    // Dynamic backend switch: changing backend to pi immediately updates model & effort choices
    await backendInp.fill('pi');
    await modelBtn.click();
    await popup.waitFor({ state: 'visible' });
    assert.deepEqual(await modelIDs(), CHOICES.harnesses[2].models.map(m => m.id));
    assert.equal(await options.first().locator('.ws-model-badge').textContent(), 'thinking');

    // A display-name-only match still exposes and commits the complete ID.
    await modelInp.fill('polaris');
    assert.deepEqual(await modelIDs(), [openRouterID]);
    assert.equal(await options.locator('.ws-model-primary').textContent(), 'OpenAI: Polaris');
    assert.equal(await options.locator('.ws-model-secondary').textContent(), openRouterID);
    assert.ok((await options.getAttribute('title')).includes(openRouterID));
    await modelInp.press('ArrowDown');
    await modelInp.press('Enter');
    await assertClosed(modelInp);
    assert.equal(await modelInp.inputValue(), openRouterID);
    await modelBtn.click();
    const selected = popup.locator('[role=option][aria-selected=true]');
    await selected.locator('.ws-model-check').waitFor();
    assert.equal(await selected.getAttribute('data-model-id'), openRouterID);
    const layout = await selected.evaluate(el => {
      const pop = el.closest('.ws-model-pop').getBoundingClientRect();
      const heading = el.querySelector('.ws-model-heading').getBoundingClientRect();
      const check = el.querySelector('.ws-model-check').getBoundingClientRect();
      const id = el.querySelector('.ws-model-secondary');
      return {
        atCap: Math.abs(pop.left - 12) <= 1 && Math.abs(pop.right - document.documentElement.clientWidth + 12) <= 1,
        wrapped: id.clientHeight > parseFloat(getComputedStyle(id).lineHeight) && id.scrollWidth <= id.clientWidth + 1,
        separate: heading.right < check.left && check.right <= pop.right
      };
    });
    assert.deepEqual(layout, { atCap: true, wrapped: true, separate: true });
    await checkNoOverflow();
    if (shots) await page.screenshot({ path: shot('tier-matrix-long-selected.png') });
    await modelInp.press('Home');
    assert.equal(await modelInp.getAttribute('aria-activedescendant'), await options.first().getAttribute('id'));
    await modelInp.press('End');
    assert.equal(await modelInp.getAttribute('aria-activedescendant'), await selected.getAttribute('id'));
    await modelInp.press('ArrowDown');
    assert.equal(await modelInp.getAttribute('aria-activedescendant'), await options.first().getAttribute('id'));
    await modelInp.press('Enter');
    assert.equal(await modelInp.inputValue(), 'anthropic/claude-sonnet-4-5');
    await assertClosed(modelInp);

    // Effort remains a generic combobox.
    const effortPopup = frame().locator('.scb-pop');
    await mediumRow.locator('.scb-btn').nth(2).click();
    await effortPopup.waitFor();
    assert.deepEqual(await effortPopup.locator('.scb-opt .scb-opt-id').allTextContents(), ['', ...CHOICES.harnesses[2].efforts]);
    await effortInp.press('Escape');
    assert.equal(await effortPopup.count(), 0);
    assert.equal(choicesRequests, 1, 'zero repeated /support/choices requests across interactions');

    // The slot rule refuses another harness's backend: save under the bucket's own
    await backendInp.fill(starterTab);
    // Save works with custom/selected values
    const saveResp = page.waitForResponse(r => r.url().endsWith('/api/config/set') && r.request().method() === 'POST');
    await mediumRow.locator('.save-btn').click();
    assert.equal((await saveResp).status(), 200);

    const activeBucket = await frame().locator('[data-bucket-key="agents.tier"][aria-selected="true"]').getAttribute('data-settings-bucket');
    await frame().locator('[data-bucket-key="agents.tier"][data-settings-bucket="werk"]').click();
    const werkRow = frame().locator('tbody.tier-entry[data-settings-tier=small]');
    const werkInputs = werkRow.locator('input.scb-inp');
    assert.equal(await werkInputs.nth(1).inputValue(), 'local/desk same');
    await werkInputs.nth(0).fill('werk');
    await werkInputs.nth(1).fill('sonnet');
    const switched = page.waitForResponse(r => r.url().endsWith('/api/config/set') && r.request().method() === 'POST');
    await werkRow.locator('.save-btn').click();
    const switchedResponse = await switched;
    assert.equal(switchedResponse.status(), 200);
    const switchedValue = switchedResponse.request().postDataJSON().value;
    assert.equal(switchedValue.model, 'sonnet');
    // The slot rule keeps a werk slot on werk, so the stored provider is not dropped.
    assert.equal(switchedValue.backend, 'werk');

    // Changing the endpoint list refreshes the already-cached model choices.
    await frame().locator('[data-settings-section=account]').click();
    const endpointRow = frame().locator('[data-account-row=local]');
    await endpointRow.getByRole('button', { name: '+ Endpoint' }).click();
    await endpointRow.getByLabel('Name', { exact: true }).fill('desk');
    await endpointRow.getByLabel('Base URL', { exact: true }).fill('https://ollama.example/v1');
    endpointModels = [{ id: 'new-model', provider: 'local/desk' }];
    const endpointsSaved = page.waitForResponse(r => r.url().endsWith('/api/account/endpoints') &&
      r.request().method() === 'POST');
    await endpointRow.getByRole('button', { name: 'Add', exact: true }).click();
    const endpointsResponse = await endpointsSaved;
    assert.equal(endpointsResponse.status(), 200);
    assert.deepEqual((await endpointsResponse.json()).endpoints, [
      { name: 'desk', base_url: 'https://ollama.example/v1', kind: 'ollama' }
    ]);
    await endpointRow.locator('[data-endpoint-name=desk]').waitFor();
    assert.equal(choicesRequests, 1, 'endpoint save leaves discovery lazy');
    await endpointRow.getByRole('button', { name: 'Choose local models in Werk tiers' }).click();
    await werkInputs.nth(0).fill('werk');
    await werkRow.locator('.scb-btn').nth(1).click();
    const refreshed = popup.locator('[role=option][data-value="local/desk new-model"]');
    await refreshed.waitFor();
    assert.equal(await refreshed.locator('.ws-model-primary').textContent(), 'new-model');
    assert.equal(await refreshed.locator('.ws-model-secondary').textContent(), 'local/desk');
    assert.equal(choicesRequests, 2, 'model picker fetched new choices after endpoint save');
    await werkInputs.nth(1).press('Escape');
    await frame().locator('[data-bucket-key="agents.tier"][data-settings-bucket="' + activeBucket + '"]').click();

    // The saved legacy bundle exposes one Model combobox and native Harness and Effort selects.
    await openBundle();
    const modal = frame().locator('dialog.bm-dialog[open]');
    await modal.waitFor();
    const legacyRow = modal.locator('[data-editor-row="*"]');
    assert.deepEqual(await modal.locator('[data-editor-row]').evaluateAll(rows => rows.map(row => row.dataset.editorRow)), ['*']);
    await assertBundleControls(legacyRow, CHOICES.harnesses[0]);
    const bundleModelInp = legacyRow.locator('.tr-bundle-model');
    await legacyRow.locator('.scb-btn').click();
    const dlgPopup = modal.locator('.ws-model-pop[data-ready]');
    await dlgPopup.waitFor({ state: 'visible' });

    const topLayer = await frame().locator('body').evaluate(() => {
      const dlg = document.querySelector('dialog.bm-dialog[open]');
      const pop = document.querySelector('.ws-model-pop');
      const dlgRect = dlg.getBoundingClientRect();
      const popRect = pop.getBoundingClientRect();
      const inpRect = dlg.querySelector('.tr-bundle-model').getBoundingClientRect();
      return {
        mountedInDialog: pop.parentElement === dlg && dlg.matches(':modal') && pop.matches(':popover-open'),
        position: getComputedStyle(pop).position,
        alignedWithInput: Math.abs(popRect.left - inpRect.left) <= 2,
        visibleAboveDialogBounds: popRect.width > 0 && popRect.height > 0 && dlgRect.width > 0
      };
    });
    assert.equal(topLayer.mountedInDialog, true);
    assert.equal(topLayer.position, 'fixed');
    assert.equal(topLayer.alignedWithInput, true);
    assert.equal(topLayer.visibleAboveDialogBounds, true);

    if (shots) await page.screenshot({ path: shot('bundle-modal-model-open-dark.png') });

    // Escape closes ONLY the popup, keeping the bundle dialog open.
    await bundleModelInp.press('Escape');
    await assertClosed(bundleModelInp);
    assert.equal(await modal.isVisible(), true, 'Escape closed only dropdown, bundle dialog stays open');
    await bundleModelInp.fill('clson46');
    assert.deepEqual(await modelIDs(), ['claude-sonnet-4-6']);
    await options.click();
    await assertClosed(bundleModelInp);
    const routingPreview = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST');
    await modal.locator('.bm-apply-btn').click();
    assert.equal((await routingPreview).status(), 200);
    await modal.waitFor({ state: 'hidden' });
    await frame().locator('[data-tier-routing] .dock .dirty.on').waitFor();
    const routingSave = page.waitForResponse(r => r.url().endsWith('/api/config/set') && r.request().method() === 'POST');
    await frame().locator('[data-tier-routing] .dock .tr-save').click();
    assert.equal((await routingSave).status(), 200);
    const persisted = await page.request.get(new URL('/api/config/tier-routing?scope=global', page.url()).href);
    assert.equal(persisted.status(), 200);
    const stored = (await persisted.json()).stored.bundles['deep-design'];
    assert.equal(stored.model, 'claude-sonnet-4-6');
    assert.equal(stored.harness, 'claude');
    assert.equal(stored.slots, undefined);
    // Wait for the saved graph, then reopen the bundle for the next interaction.
    await frame().locator('[data-tier-routing] .dock .dirty:not(.on)').waitFor();
    await frame().locator('[data-tier-routing] .bm-name-btn[data-bundle="deep-design"]').click();
    await bundleModelInp.waitFor();

    // New starts in single-model mode; multi-tier starts with four caller defaults.
    await modal.locator('.bm-cancel-btn').click();
    await frame().locator('[data-tier-routing] .addb').click();
    await modal.locator('.bm-mode-seg button').nth(1).click();
    await modal.locator('[data-editor-row="large"] .danger-ico').click();
    const slots = modal.locator('[data-editor-row]');
    const sizes = ['small', 'medium', 'large', 'xlarge'];
    assert.deepEqual(await slots.evaluateAll(rows => rows.map(row => row.dataset.editorRow)), sizes);
    for (const size of sizes) {
      assert.equal(await modal.locator('[data-editor-row="' + size + '"] .tag.caller-pill').textContent(), '→ caller.' + ({small:'S', medium:'M', large:'L', xlarge:'XL'}[size]));
    }
    const large = modal.locator('[data-editor-row="large"]');
    await large.getByRole('button', { name: '+ Assign', exact: true }).click();
    await large.locator('select.tr-bundle-harness').selectOption('codex');
    await assertBundleControls(large, CHOICES.harnesses[1]);
    const largeEffort = large.locator('select.tr-bundle-effort');
    await largeEffort.focus();
    await largeEffort.selectOption('xhigh');
    await large.locator('.scb-btn').click();
    await dlgPopup.waitFor({ state: 'visible' });
    assert.deepEqual(await modelIDs(), CHOICES.harnesses[1].models.map(m => m.id));
    const largeModel = large.locator('.tr-bundle-model');
    await largeModel.fill('53cx');
    assert.deepEqual(await modelIDs(), ['gpt-5.3-codex']);
    await options.click();
    await assertClosed(largeModel);
    assert.equal(await largeModel.inputValue(), 'gpt-5.3-codex');

    await modal.locator('.bm-mode-seg button').first().click();
    assert.deepEqual(await slots.evaluateAll(rows => rows.map(row => row.dataset.editorRow)), ['*']);
    await assertBundleControls(legacyRow, CHOICES.harnesses[1]);
    assert.equal(await bundleModelInp.inputValue(), 'gpt-5.3-codex');
    assert.equal(await legacyRow.locator('select.tr-bundle-effort').inputValue(), 'xhigh');
    await closeBundle();

    // 2. Light theme visual captures
    await setTheme('light');
    const lightMedium = frame().locator('tbody.tier-entry[data-settings-tier=medium]');
    await lightMedium.locator('.scb-btn').nth(1).click();
    await options.first().waitFor();
    await checkNoOverflow();
    if (shots) await page.screenshot({ path: shot('tier-matrix-model-open-light.png') });
    await lightMedium.locator('input.scb-inp').nth(1).press('Escape');

    await openBundle();
    await legacyRow.locator('.scb-btn').click();
    await options.first().waitFor();
    if (shots) await page.screenshot({ path: shot('bundle-modal-model-open-light.png') });
    await closeBundle();

    // 3. Builtin (read-only) parity: inputs and chevron buttons disabled, never opens
    await frame().locator('[data-settings-scope=builtin]').click();
    await frame().locator('.builtin-banner').waitFor();
    await frame().locator('[data-settings-section=tiers]').click();
    const roRow = frame().locator('tbody.tier-entry[data-settings-tier=medium]');
    assert.equal(await roRow.locator('input.scb-inp').nth(1).isDisabled(), true);
    assert.equal(await roRow.locator('.scb-btn').nth(1).isDisabled(), true);
    await roRow.locator('.scb-btn').nth(1).click({ force: true });
    assert.equal(await frame().locator('.ws-model-pop').count(), 0);

    // 4. Ultrawide and responsive .stage max-width cap, centering, and combobox popup alignment
    await context.addCookies([{ name: 'ws_dashboard_theme', value: 'dark', url: base }]);
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(base + '/settings');
    await frame().locator('[data-settings-section=workflow]').click();
    await frame().locator('[data-config-key="workflow.lang"]').waitFor();
    await assertStageGeometry(frame().locator('body'), 1440, 900, 'shell 1440x900 workflow');
    if (shots) await page.screenshot({ path: shot('settings-1440-dark.png') });

    await page.setViewportSize({ width: 2560, height: 1080 });
    await assertStageGeometry(frame().locator('body'), 2560, 1080, 'shell 2560x1080 workflow dark');
    if (shots) await page.screenshot({ path: shot('settings-2560-general-dark.png') });

    await context.addCookies([{ name: 'ws_dashboard_theme', value: 'light', url: base }]);
    await page.goto(base + '/settings');
    await frame().locator('[data-settings-section=workflow]').click();
    await frame().locator('[data-config-key="workflow.lang"]').waitFor();
    await assertStageGeometry(frame().locator('body'), 2560, 1080, 'shell 2560x1080 workflow light');
    if (shots) await page.screenshot({ path: shot('settings-2560-general-light.png') });

    await context.addCookies([{ name: 'ws_dashboard_theme', value: 'dark', url: base }]);
    await page.goto(base + '/settings');
    await frame().locator('[data-settings-section=tiers]').click();
    await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();

    async function assertStageGeometry(rootLocator, vw, vh, label) {
      const m = await rootLocator.evaluate(({ vw }) => {
        const stage = document.querySelector('[data-settings-view]');
        const rect = stage.getBoundingClientRect();
        const cs = getComputedStyle(stage);
        const scontent = document.querySelector('.scontent');
        const tierScroll = document.querySelector('.tier-scroll');
        return {
          viewportWidth: innerWidth,
          viewportHeight: innerHeight,
          width: rect.width,
          height: rect.height,
          left: rect.left,
          right: rect.right,
          maxWidth: cs.maxWidth,
          docOverflowX: document.documentElement.scrollWidth > window.innerWidth,
          contentOverflowX: !!scontent && scontent.scrollWidth > scontent.clientWidth + 1,
          tierOverflowX: !!tierScroll && tierScroll.scrollWidth > tierScroll.clientWidth + 1
        };
      }, { vw });
      assert.equal(m.maxWidth, 'none', `${label}: computed max-width`);
      assert.equal(m.docOverflowX, false, `${label}: document horizontal overflow`);
      assert.equal(m.contentOverflowX, false, `${label}: .scontent horizontal overflow`);
      assert.equal(m.tierOverflowX, false, `${label}: .tier-scroll horizontal overflow`);
      const expectedWidth = m.viewportWidth - 32;
      assert(Math.abs(m.width - expectedWidth) <= 2, `${label}: expected width ~${expectedWidth}, got ${m.width}`);
      assert(Math.abs(m.left + m.width / 2 - m.viewportWidth / 2) <= 2, `${label}: centered in modal iframe`);
      assert(m.height >= m.viewportHeight - 80, `${label}: fills modal height`);
      return m;
    }

    for (const [vw, vh] of [[1280, 800], [1440, 900], [1600, 900], [2560, 1080], [3440, 1200]]) {
      await page.setViewportSize({ width: vw, height: vh });
      await assertStageGeometry(frame().locator('body'), vw, vh, `shell ${vw}x${vh}`);
      const shellOverflowX = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
      assert.equal(shellOverflowX, false, `shell outer horizontal overflow at ${vw}x${vh}`);
    }

    // Verify combobox popup alignment inside the 1280px capped stage at 2560x1080.
    await page.setViewportSize({ width: 2560, height: 1080 });
    const uwMedium = frame().locator('tbody.tier-entry[data-settings-tier=medium]');
    await uwMedium.locator('.scb-btn').nth(1).click();
    await options.first().waitFor();
    const uwPopAlign = await frame().locator('body').evaluate(() => {
      const stage = document.querySelector('[data-settings-view]').getBoundingClientRect();
      const inp = document.querySelectorAll('tbody.tier-entry[data-settings-tier=medium] .scb')[1].getBoundingClientRect();
      const pop = document.querySelector('.ws-model-pop').getBoundingClientRect();
      return {
        leftDelta: Math.abs(pop.left - inp.left),
        withinViewport: pop.right <= window.innerWidth && pop.left >= 0,
        withinStageX: pop.left >= stage.left && pop.right <= stage.right,
        belowOrAbove: pop.top >= inp.bottom || pop.bottom <= inp.top
      };
    });
    assert(uwPopAlign.leftDelta <= 2, 'expected combobox popup aligned at 2560x1080, delta=' + uwPopAlign.leftDelta);
    assert.equal(uwPopAlign.withinViewport, true);
    assert.equal(uwPopAlign.withinStageX, true);
    assert.equal(uwPopAlign.belowOrAbove, true);
    if (shots) await page.screenshot({ path: shot('settings-2560-tiers-dark.png') });
    await uwMedium.locator('input.scb-inp').nth(1).press('Escape');

    // Verify navigating to /settings?scope=global&frame=1 redirects to shell and keeps .stage centered/capped at 2560x1080.
    await page.goto(base + '/settings?scope=global&frame=1');
    await frame().locator('[data-settings-section=tiers]').waitFor();
    await frame().locator('[data-settings-section=tiers]').click();
    await frame().locator('tbody.tier-entry[data-settings-tier=medium]').waitFor();
    await assertStageGeometry(frame().locator('body'), 2560, 1080, 'frame-redirected 2560x1080');

    assert.deepEqual(errors, [], 'unexpected console/page errors: ' + errors.join('; '));
    console.log('settings combobox acceptance passed (choicesRequests=' + choicesRequests + ')');
  } finally {
    await browser.close();
  }
})();
