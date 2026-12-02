(function () {
  'use strict';

  var CARDS = [
    {
      id: 'topic-tier-routing',
      title: '티어 라우팅: 플레이북 호버 설명 & 목업',
      state: { cls: 'impl', icon: 'st-impl', label: '구현 중 (implementing)', owner: 'lead', elapsed: '12m', eta: '30m', pct: 40 },
      ago: '2분 전',
      deps: [
        { token: '261128-feat-tier-routing-contract', label: '261128-feat-tier-routing-contract', status: 'open', resolved: false }
      ],
      tickets: [
        { stem: '261201-feat-tier-routing-hover-explain', status: 'ready', open: true },
        { stem: '261130-chore-playbook-tier-hints', status: 'todo', open: true }
      ],
      asksOpen: 1,
      recap: { clock: '09:42', text: '티어 라우팅 규칙 구현 및 호버 설명 UI 반영 중; 목업 스냅샷 검증 대기' },
      agents: [
        { replyId: 'a1b2c3d4', label: '티어 라우팅 구현', role: 'implementer', status: 'running', stateLabel: 'running', tier: 'implementer:medium', model: 'gpt-5.3-codex' },
        { replyId: 'e5f6a7b8', label: '호버 목업 작성', role: 'mockup-writer', status: 'done', stateLabel: 'idle', tier: 'mockup-writer', model: 'gemini-3.1-pro' },
        { replyId: 'c9d0e1f2', label: '플레이북 구조 탐색', role: 'explore', status: 'done', stateLabel: 'done', tier: 'explore:small', model: 'gpt-5.3-codex' }
      ],
      policyPreview: {
        num: 42,
        title: '토픽 헤더의 연관 에이전트 표시 방식 확정',
        ctx: '다중 필드 알약을 .tlead에 나열하면 카드 폭 520px 이하에서 .tname 축소 및 우측 칩 충돌이 재발합니다.',
        options: [
          { letter: 'a', text: '안 A · .dw 아이콘+카운트 & 팝오버', rec: true },
          { letter: 'b', text: '안 B · 활성/전체(1/3) 분리 팝오버', rec: false },
          { letter: 'c', text: '안 C · .dw + 활성 미니 스트립', rec: false }
        ],
        recText: '오너 1차 제안(.dw 배치)으로 헤더 충돌을 원천 차단하고, 팝오버 밀도만 A/B/C 중 선택'
      }
    },
    {
      id: 'topic-dimming-cleanup',
      title: '채팅창 확정 항목 불 꺼짐(Dimming) 상태 정리',
      state: { cls: 'research', icon: 'st-research', label: '조사 중 (researching)', owner: 'explore', elapsed: '4m', eta: '15m', pct: 27 },
      ago: '방금 전',
      deps: [],
      tickets: [
        { stem: '261201-refactor-settled-dimming-tokens', status: 'ready', open: true }
      ],
      asksOpen: 0,
      recap: { clock: '09:45', text: '대화창 확정 답변(.wb-settled) opacity 토큰과 포커스 링 대비 조사 중' },
      agents: [
        { replyId: 'd4e5f6a1', label: 'Dimming 토큰 조사', role: 'explore', status: 'running', stateLabel: 'running', tier: 'explore:small', model: 'claude-sonnet-4-6' }
      ]
    },
    {
      id: 'topic-win-codesign',
      title: 'Windows 코드 서명 · Clean Win11 Smart App Control 대응',
      state: { cls: 'wait', icon: 'st-wait', label: '대기 중 (waiting)', owner: 'owner', solo: true },
      ago: '18분 전',
      deps: [
        { token: 'owner', label: '오너 확인 대기', status: 'open', resolved: false, manual: true }
      ],
      tickets: [
        { stem: '261129-chore-win11-sac-ev-signing', status: 'todo', open: true }
      ],
      asksOpen: 0,
      recap: { clock: '09:28', text: 'Smart App Control 서명 검증 워커 실패(exit 1); 타임스탬프 서버 및 인증서 체인 확인 필요' },
      agents: [
        { replyId: 'f7a8b9c0', label: 'SAC 서명 검증', role: 'verify', status: 'failed', stateLabel: 'failed', tier: 'implement:small', model: 'gpt-5.3-codex' },
        { replyId: '11223344', label: 'Win11 정책 조사', role: 'research', status: 'done', stateLabel: 'done', tier: 'explore:medium', model: 'claude-sonnet-4-6' }
      ]
    },
    {
      id: 'topic-wref-hover',
      title: 'ws:wref 호버 요약 팝업 & 토픽·패널 문법 확장',
      state: { cls: 'discuss', icon: 'st-discuss', label: '논의 중 (discussing)', owner: 'lead', solo: true },
      ago: '1시간 전',
      deps: [],
      tickets: [
        { stem: '261126-feat-wbref-hover-preview', status: 'done', open: false }
      ],
      asksOpen: 2,
      recap: { clock: '08:40', text: 'ws:wref 호버 요약 팝업 설계 및 토픽·패널 문법 확장 초안 1차 리뷰 완료' },
      agents: [
        { replyId: '55667788', label: '문법 확장 코드 리뷰', role: 'reviewer', status: 'done', stateLabel: 'done', tier: 'reviewer:medium', model: 'claude-sonnet-4-6' },
        { replyId: '99aabbcc', label: 'ws:wref 팝업 구현', role: 'implementer', status: 'done', stateLabel: 'done', tier: 'implementer:large', model: 'gpt-5.3-codex' },
        { replyId: 'ddeeff00', label: '팝업 목업 초안', role: 'mockup-writer', status: 'closed', stateLabel: 'closed', tier: 'mockup-writer', model: 'gemini-3.1-pro' },
        { replyId: '2468ace0', label: '참조 문법 탐색', role: 'explore', status: 'closed', stateLabel: 'closed', tier: 'explore:small', model: 'gpt-5.3-codex' }
      ]
    }
  ];

  var VARIANT_NOTES = {
    a: {
      tag: '안 A · 1차 제안 충실형',
      text: '<code>.dw.wbag</code>가 기존 대기열(<code>topicdeps</code>)·티켓(<code>topictickets</code>)과 동일한 22px 아이콘+카운트 규격으로 <code>.tlead</code>에 나란히 배치됩니다. 실행 중엔 파란 펄스, 실패 시 빨간 경고 틴트, 완료/종료만 있을 땐 차분한 무채색으로 resting 합니다.'
    },
    b: {
      tag: '안 B · 활성/전체 분화 + 분리',
      text: '뱃지 카운트를 <strong>활성/전체</strong>(예: <code>1/3</code>, 실패 시 <code>1!</code>, 종료만 있을 땐 <code>4</code>)로 구분하고, 팝오버 내부를 <strong>활성(실행·대기·실패)</strong>과 <strong>완료·종료 이력</strong>으로 분리합니다. 이력이 3건 이상일 때 2건 이후를 접어 스캔성을 지킵니다.'
    },
    c: {
      tag: '안 C · .dw + 활성 미니 스트립',
      text: '<code>.tlead</code>는 안 A와 동일한 <code>.dw.wbag</code>로 충돌을 막고, <code>running</code> 또는 <code>failed</code> 에이전트가 있는 카드만 <code>.tbar</code>와 <code>.tsub</code> 사이에 줄바꿈 안전 미니 스트립을 표시합니다. 종료 이력만 있는 Card 4는 추가 높이가 0px입니다.'
    },
    before: {
      tag: 'Before · 롤백된 c201ffbc6 상태',
      text: '<code>.tlead</code>(<code>flex-wrap: nowrap</code>) 안에 5개 필드를 담은 <code>.wb-agent</code> 알약을 직접 나열한 기존 구현입니다. 카드 폭을 줄이거나 에이전트가 2~3개만 붙어도 <code>.tname</code>이 0px로 찌그러지고 우측 <code>.tago</code>·<code>.chip.policy</code>와 정면 충돌합니다.'
    }
  };

  var state = {
    variant: 'a',
    beforeMode: false,
    width: 520,
    theme: 'dark',
    pinCard1OnRender: true,
    histExpanded: {}
  };

  var d = document;
  var boardRoot = d.getElementById('board-root');
  var boardWrap = d.getElementById('board-wrap');
  var variantNote = d.getElementById('variant-note');
  var widthSlider = d.getElementById('width-slider');
  var widthVal = d.getElementById('width-val');
  var beforeToggle = d.getElementById('before-toggle');
  var themeToggle = d.getElementById('theme-toggle');
  var themeIcon = d.getElementById('theme-icon');
  var themeLabel = d.getElementById('theme-label');
  var segGroup = d.querySelector('.mk-seg');
  var toastEl = d.getElementById('mk-toast');
  var toastTimer = 0;

  // Popover controller (modeled on wswhiteboard/assets/deps.js)
  var popCtrl = {
    active: null,
    pinned: false,
    opening: 0,
    leaving: 0
  };

  function esc(str) {
    return String(str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function iconSvg(name, cls) {
    return '<svg class="i' + (cls ? ' ' + cls : '') + '" aria-hidden="true"><use href="#i-' + esc(name) + '"/></svg>';
  }

  function isActiveAgent(ag) {
    return ag.status === 'running' || ag.stateLabel === 'idle' || ag.status === 'failed';
  }

  function isLiveAgent(ag) {
    return ag.status === 'running' || ag.status === 'failed';
  }

  function agentTone(agents) {
    var hasFail = false;
    var hasRun = false;
    for (var i = 0; i < agents.length; i++) {
      if (agents[i].status === 'failed') hasFail = true;
      if (agents[i].status === 'running') hasRun = true;
    }
    if (hasFail) return 'ag-fail';
    if (hasRun) return 'ag-run';
    return 'ag-calm';
  }

  function agentSummaryText(agents) {
    var counts = { running: 0, idle: 0, failed: 0, done: 0, closed: 0 };
    for (var i = 0; i < agents.length; i++) {
      var k = agents[i].stateLabel;
      if (counts[k] !== undefined) counts[k]++;
    }
    var parts = [];
    if (counts.running) parts.push(counts.running + ' 실행 중');
    if (counts.idle) parts.push(counts.idle + ' 대기');
    if (counts.failed) parts.push(counts.failed + ' 실패');
    if (counts.done) parts.push(counts.done + ' 완료');
    if (counts.closed) parts.push(counts.closed + ' 종료');
    return parts.join(' · ');
  }

  function renderTopicState(card) {
    var s = card.state;
    var inner = iconSvg(s.icon);
    var tipBody = '<span class="h">' + iconSvg(s.icon) + esc(s.label) + '</span>' +
      '<span class="who">owner: ' + esc(s.owner) + '</span>';
    if (!s.solo) {
      inner += '<span class="wb-state-time"><b>' + esc(s.elapsed) + '</b><small>/' + esc(s.eta) + '</small></span>';
      tipBody += '<span class="tl">예상 ' + esc(s.eta) + ' 중 ' + esc(s.elapsed) + ' 경과</span>' +
        '<span class="bar"><i style="width:' + s.pct + '%"></i></span>';
    }
    return '<span class="topic-state dw">' +
      '<span class="wb-state-pill ' + esc(s.cls) + (s.solo ? ' solo' : '') + '" tabindex="0" role="img" aria-label="' + esc(s.label) + '">' + inner + '</span>' +
      '<span class="pop sb-tip ' + esc(s.cls) + '" role="tooltip" popover="manual" hidden>' + tipBody + '</span>' +
      '</span>';
  }

  function renderTopicDeps(card) {
    if (!card.deps || !card.deps.length) return '';
    var count = card.deps.length;
    var summary = '선행 대기 항목 ' + count + '건 (미해제)';
    var rowsHtml = card.deps.map(function (dep) {
      var dotCls = dep.resolved ? 'r' : (dep.manual ? 'x' : 'u');
      var stText = dep.resolved ? '해제됨' : (dep.manual ? '수동 해제 대기' : '미결');
      return '<span class="row' + (dep.resolved ? ' res' : '') + '">' +
        '<span class="wb-dot ' + dotCls + '" aria-hidden="true"></span>' +
        '<span class="nm">' + esc(dep.label) + '</span>' +
        '<span class="st">' + esc(stText) + '</span>' +
        '</span>';
    }).join('');
    return '<span class="dw">' +
      '<button type="button" class="dbtn amber" aria-expanded="false" aria-haspopup="dialog" aria-label="' + esc(summary) + '" title="' + esc(summary) + '">' +
        iconSvg('clock') +
      '</button>' +
      '<span class="pop" role="dialog" aria-label="' + esc(summary) + '" popover="manual" hidden>' +
        '<span class="pop-content">' +
          '<span class="sum amber">' + iconSvg('clock') + '<span>' + esc(summary) + '</span></span>' +
          '<span class="bar"><i style="width:18%"></i></span>' +
          rowsHtml +
        '</span>' +
      '</span>' +
    '</span>';
  }

  function renderTopicTickets(card) {
    if (!card.tickets || !card.tickets.length) return '';
    var len = card.tickets.length;
    var hasOpen = card.tickets.some(function (t) { return t.open; });
    var label = '연결된 티켓: ' + len;
    var rowsHtml = card.tickets.map(function (t) {
      var cls = t.open ? 'open' : t.status;
      var marker = t.status === 'done' ? iconSvg('check') : '<span class="wb-dot" aria-hidden="true"></span>';
      var st = t.open ? ('진행 중 · ' + t.status) : '완료';
      return '<span class="row ' + esc(cls) + '">' +
        marker +
        '<span class="nm" title="' + esc(t.stem) + '">' + esc(t.stem) + '</span>' +
        '<span class="st">' + esc(st) + '</span>' +
        '</span>';
    }).join('');
    return '<span class="dw wbtk">' +
      '<button type="button" class="dbtn' + (hasOpen ? ' open' : '') + '" aria-expanded="false" aria-haspopup="dialog" aria-label="' + esc(label) + '" title="' + esc(label) + '">' +
        iconSvg('ticket') +
        (len > 1 ? '<span class="bd">' + len + '</span>' : '') +
      '</button>' +
      '<span class="pop" role="dialog" aria-label="' + esc(label) + '" popover="manual" hidden>' +
        '<span class="pop-content">' +
          '<span class="lb">' + esc(label) + '</span>' +
          rowsHtml +
        '</span>' +
      '</span>' +
    '</span>';
  }

  function renderAgentRow(ag, compact) {
    var statusCls = ag.stateLabel === 'idle' ? 'idle' : ag.status;
    var isHist = !isActiveAgent(ag);
    var showRole = ag.role && ag.role !== ag.label;
    return '<a class="wbag-row' + (isHist ? ' is-hist' : '') + (compact ? ' is-compact' : '') + '" href="#/s/' + esc(ag.replyId) + '" data-reply-id="' + esc(ag.replyId) + '" data-agent-label="' + esc(ag.label) + '">' +
      '<span class="wbag-row-top">' +
        '<span class="wbag-dot ' + esc(statusCls) + '" aria-hidden="true"></span>' +
        '<span class="wbag-name">' + esc(ag.label) + '</span>' +
        iconSvg('ext', 'wbag-ext') +
        (showRole ? '<span class="wbag-role">' + esc(ag.role) + '</span>' : '') +
        '<span class="wbag-state ' + esc(statusCls) + '">' + esc(ag.stateLabel) + '</span>' +
      '</span>' +
      '<span class="wbag-row-meta">' +
        '<span class="wbag-meta-main">' + esc(ag.tier) + ' · ' + esc(ag.model) + '</span>' +
        '<span class="wbag-meta-id">/s/' + esc(ag.replyId) + '</span>' +
      '</span>' +
    '</a>';
  }

  function renderTopicAgentsBefore(card) {
    return card.agents.map(function (ag) {
      return '<a class="wb-agent" data-agent-status="' + esc(ag.status) + '" href="#/s/' + esc(ag.replyId) + '" data-reply-id="' + esc(ag.replyId) + '" data-agent-label="' + esc(ag.label) + '">' +
        '<span class="wb-agent-name">' + esc(ag.label) + '</span>' +
        (ag.role ? '<span>' + esc(ag.role) + '</span>' : '') +
        '<span class="wb-agent-state">' + esc(ag.stateLabel) + '</span>' +
        (ag.tier ? '<span>' + esc(ag.tier) + '</span>' : '') +
        (ag.model ? '<span class="wb-agent-model">' + esc(ag.model) + '</span>' : '') +
      '</a>';
    }).join('');
  }

  function renderTopicAgents(card) {
    if (!card.agents || !card.agents.length) return '';
    if (state.beforeMode) return renderTopicAgentsBefore(card);

    var agents = card.agents;
    var tone = agentTone(agents);
    var runningCount = agents.filter(function (a) { return a.status === 'running'; }).length;
    var failedCount = agents.filter(function (a) { return a.status === 'failed'; }).length;
    var badgeText = String(agents.length);
    var wideBd = false;

    if (state.variant === 'b') {
      if (failedCount > 0) {
        badgeText = failedCount + '!';
      } else if (runningCount > 0) {
        badgeText = runningCount + '/' + agents.length;
        wideBd = true;
      } else {
        badgeText = String(agents.length);
      }
    }

    var title = '연관 에이전트: ' + agents.length + ' (' + agentSummaryText(agents) + ')';
    var popInner = '';

    if (state.variant === 'b') {
      var activeList = agents.filter(isActiveAgent);
      var histList = agents.filter(function (a) { return !isActiveAgent(a); });
      var expanded = !!state.histExpanded[card.id];
      var visibleHist = (histList.length > 2 && !expanded) ? histList.slice(0, 2) : histList;
      var hiddenCount = histList.length - visibleHist.length;

      popInner = '<div class="wbag-pop-head">' +
        '<span class="lb">연관 에이전트</span>' +
        '<span class="wbag-pop-summary">' + esc(agentSummaryText(agents)) + '</span>' +
      '</div>';

      if (activeList.length) {
        popInner += '<div class="wbag-sec-lbl"><span>활성 (실행 중 · 대기 · 주의)</span><span>' + activeList.length + '</span></div>' +
          activeList.map(function (ag) { return renderAgentRow(ag, false); }).join('');
      }
      if (activeList.length && histList.length) {
        popInner += '<span class="sep"></span>';
      }
      if (histList.length) {
        popInner += '<div class="wbag-sec-lbl"><span>완료 · 종료 이력</span><span>' + histList.length + '</span></div>' +
          '<div class="wbag-hist-list">' +
            visibleHist.map(function (ag) { return renderAgentRow(ag, true); }).join('') +
          '</div>';
        if (histList.length > 2) {
          popInner += '<button type="button" class="wbag-hist-toggle" data-hist-toggle="' + esc(card.id) + '" aria-expanded="' + (expanded ? 'true' : 'false') + '">' +
            '<span>' + (expanded ? '이력 접기' : ('이력 ' + hiddenCount + '건 더 보기')) + '</span>' +
            iconSvg('chev') +
          '</button>';
        }
      }
    } else {
      popInner = '<div class="wbag-pop-head">' +
        '<span class="lb">연관 에이전트 · ' + agents.length + '</span>' +
        '<span class="wbag-pop-summary">' + esc(agentSummaryText(agents)) + '</span>' +
      '</div>' +
      agents.map(function (ag) { return renderAgentRow(ag, false); }).join('');
    }

    return '<span class="dw wbag' + (wideBd ? ' wbag-wide-bd' : '') + '" data-agent-badge="' + esc(card.id) + '">' +
      '<button type="button" class="dbtn ' + tone + '" aria-expanded="false" aria-haspopup="dialog" aria-label="' + esc(title) + '" title="' + esc(title) + '">' +
        (runningCount > 0 ? '<span class="ag-pulse" aria-hidden="true"></span>' : '') +
        iconSvg('agents') +
        '<span class="bd">' + esc(badgeText) + '</span>' +
      '</button>' +
      '<span class="pop" role="dialog" aria-label="' + esc(title) + '" popover="manual" hidden>' +
        '<span class="pop-content">' + popInner + '</span>' +
      '</span>' +
    '</span>';
  }

  function renderLiveStrip(card) {
    if (state.beforeMode || state.variant !== 'c') return '';
    var live = card.agents.filter(isLiveAgent);
    if (!live.length) return '';
    var hasFail = live.some(function (a) { return a.status === 'failed'; });
    var chips = live.map(function (ag) {
      var stCls = ag.status === 'failed' ? 'failed' : 'running';
      var dotCls = ag.status === 'failed' ? 'failed' : 'running';
      return '<a class="wb-ag-chip ' + stCls + '" href="#/s/' + esc(ag.replyId) + '" data-reply-id="' + esc(ag.replyId) + '" data-agent-label="' + esc(ag.label) + '">' +
        '<span class="wbag-dot ' + dotCls + '" aria-hidden="true"></span>' +
        '<span class="wb-ag-chip-name">' + esc(ag.label) + '</span>' +
        '<span class="wb-ag-chip-st">· ' + esc(ag.stateLabel) + '</span>' +
        '<span class="wb-ag-chip-meta">· ' + esc(ag.tier) + '</span>' +
        iconSvg('ext', 'wb-ag-chip-ext') +
      '</a>';
    }).join('');
    return '<div class="wb-ag-strip' + (hasFail ? ' has-fail' : '') + '">' +
      '<span class="wb-ag-strip-lbl">활성 워커</span>' +
      chips +
    '</div>';
  }

  function renderPolicyPreview(card) {
    if (!card.policyPreview) return '';
    var p = card.policyPreview;
    var opts = p.options.map(function (o) {
      return '<div class="opt' + (o.rec ? ' rec' : '') + '">' +
        '<span class="k">' + esc(o.letter) + (o.rec ? iconSvg('star') : '') + '</span>' +
        '<div>' + esc(o.text) + '</div>' +
      '</div>';
    }).join('');
    return '<div class="tbody wb-asks">' +
      '<div class="card policy">' +
        '<div class="cbar">' +
          '<span class="head"><span class="id">(' + p.num + ')</span><span class="cls">policy</span><span class="title">' + esc(p.title) + '</span></span>' +
          '<button type="button" class="btn mini" title="보류">' + iconSvg('pause') + '</button>' +
          '<button type="button" class="btn mini" title="메모">' + iconSvg('pen') + '</button>' +
        '</div>' +
        '<div class="cbody">' +
          '<div class="ctx">' + esc(p.ctx) + '</div>' +
          '<div class="opts">' + opts + '</div>' +
          '<div class="rec-line"><b>' + iconSvg('star') + 'a</b> ' + esc(p.recText) + '</div>' +
        '</div>' +
      '</div>' +
    '</div>';
  }

  function renderCard(card) {
    var askChip = card.asksOpen > 0
      ? '<button type="button" class="chip policy bulk" title="답변 필요 · 클릭: 추천안으로 모두 선택">' + iconSvg('ask') + '<span class="chip-lbl">미결</span><span class="n">' + card.asksOpen + '</span></button>'
      : '';

    return '<section class="topic" id="' + esc(card.id) + '" data-topic-card="' + esc(card.id) + '">' +
      '<div class="tophead">' +
        '<div class="tbar">' +
          renderTopicState(card) +
          '<span class="tlead">' +
            '<span class="tname" title="' + esc(card.title) + '">' + esc(card.title) + '</span>' +
            renderTopicDeps(card) +
            renderTopicTickets(card) +
            renderTopicAgents(card) +
          '</span>' +
          '<time class="tago">' + esc(card.ago) + '</time>' +
          askChip +
          '<button type="button" class="btn mini tnote-toggle" title="토픽 메모">' + iconSvg('pen') + '</button>' +
          '<button type="button" class="btn mini wb-topic-close" title="토픽 닫기">' + iconSvg('x') + '</button>' +
        '</div>' +
        (state.beforeMode ? '<div class="mk-collision-diag" data-diag-for="' + esc(card.id) + '">레이아웃 측정 중…</div>' : '') +
        renderLiveStrip(card) +
        '<div class="tsub">' +
          '<div class="trecap">' +
            '<span class="rat"><span class="evi lead">L</span>' + esc(card.recap.clock) + ' · <time class="tago">' + esc(card.ago) + '</time></span> — ' +
            '<span class="rtext">' + esc(card.recap.text) + '</span>' +
          '</div>' +
        '</div>' +
      '</div>' +
      renderPolicyPreview(card) +
    '</section>';
  }

  function updateBeforeDiagnostics() {
    if (!state.beforeMode) return;
    CARDS.forEach(function (card) {
      var section = d.getElementById(card.id);
      if (!section) return;
      var tlead = section.querySelector('.tlead');
      var tname = section.querySelector('.tname');
      var tago = section.querySelector('.tbar > .tago');
      var diag = section.querySelector('[data-diag-for]');
      if (!tlead || !tname || !tago || !diag) return;

      var leadRect = tlead.getBoundingClientRect();
      var nameRect = tname.getBoundingClientRect();
      var tagoRect = tago.getBoundingClientRect();
      var overflowPx = Math.round(tlead.scrollWidth - leadRect.width);
      var overlapPx = Math.round(leadRect.left + tlead.scrollWidth - tagoRect.left);
      var nameW = Math.round(nameRect.width);

      if (overflowPx > 1 || overlapPx > 1) {
        diag.classList.remove('ok');
        diag.innerHTML = '<span>⚠ 충돌 발생:</span> <code>.tname</code> 폭 <b>' + nameW + 'px</b> · <code>.tlead</code> 내용 <b>+' + Math.max(overflowPx, overlapPx) + 'px</b> 넘침 → 우측 <code>.tago</code>/칩 침범';
      } else {
        diag.classList.add('ok');
        diag.innerHTML = '<span>△ 과밀 압박:</span> <code>.tname</code> 폭이 <b>' + nameW + 'px</b>로 축소됨 (현재 폭에서 간신히 비충돌)';
      }
    });
  }

  // Popover helpers
  function isPopOpen(p) {
    if (!p) return false;
    if (p.showPopover) {
      try { return p.matches(':popover-open'); } catch (e) { /* fallback */ }
    }
    return !p.hidden;
  }

  function triggerOf(w) {
    return w.querySelector('.dbtn') || w.querySelector('.wb-state-pill');
  }

  function positionPop(w) {
    if (!w || !w.isConnected) return;
    var b = triggerOf(w);
    var p = w.querySelector('.pop');
    if (!b || !p) return;
    var r = b.getBoundingClientRect();
    var box = p.getBoundingClientRect();
    var left = Math.max(8, Math.min(r.left - 8, window.innerWidth - box.width - 8));
    var top = r.bottom + 8;
    if (top + box.height > window.innerHeight - 8) {
      var aboveTop = r.top - box.height - 8;
      if (aboveTop >= 8) top = aboveTop;
    }
    top = Math.max(8, Math.min(top, window.innerHeight - box.height - 8));
    p.style.left = left + 'px';
    p.style.top = top + 'px';
    p.style.setProperty('--wb-deps-caret', Math.max(10, Math.min(r.left + r.width / 2 - left - 4, box.width - 18)) + 'px');
    p.classList.toggle('above', top < r.top);
  }

  function closePop(focus) {
    clearTimeout(popCtrl.opening);
    clearTimeout(popCtrl.leaving);
    if (!popCtrl.active) return;
    var w = popCtrl.active;
    var b = triggerOf(w);
    var p = w.querySelector('.pop');
    if (p) {
      if (p.hidePopover && p.isConnected) {
        try { p.hidePopover(); } catch (e) { /* ignore */ }
      }
      p.hidden = true;
    }
    if (b && b.classList.contains('dbtn')) b.setAttribute('aria-expanded', 'false');
    popCtrl.active = null;
    popCtrl.pinned = false;
    if (focus && b && b.isConnected) b.focus({ preventScroll: true });
  }

  function openPop(w, pin) {
    clearTimeout(popCtrl.opening);
    clearTimeout(popCtrl.leaving);
    if (!w || !w.isConnected) return;
    if (popCtrl.active !== w) {
      closePop(false);
      popCtrl.active = w;
    }
    if (pin !== undefined) popCtrl.pinned = !!pin;
    var b = triggerOf(w);
    var p = w.querySelector('.pop');
    if (!b || !p) return;
    var wasOpen = isPopOpen(p);
    p.hidden = false;
    if (!wasOpen && p.showPopover) {
      try { p.showPopover(); } catch (e) { /* fallback */ }
    }
    if (b.classList.contains('dbtn')) b.setAttribute('aria-expanded', 'true');
    positionPop(w);
  }

  function pinCard1AgentPopover() {
    if (state.beforeMode) return;
    var card1Badge = boardRoot.querySelector('[data-agent-badge="topic-tier-routing"]');
    if (card1Badge) {
      requestAnimationFrame(function () {
        openPop(card1Badge, true);
      });
    }
  }

  function render() {
    var noteKey = state.beforeMode ? 'before' : state.variant;
    var noteData = VARIANT_NOTES[noteKey];
    variantNote.className = 'mk-variant-note' + (state.beforeMode ? ' is-before' : '');
    variantNote.innerHTML = '<span class="mk-note-tag">' + esc(noteData.tag) + '</span><span>' + noteData.text + '</span>';

    segGroup.classList.toggle('is-disabled', state.beforeMode);
    closePop(false);

    boardRoot.innerHTML = CARDS.map(renderCard).join('');

    if (state.beforeMode) {
      requestAnimationFrame(updateBeforeDiagnostics);
    } else if (state.pinCard1OnRender) {
      pinCard1AgentPopover();
    }
  }

  function showToast(html) {
    clearTimeout(toastTimer);
    toastEl.innerHTML = html;
    toastEl.hidden = false;
    toastTimer = setTimeout(function () {
      toastEl.hidden = true;
    }, 2400);
  }

  function setWidth(w) {
    state.width = Math.max(320, Math.min(760, Number(w) || 520));
    widthSlider.value = String(state.width);
    widthVal.textContent = state.width + 'px';
    boardWrap.style.setProperty('--card-width', state.width + 'px');
    d.querySelectorAll('.mk-preset-btn').forEach(function (btn) {
      btn.classList.toggle('active', Number(btn.getAttribute('data-width')) === state.width);
    });
    if (state.beforeMode) {
      setTimeout(updateBeforeDiagnostics, 140);
    } else if (popCtrl.active) {
      setTimeout(function () { positionPop(popCtrl.active); }, 140);
    }
  }

  // Controls
  d.querySelectorAll('.mk-seg-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var v = btn.getAttribute('data-variant');
      if (!v || state.beforeMode) return;
      state.variant = v;
      state.pinCard1OnRender = true;
      d.querySelectorAll('.mk-seg-btn').forEach(function (b) {
        b.setAttribute('aria-selected', b === btn ? 'true' : 'false');
      });
      render();
    });
  });

  widthSlider.addEventListener('input', function () {
    setWidth(widthSlider.value);
  });

  d.querySelectorAll('.mk-preset-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      setWidth(btn.getAttribute('data-width'));
    });
  });

  beforeToggle.addEventListener('click', function () {
    state.beforeMode = !state.beforeMode;
    beforeToggle.setAttribute('aria-pressed', state.beforeMode ? 'true' : 'false');
    if (!state.beforeMode) state.pinCard1OnRender = true;
    render();
  });

  themeToggle.addEventListener('click', function () {
    state.theme = state.theme === 'dark' ? 'light' : 'dark';
    d.documentElement.setAttribute('data-theme', state.theme);
    themeToggle.setAttribute('aria-pressed', state.theme === 'dark' ? 'true' : 'false');
    themeIcon.innerHTML = '<use href="#i-' + (state.theme === 'dark' ? 'sun' : 'moon') + '"/>';
    themeLabel.textContent = state.theme === 'dark' ? '라이트' : '다크';
  });

  // Delegated .dw hover, click-to-pin, outside-click dismiss, and Variant B history fold
  d.addEventListener('mouseover', function (e) {
    var w = e.target && e.target.closest ? e.target.closest('.dw') : null;
    if (!w || (e.relatedTarget && w.contains(e.relatedTarget))) return;
    clearTimeout(popCtrl.leaving);
    if (popCtrl.active === w && isPopOpen(w.querySelector('.pop'))) return;
    if (popCtrl.pinned && popCtrl.active !== w) {
      // Hovering another .dw badge previews it immediately without requiring an extra dismiss click
      clearTimeout(popCtrl.opening);
      popCtrl.opening = setTimeout(function () { openPop(w, false); }, 120);
      return;
    }
    clearTimeout(popCtrl.opening);
    popCtrl.opening = setTimeout(function () { openPop(w, false); }, 110);
  });

  d.addEventListener('mouseout', function (e) {
    var w = e.target && e.target.closest ? e.target.closest('.dw') : null;
    if (!w || (e.relatedTarget && w.contains(e.relatedTarget))) return;
    clearTimeout(popCtrl.opening);
    clearTimeout(popCtrl.leaving);
    popCtrl.leaving = setTimeout(function () {
      if (popCtrl.active === w && !popCtrl.pinned) closePop(false);
    }, 180);
  });

  d.addEventListener('click', function (e) {
    var histBtn = e.target.closest ? e.target.closest('[data-hist-toggle]') : null;
    if (histBtn) {
      e.preventDefault();
      e.stopPropagation();
      var cid = histBtn.getAttribute('data-hist-toggle');
      state.histExpanded[cid] = !state.histExpanded[cid];
      var cardObj = CARDS.find(function (c) { return c.id === cid; });
      var dwEl = histBtn.closest('.dw.wbag');
      if (cardObj && dwEl) {
        var popScroll = dwEl.querySelector('.pop-content').scrollTop;
        var wrapper = d.createElement('div');
        wrapper.innerHTML = renderTopicAgents(cardObj);
        var fresh = wrapper.firstChild;
        dwEl.replaceWith(fresh);
        openPop(fresh, true);
        fresh.querySelector('.pop-content').scrollTop = popScroll;
      }
      return;
    }

    var agLink = e.target.closest ? e.target.closest('a[data-reply-id]') : null;
    if (agLink) {
      e.preventDefault();
      var rid = agLink.getAttribute('data-reply-id');
      var lbl = agLink.getAttribute('data-agent-label');
      showToast('세션 이동 미리보기: <code>/s/' + esc(rid) + '</code> (' + esc(lbl) + ')');
      return;
    }

    var btn = e.target.closest ? e.target.closest('.dw .dbtn') : null;
    if (btn) {
      e.preventDefault();
      e.stopPropagation();
      var w = btn.closest('.dw');
      if (popCtrl.active === w && popCtrl.pinned && isPopOpen(w.querySelector('.pop'))) {
        closePop(false);
      } else {
        openPop(w, true);
      }
      return;
    }

    var inPop = e.target.closest ? e.target.closest('.dw .pop') : null;
    if (!inPop && popCtrl.active) {
      closePop(false);
    }
  });

  d.addEventListener('keydown', function (e) {
    if (e.key === 'Escape' && popCtrl.active) {
      e.preventDefault();
      closePop(true);
    }
  });

  window.addEventListener('scroll', function () {
    if (!popCtrl.active) return;
    var b = triggerOf(popCtrl.active);
    var tb = d.getElementById('mk-toolbar');
    if (!b || !tb) return;
    var br = b.getBoundingClientRect();
    var tr = tb.getBoundingClientRect();
    if (br.top < tr.bottom - 4) {
      closePop(false);
    } else {
      positionPop(popCtrl.active);
    }
  }, { passive: true });

  window.addEventListener('resize', function () {
    if (state.beforeMode) updateBeforeDiagnostics();
    if (popCtrl.active) positionPop(popCtrl.active);
  });

  render();
})();
