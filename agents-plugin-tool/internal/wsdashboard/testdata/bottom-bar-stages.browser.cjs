// Run by TestIdeShellPhase2BottomBarJS/botWatchStages: the real bottom-bar CSS and
// rail.js on a static bar. The expected stage comes from WsRail.botFit, which tries
// the stages with real layouts; the live watcher must pick the same one from sizes.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');

const meter = tag => `<span class="usage-meter"><span class="usage-wtag">${tag}</span><span class="qm"><i class="qm-track"></i></span><span class="usage-pct" aria-hidden="true">46%</span></span>`;
const quota = '<span class="usage-harness"><span class="usage-mark">C</span>' + meter('5h') + meter('wk') + '</span>';
const text = '<span class="usage-harness"><span class="usage-mark">R</span><span class="usage-column">' +
  '<span class="usage-current"><span class="usage-key">Bal</span><span class="usage-number">$4.12</span></span></span></span>';
// OpenRouter key slots: the source label is non-quota text, a status is not. The Antigravity label names a quota.
const slot = part => '<span class="usage-harness" data-or-key="k"><span class="usage-mark">R</span><span class="usage-group-label">Werk + Pi · Default</span>' + part + '</span>';
const slots = quota.replace('</span>', '</span><span class="usage-group-label">Claude/GPT</span>') + quota +
  slot('<span class="usage-column"><span class="usage-current"><span class="usage-key">Bal</span><span class="usage-number">$4.12</span></span></span>') +
  slot('<span class="usage-empty">Key rejected</span>');
const markup = ({ handle = quota + quota + text, pad = 120, count = '', update = true, alert = '' }) =>
  '<!doctype html><div class="shell-bottom" id="shell-bottom">' +
  `<div class="bot-left" id="slot-bot-left"><span style="flex:none;width:${pad}px">Home</span>` +
  `<button class="bot-btn up-toggle" id="upbtn" title="Updates" aria-label="Updates"${update ? '' : ' hidden'}>` +
  '<svg class="i" viewBox="0 0 24 24"></svg><span class="bot-lbl">Updates</span>' +
  `<span class="up-cnt" id="upcnt"${count ? '' : ' hidden'}>${count}</span></button></div>` +
  `<div class="bot-center"><span class="talert" id="talert"${alert ? '' : ' hidden'}>${alert}</span></div>` +
  '<div class="bot-right" id="slot-bot-right"><button class="usage-toggle"><span class="usage-mini">%</span>' + handle +
  '</button><span style="flex:none">Locks</span></div></div>';

// Page side: the oracle stage, the live state and its geometry faults.
function helpers() {
  const STAGES = ['bu-compact', 'bu-upicon', 'bu-percent', 'bu'];
  const bar = () => document.getElementById('shell-bottom');
  const stageOf = el => {
    const on = STAGES.map(c => el.classList.contains(c)), n = on.filter(Boolean).length;
    return on.every((v, i) => v === i < n) ? n : 'not cumulative: ' + el.className;
  };
  window.T = {
    stage: () => stageOf(bar()),
    size: w => { bar().style.right = 'auto'; bar().style.width = w + 'px'; },
    oracle() {
      const saved = bar().className;
      window.WsRail.botFit(bar(), window);
      // botFit takes a right cell squeezed to nothing for an unrendered one.
      const squeezed = document.getElementById('slot-bot-right').getBoundingClientRect().width === 0;
      const stage = squeezed ? STAGES.length : stageOf(bar());
      bar().className = saved;
      return stage;
    },
    // Oracle stage per width, from wide to narrow; the watcher only sees the final width.
    sweep(from, to) {
      const saved = bar().style.cssText, out = [];
      for (let w = from; w >= to; w--) { this.size(w); out.push([w, this.oracle()]); }
      bar().style.cssText = saved;
      return out;
    },
    faults() {
      const stage = this.stage(), out = [], near = (a, b) => Math.abs(a - b) < 0.5;
      const right = document.getElementById('slot-bot-right'), left = document.getElementById('slot-bot-left');
      const toggle = right.querySelector('.usage-toggle'), up = document.getElementById('upbtn'), count = document.getElementById('upcnt');
      const r = right.getBoundingClientRect(), t = toggle.getBoundingClientRect(), u = up.getBoundingClientRect();
      const hidden = el => getComputedStyle(el).visibility === 'hidden' && el.getBoundingClientRect().width > 0;
      if (stage < 4 && (t.left < r.left - 0.5 || t.right > r.right + 0.5)) out.push('handle leaves the right cell');
      // The mini trigger clips the whole handle, so there only the cells count.
      for (const el of stage < 4 ? [right, left, toggle, up] : [right, left, up]) if (el.scrollWidth > el.clientWidth + 1) out.push((el.id || el.className) + ' scrolls');
      for (const qm of toggle.querySelectorAll('.qm')) {
        if (!near(qm.getBoundingClientRect().width, stage ? 36 : 56)) out.push('meter width');
        if (hidden(qm) !== stage >= 3) out.push('meter');
      }
      for (const pct of toggle.querySelectorAll('.usage-pct')) {
        const p = pct.getBoundingClientRect(), tag = pct.parentNode.querySelector('.usage-wtag').getBoundingClientRect();
        if (!(p.width > 0) || hidden(pct) !== (stage !== 3)) out.push('percentage');
        if (stage === 3 && (p.left < tag.right || p.right > t.right)) out.push('percentage place');
      }
      for (const col of toggle.querySelectorAll('.usage-column')) if (hidden(col) !== stage >= 1) out.push('non-quota text');
      for (const label of toggle.querySelectorAll('.usage-group-label')) {
        if (hidden(label) !== stage >= (label.parentNode.hasAttribute('data-or-key') ? 1 : 4)) out.push('group label ' + label.textContent);
      }
      for (const status of toggle.querySelectorAll('.usage-empty')) if (hidden(status) !== stage >= 4) out.push('status text');
      if (up.title !== 'Updates' || up.getAttribute('aria-label') !== 'Updates') out.push('button name');
      if (!up.hidden) {
        const label = up.querySelector('.bot-lbl'), css = getComputedStyle(label).display === 'none';
        if (!css && hidden(label) !== stage >= 2) out.push('label');
        if (near(u.width, 22) !== (css || stage >= 2)) out.push('button width ' + u.width);
        if (!count.hidden && stage >= 2 && !css) {
          const dot = getComputedStyle(count, '::after'), c = count.getBoundingClientRect();
          if (dot.visibility !== 'visible' || dot.width !== '5px' || !near(u.right - c.right, 3) || !near(c.top - u.top, 3)) out.push('count dot');
        }
      }
      return out;
    },
    // Class changes over rendered frames: a causal barrier, not a sleep.
    flips: () => new Promise(resolve => {
      const seen = [], mo = new MutationObserver(recs => recs.forEach(rec => seen.push(rec.oldValue + ' -> ' + bar().className)));
      mo.observe(bar(), { attributes: true, attributeFilter: ['class'], attributeOldValue: true });
      let frames = 0;
      const tick = () => {
        if (++frames < 12) { requestAnimationFrame(tick); return; }
        mo.disconnect();
        resolve(seen);
      };
      requestAnimationFrame(tick);
    }),
  };
}

const LONG_ALERT = 'Approval waiting for a tool call';
const cases = [
  { name: 'base', stages: [0, 1, 2, 3, 4] },
  { name: 'count', count: '12', stages: [0, 1, 2, 3, 4] },
  { name: 'used up', handle: (quota + quota + text).replaceAll('46%', '100%'), stages: [0, 1, 2, 3, 4] },
  { name: 'OpenRouter key slots', handle: slots, stages: [0, 1, 2, 3, 4] },
  // Percentages no narrower than the compact meter give nothing back: passed over.
  { name: 'percentages as wide as the meters', css: '.shell-bottom .usage-pct { width: 36px; }', stages: [0, 1, 2, 4] },
  { name: 'percentages wider than the meters', css: '.shell-bottom .usage-pct { font-size: 24px; }', stages: [0, 1, 2, 4] },
  { name: 'hidden Updates button', update: false, stages: [0, 1, 3, 4] },
  { name: 'non-quota text only', handle: text, stages: [0, 1, 2, 4] },
  // Symmetric grid: the label helps the right cell only while the left one is the wider side.
  { name: 'alert, wide left cell', alert: LONG_ALERT, pad: 420, stages: [0, 1, 2, 3, 4] },
  { name: 'alert, narrow left cell', alert: LONG_ALERT, pad: 20, stages: [0, 1, 3, 4] },
  // CSS already folds the label at this viewport width.
  { name: 'icon-only viewport', viewport: 560, pad: 20, handle: quota + text, stages: [0, 1, 3, 4] },
];

async function run() {
  const browser = await chromium.launch({ headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? { executablePath: process.env.WS_CHROMIUM_EXECUTABLE } : {}) });
  try {
    const page = await browser.newPage({ viewport: { width: 1400, height: 400 } });
    applyDefaultTimeouts(page);
    const load = async opts => {
      await page.setViewportSize({ width: opts.viewport || 1400, height: 400 });
      await page.setContent(markup(opts));
      for (const file of ['dashboard-ide-shell.css', 'dashboard-ide-shell-handles.css', 'usage.css']) {
        await page.addStyleTag({ content: readAssetSource('wsdashboard', file) });
      }
      if (opts.css) await page.addStyleTag({ content: opts.css });
      await page.addScriptTag({ content: readAssetSource('wswhiteboard', 'layout-phase.js') });
      await page.addScriptTag({ content: readAssetSource('wsdashboard', 'rail.js') });
      await page.evaluate(helpers);
      await page.evaluate(() => window.WsRail.botWatch(document.getElementById('shell-bottom'), window));
    };
    // The watcher reaches the oracle's stage, stays there and leaves the bar intact.
    const settle = async (label, want) => {
      const oracle = await page.evaluate(() => window.T.oracle());
      if (want !== undefined) assert.equal(oracle, want, `${label}: botFit stage`);
      try {
        await page.waitForFunction(stage => window.T.stage() === stage, oracle);
      } catch (error) {
        throw new Error(`${label}: botWatch stays at ${await page.evaluate(() => window.T.stage())}, botFit says ${oracle}`, { cause: error });
      }
      assert.deepEqual(await page.evaluate(() => window.T.flips()), [], `${label}: classes flip`);
      assert.equal(await page.evaluate(() => window.T.stage()), oracle, `${label}: stage holds`);
      assert.deepEqual(await page.evaluate(() => window.T.faults()), [], `${label}: geometry at stage ${oracle}`);
      return oracle;
    };
    const size = w => page.evaluate(width => window.T.size(width), w);

    for (const c of cases) {
      await load(c);
      const widest = c.viewport || 1400;
      const sweep = await page.evaluate(([from, to]) => window.T.sweep(from, to), [widest, c.viewport ? 120 : 240]);
      assert.deepEqual([...new Set(sweep.map(s => s[1]))], c.stages, `${c.name}: stages from wide to narrow`);
      const edges = sweep.slice(1).flatMap(([w, stage], i) => stage === sweep[i][1] ? [] : [[w, stage, sweep[i][1]]]);
      assert.equal(edges.length, c.stages.length - 1, `${c.name}: one boundary per stage (${JSON.stringify(edges)})`);
      for (const [w, below, above] of edges) {
        // Both sides of the boundary, reached from either direction.
        await size(w + 1); await settle(`${c.name} ${w + 1}px`, above);
        await size(w); await settle(`${c.name} ${w}px`, below);
        await size(w + 1); await settle(`${c.name} ${w + 1}px again`, above);
      }
      // Straight from the narrowest bar back to the full handle.
      await size(sweep.at(-1)[0]); await settle(`${c.name} narrowest`, 4);
      await size(widest); await settle(`${c.name} restored`, 0);
    }

    // Live changes at a fixed width: count, label, hidden button and alert.
    await load({});
    const sweep = await page.evaluate(() => window.T.sweep(1400, 240));
    const last = stage => sweep.filter(s => s[1] === stage).at(-1)[0];
    await size(last(1)); await settle('live: compact with label', 1);
    await page.evaluate(() => { const el = document.getElementById('upcnt'); el.textContent = '3'; el.hidden = false; });
    await settle('live: count shown', 2);
    await page.evaluate(() => { document.getElementById('upcnt').hidden = true; });
    await settle('live: count cleared', 1);
    await page.evaluate(() => { document.querySelector('#upbtn .bot-lbl').textContent = 'Aktualisierungen'; });
    await settle('live: longer label', 2);
    await page.evaluate(() => { document.querySelector('#upbtn .bot-lbl').textContent = 'Updates'; });
    await settle('live: label restored', 1);
    await size(last(2)); await settle('live: folded label', 2);
    await page.evaluate(() => { document.getElementById('upbtn').hidden = true; });
    await settle('live: button hidden', 1);
    await page.evaluate(() => { document.getElementById('upbtn').hidden = false; });
    await settle('live: button shown', 2);
    const value = text => page.evaluate(v => { document.querySelectorAll('.usage-pct').forEach(el => { el.textContent = v; }); }, text);
    await size(last(3)); await settle('live: percentages', 3);
    await value('100%'); await settle('live: wider percentages', 4);
    await value('46%'); await settle('live: percentages restored', 3);
    await size(last(0)); await settle('live: full handle', 0);
    await page.evaluate(value => { const el = document.getElementById('talert'); el.textContent = value; el.hidden = false; }, LONG_ALERT);
    assert.ok(await settle('live: alert shown') > 0, 'live: the alert takes room from the handle');
    await page.evaluate(() => { const el = document.getElementById('talert'); el.textContent = ''; el.hidden = true; });
    await settle('live: alert cleared', 0);
  } finally { await browser.close(); }
}

module.exports = { run };
