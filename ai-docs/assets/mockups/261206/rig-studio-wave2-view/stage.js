/* stage.js — simulated 3D viewport (front-view SVG skeleton, 2-bone IK) with onion-skin ghosts + arc trails.
 * Pure view code: consumes pose samples from MockRigApi.Preview, owns no fixtures. */
(function (g) {
  'use strict';
  var NS = 'http://www.w3.org/2000/svg';
  var API = g.MockRigApi.Preview;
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
    var base = [A[0] + ux * a, A[1] + uy * a];
    var c1 = [base[0] - uy * h, base[1] + ux * h], c2 = [base[0] + uy * h, base[1] - ux * h];
    return { mid: score(c1) >= score(c2) ? c1 : c2, end: [A[0] + ux * d, A[1] + uy * d] };
  }
  function skeleton(p) {
    var hx = 240 + p.root[0], hy = 250 + p.root[1];
    var chest = [hx, hy - 66], neck = [hx, hy - 96], head = [hx, hy - 120];
    var sR = [hx + 40, hy - 76], sL = [hx - 40, hy - 76];
    var armScore = function (side) { return function (c) { return c[1] + side * (c[0] - hx) * 0.3; }; };
    var legScore = function (side) { return function (c) { return side * (c[0] - hx); }; };
    var rA = ik2(sR, p.eff.rHand, 80, 76, armScore(1)), lA = ik2(sL, p.eff.lHand, 80, 76, armScore(-1));
    var hR = [hx + 24, hy + 6], hL = [hx - 24, hy + 6];
    var rL = ik2(hR, p.eff.rFoot, 95, 92, legScore(1)), lL = ik2(hL, p.eff.lFoot, 95, 92, legScore(-1));
    return {
      head: head, neck: neck, chest: chest, hips: [hx, hy], sR: sR, sL: sL, hR: hR, hL: hL,
      paths: [[sL, sR], [neck, chest, [hx, hy]], [hL, hR], [sR, rA.mid, rA.end], [sL, lA.mid, lA.end], [hR, rL.mid, rL.end], [hL, lL.mid, lL.end]],
      eff: { rHand: rA.end, lHand: lA.end, lFoot: lL.end, hips: [hx, hy], gaze: [head[0] + Math.sin(p.gaze) * 34, head[1] - 4] }
    };
  }
  function pts(path) { return path.map(function (q) { return q[0].toFixed(1) + ',' + q[1].toFixed(1); }).join(' '); }

  // opts: {t, fps, onion:{on,preset,opacity,step}, active, selEffector, selCue, pulse}
  function render(svg, o) {
    svg.textContent = '';
    var pose = API.samplePose(o.t), sk = skeleton(pose);
    var floor = el('g', {}, svg);
    for (var i = 0; i < 5; i++) el('ellipse', { cx: 240, cy: 436, rx: 60 + i * 38, ry: 8 + i * 4, class: 'st-floor' }, floor);

    var on = o.onion.on && o.onion.preset !== 'off';
    if (on) {
      var fps = o.fps || 30, dt = o.onion.step / fps;
      var n = o.onion.preset === 'pm2' ? 2 : o.onion.preset === 'prev' ? 2 : 1;
      var op = o.onion.opacity / 100, offs = [];
      for (var k = 1; k <= n; k++) { offs.push(-k); if (o.onion.preset !== 'prev') offs.push(k); }
      offs.forEach(function (k) {
        var tt = o.t + k * dt;
        if (tt < 0 || tt > 2) return;
        var gs = skeleton(API.samplePose(tt)), col = k < 0 ? 'var(--onion-past)' : 'var(--onion-next)';
        var grp = el('g', { opacity: (op * (Math.abs(k) === 1 ? 1 : 0.55)).toFixed(2) }, svg);
        gs.paths.forEach(function (p) { el('polyline', { points: pts(p), class: 'st-ghost', stroke: col }, grp); });
        el('circle', { cx: gs.head[0], cy: gs.head[1], r: 20, fill: 'none', stroke: col, 'stroke-width': 3 }, grp);
      });
      ['rHand', 'lHand', 'lFoot'].forEach(function (name) { // motion arcs
        [[-1, 'var(--onion-past)'], [1, 'var(--onion-next)']].forEach(function (s) {
          if (s[0] > 0 && o.onion.preset === 'prev') return;
          var line = [];
          for (var j = 0; j <= 10; j++) {
            var tt = o.t + s[0] * (j / 10) * n * dt;
            if (tt < 0 || tt > 2) break;
            line.push(skeleton(API.samplePose(tt)).eff[name]);
          }
          if (line.length > 1) el('polyline', { points: pts(line), class: 'st-trail', stroke: s[1], opacity: (op + 0.15).toFixed(2) }, svg);
        });
      });
    }

    if (pose.prop) { // laptop prop (selected -> thicker outline)
      var pr = el('g', {}, svg);
      el('rect', { x: 296, y: 252, width: 92, height: 14, rx: 3, class: 'st-prop' + (o.selCue === 'c5' ? ' sel' : '') }, pr);
      el('path', { d: 'M306 252l8-44h62l8 44z', class: 'st-prop' + (o.selCue === 'c5' ? ' sel' : '') }, pr);
    }

    sk.paths.forEach(function (p) { el('polyline', { points: pts(p), class: 'st-limb' }, svg); });
    el('circle', { cx: sk.head[0], cy: sk.head[1], r: 22, class: 'st-head' }, svg);
    var gx = Math.sin(pose.gaze) * 5;
    el('circle', { cx: sk.head[0] - 8 + gx, cy: sk.head[1] - 3, r: 2.4, class: 'st-eye' }, svg);
    el('circle', { cx: sk.head[0] + 8 + gx, cy: sk.head[1] - 3, r: 2.4, class: 'st-eye' }, svg);
    el('path', { d: 'M' + (sk.head[0] - 8) + ' ' + (sk.head[1] + 8) + ' q8 ' + (3 + pose.smile * 8) + ' 16 0', class: 'st-face' }, svg);

    var kindOf = {};
    o.active.items.forEach(function (it) { if (it.cue.effector) kindOf[it.cue.effector] = it; });
    HANDLES.forEach(function (h) {
      var it = kindOf[h[0]], kind = it ? it.kind : 'none', pos = sk.eff[h[0]];
      var grp = el('g', { class: 'st-hdl ' + kind, 'data-eff': h[0], transform: 'translate(' + pos[0].toFixed(1) + ' ' + pos[1].toFixed(1) + ')' }, svg);
      el('circle', { class: 'ring', r: 15 }, grp);
      el('circle', { class: 'core', r: h[0] === 'hips' ? 8 : 7 }, grp);
      if (o.selEffector === h[0] || o.pulse === h[0]) {
        if (o.pulse === h[0]) el('circle', { class: 'st-pulse', r: 12 }, grp);
        el('text', { x: 14, y: -12 }, grp).textContent = h[1] + (kind === 'lock' ? ' 🔒' : '');
      }
    });
  }
  g.W2Stage = { render: render };
})(window);
