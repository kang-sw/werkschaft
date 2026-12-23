'use strict';

// Run by TestWorkflowModeUIBrowser against real isolated wsdashboard daemons
// backed by production mcp.DashboardConfigBackend.
//
// Exercises:
//  1. Fresh Page 0 mode selector -> click Vanilla -> real global write &
//     snapshot refresh -> Vanilla Tutorial Hub (5 visible chapters, renumbered
//     1..5, hidden SW chapters note, non-SW copy, mode bar).
//  2. Tutorial Hub Ch. 4 shared WsSettingsTierRouting mode filter chips:
//     defaults to vanilla, role counts match live daemon view, custom group
//     stays visible, wsflow-only role hidden, chip switching updates graph.
//  3. Returning user rules: reload with explicit global mode opens Hub (not
//     Page 0); Switch Workflow Mode reopens Page 0 with Back button & current
//     default pill; Page 0 scopes link opens Settings; selecting wsflow writes
//     global & transitions to 7-chapter wsflow Hub (1..7) + Hub Ch. 4 defaults
//     to wsflow; resetting global to builtin while onboarding_completed=true
//     still lands on Hub (returning user).
//  4. Plain-folder fallback badge in Home Hub mode-bar, shell rail, and
//     Settings (non-Git folder falls back to Vanilla with 5 chapters while
//     global stays builtin wsflow).
//  5. Settings workflow.mode across all scopes: global (save/reset + persist),
//     plain-folder project (fallback badge -> explicit vanilla clears fallback
//     -> reset restores fallback + persist), Git project (save/reset without
//     changing global + persist), Git session (save/reset + persist), Git repo
//     (draft proposal without writing disk + discard), builtin (read-only).
//  6. Settings Tier Routing (/settings?section=tier_routing) mode filter chips:
//     defaults to active effective mode, role counts match daemon view, custom
//     user group stays visible, switching filters closes hidden inspector,
//     saving visible edit under vanilla filter preserves hidden wsflow-only
//     role override across reload & API verification.
//  7. Optional WS_WORKFLOW_MODE_SHOTS (absolute dir, off by default): captures
//     dark & light live originals + approved mockup captures (in a separate
//     isolated context via pathToFileURL, untouched) + paired labeled 1500x550
//     side-by-side comparison PNGs. Test assertions never depend on the mockup.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');

const cfg = JSON.parse(process.argv[2]);
const shots = cfg.shots || '';
if (shots) fs.mkdirSync(shots, { recursive: true });

const VANILLA_CHAPTERS = ['harness', 'workflow', 'vrm', 'tier-routing', 'compaction'];
const WSFLOW_CHAPTERS = ['harness', 'workflow', 'vrm', 'tier-routing', 'compaction', 'worktree', 'review-gates'];

async function settle(...docs) {
  for (const d of docs) {
    if (!d) continue;
    await d.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await d.waitForFunction(() => document.getAnimations().every(a =>
      a.playState !== 'running' || a.effect.getComputedTiming().iterations === Infinity));
  }
}

async function stubAuxRoutes(context, origin) {
  await context.route(url => url.origin === origin && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await context.route(url => url.origin === origin && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/account/status', route =>
    route.fulfill({
      json: {
        harness_auth: [{ harness: 'agy', label: 'Antigravity', probed: true, available: true, auth_required: false, sign_in: { state: 'idle' } }],
        pi_runtime: { installed: false, installing: false }
      }
    }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/brain', route =>
    route.fulfill({ json: { replyId: '', ready: false } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/agents', route =>
    route.fulfill({ json: { resolved_agents: {} } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/sources/fetch', route =>
    route.fulfill({ json: { listing: { source: 'official', kind: 'zip', official: true, name: 'Werkschaft official packs', packs: [], errors: [] } } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/locks', route =>
    route.fulfill({ json: { pool: { active: 0, limit: 0 }, running: [], queued: [], history: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/alerts/history', route =>
    route.fulfill({ json: { entries: [] } }));
}

async function ensureRailVisible(page) {
  await waitUntil('rail or toggle button mounts', async () => {
    const state = await page.evaluate(() => {
      const rail = document.querySelector('#rail');
      const btn = document.querySelector('#railbtn');
      const railVis = !!(rail && getComputedStyle(rail).display !== 'none' && rail.getBoundingClientRect().width > 0);
      const btnVis = !!(btn && getComputedStyle(btn).display !== 'none' && btn.getBoundingClientRect().width > 0);
      return { railVis, btnVis };
    });
    return (state.railVis || state.btnVis) ? true : { ok: false, detail: JSON.stringify(state) };
  });
  const railVisible = await page.locator('#rail').isVisible();
  if (!railVisible && await page.locator('#railbtn').isVisible()) {
    await page.locator('#railbtn').click();
  }
  await page.locator('#rail').waitFor({ state: 'visible' });
}

async function setTheme(page, theme, ...frames) {
  await page.evaluate(t => {
    document.cookie = 'ws_dashboard_theme=' + t + '; Path=/; SameSite=Lax; Max-Age=31536000';
    document.documentElement.setAttribute('data-theme', t);
  }, theme);
  const gBtn = page.locator(`#gmenu [data-theme-set="${theme}"]`);
  if (await gBtn.count()) {
    await gBtn.dispatchEvent('click');
  }
  await Promise.all(page.frames().map(f =>
    f.evaluate(t => {
      if (document && document.documentElement) document.documentElement.setAttribute('data-theme', t);
    }, theme).catch(() => {})
  ));
  await waitUntil(`theme applies ${theme}`, async () => {
    const ok = await page.evaluate(t => document.documentElement.getAttribute('data-theme') === t, theme);
    return ok ? true : { ok: false, detail: 'shell theme not yet ' + theme };
  });
  await settle(page, ...frames);
}

async function captureThemes(page, baseName, frames, captureFn) {
  if (!shots) return {};
  const paths = {};
  for (const theme of ['dark', 'light']) {
    await setTheme(page, theme, ...frames);
    const outPath = path.join(shots, `live-${theme}-${baseName}.png`);
    if (captureFn) {
      await captureFn(outPath, theme);
    } else {
      await page.screenshot({ path: outPath });
    }
    paths[theme] = outPath;
  }
  await setTheme(page, 'dark', ...frames);
  return paths;
}

async function verifyRailFallbackBadgeGeometry(page, section, label) {
  const badge = section.locator('.wsbar [data-workflow-mode-fallback="non_git_workspace"]');
  await badge.waitFor({ state: 'visible' });
  const metrics = await section.locator('.wsbar').evaluate(bar => {
    const b = bar.querySelector('[data-workflow-mode-fallback="non_git_workspace"]');
    const rail = document.getElementById('rail');
    const rlist = document.getElementById('rlist');
    const rect = el => {
      const r = el.getBoundingClientRect();
      return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height };
    };
    const bcs = getComputedStyle(b);
    const padLeft = parseFloat(bcs.paddingLeft) || 0;
    const padRight = parseFloat(bcs.paddingRight) || 0;
    const range = document.createRange();
    const textRects = [];
    const walker = document.createTreeWalker(b, NodeFilter.SHOW_TEXT);
    let node;
    while ((node = walker.nextNode())) {
      if ((node.nodeValue || '').trim()) {
        range.selectNodeContents(node);
        const rr = range.getBoundingClientRect();
        textRects.push({ text: node.nodeValue, left: rr.left, right: rr.right, top: rr.top, bottom: rr.bottom, width: rr.width });
      }
    }
    const barR = rect(bar);
    const badgeR = rect(b);
    const nm = bar.querySelector('.wstog .nm');
    const controls = Array.from(bar.querySelectorAll('.wstog, .rfh, .rgit, .rnew, .radd, .rforget, .r-config-gear, .ct, .chip.perm'))
      .filter(el => {
        const cs = getComputedStyle(el);
        const r = el.getBoundingClientRect();
        return cs.display !== 'none' && cs.visibility !== 'hidden' && r.width > 0 && r.height > 0;
      })
      .map(el => ({ cls: el.className, rect: rect(el) }));
    return {
      text: (b.textContent || '').trim(),
      title: (b.getAttribute('title') || '').trim(),
      ariaLabel: (b.getAttribute('aria-label') || '').trim(),
      badgePos: bcs.position,
      badgeScrollWidth: b.scrollWidth,
      badgeClientWidth: b.clientWidth,
      badgeRect: badgeR,
      padLeft,
      padRight,
      textRects,
      barRect: barR,
      barOverflowX: bar.scrollWidth > bar.clientWidth + 1,
      railOverflowX: rail ? rail.scrollWidth > rail.clientWidth + 1 : false,
      rlistOverflowX: rlist ? rlist.scrollWidth > rlist.clientWidth + 1 : false,
      docOverflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
      nmText: nm ? (nm.textContent || '').trim() : '',
      nmScrollWidth: nm ? nm.scrollWidth : 0,
      nmClientWidth: nm ? nm.clientWidth : 0,
      nmRect: nm ? rect(nm) : null,
      hasCount: !!bar.querySelector('.ct'),
      hasGear: !!bar.querySelector('.r-config-gear'),
      controls
    };
  });

  assert.ok(metrics.text.length > 0 && !/\bjs\.[a-z0-9_.-]+/i.test(metrics.text),
    `${label}: fallback badge renders localized text, got ${JSON.stringify(metrics.text)}`);
  assert.ok(metrics.title.length > 0 && !/\bjs\.[a-z0-9_.-]+/i.test(metrics.title),
    `${label}: fallback badge retains localized tooltip title, got ${JSON.stringify(metrics.title)}`);
  assert.equal(metrics.ariaLabel, metrics.title, `${label}: fallback badge keeps aria-label aligned with tooltip`);
  assert.equal(metrics.badgePos, 'absolute', `${label}: fallback badge occupies dedicated second line out of first-line flow`);
  assert.ok(metrics.textRects.length > 0, `${label}: fallback badge has measurable text node`);
  assert.ok(metrics.badgeScrollWidth <= metrics.badgeClientWidth + 1,
    `${label}: fallback badge must not horizontally clip (${metrics.badgeScrollWidth} > ${metrics.badgeClientWidth})`);
  for (const tr of metrics.textRects) {
    assert.ok(
      tr.width > 0 &&
      tr.left >= metrics.badgeRect.left + metrics.padLeft - 1 &&
      tr.right <= metrics.badgeRect.right - metrics.padRight + 1 &&
      tr.top >= metrics.badgeRect.top - 1 &&
      tr.bottom <= metrics.badgeRect.bottom + 1,
      `${label}: full label ${JSON.stringify(tr.text)} must fit within visible badge: ${JSON.stringify({ tr, badge: metrics.badgeRect, padLeft: metrics.padLeft, padRight: metrics.padRight })}`
    );
  }
  assert.ok(
    metrics.badgeRect.left >= metrics.barRect.left - 1 &&
    metrics.badgeRect.right <= metrics.barRect.right + 1 &&
    metrics.badgeRect.top >= metrics.barRect.top - 1 &&
    metrics.badgeRect.bottom <= metrics.barRect.bottom + 1,
    `${label}: fallback badge must stay inside .wsbar bounds: ${JSON.stringify({ badge: metrics.badgeRect, bar: metrics.barRect })}`
  );
  assert.equal(metrics.barOverflowX, false, `${label}: .wsbar must not overflow horizontally`);
  assert.equal(metrics.railOverflowX, false, `${label}: #rail must not overflow horizontally`);
  assert.equal(metrics.rlistOverflowX, false, `${label}: #rlist must not overflow horizontally`);
  assert.equal(metrics.docOverflowX, false, `${label}: document must not overflow horizontally`);
  assert.equal(metrics.hasCount, true, `${label}: session count badge retained`);
  assert.equal(metrics.hasGear, true, `${label}: project settings gear retained`);
  assert.ok(metrics.nmText.length > 0 && metrics.nmRect && metrics.nmRect.width > 20,
    `${label}: workspace name remains readable on first line: ${JSON.stringify({ nmText: metrics.nmText, nmRect: metrics.nmRect })}`);
  assert.ok(metrics.controls.length > 0, `${label}: first-line controls present`);
  for (const c of metrics.controls) {
    assert.ok(c.rect.bottom <= metrics.badgeRect.top + 1,
      `${label}: first-line control ${c.cls} must sit strictly above second-line badge (${JSON.stringify({ ctrl: c.rect, badge: metrics.badgeRect })})`);
  }
  // Ensure badge aligns near the workspace bar's inline-start edge (below controls).
  assert.ok(Math.abs(metrics.badgeRect.left - (metrics.barRect.left + 12)) <= 2,
    `${label}: fallback badge aligns at inline-start below controls (${metrics.badgeRect.left} vs ${metrics.barRect.left + 12})`);
}

async function waitHomeFrame(page) {
  await page.locator('#frames iframe.sframe.on').waitFor();
  let frame = null;
  await waitUntil('home iframe mounts onboarding card', async () => {
    const handle = await page.locator('#frames iframe.sframe.on').elementHandle();
    if (!handle) return { ok: false, detail: 'no active frame handle' };
    const cf = await handle.contentFrame();
    if (!cf) return { ok: false, detail: 'contentFrame not ready' };
    const count = await cf.locator('#grid .dlanding .wob[data-onboarding="card"]').count();
    if (count < 1) return { ok: false, detail: 'onboarding card not mounted yet' };
    frame = cf;
    return true;
  });
  return frame;
}

async function getSettingsFrame(page) {
  await page.locator('#workflow-settings[open] #workflow-settings-card > iframe').waitFor();
  return page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
}

async function getSettingsContentFrame(page) {
  await page.locator('#workflow-settings[open] #workflow-settings-card > iframe').waitFor();
  let cf = null;
  await waitUntil('settings iframe contentFrame ready', async () => {
    const handle = await page.locator('#workflow-settings[open] #workflow-settings-card > iframe').elementHandle();
    if (!handle) return { ok: false, detail: 'no iframe handle' };
    const f = await handle.contentFrame();
    if (!f) return { ok: false, detail: 'no contentFrame' };
    cf = f;
    return true;
  });
  return cf;
}

async function fetchJson(page, url) {
  const res = await page.request.get(url);
  assert.equal(res.status(), 200, `GET ${url} failed with ${res.status()}`);
  return res.json();
}

function expectedRoleCounts(view) {
  const roles = (view.nodes || []).filter(n => n && n.kind === 'role');
  let vanilla = 0;
  let wsflow = 0;
  for (const node of roles) {
    const modes = Array.isArray(node.modes) && node.modes.length > 0
      ? node.modes.map(m => String(m).trim().toLowerCase()).filter(Boolean)
      : ['wsflow'];
    if (modes.includes('vanilla')) vanilla++;
    if (modes.includes('wsflow')) wsflow++;
  }
  return { vanilla, wsflow, all: roles.length };
}

function findRolesByMode(view) {
  const roles = (view.nodes || []).filter(n => n && n.kind === 'role');
  const vanillaRole = roles.find(n => Array.isArray(n.modes) && n.modes.includes('vanilla'));
  const wsflowOnlyRole = roles.find(n => {
    const modes = Array.isArray(n.modes) && n.modes.length > 0 ? n.modes : ['wsflow'];
    return modes.includes('wsflow') && !modes.includes('vanilla');
  });
  return { vanillaRole, wsflowOnlyRole };
}

async function verifyTierFilterBar(card, expectedCounts, expectedDefault, customGroupName, vanillaRoleName, wsflowOnlyName) {
  const bar = card.locator('[data-tier-mode-filter-bar="1"]');
  await bar.waitFor({ state: 'visible' });
  const chip = mode => bar.locator(`[data-tier-mode-filter="${mode}"]`);
  const countText = async mode => Number((await bar.locator(`[data-tier-mode-count="${mode}"]`).textContent()).trim());

  await waitUntil(`tier mode filter defaults to ${expectedDefault}`, async () => {
    const pressed = await chip(expectedDefault).getAttribute('aria-pressed');
    return pressed === 'true' ? true : { ok: false, detail: `aria-pressed=${pressed}` };
  });

  assert.equal(await countText('vanilla'), expectedCounts.vanilla, 'vanilla chip role count matches daemon view');
  assert.equal(await countText('wsflow'), expectedCounts.wsflow, 'wsflow chip role count matches daemon view');
  assert.equal(await countText('all'), expectedCounts.all, 'all chip role count matches daemon view');
  assert.ok(expectedCounts.vanilla > 0 && expectedCounts.wsflow > expectedCounts.vanilla,
    `expected vanilla (${expectedCounts.vanilla}) < wsflow (${expectedCounts.wsflow})`);

  if (expectedDefault === 'vanilla') {
    if (customGroupName) {
      await card.locator(`[data-node="${customGroupName}"]`).waitFor({ state: 'visible' });
    }
    if (vanillaRoleName) {
      await card.locator(`[data-node="${vanillaRoleName}"]`).waitFor({ state: 'visible' });
    }
    assert.equal(await card.locator(`[data-node="${wsflowOnlyName}"]`).count(), 0,
      `wsflow-only role ${wsflowOnlyName} hidden under vanilla filter`);
  }

  // Switch through wsflow -> all -> vanilla and confirm node visibility updates.
  await chip('wsflow').click();
  await waitUntil('wsflow filter activates', async () =>
    (await chip('wsflow').getAttribute('aria-pressed')) === 'true');
  await card.locator(`[data-node="${wsflowOnlyName}"]`).waitFor({ state: 'visible' });
  if (customGroupName) {
    await card.locator(`[data-node="${customGroupName}"]`).waitFor({ state: 'visible' });
  }

  await chip('all').click();
  await waitUntil('all filter activates', async () =>
    (await chip('all').getAttribute('aria-pressed')) === 'true');
  await card.locator(`[data-node="${wsflowOnlyName}"]`).waitFor({ state: 'visible' });
  if (vanillaRoleName) {
    await card.locator(`[data-node="${vanillaRoleName}"]`).waitFor({ state: 'visible' });
  }

  await chip(expectedDefault).click();
  await waitUntil(`filter returns to ${expectedDefault}`, async () =>
    (await chip(expectedDefault).getAttribute('aria-pressed')) === 'true');
}

async function captureApprovedMockup(browser) {
  if (!shots) return null;
  const mockupPath = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261217/workflow-mode-page0/index.html');
  if (!fs.existsSync(mockupPath)) {
    console.log('Approved mockup not found at ' + mockupPath + '; skipping reference capture.');
    return null;
  }

  // Strictly isolated separate context: no daemon cookies, no credentials, no link to live daemon.
  const ctx = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    colorScheme: 'dark',
    locale: 'ko-KR',
    serviceWorkers: 'block'
  });
  const refPaths = {};
  try {
    const page = await ctx.newPage();
    applyDefaultTimeouts(page);
    await page.goto(pathToFileURL(mockupPath).href);
    await page.locator('.p0-card').first().waitFor({ state: 'visible' });
    await settle(page);

    refPaths.page0 = path.join(shots, 'ref-page0.png');
    await page.screenshot({ path: refPaths.page0 });

    // Click first .p0-card (Vanilla) to enter Vanilla Hub; rail shows .ws-mode-pill fallback.
    await page.locator('.p0-card').first().click();
    await page.locator('.wob-toc-item').first().waitFor({ state: 'visible' });
    await page.locator('.ws-mode-pill').first().waitFor({ state: 'visible' });
    await settle(page);

    refPaths.vanillaHub = path.join(shots, 'ref-vanilla-hub.png');
    await page.screenshot({ path: refPaths.vanillaHub });

    // Open global settings modal via #rail-global-settings-btn (no alteration of mockup).
    await page.locator('#rail-global-settings-btn').click();
    await page.locator('#modal-host:not([hidden]) .modal-card').waitFor({ state: 'visible' });
    await settle(page);

    refPaths.settings = path.join(shots, 'ref-settings-global.png');
    await page.screenshot({ path: refPaths.settings });
  } finally {
    await ctx.close();
  }
  return refPaths;
}

async function buildSideBySidePairs(browser, pairs) {
  if (!shots || !pairs.length) return;
  const ctx = await browser.newContext({
    viewport: { width: 1500, height: 550 },
    colorScheme: 'dark',
    serviceWorkers: 'block'
  });
  try {
    const page = await ctx.newPage();
    applyDefaultTimeouts(page);
    const esc = s => String(s).replace(/[&<>"]/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[ch]));
    const dataUri = filePath => 'data:image/png;base64,' + fs.readFileSync(filePath).toString('base64');

    for (const pair of pairs) {
      if (!pair.leftPath || !pair.rightPath || !fs.existsSync(pair.leftPath) || !fs.existsSync(pair.rightPath)) {
        continue;
      }
      const html = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; }
  html, body { width: 1500px; height: 550px; overflow: hidden; background: #111216; color: #e7e7e4; font-family: system-ui, -apple-system, sans-serif; }
  .wrap { display: flex; flex-direction: column; width: 1500px; height: 550px; padding: 12px 14px; gap: 10px; }
  .title { font-size: 14px; font-weight: 700; letter-spacing: .01em; color: #e7e7e4; display: flex; justify-content: space-between; align-items: center; }
  .sub { font-size: 11.5px; color: #a2a6ad; font-weight: 500; }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; flex: 1; min-height: 0; }
  .pane { display: flex; flex-direction: column; background: #1a1c21; border-radius: 10px; overflow: hidden; border: 1px solid rgba(231,231,228,.12); min-height: 0; }
  .lbl { padding: 7px 11px; font-size: 12px; font-weight: 700; background: #23262d; color: #d3defb; border-bottom: 1px solid rgba(231,231,228,.08); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .lbl.live { color: #c6ead6; }
  .imgbox { flex: 1; min-height: 0; display: flex; align-items: center; justify-content: center; padding: 6px; background: #141518; }
  img { max-width: 100%; max-height: 100%; object-fit: contain; display: block; border-radius: 4px; }
</style>
</head>
<body>
  <div class="wrap">
    <div class="title">
      <span>${esc(pair.title)}</span>
      <span class="sub">${esc(pair.subtitle || '')}</span>
    </div>
    <div class="grid">
      <div class="pane">
        <div class="lbl">${esc(pair.leftLabel)}</div>
        <div class="imgbox"><img src="${dataUri(pair.leftPath)}" alt="${esc(pair.leftLabel)}"></div>
      </div>
      <div class="pane">
        <div class="lbl live">${esc(pair.rightLabel)}</div>
        <div class="imgbox"><img src="${dataUri(pair.rightPath)}" alt="${esc(pair.rightLabel)}"></div>
      </div>
    </div>
  </div>
</body>
</html>`;
      await page.setContent(html, { waitUntil: 'load' });
      await settle(page);
      await page.screenshot({ path: path.join(shots, pair.outFile) });
    }
  } finally {
    await ctx.close();
  }
}

async function runPrimarySuite(browser, captured) {
  const origin = new URL(cfg.primaryLogin).origin;
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    colorScheme: 'dark',
    locale: 'en-US',
    serviceWorkers: 'block'
  });
  await stubAuxRoutes(context, origin);

  const problems = [];
  const apiTrace = [];
  try {
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on('request', req => {
      if (req.url().includes('/api/config/')) {
        apiTrace.push(`REQ ${req.method()} ${req.url()} body=${req.postData() || ''}`);
      }
    });
    page.on('pageerror', e => {
      if (!/serviceWorker/.test(e.message)) problems.push('pageerror: ' + (e.stack || e.message));
    });
    page.on('console', m => {
      if (m.type() === 'error' && !/serviceWorker/.test(m.text())) problems.push('console.error: ' + m.text());
    });
    page.on('response', r => {
      if (r.status() >= 400) problems.push(`http ${r.status()} ${r.url()}`);
    });

    // =========================================================================
    // 1. Fresh user opens Home -> Page 0 global mode selector
    // =========================================================================
    await page.goto(cfg.primaryLogin);
    let home = await waitHomeFrame(page);

    await home.locator('.wob[data-view="page0"] [data-workflow-mode-page0="1"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-card="vanilla"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-card="wsflow"]').waitFor({ state: 'visible' });
    assert.equal(await home.locator('[data-workflow-mode-back="1"]').count(), 0,
      'fresh Page 0 hides Back-to-Hub button while global workflow.mode is builtin');
    assert.equal(await home.locator('[data-workflow-mode-card="vanilla"]').getAttribute('data-selected'), 'false');
    assert.equal(await home.locator('[data-workflow-mode-card="wsflow"]').getAttribute('data-selected'), 'false');

    const freshGlobalSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=global`);
    assert.equal(freshGlobalSnap.global_workflow_mode.source_scope, 'builtin');
    assert.equal(freshGlobalSnap.global_workflow_mode.configured_mode, 'wsflow');

    captured.page0 = await captureThemes(page, 'page0', [home]);

    // Click Vanilla card -> writes global workflow.mode="vanilla", refreshes
    // snapshots, transitions into 5-chapter adapted Vanilla Tutorial Hub.
    const [vanillaSetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'workflow.mode')),
      home.locator('[data-workflow-mode-card="vanilla"]').click()
    ]);
    assert.equal(vanillaSetResp.status(), 200);
    assert.deepEqual(vanillaSetResp.request().postDataJSON(), {
      scope: 'global',
      key: 'workflow.mode',
      value: 'vanilla'
    });

    await home.locator('.wob[data-view="hub"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-pill="vanilla"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-switch="1"]').waitFor({ state: 'visible' });

    const vanillaChapters = await home.locator('.wob-toc-item').evaluateAll(els =>
      els.map(el => ({
        id: el.dataset.chapter,
        num: (el.querySelector('.wob-toc-n')?.textContent || '').trim(),
        text: (el.querySelector('.wob-toc-text')?.textContent || '').trim()
      }))
    );
    assert.deepEqual(vanillaChapters.map(c => c.id), VANILLA_CHAPTERS, 'Vanilla Hub shows 5 adapted chapters');
    assert.deepEqual(vanillaChapters.map(c => c.num), ['1', '2', '3', '4', '5'], 'Vanilla Hub renumbers 1..5 cleanly');
    await home.locator('[data-workflow-mode-hidden-note="1"]').waitFor({ state: 'visible' });

    // Confirm real persistence on daemon global snapshot.
    const afterVanillaSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=global`);
    assert.equal(afterVanillaSnap.global_workflow_mode.configured_mode, 'vanilla');
    assert.equal(afterVanillaSnap.global_workflow_mode.source_scope, 'global');

    captured.vanillaHub = await captureThemes(page, 'vanilla-hub', [home]);

    // =========================================================================
    // 2. Tutorial Hub Ch. 4 shared Tier Routing mode filter chips (Vanilla)
    // =========================================================================
    const daemonTierView = await fetchJson(page, `${origin}/api/config/tier-routing?scope=global&worktree=${encodeURIComponent(cfg.gitWtID)}`);
    const roleCounts = expectedRoleCounts(daemonTierView);
    const { vanillaRole, wsflowOnlyRole } = findRolesByMode(daemonTierView);
    assert.ok(vanillaRole, 'production backend ships at least one vanilla-tagged role');
    assert.ok(wsflowOnlyRole, 'production backend ships at least one wsflow-only role');
    assert.ok(daemonTierView.nodes.some(n => n.name === 'ticket-selector'), 'ticket-selector is a real packaged role');

    await home.locator('.wob-toc-item[data-chapter="tier-routing"]').click();
    const hubTrCard = home.locator('[data-wob-tr-host="1"] [data-tier-routing]');
    await hubTrCard.locator('.node').first().waitFor({ state: 'visible' });
    await hubTrCard.locator('.skel').waitFor({ state: 'detached' });

    // Non-SW scenario pills render in Vanilla Hub Ch. 4.
    const vanillaScenarioCount = await home.locator('[data-wob-scenario]').count();
    assert.equal(vanillaScenarioCount, 5, 'Vanilla Hub Ch. 4 renders 5 non-SW scenarios');

    await verifyTierFilterBar(hubTrCard, roleCounts, 'vanilla', 'custom-team', vanillaRole.name, 'ticket-selector');

    // =========================================================================
    // 3. Returning user (global explicit) -> opens Hub, NOT Page 0;
    //    Switch Workflow Mode -> Page 0 with Back button & scopes link -> wsflow (7 chapters)
    // =========================================================================
    await page.goto(origin + '/');
    home = await waitHomeFrame(page);
    await home.locator('.wob[data-view="hub"]').waitFor({ state: 'visible' });
    assert.equal(await home.locator('[data-workflow-mode-page0="1"]').count(), 0,
      'returning user with global workflow.mode opens Hub directly, not Page 0');
    assert.deepEqual(
      await home.locator('.wob-toc-item').evaluateAll(els => els.map(el => el.dataset.chapter)),
      VANILLA_CHAPTERS
    );

    // Reopen Page 0 via Switch Workflow Mode button.
    await home.locator('[data-workflow-mode-switch="1"]').click();
    await home.locator('.wob[data-view="page0"] [data-workflow-mode-page0="1"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-back="1"]').waitFor({ state: 'visible' });
    assert.equal(await home.locator('[data-workflow-mode-card="vanilla"]').getAttribute('data-selected'), 'true');
    assert.equal(await home.locator('[data-workflow-mode-card="vanilla"] .p0-current-pill').count(), 1);

    // Page 0 Back-to-Hub returns cleanly without writing config.
    await home.locator('[data-workflow-mode-back="1"]').click();
    await home.locator('.wob[data-view="hub"]').waitFor({ state: 'visible' });

    // Reopen Page 0 -> test Scopes / Settings link opens Settings modal on workflow section.
    await home.locator('[data-workflow-mode-switch="1"]').click();
    await home.locator('[data-workflow-mode-scopes-link="1"]').click();
    let sFrame = await getSettingsFrame(page);
    await sFrame.locator('[data-config-key="workflow.mode"]').waitFor({ state: 'visible' });
    await sFrame.locator('[data-settings-close]').click();
    await page.locator('#workflow-settings[open]').waitFor({ state: 'detached' });

    // Select wsflow on Page 0 -> writes global workflow.mode="wsflow" -> 7-chapter Hub.
    const [wsflowSetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'workflow.mode')),
      home.locator('[data-workflow-mode-card="wsflow"]').click()
    ]);
    assert.equal(wsflowSetResp.status(), 200);
    assert.equal(wsflowSetResp.request().postDataJSON().value, 'wsflow');

    await home.locator('.wob[data-view="hub"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-pill="wsflow"]').waitFor({ state: 'visible' });
    const wsflowChapters = await home.locator('.wob-toc-item').evaluateAll(els =>
      els.map(el => ({
        id: el.dataset.chapter,
        num: (el.querySelector('.wob-toc-n')?.textContent || '').trim()
      }))
    );
    assert.deepEqual(wsflowChapters.map(c => c.id), WSFLOW_CHAPTERS, 'wsflow Hub shows all 7 chapters');
    assert.deepEqual(wsflowChapters.map(c => c.num), ['1', '2', '3', '4', '5', '6', '7'], 'wsflow Hub numbers 1..7');
    assert.equal(await home.locator('[data-workflow-mode-hidden-note="1"]').count(), 0,
      'wsflow Hub shows no hidden-chapters note');

    captured.wsflowHub = await captureThemes(page, 'wsflow-hub', [home]);

    // Hub Ch. 4 in wsflow mode defaults to wsflow filter & shows 8 SW scenarios.
    await home.locator('.wob-toc-item[data-chapter="tier-routing"]').click();
    const hubTrWsflow = home.locator('[data-wob-tr-host="1"] [data-tier-routing]');
    await hubTrWsflow.locator('.node').first().waitFor({ state: 'visible' });
    await hubTrWsflow.locator('.skel').waitFor({ state: 'detached' });
    assert.equal(await home.locator('[data-wob-scenario]').count(), 8, 'wsflow Hub Ch. 4 renders 8 SW scenarios');
    await verifyTierFilterBar(hubTrWsflow, roleCounts, 'wsflow', 'custom-team', vanillaRole.name, 'ticket-selector');

    // =========================================================================
    // 4. Settings workflow.mode across Global, Plain-Folder Project (Fallback +
    //    Rail Badge), Git Project, Git Session, Git Repo Proposal, and Built-in
    // =========================================================================

    // 4a. Global scope save & reset with real persistence.
    await page.goto(`${origin}/settings?section=workflow`);
    sFrame = await getSettingsFrame(page);
    let modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
    await modeRow.waitFor({ state: 'visible' });
    assert.equal(await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source'), 'global');
    assert.equal(await modeRow.locator('[data-workflow-mode-effective]').getAttribute('data-workflow-mode-effective'), 'wsflow');

    // Reset global workflow.mode back to builtin.
    const [globalResetResp] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'workflow.mode')),
      modeRow.locator('.reset-btn').click()
    ]);
    assert.equal(globalResetResp.status(), 200);
    await waitUntil('global workflow.mode resets to builtin', async () =>
      (await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source')) === 'builtin');
    const resetGlobalSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=global`);
    assert.equal(resetGlobalSnap.global_workflow_mode.source_scope, 'builtin');
    assert.equal(resetGlobalSnap.global_workflow_mode.configured_mode, 'wsflow');

    // Also test returning-user rule #2: onboarding_completed=true while global
    // workflow.mode is builtin STILL opens Hub directly (not Page 0).
    const markDone = await page.request.post(`${origin}/api/config/set`, {
      headers: { Origin: origin },
      data: { scope: 'global', key: 'dashboard.onboarding_completed', value: true }
    });
    assert.equal(markDone.status(), 200);
    await page.goto(origin + '/');
    home = await waitHomeFrame(page);
    await home.locator('.wob[data-view="hub"]').waitFor({ state: 'visible' });
    assert.equal(await home.locator('[data-workflow-mode-page0="1"]').count(), 0,
      'returning user with onboarding_completed=true stays on Hub even when global workflow.mode is builtin');

    // 4b. Plain-folder workspace: live session route shows rail fallback badge;
    //     Settings project scope shows fallback badge + clears on explicit vanilla
    //     save + restores on reset (all persisted!).
    await page.goto(`${origin}/s/${encodeURIComponent(cfg.plainSessID)}`);
    await ensureRailVisible(page);
    const plainRailSection = page.locator(`.rail .rws:has([data-scope-entry="project"][data-settings-target="${cfg.plainWsID}"])`);
    const gitRailSection = page.locator(`.rail .rws:has([data-scope-entry="project"][data-settings-target="${cfg.gitWsID}"])`);
    await plainRailSection.locator('.wsbar [data-workflow-mode-fallback="non_git_workspace"]').waitFor({ state: 'visible' });
    await verifyRailFallbackBadgeGeometry(page, plainRailSection, 'primary plain-folder rail');
    assert.equal(await gitRailSection.locator('.wsbar [data-workflow-mode-fallback]').count(), 0,
      'Git workspace rail bar never displays plain-folder fallback badge');
    const barHeights = await page.evaluate(({ plainWs, gitWs }) => {
      const p = document.querySelector(`.rail .rws:has([data-scope-entry="project"][data-settings-target="${plainWs}"]) .wsbar`);
      const g = document.querySelector(`.rail .rws:has([data-scope-entry="project"][data-settings-target="${gitWs}"]) .wsbar`);
      return { plain: p ? p.getBoundingClientRect().height : 0, git: g ? g.getBoundingClientRect().height : 0 };
    }, { plainWs: cfg.plainWsID, gitWs: cfg.gitWsID });
    assert.ok(barHeights.git > 0 && barHeights.git <= 36,
      `Git workspace .wsbar stays compact single-line height: ${JSON.stringify(barHeights)}`);
    assert.ok(barHeights.plain > barHeights.git + 12,
      `plain-folder .wsbar reserves dedicated second line for fallback badge: ${JSON.stringify(barHeights)}`);

    // Open Settings on plain-folder project scope directly via rail project gear.
    await plainRailSection.locator('.wsbar [data-scope-entry="project"]').click();
    sFrame = await getSettingsFrame(page);
    await sFrame.locator('[data-settings-section="workflow"]').click();
    modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
    await modeRow.waitFor({ state: 'visible' });
    await modeRow.locator('[data-workflow-mode-fallback="non_git_workspace"]').waitFor({ state: 'visible' });
    await modeRow.locator('[data-workflow-mode-fallback-note="1"]').waitFor({ state: 'visible' });
    assert.equal(await modeRow.locator('[data-workflow-mode-effective]').getAttribute('data-workflow-mode-effective'), 'vanilla');
    assert.equal(await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source'), 'builtin');
    const modeRowTexts = await modeRow.evaluate(el => ({
      effective: (el.querySelector('[data-workflow-mode-effective]')?.textContent || '').trim(),
      source: (el.querySelector('[data-workflow-mode-source]')?.textContent || '').trim(),
      fallback: (el.querySelector('[data-workflow-mode-fallback]')?.textContent || '').trim(),
      fallbackNote: (el.querySelector('[data-workflow-mode-fallback-note]')?.textContent || '').trim(),
      options: Array.from(el.querySelectorAll('[data-settings-option]')).map(b => (b.textContent || '').trim())
    }));
    for (const [field, text] of Object.entries({
      effective: modeRowTexts.effective,
      source: modeRowTexts.source,
      fallback: modeRowTexts.fallback,
      fallbackNote: modeRowTexts.fallbackNote
    })) {
      assert.ok(text.length > 0 && !/\bjs\.[a-z0-9_.-]+/i.test(text),
        `workflow.mode ${field} must render localized text, not raw i18n key: ${JSON.stringify(text)}`);
    }
    assert.deepEqual(modeRowTexts.options, ['wsflow', 'vanilla'],
      `workflow.mode segmented buttons must show localized mode titles, not raw keys: ${JSON.stringify(modeRowTexts.options)}`);

    const settingsCf = await getSettingsContentFrame(page);
    captured.settings = await captureThemes(page, 'settings', [settingsCf]);

    // Save explicit vanilla at plain-folder project scope -> fallback badge clears in Settings & persists!
    await modeRow.locator('[data-settings-option="vanilla"]').click();
    await modeRow.locator('.save-btn:enabled').waitFor({ state: 'visible' });
    const choiceLayout = await modeRow.evaluate(el => {
      const wrap = el.querySelector('.kctl-wrap');
      const seg = el.querySelector('.seg.settings-choice');
      const save = el.querySelector('.save-btn');
      const pill = el.querySelector('.origin-pill');
      const btns = Array.from(el.querySelectorAll('.seg.settings-choice button')).map(b => {
        const r = b.getBoundingClientRect();
        return {
          text: (b.textContent || '').trim(),
          height: r.height,
          scrollWidth: b.scrollWidth,
          clientWidth: b.clientWidth
        };
      });
      const wr = wrap.getBoundingClientRect();
      const sr = seg.getBoundingClientRect();
      const br = save.getBoundingClientRect();
      const pr = pill.getBoundingClientRect();
      return {
        wrapRight: wr.right,
        segRight: sr.right,
        saveLeft: br.left,
        saveRight: br.right,
        pillLeft: pr.left,
        btns
      };
    });
    assert.ok(choiceLayout.segRight <= choiceLayout.saveLeft + 1,
      `segmented choice must not overlap Save button: ${JSON.stringify(choiceLayout)}`);
    assert.ok(choiceLayout.saveRight <= choiceLayout.wrapRight + 1 && choiceLayout.saveRight <= choiceLayout.pillLeft + 1,
      `Save button must stay inside .kctl-wrap and never collide with .origin-pill: ${JSON.stringify(choiceLayout)}`);
    for (const b of choiceLayout.btns) {
      assert.ok(b.height <= 28 && b.scrollWidth <= b.clientWidth + 1,
        `workflow.mode choice label must not wrap or clip: ${JSON.stringify(b)}`);
    }
    const plainProjSetP = page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST' &&
      (r.request().postDataJSON()?.key === 'workflow.mode'));
    plainProjSetP.catch(() => {});
    await modeRow.locator('.save-btn').click();
    const plainProjSet = await plainProjSetP;
    assert.equal(plainProjSet.status(), 200);
    assert.equal(plainProjSet.request().postDataJSON().scope, 'project');
    assert.equal(plainProjSet.request().postDataJSON().target, cfg.plainWsID);
    await waitUntil('plain-folder explicit vanilla clears fallback badge', async () => {
      const src = await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source');
      const fb = await modeRow.locator('[data-workflow-mode-fallback]').count();
      return (src === 'project' && fb === 0) ? true : { ok: false, detail: `src=${src} fb=${fb}` };
    });
    const plainProjSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=project&target=${encodeURIComponent(cfg.plainWsID)}`);
    assert.equal(plainProjSnap.workspace_workflow_mode.source_scope, 'project');
    assert.equal(plainProjSnap.workspace_workflow_mode.effective_mode, 'vanilla');
    assert.equal(plainProjSnap.workspace_workflow_mode.fallback, false);

    // Reset plain-folder project scope -> fallback returns & persists!
    const [plainProjReset] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'workflow.mode')),
      modeRow.locator('.reset-btn').click()
    ]);
    assert.equal(plainProjReset.status(), 200);
    await modeRow.locator('[data-workflow-mode-fallback="non_git_workspace"]').waitFor({ state: 'visible' });
    const plainProjAfterReset = await fetchJson(page, `${origin}/api/config/snapshot?scope=project&target=${encodeURIComponent(cfg.plainWsID)}`);
    assert.equal(plainProjAfterReset.workspace_workflow_mode.fallback, true);
    assert.equal(plainProjAfterReset.workspace_workflow_mode.fallback_reason, 'non_git_workspace');

    // 4c. Git workspace project, session, repo proposal, and builtin scopes.
    const gitSettingsBase = `${origin}/settings?scope=project&target=${encodeURIComponent(cfg.gitWsID)}&worktree=${encodeURIComponent(cfg.gitWtID)}&session=${encodeURIComponent(cfg.gitSessID)}&section=workflow`;
    await page.goto(gitSettingsBase);
    sFrame = await getSettingsFrame(page);
    modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
    await modeRow.waitFor({ state: 'visible' });
    assert.equal(await modeRow.locator('[data-workflow-mode-fallback]').count(), 0, 'Git workspace has no fallback badge');
    assert.equal(await modeRow.locator('[data-workflow-mode-effective]').getAttribute('data-workflow-mode-effective'), 'wsflow');

    // Git project save -> persists & does NOT alter global_workflow_mode.
    await modeRow.locator('[data-settings-option="vanilla"]').click();
    await modeRow.locator('.save-btn:enabled').waitFor({ state: 'visible' });
    const gitProjSetP = page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST' &&
      (r.request().postDataJSON()?.key === 'workflow.mode'));
    gitProjSetP.catch(() => {});
    await modeRow.locator('.save-btn').click();
    const gitProjSet = await gitProjSetP;
    assert.equal(gitProjSet.status(), 200);
    await waitUntil('git project scope shows project source', async () =>
      (await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source')) === 'project');
    const gitProjSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=project&target=${encodeURIComponent(cfg.gitWsID)}&worktree=${encodeURIComponent(cfg.gitWtID)}`);
    assert.equal(gitProjSnap.workspace_workflow_mode.effective_mode, 'vanilla');
    assert.equal(gitProjSnap.workspace_workflow_mode.source_scope, 'project');
    assert.equal(gitProjSnap.global_workflow_mode.source_scope, 'builtin', 'project save does not alter global_workflow_mode');

    // Reload Settings on Git project -> persisted vanilla survives reload.
    await page.goto(gitSettingsBase);
    sFrame = await getSettingsFrame(page);
    modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
    await modeRow.waitFor({ state: 'visible' });
    assert.equal(await modeRow.locator('[data-workflow-mode-effective]').getAttribute('data-workflow-mode-effective'), 'vanilla');
    assert.equal(await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source'), 'project');

    // Reset Git project -> returns to inherited wsflow.
    const [gitProjReset] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'workflow.mode')),
      modeRow.locator('.reset-btn').click()
    ]);
    assert.equal(gitProjReset.status(), 200);
    await waitUntil('git project reset restores wsflow', async () =>
      (await modeRow.locator('[data-workflow-mode-effective]').getAttribute('data-workflow-mode-effective')) === 'wsflow');

    // Switch via Settings scope precedence strip -> Session scope -> save/reset + persist.
    await sFrame.locator('[data-settings-precedence] [data-settings-scope="session"]').click();
    await waitUntil('settings switches to session scope', async () =>
      (await sFrame.locator('[data-settings-precedence] [data-settings-scope="session"]').getAttribute('aria-current')) === 'page');
    modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
    await modeRow.waitFor({ state: 'visible' });
    await modeRow.locator('[data-settings-option="vanilla"]').click();
    await modeRow.locator('.save-btn:enabled').waitFor({ state: 'visible' });
    const gitSessSetP = page.waitForResponse(r => r.url().includes('/api/config/set') && r.request().method() === 'POST' &&
      (r.request().postDataJSON()?.key === 'workflow.mode'));
    gitSessSetP.catch(() => {});
    await modeRow.locator('.save-btn').click();
    const gitSessSet = await gitSessSetP;
    assert.equal(gitSessSet.status(), 200);
    assert.equal(gitSessSet.request().postDataJSON().scope, 'session');
    assert.equal(gitSessSet.request().postDataJSON().target, cfg.gitSessID);
    await waitUntil('session scope shows session source', async () =>
      (await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source')) === 'session');
    const gitSessSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=session&target=${encodeURIComponent(cfg.gitSessID)}&worktree=${encodeURIComponent(cfg.gitWtID)}&session=${encodeURIComponent(cfg.gitSessID)}`);
    assert.equal(gitSessSnap.workspace_workflow_mode.source_scope, 'session');
    assert.equal(gitSessSnap.workspace_workflow_mode.effective_mode, 'vanilla');

    const [gitSessReset] = await Promise.all([
      page.waitForResponse(r => r.url().includes('/api/config/reset') && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'workflow.mode')),
      modeRow.locator('.reset-btn').click()
    ]);
    assert.equal(gitSessReset.status(), 200);
    await waitUntil('session reset restores builtin wsflow', async () =>
      (await modeRow.locator('[data-workflow-mode-source]').getAttribute('data-workflow-mode-source')) === 'builtin');

    // Switch via Settings scope precedence strip -> Repo scope -> proposal draft + discard (zero /api/config/set).
    let repoWrites = 0;
    const onRepoWrite = req => {
      if (req.url().includes('/api/config/set') || req.url().includes('/api/config/reset')) repoWrites++;
    };
    page.on('request', onRepoWrite);
    try {
      await sFrame.locator('[data-settings-precedence] [data-settings-scope="repo"]').click();
      await waitUntil('settings switches to repo scope', async () =>
        (await sFrame.locator('[data-settings-precedence] [data-settings-scope="repo"]').getAttribute('aria-current')) === 'page');
      modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
      await modeRow.waitFor({ state: 'visible' });
      await modeRow.locator('[data-settings-option="vanilla"]').click();
      await modeRow.locator('.save-btn').click();
      await sFrame.locator('[data-settings-proposal-action="clear"]').waitFor({ state: 'visible' });
      assert.equal(repoWrites, 0, 'repo scope queues a draft proposal without calling /api/config/set');
      await sFrame.locator('[data-settings-proposal-action="clear"]').click();
      await sFrame.locator('[data-settings-proposal-action="clear"]').waitFor({ state: 'detached' });
    } finally {
      page.off('request', onRepoWrite);
    }

    // Switch to Built-in scope -> workflow.mode control is read-only.
    await sFrame.locator('[data-settings-precedence] [data-settings-scope="builtin"]').click();
    await waitUntil('settings switches to builtin scope', async () =>
      (await sFrame.locator('[data-settings-precedence] [data-settings-scope="builtin"]').getAttribute('aria-current')) === 'page');
    modeRow = sFrame.locator('[data-config-key="workflow.mode"]');
    await modeRow.waitFor({ state: 'visible' });
    assert.equal(await modeRow.locator('[data-settings-option="vanilla"]').isDisabled(), true,
      'builtin scope keeps workflow.mode read-only');

    // =========================================================================
    // 5. Settings Tier Routing (/settings?section=tier_routing): mode filter
    //    chips, role counts, inspector dismissal, and hidden override retention
    // =========================================================================
    // Open global Tier Routing anchored on plain-folder context -> effective
    // mode is vanilla (plain-folder fallback), so filter defaults to vanilla!
    await page.goto(`${origin}/settings?scope=global&worktree=${encodeURIComponent(cfg.plainWtID)}&section=tier_routing`);
    sFrame = await getSettingsFrame(page);
    const settingsTrCard = sFrame.locator('[data-tier-routing]');
    await settingsTrCard.locator('.node').first().waitFor({ state: 'visible' });
    await settingsTrCard.locator('.skel').waitFor({ state: 'detached' });

    await verifyTierFilterBar(settingsTrCard, roleCounts, 'vanilla', 'custom-team', vanillaRole.name, 'ticket-selector');

    // Capture Tier Routing filter chips (vanilla AND wsflow) in dark & light!
    const trCf = await getSettingsContentFrame(page);
    const captureTrCard = async (outPath) => {
      await settingsTrCard.evaluate(el => el.scrollIntoView({ block: 'start' }));
      await settle(page, trCf);
      await page.screenshot({ path: outPath });
    };
    captured.tierVanilla = await captureThemes(page, 'tier-vanilla', [trCf], captureTrCard);

    await settingsTrCard.locator('[data-tier-mode-filter="wsflow"]').click();
    await waitUntil('settings tier routing switches to wsflow filter', async () =>
      (await settingsTrCard.locator('[data-tier-mode-filter="wsflow"]').getAttribute('aria-pressed')) === 'true');
    await settingsTrCard.locator('[data-node="ticket-selector"]').waitFor({ state: 'visible' });
    captured.tierWsflow = await captureThemes(page, 'tier-wsflow', [trCf], captureTrCard);

    // Select wsflow-only role (ticket-selector) to open inspector, then switch
    // to vanilla -> inspector must dismiss cleanly with no stale UI.
    await settingsTrCard.locator('[data-node="ticket-selector"]').click();
    await settingsTrCard.locator('[data-tier-inspector]').waitFor({ state: 'visible' });
    await settingsTrCard.locator('[data-tier-mode-filter="vanilla"]').click();
    await settingsTrCard.locator('[data-tier-inspector]').waitFor({ state: 'detached' });
    assert.equal(await settingsTrCard.locator('[data-node="ticket-selector"]').count(), 0,
      'wsflow-only role removed when switching back to vanilla');

    // While under vanilla filter (ticket-selector hidden!), edit visible custom
    // group (custom-team) from claude.* to agy.* and Save -> verify visible edit
    // persists AND hidden ticket-selector override ("codex.*") is RETAINED!
    await settingsTrCard.locator('[data-node="custom-team"]').click();
    const inspector = settingsTrCard.locator('[data-tier-inspector]');
    await inspector.waitFor({ state: 'visible' });
    const [previewResp] = await Promise.all([
      page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST'),
      inspector.locator('.prow select').first().selectOption('harness:agy')
    ]);
    assert.equal(previewResp.status(), 200);
    await settingsTrCard.locator('.dock .tr-save:enabled').waitFor();
    const [tierSaveResp] = await Promise.all([
      page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/set' && r.request().method() === 'POST' &&
        (r.request().postDataJSON()?.key === 'agent.tier_routing')),
      settingsTrCard.locator('.dock .tr-save').click()
    ]);
    assert.equal(tierSaveResp.status(), 200);
    const savedTierBody = tierSaveResp.request().postDataJSON().value;
    assert.equal(savedTierBody.nodes['custom-team']['*'], 'agy.*', 'visible custom group edit saved');
    assert.equal(savedTierBody.nodes['ticket-selector']['*'], 'codex.*', 'hidden wsflow-only role override retained in save payload');
    assert.equal(savedTierBody.bundles['fast-mix'].model, 'gpt-5.6-luna', 'custom bundle retained in save payload');

    // Reload Settings Tier Routing and verify persisted state from daemon.
    const reloadedView = await fetchJson(page, `${origin}/api/config/tier-routing?scope=global&worktree=${encodeURIComponent(cfg.gitWtID)}`);
    assert.equal(reloadedView.stored?.nodes?.['custom-team']?.['*'], 'agy.*',
      'custom-team override persisted on daemon');
    assert.equal(reloadedView.stored?.nodes?.['ticket-selector']?.['*'], 'codex.*',
      'hidden ticket-selector override remained persisted on daemon after vanilla-filtered save');
    assert.equal(reloadedView.stored?.bundles?.['fast-mix']?.model, 'gpt-5.6-luna',
      'custom bundle remained persisted on daemon after vanilla-filtered save');

    assert.deepEqual(problems, [], 'primary workflow-mode suite had zero page/console/http errors');
  } catch (err) {
    if (problems.length) console.error('PRIMARY BROWSER PROBLEMS:\n' + problems.join('\n'));
    if (apiTrace.length) console.error('PRIMARY API TRACE (tail):\n' + apiTrace.slice(-15).join('\n'));
    throw err;
  } finally {
    await context.close();
  }
}

async function runPlainHomeFallbackSuite(browser, captured) {
  const origin = new URL(cfg.plainLogin).origin;
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    colorScheme: 'dark',
    locale: 'en-US',
    serviceWorkers: 'block'
  });
  await stubAuxRoutes(context, origin);

  const problems = [];
  const apiTrace = [];
  try {
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on('request', req => {
      if (req.url().includes('/api/config/')) {
        apiTrace.push(`REQ ${req.method()} ${req.url()} body=${req.postData() || ''}`);
      }
    });
    page.on('pageerror', e => {
      if (!/serviceWorker/.test(e.message)) problems.push('pageerror: ' + (e.stack || e.message));
    });
    page.on('console', m => {
      if (m.type() === 'error' && !/serviceWorker/.test(m.text())) problems.push('console.error: ' + m.text());
    });
    page.on('response', r => {
      if (r.status() >= 400) problems.push(`http ${r.status()} ${r.url()}`);
    });

    // Plain-folder-only workspace with builtin global wsflow & completed onboarding:
    // Home Hub adapts to 5-chapter Vanilla Hub AND displays fallback badge in
    // BOTH Home Hub mode-bar and shell rail while global stays builtin wsflow.
    await page.goto(cfg.plainLogin);
    const home = await waitHomeFrame(page);

    await home.locator('.wob[data-view="hub"]').waitFor({ state: 'visible' });
    await home.locator('[data-workflow-mode-pill="vanilla"]').waitFor({ state: 'visible' });
    await home.locator('.wob-mode-bar [data-workflow-mode-fallback="non_git_workspace"]').waitFor({ state: 'visible' });

    await ensureRailVisible(page);
    const plainRailSection = page.locator(`.rail .rws:has([data-scope-entry="project"][data-settings-target="${cfg.plainOnlyWsID}"])`);
    await plainRailSection.locator('.wsbar [data-workflow-mode-fallback="non_git_workspace"]').waitFor({ state: 'visible' });
    await verifyRailFallbackBadgeGeometry(page, plainRailSection, 'plain-only home rail (dark)');

    const chapters = await home.locator('.wob-toc-item').evaluateAll(els => els.map(el => el.dataset.chapter));
    assert.deepEqual(chapters, VANILLA_CHAPTERS, 'plain-folder fallback adapts Home Hub to 5 Vanilla chapters');

    const globalSnap = await fetchJson(page, `${origin}/api/config/snapshot?scope=global`);
    assert.equal(globalSnap.global_workflow_mode.source_scope, 'builtin');
    assert.equal(globalSnap.global_workflow_mode.configured_mode, 'wsflow');

    captured.fallback = await captureThemes(page, 'fallback', [home], async (outPath, theme) => {
      await verifyRailFallbackBadgeGeometry(page, plainRailSection, `plain-only home rail (${theme})`);
      await page.screenshot({ path: outPath });
    });

    assert.deepEqual(problems, [], 'plain-folder fallback suite had zero page/console/http errors');
  } catch (err) {
    if (problems.length) console.error('PLAIN-HOME BROWSER PROBLEMS:\n' + problems.join('\n'));
    throw err;
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const captured = {};
  try {
    await runPrimarySuite(browser, captured);
    await runPlainHomeFallbackSuite(browser, captured);

    if (shots) {
      const ref = await captureApprovedMockup(browser);
      const pairs = [];
      for (const theme of ['dark', 'light']) {
        const themeTitle = theme === 'dark' ? 'Dark' : 'Light';
        if (ref && ref.page0 && captured.page0?.[theme]) {
          pairs.push({
            title: `Home Page 0 — Approved Mockup vs Live (${themeTitle})`,
            subtitle: 'Mockup is dark-only reference',
            leftLabel: 'Reference: Approved Mockup (Dark)',
            leftPath: ref.page0,
            rightLabel: `Live: Page 0 (${themeTitle})`,
            rightPath: captured.page0[theme],
            outFile: `pair-page0-${theme}.png`
          });
        }
        if (ref && ref.vanillaHub && captured.vanillaHub?.[theme]) {
          pairs.push({
            title: `Vanilla Tutorial Hub (5 chapters) — Approved Mockup vs Live (${themeTitle})`,
            subtitle: 'Mockup is dark-only reference',
            leftLabel: 'Reference: Approved Mockup Vanilla Hub (Dark)',
            leftPath: ref.vanillaHub,
            rightLabel: `Live: Vanilla Hub (${themeTitle})`,
            rightPath: captured.vanillaHub[theme],
            outFile: `pair-vanilla-hub-${theme}.png`
          });
        }
        if (ref && ref.vanillaHub && captured.fallback?.[theme]) {
          pairs.push({
            title: `Non-Git Fallback Badge (Rail + Hub) — Approved Mockup vs Live (${themeTitle})`,
            subtitle: 'Plain folder auto-fallback while global stays builtin wsflow',
            leftLabel: 'Reference: Approved Mockup Rail Fallback (Dark)',
            leftPath: ref.vanillaHub,
            rightLabel: `Live: Plain-Folder Fallback (${themeTitle})`,
            rightPath: captured.fallback[theme],
            outFile: `pair-fallback-${theme}.png`
          });
        }
        if (ref && ref.settings && captured.settings?.[theme]) {
          pairs.push({
            title: `Settings workflow.mode & Fallback — Approved Mockup vs Live (${themeTitle})`,
            subtitle: '4-tier scope controls and non-Git fallback indicator',
            leftLabel: 'Reference: Approved Mockup Settings (Dark)',
            leftPath: ref.settings,
            rightLabel: `Live: Settings workflow.mode (${themeTitle})`,
            rightPath: captured.settings[theme],
            outFile: `pair-settings-${theme}.png`
          });
        }
        if (captured.tierVanilla?.[theme] && captured.tierWsflow?.[theme]) {
          pairs.push({
            title: `Tier Routing Mode Filter Chips (${themeTitle}) — Vanilla vs wsflow`,
            subtitle: 'Approved mockup has no tier chips; comparing live Vanilla vs wsflow filters',
            leftLabel: `Live: Tier Routing — Vanilla Filter (${themeTitle})`,
            leftPath: captured.tierVanilla[theme],
            rightLabel: `Live: Tier Routing — wsflow Filter (${themeTitle})`,
            rightPath: captured.tierWsflow[theme],
            outFile: `pair-tier-filters-${theme}.png`
          });
        }
      }
      await buildSideBySidePairs(browser, pairs);
      console.log(`Captured screenshots & ${pairs.length} comparison pairs in ${shots}`);
    }

    console.log('Workflow-mode Page 0, Hub (5 vs 7), fallback badges, Settings scopes, and Tier Routing filter chips verified.');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exitCode = 1;
});
