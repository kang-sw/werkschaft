import { applyCameraTransform, cameraTransform, settleCamera } from "./camera-render.ts";
import type { CanvasBuildDeps, MermaidBlockSpec, ViewNodeSpec, ViewBeatSpec } from "./types.ts";
import { viewT } from "./i18n-theme.ts";
import { declaredFlowIds, diagramType, isFlowDiagram } from "./mermaid-helpers.ts";
import { openZoomPreview } from "./zoom.ts";
import { attachCanvasDetail } from "./canvas-detail.ts";
import { attachCanvasLayout } from "./canvas-layout.ts";

export interface NodeBox { x: number; y: number; w: number; h: number }
export interface TileEntry { spec: ViewNodeSpec; itemEl: HTMLDivElement; tileEl: HTMLDivElement; detailEl: HTMLDivElement | null; hostG: Element | null }
export interface NativeShape { el: SVGElement; fillable: boolean; values: string[]; priority: string[] }
export interface NativeTarget { el: Element; active: boolean; shapes: NativeShape[] }
export interface Edge { path: Element; from: string; to: string }
export interface BeatItem { spec: ViewBeatSpec; el: HTMLElement; dot: HTMLButtonElement }


export interface CanvasDetailApi {
  getFocusedIds(): string[];
  positionGlassPopover(): void;
  refreshFocusState(moveCamera: boolean): void;
  selectBeat(idx: number, scrollRail: boolean): void;
}

// Internal runtime shared by the camera, detail, and layout slices.
export interface CanvasRuntime extends CanvasDetailApi {
  readonly spec: MermaidBlockSpec;
  readonly deps: CanvasBuildDeps;
  readonly type: string;
  readonly flow: boolean;
  readonly declared: Set<string>;
  readonly warnedIds: Set<string>;
  readonly targetIds: string[];
  readonly hasBeats: boolean;
  readonly hasDetailNodes: boolean;
  readonly useDetailPanel: boolean;
  readonly autoHeight: boolean;
  readonly reducedMotion: boolean;
  readonly shell: HTMLDivElement;
  readonly main: HTMLDivElement;
  readonly sceneBar: HTMLDivElement;
  readonly camBar: HTMLDivElement;
  readonly resetBtn: HTMLButtonElement;
  readonly viewport: HTMLDivElement;
  readonly world: HTMLDivElement;
  readonly svgHost: HTMLDivElement;
  readonly slotLayer: HTMLDivElement;
  readonly minimapEl: HTMLDivElement;
  readonly glassPop: HTMLDivElement | null;
  readonly sideSheet: HTMLElement | null;
  readonly measureHost: HTMLDivElement | null;
  readonly diagramKey: string;
  readonly sceneKeys: string[];
  readonly beatKeys: string[];
  readonly choose: ReturnType<NonNullable<CanvasBuildDeps["continuity"]>["diagram"]> | undefined;
  canvasH: number;
  cam: { tx: number; ty: number; k: number };
  camMode: string;
  worldSize: { w: number; h: number };
  nodeBoxMap: Record<string, NodeBox>;
  nativeTargets: Record<string, NativeTarget>;
  tileMap: Record<string, TileEntry>;
  edges: Edge[];
  hoveredNodeId: string;
  manuallyPanned: boolean;
  overflows: boolean;
  activeSceneIdx: number;
  activeNodeId: string;
  activeBeatIdx: number;
  focusedMode: boolean;
  restoredNode: boolean;
  hasValidRender: boolean;
  dockFitBtn: HTMLButtonElement | null;
  dockPrevBtn: HTMLButtonElement | null;
  dockNextBtn: HTMLButtonElement | null;
  dockCountEl: HTMLElement | null;
  beatItems: BeatItem[];
  focusShell(): void;
  selectNode(id: string, moveCamera: boolean): void;
  computePadding(): { x: number; top: number; bottom: number };
  rebuildMinimap(): void;
  syncMinimapActiveNodes(): void;
  applyCam(animate: boolean): void;
  applyFitOverview(animate: boolean): void;
  fitAll(animate: boolean): void;
  focusCameraOn(ids: string[], animate: boolean): void;
  syncDockControls(): void;
  setCamMode(nextMode: string, animate: boolean): void;
}

export function buildInteractiveCanvas(spec: MermaidBlockSpec, deps: CanvasBuildDeps): HTMLElement {
  const { doc, global, state, cleanups, popovers, mermaidControllers, termController, compileHtmlFragment, hydrateViewMath } = deps;
  var type = diagramType(spec.source), flow = isFlowDiagram(spec.source);
  var declared = declaredFlowIds(spec.source), warnedIds = new Set<string>();
  var targetIds = Array.from(new Set(spec.nodes.map(function (n) { return n.id; }).concat(...spec.scenes.map(function (x) { return x.focus; }), ...spec.beats.map(function (x) { return x.focus; }))));
  var hasBeats = spec.beats.length > 0;
  var hasDetailNodes = spec.nodes.some(function (n) { return !!n.detailHtml; });
  var useDetailPanel = !flow && !hasBeats && hasDetailNodes;
  var initialCanvasH = parseInt(spec.attrs.height || "", 10);
  var autoHeight = !(initialCanvasH > 0);
  if (autoHeight) initialCanvasH = hasBeats ? 440 : 360;
  var reducedMotion = !!(global.matchMedia && global.matchMedia("(prefers-reduced-motion: reduce)").matches);

  var shell = doc.createElement("div");
  shell.className = "wsv-canvas-shell";
  shell.setAttribute("tabindex", "0");
  shell.setAttribute("role", "region");
  shell.setAttribute("aria-label", spec.attrs.title || "인터랙티브 2D 다이어그램");
  if (hasBeats) shell.classList.add("wsv-has-beats");
  else if (useDetailPanel) shell.classList.add("wsv-has-detail");
  shell.style.setProperty("--wsv-canvas-h", initialCanvasH + "px");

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
  var mmVpRect: SVGRectElement | null = null;
  var mmNodeRects: Record<string, SVGRectElement> = {};

  // Stable diagram and target identities are independent of the fullscreen
  // viewer's positional snapshot. Only explicit gestures publish choices.
  const diagramKey = spec.attrs.key || spec.attrs.id || spec.attrs.title || "";
  const sceneKeys = spec.scenes.map(scene => scene.label);
  const beatKeys = spec.beats.map(beat => beat.title || JSON.stringify(beat.focus));

  // Shared live bindings: layout, detail, and camera callbacks observe replacements.
  const rt: CanvasRuntime = {
    spec, deps, type, flow, declared, warnedIds, targetIds, hasBeats, hasDetailNodes,
    useDetailPanel, autoHeight, reducedMotion, shell, main, sceneBar, camBar, resetBtn,
    viewport, world, svgHost, slotLayer, minimapEl, glassPop, sideSheet, measureHost,
    diagramKey, sceneKeys, beatKeys, get choose() { return choose; },
    canvasH: initialCanvasH, cam: { tx: 0, ty: 0, k: 1 }, camMode: "100",
    worldSize: { w: 600, h: 240 }, nodeBoxMap: {}, nativeTargets: Object.create(null),
    tileMap: {}, edges: [], hoveredNodeId: "", manuallyPanned: false, overflows: false,
    activeSceneIdx: spec.scenes.length ? 0 : -1,
    activeNodeId: (!hasBeats && spec.attrs.active) ? spec.attrs.active : "",
    activeBeatIdx: hasBeats ? 0 : -1, focusedMode: false, restoredNode: false,
    hasValidRender: false, dockFitBtn: null, dockPrevBtn: null, dockNextBtn: null,
    dockCountEl: null, beatItems: [],
    focusShell, selectNode, computePadding, rebuildMinimap, syncMinimapActiveNodes,
    applyCam, applyFitOverview, fitAll, focusCameraOn, syncDockControls, setCamMode,
    getFocusedIds: () => detail.getFocusedIds(),
    positionGlassPopover: () => detail.positionGlassPopover(),
    refreshFocusState: moveCamera => detail.refreshFocusState(moveCamera),
    selectBeat: (idx, scrollRail) => detail.selectBeat(idx, scrollRail)
  };
  const choose = deps.continuity?.diagram(diagramKey, type, (control, value) => {
    if (control === "node") {
      if (hasBeats || (value && (!targetIds.includes(value) ||
          (flow && (!declared.has(value) || !Object.hasOwn(rt.tileMap, value))) ||
          (rt.hasValidRender && !Object.hasOwn(rt.nodeBoxMap, value))))) return false;
      rt.activeNodeId = value;
      rt.restoredNode = !!value && !rt.hasValidRender;
    } else {
      const keys = control === "scene" ? sceneKeys : beatKeys;
      const index = keys.indexOf(value);
      if (index < 0 || keys.lastIndexOf(value) !== index) return false;
      const ids = control === "scene" ? spec.scenes[index]!.focus : spec.beats[index]!.focus;
      if (ids.some(id => (flow && !declared.has(id)) || (rt.hasValidRender && !Object.hasOwn(rt.nodeBoxMap, id)))) return false;
      if (control === "scene") rt.activeSceneIdx = index;
      else rt.activeBeatIdx = index;
    }
    rt.refreshFocusState(false);
    return true;
  });
  function selectNode(id: string, moveCamera: boolean) {
    rt.activeNodeId = id;
    rt.restoredNode = false;
    choose?.("node", id);
    rt.refreshFocusState(moveCamera);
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
    if (rt.worldSize.w <= availW) {
      cx = (vw - rt.worldSize.w) / 2;
    } else {
      var minTx = vw - pad.x - rt.worldSize.w;
      var maxTx = pad.x;
      cx = Math.max(minTx, Math.min(maxTx, tx));
    }

    if (rt.worldSize.h <= availH) {
      var narrowGlassOpen = useDetailPanel && !!rt.activeNodeId && shell.clientWidth < 860;
      if (narrowGlassOpen) {
        cy = Math.max(pad.top - 56, Math.min(pad.top + availH - rt.worldSize.h, ty));
      } else {
        cy = pad.top + (availH - rt.worldSize.h) / 2;
      }
    } else {
      var minTy = vh - pad.bottom - rt.worldSize.h;
      var maxTy = pad.top;
      cy = Math.max(minTy, Math.min(maxTy, ty));
    }
    return { tx: cx, ty: cy };
  }

  function updateMinimapViewport() {
    if (!mmVpRect || minimapEl.hidden) return;
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    var k = rt.camMode === "100" ? 1 : rt.cam.k;
    // The minimap is in world coordinates; camera offsets and viewport
    // extents are in screen pixels until divided by the current scale.
    var vx = Math.max(0, Math.min(rt.worldSize.w, -rt.cam.tx / k));
    var vy = Math.max(0, Math.min(rt.worldSize.h, -rt.cam.ty / k));
    var right = Math.max(vx, Math.min(rt.worldSize.w, (vw - rt.cam.tx) / k));
    var bottom = Math.max(vy, Math.min(rt.worldSize.h, (vh - rt.cam.ty) / k));
    mmVpRect.setAttribute("x", vx.toFixed(1));
    mmVpRect.setAttribute("y", vy.toFixed(1));
    mmVpRect.setAttribute("width", (right - vx).toFixed(1));
    mmVpRect.setAttribute("height", (bottom - vy).toFixed(1));
  }

  function rebuildMinimap() {
    const SVG_NS = "http://www.w3.org/2000/svg";
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    var pad = computePadding();
    var k = rt.camMode === "100" ? 1 : rt.cam.k;
    rt.overflows = rt.camMode !== "fit" && (
      (rt.worldSize.w * k > vw - pad.x * 2 + 4) ||
      (rt.worldSize.h * k > vh - pad.top - pad.bottom + 4)
    );
    viewport.classList.toggle("wsv-pannable", rt.overflows);
    minimapEl.hidden = !rt.overflows;
    if (!rt.overflows) {
      rt.manuallyPanned = false;
      resetBtn.hidden = true;
      return;
    }

    var svg = doc.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", "-10 -10 " + (rt.worldSize.w + 20) + " " + (rt.worldSize.h + 20));
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");

    rt.edges.forEach(function (e) {
      var a = rt.nodeBoxMap[e.from], b = rt.nodeBoxMap[e.to];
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
    Object.keys(rt.nodeBoxMap).forEach(function (id) {
      var b = rt.nodeBoxMap[id]!;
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
    var focused = rt.getFocusedIds();
    Object.keys(mmNodeRects).forEach(function (id) {
      mmNodeRects[id]!.classList.toggle("wsv-mm-active", focused.indexOf(id) !== -1);
    });
  }

  function applyCam(animate: boolean) {
    if (rt.camMode === "zoom") {
      var pad = computePadding(), vw = viewport.clientWidth, vh = viewport.clientHeight;
      var zw = rt.worldSize.w * rt.cam.k, zh = rt.worldSize.h * rt.cam.k;
      rt.cam.tx = zw <= vw - pad.x * 2 ? (vw - zw) / 2 : Math.max(vw - pad.x - zw, Math.min(pad.x, rt.cam.tx));
      rt.cam.ty = zh <= vh - pad.top - pad.bottom ? pad.top + (vh - pad.top - pad.bottom - zh) / 2 : Math.max(vh - pad.bottom - zh, Math.min(pad.top, rt.cam.ty));
    }
    if (rt.camMode === "100") {
      var clamped = clampPan(rt.cam.tx, rt.cam.ty);
      rt.cam.tx = clamped.tx;
      rt.cam.ty = clamped.ty;
      rt.cam.k = 1;
      applyCameraTransform(world, cameraTransform(rt.cam.tx, rt.cam.ty, 1, global.devicePixelRatio || 1), !!(animate && !reducedMotion));
      resetBtn.hidden = !(rt.overflows && rt.manuallyPanned);
    } else {
      applyCameraTransform(world, cameraTransform(rt.cam.tx, rt.cam.ty, rt.cam.k, global.devicePixelRatio || 1), !!(animate && !reducedMotion));
      resetBtn.hidden = true;
    }
    updateMinimapViewport();
    if (useDetailPanel && rt.activeNodeId) rt.positionGlassPopover();
  }

  function applyFitOverview(animate: boolean) {
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    if (vw < 40 || vh < 40 || rt.worldSize.w < 10 || rt.worldSize.h < 10) return;
    var pad = computePadding();
    var availW = Math.max(80, vw - pad.x * 2);
    var availH = Math.max(80, vh - pad.top - pad.bottom);
    var k = Math.min(1, Math.max(0.14, Math.min(availW / rt.worldSize.w, availH / rt.worldSize.h)));
    rt.cam.k = k;
    rt.cam.tx = (vw - rt.worldSize.w * k) / 2;
    var narrowGlassOpen = useDetailPanel && !!rt.activeNodeId && shell.clientWidth < 860;
    if (narrowGlassOpen) {
      rt.cam.ty = pad.top + 8;
    } else {
      rt.cam.ty = pad.top + (availH - rt.worldSize.h * k) / 2;
    }
    rt.manuallyPanned = false;
    applyCam(animate);
  }

  function fitAll(animate: boolean) {
    if (rt.camMode === "zoom") { applyCam(animate); return; }
    if (rt.camMode === "fit") {
      applyFitOverview(animate);
      return;
    }
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    if (vw < 40 || vh < 40) return;
    var pad = computePadding();
    rt.manuallyPanned = false;
    rt.cam.tx = (rt.worldSize.w <= vw - pad.x * 2) ? (vw - rt.worldSize.w) / 2 : pad.x;
    rt.cam.ty = pad.top + Math.max(0, (vh - pad.top - pad.bottom - rt.worldSize.h) / 2);
    applyCam(animate);
  }

  function focusCameraOn(ids: string[], animate: boolean) {
    if (rt.camMode === "zoom") { applyCam(animate); return; }
    if (rt.camMode === "fit") {
      // Keep bird's-eye overview calm and steady when stepping in Fit mode
      applyFitOverview(animate);
      return;
    }
    var vw = viewport.clientWidth, vh = viewport.clientHeight;
    if (vw < 40 || vh < 40) return;
    if (!ids || !ids.length) { fitAll(animate); return; }
    var minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity, found = 0;
    ids.forEach(function (id) {
      var b = rt.nodeBoxMap[id];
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
    rt.manuallyPanned = false;
    rt.cam.tx = vw / 2 - cx;
    var narrowGlassOpen = useDetailPanel && !!rt.activeNodeId && shell.clientWidth < 860;
    if (narrowGlassOpen) {
      rt.cam.ty = pad.top + 8 - minY;
    } else {
      rt.cam.ty = pad.top + availH / 2 - cy;
    }
    applyCam(animate);
  }

  function syncDockControls() {
    if (!rt.dockFitBtn) return;
    var isFit = rt.camMode === "fit";
    rt.dockFitBtn.setAttribute("aria-pressed", isFit ? "true" : "false");
    rt.dockFitBtn.setAttribute("data-mode", rt.camMode);
    rt.dockFitBtn.title = isFit ? "100% 원본 크기로 전환 (F)" : "전체 조감(Fit)으로 전환 (F)";
    var lbl = rt.dockFitBtn.querySelector(".wsv-dock-fit-lbl");
    if (lbl) lbl.textContent = isFit ? "Fit" : "100%";

    if (hasBeats) {
      rt.dockCountEl!.textContent = (rt.activeBeatIdx + 1) + " / " + rt.beatItems.length;
      rt.dockPrevBtn!.disabled = rt.activeBeatIdx <= 0;
      rt.dockNextBtn!.disabled = rt.activeBeatIdx >= rt.beatItems.length - 1;
    } else if (spec.nodes.length) {
      var nIdx = spec.nodes.findIndex(function (n) { return n.id === rt.activeNodeId; });
      rt.dockCountEl!.textContent = (nIdx >= 0 ? (nIdx + 1) : "–") + " / " + spec.nodes.length;
      rt.dockPrevBtn!.disabled = false;
      rt.dockNextBtn!.disabled = false;
    }
  }

  function setCamMode(nextMode: string, animate: boolean) {
    var m = nextMode === "fit" ? "fit" : "100";
    if (rt.camMode === m) return;
    rt.camMode = m;
    rebuildMinimap();
    syncDockControls();
    if (rt.camMode === "fit") {
      applyFitOverview(animate);
    } else {
      var focused = rt.getFocusedIds();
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
    if ((!rt.overflows || rt.camMode !== "100") && !(rt.focusedMode && rt.camMode === "zoom")) {
      if (rt.activeNodeId && !hasBeats && (!useDetailPanel || shell.clientWidth < 860)) {
        selectNode("", false);
      }
      return;
    }
    drag = { sx: ev.clientX, sy: ev.clientY, tx: rt.cam.tx, ty: rt.cam.ty, moved: false };
    viewport.classList.add("wsv-panning");
    viewport.setPointerCapture(ev.pointerId);
  });
  viewport.addEventListener("pointermove", function (ev) {
    if (!drag) return;
    var dx = ev.clientX - drag.sx, dy = ev.clientY - drag.sy;
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
      drag.moved = true;
      rt.manuallyPanned = true;
    }
    rt.cam.tx = drag.tx + dx;
    rt.cam.ty = drag.ty + dy;
    applyCam(false);
  });
  function endDrag(ev: PointerEvent) {
    if (!drag) return;
    var wasMoved = drag.moved;
    drag = null;
    viewport.classList.remove("wsv-panning");
    try { viewport.releasePointerCapture(ev.pointerId); } catch (e) { /* noop */ }
    if (!wasMoved && rt.activeNodeId && !hasBeats && (!useDetailPanel || shell.clientWidth < 860)) {
      selectNode("", false);
    }
  }
  viewport.addEventListener("pointerup", endDrag);
  viewport.addEventListener("pointercancel", endDrag);

  function zoomCamera(factor: number, x: number, y: number) {
    var k = Math.max(.1, Math.min(8, rt.cam.k * factor)), ratio = k / rt.cam.k;
    rt.cam.tx = x - (x - rt.cam.tx) * ratio;
    rt.cam.ty = y - (y - rt.cam.ty) * ratio;
    rt.cam.k = k;
    rt.camMode = "zoom";
    rebuildMinimap();
    syncDockControls();
    applyCam(false);
  }
  viewport.addEventListener("wheel", function (ev) {
    if (!rt.focusedMode) return;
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
    var vbW = rt.worldSize.w + 20, vbH = rt.worldSize.h + 20;
    var scale = Math.min(r.width / vbW, r.height / vbH);
    var offX = (r.width - vbW * scale) / 2;
    var offY = (r.height - vbH * scale) / 2;
    var wx = ((ev.clientX - r.left) - offX) / scale - 10;
    var wy = ((ev.clientY - r.top) - offY) / scale - 10;
    rt.manuallyPanned = true;
    rt.cam.tx = viewport.clientWidth / 2 - wx * rt.cam.k;
    rt.cam.ty = viewport.clientHeight / 2 - wy * rt.cam.k;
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
      if (rt.focusedMode) { rt.camMode = "100"; rebuildMinimap(); syncDockControls(); fitAll(true); return; }
      var focused = rt.getFocusedIds();
      if (focused.length) focusCameraOn(focused, true);
      else fitAll(true);
    } else if (act === "zoom") {
      var fallback = function () { openZoomPreview(world, rt.worldSize.w, rt.worldSize.h, spec.attrs.title || "다이어그램 정적 확대"); };
      if (global.parent && global.parent !== global && typeof global.wbDocExpandDiagram === "function") {
        global.wbDocExpandDiagram({
          diagramIndex: Array.prototype.indexOf.call(doc.querySelectorAll(".wsv-canvas-shell"), shell),
          state: Object.assign(Object.create(null), state), activeNodeId: rt.activeNodeId,
          activeSceneIndex: rt.activeSceneIdx, activeBeatIndex: rt.activeBeatIdx, title: spec.attrs.title || ""
        }, fallback);
      } else fallback();
    } else if (act === "fit") {
      setCamMode("fit", true);
    } else if (act === "in" || act === "out") {
      zoomCamera(act === "in" ? 1.25 : .8, viewport.clientWidth / 2, viewport.clientHeight / 2);
    }
  });

  const detail = attachCanvasDetail(rt);
  Object.assign(rt, detail);
  attachCanvasLayout(rt, detail);
  return shell;
}
