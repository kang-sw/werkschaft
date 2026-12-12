// Settings > Prompts harness instruction card and the session header
// instruction chip, in Chromium against the production dashboard template,
// hashed modules and CSS. Run through TestSettingsHarnessInstructionsBrowser.
//
// The production config backend serves every other row. Only the
// agent.harness_instructions.<harness> family comes from this fixture: real
// family rows are dropped from each snapshot (so the test stays deterministic
// once the backend registers the family) and set/reset for the family are
// answered here with the ticket's field-level merge (decision 55).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, koLogin, worktree, captures, ...sessions] = process.argv.slice(2);
// Session order and statuses match the Go fixture; sessions[1] is a child of sessions[0].
const sessionStatus = ['pending_both', 'pending_model', 'pending_harness', 'unknown', 'current', ''];

const prefix = 'agent.harness_instructions.';
// Registration names, including an extension backend; order is the card's.
const harnesses = ['claude', 'codex', 'agy', 'pi-rpc', 'werk', 'acme-ext'];
const codexSeed = 'wsflow subagents and asynchronous jobs that announce completion deliver their results automatically. ' +
  'Do not sleep, set timers or poll to wait for them. Continue independent work if available. ' +
  'When progress depends on the result, end the current turn and resume on the completion notification.';
const defaults = { codex: { text: codexSeed } };
const slashModel = 'openrouter/openai/gpt-5.1-codex';
const clone = value => JSON.parse(JSON.stringify(value));
const own = (object, key) => Object.prototype.hasOwnProperty.call(object, key);

// Global-layer state, keyed by harness. Empty objects mean "no key".
const global = {
  claude: { text: 'Claude harness note.', disabled: true, models: { 'claude-opus-5-5': { text: 'Opus note.' } } },
  codex: { models: { 'gpt-5.5': { text: 'Prefer short plans on gpt-5.5.' } } },
};
const requests = [];
let realFamilyRows = 0;
// recorded resolves once the route has recorded `want` writes; the bound is a
// failure budget, not a pacing delay.
const waiters = [];
function record(entry) {
  requests.push(entry);
  for (const waiter of waiters.splice(0)) {
    if (requests.length >= waiter.want) waiter.resolve(); else waiters.push(waiter);
  }
}
function recorded(want) {
  if (requests.length >= want) return Promise.resolve();
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('write ' + want + ' not recorded; have ' + requests.length)), 15000);
    waiters.push({ want, resolve: () => { clearTimeout(timer); resolve(); } });
  });
}

function effectiveLevel(selected, fallback) {
  const out = {};
  for (const field of ['text', 'disabled']) {
    if (selected && own(selected, field)) out[field] = selected[field];
    else if (fallback && own(fallback, field)) out[field] = fallback[field];
  }
  return out;
}

function entryFor(harness, scope, layers) {
  const selected = clone(global[harness] || {});
  const fallback = clone(defaults[harness] || {});
  const value = effectiveLevel(selected, fallback);
  const ids = new Set([...Object.keys(selected.models || {}), ...Object.keys(fallback.models || {})]);
  if (ids.size) {
    value.models = {};
    for (const id of ids) value.models[id] = effectiveLevel((selected.models || {})[id], (fallback.models || {})[id]);
  }
  const hasSelected = Object.keys(selected).length > 0;
  return {
    key: prefix + harness,
    editable: scope === 'global',
    ...(scope === 'global' ? {} : { disabled_reason: 'global_only' }),
    selectors: {},
    default: fallback,
    value,
    layers: layers.map(layer => ({ ...layer, ...(layer.scope === 'global' && hasSelected ? { selected } : {}) })),
  };
}

// Field-level merge: a harness edit never carries models; a model edit only
// its own model; reset clears one level and drops empty containers.
function applyChange(kind, body) {
  const harness = body.key.slice(prefix.length);
  assert.ok(harnesses.includes(harness), 'known harness ' + body.key);
  assert.equal(body.scope, 'global', 'instruction writes target Global');
  const state = global[harness] = global[harness] || {};
  if (kind === 'set') {
    assert.deepEqual(Object.keys(body).sort(), ['key', 'scope', 'selectors', 'value'], 'set body fields');
    assert.deepEqual(body.selectors, {}, 'set carries no selectors');
    const value = body.value;
    const fields = Object.keys(value);
    if (own(value, 'models')) {
      assert.deepEqual(fields, ['models'], 'model edit carries only models');
      const ids = Object.keys(value.models);
      assert.equal(ids.length, 1, 'one model per edit');
      const patch = value.models[ids[0]];
      assert.ok(Object.keys(patch).length > 0 && Object.keys(patch).every(f => f === 'text' || f === 'disabled'), 'model patch fields');
      state.models = state.models || {};
      state.models[ids[0]] = Object.assign(state.models[ids[0]] || {}, patch);
    } else {
      assert.ok(fields.length > 0 && fields.every(f => f === 'text' || f === 'disabled'), 'harness patch fields ' + fields);
      Object.assign(state, value);
    }
  } else {
    assert.deepEqual(Object.keys(body).sort(), ['key', 'scope', 'selectors'], 'reset body fields');
    const model = body.selectors.model;
    if (model !== undefined) {
      assert.deepEqual(Object.keys(body.selectors), ['model'], 'reset selectors');
      if (state.models) delete state.models[model];
      if (state.models && !Object.keys(state.models).length) delete state.models;
    } else {
      assert.deepEqual(body.selectors, {}, 'harness reset selectors');
      delete state.text;
      delete state.disabled;
    }
  }
  if (!Object.keys(state).length) delete global[harness];
}

(async () => {
  console.log('captures: ' + (captures || '(none; set WS_CONFIG_SETTINGS_CAPTURES)'));
  const browser = await chromium.launch({ headless: true });
  const shots = [];
  const errors = [];
  const shot = async (target, name, options) => {
    if (!captures) return;
    const file = path.join(captures, name + '.png');
    await target.screenshot({ path: file, ...(options || {}) });
    shots.push(file);
    console.log('capture ' + file);
  };
  let layerTemplate = null;
  const install = async page => {
    page.setDefaultTimeout(10000);
    page.on('pageerror', error => errors.push(error.message));
    await page.route(url => new URL(url).pathname === '/api/config/snapshot', async route => {
      const response = await route.fetch();
      // Failed snapshots (a shell probe for an unavailable target) pass through.
      if (!response.ok()) return route.fulfill({ response });
      const body = await response.json();
      const real = body.entries.filter(entry => entry.key.startsWith(prefix));
      realFamilyRows = Math.max(realFamilyRows, real.length);
      body.entries = body.entries.filter(entry => !entry.key.startsWith(prefix));
      const sample = body.entries.find(entry => Array.isArray(entry.layers) && entry.layers.some(layer => layer.scope === 'global'));
      assert.ok(sample, 'a real row supplies the layer list');
      layerTemplate = sample.layers.map(layer => ({ scope: layer.scope, ...(layer.status ? { status: layer.status } : {}) }));
      for (const harness of harnesses) body.entries.push(entryFor(harness, body.scope, layerTemplate));
      await route.fulfill({ response, json: body });
    });
    for (const kind of ['set', 'reset']) {
      await page.route(url => new URL(url).pathname === '/api/config/' + kind, async route => {
        const body = route.request().postDataJSON();
        if (!body || typeof body.key !== 'string' || !body.key.startsWith(prefix)) return route.continue();
        record({ kind, body: clone(body) });
        try {
          applyChange(kind, body);
        } catch (error) {
          errors.push('fixture rejected ' + kind + ': ' + error.message);
          return route.fulfill({ status: 400, json: { error: { code: 'invalid_request' } } });
        }
        const entry = entryFor(body.key.slice(prefix.length), 'global', layerTemplate);
        return route.fulfill({ json: { entry, affected_entries: [entry] } });
      });
    }
  };

  try {
    // ---- English, global scope: edits ------------------------------------
    const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, locale: 'en-US', reducedMotion: 'reduce' });
    const page = await context.newPage();
    await install(page);
    await page.goto(login);
    const base = new URL(page.url()).origin;
    const frame = () => page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const card = () => frame().locator('[data-settings-harness-instructions]');
    const article = harness => card().locator('article[data-hinstr-harness="' + harness + '"]');
    const level = (harness, model) => article(harness).locator(model === null
      ? '[data-hinstr-level=harness]' : '[data-hinstr-level=model][data-hinstr-model="' + model + '"]');
    const text = (harness, model) => level(harness, model).locator('textarea[data-hinstr-text]');
    const action = (harness, model, name) => level(harness, model).locator('[data-hinstr-action=' + name + ']');
    const attrs = async (harness, model) => level(harness, model).evaluate(node => ({
      source: node.dataset.hinstrSource, disabled: node.dataset.hinstrDisabled, model: node.dataset.hinstrModel,
    }));
    const modelsOf = harness => article(harness).locator('[data-hinstr-level=model]').evaluateAll(nodes => nodes.map(n => n.dataset.hinstrModel));
    const idle = async () => frame().locator('[data-settings-harness-instructions]:not([aria-busy])').waitFor();
    // The card marks itself aria-busy before its request leaves, and the route
    // records the request before answering, so waiting on the recorded count
    // and then on the busy flag is event-driven rather than timed.
    const requestCount = async want => {
      await recorded(want);
      assert.equal(requests.length, want, 'exactly one write per action');
      await idle();
    };
    const openPrompts = async (scope, extra) => {
      await page.evaluate(() => { document.querySelector('#workflow-settings')?.close(); });
      await page.goto(base + '/settings?scope=' + scope + '&worktree=' + worktree + '&session=' + sessions[0] + (extra || ''));
      await frame().locator('[data-settings-section=prompts]').click();
      await card().locator('article[data-hinstr-harness]').first().waitFor();
      await idle();
    };

    await openPrompts('global');
    assert.equal(await card().getAttribute('data-hinstr-scope'), 'global');
    assert.deepEqual(await card().locator('article[data-hinstr-harness]').evaluateAll(n => n.map(a => a.dataset.hinstrHarness)), harnesses,
      'one article per registered harness, extension included, no duplicates');
    // Other Prompts preferences stay visible beside the card.
    await frame().locator('[data-settings-prompt-card]').first().waitFor({ state: 'visible' });

    // Codex: shipped seed at harness level, one Global model entry.
    assert.equal(await article('codex').getAttribute('data-hinstr-expanded'), 'true');
    assert.deepEqual(await attrs('codex', null), { source: 'default', disabled: 'false', model: '' });
    assert.equal(await text('codex', null).inputValue(), codexSeed);
    assert.equal(await action('codex', null, 'reset').isDisabled(), true, 'unchanged shipped level has nothing to reset');
    assert.equal(await action('codex', null, 'reset').textContent(), 'Restore default');
    assert.equal(await action('codex', null, 'save').isHidden(), true);
    assert.deepEqual(await modelsOf('codex'), ['gpt-5.5']);
    assert.deepEqual(await attrs('codex', 'gpt-5.5'), { source: 'global', disabled: 'false', model: 'gpt-5.5' });
    assert.equal(await action('codex', 'gpt-5.5', 'reset').textContent(), 'Remove');
    // Claude: Global text, disabled, with its own model entry.
    assert.deepEqual(await attrs('claude', null), { source: 'global', disabled: 'true', model: '' });
    assert.equal(await level('claude', null).locator('.hinstr-off').isVisible(), true);
    assert.equal(await action('claude', null, 'toggle').getAttribute('aria-checked'), 'false');
    // Harnesses without text or overrides start collapsed; expanding shows "none".
    for (const harness of ['agy', 'pi-rpc', 'werk', 'acme-ext']) {
      assert.equal(await article(harness).getAttribute('data-hinstr-expanded'), 'false', harness + ' collapsed');
    }
    await article('acme-ext').locator('[data-hinstr-toggle]').click();
    await level('acme-ext', null).waitFor();
    assert.deepEqual(await attrs('acme-ext', null), { source: 'none', disabled: 'false', model: '' });
    assert.equal(await text('acme-ext', null).inputValue(), '');
    assert.equal(await action('acme-ext', null, 'reset').textContent(), 'Clear');
    assert.equal(await action('acme-ext', null, 'reset').isDisabled(), true);
    await shot(card(), 'en-global-initial');

    // 1. Harness text edit sends only harness text.
    await text('codex', null).fill('Codex custom harness text.');
    assert.equal(await action('codex', null, 'save').isEnabled(), true);
    assert.match(await level('codex', null).locator('[data-hinstr-status]').textContent(), /Unsaved changes/);
    await action('codex', null, 'save').click();
    await requestCount(1);
    assert.deepEqual(requests[0], { kind: 'set', body: { scope: 'global', key: prefix + 'codex', selectors: {}, value: { text: 'Codex custom harness text.' } } });
    assert.deepEqual(await attrs('codex', null), { source: 'global', disabled: 'false', model: '' });
    assert.equal(await action('codex', null, 'reset').isEnabled(), true);
    assert.deepEqual(await modelsOf('codex'), ['gpt-5.5'], 'harness edit kept the model entry');

    // 2. An unsaved model draft survives a sibling harness toggle.
    await text('codex', 'gpt-5.5').fill('unsaved gpt-5.5 draft');
    await action('codex', null, 'toggle').click();
    await requestCount(2);
    assert.deepEqual(requests[1].body.value, { disabled: true }, 'disable sends only the harness flag');
    assert.deepEqual(await attrs('codex', null), { source: 'global', disabled: 'true', model: '' });
    assert.equal(await text('codex', 'gpt-5.5').inputValue(), 'unsaved gpt-5.5 draft', 'draft retained across re-render');
    assert.deepEqual(await attrs('codex', 'gpt-5.5'), { source: 'global', disabled: 'false', model: 'gpt-5.5' });

    // 3. Add a dotted and slashed exact model ID; invalid IDs are refused.
    const addForm = article('codex').locator('[data-hinstr-add]');
    const addId = addForm.locator('[data-hinstr-model-id]');
    const addText = addForm.locator('[data-hinstr-add-text]');
    const addButton = addForm.locator('[data-hinstr-action=add]');
    await addText.fill('Slash model note.');
    for (const bad of ['gpt 5', ' gpt-5', 'gpt-5.5', 'model#1']) {
      await addId.fill(bad);
      assert.equal(await addButton.isDisabled(), true, 'add refuses ' + JSON.stringify(bad));
      assert.equal(await addId.getAttribute('aria-invalid'), 'true', 'invalid marker for ' + JSON.stringify(bad));
    }
    await addId.fill(slashModel);
    assert.equal(await addId.getAttribute('aria-invalid'), 'false');
    await addButton.click();
    await requestCount(3);
    assert.deepEqual(requests[2].body.value, { models: { [slashModel]: { text: 'Slash model note.' } } });
    await level('codex', slashModel).waitFor();
    assert.deepEqual(await modelsOf('codex'), ['gpt-5.5', slashModel]);
    assert.equal(await addId.inputValue(), '', 'add form cleared after success');
    assert.equal(await text('codex', 'gpt-5.5').inputValue(), 'unsaved gpt-5.5 draft', 'draft retained across add');
    assert.deepEqual(await attrs('codex', null), { source: 'global', disabled: 'true', model: '' }, 'add left the harness level alone');

    // 4. Model level disable and text edit are independent of the harness level.
    await action('codex', slashModel, 'toggle').click();
    await requestCount(4);
    assert.deepEqual(requests[3].body.value, { models: { [slashModel]: { disabled: true } } });
    await text('codex', slashModel).fill('Slash model v2.');
    await action('codex', slashModel, 'save').click();
    await requestCount(5);
    assert.deepEqual(requests[4].body.value, { models: { [slashModel]: { text: 'Slash model v2.' } } });
    assert.deepEqual(await attrs('codex', slashModel), { source: 'global', disabled: 'true', model: slashModel });
    assert.deepEqual(await attrs('codex', null), { source: 'global', disabled: 'true', model: '' });
    assert.equal(await text('codex', 'gpt-5.5').inputValue(), 'unsaved gpt-5.5 draft');
    await shot(card(), 'en-global-edited');
    await shot(article('codex'), 'en-codex-article');

    // 5. Dropping the draft, then removing one model keeps its sibling.
    await text('codex', 'gpt-5.5').fill('Prefer short plans on gpt-5.5.');
    assert.equal(await action('codex', 'gpt-5.5', 'save').isHidden(), true, 'restored text is no longer a draft');
    await action('codex', 'gpt-5.5', 'reset').click();
    await requestCount(6);
    assert.deepEqual(requests[5], { kind: 'reset', body: { scope: 'global', key: prefix + 'codex', selectors: { model: 'gpt-5.5' } } });
    assert.deepEqual(await modelsOf('codex'), [slashModel]);

    // 6. Harness reset restores the shipped seed and keeps model entries.
    await action('codex', null, 'reset').click();
    await requestCount(7);
    assert.deepEqual(requests[6].body.selectors, {});
    assert.deepEqual(await attrs('codex', null), { source: 'default', disabled: 'false', model: '' });
    assert.equal(await text('codex', null).inputValue(), codexSeed);
    assert.deepEqual(await attrs('codex', slashModel), { source: 'global', disabled: 'true', model: slashModel });
    assert.equal(await text('codex', slashModel).inputValue(), 'Slash model v2.');
    assert.deepEqual(global.codex, { models: { [slashModel]: { disabled: true, text: 'Slash model v2.' } } });

    // 7. Re-enabling Claude's harness level leaves its model and text alone.
    await action('claude', null, 'toggle').click();
    await requestCount(8);
    assert.deepEqual(requests[7].body.value, { disabled: false });
    assert.deepEqual(global.claude, { text: 'Claude harness note.', disabled: false, models: { 'claude-opus-5-5': { text: 'Opus note.' } } });
    assert.deepEqual(await modelsOf('claude'), ['claude-opus-5-5']);

    // ---- Read-only other scope -------------------------------------------
    const writes = requests.length;
    // The repo layer needs the worktree as both target and context.
    await openPrompts('repo', '&target=' + worktree);
    assert.equal(await card().getAttribute('data-hinstr-scope'), 'repo');
    await card().locator('[data-hinstr-global-note]').waitFor({ state: 'visible' });
    assert.deepEqual(await card().locator('article[data-hinstr-harness]').evaluateAll(n => n.map(a => a.dataset.hinstrHarness)), harnesses);
    const readOnly = await card().evaluate(host => ({
      texts: [...host.querySelectorAll('textarea')].every(node => node.readOnly),
      inputs: [...host.querySelectorAll('input')].every(node => node.readOnly),
      toggles: [...host.querySelectorAll('[data-hinstr-action=toggle]')].every(node => node.disabled),
      resets: [...host.querySelectorAll('[data-hinstr-action=reset]')].every(node => node.disabled),
      adds: [...host.querySelectorAll('[data-hinstr-action=add]')].every(node => node.disabled),
      count: host.querySelectorAll('textarea').length,
    }));
    assert.deepEqual(readOnly, { texts: true, inputs: true, toggles: true, resets: true, adds: true, count: readOnly.count });
    assert.ok(readOnly.count >= 4, 'read-only view still shows effective values');
    assert.equal(await text('codex', slashModel).inputValue(), 'Slash model v2.', 'other scope shows the Global value');
    assert.match(await level('codex', null).locator('[data-hinstr-status]').textContent(), /Read-only/);
    await shot(card(), 'en-repo-readonly');
    // Every read-only control stays inert even when a script re-enables it or
    // dispatches the event itself, on an overridden level (Claude) and a clean
    // shipped one (Codex), and the add form never submits. The card calls
    // fetch and sets aria-busy synchronously inside the dispatch, so a fetch
    // spy read right after each attempt is the boundary that proves no write
    // started; the route count below re-checks it on the wire.
    assert.deepEqual(await attrs('claude', null), { source: 'global', disabled: 'false', model: '' });
    assert.deepEqual(await attrs('codex', null), { source: 'default', disabled: 'false', model: '' });
    const attempts = await card().evaluate(host => {
      const win = host.ownerDocument.defaultView;
      const original = win.fetch;
      const calls = [];
      win.fetch = function (input, init) {
        calls.push(String(input && input.url || input) + ' ' + (init && init.method || 'GET'));
        return original.apply(this, arguments);
      };
      const submits = [];
      const watch = event => submits.push(event.defaultPrevented);
      win.addEventListener('submit', watch);
      const log = [];
      const check = name => log.push({ name, calls: calls.length, busy: host.hasAttribute('aria-busy') });
      const levelOf = (harness, model) => host.querySelector('article[data-hinstr-harness="' + harness + '"] ' +
        (model ? '[data-hinstr-level=model][data-hinstr-model="' + model + '"]' : '[data-hinstr-level=harness]'));
      const values = {};
      try {
        for (const [harness, model] of [['claude', null], ['claude', 'claude-opus-5-5'], ['codex', null]]) {
          const name = harness + (model ? '/' + model : '');
          const q = selector => levelOf(harness, model).querySelector(selector);
          for (const action of ['toggle', 'reset', 'save']) {
            q('[data-hinstr-action=' + action + ']').dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
            check(name + ' ' + action + ' dispatched');
            const node = q('[data-hinstr-action=' + action + ']');
            const was = { hidden: node.hidden, disabled: node.disabled };
            node.hidden = false;
            node.disabled = false;
            node.click();
            check(name + ' ' + action + ' re-enabled click');
            Object.assign(node, was);
          }
          const text = q('textarea[data-hinstr-text]');
          const before = text.value;
          text.value = 'read-only edit attempt';
          text.dispatchEvent(new Event('input', { bubbles: true }));
          values[name] = { before, after: q('textarea[data-hinstr-text]').value, saveHidden: q('[data-hinstr-action=save]').hidden };
          check(name + ' text input');
          const save = q('[data-hinstr-action=save]');
          save.hidden = false;
          save.disabled = false;
          save.click();
          check(name + ' save after input');
        }
        const form = host.querySelector('article[data-hinstr-harness="claude"] [data-hinstr-add]');
        const id = form.querySelector('[data-hinstr-model-id]');
        const addText = form.querySelector('[data-hinstr-add-text]');
        id.value = 'gpt-ro';
        id.dispatchEvent(new Event('input', { bubbles: true }));
        addText.value = 'read-only add';
        addText.dispatchEvent(new Event('input', { bubbles: true }));
        values.add = { id: id.value, text: addText.value };
        check('add inputs');
        id.value = 'gpt-ro';
        addText.value = 'read-only add';
        const submit = form.querySelector('[data-hinstr-action=add]');
        submit.disabled = false;
        submit.click();
        check('add re-enabled click');
        form.requestSubmit();
        check('add requestSubmit');
        form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
        check('add submit event');
      } catch (error) {
        win.fetch = original;
        win.removeEventListener('submit', watch);
        throw error;
      }
      // The spy stays for the keyboard attempt below.
      win.__hinstrSpy = { calls, submits, restore: () => { win.fetch = original; win.removeEventListener('submit', watch); } };
      return { log, values, submits: submits.slice(), calls: calls.slice() };
    });
    // Keyboard implicit submission from the read-only model ID field, whose
    // default button the attempts above left enabled.
    await card().locator('article[data-hinstr-harness="claude"] [data-hinstr-model-id]').press('Enter');
    const keyboard = await card().evaluate(host => {
      const spy = host.ownerDocument.defaultView.__hinstrSpy;
      spy.restore();
      return { calls: spy.calls.slice(), submits: spy.submits.slice(), busy: host.hasAttribute('aria-busy') };
    });
    assert.deepEqual(keyboard, { calls: [], submits: [...attempts.submits, true], busy: false }, 'Enter in the read-only add form submits nothing');
    for (const entry of attempts.log) assert.deepEqual(entry, { name: entry.name, calls: 0, busy: false }, 'read-only attempt sent nothing: ' + entry.name);
    assert.equal(attempts.log.length, 3 * 8 + 4);
    for (const [name, value] of Object.entries(attempts.values).filter(([name]) => name !== 'add')) {
      assert.equal(value.after, value.before, name + ': a read-only text input is reverted');
      assert.equal(value.saveHidden, true, name + ': no draft Save appears');
    }
    assert.deepEqual(attempts.values.add, { id: '', text: '' }, 'read-only add form keeps no draft');
    assert.ok(attempts.submits.length >= 3 && attempts.submits.every(Boolean), 'every add submit was prevented: ' + JSON.stringify(attempts.submits));
    assert.deepEqual(attempts.calls, []);
    assert.equal(await card().getAttribute('data-hinstr-scope'), 'repo', 'attempts kept the read-only page');
    assert.equal(await text('claude', null).inputValue(), 'Claude harness note.');
    assert.equal(await text('codex', null).inputValue(), codexSeed);
    await card().locator('[data-hinstr-open-global]').click();
    await card().locator('[data-hinstr-open-global]').waitFor({ state: 'detached' });
    await frame().locator('[data-settings-harness-instructions][data-hinstr-scope=global]').waitFor();
    assert.equal(await text('codex', null).evaluate(node => node.readOnly), false, 'Edit in Global opens an editable card');
    assert.equal(requests.length, writes, 'read-only view wrote nothing');

    // ---- Session header chip ---------------------------------------------
    const chipReport = [];
    const collisions = [];
    const chipLabels = {
      current: 'Instructions current', unknown: 'Instructions unknown', pending_harness: 'Harness pending',
      pending_model: 'Model pending', pending_both: 'Harness + model pending',
    };
    // The short strip's language-neutral level glyphs; the caption stays the accessible text.
    const chipGlyphs = { current: '✓', unknown: '?', pending_harness: 'H', pending_model: 'M', pending_both: 'H+M' };
    const geometry = () => page.evaluate(() => {
      const top = document.querySelector('.dwrap > .top');
      const chip = top && top.querySelector('.tph-chips .chip.instr-chip');
      const box = node => { const r = node.getBoundingClientRect(); return { l: r.left, r: r.right, t: r.top, b: r.bottom, w: r.width, h: r.height }; };
      const shown = node => { const s = getComputedStyle(node); const r = node.getBoundingClientRect(); return s.display !== 'none' && s.visibility !== 'hidden' && r.width > 0 && r.height > 0; };
      if (!chip) return { chip: null, tch: !!(top && top.classList.contains('tch')) };
      // Painted items only: the strip's layout groups (.top-center, .top-end)
      // are unpainted boxes that may span the chip without covering it.
      const painted = node => node.childElementCount === 0 || node.matches('.tph, .chip, button, a, .nolive, .ended-chip') ||
        getComputedStyle(node).backgroundColor !== 'rgba(0, 0, 0, 0)';
      const others = [...top.querySelectorAll('*')].filter(node =>
        node !== chip && !node.contains(chip) && !chip.contains(node) && shown(node) && painted(node));
      // Visible part of a node after every clipping ancestor (overflow other than visible).
      const clipBox = node => {
        const v = box(node);
        for (let a = node.parentElement; a && a !== document.documentElement; a = a.parentElement) {
          const s = getComputedStyle(a);
          if (s.overflowX === 'visible' && s.overflowY === 'visible') continue;
          const ab = box(a);
          v.l = Math.max(v.l, ab.l); v.r = Math.min(v.r, ab.r); v.t = Math.max(v.t, ab.t); v.b = Math.min(v.b, ab.b);
        }
        v.w = Math.max(0, v.r - v.l); v.h = Math.max(0, v.b - v.t);
        return v;
      };
      const c = box(chip);
      const cv = clipBox(chip);
      const cls = hit => hit ? (hit.className && hit.className.baseVal !== undefined ? hit.className.baseVal || '(svg)' : hit.className || hit.tagName) : null;
      // Hit testing: the chip itself must answer at its left edge, centre and right edge.
      const y = (c.t + c.b) / 2;
      const misses = [c.l + 3, (c.l + c.r) / 2, c.r - 3].map(x => {
        const hit = x >= 0 && x < innerWidth ? document.elementFromPoint(x, y) : null;
        return hit && chip.contains(hit) ? null : { x: Math.round(x), hit: cls(hit) };
      }).filter(Boolean);
      // A control answers at its centre and is not clipped by an ancestor.
      const reach = node => {
        if (!node || !shown(node)) return null;
        const b = box(node), v = clipBox(node);
        const hit = document.elementFromPoint((b.l + b.r) / 2, (b.t + b.b) / 2);
        return { box: b, visibleFraction: b.w * b.h > 0 ? (v.w * v.h) / (b.w * b.h) : 0, hit: hit && node.contains(hit) ? null : cls(hit) };
      };
      const caption = chip.querySelector('.instr-tx'), glyph = chip.querySelector('.instr-gl');
      const parentPill = top.querySelector('.tph-parent');
      const name = top.querySelector('.tph-id .snm') || top.querySelector('.snm');
      const hits = others.map(node => ({ cls: node.className && node.className.baseVal !== undefined ? node.className.baseVal : node.className, b: box(node) }))
        .filter(item => item.b.l < c.r - 0.5 && item.b.r > c.l + 0.5 && item.b.t < c.b - 0.5 && item.b.b > c.t + 0.5);
      return {
        chip: { status: chip.dataset.instructionStatus, text: caption ? caption.textContent : null, title: chip.title, visible: shown(chip), box: c,
          glyph: glyph ? glyph.textContent : null, glyphAriaHidden: glyph ? glyph.getAttribute('aria-hidden') : null,
          glyphShown: !!glyph && shown(glyph), captionShown: !!caption && caption.getBoundingClientRect().width > 2,
          clipped: chip.scrollWidth > chip.clientWidth + 0.5,
          visibleFraction: c.w > 0 ? (cv.w * cv.h) / (c.w * c.h) : 0, misses },
        name: name ? { text: name.textContent, visibleWidth: clipBox(name).w } : null,
        rename: reach(top.querySelector('.tph-id .sren')),
        id: box(top.querySelector('.tph-id')),
        parent: parentPill ? { ...reach(parentPill), title: parentPill.title, name: parentPill.querySelector('.tph-pn').textContent } : null,
        tch: top.classList.contains('tch'), vw: innerWidth, hits,
      };
    });
    for (const [index, id] of sessions.entries()) {
      const status = sessionStatus[index];
      for (const width of [1440, 760, 480]) {
        await page.setViewportSize({ width, height: 720 });
        await page.goto(base + '/s/' + id);
        await page.locator('iframe.sframe.on').first().waitFor({ state: 'attached' });
        await page.locator('.dwrap > .top .tph-id').first().waitFor();
        if (status) await page.locator('.dwrap > .top .tph-chips .chip.instr-chip').waitFor({ state: 'attached' });
        let g = await geometry();
        if (!status) {
          assert.equal(g.chip, null, 'empty status renders no chip');
          break;
        }
        if (width === 480 && !g.tch) {
          // Force the short strip as a long project name would.
          await page.evaluate(() => { document.querySelector('.dwrap > .top .tph-r1').textContent = 'a-project-folder-with-an-unusually-long-name-for-the-header-strip'; });
          await page.locator('.dwrap > .top.tch').waitFor();
          g = await geometry();
        }
        const label = id + ' ' + status + ' @' + width;
        await shot(page, 'en-chip-' + status + '-' + width, { clip: { x: 0, y: 0, width, height: 56 } });
        assert.ok(g.chip, label + ': chip present');
        assert.equal(g.chip.status, status, label);
        assert.equal(g.chip.text, chipLabels[status], label + ' text');
        assert.equal(g.chip.glyph, chipGlyphs[status], label + ' glyph');
        assert.equal(g.chip.glyphAriaHidden, 'true', label + ': glyph hidden from assistive tech');
        assert.ok(g.chip.title.length > g.chip.text.length, label + ': tooltip keeps the full explanation');
        // Full caption on wide desktop (a short strip there hides the other
        // chips instead); the level glyph on a short strip at 1260px or less.
        const compact = g.tch && width <= 1260;
        assert.equal(g.chip.captionShown, !compact, label + ': caption shown unless the narrow strip runs short');
        assert.equal(g.chip.glyphShown, compact, label + ': glyph shown iff the narrow strip runs short');
        if (width === 1440) assert.ok(g.chip.captionShown && !g.chip.glyphShown, label + ': wide desktop keeps full captions');
        const aria = await page.locator('.dwrap > .top .tph-chips .chip.instr-chip').ariaSnapshot();
        assert.ok(aria.includes(chipLabels[status]) && !aria.replace(chipLabels[status], '').includes(chipGlyphs[status]),
          label + ': accessible text is the full caption ' + JSON.stringify(aria));
        assert.ok(g.chip.visible, label + ': chip visible' + (g.tch ? ' on the short strip' : ''));
        assert.ok(!g.chip.clipped, label + ': chip text unclipped');
        assert.ok(g.chip.box.l >= 0 && g.chip.box.r <= g.vw + 0.5, label + ': chip inside the viewport ' + JSON.stringify(g.chip.box));
        // Collected and asserted last so every other check and capture still runs.
        // Ancestor clipping (.top-left overflow), hit-testing and the session
        // name's remaining width are geometry defects of the same visual bug.
        const defect = {};
        if (g.hits.length) defect.hits = g.hits.map(h => h.cls || '(svg)');
        if (g.chip.visibleFraction < 0.99) defect.visibleFraction = Math.round(g.chip.visibleFraction * 100) / 100;
        if (g.chip.misses.length) defect.misses = g.chip.misses;
        if (!g.name || g.name.visibleWidth < 24) defect.nameVisibleWidth = g.name ? Math.round(g.name.visibleWidth) : null;
        // The rename pencil stays whole and clickable beside the name.
        if (!g.rename || g.rename.visibleFraction < 0.99 || g.rename.hit) defect.rename = g.rename && { visibleFraction: Math.round(g.rename.visibleFraction * 100) / 100, hit: g.rename.hit };
        if (index === 1) {
          // The child's parent jump: whole, a 24px+ hit target left of the identity, and named.
          const p = g.parent;
          if (!p || !p.box || p.visibleFraction < 0.99 || p.hit || p.box.w < 24 || p.box.h < 24 || p.box.r > g.id.l + 0.5) {
            defect.parent = p && { box: p.box, visibleFraction: Math.round(p.visibleFraction * 100) / 100, hit: p.hit };
          }
          assert.ok(p && p.name && p.title.includes(p.name), label + ': parent tooltip names the parent');
          const parentAria = await page.locator('.dwrap > .top .tph-parent').ariaSnapshot();
          assert.ok(parentAria.includes(p.name), label + ': parent jump keeps its accessible name ' + JSON.stringify(parentAria));
        }
        if (Object.keys(defect).length) collisions.push({ label, tch: g.tch, chip: g.chip.box, ...defect });
        if (width === 480) assert.ok(g.tch, label + ': short strip reached');
        chipReport.push({ status, width, tch: g.tch, box: g.chip.box });
      }
    }
    // The child page names its parent.
    await page.setViewportSize({ width: 1440, height: 720 });
    await page.goto(base + '/s/' + sessions[1]);
    await page.locator('.dwrap > .top .tph-parent').waitFor();

    // ---- Failed module load ----------------------------------------------
    // The card host shows the localized config error, never the raw failure.
    // A second page in the signed-in context (login links are single-use).
    const brokenPage = await context.newPage();
    await install(brokenPage);
    await brokenPage.route(url => /\/settings-harness-instructions[^/]*\.m?js$/.test(new URL(url).pathname), route => route.abort());
    await brokenPage.goto(base + '/settings?scope=global&worktree=' + worktree + '&session=' + sessions[0]);
    const brokenFrame = brokenPage.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await brokenFrame.locator('[data-settings-section=prompts]').click();
    const failed = brokenFrame.locator('[data-settings-harness-instructions][data-hinstr-load-error]');
    await failed.locator('[role=alert]').waitFor();
    assert.equal((await failed.locator('h3').textContent()).trim(), 'Harness default instructions');
    assert.equal((await failed.locator('[role=alert]').textContent()).trim(), 'The daemon could not load or save settings.');
    assert.equal(await failed.locator('article, textarea, button').count(), 0, 'no editor without the module');
    await brokenPage.close();
    await context.close();

    // ---- Korean captures ---------------------------------------------------
    const ko = await browser.newContext({ viewport: { width: 1440, height: 960 }, locale: 'ko-KR', reducedMotion: 'reduce' });
    const koPage = await ko.newPage();
    await install(koPage);
    await koPage.goto(koLogin);
    const koFrame = () => koPage.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await koPage.goto(base + '/settings?scope=global&worktree=' + worktree + '&session=' + sessions[0]);
    await koFrame().locator('[data-settings-section=prompts]').click();
    const koCard = koFrame().locator('[data-settings-harness-instructions]');
    await koCard.locator('article[data-hinstr-harness="codex"] [data-hinstr-level=harness]').waitFor();
    assert.match(await koCard.locator('h3').first().textContent(), /[가-힣]/, 'Korean card title');
    await shot(koCard, 'ko-global');
    for (const width of [1440, 600]) {
      await koPage.setViewportSize({ width, height: 900 });
      await shot(koPage, 'ko-settings-prompts-' + width);
    }
    await koPage.setViewportSize({ width: 480, height: 720 });
    await koPage.goto(base + '/s/' + sessions[0]);
    await koPage.locator('.dwrap > .top .tph-chips .chip.instr-chip').waitFor();
    const koChip = await koPage.locator('.dwrap > .top .tph-chips .chip.instr-chip .instr-tx').textContent();
    assert.match(koChip, /[가-힣]/, 'Korean chip label');
    await shot(koPage, 'ko-chip-pending_both-480', { clip: { x: 0, y: 0, width: 480, height: 56 } });
    await ko.close();

    assert.deepEqual(errors, [], 'page errors');
    for (const item of collisions) console.log('chip defect ' + JSON.stringify(item));
    assert.deepEqual(collisions, [], 'instruction chip geometry: collisions, ancestor clipping, hit-test misses or a collapsed session name');
    console.log(JSON.stringify({ ok: true, requests: requests.length, realFamilyRowsDropped: realFamilyRows, chips: chipReport.length, shots }, null, 1));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
