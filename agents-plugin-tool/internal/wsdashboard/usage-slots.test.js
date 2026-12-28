const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const { findForbiddenHas } = require('./testdata/css-forbidden-has.cjs');
const { environment, flush, nodes, USAGE_SOURCE, groups } = require('./testdata/usage-quota-fixture.cjs');

test('account rows hold-to-switch, collapsible sessions drawer, Group 2 Werk view + CLI-only setup row, and Manage accounts link work end to end', async () => {
  const at = Date.UTC(2026, 10, 28, 9, 0), reset5h = at + 3 * 3600000, reset7d = at + 4 * 86400000;
  const env = environment(at, 'en');
  let accountStatus = {
    loopback_peer: true,
    slots: {
      claude: [
        { id: 'default', harness: 'claude', label: 'Default', implicit: true, active: true },
        { id: 'work', harness: 'claude', label: 'Work', config_dir: '/tmp/claude-work', active: false },
        { id: 'personal', harness: 'claude', label: 'Personal', config_dir: '/tmp/claude-personal', active: false }
      ],
      codex: [
        { id: 'default', harness: 'codex', label: 'Default', implicit: true, active: true },
        { id: 'team-a', harness: 'codex', label: 'Team-A', config_dir: '/tmp/codex-team', active: false }
      ]
    },
    harness_auth: [
      { harness: 'agy', label: 'Antigravity', single_slot: true, available: true, probed: true, auth_required: false }
    ],
    conversations: [
      { id: 'conv-1', backend: 'codex', label: 'Main Lead', process: true, status: 'idle', lifecycle: 'active_on', account_slot_id: 'default' }
    ]
  };
  const posts = [];
  const cliOnlyEntries = [
    { harness: 'claude', asOf: at, windows: [{ kind: 'five_hour', percent: 38, asOf: at, resetsAt: reset5h }, { kind: 'seven_day', percent: 54, asOf: at, resetsAt: reset7d }] },
    { harness: 'codex', asOf: at, windows: [{ kind: 'five_hour', percent: 27, asOf: at, resetsAt: reset5h }, { kind: 'seven_day', percent: 61, asOf: at, resetsAt: reset7d }] }
  ];
  env.set({ entries: cliOnlyEntries });
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => {
    if (url === '/api/account/status') {
      env.calls.push({ url, options });
      return Promise.resolve({ ok: true, json: () => Promise.resolve(accountStatus) });
    }
    if (url === '/api/account/slots/switch') {
      const body = JSON.parse(options.body || '{}');
      posts.push({ url, body });
      if (body.conversation_id && body.mode === 'queue') {
        accountStatus = {
          ...accountStatus,
          conversations: [{ id: 'conv-1', backend: 'codex', label: 'Main Lead', process: true, status: 'idle', lifecycle: 'active_on', account_slot_id: 'default', pending_account_slot: body.slot_id }]
        };
        return Promise.resolve({ ok: true, json: () => Promise.resolve({ conversation_id: body.conversation_id, mode: 'queued' }) });
      }
      if (body.conversation_id && body.mode === 'now') {
        accountStatus = {
          ...accountStatus,
          conversations: [{ id: 'conv-1', backend: 'codex', label: 'Main Lead', process: true, status: 'idle', lifecycle: 'active_on', account_slot_id: body.slot_id }]
        };
        return Promise.resolve({ ok: true, json: () => Promise.resolve({ conversation_id: body.conversation_id, mode: 'restarted_2a' }) });
      }
      accountStatus = {
        ...accountStatus,
        slots: {
          ...accountStatus.slots,
          [body.harness]: accountStatus.slots[body.harness].map(s => ({ ...s, active: s.id === body.slot_id }))
        }
      };
      return Promise.resolve({ ok: true, json: () => Promise.resolve({ mode: 'harness_default', queued_count: 1 }) });
    }
    return baseFetch(url, options);
  };

  let openedSettingsHref = null, placeCount = 0;
  const mounted = env.window.WsUsage.mount(env.doc, env.top, {
    accountSwitcher: true,
    openSettings: href => { openedSettingsHref = href; }
  });
  await flush();
  assert.equal(groups(env.button).length, 2);

  const pop = mounted.makePopover(() => { placeCount++; }, () => {});
  pop.open();
  await flush();
  // CLI-only fixture uses data-layout="single" and shows the recessed Group 2 setup/placeholder row.
  assert.equal(pop.el.attributes['data-layout'], 'single');
  assert.equal(nodes(pop.el, '.usage-metric-card').length, 0);
  assert.ok(pop.el.querySelector('.up-ph'));

  // Adding OpenRouter keeps footer bar at 3 groups and switches Group 2 to the full Werk v3 visualization.
  env.set({
    entries: [
      ...cliOnlyEntries,
      { harness: 'openrouter', label: 'OpenRouter', asOf: at, openrouter: { balance: 18.75, usageDaily: 1.25 } }
    ]
  });
  env.ticks[0].fn();
  await flush();
  assert.equal(groups(env.button).length, 3);
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  assert.equal(pop.el.querySelector('.up-ph'), null);
  assert.ok(pop.el.querySelector('.up-w-root'));

  // Manage accounts link works.
  const manage = pop.el.querySelector('.usage-manage-link');
  assert.equal(manage.href, '/settings?section=account');
  let prevented = false;
  manage.emit('click', { preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(openedSettingsHref, '/settings?section=account');

  // Holding an inactive Claude account row for 0.75s posts /api/account/slots/switch once.
  const claudeGroup = nodes(pop.el, '.up-hg').find(g => g.attributes['data-slot-harness'] === 'claude');
  const claudeRows = nodes(claudeGroup, '.up-acct-row');
  assert.equal(claudeRows.length, 3);
  assert.deepEqual(claudeRows.map(r => r.attributes['data-active']), ['true', 'false', 'false']);
  claudeRows[1].emit('pointerdown', { button: 0, pointerId: 1, target: claudeRows[1] });
  env.now(at + 750);
  claudeRows[1].emit('pointerup', { pointerId: 1 });
  await flush();
  assert.equal(posts.length, 1);
  assert.deepEqual(posts[0], { url: '/api/account/slots/switch', body: { harness: 'claude', slot_id: 'work' } });
  assert.ok(pop.el.querySelector('.up-rbanner'));

  // Sessions drawer is collapsed by default; expanding calls railPopPlace and supports queue & now flows.
  assert.equal(pop.el.querySelector('.up-sess-body'), null);
  const beforePlace = placeCount;
  pop.el.querySelector('.up-sess-hd').emit('click');
  assert.ok(placeCount > beforePlace, 'expanding sessions drawer calls railPopPlace');
  const sRow = pop.el.querySelector('.up-srow');
  assert.ok(sRow);
  const sPills = nodes(sRow, '.up-sp');
  sPills[1].emit('click'); // choose Team-A -> confirm bar
  const confirmBar = pop.el.querySelector('.up-confirm');
  assert.ok(confirmBar);
  const queueBtn = nodes(confirmBar, '.up-cbtn').find(b => b.attributes['data-mode'] === 'queue');
  queueBtn.emit('click');
  await flush();
  assert.deepEqual(posts[1], { url: '/api/account/slots/switch', body: { conversation_id: 'conv-1', slot_id: 'team-a', mode: 'queue' } });
  assert.ok(pop.el.querySelector('.up-pend'));

  // Quick "Switch now" on queued session posts mode: "now".
  const nowBtn = nodes(pop.el.querySelector('.up-srow'), '.up-cbtn').find(b => b.attributes['data-mode'] === 'now');
  nowBtn.emit('click');
  await flush();
  assert.deepEqual(posts[2], { url: '/api/account/slots/switch', body: { conversation_id: 'conv-1', slot_id: 'team-a', mode: 'now' } });

  // SSE account-changed triggers refresh of /api/account/status.
  const statusBefore = env.calls.filter(c => c.url === '/api/account/status').length;
  env.doc.events['ws-account-changed']();
  await flush();
  assert.ok(env.calls.filter(c => c.url === '/api/account/status').length > statusBefore);
  pop.close();
});

test('Phase 3 inactive-slot hover preview renders cached age, dims active baseline, shows no-cache callout, restores on leave, with zero fetch and zero SVG re-render', async () => {
  const now = Date.UTC(2026, 10, 28, 12, 0);
  const reset5h = now + 2 * 3600000, reset7d = now + 3 * 86400000;
  const cachedAt = now - 12 * 60000;
  const env = environment(now, 'ko');
  let accountStatus = {
    loopback_peer: true,
    slots: {
      claude: [
        { id: 'default', harness: 'claude', label: 'Default', implicit: true, active: true },
        { id: 'work', harness: 'claude', label: 'Work', config_dir: '/tmp/claude-work', active: false },
        { id: 'personal', harness: 'claude', label: 'Personal', config_dir: '/tmp/claude-personal', active: false }
      ]
    },
    conversations: []
  };
  env.set({
    entries: [
      { harness: 'claude', source: 'Claude push', asOf: now, windows: [
        { kind: 'five_hour', percent: 38, asOf: now, resetsAt: reset5h },
        { kind: 'seven_day', percent: 54, asOf: now, resetsAt: reset7d }
      ] }
    ],
    history: {
      schema_version: 1, status: 'ok', samples: [
        { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: now - 3600000, percent: 18, slotId: 'default' },
        { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: now, percent: 38, slotId: 'default' }
      ]
    },
    slotPreviews: {
      claude: {
        work: {
          asOf: cachedAt,
          windows: [
            { kind: 'five_hour', percent: 71, asOf: cachedAt, resetsAt: reset5h },
            { kind: 'seven_day', percent: 33, asOf: cachedAt, resetsAt: reset7d }
          ],
          samples: [
            { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: cachedAt - 3600000, percent: 45, slotId: 'work' },
            { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: cachedAt, percent: 71, slotId: 'work' }
          ]
        }
      }
    }
  });
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => {
    if (url === '/api/account/status') {
      env.calls.push({ url, options });
      return Promise.resolve({ ok: true, json: () => Promise.resolve(accountStatus) });
    }
    return baseFetch(url, options);
  };

  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true }); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();

  const svgsBefore = nodes(pop.el, '.usage-chart');
  const fetchCountBefore = env.calls.length;
  const acctRows = nodes(pop.el, '.up-acct-row');
  const claudeRow = acctRows.find(r => r.attributes['data-k'] === 'claude');
  const workPill = acctRows.find(b => b.attributes['data-slot-id'] === 'work');
  const personalPill = acctRows.find(b => b.attributes['data-slot-id'] === 'personal');
  assert.ok(claudeRow && workPill && personalPill);
  // Cached account rows render their own cells; an unprobed account renders one quiet line.
  assert.deepEqual(nodes(workPill, '.up-nc-cached').map(c => c.querySelector('.up-nc-n').textContent), ['71%', '33%']);
  assert.ok(workPill.querySelector('.up-nc-age'), 'cached cells carry their age');
  assert.equal(nodes(workPill, '.up-acct-nocache').length, 0);
  assert.equal(nodes(personalPill, '.up-nc-cached').length, 0);
  assert.equal(personalPill.querySelector('.up-acct-nocache').textContent, '미조회 · 전환 시 갱신');

  // Hover Work (cached 12m ago)
  workPill.emit('mouseenter');
  assert.equal(env.calls.length, fetchCountBefore, 'hovering inactive slot makes zero fetch calls');
  assert.deepEqual(nodes(pop.el, '.usage-chart'), svgsBefore, 'hovering inactive slot performs zero SVG re-render');
  const activePreviews = nodes(pop.el, '.up-pser').filter(n => n.className.includes('is-preview-on'));
  assert.equal(activePreviews.length, 2, 'dashed preview curves active on both 5H and 7D');
  assert.ok(nodes(activePreviews[0], '.usage-actual')[0].attributes['stroke-dasharray']);
  const previewPins = nodes(pop.el, '.up-ppin').filter(n => n.className.includes('is-preview-on'));
  assert.equal(previewPins.length, 2);
  assert.ok(previewPins[0].textContent.includes('Cl·Work · 12분 전'), previewPins[0].textContent);
  assert.ok(nodes(pop.el, '.up-ser').every(n => n.className.includes('is-preview-base')), 'active series dimmed to faint baseline');
  const liveCells = nodes(claudeRow, '.up-nc-live');
  assert.equal(liveCells.length, 2);
  assert.ok(liveCells.every(c => !c.hidden), 'S2 live cells remain visible during preview');
  assert.equal(nodes(pop.el, '.up-nc-prev').length, 0, 'retired hidden preview cells are not built');

  // Leave Work -> restores active view cleanly
  workPill.emit('mouseleave');
  assert.equal(env.calls.length, fetchCountBefore);
  assert.ok(liveCells.every(c => !c.hidden));
  assert.equal(nodes(pop.el, '.up-pser').filter(n => n.className.includes('is-preview-on')).length, 0);

  // Keyboard focus on Personal (never visited -> no cache)
  personalPill.emit('focus');
  assert.equal(env.calls.length, fetchCountBefore);
  assert.deepEqual(nodes(pop.el, '.usage-chart'), svgsBefore);
  const noCacheCallouts = nodes(pop.el, '.up-nocache-callout').filter(c => !c.hidden);
  assert.equal(noCacheCallouts.length, 2);
  assert.ok(noCacheCallouts[0].textContent.includes('미조회 · 전환 시 갱신'));
  assert.equal(nodes(pop.el, '.up-hr-nocache').length, 0);
  personalPill.emit('blur');
  assert.ok(liveCells.every(c => !c.hidden));

  // Background redraw while hovering clears preview so rebuilt pills cannot stick previewState
  workPill.emit('mouseenter');
  assert.equal(nodes(pop.el, '.up-pser').filter(n => n.className.includes('is-preview-on')).length, 2);
  accountStatus = {
    ...accountStatus,
    slots: {
      claude: [
        { id: 'default', harness: 'claude', label: 'Default', implicit: true, active: false },
        { id: 'work', harness: 'claude', label: 'Work', config_dir: '/tmp/claude-work', active: true },
        { id: 'personal', harness: 'claude', label: 'Personal', config_dir: '/tmp/claude-personal', active: false }
      ]
    }
  };
  env.doc.events['ws-account-changed'](); await flush();
  assert.equal(nodes(pop.el, '.up-pser').filter(n => n.className.includes('is-preview-on')).length, 0, 'redraw after slot change clears preview');
  pop.close();
});

test('pi-rpc renders an account group with hold-to-switch rows and session rows without No curve notices or dimming quota charts', async () => {
  const now = Date.UTC(2026, 10, 28, 12, 0);
  const reset5h = now + 2 * 3600000, reset7d = now + 3 * 86400000;
  const env = environment(now, 'en');
  const switchCalls = [];
  const accountStatus = {
    loopback_peer: true,
    pi_runtime: { installed: true, version: '1.5.2', installing: false },
    slots: {
      claude: [
        { id: 'default', harness: 'claude', label: 'Default', implicit: true, active: true }
      ],
      'pi-rpc': [
        { id: 'default', harness: 'pi-rpc', label: 'Default', implicit: true, active: true },
        { id: 'work-pi', harness: 'pi-rpc', label: 'Work Pi', config_dir: '/tmp/pi-work', managed: true, active: false }
      ]
    },
    conversations: [
      { id: 'conv-pi-1', label: 'Pi Feature', backend: 'pi-rpc', process: true, status: 'idle', lifecycle: 'active_on', account_slot_id: 'default' }
    ]
  };
  env.set({
    entries: [
      { harness: 'claude', source: 'Claude push', asOf: now, windows: [
        { kind: 'five_hour', percent: 35, asOf: now, resetsAt: reset5h },
        { kind: 'seven_day', percent: 45, asOf: now, resetsAt: reset7d }
      ] }
    ],
    history: {
      schema_version: 1, status: 'ok', samples: [
        { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: now - 3600000, percent: 15 },
        { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: now, percent: 35 }
      ]
    }
  });
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => {
    if (url === '/api/account/status') {
      env.calls.push({ url, options });
      return Promise.resolve({ ok: true, json: () => Promise.resolve(accountStatus) });
    }
    if (url === '/api/account/slots/switch') {
      const body = JSON.parse(options.body || '{}');
      switchCalls.push(body);
      accountStatus.slots['pi-rpc'].forEach(s => { s.active = s.id === body.slot_id; });
      return Promise.resolve({ ok: true, json: () => Promise.resolve({ queued_count: 0 }) });
    }
    return baseFetch(url, options);
  };

  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true }); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();

  // Zero "No curve" notices for Pi.
  const notes = nodes(pop.el, '.up-cp-note').map(n => n.textContent);
  assert.ok(notes.every(txt => !txt.includes('Pi')), 'must not emit No curve note for pi-rpc: ' + JSON.stringify(notes));

  // Pi account group: header badge + one row per account, none carrying data-k.
  const piGroup = nodes(pop.el, '.up-hg').find(r => r.attributes['data-slot-harness'] === 'pi-rpc');
  assert.ok(piGroup, 'expected pi-rpc account group in Group 1');
  assert.equal(piGroup.attributes['data-k'], undefined);
  const piBadge = piGroup.querySelector('.up-hb');
  assert.equal(piBadge.attributes['data-k'], 'pi-rpc');
  assert.equal(piBadge.textContent, 'Pi');
  const piRows = nodes(piGroup, '.up-acct-row');
  assert.deepEqual(piRows.map(r => r.attributes['data-slot-id']), ['default', 'work-pi']);
  assert.ok(piRows.every(r => r.attributes['data-k'] === undefined), 'pi-rpc rows must omit data-k so hover/click never locks focus');
  const piRow = piRows[0];
  const workPiPill = piRows[1];

  // Hovering/focusing an inactive Pi account or hovering/clicking a Pi row must not dim Claude charts/rows.
  const claudeRow = nodes(pop.el, '.up-hr').find(r => r.attributes['data-k'] === 'claude');
  workPiPill.emit('mouseenter');
  workPiPill.emit('focus');
  pop.el.emit('mouseover', { target: piRow });
  pop.el.emit('click', { target: piRow });
  pop.el.emit('click', { target: workPiPill });
  assert.ok(!claudeRow.className.includes('is-dim'), 'Pi hover/focus must not dim Claude row');
  assert.ok(nodes(pop.el, '.up-ser').every(n => !n.className.includes('is-dim') && !n.className.includes('is-preview-base')),
    'Pi hover/focus must not dim Claude chart series');

  // Holding Work Pi switches the pi-rpc slot via POST /api/account/slots/switch.
  assert.equal(switchCalls.length, 0, 'a click never switches');
  workPiPill.emit('pointerdown', { button: 0, pointerId: 3, target: workPiPill });
  env.now(now + 800);
  workPiPill.emit('pointerup', { pointerId: 3 }); await flush();
  assert.equal(switchCalls.length, 1);
  assert.deepEqual(switchCalls[0], { harness: 'pi-rpc', slot_id: 'work-pi' });

  // Active session row for pi-rpc resolves the Pi badge via defForHarness.
  const sessToggle = pop.el.querySelector('.up-sess-hd');
  assert.ok(sessToggle, 'expected active sessions toggle for multi-slot pi-rpc session');
  assert.equal(sessToggle.getAttribute('aria-expanded'), 'true');
  const piSessRow = nodes(pop.el, '.up-srow').find(r => r.attributes['data-conv-id'] === 'conv-pi-1');
  assert.ok(piSessRow, 'expected pi-rpc session row');
  const sessBadge = piSessRow.querySelector('.up-hb');
  assert.equal(sessBadge.attributes['data-k'], 'pi-rpc');
  assert.equal(sessBadge.textContent, 'Pi');
  pop.close();
});

test('usage popover helpers live in usage-popover-slots.js, all popover fragments stay under 40,960 bytes and load in order', () => {
  const pagesGo = fs.readFileSync(__dirname + '/pages.go', 'utf8');
  const order = ['usage-werk.js', 'usage-popover-slots.js', 'usage-popover-slots-rows.js', 'usage-popover-render.js', 'usage-popover.js'].map(name => pagesGo.indexOf('"' + name + '"'));
  assert.ok(order.every((pos, i) => i === 0 ? pos > 0 : pos > order[i - 1]), 'pages.go must list usage-popover-slots.js, usage-popover-slots-rows.js, usage-popover-render.js, and usage-popover.js in order after usage-werk.js');
  for (const name of ['usage-popover-slots.js', 'usage-popover-slots-rows.js', 'usage-popover-render.js', 'usage-popover.js']) {
    const size = fs.statSync(__dirname + '/assets/' + name).size;
    assert.ok(size < 40960, name + ' is ' + size + ' bytes');
  }
  assert.doesNotMatch(USAGE_SOURCE, /function buildSlotPills\(/, 'Group 1 slot pills are retired');
  assert.match(USAGE_SOURCE, /function drawGroup1\(now\)/);
  assert.match(USAGE_SOURCE, /HOLD_DURATION_MS = 750\b/);
  assert.ok(!fs.readFileSync(__dirname + '/assets/usage-popover-render.js', 'utf8').includes('function buildSlotPills'), 'slot helpers must have moved out of usage-popover-render.js');
  assert.ok(!fs.readFileSync(__dirname + '/assets/usage-popover.js', 'utf8').includes('function buildSlotPills'), 'slot helpers must have moved out of usage-popover.js');
});

test('agy multi-slot popover renders account blocks, switches by whole-block hold via the API, lists agy sessions, and keeps single-slot agy read-only', async () => {
  const at = Date.UTC(2026, 10, 29, 9, 0), observed = at - 5 * 60000;
  const reset5h = observed + 3 * 3600000, resetWk = observed + 4 * 86400000;
  const env = environment(at, 'en');
  const entries = [
    { harness: 'agy', group: 'gemini', label: 'Gemini Models', source: 'via agy CLI', asOf: observed, windows: [
      { kind: 'five_hour', percent: 40, asOf: observed, resetsAt: reset5h },
      { kind: 'seven_day', percent: 55, asOf: observed, resetsAt: resetWk }
    ] }
  ];
  env.set({ entries });
  const accountStatus = {
    loopback_peer: true,
    slots: {
      agy: [
        { id: 'default', harness: 'agy', label: 'Default', implicit: true, active: true },
        { id: 'work', harness: 'agy', label: 'work@example.com', managed: true, active: false }
      ]
    },
    harness_auth: [{ harness: 'agy', label: 'Antigravity', single_slot: true, available: true, probed: true, auth_required: false }],
    conversations: [{ id: 'conv-agy', backend: 'agy', label: 'Agy Lead', process: true, status: 'idle', lifecycle: 'active_on', account_slot_id: 'default' }]
  };
  const switchCalls = [];
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => {
    if (url === '/api/account/status') {
      env.calls.push({ url, options });
      return Promise.resolve({ ok: true, json: () => Promise.resolve(accountStatus) });
    }
    if (url === '/api/account/slots/switch') {
      const body = JSON.parse(options.body || '{}');
      switchCalls.push(body);
      if (body.harness) accountStatus.slots[body.harness].forEach(s => { s.active = s.id === body.slot_id; });
      return Promise.resolve({ ok: true, json: () => Promise.resolve({ queued_count: 0 }) });
    }
    return baseFetch(url, options);
  };

  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true }); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();

  const agyGroup = pop.el.querySelector('.up-hg');
  assert.ok(agyGroup);
  assert.equal(agyGroup.attributes['data-readonly-slot'], undefined, 'multi-slot agy must not be read-only');
  assert.equal(agyGroup.attributes['data-slot-harness'], 'agy');
  assert.equal(nodes(agyGroup, '.up-pill').filter(n => n.textContent === 'Single account').length, 0);
  assert.equal(nodes(agyGroup, '.up-sp').length, 0, 'Group 1 renders no slot pills');
  assert.equal(agyGroup.querySelector('.up-hg-count').textContent, '2 accounts · 2 buckets');
  const blocks = nodes(agyGroup, '.up-ag-acct-block');
  assert.deepEqual(blocks.map(p => p.attributes['data-slot-id']), ['default', 'work']);
  assert.deepEqual(blocks.map(p => p.attributes['data-active']), ['true', 'false']);
  assert.ok(blocks.every(p => p.attributes['data-slot-harness'] === 'agy'));
  assert.equal(nodes(blocks[0], '.up-ag-subrow').length, 1, 'active account renders its live bucket rows');
  assert.equal(nodes(blocks[0], '.up-nc-live').length, 2);

  // An unprobed inactive account collapses to one line; hovering it fetches nothing.
  const fetchBefore = env.calls.length;
  assert.equal(nodes(blocks[1], '.up-ag-subrow').length, 0);
  assert.equal(nodes(blocks[1], '.up-acct-nocache').length, 1);
  blocks[1].emit('mouseenter');
  assert.equal(nodes(pop.el, '.up-nc-prev').length, 0);
  assert.equal(env.calls.length, fetchBefore);
  blocks[1].emit('mouseleave');

  blocks[1].emit('pointerdown', { button: 0, pointerId: 2, target: blocks[1] });
  env.now(at + 750);
  blocks[1].emit('pointerup', { pointerId: 2 }); await flush();
  assert.deepEqual(switchCalls, [{ harness: 'agy', slot_id: 'work' }]);
  const after = nodes(pop.el.querySelector('.up-hg'), '.up-ag-acct-block');
  assert.deepEqual(after.map(p => p.attributes['data-active']), ['false', 'true']);

  // agy conversations appear in the sessions drawer with slot pills.
  assert.equal(pop.el.querySelector('.up-sess-hd').getAttribute('aria-expanded'), 'true');
  const sRow = pop.el.querySelector('.up-srow');
  assert.ok(sRow, 'agy session row expected');
  assert.deepEqual(nodes(sRow, '.up-sp').map(p => p.attributes['data-slot-id']), ['default', 'work']);
  pop.close();

  // Group 1 stays reachable with only slots (no probed entries yet).
  const env2 = environment(at, 'en');
  env2.set({ entries: [] });
  const base2 = env2.window.fetch;
  env2.window.fetch = (url, options = {}) => url === '/api/account/status'
    ? Promise.resolve({ ok: true, json: () => Promise.resolve(accountStatus) })
    : base2(url, options);
  const m2 = env2.window.WsUsage.mount(env2.doc, env2.top, { accountSwitcher: true }); await flush();
  const p2 = m2.makePopover(() => {}, () => {}); p2.open(); await flush();
  assert.notEqual(p2.el.attributes['data-layout'], 'empty');
  assert.equal(nodes(p2.el.querySelector('.up-hg'), '.up-ag-acct-block').length, 2);
  p2.close();
});

test('sessions drawer requires positive liveness (excluding legacy parked rows), preserves scrollTop on redraws, reveals confirmation row, and caps height without high-cost :has()', async () => {
  const at = Date.UTC(2026, 10, 30, 9, 0), reset5h = at + 3 * 3600000;
  const env = environment(at, 'en');
  env.set({
    entries: [
      { harness: 'codex', asOf: at, windows: [{ kind: 'five_hour', percent: 25, asOf: at, resetsAt: reset5h }] }
    ]
  });
  const accountStatus = {
    loopback_peer: true,
    slots: {
      codex: [
        { id: 'default', harness: 'codex', label: 'Default', implicit: true, active: true },
        { id: 'team-a', harness: 'codex', label: 'Team-A', config_dir: '/tmp/codex-team', active: false }
      ],
      claude: [
        { id: 'default', harness: 'claude', label: 'Default', implicit: true, active: true }
      ]
    },
    conversations: [
      { id: 'live-running', backend: 'codex', label: 'Live Running', process: true, lifecycle: 'active_on', status: 'running', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'live-idle-lead', backend: 'codex', label: 'Live Idle Lead', lead: true, process: true, lifecycle: 'active_on', status: 'idle', account_slot_id: 'default' },
      { id: 'live-single-slot-pending', backend: 'claude', label: 'Single-slot Live Pending', lead: true, process: true, lifecycle: 'active_on', status: 'idle', account_slot_id: 'default', pending_account_slot: 'work' },
      { id: 'live-legacy-lead', backend: 'codex', label: 'Legacy Live Lead', lead: true, process: true, status: 'idle', account_slot_id: 'default' },
      // Legacy Go responses omitted `process` when false (`process,omitempty`) and had no `lifecycle`.
      { id: 'dead-legacy-parked', backend: 'codex', label: 'Legacy Parked Child', status: 'idle', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-legacy-bare', backend: 'codex', label: 'Legacy Bare', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-hidden', backend: 'codex', label: 'Archived Lead', hidden: true, process: true, lifecycle: 'active_on', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-archived', backend: 'codex', label: 'Archived Lifecycle', lifecycle: 'archived', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-waiting', backend: 'codex', label: 'Parked Child', lifecycle: 'child_waiting', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-asleep', backend: 'codex', label: 'Asleep Lead', lifecycle: 'asleep', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-stopped', backend: 'codex', label: 'Stopped Lead', lifecycle: 'stopped', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-noproc', backend: 'codex', label: 'No Process', process: false, status: 'idle', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-closed', backend: 'codex', label: 'Closed', process: true, status: 'closed', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-handed', backend: 'codex', label: 'Handed Off', process: true, status: 'handed_off', account_slot_id: 'default', pending_account_slot: 'team-a' },
      { id: 'dead-single-slot-pending', backend: 'claude', label: 'Single-slot Dead', process: false, lifecycle: 'child_waiting', account_slot_id: 'default', pending_account_slot: 'work' }
    ]
  };
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => url === '/api/account/status'
    ? Promise.resolve({ ok: true, json: () => Promise.resolve(accountStatus) })
    : baseFetch(url, options);

  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true }); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();

  const hd = pop.el.querySelector('.up-sess-hd');
  assert.ok(hd, 'expected sessions drawer toggle');
  assert.ok(hd.textContent.includes('(4)'), 'only 4 eligible live sessions expected, got: ' + hd.textContent);
  assert.equal(hd.getAttribute('aria-expanded'), 'true');
  assert.equal(pop.el.querySelector('.up-sess').parentNode, pop.el.querySelector('.up-col2'));
  assert.ok(pop.el.querySelector('.up-sess').className.includes('open'));
  assert.ok(pop.el.querySelector('.up-grp2').className.includes('is-werk-slim'));
  assert.ok(pop.el.querySelector('.up-w-slim'));
  const rowIds = nodes(pop.el, '.up-srow').map(r => r.attributes['data-conv-id']);
  assert.deepEqual(rowIds, ['live-running', 'live-idle-lead', 'live-single-slot-pending', 'live-legacy-lead']);

  // Clicking a below-fold row preserves .up-sess-body scrollTop and scrolls confirmation row into view.
  const bodyBefore = pop.el.querySelector('.up-sess-body');
  assert.ok(bodyBefore);
  bodyBefore.scrollTop = 180;
  const bottomRow = nodes(pop.el, '.up-srow').find(r => r.attributes['data-conv-id'] === 'live-legacy-lead');
  const teamAPill = nodes(bottomRow, '.up-sp').find(b => b.attributes['data-slot-id'] === 'team-a');
  assert.ok(teamAPill);
  teamAPill.emit('click', { stopPropagation() {} });

  const bodyAfterClick = pop.el.querySelector('.up-sess-body');
  assert.equal(bodyAfterClick.scrollTop, 180, 'scrollTop must be preserved across drawSessions rebuild');
  const confirmedRow = nodes(pop.el, '.up-srow').find(r => r.attributes['data-conv-id'] === 'live-legacy-lead');
  assert.ok(confirmedRow.querySelector('.up-confirm'), 'expected confirmation controls on clicked row');
  assert.equal(confirmedRow.scrolledIntoView && confirmedRow.scrolledIntoView.block, 'nearest', 'confirmed row must scrollIntoView({ block: nearest })');

  // Background SSE redraw (drawGroup1) also preserves .up-sess-body scrollTop without jumping.
  bodyAfterClick.scrollTop = 144;
  env.doc.events['ws-account-changed'](); await flush();
  const bodyAfterSSE = pop.el.querySelector('.up-sess-body');
  assert.equal(bodyAfterSSE.scrollTop, 144, 'scrollTop must survive SSE drawGroup1 redraw');
  pop.close();

  const css = readAssetSource('wsdashboard', 'usage.css');
  assert.match(css, /\.up-sess-body\s*\{[^}]*max-height:\s*240px;[^}]*overflow-y:\s*auto;/);
  assert.deepEqual(findForbiddenHas(css, 'usage.css'), []);
});

test('session placement defaults follow Werk until user choice persists across redraw and reopen', async () => {
  const at = Date.UTC(2026, 10, 30, 9);
  const env = environment(at);
  const cli = { harness: 'codex', asOf: at, windows: [] };
  const connected = { harness: 'openrouter', asOf: at, openrouter: { creditsRestricted: true } };
  const account = { loopback_peer: true, slots: { codex: [
    { id: 'default', harness: 'codex', implicit: true, active: true },
    { id: 'work', harness: 'codex', active: false }
  ] }, conversations: [{ id: 'live', backend: 'codex', process: true, lifecycle: 'active_on', status: 'running', account_slot_id: 'default' }] };
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options) => url === '/api/account/status'
    ? Promise.resolve({ ok: true, json: () => Promise.resolve(account) }) : baseFetch(url, options);
  env.set({ entries: [cli] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true }); await flush();
  const pop = mounted.makePopover(() => {}, () => {}); pop.open(); await flush();
  function check(isConnected, expanded) {
    const sess = pop.el.querySelector('.up-sess');
    assert.equal(sess.parentNode, pop.el.querySelector(isConnected ? '.up-col1' : '.up-col2'));
    assert.equal(sess.querySelector('.up-sess-hd').getAttribute('aria-expanded'), String(expanded));
    assert.equal(sess.className.split(/\s+/).includes('open'), expanded);
    assert.equal(!!sess.querySelector('.up-sess-body'), expanded);
    const group = pop.el.querySelector('.up-grp2');
    assert.equal(group.className.includes('is-werk-slim'), !isConnected);
    assert.equal(group.parentNode, pop.el.querySelector(isConnected ? '.up-col2' : '.up-body-grid'));
    if (isConnected) assert.equal(sess.parentNode.children.indexOf(sess), sess.parentNode.children.indexOf(pop.el.querySelector('.up-grp1')) + 1);
  }
  async function redraw(isConnected) {
    env.set({ entries: isConnected ? [cli, connected] : [cli] });
    env.doc.events['ws-account-changed'](); await flush();
  }
  check(false, true);
  await redraw(true); check(true, false);
  await redraw(false); check(false, true);
  pop.el.querySelector('.up-sess-hd').emit('click'); check(false, false);
  await redraw(true); check(true, false);
  await redraw(false); check(false, false);
  pop.close(); pop.open(); await flush(); check(false, false);
  pop.el.querySelector('.up-sess-hd').emit('click'); check(false, true);
  await redraw(true); check(true, true);
  pop.close(); pop.open(); await flush(); check(true, true);
});

test('S1/S2 group previews select cached AgY groups and toggle record layers without I/O or rebuilds', () => {
  const charts = readAssetSource('wsdashboard', 'usage-charts.js');
  const defForHarnessFn = USAGE_SOURCE.match(/\n    function defForHarness\([\s\S]*?\n    \}/)[0];
  const slotsOfFn = USAGE_SOURCE.match(/\n    function slotsOf\([\s\S]*?\n    \}/)[0];
  const slotLabelFn = USAGE_SOURCE.match(/\n    function slotDisplayLabel\([\s\S]*?\n    \}/)[0];
  const node = () => ({ classes: new Set(), hidden: true });
  const panels = [{}, {}];
  const items = ['agyg', 'agyc', 'claude'].map(k => ({ k, el: node() }));
  const preview = ['agyg', 'agyc'].map(k => ({ k, h: 'agy', slot: 'work', el: node() }));
  const callouts = panels.flatMap(panel => preview.map(p => ({ pH: p.h, pS: p.slot, k: p.k, panel, el: node() })));
  const rows = [
    { k: 'agyg', h: null, slot: null, g: null, el: node() },
    { k: null, h: 'agy', slot: 'work', g: null, el: node() },
    { k: 'agyg', h: 'agy', slot: 'work', g: 'gemini', el: node() },
    { k: 'agyc', h: 'agy', slot: 'work', g: 'claude_gpt', el: node() },
    { k: 'claude', h: 'claude', slot: 'other', g: null, el: node() }
  ];
  const rec = percent => ({ asOf: 100, windows: [{ kind: 'five_hour', percent, resetsAt: 1000 }], samples: [] });
  const gemini = rec(20), claude = rec(70);
  const ctx = {
    data: { slotPreviews: { agy: { work: { groups: { gemini, claude_gpt: claude } } } } },
    accountData: { slots: { agy: [{ id: 'default', active: true }, { id: 'work' }, { id: 'empty' }] } },
    popover: {}, previewState: null, focusKey: null, focusLocked: false, lastHoverTarget: null,
    lastAppliedVisSig: null, lastPlacedW: 0, lastPlacedH: 0, rowCache: rows,
    chartCache: { focusLayers: [], seriesLayers: items, pinLayers: items, previewLayers: preview, callouts },
    toggleCls(el, k, on) { if (on) el.classes.add(k); else el.classes.delete(k); },
    t: x => x,
    place() { throw Error('unexpected placement'); },
    fetch() { throw Error('unexpected fetch'); },
    el() { throw Error('unexpected DOM rebuild'); }
  };
  vm.createContext(ctx);
  vm.runInContext(defForHarnessFn + '\n' + slotsOfFn + '\n' + slotLabelFn + '\n' + charts, ctx);
  ctx.buildSeriesFromWindow = (def, entry, w) => ({ def, entry, w });
  assert.equal(ctx.previewRecord('agy', 'work', 'gemini'), gemini);
  assert.equal(ctx.previewRecord('agy', 'work', 'claude_gpt'), claude);
  assert.equal(ctx.previewSeries(ctx.DEFS[2], 'work', 'five_hour', 200).w.percent, 20);
  assert.equal(ctx.previewSeries(ctx.DEFS[3], 'work', 'five_hour', 200).w.percent, 70);
  assert.equal(ctx.previewSeries(ctx.DEFS[2], 'empty', 'five_hour', 200), null);
  const inactive = ctx.inactiveSlotsList();
  assert.equal(inactive.filter(x => x.slotId === 'work').length, 2);
  assert.equal(inactive.filter(x => x.slotId === 'empty').length, 1);
  const has = (item, k) => item.el.classes.has(k);
  ctx.setPreview('agy', 'work');
  assert.ok(preview.every(x => has(x, 'is-preview-on')));
  assert.ok(items.slice(0, 2).every(x => has(x, 'is-preview-base')));
  assert.ok(has(items[2], 'is-dim'));
  assert.equal(callouts.filter(x => !x.el.hidden).length, 2, 'one callout per panel');
  assert.ok(has(rows[0], 'is-dim'));
  assert.ok(rows.slice(1, 4).every(x => has(x, 'is-previewing') && has(x, 'is-focus')));
  ctx.setPreview('agy', 'work', 'claude_gpt');
  assert.equal(has(preview[0], 'is-preview-on'), false);
  assert.equal(has(preview[1], 'is-preview-on'), true);
  assert.equal(has(items[0], 'is-preview-base'), false);
  assert.equal(has(items[1], 'is-preview-base'), true);
  assert.equal(has(rows[2], 'is-previewing'), false);
  assert.equal(has(rows[2], 'is-dim'), true);
  assert.equal(has(rows[1], 'is-previewing'), true);
  assert.ok(callouts.filter(x => !x.el.hidden).every(x => x.k === 'agyc'));
  ctx.setPreview(null, null);
  ctx.setFocus('agyg');
  assert.equal(has(rows[0], 'is-focus'), true);
  assert.ok(rows.slice(1).every(x => has(x, 'is-dim')));
  ctx.setPreview('pi-rpc', 'other');
  assert.ok(preview.every(x => !has(x, 'is-preview-on')));
  assert.ok(items.every(x => !has(x, 'is-preview-base')));
});

test('Pi OpenRouter pills inspect keys without switching accounts and the separate keyboard hold updates the footer', async t => {
  const now = Date.UTC(2026, 10, 28, 12);
  const env = environment(now);
  const entry = openrouter => ({ harness: 'openrouter', openrouter });
  const shared = { id: 'one', shared: true, piSlots: ['default'], entry: entry({ balance: 41 }) };
  const work = { id: 'two', piSlots: ['work'], entry: entry({ creditsRestricted: true, limitRemaining: 7 }) };
  const slots = [
    { id: 'default', harness: 'pi-rpc', active: true },
    { id: 'work', harness: 'pi-rpc', label: 'Team', active: false },
    { id: 'other', harness: 'pi-rpc', active: false }
  ];
  function publish() {
    const active = slots.find(slot => slot.active).id;
    env.set({ entries: [shared.entry], openRouterSlots: [shared, work].map(key =>
      key.piSlots.includes(active) ? { ...key, activePiSlot: active } : key) });
  }
  publish();
  const switches = [], fetchUsage = env.window.fetch;
  env.window.fetch = async (url, options) => {
    if (url === '/api/account/status') return { ok: true, json: async () => ({ loopback_peer: true, slots: { 'pi-rpc': slots } }) };
    if (url !== '/api/account/slots/switch') return fetchUsage(url, options);
    const body = JSON.parse(options.body);
    switches.push([options.method, body]);
    slots.forEach(slot => { slot.active = slot.id === body.slot_id; });
    publish();
    return { ok: true, json: async () => ({ queued_count: 0 }) };
  };
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  t.after(() => pop.close());
  pop.open();
  await flush();
  const row = id => nodes(pop.el, '.up-acct-row').find(el => el.getAttribute('data-slot-id') === id);
  const pill = id => row(id).querySelector('.up-or-pi');
  const keys = () => nodes(pop.el.querySelector('.up-w-key-list'), 'button');
  const footer = () => groups(env.button).map(group => group.getAttribute('data-or-key'));
  const pressed = el => el.getAttribute('aria-pressed');
  assert.deepEqual(footer(), ['one']);
  assert.equal(pill('default').textContent, 'OpenRouter · Balance $41.00');
  assert.equal(pill('work').tagName, 'button');
  assert.equal(pill('work').getAttribute('data-or-key'), 'two');
  assert.equal(pill('work').getAttribute('aria-label'), 'Pi · Team · OpenRouter · Key limit $7.00 left');
  assert.match(row('other').textContent, /Multi-provider · no plan quota/);
  assert.deepEqual(keys().map(key => key.textContent), ['Shared · Werk + Pi · Default', 'Pi · Team (work)']);
  assert.deepEqual(keys().map(pressed), ['true', 'false']);
  const calls = env.calls.length;
  pill('work').emit('click');
  assert.deepEqual(keys().map(pressed), ['false', 'true']);
  assert.deepEqual([pressed(pill('default')), pressed(pill('work'))], ['false', 'true']);
  assert.match(pop.el.querySelector('.up-w-kpi').textContent, /Key limit \$7.00 left/);
  assert.equal(pop.el.querySelector('.up-w-bal'), null);
  keys()[0].emit('click');
  assert.equal(pressed(pill('default')), 'true');
  assert.equal(pressed(pill('work')), 'false');
  assert.equal(pop.el.querySelector('.up-w-bal').textContent, '$41.00');
  assert.deepEqual(footer(), ['one']);
  assert.equal(env.calls.length, calls);
  assert.deepEqual(switches, []);

  const hold = row('work').querySelector('.up-acct-id');
  assert.equal(row('work').getAttribute('role'), null);
  assert.equal(hold.getAttribute('role'), 'button');
  assert.equal(hold.getAttribute('tabindex'), '0');
  hold.emit('keydown', { key: ' ', target: hold });
  env.now(now + 800);
  hold.emit('keyup', { key: ' ' });
  await flush();
  assert.deepEqual(switches, [['POST', { harness: 'pi-rpc', slot_id: 'work' }]]);
  assert.equal(row('work').getAttribute('data-active'), 'true');
  assert.deepEqual(footer(), ['one', 'two']);
  assert.equal(groups(env.button)[1].querySelector('.usage-number').textContent, '$7.00');
  assert.deepEqual(keys().map(pressed), ['true', 'false'], 'inspection stays on the selected key');
});

test('Pi OpenRouter single-slot row and API panel render without a Werk account or an installed runtime', async t => {
  const env = environment();
  const fetchUsage = env.window.fetch;
  env.window.fetch = (url, options) => url === '/api/account/status'
    ? Promise.resolve({ ok: true, json: async () => ({ loopback_peer: true, slots: {
      'pi-rpc': [{ id: 'default', harness: 'pi-rpc', active: true }]
    } }) }) : fetchUsage(url, options);
  env.set({ entries: [], openRouterSlots: [{
    id: 'only', piSlots: ['default'], activePiSlot: 'default',
    entry: { harness: 'openrouter', openrouter: { balance: 0 } }
  }] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  t.after(() => pop.close());
  pop.open();
  await flush();
  const pill = pop.el.querySelector('.up-grp1').querySelector('.up-or-pi');
  assert.equal(pill.textContent, 'OpenRouter · Balance $0.00');
  assert.equal(pill.getAttribute('aria-pressed'), 'true');
  assert.equal(pill.getAttribute('data-or-key'), 'only');
  assert.deepEqual(nodes(pop.el.querySelector('.up-w-key-list'), 'button').map(el => el.textContent), ['Pi · Default']);
  assert.equal(pop.el.querySelector('.up-w-bal').textContent, '$0.00');
});
