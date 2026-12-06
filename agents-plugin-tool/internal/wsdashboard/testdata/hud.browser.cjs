// Compact horizontal icon org-chart HUD acceptance against roster-hud-v2.
// env: HUD_BASE, HUD_MOCKUP (path to roster-hud-v2.html), HUD_SHOTS (optional dir).
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.HUD_BASE;
const switcher = process.env.HUD_SWITCH;
const mockup = process.env.HUD_MOCKUP;
const shots = process.env.HUD_SHOTS;

async function openSession(b, scenario, { width = 1280, height = 840, scheme = 'dark', captureStreams = false } = {}) {
  if (scenario) await fetch(`${switcher}?s=${scenario}`);
  const ctx = await b.newContext({ viewport: { width, height }, deviceScaleFactor: 2, colorScheme: scheme, locale: 'ko-KR' });
  if (captureStreams) await ctx.addInitScript(() => {
    const NativeWebSocket = window.WebSocket;
    window.hudFixtureSockets = [];
    window.WebSocket = class extends NativeWebSocket {
      constructor(...args) { super(...args); window.hudFixtureSockets.push(this); }
    };
  });
  await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  const tab = await ctx.newPage();
  const errors = [];
  tab.on('pageerror', e => errors.push(e.message));
  await tab.goto(`${base}/s/livesession`);
  const frame = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await frame.locator('#agisland[data-mode="compact"]:not([hidden])').waitFor();
  await frame.waitForTimeout(350);
  return { ctx, tab, frame, errors };
}

async function chooseTheme(tab, frame, theme) {
  const openedRail = !await tab.locator('#gear').isVisible();
  if (openedRail) await tab.locator('#railbtn').click();
  await tab.locator('#gear').click();
  await tab.locator(`#gmenu [data-theme-set="${theme}"]`).click();
  await tab.locator(`html[data-theme="${theme}"]`).waitFor();
  await frame.locator(`html[data-theme="${theme}"]`).waitFor();
  await tab.keyboard.press('Escape');
  if (openedRail) {
    await tab.keyboard.press('Escape');
    await tab.locator('html:not(.rail-open)').waitFor();
  }
}

async function checkKeyedRebuild(frame) {
  const result = await frame.evaluate(async () => {
    const tree = document.getElementById('r-tree');
    const carrier = tree.querySelector('.ag-hud-data');
    const compact = document.getElementById('agcompact');
    const idle = document.getElementById('agidle');
    const pop = document.getElementById('agpop');
    const original = carrier.textContent;
    const source = JSON.parse(original);
    const node = id => compact.querySelector(`.hud-node[data-id="${id}"]`);
    const project = data => {
      carrier.textContent = JSON.stringify(data);
      window.wsHud.project(tree, compact, idle, pop, () => {});
    };
    const h3 = node('h3'), h4 = node('h4'), h5 = node('h5');
    const ring = h3.querySelector('.hud-ring');
    const spinAnim = () => ring.getAnimations({ subtree: true }).find(a => a.animationName === 'ws-ring-chase');
    const animation = spinAnim();
    const delay = id => parseFloat(node(id).querySelector('.hud-ring').style.getPropertyValue('--ws-phase'));
    const ringNames = ['h3', 'h5'].map(id => getComputedStyle(node(id).querySelector('.ws-ring-head')).animationName);
    await new Promise(resolve => setTimeout(resolve, 65));
    project(source);
    const same = node('h3') === h3 && node('h4') === h4 && node('h5') === h5 &&
      node('h3').querySelector('.hud-ring') === ring && spinAnim() === animation;
    // In-place tool -> thinking -> tool keeps static rings and eases state colors over 0.5s.
    const toolRingStyle = getComputedStyle(ring);
    const beforeToolArc = toolRingStyle.getPropertyValue('--ws-ring-c').trim();
    const beforeToolTip = toolRingStyle.getPropertyValue('--ws-ring-c').trim();
    const beforeToolBg = toolRingStyle.backgroundColor;
    const beforeToolDelay = delay('h3');
    const beforeToolStamp = ring.wsAnimationStamp;
    const beforeToolTransition = toolRingStyle.transitionProperty;
    const beforeToolDuration = toolRingStyle.transitionDuration;
    const inPlaceThink = structuredClone(source);
    inPlaceThink.roots.find(r => r.id === 'h1').children.find(c => c.id === 'h2').children.find(c => c.id === 'h3').state = 'thinking';
    project(inPlaceThink);
    const sameAnimThink = spinAnim() === animation;
    const thinkDelayInPlace = delay('h3');
    const thinkStampInPlace = ring.wsAnimationStamp;
    const thinkAnimName = getComputedStyle(ring.querySelector('.ws-ring-head')).animationName;
    const activeTransitions = ring.getAnimations().map(a => a.transitionProperty).filter(Boolean).sort();
    await new Promise(resolve => setTimeout(resolve, 600));
    const thinkRingStyle = getComputedStyle(ring);
    const afterThinkArc = thinkRingStyle.getPropertyValue('--ws-ring-c').trim();
    const afterThinkTip = thinkRingStyle.getPropertyValue('--ws-ring-c').trim();
    const afterThinkBg = thinkRingStyle.backgroundColor;
    project(source);
    const sameAnimBackToTool = spinAnim() === animation;
    const backToToolDelay = delay('h3');
    const backToToolStamp = ring.wsAnimationStamp;
    await new Promise(resolve => setTimeout(resolve, 600));
    const settledToolStyle = getComputedStyle(ring);
    const settledToolArc = settledToolStyle.getPropertyValue('--ws-ring-c').trim();
    const settledToolTip = settledToolStyle.getPropertyValue('--ws-ring-c').trim();
    const settledToolBg = settledToolStyle.backgroundColor;

    const changed = structuredClone(source);
    const h2 = changed.roots.find(r => r.id === 'h1').children.find(c => c.id === 'h2');
    h2.children.reverse();
    h2.children.find(c => c.id === 'h3').state = 'thinking';
    h2.children.find(c => c.id === 'h3').label = 'sym-extract-updated';
    project(changed);
    const reordered = [...node('h2').closest('.tree-node').querySelector('.tree-kids').children]
      .map(w => w.querySelector('.hud-node').getAttribute('data-id'));
    const updated = node('h3') === h3 && node('h3').querySelector('.hud-ring') === ring &&
      node('h3').getAttribute('data-state') === 'thinking' &&
      node('h3').getAttribute('aria-label').includes('sym-extract-updated') &&
      node('h4') === h4 && node('h5') === h5;
    const thinkingDelay = delay('h3');
    h2.children = h2.children.filter(c => c.id !== 'h4');
    project(changed);
    const removed = !node('h4') && node('h3') === h3;
    project(source);
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const remountedAnimationName = getComputedStyle(node('h4').querySelector('.ws-ring-head')).animationName;
    const remounted = node('h4') !== h4 && node('h3') === h3 && node('h5') === h5;
    carrier.textContent = original;
    return { same, hasAnimation: !!animation, ringNames, reordered, updated, thinkingDelay, removed, remounted, remountedAnimationName,
      beforeToolArc, beforeToolTip, beforeToolBg, beforeToolDelay, beforeToolStamp,
      beforeToolTransition, beforeToolDuration,
      sameAnimThink, thinkDelayInPlace, thinkStampInPlace, thinkAnimName, activeTransitions,
      afterThinkArc, afterThinkTip, afterThinkBg,
      sameAnimBackToTool, backToToolDelay, backToToolStamp,
      settledToolArc, settledToolTip, settledToolBg,
      animationName: getComputedStyle(ring.querySelector('.ws-ring-head')).animationName };
  });
  assert.equal(result.same, true, 'stable keys preserve buttons and static rings');
  assert.equal(result.hasAnimation, true, 'tool ring runs stepped chase');
  assert.deepEqual(result.ringNames, ['ws-ring-chase', 'ws-ring-chase'], 'all tool rings run stepped chase');
  assert.equal(result.sameAnimThink, true, 'thinking introduces no ambient animation');
  assert.equal(result.sameAnimBackToTool, true, 'returning to tool introduces no ambient animation');
  assert.equal(result.thinkDelayInPlace, result.beforeToolDelay, 'tool -> thinking keeps identical animationDelay');
  assert.equal(result.backToToolDelay, result.beforeToolDelay, 'thinking -> tool keeps identical animationDelay');
  assert.equal(result.thinkStampInPlace, result.beforeToolStamp, 'tool -> thinking keeps identical wsAnimationStamp');
  assert.equal(result.backToToolStamp, result.beforeToolStamp, 'thinking -> tool keeps identical wsAnimationStamp');
  assert.equal(result.thinkAnimName, 'ws-ring-chase', 'thinking ring runs stepped chase');
  assert.notEqual(result.afterThinkArc, result.beforeToolArc, 'thinking uses distinct stroke color');
  assert.equal(result.settledToolArc, result.beforeToolArc, 'returning to tool restores stroke color');
  assert.deepEqual(result.reordered, ['h4', 'h3'], 'sibling order follows new source order');
  assert.equal(result.updated, true, 'state and label update in place while siblings keep identity');
  assert.equal(result.thinkingDelay, result.beforeToolDelay, 'state change preserves static ring delay');
  assert.equal(result.removed, true, 'removed keyed node disappears');
  assert.equal(result.remounted, true, 'reappearing node is new while surviving nodes stay mounted');
  assert.equal(result.remountedAnimationName, 'ws-ring-chase', 'remounted ring runs stepped chase');
  assert.equal(result.animationName, 'ws-ring-chase', 'restored ring runs stepped chase');
}

async function checkTierOverflow(b) {
      const { ctx, tab, frame, errors } = await openSession(b, 'depth', { width: 420, scheme: 'dark', captureStreams: true });
      // Freeze live region replacement while testing synthetic keyed data.
      await frame.evaluate(async () => {
        window.hudFixtureSockets.forEach(socket => { socket.onmessage = () => {}; });
        for (let phase = 0; phase < 4; phase++) await new Promise(requestAnimationFrame);
      });
      const narrow = await frame.evaluate(() => {
        const roots = document.querySelector('#agcompact .hud-roots');
        const kids = document.querySelector('#agcompact .tree-kids');
        const ov = document.querySelector('#agcompact .hud-overflow');
        const orect = ov.getBoundingClientRect();
        return {
          rootsGap: getComputedStyle(roots).gap,
          kidsGap: getComputedStyle(kids).gap,
          kidsTop: getComputedStyle(kids).paddingTop,
          overflowText: ov.textContent,
          overflowH: Math.round(orect.height),
          nodeCount: document.querySelectorAll('#agcompact .hud-node').length
        };
      });
      assert.deepEqual(narrow, { rootsGap: '7px', kidsGap: '5px', kidsTop: '9px', overflowText: '+2', overflowH: 12, nodeCount: 4 });
      // Exercise the actual keyed HUD renderer, including the status badge,
      // a three-digit depth count, all medals, both themes, and idle opacity.
      for (const theme of ['dark', 'light']) {
        await chooseTheme(tab, frame, theme);
        const checks = await frame.evaluate(() => {
          const tree = document.getElementById('r-tree');
          const carrier = tree.querySelector('.ag-hud-data');
          const data = JSON.parse(carrier.textContent);
          let target;
          const walk = nodes => nodes.forEach(n => { if (n.overflow) target = n; walk(n.children || []); });
          walk(data.roots);
          document.querySelectorAll("#agcompact .hud-node").forEach(btn => { btn.style.transition = "none"; });
          const results = [];
          for (const state of ['failed', 'permission', 'idle']) {
            for (const rank of ['small', 'medium', 'large', 'xlarge', 'unknown']) {
              target.state = state; target.tierRank = rank; target.overflow = 123;
              carrier.textContent = JSON.stringify(data);
              window.wsHud.project(tree, document.getElementById('agcompact'), document.getElementById('agidle'), document.getElementById('agpop'), () => {});
              const btn = document.querySelector(`#agcompact .hud-node[data-id="${target.id}"]`);
              const medal = btn.querySelector('.hud-tier-insignia');
              const overflow = btn.parentElement.querySelector('.hud-overflow');
              const rect = e => e.getBoundingClientRect();
              const m = rect(medal), o = rect(overflow), tile = rect(btn);
              const disjoint = (a, b, halo = 0) => a.right + halo <= b.left || b.right + halo <= a.left || a.bottom + halo <= b.top || b.bottom + halo <= a.top;
              const badge = btn.querySelector('.hud-badge');
              const close = btn.parentElement.querySelector('.hud-close');
              results.push({ state, rank,
                clear: disjoint(o, m, 3),
                badgeClear: !badge || disjoint(o, rect(badge)),
                closeClear: !close || disjoint(o, rect(close)),
                corner: Math.abs(m.right - tile.right - 2) < .1 && Math.abs(m.bottom - tile.bottom - 2) < .1,
                glyph: medal.querySelector('circle') !== null,
                opacity: getComputedStyle(btn).opacity,
                count: overflow.textContent
              });
            }
          }
          return results;
        });
        for (const c of checks) {
          assert(c.clear && c.badgeClear && c.closeClear && c.corner && c.glyph, `${theme} overflow/medal collision: ${JSON.stringify(c)}`);
          assert.equal(c.count, '+123');
          if (c.state === 'idle') assert.equal(c.opacity, '0.42');
        }
      }
      // Two boundary siblings exercise the spill that a single tile misses.
      for (const width of [1280, 420]) {
        await tab.setViewportSize({ width, height: 840 });
        for (const theme of ['dark', 'light']) {
          await chooseTheme(tab, frame, theme);
          const geometry = await frame.evaluate(async () => {
            const motion = document.createElement("style");
            motion.textContent = "#agisland, #agcompact, #agcompact * { transition: none !important; }";
            document.head.appendChild(motion);
            const tree = document.getElementById('r-tree');
            const carrier = tree.querySelector('.ag-hud-data');
            const data = JSON.parse(carrier.textContent);
            let siblings, target;
            const walk = nodes => nodes.forEach(n => { if (n.overflow) { siblings = nodes; target = n; } walk(n.children || []); });
            walk(data.roots);
            const right = structuredClone(target), left = structuredClone(target);
            right.id = 'tier-overflow-right'; left.id = 'tier-overflow-left';
            siblings.splice(0, siblings.length, left, right);
            const results = [];
            const rect = e => e.getBoundingClientRect();
            const disjoint = (a, b, halo = 0) => a.right + halo <= b.left || b.right + halo <= a.left || a.bottom + halo <= b.top || b.bottom + halo <= a.top;
            for (const state of ['failed', 'permission']) {
              for (const both of [false, true]) {
                left.state = state; right.state = state;
                left.overflow = both ? 123 : 0; right.overflow = 123;
                left.tierRank = right.tierRank = 'xlarge';
                carrier.textContent = JSON.stringify(data);
                window.wsHud.project(tree, document.getElementById('agcompact'), document.getElementById('agidle'), document.getElementById('agpop'), () => {});
                // ResizeObserver and the shared read/write scheduler resize the
                // strip after reconciliation; observe their completed frame phases.
                for (let phase = 0; phase < 4; phase++) await new Promise(requestAnimationFrame);
                const buttons = [left, right].map(n => document.querySelector(`#agcompact .hud-node[data-id="${n.id}"]`));
                buttons.forEach(btn => { btn.style.transition = 'none'; });
                const pills = buttons.map(btn => btn.parentElement.querySelector('.hud-overflow')).filter(Boolean);
                const controls = buttons.flatMap(btn => [btn.querySelector('.hud-tier-insignia'), btn.querySelector('.hud-badge'), btn.parentElement.querySelector('.hud-close')]).filter(Boolean);
                const clear = pills.every(pill => controls.every(control => disjoint(rect(pill), rect(control), 3)));
                const siblingsClear = pills.length < 2 || disjoint(rect(pills[0]), rect(pills[1]), 3);
                const visible = pills.every(pill => {
                  const r = rect(pill);
                  // Check every clipping ancestor, including the horizontal scroll well.
                  for (let ancestor = pill.parentElement; ancestor; ancestor = ancestor.parentElement) {
                    const style = getComputedStyle(ancestor), a = rect(ancestor);
                    if (/(auto|scroll|hidden|clip)/.test(style.overflowX) && (r.left - 1.5 < a.left || r.right + 1.5 > a.right)) return false;
                    if (/(auto|scroll|hidden|clip)/.test(style.overflowY) && (r.top - 1.5 < a.top || r.bottom + 1.5 > a.bottom)) return false;
                  }
                  const strip = rect(document.querySelector('#agcompact .hud-tree-scroll'));
                  return r.top >= strip.top && r.bottom + 1.5 <= strip.bottom;
                });
                const gap = getComputedStyle(buttons[0].closest('.tree-kids')).gap;
                results.push({ state, both, clear, siblingsClear, visible, gap });
              }
            }
            motion.remove();
            return results;
          });
          for (const g of geometry) {
            assert(g.clear && g.siblingsClear && g.visible, `${width}/${theme} adjacent overflow collision or clipping: ${JSON.stringify(g)}`);
            assert.equal(g.gap, width === 420 ? '5px' : '6px');
          }
        }
      }
      if (shots) await tab.screenshot({ path: `${shots}/narrow-depth4-dark.png` });
      assert.deepEqual(errors, []);
      await ctx.close();
}

(async () => {
  const b = await chromium.launch();
  try {
    if (process.env.HUD_TIER_ONLY === '1') {
      await checkTierOverflow(b);
      console.log('HUD tier overflow browser acceptance ok: 30 theme/state/rank combinations plus 16 adjacent sibling scenarios');
      return;
    }

    // 1. Dark & Light themes + 12-agent 3-level geometry & computed-style checks
    for (const scheme of ['dark', 'light']) {
      const { ctx, tab, frame, errors } = await openSession(b, 'heavy', { width: 1280, scheme: scheme === 'dark' ? 'light' : 'dark' });
      await chooseTheme(tab, frame, scheme);
      const geom = await frame.evaluate(() => {
        const n = document.querySelector('#agcompact .hud-node');
        const e = n.querySelector('.hud-emblem');
        const toolRing = document.querySelector('#agcompact .hud-node[data-state="tool"] .hud-ring');
        const perm = document.querySelector('#agcompact .hud-badge.perm');
        const fail = document.querySelector('#agcompact .hud-badge.fail');
        const roots = document.querySelector('#agcompact .hud-roots');
        const kids = document.querySelector('#agcompact .tree-kids');
        const path = document.querySelector('#agcompact .hud-lines path');
        const nr = n.getBoundingClientRect(), er = e.getBoundingClientRect();
        const pr = perm.getBoundingClientRect(), fr = fail.getBoundingClientRect();
        const ns = getComputedStyle(n), rs = getComputedStyle(toolRing);
        const rts = getComputedStyle(roots), ks = getComputedStyle(kids), ps = getComputedStyle(path);
        const idleNode = document.querySelector('#agcompact .hud-node[data-state="idle"]');
        return {
          nodeW: Math.round(nr.width), nodeH: Math.round(nr.height), nodeRadius: ns.borderRadius,
          emblemW: Math.round(er.width), emblemH: Math.round(er.height),
          ringWidth: getComputedStyle(toolRing.querySelector('.ws-ring-trk')).strokeWidth,
          ringViewBox: toolRing.querySelector('.ws-ring-svg').getAttribute('viewBox'),
          ringHeadWidth: getComputedStyle(toolRing.querySelector('.ws-ring-head')).strokeWidth,
          ringRects: toolRing.querySelectorAll('rect[pathLength="80"]').length,
          staticChaseCount: document.querySelectorAll('.hud-node:is([data-state="idle"], [data-state="holding"], [data-state="permission"], [data-state="failed"]) :is(.ws-ring-head, .ws-ring-tail)').length,
          permW: Math.round(pr.width), permH: Math.round(pr.height), permText: perm.textContent,
          failW: Math.round(fr.width), failH: Math.round(fr.height), failText: fail.textContent,
          rootsGap: rts.gap, kidsGap: ks.gap, kidsTop: ks.paddingTop,
          strokeWidth: ps.strokeWidth, pathD: path.getAttribute('d'),
          idleOpacity: Number(getComputedStyle(idleNode).opacity).toFixed(2),
          nodeCount: document.querySelectorAll('#agcompact .hud-node').length,
          harnesses: [...new Set([...document.querySelectorAll('#agcompact .hud-emblem')].map(x => x.getAttribute('data-h')))].sort(),
          states: [...new Set([...document.querySelectorAll('#agcompact .hud-node')].map(x => x.getAttribute('data-state')))].sort()
        };
      });
      assert.equal(geom.nodeW, 24); assert.equal(geom.nodeH, 24);
      assert.equal(geom.emblemW, 18); assert.equal(geom.emblemH, 18);
      assert.equal(geom.ringWidth, '1.5px');
      assert.equal(geom.ringHeadWidth, '2px');
      assert.equal(geom.ringViewBox, '0 0 24 24');
      assert.equal(geom.ringRects, 3, 'active ring has track, tail and head');
      assert.equal(geom.staticChaseCount, 0, 'static states carry no chase rects');
      assert.equal(geom.permW, 11); assert.equal(geom.permH, 11); assert.equal(geom.permText, '!');
      assert.equal(geom.failW, 11); assert.equal(geom.failH, 11); assert.equal(geom.failText, '×');
      assert.equal(geom.rootsGap, '10px'); assert.equal(geom.kidsGap, '6px'); assert.equal(geom.kidsTop, '10px');
      assert.equal(geom.strokeWidth, '1.15px');
      assert(geom.pathD.includes('M') && geom.pathD.includes('V') && geom.pathD.includes('H'), 'orthogonal SVG connector');
      assert.equal(geom.idleOpacity, '0.42');
      assert.equal(geom.nodeCount, 12);
      assert.deepEqual(geom.harnesses, ['agy', 'claude', 'codex']);
      assert.deepEqual(geom.states, ['failed', 'holding', 'idle', 'permission', 'thinking', 'tool']);
      const shellNode = frame.locator('#agcompact .hud-node[data-id="h2"]');
      assert.equal(await shellNode.getAttribute('data-state'), 'holding');
      assert.match(await shellNode.getAttribute('aria-label'), /셸 종료 대기/);
      assert.match(await frame.locator('#agcompact .hud-node[data-id="h1"]').getAttribute('aria-label'), /하위 대기/);
      await shellNode.hover();
      await frame.locator('#hud-tooltip:not([hidden])').waitFor();
      assert.equal(await frame.locator('#hud-tooltip .tt-pill').textContent(), '셸 종료 대기');
      await frame.locator('#agcompact .hud-node[data-id="h1"]').hover();
      assert.equal(await frame.locator('#hud-tooltip .tt-pill').textContent(), '하위 대기');
      const flat = await frame.evaluate(() => {
        const panel = document.getElementById('agisland'), compact = document.getElementById('agcompact');
        const tip = document.getElementById('hud-tooltip'), drawer = document.getElementById('drawer');
        return { shadow: getComputedStyle(panel).boxShadow, border: getComputedStyle(panel).borderWidth,
          background: getComputedStyle(panel).backgroundColor, footer: !!compact.querySelector('.hud-footer'),
          expand: !!compact.querySelector('.hud-expand-btn'), text: compact.textContent,
          islandZ: parseInt(getComputedStyle(panel).zIndex, 10),
          tipZ: parseInt(getComputedStyle(tip).zIndex, 10),
          drawerZ: parseInt(getComputedStyle(drawer).zIndex, 10) };
      });
      assert.equal(flat.shadow, 'none'); assert.equal(flat.border, '0px');
      assert.match(flat.background, /^color\(|^rgba\(/);
      assert.equal(flat.footer, false); assert.equal(flat.expand, false); assert(!flat.text.includes('완료'));
      assert(flat.islandZ > 4 && flat.islandZ < flat.drawerZ, `agisland z-index (${flat.islandZ}) > 4 and < drawer (${flat.drawerZ})`);
      assert(flat.tipZ > 4 && flat.tipZ < flat.drawerZ, `hud-tooltip z-index (${flat.tipZ}) > 4 and < drawer (${flat.drawerZ})`);
      if (shots) await frame.locator('#agisland').screenshot({ path: `${shots}/hud-compact-${scheme}.png` });
      // Mid-height left edge: the (2,2) corner is outside the rounded clip.
      await frame.click('#agcompact', { position: { x: 4, y: 14 } });
      await frame.locator('#agisland[data-mode="full"]').waitFor();
      assert.equal(await frame.getAttribute('#agcompact', 'aria-expanded'), 'true');
      if (shots && scheme === 'dark') await tab.screenshot({ path: `${shots}/hud-expanded-dark.png` });
      await frame.click('#agclose');
      await frame.locator('#agisland[data-mode="compact"]').waitFor();
      await frame.locator('#agcompact').focus();
      await frame.locator('#agcompact').press('Enter');
      await frame.locator('#agisland[data-mode="full"]').waitFor();
      await frame.click('#agclose');
      await frame.locator('#agisland[data-mode="compact"]').waitFor();
      if (shots) await tab.screenshot({ path: `${shots}/compact-${scheme}.png` });
      if (shots) await frame.locator('#agcompact').screenshot({ path: `${shots}/hud-${scheme}.png` });

      // Hover-card context row: A normal bar (linked h2), B past the ws soft
      // threshold (the same linked session refreshed in place while hovered),
      // D an unlinked hosted child with the ws thresholds on its row (h5),
      // C no scale at all (unlinked h10, tokens only).
      {
        const tip = frame.locator('#hud-tooltip');
        const row = tip.locator('.tt-ctx');
        await frame.locator('#agcompact .hud-node[data-id="h2"]').hover();
        await row.locator('.bar').waitFor();
        assert.equal(await row.getAttribute('class'), 'tt-ctx', 'A: normal colour');
        assert.equal(await row.locator('.pct').textContent(), '38%');
        assert.equal(await row.locator('.tok').textContent(), '104k / 272k');
        assert.equal(await row.locator('.m-soft').count(), 0);
        const meta = await tip.locator('.tt-meta').boundingBox(), ctxBox = await row.boundingBox();
        assert(ctxBox.y >= meta.y + meta.height - 1 && ctxBox.y < meta.y + meta.height + 12, 'row sits right under the meta row');
        assert(ctxBox.x >= (await tip.boundingBox()).x && ctxBox.x + ctxBox.width <= (await tip.boundingBox()).x + (await tip.boundingBox()).width, 'row stays inside the card');
        if (shots) await tip.screenshot({ path: `${shots}/hud-ctx-A-${scheme}.png` });
        await fetch(`${switcher}?s=heavy&usage=soft`);
        await row.locator('.warn, .tok:text("156k / 200k")').first().waitFor();
        await frame.waitForFunction(() => document.querySelector('#hud-tooltip .tt-ctx.warn'));
        assert.equal(await row.locator('.pct').textContent(), '78%');
        assert.equal(await row.locator('.m-soft').count(), 1);
        if (shots) await tip.screenshot({ path: `${shots}/hud-ctx-B-${scheme}.png` });
        // D: an unlinked hosted child, scaled by the ws thresholds on its own row.
        await frame.locator('#agcompact .hud-node[data-id="h5"]').hover();
        await frame.waitForFunction(() => document.querySelector('#hud-tooltip .tt-ctx.warn'));
        assert.equal(await row.locator('.pct').textContent(), '78%');
        assert.equal(await row.locator('.tok').textContent(), '156k / 200k');
        assert.equal(await row.locator('.m-soft').count(), 1);
        if (shots) await tip.screenshot({ path: `${shots}/hud-ctx-D-unlinked-${scheme}.png` });
        // Compaction line: D compacting now (h5, hovered above), the chip then the
        // count and origin, directly under the context row; the card updates in
        // place when the compaction ends (count-only, manual); E count only (h2).
        {
          const cmp = tip.locator('.tt-cmp');
          await cmp.waitFor();
          assert.equal(await cmp.locator('.d-now').textContent(), '압축 중', 'D: compacting chip');
          assert.equal(await cmp.locator('.cnt').textContent(), '압축 2회 · 마지막 ws 자동', 'D: count and origin');
          const ctxBox = await row.boundingBox(), cmpBox = await cmp.boundingBox(), tipBox = await tip.boundingBox();
          assert(Math.abs(cmpBox.y - ctxBox.y) < ctxBox.height + 4, 'compaction folds inline on the context row');
          assert(cmpBox.x >= tipBox.x && cmpBox.x + cmpBox.width <= tipBox.x + tipBox.width + 1, 'line stays inside the card');
          assert.deepEqual(
            await cmp.locator('.d-now').evaluate(el => { const cs = getComputedStyle(el, '::before'); return [cs.animationName, cs.animationTimingFunction]; }),
            ['ws-led-blink', 'steps(1)'],
            'the active compaction dot uses the 2Hz stepped LED heartbeat'
          );
          if (shots) await tip.screenshot({ path: `${shots}/hud-cmp-D-${scheme}.png` });
          await fetch(`${switcher}?s=heavy&cmp=done`);
          await frame.waitForFunction(() => !document.querySelector('#hud-tooltip .tt-cmp .d-now'));
          assert.equal(await cmp.locator('.cnt').textContent(), '압축 3회 · 마지막 수동', 'the hovered card updates in place');
          await fetch(`${switcher}?s=heavy`);
          await frame.waitForFunction(() => document.querySelector('#hud-tooltip .tt-cmp .d-now'));
          await frame.locator('#agcompact .hud-node[data-id="h2"]').hover();
          await frame.waitForFunction(() => { const c = document.querySelector('#hud-tooltip .tt-cmp'); return c && !c.querySelector('.d-now'); });
          assert.equal(await tip.locator('.tt-cmp .cnt').textContent(), '압축 3회 · 마지막 하네스', 'E: count only');
          assert.equal(await tip.locator('.tt-cmp .d-now').count(), 0);
          if (shots) await tip.screenshot({ path: `${shots}/hud-cmp-E-${scheme}.png` });
        }
        await frame.locator('#agcompact .hud-node[data-id="h10"]').hover();
        await frame.waitForFunction(() => document.querySelector('#hud-tooltip .tt-ctx.d-unknown'));
        assert.equal(await tip.locator('.tt-cmp').count(), 0, 'F: never compacted, no line');
        if (shots) await tip.screenshot({ path: `${shots}/hud-cmp-F-${scheme}.png` });
        assert.equal(await row.locator('.bar').count(), 0, 'C: no bar');
        assert.equal(await row.locator('.tok').textContent(), '컨텍스트 41.0k');
        if (shots) await tip.screenshot({ path: `${shots}/hud-ctx-C-${scheme}.png` });
        await frame.locator('#agcompact .hud-node[data-id="h7"]').hover();
        assert.equal(await tip.locator('.tt-ctx').count(), 0, 'unknown tokens: no row');
        await fetch(`${switcher}?s=heavy`);
        await frame.waitForTimeout(350);
        await tab.mouse.move(2, 400);
      }

      // Node and close controls keep their own actions in each theme.
      await frame.click('#agcompact .hud-node[data-id="h3"]');
      await frame.locator('#agisland[data-mode="full"]').waitFor();
      assert.equal(await frame.locator('#agpop details[data-key="agent-h3"]').evaluate(el => el.open), true);
      await frame.click('#agclose');
      await frame.locator('#agisland[data-mode="compact"]').waitFor();
      await frame.locator('#agcompact .hud-node[data-id="h2"]').hover();
      await frame.locator('#agcompact .node-slot:has(.hud-node[data-id="h2"]) .hud-close').click();
      const closeDialog = frame.locator('dialog.rdeldlg[open]');
      await closeDialog.waitFor();
      assert.equal(await frame.getAttribute('#agisland', 'data-mode'), 'compact');
      await closeDialog.locator('.pbtn:not(.danger)').click();

      if (process.env.WS_SUBAGENT_SHOTS) {
        const dir = process.env.WS_SUBAGENT_SHOTS;
        let closes = 0;
        await tab.route('**/agents/boardsession/close', async route => {
          closes++;
          await route.fulfill({ status: 200, body: '{}' });
        });
        const node = frame.locator('#agcompact .hud-node[data-id="h2"]');
        await node.hover();
        const close = frame.locator('#agcompact .node-slot:has(.hud-node[data-id="h2"]) .hud-close');
        await close.waitFor({ state: 'visible' });
        await frame.waitForTimeout(250);
        await tab.screenshot({ path: `${dir}/hud-hover-${scheme}.png` });
        for (const [id, state] of [['h11', 'failed'], ['h8', 'idle']]) {
          const target = frame.locator(`#agcompact .hud-node[data-id="${id}"]`);
          assert.equal(await target.getAttribute('data-state'), state);
          await target.hover();
          await frame.locator(`#agcompact .node-slot:has(.hud-node[data-id="${id}"]) .hud-close`).waitFor({ state: 'visible' });
          await frame.waitForTimeout(250);
          await tab.screenshot({ path: `${dir}/hud-${state}-hover-${scheme}.png` });
        }
        await node.hover();
        await close.click();
        const dialog = frame.locator('dialog.rdeldlg[open]');
        await dialog.waitFor();
        assert.equal(closes, 0, 'active child waits for confirmation');
        await tab.screenshot({ path: `${dir}/close-modal-${scheme}.png` });
        await dialog.locator('.pbtn:not(.danger)').click();
        assert.equal(closes, 0, 'cancel sends no request');
        // The agents panel's two-step stop sits on direct cards only
        // (agent-popover.browser.cjs); h2 is a grandchild card without one.
        await frame.click('#agcompact', { position: { x: 4, y: 14 } });
        await frame.locator('#agpop .agp-hd').waitFor();
        assert.equal(await frame.locator('#agpop .agent:has(> details[data-key="agent-h2"]) .aclose').count(), 0, 'a grandchild card has no stop');
        await tab.unroute('**/agents/boardsession/close');
        if (await frame.locator('#agclose').isVisible()) await frame.locator('#agclose').click();
      }

      if (scheme === 'dark') {
        await checkKeyedRebuild(frame);
        // Tooltip clamp + own-row task from #r-tree
        await frame.locator('#agcompact .hud-node[data-id="h1"]').hover();
        await frame.locator('#hud-tooltip:not([hidden])').waitFor();
        const tt = await frame.evaluate(() => {
          const tip = document.getElementById('hud-tooltip').getBoundingClientRect();
          const convo = document.getElementById('convo').getBoundingClientRect();
          return {
            left: tip.left, right: tip.right, top: tip.top, bottom: tip.bottom,
            convoLeft: convo.left, convoRight: convo.right, convoTop: convo.top, convoBottom: convo.bottom,
            task: document.querySelector('#hud-tooltip .tt-task')?.textContent || '',
            hint: document.querySelector('#hud-tooltip .tt-hint')?.textContent || '',
            chain: document.querySelector('#hud-tooltip .tt-chain')?.textContent || ''
          };
        });
        assert(tt.left >= tt.convoLeft - 1 && tt.right <= tt.convoRight + 1, 'tooltip horizontally clamped inside #convo');
        assert(tt.top >= tt.convoTop - 1 && tt.bottom <= tt.convoBottom + 1, 'tooltip vertically clamped inside #convo');
        assert.equal(tt.task, 'Waiting on ast-scanner', 'own-row task read from #r-tree');
        assert.match(tt.hint, /트리 상세 열기/);
        if (shots) await tab.screenshot({ path: `${shots}/tooltip-dark.png` });

        // Unlinked node click -> opens #agpop & focuses details summary
        await frame.click('#agcompact .hud-node[data-id="h3"]');
        await frame.waitForTimeout(250);
        const popFocus = await frame.evaluate(() => ({
          mode: document.getElementById('agisland').getAttribute('data-mode'),
          open: document.querySelector('#agpop details[data-key="agent-h3"]')?.open,
          activeKey: document.activeElement?.closest('details')?.getAttribute('data-key')
        }));
        assert.deepEqual(popFocus, { mode: 'full', open: true, activeKey: 'agent-h3' });
        if (shots) await tab.screenshot({ path: `${shots}/full-dark.png` });
        await tab.keyboard.press('Escape');
        await frame.waitForTimeout(250);

        // Linked node click -> navigates to /s/<replyId>
        await frame.locator('#agcompact .hud-node[data-id="h2"]').hover();
        const linkedHint = await frame.textContent('#hud-tooltip .tt-hint');
        assert.match(linkedHint, /\/s\/boardsession/);
        await frame.click('#agcompact .hud-node[data-id="h2"]');
        await tab.waitForFunction(() => location.pathname.endsWith('/s/boardsession'));
      }
      assert.deepEqual(errors, [], `no pageerrors in ${scheme}`);
      await ctx.close();
    }

    await checkTierOverflow(b);

    // 3. Wide fan-out (14 direct) horizontal scroll inside #agisland
    {
      const { ctx, tab, frame, errors } = await openSession(b, 'fanout', { width: 420, scheme: 'dark' });
      const fan = await frame.evaluate(() => {
        const island = document.getElementById('agisland').getBoundingClientRect();
        const convo = document.getElementById('convo').getBoundingClientRect();
        const sc = document.querySelector('#agcompact .hud-tree-scroll');
        return {
          nodes: document.querySelectorAll('#agcompact .hud-node').length,
          fitsConvo: island.width <= convo.width - 15,
          scrolls: sc.scrollWidth > sc.clientWidth
        };
      });
      assert.deepEqual(fan, { nodes: 14, fitsConvo: true, scrolls: true });
      if (shots) await tab.screenshot({ path: `${shots}/fanout-dark.png` });
      assert.deepEqual(errors, []);
      await ctx.close();
    }

    // 4. Idle pill when all agents are asleep/closed
    for (const scheme of ['dark', 'light']) {
      await fetch(`${switcher}?s=idle`);
      const ctx = await b.newContext({ viewport: { width: 1280, height: 840 }, colorScheme: 'dark', locale: 'ko-KR' });
      await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
      const tab = await ctx.newPage();
      await tab.goto(`${base}/s/livesession`);
      const frame = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.locator('#agisland[data-mode="idle"]:not([hidden])').waitFor();
      await frame.waitForTimeout(250);
      await chooseTheme(tab, frame, scheme);
      const idleStyle = await frame.evaluate(() => ({ shadow: getComputedStyle(document.getElementById('agisland')).boxShadow,
        border: getComputedStyle(document.getElementById('agisland')).borderWidth, text: document.getElementById('agidle').textContent }));
      assert.equal(idleStyle.shadow, 'none'); assert.equal(idleStyle.border, '0px'); assert(!idleStyle.text.includes('완료'));
      if (shots) await frame.locator('#agisland').screenshot({ path: `${shots}/hud-idle-${scheme}.png` });
      await frame.click('#agidle');
      await frame.locator('#agisland[data-mode="full"]').waitFor();
      if (shots) await tab.screenshot({ path: `${shots}/idle-dark.png` });
      await ctx.close();
    }

    // 5. Single-agent HUD: left hover expansion, pixel-locked icon, SSE jitter, left click
    for (const scheme of ['dark', 'light']) {
      const { ctx, tab, frame, errors } = await openSession(b, 'single', { width: 1280, scheme: scheme === 'dark' ? 'light' : 'dark' });
      await chooseTheme(tab, frame, scheme);
      await tab.mouse.move(1, 1);
      await frame.waitForTimeout(250);
      const rest = await frame.evaluate(() => {
        const panel = document.getElementById('agisland'), compact = document.getElementById('agcompact');
        const slot = compact.querySelector('.node-slot'), node = compact.querySelector('.hud-node'), convo = document.getElementById('convo');
        const pr = panel.getBoundingClientRect(), cr = compact.getBoundingClientRect(), sr = slot.getBoundingClientRect(), nr = node.getBoundingClientRect(), vr = convo.getBoundingClientRect();
        return {
          nodes: compact.querySelectorAll('.hud-node').length,
          mode: panel.getAttribute('data-mode'),
          shadow: getComputedStyle(panel).boxShadow,
          border: getComputedStyle(panel).borderWidth,
          panelL: pr.left, panelW: pr.width, panelH: pr.height, panelR: pr.right,
          compactL: cr.left, compactW: cr.width, compactH: cr.height, compactR: cr.right,
          slotX: sr.x, slotY: sr.y, slotW: sr.width, slotH: sr.height,
          nodeX: nr.x, nodeY: nr.y, nodeW: nr.width, nodeH: nr.height, nodeL: nr.left, nodeR: nr.right,
          convoR: vr.right
        };
      });
      assert.equal(rest.nodes, 1);
      assert.equal(rest.mode, 'compact');
      assert.equal(rest.shadow, 'none');
      assert.equal(rest.border, '0px');
      const convoBox = await frame.locator('#convo').boundingBox();
      const shotClip = {
        x: Math.max(0, Math.round(convoBox.x + convoBox.width - 320)),
        y: Math.max(0, Math.round(convoBox.y - 8)),
        width: 320,
        height: 160
      };
      if (shots) await tab.screenshot({ path: `${shots}/hud-1agent-rest-${scheme}.png`, clip: shotClip });

      // Hover the HUD's left edge: #agcompact expands leftward, no .hud-node hovered
      await frame.locator('#agcompact').hover({ position: { x: 4, y: Math.round(rest.compactH / 2) } });
      await frame.waitForTimeout(250);
      const hovered = await frame.evaluate(() => {
        const panel = document.getElementById('agisland'), compact = document.getElementById('agcompact');
        const slot = compact.querySelector('.node-slot'), node = compact.querySelector('.hud-node'), convo = document.getElementById('convo');
        const pr = panel.getBoundingClientRect(), cr = compact.getBoundingClientRect(), sr = slot.getBoundingClientRect(), nr = node.getBoundingClientRect(), vr = convo.getBoundingClientRect();
        const before = getComputedStyle(compact, '::before');
        return {
          isHovered: compact.matches(':hover'),
          panelL: pr.left, panelW: pr.width, panelH: pr.height, panelR: pr.right,
          compactL: cr.left, compactW: cr.width, compactH: cr.height, compactR: cr.right,
          nodeX: nr.x, nodeY: nr.y, nodeW: nr.width, nodeH: nr.height, nodeL: nr.left, nodeR: nr.right,
          slotX: sr.x, slotY: sr.y, slotW: sr.width, slotH: sr.height,
          convoR: vr.right,
          beforeOpacity: parseFloat(before.opacity),
          beforeLeft: parseFloat(before.left)
        };
      });
      assert.equal(hovered.isHovered, true, `single-agent HUD stays hovered in ${scheme}`);
      assert(hovered.compactW >= rest.compactW + 24, `compact width grows on hover (${rest.compactW} -> ${hovered.compactW})`);
      assert(hovered.panelW >= rest.panelW + 24, `island width grows on hover (${rest.panelW} -> ${hovered.panelW})`);
      assert(hovered.panelL <= rest.panelL - 24, `island expands leftward (${rest.panelL} -> ${hovered.panelL})`);
      assert(Math.abs(hovered.compactR - rest.compactR) <= 1, 'right edge stays anchored');
      assert(Math.abs(hovered.compactH - rest.compactH) <= 0.5, `compact height unchanged (${rest.compactH} -> ${hovered.compactH})`);
      assert(hovered.panelR <= hovered.convoR + 1, 'no horizontal overflow past #convo');
      assert(hovered.nodeL - hovered.compactL >= 28, `generous empty left click-zone created (${hovered.nodeL - hovered.compactL}px)`);
      assert(hovered.beforeOpacity >= 0.4, `subtle left chevron cue fades in (opacity=${hovered.beforeOpacity})`);
      assert(hovered.beforeLeft >= 0 && hovered.beforeLeft < 24, `chevron cue sits on the left (${hovered.beforeLeft}px)`);
      assert(Math.abs(hovered.nodeX - rest.nodeX) <= 0.5, `node X locked on hover (${rest.nodeX} -> ${hovered.nodeX})`);
      assert(Math.abs(hovered.nodeY - rest.nodeY) <= 0.5, `node Y locked on hover (${rest.nodeY} -> ${hovered.nodeY})`);
      assert(Math.abs(hovered.nodeW - rest.nodeW) <= 0.5, `node width unchanged (${rest.nodeW} -> ${hovered.nodeW})`);
      assert(Math.abs(hovered.nodeH - rest.nodeH) <= 0.5, `node height unchanged (${rest.nodeH} -> ${hovered.nodeH})`);
      if (shots) await tab.screenshot({ path: `${shots}/hud-1agent-hover-${scheme}.png`, clip: shotClip });

      // Hovering .hud-node itself also keeps node X/W/H and .node-slot pixel-locked
      await frame.locator('#agcompact .hud-node').hover();
      await frame.waitForTimeout(250);
      const nodeHovered = await frame.evaluate(() => {
        const panel = document.getElementById('agisland'), slot = document.querySelector('#agcompact .node-slot'), node = document.querySelector('#agcompact .hud-node');
        const pr = panel.getBoundingClientRect(), sr = slot.getBoundingClientRect(), nr = node.getBoundingClientRect();
        return { panelW: pr.width, slotX: sr.x, slotY: sr.y, nodeX: nr.x, nodeW: nr.width, nodeH: nr.height };
      });
      assert(nodeHovered.panelW >= rest.panelW + 24, 'hovering .hud-node keeps HUD expanded');
      assert(Math.abs(nodeHovered.nodeX - rest.nodeX) <= 0.5, `node X locked when directly hovered (${rest.nodeX} -> ${nodeHovered.nodeX})`);
      assert(Math.abs(nodeHovered.slotX - rest.slotX) <= 0.5 && Math.abs(nodeHovered.slotY - rest.slotY) <= 0.5, 'node-slot locked when directly hovered');

      // SSE jitter regression: keep hovering while 5 live tree updates arrive over ~300ms
      await frame.locator('#agcompact').hover({ position: { x: 4, y: Math.round(rest.compactH / 2) } });
      await frame.waitForTimeout(50);
      await frame.evaluate(() => {
        window.__hudJitterSamples = [];
        window.__hudJitterStop = false;
        const panel = document.getElementById('agisland'), node = document.querySelector('#agcompact .hud-node');
        function sample() {
          const pr = panel.getBoundingClientRect(), nr = node.getBoundingClientRect();
          window.__hudJitterSamples.push({
            w: pr.width, l: pr.left, nx: nr.x, ny: nr.y,
            sizing: panel.hasAttribute('data-sizing')
          });
          if (!window.__hudJitterStop) requestAnimationFrame(sample);
        }
        requestAnimationFrame(sample);
      });
      for (let i = 1; i <= 5; i++) {
        const cap = `sse-jitter-${scheme}-${i}`;
        await fetch(`${switcher}?s=single&cap=${cap}`);
        await frame.waitForFunction(c => document.getElementById('r-tree').textContent.includes(c), cap);
        await frame.waitForTimeout(60);
      }
      const jitter = await frame.evaluate(() => {
        window.__hudJitterStop = true;
        return window.__hudJitterSamples;
      });
      assert(jitter.length >= 8, `captured enough animation frames during SSE updates (${jitter.length})`);
      assert(jitter.every(s => !s.sizing), 'data-sizing attribute is never set during live SSE updates');
      const widths = jitter.map(s => s.w), nodeXs = jitter.map(s => s.nx), nodeYs = jitter.map(s => s.ny);
      const minW = Math.min(...widths), maxW = Math.max(...widths);
      const maxNodeDX = Math.max(...nodeXs.map(x => Math.abs(x - rest.nodeX)));
      const maxNodeDY = Math.max(...nodeYs.map(y => Math.abs(y - rest.nodeY)));
      assert(minW >= rest.panelW + 24, `width never snaps back toward rest during SSE updates (minW=${minW}, restW=${rest.panelW})`);
      assert(maxW - minW <= 1, `hover width remains stable across SSE updates (minW=${minW}, maxW=${maxW})`);
      assert(maxNodeDX <= 0.5 && maxNodeDY <= 0.5, `node stays pixel-locked across SSE updates (dx=${maxNodeDX}, dy=${maxNodeDY})`);

      // Click the expanded left space (outside .hud-node) -> opens #agpop
      const compactBox = await frame.locator('#agcompact').boundingBox();
      const nodeBox = await frame.locator('#agcompact .hud-node').boundingBox();
      const clickX = (compactBox.x + nodeBox.x) / 2;
      const clickY = compactBox.y + compactBox.height / 2;
      assert(clickX < nodeBox.x - 4, `click target (${clickX}) is well left of .hud-node (${nodeBox.x})`);
      await tab.mouse.click(clickX, clickY);
      await frame.locator('#agisland[data-mode="full"]').waitFor();
      assert.equal(await frame.getAttribute('#agcompact', 'aria-expanded'), 'true');
      assert.deepEqual(errors, [], `no pageerrors in single-agent ${scheme}`);
      await ctx.close();
    }

    // 5b. Folded idle direct children: active nodes + one +8 badge, tooltip, click -> #agpop
    const foldShots = process.env.WS_HUD_FOLD_SHOTS;
    if (foldShots) require('node:fs').mkdirSync(foldShots, { recursive: true });
    for (const scheme of ['dark', 'light']) {
      const { ctx, tab, frame, errors } = await openSession(b, 'folded', { width: 1280, scheme: scheme === 'dark' ? 'light' : 'dark' });
      await chooseTheme(tab, frame, scheme);
      await tab.mouse.move(1, 1);
      await frame.waitForTimeout(250);
      // Lazy agents stub: the full list lands once idle.
      await frame.waitForFunction(() => !document.querySelector('#r-tree [data-lazy-tree]'));
      const foldState = await frame.evaluate(() => {
        const nodes = [...document.querySelectorAll('#agcompact .hud-node')];
        const idleDirect = nodes.filter(n => n.getAttribute('data-state') === 'idle');
        const folded = document.querySelectorAll('#agcompact .hud-folded');
        const btn = folded[0];
        const nr = nodes[0].getBoundingClientRect();
        const fr = btn.getBoundingClientRect();
        return {
          mode: document.getElementById('agisland').getAttribute('data-mode'),
          nodeCount: nodes.length,
          idleDirectCount: idleDirect.length,
          foldedCount: folded.length,
          foldedText: btn.textContent,
          foldedHasNodeClass: btn.classList.contains('hud-node'),
          foldedH: Math.round(fr.height),
          topDelta: Math.abs(fr.top - nr.top),
          popAgents: document.querySelectorAll('#agpop .agent:not(.root)').length
        };
      });
      assert.equal(foldState.mode, 'compact');
      assert.equal(foldState.nodeCount, 2, 'only 2 active direct .hud-node elements');
      assert.equal(foldState.idleDirectCount, 0, '0 stray idle direct .hud-node elements');
      assert.equal(foldState.foldedCount, 1, 'single .hud-folded badge');
      assert.equal(foldState.foldedText, '+8');
      assert.equal(foldState.foldedHasNodeClass, false);
      assert.equal(foldState.foldedH, 24);
      assert(foldState.topDelta <= 1, `folded badge aligned with 24px nodes (topDelta=${foldState.topDelta})`);
      assert.equal(foldState.popAgents, 10, '#agpop still lists all 10 agents');

      const convoBox = await frame.locator('#convo').boundingBox();
      const foldClip = {
        x: Math.max(0, Math.round(convoBox.x + convoBox.width - 360)),
        y: Math.max(0, Math.round(convoBox.y)),
        width: 360,
        height: 200
      };
      if (foldShots) await tab.screenshot({ path: `${foldShots}/hud-folded-${scheme}.png`, clip: foldClip });

      await frame.locator('#agcompact .hud-folded').hover();
      await frame.locator('#hud-tooltip:not([hidden])').waitFor();
      await frame.waitForTimeout(200);
      const foldTip = await frame.evaluate(() => {
        const tip = document.getElementById('hud-tooltip').getBoundingClientRect();
        const convo = document.getElementById('convo').getBoundingClientRect();
        return {
          pill: document.querySelector('#hud-tooltip .tt-pill')?.textContent || '',
          title: document.querySelector('#hud-tooltip .tt-title')?.textContent || '',
          hint: document.querySelector('#hud-tooltip .tt-hint')?.textContent || '',
          insideConvo: tip.left >= convo.left - 1 && tip.right <= convo.right + 1 && tip.top >= convo.top - 1 && tip.bottom <= convo.bottom + 1
        };
      });
      assert.equal(foldTip.pill, '+8');
      assert(foldTip.title.includes('8'), `tooltip title includes count: ${foldTip.title}`);
      assert.match(foldTip.hint, /트리 상세 열기/);
      assert.equal(foldTip.insideConvo, true, 'folded tooltip clamped inside #convo');
      if (foldShots) await tab.screenshot({ path: `${foldShots}/hud-folded-hover-${scheme}.png`, clip: foldClip });

      await frame.click('#agcompact .hud-folded');
      await frame.locator('#agisland[data-mode="full"]').waitFor();
      assert.equal(await frame.locator('#hud-tooltip').isHidden(), true, 'clicking .hud-folded hides tooltip');
      assert.deepEqual(errors, [], `no pageerrors in folded ${scheme}`);
      await ctx.close();
    }

    // 6. Optional side-by-side mockup capture
    if (shots && mockup) {
      const ctx = await b.newContext({ viewport: { width: 1280, height: 840 }, colorScheme: 'dark' });
      const tab = await ctx.newPage();
      await tab.goto(`file://${mockup}?theme=dark&scenario=heavy&hover=s-101`);
      await tab.waitForTimeout(300);
      await tab.screenshot({ path: `${shots}/mockup-v2-dark.png` });
      await ctx.close();
    }
    console.log('hud browser acceptance ok');
  } finally {
    await b.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
