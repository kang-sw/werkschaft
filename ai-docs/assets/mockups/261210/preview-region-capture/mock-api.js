/* Mock adapter layer for Preview Card Region Capture, Note Mention & HTML DOM Lineage.
   Mirrors production IPC/API contracts cleanly without coupling to view state. */
(function (global) {
  "use strict";

  var SCENARIOS = {
    "html-electron": {
      id: "html-electron",
      label: "HTML 카드 (Electron)",
      kind: "frame",
      env: "electron",
      filename: "ops-overview.html",
      absPath: "D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261210/ops-overview.html",
      badge: "HTML 프레임",
      envPillText: "Electron · 픽셀+DOM 캡처",
      capLabel: "샌드박스 HTML 미리보기 · Electron 데스크톱 캡처 가능",
      defaultRect: { x: 46, y: 118, w: 320, h: 122 }
    },
    "html-browser": {
      id: "html-browser",
      label: "HTML 카드 (일반 브라우저 폴백)",
      kind: "frame",
      env: "browser",
      filename: "ops-overview.html",
      absPath: "D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261210/ops-overview.html",
      badge: "HTML 프레임",
      envPillText: "일반 브라우저 · DOM+경로 폴백",
      capLabel: "샌드박스 HTML 미리보기 · 일반 브라우저 환경 (픽셀 캡처 생략)",
      defaultRect: { x: 46, y: 244, w: 460, h: 162 }
    },
    "image-canvas": {
      id: "image-canvas",
      label: "이미지 카드 (공통 <canvas>)",
      kind: "image",
      env: "canvas",
      filename: "capture-pipeline-arch.png",
      absPath: "D:/Workspace/Repos/devenv/docs/diagrams/capture-pipeline-arch.png",
      badge: "이미지",
      envPillText: "공통 <canvas> · 실측 이미지 크롭",
      capLabel: "",
      defaultRect: { x: 184, y: 108, w: 280, h: 168 }
    }
  };

  function getScenario(id) {
    return SCENARIOS[id] || SCENARIOS["html-electron"];
  }

  /* ===== Synthetic Architectural Diagram for <canvas> Image Mode ===== */
  function roundRectPath(ctx, x, y, w, h, r) {
    var rad = Math.min(r, w / 2, h / 2);
    ctx.beginPath();
    ctx.moveTo(x + rad, y);
    ctx.arcTo(x + w, y, x + w, y + h, rad);
    ctx.arcTo(x + w, y + h, x, y + h, rad);
    ctx.arcTo(x, y + h, x, y, rad);
    ctx.arcTo(x, y, x + w, y, rad);
    ctx.closePath();
  }

  function drawDiagramNode(ctx, cfg) {
    ctx.save();
    roundRectPath(ctx, cfg.x, cfg.y, cfg.w, cfg.h, 10);
    ctx.fillStyle = cfg.fill || "#1f222a";
    ctx.fill();
    ctx.lineWidth = 1.5;
    ctx.strokeStyle = cfg.stroke || "rgba(122, 162, 255, 0.45)";
    ctx.stroke();

    // Accent header stripe
    ctx.fillStyle = cfg.accent || "#7aa2ff";
    roundRectPath(ctx, cfg.x + 12, cfg.y + 12, 28, 4, 2);
    ctx.fill();

    ctx.fillStyle = "#e7e7e4";
    ctx.font = "700 13px system-ui, -apple-system, 'Segoe UI', 'Noto Sans KR', sans-serif";
    ctx.fillText(cfg.title, cfg.x + 12, cfg.y + 34);

    ctx.fillStyle = "#a2a6ad";
    ctx.font = "500 11px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
    (cfg.lines || []).forEach(function (line, idx) {
      ctx.fillText(line, cfg.x + 12, cfg.y + 54 + idx * 17);
    });
    ctx.restore();
  }

  function drawArrow(ctx, x1, y1, x2, y2, color) {
    ctx.save();
    ctx.strokeStyle = color || "#7aa2ff";
    ctx.fillStyle = color || "#7aa2ff";
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.moveTo(x1, y1);
    ctx.lineTo(x2, y2);
    ctx.stroke();

    var angle = Math.atan2(y2 - y1, x2 - x1);
    var head = 8;
    ctx.beginPath();
    ctx.moveTo(x2, y2);
    ctx.lineTo(x2 - head * Math.cos(angle - Math.PI / 6), y2 - head * Math.sin(angle - Math.PI / 6));
    ctx.lineTo(x2 - head * Math.cos(angle + Math.PI / 6), y2 - head * Math.sin(angle + Math.PI / 6));
    ctx.closePath();
    ctx.fill();
    ctx.restore();
  }

  function drawArchitectureDiagram(canvas) {
    if (!canvas) return;
    var W = 760, H = 470, dpr = 2;
    canvas.width = W * dpr;
    canvas.height = H * dpr;
    var ctx = canvas.getContext("2d");
    ctx.save();
    ctx.scale(dpr, dpr);

    // Base dark blueprint canvas
    ctx.fillStyle = "#16181c";
    ctx.fillRect(0, 0, W, H);

    // Subtle grid
    ctx.strokeStyle = "rgba(231, 231, 228, 0.045)";
    ctx.lineWidth = 1;
    for (var gx = 24; gx < W; gx += 24) {
      ctx.beginPath();
      ctx.moveTo(gx, 0);
      ctx.lineTo(gx, H);
      ctx.stroke();
    }
    for (var gy = 24; gy < H; gy += 24) {
      ctx.beginPath();
      ctx.moveTo(0, gy);
      ctx.lineTo(W, gy);
      ctx.stroke();
    }

    // Header band
    roundRectPath(ctx, 20, 18, W - 40, 48, 10);
    ctx.fillStyle = "#1e2024";
    ctx.fill();
    ctx.fillStyle = "#e7e7e4";
    ctx.font = "700 15px system-ui, -apple-system, 'Segoe UI', 'Noto Sans KR', sans-serif";
    ctx.fillText("Werkschaft 미리보기 캡처 파이프라인 아키텍처", 36, 44);
    ctx.fillStyle = "#7aa2ff";
    ctx.font = "600 11px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
    ctx.fillText("v0.55 · preview-region-capture", 525, 44);

    // Layer 1: Preview Card Source
    drawDiagramNode(ctx, {
      x: 28, y: 92, w: 205, h: 120,
      accent: "#7aa2ff",
      stroke: "rgba(122, 162, 255, 0.4)",
      title: "1. 미리보기 카드 (.bc-body)",
      lines: [
        "kind: frame | image",
        "header: .bc-acts > .pv-cam",
        "scroll & zoom state",
        "bounds: DOMRect(w, h)"
      ]
    });

    // Layer 2: Selection Overlay (8+1 Handles)
    drawDiagramNode(ctx, {
      x: 274, y: 92, w: 218, h: 120,
      accent: "#6cc39a",
      stroke: "rgba(108, 195, 154, 0.45)",
      title: "2. 영역 선택 오버레이",
      lines: [
        "8 테두리 리사이즈 핸들",
        "+ 중앙 이동 그립 (9-pt)",
        "clamp(x, y, w, h) >= 16px",
        "Mention Box 자동 위치 보정"
      ]
    });

    // Layer 3: Adapter Matrix
    drawDiagramNode(ctx, {
      x: 532, y: 92, w: 200, h: 120,
      accent: "#e0a36c",
      stroke: "rgba(224, 163, 108, 0.45)",
      title: "3. 환경별 캡처 분기",
      lines: [
        "Electron: capturePage()",
        "Browser HTML: 캡처 생략",
        "Image: <canvas> crop",
        "Abs 경로 항상 첨부"
      ]
    });

    drawArrow(ctx, 233, 152, 270, 152, "#7aa2ff");
    drawArrow(ctx, 492, 152, 528, 152, "#6cc39a");

    // Layer 4: DOM Lineage Inspector (Bottom Left)
    drawDiagramNode(ctx, {
      x: 28, y: 256, w: 332, h: 184,
      accent: "#b69ef8",
      stroke: "rgba(182, 158, 248, 0.42)",
      title: "4. HTML DOM 계보 추출기 (getBoundingClientRect)",
      lines: [
        "1) 선택 Rect <-> 요소 Rect 교차 판정",
        "2) 조상 셀렉터 체인 생성:",
        "   main > section#kpi-grid > article#kpi-latency",
        "3) 매칭 노드 태그·클래스·텍스트 발췌",
        "4) 에이전트 직접 수정 타겟 힌트 구성",
        "overlap >= 12% 우선 정렬"
      ]
    });

    // Layer 5: Chat Composer Bundle (Bottom Right)
    drawDiagramNode(ctx, {
      x: 400, y: 256, w: 332, h: 184,
      accent: "#7aa2ff",
      stroke: "rgba(122, 162, 255, 0.45)",
      title: "5. 대화 입력창 첨부 번들 (.composer)",
      lines: [
        "[Image #1] 크롭 썸네일 (해당 시)",
        "Abs: D:/Workspace/Repos/.../file.html",
        "DOM Lineage: <article#kpi-latency> 외 2",
        "Note: \"p95 지연 배지 강조 색상 개선\"",
        "상태: Electron / Browser Fallback / Canvas"
      ]
    });

    drawArrow(ctx, 383, 212, 240, 252, "#b69ef8");
    drawArrow(ctx, 632, 212, 570, 252, "#e0a36c");
    drawArrow(ctx, 360, 348, 396, 348, "#7aa2ff");

    // Footer watermark
    ctx.fillStyle = "rgba(162, 166, 173, 0.55)";
    ctx.font = "500 10.5px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
    ctx.fillText("SYNTHETIC DIAGRAM · REAL <CANVAS> CROP TARGET (760×470 @2x)", 28, 456);

    ctx.restore();
  }

  /* ===== Live HTML DOM Lineage Extraction ===== */
  function selectorForElement(el) {
    if (!el || el.nodeType !== 1) return "";
    var tag = el.tagName.toLowerCase();
    if (el.id) return tag + "#" + el.id;
    var cls = typeof el.className === "string"
      ? el.className.trim().split(/\s+/).filter(Boolean).slice(0, 2).join(".")
      : "";
    return cls ? tag + "." + cls : tag;
  }

  function buildAncestorChain(el, stopRoot) {
    var parts = [];
    var cur = el;
    while (cur && cur.nodeType === 1) {
      parts.unshift(selectorForElement(cur));
      if (cur === stopRoot) break;
      cur = cur.parentElement;
    }
    return parts.join(" > ");
  }

  function cleanText(str) {
    return String(str || "").replace(/\s+/g, " ").trim();
  }

  function rectsIntersect(a, b) {
    var x1 = Math.max(a.left, b.left);
    var y1 = Math.max(a.top, b.top);
    var x2 = Math.min(a.right, b.right);
    var y2 = Math.min(a.bottom, b.bottom);
    if (x2 <= x1 || y2 <= y1) return null;
    var area = (x2 - x1) * (y2 - y1);
    return { left: x1, top: y1, right: x2, bottom: y2, area: area };
  }

  function extractDomLineage(docRoot, cardBodyEl, selRect) {
    if (!docRoot || !cardBodyEl || !selRect || selRect.w < 4 || selRect.h < 4) {
      return {
        ancestorChain: "",
        matchedNodes: [],
        textExcerpt: "",
        structuredText: ""
      };
    }

    var bodyBox = cardBodyEl.getBoundingClientRect();
    var targetClientRect = {
      left: bodyBox.left + selRect.x,
      top: bodyBox.top + selRect.y,
      right: bodyBox.left + selRect.x + selRect.w,
      bottom: bodyBox.top + selRect.y + selRect.h
    };

    var candidates = docRoot.querySelectorAll(
      "header, section, article, table, thead, tbody, tr, th, td, button, h2, h3, strong, span"
    );
    var hits = [];

    Array.prototype.forEach.call(candidates, function (el) {
      if (el.getAttribute("aria-hidden") === "true") return;
      var r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) return;
      var inter = rectsIntersect(r, targetClientRect);
      if (!inter) return;

      var elArea = Math.max(1, r.width * r.height);
      var selArea = Math.max(1, selRect.w * selRect.h);
      var overlapEl = inter.area / elArea;
      var overlapSel = inter.area / selArea;
      // Ignore hairline accidental touches
      if (overlapEl < 0.08 && overlapSel < 0.04) return;

      var text = cleanText(el.textContent);
      if (!text) return;

      hits.push({
        el: el,
        selector: selectorForElement(el),
        tag: el.tagName.toLowerCase(),
        text: text,
        overlapPct: Math.min(100, Math.round(overlapEl * 100)),
        area: elArea,
        interArea: inter.area
      });
    });

    // Prefer more specific leaf/semantic nodes, dropping ancestors whose exact
    // matched child set already covers them cleanly.
    var filtered = hits.filter(function (h) {
      var hasTighterChild = hits.some(function (other) {
        return other !== h && h.el.contains(other.el) && other.interArea >= h.interArea * 0.45;
      });
      return !hasTighterChild || h.el.tagName === "ARTICLE" || h.el.tagName === "TR" || h.el.tagName === "BUTTON";
    });

    // Deduplicate by element
    var seen = [];
    var unique = [];
    filtered
      .sort(function (a, b) {
        // Prefer higher overlap and tighter element size
        var scoreA = a.overlapPct - Math.log(Math.max(10, a.area)) * 4;
        var scoreB = b.overlapPct - Math.log(Math.max(10, b.area)) * 4;
        return scoreB - scoreA;
      })
      .forEach(function (h) {
        if (seen.indexOf(h.el) === -1) {
          seen.push(h.el);
          unique.push(h);
        }
      });

    var topNodes = unique.slice(0, 5);
    var primary = topNodes[0] || hits[0] || null;
    var ancestorChain = primary ? buildAncestorChain(primary.el, docRoot) : selectorForElement(docRoot);

    var excerptParts = [];
    topNodes.forEach(function (n) {
      var short = n.text.length > 48 ? n.text.slice(0, 48) + "…" : n.text;
      if (excerptParts.indexOf(short) === -1) excerptParts.push(short);
    });
    var textExcerpt = excerptParts.slice(0, 3).join(" · ");

    var nodeLines = topNodes.map(function (n) {
      var snippet = n.text.length > 44 ? n.text.slice(0, 44) + "…" : n.text;
      return "  - " + n.selector + " (" + n.overlapPct + "%) \"" + snippet + "\"";
    });

    var structuredText = topNodes.length
      ? "Chain: " + ancestorChain + "\nMatched (" + topNodes.length + "):\n" + nodeLines.join("\n")
      : "Chain: (선택 영역 내 교차 HTML 요소 없음)";

    return {
      ancestorChain: ancestorChain,
      matchedNodes: topNodes.map(function (n) {
        return {
          selector: n.selector,
          tag: n.tag,
          text: n.text,
          overlapPct: n.overlapPct
        };
      }),
      textExcerpt: textExcerpt,
      structuredText: structuredText
    };
  }

  /* ===== Pixel-Accurate Offscreen HTML Stage Rasterizer (Electron simulation) ===== */
  function parseColor(val) {
    if (!val || val === "transparent" || val === "rgba(0, 0, 0, 0)") return null;
    return val;
  }

  function drawRoundedBox(ctx, x, y, w, h, radius, fill, strokeColor, strokeWidth) {
    if (w <= 0 || h <= 0) return;
    ctx.save();
    roundRectPath(ctx, x, y, w, h, radius || 0);
    if (fill) {
      ctx.fillStyle = fill;
      ctx.fill();
    }
    if (strokeColor && strokeWidth > 0) {
      ctx.lineWidth = strokeWidth;
      ctx.strokeStyle = strokeColor;
      ctx.stroke();
    }
    ctx.restore();
  }

  function rasterizeHtmlStageCrop(cardBodyEl, stageEl, selRect) {
    if (!cardBodyEl || !stageEl || !selRect || selRect.w < 4 || selRect.h < 4) return null;
    var bodyBox = cardBodyEl.getBoundingClientRect();
    var stageBox = stageEl.getBoundingClientRect();
    var dpr = 2;

    // Render into a crop-sized offscreen canvas positioned at selRect inside cardBodyEl
    var outW = Math.max(1, Math.round(selRect.w));
    var outH = Math.max(1, Math.round(selRect.h));
    var canvas = document.createElement("canvas");
    canvas.width = outW * dpr;
    canvas.height = outH * dpr;
    var ctx = canvas.getContext("2d");

    ctx.save();
    ctx.scale(dpr, dpr);
    ctx.translate(-selRect.x, -selRect.y);

    // Paint card body & stage backdrop
    ctx.fillStyle = "#16181c";
    ctx.fillRect(0, 0, bodyBox.width, bodyBox.height);

    ctx.fillStyle = getComputedStyle(stageEl).backgroundColor || "#17191e";
    ctx.fillRect(
      stageBox.left - bodyBox.left,
      stageBox.top - bodyBox.top,
      stageBox.width,
      stageBox.height
    );

    // Paint caption strip if selection overlaps top of card body
    var capEl = cardBodyEl.querySelector(".pv-cap");
    if (capEl) {
      var capBox = capEl.getBoundingClientRect();
      var capCs = getComputedStyle(capEl);
      ctx.fillStyle = parseColor(capCs.backgroundColor) || "#1e2024";
      ctx.fillRect(
        capBox.left - bodyBox.left,
        capBox.top - bodyBox.top,
        capBox.width,
        capBox.height
      );
    }

    var docRoot = stageEl.querySelector("#sample-html-doc") || stageEl;
    var allNodes = [docRoot].concat(Array.prototype.slice.call(docRoot.querySelectorAll("*")));

    allNodes.forEach(function (el) {
      var rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      var x = rect.left - bodyBox.left;
      var y = rect.top - bodyBox.top;
      var cs = getComputedStyle(el);
      var bg = parseColor(cs.backgroundColor);
      var borderW = parseFloat(cs.borderBottomWidth) || parseFloat(cs.borderTopWidth) || 0;
      var borderCol = parseColor(cs.borderBottomColor) || parseColor(cs.borderTopColor);
      var radius = parseFloat(cs.borderTopLeftRadius) || 0;

      if (bg) {
        drawRoundedBox(ctx, x, y, rect.width, rect.height, radius, bg, null, 0);
      }
      if (borderW > 0 && borderCol && (el.tagName === "TD" || el.tagName === "TH")) {
        ctx.save();
        ctx.strokeStyle = borderCol;
        ctx.lineWidth = borderW;
        ctx.beginPath();
        ctx.moveTo(x, y + rect.height);
        ctx.lineTo(x + rect.width, y + rect.height);
        ctx.stroke();
        ctx.restore();
      }

      // Draw direct text nodes with exact Range line rects
      Array.prototype.forEach.call(el.childNodes, function (child) {
        if (child.nodeType !== 3) return;
        var raw = child.nodeValue;
        if (!raw || !raw.trim()) return;
        var range = document.createRange();
        range.selectNodeContents(child);
        var tRect = range.getBoundingClientRect();
        if (tRect.width <= 0 || tRect.height <= 0) return;
        var tx = tRect.left - bodyBox.left;
        var ty = tRect.top - bodyBox.top;

        ctx.save();
        ctx.fillStyle = cs.color || "#e7e7e4";
        ctx.font = (cs.fontWeight || "400") + " " + (cs.fontSize || "12px") + " " + (cs.fontFamily || "sans-serif");
        ctx.textBaseline = "middle";
        ctx.fillText(raw.trim(), tx, ty + tRect.height / 2);
        ctx.restore();
      });
    });

    ctx.restore();

    return {
      dataUrl: canvas.toDataURL("image/png"),
      width: outW,
      height: outH
    };
  }

  /* ===== Real <canvas> Crop for Image Mode ===== */
  function computeCanvasCropRect(bodyBox, cvsBox, canvasWidth, canvasHeight, selRect) {
    if (!bodyBox || !cvsBox || !selRect || cvsBox.width <= 0 || cvsBox.height <= 0 || selRect.w < 4 || selRect.h < 4) {
      return null;
    }

    var selLeft = bodyBox.left + selRect.x;
    var selTop = bodyBox.top + selRect.y;
    var selRight = selLeft + selRect.w;
    var selBottom = selTop + selRect.h;

    var ix1 = Math.max(selLeft, cvsBox.left);
    var iy1 = Math.max(selTop, cvsBox.top);
    var ix2 = Math.min(selRight, cvsBox.right);
    var iy2 = Math.min(selBottom, cvsBox.bottom);

    if (ix2 <= ix1 || iy2 <= iy1) {
      return null;
    }

    var scaleX = canvasWidth / cvsBox.width;
    var scaleY = canvasHeight / cvsBox.height;

    var sx = Math.max(0, Math.min(canvasWidth - 1, (ix1 - cvsBox.left) * scaleX));
    var sy = Math.max(0, Math.min(canvasHeight - 1, (iy1 - cvsBox.top) * scaleY));
    var sw = Math.max(1, Math.min(canvasWidth - sx, (ix2 - ix1) * scaleX));
    var sh = Math.max(1, Math.min(canvasHeight - sy, (iy2 - iy1) * scaleY));

    return {
      sx: sx,
      sy: sy,
      sw: sw,
      sh: sh,
      outW: Math.max(1, Math.round(ix2 - ix1)),
      outH: Math.max(1, Math.round(iy2 - iy1))
    };
  }

  function captureImageCanvasCrop(cardBodyEl, sourceCanvas, selRect) {
    if (!cardBodyEl || !sourceCanvas || !selRect || selRect.w < 4 || selRect.h < 4) {
      return null;
    }
    var bodyBox = cardBodyEl.getBoundingClientRect();
    var cvsBox = sourceCanvas.getBoundingClientRect();
    var crop = computeCanvasCropRect(bodyBox, cvsBox, sourceCanvas.width, sourceCanvas.height, selRect);
    if (!crop) return null;

    var outCanvas = document.createElement("canvas");
    outCanvas.width = Math.max(1, Math.round(crop.sw));
    outCanvas.height = Math.max(1, Math.round(crop.sh));
    var outCtx = outCanvas.getContext("2d");
    outCtx.drawImage(
      sourceCanvas,
      crop.sx,
      crop.sy,
      crop.sw,
      crop.sh,
      0,
      0,
      outCanvas.width,
      outCanvas.height
    );

    return {
      dataUrl: outCanvas.toDataURL("image/png"),
      width: crop.outW,
      height: crop.outH
    };
  }

  /* ===== Unified Async Capture Contract ===== */
  function captureRegion(req) {
    var scenario = getScenario(req && req.scenarioId);
    var selRect = req && req.rect;
    if (!selRect || selRect.w < 4 || selRect.h < 4) {
      return Promise.resolve({
        ok: false,
        error: { code: "INVALID_REGION", message: "선택 영역 크기가 너무 작습니다." }
      });
    }

    if (scenario.kind === "image") {
      var crop = captureImageCanvasCrop(req.cardBodyEl, req.sourceCanvas, selRect);
      if (!crop) {
        return Promise.resolve({
          ok: true,
          data: {
            scenarioId: scenario.id,
            kind: "image",
            env: scenario.env,
            absPath: scenario.absPath,
            filename: scenario.filename,
            rect: Object.assign({}, selRect),
            raster: {
              captured: false,
              omitted: false,
              dataUrl: null,
              notice: "선택 영역이 이미지 캔버스 밖에 있습니다."
            },
            lineage: null
          }
        });
      }
      return Promise.resolve({
        ok: true,
        data: {
          scenarioId: scenario.id,
          kind: "image",
          env: scenario.env,
          absPath: scenario.absPath,
          filename: scenario.filename,
          rect: Object.assign({}, selRect),
          raster: {
            captured: true,
            omitted: false,
            dataUrl: crop.dataUrl,
            width: crop.width,
            height: crop.height,
            mime: "image/png"
          },
          lineage: null
        }
      });
    }

    // HTML frame modes
    var lineage = extractDomLineage(req.docRoot, req.cardBodyEl, selRect);

    if (scenario.env === "browser") {
      return Promise.resolve({
        ok: true,
        data: {
          scenarioId: scenario.id,
          kind: "frame",
          env: "browser",
          absPath: scenario.absPath,
          filename: scenario.filename,
          rect: Object.assign({}, selRect),
          raster: {
            captured: false,
            omitted: true,
            dataUrl: null,
            notice: "브라우저 환경: 이미지 캡처 생략 · DOM 계보+경로 첨부"
          },
          lineage: lineage
        }
      });
    }

    // Electron HTML live pixel crop
    var htmlSnap = rasterizeHtmlStageCrop(req.cardBodyEl, req.stageEl, selRect);
    return Promise.resolve({
      ok: true,
      data: {
        scenarioId: scenario.id,
        kind: "frame",
        env: "electron",
        absPath: scenario.absPath,
        filename: scenario.filename,
        rect: Object.assign({}, selRect),
        raster: {
          captured: !!(htmlSnap && htmlSnap.dataUrl),
          omitted: false,
          dataUrl: htmlSnap ? htmlSnap.dataUrl : null,
          width: htmlSnap ? htmlSnap.width : Math.round(selRect.w),
          height: htmlSnap ? htmlSnap.height : Math.round(selRect.h),
          mime: "image/png"
        },
        lineage: lineage
      }
    });
  }

  /* ===== Composer Bundle Envelope Builder ===== */
  function buildComposerAttachment(captureData, noteText) {
    return {
      id: "att-" + Date.now().toString(36) + "-" + Math.random().toString(36).slice(2, 6),
      scenarioId: captureData.scenarioId,
      kind: captureData.kind,
      env: captureData.env,
      filename: captureData.filename,
      absPath: captureData.absPath,
      rect: {
        x: Math.round(captureData.rect.x),
        y: Math.round(captureData.rect.y),
        w: Math.round(captureData.rect.w),
        h: Math.round(captureData.rect.h)
      },
      raster: Object.assign({}, captureData.raster),
      lineage: captureData.lineage ? Object.assign({}, captureData.lineage) : null,
      note: String(noteText || "").trim(),
      createdAt: new Date().toISOString()
    };
  }

  global.WsPreviewCaptureMockApi = {
    SCENARIOS: SCENARIOS,
    getScenario: getScenario,
    drawArchitectureDiagram: drawArchitectureDiagram,
    extractDomLineage: extractDomLineage,
    computeCanvasCropRect: computeCanvasCropRect,
    captureRegion: captureRegion,
    buildComposerAttachment: buildComposerAttachment
  };
})(window);
