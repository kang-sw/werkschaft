(function () {
  "use strict";

  // Exact icon geometry mirrored from repository sources:
  // - list, zap, plus: agents-plugin-tool/internal/wsdashboard/assets/lucide/icons/{list,zap,plus}.svg
  // - workpanel, ticketmap, git: inline SYS_META SVGs in cards-gallery.js
  //   (note: workpanel matches layout-grid.svg with rx="1.2"; git-graph.svg/git-branch.svg are not vendored)
  // - st-impl: agents-plugin-tool/internal/wswhiteboard/assets/sprite.svg (#i-st-impl)
  var ICONS = {
    stImpl: {
      vb: "0 0 16 16",
      body: '<circle cx="8" cy="9.1" r="4.9"/><path d="M8 6.6v2.5l1.7 1.1M6.3 2.2h3.4M8 2.2v2"/>'
    },
    list: {
      vb: "0 0 24 24",
      body: '<path d="M3 5h.01"/><path d="M3 12h.01"/><path d="M3 19h.01"/><path d="M8 5h13"/><path d="M8 12h13"/><path d="M8 19h13"/>'
    },
    zap: {
      vb: "0 0 24 24",
      body: '<path d="M4 14a1 1 0 0 1-.78-1.63l9.9-10.2a.5.5 0 0 1 .86.46l-1.92 6.02A1 1 0 0 0 13 10h7a1 1 0 0 1 .78 1.63l-9.9 10.2a.5.5 0 0 1-.86-.46l1.92-6.02A1 1 0 0 0 11 14z"/>'
    },
    plus: {
      vb: "0 0 24 24",
      body: '<path d="M5 12h14"/><path d="M12 5v14"/>'
    },
    workpanel: {
      vb: "0 0 24 24",
      body: '<rect x="3" y="3" width="7" height="7" rx="1.2"/><rect x="14" y="3" width="7" height="7" rx="1.2"/><rect x="14" y="14" width="7" height="7" rx="1.2"/><rect x="3" y="14" width="7" height="7" rx="1.2"/>'
    },
    ticketmap: {
      vb: "0 0 24 24",
      body: '<circle cx="12" cy="5" r="2.2"/><circle cx="5.5" cy="18" r="2.2"/><circle cx="18.5" cy="18" r="2.2"/><path d="M10.9 6.9 6.6 16.1M13.1 6.9l4.3 9.2M7.7 18h8.6"/>'
    },
    git: {
      vb: "0 0 24 24",
      body: '<line x1="6" y1="3" x2="6" y2="15"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/>'
    }
  };

  var PRESETS = {
    "1x-rec": { label: "1x 권장", globalPx: 16, sysPx: 16, pagePx: 16, stroke: 1.75 },
    "1x-bal": { label: "1x 균형", globalPx: 16, sysPx: 16, pagePx: 16, stroke: 1.65 },
    "2x-ret": { label: "2x Retina", globalPx: 14, sysPx: 14, pagePx: 14, stroke: 1.8 },
    "cur":    { label: "현재", globalPx: 13, sysPx: 14, pagePx: 14, stroke: 1.8 }
  };

  var RING_LABELS = {
    thin1: "1px 톤 링",
    sys2: "2px 시스템 통일",
    none: "무테두리 채움"
  };

  var PLUS_LABELS = {
    cur: "1.5px 점선 + 텍스트",
    solid: "1px 실선 + SVG +",
    "svg-dash": "SVG 점선 + SVG +"
  };

  var state = {
    theme: "dark",
    scaleOff: "on",
    globalRing: "thin1",
    iconPreset: "1x-rec",
    plusMode: "solid",
    showInspect: true,
    showGrid: true
  };

  var STATE_DEFS = [
    {
      id: "rest",
      name: "(1) 기본 · Rest",
      sub: "비활성 · 마우스 미접촉"
    },
    {
      id: "hover-active",
      name: "(2) Hover · 툴팁 · 활성",
      sub: "Task Manager 활성 + hover",
      activeKind: "tasks",
      hoverKind: "tasks",
      pinnedTip: { title: "작업 관리자", sub: "Task Manager" }
    },
    {
      id: "focus",
      name: "(3) 키보드 Focus-Visible",
      sub: "Workpanel 포커스",
      focusSys: "workpanel"
    }
  ];

  function svgEl(iconKey, cls) {
    var def = ICONS[iconKey];
    return '<svg class="' + cls + '" viewBox="' + def.vb + '" aria-hidden="true">' + def.body + '</svg>';
  }

  function buildPlusContent(variant, plusMode) {
    if (variant === "before" || plusMode === "cur") {
      return "+";
    }
    var ring = plusMode === "svg-dash"
      ? '<svg class="gal-empty-ring" viewBox="0 0 22 22" aria-hidden="true">' +
          '<circle cx="11" cy="11" r="10.5" fill="none" stroke="currentColor" stroke-width="1" stroke-dasharray="2.4 2.2" stroke-linecap="round"/>' +
        '</svg>'
      : "";
    return ring + svgEl("plus", "gal-plus-svg");
  }

  function buildRailHTML(variant, stDef) {
    var tasksActive = stDef.activeKind === "tasks";
    var tasksHover = stDef.hoverKind === "tasks";
    var wpFocus = stDef.focusSys === "workpanel";

    var plusInner = buildPlusContent(variant, state.plusMode);

    var pinnedPop = stDef.pinnedTip
      ? '<div class="gal-pop is-pinned" data-mode="pill" data-side="right" role="tooltip">' +
          '<div class="gal-pop-body">' +
            '<div class="gal-pop-pill">' +
              '<span class="gal-pop-pill-text">' + stDef.pinnedTip.title + '</span>' +
              '<span class="gal-pop-sys-sub">' + stDef.pinnedTip.sub + '</span>' +
            '</div>' +
          '</div>' +
        '</div>'
      : "";

    return (
      '<div class="mk-rail-anchor">' +
        '<aside class="bgal-mock" aria-label="' + variant + ' ' + stDef.name + '">' +
          '<div class="gal-rail" role="navigation">' +
            '<div class="gal-rzone up" aria-hidden="true">▲</div>' +
            '<div class="gal-dots">' +
              '<span class="gal-dot-wrap">' +
                '<button type="button" class="gal-dot page" data-count="1" data-tip-title="1: 구현 중인 토픽" data-tip-sub="Page 1 · #i-st-impl">' +
                  svgEl("stImpl", "gal-dot-icon d-gal-impl") +
                '</button>' +
              '</span>' +
              '<button type="button" class="gal-dot empty" data-tip-title="새 페이지" data-tip-sub="여기에 드롭해 고정">' +
                plusInner +
              '</button>' +
              '<span class="gal-sep" role="separator" aria-orientation="horizontal"></span>' +
              '<div class="gal-group-global" role="group" aria-label="전역 패널">' +
                '<span class="gal-dot-wrap gal-dot-wrap-global">' +
                  '<button type="button" class="gal-dot global" data-kind="tracker" data-tip-title="트래커" data-tip-sub="Tracker · list">' +
                    svgEl("list", "gal-dot-icon card") +
                  '</button>' +
                '</span>' +
                '<span class="gal-dot-wrap gal-dot-wrap-global">' +
                  '<button type="button" class="gal-dot global' +
                    (tasksActive ? " active on" : "") +
                    (tasksHover ? " is-hover" : "") +
                    '" data-kind="tasks" data-tip-title="작업 관리자" data-tip-sub="Task Manager · zap">' +
                    svgEl("zap", "gal-dot-icon card") +
                  '</button>' +
                '</span>' +
              '</div>' +
              '<span class="gal-sep gal-sep-sys" role="separator" aria-orientation="horizontal"></span>' +
              '<div class="gal-group-sys" role="group" aria-label="시스템 페이지">' +
                '<button type="button" class="gal-dot sys' + (wpFocus ? " is-focus" : "") + '" data-sys="workpanel" data-tip-title="Workpanel" data-tip-sub="Todo · Agenda · Notes">' +
                  svgEl("workpanel", "gal-dot-icon") +
                '</button>' +
                '<button type="button" class="gal-dot sys" data-sys="ticketmap" data-tip-title="Ticket Map" data-tip-sub="Hierarchy · Graph">' +
                  svgEl("ticketmap", "gal-dot-icon") +
                '</button>' +
                '<button type="button" class="gal-dot sys" data-sys="git" data-tip-title="Git" data-tip-sub="Graph · Diff · Worktrees">' +
                  svgEl("git", "gal-dot-icon") +
                '</button>' +
              '</div>' +
            '</div>' +
            '<div class="gal-rzone down" aria-hidden="true">▼</div>' +
          '</div>' +
        '</aside>' +
        pinnedPop +
      '</div>'
    );
  }

  function renderColumn(containerId, variant) {
    var host = document.getElementById(containerId);
    if (!host) return;
    host.innerHTML = STATE_DEFS.map(function (stDef) {
      var stageCls = "mk-state-stage" + (stDef.pinnedTip ? " has-pinned-pop" : "");
      return (
        '<div class="mk-state-cell" data-state-id="' + stDef.id + '">' +
          '<div class="mk-state-hd">' +
            '<span class="mk-state-name">' + stDef.name + '</span>' +
            '<span class="mk-state-sub">' + stDef.sub + '</span>' +
          '</div>' +
          '<div class="' + stageCls + '">' +
            buildRailHTML(variant, stDef) +
          '</div>' +
        '</div>'
      );
    }).join("");

    // Align pinned tooltip vertically with the Task Manager button center
    host.querySelectorAll(".mk-rail-anchor").forEach(function (anchor) {
      var pop = anchor.querySelector(".gal-pop.is-pinned");
      var target = anchor.querySelector('.gal-dot.global[data-kind="tasks"]');
      if (!pop || !target) return;
      var ar = anchor.getBoundingClientRect();
      var tr = target.getBoundingClientRect();
      if (ar.height > 0 && tr.height > 0) {
        pop.style.setProperty("--pin-top", Math.round(tr.top - ar.top + tr.height / 2) + "px");
      }
    });
  }

  function renderSpecBar() {
    var el = document.getElementById("after-spec");
    if (!el) return;
    var p = PRESETS[state.iconPreset];
    var scaleTxt = state.scaleOff === "on" ? "none" : "1.08 / 1.06";
    el.innerHTML =
      '<span class="mk-spec-item"><span class="mk-spec-k">transform:</span> ' + scaleTxt + '</span>' +
      '<span class="mk-spec-item"><span class="mk-spec-k">global ring:</span> ' + RING_LABELS[state.globalRing] + '</span>' +
      '<span class="mk-spec-item"><span class="mk-spec-k">icon (global/sys/page):</span> ' + p.globalPx + '/' + p.sysPx + '/' + p.pagePx + 'px · stroke ' + p.stroke + '</span>' +
      '<span class="mk-spec-item"><span class="mk-spec-k">+ button:</span> ' + PLUS_LABELS[state.plusMode] + '</span>';
  }

  function updateDpr() {
    var pill = document.getElementById("dpr-pill");
    var txt = document.getElementById("dpr-text");
    if (!pill || !txt) return;
    var dpr = window.devicePixelRatio || 1;
    var pct = Math.round(dpr * 100);
    var is1x = Math.abs(dpr - 1) < 0.01;
    pill.classList.toggle("is-warn", !is1x);
    txt.textContent = is1x
      ? "배율: 1.00x (100% 정확)"
      : "배율: " + dpr.toFixed(2) + "x (" + pct + "%) — 100% 권장";
  }

  // Dynamic hover tooltip (.gal-pop) across ALL 6 rails
  var livePop = document.getElementById("live-pop");
  var livePopTitle = document.getElementById("live-pop-title");
  var livePopSub = document.getElementById("live-pop-sub");
  var activeYielded = null;

  function showLivePop(dot) {
    if (!livePop || !dot) return;
    var anchor = dot.closest(".mk-rail-anchor");
    var pinned = anchor && anchor.querySelector(".gal-pop.is-pinned");
    if (pinned) {
      if (activeYielded && activeYielded !== pinned) activeYielded.classList.remove("is-yielded");
      pinned.classList.add("is-yielded");
      activeYielded = pinned;
    }
    livePopTitle.textContent = dot.getAttribute("data-tip-title") || "";
    livePopSub.textContent = dot.getAttribute("data-tip-sub") || "";
    livePop.hidden = false;

    var r = dot.getBoundingClientRect();
    var pr = livePop.getBoundingClientRect();
    var gap = 10;
    var vw = window.innerWidth || 1200;
    var vh = window.innerHeight || 800;
    var x = r.right + gap;
    if (x + pr.width > vw - 8) x = Math.max(8, r.left - gap - pr.width);
    var cy = r.top + r.height / 2;
    var y = Math.max(8, Math.min(vh - pr.height - 8, cy - pr.height / 2));
    var caretY = Math.max(10, Math.min(pr.height - 10, cy - y));
    livePop.style.transform = "translate3d(" + Math.round(x) + "px," + Math.round(y) + "px,0)";
    livePop.style.setProperty("--caret-y", Math.round(caretY) + "px");
  }

  function hideLivePop() {
    if (livePop) livePop.hidden = true;
    if (activeYielded) {
      activeYielded.classList.remove("is-yielded");
      activeYielded = null;
    }
  }

  document.addEventListener("pointerover", function (e) {
    var dot = e.target.closest && e.target.closest(".bgal-mock .gal-dot");
    if (dot) showLivePop(dot);
  });

  document.addEventListener("pointerout", function (e) {
    var dot = e.target.closest && e.target.closest(".bgal-mock .gal-dot");
    if (!dot) return;
    var rel = e.relatedTarget;
    if (rel && rel.closest && rel.closest(".bgal-mock .gal-dot") === dot) return;
    hideLivePop();
  });

  document.addEventListener("focusin", function (e) {
    var dot = e.target.closest && e.target.closest(".bgal-mock .gal-dot");
    if (dot) showLivePop(dot);
  });

  document.addEventListener("focusout", function (e) {
    var dot = e.target.closest && e.target.closest(".bgal-mock .gal-dot");
    if (dot) hideLivePop();
  });

  // ============================================================================
  // 4x Crisp Nearest-Neighbor Pixel Inspection Canvas
  // Renders a 24x24 CSS-pixel patch at true 1x onto an offscreen canvas, then
  // blits at 4x (96x96) with imageSmoothingEnabled = false + optional pixel grid.
  // ============================================================================
  function getPalette() {
    var cs = getComputedStyle(document.documentElement);
    return {
      bg: cs.getPropertyValue("--wb-bg").trim() || "#141518",
      card: cs.getPropertyValue("--wb-card").trim() || "#1e2024",
      muted: cs.getPropertyValue("--wb-muted").trim() || "#2b2d32",
      fg: cs.getPropertyValue("--wb-fg").trim() || "#e7e7e4",
      mutedFg: cs.getPropertyValue("--wb-muted-fg").trim() || "#a2a6ad",
      primary: cs.getPropertyValue("--wb-primary").trim() || "#7aa2ff",
      light: document.documentElement.getAttribute("data-theme") === "light"
    };
  }

  function hexToRgba(hex, a) {
    var h = hex.replace("#", "");
    if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
    var n = parseInt(h, 16);
    if (isNaN(n)) return "rgba(122,162,255," + a + ")";
    return "rgba(" + ((n >> 16) & 255) + "," + ((n >> 8) & 255) + "," + (n & 255) + "," + a + ")";
  }

  function mixHex(c1, c2, t) {
    var parse = function (h) {
      h = h.replace("#", "");
      if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
      var n = parseInt(h, 16);
      return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
    };
    var a = parse(c1), b = parse(c2);
    var r = Math.round(a[0] * t + b[0] * (1 - t));
    var g = Math.round(a[1] * t + b[1] * (1 - t));
    var bl = Math.round(a[2] * t + b[2] * (1 - t));
    return "rgb(" + r + "," + g + "," + bl + ")";
  }

  function makePatchSvg(spec) {
    var S = 32; // 32x32 logical patch at 1x -> blitted 4x exact to 128x128 canvas
    var cx = S / 2;
    var cy = S / 2;
    var btnSize = spec.btnSize;
    var rx = spec.btnRx;
    var bw = spec.borderWidth;
    var bc = spec.borderColor;
    var fill = spec.fill;
    var strokeColor = spec.iconColor;
    var ic = ICONS[spec.icon];
    var icSize = spec.iconSize;
    var sw = spec.strokeWidth;
    var sc = spec.scale || 1;
    var halo = spec.halo || "";
    var focusRing = spec.focusRing || "";
    var dashAttr = spec.dash ? ' stroke-dasharray="' + spec.dash + '"' : "";

    var btnRect = "";
    if (spec.kind === "empty-text") {
      btnRect =
        '<circle cx="' + cx + '" cy="' + cy + '" r="' + (btnSize / 2 - bw / 2) +
        '" fill="none" stroke="' + bc + '" stroke-width="' + bw + '"' + dashAttr + '/>';
    } else if (spec.kind === "empty-svg-dash") {
      btnRect =
        '<circle cx="' + cx + '" cy="' + cy + '" r="10.5" fill="none" stroke="' + bc +
        '" stroke-width="1" stroke-dasharray="2.4 2.2" stroke-linecap="round"/>';
    } else {
      var bx = cx - btnSize / 2 + bw / 2;
      var by = cy - btnSize / 2 + bw / 2;
      var bsz = btnSize - bw;
      btnRect =
        halo +
        '<rect x="' + bx + '" y="' + by + '" width="' + bsz + '" height="' + bsz +
        '" rx="' + Math.max(0, rx - bw / 2) + '" fill="' + fill +
        '" stroke="' + bc + '" stroke-width="' + bw + '"' + dashAttr + '/>' +
        focusRing;
    }

    var iconNode = "";
    if (spec.textPlus) {
      iconNode =
        '<text x="' + cx + '" y="' + (cy + 4.3) + '" text-anchor="middle" ' +
        'font-family="monospace" font-size="13" font-weight="500" fill="' + strokeColor + '">+</text>';
    } else if (ic) {
      var vbSize = ic.vb === "0 0 16 16" ? 16 : 24;
      var scaleIc = icSize / vbSize;
      var tx = cx - icSize / 2;
      var ty = cy - icSize / 2;
      iconNode =
        '<g transform="translate(' + tx + ',' + ty + ') scale(' + scaleIc + ')" ' +
        'fill="none" stroke="' + strokeColor + '" stroke-width="' + sw +
        '" stroke-linecap="round" stroke-linejoin="round">' + ic.body + '</g>';
    }

    var bgRect = '<rect width="' + S + '" height="' + S + '" fill="' + spec.bg + '"/>';
    var content = sc !== 1
      ? '<g transform="translate(' + cx + ',' + cy + ') scale(' + sc + ') translate(' + (-cx) + ',' + (-cy) + ')">' + btnRect + iconNode + '</g>'
      : btnRect + iconNode;

    return '<svg xmlns="http://www.w3.org/2000/svg" width="' + S + '" height="' + S + '" viewBox="0 0 ' + S + ' ' + S + '">' + bgRect + content + '</svg>';
  }

  function renderCanvasPatch(canvas, spec, pal) {
    var ctx = canvas.getContext("2d");
    if (!ctx) return;
    var S = 32;
    var off = document.createElement("canvas");
    off.width = S;
    off.height = S;
    var octx = off.getContext("2d");
    var svgStr = makePatchSvg(spec, pal);
    var url = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svgStr);
    var img = new Image();
    img.onload = function () {
      octx.clearRect(0, 0, S, S);
      octx.drawImage(img, 0, 0, S, S);
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      ctx.imageSmoothingEnabled = false;
      ctx.drawImage(off, 0, 0, S, S, 0, 0, canvas.width, canvas.height);

      if (state.showGrid) {
        var step = canvas.width / S; // 3px per 1x CSS px -> clean crisp lattice
        ctx.strokeStyle = pal.light ? "rgba(27,29,33,0.10)" : "rgba(231,231,228,0.08)";
        ctx.lineWidth = 1;
        ctx.beginPath();
        for (var i = 1; i < S; i++) {
          var p = i * step + 0.5;
          ctx.moveTo(p, 0);
          ctx.lineTo(p, canvas.height);
          ctx.moveTo(0, p);
          ctx.lineTo(canvas.width, p);
        }
        ctx.stroke();
      }
    };
    img.src = url;
  }

  function buildZoomItems(pal) {
    var p = PRESETS[state.iconPreset];
    var railBg = mixHex(pal.bg, pal.card, 0.70);
    var sysPillBg = pal.light ? mixHex(pal.muted, railBg, 0.68) : mixHex(pal.muted, railBg, 0.68);
    var afterScaleG = state.scaleOff === "on" ? 1 : 1.08;
    var afterScaleS = state.scaleOff === "on" ? 1 : 1.06;

    var gActiveBg = mixHex(pal.primary, pal.card, state.globalRing === "none" ? 0.20 : 0.16);
    var gActiveBorder = state.globalRing === "thin1"
      ? hexToRgba(pal.primary, 0.62)
      : state.globalRing === "sys2"
        ? pal.primary
        : "transparent";
    var gActiveHalo = state.globalRing === "sys2"
      ? '<rect x="2.5" y="2.5" width="27" height="27" rx="8.5" fill="none" stroke="' + hexToRgba(pal.primary, 0.26) + '" stroke-width="2"/>'
      : "";

    var beforeHalo3 = '<rect x="2" y="2" width="28" height="28" rx="9" fill="none" stroke="' + hexToRgba(pal.primary, 0.24) + '" stroke-width="3"/>';

    var afterEmpty = state.plusMode === "cur"
      ? { kind: "empty-text", bg: railBg, btnSize: 22, btnRx: 11, borderWidth: 1.5, borderColor: pal.mutedFg, dash: "3 2.5", textPlus: true, iconColor: pal.mutedFg, scale: 1 }
      : state.plusMode === "svg-dash"
        ? { kind: "empty-svg-dash", bg: railBg, btnSize: 22, btnRx: 11, borderWidth: 1, borderColor: hexToRgba(pal.mutedFg, 0.68), icon: "plus", iconSize: 14, strokeWidth: p.stroke, iconColor: pal.mutedFg, scale: 1 }
        : { kind: "empty-text", bg: railBg, btnSize: 22, btnRx: 11, borderWidth: 1, borderColor: hexToRgba(pal.mutedFg, 0.48), icon: "plus", iconSize: 14, strokeWidth: p.stroke, iconColor: pal.mutedFg, scale: 1 };

    return [
      {
        title: "Task Manager (활성+Hover)",
        sub: "zap · global",
        beforeLabel: "Before 13px · 1.08× · 3px halo",
        afterLabel: "After " + p.globalPx + "px · " + afterScaleG + "× · " + RING_LABELS[state.globalRing],
        before: {
          bg: railBg, btnSize: 24, btnRx: 7, borderWidth: 1.5, borderColor: pal.primary,
          fill: mixHex(pal.primary, pal.card, 0.16), halo: beforeHalo3,
          icon: "zap", iconSize: 13, strokeWidth: 1.8, iconColor: pal.primary, scale: 1.08
        },
        after: {
          bg: railBg, btnSize: 24, btnRx: 7, borderWidth: 1, borderColor: gActiveBorder,
          fill: gActiveBg, halo: gActiveHalo,
          icon: "zap", iconSize: p.globalPx, strokeWidth: p.stroke, iconColor: pal.primary, scale: afterScaleG
        }
      },
      {
        title: "Tracker (기본)",
        sub: "list · global",
        beforeLabel: "Before 13px · 1.5px 테두리",
        afterLabel: "After " + p.globalPx + "px · 투명 1px",
        before: {
          bg: railBg, btnSize: 24, btnRx: 7, borderWidth: 1.5, borderColor: pal.mutedFg,
          fill: "transparent", icon: "list", iconSize: 13, strokeWidth: 1.8, iconColor: pal.mutedFg, scale: 1
        },
        after: {
          bg: railBg, btnSize: 24, btnRx: 7, borderWidth: 1, borderColor: "transparent",
          fill: "transparent", icon: "list", iconSize: p.globalPx, strokeWidth: p.stroke, iconColor: pal.mutedFg, scale: 1
        }
      },
      {
        title: "Workpanel (Focus)",
        sub: "SYS_META · sys",
        beforeLabel: "Before 14px · 1.06×",
        afterLabel: "After " + p.sysPx + "px · " + afterScaleS + "×",
        before: {
          bg: sysPillBg, btnSize: 24, btnRx: 8, borderWidth: 1, borderColor: hexToRgba(pal.primary, 0.45),
          fill: pal.card,
          focusRing: '<rect x="3" y="3" width="26" height="26" rx="8" fill="none" stroke="' + hexToRgba(pal.primary, 0.85) + '" stroke-width="2"/>',
          icon: "workpanel", iconSize: 14, strokeWidth: 1.8, iconColor: pal.fg, scale: 1.06
        },
        after: {
          bg: sysPillBg, btnSize: 24, btnRx: 8, borderWidth: 1, borderColor: hexToRgba(pal.primary, 0.45),
          fill: pal.card,
          focusRing: '<rect x="2" y="2" width="28" height="28" rx="9" fill="none" stroke="' + pal.primary + '" stroke-width="2"/>',
          icon: "workpanel", iconSize: p.sysPx, strokeWidth: p.stroke, iconColor: pal.fg, scale: afterScaleS
        }
      },
      {
        title: "+ 새 페이지 버튼",
        sub: ".gal-dot.empty",
        beforeLabel: "Before 1.5px 점선 + 텍스트",
        afterLabel: "After " + PLUS_LABELS[state.plusMode],
        before: {
          kind: "empty-text", bg: railBg, btnSize: 22, btnRx: 11, borderWidth: 1.5, borderColor: pal.mutedFg,
          dash: "3 2.5", textPlus: true, iconColor: pal.mutedFg, scale: 1
        },
        after: afterEmpty
      }
    ];
  }

  function renderZoomStrip() {
    var strip = document.getElementById("zoom-strip");
    if (!strip || !state.showInspect) return;
    var pal = getPalette();
    var items = buildZoomItems(pal);

    strip.innerHTML = items.map(function (it, idx) {
      return (
        '<div class="mk-zoom-card">' +
          '<div class="mk-zoom-card-hd">' +
            '<span class="mk-zoom-title">' + it.title + '</span>' +
            '<span class="mk-zoom-sub">' + it.sub + '</span>' +
          '</div>' +
          '<div class="mk-zoom-pair">' +
            '<div class="mk-zoom-slot">' +
              '<div class="mk-zoom-frame"><canvas class="mk-zoom-canvas" width="128" height="128" data-zoom-b="' + idx + '"></canvas></div>' +
              '<span class="mk-zoom-lbl">' + it.beforeLabel + '</span>' +
            '</div>' +
            '<div class="mk-zoom-slot">' +
              '<div class="mk-zoom-frame"><canvas class="mk-zoom-canvas" width="128" height="128" data-zoom-a="' + idx + '"></canvas></div>' +
              '<span class="mk-zoom-lbl is-after">' + it.afterLabel + '</span>' +
            '</div>' +
          '</div>' +
        '</div>'
      );
    }).join("");

    items.forEach(function (it, idx) {
      var cb = strip.querySelector('[data-zoom-b="' + idx + '"]');
      var ca = strip.querySelector('[data-zoom-a="' + idx + '"]');
      if (cb) renderCanvasPatch(cb, it.before, pal);
      if (ca) renderCanvasPatch(ca, it.after, pal);
    });
  }

  function applyState() {
    document.documentElement.setAttribute("data-theme", state.theme);
    var after = document.getElementById("after-panel");
    if (after) {
      // state.scaleOff === "on" means scale removal is active -> CSS data-scale="off"
      after.setAttribute("data-scale", state.scaleOff === "on" ? "off" : "on");
      after.setAttribute("data-global-ring", state.globalRing);
      after.setAttribute("data-icon-preset", state.iconPreset);
      after.setAttribute("data-plus-mode", state.plusMode);
    }

    document.querySelectorAll("[data-theme-btn]").forEach(function (b) {
      var on = b.getAttribute("data-theme-btn") === state.theme;
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    });

    document.querySelectorAll("[data-ctrl]").forEach(function (b) {
      var key = b.getAttribute("data-ctrl");
      var on = state[key] === b.getAttribute("data-val");
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    });

    var inspSec = document.getElementById("inspect-section");
    var inspBtn = document.getElementById("toggle-inspect");
    if (inspSec && inspBtn) {
      inspSec.hidden = !state.showInspect;
      inspBtn.setAttribute("aria-expanded", String(state.showInspect));
      inspBtn.classList.toggle("is-on", state.showInspect);
      inspBtn.textContent = state.showInspect ? "4x 확대 분석 숨기기" : "4x 확대 분석 보기";
    }

    var gridBtn = document.getElementById("toggle-grid");
    if (gridBtn) {
      gridBtn.classList.toggle("is-on", state.showGrid);
      gridBtn.setAttribute("aria-pressed", String(state.showGrid));
    }

    renderColumn("before-states", "before");
    renderColumn("after-states", "after");
    renderSpecBar();
    renderZoomStrip();
  }

  // Wire controls
  document.querySelectorAll("[data-theme-btn]").forEach(function (b) {
    b.addEventListener("click", function () {
      state.theme = b.getAttribute("data-theme-btn");
      applyState();
    });
  });

  document.querySelectorAll("[data-ctrl]").forEach(function (b) {
    b.addEventListener("click", function () {
      var key = b.getAttribute("data-ctrl");
      state[key] = b.getAttribute("data-val");
      applyState();
    });
  });

  var inspBtn = document.getElementById("toggle-inspect");
  if (inspBtn) {
    inspBtn.addEventListener("click", function () {
      state.showInspect = !state.showInspect;
      applyState();
    });
  }

  var gridBtn = document.getElementById("toggle-grid");
  if (gridBtn) {
    gridBtn.addEventListener("click", function () {
      state.showGrid = !state.showGrid;
      applyState();
    });
  }

  window.addEventListener("resize", updateDpr);
  updateDpr();
  applyState();
})();
