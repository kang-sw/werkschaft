const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {pathToFileURL} = require('node:url');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const captureDir = process.env.WS_APPEARANCE_CAPTURE_DIR || '';
const storageKey = 'ws_dashboard_fonts';
const areas = ['ui', 'chat', 'code', 'term', 'messenger'];
const shared = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/page.css'), 'utf8');
const stack = name => shared.match(new RegExp(name + ':\\s*([^;]+);'))[1].trim();

(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    // Context 1: full live shell + session + xterm + Brain + settings modal with stubbed queryLocalFonts.
    const context = await browser.newContext({viewport: {width: 1680, height: 1000}, locale: 'en-US', reducedMotion: 'reduce'});
    await context.addInitScript(() => {
      let ctor;
      Object.defineProperty(window, 'Terminal', {
        configurable: true,
        get: () => ctor,
        set(value) {
          ctor = class extends value {
            constructor(opts) { super(opts); (window.__appearanceTerms ||= []).push(this); }
          };
        }
      });
      window.__localFontCalls = 0;
      window.queryLocalFonts = async () => {
        window.__localFontCalls++;
        return [
          {family: 'Zed Mono'},
          {family: 'JetBrains Mono'},
          {family: 'JetBrains Mono'},
          {family: 'Inter'},
          {family: 'Cascadia Code'},
          {family: 'Pretendard'},
          {family: 'D2Coding'}
        ];
      };
    });

    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));

    await page.goto(base + '/s/livesession');
    const session = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await session.locator('#ctext').waitFor({state: 'attached'});
    // The conversation gallery's + launcher opens the terminal on its own page.
    await session.locator('#conv-tab-add').click();
    await session.locator('#conv-plus .gl-card[data-launch="term"]').click();
    await session.waitForFunction(() => window.__appearanceTerms?.length > 0);
    await session.locator('#conv-sys-group [data-tab-id="main"]').click();
    await page.waitForFunction(() => window.WsCompanionMessenger?.isMounted());
    await page.evaluate(() => window.WsCompanionMessenger.open());
    await page.locator('iframe.ws-cm-frame').waitFor();
    const brain = await (await page.locator('iframe.ws-cm-frame').elementHandle()).contentFrame();
    await brain.locator('.bub').first().waitFor();
    await brain.locator('#ctext').waitFor({state: 'attached'});


    // Add a real tool typography row to verify monospace chrome follows code font.
    await session.evaluate(() => {
      const row = document.createElement('div');
      row.className = 'au-tools';
      const tool = document.createElement('span');
      tool.className = 'au-tool';
      tool.textContent = 'Read fixture';
      row.append(tool);
      document.querySelector('.convo').append(row);
    });

    // Open settings modal via shell link.
    await page.locator('a.settings-page-link').first().evaluate(a => a.click());
    await page.locator('#workflow-settings-card > iframe').waitFor();
    const settings = await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    await settings.locator('[data-settings-section="appearance"]').waitFor();

    // 1. Reach Appearance via left nav.
    await settings.locator('[data-settings-section="appearance"]').click();
    await settings.locator('[data-appearance-view="1"]').waitFor();
    assert.equal(await settings.locator('.sec-head h2').textContent(), 'Appearance');
    assert.equal(await settings.locator('[data-config-key]').count(), 0);
    assert.deepEqual(
      await settings.locator('[data-font-area]').evaluateAll(ns => ns.map(n => n.dataset.fontArea)),
      areas
    );
    for (const area of areas) {
      assert.equal(await settings.locator(`[data-font-input="${area}"]`).getAttribute('maxlength'), '256');
    }

    // 2. Reach Appearance via settings search ("font" and "theme").
    await settings.locator('[data-settings-section="workflow"]').click();
    await settings.locator('[data-settings-section="workflow"][aria-current="true"]').waitFor();
    const searchInput = settings.locator('[data-settings-search]');
    await searchInput.fill('font');
    await settings.locator('[data-search-results]').waitFor();
    const fontHits = settings.locator('[data-search-hit-section="appearance"]');
    assert.equal(await fontHits.count(), 5);
    await settings.locator('[data-search-hit-target="appearance-font-term"]').click();
    assert.equal(await searchInput.inputValue(), '');
    await settings.locator('[data-settings-section="appearance"][aria-current="true"]').waitFor();
    const termCard = settings.locator('[data-settings-search-target="appearance-font-term"]');
    await termCard.and(settings.locator('.krow-jump')).waitFor();
    assert.equal(
      await settings.evaluate(() => document.activeElement?.getAttribute('data-settings-search-target')),
      'appearance-font-term'
    );

    await searchInput.fill('theme');
    await settings.locator('[data-search-results]').waitFor();
    await settings.locator('[data-search-hit-target="appearance-theme"]').click();
    await settings.locator('[data-settings-search-target="appearance-theme"].krow-jump').waitFor();

    // Wait for ES module load without triggering queryLocalFonts.
    await settings.waitForFunction(() => window.__localFontCalls === 0);

    const normalized = async text => page.evaluate(t => {
      const s = document.createElement('span');
      s.style.fontFamily = t;
      return s.style.fontFamily;
    }, text);
    const sans = await normalized(stack('--wb-sans'));
    const mono = await normalized(stack('--wb-mono'));
    const waitFont = async (frame, selector, expected) => {
      const norm = await normalized(expected);
      await frame.waitForFunction(
        ({sel, exp}) => getComputedStyle(document.querySelector(sel)).fontFamily === exp,
        {sel: selector, exp: norm}
      );
    };
    const readStore = () => settings.evaluate(k => JSON.parse(localStorage.getItem(k) || '{}'), storageKey);

    // 3. For each of the 5 areas: preset pick -> valid free-text -> reset, verifying storage, settings doc, sample, and live shell/session/Brain/xterm.
    const freeTextByArea = {
      ui: 'serif',
      chat: 'cursive',
      code: 'fantasy',
      term: 'monospace',
      messenger: 'Georgia'
    };
    const surfaceChecks = {
      ui: async exp => {
        await waitFont(page, 'body', exp);
        await waitFont(session, '#ctext', exp);
        await waitFont(settings, '[data-font-sample="ui"]', exp);
      },
      chat: async exp => {
        await waitFont(session, '.convo', exp);
        await waitFont(settings, '[data-font-sample="chat"]', exp);
      },
      code: async exp => {
        await waitFont(session, '.convo code', exp);
        await waitFont(session, '.au-tools .au-tool', exp);
        await waitFont(settings, '[data-font-sample="code"] .sample-code-block', exp);
      },
      term: async exp => {
        const expectedTerm = (await normalized(exp)) + ', "WsNerdSymbols"';
        await session.waitForFunction(e => window.__appearanceTerms[0].options.fontFamily === e, expectedTerm);
        assert.match(await session.evaluate(() => window.__appearanceTerms[0].options.fontFamily), /"WsNerdSymbols"$/);
        await waitFont(settings, '[data-font-sample="term"] .sample-term-line', exp);
      },
      messenger: async exp => {
        await waitFont(page, '.ws-cm-popup', exp);
        await waitFont(brain, '.bub', exp);
        await waitFont(brain, '#ctext', exp);
        await waitFont(settings, '[data-font-sample="messenger"]', exp);
      }
    };

    for (const area of areas) {
      const card = settings.locator(`[data-font-area="${area}"]`);
      const pill = card.locator('[data-font-preset]').nth(1);
      const presetVal = await pill.getAttribute('data-font-preset');
      assert(presetVal && presetVal.length > 0, `expected non-empty preset for ${area}`);

      // Preset pick
      await pill.click();
      assert.equal(await pill.getAttribute('aria-pressed'), 'true');
      assert.equal(await card.locator(`[data-font-input="${area}"]`).inputValue(), presetVal);
      assert.equal((await readStore())[area], presetVal);
      await surfaceChecks[area](presetVal);

      // Valid free-text CSS
      const freeVal = freeTextByArea[area];
      const inp = card.locator(`[data-font-input="${area}"]`);
      await inp.fill(freeVal);
      assert.equal(await inp.getAttribute('aria-invalid'), 'false');
      assert.equal(await card.locator(`[data-font-error="${area}"]`).isHidden(), true);
      assert.equal((await readStore())[area], freeVal);
      await surfaceChecks[area](freeVal);

      // Per-area reset
      await card.locator(`[data-font-reset="${area}"]`).click();
      assert.equal(await inp.inputValue(), '');
      assert.equal(await card.locator('[data-font-preset=""]').getAttribute('aria-pressed'), 'true');
      assert.equal((await readStore())[area], undefined);
      await surfaceChecks[area](area === 'code' || area === 'term' ? mono : sans);
    }

    // 4. Invalid free-text value rejected with inline error, never stored or applied.
    const codeCard = settings.locator('[data-font-area="code"]');
    const codeInput = codeCard.locator('[data-font-input="code"]');
    await codeInput.fill('Consolas, monospace');
    await waitFont(session, '.convo code', 'Consolas, monospace');
    for (const bad of ['bad;value', 'url(https://example.com/font.woff2)', 'a{color:red}']) {
      await codeInput.fill(bad);
      const errEl = codeCard.locator('[data-font-error="code"]');
      await errEl.waitFor({state: 'visible'});
      assert.equal(await errEl.getAttribute('role'), 'alert');
      assert.equal(await codeInput.getAttribute('aria-invalid'), 'true');
      assert.equal((await readStore()).code, 'Consolas, monospace');
      await waitFont(session, '.convo code', 'Consolas, monospace');
    }
    // Reset clears invalid error and restores default.
    await codeCard.locator('[data-font-reset="code"]').click();
    assert.equal(await codeInput.getAttribute('aria-invalid'), 'false');
    assert.equal(await codeCard.locator('[data-font-error="code"]').isHidden(), true);

    // 5. Stubbed queryLocalFonts: called lazily and exactly once across multiple pickers, drives fuzzy ARIA listbox + keyboard nav + Escape.
    // Note: during the input.fill loop above, queryLocalFonts was already triggered once lazily when typing began.
    assert.equal(await settings.evaluate(() => window.__localFontCalls), 1, 'queryLocalFonts should be called once per page session');
    await codeCard.locator('[data-font-combo-toggle="code"]').click();
    const codeList = settings.locator('#ap-font-listbox-code');
    await codeList.waitFor({state: 'visible'});
    assert.equal(await codeInput.getAttribute('aria-expanded'), 'true');
    assert.deepEqual(
      await codeList.locator('.font-opt[role="option"]').evaluateAll(ns => ns.map(n => n.dataset.fontFamily)),
      ['Cascadia Code', 'D2Coding', 'Inter', 'JetBrains Mono', 'Pretendard', 'Zed Mono']
    );

    // Fuzzy filter + ArrowDown / ArrowUp / Enter selection.
    await codeInput.fill('c');
    await codeList.waitFor({state: 'visible'});
    const firstId = await codeInput.getAttribute('aria-activedescendant');
    assert.equal(firstId, 'ap-font-listbox-code-opt-0');
    await codeInput.press('ArrowDown');
    const secondId = await codeInput.getAttribute('aria-activedescendant');
    assert.equal(secondId, 'ap-font-listbox-code-opt-1');
    await codeInput.press('ArrowUp');
    assert.equal(await codeInput.getAttribute('aria-activedescendant'), firstId);
    await codeInput.press('Enter');
    await codeList.waitFor({state: 'hidden'});
    assert.equal(await codeInput.getAttribute('aria-expanded'), 'false');
    assert.equal(await codeInput.inputValue(), '"Cascadia Code"');
    assert.equal((await readStore()).code, '"Cascadia Code"');
    await waitFont(session, '.convo code', '"Cascadia Code"');

    // Escape closes dropdown WITHOUT closing settings modal.
    await settings.locator('[data-font-combo-toggle="ui"]').click();
    const uiList = settings.locator('#ap-font-listbox-ui');
    await uiList.waitFor({state: 'visible'});
    await settings.locator('[data-font-input="ui"]').press('Escape');
    await uiList.waitFor({state: 'hidden'});
    assert.equal(await page.locator('#workflow-settings-card > iframe').isVisible(), true);

    // Opening another picker on a third card still does NOT re-call queryLocalFonts.
    await settings.locator('[data-font-combo-toggle="term"]').click();
    await settings.locator('#ap-font-listbox-term').waitFor({state: 'visible'});
    await settings.locator('[data-font-input="term"]').press('Escape');
    assert.equal(await settings.evaluate(() => window.__localFontCalls), 1, 'queryLocalFonts must remain cached across pickers');

    // 6. Theme segmented control <-> shell gear-menu [data-theme-set] two-way sync.
    assert.equal(await settings.locator('[data-appearance-theme="dark"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await settings.locator('[data-appearance-theme="light"]').getAttribute('aria-pressed'), 'false');
    await settings.locator('[data-appearance-theme="light"]').click();
    for (const frame of [page, session, settings, brain]) {
      await frame.waitForFunction(() => document.documentElement.dataset.theme === 'light');
    }
    assert.equal(await settings.locator('[data-appearance-theme="light"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await settings.locator('[data-appearance-theme="dark"]').getAttribute('aria-pressed'), 'false');

    await page.locator('[data-theme-set="dark"]').first().evaluate(b => b.click());
    for (const frame of [page, session, settings, brain]) {
      await frame.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
    }
    await settings.waitForFunction(() =>
      document.querySelector('[data-appearance-theme="dark"]')?.getAttribute('aria-pressed') === 'true' &&
      document.querySelector('[data-appearance-theme="light"]')?.getAttribute('aria-pressed') === 'false'
    );

    // 7. Reload restores persisted font preferences in live surfaces and Appearance UI.
    await settings.locator('[data-font-input="ui"]').fill('serif');
    await settings.locator('[data-font-input="term"]').fill('monospace');
    await waitFont(page, 'body', 'serif');
    await page.reload();
    await waitFont(page, 'body', 'serif');
    const restoredSession = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await waitFont(restoredSession, '.convo code', '"Cascadia Code"');
    await page.locator('a.settings-page-link').first().evaluate(a => a.click());
    await page.locator('#workflow-settings-card > iframe').waitFor();
    const reloadedSettings = await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    await reloadedSettings.locator('[data-settings-section="appearance"]').click();
    await reloadedSettings.locator('[data-appearance-view="1"]').waitFor();
    assert.equal(await reloadedSettings.locator('[data-font-input="ui"]').inputValue(), 'serif');
    assert.equal(await reloadedSettings.locator('[data-font-input="code"]').inputValue(), '"Cascadia Code"');
    assert.equal(await reloadedSettings.locator('[data-font-input="term"]').inputValue(), 'monospace');
    // Lazy check after fresh reload: opening Appearance does NOT call queryLocalFonts before user activates a picker.
    assert.equal(await reloadedSettings.evaluate(() => window.__localFontCalls), 0);

    // Reset all restores every area and disables reset-all button.
    await reloadedSettings.locator('[data-appearance-reset-all="1"]').click();
    assert.equal(await reloadedSettings.locator('[data-appearance-reset-all="1"]').isDisabled(), true);
    assert.deepEqual(await reloadedSettings.evaluate(k => JSON.parse(localStorage.getItem(k) || '{}'), storageKey), {});
    await waitFont(page, 'body', sans);

    assert.deepEqual(errors, []);
    await context.close();

    // Context 2: direct /settings?section=appearance with window.queryLocalFonts deleted.
    const noLocalCtx = await browser.newContext({viewport: {width: 1360, height: 1320}, locale: 'en-US', reducedMotion: 'reduce'});
    await noLocalCtx.addInitScript(() => {
      delete window.queryLocalFonts;
    });
    const noLocalPage = await noLocalCtx.newPage();
    noLocalPage.setDefaultTimeout(15000);
    const noLocalErrors = [];
    noLocalPage.on('pageerror', e => noLocalErrors.push(e.message));
    await noLocalPage.goto(base + '/settings?section=appearance');
    await noLocalPage.locator('#workflow-settings-card > iframe').waitFor();
    const directSettings = await (await noLocalPage.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    await directSettings.locator('[data-appearance-view="1"]').waitFor();
    assert.equal(await directSettings.locator('.sec-head h2').textContent(), 'Appearance');

    for (const area of areas) {
      assert.equal(await directSettings.locator(`[data-font-combo-toggle="${area}"]`).isHidden(), true);
    }
    const directUiInput = directSettings.locator('[data-font-input="ui"]');
    await directUiInput.click();
    await directUiInput.press('ArrowDown');
    await directUiInput.fill('serif');
    assert.equal(await directSettings.locator('#ap-font-listbox-ui').isHidden(), true);
    assert.equal(await directUiInput.getAttribute('aria-expanded'), 'false');
    assert.equal(await directSettings.evaluate(k => JSON.parse(localStorage.getItem(k) || '{}').ui, storageKey), 'serif');

    // Curated preset + reset still work cleanly without queryLocalFonts.
    await directSettings.locator('[data-font-area="ui"] [data-font-preset]').nth(1).click();
    await directSettings.locator('[data-font-reset="ui"]').click();
    assert.equal(await directUiInput.inputValue(), '');

    assert.deepEqual(noLocalErrors, []);
    await noLocalCtx.close();

    // Optional visual capture of live Appearance (Dark & Light) vs mockup (Dark & Light) at identical viewport.
    if (captureDir) {
      fs.mkdirSync(captureDir, {recursive: true});
      const capCtx = await browser.newContext({viewport: {width: 1360, height: 1320}, locale: 'en-US', reducedMotion: 'reduce'});
      await capCtx.addInitScript(() => {
        window.queryLocalFonts = async () => [{family: 'Inter'}, {family: 'JetBrains Mono'}];
      });
      const capPage = await capCtx.newPage();
      capPage.setDefaultTimeout(15000);
      await capPage.goto(base + '/settings?section=appearance');
      await capPage.locator('#workflow-settings-card > iframe').waitFor();
      const capSettings = await (await capPage.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
      await capSettings.locator('[data-appearance-view="1"]').waitFor();

      await capSettings.locator('[data-appearance-theme="dark"]').click();
      await capPage.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
      await capSettings.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
      await capPage.locator('#workflow-settings-card').screenshot({path: path.join(captureDir, 'live-dark.png')});

      await capSettings.locator('[data-appearance-theme="light"]').click();
      await capPage.waitForFunction(() => document.documentElement.dataset.theme === 'light');
      await capSettings.waitForFunction(() => document.documentElement.dataset.theme === 'light');
      await capPage.locator('#workflow-settings-card').screenshot({path: path.join(captureDir, 'live-light.png')});

      const mockupPath = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html');
      const mockPage = await capCtx.newPage();
      await mockPage.setViewportSize({width: 1360, height: 1320});
      await mockPage.goto(pathToFileURL(mockupPath).href);
      await mockPage.locator('main.stage[data-settings-view]').waitFor();
      await mockPage.locator('[data-quick-theme="dark"]').click();
      await mockPage.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
      await mockPage.locator('main.stage[data-settings-view]').screenshot({path: path.join(captureDir, 'mockup-dark.png')});

      await mockPage.locator('[data-quick-theme="light"]').click();
      await mockPage.waitForFunction(() => document.documentElement.dataset.theme === 'light');
      await mockPage.locator('main.stage[data-settings-view]').screenshot({path: path.join(captureDir, 'mockup-light.png')});
      await capCtx.close();
    }

    console.log('appearance UI nav/search/direct, 5-area presets/free-text/reset, invalid guard, lazy cached queryLocalFonts + ARIA keyboard, no-API fallback, reload persistence, and two-way theme sync: PASS');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exit(1);
});
