const { interruptPost } = require('./hold-gestures.cjs');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');

module.exports = async function visuals({ page, browser, cfg, input, open, query, miniFrame, control }) {
  if (!cfg.visualDir) return;
  fs.mkdirSync(cfg.visualDir, { recursive: true });
  const server = http.createServer((request, response) => {
    const relative = decodeURIComponent(new URL(request.url, 'http://localhost').pathname);
    const file = path.resolve(cfg.mockup, '.' + (relative === '/' ? '/index.html' : relative));
    if (!file.startsWith(path.resolve(cfg.mockup) + path.sep)) { response.writeHead(403).end(); return; }
    const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json' };
    response.setHeader('Content-Type', types[path.extname(file)] || 'application/octet-stream');
    const stream = fs.createReadStream(file);
    stream.on('error', () => response.writeHead(404).end());
    stream.pipe(response);
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const reference = await browser.newPage({ viewport: { width: 1280, height: 820 }, reducedMotion: 'reduce' });
  const save = async (tab, name) => tab.screenshot({ path: path.join(cfg.visualDir, name), animations: 'disabled' });
  const comparison = await browser.newPage({ viewport: { width: 2560, height: 820 } });
  const compare = async name => {
    const ref = await save(reference, `ref-${name}.png`);
    const live = await save(page, `impl-${name}.png`);
    await comparison.setContent(`<body style="margin:0;display:flex"><img src="data:image/png;base64,${ref.toString('base64')}"><img src="data:image/png;base64,${live.toString('base64')}"></body>`);
    await save(comparison, `reference-vs-live-${name}.png`);
  };
  try {
    await reference.goto(`http://127.0.0.1:${server.address().port}/`);
    await reference.locator('#cq').waitFor();
    for (const theme of ['light', 'dark']) {
      await reference.reload();
      await page.setViewportSize({ width: 1280, height: 820 });
      await page.context().addCookies([{ name: 'ws_dashboard_theme', value: theme, url: cfg.base }]);
      await page.goto(`${cfg.base}/s/${cfg.leadA}`);
      await page.waitForFunction(() => !!window.WsCommandModal && !!window.WsShellHost?.activeLead()?.win?.WsBoardPaletteBridge);
      await open();
      await page.locator('#command-modal-focus-trigger').evaluateAll(nodes => nodes.forEach(node => node.remove()));
      const transcript = await miniFrame();
      await transcript.locator('#convo').hover();
      await page.mouse.wheel(0, -10000);
      await transcript.locator('#convo').evaluate(node => { node.scrollTop = 0; node.dispatchEvent(new Event('scroll')); });
      await reference.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      await input.fill('Alpha');
      await page.locator('.cq-qstrip .cq-qitem').filter({ hasText: 'Alpha' }).first().waitFor();
      await reference.locator('#cc-in').fill('rig');
      await reference.locator('#quick .uc-item').first().waitFor();
      await compare(`${theme}-chat-quick`);
      await query('@ Alpha', 'Alpha');
      await reference.locator('#cc-in').fill('@ rig');
      await reference.locator('#slist .uc-item').filter({ hasText: /rig/i }).first().waitFor();
      await compare(`${theme}-prefix-search`);
      await input.fill('');
      await reference.locator('#cc-in').fill('');
      await page.locator('.cq .cc-harness').click();
      await reference.locator('#cc-harness').click();
      await page.locator('.cq-hpick').waitFor({ state: 'visible' });
      await reference.locator('#cc-pick').waitFor({ state: 'visible' });
      await save(page, `impl-${theme}-harness-picker.png`);
      await save(reference, `ref-${theme}-harness-picker.png`);
      await input.press('Escape');
      await reference.locator('#cc-in').press('Escape');
      await page.locator('.cq-digest-trigger').click();
      await page.locator('.cq-digest-input').fill('Visual acceptance digest');
      await page.locator('.cq-digest-acts .cq-btn-primary').click();
      await page.locator('.cq-confirm-card').waitFor();
      // Drive the approved UI through its adapter: a completed view/digest turn,
      // confirmed 1-click delivery, then a controlled streaming turn. The
      // stream barrier makes the running state reproducible without a timer.
      await reference.locator('#cc-in').fill('rig');
      await reference.locator('#cc-in').press('Enter');
      await reference.locator('#chat .wsview').last().waitFor();
      await reference.locator('#chat .dgbtn').last().click();
      await reference.locator('#chat .dg.sent').last().waitFor();
      await reference.evaluate(() => {
        const ask = window.CqApi.ask;
        window.CqApi.ask = async (...args) => {
          const response = await ask(...args);
          response.stream = chunk => {
            chunk('Streaming read-only context lookup');
            return new Promise(resolve => { window.__visualRelease = () => resolve({ aborted: false }); });
          };
          return response;
        };
      });
      await reference.locator('#cc-in').fill('Streaming read-only context lookup');
      await reference.locator('#cc-in').press('Enter');
      await reference.locator('#cc-send.is-stop').waitFor();
      await reference.waitForFunction(() => typeof window.__visualRelease === 'function');
      await input.fill('Streaming read-only context lookup');
      await Promise.all([
        page.waitForResponse(response => response.url().endsWith(`/s/${cfg.leadA}/mini-chat/send`) && response.status() === 200),
        input.press('Enter'),
      ]);
      await control('visual-stream', { rid: cfg.miniA, text: 'Streaming read-only context lookup' });
      await page.locator('.cq .ccomp[data-running="true"] .cc-stop').waitFor();
      const frame = await miniFrame();
      await frame.locator('.turnline:not([hidden])').first().waitFor();
      const viewSelector = '#r-entries .doc-frame[data-srcdoc*="Read-only workspace context verified."]';
      // History frames mount only near the transcript viewport. Locate this
      // turn's document before scrolling so an older mounted view cannot win.
      await frame.locator(viewSelector).last().scrollIntoViewIfNeeded();
      await frame.locator('#r-entries iframe.doc-frame[data-srcdoc*="Read-only workspace context verified."]').last().waitFor();
      await frame.frameLocator(viewSelector).last().getByText('Read-only workspace context verified.', { exact: false }).waitFor();
      await frame.waitForFunction(selector => {
        const views = document.querySelectorAll(selector);
        return views.length > 0 && views[views.length - 1].getBoundingClientRect().height >= 60;
      }, viewSelector);
      await frame.locator('#r-convlive').filter({ hasText: 'Streaming read-only context lookup' }).waitFor();
      await frame.locator('#convo').evaluate(node => {
        const views = node.querySelectorAll('#r-entries iframe.doc-frame');
        const view = views[views.length - 1];
        node.scrollTop += view.getBoundingClientRect().top - node.getBoundingClientRect().top - 90;
        node.dispatchEvent(new Event('scroll'));
      });
      await save(page, `impl-${theme}-running-stream-digest.png`);
      await save(reference, `ref-${theme}-running-stream-digest.png`);
      // Cancel the captured running state. Stop retains the interrupted durable
      // input, so resuming it may also admit the newly queued visual prompt.
      await interruptPost(page, '.cq .cc-stop', `/s/${cfg.leadA}/mini-chat/stop`);
      await page.waitForFunction(() => document.querySelector('.cq .ccomp')?.dataset.running !== 'true');
      await reference.evaluate(() => { window.__visualRelease(); delete window.__visualRelease; });
      await reference.locator('#cc-send:not(.is-stop)').waitFor();
    }
    await page.setViewportSize({ width: 1280, height: 900 });
    const desktop = await page.locator('.cq-modal').boundingBox();
    assert(Math.abs(desktop.y - 80) <= 2 && Math.abs(desktop.y + desktop.height - 820) <= 2, JSON.stringify(desktop));
    await page.setViewportSize({ width: 540, height: 760 });
    await reference.setViewportSize({ width: 540, height: 760 });
    await open();
    await input.fill('Alpha');
    await reference.locator('#cc-in').fill('rig');
    const bounds = async () => page.locator('.cq-modal, .cq-hpick:not([hidden])').evaluateAll(nodes => nodes.map(node => {
      const rect = node.getBoundingClientRect();
      return { left: rect.left, right: rect.right, bottom: rect.bottom, scrollWidth: node.scrollWidth, clientWidth: node.clientWidth };
    }));
    const check = async () => {
      for (const rect of await bounds()) {
        assert(rect.left >= 0 && rect.right <= 540 && rect.bottom <= 760, JSON.stringify(rect));
        assert(rect.scrollWidth <= rect.clientWidth, `no horizontal overflow ${JSON.stringify(rect)}`);
      }
    };
    const mobile = await page.locator('.cq-modal').boundingBox();
    assert(Math.abs(mobile.y - 10) <= 2 && Math.abs(mobile.y + mobile.height - 750) <= 2, JSON.stringify(mobile));
    await check();
    await save(page, 'impl-narrow.png');
    await save(reference, 'ref-narrow.png');
    await page.locator('.cq .cc-harness').click();
    await reference.locator('#cc-harness').click();
    await page.locator('.cq-hpick').waitFor({ state: 'visible' });
    await reference.locator('#cc-pick').waitFor({ state: 'visible' });
    await check();
    await save(page, 'impl-narrow-picker.png');
    await save(reference, 'ref-narrow-picker.png');
    console.log(`PASS visual captures and narrow geometry: ${cfg.visualDir}`);
  } finally {
    await comparison.close();
    await reference.close();
    await new Promise(resolve => server.close(resolve));
  }
};
