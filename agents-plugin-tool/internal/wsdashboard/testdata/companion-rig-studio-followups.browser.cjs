'use strict';
const assert = require('node:assert/strict');

// A separate page keeps injected playback fixtures and conflict responses out
// of the main four-pane export/calibration acceptance flow.
async function followupRegressions(context, {base, packId, clipKey, ready}) {
  const page = await context.newPage();
  try {
    await page.goto(base+'/companion/studio?pack='+encodeURIComponent(packId));
    await ready(page, packId);
    await page.evaluate(key => window.WsRigStudio.selectClip(key, {focusTimeline:true}), clipKey);

    // Q1: exercise both catalog readOnly refresh paths on a real std preview.
    const ref = await page.evaluate(() => window.WsRigStudioBoot.stdRefs.find(ref => ref.startsWith('std:motion/')));
    const label = ref.slice(ref.indexOf('/')+1);
    if (!await page.locator('#studioExplorer').evaluate(el => el.open)) {
      await page.locator('#studioExplorer > summary').click();
    }
    const stdButton = page.locator('#studioLibrary button.rsa-library-clip').filter({
      hasText: new RegExp('^'+label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')+'$')
    }).first();
    await stdButton.evaluate(el => {
      for (let d = el.closest('details'); d; d = d.parentElement?.closest('details')) d.open = true;
    });
    await stdButton.click();
    await page.waitForFunction(ref => window.WsCompanion._rigStudio.getSelectedItem()?.stdRef === ref, ref);
    for (const refresh of ['catalog', 'author']) {
      // S.author.pack() opens a fresh EventSource whose async "open" handler runs
      // reconcilePackManifest(); wait for its pack.json fetch and drain eventWork
      // before injecting transient Q7 items that reconciliation would prune.
      const reconcileDone = refresh === 'author'
        ? page.waitForResponse(r => r.url().includes('/pack.json?rev='))
        : null;
      const result = await page.evaluate(async ({ref, refresh}) => {
        const S = window.WsCompanion._rigStudio;
        if (refresh === 'catalog') {
          // Catalog merging normally drops transient previews. Retain this one
          // at that boundary to exercise the refresh loop's independent guard.
          const preview = S.state.items.get(ref), clear = S.state.items.clear;
          S.state.items.clear = function() { clear.call(this); this.set(ref, preview); };
          try { await S.reloadPackCatalogOnly(ref); }
          finally { S.state.items.clear = clear; }
        } else await S.author.pack();
        const item = S.state.items.get(ref);
        const readOnly = item.readOnly;
        item.readOnly = false; item.dirty = true;
        const dirty = S.dirtyItems().map(item => item.key);
        item.readOnly = readOnly; item.dirty = false;
        return {readOnly, stdRef:item.stdRef, dirty};
      }, {ref, refresh});
      if (reconcileDone) {
        await reconcileDone;
        await page.evaluate(() => window.WsCompanion._rigStudio.author.flush());
      }
      assert.equal(result.readOnly, true, 'Q1 '+refresh+' preserves std readOnly');
      assert.equal(result.stdRef, ref);
      assert.ok(!result.dirty.includes(ref), 'Q1 std preview excluded from dirtyItems');
    }
    console.log('PASS Q1 std preview readOnly across catalog reload and author.pack; dirty exclusion');

    // Q7: no binary VRMA asset is needed to observe forwarding and catalog
    // immutability. Stub the stage boundary, keeping the real selection/UI path.
    const vrmaKey = 'followup_vrma';
    await page.evaluate(async key => {
      const S = window.WsCompanion._rigStudio;
      window.followupVrmaCalls = [];
      S.stage.loadVrmaBuffer = async (buffer, loop) => {
        window.followupVrmaCalls.push({kind:'load', loop, bytes:buffer.byteLength});
        return {duration_s:2};
      };
      S.stage.setVrmaLoop = loop => window.followupVrmaCalls.push({kind:'loop', loop});
      S.state.items.set(key, {key, kind:'vrma', loop:false, readOnly:true,
        dirty:false, vrmaBuffer:new ArrayBuffer(8)});
      await S.selectClip(key, {focusTimeline:true});
    }, vrmaKey);
    const snapshot = () => page.evaluate(key => {
      const S = window.WsCompanion._rigStudio, item = S.state.items.get(key);
      return {loop:item.loop, dirty:item.dirty, dirtyCount:window.WsRigStudio.getState().dirtyCount,
        history:S.history.getDebugState()};
    }, vrmaKey);
    const before = await snapshot();
    assert.equal(await page.locator('#btnLoop').isEnabled(), true, 'Q7 readOnly VRMA allows preview loop');
    await page.locator('#btnLoop').evaluate(el => el.click());
    assert.deepEqual(await snapshot(), before, 'Q7 toggle does not change catalog/dirty/history');
    assert.deepEqual(await page.evaluate(() => window.followupVrmaCalls), [
      {kind:'load', loop:false, bytes:8}, {kind:'loop', loop:true}
    ]);
    assert.equal(await page.locator('#btnLoop').evaluate(el => el.classList.contains('rs-on')), true);

    // Q2: compare actual computed colors against the tonal tokens in each theme.
    const backgrounds = [];
    await page.mouse.move(0, 0);
    // The single topbar toggle flips the theme; aria-pressed mirrors light.
    const pickTheme = async theme => {
      if ((await page.locator('#btnThemeToggle').getAttribute('aria-pressed') === 'true') !== (theme === 'light')) await page.locator('#btnThemeToggle').click();
      assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), theme);
    };
    for (const theme of ['dark', 'light']) {
      await pickTheme(theme);
      const colors = await page.evaluate(() => {
        const button = document.querySelector('#btnLoop');
        button.getAnimations().forEach(a => a.finish());
        const probe = document.createElement('span');
        // #btnLoop is a drawer-header .rs-ib: its on state is the shared tonal toggle.
        probe.style.background = 'var(--wb-tint)';
        probe.style.color = 'var(--wb-primary)';
        button.parentElement.append(probe);
        const active = getComputedStyle(button), expected = getComputedStyle(probe);
        const result = {background:active.backgroundColor, color:active.color,
          expectedBackground:expected.backgroundColor, expectedColor:expected.color};
        probe.remove();
        return result;
      });
      assert.equal(colors.background, colors.expectedBackground, 'Q2 '+theme+' active wash');
      assert.equal(colors.color, colors.expectedColor, 'Q2 '+theme+' active ink');
      backgrounds.push(colors.background);
      await page.locator('#btnLoop').evaluate(el => el.click());
      const inactive = await page.locator('#btnLoop').evaluate(el => {
        el.getAnimations().forEach(a => a.finish());
        return {on:el.classList.contains('rs-on'), background:getComputedStyle(el).backgroundColor};
      });
      assert.equal(inactive.on, false);
      assert.notEqual(inactive.background, colors.background, 'Q2 '+theme+' visibly distinct on/off');
      await page.locator('#btnLoop').evaluate(el => el.click());
    }
    await pickTheme('dark');
    assert.notEqual(backgrounds[0], backgrounds[1], 'Q2 theme-specific wash');
    assert.deepEqual(await snapshot(), before, 'Q7 repeated toggles preserve dirty/history');
    console.log('PASS Q2 dark/light loop active styling');

    await spaceRegressions(page, [vrmaKey, clipKey]);
    await page.evaluate(key => window.WsRigStudio.selectClip(key, {focusTimeline:true}), vrmaKey);
    assert.equal(await page.locator('#btnLoop').evaluate(el => el.classList.contains('rs-on')), false,
      'Q7 clip switch resets preview from catalog loop');
    await page.locator('#btnLoop').evaluate(el => el.click());
    await page.evaluate(key => window.WsCompanion._rigStudio.reloadPackCatalogOnly(key), clipKey);
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.state.vrmaPreviewLoop), false,
      'Q7 catalog reload resets transient preview loop');
    assert.equal(await page.evaluate(() => window.followupVrmaCalls.filter(c => c.kind === 'load').every(c => !c.loop)), true);
    console.log('PASS Q7 VRMA transient forwarding, immutable catalog/dirty/history, clip/reload reset');

    // Q6: put the real ⋯ anchor near the viewport edge at each breakpoint
    // so the old 280px clamp cannot pass just because its anchor was far left.
    for (const width of [1120, 720, 480]) {
      await page.setViewportSize({width, height:840});
      // Reparent to <body>: the drawer bar is a size container, which would
      // otherwise become the fixed-position containing block.
      await page.locator('#btnDrawerMore').evaluate(el => {
        window.__moreHome ||= { parent: el.parentNode, next: el.nextSibling };
        document.body.append(el);
        el.style.position = 'fixed'; el.style.right = '16px'; el.style.bottom = '240px'; el.style.zIndex = '65';
      });
      await page.locator('#btnDrawerMore').click();
      await page.locator('#v2SourceBtn').click();
      const rect = await page.locator('#v2SourcePop').evaluate(el => {
        const r = el.getBoundingClientRect();
        return {left:r.left, right:r.right, width:r.width, viewport:innerWidth, hidden:el.hidden};
      });
      assert.equal(rect.hidden, false);
      assert.ok(rect.width > 280, 'Q6 exercises wide source popover: '+JSON.stringify(rect));
      assert.ok(rect.left >= 11 && rect.right <= rect.viewport-11, 'Q6 viewport clamp: '+JSON.stringify(rect));
      await page.keyboard.press('Escape');
    }
    await page.locator('#btnDrawerMore').evaluate(el => {
      el.removeAttribute('style');
      window.__moreHome.parent.insertBefore(el, window.__moreHome.next);
    });
    await page.setViewportSize({width:1440, height:900});
    console.log('PASS Q6 wide source popover clamped at 1120/720/480px');

    // Q5: synthetic HTTP responses avoid expected network console errors while
    // exercising the actual form -> PUT helper -> inline error/reload banner.
    for (const status of [409, 412]) {
      await page.evaluate(({status, key}) => {
        const originalFetch = window.fetch;
        window.followupPut = null;
        window.fetch = async (input, init) => {
          if (String(input).split('?')[0].endsWith('/clips-v2/'+key)) {
            window.followupPut = {method:init?.method, body:JSON.parse(init.body), headers:init.headers};
            return new Response(JSON.stringify({error:'followup conflict '+status}), {
              status, headers:{'Content-Type':'application/json'}
            });
          }
          return originalFetch(input, init);
        };
        window.restoreFollowupFetch = () => { window.fetch = originalFetch; };
      }, {status, key:'followup_conflict_'+status});
      await page.locator('#btnNewV2Clip').click();
      const input = page.locator('#studioRail input[maxlength="48"]');
      await input.fill('followup_conflict_'+status);
      await input.press('Enter');
      await page.locator('#studioBannerReload').waitFor();
      assert.equal(await page.locator('#studioBanner').isVisible(), true);
      assert.match(await page.locator('#studioBannerText').textContent(), new RegExp('followup conflict '+status));
      const put = await page.evaluate(() => window.followupPut);
      assert.equal(put.method, 'PUT', 'Q5 creation preserves PUT');
      assert.ok(put.body, 'Q5 sends creation document');
      assert.equal(await page.locator('#studioRail .rs-deck-empty').filter({hasText:'followup conflict '+status}).isVisible(), true);
      await page.evaluate(() => window.restoreFollowupFetch());
      await page.locator('#studioBannerDismiss').click();
      // Re-render closes the failed form before the next conflict case.
      await page.evaluate(key => window.WsRigStudio.selectClip(key, {focusTimeline:true}), clipKey);
      await page.reload();
      await ready(page, packId);
    }
    console.log('PASS Q5 New v2 form PUT 409/412 inline error and reload banner');
  } finally { await page.close(); }
}

async function spaceRegressions(page, keys) {
  await page.evaluate(() => {
    const fixture = document.createElement('div');
    fixture.id = 'followupSpace';
    fixture.innerHTML = '<button>button</button><a href="#q3">link</a>'+
      '<details><summary>summary</summary></details>'+
      '<span role="button" tabindex="0">role button</span><span role="tab" tabindex="0">tab</span>'+
      '<button><span tabindex="0">nested</span></button>';
    document.body.append(fixture);
    window.followupPlayClicks = 0; window.followupButtonClicks = 0;
    document.querySelector('#btnPlay').addEventListener('click', () => window.followupPlayClicks++);
    fixture.firstElementChild.addEventListener('click', () => window.followupButtonClicks++);
    document.body.tabIndex = -1;
  });
  for (const key of keys) {
    await page.evaluate(key => window.WsRigStudio.selectClip(key, {focusTimeline:true}), key);
    const before = await page.evaluate(() => window.followupPlayClicks);
    for (const selector of ['button', 'a', 'summary', '[role="button"]', '[role="tab"]', 'button span']) {
      const target = page.locator('#followupSpace '+selector).first();
      await target.focus(); await target.press('Space');
      assert.equal(await page.evaluate(() => window.followupPlayClicks), before, 'Q3 '+key+' focused '+selector);
    }
    // Hidden scrims contain role=dialog cards; they must allow the shortcut.
    assert.equal(await page.locator('.rs-modal-scrim:not([hidden])').count(), 0);
    assert.ok(await page.locator('.rs-modal-scrim[hidden] [role="dialog"]').count() > 0);
    await page.locator('body').focus(); await page.keyboard.press('Space');
    assert.equal(await page.evaluate(() => window.followupPlayClicks), before+1, 'Q3 closed modals allow play');
    await page.keyboard.press('Space');
    assert.equal(await page.evaluate(() => window.followupPlayClicks), before+2);
    await page.evaluate(() => window.WsRigStudio.openExportModal());
    await page.locator('#exportModal').waitFor();
    await page.locator('body').focus(); await page.keyboard.press('Space');
    assert.equal(await page.evaluate(() => window.followupPlayClicks), before+2, 'Q3 open modal blocks play');
    await page.locator('#exportModalClose').click();
  }
  assert.equal(await page.evaluate(() => window.followupButtonClicks), keys.length, 'Q3 native button Space activation retained');
  await page.locator('#followupSpace').evaluate(el => el.remove());
  console.log('PASS Q3 v1/v2 Space respects interactive ancestors and open/hidden modals');
}

module.exports = {followupRegressions};
