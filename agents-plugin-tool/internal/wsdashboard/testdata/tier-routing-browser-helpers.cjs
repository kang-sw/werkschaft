'use strict';

const assert = require('node:assert/strict');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const nextFrames = target => target.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));

function createTierRoutingHelpers(page, origin, frame, card, ws1ID, wt1ID) {
  const badge = async () => {
    const attention = card.locator('[data-tier-attention]').first();
    return await attention.count() ? attention.getAttribute('data-tier-attention') : null;
  };
  const view = async (sc = 'global', h = '', lh = '') => (await page.request.get(
    `${origin}/api/config/tier-routing?scope=${sc}${h ? '&harness=' + h : ''}${lh ? '&lead_harness=' + lh : ''}&worktree=${wt1ID}${sc === 'project' ? '&target=' + ws1ID : ''}`
  )).json();

  async function setScope(scope) {
    if (await card.locator('[data-tier-inspector]').count()) await card.locator('[data-tier-inspector] .close').click();
    // Clicking the active scope reloads the iframe while its old graph still matches.
    const button = frame.locator(`[data-settings-precedence] [data-settings-scope=${scope}]`);
    if (await button.getAttribute('aria-current') !== 'page') await button.click();
    if (scope === 'global' || scope === 'project') {
      await card.locator(`[data-tier-scope-ident=${scope}]`).waitFor();
      await card.locator('.node').first().waitFor();
      await card.locator('.skel').waitFor({ state: 'detached' });
      await nextFrames(card);
    }
  }

  const centerInGraph = locator => locator.evaluate(el => {
    // Scroll the inner graph scroller before checking the outer .scontent
    // viewport; otherwise an element clipped past .gscroll's bottom makes
    // .scontent overshoot and push .gscroll halfway out of view.
    const scroller = el.closest('.gscroll');
    if (scroller) {
      const er = el.getBoundingClientRect(), sr = scroller.getBoundingClientRect();
      scroller.scrollLeft += er.left + er.width / 2 - (sr.left + scroller.clientWidth / 2);
      scroller.scrollTop += er.top + er.height / 2 - (sr.top + scroller.clientHeight / 2);
    }
    const content = el.closest('.scontent');
    if (content) {
      const box = el.getBoundingClientRect(), view = content.getBoundingClientRect();
      if (box.top < view.top + 8 || box.bottom > view.bottom - 8) {
        content.scrollTop += box.top + box.height / 2 - (view.top + content.clientHeight / 2);
      }
    }
    return true;
  });
  const hitTest = (locator, point) => locator.evaluate((el, p) => {
    const win = el.ownerDocument.defaultView;
    let left = 0, top = 0, w = win;
    while (w && w.frameElement) {
      const fr = w.frameElement.getBoundingClientRect();
      left += fr.left;
      top += fr.top;
      w = w.parent;
    }
    const x = p.x - left, y = p.y - top;
    const hit = el.ownerDocument.elementFromPoint(x, y);
    const scroller = el.closest('.gscroll');
    const sr = scroller ? scroller.getBoundingClientRect() : null;
    const zone = hit && hit.closest ? hit.closest('[data-drop], [data-drop-slot]') : null;
    return {
      inside: Boolean(hit && (hit === el || el.contains(hit))),
      zoneMatch: !el.matches('[data-drop], [data-drop-slot]') || zone === el,
      inScroller: !sr || (x >= sr.left && x <= sr.right && y >= sr.top && y <= sr.bottom),
      tag: hit ? hit.tagName.toLowerCase() : null,
      cls: hit && typeof hit.className === 'string' ? hit.className : '',
      x, y
    };
  }, point);
  async function endpoint(locator, label) {
    let point = null;
    // Center tier segments are pointer-enabled only while their card is
    // hovered, so park the real pointer on the card's left margin first.
    const strip = await locator.evaluate(el => !!el.closest('.tstrip'));
    await waitUntil(label + ' endpoint is centered and hit-testable', async () => {
      await centerInGraph(locator);
      if (strip) {
        const host = await locator.locator('xpath=../..').boundingBox();
        if (host) await page.mouse.move(host.x + 8, host.y + host.height / 2);
      }
      const box = await locator.boundingBox();
      if (!box) return { ok: false, detail: 'no bounding box' };
      const whole = await locator.evaluate(el => el.matches('.node, .term'));
      const candidate = whole
        ? { x: box.x + 8, y: box.y + box.height / 2 }
        : { x: box.x + box.width / 2, y: box.y + box.height / 2 };
      const hit = await hitTest(locator, candidate);
      const ok = hit.inside && hit.zoneMatch && hit.inScroller;
      if (ok) point = candidate;
      return ok ? true : { ok: false, detail: JSON.stringify(hit) };
    });
    return point;
  }
  const gestureEnded = () => card.evaluate(el =>
    !el.classList.contains('dragging') && !el.querySelector('.rubber.on') && !el.querySelector('.drag-src'));
  async function waitGestureEnd(label) {
    await waitUntil(label + ' drag gesture ends', async () => {
      const ended = await gestureEnded();
      return ended ? true : { ok: false, detail: 'drag classes or preview still active' };
    });
  }
  async function waitPreview(target, point) {
    await waitUntil('drag preview settles on the target', async () => {
      const state = await target.evaluate(el => {
        const zone = el.matches('[data-drop], [data-drop-slot]') ? el : el.closest('[data-drop], [data-drop-slot]');
        const root = el.closest('[data-tier-routing]');
        const tip = root && root.querySelector('.dragtip');
        const rubber = root && root.querySelector('.rubber');
        const path = root && root.querySelector('.rubber-path');
        const cls = zone && zone.classList.contains('dz-ok') ? 'ok' : zone && zone.classList.contains('dz-no') ? 'no' : '';
        return {
          hot: Boolean(zone && zone.classList.contains('dz-hot')),
          cls,
          tip: Boolean(tip && cls && tip.classList.contains(cls)),
          rubber: Boolean(rubber && rubber.classList.contains('on') && path && cls && path.classList.contains(cls))
        };
      });
      const hit = await hitTest(target, point);
      const ok = state.hot && state.cls && state.tip && state.rubber && hit.inside && hit.zoneMatch && hit.inScroller;
      return ok ? true : { ok: false, detail: JSON.stringify({ state, hit }) };
    });
  }

  async function drag(from, to, opts = {}) {
    const current = card.locator('[data-tier-inspector]');
    if (await current.count()) await current.locator('.close').click();
    const start = await endpoint(from, 'drag source');
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await page.mouse.move(start.x + 9, start.y + 9, { steps: 3 });
    await waitUntil('drag gesture starts past the threshold', async () => {
      const active = await card.evaluate(el =>
        el.classList.contains('dragging') && !!el.querySelector('.rubber.on') && !!el.querySelector('.drag-src'));
      return active ? true : { ok: false, detail: 'drag preview not active' };
    });
    let target = await endpoint(to, 'drop target');
    await page.mouse.move(target.x, target.y, { steps: 14 });
    await nextFrames(card);
    // If edge auto-pan shifted .gscroll while the real pointer crossed an edge
    // hotzone (e.g. dragging from a bare row above .gscroll into a scrolled
    // graph), follow the target's updated hit point with a real pointer move.
    for (let adjust = 0; adjust < 2; adjust++) {
      const hit = await hitTest(to, target);
      if (hit.inside && hit.zoneMatch && hit.inScroller) break;
      target = await endpoint(to, 'drop target');
      await page.mouse.move(target.x, target.y, { steps: 4 });
      await nextFrames(card);
    }
    await waitPreview(to, target);
    if (opts.hold) await opts.hold();
    if (opts.cancel) {
      await page.keyboard.press('Escape');
      await page.mouse.up();
      await waitGestureEnd('cancelled');
      return;
    }
    const verdict = await to.evaluate(el => {
      const zone = el.matches('[data-drop], [data-drop-slot]') ? el : el.closest('[data-drop], [data-drop-slot]');
      return zone ? { ok: zone.classList.contains('dz-ok'), no: zone.classList.contains('dz-no') } : null;
    });
    assert.ok(verdict && verdict.ok !== verdict.no, 'drop target is a judged zone');
    const preview = verdict.ok && !opts.clean ? page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing/preview' && r.request().method() === 'POST') : null;
    await page.mouse.up();
    if (verdict.ok) {
      if (opts.clean) {
        await waitUntil('valid drop returns the draft to the stored baseline', async () => {
          const state = await card.evaluate(el => ({
            active: el.classList.contains('dragging') || !!el.querySelector('.rubber.on') || !!el.querySelector('.drag-src'),
            dirty: !!el.querySelector('.dock .dirty.on'),
            save: !!el.querySelector('.dock .tr-save:not(:disabled)')
          }));
          return (!state.active && !state.dirty && !state.save) ? true : { ok: false, detail: JSON.stringify(state) };
        });
        await nextFrames(card);
      } else {
        const res = await preview;
        assert.equal(res.status(), 200, await res.text());
        await waitUntil('valid drop commits a dirty draft', async () => {
          const state = await card.evaluate(el => ({
            active: el.classList.contains('dragging') || !!el.querySelector('.rubber.on') || !!el.querySelector('.drag-src'),
            dirty: !!el.querySelector('.dock .dirty.on'),
            save: !!el.querySelector('.dock .tr-save:not(:disabled)')
          }));
          return (!state.active && state.dirty && state.save) ? true : { ok: false, detail: JSON.stringify(state) };
        });
        await nextFrames(card);
      }
    } else {
      await waitGestureEnd('invalid drop');
    }
  }

  async function save() {
    const wrote = page.waitForResponse(r => /\/api\/config\/(set|reset)$/.test(new URL(r.url()).pathname));
    const reread = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing' && r.request().method() === 'GET');
    await card.locator('.dock .tr-save').click();
    const res = await wrote;
    assert.equal(res.status(), 200, await res.text());
    await reread;
    await waitUntil('saved tier routing draft is clean after reread', async () => {
      const state = await card.evaluate(el => ({
        dirty: !!el.querySelector('.dock .dirty.on'),
        saving: !!el.querySelector('.dock .tr-save:disabled') && /saving/i.test(el.querySelector('.dock .tr-save')?.textContent || ''),
        cleanButton: !!el.querySelector('.dock .tr-save:disabled')
      }));
      return (!state.dirty && state.cleanButton && !state.saving) ? true : { ok: false, detail: JSON.stringify(state) };
    });
  }

  // pickTier opens a size's tier target in the open inspector: the size rows
  // sit behind a switch, and a size with no pointer has no select until then.
  async function openExceptions() {
    const toggle = card.locator('[data-tier-inspector] [data-tier-exceptions]');
    if (await toggle.getAttribute('aria-checked') !== 'true') await toggle.click();
  }
  async function pickTier(size) {
    await openExceptions();
    const row = card.locator(`[data-tier-inspector] [data-exception=${size}]`);
    await row.locator('[data-mode=tier]').click();
    return row.locator('select').first();
  }

  return { view, badge, setScope, drag, save, openExceptions, pickTier };
}

// checkPointerModes drives the inspector's exception switch and concrete
// editor, with the keyboard where focus matters, and restores the stored graph.
async function checkPointerModes(ctx) {
  const { page, frame, card, panel, origin, view, save, setScope, openEditor, openSettings, openExceptions, pickTier, theme, shot } = ctx;
  const plain = value => JSON.parse(JSON.stringify(value));
  const original = plain((await view('global')).stored);
  const ctl = key => panel.locator(`[data-insp-ctl="${key}"]`);
  const focused = key => panel.locator(`[data-insp-ctl="${key}"]:focus`).waitFor();
  const toggle = panel.locator('[data-tier-exceptions]');
  // Leaving a field rebuilds the inspector as a new node. A screenshot that began
  // on the old node reports it detached, so the panel is located again (bounded).
  const shoot = async file => {
    for (let attempt = 1; ; attempt += 1) {
      try {
        await panel.screenshot({ path: file, animations: 'disabled' });
        return;
      } catch (error) {
        if (attempt >= 3 || !/not attached/.test(String(error && error.message))) throw error;
      }
    }
  };
  const capture = async name => {
    for (const mode of ['light', 'dark']) {
      await theme(mode);
      await shoot(shot('inspector-' + name + '-' + mode + '.png'));
    }
    await theme('light');
  };
  // Every size select shows its longest label whole, no row is wider than the
  // panel, and a size row's body starts where its mode control does.
  const assertFits = async label => {
    const bad = await panel.evaluate(el => {
      const out = [];
      for (const select of el.querySelectorAll('.sizesel')) {
        const probe = select.cloneNode(true);
        probe.style.cssText = 'position:absolute;visibility:hidden;width:max-content;max-width:none';
        select.parentNode.append(probe);
        const need = probe.getBoundingClientRect().width, got = select.getBoundingClientRect().width;
        probe.remove();
        if (got < need - 0.5) out.push({ size: select.dataset.inspCtl, need, got });
      }
      const right = el.getBoundingClientRect().right;
      for (const n of el.querySelectorAll('.insp-body *')) if (n.getBoundingClientRect().right > right + 1) out.push({ cls: n.className, right: n.getBoundingClientRect().right, panel: right });
      for (const row of el.querySelectorAll('[data-exception]')) {
        const left = row.querySelector('.tr-mode').getBoundingClientRect().left, badge = row.querySelector('.sz').getBoundingClientRect().right;
        for (const part of row.children) {
          if (part.classList.contains('erow-hd') || part.hidden) continue;
          const at = part.getBoundingClientRect().left;
          if (Math.abs(at - left) > 0.5 || at < badge) out.push({ size: row.dataset.exception, cls: part.className, left: at, mode: left, badge });
        }
      }
      return out;
    });
    assert.deepEqual(bad, [], label + ': nothing in the inspector is clipped or out of line');
  };

  await openEditor('[data-node=lead-explore]');
  assert.equal(await toggle.getAttribute('role'), 'switch');
  assert.equal(await toggle.getAttribute('aria-checked'), 'false');
  assert.equal(await panel.locator('[data-exception]').count(), 0);
  assert.equal(await panel.locator('.sizesel option[value="*"]').first().textContent(), '* (requested size)');
  await assertFits('switch off');
  await capture('switch-off');

  await toggle.focus();
  await page.keyboard.press('Space');
  await focused('exc:switch');
  assert.equal(await toggle.getAttribute('aria-checked'), 'true');
  assert.equal(await panel.locator('[data-exception]').count(), 4);
  assert.equal(await panel.locator('[data-exception] [data-mode=follow][aria-pressed=true]').count(), 4);
  assert.equal(await card.locator('.dock .dirty.on').count(), 0, 'the switch alone edits nothing');
  // selectOption alone does not focus the select it changes.
  const choose = async (select, value) => { await select.focus(); await select.selectOption(value); };
  await choose(await pickTier('small'), 'harness:claude');
  await focused('small:target');
  assert.equal(await toggle.getAttribute('aria-checked'), 'true');
  await assertFits('switch on');
  await capture('switch-on');

  // The concrete editor holds incomplete input, then writes it once as one edit.
  await ctl('*:mode-concrete').focus();
  await page.keyboard.press('Enter');
  await focused('*:mode-concrete');
  await choose(ctl('*:harness'), 'claude');
  assert.match(await panel.locator('.tr-row-msg').first().textContent(), /Not applied until complete/);
  await assertFits('incomplete concrete editor');
  await openEditor('[data-node=review]');
  assert.equal(await panel.locator('[data-mode=concrete][aria-pressed=true]').count(), 0);
  await openEditor('[data-node=lead-explore]');
  assert.equal(await ctl('*:harness').inputValue(), 'claude', 'incomplete input survives another node');
  const picker = frame.locator('body > .ws-model-pop[data-ready]');
  const list = picker.getByRole('listbox');
  await ctl('*:model').click();
  await list.waitFor();
  assert.equal(await ctl('*:model').getAttribute('aria-controls'), await list.getAttribute('id'));
  const panelTop = await panel.evaluate(el => el.scrollTop);
  await ctl('*:model').press('End');
  // Wait for the picker scheduler to reveal the last option in its own scrollport.
  const last = list.getByRole('option').last();
  await waitUntil('End reveals the final model', () => last.evaluate(el => {
    const list = el.closest('[role=listbox]');
    return list.scrollTop > 0 && el.getBoundingClientRect().bottom <= list.getBoundingClientRect().bottom + 1;
  }));
  assert.equal(await ctl('*:model').getAttribute('aria-activedescendant'), await last.getAttribute('id'));
  assert.equal(await panel.evaluate(el => el.scrollTop), panelTop, 'list scroll stays inside the picker');
  assert.equal(await list.evaluate(el => getComputedStyle(el).overscrollBehaviorY), 'contain');
  await ctl('*:model').fill('opu');
  const opus = list.locator('.ws-model-option[role=option][data-model-id="opus"]');
  await opus.waitFor();
  const pickerShot = shot('concrete-inspector-model-picker.png');
  if (pickerShot) await page.screenshot({ path: pickerShot, animations: 'disabled' });
  await opus.click();
  assert.equal(await picker.count(), 0);
  await focused('*:model');
  await panel.locator('.tr-row-msg:not([hidden])').waitFor({ state: 'detached' });
  assert.equal(await ctl('*:model').inputValue(), 'opus');
  await choose(ctl('*:effort'), 'high');
  await focused('*:effort');
  // The werk form adds a provider; its model is typed and left with Tab.
  await ctl('medium:mode-concrete').click();
  await choose(ctl('medium:harness'), 'werk');
  await focused('medium:harness');
  await assertFits('concrete editor with a provider');
  await choose(ctl('medium:harness'), 'codex');
  await ctl('medium:model').fill('gpt-5.6-luna');
  await list.getByRole('option').first().waitFor();
  await page.keyboard.press('Escape');
  assert.equal(await picker.count(), 0);
  await focused('medium:model');
  assert.equal(await panel.count(), 1, 'Escape closes the model list first');
  await page.keyboard.press('Tab');
  await focused('medium:effort');
  await capture('concrete');
  await save();
  let stored = plain((await view('global')).stored);
  const own = stored.nodes['lead-explore'], star = own['*'], medium = own.medium;
  assert.match(star, /^ws-pin-[a-z0-9]{8}$/);
  assert.match(medium, /^ws-pin-[a-z0-9]{8}$/);
  assert.deepEqual(own, { '*': star, small: 'claude.*', medium });
  assert.deepEqual(stored.bundles, { ...original.bundles,
    [star]: { harness: 'claude', model: 'opus', effort: 'high' }, [medium]: { harness: 'codex', model: 'gpt-5.6-luna' } });

  await page.reload();
  await openSettings();
  assert.equal(await card.locator(`[data-bundle="${star}"]`).count(), 0, 'a pin is no bundle to manage');
  await openEditor('[data-node=lead-explore]');
  assert.equal(await ctl('*:model').inputValue(), 'opus');
  assert.equal(await toggle.getAttribute('aria-checked'), 'true');

  // Fork only the inherited default. The medium exception still uses Global.
  await setScope('project');
  assert.equal((await view('project')).inherits, true);
  await openEditor('[data-node=lead-explore]');
  assert.equal(await ctl('*:mode-concrete').isEnabled(), true);
  assert.equal(await ctl('*:model').inputValue(), 'opus');
  assert.equal(await ctl('*:effort').inputValue(), 'high');
  assert.equal(await ctl('medium:model').inputValue(), 'gpt-5.6-luna');
  assert.equal(await panel.locator('.tr-cx-saved, .tr-cx-scope, .tr-open-scope').count(), 0);
  await choose(ctl('*:effort'), '');
  await card.locator('.dock .tr-save:enabled').waitFor();
  await assertFits('project');
  for (const mode of ['light', 'dark']) {
    const file = shot('project-concrete-' + mode + '.png');
    if (file) { await theme(mode); await shoot(file); }
  }
  await theme('light');
  await save();
  const project = await view('project');
  const local = project.stored.nodes['lead-explore']['*'];
  assert.match(local, /^ws-pin-[a-z0-9]{8}$/);
  assert.ok(!Object.hasOwn(stored.bundles, local));
  assert.deepEqual(project.stored.nodes['lead-explore'], { ...own, '*': local });
  assert.deepEqual(project.stored.bundles, { [local]: { harness: 'claude', model: 'opus' } });
  const projected = project.bundles.find(b => b.name === local);
  assert.ok(projected && !projected.legacy_project);
  assert.deepEqual((await view('global')).stored, stored);

  await page.reload();
  await openSettings();
  await setScope('project');
  await openEditor('[data-node=lead-explore]');
  assert.equal(await ctl('*:model').inputValue(), 'opus');
  assert.equal(await ctl('*:effort').inputValue(), '');
  assert.equal(await ctl('medium:model').inputValue(), 'gpt-5.6-luna');
  assert.equal(await card.locator(`[data-bundle="${local}"]`).count(), 0);
  await panel.locator('.close').click();
  await card.locator('[data-tier-reset=project]').click();
  await card.locator('.dock .tr-save:enabled').waitFor();
  await save();
  const reset = await view('project');
  assert.equal(reset.inherits, true);
  assert.equal(reset.stored, undefined);
  assert.deepEqual((await view('global')).stored, stored);
  await setScope('global');

  // Turning the switch off asks, then clears the sizes; leaving Concrete clears
  // the pointer. The saved bundles stay for projects that may use them.
  await openEditor('[data-node=lead-explore]');
  await toggle.click();
  await focused('exc:cancel');
  await capture('confirm-off');
  await panel.locator('.tr-exc-clear').click();
  await focused('exc:switch');
  assert.equal(await toggle.getAttribute('aria-checked'), 'false');
  await ctl('*:mode-tier').click();
  await focused('*:mode-tier');
  await save();
  stored = plain((await view('global')).stored);
  assert.deepEqual(stored.nodes['lead-explore'], {});
  assert.ok(stored.bundles[star] && stored.bundles[medium]);

  const restored = await page.request.post(origin + '/api/config/set', { headers: { Origin: origin },
    data: { scope: 'global', key: 'agent.tier_routing', selectors: {}, revision: (await view('global')).revision, value: original } });
  assert.equal(restored.status(), 200, await restored.text());
  await page.reload();
  await openSettings();
  console.log('pointers: exception switch, concrete editor, keyboard focus, Project pin save, reload, reset and size labels');
}

async function checkFloatingInspectors(ctx) {
  const { page, frame, card, panel, slot, openEditor, openSettings, theme, shot } = ctx;
    // 7. Every editor/creator anchors to its trigger (below when it fits,
    // flipped above otherwise) without resizing the graph. Coordinates are
    // measured within the Settings iframe viewport.
    const insp = card.locator('[data-tier-inspector]');
    await frame.locator('body').evaluate(() => {
      const tracked = [];
      window.__tierListenerTrack = tracked;
      for (const target of [window, document]) {
        const add = target.addEventListener, remove = target.removeEventListener;
        const capture = options => options === true || !!options?.capture;
        target.addEventListener = function(type, fn, options) {
          if (['resize','scroll','pointerdown','keydown','pagehide'].includes(type) &&
              !tracked.some(x => x.target === target && x.type === type && x.fn === fn && x.capture === capture(options))) {
            // AbortSignal cleanup bypasses the removeEventListener wrapper.
            const entry = {target,type,fn,capture:capture(options)};
            tracked.push(entry);
            options?.signal?.addEventListener('abort', () => {
              const i = tracked.indexOf(entry);
              if (i >= 0) tracked.splice(i, 1);
            }, { once: true });
          }
          return add.call(this,type,fn,options);
        };
        target.removeEventListener = function(type, fn, options) {
          const i = tracked.findIndex(x => x.target === target && x.type === type && x.fn === fn && x.capture === capture(options));
          if (i >= 0) tracked.splice(i,1);
          return remove.call(this,type,fn,options);
        };
      }
    });
    const surfaces = ['[data-node=delegate-implementer]', '[data-node=review]',
      '[data-node=lead-explore]', '.tr-add-group'];
    async function metrics(selector) {
      return card.evaluate((el, selector) => {
        const r = n => { const b = n.getBoundingClientRect(); return {left:b.left, right:b.right, top:b.top, bottom:b.bottom, width:b.width, height:b.height}; };
        const pop = el.querySelector('[data-tier-inspector]');
        return {anchor:r(el.querySelector(selector)), pop:pop && r(pop),
          stage:r(el.querySelector('.stage-wrap')), canvas:r(el.querySelector('.gscroll')),
          graph:r(el.querySelector('.graph')), vw:innerWidth, vh:innerHeight,
          parent:pop && pop.parentElement === el, position:pop && getComputedStyle(pop).position,
          popoverZ:pop && getComputedStyle(pop).getPropertyValue('--z-popovers').trim(),
          z:pop && getComputedStyle(pop).zIndex, maxHeight:pop && parseFloat(getComputedStyle(pop).maxHeight)};
      }, selector);
    }
    function near(actual, expected, label) {
      assert.ok(Math.abs(actual - expected) <= 2, label + ': ' + actual + ' vs ' + expected);
    }
    const park = sel => card.locator(sel).evaluate(el => {
      const box = el.closest('.scontent');
      box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top - 80;
    });
    for (const width of [1440, 800]) {
      await page.setViewportSize({width, height:1800});
      await nextFrames(card);
      for (const selector of surfaces) {
        if (await insp.count()) await insp.locator('.close').click();
        await card.locator(selector).scrollIntoViewIfNeeded();
        await park(selector);
        await nextFrames(card);
        const before = await metrics(selector);
        await card.locator(selector).click();
        await insp.waitFor();
        await waitUntil('floating inspector is positioned', async () => {
          const box = await metrics(selector);
          return box.pop && box.position === 'fixed' && box.pop.width > 0 && box.pop.height > 0 ? true : { ok: false, detail: JSON.stringify(box) };
        });
        await nextFrames(card);
        const m = await metrics(selector);
        near(m.canvas.width, before.canvas.width, width + ' canvas width ' + selector);
        near(m.graph.width, before.graph.width, width + ' graph width ' + selector);
        near(m.stage.width, before.stage.width, width + ' stage width ' + selector);
        const roomBelow = m.vh - 7 - (m.anchor.bottom + 6) >= m.pop.height - 1;
        if (roomBelow) near(m.pop.top, m.anchor.bottom + 6, 'below trigger ' + selector + ' ' + JSON.stringify(m));
        else near(m.pop.bottom, m.anchor.top - 6, 'flipped above trigger ' + selector + ' ' + JSON.stringify(m));
        near(m.pop.left, Math.max(8, Math.min(m.anchor.left, m.vw - m.pop.width - 8)), 'horizontal clamp');
        assert.equal(m.parent, true, 'popover stays inside card');
        assert.equal(m.position, 'fixed');
        assert.equal(m.z, m.popoverZ || '60', 'inspector uses the popover stacking level');
        assert.ok(m.pop.bottom <= m.vh - 7 && m.pop.left >= 7 && m.pop.right <= m.vw - 7);
        if (selector === '.tr-add-group') {
          assert.equal(await card.locator('.tool-bar .grp-form').count(), 0);
          await insp.locator('input').fill('unsubmitted-draft');
          await frame.locator('.scontent').evaluate(el => { el.scrollTop += 12; });
          await waitUntil('floating inspector follows vertical scroll', async () => {
            const box = await metrics(selector);
            return box.pop && Math.abs(box.pop.top - (box.anchor.bottom + 6)) <= 2 ? true : { ok: false, detail: JSON.stringify(box) };
          });
          assert.equal(await insp.locator('input').inputValue(), 'unsubmitted-draft', 'scroll patches position only');
          const scrolled = await metrics(selector);
          near(scrolled.pop.top, scrolled.anchor.bottom + 6, 'follows vertical scroll');
          await card.locator('.gscroll').evaluate(el => { el.scrollLeft = el.scrollLeft ? 0 : el.scrollWidth - el.clientWidth; });
          await waitUntil('floating inspector follows horizontal pan', async () => {
            const box = await metrics(selector);
            const want = Math.max(8, Math.min(box.anchor.left, box.vw - box.pop.width - 8));
            return box.pop && Math.abs(box.pop.left - want) <= 2 ? true : { ok: false, detail: JSON.stringify(box) };
          });
          const panned = await metrics(selector);
          near(panned.pop.left, Math.max(8, Math.min(panned.anchor.left, panned.vw - panned.pop.width - 8)), 'follows horizontal graph pan');
          assert.equal(await insp.locator('input').inputValue(), 'unsubmitted-draft', 'horizontal pan patches position only');
        }
        await insp.locator('.close').click();
      }
      console.log('floating: full canvas width and below-anchor alignment for four surfaces at ' + width);
    }

    // A real viewport resize leaves only a little room below a tall inspector.
    await frame.locator('.scontent').evaluate(el => { el.scrollTop = 0; });
    await card.locator('[data-node=review]').scrollIntoViewIfNeeded();
    await openEditor('[data-node=review]');
    const tall = await metrics('[data-node=review]');
    await page.setViewportSize({width:800, height:Math.round(tall.anchor.bottom + 120)});
    await waitUntil('tall inspector flips above its trigger', async () => {
      const box = await metrics('[data-node=review]');
      return box.pop && box.pop.bottom <= box.anchor.top + 2 ? true : { ok: false, detail: JSON.stringify(box) };
    });
    const flipped = await metrics('[data-node=review]');
    near(flipped.pop.bottom, flipped.anchor.top - 6, 'flips directly above');
    assert.ok(flipped.pop.top >= 7 && flipped.pop.bottom <= flipped.vh - 7, 'tall inspector is constrained inside viewport');
    assert.ok(flipped.pop.height <= flipped.maxHeight + 1);
    await insp.locator('.close').click();
    await page.setViewportSize({width:1440, height:1800});

    // Bundle editors use the native dialog top layer. Its nested combobox
    // consumes the first Escape; the second closes only the bundle dialog.
    // Hold the actual entrance halfway through, independent of runner speed.
    await card.evaluate(el => {
      function pauseEntrance(event) {
        if (event.animationName !== 'bm-modal-in') return;
        el.removeEventListener('animationstart', pauseEntrance);
        const animation = event.target.getAnimations().find(a => a.animationName === event.animationName);
        animation.pause();
        animation.currentTime = animation.effect.getTiming().duration / 2;
        event.target.dataset.entrancePaused = '1';
      }
      el.addEventListener('animationstart', pauseEntrance);
    });
    await openEditor('.addb');
    const dialog = card.locator('dialog.bm-dialog[open]');
    await card.locator('dialog[data-entrance-paused]').waitFor();
    await dialog.waitFor();
    const model = dialog.locator('.tr-bundle-model');
    await dialog.locator('.tr-bundle-harness').selectOption('claude');
    await model.fill('sonnet');
    const menu = dialog.locator('.ws-model-pop[data-ready]');
    const suggestion = menu.locator('.ws-model-option[role=option]');
    await suggestion.waitFor();
    const placement = () => menu.evaluate(el => {
      const dialog = el.closest('dialog');
      const anchor = dialog.querySelector('.tr-bundle-model').closest('.scb').getBoundingClientRect();
      const pop = el.getBoundingClientRect();
      return {
        topLayer: dialog.matches(':modal') && el.matches(':popover-open'),
        aligned: Math.abs(pop.left - anchor.left) <= 2 &&
          Math.min(Math.abs(pop.top - anchor.bottom - 4), Math.abs(anchor.top - pop.bottom - 4)) <= 2,
        hit: el.contains(document.elementFromPoint(pop.left + pop.width / 2, pop.top + pop.height / 2))
      };
    });
    assert.deepEqual(await placement(), { topLayer: true, aligned: true, hit: true });
    const entranceShot = shot('bundle-modal-picker-entrance.png');
    if (entranceShot) await page.screenshot({ path: entranceShot });
    await dialog.evaluate(el => el.getAnimations().find(a => a.animationName === 'bm-modal-in').finish());
    assert.deepEqual(await placement(), { topLayer: true, aligned: true, hit: true });
    await suggestion.click();
    assert.equal(await model.evaluate(el => el === document.activeElement), true);
    assert.equal(await dialog.count(), 1, 'model suggestion keeps bundle dialog open');
    assert.equal(await model.inputValue(), 'claude-sonnet-4-6');
    await dialog.locator('.tr-bundle-effort').selectOption('high');
    assert.equal(await dialog.count(), 1, 'effort selection keeps bundle dialog open');
    await model.fill('sonnet');
    await menu.waitFor();
    await dialog.locator('.bm-modal-title').click();
    assert.equal(await menu.count(), 0, 'outside click dismisses the popup inside its dialog');
    await model.click();
    await menu.waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await model.evaluate(el => el === document.activeElement), true);
    assert.equal(await menu.count(), 0);
    assert.equal(await dialog.count(), 1, 'first Escape closes only combobox');
    await page.keyboard.press('Escape');
    assert.equal(await dialog.count(), 0, 'second Escape closes bundle dialog');
    assert.equal(await page.locator('#workflow-settings[open]').count(), 1, 'Escape preserves Settings');
    await openEditor('.tr-add-group');
    // The centre of the title row is Transfer, which keeps the panel open.
    await card.locator('.title-line').click({position:{x:4, y:4}});
    assert.equal(await insp.count(), 0, 'outside pointer closes creator');
    await card.screenshot({path:shot('inspector-floating-light.png')});
    console.log('floating: flip, height clamp, dialog nested menus, Escape and outside dismissal');

    // Exercise the production Settings chat dock, including the resulting
    // iframe resize. The fixture mounts the regular messenger without a runner.
    await page.evaluate(() => {
      window.WsCompanionMessenger.mount({reflex:false});
      window.WsCompanionMessenger.syncSettings();
    });
    await page.locator('#workflow-settings[data-settings-chat]').waitFor();
    await park('[data-node=review]');
    const chatBefore = await metrics('[data-node=review]');
    await openEditor('[data-node=review]');
    await waitUntil('side chat inspector positions below its trigger', async () => {
      const box = await metrics('[data-node=review]');
      return box.pop && box.position === 'fixed' && Math.abs(box.pop.top - (box.anchor.bottom + 6)) <= 2 ? true : { ok: false, detail: JSON.stringify(box) };
    });
    const chatAfter = await metrics('[data-node=review]');
    near(chatAfter.canvas.width, chatBefore.canvas.width, 'side chat canvas stays full width');
    near(chatAfter.pop.top, chatAfter.anchor.bottom + 6, 'side chat anchor');
    assert.ok(chatAfter.pop.left >= 7 && chatAfter.pop.right <= chatAfter.vw - 7);
    await page.locator('#workflow-settings').screenshot({path:shot('inspector-floating-side-chat-light.png')});
    await theme('dark');
    await page.locator('#workflow-settings').screenshot({path:shot('inspector-floating-side-chat-dark.png')});
    await theme('light');
    await insp.locator('.close').click();
    await page.evaluate(() => window.WsCompanionMessenger.dispose());
    await page.waitForFunction(() => !document.querySelector('#workflow-settings').hasAttribute('data-settings-chat'));
    console.log('floating: Settings side chat alignment, unchanged canvas width, dark/light themes');

    // Remount once under the listener probe, then remove an open inspector
    // through actual Settings navigation. All lifetime and popup hooks leave.
    await frame.locator('[data-settings-section=workflow]').click();
    await openSettings();
    await openEditor('.tr-add-group');
    await frame.locator('[data-settings-section=workflow]').click();
    await waitUntil('tier routing section unmounts cleanly', async () => {
      const state = await frame.locator('body').evaluate(() => ({
        card: !!document.querySelector('[data-tier-routing]'),
        tracked: window.__tierListenerTrack.map(x => x.type + ':' + x.fn.name)
      }));
      return (!state.card && state.tracked.length === 0) ? true : { ok: false, detail: JSON.stringify(state) };
    });
    assert.deepEqual(await frame.locator('body').evaluate(() =>
      window.__tierListenerTrack.map(x => x.type + ':' + x.fn.name)), [], 'section unmount releases all Tier Routing global listeners');
    await openSettings();
}


async function checkVisualGraph(ctx) {
  const { page, frame, card, origin, view, theme, openSettings, openEditor, closePanel, captureComparison, shot, drag } = ctx;
  const initial = await view();
  const fixture = JSON.parse(JSON.stringify(initial.stored));
  // Four depth columns, several user groups, explicit lead/caller routes and
  // an independently draggable exception. Keep the packaged nodes present.
  Object.assign(fixture.nodes, {
    humanic: { '*': '@lead.*' },
    critique: { '*': 'humanic:*' },
    review: { '*': 'critique:*', xlarge: '@caller.medium' },
    'fresh-reader-audit': { '*': 'review:*' },
    'caller-bypass': { '*': '@caller.small' },
    'caller-fallthrough': {},
    'lead-pinned': { '*': '@lead.large' }
  });
  const write = async value => {
    const current = await view();
    const response = await page.request.post(origin + '/api/config/set', {
      headers: { Origin: origin },
      data: { scope: 'global', key: 'agent.tier_routing', selectors: {}, revision: current.revision, value }
    });
    assert.equal(response.status(), 200, await response.text());
  };
  const uiRequests = [];
  const observe = req => {
    const u = new URL(req.url());
    if (!u.pathname.startsWith('/api/config/tier-routing')) return;
    uiRequests.push({ query: Object.fromEntries(u.searchParams), body: req.postDataJSON() });
  };
  await write(fixture);
  await page.evaluate(() => {
    localStorage.setItem('ws.settings.tierCaller', 'pi');
    localStorage.setItem('ws.settings.tierLead', 'claude');
  });
  page.on('request', observe);
  try {
    await page.reload();
    await openSettings();
    assert.equal(await card.locator('.tr-head').count(), 1, 'one slim header');
    assert.equal(await card.locator('.scope-bar, .prec, .scope-badge.glob, [data-tier-caller], [data-tier-lead]').count(), 0);
    assert.equal(await card.locator('.status').textContent(), '', 'valid unshadowed graph has no status pill');
    assert.equal(await card.locator('[data-tier-attention]').count(), 0);
    assert.match(await card.locator('[data-tier-scope-ident]').getAttribute('title'), /Project.*Global.*Package defaults/);
    assert.equal(await card.locator('[data-tier-save-path]').getAttribute('title'), initial.path);
    assert.equal(await card.locator('.term[data-id=caller]').count(), 1);
    assert.equal(await card.locator('.term[data-id="@caller"]').count(), 0, 'caller has a single palette card');
    assert.match(await card.locator('.term[data-id=caller] .tsub').textContent(), /dynamic/i);
    assert.match(await card.locator('.term[data-id="@lead"] .tsub').textContent(), /dynamic/i);
    const legendBar = card.locator('.legend-bar');
    assert.equal(await legendBar.count(), 1);
    assert.equal(await legendBar.evaluate(el => el.hidden && el.childElementCount === 0 && !el.textContent.trim()), true, 'legend bar hidden and empty');
    assert.equal(await card.locator('.kindkey, .dlg').count(), 0, 'removed legend and destination filters are absent');
    assert.equal(await card.locator('.node .bdg, .node .tag.mine, .node .caller-pill').count(), 0);
    const reviewPins = card.locator('[data-node=review] .opins:not(.single) .pin[data-selector]');
    assert.equal(await reviewPins.count(), 4, 'review renders the four-tooth output comb');
    const reviewXlarge = card.locator('[data-node=review] .opins:not(.single) .pin[data-selector=xlarge]');
    assert.equal(await reviewXlarge.count(), 1);
    assert.equal(await reviewXlarge.getAttribute('title'), null, 'teeth carry no native title');
    assert.equal(await card.locator('[data-node=review] .opins:not(.single) .pin[data-selector=xlarge].on').count(), 1, 'review xlarge tooth is mapped');
    await checkToothHitboxes({ page, card, drag, closePanel });
    const decision = card.locator('[data-node=decision]');
    assert.equal(await decision.locator('.pin[data-pin-tier="single"]').count(), 1, 'decision renders one single output pin');
    assert.equal(await decision.locator('.opins.single .pin[data-pin-tier="single"]').count(), 1);
    assert.equal(await decision.locator('.pin[data-pin-tier="small"], .pin[data-pin-tier="medium"], .pin[data-pin-tier="large"], .pin[data-pin-tier="xlarge"], .pin[data-selector]').count(), 0, 'decision has no per-tier exception pins');
    const decisionTier = decision.locator('.single-szl');
    assert.equal(await decisionTier.count(), 1, 'decision carries one nominal tier insignia');
    assert.equal(await decisionTier.getAttribute('data-tier-icon'), 'small', 'decision nominal tier is small');
    assert.ok(await card.locator('.wire.exc.d-caller').count());
    assert.ok(await card.locator('.wire.d-lead.dash').count());
    assert.equal(await card.locator('[data-node=caller-fallthrough].unavail, [data-node=caller-bypass].unavail, [data-node=lead-pinned].unavail').count(), 0);
    assert.equal(await card.locator('[data-node=ticket-selector].unavail').count(), 1, 'real concrete AGY unavailability remains visible');
    assert.equal(await card.locator('.term[data-id="h:agy"][data-tier-unavailable=agy] .unavail-mark').count(), 1, 'concrete unavailable terminal retains its warning');

    const truncatedNames = [];
    // Measure the actual name elements at both viewport sizes, including
    // off-screen columns: horizontal scrolling must preserve full label width.
    for (const width of [1440, 780]) {
      await page.setViewportSize({ width, height: 1800 });
      for (const mode of ['dark', 'light']) {
        await theme(mode);
        await card.locator('.wire').first().waitFor();
        const metrics = await card.evaluate(el => {
          const names = Array.from(el.querySelectorAll('.node .nm'));
          const levels = new Set(names.map(n => Math.round(n.closest('.node').getBoundingClientRect().left)));
          const content = el.closest('.scontent');
          return {
            count: names.length, levels: levels.size,
            truncated: names.filter(n => n.scrollWidth > n.clientWidth + 0.5).map(n => ({ name: n.textContent, scroll: n.scrollWidth, width: n.clientWidth })),
            overflow: content.scrollWidth - content.clientWidth,
            scrolls: el.querySelector('.gscroll').scrollWidth > el.querySelector('.gscroll').clientWidth,
            minColumn: Math.min(...names.map(n => n.closest('.node').getBoundingClientRect().width))
          };
        });
        assert.ok(metrics.count >= initial.nodes.length, JSON.stringify(metrics));
        assert.ok(metrics.levels >= 4, 'expanded four-level fixture: ' + JSON.stringify(metrics));
        if (metrics.truncated.length) truncatedNames.push({ width, mode, names: metrics.truncated });
        assert.ok(metrics.minColumn >= 248, JSON.stringify(metrics));
        assert.ok(metrics.overflow <= 1, 'overflow stays inside graph: ' + JSON.stringify(metrics));
        if (width === 780) assert.equal(metrics.scrolls, true);
        await page.mouse.move(0, 0);
        await captureComparison(width === 1440 ? 'live-global-' + mode + '.png' : 'live-global-narrow-780-' + mode + '.png');
        console.log('visual: ' + width + ' ' + mode + ' ' + metrics.truncated.length + ' / ' + metrics.count + ' truncated names across ' + metrics.levels + ' levels' + (metrics.truncated.length ? ': ' + JSON.stringify(metrics.truncated) : ''));
      }
    }
    await page.setViewportSize({ width: 1440, height: 1800 });
    await theme('dark');
    const neutral = async locator => {
      const text = await locator.textContent();
      assert.match(text, /dynamic|@caller|@lead/i, text);
      assert.doesNotMatch(text, /(?:codex|claude|agy|pi-rpc|werk)\.(?:\*|small|medium|large|xlarge)|gpt-|gemini-|sonnet|opus|haiku/i);
    };
    // The card margin (not its center tier segments) carries whole-card focus.
    await card.locator('[data-node=humanic]').hover({ position: { x: 8, y: 10 } });
    const tip = card.locator('.tr-tip.on');
    await tip.waitFor();
    await neutral(tip);
    assert.match(await tip.locator('.tt-route').textContent(), /humanic.*Root lead/i);
    assert.match(await tip.textContent(), /Direct target|Children/i);
    assert.match(await tip.locator('.tt-path').textContent(), /@lead/);
    const bounds = await card.locator('[data-node=humanic]').evaluate(el => {
      const n = el.getBoundingClientRect(), t = el.closest('.tr-card').querySelector('.tr-tip').getBoundingClientRect();
      return { node: { left:n.left, right:n.right, top:n.top, bottom:n.bottom }, tip: { left:t.left, top:t.top, width:t.width, height:t.height }, vw:innerWidth, vh:innerHeight, pointer:getComputedStyle(el.closest('.tr-card').querySelector('.tr-tip')).pointerEvents };
    });
    assert.ok(Math.abs(bounds.tip.left - Math.max(8, Math.min(bounds.node.left + 14, bounds.vw - bounds.tip.width - 8))) <= 1, JSON.stringify(bounds));
    const below = bounds.node.bottom + 6;
    const expectedTop = Math.max(8, Math.min(below + bounds.tip.height > bounds.vh - 8 ? bounds.node.top - bounds.tip.height - 6 : below, bounds.vh - bounds.tip.height - 8));
    assert.ok(Math.abs(bounds.tip.top - expectedTop) <= 1, JSON.stringify(bounds));
    assert.equal(bounds.pointer, 'none');
    await neutral(card.locator('.trace'));
    assert.equal(await card.locator('[data-node=fresh-reader-audit].lit').count(), 1, 'node hover includes full upstream chain');
    assert.equal(await card.locator('.term[data-id="@lead"].lit').count(), 1, 'node hover includes downstream terminal');
    await page.locator('#workflow-settings').screenshot({ path: shot('live-hover-tip-dark.png') });

    const skey = card.locator('.skey');
    const leadTerm = card.locator('.term[data-id="@lead"]');
    await leadTerm.hover();
    assert.equal(await card.evaluate(el => el.classList.contains('focusing')), true, 'terminal hover focuses chain');
    assert.equal(await card.locator('[data-node=humanic].lit').count(), 1, 'terminal hover lights upstream chain');
    assert.ok(await card.locator('.wire.d-lead.lit').count(), 'terminal hover lights destination wires');
    await leadTerm.click();
    await skey.hover();
    assert.equal(await leadTerm.evaluate(el => el.classList.contains('pinned')), false, 'clicking @lead terminal no longer pins');
    assert.equal(await card.evaluate(el => el.classList.contains('focusing')), false, 'terminal click leaves no chain focus');

    const wireKey = 'critique>n:humanic>*';
    const wireHits = card.locator(`.whit[data-key="${wireKey}"]`);
    const wireCount = await wireHits.count();
    assert.ok(wireCount >= 1, 'critique wildcard lane has a wire hit path');
    let point = null;
    for (let i = 0; i < wireCount && !point; i++) {
      point = await wireHits.nth(i).evaluate(el => {
        const scroller = el.closest('.gscroll');
        if (!scroller) return null;
        const len = el.getTotalLength();
        const center = el.getPointAtLength(len * 0.5);
        const c = new DOMPoint(center.x, center.y).matrixTransform(el.getScreenCTM());
        const before = scroller.getBoundingClientRect();
        scroller.scrollLeft += c.x - (before.left + scroller.clientWidth / 2);
        scroller.scrollTop += c.y - (before.top + scroller.clientHeight / 2);
        const sr = scroller.getBoundingClientRect();
        for (const ratio of [0.5, 0.4, 0.6, 0.3, 0.7, 0.2, 0.8, 0.1, 0.9]) {
          const p = el.getPointAtLength(len * ratio);
          const screen = new DOMPoint(p.x, p.y).matrixTransform(el.getScreenCTM());
          if (screen.x < sr.left || screen.x > sr.right || screen.y < sr.top || screen.y > sr.bottom) continue;
          if (document.elementFromPoint(screen.x, screen.y) === el) return { x: screen.x, y: screen.y };
        }
        return null;
      });
    }
    assert.ok(point, 'wire has a visible hit point inside .gscroll');
    const iframe = await page.locator('#workflow-settings-card > iframe').boundingBox();
    assert.ok(iframe, 'settings iframe is visible for wire pointer coordinates');
    await page.mouse.move(iframe.x + point.x, iframe.y + point.y);
    assert.ok(await card.locator(`.wire[data-key="${wireKey}"].lit`).count() >= 1, 'wire hover lights the edge');
    assert.equal(await card.locator('[data-node=fresh-reader-audit].lit').count(), 1, 'wire hover lights the upstream chain');
    await page.mouse.click(iframe.x + point.x, iframe.y + point.y);
    await skey.hover();
    assert.ok(await card.locator(`.wire[data-key="${wireKey}"].lit`).count() >= 1, 'pinned wire stays lit after hover clears');
    assert.equal(await card.evaluate(el => el.classList.contains('focusing')), true, 'pinned wire keeps chain focus');
    await page.locator('#workflow-settings').screenshot({ path: shot('live-pinned-wire-dark.png') });

    await openEditor('[data-node=caller-bypass]');
    assert.equal(await card.locator('[data-tier-inspector]').count(), 1, 'node click opens inspector');
    await page.keyboard.press('Escape');
    assert.equal(await card.locator('[data-tier-inspector]').count(), 0, 'first Escape closes inspector');
    await skey.hover();
    assert.ok(await card.locator(`.wire[data-key="${wireKey}"].lit`).count() >= 1, 'inspector Escape preserves pinned wire');
    assert.equal(await card.evaluate(el => el.classList.contains('focusing')), true, 'inspector Escape preserves pinned wire focus');
    await page.keyboard.press('Escape');
    assert.equal(await card.evaluate(el => el.classList.contains('focusing')), false, 'second Escape clears pinned edge focus');
    assert.equal(await page.locator('#workflow-settings[open]').count(), 1);

    await openEditor('[data-node=decision]');
    const decisionInspector = card.locator('[data-tier-inspector]');
    assert.equal(await decisionInspector.locator('.tr-single-info').count(), 1, 'decision inspector explains the single-source role');
    assert.equal(await decisionInspector.locator('.tag.single-tag').count(), 1);
    assert.equal(await decisionInspector.locator('.tr-single-resolved').count(), 1);
    assert.equal(await decisionInspector.locator('[data-exception]').count(), 0, 'decision inspector has no per-tier exceptions');
    const decisionTarget = decisionInspector.locator('[data-insp-ctl="*:target"]');
    assert.equal(await decisionTarget.count(), 1);
    assert.equal(await decisionTarget.isEnabled(), true, 'decision inspector remains editable');
    assert.equal(await decisionInspector.locator('[data-insp-ctl="*:mode-tier"]').isEnabled(), true, 'decision inspector exposes editable tier mode');
    await page.keyboard.press('Escape');
    assert.equal(await card.locator('[data-tier-inspector]').count(), 0, 'decision inspector closes with Escape');

    await openEditor('[data-node=caller-bypass]');
    await neutral(card.locator('[data-tier-inspector] .tlines'));
    const bypass = card.locator('.tr-bare-bypass-chk');
    assert.equal(await bypass.isChecked(), true);
    assert.equal(await bypass.isEnabled(), true);
    await page.locator('#workflow-settings').screenshot({ path: shot('live-inspector-caller-toggle-dark.png') });
    await closePanel();
    assert.ok(uiRequests.some(x => x.query.scope === 'global'));
    for (const req of uiRequests) {
      assert.equal(Object.hasOwn(req.query, 'harness'), false, JSON.stringify(req));
      assert.equal(Object.hasOwn(req.query, 'lead_harness'), false, JSON.stringify(req));
      assert.equal(Object.hasOwn(req.body || {}, 'harness'), false, JSON.stringify(req));
      assert.equal(Object.hasOwn(req.body || {}, 'lead_harness'), false, JSON.stringify(req));
    }
    assert.deepEqual(await page.evaluate(() => [
      localStorage.getItem('ws.settings.tierCaller'), localStorage.getItem('ws.settings.tierLead')
    ]), ['pi', 'claude'], 'obsolete simulation storage is ignored');
    return truncatedNames;
  } finally {
    page.off('request', observe);
    await write(initial.stored);
    await page.reload();
    await openSettings();
    await theme('light');
  }
}

// checkToothHitboxes pins the (7477) pointer contract on review's
// {'*': 'critique:*', xlarge: '@caller.medium'} fixture: side teeth stay
// mounted geometric anchors that never win a hit test (at rest or while
// dragging), a card-side tooth click selects the card, center segments carry
// single-tier hover focus, and segment drags snap to the matching teeth.
async function checkToothHitboxes(ctx) {
  const { page, card, drag, closePanel } = ctx;
  const review = card.locator('[data-node=review]');
  const seg = tier => review.locator('.tstrip.src .tseg[data-tier-grab=' + tier + ']');
  const teeth = async (sel, label) => {
    const rows = await card.evaluate((root, s) => Array.from(root.querySelectorAll(s)).map(el => {
      const r = el.getBoundingClientRect(), g = el.closest('.gscroll'), gr = g && g.getBoundingClientRect();
      const x = r.left + r.width / 2, y = r.top + r.height / 2;
      const seen = r.width > 0 && x > 0 && y > 0 && x < innerWidth && y < innerHeight && (!gr || (x > gr.left && x < gr.right && y > gr.top && y < gr.bottom));
      const hit = seen ? el.ownerDocument.elementFromPoint(x, y) : null;
      return { pe: getComputedStyle(el).pointerEvents, seen, tooth: !!(hit && hit.closest('.pin, .ipin, .port')) };
    }), sel);
    assert.ok(rows.length && rows.some(r => r.seen), label + ' are mounted and in view');
    assert.ok(rows.every(r => r.pe === 'none' && !r.tooth), label + ' never win a hit test: ' + JSON.stringify(rows));
  };
  await review.evaluate(el => el.scrollIntoView({ block: 'center', inline: 'center' }));
  await teeth('.opins .pin', 'resting outgoing teeth');
  await teeth('.ipins .ipin.pin', 'resting incoming teeth');
  const tooth = review.locator('[data-pin-out=xlarge]');
  const inner = await tooth.evaluate(el => {
    const r = el.getBoundingClientRect(), hit = el.ownerDocument.elementFromPoint(r.left + 2, r.top + r.height / 2);
    const node = hit && hit.closest('[data-node]');
    return { node: node ? node.dataset.node : '', tooth: !!(hit && hit.closest('.pin')) };
  });
  assert.deepEqual(inner, { node: 'review', tooth: false }, 'the card-side half of a tooth hits its card');
  const box = await tooth.boundingBox();
  await page.mouse.click(box.x + 2, box.y + box.height / 2);
  await card.locator('[data-tier-inspector]').waitFor();
  assert.equal(await review.evaluate(el => el.classList.contains('sel')), true, 'card-side tooth click selects the card');
  await closePanel();
  const lit = () => card.evaluate(root => Array.from(root.querySelectorAll('.wire.lit')).map(w => w.dataset.lane || ''));
  const host = await review.boundingBox();
  await page.mouse.move(host.x + 8, host.y + host.height / 2);
  await seg('xlarge').hover();
  await waitUntil('xlarge segment lights only its tier wires', async () => {
    const lanes = await lit();
    return lanes.length && lanes.every(k => k.startsWith('review>') && k.endsWith('>xlarge')) ? true : { ok: false, detail: JSON.stringify(lanes) };
  });
  await seg('small').hover();
  await waitUntil('small segment without its own lane lights no wire', async () => {
    const lanes = await lit();
    return lanes.length === 0 ? true : { ok: false, detail: JSON.stringify(lanes) };
  });
  const near = (a, b, label) => assert.ok(Math.abs(a[0] - b[0]) < 1 && Math.abs(a[1] - b[1]) < 1, label + ': ' + JSON.stringify([a, b]));
  await drag(seg('xlarge'), card.locator('[data-id="h:codex"] .tstrip.drop .tseg[data-drop-tier=large]'), { cancel: true, hold: async () => {
    await teeth('.tr-card.dragging .ipins .ipin.pin', 'dragging incoming teeth');
    const snap = await card.evaluate(root => {
      const c = el => { const r = el.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; };
      const n = root.querySelector('.rubber-path').getAttribute('d').match(/-?[\d.]+/g).map(Number);
      return { start: n.slice(0, 2), end: n.slice(-2), from: c(root.querySelector('[data-node=review] [data-pin-out=xlarge]')), to: c(root.querySelector('[data-id="h:codex"] [data-pin-in=large]')) };
    });
    near(snap.start, snap.from, 'segment drag starts at the xlarge output tooth');
    near(snap.end, snap.to, 'exact drop segment snaps to the large input tooth');
  } });
}

async function checkDynamicRouting(ctx) {
  const { page, card, origin, view, row, drag, save, openEditor, panel, closePanel, openSettings, setScope, pickTier, ws1ID, wt1ID, shot } = ctx;
  const SIZES = ['small', 'medium', 'large', 'xlarge'];
  const plain = value => JSON.parse(JSON.stringify(value));
  const traceOf = (v, name, size) => v.nodes.find(n => n.name === name).routes.find(r => r.size === size).trace;
  let proj;
    // UI requests are harness-neutral. Explicit optional contexts still
    // work for older API callers (T0) through GET and preview POST.
    const neutralRequests = [];
    const recordNeutral = req => {
      const url = new URL(req.url());
      if (url.pathname.startsWith('/api/config/tier-routing')) neutralRequests.push({
        query: Object.fromEntries(url.searchParams), body: req.postDataJSON()
      });
    };
    page.on('request', recordNeutral);
    assert.equal(await card.locator('[data-tier-caller], [data-tier-lead]').count(), 0);
    assert.match(await card.locator('[data-id=caller] .tsub').textContent(), /dynamic/i);
    assert.match(await card.locator('[data-id="@lead"] .tsub').textContent(), /dynamic/i);
    assert.match(await row('small').locator('option[value=""]').textContent(), /caller/i);
    assert.doesNotMatch(await row('small').locator('option[value=""]').textContent(), /codex|claude|agy/i);

    // A user node's primary caller drop clears the explicit pointer.
    await openEditor('[data-node=lead-explore]');
    // Successful previews replace the edited control when rebuilding the inspector.
    const primaryHarnessInput = await panel.locator('.prow select').first().elementHandle();
    await panel.locator('.prow select').first().selectOption('harness:claude');
    await primaryHarnessInput.waitForElementState('hidden');
    await drag(card.locator('[data-node=lead-explore]'), card.locator('[data-id=caller]'), {
      clean: true,
      hold: async () => {
        assert.match(await card.locator('.dragtip').textContent(), /caller/i);
        assert.doesNotMatch(await card.locator('.dragtip').textContent(), /codex|claude|agy/i);
      }
    });
    await openEditor('[data-node=lead-explore]');
    const bypass = () => panel.locator('.tr-bare-bypass-chk');
    assert.equal(await bypass().isChecked(), false);
    assert.equal(await bypass().isEnabled(), true);
    const bypassOffInput = await bypass().elementHandle();
    await bypass().check();
    await bypassOffInput.waitForElementState('hidden');
    assert.equal(await bypass().isChecked(), true);
    const primarySizeInput = await panel.locator('.prow .sizesel').first().elementHandle();
    await panel.locator('.prow .sizesel').first().selectOption('medium');
    await primarySizeInput.waitForElementState('hidden');
    await save();
    proj = await view('project');
    assert.equal(proj.stored.nodes['lead-explore']['*'], '@caller.medium', 'toggle and size pin persist explicitly');
    await openEditor('[data-node=lead-explore]');
    const bypassOnInput = await bypass().elementHandle();
    await bypass().uncheck();
    await bypassOnInput.waitForElementState('hidden');
    await save();
    proj = await view('project');
    assert.equal(proj.stored.nodes['lead-explore']['*'], undefined, 'toggle OFF omits the pointer');

    const noDefault = proj.nodes.find(n => n.kind !== 'user' && !(n.defaults && n.defaults['*']));
    assert.ok(noDefault, 'fixture includes a builtin with no packaged primary pointer');
    await drag(card.locator('[data-node="' + noDefault.name + '"]'), card.locator('[data-id=caller]'), { clean: true });
    await openEditor('[data-node="' + noDefault.name + '"]');
    assert.equal(await bypass().isChecked(), false, 'builtin without packaged default falls through');
    assert.equal(await bypass().isEnabled(), true);

    // A defaulted role must keep an explicit pointer or omission would
    // restore its packaged default; the bypass toggle therefore locks ON.
    await drag(card.locator('[data-node=delegate-implementer]'), card.locator('[data-id=caller]'));
    await save();
    proj = await view('project', 'codex', 'claude');
    assert.equal(proj.stored.nodes['delegate-implementer']['*'], '@caller.*');
    await openEditor('[data-node=delegate-implementer]');
    assert.equal(await panel.locator('.prow select').first().inputValue(), 'caller:');
    assert.equal(await bypass().isChecked(), true);
    assert.equal(await bypass().isDisabled(), true);
    assert.match(await panel.locator('.tr-bare-bypass-hint').textContent(), /packaged|default/i);
    assert.match(await panel.locator('[data-via="@caller"]').first().textContent(), /@caller/);
    assert.doesNotMatch(await panel.locator('.tlines').textContent(), /codex\.|claude\.|gpt-|sonnet/);

    // Bundle-first preview: an explicit @caller target lists, per bundle,
    // the sizes that stay on it and the ones that fall back to the harness,
    // straight from the backend view's bundles[].dynamic.
    const bundleFirst = panel.locator('section[data-tier-bundle-first="1"]');
    await bundleFirst.waitFor({ state: 'visible' });
    assert.match(await bundleFirst.locator('.tr-dyn-hint').textContent(), /bundle/i);
    const dynSizes = async (bundle, kind) => bundleFirst.locator('[data-tier-bundle-first-row="' + bundle + '"] [data-tier-bundle-first="' + kind + '"] [data-size]')
      .evaluateAll(els => els.map(el => el.dataset.size));
    // Earlier steps edit cost-saver's slots, so expectations follow the
    // stored definitions; pi-fast-mix (small and large only) is untouched.
    const storedBundles = (await view('global')).stored.bundles;
    const definedSizes = name => storedBundles[name].slots ? SIZES.filter(s => storedBundles[name].slots[s]) : SIZES;
    for (const name of ['cost-saver', 'pi-fast-mix', 'opus-max']) {
      assert.deepEqual(await dynSizes(name, 'stays'), definedSizes(name), name + ' keeps its defined slots');
      assert.deepEqual(await dynSizes(name, 'fallback'), SIZES.filter(s => !definedSizes(name).includes(s)), name + ' empty slots fall back to the harness');
    }
    assert.deepEqual(await dynSizes('pi-fast-mix', 'fallback'), ['medium', 'xlarge'], 'multi-slot bundle with empty slots falls back for them');
    assert.deepEqual(await dynSizes('opus-max', 'stays'), SIZES, 'single-slot bundle stays on itself at every size');
    assert.equal(await bundleFirst.locator('[data-tier-bundle-first-row="opus-max"] [data-tier-bundle-first="fallback"]').count(), 0);
    assert.match(await bundleFirst.locator('[data-tier-bundle-first-row="pi-fast-mix"] [data-tier-bundle-first="stays"] [data-size=small] [data-tier-icon]').getAttribute('title'), /pi-fast-mix:small.*gpt-5\.6-luna/);
    const piFallback = bundleFirst.locator('[data-tier-bundle-first-row="pi-fast-mix"] [data-tier-bundle-first="fallback"]');
    assert.match(await piFallback.textContent(), /harness/i);
    assert.doesNotMatch(await piFallback.evaluate(el => el.innerText + ' ' + Array.from(el.querySelectorAll('[title]')).map(x => x.title).join(' ')), /codex|claude|agy|werk/i, 'fallback rows stay harness-neutral');
    const dynView = await view('project');
    const piMix = dynView.bundles.find(b => b.name === 'pi-fast-mix');
    assert.deepEqual(piMix.dynamic.map(d => [d.size, d.bundle_hit]), [['small', true], ['medium', false], ['large', true], ['xlarge', false]]);
    assert.ok(piMix.dynamic.filter(d => !d.bundle_hit).every(d => d.route.bundle_fallback === 'pi-fast-mix'), JSON.stringify(piMix.dynamic));
    assert.match(await panel.locator('.prow select').first().locator('option[value="lead:@lead"]').textContent(), /Root lead bundle or harness/);
    if (shot('x')) await panel.screenshot({ path: shot('inspector-bundle-first.png'), animations: 'disabled' });

    const defaultTarget = () => panel.locator('.prow select').first();
    const primaryCallerInput = await defaultTarget().elementHandle();
    await defaultTarget().selectOption('lead:@lead');
    await primaryCallerInput.waitForElementState('hidden');
    const leadSizeInput = await panel.locator('.prow .sizesel').first().elementHandle();
    await panel.locator('.prow .sizesel').first().selectOption('large');
    await leadSizeInput.waitForElementState('hidden');
    const smallExceptionInput = await (await pickTier('small')).elementHandle();
    await smallExceptionInput.selectOption('caller:@caller');
    await smallExceptionInput.waitForElementState('hidden');
    assert.match(await panel.locator('option[value="caller:@caller"]').first().textContent(), /Caller bundle or harness/);
    assert.equal(await card.locator('[data-node=delegate-implementer] .pin[data-selector=small]').count(), 1);
    assert.match(await panel.locator('[data-via="@lead"]').first().textContent(), /@lead/);
    await card.locator('.wire.explicit-lead').first().waitFor({ state: 'attached' });
    await card.locator('.wire.explicit-caller').first().waitFor({ state: 'attached' });
    assert.ok(await card.locator('.wire.explicit-lead').count());
    assert.ok(await card.locator('.wire.explicit-caller').count());
    await closePanel();
    for (const kind of ['caller', 'lead']) for (const size of ['*', ...SIZES]) {
      assert.equal(await row('small').locator('option[value="@' + kind + '.' + size + '"]').count(), 1);
    }
    const bareSmallInput = await row('small').locator('select').elementHandle();
    await row('small').locator('select').selectOption('@caller.medium');
    await bareSmallInput.waitForElementState('hidden');
    await drag(row('large').locator('.bn'), card.locator('[data-id="@lead"]'));
    await save();
    proj = await view('project', 'codex', 'claude');
    assert.equal(proj.stored.nodes['delegate-implementer']['*'], '@lead.large');
    assert.equal(proj.stored.nodes['delegate-implementer'].small, '@caller.*');
    assert.equal(proj.stored.bare.small, '@caller.medium');
    assert.equal(proj.stored.bare.large, '@lead.*');
    assert.match(traceOf(proj, 'delegate-implementer', 'large'), /claude.large \[@lead\]/);
    assert.match(traceOf(proj, 'delegate-implementer', 'small'), /codex.small \[@caller\]/);

    const exception = () => card.locator('[data-node=delegate-implementer] .tstrip.src .tseg[data-tier-grab=small]');
    await drag(exception(), card.locator('[data-id="@lead"]'));
    await save();
    assert.equal((await view('project')).stored.nodes['delegate-implementer'].small, '@lead.*', 'ring drag retains its selector');
    await drag(exception(), card.locator('[data-id=caller]'));
    await save();
    proj = await view('project');
    assert.equal(proj.stored.nodes['delegate-implementer'].small, '@caller.*', 'caller exception drop stays explicit');
    assert.equal(proj.stored.nodes['delegate-implementer']['*'], '@lead.large', 'exception drops leave the primary pointer intact');

    const exact = plain(proj.stored);
    await page.reload();
    await openSettings();
    await setScope('project');
    await openEditor('[data-node=lead-explore]');
    const xlargeExceptionInput = await (await pickTier('xlarge')).elementHandle();
    await xlargeExceptionInput.selectOption('lead:@lead');
    await xlargeExceptionInput.waitForElementState('hidden');
    await save();
    const roundTrip = (await view('project')).stored;
    assert.deepEqual(plain(roundTrip.nodes['delegate-implementer']), exact.nodes['delegate-implementer']);
    assert.deepEqual(plain(roundTrip.bare), exact.bare);
    assert.equal(roundTrip.nodes['lead-explore']['*'], undefined, 'unrelated save preserves omission');

    assert.ok(neutralRequests.some(x => x.query.scope));
    assert.ok(neutralRequests.some(x => x.body && Object.hasOwn(x.body, 'value')), 'real edits sent previews');
    for (const req of neutralRequests) for (const field of ['harness', 'lead_harness']) {
      assert.equal(Object.hasOwn(req.query, field), false, JSON.stringify(req));
      assert.equal(Object.hasOwn(req.body || {}, field), false, JSON.stringify(req));
    }
    page.off('request', recordNeutral);
    const t0 = await page.request.post(origin + '/api/config/tier-routing/preview', {
      headers: { Origin: origin }, data: {
        scope: 'project', target: ws1ID, context: { worktree: wt1ID, session: '' },
        harness: 'codex', lead_harness: 'claude', value: roundTrip
      }
    });
    assert.equal(t0.status(), 200, await t0.text());
    const explicitPreview = await t0.json();
    assert.match(traceOf(explicitPreview, 'delegate-implementer', 'small'), /codex.small \[@caller\]/);
    assert.match(traceOf(explicitPreview, 'delegate-implementer', 'large'), /claude.large \[@lead\]/);
    console.log('dynamic: unified caller drops, bypass toggle/lock, ring drags, exact persistence, neutral UI requests and optional T0 contexts');
}

module.exports = { createTierRoutingHelpers, checkFloatingInspectors, checkPointerModes, checkVisualGraph, checkDynamicRouting };
