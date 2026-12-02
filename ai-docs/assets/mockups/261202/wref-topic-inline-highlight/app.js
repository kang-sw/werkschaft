(() => {
  "use strict";

  const VARIANT_META = {
    a: {
      tag: "안 A",
      title: "소프트 형광 하이라이트",
      desc: "box-decoration-break: clone으로 줄바꿈된 각 줄마다 둥근 모서리·여백을 독립 적용하고, 호버 시 배경 강도와 밑줄을 더합니다.",
      css: "display: inline; background: 18% mix; border-radius: 4px; padding: 0.05em 0.34em; box-decoration-break: clone;"
    },
    b: {
      tag: "안 B",
      title: "잔잔한 틴트 + 미세 밑줄",
      desc: "테이블처럼 칩이 밀집한 화면에서 부담 없도록 배경 틴트를 낮추고(11%), 가느다란 보라색 밑줄로 클릭 가능 링크 어포던스를 분명히 합니다.",
      css: "display: inline; background: 11% mix; text-decoration: underline (1.25px, offset 3px);"
    },
    c: {
      tag: "안 C",
      title: "형광펜 마커 하이라이트",
      desc: "줄 박스 하단 48%만 은은하게 칠해 연속 줄바꿈 시 위·아래 줄 배경이 겹칠 여지를 원천 차단합니다. 호버 시 마커가 차오릅니다.",
      css: "display: inline; background: linear-gradient(to top, 26% mix 48%, transparent 48%); padding: 0 0.26em;"
    },
    d: {
      tag: "안 D",
      title: "미니멀 틴트 + 호버 강조",
      desc: "평소에는 극히 절제된 7.5% 틴트와 액센트 컬러로 문장 흐름을 거의 끊지 않다가, 커서를 올리면 선명한 형광 하이라이트로 깨어납니다.",
      css: "display: inline; background: 7.5% mix; hover -> 24% mix + inset bottom accent;"
    },
    compare: {
      tag: "A~D 비교",
      title: "한눈에 비교",
      desc: "동일한 폭 슬라이더 값에서 안 A·B·C·D의 줄바꿈 간격, 밀도, 시각적 강조 정도를 위아래로 즉시 비교합니다.",
      css: "폭 슬라이더(300~680px) & Before 비교 토글 실시간 동기화"
    }
  };

  const REFS = {
    "q:1994": {
      kind: "q",
      kindLabel: "질문",
      label: "(1994)",
      syntax: '<ws:wref q="1994"/>',
      status: "확정 반영",
      closed: false,
      title: "일괄 처리 대기열 자동 합류 정책",
      summary: "리드 확인 항목 답변 a를 기준으로 대기열 9건에 포함해 처리합니다.",
      anchor: "#item-1994"
    },
    "q:1995": {
      kind: "q",
      kindLabel: "질문",
      label: "(1995)",
      syntax: '<ws:wref q="1995"/>',
      status: "확정 반영",
      closed: false,
      title: "사용자 직전 마지막 응답 보존 범위",
      summary: "세션 재개 시 마지막 리드 응답 버블까지 복원 대상으로 유지합니다.",
      anchor: "#item-1995"
    },
    "q:1988": {
      kind: "q",
      kindLabel: "질문",
      label: "(1988)",
      syntax: '<ws:wref q="1988"/>',
      status: "답변됨",
      closed: false,
      title: "ws:wref 토픽·패널 복합 문법 구분자",
      summary: "paired 참조 시 토픽 제목과 패널명을 중점(·)으로 구분해 렌더링합니다.",
      anchor: "#item-1988"
    },
    "q:782": {
      kind: "q",
      kindLabel: "질문",
      label: "(782)",
      syntax: '<ws:wref q="782"/>',
      status: "확인 완료",
      closed: false,
      title: "Strata 2D 희소 4-bit 마스크 뷰어 오버레이 확인",
      summary: "ai/defect_seg/enabled=true 동작 및 오버레이 알파 블렌딩 검증.",
      anchor: "#item-782"
    },
    "q:781": {
      kind: "q",
      kindLabel: "질문",
      label: "(781)",
      syntax: '<ws:wref q="781"/>',
      status: "확인 완료",
      closed: false,
      title: "FileGrabber Recent 이력 재생 시 Recipe 콤보 유지",
      summary: "이력 재실행 중 현재 선택된 Recipe 콤보가 초기화되지 않고 유지됩니다.",
      anchor: "#item-781"
    },
    "q:776": {
      kind: "q",
      kindLabel: "질문",
      label: "(776)",
      syntax: '<ws:wref q="776"/>',
      status: "확인 대기",
      closed: false,
      title: "debug/* → ai/* 레시피 키 자동 이관 확인",
      summary: "레거시 레시피 로드 시 debug/defect_seg/* 키를 ai/* 네임스페이스로 이관.",
      anchor: "#item-776"
    },
    "q:775": {
      kind: "q",
      kindLabel: "질문",
      label: "(775)",
      syntax: '<ws:wref q="775"/>',
      status: "확인 완료",
      closed: false,
      title: "호스트 레시피 화이트리스트 및 (unlisted) 라벨 정리",
      summary: "Front/Back 화이트리스트 등록 항목의 불필요한 (unlisted) 표기 제거.",
      anchor: "#item-775"
    },
    "q:771": {
      kind: "q",
      kindLabel: "질문",
      label: "(771)",
      syntax: '<ws:wref q="771"/>',
      status: "확인 완료",
      closed: false,
      title: "열린 글래스 Discard 1초 길게 누르기 가드",
      summary: "실수로 인한 Discard 방지를 위해 1000ms hold-confirm 동작을 검증합니다.",
      anchor: "#item-771"
    },
    "q:780": {
      kind: "q",
      kindLabel: "질문",
      label: "(780)",
      syntax: '<ws:wref q="780"/>',
      status: "확인 완료",
      closed: false,
      title: "swdev-315 12/1 갱신 일정 동기화 확인",
      summary: "라이브 실행 12/24, 기본 전환 1/8 마일스톤을 tracker 보드에 반영.",
      anchor: "#item-780"
    },
    "p:559": {
      kind: "p",
      kindLabel: "패널",
      label: "p559",
      syntax: '<ws:wref p="p559"/>',
      status: "게시됨",
      closed: false,
      title: "4-bit 희소 마스크 스키마 비교표",
      summary: "Strata 2D 디펙 세그멘테이션 오버레이 토픽에 게시된 인터랙티브 비교 패널.",
      anchor: "#p559"
    },
    "topic:chat-last-reply-preserve": {
      kind: "topic",
      kindLabel: "토픽",
      label: "채팅 보드: 사용자 메시지 직전 마지막 응답도 보존",
      syntax: '<ws:wref topic="chat-last-reply-preserve"/>',
      status: "진행 중",
      closed: false,
      title: "채팅 보드: 사용자 메시지 직전 마지막 응답도 보존",
      summary: "턴 압축·재개 시 사용자 발화 직전에 출력된 마지막 리드 응답 버블이 접히지 않고 유지되도록 보정합니다.",
      anchor: "#topic-63686174"
    },
    "topic:wref-hover-state": {
      kind: "topic",
      kindLabel: "토픽 · 패널",
      label: "ws:wref 호버 요약 팝업 & 토픽·패널 문법 확장",
      panel: "state",
      syntax: '<ws:wref topic="wref-hover-state" panel="state"/>',
      status: "검토 중",
      closed: false,
      title: "ws:wref 호버 요약 팝업 & 토픽·패널 문법 확장",
      summary: "모든 참조 링크에 호버 요약 카드를 붙이고, 토픽 하위 패널을 직접 가리키는 paired 문법을 추가합니다.",
      anchor: "#topic-77726566#state"
    },
    "topic:tier-routing-hover": {
      kind: "topic",
      kindLabel: "토픽",
      label: "티어 라우팅: 플레이북 호버 설명 & 목업",
      syntax: '<ws:wref topic="tier-routing-hover"/>',
      status: "목업 확정",
      closed: false,
      title: "티어 라우팅: 플레이북 호버 설명 & 목업",
      summary: "대시보드 티어 라우팅 DAG 노드에서 각 플레이북의 해석 경로와 홉 비용을 호버 카드로 표시합니다.",
      anchor: "#topic-74696572"
    },
    "topic:strata-defect-seg": {
      kind: "topic",
      kindLabel: "토픽",
      label: "Strata 2D 디펙 세그멘테이션 오버레이",
      syntax: '<ws:wref topic="strata-defect-seg"/>',
      status: "반영됨",
      closed: false,
      title: "Strata 2D 디펙 세그멘테이션 오버레이",
      summary: "커밋 e2421e9e · 희소 4-bit 마스크 자동 저장 및 2D 뷰어 오버레이 렌더링 파이프라인.",
      anchor: "#topic-73747261"
    },
    "topic:filegrabber-recipe": {
      kind: "topic",
      kindLabel: "토픽",
      label: "FileGrabber 리플레이 시 Recipe 콤보 유지",
      syntax: '<ws:wref topic="filegrabber-recipe"/>',
      status: "반영됨",
      closed: false,
      title: "FileGrabber 리플레이 시 Recipe 콤보 유지",
      summary: "커밋 d64ce0ab · Recent 이력 재실행 시 사용자가 선택한 Recipe 콤보 상태를 유지하고 적용합니다.",
      anchor: "#topic-66696c65"
    },
    "topic:recipe-ai-keys": {
      kind: "topic",
      kindLabel: "토픽",
      label: "레시피 AI 키 배치 (debug → ai 이관)",
      syntax: '<ws:wref topic="recipe-ai-keys"/>',
      status: "반영됨",
      closed: false,
      title: "레시피 AI 키 배치 (debug → ai 이관)",
      summary: "커밋 27b73aad · debug/defect_seg/* 및 debug/hole_region/* 키를 ai/*로 재배치·자동 이관합니다.",
      anchor: "#topic-72656369"
    },
    "topic:host-recipe-whitelist": {
      kind: "topic",
      kindLabel: "토픽",
      label: "호스트 레시피 Front/Back 화이트리스트",
      syntax: '<ws:wref topic="host-recipe-whitelist"/>',
      status: "반영됨",
      closed: false,
      title: "호스트 레시피 Front/Back 화이트리스트",
      summary: "커밋 1fc8091a · Front/Back 레시피 화이트리스트 정합성 확보 및 (unlisted) 표시 제거.",
      anchor: "#topic-686f7374"
    },
    "topic:open-glass-lock": {
      kind: "topic",
      kindLabel: "토픽",
      label: "열린 글래스 레시피 락 (Discard 길게 누르기)",
      syntax: '<ws:wref topic="open-glass-lock"/>',
      status: "반영됨",
      closed: false,
      title: "열린 글래스 레시피 락 (Discard 길게 누르기)",
      summary: "커밋 278c6ba4 · 열린 글래스 편집 상태에서 1초 홀드 Discard 안전 확인을 적용했습니다.",
      anchor: "#topic-6f70656e"
    },
    "topic:tracker-strata-sync": {
      kind: "topic",
      kindLabel: "토픽",
      label: "tracker에 STRATA 로드맵 일정 동기화",
      syntax: '<ws:wref topic="tracker-strata-sync"/>',
      status: "동기화됨",
      closed: false,
      title: "tracker에 STRATA 로드맵 일정 동기화",
      summary: "swdev-315 12/1 갱신 일정(라이브 실행 12/24, 기본 전환 1/8)을 tracker와 일치시켰습니다.",
      anchor: "#topic-74726163"
    },
    "topic:rail-hover-card": {
      kind: "topic",
      kindLabel: "토픽",
      label: "세션 레일 호버 카드 리워크",
      syntax: '<ws:wref topic="rail-hover-card"/>',
      status: "완료",
      closed: true,
      title: "세션 레일 호버 카드 리워크",
      summary: "세션 레일 툴팁 레이아웃 및 24px 액션 버튼 정렬 정리 완료(닫힌 토픽).",
      anchor: "#topic-7261696c"
    }
  };

  const TABLE_ROWS = [
    {
      topicKey: "topic:strata-defect-seg",
      commit: "e2421e9e",
      qKey: "q:782",
      summary: "<code>ai/defect_seg/enabled=true</code> 희소 4-bit 마스크 자동 저장 + 뷰어 오버레이"
    },
    {
      topicKey: "topic:filegrabber-recipe",
      commit: "d64ce0ab",
      qKey: "q:781",
      summary: "FileGrabber Recent 이력 재생 시 현재 선택된 Recipe 콤보 유지·적용"
    },
    {
      topicKey: "topic:recipe-ai-keys",
      commit: "27b73aad",
      qKey: "q:776",
      summary: "<code>debug/defect_seg/*</code>, <code>debug/hole_region/*</code> → <code>ai/*</code> 키 재배치 및 자동 이관"
    },
    {
      topicKey: "topic:host-recipe-whitelist",
      commit: "1fc8091a",
      qKey: "q:775",
      summary: "레시피 화이트리스트 및 <code>(unlisted)</code> 표시 제거"
    },
    {
      topicKey: "topic:open-glass-lock",
      commit: "278c6ba4",
      qKey: "q:771",
      summary: "열린 글래스 <code>Discard</code>(1초 길게 누르기) 동작 확인"
    },
    {
      topicKey: "topic:tracker-strata-sync",
      commit: "tracker sync",
      qKey: "q:780",
      summary: "<code>swdev-315</code> 12/1 갱신 일정 확인 (라이브 실행 12/24, 기본 전환 1/8)"
    }
  ];

  const state = {
    variant: "a",
    width: 480,
    showBefore: true,
    theme: "dark"
  };

  const els = {
    main: document.getElementById("mkMain"),
    themeToggle: document.getElementById("themeToggle"),
    themeLabel: document.getElementById("themeLabel"),
    widthSlider: document.getElementById("widthSlider"),
    widthValue: document.getElementById("widthValue"),
    beforeToggle: document.getElementById("beforeToggle"),
    vbTag: document.getElementById("vbTag"),
    vbDesc: document.getElementById("vbDesc"),
    vbCss: document.getElementById("vbCss"),
    popover: document.getElementById("wrefPopover"),
    popKind: document.getElementById("popKind"),
    popSyntax: document.getElementById("popSyntax"),
    popStatus: document.getElementById("popStatus"),
    popTitle: document.getElementById("popTitle"),
    popMeta: document.getElementById("popMeta"),
    popMetaLbl: document.getElementById("popMetaLbl"),
    popMetaVal: document.getElementById("popMetaVal"),
    popSummary: document.getElementById("popSummary"),
    popAnchor: document.getElementById("popAnchor"),
    toast: document.getElementById("mkToast"),
    toastText: document.getElementById("mkToastText")
  };

  function esc(str) {
    return String(str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function renderWref(key) {
    const ref = REFS[key];
    if (!ref) return esc(key);
    const isPaired = Boolean(ref.panel);
    const cls = ["wbref", isPaired ? "is-paired" : ""].filter(Boolean).join(" ");
    const closedAttr = ref.closed ? ' data-closed="true"' : "";
    const icoId = `#i-wref-${ref.kind}`;
    const joiner = ref.kind === "topic" ? "\u2060" : "";
    const panelHtml = isPaired
      ? `<span class="wbref-panel-sep"> · </span><span class="wbref-panel">${esc(ref.panel)}</span>`
      : "";
    const closedTag = ref.closed
      ? `<span class="wbref-closed-tag"><svg class="i" style="width:9px;height:9px" aria-hidden="true"><use href="#i-check"/></svg>완료</span>`
      : "";

    return `<a href="${esc(ref.anchor)}" class="${cls}" data-kind="${esc(ref.kind)}" data-ref-key="${esc(key)}"${closedAttr}><span class="wbref-ico" aria-hidden="true"><svg viewBox="0 0 16 16"><use href="${icoId}"/></svg></span>${joiner}<span class="wbref-lbl">${esc(ref.label)}${panelHtml}</span>${closedTag}</a>`;
  }

  function buildChatBubblesHTML() {
    return `
      <div class="conv-demo">
        <article class="msg fromlead">
          <div class="mh">
            <span class="avatar" aria-hidden="true"><svg class="i" style="width:11px;height:11px"><use href="#i-bot"/></svg></span>
            <b>Lead</b>
            <span>· 09:34</span>
          </div>
          <div class="bub md">
            <p>${renderWref("q:1994")} · ${renderWref("q:1995")} 모두 <code>a</code>로 확정 반영해 ${renderWref("topic:chat-last-reply-preserve")}도 오늘 일괄 처리 대기열(총 9건)에 합류시켰습니다. 이어서 ${renderWref("topic:wref-hover-state")}와 ${renderWref("topic:tier-routing-hover")}도 함께 확인해 주세요.</p>
          </div>
        </article>
        <article class="msg fromlead is-cont">
          <div class="bub md">
            <p>방금 ${renderWref("topic:recipe-ai-keys")} 패치 검증을 끝냈고, 배포 전 ${renderWref("q:776")}만 확인해 주시면 됩니다.</p>
          </div>
        </article>
      </div>
    `;
  }

  function buildTableHTML() {
    const rowsHtml = TABLE_ROWS.map((r) => `
      <tr>
        <td class="col-topic">${renderWref(r.topicKey)}</td>
        <td class="col-commit"><code>${esc(r.commit)}</code></td>
        <td class="col-q">${renderWref(r.qKey)}</td>
        <td class="col-summary">${r.summary}</td>
      </tr>
    `).join("");

    return `
      <div class="table-bub">
        <div class="md-tbl-wrap">
          <table class="md-tbl">
            <thead>
              <tr>
                <th>토픽</th>
                <th>반영 커밋</th>
                <th>확인 항목</th>
                <th>요약</th>
              </tr>
            </thead>
            <tbody>${rowsHtml}</tbody>
          </table>
        </div>
      </div>
    `;
  }

  function buildLogHTML() {
    return `
      <div class="wb-log-card">
        <div class="wb-entry current">
          <div class="entry-line">
            <i class="evi lead" aria-hidden="true">L</i>
            <span class="entry-text">${renderWref("q:1988")} 답변 반영 후 ${renderWref("topic:wref-hover-state")} 패널을 갱신하고 ${renderWref("topic:chat-last-reply-preserve")}과 교차 검증을 완료했습니다.</span>
            <time class="entry-at">14:02</time>
          </div>
        </div>
        <div class="wb-entry">
          <div class="entry-line">
            <i class="evi panel" aria-hidden="true">P</i>
            <span class="entry-text">패널 ${renderWref("p:559")} 게시 — ${renderWref("topic:strata-defect-seg")} 마스크 스키마 비교표 포함</span>
            <time class="entry-at">14:05</time>
          </div>
        </div>
        <div class="wb-entry">
          <div class="entry-line">
            <i class="evi owner" aria-hidden="true">U</i>
            <span class="entry-text">${renderWref("topic:rail-hover-card")} 후속으로 ${renderWref("topic:tier-routing-hover")}에 ${renderWref("q:1994")} 결정사항을 연결했습니다.</span>
            <time class="entry-at">14:09</time>
          </div>
        </div>
        <div class="wb-hover-tip-bar">
          <span>모든 <code>topic</code> / <code>topic · panel</code> / <code>q</code> / <code>p</code> 링크에 마우스를 올리면 호버 요약 카드를 미리 볼 수 있습니다.</span>
        </div>
      </div>
    `;
  }

  function wrapDemoBlock(modeClass, labelText, isBefore, innerHtml) {
    return `
      <div class="mk-demo-block">
        <div class="mk-demo-label-row">
          <span class="mk-state-pill ${isBefore ? "is-before" : "is-after"}">${esc(labelText)}</span>
          <span class="mk-width-ruler">폭 ${state.width}px</span>
        </div>
        <div class="mk-viewport ${modeClass} ${isBefore ? "is-before" : ""}">
          ${innerHtml}
        </div>
      </div>
    `;
  }

  function renderSingleVariant(v) {
    const meta = VARIANT_META[v];
    const modeCls = `mode-${v}`;
    const afterLabel = `After · ${meta.tag} (${meta.title})`;
    const beforeLabel = "Before · 현재 칩 (inline-flex · max-width + ellipsis)";

    const ctx1Body = (state.showBefore ? wrapDemoBlock("mode-before", beforeLabel, true, buildChatBubblesHTML()) : "")
      + wrapDemoBlock(modeCls, afterLabel, false, buildChatBubblesHTML());

    const ctx2Body = (state.showBefore ? wrapDemoBlock("mode-before", beforeLabel, true, buildTableHTML()) : "")
      + wrapDemoBlock(modeCls, afterLabel, false, buildTableHTML());

    const ctx3Body = (state.showBefore ? wrapDemoBlock("mode-before", beforeLabel, true, buildLogHTML()) : "")
      + wrapDemoBlock(modeCls, afterLabel, false, buildLogHTML());

    return `
      <section class="mk-ctx" id="ctx-1">
        <div class="mk-ctx-head">
          <h2 class="mk-ctx-title"><span class="mk-ctx-num">1</span> 채팅 버블 본문 (Inline Prose)</h2>
          <span class="mk-ctx-note">긴 토픽·paired(<code>topic · panel</code>) 링크의 2줄 줄바꿈 리듬과 짧은 단일 행 버블, 숫자 필(<code>q</code>) 조화 확인</span>
        </div>
        <div class="mk-stage-stack">${ctx1Body}</div>
      </section>

      <section class="mk-ctx" id="ctx-2">
        <div class="mk-ctx-head">
          <h2 class="mk-ctx-title"><span class="mk-ctx-num">2</span> 마크다운 요약 테이블 (6행)</h2>
          <span class="mk-ctx-note">좁은 <code>토픽</code> 컬럼에서 잘림 없이 여러 줄로 감기며 위아래 줄 배경이 겹치지 않는지 확인</span>
        </div>
        <div class="mk-stage-stack">${ctx2Body}</div>
      </section>

      <section class="mk-ctx" id="ctx-3">
        <div class="mk-ctx-head">
          <h2 class="mk-ctx-title"><span class="mk-ctx-num">3</span> 화이트보드 로그 &amp; 호버 인터랙션</h2>
          <span class="mk-ctx-note"><code>(1988)</code>·<code>p559</code>·닫힌 토픽 칩과의 시각적 균형 및 호버 요약 카드 미리보기</span>
        </div>
        <div class="mk-stage-stack">${ctx3Body}</div>
      </section>
    `;
  }

  function buildCompareItem(keyLabel, title, tag, modeCls, isBefore, innerHtml) {
    return `
      <div class="mk-compare-item ${modeCls} ${isBefore ? "is-before-row" : ""}">
        <div class="mk-compare-head">
          <span class="mk-compare-title">
            <span class="mk-compare-key">${esc(keyLabel)}</span>
            <span>${esc(title)}</span>
          </span>
          <span class="mk-compare-tag">${esc(tag)} · ${state.width}px</span>
        </div>
        ${innerHtml}
      </div>
    `;
  }

  function renderCompareAll() {
    const items = [
      ...(state.showBefore ? [{ key: "Before", title: "현재 칩", tag: "nowrap + ellipsis", cls: "mode-before", before: true }] : []),
      { key: "안 A", title: VARIANT_META.a.title, tag: "18% 틴트 · clone", cls: "mode-a", before: false },
      { key: "안 B", title: VARIANT_META.b.title, tag: "11% 틴트 + 밑줄", cls: "mode-b", before: false },
      { key: "안 C", title: VARIANT_META.c.title, tag: "하단 48% 형광펜", cls: "mode-c", before: false },
      { key: "안 D", title: VARIANT_META.d.title, tag: "7.5% 미니멀 · 호버 강조", cls: "mode-d", before: false }
    ];

    const c1 = items.map((it) => buildCompareItem(it.key, it.title, it.tag, it.cls, it.before, buildChatBubblesHTML())).join("");
    const c2 = items.map((it) => buildCompareItem(it.key, it.title, it.tag, it.cls, it.before, buildTableHTML())).join("");
    const c3 = items.map((it) => buildCompareItem(it.key, it.title, it.tag, it.cls, it.before, buildLogHTML())).join("");

    return `
      <section class="mk-ctx" id="ctx-1">
        <div class="mk-ctx-head">
          <h2 class="mk-ctx-title"><span class="mk-ctx-num">1</span> 한눈에 비교 — 채팅 버블 본문</h2>
          <span class="mk-ctx-note">동일 문장 · 동일 폭(${state.width}px)에서 4가지 인라인 스타일 비교</span>
        </div>
        <div class="mk-compare-stack">${c1}</div>
      </section>

      <section class="mk-ctx" id="ctx-2">
        <div class="mk-ctx-head">
          <h2 class="mk-ctx-title"><span class="mk-ctx-num">2</span> 한눈에 비교 — 마크다운 요약 테이블</h2>
          <span class="mk-ctx-note">동일 6행 테이블 밀도 및 CJK 줄간격 여유 비교</span>
        </div>
        <div class="mk-compare-stack">${c2}</div>
      </section>

      <section class="mk-ctx" id="ctx-3">
        <div class="mk-ctx-head">
          <h2 class="mk-ctx-title"><span class="mk-ctx-num">3</span> 한눈에 비교 — 화이트보드 로그 &amp; 호버</h2>
          <span class="mk-ctx-note">고밀도 로그 행 내 가독성 및 호버 강조 비교</span>
        </div>
        <div class="mk-compare-stack">${c3}</div>
      </section>
    `;
  }

  function render() {
    document.documentElement.style.setProperty("--demo-width", `${state.width}px`);
    els.widthValue.textContent = `${state.width}px`;
    els.widthSlider.value = String(state.width);

    const meta = VARIANT_META[state.variant];
    els.vbTag.textContent = meta.tag;
    els.vbDesc.textContent = meta.desc;
    els.vbCss.textContent = meta.css;

    document.querySelectorAll(".mk-seg-btn").forEach((btn) => {
      btn.setAttribute("aria-selected", btn.dataset.variant === state.variant ? "true" : "false");
    });

    document.querySelectorAll(".mk-preset-btn").forEach((btn) => {
      btn.classList.toggle("is-active", Number(btn.dataset.width) === state.width);
    });

    els.beforeToggle.setAttribute("aria-pressed", state.showBefore ? "true" : "false");

    els.main.innerHTML = state.variant === "compare"
      ? renderCompareAll()
      : renderSingleVariant(state.variant);
  }

  // Hover summary card logic (positions against hovered line rect for multi-line inline links)
  let hoverTarget = null;
  let hideTimer = null;

  function showPopover(el, clientX, clientY) {
    const key = el.dataset.refKey;
    const ref = REFS[key];
    if (!ref) return;

    clearTimeout(hideTimer);
    if (hoverTarget && hoverTarget !== el) {
      hoverTarget.classList.remove("is-hovered");
    }
    hoverTarget = el;
    el.classList.add("is-hovered");

    const colorToken = ref.kind === "q" ? "var(--ref-q)"
      : ref.kind === "p" ? "var(--ref-p)"
      : ref.kind === "e" ? "var(--ref-e)"
      : "var(--ref-topic)";
    els.popover.style.setProperty("--pop-c", colorToken);

    els.popKind.textContent = ref.kindLabel;
    els.popSyntax.textContent = ref.syntax;
    els.popStatus.textContent = ref.status;
    els.popStatus.classList.toggle("is-closed", Boolean(ref.closed));
    els.popTitle.textContent = ref.title;
    if (ref.panel) {
      els.popMeta.hidden = false;
      els.popMetaLbl.textContent = "연결 패널";
      els.popMetaVal.textContent = ref.panel;
    } else {
      els.popMeta.hidden = true;
    }
    els.popSummary.textContent = ref.summary;
    els.popAnchor.textContent = ref.anchor;

    els.popover.hidden = false;

    const rects = el.getClientRects();
    let anchorRect = el.getBoundingClientRect();
    if (rects.length > 0) {
      if (typeof clientX === "number" && typeof clientY === "number" && clientY > 0) {
        for (const r of rects) {
          if (clientY >= r.top - 4 && clientY <= r.bottom + 4 && clientX >= r.left - 8 && clientX <= r.right + 8) {
            anchorRect = r;
            break;
          }
        }
      } else {
        anchorRect = rects[0];
      }
    }

    const popW = els.popover.offsetWidth || 316;
    const popH = els.popover.offsetHeight || 160;
    const pad = 10;

    let left = anchorRect.left;
    if (left + popW > window.innerWidth - pad) {
      left = Math.max(pad, window.innerWidth - popW - pad);
    }
    left = Math.max(pad, left);

    let top = anchorRect.bottom + 8;
    if (top + popH > window.innerHeight - pad) {
      top = Math.max(pad, anchorRect.top - popH - 8);
    }

    els.popover.style.left = `${Math.round(left)}px`;
    els.popover.style.top = `${Math.round(top)}px`;
  }

  function scheduleHidePopover() {
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => {
      if (hoverTarget) {
        hoverTarget.classList.remove("is-hovered");
        hoverTarget = null;
      }
      els.popover.hidden = true;
    }, 80);
  }

  let toastTimer = null;
  function showToast(text) {
    els.toastText.textContent = text;
    els.toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      els.toast.hidden = true;
    }, 2400);
  }

  // Event bindings
  document.querySelectorAll(".mk-seg-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.variant = btn.dataset.variant;
      els.popover.hidden = true;
      render();
    });
  });

  els.widthSlider.addEventListener("input", (e) => {
    state.width = Number(e.target.value);
    document.documentElement.style.setProperty("--demo-width", `${state.width}px`);
    els.widthValue.textContent = `${state.width}px`;
    document.querySelectorAll(".mk-width-ruler").forEach((el) => {
      el.textContent = `폭 ${state.width}px`;
    });
    document.querySelectorAll(".mk-preset-btn").forEach((btn) => {
      btn.classList.toggle("is-active", Number(btn.dataset.width) === state.width);
    });
    if (state.variant === "compare") {
      document.querySelectorAll(".mk-compare-tag").forEach((el) => {
        const prefix = el.textContent.split("·")[0].trim();
        el.textContent = `${prefix} · ${state.width}px`;
      });
    }
  });

  document.querySelectorAll(".mk-preset-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.width = Number(btn.dataset.width);
      render();
    });
  });

  els.beforeToggle.addEventListener("click", () => {
    state.showBefore = !state.showBefore;
    render();
  });

  els.themeToggle.addEventListener("click", () => {
    state.theme = state.theme === "dark" ? "light" : "dark";
    document.documentElement.setAttribute("data-theme", state.theme);
    els.themeToggle.setAttribute("aria-pressed", state.theme === "dark" ? "true" : "false");
    els.themeLabel.textContent = state.theme === "dark" ? "다크 테마" : "라이트 테마";
  });

  els.main.addEventListener("mouseover", (e) => {
    const link = e.target.closest(".wbref");
    if (!link) return;
    showPopover(link, e.clientX, e.clientY);
  });

  els.main.addEventListener("mouseout", (e) => {
    const link = e.target.closest(".wbref");
    if (!link) return;
    const related = e.relatedTarget && e.relatedTarget.closest ? e.relatedTarget.closest(".wbref") : null;
    if (related === link) return;
    scheduleHidePopover();
  });

  els.main.addEventListener("focusin", (e) => {
    const link = e.target.closest(".wbref");
    if (link) showPopover(link);
  });

  els.main.addEventListener("focusout", (e) => {
    const link = e.target.closest(".wbref");
    if (link) scheduleHidePopover();
  });

  els.main.addEventListener("click", (e) => {
    const link = e.target.closest(".wbref");
    if (!link) return;
    e.preventDefault();
    const ref = REFS[link.dataset.refKey];
    if (ref) {
      showToast(`참조 이동: ${ref.label}${ref.panel ? " · " + ref.panel : ""} (${ref.anchor})`);
    }
  });

  render();
})();
