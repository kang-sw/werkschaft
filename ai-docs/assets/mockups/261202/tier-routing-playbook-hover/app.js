(function () {
  "use strict";

  const SVG_NS = "http://www.w3.org/2000/svg";
  const SIZES = ["small", "medium", "large", "xlarge"];
  const SHORT = { small: "S", medium: "M", large: "L", xlarge: "XL" };
  const PALETTE = ["claude", "codex", "agy", "werk", "pi-rpc"];
  const HOVER_OPEN_MS = 140;
  const HOVER_CLOSE_MS = 90;

  const MODEL_BINDINGS = {
    claude: {
      small: "claude · claude-haiku-4-5",
      medium: "claude · claude-sonnet-4-6",
      large: "claude · claude-opus-4-6",
      xlarge: "claude · claude-opus-4-6 · max"
    },
    codex: {
      small: "codex · gpt-5.3-codex · low",
      medium: "codex · gpt-5.3-codex · medium",
      large: "codex · gpt-5.3-codex · high",
      xlarge: "codex · gpt-5.3-codex · xhigh"
    },
    agy: {
      small: "agy · gemini-3-flash",
      medium: "agy · gemini-3-pro",
      large: "agy · gemini-3-pro · high",
      xlarge: "agy · gemini-3-pro · deep"
    },
    werk: {
      small: "werk · openrouter/qwen3-coder",
      medium: "werk · openrouter/claude-sonnet-4.6",
      large: "werk · openrouter/claude-opus-4.6",
      xlarge: "werk · openrouter/claude-opus-4.6"
    },
    "pi-rpc": {
      small: "pi-rpc · local-fast",
      medium: "pi-rpc · local-core",
      large: "pi-rpc · local-deep",
      xlarge: "pi-rpc · local-deep"
    }
  };

  const OPTION_META = {
    a: {
      badge: "안 A · 경량 호버 툴팁",
      summary: "노드 호버 시 140ms 지연 후 플레이북명·티어·1~2줄 설명만 띄우는 경량 툴팁입니다. 오른쪽 포트(.port) 위에서는 억제되며 클릭 시 기존 인스펙터가 열립니다."
    },
    b: {
      badge: "안 B · 요약 호버 카드",
      summary: "이름·rsrc 경로·부모 그룹·한국어 설명·최종 해석 경로(→ codex.medium)를 한눈에 보여주는 미니 카드입니다. 클릭하면 호버 카드를 닫고 인스펙터를 엽니다."
    },
    c: {
      badge: "안 C · 호버 툴팁 + 인스펙터 통합",
      summary: "그래프에서는 1줄 초경량 툴팁으로 스캔하고, 클릭해 여는 인스펙터(aside.insp) 상단에 전체 설명 블록을 상시 배치해 탐색과 편집을 분리합니다."
    }
  };

  function initialNodes() {
    return [
      // Depth 1: Built-in groups
      {
        name: "review",
        kind: "group",
        depth: 1,
        pointers: { "*": "claude.*" },
        defaults: { "*": "claude.*" },
        desc: "코드 리뷰, 티켓 게이트, 컴팩션·감독 분류 등 검토/판별 역할을 묶는 기본 그룹입니다."
      },
      {
        name: "explore",
        kind: "group",
        depth: 1,
        pointers: { "*": "codex.*" },
        defaults: { "*": "codex.*" },
        desc: "읽기 전용 코드베이스 탐색과 사전 레퍼런스 정찰 역할을 묶는 기본 그룹입니다."
      },
      {
        name: "implement",
        kind: "group",
        depth: 1,
        pointers: { "*": "codex.*" },
        defaults: { "*": "codex.*" },
        desc: "코드 구현, 티켓 실행, 목업 제작 등 산출물 생성 워커를 묶는 기본 그룹입니다."
      },

      // Depth 2: Playbook role nodes (10 roles)
      {
        name: "mockup-writer",
        kind: "role",
        depth: 2,
        size: "medium",
        parentGroup: "implement",
        rsrcPath: "rsrc/mockup-writer",
        pointers: { "*": "@caller.*" },
        defaults: { "*": "implement:*" },
        desc: "화이트보드에 바로 마운트할 수 있는 독립형 HTML/CSS/JS 목업을 작성·수정하는 워커."
      },
      {
        name: "code-review-correctness",
        kind: "role",
        depth: 2,
        size: "medium",
        parentGroup: "review",
        rsrcPath: "rsrc/code-review-correctness",
        pointers: { "*": "review:*" },
        defaults: { "*": "review:*" },
        desc: "변경된 코드의 로직 정확성·엣지케이스·회귀 위험을 집중 감사하는 리뷰어."
      },
      {
        name: "ticket-handler",
        kind: "role",
        depth: 2,
        size: "medium",
        parentGroup: "review",
        rsrcPath: "rsrc/ticket-handler",
        pointers: { "*": "review:*" },
        defaults: { "*": "review:*" },
        desc: "티켓의 ready/ 승격, 에픽 리뷰, 개정 절차를 규칙에 맞게 처리하는 핸들러."
      },
      {
        name: "compaction-summary",
        label: "컴팩션 요약",
        kind: "role",
        depth: 2,
        size: "small",
        parentGroup: "review",
        rsrcPath: "rsrc/compaction-summary",
        pointers: { "*": "review:*" },
        defaults: { "*": "review:*" },
        desc: "컨텍스트 압축 시 재개에 필요한 작업 상태와 결정을 요약하는 워커."
      },
      {
        name: "worker-supervisor-triage",
        label: "워커 감시 트리아지",
        kind: "role",
        depth: 2,
        size: "small",
        parentGroup: "review",
        rsrcPath: "rsrc/worker-supervisor-triage",
        pointers: { "*": "review:*" },
        defaults: { "*": "review:*" },
        desc: "장시간 실행 중인 코딩 워커의 진행 상태를 1차 분류해 정상/경고 여부를 판별합니다."
      },
      {
        name: "playbook-explore",
        kind: "role",
        depth: 2,
        size: "small",
        parentGroup: "explore",
        rsrcPath: "rsrc/explore",
        pointers: { "*": "explore:*" },
        defaults: { "*": "explore:*" },
        desc: "읽기 전용 코드베이스 탐색 워커. 스코프가 정해진 질문에 근거 파일·라인을 인용해 답합니다."
      },
      {
        name: "reference-discovery",
        kind: "role",
        depth: 2,
        size: "small",
        parentGroup: "explore",
        rsrcPath: "rsrc/reference-discovery",
        pointers: { "*": "explore:*" },
        defaults: { "*": "explore:*" },
        desc: "구현 전 관련 문서·매뉴얼·예제 경로를 선행 탐색하는 정찰 워커."
      },
      {
        name: "ticket-worker",
        kind: "role",
        depth: 2,
        size: "medium",
        parentGroup: "implement",
        rsrcPath: "rsrc/ticket-worker",
        pointers: { "*": "implement:*", medium: "codex.medium" },
        defaults: { "*": "implement:*" },
        desc: "티켓의 페이즈 계획에 따라 구현·검증·커밋을 수행하는 표준 실행 워커."
      },
      {
        name: "ticket-worker-elevated",
        kind: "role",
        depth: 2,
        size: "large",
        parentGroup: "implement",
        rsrcPath: "rsrc/ticket-worker-elevated",
        pointers: { "*": "implement:*" },
        defaults: { "*": "implement:*" },
        desc: "대형·다모듈 티켓을 하위 워커 조율까지 포함해 미니 리드로 수행하는 상위 실행 워커."
      },
      {
        name: "implementer",
        kind: "role",
        depth: 2,
        size: "medium",
        parentGroup: "implement",
        rsrcPath: "rsrc/implementer",
        pointers: { "*": "implement:*" },
        defaults: { "*": "implement:*" },
        desc: "수립된 계획을 받아 코드 작성과 테스트 통과까지 마무리하는 구현 워커."
      }
    ];
  }

  const state = {
    option: "a",
    theme: "dark",
    callerHarness: "codex",
    leadHarness: "",
    nodes: initialNodes(),
    hover: null,
    selected: null,
    pinnedHover: "ticket-worker",
    drag: null
  };

  let hoverOpenTimer = null;
  let hoverCloseTimer = null;
  let currentTipNode = null;

  const $ = (sel, root = document) => root.querySelector(sel);
  const trCard = $("#trCard");
  const graphGrid = $("#graphGrid");
  const wiresSvg = $("#wiresSvg");
  const stageWrap = $("#stageWrap");
  const traceBar = $("#traceBar");
  const dirtyInfo = $("#dirtyInfo");
  const pbTip = $("#pbTip");
  const inspPanel = $("#inspPanel");
  const optBadge = $("#optBadge");
  const optSummary = $("#optSummary");
  const resetPreviewBtn = $("#resetPreviewBtn");
  const resetAllBtn = $("#resetAllBtn");
  const rubber = $("#rubber");
  const rubberPath = $("#rubberPath");
  const rubberDot = $("#rubberDot");
  const dragTip = $("#dragTip");

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function svgEl(tag) {
    return document.createElementNS(SVG_NS, tag);
  }

  function sh(size) {
    return size === "*" ? "*" : (SHORT[size] || size);
  }

  function findNode(name) {
    return state.nodes.find((n) => n.name === name) || null;
  }

  function decodePointer(pointer) {
    if (!pointer) return { kind: "caller", name: "caller", size: "*" };
    const dyn = /^@(caller|lead)\.(\*|small|medium|large|xlarge)$/.exec(pointer);
    if (dyn) return { kind: "@" + dyn[1], name: "@" + dyn[1], size: dyn[2] };
    const colon = pointer.indexOf(":");
    if (colon >= 0) {
      return { kind: "node", name: pointer.slice(0, colon), size: pointer.slice(colon + 1) };
    }
    const dot = pointer.indexOf(".");
    if (dot >= 0) {
      return { kind: "harness", name: pointer.slice(0, dot), size: pointer.slice(dot + 1) };
    }
    return { kind: "caller", name: "caller", size: "*" };
  }

  function nodeEdges(node) {
    const edges = [];
    const ptrs = node.pointers || {};
    const selectors = ["*"].concat(SIZES.filter((s) => Object.prototype.hasOwnProperty.call(ptrs, s)));
    selectors.forEach((sel) => {
      const val = ptrs[sel];
      if (val === undefined) return;
      const d = decodePointer(val);
      edges.push({
        selector: sel,
        kind: d.kind,
        to: d.name,
        size: d.size,
        target: val
      });
    });
    return edges;
  }

  function edgeTargetId(edge) {
    if (edge.kind === "@caller" || edge.kind === "@lead") return edge.kind;
    if (edge.kind === "node") return "n:" + edge.to;
    if (edge.kind === "harness") return "h:" + edge.to;
    return "caller";
  }

  function hasOverride(node) {
    const ptrs = node.pointers || {};
    const defs = node.defaults || {};
    return Object.keys(ptrs).some((k) => ptrs[k] !== (defs[k] || "")) ||
      Object.keys(defs).some((k) => (ptrs[k] || "") !== defs[k]);
  }

  function edgeClass(node, edge) {
    if (edge.kind === "caller") return "fall";
    if (edge.kind === "@caller" || edge.kind === "@lead") {
      return "explicit-" + edge.kind.slice(1) + (edge.selector !== "*" ? " exc" : "");
    }
    if (edge.selector !== "*") return "exc";
    const defVal = (node.defaults && node.defaults[edge.selector]) || "";
    const curVal = (node.pointers && node.pointers[edge.selector]) || "";
    return curVal !== defVal ? "user" : "default";
  }

  function resolveRoute(node, size) {
    const reqSize = size || node.size || "medium";
    const token = node.name + (node.size ? "" : ":" + reqSize);
    const hops = [];
    let cur = node;
    let curSize = reqSize;
    let guard = 0;

    while (cur && guard < 8) {
      guard += 1;
      const ptr = cur.pointers[curSize] !== undefined ? cur.pointers[curSize] : cur.pointers["*"];
      const d = decodePointer(ptr);
      if (d.kind === "caller") {
        hops.push({ from: cur.name, to: state.callerHarness + "." + curSize, via: "caller" });
        return {
          size: reqSize,
          token,
          hops,
          harness: state.callerHarness,
          targetLabel: state.callerHarness + "." + curSize,
          binding: MODEL_BINDINGS[state.callerHarness][curSize],
          isCaller: true
        };
      }
      if (d.kind === "@caller" || d.kind === "@lead") {
        const effSize = d.size === "*" ? curSize : d.size;
        const h = d.kind === "@caller" ? state.callerHarness : (state.leadHarness || state.callerHarness);
        hops.push({ from: cur.name, to: h + "." + effSize, via: d.kind });
        return {
          size: reqSize,
          token,
          hops,
          harness: h,
          targetLabel: d.kind + " (" + h + "." + effSize + ")",
          binding: MODEL_BINDINGS[h][effSize],
          isCaller: d.kind === "@caller",
          dynamic: d.kind
        };
      }
      if (d.kind === "harness") {
        const effSize = d.size === "*" ? curSize : d.size;
        hops.push({ from: cur.name, to: d.name + "." + effSize, via: "harness" });
        return {
          size: reqSize,
          token,
          hops,
          harness: d.name,
          targetLabel: d.name + "." + effSize,
          binding: (MODEL_BINDINGS[d.name] && MODEL_BINDINGS[d.name][effSize]) || (d.name + " · " + effSize),
          isCaller: false
        };
      }
      if (d.kind === "node") {
        const nextSize = d.size === "*" ? curSize : d.size;
        hops.push({ from: cur.name, to: d.name, via: "node" });
        cur = findNode(d.name);
        curSize = nextSize;
        continue;
      }
      break;
    }

    return {
      size: reqSize,
      token,
      hops,
      harness: state.callerHarness,
      targetLabel: state.callerHarness + "." + reqSize,
      binding: MODEL_BINDINGS[state.callerHarness][reqSize],
      isCaller: false
    };
  }

  function inboundOf(nodeName) {
    return state.nodes.filter((n) => nodeEdges(n).some((e) => e.kind === "node" && e.to === nodeName)).map((n) => n.name);
  }

  function computeUsage() {
    const u = { caller: 0, "@caller": 0, "@lead": 0, harness: {} };
    function addH(h, sel) {
      if (!u.harness[h]) u.harness[h] = { total: 0 };
      u.harness[h][sel] = (u.harness[h][sel] || 0) + 1;
      u.harness[h].total += 1;
    }
    state.nodes.forEach((n) => {
      nodeEdges(n).forEach((e) => {
        if (e.kind === "caller") u.caller += 1;
        else if (e.kind === "@caller" || e.kind === "@lead") u[e.kind] += 1;
        else if (e.kind === "harness") addH(e.to, e.size === "*" ? "*" : e.size);
      });
    });
    // Also mark resolved S/M/L chips actually used by role nodes
    state.nodes.filter((n) => n.kind === "role").forEach((n) => {
      const r = resolveRoute(n, n.size);
      if (r && r.harness && u.harness[r.harness]) {
        u.harness[r.harness][n.size] = (u.harness[r.harness][n.size] || 0) + 1;
      }
    });
    return u;
  }

  function chipText(selector, edge) {
    const size = edge.size || "*";
    let to;
    if (edge.kind === "caller") to = "호출자";
    else if (edge.kind === "@caller" || edge.kind === "@lead") to = edge.kind + "." + sh(size);
    else if (edge.kind === "harness") to = size === "*" ? edge.to + ".*" : edge.to + "." + sh(size);
    else to = edge.to + (size !== "*" ? ":" + sh(size) : "");
    return sh(selector) + "→" + to;
  }

  function renderGraph() {
    graphGrid.replaceChildren();
    const roles = state.nodes.filter((n) => n.kind === "role");
    const groups = state.nodes.filter((n) => n.kind === "group");
    const usage = computeUsage();

    // Depth 2: Playbook role cards
    const colRoles = el("div", "col");
    colRoles.dataset.depth = "2";
    const hdRoles = el("div", "colhd");
    hdRoles.append(el("b", "", "깊이 2 · 플레이북"), el("span", "", String(roles.length)));
    colRoles.append(hdRoles);

    let prevGroup = null;
    roles.forEach((node) => {
      const edges = nodeEdges(node);
      const starEdge = edges.find((e) => e.selector === "*");
      const groupKey = starEdge ? edgeTargetId(starEdge) : "";
      const card = buildNodeCard(node, edges);
      if (prevGroup !== null && groupKey !== prevGroup) card.classList.add("gap-top");
      prevGroup = groupKey;
      colRoles.append(card);
    });
    graphGrid.append(colRoles);

    // Depth 1: Built-in groups
    const colGroups = el("div", "col");
    colGroups.dataset.depth = "1";
    const hdGroups = el("div", "colhd");
    hdGroups.append(el("b", "", "깊이 1 · 그룹"), el("span", "", String(groups.length)));
    colGroups.append(hdGroups);
    groups.forEach((node) => {
      colGroups.append(buildNodeCard(node, nodeEdges(node)));
    });
    const grpCtrls = el("div", "tr-group-controls");
    const addBtn = el("button", "btn ghost tr-add-group", "+ 그룹");
    addBtn.type = "button";
    addBtn.disabled = true;
    addBtn.title = "목업 보기 전용 컨트롤";
    grpCtrls.append(addBtn);
    colGroups.append(grpCtrls);
    graphGrid.append(colGroups);

    // Depth 0: Terminal palette
    const colTerms = el("div", "col pal");
    colTerms.dataset.depth = "0";
    const hdTerms = el("div", "colhd");
    hdTerms.append(el("b", "", "깊이 0 · 종단"), el("span", "", String(3 + PALETTE.length)));
    colTerms.append(hdTerms);

    const callerTerm = el("div", "term caller");
    callerTerm.dataset.id = "caller";
    callerTerm.dataset.drop = "caller";
    callerTerm.tabIndex = 0;
    const cHead = el("div", "th");
    cHead.append(el("b", "tn", "호출자 · " + state.callerHarness + ".*"), el("span", "tcnt", String(usage.caller)));
    callerTerm.append(cHead);
    colTerms.append(callerTerm);

    ["caller", "lead"].forEach((kind) => {
      const id = "@" + kind;
      const h = kind === "caller" ? state.callerHarness : (state.leadHarness || state.callerHarness);
      const term = el("div", "term explicit-" + kind);
      term.dataset.id = id;
      term.dataset.drop = id;
      term.tabIndex = 0;
      const th = el("div", "th");
      th.append(
        el("i", "inport"),
        el("b", "tn", kind === "caller" ? "호출자 하네스" : "루트 리드 하네스"),
        el("code", "mono", id),
        el("span", "tcnt", String(usage[id]))
      );
      term.append(th, el("span", "tsub mono", h + ".*"));
      colTerms.append(term);
    });

    PALETTE.forEach((h) => {
      const use = usage.harness[h] || { total: 0 };
      const term = el("div", "term harness" + (use.total ? " used" : " unused"));
      term.dataset.id = "h:" + h;
      term.dataset.drop = "harness:" + h + ":*";
      term.tabIndex = 0;
      const th = el("div", "th");
      th.append(el("i", "inport"), el("b", "tn mono", h));
      const star = el("span", "star" + (use["*"] ? " used" : ""), "*");
      th.append(star, el("span", "tcnt", use.total ? String(use.total) : ""));
      const chips = el("div", "tchips");
      SIZES.forEach((s) => {
        const chip = el("span", "tchip" + (use[s] ? " used" : ""), SHORT[s]);
        chip.dataset.drop = "harness:" + h + ":" + s;
        chip.title = h + "." + s + "에 고정";
        chips.append(chip);
      });
      th.append(chips);
      term.append(th);
      colTerms.append(term);
    });

    graphGrid.append(colTerms);
    requestAnimationFrame(() => {
      drawWires();
      applyFocus();
      renderDock();
      positionInspector();
      repositionPinnedOrActiveTip();
    });
  }

  function buildNodeCard(node, edges) {
    const isRole = node.kind === "role";
    const over = hasOverride(node);
    const sel = state.selected === node.name;
    const card = el("div", "node kind-" + node.kind + (over ? " over" : "") + (sel ? " sel" : ""));
    card.dataset.node = node.name;
    card.dataset.id = "n:" + node.name;
    card.tabIndex = 0;
    card.setAttribute("role", "button");
    card.setAttribute("aria-label", node.label || node.name);

    card.append(el("span", "dot"));
    const nm = el("b", "nm" + (isRole && !node.label ? " stem" : ""), node.label || node.name);
    card.append(nm);

    if (isRole) {
      card.append(el("span", "sz", sh(node.size)));
    } else {
      card.dataset.drop = "node:" + node.name;
      card.append(el("span", "tag", "그룹"));
    }

    const exceptions = edges.filter((e) => e.selector !== "*");
    if (exceptions.length) {
      const chips = el("span", "ovs");
      exceptions.forEach((e) => {
        const chip = el("span", "ov", chipText(e.selector, e));
        chip.dataset.selector = e.selector;
        chips.append(chip);
      });
      card.append(chips);
    }

    if (!isRole) {
      const count = inboundOf(node.name).length;
      if (count) card.append(el("span", "cnt", String(count)));
    }

    if (isRole) {
      const r = resolveRoute(node, node.size);
      if (r.dynamic === "@caller" || r.dynamic === "@lead") {
        card.append(el("span", "tag explicit-" + r.dynamic.slice(1), r.dynamic + " · " + r.harness));
      }
    }

    const port = el("span", "port");
    port.dataset.port = "1";
    port.title = "대상으로 끌어다 놓으세요 (포트 호버 시 설명 팝오버 억제)";
    card.append(port);
    return card;
  }

  function drawWires() {
    if (!graphGrid.isConnected) return;
    wiresSvg.setAttribute("width", "0");
    wiresSvg.setAttribute("height", "0");
    const box = graphGrid.getBoundingClientRect();
    wiresSvg.setAttribute("width", String(Math.ceil(box.width)));
    wiresSvg.setAttribute("height", String(Math.ceil(box.height)));
    wiresSvg.replaceChildren();

    const at = {};
    graphGrid.querySelectorAll("[data-id]").forEach((elNode) => {
      const head = elNode.querySelector(".th");
      const r = elNode.getBoundingClientRect();
      const hr = head ? head.getBoundingClientRect() : r;
      at[elNode.dataset.id] = { left: r.left, right: r.right, y: hr.top + hr.height / 2 };
    });

    state.nodes.forEach((node) => {
      const from = at["n:" + node.name];
      if (!from) return;
      nodeEdges(node).forEach((e) => {
        const tid = edgeTargetId(e);
        const to = at[tid];
        if (!to) return;
        const x1 = from.right - box.left;
        const y1 = from.y - box.top;
        const x2 = to.left - box.left;
        const y2 = to.y - box.top;
        const dx = Math.max(24, (x2 - x1) / 2);
        const path = svgEl("path");
        path.setAttribute("d", `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`);
        path.setAttribute("class", "wire " + edgeClass(node, e));
        path.dataset.key = node.name + ">" + tid;
        wiresSvg.append(path);
        if (e.selector !== "*") {
          const label = svgEl("text");
          label.setAttribute("x", String((x1 + x2) / 2));
          label.setAttribute("y", String((y1 + y2) / 2 - 4));
          label.setAttribute("class", "wlabel");
          label.textContent = sh(e.selector);
          label.dataset.key = node.name + ">" + tid;
          wiresSvg.append(label);
        }
      });
    });
  }

  function litFor(focus) {
    const lit = { ids: {}, keys: {} };
    if (!focus) return lit;
    const seed = focus.type === "node" ? "n:" + focus.name : focus.id;
    const outgoing = new Map();
    const incoming = new Map();
    state.nodes.forEach((node) => {
      nodeEdges(node).forEach((edge) => {
        const from = "n:" + node.name;
        const to = edgeTargetId(edge);
        const link = { from, to, key: node.name + ">" + to };
        if (!outgoing.has(from)) outgoing.set(from, []);
        if (!incoming.has(to)) incoming.set(to, []);
        outgoing.get(from).push(link);
        incoming.get(to).push(link);
      });
    });
    function walk(index, next) {
      const visited = new Set();
      const pending = [seed];
      while (pending.length) {
        const id = pending.pop();
        if (visited.has(id)) continue;
        visited.add(id);
        lit.ids[id] = true;
        (index.get(id) || []).forEach((link) => {
          lit.keys[link.key] = true;
          pending.push(link[next]);
        });
      }
    }
    walk(outgoing, "to");
    walk(incoming, "from");
    return lit;
  }

  function currentFocus() {
    if (state.hover) return state.hover;
    if (state.selected) return { type: "node", name: state.selected };
    if (state.pinnedHover) return { type: "node", name: state.pinnedHover };
    return null;
  }

  function applyFocus() {
    const focus = currentFocus();
    const lit = litFor(focus);
    stageWrap.classList.toggle("focusing", !!focus);
    stageWrap.querySelectorAll("[data-id]").forEach((n) => {
      n.classList.toggle("lit", !!focus && !!lit.ids[n.dataset.id]);
    });
    stageWrap.querySelectorAll(".wire, .wlabel").forEach((w) => {
      w.classList.toggle("lit", !!focus && !!lit.keys[w.dataset.key]);
    });
  }

  function renderRouteChips(node, size) {
    const r = resolveRoute(node, size);
    const wrap = el("span", "route");
    wrap.append(el("code", "hop start", r.token));
    r.hops.forEach((hop, idx) => {
      wrap.append(el("span", "arrow", "→"));
      let text = hop.to;
      if (hop.via === "@caller") text = "@caller · " + hop.to;
      if (hop.via === "@lead") text = "@lead · " + hop.to;
      const cls = "hop" +
        (hop.via === "@caller" ? " explicit-caller" : "") +
        (idx === r.hops.length - 1 ? " end" : "");
      wrap.append(el("code", cls, text));
    });
    wrap.append(el("span", "binding", r.binding));
    return wrap;
  }

  function renderDock() {
    traceBar.replaceChildren(el("span", "tlbl", `트레이스(호출자 ${state.callerHarness}):`));
    const focus = currentFocus();
    if (!focus || focus.type !== "node") {
      traceBar.append(el("span", "hint", "노드에 마우스를 올리거나 선택하면 트레이스를 볼 수 있습니다."));
      return;
    }
    const node = findNode(focus.name);
    if (!node) return;
    const lines = el("div", "tlines");
    const line = el("div", "tline");
    line.append(renderRouteChips(node, node.size || "medium"));
    lines.append(line);
    traceBar.append(lines);

    const changedCount = state.nodes.filter(hasOverride).length - 1;
    if (changedCount > 0) {
      dirtyInfo.replaceChildren(
        el("i", "pulse"),
        el("b", "", `저장하지 않은 변경 ${changedCount}건`),
        el("span", "dim", " · 목업 미리보기")
      );
    } else {
      dirtyInfo.replaceChildren(el("span", "dim", "저장됨 · 전역 · 리비전 42"));
    }
  }

  // ---- Playbook Hover Popover (.pb-tip) ----
  function renderTipContent(node, isPinned) {
    pbTip.className = "pb-tip mode-" + state.option;
    pbTip.replaceChildren();
    const r = resolveRoute(node, node.size);

    if (state.option === "a") {
      const hd = el("div", "pb-a-hd");
      const title = el("span", "pb-a-title" + (node.label ? "" : " mono"), node.label || node.name);
      hd.append(title);
      if (node.label) hd.append(el("span", "pb-a-stem", node.name));
      hd.append(el("span", "sz", sh(node.size)));
      if (isPinned) {
        const pin = el("span", "pb-tip-pin");
        pin.append(el("i"), el("span", "", "호버해보세요"));
        pin.style.marginLeft = "auto";
        hd.append(pin);
      }
      pbTip.append(hd, el("p", "pb-a-desc", node.desc));
      return;
    }

    if (state.option === "b") {
      const hd = el("div", "pb-b-hd");
      const titles = el("div", "pb-b-titles");
      const nameRow = el("div", "pb-b-name-row");
      nameRow.append(el("span", "pb-b-name" + (node.label ? "" : " mono"), node.label || node.name));
      if (node.label) nameRow.append(el("span", "pb-a-stem", node.name));
      titles.append(nameRow, el("span", "pb-b-path", node.rsrcPath));
      const badges = el("div", "pb-b-badges");
      if (node.parentGroup) badges.append(el("span", "pb-b-grp", node.parentGroup));
      badges.append(el("span", "sz", sh(node.size)));
      hd.append(titles, badges);

      const routeBox = el("div", "pb-b-route");
      routeBox.append(el("span", "pb-b-rlbl", "해석 경로"));
      const rchip = el("span", "pb-b-rchip" + (r.dynamic === "@caller" ? " caller" : ""), "→ " + r.targetLabel);
      routeBox.append(rchip, el("span", "binding", r.binding));

      const foot = el("div", "pb-b-foot");
      foot.append(el("span", "", "클릭하여 라우팅 편집"));
      if (isPinned) {
        const pin = el("span", "pb-tip-pin");
        pin.append(el("i"), el("span", "", "호버해보세요"));
        foot.append(pin);
      } else {
        foot.append(el("span", "mono dim", "port 드래그로 연결"));
      }
      pbTip.append(hd, el("p", "pb-b-desc", node.desc), routeBox, foot);
      return;
    }

    // Option C: ultra-compact 1-line tooltip
    pbTip.append(
      el("span", "pb-c-stem", node.label || node.name),
      el("span", "sz", sh(node.size)),
      el("span", "pb-c-sep", "·"),
      el("span", "pb-c-desc", node.desc)
    );
    if (isPinned) {
      const pin = el("span", "pb-tip-pin");
      pin.append(el("i"), el("span", "", "호버해보세요"));
      pbTip.append(pin);
    }
  }

  function positionTip(nodeName) {
    const anchor = graphGrid.querySelector(`[data-node="${nodeName}"]`);
    if (!anchor) return;
    const rect = anchor.getBoundingClientRect();
    const tipRect = pbTip.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const margin = 8;
    const gap = 8;

    // Position below-left (or above-left) so the right-edge .port stays 100% uncovered
    const spaceBelow = vh - margin - (rect.bottom + gap);
    const spaceAbove = rect.top - gap - margin;
    const placeAbove = tipRect.height > spaceBelow && spaceAbove > spaceBelow;

    const left = Math.max(margin, Math.min(rect.left, vw - tipRect.width - margin));
    pbTip.style.left = left + "px";
    if (placeAbove) {
      pbTip.style.top = "auto";
      pbTip.style.bottom = (vh - rect.top + gap) + "px";
    } else {
      pbTip.style.top = Math.min(rect.bottom + gap, vh - tipRect.height - margin) + "px";
      pbTip.style.bottom = "auto";
    }
  }

  function showTip(nodeName, isPinned) {
    const node = findNode(nodeName);
    if (!node || node.kind !== "role") return;
    if (state.drag) return;
    if (!isPinned && state.selected === nodeName) return;

    currentTipNode = nodeName;
    graphGrid.querySelectorAll(".node.hovered-tip").forEach((n) => n.classList.remove("hovered-tip"));
    const card = graphGrid.querySelector(`[data-node="${nodeName}"]`);
    if (card) card.classList.add("hovered-tip");

    renderTipContent(node, isPinned);
    pbTip.hidden = false;
    positionTip(nodeName);
    requestAnimationFrame(() => {
      if (currentTipNode === nodeName && !pbTip.hidden) {
        positionTip(nodeName);
        pbTip.classList.add("on");
      }
    });
  }

  function hideTip() {
    clearTimeout(hoverOpenTimer);
    hoverOpenTimer = null;
    currentTipNode = null;
    pbTip.classList.remove("on");
    pbTip.hidden = true;
    graphGrid.querySelectorAll(".node.hovered-tip").forEach((n) => n.classList.remove("hovered-tip"));
  }

  function repositionPinnedOrActiveTip() {
    if (!pbTip.hidden && currentTipNode) {
      positionTip(currentTipNode);
    }
  }

  function scheduleTip(nodeName) {
    clearTimeout(hoverCloseTimer);
    hoverCloseTimer = null;
    if (currentTipNode === nodeName && !pbTip.hidden) return;
    clearTimeout(hoverOpenTimer);
    const delay = !pbTip.hidden ? 55 : HOVER_OPEN_MS;
    hoverOpenTimer = setTimeout(() => {
      showTip(nodeName, false);
    }, delay);
  }

  function scheduleCloseTip() {
    clearTimeout(hoverOpenTimer);
    hoverOpenTimer = null;
    clearTimeout(hoverCloseTimer);
    hoverCloseTimer = setTimeout(() => {
      if (state.pinnedHover) {
        showTip(state.pinnedHover, true);
      } else {
        hideTip();
      }
    }, HOVER_CLOSE_MS);
  }

  // ---- Inspector (aside.insp) ----
  function buildPointerSelect(node, selector, primary) {
    const row = el("div", "prow");
    const target = el("select", "sel mono");
    const curVal = node.pointers[selector] !== undefined ? node.pointers[selector] : (selector === "*" ? "" : null);
    const d = curVal === null ? { kind: "inherit", name: "", size: "*" } : decodePointer(curVal);

    if (primary) {
      const noneOpt = el("option", "", `Caller (${state.callerHarness}.*)`);
      noneOpt.value = "caller";
      target.append(noneOpt);
    } else {
      const inhOpt = el("option", "", "기본값(*) 따름");
      inhOpt.value = "inherit";
      target.append(inhOpt);
    }

    const grpGroup = document.createElement("optgroup");
    grpGroup.label = "레벨 1 그룹";
    state.nodes.filter((x) => x.kind === "group" && x.name !== node.name).forEach((g) => {
      const o = el("option", "", g.name);
      o.value = "node:" + g.name;
      grpGroup.append(o);
    });
    target.append(grpGroup);

    const hGroup = document.createElement("optgroup");
    hGroup.label = "하네스 슬롯";
    PALETTE.forEach((h) => {
      const o = el("option", "", h);
      o.value = "harness:" + h;
      hGroup.append(o);
    });
    const dc = el("option", "", "호출자 하네스 (@caller)");
    dc.value = "@caller";
    const dl = el("option", "", "루트 리드 하네스 (@lead)");
    dl.value = "@lead";
    hGroup.append(dc, dl);
    target.append(hGroup);

    const sizeSel = el("select", "sel mono");
    const passOpt = el("option", "", "* (요청 크기)");
    passOpt.value = "*";
    sizeSel.append(passOpt);
    SIZES.forEach((s) => sizeSel.append(el("option", "", s)));

    let want = "inherit";
    if (d.kind === "caller") want = "caller";
    else if (d.kind === "@caller" || d.kind === "@lead") want = d.kind;
    else if (d.kind === "node") want = "node:" + d.name;
    else if (d.kind === "harness") want = "harness:" + d.name;
    target.value = want;
    sizeSel.value = d.size || "*";
    sizeSel.disabled = want === "inherit" || want === "caller";

    function applyChange() {
      const tv = target.value;
      sizeSel.disabled = tv === "inherit" || tv === "caller";
      const sv = sizeSel.value || "*";
      if (tv === "inherit") {
        delete node.pointers[selector];
      } else if (tv === "caller") {
        node.pointers[selector] = "";
      } else if (tv === "@caller" || tv === "@lead") {
        node.pointers[selector] = tv + "." + sv;
      } else if (tv.startsWith("node:")) {
        node.pointers[selector] = tv.slice(5) + ":" + sv;
      } else if (tv.startsWith("harness:")) {
        node.pointers[selector] = tv.slice(8) + "." + sv;
      }
      renderGraph();
      renderInspector();
    }

    target.addEventListener("change", applyChange);
    sizeSel.addEventListener("change", applyChange);
    row.append(target, sizeSel);
    return row;
  }

  function renderInspector() {
    if (!state.selected) {
      inspPanel.hidden = true;
      inspPanel.replaceChildren();
      return;
    }
    const node = findNode(state.selected);
    if (!node) {
      inspPanel.hidden = true;
      return;
    }

    inspPanel.hidden = false;
    inspPanel.replaceChildren();

    const hd = el("div", "insp-hd");
    hd.append(
      el("b", "mono iname", node.name),
      el("span", "tag", node.kind === "role" ? "플레이북" : "그룹")
    );
    if (node.size) hd.append(el("span", "sz", sh(node.size)));
    const closeBtn = el("button", "x", "×");
    closeBtn.type = "button";
    closeBtn.title = "닫기";
    closeBtn.addEventListener("click", () => selectNode(null));
    hd.append(el("span", "sp"), closeBtn);
    inspPanel.append(hd);

    const body = el("div", "insp-body");

    // Option C: dedicated tonal bio block inside aside.insp
    if (state.option === "c" && node.desc) {
      const bio = el("div", "insp-bio");
      const top = el("div", "insp-bio-top");
      top.append(el("span", "insp-bio-path", node.rsrcPath || ("group/" + node.name)));
      if (node.parentGroup) {
        top.append(el("span", "insp-bio-group", "그룹 · " + node.parentGroup));
      }
      bio.append(top, el("p", "insp-bio-desc", node.desc));
      body.append(bio);
    }

    if (node.defaults && node.defaults["*"]) {
      body.append(el("p", "hint", "기본 제공값: " + node.defaults["*"]));
    }

    body.append(el("div", "sect-lbl", "기본 포인터"));
    body.append(buildPointerSelect(node, "*", true));
    body.append(el("p", "hint tr-explicit-hint", "명시적 @caller 및 @lead 대상은 프로젝트 bare 재매핑을 건너뜁니다."));

    const sect = el("div", "sect-hd");
    sect.append(
      el("b", "", "크기별 예외"),
      el("span", "dim", "요청한 특정 크기에 대해 포인터를 따로 지정합니다.")
    );
    body.append(sect);

    SIZES.forEach((s) => {
      const erow = el("div", "erow");
      erow.append(el("span", "sz big", SHORT[s]), buildPointerSelect(node, s, false));
      body.append(erow);
    });

    const itrace = el("div", "itrace");
    itrace.append(el("b", "", `실시간 트레이스(호출자 ${state.callerHarness})`));
    const tlines = el("div", "tlines");
    const tline = el("div", "tline");
    tline.append(renderRouteChips(node, node.size || "medium"));
    tlines.append(tline);
    itrace.append(tlines);
    body.append(itrace);

    inspPanel.append(body);

    const foot = el("div", "insp-foot");
    if (hasOverride(node)) {
      const rst = el("button", "btn", "기본값으로 되돌리기");
      rst.type = "button";
      rst.addEventListener("click", () => {
        node.pointers = Object.assign({}, node.defaults);
        renderGraph();
        renderInspector();
      });
      foot.append(rst);
    }
    inspPanel.append(foot);

    requestAnimationFrame(positionInspector);
  }

  function positionInspector() {
    if (inspPanel.hidden || !state.selected) return;
    const anchor = graphGrid.querySelector(`[data-node="${state.selected}"]`);
    if (!anchor) return;
    const rect = anchor.getBoundingClientRect();
    const panel = inspPanel.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const margin = 8;
    const gap = 12;

    const panelW = panel.width || 364;
    const panelH = Math.min(inspPanel.scrollHeight || 420, vh - margin * 2);

    if (rect.right + gap + panelW + margin <= vw) {
      inspPanel.style.left = (rect.right + gap) + "px";
      const top = Math.max(margin, Math.min(rect.top - 10, vh - panelH - margin));
      inspPanel.style.top = top + "px";
      inspPanel.style.bottom = "auto";
      inspPanel.style.maxHeight = (vh - margin * 2) + "px";
      return;
    }

    const below = Math.max(margin, Math.min(rect.bottom + 6, vh - margin));
    const above = Math.max(margin, Math.min(rect.top - 6, vh - margin));
    const spaceBelow = Math.max(0, vh - margin - below);
    const spaceAbove = Math.max(0, above - margin);
    const flip = panelH > spaceBelow && spaceAbove > spaceBelow;

    inspPanel.style.left = Math.max(margin, Math.min(rect.left, vw - panelW - margin)) + "px";
    inspPanel.style.top = flip ? "auto" : below + "px";
    inspPanel.style.bottom = flip ? (vh - above) + "px" : "auto";
    inspPanel.style.maxHeight = Math.max(220, flip ? spaceAbove : spaceBelow) + "px";
  }

  function selectNode(name) {
    state.selected = name;
    if (name) {
      state.pinnedHover = null;
      hideTip();
    }
    renderGraph();
    renderInspector();
  }

  // ---- Port drag interaction ----
  function attachDrag() {
    let pending = null;

    function portCenter(cardEl) {
      const p = cardEl.querySelector("[data-port]");
      const r = p.getBoundingClientRect();
      return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
    }

    function zoneAt(x, y) {
      const elAt = document.elementFromPoint(x, y);
      const z = elAt && elAt.closest ? elAt.closest("[data-drop]") : null;
      return z && graphGrid.contains(z) ? z : null;
    }

    function startDrag(src) {
      state.drag = { src, hot: null, from: portCenter(src.el) };
      state.pinnedHover = null;
      hideTip();
      document.body.classList.add("tr-dragging");
      trCard.classList.add("dragging");
      src.el.classList.add("drag-src");
      graphGrid.querySelectorAll("[data-drop]").forEach((z) => {
        const selfDrop = z.dataset.drop === "node:" + src.name;
        z.classList.add(selfDrop ? "dz-no" : "dz-ok");
      });
      rubber.classList.add("on");
    }

    function onMove(e) {
      if (!pending) return;
      if (!state.drag) {
        if (Math.hypot(e.clientX - pending.x, e.clientY - pending.y) < 5) return;
        startDrag(pending.src);
      }
      const d = state.drag;
      const z = zoneAt(e.clientX, e.clientY);
      if (d.hot && d.hot !== z) d.hot.classList.remove("dz-hot");
      d.hot = z;
      if (z && z.classList.contains("dz-ok")) z.classList.add("dz-hot");

      let x2 = e.clientX;
      let y2 = e.clientY;
      if (z && z.classList.contains("dz-ok")) {
        const zr = z.getBoundingClientRect();
        x2 = zr.left + (z.classList.contains("tchip") ? zr.width / 2 : 0);
        y2 = zr.top + (z.classList.contains("tchip") ? 0 : zr.height / 2);
        dragTip.textContent = d.src.name + " → " + z.dataset.drop.replace(/^node:/, "").replace(/^harness:/, "").replace(/:/g, ".");
      } else {
        dragTip.textContent = "그룹, 하네스 또는 크기 칩에 놓으세요";
      }
      dragTip.style.left = Math.min(window.innerWidth - 220, e.clientX + 14) + "px";
      dragTip.style.top = (e.clientY + 14) + "px";

      const f = d.from;
      const dx = Math.max(40, Math.abs(x2 - f.x) / 2);
      rubberPath.setAttribute("d", `M${f.x},${f.y} C${f.x + dx},${f.y} ${x2 - dx},${y2} ${x2},${y2}`);
      rubberDot.setAttribute("cx", String(x2));
      rubberDot.setAttribute("cy", String(y2));
    }

    function endDrag() {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("keydown", onKey, true);
      pending = null;
      document.body.classList.remove("tr-dragging");
      trCard.classList.remove("dragging");
      rubber.classList.remove("on");
      graphGrid.querySelectorAll(".dz-ok, .dz-no, .dz-hot, .drag-src").forEach((n) => {
        n.classList.remove("dz-ok", "dz-no", "dz-hot", "drag-src");
      });
      state.drag = null;
    }

    function onUp(e) {
      const d = state.drag;
      const p = pending;
      if (!d) {
        endDrag();
        if (p && !p.onPort) {
          selectNode(state.selected === p.src.name ? null : p.src.name);
        }
        return;
      }
      const z = zoneAt(e.clientX, e.clientY);
      const valid = z && z.classList.contains("dz-ok");
      const srcName = d.src.name;
      endDrag();
      if (!valid) return;
      const node = findNode(srcName);
      if (!node) return;
      const drop = z.dataset.drop;
      if (drop === "caller") node.pointers["*"] = "";
      else if (drop === "@caller" || drop === "@lead") node.pointers["*"] = drop + ".*";
      else if (drop.startsWith("node:")) node.pointers["*"] = drop.slice(5) + ":*";
      else if (drop.startsWith("harness:")) {
        const parts = drop.split(":");
        node.pointers["*"] = parts[1] + "." + parts[2];
      }
      renderGraph();
      if (state.selected === srcName) renderInspector();
    }

    function onKey(e) {
      if (e.key === "Escape") {
        e.stopPropagation();
        endDrag();
      }
    }

    graphGrid.addEventListener("pointerdown", (e) => {
      if (e.button !== 0 || state.drag) return;
      const cardEl = e.target.closest("[data-node]");
      if (!cardEl) return;
      const onPort = !!e.target.closest("[data-port]");
      pending = {
        src: { name: cardEl.dataset.node, el: cardEl },
        x: e.clientX,
        y: e.clientY,
        onPort
      };
      if (onPort) {
        e.preventDefault();
        hideTip();
      }
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onUp);
      window.addEventListener("keydown", onKey, true);
    });
  }

  // ---- Option switching & preview seeding ----
  function applyOption(opt, withSeed) {
    state.option = opt;
    document.querySelectorAll(".mk-opt-seg button").forEach((b) => {
      b.setAttribute("aria-pressed", String(b.dataset.opt === opt));
    });
    const meta = OPTION_META[opt];
    optBadge.textContent = meta.badge;
    optSummary.textContent = meta.summary;

    if (withSeed) {
      if (opt === "c") {
        // Option C showcases BOTH inspector bio (ticket-worker) AND 1-line hover tooltip (playbook-explore)
        state.selected = "ticket-worker";
        state.pinnedHover = "playbook-explore";
      } else {
        state.selected = null;
        state.pinnedHover = "ticket-worker";
      }
    }

    renderGraph();
    renderInspector();
    if (state.pinnedHover) {
      requestAnimationFrame(() => showTip(state.pinnedHover, true));
    } else if (currentTipNode) {
      requestAnimationFrame(() => showTip(currentTipNode, false));
    }
  }

  // ---- Input wiring ----
  graphGrid.addEventListener("pointermove", (e) => {
    if (state.drag) return;
    const onPort = !!e.target.closest("[data-port]");
    const cardEl = e.target.closest("[data-node]");
    const termEl = e.target.closest(".term[data-id]");

    const nextHover = cardEl
      ? { type: "node", name: cardEl.dataset.node }
      : termEl ? { type: "terminal", id: termEl.dataset.id } : null;

    const changedHover = JSON.stringify(state.hover) !== JSON.stringify(nextHover);
    if (changedHover) {
      state.hover = nextHover;
      applyFocus();
      renderDock();
    }

    if (onPort) {
      // Suppress playbook tooltip on .port drag handle
      if (state.pinnedHover) state.pinnedHover = null;
      hideTip();
      return;
    }

    if (cardEl) {
      const name = cardEl.dataset.node;
      const node = findNode(name);
      if (state.pinnedHover && state.pinnedHover !== name) {
        state.pinnedHover = null;
      }
      if (node && node.kind === "role") {
        scheduleTip(name);
      } else {
        scheduleCloseTip();
      }
    } else {
      scheduleCloseTip();
    }
  });

  graphGrid.addEventListener("mouseleave", () => {
    state.hover = null;
    applyFocus();
    renderDock();
    scheduleCloseTip();
  });

  document.addEventListener("pointerdown", (e) => {
    if (!state.selected || state.drag) return;
    if (inspPanel.contains(e.target)) return;
    if (e.target.closest && e.target.closest("[data-node], .mk-opt-seg, .mk-theme-btn, #resetPreviewBtn, #resetAllBtn")) return;
    selectNode(null);
  }, true);

  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && state.selected && !state.drag) {
      selectNode(null);
    }
  });

  document.querySelectorAll(".mk-opt-seg button").forEach((btn) => {
    btn.addEventListener("click", () => applyOption(btn.dataset.opt, true));
  });

  $("#themeToggle").addEventListener("click", () => {
    state.theme = state.theme === "dark" ? "light" : "dark";
    document.documentElement.setAttribute("data-theme", state.theme);
    $("#themeIcon").textContent = state.theme === "dark" ? "☾" : "☀";
    $("#themeLabel").textContent = state.theme === "dark" ? "다크" : "라이트";
    requestAnimationFrame(drawWires);
  });

  $("#callerBar").addEventListener("click", (e) => {
    const b = e.target.closest("button[data-caller]");
    if (!b) return;
    state.callerHarness = b.dataset.caller;
    $("#callerBar").querySelectorAll("button[data-caller]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.caller === state.callerHarness));
    });
    renderGraph();
    renderInspector();
    if (!pbTip.hidden && currentTipNode) {
      const node = findNode(currentTipNode);
      if (node) renderTipContent(node, currentTipNode === state.pinnedHover);
    }
  });

  resetPreviewBtn.addEventListener("click", () => applyOption(state.option, true));
  resetAllBtn.addEventListener("click", () => {
    state.nodes = initialNodes();
    applyOption(state.option, true);
  });

  window.addEventListener("resize", () => {
    drawWires();
    positionInspector();
    repositionPinnedOrActiveTip();
  });
  $("#gscroll").addEventListener("scroll", () => {
    positionInspector();
    repositionPinnedOrActiveTip();
  });

  if (typeof ResizeObserver === "function") {
    new ResizeObserver(() => {
      drawWires();
      repositionPinnedOrActiveTip();
    }).observe(graphGrid);
  }

  attachDrag();
  applyOption("a", true);
})();
