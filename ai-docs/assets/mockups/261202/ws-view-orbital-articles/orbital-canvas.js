/**
 * orbital-canvas.js — Interactive HTML5 Canvas Electron Orbital Visualizer
 * (<v:figure kind="orbital-sim"> prototype component).
 *
 * Self-contained, zero external dependencies, HiDPI-aware, responsive across
 * 880px (whiteboard), 480px (chat), and 320px (companion) via ResizeObserver.
 */
(function (global) {
  'use strict';

  const COLORS = {
    bg: '#121418',
    gridDot: 'rgba(255, 255, 255, 0.055)',
    axis: 'rgba(154, 162, 178, 0.22)',
    axisText: 'rgba(154, 162, 178, 0.72)',
    nucleusCore: '#f6d9bd',
    nucleusRing: '#e0a84a',
    posRgb: [91, 155, 240],   // #5b9bf0 blue (+ phase)
    negRgb: [165, 123, 240],  // #a57bf0 purple (- phase)
    nodeAmber: '#e0a84a',
    nodeAmberSoft: 'rgba(224, 168, 74, 0.14)',
    bohrOrbit: 'rgba(154, 162, 178, 0.34)',
    bohrActive: '#5b9bf0',
    spiralWarn: '#f0797e',
    green: '#5cc46a'
  };

  function mulberry32(seed) {
    let a = seed >>> 0;
    return function () {
      a |= 0;
      a = (a + 0x6d2b79f5) | 0;
      let t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  /**
   * Pre-sample deterministic probability cloud points in normalized [-1, 1] space
   * for crisp 60fps rendering and razor-sharp nodal surfaces.
   */
  function buildCloudCache() {
    const cache = {};
    const targetCount = 2400;

    // 1s: |psi|^2 ~ exp(-2r)
    cache['1s'] = (function () {
      const rand = mulberry32(101);
      const pts = [];
      let guard = 0;
      while (pts.length < targetCount && guard < 120000) {
        guard++;
        const x = (rand() * 2 - 1);
        const z = (rand() * 2 - 1);
        const r = Math.hypot(x, z);
        if (r > 0.98) continue;
        const density = Math.exp(-3.4 * r);
        if (rand() < density) {
          pts.push({
            x: x,
            z: z,
            sign: 1,
            alpha: 0.25 + 0.65 * Math.pow(density, 0.45),
            size: 0.9 + rand() * 1.45,
            phase: rand() * Math.PI * 2
          });
        }
      }
      return pts;
    })();

    // 2p_z: |psi|^2 ~ r^2 * exp(-r) * cos^2(theta)
    cache['2pz'] = (function () {
      const rand = mulberry32(202);
      const pts = [];
      let guard = 0;
      // Peak of r^2 * exp(-r) occurs at r = 2 => value = 4 * exp(-2) ≈ 0.5413
      const peak = 4 * Math.exp(-2);
      while (pts.length < targetCount && guard < 180000) {
        guard++;
        const x = (rand() * 2 - 1);
        const z = (rand() * 2 - 1);
        const rNorm = Math.hypot(x, z);
        if (rNorm > 0.98 || rNorm < 0.015) continue;
        const r = rNorm * 7.2;
        const cosT = z / rNorm;
        const density = ((r * r * Math.exp(-r)) / peak) * (cosT * cosT);
        if (rand() < density) {
          pts.push({
            x: x,
            z: z,
            sign: z >= 0 ? 1 : -1,
            alpha: 0.24 + 0.72 * Math.pow(density, 0.42),
            size: 0.95 + rand() * 1.5,
            phase: rand() * Math.PI * 2
          });
        }
      }
      return pts;
    })();

    // 3d_z^2: |psi|^2 ~ r^4 * exp(-2r/3) * (3cos^2(theta) - 1)^2
    cache['3dz2'] = (function () {
      const rand = mulberry32(303);
      const pts = [];
      let guard = 0;
      // Peak of r^4 * exp(-2r/3) at r = 6 => 6^4 * exp(-4) ≈ 23.738
      // Max of (3cos^2 - 1)^2 is 4 at poles; at equator it is 1 (we slightly lift equator visibility for clear torus readability while keeping exact zero cones at 3cos^2 - 1 = 0)
      const radPeak = Math.pow(6, 4) * Math.exp(-4);
      while (pts.length < targetCount && guard < 260000) {
        guard++;
        const x = (rand() * 2 - 1);
        const z = (rand() * 2 - 1);
        const rNorm = Math.hypot(x, z);
        if (rNorm > 0.98 || rNorm < 0.03) continue;
        const r = rNorm * 14.2;
        const cosT = z / rNorm;
        const angRaw = 3 * cosT * cosT - 1;
        // Preserve exact zeros at 3cos^2(theta) - 1 = 0, boost negative equatorial torus gently for visual clarity
        const angWeight = angRaw >= 0 ? (angRaw * angRaw) / 4.0 : Math.min(1, (angRaw * angRaw) * 0.85);
        const radWeight = (Math.pow(r, 4) * Math.exp((-2 * r) / 3)) / radPeak;
        const density = radWeight * angWeight;
        if (rand() < density) {
          pts.push({
            x: x,
            z: z,
            sign: angRaw >= 0 ? 1 : -1,
            alpha: 0.24 + 0.72 * Math.pow(density, 0.4),
            size: 0.95 + rand() * 1.5,
            phase: rand() * Math.PI * 2
          });
        }
      }
      return pts;
    })();

    return cache;
  }

  const CLOUD_CACHE = buildCloudCache();

  function prefersReducedMotion() {
    return !!(global.matchMedia && global.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }

  /**
   * Mounts a complete interactive <v:figure> Orbital Visualizer into `hostEl`.
   * Returns `{ destroy(), syncState(nextState) }`.
   */
  function mount(hostEl, api, initialState, onChange) {
    const state = {
      orbital: (initialState && initialState.orbital) || '2pz',
      mode: (initialState && initialState.mode) || 'quantum', // 'quantum' | 'bohr'
      showNodes: initialState && typeof initialState.showNodes === 'boolean' ? initialState.showNodes : true
    };

    const orbitalsRes = api.getOrbitals();
    const orbitals = orbitalsRes.ok ? orbitalsRes.data : {};

    hostEl.innerHTML = '';
    const figure = document.createElement('figure');
    figure.className = 'orb-figure';

    // Top control header
    const head = document.createElement('div');
    head.className = 'orb-head';

    const titleWrap = document.createElement('div');
    titleWrap.className = 'orb-title-wrap';
    titleWrap.innerHTML =
      '<span class="orb-eyebrow">INTERACTIVE &lt;v:figure&gt;</span>' +
      '<strong class="orb-title">전자 오비탈 확률 구름 시뮬레이터</strong>';

    const modeSeg = document.createElement('div');
    modeSeg.className = 'orb-seg';
    modeSeg.setAttribute('role', 'group');
    modeSeg.setAttribute('aria-label', '모형 비교 전환');
    modeSeg.innerHTML =
      '<button type="button" class="orb-seg-btn" data-mode="quantum">양자 확률 구름 (실제)</button>' +
      '<button type="button" class="orb-seg-btn" data-mode="bohr">고전 보어 궤도 (오해)</button>';

    head.appendChild(titleWrap);
    head.appendChild(modeSeg);
    figure.appendChild(head);

    // Secondary control bar: orbital selector + node highlight toggle
    const controls = document.createElement('div');
    controls.className = 'orb-controls';

    const orbitalPills = document.createElement('div');
    orbitalPills.className = 'orb-pills';
    orbitalPills.setAttribute('role', 'group');
    orbitalPills.setAttribute('aria-label', '오비탈 선택');
    ['1s', '2pz', '3dz2'].forEach(function (key) {
      const spec = orbitals[key];
      if (!spec) return;
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'orb-pill';
      btn.dataset.orbital = key;
      btn.textContent = spec.label;
      orbitalPills.appendChild(btn);
    });

    const nodeToggle = document.createElement('button');
    nodeToggle.type = 'button';
    nodeToggle.className = 'orb-node-toggle';
    nodeToggle.innerHTML = '<span class="orb-node-dot"></span><span>마디면(Node) 강조</span>';

    controls.appendChild(orbitalPills);
    controls.appendChild(nodeToggle);
    figure.appendChild(controls);

    // Canvas stage
    const stageWrap = document.createElement('div');
    stageWrap.className = 'orb-stage-wrap';

    const canvasBox = document.createElement('div');
    canvasBox.className = 'orb-canvas-box';

    const canvas = document.createElement('canvas');
    canvas.className = 'orb-canvas';
    canvas.setAttribute('aria-label', '전자 오비탈 확률 밀도 시각화 캔버스');
    canvasBox.appendChild(canvas);

    // Top-left floating formula overlay
    const hudFormula = document.createElement('div');
    hudFormula.className = 'orb-hud-pill orb-hud-tl';
    canvasBox.appendChild(hudFormula);

    // Bottom-left phase legend
    const hudLegend = document.createElement('div');
    hudLegend.className = 'orb-hud-legend';
    canvasBox.appendChild(hudLegend);

    stageWrap.appendChild(canvasBox);

    // Right / Bottom telemetry sidecar
    const telemetry = document.createElement('div');
    telemetry.className = 'orb-telemetry';
    stageWrap.appendChild(telemetry);

    figure.appendChild(stageWrap);

    const caption = document.createElement('figcaption');
    caption.className = 'orb-caption';
    figure.appendChild(caption);

    hostEl.appendChild(figure);

    let ctx = canvas.getContext('2d');
    let cssW = 360;
    let cssH = 260;
    let rafId = 0;
    let destroyed = false;
    let startTime = performance.now();

    function updateUi() {
      const spec = orbitals[state.orbital] || orbitals['2pz'];
      modeSeg.querySelectorAll('.orb-seg-btn').forEach(function (btn) {
        const active = btn.dataset.mode === state.mode;
        btn.setAttribute('data-active', active ? 'true' : 'false');
        btn.setAttribute('aria-pressed', active ? 'true' : 'false');
      });

      orbitalPills.querySelectorAll('.orb-pill').forEach(function (btn) {
        const active = btn.dataset.orbital === state.orbital;
        btn.setAttribute('data-active', active ? 'true' : 'false');
        btn.setAttribute('aria-pressed', active ? 'true' : 'false');
      });

      nodeToggle.setAttribute('data-active', state.showNodes ? 'true' : 'false');
      nodeToggle.setAttribute('aria-pressed', state.showNodes ? 'true' : 'false');

      if (state.mode === 'quantum') {
        hudFormula.textContent = spec.formula;
        hudFormula.classList.remove('is-warn');
        hudLegend.innerHTML =
          '<span class="orb-leg-item"><i class="orb-dot is-pos"></i>+ 위상</span>' +
          (spec.totalNodes > 0
            ? '<span class="orb-leg-item"><i class="orb-dot is-neg"></i>− 위상</span>'
            : '') +
          (state.showNodes
            ? '<span class="orb-leg-item"><i class="orb-dot is-node"></i>마디면(|ψ|²=0)</span>'
            : '');
      } else {
        hudFormula.textContent = '고전 복사 붕괴: τ ≈ 1.6×10⁻¹¹ s';
        hudFormula.classList.add('is-warn');
        hudLegend.innerHTML =
          '<span class="orb-leg-item"><i class="orb-dot is-pos"></i>가정된 원형 궤도</span>' +
          '<span class="orb-leg-item"><i class="orb-dot is-warn"></i>라모어 나선 추락</span>';
      }

      telemetry.innerHTML =
        '<div class="orb-kv-row"><span class="orb-kv-k">양자수 (n, l, mₗ)</span><span class="orb-kv-v is-mono">(' +
        spec.n + ', ' + spec.l + ', ' + spec.m + ')</span></div>' +
        '<div class="orb-kv-row"><span class="orb-kv-k">모양 · 대칭</span><span class="orb-kv-v">' +
        spec.shapeName + '</span></div>' +
        '<div class="orb-kv-row"><span class="orb-kv-k">고유 에너지 Eₙ</span><span class="orb-kv-v is-mono is-blue">' +
        spec.energy + '</span></div>' +
        '<div class="orb-kv-row"><span class="orb-kv-k">총 마디 (n − 1)</span><span class="orb-kv-v is-mono is-amber">' +
        spec.totalNodes + '개 (각 ' + spec.angularNodes + ' · 지름 ' + spec.radialNodes + ')</span></div>' +
        '<div class="orb-node-note">' +
        (state.mode === 'bohr'
          ? '고전 보어 모형은 전자를 점 입자로 그려 2p 아령·3d 도넛 같은 방향성과 마디면을 설명하지 못합니다.'
          : spec.nodeSummary) +
        '</div>';

      caption.textContent =
        state.mode === 'bohr'
          ? '고전 보어 궤도(오해): 원운동하는 전하는 끊임없이 전자기파를 방출해 붉은 나선처럼 100억 분의 1초 만에 핵으로 추락해야 합니다.'
          : spec.caption;
    }

    function resizeCanvas() {
      const rect = canvasBox.getBoundingClientRect();
      if (!rect.width) return;
      cssW = Math.max(220, Math.round(rect.width));
      cssH = cssW < 340 ? 220 : 264;
      canvasBox.style.height = cssH + 'px';
      const dpr = Math.min(global.devicePixelRatio || 1, 2);
      canvas.width = Math.round(cssW * dpr);
      canvas.height = Math.round(cssH * dpr);
      canvas.style.width = cssW + 'px';
      canvas.style.height = cssH + 'px';
      ctx = canvas.getContext('2d');
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      drawFrame(performance.now());
    }

    function drawDotGrid(w, h) {
      ctx.fillStyle = COLORS.bg;
      ctx.fillRect(0, 0, w, h);

      // Subtle top atmospheric wash
      const wash = ctx.createRadialGradient(w * 0.5, h * 0.15, 10, w * 0.5, h * 0.5, Math.max(w, h) * 0.7);
      wash.addColorStop(0, 'rgba(91, 155, 240, 0.065)');
      wash.addColorStop(1, 'rgba(18, 20, 24, 0)');
      ctx.fillStyle = wash;
      ctx.fillRect(0, 0, w, h);

      ctx.fillStyle = COLORS.gridDot;
      const step = 18;
      for (let y = 9; y < h; y += step) {
        for (let x = 9; x < w; x += step) {
          ctx.fillRect(x, y, 1.2, 1.2);
        }
      }
    }

    function drawAxes(cx, cy, radius) {
      ctx.save();
      ctx.strokeStyle = COLORS.axis;
      ctx.lineWidth = 1;
      ctx.setLineDash([2, 4]);
      ctx.beginPath();
      ctx.moveTo(cx, cy - radius - 14);
      ctx.lineTo(cx, cy + radius + 14);
      ctx.moveTo(cx - radius - 18, cy);
      ctx.lineTo(cx + radius + 18, cy);
      ctx.stroke();
      ctx.setLineDash([]);

      ctx.fillStyle = COLORS.axisText;
      ctx.font = '600 10.5px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';
      ctx.textAlign = 'left';
      ctx.fillText('z', cx + 5, cy - radius - 4);
      ctx.fillText('x', cx + radius + 6, cy - 4);
      ctx.restore();
    }

    function drawNucleus(cx, cy) {
      const grad = ctx.createRadialGradient(cx, cy, 0.5, cx, cy, 11);
      grad.addColorStop(0, 'rgba(246, 217, 189, 0.95)');
      grad.addColorStop(0.45, 'rgba(224, 168, 74, 0.45)');
      grad.addColorStop(1, 'rgba(224, 168, 74, 0)');
      ctx.fillStyle = grad;
      ctx.beginPath();
      ctx.arc(cx, cy, 11, 0, Math.PI * 2);
      ctx.fill();

      ctx.fillStyle = COLORS.nucleusCore;
      ctx.beginPath();
      ctx.arc(cx, cy, 3.1, 0, Math.PI * 2);
      ctx.fill();
    }

    function drawQuantumCloud(cx, cy, radius, tSec) {
      const pts = CLOUD_CACHE[state.orbital] || CLOUD_CACHE['2pz'];
      const anim = !prefersReducedMotion();

      // Soft ambient lobe glows underneath the scatter cloud
      ctx.save();
      if (state.orbital === '1s') {
        const g = ctx.createRadialGradient(cx, cy, 2, cx, cy, radius * 0.85);
        g.addColorStop(0, 'rgba(91, 155, 240, 0.28)');
        g.addColorStop(0.55, 'rgba(91, 155, 240, 0.08)');
        g.addColorStop(1, 'rgba(91, 155, 240, 0)');
        ctx.fillStyle = g;
        ctx.beginPath();
        ctx.arc(cx, cy, radius * 0.85, 0, Math.PI * 2);
        ctx.fill();
      } else if (state.orbital === '2pz') {
        const lobeOff = radius * 0.36;
        const gTop = ctx.createRadialGradient(cx, cy - lobeOff, 2, cx, cy - lobeOff, radius * 0.48);
        gTop.addColorStop(0, 'rgba(91, 155, 240, 0.24)');
        gTop.addColorStop(1, 'rgba(91, 155, 240, 0)');
        ctx.fillStyle = gTop;
        ctx.beginPath();
        ctx.arc(cx, cy - lobeOff, radius * 0.48, 0, Math.PI * 2);
        ctx.fill();

        const gBot = ctx.createRadialGradient(cx, cy + lobeOff, 2, cx, cy + lobeOff, radius * 0.48);
        gBot.addColorStop(0, 'rgba(165, 123, 240, 0.24)');
        gBot.addColorStop(1, 'rgba(165, 123, 240, 0)');
        ctx.fillStyle = gBot;
        ctx.beginPath();
        ctx.arc(cx, cy + lobeOff, radius * 0.48, 0, Math.PI * 2);
        ctx.fill();
      } else if (state.orbital === '3dz2') {
        // Subtle 3D perspective equatorial donut ring contour behind scatter points
        ctx.strokeStyle = 'rgba(165, 123, 240, 0.30)';
        ctx.lineWidth = 1.25;
        ctx.beginPath();
        ctx.ellipse(cx, cy, radius * 0.56, radius * 0.16, 0, 0, Math.PI * 2);
        ctx.stroke();

        const gRing = ctx.createRadialGradient(cx, cy, radius * 0.28, cx, cy, radius * 0.72);
        gRing.addColorStop(0, 'rgba(165, 123, 240, 0)');
        gRing.addColorStop(0.5, 'rgba(165, 123, 240, 0.16)');
        gRing.addColorStop(1, 'rgba(165, 123, 240, 0)');
        ctx.fillStyle = gRing;
        ctx.save();
        ctx.translate(cx, cy);
        ctx.scale(1, 0.34);
        ctx.beginPath();
        ctx.arc(0, 0, radius * 0.72, 0, Math.PI * 2);
        ctx.fill();
        ctx.restore();
      }
      ctx.restore();

      // Scatter points
      for (let i = 0; i < pts.length; i++) {
        const p = pts[i];
        const rgb = p.sign > 0 ? COLORS.posRgb : COLORS.negRgb;
        const jitter = anim ? Math.sin(tSec * 1.6 + p.phase) * 0.008 : 0;
        const px = cx + (p.x + jitter) * radius;
        const py = cy - (p.z + jitter * 0.6) * radius;
        const pulse = anim ? 0.86 + 0.14 * Math.sin(tSec * 2.2 + p.phase) : 1;
        ctx.fillStyle = 'rgba(' + rgb[0] + ',' + rgb[1] + ',' + rgb[2] + ',' + (p.alpha * pulse).toFixed(3) + ')';
        ctx.beginPath();
        ctx.arc(px, py, p.size, 0, Math.PI * 2);
        ctx.fill();
      }

      // Nodal surface highlight overlay
      if (state.showNodes) {
        drawNodalOverlay(cx, cy, radius);
      }
    }

    function drawNodalOverlay(cx, cy, radius) {
      ctx.save();
      ctx.strokeStyle = COLORS.nodeAmber;
      ctx.fillStyle = COLORS.nodeAmber;
      ctx.font = '600 10.5px system-ui, -apple-system, "Segoe UI", "Noto Sans KR", sans-serif';

      if (state.orbital === '1s') {
        // Callout pill stating 0 nodes
        const text = '마디면 0개 · 전 공간 |ψ|² > 0';
        const tw = ctx.measureText(text).width + 14;
        const bx = cx - tw / 2;
        const by = cy + radius * 0.74;
        ctx.fillStyle = 'rgba(20, 22, 26, 0.82)';
        roundRect(ctx, bx, by, tw, 20, 999);
        ctx.fill();
        ctx.strokeStyle = 'rgba(224, 168, 74, 0.55)';
        ctx.lineWidth = 1;
        ctx.stroke();
        ctx.fillStyle = COLORS.nodeAmber;
        ctx.textAlign = 'center';
        ctx.fillText(text, cx, by + 13.5);
      } else if (state.orbital === '2pz') {
        // Perspective nodal ribbon on z = 0 plane
        ctx.fillStyle = COLORS.nodeAmberSoft;
        ctx.beginPath();
        ctx.ellipse(cx, cy, radius * 0.92, radius * 0.11, 0, 0, Math.PI * 2);
        ctx.fill();

        ctx.strokeStyle = COLORS.nodeAmber;
        ctx.lineWidth = 1.6;
        ctx.setLineDash([5, 4]);
        ctx.beginPath();
        ctx.moveTo(cx - radius * 0.98, cy);
        ctx.lineTo(cx + radius * 0.98, cy);
        ctx.stroke();
        ctx.setLineDash([]);

        // Label badge
        const lbl = '마디면 z = 0 (확률 0)';
        const tw = ctx.measureText(lbl).width + 12;
        const bx = Math.min(cssW - tw - 8, cx + radius * 0.16);
        const by = cy - 23;
        ctx.fillStyle = 'rgba(20, 22, 26, 0.86)';
        roundRect(ctx, bx, by, tw, 18, 6);
        ctx.fill();
        ctx.fillStyle = COLORS.nodeAmber;
        ctx.textAlign = 'left';
        ctx.fillText(lbl, bx + 6, by + 12.5);
      } else if (state.orbital === '3dz2') {
        // Two conical nodal surfaces at theta = 54.7356° from z-axis
        const coneAngle = Math.acos(Math.sqrt(1 / 3)); // 0.9553 rad = 54.7356 deg
        const dx = Math.sin(coneAngle) * radius * 0.98;
        const dz = Math.cos(coneAngle) * radius * 0.98;

        // Soft cone wash
        ctx.fillStyle = 'rgba(224, 168, 74, 0.08)';
        ctx.beginPath();
        ctx.moveTo(cx, cy);
        ctx.lineTo(cx + dx, cy - dz);
        ctx.lineTo(cx - dx, cy - dz);
        ctx.closePath();
        ctx.fill();

        ctx.beginPath();
        ctx.moveTo(cx, cy);
        ctx.lineTo(cx + dx, cy + dz);
        ctx.lineTo(cx - dx, cy + dz);
        ctx.closePath();
        ctx.fill();

        // Dashed cone generatrices
        ctx.strokeStyle = COLORS.nodeAmber;
        ctx.lineWidth = 1.5;
        ctx.setLineDash([5, 4]);
        ctx.beginPath();
        ctx.moveTo(cx - dx, cy - dz);
        ctx.lineTo(cx + dx, cy + dz);
        ctx.moveTo(cx + dx, cy - dz);
        ctx.lineTo(cx - dx, cy + dz);
        ctx.stroke();
        ctx.setLineDash([]);

        // Label
        const lbl = '원뿔 마디면 54.7°';
        const tw = ctx.measureText(lbl).width + 12;
        const bx = Math.min(cssW - tw - 8, cx + dx * 0.45);
        const by = cy - dz * 0.72 - 10;
        ctx.fillStyle = 'rgba(20, 22, 26, 0.86)';
        roundRect(ctx, bx, by, tw, 18, 6);
        ctx.fill();
        ctx.fillStyle = COLORS.nodeAmber;
        ctx.textAlign = 'left';
        ctx.fillText(lbl, bx + 6, by + 12.5);
      }
      ctx.restore();
    }

    function drawBohrModel(cx, cy, radius, tSec) {
      const spec = orbitals[state.orbital] || orbitals['2pz'];
      const anim = !prefersReducedMotion();
      const radii = [radius * 0.34, radius * 0.62, radius * 0.88];
      const activeIdx = Math.max(0, Math.min(2, spec.n - 1));

      ctx.save();
      // Draw circular planetary orbits n=1, 2, 3
      radii.forEach(function (r, idx) {
        const isCur = idx === activeIdx;
        ctx.strokeStyle = isCur ? COLORS.bohrActive : COLORS.bohrOrbit;
        ctx.lineWidth = isCur ? 1.6 : 1;
        ctx.setLineDash(isCur ? [] : [4, 4]);
        ctx.beginPath();
        ctx.arc(cx, cy, r, 0, Math.PI * 2);
        ctx.stroke();
        ctx.setLineDash([]);

        ctx.fillStyle = isCur ? COLORS.bohrActive : COLORS.axisText;
        ctx.font = '600 10px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';
        ctx.textAlign = 'left';
        ctx.fillText('n=' + (idx + 1), cx + r + 4, cy + 12);
      });

      // Draw classical Larmor radiation spiral collapse trajectory
      const activeR = radii[activeIdx];
      ctx.strokeStyle = 'rgba(240, 121, 126, 0.75)';
      ctx.lineWidth = 1.4;
      ctx.setLineDash([3, 3]);
      ctx.beginPath();
      const turns = 2.6;
      const steps = 140;
      for (let i = 0; i <= steps; i++) {
        const u = i / steps;
        const ang = u * turns * Math.PI * 2 - Math.PI * 0.25;
        const rr = activeR * (1 - u * 0.92);
        const sx = cx + Math.cos(ang) * rr;
        const sy = cy + Math.sin(ang) * rr;
        if (i === 0) ctx.moveTo(sx, sy);
        else ctx.lineTo(sx, sy);
      }
      ctx.stroke();
      ctx.setLineDash([]);

      // Orbiting classical dot + emitting photon wave arc
      const angle = anim ? tSec * 1.45 : -Math.PI * 0.25;
      const ex = cx + Math.cos(angle) * activeR;
      const ey = cy + Math.sin(angle) * activeR;

      // Emitted radiation wave rings from accelerating electron
      const wavePhase = anim ? (tSec * 1.3) % 1 : 0.45;
      ctx.strokeStyle = 'rgba(240, 121, 126, ' + (0.65 * (1 - wavePhase)).toFixed(2) + ')';
      ctx.lineWidth = 1.2;
      ctx.beginPath();
      ctx.arc(ex, ey, 6 + wavePhase * 22, 0, Math.PI * 2);
      ctx.stroke();

      // Electron bead
      ctx.fillStyle = COLORS.bohrActive;
      ctx.beginPath();
      ctx.arc(ex, ey, 4.5, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = '#e6e8ee';
      ctx.beginPath();
      ctx.arc(ex, ey, 1.8, 0, Math.PI * 2);
      ctx.fill();

      // Spiral warning callout
      const warnText = '가속 복사 → 10⁻¹¹ s 만에 핵 추락!';
      ctx.font = '600 10.5px system-ui, -apple-system, "Segoe UI", "Noto Sans KR", sans-serif';
      const tw = ctx.measureText(warnText).width + 14;
      const bx = cx - tw / 2;
      const by = cy + radius * 0.72;
      ctx.fillStyle = 'rgba(24, 18, 22, 0.88)';
      roundRect(ctx, bx, by, tw, 20, 999);
      ctx.fill();
      ctx.strokeStyle = 'rgba(240, 121, 126, 0.52)';
      ctx.lineWidth = 1;
      ctx.stroke();
      ctx.fillStyle = COLORS.spiralWarn;
      ctx.textAlign = 'center';
      ctx.fillText(warnText, cx, by + 13.5);
      ctx.restore();
    }

    function roundRect(c, x, y, w, h, r) {
      const rr = Math.min(r, w / 2, h / 2);
      c.beginPath();
      c.moveTo(x + rr, y);
      c.arcTo(x + w, y, x + w, y + h, rr);
      c.arcTo(x + w, y + h, x, y + h, rr);
      c.arcTo(x, y + h, x, y, rr);
      c.arcTo(x, y, x + w, y, rr);
      c.closePath();
    }

    function drawFrame(now) {
      if (destroyed) return;
      const tSec = (now - startTime) / 1000;
      const cx = cssW * 0.5;
      const cy = cssH * 0.5;
      const radius = Math.min(cssW, cssH) * 0.42;

      drawDotGrid(cssW, cssH);
      drawAxes(cx, cy, radius);

      if (state.mode === 'quantum') {
        drawQuantumCloud(cx, cy, radius, tSec);
      } else {
        drawBohrModel(cx, cy, radius, tSec);
      }

      drawNucleus(cx, cy);
    }

    function loop(now) {
      if (destroyed) return;
      drawFrame(now);
      if (!prefersReducedMotion()) {
        rafId = global.requestAnimationFrame(loop);
      }
    }

    // Event bindings
    modeSeg.addEventListener('click', function (e) {
      const btn = e.target.closest('.orb-seg-btn');
      if (!btn) return;
      state.mode = btn.dataset.mode;
      updateUi();
      drawFrame(performance.now());
      if (onChange) onChange(Object.assign({}, state));
    });

    orbitalPills.addEventListener('click', function (e) {
      const btn = e.target.closest('.orb-pill');
      if (!btn) return;
      state.orbital = btn.dataset.orbital;
      updateUi();
      drawFrame(performance.now());
      if (onChange) onChange(Object.assign({}, state));
    });

    nodeToggle.addEventListener('click', function () {
      state.showNodes = !state.showNodes;
      updateUi();
      drawFrame(performance.now());
      if (onChange) onChange(Object.assign({}, state));
    });

    const ro = new ResizeObserver(function () {
      resizeCanvas();
    });
    ro.observe(canvasBox);

    updateUi();
    resizeCanvas();
    if (!prefersReducedMotion()) {
      rafId = global.requestAnimationFrame(loop);
    }

    return {
      syncState: function (next) {
        if (!next) return;
        if (next.orbital) state.orbital = next.orbital;
        if (next.mode) state.mode = next.mode;
        if (typeof next.showNodes === 'boolean') state.showNodes = next.showNodes;
        updateUi();
        drawFrame(performance.now());
      },
      destroy: function () {
        destroyed = true;
        if (rafId) global.cancelAnimationFrame(rafId);
        ro.disconnect();
      }
    };
  }

  global.WsOrbitalVisualizer = { mount: mount };
})(window);
