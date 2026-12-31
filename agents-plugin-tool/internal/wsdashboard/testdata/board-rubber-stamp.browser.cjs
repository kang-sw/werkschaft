'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {pathToFileURL} = require('node:url');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const ko = require('../../wsi18n/tables/ko.json');
const [origin, layoutOrigin] = process.argv.slice(2);
const session = origin + '/s/stampbrowser';
const layoutSession = layoutOrigin + '/s/stampbrowser';
const topic = 'topic-scenery';
const title = '고정 패널 시너리 팝업 시 검정 화면 버그';
const section = 'section.topic[data-topic="' + topic + '"]';
const toggle = section + ' .wb-topic-rubber-stamp';
const stagedSelector = '#composer > .cbadges > .sbwrap > #rsbadges > .rs-cap';
const artifacts = process.env.WS_STAMP_ARTIFACTS;
const reference = artifacts && process.env.WS_STAMP_REFERENCE;
const gpu = process.env.MESA_D3D12_DEFAULT_ADAPTER_NAME === 'NVIDIA';
const label = key => ko['js.wb.stamp.' + key];

async function fixture(page, action) {
  const response = await page.request.post(new URL('/fixture/' + action, page.url()).href);
  assert.ok(response.ok(), action + ' ' + await response.text());
  const data = await response.json();
  if (data.board) {
    await page.waitForFunction(({board, live}) =>
      document.querySelector('#r-board').dataset.h === board &&
      document.querySelector('#r-convlive').dataset.h === live, data);
  }
  return data;
}

async function reveal(page) {
  const head = page.locator(section + ' .tophead');
  if (await page.evaluate(() => matchMedia('(hover: hover)').matches)) await head.hover();
  else if (await head.locator('.wb-tbar-toggle').isVisible()) await head.locator('.wb-tbar-toggle').tap();
  await page.waitForFunction(selector => {
    const close = document.querySelector(selector + ' .wb-topic-close');
    return close.getBoundingClientRect().width === 24 && getComputedStyle(close).pointerEvents === 'auto';
  }, section);
}

async function resting(page) {
  await page.mouse.move(0, 0);
  await page.locator('#ctext + .wsc-editor').click();
  await page.waitForFunction(selector => {
    const b = document.querySelector(selector);
    return b.parentElement.getBoundingClientRect().width === 26;
  }, toggle);
  const button = page.locator(toggle);
  const box = await button.boundingBox();
  assert.equal(box.width, 26);
  assert.equal(box.x + box.width, (await page.locator(section + ' .wb-tbar-toggle').boundingBox()).x);
  assert(await button.evaluate(b => {
    const r = b.getBoundingClientRect();
    return b.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)) &&
      [...b.parentElement.children].every(el => el === b ||
        (el.getBoundingClientRect().width === 0 && getComputedStyle(el).pointerEvents === 'none'));
  }), 'only the resting stamp receives pointer input');
  return box.x;
}

async function shift(page) {
  const x = await resting(page);
  const button = page.locator(toggle);
  await reveal(page);
  assert.equal(x - (await button.boundingBox()).x, 42);
  assert.equal((await page.locator(section + ' .wb-tbar-toggle').boundingBox()).width, 0);
  assert(await button.evaluate(b => b.parentNode.getAnimations({subtree: true}).length === 0), 'reduced motion');

  await resting(page);
  await page.emulateMedia({reducedMotion: 'no-preference'});
  // Seek the real CSS transitions together, without relying on frame timing.
  const middle = await button.evaluate(b => {
    const head = b.closest('.tophead');
    head.classList.add('wb-tbar-open');
    const animations = head.getAnimations({subtree: true});
    for (const a of animations) {
      a.pause();
      a.currentTime = a.effect.getComputedTiming().endTime / 2;
    }
    const mid = {
      x: b.getBoundingClientRect().x,
      // The hidden maximize/minimize alternative has no box or transition.
      guarded: [...b.parentElement.children].every(el => el === b || getComputedStyle(el).display === 'none' ||
        getComputedStyle(el).pointerEvents === 'none'),
    };
    for (const a of animations) a.finish();
    return mid;
  });
  assert(middle.x < x && middle.x > x - 42, 'stamp travels through an intermediate position');
  assert(middle.guarded, 'no sibling hit targets while shifting');
  assert.equal(await button.evaluate(b => getComputedStyle(b.parentElement.lastElementChild).pointerEvents), 'auto');
  await button.evaluate(b => b.closest('.tophead').classList.remove('wb-tbar-open'));
  await resting(page);
  await page.emulateMedia({reducedMotion: 'reduce'});
}

// Check committed cues separately from the requested pose, including during
// held OFF, when the topic is still marked ON and the glyph is tilted.
async function pose(page, on, pending = '') {
  await page.waitForFunction(({toggle, on, pending}) => {
    const b = document.querySelector(toggle);
    return b && !b.hidden && b.dataset.stampCommitted === (on ? 'on' : 'off') &&
      (b.dataset.stampPending || '') === pending;
  }, {toggle, on, pending});
  const button = page.locator(toggle);
  const actual = await button.evaluate(b => {
    const bar = b.closest('.tbar');
    const m = new DOMMatrix(getComputedStyle(b.querySelector('.wb-stamp-body')).transform);
    return {
      pressed: b.getAttribute('aria-pressed'),
      label: b.getAttribute('aria-label'),
      capsules: bar.querySelectorAll('.wb-stamp-active').length,
      accent: getComputedStyle(bar).boxShadow.includes('inset') && getComputedStyle(bar).boxShadow.includes('3px'),
      ring: getComputedStyle(b, '::after').borderTopStyle,
      angle: Math.round(Math.atan2(m.b, m.a) * 180 / Math.PI),
      glow: getComputedStyle(b).boxShadow !== 'none',
    };
  });
  const held = pending.startsWith('held');
  assert.deepEqual(actual, {
    pressed: String(on), label: label(held ? 'held' : pending ? 'unstage' : on ? 'disable' : 'enable'),
    capsules: 0, accent: on, ring: held ? 'dotted' : pending ? 'dashed' : 'none',
    angle: (pending ? pending.endsWith('-on') : on) ? 0 : -18, glow: on && !pending,
  });
  const staged = page.locator(stagedSelector);
  const queued = page.locator('#r-convlive .held .rs-cap');
  assert.equal(await staged.count(), Number(!!pending && !held));
  assert.equal(await queued.count(), Number(held));
  if (on || pending) await resting(page);
  if (!pending) return;
  const cap = held ? queued : staged;
  assert.equal(await cap.getAttribute('data-stamp-topic'), topic);
  assert.equal(await cap.getAttribute('data-stamp-on'), String(!on));
  assert.equal(await cap.locator('.rs-cap-topic').textContent(), title);
  assert.equal(await cap.locator('.rs-cap-badge').textContent(), label(on ? 'off' : 'on'));
  assert.equal(await cap.locator('button[data-remove-action]').count(), Number(!held));
  if (held) assert.equal(await cap.getAttribute('data-stamp-incarnation'), await page.locator('html').getAttribute('data-board-incarnation'));
}

async function loadSession(page, url, theme, mode = '') {
  const events = url.replace(/^http/, 'ws') + '/events';
  const ready = page.waitForEvent('websocket', socket => socket.url().startsWith(events))
    .then(socket => socket.waitForEvent('framereceived'));
  await Promise.all([ready, page.goto(url + '?theme=' + theme + '&mode=' + mode)]);
  await page.locator('#grid:not([inert])').waitFor();
}

async function openSession(page, theme) {
  await loadSession(page, session, theme);
  if (!await page.locator('#bcol').isVisible()) await page.locator('[data-cv-right="board"]').click();
  await page.locator(toggle + ':not([hidden])').waitFor({state: 'attached'});
  await reveal(page);
  assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
  assert.equal(await page.locator(section + ' .tnote-toggle + .wb-topic-rubber-stamp + .wb-topic-hold:disabled + .wb-topic-close').count(), 1);
  assert.equal(await page.locator(toggle).isEnabled(), true, 'zero open asks');
  const closed = page.locator('section.topic.closed[data-topic="done"]');
  assert.equal(await closed.count(), 1);
  assert.equal(await closed.locator('.wb-topic-rubber-stamp').count(), 0);
}

// The compact session hides the board, so activate the same header buttons
// programmatically. Dismiss through real pointer input, including after scrolling.
async function badgeLayouts(page) {
  const renamed = 'Renamed composer layout with a very long title for narrow screens';
  const header = name => page.locator('section.topic[data-topic="' + name + '"] .wb-topic-rubber-stamp');
  const remove = name => page.locator(stagedSelector + ' [data-remove-action="' + name + '"]');
  const stage = name => header(name).evaluate(b => b.click());
  const draft = topics => page.waitForFunction(topics => {
    const d = JSON.parse(localStorage.getItem('ws.dashboard.draft.stampbrowser'));
    const actions = d?.stagedActions || [];
    return actions.length === topics.length && actions.every((a, i) => a.topic === topics[i] && a.on);
  }, topics);
  const jobs = Array.from({length: 8}, (_, i) => ({
    id: 'exec_layout_' + i, command: 'test-layout ' + i, tool: 'exec.shell', state: 'running',
    origin: 'user', started_at: Date.now() - 10000 - i,
  }));
  await page.route(layoutSession + '/exec/changes*', route => route.fulfill({json: {
    cursor: 'layout', reset: true, upserts: jobs, removed: [], can_control: true,
    self_running: jobs.length, total_running: jobs.length, descendant_running: 0, total_finished: 0,
  }}));

  for (const compact of [false, true]) {
    const mode = compact ? 'compact-badges' : 'badges';
    await page.setViewportSize({width: 1800, height: 1100});
    await loadSession(page, layoutSession, 'dark', mode);
    await page.locator(compact ? '#composer.ccomp-real .cc-real-ring' : '#composer .sb-ctx').waitFor();
    await page.locator(toggle + ':not([hidden])').waitFor({state: 'attached'});
    await page.evaluate(() => document.fonts.ready);
    // Idle agent and background badges normally stay mounted. Isolate the
    // stamps so another visible sibling cannot mask a missing visibility rule.
    const isolate = () => page.evaluate(() => {
      for (const el of document.querySelectorAll('.cbadges > .sbwrap > :not(#rsbadges):not(.xgroup)')) el.hidden = true;
    });
    await isolate();
    const row = page.locator('#composer > .cbadges');
    assert.equal(await row.isVisible(), false, mode);
    const layout = () => page.evaluate(() => ['#convo', '#composer', '#composer .crow', '#composer .sb-ctx'].map(s => {
      const r = document.querySelector(s).getBoundingClientRect();
      return [r.y, r.height];
    }));
    const empty = await layout();
    await stage('layout');
    await remove('layout').waitFor();
    assert.equal(await row.isVisible(), true, mode);
    assert.deepEqual(await layout(), empty, 'stamp alone moved chat or input in ' + mode);
    assert.equal(await page.locator('#cchips[hidden]:empty').count(), 1);
    if (compact) {
      const areas = await page.locator('#composer').evaluate(c => getComputedStyle(c).gridTemplateAreas);
      assert.match(areas, /row row/);
      assert.doesNotMatch(areas, /chips/);
    }

    const retained = await remove('layout').elementHandle();
    if (!compact) {
      await remove('layout').focus();
      await fixture(page, 'rename');
      await page.waitForFunction(renamed => {
        const d = JSON.parse(localStorage.getItem('ws.dashboard.draft.stampbrowser'));
        return d?.stagedActions?.[0]?.title === renamed;
      }, renamed);
      assert.ok(await retained.evaluate(b => b === document.activeElement), 'board rename lost dismiss focus');
    }
    assert.equal(await remove('layout').getAttribute('aria-label'), label('unstage') + ' · ' + renamed);
    await stage(topic);
    await stage('overflow');
    await draft(['layout', topic, 'overflow']);
    await fixture(page, 'busy');
    await page.locator('#ibadge').waitFor();
    await isolate();
    await page.setViewportSize({width: 400, height: 900});
    if (!compact && !await row.isVisible()) await page.locator('#conv-sys-group [data-tab-id="main"]').click();
    await page.locator('#ibadge').waitFor();
    const narrow = await layout();
    await fixture(page, 'execjobs');
    await page.locator('.xgroup:not(.fresh) :is(.xmore,.xagg):visible').waitFor();
    const g = await row.evaluate(row => {
      const box = el => el.getBoundingClientRect();
      const stamps = row.querySelector('#rsbadges'), first = stamps.firstElementChild;
      const name = first.querySelector('.rs-cap-topic'), stop = row.querySelector('#ibadge');
      const s = box(stop), x = box(row.querySelector('.xgroup')), r = box(stamps);
      const chat = document.querySelector('#convo'), live = chat.querySelector('.clive');
      const center = rect => rect.top + rect.height / 2;
      return {
        position: getComputedStyle(row).position,
        wrap: [stamps.parentElement, stamps].map(el => getComputedStyle(el).flexWrap),
        oneRow: [s, x, ...Array.from(stamps.children, box)].every(b => Math.abs(center(b) - center(r)) <= 1),
        // The existing seam floats over the empty bottom padding of .clive.
        clear: r.top >= box(chat).bottom - parseFloat(getComputedStyle(live).paddingBottom) &&
          r.bottom <= box(document.querySelector('#composer .sb-ctx')).top,
        stop: !stop.disabled && s.width > 0 && s.left >= 0 &&
          stop.contains(document.elementFromPoint(s.left + s.width / 2, center(s))),
        fit: s.right <= x.left && x.width > 0 && x.right <= r.left && r.right <= innerWidth &&
          r.width > 0 && stamps.scrollWidth > stamps.clientWidth,
        sizes: Array.from(stamps.querySelectorAll('[data-remove-action]'), b => [box(b).width, box(b).height]),
        clipped: name.clientWidth > 0 && name.scrollWidth > name.clientWidth && getComputedStyle(name).textOverflow === 'ellipsis',
        text: name.textContent, title: name.title,
      };
    });
    assert.deepEqual(g, {
      position: 'absolute', wrap: ['nowrap', 'nowrap'], oneRow: true, clear: true, stop: true, fit: true,
      sizes: [[16, 16], [16, 16], [16, 16]], clipped: true, text: renamed, title: renamed,
    }, mode + ' narrow ' + JSON.stringify(g));
    assert.deepEqual(await layout(), narrow, 'exec folding moved chat or input');
    await remove(topic).click();
    await draft(['layout', 'overflow']);
    assert.equal(await header(topic).getAttribute('data-stamp-pending'), null);
    for (const name of ['layout', 'overflow']) assert.equal(await header(name).getAttribute('data-stamp-pending'), 'staged-on');
    assert.ok(await retained.evaluate(b => b.isConnected), 'unrelated dismissal replaced a keyed button');
    await retained.dispose();
    await remove('overflow').click();
    await remove('layout').click();
    await draft([]);
    assert.equal(await page.locator('#rsbadges[hidden]:empty').count(), 1);
    assert.deepEqual(await layout(), narrow, 'dismiss moved chat or input');
    await fixture(page, 'idle');
  }
}

async function exercise(page, theme, capture, touch) {
  const token = await page.locator('html').getAttribute('data-board-incarnation');
  const action = on => ({kind: 'topic_rubber_stamp', topic, on});
  let writes = (await fixture(page, 'state')).transactions;
  async function check(on, held = 0, pending = false) {
    assert.deepEqual(await fixture(page, 'state'), {on, held, transactions: writes, pending});
  }
  async function click(on) {
    if (touch) {
      if (on && !await page.locator(toggle).getAttribute('data-stamp-pending')) await reveal(page);
      else await resting(page);
      await page.locator(toggle).tap();
    } else {
      await reveal(page);
      await page.locator(toggle).click();
    }
    assert.deepEqual(await page.evaluate(() => window.stampEvents.splice(0)),
      [{rid: 'stampbrowser', incarnation: token, topic, title, on}]);
  }
  async function send(on, reject = false) {
    if (reject) {
      // A definite HTTP failure restores the draft. An ambiguous disconnect
      // intentionally goes to the dashboard's separate recovery queue.
      await page.route(session + '/message', route => route.fulfill({status: 503, body: 'offline'}), {times: 1});
    }
    const [res] = await Promise.all([page.waitForResponse(session + '/message'), page.locator('#csend').click()]);
    const body = res.request().postDataJSON();
    assert.equal(body.text, '');
    assert.equal(body.boardIncarnation, token);
    assert.deepEqual(body.stagedActions, [action(on)]);
    assert.equal(res.status(), reject ? 503 : 200);
    if (reject) {
      await pose(page, !on, 'staged-on');
      await check(!on);
      return;
    }
    const {id} = await res.json();
    const held = on ? 'held-on' : 'held-off';
    await pose(page, !on, held); // acknowledged bubble before the stream echoes it
    await fixture(page, 'publish');
    await pose(page, !on, held); // server-rendered HeldView
    await check(!on, 1);
    return id;
  }
  async function deliver(id, on, fail = false) {
    assert.equal(await fixture(page, 'claim'), id);
    await check(!on);
    await pose(page, !on, on ? 'held-on' : 'held-off');
    const previous = await page.locator(toggle).elementHandle();
    const patch = await fixture(page, fail ? 'fail' : 'accept');
    writes++;
    if (!fail) {
      assert.equal(patch.event, 'board-topics');
      assert(await previous.evaluate(b => b.isConnected), 'stamp echo retained the live header');
    }
    await previous.dispose();
    await check(fail ? !on : on, 0, fail && !on);
    await pose(page, fail ? !on : on);
    if (fail) {
      const row = page.locator('.sentdata [data-stamp-failure="' + id + '"]');
      assert.equal(await row.getAttribute('data-stamp-reason'), 'store');
      assert.equal(await row.evaluate(el => el.hasAttribute('data-stamp-retry')), !on);
      await notice(on ? 'failed' : 'retry');
    }
  }
  async function notice(key) {
    await page.waitForFunction(text => window.stampNotices.some(s => s.includes(text)), label(key));
  }
  if (touch) {
    assert(await page.evaluate(() => matchMedia('(hover: none)').matches));
    await click(true);
    await pose(page, false, 'staged-on');
    await click(true);
    await pose(page, false);
    await check(false);
    await click(true);
    const id = await send(true);
    await click(true);
    await notice('held');
    await check(false, 1);
    await deliver(id, true);
    await click(false);
    await pose(page, true, 'staged-off');
    await check(true);
    await click(false);
    await pose(page, true);
    await check(true);
    await click(false);
    await deliver(await send(false), false);
    console.log('touch: staged cancel, held notice and committed tap passed');
    return;
  }
  console.log(theme, 'idle stage, remove, recover, reject and deliver');
  await pose(page, false);
  await check(false);
  await click(true);
  await pose(page, false, 'staged-on');
  await click(true);
  await pose(page, false);
  await check(false);
  await click(true);
  await page.locator(stagedSelector + ' [data-remove-action]').click();
  await pose(page, false);
  await check(false);
  await click(true);
  await page.waitForFunction(({topic, title, token}) => {
    const d = JSON.parse(localStorage.getItem('ws.dashboard.draft.stampbrowser'));
    const a = d?.stagedActions?.[0];
    return d?.boardIncarnation === token && a?.topic === topic && a.title === title && a.on === true;
  }, {topic, title, token});
  await openSession(page, theme);
  await pose(page, false, 'staged-on');
  await send(true, true);
  await deliver(await send(true), true);
  await click(false);
  await deliver(await send(false), false);

  console.log(theme, 'busy hold, refuse duplicate, cancel, restore and accept ON/OFF');
  await fixture(page, 'busy');
  await capture('off');
  await click(true);
  await pose(page, false, 'staged-on');
  await capture('staged-on');
  const cancelled = await send(true);
  await capture('held-on');
  await click(true);
  await notice('held');
  await pose(page, false, 'held-on');
  await check(false, 1);
  const [response] = await Promise.all([page.waitForResponse(session + '/cancel'),
    page.locator('#r-convlive [data-cancel="' + cancelled + '"]').click()]);
  assert.equal(response.status(), 200);
  assert.deepEqual((await response.json()).stagedActions, [{...action(true), incarnation: token}]);
  await fixture(page, 'publish');
  await pose(page, false, 'staged-on');
  await check(false);
  await deliver(await send(true), true);
  await shift(page);
  await capture('committed-on');
  await click(false);
  await pose(page, true, 'staged-off');
  await capture('staged-off');
  const off = await send(false);
  await capture('held-off');
  await deliver(off, false);
  await fixture(page, 'idle');

  if (theme === 'light') {
    console.log('failed ON, retryable OFF, repeated failure snapshots');
    await click(true);
    await deliver(await send(true), true, true);
    await click(true);
    await deliver(await send(true), true);
    await click(false);
    await deliver(await send(false), false, true);
    await fixture(page, 'retry');
    writes++;
    await check(false);
    await pose(page, false);
    await fixture(page, 'history');
    await notice('unconfirmed');
    await notice('superseded');
    await fixture(page, 'busy');
    for (const key of ['held', 'failed', 'retry', 'unconfirmed', 'superseded']) {
      const messages = await page.evaluate(text => window.stampNotices.filter(s => s.includes(text)), label(key));
      assert.equal(messages.length, 1, key + ' toast count');
    }
  }
}

// Optional evidence only. Use the v3 sandbox controls with its default glyph,
// family and capsule layout. Production and reference are never restyled.
async function comparison(context, page, theme) {
  if (!artifacts) return async () => {};
  fs.mkdirSync(artifacts, {recursive: true});
  let mock;
  if (reference) {
    assert.ok(path.isAbsolute(reference));
    mock = await context.newPage();
    await mock.goto(pathToFileURL(reference).href);
    if (theme === 'light') await mock.locator('#theme-toggle').click();
    await mock.locator('[data-set-busy="1"]').click();
  }
  const rows = [];
  async function crop(header, cap) {
    const images = [];
    for (const part of [header, cap].filter(Boolean)) {
      const png = await part.screenshot({animations: 'disabled'});
      images.push('<img src="data:image/png;base64,' + png.toString('base64') + '">');
    }
    return '<td>' + images.join('') + '</td>';
  }
  return async state => {
    const held = state.startsWith('held-'), staged = state.startsWith('staged-');
    await reveal(page);
    let row = '<tr><th>' + state + '</th>';
    row += await crop(page.locator(section + ' .tbar'),
      (held || staged) && page.locator(held ? '#r-convlive .held .rs-cap' : stagedSelector));
    if (mock) {
      const card = mock.locator('[data-topic-card="' + topic + '"]');
      if (staged) await card.locator('[data-toggle-stamp]').click();
      if (held) await mock.locator('#sb-send').click();
      if (state === 'committed-on') await mock.locator('[data-drain-held]').click();
      await card.locator('[data-rs-state="' + state + '"]').waitFor();
      await card.locator('.tname').hover();
      row += await crop(card.locator('.tbar'),
        (held || staged) && mock.locator(held ? '#sb-stream .held .rs-cap' : '#sb-cchips .rs-cap'));
    }
    rows.push(row + '</tr>');
    if (state !== 'held-off') return;
    const sheet = await context.newPage();
    await sheet.setContent('<style>body{font:14px system-ui;color-scheme:' + theme +
      ';background:Canvas;color:CanvasText}table{border-spacing:12px}img{display:block;margin:6px 0}td,th{vertical-align:top;text-align:left}</style>' +
      '<table><tr><th>' + theme + '</th><th>Dashboard</th>' + (mock ? '<th>v3</th>' : '') + '</tr>' + rows.join('') + '</table>');
    await sheet.locator('table').screenshot({path: path.join(artifacts, theme + '.png')});
    await sheet.close();
    if (mock) await mock.close();
  };
}

(async () => {
  const args = ['--disable-background-networking', '--no-proxy-server'];
  if (gpu) args.push('--enable-gpu', '--use-gl=angle', '--use-angle=gl-egl', '--ignore-gpu-blocklist', '--disable-software-rasterizer');
  const browser = await chromium.launch({headless: true, args});
  const errors = [];
  let page;
  try {
    for (const [theme, touch] of [['dark', true], ['dark', false], ['light', false]]) {
      const context = await browser.newContext({locale: 'ko-KR', hasTouch: touch, colorScheme: theme, reducedMotion: 'reduce', viewport: {width: 1800, height: 1100}});
      applyDefaultTimeouts(context);
      await context.route('**/*', route => {
        const url = route.request().url();
        const local = url.startsWith(origin + '/') || url.startsWith(layoutOrigin + '/');
        return local || (reference && url.startsWith('file:')) ? route.continue() : route.abort();
      });
      page = await context.newPage();
      page.on('pageerror', e => { errors.push(e.message); console.error(e.message); });
      if (gpu) {
        const renderer = await page.evaluate(() => {
          const gl = document.createElement('canvas').getContext('webgl');
          const info = gl?.getExtension('WEBGL_debug_renderer_info');
          return info ? gl.getParameter(info.UNMASKED_RENDERER_WEBGL) : 'no unmasked renderer';
        });
        console.log(theme, renderer);
        assert.match(renderer, /NVIDIA/);
      }
      await page.addInitScript(() => {
        window.stampEvents = [];
        document.addEventListener('wb-topic-rubber-stamp', e => window.stampEvents.push(e.detail));
        window.stampNotices = [];
        new MutationObserver(records => {
          for (const record of records) for (const node of record.addedNodes) {
            if (node.matches?.('.wstoast.warn')) window.stampNotices.push(node.querySelector('.wst-body').textContent);
          }
        }).observe(document, {childList: true, subtree: true});
      });
      if (theme === 'dark' && !touch) {
        for (const mode of ['compact', 'saved']) {
          await page.goto(session + '?theme=dark&mode=' + mode);
          await page.waitForFunction(() => window.wbPill && document.querySelector('#r-board'));
          assert.equal(await page.locator('#composer').count(), 0);
          assert.equal(await page.locator(toggle + '[hidden]').count(), 1, mode);
        }
      }
      await openSession(page, theme);
      await exercise(page, theme, touch ? null : await comparison(context, page, theme), touch);
      if (theme === 'dark' && !touch) await badgeLayouts(page);
      assert.deepEqual(errors, []);
      await context.close();
    }
  } catch (err) {
    if (page && !page.isClosed()) {
      console.error(await page.evaluate(() => ({
        mode: document.documentElement.dataset.mode,
        buttons: [...document.querySelectorAll('.wb-topic-rubber-stamp')].map(b => b.outerHTML),
        chips: document.querySelector('#cchips')?.innerText,
        badges: document.querySelector('.cbadges')?.innerText,
        live: document.querySelector('#r-convlive')?.innerText,
        notices: window.stampNotices,
      })));
    }
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
