const { test } = require('node:test');
const assert = require('node:assert/strict');
const { environment, flush, nodes } = require('./testdata/usage-quota-fixture.cjs');

// Group 1 account tree + 0.75s hold-to-switch. Time is the fixture's fake
// Date.now; frames are a fake rAF queue; timers are the fixture's setTimeout
// list. Nothing sleeps.
const AT = Date.UTC(2026, 11, 4, 9, 0);
const R5 = AT + 2 * 3600000, R7 = AT + 3 * 86400000;
const win = (p5, p7, asOf) => [
  { kind: 'five_hour', percent: p5, asOf, resetsAt: R5 },
  { kind: 'seven_day', percent: p7, asOf, resetsAt: R7 }
];
const slot = (harness, id, active, label) => ({ id, harness, label: label || id, active, implicit: id === 'default' });

async function setup({ slots, entries, slotPreviews, harnessAuth, codexResets, extraFetch, locale = 'en' }) {
  const env = environment(AT, locale);
  let clock = AT;
  const rafs = [], winEvents = {}, posts = [], fetches = [], resetCalls = [];
  env.window.requestAnimationFrame = fn => { rafs.push({ fn, cancelled: false, ran: false }); return rafs.length; };
  env.window.cancelAnimationFrame = id => { if (rafs[id - 1]) rafs[id - 1].cancelled = true; };
  env.window.addEventListener = (k, fn) => { (winEvents[k] = winEvents[k] || []).push(fn); };
  const status = { loopback_peer: true, slots, harness_auth: harnessAuth || [], conversations: [] };
  env.set({ entries, slotPreviews: slotPreviews || {}, ...(codexResets ? { codex_reset_credits: codexResets } : {}) });
  const baseFetch = env.window.fetch;
  env.window.fetch = (url, options = {}) => {
    fetches.push(url);
    if (extraFetch) {
      const handled = extraFetch(url, options, resetCalls);
      if (handled) return handled;
    }
    if (url === '/api/account/status') return Promise.resolve({ ok: true, json: () => Promise.resolve(status) });
    if (url === '/api/account/slots/switch') {
      const body = JSON.parse(options.body || '{}');
      posts.push(body);
      status.slots[body.harness].forEach(s => { s.active = s.id === body.slot_id; });
      return Promise.resolve({ ok: true, json: () => Promise.resolve({ queued_count: 0 }) });
    }
    return baseFetch(url, options);
  };
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open();
  await flush();
  return {
    env, pop, rafs, winEvents, posts, fetches, resetCalls,
    at(ms) { clock = AT + ms; env.now(clock); },
    frame() { rafs.filter(r => !r.cancelled && !r.ran).forEach(r => { r.ran = true; r.fn(clock); }); },
    liveRafs() { return rafs.filter(r => !r.cancelled && !r.ran).length; },
    row(harness, id) {
      return nodes(pop.el, '.up-acct-row').concat(nodes(pop.el, '.up-ag-acct-block'))
        .find(r => r.attributes['data-slot-harness'] === harness && r.attributes['data-slot-id'] === id);
    },
    group(harness) { return nodes(pop.el, '.up-hg').find(g => g.attributes['data-slot-harness'] === harness); }
  };
}

const down = (node, target, id = 1) => node.emit('pointerdown', { button: 0, pointerId: id, target: target || node, clientX: 10, clientY: 10 });
const up = (node, id = 1) => node.emit('pointerup', { pointerId: id });
const classes = n => n.className.split(/\s+/).filter(Boolean);

function claudeCodexFixture() {
  return {
    slots: {
      claude: [slot('claude', 'default', true)],
      codex: [slot('codex', 'default', true), slot('codex', 'team', false, 'Team'), slot('codex', 'spare', false, 'Spare')]
    },
    entries: [
      { harness: 'claude', source: 'Claude push', asOf: AT, windows: win(30, 40, AT) },
      { harness: 'codex', source: 'Codex push', asOf: AT, windows: win(20, 50, AT) }
    ],
    slotPreviews: { codex: { team: { asOf: AT - 600000, windows: win(66, 22, AT - 600000), samples: [] } } }
  };
}

function assertIdle(node, s) {
  assert.equal(node.style['--hold-p'], '0', '--hold-p resets');
  assert.equal(node.attributes['data-hold-state'], undefined, 'hold state attribute cleared');
  assert.equal(s.liveRafs(), 0, 'no pending hold frame');
}

test('account tree: single account collapses to one row, multi-account renders header + one row each with a clean label column', async () => {
  const s = await setup(claudeCodexFixture());
  // Single Claude account keeps the compact provider row, no group header.
  assert.equal(s.group('claude'), undefined);
  const claudeRow = nodes(s.pop.el, '.up-hr').find(r => r.attributes['data-k'] === 'claude');
  assert.ok(claudeRow);
  assert.equal(nodes(s.pop.el, '.up-acct-row').filter(r => r.attributes['data-slot-harness'] === 'claude').length, 0);

  // Codex: header (badge, name, count) + one row per account.
  const g = s.group('codex');
  const hd = g.querySelector('.up-hg-h');
  assert.equal(hd.querySelector('.up-hb').attributes['data-k'], 'codex');
  assert.equal(hd.querySelector('.up-hr-name').textContent, 'Codex');
  assert.equal(hd.querySelector('.up-hg-count').textContent, '3 accounts');
  const rows = nodes(g, '.up-acct-row');
  assert.deepEqual(rows.map(r => r.attributes['data-slot-id']), ['default', 'team', 'spare']);

  // .up-acct-id holds only dot + name + (active) badge.
  assert.deepEqual(rows[0].querySelector('.up-acct-id').children.map(c => classes(c).join(' ')), ['up-acct-dot', 'up-acct-name', 'up-acct-badge active']);
  assert.equal(rows[0].querySelector('.up-acct-badge').textContent, 'Active');
  assert.deepEqual(rows[1].querySelector('.up-acct-id').children.map(c => classes(c).join(' ')), ['up-acct-dot', 'up-acct-name']);
  assert.equal(rows[1].querySelector('.up-acct-name').title, 'Team');

  // Active row is the live, focusable row; inactive rows are hold targets without data-k.
  assert.equal(rows[0].attributes['data-k'], 'codex');
  assert.equal(rows[0].attributes['data-hold-target'], undefined);
  assert.equal(nodes(rows[0], '.up-nc-live').length, 2);
  for (const r of rows.slice(1)) {
    assert.equal(r.attributes['data-k'], undefined);
    assert.equal(r.attributes['data-hold-target'], 'true');
    assert.equal(r.attributes.role, 'button');
    assert.equal(r.attributes.tabindex, '0');
    assert.ok(r.querySelector('.up-hold-wash') && r.querySelector('.up-hold-bar'));
    assert.equal(r.querySelector('.up-hold-bar').parentNode, r, 'hold visuals overlay the row, not the label column');
  }
  assert.equal(rows[1].attributes['aria-label'], 'Hold 0.75s to switch Codex to Team');

  // Cached account shows cached cells with age; unprobed account shows one quiet line.
  assert.deepEqual(nodes(rows[1], '.up-nc-cached').map(c => c.querySelector('.up-nc-n').textContent), ['66%', '22%']);
  assert.equal(nodes(rows[1], '.up-nc-age').length, 2);
  assert.equal(nodes(rows[1], '.up-acct-nocache').length, 0);
  assert.equal(nodes(rows[2], '.up-nc-cached').length, 0);
  assert.equal(rows[2].querySelector('.up-acct-nocache').textContent, 'Unprobed · refreshes on switch');

  // Hover/focus previews come from cache: zero fetches, no hold frames.
  const before = s.fetches.length;
  rows[1].emit('mouseenter'); rows[1].emit('mouseleave');
  rows[2].emit('focus'); rows[2].emit('blur');
  assert.equal(s.fetches.length, before, 'hovering account rows fetches nothing');
  assert.equal(s.liveRafs(), 0);
  s.pop.close();
});

test('hold >= 750ms switches exactly once; rAF paints --hold-p and completion is time-based', async () => {
  const s = await setup(claudeCodexFixture());
  const team = s.row('codex', 'team');
  down(team);
  assert.equal(team.attributes['data-hold-state'], 'holding');
  assert.equal(team.style['--hold-p'], '0');
  assert.equal(s.liveRafs(), 1);
  s.at(375); s.frame();
  assert.equal(team.style['--hold-p'], '0.500');
  assert.equal(s.posts.length, 0);
  s.at(750); s.frame();
  assert.deepEqual(s.posts, [{ harness: 'codex', slot_id: 'team' }]);
  assert.equal(team.style['--hold-p'], '0');
  up(team);
  s.frame();
  await flush();
  assert.deepEqual(s.posts, [{ harness: 'codex', slot_id: 'team' }], 'exactly one POST');
  assert.deepEqual(nodes(s.group('codex'), '.up-acct-row').map(r => r.attributes['data-active']), ['false', 'true', 'false']);

  // A release past 750ms switches even when no frame ran in between.
  const spare = s.row('codex', 'spare');
  s.at(1000); down(spare, null, 2);
  s.at(1760); up(spare, 2); await flush();
  assert.deepEqual(s.posts[1], { harness: 'codex', slot_id: 'spare' });
  s.pop.close();
});

test('hold < 750ms does not switch, shows the hint outside the label column, and clears it after 2200ms', async () => {
  const s = await setup(claudeCodexFixture());
  const team = s.row('codex', 'team');
  down(team);
  s.at(400); up(team);
  await flush();
  assert.equal(s.posts.length, 0);
  assertIdle(team, s);
  const tip = team.querySelector('.up-hold-tip');
  assert.ok(tip);
  assert.equal(tip.parentNode, team, 'hint overlays the row');
  assert.equal(nodes(team.querySelector('.up-acct-id'), '.up-hold-tip').length, 0);
  assert.equal(tip.textContent, 'Hold 0.75s to switch account');
  assert.equal(tip.attributes.role, 'status');
  assert.equal(tip.attributes['aria-live'], 'polite');
  const timer = s.env.timers.find(x => x.live && x.ms === 2200);
  assert.ok(timer, 'hint timer is 2200ms');
  timer.fn();
  assert.equal(team.querySelector('.up-hold-tip'), null);
  s.pop.close();
});

test('pointermove outside, pointercancel, window blur, back(), redraw and close each cancel the hold and reset --hold-p', async () => {
  const s = await setup(claudeCodexFixture());
  const rect = { left: 0, right: 100, top: 0, bottom: 20 };
  let team = s.row('codex', 'team');

  // Pointer leaves the cached rect.
  team.getBoundingClientRect = () => rect;
  down(team);
  team.emit('pointermove', { pointerId: 1, clientX: 50, clientY: 10 });
  assert.equal(team.attributes['data-hold-state'], 'holding', 'moving inside keeps the hold');
  // A secondary touch/pointer must never cancel or release an active primary hold.
  team.emit('pointermove', { pointerId: 2, clientX: 150, clientY: 10 });
  team.emit('pointerup', { pointerId: 2 });
  team.emit('pointercancel', { pointerId: 2 });
  team.emit('pointerleave', { pointerId: 2 });
  assert.equal(team.attributes['data-hold-state'], 'holding', 'secondary pointer events are ignored');
  team.emit('pointermove', { pointerId: 1, clientX: 150, clientY: 10 });
  assertIdle(team, s);

  // pointercancel
  down(team);
  team.emit('pointercancel', { pointerId: 1 });
  assertIdle(team, s);

  // window blur
  down(team);
  s.winEvents.blur.forEach(fn => fn());
  assertIdle(team, s);

  // Focus leaves a keyboard hold (Tab / click elsewhere): keyup lands on another element.
  team.emit('keydown', { key: ' ', preventDefault() {} });
  assert.equal(team.attributes['data-hold-state'], 'holding');
  team.emit('blur', {});
  assertIdle(team, s);
  s.at(900); s.frame(); await flush();
  assert.equal(s.posts.length, 0, 'a keyboard hold that lost focus never switches');

  // Escape: back() consumes it, cancels the hold, popover stays.
  down(team);
  assert.equal(s.pop.back(), true);
  assertIdle(team, s);
  assert.ok(s.pop.el.querySelector('.up-grp1'));
  assert.equal(s.pop.back(), false, 'with no hold and no lock back() lets the host close');

  // Redraw
  down(team);
  s.env.ticks[0].fn();
  assertIdle(team, s);

  // Close
  team = s.row('codex', 'team');
  down(team);
  s.pop.close();
  assertIdle(team, s);

  // None of the cancelled holds switch, even when released late.
  s.at(2000); up(team); s.frame(); await flush();
  assert.equal(s.posts.length, 0);
  assert.equal(team.querySelector('.up-hold-tip'), null, 'cancelled holds show no hint');
});

test('a short tap never toggles or unlocks focus; keyboard Space/Enter hold switches and ignores repeats', async () => {
  const s = await setup(claudeCodexFixture());
  const claudeRow = nodes(s.pop.el, '.up-hr').find(r => r.attributes['data-k'] === 'claude');
  s.pop.el.emit('click', { target: claudeRow });
  assert.ok(claudeRow.className.includes('is-focus'), 'claude locked');
  const team = s.row('codex', 'team');
  down(team); s.at(100); up(team);
  s.pop.el.emit('click', { target: team });
  assert.ok(claudeRow.className.includes('is-focus'), 'tap keeps the lock');
  assert.ok(team.querySelector('.up-hold-tip'));
  assert.equal(s.posts.length, 0);

  // Space: repeat keydowns never restart the timer.
  let prevented = 0;
  const key = (k, extra = {}) => ({ key: k, preventDefault() { prevented++; }, ...extra });
  s.at(1000); team.emit('keydown', key(' '));
  assert.equal(team.querySelector('.up-hold-tip'), null, 'a new hold clears the hint');
  s.at(1500); team.emit('keydown', key(' ', { repeat: true }));
  s.at(1750); team.emit('keyup', key(' '));
  await flush();
  assert.deepEqual(s.posts, [{ harness: 'codex', slot_id: 'team' }]);
  assert.equal(prevented, 2);

  // Enter on the next inactive account; a modifier never starts a hold.
  const spare = s.row('codex', 'spare');
  spare.emit('keydown', key('Enter', { ctrlKey: true }));
  assert.equal(spare.attributes['data-hold-state'], undefined);
  s.at(3000); spare.emit('keydown', key('Enter'));
  s.at(3200); spare.emit('keyup', key('Enter'));
  assert.equal(s.posts.length, 1, 'short key hold does not switch');
  s.at(4000); spare.emit('keydown', key('Enter'));
  s.at(4750); spare.emit('keyup', key('Enter'));
  await flush();
  assert.deepEqual(s.posts[1], { harness: 'codex', slot_id: 'spare' });
  s.pop.close();
});

test('AgY: single account keeps bucket rows; multi renders account blocks with cached sub-rows, unprobed single line, and whole-block hold', async () => {
  const agyEntries = [
    { harness: 'agy', group: 'gemini', label: 'Gemini Models', source: 'via agy CLI', asOf: AT, windows: win(40, 55, AT) },
    { harness: 'agy', group: 'claude_gpt', label: 'Claude / GPT', source: 'via agy CLI', asOf: AT, windows: win(10, 20, AT) }
  ];
  const single = await setup({ slots: { agy: [slot('agy', 'default', true)] }, entries: agyEntries });
  const sg = single.group('agy');
  assert.equal(sg.attributes['data-readonly-slot'], '1');
  assert.equal(nodes(sg, '.up-ag-acct-block').length, 0);
  assert.deepEqual(nodes(sg, '.up-hr').map(r => r.attributes['data-k']), ['agyg', 'agyc']);
  assert.ok(nodes(sg, '.up-pill').some(p => p.textContent === 'Single account'));
  single.pop.close();

  const s = await setup({
    slots: { agy: [slot('agy', 'default', true), slot('agy', 'work', false, 'work@example.com'), slot('agy', 'cold', false, 'cold@example.com')] },
    entries: agyEntries,
    slotPreviews: { agy: { work: { groups: { gemini: { asOf: AT - 60000, windows: win(77, 12, AT - 60000), samples: [] } } } } }
  });
  const g = s.group('agy');
  assert.equal(g.querySelector('.up-hg-count').textContent, '3 accounts · 2 buckets');
  const [active, work, cold] = nodes(g, '.up-ag-acct-block');
  assert.deepEqual(active.querySelector('.up-ag-acct-hd').children.map(c => classes(c).join(' ')), ['up-acct-dot', 'up-acct-name', 'up-acct-badge active']);
  assert.deepEqual(nodes(active, '.up-ag-subrow').map(r => r.attributes['data-k']), ['agyg', 'agyc']);
  assert.equal(active.attributes['data-hold-target'], undefined);

  // Inactive cached account: only buckets with cache render, as cached cells.
  assert.equal(work.attributes['data-hold-target'], 'true');
  assert.equal(work.attributes['aria-label'], 'Hold 0.75s to switch Antigravity to work@example.com');
  const subs = nodes(work, '.up-ag-subrow');
  assert.deepEqual(subs.map(r => r.attributes['data-preview-group']), ['gemini']);
  assert.equal(subs[0].attributes['data-k'], undefined);
  assert.deepEqual(nodes(subs[0], '.up-nc-cached').map(c => c.querySelector('.up-nc-n').textContent), ['77%', '12%']);
  assert.equal(nodes(work, '.up-acct-nocache').length, 0);

  // Unprobed inactive account collapses to a single line.
  assert.equal(nodes(cold, '.up-ag-subrow').length, 0);
  assert.equal(nodes(cold, '.up-acct-nocache').length, 1);

  // Hover sub-row previews its bucket; zero fetches.
  const before = s.fetches.length;
  work.emit('mouseenter'); subs[0].emit('mouseenter');
  assert.ok(subs[0].className.includes('is-previewing'));
  subs[0].emit('mouseleave'); work.emit('mouseleave');
  assert.equal(s.fetches.length, before);

  // Pressing anywhere in the block (here: on a bucket sub-row) holds the whole account.
  down(work, subs[0]);
  s.at(750); s.frame(); await flush();
  assert.deepEqual(s.posts, [{ harness: 'agy', slot_id: 'work' }]);
  s.pop.close();
});

test('AgY: partially cached inactive slot (only claude_gpt live, gemini absent or expired) previews claude_gpt callout and hides no-cache fallback', async () => {
  const agyEntries = [
    { harness: 'agy', group: 'gemini', label: 'Gemini Models', source: 'via agy CLI', asOf: AT, windows: win(40, 55, AT) },
    { harness: 'agy', group: 'claude_gpt', label: 'Claude / GPT', source: 'via agy CLI', asOf: AT, windows: win(10, 20, AT) }
  ];
  const s = await setup({
    slots: { agy: [slot('agy', 'default', true), slot('agy', 'work', false, 'work@example.com'), slot('agy', 'cold', false, 'cold@example.com')] },
    entries: agyEntries,
    slotPreviews: {
      agy: {
        work: {
          groups: {
            gemini: { asOf: AT - 9 * 3600000, windows: [{ kind: 'five_hour', percent: 90, asOf: AT - 9 * 3600000, resetsAt: AT - 1000 }], samples: [] },
            claude_gpt: { asOf: AT - 60000, windows: win(68, 31, AT - 60000), samples: [] }
          }
        }
      }
    }
  });
  const work = s.row('agy', 'work');
  const cold = s.row('agy', 'cold');
  work.emit('mouseenter');
  const visibleCallouts = nodes(s.pop.el, '.up-pcallout').filter(c => !c.hidden);
  assert.equal(visibleCallouts.length, 2, 'one cached callout per panel (5H and 7D)');
  assert.equal(visibleCallouts.filter(c => classes(c).includes('up-nocache-callout')).length, 0, 'expired gemini no-cache callout stays hidden');
  assert.ok(visibleCallouts.every(c => c.textContent.includes('Ag·C·work@example.com')), 'claude_gpt callouts show');
  work.emit('mouseleave');

  // Fully unprobed cold slot still shows its no-cache fallback callout.
  cold.emit('focus');
  const coldCallouts = nodes(s.pop.el, '.up-pcallout').filter(c => !c.hidden);
  assert.equal(coldCallouts.length, 2);
  assert.ok(coldCallouts.every(c => classes(c).includes('up-nocache-callout')));
  cold.emit('blur');
  s.pop.close();
});

test('Pi account rows never carry data-k nor drive preview/focus, yet switch by hold', async () => {
  const s = await setup({
    slots: {
      claude: [slot('claude', 'default', true)],
      'pi-rpc': [slot('pi-rpc', 'default', true), slot('pi-rpc', 'work-pi', false, 'Work Pi')]
    },
    entries: [{ harness: 'claude', source: 'Claude push', asOf: AT, windows: win(30, 40, AT) }]
  });
  const rows = nodes(s.group('pi-rpc'), '.up-acct-row');
  assert.equal(rows.length, 2);
  for (const r of rows) {
    assert.equal(r.attributes['data-k'], undefined);
    assert.equal(r.events.mouseenter, undefined, 'no preview hover wiring');
    assert.equal(r.events.focus, undefined, 'no preview focus wiring');
    assert.equal(nodes(r, '.up-nc').length, 0);
  }
  const before = s.fetches.length;
  s.pop.el.emit('mouseover', { target: rows[1] });
  s.frame();
  s.pop.el.emit('click', { target: rows[1] });
  assert.ok(nodes(s.pop.el, '.up-hr').every(r => !r.className.includes('is-dim') && !r.className.includes('is-focus')));
  assert.equal(s.fetches.length, before);
  down(rows[1]);
  s.at(750); up(rows[1]); await flush();
  assert.deepEqual(s.posts, [{ harness: 'pi-rpc', slot_id: 'work-pi' }]);
  s.pop.close();
});

test('Codex reset triggers: single-account fallback and sole named slot_id plus manual refresh header', async () => {
  const resetHandler = (url, options, resetCalls) => {
    if (url.startsWith('/rail/usage/codex-resets?')) {
      resetCalls.push({ url, headers: options.headers || {} });
      return Promise.resolve({
        ok: true,
        status: 200,
        json: () => Promise.resolve({ slot_id: 'default', available_count: 1, fetched_at: String(AT), credits: [{ credit_id: 'c1', status: 'available', title: 'Bonus Reset', granted_at: AT - 3600000, expires_at: String(AT + 86400000), windows_reset: [{ window: 'five_hour' }, 'seven_day'] }] })
      });
    }
  };
  // No configured Codex slot -> falls back to "default"
  const s1 = await setup({
    entries: [{ harness: 'codex', source: 'Codex CLI', asOf: AT, windows: win(55, 42, AT) }],
    extraFetch: resetHandler
  });
  const btn1 = nodes(s1.pop.el, '.up-rst-btn');
  assert.equal(btn1.length, 1);
  assert.equal(btn1[0].attributes['data-resets-slot-id'], 'default');
  btn1[0].emit('click', { stopPropagation() {} });
  await flush();
  assert.equal(s1.resetCalls[0].url, '/rail/usage/codex-resets?slot_id=default');
  const modal1 = s1.pop.el.querySelector('.up-rm-backdrop');
  assert.ok(modal1 && !modal1.hidden);
  assert.ok(modal1.textContent.includes('5h limit') && modal1.textContent.includes('Weekly limit'));
  const refBtn = modal1.querySelector('.up-rm-refresh');
  refBtn.emit('click');
  await flush();
  assert.equal(s1.resetCalls[1].url, '/rail/usage/codex-resets?slot_id=default&refresh=1');
  assert.equal(s1.resetCalls[1].headers['X-WS-Usage-Refresh'], '1');
  assert.equal(btn1[0].attributes['data-resets-count'], '1');
  s1.pop.close();

  // Sole configured non-default slot -> uses exact sole slot.id ("solo-work")
  const s2 = await setup({
    slots: { codex: [slot('codex', 'solo-work', true, 'Solo Work')] },
    entries: [{ harness: 'codex', source: 'Codex CLI', asOf: AT, windows: win(30, 20, AT) }],
    extraFetch: resetHandler
  });
  const btn2 = nodes(s2.pop.el, '.up-rst-btn');
  assert.equal(btn2.length, 1);
  assert.equal(btn2[0].attributes['data-resets-slot-id'], 'solo-work');
  btn2[0].emit('click', { stopPropagation() {} });
  await flush();
  assert.equal(s2.resetCalls[0].url, '/rail/usage/codex-resets?slot_id=solo-work');
  s2.pop.close();
});

test('Codex reset triggers: multi-slot explicit slot_id (including unprobed nocache) and error/outcome mapping', async () => {
  const f = claudeCodexFixture();
  const s = await setup({
    ...f,
    codexResets: { team: { available_count: 2, fetched_at: AT } },
    extraFetch: (url, options, resetCalls) => {
      if (!url.startsWith('/rail/usage/codex-resets?')) return;
      resetCalls.push({ url, headers: options.headers || {} });
      if (url.includes('slot_id=spare')) {
        return Promise.resolve({
          ok: true, status: 200,
          json: () => Promise.resolve({ slot_id: 'spare', available_count: 0, error_code: 'auth_expired', status_code: 401, credits: [] })
        });
      }
      return Promise.resolve({
        ok: true, status: 200,
        json: () => Promise.resolve({ slot_id: 'team', available_count: 2, fetched_at: AT, credits: [] })
      });
    }
  });
  const spareRow = s.row('codex', 'spare');
  const nocache = spareRow.querySelector('.up-acct-nocache');
  assert.equal(nocache.textContent, 'Unprobed · refreshes on switch', 'nocache label stays verbatim outside button');
  const teamBtn = s.row('codex', 'team').querySelector('.up-rst-btn');
  const spareBtn = spareRow.querySelector('.up-rst-btn');
  assert.equal(teamBtn.attributes['data-resets-count'], '2', 'initial summary count populates badge');
  assert.equal(spareBtn.attributes['data-resets-slot-id'], 'spare');
  spareBtn.emit('click', { stopPropagation() {} });
  await flush();
  assert.equal(s.resetCalls[0].url, '/rail/usage/codex-resets?slot_id=spare');
  assert.equal(s.posts.length, 0, 'opening reset modal never triggers account switch');
  const banner = s.pop.el.querySelector('.up-rm-msg');
  assert.ok(banner && banner.textContent.includes('Codex session expired'));
  s.pop.close();
});

test('Codex redemption retires a delayed refresh before cache, badge and modal updates', async () => {
  const available = { slot_id: 'default', available_count: 1, credits: [{ credit_id: 'credit-1', status: 'available', title: 'Bonus Reset' }] };
  const redeemed = { ...available, available_count: 0, credits: [{ ...available.credits[0], status: 'redeemed' }] };
  const reply = body => ({ ok: true, json: () => Promise.resolve(body) });
  let release, hold, consumes = 0;
  const s = await setup({
    entries: [{ harness: 'codex', source: 'Codex CLI', asOf: AT, windows: win(55, 42, AT) }],
    extraFetch(url, options) {
      if (url.endsWith('/codex-resets/consume')) {
        consumes++;
        assert.deepEqual(JSON.parse(options.body), { slot_id: 'default', credit_id: 'credit-1' });
        return Promise.resolve(reply({ outcome: 'success', resets: redeemed, usage: { entries: [] } }));
      }
      if (url.includes('/codex-resets?')) {
        if (url.includes('refresh=1')) return new Promise(resolve => { release = () => resolve(reply(available)); });
        return Promise.resolve(reply(available));
      }
    }
  });
  // Drive the hold-confirm contract directly; request ordering uses explicit promises.
  s.env.window.WsHoldConfirm = {
    delegate(body, selector, options) { hold = options; return { destroy() {} }; },
    isHolding() { return false; }, cancelAll() {}
  };
  const trigger = () => nodes(s.pop.el, '.up-rst-btn')[0];
  trigger().emit('click', { stopPropagation() {} }); await flush();
  const modal = s.pop.el.querySelector('.up-rm-backdrop');
  assert.equal(trigger().attributes['data-resets-count'], '1');
  modal.querySelector('.up-rm-refresh').emit('click');
  assert.equal(typeof release, 'function', 'old GET is held in flight');
  const redeem = modal.querySelector('.up-rm-redeem');
  assert.ok(hold.canStart(redeem));
  assert.equal(hold.duration, 1500);
  hold.onConfirm(redeem); await flush();
  assert.equal(consumes, 1);
  const freshText = modal.textContent;
  assert.equal(trigger().attributes['data-resets-count'], undefined);
  release(); await flush();
  assert.equal(trigger().attributes['data-resets-count'], undefined, 'old GET cannot restore badge');
  assert.equal(modal.textContent, freshText, 'old GET cannot repaint redeemed credit');
  assert.ok(nodes(modal, '.up-rm-redeem').every(b => b.disabled), 'no available redeem action');
  s.pop.close();
});
