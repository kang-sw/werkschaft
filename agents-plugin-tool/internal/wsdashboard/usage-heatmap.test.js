const { test } = require('node:test');
const assert = require('node:assert/strict');
const { makeEnv, flush, nodes, open, modeButton } = require('./testdata/usage-token-env.cjs');
const { roster, heatmapFixture, sharedModel, quotaFixture } = require('./testdata/usage-token-fixture.cjs');

const now = new Date(2026, 10, 30, 12, 45).getTime();
const endpoint = '/rail/usage/heatmap';
const encoded = '?model=Lab%2FAlpha%2B5%20%26%20Pro';
const state = node => node.getAttribute('data-state');

async function view() {
  const env = makeEnv({ now, withPerfHooks: true });
  const { history, project } = heatmapFixture(now);
  const entries = quotaFixture(now);
  const requests = [];
  const fetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => {
    if (!url.startsWith(endpoint)) return fetch(url, options);
    // Deliver even after abort to test the guard against late results.
    return new Promise(resolve => requests.push({
      url, options,
      async reply(body = project(), status = 200) {
        resolve({ ok: status === 200, status, json: async () => body });
        await flush();
      }
    }));
  };
  const pop = await open(env, entries, history);
  assert.equal(requests.length, 0, 'quota view stays on history');
  modeButton(pop, 'heatmap').emit('click');
  const field = name => pop.el.querySelector('.up-tv-c-' + name);
  const metric = name => nodes(pop.el, '.up-tv-control').find(b => b.getAttribute('data-metric') === name);
  const cell = (hour, day = 34) => nodes(nodes(pop.el, '.up-tv-c-day')[day], '.up-tv-c-cell')[hour];
  function hover(hour) {
    field('grid').emit('pointermove', { target: cell(hour), clientX: 10, clientY: 20 });
    env.flushRaf();
    assert.equal(field('tip').hidden, false);
    return field('tip').textContent;
  }
  function harness(value) {
    field('harness').value = value;
    field('harness').emit('change');
  }
  function type(text) {
    field('model').value = text;
    field('model').emit('input');
  }
  function key(key) {
    let prevented = false, stopped = false;
    field('model').emit('keydown', { key, preventDefault() { prevented = true; }, stopPropagation() { stopped = true; } });
    assert.ok(prevented && stopped, 'combobox owns ' + key);
  }
  const options = () => nodes(field('menu'), '.up-tv-c-option');
  function choose(model) {
    field('model').emit('click');
    options().find(node => node.getAttribute('data-model') === model).emit('click');
  }
  function request(count, query = '') {
    assert.equal(requests.length, count);
    const req = requests.at(-1);
    assert.equal(req.url, endpoint + query);
    assert.equal(req.options.method || 'GET', 'GET');
    assert.equal(req.options.credentials, 'same-origin');
    assert.equal(req.options.cache, 'no-store');
    assert.equal(req.options.signal.aborted, false);
    return req;
  }
  assert.equal(state(field('status')), 'loading');
  assert.equal(metric('total').getAttribute('aria-pressed'), 'true');
  assert.equal(field('harness').value, '');
  assert.equal(field('model').value, '');
  await request(1).reply();
  assert.equal(state(field('status')), 'ready');
  return { env, pop, requests, request, project, history, entries, field, metric, cell, hover, harness, type, key, options, choose };
}

function summary(block, tokens, price, expected = 'full') {
  const label = block.querySelector('.up-tv-c-tokens');
  const usd = block.querySelector('.up-tv-c-price');
  assert.equal(label.title, String(tokens));
  assert.ok(label.textContent.includes(String(tokens)));
  assert.equal(state(usd), expected);
  assert.equal(usd.textContent, price);
  assert.equal(usd.hidden, false);
  assert.equal(label.hidden, false);
}

function cards(view, primary, filtered = false) {
  const root = view.field('cards');
  assert.equal(root.hidden, false);
  assert.equal(root.getAttribute('data-primary'), primary);
  assert.equal(view.field('pin').getAttribute('data-primary'), primary);
  const list = nodes(root, '.up-tv-c-card');
  assert.deepEqual(list.map(card => card.getAttribute('data-harness')), roster);
  const expected = filtered ? [
    [[100, '$1.25'], [300, '$3.75']],
    [[100, '$1.25'], [100, '$1.25']],
    [[0, '$0.00'], [0, '$0.00']],
    [[0, '$0.00'], [0, '$0.00']],
    [[0, '$0.00'], [0, '$0.00']]
  ] : [
    [[140, '$1.65'], [340, '$4.15']],
    [[200, '$1.25 · Partial', 'partial'], [200, '$1.25 · Partial', 'partial']],
    [[80, 'USD — · Unpriced', 'unpriced'], [240, 'USD — · Unpriced', 'unpriced']],
    [[60, '$0.60'], [130, '$1.30']],
    [[20, '$0.20'], [20, '$0.20']]
  ];
  list.forEach((card, index) => {
    const blocks = card.querySelector('.up-tv-c-numbers').children;
    assert.deepEqual(blocks.map(block => block.getAttribute('data-range')), ['3h', '7d']);
    blocks.forEach((block, i) => summary(block, ...expected[index][i]));
    assert.equal(card.classList.contains('is-zero'), filtered && index >= 2);
  });
}

test('initial Tokens and Cost show daily and rolling prices, coverage, peaks and distinct hourly states', async () => {
  const v = await view();
  const { field, metric, cell, hover, harness, request, requests } = v;
  for (const primary of ['tokens', 'usd']) {
    if (primary === 'usd') {
      metric('pricedUSD').emit('click');
      assert.equal(state(field('status')), 'loading');
      await request(2).reply();
      assert.equal(state(field('status')), 'ready');
      assert.equal(metric('pricedUSD').getAttribute('aria-pressed'), 'true');
      assert.match(field('peak').textContent, /12:00 \(\$2\.70 · Partial\)/);
    }
    cards(v, primary);
    summary(field('pin'), 500, '$3.70 · Partial', 'partial');
    assert.match(field('pin').querySelector('.up-tv-c-price').title, /320 priced tokens · 180 unpriced tokens/);
    assert.equal(state(cell(12)), primary === 'usd' ? 'partial' : 'used');
    assert.equal(state(cell(10)), primary === 'usd' ? 'unpriced' : 'used');
    assert.equal(state(cell(11)), 'used');
    assert.equal(state(cell(9)), 'zero');
    assert.equal(state(cell(13)), 'uncovered');
    const partial = hover(12);
    assert.match(partial, /Est\. API equiv\.\$2\.70 · Partial/);
    assert.match(partial, /Price coverage62\.8%/);
    assert.match(partial, /220 priced tokens · 130 unpriced tokens/);
    assert.match(hover(11), /\$1\.00.*100\.0%/);
    assert.match(hover(10), /USD — · Unpriced.*0\.0%.*0 priced tokens · 50 unpriced tokens/);
    assert.match(hover(9), /\$0\.00/);
    assert.match(hover(13), /Hour outside coverage/);
    assert.doesNotMatch(hover(13), /\$|Unpriced/);
    harness('agy');
    summary(field('pin'), 80, 'USD — · Unpriced', 'unpriced');
    cards(v, primary);
    harness('');
  }
  metric('cacheRead').emit('click');
  metric('output').emit('click');
  cards(v, 'tokens');
  assert.equal(requests.length, 2, 'changing harness and token dimensions is local');
});

test('fuzzy choices use 35d history across and within harnesses, with keyboard commit, Escape and blur', async () => {
  const { field, requests, request, key, type, options, harness, choose, project } = await view();
  const input = field('model');
  const names = () => options().map(node => node.getAttribute('data-model'));
  const active = () => options().find(node => node.getAttribute('id') === input.getAttribute('aria-activedescendant'));
  input.emit('focus');
  assert.equal(field('menu').getAttribute('role'), 'listbox');
  assert.equal(input.getAttribute('aria-controls'), field('menu').getAttribute('id'));
  assert.equal(input.getAttribute('aria-expanded'), 'true');
  assert.ok(options().every(node => node.getAttribute('role') === 'option'));
  assert.deepEqual(names(), ['', '(unknown)', 'Alpha-5-mini', sharedModel, 'archive', 'gemini', 'local', 'openai/Alpha-5']);
  for (const draft of ['a', 'Ap', 'Ap 5']) type(draft);
  assert.deepEqual(names(), ['Alpha-5-mini', sharedModel, 'openai/Alpha-5']);
  key('ArrowDown');
  assert.equal(active().textContent, sharedModel);
  assert.equal(active().scrolled.block, 'nearest');
  key('ArrowUp');
  assert.equal(active().textContent, 'Alpha-5-mini');
  key('Escape');
  assert.equal(input.value, '');
  assert.equal(field('menu').hidden, true);
  harness('claude');
  input.emit('click');
  type('ap5');
  assert.deepEqual(names(), ['Alpha-5-mini', sharedModel]);
  key('ArrowDown');
  assert.equal(requests.length, 1);
  key('Enter');
  assert.equal(input.value, sharedModel);
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  await request(2, encoded).reply(project(sharedModel));
  input.emit('click');
  assert.deepEqual(options().filter(node => node.getAttribute('aria-selected') === 'true').map(node => node.textContent), [sharedModel]);
  type('zzz');
  assert.deepEqual(names(), []);
  assert.equal(field('no-match').textContent, 'No models');
  input.emit('blur');
  assert.equal(input.value, sharedModel);
  input.emit('click');
  type('mini');
  key('Escape');
  assert.equal(input.value, sharedModel);
  assert.equal(requests.length, 2);
  harness('codex');
  choose('(unknown)');
  await request(3, '?model=%28unknown%29').reply(project('(unknown)'));
  summary(field('pin'), 100, 'USD — · Unpriced', 'unpriced');
  choose('');
  await request(4).reply();
  assert.equal(field('clear').hidden, true);
  summary(field('pin'), 200, '$1.25 · Partial', 'partial');
});

test('selected local day persists through model and Cost changes while all five cards follow the model', async () => {
  const v = await view();
  const { field, cell, harness, choose, metric, request, project } = v;
  field('grid').emit('click', { target: cell(12, 33) });
  summary(field('pin'), 430, '$3.20 · Partial', 'partial');
  assert.match(field('pin').textContent, /November 29/);
  choose(sharedModel);
  assert.ok(field('cards').hidden && field('panel').hidden);
  await request(2, encoded).reply(project(sharedModel));
  summary(field('pin'), 200, '$2.50');
  assert.equal(state(cell(11)), 'zero');
  cards(v, 'tokens', true);
  harness('agy');
  assert.equal(field('model').value, sharedModel);
  assert.equal(state(cell(12)), 'zero');
  summary(field('pin'), 0, '$0.00');
  cards(v, 'tokens', true);
  harness('claude');
  metric('pricedUSD').emit('click');
  await request(3, encoded).reply(project(sharedModel));
  summary(field('pin'), 200, '$2.50');
  cards(v, 'usd', true);
  assert.equal(nodes(field('grid'), '.up-tv-c-date')[33].getAttribute('aria-pressed'), 'true');
  harness('');
  field('clear').emit('click');
  await request(4).reply();
  cards(v, 'usd');
  summary(field('pin'), 430, '$3.20 · Partial', 'partial');
});

test('refresh preserves the open combobox, active option and draft while updating choices on next edit', async () => {
  const { field, pop, env, history, entries, type, key, options, request, project } = await view();
  const input = field('model');
  input.focus();
  input.emit('focus');
  type('ap5');
  key('ArrowDown');
  const active = input.getAttribute('aria-activedescendant');
  const menu = field('menu');
  const next = structuredClone(history);
  next.harnesses.werk.rolling['35d'].models[0].model = 'new-name';
  env.set({ entries, tokenMatrix: next });
  env.poll();
  await flush();
  await request(2).reply();
  assert.equal(field('model'), input);
  assert.equal(env.doc.activeElement, input);
  assert.equal(field('menu'), menu);
  assert.equal(menu.hidden, false);
  assert.equal(input.value, 'ap5');
  assert.equal(input.getAttribute('aria-activedescendant'), active);
  assert.equal(options().length, 3);
  key('Enter');
  await request(3, encoded).reply(project(sharedModel));
  input.emit('click');
  type('nwm');
  assert.deepEqual(options().map(node => node.textContent), ['new-name']);
  assert.equal(pop.back(), true);
  assert.equal(menu.hidden, true);
  assert.equal(input.value, sharedModel);
});

test('model changes, tab switches and close abort stale work and ignore delayed completions', async () => {
  const { env, pop, field, choose, request, project, cell } = await view();
  choose('gemini');
  const stale = request(2, '?model=gemini');
  choose(sharedModel);
  assert.ok(stale.options.signal.aborted);
  await request(3, encoded).reply(project(sharedModel));
  await stale.reply(project('gemini'));
  summary(field('pin'), 200, '$2.50');
  field('grid').emit('pointermove', { target: cell(12), clientX: 1, clientY: 2 });
  assert.ok(env.rafQueue.some(frame => !frame.cancelled));
  env.set({ entries: quotaFixture(now), tokenMatrix: heatmapFixture(now).history });
  env.poll();
  await flush();
  const pending = request(4, encoded);
  modeButton(pop, 'matrix').emit('click');
  assert.ok(pending.options.signal.aborted);
  assert.ok(env.rafQueue.every(frame => frame.cancelled));
  modeButton(pop, 'heatmap').emit('click');
  await request(5, encoded).reply(project(sharedModel));
  await pending.reply(null, 503);
  assert.equal(state(field('status')), 'ready');
  assert.equal(field('model').value, sharedModel);
  summary(field('pin'), 200, '$2.50');
  field('clear').emit('click');
  const last = request(6);
  pop.close();
  assert.ok(last.options.signal.aborted);
  await last.reply();
  assert.equal(field('status'), null);
  const host = pop.el.querySelector('.up-token-view');
  assert.equal(host.getAttribute('aria-busy'), null);
  assert.equal(host.children.length, 0);
});

test('empty projections are zero, HTTP errors and malformed results restore all-model history', async () => {
  const { field, choose, project, metric, request, cell } = await view();
  choose('archive');
  await request(2, '?model=archive').reply({ ...project(), harnesses: {} });
  assert.equal(state(field('status')), 'ready');
  summary(field('pin'), 0, '$0.00');
  assert.equal(state(cell(12)), 'zero');
  assert.equal(nodes(field('cards'), '.is-zero').length, 5);
  metric('pricedUSD').emit('click');
  await request(3, '?model=archive').reply(null, 503);
  function fallback() {
    assert.equal(state(field('status')), 'error');
    assert.equal(field('status').hidden, false);
    assert.match(field('status').textContent, /Showing token history for all models/);
    assert.equal(field('model').value, '');
    assert.equal(field('clear').hidden, true);
    assert.equal(metric('total').getAttribute('aria-pressed'), 'true');
    assert.equal(state(cell(12)), 'used');
    summary(field('pin'), 500, 'USD —', 'unavailable');
    assert.ok(!field('cards').hidden && !field('panel').hidden);
  }
  fallback();
  choose(sharedModel);
  const invalid = project(sharedModel);
  invalid.harnesses.claude.hourly[0].offset = 840;
  await request(4, encoded).reply(invalid);
  fallback();
});
