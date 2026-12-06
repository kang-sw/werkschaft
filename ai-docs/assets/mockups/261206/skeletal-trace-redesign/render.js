/* Tile renderers. Logical tile = 512x512 px (ctx pre-scaled). Style "cur" mirrors skeletal-trace-render.ts. */
(function (g) {
  'use strict';
  const detectRev = g.TR.detectRev, TAU = Math.PI * 2, NB = /Thumb|Index|Middle|Ring|Little|Eye|jaw/, S = 512;
  const sideOf = n => n.startsWith('left') ? 'left' : n.startsWith('right') ? 'right' : 'center';
  const lerp = (a, b, u) => a + (b - a) * u;
  const far = a => a.sort((x, y) => y.depth - x.depth);
  const ln = (c, a, b, col, w, al) => { c.globalAlpha = al; c.strokeStyle = col; c.lineWidth = w; c.beginPath(); c.moveTo(a.x, a.y); c.lineTo(b.x, b.y); c.stroke(); };
  const disc = (c, p, r, col, al = 1) => { c.globalAlpha = al; c.fillStyle = col; c.beginPath(); c.arc(p.x, p.y, r, 0, TAU); c.fill(); };
  const ring = (c, p, r, col, w, al = 1) => { c.globalAlpha = al; c.strokeStyle = col; c.lineWidth = w; c.beginPath(); c.arc(p.x, p.y, r, 0, TAU); c.stroke(); };
  const path = (c, pts, a, b) => { c.beginPath(); c.moveTo(pts[a].x, pts[a].y); for (let i = a + 1; i <= b; i++) c.lineTo(pts[i].x, pts[i].y); };
  const plen = pts => { let L = 0; for (let i = 1; i < pts.length; i++) L += Math.hypot(pts[i].x - pts[i - 1].x, pts[i].y - pts[i - 1].y); return L; };
  function fromEnd(pts, d) {
    let acc = 0;
    for (let i = pts.length - 1; i > 0; i--) {
      const a = pts[i - 1], b = pts[i], l = Math.hypot(b.x - a.x, b.y - a.y);
      if (l < 1e-6) continue;
      if (acc + l >= d) { const t = (d - acc) / l; return { p: { x: b.x + (a.x - b.x) * t, y: b.y + (a.y - b.y) * t }, dir: { x: (b.x - a.x) / l, y: (b.y - a.y) / l } }; }
      acc += l;
    }
    return null;
  }
  function chevron(c, p, dir, sz, col, halo) {
    const n = { x: -dir.y, y: dir.x };
    const a = { x: p.x - dir.x * sz + n.x * sz * .7, y: p.y - dir.y * sz + n.y * sz * .7 }, b = { x: p.x - dir.x * sz - n.x * sz * .7, y: p.y - dir.y * sz - n.y * sz * .7 };
    [[sz * .5 + 3, halo, .85], [sz * .5, col, 1]].forEach(([w, s, al]) => {
      c.globalAlpha = al; c.strokeStyle = s; c.lineWidth = w; c.beginPath(); c.moveTo(a.x, a.y); c.lineTo(p.x, p.y); c.lineTo(b.x, b.y); c.stroke();
    });
  }
  function arrow(c, p, dir, sz, col, halo) {
    const n = { x: -dir.y, y: dir.x };
    c.beginPath(); c.moveTo(p.x + dir.x * sz * .6, p.y + dir.y * sz * .6);
    c.lineTo(p.x - dir.x * sz * .7 + n.x * sz * .6, p.y - dir.y * sz * .7 + n.y * sz * .6);
    c.lineTo(p.x - dir.x * sz * .7 - n.x * sz * .6, p.y - dir.y * sz * .7 - n.y * sz * .6); c.closePath();
    c.globalAlpha = .9; c.strokeStyle = halo; c.lineWidth = 3; c.stroke(); c.globalAlpha = 1; c.fillStyle = col; c.fill();
  }
  const MAG = '#ff2bd6';
  function revMark(c, p, o) { ring(c, p, 6, o.light ? 'rgba(255,255,255,.9)' : 'rgba(8,10,14,.85)', 4.2); ring(c, p, 6, MAG, 2); }

  /* ---------- scene prelude: backdrop, floor, silhouette ghost ---------- */
  let gc;
  const GW = { spine: .30, chest: .30, upperChest: .28, neck: .09, head: .09, Shoulder: .10, UpperArm: .09, LowerArm: .075, Hand: .06,
    UpperLeg: .15, LowerLeg: .11, Foot: .08, Toes: .06 };
  function ghost(c, d, o) {
    if (o.ghost <= 0) return;
    gc = gc || document.createElement('canvas'); gc.width = gc.height = S * 2;
    const x = gc.getContext('2d'); x.setTransform(2, 0, 0, 2, 0, 0); x.clearRect(0, 0, S, S);
    x.lineCap = 'round'; x.strokeStyle = o.light ? '#56647c' : '#b4c2d8'; x.fillStyle = x.strokeStyle;
    const E = n => d.pts[n][d.N];
    d.edges.forEach(([ch, pa]) => {
      const a = E(ch), b = E(pa), w = GW[ch.replace(/^(left|right)/, '')] || .08;
      x.lineWidth = w * (a.s + b.s) / 2; x.beginPath(); x.moveTo(a.x, a.y); x.lineTo(b.x, b.y); x.stroke();
    });
    const h = E('head'); x.beginPath(); x.arc(h.x, h.y - .06 * h.s, .095 * h.s, 0, TAU); x.fill();
    c.globalAlpha = o.ghost; c.drawImage(gc, 0, 0, S, S); c.globalAlpha = 1;
  }
  function scene(c, d, o) {
    const gr = c.createLinearGradient(0, 0, 0, S);
    gr.addColorStop(0, o.light ? '#f1f3f6' : '#1d2027'); gr.addColorStop(1, o.light ? '#dde1e8' : '#12141a');
    c.fillStyle = gr; c.fillRect(0, 0, S, S);
    c.globalAlpha = o.light ? .10 : .38; c.fillStyle = '#000'; c.beginPath(); c.ellipse(d.floor.x, d.floor.y, 95, 15, 0, 0, TAU); c.fill(); c.globalAlpha = 1;
    ghost(c, d, o);
  }
  function items(d) {
    const E = n => d.pts[n][d.N];
    const sticks = d.edges.filter(([a, b]) => E(a).visible && E(b).visible).map(([ch, pa]) => ({ ch, pa, a: E(ch), b: E(pa), depth: (E(ch).depth + E(pa).depth) / 2 }));
    const joints = d.bones.filter(n => !NB.test(n) && E(n).visible).map(n => ({ n, p: E(n), depth: E(n).depth }));
    return { sticks, joints };
  }
  function legend(c, o, pal, list) {
    c.font = '600 10.5px system-ui,-apple-system,"Noto Sans KR",sans-serif'; c.textBaseline = 'middle';
    const wd = list.map(it => 22 + c.measureText(it.t).width + 12), W = wd.reduce((a, b) => a + b, 0) + 6, x0 = (S - W) / 2, y = S - 20;
    c.globalAlpha = .78; c.fillStyle = o.light ? '#ffffff' : '#0d0f13'; c.beginPath(); c.roundRect(x0, y - 12, W, 24, 12); c.fill(); c.globalAlpha = 1;
    let x = x0 + 9;
    list.forEach((it, i) => { c.save(); it.icon(c, x + 8, y); c.restore(); c.globalAlpha = 1; c.fillStyle = pal.ink; c.textAlign = 'left'; c.fillText(it.t, x + 20, y + .5); x += wd[i]; });
    c.globalAlpha = 1;
  }

  /* ---------- 1. Current (production reproduction) ---------- */
  const CUR = { left: '#38bdf8', right: '#fb923c', center: '#e2f8f0' }, JIT = '#f43f5e', HALO = 'rgba(12,14,18,0.65)';
  function ribbonCur(c, pts, col) {
    const hot = new Set(), marks = detectRev(pts);
    marks.forEach(v => { hot.add(v); hot.add(v + 1); });
    for (let i = 1; i < pts.length; i++) {
      const u = i / (pts.length - 1), w = lerp(1.5, 3, u);
      if (hot.has(i)) ln(c, pts[i - 1], pts[i], JIT, Math.max(2, w), 1); else ln(c, pts[i - 1], pts[i], col, w, lerp(.12, 1, u));
    }
    marks.forEach(v => ring(c, pts[v], 3.5, JIT, 1.5));
  }
  function drawCur(c, d) {
    const E = n => d.pts[n][d.N], it = items(d);
    far(d.ribbons.map(n => ({ n, depth: E(n).depth }))).forEach(({ n }) => ribbonCur(c, d.pts[n], CUR[sideOf(n)]));
    const all = [...it.sticks.map(s => ({ depth: s.depth, draw(col) { ln(c, s.a, s.b, col || HALO, col ? 2.75 : 5.75, 1); }, color: CUR[sideOf(s.ch)] })),
      ...it.joints.map(j => ({ depth: j.depth, draw(col) { disc(c, j.p, col ? 2 : 3.5, col || HALO); }, color: CUR[sideOf(j.n)] }))];
    far(all).forEach(x => { x.draw(); x.draw(x.color); });
  }

  /* ---------- 2. Option A: neutral rig + ring gizmos + dashed vivid trails ---------- */
  const PA = {
    d: { bone: '#e6edf5', halo: 'rgba(8,10,14,.72)', fill: '#0e1116', ink: '#dfe5ec', core: { left: '#60a5fa', right: '#f472b6', center: '#e2e8f0' }, tr: { left: '#22d3ee', right: '#f59e0b', center: '#c084fc' } },
    l: { bone: '#2f3b4d', halo: 'rgba(255,255,255,.82)', fill: '#ffffff', ink: '#273142', core: { left: '#2563eb', right: '#db2777', center: '#64748b' }, tr: { left: '#0891b2', right: '#b45309', center: '#9333ea' } },
  };
  function drawA(c, d, o) {
    const P = PA[o.light ? 'l' : 'd'], it = items(d), marks = [];
    far(it.sticks).forEach(s => { ln(c, s.a, s.b, P.halo, o.bw + 3, 1); ln(c, s.a, s.b, P.bone, o.bw, 1); });
    far(d.ribbons.map(n => ({ n, depth: d.pts[n][d.N].depth }))).forEach(({ n }) => {
      const pts = d.pts[n], col = P.tr[sideOf(n)], L = plen(pts), m = pts.length - 1, sp = Math.floor(m * .55);
      if (L < 6) return;
      c.save(); c.lineCap = 'butt'; c.setLineDash([5, 4]); c.strokeStyle = P.halo; c.globalAlpha = o.ta * .5; c.lineWidth = 3.2; path(c, pts, 0, sp); c.stroke();
      c.strokeStyle = col; c.globalAlpha = o.ta * .85; c.lineWidth = 1.7; path(c, pts, 0, sp); c.stroke(); c.restore();
      for (let i = sp + 1; i <= m; i++) { const u = (i - sp) / (m - sp); ln(c, pts[i - 1], pts[i], P.halo, lerp(3.4, 5.6, u), o.ta * .5); ln(c, pts[i - 1], pts[i], col, lerp(1.8, 3.6, u), o.ta * lerp(.7, 1, u)); }
      marks.push(() => {
        disc(c, pts[0], 3.8, P.fill, o.ta); ring(c, pts[0], 3.8, col, 1.7, o.ta);
        const e = fromEnd(pts, o.jr + 8); if (e) chevron(c, e.p, e.dir, 5.5, col, P.halo);
        detectRev(pts).forEach(v => revMark(c, pts[v], o));
      });
    });
    far(it.joints).forEach(j => {
      const r = o.jr, s = sideOf(j.n);
      disc(c, j.p, r + 1.6, P.halo); disc(c, j.p, r, P.fill); ring(c, j.p, r - .9, P.bone, 1.8); disc(c, j.p, Math.max(1.4, r * .36), P.core[s]);
    });
    marks.forEach(f => f());
    if (o.legend) legend(c, o, P, [
      { t: '본', icon: (x, a, y) => ln(x, { x: a - 8, y }, { x: a + 8, y }, P.bone, 2.6, 1) },
      { t: '관절', icon: (x, a, y) => { disc(x, { x: a, y }, 5.2, P.fill); ring(x, { x: a, y }, 4.4, P.bone, 1.6); disc(x, { x: a, y }, 1.8, P.core.left); } },
      { t: '궤적', icon: (x, a, y) => { x.setLineDash([4, 3]); ln(x, { x: a - 9, y }, { x: a + 9, y }, P.tr.left, 2, 1); } },
      { t: 't0', icon: (x, a, y) => ring(x, { x: a, y }, 3.6, P.tr.right, 1.6) },
      { t: 't1', icon: (x, a, y) => chevron(x, { x: a + 3, y }, { x: 1, y: 0 }, 5, P.tr.center, P.halo) },
      { t: '반전', icon: (x, a, y) => ring(x, { x: a, y }, 5, MAG, 2) },
    ]);
  }

  /* ---------- 3. Option B: cool metallic skeleton + spherical beads + time-gradient trails ---------- */
  const PB = {
    d: { bone: { center: '#cbd5e1', left: '#93c5fd', right: '#e2e8f0' }, halo: 'rgba(8,10,14,.72)', ink: '#dfe5ec', body: '#334155',
      g: [[0, [99, 102, 241]], [.5, [217, 70, 239]], [.72, [251, 113, 133]], [1, [251, 191, 36]]] },
    l: { bone: { center: '#475569', left: '#2f6fd8', right: '#64748b' }, halo: 'rgba(255,255,255,.82)', ink: '#273142', body: '#e2e8f0',
      g: [[0, [67, 56, 202]], [.5, [192, 38, 211]], [.72, [225, 29, 72]], [1, [202, 138, 4]]] },
  };
  function grad(stops, u) {
    for (let i = 1; i < stops.length; i++) if (u <= stops[i][0]) {
      const a = stops[i - 1], b = stops[i], t = (u - a[0]) / (b[0] - a[0]);
      return 'rgb(' + [0, 1, 2].map(k => Math.round(lerp(a[1][k], b[1][k], t))).join(',') + ')';
    }
    return 'rgb(' + stops[stops.length - 1][1].join(',') + ')';
  }
  const beadR = n => /^(hips|head)$|Hand$|Foot$/.test(n) ? 6.5 : /LowerArm$|LowerLeg$/.test(n) ? 5 : 3.5;
  function drawB(c, d, o) {
    const P = PB[o.light ? 'l' : 'd'], it = items(d), marks = [];
    far(it.sticks).forEach(s => { const col = P.bone[sideOf(s.ch)]; ln(c, s.a, s.b, P.halo, o.bw + 3, 1); ln(c, s.a, s.b, col, o.bw, 1); });
    far(d.ribbons.map(n => ({ n, depth: d.pts[n][d.N].depth }))).forEach(({ n }) => {
      const pts = d.pts[n], m = pts.length - 1;
      if (plen(pts) < 6) return;
      for (let i = 1; i <= m; i++) { const u = i / m; ln(c, pts[i - 1], pts[i], P.halo, lerp(3.2, 5.4, u), o.ta * .45); ln(c, pts[i - 1], pts[i], grad(P.g, u), lerp(2, 3.4, u), o.ta); }
      marks.push(() => {
        const long = plen(pts) > 30;
        for (let i = 1; i <= m && long; i++) {
          const a = pts[i - 1], b = pts[i], l = Math.hypot(b.x - a.x, b.y - a.y);
          if (i % 3 === 1 && l > 7 && i < m) chevron(c, { x: (a.x + b.x) / 2 + (b.x - a.x) / l * 2, y: (a.y + b.y) / 2 + (b.y - a.y) / l * 2 }, { x: (b.x - a.x) / l, y: (b.y - a.y) / l }, 3.6, grad(P.g, i / m), P.halo);
        }
        disc(c, pts[0], 3.4, grad(P.g, 0), o.ta); ring(c, pts[0], 3.4, P.halo, 1, o.ta);
        detectRev(pts).forEach(v => revMark(c, pts[v], o));
      });
    });
    far(it.joints).forEach(j => {
      const r = beadR(j.n) * o.jr / 5.5, col = P.bone[sideOf(j.n)], p = j.p;
      disc(c, p, r + 1.6, P.halo);
      const rg = c.createRadialGradient(p.x - r * .35, p.y - r * .4, r * .1, p.x, p.y, r);
      rg.addColorStop(0, o.light ? '#ffffff' : '#f8fafc'); rg.addColorStop(.35, col); rg.addColorStop(1, P.body);
      c.globalAlpha = 1; c.fillStyle = rg; c.beginPath(); c.arc(p.x, p.y, r, 0, TAU); c.fill();
      ring(c, p, r, col, 1.4); if (r > 4) ring(c, p, r * .55, P.halo, 1, .55);
      disc(c, { x: p.x - r * .32, y: p.y - r * .36 }, Math.max(.9, r * .16), '#fff', .9);
    });
    marks.forEach(f => f());
    if (o.legend) legend(c, o, P, [
      { t: '본', icon: (x, a, y) => ln(x, { x: a - 8, y }, { x: a + 8, y }, P.bone.center, 2.6, 1) },
      { t: '관절 (r∝계층)', icon: (x, a, y) => { disc(x, { x: a, y }, 5.5, P.bone.center); disc(x, { x: a - 1.6, y: y - 1.8 }, 1.4, '#fff'); } },
      { t: 't0', icon: (x, a, y) => { const gr = x.createLinearGradient(a - 9, 0, a + 9, 0); P.g.forEach(s => gr.addColorStop(s[0], 'rgb(' + s[1].join(',') + ')')); x.fillStyle = gr; x.fillRect(a - 9, y - 3, 18, 6); } },
      { t: 't1', icon: (x, a, y) => chevron(x, { x: a + 3, y }, { x: 1, y: 0 }, 5, grad(P.g, .9), P.halo) },
      { t: '반전', icon: (x, a, y) => ring(x, { x: a, y }, 5, MAG, 2) },
    ]);
  }

  /* ---------- 4. Option C: tapered armature bones + socket gizmos + motion-path beads ---------- */
  const PC = {
    d: { f1: '#f1f5f9', f2: '#a9b6c7', edge: 'rgba(6,8,12,.9)', halo: 'rgba(8,10,14,.75)', fill: '#0e1116', ink: '#dfe5ec', pin: '#f8fafc',
      rim: { left: '#7dd3fc', right: '#fbbf24', center: '#f1f5f9' }, tr: { left: '#34d399', right: '#fb7185', center: '#fbbf24' } },
    l: { f1: '#6b7a90', f2: '#374457', edge: 'rgba(255,255,255,.95)', halo: 'rgba(255,255,255,.85)', fill: '#ffffff', ink: '#273142', pin: '#1e293b',
      rim: { left: '#0284c7', right: '#b45309', center: '#334155' }, tr: { left: '#059669', right: '#e11d48', center: '#b45309' } },
  };
  function wedge(c, a, b, hw, P) {
    const dx = b.x - a.x, dy = b.y - a.y, l = Math.hypot(dx, dy); if (l < .5) return;
    const ux = dx / l, uy = dy / l, nx = -uy, ny = ux, w = Math.min(hw, l * .35), m = { x: a.x + ux * l * .2, y: a.y + uy * l * .2 };
    const L = { x: m.x + nx * w, y: m.y + ny * w }, R = { x: m.x - nx * w, y: m.y - ny * w };
    c.globalAlpha = 1; c.lineJoin = 'round';
    [[a, L, P.f1], [a, R, P.f2]].forEach(([p, q, f]) => { c.fillStyle = f; c.beginPath(); c.moveTo(p.x, p.y); c.lineTo(q.x, q.y); c.lineTo(b.x, b.y); c.closePath(); c.fill(); });
    c.strokeStyle = P.edge; c.lineWidth = 1.3; c.beginPath(); c.moveTo(a.x, a.y); c.lineTo(L.x, L.y); c.lineTo(b.x, b.y); c.lineTo(R.x, R.y); c.closePath(); c.stroke();
  }
  function drawC(c, d, o) {
    const P = PC[o.light ? 'l' : 'd'], it = items(d), marks = [];
    far(it.sticks).forEach(s => wedge(c, s.b, s.a, o.bw * 1.5, P));
    far(d.ribbons.map(n => ({ n, depth: d.pts[n][d.N].depth }))).forEach(({ n }) => {
      const pts = d.pts[n], col = P.tr[sideOf(n)], m = pts.length - 1;
      if (plen(pts) < 6) return;
      c.save(); c.lineCap = 'round'; c.setLineDash([1.5, 4]); c.strokeStyle = P.halo; c.globalAlpha = o.ta * .5; c.lineWidth = 3.2; path(c, pts, 0, m); c.stroke();
      c.strokeStyle = col; c.globalAlpha = o.ta * .9; c.lineWidth = 1.5; path(c, pts, 0, m); c.stroke(); c.restore();
      for (let i = 1; i <= m; i++) { const u = i / m, r = lerp(1.6, 3.5, u); disc(c, pts[i], r + 1.1, P.halo, o.ta * lerp(.35, .85, u)); disc(c, pts[i], r, col, o.ta * lerp(.4, 1, u)); }
      marks.push(() => {
        ring(c, pts[0], 5, P.halo, 3.4, o.ta); ring(c, pts[0], 5, col, 1.6, o.ta);
        const e = fromEnd(pts, o.jr + 8); if (e) arrow(c, e.p, e.dir, 6.5, col, P.halo);
        detectRev(pts).forEach(v => revMark(c, pts[v], o));
      });
    });
    far(it.joints).forEach(j => {
      const r = o.jr, p = j.p;
      disc(c, p, r + 1.6, P.halo); disc(c, p, r, P.fill); ring(c, p, r - 1, P.rim[sideOf(j.n)], 2.2); disc(c, p, Math.max(1.3, r * .26), P.pin);
    });
    marks.forEach(f => f());
    if (o.legend) legend(c, o, P, [
      { t: '본(부모→자식)', icon: (x, a, y) => wedge(x, { x: a - 9, y }, { x: a + 9, y }, 3.4, P) },
      { t: '소켓', icon: (x, a, y) => { disc(x, { x: a, y }, 5.2, P.fill); ring(x, { x: a, y }, 4.2, P.rim.left, 2); disc(x, { x: a, y }, 1.4, P.pin); } },
      { t: '모션 패스', icon: (x, a, y) => { [0, 1, 2, 3].forEach(i => disc(x, { x: a - 8 + i * 5.3, y }, 1.4 + i * .6, P.tr.left)); } },
      { t: 't0', icon: (x, a, y) => ring(x, { x: a, y }, 4, P.tr.right, 1.6) },
      { t: 't1', icon: (x, a, y) => arrow(x, { x: a, y }, { x: 1, y: 0 }, 6, P.tr.center, P.halo) },
      { t: '반전', icon: (x, a, y) => ring(x, { x: a, y }, 5, MAG, 2) },
    ]);
  }

  const STYLES = { cur: drawCur, a: drawA, b: drawB, c: drawC };
  g.TRR = { draw(ctx, d, style, o) { ctx.save(); ctx.beginPath(); ctx.rect(0, 0, S, S); ctx.clip(); scene(ctx, d, o); ctx.lineCap = 'round'; ctx.lineJoin = 'round'; STYLES[style](ctx, d, o); ctx.restore(); ctx.globalAlpha = 1; } };
})(window);
