/* Stylized companion bust (2D canvas stand-in for the VRM) with a scroll-coupled
   SpringBone-style simulation: 8 hair locks + 2 hoodie drawstrings as Verlet
   chains (length constraints, rest-pose stiffness, damping, a head sphere
   collider), plus an optional 1–2px chair spring. The platform (rail) moves
   with scrollTop, so in the character's frame each joint feels
   F = -a_platform * k_a - v_platform * k_drag   (gravityDir/gravityPower perturbation). */
(function () {
  "use strict";

  var SLOT_H = 240;           // layout is authored for the default --companion-slot
  var HEAD = { x: 0, y: 96 }; // head centre in slot space (x relative to centre)
  var STEP = 1 / 120;

  // Rest polylines in head-local px (+y down). Side locks hang along the cheeks
  // and curl in at the tips (bob); bangs fall over the forehead.
  var LOCKS = [
    { pts: [[-27, -20], [-31, -6], [-32, 8], [-31, 22], [-26, 34]], w0: 10, w1: 2, k: 150, side: true },
    { pts: [[-21, -27], [-25, -12], [-26.5, 2], [-25, 15], [-21.5, 26]], w0: 8, w1: 1.6, k: 165, side: true },
    { pts: [[27, -20], [31, -6], [32, 8], [31, 22], [26, 34]], w0: 10, w1: 2, k: 150, side: true },
    { pts: [[21, -27], [25, -12], [26.5, 2], [25, 15], [21.5, 26]], w0: 8, w1: 1.6, k: 165, side: true },
    { pts: [[-18, -37], [-21, -24], [-22.5, -11]], w0: 14, w1: 2.2, k: 210 },
    { pts: [[-7, -41], [-9, -26], [-11, -9]], w0: 16, w1: 2.4, k: 220 },
    { pts: [[5, -41], [5.5, -26], [3, -8]], w0: 16, w1: 2.4, k: 220 },
    { pts: [[16, -38], [19, -25], [21, -12]], w0: 14, w1: 2.2, k: 210 }
  ];
  // Drawstrings in body-local px, hanging from the collar eyelets.
  var STRINGS = [
    { root: [-7, 57], dir: -0.06 },
    { root: [7, 57], dir: 0.06 }
  ];
  var STR_SEG = 6, STR_N = 7;

  var RIM = [[182, 170, 222], [160, 190, 236], [236, 182, 150]];

  function makeChain(restLocal, k, damping, gravity) {
    var pts = restLocal.map(function (p) { return { x: p[0], y: p[1], px: p[0], py: p[1] }; });
    var len = [];
    for (var i = 1; i < restLocal.length; i++) {
      len.push(Math.hypot(restLocal[i][0] - restLocal[i - 1][0], restLocal[i][1] - restLocal[i - 1][1]));
    }
    return { rest: restLocal, pts: pts, len: len, k: k, damp: damping, g: gravity, init: false };
  }

  function create(canvas) {
    var ctx = canvas.getContext("2d");
    var W = 280, H = SLOT_H, dpr = 1;
    var t = 0, acc = 0;
    var body = { y: 0, v: 0 };        // chair spring offset (px, +down)
    var blink = { next: 2.2, phase: 0 };
    var cfg = { strength: 1, bounce: true, preset: 0, breeze: 0 };
    var plat = { v: 0, a: 0 };

    var hair = LOCKS.map(function (l) { var c = makeChain(l.pts, l.k, 3.6, 0); c.def = l; return c; });
    var strings = STRINGS.map(function (s) {
      var rest = [];
      for (var i = 0; i < STR_N; i++) rest.push([s.root[0] + s.dir * STR_SEG * i, s.root[1] + STR_SEG * i]);
      return makeChain(rest, 10, 2.2, 1100);
    });

    // transforms --------------------------------------------------------------
    function pose() {
      var breath = Math.sin(t * 1.55) * 0.55;
      var by = (cfg.bounce ? 2 * Math.tanh(body.y / 2) : 0) + breath;
      var sway = Math.sin(t * 0.52) * 0.9 + Math.sin(t * 0.21) * 0.5;
      var tilt = Math.sin(t * 0.37) * 0.018 + Math.sin(t * 0.13) * 0.01;
      var hy = by * 1.15 + Math.sin(t * 1.55 - 0.5) * 0.25;
      return {
        cx: W / 2,
        body: { x: W / 2, y: HEAD.y + by },
        head: { x: W / 2 + sway, y: HEAD.y + hy, r: tilt }
      };
    }
    function xf(f, lx, ly) {
      var c = Math.cos(f.r || 0), s = Math.sin(f.r || 0);
      return { x: f.x + lx * c - ly * s, y: f.y + lx * s + ly * c };
    }

    // simulation --------------------------------------------------------------
    function stepChain(ch, frame, fx, fy, dt, collider) {
      var P = ch.pts, n = P.length, i;
      var root = xf(frame, ch.rest[0][0], ch.rest[0][1]);
      if (!ch.init) {
        for (i = 0; i < n; i++) { var r0 = xf(frame, ch.rest[i][0], ch.rest[i][1]); P[i].x = P[i].px = r0.x; P[i].y = P[i].py = r0.y; }
        ch.init = true;
      }
      P[0].x = P[0].px = root.x; P[0].y = P[0].py = root.y;
      var damp = Math.max(0, 1 - ch.damp * dt);
      for (i = 1; i < n; i++) {
        var p = P[i];
        var rest = xf(frame, ch.rest[i][0], ch.rest[i][1]);
        var vx = (p.x - p.px) * damp, vy = (p.y - p.py) * damp;
        var ax = fx + ch.k * (rest.x - p.x);
        var ay = fy + ch.g + ch.k * (rest.y - p.y);
        p.px = p.x; p.py = p.y;
        p.x += vx + ax * dt * dt;
        p.y += vy + ay * dt * dt;
      }
      // length constraints (follow-the-leader from the root, like SpringBone)
      for (i = 1; i < n; i++) {
        var a = P[i - 1], b = P[i];
        var dx = b.x - a.x, dy = b.y - a.y, d = Math.hypot(dx, dy) || 1;
        var L = ch.len[i - 1];
        b.x = a.x + dx / d * L; b.y = a.y + dy / d * L;
        if (collider) {
          var cx = b.x - collider.x, cy = b.y - collider.y, cd = Math.hypot(cx, cy);
          if (cd < collider.r) { b.x = collider.x + cx / (cd || 1) * collider.r; b.y = collider.y + cy / (cd || 1) * collider.r; }
        }
      }
    }

    function simulate(dt) {
      // chair spring driven by platform acceleration (pseudo-force -a)
      var kb = 170, cb = 11;
      var fa = -plat.a * 0.06 * cfg.strength;
      body.v += (-kb * body.y - cb * body.v + fa) * dt;
      body.y += body.v * dt;
      if (!cfg.bounce) { body.y *= 0.8; body.v *= 0.8; }

      var f = pose();
      var s = cfg.strength;
      // platform frame perturbation: descending (v>0) => air flows up, hair lifts
      var fy = (-plat.a * 0.22 - plat.v * 0.95) * s;
      fy = Math.max(-2600, Math.min(2600, fy));
      var breeze = cfg.breeze * (Math.sin(t * 1.1) * 0.6 + Math.sin(t * 2.7 + 1.3) * 0.4) * (0.55 + 0.45 * Math.sin(t * 0.31));
      var headCol = { x: f.head.x, y: f.head.y + 2, r: 25.5 };
      hair.forEach(function (ch) {
        var lateral = ch.def.side ? breeze * 70 : breeze * 30;
        stepChain(ch, f.head, lateral, fy, dt, ch.def.side ? headCol : null);
      });
      // strings hang under real gravity (1100); the perturbation lightens them but
      // never fully cancels it, and the eyelet angle adds a slight sideways swing
      var sfy = Math.max(fy * 0.5, -800);
      strings.forEach(function (ch, idx) {
        var side = idx === 0 ? -1 : 1;
        stepChain(ch, { x: f.body.x, y: f.body.y, r: 0 }, breeze * 40 + side * sfy * 0.08, sfy, dt, null);
      });
    }

    function step(dt, input) {
      cfg.strength = input.strength;
      cfg.bounce = input.bounce;
      cfg.preset = input.preset;
      cfg.breeze = input.preset === 2 && input.frame ? 1 : input.preset === 1 && input.frame ? 0.35 : 0;
      plat.v = input.v; plat.a = input.a;
      acc += Math.min(dt, 0.1);
      var guard = 0;
      while (acc >= STEP && guard++ < 12) { t += STEP; simulate(STEP); acc -= STEP; }
      // blink
      blink.next -= dt;
      if (blink.next <= 0) { blink.phase += dt / 0.16; if (blink.phase >= 1) { blink.phase = 0; blink.next = 2.8 + Math.random() * 3.2; } }
    }

    // drawing -----------------------------------------------------------------
    function smooth(P, move) {
      if (move) ctx.moveTo(P[0].x, P[0].y); else ctx.lineTo(P[0].x, P[0].y);
      for (var i = 1; i < P.length - 1; i++) {
        ctx.quadraticCurveTo(P[i].x, P[i].y, (P[i].x + P[i + 1].x) / 2, (P[i].y + P[i + 1].y) / 2);
      }
      ctx.lineTo(P[P.length - 1].x, P[P.length - 1].y);
    }
    function ribbon(pts, w0, w1) {
      var n = pts.length, L = [], R = [];
      for (var i = 0; i < n; i++) {
        var a = pts[Math.max(0, i - 1)], b = pts[Math.min(n - 1, i + 1)];
        var dx = b.x - a.x, dy = b.y - a.y, l = Math.hypot(dx, dy) || 1;
        var nx = -dy / l, ny = dx / l, w = (w0 + (w1 - w0) * Math.pow(i / (n - 1), 0.85)) * 0.5;
        L.push({ x: pts[i].x + nx * w, y: pts[i].y + ny * w });
        R.push({ x: pts[i].x - nx * w, y: pts[i].y - ny * w });
      }
      ctx.beginPath();
      smooth(L, true);
      smooth(R.reverse(), false);
      ctx.closePath();
      return { L: L, R: R.reverse() };
    }
    function rgba(c, a) { return "rgba(" + c[0] + "," + c[1] + "," + c[2] + "," + a + ")"; }

    function inHead(f, fn) { ctx.save(); ctx.translate(f.x, f.y); ctx.rotate(f.r); fn(); ctx.restore(); }

    function draw() {
      if (!ctx) return;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, W, H);
      var f = pose();
      var rim = RIM[cfg.preset] || RIM[0];
      var bx = f.body.x, byy = f.body.y;
      // scale for slots taller/shorter than 240
      var sc = H / SLOT_H;
      if (sc !== 1) { ctx.translate(W / 2, H); ctx.scale(sc, sc); ctx.translate(-W / 2, -SLOT_H); }

      // average side-lock tip displacement drives the back-hair hem a little
      var hem = 0;
      [0, 2].forEach(function (i) { var ch = hair[i], tip = ch.pts[ch.pts.length - 1], r = xf(f.head, ch.rest[ch.rest.length - 1][0], ch.rest[ch.rest.length - 1][1]); hem += (tip.y - r.y) * 0.5; });
      hem = Math.max(-8, Math.min(8, hem * 0.6));

      // hood back (behind head, on the shoulders)
      ctx.fillStyle = "#24262e";
      ctx.beginPath(); ctx.ellipse(bx, byy + 49, 37, 12, 0, 0, Math.PI * 2); ctx.fill();

      // back hair mass
      inHead(f.head, function () {
        var g = ctx.createLinearGradient(0, -52, 0, 40);
        g.addColorStop(0, "#b9b2a3"); g.addColorStop(0.6, "#9a9486"); g.addColorStop(1, "#7f7a6f");
        ctx.fillStyle = g;
        ctx.beginPath();
        ctx.moveTo(0, -52);
        ctx.bezierCurveTo(24, -52, 39, -36, 39, -10);
        ctx.bezierCurveTo(39, 8, 38, 24, 32, 35 + hem);
        ctx.quadraticCurveTo(26, 42 + hem, 17, 37 + hem * 0.6);
        ctx.lineTo(-17, 37 + hem * 0.6);
        ctx.quadraticCurveTo(-26, 42 + hem, -32, 35 + hem);
        ctx.bezierCurveTo(-38, 24, -39, 8, -39, -10);
        ctx.bezierCurveTo(-39, -36, -24, -52, 0, -52);
        ctx.fill();
        ctx.strokeStyle = rgba(rim, 0.28); ctx.lineWidth = 1.4;
        ctx.beginPath(); ctx.moveTo(-36, -24); ctx.bezierCurveTo(-30, -48, 30, -48, 36, -24); ctx.stroke();
      });

      // torso (hoodie)
      ctx.save(); ctx.translate(bx, byy);
      var tg = ctx.createLinearGradient(0, 40, 0, 150);
      tg.addColorStop(0, "#373b46"); tg.addColorStop(0.45, "#2a2d36"); tg.addColorStop(1, "#1d1f25");
      ctx.fillStyle = tg;
      ctx.beginPath();
      ctx.moveTo(-13, 42); ctx.quadraticCurveTo(-30, 50, -56, 59); ctx.quadraticCurveTo(-80, 67, -86, 96);
      ctx.lineTo(-93, 152); ctx.lineTo(93, 152); ctx.lineTo(86, 96);
      ctx.quadraticCurveTo(80, 67, 56, 59); ctx.quadraticCurveTo(30, 50, 13, 42); ctx.closePath();
      ctx.fill();
      // shoulder rim light + quiet fold lines
      ctx.strokeStyle = rgba(rim, 0.32); ctx.lineWidth = 1.3;
      ctx.beginPath(); ctx.moveTo(-20, 46); ctx.quadraticCurveTo(-30, 50, -56, 59); ctx.quadraticCurveTo(-80, 67, -86, 96); ctx.stroke();
      ctx.beginPath(); ctx.moveTo(20, 46); ctx.quadraticCurveTo(30, 50, 56, 59); ctx.quadraticCurveTo(80, 67, 86, 96); ctx.stroke();
      ctx.strokeStyle = "rgba(0,0,0,.28)"; ctx.lineWidth = 1.2;
      ctx.beginPath(); ctx.moveTo(-58, 64); ctx.quadraticCurveTo(-62, 90, -60, 118); ctx.stroke();
      ctx.beginPath(); ctx.moveTo(58, 64); ctx.quadraticCurveTo(62, 90, 60, 118); ctx.stroke();
      // laptop screen spill on the chest
      var sp = ctx.createRadialGradient(0, 100, 4, 0, 100, 70);
      sp.addColorStop(0, "rgba(140,170,255,.10)"); sp.addColorStop(1, "rgba(140,170,255,0)");
      ctx.fillStyle = sp; ctx.fillRect(-90, 40, 180, 110);
      ctx.restore();

      // neck
      inHead({ x: f.head.x, y: f.head.y, r: f.head.r * 0.4 }, function () {
        var ng = ctx.createLinearGradient(0, 18, 0, 54);
        ng.addColorStop(0, "#b8988a"); ng.addColorStop(1, "#d2b4a4");
        ctx.fillStyle = ng;
        ctx.beginPath(); ctx.moveTo(-9.5, 18); ctx.lineTo(9.5, 18); ctx.lineTo(10.5, 54); ctx.lineTo(-10.5, 54); ctx.closePath(); ctx.fill();
      });

      // collar: hood roll + front neckline band
      ctx.save(); ctx.translate(bx, byy);
      ctx.fillStyle = "#30343d";
      ctx.beginPath(); ctx.ellipse(-23, 49, 13, 7.5, 0.35, 0, Math.PI * 2); ctx.fill();
      ctx.beginPath(); ctx.ellipse(23, 49, 13, 7.5, -0.35, 0, Math.PI * 2); ctx.fill();
      var cg = ctx.createLinearGradient(0, 42, 0, 66);
      cg.addColorStop(0, "#3a3e49"); cg.addColorStop(1, "#22242b");
      ctx.fillStyle = cg;
      ctx.beginPath(); ctx.moveTo(-24, 44); ctx.quadraticCurveTo(0, 70, 24, 44); ctx.lineTo(17, 43); ctx.quadraticCurveTo(0, 59, -17, 43); ctx.closePath(); ctx.fill();
      ctx.strokeStyle = rgba(rim, 0.22); ctx.lineWidth = 1;
      ctx.beginPath(); ctx.moveTo(-17, 43); ctx.quadraticCurveTo(0, 59, 17, 43); ctx.stroke();
      // eyelets
      ctx.fillStyle = "#7d828c";
      ctx.beginPath(); ctx.arc(-7, 57, 1.6, 0, Math.PI * 2); ctx.arc(7, 57, 1.6, 0, Math.PI * 2); ctx.fill();
      ctx.restore();

      // drawstrings (physics)
      strings.forEach(function (ch) {
        var P = ch.pts;
        ctx.lineCap = "round"; ctx.lineJoin = "round";
        ctx.strokeStyle = "rgba(0,0,0,.35)"; ctx.lineWidth = 3;
        ctx.beginPath(); smooth(P.map(function (p) { return { x: p.x + 0.8, y: p.y + 0.8 }; }), true); ctx.stroke();
        ctx.strokeStyle = "#cbc7be"; ctx.lineWidth = 2.1;
        ctx.beginPath(); smooth(P.slice(0, P.length - 1), true); ctx.stroke();
        var a = P[P.length - 2], b = P[P.length - 1];
        ctx.strokeStyle = "#8e949e"; ctx.lineWidth = 3;
        ctx.beginPath(); ctx.moveTo(a.x + (b.x - a.x) * 0.2, a.y + (b.y - a.y) * 0.2); ctx.lineTo(b.x, b.y); ctx.stroke();
        ctx.strokeStyle = "rgba(255,255,255,.35)"; ctx.lineWidth = 0.8;
        ctx.beginPath(); ctx.moveTo(a.x + (b.x - a.x) * 0.3 - 0.6, a.y + (b.y - a.y) * 0.3); ctx.lineTo(b.x - 0.6, b.y - 1); ctx.stroke();
      });

      // lapel badge (character's left chest = viewer's right)
      ctx.save(); ctx.translate(bx + 33, byy + 80);
      ctx.fillStyle = "#273149"; ctx.beginPath(); ctx.arc(0, 0, 4.4, 0, Math.PI * 2); ctx.fill();
      ctx.strokeStyle = "rgba(122,162,255,.8)"; ctx.lineWidth = 1.3; ctx.stroke();
      ctx.fillStyle = "rgba(255,255,255,.55)"; ctx.beginPath(); ctx.arc(-1.3, -1.4, 1, 0, Math.PI * 2); ctx.fill();
      ctx.restore();

      // face
      inHead(f.head, function () {
        var fg = ctx.createLinearGradient(-28, -30, 24, 34);
        fg.addColorStop(0, "#f1dccd"); fg.addColorStop(0.65, "#e5c9b8"); fg.addColorStop(1, "#cfae9c");
        ctx.fillStyle = fg;
        ctx.beginPath();
        ctx.moveTo(0, -34);
        ctx.bezierCurveTo(18, -34, 28, -22, 28, -4);
        ctx.bezierCurveTo(28, 10, 22, 22, 12, 29);
        ctx.quadraticCurveTo(5, 34, 0, 34);
        ctx.quadraticCurveTo(-5, 34, -12, 29);
        ctx.bezierCurveTo(-22, 22, -28, 10, -28, -4);
        ctx.bezierCurveTo(-28, -22, -18, -34, 0, -34);
        ctx.fill();
        // screen glow from below
        var sg = ctx.createRadialGradient(0, 40, 2, 0, 40, 40);
        sg.addColorStop(0, "rgba(150,180,255,.16)"); sg.addColorStop(1, "rgba(150,180,255,0)");
        ctx.fillStyle = sg; ctx.fill();
        // blush
        [-15, 15].forEach(function (x) {
          var bg = ctx.createRadialGradient(x, 12, 0, x, 12, 7);
          bg.addColorStop(0, "rgba(230,130,130,.22)"); bg.addColorStop(1, "rgba(230,130,130,0)");
          ctx.fillStyle = bg; ctx.beginPath(); ctx.ellipse(x, 12, 7, 4.5, 0, 0, Math.PI * 2); ctx.fill();
        });
        // eyes
        var open = blink.phase > 0 ? Math.abs(Math.cos(blink.phase * Math.PI)) : 1;
        [-11, 11].forEach(function (x) {
          ctx.save(); ctx.translate(x, 3); ctx.scale(1, Math.max(0.08, open));
          var ig = ctx.createLinearGradient(0, -6, 0, 6);
          ig.addColorStop(0, "#2b3044"); ig.addColorStop(1, "#5d6c8c");
          ctx.fillStyle = ig; ctx.beginPath(); ctx.ellipse(0, 0, 4.8, 6, 0, 0, Math.PI * 2); ctx.fill();
          ctx.fillStyle = "#1a1c26"; ctx.beginPath(); ctx.ellipse(0, 0.6, 2.2, 3, 0, 0, Math.PI * 2); ctx.fill();
          ctx.fillStyle = "rgba(255,255,255,.88)"; ctx.beginPath(); ctx.arc(-1.6, -2.4, 1.4, 0, Math.PI * 2); ctx.fill();
          ctx.fillStyle = "rgba(255,255,255,.4)"; ctx.beginPath(); ctx.arc(1.6, 2.4, 0.8, 0, Math.PI * 2); ctx.fill();
          ctx.restore();
          ctx.strokeStyle = "#3a302c"; ctx.lineWidth = 1.8; ctx.lineCap = "round";
          ctx.beginPath();
          var lid = 3 - 6 * Math.max(0.08, open);
          ctx.moveTo(x - 6, lid + 1.2); ctx.quadraticCurveTo(x, lid - 2.2, x + 6.2, lid + 0.6);
          ctx.stroke();
          ctx.strokeStyle = "rgba(169,159,143,.6)"; ctx.lineWidth = 1.4;
          ctx.beginPath(); ctx.moveTo(x - 4.5, -8.5); ctx.quadraticCurveTo(x, -10.2, x + 4.5, -8.8); ctx.stroke();
        });
        ctx.strokeStyle = "rgba(160,110,100,.45)"; ctx.lineWidth = 1;
        ctx.beginPath(); ctx.moveTo(1, 11); ctx.lineTo(0, 14); ctx.stroke();
        ctx.strokeStyle = "#b0706a"; ctx.lineWidth = 1.3;
        ctx.beginPath(); ctx.moveTo(-3, 21); ctx.quadraticCurveTo(0, 22.6, 3, 21); ctx.stroke();

        // crown cap (front scalp) with the anime "angel ring" sheen
        var hg = ctx.createLinearGradient(0, -52, 0, -22);
        hg.addColorStop(0, "#e2ddcf"); hg.addColorStop(1, "#c7c0b0");
        ctx.fillStyle = hg;
        ctx.beginPath();
        ctx.moveTo(-31, -14);
        ctx.bezierCurveTo(-34, -42, -18, -53, 0, -53);
        ctx.bezierCurveTo(18, -53, 34, -42, 31, -14);
        ctx.quadraticCurveTo(26, -30, 12, -36);
        ctx.quadraticCurveTo(0, -39, -12, -36);
        ctx.quadraticCurveTo(-26, -30, -31, -14);
        ctx.fill();
        ctx.strokeStyle = "rgba(255,252,240,.45)"; ctx.lineWidth = 2.2;
        ctx.beginPath(); ctx.moveTo(-22, -40); ctx.quadraticCurveTo(0, -48, 22, -40); ctx.stroke();
        ctx.strokeStyle = rgba(rim, 0.4); ctx.lineWidth = 1.2;
        ctx.beginPath(); ctx.moveTo(-30, -24); ctx.bezierCurveTo(-31, -46, -14, -53, 0, -53); ctx.stroke();
      });

      // physics locks (drawn in slot space)
      hair.forEach(function (ch, idx) {
        var def = ch.def;
        var e = ribbon(ch.pts, def.w0, def.w1);
        var a = ch.pts[0], b = ch.pts[ch.pts.length - 1];
        var g = ctx.createLinearGradient(a.x, a.y, b.x, b.y);
        if (def.side) { g.addColorStop(0, "#cdc6b6"); g.addColorStop(0.7, "#d9d3c4"); g.addColorStop(1, "#b2ab9b"); }
        else { g.addColorStop(0, "#d6cfbf"); g.addColorStop(1, "#e6e1d3"); }
        ctx.fillStyle = g; ctx.fill();
        ctx.strokeStyle = def.side ? "rgba(90,82,70,.28)" : "rgba(110,100,86,.16)"; ctx.lineWidth = 0.7; ctx.stroke();
        // sheen along the strand, rim on the outer edge
        ctx.strokeStyle = "rgba(255,253,244,.35)"; ctx.lineWidth = 1;
        ctx.beginPath(); smooth(ch.pts.slice(0, Math.max(2, ch.pts.length - 1)), true); ctx.stroke();
        if (def.side) {
          // the outer edge faces away from the face: the smaller-x edge on the left side
          var outerIsLeft = ch.pts[0].x < W / 2;
          var outer = outerIsLeft ? (e.L[0].x < e.R[0].x ? e.L : e.R) : (e.L[0].x > e.R[0].x ? e.L : e.R);
          ctx.strokeStyle = rgba(rim, 0.45); ctx.lineWidth = 1.1;
          ctx.beginPath(); smooth(outer, true); ctx.stroke();
        }
      });

      // laptop lid (fixed to the platform, so the chair bounce reads against it)
      var lt = 192, lb = SLOT_H + 6, cx = W / 2;
      ctx.save();
      ctx.beginPath();
      ctx.moveTo(cx - 84, lt + 6); ctx.quadraticCurveTo(cx - 84, lt, cx - 78, lt);
      ctx.lineTo(cx + 78, lt); ctx.quadraticCurveTo(cx + 84, lt, cx + 84, lt + 6);
      ctx.lineTo(cx + 94, lb); ctx.lineTo(cx - 94, lb); ctx.closePath();
      var lg = ctx.createLinearGradient(0, lt, 0, lb);
      lg.addColorStop(0, "#33363d"); lg.addColorStop(0.25, "#26282e"); lg.addColorStop(1, "#18191d");
      ctx.fillStyle = lg; ctx.fill();
      ctx.clip();
      ctx.globalAlpha = 0.05; ctx.strokeStyle = "#ffffff"; ctx.lineWidth = 0.5;
      for (var y = lt + 2; y < lb; y += 1.6) { ctx.beginPath(); ctx.moveTo(cx - 96, y + Math.sin(y * 3.1) * 0.3); ctx.lineTo(cx + 96, y); ctx.stroke(); }
      ctx.globalAlpha = 1;
      var lgl = ctx.createRadialGradient(cx, lt + 24, 1, cx, lt + 24, 14);
      lgl.addColorStop(0, "rgba(122,162,255,.30)"); lgl.addColorStop(1, "rgba(122,162,255,0)");
      ctx.fillStyle = lgl; ctx.fillRect(cx - 20, lt + 8, 40, 32);
      ctx.fillStyle = "rgba(200,212,240,.32)";
      ctx.beginPath(); ctx.moveTo(cx, lt + 19); ctx.lineTo(cx + 5, lt + 24); ctx.lineTo(cx, lt + 29); ctx.lineTo(cx - 5, lt + 24); ctx.closePath(); ctx.fill();
      ctx.restore();
      ctx.strokeStyle = "rgba(120,126,140,.75)"; ctx.lineWidth = 1;
      ctx.beginPath(); ctx.moveTo(cx - 83.5, lt + 6); ctx.quadraticCurveTo(cx - 83.5, lt + 0.5, cx - 78, lt + 0.5); ctx.lineTo(cx + 78, lt + 0.5); ctx.quadraticCurveTo(cx + 83.5, lt + 0.5, cx + 83.5, lt + 6); ctx.stroke();
      ctx.strokeStyle = rgba(rim, 0.25);
      ctx.beginPath(); ctx.moveTo(cx - 70, lt - 0.5); ctx.lineTo(cx + 70, lt - 0.5); ctx.stroke();
    }

    function resize(w, h, ratio) {
      W = w; H = h; dpr = ratio;
      canvas.width = Math.max(1, Math.round(w * ratio));
      canvas.height = Math.max(1, Math.round(h * ratio));
      hair.forEach(function (c) { c.init = false; });
      strings.forEach(function (c) { c.init = false; });
    }

    return {
      resize: resize, step: step, draw: draw,
      bounceOffset: function () { return cfg.bounce ? 2 * Math.tanh(body.y / 2) : 0; }
    };
  }

  window.CrsCompanion = { create: create };
})();
