'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { read, until } = require('./tasks-panel-probe.cjs');

const dir = process.env.WS_DOCKING_CAPTURES;
const cpu = '.tasks-metric[data-metric="cpu"]';

async function painted(f, action) {
  const before = await read(f);
  await action();
  await until(f, 'non-sample redraw', s => s.draws > before.draws && !s.pending);
  assert.deepEqual((await read(f)).starts, before.starts);
}

async function resize(f, column) {
  await painted(f, () => f.evaluate(width => {
    localStorage.setItem('ws.dashboard.bgal.w', String(width));
    WsCards.relayout({ syncPrefs: true });
  }, column));
  assert.equal(await f.evaluate(() => WsCards.galleryWidth()), column);
}

async function theme(f, mode) {
  const hash = () => f.locator('.tasks-chart').evaluate(c => {
    const bytes = c.getContext('2d').getImageData(0, 0, c.width, c.height).data;
    return bytes.reduce((h, b) => Math.imul(h ^ b, 16777619), 2166136261);
  });
  const before = await hash();
  await painted(f, () => f.evaluate(mode => { document.documentElement.dataset.theme = mode; }, mode));
  assert.notEqual(await hash(), before, 'theme changed chart pixels');
}

async function shot(tab, name) {
  if (dir) await tab.screenshot({ path: path.join(dir, 'tasks-' + name + '.png') });
}

async function widths(f, name) {
  const result = await f.evaluate(() => {
    const panel = document.querySelector('.tasks-panel');
    const search = panel.querySelector('.tasks-process-search input');
    const context = document.createElement('canvas').getContext('2d');
    context.font = getComputedStyle(search).font;
    const overflow = [];
    for (const el of panel.querySelectorAll('.tasks-process-filters,.tasks-process-filters h2,.tasks-process-filters h2 span,.tasks-process-notice,.tasks-process-detail,.tasks-stats,.tasks-metrics')) {
      if (el.clientWidth && el.scrollWidth > el.clientWidth + 1) {
        overflow.push([el.className || el.tagName, el.scrollWidth - el.clientWidth]);
      }
    }
    return { panel: panel.clientWidth, input: search.clientWidth, placeholder: Math.ceil(context.measureText(search.placeholder).width), overflow };
  });
  console.log(name, JSON.stringify(result));
}

// Exercise the real width preference, drawer handle, collapse control, and live
// theme observer even when the optional screenshot directory is unset.
async function layouts(f, transfer) {
  const tab = f.page();
  const select = f.locator('.tasks-process-row[data-pid="2710"] .tasks-process-name');
  await select.click();
  await f.locator('.tasks-process-detail').waitFor();
  const initial = await f.locator('html').getAttribute('data-theme');
  assert.equal(initial, 'dark');
  for (const mode of ['dark', 'light']) {
    if (mode !== initial) await theme(f, mode);
    await widths(f, mode + '-540');
    await shot(tab, mode + '-docked-540');
    await f.locator(cpu).click();
    await f.locator('.tasks-graph').waitFor({ state: 'hidden' });
    assert.equal(await f.locator('.tasks-split').isVisible(), false);
    await shot(tab, mode + '-collapsed-540');
    await painted(f, () => f.locator(cpu).click());
    await resize(f, 420);
    await widths(f, mode + '-420');
    await shot(tab, mode + '-compact-420');
    await resize(f, 540);
    await transfer(f, true);
    const grip = f.locator('.tasks-resize-handle');
    await f.waitForFunction(() => document.querySelector('.tasks-chart')?.width > 0);
    await shot(tab, mode + '-float');
    await painted(f, () => grip.press('ArrowLeft'));
    assert.equal(await f.evaluate(() => localStorage.getItem('ws.tasks.drawerWidth')), '560');
    // The gallery minimum is 350px. The anchored drawer supports a real
    // 320px content width, including the selected process detail.
    for (const width of [420, 320]) {
      const box = await grip.boundingBox();
      const current = Number(await grip.getAttribute('aria-valuenow'));
      await tab.mouse.move(box.x + box.width / 2, box.y + 90);
      await tab.mouse.down();
      await painted(f, async () => {
        await tab.mouse.move(box.x + box.width / 2 + current - width, box.y + 90, { steps: 3 });
        await tab.mouse.up();
      });
      assert.equal(await f.evaluate(() => localStorage.getItem('ws.tasks.drawerWidth')), String(width));
      await widths(f, mode + '-drawer-' + width);
      await shot(tab, mode + '-drawer-' + width);
    }
    await painted(f, () => grip.press('Home'));
    await transfer(f, false);
    await f.waitForFunction(() => document.querySelector('.tasks-chart')?.width > 0);
  }
  await theme(f, initial);
  await select.click();
  await f.locator('.tasks-process-detail').waitFor({ state: 'hidden' });
}

async function reference(browser) {
  if (!dir) return;
  const file = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261227/task-manager-panel/index.html');
  if (!fs.existsSync(file)) { console.log('reference unavailable', file); return; }
  const tab = await browser.newPage({ viewport: { width: 2560, height: 960 }, reducedMotion: 'reduce' });
  applyDefaultTimeouts(tab);
  await tab.goto(pathToFileURL(file).href);
  await tab.selectOption('#cores', '32');
  await tab.waitForFunction(() => document.querySelector('#stats').textContent.includes('32'));
  await tab.locator('#rows .name').first().click();
  await shot(tab, 'reference-docked-540');
  await tab.locator('#metrics [data-metric="0"]').click();
  await shot(tab, 'reference-collapsed-540');
  await tab.locator('#metrics [data-metric="0"]').click();
  await tab.selectOption('#mode', 'float');
  await tab.locator('#ecdrawer').waitFor();
  await shot(tab, 'reference-float');
  await tab.selectOption('#mode', 'dock');
  for (const width of [420, 320]) {
    await tab.setViewportSize({ width, height: 960 });
    await shot(tab, 'reference-compact-' + width);
  }
  await tab.close();
  console.log('captures', dir);
}

module.exports = { layouts, reference, painted };
