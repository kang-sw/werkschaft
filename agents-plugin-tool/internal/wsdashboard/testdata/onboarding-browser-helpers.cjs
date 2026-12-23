const assert = require('node:assert/strict');
const path = require('node:path');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

module.exports = function (origin, shots) {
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

async function stubRoutes(context, opts = {}) {
  const statusPayload = opts.accountStatus || accountStatus;
  await context.route(url => url.origin === origin && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await context.route(url => url.origin === origin && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/account/status', route =>
    route.fulfill({ json: statusPayload }));
  // Fixture daemons that do not mount Locks or AlertHistory return 503 on
  // the shell's ambient status-bar/topbar probes; answer empty idle payloads.
  await context.route(url => url.origin === origin && url.pathname === '/api/locks', route =>
    route.fulfill({ json: { pool: { active: 0, limit: 0 }, running: [], queued: [], history: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/alerts/history', route =>
    route.fulfill({ json: { entries: [] } }));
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

async function enterWorkflowModeHub(frame, mode = 'wsflow') {
  const card = frame.locator('#grid .dlanding .wob[data-onboarding="card"]');
  await card.waitFor();
  await frame.locator('#grid .dlanding .wob[data-onboarding="card"]:is([data-view="page0"], [data-view="hub"])').waitFor();
  if ((await card.getAttribute('data-view')) === 'page0') {
    const modeCard = frame.locator(`[data-workflow-mode-card="${mode}"]`);
    await modeCard.waitFor({ state: 'visible' });
    await modeCard.click();
  }
  await frame.locator('#grid .dlanding .wob[data-onboarding="card"][data-view="hub"][data-chapter]').waitFor();
  return frame;
}

async function homeFrame(page, opts = {}) {
  await page.locator('#frames iframe.sframe.on').waitFor();
  const handle = await page.locator('#frames iframe.sframe.on').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid .dlanding .wob[data-onboarding="card"]').waitFor();
  if (!opts.allowPage0) {
    await enterWorkflowModeHub(frame, opts.mode || 'wsflow');
  }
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
    const stage = document.querySelector('.wob-stage').getBoundingClientRect();
    const toc = document.querySelector('.wob-toc').getBoundingClientRect();
    const mid = b.left + box.clientLeft + box.clientWidth / 2;
    return {
      cardLeft: stage.left, cardRight: stage.right, cardWidth: stage.width, tocWidth: toc.width, tocTop: toc.top, mainTop: document.querySelector('.wob-main').getBoundingClientRect().top,
      off: Math.abs((stage.left + stage.right) / 2 - mid), across: box.scrollWidth > box.clientWidth || document.documentElement.scrollWidth > document.documentElement.clientWidth,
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

  return { settle, shot, stubRoutes, enterWorkflowModeHub, homeFrame, layout, docked, chip, toc, applyDefaultTimeouts };
};
