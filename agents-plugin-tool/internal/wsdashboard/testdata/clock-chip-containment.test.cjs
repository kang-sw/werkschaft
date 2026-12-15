const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const dashCss = readAssetSource('wsdashboard', 'dashboard.css');
const convCss = readAssetSource('wsdashboard', 'dashboard-conversation.css');
const dashJs = readAssetSource('wsdashboard', 'dashboard.js');
const timeFmtJs = readAssetSource('wsdashboard', 'dashboard-time-format.js');
const ticksJs = readAssetSource('wsdashboard', 'dashboard-ticks.js');

const start = dashJs.indexOf('  // --- times:');
const fmtEnd = dashJs.indexOf('  // A usage limit\'s pace:', start);
const fmtBlock = ticksJs.slice(0, ticksJs.indexOf('  function tickTimes')) + timeFmtJs + dashJs.slice(start, fmtEnd);

function loadLocales() {
  const dir = path.resolve(__dirname, '../../wsi18n/tables');
  return fs.readdirSync(dir)
    .filter(f => f.endsWith('.json'))
    .sort()
    .map(f => ({
      lang: f.replace(/\.json$/, ''),
      table: JSON.parse(fs.readFileSync(path.join(dir, f), 'utf8')),
    }));
}

function loadTimeContext(lang, table) {
  const ctx = {
    wsI18n: { lang },
    wsT: (key, ...args) => {
      const tmpl = table[key];
      if (tmpl == null) return key;
      return tmpl.replace(/\{(\d+)\}/g, (_, i) => String(args[Number(i)]));
    },
  };
  vm.createContext(ctx);
  vm.runInContext(fmtBlock, ctx);
  return ctx;
}

function extractCssRule(css, selectorPrefix) {
  const idx = css.indexOf(selectorPrefix);
  assert.ok(idx >= 0, `CSS must contain selector ${selectorPrefix}`);
  const open = css.indexOf('{', idx);
  const close = css.indexOf('}', open);
  return css.slice(open + 1, close);
}

test('duration chips keep rail containment while inline activity timers flow naturally', () => {
  const sinceRule = extractCssRule(dashCss, 'time.t[data-f="since"]');
  const actRule = extractCssRule(convCss, '.activity .act-t');

  for (const [label, body] of [['time.t[data-f="since"]', sinceRule]]) {
    assert.match(body, /display:\s*inline-block\b/, `${label} uses inline-block`);
    assert.match(body, /font-variant-numeric:\s*tabular-nums\b/, `${label} uses tabular-nums`);
    assert.match(body, /inline-size:\s*\d+(?:\.\d+)?ch\b/, `${label} sets fixed inline-size in ch`);
    assert.match(body, /block-size:\s*[^;]+;/, `${label} sets fixed block-size`);
    assert.match(body, /overflow:\s*clip\b/, `${label} clips overflow without scroll container`);
    assert.match(body, /contain:\s*size layout style\b/, `${label} uses full size layout style containment`);
  }

  assert.match(actRule, /font-variant-numeric:\s*tabular-nums\b/, '.activity .act-t uses tabular-nums');
  assert.match(actRule, /white-space:\s*nowrap\b/, '.activity .act-t keeps elapsed text on one line');
  assert.doesNotMatch(actRule, /(?:^|;)\s*(?:inline-size|width):/, '.activity .act-t does not set a fixed width');
  assert.doesNotMatch(actRule, /contain:[^;]*\bsize\b/, '.activity .act-t does not use size containment');

  const activityRule = extractCssRule(convCss, '.activity');
  assert.match(activityRule, /contain:\s*layout paint\b/, '.activity retains layout+paint containment');

  const relRule = extractCssRule(dashCss, 'time[data-f="ago"],');
  assert.match(relRule, /font-variant-numeric:\s*tabular-nums\b/);
  assert.match(relRule, /contain:\s*layout style\b/);
  assert.doesNotMatch(relRule, /inline-block/, 'relative formats keep existing display so ellipsis is preserved');
  assert.doesNotMatch(relRule, /contain:[^;]*\bsize\b/, 'relative formats do not assert fixed size containment');

  // Static/row-time column and static formats ('user', 'clock', 'dt') stay untouched by containment rules.
  const rowTimeRule = extractCssRule(convCss, '.conv-row > .row-time');
  assert.doesNotMatch(rowTimeRule, /contain:/);
  assert.doesNotMatch(dashCss, /\[data-f="(?:user|clock|dt)"\]/);
});

test('since inline-size in ch covers the longest bounded dur() rendering across all shipped locales', () => {
  // Natural bounded range for `since` durations: 0s through 99h 59m (< 100 hours,
  // covering 0s..59s, 1m 0s..59m 59s [7 chars], and 1h 0m..99h 59m [7 chars];
  // 8ch also accommodates 100h 0m..999h 59m [8 chars] and proportional 'm' width).
  const SEC = 1000;
  const MIN = 60 * SEC;
  const HOUR = 60 * MIN;
  const boundedSamplesMs = [
    0,
    59 * SEC,
    60 * SEC,
    59 * MIN + 59 * SEC,
    HOUR,
    99 * HOUR + 59 * MIN,
    999 * HOUR + 59 * MIN,
  ];

  const sinceBody = extractCssRule(dashCss, 'time.t[data-f="since"]');
  const sinceCh = Number(sinceBody.match(/inline-size:\s*(\d+(?:\.\d+)?)ch/)[1]);

  const locales = loadLocales();
  assert.ok(locales.length >= 11, 'expected all shipped locale tables');

  let maxLen = 0;
  for (const { lang, table } of locales) {
    const ctx = loadTimeContext(lang, table);
    for (const ms of boundedSamplesMs) {
      const rendered = ctx.dur(ms);
      if (rendered.length > maxLen) maxLen = rendered.length;
    }
  }
  assert.equal(maxLen, 8, 'longest bounded rendering up to 999h 59m is 8 chars ("999h 59m", while 59m 59s / 99h 59m are 7 chars)');
  assert.ok(sinceCh >= maxLen, `chosen inline-size (${sinceCh}ch) must be >= longest bounded rendering (${maxLen}ch) across all locales`);
});

test('fmtTime exposes full since duration in title and skips redundant DOM writes on unchanged ticks', () => {
  const ctx = loadTimeContext('en', {});
  const now = Date.UTC(2026, 11, 15, 12, 0, 0);
  const startMs = now - (1200 * 3600 + 15 * 60) * 1000; // 1200h 15m (exceeds 8ch clip box)

  let textWrites = 0;
  let titleWrites = 0;
  let textVal = '';
  let titleVal = '';
  const el = {
    attrs: { 'data-ms': String(startMs), 'data-f': 'since', 'data-tl': 'Current turn' },
    getAttribute(k) { return this.attrs[k] ?? null; },
    get textContent() { return textVal; },
    set textContent(v) { textWrites++; textVal = v; },
    get title() { return titleVal; },
    set title(v) { titleWrites++; titleVal = v; },
    wsFmt: undefined,
  };

  ctx.fmtTime(el, now);
  assert.equal(el.textContent, '1200h 15m');
  assert.ok(el.title.startsWith('1200h 15m · Current turn · '), `since title must include full clipped value: ${el.title}`);
  assert.deepEqual([textWrites, titleWrites], [1, 1]);

  // Same minute bucket -> 0 text and 0 title writes.
  ctx.fmtTime(el, now + 10 * 1000);
  assert.deepEqual([textWrites, titleWrites], [1, 1]);

  // Advancing into next minute updates both textContent and title.
  ctx.fmtTime(el, now + 60 * 1000);
  assert.equal(el.textContent, '1200h 16m');
  assert.ok(el.title.startsWith('1200h 16m · Current turn · '), `since title updates when duration changes: ${el.title}`);
  assert.deepEqual([textWrites, titleWrites], [2, 2]);
});
