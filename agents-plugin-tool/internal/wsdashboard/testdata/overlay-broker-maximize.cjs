const assert = require('node:assert/strict');

// Run after the main fixture's card checks, with the current (noncompact for
// Studio/Shell) session. This helper owns its temporary nodes and route handlers.
module.exports = async function maximizeCoverage({ tab, session, hostFrame, whole, content, kind }) {
  const expanded = tab.locator('[data-ws-overlay-expanded]');
  const settled = () => tab.waitForFunction(() => !document.querySelector('[data-ws-overlay-expanded]'));
  const original = await hostFrame.boundingBox();
  const localOnly = async () => {
    assert.equal(await expanded.count(), 0, kind + ': Category C must stay local');
    assert.deepEqual(await hostFrame.boundingBox(), original);
    assert.equal(await tab.locator('.wsv-fullscreen, .icapsule-pop:visible, .wsm-pop:visible').count(), 0);
  };
  if (kind !== 'messenger') {
    const trigger = session.locator('.board-files').first();
    await trigger.evaluate(b => { b.focus(); b.click(); });
    await session.locator('.fpane[data-max]').waitFor();
    await expanded.waitFor();
    await whole(hostFrame);
    await session.locator('.fpane[data-max] .fq').waitFor();
    await hostFrame.focus();
    await tab.keyboard.press('Escape');
    await settled();
    await session.waitForFunction(() => !document.querySelector('.fpane[data-max]') &&
      document.activeElement.matches('.board-files'));
    assert.deepEqual(await hostFrame.boundingBox(), original);

    // Feed the actual Git graph and commit controllers, rather than constructing
    // a .gwin-back node (which would only test the maximize observer).
    const oid = '0123456789abcdef0123456789abcdef01234567';
    const commit = { oid, parents: [], subject: 'Overlay broker commit', message: 'Overlay broker commit',
      author: 'Fixture', authorEmail: 'fixture@example.test', authorTime: 1700000000000,
      committer: 'Fixture', committerEmail: 'fixture@example.test', commitTime: 1700000000000,
      col: 0, color: 0, refs: [], down: [], files: [] };
    const logPattern = '**/git/log*', commitPattern = '**/git/commit/' + oid;
    const logRoute = r => r.fulfill({ json: { commits: [commit], head: oid, width: 1, more: 0 } });
    const commitRoute = r => r.fulfill({ json: commit });
    await tab.route(logPattern, logRoute);
    await tab.route(commitPattern, commitRoute);
    try {
      await session.evaluate(() => window.WsCards.showSys('git'));
      const row = session.locator('.glr[data-i="0"]').first();
      try { await row.waitFor(); } catch (e) { console.error('GIT', kind, await session.locator('body').innerText()); throw e; }
      for (const close of ['button', 'escape']) {
        await row.evaluate(b => { b.focus(); b.click(); });
        const back = session.locator('.gwin-back:not([hidden])');
        await back.waitFor();
        await session.locator('#gwsubj').filter({ hasText: 'Overlay broker commit' }).waitFor();
        await expanded.waitFor();
        await whole(hostFrame);
        await whole(back);
        if (close === 'button') await back.locator('.gw-acts button').last().click();
        else {
          await hostFrame.focus();
          await tab.keyboard.press('Escape');
        }
        await settled();
        await session.waitForFunction(() => document.querySelector('.gwin-back').hidden &&
          document.activeElement.matches('.glr[data-i="0"]'));
        assert.deepEqual(await hostFrame.boundingBox(), original);
      }
    } finally {
      await tab.unroute(logPattern, logRoute);
      await tab.unroute(commitPattern, commitRoute);
    }
  }

  if (!(await session.locator('#convo').isVisible())) {
    await session.locator('#conv-sys-group [data-tab-id="main"], #tabbar [data-tab="convo"]').first().click();
  }

  // Anchored mention listbox: the production attach API deliberately supports
  // arbitrary textareas and caller-supplied candidate sources.
  await session.evaluate(() => {
    const input = document.createElement('textarea');
    input.id = 'broker-local-mention';
    Object.assign(input.style, { position: 'fixed', left: '24px', top: '120px', width: '180px', zIndex: '200' });
    document.body.append(input);
    window.brokerMention = window.wsMention.attach(input, {
      source(q, done) { done([{ path: 'local.js', dir: false }]); }
    });
    input.addEventListener('keydown', e => window.brokerMention.key(e));
  });
  try {
    await session.locator('#broker-local-mention').fill('@lo');
    await session.locator('.wsm-pop:visible').waitFor();
    await localOnly();
    const pop = await session.locator('.wsm-pop:visible').boundingBox();
    const frame = await hostFrame.boundingBox();
    assert(pop.x >= frame.x && pop.y >= frame.y && pop.x + pop.width <= frame.x + frame.width + 1);
    await session.locator('#broker-local-mention').press('Escape');
    await session.locator('.wsm-pop:visible').waitFor({ state: 'hidden' });
  } finally {
    await session.evaluate(() => {
      window.brokerMention.destroy(); delete window.brokerMention;
      document.querySelector('#broker-local-mention').remove();
    });
  }

  // Capsule triggers must live in an accepted conversation region.
  await session.evaluate(() => {
    const cap = document.createElement('button');
    cap.id = 'broker-local-capsule'; cap.dataset.icapsule = ''; cap.dataset.icapsuleClick = '';
    cap.textContent = 'Local capsule';
    const source = document.createElement('template');
    source.className = 'icapsule-source'; source.innerHTML = '<p>Local capsule detail</p>';
    cap.append(source);
    Object.assign(cap.style, { position: 'fixed', left: '24px', top: '160px', zIndex: '200' });
    document.querySelector('#r-entries .centries').append(cap);
  });
  try {
    await session.locator('#broker-local-capsule').evaluate(b => { getSelection()?.removeAllRanges(); b.focus(); b.click(); });
    await session.locator('.icapsule-pop:visible').waitFor();
    await localOnly();
    await session.locator('#broker-local-capsule').press('Escape');
    await session.locator('.icapsule-pop:visible').waitFor({ state: 'hidden' });
    await session.waitForFunction(() => document.activeElement.id === 'broker-local-capsule');
  } finally {
    await session.locator('#broker-local-capsule').evaluate(b => b.remove());
  }

  // Copy an authoritative source document into a local opaque frame and compile
  // real v:drawer/v:term controls; neither is a broker breakout owner.
  await session.evaluate(() => {
    const source = document.querySelector('iframe.doc-frame[srcdoc], .doc-frame[data-srcdoc]');
    const frame = document.createElement('iframe'); frame.id = 'broker-local-doc';
    frame.setAttribute('sandbox', 'allow-scripts');
    frame.srcdoc = source.getAttribute('srcdoc') || source.getAttribute('data-srcdoc');
    Object.assign(frame.style, {position:'fixed',left:'4px',top:'4px',width:'300px',height:'500px',zIndex:'300'});
    document.body.append(frame);
  });
  const doc = await content(session.locator('#broker-local-doc'));
  await doc.waitForFunction(() => !!window.WsView);
  await doc.evaluate(() => {
    const node = document.createElement('div'); node.id = 'broker-local-view'; document.body.append(node);
    window.brokerLocalView = window.WsView.mount(
      '<ws:view><v:drawer title="Local drawer">Drawer stays here</v:drawer>' +
      '<v:term title="Local term">Term stays here</v:term></ws:view>', node);
  });
  try {
    await doc.locator('#broker-local-view .wsv-drawer[data-ws-open="true"]').waitFor();
    await doc.locator('#broker-local-view .wsv-term-chip').click();
    await doc.locator('.wsv-term-popover:visible, .wsv-term-inline-card:visible').waitFor();
    await localOnly();
    assert.equal(await tab.locator('.wsv-drawer, .wsv-term-popover, .wsv-term-inline-card').count(), 0);
    await doc.locator('[data-term-close]:visible').click();
    await doc.locator('.wsv-term-popover:visible, .wsv-term-inline-card:visible').waitFor({ state: 'hidden' });
  } finally {
    await doc.evaluate(() => {
      window.brokerLocalView?.destroy(); delete window.brokerLocalView;
      document.querySelector('#broker-local-view').remove();
    });
    await session.locator('#broker-local-doc').evaluate(f => f.remove());
  }

  // One additional trusted same-origin hop exercises the router's frame-expand
  // branch independently of the opaque diagram route. Use production bundles
  // at every hop; never move a loaded iframe between parents.
  for (const cleanup of ['navigation', 'hide', 'unregister']) {
    const hostStyle = await hostFrame.getAttribute('style');
    await session.evaluate(() => {
      const frame = document.createElement('iframe'); frame.id = 'broker-extra-hop';
      frame.src = '/s/livesession?frame=1&compact=1';
      Object.assign(frame.style, { position: 'fixed', left: '16px', top: '90px', width: '210px', height: '300px' });
      document.body.append(frame); window.WsOverlayBroker.registerFrame(frame);
    });
    const nested = session.locator('#broker-extra-hop');
    const leaf = await content(nested);
    try {
      await leaf.waitForURL(url => url.pathname === '/s/livesession');
      try { await leaf.waitForFunction(() => !!window.WsOverlayBroker); } catch (e) { console.error('EXTRA INIT', leaf.url(), await leaf.locator('body').innerText()); throw e; }
      const nestedStyle = await nested.getAttribute('style');
      await leaf.evaluate(() => {
        window.brokerOpened = false; window.brokerClosed = false;
        window.brokerRoute = window.WsOverlayBroker.request({ kind: 'frame-expand' }, {
          opened() { window.brokerOpened = true; },
          closed() { window.brokerClosed = true; }
        });
      });
      await leaf.waitForFunction(() => window.brokerOpened);
      await whole(hostFrame); await whole(nested);
      assert.equal(await expanded.count(), 1);
      assert.equal(await session.locator('[data-ws-overlay-expanded]').count(), 1);
      if (cleanup === 'navigation') {
        await nested.evaluate(f => { f.src = '/s/livesession?frame=1&compact=1&broker=navigated'; });
        await leaf.waitForURL(url => url.searchParams.get('broker') === 'navigated');
      } else if (cleanup === 'hide') {
        await nested.evaluate(f => { f.hidden = true; });
      } else {
        await nested.evaluate(f => window.WsOverlayBroker.unregisterFrame(f));
      }
      await settled();
      await session.waitForFunction(() => !document.querySelector('[data-ws-overlay-expanded]'));
      assert.equal(await hostFrame.getAttribute('style'), hostStyle);
      assert.equal(await nested.getAttribute('style'), nestedStyle);
      assert.deepEqual(await hostFrame.boundingBox(), original);
      if (cleanup !== 'navigation') await leaf.waitForFunction(() => window.brokerClosed);
    } finally {
      await nested.evaluate(f => { window.WsOverlayBroker.unregisterFrame(f); f.remove(); });
    }
  }
  console.log('PASS', kind, kind === 'messenger' ? 'Category C locality, extra-hop cleanup' : 'file/Git maximize, Category C locality, extra-hop cleanup');
};
