// Settings in Chromium against the production config backend, routes and
// hashed assets. Run through TestSettingsProductionBrowser. Nothing here
// routes or mocks a Settings request: every snapshot, set and reset is the
// daemon's own answer.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, selectedSession, siblingSession, fixtureJSON] = process.argv.slice(2);
const { harnesses, codexSeed, captures } = JSON.parse(fixtureJSON);
const repoRoot = path.resolve(__dirname, '..', '..', '..', '..');

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 960 }, locale: 'en-US' });
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    const shots = [];
    const shot = async (target, name) => {
      if (!captures) return;
      const file = path.join(captures, name + '.png');
      await target.screenshot({ path: file });
      shots.push(file);
    };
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
    const post = (kind, data) => page.request.post(api + kind, {headers:{Origin:origin}, data});
    const global = await get('global');
    // Adapter rows are exactly the packaged manifests' declarations.
    const manifests = {claude:'config-manifest.json', agy:'agy-config-manifest.json', dashboard:'dashboard-config-manifest.json'};
    for (const [adapter, file] of Object.entries(manifests)) {
      const declared = JSON.parse(fs.readFileSync(path.join(repoRoot, 'agents-plugin-wsflow', file), 'utf8')).keys.map(k => k.key).sort();
      assert.ok(declared.length > 0 && declared.every(key => key.startsWith(adapter + '.')), file + ' declares ' + adapter + ' keys');
      assert.deepEqual(global.filter(entry => entry.key.startsWith(adapter + '.')).map(entry => entry.key).sort(), declared,
        adapter + ' rows match ' + file);
    }
    assert.equal(global.filter(entry => entry.key.startsWith('pi.')).length, 0, 'the retired pi adapter declares nothing');
    assert.equal(global.find(e => e.key === 'dashboard.port').type, 'integer');
    const invalid = await post('set', {scope:'global', key:'dashboard.port', value:9000000});
    assert.equal(invalid.status(), 400);

    // workflow.profile is a deprecated alias: inspectable and writable through
    // the API with its legacy harness buckets, but no Settings control.
    const catalog = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-settings-catalog.json'), 'utf8'));
    assert.equal(catalog.find(spec => spec.key === 'workflow.profile').surface, 'deprecated');
    await frame.locator('[data-settings-section=workflow]').click();
    await row('workflow.lang').waitFor();
    assert.equal(await row('workflow.profile').count(), 0, 'deprecated workflow.profile has no Settings row');
    const profileFor = async harness => (await get('global')).find(e => e.key === 'workflow.profile' && e.selectors.harness === harness);
    assert.equal((await profileFor('codex')).value, 'direct');
    let changed = await post('set', {scope:'global', key:'workflow.profile', selectors:{harness:'*'}, value:'orchestrate'});
    assert.equal(changed.status(), 200);
    assert.equal((await profileFor('codex')).value, 'orchestrate', 'the shared bucket reaches the codex bucket');
    changed = await post('reset', {scope:'global', key:'workflow.profile', selectors:{harness:'*'}});
    assert.equal(changed.status(), 200);
    assert.equal((await profileFor('codex')).value, 'direct');

    // A session gear lives in the rail of a session view (as in
    // settings-gear-scope.browser.cjs); the rail settles once the page loads.
    await frame.locator('[data-settings-close]').click();
    await page.locator('#workflow-settings').waitFor({state: 'hidden'});
    await page.goto(origin + '/s/' + siblingSession);
    await page.locator('iframe.sframe.on').first().waitFor({state: 'attached'});
    await page.locator('.rwt').first().waitFor({state: 'attached'});
    const gear = id => page.locator('[data-scope-entry=session][data-settings-target=' + JSON.stringify(id) + ']:visible').first();
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
      await page.locator('html.rail-open').waitFor();
    }
    // The session row reveals its gear (.d-rhover) on hover.
    await page.locator('.rail .rs:has([data-scope-entry=session][data-settings-target=' + JSON.stringify(selectedSession) + '])').first().hover();
    await gear(selectedSession).click();
    await (await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame()).waitForURL(url => url.searchParams.get('target') === selectedSession);
    const worktree = new URL(page.frames().find(f => f.url().includes('modal=1')).url()).searchParams.get('worktree');
    assert(worktree);
    await frame.locator('[data-settings-section=workflow]').click();
    const contextFor = sid => ({worktree, target:sid, session:sid});
    const language = row('workflow.lang');
    const input = language.locator('input[type=text]');
    await input.fill('Portuguese');
    let mutation = page.waitForResponse(r => r.url() === api + 'set');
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

    // ---- Harness instructions: the registered family, Global only --------
    const prefix = 'agent.harness_instructions.';
    const keys = harnesses.map(harness => prefix + harness).sort();
    const family = list => list.filter(entry => entry.key.startsWith(prefix));
    const preferenceRows = list => JSON.stringify(list.filter(entry =>
      entry.key.startsWith('preference.') || entry.key.startsWith('prompt.UserPreferenceSection')));
    const preferencesBefore = preferenceRows(migrated);
    const globalLayer = entry => entry.layers.find(layer => layer.scope === 'global');
    const instruction = async (harness, scope, context) =>
      (await get(scope || 'global', context)).find(entry => entry.key === prefix + harness);
    const shipped = harness => harness === 'codex' ? {text: codexSeed} : {};
    assert.ok(harnesses.includes('codex') && harnesses.length > 1, 'registered backends ' + harnesses);
    assert.deepEqual(family(migrated).map(entry => entry.key).sort(), keys, 'one row per registered backend, nothing else');
    for (const entry of family(migrated)) {
      const harness = entry.key.slice(prefix.length);
      assert.equal(entry.type, 'object', entry.key);
      assert.deepEqual(entry.selectors, {}, entry.key + ' has no harness buckets');
      assert.equal(entry.editable, true, entry.key);
      assert.equal(entry.disabled_reason || '', '', entry.key);
      assert.deepEqual(entry.default, shipped(harness), entry.key + ': only Codex ships text');
      assert.deepEqual(entry.value, entry.default, entry.key);
      assert.equal(globalLayer(entry).present, false, entry.key + ' starts without a Global edit');
    }

    const card = frame.locator('[data-settings-harness-instructions]');
    const article = harness => card.locator('article[data-hinstr-harness="' + harness + '"]');
    const level = (harness, model) => article(harness).locator(model === null
      ? '[data-hinstr-level=harness]' : '[data-hinstr-level=model][data-hinstr-model="' + model + '"]');
    const text = (harness, model) => level(harness, model).locator('textarea[data-hinstr-text]');
    const action = (harness, model, name) => level(harness, model).locator('[data-hinstr-action=' + name + ']');
    const attrs = async (harness, model) => level(harness, model).evaluate(node => ({
      source: node.dataset.hinstrSource, disabled: node.dataset.hinstrDisabled,
    }));
    const modelsOf = harness => article(harness).locator('[data-hinstr-level=model]').evaluateAll(nodes => nodes.map(n => n.dataset.hinstrModel));
    const idle = () => frame.locator('[data-settings-harness-instructions]:not([aria-busy])').waitFor();
    const articles = () => card.locator('article[data-hinstr-harness]').evaluateAll(nodes => nodes.map(n => n.dataset.hinstrHarness));
    // One card write is one daemon response; the card clears aria-busy after it.
    const write = async (kind, act) => {
      const response = page.waitForResponse(r => r.url() === api + kind && r.request().method() === 'POST');
      await act();
      const answer = await response;
      assert.equal(answer.status(), 200, kind + ' ' + await answer.text());
      await idle();
      return answer.json();
    };
    const expectGlobal = async (harness, selected, label) => {
      const entry = await instruction(harness);
      const effective = {...shipped(harness), ...(selected || {})};
      if (selected) assert.deepEqual(globalLayer(entry).selected, selected, label + ': Global layer');
      else assert.equal(globalLayer(entry).present, false, label + ': no Global edit');
      assert.deepEqual(entry.value, effective, label + ': effective value');
      return entry;
    };

    await card.locator('article[data-hinstr-harness]').first().waitFor();
    await idle();
    assert.equal(await card.getAttribute('data-hinstr-scope'), 'global');
    assert.deepEqual((await articles()).sort(), harnesses.slice().sort(), 'one article per registered backend');
    assert.deepEqual(await attrs('codex', null), {source: 'default', disabled: 'false'});
    assert.equal(await text('codex', null).inputValue(), codexSeed);
    assert.equal(await action('codex', null, 'reset').isDisabled(), true);

    // Harness text edit: the daemon stores only the harness text.
    await text('codex', null).fill('Production Codex harness note.');
    let answer = await write('set', () => action('codex', null, 'save').click());
    assert.equal(answer.entry.key, prefix + 'codex');
    assert.deepEqual(answer.affected_entries.map(entry => entry.key), [prefix + 'codex']);
    await expectGlobal('codex', {text: 'Production Codex harness note.'}, 'codex harness text');
    assert.deepEqual(await attrs('codex', null), {source: 'global', disabled: 'false'});

    // Exact slashed and dotted model IDs on two harnesses.
    const slashModel = 'openrouter/openai/gpt-5.1-codex';
    const dottedModel = 'werk-labs/agent.v2.1';
    const searchHarness = harnesses.includes('werk') ? 'werk' : harnesses.find(harness => harness !== 'codex');
    const addModel = async (harness, id, note) => {
      if (await article(harness).getAttribute('data-hinstr-expanded') !== 'true') {
        await article(harness).locator('[data-hinstr-toggle]').click();
      }
      const form = article(harness).locator('[data-hinstr-add]');
      await form.locator('[data-hinstr-model-id]').fill(id);
      await form.locator('[data-hinstr-add-text]').fill(note);
      return write('set', () => form.locator('[data-hinstr-action=add]').click());
    };
    await addModel('codex', slashModel, 'Slash model note.');
    await level('codex', slashModel).waitFor();
    await expectGlobal('codex', {text: 'Production Codex harness note.', models: {[slashModel]: {text: 'Slash model note.'}}}, 'codex model add');
    answer = await addModel(searchHarness, dottedModel, 'Dotted model note.');
    assert.deepEqual(answer.entry.value, {models: {[dottedModel]: {text: 'Dotted model note.'}}});
    await expectGlobal(searchHarness, {models: {[dottedModel]: {text: 'Dotted model note.'}}}, searchHarness + ' model add');
    assert.deepEqual(await modelsOf('codex'), [slashModel], 'a model entry never follows the ID to another harness');
    assert.deepEqual(await modelsOf(searchHarness), [dottedModel]);

    // Disable each level independently.
    await write('set', () => action('codex', null, 'toggle').click());
    await expectGlobal('codex', {text: 'Production Codex harness note.', disabled: true,
      models: {[slashModel]: {text: 'Slash model note.'}}}, 'codex harness disabled');
    await write('set', () => action('codex', slashModel, 'toggle').click());
    await expectGlobal('codex', {text: 'Production Codex harness note.', disabled: true,
      models: {[slashModel]: {text: 'Slash model note.', disabled: true}}}, 'codex model disabled');
    assert.deepEqual(await attrs('codex', null), {source: 'global', disabled: 'true'});
    assert.deepEqual(await attrs('codex', slashModel), {source: 'global', disabled: 'true'});
    await shot(card, 'en-global-edited');

    // Restricted requests: a model selector only on reset, an exact model ID,
    // known fields, and Global scope; each is refused and changes nothing.
    const codexBefore = JSON.stringify(await instruction('codex'));
    const sessionWrite = {scope: 'session', target: selectedSession, context: {worktree, session: selectedSession}};
    for (const [kind, data, status] of [
      ['set', {scope: 'global', key: prefix + 'codex', selectors: {model: slashModel}, value: {text: 'x'}}, 400],
      ['reset', {scope: 'global', key: prefix + 'codex', selectors: {model: 'bad model'}}, 400],
      ['set', {scope: 'global', key: prefix + 'codex', selectors: {}, value: {text: 'x', extra: true}}, 400],
      ['set', {scope: 'global', key: prefix + 'codex', selectors: {}, value: {models: {'bad model': {text: 'x'}}}}, 400],
      ['set', {scope: 'global', key: prefix + 'not-registered', selectors: {}, value: {text: 'x'}}, 400],
      ['set', {...sessionWrite, key: prefix + 'codex', selectors: {}, value: {text: 'x'}}, 409],
      ['reset', {...sessionWrite, key: prefix + 'codex', selectors: {}}, 409],
      ['reset', {...sessionWrite, key: prefix + 'codex', selectors: {model: slashModel}}, 409],
      ['set', {scope: 'repo', target: worktree, context: {worktree}, key: prefix + 'codex', selectors: {}, value: {text: 'x'}}, 409],
    ]) {
      const refused = await post(kind, data);
      assert.equal(refused.status(), status, kind + ' ' + JSON.stringify(data) + ' -> ' + await refused.text());
    }
    assert.equal(JSON.stringify(await instruction('codex')), codexBefore, 'refused writes changed nothing');

    // Other scopes show the Global value read-only.
    const views = {session: contextFor(selectedSession), repo: {worktree, target: worktree}};
    for (const [scope, context] of Object.entries(views)) {
      const rows = family(await get(scope, context));
      assert.deepEqual(rows.map(entry => entry.key).sort(), keys, scope + ' lists the family');
      for (const entry of rows) {
        assert.equal(entry.editable, false, scope + ' ' + entry.key);
        assert.equal(entry.disabled_reason, 'global_only', scope + ' ' + entry.key);
      }
      assert.deepEqual(globalLayer(rows.find(entry => entry.key === prefix + 'codex')).selected,
        globalLayer(JSON.parse(codexBefore)).selected, scope + ' shows the Global edit');
      await page.goto(origin + '/settings?' + new URLSearchParams({scope, ...context}));
      await frame.locator('[data-settings-section=prompts]').click();
      await frame.locator('[data-settings-harness-instructions][data-hinstr-scope="' + scope + '"]').waitFor();
      await card.locator('[data-hinstr-global-note]').waitFor();
      assert.deepEqual((await articles()).sort(), harnesses.slice().sort());
      const readOnly = await card.evaluate(host => ({
        texts: [...host.querySelectorAll('textarea')].every(node => node.readOnly),
        inputs: [...host.querySelectorAll('input')].every(node => node.readOnly),
        actions: [...host.querySelectorAll('[data-hinstr-action=toggle], [data-hinstr-action=reset], [data-hinstr-action=add]')].every(node => node.disabled),
      }));
      assert.deepEqual(readOnly, {texts: true, inputs: true, actions: true}, scope + ' card is read-only');
      assert.equal(await text('codex', slashModel).inputValue(), 'Slash model note.', scope + ' shows the Global model text');
      assert.match(await level('codex', null).locator('[data-hinstr-status]').textContent(), /Read-only/);
      if (scope === 'session') await shot(card, 'en-session-readonly');
    }
    await page.goto(origin + '/settings');
    await frame.locator('[data-settings-section=prompts]').click();
    await frame.locator('[data-settings-harness-instructions][data-hinstr-scope=global]').waitFor();
    await idle();

    // Search by the exact model ID saved above reaches its harness only.
    const search = frame.locator('[data-settings-search]');
    await search.fill(dottedModel);
    const hits = frame.locator('.search-hit[data-search-hit-key]');
    await hits.first().waitFor();
    const hitKeys = await hits.evaluateAll(nodes => nodes.map(node => node.dataset.searchHitKey));
    assert.deepEqual(hitKeys.filter(key => key.startsWith(prefix)), [prefix + searchHarness], 'search hits ' + JSON.stringify(hitKeys));
    // The saved model's level block must end fully inside the scroll viewport
    // (every scrolling ancestor clipped to the window).
    const measure = locator => locator.evaluate(node => {
      const box = node.getBoundingClientRect();
      const view = node.ownerDocument.defaultView;
      let top = 0, bottom = view.innerHeight;
      for (let a = node.parentElement; a; a = a.parentElement) {
        const style = view.getComputedStyle(a);
        if (!/(auto|scroll)/.test(style.overflowY)) continue;
        const r = a.getBoundingClientRect();
        top = Math.max(top, r.top); bottom = Math.min(bottom, r.bottom);
      }
      return {top: Math.round(box.top), bottom: Math.round(box.bottom), viewTop: Math.round(top), viewBottom: Math.round(bottom),
        inView: box.top >= top - 1 && box.bottom <= bottom + 1};
    });
    const jumpTo = async label => {
      await search.fill(dottedModel);
      await frame.locator('.search-hit[data-search-hit-key="' + prefix + searchHarness + '"]').click();
      await frame.locator('[data-settings-harness-instructions][data-hinstr-scope=global] article[data-hinstr-harness="' + searchHarness + '"].krow-jump').waitFor();
      assert.equal(await article(searchHarness).getAttribute('data-hinstr-expanded'), 'true', label + ' expands the article');
      await level(searchHarness, dottedModel).waitFor({state: 'visible'});
      assert.equal(await text(searchHarness, dottedModel).inputValue(), 'Dotted model note.');
      assert.equal(await search.inputValue(), '', label + ' leaves search');
      let box = await measure(level(searchHarness, dottedModel));
      for (const deadline = Date.now() + 5000; !box.inView && Date.now() < deadline;) {
        await page.waitForTimeout(50);
        box = await measure(level(searchHarness, dottedModel));
      }
      assert.ok(box.inView, label + ' scrolls the saved model into view: ' + JSON.stringify(box));
    };
    await jumpTo('search jump');
    await shot(page, 'en-search-jump');
    // A manually collapsed article is expanded by the jump.
    await article(searchHarness).locator('[data-hinstr-toggle]').click();
    assert.equal(await article(searchHarness).getAttribute('data-hinstr-expanded'), 'false');
    await jumpTo('collapsed search jump');

    // Resets: harness level keeps its models; each model reset keeps its siblings.
    await write('reset', () => action('codex', null, 'reset').click());
    await expectGlobal('codex', {models: {[slashModel]: {text: 'Slash model note.', disabled: true}}}, 'codex harness reset');
    assert.deepEqual(await attrs('codex', null), {source: 'default', disabled: 'false'});
    assert.equal(await text('codex', null).inputValue(), codexSeed);
    await write('reset', () => action('codex', slashModel, 'reset').click());
    await expectGlobal('codex', null, 'codex model reset');
    await write('reset', () => action(searchHarness, dottedModel, 'reset').click());
    await expectGlobal(searchHarness, null, searchHarness + ' model reset');
    assert.deepEqual(await modelsOf('codex'), []);
    const final = await get('global');
    for (const entry of family(final)) assert.equal(globalLayer(entry).present, false, entry.key + ' restored');
    assert.equal(preferenceRows(final), preferencesBefore, 'instruction edits left preferences unchanged');

    assert.deepEqual(errors, []);
    console.log(JSON.stringify({shots}));
    console.log('Production manifests, deprecated profile, live session isolation, packaged prompt seeds and Global harness instructions verified.');
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
