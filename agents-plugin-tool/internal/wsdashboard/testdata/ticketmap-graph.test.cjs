'use strict';

// Ticket map View C geometry, pure (assets/dashboard-ticketmap-geom.js,
// loaded whole through vm): the seeded layout's determinism, containment
// and iteration scaling, the camera's zoomAt and wheel math, the soup's
// candidate offsets, the convex hull and point-in-polygon test on
// degenerate input, the tooltip clamp, the Ego Ring geometry, the label
// planner, the similarity-edge pick and the pointer hit resolver.
// Mounted VM cases also exercise scheduled publication and cancellation.
// Run: node --test internal/wsdashboard/testdata/ticketmap-*.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.resolve(__dirname, '..', 'assets', 'dashboard-ticketmap-geom.js'), 'utf8');
const ctx = vm.createContext({ ticketMap: {} });
vm.runInContext(src, ctx);
const geo = ctx.ticketMap.geom;
// plain re-creates a value from the vm's realm in this one, so deepEqual
// compares structure, not prototypes.
const plain = v => JSON.parse(JSON.stringify(v));

// board builds a synthetic constellation: K clusters of m stars, a chain of
// explicit links inside each cluster, one related link across neighbouring
// clusters, and similarity lists from a fixed formula.
function board(K, m) {
  const nodes = [];
  for (let k = 0; k < K; k++) for (let a = 0; a < m; a++) nodes.push({ k, r: geo.radius(['ready', 'todo', 'idea'][a % 3], a % 5, a === 0), x: [], sim: [] });
  const link = (i, j, w) => { nodes[i].x.push([j, w]); nodes[j].x.push([i, w]); };
  for (let k = 0; k < K; k++) {
    for (let a = 1; a < m; a++) link(k * m + a - 1, k * m + a, 1);
    if (k) link((k - 1) * m, k * m, 0.5);
  }
  nodes.forEach((n, i) => {
    n.sim = nodes.map((o, j) => [j, i === j ? 0 : Math.round(1000 * (o.k === n.k ? 0.5 - Math.abs(i - j) * 0.03 : 0.12 + ((i * 7 + j * 3) % 10) / 100)) / 1000])
      .filter(s => s[1] > 0.08).sort((a, b) => b[1] - a[1] || a[0] - b[0]).slice(0, 25);
  });
  return nodes;
}

test('the layout is deterministic for a seed and differs across seeds', () => {
  const nodes = board(6, 14);
  const a = geo.layout(nodes, 6, 42), b = geo.layout(nodes, 6, 42), c = geo.layout(nodes, 6, 7);
  assert.equal(a.x.length, nodes.length);
  assert.deepEqual(Array.from(a.x), Array.from(b.x));
  assert.deepEqual(Array.from(a.y), Array.from(b.y));
  assert.deepEqual(a.cx, b.cx);
  for (let i = 0; i < nodes.length; i++) assert.ok(Number.isFinite(a.x[i]) && Number.isFinite(a.y[i]), 'finite ' + i);
  assert.notDeepEqual(Array.from(a.x), Array.from(c.x));
  // The rng is mulberry32: the first draws for seed 42 (the v5 reference's).
  const r = geo.rng(42);
  assert.deepEqual([r(), r(), r()].map(v => v.toFixed(9)), ['0.601103752', '0.448290559', '0.852465793']);
});

test('layout steps yield during both force loops and preserve the original seeded coordinates', () => {
  const nodes = board(3, 2);
  // Each round visits three center pairs. Only springs and containment
  // call hypot after those 900 rounds, so we can see both phases pause.
  const centerPairs = 900 * 3;
  let calls = 0, centerPauses = 0, nodePauses = 0;
  const math = Object.create(Math);
  math.hypot = (x, y) => { calls++; return Math.hypot(x, y); };
  const sandbox = { ticketMap: {}, Math: math };
  vm.runInNewContext(src, sandbox);
  const steps = sandbox.ticketMap.geom.layoutSteps(nodes, 3, 42);
  let result;
  while (!(result = steps.next()).done) {
    assert.equal(result.value, undefined);
    if (calls > 0 && calls < centerPairs) centerPauses++;
    if (calls > centerPairs) nodePauses++;
  }
  assert.ok(centerPauses > 0 && nodePauses > 0);
  const { x, y, cx, cy, cr } = result.value;
  // Sampled from the synchronous layout before introducing the iterator.
  assert.deepEqual([x[0], y[0], x[5], y[5], cx[0], cy[0], cr[0]], [
    82.5884432117838, 58.891065293153986, -14.71890232539952, -81.02694532531014,
    123.90839835739261, 57.84277386092749, 76.42640687119285
  ]);
});

test('large layouts resume within a round and match synchronous output across caller budgets', () => {
  const nodes = board(9, 50);
  const expected = geo.layout(nodes, 9, 7);
  // Advance two independent layouts in interleaved bursts.
  const runs = [1, 37].map(budget => ({ budget, steps: geo.layoutSteps(nodes, 9, 7), pauses: 0 }));
  while (runs.some(run => !run.done)) {
    for (const run of runs) {
      for (let i = 0; !run.done && i < run.budget; i++) {
        const step = run.steps.next();
        if (step.done) {
          assert.deepEqual(step.value, expected);
          run.done = true;
        } else {
          assert.equal(step.value, undefined);
          run.pauses++;
        }
      }
    }
  }
  assert.equal(runs[0].pauses, runs[1].pauses);
  assert.ok(runs[0].pauses > 2 * geo.iterations(nodes.length), 'large rounds are split');
});

test('every star settles inside its cluster: within CR - r - 10 of the center', () => {
  for (const [K, m] of [[1, 1], [1, 2], [3, 9], [8, 20]]) {
    const nodes = board(K, m), L = geo.layout(nodes, K, 42);
    const count = new Array(K).fill(0);
    nodes.forEach(n => count[n.k]++);
    nodes.forEach((n, i) => {
      const lim = geo.clusterRadius(count[n.k]) - n.r - 10, d = Math.hypot(L.x[i] - L.cx[n.k], L.y[i] - L.cy[n.k]);
      assert.equal(L.cr[n.k], 34 + 30 * Math.sqrt(count[n.k]));
      assert.ok(d <= lim + 1e-9, `K=${K} m=${m} star ${i}: ${d} > ${lim}`);
    });
  }
});

test('star radius and iteration scaling follow the formulas', () => {
  assert.equal(geo.radius('ready', 0, false), 7.5);
  assert.equal(geo.radius('todo', 4, false), 6.5 + Math.min(5, 2 * 1.1));
  assert.equal(geo.radius('idea', 100, true), 5.5 + 5 + 2.5);
  assert.equal(geo.radius('done', 9, true), 4.5);
  assert.equal(geo.radius('dropped', 0, false), 4.5);
  for (const N of [0, 1, 179, 300, 400]) assert.equal(geo.iterations(N), 420, 'N=' + N);
  for (const N of [401, 500, 800, 1000, 5000]) assert.equal(geo.iterations(N), Math.max(120, Math.floor(420 * Math.pow(400 / N, 2))), 'N=' + N);
  assert.equal(geo.iterations(500), 268);
  assert.equal(geo.iterations(2000), 120);
});

test('zoomAt keeps the world point under the anchor fixed and clamps k', () => {
  const cams = [{ x: 0, y: 0, k: 1 }, { x: -413.25, y: 287.5, k: 0.37 }, { x: 1200.125, y: -66.75, k: 2.9 }];
  const anchors = [[0, 0], [800, 450], [1599, 959], [13.5, 707.25]];
  const deltas = [[-120, 0], [120, 0], [3, 1], [-3, 1], [1, 2], [-1, 2], [5000, 0], [-5000, 0]];
  for (const cam of cams) for (const [mx, my] of anchors) for (const [dy, mode] of deltas) for (const ctrl of [false, true]) {
    const d = geo.wheelDy(dy, mode), k2 = geo.wheelK(cam.k, d, ctrl), next = geo.zoomAt(cam, mx, my, k2);
    const wx = (mx - cam.x) / cam.k, wy = (my - cam.y) / cam.k;
    assert.ok(Math.abs(d) <= 320);
    assert.ok(next.k >= 0.18 && next.k <= 3.8, 'k clamped ' + next.k);
    assert.equal(next.k, Math.min(3.8, Math.max(0.18, k2)));
    assert.ok(Math.hypot(wx * next.k + next.x - mx, wy * next.k + next.y - my) < 1e-9, `drift at ${mx},${my} mode ${mode}`);
  }
  assert.equal(geo.wheelDy(3, 1), 96);
  assert.equal(geo.wheelDy(1, 2), 320);
  assert.equal(geo.wheelDy(-2000, 0), -320);
  assert.ok(geo.wheelK(1, -120, false) > 1.3);
  assert.ok(1 / geo.wheelK(1, 96, false) > 1.25);
  assert.equal(geo.zoomAt({ x: 5, y: 5, k: 1 }, 0, 0, 100).k, 3.8);
  assert.equal(geo.zoomAt({ x: 5, y: 5, k: 1 }, 0, 0, 0.001).k, 0.18);
});

test('the soup offsets run nearest first inside the ellipse, at most 220', () => {
  for (const [w, h] of [[30, 14], [64, 18], [120, 21], [8, 4]]) {
    const o = geo.soupOffsets(w, h), mx = w * 0.8 + 24, my = h * 2.6, cut = Math.max(mx, my * 1.35);
    assert.ok(o.length > 0 && o.length <= 220, `${w}x${h}: ${o.length}`);
    assert.ok(Math.abs(o[0][0]) <= 3 && Math.abs(o[0][1]) <= h * 0.25, 'the nearest grid point leads');
    for (let i = 0; i < o.length; i++) {
      const [dx, dy, d] = o[i];
      assert.equal(d, Math.hypot(dx, dy * 1.35));
      assert.ok(d <= cut + 1e-9 && Math.abs(dx) <= mx + 1e-6 && Math.abs(dy) <= my + 1e-6);
      if (i) assert.ok(o[i - 1][2] <= d, 'sorted');
    }
  }
  assert.equal(geo.soupOffsets(120, 21).length, 220);
});

test('the convex hull and inPoly handle degenerate input', () => {
  const sq = geo.convexHull([[0, 0], [10, 0], [10, 10], [0, 10], [5, 5], [5, 5], [0, 0], [10, 10]]);
  assert.equal(sq.length, 4);
  assert.ok(geo.inPoly(sq, 5, 5) && geo.inPoly(sq, 0.1, 9.9));
  assert.ok(!geo.inPoly(sq, -0.1, 5) && !geo.inPoly(sq, 5, 10.1) && !geo.inPoly(sq, 20, 20));
  // Collinear points keep only their ends; nothing is inside a segment.
  const line = geo.convexHull([[0, 0], [1, 1], [2, 2], [3, 3], [2, 2]]);
  assert.deepEqual(plain(line), [[0, 0], [3, 3]]);
  assert.ok(!geo.inPoly(line, 1, 1) && !geo.inPoly(line, 1.5, 1));
  // Duplicates of one point stay one point.
  assert.deepEqual(plain(geo.convexHull([[4, 4], [4, 4], [4, 4]])), [[4, 4]]);
  assert.deepEqual(plain(geo.convexHull([])), []);
  assert.ok(!geo.inPoly([], 0, 0) && !geo.inPoly([[1, 1]], 1, 1));
  // A star's 16 hull points at r + 20 make a hull around it with its top.
  const h = geo.convexHull(geo.ring(100, 50, 6, []));
  assert.equal(h.length, 16);
  assert.ok(geo.inPoly(h, 100, 50) && !geo.inPoly(h, 100, 50 + 27));
  const top = geo.hullTop(h);
  assert.ok(Math.abs(top.x - 100) < 1e-6 && Math.abs(top.y - 24) < 1e-6 && Math.abs(top.by - 76) < 1e-6 && Math.abs(top.w - 52) < 1e-6, JSON.stringify(top));
  assert.match(geo.hullPath(h), /^M[-\d.]+,[-\d.]+ Q.*Z$/);
});

test('the tooltip flips and clamps in all four corners', () => {
  const W = 1000, H = 700, w = 260, h = 120;
  const inside = p => p.x >= 12 && p.y >= 12 && p.x + w <= W - 12 && p.y + h <= H - 12;
  let p = geo.tipPos(10, 10, w, h, W, H);
  assert.deepEqual([p.x, p.y], [26, 24]);
  p = geo.tipPos(990, 10, w, h, W, H);
  assert.deepEqual([p.x, p.y], [990 - w - 14, 24]);
  p = geo.tipPos(10, 690, w, h, W, H);
  assert.deepEqual([p.x, p.y], [26, 690 - h - 12]);
  p = geo.tipPos(990, 690, w, h, W, H);
  assert.deepEqual([p.x, p.y], [990 - w - 14, 690 - h - 12]);
  for (const [mx, my] of [[0, 0], [W, 0], [0, H], [W, H], [W / 2, H / 2], [W - 1, 5], [3, H - 1]]) assert.ok(inside(geo.tipPos(mx, my, w, h, W, H)), `${mx},${my}`);
  // A tip larger than the host pins to the top-left margin.
  p = geo.tipPos(500, 500, 2000, 900, W, H);
  assert.deepEqual([p.x, p.y], [12, 12]);
});

test('the Ego Ring balances its columns and places every member on its ellipse', () => {
  const c0 = { x: 40, y: -20 };
  for (const W of [900, 1260, 1600]) {
    for (let up = 0; up <= 20; up += 4) for (let down = 0; down + up <= 20; down += 3) for (let rel = 0; rel + up + down <= 20; rel += 5) for (const ns of [0, 1, 10]) {
      let j = 1;
      const take = n => Array.from({ length: n }, () => j++);
      const m = { i: 0, up: take(up), down: take(down), rel: take(rel), sim: take(ns).map((k, ix) => [k, 0.5 - ix / 100]) };
      const g = geo.ego(m, W, c0);
      const R1 = Math.min(190, Math.max(90, W * 0.1));
      assert.equal(g.R1, R1);
      assert.equal(g.pos.size, 1 + up + down + rel + ns);
      assert.deepEqual(plain(g.pos.get(0)), c0);
      const left = g.left.filter(x => x !== null), right = g.right.filter(x => x !== null);
      assert.equal(left.length + right.length, up + down + rel);
      // Up heads the left column and down ends the right one; related
      // tickets fill the shorter column first.
      assert.deepEqual(plain(left.slice(0, up)), m.up);
      assert.deepEqual(plain(right.slice(right.length - down)), m.down);
      if (rel >= Math.abs(up - down)) assert.ok(Math.abs(left.length - right.length) <= 1, `balance ${up}/${down}/${rel}: ${left.length} vs ${right.length}`);
      assert.equal(g.rows, Math.max(g.left.length, g.right.length));
      for (const [col, sign] of [[g.left, -1], [g.right, 1]]) {
        col.forEach((k, ix) => {
          if (k === null) return;
          const p = g.pos.get(k), y = (ix - (col.length - 1) / 2) * 32;
          assert.ok(Math.abs(p.y - c0.y - y) < 1e-9);
          assert.ok(Math.abs(p.x - c0.x - sign * R1 * Math.sqrt(Math.max(0.12, 1 - (y / g.Ry1) ** 2))) < 1e-9);
          assert.equal(g.side.get(k), sign < 0 ? 'l' : 'r');
          assert.ok(Math.abs(y) < g.Ry1);
        });
      }
      m.sim.forEach(([k], ix) => {
        const p = g.pos.get(k);
        assert.equal(g.side.get(k), ix % 2 ? 'l' : 'r');
        assert.ok(Math.abs(Math.abs(p.x - c0.x) - g.R2 * Math.sqrt(Math.max(0.12, 1 - ((p.y - c0.y) / g.Ry2) ** 2))) < 1e-9);
        assert.equal(g.pct.get(k), Math.round(m.sim[ix][1] * 100));
      });
      assert.ok(g.Ry2 >= g.Ry1 + 70 && g.R2 > g.R1);
      assert.equal(g.sect[0] === null, up === 0);
      assert.equal(g.sect[1] === null, down === 0);
      assert.equal(g.sect[4] === null, ns === 0);
    }
  }
});

test('the label planner never overlaps labels, controls or the viewport edge', () => {
  const text = (s, wt, size) => s.length * (size || 12) * 0.55 + (wt > 500 ? 2 : 0);
  const stars = [];
  for (let i = 0; i < 60; i++) stars.push({ i, x: 40 + (i % 10) * 70, y: 60 + Math.floor(i / 10) * 48, r: 5, p: i === 0 ? 1e7 : 1e4 - i, title: 'Ticket title number ' + i, framed: i === 0, pre: '', side: 'r', inner: false, skip: i % 7 === 3 });
  const poly = [[0, 0], [800, 0], [800, 400], [0, 400]];
  const plan = geo.planLabels({
    W: 800, H: 400, k: 1, cx: 0, cy: 0, ego: null, soupFirst: true, text, maxLen: 46,
    blocks: [{ x: 0, y: 0, w: 300, h: 40 }], obst: stars, stars,
    heads: [{ id: 0, x: 400, y: 30, by: 380, full: 'Alpha · Beta · Gamma', short: 'Alpha', cnt: 13 }],
    sects: [], soup: [0, 1, 2, 3, 4, 5, 6, 7, 8, 9].map(j => ({ j, cl: 0, x: 400, y: 200, w: 50, h: 16, poly }))
  });
  const boxes = [...plan.stars.values()].map(s => s.b).concat([...plan.heads.values()].map(h => h.b), [...plan.soup.values()], [{ x: 0, y: 0, w: 300, h: 40 }]);
  for (let a = 0; a < boxes.length; a++) for (let b = a + 1; b < boxes.length; b++) {
    const p = boxes[a], q = boxes[b];
    assert.ok(!(p.x < q.x + q.w && p.x + p.w > q.x && p.y < q.y + q.h && p.y + p.h > q.y), 'overlap ' + a + ' ' + b);
  }
  for (const b of boxes.slice(0, -1)) assert.ok(b.x >= 0 && b.y >= 0 && b.x + b.w <= 800 && b.y + b.h <= 400);
  assert.ok(plan.stars.has(0) && !plan.stars.has(1), 'the framed star places first, its neighbour yields');
  assert.ok(!plan.stars.has(3) && !plan.stars.has(10), 'skipped stars stay unlabelled');
  assert.equal(plan.soup.size, 8, 'at most 8 soup words per cluster');
  // An ego caption anchored past the right edge is clamped 4px inside.
  const cap = geo.planLabels({ W: 800, H: 400, k: 1, cx: 0, cy: 0, ego: null, soupFirst: true, text, maxLen: 46, blocks: [], obst: [], stars: [], heads: [], soup: [],
    sects: [{ x: 790, y: 395, text: 'Semantically similar (body %)' }] }).sects.get(0);
  assert.ok(cap && cap.x + cap.w === 796 && cap.y + cap.h === 396, 'clamped caption ' + JSON.stringify(cap));
  assert.equal(geo.fitText('abcdefghij', 1e9, 6, s => s.length), 'abcde…');
  assert.equal(geo.fitText('abcdefghij', 7, 46, s => s.length), 'abcdef…');
});

test('similarity edges: most similar first, at most 3 per star, at or above the threshold', () => {
  const lists = [];
  for (let i = 0; i < 8; i++) lists.push([]);
  const add = (a, b, s) => { lists[a].push({ j: b, s, terms: [] }); lists[b].push({ j: a, s, terms: [] }); };
  [[0, 1, 0.9], [0, 2, 0.8], [0, 3, 0.7], [0, 4, 0.6], [1, 2, 0.5], [5, 6, 0.23], [6, 7, 0.24]].forEach(p => add(...p));
  const got = plain(geo.simPick(lists, 0.24).map(p => [p[1], p[2], p[0]]));
  assert.deepEqual(got, [[0, 1, 0.9], [0, 2, 0.8], [0, 3, 0.7], [1, 2, 0.5], [6, 7, 0.24]]);
});

test('bounds, centroid, fit and the semantic zoom stages', () => {
  const P = [{ x: 0, y: 0 }, { x: 100, y: 50 }, null, { x: -40, y: 10 }];
  assert.deepEqual(plain(geo.bounds(P, i => i !== 3)), { x0: -30, y0: -40, x1: 130, y1: 80 });
  assert.equal(geo.bounds(P, () => false), null);
  const c = geo.centroid([0, 1, 3], [0.5, 0.1, 0.02], P, i => i !== 3);
  assert.equal(c.n, 2);
  assert.ok(Math.abs(c.x - 100 * 0.15 / 0.65) < 1e-9);
  const one = geo.fitCam({ x0: -30, y0: -40, x1: 30, y1: 30 }, 1600, 900, 64, 54, 1.6);
  assert.equal(one.k, 1.6, 'one star fits at maxK');
  assert.deepEqual([geo.stage(0.5, false), geo.stage(0.85, false), geo.stage(1.34, false), geo.stage(1.35, false), geo.stage(0.3, true)], [1, 2, 2, 3, 3]);
  assert.equal(geo.soupAlpha(0.8, false, false), 1);
  assert.ok(Math.abs(geo.soupAlpha(1.0, false, false) - 0.625) < 1e-12);
  assert.ok(Math.abs(geo.soupAlpha(1.0, false, true) - 0.625 * 0.45) < 1e-12);
  assert.equal(geo.soupAlpha(1.4, false, false), 0);
  assert.equal(geo.soupAlpha(0.2, true, false), 0);
  assert.equal(geo.nodeScale(1), 1);
  assert.equal(geo.nodeScale(0.1), 1.9);
  assert.deepEqual([0, 0.5, 1].map(nw => geo.soupFont(nw)), [11, 14, 16]);
});

test('the hit resolver lets a star under a soup word win', () => {
  const soup = { type: 'soup', j: 4 }, node = { type: 'node', i: 9 }, label = { type: 'label', i: 2 }, edge = { type: 'edge' }, bg = { type: 'bg' };
  assert.equal(geo.resolveHit(soup, [soup, label, node, bg]), node);
  assert.equal(geo.resolveHit(soup, [soup, bg]), soup);
  assert.equal(geo.resolveHit(label, [label, node]), label);
  assert.equal(geo.resolveHit(edge, [edge, node]), edge);
  assert.equal(geo.resolveHit(bg, []), bg);
});

// Drive the real host, including its read/write queue and asynchronous fetch.
const { mapWorld } = require('./session-swap-voice-ticketmap-overlays.test.cjs');

function constellation(stems) {
  return {
    clusters: [{ id: 0, label: 'One' }, { id: 1, label: 'Two' }],
    nodes: stems.map((stem, i) => ({
      stem, title: stem, status: stem === 'hidden' ? 'idea' : 'todo', cluster: i % 2, cat: 'feat'
    })),
    edges: [], sim: [], meta: {}, clusterKeywords: {}
  };
}

async function expectPublication(w) {
  const { byId, tm } = w, probe = w.win.__tmapc;
  const cam = plain(tm.S.cam);
  assert.equal(byId('tmrefresh').disabled, true);
  await w.drain(() => {
    if (!byId('tmrefresh').disabled) return true;
    assert.equal(byId('tmworld'), null);
    assert.equal(byId('tmlbl'), null);
    assert.equal(probe.pos().length, 0);
    assert.equal(probe.base().length, 0);
    assert.equal(probe.stats().W, 0);
    assert.deepEqual(plain(tm.S.cam), cam);
    assert.equal(tm.insp().firstChild, undefined);
    return false;
  });
  const n = tm.data().nodes.length;
  assert.equal(probe.pos().length, n);
  assert.equal(probe.base().length, n);
  assert.ok(probe.stats().W > 0);
  assert.match(byId('tmworld').getAttribute('transform'), /^matrix\(/);
  assert.equal(byId('tmworld').querySelectorAll('.d-tm-cnd').length, n);
  assert.equal(byId('tmlbl').querySelectorAll('.d-tm-lb').length, n);
  await w.drain();
}

test('pending search, focus, show, filter and fit use the completed layout before Refresh re-enables', async () => {
  const w = mapWorld(), { tm, requests, byId, click } = w;
  await w.drain();
  const q = byId('tmq');
  q.value = 'target';
  q.dispatchEvent({ type: 'input' });
  w.win.dispatchEvent({ type: 'keydown', key: 'Enter', target: q, preventDefault() {}, stopPropagation() {} });
  assert.equal(tm.S.sel, null);
  requests[0].reply(constellation(['other', 'target', 'hidden']));
  await w.drain(() => w.counts.layout === 1);
  assert.equal(tm.S.sel, 1, 'pending search selects by the new data');
  assert.equal(tm.data().settled, undefined, 'force iteration has yielded');
  tm.graph.show();
  await expectPublication(w);
  assert.equal(w.counts.layout, 1, 'show joined the pending layout');
  const probe = w.win.__tmapc, [x, y] = probe.pos()[1], { W, H } = probe.stats();
  assert.equal(tm.S.cam.x, W / 2 - x * tm.S.cam.k);
  assert.equal(tm.S.cam.y, H / 2 - y * tm.S.cam.k);
  assert.equal(tm.insp().querySelector('.d-tm-stem').textContent, 'target');

  click(byId('tmrefresh'));
  assert.equal(byId('tmrefresh').disabled, true);
  requests[1].reply(constellation(['target', 'hidden', 'other', 'new']));
  await w.drain(() => w.counts.layout === 2);
  assert.equal(tm.S.sel, 0, 'Refresh follows the stem to its new index');
  const previous = plain(tm.S.cam);
  tm.select(3);
  click(w.doc.querySelector('[data-st="idea"]'));
  click(byId('tmzfit'));
  assert.deepEqual(plain(tm.S.cam), previous);
  await expectPublication(w);
  const stars = byId('tmworld').querySelectorAll('.d-tm-cnd');
  assert.deepEqual(stars.map(e => e.classList.contains('d-tm-fx')), [false, true, false, false]);
  assert.deepEqual(stars.map(e => e.classList.contains('d-tm-sel')), [false, false, false, true]);
  assert.equal(tm.insp().querySelector('.d-tm-stem').textContent, 'new');
  const bounds = geo.bounds(probe.base().map(([x, y]) => ({ x, y })), i => i !== 1);
  assert.deepEqual(plain(tm.S.cam), plain(geo.fitCam(bounds, W, H, 64, 54, 1.6)), 'explicit fit wins over centering');
});

test('a double click frames the Ego Ring in the viewport left by the inspector', async () => {
  const w = mapWorld(), { tm, byId } = w;
  await w.drain();
  const data = constellation(['center', 'outer']);
  data.sim = [[0, 1, 0.87]];
  w.click(byId('tmexpand'));
  const vp = byId('tmvp'), inspector = byId('tminsp');
  vp.getBoundingClientRect = () => {
    const width = inspector.hidden ? 1600 : 1260;
    return { left: 0, top: 0, right: width, bottom: 888, width, height: 888 };
  };
  w.requests[0].reply(data);
  await w.drain();
  const probe = w.win.__tmapc;
  assert.equal(probe.stats().W, 1600);
  // Both clicks arrive before the scheduler measures the changed viewport.
  tm.select(0);
  tm.graph.enterEgo(0);
  await w.drain();
  assert.equal(probe.stats().W, 1260);
  assert.deepEqual([tm.S.sel, tm.S.ego], [0, 0]);
  const [center, outer] = probe.pos(), cam = tm.S.cam;
  assert.equal(center[0] * cam.k + cam.x, 630);
  const ring = geo.ego({ i: 0, up: [], down: [], rel: [], sim: [[1, 0.87]] }, 1260, { x: 0, y: 0 });
  assert.equal(outer[0] - center[0], ring.R2);
  assert.ok(byId('tmlbl').querySelectorAll('.d-tm-lb').every(e => e.classList.contains('on')));
  w.reset();
});

test('a ring request can be cancelled or zoomed before the inspector measurement', async () => {
  const w = mapWorld(), { tm } = w;
  await w.drain();
  w.requests[0].reply(constellation(['one', 'two']));
  await w.drain();
  tm.graph.enterEgo(1);
  assert.equal(tm.graph.isEgo(), true);
  tm.graph.exitEgo();
  await w.drain();
  assert.deepEqual([tm.S.sel, tm.S.ego], [1, null]);
  assert.equal(w.byId('tmworld').querySelector('.d-tm-sel').getAttribute('data-i'), '1');

  const k = tm.S.cam.k;
  tm.graph.enterEgo(1);
  w.click(w.byId('tmzin'));
  await w.drain();
  assert.equal(tm.S.ego, 1);
  assert.equal(tm.S.cam.k, geo.clampK(k * 1.35));
  w.reset();
});

test('reset cancels a partial layout and an obsolete continuation cannot publish into the next session', async () => {
  const w = mapWorld(), { c, tm, requests } = w;
  const write = c.wsWritePhase;
  let queued;
  c.wsWritePhase = (fn, job) => {
    if (job?.key === 'layout') queued = fn;
    return write(fn, job);
  };
  await w.drain();
  requests[0].reply(constellation(['obsolete', 'old']));
  await w.drain(() => w.counts.layout === 1);
  const stale = queued;
  assert.equal(typeof stale, 'function');
  tm.select(1);
  w.reset();
  assert.equal(w.frames.size, 0);
  assert.equal(w.win.wsLayoutScheduler.residency().keys, 0);
  assert.equal(tm.data(), null);
  c.rid = 'new';
  w.boot();
  await w.drain();
  requests[1].reply(constellation(['fresh', 'current', 'replacement']));
  await w.drain(() => w.counts.layout === 2);
  // Simulate delivery after cancellation with a new map already active.
  // A stale slice must not resume its generator or replace the new slice.
  write(stale);
  await expectPublication(w);
  assert.equal(tm.S.sel, null);
  assert.equal(tm.data().nodes[0].stem, 'fresh');
  assert.ok(w.win.__tmapc.pos().every(p => p.every(Number.isFinite)));
});

// --- date filter (assets/dashboard-ticketmap-date.js) --------------------------
const dateSrc = fs.readFileSync(path.resolve(__dirname, '..', 'assets', 'dashboard-ticketmap-date.js'), 'utf8');
function loadDate() {
  const dctx = vm.createContext({ ticketMap: {}, wsT: k => k });
  vm.runInContext(dateSrc, dctx);
  return dctx.ticketMap.date;
}
const NOW = new Date(2026, 11, 3, 12, 0, 0).getTime(); // local 2026-12-03

test('date parsers read the stem YYMMDD and the closed YYYY-MM-DD, NaN otherwise', () => {
  const d = loadDate();
  assert.equal(d.stemDay('261203-feat-x') - d.stemDay('261202-feat-x'), 1);
  assert.equal(d.stemDay('261203-feat-x'), d.closedDay('2026-12-03'));
  for (const bad of ['', 'feat-x', '26-12-03', undefined]) assert.ok(Number.isNaN(d.stemDay(bad)), String(bad));
  for (const bad of ['', '12/03/2026', undefined]) assert.ok(Number.isNaN(d.closedDay(bad)), String(bad));
});

test('impossible and malformed dates never parse; a real leap day does', () => {
  const d = loadDate();
  for (const bad of ['2026-11-33', '2026-02-29', '2026-00-10', '2026-01-00', '2026-13-01', '2026-12-03abc', ' 2026-12-03']) assert.ok(Number.isNaN(d.closedDay(bad)), bad);
  for (const bad of ['261133-feat-x', '260229-feat-x', '260010-feat-x', '260100-feat-x']) assert.ok(Number.isNaN(d.stemDay(bad)), bad);
  assert.ok(Number.isFinite(d.closedDay('2024-02-29')));
  assert.ok(Number.isFinite(d.stemDay('240229-feat-x')));
  assert.equal(d.match({ stem: '261133-feat-x', closed: '2026-11-33' }, '1d', NOW), false);
});

test('1d / 7d / 30d match by creation day or close day; all matches every node', () => {
  const d = loadDate();
  const mk = (stem, closed) => ({ stem, closed });
  const today = mk('261203-feat-a'), yest = mk('261202-feat-a'), wk = mk('261126-feat-a'), old = mk('260101-feat-a');
  const oldClosedToday = mk('260101-feat-a', '2026-12-03'), oldClosedMonth = mk('260101-feat-a', '2026-11-10');
  const m = (n, r) => d.match(n, r, NOW);
  assert.deepEqual([today, yest, wk, old].map(n => m(n, '1d')), [true, true, false, false]);
  assert.deepEqual([today, yest, wk, old].map(n => m(n, '7d')), [true, true, true, false]);
  assert.deepEqual([wk, old, oldClosedMonth].map(n => m(n, '30d')), [true, false, true]);
  assert.equal(m(oldClosedToday, '1d'), true);
  assert.equal(m(oldClosedMonth, '7d'), false);
  assert.equal(m(mk('261204-feat-a'), '1d'), true); // one day ahead: timezone slack
  assert.equal(m(mk('270101-feat-a'), '30d'), false);
  assert.equal(m(mk('nonsense'), '30d'), false);
  for (const n of [today, old, mk('nonsense')]) assert.equal(m(n, 'all'), true);
});

test('the radio defaults to all, switches by click and arrow keys, and notifies once per change', () => {
  const els = [];
  const dctx = vm.createContext({
    wsT: k => k,
    ticketMap: {
      el: (tag, cls) => { const e = fakeEl(tag, cls); return e; },
      button: (cls, text) => { const e = fakeEl('button', cls); e.text = text; els.push(e); return e; },
    },
  });
  vm.runInContext(dateSrc, dctx);
  const d = dctx.ticketMap.date;
  const parent = fakeEl('div', '');
  let calls = 0;
  d.radio(parent, () => { calls++; });
  const group = parent.kids[0];
  assert.equal(group.attrs.role, 'radiogroup');
  assert.equal(group.attrs['aria-label'], 'js.tmap.date.aria');
  assert.deepEqual(els.map(e => e.text), ['js.tmap.date.1d', 'js.tmap.date.7d', 'js.tmap.date.30d', 'js.tmap.date.all']);
  assert.equal(d.get(), 'all');
  assert.deepEqual(els.map(e => e.attrs['aria-checked']), ['false', 'false', 'false', 'true']);
  assert.deepEqual(els.map(e => e.tabIndex), [-1, -1, -1, 0]);
  els[1].fire('click');
  assert.equal(d.get(), '7d');
  els[1].fire('click');
  assert.equal(calls, 1);
  els[1].fire('keydown', { key: 'ArrowRight', preventDefault() {} });
  assert.equal(d.get(), '30d');
  els[2].fire('keydown', { key: 'ArrowLeft', preventDefault() {} });
  assert.equal(d.get(), '7d');
  assert.equal(calls, 3);
});

test('a date range hides edges with a hidden endpoint and shrinks the visible edge count', () => {
  const d = loadDate();
  const nodes = [{ stem: '261203-feat-a' }, { stem: '261202-feat-b' }, { stem: '260101-feat-c' }, { stem: '260102-feat-d', closed: '2026-12-03' }];
  const edges = [[0, 1], [0, 2], [2, 3], [1, 3]];
  const visible = r => edges.filter(([a, b]) => d.match(nodes[a], r, NOW) && d.match(nodes[b], r, NOW)).length;
  assert.equal(visible('all'), 4);
  assert.equal(visible('1d'), 2); // 0-1 and 1-3 (3 closed today)
  assert.equal(visible('30d'), 2);
});

// fakeEl is the least DOM the radio needs.
function fakeEl(tag, cls) {
  const h = {};
  return {
    tag, cls, kids: [], attrs: {}, tabIndex: 0,
    setAttribute(k, v) { this.attrs[k] = v; },
    appendChild(c) { this.kids.push(c); return c; },
    addEventListener(t, f) { h[t] = f; },
    focus() {},
    fire(t, ev) { h[t](ev); },
  };
}
