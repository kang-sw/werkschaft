// Run by TestLocksDeclaredLanesBrowser against a disposable daemon backed by
// the real wslockview projector, remote declared_lanes relay, and SQLite
// history store. argv: <base> [<shots dir>]
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const [base, shots, idsRaw] = process.argv.slice(2);
const ids = JSON.parse(idsRaw || '{}');
const VP = { width: 1440, height: 900 };

function shot(target, name) {
  if (!shots) return Promise.resolve();
  fs.mkdirSync(shots, { recursive: true });
  return target.screenshot({ path: path.join(shots, name + '.png'), animations: 'disabled' });
}

async function runTheme(browser, theme) {
  const tag = `${theme}/desktop`;
  const context = await browser.newContext({ viewport: VP, colorScheme: theme });
  await context.addCookies([
    { name: 'ws_dashboard_theme', value: theme, url: base },
    { name: 'ws_dashboard_lang', value: 'en', url: base },
  ]);
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
  });
  await context.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== base) return route.abort();
    if (url.pathname === '/api/locks/metrics') {
      return route.fulfill({ status: 200, json: { hosts: {} }, headers: { 'Cache-Control': 'no-store' } });
    }
    return route.continue();
  });

  const page = await context.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', e => { errors.push('pageerror: ' + e.message); console.error('PAGEERROR ' + e.message); });
  page.on('console', m => {
    if (m.type() === 'error' && m.text()) {
      // Optional background shell endpoints (e.g. plan-usage in an offline fixture) may log resource status lines.
      if (/^Failed to load resource: the server responded with a status of (404|503)/.test(m.text())) return;
      errors.push('console: ' + m.text());
      console.error('CONSOLE ' + m.text());
    }
  });

  try {
    await page.goto(base + '/s/livesession');
    await page.locator('#locks-trigger').waitFor();
    const locksResPromise = page.waitForResponse(r => {
      const u = new URL(r.url());
      return u.pathname === '/api/locks' && u.search === '' && r.request().method() === 'GET';
    });
    await page.locator('#locks-trigger').click();
    await page.locator('#lk-modal').waitFor();
    const locksRes = await locksResPromise;
    assert.equal(locksRes.status(), 200, `${tag}: GET /api/locks succeeded`);
    const apiView = await locksRes.json();
    await page.locator('.lk-host-group[data-host="multi-box"]').waitFor();
    await page.locator('.lk-host-group[data-host="elastic-box"]').waitFor();

    // Unassigned cancelled waits (plain and legacy-zero exclusive on multi-slot and
    // single-slot lanes) remain retained in /api/locks and groupLockView history
    // while keeping host row keys unchanged.
    const unassignedCancelIds = [ids.pCancel, ids.pExclCancel, ids.sCancel, ids.sExclCancel];
    const apiById = new Map((apiView.history || []).map(item => [item.attempt_id, item]));
    for (const id of [ids.p4, ids.pExcl, ids.s1, ids.sExcl, ...unassignedCancelIds]) {
      assert.ok(apiById.has(id), `${tag}: /api/locks retains history entry ${id}`);
    }
    for (const [id, wantLane, wantExcl] of [
      [ids.pCancel, 'parallel', false],
      [ids.pExclCancel, 'parallel', true],
      [ids.sCancel, 'solo', false],
      [ids.sExclCancel, 'solo', true],
    ]) {
      const item = apiById.get(id);
      assert.equal(item.outcome, 'cancelled', `${tag}: ${id} outcome`);
      assert.equal(item.lane, wantLane, `${tag}: ${id} lane`);
      assert.equal(item.slot, wantLane, `${tag}: ${id} bare slot`);
      assert.equal(item.slot_index ?? null, null, `${tag}: ${id} nil slot_index`);
      assert.deepEqual(item.slots || [], [], `${tag}: ${id} empty slots`);
      assert.equal(item.started_at || 0, 0, `${tag}: ${id} zero started_at`);
      assert.equal(Boolean(item.exclusive), wantExcl, `${tag}: ${id} exclusive`);
    }
    const expectedMultiSlots = [
      'default', 'lite#0', 'lite#1', 'lite#2', 'lite#3',
      'parallel#0', 'parallel#1', 'parallel#2', 'parallel#4', 'solo', 'solo#1',
    ];
    const apiMulti = (apiView.hosts || []).find(h => h.id === 'multi-box');
    assert.ok(apiMulti, `${tag}: /api/locks contains multi-box`);
    assert.deepEqual((apiMulti.slots || []).map(s => s.key), expectedMultiSlots, `${tag}: /api/locks multi-box row keys unchanged`);
    const grouped = await page.evaluate(v => (window.WsLockPool ? window.WsLockPool.groupLockView(v) : null), apiView);
    if (process.env.WS_REQUIRE_FRONTEND_BUILD === '1') {
      assert.ok(grouped, `${tag}: window.WsLockPool.groupLockView present`);
    }
    if (grouped) {
      const groupedIds = new Set((grouped.history || []).map(item => item.attempt_id));
      for (const id of unassignedCancelIds) {
        assert.ok(groupedIds.has(id), `${tag}: groupLockView retains unassigned cancelled history ${id}`);
      }
      const groupedMulti = (grouped.hosts || []).find(h => h.id === 'multi-box');
      // Pool grouping places current rows first, then the sparse retired rows.
      const groupedKeys = ['default', 'lite#0', 'lite#1', 'lite#2', 'lite#3',
        'parallel#0', 'parallel#1', 'solo', 'parallel#2', 'parallel#4', 'solo#1'];
      assert.deepEqual(groupedMulti.slots.map(s => s.key), groupedKeys, `${tag}: groupLockView multi-box row keys unchanged`);
    }

    // Seeded history entries span 2h-4h ago; switch from the 1h default to 9h.
    await page.locator('.lk-seg-btn[data-window-hours="9"]').click();
    await page.waitForFunction(() => document.querySelector('.lk-seg-btn[data-window-hours="9"]')?.getAttribute('aria-pressed') === 'true');

    // Verify theme attribute is active on root.
    const rootTheme = await page.evaluate(() => document.documentElement.getAttribute('data-theme'));
    if (theme === 'light') assert.equal(rootTheme, 'light', `${tag}: light theme active`);

    // (c) Multi-lane active layout, tones, accents, dividers, and lane-scoped zebra.
    const active = await page.evaluate(() => {
      const host = document.querySelector('.lk-host-group[data-host="multi-box"]');
      const rows = [...host.querySelectorAll('.lk-slots-col > .lk-slot-row')];
      return rows.map(r => {
        const lbl = r.querySelector('.lk-slot-label');
        const pill = r.querySelector('.lk-lane-pill');
        const rcs = getComputedStyle(r);
        const lcs = getComputedStyle(lbl);
        return {
          slot: r.dataset.slot,
          lane: r.dataset.lane,
          tone: r.dataset.laneTone,
          multi: r.classList.contains('is-multi'),
          head: r.classList.contains('is-lane-head'),
          cont: r.classList.contains('is-lane-cont'),
          brk: r.classList.contains('is-lane-break'),
          alt: r.classList.contains('is-lane-alt'),
          name: r.querySelector('.lk-slot-name').textContent,
          boxShadow: lcs.boxShadow,
          borderTopWidth: rcs.borderTopWidth,
          borderTopStyle: rcs.borderTopStyle,
          pillBg: pill ? getComputedStyle(pill).backgroundColor : '',
          barIds: [...r.querySelectorAll('.lk-bar.is-hist')].map(b => b.getAttribute('data-lk-id')),
          exclFor: [...r.querySelectorAll('.lk-excl-span')].map(b => b.getAttribute('data-lk-excl-for')),
        };
      });
    });

    assert.deepEqual(
      active.map(r => r.slot),
      ['default', 'lite#0', 'lite#1', 'lite#2', 'lite#3', 'parallel#0', 'parallel#1', 'solo'],
      `${tag}: multi-box active rows match declared lanes only`
    );

    const bySlot = Object.fromEntries(active.map(r => [r.slot, r]));
    // Deterministic tones: default=0, parallel=1, lite=2, custom solo in 3..5.
    assert.equal(bySlot['default'].tone, '0', `${tag}: default tone 0`);
    for (const s of ['lite#0', 'lite#1', 'lite#2', 'lite#3']) assert.equal(bySlot[s].tone, '2', `${tag}: ${s} tone 2`);
    for (const s of ['parallel#0', 'parallel#1']) assert.equal(bySlot[s].tone, '1', `${tag}: ${s} tone 1`);
    assert.ok(['3', '4', '5'].includes(bySlot['solo'].tone), `${tag}: custom lane solo tone in 3..5 (${bySlot['solo'].tone})`);

    // Distinct computed accent colors across default, lite, parallel, and solo.
    const headShadows = ['default', 'lite#0', 'parallel#0', 'solo'].map(s => bySlot[s].boxShadow);
    const headPills = ['default', 'lite#0', 'parallel#0', 'solo'].map(s => bySlot[s].pillBg);
    for (const sh of headShadows) assert.ok(sh && sh !== 'none', `${tag}: head accent box-shadow present (${sh})`);
    for (const bg of headPills) assert.ok(bg && bg !== 'rgba(0, 0, 0, 0)' && bg !== 'transparent', `${tag}: head pill bg present (${bg})`);
    assert.equal(new Set(headShadows).size, 4, `${tag}: distinct lane-head accent colors (${JSON.stringify(headShadows)})`);
    assert.equal(new Set(headPills).size, 4, `${tag}: distinct lane-head pill colors (${JSON.stringify(headPills)})`);

    // Lane-boundary divider on first row of every lane after the first, including single-slot solo.
    assert.deepEqual(
      active.map(r => [r.slot, r.head, r.cont, r.brk]),
      [
        ['default', true, false, false],
        ['lite#0', true, false, true],
        ['lite#1', false, true, false],
        ['lite#2', false, true, false],
        ['lite#3', false, true, false],
        ['parallel#0', true, false, true],
        ['parallel#1', false, true, false],
        ['solo', true, false, true],
      ],
      `${tag}: head/cont/break classes`
    );
    assert.equal(bySlot['lite#0'].borderTopWidth, '1px', `${tag}: lite#0 has 1px lane divider`);
    assert.equal(bySlot['lite#0'].borderTopStyle, 'solid', `${tag}: lite#0 has solid lane divider`);

    // Lane-scoped zebra restarts per lane (lite#0 is 2nd DOM child yet NOT alt).
    assert.deepEqual(
      active.map(r => [r.slot, r.alt]),
      [
        ['default', false],
        ['lite#0', false],
        ['lite#1', true],
        ['lite#2', false],
        ['lite#3', true],
        ['parallel#0', false],
        ['parallel#1', true],
        ['solo', false],
      ],
      `${tag}: lane-scoped zebra restarts at every lane boundary`
    );

    // (a) Out-of-range parallel#4 is NOT on active parallel#0/#1 and NOT in DOM while fold is collapsed.
    assert.equal(bySlot['parallel#0'].barIds.includes(ids.p4), false, `${tag}: parallel#4 bar absent from parallel#0`);
    assert.equal(bySlot['parallel#1'].barIds.includes(ids.p4), false, `${tag}: parallel#4 bar absent from parallel#1`);
    assert.equal(bySlot['solo'].multi, false, `${tag}: solo active row stays single-slot`);
    assert.equal(bySlot['solo'].name, 'solo', `${tag}: solo active label keeps raw key`);
    assert.equal(bySlot['solo'].barIds.includes(ids.s1), false, `${tag}: solo#1 bar absent from active solo`);
    // Genuine acquired exclusive history still renders on active rows, while
    // unassigned cancelled waits draw neither history bars nor exclusive spans.
    assert.equal(bySlot['parallel#0'].barIds.includes(ids.pExcl), true, `${tag}: parallel#0 keeps genuine acquired exclusive bar`);
    assert.equal(bySlot['parallel#1'].exclFor.includes(ids.pExcl), true, `${tag}: parallel#1 keeps genuine acquired exclusive span`);
    assert.equal(bySlot['solo'].barIds.includes(ids.sExcl), true, `${tag}: solo keeps genuine acquired exclusive bar`);
    const assertUnassignedAbsent = async phase => {
      for (const id of unassignedCancelIds) {
        assert.equal(
          await page.locator(`.lk-host-group[data-host="multi-box"] .lk-bar.is-hist[data-lk-id="${id}"]`).count(),
          0,
          `${tag}: unassigned cancelled bar ${id} absent ${phase}`
        );
        assert.equal(
          await page.locator(`.lk-host-group[data-host="multi-box"] .lk-excl-span[data-lk-excl-for="${id}"]`).count(),
          0,
          `${tag}: unassigned cancelled excl span ${id} absent ${phase}`
        );
      }
    };
    await assertUnassignedAbsent('before retired expand');

    const foldBtn = page.locator('.lk-retired-fold[data-host="multi-box"]');
    await foldBtn.waitFor();
    assert.equal(await foldBtn.getAttribute('aria-expanded'), 'false', `${tag}: retired fold starts collapsed`);
    assert.equal(await page.locator('#lk-retired-multi-box .lk-slot-row').count(), 0, `${tag}: collapsed fold renders no retired rows`);
    assert.equal(await page.locator('.lk-slot-row[data-slot="parallel#4"]').count(), 0, `${tag}: parallel#4 not in DOM while collapsed`);
    assert.equal(await page.locator('.lk-slot-row[data-slot="solo#1"]').count(), 0, `${tag}: solo#1 not in DOM while collapsed`);

    // Expand the retired fold and inspect out-of-range parallel#2, parallel#4, and capacity-1 solo#1.
    await foldBtn.click();
    await page.waitForFunction(() => document.querySelector('.lk-retired-fold[data-host="multi-box"]').getAttribute('aria-expanded') === 'true');
    const retired = await page.evaluate(() => {
      return [...document.querySelectorAll('#lk-retired-multi-box .lk-slot-row')].map(r => ({
        slot: r.dataset.slot,
        lane: r.dataset.lane,
        tone: r.dataset.laneTone,
        cap: r.dataset.capacity,
        slotIndex: r.dataset.slotIndex,
        multi: r.classList.contains('is-multi'),
        head: r.classList.contains('is-lane-head'),
        cont: r.classList.contains('is-lane-cont'),
        brk: r.classList.contains('is-lane-break'),
        alt: r.classList.contains('is-lane-alt'),
        name: r.querySelector('.lk-slot-name').textContent,
        barIds: [...r.querySelectorAll('.lk-bar.is-hist')].map(b => b.getAttribute('data-lk-id')),
        exclFor: [...r.querySelectorAll('.lk-excl-span')].map(b => b.getAttribute('data-lk-excl-for')),
      }));
    });
    assert.deepEqual(
      retired.map(r => r.slot),
      ['parallel#2', 'parallel#4', 'solo#1'],
      `${tag}: retired fold lists sparse out-of-range rows in ascending order (no #3 or #5 from exclusive run)`
    );
    // (a) parallel#4 details.
    const p4 = retired[1];
    assert.equal(p4.name, 'parallel · #4', `${tag}: parallel#4 label`);
    assert.equal(p4.slotIndex, '4', `${tag}: parallel#4 data-slot-index`);
    assert.equal(p4.cap, '2', `${tag}: parallel#4 data-capacity`);
    assert.equal(p4.tone, '1', `${tag}: parallel#4 keeps parallel tone 1`);
    assert.deepEqual(p4.barIds, [ids.p4], `${tag}: parallel#4 holds its history bar`);
    assert.deepEqual(p4.exclFor, [ids.pExcl], `${tag}: parallel#4 renders exclusive span on existing row`);
    // (b) single-slot lane solo with out-of-range history at #1.
    const s1 = retired[2];
    assert.equal(s1.name, 'solo · #1', `${tag}: capacity-1 out-of-range label`);
    assert.equal(s1.slotIndex, '1', `${tag}: capacity-1 out-of-range data-slot-index`);
    assert.equal(s1.cap, '1', `${tag}: capacity-1 out-of-range data-capacity`);
    assert.equal(s1.multi, false, `${tag}: capacity-1 out-of-range keeps is-multi=false`);
    assert.equal(s1.tone, bySlot['solo'].tone, `${tag}: solo#1 keeps solo lane tone`);
    assert.deepEqual(s1.barIds, [ids.s1], `${tag}: solo#1 holds its history bar`);
    assert.deepEqual(s1.exclFor, [ids.sExcl], `${tag}: solo#1 admits exclusive span via lkExclCovers`);
    assert.deepEqual(retired[0].exclFor, [ids.pExcl], `${tag}: parallel#2 keeps genuine acquired exclusive span`);
    await assertUnassignedAbsent('after retired expand');
    // Lane runs restart inside the retired fold section.
    assert.deepEqual(
      retired.map(r => [r.slot, r.head, r.cont, r.brk, r.alt]),
      [
        ['parallel#2', true, false, false, false],
        ['parallel#4', false, true, false, true],
        ['solo#1', true, false, true, false],
      ],
      `${tag}: lane head/cont/break/alt restart inside retired fold`
    );

    // Detail panel placement for out-of-range items (capacity 2 and capacity 1).
    await page.locator(`#lk-retired-multi-box .lk-bar.is-hist[data-lk-id="${ids.p4}"]`).click();
    assert.equal(await page.locator('.lk-detail .lk-d-loc').textContent(), 'multi-box · parallel · #4', `${tag}: parallel#4 detail place`);
    await page.locator(`#lk-retired-multi-box .lk-bar.is-hist[data-lk-id="${ids.s1}"]`).click();
    assert.equal(await page.locator('.lk-detail .lk-d-loc').textContent(), 'multi-box · solo · #1', `${tag}: solo#1 detail place`);
    await page.keyboard.press('Escape');

    // (d) Idle remote host declaring elastic default (capacity 6, base_capacity 2).
    const elastic = await page.evaluate(() => {
      const host = document.querySelector('.lk-host-group[data-host="elastic-box"]');
      const rows = [...host.querySelectorAll('.lk-slots-col > .lk-slot-row')];
      return {
        fold: host.querySelectorAll('.lk-retired-fold').length,
        running: host.querySelectorAll('.lk-bar.is-running').length,
        capWant: window.wsT('js.lk.slot.cap_elastic', 2, 6),
        rows: rows.map(r => ({
          slot: r.dataset.slot,
          lane: r.dataset.lane,
          tone: r.dataset.laneTone,
          cap: (r.querySelector('.lk-slot-cap') || {}).textContent || '',
          elasticBadge: !!r.querySelector('.lk-badge.is-elastic'),
          alt: r.classList.contains('is-lane-alt'),
        })),
      };
    });
    assert.equal(elastic.fold, 0, `${tag}: idle elastic host has no retired fold`);
    assert.equal(elastic.running, 0, `${tag}: idle elastic host has no running job`);
    assert.deepEqual(
      elastic.rows.map(r => r.slot),
      ['default#0', 'default#1', 'default#2', 'default#3', 'default#4', 'default#5'],
      `${tag}: idle elastic default renders 6 rows`
    );
    assert.equal(elastic.rows[0].cap, elastic.capWant, `${tag}: lane head shows base 2 · max 6 chip`);
    assert.ok(elastic.rows.every(r => r.lane === 'default' && r.tone === '0'), `${tag}: elastic default rows carry default lane tone 0`);
    assert.deepEqual(elastic.rows.map(r => r.elasticBadge), [false, false, true, true, true, true], `${tag}: elastic badges mark slots >= base`);
    assert.deepEqual(elastic.rows.map(r => r.alt), [false, true, false, true, false, true], `${tag}: elastic rows alternate cleanly`);

    // Capture visual sanity screenshots for dark + light themes.
    if (shots) {
      await page.locator('.lk-host-group[data-host="multi-box"]').scrollIntoViewIfNeeded();
      await shot(page.locator('.lk-host-group[data-host="multi-box"]'), `declared-lanes-${theme}-multibox`);
      await shot(page.locator('#lk-modal'), `declared-lanes-${theme}-modal`);
    }

    // Isolated sequence: queued attempt selected via real qbadge/qrow -> refreshed
    // unassigned history with the same attempt_id (cancelled + explicit fail) ->
    // open inspector shows fixed completed wait, omits Ran/Duration, keeps Result + exit.
    const isLocksGet = url => {
      const u = new URL(url);
      return u.origin === base && u.pathname === '/api/locks' && u.search === '';
    };
    const cloneView = v => JSON.parse(JSON.stringify(v));
    const nowMs = Date.now();
    const qCancelId = `isolated-queued-cancel-${theme}`;
    const qFailId = `isolated-queued-fail-${theme}`;
    const cancelFinishedAt = nowMs - 5000;
    const cancelEnqueuedAt = cancelFinishedAt - 125000; // 0:02:05
    const failFinishedAt = nowMs - 3000;
    const failEnqueuedAt = failFinishedAt - 65000; // 0:01:05

    const qCancelQueued = {
      host_id: 'multi-box',
      attempt_id: qCancelId,
      lane: 'parallel',
      slot: 'parallel',
      capacity: 2,
      queue_position: 1,
      enqueued_at: cancelEnqueuedAt,
      command: 'go test ./internal/queued-cancel',
      cwd: 'agents-plugin-tool',
      profile: 'multi-box',
      cancelable: true,
    };
    const qFailQueued = {
      host_id: 'multi-box',
      attempt_id: qFailId,
      lane: 'parallel',
      slot: 'parallel',
      capacity: 2,
      queue_position: 2,
      enqueued_at: failEnqueuedAt,
      command: 'go test ./internal/queued-fail',
      cwd: 'agents-plugin-tool',
      profile: 'multi-box',
      exclusive: true,
      cancelable: true,
    };
    const qCancelHist = {
      host_id: 'multi-box',
      attempt_id: qCancelId,
      lane: 'parallel',
      slot: 'parallel',
      capacity: 2,
      slot_index: null,
      slots: [],
      outcome: 'cancelled',
      exit_code: null,
      enqueued_at: cancelEnqueuedAt,
      started_at: 0,
      finished_at: cancelFinishedAt,
      duration_ms: 0,
      command: 'go test ./internal/queued-cancel',
      cwd: 'agents-plugin-tool',
      profile: 'multi-box',
    };
    const qFailHist = {
      host_id: 'multi-box',
      attempt_id: qFailId,
      lane: 'parallel',
      slot: 'parallel',
      capacity: 2,
      slot_index: null,
      slots: [],
      outcome: 'fail',
      exit_code: 1,
      enqueued_at: failEnqueuedAt,
      started_at: 0,
      finished_at: failFinishedAt,
      duration_ms: 0,
      command: 'go test ./internal/queued-fail',
      cwd: 'agents-plugin-tool',
      profile: 'multi-box',
      exclusive: true,
    };

    const queuedView = cloneView(apiView);
    queuedView.queued = [...(queuedView.queued || []), qCancelQueued, qFailQueued];
    queuedView.summary = { ...(queuedView.summary || {}), queued: queuedView.queued.length };

    const cancelHistView = cloneView(apiView);
    cancelHistView.queued = [...(cancelHistView.queued || []), { ...qFailQueued, queue_position: 1 }];
    cancelHistView.history = [...(cancelHistView.history || []), qCancelHist];
    cancelHistView.summary = { ...(cancelHistView.summary || {}), queued: cancelHistView.queued.length };

    const failHistView = cloneView(apiView);
    failHistView.queued = [...(failHistView.queued || [])];
    failHistView.history = [...(failHistView.history || []), qCancelHist, qFailHist];
    failHistView.summary = { ...(failHistView.summary || {}), queued: failHistView.queued.length };

    const readDetail = () => page.evaluate(() => {
      const d = document.querySelector('#lk-detail');
      const tone = d.getAttribute('data-tone');
      const cells = [...d.querySelectorAll('.lk-d-card .lk-d-f')].map(f => ({
        label: f.querySelector('.lk-d-k').textContent,
        value: f.querySelector('.lk-d-v').textContent,
        liveWait: !!f.querySelector('[data-lk-wait]'),
      }));
      return {
        id: d.getAttribute('data-lk-id'),
        tone,
        status: d.querySelector('.lk-d-hd .lk-st').textContent,
        loc: d.querySelector('.lk-d-loc').textContent,
        chipText: (d.querySelector(`.lk-d-chip.is-${tone}`) || {}).textContent || '',
        exitText: (d.querySelector('.lk-exit-chip') || {}).textContent || '',
        labels: {
          wait: window.wsT('js.lk.d.f.wait'),
          ran: window.wsT('js.lk.d.f.ran'),
          dur: window.wsT('js.lk.d.f.dur'),
          result: window.wsT('js.lk.d.f.result'),
          cancelled: window.wsT('js.lk.out.cancelled'),
          fail: window.wsT('js.lk.out.fail'),
        },
        cells,
      };
    });

    const assertQueueOnlyAbsentFromTimeline = async attemptId => {
      assert.equal(
        await page.locator(`.lk-host-group[data-host="multi-box"] .lk-bar.is-hist[data-lk-id="${attemptId}"]`).count(),
        0,
        `${tag}: queue-only ${attemptId} renders no history bar`
      );
      assert.equal(
        await page.locator(`.lk-host-group[data-host="multi-box"] .lk-excl-span[data-lk-excl-for="${attemptId}"]`).count(),
        0,
        `${tag}: queue-only ${attemptId} renders no exclusive span`
      );
      assert.equal(
        await page.locator('.lk-host-group[data-host="multi-box"] .lk-slot-row[data-slot="parallel"]').count(),
        0,
        `${tag}: queue-only ${attemptId} synthesizes no bare parallel slot row`
      );
    };

    const assertQueueOnlyDetail = async (attemptId, expected) => {
      const det = await readDetail();
      assert.equal(det.id, attemptId, `${tag}: ${expected.tone} detail id`);
      assert.equal(det.status, det.labels[expected.tone], `${tag}: ${expected.tone} header status`);
      assert.equal(det.loc, 'multi-box · parallel', `${tag}: ${expected.tone} detail place omits #0`);
      const waitCell = det.cells.find(c => c.label === det.labels.wait);
      assert.ok(waitCell, `${tag}: ${expected.tone} detail shows Waiting cell`);
      assert.equal(waitCell.value, expected.wait, `${tag}: ${expected.tone} detail renders fixed wait`);
      assert.equal(waitCell.liveWait, false, `${tag}: ${expected.tone} detail wait is not live-ticking`);
      assert.equal(det.cells.some(c => c.label === det.labels.ran), false, `${tag}: ${expected.tone} detail omits Ran`);
      assert.equal(det.cells.some(c => c.label === det.labels.dur), false, `${tag}: ${expected.tone} detail omits Duration`);
      assert.equal(det.cells.some(c => c.label === det.labels.result), true, `${tag}: ${expected.tone} detail retains Result`);
      assert.equal(det.chipText, det.labels[expected.tone], `${tag}: ${expected.tone} result chip`);
      assert.equal(det.exitText, expected.exitText, `${tag}: ${expected.tone} exit chip`);
      await assertQueueOnlyAbsentFromTimeline(attemptId);
    };

    let interceptedLocks = queuedView;
    await page.route(isLocksGet, route => {
      if (route.request().method() === 'GET' && interceptedLocks) {
        return route.fulfill({ status: 200, json: interceptedLocks, headers: { 'Cache-Control': 'no-store' } });
      }
      return route.fallback();
    });
    try {
      const qbadge = page.locator('.lk-host-qbadge[data-host-qbadge="multi-box"]');
      await page.locator('#lk-refresh').click();
      await page.locator('.lk-host-qbadge[data-host-qbadge="multi-box"][data-empty="false"]').waitFor();
      assert.equal(await qbadge.locator('.lk-qb-sup').textContent(), '2', `${tag}: qbadge reports 2 queued attempts`);

      for (const tc of [
        { id: qCancelId, payload: cancelHistView, tone: 'cancelled', wait: '0:02:05', exitText: 'exit -', shotName: `declared-lanes-${theme}-queued-cancel-detail` },
        { id: qFailId, payload: failHistView, tone: 'fail', wait: '0:01:05', exitText: 'exit 1', shotName: `declared-lanes-${theme}-queued-fail-detail` },
      ]) {
        await qbadge.click();
        const qRow = page.locator(`.lk-q-popover .lk-qrow[data-lk-id="${tc.id}"]`);
        await qRow.waitFor();
        await qRow.click();
        await page.locator(`.lk-detail[data-lk-id="${tc.id}"][data-tone="queued"]`).waitFor();

        interceptedLocks = tc.payload;
        await page.locator('#lk-refresh').click();
        await page.locator(`.lk-detail[data-lk-id="${tc.id}"][data-tone="${tc.tone}"]`).waitFor();

        await assertQueueOnlyDetail(tc.id, tc);
        await shot(page.locator('#lk-detail'), tc.shotName);
      }
    } finally {
      interceptedLocks = null;
      await page.unroute(isLocksGet);
    }

    assert.deepEqual(errors, [], `${tag}: zero console and page errors`);
    console.log(`PASS declared-lanes ${tag}`);
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runTheme(browser, 'dark');
    await runTheme(browser, 'light');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exitCode = 1;
});
