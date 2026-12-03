// Run by TestOnboardingSettingsCompactionBrowser against a live wsdashboard.Daemon
// with a real git repository. Verifies /settings?section=compaction through
// buildCompactionWidget across:
//   1. per-harness bucket ("claude") edit + "*" isolation
//   2. real provenance drawer (.layer-drawer) toggle and layer-chain display
//   3. per-key reset-to-inherit (.reset-btn)
//   4. writable project scope edit + untouched sibling preservation + reset
//   5. repo-proposal draft queue (.is-draft / .origin-pill.draft) and discard
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [login, wsID, wtID, sessionID] = process.argv.slice(2);
const origin = new URL(login).origin;

function snapEntry(snap, key, harness) {
  return (snap.entries || []).find(e => e.key === key && (!harness || (e.selectors && e.selectors.harness === harness)));
}

function layerVal(entry, scope) {
  const layer = entry && (entry.layers || []).find(l => l.scope === scope && l.present);
  return layer ? layer.value : undefined;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, reducedMotion: 'reduce' });
  await context.route(url => url.origin === origin && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await context.route(url => url.origin === origin && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/account/status', route =>
    route.fulfill({ json: { harness_auth: [], pi_runtime: { installed: false } } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/brain', route =>
    route.fulfill({ json: { replyId: '', ready: false } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/agents', route =>
    route.fulfill({ json: { resolved_agents: {} } }));
  await context.route(url => url.origin === origin && url.pathname === '/support/choices', route =>
    route.fulfill({ json: { harnesses: [] } }));
  const problems = [];
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    page.on('pageerror', err => problems.push('pageerror: ' + err.message));
    page.on('response', res => {
      if (res.status() >= 400) problems.push('http ' + res.status() + ': ' + res.url());
    });
    page.on('console', msg => {
      if (msg.type() === 'error') problems.push('console.error: ' + msg.text());
    });

    const frame = () => page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const widget = () => frame().locator('[data-cmp-widget="1"]');
    const softField = () => widget().locator('[data-config-key="compaction.lead_advisory"]');
    const hardField = () => widget().locator('[data-config-key="compaction.lead_hard"]');
    const softInput = () => softField().locator('[data-cmp-input="soft"]');
    const hardInput = () => hardField().locator('[data-cmp-input="hard"]');

    await page.goto(login);
    await widget().waitFor();

    // 1. Per-harness bucket ("claude") edit leaves "*" bucket untouched.
    await frame().locator('.compaction-buckets [data-settings-bucket="claude"]').click();
    await frame().locator('[data-config-key="compaction.lead_advisory"] .cmp-key-code', { hasText: 'compaction.lead_advisory.claude' }).waitFor();
    await softInput().focus();
    await softInput().fill('175');
    const [claudeSetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST'),
      softInput().press('Enter')
    ]);
    assert.equal(claudeSetResp.status(), 200);
    const claudeReq = claudeSetResp.request().postDataJSON();
    assert.deepEqual(
      { scope: claudeReq.scope, target: claudeReq.target, key: claudeReq.key, selectors: claudeReq.selectors, value: claudeReq.value },
      { scope: 'global', target: '', key: 'compaction.lead_advisory', selectors: { harness: 'claude' }, value: '70%|175k' }
    );
    const globalSnap1 = await (await page.request.get(origin + '/api/config/snapshot?scope=global')).json();
    assert.equal(layerVal(snapEntry(globalSnap1, 'compaction.lead_advisory', 'claude'), 'global'), '70%|175k');
    assert.equal(layerVal(snapEntry(globalSnap1, 'compaction.lead_advisory', '*'), 'global'), undefined, '"*" bucket remains untouched');
    assert.equal(await frame().locator('.compaction-buckets [data-settings-bucket="claude"]').getAttribute('data-bucket-override'), 'own');

    // 2. Real provenance drawer renders and expands on origin pill click.
    await softField().locator('[data-settings-origin-pill]').click();
    const drawer = softField().locator('.layer-drawer');
    await drawer.waitFor({ state: 'visible' });
    assert.match(await drawer.locator('.layer-chain .is-winner').textContent(), /70%\|175k/);

    // 3. Per-key reset-to-inherit removes the claude global override.
    const [claudeResetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST'),
      softField().locator('.reset-btn').click()
    ]);
    assert.equal(claudeResetResp.status(), 200);
    const globalSnap2 = await (await page.request.get(origin + '/api/config/snapshot?scope=global')).json();
    assert.equal(layerVal(snapEntry(globalSnap2, 'compaction.lead_advisory', 'claude'), 'global'), undefined);
    assert.equal(await softInput().inputValue(), '180');

    // 4. Writable project scope: edit soft only, preserve untouched hard sibling, then reset.
    await page.goto(origin + '/settings?scope=project&target=' + encodeURIComponent(wsID) + '&worktree=' + encodeURIComponent(wtID) + '&session=' + encodeURIComponent(sessionID) + '&section=compaction');
    await widget().waitFor();
    await frame().locator('.compaction-buckets [data-settings-bucket="*"]').click();
    await softInput().focus();
    await softInput().fill('165');
    const [projSetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST'),
      softInput().press('Enter')
    ]);
    assert.equal(projSetResp.status(), 200);
    const projReq = projSetResp.request().postDataJSON();
    assert.deepEqual(
      { scope: projReq.scope, target: projReq.target, key: projReq.key, selectors: projReq.selectors, value: projReq.value },
      { scope: 'project', target: wsID, key: 'compaction.lead_advisory', selectors: { harness: '*' }, value: '70%|165k' }
    );
    const projSnap1 = await (await page.request.get(origin + '/api/config/snapshot?scope=project&target=' + encodeURIComponent(wsID))).json();
    assert.equal(layerVal(snapEntry(projSnap1, 'compaction.lead_advisory', '*'), 'project'), '70%|165k');
    assert.equal(layerVal(snapEntry(projSnap1, 'compaction.lead_hard', '*'), 'project'), undefined, 'untouched hard sibling not written at project scope');
    assert.equal(await widget().locator('[data-cmp-stored-chip]').textContent(), '70%|165k · 80%|250k');

    const [projResetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST'),
      softField().locator('.reset-btn').click()
    ]);
    assert.equal(projResetResp.status(), 200);
    const projSnap2 = await (await page.request.get(origin + '/api/config/snapshot?scope=project&target=' + encodeURIComponent(wsID))).json();
    assert.equal(layerVal(snapEntry(projSnap2, 'compaction.lead_advisory', '*'), 'project'), undefined);
    assert.equal(await softInput().inputValue(), '180');

    // 4b. Queued sibling edit drains to project scope (not global) after switching to Companion mid-flight.
    let firstSaveHeld;
    let releaseFirstSave;
    const firstSaveHeldPromise = new Promise(resolve => { firstSaveHeld = resolve; });
    const projSetBodies = [];
    const holdFirstSet = async route => {
      const req = route.request();
      if (req.method() !== 'POST') return route.continue();
      const body = req.postDataJSON();
      projSetBodies.push({ scope: body.scope, target: body.target, key: body.key, value: body.value });
      if (projSetBodies.length === 1) {
        firstSaveHeld();
        await new Promise(resolve => { releaseFirstSave = resolve; });
      }
      await route.continue();
    };
    await page.route(url => url.origin === origin && url.pathname === '/api/config/set', holdFirstSet);
    await softInput().focus();
    await softInput().fill('100');
    await softInput().press('Enter');
    await firstSaveHeldPromise;
    await hardInput().focus();
    await hardInput().fill('190');
    await hardInput().press('Enter');
    assert.equal(projSetBodies.length, 1, 'hard edit queues behind in-flight soft save');
    await frame().locator('[data-settings-section="companion"]').click();
    await frame().locator('[data-settings-section="companion"][aria-current="true"]').waitFor();
    const hardSetDone = page.waitForResponse(r =>
      r.url().includes('/api/config/set') && r.request().method() === 'POST' && r.request().postDataJSON().key === 'compaction.lead_hard'
    );
    releaseFirstSave();
    const hardSetResp = await hardSetDone;
    assert.equal(hardSetResp.status(), 200);
    await page.unroute(url => url.origin === origin && url.pathname === '/api/config/set', holdFirstSet);
    assert.deepEqual(projSetBodies, [
      { scope: 'project', target: wsID, key: 'compaction.lead_advisory', value: '70%|100k' },
      { scope: 'project', target: wsID, key: 'compaction.lead_hard', value: '80%|190k' }
    ]);
    const globalSnapAfter = await (await page.request.get(origin + '/api/config/snapshot?scope=global')).json();
    assert.equal(layerVal(snapEntry(globalSnapAfter, 'compaction.lead_advisory', '*'), 'global'), undefined);
    assert.equal(layerVal(snapEntry(globalSnapAfter, 'compaction.lead_hard', '*'), 'global'), undefined);
    const projSnapAfter = await (await page.request.get(origin + '/api/config/snapshot?scope=project&target=' + encodeURIComponent(wsID))).json();
    assert.equal(layerVal(snapEntry(projSnapAfter, 'compaction.lead_advisory', '*'), 'project'), '70%|100k');
    assert.equal(layerVal(snapEntry(projSnapAfter, 'compaction.lead_hard', '*'), 'project'), '80%|190k');
    await frame().locator('[data-settings-section="compaction"]').click();
    await widget().waitFor();
    for (const field of [softField(), hardField()]) {
      const [resetResp] = await Promise.all([
        page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST'),
        field.locator('.reset-btn').click()
      ]);
      assert.equal(resetResp.status(), 200);
    }

    // 5. Repo-proposal draft and discard in repo scope (no /api/config/set POST).
    let repoWrites = 0;
    page.on('request', req => {
      if (req.url().includes('/api/config/set') || req.url().includes('/api/config/reset')) repoWrites++;
    });
    await page.goto(origin + '/settings?scope=repo&target=' + encodeURIComponent(wtID) + '&worktree=' + encodeURIComponent(wtID) + '&session=' + encodeURIComponent(sessionID) + '&section=compaction');
    await widget().waitFor();
    await softInput().focus();
    await softInput().fill('155');
    await softInput().press('Enter');
    await softField().locator('.settings-draft-discard').waitFor();
    assert.notEqual(await softField().getAttribute('data-settings-draft'), null);
    assert.ok(await softField().locator('.origin-pill.draft').isVisible());
    const drafts = await page.evaluate(target => [...window.wsSettingsRepoDrafts.get(target).values()], wtID);
    assert.deepEqual(drafts.map(d => ({ key: d.key, action: d.action, value: d.value, selectors: d.selectors })), [{
      key: 'compaction.lead_advisory',
      action: 'set',
      value: '70%|155k',
      selectors: { harness: '*' }
    }]);
    assert.equal(repoWrites, 0, 'repo proposal draft queues locally without calling /api/config/set');

    await softField().locator('.settings-draft-discard').click();
    await softField().locator('.settings-draft-discard').waitFor({ state: 'detached' });
    assert.equal(await softField().getAttribute('data-settings-draft'), null);
    assert.equal(await softInput().inputValue(), '180');
    const remaining = await page.evaluate(target => window.wsSettingsRepoDrafts.get(target)?.size || 0, wtID);
    assert.equal(remaining, 0);

    // 5b. Queued repo-proposal sibling edit drains into repo drafts (zero /api/config/set) after switching to Companion mid-flight.
    await widget().evaluate(() => {
      const s = document.querySelector('[data-config-key="compaction.lead_advisory"] [data-cmp-input="soft"]');
      s.value = '155';
      s.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
      const h = document.querySelector('[data-config-key="compaction.lead_hard"] [data-cmp-input="hard"]');
      h.value = '220';
      h.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
      document.querySelector('[data-settings-section="companion"]').click();
    });
    await frame().locator('[data-settings-section="companion"][aria-current="true"]').waitFor();
    await page.waitForFunction(target => (window.wsSettingsRepoDrafts.get(target)?.size || 0) === 2, wtID);
    const repoQueuedDrafts = await page.evaluate(target => [...window.wsSettingsRepoDrafts.get(target).values()], wtID);
    assert.deepEqual(
      repoQueuedDrafts.map(d => ({ key: d.key, action: d.action, value: d.value, selectors: d.selectors })),
      [
        { key: 'compaction.lead_advisory', action: 'set', value: '70%|155k', selectors: { harness: '*' } },
        { key: 'compaction.lead_hard', action: 'set', value: '80%|220k', selectors: { harness: '*' } }
      ]
    );
    assert.equal(repoWrites, 0, 'queued repo-proposal sibling never bypasses extension.submit to /api/config/set');
    await frame().locator('[data-settings-section="compaction"]').click();
    await widget().waitFor();
    await frame().locator('[data-settings-proposal-action="clear"]').click();
    await page.waitForFunction(target => (window.wsSettingsRepoDrafts.get(target)?.size || 0) === 0, wtID);

    assert.deepEqual(problems, [], 'zero console/page errors');
    console.log('settings compaction widget: ok');
  } catch (err) {
    if (problems.length) console.error('BROWSER PROBLEMS:\n' + problems.join('\n'));
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exit(1);
});
