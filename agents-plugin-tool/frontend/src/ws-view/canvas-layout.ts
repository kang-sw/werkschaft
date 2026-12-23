import type { CanvasRuntime, CanvasDetailApi, TileEntry } from "./canvas.ts";
import type { MermaidConfig } from "./types.ts";
import { buildMermaidConfig, enqueueMermaid, getSharedMermaid, isDarkTheme, nextMermaidSeq, resolvePalette, viewT } from "./i18n-theme.ts";
import { findNodeHost, parseEdgeEndpoints, prepareMermaidSource } from "./mermaid-helpers.ts";
import { isChipEvent } from "./sanitize.ts";
import { isZoomOverlayOpen } from "./zoom.ts";

export function attachCanvasLayout(rt: CanvasRuntime, detail: CanvasDetailApi): void {
  const { spec, deps, type, flow, declared, warnedIds, targetIds, hasBeats,
    useDetailPanel, autoHeight, shell, camBar, viewport, world, svgHost, slotLayer,
    measureHost, diagramKey } = rt;
  const { doc, global, cleanups, popovers, mermaidControllers, termController, hydrateViewMath } = deps;
  var knownNodeIds = Array.from(declared);
  var renderPending = false;
  var isRendering = false;
  var degenerateRetries = 0;
  var heightSettleRetries = 0;
  var tileCheckRaf = 0;

  // Hide tile overlay until a non-degenerate Mermaid layout positions every node
  slotLayer.style.visibility = "hidden";

  function measureFlowTiles() {
    if (!flow || !measureHost) return false;
    var ids = Object.keys(rt.tileMap);
    if (!ids.length) return false;
    // Hydrate any unhydrated math inside flowchart tiles before measuring.
    hydrateViewMath(slotLayer);
    measureHost.replaceChildren();
    var probes: Array<{ entry: TileEntry; targetW: number; clone: HTMLDivElement }> = [];
    // Batch all DOM writes before layout reads.
    ids.forEach(function (id) {
      var entry = rt.tileMap[id]!;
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
    if (!flow || !rt.hasValidRender || isRendering || heightSettleRetries >= 3 || tileCheckRaf) return;
    tileCheckRaf = global.requestAnimationFrame(function () {
      tileCheckRaf = 0;
      if (!rt.hasValidRender || isRendering || !hasUsableLayout() || heightSettleRetries >= 3) return;
      var grew = false;
      Object.keys(rt.tileMap).forEach(function (id) {
        var entry = rt.tileMap[id]!;
        var box = rt.nodeBoxMap[id];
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
    if (!flow || Object.keys(rt.tileMap).length <= 1) return false;
    var ids = Object.keys(rt.nodeBoxMap);
    if (ids.length < Object.keys(rt.tileMap).length) return true;
    if (rt.worldSize.w < 120 || rt.worldSize.h < 40) return true;
    for (var i = 0; i < ids.length; i++) {
      var a = rt.nodeBoxMap[ids[i]!]!;
      var ax = a.x + a.w / 2, ay = a.y + a.h / 2;
      for (var j = i + 1; j < ids.length; j++) {
        var b = rt.nodeBoxMap[ids[j]!]!;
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
    rt.worldSize.w = w;
    rt.worldSize.h = h;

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

    rt.nodeBoxMap = Object.create(null);
    rt.nativeTargets = Object.create(null);
    targetIds.forEach(function (id) {
      var hostG = findNodeHost(svg, id, type), entry = rt.tileMap[id];
      if (!hostG) {
        if (!warnedIds.has(id)) { warnedIds.add(id); console.warn("ws:view unresolved target: " + id); }
        return;
      }
      var shape = hostG.querySelector("rect.label-container, rect.basic, polygon.label-container") || hostG;
      var r = shape.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) return;
      var box = { x: r.left - wr.left, y: r.top - wr.top, w: r.width, h: r.height };
      rt.nodeBoxMap[id] = box;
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
            var idx = rt.beatItems.findIndex(function (bi) { return bi.spec.focus.indexOf(id) !== -1; });
            if (idx >= 0) detail.selectBeat(idx, true);
          } else { rt.selectNode(rt.activeNodeId === id ? "" : id, true); }
        }
        hostG.addEventListener("click", activate);
        hostG.addEventListener("keydown", function (event) { var ev = event as KeyboardEvent; if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); activate(ev); } });
        var shapes = hostG.matches("rect, polygon, path, circle, ellipse") ? [hostG] : Array.from(hostG.querySelectorAll("rect, polygon, path, circle, ellipse"));
        rt.nativeTargets[id] = { el: hostG, active: false, shapes: shapes.map(function (el) {
          return { el: el as SVGElement, fillable: getComputedStyle(el).fill !== "none",
            values: ["stroke", "stroke-width", "fill"].map(function (key) { return (el as SVGElement).style.getPropertyValue(key); }),
            priority: ["stroke", "stroke-width", "fill"].map(function (key) { return (el as SVGElement).style.getPropertyPriority(key); }) };
        }) };
      }
    });

    var needsHeightRelayout = false;
    if (flow) {
      Object.keys(rt.tileMap).forEach(function (id) {
        var entry = rt.tileMap[id]!, box = rt.nodeBoxMap[id];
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
    rt.edges = [];
    Array.prototype.forEach.call(svg.querySelectorAll('path[data-edge="true"], path.flowchart-link'), function (p: Element) {
      var ep = parseEdgeEndpoints(p.getAttribute("data-id") || p.id, knownNodeIds);
      if (ep) rt.edges.push({ path: p, from: ep.from, to: ep.to });
    });

    slotLayer.style.visibility = "";
    rt.hasValidRender = true;
    // Native diagrams can only resolve authored targets after Mermaid's
    // first successful layout, including diagrams inside initially hidden tabs.
    if (rt.restoredNode && !Object.hasOwn(rt.nodeBoxMap, rt.activeNodeId)) {
      rt.activeNodeId = spec.attrs.active || "";
      deps.continuity?.invalidate("node", diagramKey);
    }
    rt.restoredNode = false;
    degenerateRetries = 0;

    if (autoHeight && !rt.focusedMode) {
      var pad = rt.computePadding();
      var naturalH = Math.ceil(rt.worldSize.h) + pad.top + pad.bottom + 32;
      var nextH = Math.max(hasBeats ? 440 : 360, Math.min(720, naturalH));
      if (nextH !== rt.canvasH) {
        rt.canvasH = nextH;
        shell.style.setProperty("--wsv-canvas-h", rt.canvasH + "px");
      }
    }
    // Consume our own height resize before observers run. Minimap and camera
    // must use the resolved viewport, including subsequent card-growth passes.
    lastW = viewport.clientWidth;
    lastH = viewport.clientHeight;
    rt.rebuildMinimap();
    detail.refreshFocusState(false);
    var initFocus = detail.getFocusedIds();
    if (rt.camMode === "fit") rt.applyFitOverview(false);
    else if (initFocus.length) rt.focusCameraOn(initFocus, false);
    else rt.fitAll(false);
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
    if ((!rt.hasValidRender || renderPending) && degenerateRetries < 3) {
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
      rt.rebuildMinimap();
      var curFocus = detail.getFocusedIds();
      if (rt.camMode === "fit") rt.applyFitOverview(true);
      else if (curFocus.length) rt.focusCameraOn(curFocus, true);
      else rt.fitAll(true);
      if (useDetailPanel) detail.positionGlassPopover();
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
    var tileIds = Object.keys(rt.tileMap);
    if (tileIds.length) {
      var tileRo = new ResizeObserver(function (entries) {
        if (!rt.hasValidRender || isRendering || heightSettleRetries >= 3) return;
        for (var i = 0; i < entries.length; i++) {
          var el = entries[i]!.target as HTMLElement;
          var id = el.getAttribute("data-node-id");
          var box = id && rt.nodeBoxMap[id];
          if (!box) continue;
          var h = Math.ceil(Math.max(el.scrollHeight || 0, el.offsetHeight || 0));
          if (h > box.h + 2) {
            scheduleTileHeightCheck();
            return;
          }
        }
      });
      tileIds.forEach(function (id) { tileRo.observe(rt.tileMap[id]!.tileEl); });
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
      if (!rt.hasValidRender && hasUsableLayout()) renderDiagram();
      else if (rt.hasValidRender && hasUsableLayout()) {
        if (isDegenerateLayout() && degenerateRetries < 3) {
          rt.hasValidRender = false;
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
    if (!ev.defaultPrevented && shell.contains(doc.activeElement) && !isZoomOverlayOpen() && ev.key === "Escape" && rt.activeNodeId && !hasBeats) {
      ev.preventDefault();
      rt.selectNode("", true);
    }
  }
  doc.addEventListener("keydown", onEsc);
  cleanups.push(function () { doc.removeEventListener("keydown", onEsc); });

  mermaidControllers.push({ el: shell, render: renderDiagram, focus: function (snapshot) {
    rt.focusedMode = true;
    heightSettleRetries = 0;
    rt.activeNodeId = typeof snapshot.activeNodeId === "string" ? snapshot.activeNodeId : "";
    rt.activeSceneIdx = Number.isInteger(snapshot.activeSceneIndex) && spec.scenes[snapshot.activeSceneIndex!] ? snapshot.activeSceneIndex! : (spec.scenes.length ? 0 : -1);
    rt.activeBeatIdx = Number.isInteger(snapshot.activeBeatIndex) && spec.beats[snapshot.activeBeatIndex!] ? snapshot.activeBeatIndex! : (hasBeats ? 0 : -1);
    var expand = camBar.querySelector<HTMLButtonElement>('[data-cam="zoom"]')!;
    expand.textContent = "⤡";
    expand.title = viewT("js.wb.view.cam.exit_fullscreen");
    expand.setAttribute("aria-label", expand.title);
    rt.camMode = "fit";
    detail.refreshFocusState(false);
    rt.rebuildMinimap();
    rt.fitAll(false);
    rt.focusShell();
    return renderDiagram();
  } });
}
