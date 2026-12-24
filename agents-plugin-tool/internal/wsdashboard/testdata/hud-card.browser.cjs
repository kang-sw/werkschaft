// Agent HUD hover card (frontend/src/hud-card.ts) in disposable Chromium.
// env: HUDCARD_BASE (fixture daemon), HUDCARD_MOCKUP (approved mockup
// index.html), HUDCARD_SHOTS (optional capture dir: each scenario card beside
// the mockup's Option A), WS_PLAYWRIGHT_MODULE (playwright module path).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.HUDCARD_BASE;
const wakeURL = process.env.HUDCARD_WAKE;
const mockup = process.env.HUDCARD_MOCKUP;
const shots = process.env.HUDCARD_SHOTS;

// The mockup's five scenarios (app.js SCENARIOS) as HUD carrier rows.
const SCENARIOS = [
  { key: 'ops-runner', lead: '논의', node: { label: 'w5090 1차 응급조치 실행 (GOCACHE 정리·오래된 __parallel 정리·parallel 슬롯 4 조정)', harness: 'agy',
    model: 'gemini-4-hydrogen', effort: 'medium', tierRank: 'small', tierSource: 'agy.small', playbook: 'ops-runner', role: 'ops', authority: 'workdir-write',
    state: 'holding', holdingShell: true, elapsedMs: 204000, done: 12, contextTokens: 50000, contextWindow: 500000, contextText: '50.0k / 500k' } },
  { key: 'ticket-worker-elevated', lead: '메인', node: { label: 'Werkschaft 1급 auto 권한 모드 구현 (261209)', harness: 'agy',
    model: 'gemini-4-neon', effort: 'xhigh', tierRank: 'xlarge', tierSource: 'agy.xlarge', playbook: 'ticket-worker-elevated', role: 'worker', authority: 'workdir-write',
    state: 'holding', elapsedMs: 547000, done: 32, contextTokens: 91000, contextWindow: 500000, contextText: '91.0k / 500k', compactions: 1, compactOrigin: 'manual',
    dir: 'alabaster-fall-comic', branch: 'impl/develop/opium-swarm-slum' } },
  { key: 'code-review-lite', lead: '논의', node: { label: '컴포저 하네스 배지 통일 핫픽스 리뷰', harness: 'codex',
    model: 'gpt-6.1-sol', effort: 'medium', tierRank: 'small', tierSource: 'codex.small', playbook: 'code-review-lite', role: 'reviewer', authority: 'read-only',
    state: 'thinking', elapsedMs: 48000, done: 9, failed: 1, outputTps: 42, contextTokens: 136000, contextWindow: 400000, contextText: '136k / 400k',
    dir: 'deplored-aching-rut' } },
  { key: 'no-playbook', lead: '', node: { label: '메인 리드', harness: 'agy',
    model: 'gemini-4-neon', effort: 'high', tierRank: 'large', tierSource: 'agy.large', role: 'lead', authority: 'full',
    state: 'idle', elapsedMs: 4320000, done: 148, contextTokens: 310000, contextWindow: 500000, contextLevel: 'warn', contextText: '310k / 500k' } },
  { key: 'deep-lineage', lead: '메인', chain: ['Wave 2d 워커'], node: { label: 'Playwright 회귀 테스트 원인 추적', harness: 'claude',
    model: 'claude-sonnet-4-6', effort: 'high', tierRank: 'medium', tierSource: 'claude.medium', playbook: 'explore', role: 'explore', authority: 'read-only',
    state: 'tool', elapsedMs: 842000, done: 41, failed: 2, contextTokens: 168000, contextWindow: 200000, contextLevel: 'crit', contextText: '168k / 200k',
    compactions: 2, compactOrigin: 'auto', dir: 'faction-cathouse-helpline' } },
];

async function openSession(browser, theme) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 840 }, deviceScaleFactor: 2, colorScheme: theme, locale: 'ko-KR' });
  await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  const tab = await ctx.newPage();
  const errors = [];
  tab.on('pageerror', e => errors.push(e.message));
  await tab.goto(`${base}/s/livesession`);
  const frame = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await frame.locator('#agisland[data-mode="compact"]:not([hidden])').waitFor();
  for (const f of [tab, frame]) await f.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
  await frame.locator('#agcompact .hud-node[data-id="c4"]').waitFor();
  return { ctx, tab, frame, errors };
}

// Hovers one HUD node and waits for its agent card; timeout bounds both
// waits (Playwright's default when omitted).
async function hoverCard(tab, frame, id, label, timeout) {
  const opts = timeout ? { timeout } : {};
  await tab.mouse.move(2, 400);
  await frame.locator(`#agcompact .hud-node[data-id="${id}"]`).hover(opts);
  const card = frame.locator('#hud-tooltip[data-card="agent"]:not([hidden])');
  await card.locator('.v-title', { hasText: label }).waitFor(opts);
  return card;
}

// Replaces the HUD carrier with one root row and re-projects the island.
async function project(frame, lead, node) {
  await frame.evaluate(({ lead, node }) => {
    const tree = document.getElementById('r-tree');
    tree.querySelector('.ag-hud-data').textContent = JSON.stringify({ lead, completed: 0, peers: 0, roots: [node] });
    window.wsHud.project(tree, document.getElementById('agcompact'), document.getElementById('agidle'), document.getElementById('agpop'), () => {});
  }, { lead, node });
}

// Projects one row, hovers it and reads its card with fn. A live refresh
// re-projects the daemon's rows: one that lands before fn returns, or that
// drops the projected row while the hover still waits on it, retries the
// step. A hover failure with the row still present is a real failure.
async function onCard(tab, frame, lead, node, fn) {
  for (let attempt = 1; ; attempt++) {
    await project(frame, lead, node);
    let card = null;
    try {
      card = await hoverCard(tab, frame, node.id, node.label, 5000);
    } catch (e) {
      if (await frame.locator(`#agcompact .hud-node[data-id="${node.id}"]`).count()) throw e;
    }
    if (card) {
      const out = await fn(card);
      const shown = await frame.evaluate(() => {
        const tt = document.getElementById('hud-tooltip');
        return !tt.hidden && tt.getAttribute('data-card') === 'agent' ? tt.querySelector('.v-title').title : '';
      });
      if (shown === node.label) return out;
    }
    if (attempt === 3) throw new Error(`card ${node.id} replaced by a live refresh three times`);
  }
}

// Every text run in the card against its composited surface; < 4.5:1 fails
// (all card text is below the large-text size). The crumb separator glyph is
// decorative.
async function contrastFailures(card) {
  return card.evaluate(tt => {
    const parse = s => {
      let m = /^rgba?\(([^)]+)\)$/.exec(s);
      if (m) { const p = m[1].split(/[\s,/]+/).filter(Boolean).map(Number); return [p[0] / 255, p[1] / 255, p[2] / 255, p.length > 3 ? p[3] : 1]; }
      m = /^color\(srgb ([^)]+)\)$/.exec(s);
      if (m) { const p = m[1].split(/[\s/]+/).filter(Boolean).map(Number); return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1]; }
      throw new Error('unparsed colour ' + s);
    };
    const over = (top, under) => [0, 1, 2].map(i => top[i] * top[3] + under[i] * (1 - top[3])).concat(1);
    const lum = c => { const l = c.slice(0, 3).map(v => v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4); return 0.2126 * l[0] + 0.7152 * l[1] + 0.0722 * l[2]; };
    const fails = [];
    for (const el of tt.querySelectorAll('*')) {
      if (el.closest('.v-sep') || el.closest('svg')) continue;
      const text = Array.from(el.childNodes).filter(n => n.nodeType === 3).map(n => n.textContent).join('').trim();
      if (!text) continue;
      const layers = [];
      let opacity = 1;
      for (let n = el; n; n = n.parentElement) {
        const cs = getComputedStyle(n);
        opacity *= Number(cs.opacity);
        const bg = parse(cs.backgroundColor);
        if (bg[3] > 0) layers.push(bg);
        if (n === tt) break;
      }
      let surface = [1, 1, 1, 1];
      for (const layer of layers.reverse()) surface = over(layer, surface);
      const fg = parse(getComputedStyle(el).color);
      fg[3] *= opacity;
      const ink = over(fg, surface);
      const a = lum(ink), b = lum(surface);
      const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
      if (ratio < 4.5) fails.push(`${el.className || el.tagName} "${text}" ${ratio.toFixed(2)}:1`);
    }
    return fails;
  });
}

// The visible facts both the real card and the mockup's Option A show.
async function facts(card) {
  return card.evaluate(tt => {
    const all = sel => Array.from(tt.querySelectorAll(sel)).map(e => e.textContent.trim());
    const cs = getComputedStyle(tt);
    return {
      chips: all('.v-chip'), grid: all('.v-run-grid .v-val'), labels: all('.v-run-grid .v-lbl'), ctx: all('.v-ctx .pct, .v-ctx .tok'),
      par: all('.v-par > :not(.v-lbl)'), wt: all('.v-wt'), open: all('.v-open'), width: Math.round(tt.getBoundingClientRect().width),
      radius: cs.borderTopLeftRadius, border: cs.borderTopWidth, padding: cs.padding,
    };
  });
}

async function mockupCard(browser, theme, index) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 840 }, deviceScaleFactor: 2 });
  const page = await ctx.newPage();
  await page.goto('file://' + mockup);
  await page.click('#pv-opt button[data-opt="a"]');
  await page.click(`#pv-theme button[data-theme-set="${theme}"]`);
  await page.locator('#pv-scen button').nth(index).click();
  return { ctx, card: page.locator('#hud-tooltip') };
}

async function composite(browser, key, files) {
  const page = await browser.newPage({ deviceScaleFactor: 1 });
  const img = f => `<img src="data:image/png;base64,${fs.readFileSync(f).toString('base64')}">`;
  const row = theme => `<tr><th>${theme}</th><td>${img(files[theme].real)}</td><td>${img(files[theme].mock)}</td></tr>`;
  await page.setContent(`<style>body{margin:0;background:#888;font:14px sans-serif}td,th{padding:8px;vertical-align:top}img{width:420px}</style>
    <table><tr><th></th><th>real (${key})</th><th>mockup Option A</th></tr>${row('dark')}${row('light')}</table>`);
  const out = path.join(shots, `compare-${key}.png`);
  await page.screenshot({ path: out, fullPage: true });
  await page.close();
  return out;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const files = {};
  try {
    for (const theme of ['dark', 'light']) {
      const { ctx, tab, frame, errors } = await openSession(browser, theme);
      const fails = [];

      // Daemon-fed rows: a playbook worker, a hosted worker with role and
      // authority only, a row with neither, and a nested reviewer's lineage.
      let card = await hoverCard(tab, frame, 'c1', 'ticket worker');
      assert.deepEqual(await card.locator('.v-ident .v-chip').evaluateAll(els => els.map(e => [e.className, e.textContent, e.getAttribute('data-role') || e.getAttribute('data-auth') || ''])),
        [['v-chip pb', 'ticket-worker', ''], ['v-chip role', 'worker', 'worker'], ['v-chip auth', '쓰기', 'workdir-write']], `${theme}: playbook worker chips`);
      assert.equal(await card.locator('.v-chip.auth').getAttribute('title'), 'workdir-write', 'raw authority in the title');
      assert.equal(await card.locator('.v-chip.pb svg.v-i').count(), 1, 'book icon');
      const lineage1 = await card.locator('.v-par').evaluate(e => Array.from(e.children).filter(c => !c.classList.contains('v-lbl') && !c.classList.contains('v-sep')).map(c => c.textContent));
      assert.equal(lineage1.length, 1, 'a root row lists the lead only');
      assert(!lineage1.includes('ticket worker'), 'the crumb never repeats the row itself');
      assert.equal(await card.locator('.v-open').textContent(), '클릭: 트리 상세 열기');
      assert.equal(await card.locator('.v-wt').count(), 0, 'no worktree chip without a dir or branch');
      const shell = await card.evaluate(tt => { const cs = getComputedStyle(tt); return { w: Math.round(tt.getBoundingClientRect().width), border: cs.borderTopWidth, radius: cs.borderTopLeftRadius }; });
      assert.deepEqual(shell, { w: 410, border: '0px', radius: '12px' }, `${theme}: borderless 410px card`);
      fails.push(...await contrastFailures(card));

      card = await hoverCard(tab, frame, 'c2', 'hosted helper');
      assert.deepEqual(await card.locator('.v-ident .v-chip').evaluateAll(els => els.map(e => e.className)), ['v-chip role', 'v-chip auth'], 'no playbook chip without a playbook');
      assert.equal(await card.locator('.v-chip.auth').textContent(), '읽기전용');
      card = await hoverCard(tab, frame, 'c3', 'bare agent');
      assert.equal(await card.locator('.v-ident').count(), 1, 'timestamp-only hosted row renders identity row');
      assert.equal(await card.locator('.v-ident .v-chip').count(), 0, 'bare hosted row still renders no chips');
      assert.equal(await card.locator('.v-ident .v-wakeup').count(), 1, 'bare hosted row shows wakeup caption');
      assert.equal(await card.locator('.v-ident .v-wakeup').textContent(), '방금 전 착수', 'localized wakeup caption');
      assert((await card.locator('.v-ident .v-wakeup').getAttribute('title') || '').length > 0, 'exact local timestamp tooltip');
      assert.deepEqual(await card.locator('.v-run-grid .v-lbl').allTextContents(), ['모델', '추론', '티어']);
      card = await hoverCard(tab, frame, 'c4', 'nested reviewer');
      assert.deepEqual(await card.locator('.v-par b').allTextContents(), ['ticket worker'], 'the nearest parent is bold, last');
      assert(!(await card.locator('.v-par').textContent()).includes('nested reviewer'), 'no self label in the crumb');
      fails.push(...await contrastFailures(card));

      // Last-wakeup timestamp placement, states, wrapping, and omissions.
      const wakeMs = Date.now() - 5 * 60_000;
      const wakeCheck = async (id, extra) => onCard(tab, frame, '메인', { id, label: 'wake ' + id, harness: 'codex', elapsedMs: 120_000, ...extra }, async c => {
        const res = await c.evaluate(tt => {
          const ident = tt.querySelector('.v-ident');
          const wake = tt.querySelector('.v-ident .v-wakeup');
          const tm = wake ? wake.querySelector('time') : null;
          const chips = Array.from(tt.querySelectorAll('.v-ident .v-chip'));
          const box = tt.getBoundingClientRect();
          const ir = ident ? ident.getBoundingClientRect() : null;
          const wr = wake ? wake.getBoundingClientRect() : null;
          const chipRects = chips.map(ch => ch.getBoundingClientRect());
          const overlaps = wr ? chipRects.filter(cr => !(cr.right <= wr.left + 0.5 || wr.right <= cr.left + 0.5 || cr.bottom <= wr.top + 0.5 || wr.bottom <= cr.top + 0.5)).length : 0;
          return {
            ident: !!ident,
            chips: chips.length,
            text: wake ? wake.textContent : '',
            title: wake ? wake.title : '',
            tmTitle: tm ? tm.title : '',
            dataF: tm ? tm.getAttribute('data-f') : '',
            dataMs: tm ? tm.getAttribute('data-ms') : '',
            stats: tt.querySelector('.v-stats') ? tt.querySelector('.v-stats').textContent : '',
            overlaps,
            rightAligned: !!(ir && wr && Math.abs(ir.right - wr.right) <= 1.5),
            inside: !!(wr && wr.left >= box.left - 0.5 && wr.right <= box.right + 0.5 && wr.bottom <= box.bottom + 0.5),
            wrapped: !!(wr && chipRects.length && wr.top >= chipRects[0].bottom - 1),
            chipClip: chips.filter(ch => ch.scrollWidth > ch.clientWidth + 1).length,
          };
        });
        return { ...res, fails: await contrastFailures(c) };
      });
      // Legacy settled hosted row with no chips and no wakeup omits .v-ident completely.
      const legacyBare = await wakeCheck('w-legacy', { state: 'failed' });
      assert.equal(legacyBare.ident, false, `${theme}: legacy bare hosted row omits .v-ident`);
      // Idle and failed hosted rows with chips render right-aligned localized wakeup caption + tooltip + intact duration.
      for (const st of ['idle', 'failed', 'holding']) {
        const w = await wakeCheck('w-' + st, { state: st, playbook: 'ticket-worker', role: 'worker', authority: 'workdir-write', lastTurnStartedAtMs: wakeMs });
        assert.equal(w.text, '5분 전 착수', `${theme}/${st}: localized 5m ago wakeup`);
        assert(w.title.length > 0 && w.title === w.tmTitle, `${theme}/${st}: exact local tooltip`);
        assert.equal(w.dataF, 'relago', `${theme}/${st}: relago live ticker`);
        assert.equal(w.dataMs, String(wakeMs), `${theme}/${st}: data-ms`);
        assert(w.stats.includes('2m 0s'), `${theme}/${st}: cumulative active duration preserved`);
        assert.equal(w.overlaps, 0, `${theme}/${st}: no chip/wakeup overlap`);
        assert.equal(w.rightAligned, true, `${theme}/${st}: right-aligned in v-ident`);
        assert.equal(w.inside, true, `${theme}/${st}: inside 410px card`);
        assert.deepEqual(w.fails, [], `${theme}/${st}: WCAG AA contrast`);
      }
      // Long playbook name crowds the 410px row and wraps cleanly onto a second line right-aligned with zero overlap or chip clipping.
      const wrapped = await wakeCheck('w-wrap', { state: 'thinking', playbook: 'very-long-ticket-worker-playbook-name-for-wrap', role: 'worker', authority: 'workdir-write', lastTurnStartedAtMs: wakeMs });
      assert.equal(wrapped.overlaps, 0, `${theme}: wrapped row has no overlap`);
      assert.equal(wrapped.chipClip, 0, `${theme}: chips do not clip when wrapping`);
      assert.equal(wrapped.rightAligned, true, `${theme}: wrapped wakeup stays right-aligned`);
      assert.equal(wrapped.inside, true, `${theme}: wrapped wakeup stays inside 410px card`);
      assert.equal(wrapped.wrapped, true, `${theme}: crowded row wraps wakeup cleanly onto second line`);
      assert.deepEqual(wrapped.fails, [], `${theme}: wrapped WCAG AA contrast`);

      // Pointer reachability for the exact-time hover tooltip, live relago ticker
      // progression across a 60s boundary while hovering inside the card, and
      // clean hide + reopen re-registration (driven through the real daemon snapshot).
      if (theme === 'dark' && wakeURL) {
        const res1 = await fetch(wakeURL);
        assert.equal(res1.status, 204, 'daemon wake snapshot update');
        await frame.locator('#agcompact .hud-node[data-id="c1"][data-state="idle"]').waitFor();
        const liveCard = await hoverCard(tab, frame, 'c1', 'ticket worker');
        const initialWake = await liveCard.locator('.v-wakeup').evaluate(el => ({
          text: el.textContent,
          title: el.title,
          tmTitle: el.querySelector('time')?.title || '',
        }));
        assert.equal(initialWake.text, '방금 전 착수', 'initial <60s wakeup caption');
        assert(initialWake.title.length > 0 && initialWake.title === initialWake.tmTitle, 'initial exact local tooltip');

        // Move the real pointer from the badge across the gap onto the wakeup
        // caption inside #hud-tooltip: pointer-events and hover-bridge lifetime
        // must keep the card open and make the caption hit-testable.
        await liveCard.locator('.v-wakeup time').hover();
        const hitBefore = await frame.evaluate(() => {
          const tt = document.getElementById('hud-tooltip');
          const tm = tt && !tt.hidden ? tt.querySelector('.v-wakeup time') : null;
          if (!tm) return null;
          const r = tm.getBoundingClientRect();
          const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
          return {
            hidden: tt.hidden,
            pointerEvents: getComputedStyle(tt).pointerEvents,
            hitMatches: !!(hit && (hit === tm || tm.contains(hit) || hit.closest('.v-wakeup'))),
            title: tm.title,
          };
        });
        assert(hitBefore && !hitBefore.hidden, 'card stays visible when pointer moves onto wakeup caption');
        assert.equal(hitBefore.pointerEvents, 'auto', 'agent hover card enables pointer hit-testing');
        assert.equal(hitBefore.hitMatches, true, 'wakeup time receives pointer hit-testing for native tooltip');
        assert.equal(hitBefore.title, initialWake.title, 'hit-tested time exposes exact local timestamp');

        // Keep hovering inside the card across the 60s boundary (well past the
        // 160ms hide-grace timer): dashboard-ticks.js must update the relative
        // text in place while preserving the exact-time tooltip.
        await frame.waitForFunction(() => {
          const tt = document.getElementById('hud-tooltip');
          const wake = tt && !tt.hidden ? tt.querySelector('.v-wakeup') : null;
          return !!(wake && wake.textContent === '1분 전 착수');
        });
        const hitAfter = await frame.evaluate(() => {
          const tt = document.getElementById('hud-tooltip');
          const tm = tt && !tt.hidden ? tt.querySelector('.v-wakeup time') : null;
          if (!tm) return null;
          const r = tm.getBoundingClientRect();
          const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
          return {
            hitMatches: !!(hit && (hit === tm || tm.contains(hit) || hit.closest('.v-wakeup'))),
            title: tm.title,
          };
        });
        assert(hitAfter && hitAfter.hitMatches, 'wakeup caption stays open and hit-testable after live tick');
        assert.equal(hitAfter.title, initialWake.title, 'exact local timestamp stays unchanged across live tick');

        // Leaving the card closes it after the hover-bridge grace window.
        await tab.mouse.move(2, 400);
        await frame.locator('#hud-tooltip').waitFor({ state: 'hidden' });

        // Reopening after hide (wsUntrackTimes) must re-register the live ticker.
        const res2 = await fetch(wakeURL);
        assert.equal(res2.status, 204, 'second daemon wake snapshot update');
        await frame.waitForFunction(() => {
          const raw = document.querySelector('#r-tree .ag-hud-data')?.textContent || '{}';
          const roots = JSON.parse(raw).roots || [];
          const c1 = roots.find(r => r.id === 'c1');
          return !!(c1 && Date.now() - Number(c1.lastTurnStartedAtMs) < 59_500);
        });
        const reopenCard = await hoverCard(tab, frame, 'c1', 'ticket worker');
        assert.equal(await reopenCard.locator('.v-wakeup').textContent(), '방금 전 착수', 'reopened card renders fresh <60s caption');
        await frame.waitForFunction(() => {
          const tt = document.getElementById('hud-tooltip');
          const wake = tt && !tt.hidden ? tt.querySelector('.v-wakeup') : null;
          return !!(wake && wake.textContent === '1분 전 착수');
        });
        await tab.mouse.move(2, 400);
        await frame.locator('#hud-tooltip').waitFor({ state: 'hidden' });
      }

      // The mockup's scenarios through the HUD carrier.
      for (const [i, s] of SCENARIOS.entries()) {
        const node = { id: 's' + i, linked: true, replyId: 'scn' + i, chain: s.chain || [], ...s.node };
        const real = shots ? path.join(shots, `card-${s.key}-${theme}.png`) : '';
        const got = await onCard(tab, frame, s.lead, node, async c => {
          if (real) await c.screenshot({ path: real });
          return { ...await facts(c), state: await c.locator('.v-state').textContent(), nm: await c.locator('.v-wt .nm').allTextContents(),
            br: await c.locator('.v-wt .br').allTextContents(), cmp: await c.locator('.v-ctx .tt-cmp .cnt').allTextContents(), fails: await contrastFailures(c),
            clip: await c.locator('.v-wt .nm').evaluateAll(els => els.filter(e => e.scrollWidth > e.clientWidth + 1).length) };
        });
        assert.equal(got.clip, 0, `${s.key}: worktree name fits its chip`);
        fails.push(...got.fails);
        assert.deepEqual(got.open, ['클릭해 열기'], 'linked rows: no session slug');
        if (s.key === 'ticket-worker-elevated') {
          assert.deepEqual([got.nm, got.br], [['alabaster-fall-comic'], ['· impl/develop/opium-swarm-slum']], 'worktree and branch footer');
          assert.deepEqual(got.cmp, ['압축 1회 · 마지막 수동'], 'compaction inline on the context row');
        }
        if (s.key === 'deep-lineage') {
          assert.deepEqual(got.par.filter(t => t !== '›'), ['메인', 'Wave 2d 워커'], 'lead then ancestors, without the row itself');
          assert.deepEqual(got.br, [], 'dir only: no branch part');
        }
        if (s.key === 'no-playbook') assert.deepEqual(got.chips, ['lead', '전체']);
        if (s.key === 'ops-runner') assert.equal(got.state, '셸 종료 대기');
        if (shots) {
          const m = await mockupCard(browser, theme, i);
          const mock = path.join(shots, `mock-${s.key}-${theme}.png`);
          await m.card.screenshot({ path: mock });
          const want = await facts(m.card);
          for (const k of Object.keys(want)) {
            if (JSON.stringify(got[k]) !== JSON.stringify(want[k])) console.log(`facts ${s.key}/${theme} ${k}: real ${JSON.stringify(got[k])} mock ${JSON.stringify(want[k])}`);
          }
          await m.ctx.close();
          (files[s.key] ||= {})[theme] = { real, mock };
        }
      }

      // An over-long title clamps to two lines and keeps the full text in its title.
      const long = 'Playwright 회귀 테스트 원인 추적과 HUD 카드 재작성 검증, '.repeat(4).trim();
      const clamp = await onCard(tab, frame, '메인', { id: 'clamp', label: long, harness: 'claude', state: 'thinking', elapsedMs: 1000 },
        c => c.locator('.v-title').evaluate(e => ({ h: e.clientHeight, sh: e.scrollHeight, title: e.title })));
      assert(clamp.h <= 41 && clamp.sh > clamp.h + 5, `two-line clamp: ${JSON.stringify(clamp)}`);
      assert.equal(clamp.title, long);

      // A native row: the same card with its badge and lifecycle line.
      const started = Date.now() - 42000;
      const native = await onCard(tab, frame, '메인', { id: 'n1', label: 'Kiwi Responder', harness: 'agy', state: 'thinking', native: true, startedAt: started, activeSince: started, lastTurnStartedAtMs: started },
        async c => ({ badge: await c.locator('.v-head .tt-native').count(), life: await c.locator('.tt-life time').count(), ident: await c.locator('.v-ident').count(),
          wakeup: await c.locator('.v-wakeup').count(), since: await c.locator('.v-stats time[data-f="since"]').count(), usage: await c.locator('.v-usage').count(), fails: await contrastFailures(c) }));
      assert.deepEqual(native, { badge: 1, life: 1, ident: 0, wakeup: 0, since: 1, usage: 0, fails: [] }, 'native badge, lifecycle line and live elapsed time');

      // The one-line cumulative usage summary beneath the context bar: present,
      // partially priced, unpriced, absent (dash placeholders) and native (omitted).
      const usageFacts = c => c.evaluate(tt => {
        const u = tt.querySelector('.v-usage'), ctx = tt.querySelector('.v-ctx');
        if (!u) return null;
        const r = u.getBoundingClientRect(), box = tt.getBoundingClientRect(), cr = ctx.getBoundingClientRect();
        return { text: u.textContent, title: u.title, h: Math.round(r.height), fit: u.scrollWidth <= u.clientWidth + 1, inside: r.right <= box.right && r.bottom <= box.bottom && r.left >= box.left,
          below: r.top >= cr.bottom - 1, wrap: getComputedStyle(u).whiteSpace, tooltipH: Math.round(box.height) };
      });
      const base = { harness: 'claude', state: 'thinking', elapsedMs: 5000, contextTokens: 50000, contextWindow: 200000, contextText: '50.0k / 200k' };
      const priced = { input: 12300, output: 4100, cacheRead: 35000, cacheWrite: 5000, cacheHitPct: 71.2, usd: 0.42, priced: true };
      const shot = (name) => shots ? path.join(shots, `usage-${name}-${theme}.png`) : '';
      const withUsage = async (name, usage, extra = {}) => onCard(tab, frame, '메인', { id: 'u-' + name, label: 'usage ' + name, ...base, ...extra, ...(usage ? { usage } : {}) },
        async c => { if (shot(name)) await c.screenshot({ path: shot(name) }); return { ...await usageFacts(c), fails: await contrastFailures(c) }; });
      const full = await withUsage('priced', priced);
      assert.equal(full.text, '↑ 12.3K / ↓ 4.1K · 캐시 71% · ~$0.42', `${theme}: usage line`);
      assert.deepEqual([full.wrap, full.fit, full.inside, full.below, full.h <= 16], ['nowrap', true, true, true, true], `${theme}: one clipped-free line ${JSON.stringify(full)}`);
      assert.deepEqual(full.fails, [], `${theme}: usage line contrast`);
      const part = await withUsage('partial', { ...priced, priced: false });
      assert(part.text.endsWith('~$0.42+'), `partial estimate marked: ${part.text}`);
      const none = await withUsage('unpriced', { ...priced, usd: 0, priced: false });
      assert(none.text.endsWith('· —'), `unpriced reads a dash, never $0.00: ${none.text}`);
      const absent = await withUsage('absent', null);
      assert.equal(absent.text, '↑ — / ↓ — · 캐시 — · —', 'non-native without usage keeps a dash slot');
      assert.equal(absent.h, full.h, 'the placeholder slot has the same height');
      const longTier = await withUsage('huge', { ...priced, input: 123456789012, output: 98765432109, cacheRead: 5, cacheHitPct: 0, usd: 12345.678 });
      assert(longTier.fit && longTier.inside && longTier.h <= 16, `huge numbers stay on one line: ${JSON.stringify(longTier)}`);

      // Every state pill, role and authority colour.
      const states = ['thinking', 'tool', 'holding', 'idle', 'permission', 'failed'];
      const roles = ['worker', 'lead', 'reviewer', 'delegate', 'implementer', 'auditor', 'explore', 'ops'];
      const auths = ['read-only', 'workdir-write', 'full'];
      for (const [i, role] of roles.entries()) {
        const node = { id: 'sw' + i, label: 'sweep ' + role, harness: 'codex', state: states[i % states.length], role, authority: auths[i % auths.length], playbook: 'p' };
        fails.push(...await onCard(tab, frame, '메인', node, contrastFailures));
      }
      assert.deepEqual(fails, [], `${theme}: WCAG AA text contrast`);
      assert.deepEqual(errors, [], `${theme}: no page errors`);
      await ctx.close();
    }
    if (shots) for (const key of Object.keys(files)) console.log('composite ' + await composite(browser, key, files[key]));
  } finally {
    await browser.close();
  }
  console.log('hud card browser ok');
})().catch(e => { console.error(e); process.exit(1); });
