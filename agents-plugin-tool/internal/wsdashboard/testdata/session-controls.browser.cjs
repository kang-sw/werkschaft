// Run by TestSessionControlsBrowser against an isolated page fixture.
// argv: <base> <shots dir|"">
// Exercises the shared Layout B session controls console across the composer
// popover and rail right-click menu with synchronized live state, hold-to-
// confirm whiteboard-only gestures (500ms ON / 1500ms OFF and cancellation),
// sidecar gating and busy state, hiring, restart badges, Stop now, and cleanup.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { hold } = require('./hold-gestures.cjs');
const [base, shots] = process.argv.slice(2);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const CHOICES = {
  harnesses: [{
    harness: 'claude', lead: true, available: true,
    whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true,
    models: [{ id: 'claude-opus-4-7' }], efforts: ['low', 'high'],
    permission_modes: ['auto', 'plan'], permission_levels: LEVELS
  }],
  last: { harness: 'claude' }
};
const PLUGINS = [
  { plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' },
  { plugin_id: 'slack', display_name: 'Slack', status: 'stopped' }
];
const ON_TITLE = '화이트보드 전용을 켜려면 0.5초 길게 누르세요';
const ON_REJECT = '화이트보드 전용을 켜려면 0.5초 길게 누르세요';
const OFF_TITLE = '1.5초간 눌러 화이트보드 전용 끄기';
const SIDECAR_BUSY = '세션과 보드가 유휴 상태일 때까지 기다리세요.';
const RESTART_BADGE = '재시작 필요';
const STOP_NOW = '지금 중지';

function out(name) { return shots ? path.join(shots, name) : undefined; }

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 900 }, colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block'
    });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    const S = {
      state: {
        id: 'livesession', lead: true, is_child: false, backend: 'claude',
        model: 'claude-opus-4-7', effort: 'high', permission_mode: 'auto', active_mode: 'auto',
        permission_level: 'workdir-write', permission_source: 'explicit', permission_enforcement: 'partial',
        can_control: true, status: 'idle', process: true, safe_stop: true,
        whiteboard_only: false, whiteboard_only_rev: 1,
        whiteboard_sidecar: false, whiteboard_sidecar_busy: false,
        dashboard_control_access: false, dashboard_control_access_effective: false,
        conv_history_access: false, conv_history_access_effective: false,
        ext_chat_access: [], ext_chat_access_effective: [],
        computer_use_access: false, computer_use_access_effective: false
      },
      child: {
        id: 'boardsession', lead: true, is_child: true, parent_id: 'livesession', backend: 'claude',
        can_control: true, status: 'idle', process: true, safe_stop: true
      },
      hiring: { enabled: false, hired: false, locked: '' },
      posts: [], boardPosts: []
    };
    const posts = S.posts, boardPosts = S.boardPosts;
    await context.route('**/*', async route => {
      const req = route.request(), url = new URL(req.url());
      if (url.origin !== base) return route.abort();
      const p = url.pathname, m = req.method();
      if (p === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
      if (p === '/support/choices') return route.fulfill({ json: CHOICES, headers: { 'Cache-Control': 'no-store' } });
      if (p === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: PLUGINS } });
      if (p === '/agents/livesession' && m === 'GET') return route.fulfill({ json: S.state });
      if (p === '/agents/boardsession' && m === 'GET') return route.fulfill({ json: S.child });
      if (p === '/agents/livesession/settings' && m === 'POST') {
        const body = req.postDataJSON();
        posts.push({ path: p, body });
        for (const key of ['whiteboard_sidecar', 'conv_history_access', 'ext_chat_access', 'computer_use_access']) {
          if (key in body) S.state[key] = body[key];
        }
        return route.fulfill({ json: S.state });
      }
      if (p === '/agents/livesession/settings/dashboard-control' && m === 'POST') {
        const body = req.postDataJSON();
        posts.push({ path: p, body });
        if ('dashboard_control_access' in body) S.state.dashboard_control_access = body.dashboard_control_access;
        return route.fulfill({ json: S.state });
      }
      if (p === '/agents/livesession/stop' && m === 'POST') {
        const body = req.postDataJSON();
        posts.push({ path: p, body });
        S.state.process = false;
        for (const key of ['dashboard_control_access', 'conv_history_access', 'ext_chat_access', 'computer_use_access']) {
          S.state[key + '_effective'] = S.state[key];
        }
        return route.fulfill({ json: S.state });
      }
      if (p === '/s/livesession/whiteboard-only' && m === 'POST') {
        const body = req.postDataJSON();
        boardPosts.push({ path: p, body });
        S.state.whiteboard_only = !!body.whiteboard_only;
        S.state.whiteboard_only_rev += 1;
        return route.fulfill({ json: { whiteboard_only: S.state.whiteboard_only, whiteboard_only_rev: S.state.whiteboard_only_rev } });
      }
      if (p === '/s/livesession/hiring' && m === 'GET') return route.fulfill({ json: S.hiring });
      if (p === '/s/livesession/hiring' && m === 'POST') {
        const body = req.postDataJSON();
        posts.push({ path: p, body });
        S.hiring = { enabled: !!body.enabled, hired: false, locked: '' };
        return route.fulfill({ json: S.hiring });
      }
      return route.continue();
    });

    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });

    async function post(pathname, body) {
      const p = pathname;
      return posts.filter(item => item.path === p && JSON.stringify(item.body) === JSON.stringify(body));
    }
    async function waitRow(scope, surface, key) {
      const row = scope.locator(`[data-surface="${surface}"] [data-control="${key}"]`);
      await row.waitFor({ state: 'visible' });
      return row;
    }
    async function waitChecked(scope, surface, key, checked) {
      await scope.waitForFunction(({ surface, key, checked }) => {
        const el = document.querySelector(`[data-surface="${surface}"] [data-control="${key}"]`);
        return !!el && el.getAttribute('aria-checked') === String(checked);
      }, { surface, key, checked });
    }
    async function waitAttr(scope, selector, name, value) {
      await scope.waitForFunction(({ selector, name, value }) => {
        const el = document.querySelector(selector);
        if (!el) return false;
        return value === null ? !el.hasAttribute(name) : el.getAttribute(name) === value;
      }, { selector, name, value });
    }
    async function waitCount(scope, selector, count) {
      await scope.waitForFunction(({ selector, count }) => document.querySelectorAll(selector).length === count,
        { selector, count });
    }
    async function waitFrames(scope, count = 2) {
      await scope.evaluate(n => new Promise(resolve => {
        let left = n;
        const step = () => (--left <= 0 ? resolve() : requestAnimationFrame(step));
        requestAnimationFrame(step);
      }), count);
    }
    async function assertHiddenHonored(scope, label) {
      const violations = await scope.evaluate(root => {
        const nodes = [root, ...root.querySelectorAll('[hidden]')].filter(el => el.hasAttribute('hidden'));
        return nodes.map(el => {
          const style = getComputedStyle(el);
          const rect = el.getBoundingClientRect();
          return { cls: typeof el.className === 'string' ? el.className : el.tagName, display: style.display, width: rect.width, height: rect.height };
        }).filter(v => v.display !== 'none' || v.width > 0 || v.height > 0);
      });
      assert.deepEqual(violations, [], `${label}: hidden elements must not render`);
    }
    async function triggerState(trigger) {
      return trigger.evaluate(el => {
        const dot = el.querySelector('.d-sc-dot');
        const badge = el.querySelector('.d-sc-trigger-count');
        const footer = el.ownerDocument.querySelector('.composer .cfoot');
        const dotStyle = dot ? getComputedStyle(dot) : null;
        const badgeStyle = badge ? getComputedStyle(badge) : null;
        const dotRect = dot ? dot.getBoundingClientRect() : null;
        const badgeRect = badge ? badge.getBoundingClientRect() : null;
        return {
          wbonly: el.getAttribute('data-wbonly'),
          dotDisplay: dotStyle ? dotStyle.display : null,
          dotWidth: dotRect ? dotRect.width : 0,
          dotHeight: dotRect ? dotRect.height : 0,
          countHidden: !!badge && badge.hasAttribute('hidden'),
          countDisplay: badgeStyle ? badgeStyle.display : null,
          countText: badge ? badge.textContent : '',
          countWidth: badgeRect ? badgeRect.width : 0,
          countHeight: badgeRect ? badgeRect.height : 0,
          footerWidth: footer ? footer.getBoundingClientRect().width : 0
        };
      });
    }
    async function assertPanelUnobstructed(panel, label) {
      const geo = await panel.evaluate(el => {
        const r = el.getBoundingClientRect();
        const frameEl = window.frameElement;
        const fr = frameEl.getBoundingClientRect();
        const originX = fr.left + frameEl.clientLeft, originY = fr.top + frameEl.clientTop;
        const points = [
          [r.left + 8, r.top + 8], [r.right - 8, r.top + 8],
          [r.left + r.width / 2, r.top + r.height / 2],
          [r.left + 8, r.bottom - 8], [r.right - 8, r.bottom - 8]
        ];
        return {
          inside: r.left >= -1 && r.top >= -1 && r.right <= innerWidth + 1 && r.bottom <= innerHeight + 1,
          rect: { left: r.left, top: r.top, right: r.right, bottom: r.bottom, width: r.width, height: r.height },
          frameHits: points.map(([x, y]) => { const hit = document.elementFromPoint(x, y); return !!hit && (hit === el || el.contains(hit)); }),
          parentPoints: points.map(([x, y]) => ({ x: originX + x, y: originY + y }))
        };
      });
      assert.equal(geo.inside, true, `${label}: panel must sit inside the viewport ${JSON.stringify(geo.rect)}`);
      assert.deepEqual(geo.frameHits, geo.frameHits.map(() => true), `${label}: panel points must hit frame content`);
      const overlays = await page.evaluate(() => {
        const root = document.documentElement;
        const shown = el => {
          if (!el) return false;
          const style = getComputedStyle(el), rect = el.getBoundingClientRect();
          return style.display !== 'none' && style.visibility !== 'hidden' && Number(style.opacity) > 0.01 && style.pointerEvents !== 'none' && rect.width > 0 && rect.height > 0;
        };
        return {
          railOpen: root.classList.contains('rail-open'),
          memo: shown(document.getElementById('memo-pad')),
          scrim: shown(document.getElementById('rscrim')),
          rail: shown(document.getElementById('rail'))
        };
      });
      assert.deepEqual(overlays, { railOpen: false, memo: false, scrim: false, rail: false }, `${label}: parent overlays must be closed`);
      const blocked = await page.evaluate(points => {
        const iframe = document.querySelector('iframe.sframe.on');
        return points.filter(p => document.elementFromPoint(p.x, p.y) !== iframe).map(p => {
          const hit = document.elementFromPoint(p.x, p.y);
          return { ...p, hit: hit ? (hit.id || hit.className || hit.tagName) : null };
        });
      }, geo.parentPoints);
      assert.deepEqual(blocked, [], `${label}: panel must not be covered by parent overlays`);
    }
    // The rail popover overlaps the frame; dispatch click on covered composer
    // controls so the shared live owner path runs without moving focus.
    async function activate(locator) {
      await locator.dispatchEvent('click');
    }
    async function openComposer(trigger) {
      if ((await trigger.getAttribute('aria-expanded')) !== 'true') await activate(trigger);
      const panel = frame.locator('#session-controls-popover [data-surface="composer"]');
      await panel.waitFor({ state: 'visible' });
      await frame.locator('#session-controls-popover [data-control="convHistory"]:not([disabled])').waitFor();
      return panel;
    }
    async function openRail() {
      if (!(await page.locator('html').evaluate(el => el.classList.contains('rail-open')))) {
        await page.locator('#railbtn').click();
      }
      const row = page.locator('.rail .rs[data-rid="livesession"] .rl');
      await row.waitFor({ state: 'visible' });
      await row.click({ button: 'right' });
      const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator('[data-surface="rail"]') });
      await pop.waitFor({ state: 'visible' });
      await pop.locator('[data-surface="rail"] [data-control="dashboardControl"]:not([disabled])').waitFor();
      return pop;
    }
    async function waitRailDrawerClosed() {
      await page.waitForFunction(() => {
        const root = document.documentElement;
        if (root.classList.contains('rail-open')) return false;
        const memo = document.getElementById('memo-pad');
        if (memo) {
          const style = getComputedStyle(memo);
          if (memo.getAttribute('aria-hidden') !== 'true' || style.visibility !== 'hidden' || style.opacity !== '0' || style.pointerEvents !== 'none') return false;
        }
        const scrim = document.getElementById('rscrim');
        if (scrim) {
          const style = getComputedStyle(scrim);
          if (style.display !== 'none' && (style.opacity !== '0' || style.pointerEvents !== 'none')) return false;
        }
        const rail = document.getElementById('rail');
        if (rail && innerWidth < 1600) {
          const style = getComputedStyle(rail);
          if (style.visibility !== 'hidden') return false;
        }
        return true;
      });
    }
    async function closeRail(pop) {
      await pop.locator('.d-sc-close').click();
      await page.waitForFunction(() => !document.querySelector('[data-surface="rail"]'));
      if (await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
        const memoClose = page.locator('#memo-close');
        if (await memoClose.isVisible()) await memoClose.click();
        else await page.locator('#railbtn').click();
      }
      await waitRailDrawerClosed();
      await waitFrames(frame, 2);
    }

    await page.goto(base + '/s/livesession');
    await page.locator('iframe.sframe.on').waitFor();
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForFunction(() => document.readyState === 'complete' && !!window.WsSessionControls && !!window.WsHoldConfirm);
    await frame.locator('#composer').waitFor();
    const trigger = frame.locator('#session-controls-trigger');
    await trigger.waitFor({ state: 'visible' });
    assert.equal(await frame.locator('#wbonly').count(), 0, 'standalone #wbonly is retired');
    assert.equal(await trigger.getAttribute('data-wbonly'), '0');
    assert.equal(await trigger.locator('.d-sc-dot').evaluate(el => getComputedStyle(el).display), 'none', 'dot hidden while OFF');
    assert.equal(await trigger.locator('.d-sc-trigger-count').isHidden(), true, 'count hidden with zero permissions');

    let composer = await openComposer(trigger);
    assert.equal(await frame.locator('#session-controls-trigger').getAttribute('aria-expanded'), 'true');
    assert.equal(await composer.getAttribute('role'), 'dialog');
    assert.match(await composer.locator('.d-sc-heading-text').textContent(), /세션 컨트롤 콘솔/);
    assert.equal(await composer.locator('[data-control="userInputRouter"], [data-control="user_input_router"]').count(), 0,
      'reserved user_input_router stays unrendered');
    assert.match(await composer.locator('.d-sc-count').textContent(), /^0 \/ 5$/);
    // Default all-off state: hidden hints/rows must not render, and the
    // desktop 600px panel and narrow collapsed panel are unobstructed.
    await assertHiddenHonored(composer, 'composer all-off desktop');
    assert.equal(await composer.locator('.d-sc-unavailable').evaluate(el => el.hasAttribute('hidden') && getComputedStyle(el).display === 'none'), true,
      'unavailable hint stays hidden while the session is capable');
    await assertPanelUnobstructed(composer, 'composer all-off desktop');
    const defaultTrigger = await triggerState(trigger);
    assert.equal(defaultTrigger.wbonly, '0');
    assert.equal(defaultTrigger.dotDisplay, 'none');
    assert.equal(defaultTrigger.countHidden, true);
    assert.equal(defaultTrigger.countDisplay, 'none');
    assert.equal(defaultTrigger.countText, '');
    if (shots) {
      await page.screenshot({ path: out('composer-default-desktop-ko-dark.png') });
      await composer.screenshot({ path: out('composer-default-panel-ko-dark.png') });
      await trigger.screenshot({ path: out('composer-default-trigger-ko-dark.png') });
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await frame.waitForFunction(() => {
      const panel = document.querySelector('#session-controls-popover');
      const r = panel && panel.getBoundingClientRect();
      return !!r && r.left >= 0 && r.right <= innerWidth + 1;
    });
    await waitFrames(frame, 2);
    await assertHiddenHonored(composer, 'composer all-off narrow');
    await assertPanelUnobstructed(composer, 'composer all-off narrow');
    const defaultNarrowTrigger = await triggerState(trigger);
    assert.equal(defaultNarrowTrigger.wbonly, '0');
    assert.equal(defaultNarrowTrigger.dotDisplay, 'none');
    assert.equal(defaultNarrowTrigger.countHidden, true);
    assert.equal(defaultNarrowTrigger.countDisplay, 'none');
    if (shots) {
      await page.screenshot({ path: out('composer-default-narrow-ko-dark.png') });
      await composer.screenshot({ path: out('composer-default-narrow-panel-ko-dark.png') });
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    await frame.waitForFunction(() => {
      const panel = document.querySelector('#session-controls-popover');
      const r = panel && panel.getBoundingClientRect();
      return !!r && r.width <= 600 && r.right <= innerWidth + 1;
    });
    await waitFrames(frame, 2);
    const hiring = await waitRow(frame, 'composer', 'hiring');
    await frame.waitForFunction(() => {
      const el = document.querySelector('[data-surface="composer"] [data-control="hiring"]');
      return !!el && !el.disabled;
    });
    assert.equal(await hiring.getAttribute('aria-checked'), 'false');
    const extChat = await waitRow(frame, 'composer', 'extChat');
    await extChat.click();
    await frame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-control="extChat"]').getAttribute('aria-expanded') === 'true');
    const mockPlugin = composer.locator('[data-plugin-id="mock-chat"]');
    const slackPlugin = composer.locator('[data-plugin-id="slack"]');
    await mockPlugin.waitFor({ state: 'visible' });
    await slackPlugin.waitFor({ state: 'visible' });
    assert.match(await slackPlugin.locator('.d-sc-hint').textContent(), /중지됨/);

    // Open the rail right-click menu and verify the shared live owner mirrors both ways.
    let railPop = await openRail();
    let rail = railPop.locator('[data-surface="rail"]');
    await waitRow(page, 'rail', 'dashboardControl');
    await assertHiddenHonored(rail, 'rail all-off');
    assert.equal(await rail.locator('.d-sc-unavailable').evaluate(el => el.hasAttribute('hidden') && getComputedStyle(el).display === 'none'), true,
      'rail unavailable hint stays hidden while the session is capable');

    // Rail toggle updates the composer popover, the composer trigger count, and both restart bands.
    const dcResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings/dashboard-control');
    await rail.locator('[data-control="dashboardControl"]').click();
    assert.deepEqual((await dcResp).request().postDataJSON(), { dashboard_control_access: true });
    await waitChecked(frame, 'composer', 'dashboardControl', true);
    await waitChecked(page, 'rail', 'dashboardControl', true);
    await frame.waitForFunction(() => document.querySelector('#session-controls-trigger .d-sc-trigger-count').textContent === '권한 1');
    assert.equal(await trigger.locator('.d-sc-trigger-count').isHidden(), false);
    assert.match(await composer.locator('[data-restart="dashboardControl"]').textContent(), new RegExp(RESTART_BADGE));
    assert.match(await rail.locator('[data-restart="dashboardControl"]').textContent(), new RegExp(RESTART_BADGE));

    // Composer toggles flow back into the still-open rail panel. The rail
    // popover overlaps the frame, so activate the composer controls by keyboard.
    const convResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await activate(composer.locator('[data-control="convHistory"]'));
    assert.deepEqual((await convResp).request().postDataJSON(), { conv_history_access: true });
    await waitChecked(page, 'rail', 'convHistory', true);
    await waitChecked(frame, 'composer', 'convHistory', true);

    await activate(composer.locator('[data-control="extChat"]'));
    await mockPlugin.waitFor({ state: 'visible' });
    const chatResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await activate(mockPlugin);
    assert.deepEqual((await chatResp).request().postDataJSON(), { ext_chat_access: ['mock-chat'] });
    await frame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-control="extChat"] .d-sc-disclosure').textContent === '1');
    await page.waitForFunction(() => document.querySelector('[data-surface="rail"] [data-control="extChat"] .d-sc-disclosure').textContent === '1');
    await rail.locator('[data-restart="extChat"]').waitFor({ state: 'visible' });
    await composer.locator('[data-restart="extChat"]').waitFor({ state: 'visible' });

    const compResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await rail.locator('[data-control="computerUse"]').click();
    assert.deepEqual((await compResp).request().postDataJSON(), { computer_use_access: true });
    await waitChecked(frame, 'composer', 'computerUse', true);
    await waitChecked(page, 'rail', 'computerUse', true);

    const hireResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/hiring');
    await activate(hiring);
    assert.deepEqual((await hireResp).request().postDataJSON(), { enabled: true });
    await waitChecked(page, 'rail', 'hiring', true);
    await waitChecked(frame, 'composer', 'hiring', true);
    await frame.waitForFunction(() => document.querySelector('.d-sc-count').textContent === '5 / 5');

    // All four restart-sensitive permissions show the uniform badge and Stop now.
    for (const surface of [composer, rail]) {
      assert.equal(await surface.locator('[data-restart]').count(), 4, 'all four restart badges render');
      assert.equal(await surface.locator('.d-sc-restart:not([hidden])').count(), 4);
      assert.equal(await surface.locator('[data-restart="dashboardControl"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-restart="convHistory"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-restart="extChat"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-restart="computerUse"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-stop="dashboardControl"]').textContent(), STOP_NOW);
      assert.equal(await surface.locator('[data-stop="convHistory"]').getAttribute('data-safe'), '1');
    }
    await closeRail(railPop);

    // Whiteboard-only hold gestures in the live composer panel.
    const board = composer.locator('[data-control="whiteboardOnly"]');
    assert.equal(await board.getAttribute('aria-checked'), 'false');
    assert.equal(await board.locator('.d-sc-hint').textContent(), ON_TITLE);
    assert.equal(await board.getAttribute('title'), ON_TITLE);
    const boardSel = '[data-surface="composer"] [data-control="whiteboardOnly"]';
    const boardPath = '/s/livesession/whiteboard-only';

    // Short tap rejects with the activation warning and sends no request.
    await board.click();
    const badge = frame.locator('.d-hold-reject-badge');
    await badge.waitFor({ state: 'visible' });
    assert.equal(await badge.textContent(), ON_REJECT);
    assert.equal(boardPosts.length, 0, 'short tap never posts');

    // Pointer leave cancels a held activation silently before it becomes ready.
    await board.hover();
    await page.mouse.down();
    await waitAttr(frame, boardSel, 'data-hold-state', 'holding');
    const box = await board.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height + 8);
    await waitAttr(frame, boardSel, 'data-hold-state', null);
    await page.mouse.up();
    assert.equal(boardPosts.length, 0, 'cancelled hold never posts');
    assert.equal(await frame.locator('.d-hold-reject-badge').count(), 0, 'cancellation leaves no warning');

    // 500ms hold turns ON; shared surfaces, trigger dot, storage and sidecar row follow.
    const onResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === boardPath);
    await hold(frame, boardSel, {
      duration: 500,
      ready: async () => assert.equal(await board.getAttribute('aria-checked'), 'false')
    });
    assert.deepEqual((await onResp).request().postDataJSON(), { whiteboard_only: true });
    await waitChecked(frame, 'composer', 'whiteboardOnly', true);
    await waitAttr(frame, '#session-controls-trigger', 'data-wbonly', '1');
    assert.notEqual(await trigger.locator('.d-sc-dot').evaluate(el => getComputedStyle(el).display), 'none', 'dot shown while ON');
    await frame.waitForFunction(() => document.documentElement.hasAttribute('data-wb-only'));
    assert.equal(await frame.evaluate(() => localStorage.getItem('ws.dashboard.whiteboardFirst.livesession')), 'on');
    assert.equal(await board.locator('.d-sc-hint').textContent(), OFF_TITLE);
    const sidecar = composer.locator('[data-control="whiteboardSidecar"]');
    await sidecar.waitFor({ state: 'visible' });
    await frame.waitForFunction(() => {
      const el = document.querySelector('[data-surface="composer"] [data-control="whiteboardSidecar"]');
      return !!el && !el.disabled;
    });
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await waitChecked(page, 'rail', 'whiteboardOnly', true);

    // Enable sidecar, then observe busy gating in both surfaces.
    const sidecarResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await activate(sidecar);
    assert.deepEqual((await sidecarResp).request().postDataJSON(), { whiteboard_sidecar: true });
    await waitChecked(frame, 'composer', 'whiteboardSidecar', true);
    await waitChecked(page, 'rail', 'whiteboardSidecar', true);
    await frame.waitForFunction(() => document.querySelector('.d-sc-count').textContent === '5 / 5');
    await closeRail(railPop);

    // Capture Korean dark desktop composer popover + trigger with dot and count.
    await assertHiddenHonored(composer, 'composer enabled desktop');
    await assertPanelUnobstructed(composer, 'composer enabled desktop');
    const enabledTrigger = await triggerState(trigger);
    assert.equal(enabledTrigger.wbonly, '1');
    assert.notEqual(enabledTrigger.dotDisplay, 'none');
    assert.ok(enabledTrigger.dotWidth > 0 && enabledTrigger.dotHeight > 0, 'trigger dot is visible while whiteboard-only is ON');
    assert.equal(enabledTrigger.countHidden, false);
    assert.notEqual(enabledTrigger.countDisplay, 'none');
    assert.equal(enabledTrigger.countText, '권한 5');
    assert.ok(enabledTrigger.countWidth > 0 && enabledTrigger.countHeight > 0, 'trigger permission count is visible');
    if (shots) {
      await page.screenshot({ path: out('composer-desktop-ko-dark.png') });
      await composer.screenshot({ path: out('composer-panel-ko-dark.png') });
      await trigger.screenshot({ path: out('composer-trigger-ko-dark.png') });
    }

    // Busy state disables sidecar with the localized idle hint in both panels.
    S.state.status = 'running';
    await activate(trigger);
    await waitAttr(frame, '#session-controls-trigger', 'aria-expanded', 'false');
    composer = await openComposer(trigger);
    await frame.waitForFunction(() => {
      const el = document.querySelector('[data-surface="composer"] [data-control="whiteboardSidecar"]');
      return !!el && el.disabled && el.querySelector('.d-sc-hint')?.textContent === '세션과 보드가 유휴 상태일 때까지 기다리세요.';
    });
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    assert.equal(await rail.locator('[data-control="whiteboardSidecar"] .d-sc-hint').textContent(), SIDECAR_BUSY);
    assert.equal(await rail.locator('[data-control="whiteboardSidecar"]').isDisabled(), true);

    // Returning idle re-enables sidecar; turning it off posts its own single field.
    await closeRail(railPop);
    S.state.status = 'idle';
    await activate(trigger);
    await waitAttr(frame, '#session-controls-trigger', 'aria-expanded', 'false');
    composer = await openComposer(trigger);
    await frame.waitForFunction(() => {
      const el = document.querySelector('[data-surface="composer"] [data-control="whiteboardSidecar"]');
      return !!el && !el.disabled;
    });
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await waitChecked(page, 'rail', 'whiteboardSidecar', true);
    const sidecarOffResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await activate(composer.locator('[data-control="whiteboardSidecar"]'));
    assert.deepEqual((await sidecarOffResp).request().postDataJSON(), { whiteboard_sidecar: false });
    await waitChecked(frame, 'composer', 'whiteboardSidecar', false);
    await waitChecked(page, 'rail', 'whiteboardSidecar', false);
    await closeRail(railPop);

    // Silent OFF cancellation: leave cancels with no warning and no request.
    const board2 = composer.locator('[data-control="whiteboardOnly"]');
    const beforeOffPosts = boardPosts.length;
    await board2.hover();
    await page.mouse.down();
    await waitAttr(frame, boardSel, 'data-hold-state', 'holding');
    const box2 = await board2.boundingBox();
    await page.mouse.move(box2.x + box2.width / 2, box2.y + box2.height + 8);
    await waitAttr(frame, boardSel, 'data-hold-state', null);
    await page.mouse.up();
    assert.equal(boardPosts.length, beforeOffPosts, 'cancelled OFF hold never posts');
    assert.equal(await frame.locator('.d-hold-reject-badge').count(), 0, 'OFF cancellation stays silent');
    assert.equal(await board2.getAttribute('aria-checked'), 'true');

    // 1500ms hold turns OFF and hides the sidecar sub-row again.
    const offResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === boardPath);
    await hold(frame, boardSel, {
      duration: 1500,
      ready: async () => assert.equal(await board2.getAttribute('aria-checked'), 'true')
    });
    assert.deepEqual((await offResp).request().postDataJSON(), { whiteboard_only: false });
    await waitChecked(frame, 'composer', 'whiteboardOnly', false);
    await waitAttr(frame, '#session-controls-trigger', 'data-wbonly', '0');
    assert.equal(await trigger.locator('.d-sc-dot').evaluate(el => getComputedStyle(el).display), 'none');
    await frame.waitForFunction(() => !document.documentElement.hasAttribute('data-wb-only'));
    assert.equal(await frame.evaluate(() => localStorage.getItem('ws.dashboard.whiteboardFirst.livesession')), null);
    assert.equal(await composer.locator('[data-control="whiteboardSidecar"]').isVisible(), false, 'sidecar hides while whiteboard-only is OFF');
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await waitChecked(page, 'rail', 'whiteboardOnly', false);
    await closeRail(railPop);

    // Narrow responsive composer popover capture.
    await page.setViewportSize({ width: 390, height: 844 });
    await frame.waitForFunction(() => {
      const panel = document.querySelector('#session-controls-popover');
      const r = panel && panel.getBoundingClientRect();
      return !!r && r.left >= 0 && r.right <= innerWidth + 1;
    });
    await waitFrames(frame, 2);
    await assertHiddenHonored(composer, 'composer narrow');
    await assertPanelUnobstructed(composer, 'composer narrow');
    const narrowTrigger = await triggerState(trigger);
    assert.equal(narrowTrigger.wbonly, '0');
    assert.equal(narrowTrigger.dotDisplay, 'none');
    assert.equal(narrowTrigger.countHidden, false);
    assert.equal(narrowTrigger.countText, '권한 5');
    assert.ok(narrowTrigger.footerWidth <= 360, `narrow footer width ${narrowTrigger.footerWidth} should be <= 360`);
    assert.equal(narrowTrigger.countDisplay, 'none', 'trigger count hides at <=360 footer width');
    if (shots) {
      await page.screenshot({ path: out('composer-narrow-ko-dark.png') });
      await frame.locator('#session-controls-popover').screenshot({ path: out('composer-narrow-panel-ko-dark.png') });
    }
    // A wider narrow viewport puts the real footer above 360px; the count returns with positive geometry.
    await page.setViewportSize({ width: 480, height: 844 });
    await frame.waitForFunction(() => {
      const footer = document.querySelector('.composer .cfoot');
      const badge = document.querySelector('#session-controls-trigger .d-sc-trigger-count');
      return !!footer && footer.getBoundingClientRect().width > 360
        && !!badge && getComputedStyle(badge).display !== 'none';
    });
    const wideFooterTrigger = await triggerState(trigger);
    assert.ok(wideFooterTrigger.footerWidth > 360, `wider footer width ${wideFooterTrigger.footerWidth} should be > 360`);
    assert.notEqual(wideFooterTrigger.countDisplay, 'none', 'trigger count shows above 360 footer width');
    assert.ok(wideFooterTrigger.countWidth > 0 && wideFooterTrigger.countHeight > 0, 'visible trigger count has positive geometry');
    await page.setViewportSize({ width: 1440, height: 900 });

    // Rail menu capture with the expanded messenger rows and all restart badges.
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await rail.locator('[data-control="extChat"]').click();
    await rail.locator('[data-plugin-id="mock-chat"]').waitFor({ state: 'visible' });
    if (shots) {
      await page.screenshot({ path: out('rail-ko-dark.png') });
      await rail.screenshot({ path: out('rail-panel-ko-dark.png') });
    }

    // Stop now from the composer with safe stop posts safe_only and clears all bands.
    const stopResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/stop');
    await activate(composer.locator('[data-stop="dashboardControl"]'));
    assert.deepEqual((await stopResp).request().postDataJSON(), { safe_only: true });
    await frame.waitForFunction(() => document.querySelectorAll('[data-surface="composer"] .d-sc-restart:not([hidden])').length === 0);
    await page.waitForFunction(() => document.querySelectorAll('[data-surface="rail"] .d-sc-restart:not([hidden])').length === 0);

    // Closing the rail menu destroys its panel; Escape closes the composer
    // popover and restores aria-expanded.
    await closeRail(railPop);
    assert.equal(await page.locator('[data-surface="rail"]').count(), 0, 'closing the rail menu destroys its panel');
    await frame.locator('[data-control="convHistory"]').press('Escape');
    await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));
    assert.equal(await trigger.getAttribute('aria-expanded'), 'false');

    // Switching sessions leaves no controls behind.
    await page.goto(base + '/s/boardsession');
    await page.locator('iframe.sframe.on').waitFor();
    const childFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await childFrame.locator('#composer').waitFor();
    await page.waitForFunction(() => !document.querySelector('.d-sc-popover, [data-surface="composer"], [data-surface="rail"], .d-session-controls'));
    assert.equal(await childFrame.locator('#session-controls-trigger, #session-controls-popover, .d-session-controls').count(), 0,
      'child session has no shared controls');

    assert.deepEqual(errors, [], 'page errors');
    console.log('session controls console browser QA passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
