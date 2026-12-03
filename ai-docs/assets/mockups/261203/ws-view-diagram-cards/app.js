/* Werkschaft <ws:view> 3-Tier Diagram Cards Mockup
 * Self-contained DOM measurement + layered DAG layout + camera/focus controller.
 */
(function () {
  "use strict";

  var NODES = [
    {
      id: "trackA",
      col: 0,
      compact: true,
      tone: "green",
      badge: "Done",
      title: "트랙 A: Go 코어 홀더 통합 및 안정화",
      summary: "다중 홀더 경합 없이 워크트리 락과 핸들을 단일 런타임 소유권으로 정리한 선행 트랙.",
      kvs: [],
      bullets: [
        {
          html: "<code>ws/worktree.acquire</code> 경합 조건 및 stale lease 자동 회수 검증 완료"
        },
        {
          html: '<span class="wbref" data-kind="q"><span class="wbref-ico">' + iconTicket() + '</span><span class="wbref-lbl">261201-refactor-holder</span></span> 반영 후 <code>go test -short ./internal/...</code> 통과'
        }
      ],
      noteHtml: ""
    },
    {
      id: "trackB",
      col: 0,
      compact: false,
      tone: "purple",
      badge: "확장",
      title: "트랙 B: UI-UX - 아침 신규 티켓 통합 및 0.55 마감",
      summary: "화이트보드 다이어그램 가독성과 데스크톱 셸 정합성을 0.55 릴리즈 범위에 묶어 마감.",
      kvs: [
        { k: "대상", v: "v0.55", mono: true },
        { k: "담당", v: "메인 리드", mono: false }
      ],
      bullets: [
        { html: "다이어그램 카드 3단 계층 및 잘림 제거 레이아웃 확정" },
        {
          html: '토픽 배지·설정 드로어 다크 톤 무광 정렬 (<span class="wbref" data-kind="topic"><span class="wbref-ico">' + iconTopic() + '</span><span class="wbref-lbl">wb-topic-agent-badge</span></span>)'
        },
        { html: "오전 인입 티켓 4건 <code>ready/</code> 승격 및 우선순위 재정렬" }
      ],
      noteHtml: ""
    },
    {
      id: "titlebar",
      col: 0,
      compact: false,
      tone: "blue",
      badge: "Running",
      title: "통합 타이틀바 Phase 2 (Linux frameless 커스텀 창 제어)",
      summary: "Linux Wayland/X11 프레임리스 창에서 드래그 영역과 커스텀 창 제어 버튼을 통합 구현.",
      kvs: [
        { k: "브랜치", v: "impl/develop/siren-xerox-doily", mono: true },
        {
          k: "티켓",
          html: '<span class="wbref" data-kind="q"><span class="wbref-ico">' + iconTicket() + '</span><span class="wbref-lbl">261202-feat-electron-unified-titlebar</span></span>'
        }
      ],
      bullets: [
        { html: "상단 <code>-webkit-app-region: drag</code> 영역과 우측 제어 버튼 히트박스 분리 확인" },
        { html: "최대화/복원/최소화 IPC 브리지 및 Wayland CSD 여백 회귀 테스트" },
        {
          html: '<code>w5090</code> Electron 렌더 스모크 및 <span class="wbref" data-kind="topic"><span class="wbref-ico">' + iconTopic() + '</span><span class="wbref-lbl">electron-unified-titlebar</span></span> 목업 대조'
        }
      ],
      noteHtml: ""
    },
    {
      id: "winpack",
      col: 1,
      compact: true,
      tone: "blue",
      badge: "Next",
      title: "win-unpacked 리패키징 및 배포 전 스모크 검증",
      summary: "타이틀바 Phase 2 병합 직후 Windows 실행 패키지를 재생성하고 콜드 스타트 동작을 점검.",
      kvs: [],
      bullets: [
        { check: true, html: "<code>electron-builder --win dir</code>로 <code>win-unpacked</code> 아티팩트 갱신" },
        { check: true, html: "로컬 데몬 부팅·MCP 소켓 연결 및 화이트보드 첫 렌더 확인" }
      ],
      noteHtml: "<strong>게이트 메모:</strong> <code>Phase 2</code> 병합 커밋 반영 전까지 패키징 착수 보류"
    },
    {
      id: "canary",
      col: 2,
      compact: false,
      tone: "amber",
      badge: "Gate",
      title: "v0.55 카나리 배포 게이트 및 릴리즈 노트 동기화",
      summary: "트랙 A·B와 Windows 스모크 검증이 모두 통과한 뒤 develop → main 승격 여부를 판정.",
      kvs: [
        { k: "승격 경로", v: "develop → main", mono: true },
        { k: "판정 기준", v: "review-watermark clear", mono: true }
      ],
      bullets: [
        { html: "<code>trackA</code> · <code>trackB</code> 완료 커밋과 <code>win-unpacked</code> 스모크 결과 교차 확인" },
        { html: "블로킹: 미검증 리뷰 워터마크 또는 <code>T3</code> 호환성 미승인 시 승격 보류" }
      ],
      noteHtml: ""
    }
  ];

  var EDGES = [
    { id: "e-trackA-canary", from: "trackA", to: "canary", dashed: false, portIndex: 0 },
    { id: "e-trackB-canary", from: "trackB", to: "canary", dashed: false, portIndex: 1 },
    { id: "e-titlebar-winpack", from: "titlebar", to: "winpack", dashed: true, label: "Phase 2 머지 후" },
    { id: "e-winpack-canary", from: "winpack", to: "canary", dashed: false, portIndex: 2 }
  ];

  var OPTION_META = {
    "option-a": {
      label: "Option A · 톤 분리형 (추천)",
      widthInfo: "고정 340px · Tier 3 리세스 웰"
    },
    "option-b": {
      label: "Option B · 구분선 에디토리얼",
      widthInfo: "고정 360px · 1px 헤어라인 구분"
    },
    "option-c": {
      label: "Option C · 밀도 적응형 + 좌측 레일",
      widthInfo: "가변 280px / 380px · 좌측 톤 레일"
    },
    "before": {
      label: "Before · 현행 프로덕션 (.wsv-tile)",
      widthInfo: "고정 238px × 68px · 말줄임 잘림"
    }
  };

  function iconTicket() {
    return '<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="2.5" y="2.5" width="11" height="11" rx="2"/><path d="M5.5 6h5M5.5 9.5h3.5"/></svg>';
  }

  function iconTopic() {
    return '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="5.2"/><path d="M8 5.2v5.6M5.2 8h5.6"/></svg>';
  }

  var state = {
    option: "option-a",
    compare: "after",
    camMode: "fit"
  };

  var stageEl = document.getElementById("mk-stage");
  var instances = [];

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function buildCard(nodeSpec, variant) {
    var card = document.createElement("button");
    card.type = "button";
    var cls = "dcard wsv-tone-" + nodeSpec.tone;
    if (variant === "option-a") cls += " is-opt-a";
    else if (variant === "option-b") cls += " is-opt-b";
    else if (variant === "option-c") cls += " is-opt-c " + (nodeSpec.compact ? "is-compact" : "is-wide");
    else if (variant === "before") cls += " is-before";
    card.className = cls;
    card.setAttribute("data-node-id", nodeSpec.id);
    card.setAttribute("data-ws-active", "false");

    if (variant === "before") {
      var top = el("div", "dcard-t1");
      var tRow = el("div", "dcard-title-row");
      tRow.appendChild(el("span", "dcard-dot"));
      var title = el("span", "dcard-title", nodeSpec.title);
      tRow.appendChild(title);
      top.appendChild(tRow);

      var right = el("div", "dcard-right");
      right.appendChild(el("span", "dcard-badge", nodeSpec.badge));
      right.appendChild(el("span", "dcard-cue", "↗"));
      top.appendChild(right);
      card.appendChild(top);

      card.appendChild(el("div", "dcard-t2", nodeSpec.summary));
      return card;
    }

    // After: Strict 3-tier hierarchy (Tier 1 + Tier 2 + Tier 3)
    var t12 = el("div", "dcard-t12");

    var t1 = el("div", "dcard-t1");
    var titleRow = el("div", "dcard-title-row");
    titleRow.appendChild(el("span", "dcard-dot"));
    var h = el("h3", "dcard-title", nodeSpec.title);
    titleRow.appendChild(h);
    t1.appendChild(titleRow);
    t1.appendChild(el("span", "dcard-badge", nodeSpec.badge));
    t12.appendChild(t1);

    var t2 = el("p", "dcard-t2", nodeSpec.summary);
    t12.appendChild(t2);
    card.appendChild(t12);

    var t3 = el("div", "dcard-t3");

    if (nodeSpec.kvs && nodeSpec.kvs.length) {
      var kvGroup = el("div", "dcard-kv-group");
      nodeSpec.kvs.forEach(function (kv) {
        var row = el("div", "dcard-kv");
        row.appendChild(el("span", "dcard-kv-k", kv.k));
        var val = el("span", "dcard-kv-v" + (kv.mono ? " is-mono" : ""));
        if (kv.html) val.innerHTML = kv.html;
        else val.textContent = kv.v;
        row.appendChild(val);
        kvGroup.appendChild(row);
      });
      t3.appendChild(kvGroup);
    }

    if (nodeSpec.bullets && nodeSpec.bullets.length) {
      var ul = el("ul", "dcard-list");
      nodeSpec.bullets.forEach(function (b) {
        var li = el("li", b.check ? "is-check" : "");
        li.innerHTML = b.html;
        ul.appendChild(li);
      });
      t3.appendChild(ul);
    }

    if (nodeSpec.noteHtml) {
      var note = el("div", "dcard-note");
      note.innerHTML = nodeSpec.noteHtml;
      t3.appendChild(note);
    }

    card.appendChild(t3);
    return card;
  }

  function createCanvasPane(variant, paneRoleLabel) {
    var meta = OPTION_META[variant];
    var pane = el("section", "mk-pane");
    pane.setAttribute("data-variant", variant);

    // Pane Header
    var head = el("div", "mk-pane-head");
    var titleWrap = el("div", "mk-pane-title-wrap");
    var badge = el("span", "mk-pane-badge" + (variant === "before" ? " is-before" : ""), paneRoleLabel);
    titleWrap.appendChild(badge);
    titleWrap.appendChild(el("span", "mk-pane-title", meta.label));
    head.appendChild(titleWrap);
    var metaSpan = el("span", "mk-pane-meta", meta.widthInfo);
    head.appendChild(metaSpan);
    pane.appendChild(head);

    // Canvas Shell
    var shell = el("div", "wsv-canvas-shell");
    var main = el("div", "wsv-canvas-main");
    var viewport = el("div", "wsv-cam-viewport");
    var world = el("div", "wsv-cam-world");
    var svgHost = el("div", "wsv-mmd-svg");
    var slotLayer = el("div", "wsv-slot-layer");

    world.appendChild(svgHost);
    world.appendChild(slotLayer);
    viewport.appendChild(world);
    main.appendChild(viewport);

    // Top-left Scene Bar
    var sceneBar = el("div", "wsv-scene-bar");
    sceneBar.appendChild(el("span", "wsv-scene-dot"));
    var sceneText = el("span", "wsv-scene-text");
    sceneText.innerHTML = variant === "before"
      ? "<strong>현행 타일:</strong> 238px 잘림 · 내용 확인 시 팝오버 클릭 필요"
      : "<strong>전체 5개 노드</strong> · 카드 클릭 시 연결 엣지 강조 · 드래그로 이동";
    sceneBar.appendChild(sceneText);
    var clearBtn = el("button", "wsv-scene-clear", "선택 해제");
    clearBtn.type = "button";
    clearBtn.hidden = true;
    sceneBar.appendChild(clearBtn);
    main.appendChild(sceneBar);

    // Top-right Camera Bar
    var camBar = el("div", "wsv-cam-bar");
    var btnOut = el("button", "wsv-cam-btn", "−");
    btnOut.type = "button";
    btnOut.title = "축소";
    var btnReset = el("button", "wsv-cam-btn", "100%");
    btnReset.type = "button";
    btnReset.title = "100% 배율로 맞추기";
    var btnIn = el("button", "wsv-cam-btn", "+");
    btnIn.type = "button";
    btnIn.title = "확대";
    var camSep = el("span", "wsv-cam-sep");
    var btnFitTop = el("button", "wsv-cam-btn", "Fit");
    btnFitTop.type = "button";
    btnFitTop.title = "전체 조망";
    camBar.appendChild(btnOut);
    camBar.appendChild(btnReset);
    camBar.appendChild(btnIn);
    camBar.appendChild(camSep);
    camBar.appendChild(btnFitTop);
    main.appendChild(camBar);

    // Bottom-center Dock
    var dock = el("div", "wsv-nav-dock");
    var dockFitBtn = el("button", "wsv-dock-fit", "Fit 전체 조망");
    dockFitBtn.type = "button";
    var dock100Btn = el("button", "wsv-dock-fit", "100% 정독");
    dock100Btn.type = "button";
    var dockSep = el("span", "wsv-dock-sep");
    var dockPct = el("span", "wsv-dock-pct", "100%");
    dock.appendChild(dockFitBtn);
    dock.appendChild(dock100Btn);
    dock.appendChild(dockSep);
    dock.appendChild(dockPct);
    main.appendChild(dock);

    // Minimap
    var minimap = el("div", "wsv-minimap");
    minimap.hidden = true;
    main.appendChild(minimap);

    if (variant === "before") {
      var banner = el(
        "div",
        "wsv-before-banner",
        "기존 방식: 카드가 238px 한 줄로 잘려 제목과 요약이 생략(...)되며, 상세 본문은 ↗ 팝오버를 열어야만 읽을 수 있음."
      );
      main.appendChild(banner);
    }

    shell.appendChild(main);
    pane.appendChild(shell);

    var inst = {
      variant: variant,
      pane: pane,
      metaSpan: metaSpan,
      main: main,
      viewport: viewport,
      world: world,
      svgHost: svgHost,
      slotLayer: slotLayer,
      sceneText: sceneText,
      clearBtn: clearBtn,
      btnOut: btnOut,
      btnIn: btnIn,
      btnReset: btnReset,
      btnFitTop: btnFitTop,
      dockFitBtn: dockFitBtn,
      dock100Btn: dock100Btn,
      dockPct: dockPct,
      minimap: minimap,
      activeNodeId: "",
      boxes: Object.create(null),
      tileEls: Object.create(null),
      itemEls: Object.create(null),
      edgeEls: [],
      edgeLabelEls: [],
      worldW: 800,
      worldH: 500,
      hasFallbackDimensions: false,
      cam: { x: 0, y: 0, scale: 1 }
    };

    wirePaneEvents(inst);
    return inst;
  }

  function getCardDimensionSpec(nodeSpec, variant) {
    if (variant === "before") {
      return { targetW: 238, minH: 68, fallbackH: 68 };
    }
    var targetW = 340;
    if (variant === "option-b") targetW = 360;
    else if (variant === "option-c") targetW = nodeSpec.compact ? 280 : 380;

    // Deterministic content-based fallback height if DOM layout has not settled yet
    var est = 84;
    if (nodeSpec.title && nodeSpec.title.length > 24) est += 22;
    if (nodeSpec.kvs && nodeSpec.kvs.length) est += 18 + nodeSpec.kvs.length * 26;
    if (nodeSpec.bullets && nodeSpec.bullets.length) est += nodeSpec.bullets.length * 36;
    if (nodeSpec.noteHtml) est += 48;
    return {
      targetW: targetW,
      minH: Math.max(120, Math.round(est * 0.72)),
      fallbackH: est
    };
  }

  function buildAndMeasureGraph(inst) {
    inst.slotLayer.innerHTML = "";
    inst.svgHost.innerHTML = "";
    inst.boxes = Object.create(null);
    inst.tileEls = Object.create(null);
    inst.itemEls = Object.create(null);
    inst.edgeEls = [];
    inst.edgeLabelEls = [];

    // 1. Mount cards at unscaled identity inside an unconstrained temporary world to measure true DOM dimensions
    inst.world.classList.remove("wsv-cam-anim");
    inst.world.style.transform = "none";
    inst.world.style.width = "2400px";
    inst.world.style.height = "1600px";

    var measured = Object.create(null);
    var anyFallback = false;
    NODES.forEach(function (n) {
      var item = el("div", "wsv-slot-item");
      item.style.left = "0px";
      item.style.top = "0px";
      var card = buildCard(n, inst.variant);
      item.appendChild(card);
      inst.slotLayer.appendChild(item);
      inst.itemEls[n.id] = item;
      inst.tileEls[n.id] = card;

      var specDim = getCardDimensionSpec(n, inst.variant);
      var rect = card.getBoundingClientRect ? card.getBoundingClientRect() : { width: 0, height: 0 };
      var rawW = Math.max(card.offsetWidth || 0, Math.ceil(rect.width || 0));
      var rawH = Math.max(card.offsetHeight || 0, Math.ceil(rect.height || 0));
      if (rawW < 40 || rawH < 40) anyFallback = true;

      measured[n.id] = {
        w: Math.max(rawW, specDim.targetW),
        h: rawH >= 40 ? Math.max(rawH, specDim.minH) : specDim.fallbackH
      };
    });
    inst.hasFallbackDimensions = anyFallback;

    // 2. Deterministic 3-Column Layered Layout (Dagre LR equivalent)
    var padX = 48;
    var padY = 44;
    var colGap = inst.variant === "before" ? 72 : 84;
    var rowGap = 24;

    var col0Ids = ["trackA", "trackB", "titlebar"];
    var col0W = Math.max.apply(null, col0Ids.map(function (id) { return measured[id].w; }));
    var col1W = measured.winpack.w;
    var col2W = measured.canary.w;

    var col0X = padX;
    var col1X = col0X + col0W + colGap;
    var col2X = col1X + col1W + colGap;

    // Position Column 0 vertically
    var curY = padY;
    col0Ids.forEach(function (id) {
      var m = measured[id];
      var x = col0X + Math.round((col0W - m.w) / 2);
      inst.boxes[id] = { x: x, y: curY, w: m.w, h: m.h };
      curY += m.h + rowGap;
    });

    var col0Bottom = curY - rowGap;

    // Position Column 1 (winpack) aligned with titlebar's vertical center
    var tbBox = inst.boxes.titlebar;
    var wpM = measured.winpack;
    var wpY = Math.round(tbBox.y + tbBox.h / 2 - wpM.h / 2);
    // Keep bottom aligned nicely if winpack is taller than titlebar
    if (wpY + wpM.h > col0Bottom + 24) {
      wpY = Math.max(padY, col0Bottom - wpM.h);
    }
    inst.boxes.winpack = { x: col1X, y: wpY, w: wpM.w, h: wpM.h };

    // Position Column 2 (canary) vertically centered relative to entire graph span
    var minTop = padY;
    var maxBottom = Math.max(col0Bottom, wpY + wpM.h);
    var cnM = measured.canary;
    var cnY = Math.round((minTop + maxBottom) / 2 - cnM.h / 2);
    inst.boxes.canary = { x: col2X, y: cnY, w: cnM.w, h: cnM.h };

    // Compute world bounds
    var worldW = col2X + col2W + padX;
    var worldH = Math.max(maxBottom, cnY + cnM.h) + padY;
    inst.worldW = worldW;
    inst.worldH = worldH;
    inst.world.style.width = worldW + "px";
    inst.world.style.height = worldH + "px";

    // Apply calculated coordinates to slot items
    NODES.forEach(function (n) {
      var b = inst.boxes[n.id];
      var item = inst.itemEls[n.id];
      item.style.left = b.x + "px";
      item.style.top = b.y + "px";
      item.style.width = b.w + "px";
      item.style.height = b.h + "px";
    });

    // Update dimension summary in pane meta
    var maxCardH = Math.max.apply(null, NODES.map(function (n) { return inst.boxes[n.id].h; }));
    var minCardH = Math.min.apply(null, NODES.map(function (n) { return inst.boxes[n.id].h; }));
    inst.metaSpan.textContent =
      OPTION_META[inst.variant].widthInfo +
      " · 카드 높이 " + minCardH + "~" + maxCardH + "px · 캔버스 " + worldW + "×" + worldH;

    // 3. Render SVG Edges & Arrowhead Markers
    renderSvgEdges(inst);
    buildMinimap(inst);
    updateFocus(inst);
  }

  function renderSvgEdges(inst) {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("width", String(inst.worldW));
    svg.setAttribute("height", String(inst.worldH));
    svg.setAttribute("viewBox", "0 0 " + inst.worldW + " " + inst.worldH);

    var defs = document.createElementNS(ns, "defs");
    defs.appendChild(createArrowMarker(ns, "mk-arrow-def-" + inst.variant, "#6b7078"));
    defs.appendChild(createArrowMarker(ns, "mk-arrow-act-" + inst.variant, "#7aa2ff"));
    svg.appendChild(defs);

    var portOffsets = [-24, 0, 24];

    EDGES.forEach(function (edge) {
      var fromBox = inst.boxes[edge.from];
      var toBox = inst.boxes[edge.to];
      var x1 = fromBox.x + fromBox.w;
      var y1 = fromBox.y + Math.round(fromBox.h / 2);

      var x2 = toBox.x - 2;
      var portDy = typeof edge.portIndex === "number" ? portOffsets[edge.portIndex] : 0;
      var y2 = toBox.y + Math.round(toBox.h / 2) + portDy;

      var dx = x2 - x1;
      var c1x = x1 + Math.max(44, dx * 0.45);
      var c2x = x2 - Math.max(44, dx * 0.45);
      var pathD = "M " + x1 + " " + y1 + " C " + c1x + " " + y1 + ", " + c2x + " " + y2 + ", " + x2 + " " + y2;

      var path = document.createElementNS(ns, "path");
      path.setAttribute("d", pathD);
      path.setAttribute("class", "wsv-edge-path" + (edge.dashed ? " is-dashed" : ""));
      path.setAttribute("marker-end", "url(#mk-arrow-def-" + inst.variant + ")");
      path.setAttribute("data-from", edge.from);
      path.setAttribute("data-to", edge.to);
      svg.appendChild(path);

      var edgeRecord = {
        spec: edge,
        pathEl: path,
        d: pathD,
        labelEl: null
      };

      if (edge.label) {
        var pill = el("span", "wsv-edge-label-pill", edge.label);
        pill.style.left = Math.round((x1 + x2) / 2) + "px";
        pill.style.top = Math.round((y1 + y2) / 2) + "px";
        inst.svgHost.appendChild(pill);
        edgeRecord.labelEl = pill;
      }

      inst.edgeEls.push(edgeRecord);
    });

    inst.svgHost.insertBefore(svg, inst.svgHost.firstChild);
  }

  function createArrowMarker(ns, id, color) {
    var marker = document.createElementNS(ns, "marker");
    marker.setAttribute("id", id);
    marker.setAttribute("viewBox", "0 0 10 10");
    marker.setAttribute("refX", "8.5");
    marker.setAttribute("refY", "5");
    marker.setAttribute("markerWidth", "6.5");
    marker.setAttribute("markerHeight", "6.5");
    marker.setAttribute("orient", "auto-start-reverse");

    var poly = document.createElementNS(ns, "path");
    poly.setAttribute("d", "M 1 1.5 L 9 5 L 1 8.5 z");
    poly.setAttribute("fill", color);
    marker.appendChild(poly);
    return marker;
  }

  function buildMinimap(inst) {
    inst.minimap.innerHTML = "";
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 " + inst.worldW + " " + inst.worldH);
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");

    inst.edgeEls.forEach(function (e) {
      var p = document.createElementNS(ns, "path");
      p.setAttribute("d", e.d);
      p.setAttribute("class", "wsv-mm-edge");
      svg.appendChild(p);
    });

    inst.mmNodes = Object.create(null);
    NODES.forEach(function (n) {
      var b = inst.boxes[n.id];
      var r = document.createElementNS(ns, "rect");
      r.setAttribute("x", String(b.x));
      r.setAttribute("y", String(b.y));
      r.setAttribute("width", String(b.w));
      r.setAttribute("height", String(b.h));
      r.setAttribute("rx", "10");
      r.setAttribute("class", "wsv-mm-node");
      svg.appendChild(r);
      inst.mmNodes[n.id] = r;
    });

    var vpRect = document.createElementNS(ns, "rect");
    vpRect.setAttribute("class", "wsv-mm-vp");
    vpRect.setAttribute("rx", "12");
    svg.appendChild(vpRect);
    inst.mmVp = vpRect;
    inst.minimap.appendChild(svg);
  }

  function applyCamera(inst, animate) {
    if (animate) inst.world.classList.add("wsv-cam-anim");
    else inst.world.classList.remove("wsv-cam-anim");

    inst.world.style.transform =
      "translate(" + inst.cam.x.toFixed(1) + "px, " + inst.cam.y.toFixed(1) + "px) scale(" + inst.cam.scale.toFixed(4) + ")";

    var pct = Math.round(inst.cam.scale * 100);
    inst.dockPct.textContent = pct + "%";

    var vw = inst.viewport.clientWidth || 1;
    var vh = inst.viewport.clientHeight || 1;
    var overflows = inst.worldW * inst.cam.scale > vw + 8 || inst.worldH * inst.cam.scale > vh + 8;
    inst.minimap.hidden = !overflows;

    if (overflows && inst.mmVp) {
      var vx = -inst.cam.x / inst.cam.scale;
      var vy = -inst.cam.y / inst.cam.scale;
      var vW = vw / inst.cam.scale;
      var vH = vh / inst.cam.scale;
      inst.mmVp.setAttribute("x", String(Math.max(0, vx)));
      inst.mmVp.setAttribute("y", String(Math.max(0, vy)));
      inst.mmVp.setAttribute("width", String(Math.min(inst.worldW, vW)));
      inst.mmVp.setAttribute("height", String(Math.min(inst.worldH, vH)));
    }
  }

  function fitOverview(inst, animate) {
    var vw = inst.viewport.clientWidth;
    var vh = inst.viewport.clientHeight;
    if (!vw || !vh) return;

    var padTop = 48;
    var padBottom = 48;
    var padSide = 24;
    var availW = Math.max(120, vw - padSide * 2);
    var availH = Math.max(120, vh - padTop - padBottom);
    var scale = Math.min(1, availW / inst.worldW, availH / inst.worldH);

    var tx = Math.round((vw - inst.worldW * scale) / 2);
    var ty = Math.round(padTop + (availH - inst.worldH * scale) / 2);

    inst.cam = { x: tx, y: ty, scale: scale };
    applyCamera(inst, animate);
    syncZoomButtons(inst, "fit");
  }

  function setZoom100(inst, animate, targetNodeId) {
    var vw = inst.viewport.clientWidth;
    var vh = inst.viewport.clientHeight;
    if (!vw || !vh) return;

    var scale = 1;
    var tx, ty;
    var focusId = targetNodeId || inst.activeNodeId;
    if (focusId && inst.boxes[focusId]) {
      var b = inst.boxes[focusId];
      tx = Math.round(vw / 2 - (b.x + b.w / 2) * scale);
      ty = Math.round(vh / 2 - (b.y + b.h / 2) * scale);
    } else {
      // Align left-top comfortably so Tier 1-3 starts in clear view
      tx = Math.round(Math.max(24, (vw - inst.worldW) / 2));
      if (inst.worldW > vw) tx = 20;
      ty = Math.round(Math.max(54, (vh - inst.worldH) / 2));
      if (inst.worldH > vh - 84) ty = 54;
    }

    inst.cam = { x: tx, y: ty, scale: scale };
    applyCamera(inst, animate);
    syncZoomButtons(inst, "100%");
  }

  function zoomBy(inst, factor) {
    var vw = inst.viewport.clientWidth || 1;
    var vh = inst.viewport.clientHeight || 1;
    var cx = vw / 2;
    var cy = vh / 2;
    var nextScale = Math.max(0.32, Math.min(1.8, inst.cam.scale * factor));
    var ratio = nextScale / inst.cam.scale;
    inst.cam.x = cx - (cx - inst.cam.x) * ratio;
    inst.cam.y = cy - (cy - inst.cam.y) * ratio;
    inst.cam.scale = nextScale;
    applyCamera(inst, true);
    syncZoomButtons(inst, Math.abs(nextScale - 1) < 0.02 ? "100%" : "custom");
  }

  function syncZoomButtons(inst, mode) {
    inst.dockFitBtn.setAttribute("aria-pressed", mode === "fit" ? "true" : "false");
    inst.btnFitTop.setAttribute("aria-pressed", mode === "fit" ? "true" : "false");
    inst.dock100Btn.setAttribute("aria-pressed", mode === "100%" ? "true" : "false");
    inst.btnReset.setAttribute("aria-pressed", mode === "100%" ? "true" : "false");
  }

  function updateFocus(inst) {
    var activeId = inst.activeNodeId;
    var connectedNodes = new Set();
    var connectedCount = 0;

    if (activeId) {
      connectedNodes.add(activeId);
      inst.edgeEls.forEach(function (er) {
        var hit = er.spec.from === activeId || er.spec.to === activeId;
        if (hit) {
          connectedCount += 1;
          connectedNodes.add(er.spec.from);
          connectedNodes.add(er.spec.to);
          er.pathEl.classList.add("wsv-edge-active");
          er.pathEl.classList.remove("wsv-edge-dim");
          er.pathEl.setAttribute("marker-end", "url(#mk-arrow-act-" + inst.variant + ")");
          if (er.labelEl) {
            er.labelEl.classList.add("is-active");
            er.labelEl.classList.remove("is-dim");
          }
        } else {
          er.pathEl.classList.remove("wsv-edge-active");
          er.pathEl.classList.add("wsv-edge-dim");
          er.pathEl.setAttribute("marker-end", "url(#mk-arrow-def-" + inst.variant + ")");
          if (er.labelEl) {
            er.labelEl.classList.remove("is-active");
            er.labelEl.classList.add("is-dim");
          }
        }
      });

      NODES.forEach(function (n) {
        var card = inst.tileEls[n.id];
        var item = inst.itemEls[n.id];
        var mm = inst.mmNodes && inst.mmNodes[n.id];
        var isSel = n.id === activeId;
        var isConn = connectedNodes.has(n.id);
        card.setAttribute("data-ws-active", isSel ? "true" : "false");
        item.classList.toggle("wsv-slot-dim", !isConn);
        item.classList.toggle("wsv-slot-neighbor", !isSel && isConn);
        if (mm) mm.classList.toggle("is-active", isSel);
      });

      var activeSpec = NODES.find(function (n) { return n.id === activeId; });
      inst.sceneText.innerHTML =
        "<strong>포커스:</strong> " + escapeHtml(activeSpec.title) + " · 연결 엣지 " + connectedCount + "건";
      inst.clearBtn.hidden = false;
    } else {
      inst.edgeEls.forEach(function (er) {
        er.pathEl.classList.remove("wsv-edge-active", "wsv-edge-dim");
        er.pathEl.setAttribute("marker-end", "url(#mk-arrow-def-" + inst.variant + ")");
        if (er.labelEl) er.labelEl.classList.remove("is-active", "is-dim");
      });

      NODES.forEach(function (n) {
        inst.tileEls[n.id].setAttribute("data-ws-active", "false");
        inst.itemEls[n.id].classList.remove("wsv-slot-dim", "wsv-slot-neighbor");
        if (inst.mmNodes && inst.mmNodes[n.id]) inst.mmNodes[n.id].classList.remove("is-active");
      });

      inst.sceneText.innerHTML = inst.variant === "before"
        ? "<strong>현행 타일:</strong> 238px 잘림 · 내용 확인 시 팝오버 클릭 필요"
        : "<strong>전체 5개 노드</strong> · 카드 클릭 시 연결 엣지 강조 · 드래그로 이동";
      inst.clearBtn.hidden = true;
    }
  }

  function escapeHtml(s) {
    return String(s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function wirePaneEvents(inst) {
    inst.slotLayer.addEventListener("click", function (ev) {
      var card = ev.target.closest(".dcard");
      if (!card) return;
      ev.stopPropagation();
      var nodeId = card.getAttribute("data-node-id");
      if (!nodeId) return;
      inst.activeNodeId = inst.activeNodeId === nodeId ? "" : nodeId;
      updateFocus(inst);
    });

    inst.clearBtn.addEventListener("click", function (ev) {
      ev.stopPropagation();
      inst.activeNodeId = "";
      updateFocus(inst);
    });

    inst.dockFitBtn.addEventListener("click", function () {
      state.camMode = "fit";
      syncAllZoomMode(true);
    });
    inst.btnFitTop.addEventListener("click", function () {
      state.camMode = "fit";
      syncAllZoomMode(true);
    });
    inst.dock100Btn.addEventListener("click", function () {
      state.camMode = "100%";
      syncAllZoomMode(true);
    });
    inst.btnReset.addEventListener("click", function () {
      state.camMode = "100%";
      syncAllZoomMode(true);
    });
    inst.btnIn.addEventListener("click", function () {
      zoomBy(inst, 1.18);
    });
    inst.btnOut.addEventListener("click", function () {
      zoomBy(inst, 1 / 1.18);
    });

    // Drag-to-pan on viewport background
    var dragging = false;
    var moved = false;
    var startX = 0;
    var startY = 0;
    var origCamX = 0;
    var origCamY = 0;

    inst.viewport.addEventListener("pointerdown", function (ev) {
      if (ev.button !== 0 || ev.target.closest(".dcard, button")) return;
      dragging = true;
      moved = false;
      startX = ev.clientX;
      startY = ev.clientY;
      origCamX = inst.cam.x;
      origCamY = inst.cam.y;
      inst.viewport.classList.add("wsv-panning");
      inst.world.classList.remove("wsv-cam-anim");
      try { inst.viewport.setPointerCapture(ev.pointerId); } catch (e) {}
    });

    inst.viewport.addEventListener("pointermove", function (ev) {
      if (!dragging) return;
      var dx = ev.clientX - startX;
      var dy = ev.clientY - startY;
      if (Math.abs(dx) > 3 || Math.abs(dy) > 3) moved = true;
      inst.cam.x = origCamX + dx;
      inst.cam.y = origCamY + dy;
      applyCamera(inst, false);
    });

    function endDrag(ev) {
      if (!dragging) return;
      dragging = false;
      inst.viewport.classList.remove("wsv-panning");
      try { inst.viewport.releasePointerCapture(ev.pointerId); } catch (e) {}
      if (!moved && inst.activeNodeId) {
        inst.activeNodeId = "";
        updateFocus(inst);
      }
    }

    inst.viewport.addEventListener("pointerup", endDrag);
    inst.viewport.addEventListener("pointercancel", endDrag);

    // Wheel pan / Ctrl+wheel zoom
    inst.viewport.addEventListener("wheel", function (ev) {
      ev.preventDefault();
      if (ev.ctrlKey || ev.metaKey) {
        var rect = inst.viewport.getBoundingClientRect();
        var mx = ev.clientX - rect.left;
        var my = ev.clientY - rect.top;
        var factor = ev.deltaY < 0 ? 1.1 : 1 / 1.1;
        var nextScale = Math.max(0.32, Math.min(1.8, inst.cam.scale * factor));
        var ratio = nextScale / inst.cam.scale;
        inst.cam.x = mx - (mx - inst.cam.x) * ratio;
        inst.cam.y = my - (my - inst.cam.y) * ratio;
        inst.cam.scale = nextScale;
        applyCamera(inst, false);
        syncZoomButtons(inst, Math.abs(nextScale - 1) < 0.02 ? "100%" : "custom");
      } else {
        inst.cam.x -= ev.deltaX;
        inst.cam.y -= ev.deltaY;
        applyCamera(inst, false);
      }
    }, { passive: false });
  }

  function syncAllZoomMode(animate) {
    instances.forEach(function (inst) {
      if (state.camMode === "fit") fitOverview(inst, animate);
      else setZoom100(inst, animate);
    });
    updateTopZoomButtons();
  }

  function updateTopZoomButtons() {
    document.querySelectorAll('[data-action="zoom"]').forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-value") === state.camMode ? "true" : "false");
    });
  }

  function relayoutAll(animate) {
    instances.forEach(function (inst) {
      buildAndMeasureGraph(inst);
    });
    syncAllZoomMode(!!animate);
  }

  function renderStage() {
    stageEl.innerHTML = "";
    stageEl.setAttribute("data-compare", state.compare);
    instances = [];

    if (state.compare === "side-by-side") {
      var beforePane = createCanvasPane("before", "BEFORE · 현행");
      var afterPane = createCanvasPane(state.option, "AFTER · 개선안");
      stageEl.appendChild(beforePane.pane);
      stageEl.appendChild(afterPane.pane);
      instances.push(beforePane, afterPane);
    } else if (state.compare === "before") {
      var onlyBefore = createCanvasPane("before", "BEFORE · 현행");
      stageEl.appendChild(onlyBefore.pane);
      instances.push(onlyBefore);
    } else {
      var onlyAfter = createCanvasPane(state.option, "AFTER · 3단 계층");
      stageEl.appendChild(onlyAfter.pane);
      instances.push(onlyAfter);
    }

    // Measure ONLY after panes are mounted inside the live DOM
    relayoutAll(false);

    // Re-apply initial camera after browser frame settles
    if (typeof requestAnimationFrame === "function") {
      requestAnimationFrame(function () {
        relayoutAll(false);
      });
    }
  }

  function syncControlState() {
    document.querySelectorAll('[data-action="option"]').forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-value") === state.option ? "true" : "false");
    });
    document.querySelectorAll('[data-action="compare"]').forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-value") === state.compare ? "true" : "false");
    });
    document.querySelectorAll(".mk-matrix-card").forEach(function (card) {
      card.classList.toggle("is-active", card.getAttribute("data-option") === state.option);
    });
    updateTopZoomButtons();
  }

  // Bind topbar & matrix buttons
  document.addEventListener("click", function (ev) {
    var optBtn = ev.target.closest('[data-action="option"]');
    if (optBtn) {
      var val = optBtn.getAttribute("data-value");
      if (val && val !== state.option) {
        state.option = val;
        if (state.compare === "before") state.compare = "after";
        syncControlState();
        renderStage();
      }
      return;
    }

    var matCard = ev.target.closest(".mk-matrix-card");
    if (matCard) {
      var mVal = matCard.getAttribute("data-option");
      if (mVal) {
        state.option = mVal;
        if (state.compare === "before") state.compare = "after";
        syncControlState();
        renderStage();
      }
      return;
    }

    var cmpBtn = ev.target.closest('[data-action="compare"]');
    if (cmpBtn) {
      var cVal = cmpBtn.getAttribute("data-value");
      if (cVal && cVal !== state.compare) {
        state.compare = cVal;
        syncControlState();
        renderStage();
      }
      return;
    }

    var zBtn = ev.target.closest('[data-action="zoom"]');
    if (zBtn) {
      var zVal = zBtn.getAttribute("data-value");
      if (zVal) {
        state.camMode = zVal;
        syncAllZoomMode(true);
      }
    }
  });

  var lastStageWidth = 0;
  if (typeof ResizeObserver === "function") {
    var ro = new ResizeObserver(function () {
      var curW = stageEl.clientWidth || 0;
      var needsRemeasure = curW > 0 && (
        Math.abs(curW - lastStageWidth) > 2 ||
        instances.some(function (inst) { return inst.hasFallbackDimensions; })
      );
      lastStageWidth = curW;
      if (needsRemeasure) {
        relayoutAll(false);
      } else if (state.camMode === "fit") {
        instances.forEach(function (inst) { fitOverview(inst, false); });
      } else {
        instances.forEach(function (inst) { applyCamera(inst, false); });
      }
    });
    ro.observe(stageEl);
  }

  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("load", function () {
      relayoutAll(false);
    });
  }

  if (document.fonts && document.fonts.ready && typeof document.fonts.ready.then === "function") {
    document.fonts.ready.then(function () {
      relayoutAll(false);
    });
  }

  syncControlState();
  renderStage();
})();
