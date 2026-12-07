// Legacy records render in memory without a mount write (2767). Persisted
// readers stay separate so later user-action assertions still verify saves.
function readDomPages(want) {
  const pages = [...document.querySelectorAll('#bgal .gal-page[data-session-page]:not(.gal-plus)')]
    .map(p => [...p.querySelectorAll('.gal-pane[data-ref]')].map(n => n.getAttribute('data-ref').slice(2)));
  return want ? JSON.stringify(pages) === JSON.stringify(want) : pages;
}
async function domPages(page) { return page.evaluate(readDomPages); }
async function expectDomPages(page, want, what) {
  try {
    await page.waitForFunction(readDomPages, want, { timeout: 8000 });
  } catch (error) {
    const state = await page.evaluate(() => ({ record: window.__gal.rec(), cursor: window.WsCards.cursor() }));
    throw new Error(what + ': ' + JSON.stringify({ pages: await domPages(page), ...state }), { cause: error });
  }
}
module.exports = { domPages, expectDomPages };
