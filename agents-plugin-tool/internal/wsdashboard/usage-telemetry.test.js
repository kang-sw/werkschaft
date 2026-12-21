const { test } = require('node:test');
const assert = require('node:assert/strict');
const { makeEnv, flush, nodes, open, modeButton } = require('./testdata/usage-token-env.cjs');
const { hour, quotaFixture, tokenFixture, slotIDs, telemetrySlots, telemetryResult } = require('./testdata/usage-token-fixture.cjs');

const now = Date.UTC(2026, 2, 9, 12, 34, 56);

function resetAt(slot, window, group = '') {
  const rw = (slot.resetWindows || []).find(r => r.window === window && (r.group || '') === group);
  if (rw) return rw.resetsAt;
  if (window === 'five_hour') return slot.resets?.[group || 'five_hour'] || 0;
  return 0;
}
function resetID(slot, window, group = '') {
  return slot.id + ':' + (group ? window + ':' + group : window) + ':' + resetAt(slot, window, group);
}
function resetOptionsOf(reset) {
  const out = [];
  (function walk(node) { (node.children || []).forEach(child => { if (child.tagName === 'option') out.push(child); walk(child); }); })(reset);
  return out;
}
function withGeminiReset(slot, at) {
  return { ...slot, resets: { ...slot.resets, gemini: at },
    resetWindows: (slot.resetWindows || []).map(rw => rw.window === 'five_hour' && rw.group === 'gemini' ? { ...rw, resetsAt: at } : rw) };
}

function resetClock(at) {
  return new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric',
    hour: '2-digit', minute: '2-digit', second: '2-digit' }).format(at);
}

function assertGeminiResult(pop, field, at, total, retained = false) {
  const reset = field('reset');
  assert.equal(reset.value, slotIDs.agy + ':five_hour:gemini:' + at);
  const selected = resetOptionsOf(reset).find(item => item.value === reset.value);
  // A retained applied option whose clock disappeared stays visible but disabled.
  assert.ok(selected && selected.disabled === retained);
  assert.ok(selected.textContent.endsWith(resetClock(at)));
  assert.ok(reset.title.endsWith(selected.textContent));
  const local = ms => new Date(ms - new Date(ms).getTimezoneOffset() * 60000)
    .toISOString().slice(0, 19).replace('T', ' ');
  const status = field('status');
  assert.equal(status.getAttribute('data-state'), 'ready');
  assert.match(status.textContent, /Gemini/);
  assert.ok(status.textContent.includes('[' + local(at - 5 * hour) + ', ' + local(now) + ')'), status.textContent);
  assert.equal(field('stat').querySelector('b').title, total);
  assert.equal(nodes(pop.el.querySelector('tfoot'), 'td')[5].title, total);
}

async function view(slots = telemetrySlots(now)) {
  const env = makeEnv({ now });
  const entries = quotaFixture(now);
  const history = { ...tokenFixture(now), slots };
  const requests = [];
  const fetch = env.window.fetch;
  let polls = 0;
  env.window.fetch = (url, options = {}) => {
    if (url.startsWith('/rail/usage?history=1')) polls++;
    if (!url.startsWith('/rail/usage/telemetry')) return fetch(url, options);
    // Permit delivery after abort to exercise the render guard independently.
    return new Promise(resolve => requests.push({
      url, options,
      async reply(body, status = 200) {
        resolve({ ok: status === 200, status, json: async () => body });
        await flush();
      }
    }));
  };
  const pop = await open(env, entries, history);
  modeButton(pop, 'telemetry').emit('click');
  const field = name => pop.el.querySelector('.up-pinned').querySelector('.up-tv-d-' + name);
  const click = name => field(name).emit('click');
  function change(name, value) {
    const input = field(name);
    if (input.type === 'checkbox') input.checked = value;
    else input.value = value;
    input.emit('change');
  }
  function edit(name, value) {
    const input = field(name);
    input.value = value;
    input.emit('input');
    input.emit('change');
  }
  function range(key) {
    return nodes(pop.el, '.up-tv-control').find(button => button.getAttribute('data-range') === key);
  }
  async function poll(nextSlots = slots) {
    const before = polls;
    env.set({ entries, tokenMatrix: { ...tokenFixture(now), slots: nextSlots } });
    env.poll();
    await flush();
    assert.equal(polls, before + 1);
  }
  function request(count, params) {
    assert.equal(requests.length, count);
    const req = requests.at(-1);
    const url = new URL(req.url, 'http://localhost');
    assert.equal(url.pathname, '/rail/usage/telemetry');
    assert.deepEqual([...url.searchParams].sort(), [...new URLSearchParams(params)].sort());
    assert.equal(req.options.method || 'GET', 'GET');
    assert.equal(req.options.cache, 'no-store');
    assert.equal(req.options.signal.aborted, false);
    assert.equal(field('status').getAttribute('data-state'), 'loading');
    return req;
  }
  return { env, pop, requests, request, field, click, change, edit, range, poll };
}

test('rolling presets stay local and legacy history needs no slot metadata', async () => {
  const { field, requests, range, poll } = await view(null);
  assert.ok(field('slot').disabled && field('reset').disabled);
  for (const preset of ['3h', '24h', '35d', '7d']) {
    range(preset).emit('click');
    assert.equal(range(preset).getAttribute('aria-pressed'), 'true');
  }
  await poll();
  assert.equal(requests.length, 0);
});

test('editing survives polling and each dismissal restores focus without a query', async () => {
  const { env, pop, requests, field, range, click, edit, poll } = await view();
  assert.equal(field('dialog'), null);
  for (const action of ['cancel', 'close', 'Escape', 'native', 'rail']) {
    const opener = range('custom');
    click('custom');
    const dialog = field('dialog');
    assert.equal(dialog.tagName, 'dialog');
    assert.equal(dialog.open, true);
    assert.equal(env.doc.activeElement, field('start-date'));
    for (const key of ['start', 'end']) {
      assert.equal(field(key + '-date').type, 'date');
      assert.equal(field(key + '-time').type, 'time');
      assert.equal(field(key + '-time').step, '1');
    }
    edit('start-time', '01:32:53');
    await poll();
    assert.equal(field('dialog'), dialog);
    assert.equal(field('start-time').value, '01:32:53');
    assert.equal(requests.length, 0);
    if (action === 'rail') assert.equal(pop.back(), true);
    else if (action === 'native') dialog.emit('cancel', { preventDefault() {} });
    else if (action === 'Escape') dialog.emit('keydown', { key: 'Escape', preventDefault() {}, stopPropagation() {} });
    else click(action);
    await flush();
    assert.equal(dialog.open, false);
    assert.equal(field('dialog'), null);
    assert.equal(env.doc.activeElement, opener);
    assert.equal(range('7d').getAttribute('aria-pressed'), 'true');
    assert.equal(requests.length, 0);
  }
});

test('Apply validates local wall time and requests one exact half-open interval across DST', async t => {
  const tz = process.env.TZ;
  t.after(() => {
    if (tz === undefined) delete process.env.TZ;
    else process.env.TZ = tz;
  });
  process.env.TZ = 'America/New_York';
  const { pop, requests, request, field, range, click, change, edit, poll } = await view();
  click('custom');
  edit('end-date', '2026-03-08');
  edit('end-time', '03:00:19');
  for (const [date, time, reason] of [
    ['', '01:00', /valid local/],
    ['2026-03-08', '02:15', /valid local/],
    ['2026-03-08', '03:00:19', /before/],
    ['2026-03-08', '03:00:20', /before/],
    ['2026-02-01', '12:00', /last 35 days/]
  ]) {
    edit('start-date', date);
    edit('start-time', time);
    click('apply');
    assert.match(field('validation').textContent, reason);
    assert.equal(requests.length, 0);
  }
  edit('start-date', '2026-03-08');
  edit('start-time', '01:59:47');
  edit('end-date', '2026-03-10');
  click('apply');
  assert.match(field('validation').textContent, /last 35 days/);
  edit('end-date', '2026-03-08');
  assert.equal(field('validation').textContent, '');
  assert.equal(requests.length, 0);
  click('apply');
  const startMs = Date.UTC(2026, 2, 8, 6, 59, 47);
  const endMs = Date.UTC(2026, 2, 8, 7, 0, 19);
  const req = request(1, { startMs, endMs });
  assert.equal(field('dialog'), null);
  assert.equal(range('custom').getAttribute('aria-pressed'), 'true');
  await poll();
  assert.equal(requests.length, 1);
  assert.equal(req.options.signal.aborted, false);
  await req.reply(telemetryResult(startMs, endMs));
  assert.equal(field('status').getAttribute('data-state'), 'ready');
  assert.match(field('status').textContent, /\[2026-03-08 01:59:47, 2026-03-08 03:00:19\)/);
  assert.equal(field('stat').querySelector('b').title, '3,000');
  const rows = nodes(pop.el, '.up-tv-d-row');
  assert.deepEqual(Object.fromEntries(rows.map(row => [row.getAttribute('data-harness'), nodes(row, 'td')[5].title])),
    { claude: '0', codex: '1,000', agy: '0', werk: '2,000', 'pi-rpc': '0' });
  assert.equal(pop.el.querySelector('tfoot').querySelector('.d-price-value').textContent, '$0.75');
  assert.equal(nodes(pop.el, '.up-tv-d-model').length, 2);
  await poll();
  click('custom');
  assert.equal(field('start-time').value, '01:59:47');
  edit('start-time', '01:20');
  click('cancel');
  assert.equal(requests.length, 1);
  assert.equal(field('stat').querySelector('b').title, '3,000');
  change('slot', slotIDs.unified);
  await request(2, { startMs, endMs, slot: slotIDs.unified }).reply(telemetryResult(startMs, endMs));
  click('custom');
  edit('start-time', '01:23');
  click('apply');
  await request(3, { startMs: Date.UTC(2026, 2, 8, 6, 23), endMs, slot: slotIDs.unified })
    .reply(telemetryResult(Date.UTC(2026, 2, 8, 6, 23), endMs));
});

test('reset options preserve opaque slot identity, family and availability', async () => {
  const slots = telemetrySlots(now);
  const { pop, requests, request, field, range, change, poll } = await view(slots);
  const slot = field('slot'), reset = field('reset'), all = field('all');
  assert.equal(slot.tagName, 'select');
  assert.equal(reset.tagName, 'select');
  assert.equal(all.type, 'checkbox');
  assert.equal(all.parentNode.hidden, true);
  const choices = new Map(slot.children.map(item => [item.value, item.textContent]));
  assert.deepEqual([...choices.keys()], ['', ...slots.map(item => item.id)]);
  assert.match(choices.get(slotIDs.claude), /Claude.*Default/);
  assert.match(choices.get(slotIDs.unified), /Codex \/ OpenAI.*work.*Unified/);
  assert.match(choices.get(slotIDs.router), /OpenRouter/);
  assert.match(choices.get(slotIDs.historical), /#f9cfe3f8.*Historical/);
  const groups = reset.children.filter(item => item.tagName === 'optgroup');
  assert.deepEqual(groups.map(g => g.label ?? g.getAttribute('label')), ['5H reset', '7D reset']);
  const options = resetOptionsOf(reset).filter(item => item.value !== '');
  const agy = slots.find(item => item.id === slotIDs.agy);
  // Only slots/groups with a valid clock appear: claude 5H, unified 5H+7D,
  // AgY both groups x both windows, router 7D-only. Idle/Pi/historical and
  // router 5H produce no disabled noise rows.
  const planned = [];
  for (const item of slots) {
    for (const rw of item.resetWindows || []) planned.push({ item, window: rw.window, group: rw.group || '', at: rw.resetsAt });
  }
  assert.equal(options.length, planned.length);
  assert.equal(groups[0].children.length, planned.filter(p => p.window === 'five_hour').length);
  assert.equal(groups[1].children.length, planned.filter(p => p.window === 'seven_day').length);
  for (const p of planned) {
    const option = options.find(el => el.value === resetID(p.item, p.window, p.group));
    assert.ok(option, resetID(p.item, p.window, p.group));
    assert.equal(option.getAttribute('data-slot'), p.item.id);
    assert.equal(option.getAttribute('data-window'), p.window);
    assert.equal(option.getAttribute('data-group'), p.group || p.window);
    assert.equal(option.disabled, false);
    assert.ok(option.textContent.includes(resetClock(p.at)));
    if (p.item === agy) assert.match(option.textContent, p.group === 'gemini' ? /Gemini/ : /Claude\/GPT/);
  }
  for (const noisy of [slotIDs.idle, slotIDs.pi, slotIDs.historical]) {
    assert.ok(!options.some(el => el.getAttribute('data-slot') === noisy), noisy);
  }
  assert.ok(!options.some(el => el.value.endsWith(':0')));
  assert.equal(requests.length, 0);
  change('slot', slotIDs.historical);
  await request(1, { preset: '7d', slot: slotIDs.historical })
    .reply(telemetryResult(now - 168 * hour, now, { werk: 'retained-model' }));
  range('24h').emit('click');
  await request(2, { preset: '24h', slot: slotIDs.historical })
    .reply(telemetryResult(now - 24 * hour, now, {}));
  assert.equal(field('stat').querySelector('b').title, '0');
  const unified = slots.find(item => item.id === slotIDs.unified);
  change('reset', resetID(unified, 'five_hour'));
  assert.equal(slot.value, slotIDs.unified);
  assert.equal(all.parentNode.hidden, true);
  const at = unified.resets.five_hour;
  await request(3, { reset: 1, window: 'five_hour', slot: slotIDs.unified }).reply(telemetryResult(at - 5 * hour, now));
  assert.match(field('status').textContent, /\.215, /);
  const gemini = { reset: 1, window: 'five_hour', slot: agy.id, group: 'gemini' };
  const geminiStart = agy.resets.gemini - 5 * hour;
  change('reset', resetID(agy, 'five_hour', 'gemini'));
  assert.equal(slot.value, agy.id);
  assert.equal(all.parentNode.hidden, false);
  assert.equal(all.checked, false);
  await request(4, gemini).reply(telemetryResult(geminiStart, now, { agy: 'gemini-3' }));
  change('all', true);
  // The server can roll the window forward before history advertises the new reset.
  const resolved = telemetryResult(geminiStart + hour, now, { agy: 'gemini-3' });
  await request(5, { ...gemini, scope: 'all' }).reply(resolved);
  const resolvedAt = resolved.startMs + 5 * hour;
  assertGeminiResult(pop, field, resolvedAt, '1,000');
  await poll(slots.map(item => item === agy ? withGeminiReset(item, resolvedAt + hour) : item));
  assert.equal(requests.length, 5);
  assert.equal(all.checked, true);
  assert.match(field('status').textContent, /All AgY models/);
  assertGeminiResult(pop, field, resolvedAt, '1,000', true);
  change('reset', resetID(agy, 'five_hour', 'claude_gpt'));
  assert.equal(all.checked, false);
  await request(6, { reset: 1, window: 'five_hour', slot: agy.id, group: 'claude_gpt' })
    .reply(telemetryResult(agy.resets.claude_gpt - 5 * hour, now, { agy: 'claude-4' }));
  change('slot', slotIDs.router);
  assert.equal(reset.value, '');
  assert.equal(all.parentNode.hidden, true);
  await request(7, { preset: '24h', slot: slotIDs.router }).reply(telemetryResult(now - 24 * hour, now, {}));
  change('slot', '');
  assert.equal(range('24h').getAttribute('aria-pressed'), 'true');
  assert.equal(field('status').hidden, true);
  assert.equal(requests.length, 7);
});

test('history offers new reset clocks without changing the applied interval or totals', async () => {
  const slots = telemetrySlots(now);
  const agy = slots.find(item => item.id === slotIDs.agy);
  const { pop, requests, request, field, change, poll } = await view(slots);
  const first = agy.resets.gemini;
  const next = first + hour;
  const query = { reset: 1, window: 'five_hour', group: 'gemini', slot: agy.id };
  const option = at => resetOptionsOf(field('reset')).find(item => item.value === agy.id + ':five_hour:gemini:' + at);
  const refresh = gemini => poll(slots.map(item => item === agy ? withGeminiReset(item, gemini) : item));

  change('reset', resetID(agy, 'five_hour', 'gemini'));
  await request(1, query).reply(telemetryResult(first - 5 * hour, now, { agy: 'gemini-3' }));
  assertGeminiResult(pop, field, first, '1,000');

  await refresh(next);
  assert.equal(requests.length, 1);
  assertGeminiResult(pop, field, first, '1,000', true);
  assert.equal(option(next).disabled, false);
  assert.ok(option(next).textContent.endsWith(resetClock(next)));

  change('reset', option(next).value);
  await request(2, query).reply(telemetryResult(next - 5 * hour, now, {}));
  assert.equal(option(first), undefined);
  assertGeminiResult(pop, field, next, '0');

  await refresh();
  // No disabled :0 noise row is synthesized; the applied clock is retained
  // as the single disabled extra option until the user switches away.
  assert.equal(option(0), undefined);
  assert.ok(option(next) && option(next).disabled);
  assert.ok(option(next).textContent.endsWith(resetClock(next)));
  assertGeminiResult(pop, field, next, '0', true);
  assert.equal(requests.length, 2);
});

test('seven-day resets group under 7D, legacy resets fall back, absent AgY groups stay absent', async () => {
  const custom = [
    { id: 'agy7', harness: 'agy', label: 'default', resetWindows: [
      { window: 'seven_day', group: 'gemini', resetsAt: now + 2 * 24 * hour },
      { window: 'five_hour', group: 'gemini', resetsAt: now + hour }] },
    { id: 'codex7', harness: 'codex', label: 'work', resetWindows: [{ window: 'seven_day', resetsAt: now + 3 * 24 * hour }] },
    { id: 'legacy', harness: 'claude', label: 'default', resets: { five_hour: now + 2 * hour } },
    { id: 'empty', harness: 'pi-rpc', label: 'default' }
  ];
  const { field, request, change } = await view(custom);
  const reset = field('reset');
  const groups = reset.children.filter(item => item.tagName === 'optgroup');
  assert.deepEqual(groups.map(g => g.label ?? g.getAttribute('label')), ['5H reset', '7D reset']);
  const options = resetOptionsOf(reset).filter(item => item.value !== '');
  assert.deepEqual(options.map(item => item.value), [
    'agy7:five_hour:gemini:' + (now + hour),
    'legacy:five_hour:' + (now + 2 * hour),
    'agy7:seven_day:gemini:' + (now + 2 * 24 * hour),
    'codex7:seven_day:' + (now + 3 * 24 * hour)
  ]);
  assert.ok(!options.some(item => item.value.includes('claude_gpt')));
  assert.ok(!options.some(item => item.getAttribute('data-slot') === 'empty'));
  change('reset', 'codex7:seven_day:' + (now + 3 * 24 * hour));
  await request(1, { reset: 1, window: 'seven_day', slot: 'codex7' })
    .reply(telemetryResult(now + 3 * 24 * hour - 7 * 24 * hour, now, {}));
  assert.equal(field('status').getAttribute('data-state'), 'ready');
  assert.equal(reset.value, 'codex7:seven_day:' + (now + 3 * 24 * hour));
  change('reset', 'agy7:seven_day:gemini:' + (now + 2 * 24 * hour));
  await request(2, { reset: 1, window: 'seven_day', slot: 'agy7', group: 'gemini' })
    .reply(telemetryResult(now + 2 * 24 * hour - 7 * 24 * hour, now, { agy: 'gemini-3' }));
  assert.equal(field('status').getAttribute('data-state'), 'ready');
  assert.equal(field('all').parentNode.hidden, false);
});

test('zero resets show a single disabled missing placeholder', async () => {
  const { field } = await view([
    { id: 'x1', harness: 'claude', label: 'default' },
    { id: 'x2', harness: 'pi-rpc', label: 'default' }
  ]);
  const reset = field('reset');
  assert.equal(reset.disabled, true);
  assert.equal(reset.children.filter(item => item.tagName === 'optgroup').length, 0);
  const options = resetOptionsOf(reset);
  assert.equal(options.length, 1);
  assert.equal(options[0].value, '');
  assert.equal(options[0].disabled, true);
  assert.equal(options[0].textContent, 'Reset unavailable');
});

test('bounded empty reset intervals render zero totals with the exact clock; reversed and non-reset equality error', async () => {
  const skew4 = 4 * 60 * 1000;
  const cases = [
    { id: 'e5', window: 'five_hour', at: now + 5 * hour, anchor: now },
    { id: 'e5s', window: 'five_hour', at: now + 5 * hour + skew4, anchor: now + skew4 },
    { id: 'e7', window: 'seven_day', at: now + 7 * 24 * hour, anchor: now },
    { id: 'e7s', window: 'seven_day', at: now + 7 * 24 * hour + skew4, anchor: now + skew4 }
  ];
  const slots = cases.map(c => ({ id: c.id, harness: 'codex', label: c.id,
    resetWindows: [{ window: c.window, resetsAt: c.at }] }));
  const { field, request, change } = await view(slots);
  let count = 0;
  for (const c of cases) {
    const id = c.id + ':' + c.window + ':' + c.at;
    change('reset', id);
    await request(++count, { reset: 1, window: c.window, slot: c.id })
      .reply(telemetryResult(c.anchor, c.anchor, {}));
    assert.equal(field('status').getAttribute('data-state'), 'ready', c.id);
    assert.equal(field('reset').value, id, c.id);
    assert.equal(field('stat').querySelector('b').title, '0', c.id);
    const selected = resetOptionsOf(field('reset')).find(item => item.value === id);
    assert.ok(selected.textContent.endsWith(resetClock(c.at)), c.id);
    assert.equal(c.anchor + (c.window === 'seven_day' ? 7 * 24 * hour : 5 * hour), c.at);
  }
  // Reversed bounds error in reset mode.
  change('reset', cases[3].id + ':seven_day:' + cases[3].at);
  await request(++count, { reset: 1, window: 'seven_day', slot: 'e7s' })
    .reply(telemetryResult(cases[2].anchor + 1, cases[2].anchor, {}));
  assert.equal(field('status').getAttribute('data-state'), 'error');
  // Non-finite bounds error in reset mode.
  change('reset', cases[0].id + ':five_hour:' + cases[0].at);
  await request(++count, { reset: 1, window: 'five_hour', slot: 'e5' })
    .reply(telemetryResult(Infinity, Infinity, {}));
  assert.equal(field('status').getAttribute('data-state'), 'error');
  // Equality still errors outside reset mode (preset).
  change('slot', 'e5');
  await request(++count, { preset: '7d', slot: 'e5' }).reply(telemetryResult(now, now, {}));
  assert.equal(field('status').getAttribute('data-state'), 'error');
});

test('a rejected selection waits for explicit retry and a late reply cannot replace newer totals', async () => {
  const { pop, requests, request, change, field, click, poll } = await view();
  change('slot', slotIDs.claude);
  const stale = request(1, { preset: '7d', slot: slotIDs.claude });
  change('slot', slotIDs.unified);
  assert.equal(stale.options.signal.aborted, true);
  const query = { preset: '7d', slot: slotIDs.unified };
  await request(2, query).reply(null, 503);
  assert.equal(field('status').getAttribute('data-state'), 'error');
  assert.equal(field('retry').hidden, false);
  const wrap = pop.el.querySelector('.up-tv-d-table-wrap');
  assert.equal(wrap.hidden, true);
  await poll();
  assert.equal(requests.length, 2);
  click('retry');
  await request(3, query).reply(telemetryResult(now - 168 * hour, now));
  assert.equal(wrap.hidden, false);
  assert.equal(field('status').getAttribute('data-state'), 'ready');
  await stale.reply(telemetryResult(now - 168 * hour, now, { claude: 'stale-model' }));
  assert.equal(field('stat').querySelector('b').title, '3,000');
  assert.doesNotMatch(wrap.textContent, /stale-model/);
  nodes(wrap, '.up-tv-sort')[0].emit('click');
  change('showZero', false);
  await poll([]);
  assert.equal(field('slot').value, slotIDs.unified);
  assert.equal(field('slot').children.find(option => option.value === slotIDs.unified).disabled, true);
  assert.equal(requests.length, 3);
});

for (const action of ['switch', 'close']) {
  test('telemetry ' + action + ' aborts pending work and clears exact selection and dialog', async () => {
    const { pop, requests, request, change, field, click, range } = await view();
    const agy = telemetrySlots(now).find(item => item.id === slotIDs.agy);
    change('reset', resetID(agy, 'five_hour', 'gemini'));
    const req = request(1, { reset: 1, window: 'five_hour', group: 'gemini', slot: slotIDs.agy });
    click('custom');
    const dialog = field('dialog');
    if (action === 'switch') modeButton(pop, 'matrix').emit('click');
    else pop.close();
    assert.equal(req.options.signal.aborted, true);
    assert.equal(dialog.open, false);
    assert.equal(field('dialog'), null);
    if (action === 'switch') modeButton(pop, 'telemetry').emit('click');
    else {
      pop.open();
      pop.el.hidden = false;
      pop.focus();
      await flush();
    }
    await req.reply(telemetryResult(now - hour, now, { agy: 'stale-model' }));
    assert.equal(field('slot').value, '');
    assert.equal(field('reset').value, '');
    assert.equal(field('status').hidden, true);
    assert.equal(range('7d').getAttribute('aria-pressed'), 'true');
    assert.doesNotMatch(pop.el.textContent, /stale-model/);
    assert.equal(requests.length, 1);
  });
}
