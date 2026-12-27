
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const [login, enabled] = process.argv.slice(2);
const captureDir = process.env.WS_IA_REORG_CAPTURES || '';
(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    const page = await browser.newPage({viewport: {width: 1440, height: 960}, locale: 'en-US', reducedMotion: 'reduce'});
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(login);
    const origin = new URL(page.url()).origin;
    const frame = () => page.frameLocator('#workflow-settings-card > iframe');
    const nav = name => frame().locator('[data-settings-section="' + name + '"]');
    const row = key => frame().locator('[data-config-key="' + key + '"]');
    const search = () => frame().locator('[data-settings-search]');
    const open = async section => {
      await page.goto(origin + '/settings?section=' + section);
      await frame().locator('[data-settings-section][aria-current=true]').waitFor();
    };
    const shot = async name => { if (captureDir) await page.screenshot({path: path.join(captureDir, name)}); };
    const pick = async section => { await nav(section).click(); await nav(section).and(frame().locator('[aria-current=true]')).waitFor(); };
    const query = async text => { if (!await search().isVisible()) await pick('workflow'); await search().fill(text); await frame().locator('[data-search-results]').waitFor(); };
    const jump = async key => {
      await query(key);
      await frame().locator('[data-search-hit-key="' + key + '"]').click();
      assert.equal(await search().inputValue(), '');
    };
    const seed = await page.request.post(origin + '/api/config/set', {
      headers: {Origin: origin},
      data: {scope: 'global', key: 'compaction.lead_hard', selectors: {harness: '*'}, value: '77%|250k'}
    });
    assert.equal(seed.status(), 200);
    await page.goto(origin + '/settings');
    await nav(enabled === 'true' ? 'account' : 'http_auth').and(frame().locator('[aria-current=true]')).waitFor();
    await open('workflow');
    await shot('live-1440-workflow.png');
    const sections = ['account','http_auth','voice','tiers','tier_routing','agents','workflow','execution','compaction','review','prompts','appearance','scenery','companion','companion_avatars','companion_soul','hosted','adapters','extensions','about'];
    const present = enabled === 'true' ? sections : sections.filter(s => s !== 'account' && s !== 'voice');
    assert.deepEqual(await frame().locator('[data-settings-section]').evaluateAll(ns => ns.map(n => n.dataset.settingsSection)), present);
    // The HTTP Auth Store has its own file, so its group stays without account credentials.
    assert.equal(await frame().locator('.snav-group-lbl').count(), 6);
    assert.deepEqual(await frame().locator('[data-settings-nav-group]').evaluateAll(ns => ns.map(n => n.dataset.settingsNavGroup).slice(0, 3)), ['account-auth', 'agents-models', 'workflow']);
    await open('appearance');
    await nav('appearance').and(frame().locator('[aria-current=true]')).waitFor();
    assert.equal(await frame().locator('.sec-head h2').textContent(), 'Appearance');
    assert.equal(await frame().locator('[data-config-key]').count(), 0);
    assert.equal(await nav('appearance').locator('.cnt').textContent(), '');
    assert.equal(await nav('appearance').locator('.dot.none').count(), 1);
    for (const sec of ['workflow','execution','review','agents','adapters']) {
      await pick(sec);
      assert(await frame().locator('.sgroup-head').count() > 0, sec);
    }
    await pick('execution');
    await frame().locator('[data-subgroup=worktree] [data-config-key^="worktree.profile."]').first().waitFor();
    await pick('agents');
    await frame().locator('[data-subgroup=delegation] [data-config-key^="agent.profile."]').first().waitFor();
    await pick('workflow');
    assert.equal(await row('workflow.profile').count(), 0);
    await query('workflow.profile');
    assert.equal(await frame().locator('[data-search-hit-key^="workflow.profile"]').count(), 0);
    await search().press('Escape');
    assert.equal(await search().inputValue(), '');
    await query('compaction');
    await shot('live-1440-search.png');
    assert(await frame().locator('.search-sec').count() > 1);
    assert(await frame().locator('mark.qhit').count() > 0);
    assert(await frame().locator('.search-sec-cnt').count() > 1);
    assert(await frame().locator('.snav-btn.is-match').count() > 0);
    assert(await frame().locator('.snav-btn.is-dimmed').count() > 0);
    for (const key of ['dashboard.lang_seeded','claude.exec_cutover_enabled']) {
      await jump(key);
      await row(key).and(frame().locator('.krow-jump')).waitFor();
      await nav('adapters').and(frame().locator('[aria-current=true]')).waitFor();
      assert.match(await frame().locator('.subtab[aria-pressed=true]').textContent(), key.startsWith('dashboard') ? /Dashboard/ : /Claude/);
    }
    await jump('dashboard.lang_seeded');
    const dashboardCount = await frame().locator('body').evaluate(() =>
      window.WsSettingsCatalog.filter(spec => spec.section === 'dashboard' && !spec.surface).length);
    assert.equal(await frame().locator('.subtab[aria-pressed=true] .scnt').textContent(), String(dashboardCount));
    await frame().locator('[data-subgroup=dash-notify] [data-config-key="dashboard.lang_seeded"]').waitFor();
    assert.equal(await frame().locator('[data-config-key^="dashboard.voice_"],[data-config-key="dashboard.extension_sources"]').count(), 0);
    await jump('dashboard.extension_sources');
    await nav('extensions').and(frame().locator('[aria-current=true]')).waitFor();
    for (const [key, sec, sel] of [
      ['dashboard.companion_soul', 'companion_soul', '[data-config-key="dashboard.companion_soul"].krow-jump'],
      ['dashboard.companion_soul_dir', 'companion_soul', '[data-config-key="dashboard.companion_soul_dir"].krow-jump'],
      ['dashboard.companion_sources', 'companion_avatars', '[data-companion-group="sources"].krow-jump'],
      ['dashboard.companion_pack', 'companion_avatars', '[data-companion-avatar-hero="1"].krow-jump']
    ]) {
      await query(key);
      assert.equal(await frame().locator('[data-search-hit-key="' + key + '"]').getAttribute('data-search-hit-section'), sec);
      await frame().locator('[data-search-hit-key="' + key + '"]').click();
      await nav(sec).and(frame().locator('[aria-current=true]')).waitFor();
      await frame().locator('[data-companion-settings-panel][data-subpage="' + sec + '"]').waitFor();
      if (key === 'dashboard.companion_soul_dir') await frame().locator('[data-companion-memory-tab="sync"][aria-selected="true"]').waitFor();
      await frame().locator(sel).waitFor();
    }
    for (const term of ['voice', 'dashboard.voice_mode']) {
      await query(term);
      const hits = frame().locator('[data-search-hit-section=voice]');
      if (enabled === 'true') {
        assert(await hits.count() > 0);
        await hits.first().click();
        await frame().locator('.voice-panel').waitFor();
      } else assert.equal(await hits.count(), 0);
    }
    await open('profiles');
    await nav('execution').and(frame().locator('[aria-current=true]')).waitFor();
    for (const slot of ['lead_advisory','lead_hard','worker_advisory','worker_hard']) {
      const key = 'compaction.' + slot;
      await jump(key);
      await row(key).and(frame().locator('.krow-jump')).waitFor();
      await frame().locator('[data-cmp-role="' + slot.split('_')[0] + '"][aria-selected=true]').waitFor();
      assert(await row(key).evaluate(n => { const r = n.getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight; }));
    }
    const field = row('compaction.worker_hard');
    const response = page.waitForResponse(r => r.url().endsWith('/api/config/set') && r.request().method() === 'POST');
    await field.locator('.cmp-num-input').fill('510');
    await field.locator('.cmp-num-input').press('Enter');
    const saved = await response;
    assert.equal(saved.status(), 200);
    assert.equal(saved.request().postDataJSON().key, 'compaction.worker_hard');
    await open('compaction');
    await frame().locator('[data-cmp-role=worker]').click();
    assert.equal(await field.locator('.cmp-num-input').inputValue(), '510');
    await shot('live-1440-compaction.png');
    for (const key of ['lead_mode','worker_mode','native_fallback_percent']) await row('compaction.' + key).waitFor();
    await frame().locator('.compaction-buckets .bucket-seg').waitFor();

    await field.locator('[data-settings-origin-pill]').click();
    await field.locator('.layer-drawer').waitFor();
    const reset = page.waitForResponse(r => r.url().endsWith('/api/config/reset'));
    await field.locator('.reset-btn:not(.placeholder)').click();
    assert.equal((await reset).status(), 200);
    await open('compaction');
    await frame().locator('[data-cmp-role=lead]').click();
    await row('compaction.lead_hard').locator('[data-cmp-legacy]').waitFor();
    assert.match(await row('compaction.lead_hard').locator('[data-cmp-legacy]').textContent(), /77%/);
    await frame().locator('.compaction-buckets [data-settings-bucket=claude]').click();
    const harnessField = row('compaction.worker_hard');
    await frame().locator('[data-cmp-role=worker]').click();
    const harnessSave = page.waitForResponse(r => r.url().endsWith('/api/config/set'));
    await harnessField.locator('.cmp-num-input').fill('520');
    await harnessField.locator('.cmp-num-input').press('Enter');
    const harnessResponse = await harnessSave;
    assert.equal(harnessResponse.status(), 200);
    assert.equal(harnessResponse.request().postDataJSON().selectors.harness, 'claude');

    // M-01: searching agents.tier highlights the tier matrix card, not .sec-head
    await jump('agents.tier');
    await frame().locator('.tier-group.krow-jump').waitFor();
    assert.equal(await frame().locator('.sec-head.krow-jump').count(), 0);

    // F-03: filtered cross-section search jump activates matching harness bucket
    for (const [k, v] of [['compaction.idle_nudge_seconds', '900'], ['workflow.whiteboard_enabled', 'on']]) {
      const ovRes = await page.request.post(origin + '/api/config/set', {
        headers: {Origin: origin},
        data: {scope: 'global', key: k, selectors: {harness: 'codex'}, value: v}
      });
      assert.equal(ovRes.status(), 200);
    }
    await open('compaction');
    await frame().locator('.compaction-buckets [data-settings-bucket="*"]').click();
    await frame().locator('[data-settings-filters] button').nth(1).click();
    await jump('compaction.idle_nudge_seconds');
    await row('compaction.idle_nudge_seconds').and(frame().locator('.krow-jump')).waitFor();
    await frame().locator('[data-bucket-key="compaction"][data-settings-bucket="codex"][aria-pressed="true"]').waitFor();
    await jump('workflow.whiteboard_enabled');
    await row('workflow.whiteboard_enabled').and(frame().locator('.krow-jump')).waitFor();
    await frame().locator('[data-bucket-key="workflow.whiteboard_enabled"][data-settings-bucket="codex"][aria-pressed="true"]').waitFor();
    await frame().locator('[data-settings-filters] button').nth(0).click();

    await page.setViewportSize({width: 960, height: 800});
    await search().waitFor();
    for (const sec of ['workflow','execution','compaction','review']) {
      await pick(sec);
      if (sec === 'workflow') await shot('live-960-workflow.png');
      assert(await frame().locator('html').evaluate(n => n.scrollWidth <= n.clientWidth), sec + ' overflow');
    }
    const {homeFrame, toc} = require('./onboarding-browser-helpers.cjs')(origin, '');
    await page.goto(origin + '/');
    let home = await homeFrame(page);
    for (const [chapter, section] of [['compaction','compaction'],['worktree','execution'],['review-gates','review']]) {
      await toc(home, chapter).click();
      const link = home.locator('[data-onboarding-settings-link]');
      assert.equal(await link.getAttribute('data-href'), '/settings?section=' + section);
      await link.click();
      await nav(section).and(frame().locator('[aria-current=true]')).waitFor();
      await page.goto(origin + '/');
      home = await homeFrame(page);
    }
    assert.deepEqual(errors, []);
    console.log('PASS settings IA, search, widget persistence, tutorial links, responsive; account=' + enabled);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
