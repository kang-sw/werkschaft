// Run by TestLocksTimelineDOMMeasureBrowser against the real /api/locks view.
// argv: <base>
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base] = process.argv.slice(2);
if (!base) throw new Error('missing fixture base URL');

async function nextFrame(page) {
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(resolve)));
}

async function switchWindow(page, hours) {
  const elapsed = await page.evaluate(async h => {
    const button = document.querySelector(`.lk-seg-btn[data-window-hours="${h}"]`);
    if (!button) throw new Error(`missing ${h}h timeline preset`);
    const start = performance.now();
    button.click();
    await new Promise(resolve => requestAnimationFrame(resolve));
    return performance.now() - start;
  }, hours);
  await page.waitForFunction(h => {
    const pressed = document.querySelector(`.lk-seg-btn[data-window-hours="${h}"]`);
    return pressed && pressed.getAttribute('aria-pressed') === 'true';
  }, hours);
  await nextFrame(page);
  return elapsed;
}

function historyBars(page) {
  return page.locator('.lk-bar.is-hist').count();
}

async function foldHosts(page, expanded) {
  const hosts = await page.locator(`.lk-retired-fold[aria-expanded="${expanded ? 'false' : 'true'}"]`).evaluateAll(
    nodes => nodes.map(node => node.getAttribute('data-host')),
  );
  for (const host of hosts) {
    await page.locator(`.lk-retired-fold[data-host="${host}"]`).click();
  }
  await page.waitForFunction(want => [...document.querySelectorAll('.lk-retired-fold')].every(
    fold => fold.getAttribute('aria-expanded') === String(want),
  ), expanded);
}

async function main() {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark' });
  const page = await context.newPage();
  const pageErrors = [];
  page.on('pageerror', error => pageErrors.push(error.message));
  try {
    await page.goto(base + '/s/livesession');
    await page.locator('#locks-trigger').waitFor();
    await page.locator('#locks-trigger').click();
    await page.locator('#lk-modal').waitFor();
    await page.locator('.lk-host-group').first().waitFor();
    await page.waitForFunction(() => document.querySelectorAll('.lk-slot-row').length > 0);
    const seededHistory = await page.evaluate(async () => (await (await fetch('/api/locks')).json()).history.length);
    if (seededHistory !== 10000) throw new Error(`expected 10000 history entries, got ${seededHistory}`);

    const render7d = await switchWindow(page, 168);
    const bars7dCollapsed = await historyBars(page);
    await foldHosts(page, true);
    const bars7dExpanded = await historyBars(page);
    const timelineElements7dExpanded = await page.locator('#lk-tl-scroll *').count();

    await foldHosts(page, false);
    const render48h = await switchWindow(page, 48);
    const bars48hCollapsed = await historyBars(page);

    console.log(`MEASURE bars_7d_collapsed=${bars7dCollapsed}`);
    console.log(`MEASURE bars_7d_expanded=${bars7dExpanded}`);
    console.log(`MEASURE timeline_elements_7d_expanded=${timelineElements7dExpanded}`);
    console.log(`MEASURE render_7d_ms=${render7d.toFixed(3)}`);
    console.log(`MEASURE render_48h_ms=${render48h.toFixed(3)}`);
    console.log(`MEASURE bars_48h_collapsed=${bars48hCollapsed}`);
    if (pageErrors.length) throw new Error(`page errors: ${pageErrors.join('; ')}`);
  } finally {
    await context.close();
    await browser.close();
  }
}

main().catch(error => {
  console.error(error.stack || error);
  process.exitCode = 1;
});
