'use strict';
// Diagnostic writes expose the active measured plan without reading geometry.
module.exports = () => {
  const col = document.getElementById('bcol');
  let proto = col;
  while (proto && !Object.getOwnPropertyDescriptor(proto, 'scrollTop')) proto = Object.getPrototypeOf(proto);
  const descriptor = Object.getOwnPropertyDescriptor(proto, 'scrollTop');
  window.__viewportWrites = [];
  const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetHeight");
  Object.defineProperty(HTMLElement.prototype, "offsetHeight", { configurable: true, get() {
    const h = height.get.call(this);
    if (this.matches("section.topic[data-topic]")) {
      window.__viewportWrites.push({ h, attrs: [...this.attributes].map(a => [a.name, a.value]), children: [...this.children].map(n => [n.tagName, n.className, n.children.length]),
        tab: document.querySelector(".dgrid")?.dataset.tab, free: col.hasAttribute("data-board-free"), paused: document.documentElement.hasAttribute("data-animation-paused") });
      if (window.__viewportWrites.length > 64) window.__viewportWrites.shift();
    }
    return h;
  } });
  Object.defineProperty(col, 'scrollTop', { configurable: true,
    get() { return descriptor.get.call(this); },
    set(value) {
      const p = window.WsBoardViewport.plan();
      window.__viewportWrites.push({ value, destination: p?.restoreOffset, origin: p?.boardOffset, restore: p?.batch?.restore, why: window.WsBoardScroll.last });
      if (window.__viewportWrites.length > 64) window.__viewportWrites.shift();
      descriptor.set.call(this, value);
    }
  });
};

// Read failure state only after the existing bounded readiness condition fails.
module.exports.mounted = async (f, page, id, context) => {
  try {
    await f.waitForFunction(id => document.documentElement.getAttribute('data-rid') === id &&
      ['READY', 'SUSPENDED'].includes(window.WsBoardViewport.phase()), id);
    if (await page.locator('#viewport').evaluate(n => n.style.display !== 'none')) {
      await f.evaluate(() => document.querySelector('#tabbar [data-tab="board"]').click());
      await f.waitForFunction(() => window.WsBoardViewport.phase() === 'READY');
      await f.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    } else require('node:assert/strict').equal(await f.evaluate(() => window.WsBoardViewport.phase()), 'SUSPENDED', 'hidden warm boot');
  } catch (error) {
    const state = await f.evaluate(() => ({ rid: document.documentElement.dataset.rid, path: location.pathname,
      phase: window.WsBoardViewport?.phase(), tab: document.querySelector('.dgrid')?.dataset.tab,
      free: window.WsBoardAnchor?.free(), cards: document.querySelectorAll('section.topic[data-topic]').length,
      session: window.WsSessionState?.(), messages: window.parent.msgs?.slice(-4) })).catch(e => ({ unavailable: e.message }));
    error.message += '\nMOUNT ' + JSON.stringify({ expected: id, ...context, state });
    throw error;
  }
};
