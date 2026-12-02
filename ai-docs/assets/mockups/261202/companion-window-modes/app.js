(function () {
  "use strict";

  const rail = document.getElementById("rail");
  const railPanel = document.getElementById("rail-panel");
  const rlist = document.getElementById("rlist");
  const fixedFrame = document.getElementById("fixed-window-frame");
  const bezelInner = fixedFrame.querySelector(".window-bezel-inner");
  const apertureSvg = document.getElementById("window-aperture-svg");
  const fixedCanvas = document.getElementById("fixed-canvas");
  const mode1Canvas = document.getElementById("mode1-canvas");
  const resizeHandle = document.getElementById("resize-handle");
  const resizePill = document.getElementById("resize-pill");

  const stageReadout = document.getElementById("stage-readout");
  const panelMode2 = document.getElementById("panel-mode2");
  const panelMode3 = document.getElementById("panel-mode3");
  const m2Hint = document.getElementById("m2-hint");
  const m2ShapeHint = document.getElementById("m2-shape-hint");
  const m2MorphVal = document.getElementById("m2-morph-val");
  const elevHint = document.getElementById("elev-hint");

  const opacitySlider = document.getElementById("opacity-slider");
  const opacityVal = document.getElementById("opacity-val");
  const heightSlider = document.getElementById("height-slider");
  const heightVal = document.getElementById("height-val");
  const resetHeightBtn = document.getElementById("reset-height-btn");
  const autoSweepBtn = document.getElementById("auto-sweep-btn");

  const teleFill = document.getElementById("tele-fill");
  const teleScroll = document.getElementById("tele-scroll");
  const teleDist = document.getElementById("tele-dist");
  const teleElev = document.getElementById("tele-elev");
  const layerStack = document.getElementById("layer-stack");
  const clickLogText = document.getElementById("click-log-text");

  const state = {
    mode: 3,
    m2Variant: "split",      // "split" | "inset"
    m2Shape: "mullion",      // "mullion" | "arch" | "cutout"
    m3Alpha: 58,             // 35..85
    m3Blur: 4,               // 0 | 4 | 8
    m3Edge: "fade",          // "fade" | "step"
    slotHeight: 320,         // 184..360
    elevMap: "full",         // "full" | "aperture"
    elevation: 0,
    distance: 0,
    maxScroll: 0,
    sweepActive: false,
    sweepDir: -1
  };

  // Deterministic twilight stars & firefly motes
  const STARS = Array.from({ length: 48 }, (_, i) => {
    const s1 = Math.sin(i * 127.1 + 31.7) * 43758.5453;
    const s2 = Math.sin(i * 269.5 + 183.3) * 43758.5453;
    const s3 = Math.sin(i * 419.2 + 91.1) * 43758.5453;
    return {
      x: s1 - Math.floor(s1),
      y: (s2 - Math.floor(s2)) * 0.56,
      r: 0.55 + (s3 - Math.floor(s3)) * 1.15,
      phase: (s1 - Math.floor(s1)) * Math.PI * 2,
      speed: 1.1 + (s2 - Math.floor(s2)) * 2.2
    };
  });

  const MOTES = Array.from({ length: 14 }, (_, i) => {
    const s1 = Math.sin(i * 73.1 + 19.4) * 19283.41;
    const s2 = Math.sin(i * 151.7 + 47.9) * 19283.41;
    return {
      x: s1 - Math.floor(s1),
      y: 0.45 + (s2 - Math.floor(s2)) * 0.5,
      phase: i * 0.9,
      speed: 0.35 + (s1 - Math.floor(s1)) * 0.45
    };
  });

  function lerp(a, b, t) {
    return a + (b - a) * t;
  }

  function clamp(v, lo, hi) {
    return Math.max(lo, Math.min(hi, v));
  }

  function mixRgb(c1, c2, t) {
    const r = Math.round(lerp(c1[0], c2[0], t));
    const g = Math.round(lerp(c1[1], c2[1], t));
    const b = Math.round(lerp(c1[2], c2[2], t));
    return `rgb(${r}, ${g}, ${b})`;
  }

  // ===== Scroll Physics (1:1 synchronous, zero damping) =====
  function computeScrollMetrics() {
    const maxScroll = Math.max(0, rlist.scrollHeight - rlist.clientHeight);
    const scrollTop = clamp(rlist.scrollTop, 0, maxScroll);
    const distance = Math.max(0, maxScroll - scrollTop);
    let elev = 0;
    if (state.elevMap === "full") {
      elev = maxScroll > 0 ? clamp(distance / maxScroll, 0, 1) : 0;
    } else {
      elev = state.slotHeight > 0 ? clamp(distance / state.slotHeight, 0, 1) : 0;
    }
    state.maxScroll = maxScroll;
    state.distance = distance;
    state.elevation = elev;

    teleScroll.textContent = `${Math.round(scrollTop)}px`;
    teleDist.textContent = `${Math.round(distance)}px`;
    teleElev.textContent = elev.toFixed(2);
    teleFill.style.width = `${(elev * 100).toFixed(1)}%`;

    const modeTag = state.mode === 2
      ? `모드 2${state.m2Variant === "split" ? "A" : "B"}`
      : `모드 ${state.mode}`;
    stageReadout.textContent = `${modeTag} · 창 ${state.slotHeight}px · 고도 ${elev.toFixed(2)}`;
  }

  // ===== Mode 2 Architectural Aperture Choreography =====
  // At scroll bottom (distance=0 => t=0): full-width open panorama.
  // Scrolling up (distance -> 120px => t -> 1): smoothly clips into chosen architectural shape.
  function updateMode2Aperture() {
    if (state.mode !== 2) {
      bezelInner.style.clipPath = "";
      fixedFrame.style.filter = "";
      apertureSvg.innerHTML = "";
      return;
    }

    const t = clamp(state.distance / 120, 0, 1);
    const pct = Math.round(t * 100);
    m2MorphVal.textContent = t <= 0.01 ? "0% (Full)" : (t >= 0.99 ? "100% (Clipped)" : `${pct}%`);

    const W = fixedFrame.clientWidth || 310;
    const H = fixedFrame.clientHeight || state.slotHeight;

    // 2B Overlay Inset: pull outer frame inward from full-width (t=0) to inset cutout (t=1)
    let rx = 0, ry = 0, rw = W, rh = H;
    if (state.m2Variant === "inset") {
      const padL = 7 * t;
      const padR = 13 * t; // keep right scrollbar track unobstructed
      const padT = 7 * t;
      const padB = 7 * t;
      const outerR = 10 * t;
      bezelInner.style.clipPath = `inset(${padT.toFixed(2)}px ${padR.toFixed(2)}px ${padB.toFixed(2)}px ${padL.toFixed(2)}px round ${outerR.toFixed(2)}px)`;
      fixedFrame.style.filter = t > 0.01
        ? `drop-shadow(0 ${(5 * t).toFixed(1)}px ${(14 * t).toFixed(1)}px rgba(0, 0, 0, ${(0.72 * t).toFixed(2)}))`
        : "";
      rx = padL;
      ry = padT;
      rw = Math.max(40, W - padL - padR);
      rh = Math.max(40, H - padT - padB);
    } else {
      bezelInner.style.clipPath = "";
      fixedFrame.style.filter = "";
    }

    if (t <= 0.002) {
      apertureSvg.setAttribute("viewBox", `0 0 ${W} ${H}`);
      apertureSvg.innerHTML = "";
      return;
    }

    apertureSvg.setAttribute("viewBox", `0 0 ${W} ${H}`);

    const holes = [];
    const holeOutlines = [];

    if (state.m2Shape === "mullion") {
      // 1. Triple Vertical Mullions (수직 3단 창살)
      const mx = 10 * t;
      const mt = 12 * t;
      const mb = 5 * t;
      const ax = rx + mx;
      const ay = ry + mt;
      const aw = Math.max(30, rw - mx * 2);
      const ah = Math.max(30, rh - mt - mb);
      const mw = 9 * t; // mullion bar thickness grows 0 -> 9px
      const avail = Math.max(24, aw - mw * 2);
      const wLeft = avail * 0.25;
      const wMid = avail * 0.50;
      const wRight = avail * 0.25;

      const bays = [
        { x: ax, w: wLeft, arch: 14 * t },
        { x: ax + wLeft + mw, w: wMid, arch: 20 * t },
        { x: ax + wLeft + mw + wMid + mw, w: wRight, arch: 14 * t }
      ];

      for (const b of bays) {
        const bx = b.x;
        const bw = b.w;
        const archH = Math.min(b.arch, bw * 0.45, ah * 0.35);
        const br = 4 * t;
        // Lancet / arched window bay path (clockwise)
        const p = [
          `M ${(bx).toFixed(2)} ${(ay + ah - br).toFixed(2)}`,
          `L ${(bx).toFixed(2)} ${(ay + archH).toFixed(2)}`,
          `Q ${(bx).toFixed(2)} ${(ay).toFixed(2)} ${(bx + bw * 0.5).toFixed(2)} ${(ay).toFixed(2)}`,
          `Q ${(bx + bw).toFixed(2)} ${(ay).toFixed(2)} ${(bx + bw).toFixed(2)} ${(ay + archH).toFixed(2)}`,
          `L ${(bx + bw).toFixed(2)} ${(ay + ah - br).toFixed(2)}`,
          `Q ${(bx + bw).toFixed(2)} ${(ay + ah).toFixed(2)} ${(bx + bw - br).toFixed(2)} ${(ay + ah).toFixed(2)}`,
          `L ${(bx + br).toFixed(2)} ${(ay + ah).toFixed(2)}`,
          `Q ${(bx).toFixed(2)} ${(ay + ah).toFixed(2)} ${(bx).toFixed(2)} ${(ay + ah - br).toFixed(2)}`,
          "Z"
        ].join(" ");
        holes.push(p);
        holeOutlines.push(p);
      }
    } else if (state.m2Shape === "arch") {
      // 2. Side Arches (양쪽 아치)
      const mx = 8 * t;
      const mt = 10 * t;
      const mb = 5 * t;
      const ax = rx + mx;
      const ay = ry + mt;
      const aw = Math.max(40, rw - mx * 2);
      const ah = Math.max(40, rh - mt - mb);
      const shoulderX = Math.min(54 * t, aw * 0.24);
      const shoulderY = Math.min(52 * t, ah * 0.26);
      const kneeY = ah * 0.62;
      const br = 8 * t;

      // Symmetrical inward double-arch portal framing center hero & rising vista
      const p = [
        `M ${(ax).toFixed(2)} ${(ay + ah - br).toFixed(2)}`,
        `L ${(ax).toFixed(2)} ${(ay + kneeY).toFixed(2)}`,
        `C ${(ax).toFixed(2)} ${(ay + kneeY * 0.56).toFixed(2)} ${(ax + shoulderX * 0.95).toFixed(2)} ${(ay + shoulderY * 1.15).toFixed(2)} ${(ax + shoulderX).toFixed(2)} ${(ay + shoulderY * 0.42).toFixed(2)}`,
        `Q ${(ax + aw * 0.28).toFixed(2)} ${(ay).toFixed(2)} ${(ax + aw * 0.5).toFixed(2)} ${(ay).toFixed(2)}`,
        `Q ${(ax + aw * 0.72).toFixed(2)} ${(ay).toFixed(2)} ${(ax + aw - shoulderX).toFixed(2)} ${(ay + shoulderY * 0.42).toFixed(2)}`,
        `C ${(ax + aw - shoulderX * 0.95).toFixed(2)} ${(ay + shoulderY * 1.15).toFixed(2)} ${(ax + aw).toFixed(2)} ${(ay + kneeY * 0.56).toFixed(2)} ${(ax + aw).toFixed(2)} ${(ay + kneeY).toFixed(2)}`,
        `L ${(ax + aw).toFixed(2)} ${(ay + ah - br).toFixed(2)}`,
        `Q ${(ax + aw).toFixed(2)} ${(ay + ah).toFixed(2)} ${(ax + aw - br).toFixed(2)} ${(ay + ah).toFixed(2)}`,
        `L ${(ax + br).toFixed(2)} ${(ay + ah).toFixed(2)}`,
        `Q ${(ax).toFixed(2)} ${(ay + ah).toFixed(2)} ${(ax).toFixed(2)} ${(ay + ah - br).toFixed(2)}`,
        "Z"
      ].join(" ");
      holes.push(p);
      holeOutlines.push(p);
    } else {
      // 3. Simple Stepped Cutout (심플 단차 창)
      const mx = 10 * t;
      const mt = 10 * t;
      const mb = 6 * t;
      const ax = rx + mx;
      const ay = ry + mt;
      const aw = Math.max(30, rw - mx * 2);
      const ah = Math.max(30, rh - mt - mb);
      const r = 11 * t;
      const p = [
        `M ${(ax + r).toFixed(2)} ${(ay).toFixed(2)}`,
        `L ${(ax + aw - r).toFixed(2)} ${(ay).toFixed(2)}`,
        `Q ${(ax + aw).toFixed(2)} ${(ay).toFixed(2)} ${(ax + aw).toFixed(2)} ${(ay + r).toFixed(2)}`,
        `L ${(ax + aw).toFixed(2)} ${(ay + ah - r).toFixed(2)}`,
        `Q ${(ax + aw).toFixed(2)} ${(ay + ah).toFixed(2)} ${(ax + aw - r).toFixed(2)} ${(ay + ah).toFixed(2)}`,
        `L ${(ax + r).toFixed(2)} ${(ay + ah).toFixed(2)}`,
        `Q ${(ax).toFixed(2)} ${(ay + ah).toFixed(2)} ${(ax).toFixed(2)} ${(ay + ah - r).toFixed(2)}`,
        `L ${(ax).toFixed(2)} ${(ay + r).toFixed(2)}`,
        `Q ${(ax).toFixed(2)} ${(ay).toFixed(2)} ${(ax + r).toFixed(2)} ${(ay).toFixed(2)}`,
        "Z"
      ].join(" ");
      holes.push(p);
      holeOutlines.push(p);
    }

    const outerPath = `M 0 0 L ${W} 0 L ${W} ${H} L 0 ${H} Z`;
    const matteFill = state.m2Variant === "inset" ? "#1e2024" : "#1e2024";
    const stepStroke = (3.5 * t).toFixed(2);
    const rimAlpha = (0.14 * t).toFixed(3);
    const shadowAlpha = (0.68 * t).toFixed(3);

    const outlinesMarkup = holeOutlines.map((d) => `
      <path d="${d}" fill="none" stroke="#101216" stroke-width="${stepStroke}" stroke-linejoin="round" opacity="${(0.92 * t).toFixed(3)}"/>
      <path d="${d}" fill="none" stroke="rgba(231, 231, 228, ${rimAlpha})" stroke-width="1" stroke-linejoin="round"/>
    `).join("");

    // Recessed inner frame rim for 2B outer edge
    const outerStep = state.m2Variant === "inset"
      ? `<rect x="${(rx + 0.5).toFixed(2)}" y="${(ry + 0.5).toFixed(2)}" width="${Math.max(1, rw - 1).toFixed(2)}" height="${Math.max(1, rh - 1).toFixed(2)}" rx="${(10 * t).toFixed(2)}" fill="none" stroke="rgba(231,231,228,${(0.11 * t).toFixed(3)})" stroke-width="1"/>`
      : "";

    apertureSvg.innerHTML = `
      <defs>
        <filter id="ap-shadow" x="-10%" y="-10%" width="120%" height="120%">
          <feDropShadow dx="0" dy="${(3 * t).toFixed(1)}" stdDeviation="${(4.5 * t).toFixed(1)}" flood-color="#000000" flood-opacity="${shadowAlpha}"/>
        </filter>
      </defs>
      <path d="${outerPath} ${holes.join(" ")}" fill="${matteFill}" fill-rule="evenodd" filter="url(#ap-shadow)"/>
      ${outlinesMarkup}
      ${outerStep}
    `;
  }

  // ===== Scenic Dusk Meadow Canvas Renderer =====
  function renderScenicCanvas(canvas, elev, timeSec) {
    const cw = canvas.clientWidth;
    const ch = canvas.clientHeight;
    if (!cw || !ch) return;

    const dpr = Math.min(2, window.devicePixelRatio || 1);
    const bw = Math.round(cw * dpr);
    const bh = Math.round(ch * dpr);
    if (canvas.width !== bw || canvas.height !== bh) {
      canvas.width = bw;
      canvas.height = bh;
    }

    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    ctx.save();
    ctx.scale(dpr, dpr);

    // Camera horizon: low ground-level at elev=0 (62%), rises up to ~34% at elev=1
    // revealing expansive rolling meadow & wide twilight sky
    const horizonY = lerp(ch * 0.62, ch * 0.34, elev);

    // 1. Twilight Dusk Sky Gradient
    const skyGrad = ctx.createLinearGradient(0, 0, 0, Math.min(ch, horizonY + 34));
    skyGrad.addColorStop(0.0, mixRgb([12, 18, 38], [9, 14, 32], elev));
    skyGrad.addColorStop(0.38, mixRgb([28, 40, 72], [22, 34, 66], elev));
    skyGrad.addColorStop(0.74, mixRgb([76, 68, 108], [62, 62, 102], elev));
    skyGrad.addColorStop(1.0, mixRgb([188, 126, 98], [168, 114, 96], elev));
    ctx.fillStyle = skyGrad;
    ctx.fillRect(0, 0, cw, ch);

    // Warm sunset horizon glow
    const sunX = cw * 0.32;
    const sunY = horizonY + 6;
    const sunGlow = ctx.createRadialGradient(sunX, sunY, 4, sunX, sunY, cw * 0.68);
    sunGlow.addColorStop(0, "rgba(255, 194, 138, 0.34)");
    sunGlow.addColorStop(0.45, "rgba(224, 132, 108, 0.16)");
    sunGlow.addColorStop(1, "rgba(224, 132, 108, 0)");
    ctx.fillStyle = sunGlow;
    ctx.fillRect(0, 0, cw, ch);

    // 2. Twinkling Stars
    for (const st of STARS) {
      const sy = st.y * ch * 0.85 - elev * 14;
      if (sy < 4 || sy > horizonY - 10) continue;
      const horizonFade = clamp((horizonY - sy) / 60, 0, 1);
      const twinkle = 0.45 + 0.55 * Math.sin(timeSec * st.speed + st.phase);
      ctx.fillStyle = `rgba(222, 232, 255, ${(twinkle * horizonFade * 0.88).toFixed(3)})`;
      ctx.beginPath();
      ctx.arc(st.x * cw, sy, st.r, 0, Math.PI * 2);
      ctx.fill();
    }

    // 3. Crescent Moon (clean closed silhouette without destination-out)
    const moonX = cw * 0.78;
    const moonY = lerp(ch * 0.20, ch * 0.13, elev);
    const moonHalo = ctx.createRadialGradient(moonX, moonY, 4, moonX, moonY, 34);
    moonHalo.addColorStop(0, "rgba(246, 236, 206, 0.30)");
    moonHalo.addColorStop(1, "rgba(246, 236, 206, 0)");
    ctx.fillStyle = moonHalo;
    ctx.beginPath();
    ctx.arc(moonX, moonY, 34, 0, Math.PI * 2);
    ctx.fill();

    ctx.fillStyle = "#f7edd2";
    ctx.beginPath();
    ctx.arc(moonX, moonY, 9.5, 0.32 * Math.PI, 1.66 * Math.PI);
    ctx.quadraticCurveTo(moonX - 1.2, moonY + 0.5, moonX + 5.1, moonY + 8.0);
    ctx.closePath();
    ctx.fill();

    // 4. Drifting Twilight Clouds
    const clouds = [
      { base: 0.15, y: 0.28, w: 96, h: 16, speed: 4.2, alpha: 0.34 },
      { base: 0.62, y: 0.21, w: 122, h: 19, speed: 2.8, alpha: 0.28 },
      { base: 0.40, y: 0.39, w: 140, h: 14, speed: 5.5, alpha: 0.24 },
      { base: 0.85, y: 0.34, w: 88, h: 13, speed: 3.4, alpha: 0.22 }
    ];
    for (const cl of clouds) {
      const cx = ((cl.base * cw + timeSec * cl.speed) % (cw + cl.w * 2)) - cl.w;
      const cy = lerp(ch * cl.y, ch * (cl.y - 0.08), elev);
      if (cy > horizonY - 4) continue;
      const g = ctx.createLinearGradient(0, cy - cl.h, 0, cy + cl.h * 0.6);
      g.addColorStop(0, `rgba(46, 55, 88, ${cl.alpha})`);
      g.addColorStop(1, `rgba(218, 152, 126, ${(cl.alpha * 0.85).toFixed(2)})`);
      ctx.fillStyle = g;
      ctx.beginPath();
      ctx.ellipse(cx, cy, cl.w * 0.5, cl.h * 0.5, 0, 0, Math.PI * 2);
      ctx.ellipse(cx - cl.w * 0.24, cy + 2, cl.w * 0.3, cl.h * 0.38, 0, 0, Math.PI * 2);
      ctx.ellipse(cx + cl.w * 0.26, cy + 3, cl.w * 0.28, cl.h * 0.35, 0, 0, Math.PI * 2);
      ctx.fill();
    }

    // 5. Rolling Parallax Meadow Hills (4 depth layers)
    function drawHillLayer(yBase, amp, freq, phase, topCol, botCol, waveAlpha) {
      const grad = ctx.createLinearGradient(0, yBase - amp, 0, ch);
      grad.addColorStop(0, topCol);
      grad.addColorStop(1, botCol);
      ctx.fillStyle = grad;
      ctx.beginPath();
      ctx.moveTo(0, ch);
      for (let x = 0; x <= cw + 6; x += 6) {
        const nx = x / cw;
        const h = Math.sin(nx * freq + phase) * amp
          + Math.sin(nx * (freq * 2.15) + phase * 1.7) * (amp * 0.36);
        ctx.lineTo(x, yBase + h);
      }
      ctx.lineTo(cw, ch);
      ctx.closePath();
      ctx.fill();

      if (waveAlpha > 0) {
        ctx.save();
        ctx.clip();
        // Animated breeze wind-wave shimmer across the grass slope
        const waveShift = (timeSec * 22) % cw;
        const wg = ctx.createLinearGradient(waveShift - 90, yBase, waveShift + 90, yBase + 45);
        wg.addColorStop(0, "rgba(176, 224, 118, 0)");
        wg.addColorStop(0.5, `rgba(176, 224, 118, ${waveAlpha})`);
        wg.addColorStop(1, "rgba(176, 224, 118, 0)");
        ctx.fillStyle = wg;
        ctx.fillRect(0, yBase - amp - 10, cw, ch - (yBase - amp - 10));
        ctx.restore();
      }
    }

    // Distant hazy ridge
    drawHillLayer(
      horizonY + lerp(2, 6, elev),
      lerp(8, 12, elev),
      3.1,
      0.8,
      "#3d4d4d",
      "#23332f",
      0
    );

    // Mid-far valley slope (separates sharply as camera rises)
    drawHillLayer(
      horizonY + lerp(16, 46, elev),
      lerp(11, 16, elev),
      3.8,
      2.3,
      "#335638",
      "#1d3523",
      0.07
    );

    // Mid-near sunlit dusk meadow
    drawHillLayer(
      horizonY + lerp(36, 94, elev),
      lerp(13, 19, elev),
      4.4,
      4.1,
      "#3f6d31",
      "#1b3319",
      0.13
    );

    // Foreground lush grass bank
    const fgY = horizonY + lerp(68, 152, elev);
    drawHillLayer(
      fgY,
      lerp(14, 22, elev),
      5.0,
      5.6,
      "#477a33",
      "#142514",
      0.16
    );

    // 6. Swaying foreground grass silhouettes along bottom crest
    ctx.strokeStyle = "#22411d";
    ctx.lineWidth = 1.4;
    ctx.lineCap = "round";
    for (let x = 4; x < cw; x += 9) {
      const nx = x / cw;
      const crestY = fgY
        + Math.sin(nx * 5.0 + 5.6) * lerp(14, 22, elev)
        + Math.sin(nx * 10.75 + 9.52) * lerp(5, 8, elev);
      if (crestY > ch - 2) continue;
      const sway = Math.sin(timeSec * 2.1 + x * 0.08) * 3.5;
      const bladeH = 8 + (x % 7);
      ctx.beginPath();
      ctx.moveTo(x, crestY + 3);
      ctx.quadraticCurveTo(x + sway * 0.5, crestY - bladeH * 0.5, x + sway, crestY - bladeH);
      ctx.stroke();
    }

    // 7. Soft twilight fireflies / pollen motes
    for (const m of MOTES) {
      const mx = ((m.x * cw + Math.sin(timeSec * m.speed + m.phase) * 14) + cw) % cw;
      const my = lerp(ch * m.y, ch * (m.y + 0.1), elev) + Math.cos(timeSec * (m.speed * 1.2) + m.phase) * 6;
      if (my < horizonY - 12 || my > ch - 4) continue;
      const glow = 0.25 + 0.55 * (0.5 + 0.5 * Math.sin(timeSec * 2.4 + m.phase));
      ctx.fillStyle = `rgba(244, 228, 148, ${glow.toFixed(3)})`;
      ctx.beginPath();
      ctx.arc(mx, my, 1.5, 0, Math.PI * 2);
      ctx.fill();
    }

    ctx.restore();
  }

  function redrawNow(timeSec) {
    const activeCanvas = state.mode === 1 ? mode1Canvas : fixedCanvas;
    renderScenicCanvas(activeCanvas, state.elevation, timeSec);
  }

  // ===== Layer Inspector Update =====
  function updateLayerStack() {
    let rows = [];
    if (state.mode === 1) {
      rows = [
        { z: "z: 30", name: "컴패니언 캐릭터 + 노트북", note: "pointer-events: none (하단 고정)" },
        { z: "z: 10", name: "워크스페이스 목록 (#rlist)", note: "불투명 · 최하단에 풍경 창 포함 (스크롤 아웃)" }
      ];
    } else if (state.mode === 2) {
      const varTxt = state.m2Variant === "split"
        ? "2A 분할 (창 위에서 스크롤 종료)"
        : "2B 인셋 (전체 높이 스크롤바 + 단차 창)";
      const shapeTxt = state.m2Shape === "mullion" ? "수직 3단 창살" : (state.m2Shape === "arch" ? "양쪽 아치" : "심플 단차 창");
      rows = [
        { z: "z: 30", name: "컴패니언 캐릭터 + 노트북", note: "pointer-events: none (푸터 안착)" },
        { z: state.m2Variant === "split" ? "z: 10" : "z: 20", name: `고정 불투명 창 · ${shapeTxt}`, note: `${varTxt} · 최하단 full → 스크롤 시 클립` },
        { z: "z: 5", name: "워크스페이스 목록 (#rlist)", note: "클릭/휠 활성" }
      ];
    } else {
      rows = [
        { z: "z: 30", name: "컴패니언 캐릭터 + 노트북", note: "pointer-events: none (메뉴 클릭 통과)" },
        { z: "z: 10", name: "반투명 메뉴 (#rlist)", note: `불투명도 ${state.m3Alpha}% · 블러 ${state.m3Blur}px` },
        { z: "z: 0", name: "고정 풍경 창 (Scenic Canvas)", note: state.m3Edge === "fade" ? "상단 부드러운 페이드" : "상단 단차 프레임" }
      ];
    }

    layerStack.innerHTML = rows.map((r) => `
      <div class="layer-row">
        <span class="layer-z">${r.z}</span>
        <span class="layer-name">${r.name}</span>
        <span class="layer-note">${r.note}</span>
      </div>
    `).join("");
  }

  // ===== Sync DOM attributes & Control States =====
  function syncUI() {
    rail.dataset.mode = String(state.mode);
    rail.dataset.m2Variant = state.m2Variant;
    rail.dataset.m2Shape = state.m2Shape;
    rail.dataset.m3Edge = state.m3Edge;
    rail.style.setProperty("--companion-slot", `${state.slotHeight}px`);
    rail.style.setProperty("--m3-alpha", (state.m3Alpha / 100).toFixed(2));
    rail.style.setProperty("--m3-blur", `${state.m3Blur}px`);

    panelMode2.hidden = state.mode !== 2;
    panelMode3.hidden = state.mode !== 3;

    document.querySelectorAll("[data-mode-pick]").forEach((btn) => {
      const active = Number(btn.dataset.modePick) === state.mode;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-checked", active ? "true" : "false");
    });

    document.querySelectorAll("[data-m2-var]").forEach((btn) => {
      btn.classList.toggle("is-active", btn.dataset.m2Var === state.m2Variant);
    });

    document.querySelectorAll("[data-m2-shape]").forEach((btn) => {
      btn.classList.toggle("is-active", btn.dataset.m2Shape === state.m2Shape);
    });

    document.querySelectorAll("[data-m3-blur]").forEach((btn) => {
      btn.classList.toggle("is-active", Number(btn.dataset.m3Blur) === state.m3Blur);
    });

    document.querySelectorAll("[data-m3-edge]").forEach((btn) => {
      btn.classList.toggle("is-active", btn.dataset.m3Edge === state.m3Edge);
    });

    document.querySelectorAll("[data-elev-map]").forEach((btn) => {
      btn.classList.toggle("is-active", btn.dataset.elevMap === state.elevMap);
    });

    m2Hint.textContent = state.m2Variant === "split"
      ? "분할 레이아웃: 스크롤바와 목록 영역이 단차 창 위에서 깔끔하게 끝납니다."
      : "인셋 컷아웃: 우측 전체 높이 스크롤바를 유지한 채 하단 좌측에 단차 창이 얹힙니다 (목록 하단 여백 포함).";

    const shapeHints = {
      mullion: "최하단에서는 full-width 파노라마로 열리고, 위로 스크롤하면 수직 3단 창살 프레임이 닫히며 풍경을 자릅니다.",
      arch: "최하단에서는 full-width 파노라마로 열리고, 위로 스크롤하면 양쪽 곡선 아치 창틀이 감싸듯 닫힙니다.",
      cutout: "최하단에서는 full-width 파노라마로 열리고, 위로 스크롤하면 심플한 단차 직사각형 컷아웃으로 정돈됩니다."
    };
    m2ShapeHint.textContent = shapeHints[state.m2Shape];

    elevHint.textContent = state.elevMap === "full"
      ? "전체 스크롤 연동: 맨 아래(0)에서 맨 위(1)까지 고정 창 풍경이 끊김 없이 계속 상승합니다."
      : "1× 창 높이 포화: 창 높이만큼 올라가면 고도 1에 일찍 도달해, 이후 상단 스크롤 중에는 카메라가 멈춥니다.";

    opacityVal.textContent = `${state.m3Alpha}%`;
    heightVal.textContent = `${state.slotHeight}px`;
    resizePill.textContent = `${state.slotHeight}px`;
    heightSlider.value = String(state.slotHeight);
    opacitySlider.value = String(state.m3Alpha);

    // Recompute scroll & aperture on layout change
    requestAnimationFrame(() => {
      computeScrollMetrics();
      updateMode2Aperture();
      redrawNow(performance.now() * 0.001);
    });
    updateLayerStack();
  }

  function setMode(nextMode) {
    // Keep visual bottom alignment when toggling modes from scroll bottom
    const wasAtBottom = state.distance <= 4;
    state.mode = nextMode;
    syncUI();
    if (wasAtBottom) {
      requestAnimationFrame(() => {
        rlist.scrollTop = rlist.scrollHeight;
        computeScrollMetrics();
        updateMode2Aperture();
        redrawNow(performance.now() * 0.001);
      });
    }
  }

  // ===== Event Bindings =====
  rlist.addEventListener("scroll", () => {
    computeScrollMetrics();
    updateMode2Aperture();
    redrawNow(performance.now() * 0.001);
  }, { passive: true });

  document.querySelectorAll("[data-mode-pick]").forEach((btn) => {
    btn.addEventListener("click", () => setMode(Number(btn.dataset.modePick)));
  });

  document.querySelectorAll("[data-m2-var]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.m2Variant = btn.dataset.m2Var;
      syncUI();
    });
  });

  document.querySelectorAll("[data-m2-shape]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.m2Shape = btn.dataset.m2Shape;
      syncUI();
    });
  });

  opacitySlider.addEventListener("input", () => {
    state.m3Alpha = Number(opacitySlider.value);
    syncUI();
  });

  document.querySelectorAll("[data-m3-blur]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.m3Blur = Number(btn.dataset.m3Blur);
      syncUI();
    });
  });

  document.querySelectorAll("[data-m3-edge]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.m3Edge = btn.dataset.m3Edge;
      syncUI();
    });
  });

  heightSlider.addEventListener("input", () => {
    state.slotHeight = clamp(Number(heightSlider.value), 184, 360);
    syncUI();
  });

  resetHeightBtn.addEventListener("click", () => {
    state.slotHeight = 320;
    syncUI();
  });

  document.querySelectorAll("[data-elev-map]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.elevMap = btn.dataset.elevMap;
      syncUI();
    });
  });

  // Quick scroll presets & demo sweep
  function stopSweep() {
    state.sweepActive = false;
    autoSweepBtn.classList.remove("is-running");
    autoSweepBtn.textContent = "왕복 데모 ▶";
  }

  document.querySelectorAll("[data-scroll-preset]").forEach((btn) => {
    btn.addEventListener("click", () => {
      stopSweep();
      const maxS = Math.max(0, rlist.scrollHeight - rlist.clientHeight);
      const kind = btn.dataset.scrollPreset;
      if (kind === "bottom") rlist.scrollTop = maxS;
      else if (kind === "mid") rlist.scrollTop = maxS * 0.5;
      else if (kind === "top") rlist.scrollTop = 0;
    });
  });

  autoSweepBtn.addEventListener("click", () => {
    state.sweepActive = !state.sweepActive;
    autoSweepBtn.classList.toggle("is-running", state.sweepActive);
    autoSweepBtn.textContent = state.sweepActive ? "정지 ■" : "왕복 데모 ▶";
    if (state.sweepActive && rlist.scrollTop <= 2) {
      state.sweepDir = 1;
    } else if (state.sweepActive && rlist.scrollTop >= state.maxScroll - 2) {
      state.sweepDir = -1;
    }
  });

  // Stop auto-sweep if user touches wheel/pointer inside #rlist
  rlist.addEventListener("wheel", stopSweep, { passive: true });
  rlist.addEventListener("pointerdown", stopSweep, { passive: true });

  // Top-edge Drag Resize Handle (.ws-companion-resize)
  let dragStartY = 0;
  let dragStartH = 320;

  resizeHandle.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    stopSweep();
    dragStartY = e.clientY;
    dragStartH = state.slotHeight;
    rail.dataset.resizing = "1";
    resizeHandle.setPointerCapture(e.pointerId);
  });

  resizeHandle.addEventListener("pointermove", (e) => {
    if (rail.dataset.resizing !== "1") return;
    const dy = dragStartY - e.clientY; // dragging up increases height
    state.slotHeight = clamp(Math.round(dragStartH + dy), 184, 360);
    rail.style.setProperty("--companion-slot", `${state.slotHeight}px`);
    heightSlider.value = String(state.slotHeight);
    heightVal.textContent = `${state.slotHeight}px`;
    resizePill.textContent = `${state.slotHeight}px`;
    computeScrollMetrics();
    updateMode2Aperture();
    redrawNow(performance.now() * 0.001);
  });

  function endDrag() {
    if (rail.dataset.resizing === "1") {
      delete rail.dataset.resizing;
      syncUI();
    }
  }
  resizeHandle.addEventListener("pointerup", endDrag);
  resizeHandle.addEventListener("pointercancel", endDrag);

  resizeHandle.addEventListener("keydown", (e) => {
    if (e.key === "ArrowUp") {
      e.preventDefault();
      state.slotHeight = clamp(state.slotHeight + 8, 184, 360);
      syncUI();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      state.slotHeight = clamp(state.slotHeight - 8, 184, 360);
      syncUI();
    }
  });

  // Workspace group collapse, session selection, and click-through verification
  rail.addEventListener("click", (e) => {
    const actBtn = e.target.closest("[data-act]");
    if (actBtn) {
      e.preventDefault();
      e.stopPropagation();
      clickLogText.textContent = `버튼 클릭됨: ${actBtn.dataset.act}`;
      return;
    }

    const wsToggle = e.target.closest("[data-ws-toggle]");
    if (wsToggle) {
      const section = wsToggle.closest(".rws");
      if (section) {
        const collapsed = section.classList.toggle("col");
        const togBtn = wsToggle.querySelector(".wstog");
        if (togBtn) togBtn.setAttribute("aria-expanded", collapsed ? "false" : "true");
        clickLogText.textContent = `워크스페이스 ${collapsed ? "접힘" : "펼침"}: ${wsToggle.dataset.wsToggle}`;
        requestAnimationFrame(() => {
          computeScrollMetrics();
          updateMode2Aperture();
        });
      }
      return;
    }

    const row = e.target.closest(".rs");
    if (row) {
      e.preventDefault();
      rail.querySelectorAll(".rs.cur").forEach((r) => r.classList.remove("cur"));
      row.classList.add("cur");
      const viaBehind = state.mode === 3 ? " (캐릭터 뒤 메뉴 통과 클릭)" : "";
      clickLogText.textContent = `세션 선택됨: ${row.dataset.session}${viaBehind}`;
    }
  });

  // Keyboard shortcuts 1 / 2 / 3
  window.addEventListener("keydown", (e) => {
    if (e.target && (e.target.tagName === "INPUT" || e.target.tagName === "TEXTAREA")) return;
    if (e.key === "1") setMode(1);
    else if (e.key === "2") setMode(2);
    else if (e.key === "3") setMode(3);
  });

  // Keep Mode 2 SVG viewBox synced if container changes
  if (typeof ResizeObserver === "function") {
    const ro = new ResizeObserver(() => {
      computeScrollMetrics();
      updateMode2Aperture();
      redrawNow(performance.now() * 0.001);
    });
    ro.observe(railPanel);
  }

  // ===== Animation Loop (clouds, wind waves, twinkling stars, optional sweep) =====
  let lastTs = performance.now();
  function tick(now) {
    const dt = Math.min(0.05, (now - lastTs) * 0.001);
    lastTs = now;

    if (state.sweepActive && state.maxScroll > 0) {
      const speed = 155; // px/sec
      let next = rlist.scrollTop + state.sweepDir * speed * dt;
      if (next <= 0) {
        next = 0;
        state.sweepDir = 1;
      } else if (next >= state.maxScroll) {
        next = state.maxScroll;
        state.sweepDir = -1;
      }
      rlist.scrollTop = next;
    }

    redrawNow(now * 0.001);
    requestAnimationFrame(tick);
  }

  // Boot at scroll bottom (elevation = 0)
  syncUI();
  requestAnimationFrame(() => {
    rlist.scrollTop = rlist.scrollHeight;
    computeScrollMetrics();
    updateMode2Aperture();
    redrawNow(performance.now() * 0.001);
    requestAnimationFrame(tick);
  });
})();
