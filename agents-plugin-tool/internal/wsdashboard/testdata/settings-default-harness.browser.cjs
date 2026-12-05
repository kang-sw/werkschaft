const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, s1, w1] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const page = await browser.newPage({viewport:{width:1440,height:960}});
    page.setDefaultTimeout(10000);
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(login);
    const base = new URL(page.url()).origin;
    const frame = () => page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const tab = name => frame().locator('[data-settings-section=' + name + ']');
    const closeDialog = async () => page.evaluate(() => { document.querySelector('#workflow-settings')?.close(); });
    const until = async (read, want, label) => {
      for (let i = 0; i < 100; i++) {
        if (await read() === want) return;
        await page.waitForTimeout(50);
      }
      assert.equal(await read(), want, label);
    };
    // Exercise defaults with live harness projections, including values that
    // the routing daemon intentionally excludes from its caller choices.
    let harness = '', saved = false;
    await page.route('**/api/config/snapshot?**', async route => {
      const response = await route.fetch();
      const body = await response.json();
      assert(response.ok(), JSON.stringify(body));
      delete body.session_harness;
      if (harness) body.session_harness = harness;
      const compactionKey = body.entries.find(entry => entry.key.startsWith('compaction.'))?.key;
      for (const entry of body.entries) {
        for (const layer of entry.layers) {
          if (layer.scope !== 'builtin') delete layer.selected;
          if (saved && (!entry.key.startsWith('compaction.') || entry.key === compactionKey) && entry.selectors.harness === harness && layer.scope === 'global') layer.selected = entry.value;
        }
      }
      await route.fulfill({response, json: body});
    });
    for (harness of ['claude', 'codex', 'agy', 'werk', 'pi-rpc', '']) {
      for (saved of [false, true]) {
        await closeDialog();
        await page.evaluate(() => localStorage.setItem('ws.settings.tierCaller', 'codex'));
        await page.goto(base + '/settings?scope=global&worktree=' + w1 + '&session=' + s1);
        await tab('workflow').waitFor();
        const pressed = key => frame().locator('[data-bucket-key="' + key + '"][' + (key === 'agents.tier' ? 'aria-selected' : 'aria-pressed') + '=true]');
        await until(() => pressed('workflow.whiteboard_enabled').getAttribute('data-settings-bucket'), saved && harness ? harness : '*', 'smart workflow bucket');
        await frame().locator('[data-bucket-key="workflow.whiteboard_enabled"][data-settings-bucket="codex"]').click();
        await until(() => pressed('workflow.whiteboard_enabled').getAttribute('data-settings-bucket'), 'codex', 'manual workflow bucket');
        await tab('compaction').click();
        await until(() => pressed('compaction').getAttribute('data-settings-bucket'), saved && harness ? harness : '*', 'shared compaction bucket');
        if (saved && harness) {
          const keys = await frame().locator('[data-config-key^="compaction."] .skey').allTextContents();
          assert(keys.length > 1 && keys.every(key => key.endsWith('.' + harness)), 'all compaction rows follow shared bucket');
        }
        await frame().locator('[data-bucket-key="compaction"][data-settings-bucket="*"]').click();
        await until(() => pressed('compaction').getAttribute('data-settings-bucket'), '*', 'manual compaction bucket');
        await tab('agents').click();
        await until(() => pressed('agents.tier').getAttribute('data-settings-bucket'), harness || 'claude', 'tier matrix session default');
        await frame().locator('[data-bucket-key="agents.tier"][data-settings-bucket="werk"]').click();
        await tab('workflow').click();
        await tab('agents').click();
        await until(() => pressed('agents.tier').getAttribute('data-settings-bucket'), 'werk', 'matrix manual choice');
        await tab('adapters').click();
        const expected = harness === 'agy' ? 'agy' : 'claude';
        // Adapter labels are localized, so inspect the adapter namespace rendered.
        await frame().locator('[data-config-key^="' + expected + '."]').first().waitFor();
        await frame().locator('.subtabs button').nth(2).click();
        await tab('workflow').click();
        await tab('adapters').click();
        await frame().locator('[data-config-key^="dashboard."]').first().waitFor();
        await tab('tier_routing').click();
        await frame().locator('[data-tier-routing] .node').first().waitFor();
        assert.equal(await frame().locator('[data-tier-caller], [data-tier-lead]').count(), 0, 'simulation selectors stay absent');
        const callerSub = await frame().locator('[data-tier-routing] [data-id="caller"] .tsub').textContent();
        assert.match(callerSub, /dynamic/i);
        assert.doesNotMatch(callerSub, /codex|claude|agy|werk|pi-rpc/i);
        await tab('workflow').click();
        await tab('tier_routing').click();
        await frame().locator('[data-tier-routing] .node').first().waitFor();
        assert.equal(await frame().locator('[data-tier-caller], [data-tier-lead]').count(), 0, 'simulation selectors remain absent after tab switch');
      }
    }
    assert.deepEqual(errors, []);
    console.log('Session harness defaults: harness-neutral tier routing, adapters, generic and shared Compaction buckets, tier matrix and manual persistence passed.');
  } finally { await browser.close(); }
})().catch(error => {console.error(error); process.exit(1);});
