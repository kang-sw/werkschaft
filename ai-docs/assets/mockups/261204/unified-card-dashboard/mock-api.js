/* mock-api.js — Portable mock adapter layer for Unified Card Dashboard & Gallery Scroll
 * Mirrors Werkschaft dashboard API envelopes, WsGallery v:1 -> v:2 migration,
 * and cross-pane card/tab layout state without depending on same-origin storage.
 */
(function (global) {
  "use strict";

  var MEMORY_STORE = {};
  var STORAGE_KEY = "ws.dashboard.cards.mock-rid-261204";
  var SIMULATED_LATENCY_MS = 35;

  // Legacy ws.dashboard.cards.<rid> v:1 payload fixture (before unification)
  var LEGACY_V1_FIXTURE = {
    v: 1,
    convow: 520,
    bgalW: 480,
    layout: "split",
    ctab: "convo",
    gal: {
      v: 1,
      active: "p1",
      rev: 4,
      pages: [
        {
          id: "p1",
          root: {
            axis: "col",
            ratio: 0.56,
            a: { topic: "t-2091-layout" },
            b: { card: "c-term-bgal" }
          }
        },
        {
          id: "p2",
          root: { card: "c-web-preview" }
        }
      ]
    },
    cards: [
      { id: "c-term-bgal", kind: "terminal", title: "go test ./internal/wsdashboard/...", pinned: 2, folded: false },
      { id: "c-web-preview", kind: "web", title: "Preview · localhost:7070/s/lead", pinned: 3, folded: false }
    ],
    topics: {
      "t-2091-layout": { pinned: 1, at: 1733310000 }
    }
  };

  var INITIAL_CARDS = {
    "main-convo": {
      id: "main-convo",
      kind: "convo",
      title: "대화 창",
      subtitle: "Main Conversation · Page 0",
      systemPinned: true,
      closable: false,
      draggable: false
    },
    "c-files-1": {
      id: "c-files-1",
      kind: "files",
      title: "Files",
      subtitle: "agents-plugin-tool/internal/wsdashboard/assets",
      closable: true,
      draggable: true
    },
    "c-term-1": {
      id: "c-term-1",
      kind: "terminal",
      title: "Term #1",
      subtitle: "zsh · devenv (develop)",
      closable: true,
      draggable: true,
      lines: [
        "$ git status -sb",
        "## develop...origin/develop",
        " M agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css",
        " M agents-plugin-tool/internal/wsdashboard/assets/cards-gallery.js",
        "$ go test ./internal/wsdashboard/... -run TestGallery",
        "ok  \tws/internal/wsdashboard\t0.412s"
      ]
    },
    "c-web-1": {
      id: "c-web-1",
      kind: "web",
      title: "Web :7070",
      subtitle: "http://127.0.0.1:7070/s/261204-lead",
      closable: true,
      draggable: true
    },
    "c-term-bgal": {
      id: "c-term-bgal",
      kind: "terminal",
      title: "Term · test",
      subtitle: "go test ./internal/wsdashboard/...",
      closable: true,
      draggable: true,
      lines: [
        "$ go test -v ./internal/wsdashboard/... -run TestV1Migration",
        "=== RUN   TestV1Migration/preserves_bgal_pages_and_splits",
        "--- PASS: TestV1Migration/preserves_bgal_pages_and_splits (0.01s)",
        "PASS"
      ]
    },
    "c-web-preview": {
      id: "c-web-preview",
      kind: "web",
      title: "Mock Preview",
      subtitle: "ai-docs/assets/mockups/261204/unified-card-dashboard",
      closable: true,
      draggable: true
    },
    "t-2091-layout": {
      id: "t-2091-layout",
      kind: "topic",
      title: "Gallery & Drag Topology",
      subtitle: "261204-feat-unified-card-dashboard",
      state: "discussing",
      closable: false,
      draggable: true,
      summary: "Top horizontal strip [대화 창] | [user tabs] [+] with 2-pane cross-drag.",
      logs: [
        { who: "Lead", text: "Settled (2091)=a: top horizontal strip above #convo keeps text width clear of #rail." },
        { who: "Lead", text: "Settled (2093)=a: [대화 창] stays permanently anchored on the LEFT of the divider." }
      ],
      asks: [
        { id: "q-2091", label: "(2091)=a", text: "Top horizontal strip above #convo", settled: true },
        { id: "q-2092", label: "(2092)=a", text: "2-pane wide default + cross-pane drag", settled: true }
      ]
    },
    "t-wheel-scroll": {
      id: "t-wheel-scroll",
      kind: "topic",
      title: "Wheel Ergonomics (2094)",
      subtitle: "Convo scroll vs tab-bar wheel",
      state: "implementing",
      closable: false,
      draggable: true,
      summary: "Disable SNAP=320 wheel-tension flip in chat body; map wheel ↑/↓ on tab strip to step left/right.",
      logs: [
        { who: "Worker", text: "Removed gateWheelInput tension trap from #convo so long scroll-up never misfires." },
        { who: "Worker", text: "Bound RailWheel-style horizontal step on .conv-strip hover wheel." }
      ],
      asks: []
    },
    "t-v1-compat": {
      id: "t-v1-compat",
      kind: "topic",
      title: "v:1 Migration & Narrow Collapse",
      subtitle: "ws.dashboard.cards.<rid> T0",
      state: "confirm",
      closable: false,
      draggable: true,
      summary: "In-place migration preserves existing #bgal pages/splits while adding convoPane Page 0.",
      logs: [
        { who: "Review", text: "Verified T0 compatibility: old v:1 splits survive upgrade without data loss." }
      ],
      asks: []
    }
  };

  var INITIAL_MESSAGES = [
    {
      id: "m1",
      role: "user",
      author: "You",
      time: "20:54",
      text: "대화창에도 Pinned Gallery처럼 갤러리 스크롤/탭 통합을 넣고, 넓은 화면에서는 좌우 2패널 사이로 카드를 드래그해서 도킹할 수 있게 설계해보자."
    },
    {
      id: "m2",
      role: "lead",
      author: "Lead",
      time: "20:55",
      badge: "explore:small",
      text: "기존 `dashboard-layout.css`, `cards-gallery.js`, `dashboard-convo-scroll.js`를 확인했습니다.\n현재 `#convo`는 고정 그리드 영역이고 `#ctabs`는 단순 전환 버튼만 제공해 드래그/분할이 불가능합니다. 반면 `#bgal`은 `WsGallery` 트리(`{axis, ratio, a, b}`)와 `RailWheel` 모델을 이미 갖추고 있습니다.",
      tools: [
        { name: "read_file", args: "dashboard-layout.css, cards-gallery.js", ok: true, dur: "18ms" },
        { name: "explore", args: "WsGallery v:1 schema & gateWheelInput", ok: true, dur: "140ms" }
      ]
    },
    {
      id: "m3",
      role: "user",
      author: "You",
      time: "21:03",
      text: "시스템 패널 [대화 창]은 탭 바 왼쪽에 구분선과 함께 고정해줘. `[대화 창] | [사용자 탭...] [+]` 형태로! 그리고 대화창 본문 스크롤할 때는 휠 텐션으로 페이지가 휙 넘어가면 안 돼."
    },
    {
      id: "m4",
      role: "lead",
      author: "Lead",
      time: "21:05",
      badge: "mock-builder",
      text: "네, 5가지 핵심 결정을 모두 반영해 정리했습니다:\n1. **상단 가로 탭 스트립 (`2091=a`)**: `#convo` 상단에 `[대화 창] | [user tabs...] [ + ]` 스트립을 배치해 좌측 `#rail` 및 서브에이전트 뱃지와 겹치지 않도록 했습니다.\n2. **2-Pane 기본 구조 + 양방향 드래그 (`2092=a`)**: 좌측(Conversation Gallery) <-> 우측(Whiteboard / Pinned Gallery) 간 카드/탭 드래그 및 분할(좌/우/상/하/탭 도킹)을 지원합니다.\n3. **Page 0 영구 고정 (`2093=a`)**: `[대화 창]`은 닫기/해제 불가하며 `#composer`와 `#agisland`가 카드 셸 내부에 고정됩니다.\n4. **휠 분리 (`2094=a`)**: 본문 채팅 영역은 순수 세로 스크롤만 수행하고, 상단 탭 바 위에서 휠을 굴릴 때만 좌(`deltaY < 0`) / 우(`deltaY > 0`) 탭 전환이 동작합니다.\n5. **Narrow `< 1100px` & `v:1` 마이그레이션 (`2095=a`)**: 좁은 화면에서는 `[대화 창]`을 Home(Page 0)으로 하는 단일 컬럼 통합 스트립으로 접히며, 기존 `v:1` `#bgal` 페이지/분할을 손실 없이 보존합니다.",
      tools: [
        { name: "ws_tickets", args: "261204-feat-unified-card-dashboard", ok: true, dur: "12ms" }
      ]
    },
    {
      id: "m5",
      role: "user",
      author: "You",
      time: "21:14",
      text: "좋아! 이 내용대로 실제 대시보드 톤과 동일한 인터랙티브 목업으로 확인해보자. 채팅을 위아래로 길게 스크롤해도 탭이 절대 안 넘어가는지도 테스트할 수 있게 오래된 메시지도 좀 채워줘."
    },
    {
      id: "m6",
      role: "lead",
      author: "Lead",
      time: "21:16",
      text: "긴 대화 스크롤 테스트가 가능하도록 타임라인과 작업 로그를 채워두었습니다. 지금 채팅창 위아래 끝까지 휠을 강하게 굴려보셔도 **Page 0 (`대화 창`)에서 튕겨 나가지 않고 자연스럽게 스크롤**됩니다.\n반면 마우스를 상단 `[대화 창] | [Files] [Term #1] ...` 탭 바 위로 올려 휠을 위/아래로 굴리면 탭이 좌우로 스텝 이동합니다."
    }
  ];

  var INITIAL_FILES = [
    { path: "agents-plugin-tool/internal/wsdashboard/assets/", kind: "dir", depth: 0 },
    { path: "dashboard.tmpl", kind: "file", depth: 1, tag: "M", preview: "// Unified convo-gallery host shell\n<section id=\"convo-gallery\" class=\"conv-gal\">\n  <header class=\"conv-strip\">...</header>\n  <div class=\"conv-viewport\">...</div>\n</section>" },
    { path: "dashboard-layout.css", kind: "file", depth: 1, tag: "M", preview: ".dgrid.live {\n  grid-template-columns: minmax(340px, var(--convow)) 8px minmax(360px, 1fr);\n}" },
    { path: "dashboard-gallery.css", kind: "file", depth: 1, tag: " ", preview: ".gal-split.row { flex-direction: row; }\n.gal-split.col { flex-direction: column; }" },
    { path: "cards-gallery.js", kind: "file", depth: 1, tag: "M", preview: "function dockCardToPane(cardId, pane, zone) {\n  // Preserves main-convo pinned Page 0 invariant\n}" },
    { path: "dashboard-convo-scroll.js", kind: "file", depth: 1, tag: " ", preview: "// FOLLOW | READING | JUMPING scroll state machine\n// No SNAP=320 page-flip on main convo body" },
    { path: "gallery.js", kind: "file", depth: 1, tag: " ", preview: "export function migrateV1ToV2(v1Blob) { ... }" }
  ];

  var INITIAL_AGENTS = [
    { id: "ag-lead", label: "Lead", harness: "agy", state: "idle", role: "Coordinator" },
    { id: "ag-exp", label: "Explore", harness: "claude", state: "tool", role: "Layout Explorer", parent: "ag-lead" },
    { id: "ag-mock", label: "MockWriter", harness: "codex", state: "thinking", role: "UI Prototyper", parent: "ag-lead" }
  ];

  var listeners = [];
  var state = null;

  function deepClone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function safeStorageGet(key) {
    try {
      if (global.localStorage) {
        var raw = global.localStorage.getItem(key);
        return raw ? JSON.parse(raw) : null;
      }
    } catch (_) {
      // Opaque-origin sandboxed iframe forbids localStorage; fall back to RAM.
    }
    return MEMORY_STORE[key] || null;
  }

  function safeStorageSet(key, val) {
    MEMORY_STORE[key] = deepClone(val);
    try {
      if (global.localStorage) {
        global.localStorage.setItem(key, JSON.stringify(val));
      }
    } catch (_) {
      // Expected inside sandbox="allow-scripts" without allow-same-origin.
    }
  }

  // Pure v:1 -> v:2 non-destructive migration (T0 compatibility)
  function migrateV1ToV2(v1Blob) {
    var src = deepClone(v1Blob || LEGACY_V1_FIXTURE);
    var rightPages = (src.gal && Array.isArray(src.gal.pages)) ? deepClone(src.gal.pages) : [];
    return {
      v: 2,
      migratedFromV1: true,
      migratedAt: new Date().toISOString(),
      leftWidthPx: src.convow || 520,
      convoPane: {
        activeTabId: "main-convo",
        tabs: [
          { id: "main-convo", title: "대화 창", kind: "convo", systemPinned: true, root: { card: "main-convo" } },
          { id: "tab-files", title: "Files", kind: "files", systemPinned: false, root: { card: "c-files-1" } },
          { id: "tab-term-1", title: "Term #1", kind: "terminal", systemPinned: false, root: { card: "c-term-1" } },
          { id: "tab-web-1", title: "Web :7070", kind: "web", systemPinned: false, root: { card: "c-web-1" } }
        ]
      },
      rightPane: {
        activePageId: "board", // "board" (Page 0 of right gallery) | page.id | "sys:workpanel" | "sys:ticketmap" | "sys:git"
        pages: rightPages,
        boardOrder: ["t-wheel-scroll", "t-v1-compat"], // unpinned topics/cards in #bcol flow
        rev: (src.gal && src.gal.rev) ? src.gal.rev : 4
      },
      v1Snapshot: src
    };
  }

  function initState() {
    var saved = safeStorageGet(STORAGE_KEY);
    var layout = (saved && saved.v === 2 && saved.convoPane && saved.rightPane)
      ? saved
      : migrateV1ToV2(LEGACY_V1_FIXTURE);

    state = {
      session: {
        rid: "261204-lead",
        workspace: "devenv",
        branch: "develop",
        label: "Unified Card Dashboard",
        seq: 42
      },
      cards: deepClone(INITIAL_CARDS),
      messages: deepClone(INITIAL_MESSAGES),
      files: deepClone(INITIAL_FILES),
      agents: deepClone(INITIAL_AGENTS),
      layout: layout,
      simError: false
    };
    safeStorageSet(STORAGE_KEY, state.layout);
  }

  function notify(eventType, detail) {
    listeners.forEach(function (fn) {
      try { fn({ type: eventType, detail: detail, state: getSnapshot() }); } catch (_) {}
    });
  }

  function delay(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  function getSnapshot() {
    if (!state) initState();
    return {
      session: deepClone(state.session),
      cards: deepClone(state.cards),
      messages: deepClone(state.messages),
      files: deepClone(state.files),
      agents: deepClone(state.agents),
      layout: deepClone(state.layout),
      simError: state.simError
    };
  }

  // Split tree helpers matching WsGallery (gallery.js)
  function leavesOf(node, out) {
    out = out || [];
    if (!node) return out;
    if (node.axis && node.a && node.b) {
      leavesOf(node.a, out);
      leavesOf(node.b, out);
    } else if (node.card) {
      out.push(node.card);
    } else if (node.topic) {
      out.push(node.topic);
    }
    return out;
  }

  function makeLeaf(cardId) {
    var c = state.cards[cardId];
    return (c && c.kind === "topic") ? { topic: cardId } : { card: cardId };
  }

  function removeCardFromTree(node, cardId) {
    if (!node) return null;
    if (node.axis && node.a && node.b) {
      var a = removeCardFromTree(node.a, cardId);
      var b = removeCardFromTree(node.b, cardId);
      if (!a) return b;
      if (!b) return a;
      return { axis: node.axis, ratio: node.ratio, a: a, b: b };
    }
    var id = node.card || node.topic;
    return id === cardId ? null : node;
  }

  function splitTreeAt(node, targetCardId, zone, newCardId) {
    if (!node) return makeLeaf(newCardId);
    if (node.axis && node.a && node.b) {
      return {
        axis: node.axis,
        ratio: node.ratio,
        a: splitTreeAt(node.a, targetCardId, zone, newCardId),
        b: splitTreeAt(node.b, targetCardId, zone, newCardId)
      };
    }
    var id = node.card || node.topic;
    if (id !== targetCardId) return node;
    var axis = (zone === "left" || zone === "right") ? "row" : "col";
    var newLeaf = makeLeaf(newCardId);
    if (zone === "left" || zone === "top") {
      return { axis: axis, ratio: 0.5, a: newLeaf, b: node };
    }
    return { axis: axis, ratio: 0.5, a: node, b: newLeaf };
  }

  function swapInTree(node, idA, idB) {
    if (!node) return null;
    if (node.axis && node.a && node.b) {
      return {
        axis: node.axis,
        ratio: node.ratio,
        a: swapInTree(node.a, idA, idB),
        b: swapInTree(node.b, idA, idB)
      };
    }
    var id = node.card || node.topic;
    if (id === idA) return makeLeaf(idB);
    if (id === idB) return makeLeaf(idA);
    return node;
  }

  function removeCardEverywhere(cardId) {
    var l = state.layout;
    // Remove from convoPane tabs (except main-convo)
    var nextTabs = [];
    l.convoPane.tabs.forEach(function (tab) {
      if (tab.systemPinned) {
        nextTabs.push(tab);
        return;
      }
      var nextRoot = removeCardFromTree(tab.root, cardId);
      if (nextRoot) {
        tab.root = nextRoot;
        var ids = leavesOf(nextRoot);
        if (ids.length === 1 && state.cards[ids[0]]) {
          tab.title = state.cards[ids[0]].title;
          tab.kind = state.cards[ids[0]].kind;
        }
        nextTabs.push(tab);
      }
    });
    l.convoPane.tabs = nextTabs;
    if (!l.convoPane.tabs.some(function (t) { return t.id === l.convoPane.activeTabId; })) {
      l.convoPane.activeTabId = "main-convo";
    }

    // Remove from rightPane pages
    var nextPages = [];
    l.rightPane.pages.forEach(function (pg) {
      var nextRoot = removeCardFromTree(pg.root, cardId);
      if (nextRoot) {
        pg.root = nextRoot;
        nextPages.push(pg);
      }
    });
    l.rightPane.pages = nextPages;
    if (l.rightPane.activePageId !== "board" &&
        l.rightPane.activePageId.indexOf("sys:") !== 0 &&
        !l.rightPane.pages.some(function (p) { return p.id === l.rightPane.activePageId; })) {
      l.rightPane.activePageId = "board";
    }

    // Remove from boardOrder
    l.rightPane.boardOrder = l.rightPane.boardOrder.filter(function (id) { return id !== cardId; });
  }

  // Public API Adapter
  var WsMockApi = {
    LEGACY_V1_FIXTURE: deepClone(LEGACY_V1_FIXTURE),

    subscribe: function (fn) {
      listeners.push(fn);
      return function () {
        listeners = listeners.filter(function (f) { return f !== fn; });
      };
    },

    setSimulatedError: function (flag) {
      if (!state) initState();
      state.simError = !!flag;
      notify("config", { simError: state.simError });
    },

    fetchBootstrap: async function () {
      if (!state) initState();
      await delay(SIMULATED_LATENCY_MS);
      if (state.simError) {
        return { ok: false, status: 503, error: "Simulated API 503: dashboard store temporarily unavailable" };
      }
      return { ok: true, status: 200, data: getSnapshot() };
    },

    getSnapshot: getSnapshot,

    saveLayoutWidth: function (widthPx) {
      if (!state) initState();
      state.layout.leftWidthPx = Math.max(320, Math.min(820, Math.round(widthPx)));
      safeStorageSet(STORAGE_KEY, state.layout);
    },

    setActiveConvoTab: function (tabId) {
      if (!state) initState();
      var exists = state.layout.convoPane.tabs.some(function (t) { return t.id === tabId; });
      if (!exists) return { ok: false, error: "Tab not found: " + tabId };
      state.layout.convoPane.activeTabId = tabId;
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { activeTabId: tabId });
      return { ok: true, data: deepClone(state.layout) };
    },

    stepConvoTab: function (dir) {
      if (!state) initState();
      var tabs = state.layout.convoPane.tabs;
      var idx = tabs.findIndex(function (t) { return t.id === state.layout.convoPane.activeTabId; });
      if (idx < 0) idx = 0;
      var nextIdx = Math.max(0, Math.min(tabs.length - 1, idx + (dir > 0 ? 1 : -1)));
      if (nextIdx === idx) return { ok: true, moved: false, activeTabId: tabs[idx].id };
      state.layout.convoPane.activeTabId = tabs[nextIdx].id;
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { activeTabId: tabs[nextIdx].id });
      return { ok: true, moved: true, activeTabId: tabs[nextIdx].id };
    },

    setActiveRightPage: function (pageId) {
      if (!state) initState();
      state.layout.rightPane.activePageId = pageId;
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { activePageId: pageId });
      return { ok: true, data: deepClone(state.layout) };
    },

    reorderConvoTab: async function (dragTabId, targetIndex) {
      if (!state) initState();
      await delay(15);
      var tabs = state.layout.convoPane.tabs;
      var fromIdx = tabs.findIndex(function (t) { return t.id === dragTabId; });
      if (fromIdx <= 0) {
        return { ok: false, code: "PINNED_INVARIANT", error: "[대화 창]은 Page 0에 영구 고정되어 이동할 수 없습니다." };
      }
      var clampedIdx = Math.max(1, Math.min(tabs.length - 1, targetIndex));
      var item = tabs.splice(fromIdx, 1)[0];
      tabs.splice(clampedIdx, 0, item);
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { reordered: dragTabId });
      return { ok: true, data: deepClone(state.layout) };
    },

    // Cross-pane card/tab dock & split
    dockCard: async function (opts) {
      if (!state) initState();
      await delay(20);
      if (state.simError) {
        return { ok: false, status: 500, error: "Simulated persist error during dockCard" };
      }
      var cardId = opts.cardId;
      var targetPane = opts.targetPane; // "left" | "right"
      var mode = opts.mode; // "new-tab" | "split-tab" | "board" | "new-page" | "split-page"
      var targetCardId = opts.targetCardId || null;
      var targetTabId = opts.targetTabId || null;
      var targetPageId = opts.targetPageId || null;
      var zone = opts.zone || "right";

      if (cardId === "main-convo") {
        return { ok: false, code: "PINNED_INVARIANT", error: "Main Conversation [대화 창] cannot be moved or unpinned from Page 0." };
      }
      var card = state.cards[cardId];
      if (!card) {
        return { ok: false, error: "Unknown card: " + cardId };
      }

      // If swapping two docked cards in same tree, handle swap cleanly
      if (zone === "center" && targetCardId && targetCardId !== cardId && targetCardId !== "main-convo") {
        var inLeft = state.layout.convoPane.tabs.find(function (t) { return leavesOf(t.root).indexOf(targetCardId) >= 0; });
        var dragInLeft = state.layout.convoPane.tabs.find(function (t) { return leavesOf(t.root).indexOf(cardId) >= 0; });
        if (inLeft && inLeft === dragInLeft) {
          inLeft.root = swapInTree(inLeft.root, cardId, targetCardId);
          safeStorageSet(STORAGE_KEY, state.layout);
          notify("layout", { swapped: [cardId, targetCardId] });
          return { ok: true, data: deepClone(state.layout) };
        }
        var inRight = state.layout.rightPane.pages.find(function (p) { return leavesOf(p.root).indexOf(targetCardId) >= 0; });
        var dragInRight = state.layout.rightPane.pages.find(function (p) { return leavesOf(p.root).indexOf(cardId) >= 0; });
        if (inRight && inRight === dragInRight) {
          inRight.root = swapInTree(inRight.root, cardId, targetCardId);
          safeStorageSet(STORAGE_KEY, state.layout);
          notify("layout", { swapped: [cardId, targetCardId] });
          return { ok: true, data: deepClone(state.layout) };
        }
      }

      removeCardEverywhere(cardId);

      if (targetPane === "left") {
        if (mode === "split-tab" && targetTabId && targetTabId !== "main-convo" && targetCardId) {
          var tab = state.layout.convoPane.tabs.find(function (t) { return t.id === targetTabId; });
          if (tab && !tab.systemPinned) {
            tab.root = splitTreeAt(tab.root, targetCardId, zone === "center" ? "right" : zone, cardId);
            var leafNames = leavesOf(tab.root).map(function (id) { return state.cards[id] ? state.cards[id].title : id; });
            tab.title = leafNames.join(" + ");
            state.layout.convoPane.activeTabId = tab.id;
            safeStorageSet(STORAGE_KEY, state.layout);
            notify("layout", { docked: cardId, pane: "left", mode: "split" });
            return { ok: true, data: deepClone(state.layout) };
          }
        }
        // Dock as a new tab in Left Conversation Gallery strip (never replacing Page 0!)
        var newTabId = "tab-" + cardId + "-" + (++state.layout.rightPane.rev);
        var insertAt = typeof opts.tabIndex === "number"
          ? Math.max(1, Math.min(state.layout.convoPane.tabs.length, opts.tabIndex))
          : state.layout.convoPane.tabs.length;
        state.layout.convoPane.tabs.splice(insertAt, 0, {
          id: newTabId,
          title: card.title,
          kind: card.kind,
          systemPinned: false,
          root: makeLeaf(cardId)
        });
        state.layout.convoPane.activeTabId = newTabId;
        safeStorageSet(STORAGE_KEY, state.layout);
        notify("layout", { docked: cardId, pane: "left", mode: "tab" });
        return { ok: true, data: deepClone(state.layout) };
      }

      // Target Right Pane: Whiteboard (#bcol) or Pinned Gallery (#bgal)
      if (mode === "board") {
        state.layout.rightPane.boardOrder.unshift(cardId);
        state.layout.rightPane.activePageId = "board";
      } else if (mode === "split-page" && targetPageId && targetCardId) {
        var pg = state.layout.rightPane.pages.find(function (p) { return p.id === targetPageId; });
        if (pg) {
          pg.root = splitTreeAt(pg.root, targetCardId, zone === "center" ? "right" : zone, cardId);
          state.layout.rightPane.activePageId = pg.id;
        }
      } else if (mode === "append-page" && targetPageId) {
        var apg = state.layout.rightPane.pages.find(function (p) { return p.id === targetPageId; });
        if (apg) {
          var firstLeaf = leavesOf(apg.root)[0];
          apg.root = splitTreeAt(apg.root, firstLeaf, "bottom", cardId);
          state.layout.rightPane.activePageId = apg.id;
        }
      } else {
        var newPageId = "p" + (++state.layout.rightPane.rev);
        state.layout.rightPane.pages.push({
          id: newPageId,
          root: makeLeaf(cardId)
        });
        state.layout.rightPane.activePageId = newPageId;
      }

      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { docked: cardId, pane: "right", mode: mode });
      return { ok: true, data: deepClone(state.layout) };
    },

    createCardTab: async function (kind, pane) {
      if (!state) initState();
      await delay(25);
      var count = Object.keys(state.cards).length + 1;
      var id = "c-" + kind + "-" + count;
      var metaMap = {
        terminal: { title: "Term #" + count, subtitle: "zsh · devenv (develop)", lines: ["$ pwd", "/Users/kang-sw/devenv", "$ _"] },
        files: { title: "Files #" + count, subtitle: "ai-docs/assets/mockups/261204" },
        web: { title: "Web #" + count, subtitle: "http://127.0.0.1:7070/mock/" + count },
        memo: { title: "Note #" + count, subtitle: "Session scratchpad" }
      };
      var m = metaMap[kind] || metaMap.terminal;
      state.cards[id] = {
        id: id,
        kind: kind,
        title: m.title,
        subtitle: m.subtitle,
        lines: m.lines,
        closable: true,
        draggable: true
      };
      return this.dockCard({
        cardId: id,
        targetPane: pane || "left",
        mode: pane === "right" ? "new-page" : "new-tab"
      });
    },

    closeCardTab: async function (tabId) {
      if (!state) initState();
      await delay(15);
      var tab = state.layout.convoPane.tabs.find(function (t) { return t.id === tabId; });
      if (!tab) return { ok: false, error: "Tab not found" };
      if (tab.systemPinned || tab.id === "main-convo") {
        return { ok: false, code: "PINNED_INVARIANT", error: "Main Conversation [대화 창] is permanently pinned and cannot be closed." };
      }
      state.layout.convoPane.tabs = state.layout.convoPane.tabs.filter(function (t) { return t.id !== tabId; });
      if (state.layout.convoPane.activeTabId === tabId) {
        state.layout.convoPane.activeTabId = "main-convo";
      }
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { closedTab: tabId });
      return { ok: true, data: deepClone(state.layout) };
    },

    clearUserTabs: async function () {
      if (!state) initState();
      await delay(15);
      state.layout.convoPane.tabs = state.layout.convoPane.tabs.filter(function (t) { return t.systemPinned; });
      state.layout.convoPane.activeTabId = "main-convo";
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("layout", { clearedUserTabs: true });
      return { ok: true, data: deepClone(state.layout) };
    },

    resetToV1MigratedLayout: async function () {
      if (!state) initState();
      await delay(30);
      state.cards = deepClone(INITIAL_CARDS);
      state.layout = migrateV1ToV2(LEGACY_V1_FIXTURE);
      safeStorageSet(STORAGE_KEY, state.layout);
      notify("reset", { v1Migrated: true });
      return { ok: true, data: deepClone(state.layout) };
    },

    sendMessage: async function (text) {
      if (!state) initState();
      var trimmed = String(text || "").trim();
      if (!trimmed) return { ok: false, error: "Empty message" };
      if (state.simError) {
        return { ok: false, status: 500, error: "Simulated send failure (SSE disconnected)" };
      }
      var now = new Date();
      var hh = String(now.getHours()).padStart(2, "0");
      var mm = String(now.getMinutes()).padStart(2, "0");
      var userMsg = {
        id: "m-" + Date.now(),
        role: "user",
        author: "You",
        time: hh + ":" + mm,
        text: trimmed
      };
      state.messages.push(userMsg);
      state.agents[0].state = "thinking";
      notify("message", { message: userMsg, streaming: true });

      setTimeout(function () {
        state.agents[0].state = "idle";
        var reply = {
          id: "m-" + Date.now() + "-r",
          role: "lead",
          author: "Lead",
          time: hh + ":" + mm,
          text: "메시지를 수신했습니다: `" + trimmed + "`\n상단 `[대화 창]` 고정 카드 셸 내부에서 `#composer`와 `#agisland`가 함께 유지되며, 긴 스크롤에도 페이지 전환이 오동작하지 않습니다."
        };
        state.messages.push(reply);
        notify("message", { message: reply, streaming: false });
      }, 650);

      return { ok: true, data: userMsg };
    },

    runTerminalCommand: async function (cardId, cmd) {
      if (!state) initState();
      var card = state.cards[cardId];
      if (!card || card.kind !== "terminal") return { ok: false, error: "Terminal card not found" };
      var c = String(cmd || "").trim();
      if (!c) return { ok: true, lines: card.lines || [] };
      card.lines = card.lines || [];
      card.lines.push("$ " + c);
      if (c === "help") {
        card.lines.push("Available mock commands: help, git status, ls, date, clear");
      } else if (c === "git status") {
        card.lines.push("On branch develop · clean working tree");
      } else if (c === "ls") {
        card.lines.push("index.html  styles.css  mock-api.js  app.js");
      } else if (c === "date") {
        card.lines.push(new Date().toString());
      } else if (c === "clear") {
        card.lines = [];
      } else {
        card.lines.push("mock-zsh: executed '" + c + "' (exit 0)");
      }
      notify("terminal", { cardId: cardId });
      return { ok: true, lines: deepClone(card.lines) };
    },

    leavesOf: leavesOf
  };

  initState();
  global.WsMockApi = WsMockApi;
})(window);
