/**
 * app.js
 * UI renderer and interaction controller for the whiteboard Rubber-Stamp
 * (자율 승인) mockup v3. Defaults to the Owner-settled design:
 *   - Stamp glyph:   S3->S2 kinetic solid transition (tilted OFF -> flat lit ON)
 *   - Header style:  Family B (single centered glyph + tonal/dashed/dotted ring)
 *   - Active header: subtle '자율 승인' tonal pill + 3px warm left accent bar
 *   - Capsule:       Layout 3 ([icon | action badge] target [x])
 * Keeps S1..S6 selectable as reference and patches live sandbox stamp buttons
 * in place so CSS transform transitions animate smoothly on every toggle.
 */
(function () {
  "use strict";

  var API = window.MockStampAPI;

  /* ------------------------------------------------------------------------
   * UI selection state (Owner-settled defaults)
   * ---------------------------------------------------------------------- */
  var ui = {
    stampGlyph: "s3s2",  // "s3s2" (default) | "s1".."s6"
    iconVariant: "b",    // "b" (settled) | "a" | "c"
    capsuleLayout: "3",  // "3" (settled) | "1" | "2"
    heroOn: false,       // dedicated OFF <-> ON demo toggle in Section 0
    toast: null,
    toastWarn: false,
    toastTimer: null
  };

  var SAMPLE_TOPIC_TITLE = "고정 패널 시너리 팝업 시 검정 화면 버그";

  /* ------------------------------------------------------------------------
   * Exact Werkschaft sprite.svg icons (16x16 stroke icons)
   * ---------------------------------------------------------------------- */
  var SPRITE_PATHS = {
    pen: '<path d="M10.4 2.8l2.8 2.8-7.6 7.6H2.8v-2.8z"/>',
    pause: '<path d="M5.5 3.5v9M10.5 3.5v9"/>',
    play: '<path d="M3.1 3.7 Q3.1 1.9 4.7 2.8 L12.3 7.1 Q13.9 8 12.3 8.9 L4.7 13.2 Q3.1 14.1 3.1 12.3 Z"/>',
    x: '<path d="M4.2 4.2l7.6 7.6M11.8 4.2l-7.6 7.6"/>',
    send: '<path d="M2.5 8L13.5 2.8 10.6 13.4 7.6 9.1z"/><path d="M7.6 9.1l5.9-6.3"/>',
    discuss: '<path d="M13.2 7.5c0 2.6-2.3 4.5-5.2 4.5-.7 0-1.4-.1-2-.3L3 12.9l.8-2.5c-.6-.8-1-1.8-1-2.9C2.8 4.9 5.1 3 8 3s5.2 1.9 5.2 4.5z"/>',
    impl: '<circle cx="8" cy="9.1" r="4.9"/><path d="M8 6.6v2.5l1.7 1.1M6.3 2.2h3.4M8 2.2v2"/>',
    clock: '<circle cx="8" cy="8" r="5.8"/><path d="M8 4.8V8l2.2 1.4"/>',
    reset: '<path d="M2.8 8a5.2 5.2 0 1 0 1.6-3.8"/><path d="M2.6 2.6v2.6h2.6"/>',
    sun: '<circle cx="8" cy="8" r="3"/><path d="M8 1.5v1.6M8 12.9v1.6M1.5 8h1.6M12.9 8h1.6M3.4 3.4l1.1 1.1M11.5 11.5l1.1 1.1M12.6 3.4l-1.1 1.1M4.5 11.5l-1.1 1.1"/>',
    moon: '<path d="M13.1 9.6A5.4 5.4 0 0 1 6.4 2.9a5.5 5.5 0 1 0 6.7 6.7z"/>',
    zap: '<path d="M9.1 1.8L3.4 9h4.1l-.6 5.2L12.6 7H8.5z"/>'
  };

  function iconSvg(name, cls) {
    return '<svg class="i' + (cls ? " " + cls : "") + '" viewBox="0 0 16 16" aria-hidden="true">' + (SPRITE_PATHS[name] || "") + "</svg>";
  }

  /* ------------------------------------------------------------------------
   * Solid Stamp Path (shared mass & proportions between S3 tilted and S2 flat)
   * ---------------------------------------------------------------------- */
  var SOLID_STAMP_BODY =
    "M8 1.5a2.35 2.35 0 0 1 1.55 4.1v2h2.9c.8 0 1.45.65 1.45 1.45v1.85H2.1V9.05c0-.8.65-1.45 1.45-1.45h2.9v-2A2.35 2.35 0 0 1 8 1.5z";
  var SOLID_STAMP_PAD = '<rect class="rs-pad" fill="currentColor" stroke="none" x="2.1" y="12.5" width="11.8" height="1.95" rx=".97"/>';

  function poseForState(stateName) {
    if (stateName === "committed-on") return "stamped";
    if (stateName === "staged-on" || stateName === "held-on") return "seated";
    return "tilted"; // off, staged-off, held-off
  }

  /* ------------------------------------------------------------------------
   * Reference Stamp Base Glyphs (S1..S6) + Default Kinetic S3->S2
   * ---------------------------------------------------------------------- */
  var FEATURED_DEF = {
    key: "s3s2",
    code: "S3→S2",
    name: "기울임→찍힘 솔리드 전환",
    prims: "2도형 · 전환",
    hasInternalCheck: false
  };

  var GLYPH_DEFS = [
    {
      key: "s1",
      code: "S1",
      name: "미니멀 라인 도장",
      prims: "2획",
      desc: "둥근 손잡이부터 넓은 바닥까지 단일 윤곽선 + 하단 잉크선. 여백이 넓어 기본 라인 아이콘과 조화.",
      hasInternalCheck: false
    },
    {
      key: "s2",
      code: "S2",
      name: "솔리드 실루엣 도장",
      prims: "2도형",
      desc: "면으로 채운 굵은 도장 본체 + 단일 바닥 바. S3→S2의 ON(찍힘 완료) 기준 형태.",
      hasInternalCheck: false
    },
    {
      key: "s3",
      code: "S3",
      name: "기울어진 솔리드 도장",
      prims: "2도형",
      desc: "-18° 기울어진 솔리드 도장 + 바닥선. S3→S2의 OFF(대기·들림) 기준 형태.",
      hasInternalCheck: false
    },
    {
      key: "s4",
      code: "S4",
      name: "원형 인장 / 직인",
      prims: "2획",
      desc: "두꺼운 원형 인장 테두리 + 굵은 체크(✓). 동아시아 직인·승인 도장 은유.",
      hasInternalCheck: true
    },
    {
      key: "s5",
      code: "S5",
      name: "사각 결재 도장",
      prims: "2획",
      desc: "둥근 사각 결재 도장 프레임 + 굵은 체크(✓). 픽셀 그리드 정렬감이 뛰어난 외곽.",
      hasInternalCheck: true
    },
    {
      key: "s6",
      code: "S6",
      name: "지오메트릭 미니멀 도장",
      prims: "3도형",
      desc: "작은 원형 노브 + 매끈한 아치 본체 + 바닥선. 보류 아이콘과 기하학적 리듬 통일.",
      hasInternalCheck: false
    }
  ];

  function glyphDef(key) {
    if (key === "s3s2") return FEATURED_DEF;
    for (var i = 0; i < GLYPH_DEFS.length; i++) {
      if (GLYPH_DEFS[i].key === key) return GLYPH_DEFS[i];
    }
    return FEATURED_DEF;
  }

  function stampBasePrimitives(glyphKey, filled) {
    switch (glyphKey) {
      case "s1":
        return (
          '<path d="M5.8 3.6a2.2 2.2 0 1 1 4.4 0c0 1.2-1 1.8-1 3v1.1h2.7c.7 0 1.2.5 1.2 1.2v1.7H2.9V8.9c0-.7.5-1.2 1.2-1.2h2.7V6.6c0-1.2-1-1.8-1-3z" ' +
            'stroke-width="1.7" ' + (filled ? 'fill="currentColor" fill-opacity="0.32"' : 'fill="none"') + "/>" +
          '<path d="M2.6 13.5h10.8" stroke-width="1.8"/>'
        );

      case "s3":
        // Solid tilted S3 (matching S2 exact mass & silhouette per Owner #p1114)
        return (
          '<g transform="translate(-0.25,-1.05) rotate(-18 8 11.4)">' +
            '<path fill="currentColor" stroke="none" d="' + SOLID_STAMP_BODY + '"/>' +
          "</g>" +
          SOLID_STAMP_PAD
        );

      case "s4":
        return (
          '<circle cx="8" cy="8" r="5.5" stroke-width="1.85" ' +
            (filled ? 'fill="currentColor" fill-opacity="0.26"' : 'fill="none"') + "/>" +
          '<path d="M5.3 8.1l1.9 2 3.6-4" stroke-width="2"/>'
        );

      case "s5":
        return (
          '<rect x="2.6" y="2.6" width="10.8" height="10.8" rx="2.7" stroke-width="1.85" ' +
            (filled ? 'fill="currentColor" fill-opacity="0.26"' : 'fill="none"') + "/>" +
          '<path d="M5.3 8.2l1.9 1.9 3.6-3.9" stroke-width="2"/>'
        );

      case "s6":
        return (
          '<circle cx="8" cy="3.5" r="1.8" fill="currentColor" stroke="none"/>' +
          '<path d="M3 10.6a5 5 0 0 1 10 0z" stroke-width="1.75" ' +
            (filled ? 'fill="currentColor" fill-opacity="0.34"' : 'fill="none"') + "/>" +
          '<path d="M2.5 13.6h11" stroke-width="1.85"/>'
        );

      case "s2":
      default:
        return (
          '<path fill="currentColor" stroke="none" d="' + SOLID_STAMP_BODY + '"/>' +
          SOLID_STAMP_PAD
        );
    }
  }

  /**
   * Builds the kinetic S3->S2 SVG using CSS transform-transitioned .rs-body.
   */
  function kineticStampSvg(stateName, extraTransform) {
    var pose = poseForState(stateName);
    var inner =
      '<g class="rs-body">' +
        '<path fill="currentColor" stroke="none" d="' + SOLID_STAMP_BODY + '"/>' +
      "</g>" +
      SOLID_STAMP_PAD;
    if (extraTransform) {
      return '<g class="rs-kinetic" data-rs-pose="' + pose + '" transform="' + extraTransform + '">' + inner + "</g>";
    }
    return '<svg class="i rs-kinetic" data-rs-pose="' + pose + '" viewBox="0 0 16 16" aria-hidden="true">' + inner + "</svg>";
  }

  /* ------------------------------------------------------------------------
   * Header Icon Renderer: Glyph (S3->S2 / S1..S6) x State Family (A/B/C) x 5
   * ---------------------------------------------------------------------- */
  function stampHeaderSvg(glyphKey, variant, stateName) {
    var isKinetic = glyphKey === "s3s2";
    var filled = stateName === "committed-on";
    var gDef = glyphDef(glyphKey);

    // Family B (settled default) or OFF: pure single glyph — zero badge clutter
    if (variant === "b" || stateName === "off") {
      if (isKinetic) {
        return kineticStampSvg(stateName);
      }
      return (
        '<svg class="i" viewBox="0 0 16 16" aria-hidden="true">' +
          stampBasePrimitives(glyphKey, filled) +
        "</svg>"
      );
    }

    // Optional A/C reference mini-badges
    var cue = "";
    if (variant === "a") {
      if (stateName === "staged-on") {
        cue = '<circle cx="13.2" cy="2.9" r="2.1" fill="currentColor" stroke="none"/>';
      } else if (stateName === "committed-on") {
        cue =
          '<circle cx="13" cy="3" r="2.8" fill="var(--wb-topic)" stroke="none"/>' +
          '<circle cx="13" cy="3" r="1.9" fill="currentColor" stroke="none"/>';
      } else if (stateName === "held-on" || stateName === "held-off") {
        cue =
          '<circle cx="11.4" cy="2.8" r="1.15" fill="currentColor" stroke="none"/>' +
          '<circle cx="14.3" cy="2.8" r="1.15" fill="currentColor" stroke="none"/>';
      } else if (stateName === "staged-off") {
        cue = '<path d="M10.4 4.8l4.4-3.4" stroke-width="2.1"/>';
      }
    } else if (variant === "c") {
      if (stateName === "staged-off") {
        cue = '<path d="M10.2 10.6l4.1 4.1M14.3 10.6l-4.1 4.1" stroke-width="1.9"/>';
      } else if (stateName === "held-on" || stateName === "held-off") {
        cue =
          '<circle cx="11.2" cy="13.2" r="1.2" fill="currentColor" stroke="none"/>' +
          '<circle cx="14.2" cy="13.2" r="1.2" fill="currentColor" stroke="none"/>';
      } else if (!gDef.hasInternalCheck) {
        cue =
          '<circle cx="12.4" cy="12.2" r="3.1" fill="var(--wb-topic)" stroke="none"/>' +
          '<path d="M10.3 12.2l1.4 1.5 2.7-2.9" stroke-width="1.9"/>';
      } else {
        cue = '<circle cx="13.2" cy="2.9" r="2.1" fill="currentColor" stroke="none"/>';
      }
    }

    var tx = variant === "c" ? 0 : 0.1;
    var ty = variant === "a" ? 2.1 : 0.6;
    if (isKinetic) {
      return (
        '<svg class="i" viewBox="0 0 16 16" aria-hidden="true">' +
          kineticStampSvg(stateName, "translate(" + tx + "," + ty + ") scale(0.84)") +
          cue +
        "</svg>"
      );
    }
    return (
      '<svg class="i" viewBox="0 0 16 16" aria-hidden="true">' +
        '<g transform="translate(' + tx + "," + ty + ') scale(0.84)">' +
          stampBasePrimitives(glyphKey, filled) +
        "</g>" +
        cue +
      "</svg>"
    );
  }

  /* ------------------------------------------------------------------------
   * Composer Pair Icons (26x16):
   *   For S3->S2 (settled):
   *     - Enable:  flat stamped-down solid S2 + crisp minimal 3-ray lit spark
   *     - Disable: tilted solid S3 + crisp minimal 2-prong unplugged mark
   * ---------------------------------------------------------------------- */
  function stampPairSvg(glyphKey, isEnable) {
    var effectiveGlyph = glyphKey === "s3s2" ? (isEnable ? "s2" : "s3") : glyphKey;
    var stampY = glyphKey === "s3s2" && isEnable ? 2.0 : 1.2;
    var stampG =
      '<g transform="translate(0.4,' + stampY + ') scale(0.84)">' +
        stampBasePrimitives(effectiveGlyph, isEnable) +
      "</g>";

    if (isEnable) {
      return (
        '<svg class="i i-stamp-pair" viewBox="0 0 26 16" aria-hidden="true">' +
          stampG +
          '<circle cx="20.4" cy="8.6" r="2.6" fill="currentColor" stroke="none"/>' +
          '<path d="M20.4 2.2v1.8M16.1 4.2l1.2 1.2M24.7 4.2l-1.2 1.2" stroke-width="1.75"/>' +
        "</svg>"
      );
    }

    return (
      '<svg class="i i-stamp-pair" viewBox="0 0 26 16" aria-hidden="true">' +
        stampG +
        '<path d="M16.2 4.6v6.8" stroke-width="1.9"/>' +
        '<path d="M19.3 6.3h1.8M19.3 9.7h1.8" stroke-width="1.75"/>' +
        '<path fill="currentColor" stroke="none" d="M21.1 4.7h1.5a2.8 2.8 0 0 1 0 5.6v1h-1.5z"/>' +
        '<path d="M24.6 8h1" stroke-width="1.7"/>' +
      "</svg>"
    );
  }

  /* ------------------------------------------------------------------------
   * Composer Capsule HTML Builder (Layouts 1 / 2 / 3 — default Layout 3)
   * ---------------------------------------------------------------------- */
  function buildCapsuleHtml(opts) {
    var layout = String(opts.layout || ui.capsuleLayout);
    var glyphKey = opts.glyphKey || ui.stampGlyph;
    var isEnable = !!opts.enable;
    var topicTitle = opts.topicTitle || SAMPLE_TOPIC_TITLE;
    var removeAttr = opts.removeTopicId ? ' data-remove-action="' + esc(opts.removeTopicId) + '"' : "";
    var actionWord = isEnable ? "자율승인" : "수동복귀";
    var stateText = isEnable ? "자율 승인 ON" : "수동 복귀";
    var tooltip = "[" + topicTitle + "] 전송 시 " + (isEnable ? "자율 승인(Rubber-Stamp) 활성화" : "자율 승인 해제 → 수동 승인 복귀") + " (클릭 × 또는 헤더 토글로 취소)";
    var cls = "rs-cap " + (isEnable ? "is-enable" : "is-disable") + " layout-" + layout;

    var inner = "";
    if (layout === "1") {
      inner =
        '<span class="rs-cap-ico">' + stampPairSvg(glyphKey, isEnable) + "</span>" +
        '<span class="rs-cap-topic">' + esc(topicTitle) + "</span>";
    } else if (layout === "2") {
      inner =
        '<span class="rs-cap-ico">' + stampPairSvg(glyphKey, isEnable) + "</span>" +
        '<span class="rs-cap-topic">' + esc(topicTitle) + "</span>" +
        '<span class="rs-cap-sep">·</span>' +
        '<span class="rs-cap-state">' + actionWord + (isEnable ? " ON" : "") + "</span>";
    } else {
      inner =
        '<span class="rs-cap-badge">' +
          '<span class="rs-cap-ico">' + stampPairSvg(glyphKey, isEnable) + "</span>" +
          "<span>" + stateText + "</span>" +
        "</span>" +
        '<span class="rs-cap-topic">' + esc(topicTitle) + "</span>";
    }

    var closeBtn = opts.readonly
      ? ""
      : '<button type="button" class="unchip" title="대기 중인 전환 취소 (DB 변경 없음)" aria-label="' + esc(stateText) + ' 취소"' + removeAttr + ">" + iconSvg("x") + "</button>";

    return '<span class="' + cls + '" title="' + esc(tooltip) + '">' + inner + closeBtn + "</span>";
  }

  function esc(str) {
    return String(str == null ? "" : str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function syncLiveBadges() {
    var def = glyphDef(ui.stampGlyph);
    var txt = "현재 도장: " + def.code + " · " + def.name;
    var b1 = document.getElementById("s1-glyph-badge");
    var b2 = document.getElementById("s2-glyph-badge");
    if (b1) b1.textContent = txt;
    if (b2) b2.textContent = txt;
    document.querySelectorAll("[data-set-glyph]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", String(btn.getAttribute("data-set-glyph") === ui.stampGlyph));
    });
  }

  /**
   * In-place update for Section 0's interactive OFF <-> ON demo so the SVG
   * .rs-body transform smoothly animates without recreating DOM nodes.
   */
  function syncHeroDemoInPlace() {
    var stateName = ui.heroOn ? "committed-on" : "off";
    var pose = poseForState(stateName);
    var zoomBtn = document.getElementById("s0-hero-zoom-btn");
    var miniBtn = document.getElementById("s0-hero-mini-btn");
    var labelEl = document.getElementById("s0-hero-state-lbl");
    var subEl = document.getElementById("s0-hero-state-sub");
    var toggleBtn = document.getElementById("s0-hero-toggle");
    var barMock = document.getElementById("s0-hero-bar-mock");

    [zoomBtn, miniBtn].forEach(function (btn) {
      if (!btn) return;
      btn.setAttribute("data-rs-state", stateName);
      btn.setAttribute("aria-pressed", String(ui.heroOn));
      var svg = btn.querySelector && btn.querySelector(".rs-kinetic");
      if (svg) svg.setAttribute("data-rs-pose", pose);
    });
    if (labelEl) labelEl.textContent = ui.heroOn ? "Committed ON · 찍힘 완료 (S2)" : "OFF · 기울어진 대기 (S3)";
    if (subEl) subEl.textContent = ui.heroOn ? "0° 바닥 밀착 · 따뜻한 점등 톤" : "-18° 들림 · 중립 솔리드 실루엣";
    if (toggleBtn) toggleBtn.textContent = ui.heroOn ? "OFF(기울임)로 들기" : "ON(찍힘)으로 누르기";
    if (barMock) {
      barMock.className = "s0-demo-bar" + (ui.heroOn ? " is-active" : "");
    }
  }

  /* ------------------------------------------------------------------------
   * Section 0 Renderer: Featured S3->S2 Hero + Reference S1..S6 Cards
   * ---------------------------------------------------------------------- */
  var HERO_STEPS = [
    { state: "off", title: "OFF", sub: "기울임 S3 (-18°)" },
    { state: "staged-on", title: "Staged ON", sub: "0° 점선 대기" },
    { state: "held-on", title: "Held/Queued", sub: "보류 점선 큐" },
    { state: "committed-on", title: "Committed ON", sub: "찍힘 S2 · 점등" },
    { state: "staged-off", title: "Staged OFF", sub: "들림 S3 · 복귀" }
  ];

  function renderSection0() {
    var root = document.getElementById("s0-mount");
    if (!root) return;

    var stName = ui.heroOn ? "committed-on" : "off";
    var html = '<div class="s0-wrap">';

    // Featured Owner-proposed S3->S2 kinetic hero
    html += '<article class="s0-hero">';
    html += '<div class="s0-hero-info">';
    html += '<div class="s0-hero-badges">';
    html += '<span class="s0-hero-tag">오너 제안안 · 기본값</span>';
    html += '<span class="s0-hero-settled">확정: B안 · 필+3px 바 · 3안 캡슐</span>';
    html += "</div>";
    html += '<h3 class="s0-hero-title">S3→S2 기울임→찍힘 솔리드 전환</h3>';
    html += '<p class="s0-hero-desc">동일한 솔리드 도장 본체(2도형)가 <strong>OFF에서는 -18°로 살짝 들려 대기</strong>하고, <strong>ON 확정 시 0°로 바닥 패드에 찍히며 따뜻한 점등 톤</strong>으로 전환됩니다. 우측 버튼으로 실제 모션을 바로 시연해 보세요.</p>';
    html += "</div>";

    html += '<div class="s0-hero-demo">';
    html += '<div class="s0-hero-demo-top">';
    html += '<div class="s0-demo-stage">';
    html += '<button type="button" id="s0-hero-zoom-btn" class="wb-hdr-btn wb-rs-btn is-hero-zoom is-kinetic-btn" data-hero-toggle="1" data-rs-variant="b" data-rs-state="' + stName + '" aria-pressed="' + String(ui.heroOn) + '" title="클릭하여 OFF ↔ ON 찍힘 애니메이션 시연">' + kineticStampSvg(stName) + "</button>";
    html += '<div class="s0-demo-state"><b id="s0-hero-state-lbl">' + (ui.heroOn ? "Committed ON · 찍힘 완료 (S2)" : "OFF · 기울어진 대기 (S3)") + '</b><span id="s0-hero-state-sub">' + (ui.heroOn ? "0° 바닥 밀착 · 따뜻한 점등 톤" : "-18° 들림 · 중립 솔리드 실루엣") + "</span></div>";
    html += "</div>";
    html += '<button type="button" id="s0-hero-toggle" class="s0-demo-toggle" data-hero-toggle="1">' + (ui.heroOn ? "OFF(기울임)로 들기" : "ON(찍힘)으로 누르기") + "</button>";
    html += "</div>";
    html += '<div id="s0-hero-bar-mock" class="s0-demo-bar">';
    html += '<span>실제 24×24 헤더 위치 미리보기</span>';
    html += '<span class="s0-demo-bar-acts">';
    html += '<span class="wb-hdr-btn">' + iconSvg("pen") + "</span>";
    html += '<button type="button" id="s0-hero-mini-btn" class="wb-hdr-btn wb-rs-btn is-kinetic-btn" data-hero-toggle="1" data-rs-variant="b" data-rs-state="' + stName + '" aria-pressed="' + String(ui.heroOn) + '" title="실제 크기 클릭 시연">' + kineticStampSvg(stName) + "</button>";
    html += '<span class="wb-hdr-btn wb-topic-hold">' + iconSvg("pause") + "</span>";
    html += '<span class="wb-hdr-btn wb-topic-close">' + iconSvg("x") + "</span>";
    html += "</span></div>";
    html += "</div>";

    // 5-state S3->S2 strip inside hero
    html += '<div class="s0-hero-strip">';
    HERO_STEPS.forEach(function (step) {
      html += '<div class="s0-hero-step">';
      html += '<span class="wb-hdr-btn wb-rs-btn is-kinetic-btn" data-rs-variant="b" data-rs-state="' + step.state + '">' + kineticStampSvg(step.state) + "</span>";
      html += '<span class="s0-hero-step-txt"><b>' + esc(step.title) + "</b><span>" + esc(step.sub) + "</span></span>";
      html += "</div>";
    });
    html += "</div>";
    html += "</article>";

    // Reference S1..S6 header label + quick reset back to S3->S2
    html += '<div class="s0-ref-label">';
    html += '<span>참조용 단일 본체 시안 (S1~S6 · 클릭하여 비교 가능)</span>';
    if (ui.stampGlyph !== "s3s2") {
      html += '<button type="button" data-set-glyph="s3s2">오너 제안안 S3→S2로 복귀</button>';
    }
    html += "</div>";

    html += '<div class="s0-grid">';
    GLYPH_DEFS.forEach(function (g) {
      var selected = g.key === ui.stampGlyph;
      html += '<button type="button" class="s0-card" data-set-glyph="' + g.key + '" aria-pressed="' + String(selected) + '">';
      html += '<div class="s0-card-top">';
      html += '<span class="s0-title"><span class="s0-key">' + esc(g.code) + "</span><span>" + esc(g.name) + "</span></span>";
      html += '<span class="s0-prim">' + esc(g.prims) + "</span>";
      html += "</div>";
      html += '<div class="s0-stage">';
      ["off", "committed-on"].forEach(function (st) {
        var stLbl = st === "off" ? "OFF · 24/16/14px" : "ON · 24/16/14px";
        html += '<div class="s0-swatch">';
        html += '<div class="s0-swatch-row">';
        html += '<span class="wb-hdr-btn wb-rs-btn is-zoom" data-rs-variant="b" data-rs-state="' + st + '">' + stampHeaderSvg(g.key, "b", st) + "</span>";
        html += '<span class="wb-hdr-btn wb-rs-btn is-16" data-rs-variant="b" data-rs-state="' + st + '">' + stampHeaderSvg(g.key, "b", st) + "</span>";
        html += '<span class="wb-hdr-btn wb-rs-btn is-14" data-rs-variant="b" data-rs-state="' + st + '">' + stampHeaderSvg(g.key, "b", st) + "</span>";
        html += "</div>";
        html += '<span class="s0-swatch-lbl">' + stLbl + "</span>";
        html += "</div>";
      });
      html += "</div>";
      html += '<div class="s0-desc">' + esc(g.desc) + "</div>";
      html += '<div class="s0-sel-mark"><span>' + (selected ? "선택됨 · 아래 전체 반영 중" : "클릭하여 참조 적용") + "</span><span>" + (selected ? "●" : "○") + "</span></div>";
      html += "</button>";
    });
    html += "</div>";

    html += "</div>";
    root.innerHTML = html;
  }

  /* ------------------------------------------------------------------------
   * Section 1 Renderer: A / B / C x 5 States + Active Header Preview
   * ---------------------------------------------------------------------- */
  var STATE_DEFS = [
    { key: "off", label: "OFF", sub: "기본 · 들림" },
    { key: "staged-on", label: "Staged ON", sub: "전송 대기" },
    { key: "held-on", label: "Held/Queued", sub: "보류 큐 대기" },
    { key: "committed-on", label: "Committed ON", sub: "찍힘 · 점등" },
    { key: "staged-off", label: "Staged OFF", sub: "복귀 대기" }
  ];

  var VARIANT_DEFS = [
    {
      key: "b",
      title: "B안 · 단일 도장 + 톤/테두리 표현",
      tag: "확정 · (9958)=b",
      settled: true,
      desc: "배지 없이 단일 도장만 두어 시인성을 극대화하고 상태는 점선·점등 톤으로 구분. S3→S2 전환과 가장 자연스럽게 결합."
    },
    {
      key: "a",
      title: "A안 · 도장 + 1획 미니 상태 배지",
      tag: "비교 참조",
      settled: false,
      desc: "도장 우상단에 최소 획수 배지(ON 점, 보류 '..', 복귀 '/')를 결합해 헤더만으로 전 상태를 구분."
    },
    {
      key: "c",
      title: "C안 · 도장 + 단순 결재 마크",
      tag: "비교 참조",
      settled: false,
      desc: "비인장 도장은 우하단 1획 체크(✓)/해제(✕)/보류('..') 결합, 인장형(S4/S5)은 코너 점으로 단순화."
    }
  ];

  function renderSection1() {
    var root = document.getElementById("s1-mount");
    if (!root) return;

    var g = ui.stampGlyph;
    var isKinetic = g === "s3s2";
    var html = '<div class="s1-grid">';
    VARIANT_DEFS.forEach(function (v) {
      html += '<article class="s1-variant' + (v.settled ? " is-settled" : "") + '">';
      html += '<div class="s1-vhead">';
      html += '<div class="s1-vname"><span>' + esc(v.title) + '</span><span class="s1-vtag' + (v.settled ? " settled" : "") + '">' + esc(v.tag) + "</span></div>";
      html += '<div class="s1-vdesc">' + esc(v.desc) + "</div>";
      html += "</div>";

      html += '<div class="s1-states">';
      STATE_DEFS.forEach(function (st) {
        html += '<div class="s1-cell">';
        html += '<div class="s1-state-label"><span>' + esc(st.label) + '</span><span class="s1-state-sub">' + esc(st.sub) + "</span></div>";
        html += '<div class="s1-zoom-row">';
        html += '<button type="button" class="wb-hdr-btn wb-rs-btn is-zoom' + (isKinetic ? " is-kinetic-btn" : "") + '" data-rs-variant="' + v.key + '" data-rs-state="' + st.key + '" tabindex="-1" aria-label="' + esc(v.title + " " + st.label) + '">' + stampHeaderSvg(g, v.key, st.key) + "</button>";
        html += '<div class="s1-zoom-meta">확대 1.5×<br>실제 24×24 ↓</div>';
        html += "</div>";
        html += '<div class="s1-mini-bar" aria-label="실제 헤더 버튼 순서">';
        html += '<button type="button" class="wb-hdr-btn" title="토픽 메모" tabindex="-1">' + iconSvg("pen") + "</button>";
        html += '<span class="rs-spotlight"><button type="button" class="wb-hdr-btn wb-rs-btn' + (isKinetic ? " is-kinetic-btn" : "") + '" data-rs-variant="' + v.key + '" data-rs-state="' + st.key + '" title="자율 승인 (' + esc(st.sub) + ')" tabindex="-1">' + stampHeaderSvg(g, v.key, st.key) + "</button></span>";
        html += '<button type="button" class="wb-hdr-btn wb-topic-hold" title="일시 보류" tabindex="-1">' + iconSvg("pause") + "</button>";
        html += '<button type="button" class="wb-hdr-btn wb-topic-close" title="토픽 닫기" tabindex="-1">' + iconSvg("x") + "</button>";
        html += "</div>";
        html += "</div>";
      });
      html += "</div>";
      html += "</article>";
    });

    // Subtle full-width header scanability comparison (OFF vs Committed ON)
    html += '<div class="s1-full-preview">';
    html += '<div class="s1-subhead">실제 토픽 카드 헤더 비교 — 확정안 (9959)=a: \'자율 승인\' 필 + 3px 좌측 액센트 바</div>';

    html += '<div class="wb-topic-mock">';
    html += '<div class="tbar">';
    html += '<span class="wb-state-pill discuss">' + iconSvg("discuss") + '<b>18분</b></span>';
    html += '<span class="tlead"><span class="tname">고정 패널 시너리 팝업 시 검정 화면 버그</span></span>';
    html += '<span class="tago">방금</span>';
    html += '<span class="chip policy" title="정책 질문 1건">?</span>';
    html += '<span class="wb-tbar-actions">';
    html += '<button type="button" class="wb-hdr-btn" title="토픽 메모" tabindex="-1">' + iconSvg("pen") + "</button>";
    html += '<button type="button" class="wb-hdr-btn wb-rs-btn' + (isKinetic ? " is-kinetic-btn" : "") + '" data-rs-variant="' + ui.iconVariant + '" data-rs-state="off" title="자율 승인 켜기 (전송 대기 등록)" tabindex="-1">' + stampHeaderSvg(g, ui.iconVariant, "off") + "</button>";
    html += '<button type="button" class="wb-hdr-btn wb-topic-hold" title="보류" tabindex="-1">' + iconSvg("pause") + "</button>";
    html += '<button type="button" class="wb-hdr-btn wb-topic-close" title="닫기" tabindex="-1">' + iconSvg("x") + "</button>";
    html += "</span></div></div>";

    html += '<div class="wb-topic-mock is-stamp-active">';
    html += '<div class="tbar">';
    html += '<span class="wb-state-pill impl">' + iconSvg("impl") + '<b>12분</b></span>';
    html += '<span class="tlead"><span class="tname">원격 빌드 캐시 정리 주기 자동화</span><span class="rs-active-pill" title="자율 승인(Rubber-Stamp) 모드 활성"><span class="rs-dot" aria-hidden="true"></span>자율 승인</span></span>';
    html += '<span class="tago">3분 전</span>';
    html += '<span class="chip ok" title="확인 1건">!</span>';
    html += '<span class="wb-tbar-actions">';
    html += '<button type="button" class="wb-hdr-btn" title="토픽 메모" tabindex="-1">' + iconSvg("pen") + "</button>";
    html += '<button type="button" class="wb-hdr-btn wb-rs-btn' + (isKinetic ? " is-kinetic-btn" : "") + '" data-rs-variant="' + ui.iconVariant + '" data-rs-state="committed-on" title="자율 승인 끄기 (수동 복귀 대기 등록)" tabindex="-1">' + stampHeaderSvg(g, ui.iconVariant, "committed-on") + "</button>";
    html += '<button type="button" class="wb-hdr-btn wb-topic-hold" title="보류" tabindex="-1">' + iconSvg("pause") + "</button>";
    html += '<button type="button" class="wb-hdr-btn wb-topic-close" title="닫기" tabindex="-1">' + iconSvg("x") + "</button>";
    html += "</span></div></div>";

    html += "</div></div>";
    root.innerHTML = html;
  }

  /* ------------------------------------------------------------------------
   * Section 2 Renderer: Composer Capsule Layouts 1 / 2 / 3 (Layout 3 settled)
   * ---------------------------------------------------------------------- */
  var CAPSULE_DEFS = [
    {
      key: "3",
      title: "3안 · 재사용 스테이징 액션 공통 문법 (배지 분리형)",
      settled: true,
      note: "확정 · (9960)=a — [찍힌 S2+스파크 | 자율 승인 ON] · [기울임 S3+플러그 | 수동 복귀]",
      pros: "<b>장점</b> 자율승인 외 향후 보류·닫기 등 전달 시점 확정 액션과 문법 100% 일관",
      cons: "<b>구조</b> [액션 배지] + 대상 토픽명 + [×] 공통 컴포넌트화",
      showFuture: true
    },
    {
      key: "1",
      title: "1안 · 컴팩트 아이콘 + 토픽명",
      settled: false,
      note: "비교 참조 · 공간 효율 최우선",
      pros: "<b>장점</b> 다수 토픽 대기 시에도 한 줄 유지",
      cons: "<b>고려</b> 처음 보는 사용자는 플러그 아이콘 의미를 툴팁으로 확인",
      showFuture: false
    },
    {
      key: "2",
      title: "2안 · 아이콘 + 토픽명 + 짧은 상태 라벨",
      settled: false,
      note: "비교 참조 · 텍스트 보강형",
      pros: "<b>장점</b> 툴팁 없이도 ON/수동복귀 전환 방향 즉시 인지",
      cons: "<b>고려</b> 캡슐당 약 45~55px 더 넓어짐",
      showFuture: false
    }
  ];

  function renderSection2() {
    var root = document.getElementById("s2-mount");
    if (!root) return;

    var html = '<div class="s2-list">';
    CAPSULE_DEFS.forEach(function (c) {
      html += '<article class="s2-card' + (c.settled ? " is-settled" : "") + '">';
      html += '<div class="s2-head">';
      html += '<div class="s2-title"><span>' + esc(c.title) + "</span>" + (c.settled ? '<span class="s2-settled-tag">확정 · (9960)=a</span>' : "") + "</div>";
      html += '<div class="s2-note">' + esc(c.note) + "</div>";
      html += "</div>";

      html += '<div class="composer">';
      html += '<div class="cchips">';
      html += '<span class="achip"><b>(9954)</b><span>a</span><button type="button" class="unchip" tabindex="-1" aria-label="답변 제거">' + iconSvg("x") + "</button></span>";
      html += buildCapsuleHtml({ layout: c.key, glyphKey: ui.stampGlyph, enable: true, topicTitle: SAMPLE_TOPIC_TITLE });
      html += buildCapsuleHtml({ layout: c.key, glyphKey: ui.stampGlyph, enable: false, topicTitle: SAMPLE_TOPIC_TITLE });
      if (c.showFuture) {
        html += '<span class="rs-cap layout-3 is-future" title="향후 확장 예시: 동일한 전달 시점 확정 문법"><span class="rs-cap-badge">' + iconSvg("pause") + '<span>일시보류</span></span><span class="rs-cap-topic">다른 토픽 확장 예시</span><button type="button" class="unchip" tabindex="-1" aria-label="예시">' + iconSvg("x") + "</button></span>";
      }
      html += "</div>";
      html += '<div class="crow">';
      html += '<div class="cfield"><input type="text" readonly value="" placeholder="메시지 없이 캡슐만 전송해도 유효합니다 (Enter 전송)"></div>';
      html += '<button type="button" class="csend" tabindex="-1" title="전송">' + iconSvg("send") + "</button>";
      html += "</div>";
      html += "</div>";

      html += '<div class="s2-pros"><span>' + c.pros + "</span><span>" + c.cons + "</span></div>";
      html += "</article>";
    });
    html += "</div>";
    root.innerHTML = html;
  }

  /* ------------------------------------------------------------------------
   * Section 3 Renderer: Live Interactive Sandbox (in-place stamp transitions!)
   * ---------------------------------------------------------------------- */
  var sbRenderedSignature = "";

  function stateLabelKo(visual) {
    switch (visual) {
      case "staged-on": return "전송 대기 (0° ON 예약)";
      case "staged-off": return "전송 대기 (-18° OFF 예약)";
      case "held-on": return "보류 큐 대기 (ON 예정 · DB는 OFF)";
      case "held-off": return "보류 큐 대기 (OFF 예정 · DB는 ON)";
      case "committed-on": return "자율 승인 활성 (찍힘 S2 · DB=ON)";
      default: return "수동 승인 (기울임 S3 · DB=OFF)";
    }
  }

  function showToast(msg, warn) {
    ui.toast = msg;
    ui.toastWarn = !!warn;
    if (ui.toastTimer) clearTimeout(ui.toastTimer);
    renderToast();
    ui.toastTimer = setTimeout(function () {
      ui.toast = null;
      renderToast();
    }, 3600);
  }

  function renderToast() {
    var el = document.getElementById("sb-toast");
    if (!el) return;
    if (!ui.toast) {
      el.hidden = true;
      el.textContent = "";
      return;
    }
    el.hidden = false;
    el.className = "sb-toast" + (ui.toastWarn ? " warn" : "");
    el.textContent = ui.toast;
  }

  /**
   * Patches existing topic card DOM nodes in place whenever glyph/variant
   * didn't change so CSS transform transitions on .rs-body animate smoothly.
   */
  function syncSandboxTopics(snap) {
    var topicsEl = document.getElementById("sb-topics");
    if (!topicsEl) return;

    var sig = ui.stampGlyph + "|" + ui.iconVariant + "|" + snap.topics.map(function (t) { return t.id; }).join(",");
    var isKinetic = ui.stampGlyph === "s3s2";

    if (sbRenderedSignature === sig && topicsEl.querySelectorAll && topicsEl.querySelectorAll("[data-topic-card]").length === snap.topics.length) {
      snap.topics.forEach(function (t) {
        var vs = API.getTopicVisualState(t.id);
        var active = t.rubberStamp;
        var card = topicsEl.querySelector('[data-topic-card="' + t.id + '"]');
        if (card) {
          card.className = "wb-topic-mock" + (active ? " is-stamp-active" : "");
          var pillSlot = card.querySelector("[data-rs-pill-slot]");
          if (pillSlot) {
            pillSlot.innerHTML = active ? '<span class="rs-active-pill" title="자율 승인 활성"><span class="rs-dot" aria-hidden="true"></span>자율 승인</span>' : "";
          }
          var dbBadge = card.querySelector("[data-rs-db-badge]");
          if (dbBadge) {
            dbBadge.className = "sb-db-badge" + (active ? " is-on" : "");
            dbBadge.textContent = "DB: " + (active ? "ON" : "OFF");
          }
          var uiState = card.querySelector("[data-rs-ui-state]");
          if (uiState) uiState.textContent = stateLabelKo(vs);
          var tago = card.querySelector(".tago");
          if (tago) tago.textContent = t.updatedAt;
          var btn = card.querySelector('[data-toggle-stamp="' + t.id + '"]');
          if (btn) {
            btn.setAttribute("data-rs-state", vs);
            btn.setAttribute("aria-pressed", String(active));
            var svg = btn.querySelector(".rs-kinetic");
            if (svg) svg.setAttribute("data-rs-pose", poseForState(vs));
            else btn.innerHTML = stampHeaderSvg(ui.stampGlyph, ui.iconVariant, vs);
          }
          // Sync open ask selection states
          t.asks.forEach(function (ask) {
            var picked = snap.stagedAnswers.find(function (a) { return a.id === ask.id; });
            if (ask.kind === "policy") {
              card.querySelectorAll('button[data-pick-ask="' + ask.id + '"]').forEach(function (ob) {
                ob.setAttribute("aria-pressed", String(!!(picked && picked.answer === ob.getAttribute("data-pick-val"))));
              });
            } else {
              var cb = card.querySelector('input[data-pick-ask="' + ask.id + '"]');
              if (cb) cb.checked = !!(picked && picked.answer === "ok");
            }
          });
        }
      });
      return;
    }

    sbRenderedSignature = sig;
    var tHtml = "";
    snap.topics.forEach(function (t) {
      var vs = API.getTopicVisualState(t.id);
      var active = t.rubberStamp;
      var btnTitle = vs === "staged-on" || vs === "staged-off"
        ? "다시 클릭하여 대기 중인 전환 취소 (no-op)"
        : (vs === "held-on" || vs === "held-off"
          ? "보류 큐 대기 중 (보류 취소로 복원 가능)"
          : (active ? "자율 승인 끄기 (수동 복귀 캡슐 스테이징)" : "자율 승인 켜기 (활성화 캡슐 스테이징)"));

      tHtml += '<article class="wb-topic-mock' + (active ? " is-stamp-active" : "") + '" data-topic-card="' + esc(t.id) + '">';
      tHtml += '<div class="tbar">';
      tHtml += '<span class="wb-state-pill ' + esc(t.state) + '">' + iconSvg(t.state) + "<b>" + esc(t.eta) + "</b></span>";
      tHtml += '<span class="tlead">';
      tHtml += '<span class="tname" title="' + esc(t.title) + '">' + esc(t.title) + "</span>";
      tHtml += '<span data-rs-pill-slot="1">' + (active ? '<span class="rs-active-pill" title="자율 승인 활성"><span class="rs-dot" aria-hidden="true"></span>자율 승인</span>' : "") + "</span>";
      tHtml += "</span>";
      tHtml += '<span class="tago">' + esc(t.updatedAt) + "</span>";
      tHtml += '<span class="wb-tbar-actions">';
      tHtml += '<button type="button" class="wb-hdr-btn" title="토픽 메모 (데모)" data-demo-noop="토픽 메모">' + iconSvg("pen") + "</button>";
      tHtml += '<button type="button" class="wb-hdr-btn wb-rs-btn' + (isKinetic ? " is-kinetic-btn" : "") + '" data-toggle-stamp="' + esc(t.id) + '" data-rs-variant="' + ui.iconVariant + '" data-rs-state="' + vs + '" aria-pressed="' + String(active) + '" title="' + esc(btnTitle) + '" aria-label="' + esc(btnTitle) + '">' + stampHeaderSvg(ui.stampGlyph, ui.iconVariant, vs) + "</button>";
      tHtml += '<button type="button" class="wb-hdr-btn wb-topic-hold" title="일시 보류 (데모)" data-demo-noop="일시 보류">' + iconSvg("pause") + "</button>";
      tHtml += '<button type="button" class="wb-hdr-btn wb-topic-close" title="토픽 닫기 (데모)" data-demo-noop="토픽 닫기">' + iconSvg("x") + "</button>";
      tHtml += "</span></div>";

      tHtml += '<div class="sb-topic-body">';
      tHtml += '<div class="sb-recap">' + esc(t.recap) + "</div>";
      tHtml += '<div class="sb-db-row">';
      tHtml += '<span class="sb-db-badge' + (active ? " is-on" : "") + '" data-rs-db-badge="1">DB: ' + (active ? "ON" : "OFF") + "</span>";
      tHtml += '<span class="sb-ui-state" data-rs-ui-state="1">' + esc(stateLabelKo(vs)) + "</span>";
      tHtml += "</div>";

      t.asks.forEach(function (ask) {
        var picked = snap.stagedAnswers.find(function (a) { return a.id === ask.id; });
        if (ask.kind === "policy") {
          tHtml += '<div class="ask-card">';
          tHtml += '<div class="ask-cbar"><span class="ask-id">(' + esc(ask.id) + ')</span><span>' + esc(ask.title) + "</span></div>";
          tHtml += '<div class="ask-body"><div class="ask-opts">';
          ask.options.forEach(function (o) {
            var pressed = picked && picked.answer === o.key;
            tHtml += '<button type="button" class="ask-opt" data-pick-topic="' + esc(t.id) + '" data-pick-ask="' + esc(ask.id) + '" data-pick-val="' + esc(o.key) + '" aria-pressed="' + String(!!pressed) + '"><span class="k">' + esc(o.key) + "</span><span>" + esc(o.text) + "</span></button>";
          });
          tHtml += "</div></div></div>";
        } else {
          var checked = picked && picked.answer === "ok";
          tHtml += '<label class="ask-ack">';
          tHtml += '<input type="checkbox" data-pick-topic="' + esc(t.id) + '" data-pick-ask="' + esc(ask.id) + '" data-pick-val="ok"' + (checked ? " checked" : "") + ">";
          tHtml += '<span class="ask-ack-txt"><span><span class="ask-ack-tag ' + esc(ask.kind) + '">' + esc(ask.kind) + '</span> <b>(' + esc(ask.id) + ")</b> " + esc(ask.title) + "</span>";
          tHtml += '<span class="ask-ack-detail">' + esc(ask.detail || "") + "</span></span>";
          tHtml += "</label>";
        }
      });

      tHtml += "</div></article>";
    });
    topicsEl.innerHTML = tHtml;
  }

  function renderSandbox(snap) {
    syncLiveBadges();

    document.querySelectorAll("[data-set-icon]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", String(btn.getAttribute("data-set-icon") === ui.iconVariant));
    });
    document.querySelectorAll("[data-set-layout]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", String(btn.getAttribute("data-set-layout") === ui.capsuleLayout));
    });
    document.querySelectorAll("[data-set-busy]").forEach(function (btn) {
      var isBusyBtn = btn.getAttribute("data-set-busy") === "1";
      btn.setAttribute("aria-pressed", String(isBusyBtn === snap.agentBusy));
    });

    syncSandboxTopics(snap);

    // Held Outbox & Delivered Stream
    var streamEl = document.getElementById("sb-stream");
    if (streamEl) {
      var sHtml = '<div class="sb-stream-head">';
      sHtml += '<span class="sb-stream-title">' + iconSvg("clock") + "메시지 전달 / 보류 큐 (Held " + snap.heldOutbox.length + " · Delivered " + snap.delivered.length + ")</span>";
      if (snap.heldOutbox.length) {
        sHtml += '<button type="button" class="msg-act-btn drain" data-drain-oldest="1">' + iconSvg("zap") + "에이전트 전달 확정 (턴 시작)</button>";
      }
      sHtml += "</div>";

      if (!snap.heldOutbox.length && !snap.delivered.length) {
        sHtml += '<div class="sb-stream-empty">토픽 헤더의 자율 승인 버튼을 클릭해 기울임(S3)→찍힘(S2) 전환을 확인한 뒤 전송해 보세요.</div>';
      }

      snap.delivered.slice(-3).forEach(function (m) {
        sHtml += '<div class="msg-user">';
        sHtml += '<div class="mh"><span class="deliveredtag">' + (m.via === "drained" ? "턴 시작 확정" : "즉시 전달") + "</span><span>" + esc(m.sentAt) + "</span></div>";
        sHtml += '<div class="bub">';
        if (m.answers.length || m.stagedActions.length) {
          sHtml += '<div class="hchips">';
          m.answers.forEach(function (a) {
            sHtml += '<span class="achip" style="padding-right:9px"><b>(' + esc(a.id) + ")</b><span>" + esc(a.answer) + "</span></span>";
          });
          m.stagedActions.forEach(function (act) {
            sHtml += buildCapsuleHtml({ layout: ui.capsuleLayout, glyphKey: ui.stampGlyph, enable: act.targetValue, topicTitle: act.topicTitle, readonly: true });
          });
          sHtml += "</div>";
        }
        sHtml += '<div class="msg-text' + (m.text ? "" : " is-empty") + '">' + (m.text ? esc(m.text) : "(본문 없음 · 캡슐 단독 전송)") + "</div>";
        sHtml += "</div></div>";
      });

      snap.heldOutbox.forEach(function (h) {
        sHtml += '<div class="msg-user held">';
        sHtml += '<div class="mh">';
        sHtml += '<span class="heldtag">보류 큐 대기 (DB 미변경)</span>';
        sHtml += "<span>" + esc(h.id) + " · " + esc(h.queuedAt) + "</span>";
        sHtml += '<button type="button" class="msg-act-btn cancel" data-cancel-held="' + esc(h.id) + '">' + iconSvg("x") + "보류 취소 (복원)</button>";
        sHtml += '<button type="button" class="msg-act-btn drain" data-drain-held="' + esc(h.id) + '">' + iconSvg("play") + "전달 확정</button>";
        sHtml += "</div>";
        sHtml += '<div class="bub">';
        if (h.answers.length || h.stagedActions.length) {
          sHtml += '<div class="hchips">';
          h.answers.forEach(function (a) {
            sHtml += '<span class="achip" style="padding-right:9px"><b>(' + esc(a.id) + ")</b><span>" + esc(a.answer) + "</span></span>";
          });
          h.stagedActions.forEach(function (act) {
            sHtml += buildCapsuleHtml({ layout: ui.capsuleLayout, glyphKey: ui.stampGlyph, enable: act.targetValue, topicTitle: act.topicTitle, readonly: true });
          });
          sHtml += "</div>";
        }
        sHtml += '<div class="msg-text' + (h.text ? "" : " is-empty") + '">' + (h.text ? esc(h.text) : "(본문 없음 · 캡슐 단독 보류)") + "</div>";
        sHtml += "</div></div>";
      });

      streamEl.innerHTML = sHtml;
    }

    var chipsEl = document.getElementById("sb-cchips");
    if (chipsEl) {
      var cHtml = "";
      snap.stagedAnswers.forEach(function (a) {
        cHtml += '<span class="achip"><b>(' + esc(a.id) + ")</b><span>" + esc(a.answer) + '</span><button type="button" class="unchip" data-remove-answer="' + esc(a.id) + '" title="답변 제거">' + iconSvg("x") + "</button></span>";
      });
      snap.stagedActions.forEach(function (act) {
        cHtml += buildCapsuleHtml({
          layout: ui.capsuleLayout,
          glyphKey: ui.stampGlyph,
          enable: act.targetValue,
          topicTitle: act.topicTitle,
          removeTopicId: act.topicId
        });
      });
      chipsEl.innerHTML = cHtml;
    }

    var sendBtn = document.getElementById("sb-send");
    var hintEl = document.getElementById("sb-send-hint");
    if (sendBtn) {
      sendBtn.className = "csend" + (snap.agentBusy ? " is-busy-mode" : "");
      sendBtn.title = snap.agentBusy
        ? "작업 중: 보류 큐에 추가 (DB 미변경)"
        : "유휴: 즉시 확정 후 턴 시작";
    }
    if (hintEl) {
      var count = snap.stagedActions.length + snap.stagedAnswers.length;
      hintEl.innerHTML = snap.agentBusy
        ? "모드: <code>작업 중</code> — 전송 시 보류 큐 대기 · 대기 캡슐 " + count + "건"
        : "모드: <code>유휴</code> — 전송 시 턴 시작 직전 원자적 확정 · 대기 캡슐 " + count + "건";
    }

    var logCount = document.getElementById("sb-log-count");
    var logList = document.getElementById("sb-log-list");
    if (logCount) logCount.textContent = snap.logs.length + "건";
    if (logList) {
      var lHtml = "";
      snap.logs.forEach(function (l) {
        lHtml += '<div class="log-row">';
        lHtml += '<span class="log-at">' + esc(l.at) + "</span>";
        lHtml += '<span class="log-kind ' + esc(l.kind) + '">' + esc(l.kind) + "</span>";
        lHtml += '<span class="log-msg">' + esc(l.summary) + (l.detail ? '<span class="log-detail">' + esc(l.detail) + "</span>" : "") + "</span>";
        lHtml += "</div>";
      });
      logList.innerHTML = lHtml;
    }

    renderToast();
  }

  function rerenderAllGlyphConsumers() {
    renderSection0();
    renderSection1();
    renderSection2();
    renderSandbox(API.getSnapshot());
  }

  /* ------------------------------------------------------------------------
   * Event Wiring
   * ---------------------------------------------------------------------- */
  function handleSend() {
    var input = document.getElementById("sb-input");
    var text = input ? input.value : "";
    var res = API.sendMessage(text);
    if (!res.ok) {
      showToast(res.message || "전송할 내용이 없습니다.", true);
      return;
    }
    if (input) input.value = "";
    if (res.status === "held") {
      showToast("보류 큐(" + res.held.id + ")에 추가됨 — DB는 아직 변경되지 않았습니다. '에이전트 전달 확정'을 눌러보세요.");
    } else if (res.committed && res.committed.length) {
      showToast("즉시 확정 완료 (" + res.committed.length + "건 DB 반영)!");
    } else {
      showToast("메시지를 즉시 전달했습니다.");
    }
  }

  function initThemeToggle() {
    var btn = document.getElementById("theme-toggle");
    if (!btn) return;
    function sync() {
      var isLight = document.documentElement.getAttribute("data-theme") === "light";
      btn.innerHTML = iconSvg(isLight ? "moon" : "sun") + "<span>" + (isLight ? "다크 모드" : "라이트 모드") + "</span>";
    }
    btn.addEventListener("click", function () {
      var cur = document.documentElement.getAttribute("data-theme");
      document.documentElement.setAttribute("data-theme", cur === "light" ? "dark" : "light");
      sync();
    });
    sync();
  }

  function bindEvents() {
    document.addEventListener("click", function (ev) {
      var target = ev.target && ev.target.closest ? ev.target : null;
      if (!target) return;

      var heroToggle = target.closest("[data-hero-toggle]");
      if (heroToggle) {
        ui.heroOn = !ui.heroOn;
        syncHeroDemoInPlace();
        return;
      }

      var glyphBtn = target.closest("[data-set-glyph]");
      if (glyphBtn) {
        var next = glyphBtn.getAttribute("data-set-glyph");
        if (next && next !== ui.stampGlyph) {
          ui.stampGlyph = next;
          rerenderAllGlyphConsumers();
        }
        return;
      }

      var iconBtn = target.closest("[data-set-icon]");
      if (iconBtn) {
        ui.iconVariant = iconBtn.getAttribute("data-set-icon");
        renderSection1();
        renderSandbox(API.getSnapshot());
        return;
      }

      var layoutBtn = target.closest("[data-set-layout]");
      if (layoutBtn) {
        ui.capsuleLayout = layoutBtn.getAttribute("data-set-layout");
        renderSandbox(API.getSnapshot());
        return;
      }

      var busyBtn = target.closest("[data-set-busy]");
      if (busyBtn) {
        API.setAgentBusy(busyBtn.getAttribute("data-set-busy") === "1");
        return;
      }

      var stampBtn = target.closest("[data-toggle-stamp]");
      if (stampBtn) {
        var r = API.toggleStageRubberStamp(stampBtn.getAttribute("data-toggle-stamp"));
        if (!r.ok && r.message) showToast(r.message, true);
        else if (r.result === "staged") showToast("하단 입력창에 캡슐을 대기시켰습니다 (DB 변경 없음).");
        else if (r.result === "unstaged") showToast("전환 예약을 취소했습니다 (pure no-op).");
        return;
      }

      var rmAct = target.closest("[data-remove-action]");
      if (rmAct) {
        API.unstageAction(rmAct.getAttribute("data-remove-action"));
        showToast("캡슐 × 클릭 — DB 변경 없이 취소되었습니다.");
        return;
      }

      var rmAns = target.closest("[data-remove-answer]");
      if (rmAns) {
        API.removeStageAnswer(rmAns.getAttribute("data-remove-answer"));
        return;
      }

      var pickOpt = target.closest("button[data-pick-ask]");
      if (pickOpt) {
        API.toggleStageAnswer(
          pickOpt.getAttribute("data-pick-topic"),
          pickOpt.getAttribute("data-pick-ask"),
          pickOpt.getAttribute("data-pick-val")
        );
        return;
      }

      var cancelHeld = target.closest("[data-cancel-held]");
      if (cancelHeld) {
        var cr = API.cancelHeld(cancelHeld.getAttribute("data-cancel-held"));
        if (cr.ok && cr.restored && cr.restored.text) {
          var input = document.getElementById("sb-input");
          if (input && !input.value.trim()) input.value = cr.restored.text;
        }
        showToast("보류 메시지를 취소하고 캡슐을 컴포저로 복원했습니다 (DB 롤백 0건).");
        return;
      }

      var drainOne = target.closest("[data-drain-held]");
      if (drainOne) {
        var dr = API.drainHeldTurn(drainOne.getAttribute("data-drain-held"));
        if (dr.ok) showToast("턴 시작 직전에 보류 메시지를 드레인하여 DB를 원자적으로 확정했습니다.");
        return;
      }

      var drainOldest = target.closest("[data-drain-oldest]");
      if (drainOldest) {
        var d0 = API.drainHeldTurn(null);
        if (d0.ok) showToast("턴 시작 직전에 보류 메시지를 드레인하여 DB를 원자적으로 확정했습니다.");
        return;
      }

      var resetBtn = target.closest("#sb-reset");
      if (resetBtn) {
        API.reset();
        var inp = document.getElementById("sb-input");
        if (inp) inp.value = "";
        showToast("샌드박스를 초기 상태로 되돌렸습니다.");
        return;
      }

      var sendBtn = target.closest("#sb-send");
      if (sendBtn) {
        handleSend();
        return;
      }

      var noop = target.closest("[data-demo-noop]");
      if (noop) {
        showToast(noop.getAttribute("data-demo-noop") + " 버튼은 위치 비교용 데모입니다.");
      }
    });

    document.addEventListener("change", function (ev) {
      var target = ev.target;
      if (target && target.matches && target.matches('input[type="checkbox"][data-pick-ask]')) {
        API.toggleStageAnswer(
          target.getAttribute("data-pick-topic"),
          target.getAttribute("data-pick-ask"),
          target.getAttribute("data-pick-val")
        );
      }
    });

    var input = document.getElementById("sb-input");
    if (input) {
      input.addEventListener("keydown", function (ev) {
        if (ev.key === "Enter" && !ev.shiftKey) {
          ev.preventDefault();
          handleSend();
        }
      });
    }
  }

  /* ------------------------------------------------------------------------
   * Boot
   * ---------------------------------------------------------------------- */
  document.addEventListener("DOMContentLoaded", function () {
    initThemeToggle();
    rerenderAllGlyphConsumers();
    API.subscribe(renderSandbox);
    bindEvents();
  });
})();
