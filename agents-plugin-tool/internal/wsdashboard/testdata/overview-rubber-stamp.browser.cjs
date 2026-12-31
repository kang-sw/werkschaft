'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const ko = require('../../wsi18n/tables/ko.json');
const [origin, theme] = process.argv.slice(2);
const session = origin + '/s/stampbrowser';
const artifacts = process.env.WS_STAMP_ARTIFACTS;
const topic = 'topic-scenery';
const source = 'section.topic[data-topic="' + topic + '"] .wb-topic-rubber-stamp';
const card = name => '.d-ov-card[data-ov-topic="' + name + '"]';
const label = key => ko['js.wb.stamp.' + key];

async function fixture(page, action) {
  const response = await page.request.post(origin + '/fixture/' + action);
  assert.ok(response.ok(), action + ' ' + await response.text());
  const data = await response.json();
  if (data.board) {
    await page.waitForFunction(({board, live}) =>
      document.querySelector('#r-board').dataset.h === board &&
      document.querySelector('#r-convlive').dataset.h === live, data);
  }
  return data;
}

const press = (page, selector) => page.evaluate(s => document.querySelector(s).click(), selector);

// Overview swallows clicks on the board while open, so staging and unstaging
// are driven through the event the header button emits.
const stage = page => page.evaluate(selector => {
  const button = document.querySelector(selector), html = document.documentElement;
  button.dispatchEvent(new CustomEvent('wb-topic-rubber-stamp', {bubbles: true, detail: {
    rid: html.dataset.rid, incarnation: html.dataset.boardIncarnation, topic: 'topic-scenery',
    title: 'topic-scenery', on: button.dataset.stampCommitted === 'off',
  }}));
}, source);

// A queued change that reaches this page only through the server's held view:
// the board region is unchanged, so no board swap refreshes Overview.
async function queue(page, on) {
  const response = await page.request.post(session + '/message', {data: {text: '',
    boardIncarnation: await page.locator('html').getAttribute('data-board-incarnation'),
    stagedActions: [{kind: 'topic_rubber_stamp', topic, on}]}});
  assert.ok(response.ok(), 'queue ' + await response.text());
  const board = await page.locator('#r-board').getAttribute('data-h');
  assert.equal((await fixture(page, 'publish')).board, board, 'held echo changed the board');
  return (await response.json()).id;
}

async function open(page) {
  // Overview mounts after the first paint; an earlier toggle does nothing.
  await page.waitForFunction(() => {
    if (!window.WsOverview.active()) window.WsOverview.toggle();
    return window.WsOverview.active();
  });
  await page.locator(card(topic)).waitFor();
}

// read waits for the card to mirror the expected stamp and returns what is
// painted. Expected colors are resolved from the shared theme tokens.
async function read(page, committed, pending) {
  await page.waitForFunction(({selector, committed, pending}) => {
    const c = document.querySelector(selector);
    return c && c.getAttribute('data-stamp-committed') === committed &&
      c.getAttribute('data-stamp-pending') === pending;
  }, {selector: card(topic), committed, pending});
  return page.locator(card(topic)).evaluate(c => {
    const probe = document.body.appendChild(document.createElement('i'));
    const color = token => { probe.style.color = 'var(' + token + ')'; return getComputedStyle(probe).color; };
    const amber = color('--rs-on-glow'), blue = color('--wb-primary'), ink = color('--rs-on');
    probe.remove();
    const shadow = getComputedStyle(c).boxShadow;
    const badge = c.querySelector('.d-ov-head > .d-ov-stamp');
    const out = {
      here: c.classList.contains('d-ov-here'),
      amberRail: shadow.includes(amber + ' 3px 0px 0px 0px inset'),
      dualRail: shadow.includes(blue + ' 4px 0px 0px 0px inset') && shadow.includes(amber + ' 7px 0px 0px 0px inset'),
      blueRail: shadow.includes(blue + ' 4px 0px 0px 0px inset'),
      background: getComputedStyle(c).backgroundColor,
      badges: c.querySelectorAll('.d-ov-stamp').length,
    };
    if (badge) {
      const body = badge.querySelector('.wb-stamp-body');
      const m = new DOMMatrix(getComputedStyle(body).transform);
      Object.assign(out, {
        label: badge.getAttribute('aria-label'), title: badge.title, role: badge.getAttribute('role'),
        ring: getComputedStyle(badge, '::after').borderTopStyle,
        inked: getComputedStyle(badge).color === ink,
        angle: Math.round(Math.atan2(m.b, m.a) * 180 / Math.PI),
        // A missing sprite symbol leaves the <use> with no geometry.
        glyphs: [...badge.querySelectorAll('use')].map(u => u.getAttribute('href') + ':' + (u.getBBox().width > 0)),
      });
    }
    return out;
  });
}

function unmarked(state, plain, why) {
  assert.equal(state.badges, 0, why);
  assert.equal(state.amberRail, false, why);
  assert.equal(state.dualRail, false, why);
  if (plain) assert.equal(state.background, plain, why);
}

function pendingBadge(state, committed, pose) {
  const held = pose.startsWith('held');
  assert.equal(state.badges, 1, pose);
  assert.equal(state.ring, held ? 'dotted' : 'dashed', pose);
  assert.equal(state.label, label(held ? 'held' : pose === 'staged-on' ? 'on' : 'off'), pose);
  assert.equal(state.title, state.label, pose);
  assert.equal(state.angle, pose.endsWith('-on') ? 0 : -18, pose);
  // Only the server-committed stamp lights the card, even during a pending OFF.
  assert.equal(state.here ? state.dualRail : state.amberRail, committed === 'on', pose);
}

async function makeCurrent(page, name) {
  await press(page, card(name));
  await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
  await page.waitForFunction(name => document.querySelector('section.topic[data-current]')?.dataset.topic === name, name);
  await open(page);
  await page.locator(card(name) + '.d-ov-here').waitFor();
}

async function shot(page, name) {
  if (!artifacts) return;
  fs.mkdirSync(artifacts, {recursive: true});
  await page.locator('.d-ov-panel').screenshot({path: path.join(artifacts, theme + '-' + name + '.png'), animations: 'disabled'});
}

(async () => {
  const browser = await chromium.launch({headless: true, args: ['--disable-background-networking', '--no-proxy-server']});
  const errors = [];
  try {
    const context = await browser.newContext({locale: 'ko-KR', colorScheme: theme, reducedMotion: 'reduce', viewport: {width: 1800, height: 1100}});
    applyDefaultTimeouts(context);
    await context.route('**/*', route => route.request().url().startsWith(origin + '/') ? route.continue() : route.abort());
    const page = await context.newPage();
    page.on('pageerror', e => { errors.push(e.message); console.error(e.message); });
    const ready = page.waitForEvent('websocket', socket => socket.url().includes('/stampbrowser/events'))
      .then(socket => socket.waitForEvent('framereceived'));
    await Promise.all([ready, page.goto(session + '?theme=' + theme)]);
    await page.locator('#grid:not([inert])').waitFor();
    if (!await page.locator('#bcol').isVisible()) await page.locator('[data-cv-right="board"]').click();
    await page.locator(source + ':not([hidden])').waitFor({state: 'attached'});
    assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
    // Overview's current topic is the one crossing the column's middle: make
    // each topic tall enough that a jump puts its target there.
    await page.addStyleTag({content: '#r-board > section.topic { min-height: 1100px; }'});
    // The default state filter hides closed topics from board and Overview.
    await press(page, '[data-filter="all"]');
    await open(page);
    await makeCurrent(page, 'topic-other');

    // OFF and closed topics carry no highlight and no badge.
    const off = await read(page, 'off', null);
    assert.equal(off.here, false);
    unmarked(off, null, 'committed off');
    assert.deepEqual(await page.locator(card('done')).evaluate(c =>
      [c.getAttribute('data-stamp-committed'), c.querySelectorAll('.d-ov-stamp').length]), [null, 0], 'closed topic');

    // A sync that changes no pose asks for no refresh; staging asks for one.
    const requests = await page.evaluate(() => {
      const refresh = window.WsOverview.refresh;
      window.__refreshes = 0;
      window.WsOverview.refresh = function () { window.__refreshes++; return refresh.apply(this, arguments); };
      document.dispatchEvent(new CustomEvent('wb-topic-rubber-stamp-sync'));
      const unchanged = window.__refreshes;
      return [unchanged, refresh];
    });
    await stage(page);
    assert.deepEqual([requests[0], await page.evaluate(() => window.__refreshes)], [0, 1], 'refresh requests');
    let state = await read(page, 'off', 'staged-on');
    pendingBadge(state, 'off', 'staged-on');
    assert.equal(state.background, off.background, 'staged ON keeps the plain card');

    // Overview intercepts outside clicks. Dismiss from the live composer and reopen.
    await page.evaluate(() => window.WsOverview.toggle());
    await page.waitForFunction(() => !window.WsOverview.active());
    await page.locator('#rsbadges [data-remove-action="' + topic + '"]').click();
    assert.equal(await page.locator(source).getAttribute('data-stamp-pending'), null);
    await open(page);
    unmarked(await read(page, 'off', null), off.background, 'unstaged');

    await fixture(page, 'busy');
    let id = await queue(page, true);
    state = await read(page, 'off', 'held-on');
    pendingBadge(state, 'off', 'held-on');
    assert.equal(state.background, off.background, 'held ON keeps the plain card');
    await shot(page, 'held-on');

    // Server commit: the live board takes the new markers in place.
    assert.equal(await fixture(page, 'claim'), id);
    await fixture(page, 'accept');
    const on = await read(page, 'on', null);
    assert.equal(on.here, false);
    assert.equal(on.amberRail, true, 'amber rail');
    assert.notEqual(on.background, off.background, 'warm wash');
    assert.equal(on.badges, 1);
    assert.equal(on.role, 'img');
    assert.equal(on.label, label('active'));
    assert.equal(on.inked, true);
    assert.equal(on.ring, 'none');
    assert.equal(on.angle, 0, 'stamped pose');
    assert.deepEqual(on.glyphs, ['#i-stamp:true', '#i-stamp-pad:true']);
    await shot(page, 'on');

    // Clicking the badge jumps to the topic and stages nothing.
    await page.locator(card(topic) + ' .d-ov-stamp').click();
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
    await page.waitForFunction(name => document.querySelector('section.topic[data-current]')?.dataset.topic === name, topic);
    assert.equal(await page.locator('#rsbadges > .rs-cap').count(), 0, 'badge click staged a change');
    assert.equal(await page.locator(source).getAttribute('data-stamp-pending'), null);
    await open(page);

    await page.locator(card(topic) + '.d-ov-here').waitFor();
    const here = await read(page, 'on', null);
    assert.equal(here.here, true);
    assert.equal(here.dualRail, true, 'current and stamped');
    assert.equal(here.badges, 1);
    assert.equal(here.inked, true);
    await shot(page, 'on-here');

    await stage(page);
    pendingBadge(await read(page, 'on', 'staged-off'), 'on', 'staged-off');
    await stage(page);
    assert.equal((await read(page, 'on', null)).ring, 'none', 'unstaged OFF');
    id = await queue(page, false);
    pendingBadge(await read(page, 'on', 'held-off'), 'on', 'held-off');
    await shot(page, 'held-off-here');
    assert.equal(await fixture(page, 'claim'), id);
    await fixture(page, 'accept');
    state = await read(page, 'off', null);
    assert.equal(state.blueRail, true, 'selection stays');
    unmarked(state, null, 'committed off again');

    // A source attribute change plus a scheduled refresh updates the same card.
    const kept = await page.locator(card(topic)).elementHandle();
    for (const committed of ['on', 'off']) {
      await page.evaluate(({source, committed}) => {
        document.querySelector(source).setAttribute('data-stamp-committed', committed);
        window.WsOverview.refresh();
      }, {source, committed});
      state = await read(page, committed, null);
      assert.equal(state.badges, committed === 'on' ? 1 : 0);
      assert.equal(state.dualRail, committed === 'on');
      assert.ok(await kept.evaluate(c => c.isConnected), 'card reused');
    }
    assert.deepEqual(errors, []);
    console.log(theme, 'overview rubber stamp passed');
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
