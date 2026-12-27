// Prove that the browser lane can run before it selects any test: resolve
// Playwright as internal/wstestutil/playwright.go does, then launch headless
// Chromium once. Stdout carries only the resolved module path; the shard
// runner's watchdog bounds the whole script.
const fs = require('node:fs');
const path = require('node:path');

function resolvePlaywright() {
  const explicit = process.env.WS_PLAYWRIGHT_MODULE;
  if (explicit) {
    const resolved = path.resolve(explicit);
    const info = fs.statSync(resolved, { throwIfNoEntry: false });
    if (!info || !(info.isDirectory() || info.isFile())) {
      throw new Error(`WS_PLAYWRIGHT_MODULE=${JSON.stringify(explicit)}: expected a package directory or wrapper file`);
    }
    return resolved;
  }
  for (const dir of (process.env.NODE_PATH || '').split(path.delimiter)) {
    if (!dir) continue;
    const candidate = path.resolve(dir, 'playwright');
    for (const marker of ['package.json', 'index.js']) {
      if (fs.statSync(path.join(candidate, marker), { throwIfNoEntry: false })?.isFile()) return candidate;
    }
  }
  throw new Error('Playwright unavailable: set WS_PLAYWRIGHT_MODULE or include playwright in NODE_PATH');
}

(async () => {
  const resolved = resolvePlaywright();
  const { chromium } = require(resolved);
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-mock-keychain', '--password-store=basic'],
  });
  try {
    const page = await browser.newPage();
    await page.close();
  } finally {
    await browser.close();
  }
  process.stdout.write(resolved + '\n');
})().catch(error => {
  console.error('browser preflight:', error);
  process.exitCode = 1;
});
