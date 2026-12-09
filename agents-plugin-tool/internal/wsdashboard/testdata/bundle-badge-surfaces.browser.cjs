// Chromium acceptance for custom Global tier bundle badges on an active,
// hydrated session: rail rows, the subagent card, the HUD node, the live
// composer emblem and the compact composer all show the canonical span.hb with
// data-h on the actual harness; a manual composer override clears the badge
// (and a failed one restores it); deleting the badge entry through the config
// API falls back to the default badge on the next render.
// Run by TestBundleBadgeSurfacesBrowser: node <this> <base> <shots> <revision>.
'use strict';
const assert = require('node:assert/strict');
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
      text: e.getAttribute('data-hb-text'), bg: e.style.getPropertyValue('--hb-bg').trim(),
      fg: e.style.getPropertyValue('--hb-fg').trim(), title: e.getAttribute('title'),
      before: getComputedStyle(e, '::before').content, fill: cs.backgroundColor, ink: cs.color,
    };
  });
}

async function custom(page, sel, harness, what) {
  const b = await badge(page, sel);
  const ctx = what + ' ' + JSON.stringify(b);
  assert.ok(b.cls.split(/\s+/).includes('hb'), ctx);
  assert.equal(b.h, harness, 'data-h stays the actual harness: ' + ctx);
  assert.equal(b.bundle, 'opus-max', ctx);
  assert.equal(b.text, 'OM', ctx);
  assert.equal(b.bg.toLowerCase(), '#6a4fc4', ctx);
  assert.equal(b.fg.toLowerCase(), '#ffffff', ctx);
  assert.equal(b.before, '"OM"', 'CSS attr() label: ' + ctx);
  assert.equal(b.fill, 'rgb(106, 79, 196)', ctx);
  assert.equal(b.ink, 'rgb(255, 255, 255)', ctx);
  assert.equal(b.title, 'opus-max bundle · runs on ' + harness, ctx);
}

async function plain(page, sel, harness, what) {
  const b = await badge(page, sel);
  const ctx = what + ' ' + JSON.stringify(b);
  assert.equal(b.h, harness, ctx);
  assert.equal(b.bundle, null, ctx);
  assert.equal(b.text, null, ctx);
  assert.equal(b.bg, '', ctx);
  assert.equal(b.fg, '', ctx);
  assert.equal(b.before, LABEL[harness], 'default harness label: ' + ctx);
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
    const errors = [];
    page.on('pageerror', e => { errors.push(e.message); console.error('PAGE ERROR', e.message); });
    await page.route('**/support/choices*', route => route.fulfill({ contentType: 'application/json', body: JSON.stringify(choices) }));
    let fr = await open(page);
    assert.equal(await fr.evaluate(() => typeof window.WsBundleBadge === 'object' && typeof window.WsBundleBadge.follow), 'function',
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
    // one; a selection without it shows the harness default.
    await fr.evaluate(() => {
      const inst = window.WsCompactComposer.create(document, {});
      inst.el.id = 'cc-fixture';
      document.body.appendChild(inst.el);
      inst.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', badge: { text: 'OM', color: '#6a4fc4' } });
      window.__cc = inst;
    });
    await custom(fr, '#cc-fixture .cc-emblem', 'codex', 'compact composer');
    await fr.evaluate(() => window.__cc.setSelection({ harness: 'claude', model: 'sonnet', effort: 'high' }));
    await plain(fr, '#cc-fixture .cc-emblem', 'claude', 'compact composer override');
    await fr.evaluate(() => { window.__cc.el.remove(); });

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

    // (i) Deleting the bundle's badge entry falls back to the default badge on
    // the next render, everywhere the bundle is still the provenance.
    const status = await page.evaluate(async rev => {
      const r = await fetch('/api/config/set', {
        method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ scope: 'global', key: 'agent.tier_routing_badges', value: {}, revision: rev }),
      });
      return r.status + ' ' + (await r.text());
    }, revision);
    assert.match(status, /^200 /, 'config API delete: ' + status);
    fr = await open(page);
    await plain(page, SEL.rail('badgepeer'), 'claude', 'rail peer after badge delete');
    await plain(fr, SEL.card, 'codex', 'subagent card after badge delete');
    await plain(fr, SEL.hud, 'codex', 'HUD node after badge delete');
    await plain(fr, SEL.composer, 'claude', 'composer after badge delete');
    await page.locator('.rs[data-rid="badgepeer"]').screenshot({ path: path.join(shots, 'rail-after-delete.png') });

    assert.deepEqual(errors, []);
    console.log('bundle badge surfaces passed; captures in ' + shots);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
