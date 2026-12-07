const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');

const root = path.join(__dirname, '..');
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
const css = read('../wswhiteboard/assets/page.css') + read('assets/dashboard-overview-agents.css');

const closeEnough = (actual, expected, label) => {
  assert.ok(Math.abs(actual - expected) <= 0.5, `${label}: got ${actual}, want ${expected} ±0.5px`);
};

(async () => {
  const browser = await chromium.launch({
    headless: true,
    executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined,
  });
  try {
    for (const deviceScaleFactor of [1, 1.25]) {
      const context = await browser.newContext({
        viewport: { width: 320, height: 120 },
        deviceScaleFactor,
      });
      try {
        const page = await context.newPage();
        await page.setContent(`<!doctype html><style>
          ${css}
          html, body { margin: 0; padding: 0; }
          .fixture { display: flex; align-items: center; height: 17px; }
        </style><div class="fixture"><span class="d-ov-status-dot" data-tone="running" data-spinning="true"></span></div>`);

        const geometry = await page.locator('.d-ov-status-dot[data-spinning="true"]').evaluate(dot => {
          const rect = dot.getBoundingClientRect();
          const style = getComputedStyle(dot);
          const after = getComputedStyle(dot, '::after');
          const inset = {
            left: parseFloat(after.left),
            right: parseFloat(after.right),
            top: parseFloat(after.top),
            bottom: parseFloat(after.bottom),
          };
          const ring = {
            left: rect.left + inset.left,
            top: rect.top + inset.top,
            width: rect.width - inset.left - inset.right,
            height: rect.height - inset.top - inset.bottom,
          };
          return {
            dpr: window.devicePixelRatio,
            dot: { left: rect.left, top: rect.top, width: rect.width, height: rect.height },
            ring,
            margin: parseFloat(style.margin),
            transform: style.transform,
            afterAnimation: after.animationName,
            afterInset: inset,
          };
        });

        assert.equal(geometry.dpr, deviceScaleFactor);
        closeEnough(geometry.dot.width, 6, `dot width at ${deviceScaleFactor}x`);
        closeEnough(geometry.dot.height, 6, `dot height at ${deviceScaleFactor}x`);
        closeEnough(geometry.margin, 1, `dot margin at ${deviceScaleFactor}x`);
        assert.notEqual(geometry.transform, 'none', `spinning dot must share a compositing origin at ${deviceScaleFactor}x`);
        assert.equal(geometry.afterAnimation, 'ws-step-rot');
        for (const edge of Object.values(geometry.afterInset)) closeEnough(edge, -4, `ring inset at ${deviceScaleFactor}x`);
        closeEnough(geometry.ring.width, 14, `ring width at ${deviceScaleFactor}x`);
        closeEnough(geometry.ring.height, 14, `ring height at ${deviceScaleFactor}x`);
        closeEnough(geometry.dot.left + geometry.dot.width / 2, geometry.ring.left + geometry.ring.width / 2, `horizontal center at ${deviceScaleFactor}x`);
        closeEnough(geometry.dot.top + geometry.dot.height / 2, geometry.ring.top + geometry.ring.height / 2, `vertical center at ${deviceScaleFactor}x`);
      } finally {
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
})();
