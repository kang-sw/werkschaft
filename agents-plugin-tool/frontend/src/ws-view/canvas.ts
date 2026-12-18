import { applyCameraTransform, cameraTransform, settleCamera } from "./camera-render.ts";
import type { CanvasBuildDeps, MermaidBlockSpec, MermaidConfig, ViewNodeSpec, ViewBeatSpec } from "./types.ts";
import { buildMermaidConfig, enqueueMermaid, getSharedMermaid, isDarkTheme, nextMermaidSeq, resolvePalette, viewT } from "./i18n-theme.ts";
import { declaredFlowIds, diagramType, findNodeHost, isFlowDiagram, parseEdgeEndpoints, prepareMermaidSource } from "./mermaid-helpers.ts";
import { isChipEvent, toneClass } from "./sanitize.ts";
import { isZoomOverlayOpen, openZoomPreview } from "./zoom.ts";

interface NodeBox { x: number; y: number; w: number; h: number }
interface TileEntry { spec: ViewNodeSpec; itemEl: HTMLDivElement; tileEl: HTMLDivElement; detailEl: HTMLDivElement | null; hostG: Element | null }
interface NativeShape { el: SVGElement; fillable: boolean; values: string[]; priority: string[] }
interface NativeTarget { el: Element; active: boolean; shapes: NativeShape[] }
interface Edge { path: Element; from: string; to: string }
interface BeatItem { spec: ViewBeatSpec; el: HTMLElement; dot: HTMLButtonElement }

export function buildInteractiveCanvas(spec: MermaidBlockSpec, deps: CanvasBuildDeps): HTMLElement {
  const { doc, global, state, cleanups, popovers, mermaidControllers, termController, compileHtmlFragment, hydrateViewMath } = deps;
  var type = diagramType(spec.source), flow = isFlowDiagram(spec.source);
  var declared = declaredFlowIds(spec.source), nativeTargets: Record<string, NativeTarget> = Object.create(null), warnedIds = new Set<string>();
  var targetIds = Array.from(new Set(spec.nodes.map(function (n) { return n.id; }).concat(...spec.scenes.map(function (x) { return x.focus; }), ...spec.beats.map(function (x) { return x.focus; }))));
  var hasBeats = spec.beats.length > 0;
  var hasDetailNodes = spec.nodes.some(function (n) { return !!n.detailHtml; });
  var useDetailPanel = !flow && !hasBeats && hasDetailNodes;
  var canvasH = parseInt(spec.attrs.height || "", 10);
  var autoHeight = !(canvasH > 0);
  if (autoHeight) canvasH = hasBeats ? 440 : 360;
  var reducedMotion = !!(global.matchMedia && global.matchMedia("(prefers-reduced-motion: reduce)").matches);

  var shell = doc.createElement("div");
  shell.className = "wsv-canvas-shell";
  shell.setAttribute("tabindex", "0");
  shell.setAttribute("role", "region");
  shell.setAttribute("aria-label", spec.attrs.title || "인터랙티브 2D 다이어그램");
  if (hasBeats) shell.classList.add("wsv-has-beats");
  else if (useDetailPanel) shell.classList.add("wsv-has-detail");
  shell.style.setProperty("--wsv-canvas-h", canvasH + "px");

  function focusShell() {
    try { shell.focus({ preventScroll: true }); } catch (e) { /* noop */ }
  }

  var main = doc.createElement("div");
  main.className = "wsv-canvas-main";
  shell.appendChild(main);

  // Top-left floating frosted Scene Lens Bar
  var sceneBar = doc.createElement("div");
  sceneBar.className = "wsv-scene-bar";
  main.appendChild(sceneBar);

  // The host opens a fresh live document for fullscreen; the local static
  // preview remains the fallback for standalone documents and older hosts.
  function camButton(act: string, extraClass: string, text: string, title: string, ariaLabel: string) {
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = extraClass ? ("wsv-cam-btn " + extraClass) : "wsv-cam-btn";
    btn.setAttribute("data-cam", act);
    btn.textContent = text;
    btn.title = title;
    if (ariaLabel) btn.setAttribute("aria-label", ariaLabel);
    return btn;
  }
  var camBar = doc.createElement("div");
  camBar.className = "wsv-cam-bar";
  var resetTitle = viewT("js.wb.view.cam.reset_title");
  var resetBtn = camButton("reset", "", viewT("js.wb.view.cam.reset"), resetTitle, resetTitle);
  resetBtn.hidden = true;
  var zoomOutLabel = viewT("js.wb.view.cam.zoomout");
  var fitTitle = viewT("js.wb.view.cam.fit_title");
  var zoomInLabel = viewT("js.wb.view.cam.zoomin");
  var fullscreenTitle = viewT("js.wb.view.cam.fullscreen");
  camBar.appendChild(resetBtn);
  camBar.appendChild(camButton("out", "wsv-focus-control", "−", zoomOutLabel, zoomOutLabel));
  camBar.appendChild(camButton("fit", "wsv-focus-control", viewT("js.wb.view.cam.fit"), fitTitle, fitTitle));
  camBar.appendChild(camButton("in", "wsv-focus-control", "+", zoomInLabel, zoomInLabel));
  camBar.appendChild(camButton("zoom", "", "⤢ " + viewT("js.wb.view.cam.expand"), fullscreenTitle, fullscreenTitle));
  main.appendChild(camBar);

  // Plane 0 viewport and transform world.
  var viewport = doc.createElement("div");
  viewport.className = "wsv-cam-viewport";
  var world = doc.createElement("div");
  world.className = "wsv-cam-world";
  // Drop transition layer eligibility at rest, including native non-flow SVGs.
  world.addEventListener("transitionend", (event) => settleCamera(world, event.target, event.propertyName));
  world.addEventListener("transitioncancel", (event) => settleCamera(world, event.target, event.propertyName));
  var svgHost = doc.createElement("div");
  svgHost.className = "wsv-mmd-svg";
  var slotLayer = doc.createElement("div");
  slotLayer.className = "wsv-slot-layer";
  world.appendChild(svgHost);
  world.appendChild(slotLayer);
  viewport.appendChild(world);
  main.appendChild(viewport);

  // Conditional Bottom-Right Frosted-Glass Minimap (visible ONLY when diagram overflows viewport)
  var minimapEl = doc.createElement("div");
  minimapEl.className = "wsv-minimap";
  minimapEl.hidden = true;
  minimapEl.setAttribute("role", "region");
  minimapEl.setAttribute("aria-label", "다이어그램 미니맵 (클릭/드래그하여 이동)");
  main.appendChild(minimapEl);

  // Plane 2 Floating Frosted-Glass Detail Popover (narrow mode; non-flowchart native diagrams only)
  var glassPop: HTMLDivElement | null = null;
  if (useDetailPanel) {
    glassPop = doc.createElement("div");
    glassPop.className = "wsv-glass-popover";
    glassPop.hidden = true;
    glassPop.addEventListener("click", function (ev) { ev.stopPropagation(); });
    main.appendChild(glassPop);
  }

  // Wide mode Docked Detail Side Sheet (non-flowchart native diagrams only)
  var sideSheet: HTMLElement | null = null;
  if (useDetailPanel) {
    sideSheet = doc.createElement("aside");
    sideSheet.className = "wsv-side-sheet";
    shell.appendChild(sideSheet);
  }

  // Offscreen real-DOM measurement host mounted inside shell so it stays laid out in fullscreen (.wsv-focused).
  var measureHost: HTMLDivElement | null = null;
  if (flow) {
    measureHost = doc.createElement("div");
    measureHost.className = "wsv-measure-host";
    measureHost.setAttribute("aria-hidden", "true");
    shell.appendChild(measureHost);
  }

  // ---- 100%-Scale / Fit Overview 2D Camera & Conditional Minimap State ----
  var cam = { tx: 0, ty: 0, k: 1 };
  var camMode = "100"; // "100" (crisp 1:1) | "fit" (overview) | "zoom" (focused scale)
  var worldSize = { w: 600, h: 240 };
  var nodeBoxMap: Record<string, NodeBox> = {}; // id -> { x, y, w, h } in world coordinates
  var tileMap: Record<string, TileEntry> = {};    // id -> { spec, itemEl, tileEl, hostG }
  var edges: Edge[] = [];      // [{ path, from, to }]
  var hoveredNodeId = "";
  var manuallyPanned = false;
  var overflows = false;
  var mmVpRect: SVGRectElement | null = null;
  var mmNodeRects: Record<string, SVGRectElement> = {};

  // Canvas interaction state
  var activeSceneIdx = spec.scenes.length ? 0 : -1;
  var activeNodeId = (!hasBeats && spec.attrs.active) ? spec.attrs.active : "";
  var activeBeatIdx = hasBeats ? 0 : -1;
  var focusedMode = false;

  // Stable diagram and target identities are independent of the fullscreen
  // viewer's positional snapshot. Only explicit gestures publish choices.
  const diagramKey = spec.attrs.key || spec.attrs.id || spec.attrs.title || "";
  const sceneKeys = spec.scenes.map(scene => scene.label);
  const beatKeys = spec.beats.map(beat => beat.title || JSON.stringify(beat.focus));
  let restoredNode = false;
  const choose = deps.continuity?.diagram(diagramKey, type, (control, value) => {
    if (control === "node") {
      if (hasBeats || (value && (!targetIds.includes(value) ||
          (flow && (!declared.has(value) || !Object.hasOwn(tileMap, value))) ||
          (hasValidRender && !Object.hasOwn(nodeBoxMap, value))))) return false;
      activeNodeId = value;
      restoredNode = !!value && !hasValidRender;
    } else {
      const keys = control === "scene" ? sceneKeys : beatKeys;
      const index = keys.indexOf(value);
      if (index < 0 || keys.lastIndexOf(value) !== index) return false;
      const ids = control === "scene" ? spec.scenes[index]!.focus : spec.beats[index]!.focus;
      if (ids.some(id => (flow && !declared.has(id)) || (hasValidRender && !Object.hasOwn(nodeBoxMap, id)))) return false;
      if (control === "scene") activeSceneIdx = index;
      else activeBeatIdx = index;
    }
    refreshFocusState(false);
    return true;
  });
  function selectNode(id: string, moveCamera: boolean) {
    activeNodeId = id;
    restoredNode = false;
    choose?.("node", id);
    refreshFocusState(moveCamera);
  }

  function computePadding() {
    var topPad = spec.scenes.length ? 54 : 38;
    // Reserve bottom space for unified bottom-center < [Fit/100%] > dock
    var botPad = 56;
    return { x: 24, top: topPad, bottom: botPad };
  }

  function clampPan(tx: number, ty: number) {
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    var pad = computePadding();
    var availW = vw - pad.x * 2;
    var availH = vh - pad.top - pad.bottom;

    var cx, cy;
    if (worldSize.w <= availW) {
      cx = (vw - worldSize.w) / 2;
    } else {
      var minTx = vw - pad.x - worldSize.w;
      var maxTx = pad.x;
      cx = Math.max(minTx, Math.min(maxTx, tx));
    }

    if (worldSize.h <= availH) {
      var narrowGlassOpen = useDetailPanel && !!activeNodeId && shell.clientWidth < 860;
      if (narrowGlassOpen) {
        cy = Math.max(pad.top - 56, Math.min(pad.top + availH - worldSize.h, ty));
      } else {
        cy = pad.top + (availH - worldSize.h) / 2;
      }
    } else {
      var minTy = vh - pad.bottom - worldSize.h;
      var maxTy = pad.top;
      cy = Math.max(minTy, Math.min(maxTy, ty));
    }
    return { tx: cx, ty: cy };
  }

  function updateMinimapViewport() {
    if (!mmVpRect || minimapEl.hidden) return;
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    var k = camMode === "100" ? 1 : cam.k;
    // The minimap is in world coordinates; camera offsets and viewport
    // extents are in screen pixels until divided by the current scale.
    var vx = Math.max(0, Math.min(worldSize.w, -cam.tx / k));
    var vy = Math.max(0, Math.min(worldSize.h, -cam.ty / k));
    var right = Math.max(vx, Math.min(worldSize.w, (vw - cam.tx) / k));
    var bottom = Math.max(vy, Math.min(worldSize.h, (vh - cam.ty) / k));
    mmVpRect.setAttribute("x", vx.toFixed(1));
    mmVpRect.setAttribute("y", vy.toFixed(1));
    mmVpRect.setAttribute("width", (right - vx).toFixed(1));
    mmVpRect.setAttribute("height", (bottom - vy).toFixed(1));
  }

  function rebuildMinimap() {
    const SVG_NS = "http://www.w3.org/2000/svg";
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    var pad = computePadding();
    var k = camMode === "100" ? 1 : cam.k;
    overflows = camMode !== "fit" && (
      (worldSize.w * k > vw - pad.x * 2 + 4) ||
      (worldSize.h * k > vh - pad.top - pad.bottom + 4)
    );
    viewport.classList.toggle("wsv-pannable", overflows);
    minimapEl.hidden = !overflows;
    if (!overflows) {
      manuallyPanned = false;
      resetBtn.hidden = true;
      return;
    }

    var svg = doc.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", "-10 -10 " + (worldSize.w + 20) + " " + (worldSize.h + 20));
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");

    edges.forEach(function (e) {
      var a = nodeBoxMap[e.from], b = nodeBoxMap[e.to];
      if (!a || !b) return;
      var line = doc.createElementNS(SVG_NS, "line");
      line.setAttribute("class", "wsv-mm-edge");
      line.setAttribute("x1", (a.x + a.w / 2).toFixed(1));
      line.setAttribute("y1", (a.y + a.h / 2).toFixed(1));
      line.setAttribute("x2", (b.x + b.w / 2).toFixed(1));
      line.setAttribute("y2", (b.y + b.h / 2).toFixed(1));
      svg.appendChild(line);
    });

    mmNodeRects = {};
    Object.keys(nodeBoxMap).forEach(function (id) {
      var b = nodeBoxMap[id]!;
      var r = doc.createElementNS(SVG_NS, "rect");
      r.setAttribute("class", "wsv-mm-node");
      r.setAttribute("x", b.x.toFixed(1));
      r.setAttribute("y", b.y.toFixed(1));
      r.setAttribute("width", b.w.toFixed(1));
      r.setAttribute("height", b.h.toFixed(1));
      svg.appendChild(r);
      mmNodeRects[id] = r;
    });

    mmVpRect = doc.createElementNS(SVG_NS, "rect");
    mmVpRect.setAttribute("class", "wsv-mm-vp");
    svg.appendChild(mmVpRect);

    minimapEl.innerHTML = "";
    minimapEl.appendChild(svg);
    syncMinimapActiveNodes();
    updateMinimapViewport();
  }

  function syncMinimapActiveNodes() {
    var focused = getFocusedIds();
    Object.keys(mmNodeRects).forEach(function (id) {
      mmNodeRects[id]!.classList.toggle("wsv-mm-active", focused.indexOf(id) !== -1);
    });
  }

  function applyCam(animate: boolean) {
    if (camMode === "zoom") {
      var pad = computePadding(), vw = viewport.clientWidth, vh = viewport.clientHeight;
      var zw = worldSize.w * cam.k, zh = worldSize.h * cam.k;
      cam.tx = zw <= vw - pad.x * 2 ? (vw - zw) / 2 : Math.max(vw - pad.x - zw, Math.min(pad.x, cam.tx));
      cam.ty = zh <= vh - pad.top - pad.bottom ? pad.top + (vh - pad.top - pad.bottom - zh) / 2 : Math.max(vh - pad.bottom - zh, Math.min(pad.top, cam.ty));
    }
    if (camMode === "100") {
      var clamped = clampPan(cam.tx, cam.ty);
      cam.tx = clamped.tx;
      cam.ty = clamped.ty;
      cam.k = 1;
      applyCameraTransform(world, cameraTransform(cam.tx, cam.ty, 1, global.devicePixelRatio || 1), !!(animate && !reducedMotion));
      resetBtn.hidden = !(overflows && manuallyPanned);
    } else {
      applyCameraTransform(world, cameraTransform(cam.tx, cam.ty, cam.k, global.devicePixelRatio || 1), !!(animate && !reducedMotion));
      resetBtn.hidden = true;
    }
    updateMinimapViewport();
    if (useDetailPanel && activeNodeId) positionGlassPopover();
  }

  function applyFitOverview(animate: boolean) {
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    if (vw < 40 || vh < 40 || worldSize.w < 10 || worldSize.h < 10) return;
    var pad = computePadding();
    var availW = Math.max(80, vw - pad.x * 2);
    var availH = Math.max(80, vh - pad.top - pad.bottom);
    var k = Math.min(1, Math.max(0.14, Math.min(availW / worldSize.w, availH / worldSize.h)));
    cam.k = k;
    cam.tx = (vw - worldSize.w * k) / 2;
    var narrowGlassOpen = useDetailPanel && !!activeNodeId && shell.clientWidth < 860;
    if (narrowGlassOpen) {
      cam.ty = pad.top + 8;
    } else {
      cam.ty = pad.top + (availH - worldSize.h * k) / 2;
    }
    manuallyPanned = false;
    applyCam(animate);
  }

  function fitAll(animate: boolean) {
    if (camMode === "zoom") { applyCam(animate); return; }
    if (camMode === "fit") {
      applyFitOverview(animate);
      return;
    }
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    if (vw < 40 || vh < 40) return;
    var pad = computePadding();
    manuallyPanned = false;
    cam.tx = (worldSize.w <= vw - pad.x * 2) ? (vw - worldSize.w) / 2 : pad.x;
    cam.ty = pad.top + Math.max(0, (vh - pad.top - pad.bottom - worldSize.h) / 2);
    applyCam(animate);
  }

  function focusCameraOn(ids: string[], animate: boolean) {
    if (camMode === "zoom") { applyCam(animate); return; }
    if (camMode === "fit") {
      // Keep bird's-eye overview calm and steady when stepping in Fit mode
      applyFitOverview(animate);
      return;
    }
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    if (vw < 40 || vh < 40) return;
    if (!ids || !ids.length) { fitAll(animate); return; }
    var minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity, found = 0;
    ids.forEach(function (id) {
      var b = nodeBoxMap[id];
      if (!b) return;
      found++;
      if (b.x < minX) minX = b.x;
      if (b.y < minY) minY = b.y;
      if (b.x + b.w > maxX) maxX = b.x + b.w;
      if (b.y + b.h > maxY) maxY = b.y + b.h;
    });
    if (!found) { fitAll(animate); return; }
    var pad = computePadding();
    var cx = (minX + maxX) / 2;
    var cy = (minY + maxY) / 2;
    var availH = vh - pad.top - pad.bottom;
    manuallyPanned = false;
    cam.tx = vw / 2 - cx;
    var narrowGlassOpen = useDetailPanel && !!activeNodeId && shell.clientWidth < 860;
    if (narrowGlassOpen) {
      cam.ty = pad.top + 8 - minY;
    } else {
      cam.ty = pad.top + availH / 2 - cy;
    }
    applyCam(animate);
  }

  var dockFitBtn: HTMLButtonElement | null = null, dockPrevBtn: HTMLButtonElement | null = null, dockNextBtn: HTMLButtonElement | null = null, dockCountEl: HTMLElement | null = null;

  function syncDockControls() {
    if (!dockFitBtn) return;
    var isFit = camMode === "fit";
    dockFitBtn.setAttribute("aria-pressed", isFit ? "true" : "false");
    dockFitBtn.setAttribute("data-mode", camMode);
    dockFitBtn.title = isFit ? "100% 원본 크기로 전환 (F)" : "전체 조감(Fit)으로 전환 (F)";
    var lbl = dockFitBtn.querySelector(".wsv-dock-fit-lbl");
    if (lbl) lbl.textContent = isFit ? "Fit" : "100%";

    if (hasBeats) {
      dockCountEl!.textContent = (activeBeatIdx + 1) + " / " + beatItems.length;
      dockPrevBtn!.disabled = activeBeatIdx <= 0;
      dockNextBtn!.disabled = activeBeatIdx >= beatItems.length - 1;
    } else if (spec.nodes.length) {
      var nIdx = spec.nodes.findIndex(function (n) { return n.id === activeNodeId; });
      dockCountEl!.textContent = (nIdx >= 0 ? (nIdx + 1) : "–") + " / " + spec.nodes.length;
      dockPrevBtn!.disabled = false;
      dockNextBtn!.disabled = false;
    }
  }

  function setCamMode(nextMode: string, animate: boolean) {
    var m = nextMode === "fit" ? "fit" : "100";
    if (camMode === m) return;
    camMode = m;
    rebuildMinimap();
    syncDockControls();
    if (camMode === "fit") {
      applyFitOverview(animate);
    } else {
      var focused = getFocusedIds();
      if (focused.length) focusCameraOn(focused, animate);
      else fitAll(animate);
    }
  }

  // ---- Gentle Drag-Panning ONLY when diagram overflows at 100% (ZERO wheel interception!) ----
  var drag: { sx: number; sy: number; tx: number; ty: number; moved: boolean } | null = null;
  // Keep native selection and drag separate from canvas navigation.
  viewport.addEventListener("selectstart", function (ev) { ev.preventDefault(); });
  viewport.addEventListener("dragstart", function (ev) { ev.preventDefault(); });
  viewport.addEventListener("mousedown", function (ev) {
    if (ev.button !== 0 || (ev.target as Element).closest(".wsv-tile, .wsv-native-target, button, .wbref, .wsact, a[href]")) return;
    focusShell();
    ev.preventDefault();
  });
  viewport.addEventListener("pointerdown", function (ev) {
    if (ev.button !== 0 || (ev.target as Element).closest(".wsv-tile, .wsv-native-target, button, .wbref, .wsact, a[href]")) return;
    focusShell();
    if ((!overflows || camMode !== "100") && !(focusedMode && camMode === "zoom")) {
      if (activeNodeId && !hasBeats && (!useDetailPanel || shell.clientWidth < 860)) {
        selectNode("", false);
      }
      return;
    }
    drag = { sx: ev.clientX, sy: ev.clientY, tx: cam.tx, ty: cam.ty, moved: false };
    viewport.classList.add("wsv-panning");
    viewport.setPointerCapture(ev.pointerId);
  });
  viewport.addEventListener("pointermove", function (ev) {
    if (!drag) return;
    var dx = ev.clientX - drag.sx, dy = ev.clientY - drag.sy;
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
      drag.moved = true;
      manuallyPanned = true;
    }
    cam.tx = drag.tx + dx;
    cam.ty = drag.ty + dy;
    applyCam(false);
  });
  function endDrag(ev: PointerEvent) {
    if (!drag) return;
    var wasMoved = drag.moved;
    drag = null;
    viewport.classList.remove("wsv-panning");
    try { viewport.releasePointerCapture(ev.pointerId); } catch (e) { /* noop */ }
    if (!wasMoved && activeNodeId && !hasBeats && (!useDetailPanel || shell.clientWidth < 860)) {
      selectNode("", false);
    }
  }
  viewport.addEventListener("pointerup", endDrag);
  viewport.addEventListener("pointercancel", endDrag);

  function zoomCamera(factor: number, x: number, y: number) {
    var k = Math.max(.1, Math.min(8, cam.k * factor)), ratio = k / cam.k;
    cam.tx = x - (x - cam.tx) * ratio;
    cam.ty = y - (y - cam.ty) * ratio;
    cam.k = k;
    camMode = "zoom";
    rebuildMinimap();
    syncDockControls();
    applyCam(false);
  }
  viewport.addEventListener("wheel", function (ev) {
    if (!focusedMode) return;
    ev.preventDefault();
    var rect = viewport.getBoundingClientRect();
    var dy = ev.deltaY * (ev.deltaMode === 1 ? 16 : ev.deltaMode === 2 ? viewport.clientHeight : 1);
    zoomCamera(Math.exp(-dy * .002), ev.clientX - rect.left, ev.clientY - rect.top);
  }, { passive: false });

  // ---- Interactive Minimap Click / Drag Panning ----
  var mmDrag = false;
  function panFromMinimapEvent(ev: PointerEvent, animate: boolean) {
    var svg = minimapEl.querySelector("svg");
    if (!svg) return;
    var r = svg.getBoundingClientRect();
    if (r.width < 10 || r.height < 10) return;
    var vbW = worldSize.w + 20, vbH = worldSize.h + 20;
    var scale = Math.min(r.width / vbW, r.height / vbH);
    var offX = (r.width - vbW * scale) / 2;
    var offY = (r.height - vbH * scale) / 2;
    var wx = ((ev.clientX - r.left) - offX) / scale - 10;
    var wy = ((ev.clientY - r.top) - offY) / scale - 10;
    manuallyPanned = true;
    cam.tx = viewport.clientWidth / 2 - wx * cam.k;
    cam.ty = viewport.clientHeight / 2 - wy * cam.k;
    applyCam(animate);
  }
  minimapEl.addEventListener("pointerdown", function (ev) {
    if (ev.button !== 0) return;
    ev.stopPropagation();
    ev.preventDefault();
    mmDrag = true;
    minimapEl.setPointerCapture(ev.pointerId);
    panFromMinimapEvent(ev, true);
  });
  minimapEl.addEventListener("pointermove", function (ev) {
    if (!mmDrag) return;
    panFromMinimapEvent(ev, false);
  });
  function endMmDrag(ev: PointerEvent) {
    if (!mmDrag) return;
    mmDrag = false;
    try { minimapEl.releasePointerCapture(ev.pointerId); } catch (e) { /* noop */ }
  }
  minimapEl.addEventListener("pointerup", endMmDrag);
  minimapEl.addEventListener("pointercancel", endMmDrag);

  camBar.addEventListener("click", function (ev) {
    var btn = (ev.target as Element).closest("[data-cam]");
    if (!btn) return;
    var act = btn.getAttribute("data-cam");
    if (act === "reset") {
      if (focusedMode) { camMode = "100"; rebuildMinimap(); syncDockControls(); fitAll(true); return; }
      var focused = getFocusedIds();
      if (focused.length) focusCameraOn(focused, true);
      else fitAll(true);
    } else if (act === "zoom") {
      var fallback = function () { openZoomPreview(world, worldSize.w, worldSize.h, spec.attrs.title || "다이어그램 정적 확대"); };
      if (global.parent && global.parent !== global && typeof global.wbDocExpandDiagram === "function") {
        global.wbDocExpandDiagram({
          diagramIndex: Array.prototype.indexOf.call(doc.querySelectorAll(".wsv-canvas-shell"), shell),
          state: Object.assign(Object.create(null), state), activeNodeId: activeNodeId,
          activeSceneIndex: activeSceneIdx, activeBeatIndex: activeBeatIdx, title: spec.attrs.title || ""
        }, fallback);
      } else fallback();
    } else if (act === "fit") {
      setCamMode("fit", true);
    } else if (act === "in" || act === "out") {
      zoomCamera(act === "in" ? 1.25 : .8, viewport.clientWidth / 2, viewport.clientHeight / 2);
    }
  });

  // ---- Scene Lens Bar (<v:scene>) ----
  var sceneBtns = spec.scenes.map(function (sc, idx) {
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "wsv-scene-btn";
    btn.textContent = sc.label;
    btn.addEventListener("click", function () {
      activeSceneIdx = idx;
      choose?.("scene", sc.label);
      if (!sc.focus.includes(activeNodeId)) selectNode("", true);
      else refreshFocusState(true);
    });
    sceneBar.appendChild(btn);
    return btn;
  });

  // ---- Detail Panel Renderer (Shared by Narrow Frosted Popover & Wide Docked Sheet) ----
  var detailNodes = spec.nodes.filter(function (n) { return !!n.detailHtml; });

  function buildDetailDom(nodeSpec: ViewNodeSpec) {
    var card = doc.createElement("div");
    card.className = "wsv-detail-card " + toneClass(nodeSpec.tone);

    var head = doc.createElement("div");
    head.className = "wsv-detail-head";
    var titles = doc.createElement("div");
    titles.className = "wsv-detail-titles";
    var tRow = doc.createElement("div");
    tRow.className = "wsv-detail-title";
    var dot = doc.createElement("span"); dot.className = "wsv-tile-dot";
    tRow.appendChild(dot);
    var tSpan = doc.createElement("span"); tSpan.textContent = nodeSpec.title;
    tRow.appendChild(tSpan);
    if (nodeSpec.badge) {
      var bSpan = doc.createElement("span"); bSpan.className = "wsv-tile-badge"; bSpan.textContent = nodeSpec.badge;
      tRow.appendChild(bSpan);
    }
    titles.appendChild(tRow);
    if (nodeSpec.summary) {
      var sub = doc.createElement("div"); sub.className = "wsv-detail-sub"; sub.textContent = nodeSpec.summary;
      titles.appendChild(sub);
    }
    var closeBtn = doc.createElement("button");
    closeBtn.type = "button"; closeBtn.className = "wsv-popover-close"; closeBtn.setAttribute("aria-label", "닫기"); closeBtn.textContent = "×";
    closeBtn.addEventListener("click", function (ev) {
      ev.stopPropagation();
      selectNode("", true);
    });
    head.appendChild(titles);
    head.appendChild(closeBtn);
    card.appendChild(head);

    var body = doc.createElement("div");
    body.className = "wsv-detail-body";
    compileHtmlFragment(nodeSpec.detailHtml, body);
    card.appendChild(body);

    if (detailNodes.length > 1) {
      var curIdx = detailNodes.findIndex(function (n) { return n.id === nodeSpec.id; });
      var foot = doc.createElement("div");
      foot.className = "wsv-detail-foot";
      var prevBtn = doc.createElement("button");
      prevBtn.type = "button"; prevBtn.className = "wsv-detail-nav-btn"; prevBtn.textContent = "← 이전 노드";
      var idxLbl = doc.createElement("span");
      idxLbl.className = "wsv-detail-idx"; idxLbl.textContent = (curIdx + 1) + " / " + detailNodes.length;
      var nextBtn = doc.createElement("button");
      nextBtn.type = "button"; nextBtn.className = "wsv-detail-nav-btn"; nextBtn.textContent = "다음 노드 →";
      prevBtn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        var prev = detailNodes[(curIdx - 1 + detailNodes.length) % detailNodes.length]!;
        selectNode(prev.id, true);
      });
      nextBtn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        var next = detailNodes[(curIdx + 1) % detailNodes.length]!;
        selectNode(next.id, true);
      });
      foot.appendChild(prevBtn); foot.appendChild(idxLbl); foot.appendChild(nextBtn);
      card.appendChild(foot);
    }

    return card;
  }

  function positionGlassPopover() {
    if (!useDetailPanel || !glassPop || glassPop.hidden || !activeNodeId) return;
    // Read one geometry snapshot, then write the final position.
    var b = nodeBoxMap[activeNodeId];
    var mw = main.clientWidth, mh = main.clientHeight;
    var pw = glassPop.offsetWidth || 300, ph = glassPop.offsetHeight || 160;
    var mmw = minimapEl.hidden ? 0 : minimapEl.offsetWidth;
    var mmh = minimapEl.hidden ? 0 : minimapEl.offsetHeight;
    if (mw < 40 || mh < 40) return;
    var gap = 10, pad = 12;
    var nx = b ? cam.tx + b.x * cam.k : mw / 2;
    var ny = b ? cam.ty + b.y * cam.k : 0;
    var nw = b ? b.w * cam.k : 0, nh = b ? b.h * cam.k : 0;
    var left = Math.max(pad, Math.min(mw - pw - pad, nx + (nw - pw) / 2));
    // Prefer side clearance so the detail stays below its active tile.
    var besideMinimap = mw - pad - mmw - gap - pw;
    if (mmw && besideMinimap >= pad) left = Math.min(left, besideMinimap);
    var bottom = mh - 56; // dock clearance
    if (mmw && left + pw > mw - pad - mmw && left < mw - pad) {
      bottom = Math.min(bottom, mh - 12 - mmh - gap);
    }
    var top = b ? ny + nh + gap : bottom - ph;
    if (top + ph > bottom) {
      var above = ny - ph - gap;
      top = b && above >= 52 ? above : bottom - ph;
    }
    glassPop.style.left = Math.round(left) + "px";
    glassPop.style.top = Math.round(Math.max(52, top)) + "px";
  }

  var detailCache: Record<string, { pop: HTMLDivElement; sheet: HTMLDivElement | null }> = Object.create(null), mountedDetailId = "";
  function renderDetailViews() {
    if (!useDetailPanel || !glassPop) return;
    var found = detailNodes.find(function (n) { return n.id === activeNodeId; });
    var wasOpen = shell.getAttribute("data-detail-open") === "true";
    if (!found) {
      shell.setAttribute("data-detail-open", "false");
      glassPop.setAttribute("data-ws-open", "false");
      glassPop.hidden = true;
      if (sideSheet && mountedDetailId) sideSheet.replaceChildren();
      mountedDetailId = "";
      if (wasOpen) global.requestAnimationFrame(function () { fitAll(true); });
      return;
    }

    shell.setAttribute("data-detail-open", "true");
    // Keep one pair per authored node: local focus updates neither rebuild
    // unaffected content nor accumulate watchers for detached fragments.
    if (mountedDetailId !== found.id) {
      var cached = detailCache[found.id];
      if (!cached) cached = detailCache[found.id] = { pop: buildDetailDom(found), sheet: sideSheet ? buildDetailDom(found) : null };
      glassPop.replaceChildren(cached.pop);
      if (sideSheet) sideSheet.replaceChildren(cached.sheet!);
      mountedDetailId = found.id;
    }
    glassPop.hidden = false;
    global.requestAnimationFrame(function () {
      positionGlassPopover();
      glassPop!.setAttribute("data-ws-open", "true");
    });
  }

  // ---- Unified Bottom-Center Frosted-Glass Control Dock: < [count/dots · Fit/100%] > ----
  var navDock = doc.createElement("div");
  navDock.className = "wsv-nav-dock";
  navDock.setAttribute("role", "toolbar");
  navDock.setAttribute("aria-label", "다이어그램 탐색 및 보기 제어");
  navDock.innerHTML =
    '<button type="button" class="wsv-dock-btn" data-dock="prev" aria-label="이전" title="이전 (←)">' +
      '<svg viewBox="0 0 16 16"><path d="M10 3.5 5.5 8 10 12.5"/></svg>' +
    "</button>" +
    '<span class="wsv-dock-count"></span>' +
    '<span class="wsv-story-dots" hidden></span>' +
    '<span class="wsv-dock-sep"></span>' +
    '<button type="button" class="wsv-dock-fit" data-dock="fit" aria-pressed="false" data-mode="100" title="전체 조감(Fit)으로 전환 (F)">' +
      '<svg viewBox="0 0 16 16"><path d="M2.5 6V3.5A1 1 0 0 1 3.5 2.5H6M10 2.5h2.5a1 1 0 0 1 1 1V6M13.5 10v2.5a1 1 0 0 1-1 1H10M6 13.5H3.5a1 1 0 0 1-1-1V10"/></svg>' +
      '<span class="wsv-dock-fit-lbl">100%</span>' +
    "</button>" +
    '<button type="button" class="wsv-dock-btn" data-dock="next" aria-label="다음" title="다음 (→)">' +
      '<svg viewBox="0 0 16 16"><path d="M6 3.5 10.5 8 6 12.5"/></svg>' +
    "</button>";
  main.appendChild(navDock);

  dockPrevBtn = navDock.querySelector<HTMLButtonElement>('[data-dock="prev"]')!;
  dockNextBtn = navDock.querySelector<HTMLButtonElement>('[data-dock="next"]')!;
  dockFitBtn = navDock.querySelector<HTMLButtonElement>('[data-dock="fit"]')!;
  dockCountEl = navDock.querySelector<HTMLElement>(".wsv-dock-count")!;
  var dotsWrap = navDock.querySelector<HTMLElement>(".wsv-story-dots")!;

  function stepNavigation(delta: number) {
    if (hasBeats) {
      var nextBeat = Math.max(0, Math.min(beatItems.length - 1, activeBeatIdx + delta));
      if (nextBeat !== activeBeatIdx) selectBeat(nextBeat, true);
      return;
    }
    if (!spec.nodes.length) return;
    var curIdx = spec.nodes.findIndex(function (n) { return n.id === activeNodeId; });
    var targetIdx;
    if (curIdx < 0) targetIdx = delta > 0 ? 0 : spec.nodes.length - 1;
    else targetIdx = (curIdx + delta + spec.nodes.length) % spec.nodes.length;
    selectNode(spec.nodes[targetIdx]!.id, true);
  }

  dockPrevBtn.addEventListener("click", function (ev) { ev.stopPropagation(); stepNavigation(-1); });
  dockNextBtn.addEventListener("click", function (ev) { ev.stopPropagation(); stepNavigation(1); });
  dockFitBtn.addEventListener("click", function (ev) {
    ev.stopPropagation();
    setCamMode(camMode === "fit" ? "100" : "fit", true);
  });

  // ---- Integrated <v:beat> 2D Camera Scrollytelling ----
  var beatRail: HTMLDivElement | null = null, beatItems: BeatItem[] = [];
  var suppressScrollUntil = 0;

  if (hasBeats) {
    dotsWrap.hidden = false;

    beatRail = doc.createElement("div");
    beatRail.className = "wsv-beat-rail";
    beatRail.setAttribute("tabindex", "0");
    shell.appendChild(beatRail);

    beatItems = spec.beats.map(function (b, idx) {
      var card = doc.createElement("article");
      card.className = "wsv-beat " + toneClass(b.tone);
      card.setAttribute("role", "button");
      card.setAttribute("tabindex", "0");

      var head = doc.createElement("div"); head.className = "wsv-beat-head";
      var titleEl = doc.createElement("h4"); titleEl.className = "wsv-beat-title"; titleEl.textContent = b.title;
      head.appendChild(titleEl);
      if (b.badge) {
        var badgeEl = doc.createElement("span"); badgeEl.className = "wsv-badge " + toneClass(b.tone); badgeEl.textContent = b.badge;
        head.appendChild(badgeEl);
      }
      card.appendChild(head);

      var body = doc.createElement("div"); body.className = "wsv-beat-body";
      compileHtmlFragment(b.bodyHtml, body);
      if (body.childNodes.length) card.appendChild(body);
      beatRail!.appendChild(card);

      var dot = doc.createElement("button");
      dot.type = "button"; dot.className = "wsv-story-dot"; dot.title = b.title;
      dotsWrap.appendChild(dot);

      function go(ev?: Event) { if (ev && isChipEvent(ev)) return; selectBeat(idx, true); }
      card.addEventListener("click", go);
      card.addEventListener("keydown", function (ev) { if (isChipEvent(ev)) return; if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); go(); } });
      dot.addEventListener("click", function (ev) { ev.stopPropagation(); go(); });

      return { spec: b, el: card, dot: dot };
    });

    function pickBeatFromScroll() {
      if (performance.now() < suppressScrollUntil || !beatItems.length) return;
      var rr = beatRail!.getBoundingClientRect();
      if (rr.height < 40) return;
      var chosen = 0;
      if (beatRail!.scrollTop <= 8) chosen = 0;
      else if (beatRail!.scrollTop + beatRail!.clientHeight >= beatRail!.scrollHeight - 8) chosen = beatItems.length - 1;
      else {
        var focalY = rr.top + rr.height * 0.34;
        var best = Infinity;
        beatItems.forEach(function (bi, i) {
          var r = bi.el.getBoundingClientRect();
          var dist = Math.abs((r.top + r.height * 0.5) - focalY);
          if (dist < best) { best = dist; chosen = i; }
        });
      }
      if (chosen !== activeBeatIdx) {
        activeBeatIdx = chosen;
        choose?.("beat", beatKeys[chosen]!);
        refreshFocusState(true);
      }
    }

    var rafScroll = 0;
    beatRail.addEventListener("scroll", function () {
      if (performance.now() < suppressScrollUntil || rafScroll) return;
      rafScroll = global.requestAnimationFrame(function () { rafScroll = 0; pickBeatFromScroll(); });
    }, { passive: true });
  }

  // Keyboard navigation when focused inside canvas, detail popover/sheet, dock, or beat rail
  shell.addEventListener("keydown", function (ev) {
    if (ev.defaultPrevented || isChipEvent(ev) || isZoomOverlayOpen()) return;
    var t = ev.target as HTMLElement | null;
    if (t && (t.isContentEditable || t.closest("input, textarea, select, [contenteditable], [aria-modal=true]"))) return;
    if (ev.metaKey || ev.ctrlKey || ev.altKey) return;

    if (ev.key === "ArrowRight") {
      ev.preventDefault();
      stepNavigation(1);
    } else if (ev.key === "ArrowLeft") {
      ev.preventDefault();
      stepNavigation(-1);
    } else if (hasBeats && ev.key === "ArrowDown" && activeBeatIdx < beatItems.length - 1) {
      ev.preventDefault();
      selectBeat(activeBeatIdx + 1, true);
    } else if (hasBeats && ev.key === "ArrowUp" && activeBeatIdx > 0) {
      ev.preventDefault();
      selectBeat(activeBeatIdx - 1, true);
    } else if ((ev.key === "f" || ev.key === "F") && !t!.closest("pre, code")) {
      ev.preventDefault();
      setCamMode(camMode === "fit" ? "100" : "fit", true);
    }
  });

  function selectBeat(idx: number, scrollRail: boolean) {
    activeBeatIdx = Math.max(0, Math.min(beatItems.length - 1, idx));
    choose?.("beat", beatKeys[activeBeatIdx]!);
    if (scrollRail && beatRail && beatItems[activeBeatIdx]) {
      suppressScrollUntil = performance.now() + 520;
      var bi = beatItems[activeBeatIdx]!;
      var rr = beatRail.getBoundingClientRect(), br = bi.el.getBoundingClientRect();
      var target = Math.max(0, (br.top - rr.top + beatRail.scrollTop) - Math.round(rr.height * 0.24));
      if (activeBeatIdx === 0) target = 0;
      beatRail.scrollTo({ top: target, behavior: reducedMotion ? "auto" : "smooth" });
    }
    refreshFocusState(true);
  }

  // ---- Unified Focus, Edge Flow Animation & Camera Framing ----
  function authoredFocusIds() {
    if (hasBeats && beatItems[activeBeatIdx]) return beatItems[activeBeatIdx]!.spec.focus;
    if (activeNodeId) return [activeNodeId];
    if (activeSceneIdx >= 0 && spec.scenes[activeSceneIdx]) return spec.scenes[activeSceneIdx]!.focus;
    return [];
  }

  function getFocusedIds() {
    return authoredFocusIds().filter(function (id) { return !!nodeBoxMap[id]; });
  }

  function updateEdgeClasses() {
    var focused = getFocusedIds();
    var hasFocus = focused.length > 0;
    edges.forEach(function (e) {
      var isHover = !!(hoveredNodeId && (e.from === hoveredNodeId || e.to === hoveredNodeId));
      var isActive = false;
      if (focused.length === 1) isActive = (e.from === focused[0] || e.to === focused[0]);
      else if (focused.length > 1) isActive = (focused.indexOf(e.from) !== -1 && focused.indexOf(e.to) !== -1);
      e.path.classList.toggle("wsv-edge-active", isActive);
      e.path.classList.toggle("wsv-edge-hover", !isActive && isHover);
      e.path.classList.toggle("wsv-edge-dim", hasFocus && !isActive && !isHover);
    });
  }

  function refreshFocusState(moveCamera: boolean) {
    var focused = getFocusedIds();
    var hasFocus = focused.length > 0;

    // Scene bar state
    sceneBtns.forEach(function (btn, i) {
      btn.setAttribute("data-ws-active", (!activeNodeId && i === activeSceneIdx) ? "true" : "false");
    });

    // Tile active & 0.60 dim states
    Object.keys(tileMap).forEach(function (id) {
      var entry = tileMap[id]!;
      var isAct = focused.indexOf(id) !== -1;
      entry.tileEl.setAttribute("data-ws-active", isAct ? "true" : "false");
      entry.itemEl.classList.toggle("wsv-slot-dim", hasFocus && !isAct);
    });

    Object.keys(nativeTargets).forEach(function (id) {
      var entry = nativeTargets[id]!, active = focused.indexOf(id) !== -1;
      entry.el.classList.toggle("wsv-node-active", active);
      entry.el.classList.toggle("wsv-node-dim", hasFocus && !active);
      if (entry.active === active) return;
      entry.active = active;
      entry.shapes.forEach(function (shape) {
        if (active) {
          shape.el.style.setProperty("stroke", "var(--wb-primary)", "important");
          shape.el.style.setProperty("stroke-width", "1.5px", "important");
          if (shape.fillable) shape.el.style.setProperty("fill", "color-mix(in srgb, var(--wb-primary) 14%, var(--wb-card))", "important");
        } else {
          ["stroke", "stroke-width", "fill"].forEach(function (key, i) {
            if (shape.values[i]) shape.el.style.setProperty(key, shape.values[i]!, shape.priority[i]);
            else shape.el.style.removeProperty(key);
          });
        }
      });
    });

    // Story beats & unified dock sync
    if (hasBeats && beatItems.length) {
      beatItems.forEach(function (bi, i) {
        bi.el.setAttribute("data-ws-active", i === activeBeatIdx ? "true" : "false");
        bi.dot.setAttribute("data-ws-active", i === activeBeatIdx ? "true" : "false");
      });
    }
    syncDockControls();

    updateEdgeClasses();
    syncMinimapActiveNodes();
    renderDetailViews();

    if (moveCamera) {
      if (camMode === "fit") applyFitOverview(true);
      else if (focused.length) focusCameraOn(focused, true);
      else fitAll(true);
    }
  }

  // ---- Build 3-Tier Tonal Inset Flowchart Cards ONCE ----
  spec.nodes.forEach(function (n) {
    if (!flow || !declared.has(n.id)) return;
    var item = doc.createElement("div");
    item.className = "wsv-slot-item";
    var tile = doc.createElement("div");
    tile.className = "wsv-tile " + toneClass(n.tone);
    tile.setAttribute("role", "button");
    tile.setAttribute("tabindex", "0");
    tile.setAttribute("data-node-id", n.id);
    tile.setAttribute("data-ws-active", "false");

    var t12 = doc.createElement("div");
    t12.className = "wsv-tile-t12";

    var top = doc.createElement("div");
    top.className = "wsv-tile-top";
    var tRow = doc.createElement("div");
    tRow.className = "wsv-tile-title-row";
    var dot = doc.createElement("span");
    dot.className = "wsv-tile-dot";
    var titleSpan = doc.createElement("span");
    titleSpan.className = "wsv-tile-title";
    titleSpan.textContent = n.title;
    tRow.appendChild(dot);
    tRow.appendChild(titleSpan);
    top.appendChild(tRow);

    if (n.badge) {
      var badgeSpan = doc.createElement("span");
      badgeSpan.className = "wsv-tile-badge";
      badgeSpan.textContent = n.badge;
      top.appendChild(badgeSpan);
    }
    t12.appendChild(top);

    if (n.summary) {
      var sum = doc.createElement("div");
      sum.className = "wsv-tile-summary";
      sum.textContent = n.summary;
      t12.appendChild(sum);
    }
    tile.appendChild(t12);

    var detailEl: HTMLDivElement | null = null;
    if (n.detailHtml) {
      detailEl = doc.createElement("div");
      detailEl.className = "wsv-tile-detail";
      compileHtmlFragment(n.detailHtml, detailEl);
      if (detailEl.childNodes.length) {
        tile.appendChild(detailEl);
      } else {
        detailEl = null;
      }
    }

    function isInteractiveDescendant(ev?: Event) {
      if (!ev) return false;
      if (isChipEvent(ev)) return true;
      var t = ev.target as HTMLElement | null;
      if (!t || !t.closest) return false;
      var hit = t.closest("a[href], button, input, textarea, select, summary");
      return !!(hit && hit !== tile);
    }

    function activateTile(ev?: Event) {
      if (isInteractiveDescendant(ev)) return;
      if (ev) ev.stopPropagation();
      if (hasBeats) {
        // Jump to the beat focusing this node
        var beatMatch = beatItems.findIndex(function (bi) { return bi.spec.focus.indexOf(n.id) !== -1; });
        if (beatMatch !== -1) selectBeat(beatMatch, true);
      } else {
        selectNode((activeNodeId === n.id) ? "" : n.id, true);
      }
    }

    tile.addEventListener("mouseenter", function () { hoveredNodeId = n.id; updateEdgeClasses(); });
    tile.addEventListener("mouseleave", function () { hoveredNodeId = ""; updateEdgeClasses(); });
    tile.addEventListener("click", activateTile);
    tile.addEventListener("keydown", function (ev) {
      if (isInteractiveDescendant(ev)) return;
      if (ev.key === "Enter" || ev.key === " ") {
        ev.preventDefault();
        activateTile(ev);
      }
    });

    item.appendChild(tile);
    slotLayer.appendChild(item);
    tileMap[n.id] = { spec: n, itemEl: item, tileEl: tile, detailEl: detailEl, hostG: null };
  });

  var knownNodeIds = Array.from(declared);
  var hasValidRender = false;
  var renderPending = false;
  var isRendering = false;
  var degenerateRetries = 0;
  var heightSettleRetries = 0;
  var tileCheckRaf = 0;

  // Hide tile overlay until a non-degenerate Mermaid layout positions every node
  slotLayer.style.visibility = "hidden";

  function measureFlowTiles() {
    if (!flow || !measureHost) return false;
    var ids = Object.keys(tileMap);
    if (!ids.length) return false;
    // Hydrate any unhydrated math inside flowchart tiles before measuring.
    hydrateViewMath(slotLayer);
    measureHost.replaceChildren();
    var probes: Array<{ entry: TileEntry; targetW: number; clone: HTMLDivElement }> = [];
    // Batch all DOM writes before layout reads.
    ids.forEach(function (id) {
      var entry = tileMap[id]!;
      var targetW = entry.spec.explicitW > 0 ? Math.max(160, entry.spec.explicitW) : 340;
      var slot = doc.createElement("div");
      slot.className = "wsv-measure-slot";
      slot.style.width = targetW + "px";
      var clone = entry.tileEl.cloneNode(true) as HTMLDivElement;
      clone.style.height = "auto";
      clone.style.minHeight = "0";
      slot.appendChild(clone);
      measureHost!.appendChild(slot);
      probes.push({ entry: entry, targetW: targetW, clone: clone });
    });
    var changed = false;
    probes.forEach(function (p) {
      var rect = p.clone.getBoundingClientRect ? p.clone.getBoundingClientRect() : { height: 0 };
      var measuredH = Math.ceil(Math.max(rect.height || 0, p.clone.scrollHeight || 0));
      if (measuredH > 8) {
        var nextW = p.targetW;
        var nextH = Math.max(measuredH, p.entry.spec.explicitH || 0, 52);
        if (Math.abs(nextW - p.entry.spec.w) > 2 || Math.abs(nextH - p.entry.spec.h) > 2) {
          changed = true;
        }
        p.entry.spec.w = nextW;
        p.entry.spec.h = nextH;
      }
    });
    measureHost.replaceChildren();
    return changed;
  }

  function scheduleTileHeightCheck() {
    if (!flow || !hasValidRender || isRendering || heightSettleRetries >= 3 || tileCheckRaf) return;
    tileCheckRaf = global.requestAnimationFrame(function () {
      tileCheckRaf = 0;
      if (!hasValidRender || isRendering || !hasUsableLayout() || heightSettleRetries >= 3) return;
      var grew = false;
      Object.keys(tileMap).forEach(function (id) {
        var entry = tileMap[id]!;
        var box = nodeBoxMap[id];
        if (!box) return;
        var actualH = Math.ceil(Math.max(entry.tileEl.scrollHeight || 0, entry.tileEl.offsetHeight || 0));
        if (actualH > box.h + 2) {
          entry.spec.h = Math.max(entry.spec.h, actualH);
          grew = true;
        }
      });
      if (grew) {
        heightSettleRetries++;
        renderDiagram();
      }
    });
  }

  function hasUsableLayout() {
    if (!viewport.isConnected) return false;
    if (doc.visibilityState === "hidden") return false;
    if (global.innerWidth! < 32 || global.innerHeight! < 32) return false;
    var vr = viewport.getBoundingClientRect();
    return vr.width >= 32 && vr.height >= 32;
  }

  function isDegenerateLayout() {
    if (!flow || Object.keys(tileMap).length <= 1) return false;
    var ids = Object.keys(nodeBoxMap);
    if (ids.length < Object.keys(tileMap).length) return true;
    if (worldSize.w < 120 || worldSize.h < 40) return true;
    for (var i = 0; i < ids.length; i++) {
      var a = nodeBoxMap[ids[i]!]!;
      var ax = a.x + a.w / 2, ay = a.y + a.h / 2;
      for (var j = i + 1; j < ids.length; j++) {
        var b = nodeBoxMap[ids[j]!]!;
        var bx = b.x + b.w / 2, by = b.y + b.h / 2;
        if (Math.abs(ax - bx) < 14 && Math.abs(ay - by) < 14) return true;
        var ox = Math.max(0, Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x));
        var oy = Math.max(0, Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y));
        var minArea = Math.min(a.w * a.h, b.w * b.h);
        if (minArea > 0 && (ox * oy) / minArea > 0.35) return true;
      }
    }
    return false;
  }

  function mountSvgGeometry() {
    var svg = svgHost.querySelector("svg");
    if (!svg) return false;
    if (!hasUsableLayout()) return false;

    var vb = svg.viewBox && svg.viewBox.baseVal;
    var w = (vb && vb.width > 0) ? vb.width : (svg.getBoundingClientRect().width || 0);
    var h = (vb && vb.height > 0) ? vb.height : (svg.getBoundingClientRect().height || 0);
    if (w < 40 || h < 20) return false;
    worldSize.w = w;
    worldSize.h = h;

    // Lock SVG at exact 1:1 natural user-unit pixels inside .wsv-cam-world
    svg.style.width = w + "px";
    svg.style.height = h + "px";
    svg.style.maxWidth = "none";
    world.style.width = w + "px";
    world.style.height = h + "px";

    // Reset camera temporarily to identity to measure exact 1:1 SVG node bounding boxes
    var prevT = world.style.transform;
    world.classList.remove("wsv-cam-anim");
    world.style.transform = "none";
    var wr = world.getBoundingClientRect();

    nodeBoxMap = Object.create(null);
    nativeTargets = Object.create(null);
    targetIds.forEach(function (id) {
      var hostG = findNodeHost(svg, id, type), entry = tileMap[id];
      if (!hostG) {
        if (!warnedIds.has(id)) { warnedIds.add(id); console.warn("ws:view unresolved target: " + id); }
        return;
      }
      var shape = hostG.querySelector("rect.label-container, rect.basic, polygon.label-container") || hostG;
      var r = shape.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) return;
      var box = { x: r.left - wr.left, y: r.top - wr.top, w: r.width, h: r.height };
      nodeBoxMap[id] = box;
      if (flow && entry) {
        entry.hostG = hostG;
        hostG.classList.add("wsv-slot-host");
        entry.itemEl.style.left = box.x + "px";
        entry.itemEl.style.top = box.y + "px";
        entry.itemEl.style.width = box.w + "px";
        entry.itemEl.style.height = box.h + "px";
      } else if (!flow) {
        hostG.classList.add("wsv-native-target");
        hostG.setAttribute("data-wsv-target", id);
        hostG.setAttribute("tabindex", "0");
        hostG.setAttribute("role", "button");
        hostG.setAttribute("aria-label", id);
        function activate(ev: Event) {
          if (isChipEvent(ev)) return;
          ev.stopPropagation();
          if (hasBeats) {
            var idx = beatItems.findIndex(function (bi) { return bi.spec.focus.indexOf(id) !== -1; });
            if (idx >= 0) selectBeat(idx, true);
          } else { selectNode(activeNodeId === id ? "" : id, true); }
        }
        hostG.addEventListener("click", activate);
        hostG.addEventListener("keydown", function (event) { var ev = event as KeyboardEvent; if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); activate(ev); } });
        var shapes = hostG.matches("rect, polygon, path, circle, ellipse") ? [hostG] : Array.from(hostG.querySelectorAll("rect, polygon, path, circle, ellipse"));
        nativeTargets[id] = { el: hostG, active: false, shapes: shapes.map(function (el) {
          return { el: el as SVGElement, fillable: getComputedStyle(el).fill !== "none",
            values: ["stroke", "stroke-width", "fill"].map(function (key) { return (el as SVGElement).style.getPropertyValue(key); }),
            priority: ["stroke", "stroke-width", "fill"].map(function (key) { return (el as SVGElement).style.getPropertyPriority(key); }) };
        }) };
      }
    });

    var needsHeightRelayout = false;
    if (flow) {
      Object.keys(tileMap).forEach(function (id) {
        var entry = tileMap[id]!, box = nodeBoxMap[id];
        if (!box) return;
        var actualH = Math.ceil(Math.max(entry.tileEl.scrollHeight || 0, entry.tileEl.offsetHeight || 0));
        if (actualH > box.h + 2) {
          entry.spec.h = Math.max(entry.spec.h, actualH);
          needsHeightRelayout = true;
        }
      });
    }

    world.style.transform = prevT;

    if (isDegenerateLayout()) {
      slotLayer.style.visibility = "hidden";
      return false;
    }

    // Parse Mermaid 11 flowchart edges for animated flow & hover highlight
    edges = [];
    Array.prototype.forEach.call(svg.querySelectorAll('path[data-edge="true"], path.flowchart-link'), function (p: Element) {
      var ep = parseEdgeEndpoints(p.getAttribute("data-id") || p.id, knownNodeIds);
      if (ep) edges.push({ path: p, from: ep.from, to: ep.to });
    });

    slotLayer.style.visibility = "";
    hasValidRender = true;
    // Native diagrams can only resolve authored targets after Mermaid's
    // first successful layout, including diagrams inside initially hidden tabs.
    if (restoredNode && !Object.hasOwn(nodeBoxMap, activeNodeId)) {
      activeNodeId = spec.attrs.active || "";
      deps.continuity?.invalidate("node", diagramKey);
    }
    restoredNode = false;
    degenerateRetries = 0;

    if (autoHeight && !focusedMode) {
      var pad = computePadding();
      var naturalH = Math.ceil(worldSize.h) + pad.top + pad.bottom + 32;
      var nextH = Math.max(hasBeats ? 440 : 360, Math.min(720, naturalH));
      if (nextH !== canvasH) {
        canvasH = nextH;
        shell.style.setProperty("--wsv-canvas-h", canvasH + "px");
      }
    }
    // Consume our own height resize before observers run. Minimap and camera
    // must use the resolved viewport, including subsequent card-growth passes.
    lastW = viewport.clientWidth;
    lastH = viewport.clientHeight;
    rebuildMinimap();
    refreshFocusState(false);
    var initFocus = getFocusedIds();
    if (camMode === "fit") applyFitOverview(false);
    else if (initFocus.length) focusCameraOn(initFocus, false);
    else fitAll(false);
    if (needsHeightRelayout) {
      if (heightSettleRetries < 3) {
        heightSettleRetries++;
        renderPending = true;
      }
    } else {
      heightSettleRetries = 0;
    }
    return true;
  }

  function renderDiagram(): Promise<void> {
    const mm = global.mermaid;
    if (!mm) {
      svgHost.innerHTML = '<div class="wsv-mmd-err"><div class="wsv-mmd-err-title">Mermaid 런타임 없음</div></div>';
      return Promise.resolve();
    }
    // Defer Mermaid rendering while iframe/panel is hidden or 0x0:
    // Mermaid htmlLabels measure as 0x0 when Chromium has no layout box, causing Dagre to stack all nodes at (0,0).
    if (!hasUsableLayout()) {
      renderPending = true;
      slotLayer.style.visibility = "hidden";
      return Promise.resolve();
    }
    if (isRendering) {
      renderPending = true;
      return Promise.resolve();
    }
    isRendering = true;
    renderPending = false;

    var fontGate = (flow && doc.fonts && doc.fonts.status !== "loaded" && doc.fonts.ready)
      ? doc.fonts.ready.catch(function () {})
      : Promise.resolve();

    return fontGate.then(function () {
      var retryAfterQueue = false;
      return enqueueMermaid(function () {
        if (!hasUsableLayout()) {
          isRendering = false;
          renderPending = true;
          return;
        }
        if (flow) measureFlowTiles();
        var renderSrc = flow ? prepareMermaidSource(spec.source, spec.nodes) : spec.source;
        var dark = isDarkTheme(doc);
        var palette = resolvePalette(dark, doc);
        var font = getComputedStyle(doc.body).fontFamily || "system-ui, sans-serif";
        mm.initialize(flow ? buildMermaidConfig(dark, palette, font) : (getSharedMermaid(global).config as (surface: string) => MermaidConfig)("card"));
        var id = "wsvm" + nextMermaidSeq();
        var scheduledDegenerateRetry = false;
        return Promise.resolve()
          .then(function () { return mm.render(id, renderSrc); })
          .then(function (res) {
            svgHost.innerHTML = res.svg;
            if (res.bindFunctions) res.bindFunctions(svgHost);
            var ok = mountSvgGeometry();
            if (!ok && degenerateRetries < 3) {
              degenerateRetries++;
              renderPending = true;
              scheduledDegenerateRetry = true;
              global.setTimeout(function () {
                if (renderPending && hasUsableLayout()) renderDiagram();
              }, 90 * degenerateRetries);
            }
          }, function (err: unknown) {
            var msg = String(err && (err as { message?: unknown }).message ? (err as { message?: unknown }).message : err || "Mermaid render error");
            var key = doc.querySelector<HTMLMetaElement>('meta[name="wb-doc-key"]');
            if (key && global.parent !== global) global.parent!.postMessage!({
              wbDoc: "mermaid-error", docKey: key.content, error: msg.split("\n")[0]!.slice(0, 240)
            }, "*");
            svgHost.innerHTML = '<div class="wsv-mmd-err"><div class="wsv-mmd-err-title">Mermaid 구문 오류: ' +
              msg.replace(/</g, "&lt;") + "</div><pre>" + spec.source.replace(/</g, "&lt;") + "</pre></div>";
          })
          .then(function () {
            isRendering = false;
            var stray = doc.getElementById("d" + id);
            if (stray && stray.parentNode) stray.parentNode.removeChild(stray);
            if (renderPending && !scheduledDegenerateRetry && hasUsableLayout() && degenerateRetries < 3) {
              retryAfterQueue = true;
            }
          });
      }, global).then(function () {
        // Schedule pending retry only after releasing the shared Mermaid queue lock.
        if (retryAfterQueue && renderPending && hasUsableLayout() && degenerateRetries < 3) {
          return renderDiagram();
        }
      });
    });
  }

  var intersectsViewport = true;
  function syncMotion() {
    shell.toggleAttribute("data-wsv-paused", !intersectsViewport || !hasUsableLayout());
  }
  function onLayoutRevealOrResize() {
    syncMotion();
    var cw = viewport.clientWidth, ch = viewport.clientHeight;
    if (cw < 32 || ch < 32 || !hasUsableLayout()) return;
    if ((!hasValidRender || renderPending) && degenerateRetries < 3) {
      lastW = cw;
      lastH = ch;
      renderDiagram();
      return;
    }
    if (Math.abs(cw - lastW) > 6 || Math.abs(ch - lastH) > 6) {
      lastW = cw;
      lastH = ch;
      if (flow && measureFlowTiles()) {
        heightSettleRetries = 0;
        renderDiagram();
        return;
      }
      rebuildMinimap();
      var curFocus = getFocusedIds();
      if (camMode === "fit") applyFitOverview(true);
      else if (curFocus.length) focusCameraOn(curFocus, true);
      else fitAll(true);
      if (useDetailPanel) positionGlassPopover();
    }
  }

  var lastW = 0, lastH = 0;

  // Live ResizeObserver: handles 0 -> >0 reveal (collapsed panel/iframe) AND narrow <-> wide switches
  if (typeof ResizeObserver !== "undefined") {
    var ro = new ResizeObserver(onLayoutRevealOrResize);
    ro.observe(viewport);
    cleanups.push(function () { ro.disconnect(); });
  }

  // Observe post-layout Tier 3 growth (e.g., async KaTeX hydration, relayed images, or DOM growth).
  if (flow && typeof ResizeObserver !== "undefined") {
    var tileIds = Object.keys(tileMap);
    if (tileIds.length) {
      var tileRo = new ResizeObserver(function (entries) {
        if (!hasValidRender || isRendering || heightSettleRetries >= 3) return;
        for (var i = 0; i < entries.length; i++) {
          var el = entries[i]!.target as HTMLElement;
          var id = el.getAttribute("data-node-id");
          var box = id && nodeBoxMap[id];
          if (!box) continue;
          var h = Math.ceil(Math.max(el.scrollHeight || 0, el.offsetHeight || 0));
          if (h > box.h + 2) {
            scheduleTileHeightCheck();
            return;
          }
        }
      });
      tileIds.forEach(function (id) { tileRo.observe(tileMap[id]!.tileEl); });
      cleanups.push(function () { tileRo.disconnect(); });
    }
  }
  if (flow) {
    var onTileImgLoad = function (ev: Event) {
      if (ev.target && (ev.target as Element).tagName === "IMG") scheduleTileHeightCheck();
    };
    slotLayer.addEventListener("load", onTileImgLoad, true);
    cleanups.push(function () {
      slotLayer.removeEventListener("load", onTileImgLoad, true);
      if (tileCheckRaf) { global.cancelAnimationFrame(tileCheckRaf); tileCheckRaf = 0; }
    });
  }

  // IntersectionObserver & visibility/window resize safety nets for display:none / 0x0 iframe reveals
  if (typeof IntersectionObserver !== "undefined") {
    var ioVis = new IntersectionObserver(function (entries) {
      intersectsViewport = entries.some(function (e) { return e.isIntersecting; });
      syncMotion();
      if (intersectsViewport) onLayoutRevealOrResize();
    }, { threshold: 0.01 });
    ioVis.observe(viewport);
    cleanups.push(function () { ioVis.disconnect(); });
  }

  function onVisOrWinResize() { onLayoutRevealOrResize(); }
  global.addEventListener("resize", onVisOrWinResize);
  doc.addEventListener("visibilitychange", onVisOrWinResize);
  cleanups.push(function () {
    global.removeEventListener("resize", onVisOrWinResize);
    doc.removeEventListener("visibilitychange", onVisOrWinResize);
  });

  if (doc.fonts && doc.fonts.ready) {
    doc.fonts.ready.then(function () {
      if (!hasValidRender && hasUsableLayout()) renderDiagram();
      else if (hasValidRender && hasUsableLayout()) {
        if (isDegenerateLayout() && degenerateRetries < 3) {
          hasValidRender = false;
          renderDiagram();
        } else if (flow && measureFlowTiles()) {
          heightSettleRetries = 0;
          renderDiagram();
        }
      }
    });
  }

  // ESC dismisses floating detail popover
  function onEsc(ev: KeyboardEvent) {
    if (termController.state.anchorEl || popovers.some(function (p) { return !p.el.hidden; })) return;
    if (!ev.defaultPrevented && shell.contains(doc.activeElement) && !isZoomOverlayOpen() && ev.key === "Escape" && activeNodeId && !hasBeats) {
      ev.preventDefault();
      selectNode("", true);
    }
  }
  doc.addEventListener("keydown", onEsc);
  cleanups.push(function () { doc.removeEventListener("keydown", onEsc); });

  mermaidControllers.push({ el: shell, render: renderDiagram, focus: function (snapshot) {
    focusedMode = true;
    heightSettleRetries = 0;
    activeNodeId = typeof snapshot.activeNodeId === "string" ? snapshot.activeNodeId : "";
    activeSceneIdx = Number.isInteger(snapshot.activeSceneIndex) && spec.scenes[snapshot.activeSceneIndex!] ? snapshot.activeSceneIndex! : (spec.scenes.length ? 0 : -1);
    activeBeatIdx = Number.isInteger(snapshot.activeBeatIndex) && spec.beats[snapshot.activeBeatIndex!] ? snapshot.activeBeatIndex! : (hasBeats ? 0 : -1);
    var expand = camBar.querySelector<HTMLButtonElement>('[data-cam="zoom"]')!;
    expand.textContent = "⤡";
    expand.title = viewT("js.wb.view.cam.exit_fullscreen");
    expand.setAttribute("aria-label", expand.title);
    camMode = "fit";
    refreshFocusState(false);
    rebuildMinimap();
    fitAll(false);
    focusShell();
    return renderDiagram();
  } });
  return shell;
}
