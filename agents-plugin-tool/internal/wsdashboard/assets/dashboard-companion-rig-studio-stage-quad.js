(function (C) {
  "use strict";
  // Camera lifetime and pane input share one controller; the stage owns the
  // renderer, scene and selection. The single camera is never edited in quad.
  function createController(opts) {
    const { THREE, OrbitControls, camera, orbit, canvas, viewportEl } = opts;
    const single = { id: "single", camera, orbit, element: canvas, active: false, damping: false, ease: null };
    let panes = [], enabled = false, width = 640, height = 480;
    let active = single, lock = null, preset = "reset", suppress = false;
    let layer = null, savedPreset = "reset";
    const doc = canvas.ownerDocument || document;
    const tuple = v => [v.x, v.y, v.z];
    const valid = a => Array.isArray(a) && a.length === 3 && a.every(Number.isFinite);
    function change(source) {
      preset = "custom";
      opts.onCameraChange?.(state(), source);
    }
    function wire(p) {
      const o = p.orbit;
      o.enableDamping = true; o.dampingFactor = .09;
      o.minDistance = .45; o.maxDistance = 25;
      o.addEventListener("start", () => {
        if (suppress) return;
        p.ease = null; p.active = true; p.damping = false;
        change("orbit"); opts.requestRender();
      });
      o.addEventListener("end", () => {
        if (suppress) return;
        p.active = false; p.damping = !p.ease && o.enableDamping;
        opts.requestRender();
      });
      o.addEventListener("change", () => {
        if (suppress || opts.isInLoop()) return;
        p.ease = null; p.damping = o.enableDamping;
        opts.requestRender();
      });
    }
    wire(single);
    function flush(p, position, target) {
      suppress = true;
      const damping = p.orbit.enableDamping;
      p.orbit.enableDamping = false;
      try {
        p.orbit.update();
        if (position) p.camera.position.set(...position);
        if (target) p.orbit.target.set(...target);
        if (position || target) p.orbit.update();
      } finally { p.orbit.enableDamping = damping; suppress = false; }
    }
    function bind(p) {
      if (active === p) return;
      active = p;
      for (const other of panes) {
        const on = other === p;
        other.element.setAttribute("aria-current", String(on));
        other.element.setAttribute("aria-label", other.label + (on ? " · " + other.activeLabel : ""));
      }
      opts.gizmos.setViewport(p.camera, p.element);
      opts.requestRender();
    }
    function find(event) {
      return panes.find(p => p.element === event.target || p.element.contains(event.target));
    }
    // Registered before gizmo capture guards and controls. Their first NDC read
    // must already see the new pane, even on a click without a preceding hover.
    function down(event) {
      if (!enabled || lock !== null) return;
      const p = find(event);
      if (!p) return;
      bind(p); lock = event.pointerId;
      p.element.setPointerCapture(event.pointerId);
    }
    function end(event) {
      if (event.pointerId !== lock) return;
      lock = null;
    }
    function hover(event) {
      if (!enabled || lock !== null) return;
      const p = find(event);
      if (p) bind(p);
    }
    function wheel(event) {
      if (enabled) {
        const p = find(event);
        if (p && lock === null) bind(p);
        (p || active).ease = null;
      } else single.ease = null;
    }
    doc.addEventListener("pointerdown", down, true);
    doc.addEventListener("pointermove", hover, true);
    doc.addEventListener("wheel", wheel, { capture: true, passive: true });
    doc.addEventListener("pointerup", end);
    doc.addEventListener("pointercancel", end);
    function makePanes() {
      const labels = doc.getElementById("btnQuadView")?.dataset || {};
      layer = doc.createElement("div");
      layer.className = "rs-quad-layer"; layer.hidden = true;
      viewportEl.appendChild(layer);
      panes = ["top", "perspective", "front", "right"].map((id, i) => {
        const element = doc.createElement("div");
        element.className = "rs-quad-pane"; element.dataset.quadPane = id;
        element.setAttribute("role", "region");
        const label = labels["label" + id[0].toUpperCase() + id.slice(1)] || id;
        const title = doc.createElement("span");
        title.className = "rs-quad-label"; title.textContent = label;
        element.appendChild(title); layer.appendChild(element);
        const c = id === "perspective" ? camera.clone() : new THREE.OrthographicCamera(-1, 1, 1, -1, .05, 60);
        if (id === "top") c.up.set(0, 0, -1);
        const o = new OrbitControls(c, element);
        o.enabled = false; o.enableRotate = id === "perspective";
        o.minZoom = .05; o.maxZoom = 100;
        const p = { id, camera: c, orbit: o, element, label, activeLabel: labels.labelActive || "",
          index: i, span: 1, active: false, damping: false, ease: null, svg: null, overlay: null };
        if (opts.overlaySvg) {
          const svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
          svg.style.overflow = "hidden";
          opts.overlaySvg.appendChild(svg);
          p.svg = svg; p.overlay = C.rigStudioPip.createTetherOverlay(svg);
        }
        wire(p);
        return p;
      });
    }
    function resize(w, h) {
      width = w; height = h;
      const left = Math.floor(w / 2), top = Math.floor(h / 2);
      for (const p of panes) {
        const x = p.index % 2 ? left : 0, y = p.index > 1 ? top : 0;
        const pw = p.index % 2 ? w - left : left, ph = p.index > 1 ? h - top : top;
        p.rect = { x, y, w: pw, h: ph };
        Object.assign(p.element.style, { left: x + "px", top: y + "px", width: pw + "px", height: ph + "px" });
        if (p.camera.isPerspectiveCamera) p.camera.aspect = pw / ph;
        else {
          p.camera.top = p.span / 2; p.camera.bottom = -p.span / 2;
          p.camera.left = -p.span * pw / ph / 2; p.camera.right = -p.camera.left;
        }
        p.camera.updateProjectionMatrix();
        if (p.svg) {
          for (const [key, value] of Object.entries({ x, y, width: pw, height: ph })) p.svg.setAttribute(key, value);
        }
      }
    }
    function pose(p, target, distance) {
      const direction = p.id === "top" ? [0, 1, 0] : p.id === "right" ? [1, 0, 0] : [0, 0, 1];
      p.camera.up.set(0, p.id === "top" ? 0 : 1, p.id === "top" ? -1 : 0);
      const position = target.map((v, i) => v + direction[i] * distance);
      flush(p, position, target);
      p.active = p.damping = false; p.ease = null;
    }
    function setEnabled(on) {
      if (enabled === !!on || lock !== null || opts.gizmos.isDragging()) return enabled;
      if (on) {
        if (!layer) makePanes();
        savedPreset = preset;
        const position = tuple(camera.position), target = tuple(orbit.target);
        flush(single, position, target);
        single.active = single.damping = false; single.ease = null;
        orbit.enabled = false;
        const distance = camera.position.distanceTo(orbit.target);
        for (const p of panes) {
          p.orbit.enabled = true;
          p.camera.zoom = 1;
          p.span = 2 * distance * Math.tan(camera.fov * Math.PI / 360);
          if (p.id === "perspective") {
            p.camera.copy(camera);
            flush(p, position, target);
          } else pose(p, target, distance);
          if (p.svg) p.svg.style.display = "";
        }
        enabled = true; layer.hidden = false;
        resize(width, height);
        bind(panes[1]);
      } else {
        for (const p of panes) {
          p.orbit.enabled = false; p.active = p.damping = false; p.ease = null;
          if (p.svg) p.svg.style.display = "none";
        }
        enabled = false; layer.hidden = true; orbit.enabled = true;
        preset = savedPreset;
        bind(single);
      }
      opts.requestRender();
      return enabled;
    }
    function state() {
      const p = enabled ? panes[1] : single;
      const rounded = v => tuple(v).map(n => Number(n.toFixed(4)));
      return { preset, position: rounded(p.camera.position), target: rounded(p.orbit.target) };
    }
    function view(view) {
      if (!view || !valid(view.position) || !valid(view.target)) return;
      preset = view.preset || "custom";
      const targets = enabled ? panes : [single];
      for (const p of targets) {
        p.ease = null; p.active = p.damping = false;
        if (p.id === "single" || p.id === "perspective") {
          p.camera.fov = 26; p.camera.zoom = 1;
          flush(p, view.position, view.target);
          p.camera.updateProjectionMatrix();
        } else {
          const distance = new THREE.Vector3().fromArray(view.position).distanceTo(new THREE.Vector3().fromArray(view.target));
          const size = view.region, center = valid(view.regionCenter) ? view.regionCenter : view.target;
          const aspect = p.rect.w / p.rect.h;
          const axes = p.id === "top" ? [0, 2] : p.id === "right" ? [2, 1] : [0, 1];
          // The shared target may sit off the region center (toolbar reserve):
          // widen each axis so the whole region stays inside the frustum.
          const extent = i => size[i] + 2 * Math.abs(center[i] - view.target[i]);
          p.span = size ? Math.max(extent(axes[1]), extent(axes[0]) / aspect, .05) * 1.18
            : 2 * distance * Math.tan(26 * Math.PI / 360);
          p.camera.zoom = 1; pose(p, view.target, distance);
        }
      }
      resize(width, height); opts.requestRender();
    }
    function reset(replaceSaved = false) {
      const f = opts.getFraming();
      function resetOne(p, h) {
        const guideHeight = Math.round(280 / (240 / 280) * Math.min(1.26, Math.max(.68, (h - 152) / (360 / (240 / 280)))));
        const dist = Math.max(.5, f.cameraZ - f.headZ) * Math.max(1.15, Math.min(1.85, h / Math.max(180, guideHeight)));
        const target = [f.centerX, f.targetY - f.bustSpan * .12, f.headZ];
        p.ease = null; p.active = p.damping = false;
        if (p.id === "single" || p.id === "perspective") {
          p.camera.fov = f.fov ?? 26; p.camera.zoom = 1;
          flush(p, [target[0], target[1], f.headZ + dist], target);
        } else {
          p.span = 2 * dist * Math.tan((f.fov ?? 26) * Math.PI / 360);
          p.camera.zoom = 1; pose(p, target, dist);
        }
        p.camera.updateProjectionMatrix();
      }
      preset = "reset";
      if (enabled && replaceSaved) savedPreset = "reset";
      if (!enabled || replaceSaved) resetOne(single, height);
      if (enabled) for (const p of panes) resetOne(p, p.rect.h);
      resize(width, height); opts.requestRender();
    }
    function pivot(pt, source) {
      const a = Array.isArray(pt) ? pt : pt && [pt.x, pt.y, pt.z];
      if (!valid(a)) return;
      const targets = enabled ? source === "focus" ? panes : [active] : [single];
      for (const p of targets) {
        const sp = tuple(p.camera.position), st = tuple(p.orbit.target);
        flush(p, sp, st); p.active = p.damping = false;
        p.ease = { sp, st, target: a.slice(), start: performance.now() };
      }
      change(source || "pivot"); opts.requestRender();
    }
    function tick(now) {
      for (const p of enabled ? panes : [single]) {
        if (p.ease) {
          const e = p.ease;
          if (now < e.start) e.start = now;
          const u = Math.max(0, Math.min(1, (now - e.start) / 165)), t = 1 - Math.pow(1 - u, 3);
          flush(p, e.sp.map((v, i) => v + (e.target[i] - e.st[i]) * t),
            e.st.map((v, i) => v + (e.target[i] - v) * t));
          if (u >= 1) {
            flush(p, e.sp.map((v, i) => v + e.target[i] - e.st[i]), e.target);
            p.ease = null;
          }
        }
        if (p.active || p.damping) {
          const before = tuple(p.camera.position).concat(tuple(p.orbit.target), p.camera.zoom);
          p.orbit.update();
          const after = tuple(p.camera.position).concat(tuple(p.orbit.target), p.camera.zoom);
          if (!p.active && after.reduce((s, v, i) => s + (v - before[i]) ** 2, 0) < 1e-8) p.damping = false;
        }
      }
    }
    function render(renderer, scene) {
      renderer.setScissorTest(enabled);
      if (enabled) {
        for (const p of panes) {
          const r = p.rect;
          renderer.setViewport(r.x, height - r.y - r.h, r.w, r.h);
          renderer.setScissor(r.x, height - r.y - r.h, r.w, r.h);
          opts.gizmos.setRenderCamera(p.camera);
          renderer.render(scene, p.camera);
        }
        opts.gizmos.setRenderCamera(active.camera);
      } else {
        renderer.setViewport(0, 0, width, height);
        renderer.setScissor(0, 0, width, height);
        renderer.render(scene, camera);
      }
    }
    return {
      resize, tick, render, reset, view, pivot, state, setEnabled,
      enabled: () => enabled,
      orbit: () => active.orbit,
      perspective: () => enabled ? panes[1] : single,
      busy: () => (enabled ? panes : [single]).some(p => p.active || p.damping || p.ease),
      drawOverlay(theme, scratch, tethers) {
        if (enabled) for (const p of panes) p.overlay?.(p.rect.w, p.rect.h, theme, p.camera, scratch, tethers);
      },
      debug() {
        return { enabled, active: active.id, locked: lock !== null, panes: panes.map(p => ({
          id: p.id, rect: p.rect, position: tuple(p.camera.position), target: tuple(p.orbit.target),
          up: tuple(p.camera.up), zoom: p.camera.zoom, span: p.span,
          orthographic: !!p.camera.isOrthographicCamera, rotate: p.orbit.enableRotate
        })) };
      },
      dispose() {
        doc.removeEventListener("pointerdown", down, true);
        doc.removeEventListener("pointermove", hover, true);
        doc.removeEventListener("wheel", wheel, true);
        doc.removeEventListener("pointerup", end); doc.removeEventListener("pointercancel", end);
        for (const p of panes) { p.orbit.dispose(); p.svg?.remove(); }
        layer?.remove();
      }
    };
  }
  Object.assign(C, { rigStudioQuad: { createController } });
})(window.WsCompanion);
