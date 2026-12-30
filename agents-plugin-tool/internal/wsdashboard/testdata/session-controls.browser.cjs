// Run by TestSessionControlsBrowser against an isolated page fixture.
// argv: <base> <shots dir|""> <desktop|phone>
// Exercises the shared Layout B session controls console across the composer
// popover and rail right-click menu with synchronized live state, hold-to-
// confirm whiteboard-only gestures (500ms ON / 1500ms OFF and cancellation),
// sidecar gating and busy state, hiring, restart badges, Stop now, and cleanup.
// Live Sidecar, workflow mode, mode reset and banner Apply need a 500ms hold.
// Delegation, its reset and New Session draft changes take one click.
// The same holds then run by touch at phone size (session-controls-touch.cjs).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { hold } = require('./hold-gestures.cjs');
const { runPhoneTouch } = require('./session-controls-touch.cjs');
const [base, shots, pass] = process.argv.slice(2);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const CHOICES = {
  harnesses: [{
    harness: 'claude', lead: true, available: true,
    whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true,
    user_message_pre_router: true, workflow_mode: true, workflow_prefer_subagent: true,
    // Realistic remote support: os is omitempty, so one profile omits it.
    computer_use_remote_access: true,
    computer_use_remote_profiles: [{ name: 'wsl-build', host: 'pc.lan', os: 'windows' }, { name: 'mac-mini', host: 'mini.lan' }],
    models: [{ id: 'claude-opus-4-7' }], efforts: ['low', 'high'],
    permission_modes: ['auto', 'plan'], permission_levels: LEVELS
  }],
  last: { harness: 'claude' }
};
let supportPreRouter = true;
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
const HOLD_HINT = '길게 눌러 실행';
const SIDECAR_SEL = '[data-surface="composer"] [data-control="whiteboardSidecar"]';
const RAIL_SIDECAR_SEL = '[data-surface="rail"] [data-control="whiteboardSidecar"]';
const APPLY_SEL = '[data-workflow-mode-banner] button[data-wm-act="apply"]';
const APPLY_PATH = '/agents/livesession/apply-workflow-mode';
const WORKFLOW_PATH = '/agents/livesession/workflow-settings';
const WORKFLOW_WRITES = [
  { workflow_mode: 'vanilla' }, { workflow_prefer_subagent: 'off' },
  { workflow_mode: '' }, { workflow_prefer_subagent: '' }
];

function out(name) { return shots ? path.join(shots, name) : undefined; }

function browserErrors(page, state) {
  const errors = [];
  page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
  page.on('console', msg => {
    if (msg.type() !== 'error') return;
    const url = msg.location().url.split('?')[0];
    // The desktop rollback probe deliberately serves one pre-router 404.
    if (state?.preRouterStatus === 404 && url === base + '/s/livesession/pre-router' && /^Failed to load resource: .*\b404\b/.test(msg.text())) return;
    errors.push([url, msg.text()]);
  });
  return errors;
}

// Both passes drive the same live composer, with real mouse or touch input.
// The banner takes its state from a fresh agent read after each write.
async function workflowCase(frame, S, tap, holdMode) {
  const panel = '[data-surface="composer"] ';
  const mode = panel + '[data-control="workflowMode"]';
  const vanilla = mode + ' [data-workflow-mode="vanilla"]';
  const wsflow = mode + ' [data-workflow-mode="wsflow"]';
  const resetMode = panel + '[data-workflow-reset="mode"]';
  const posture = panel + '[data-control="workflowPreferSubagent"]';
  const resetPosture = panel + '[data-workflow-reset="posture"]';
  const banner = frame.locator('[data-workflow-mode-banner]');
  const hint = frame.locator('.d-hold-reject-badge');
  const otherWrites = () => [...S.posts, ...S.boardPosts, ...S.preRouterPosts];
  const before = otherWrites();

  async function checkControls(overridden) {
    await frame.locator(wsflow + '[aria-pressed="' + !overridden + '"]').waitFor();
    await frame.locator(vanilla + '[aria-pressed="' + overridden + '"]').waitFor();
    await frame.locator(posture + '[aria-checked="' + !overridden + '"]:enabled').waitFor();
    for (const selector of [resetMode, resetPosture]) {
      const reset = frame.locator(selector + (overridden ? ':enabled' : ':disabled'));
      await reset.waitFor();
      assert.doesNotMatch(await reset.textContent(), /\bjs\.|\{0\}/, 'workspace default must be localized');
    }
    for (const group of [mode, panel + '.d-sc-workflow-posture']) {
      assert.equal(await frame.locator(group + ' .d-sc-workflow-override').isVisible(), overridden, group);
    }
  }

  await checkControls(false);
  assert.equal(await banner.count(), 0);
  for (const reset of [false, true]) {
    const target = reset ? 'wsflow' : 'vanilla';
    const selector = reset ? resetMode : vanilla;
    const prior = WORKFLOW_WRITES.slice(0, reset ? 2 : 0);
    await tap(selector);
    await hint.waitFor();
    assert.equal(await hint.textContent(), HOLD_HINT);
    await frame.locator(selector).blur();
    await hint.waitFor({ state: 'detached' });
    assert.deepEqual(S.workflowPosts, prior, 'short press cannot change mode');
    if (reset && shots) {
      await frame.locator(panel + '.d-sc-workflow').scrollIntoViewIfNeeded();
      await frame.page().screenshot({ path: out('workflow-' + pass + '-ko-dark.png') });
    }
    await holdMode(selector, prior);
    await frame.locator(APPLY_SEL + ':disabled').waitFor();
    assert.equal(await banner.getAttribute('data-workflow-mode-effective'), target);
    assert.equal(await frame.locator(reset ? wsflow : vanilla).getAttribute('aria-pressed'), 'true');
    assert.equal(await frame.locator(posture).getAttribute('aria-checked'), String(!reset), 'changing mode preserves posture');
    assert.equal(await banner.getAttribute('data-workflow-mode-applied'), reset ? 'vanilla' : 'wsflow');
    assert.deepEqual(S.workflowPosts, WORKFLOW_WRITES.slice(0, prior.length + 1));
    assert.deepEqual(S.applyPosts, [], 'the panel already queued rotation');

    // Finish rotation in the fixture. The posture write triggers another
    // authoritative read, which must retire the stale banner without Apply.
    S.state.workflow_mode_applied = target;
    delete S.state.workflow_mode_stale;
    delete S.state.compacting;
    await tap(reset ? resetPosture : posture);
    await checkControls(!reset);
    await banner.waitFor({ state: 'detached' });
    assert.deepEqual(S.workflowPosts, WORKFLOW_WRITES.slice(0, prior.length + 2));
  }
  assert.deepEqual(otherWrites(), before, 'workflow writes bypass ordinary settings');
  assert.deepEqual(S.applyPosts, [], 'no automatic Apply requests');
  console.log(pass + ' workflow-settings ' + JSON.stringify(S.workflowPosts));
}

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
        workflow_mode_applied: 'wsflow', workflow_mode_effective: 'wsflow', workflow_mode_workspace: 'wsflow',
        workflow_prefer_subagent: 'on', workflow_prefer_subagent_workspace: 'on',
        whiteboard_only: false, whiteboard_only_rev: 1,
        user_message_pre_router: false, user_message_pre_router_rev: 1,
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
      preRouterStatus: 0,
      posts: [], boardPosts: [], preRouterPosts: [],
      workflowPosts: [], applyPosts: [], applyGate: null
    };
    const posts = S.posts, boardPosts = S.boardPosts, preRouterPosts = S.preRouterPosts;
    const sidecarPosts = () => posts.filter(item => 'whiteboard_sidecar' in item.body).map(item => item.body);
    const reads = [], writes = [];
    const inherited = { key: 'prepare.mode', value: 'shadow', source_scope: 'project' };
    let entry = inherited;
    async function prepareCase(scope, surface, tap) {
      const selector = `[data-surface="${surface}"] [data-control="prepareMode"]`;
      const control = scope.locator(selector);
      const gear = '#rail .r-config-gear[data-scope-entry="session"]';
      const worktree = await control.page().locator(gear + '[data-settings-target="livesession"]').getAttribute('data-settings-worktree');
      assert.ok(worktree);
      assert.notEqual(await control.page().locator(gear).first().getAttribute('data-settings-worktree'), worktree, 'first gear belongs to another workspace');
      const context = { session: 'livesession', worktree };
      const binding = { scope: 'session', target: 'livesession' };
      const payload = { ...binding, context, key: 'prepare.mode' };
      const reset = '[data-prepare-reset]';
      async function selected(mode, own) {
        await control.locator(`[data-prepare-mode="${mode}"][aria-checked="true"][aria-disabled="false"]`).waitFor();
        assert.equal(await control.locator('[role="radio"][aria-checked="true"]').count(), 1);
        assert.equal(await control.locator('.d-sc-prepare-source').getAttribute('data-overridden'), own ? '1' : '0');
        assert.equal(await control.locator(reset).isVisible(), own);
      }

      await selected('shadow', false);
      assert.deepEqual(reads.splice(0), [{ ...binding, ...context }], surface + ' reads its own session gear');
      await tap(selector + ' [data-prepare-mode="warn"]');
      await selected('warn', true);
      assert.deepEqual(writes.splice(0), [{ path: '/api/config/set', body: { ...payload, value: 'warn' } }]);
      await control.locator('[role="status"]').waitFor();
      const layout = await control.evaluate(el => {
        const panel = el.closest('[data-surface]');
        const head = el.querySelector('.d-sc-workflow-heading');
        const bar = el.querySelector('[role="radiogroup"]');
        const parts = ['.d-sc-name', '.lmenu-q', '.d-sc-prepare-source'].map(sel => head.querySelector(sel).getBoundingClientRect());
        const buttons = [...bar.querySelectorAll('[role="radio"]')];
        const rects = buttons.map(b => b.getBoundingClientRect());
        const box = panel.getBoundingClientRect();
        // A reset beside the description must not squeeze it: it stays on one
        // line where the footer is wide enough, else it takes the whole footer.
        const foot = el.querySelector('.d-sc-prepare-foot');
        const description = foot.querySelector('.d-sc-hint');
        const shown = description.getBoundingClientRect();
        // flex-basis would override the width, so lift both while measuring.
        description.style.cssText = 'flex: none; width: max-content';
        const oneLine = description.getBoundingClientRect();
        description.style.cssText = '';
        const footWidth = foot.getBoundingClientRect().width;
        return {
          descriptionUsesWidth: oneLine.width <= footWidth ? shown.height <= oneLine.height : shown.width >= footWidth - 1,
          leftColumn: panel.querySelector('.d-sc-column').contains(el),
          titleRow: Math.max(...parts.map(r => r.top)) < Math.min(...parts.map(r => r.bottom)),
          choicesBelow: rects.every((r, i) => r.top >= head.getBoundingClientRect().bottom &&
            r.top === rects[0].top && r.width > 0 && r.height > 0 && (!i || r.left >= rects[i - 1].right)),
          modes: buttons.map(b => b.dataset.prepareMode),
          fits: box.left >= -1 && box.right <= innerWidth + 1 &&
            [panel, el, head, bar, ...buttons].every(n => n.scrollWidth <= n.clientWidth + 1)
        };
      });
      assert.deepEqual(layout, { descriptionUsesWidth: true, leftColumn: true, titleRow: true, choicesBelow: true,
        modes: ['off', 'shadow', 'warn', 'enforce'], fits: true }, pass + ' ' + surface);
      if (shots) await control.screenshot({ path: out(`prepare-${surface}-${pass}-ko-dark.png`) });
      await tap(selector + ' ' + reset);
      await selected('shadow', false);
      assert.deepEqual(writes.splice(0), [{ path: '/api/config/reset', body: payload }]);
      console.log(pass + ' ' + surface + ' prepare.mode layout, session gear, set and reset passed');
    }
    const serve = async route => {
      const req = route.request(), url = new URL(req.url());
      if (url.origin !== base) return route.abort();
      const p = url.pathname, m = req.method();
      // The shell polls these services even though the page fixture has no providers.
      if (m === 'GET') {
        if (p === '/api/locks') return route.fulfill({ json: { hosts: [], active: [], queued: [], history: [] } });
        if (p === '/api/alerts/history') return route.fulfill({ json: { rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: [] } });
        if (p === '/tracker/stores') return route.fulfill({ json: { rev: 1, stores: [] } });
        if (p === '/api/config/tier-routing') return route.fulfill({ json: { badges: {}, tier_badges: {} } });
        if (p === '/api/config/snapshot' && ['global', 'project'].includes(url.searchParams.get('scope'))) return route.fulfill({ json: { entries: [] } });
        if (p.endsWith('/exec/changes')) return route.fulfill({ json: { cursor: 'empty', reset: true, upserts: [], removed: [] } });
        if (p.endsWith('/user-commands')) return route.fulfill({ json: { commands: [] } });
        if (/^\/s\/[^/]+\/(exec\/jobs|composer-exec|cron)$/.test(p)) return route.fulfill({ json: { jobs: [], enabled: false } });
      }
      if (p === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
      if (p === '/support/choices') {
        const choices = JSON.parse(JSON.stringify(CHOICES));
        if (!supportPreRouter) for (const h of choices.harnesses) h.user_message_pre_router = false;
        return route.fulfill({ json: choices, headers: { 'Cache-Control': 'no-store' } });
      }
      if (p === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: PLUGINS } });
      if (p === '/api/http-auth/slots') {
        const slots = Array.from({ length: 9 }, (_, i) => ({
          id: 'immutable-' + i, slot: i === 8 ? 'other' : 'match-' + i,
          target_url: 'https://api.example.org/' + i, auth_method: 'bearer', visibility: 'explicit-grant'
        }));
        return route.fulfill({ json: { slots } });
      }
      if (p === '/agents/livesession' && m === 'GET') return route.fulfill({ json: S.state });
      if (p === '/agents/boardsession' && m === 'GET') return route.fulfill({ json: S.child });
      if (p === '/agents/livesession/settings' && m === 'POST') {
        const body = req.postDataJSON();
        posts.push({ path: p, body });
        // Daemon contract: the remote pair moves together. A profile-only
        // write, a non-boolean access or an unoffered profile is a 400.
        if ('computer_use_remote_access' in body || 'computer_use_remote_profile' in body) {
          const offered = CHOICES.harnesses[0].computer_use_remote_profiles.map(p => p.name);
          const access = body.computer_use_remote_access;
          if (typeof access !== 'boolean') return route.fulfill({ status: 400, body: 'computer_use_remote_access must be a boolean' });
          if (access && !offered.includes(body.computer_use_remote_profile)) {
            return route.fulfill({ status: 400, body: 'unknown computer_use_remote_profile' });
          }
          if (!access && 'computer_use_remote_profile' in body) return route.fulfill({ status: 400, body: 'profile with access false' });
          if (access) {
            S.state.computer_use_remote_access = true;
            S.state.computer_use_remote_profile = body.computer_use_remote_profile;
          } else {
            delete S.state.computer_use_remote_access;
            delete S.state.computer_use_remote_profile;
          }
        }
        for (const key of ['whiteboard_sidecar', 'conv_history_access', 'ext_chat_access', 'computer_use_access', 'curl_slot_grants']) {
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
        if (S.state.computer_use_remote_access) S.state.computer_use_remote_access_effective = true;
        else delete S.state.computer_use_remote_access_effective;
        return route.fulfill({ json: S.state });
      }
      if (p === WORKFLOW_PATH && m === 'POST') {
        const body = req.postDataJSON();
        S.workflowPosts.push(body);
        const st = S.state;
        if ('workflow_mode' in body) {
          const target = body.workflow_mode || st.workflow_mode_workspace;
          st.workflow_mode_effective = target;
          st.workflow_mode_session_override = !!body.workflow_mode;
          st.workflow_mode_stale = st.compacting = true;
          return route.fulfill({ json: { ok: true, workflow_mode: {
            status: 'queued', from_mode: st.workflow_mode_applied, to_mode: target
          } } });
        }
        st.workflow_prefer_subagent = body.workflow_prefer_subagent || st.workflow_prefer_subagent_workspace;
        st.workflow_prefer_subagent_session_override = !!body.workflow_prefer_subagent;
        return route.fulfill({ json: { ok: true, workflow_prefer_subagent: st.workflow_prefer_subagent } });
      }
      if (m === 'GET' && p === '/api/config/snapshot' && url.searchParams.get('scope') === 'session') {
        reads.push(Object.fromEntries(url.searchParams));
        return route.fulfill({ json: { entries: [entry] } });
      }
      if (m === 'POST' && (p === '/api/config/set' || p === '/api/config/reset')) {
        const body = req.postDataJSON();
        assert.equal(body.key, 'prepare.mode', 'unexpected config write');
        writes.push({ path: p, body });
        entry = p.endsWith('/set') ? { key: body.key, value: body.value, source_scope: 'session' } : inherited;
        return route.fulfill({ json: { entry } });
      }
      if (p === APPLY_PATH && m === 'POST') {
        S.applyPosts.push(req.postDataJSON());
        await S.applyGate;
        return route.fulfill({ json: { ok: true, status: 'already_applied' } });
      }
      if (p === '/s/livesession/whiteboard-only' && m === 'POST') {
        const body = req.postDataJSON();
        boardPosts.push({ path: p, body });
        S.state.whiteboard_only = !!body.whiteboard_only;
        S.state.whiteboard_only_rev += 1;
        return route.fulfill({ json: { whiteboard_only: S.state.whiteboard_only, whiteboard_only_rev: S.state.whiteboard_only_rev } });
      }
      if (p === '/s/livesession/pre-router' && m === 'POST') {
        const body = req.postDataJSON();
        preRouterPosts.push({ path: p, body });
        if (S.preRouterStatus) return route.fulfill({ status: S.preRouterStatus, body: 'pre-router unavailable' });
        S.state.user_message_pre_router = !!body.user_message_pre_router;
        S.state.user_message_pre_router_rev += 1;
        return route.fulfill({ json: { user_message_pre_router: S.state.user_message_pre_router, user_message_pre_router_rev: S.state.user_message_pre_router_rev } });
      }
      if (p === '/s/livesession/hiring' && m === 'GET') return route.fulfill({ json: S.hiring });
      if (p === '/s/livesession/hiring' && m === 'POST') {
        const body = req.postDataJSON();
        posts.push({ path: p, body });
        S.hiring = { enabled: !!body.enabled, hired: false, locked: '' };
        return route.fulfill({ json: S.hiring });
      }
      return route.continue();
    };
    if (pass === 'phone') {
      await context.close();
      await runPhoneTouch({ base, shots, S, serve, APPLY_PATH, workflowCase, prepareCase, browserErrors });
      assert.deepEqual(writes, [], 'no late phone config writes');
      assert.deepEqual(S.workflowPosts, WORKFLOW_WRITES, 'no late phone workflow writes');
      console.log('session controls phone touch QA passed');
      return;
    }
    await context.route('**/*', serve);

    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = browserErrors(page, S);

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
    // Stops an armed hold half way for inspection: the 500ms confirm timer is
    // withheld and the fill animation paused, so a slow screenshot cannot race
    // the confirmation. Leaving the control then cancels without confirming.
    async function inspectMidHold(scope, selector, inspect) {
      const button = scope.locator(selector), owner = button.page();
      await scope.evaluate(() => {
        const original = window.setTimeout;
        window.setTimeout = (fn, delay, ...args) => delay === 500 ? 0 : original.call(window, fn, delay, ...args);
        window.holdRestore = () => { window.setTimeout = original; delete window.holdRestore; };
      });
      try {
        await button.hover();
        await owner.mouse.down();
        await waitAttr(scope, selector, 'data-hold-state', 'holding');
        const fill = await button.evaluate(el => {
          const animation = el.getAnimations({ subtree: true })
            .find(a => a.effect.target === el && a.effect.pseudoElement === '::before');
          animation.pause();
          animation.currentTime = 250;
          return new DOMMatrix(getComputedStyle(el, '::before').transform).a;
        });
        assert.ok(fill > .3 && fill < .7, `${selector} fill is half way: ${fill}`);
        await inspect(button);
        const box = await button.boundingBox();
        await owner.mouse.move(box.x + box.width / 2, box.y + box.height + 8);
        await waitAttr(scope, selector, 'data-hold-state', null);
        await owner.mouse.up();
      } finally {
        await scope.evaluate(() => window.holdRestore());
      }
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
    const checkedWidths = new Set();
    async function fitsViewport(locator) {
      const box = await locator.evaluate(el => ({
        ...el.getBoundingClientRect().toJSON(), innerWidth, innerHeight, scrollWidth: el.scrollWidth, clientWidth: el.clientWidth
      }));
      assert.ok(box.width > 0 && box.height > 0 && box.left >= 0 && box.top >= 0 &&
        box.right <= box.innerWidth + 1 && box.bottom <= box.innerHeight + 1 && box.scrollWidth <= box.clientWidth + 1,
      String(locator) + ' fits the viewport without horizontal overflow ' + JSON.stringify(box));
    }
    async function checkHelp(pop) {
      assert.equal(await pop.locator('button button, [title], [aria-description]').count(), 0);
      const toggle = pop.locator('[data-control="dashboardControl"]');
      const row = toggle.locator('..');
      const q = row.locator('.lmenu-q'), tip = row.locator('[role="tooltip"]');
      assert.equal(await q.getAttribute('aria-describedby'), await tip.getAttribute('id'));
      await q.hover();
      await tip.waitFor();
      await fitsViewport(tip);
      await page.keyboard.press('Escape');
      await tip.waitFor({ state: 'hidden' });
      assert.ok(await pop.isVisible());
      await page.mouse.move(0, 0);
      await toggle.focus();
      await page.keyboard.press('Shift+Tab');
      await tip.waitFor();
      assert.ok(await q.evaluate(el => el.matches(':focus-visible')));
      await q.click();
      await page.mouse.move(0, 0);
      await fitsViewport(tip);
      await page.keyboard.press('Escape');
      await tip.waitFor({ state: 'hidden' });
      assert.ok(await pop.isVisible());
    }
    async function checkCurlEscape(panel) {
      const expand = panel.locator('.d-sc-curl-expand');
      await expand.click();
      const filter = panel.locator('.d-sc-curl-filter');
      await filter.fill('match');
      const rows = panel.locator('.d-sc-curl-list .d-sc-row:visible');
      assert.equal(await rows.count(), 8);
      const first = rows.first(), tip = first.locator('[role="tooltip"]');
      await first.locator('.lmenu-q').hover();
      await tip.waitFor();
      assert.equal(await tip.textContent(), 'immutable-0');
      await fitsViewport(tip);
      assert.ok(await tip.evaluate(el => {
        const list = el.closest('.d-sc-curl-list');
        const box = el.getBoundingClientRect();
        const bounds = list.getBoundingClientRect();
        if (box.top >= bounds.top || list.scrollHeight <= list.clientHeight) return false;
        for (let p = el.parentElement; p; p = p.parentElement) {
          if (getComputedStyle(p).maskImage !== 'none') return false;
        }
        return el.contains(document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2));
      }), 'the fixed slot ID is unobstructed above the scrolling list');

      // Keep focus in the search field while the tooltip is hovered. These
      // real keys go through the rail window capture listener first.
      await page.keyboard.press('Escape');
      await tip.waitFor({ state: 'hidden' });
      assert.ok(await panel.isVisible());
      assert.equal(await filter.inputValue(), 'match');
      await page.keyboard.press('Escape');
      assert.ok(await panel.isVisible());
      assert.equal(await filter.inputValue(), '');
      assert.ok(await filter.evaluate(el => document.activeElement === el));
      assert.equal(await rows.count(), 9);
      await expand.click();
    }
    async function openRail() {
      const width = page.viewportSize().width;
      const audit = !checkedWidths.has(width);
      const issues = [];
      const onConsole = msg => { if (msg.type() === 'error') issues.push(msg.text()); };
      const onError = err => issues.push(err.message);
      if (audit) {
        page.on('console', onConsole);
        page.on('pageerror', onError);
      }
      if (!(await page.locator('html').evaluate(el => el.classList.contains('rail-open')))) {
        await page.locator('#railbtn').click();
      }
      // Fold the other folder so the quick-menu audit keeps its original narrow-screen anchor.
      if (audit && width === 390) await page.locator('#rail .rws:has(.rs[data-rid="boardsession"]) .wstog').click();
      const row = page.locator('.rail .rs[data-rid="livesession"] .rl');
      await row.waitFor({ state: 'visible' });
      await row.click({ button: 'right' });
      const quick = page.locator('.rpop.rmenu:not([hidden])');
      const launch = quick.locator('.lmenu-open-console');
      await launch.waitFor();
      assert.equal(await quick.locator('.d-session-controls, .lmenu-setup, [title], [aria-description]').count(), 0);
      assert.equal(await quick.locator('.spact[data-safe]').count(), 1);
      const original = await page.locator('html').getAttribute('data-theme');
      if (audit) for (const theme of ['dark', 'light']) {
        await page.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
        await fitsViewport(quick);
      }
      await launch.click();
      await quick.waitFor({ state: 'hidden' });
      const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator('[data-surface="rail"]') });
      await pop.waitFor({ state: 'visible' });
      await pop.locator('[data-surface="rail"] [data-control="dashboardControl"]:not([disabled])').waitFor();
      if (audit) {
        for (const theme of ['light', 'dark']) {
          await page.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
          await fitsViewport(pop);
          await checkHelp(pop);
        }
        await page.evaluate(theme => {
          if (theme === null) document.documentElement.removeAttribute('data-theme');
          else document.documentElement.dataset.theme = theme;
        }, original);
        page.off('console', onConsole);
        page.off('pageerror', onError);
        assert.deepEqual(issues, [], 'menu and console console.error or pageerror');
        checkedWidths.add(width);
        console.log('menu, console and tooltip passed at ' + width + 'px in light and dark, zero errors');
      }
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
    assert.equal(await trigger.getAttribute('title'), null);
    assert.equal(await trigger.getAttribute('data-wbonly'), '0');
    assert.equal(await trigger.getAttribute('data-pre-router'), '0');
    assert.equal(await trigger.getAttribute('data-pre-router-rev'), '1');
    assert.equal(await trigger.locator('.d-sc-dot').evaluate(el => getComputedStyle(el).display), 'none', 'dot hidden while OFF');
    assert.equal(await trigger.locator('.d-sc-trigger-count').isHidden(), true, 'count hidden with zero permissions');

    let composer = await openComposer(trigger);
    assert.equal(await frame.locator('#session-controls-trigger').getAttribute('aria-expanded'), 'true');
    assert.equal(await composer.getAttribute('role'), 'dialog');
    assert.match(await composer.locator('.d-sc-heading-text').textContent(), /세션 컨트롤 콘솔/);
    assert.equal(await composer.locator('button button, [title], [aria-description]').count(), 0);
    const preCard = composer.locator('[data-control="userMessagePreRouter"]');
    await preCard.waitFor({ state: 'visible' });
    const prePlacement = await composer.evaluate(el => {
      const modes = el.querySelectorAll('.d-sc-column')[0];
      const row = modes && modes.querySelector('[data-control="userMessagePreRouter"]')?.parentElement;
      return {
        last: !!row && modes.lastElementChild === row,
        label: row && row.querySelector('.d-sc-name') ? row.querySelector('.d-sc-name').textContent : '',
        hint: row && row.querySelector('.lmenu-tooltip') ? row.querySelector('.lmenu-tooltip').textContent : ''
      };
    });
    assert.equal(prePlacement.last, true, 'pre-router card sits at the bottom of the left modes column');
    assert.equal(prePlacement.label, '사전 라우터');
    assert.match(prePlacement.hint, /읽기 전용/);
    assert.equal(await preCard.getAttribute('aria-checked'), 'false', 'pre-router starts OFF');
    assert.equal(await composer.locator('[data-control="userInputRouter"], [data-control="user_input_router"]').count(), 0,
      'legacy reserved slot stays unrendered');
    assert.match(await composer.locator('.d-sc-count').textContent(), /^0 \/ 7$/);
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
    await prepareCase(frame, 'composer', selector => frame.locator(selector).click());
    await workflowCase(frame, S, selector => frame.locator(selector).click(), async (selector, prior) => {
      const button = frame.locator(selector);
      await button.hover();
      await page.mouse.down();
      await waitAttr(frame, selector, 'data-hold-state', 'ready');
      assert.equal(await button.evaluate(el => el.style.getPropertyValue('--d-hold-dur')), '500ms');
      assert.deepEqual(S.workflowPosts, prior, 'no mode change before release');
      await page.mouse.up();
    });

    // Pre-router toggles independently while whiteboard-only stays OFF.
    await frame.waitForFunction(() => {
      const el = document.querySelector('[data-surface="composer"] [data-control="userMessagePreRouter"]');
      return !!el && !el.hidden && !el.disabled;
    });
    const preOnResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/pre-router');
    await activate(composer.locator('[data-control="userMessagePreRouter"]'));
    assert.deepEqual((await preOnResp).request().postDataJSON(), { user_message_pre_router: true });
    await waitChecked(frame, 'composer', 'userMessagePreRouter', true);
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router', '1');
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router-rev', '2');
    assert.equal(await trigger.getAttribute('data-wbonly'), '0', 'pre-router toggles with whiteboard-only OFF');
    assert.equal(await composer.locator('[data-control="whiteboardOnly"]').getAttribute('aria-checked'), 'false');
    assert.equal(await composer.locator('[data-control="whiteboardSidecar"]').isVisible(), false, 'sidecar stays hidden while whiteboard-only is OFF');
    assert.equal(await composer.locator('.d-sc-restart:not([hidden])').count(), 0, 'pre-router adds no restart prompt');
    assert.equal(await composer.locator('[data-restart]').count(), 0, 'pre-router adds no restart badge');
    assert.equal(await composer.locator('.d-sc-chips .d-sc-chip').last().textContent(), '사전 라우터');
    if (shots) {
      await page.screenshot({ path: out('composer-prerouter-desktop-ko-dark.png') });
      await composer.screenshot({ path: out('composer-prerouter-panel-ko-dark.png') });
      await trigger.screenshot({ path: out('composer-prerouter-trigger-ko-dark.png') });
    }
    const hiring = await waitRow(frame, 'composer', 'hiring');
    await frame.waitForFunction(() => {
      const el = document.querySelector('[data-surface="composer"] [data-control="hiring"]');
      return !!el && !el.disabled;
    });
    assert.equal(await hiring.getAttribute('aria-checked'), 'false');
    async function checkRowAlignment(child, parent) {
      const right = el => el.getBoundingClientRect().right;
      assert.equal(await child.evaluate(right), await parent.evaluate(right), 'sub-row right edge');
    }
    const extChat = await waitRow(frame, 'composer', 'extChat');
    await extChat.click();
    await frame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-control="extChat"]').getAttribute('aria-expanded') === 'true');
    const mockPlugin = composer.locator('[data-plugin-id="mock-chat"]');
    const slackPlugin = composer.locator('[data-plugin-id="slack"]');
    await mockPlugin.waitFor({ state: 'visible' });
    await slackPlugin.waitFor({ state: 'visible' });
    await checkRowAlignment(slackPlugin, extChat);
    assert.match(await slackPlugin.locator('..').locator('.d-sc-hint').textContent(), /중지됨/);

    // Open the rail right-click menu and verify the shared live owner mirrors both ways.
    let railPop = await openRail();
    let rail = railPop.locator('[data-surface="rail"]');
    await prepareCase(page, 'rail', selector => page.locator(selector).click());
    await waitRow(page, 'rail', 'dashboardControl');
    await rail.locator('[data-workflow-mode="wsflow"][aria-pressed="true"]').waitFor();
    await waitChecked(page, 'rail', 'workflowPreferSubagent', true);
    const railPre = rail.locator('[data-control="userMessagePreRouter"]');
    await railPre.waitFor({ state: 'visible' });
    await waitChecked(page, 'rail', 'userMessagePreRouter', true);
    const railPreOff = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/pre-router');
    await railPre.click();
    assert.deepEqual((await railPreOff).request().postDataJSON(), { user_message_pre_router: false });
    await waitChecked(frame, 'composer', 'userMessagePreRouter', false);
    await waitChecked(page, 'rail', 'userMessagePreRouter', false);
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router', '0');
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router-rev', '3');
    assert.equal(await trigger.getAttribute('data-wbonly'), '0', 'rail pre-router toggle leaves whiteboard-only OFF');
    const compPreOn = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/pre-router');
    await activate(composer.locator('[data-control="userMessagePreRouter"]'));
    assert.deepEqual((await compPreOn).request().postDataJSON(), { user_message_pre_router: true });
    await waitChecked(frame, 'composer', 'userMessagePreRouter', true);
    await waitChecked(page, 'rail', 'userMessagePreRouter', true);
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router', '1');
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router-rev', '4');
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

    assert.equal(await rail.locator('[data-control="curlAccess"]').count(), 0);
    const expandSlots = rail.locator('.d-sc-curl-expand');
    await expandSlots.click();
    const curlResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await rail.locator('[data-curl-slot="immutable-0"]:enabled').click();
    assert.deepEqual((await curlResp).request().postDataJSON(), { curl_slot_grants: ['immutable-0'] });
    for (const surface of [composer, rail]) {
      await surface.locator('[data-curl-slot="immutable-0"][aria-checked="true"]:enabled').waitFor({ state: 'attached' });
      assert.equal(await surface.locator('[data-restart="curlSlotGrants"]').count(), 0);
    }
    await expandSlots.click();
    await checkCurlEscape(rail);

    const hireResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/s/livesession/hiring');
    await activate(hiring);
    assert.deepEqual((await hireResp).request().postDataJSON(), { enabled: true });
    await waitChecked(page, 'rail', 'hiring', true);
    await waitChecked(frame, 'composer', 'hiring', true);
    await frame.waitForFunction(() => document.querySelector('.d-sc-count').textContent === '6 / 7');

    // All four restart-sensitive permissions show the uniform badge and Stop now.
    for (const surface of [composer, rail]) {
      assert.equal(await surface.locator('[data-restart]').count(), 4, 'all four restart badges render');
      assert.equal(await surface.locator('.d-sc-restart:not([hidden])').count(), 4);
      assert.equal(await surface.locator('[data-restart="dashboardControl"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-restart="convHistory"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-restart="extChat"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-restart="computerUse"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-stop="dashboardControl"]').textContent(), STOP_NOW);
      assert.equal(await surface.locator('[data-stop]').count(), 1);
      assert.equal(await surface.locator('[data-stop]').getAttribute('data-safe'), '1');
    }

    // Remote Computer Use: a pick only selects, enable and rebind send the
    // access/profile pair, and off sends access false alone (server clears both).
    const settingsPost = r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings';
    const remoteRow = rail.locator('[data-control="computerUseRemote"]');
    for (const surface of [composer, rail]) {
      assert.equal(await surface.locator('[data-control="computerUseRemote"]').getAttribute('aria-checked'), 'false');
      assert.equal(await surface.locator('[data-remote-profiles]').isHidden(), false, 'offered profiles render');
      assert.equal(await surface.locator('[data-remote-profile]').count(), 2);
      assert.equal(await surface.locator('[data-remote-profile][aria-checked="true"]').count(), 0, 'two profiles: none preselected');
      assert.equal(await surface.locator('[data-restart="computerUseRemote"]').count(), 0);
    }
    assert.match(await rail.locator('[data-remote-profile="wsl-build"]').locator('..').textContent(), /pc\.lan · windows/);
    assert.match(await rail.locator('[data-remote-profile="mac-mini"]').locator('..').textContent(), /mini\.lan/);
    assert.doesNotMatch(await rail.locator('[data-remote-profile="mac-mini"]').locator('..').textContent(), /undefined|null/);
    const postsBeforePick = posts.length;
    await rail.locator('[data-remote-profile="mac-mini"]').click();
    await page.waitForFunction(() => document.querySelector('[data-surface="rail"] [data-remote-profile="mac-mini"]').getAttribute('aria-checked') === 'true');
    const remoteOnResp = page.waitForResponse(settingsPost);
    await remoteRow.click();
    const remoteOn = await remoteOnResp;
    assert.equal(remoteOn.status(), 200);
    assert.deepEqual(remoteOn.request().postDataJSON(), { computer_use_remote_access: true, computer_use_remote_profile: 'mac-mini' });
    // The enable response is the causal barrier: a pick that posted would
    // have been issued before it.
    assert.equal(posts.length, postsBeforePick + 1, 'the profile pick alone never posts');
    await waitChecked(page, 'rail', 'computerUseRemote', true);
    await waitChecked(frame, 'composer', 'computerUseRemote', true);
    await frame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-remote-profile="mac-mini"]').getAttribute('aria-checked') === 'true');
    await frame.waitForFunction(() => document.querySelector('.d-sc-count').textContent === '7 / 7');
    for (const surface of [composer, rail]) {
      await surface.locator('[data-restart="computerUseRemote"]').waitFor({ state: 'visible' });
      assert.equal(await surface.locator('[data-restart="computerUseRemote"]').textContent(), RESTART_BADGE);
      assert.equal(await surface.locator('[data-stop="dashboardControl"]').textContent(), STOP_NOW);
      assert.equal(await surface.locator('[data-stop]').count(), 1);
    }

    const rebindResp = page.waitForResponse(settingsPost);
    await rail.locator('[data-remote-profile="wsl-build"]').click();
    const rebind = await rebindResp;
    assert.equal(rebind.status(), 200);
    assert.deepEqual(rebind.request().postDataJSON(), { computer_use_remote_access: true, computer_use_remote_profile: 'wsl-build' });
    await page.waitForFunction(() => document.querySelector('[data-surface="rail"] [data-remote-profile="wsl-build"]').getAttribute('aria-checked') === 'true');
    await frame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-remote-profile="wsl-build"]').getAttribute('aria-checked') === 'true');
    assert.equal(S.state.computer_use_remote_profile, 'wsl-build');

    const remoteOffResp = page.waitForResponse(settingsPost);
    await remoteRow.click();
    const remoteOff = await remoteOffResp;
    assert.equal(remoteOff.status(), 200);
    assert.deepEqual(remoteOff.request().postDataJSON(), { computer_use_remote_access: false });
    await waitChecked(page, 'rail', 'computerUseRemote', false);
    await waitChecked(frame, 'composer', 'computerUseRemote', false);
    await frame.waitForFunction(() => document.querySelector('.d-sc-count').textContent === '6 / 7');
    await frame.waitForFunction(() => !document.querySelector('[data-surface="composer"] [data-restart="computerUseRemote"]'));
    await page.waitForFunction(() => !document.querySelector('[data-surface="rail"] [data-restart="computerUseRemote"]'));
    assert.equal('computer_use_remote_profile' in S.state, false, 'off clears the bound profile server-side');
    for (const post of posts) {
      for (const key of ['computer_use_remote_access', 'computer_use_remote_profile']) {
        if (key in post.body) assert.notEqual(post.body[key], null, `no null ${key}`);
      }
    }
    await closeRail(railPop);

    // Whiteboard-only hold gestures in the live composer panel.
    const board = composer.locator('[data-control="whiteboardOnly"]');
    assert.equal(await board.getAttribute('aria-checked'), 'false');
    assert.equal(await board.locator('..').locator('.d-sc-hint').textContent(), ON_TITLE);
    assert.equal(await board.getAttribute('title'), null);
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
    assert.equal(await board.locator('..').locator('.d-sc-hint').textContent(), OFF_TITLE);
    await waitChecked(frame, 'composer', 'userMessagePreRouter', true);
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router', '1');
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router-rev', '4');
    assert.equal(await composer.locator('[data-restart="userMessagePreRouter"]').count(), 0, 'pre-router adds no restart badge');
    assert.equal(await composer.locator('.d-sc-restart').count(), 5, 'only the five permission restart bands exist');
    const sidecar = composer.locator('[data-control="whiteboardSidecar"]');
    const sidecarReady = () => frame.locator(SIDECAR_SEL + ':not([disabled])').waitFor();
    await sidecarReady();
    await checkRowAlignment(sidecar, board);
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await waitChecked(page, 'rail', 'whiteboardOnly', true);
    await closeRail(railPop);

    // Short click only shows the hold hint. Leave, blur and Escape abort an
    // armed hold, from either hold state: 'holding' lasts only 500ms, so a
    // loaded host may see 'ready' first. The exact POST list after the first
    // real hold, below, also proves that none of these gestures posted late.
    const sidecarArmed = () => frame.locator(SIDECAR_SEL + '[data-hold-state]').waitFor();
    await sidecar.click();
    const hint = frame.locator('.d-hold-reject-badge');
    await hint.waitFor({ state: 'visible' });
    assert.equal(await hint.textContent(), HOLD_HINT);
    assert.deepEqual(sidecarPosts(), [], 'short click never posts');

    await sidecar.hover();
    await page.mouse.down();
    await sidecarArmed();
    const sidecarBox = await sidecar.boundingBox();
    await page.mouse.move(sidecarBox.x + sidecarBox.width / 2, sidecarBox.y + sidecarBox.height + 8);
    await waitAttr(frame, SIDECAR_SEL, 'data-hold-state', null);
    await page.mouse.up();
    assert.deepEqual(sidecarPosts(), [], 'pointer leave never posts');
    assert.equal(await hint.count(), 0, 'pointer leave is silent');

    await sidecar.focus();
    await page.mouse.move(0, 0);
    await sidecar.hover();
    await page.mouse.down();
    await sidecarArmed();
    await sidecar.blur();
    await waitAttr(frame, SIDECAR_SEL, 'data-hold-state', null);
    await page.mouse.up();
    assert.deepEqual(sidecarPosts(), [], 'blur never posts');

    await sidecar.focus();
    await page.keyboard.down('Space');
    await sidecarArmed();
    await page.keyboard.press('Escape');
    await waitAttr(frame, SIDECAR_SEL, 'data-hold-state', null);
    await page.keyboard.up('Space');
    assert.deepEqual(sidecarPosts(), [], 'Escape never posts');
    assert.equal(await composer.isVisible(), true, 'Escape during a hold leaves the panel open');
    assert.equal(await trigger.getAttribute('aria-expanded'), 'true');
    assert.equal(await sidecar.getAttribute('aria-checked'), 'false');

    await inspectMidHold(frame, SIDECAR_SEL, async button => {
      if (!shots) return;
      await page.screenshot({ path: out('hold-composer-sidecar-mid.png') });
      await button.screenshot({ path: out('hold-composer-sidecar-mid-row.png'), animations: 'allow' });
    });

    // Hold the composer row to turn sidecar on, then observe busy gating in both surfaces.
    const sidecarResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await hold(frame, SIDECAR_SEL, {
      ready: async () => assert.deepEqual(sidecarPosts(), [], 'no POST before release')
    });
    assert.deepEqual((await sidecarResp).request().postDataJSON(), { whiteboard_sidecar: true });
    assert.deepEqual(sidecarPosts(), [{ whiteboard_sidecar: true }], 'one hold posts once');
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await waitChecked(frame, 'composer', 'whiteboardSidecar', true);
    await waitChecked(page, 'rail', 'whiteboardSidecar', true);
    await frame.waitForFunction(() => document.querySelector('.d-sc-count').textContent === '6 / 7');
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
    assert.equal(enabledTrigger.countText, '권한 6');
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
      return !!el && el.disabled && el.parentElement.querySelector('.d-sc-hint')?.textContent === '세션과 보드가 유휴 상태일 때까지 기다리세요.';
    });
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    assert.equal(await rail.locator('[data-control="whiteboardSidecar"]').locator('..').locator('.d-sc-hint').textContent(), SIDECAR_BUSY);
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
    await page.locator(RAIL_SIDECAR_SEL + ':not([disabled])').waitFor();
    await inspectMidHold(page, RAIL_SIDECAR_SEL, async button => {
      if (!shots) return;
      await page.screenshot({ path: out('hold-rail-sidecar-mid.png') });
      await button.screenshot({ path: out('hold-rail-sidecar-mid-row.png'), animations: 'allow' });
    });
    const sidecarOffResp = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
    await hold(page, RAIL_SIDECAR_SEL, {
      ready: async () => assert.deepEqual(sidecarPosts(), [{ whiteboard_sidecar: true }], 'no POST before release')
    });
    assert.deepEqual((await sidecarOffResp).request().postDataJSON(), { whiteboard_sidecar: false });
    await waitChecked(frame, 'composer', 'whiteboardSidecar', false);
    await waitChecked(page, 'rail', 'whiteboardSidecar', false);
    await closeRail(railPop);

    // Keyboard holds post once each, leaving sidecar off.
    for (const [key, on] of [['Enter', true], ['Space', false]]) {
      await sidecarReady();
      const before = sidecarPosts();
      const response = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
      await hold(frame, SIDECAR_SEL, {
        key, ready: async () => assert.deepEqual(sidecarPosts(), before, key + ' posts nothing before release')
      });
      assert.deepEqual((await response).request().postDataJSON(), { whiteboard_sidecar: on });
      await waitChecked(frame, 'composer', 'whiteboardSidecar', on);
    }
    await sidecarReady();
    assert.deepEqual(sidecarPosts(), [true, false, true, false].map(on => ({ whiteboard_sidecar: on })),
      'each sidecar hold posted exactly once');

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
    await waitChecked(frame, 'composer', 'userMessagePreRouter', true);
    await waitAttr(frame, '#session-controls-trigger', 'data-pre-router', '1');
    assert.equal(await trigger.getAttribute('data-wbonly'), '0', 'turning whiteboard-only OFF never clamps pre-router OFF');
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    await waitChecked(page, 'rail', 'whiteboardOnly', false);
    await closeRail(railPop);

    // Narrow responsive composer popover capture.
    await page.setViewportSize({ width: 390, height: 844 });
    await frame.waitForFunction(() => {
      const panel = document.querySelector('#session-controls-popover');
      const r = panel && panel.getBoundingClientRect();
      return !!r && r.left >= 0 && r.right <= innerWidth + 1 && r.top >= 36;
    });
    await waitFrames(frame, 2);
    await assertHiddenHonored(composer, 'composer narrow');
    await assertPanelUnobstructed(composer, 'composer narrow');
    const narrowFit = await composer.evaluate(el => {
      const pop = el.parentElement;
      const pr = pop.getBoundingClientRect();
      const r = el.getBoundingClientRect();
      const gridTop = document.getElementById('grid')?.getBoundingClientRect().top ?? 0;
      return {
        top: r.top, bottom: r.bottom, height: r.height,
        popTop: pr.top, popBottom: pr.bottom, gridTop,
        scrollHeight: el.scrollHeight, clientHeight: el.clientHeight
      };
    });
    assert.ok(narrowFit.top >= narrowFit.gridTop - 1, `composer narrow top ${narrowFit.top} must clear #grid top ${narrowFit.gridTop}`);
    assert.ok(narrowFit.bottom <= narrowFit.popBottom + 1, `composer narrow panel bottom ${narrowFit.bottom} must fit inside popover ${narrowFit.popBottom}`);
    const narrowTrigger = await triggerState(trigger);
    assert.equal(narrowTrigger.wbonly, '0');
    assert.equal(narrowTrigger.dotDisplay, 'none');
    assert.equal(narrowTrigger.countHidden, false);
    assert.equal(narrowTrigger.countText, '권한 6');
    assert.ok(narrowTrigger.footerWidth <= 360, `narrow footer width ${narrowTrigger.footerWidth} should be <= 360`);
    assert.equal(narrowTrigger.countDisplay, 'none', 'trigger count hides at <=360 footer width');
    if (shots) {
      await page.screenshot({ path: out('composer-narrow-ko-dark.png') });
      await frame.locator('#session-controls-popover').screenshot({ path: out('composer-narrow-panel-ko-dark.png') });
    }
    // Short narrow viewport forces internal scrolling while preserving top chrome clearance and reachable bottom controls.
    await page.setViewportSize({ width: 390, height: 480 });
    await frame.waitForFunction(() => {
      const panel = document.querySelector('#session-controls-popover [data-surface="composer"]');
      const r = panel && panel.getBoundingClientRect();
      return innerHeight < 480 && !!r && r.top >= 36 && r.bottom <= innerHeight + 1;
    });
    await waitFrames(frame, 2);
    await assertHiddenHonored(composer, 'composer short narrow');
    await assertPanelUnobstructed(composer, 'composer short narrow');
    const shortScroll = await composer.evaluate(el => {
      const curlRow = el.querySelector('.d-sc-curl');
      const hireRow = el.querySelector('[data-control="hiring"]');
      el.scrollTop = el.scrollHeight;
      const afterScrollTop = el.scrollTop;
      const box = el.getBoundingClientRect();
      const hireRect = hireRow.getBoundingClientRect();
      const curlRect = curlRow.getBoundingClientRect();
      el.scrollTop = 0;
      return {
        scrollHeight: el.scrollHeight,
        clientHeight: el.clientHeight,
        afterScrollTop,
        boxTop: box.top,
        boxBottom: box.bottom,
        hireBottom: hireRect.bottom,
        hireTop: hireRect.top,
        curlHeight: curlRect.height
      };
    });
    assert.ok(shortScroll.scrollHeight > shortScroll.clientHeight, `composer short narrow must scroll (${shortScroll.scrollHeight} <= ${shortScroll.clientHeight})`);
    assert.ok(shortScroll.afterScrollTop > 0, 'composer short narrow must scroll vertically');
    assert.ok(shortScroll.curlHeight > 0, 'the slot picker stays rendered inside scrollable panel');
    assert.ok(shortScroll.hireTop >= shortScroll.boxTop - 1 && shortScroll.hireBottom <= shortScroll.boxBottom + 1,
      `scrolling composer short narrow must bring hiring into view ${JSON.stringify(shortScroll)}`);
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
    await waitChecked(page, 'rail', 'userMessagePreRouter', true);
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

    // Capture the actual pre-router rail panel at the narrow viewport and keep
    // the pre-router control fully visible and inside the viewport.
    await page.setViewportSize({ width: 390, height: 844 });
    await waitFrames(frame, 2);
    railPop = await openRail();
    rail = railPop.locator('[data-surface="rail"]');
    const narrowRailPre = rail.locator('[data-control="userMessagePreRouter"]');
    await narrowRailPre.waitFor({ state: 'visible' });
    await narrowRailPre.scrollIntoViewIfNeeded();
    await waitChecked(page, 'rail', 'userMessagePreRouter', true);
    const narrowRailPreGeometry = await narrowRailPre.evaluate(el => {
      const rect = el.getBoundingClientRect();
      const style = getComputedStyle(el);
      return {
        visible: style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0,
        checked: el.getAttribute('aria-checked'),
        left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom
      };
    });
    assert.equal(narrowRailPreGeometry.visible, true, 'narrow rail pre-router control is visible');
    assert.equal(narrowRailPreGeometry.checked, 'true', 'narrow rail pre-router control is ON');
    assert.ok(narrowRailPreGeometry.left >= -1 && narrowRailPreGeometry.top >= -1
      && narrowRailPreGeometry.right <= 391 && narrowRailPreGeometry.bottom <= 845,
    `narrow rail pre-router control must fit in the viewport ${JSON.stringify(narrowRailPreGeometry)}`);
    if (shots) {
      await page.screenshot({ path: out('rail-prerouter-narrow-ko-dark.png') });
      await rail.screenshot({ path: out('rail-prerouter-narrow-panel-ko-dark.png') });
    }
    await closeRail(railPop);
    await page.setViewportSize({ width: 1440, height: 900 });
    await frame.locator('[data-control="convHistory"]').press('Escape');
    await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));
    assert.equal(await trigger.getAttribute('aria-expanded'), 'false');

    // A 404 from an older daemon rolls back and hides the pre-router row.
    S.preRouterStatus = 404;
    composer = await openComposer(trigger);
    const pre404 = composer.locator('[data-control="userMessagePreRouter"]');
    await pre404.waitFor({ state: 'visible' });
    await pre404.click();
    await frame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-control="userMessagePreRouter"]')?.parentElement.hidden === true);
    assert.equal(await frame.locator('[data-surface="composer"] .d-sc-notice').textContent(), 'pre-router unavailable');
    assert.equal(await trigger.getAttribute('data-pre-router'), '1', '404 rollback keeps the confirmed state');
    await frame.locator('[data-control="convHistory"]').press('Escape');
    await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));
    S.preRouterStatus = 0;

    // Unsupported daemons hide the pre-router card even for a capable lead.
    supportPreRouter = false;
    await page.goto(base + '/s/livesession');
    await page.locator('iframe.sframe.on').waitFor();
    const unsupFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await unsupFrame.waitForFunction(() => document.readyState === 'complete' && !!window.WsSessionControls);
    await unsupFrame.locator('#composer').waitFor();
    const unsupTrigger = unsupFrame.locator('#session-controls-trigger');
    await unsupTrigger.waitFor({ state: 'visible' });
    await activate(unsupTrigger);
    await unsupFrame.locator('#session-controls-popover [data-surface="composer"]').waitFor({ state: 'visible' });
    await unsupFrame.waitForFunction(() => document.querySelector('[data-surface="composer"] [data-control="userMessagePreRouter"]')?.parentElement.hidden === true);
    assert.equal(await unsupFrame.locator('[data-surface="composer"] [data-control="userMessagePreRouter"]').isVisible(), false,
      'unsupported daemon hides the pre-router card');

    // Switching sessions leaves no controls behind.
    await page.goto(base + '/s/boardsession');
    await page.locator('iframe.sframe.on').waitFor();
    const childFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await childFrame.locator('#composer').waitFor();
    await page.waitForFunction(() => !document.querySelector('.d-sc-popover, [data-surface="composer"], [data-surface="rail"], .d-session-controls'));
    assert.equal(await childFrame.locator('#session-controls-trigger, #session-controls-popover, .d-session-controls').count(), 0,
      'child session has no shared controls');
    assert.equal(await page.locator('[data-surface="rail"] [data-control="userMessagePreRouter"]').count(), 0,
      'non-lead child session has no pre-router card');

    // Stale lead state shows the workflow-mode mismatch banner, whose Apply
    // button also needs a hold.
    Object.assign(S.state, {
      workflow_mode_applied: 'wsflow', workflow_mode_effective: 'vanilla', workflow_mode_stale: true
    });
    await page.goto(base + '/s/livesession');
    await page.locator('iframe.sframe.on').waitFor();
    const modeFrame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await modeFrame.waitForFunction(() => document.readyState === 'complete' && !!window.WsHoldConfirm);
    const apply = modeFrame.locator(APPLY_SEL);
    const card = modeFrame.locator('[data-workflow-mode-banner]');
    await modeFrame.locator(APPLY_SEL + ':not([disabled])').waitFor();
    assert.equal(await apply.getAttribute('title'), HOLD_HINT);
    if (shots) {
      await page.screenshot({ path: out('hold-banner-rest.png') });
      await card.screenshot({ path: out('hold-banner-rest-card.png') });
    }

    await apply.click();
    const applyHint = modeFrame.locator('.d-hold-reject-badge');
    await applyHint.waitFor({ state: 'visible' });
    assert.equal(await applyHint.textContent(), HOLD_HINT);
    assert.deepEqual(S.applyPosts, [], 'short click never applies');
    if (shots) await page.screenshot({ path: out('hold-banner-rejected.png') });

    for (const theme of ['light', 'dark']) {
      await modeFrame.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      await inspectMidHold(modeFrame, APPLY_SEL, async button => {
        const colors = await button.evaluate(el => {
          const probe = el.appendChild(document.createElement('span'));
          const resolve = value => { probe.style.background = value; return getComputedStyle(probe).backgroundColor; };
          const ctx = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
          const luminance = (...layers) => {
            for (const layer of layers) { ctx.fillStyle = layer; ctx.fillRect(0, 0, 1, 1); }
            const [r, g, b] = Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3), v => {
              const c = v / 255;
              return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
            });
            return 0.2126 * r + 0.7152 * g + 0.0722 * b;
          };
          const fill = getComputedStyle(el, '::before').backgroundColor;
          const label = luminance(resolve('var(--wb-primary-fg)'));
          const filled = luminance(resolve('var(--wb-primary)'), fill);
          const result = {
            fill,
            contrast: (Math.max(label, filled) + 0.05) / (Math.min(label, filled) + 0.05),
            override: resolve('color-mix(in srgb, var(--wb-fg) 35%, transparent)'),
            failure: resolve('color-mix(in srgb, var(--wb-fail, var(--rs-err)) 35%, transparent)')
          };
          probe.remove();
          return result;
        });
        assert.equal(colors.fill, colors.override, theme + ' fill uses the primary button override');
        assert.notEqual(colors.fill, colors.failure, theme + ' fill is not the failure color');
        assert.ok(colors.contrast >= 4.5, `${theme} label stays readable on the fill: ${colors.contrast.toFixed(2)}:1`);
        if (!shots) return;
        await page.screenshot({ path: out(`hold-banner-mid-${theme}.png`) });
        await card.screenshot({ path: out(`hold-banner-mid-${theme}-card.png`), animations: 'allow' });
      });
    }
    assert.deepEqual(S.applyPosts, [], 'cancelled holds never apply');

    let releaseApply;
    S.applyGate = new Promise(resolve => { releaseApply = resolve; });
    const applyRequest = page.waitForRequest(r => r.method() === 'POST' && new URL(r.url()).pathname === APPLY_PATH);
    await hold(modeFrame, APPLY_SEL, {
      ready: async () => assert.deepEqual(S.applyPosts, [], 'no POST before release')
    });
    await applyRequest;
    // Back to a current mode before the daemon answers, so the re-read clears it.
    delete S.state.workflow_mode_stale;
    S.state.workflow_mode_applied = 'vanilla';
    releaseApply();
    await card.waitFor({ state: 'detached' });
    assert.deepEqual(S.applyPosts, [{ expected_mode: 'vanilla' }], 'one hold applies exactly once');

    // A New Session draft has nothing to compact: one click changes Sidecar.
    if (!(await page.locator('html').evaluate(el => el.classList.contains('rail-open')))) {
      await page.locator('#railbtn').click();
    }
    const newSession = page.locator('#rail .rnew').first();
    await newSession.waitFor();
    const newSessionBar = newSession.locator('xpath=ancestor::div[@class="wsbar"]');
    if (await newSessionBar.count()) await newSessionBar.hover();
    await newSession.click();
    const modal = page.locator('.rpop.ns-modal:not([hidden])');
    await modal.waitFor();
    await modal.evaluate(el => {
      for (const tg of el.querySelectorAll('.ns-acc-tg[aria-expanded="false"]')) if (tg.getClientRects().length) tg.click();
    });
    const draftBoard = modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]');
    await draftBoard.waitFor();
    assert.equal(await modal.locator('[data-surface="new"] [data-workflow-reset]').count(), 0);
    if ((await draftBoard.getAttribute('aria-checked')) !== 'true') await draftBoard.click();
    const draftSidecar = modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]');
    await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"][aria-checked="true"]:not([disabled])').waitFor();
    const postsBeforeDraftClick = posts.length;
    await draftSidecar.click();
    assert.equal(await draftSidecar.getAttribute('aria-checked'), 'false', 'draft sidecar changes on a single click');
    assert.equal(await draftSidecar.getAttribute('data-hold-state'), null);
    assert.equal(await page.locator('.d-hold-reject-badge').count(), 0, 'draft click shows no hold hint');
    // A later POST from the same page closes the negative check.
    const sentinel = { path: '/agents/livesession/settings', body: { sentinel: true } };
    await page.evaluate(async ({ path, body }) => {
      await fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    }, sentinel);
    assert.deepEqual(posts.slice(postsBeforeDraftClick), [sentinel], 'a draft change posts no live setting');
    const draft = modal.locator('[data-surface="new"]');
    assert.equal(await draft.locator('[data-control="prepareMode"], [data-prepare-mode], [data-prepare-reset]').count(), 0);
    await checkCurlEscape(draft);
    await page.keyboard.press('Escape');
    await modal.waitFor({ state: 'hidden' });

    assert.deepEqual(S.workflowPosts, WORKFLOW_WRITES, 'no late desktop workflow writes');
    assert.deepEqual(writes, [], 'no late desktop config writes');
    assert.deepEqual(errors, [], 'desktop console and page errors');
    console.log('session controls console browser QA passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
