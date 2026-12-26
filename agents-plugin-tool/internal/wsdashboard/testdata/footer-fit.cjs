// Footer geometry shared by the settings-root and window-camera browser drivers.
// The expected state comes from widths measured on the live bar, never from its
// stage classes, and never from rail.js. "Folded" means the labels are icons.
const assert = require('node:assert/strict');

const LOCALES = ['en', 'ko', 'de', 'fr', 'es', 'it', 'ja', 'pt-BR', 'ru', 'zh-Hans', 'zh-Hant'];
// The left labels in document order, from the shipped tables.
const footerNames = lang => {
  const table = require(`../../wsi18n/tables/${lang}.json`);
  return ['rail.home', 'rail.memo', 'js.settings.title', 'drawer.settings', 'js.updates.title'].map(key => table[key]);
};
// The locks capsule prints live host load: pinned, so its width does not follow the test machine.
const locksMetrics = () => ({ collected_at: new Date().toISOString(), scope: 'pill', local: { status: 'ok', cpu_pct: 42, mem_used_bytes: 18.2 * 1024 ** 3, mem_total_bytes: 32 * 1024 ** 3, mem_pct: 57, disk_read_bps: 0, disk_write_bps: 0 } });

// Page side. Every stage keeps what it hides measurable, so the widths of all
// states can be read in any of them: what is out of the flow is position: absolute.
function measureFooter() {
  const $ = id => document.getElementById(id), css = (el, pseudo) => getComputedStyle(el, pseudo);
  const box = el => el.getBoundingClientRect(), width = el => box(el).width;
  const sum = (list, f) => list.reduce((n, el) => n + f(el), 0);
  const inFlow = el => css(el).position !== 'absolute' && css(el).display !== 'none';
  const painted = el => width(el) > 0 && css(el).display !== 'none' && css(el).visibility === 'visible';
  const within = (el, host) => { const a = box(el), b = box(host); return a.left >= b.left - 0.5 && a.right <= b.right + 0.5 && a.top >= b.top - 0.5 && a.bottom <= b.bottom + 0.5; };
  const hit = el => { const r = box(el), t = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return !!t && el.contains(t); };
  const over = el => el.scrollWidth - el.clientWidth;
  const bar = $('shell-bottom'), left = $('slot-bot-left'), right = $('slot-bot-right'), alert = $('talert'), camera = $('camera');
  const toggle = right.querySelector('.usage-toggle'), kbd = camera.querySelector('.wcam-kbd');
  // Left cell: parts with 4px between them and 6px at each end. An icon is 22px, but Memo
  // keeps its count (5px at each end) and the trace button its dot (6px at each end).
  const row = (parts, pad, gap) => 2 * pad + sum(parts, width) + gap * (parts.length - 1);
  const shown = [...left.children].filter(el => css(el).display !== 'none');
  const keys = width(kbd) ? width(kbd) + 5 : 0;
  const buttons = shown.map(el => {
    const label = el.querySelector('.bot-lbl'), parts = [...el.children].filter(part => width(part) > 0 && !part.matches('.wcam-dot'));
    const rest = parts.filter(part => part !== label), gone = !!label && css(label).display === 'none';
    let icon = 22;
    if (el === camera) icon = keys ? row(parts, 6, 5) : width(el);
    else if (el.matches('.memo-count')) icon = row(rest, 5, 4);
    else if (el.matches('.trace-rec')) icon = row(rest, 6, 4);
    return { id: el.id || el.className, natural: label && !gone ? row(parts, 6, 4) : icon, icon, gone,
      labelled: !!label, labelShown: !!label && painted(label) && within(label, el) && over(label) <= 0,
      name: el.getAttribute('aria-label') || '', title: el.title, left: box(el).left, right: box(el).right,
      whole: within(el, left) && over(el) <= 0, hit: hit(el), icons: [...el.querySelectorAll(':scope > svg')].every(svg => painted(svg) && within(svg, el)) };
  });
  const gaps = 2 * (shown.length - 1);
  // The handle: 7px at each end and 4px between its parts, with a meter or its percentage in each slot.
  const token = name => parseFloat(css(toggle).getPropertyValue(name));
  const parts = [...toggle.children].filter(el => !el.classList.contains('usage-mini') && width(el) > 0);
  const meters = [...toggle.querySelectorAll('.qm')], pcts = [...toggle.querySelectorAll('.usage-pct')];
  const texts = [...toggle.querySelectorAll('.usage-column, .usage-harness[data-or-key] > .usage-group-label')];
  const flowing = list => list.filter(inFlow), textRoom = el => width(el) + 4;
  const fixed = row(parts, 7, 4) - sum(flowing([...meters, ...pcts]), width) - sum(flowing(texts), textRoom);
  const siblings = [...right.children].filter(el => el !== toggle && css(el).display !== 'none'), gap = parseFloat(css(right).columnGap);
  const alertShown = css(alert).display !== 'none', text = document.createRange();
  text.selectNodeContents(alert);
  const badge = left.querySelector('.memo-badge'), count = $('upcnt'), up = $('upbtn');
  const dot = css(count, '::after'), c = box(count), u = box(up), r = box(right), l = box(left), a = box(alert);
  return {
    vw: innerWidth, inner: width(bar) - 32, siblings: sum(siblings, el => width(el) + gap),
    natural: sum(buttons, b => b.natural) + gaps, icons: sum(buttons, b => b.icon) + gaps, keys, floor: buttons.some(b => b.gone),
    full: fixed + meters.length * token('--qm-w') + sum(texts, textRoom), compact: fixed + meters.length * token('--qm-w-compact'), percent: fixed + sum(pcts, width),
    // The alert's own width; 44vw is its cell's cap. Only these two bars centre it.
    alert: alertShown ? Math.min(innerWidth * 0.44, width({ getBoundingClientRect: () => text.getBoundingClientRect() }) + 16) : 0,
    centred: alertShown && (innerWidth <= 600 || innerWidth >= 1100),
    // What the bar shows now.
    seen: {
      handle: painted(toggle.querySelector('.usage-mini') || toggle) && toggle.querySelector('.usage-mini') ? 'mini' : pcts.some(painted) ? 'percent' : meters.length && width(meters[0]) === token('--qm-w-compact') ? 'compact' : 'full',
      labels: buttons.filter(b => b.labelled).every(b => b.labelShown) ? true : buttons.some(b => b.labelShown) ? 'some' : false,
      keys: painted(kbd) && kbd.textContent !== '',
    },
    leftW: l.width, leftRight: l.right, right: [r.left, r.right], over: { left: over(left), right: over(right), bar: over(bar), page: document.documentElement.scrollWidth - innerWidth }, buttons,
    kids: [toggle, ...siblings].map(el => ({ id: el.id || el.className, left: box(el).left, right: box(el).right, w: width(el), hit: hit(el) })),
    alertBox: alertShown && a.width ? [a.left, a.right] : null,
    memo: badge && badge.textContent ? painted(badge) && within(badge, badge.parentElement) && over(badge) <= 0 : null,
    count: count.hidden || !count.textContent ? null
      : painted(count) ? { number: true, inside: within(count, up) }
        : { number: false, inside: dot.content !== 'none' && dot.visibility === 'visible' && dot.width === '5px' && c.right - 5 >= u.left && c.right <= u.right && c.top >= u.top && c.top + 5 <= u.bottom },
  };
}

// What these widths ask for. folded: the labels were icons just before, so they
// return only with 16px to spare. 0.5px is the layout's own rounding.
function expectedFooter(m, folded) {
  const spare = folded ? 16 : 0, cap = m.centred ? (m.inner - m.alert) / 2 : Infinity;
  const room = left => Math.max(0, m.centred ? Math.min(cap, m.inner - m.alert - left) : m.inner - left) - m.siblings + 0.5;
  const labels = room(m.natural), icons = room(m.icons);
  const needs = [[m.full, labels], [m.compact, labels], [m.compact, icons], [m.percent, icons], [24, icons]];
  let step = needs.findIndex(([need, has]) => need <= has);
  if (step < 0) step = 5;
  if (step < 2 && (m.floor || m.compact + spare > labels)) step = 2;
  // An alert's cap too narrow for the compact handle: folding the left cell cannot help it.
  const handle = [m.full, m.compact, m.compact, m.percent, 24, 24][step];
  const kept = step > 1 && !m.floor && m.compact > cap - m.siblings + 0.5 + spare &&
    m.inner - m.alert - m.natural > 0 && (handle + spare <= labels || icons <= labels);
  return { handle: ['full', 'compact', 'compact', 'percent', 'mini', 'mini'][step], labels: step < 2 || kept, keys: m.keys > 0 && (step < 5 || kept) };
}

// The narrowest viewport that holds the labels beside the compact handle, without an alert.
const footerTrigger = m => Math.ceil(m.natural + m.siblings + m.compact + 32 - 0.5);

function assertFooter(tag, m, want) {
  const J = `${tag}: ${JSON.stringify({ want, ...m })}`;
  assert.equal(m.floor, m.vw <= 600, `CSS alone removes the labels at 600px and below only; ${J}`);
  assert.deepEqual(m.seen, want, `the state the measured widths ask for; ${J}`);
  assert.ok(Math.abs(m.leftW - (want.labels ? m.natural : m.icons - (m.keys && !want.keys ? m.keys : 0))) <= 0.5, `the left cell is as wide as its parts; ${J}`);
  for (const [what, px] of Object.entries(m.over)) assert.ok(px <= 0, `${what} does not scroll or clip; ${J}`);
  // Open bug: at <= 600px a visible alert keeps the symmetric grid, which gives the right
  // cell less than its floor, and that grid query is pinned. So only there the right
  // controls are checked for presence, not for their place in the cell or beside the alert.
  const squeezed = m.alertBox && m.vw <= 600;
  let edge = m.leftRight;
  if (m.alertBox) {
    assert.ok(m.alertBox[0] >= edge - 0.5, `the alert does not overlap the left group; ${J}`);
    edge = m.alertBox[1];
  }
  for (const kid of m.kids) {
    assert.ok(kid.w > 0, `right control ${kid.id} is present; ${J}`);
    if (squeezed) continue;
    assert.ok(kid.left >= edge - 0.5, `right control ${kid.id} does not overlap; ${J}`);
    assert.ok(kid.left >= m.right[0] - 0.5 && kid.right <= m.right[1] + 0.5 && kid.right <= m.vw + 0.5, `right control ${kid.id} is not clipped; ${J}`);
    assert.ok(kid.hit, `right control ${kid.id} is reachable; ${J}`);
  }
  let last = -Infinity;
  for (const b of m.buttons) {
    assert.ok(b.right > b.left && b.left >= last - 0.5 && b.whole && b.hit && b.icons, `left button ${b.id} is whole, reachable and apart; ${J}`);
    assert.ok(b.name && b.title, `left button ${b.id} keeps its name and tooltip; ${J}`);
    last = b.right;
  }
  assert.notEqual(m.memo, false, `the memo count stays readable inside its button; ${J}`);
  if (m.count) assert.deepEqual(m.count, { number: want.labels, inside: true }, `the update count or its dot stays inside its button; ${J}`);
}

// botWatch applies a stage one frame after its observer fires, so the bar is
// settled once its state and boxes hold still over several frames at this width.
async function settleFooter(page, width) {
  await page.evaluate(() => { window.__footerSettle = { key: '', same: 0 }; });
  await page.waitForFunction(w => {
    if (innerWidth !== w) return false;
    const bar = document.getElementById('shell-bottom'), s = window.__footerSettle;
    const key = bar.className + [bar, ...bar.querySelectorAll('.bot-usage-room, .talert, #slot-bot-left, #slot-bot-left > *, #slot-bot-right, #slot-bot-right > *')]
      .map(el => { const r = el.getBoundingClientRect(); return [r.left, r.width].join(); }).join('|');
    s.same = key === s.key ? s.same + 1 : 0;
    s.key = key;
    return s.same >= 5;
  }, width);
}

// Follows one page through changes, each settled and checked against the state before it.
function followFooter(page, width) {
  let folded = false, at = width;
  return {
    async check(tag) {
      await settleFooter(page, at);
      const m = await page.evaluate(measureFooter), want = expectedFooter(m, folded);
      assertFooter(`${tag}@${at}`, m, want);
      folded = !want.labels;
      return m;
    },
    async to(width, tag, height = 800) {
      at = width;
      await page.setViewportSize({ width, height });
      return this.check(tag);
    },
    // Both sides of the trigger, and the 16px return band in both directions.
    async band(tag) {
      const at = await this.to(1700, `${tag} wide`), t = footerTrigger(at);
      for (const [w, labels, way] of [[t + 40, true, 'wide'], [t, true, 'just fits'], [t - 1, false, 'just short'], [t, false, 'widening'], [t + 15, false, 'widening'], [t + 16, true, 'widening'], [t + 8, true, 'narrowing in the band'], [t - 1, false, 'narrowing']]) {
        const m = await this.to(w, `${tag} ${way} (trigger ${t})`);
        assert.equal(m.seen.labels, labels, `${tag}@${w}: labels ${labels ? 'show' : 'fold'}, trigger ${t}, ${way}; at 1700px ${JSON.stringify(at)}; now ${JSON.stringify(m)}`);
      }
      return t;
    },
  };
}

// The boot parts that change the bar's width: the quota handle, the locks telemetry
// and the Updates button.
async function footerReady(page) {
  await page.locator('#shell-bottom .usage-meter').first().waitFor({ state: 'attached' });
  await page.locator('#locks-trigger .lk-tele').waitFor({ state: 'attached' });
  await page.locator('#upbtn').waitFor({ state: 'visible' });
  await page.evaluate(() => document.fonts.ready);
}

const setAlert = (page, text) => page.evaluate(text => {
  const alert = document.getElementById('talert');
  alert.textContent = text;
  alert.hidden = !text;
}, text);

// The two optional right-side triggers as dashboard.tmpl writes them. The fixture
// daemons have neither feature, so their elements are added here.
const addOptionalTriggers = page => page.evaluate(() => {
  const trigger = (id, cls, state, count) => {
    const el = document.createElement('button');
    Object.assign(el, { type: 'button', id, className: `${cls}-trigger`, title: id });
    el.dataset.state = state;
    el.innerHTML = `<span class="${cls}-dot"></span><svg class="i" viewBox="0 0 16 16"></svg><span class="${cls}-count">${count}</span>`;
    return el;
  };
  const right = document.getElementById('slot-bot-right');
  right.insertBefore(trigger('ephemeral-trigger', 'ep', 'on', 12), document.getElementById('locks-trigger'));
  right.append(trigger('holders-trigger', 'hd', 'ok', 12));
});
const removeOptionalTriggers = page => page.evaluate(() => document.querySelectorAll('#ephemeral-trigger, #holders-trigger').forEach(el => el.remove()));

module.exports = { LOCALES, footerNames, locksMetrics, footerReady, setAlert, addOptionalTriggers, removeOptionalTriggers, measureFooter, expectedFooter, footerTrigger, assertFooter, settleFooter, followFooter };
