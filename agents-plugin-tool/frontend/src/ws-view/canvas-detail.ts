import type { CanvasRuntime, CanvasDetailApi } from "./canvas.ts";
import type { ViewNodeSpec } from "./types.ts";
import { isChipEvent, toneClass } from "./sanitize.ts";
import { isZoomOverlayOpen } from "./zoom.ts";

export function attachCanvasDetail(rt: CanvasRuntime): CanvasDetailApi {
  const { spec, flow, declared, hasBeats, useDetailPanel, reducedMotion, shell, main,
    sceneBar, slotLayer, minimapEl, glassPop, sideSheet, beatKeys, choose } = rt;
  const { doc, global, compileHtmlFragment } = rt.deps;
  // ---- Scene Lens Bar (<v:scene>) ----
  var sceneBtns = spec.scenes.map(function (sc, idx) {
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "wsv-scene-btn";
    btn.textContent = sc.label;
    btn.addEventListener("click", function () {
      rt.activeSceneIdx = idx;
      choose?.("scene", sc.label);
      if (!sc.focus.includes(rt.activeNodeId)) rt.selectNode("", true);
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
      rt.selectNode("", true);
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
        rt.selectNode(prev.id, true);
      });
      nextBtn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        var next = detailNodes[(curIdx + 1) % detailNodes.length]!;
        rt.selectNode(next.id, true);
      });
      foot.appendChild(prevBtn); foot.appendChild(idxLbl); foot.appendChild(nextBtn);
      card.appendChild(foot);
    }

    return card;
  }

  function positionGlassPopover() {
    if (!useDetailPanel || !glassPop || glassPop.hidden || !rt.activeNodeId) return;
    // Read one geometry snapshot, then write the final position.
    var b = rt.nodeBoxMap[rt.activeNodeId];
    var mw = main.clientWidth, mh = main.clientHeight;
    var pw = glassPop.offsetWidth || 300, ph = glassPop.offsetHeight || 160;
    var mmw = minimapEl.hidden ? 0 : minimapEl.offsetWidth;
    var mmh = minimapEl.hidden ? 0 : minimapEl.offsetHeight;
    if (mw < 40 || mh < 40) return;
    var gap = 10, pad = 12;
    var nx = b ? rt.cam.tx + b.x * rt.cam.k : mw / 2;
    var ny = b ? rt.cam.ty + b.y * rt.cam.k : 0;
    var nw = b ? b.w * rt.cam.k : 0, nh = b ? b.h * rt.cam.k : 0;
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
    var found = detailNodes.find(function (n) { return n.id === rt.activeNodeId; });
    var wasOpen = shell.getAttribute("data-detail-open") === "true";
    if (!found) {
      shell.setAttribute("data-detail-open", "false");
      glassPop.setAttribute("data-ws-open", "false");
      glassPop.hidden = true;
      if (sideSheet && mountedDetailId) sideSheet.replaceChildren();
      mountedDetailId = "";
      if (wasOpen) global.requestAnimationFrame(function () { rt.fitAll(true); });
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

  rt.dockPrevBtn = navDock.querySelector<HTMLButtonElement>('[data-dock="prev"]')!;
  rt.dockNextBtn = navDock.querySelector<HTMLButtonElement>('[data-dock="next"]')!;
  rt.dockFitBtn = navDock.querySelector<HTMLButtonElement>('[data-dock="fit"]')!;
  rt.dockCountEl = navDock.querySelector<HTMLElement>(".wsv-dock-count")!;
  var dotsWrap = navDock.querySelector<HTMLElement>(".wsv-story-dots")!;

  function stepNavigation(delta: number) {
    if (hasBeats) {
      var nextBeat = Math.max(0, Math.min(rt.beatItems.length - 1, rt.activeBeatIdx + delta));
      if (nextBeat !== rt.activeBeatIdx) selectBeat(nextBeat, true);
      return;
    }
    if (!spec.nodes.length) return;
    var curIdx = spec.nodes.findIndex(function (n) { return n.id === rt.activeNodeId; });
    var targetIdx;
    if (curIdx < 0) targetIdx = delta > 0 ? 0 : spec.nodes.length - 1;
    else targetIdx = (curIdx + delta + spec.nodes.length) % spec.nodes.length;
    rt.selectNode(spec.nodes[targetIdx]!.id, true);
  }

  rt.dockPrevBtn.addEventListener("click", function (ev) { ev.stopPropagation(); stepNavigation(-1); });
  rt.dockNextBtn.addEventListener("click", function (ev) { ev.stopPropagation(); stepNavigation(1); });
  rt.dockFitBtn.addEventListener("click", function (ev) {
    ev.stopPropagation();
    rt.setCamMode(rt.camMode === "fit" ? "100" : "fit", true);
  });

  // ---- Integrated <v:beat> 2D Camera Scrollytelling ----
  var beatRail: HTMLDivElement | null = null;
  var suppressScrollUntil = 0;

  if (hasBeats) {
    dotsWrap.hidden = false;

    beatRail = doc.createElement("div");
    beatRail.className = "wsv-beat-rail";
    beatRail.setAttribute("tabindex", "0");
    shell.appendChild(beatRail);

    rt.beatItems = spec.beats.map(function (b, idx) {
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
      if (performance.now() < suppressScrollUntil || !rt.beatItems.length) return;
      var rr = beatRail!.getBoundingClientRect();
      if (rr.height < 40) return;
      var chosen = 0;
      if (beatRail!.scrollTop <= 8) chosen = 0;
      else if (beatRail!.scrollTop + beatRail!.clientHeight >= beatRail!.scrollHeight - 8) chosen = rt.beatItems.length - 1;
      else {
        var focalY = rr.top + rr.height * 0.34;
        var best = Infinity;
        rt.beatItems.forEach(function (bi, i) {
          var r = bi.el.getBoundingClientRect();
          var dist = Math.abs((r.top + r.height * 0.5) - focalY);
          if (dist < best) { best = dist; chosen = i; }
        });
      }
      if (chosen !== rt.activeBeatIdx) {
        rt.activeBeatIdx = chosen;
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
    } else if (hasBeats && ev.key === "ArrowDown" && rt.activeBeatIdx < rt.beatItems.length - 1) {
      ev.preventDefault();
      selectBeat(rt.activeBeatIdx + 1, true);
    } else if (hasBeats && ev.key === "ArrowUp" && rt.activeBeatIdx > 0) {
      ev.preventDefault();
      selectBeat(rt.activeBeatIdx - 1, true);
    } else if ((ev.key === "f" || ev.key === "F") && !t!.closest("pre, code")) {
      ev.preventDefault();
      rt.setCamMode(rt.camMode === "fit" ? "100" : "fit", true);
    }
  });

  function selectBeat(idx: number, scrollRail: boolean) {
    rt.activeBeatIdx = Math.max(0, Math.min(rt.beatItems.length - 1, idx));
    choose?.("beat", beatKeys[rt.activeBeatIdx]!);
    if (scrollRail && beatRail && rt.beatItems[rt.activeBeatIdx]) {
      suppressScrollUntil = performance.now() + 520;
      var bi = rt.beatItems[rt.activeBeatIdx]!;
      var rr = beatRail.getBoundingClientRect(), br = bi.el.getBoundingClientRect();
      var target = Math.max(0, (br.top - rr.top + beatRail.scrollTop) - Math.round(rr.height * 0.24));
      if (rt.activeBeatIdx === 0) target = 0;
      beatRail.scrollTo({ top: target, behavior: reducedMotion ? "auto" : "smooth" });
    }
    refreshFocusState(true);
  }

  // ---- Unified Focus, Edge Flow Animation & Camera Framing ----
  function authoredFocusIds() {
    if (hasBeats && rt.beatItems[rt.activeBeatIdx]) return rt.beatItems[rt.activeBeatIdx]!.spec.focus;
    if (rt.activeNodeId) return [rt.activeNodeId];
    if (rt.activeSceneIdx >= 0 && spec.scenes[rt.activeSceneIdx]) return spec.scenes[rt.activeSceneIdx]!.focus;
    return [];
  }

  function getFocusedIds() {
    return authoredFocusIds().filter(function (id) { return !!rt.nodeBoxMap[id]; });
  }

  function updateEdgeClasses() {
    var focused = getFocusedIds();
    var hasFocus = focused.length > 0;
    rt.edges.forEach(function (e) {
      var isHover = !!(rt.hoveredNodeId && (e.from === rt.hoveredNodeId || e.to === rt.hoveredNodeId));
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
      btn.setAttribute("data-ws-active", (!rt.activeNodeId && i === rt.activeSceneIdx) ? "true" : "false");
    });

    // Tile active & 0.60 dim states
    Object.keys(rt.tileMap).forEach(function (id) {
      var entry = rt.tileMap[id]!;
      var isAct = focused.indexOf(id) !== -1;
      entry.tileEl.setAttribute("data-ws-active", isAct ? "true" : "false");
      entry.itemEl.classList.toggle("wsv-slot-dim", hasFocus && !isAct);
    });

    Object.keys(rt.nativeTargets).forEach(function (id) {
      var entry = rt.nativeTargets[id]!, active = focused.indexOf(id) !== -1;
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
    if (hasBeats && rt.beatItems.length) {
      rt.beatItems.forEach(function (bi, i) {
        bi.el.setAttribute("data-ws-active", i === rt.activeBeatIdx ? "true" : "false");
        bi.dot.setAttribute("data-ws-active", i === rt.activeBeatIdx ? "true" : "false");
      });
    }
    rt.syncDockControls();

    updateEdgeClasses();
    rt.syncMinimapActiveNodes();
    renderDetailViews();

    if (moveCamera) {
      if (rt.camMode === "fit") rt.applyFitOverview(true);
      else if (focused.length) rt.focusCameraOn(focused, true);
      else rt.fitAll(true);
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
        var beatMatch = rt.beatItems.findIndex(function (bi) { return bi.spec.focus.indexOf(n.id) !== -1; });
        if (beatMatch !== -1) selectBeat(beatMatch, true);
      } else {
        rt.selectNode((rt.activeNodeId === n.id) ? "" : n.id, true);
      }
    }

    tile.addEventListener("mouseenter", function () { rt.hoveredNodeId = n.id; updateEdgeClasses(); });
    tile.addEventListener("mouseleave", function () { rt.hoveredNodeId = ""; updateEdgeClasses(); });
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
    rt.tileMap[n.id] = { spec: n, itemEl: item, tileEl: tile, detailEl: detailEl, hostG: null };
  });

  return { getFocusedIds, positionGlassPopover, refreshFocusState, selectBeat };
}
