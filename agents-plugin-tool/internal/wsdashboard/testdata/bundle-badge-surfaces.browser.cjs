// Chromium acceptance for custom Global tier bundle badges on an active,
// hydrated session: rail rows, the subagent card, the HUD node, the live
// composer emblem and the compact composer all show the canonical span.hb with
// data-h on the actual harness; recoloring, deleting and re-adding the badge
// entry through the config API reaches every surface, the open composer
// included, by live refresh without navigation; a manual composer override
// clears the badge (and a failed one restores it).
// Run by TestBundleBadgeSurfacesBrowser: node <this> <base> <shots> <revision>.
'use strict';
const assert = require('node:assert/strict');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots, revision] = process.argv.slice(2);
const LEAD = '/s/badgelead';
const SEL = {
  rail: id => `.rs[data-rid="${id}"] .rl .hb`,
  card: '.agent.agp-card .hb',
  hud: '#agisland .hud-node[data-id="worker"] .hud-emblem',
  composer: '#composer-harness .hud-emblem',
};
const LABEL = { claude: '"Cl"', codex: '"Co"' };
const choices = { harnesses: [{ harness: 'claude', available: true, models: [{ id: 'opus' }, { id: 'sonnet' }], efforts: ['high', 'max'] }] };

async function badge(page, sel) {
  return page.locator(sel).first().evaluate(e => {
    const cs = getComputedStyle(e);
    return {
      cls: e.className, h: e.getAttribute('data-h'), bundle: e.getAttribute('data-tier-bundle'),
      tier: e.getAttribute('data-tier-bundle-tier'),
      text: e.getAttribute('data-hb-text'), hbBg: e.getAttribute('data-hb-bg'),
      bg: e.style.getPropertyValue('--hb-bg').trim(),
      fg: e.style.getPropertyValue('--hb-fg').trim(), title: e.getAttribute('title'),
      before: getComputedStyle(e, '::before').content, fill: cs.backgroundColor, ink: cs.color,
      boxShadow: cs.boxShadow, opacity: cs.opacity, width: e.getBoundingClientRect().width,
    };
  });
}

async function probeNative(fr, harness) {
  return fr.evaluate(h => {
    const probe = document.createElement('span');
    probe.className = 'hud-emblem hb cc-emblem';
    probe.setAttribute('data-h', h);
    document.body.appendChild(probe);
    const cs = getComputedStyle(probe);
    const out = {
      before: getComputedStyle(probe, '::before').content,
      fill: cs.backgroundColor,
      ink: cs.color,
      boxShadow: cs.boxShadow,
      opacity: cs.opacity,
    };
    probe.remove();
    return out;
  }, harness);
}

const OM = { text: 'OM', color: '#6a4fc4', fg: '#ffffff', fill: 'rgb(106, 79, 196)', ink: 'rgb(255, 255, 255)' };
const OX = { text: 'OX', color: '#d95d16', fg: '#000000', fill: 'rgb(217, 93, 22)', ink: 'rgb(0, 0, 0)' };

async function custom(page, sel, harness, what, want = OM) {
  const b = await badge(page, sel);
  const ctx = what + ' ' + JSON.stringify(b);
  assert.ok(b.cls.split(/\s+/).includes('hb'), ctx);
  assert.equal(b.h, harness, 'data-h stays the actual harness: ' + ctx);
  assert.equal(b.bundle, 'opus-max', ctx);
  assert.equal(b.text, want.text, ctx);
  assert.equal(b.hbBg, '1', ctx);
  assert.equal(b.bg.toLowerCase(), want.color, ctx);
  assert.equal(b.fg.toLowerCase(), want.fg, ctx);
  assert.equal(b.before, `"${want.text}"`, 'CSS attr() label: ' + ctx);
  assert.equal(b.fill, want.fill, ctx);
  assert.equal(b.ink, want.ink, ctx);
  assert.equal(b.boxShadow, 'none', ctx);
  assert.equal(b.opacity, '1', ctx);
  assert.ok(b.width > 0, ctx);
  assert.equal(b.title, 'opus-max bundle · runs on ' + harness, ctx);
}

// Saves the Global badge map through the Settings config API.
async function setBadges(page, value, revision) {
  const status = await page.evaluate(async ([value, revision]) => {
    const body = { scope: 'global', key: 'agent.tier_routing_badges', value };
    if (revision) body.revision = revision;
    const r = await fetch('/api/config/set', {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
    });
    return r.status + ' ' + (await r.text());
  }, [value, revision || '']);
  assert.match(status, /^200 /, 'config API badge save: ' + status);
}

// Waits for a surface's carried label (null: the default badge) through the
// page's normal live refresh. A config save does not wake the page stream, so
// the change lands on its idle re-stamp (~15s), and a re-add may need two (the
// invalidated cache renders cold first, then warm): bound it above that.
function labelled(scope, sel, text) {
  return scope.waitForFunction(([s, t]) => {
    const e = document.querySelector(s);
    return !!e && e.getAttribute('data-hb-text') === t;
  }, [sel, text]);
}

async function plain(page, sel, harness, what, native = null) {
  const b = await badge(page, sel);
  const ctx = what + ' ' + JSON.stringify(b);
  assert.equal(b.h, harness, ctx);
  assert.equal(b.bundle, null, ctx);
  assert.equal(b.tier, null, ctx);
  assert.equal(b.text, null, ctx);
  assert.equal(b.hbBg, null, ctx);
  assert.equal(b.bg, '', ctx);
  assert.equal(b.fg, '', ctx);
  assert.equal(b.before, native ? native.before : LABEL[harness], 'default harness label: ' + ctx);
  if (native) {
    assert.equal(b.fill, native.fill, ctx);
    assert.equal(b.ink, native.ink, ctx);
    assert.equal(b.boxShadow, native.boxShadow, ctx);
    assert.equal(b.opacity, native.opacity, ctx);
  }
  assert.notEqual(b.title, 'opus-max bundle · runs on ' + harness, ctx);
}

// The shell page carries the rail; the session view (HUD, subagent card, live
// composer) is its ?frame=1 iframe, hydrated by its own fetches and scripts.
// Wait for each surface before asserting it. Returns the session frame.
async function open(page) {
  const leadState = page.waitForResponse(r => new URL(r.url()).pathname === '/agents/badgelead' && r.request().method() === 'GET');
  await page.goto(base + LEAD);
  await leadState;
  await page.locator(SEL.rail('badgelead')).first().waitFor({ state: 'attached' });
  await page.locator(SEL.rail('badgepeer')).first().waitFor({ state: 'attached' });
  await page.locator('iframe[src*="frame=1"]').waitFor({ state: 'attached' });
  const fr = await (await page.locator('iframe[src*="frame=1"]').elementHandle()).contentFrame();
  await fr.locator(SEL.hud).waitFor({ state: 'attached' });
  await fr.locator(SEL.composer).waitFor({ state: 'attached' });
  await fr.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  if (!(await fr.locator(SEL.card).count())) {
    await fr.locator('#sbadge').click();
    await fr.locator(SEL.card).first().waitFor({ state: 'attached' });
  }
  return fr;
}

async function pickModel(fr, id) {
  if (!(await fr.locator('#harness-popover .lmenu-model-trig').isVisible().catch(() => false))) {
    await fr.locator('#composer-harness').click();
  }
  await fr.locator('#harness-popover .lmenu-model-trig').click();
  await fr.locator(`[data-model-id="${id}"]`).click();
}

(async () => {
  fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    // Wide enough that the shell docks the rail open, so the rail row renders
    // visibly for the capture.
    const page = await browser.newPage({ viewport: { width: 1920, height: 900 } });
    applyDefaultTimeouts(page);
    // This suite checks the flat baseline, including suppression of native insets.
    await page.addInitScript(() => localStorage.setItem('ws_dashboard_hb_style', 's0'));
    const errors = [];
    page.on('pageerror', e => { errors.push(e.message); console.error('PAGE ERROR', e.message); });
    await page.route('**/support/choices*', route => route.fulfill({ contentType: 'application/json', body: JSON.stringify(choices) }));
    let fr = await open(page);
    assert.equal(await fr.evaluate(() => typeof window.WsBundleBadge === 'object' && typeof window.WsBundleBadge.sync), 'function',
      'the shared bundle badge module rides the dashboard page');

    await custom(page, SEL.rail('badgelead'), 'claude', 'rail lead');
    await custom(page, SEL.rail('badgepeer'), 'claude', 'rail peer');
    await custom(fr, SEL.card, 'codex', 'subagent card');
    await custom(fr, SEL.hud, 'codex', 'HUD node');
    await custom(fr, SEL.composer, 'claude', 'composer emblem');
    await page.locator(`.rs[data-rid="badgelead"]`).screenshot({ path: path.join(shots, 'rail-custom-badge.png') });
    await fr.locator('#composer-harness').screenshot({ path: path.join(shots, 'composer-custom-badge.png') });
    await fr.locator('#agisland').screenshot({ path: path.join(shots, 'hud-custom-badge.png') });

    // The compact composer paints a badge only from a selection that carries
    // one; a selection without it shows the harness default. Also exercise all
    // 4 computed CSS states across claude, codex, agy, codex_openai, and pi-rpc
    // driven through the real compiled WsBundleBadge.resolveTier helper.
    const native = {};
    for (const h of ['claude', 'codex', 'agy', 'codex_openai', 'pi-rpc']) {
      native[h] = await probeNative(fr, h);
    }
    assert.equal(native.claude.before, '"Cl"');
    assert.equal(native.codex.before, '"Co"');
    assert.equal(native.agy.before, '"Ag"');
    assert.equal(native.codex_openai.before, '"Co"');
    assert.match(native.codex_openai.boxShadow, /rgb\(47, 111, 94\).*inset/);
    assert.equal(native['pi-rpc'].before, '"Pi"');
    assert.match(native['pi-rpc'].boxShadow, /rgb\(90, 90, 90\).*inset/);

    await fr.evaluate(() => {
      const inst = window.WsCompactComposer.create(document, {});
      inst.el.id = 'cc-fixture';
      document.body.appendChild(inst.el);
      inst.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', badge: { text: 'OM', color: '#6a4fc4' } });
      window.__cc = inst;
    });
    await custom(fr, '#cc-fixture .cc-emblem', 'codex', 'compact composer');
    await fr.evaluate(() => window.__cc.setSelection({ harness: 'claude', model: 'sonnet', effort: 'high' }));
    await plain(fr, '#cc-fixture .cc-emblem', 'claude', 'compact composer override', native.claude);

    const resolveMap = {
      badges: { 'cost-saver': { text: 'CS', color: '#6a4fc4' } },
      tiers: {
        'cost-saver': { small: { mode: 'custom', color: '#1d7348' }, medium: { mode: 'harness' } },
        'tier-only': { small: { mode: 'custom', color: '#f4d03f' }, medium: { mode: 'harness' }, large: { mode: 'custom', color: '#1d7348' } },
      },
    };
    const setResolved = async (slug, size, harness) => fr.evaluate(([cfg, sl, sz, h]) => {
      const resolved = window.WsBundleBadge.resolveTier(cfg.badges, cfg.tiers, sl, sz, h);
      window.__cc.setSelection({
        harness: h, model: 'm', effort: 'high',
        tier_bundle: sl, tier_bundle_tier: sz,
        ...(resolved ? { badge: resolved } : {}),
      });
    }, [resolveMap, slug, size, harness]);

    // State 1: unset bundle + harness mode -> native glyph, fill, ink, and rings.
    for (const h of ['claude', 'codex', 'agy', 'codex_openai', 'pi-rpc']) {
      await setResolved('tier-only', 'medium', h);
      await plain(fr, '#cc-fixture .cc-emblem', h, 'state 1 native ' + h, native[h]);
    }

    // State 2: bundle set + inherit/custom -> bundle text + custom fill + WCAG ink + box-shadow:none (suppressing rings).
    for (const [size, fill, ink] of [['xlarge', 'rgb(106, 79, 196)', 'rgb(255, 255, 255)'], ['small', 'rgb(29, 115, 72)', 'rgb(255, 255, 255)']]) {
      for (const h of ['codex', 'codex_openai', 'pi-rpc']) {
        await setResolved('cost-saver', size, h);
        const b = await badge(fr, '#cc-fixture .cc-emblem');
        assert.equal(b.h, h);
        assert.equal(b.bundle, 'cost-saver');
        assert.equal(b.tier, size);
        assert.equal(b.text, 'CS');
        assert.equal(b.hbBg, '1');
        assert.equal(b.before, '"CS"');
        assert.equal(b.fill, fill);
        assert.equal(b.ink, ink);
        assert.equal(b.boxShadow, 'none', 'state 2 clears native ring on ' + h);
        assert.equal(b.opacity, '1');
      }
    }

    // State 3 ((4202)=a): bundle set + harness mode -> bundle text + native bg/fg/rings (including codex_openai & pi-rpc).
    for (const h of ['claude', 'codex', 'agy', 'codex_openai', 'pi-rpc']) {
      await setResolved('cost-saver', 'medium', h);
      const b = await badge(fr, '#cc-fixture .cc-emblem');
      assert.equal(b.h, h);
      assert.equal(b.bundle, 'cost-saver');
      assert.equal(b.tier, 'medium');
      assert.equal(b.text, 'CS');
      assert.equal(b.hbBg, null, 'state 3 omits data-hb-bg');
      assert.equal(b.bg, '');
      assert.equal(b.fg, '');
      assert.equal(b.before, '"CS"', 'state 3 renders bundle text on ' + h);
      assert.equal(b.fill, native[h].fill, 'state 3 inherits native fill on ' + h);
      assert.equal(b.ink, native[h].ink, 'state 3 inherits native ink on ' + h);
      assert.equal(b.boxShadow, native[h].boxShadow, 'state 3 preserves native boxShadow/ring on ' + h);
      assert.equal(b.opacity, native[h].opacity);
    }

    // State 4 ((4201)=a): bundle unset + custom mode -> native Cl/Co/Ag/Pi glyph + custom color + WCAG AA ink + box-shadow:none.
    for (const [size, color, fill, ink] of [
      ['small', '#f4d03f', 'rgb(244, 208, 63)', 'rgb(0, 0, 0)'],
      ['large', '#1d7348', 'rgb(29, 115, 72)', 'rgb(255, 255, 255)'],
    ]) {
      for (const h of ['claude', 'codex', 'agy', 'codex_openai', 'pi-rpc']) {
        await setResolved('tier-only', size, h);
        const b = await badge(fr, '#cc-fixture .cc-emblem');
        assert.equal(b.h, h);
        assert.equal(b.bundle, 'tier-only');
        assert.equal(b.tier, size);
        assert.equal(b.text, null, 'state 4 omits data-hb-text');
        assert.equal(b.hbBg, '1');
        assert.equal(b.bg.toLowerCase(), color);
        assert.equal(b.before, native[h].before, 'state 4 renders native glyph on ' + h);
        assert.equal(b.fill, fill, 'state 4 applies custom fill on ' + h);
        assert.equal(b.ink, ink, 'state 4 applies WCAG AA ink on ' + h);
        assert.equal(b.boxShadow, 'none', 'state 4 clears native ring on ' + h);
        assert.equal(b.opacity, '1');
      }
    }

    // Transition from State 4 (color-only) back to State 1 (native) restores codex_openai / pi-rpc rings.
    for (const h of ['codex_openai', 'pi-rpc']) {
      await fr.evaluate(harness => window.__cc.setSelection({ harness, model: 'm', effort: 'high' }), h);
      await plain(fr, '#cc-fixture .cc-emblem', h, 'state 4 -> state 1 restore ' + h, native[h]);
    }
    await fr.evaluate(() => { window.__cc.el.remove(); delete window.__cc; });

    // (i) Settings edits, deletes and re-adds the badge while the session stays
    // open: every surface, the never-re-rendered composer footer included,
    // follows through the normal live refresh without navigating.
    await page.evaluate(() => { window.__stay = 1; });
    await fr.evaluate(() => { window.__stay = 1; window.__footer = document.querySelector('#composer-harness .hud-emblem'); });
    const stayed = async () => {
      assert.equal(await page.evaluate(() => window.__stay), 1, 'shell page did not navigate');
      assert.equal(await fr.evaluate(() => window.__stay === 1 && window.__footer === document.querySelector('#composer-harness .hud-emblem')), true,
        'session frame did not navigate and kept its composer footer');
    };
    const surfaces = [[page, SEL.rail('badgelead'), 'claude', 'rail lead'], [page, SEL.rail('badgepeer'), 'claude', 'rail peer'],
      [fr, SEL.card, 'codex', 'subagent card'], [fr, SEL.hud, 'codex', 'HUD node'], [fr, SEL.composer, 'claude', 'composer emblem']];
    await setBadges(page, { 'opus-max': { text: 'OX', color: '#d95d16' } }, revision);
    for (const [scope, sel, h, what] of surfaces) {
      await labelled(scope, sel, 'OX');
      await custom(scope, sel, h, what + ' after live recolor', OX);
    }
    await stayed();
    await setBadges(page, {});
    for (const [scope, sel, h, what] of surfaces) {
      await labelled(scope, sel, null);
      await plain(scope, sel, h, what + ' after live badge delete');
    }
    await stayed();
    await page.locator('.rs[data-rid="badgepeer"]').screenshot({ path: path.join(shots, 'rail-after-delete.png') });
    await fr.locator('#composer-harness').screenshot({ path: path.join(shots, 'composer-after-delete.png') });
    await setBadges(page, { 'opus-max': { text: 'OM', color: '#6a4fc4' } });
    for (const [scope, sel, h, what] of surfaces) {
      await labelled(scope, sel, 'OM');
      await custom(scope, sel, h, what + ' after live re-add');
    }
    await stayed();

    // (ii) A manual model override in the live composer clears the badge while
    // it is in flight; a failure restores it; success keeps it cleared and the
    // next server render agrees.
    const held = [];
    let arrived = null;
    await page.route('**/agents/badgelead/settings', route => { held.push(route); if (arrived) arrived(); });
    const nextHeld = () => held.length ? Promise.resolve() : new Promise(r => { arrived = r; });
    await pickModel(fr, 'sonnet');
    await nextHeld();
    await plain(fr, SEL.composer, 'claude', 'composer override in flight');
    await held.shift().fulfill({ status: 500, contentType: 'text/plain', body: 'override failed' });
    await fr.waitForFunction(s => document.querySelector(s).getAttribute('data-hb-text') === 'OM', SEL.composer);
    await custom(fr, SEL.composer, 'claude', 'composer after failed override');

    arrived = null;
    await pickModel(fr, 'sonnet');
    await nextHeld();
    await plain(fr, SEL.composer, 'claude', 'composer second override in flight');
    const accepted = page.waitForResponse(r => new URL(r.url()).pathname === '/agents/badgelead/settings');
    await held.shift().continue();
    assert.equal((await accepted).status(), 200);
    await fr.waitForFunction(() => /sonnet/.test(document.querySelector('#composer-harness .harness-value').textContent));
    await plain(fr, SEL.composer, 'claude', 'composer after accepted override');
    await custom(page, SEL.rail('badgepeer'), 'claude', 'untouched peer row');
    await page.unroute('**/agents/badgelead/settings');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');

    fr = await open(page);
    await plain(fr, SEL.composer, 'claude', 'composer re-rendered after override');
    await plain(page, SEL.rail('badgelead'), 'claude', 'rail lead re-rendered after override');
    await custom(page, SEL.rail('badgepeer'), 'claude', 'rail peer still on its bundle');
    await custom(fr, SEL.hud, 'codex', 'HUD still on its bundle');
    await fr.locator('#composer-harness').screenshot({ path: path.join(shots, 'composer-after-override.png') });

    assert.deepEqual(errors, []);
    console.log('bundle badge surfaces passed; captures in ' + shots);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
