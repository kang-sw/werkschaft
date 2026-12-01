/* <ws:wref> Unified Reference Chip Variants Mockup
   Interactive switcher (A/B/C/Compare), Dark/Light toggle, hover/click preview popover, jump toast. */

(function () {
  "use strict";

  var STYLE_META = {
    tonal: {
      code: "A",
      name: "A. 토널 필 (Tonal Pill)",
      shortDesc: "무테두리 소프트 토널 채움 + 타입 아이콘",
      detail: "무테두리 소프트 토널 배경(--wb-muted 기반 15% 틴트)과 컴팩트 타입 글리프(?, 패널, 토픽 태그, 시계)를 결합하고 호버 시 가볍게 떠오릅니다."
    },
    hairline: {
      code: "B",
      name: "B. 미니멀 헤어라인 (Subtle Hairline)",
      shortDesc: "1px 절제된 외곽선 + 투명 틴트",
      detail: "투명 틴트 위에 1px 절제된 color-mix 외곽선과 선명한 모노스페이스 ID 토큰((1907), p3, e8311)을 배치해 밀도 높은 UI에서도 깔끔합니다."
    },
    accent: {
      code: "C",
      name: "C. 인라인 액센트 토큰 (Inline Accent Token)",
      shortDesc: "좌측 액센트 바 + 미세 밑줄로 문단 호흡 유지",
      detail: "배경 채움을 7%로 최소화하고 좌측 2.5px 타입 액센트 바와 얇은 하단 틴트를 두어 긴 한국어 문단과 표 안에서 가독성을 유지합니다."
    }
  };

  var TARGETS = {
    "q:1907": {
      kind: "q",
      kindLabel: "질문",
      rawAttr: 'q="1907"',
      label: "(1907)",
      title: "통합 <ws:wref> 칩 스타일 및 레거시 {{id}} 비활성화 정책",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "열림 · 정책",
      statusTone: "is-open",
      closed: false,
      missing: false,
      excerpt: "화이트보드 로그, 패널 마크다운, 리드 대화 말풍선, 업데이트 카드가 모두 단일 .wbref 칩 렌더러를 공유할지 결정합니다.",
      jumpCtx: "ctx-1"
    },
    "q:1908": {
      kind: "q",
      kindLabel: "질문",
      rawAttr: 'q="1908"',
      label: "(1908)",
      title: "존재하지 않거나 삭제된 참조 대상 폴백 표시 방식",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "합의됨",
      statusTone: "is-ok",
      closed: false,
      missing: false,
      excerpt: "대상이 없는 경우 깨진 링크 대신 비클릭 뮤트 칩으로 렌더링해 본문 맥락을 해치지 않도록 합니다.",
      jumpCtx: "ctx-5"
    },
    "q:1909": {
      kind: "q",
      kindLabel: "질문",
      rawAttr: 'q="1909"',
      label: "(1909)",
      title: "인접 연속 참조 칩 간 간격 및 줄바꿈 기준",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "합의됨",
      statusTone: "is-ok",
      closed: false,
      missing: false,
      excerpt: "연속된 칩이 나열될 때 4px 갭과 베이스라인 정렬을 유지해 한국어 조사와 자연스럽게 어울리게 합니다.",
      jumpCtx: "ctx-5"
    },
    "q:123": {
      kind: "q",
      kindLabel: "질문",
      rawAttr: 'q="123"',
      label: "(123)",
      title: "초기 화이트보드 항목 ID 자동 링크 규약 (구문 전환 샘플)",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "종료됨",
      statusTone: "",
      closed: true,
      missing: false,
      excerpt: "기존 {{123}} 문법은 더 이상 파싱하지 않고 리터럴 일반 텍스트로 보존합니다. 활성 링크는 <ws:wref q=\"123\"/>만 사용합니다.",
      jumpCtx: "ctx-2"
    },
    "p:p3": {
      kind: "p",
      kindLabel: "패널",
      rawAttr: 'p="p3"',
      label: "p3",
      title: "렌더러별 <ws:wref> 지원 매트릭스 및 폴백 규칙",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "활성 패널",
      statusTone: "is-ok",
      closed: false,
      missing: false,
      excerpt: "화이트보드 로그, 마크다운 패널, 일반 채팅 말풍선, wbupdate 카드에서의 DOM 구조와 접근성 속성을 정리한 표입니다.",
      jumpCtx: "ctx-2"
    },
    "p:p7": {
      kind: "p",
      kindLabel: "패널",
      rawAttr: 'p="p7"',
      label: "p7",
      title: "하위 호환성 점검 — T0 파서 무중단 전환",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "활성 패널",
      statusTone: "is-ok",
      closed: false,
      missing: false,
      excerpt: "미지원 구버전 클라이언트에서는 알 수 없는 속성을 무시하고 라벨 텍스트만 안전하게 표시합니다.",
      jumpCtx: "ctx-4"
    },
    "topic:rail-hover-card-rework": {
      kind: "topic",
      kindLabel: "토픽",
      rawAttr: 'topic="rail-hover-card-rework"',
      label: "세션 레일 호버 카드 리워크",
      title: "세션 레일 호버 카드 리워크 (4-섹션 브리핑)",
      topicKey: "rail-hover-card-rework",
      topicTitle: "261201 · 종료된 토픽",
      status: "종료됨",
      statusTone: "",
      closed: true,
      missing: false,
      excerpt: "세션 레일 호버 카드의 무테두리 토널 구조와 마지막 교환 요약 레이아웃을 확정한 완료 토픽입니다.",
      jumpCtx: "ctx-3"
    },
    "topic:agent-panel-ux-rework": {
      kind: "topic",
      kindLabel: "토픽",
      rawAttr: 'topic="agent-panel-ux-rework"',
      label: "에이전트 패널 UX 리워크",
      title: "확장 에이전트 패널(#agpop) UX 리워크",
      topicKey: "agent-panel-ux-rework",
      topicTitle: "261201 · 활성 토픽",
      status: "진행 중",
      statusTone: "is-open",
      closed: false,
      missing: false,
      excerpt: "에이전트 패널 내 서브에이전트 상태 카드와 빠른 전환 인터랙션을 개선하는 목업 토픽입니다.",
      jumpCtx: "ctx-2"
    },
    "topic:wb-wref-syntax-unification": {
      kind: "topic",
      kindLabel: "토픽",
      rawAttr: 'topic="wb-wref-syntax-unification"',
      label: "<ws:wref> 참조 문법 통합",
      title: "<ws:wref> 화이트보드/채팅 통합 참조 문법 설계",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "현재 토픽",
      status: "활성",
      statusTone: "is-open",
      closed: false,
      missing: false,
      excerpt: "q, p, topic, e 4종 참조를 통합 XML 태그로 일원화하고 3종 칩 스타일을 비교합니다.",
      jumpCtx: "ctx-1"
    },
    "e:e8311": {
      kind: "e",
      kindLabel: "로그",
      rawAttr: 'e="e8311"',
      label: "e8311",
      title: "리드 로그 · 파서 통합 및 Sanitizer allowlist 검증 완료",
      topicKey: "wb-wref-syntax-unification",
      topicTitle: "<ws:wref> 참조 문법 통합",
      status: "12:18 기록",
      statusTone: "",
      closed: false,
      missing: false,
      excerpt: "대화/화이트보드 마크다운 렌더러 양쪽에 data-wb-nav 속성 전달과 <a> 중첩 방지 가드를 적용했습니다.",
      jumpCtx: "ctx-1"
    },
    "q:9999": {
      kind: "q",
      kindLabel: "질문",
      rawAttr: 'q="9999"',
      label: "(9999)",
      title: "참조 대상을 찾을 수 없음",
      topicKey: "unknown",
      topicTitle: "미존재 또는 삭제된 항목",
      status: "대상 없음",
      statusTone: "",
      closed: false,
      missing: true,
      excerpt: "화이트보드 저장소에서 q=\"9999\" 대상을 찾지 못했습니다. 깨진 링크 대신 비클릭 뮤트 칩으로 표시됩니다.",
      jumpCtx: ""
    },
    "topic:deleted-topic": {
      kind: "topic",
      kindLabel: "토픽",
      rawAttr: 'topic="deleted-topic"',
      label: "deleted-topic",
      title: "보관 해제되었거나 없는 토픽",
      topicKey: "deleted-topic",
      topicTitle: "미존재 토픽",
      status: "대상 없음",
      statusTone: "",
      closed: false,
      missing: true,
      excerpt: "해당 토픽 슬러그가 존재하지 않아 이동 동작이 비활성화된 안전 폴백 상태입니다.",
      jumpCtx: ""
    }
  };

  var state = {
    style: "tonal", // "tonal" | "hairline" | "accent" | "compare"
    theme: "dark",  // "dark" | "light"
    pickedOpt: "a",
    activeChipEl: null,
    hideTimer: null,
    toastTimer: null
  };

  function esc(str) {
    return String(str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function iconIdFor(target) {
    if (target.missing) return "i-wref-missing";
    if (target.closed && target.kind === "topic") return "i-wref-closed";
    if (target.kind === "q") return "i-wref-q";
    if (target.kind === "p") return "i-wref-p";
    if (target.kind === "topic") return "i-wref-topic";
    return "i-wref-e";
  }

  function renderChip(key, opts) {
    opts = opts || {};
    var target = TARGETS[key];
    if (!target) {
      return '<span class="wbref" data-missing="true">' + esc(key) + "</span>";
    }
    var label = opts.customLabel || target.label;
    var classes = ["wbref"];
    if (opts.customLabel) classes.push("is-paired");
    if (opts.focusDemo) classes.push("is-focus-demo");

    var attrs = [
      'class="' + classes.join(" ") + '"',
      'data-ref-key="' + esc(key) + '"',
      'data-kind="' + esc(target.kind) + '"'
    ];

    if (target.closed) attrs.push('data-closed="true"');
    if (target.missing) {
      attrs.push('data-missing="true"');
      attrs.push('aria-disabled="true"');
    } else {
      attrs.push('role="link"');
      attrs.push('tabindex="0"');
    }

    var closedBadge = "";
    if (target.closed && !opts.hideClosedTag && target.kind === "topic") {
      closedBadge = '<span class="wbref-closed-tag">종료</span>';
    }

    var iconSvg =
      '<span class="wbref-ico" aria-hidden="true"><svg><use href="#' +
      iconIdFor(target) +
      '"/></svg></span>';

    return (
      "<span " +
      attrs.join(" ") +
      ">" +
      iconSvg +
      '<span class="wbref-lbl">' +
      esc(label) +
      "</span>" +
      closedBadge +
      "</span>"
    );
  }

  /* ===== 5 Authentic Werkschaft Context Builders ===== */

  function buildContext1() {
    return [
      '<article class="wb-topic-card">',
      '  <div class="tbar">',
      '    <span class="tname">&lt;ws:wref&gt; 통합 참조 문법 정리</span>',
      '    <span class="tkey">wb-wref-syntax-unification</span>',
      '    <span class="wb-state-pill">질문 대기 1</span>',
      '  </div>',
      '  <div class="tbody">',
      '    <div class="card policy">',
      '      <div class="cbar">',
      '        <div class="head">',
      '          <span class="id">(1912)</span>',
      '          <span class="cls">Policy</span>',
      '          <span class="title">' +
        renderChip("q:1907") +
        " 기준 및 " +
        renderChip("p:p3") +
        " 렌더러 표를 모든 채팅·보드 표면에서 단일 칩으로 통일할까요?</span>",
      '        </div>',
      '      </div>',
      '      <div class="cbody">',
      '        <p class="ctx">기존 ' +
        renderChip("topic:rail-hover-card-rework") +
        " 작업에서 쓰던 다형 문법을 걷어내고, " +
        renderChip("e:e8311") +
        " 에서 검증된 단일 <code>.wbref</code> 규약으로 묶습니다.</p>",
      '      </div>',
      '    </div>',
      '    <div class="topic-stream">',
      '      <div class="mhead"><span>최근 활동 로그 · Topic Stream</span><span>4건</span></div>',
      '      <div class="entry-line">',
      '        <span class="evi lead" title="Lead">L</span>',
      '        <span class="entry-at">12:14</span>',
      '        <span class="entry-text">' +
        renderChip("q:1907") +
        " 설계 초안을 " +
        renderChip("p:p3") +
        " 에 정리했고, 후속 시각 검증은 " +
        renderChip("topic:rail-hover-card-rework") +
        " 패턴과 동일하게 맞췄습니다.</span>",
      '      </div>',
      '      <div class="entry-line">',
      '        <span class="evi wb-evi-panel" title="Panel">P</span>',
      '        <span class="entry-at">12:18</span>',
      '        <span class="entry-text">새니타이저 가드 적용 완료 — 상세 기록 ' +
        renderChip("e:e8311") +
        " 및 " +
        renderChip("q:1908") +
        " 폴백 규칙 포함.</span>",
      '      </div>',
      '      <div class="entry-line">',
      '        <span class="evi owner" title="Owner">O</span>',
      '        <span class="entry-at">12:24</span>',
      '        <span class="entry-text">' +
        renderChip("e:e8311") +
        " 기준으로 다크/라이트 양쪽에서 " +
        renderChip("p:p3") +
        " 내 인라인 칩 밀도 비교 시안을 먼저 확인하고 싶습니다.</span>",
      '      </div>',
      '    </div>',
      '  </div>',
      '</article>'
    ].join("\n");
  }

  function buildContext2() {
    var optA = state.pickedOpt === "a" ? ' aria-pressed="true"' : ' aria-pressed="false"';
    var optB = state.pickedOpt === "b" ? ' aria-pressed="true"' : ' aria-pressed="false"';
    return [
      '<article class="wb-panel-card">',
      '  <div class="wb-panel-head">',
      '    <svg class="i" aria-hidden="true"><use href="#i-board"/></svg>',
      '    <span>렌더러 통합 명세 및 선택지</span>',
      '    <span class="wb-panel-pid">p3</span>',
      '  </div>',
      '  <div class="wb-panel-body">',
      '    <div class="md">',
      '      <p>셀프 클로징 참조 ' +
        renderChip("q:1907") +
        ", " +
        renderChip("p:p3") +
        ", " +
        renderChip("e:e8311") +
        " 는 대상의 기본 표기를 렌더링하며, 페어링 태그 <code>&lt;ws:wref topic=\"agent-panel-ux-rework\"&gt;에이전트 패널 목업&lt;/ws:wref&gt;</code> 는 " +
        renderChip("topic:agent-panel-ux-rework", { customLabel: "에이전트 패널 목업" }) +
        " 처럼 자연스러운 한국어 라벨을 유지합니다.</p>",
      '      <blockquote class="wb-callout">',
      '        <span class="wb-callout-label">문법 전환 안내</span>' +
        '기존 축약 문법 <span class="wb-legacy-literal">{{123}}</span> 은 이제 파싱되지 않고 리터럴 일반 텍스트 <code>{{123}}</code> 로 그대로 남습니다. 링크가 필요하면 반드시 ' +
        renderChip("q:123") +
        " (<code>&lt;ws:wref q=\"123\"/&gt;</code>) 를 사용하세요.",
      '      </blockquote>',
      '      <table class="wb-raw-table">',
      '        <thead><tr><th>렌더러 표면</th><th>대표 참조</th><th>동작 방식</th></tr></thead>',
      '        <tbody>',
      '          <tr><td>질문 제목 · 본문</td><td>' + renderChip("q:1907") + " · " + renderChip("q:1908") + "</td><td>호버 프리뷰 + 클릭 이동</td></tr>",
      '          <tr><td>패널 마크다운 · 표</td><td>' + renderChip("p:p3") + " · " + renderChip("topic:agent-panel-ux-rework", { customLabel: "에이전트 패널 목업" }) + "</td><td>커스텀 라벨 및 말줄임 지원</td></tr>",
      '          <tr><td>레거시 구문 보존</td><td><span class="wb-legacy-literal">{{123}}</span></td><td>칩 변환 없이 일반 텍스트 유지</td></tr>',
      '        </tbody>',
      '      </table>',
      '    </div>',
      '    <div class="opts">',
      '      <button type="button" class="opt" data-opt="a"' + optA + '>',
      '        <span class="k">a</span>',
      '        <span>' + renderChip("q:1907") + " 정책대로 A/B/C 중 한 톤을 채택해 " + renderChip("p:p3") + " 에 즉시 반영</span>",
      '      </button>',
      '      <button type="button" class="opt" data-opt="b"' + optB + '>',
      '        <span class="k">b</span>',
      '        <span>' + renderChip("topic:agent-panel-ux-rework", { customLabel: "에이전트 패널 목업" }) + " 와 채팅 말풍선만 먼저 적용하고 " + renderChip("e:e8311") + " 로그 표기는 추후 검토</span>",
      '      </button>',
      '    </div>',
      '    <div class="rec-line"><b>추천 근거</b>' +
        renderChip("e:e8311") +
        " 기준 단일 <code>.wbref</code> 파서를 사용하면 화이트보드와 채팅 간 스타일 괴리가 없어지고, <span class=\"wb-legacy-literal\">{{123}}</span> 오탐 문제도 사라집니다.</div>",
      '  </div>',
      '</article>'
    ].join("\n");
  }

  function buildContext3() {
    return [
      '<div class="conv-stream">',
      '  <div class="msg user">',
      '    <div class="mh"><b>나</b><time>12:28</time></div>',
      '    <div class="bub">리드, 방금 정리한 &lt;ws:wref&gt; 파서 규칙이랑 관련 패널 링크 한 번에 요약해 줘.</div>',
      '  </div>',
      '  <div class="msg fromlead">',
      '    <div class="mh">',
      '      <span class="row-avatar" aria-hidden="true"><svg class="i"><use href="#i-bot"/></svg></span>',
      '      <b>Lead</b>',
      '      <time>12:29</time>',
      '    </div>',
      '    <div class="bub md">',
      '      <p>네, 현재 ' +
        renderChip("q:1907") +
        " 과 " +
        renderChip("q:1908") +
        " 을 기준으로 통합 렌더러 스펙을 확정했습니다. 상세 지원 표는 " +
        renderChip("p:p3") +
        " 에서 바로 확인하실 수 있고, 구현 검증 내역은 " +
        renderChip("e:e8311") +
        " 로그에 남겼습니다.</p>",
      '      <ul>',
      '        <li>기존에 완료된 ' +
        renderChip("topic:rail-hover-card-rework") +
        " 토픽의 토널 색감을 그대로 이어받았습니다.</li>",
      '        <li>진행 중인 ' +
        renderChip("topic:agent-panel-ux-rework", { customLabel: "에이전트 패널 목업" }) +
        " 및 " +
        renderChip("q:1909") +
        " 의 인접 칩 간격 기준도 함께 반영했습니다.</li>",
      '      </ul>',
      '      <p>각 칩에 마우스를 올리거나 클릭하면 화이트보드 대상 미리보기 팝오버가 열립니다.</p>',
      '    </div>',
      '  </div>',
      '</div>'
    ].join("\n");
  }

  function buildContext4() {
    return [
      '<article class="wbupdate">',
      '  <div class="wbupdate-head"><b>화이트보드 업데이트</b><span>방금 전</span><time>12:30</time></div>',
      '  <section class="wbupdate-topic">',
      '    <div class="wbupdate-bar">',
      '      <b>&lt;ws:wref&gt; 참조 문법 통합</b>',
      '      <span class="wbupdate-key">wb-wref-syntax-unification</span>',
      '      <a href="#ctx-1" class="wbupdate-jump">토픽 ↗</a>',
      '    </div>',
      '    <div class="wbupdate-rows">',
      '      <div class="wbupdate-log-well">',
      '        <div class="wbupdate-log">',
      '          <span class="wbupdate-l" aria-hidden="true">L</span>',
      '          <span class="wbupdate-text">' +
        renderChip("q:1907") +
        " 3종 칩 시안과 " +
        renderChip("p:p3") +
        " 매트릭스 업데이트 완료 (" +
        renderChip("e:e8311") +
        " 검증 반영).</span>",
      '        </div>',
      '        <div class="wbupdate-log">',
      '          <span class="wbupdate-l" aria-hidden="true">L</span>',
      '          <span class="wbupdate-text">종료된 ' +
        renderChip("topic:rail-hover-card-rework") +
        " 참조와 " +
        renderChip("topic:agent-panel-ux-rework", { customLabel: "에이전트 패널 목업" }) +
        " 연결 링크 동기화.</span>",
      '        </div>',
      '      </div>',
      '      <div class="wbupdate-panel-wrap">',
      '        <div class="wbupdate-panel">',
      '          <span class="wbupdate-panel-label"><svg class="i" aria-hidden="true"><use href="#i-board"/></svg>패널</span>',
      '          <span class="wbupdate-panel-ttl">하위 호환성 점검 — T0 파서 무중단 전환</span>',
      '          <span class="wbupdate-panel-pid">#p7</span>',
      '        </div>',
      '        <div class="wbupdate-panel-body md">',
      '          ' +
        renderChip("p:p7") +
        " 요약: " +
        renderChip("q:1907") +
        " 전환 후에도 레거시 <code>{{123}}</code> 는 리터럴 문자열로 남으며, " +
        renderChip("q:1908") +
        " 누락 대상은 안전하게 뮤트 처리됩니다.",
      '        </div>',
      '      </div>',
      '      <div class="wbupdate-items">',
      '        <span class="wbupdate-cap"><span class="wbupdate-cap-id">(1912)</span><span class="wbupdate-cap-cls">Policy</span><span>칩 시각 시안 확정</span></span>',
      '      </div>',
      '    </div>',
      '  </section>',
      '</article>'
    ].join("\n");
  }

  function buildContext5() {
    return [
      '<div class="edge-card">',
      '  <div class="edge-row">',
      '    <div class="edge-lbl"><span>1. 인접 연속 칩 나열 (Adjacent multi-chip run)</span><code>&lt;ws:wref q="1907"/&gt; &lt;ws:wref q="1908"/&gt; &lt;ws:wref q="1909"/&gt;</code></div>',
      '    <div class="edge-demo">연관 항목: <span class="edge-run">' +
        renderChip("q:1907") +
        renderChip("q:1908") +
        renderChip("q:1909") +
        "</span> 외 패널 " +
        renderChip("p:p3") +
        renderChip("p:p7") +
        " 이 나란히 배치됩니다.</div>",
      '  </div>',
      '  <div class="edge-row">',
      '    <div class="edge-lbl"><span>2. 긴 페어링 한국어 라벨 말줄임 (Ellipsis)</span><code>max-width + text-overflow: ellipsis</code></div>',
      '    <div class="edge-demo edge-narrow-box">' +
        renderChip("topic:wb-wref-syntax-unification", {
          customLabel: "화이트보드 및 채팅 통합 참조 태그 파서와 렌더러 일원화 설계 검토 보고서"
        }) +
        "</div>",
      '  </div>',
      '  <div class="edge-row">',
      '    <div class="edge-lbl"><span>3. 종료된 토픽 참조 표시 (Closed topic indicator)</span><code>data-closed="true"</code></div>',
      '    <div class="edge-demo">이전 사이클의 ' +
        renderChip("topic:rail-hover-card-rework") +
        " 및 종료된 질문 " +
        renderChip("q:123") +
        " 은 톤을 낮춰 마감 상태를 구분합니다.</div>",
      '  </div>',
      '  <div class="edge-row">',
      '    <div class="edge-lbl"><span>4. 알 수 없음 / 누락 대상 폴백 (Non-clickable muted)</span><code>data-missing="true"</code></div>',
      '    <div class="edge-demo">존재하지 않는 ' +
        renderChip("q:9999") +
        " 와 삭제된 토픽 " +
        renderChip("topic:deleted-topic") +
        " 은 깨진 링크 대신 비클릭 뮤트 칩으로 표시됩니다.</div>",
      '  </div>',
      '  <div class="edge-row">',
      '    <div class="edge-lbl"><span>5. 키보드 포커스 링 &amp; 테마 대비 (Focus-visible)</span><code>2px solid var(--wb-primary)</code></div>',
      '    <div class="edge-demo">Tab 이동 시 포커스 링 미리보기: ' +
        renderChip("q:1907", { focusDemo: true }) +
        " (상단 우측 버튼으로 다크/라이트 테마 대비를 즉시 확인할 수 있습니다)</div>",
      '  </div>',
      '</div>'
    ].join("\n");
  }

  var CONTEXTS = [
    {
      id: "ctx-1",
      num: "1",
      title: "화이트보드 토픽 로그 & 질문 제목",
      desc: "정책 질문 바(.cbar)와 밀도 높은 토픽 로그(.entry-line) 내 4종 참조",
      build: buildContext1
    },
    {
      id: "ctx-2",
      num: "2",
      title: "화이트보드 패널 마크다운 & 선택지/근거",
      desc: "셀프 클로징 + 페어링 라벨, {{123}} 리터럴 안내, Raw HTML 표·콜아웃, 선택지 버튼",
      build: buildContext2
    },
    {
      id: "ctx-3",
      num: "3",
      title: "일반 리드 대화 말풍선 (Lead Chat Reply)",
      desc: "복수 항목·패널·종료 토픽 인라인 인용 + 호버/클릭 미리보기 팝오버 및 토스트",
      build: buildContext3
    },
    {
      id: "ctx-4",
      num: "4",
      title: "채팅 내 화이트보드 업데이트 카드 (.wbupdate)",
      desc: "토픽 리캡 로그 웰과 패널 프리뷰 발췌문 내 일관된 .wbref 칩",
      build: buildContext4
    },
    {
      id: "ctx-5",
      num: "5",
      title: "엣지 케이스 & 상태 모음",
      desc: "연속 칩, 긴 라벨 말줄임, 종료 토픽, 누락 대상 폴백, 키보드 포커스 링, 다크/라이트",
      build: buildContext5
    }
  ];

  function renderView() {
    var main = document.getElementById("mk-main");
    if (!main) return;
    hidePopover();

    var isCompare = state.style === "compare";
    main.className = "mk-main " + (isCompare ? "is-compare" : "is-single");

    var html = [];
    if (!isCompare) {
      var meta = STYLE_META[state.style];
      html.push(
        '<div class="mk-style-note">' +
          '<span class="mk-style-tag">현재 시안 ' + esc(meta.code) + "</span>" +
          "<strong>" + esc(meta.name) + "</strong>" +
          "<span>" + esc(meta.detail) + "</span>" +
        "</div>"
      );
    }

    for (var i = 0; i < CONTEXTS.length; i++) {
      var ctx = CONTEXTS[i];
      html.push('<section class="mk-ctx-section" id="' + ctx.id + '">');
      html.push(
        '  <div class="mk-ctx-head">' +
          '    <h2 class="mk-ctx-title"><span class="mk-ctx-num">' + ctx.num + "</span>" + esc(ctx.title) + "</h2>" +
          '    <span class="mk-ctx-desc">' + esc(ctx.desc) + "</span>" +
          "  </div>"
      );

      if (!isCompare) {
        html.push('  <div class="mk-ctx-body" data-chip-style="' + state.style + '">');
        html.push(ctx.build());
        html.push("  </div>");
      } else {
        html.push('  <div class="mk-cmp-grid">');
        var order = ["tonal", "hairline", "accent"];
        for (var j = 0; j < order.length; j++) {
          var stKey = order[j];
          var stMeta = STYLE_META[stKey];
          html.push('    <div class="mk-cmp-col" data-chip-style="' + stKey + '">');
          html.push(
            '      <div class="mk-cmp-col-head"><span>' +
              esc(stMeta.name) +
              "</span><small>" +
              esc(stMeta.shortDesc) +
              "</small></div>"
          );
          html.push(ctx.build());
          html.push("    </div>");
        }
        html.push("  </div>");
      }

      html.push("</section>");
    }

    main.innerHTML = html.join("\n");
  }

  /* ===== Interactive Popover & Jump Toast ===== */

  function showPopover(chipEl) {
    var key = chipEl.getAttribute("data-ref-key");
    var target = TARGETS[key];
    if (!target) return;

    if (state.hideTimer) {
      clearTimeout(state.hideTimer);
      state.hideTimer = null;
    }

    if (state.activeChipEl && state.activeChipEl !== chipEl) {
      state.activeChipEl.classList.remove("is-active");
    }
    state.activeChipEl = chipEl;
    chipEl.classList.add("is-active");

    var pop = document.getElementById("wref-popover");
    document.getElementById("pop-kind").textContent = target.kindLabel;
    document.getElementById("pop-id").textContent = target.rawAttr;

    var statusEl = document.getElementById("pop-status");
    statusEl.textContent = target.status;
    statusEl.className = "wref-pop-status" + (target.statusTone ? " " + target.statusTone : "");

    document.getElementById("pop-title").textContent = target.title;
    document.getElementById("pop-topic-name").textContent = target.topicTitle;
    document.getElementById("pop-excerpt").textContent = target.excerpt;

    var jumpBtn = document.getElementById("pop-jump-btn");
    var hintEl = pop.querySelector(".wref-pop-hint");
    if (target.missing) {
      jumpBtn.hidden = true;
      hintEl.textContent = "존재하지 않는 대상으로 이동할 수 없습니다";
    } else {
      jumpBtn.hidden = false;
      jumpBtn.setAttribute("data-ref-key", key);
      hintEl.textContent = "클릭하면 해당 맥락 카드로 이동";
    }

    pop.hidden = false;

    // Position cleanly near chip within viewport bounds
    var rect = chipEl.getBoundingClientRect();
    var popRect = pop.getBoundingClientRect();
    var vw = window.innerWidth;
    var vh = window.innerHeight;

    var top = rect.bottom + 8;
    if (top + popRect.height > vh - 12 && rect.top - popRect.height - 8 > 12) {
      top = rect.top - popRect.height - 8;
    }
    var left = rect.left;
    if (left + popRect.width > vw - 12) {
      left = vw - popRect.width - 12;
    }
    if (left < 12) left = 12;

    pop.style.top = Math.round(top) + "px";
    pop.style.left = Math.round(left) + "px";
  }

  function scheduleHidePopover() {
    if (state.hideTimer) clearTimeout(state.hideTimer);
    state.hideTimer = setTimeout(hidePopover, 160);
  }

  function hidePopover() {
    var pop = document.getElementById("wref-popover");
    if (pop) pop.hidden = true;
    if (state.activeChipEl) {
      state.activeChipEl.classList.remove("is-active");
      state.activeChipEl = null;
    }
  }

  function showToast(msg) {
    var toast = document.getElementById("wref-toast");
    var text = document.getElementById("wref-toast-text");
    if (!toast || !text) return;
    text.textContent = msg;
    toast.hidden = false;
    if (state.toastTimer) clearTimeout(state.toastTimer);
    state.toastTimer = setTimeout(function () {
      toast.hidden = true;
    }, 2600);
  }

  function jumpToTarget(key) {
    var target = TARGETS[key];
    if (!target || target.missing) return;

    showToast("화이트보드 이동: " + target.label + " — " + target.title);

    if (target.jumpCtx) {
      var section = document.getElementById(target.jumpCtx);
      if (section) {
        section.scrollIntoView({ behavior: "smooth", block: "nearest" });
        var card = section.querySelector(".wb-topic-card, .wb-panel-card, .conv-stream, .wbupdate-topic, .edge-card");
        if (card) {
          card.classList.remove("is-flash-target");
          void card.offsetWidth;
          card.classList.add("is-flash-target");
        }
      }
    }
  }

  function setStyle(styleName) {
    if (styleName !== "tonal" && styleName !== "hairline" && styleName !== "accent" && styleName !== "compare") {
      return;
    }
    state.style = styleName;
    var btns = document.querySelectorAll(".mk-seg-btn[data-style]");
    for (var i = 0; i < btns.length; i++) {
      var active = btns[i].getAttribute("data-style") === styleName;
      btns[i].setAttribute("aria-selected", active ? "true" : "false");
    }
    renderView();
  }

  function setTheme(themeName) {
    state.theme = themeName === "light" ? "light" : "dark";
    document.documentElement.setAttribute("data-theme", state.theme);
    var toggleBtn = document.getElementById("theme-toggle");
    var labelEl = document.getElementById("theme-label");
    if (toggleBtn) {
      toggleBtn.setAttribute("aria-pressed", state.theme === "dark" ? "true" : "false");
    }
    if (labelEl) {
      labelEl.textContent = state.theme === "dark" ? "다크 테마" : "라이트 테마";
    }
  }

  function bindEvents() {
    document.addEventListener("click", function (ev) {
      var segBtn = ev.target.closest(".mk-seg-btn[data-style]");
      if (segBtn) {
        setStyle(segBtn.getAttribute("data-style"));
        return;
      }

      if (ev.target.closest("#theme-toggle")) {
        setTheme(state.theme === "dark" ? "light" : "dark");
        return;
      }

      var optBtn = ev.target.closest(".opt[data-opt]");
      if (optBtn && !ev.target.closest(".wbref")) {
        state.pickedOpt = optBtn.getAttribute("data-opt");
        var allOpts = document.querySelectorAll('.opt[data-opt="' + state.pickedOpt + '"]');
        var everyOpt = document.querySelectorAll(".opt[data-opt]");
        for (var i = 0; i < everyOpt.length; i++) {
          everyOpt[i].setAttribute("aria-pressed", "false");
        }
        for (var j = 0; j < allOpts.length; j++) {
          allOpts[j].setAttribute("aria-pressed", "true");
        }
        showToast("선택지 " + state.pickedOpt.toUpperCase() + " 선택됨 (미리보기 상태)");
        return;
      }

      var jumpBtn = ev.target.closest("#pop-jump-btn");
      if (jumpBtn) {
        jumpToTarget(jumpBtn.getAttribute("data-ref-key"));
        hidePopover();
        return;
      }

      var chip = ev.target.closest(".wbref");
      if (chip) {
        var key = chip.getAttribute("data-ref-key");
        showPopover(chip);
        jumpToTarget(key);
        return;
      }

      if (!ev.target.closest("#wref-popover")) {
        hidePopover();
      }
    });

    document.addEventListener("mouseover", function (ev) {
      var chip = ev.target.closest(".wbref");
      if (chip) {
        showPopover(chip);
        return;
      }
      if (ev.target.closest("#wref-popover") && state.hideTimer) {
        clearTimeout(state.hideTimer);
        state.hideTimer = null;
      }
    });

    document.addEventListener("mouseout", function (ev) {
      var fromChip = ev.target.closest(".wbref");
      var fromPop = ev.target.closest("#wref-popover");
      if (!fromChip && !fromPop) return;
      var toEl = ev.relatedTarget;
      if (toEl && (toEl.closest(".wbref") || toEl.closest("#wref-popover"))) return;
      scheduleHidePopover();
    });

    document.addEventListener("focusin", function (ev) {
      var chip = ev.target.closest(".wbref");
      if (chip) {
        showPopover(chip);
      }
    });

    document.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") {
        hidePopover();
        return;
      }
      if ((ev.key === "Enter" || ev.key === " ") && ev.target.classList && ev.target.classList.contains("wbref")) {
        var key = ev.target.getAttribute("data-ref-key");
        if (ev.target.getAttribute("data-missing") === "true") return;
        ev.preventDefault();
        showPopover(ev.target);
        jumpToTarget(key);
      }
    });

    window.addEventListener("scroll", function () {
      hidePopover();
    }, { passive: true });
  }

  // Expose minimal API for automated verification checks
  window.__wrefMockup = {
    setStyle: setStyle,
    setTheme: setTheme,
    showPopover: showPopover,
    hidePopover: hidePopover,
    getState: function () {
      return { style: state.style, theme: state.theme, pickedOpt: state.pickedOpt };
    }
  };

  renderView();
  bindEvents();
})();
