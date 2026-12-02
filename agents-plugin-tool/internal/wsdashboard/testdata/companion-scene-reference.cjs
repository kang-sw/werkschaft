// Serve the tracked reference without changing it or adding npm dependencies.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const { once } = require('node:events');
exports.captureReferences = async function(browser, captures, summary) {
  const root = path.resolve(__dirname, '../../../..');
  const mockup = 'ai-docs/assets/mockups/261201/companion-3d-scene-claude';
  const mime = { '.mjs': 'text/javascript', '.js': 'text/javascript',
    '.css': 'text/css', '.html': 'text/html', '.png': 'image/png' };
  const server = http.createServer((req, res) => {
    const pathname = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
    // Composite files are test artifacts; repository files remain read-only.
    const file = pathname.startsWith('/captures/') ?
      path.join(captures, path.basename(pathname)) : path.resolve(root, '.' + pathname);
    if (!file.startsWith(root + path.sep) && !file.startsWith(captures + path.sep)) {
      res.writeHead(403).end(); return;
    }
    fs.readFile(file, (error, bytes) => {
      if (error) { res.writeHead(404).end(); return; }
      res.writeHead(200, { 'Content-Type': mime[path.extname(file)] || 'application/octet-stream' });
      res.end(bytes);
    });
  });
  server.listen(0, '127.0.0.1'); await once(server, 'listening');
  const base = 'http://127.0.0.1:' + server.address().port;
  try {
    for (const scene of ['colosseum', 'moraine']) {
      for (const tod of ['day', 'golden', 'blue']) {
        const page = await browser.newPage({ viewport: { width: 1680, height: 960 }, deviceScaleFactor: 1 });
        const errors = [];
        page.on('pageerror', e => errors.push(e.message));
        try {
          await page.goto(base + '/' + mockup + '/index.html?layout=docked&scene=' +
            scene + '&tod=' + tod + '&hud=0&pr=1&autoride=0&elev=0');
          await page.waitForFunction(() => window.companionScene?.ready(), null, { timeout: 90000 });
          const bounds = await page.locator('#dock-slot').boundingBox();
          assert.equal(bounds.width, 240); assert.equal(bounds.height, 280);
          const reference = path.join(captures, scene + '-reference-' + tod + '.png');
          await page.screenshot({ path: reference, clip: bounds, animations: 'disabled' });
          summary.references.push(reference);
          assert.deepEqual(errors, []);
          const names = [scene + '-vrm1-' + tod + '.png', scene + '-vrm0-' + tod + '.png',
            path.basename(reference)];
          await page.setContent('<style>body{margin:0;background:#20242a;color:white;font:14px sans-serif}' +
            'main{display:flex;width:720px}figure{margin:0;width:240px}figcaption{height:28px;line-height:28px;text-align:center}' +
            'img{display:block;width:240px;height:280px}</style><main>' +
            names.map((name, i) => '<figure><figcaption>' + ['Live VRM 1.0', 'Live VRM 0.x', 'Reference'][i] +
              '</figcaption><img src="' + base + '/captures/' + name + '"></figure>').join('') + '</main>');
          await page.locator('img').evaluateAll(imgs => Promise.all(imgs.map(img => img.decode())));
          const composite = path.join(captures, scene + '-' + tod + '-composite.png');
          await page.locator('main').screenshot({ path: composite });
          summary.composites.push(composite);
        } finally { await page.close(); }
      }
    }
  } finally { await new Promise(resolve => server.close(resolve)); }
};
