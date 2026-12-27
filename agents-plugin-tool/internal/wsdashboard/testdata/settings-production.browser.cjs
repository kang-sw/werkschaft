const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, selectedSession, siblingSession] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 960 }, locale: 'en-US' });
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const row = key => frame.locator('[data-config-key=' + JSON.stringify(key) + ']');
    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const origin = new URL(page.url()).origin;
    const api = origin + '/api/config/';
    const get = async (scope, context) => {
      const params = new URLSearchParams({scope, ...context});
      const response = await page.request.get(api + 'snapshot?' + params);
      assert.equal(response.status(), 200);
      return (await response.json()).entries;
    };
    const global = await get('global');
    for (const [adapter, count] of Object.entries({claude:13, agy:7, pi:0, dashboard:58})) {
      const keys = global.filter(entry => entry.key.startsWith(adapter + '.')).map(entry => entry.key);
      assert.equal(keys.length, count, adapter + ': ' + keys.join(' '));
    }
    assert.equal(global.find(e => e.key === 'dashboard.port').type, 'integer');
    const invalid = await page.request.post(api + 'set', {headers:{Origin:origin},
      data:{scope:'global', key:'dashboard.port', value:9000000}});
    assert.equal(invalid.status(), 400);

    // workflow.profile is hidden from Settings (surface=deprecated), so the save,
    // harness-bucket and reset flow runs on a visible harness-selector choice.
    await frame.locator('[data-settings-section=hosted]').click();
    const quota = row('agent.quota_continuation');
    await quota.locator('[data-settings-option=auto]').click();
    let mutation = page.waitForResponse(r => r.url() === api + 'set');
    await quota.locator('button[type=submit]').click();
    assert.equal((await mutation).status(), 200);
    await quota.locator('[data-settings-bucket=codex]').click();
    assert.equal(await quota.locator('[data-settings-option=auto]').getAttribute('aria-pressed'), 'true');
    await quota.locator('[data-settings-bucket="*"]').click();
    mutation = page.waitForResponse(r => r.url() === api + 'reset');
    await quota.locator('.reset-btn').click();
    assert.equal((await mutation).status(), 200);
    await quota.locator('[data-settings-bucket=codex]').click();
    assert.equal(await quota.locator('[data-settings-option=off]').getAttribute('aria-pressed'), 'true');

    const profileWrite = {scope:'global', key:'workflow.profile', selectors:{harness:'*'}};
    const orchestrated = await page.request.post(api + 'set', {headers:{Origin:origin},
      data:{...profileWrite, value:'orchestrate'}});
    assert.equal(orchestrated.status(), 200);
    assert((await orchestrated.json()).warnings.some(warning => warning.code === 'unverified_harness'));
    const restored = await page.request.post(api + 'reset', {headers:{Origin:origin}, data:profileWrite});
    assert.equal(restored.status(), 200);

    await frame.locator('[data-settings-close]').click();
    const gear = id => page.locator('[data-scope-entry=session][data-settings-target=' + JSON.stringify(id) + ']');
    // The rail is docked at this width and reveals a row's actions on hover.
    await page.locator('.rail .rs').filter({has: gear(selectedSession)}).hover();
    await gear(selectedSession).click();
    await (await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame()).waitForURL(url => url.searchParams.get('target') === selectedSession);
    const worktree = new URL(page.frames().find(f => f.url().includes('modal=1')).url()).searchParams.get('worktree');
    assert(worktree);
    const contextFor = sid => ({worktree, target:sid, session:sid});
    await frame.locator('[data-settings-section=workflow]').click();
    const language = row('workflow.lang');
    const input = language.locator('input[type=text]');
    await input.fill('Portuguese');
    mutation = page.waitForResponse(r => r.url() === api + 'set');
    await language.locator('button[type=submit]').click();
    assert.equal((await mutation).status(), 200);
    let entries = await get('session', contextFor(selectedSession));
    assert.equal(entries.find(e => e.key === 'workflow.lang').value, 'Portuguese');
    entries = await get('session', contextFor(siblingSession));
    assert.equal(entries.find(e => e.key === 'workflow.lang').value, 'English');
    mutation = page.waitForResponse(r => r.url() === api + 'reset');
    await language.locator('.reset-btn').click();
    assert.equal((await mutation).status(), 200);
    await input.waitFor();
    assert.equal(await input.inputValue(), 'English');

    await frame.locator('[data-settings-section=prompts]').click();
    await frame.locator('[data-settings-prompt-point="prompt.TicketHandlerPersistConfirmation"]').click();
    const prompt = row('prompt.TicketHandlerPersistConfirmation');
    assert.match(await prompt.locator('.seed-pre').textContent(), /the confirmation record/);
    const editor = prompt.locator('[data-settings-prompt-editor]');
    await editor.fill('Use <literal> terminology.');
    assert.match(await prompt.locator('[data-settings-prompt-diff]').textContent(), /\+ Use <literal> terminology\./);
    mutation = page.waitForResponse(r => r.url() === api + 'set');
    await prompt.locator('button[type=submit]').click();
    assert.equal((await mutation).status(), 200);
    const savedPrompt = (await get('session', contextFor(selectedSession))).find(e =>
      e.key === 'prompt.TicketHandlerPersistConfirmation' && e.selectors.harness === '*');
    assert.equal(savedPrompt.value, 'Use <literal> terminology.');
    await page.goto(origin + '/settings');
    await frame.locator('[data-settings-section=prompts]').click();
    const legacy = frame.locator('.preferences-legacy');
    const defaultSlot = frame.locator('[data-preference-slot=default] textarea');
    assert.equal(await defaultSlot.inputValue(), 'Shared legacy preference.');
    assert.match(await frame.locator('.preferences-preview-rows').textContent(), /Shared legacy preference\./);
    assert.equal(await legacy.locator('button').count(), 0, 'migration would mask the Codex preference');

    await frame.locator('[data-settings-prompt-point="prompt.UserPreferenceSection"]').click();
    const legacyPrompt = row('prompt.UserPreferenceSection');
    await legacyPrompt.locator('[data-settings-bucket=codex]').click();
    const legacyEditor = legacyPrompt.locator('[data-settings-prompt-editor]');
    assert.equal(await legacyEditor.inputValue(), 'Codex-only legacy preference.');
    await legacyEditor.fill('Updated Codex-only legacy preference.');
    assert.match(await legacyPrompt.locator('[data-settings-prompt-diff]').textContent(), /\+ Updated Codex-only legacy preference\./);
    mutation = page.waitForResponse(r => r.url() === api + 'set');
    await legacyPrompt.locator('button[type=submit]').click();
    assert.equal((await mutation).status(), 200);
    const withHarnessPreference = await get('global');
    assert.equal(withHarnessPreference.find(e => e.key === 'prompt.UserPreferenceSection' && e.selectors.harness === 'codex').value,
      'Updated Codex-only legacy preference.');
    assert.equal(withHarnessPreference.find(e => e.key === 'prompt.UserPreferenceSection' && e.selectors.harness === '*').value,
      'Shared legacy preference.');
    assert.equal(withHarnessPreference.find(e => e.key === 'preference.default')?.layers
      .find(layer => layer.scope === 'global').selected, undefined);

    await legacyPrompt.locator('[data-settings-bucket="*"]').click();
    mutation = page.waitForResponse(r => r.url() === api + 'reset');
    await legacyPrompt.locator('.reset-btn').click();
    assert.equal((await mutation).status(), 200);
    await legacyPrompt.locator('[data-settings-bucket=codex]').click();
    mutation = page.waitForResponse(r => r.url() === api + 'reset');
    await legacyPrompt.locator('.reset-btn').click();
    assert.equal((await mutation).status(), 200);
    await frame.locator('[data-settings-prompt-point="preference.*"]').click();
    await legacy.locator('button').waitFor();
    assert.equal(await defaultSlot.inputValue(), 'A preference saved before harness buckets.');
    mutation = page.waitForResponse(r => r.url() === api + 'reset');
    await legacy.locator('button').click();
    assert.equal((await mutation).status(), 200);
    await legacy.waitFor({state: 'hidden'});
    const migrated = await get('global');
    assert.equal(migrated.find(e => e.key === 'preference.default').value, 'A preference saved before harness buckets.');
    assert.equal(migrated.find(e => e.key === 'prompt.UserPreferenceSection' && e.selectors.harness === '*').layers
      .find(layer => layer.scope === 'global').present, false);
    assert.deepEqual(errors, []);
    console.log('Production manifests, bucket refresh, live session isolation and packaged prompt seeds verified.');
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
