// Run by TestOnboardingWizardBrowser against a fresh real daemon.
// argv: <loginLink> [shotsDir]. Drives the permanent 7-chapter Home tutorial
// hub in headless Chromium: 2 TOC groups (Basic 1-3, Advanced 4-7) with live
// marks, empty hidden Release Notes slots, docked session rail on Home at 1440,
// 1024, 960x840, and 1700 (with collapsed preference preserved, Ctrl+` included),
// Ch. 1 Harnesses readiness & inline 4-tier drawer, Ch. 2 Workflow & Whiteboard
// (one-time workflow.lang auto-seed without touching ws_dashboard_lang cookie +
// 11-locale picker + toggles), Ch. 3 Companion levels (off/messenger/avatar/BYO
// .vrm) + embedded Live Tour over the real rail, Ch. 4 Playbook Tier Routing
// interactive 3-stage diagram + lazy-loaded single-source WsSettingsTierRouting
// editor, Ch. 5 Context & Compaction modes + shared WsCompactionWidget & numeric
// input UX + legacy custom-% preservation, Ch. 6 Worktree Management, Ch. 7
// Review & Quality Gates, /settings?section=compaction shared widget + numeric
// UX, viewport-fitted internal scroll, reload persistence, and zero console
// errors. Waits are Playwright's event-driven locator and function waits only.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { vrm1 } = require('./companion-zip-fixture.cjs');

const [login, shots] = process.argv.slice(2);
const origin = new URL(login).origin;
if (shots) fs.mkdirSync(shots, { recursive: true });
// settle waits, in each document, two animation frames (so a just-changed
// media query or class has started its transitions) and then for every
// finite CSS animation or transition to finish. A screenshot taken after it
// shows the resting state instead of a mid-fade frame.
async function settle(...docs) {
  for (const d of docs) {
    await d.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await d.waitForFunction(() => document.getAnimations().every(a =>
      a.playState !== 'running' || a.effect.getComputedTiming().iterations === Infinity));
  }
}
const shot = async (page, name, ...docs) => {
  if (!shots) return;
  await settle(page, ...docs);
  await page.screenshot({ path: path.join(shots, name) });
};

// accountStatus is the fixture account read: Antigravity needs a sign-in, Pi
// is not installed. Claude Code and Codex come from the daemon's support stub.
const accountStatus = {
  harness_auth: [{ harness: 'agy', label: 'Antigravity', probed: true, available: true, auth_required: true, sign_in: { state: 'idle' } }],
  pi_runtime: { installed: false, installing: false }
};

async function stubRoutes(context) {
  await context.route(url => url.origin === origin && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await context.route(url => url.origin === origin && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/account/status', route =>
    route.fulfill({ json: accountStatus }));
  // The Companion step opens the Messenger, which reads the Brain; the fixture
  // daemon has no Brain host (the MCP server installs one), so it answers idle.
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/brain', route =>
    route.fulfill({ json: { replyId: '', ready: false } }));
  // The shipped official catalog lists real packs hosted on GitHub; this test
  // stays offline, so the official fetch answers an empty catalog and an
  // install (which the empty state never offers) fails loudly.
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/sources/fetch', route =>
    route.fulfill({ json: { listing: { source: 'official', kind: 'zip', official: true, name: 'Werkschaft official packs', packs: [], errors: [] } } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/sources/install', route =>
    route.fulfill({ status: 500, json: { error: 'the offline onboarding test must not install' } }));
}

async function homeFrame(page) {
  const handle = await page.locator('#frames iframe.sframe.on').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid .dlanding .wob[data-onboarding="card"]').waitFor();
  return frame;
}

// layout reads the shell's session rail and the shown Home frame's card
// against the window (the frame fills it), the Home rail mark, and the
// stored rail preference.
async function layout(page, home) {
  const shell = await page.evaluate(() => {
    const el = document.querySelector('#rail'), r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    return {
      mark: document.documentElement.hasAttribute('data-home-rail'),
      collapsed: document.documentElement.getAttribute('data-rail-collapsed'),
      pref: localStorage.getItem('ws.dashboard.railCollapsed'),
      shown: cs.display !== 'none' && cs.visibility === 'visible' && r.width > 0,
      left: r.left, right: r.right, top: r.top, bottom: r.bottom, vw: innerWidth, vh: innerHeight,
      scrim: (() => { const s = document.querySelector('.rscrim'); return !!s && getComputedStyle(s).display !== 'none' && s.getBoundingClientRect().width > 0; })()
    };
  });
  const frame = await home.evaluate(() => {
    const box = document.querySelector('.dlanding'), b = box.getBoundingClientRect();
    const card = document.querySelector('.wob').getBoundingClientRect();
    const toc = document.querySelector('.wob-toc').getBoundingClientRect();
    const mid = b.left + box.clientLeft + box.clientWidth / 2;
    return {
      cardLeft: card.left, cardRight: card.right, cardWidth: card.width, tocWidth: toc.width, tocTop: toc.top, mainTop: document.querySelector('.wob-main').getBoundingClientRect().top,
      off: Math.abs((card.left + card.right) / 2 - mid), across: box.scrollWidth > box.clientWidth || document.documentElement.scrollWidth > document.documentElement.clientWidth,
      // the landing stays its own window-tall scroll box; the document never scrolls
      own: b.bottom <= innerHeight + 0.5 && document.documentElement.scrollHeight <= document.documentElement.clientHeight + 0.5
    };
  });
  return Object.assign(shell, frame);
}
function docked(l, what) {
  assert.equal(l.mark, true, what + ': Home marks the rail docked');
  assert.equal(l.shown, true, what + ': the rail is hidden');
  assert.equal(l.scrim, false, what + ': a scrim covers Home');
  assert.ok(Math.abs(l.left) < 0.5, what + ': rail left ' + l.left);
  assert.ok(l.right >= 200, what + ': rail right ' + l.right);
  assert.ok(l.bottom <= l.vh + 0.5 && l.bottom > l.vh - 60, what + ': rail bottom ' + l.bottom + ' of ' + l.vh);
  assert.ok(l.cardLeft >= l.right, what + ': the card slips under the rail (' + l.cardLeft + ' < ' + l.right + ')');
  assert.ok(l.cardRight <= l.vw, what + ': the card runs off the window');
  assert.ok(l.off < 2, what + ': the card is off centre by ' + l.off);
  assert.equal(l.across, false, what + ': Home scrolls across');
  assert.equal(l.own, true, what + ': the landing is not its own scroll box');
}

const chip = async (home, id) => (await home.locator(`.wob-card[data-harness="${id}"] .wob-chip`).textContent()).trim();
const toc = (home, id) => home.locator(`.wob-toc-item[data-chapter="${id}"]`);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const problems = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark', locale: 'en-US', serviceWorkers: 'block' });
    await stubRoutes(context);
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    page.on('pageerror', e => problems.push('pageerror: ' + (e.stack || e.message)));
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });
    page.on('response', r => { if (r.status() >= 400) problems.push('http ' + r.status() + ' ' + r.url()); });
    await page.goto(login);
    await page.locator('#frames iframe.sframe.on').waitFor();
    // The OS scheme no longer matters: a theme is the root's data-theme (dark by default).
    const pinTheme = (pg, theme) => Promise.all(pg.frames().map(f => f.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme)));
    let home = await homeFrame(page);
    const pref = await page.evaluate(() => localStorage.getItem('ws.dashboard.railCollapsed'));

    // --- the 7-chapter hub opens on the first unfinished Basic step ----------------
    await home.locator('.wob[data-chapter="vrm"]').waitFor();
    assert.equal(await home.locator('.dlanding').getAttribute('data-onboarding'), 'card');
    assert.equal(await home.locator('.dguide').count(), 0, 'deprecated landing guide is removed');
    assert.equal(await home.locator('.wob-stage .wob[data-onboarding="card"]').count(), 1, 'hub sits inside .wob-stage');
    assert.equal(await home.locator('[data-wob-slot="release-notes"]').isHidden(), true, 'Release Notes slot exists and stays hidden');
    assert.equal(await home.locator('[data-wob-slot="release-notes-badge"]').isHidden(), true, 'Release Notes badge slot exists and stays hidden');
    assert.deepEqual(
      await home.locator('.wob-toc-list').evaluateAll(n => n.map(g => g.dataset.group)),
      ['basic', 'advanced']
    );
    assert.deepEqual(
      await home.locator('.wob-toc-item').evaluateAll(n => n.map(b => b.dataset.chapter)),
      ['harness', 'workflow', 'vrm', 'tier-routing', 'compaction', 'worktree', 'review-gates']
    );
    const homeGlobals = await home.evaluate(() => ({
      langs: Array.isArray(window.wsI18nLanguages) ? window.wsI18nLanguages : [],
      trAssets: window.wsTierRoutingAssets || null,
      cookie: document.cookie
    }));
    assert.equal(homeGlobals.langs.length, 11, 'window.wsI18nLanguages ships all 11 locales');
    assert.ok(homeGlobals.trAssets && /^\/s\//.test(homeGlobals.trAssets.css) && /^\/s\//.test(homeGlobals.trAssets.js) && /^\/s\//.test(homeGlobals.trAssets.i18n),
      'window.wsTierRoutingAssets publishes immutable /s/ URLs');
    assert.equal(/(?:^|;\s*)ws_dashboard_lang=/.test(homeGlobals.cookie), false, 'auto-seed never writes ws_dashboard_lang cookie');
    assert.equal(await toc(home, 'harness').getAttribute('data-status'), 'done', 'a ready harness checks Harnesses');
    assert.equal(await toc(home, 'workflow').getAttribute('data-status'), 'done', 'auto-seeded workflow.lang checks Workflow');
    assert.equal(await toc(home, 'vrm').getAttribute('aria-current'), 'step');
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), '2 of 3 done');
    assert.equal(await home.locator('[data-onboarding-skip], [data-onboarding-replay]').count(), 0, 'no Skip, no Replay');
    const visibleHubText = await home.locator('.wob').innerText();
    assert.equal(visibleHubText.includes('/settings?section='), false, 'no raw /settings?section= URL in visible text');
    assert.equal(await home.locator('[data-onboarding-settings-link]').getAttribute('data-href'), '/settings?section=companion');
    const seededSnap = await home.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    const snapVal = (snap, key) => {
      const e = (snap.entries || []).find(x => x.key === key && (!x.selectors || !x.selectors.harness || x.selectors.harness === '*'));
      return e ? e.value : undefined;
    };
    assert.equal(snapVal(seededSnap, 'workflow.lang'), 'English', 'one-time auto-seed writes workflow.lang from browser locale');
    assert.ok(snapVal(seededSnap, 'dashboard.lang_seeded') === true || snapVal(seededSnap, 'dashboard.lang_seeded') === 'true', 'one-time auto-seed flips dashboard.lang_seeded');
    docked(await layout(page, home), '1440');
    const tour = await page.evaluate(() => WsOnboarding.tour.filterSteps(WsOnboarding.tour.messages(wsT, 'avatar'), [document], 'x').map(s => s.target.selector));
    assert.equal(tour[0], '#rail .rail-session-panel', 'the tour frames the docked session list, not the rail button: ' + tour.join(' '));
    assert.ok(tour.includes('#rail .radd[data-add="ws"]') || tour.includes('#rail .rail-empty-add'), 'the tour frames + Add workspace: ' + tour.join(' '));

    const checkNoOverflow = async (label) => {
      await settle(page, home);
      const across = await home.locator('.wob').evaluate(card => [...card.querySelectorAll('*')]
        .filter(el => {
          if (el.closest('.wob-sr') || el.closest('.gscroll') || el.classList.contains('gscroll') || el.classList.contains('dinfo')) return false;
          if (el.clientWidth <= 1 || el.scrollWidth <= el.clientWidth + 1) return false;
          const cs = getComputedStyle(el);
          return cs.overflowX !== 'visible' && cs.textOverflow !== 'ellipsis';
        })
        .map(el => el.className + '(' + el.scrollWidth + '>' + el.clientWidth + ')'));
      assert.deepEqual(across, [], label + ': nothing in the hub overflows horizontally');
    };

    // --- Harnesses + Option A inline 4-tier & effort mapping drawer -----------------
    await toc(home, 'harness').click();
    await home.locator('.wob-card[data-harness="claude"][data-state="ready"]').waitFor();
    assert.equal(await home.locator('.wob-card[data-harness="codex"]').getAttribute('data-state'), 'missing');
    assert.equal(await home.locator('.wob-card[data-harness="agy"]').getAttribute('data-state'), 'signin');
    assert.deepEqual([await chip(home, 'claude'), await chip(home, 'agy'), await chip(home, 'codex')], ['Ready', 'Sign in required', 'Not installed']);
    assert.equal(await home.locator('[data-onboarding-pi="missing"]').count(), 1, 'Pi is an optional row');
    assert.equal(await home.locator('.wob-back').isHidden(), true);

    // Ready harness opens the 4-tier drawer inline with calm plan notice & zero overflow.
    await home.locator('[data-onboarding-tier-drawer="claude"]').waitFor();
    assert.equal(await home.locator('.wob-card[data-harness="claude"]').getAttribute('data-tier-open'), 'true');
    assert.match(await home.locator('.wob-ht-notice').textContent(), /opus|subscription/i);
    assert.deepEqual(
      await home.locator('[data-onboarding-tier-row]').evaluateAll(n => n.map(r => r.dataset.onboardingTierRow)),
      ['small', 'medium', 'large', 'xlarge']
    );
    const medModel = home.locator('[data-onboarding-tier-model="medium"]');
    const medEffort = home.locator('[data-onboarding-tier-effort="medium"]');
    const initMedModel = await medModel.inputValue();
    const initMedEffort = await medEffort.inputValue();
    const nextMedModel = initMedModel === 'haiku' ? 'opus' : 'haiku';
    const nextMedEffort = initMedEffort === 'low' ? 'high' : 'low';
    await medModel.selectOption(nextMedModel);
    await medEffort.selectOption(nextMedEffort);
    assert.equal(await home.locator('[data-onboarding-tier-save]').isEnabled(), true);
    await home.locator('[data-onboarding-tier-save]').click();
    await home.locator('.wob-ht-status[data-kind="ok"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-tier-save]').isEnabled(), false);

    // Tab switching & per-row reset persist against real daemon global snapshot.
    await home.locator('[data-onboarding-tier-tab="agy"]').click();
    await home.locator('[data-onboarding-tier-drawer="agy"]').waitFor();
    await home.locator('[data-onboarding-tier-tab="claude"]').click();
    await home.locator('[data-onboarding-tier-drawer="claude"]').waitFor();
    assert.equal(await medModel.inputValue(), nextMedModel, 'saved tier model persists across tab switch');
    assert.equal(await medEffort.inputValue(), nextMedEffort, 'saved tier effort persists across tab switch');
    await home.locator('[data-onboarding-tier-reset="medium"]').click();
    await home.locator('[data-onboarding-tier-row="medium"] .wob-ht-state[data-tone="default"]').waitFor();
    assert.equal(await medModel.inputValue(), initMedModel, 'row reset restores default model');
    assert.equal(await medEffort.inputValue(), initMedEffort, 'row reset restores default effort');
    await home.locator('[data-onboarding-tier-close]').click();
    assert.equal(await home.locator('[data-onboarding-tier-drawer]').count(), 0);
    await home.locator('[data-onboarding-tier-toggle="claude"]').click();
    await home.locator('[data-onboarding-tier-drawer="claude"]').waitFor();
    const tierOverflow = await home.locator('.wob').evaluate(card => [...card.querySelectorAll('*')]
      .filter(el => !el.closest('.wob-sr') && el.clientWidth > 1 && el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX !== 'visible')
      .map(el => el.className));
    assert.deepEqual(tierOverflow, [], 'Harnesses + Option A tier drawer never overflows horizontally');
    const settingsBtn = home.locator('[data-onboarding-tiers-settings]');
    assert.equal(await settingsBtn.isVisible(), true, 'All agent settings link is visible');
    await settingsBtn.click();
    await page.locator('#workflow-settings[open] iframe').waitFor();
    const settingsSrc = await page.locator('#workflow-settings iframe').getAttribute('src');
    assert.match(settingsSrc || '', /\/settings\?section=agents\b/, 'All agent settings opens /settings?section=agents');
    await page.evaluate(() => document.getElementById('workflow-settings').dispatchEvent(new Event('cancel', { cancelable: true })));
    await page.waitForFunction(() => !document.getElementById('workflow-settings').open && location.pathname === '/');
    await home.locator('[data-onboarding-tier-drawer="claude"]').waitFor();
    await shot(page, 'live-ch1-wide.png', home);
    await pinTheme(page, 'light');
    await shot(page, 'live-ch1-light-wide.png', home);
    await pinTheme(page, 'dark');

    // --- Ch. 2: Workflow & Whiteboard (11-locale picker + live toggles) ------------
    await home.locator('.wob-next').click();
    await home.locator('.wob[data-chapter="workflow"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-settings-link]').getAttribute('data-href'), '/settings?section=workflow');
    const langSel = home.locator('[data-wob-config="workflow.lang"]');
    await langSel.waitFor();
    const langOpts = await langSel.locator('option').evaluateAll(opts => opts.map(o => o.value).filter(Boolean));
    assert.equal(langOpts.length, 11, 'Ch. 2 language picker lists all 11 locales');
    assert.equal(await langSel.inputValue(), 'English');
    const koLang = homeGlobals.langs.find(l => l.code === 'ko');
    assert.ok(koLang && koLang.name, 'ko locale exists in window.wsI18nLanguages');
    await langSel.selectOption(koLang.name);
    await home.locator('[data-wob-row="workflow.lang"] .wob-row-status[data-kind="ok"]').waitFor();
    assert.equal(await home.evaluate(() => /(?:^|;\s*)ws_dashboard_lang=/.test(document.cookie)), false,
      'changing workflow.lang never writes ws_dashboard_lang cookie');
    await home.locator('[data-wob-config="workflow.prefer_subagent"] [data-wob-choice="on"]').click();
    await home.locator('[data-wob-row="workflow.prefer_subagent"] .wob-row-status[data-kind="ok"]').waitFor();
    await home.locator('[data-wob-config="workflow.whiteboard_enabled"] [data-wob-choice="on"]').click();
    await home.locator('[data-wob-row="workflow.whiteboard_enabled"] .wob-row-status[data-kind="ok"]').waitFor();
    const ch2Snap = await home.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    assert.equal(snapVal(ch2Snap, 'workflow.lang'), koLang.name);
    assert.equal(snapVal(ch2Snap, 'workflow.prefer_subagent'), 'on');
    assert.equal(snapVal(ch2Snap, 'workflow.whiteboard_enabled'), 'on');
    await checkNoOverflow('ch2-workflow');
    await shot(page, 'live-ch2-wide.png', home);

    // --- Ch. 3: Companion & Live Tour ----------------------------------------------
    const bothThemes = async (name) => {
      await checkNoOverflow(name);
      await home.locator('.wob-main').evaluate(el => el.scrollIntoView({ block: 'start' }));
      await shot(page, name + '-dark.png', home);
      await pinTheme(page, 'light');
      await shot(page, name + '-light.png', home);
      await pinTheme(page, 'dark');
    };
    await home.locator('.wob-next').click();
    const vrm = home.locator('.wob-vrm[data-state="empty"]');
    await vrm.waitFor();
    assert.equal(await home.locator('[data-onboarding-tour-section]').count(), 1, 'Live Tour section is embedded inside Ch. 3');
    assert.deepEqual(await home.locator('.wob-feat').evaluateAll(n => n.map(f => f.dataset.feature)), ['chat', 'avatar', 'guide']);
    assert.deepEqual(await home.locator('[data-onboarding-level]').evaluateAll(n => n.map(b => b.dataset.onboardingLevel)), ['off', 'messenger', 'avatar']);
    if (await vrm.getAttribute('data-level') !== 'off') {
      await home.locator('[data-onboarding-level="off"]').click();
      await home.locator('.wob-vrm[data-level="off"]').waitFor();
    }
    // Off: the step stays unfinished; the cast is one collapsed, dimmed, inert note.
    assert.equal(await home.locator('.wob-tier[data-tier="avatar"]').getAttribute('data-dim'), '1', 'off dims the avatar opt-in');
    assert.equal(await home.locator('.wob-tier[data-tier="official"], .wob-tier[data-tier="byo"]').count(), 0, 'off keeps the cast collapsed');
    assert.equal(await toc(home, 'vrm').getAttribute('data-status'), 'todo', 'off leaves the step unfinished');
    await bothThemes('f2-step2-off');

    // Messenger: done at once, with the confirmation and its quick links.
    await home.locator('[data-onboarding-level="messenger"]').click();
    await home.locator('.wob-vrm[data-level="messenger"] [data-onboarding-ready="messenger"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-level="messenger"]').getAttribute('aria-checked'), 'true');
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="done"]').waitFor();
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), '3 of 3 done', 'messenger finishes the step');
    assert.equal(await home.locator('[data-onboarding-open-messenger]').isVisible(), true, 'the framed Home offers to open the Messenger');
    assert.equal(await home.locator('[data-onboarding-persona]').isVisible(), true);
    assert.equal(await home.locator('.wob-tier[data-tier="avatar"]').getAttribute('data-dim'), '1', 'the VRM picker stays collapsed and muted');
    await bothThemes('f2-step2-messenger');
    await home.locator('[data-onboarding-open-messenger]').click();
    await page.waitForFunction(() => window.WsCompanionMessenger && window.WsCompanionMessenger.isOpen(), null, { timeout: 5000 });
    await page.evaluate(() => window.WsCompanionMessenger.close());
    await page.waitForFunction(() => !window.WsCompanionMessenger.isOpen());

    // Avatar: the official cast and bring-your-own expand; done only with a pack.
    await home.locator('[data-onboarding-level="avatar"]').click();
    await home.locator('.wob-vrm[data-level="avatar"] .wob-tier[data-tier="official"]:not([data-dim])').waitFor();
    assert.equal(await home.locator('[data-onboarding-level="avatar"]').getAttribute('aria-checked'), 'true');
    assert.equal(await home.locator('[data-onboarding-official]').isEnabled(), true);
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="todo"]').waitFor();
    await bothThemes('f2-step2-avatar');
    await home.locator('[data-onboarding-official]').click();
    const note = home.locator('[data-onboarding-official-note="empty"]');
    await note.waitFor();
    assert.match(await note.textContent(), /publishing soon/i, 'an empty catalog gets the honest note');
    assert.equal(await home.locator('[data-onboarding-official]').isDisabled(), true);
    assert.deepEqual(await home.locator('.wob-castcard').evaluateAll(n => n.map(c => c.dataset.cast)), ['official', 'byo'], 'the official cast and your own .vrm, no placeholder');
    assert.equal(await home.locator('[data-onboarding-file]').getAttribute('accept'), '.vrm');
    assert.equal(await home.locator('[data-onboarding-settings="companion"]').count(), 0, 'no installed packs yet, no quick-pick list');
    assert.equal(await toc(home, 'vrm').getAttribute('data-status'), 'todo', 'avatar without a pack is not done');
    // Bring your own: the pill opens the picker; the import activates the new pack.
    const [chooser] = await Promise.all([page.waitForEvent('filechooser'), home.locator('[data-onboarding-byo]').click()]);
    assert.equal(chooser.isMultiple(), false);
    await chooser.setFiles({ name: 'Onboarding Mine.vrm', mimeType: 'model/gltf-binary', buffer: vrm1(5) });
    await home.locator('[data-onboarding-byo]', { hasText: 'In use' }).waitFor();
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="done"]').waitFor();
    assert.match(await home.locator('[data-onboarding-ready="avatar"]').textContent(), /Onboarding Mine/, 'the imported pack answers');
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), '3 of 3 done');
    assert.equal(await home.locator('.wob-pack[data-active]').count(), 1, 'the quick picks list the import as active');
    assert.equal(await home.locator('[data-onboarding-settings="companion"]').isVisible(), true);
    const cfg = await home.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    const value = (k) => { const e = (cfg.entries || []).find(x => x.key === k); return e ? e.value : undefined; };
    assert.equal(value('dashboard.companion_level'), 'avatar');
    assert.ok(value('dashboard.companion_pack'), 'the uploaded pack is the active one');
    await home.locator('.wob-main').evaluate(el => el.scrollIntoView({ block: 'start' }));
    await shot(page, 'live-ch3-wide.png', home);

    // --- Live tour embedded inside Ch. 3 over the shell ----------------------------
    await home.locator('.wob-tour[data-phase="intro"]').waitFor();
    await home.locator('[data-onboarding-tour-start]').click();
    const intro = page.locator('.dg-intro');
    await intro.waitFor();
    assert.match(await intro.textContent(), /Welcome to Werkschaft/, 'the Game Intro title card plays');
    await home.locator('.wob-tour[data-phase="running"]').waitFor();
    const badge = page.locator('.dg-hud-badge');
    await badge.waitFor();
    const total = Number((await badge.textContent()).match(/(\d+)\s*$/)[1]);
    assert.ok(total >= 5, 'the docked rail, search, Settings, and Home are framed, got ' + total);
    assert.match(await badge.textContent(), /^1\b/);
    assert.equal(await page.locator('.dg-hud-prev').isHidden(), true);
    await intro.waitFor({ state: 'detached' });
    await shot(page, 'live-ch3-tour-wide.png', home);
    await page.locator('.dg-hud-next').click();
    await page.locator('.dg-hud-badge', { hasText: new RegExp('^2\\b') }).waitFor();
    await home.locator('.wob-tour-status', { hasText: '2 / ' + total }).waitFor();
    await page.locator('.dg-hud-prev').click();
    await page.locator('.dg-hud-badge', { hasText: new RegExp('^1\\b') }).waitFor();
    for (let i = 1; i < total; i++) await page.locator('.dg-hud-next').click();
    const finish = page.locator('.dg-hud-finish');
    await finish.waitFor();
    assert.equal((await finish.textContent()).trim(), 'Done');
    await finish.click();
    await home.locator('[data-onboarding-done]').waitFor();
    await home.locator('[data-onboarding-badge][data-state="done"]').waitFor();
    assert.equal(await home.evaluate(() => localStorage.getItem('ws.onboarding.done')), '1');
    const stored = await home.evaluate(async () => {
      const r = await fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' });
      const e = ((await r.json()).entries || []).find(x => x.key === 'dashboard.onboarding_completed');
      return e ? e.value : null;
    });
    assert.ok(stored === true || stored === 'true', 'completion is persisted globally, got ' + JSON.stringify(stored));
    assert.equal(await page.locator('.dg-hud').count() === 0 || await page.locator('.dg-hud').isHidden(), true, 'the guide HUD is gone');
    // Backward-compatible open("tour") alias routes cleanly to Ch. 3 ("vrm").
    await toc(home, 'harness').click();
    await home.locator('.wob[data-chapter="harness"]').waitFor();
    await home.evaluate(() => window.WsOnboarding.open('tour'));
    await home.locator('.wob[data-chapter="vrm"]').waitFor();

    // --- Ch. 4: Playbook Tier Routing (3-stage diagram + lazy live .tr-card) -------
    await toc(home, 'tier-routing').click();
    await home.locator('.wob[data-chapter="tier-routing"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-settings-link]').getAttribute('data-href'), '/settings?section=tier_routing');
    await home.locator('[data-wob-rt-diagram]').waitFor();
    await home.locator('[data-wob-scenario="review"]').click();
    assert.equal(await home.locator('[data-wob-scenario="review"]').getAttribute('aria-selected'), 'true');
    assert.match(await home.locator('[data-wob-rt-diagram]').textContent(), /review:medium/);
    await home.locator('[data-wob-diagram-toggle]').click();
    assert.equal(await home.locator('[data-wob-diagram-toggle]').getAttribute('aria-expanded'), 'false');
    await home.locator('[data-wob-diagram-toggle]').click();
    assert.equal(await home.locator('[data-wob-diagram-toggle]').getAttribute('aria-expanded'), 'true');
    await home.locator('[data-wob-tr-host] .tr-card[data-tier-routing="1"] .stage-wrap').waitFor();
    await checkNoOverflow('ch4-tier-routing');
    await shot(page, 'live-ch4-wide.png', home);
    await home.locator('[data-wob-tr-host] .tr-card').evaluate(el => el.scrollIntoView({ block: 'start' }));
    await shot(page, 'live-ch4-graph-wide.png', home);

    // --- Ch. 5: Context & Compaction (modes + shared WsCompactionWidget + numeric UX)
    await toc(home, 'compaction').click();
    await home.locator('.wob[data-chapter="compaction"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-settings-link]').getAttribute('data-href'), '/settings?section=compaction');
    await home.locator('[data-cmp-widget="1"]').waitFor();
    const softInput = home.locator('[data-cmp-input="soft"]');
    const hardInput = home.locator('[data-cmp-input="hard"]');
    await softInput.waitFor();
    const origSoft = await softInput.inputValue();
    // Numeric input UX: focus-select, invalid string reverts on blur, Enter commits.
    await softInput.focus();
    const selLen = await softInput.evaluate(el => el.selectionEnd - el.selectionStart);
    assert.ok(selLen === origSoft.length, 'focus selects full numeric value');
    await softInput.fill('abc');
    await softInput.blur();
    assert.equal(await softInput.inputValue(), origSoft, 'invalid input reverts on blur');
    await softInput.focus();
    await softInput.fill('190');
    await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.status() === 200),
      softInput.press('Enter')
    ]);
    const ch5Snap1 = await home.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    assert.equal(snapVal(ch5Snap1, 'compaction.lead_advisory'), '70%|190k', 'Ch. 5 saves soft threshold as 70%|190k');
    // Legacy custom-% sibling preservation: hard edit keeps soft's stored "65%".
    const setLegacyOk = await home.evaluate(() => fetch('/api/config/set', {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scope: 'global', key: 'compaction.lead_advisory', value: '65%', selectors: { harness: '*' } })
    }).then(r => r.ok));
    assert.equal(setLegacyOk, true, 'set legacy 65% threshold');
    await toc(home, 'harness').click();
    await home.locator('.wob[data-chapter="harness"]').waitFor();
    await home.evaluate(() => window.WsOnboarding.controller().revalidate());
    await toc(home, 'compaction').click();
    await home.locator('[data-cmp-kind="soft"] [data-cmp-legacy="1"]').waitFor();
    assert.match(await home.locator('[data-cmp-kind="soft"] [data-cmp-legacy="1"]').textContent(), /65%/);
    await hardInput.focus();
    await hardInput.fill('260');
    await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.status() === 200),
      hardInput.press('Enter')
    ]);
    const ch5Snap2 = await home.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    assert.equal(snapVal(ch5Snap2, 'compaction.lead_hard'), '80%|260k', 'Ch. 5 saves hard threshold as 80%|260k');
    assert.equal(snapVal(ch5Snap2, 'compaction.lead_advisory'), '65%', 'hard edit preserves legacy 65% soft sibling');
    // Restore clean numeric threshold for visual screenshots.
    await home.evaluate(() => fetch('/api/config/reset', {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scope: 'global', key: 'compaction.lead_advisory', selectors: { harness: '*' } })
    }));
    await home.evaluate(() => fetch('/api/config/reset', {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scope: 'global', key: 'compaction.lead_hard', selectors: { harness: '*' } })
    }));
    await toc(home, 'harness').click();
    await home.evaluate(() => window.WsOnboarding.controller().revalidate());
    await toc(home, 'compaction').click();
    await home.locator('[data-cmp-widget="1"]').waitFor();
    await checkNoOverflow('ch5-compaction');
    await shot(page, 'live-ch5-wide.png', home);
    await home.locator('[data-cmp-widget="1"]').evaluate(el => el.scrollIntoView({ block: 'start' }));
    await shot(page, 'live-ch5-widget-wide.png', home);

    // --- Ch. 6: Worktree Management (project-scoped + numeric UX) ------------------
    await toc(home, 'worktree').click();
    await home.locator('.wob[data-chapter="worktree"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-settings-link]').getAttribute('data-href'), '/settings?section=profiles');
    const staleInput = home.locator('[data-wob-config="worktree.nudge_stale_days"]');
    await staleInput.waitFor();
    const origStale = await staleInput.inputValue();
    await staleInput.focus();
    await staleInput.fill('notanumber');
    await staleInput.blur();
    assert.equal(await staleInput.inputValue(), origStale, 'worktree numeric input reverts invalid value');
    await staleInput.focus();
    await staleInput.fill('14');
    await staleInput.press('Enter');
    await home.locator('[data-wob-row="worktree.nudge_stale_days"] .wob-row-status[data-kind="ok"]').waitFor();
    const projCh6 = await home.evaluate(() => fetch('/api/config/snapshot?scope=project', { credentials: 'same-origin' }).then(r => r.json()));
    assert.equal(Number(snapVal(projCh6, 'worktree.nudge_stale_days')), 14);
    await checkNoOverflow('ch6-worktree');
    await shot(page, 'live-ch6-wide.png', home);

    // --- Ch. 7: Review & Quality Gates (project-scoped + numeric UX) ---------------
    await toc(home, 'review-gates').click();
    await home.locator('.wob[data-chapter="review-gates"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-settings-link]').getAttribute('data-href'), '/settings?section=workflow');
    await home.locator('[data-wob-config="review.watermark_mode"] [data-wob-choice="nudge"]').click();
    await home.locator('[data-wob-row="review.watermark_mode"] .wob-row-status[data-kind="ok"]').waitFor();
    const mergesInput = home.locator('[data-wob-config="review.watermark_merges"]');
    await mergesInput.waitFor();
    const origMerges = await mergesInput.inputValue();
    await mergesInput.focus();
    await mergesInput.fill('xyz');
    await mergesInput.blur();
    assert.equal(await mergesInput.inputValue(), origMerges, 'review numeric input reverts invalid value');
    await mergesInput.focus();
    await mergesInput.fill('15');
    await mergesInput.press('Enter');
    await home.locator('[data-wob-row="review.watermark_merges"] .wob-row-status[data-kind="ok"]').waitFor();
    const projCh7 = await home.evaluate(() => fetch('/api/config/snapshot?scope=project', { credentials: 'same-origin' }).then(r => r.json()));
    assert.equal(snapVal(projCh7, 'review.watermark_mode'), 'nudge');
    assert.equal(Number(snapVal(projCh7, 'review.watermark_merges')), 15);
    await checkNoOverflow('ch7-review-gates');
    await shot(page, 'live-ch7-wide.png', home);

    // --- Settings /settings?section=compaction shared widget + numeric UX ----------
    await page.goto(origin + '/settings?section=compaction');
    const settingsHandle = await page.locator('#workflow-settings[open] iframe').elementHandle();
    const settingsFrame = await settingsHandle.contentFrame();
    await settingsFrame.locator('[data-cmp-widget="1"]').waitFor();
    const sSoft = settingsFrame.locator('[data-cmp-input="soft"]');
    await sSoft.waitFor();
    const sOrig = await sSoft.inputValue();
    await sSoft.focus();
    await sSoft.fill('nope');
    await sSoft.blur();
    assert.equal(await sSoft.inputValue(), sOrig, 'Settings compaction numeric input reverts invalid value');
    await sSoft.focus();
    await sSoft.fill('185');
    await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.status() === 200),
      sSoft.press('Enter')
    ]);
    const sSnap = await settingsFrame.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    assert.equal(snapVal(sSnap, 'compaction.lead_advisory'), '70%|185k', 'Settings compaction saves 70%|185k');
    await shot(page, 'live-settings-compaction-wide.png', settingsFrame);
    await page.evaluate(() => document.getElementById('workflow-settings').dispatchEvent(new Event('cancel', { cancelable: true })));
    await page.waitForFunction(() => !document.getElementById('workflow-settings').open && location.pathname === '/');
    home = await homeFrame(page);

    // --- viewport fit: the card never scrolls the page, its chapter body scrolls ------------
    await page.setViewportSize({ width: 1280, height: 720 });
    await toc(home, 'harness').click();
    await home.locator('.wob-card[data-harness="claude"]').waitFor();
    await home.evaluate(() => { const b = document.querySelector('.wob-body'); const f = document.createElement('div'); f.id = 'qa-fill'; f.style.height = '1600px'; b.appendChild(f); });
    await settle(page, home);
    const fit = () => home.evaluate(() => {
      const box = s => document.querySelector(s).getBoundingClientRect(), L = document.querySelector('.dlanding'), B = document.querySelector('.wob-body');
      return { lh: L.scrollHeight, lc: L.clientHeight, lt: L.scrollTop, ov: getComputedStyle(B).overflowY, bs: B.scrollHeight > B.clientHeight, st: B.scrollTop,
        logo: box('.dlogo'), landing: box('.dlanding'), wob: box('.wob'), toc: box('.wob-toc'), crumb: box('.wob-crumb'), foot: box('.wob-foot') };
    });
    let f = await fit();
    assert.ok(f.lh <= f.lc + 1, 'the landing does not scroll vertically: ' + f.lh + ' > ' + f.lc);
    assert.ok(f.wob.top >= f.landing.top && f.wob.bottom <= f.landing.bottom + 1, 'the card fits inside the landing');
    assert.equal(f.ov, 'auto', 'the chapter body scrolls on its own');
    assert.equal(f.bs, true, 'the filled body overflows');
    await home.locator('.wob-body').hover();
    await page.mouse.wheel(0, 400);
    await home.waitForFunction(() => document.querySelector('.wob-body').scrollTop > 0);
    const g = await fit();
    assert.equal(g.lt, 0, 'the landing stays at the top');
    assert.ok(g.st > 0, 'the body scrolled');
    for (const k of ['logo', 'toc', 'crumb', 'foot']) assert.equal(g[k].top, f[k].top, k + ' stays pinned');
    assert.ok(g.foot.bottom <= g.wob.bottom + 1 && g.foot.top >= g.wob.top, 'the footer stays inside the card');
    await shot(page, '02-home-onboarding-internal-scroll.png', home);
    await home.evaluate(() => document.getElementById('qa-fill').remove());
    await page.setViewportSize({ width: 1440, height: 900 });
    await settle(page, home);
    await shot(page, '01-home-onboarding-desktop.png', home);

    // --- reload: the server value keeps the setup complete --------------------------------------
    await home.evaluate(() => localStorage.removeItem('ws.onboarding.done'));
    await page.reload();
    home = await homeFrame(page);
    await home.locator('.wob[data-chapter="harness"]').waitFor();
    await home.locator('[data-onboarding-badge][data-state="done"]').waitFor();
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), 'Setup complete');

    // --- narrow (960x840 & 1024x768): the rail stays docked and the card fits ------
    await page.setViewportSize({ width: 960, height: 840 });
    await settle(page, home);
    let l = await layout(page, home);
    docked(l, '960x840');
    await toc(home, 'harness').click();
    await home.locator('.wob-card[data-harness="claude"]').waitFor();
    await checkNoOverflow('960-ch1');
    await shot(page, 'live-ch1-narrow.png', home);
    await toc(home, 'tier-routing').click();
    await home.locator('[data-wob-tr-host] .tr-card[data-tier-routing="1"] .stage-wrap').waitFor();
    await checkNoOverflow('960-ch4');
    await shot(page, 'live-ch4-narrow.png', home);
    await toc(home, 'compaction').click();
    await home.locator('[data-cmp-widget="1"]').waitFor();
    await checkNoOverflow('960-ch5');
    await shot(page, 'live-ch5-narrow.png', home);
    await toc(home, 'review-gates').click();
    await home.locator('[data-wob-config="review.watermark_mode"]').waitFor();
    await checkNoOverflow('960-ch7');
    await shot(page, 'live-ch7-narrow.png', home);

    await page.setViewportSize({ width: 1024, height: 768 });
    await settle(page, home);
    l = await layout(page, home);
    docked(l, '1024');
    assert.ok(l.tocWidth <= 220.5, '1024: the contents column narrows, got ' + l.tocWidth);
    await toc(home, 'harness').click();
    await home.locator('.wob-card[data-harness="claude"]').waitFor();
    // Ctrl+` on Home (from the frame, then from the shell) leaves the docked
    // rail and the stored preference alone: no overlay class, no write.
    for (const from of ['frame', 'shell']) {
      if (from === 'shell') await page.locator('.rail-home').focus();
      await page.keyboard.press('Control+Backquote');
      await settle(page, home);
      l = await layout(page, home);
      docked(l, '1024 Ctrl+` from the ' + from);
      assert.equal(await page.evaluate(() => document.documentElement.classList.contains('rail-open')), false, '1024 Ctrl+` from the ' + from + ' opens no rail overlay');
      assert.equal(l.pref, pref, '1024 Ctrl+` from the ' + from + ' keeps the rail preference');
    }
    await page.setViewportSize({ width: 560, height: 800 });
    await settle(page, home);
    l = await layout(page, home);
    assert.ok(l.mainTop > l.tocTop, '560: the contents stack above the chapter');
    assert.equal(l.across, false, '560: Home scrolls across');

    // --- wide with a collapsed preference: Home docks the rail, the preference stays -------
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.dashboard.railCollapsed')), pref, 'Home never writes the rail preference');
    await page.evaluate(() => localStorage.setItem('ws.dashboard.railCollapsed', '1'));
    await page.setViewportSize({ width: 1700, height: 900 });
    await page.reload();
    home = await homeFrame(page);
    await settle(page, home);
    l = await layout(page, home);
    assert.equal(l.collapsed, 'true', '1700: the collapsed preference applies');
    docked(l, '1700 collapsed');
    assert.equal(l.pref, '1', '1700: the preference stays stored');
    await page.locator('.rail-home').focus();
    await page.keyboard.press('Control+Backquote');
    await settle(page, home);
    l = await layout(page, home);
    assert.equal(l.collapsed, 'true', '1700: Ctrl+` on Home keeps the collapsed state');
    assert.equal(l.pref, '1', '1700: Ctrl+` on Home keeps the stored preference');
    docked(l, '1700 collapsed after Ctrl+`');

    // --- Settings loaded at /settings over Home, then closed ------------------------------
    // Closing names the Home route (the rail docks at 1440), and Home reads the
    // config again: a completion reset while the modal was open shows at once.
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(origin + '/settings?section=dashboard');
    await page.locator('#workflow-settings[open] iframe').waitFor();
    home = await homeFrame(page);
    assert.equal(await page.evaluate(() => document.documentElement.hasAttribute('data-home-rail')), false, '/settings is not Home yet');
    await home.locator('[data-onboarding-badge][data-state="done"]').waitFor();
    const reset = await page.evaluate(() => fetch('/api/config/set', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scope: 'global', key: 'dashboard.onboarding_completed', value: false }) }).then(r => r.ok));
    assert.equal(reset, true, 'the completion reset is saved');
    await page.evaluate(() => document.getElementById('workflow-settings').dispatchEvent(new Event('cancel', { cancelable: true })));
    await page.waitForFunction(() => location.pathname === '/' && document.documentElement.hasAttribute('data-home-rail'));
    await home.locator('[data-onboarding-badge][data-state="progress"]').waitFor();
    assert.equal(await home.evaluate(() => localStorage.getItem('ws.onboarding.done')), null, 'the completion cache follows the reset');
    await settle(page, home);
    docked(await layout(page, home), '1440 after closing /settings');

    assert.deepEqual(problems, [], 'zero console errors');
    console.log('onboarding card: ok (' + total + ' tour steps)');
  } catch (err) {
    if (problems.length) console.error('BROWSER PROBLEMS:\n' + problems.join('\n'));
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exit(1);
});
