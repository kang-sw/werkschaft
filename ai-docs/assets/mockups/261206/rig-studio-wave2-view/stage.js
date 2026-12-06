/* stage.js — stand-in for the WebGL stage (#studioCanvas): front-view SVG mannequin, 2-bone IK,
 * onion-skin ghosts (cyan = previous, amber = next) and ownership-coloured gizmo handles.
 * Pure view code: consumes samples from MockRigApi.Preview and owns no fixtures. */
(function (g) {
  'use strict';
  var NS = 'http://www.w3.org/2000/svg', P = g.MockRigApi.Preview;
  var HANDLES = [['rHand', 'R손'], ['lHand', 'L손'], ['lFoot', 'L발'], ['hips', '골반'], ['gaze', '시선']];

  function el(tag, attrs, parent) {
    var n = document.createElementNS(NS, tag);
    for (var k in attrs) n.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(n);
    return n;
  }
  function ik2(A, T, l1, l2, score) {
    var dx = T[0] - A[0], dy = T[1] - A[1], dist = Math.hypot(dx, dy) || 1e-6;
    var d = Math.min(dist, l1 + l2 - 0.01), ux = dx / dist, uy = dy / dist;
    var a = (l1 * l1 - l2 * l2 + d * d) / (2 * d), h = Math.sqrt(Math.max(0, l1 * l1 - a * a));
    var b = [A[0] + ux * a, A[1] + uy * a], c1 = [b[0] - uy * h, b[1] + ux * h], c2 = [b[0] + uy * h, b[1] - ux * h];
    return { mid: score(c1) >= score(c2) ? c1 : c2, end: [A[0] + ux * d, A[1] + uy * d] };
  }
  function skeleton(p) {
    var hx = 240 + p.root[0], hy = 250 + p.root[1];
    var chest = [hx, hy - 66], neck = [hx, hy - 96], head = [hx, hy - 120], sR = [hx + 40, hy - 76], sL = [hx - 40, hy - 76];
    var arm = function (s) { return function (c) { return c[1] + s * (c[0] - hx) * 0.3; }; };
    var leg = function (s) { return function (c) { return s * (c[0] - hx); }; };
    var rA = ik2(sR, p.eff.rHand, 80, 76, arm(1)), lA = ik2(sL, p.eff.lHand, 80, 76, arm(-1));
    var hR = [hx + 24, hy + 6], hL = [hx - 24, hy + 6];
    var rL = ik2(hR, p.eff.rFoot, 95, 92, leg(1)), lL = ik2(hL, p.eff.lFoot, 95, 92, leg(-1));
    return {
      head: head,
      paths: [[sL, sR], [neck, chest, [hx, hy]], [hL, hR], [sR, rA.mid, rA.end], [sL, lA.mid, lA.end], [hR, rL.mid, rL.end], [hL, lL.mid, lL.end]],
      eff: { rHand: rA.end, lHand: lA.end, lFoot: lL.end, hips: [hx, hy], gaze: [head[0] + Math.sin(p.gaze) * 34, head[1] - 4] }
    };
  }
  function pts(path) { return path.map(function (q) { return q[0].toFixed(1) + ',' + q[1].toFixed(1); }).join(' '); }

  // o: {t, fps, onion:{on, n, stride}, active, selEffector, selCue, pulse}
  function render(svg, o) {
    svg.textContent = '';
    var pose = P.samplePose(o.t), sk = skeleton(pose);
    for (var i = 0; i < 5; i++) el('ellipse', { cx: 240, cy: 436, rx: 60 + i * 38, ry: 8 + i * 4, class: 'st-floor' }, svg);

    if (o.onion.on) { // display-only ghosts: wireframe, no mesh duplication, at most 2 neighbours per side
      var dt = o.onion.stride / (o.fps || 30), offs = [];
      for (var k = 1; k <= o.onion.n; k++) offs.push(-k, k);
      offs.forEach(function (k) {
        var tt = o.t + k * dt;
        if (tt < 0 || tt > 2) return;
        var gs = skeleton(P.samplePose(tt)), col = k < 0 ? 'var(--onion-prev)' : 'var(--onion-next)';
        var grp = el('g', { opacity: (Math.abs(k) === 1 ? 0.62 : 0.34).toFixed(2), class: 'st-onion ' + (k < 0 ? 'prev' : 'next') }, svg);
        gs.paths.forEach(function (p) { el('polyline', { points: pts(p), class: 'st-ghost', stroke: col }, grp); });
        el('circle', { cx: gs.head[0], cy: gs.head[1], r: 20, fill: 'none', stroke: col, 'stroke-width': 3 }, grp);
      });
    }
    if (pose.prop) {
      var sel = o.selCue === 'r1' ? ' sel' : '';
      el('rect', { x: 296, y: 252, width: 92, height: 14, rx: 3, class: 'st-prop' + sel }, svg);
      el('path', { d: 'M306 252l8-44h62l8 44z', class: 'st-prop' + sel }, svg);
    }
    sk.paths.forEach(function (p) { el('polyline', { points: pts(p), class: 'st-limb' }, svg); });
    el('circle', { cx: sk.head[0], cy: sk.head[1], r: 22, class: 'st-head' }, svg);
    var gx = Math.sin(pose.gaze) * 5;
    el('circle', { cx: sk.head[0] - 8 + gx, cy: sk.head[1] - 3, r: 2.4, class: 'st-eye' }, svg);
    el('circle', { cx: sk.head[0] + 8 + gx, cy: sk.head[1] - 3, r: 2.4, class: 'st-eye' }, svg);
    el('path', { d: 'M' + (sk.head[0] - 8) + ' ' + (sk.head[1] + 8) + ' q8 ' + (3 + pose.smile * 8) + ' 16 0', class: 'st-face' }, svg);

    HANDLES.forEach(function (h) {
      var it = o.active.own[h[0]], kind = it ? it.kind : 'none', pos = sk.eff[h[0]];
      var grp = el('g', { class: 'st-hdl ' + kind, 'data-eff': h[0], transform: 'translate(' + pos[0].toFixed(1) + ' ' + pos[1].toFixed(1) + ')' }, svg);
      el('circle', { class: 'ring', r: 15 }, grp);
      el('circle', { class: 'core', r: h[0] === 'hips' ? 8 : 7 }, grp);
      if (o.selEffector === h[0] || o.pulse === h[0]) {
        if (o.pulse === h[0]) el('circle', { class: 'st-pulse', r: 12 }, grp);
        el('text', { x: 14, y: -12 }, grp).textContent = h[1] + (kind === 'lock' ? ' 🔒' : kind === 'osc' ? ' ∿' : '');
      }
    });
  }
  g.W2Stage = { render: render };
})(window);
