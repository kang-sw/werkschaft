const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, cookieName, cookieValue] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true, args: ['--no-sandbox'] });
  try {
    const context = await browser.newContext();
    await context.addCookies([{ name: cookieName, value: cookieValue, url: base }]);
    const page = await context.newPage();
    const response = await page.goto(base + '/dev/ems');
    assert.equal(response.status(), 200);
    assert.equal(response.headers()['referrer-policy'], 'same-origin');
    const postPromise = page.waitForRequest(r => r.method() === 'POST' && r.url() === base + '/dev/ems/revert');
    await page.getByRole('button', { name: 'Revert to embedded assets', exact: true }).click();
    const post = await postPromise;
    const headers = await post.allHeaders();
    assert.equal(headers.origin, new URL(base).origin, 'native form must send the same non-null Origin');
    await page.waitForURL(base + '/dev/ems?reverted=1');
    await page.getByText('Reverted to embedded assets.', { exact: true }).waitFor();
    const status = await page.request.get(base + '/api/dev/live-source');
    assert.equal((await status.json()).active, false);
    console.log('EMS native POST Origin and embedded recovery passed');
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
