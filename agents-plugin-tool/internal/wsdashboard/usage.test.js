const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const { findForbiddenHas } = require('./testdata/css-forbidden-has.cjs');
const { environment, flush, groups, nodes } = require('./testdata/usage-quota-fixture.cjs');

async function chartFixture({ history = 'ok', resetKnown = true, stale = false, percents = [10, 60], weekly = false, locale = 'en' } = {}) {
  const start = Date.UTC(2026, 10, 15, 8, 0), duration = 5 * 3600000, asOf = start + 0.4 * duration;
  const env = environment(asOf + (stale ? 42 * 60000 : 0), locale), resetsAt = resetKnown ? start + duration : 0;
  const samples = percents.map((percent, i) => ({ harness: 'claude', kind: 'five_hour', source: '<safe-source>', resetsAt, asOf: start + (i ? 0.4 : 0.2) * duration, percent }));
  const entry = { harness: 'claude', source: '<safe-source>', asOf, windows: [samples.at(-1)] };
  if (weekly) entry.windows.unshift({ kind: 'seven_day', percent: 99, asOf, resetsAt: asOf + 4 * 86400000 });
  const payload = { entries: [entry] };
  if (history !== 'missing') payload.history = { schema_version: 1, status: history, samples };
  env.set(payload);
  let placeCount = 0;
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => { placeCount++; }, () => {}); pop.open(); await flush();
  return { env, pop, payload, placeCount: () => placeCount };
}

test('unified 5H and 7D charts draw Mode A progress and switch to Mode B timeline with exact bounds and date labels', async () => {
  const { pop, placeCount } = await chartFixture({ weekly: true });
  const panels = nodes(pop.el, '.up-cpanel');
  assert.equal(panels.length, 2);
  assert.equal(panels[0].attributes['data-kind'], 'five_hour');
  assert.equal(panels[1].attributes['data-kind'], 'seven_day');
  const chart5 = panels[0].querySelector('.usage-chart');
  assert.equal(chart5.attributes.role, 'img');
  assert.match(chart5.attributes['aria-label'], /not prediction/);
  assert.equal(nodes(chart5, '.usage-ideal')[0].attributes['stroke-dasharray'], '4 4');
  assert.equal(nodes(chart5, '.usage-pace-corridor').length, 0);
  assert.ok(nodes(chart5, '.usage-actual').length >= 1);
  assert.equal(nodes(chart5, '.usage-point-current')[0].attributes.r, '4');
  assert.equal(nodes(chart5, '.up-pin').length, 1);
  assert.equal(nodes(chart5, '.up-pin')[0].textContent, 'Cl');
  const chart7 = panels[1].querySelector('.usage-chart');
  assert.equal(nodes(chart7, '.usage-pace-corridor').length, 1);
  const wash = nodes(chart7, '.up-wash');
  assert.equal(wash.length, 1);
  const X = day => 30 + day / 8 * (300 - 46 - 30);
  const Y = percent => 186 - percent / 100 * (186 - 14);
  assert.equal(wash[0].attributes.points, `${X(0)},${Y(0)} ${X(7)},${Y(100)} ${X(0)},${Y(100)}`);
  assert.equal(nodes(chart7, '.usage-day-grid').length, 7);
  assert.deepEqual(nodes(chart7, '.usage-day-label').map(label => label.textContent), ['1D', '2D', '3D', '4D', '5D', '6D', '7D', '8D']);
  assert.equal(nodes(chart7, '.usage-ideal').length, 0);
  assert.equal(panels[1].querySelector('.up-cp-s').textContent, 'local-midnight 7D pace → usage %');
  const weeklySeries = nodes(pop.el, '.up-hr').find(row => row.attributes['data-k'] === 'claude');
  pop.el.emit('mouseover', { target: weeklySeries });
  assert.equal(nodes(chart7, '.up-fxd').length, 1);
  assert.match(nodes(chart7, '.up-fxd')[0].attributes.d, /^M\d+(?:\.\d+)? \d+(?:\.\d+)?L\d+(?:\.\d+)? \d+(?:\.\d+)?$/);
  assert.ok(!pop.el.textContent.includes('<safe-source>'));

  // Timeline repositions the popover and draws date labels and Gantt lanes.
  const placesBefore = placeCount();
  const modeBtns = nodes(pop.el.querySelector('.up-axis-seg'), '.up-as-opt');
  assert.equal(modeBtns.length, 2);
  assert.equal(modeBtns[0].attributes['aria-selected'], 'true');
  modeBtns[1].emit('click');
  assert.equal(modeBtns[1].attributes['aria-selected'], 'true');
  assert.ok(placeCount() > placesBefore, 'mode toggle invokes railPopPlace');
  const panelsB = nodes(pop.el, '.up-cpanel');
  const chart5B = panelsB[0].querySelector('.usage-chart');
  const chart7B = panelsB[1].querySelector('.usage-chart');
  assert.equal(nodes(chart5B, '.up-gl').length, 1);
  assert.equal(nodes(chart5B, '.usage-now').length, 1);
  assert.equal(nodes(chart5B, '.up-bound-label').length, 2);
  assert.ok(nodes(chart7B, '.usage-day-label').length >= 2);
  // 7D date labels carry M/D + weekday format.
  assert.match(nodes(chart7B, '.usage-day-label')[0].textContent, /\d+\/\d+\s+\S+/);
  // Group 2 placeholder is present.
  assert.ok(pop.el.querySelector('.up-ph'));
});

test('7D progress dots align distinct reset hours while 5H remains normalized', async () => {
  const env = environment(Date.UTC(2026, 10, 15, 12, 0), 'en');
  const windows = [
    { harness: 'claude', source: 'Claude push', asOf: Date.UTC(2026, 10, 9, 3), percent: 20, resetsAt: Date.UTC(2026, 10, 16, 3), kind: 'seven_day' },
    { harness: 'codex', source: 'via Codex CLI', asOf: Date.UTC(2026, 10, 9, 17), percent: 40, resetsAt: Date.UTC(2026, 10, 16, 17), kind: 'seven_day' }
  ];
  const fiveHourWindows = windows.map((w, i) => ({ ...w, kind: 'five_hour', resetsAt: Date.UTC(2026, 10, 16, 3 + i * 5) }));
  env.set({ entries: windows.map((w, i) => ({ harness: w.harness, source: w.source, asOf: w.asOf, windows: [w, fiveHourWindows[i]] })), history: { schema_version: 1, status: 'ok', samples: [...windows, ...fiveHourWindows] } });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  const chart7 = nodes(pop.el, '.up-cpanel')[1].querySelector('.usage-chart');
  const dots = nodes(chart7, '.usage-point-current').map(dot => Number(dot.attributes.cx));
  assert.equal(dots.length, 2);
  assert.notEqual(dots[0], dots[1], 'different local reset hours produce distinct start-of-day offsets');
  assert.equal(nodes(pop.el, '.up-cpanel')[0].querySelector('.usage-ideal').attributes['stroke-dasharray'], '4 4');
});

test('Mode B anchors stale pin at X(s.at) rather than Now and keeps legend collapsible', async () => {
  const { pop, placeCount } = await chartFixture({ stale: true });
  const legendBtn = pop.el.querySelector('.up-legend-btn');
  const legendBox = pop.el.querySelector('.up-legend');
  assert.equal(legendBox.hidden, true);
  const placesBefore = placeCount();
  legendBtn.emit('click');
  assert.equal(legendBox.hidden, false);
  assert.ok(placeCount() > placesBefore);
  assert.ok(legendBox.textContent.includes('Ideal burn, not prediction'));

  // Switch to timeline mode and verify stale dot/pin sits strictly left of Now line.
  nodes(pop.el, '.up-as-opt')[1].emit('click');
  const chart5 = nodes(pop.el, '.up-cpanel')[0].querySelector('.usage-chart');
  const dotX = Number(chart5.querySelector('.usage-point-current').attributes.cx);
  const nowX = Number(chart5.querySelector('.usage-now').attributes.x1);
  assert.ok(dotX < nowX - 5, `stale point (${dotX}) stays left of Now (${nowX})`);
  assert.equal(chart5.querySelector('.usage-point-current').attributes.fill, 'var(--wb-muted-fg)');
  assert.equal(pop.el.querySelector('.up-sync').attributes['data-tone'], 'warn');
  assert.ok(pop.el.querySelector('.up-nc-clk'));
});

test('hover/click focus dims other harnesses with zero SVG re-render, and Esc/blank click unlocks', async () => {
  const start = Date.UTC(2026, 10, 15, 8, 0), dur = 5 * 3600000, at = start + 0.4 * dur;
  const env = environment(at, 'en');
  env.set({
    entries: [
      { harness: 'claude', source: 'Claude push', asOf: at, windows: [{ kind: 'five_hour', percent: 40, asOf: at, resetsAt: start + dur }, { kind: 'seven_day', percent: 55, asOf: at, resetsAt: at + 3 * 86400000 }] },
      { harness: 'codex', source: 'via Codex CLI', asOf: at, windows: [{ kind: 'five_hour', percent: 25, asOf: at, resetsAt: start + dur }, { kind: 'seven_day', percent: 35, asOf: at, resetsAt: at + 4 * 86400000 }] }
    ]
  });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();

  const svgsBefore = nodes(pop.el, '.usage-chart');
  assert.equal(svgsBefore.length, 2);
  const claudeRow = nodes(pop.el, '.up-hr').find(r => r.attributes['data-k'] === 'claude');
  const codexRow = nodes(pop.el, '.up-hr').find(r => r.attributes['data-k'] === 'codex');
  assert.ok(claudeRow && codexRow);

  // Hover Claude row -> Claude focused, Codex dimmed, callouts unhidden, exact same SVG nodes.
  pop.el.emit('mouseover', { target: claudeRow });
  assert.deepEqual(nodes(pop.el, '.usage-chart'), svgsBefore, 'hover must not re-render SVGs');
  assert.ok(claudeRow.className.includes('is-focus'));
  assert.ok(codexRow.className.includes('is-dim'));
  const claudeSeries = nodes(pop.el, '.up-ser').filter(s => s.attributes['data-k'] === 'claude');
  const codexSeries = nodes(pop.el, '.up-ser').filter(s => s.attributes['data-k'] === 'codex');
  assert.ok(claudeSeries.every(s => s.className.includes('is-focus')));
  assert.ok(codexSeries.every(s => s.className.includes('is-dim')));
  const visibleCallouts = nodes(pop.el, '.up-callout').filter(c => !c.hidden);
  assert.equal(visibleCallouts.length, 2);

  // Click locks focus; mouseleave keeps lock; pop.back() (Esc hook) unlocks without closing.
  pop.el.emit('click', { target: claudeRow });
  pop.el.emit('mouseleave');
  assert.ok(claudeRow.className.includes('is-focus'), 'locked focus survives mouseleave');
  assert.equal(pop.back(), true, 'back() consumes Escape when locked');
  assert.ok(!claudeRow.className.includes('is-focus'));
  assert.equal(pop.back(), false, 'second Escape lets host close popover');

  // Click lock again then click blank space to unlock.
  pop.el.emit('click', { target: codexRow });
  assert.ok(codexRow.className.includes('is-focus'));
  pop.el.emit('click', { target: pop.el });
  assert.ok(!codexRow.className.includes('is-focus'));
  assert.deepEqual(nodes(pop.el, '.usage-chart'), svgsBefore);
});

test('all eleven locales localize popup chrome, charts, rows, and preview strings with no raw keys', async () => {
  const locales = fs.readdirSync(__dirname + '/../wsi18n/tables').map(name => name.replace('.json', ''));
  assert.equal(locales.length, 11);
  for (const locale of locales) {
    const { env, pop } = await chartFixture({ weekly: true, stale: true, locale });
    const t = key => env.window.wsT('js.usage.' + key);
    assert.equal(pop.el.attributes['aria-label'], t('heading'));
    assert.equal(pop.el.querySelector('.usage-close').attributes['aria-label'], t('close'));
    assert.ok(pop.el.textContent.includes(t('mode_progress')), locale);
    assert.ok(pop.el.textContent.includes(t('mode_timeline')), locale);
    assert.ok(pop.el.textContent.includes(t('group1_title')), locale);
    assert.ok(pop.el.textContent.includes(t('group2_title')), locale);
    assert.ok(pop.el.textContent.includes(t('werk_setup_cta')), locale);
    pop.el.querySelector('.up-legend-btn').emit('click');
    assert.ok(pop.el.querySelector('.up-legend').textContent.includes(t('ideal')), locale);
    assert.doesNotMatch(pop.el.textContent, /js\.usage\.|<safe-source>/, locale);
  }
});

test('missing, empty and unavailable history and unknown resets degrade truthfully', async () => {
  for (const history of ['missing', 'empty', 'unavailable']) {
    const { pop } = await chartFixture({ history });
    const chart5 = nodes(pop.el, '.up-cpanel')[0].querySelector('.usage-chart');
    assert.equal(nodes(chart5, '.usage-point').length, 1);
    assert.equal(nodes(chart5, '.usage-actual').length, 0);
    assert.equal(nodes(chart5, '.usage-ideal').length, 1);
  }
  const { pop: unkPop } = await chartFixture({ resetKnown: false });
  const chartUnk = nodes(unkPop.el, '.up-cpanel')[0].querySelector('.usage-chart');
  assert.equal(nodes(chartUnk, '.usage-point').length, 1);
  assert.equal(nodes(chartUnk, '.usage-ideal').length, 0);
  assert.equal(nodes(chartUnk, '.usage-actual').length, 0);
});

test('clip-path ids remain unique across redraws and repeated mounts', async () => {
  const { env, pop } = await chartFixture({ weekly: true });
  const first = nodes(pop.el, 'clipPath').map(g => g.attributes.id);
  env.ticks[0].fn(); await flush();
  const second = nodes(pop.el, 'clipPath').map(g => g.attributes.id);
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const another = mounted.makePopover(() => {}, () => {}); another.open(); await flush();
  const third = nodes(another.el, 'clipPath').map(g => g.attributes.id);
  for (const ids of [first, second, third]) assert.ok(ids.length > 0);
  const all = [...first, ...second, ...third]; assert.equal(new Set(all).size, all.length);
});

test('7D excess clips follow each series pace while 5H keeps its normalized clip', async () => {
  const now = new Date(2026, 10, 15, 12).getTime();
  const fiveReset = now + 4 * 3600000;
  const midnightReset = new Date(2026, 10, 22).getTime();
  const lateReset = new Date(2026, 10, 22, 3).getTime();
  const env = environment(now);
  const windows = (harness, source, reset, percent) => [
    { harness, kind: 'five_hour', source, asOf: now, percent, resetsAt: fiveReset },
    { harness, kind: 'seven_day', source, asOf: now, percent, resetsAt: reset }
  ];
  env.set({
    entries: [
      { harness: 'claude', source: 'midnight', asOf: now, windows: windows('claude', 'midnight', midnightReset, 20) },
      { harness: 'codex', source: 'late', asOf: now, windows: windows('codex', 'late', lateReset, 30) }
    ],
    history: { schema_version: 1, status: 'ok', samples: [
      ...windows('claude', 'midnight', midnightReset, 10).map(w => ({ ...w, asOf: now - 10 * 60000 })),
      ...windows('codex', 'late', lateReset, 15).map(w => ({ ...w, asOf: now - 10 * 60000 }))
    ] }
  });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  const chart = kind => nodes(pop.el, '.up-cpanel').find(panel => panel.attributes['data-kind'] === kind).querySelector('.usage-chart');
  const clip = (chartNode, key) => {
    const layer = nodes(chartNode, '.up-clayer-focus').find(node => node.attributes['data-k'] === key);
    assert.ok(layer, key);
    return layer.querySelector('polygon').attributes.points.split(' ').flatMap(point => point.split(',').map(Number));
  };
  assert.deepEqual(clip(chart('five_hour'), 'claude'), [30, 186, 254, 14, 254, 0, 30, 0]);
  assert.deepEqual(clip(chart('seven_day'), 'claude'), [30, 186, 226, 14, 254, 14, 254, 0, 30, 0]);
  assert.deepEqual(clip(chart('seven_day'), 'codex'), [30, 186, 33.5, 186, 229.5, 14, 254, 14, 254, 0, 30, 0]);
});

test('usage ordering, expired windows and thresholds', () => {
  const u = environment().window.WsUsage;
  const entries = [
    { harness: 'agy', group: 'claude_gpt', windows: [{ percent: 95, resetsAt: 50 }] },
    { harness: 'codex', windows: [{ percent: 80, resetsAt: 50 }] },
    { harness: 'agy', group: 'gemini', windows: [{ percent: 15, resetsAt: 50 }] },
    { harness: 'claude', windows: [{ percent: 99, resetsAt: 5 }, { percent: 40, resetsAt: 50 }] }
  ];
  assert.deepEqual(
    u.sorted(entries).map(e => e.group ? e.harness + ':' + e.group : e.harness),
    ['claude', 'codex', 'agy:gemini', 'agy:claude_gpt']
  );
  assert.equal(entries[0].harness, 'agy');
  assert.equal(u.active(entries[3], 10).length, 1);
  for (const [p, want] of [[79, 'normal'], [80, 'warning'], [94, 'warning'], [95, 'critical']]) assert.equal(u.level(p, 80, 95), want);
});

test('footer and popover show detected harnesses, safe text, and retain last value on failure', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at), reset = at + 3600000;
  env.set({ warnPercent: 80, critPercent: 95, entries: [
    { harness: 'claude', plan: 'max', source: 'Claude push', asOf: at, windows: [{ kind: 'five_hour', percent: 35, resetsAt: reset, asOf: at }, { kind: 'seven_day', percent: 82, resetsAt: reset + 86400000, asOf: at }] },
    { harness: 'codex', plan: '<fake-plan>', source: 'via Pi', status: 'Pi token expired - open Pi to refresh', asOf: at, windows: [{ kind: 'seven_day', percent: 96, resetsAt: reset + 86400000, asOf: at }] }
  ] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  assert.equal(groups(env.button).length, 2);
  assert.equal(nodes(groups(env.button)[0], '.usage-meter').length, 2);
  assert.equal(nodes(groups(env.button)[1], '.usage-meter').length, 1);
  assert.match(groups(env.button)[1].querySelector('.usage-meter').title, /^Codex \/ GPT Weekly: 96%; /);
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); pop.focus(); await flush();
  const text = pop.el.textContent;
  assert.ok(text.indexOf('Claude') < text.indexOf('Codex'));
  for (const s of ['96%', 'Weekly', '5-hour']) assert.ok(text.includes(s), s);
  for (const source of ['via Pi', 'Claude push']) assert.ok(!text.includes(source), source);
  assert.equal(pop.el.attributes.role, 'dialog');
  assert.equal(pop.el.focused, true);
  assert.equal(env.calls[1].url, '/rail/usage?history=1&refresh=1');
  assert.equal(env.calls[0].url, '/rail/usage?history=1');
  assert.equal(env.calls[1].options.headers['X-WS-Usage-Refresh'], '1');
  assert.equal(env.calls[0].options.credentials, 'same-origin');
  env.button.textContent = ''; mounted.sync(); assert.equal(groups(env.button).length, 2);
  env.fail(); env.ticks[0].fn(); await flush();
  assert.equal(pop.el.querySelector('.up-sync').attributes['data-tone'], 'err');
  assert.ok(pop.el.textContent.includes('96%')); // retained last value
  pop.close();
});

test('footer button name follows the visible providers and rounded windows in every locale', async () => {
  const at = Date.UTC(2026, 10, 15, 12), resetsAt = at + 3600000;
  for (const file of fs.readdirSync(__dirname + '/../wsi18n/tables')) {
    const env = environment(at, file.replace('.json', ''));
    const t = (key, ...args) => env.window.wsT('js.usage.' + key, ...args);
    const check = details => assert.equal(env.button.getAttribute('aria-label'),
      details ? t('footer_summary', t('heading'), details) : t('heading'), file);
    const five = { kind: 'five_hour', percent: 19.6, asOf: at, resetsAt };
    const week = { kind: 'seven_day', percent: 53, asOf: at, resetsAt };
    const claude = { harness: 'claude', windows: [week, five] };
    env.set({ entries: [claude] });
    const mounted = env.window.WsUsage.mount(env.doc, env.top);
    await flush();
    check(`Claude ${t('fivehour')} 20%, ${t('weekly')} 53%`);

    // Refresh the same button with just its mini icon visible in the bottom bar.
    env.top.className = 'shell-bottom bu';
    const redraw = async entries => { env.set({ entries }); env.ticks[0].fn(); await flush(); };
    await redraw([
      { harness: 'codex', windows: [{ ...week, percent: 38 }, { ...five, disabled: true }] },
      { harness: 'openrouter', pending: true },
      { harness: 'agy', windows: [{ ...week, disabled: true }] },
      { harness: 'claude', windows: [{ ...five, percent: 0 }, { ...week, resetsAt: at }] }
    ]);
    assert.ok(env.button.querySelector('.usage-mini'));
    check(`Claude ${t('fivehour')} 0%; Codex / GPT ${t('weekly')} 38%`);

    env.now(at + 31 * 60000);
    mounted.sync();
    check(`Claude ${t('fivehour')} 0% ${t('stale')}; Codex / GPT ${t('weekly')} 38% ${t('stale')}`);
    await redraw([{ harness: 'claude', windows: [{ ...five, asOf: undefined }] }, { harness: 'codex' }]);
    check(`Claude ${t('fivehour')} ${t('unavailable')}; Codex / GPT ${t('unavailable')}`);
    await redraw([{ harness: 'claude', status: 'sign-in required' }]);
    check(`Claude ${t('signinrequired')}`);
    await redraw([]);
    check();
    assert.equal(env.button.textContent, t('heading'), file);
  }
});

test('footer button name and non-slot balance refresh when only creditsRestricted changes', async () => {
  const env = environment(undefined, 'ko');
  const t = (key, ...args) => env.window.wsT('js.usage.' + key, ...args);
  const werk = { harness: 'werk_openai', werk: { totalInputTokens: 1200, totalOutputTokens: 300, planPaused: true } };
  const payload = creditsRestricted => ({ entries: [werk, {
    harness: 'openrouter', openrouter: { balance: 5, usageDaily: 1.25, limitRemaining: 2, creditsRestricted }
  }] });
  const check = (number, description) => {
    assert.equal(groups(env.button)[1].querySelector('.usage-number').textContent, number);
    const details = `${t('werk_openai')} ${t('col_tokens')} 1.5k, ${t('plan_paused')}; ${t('openrouter')} ${description}`;
    assert.equal(env.button.getAttribute('aria-label'), t('footer_summary', t('heading'), details));
  };
  const balance = `${t('balance')} $5.00, ${t('spend_daily')} $1.25`;
  env.set(payload(false));
  env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  check('$5.00', balance);
  env.set(payload(true)); env.ticks[0].fn(); await flush();
  check('$2.00', `${t('key_limit')} $2.00`);
  env.set(payload(false)); env.ticks[0].fn(); await flush();
  check('$5.00', balance);
});

test('footer button name distinguishes OpenRouter sources and omits inactive slots', async () => {
  const env = environment(undefined, 'de');
  const t = (key, ...args) => env.window.wsT('js.usage.' + key, ...args);
  env.set({ entries: [], openRouterSlots: [
    { id: 'shared', shared: true, entry: { harness: 'openrouter', openrouter: { balance: 24 } } },
    { id: 'other', piSlots: ['home'], entry: { harness: 'openrouter', openrouter: { balance: 99 } } },
    { id: 'active', piSlots: ['work'], activePiSlot: 'work', entry: { harness: 'openrouter', status: 'key rejected' } }
  ] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  const details = `${t('openrouter')} · Werk ${t('balance')} $24.00; ${t('openrouter')} · ${t('openrouter_pi', 'work')} ${t('key_rejected')}`;
  assert.equal(env.button.getAttribute('aria-label'), t('footer_summary', t('heading'), details));
});

test('fractional percentages round like the server and pace, in footer and popover', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at), resetsAt = at + 3600000;
  const cases = [[59.6, '60'], [59.000000001, '59'], [28.999999999999996, '29'], [59.4, '59']];
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  const pop = mounted.makePopover(() => {}, () => {}); pop.open();
  for (const [percent, want] of cases) {
    env.set({ entries: [{ harness: 'codex', asOf: at, windows: [{ kind: 'seven_day', percent, resetsAt, asOf: at }] }] });
    env.ticks[0].fn(); await flush();
    assert.ok(env.button.querySelector('.usage-meter').title.includes('Weekly: ' + want + '%;'), String(percent));
    assert.ok(pop.el.textContent.includes(want + '%'), String(percent));
  }
  pop.close();
});

// Inline geometry of one meter part: [--x, --w, --xc, --wc] as written (absent vars stay undefined).
const geom = n => ['--x', '--w', '--xc', '--wc'].map(k => n.style[k]);
const kinds = n => n.children.map(c => (c.className || '').split(' ')[0]);

test('footer meters follow the DOM contract with dual-width integer geometry and pace tooltips', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at);
  const w = (kind, percent, elapsed) => ({ kind, percent, asOf: at, resetsAt: at + (1 - elapsed) * (kind === 'five_hour' ? 5 * 3600000 : 7 * 86400000) });
  const entries = [
    { harness: 'claude', windows: [w('seven_day', 53, 0.66), w('five_hour', 20, 1 / 3)] },
    { harness: 'codex', windows: [w('seven_day', 38, 0.45)] }
  ];
  env.set({ entries });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  const meters = groups(env.button).map(g => nodes(g, '.usage-meter'));
  assert.deepEqual(meters.map(m => m.length), [2, 1]);
  assert.deepEqual(groups(env.button).map(g => g.children[0].className), ['usage-mark', 'usage-mark']);
  const flat = meters.flat();
  assert.deepEqual(flat.map(m => m.attributes['data-kind']), ['five_hour', 'seven_day', 'seven_day']);
  assert.deepEqual(flat.map(m => m.querySelector('.usage-wtag').textContent), ['5h', 'wk', 'wk']);
  assert.deepEqual([env.window.wsT('js.usage.key5h'), env.window.wsT('js.usage.keyweekly')], ['5h', 'wk']);
  assert.deepEqual(flat.map(m => m.title.split('; ').slice(0, 2).join('; ')), ['Claude 5-hour: 20%; pace −13%', 'Claude Weekly: 53%; pace −13%', 'Codex / GPT Weekly: 38%; pace −7%']);
  for (const m of flat) assert.equal(m.attributes['aria-label'], m.title);
  // Claude 5h: 20% used at 1/3 elapsed, no burn reading: fill, ▼ and ▲ only.
  const five = flat[0], qm = five.querySelector('.qm');
  assert.deepEqual(kinds(five), ['usage-wtag', 'qm', 'usage-pct']);
  assert.deepEqual(kinds(qm), ['qm-track', 'qm-tri', 'qm-up']);
  assert.deepEqual(kinds(qm.querySelector('.qm-track')), ['qm-fill']);
  assert.deepEqual(geom(qm.querySelector('.qm-fill')), [undefined, '11px', undefined, '7px']);
  // ▼ tip on the elapsed column (19 of 56, 12 of 36); the 5x4 svg starts 2px left of it.
  assert.deepEqual(geom(qm.querySelector('.qm-tri')).slice(0, 3), ['17px', undefined, '10px']);
  // ▲ tip on 100 - safe rate (80% over 3.33h = 24%/h -> 76%: 43 of 56, 27 of 36).
  assert.deepEqual(geom(qm.querySelector('.qm-up')).slice(0, 3), ['41px', undefined, '25px']);
  assert.equal(qm.querySelector('.qm-tri').tagName, 'svg');
  assert.match(five.title, /; sustainable 24\.0%\/h until reset; resets in 3h 20m; value from 0 min ago$/);
  // Over pace: usage past the elapsed column is hatched between the two columns.
  entries[0].windows[1].percent = 64;
  env.ticks[0].fn(); await flush();
  const over = nodes(groups(env.button)[0], '.usage-meter')[0];
  assert.match(over.title, /^Claude 5-hour: 64%; pace \+31%; /);
  assert.deepEqual(geom(over.querySelector('.qm-hatch')), ['19px', '17px', '12px', '11px']);
  assert.deepEqual(geom(over.querySelector('.qm-fill')), [undefined, '36px', undefined, '23px']);
});

test('footer meter widths mirror the usage.css tokens and the compact stage only swaps them', async () => {
  const css = readAssetSource('wsdashboard', 'usage.css');
  const icons = fs.readFileSync(__dirname + '/assets/usage-icons.js', 'utf8');
  const token = name => Number(css.match(new RegExp(name + ': (\\d+)px;'))[1]);
  const js = name => Number(icons.match(new RegExp(name + ' = (\\d+)'))[1]);
  assert.deepEqual([js('QM_W'), js('QM_WC')], [token('--qm-w'), token('--qm-w-compact')]);
  assert.deepEqual([token('--qm-w'), token('--qm-w-compact')], [56, 36]);
  // A 50% window fills exactly half of either token width.
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at);
  env.set({ entries: [{ harness: 'claude', asOf: at, windows: [{ kind: 'seven_day', percent: 50, asOf: at, resetsAt: at + 3 * 86400000 }] }] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  assert.deepEqual(geom(env.button.querySelector('.qm-fill')), [undefined, token('--qm-w') / 2 + 'px', undefined, token('--qm-w-compact') / 2 + 'px']);
  // Compact selectors read the compact vars; the full rules read the full ones.
  assert.match(css, /\.qm \{[^}]*width: var\(--qm-w\);[^}]*height: 20px;/);
  assert.match(css, /\.shell-bottom\.bu-compact \.usage-toggle \.qm \{ width: var\(--qm-w-compact\); \}/);
  assert.match(css, /\.shell-bottom\.bu-compact \.usage-toggle \.qm-fill \{ width: var\(--wc\); \}/);
  assert.match(css, /\.shell-bottom\.bu-compact \.usage-toggle \.qm-hatch, \.shell-bottom\.bu-compact \.usage-toggle \.qm-burn \{ left: var\(--xc\); width: var\(--wc\); \}/);
  assert.match(css, /\.shell-bottom\.bu-compact \.usage-toggle \.qm > svg \{ left: var\(--xc\); \}/);
  // Colour tokens for both themes, washes only.
  for (const name of ['--q-track', '--q-fill', '--q-hatch', '--q-tri']) assert.match(css, new RegExp('\\.usage-toggle \\{[^}]*' + name + ': '), name);
  assert.match(css, /:root\[data-theme="light"\] \.usage-toggle \{[^}]*--q-fill: color-mix\(in srgb, var\(--wb-primary\) 58%, transparent\);[^}]*--q-tri: /);
  assert.match(css, /\.qm-burn\.over, \.qm-cap\.over \{ background: var\(--wb-fail\); \}/);
  assert.match(css, /\.qm-burn\.under, \.qm-cap\.under \{ background: var\(--wb-ok\); \}/);
  // Eight segments: one pseudo-element per track, ticks on the k*W/8 boundaries.
  const stops = rule => [...rule.matchAll(/var\(--(?:t|mid)\) ([\d.]+)px ([\d.]+)px/g)].map(m => [Number(m[1]), Number(m[2]) - Number(m[1])]);
  const [full, compact, retina] = [...css.matchAll(/\.qm-track::after \{[^}]*\}/g)].map(m => stops(m[0]));
  const columns = (w, at) => [1, 2, 3, 4, 5, 6, 7].map(k => [at(k * w / 8), 1]);
  assert.deepEqual(full, columns(token('--qm-w'), x => x));
  assert.deepEqual(compact, columns(token('--qm-w-compact'), Math.round));
  assert.deepEqual(retina, columns(token('--qm-w-compact'), x => x));
  // Retired text-column rules leave nothing behind.
  for (const gone of ['.usage-burn', '.usage-percent', '.usage-columns', '.tcen .usage-number', '.tcen .usage-pace', 'bu-base']) assert.ok(!css.includes(gone), gone);
});

test('the percentage stands in for the meter with its level, once in the accessible name', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0);
  // Half the week left: 40% used needs a burn above 17.1%/d to run out before the reset.
  const show = async (w, now = at) => {
    const env = environment(now);
    env.set({ entries: [{ harness: 'claude', windows: [{ kind: 'seven_day', percent: 40, asOf: at, resetsAt: at + 3.5 * 86400000, ...w }] }] });
    env.window.WsUsage.mount(env.doc, env.top); await flush();
    const meter = env.button.querySelector('.usage-meter'), pct = meter.querySelector('.usage-pct');
    assert.equal(pct.attributes['aria-hidden'], 'true');
    assert.equal(meter.attributes['aria-label'], meter.title);
    return { text: pct.textContent, cls: pct.className, title: meter.title, stale: meter.className.includes('usage-stale'),
      hatch: !!meter.querySelector('.qm-hatch'), strip: !!meter.querySelector('.qm-burn') };
  };
  const burn = dailyBurnPct => ({ dailyBurnPct, dailyBurnWindowMs: 6 * 3600000 });
  const calm = await show(burn(10)), hot = await show(burn(30)), plain = await show({}), ahead = await show({ percent: 64 }), spent = await show({ percent: 99.6 });
  assert.deepEqual([calm.text, calm.cls], ['40%', 'usage-pct under']);
  assert.deepEqual([hot.text, hot.cls], ['40%', 'usage-pct over']);
  assert.deepEqual([plain.text, plain.cls], ['40%', 'usage-pct']);
  assert.deepEqual([ahead.text, ahead.cls], ['64%', 'usage-pct over'], 'without a burn reading the pace decides');
  assert.deepEqual([spent.text, spent.cls], ['100%', 'usage-pct over']);
  // A zero burn draws no strip, so it gives the number no level: the hatch alone decides.
  const idleAhead = await show({ percent: 64, ...burn(0) }), idle = await show(burn(0));
  assert.deepEqual([idleAhead.text, idleAhead.cls, idleAhead.hatch, idleAhead.strip], ['64%', 'usage-pct over', true, false], 'zero burn, hatched bar');
  assert.deepEqual([idle.text, idle.cls, idle.hatch, idle.strip], ['40%', 'usage-pct', false, false], 'zero burn, plain bar');
  // A drawn strip outranks the hatch: this pace is ahead, but the burn lasts until the reset.
  const easing = await show({ percent: 64, ...burn(5) });
  assert.deepEqual([easing.cls, easing.hatch, easing.strip], ['usage-pct under', true, true], 'slow burn, hatched bar');
  // 51% used at 50% elapsed is hatched at 56px but not at 36px, the bar the number replaces.
  assert.equal((await show({ percent: 51 })).cls, 'usage-pct', 'the compact bar decides');
  // The level is in words too: the value, the burn against the sustainable rate, and the pace.
  assert.match(hot.title, /: 40%; pace −10%; burn 30\.0%\/d over last 6h; sustainable 17\.1%\/d until reset; /);
  assert.match(ahead.title, /: 64%; pace \+14%; /);
  // A stale reading keeps its number without a level; no reading shows a dash.
  const old = await show(burn(30), at + 31 * 60000), none = await show({ asOf: undefined });
  assert.deepEqual([old.text, old.cls, old.stale], ['40%', 'usage-pct', true]);
  assert.match(old.title, /40%/);
  assert.deepEqual([none.text, none.cls, none.stale], ['\u2013', 'usage-pct none', true]);
  // Hidden until its stage, and measurable while it or the meter is hidden.
  const css = readAssetSource('wsdashboard', 'usage.css');
  assert.match(css, /\n\.usage-pct \{ display: none; \}/);
  assert.match(css, /\.shell-bottom \.usage-pct \{ display: block;[^}]*position: absolute;[^}]*visibility: hidden;/);
  assert.match(css, /\.shell-bottom\.bu-percent \.usage-toggle \.qm \{ position: absolute; right: 0; visibility: hidden; \}/);
});

test('non-quota text rides on the provider mark, so the compact bar can hide it', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at);
  env.set({ entries: [
    { harness: 'claude', asOf: at, windows: [{ kind: 'seven_day', percent: 50, asOf: at, resetsAt: at + 3 * 86400000 }] },
    { harness: 'openrouter', openrouter: { balance: 5, usageDaily: 1.25 } },
    { harness: 'werk_openai', werk: { totalInputTokens: 1200, totalOutputTokens: 300, planPaused: true } }
  ] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  const columns = nodes(env.button, '.usage-column');
  assert.equal(columns.length, 2);
  for (const col of columns) {
    const mark = col.parentNode.querySelector('.usage-mark');
    assert.equal(mark.title, col.title);
    assert.equal(mark.attributes['aria-label'], col.title);
    assert.equal(col.attributes['aria-label'], col.title);
    assert.equal(mark.attributes.role, 'img');
    // Everything the hidden column prints is in the title.
    for (const part of nodes(col, '.usage-number').concat(nodes(col, '.usage-pace')))
      assert.ok(col.title.includes(part.textContent), `${col.title} carries ${part.textContent}`);
  }
  const titles = columns.map(col => col.title).sort();
  assert.match(titles[0], /^OpenRouter .*: \$5\.00; .*: \$1\.25$/);
  assert.match(titles[1], /: 1\.5k \(.+\)$/i);
  // A quota provider's meters carry their own names; its mark stays bare.
  const quota = env.button.querySelector('.usage-meter').parentNode.querySelector('.usage-mark');
  assert.ok(!quota.title && !quota.attributes['aria-label']);
  // Hidden text stays measurable: out of the flow, never display: none.
  const css = readAssetSource('wsdashboard', 'dashboard-ide-shell.css');
  assert.match(css, /\.shell-bottom\.bu-compact \.usage-toggle \.usage-column,\s*\.shell-bottom\.bu-compact \.usage-toggle \.usage-harness\[data-or-key\] > \.usage-group-label \{\s*position: absolute;\s*right: 0;\s*visibility: hidden;\s*\}/);
});

test('an OpenRouter key slot names its source on the provider mark, with a value or a status', async () => {
  const env = environment();
  env.set({ entries: [], openRouterSlots: [
    { id: 'shared', shared: true, piSlots: ['default'], entry: { harness: 'openrouter', openrouter: { balance: 24 } } },
    { id: 'other', piSlots: ['work'], activePiSlot: 'work', entry: { harness: 'openrouter', status: 'key rejected' } }
  ] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  const [shared, rejected] = groups(env.button);
  for (const [group, source] of [[shared, 'Werk'], [rejected, 'Pi · work']]) {
    assert.equal(group.querySelector('.usage-group-label').textContent, source);
    const mark = group.querySelector('.usage-mark');
    assert.equal(mark.attributes.role, 'img');
    assert.equal(mark.attributes['aria-label'], mark.title);
    assert.ok(mark.title.includes(' · ' + source), mark.title);
  }
  assert.match(shared.querySelector('.usage-mark').title, /: \$24\.00$/);
  assert.equal(rejected.querySelector('.usage-empty').textContent, env.window.wsT('js.usage.key_rejected'));
});

test('unchanged footer data keeps the same meter nodes; any pixel or tooltip input rebuilds', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at);
  const w = { kind: 'seven_day', percent: 40, asOf: at, resetsAt: at + 2 * 86400000, dailyBurnPct: 10, dailyBurnWindowMs: 3600000 };
  env.set({ entries: [{ harness: 'claude', asOf: at, windows: [w] }] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  const first = env.button.querySelector('.usage-meter');
  env.ticks[0].fn(); await flush();
  assert.equal(env.button.querySelector('.usage-meter'), first, 'same data keeps the DOM');
  const step = async (patch) => { Object.assign(w, patch); env.ticks[0].fn(); await flush(); return env.button.querySelector('.usage-meter'); };
  // A rate change below the displayed precision moves no pixel and no tooltip text.
  assert.equal(await step({ dailyBurnPct: 10.04 }), first, 'sub-precision change keeps the DOM');
  const seen = new Set([first]);
  for (const patch of [{ dailyBurnPct: 10.4 }, { dailyBurnPct: 50 }, { dailyBurnWindowMs: 6 * 3600000 }]) {
    const m = await step(patch);
    assert.ok(!seen.has(m), JSON.stringify(patch));
    seen.add(m);
  }
  assert.match(env.button.querySelector('.usage-meter').title, /burn 50\.0%\/d over last 6h/);
});

test('stale boundary is strictly after 30 minutes, per window', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at + 30 * 60000);
  const entry = { harness: 'claude', asOf: at + 30 * 60000, windows: [
    { kind: 'five_hour', percent: 20, asOf: at, resetsAt: at + 5 * 3600000 * 2 / 3 },
    { kind: 'seven_day', percent: 53, resetsAt: at + 7 * 86400000 * 0.34 }
  ] };
  env.set({ entries: [entry] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  assert.equal(env.button.querySelector('.usage-stale'), null);
  env.now(at + 30 * 60000 + 1); mounted.sync();
  const staleCol = env.button.querySelector('.usage-stale');
  assert.equal(staleCol.className, 'usage-meter usage-stale');
  assert.equal(staleCol.attributes['data-kind'], 'five_hour');
  // The last usage stays drawn (muted via the stale tokens); burn is as old as the reading, so it goes.
  assert.deepEqual(geom(staleCol.querySelector('.qm-fill')), [undefined, '11px', undefined, '7px']);
  assert.equal(staleCol.querySelector('.qm-burn'), null);
  assert.ok(env.button.querySelector('.usage-clock'));
  assert.match(staleCol.attributes['aria-label'], /No recent 5-hour report/);
  assert.match(readAssetSource('wsdashboard', 'usage.css'), /\.usage-meter\.usage-stale \{[^}]*--q-fill: [^}]*--wb-muted-fg/);
});

test('history composes into the single coalesced viewer request and schedules follow-ups on open', async () => {
  const env = environment();
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open(); env.ticks[0].fn(); env.doc.events.visibilitychange();
  assert.equal(env.calls.length, 1);
  assert.equal(env.calls[0].url, '/rail/usage?history=1');
  await flush();
  assert.equal(env.calls.length, 2);
  assert.equal(env.calls[1].url, '/rail/usage?history=1&refresh=1');
  assert.equal(env.calls[1].options.cache, 'no-store');
  assert.deepEqual(env.timers.filter(t => t.live && [2000, 11000, 32000].includes(t.ms)).map(t => t.ms), [2000, 11000, 32000]);
  const before = env.calls.length;
  pop.close(); env.timers.at(-1).fn(); await flush();
  assert.equal(env.calls.length, before);
});

test('nearest reset timer redraws expired windows and refreshes usage', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), reset = at + 1000, env = environment(at);
  env.set({ entries: [{ harness: 'claude', asOf: at, windows: [{ kind: 'five_hour', percent: 42, asOf: at, resetsAt: reset }] }] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  assert.match(env.button.querySelector('.usage-meter').title, /: 42%; /);
  const timer = env.timers.find(t => t.live && t.ms === 1100);
  assert.ok(timer);
  env.now(reset + 100); timer.fn();
  assert.equal(env.button.querySelector('.usage-meter'), null);
  assert.ok(env.button.textContent.includes('usage unavailable'));
  await flush();
  assert.equal(env.calls.length, 2);
});

test('handle redraw and sync preserve the sibling alert slot and Track 1 CSS rules stay intact', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at);
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  assert.deepEqual(env.center.children, [env.button, env.alert]);
  env.set({ entries: [{ harness: 'codex', asOf: at, windows: [{ kind: 'seven_day', percent: 38, asOf: at, resetsAt: at + 86400000 }] }] });
  env.ticks[0].fn(); await flush();
  assert.equal(env.button.children[0].className, 'usage-mini');
  assert.deepEqual(env.center.children, [env.button, env.alert]);

  const css = readAssetSource('wsdashboard', 'usage.css');
  assert.match(css, /\.usage-mini \{ display: none;/);
  assert.match(css, /\.dwrap > \.top\.tu \.tcen > \.usage-toggle \{ width: var\(--toph, 36px\)/);
  assert.match(css, /\.shell-bottom\.bu \.usage-toggle \{ width: 24px;/);
  assert.match(css, /\.shell-bottom\.bu \.usage-toggle > :not\(\.usage-mini\) \{ display: none;/);
  assert.match(css, /\.shell-bottom\.bu \.usage-toggle > \.usage-mini \{ display: inline-flex;/);
  assert.match(css, /width: min\(1000px, calc\(100vw - 16px\)\)/);
  assert.match(css, /height: min\(620px, calc\(100dvh - 84px\)\)/);
  assert.match(css, /@container usage-pop \(max-width: 559px\)/);
  assert.match(css, /@container usage-pop \(max-width: 420px\)/);
  assert.match(css, /:root\[data-theme="light"\] \.rpop\.usage-pop[\s\S]*--k-codex-bg:\s*#3b4049/);
});

test('empty login state and hidden-page cadence', async () => {
  const env = environment();
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  assert.ok(pop.el.textContent.includes('not logged in'));
  assert.equal(env.button.textContent, 'Plan usage');
  assert.equal(env.ticks[0].ms, 300000);
  const before = env.calls.length;
  env.doc.hidden = true; env.ticks[0].fn(); await flush(); assert.equal(env.calls.length, before);
  env.doc.hidden = false; env.doc.events.visibilitychange(); await flush(); assert.equal(env.calls.length, before + 1);
});

test('agy renders compact footer groups and nested Group 1 rows with disabled dimming', async () => {
  const at = Date.UTC(2026, 10, 19, 12, 0), observed = at - 12 * 60000, env = environment(at);
  const reset5h = observed + 3 * 3600000, resetWk = observed + 4 * 86400000;
  env.set({
    entries: [
      { harness: 'claude', asOf: at, windows: [{ kind: 'five_hour', percent: 25, asOf: at, resetsAt: reset5h }] },
      { harness: 'agy', group: 'gemini', label: 'Gemini Models', source: 'via agy CLI', asOf: observed, windows: [
        { kind: 'five_hour', percent: 40, asOf: observed, resetsAt: reset5h },
        { kind: 'seven_day', percent: 55, asOf: observed, resetsAt: resetWk }
      ] },
      { harness: 'agy', group: 'claude_gpt', label: 'Claude and GPT models', source: 'via agy CLI', asOf: observed, windows: [
        { kind: 'five_hour', percent: 80, asOf: observed, resetsAt: reset5h, disabled: true },
        { kind: 'seven_day', percent: 30, asOf: observed, resetsAt: resetWk }
      ] }
    ]
  });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  assert.equal(groups(env.button).length, 3);
  assert.deepEqual(nodes(env.button, '.usage-group-label').map(n => n.textContent), ['Gemini', 'Claude/GPT']);
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  const agyGroup = pop.el.querySelector('.up-hg');
  assert.ok(agyGroup);
  assert.equal(agyGroup.attributes['data-readonly-slot'], '1');
  const agyRows = nodes(agyGroup, '.up-hr');
  assert.equal(agyRows.length, 2);
  assert.equal(nodes(agyGroup, '.usage-disabled').length, 1);
  pop.close();
});

test('usage styles avoid high-cost :has() selectors', () => {
  for (const name of ['usage.css', 'usage-werk.css', 'usage-token-views.css'])
    assert.deepEqual(findForbiddenHas(readAssetSource('wsdashboard', name), name), []);
});

test('Pi OpenRouter footer distinguishes the singleton, unified, equal-balance distinct and Pi-only keys', async () => {
  const env = environment();
  const entry = balance => ({ harness: 'openrouter', openrouter: { balance } });
  const entries = [entry(80)];
  const shared = { id: 'shared', shared: true, piSlots: ['default'], entry: entry(24) };
  const work = { id: 'other', piSlots: ['work'], entry: entry(24) };
  const footer = () => groups(env.button).map(group => [
    group.getAttribute('data-or-key'), group.querySelector('.usage-group-label')?.textContent,
    group.querySelector('.usage-number').textContent
  ]);
  async function refresh(payload) {
    env.set(payload);
    env.doc.events['ws-account-changed']();
    await flush();
  }

  env.set({ entries });
  env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  assert.deepEqual(footer(), [[null, undefined, '$80.00']]);
  await refresh({ entries, openRouterSlots: [{ ...shared, activePiSlot: 'default' }, work] });
  assert.deepEqual(footer(), [['shared', 'Werk + Pi · Default', '$24.00']]);
  const active = { ...work, activePiSlot: 'work' };
  await refresh({ entries, openRouterSlots: [shared, active] });
  assert.deepEqual(footer(), [['shared', 'Werk', '$24.00'], ['other', 'Pi · work', '$24.00']]);
  await refresh({ entries: [], openRouterSlots: [active] });
  assert.deepEqual(footer(), [['other', 'Pi · work', '$24.00']]);
  await refresh({ entries, openRouterSlots: [] });
  assert.deepEqual(footer(), []);
  await refresh({ entries });
  assert.deepEqual(footer(), [[null, undefined, '$80.00']]);
});

test('Pi OpenRouter footer discards a poll begun before an active slot change and requests fresh usage', async () => {
  const env = environment();
  const payload = id => ({ entries: [], openRouterSlots: [{
    id, piSlots: [id], activePiSlot: id, entry: { harness: 'openrouter', openrouter: { balance: 12 } }
  }] });
  const replies = [];
  env.window.fetch = () => new Promise(resolve => replies.push(data => resolve({ ok: true, json: async () => data })));
  env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  env.doc.events['ws-account-changed']();
  replies[0]({ ...payload('previous'), openRouterPending: true });
  await flush();
  assert.deepEqual(groups(env.button), []);
  assert.equal(liveTimers(env).length, 0);
  assert.equal(replies.length, 2);
  replies[1](payload('current'));
  await flush();
  assert.deepEqual(groups(env.button).map(group => group.getAttribute('data-or-key')), ['current']);
});

function liveTimers(env) {
  return env.timers.filter(timer => timer.live);
}
function fireRetry(env) {
  const timer = liveTimers(env)[0];
  assert.ok(timer && timer.ms > 0 && timer.ms < env.ticks[0].ms / 4);
  timer.live = false;
  timer.fn();
}
function assertUsageReads(env, count) {
  assert.equal(env.calls.length, count);
  for (const { url, options } of env.calls) {
    assert.equal(url, '/rail/usage?history=1');
    assert.equal(options.method ?? 'GET', 'GET');
    assert.equal(options.headers['X-WS-Usage-Refresh'], undefined);
    assert.equal(options.cache, 'no-store');
  }
}

test('Pi OpenRouter footer follows delayed discovery and probing on cold mount and login with the popover closed', async () => {
  const env = environment();
  for (const id of ['cold', 'login']) {
    const slot = { id, piSlots: [id], activePiSlot: id };
    env.set({ entries: [], openRouterSlots: [], openRouterPending: true });
    if (id === 'cold') env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
    else env.doc.events['ws-account-changed']();
    await flush();
    assert.deepEqual(groups(env.button), []);

    env.set({ entries: [], openRouterPending: true, openRouterSlots: [
      { ...slot, entry: { harness: 'openrouter', pending: true, openrouter: {} } }
    ] });
    fireRetry(env);
    await flush();
    assert.equal(groups(env.button)[0].getAttribute('data-or-key'), id);
    assert.ok(env.button.querySelector('.usage-empty'));

    env.set({ entries: [], openRouterSlots: [
      { ...slot, entry: { harness: 'openrouter', openrouter: { balance: 18 } } }
    ] });
    fireRetry(env);
    await flush();
    assert.equal(groups(env.button)[0].getAttribute('data-or-key'), id);
    assert.equal(env.button.querySelector('.usage-number').textContent, '$18.00');
    assert.equal(liveTimers(env).length, 0);
  }
  assertUsageReads(env, 6);
});

test('Pi OpenRouter retries coalesce and exhaust one batch until account invalidation or settlement', async () => {
  const env = environment();
  env.set({ entries: [], openRouterPending: true });
  env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  assert.equal(liveTimers(env).length, 3);
  for (let i = 0; i < 3; i++) {
    fireRetry(env);
    env.doc.events.visibilitychange();
    await flush();
  }
  assertUsageReads(env, 4);
  assert.equal(liveTimers(env).length, 0);
  env.ticks[0].fn();
  await flush();
  assert.equal(liveTimers(env).length, 0);

  env.doc.events['ws-account-changed']();
  await flush();
  const stale = liveTimers(env);
  assert.equal(stale.length, 3);
  env.set({ entries: [{ harness: 'openrouter', openrouter: { balance: 9 } }] });
  env.doc.events['ws-account-changed']();
  await flush();
  assert.equal(liveTimers(env).length, 0);
  stale.forEach(timer => timer.fn());
  await flush();
  assertUsageReads(env, 7);
  assert.equal(env.button.querySelector('.usage-number').textContent, '$9.00');
});

test('Pi OpenRouter footer suspends pending reads while hidden and resumes after account changes', async () => {
  const env = environment();
  env.doc.hidden = true;
  env.set({ entries: [], openRouterSlots: [], openRouterPending: true });
  env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  assertUsageReads(env, 0);
  env.doc.hidden = false;
  env.doc.events.visibilitychange();
  await flush();
  const stale = liveTimers(env);
  assert.equal(stale.length, 3);
  fireRetry(env);
  env.doc.hidden = true;
  env.doc.events.visibilitychange();
  assert.equal(liveTimers(env).length, 0);
  env.ticks[0].fn();
  env.doc.events['ws-account-changed']();
  await flush();
  assertUsageReads(env, 2);
  assert.equal(liveTimers(env).length, 0);
  env.doc.hidden = false;
  env.doc.events.visibilitychange();
  await flush();
  stale.forEach(timer => timer.fn());
  await flush();
  assertUsageReads(env, 3);
  assert.equal(liveTimers(env).length, 3);
  env.set({ entries: [], openRouterSlots: [] });
  fireRetry(env);
  await flush();
  assertUsageReads(env, 4);
  assert.equal(liveTimers(env).length, 0);
});

test('Pi OpenRouter pending footer shares forced follow-ups and keeps them after popover close', async () => {
  const env = environment();
  env.set({ entries: [], openRouterPending: true });
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open();
  await flush();
  assert.equal(env.calls[1].url, '/rail/usage?history=1&refresh=1');
  assert.equal(liveTimers(env).length, 3);
  pop.close();
  env.set({ entries: [] });
  fireRetry(env);
  await flush();
  assert.equal(env.calls[2].url, '/rail/usage?history=1');
  assert.equal(liveTimers(env).length, 0);
});

async function burnFooter(windows, { harness = 'claude', noRecent = false, locale = 'en' } = {}) {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at + (noRecent ? 31 * 60000 : 0), locale);
  env.set({ entries: [{ harness, asOf: at, windows: windows(at).map(w => ({ asOf: at, ...w })) }] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  return { env, mounted, at, burn: () => nodes(env.button, '.qm-burn'), meters: () => nodes(env.button, '.usage-meter') };
}
const weekly = (extra, over = {}) => at => [{ kind: 'seven_day', percent: 40, resetsAt: at + 2 * 86400000, ...extra, ...over }];

test('burn strip spans from the right edge by the rate, under the bar, after the ▼', async () => {
  const { burn, meters } = await burnFooter(weekly({ dailyBurnPct: 12.34, dailyBurnWindowMs: 6 * 3600000 }));
  assert.equal(burn().length, 1);
  // 12.34%/d of the width from the right edge: [49, 56] and [32, 36].
  assert.deepEqual(geom(burn()[0]), ['49px', '7px', '32px', '4px']);
  assert.deepEqual(kinds(meters()[0].querySelector('.qm')), ['qm-track', 'qm-tri', 'qm-burn', 'qm-up']);
  // A zero rate draws no strip; the tooltip still reports it.
  const zero = await burnFooter(weekly({ dailyBurnPct: 0, dailyBurnWindowMs: 3600000 }));
  assert.equal(zero.burn().length, 0);
  assert.match(zero.meters()[0].title, /; burn 0\.0%\/d over last 1h; /);
  // Above 100%/unit the strip is clamped at the left wall with a 1x4 cap drawn before it.
  const capped = await burnFooter(weekly({ dailyBurnPct: 120, dailyBurnWindowMs: 3600000 }));
  assert.deepEqual(kinds(capped.meters()[0].querySelector('.qm')), ['qm-track', 'qm-tri', 'qm-cap', 'qm-burn', 'qm-up']);
  assert.equal(capped.env.button.querySelector('.qm-cap').className, 'qm-cap over');
  assert.deepEqual(geom(capped.burn()[0]), ['0px', '56px', '0px', '36px']);
});

test('burn strip colours compare rate times rest units against remaining quota', async () => {
  const cls = async (extra, over) => (await burnFooter(weekly({ dailyBurnWindowMs: 3600000, ...extra }, over))).burn()[0].className;
  assert.equal(await cls({ dailyBurnPct: 40 }), 'qm-burn over'); // 40*2 > 60
  assert.equal(await cls({ dailyBurnPct: 30 }), 'qm-burn under'); // 30*2 == 60 is not over
  assert.equal(await cls({ dailyBurnPct: 10 }), 'qm-burn under');
  assert.equal(await cls({ dailyBurnPct: 99 }, { resetsAt: 0 }), 'qm-burn neutral');
  assert.equal(await cls({ dailyBurnPct: 99 }, { resetsAt: Date.UTC(2026, 10, 15, 12, 0) + 1 }), 'qm-burn under'); // near-zero restDays
});

test('burn strip is omitted for stale, exhausted, openrouter and missing fields', async () => {
  const stale = await burnFooter(weekly({ dailyBurnPct: 5, dailyBurnWindowMs: 3600000 }), { noRecent: true });
  assert.equal(stale.burn().length, 0);
  // A five_hour window reads its hourly field, never the daily one.
  const five = await burnFooter(at => [{ kind: 'five_hour', percent: 20, resetsAt: at + 3600000, dailyBurnPct: 5 }]);
  assert.equal(five.burn().length, 0);
  assert.equal((await burnFooter(weekly({ dailyBurnPct: 0.1 }, { percent: 100 }))).burn().length, 0);
  assert.equal((await burnFooter(weekly({}))).burn().length, 0);
  assert.equal((await burnFooter(weekly({ dailyBurnPct: null }))).burn().length, 0);
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at);
  env.set({ entries: [{ harness: 'openrouter', openrouter: { balance: 5, usageDaily: 1 }, windows: [{ kind: 'seven_day', percent: 40, asOf: at, resetsAt: at + 86400000, dailyBurnPct: 9 }] }] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  assert.equal(nodes(env.button, '.usage-meter').length, 0);
  // Non-quota entries keep compact key + value text.
  assert.deepEqual(kinds(env.button.querySelector('.usage-column')), ['usage-current', 'usage-pace']);
  assert.equal(env.button.querySelector('.usage-number').textContent, '$5.00');
});

test('meter tooltip carries used, pace, localized burn with its window, safe rate and reset', async () => {
  const { meters } = await burnFooter(weekly({ dailyBurnPct: 12.34, dailyBurnWindowMs: 8280000 }));
  const title = meters()[0].title;
  assert.match(title, /^Claude Weekly: 40%; pace .*; burn 12\.3%\/d over last 2\.3h; sustainable 30\.0%\/d until reset; resets in 2d 0h; value from 0 min ago$/);
  assert.equal(meters()[0].attributes['aria-label'], title);
  // Unknown reset: no cursors and no safe rate.
  const six = await burnFooter(weekly({ dailyBurnPct: 1, dailyBurnWindowMs: 6 * 3600000 }, { resetsAt: 0 }));
  assert.match(six.meters()[0].title, /; burn 1\.0%\/d over last 6h; Resets unknown; value from 0 min ago$/);
  assert.deepEqual(kinds(six.meters()[0].querySelector('.qm')), ['qm-track', 'qm-burn']);
  // five_hour: %/h over the hourly window, safe rate per hour.
  const five = await burnFooter(at => [{ kind: 'five_hour', percent: 20, resetsAt: at + 2 * 3600000, hourlyBurnPct: 12.5, hourlyBurnWindowMs: 3600000 }]);
  assert.match(five.meters()[0].title, /^Claude 5-hour: 20%; pace .*; burn 12\.5%\/h over last 1h; sustainable 40\.0%\/h until reset; resets in 2h 0m; /);
  assert.equal(five.burn()[0].className, 'qm-burn under');
  // Localized: the new tooltip keys resolve in another locale.
  const ko = await burnFooter(weekly({ dailyBurnPct: 12.34, dailyBurnWindowMs: 8280000 }), { locale: 'ko' });
  assert.ok(ko.meters()[0].title.includes(ko.env.window.wsT('js.usage.resets_in', '2d 0h')));
});

test('no reading renders an empty track only', async () => {
  const at = Date.UTC(2026, 10, 15, 12, 0), env = environment(at + 31 * 60000);
  // Neither the entry nor the window carries an observation time.
  env.set({ entries: [{ harness: 'claude', windows: [{ kind: 'seven_day', percent: 40, resetsAt: at + 86400000 }] }] });
  env.window.WsUsage.mount(env.doc, env.top); await flush();
  const meter = env.button.querySelector('.usage-meter');
  assert.equal(meter.className, 'usage-meter usage-stale');
  assert.deepEqual(kinds(meter.querySelector('.qm')), ['qm-track']);
  assert.equal(meter.querySelector('.qm-track').children.length, 0);
  assert.equal(meter.title, 'Claude Weekly: ' + env.window.wsT('js.usage.norecentweekly') + '; ' + env.window.wsT('js.usage.unavailable'));
});

// Popover number cells keep the burn rate out of the row text; footer and popover tooltips share burnTitle().
const BURN_AT = Date.UTC(2026, 11, 20, 9, 0);
const burnWeekly = (extra = {}) => ({ kind: 'seven_day', percent: 40, asOf: BURN_AT, resetsAt: BURN_AT + 3 * 86400000, dailyBurnPct: 4.2, dailyBurnWindowMs: 86400000, ...extra });
const burnFiveHour = (extra = {}) => ({ kind: 'five_hour', percent: 40, asOf: BURN_AT, resetsAt: BURN_AT + 2 * 3600000, ...extra });
async function burnPopover(windows, now = BURN_AT) {
  const env = environment(now, 'en');
  env.set({ entries: [{ harness: 'claude', source: '<safe-source>', asOf: BURN_AT, windows }] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  return { env, pop };
}
const sevenCell = (root, cls = 'up-nc') => nodes(root, '.' + cls).find(c => c.attributes['data-kind'] === 'seven_day');
const numTop = cell => cell.querySelector('.up-nc-t');
function assertNoInlineBurn(root) {
  assert.equal(nodes(root, '.up-nc-b').length, 0);
  nodes(root, '.up-nc').forEach(cell => assert.doesNotMatch(cell.textContent, /%\/[hd]/));
}
function assertNoBurnTitle(root) {
  nodes(root, '.up-nc').forEach(cell => assert.ok(!cell.title && !numTop(cell).title, 'no burn tooltip without burn data'));
}

test('popover 7D cell shows no inline burn rate and carries the footer tooltip text on hover', async () => {
  const { env, pop } = await burnPopover([burnFiveHour(), burnWeekly()]);
  const top = numTop(sevenCell(pop.el));
  assertNoInlineBurn(pop.el);
  assert.equal(top.querySelector('.up-nc-n').textContent, '40%');
  assert.match(top.querySelector('.up-nc-p').textContent, /^[+\-\u2212]?\d+%$/);
  assert.match(top.querySelector('.up-nc-r').textContent, /^\u21bb /);
  assert.ok(top.querySelector('.up-nc-r').title, 'reset time keeps its own tooltip');
  assert.notEqual(top.querySelector('.up-nc-r').title, top.title);
  // 4.2%/d over 3 rest days is 12.6 < 60 remaining percentage points, so under; budget is 60 / 3 = 20.0%/d.
  const title = env.window.wsT('js.usage.burn_rate', '4.2%/d', '24h') + '; ' + env.window.wsT('js.usage.burn_budget', '20.0%/d');
  assert.equal(top.title, title);
  const meter = nodes(env.button, '.usage-meter').find(m => m.attributes['data-kind'] === 'seven_day');
  assert.ok(meter.title.includes('; ' + title + '; '), 'footer meter carries the same burn rate and budget');
});

test('popover 7D cell keeps over-pace burn and budget in its tooltip only', async () => {
  const { env, pop } = await burnPopover([burnFiveHour(), burnWeekly({ percent: 90, dailyBurnPct: 9.5 })]);
  const top = numTop(sevenCell(pop.el));
  assertNoInlineBurn(pop.el);
  assert.equal(top.querySelector('.up-nc-n').textContent, '90%');
  // 9.5%/d over 3 rest days is 28.5 > 10 remaining points, so over; budget is 10 / 3 = 3.3%/d.
  assert.equal(top.title, env.window.wsT('js.usage.burn_rate', '9.5%/d', '24h') + '; ' + env.window.wsT('js.usage.burn_budget', '3.3%/d'));
});

test('popover 5H cell keeps the hourly burn rate and safe rate in its tooltip only', async () => {
  const { env, pop } = await burnPopover([burnFiveHour({ hourlyBurnPct: 12, hourlyBurnWindowMs: 3600000 }), burnWeekly()]);
  const cell = nodes(pop.el, '.up-nc').find(c => c.attributes['data-kind'] === 'five_hour');
  const top = numTop(cell);
  assertNoInlineBurn(pop.el);
  assert.equal(top.querySelector('.up-nc-n').textContent, '40%');
  // 12%/h over 2 rest hours is 24 < 60 remaining points, so under; budget is 60 / 2 = 30.0%/h.
  assert.equal(top.title, env.window.wsT('js.usage.burn_rate', '12.0%/h', '1h') + '; ' + env.window.wsT('js.usage.burn_budget', '30.0%/h'));
});

test('popover burn tooltip judges an older reading at the popover clock, like the footer', async () => {
  // Half used, 22%/h, read 30 minutes ago, 2h to go: 44 < 50 remaining points now, but 55 at the reading.
  const w = burnFiveHour({ percent: 50, hourlyBurnPct: 22, hourlyBurnWindowMs: 3600000, resetsAt: BURN_AT + 2.5 * 3600000 });
  const { env, pop } = await burnPopover([w], BURN_AT + 30 * 60000);
  const top = numTop(nodes(pop.el, '.up-nc').find(c => c.attributes['data-kind'] === 'five_hour'));
  assertNoInlineBurn(pop.el);
  const title = env.window.wsT('js.usage.burn_rate', '22.0%/h', '1h') + '; ' + env.window.wsT('js.usage.burn_budget', '25.0%/h');
  assert.equal(top.title, title);
  const meter = env.button.querySelector('.usage-meter');
  assert.ok(meter.querySelector('.qm-burn').className.includes('under'));
  assert.ok(meter.title.includes('; ' + title + '; '), meter.title);
});

test('popover burn tooltip is absent for five_hour, missing-field and stale weekly windows', async () => {
  // five_hour carries no burn even when the field is present.
  const five = await burnPopover([burnFiveHour({ dailyBurnPct: 4.2, dailyBurnWindowMs: 86400000 }), burnWeekly({ dailyBurnPct: undefined })]);
  assertNoInlineBurn(five.pop.el);
  assertNoBurnTitle(five.pop.el);
  // Missing dailyBurnPct on the weekly window.
  const missing = await burnPopover([burnFiveHour(), { kind: 'seven_day', percent: 40, asOf: BURN_AT, resetsAt: BURN_AT + 3 * 86400000 }]);
  assert.ok(sevenCell(missing.pop.el), 'weekly cell still renders');
  assertNoInlineBurn(missing.pop.el);
  assertNoBurnTitle(missing.pop.el);
  // Stale: the window was observed 42 minutes before the popover clock, so noRecent suppresses burn.
  const stale = await burnPopover([burnFiveHour(), burnWeekly()], BURN_AT + 42 * 60000);
  assert.ok(sevenCell(stale.pop.el), 'stale weekly cell still renders');
  assertNoInlineBurn(stale.pop.el);
  assertNoBurnTitle(stale.pop.el);
});

test('popover burn tooltip is absent for cached preview cells of inactive accounts', async () => {
  const env = environment(BURN_AT, 'en');
  const status = { loopback_peer: true, harness_auth: [], conversations: [], slots: { claude: [
    { id: 'default', harness: 'claude', label: 'default', active: true, implicit: true },
    { id: 'team', harness: 'claude', label: 'Team', active: false }
  ] } };
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => url === '/api/account/status'
    ? Promise.resolve({ ok: true, json: () => Promise.resolve(status) })
    : baseFetch(url, options);
  env.set({
    entries: [{ harness: 'claude', source: '<safe-source>', asOf: BURN_AT, windows: [burnFiveHour(), burnWeekly()] }],
    slotPreviews: { claude: { team: { asOf: BURN_AT - 600000, windows: [burnWeekly({ asOf: BURN_AT - 600000 })], samples: [] } } }
  });
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true }); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  const cached = sevenCell(pop.el, 'up-nc-cached');
  assert.ok(cached, 'inactive account shows a cached 7D cell');
  assertNoInlineBurn(pop.el);
  assert.ok(!numTop(cached).title, 'cached cell carries no burn tooltip');
  assert.ok(numTop(sevenCell(pop.el, 'up-nc-live')).title, 'the live cell keeps its burn tooltip');
});

// ---- meter derivation helpers (pure; no DOM) ----
const METER_AT = Date.UTC(2026, 10, 15, 12, 0);
const METER_DUR = { five_hour: 5 * 3600000, seven_day: 7 * 86400000 };
function meterApi() {
  const api = environment(METER_AT, 'en').window.WsUsage;
  // The asset runs in a separate realm; normalise arrays/objects so deepEqual compares structure.
  return { ...api, BURN_UNIT_MS: JSON.parse(JSON.stringify(api.BURN_UNIT_MS)), meterModel: (...a) => JSON.parse(JSON.stringify(api.meterModel(...a))) };
}
// Build a window from mockup-style elapsed% (`pace`); pace null => unknown reset.
function meterWin(kind, percent, pace, burn, extra = {}) {
  const w = { kind, percent, resetsAt: pace === null ? 0 : Math.round(METER_AT + (1 - pace / 100) * METER_DUR[kind]), ...extra };
  if (burn !== undefined) w[kind === 'five_hour' ? 'hourlyBurnPct' : 'dailyBurnPct'] = burn;
  return w;
}

test('meter geometry: overlapping green, high-usage red, wide gap but red (W=56 and W=36)', () => {
  const api = meterApi();
  let m = api.meterModel(meterWin('seven_day', 46, 92, 56), METER_AT, 56);
  assert.deepEqual([m.ux, m.tcol, m.hatch, m.burnSpan, m.cap, m.ucol, m.state], [26, 52, null, [25, 56], false, 2, 'under']);
  m = api.meterModel(meterWin('seven_day', 46, 92, 56), METER_AT, 36);
  assert.deepEqual([m.ux, m.tcol, m.hatch, m.burnSpan, m.ucol, m.state], [17, 33, null, [16, 36], 1, 'under']);
  m = api.meterModel(meterWin('seven_day', 85, 75, 60), METER_AT, 56);
  assert.deepEqual([m.ux, m.tcol, m.hatch, m.burnSpan, m.ucol, m.state], [48, 42, [42, 48], [22, 56], 51, 'over']);
  m = api.meterModel(meterWin('seven_day', 85, 75, 60), METER_AT, 36);
  assert.deepEqual([m.ux, m.tcol, m.hatch, m.burnSpan, m.ucol, m.state], [31, 27, [27, 31], [14, 36], 33, 'over']);
  m = api.meterModel(meterWin('seven_day', 30, 200 / 7, 20), METER_AT, 56);
  assert.deepEqual([m.burnSpan, m.ucol, m.state], [[45, 56], 48, 'over']);
});

test('meter geometry: over-pace hatch, cap at left wall and 3px minimum strip', () => {
  const api = meterApi();
  let m = api.meterModel(meterWin('five_hour', 63, 40, 130), METER_AT, 56);
  assert.deepEqual([m.ux, m.tcol, m.hatch, m.burnSpan, m.cap, m.ucol, m.state], [35, 22, [22, 35], [0, 56], true, 49, 'over']);
  m = api.meterModel(meterWin('seven_day', 58, 40, 4), METER_AT, 56);
  assert.deepEqual(m.burnSpan, [53, 56]);
  m = api.meterModel(meterWin('seven_day', 20, 50, 0.1), METER_AT, 56);
  assert.deepEqual(m.burnSpan, [53, 56]);
  assert.equal(m.cap, false);
  m = api.meterModel(meterWin('seven_day', 20, 50, 100), METER_AT, 56);
  assert.deepEqual(m.burnSpan, [0, 56]);
  assert.equal(m.cap, false);
});

test('meter: zero or unknown burn draws no strip; low burn pins the safe marker at column 0', () => {
  const api = meterApi();
  assert.equal(api.meterModel(meterWin('seven_day', 33, 45, 0), METER_AT, 56).burnSpan, null);
  assert.equal(api.meterModel(meterWin('five_hour', 0, 2), METER_AT, 56).burnSpan, null);
  const w = meterWin('five_hour', 5, 90, 1); // 0.5h left, safe = 190%/h
  const m = api.meterModel(w, METER_AT, 56);
  assert.ok(api.safeRate(w, METER_AT) >= 100);
  assert.equal(m.upPos, 0);
  assert.equal(m.ucol, 0);
  assert.equal(m.state, 'under');
});

test('meter: exhausted window has no strip and pins the safe marker at W-1', () => {
  const api = meterApi();
  for (const W of [56, 36]) {
    const m = api.meterModel(meterWin('seven_day', 100, 70, 18), METER_AT, W);
    assert.equal(m.burnSpan, null);
    assert.equal(m.safe, 0);
    assert.equal(m.ucol, W - 1);
    assert.equal(m.ux, W);
    assert.equal(m.state, 'over');
  }
});

test('meter: no reading yields an empty model', () => {
  const api = meterApi();
  for (const w of [null, undefined, { kind: 'seven_day', percent: NaN }, { kind: 'seven_day' }]) {
    const m = api.meterModel(w, METER_AT, 56);
    assert.deepEqual([m.empty, m.used, m.ux, m.tcol, m.hatch, m.burnSpan, m.cap, m.ucol, m.upPos, m.safe, m.state], [true, null, 0, null, null, null, false, null, null, null, '']);
  }
});

test('meter: <1 unit remaining keeps a full-unit strip and colours from reset risk', () => {
  const api = meterApi();
  const m = api.meterModel(meterWin('seven_day', 84, 97.02, 12), METER_AT, 56);
  assert.deepEqual(m.burnSpan, [49, 56]);
  assert.ok(m.restUnits > 0 && m.restUnits < 1);
  assert.equal(m.state, 'under');
  assert.equal(m.ucol, 13);
  const hot = api.meterModel(meterWin('seven_day', 84, 97.02, 90), METER_AT, 56);
  assert.deepEqual(hot.burnSpan, [6, 56]);
  assert.equal(hot.state, 'over');
});

test('meter: clamps keep cursor columns inside [0, W-1]', () => {
  const api = meterApi();
  for (const W of [56, 36]) {
    const past = api.meterModel(meterWin('seven_day', 50, 100, 5), METER_AT, W);
    assert.equal(past.tcol, W - 1);
    assert.equal(past.elapsed, 100);
    const early = api.meterModel({ kind: 'seven_day', percent: 10, resetsAt: METER_AT + 8 * 86400000 }, METER_AT, W);
    assert.equal(early.tcol, 0);
    assert.equal(early.elapsed, 0);
    const over = api.meterModel(meterWin('seven_day', 120, 50, 5), METER_AT, W);
    assert.equal(over.used, 100);
    assert.equal(over.ux, W);
    assert.equal(over.ucol, W - 1);
  }
});

test('meter: unknown or past reset has no elapsed, no safe marker and empty state', () => {
  const api = meterApi();
  const unknown = api.meterModel(meterWin('seven_day', 40, null, 10), METER_AT, 56);
  assert.deepEqual([unknown.elapsed, unknown.tcol, unknown.hatch, unknown.safe, unknown.ucol, unknown.state], [null, null, null, null, null, '']);
  assert.deepEqual(unknown.burnSpan, [50, 56]);
  const gone = api.meterModel({ kind: 'five_hour', percent: 40, resetsAt: METER_AT - 1000, hourlyBurnPct: 10 }, METER_AT, 56);
  assert.deepEqual([gone.safe, gone.ucol, gone.state], [null, null, '']);
});

test('burn helpers: units and per-kind burn field selection', () => {
  const api = meterApi();
  assert.deepEqual(api.BURN_UNIT_MS, { five_hour: 3600000, seven_day: 86400000 });
  assert.equal(api.burnUnitText('five_hour'), '%/h');
  assert.equal(api.burnUnitText('seven_day'), '%/d');
  assert.equal(api.burnText(1.25, 'five_hour'), '1.3%/h');
  assert.equal(api.burnText(2.34, 'seven_day'), '2.3%/d');
  assert.equal(api.burnText(2.34), '2.3%/d');
  assert.equal(api.burnText(null, 'five_hour'), '');
  assert.equal(api.burnValue({ kind: 'five_hour', hourlyBurnPct: 3, dailyBurnPct: 9 }), 3);
  assert.equal(api.burnValue({ kind: 'five_hour', dailyBurnPct: 9 }), null);
  assert.equal(api.burnValue({ kind: 'seven_day', hourlyBurnPct: 3, dailyBurnPct: 9 }), 9);
  assert.equal(api.burnValue({ kind: 'seven_day', hourlyBurnPct: 3 }), null);
  assert.equal(api.burnValue({ kind: 'seven_day', dailyBurnPct: -4 }), 0);
  assert.equal(api.burnValue({ kind: 'seven_day', dailyBurnPct: Infinity }), null);
  assert.equal(api.burnRestUnits(meterWin('five_hour', 1, 80), METER_AT), 1);
  assert.equal(api.burnRestUnits({ kind: 'seven_day', percent: 1 }, METER_AT), 0);
});

test('meter: ▲ crossing agrees with colour state across a live grid', () => {
  const api = meterApi();
  for (const W of [56, 36]) {
    for (const kind of ['five_hour', 'seven_day']) {
      for (const used of [5, 30, 60, 85]) for (const pace of [10, 40, 75, 95]) for (const burn of [0.5, 3, 10, 25, 60, 99]) {
        const w = meterWin(kind, used, pace, burn);
        const m = api.meterModel(w, METER_AT, W);
        const x0 = m.burnSpan[0], safe = api.safeRate(w, METER_AT);
        if (safe >= 100) continue; // marker pinned at 0: no crossing possible
        if (x0 < m.ucol && m.burnSpan[1] - x0 > 3) assert.equal(m.state, 'over', JSON.stringify({ W, kind, used, pace, burn }));
        if (m.burnSpan[1] - x0 > 3 && Math.abs(burn - safe) * W / 100 > 2) assert.equal(x0 < m.ucol, m.state === 'over', JSON.stringify({ W, kind, used, pace, burn }));
      }
    }
  }
});

test('meterSig changes with every pixel or colour input and is stable otherwise', () => {
  const api = meterApi();
  const base = api.meterModel(meterWin('seven_day', 85, 75, 60), METER_AT, 56);
  assert.equal(api.meterSig(base), api.meterSig(api.meterModel(meterWin('seven_day', 85, 75, 60), METER_AT, 56)));
  const variants = [meterWin('seven_day', 70, 75, 60), meterWin('seven_day', 85, 60, 60), meterWin('seven_day', 85, 75, 30), meterWin('seven_day', 85, 75, 130), meterWin('seven_day', 85, 75, 0), meterWin('seven_day', 85, 75, 60, { resetsAt: 0 })];
  const sigs = new Set([api.meterSig(base)]);
  for (const v of variants) sigs.add(api.meterSig(api.meterModel(v, METER_AT, 56)));
  assert.equal(sigs.size, variants.length + 1);
  assert.notEqual(api.meterSig(api.meterModel(null, METER_AT, 56)), api.meterSig(base));
});
