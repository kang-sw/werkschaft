// Run by TestHarnessInstructionsUIBrowser.
// Verifies the Settings harness instructions editor (set/disable/enable/reset at
// harness and model levels, sibling preservation, non-global read-only mode, 403
// in-row error handling) and the live session header pending/unknown badges.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [loginURL, replyID, ctrlURL, wtID] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      viewport: { width: 1360, height: 1000 },
      locale: 'en-US',
      serviceWorkers: 'block',
    });
    const page = await context.newPage();
    page.setDefaultTimeout(10000);

    const pageErrors = [];
    const postPayloads = [];
    page.on('pageerror', err => pageErrors.push(err.stack || err.message));
    page.on('request', req => {
      const url = new URL(req.url());
      if (url.pathname === '/api/config/harness-instructions' && req.method() === 'POST') {
        postPayloads.push(req.postDataJSON());
      }
    });

    // 1. Open Settings at global scope, prompts section.
    await page.goto(loginURL);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');

    // Select the harness instructions prompt point in the prompt-picker.
    const pointBtn = frame.locator('[data-settings-prompt-point="agent.harness_instructions.*"]');
    await pointBtn.waitFor({ state: 'visible' });
    await pointBtn.click();

    const editor = frame.locator('[data-settings-harness-instructions="1"]');
    await editor.waitFor({ state: 'visible' });

    // Confirm shipped default is shown for codex and empty state for extension-fixture.
    const codexCard = editor.locator('section[data-hi-harness="codex"]');
    await codexCard.waitFor({ state: 'visible' });
    const codexHarness = codexCard.locator('[data-hi-level="harness"]');
    await codexHarness.locator('[data-hi-shipped="1"]').waitFor({ state: 'visible' });
    assert.equal(await codexHarness.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'shipped');
    assert.match(await codexHarness.locator('[data-hi-effective="1"]').textContent(), /announce completion/i);

    const extCard = editor.locator('section[data-hi-harness="extension-fixture"]');
    await extCard.waitFor({ state: 'visible' });
    assert.equal(await extCard.locator('[data-hi-level="harness"] [data-hi-level-state]').getAttribute('data-hi-level-state'), 'empty');

    // 2. Add two exact model entries under codex; verify invalid/duplicate validation.
    const addForm = codexCard.locator('[data-hi-add-model="codex"]');
    await addForm.locator('[data-hi-add-model-input="1"]').fill('  padded/model  ');
    await addForm.locator('[data-hi-add-model-submit="1"]').click();
    assert.match(await addForm.locator('[data-hi-add-status="1"]').textContent(), /exact model ID/i);

    const waitPost = () => page.waitForResponse(
      r => new URL(r.url()).pathname === '/api/config/harness-instructions' && r.request().method() === 'POST',
    );

    // Add sibling model A.
    let resP = waitPost();
    await addForm.locator('[data-hi-add-model-input="1"]').fill('vendor/model-alpha');
    await addForm.locator('[data-hi-add-model-text="1"]').fill('Alpha rules');
    await addForm.locator('[data-hi-add-model-submit="1"]').click();
    assert.equal((await resP).status(), 200);
    await codexCard.locator('[data-hi-model="vendor/model-alpha"]').waitFor({ state: 'visible' });

    // Duplicate exact model ID rejected client-side.
    await addForm.locator('[data-hi-add-model-input="1"]').fill('vendor/model-alpha');
    await addForm.locator('[data-hi-add-model-submit="1"]').click();
    assert.match(await addForm.locator('[data-hi-add-status="1"]').textContent(), /already exists/i);

    // Add sibling model B (used later for live model switch test too).
    resP = waitPost();
    await addForm.locator('[data-hi-add-model-input="1"]').fill('vendor/model-beta');
    await addForm.locator('[data-hi-add-model-text="1"]').fill('Beta rules');
    await addForm.locator('[data-hi-add-model-submit="1"]').click();
    assert.equal((await resP).status(), 200);
    await codexCard.locator('[data-hi-model="vendor/model-beta"]').waitFor({ state: 'visible' });

    // 3. Harness-level set -> disable -> enable -> reset; verify sibling models preserved throughout.
    resP = waitPost();
    await codexHarness.locator('[data-hi-textarea="1"]').fill('Custom codex harness');
    await codexHarness.locator('[data-hi-action="set"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal(await codexHarness.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'custom');
    assert.equal((await codexHarness.locator('[data-hi-effective="1"]').textContent()).trim(), 'Custom codex harness');

    resP = waitPost();
    await codexHarness.locator('[data-hi-action="disable"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal(await codexHarness.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'disabled');
    await codexHarness.locator('[data-hi-effective-disabled="1"]').waitFor({ state: 'visible' });

    resP = waitPost();
    await codexHarness.locator('[data-hi-action="enable"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal(await codexHarness.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'custom');
    assert.equal((await codexHarness.locator('[data-hi-effective="1"]').textContent()).trim(), 'Custom codex harness');

    resP = waitPost();
    await codexHarness.locator('[data-hi-action="reset"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal(await codexHarness.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'shipped');

    // Sibling models A and B must still be present and untouched after harness reset.
    await codexCard.locator('[data-hi-model="vendor/model-alpha"]').waitFor({ state: 'visible' });
    await codexCard.locator('[data-hi-model="vendor/model-beta"]').waitFor({ state: 'visible' });

    // 4. Model-level set -> disable -> enable -> reset on model-alpha; verify model-beta preserved.
    const modelAlpha = codexCard.locator('[data-hi-model="vendor/model-alpha"]');
    resP = waitPost();
    await modelAlpha.locator('[data-hi-textarea="1"]').fill('Alpha v2');
    await modelAlpha.locator('[data-hi-action="set"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal((await modelAlpha.locator('[data-hi-effective="1"]').textContent()).trim(), 'Alpha v2');

    resP = waitPost();
    await modelAlpha.locator('[data-hi-action="disable"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal(await modelAlpha.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'disabled');

    resP = waitPost();
    await modelAlpha.locator('[data-hi-action="enable"]').click();
    assert.equal((await resP).status(), 200);
    assert.equal(await modelAlpha.locator('[data-hi-level-state]').getAttribute('data-hi-level-state'), 'custom');

    resP = waitPost();
    await modelAlpha.locator('[data-hi-action="reset"]').click();
    assert.equal((await resP).status(), 200);
    await modelAlpha.waitFor({ state: 'detached' });

    // Sibling model-beta stays completely intact.
    const modelBeta = codexCard.locator('[data-hi-model="vendor/model-beta"]');
    await modelBeta.waitFor({ state: 'visible' });
    assert.equal((await modelBeta.locator('[data-hi-effective="1"]').textContent()).trim(), 'Beta rules');

    // Verify every single POST was field-level only (never sent sibling maps or unexpected text).
    assert.equal(postPayloads.length, 10, `expected 10 POST payloads, got ${postPayloads.length}`);
    for (const p of postPayloads) {
      assert.equal(typeof p.harness, 'string');
      assert.equal('models' in p, false, 'request must never send whole models map');
      assert.equal('level' in p, false, 'request must never send whole level object');
      if (p.action === 'set') assert.equal(typeof p.text, 'string');
      else assert.equal('text' in p, false, `non-set action ${p.action} must omit text`);
    }

    // 5. Verify 403 error renders in-row without losing unsaved textarea draft.
    await page.route('**/api/config/harness-instructions', route => {
      if (route.request().method() === 'POST') {
        return route.fulfill({
          status: 403,
          contentType: 'application/json',
          body: JSON.stringify({ error: { code: 'forbidden', message: 'Forbidden' } }),
        });
      }
      return route.continue();
    });
    await codexHarness.locator('[data-hi-textarea="1"]').fill('Unsaved on 403');
    await codexHarness.locator('[data-hi-action="set"]').click();
    const errEl = codexHarness.locator('[data-hi-status="1"].err');
    await errEl.waitFor({ state: 'visible' });
    assert.notEqual((await errEl.textContent()).trim(), '');
    assert.equal(await codexHarness.locator('[data-hi-textarea="1"]').inputValue(), 'Unsaved on 403');
    await page.unroute('**/api/config/harness-instructions');

    // 6. Non-global scope renders read-only with Global-only banner and Edit in Global button.
    await page.goto(`${origin}/settings?scope=project&section=prompts&worktree=${encodeURIComponent(wtID)}`);
    const frameProj = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await frameProj.locator('[data-settings-prompt-point="agent.harness_instructions.*"]').click();
    const roEditor = frameProj.locator('[data-settings-harness-instructions="1"][data-hi-scope="project"]');
    await roEditor.waitFor({ state: 'visible' });
    await roEditor.locator('[data-hi-global-only-banner="1"]').waitFor({ state: 'visible' });
    assert.equal(await roEditor.locator('[data-hi-action]').count(), 0);
    await roEditor.locator('[data-hi-edit-global="1"]').click();
    await frameProj.locator('[data-settings-harness-instructions="1"][data-hi-scope="global"]').waitFor({ state: 'visible' });

    // 7. Session page badge states + live SSE update without reload.
    const sessionPage = await context.newPage();
    sessionPage.setDefaultTimeout(10000);
    sessionPage.on('pageerror', err => pageErrors.push(err.stack || err.message));
    await sessionPage.goto(`${origin}/s/${replyID}`);
    await sessionPage.locator('#r-head').waitFor({ state: 'visible' });
    // Initially current: no hi-chip.
    assert.equal(await sessionPage.locator('#r-head .hi-chip').count(), 0);

    // Perform a real Settings POST (edit codex harness) from the Settings tab;
    // the session page must swap #r-head live over SSE without reloading!
    const editRes = waitPost();
    const codexH2 = frameProj.locator('section[data-hi-harness="codex"] [data-hi-level="harness"]');
    await codexH2.locator('[data-hi-textarea="1"]').fill('Live edit from settings');
    await codexH2.locator('[data-hi-action="set"]').click();
    assert.equal((await editRes).status(), 200);

    const pendingHarnessChip = sessionPage.locator('#r-head .hi-chip.is-pending[data-hi-state="pending"][data-hi-stale="harness"]');
    await pendingHarnessChip.waitFor({ state: 'visible' });
    assert.match(await pendingHarnessChip.textContent(), /Harness instructions pending/i);

    // Simulate a live model switch to vendor/model-beta (which has custom model rules)
    // and verify the badge updates live to show both stale levels + applied_model.
    const swRes = await fetch(ctrlURL, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action: 'switch_model', model: 'vendor/model-beta' }),
    });
    assert.equal(swRes.status, 200);
    const pendingBothChip = sessionPage.locator('#r-head .hi-chip.is-pending[data-hi-stale="harness,model"][data-hi-applied-model="vendor/model-initial"]');
    await pendingBothChip.waitFor({ state: 'visible' });
    assert.match(await pendingBothChip.textContent(), /vendor\/model-initial/);

    // Simulate unknown state and verify the unknown badge stays attached but hidden.
    const unkRes = await fetch(ctrlURL, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action: 'unknown' }),
    });
    assert.equal(unkRes.status, 200);
    const unknownChip = sessionPage.locator('#r-head .hi-chip.is-unknown[data-hi-state="unknown"]');
    await unknownChip.waitFor({ state: 'attached' });
    await unknownChip.waitFor({ state: 'hidden' });
    assert.match(await unknownChip.textContent(), /Instructions not verified/i);

    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join('\n')}`);
    console.log('harness-instructions browser acceptance: PASS');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
