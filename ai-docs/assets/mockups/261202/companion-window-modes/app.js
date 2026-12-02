(function () {
  "use strict";

  const rail = document.getElementById("rail");
  const railPanel = document.getElementById("rail-panel");
  const rlist = document.getElementById("rlist");
  const fixedWindow = document.getElementById("fixed-window-frame");
  const fixedCanvas = document.getElementById("fixed-canvas");
  const mode1Canvas = document.getElementById("mode1-canvas");
  const resizeHandle = document.getElementById("resize-handle");
  const resizePill = document.getElementById("resize-pill");

  const stageReadout = document.getElementById("stage-readout");
  const panelMode2 = document.getElementById("panel-mode2");
  const panelFrosted = document.getElementById("panel-frosted");
  const frostedTitle = document.getElementById("frosted-title");
  const m3FadeRow = document.getElementById("m3-fade-row");
  const slotHeightRow = document.getElementById("slot-height-row");

  const m2FadeSlider = document.getElementById("m2-fade-slider");
  const m2FadeVal = document.getElementById("m2-fade-val");
  const resetM2Btn = document.getElementById("reset-m2-btn");

  const alphaSlider = document.getElementById("alpha-slider");
  const alphaVal = document.getElementById("alpha-val");
  const scrimSlider = document.getElementById("scrim-slider");
  const scrimVal = document.getElementById("scrim-val");
  const m3FadeSlider = document.getElementById("m3-fade-slider");
  const m3FadeVal = document.getElementById("m3-fade-val");
  const radiusSlider = document.getElementById("radius-slider");
  const radiusVal = document.getElementById("radius-val");
  const gutterSlider = document.getElementById("gutter-slider");
  const gutterVal = document.getElementById("gutter-val");
  const resetFrostedBtn = document.getElementById("reset-frosted-btn");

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

  const DEFAULT_FROSTED = {
    alpha: 72,       // 30..95
    blur: 8,         // 0 | 4 | 8 | 12
    scrim: 18,       // 0..50
    fadeH: 64,       // 24..140 (Mode 3)
    cardRadius: 10,  // 0..16
    gutter: 8        // 4..12
  };

  const state = {
    mode: 2,                 // 1 | 2 | 3 | 4
    m2FadeH: 72,             // 24..140
    frosted: { ...DEFAULT_FROSTED },
    slotHeight: 320,         // 184..480
    elevation: 0,
    distance: 0,
    maxScroll: 0,
    sweepActive: false,
    sweepDir: -1
  };

  // Deterministic twilight stars & firefly motes
  const STARS = Array.from({ length: 56 }, (_, i) => {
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

  // ===== Locked Full-Scroll Elevation Physics (distance / maxScroll, zero damping) =====
  function computeScrollMetrics() {
    const maxScroll = Math.max(0, rlist.scrollHeight - rlist.clientHeight);
    const scrollTop = clamp(rlist.scrollTop, 0, maxScroll);
    const distance = Math.max(0, maxScroll - scrollTop);
    const elev = maxScroll > 0 ? clamp(distance / maxScroll, 0, 1) : 0;

    state.maxScroll = maxScroll;
    state.distance = distance;
    state.elevation = elev;

    teleScroll.textContent = `${Math.round(scrollTop)}px`;
    teleDist.textContent = `${Math.round(distance)}px`;
    teleElev.textContent = elev.toFixed(2);
    teleFill.style.width = `${(elev * 100).toFixed(1)}%`;

    const modeTags = {
      1: "모드 1(하단고정)",
      2: "모드 2(배경우선)",
      3: "모드 3(메뉴·하단창)",
      4: "모드 4(메뉴·전체배경)"
    };
    const sizeInfo = state.mode === 4 ? "전체높이" : `창 ${state.slotHeight}px`;
    stageReadout.textContent = `${modeTags[state.mode]} · ${sizeInfo} · 고도 ${elev.toFixed(2)}`;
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
    const horizonY = lerp(ch * 0.62, ch * 0.34, elev);

    // 1. Twilight Dusk Sky Gradient
    const skyGrad = ctx.createLinearGradient(0, 0, 0, Math.min(ch, horizonY + 38));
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

    // 3. Crescent Moon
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

    drawHillLayer(
      horizonY + lerp(2, 6, elev),
      lerp(8, 13, elev),
      3.1,
      0.8,
      "#3d4d4d",
      "#23332f",
      0
    );

    drawHillLayer(
      horizonY + lerp(16, 46, elev),
      lerp(11, 17, elev),
      3.8,
      2.3,
      "#335638",
      "#1d3523",
      0.07
    );

    drawHillLayer(
      horizonY + lerp(36, 94, elev),
      lerp(13, 20, elev),
      4.4,
      4.1,
      "#3f6d31",
      "#1b3319",
      0.13
    );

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

    // 6. Swaying foreground grass silhouettes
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
      rows = [
        { z: "z: 30", name: "컴패니언 캐릭터 + 노트북", note: "pointer-events: none (푸터 안착)" },
        { z: "z: 20", name: `전경 풍경 창 (${state.slotHeight}px)`, note: `상단 페이드 ${state.m2FadeH}px · pointer-events: none` },
        { z: "z: 10", name: "워크스페이스 레일 (#rlist)", note: "풍경 뒤로 부드럽게 사라짐 · 하단 여백으로 끝까지 도달" }
      ];
    } else {
      const f = state.frosted;
      const sceneNote = state.mode === 3
        ? `하단 창 (${state.slotHeight}px) · 페이드 ${f.fadeH}px · 스크림 ${f.scrim}%`
        : `레일 전체 배경 · 스크림 ${f.scrim}%`;
      rows = [
        { z: "z: 30", name: "컴패니언 캐릭터 + 노트북", note: "pointer-events: none (메뉴 클릭 통과)" },
        { z: "z: 20", name: "반투명 라운드 카드 레일 (#rlist)", note: `불투명 ${f.alpha}% · 블러 ${f.blur}px · 라운딩 ${f.cardRadius}px · 여백 ${f.gutter}px` },
        { z: "z: 0", name: "배경 풍경 창 (Scenic Canvas)", note: sceneNote }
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
    rail.style.setProperty("--companion-slot", `${state.slotHeight}px`);

    const f = state.frosted;
    const activeFadeH = state.mode === 2 ? state.m2FadeH : f.fadeH;
    rail.style.setProperty("--fade-h", `${activeFadeH}px`);
    rail.style.setProperty("--menu-alpha", (f.alpha / 100).toFixed(2));
    rail.style.setProperty("--menu-blur", `${f.blur}px`);
    rail.style.setProperty("--scrim-alpha", (f.scrim / 100).toFixed(2));
    rail.style.setProperty("--card-radius", `${f.cardRadius}px`);
    rail.style.setProperty("--gutter", `${f.gutter}px`);

    panelMode2.hidden = state.mode !== 2;
    panelFrosted.hidden = !(state.mode === 3 || state.mode === 4);
    m3FadeRow.hidden = state.mode !== 3;
    slotHeightRow.hidden = state.mode === 4;

    if (state.mode === 3) {
      frostedTitle.textContent = "모드 3 · 하단 창 라운드 카드 조정";
    } else if (state.mode === 4) {
      frostedTitle.textContent = "모드 4 · 전체 배경 라운드 카드 조정";
    }

    m2FadeSlider.value = String(state.m2FadeH);
    m2FadeVal.textContent = `${state.m2FadeH}px`;

    alphaSlider.value = String(f.alpha);
    alphaVal.textContent = `${f.alpha}%`;
    scrimSlider.value = String(f.scrim);
    scrimVal.textContent = `${f.scrim}%`;
    m3FadeSlider.value = String(f.fadeH);
    m3FadeVal.textContent = `${f.fadeH}px`;
    radiusSlider.value = String(f.cardRadius);
    radiusVal.textContent = `${f.cardRadius}px`;
    gutterSlider.value = String(f.gutter);
    gutterVal.textContent = `${f.gutter}px`;

    document.querySelectorAll("[data-blur-pick]").forEach((btn) => {
      btn.classList.toggle("is-active", Number(btn.dataset.blurPick) === f.blur);
    });

    document.querySelectorAll("[data-mode-pick]").forEach((btn) => {
      const active = Number(btn.dataset.modePick) === state.mode;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-checked", active ? "true" : "false");
    });

    heightVal.textContent = `${state.slotHeight}px`;
    resizePill.textContent = `${state.slotHeight}px`;
    heightSlider.value = String(state.slotHeight);

    requestAnimationFrame(() => {
      computeScrollMetrics();
      redrawNow(performance.now() * 0.001);
    });
    updateLayerStack();
  }

  function setMode(nextMode) {
    const wasAtBottom = state.distance <= 4;
    state.mode = nextMode;
    syncUI();
    if (wasAtBottom) {
      requestAnimationFrame(() => {
        rlist.scrollTop = rlist.scrollHeight;
        computeScrollMetrics();
        redrawNow(performance.now() * 0.001);
      });
    }
  }

  // ===== Event Bindings =====
  rlist.addEventListener("scroll", () => {
    computeScrollMetrics();
    redrawNow(performance.now() * 0.001);
  }, { passive: true });

  document.querySelectorAll("[data-mode-pick]").forEach((btn) => {
    btn.addEventListener("click", () => setMode(Number(btn.dataset.modePick)));
  });

  // Mode 2 fade height
  m2FadeSlider.addEventListener("input", () => {
    state.m2FadeH = Number(m2FadeSlider.value);
    syncUI();
  });

  resetM2Btn.addEventListener("click", () => {
    state.m2FadeH = 72;
    syncUI();
  });

  // Modes 3 & 4 frosted card sliders
  alphaSlider.addEventListener("input", () => {
    state.frosted.alpha = Number(alphaSlider.value);
    syncUI();
  });

  document.querySelectorAll("[data-blur-pick]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.frosted.blur = Number(btn.dataset.blurPick);
      syncUI();
    });
  });

  scrimSlider.addEventListener("input", () => {
    state.frosted.scrim = Number(scrimSlider.value);
    syncUI();
  });

  m3FadeSlider.addEventListener("input", () => {
    state.frosted.fadeH = Number(m3FadeSlider.value);
    syncUI();
  });

  radiusSlider.addEventListener("input", () => {
    state.frosted.cardRadius = Number(radiusSlider.value);
    syncUI();
  });

  gutterSlider.addEventListener("input", () => {
    state.frosted.gutter = Number(gutterSlider.value);
    syncUI();
  });

  resetFrostedBtn.addEventListener("click", () => {
    state.frosted = { ...DEFAULT_FROSTED };
    syncUI();
  });

  heightSlider.addEventListener("input", () => {
    state.slotHeight = clamp(Number(heightSlider.value), 184, 480);
    syncUI();
  });

  resetHeightBtn.addEventListener("click", () => {
    state.slotHeight = 320;
    syncUI();
  });

  // Quick scroll presets & demo sweep
  function stopSweep() {
    state.sweepActive = false;
    autoSweepBtn.classList.remove("is-running");
    autoSweepBtn.textContent = "스크롤 왕복 ▶";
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
    autoSweepBtn.textContent = state.sweepActive ? "정지 ■" : "스크롤 왕복 ▶";
    if (state.sweepActive && rlist.scrollTop <= 2) {
      state.sweepDir = 1;
    } else if (state.sweepActive && rlist.scrollTop >= state.maxScroll - 2) {
      state.sweepDir = -1;
    }
  });

  rlist.addEventListener("wheel", stopSweep, { passive: true });
  rlist.addEventListener("pointerdown", stopSweep, { passive: true });

  // Top-edge Drag Resize Handle (.ws-companion-resize, 184..480px)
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
    const dy = dragStartY - e.clientY;
    state.slotHeight = clamp(Math.round(dragStartH + dy), 184, 480);
    rail.style.setProperty("--companion-slot", `${state.slotHeight}px`);
    heightSlider.value = String(state.slotHeight);
    heightVal.textContent = `${state.slotHeight}px`;
    resizePill.textContent = `${state.slotHeight}px`;
    computeScrollMetrics();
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
      state.slotHeight = clamp(state.slotHeight + 8, 184, 480);
      syncUI();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      state.slotHeight = clamp(state.slotHeight - 8, 184, 480);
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
        requestAnimationFrame(() => computeScrollMetrics());
      }
      return;
    }

    const row = e.target.closest(".rs");
    if (row) {
      e.preventDefault();
      rail.querySelectorAll(".rs.cur").forEach((r) => r.classList.remove("cur"));
      row.classList.add("cur");
      const modeSuffix = state.mode === 2
        ? " (풍경 상단 노출 영역)"
        : (state.mode >= 3 ? " (캐릭터 뒤 메뉴 통과 클릭)" : "");
      clickLogText.textContent = `세션 선택됨: ${row.dataset.session}${modeSuffix}`;
    }
  });

  // Keyboard shortcuts 1 / 2 / 3 / 4
  window.addEventListener("keydown", (e) => {
    if (e.target && (e.target.tagName === "INPUT" || e.target.tagName === "TEXTAREA")) return;
    if (e.key === "1") setMode(1);
    else if (e.key === "2") setMode(2);
    else if (e.key === "3") setMode(3);
    else if (e.key === "4") setMode(4);
  });

  // ResizeObserver keeps canvas crisp on slot/full switches
  if (typeof ResizeObserver === "function") {
    const ro = new ResizeObserver(() => {
      computeScrollMetrics();
      redrawNow(performance.now() * 0.001);
    });
    ro.observe(railPanel);
    ro.observe(fixedWindow);
  }

  // ===== Animation Loop =====
  let lastTs = performance.now();
  function tick(now) {
    const dt = Math.min(0.05, (now - lastTs) * 0.001);
    lastTs = now;

    if (state.sweepActive && state.maxScroll > 0) {
      const speed = 155;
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
    redrawNow(performance.now() * 0.001);
    requestAnimationFrame(tick);
  });
})();
