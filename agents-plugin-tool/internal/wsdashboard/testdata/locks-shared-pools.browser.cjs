// Real Chromium, shipped dashboard assets; only lock and collector API payloads
// are fixtures. Stream refreshes use the actual WebSocket message handler.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const path = require('node:path');
const [base, shots] = process.argv.slice(2);
const profiles = ['demo-build', 'demo-pipelines'];
const reason = 'Run cart tax unit tests <safely> & report';
const barSelector = id => `.lk-bar[data-lk-id="${id}"]`;

function fixture(mode = 'shared') {
  const now = Date.now(), min = 60000;
  const slots = Array.from({ length: 3 }, (_, i) => ({ key: `default#${i}`, lane: 'default', capacity: 3, capacity_known: true, slot_index: i }));
  const hosts = profiles.map((id, i) => ({
    id, name: id, domain: 'remote', status: 'connected', capacity_known: true,
    ...(mode === 'absent' ? {} : { queue_id: mode === 'distinct' ? `pool-${i}` : 'pool-shared' }),
    slots: structuredClone(slots),
  }));
  const active = profiles.map((profile, i) => ({
    attempt_id: `run-${i}`, host_id: profile, profile, slot: `default#${i}`, lane: 'default',
    capacity: 3, slot_index: i, state: 'running', enqueued_at: now - 25 * min,
    started_at: now - 20 * min, owner: 'livesession', exec_id: `exec-${i}`,
    command: `node scripts/run-${i}.mjs`, cwd: '/work/.ws-worktrees/cart/cart-wt/packages/tax',
    session_path: { root_dir: 'cart', branch: 'feat/tax', lead_label: `worker-${i}` }, call_reason: i ? '' : reason,
  }));
  const queued = [{ ...active[1], attempt_id: 'queued-1', exec_id: 'exec-q', state: 'queued',
    slot: 'default#0', queue_position: 1, cancelable: true, started_at: 0, enqueued_at: now - min }];
  if (mode === 'shared') {
    // Remote aliases can observe the same physical attempts. Profile is the
    // original request, host_id is the profile through which it was observed.
    active.push(...active.map(x => ({ ...x, host_id: profiles.find(p => p !== x.host_id) })));
    queued.push({ ...queued[0], host_id: profiles[0] });
  }
  if (mode === 'idle') {
    hosts.forEach(h => { h.status = 'disconnected'; });
    active.length = queued.length = 0;
  }
  if (mode === 'unknown') {
    hosts.forEach((h, i) => {
      delete h.queue_id;
      h.capacity_known = false;
      h.status = i ? 'disconnected' : 'unknown';
      h.slots = [{ key: 'default', lane: 'default', capacity: 1, capacity_known: false }];
    });
    active.length = queued.length = 0;
  }
  return { rev: 100, can_fence: true, hosts, active, queued, history: [],
    summary: { active: active.length, remote_active: active.length, queued: queued.length, has_suspect: false, has_fencing: false } };
}

async function open(browser, { mode = 'shared', lang = 'en', width = 1440, theme = 'dark' } = {}) {
  let view = fixture(mode), rev = 100;
  const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: theme });
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }, { name: 'ws_dashboard_lang', value: lang, url: base }]);
  await context.addInitScript(() => {
    if (self !== top) return;
    const Native = window.WebSocket;
    window.__lockSockets = [];
    window.WebSocket = class extends Native {
      constructor(...args) { super(...args); window.__lockSockets.push(this); }
    };
    if (navigator.serviceWorker) Object.getPrototypeOf(navigator.serviceWorker).register = async () => { throw Error('fixture: no service worker'); };
  });
  const posts = [];
  const now = Date.now();
  const sample = { status: 'ok', cpu_pct: 42, mem_pct: 53, mem_used_bytes: 17 * 1073741824,
    mem_total_bytes: 32 * 1073741824, disk_read_bps: 1048576, disk_write_bps: 2097152,
    sampled_at: new Date(now).toISOString(), series: [now - 60000, now].map(ts => ({ ts, cpu_pct: 42, mem_pct: 53, disk_read_bps: 1048576, disk_write_bps: 2097152 })) };
  let metrics = { hosts: mode === 'idle' ? {} : Object.fromEntries(profiles.map(p => [p, sample])) };
  await context.route('**/*', route => {
    const req = route.request(), u = new URL(req.url());
    if (u.origin !== base) return route.abort();
    if (u.pathname === '/api/locks') return route.fulfill({ json: view });
    if (u.pathname === '/api/locks/metrics') return route.fulfill({ json: metrics });
    if (u.pathname === '/api/locks/cancel') {
      posts.push(JSON.parse(req.postData()));
      return route.fulfill({ status: 204 });
    }
    return route.continue();
  });
  const page = await context.newPage(), errors = [];
  page.on('pageerror', err => errors.push(err.message));
  await page.goto(base + '/s/livesession');
  await page.locator('#locks-trigger').click();
  await page.locator('.lk-host-group').first().waitFor();
  const refresh = async mutate => {
    if (mutate) mutate(view);
    view.rev = ++rev;
    const response = page.waitForResponse(r => new URL(r.url()).pathname === '/api/locks');
    await page.evaluate(rev => {
      const socket = window.__lockSockets.find(s => s.url.includes('/rail/events'));
      if (!socket) throw Error('rail stream missing');
      socket.dispatchEvent(new MessageEvent('message', { data: JSON.stringify({ event: 'locks', data: { rev } }) }));
    }, rev);
    await response;
  };
  const T = key => page.evaluate(k => window.wsT(k), key);
  const setMetrics = hosts => { metrics = { hosts }; };
  return { context, page, errors, posts, refresh, sample, setMetrics, T };
}

async function shared(browser, width, lang) {
  const { context, page, errors, posts, refresh } = await open(browser, { width, lang });
  try {
    await page.waitForFunction(() => document.querySelectorAll('.lk-host-group').length === 1);
    const host = page.locator('.lk-host-group');
    await host.locator('.lk-host-note').waitFor({ state: 'visible' });
    assert.equal(await host.getAttribute('data-queue-id'), 'pool-shared');
    const names = await host.locator('.lk-host-names').textContent();
    profiles.forEach(p => assert.ok(names.includes(p), 'shared second row names ' + p));
    assert.equal(await host.locator('.lk-slot-row').count(), 3, 'three physical rows, not six alias rows');
    assert.equal(await page.locator('.lk-bar.is-running').count(), 2, 'each physical attempt drawn once');
    assert.equal(await page.locator('#locks-trigger .lk-chip.remote .lk-n').textContent(), '2', 'remote summary not doubled');
    assert.equal(await page.locator('#locks-trigger .lk-chip.remote .lk-qn').textContent(), '1', 'queue summary not doubled');
    await page.waitForFunction(() => document.querySelector('.lk-m-cpu .lk-m-v')?.textContent === '42%');
    assert.equal(await page.locator('.lk-host-graph-row').count(), 1, 'one telemetry graph per physical pool');
    assert.equal(await host.locator('.lk-m-mem .lk-m-v').textContent(), '53%', 'memory percentages not summed');
    const a = page.locator(barSelector('run-0')), b = page.locator(barSelector('run-1'));
    for (const [bar, worker] of [[a, 'worker-0'], [b, 'worker-1']]) {
      assert.ok((await bar.locator('.lk-run-addr').textContent()).includes(worker), 'primary line identifies requesting session');
      const visible = await bar.textContent();
      profiles.forEach(profile => assert.ok(!visible.includes(profile), 'profile stays in tooltip/detail, outside visible bar text'));
    }
    assert.equal(await a.locator('.lk-run-sub').textContent(), reason, 'literal call_reason replaces context');
    const fallback = await b.locator('.lk-run-sub').textContent();
    assert.ok(fallback.includes('packages/tax'), 'missing reason retains lkItemSub context: ' + fallback);
    assert.ok(!fallback.includes('node scripts'), 'fallback never shows command');
    assert.ok((await b.getAttribute('aria-label')).includes(profiles[1]), 'aria names original request profile');
    assert.ok((await a.getAttribute('aria-label')).includes(reason), 'aria includes literal reason');
    assert.equal(await b.getAttribute('aria-controls'), 'lk-detail');
    assert.equal(await b.getAttribute('aria-expanded'), 'false');
    await b.hover();
    const tip = page.locator('#lk-tip[role="tooltip"]');
    await tip.waitFor({ state: 'visible' });
    assert.equal(await tip.locator('.lk-tip-profile').textContent(), profiles[1]);
    assert.ok((await tip.textContent()).includes(fallback), 'tooltip shows reason fallback');
    await page.mouse.move(0, 0);
    await page.locator('#lk-search').focus();
    await b.focus();
    await tip.waitFor({ state: 'visible' });
    await page.keyboard.press('Enter');
    await page.waitForFunction(() => document.querySelector('#lk-modal').dataset.detail === 'open');
    assert.equal(await b.getAttribute('aria-expanded'), 'true');
    assert.equal(await page.locator('.lk-d-requested-profile').textContent(), profiles[1]);
    assert.ok((await page.locator('.lk-d-call-reason').textContent()).includes(fallback));
    // A new API response changes a visible reason while keeping selected attempt.
    // This proves selection survives a real render, rather than just a request.
    await refresh(v => v.active.forEach(it => { if (it.attempt_id === 'run-1') it.call_reason = 'Updated on stream refresh'; }));
    await page.waitForFunction(() => document.querySelector('.lk-d-call-reason')?.textContent.includes('Updated on stream refresh'));
    assert.equal(await b.getAttribute('aria-expanded'), 'true');
    assert.equal(await page.locator('.lk-detail').getAttribute('data-lk-id'), 'run-1');
    await page.evaluate(() => {
      const scroll = document.querySelector('#lk-tl-scroll');
      const events = window.__sharedTipEvents = [];
      const record = e => {
        if (events.length === 32) events.shift();
        events.push({ type: e.type, target: e.target.dataset?.lkId || e.target.id,
          hidden: document.querySelector('#lk-tip').hidden, scrollTop: scroll.scrollTop });
      };
      scroll.addEventListener('scroll', record);
      for (const type of ['mouseenter', 'mouseleave', 'focus', 'blur']) {
        document.querySelector('.lk-bar[data-lk-id="run-1"]').addEventListener(type, record);
      }
    });
    // Opening detail reduces the timeline viewport. Settle any required scroll
    // before entering the bar: scroll intentionally dismisses an existing tip,
    // and hover's implicit scroll can otherwise dispatch after mouseenter.
    await b.scrollIntoViewIfNeeded();
    await page.mouse.move(0, 0);
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => resolve())));
    await b.hover();
    try {
      await tip.waitFor({ state: 'visible' });
    } catch (err) {
      err.message += ' Post-refresh tooltip events: ' + JSON.stringify(await page.evaluate(() => window.__sharedTipEvents));
      throw err;
    }
    await page.keyboard.press('Escape');
    await tip.waitFor({ state: 'hidden' });
    assert.equal(await page.locator('#lk-modal').getAttribute('data-detail'), 'open', 'first Escape dismisses only tooltip');
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => document.querySelector('#lk-modal').dataset.detail === 'closed');
    assert.equal(await b.evaluate(el => el === document.activeElement), true, 'Escape returns focus to selected bar');
    assert.equal(await b.getAttribute('aria-expanded'), 'false');
    await page.mouse.move(0, 0);
    await a.click();
    assert.equal(await page.locator('.lk-d-requested-profile').textContent(), profiles[0]);
    assert.equal(await page.locator('.lk-d-call-reason').textContent(), reason);
    await page.locator('.lk-d-close').click();
    assert.equal(await a.evaluate(el => el === document.activeElement), true, 'close button restores originating focus');
    await page.locator('.lk-host-qbadge').click();
    const q = page.locator('.lk-qrow[data-lk-id="queued-1"]');
    await q.waitFor({ state: 'visible' });
    assert.equal(await page.locator('.lk-qrow').count(), 1, 'queue popover has no duplicate alias row');
    await q.click();
    assert.equal(await page.locator('.lk-d-requested-profile').textContent(), profiles[1]);
    await Promise.all([
      page.waitForResponse(r => new URL(r.url()).pathname === '/api/locks'),
      page.locator('.lk-act-btn').click(),
    ]);
    assert.deepEqual(posts, [{ domain: 'queued-1', lane: 'default', profile: profiles[1] }], 'action targets original profile, domain and lane');
    const fit = await page.evaluate(() => {
      const m = document.querySelector('#lk-modal').getBoundingClientRect(), s = document.querySelector('#lk-tl-scroll');
      return { left: m.left, right: m.right, horizontal: s.scrollWidth > s.clientWidth + 1 };
    });
    assert.ok(fit.left >= 0 && fit.right <= width + 1 && !fit.horizontal, 'modal and timeline fit viewport: ' + JSON.stringify(fit));
    assert.deepEqual(errors, []);
    console.log(`PASS shared queue ${lang}/${width}: dedup, telemetry, reason/fallback, profile routing, keyboard, refresh, fit`);
  } finally { await context.close(); }
}

async function idleIdentity(browser, theme, lang) {
  const { context, page, refresh, sample, setMetrics, T, errors } = await open(browser, { mode: 'idle', theme, lang });
  try {
    const host = page.locator('.lk-host-group');
    const note = host.locator('.lk-host-note');
    const connection = host.locator('.lk-host-connection');
    const cached = await T('js.lk.pool.cached');
    const connected = await T('js.lk.status.connected');
    const verified = await T('js.lk.pool.verified.shared');
    const copy = lang === 'ko' ? {
      disconnected: '미연결 (잡 없음)', partial: '일부 연결됨 (잡 없음)', connectedIdle: '연결됨 (잡 없음)',
      connected: '연결됨', connecting: '연결 중…', unavailable: '사용 불가',
    } : {
      disconnected: 'Disconnected (no job)', partial: 'Partially connected (no jobs)', connectedIdle: 'Connected (no jobs)',
      connected: 'connected', connecting: 'Connecting…', unavailable: 'Unavailable',
    };
    assert.equal(await T('js.lk.tele.disconnected'), copy.disconnected);
    assert.equal(await T('js.lk.tele.partial_idle'), copy.partial);
    assert.equal(await T('js.lk.tele.connected_idle'), copy.connectedIdle);
    assert.equal(connected, copy.connected);
    const capture = async state => {
      if (shots) await host.screenshot({ path: path.join(shots, `shared-pool-${theme}-${state}.png`), animations: 'disabled' });
    };
    const expectConnection = async ({ state, label, detail = '' }) => {
      const aria = detail ? `${label} · ${detail}` : label;
      await page.waitForFunction(want => {
        const el = document.querySelector('.lk-host-connection');
        return el?.textContent === want.label && el.getAttribute('data-state') === want.state &&
          (el.getAttribute('title') || '') === want.detail && el.getAttribute('aria-label') === want.aria;
      }, { state, label, detail, aria });
      assert.equal(await connection.textContent(), label);
      assert.equal(await connection.getAttribute('data-state'), state);
      assert.equal((await connection.getAttribute('title')) || '', detail);
      assert.equal(await connection.getAttribute('aria-label'), aria);
    };
    assert.equal(await host.count(), 1);
    assert.equal(await note.textContent(), cached);
    await expectConnection({ state: 'disconnected', label: copy.disconnected });
    assert.equal(await host.locator('.lk-bar').count(), 0);
    await capture('cached');

    // Metrics-only updates drive header status without a /api/locks refresh.
    setMetrics({ [profiles[0]]: { status: 'connecting' }, [profiles[1]]: { status: 'connecting' } });
    await expectConnection({ state: 'disconnected', label: copy.disconnected,
      detail: `${profiles[0]}: ${copy.connecting} · ${profiles[1]}: ${copy.connecting}` });

    setMetrics({ [profiles[0]]: sample, [profiles[1]]: { status: 'error', error: 'ssh handshake failed' } });
    await expectConnection({ state: 'partial_idle', label: copy.partial,
      detail: `${profiles[1]}: ssh handshake failed` });
    await capture('partial');

    setMetrics({ [profiles[0]]: sample });
    await expectConnection({ state: 'partial_idle', label: copy.partial,
      detail: `${profiles[1]}: ${copy.unavailable}` });

    setMetrics({ [profiles[0]]: sample, [profiles[1]]: sample });
    await expectConnection({ state: 'connected_idle', label: copy.connectedIdle });
    await capture('connected-idle');

    setMetrics({ [profiles[0]]: { status: 'unavailable' }, [profiles[1]]: { status: 'unavailable' } });
    await expectConnection({ state: 'disconnected', label: copy.disconnected,
      detail: `${profiles[0]}: ${copy.unavailable} · ${profiles[1]}: ${copy.unavailable}` });

    // Wake-connected precedence survives metrics state and changes the note independently.
    await refresh(v => {
      v.hosts[0].queue_verified_live = true;
      v.hosts[0].status = 'connected';
    });
    const expiredDetail = `${profiles[0]}: ${copy.unavailable} · ${profiles[1]}: ${copy.unavailable}`;
    await expectConnection({ state: 'connected', label: copy.connected, detail: expiredDetail });
    assert.equal(await note.textContent(), cached);
    setMetrics({ [profiles[0]]: sample, [profiles[1]]: sample });
    await expectConnection({ state: 'connected', label: copy.connected });
    await refresh(v => {
      v.hosts[1].queue_verified_live = true;
      v.hosts[1].status = 'connected';
    });
    await page.waitForFunction(label => document.querySelector('.lk-host-note')?.textContent === label, verified);
    await expectConnection({ state: 'connected', label: copy.connected });
    assert.equal(await host.count(), 1);
    assert.equal(await host.locator('.lk-bar').count(), 0);
    await capture('live');
    assert.deepEqual(errors, []);
    console.log(`PASS idle ${theme}/${lang}: cached, pending, partial error/missing, connected-idle, expired, wake precedence`);
  } finally { await context.close(); }
}

async function separate(browser, mode, lang = 'en') {
  const { context, page, errors, T } = await open(browser, { mode, lang, width: 390 });
  try {
    await page.waitForFunction(() => document.querySelectorAll('.lk-host-group').length === 2);
    assert.equal(await page.locator('.lk-host-names').count(), 0, 'unverified/distinct queues keep independent headers');
    const label = await T(mode === 'distinct' ? 'js.lk.pool.cached' : 'js.lk.pool.unverified');
    assert.deepEqual(await page.locator('.lk-host-note').allTextContents(), [label, label]);
    if (mode === 'unknown') {
      assert.equal(await page.locator('.lk-capacity-unknown').count(), 2);
      assert.equal(await page.locator('.lk-slot-unknown').count(), 2);
      assert.equal(await page.locator('.lk-slot-row').count(), 0, 'unknown capacity creates no fabricated physical slots');
      const text = await page.locator('.lk-slot-unknown').allTextContents();
      assert.ok(text.every(t => t.length && !t.includes('js.lk.')), 'unknown copy resolves locale keys');
      const idle = await T('js.lk.idle');
      assert.ok(text.every(t => t.trim() !== idle), 'unknown is never reported as idle');
      assert.match(text.join(' '), lang === 'ko' ? /미확인|알 수|확인/ : /unknown|unverified/i);
    } else {
      assert.equal(await page.locator('.lk-slot-row').count(), 6, 'independent pools retain own capacity');
      assert.equal(await page.locator('.lk-bar.is-running').count(), 2);
    }
    assert.deepEqual(errors, []);
    console.log(`PASS ${mode}/${lang}: separate cards, explicit capacity semantics`);
  } finally { await context.close(); }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const [theme, lang] of [['dark', 'en'], ['light', 'ko']]) await idleIdentity(browser, theme, lang);
    await shared(browser, 1440, 'en');
    await shared(browser, 390, 'ko');
    await separate(browser, 'absent');
    await separate(browser, 'distinct');
    await separate(browser, 'unknown');
    await separate(browser, 'unknown', 'ko');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
