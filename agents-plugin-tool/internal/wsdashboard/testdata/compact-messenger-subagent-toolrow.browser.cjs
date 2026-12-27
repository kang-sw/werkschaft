// Playwright regression for two Companion Messenger (`?frame=1&compact=1`,
// :root[data-compact="1"]) bugs, on a static page that assembles the real
// stylesheet bundle (no daemon):
//  1. the subagent island (.agisland) collapsed to a clipped sliver because the
//     compact CSS overrode its JS-measured width/height/padding;
//  2. flat tool rows and turn footers keep readable content and tokens
//     inside the narrow pane.
// Run: WS_PLAYWRIGHT_MODULE=<abs playwright> node testdata/compact-messenger-subagent-toolrow.browser.cjs [shots-dir]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');

const shots = process.argv[2] || '';
const CSS = [readAssetSource('wswhiteboard', 'page.css'), readAssetSource('wsdashboard', 'dashboard.css')].join('\n');
const SPRITE = '<svg width="0" height="0" style="position:absolute"><symbol id="i-check" viewBox="0 0 16 16"><path d="M3 8l3 3 7-7" fill="none" stroke="currentColor" stroke-width="2"/></symbol><symbol id="i-chev" viewBox="0 0 16 16"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="2"/></symbol></svg>';
const icon = n => `<svg class="i" aria-hidden="true"><use href="#i-${n}"></use></svg>`;

function hudNodes(n) {
  let s = '';
  for (let i = 0; i < n; i++) s += `<span style="display:inline-block;width:24px;height:24px;margin:0 4px;border-radius:50%;background:var(--wb-primary)"></span>`;
  return s;
}

function html(theme, mode) {
  const agents = [1, 2, 3, 4].map(i => `<div class="agent agp-card agp-d1 running"><details data-key="agent-${i}"><summary class="agp-sum"><span class="agp-r1"><span class="aname agp-label">agent-${i} · running a long descriptive subagent task name that must not overflow</span></span></summary></details></div>`).join('');
  return `<!doctype html><html data-theme="${theme}" data-compact="1" data-frame="1"><head><meta charset="utf-8"><style>${CSS}
  html,body{margin:0;height:100%;background:var(--wb-bg);color:var(--wb-fg)}</style></head><body class="dash live">${SPRITE}
  <div class="dgrid live" id="grid" style="width:380px;height:620px;position:relative;display:flex;flex-direction:column">
   <div class="convo-shell">
   <div class="agisland agp-has-run" id="agisland" data-mode="${mode}">
    <div class="agcompact" id="agcompact"><div class="hud-tree-scroll"><div class="hud-canvas" style="display:inline-block;line-height:0">${hudNodes(4)}</div></div></div>
    <div class="agpop" id="agpop"${mode === 'full' ? '' : ' hidden'}><div class="r-tree" id="r-tree"><div class="agp-hd"><span class="agp-title"><span>Agents</span></span></div><div class="agp-body"><section class="tgroup run agp-sec">${agents}</section></div></div></div>
   </div>
   <div class="convo" id="convo" style="flex:1;overflow:auto;padding:40px 8px 0"><div class="conv">
    <div class="au-tools" data-entry="001" data-key="tools-001"><ol class="au-calls"><li><details class="au-call-details" data-key="call-compact"><summary class="conv-row au-row au-done" data-call="compact" data-sumi="tool"><span class="row-icon au-mk">${icon('check')}</span><span class="row-content trace-content"><span class="au-tool" title="Read">Read</span><span class="au-args au-pv">a long descriptive tool argument to truncate inside a compact pane</span></span><span class="row-time au-right"><span class="au-dur">2m 14s</span><span class="au-tok">+48k</span></span></summary><div class="conv-audit-items"></div></details></li></ol></div>
    <details class="turnline" data-entry="002" data-key="turn-002" data-conv-turn="1" data-turn-tok="48200"><summary class="conv-row"><span class="row-icon">${icon('check')}</span><span class="row-content">Worked for 2m 14s <span class="turn-tok">+48.2k tok</span></span><span class="row-time">15:11</span><span class="row-chevron">${icon('chev')}</span></summary><div class="conv-audit-items"></div></details>

   </div></div>
   </div>
  </div></body></html>`;
}

// Mirrors dashboard-composer-status.js: compact -> HUD box + padding inline;
// full -> no inline box (agFullBox): the island is a CSS column, the strip
// then the panel at --agp-w (560px default) within the pane.
async function applyJsBox(page, mode) {
  await page.evaluate(mode => {
    const isl = document.getElementById('agisland');
    if (mode === 'compact') {
      const c = document.querySelector('.hud-canvas').getBoundingClientRect();
      const avail = Math.floor(document.getElementById('convo').getBoundingClientRect().width) - 16;
      const w = Math.min(Math.ceil(c.width) + 16, avail), h = Math.ceil(c.height) + 12;
      isl.style.setProperty('--ag-cw', w + 'px'); isl.style.setProperty('--ag-ch', h + 'px');
      isl.style.width = w + 'px'; isl.style.height = h + 'px';
    } else {
      isl.style.width = ''; isl.style.height = '';
    }
  }, mode);
  await page.waitForTimeout(250);
}

async function run(theme) {
  const browser = await chromium.launch();
  const errors = [];
  try {
    for (const mode of ['compact', 'full']) {
      for (const width of [340, 400, 540]) { // panes of 320 / 380 / 520px
        const page = await browser.newPage({ viewport: { width, height: 700 } });
        page.on('pageerror', e => errors.push('pageerror: ' + e.message));
        await page.setContent(html(theme, mode));
        await page.evaluate(w => { document.getElementById('grid').style.width = w + 'px'; }, width - 20);
        await applyJsBox(page, mode);
        const m = await page.evaluate(() => {
          const r = el => el.getBoundingClientRect(), g = r(document.getElementById('grid')), i = r(document.getElementById('agisland'));
          const pop = r(document.getElementById('agpop')), ci = document.getElementById('agisland');
          return { g: { l: g.left, r: g.right, t: g.top, b: g.bottom }, i: { l: i.left, r: i.right, t: i.top, b: i.bottom, w: i.width, h: i.height },
            pop: { w: pop.width, r: pop.right, l: pop.left, b: pop.bottom }, scrollW: ci.scrollWidth, clientW: ci.clientWidth,
            popOverflow: document.getElementById('agpop').scrollWidth > document.getElementById('agpop').clientWidth + 1 };
        });
        assert.ok(m.i.w >= 60 && m.i.h >= 28, `${mode}/${width}/${theme} island has a readable box: ${JSON.stringify(m.i)}`);
        assert.ok(m.i.l >= m.g.l && m.i.r <= m.g.r + 0.5 && m.i.t >= m.g.t && m.i.b <= m.g.b, `${mode}/${width} island stays inside the pane: ${JSON.stringify(m)}`);
        if (mode === 'compact') {
          assert.ok(m.i.w >= 130, `compact HUD keeps its measured width, got ${m.i.w}`);
          assert.ok(m.scrollW <= m.clientW + 1, 'compact HUD not clipped horizontally');
        } else {
          assert.ok(m.pop.w >= 280 && m.pop.r <= m.i.r + 0.5 && m.pop.l >= m.i.l - 0.5, `full popover fits the island: ${JSON.stringify(m)}`);
          assert.ok(!m.popOverflow, 'full popover has no horizontal overflow');
          assert.ok(m.i.w <= width - 20 - 16 + 0.5, 'full popover fits the compact pane');
          // The panel takes the CSS width (560px, shrunk to the pane) with no
          // script measuring, and hangs below the strip.
          const col = await page.evaluate(() => {
            const r = el => el.getBoundingClientRect(), pop = r(document.getElementById('agpop')), strip = r(document.getElementById('agcompact'));
            return { popW: pop.width, popT: pop.top, stripB: strip.bottom, stripW: strip.width };
          });
          assert.ok(Math.abs(col.popW - Math.min(560, width - 20 - 16)) < 1, `the panel is min(560px, pane - 16px): ${JSON.stringify(col)}`);
          assert.ok(col.stripW > 0 && col.popT >= col.stripB - 0.5, `the panel hangs below the strip: ${JSON.stringify(col)}`);
        }
        if (mode === 'compact') {
          // a wide HUD stays clamped inside the pane, also while hovered
          await page.evaluate(n => { document.querySelector('.hud-canvas').innerHTML = n; }, hudNodes(16));
          await page.evaluate(() => { const i = document.getElementById('agisland'); i.style.width = ''; i.style.height = ''; });
          await applyJsBox(page, 'compact');
          await page.hover('#agisland');
          await page.waitForTimeout(250);
          const hv = await page.evaluate(() => { const g = document.getElementById('grid').getBoundingClientRect(), i = document.getElementById('agisland').getBoundingClientRect(); return { gl: g.left, gr: g.right, il: i.left, ir: i.right }; });
          assert.ok(hv.il >= hv.gl && hv.ir <= hv.gr + 0.5, `hovered wide HUD stays in the pane: ${JSON.stringify(hv)}`);
          await page.mouse.move(0, 690);
          await page.evaluate(n => { document.querySelector('.hud-canvas').innerHTML = n; }, hudNodes(4));
          await page.evaluate(() => { const i = document.getElementById('agisland'); i.style.width = ''; i.style.height = ''; });
          await applyJsBox(page, 'compact');
        }
        if (width === 400 && theme === 'dark' && shots) {
          fs.mkdirSync(shots, { recursive: true });
          await page.screenshot({ path: path.join(shots, mode === 'compact' ? 'compact-subagent-pill.png' : 'compact-subagent-full.png') });
        }
        if (mode === 'compact') {
          const t = await page.evaluate(() => {
            const sum = document.querySelector('.turnline > summary'), c = sum.querySelector('.row-content'), r = el => el.getBoundingClientRect();
            return { sumW: r(sum).width, contentW: r(c).width, text: c.innerText, toolVisible: r(document.querySelector('.au-tool')).width > 0,
              tokVisible: r(sum.querySelector('.turn-tok')).width > 0, timeX: r(sum.querySelector('.row-time')).left, contentR: r(c).right,
              chevR: r(sum.querySelector('.row-chevron')).right, sumR: r(sum).right, cols: getComputedStyle(sum).gridTemplateColumns };
          });
          assert.ok(t.contentW >= 150, `turn footer content is readable (${JSON.stringify(t)})`);
          assert.match(t.text, /Worked for 2m 14s/);
          assert.ok(t.toolVisible, 'flat tool name stays visible');
          assert.ok(t.tokVisible, 'token total is visible');
          assert.ok(t.contentR <= t.timeX + 0.5, 'content does not run under the time');
          assert.ok(t.chevR <= t.sumR + 0.5, 'chevron stays inside the row');
          // idle hides the island in the compact frame
          await page.evaluate(() => document.getElementById('agisland').setAttribute('data-mode', 'idle'));
          assert.equal(await page.evaluate(() => getComputedStyle(document.getElementById('agisland')).display), 'none', 'idle island is hidden');
          await page.evaluate(() => document.getElementById('agisland').setAttribute('data-mode', 'compact'));
          if (width === 400 && theme === 'dark' && shots) await page.locator('.turnline').screenshot({ path: path.join(shots, 'compact-toolrow.png') });
        }
        await page.close();
      }
    }
  } finally { await browser.close(); }
  assert.deepEqual(errors, []);
}

(async () => { for (const theme of ['dark', 'light']) await run(theme); console.log('ok'); })().catch(e => { console.error(e); process.exit(1); });
