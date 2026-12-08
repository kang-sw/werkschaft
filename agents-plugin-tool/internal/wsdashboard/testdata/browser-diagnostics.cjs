// Browser acceptance diagnostics: preserve failing endpoints and frame state.
exports.observe = function observe(browser) {
  const createContext = browser.newContext.bind(browser);
  browser.newContext = async (...args) => {
    const context = await createContext(...args);
    context.on('response', async response => {
      if (response.status() < 400) return;
      let body;
      try { body = (await response.text()).slice(0, 2000); } catch (error) { body = String(error); }
      console.error('HTTP_FAILURE:', JSON.stringify({ url: response.url(), status: response.status(), body }));
    });
    context.on('requestfailed', request => {
      console.error('REQUEST_FAILURE:', request.url(), request.failure()?.errorText);
    });
    return context;
  };
};
exports.dump = async function dump(browser) {
  for (const context of browser.contexts()) {
    for (const page of context.pages()) {
      for (const frame of page.frames()) {
        try {
          const state = await frame.evaluate(() => ({
            title: document.title,
            text: document.body?.innerText.slice(0, 6000),
            entries: document.querySelector('#r-entries')?.outerHTML.slice(0, 6000),
          }));
          console.error('FRAME_FAILURE:', JSON.stringify({ url: frame.url(), ...state }));
        } catch (error) { console.error('FRAME_FAILURE:', frame.url(), String(error)); }
      }
    }
  }
};
