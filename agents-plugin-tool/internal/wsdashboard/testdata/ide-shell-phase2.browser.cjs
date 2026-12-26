// Run by TestIdeShellPhase2Browser with real Go-served pages.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const updates = require('./updates-browser-fakes.cjs');

const [base, wtRoute, shots, mockup] = process.argv.slice(2);

function shot(page, name, opts) {
  if (!shots) return Promise.resolve();
  fs.mkdirSync(shots, { recursive: true });
  return page.screenshot(Object.assign({ path: path.join(shots, name + '.png') }, opts || {}));
}

function makeUsagePayload(activeCodex) {
  const at = Date.now();
  return {
    warnPercent: 80,
    critPercent: 95,
    entries: [
      {
        harness: 'claude',
        source: 'fixture',
        asOf: at,
        windows: [
          { kind: 'five_hour', percent: 24, asOf: at, resetsAt: at + 3 * 3600000 },
          { kind: 'seven_day', percent: 58, asOf: at, resetsAt: at + 4 * 86400000 }
        ]
      },
      {
        harness: 'codex',
        source: 'fixture',
        asOf: at,
        windows: [
          { kind: 'seven_day', percent: activeCodex === 'work' ? 41 : 18, asOf: at, resetsAt: at + 5 * 86400000 }
        ]
      }
    ],
    accounts: {
      codex: {
        active: activeCodex,
        slots: [
          { name: 'personal', label: 'personal@example.com', active: activeCodex === 'personal' },
          { name: 'work', label: 'work@example.com', active: activeCodex === 'work' }
        ]
      },
      claude: {
        active: 'primary',
        slots: [
          { name: 'primary', label: 'claude@example.com', active: true }
        ]
      }
    }
  };
}

// Four providers with burn rates: the widest handle the footer shows in
// ordinary use (Claude 7d, Codex 7d, Antigravity 5h + 7d, OpenRouter balance).
function makeProvidersPayload() {
  const at = Date.now(), H = 3600000, D = 86400000;
  const week = (percent, restDays, dailyBurnPct) => ({
    kind: 'seven_day', percent, asOf: at, resetsAt: at + restDays * D, dailyBurnPct, dailyBurnWindowMs: 6 * H
  });
  const entry = (harness, windows, extra) => Object.assign({ harness, source: 'fixture', asOf: at, windows }, extra);
  return {
    warnPercent: 80,
    critPercent: 95,
    entries: [
      entry('claude', [week(46, 0.56, 56)]),
      entry('codex', [week(30, 5, 20)]),
      entry('agy', [
        { kind: 'five_hour', percent: 63, asOf: at, resetsAt: at + 3 * H, hourlyBurnPct: 14, hourlyBurnWindowMs: H },
        week(41, 3.4, 9)
      ], { group: 'gemini', label: 'Gemini Models' }),
      entry('openrouter', [], { openrouter: { balance: 4.12 } })
    ]
  };
}

// The same handle with every window at 100%, the widest percentages.
function makeSpentPayload() {
  const payload = makeProvidersPayload();
  for (const entry of payload.entries) for (const w of entry.windows) w.percent = 100;
  return payload;
}

// Keyed OpenRouter slots, one with a balance and one with a status, beside two
// Antigravity groups: the bar labels both kinds of group.
function makeSlotsPayload() {
  const payload = makeProvidersPayload(), at = Date.now();
  payload.entries = payload.entries.filter(entry => entry.harness !== 'openrouter').concat({
    harness: 'agy', group: 'claude_gpt', label: 'Claude and GPT Models', source: 'fixture', asOf: at,
    windows: [{ kind: 'seven_day', percent: 12, asOf: at, resetsAt: at + 5 * 86400000 }]
  });
  payload.openRouterSlots = [
    { id: 'shared', shared: true, piSlots: ['default'], entry: { harness: 'openrouter', openrouter: { balance: 4.12 } } },
    { id: 'team', piSlots: ['team'], activePiSlot: 'team', entry: { harness: 'openrouter', status: 'key rejected' } }
  ];
  return payload;
}

// A page context on the fixture daemon with canned usage and lock readings.
// api.usage() is the /rail/usage payload; api.select(body) answers an account switch.
async function fixtureContext(browser, theme, options, api) {
  const context = await browser.newContext(Object.assign({ colorScheme: theme }, options));
  // The dashboard's saved choice is cookie-driven; OS colorScheme
  // does not select the served light theme.
  await context.addCookies([{name: 'ws_dashboard_theme', value: theme, url: base}]);
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
  });
  await context.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== base) return route.abort();
    if (url.pathname === '/rail/usage') return route.fulfill({ json: api.usage() });
    // The locks capsule prints live host load; pin it so its width does not follow the test machine.
    if (url.pathname === '/api/locks/metrics') {
      return route.fulfill({ json: { collected_at: new Date().toISOString(), scope: 'pill', local: { status: 'ok', cpu_pct: 42, mem_used_bytes: 18.2 * 1024 ** 3, mem_total_bytes: 32 * 1024 ** 3, mem_pct: 57, disk_read_bps: 0, disk_write_bps: 0 } } });
    }
    if (api.select && url.pathname === '/api/accounts/select' && route.request().method() === 'POST') {
      return route.fulfill({ json: api.select(route.request().postDataJSON()) });
    }
    return route.continue();
  });
  return context;
}

// Wait until the bottom bar's stage classes and boxes hold still for several
// animation frames: botWatch applies a stage one frame after its observer fires.
async function settleBar(page, width) {
  await page.evaluate(() => { window.__barSettle = { key: '', same: 0 }; });
  await page.waitForFunction(w => {
    if (window.innerWidth !== w) return false;
    const bar = document.getElementById('shell-bottom');
    const boxes = [bar, ...bar.querySelectorAll('#slot-bot-left, #slot-bot-center, #slot-bot-right, #slot-bot-right > *, .bot-usage-room')];
    const key = bar.className + '|' + boxes.map(el => {
      const r = el.getBoundingClientRect();
      return [r.left, r.width].join(',');
    }).join('|');
    const s = window.__barSettle;
    s.same = key === s.key ? s.same + 1 : 0;
    s.key = key;
    return s.same >= 5;
  }, width);
}

// Settle, then measure the bar: the usage handle's budget is what the live left
// cell and the handle's right-cell siblings leave of the bar, with every left label
// shown (budget) and with all of them folded to icons (budgetIcon). Stages: 0 full,
// 1 .bu-compact, 2 .bu-icons, 3 .bu-percent, 4 .bu, 5 .bu-nokbd. Beside an alert that
// caps the right cell the handle reaches 3 and 4 without the folded labels of stage 2.
async function measureBar(page, width) {
  await settleBar(page, width);
  return page.evaluate(() => {
    const bar = document.getElementById('shell-bottom'), cs = getComputedStyle(bar), b = bar.getBoundingClientRect();
    const left = document.getElementById('slot-bot-left'), right = document.getElementById('slot-bot-right');
    const center = document.getElementById('slot-bot-center').getBoundingClientRect(), alert = document.getElementById('talert');
    const toggle = right.querySelector('.usage-toggle'), ts = getComputedStyle(toggle);
    const shown = el => el.getBoundingClientRect().width > 0;
    const l = left.getBoundingClientRect(), r = right.getBoundingClientRect(), t = toggle.getBoundingClientRect();
    const gap = parseFloat(getComputedStyle(right).columnGap);
    const siblings = [...right.children].filter(el => el !== toggle && shown(el));
    const siblingW = siblings.reduce((sum, el) => sum + el.getBoundingClientRect().width + gap, 0);
    const available = b.right - parseFloat(cs.paddingRight) - l.right - 2 * parseFloat(cs.columnGap);
    const inner = b.width - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight) - 2 * parseFloat(cs.columnGap);
    const compact = bar.classList.contains('bu-compact'), folded = bar.classList.contains('bu-icons');
    const swapped = bar.classList.contains('bu-percent'), mini = bar.classList.contains('bu'), keyless = bar.classList.contains('bu-nokbd');
    // The labels and the hidden text keep their own widths, so what a stage gives back is measurable in every stage.
    // A labelled button is its parts with 4px between them and 6px at each end. As an icon it is 22px wide,
    // but Memo keeps its count beside the icon, with 5px at each end.
    const buttons = [...left.querySelectorAll('.bot-btn')].filter(el => shown(el) && el.querySelector('.bot-lbl')).map(el => {
      const parts = [...el.children].map(part => [part, part.getBoundingClientRect().width]).filter(([, w]) => w > 0);
      const row = (list, pad) => 2 * pad + list.reduce((sum, [, w]) => sum + w, 0) + 4 * (list.length - 1);
      const label = el.querySelector('.bot-lbl'), gone = getComputedStyle(label).display === 'none';
      const icon = el.classList.contains('memo-count') ? row(parts.filter(([part]) => part !== label), 5) : 22;
      return { id: el.id || el.className, w: el.getBoundingClientRect().width, natural: gone ? icon : row(parts, 6), icon, gone,
        labelShown: !gone && getComputedStyle(label).visibility === 'visible', named: !!el.title && !!el.getAttribute('aria-label') };
    });
    const labelFree = buttons.reduce((sum, el) => sum + el.natural - el.icon, 0);
    const leftNatural = l.width + buttons.reduce((sum, el) => sum + el.natural - el.w, 0), leftIcons = leftNatural - labelFree;
    const texts = [...toggle.querySelectorAll('.usage-column, .usage-harness[data-or-key] > .usage-group-label')];
    const textW = texts.reduce((sum, el) => sum + el.getBoundingClientRect().width + 4, 0);
    const meters = toggle.querySelectorAll('.qm').length;
    const shrink = textW + meters * (parseFloat(ts.getPropertyValue('--qm-w')) - parseFloat(ts.getPropertyValue('--qm-w-compact')));
    const pcts = [...toggle.querySelectorAll('.usage-pct')];
    const swapFree = pcts.reduce((sum, el) => sum + parseFloat(ts.getPropertyValue('--qm-w-compact')) - el.getBoundingClientRect().width, 0);
    const visible = el => getComputedStyle(el).visibility === 'visible';
    // Under .bu the label parts keep their last widths, so the handle is still measurable.
    const labels = [...toggle.children].filter(el => !el.classList.contains('usage-mini')).map(el => el.getBoundingClientRect().width);
    const pill = mini ? labels.reduce((sum, w) => sum + w, 0) + 4 * (labels.length - 1) + 14 : t.width;
    const natural = pill + (compact ? shrink : 0) + (swapped ? swapFree : 0), compactW = natural - shrink, percentW = compactW - swapFree;
    return {
      stage: keyless ? 5 : mini ? 4 : swapped ? 3 : folded ? 2 : compact ? 1 : 0, meters, textW, shrink, swapFree, natural, compactW, percentW, labels, toggleW: t.width,
      leftW: l.width, leftNatural, leftIcons, buttons, labelFree, floor: buttons.some(el => el.gone), vw: window.innerWidth,
      textShown: texts.some(el => getComputedStyle(el).visibility === 'visible'),
      available, inner, roomW: bar.querySelector('.bot-usage-room').getBoundingClientRect().width,
      siblings: siblings.map(el => (el.id || el.className) + ':' + el.getBoundingClientRect().width), siblingW,
      budget: inner - leftNatural - siblingW, budgetIcon: inner - leftIcons - siblingW,
      // From 1100px a visible alert is centred between two equal side cells.
      alertW: !alert.hidden && window.innerWidth >= 1100 ? center.width : 0,
      barsShown: [...toggle.querySelectorAll('.qm')].filter(visible).length, pctsShown: pcts.filter(visible).length,
      meterW: [...toggle.querySelectorAll('.qm')].map(el => el.getBoundingClientRect().width),
      leftRight: l.right, centerRight: center.right, rightLeft: r.left, rightRight: r.right, toggleLeft: t.left, toggleRight: t.right,
      leftClipped: left.scrollWidth > left.clientWidth + 1,
      overflow: document.documentElement.scrollWidth - window.innerWidth
    };
  });
}

// The stage these widths ask for, and whether the left labels show. folded: the labels
// were icons just before, and return only with 16px to spare.
function expectedBar(m, folded) {
  const spare = folded ? 16 : 0, cap = m.alertW ? (m.inner - m.alertW) / 2 : Infinity;
  // The handle's room beside a left cell of width w. 0.5px is the layout's own rounding.
  const room = w => (m.alertW ? Math.min(cap, 2 * cap - w) : m.inner - w) - m.siblingW + 0.5;
  const labels = room(m.leftNatural), icons = room(m.leftIcons);
  let stage = [m.natural <= labels, m.compactW <= labels, m.compactW <= icons, m.percentW <= icons, 24 <= icons, true].indexOf(true);
  if (stage < 2 && (m.floor || m.compactW + spare > labels)) stage = 2;
  // An alert's cap too narrow for the compact handle: folding the labels cannot help it.
  const handle = [m.natural, m.compactW, m.compactW, m.percentW, 24, 24][stage];
  const capped = !m.floor && m.compactW > cap - m.siblingW + 0.5 + spare && handle + spare <= labels;
  return { stage, labels: stage < 2 || capped };
}

function assertBarFits(label, m) {
  const detail = `${label}: ${JSON.stringify(m)}`;
  assert.ok(m.overflow <= 0, `0px horizontal overflow; ${detail}`);
  assert.equal(m.floor, m.vw <= 600, `CSS alone removes the labels at 600px and below only; ${detail}`);
  assert.equal(m.leftClipped, false, `bot-left is not clipped; ${detail}`);
  assert.ok(m.leftRight <= m.toggleLeft + 0.5, `bot-left does not collide with the usage handle; ${detail}`);
  assert.ok(m.toggleLeft >= m.rightLeft - 0.5 && m.toggleRight <= m.rightRight + 0.5, `usage handle stays inside the right cell; ${detail}`);
}

// The bar shows the stage its measured widths ask for, and each stage hides only its
// own parts: the left labels fold together once the compact handle does not fit beside
// them. before is the measurement the bar came from; without one the labels may have
// been in either state while the page loaded, which matters only inside the 16px margin.
function assertStageOrder(label, m, before) {
  const detail = `${label}: ${JSON.stringify(m)}`;
  const labels = m.buttons.map(el => el.labelShown), shows = labels[0];
  assert.ok(m.buttons.length >= 5 && labels.every(v => v === shows), `the left labels show or fold together; ${detail}`);
  const wanted = (before ? [!before.buttons[0].labelShown] : [false, true]).map(folded => expectedBar(m, folded));
  assert.ok(wanted.some(want => want.stage === m.stage && want.labels === shows), `the stage the measured widths ask for, ${JSON.stringify(wanted)}; ${detail}`);
  for (const el of m.buttons) {
    assert.ok(Math.abs(el.w - (shows ? el.natural : el.icon)) <= 0.5, `${el.id} has its ${shows ? 'labelled' : 'icon'} width; ${detail}`);
    assert.ok(el.named, `${el.id} keeps its title and accessible name; ${detail}`);
  }
  assert.equal(m.barsShown, m.stage < 3 ? m.meters : 0, `meters show until the percentages replace them; ${detail}`);
  assert.equal(m.pctsShown, m.stage === 3 ? m.meters : 0, `percentages show only in their own stage; ${detail}`);
  if (m.textW) assert.equal(m.textShown, m.stage < 1, `non-quota text hides with the compact handle; ${detail}`);
}

// Vertical extent of every meter part, in px from the bar's top edge.
function meterStacks(page) {
  return page.evaluate(() => {
    const top = document.getElementById('shell-bottom').getBoundingClientRect().top;
    return [...document.querySelectorAll('#slot-bot-right .usage-meter')].map(meter => {
      const y = sel => { const r = meter.querySelector(sel).getBoundingClientRect(); return [r.top - top, r.bottom - top]; };
      return { pace: y('.qm-tri'), bar: y('.qm-track'), burn: y('.qm-burn'), safe: y('.qm-up') };
    });
  });
}

// Contrast of the window tags and percentage levels on the current button surface.
function levelContrast(page) {
  return page.evaluate(() => {
    const toggle = document.querySelector('#slot-bot-right .usage-toggle'), pct = toggle.querySelector('.usage-pct'), was = pct.className;
    const ctx = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
    const paint = colors => {
      ctx.clearRect(0, 0, 1, 1);
      for (const color of colors) { ctx.fillStyle = color; ctx.fillRect(0, 0, 1, 1); }
      return [...ctx.getImageData(0, 0, 1, 1).data].slice(0, 3);
    };
    const lum = rgb => rgb.map(v => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; })
      .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
    const back = [];
    for (let el = toggle; el; el = el.parentElement) back.unshift(getComputedStyle(el).backgroundColor);
    const bg = lum(paint(back));
    const contrast = fg => (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
    const tags = [...toggle.querySelectorAll('.usage-wtag')].map(tag => {
      const css = getComputedStyle(tag);
      return { text: tag.textContent, visible: css.visibility === 'visible' && tag.offsetWidth > 0,
        ratio: contrast(lum(paint([...back, css.color]))) };
    });
    const out = { ratios: {}, colours: {}, tags, hovered: toggle.matches(':hover'),
      theme: document.documentElement.dataset.theme === 'light' ? 'light' : 'dark' };
    for (const level of ['', 'under', 'over', 'none']) {
      pct.className = 'usage-pct ' + level;
      const colour = paint([...back, getComputedStyle(pct).color]), fg = lum(colour);
      out.colours[level || 'neutral'] = colour.join();
      out.ratios[level || 'neutral'] = contrast(fg);
    }
    pct.className = was;
    return out;
  });
}

// Without meters and balance text, the titles and accessible names still say the level and the value.
async function assertPercentNames(page, label) {
  const names = await page.evaluate(() => {
    const read = el => ({ title: el.title, aria: el.getAttribute('aria-label'), shown: getComputedStyle(el).visibility === 'visible', pct: (el.querySelector('.usage-pct') || {}).textContent });
    return {
      meters: [...document.querySelectorAll('#slot-bot-right .usage-meter')].map(read),
      mark: read(document.querySelector('#slot-bot-right .usage-mark[aria-label]')),
      silent: [...document.querySelectorAll('#slot-bot-right .usage-pct')].every(el => el.getAttribute('aria-hidden') === 'true')
    };
  });
  for (const meter of names.meters) {
    assert.ok(meter.shown && meter.title === meter.aria && meter.title.includes(': ' + meter.pct + ';'), `${label}: meter name (${JSON.stringify(meter)})`);
    assert.ok(/\d%\/[dh]/.test(meter.title), `${label}: burn against the sustainable rate in words (${JSON.stringify(meter)})`);
  }
  assert.ok(names.mark.shown && names.mark.title === names.mark.aria && names.mark.title.includes('$4.12'), `${label}: the mark carries the balance (${JSON.stringify(names.mark)})`);
  assert.ok(names.silent, `${label}: percentages are not announced a second time`);
}

// Narrow the page until the folded bar has room for the percentages but not for the
// meters. The locks capsule drops readings by the bar's width, so measure again each time.
async function narrowToPercent(page, label, m) {
  let width = 1100;
  for (let i = 0; i < 5 && m.stage !== 3; i++) {
    const before = m;
    width -= Math.round(m.budgetIcon - (m.compactW + m.percentW) / 2);
    await page.setViewportSize({ width, height: 800 });
    m = await measureBar(page, width);
    assertStageOrder(`${label}, ${width}px`, m, before);
    assertBarFits(`${label}, ${width}px`, m);
  }
  assert.equal(m.stage, 3, `${label}: percentages at ${width}px (${JSON.stringify(m)})`);
  return m;
}

// The four-provider bar at 1100px per locale. Longer left labels fold where the compact
// handle does not fit beside them, so only the order is fixed.
async function checkLocales(browser) {
  for (const theme of ['dark', 'light']) {
    for (const [locale, variant] of [['en-US', ''], ['ko-KR', ''], ['de-DE', ''], ['en-US', 'count'], ['en-US', 'spent'], ['ko-KR', 'spent'], ['de-DE', 'spent']]) {
      const counted = variant === 'count', payload = variant === 'spent' ? makeSpentPayload : makeProvidersPayload;
      const lang = locale.slice(0, 2), label = `1100px ${lang}${variant ? ' ' + variant : ''}`;
      const context = await fixtureContext(browser, theme, { viewport: { width: 1100, height: 800 }, locale, deviceScaleFactor: 2 }, { usage: payload });
      if (counted) await updates.fakeUpdatesApi(context, () => updates.samplePayload(Date.now()));
      const page = await context.newPage();
      await page.goto(base + '/s/sess00');
      assert.equal(await page.evaluate(() => document.documentElement.lang), lang, `${label}: page language`);
      await page.waitForFunction(() => document.querySelectorAll('#slot-bot-right .usage-meter').length === 4);
      await page.locator('#locks-trigger .lk-tele').waitFor({ state: 'visible' });
      await page.waitForFunction(want => {
        const button = document.getElementById('upbtn'), count = document.getElementById('upcnt');
        return !button.hidden && count.hidden !== want;
      }, counted);
      const m = await measureBar(page, 1100);
      if (theme === 'dark') console.log(`${label}:`, JSON.stringify(m));
      assertStageOrder(label, m);
      assertBarFits(label, m);
      // Folding every label frees far more than the compact handle lacks at this width.
      assert.ok(m.stage <= 2, `${label}: the four-provider handle keeps its meters (${JSON.stringify(m)})`);
      if (counted) {
        assert.equal(m.stage, 2, `${label}: the count takes the room of the labels (${JSON.stringify(m)})`);
        const dot = await page.evaluate(() => {
          const u = document.getElementById('upbtn').getBoundingClientRect(), count = document.getElementById('upcnt');
          const c = count.getBoundingClientRect(), s = getComputedStyle(count, '::after');
          return [s.visibility, s.width, Math.round(u.right - c.right), Math.round(c.top - u.top)];
        });
        assert.deepEqual(dot, ['visible', '5px', 3, 3], `${label}: the count shows as the corner dot`);
      }
      await shot(page, `footer-1100-${lang}-${theme}${variant ? '-' + variant : ''}`, { clip: { x: 0, y: 774, width: 1100, height: 26 } });
      if (lang === 'de' || variant === 'spent') {
        await narrowToPercent(page, label, m);
        await assertPercentNames(page, label);
      }
      if (lang === 'de' && !variant) {
        // The percentages carry the level colour as text, at rest and hovered.
        const toggle = page.locator('#slot-bot-right .usage-toggle');
        const rest = await levelContrast(page), plain = await toggle.evaluate(el => getComputedStyle(el).backgroundColor);
        await toggle.hover();
        await page.waitForFunction(was => getComputedStyle(document.querySelector('#slot-bot-right .usage-toggle')).backgroundColor !== was, plain);
        const hover = await levelContrast(page);
        console.log(`footer contrast, ${theme}:`, JSON.stringify({ rest, hover }));
        for (const [state, sample] of Object.entries({ rest, hover })) {
          const { ratios, colours, tags } = sample;
          assert.equal(sample.theme, theme);
          assert.equal(sample.hovered, state === 'hover');
          assert.equal(tags.length, m.meters, `${theme}/${state}: one tag per meter`);
          for (const tag of tags) assert.ok(tag.visible && tag.ratio >= 4.5, `${theme}/${state}: window tag ${JSON.stringify(tag)}`);
          for (const [level, ratio] of Object.entries(ratios)) assert.ok(ratio >= 4.5, `${theme}/${state}: ${level} percentage contrast ${ratio}`);
          assert.equal(new Set([colours.over, colours.under, colours.neutral]).size, 3, `${theme}/${state}: each level has its own colour (${JSON.stringify(colours)})`);
        }
      }
      await context.close();
    }
  }
}

function assertInViewportUpward(label, pop, anchor, vw, vh) {
  assert.ok(pop && anchor, `${label}: missing popover or anchor box`);
  assert.ok(pop.y >= 7, `${label}: popover top ${pop.y} clipped above viewport`);
  assert.ok(pop.x >= 7, `${label}: popover left ${pop.x} clipped off left edge`);
  assert.ok(pop.x + pop.width <= vw - 7, `${label}: popover right ${pop.x + pop.width} clipped past ${vw}`);
  assert.ok(pop.y + pop.height <= anchor.y + 1, `${label}: popover bottom ${pop.y + pop.height} must sit above anchor top ${anchor.y}`);
  assert.ok(pop.y + pop.height <= vh - 26 + 1, `${label}: popover bottom ${pop.y + pop.height} must clear 26px bar`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const summary = [];
  try {
    if (mockup && shots) {
      for (const theme of ['dark', 'light']) {
        const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: theme });
        const mp = await ctx.newPage();
        await mp.goto(pathToFileURL(mockup).href);
        await mp.evaluate(t => {
          document.documentElement.dataset.theme = t;
          const btn = document.querySelector(`[data-theme-pick="${t}"]`);
          if (btn) btn.click();
        }, theme);
        await mp.waitForTimeout(150);
        await shot(mp, `reference-mockup-${theme}-1440`);
        await ctx.close();
      }
    }

    await checkLocales(browser);

    for (const theme of ['dark', 'light']) {
      let activeCodex = 'personal';
      let switchPosts = [];
      let usageFetches = 0;
      let usagePayload = () => makeUsagePayload(activeCodex);

      const context = await fixtureContext(browser, theme, { viewport: { width: 1920, height: 1080 } }, {
        usage() { usageFetches++; return usagePayload(); },
        select(body) {
          switchPosts.push(body);
          if (body && body.harness === 'codex' && body.slot) activeCodex = body.slot;
          return { ok: true, active: activeCodex, action: 'switched' };
        }
      });

      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));

      await page.goto(base + '/s/sess00');
      await page.frameLocator('.sframe.on').locator('#grid').waitFor();
      await page.locator('#shell-bottom .usage-meter').first().waitFor();
      await page.waitForTimeout(240);

      // 1. Check 1200x800, 1440x900, 1920x1080:
      //    - 0px horizontal overflow
      //    - 26px 3-col grid bottom bar visible at every viewport
      //    - retired .rfoot (0), single #gear (1), bottom-left reachable without opening rail
      //    - upward-clamped #gmenu & .usage-pop + mutual exclusion
      //    - #talert empty & active states with 0 overlap
      for (const vp of [
        { width: 1200, height: 800, wide: false },
        { width: 1440, height: 900, wide: false },
        { width: 1920, height: 1080, wide: true }
      ]) {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await page.waitForTimeout(220);

        const baseMetrics = await page.evaluate(() => {
          const root = document.documentElement;
          const fdoc = document.querySelector('.sframe.on').contentDocument;
          const bar = document.getElementById('shell-bottom');
          const left = document.getElementById('slot-bot-left');
          const center = document.getElementById('slot-bot-center');
          const right = document.getElementById('slot-bot-right');
          const alertEl = document.getElementById('talert');
          const home = bar.querySelector('.rail-home');
          const memo = document.getElementById('memo-trigger');
          const cfg = bar.querySelector('.r-config-global');
          const gear = document.getElementById('gear');
          const usage = bar.querySelector('.usage-toggle');
          return {
            shellOverflow: root.scrollWidth - window.innerWidth,
            frameOverflow: fdoc.documentElement.scrollWidth - fdoc.defaultView.innerWidth,
            rfootCount: document.querySelectorAll('.rfoot').length,
            wsMemoCount: document.querySelectorAll('#rlist .memo-count').length,
            gearCount: document.querySelectorAll('#gear').length,
            usageCount: document.querySelectorAll('.usage-toggle').length,
            talertCount: document.querySelectorAll('#talert').length,
            barRect: bar.getBoundingClientRect().toJSON(),
            barCols: getComputedStyle(bar).gridTemplateColumns,
            leftRect: left.getBoundingClientRect().toJSON(),
            centerRect: center.getBoundingClientRect().toJSON(),
            rightRect: right.getBoundingClientRect().toJSON(),
            alertDisplay: getComputedStyle(alertEl).display,
            homeRect: home.getBoundingClientRect().toJSON(),
            memoRect: memo.getBoundingClientRect().toJSON(),
            cfgRect: cfg.getBoundingClientRect().toJSON(),
            gearRect: gear.getBoundingClientRect().toJSON(),
            usageRect: usage.getBoundingClientRect().toJSON(),
            railOpen: root.classList.contains('rail-open'),
            bu: bar.classList.contains('bu')
          };
        });

        assert.ok(baseMetrics.shellOverflow <= 0, `${theme}/${vp.width}: shell overflow ${baseMetrics.shellOverflow}px`);
        assert.ok(baseMetrics.frameOverflow <= 0, `${theme}/${vp.width}: frame overflow ${baseMetrics.frameOverflow}px`);
        assert.equal(baseMetrics.rfootCount, 0, `${theme}/${vp.width}: .rfoot must be retired from shell`);
        assert.equal(baseMetrics.wsMemoCount, 0, `${theme}/${vp.width}: per-workspace .memo-count removed from rail`);
        assert.equal(baseMetrics.gearCount, 1, `${theme}/${vp.width}: exactly one #gear in DOM`);
        assert.equal(baseMetrics.usageCount, 1, `${theme}/${vp.width}: exactly one .usage-toggle in DOM`);
        assert.equal(baseMetrics.talertCount, 1, `${theme}/${vp.width}: exactly one #talert in DOM`);
        assert.equal(Math.round(baseMetrics.barRect.height), 26, `${theme}/${vp.width}: 26px bottom bar`);
        assert.equal(Math.round(baseMetrics.barRect.bottom), vp.height, `${theme}/${vp.width}: bar flush to viewport bottom`);
        assert.equal(baseMetrics.alertDisplay, 'none', `${theme}/${vp.width}: empty #talert hidden`);
        assert.equal(baseMetrics.bu, false, `${theme}/${vp.width}: full usage pill fits at ${vp.width}px`);
        assert.ok(baseMetrics.homeRect.width > 0 && baseMetrics.memoRect.width > 0 && baseMetrics.cfgRect.width > 0 && baseMetrics.gearRect.width > 0,
          `${theme}/${vp.width}: bottom-left controls visible without opening rail`);
        assert.ok(baseMetrics.homeRect.right <= baseMetrics.memoRect.left + 0.5 && baseMetrics.memoRect.right <= baseMetrics.cfgRect.left + 0.5,
          `${theme}/${vp.width}: global Memo trigger sits immediately right of Home before global settings`);
        assert.ok(baseMetrics.leftRect.right <= baseMetrics.rightRect.left + 0.5,
          `${theme}/${vp.width}: bot-left (${baseMetrics.leftRect.right}) does not overlap bot-right (${baseMetrics.rightRect.left})`);

        if (vp.width === 1440 || vp.width === 1920) {
          await shot(page, `phase2-${theme}-${vp.width}x${vp.height}`);
        }

        // Open #gmenu -> upward clamped inside viewport.
        await page.locator('#gear').click();
        await page.locator('#gmenu').waitFor({ state: 'visible' });
        const gmenuBox = await page.locator('#gmenu').boundingBox();
        const gearBox = await page.locator('#gear').boundingBox();
        const placement = await page.locator('#gmenu').evaluate(el => ({
          maxHeight: el.style.maxHeight, top: el.style.top, offsetHeight: el.offsetHeight,
          scrollHeight: el.scrollHeight, box: el.getBoundingClientRect().toJSON()
        }));
        assertInViewportUpward(`${theme}/${vp.width} #gmenu ${JSON.stringify(placement)}`, gmenuBox, gearBox, vp.width, vp.height);
        assert.equal(await page.locator('#gear').getAttribute('aria-expanded'), 'true');
        if (theme === 'dark' && vp.width === 1440) await shot(page, 'phase2-dark-1440-gmenu');

        // Mutual exclusion: clicking .usage-toggle closes #gmenu and opens .usage-pop upward.
        await page.locator('#shell-bottom .usage-toggle').click();
        await page.locator('.usage-pop').waitFor({ state: 'visible' });
        await page.locator('#gmenu').waitFor({ state: 'hidden' });
        assert.equal(await page.locator('#gear').getAttribute('aria-expanded'), 'false', `${theme}/${vp.width}: #gmenu closed when usage opened`);
        assert.equal(await page.locator('#shell-bottom .usage-toggle').getAttribute('aria-expanded'), 'true');
        const usagePopBox = await page.locator('.usage-pop').boundingBox();
        const usageBtnBox = await page.locator('#shell-bottom .usage-toggle').boundingBox();
        assertInViewportUpward(`${theme}/${vp.width} .usage-pop`, usagePopBox, usageBtnBox, vp.width, vp.height);
        if (theme === 'dark' && vp.width === 1440) await shot(page, 'phase2-dark-1440-usage-pop');

        // Mutual exclusion reverse: clicking #gear closes .usage-pop and opens #gmenu upward.
        await page.locator('#gear').click();
        await page.locator('#gmenu').waitFor({ state: 'visible' });
        await page.locator('.usage-pop').waitFor({ state: 'hidden' });
        assert.equal(await page.locator('#shell-bottom .usage-toggle').getAttribute('aria-expanded'), 'false', `${theme}/${vp.width}: .usage-pop closed when #gear opened`);
        await page.keyboard.press('Escape');
        await page.locator('#gmenu').waitFor({ state: 'hidden' });

        // #talert active state: centered horizontally at 0px offset, no overlap across 3 clusters.
        await page.evaluate(() => {
          const el = document.getElementById('talert');
          el.textContent = '2 approvals waiting across sessions';
          el.hidden = false;
        });
        await page.waitForTimeout(80);
        const alertMetrics = await page.evaluate(() => {
          const left = document.getElementById('slot-bot-left').getBoundingClientRect();
          const center = document.getElementById('slot-bot-center').getBoundingClientRect();
          const right = document.getElementById('slot-bot-right').getBoundingClientRect();
          const alert = document.getElementById('talert').getBoundingClientRect();
          const leftLast = document.getElementById('gear').getBoundingClientRect();
          const rightFirst = document.querySelector('#slot-bot-right .usage-toggle').getBoundingClientRect();
          return {
            vw: window.innerWidth,
            alertW: alert.width,
            alertCenter: (alert.left + alert.right) / 2,
            leftEdge: leftLast.right,
            centerLeft: center.left,
            centerRight: center.right,
            rightEdge: rightFirst.left,
            overflow: document.documentElement.scrollWidth - window.innerWidth
          };
        });
        assert.ok(alertMetrics.alertW > 40, `${theme}/${vp.width}: active #talert visible`);
        assert.ok(Math.abs(alertMetrics.alertCenter - alertMetrics.vw / 2) <= 2,
          `${theme}/${vp.width}: #talert centered (${alertMetrics.alertCenter} vs ${alertMetrics.vw / 2})`);
        assert.ok(alertMetrics.leftEdge <= alertMetrics.centerLeft + 0.5,
          `${theme}/${vp.width}: bot-left (${alertMetrics.leftEdge}) overlaps #talert (${alertMetrics.centerLeft})`);
        assert.ok(alertMetrics.centerRight <= alertMetrics.rightEdge + 0.5,
          `${theme}/${vp.width}: #talert (${alertMetrics.centerRight}) overlaps bot-right (${alertMetrics.rightEdge})`);
        assert.ok(alertMetrics.overflow <= 0, `${theme}/${vp.width}: 0px overflow with active #talert`);
        if (theme === 'dark' && vp.width === 1440) await shot(page, 'phase2-dark-1440-talert');

        // Clear #talert back to empty collapsed state.
        await page.evaluate(() => {
          const el = document.getElementById('talert');
          el.textContent = '';
          el.hidden = true;
        });
        await page.waitForTimeout(50);

        summary.push({ theme, vp: `${vp.width}x${vp.height}`, barH: Math.round(baseMetrics.barRect.height) });
      }

      // 2. Account switcher & compact step-down check at 1440x900 and 360x760.
      if (theme === 'dark') {
        await page.setViewportSize({ width: 1440, height: 900 });
        await page.waitForTimeout(160);
        await page.locator('#shell-bottom .usage-toggle').click();
        await page.locator('.usage-pop').waitFor({ state: 'visible' });
        const workBtn = page.locator('.usage-pop button', { hasText: 'work' }).first();
        if (await workBtn.count() > 0) {
          const beforeFetches = usageFetches;
          await workBtn.click();
          await page.waitForTimeout(200);
          assert.ok(switchPosts.length >= 1, '1-click account switcher posted selection');
          assert.ok(usageFetches > beforeFetches, 'account switch refreshed usage');
        }
        await page.keyboard.press('Escape');
        await page.locator('.usage-pop').waitFor({ state: 'hidden' });

        // Compact step-down (.bu) triggers on narrow 360px bar with active alert, restores on widen.
        await page.setViewportSize({ width: 360, height: 760 });
        await page.evaluate(() => {
          const el = document.getElementById('talert');
          el.textContent = 'Approval waiting';
          el.hidden = false;
        });
        await page.waitForTimeout(200);
        const narrowBar = await page.evaluate(() => {
          const bar = document.getElementById('shell-bottom');
          return {
            bu: bar.classList.contains('bu'),
            overflow: document.documentElement.scrollWidth - window.innerWidth,
            gearVis: document.getElementById('gear').getBoundingClientRect().width > 0
          };
        });
        assert.equal(narrowBar.bu, true, '360px bar compacts usage toggle (.bu)');
        assert.ok(narrowBar.overflow <= 0, `360px bar has 0px overflow (${narrowBar.overflow})`);
        assert.equal(narrowBar.gearVis, true, '#gear remains visible at 360px');
        await shot(page, 'phase2-dark-360-talert', { clip: { x: 0, y: 734, width: 360, height: 26 } });

        // Narrow slide-over rail ends above the 26px bottom bar.
        await page.locator('#railbtn').click();
        await page.waitForTimeout(260);
        const narrowRail = await page.evaluate(() => {
          const rail = document.getElementById('rail').getBoundingClientRect();
          const bar = document.getElementById('shell-bottom').getBoundingClientRect();
          return { railBottom: rail.bottom, barTop: bar.top };
        });
        assert.ok(narrowRail.railBottom <= narrowRail.barTop + 1,
          `narrow overlay rail bottom (${narrowRail.railBottom}) must stop above bottom bar (${narrowRail.barTop})`);
        await page.keyboard.press('Escape');
        await page.evaluate(() => {
          const el = document.getElementById('talert');
          el.textContent = '';
          el.hidden = true;
        });
        await page.setViewportSize({ width: 1920, height: 1080 });
        await page.waitForTimeout(200);
        assert.equal(await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu-compact') || el.classList.contains('bu')), false, 'widening restores full usage toggle');
      }

      // 2b. The usage handle steps down against the measured right-cell budget at
      //     1100px: full meters, then compact meters without the non-quota text
      //     (.bu-compact), then all left labels fold (.bu-icons), then percentages
      //     instead of meters (.bu-percent), then the mini trigger (.bu). Every sibling stays visible and every budget is measured.
      if (theme === 'dark') {
        const showUsage = async (payload, meters) => {
          usagePayload = payload;
          await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
          await page.waitForFunction(n => document.querySelectorAll('#slot-bot-right .usage-meter').length === n, meters);
        };
        const setPill = width => page.evaluate(target => {
          const t = document.querySelector('#slot-bot-right .usage-toggle');
          let filler = document.getElementById('wide-pill-filler');
          if (!filler) {
            filler = document.createElement('span');
            filler.id = 'wide-pill-filler';
            filler.style.cssText = 'display:inline-block;flex:none;height:1px';
            t.appendChild(filler);
          }
          filler.style.width = target + 'px';
        }, width);
        const setAlert = text => page.evaluate(value => {
          const el = document.getElementById('talert');
          el.textContent = value;
          el.hidden = !value;
        }, text);

        // The real four-provider handle keeps its meters beside the locks capsule and insights entry.
        await page.setViewportSize({ width: 1100, height: 800 });
        await showUsage(makeProvidersPayload, 4);
        await page.locator('#locks-trigger .lk-tele').waitFor({ state: 'visible' });
        const real = await measureBar(page, 1100);
        console.log('1100px four-provider handle:', JSON.stringify(real));
        for (const sel of ['#locks-trigger', '.d-ins-entry']) {
          assert.equal(await page.locator('#slot-bot-right ' + sel).isVisible(), true, `1100px: ${sel} is visible beside the usage handle`);
        }
        assert.ok(real.stage <= 2, `1100px: the four-provider handle keeps its meters (${JSON.stringify(real)})`);
        assert.equal(real.meters, 4);
        assertStageOrder('1100px four-provider handle', real);
        assertBarFits('1100px four-provider handle', real);
        await shot(page, 'phase2-dark-1100-providers', { clip: { x: 0, y: 774, width: 1100, height: 26 } });

        // The approved integer-px stack of a meter in the 26px bar.
        assert.deepEqual(await meterStacks(page), Array(4).fill({ pace: [4, 8], bar: [8, 15], burn: [16, 19], safe: [19, 23] }), 'meter stack');

        // Keyed OpenRouter slots: the source label goes with the balance and gives its width back.
        await page.setViewportSize({ width: 1920, height: 800 });
        await showUsage(makeSlotsPayload, 5);
        const slotsWide = await measureBar(page, 1920);
        assert.equal(slotsWide.stage, 0, `slots: the full handle fits at 1920px (${JSON.stringify(slotsWide)})`);
        const slotsWidth = Math.round(1920 - slotsWide.budget + slotsWide.natural - slotsWide.shrink / 2);
        await page.setViewportSize({ width: slotsWidth, height: 800 });
        const slotsCompact = await measureBar(page, slotsWidth);
        assert.equal(slotsCompact.stage, 1, `slots: compact handle at ${slotsWidth}px (${JSON.stringify(slotsCompact)})`);
        assertStageOrder('slots', slotsCompact);
        assertBarFits('slots', slotsCompact);
        // The width computed from the full handle is the width the compact handle really has, and back.
        assert.ok(Math.abs(slotsCompact.toggleW - slotsWide.compactW) <= 0.5, `slots: computed compact width ${slotsWide.compactW}, measured ${slotsCompact.toggleW}`);
        assert.ok(Math.abs(slotsCompact.natural - slotsWide.toggleW) <= 0.5, `slots: computed full width ${slotsCompact.natural}, measured ${slotsWide.toggleW}`);
        const slotParts = await page.evaluate(() => [...document.querySelectorAll('#slot-bot-right .usage-harness')].filter(el => el.querySelector('.usage-group-label')).map(el => {
          const shown = sel => { const n = el.querySelector(sel); return n && getComputedStyle(n).visibility === 'visible'; };
          const mark = el.querySelector('.usage-mark');
          return { key: el.getAttribute('data-or-key'), label: shown('.usage-group-label'), text: shown('.usage-column'), status: shown('.usage-empty'), source: el.querySelector('.usage-group-label').textContent, title: mark.title, aria: mark.getAttribute('aria-label') };
        }));
        assert.deepEqual(slotParts.map(p => [p.key, p.source, p.label, p.text, p.status]), [
          [null, 'Gemini', true, null, null], [null, 'Claude/GPT', true, null, null],
          ['shared', 'Werk', false, false, null], ['team', 'Pi · team', false, null, true]
        ], 'slots: only the OpenRouter source labels and values hide');
        for (const p of slotParts.slice(2)) assert.ok(p.title.includes(p.source) && p.aria === p.title, `slots: the mark names its source (${JSON.stringify(p)})`);
        await page.setViewportSize({ width: 1100, height: 800 });

        // Synthetic filler around the measured budget, on a handle that starts at stage 0.
        await showUsage(() => makeUsagePayload(activeCodex), 3);
        const base1100 = await measureBar(page, 1100);
        assert.equal(base1100.stage, 0, `1100px: the three-meter handle fits in full (${JSON.stringify(base1100)})`);
        assert.ok(Math.abs(base1100.available - base1100.roomW) <= 0.5, `1100px: measured room matches the bar's own allowance (${JSON.stringify(base1100)})`);
        assert.equal(base1100.shrink, 60, '1100px: three meters give back 20px each');
        await setPill(0);
        const start = await measureBar(page, 1100);
        const { budget, budgetIcon, shrink, labelFree, swapFree } = start;
        assert.ok(labelFree > 100, `1100px: five labels have far more to give back than one (${JSON.stringify(start)})`);
        assert.ok(Math.abs(budgetIcon - budget - labelFree) <= 0.5, `1100px: the folded labels go to the handle (${JSON.stringify(start)})`);
        assert.ok(swapFree > 24, `1100px: percentages are narrower than the compact meters (${JSON.stringify(start)})`);
        const fill = target => target - start.natural;
        assert.ok(fill(budget - 1) > 0, `1100px: filler has room (${JSON.stringify(start)})`);

        let before = start;
        for (const [label, target, stage] of [
          ['1px under the natural budget', budget - 1, 0],
          ['past the natural budget, within the compact budget', budget + shrink / 2, 1],
          ['1px under the compact budget', budget + shrink - 1, 1],
          ['1px past the compact budget', budget + shrink + 1, 2],
          ['past the compact budget, within what the labels give back', budget + shrink + labelFree / 2, 2],
          ['past the folded budget, within what the percentages give back', budget + shrink + labelFree + swapFree / 2, 3],
          ['24px past the last budget', budget + shrink + labelFree + swapFree + 24, 4],
          ['within the percentages again', budget + shrink + labelFree + swapFree / 2, 3],
          ['within the folded budget again', budget + shrink + labelFree / 2, 2],
          ['within the compact budget by less than the 16px margin', budget + shrink - 15, 2],
          ['within the compact budget by more than the 16px margin', budget + shrink - 17, 1],
          ['inside the margin again, with the labels shown', budget + shrink - 8, 1],
          ['back under the natural budget', budget - 1, 0]
        ]) {
          await setPill(fill(target));
          const m = await measureBar(page, 1100);
          assert.equal(m.stage, stage, `1100px, ${label}: stage ${stage} (${JSON.stringify(m)})`);
          assertStageOrder(`1100px, ${label}`, m, before);
          if (stage < 4) assert.ok(Math.abs(m.natural - target) <= 0.5, `1100px, ${label}: handle has the intended natural width ${target} (${JSON.stringify(m)})`);
          if (stage < 4) assert.deepEqual(m.meterW, m.meterW.map(() => stage ? 36 : 56), `1100px, ${label}: meter width`);
          assertBarFits(`1100px, ${label}`, m);
          before = m;
        }

        await page.setViewportSize({ width: 520, height: 800 });
        const narrow = await measureBar(page, 520);
        assert.equal(narrow.stage, 4, `520px: genuinely too narrow bar collapses to .bu (${JSON.stringify(narrow)})`);
        assertStageOrder('520px', narrow, before);
        assertBarFits('520px', narrow);

        // A visible wide #talert takes the middle at 1100px: the pill cannot keep its meters.
        await page.setViewportSize({ width: 1100, height: 800 });
        const wideAgain = await measureBar(page, 1100);
        assert.equal(wideAgain.stage, 0, `1100px: the labels and the full pill return from 520px (${JSON.stringify(wideAgain)})`);
        await setAlert('Approval waiting for a long-running tool call needing attention');
        const withAlert = await measureBar(page, 1100);
        console.log('1100px + wide #talert:', JSON.stringify(withAlert));
        assert.equal(withAlert.stage, 4, `1100px + wide #talert: pill collapses instead of overlapping (${JSON.stringify(withAlert)})`);
        assertStageOrder('1100px + wide #talert', withAlert, wideAgain);
        assertBarFits('1100px + wide #talert', withAlert);
        assert.ok(withAlert.centerRight <= withAlert.toggleLeft + 0.5, `1100px + #talert: alert does not overlap the collapsed handle (${JSON.stringify(withAlert)})`);

        // Clearing the alert frees the middle again: the full pill returns.
        await setAlert('');
        const cleared = await measureBar(page, 1100);
        assert.equal(cleared.stage, 0, `1100px: pill expands again once #talert clears (${JSON.stringify(cleared)})`);
        assertStageOrder('1100px, #talert cleared', cleared, withAlert);
        assertBarFits('1100px, #talert cleared', cleared);
        await page.evaluate(() => document.getElementById('wide-pill-filler').remove());
        await page.setViewportSize({ width: 1920, height: 1080 });
        await settleBar(page, 1920);
      }

      // 3. data-fdim modal dimming & click-blocking per (1722).
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.waitForTimeout(160);
      await page.evaluate(() => {
        document.documentElement.style.setProperty('--fdim', '0.45');
        document.documentElement.setAttribute('data-fdim', '');
      });
      await page.waitForTimeout(80);
      const fdimState = await page.evaluate(() => {
        const bar = document.getElementById('shell-bottom');
        const gear = document.getElementById('gear');
        const usage = bar.querySelector('.usage-toggle');
        const scrim = getComputedStyle(bar, '::after');
        return {
          barPE: getComputedStyle(bar).pointerEvents,
          gearPE: getComputedStyle(gear).pointerEvents,
          usagePE: getComputedStyle(usage).pointerEvents,
          scrimContent: scrim.content,
          scrimOpacity: parseFloat(scrim.opacity)
        };
      });
      assert.equal(fdimState.barPE, 'none', `${theme}: data-fdim blocks pointer-events on #shell-bottom`);
      assert.equal(fdimState.gearPE, 'none', `${theme}: data-fdim blocks pointer-events on #gear`);
      assert.equal(fdimState.usagePE, 'none', `${theme}: data-fdim blocks pointer-events on .usage-toggle`);
      assert.ok(fdimState.scrimOpacity > 0.4, `${theme}: data-fdim renders visible dim scrim (${fdimState.scrimOpacity})`);
      if (theme === 'dark') await shot(page, 'phase2-dark-1440-fdim');
      await page.evaluate(() => {
        document.documentElement.removeAttribute('data-fdim');
        document.documentElement.style.removeProperty('--fdim');
      });

      // 4. 0px vertical jitter on #rail-companion-slot at 1920x1080 with .rfoot retired.
      await page.setViewportSize({ width: 1920, height: 1080 });
      await page.waitForTimeout(180);
      await page.evaluate(() => {
        const rail = document.getElementById('rail');
        const slot = document.getElementById('rail-companion-slot');
        rail.dataset.companionDock = 'rail-slot';
        slot.hidden = false;
        slot.style.height = '240px';
      });
      await page.waitForTimeout(80);
      const jitter = await page.evaluate(() => {
        const slot = document.getElementById('rail-companion-slot');
        const rlist = document.getElementById('rlist');
        const unreg = document.querySelector('#rail details.rws-unreg');
        const bar = document.getElementById('shell-bottom');
        const r0 = slot.getBoundingClientRect();
        rlist.scrollTop = rlist.scrollHeight;
        const r1 = slot.getBoundingClientRect();
        unreg.open = true;
        const r2 = slot.getBoundingClientRect();
        unreg.open = false;
        const r3 = slot.getBoundingClientRect();
        return {
          dScroll: Math.abs(r1.top - r0.top) + Math.abs(r1.bottom - r0.bottom),
          dOpen: Math.abs(r2.top - r0.top) + Math.abs(r2.bottom - r0.bottom),
          dClose: Math.abs(r3.top - r0.top) + Math.abs(r3.bottom - r0.bottom),
          slotBottom: Math.round(r0.bottom),
          barTop: Math.round(bar.getBoundingClientRect().top)
        };
      });
      assert.equal(jitter.dScroll, 0, `${theme}: 0px scroll jitter on #rail-companion-slot`);
      assert.equal(jitter.dOpen, 0, `${theme}: 0px unreg-open jitter on #rail-companion-slot`);
      assert.equal(jitter.dClose, 0, `${theme}: 0px unreg-close jitter on #rail-companion-slot`);
      assert.ok(Math.abs(jitter.slotBottom - jitter.barTop) <= 1, `${theme}: companion slot ends flush above bottom bar`);

      // 4b. Machine-global Memo pad open, Markdown/TODO task toggle, live SSE update, and deferred DOM update while editing.
      await page.locator('#memo-trigger').click();
      await page.locator('#memo-pad').waitFor({ state: 'visible' });
      const mdSeed = [
        `### Memo ${theme}`,
        '- [ ] browser task',
        '- [x] already done',
        '**bold** and `inline code`',
        '```',
        '- [ ] fenced not a task',
        '```'
      ].join('\n');
      const addedRes = await page.evaluate(async text => {
        const r = await fetch('/rail/memos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'add', id: '', text })
        });
        return r.ok;
      }, mdSeed);
      assert.equal(addedRes, true, `${theme}: add global memo succeeded`);
      const mdCard = page.locator('#memo-list .memo-note', { hasText: `Memo ${theme}` }).first();
      await mdCard.waitFor({ state: 'visible' });
      const taskInput = mdCard.locator('input.memo-task-input[data-task-idx="0"]');
      await taskInput.waitFor({ state: 'visible' });
      assert.equal(await taskInput.isChecked(), false, `${theme}: browser task starts unchecked`);
      await mdCard.locator('strong', { hasText: 'bold' }).waitFor({ state: 'visible' });
      await mdCard.locator('code.memo-md-code', { hasText: 'inline code' }).waitFor({ state: 'visible' });
      assert.equal(await mdCard.locator('input.memo-task-input').count(), 2, `${theme}: fenced line does not render a checkbox`);
      // Capture memo pad before and after toggling the task checkbox for dark/light visual verification.
      await taskInput.click();
      await page.waitForFunction((themeName) => {
        const cards = Array.from(document.querySelectorAll('#memo-list .memo-note'));
        const card = cards.find(c => c.textContent && c.textContent.includes('Memo ' + themeName));
        if (!card) return false;
        const cb = card.querySelector('input.memo-task-input[data-task-idx="0"]');
        return !!(cb && cb.checked && !cb.disabled);
      }, theme);
      assert.equal(await page.locator('#memo-list textarea').count(), 0, `${theme}: clicking task checkbox does not open editor`);
      const persistedText = await page.evaluate(async themeName => {
        const r = await fetch('/rail/memos');
        const data = await r.json();
        const found = (data.memos || []).find(m => m.text && m.text.includes(`Memo ${themeName}`));
        return found ? found.text : '';
      }, theme);
      assert.ok(persistedText.includes('- [x] browser task'), `${theme}: GET /rail/memos persists - [x] browser task`);
      if (shots) {
        fs.mkdirSync(shots, { recursive: true });
        await page.locator('#memo-pad').screenshot({ path: path.join(shots, `memo-pad-${theme}.png`) });
      }
      // Enter inline edit on the memo, send a concurrent POST /rail/memos, and ensure typing stays intact until Esc.
      await mdCard.locator('.memo-text strong').click();
      const editBox = page.locator('#memo-list .wsc-editor, #memo-list textarea:not(.wsc-backing)').first();
      await editBox.waitFor({ state: 'visible' });
      await editBox.fill('unsaved local typing');
      await page.evaluate(async t => {
        await fetch('/rail/memos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'add', id: '', text: `sse concurrent note ${t}` })
        });
      }, theme);
      await page.waitForTimeout(250);
      const editVal = await editBox.evaluate(el => (el.tagName === 'TEXTAREA' ? el.value : el.textContent) || '');
      assert.equal(editVal, 'unsaved local typing', `${theme}: active edit textarea preserved during SSE push`);
      await editBox.press('Escape');
      await page.locator('#memo-list .memo-text', { hasText: `sse concurrent note ${theme}` }).waitFor({ state: 'visible' });
      await page.locator('#memo-close').click();
      await page.waitForTimeout(260);

      // 5. Non-session pages (Home /, Worktree /w/..., Settings /settings) render cleanly with #shell-bottom.
      for (const [label, route] of [['home', '/'], ['worktree', wtRoute], ['settings', '/settings']]) {
        await page.goto(base + route);
        await page.waitForTimeout(260);
        const pageCheck = await page.evaluate(() => {
          const bar = document.getElementById('shell-bottom');
          return {
            hasBar: !!bar,
            barH: bar ? Math.round(bar.getBoundingClientRect().height) : 0,
            rfootCount: document.querySelectorAll('.rfoot').length,
            gearCount: document.querySelectorAll('#gear').length,
            overflow: document.documentElement.scrollWidth - window.innerWidth
          };
        });
        assert.equal(pageCheck.hasBar, true, `${theme}/${label}: #shell-bottom present`);
        assert.equal(pageCheck.barH, 26, `${theme}/${label}: #shell-bottom is 26px`);
        assert.equal(pageCheck.rfootCount, 0, `${theme}/${label}: .rfoot absent`);
        assert.equal(pageCheck.gearCount, 1, `${theme}/${label}: single #gear`);
        assert.ok(pageCheck.overflow <= 0, `${theme}/${label}: 0px horizontal overflow`);
      }

      assert.deepEqual(errors, [], `${theme}: unexpected page errors ${JSON.stringify(errors)}`);
      await context.close();
    }

    console.log('ide-shell phase2 browser: ok', JSON.stringify(summary));
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exit(1);
});
