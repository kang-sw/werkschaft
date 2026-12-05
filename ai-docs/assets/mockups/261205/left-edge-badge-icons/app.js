(function () {
  "use strict";

  var HARNESS_CODE = { claude: "Cl", codex: "Co", agy: "Ag", werk: "Wk", pi: "Pi" };
  var HARNESS_NAME = { claude: "Claude", codex: "Codex", agy: "Antigravity", werk: "werk", pi: "Pi" };

  var VARIANT_INFO = {
    a: {
      pill: "A안 (추천) · 소형 원형 방향 아이콘",
      desc: "스폰은 24px 라운드 스퀘어(코너 상태 점), 메일은 동일 중심축의 16px 원형 방향 아이콘(수신 에메랄드 ↙ · 전송 바이올렛 ↗)으로 형태와 크기를 이중 분리합니다."
    },
    b: {
      pill: "B안 · 미니 봉투 + 하네스 컬러 도트",
      desc: "스폰은 24px 풀 배지, 메일은 18×16px 미니 봉투 글리프 + 5px 송신자 하네스 도트(Co/Cl/Ag/Peer)로 아바타와 혼동 없이 송신자 정체를 유지합니다."
    },
    c: {
      pill: "C안 · 세로 2단 레일 + 메일 카운트 필",
      desc: "스폰은 24px 풀 배지 상단 레일, 연속 메일 송수신은 하단 초소형 카운트 필(↙2 · ↗1)로 접어 다중 메일 턴의 세로 팽창을 방지합니다."
    }
  };

  var STATE_LABELS = {
    thinking: "생각 중",
    tool: "도구 실행 중",
    permission: "승인 대기",
    ended: "종료됨",
    failed: "실패함",
    recv: "수신 완료",
    send: "전송 완료"
  };

  var SCENARIOS = [
    {
      id: "mixed-turn",
      tag: "시나리오 1 · 혼합 턴 (스폰 1 + 메일 3)",
      codeLabel: "1 spawn + 3 mail",
      kind: "turn",
      open: false,
      userMsg: {
        author: "사용자",
        time: "08:41",
        text: "워크트리 분리 후 테스트 스위트 돌리고, Codex 리뷰어한테 검토 요청 메일 보내줘."
      },
      turn: {
        title: "도구 8개",
        sub: "스폰 1 · 메일 3건 · 42s",
        tokens: "18.4k",
        time: "08:42",
        status: "ok",
        rows: [
          {
            type: "spawn",
            action: "spawn",
            harness: "claude",
            label: "diff-auditor",
            state: "ended",
            time: "08:41",
            tool: "agent.spawn",
            args: "role=\"Diff Auditor\" harness=claude",
            snippet: "변경된 토큰 갱신 핸들러 정적 감사 완료 (문제 0건)"
          },
          {
            type: "mail",
            action: "send",
            harness: "codex",
            label: "codex-reviewer",
            state: "send",
            time: "08:41",
            snippet: "token-refresh PR #412 코드 리뷰 요청 전송"
          },
          {
            type: "mail",
            action: "recv",
            harness: "claude",
            label: "diff-auditor (자식 보고)",
            state: "recv",
            time: "08:42",
            snippet: "diff-auditor 작업 종료 보고 수신 · 감사 PASS"
          },
          {
            type: "mail",
            action: "recv",
            harness: "codex",
            label: "codex-reviewer",
            state: "recv",
            time: "08:42",
            snippet: "리뷰 착수 확인 및 초기 2건 코멘트 회신"
          }
        ]
      }
    },
    {
      id: "mail-only-turn",
      tag: "시나리오 2 · 메일 전용 턴 (스폰 0 + 수신/전송 4) & 단독 피어 메일",
      codeLabel: "mail-only",
      kind: "turn-and-mail",
      open: false,
      turn: {
        title: "도구 4개",
        sub: "스폰 0 · 메일 4건 · 14s",
        tokens: "6.2k",
        time: "08:44",
        status: "ok",
        rows: [
          {
            type: "mail",
            action: "recv",
            harness: "werk",
            label: "peer:docs-lead",
            state: "recv",
            time: "08:43",
            snippet: "API 변경 요약표 문서 반영 여부 확인 요청"
          },
          {
            type: "mail",
            action: "send",
            harness: "werk",
            label: "peer:docs-lead",
            state: "send",
            time: "08:43",
            snippet: "refreshToken 스키마 diff 경로 및 호환성 티어(T0) 회신"
          },
          {
            type: "mail",
            action: "recv",
            harness: "agy",
            label: "ui-verifier (자식 보고)",
            state: "recv",
            time: "08:44",
            snippet: "Playwright 1280×820 다크/라이트 스냅샷 통과"
          },
          {
            type: "mail",
            action: "recv",
            harness: "codex",
            label: "codex-reviewer",
            state: "recv",
            time: "08:44",
            snippet: "후속 단위 테스트 보강 확인 완료 — LGTM"
          }
        ]
      },
      standaloneMail: {
        action: "recv",
        harness: "werk",
        label: "peer:release-lead",
        state: "recv",
        time: "08:45",
        snippet: "develop 병합 준비 완료 시 머지 큐 알림 부탁드립니다."
      }
    },
    {
      id: "multi-spawn-turn",
      tag: "시나리오 3 · 다중 스폰 + 오버플로 (+N) + 메일 2건",
      codeLabel: "4 spawns (+2) + 2 mail",
      kind: "turn",
      open: false,
      turn: {
        title: "도구 19개",
        sub: "스폰 4 · 메일 2건 · 1m 28s",
        tokens: "44.1k",
        time: "08:47",
        status: "ok",
        rows: [
          {
            type: "spawn",
            action: "spawn",
            harness: "codex",
            label: "unit-tester",
            state: "ended",
            time: "08:45",
            tool: "agent.spawn",
            args: "role=\"Unit Tester\" harness=codex",
            snippet: "go test ./internal/wsauth/... 48/48 통과"
          },
          {
            type: "spawn",
            action: "spawn",
            harness: "agy",
            label: "browser-e2e",
            state: "ended",
            time: "08:46",
            tool: "agent.spawn",
            args: "role=\"Browser E2E\" harness=agy",
            snippet: "Chromium OAuth 리다이렉트 시나리오 6/6 통과"
          },
          {
            type: "spawn",
            action: "spawn",
            harness: "claude",
            label: "security-check",
            state: "ended",
            time: "08:46",
            tool: "agent.spawn",
            args: "role=\"Security Auditor\" harness=claude",
            snippet: "CSRF · 쿠키 SameSite 검사 완료"
          },
          {
            type: "spawn",
            action: "spawn",
            harness: "werk",
            label: "i18n-sync",
            state: "ended",
            time: "08:46",
            tool: "agent.spawn",
            args: "role=\"i18n Sync\" harness=werk",
            snippet: "11개 로케일 키 누락 없음 확인"
          },
          {
            type: "mail",
            action: "recv",
            harness: "codex",
            label: "unit-tester (자식 보고)",
            state: "recv",
            time: "08:47",
            snippet: "테스트 커버리지 94.2% 리포트 수신"
          },
          {
            type: "mail",
            action: "send",
            harness: "werk",
            label: "peer:release-lead",
            state: "send",
            time: "08:47",
            snippet: "검증 4종 완료 보고 및 병합 승인 대기"
          }
        ]
      }
    },
    {
      id: "live-vs-ended-turn",
      tag: "시나리오 4 · 실시간 실행 중(Live) vs 종료 스폰 + 자식 응답 메일 (펼침 상태)",
      codeLabel: "live vs ended + child mail",
      kind: "turn",
      open: true,
      turn: {
        title: "도구 6개 · 실행 중",
        sub: "라이브 스폰 2 · 종료 1 · 메일 1건",
        tokens: "12.9k",
        time: "08:50",
        status: "live",
        rows: [
          {
            type: "spawn",
            action: "spawn",
            harness: "codex",
            label: "perf-bench",
            state: "thinking",
            time: "08:49",
            tool: "agent.spawn",
            args: "role=\"Perf Bench\" harness=codex",
            snippet: "토큰 캐시 P99 지연 측정 실행 중…"
          },
          {
            type: "spawn",
            action: "spawn",
            harness: "agy",
            label: "ui-gate",
            state: "permission",
            time: "08:49",
            tool: "agent.spawn",
            args: "role=\"UI Gate\" harness=agy",
            snippet: "로컬 Playwright 헤드리스 실행 승인 대기 중"
          },
          {
            type: "spawn",
            action: "spawn",
            harness: "claude",
            label: "schema-lint",
            state: "ended",
            time: "08:48",
            tool: "agent.spawn",
            args: "role=\"Schema Lint\" harness=claude",
            snippet: "config-manifest 스키마 무결성 검증 종료"
          },
          {
            type: "mail",
            action: "recv",
            harness: "claude",
            label: "schema-lint (자식 보고)",
            state: "recv",
            time: "08:49",
            snippet: "schema-lint 완료 메일 수신 — 경고 0건"
          }
        ]
      },
      leadMsg: {
        author: "auth-refactor-lead",
        time: "08:50",
        html: "<p><code>schema-lint</code> 종료 보고까지 수신했습니다. 현재 <code>perf-bench</code>(Codex)가 벤치마크를 실행 중이고, <code>ui-gate</code>(AGY)는 실행 승인을 대기하고 있습니다.</p>"
      }
    },
    {
      id: "failed-turn",
      tag: "시나리오 5 · 실패한 스폰 + 메일 알림",
      codeLabel: "failed spawn + mail",
      kind: "turn",
      open: false,
      turn: {
        title: "도구 3개",
        sub: "실패 1건 · 메일 1건 · 9s",
        tokens: "2.1k",
        time: "08:52",
        status: "fail",
        rows: [
          {
            type: "spawn",
            action: "fail",
            harness: "pi",
            label: "legacy-probe",
            state: "failed",
            time: "08:51",
            tool: "agent.spawn",
            args: "role=\"Legacy Probe\" harness=pi",
            snippet: "워크트리 잠금 충돌로 하위 에이전트 기동 실패"
          },
          {
            type: "mail",
            action: "recv",
            harness: "werk",
            label: "peer:main-lead",
            state: "recv",
            time: "08:52",
            snippet: "잠금 해제 완료 — 재시도 가능 안내 수신"
          }
        ]
      }
    }
  ];

  var COMPARE_SCENARIO_IDS = ["mixed-turn", "mail-only-turn", "multi-spawn-turn", "live-vs-ended-turn"];

  var state = {
    variant: "a",
    density: "standard",
    theme: "dark",
    compare: false,
    openState: {
      "mixed-turn": false,
      "mail-only-turn": false,
      "multi-spawn-turn": false,
      "live-vs-ended-turn": true,
      "failed-turn": false
    }
  };

  var metaMap = new WeakMap();
  var popEl = null;
  var popOwner = null;
  var popPinned = false;
  var popHideTimer = 0;

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function svgUse(id, cls) {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    if (cls) svg.setAttribute("class", cls);
    svg.setAttribute("aria-hidden", "true");
    var use = document.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", "#" + id);
    svg.appendChild(use);
    return svg;
  }

  function harnessCode(h) {
    if (!h) return "??";
    return HARNESS_CODE[h] || h.slice(0, 2).toUpperCase();
  }

  function harnessName(h) {
    if (!h) return "에이전트";
    return HARNESS_NAME[h] || h;
  }

  function summarizeRows(rows) {
    var spawns = [];
    var mails = [];
    rows.forEach(function (r) {
      if (r.type === "spawn") spawns.push(r);
      else mails.push(r);
    });
    var visibleSpawns = spawns.length <= 2 ? spawns : spawns.slice(0, 2);
    var spawnOverflow = spawns.length > 2 ? spawns.length - 2 : 0;
    var recvCount = mails.filter(function (m) { return m.action === "recv"; }).length;
    var sendCount = mails.filter(function (m) { return m.action === "send"; }).length;
    return {
      events: rows,
      spawns: spawns,
      visibleSpawns: visibleSpawns,
      spawnOverflow: spawnOverflow,
      mails: mails,
      recvCount: recvCount,
      sendCount: sendCount
    };
  }

  function renderMailIconForVariant(ev, variant) {
    var dir = ev.action === "send" ? "send" : "recv";
    if (variant === "a") {
      var wrapA = el("span", "d-mail-a " + dir);
      wrapA.appendChild(svgUse(dir === "send" ? "m-a-send" : "m-a-recv"));
      return wrapA;
    }
    if (variant === "b") {
      var wrapB = el("span", "d-mail-b " + dir);
      wrapB.appendChild(svgUse(dir === "send" ? "m-b-send" : "m-b-recv"));
      var dot = el("span", "d-mail-b-dot");
      if (ev.harness) dot.setAttribute("data-h", ev.harness);
      wrapB.appendChild(dot);
      return wrapB;
    }
    // Option C single micro-pill
    var pill = el("span", "d-mail-c " + dir);
    pill.appendChild(svgUse(dir === "send" ? "m-c-send" : "m-c-recv"));
    pill.appendChild(document.createTextNode("1"));
    return pill;
  }

  function buildClusterButton(sum, variant, targetDetails) {
    var btn = el("button", "d-edge-cluster");
    btn.type = "button";
    btn.setAttribute("aria-haspopup", "dialog");
    btn.setAttribute("aria-expanded", "false");
    var ariaParts = [];
    if (sum.spawns.length) ariaParts.push("스폰 " + sum.spawns.length + "개");
    if (sum.mails.length) ariaParts.push("메일 " + sum.mails.length + "건");
    btn.setAttribute("aria-label", "서브에이전트 및 메일 활동: " + ariaParts.join(", "));

    // 1. Strict 24px Rounded-Square Spawn Badges ONLY
    if (sum.visibleSpawns.length) {
      var spawnRow = el("span", "d-edge-spawn-row" +
        (sum.visibleSpawns.length === 2 ? " pair" : "") +
        (sum.spawnOverflow > 0 ? " stacked" : ""));
      sum.visibleSpawns.forEach(function (sp) {
        var b = el("span", "d-edge-spawn-badge", harnessCode(sp.harness));
        if (sp.harness) b.setAttribute("data-h", sp.harness);
        if (sp.state && sp.state !== "idle") b.setAttribute("data-state", sp.state);
        spawnRow.appendChild(b);
      });
      if (sum.spawnOverflow > 0) {
        spawnRow.appendChild(el("span", "d-edge-plus", "+" + sum.spawnOverflow));
      }
      btn.appendChild(spawnRow);
    }

    // 2. Smaller Mailbox Send / Receive Icons ONLY
    if (sum.mails.length) {
      var mailGroup = el("span", "d-edge-mail-group" + (variant === "c" ? " opt-c" : ""));
      if (variant === "c") {
        if (sum.recvCount > 0) {
          var recvPill = el("span", "d-mail-c recv");
          recvPill.appendChild(svgUse("m-c-recv"));
          recvPill.appendChild(document.createTextNode(String(sum.recvCount)));
          mailGroup.appendChild(recvPill);
        }
        if (sum.sendCount > 0) {
          var sendPill = el("span", "d-mail-c send");
          sendPill.appendChild(svgUse("m-c-send"));
          sendPill.appendChild(document.createTextNode(String(sum.sendCount)));
          mailGroup.appendChild(sendPill);
        }
      } else {
        var isCompact = state.density === "compact";
        var maxVisibleMails = isCompact
          ? (sum.mails.length > 2 ? 1 : 2)
          : (sum.mails.length > 3 ? 2 : 3);
        var visMails = sum.mails.slice(0, maxVisibleMails);
        visMails.forEach(function (m) {
          mailGroup.appendChild(renderMailIconForVariant(m, variant));
        });
        if (sum.mails.length > maxVisibleMails) {
          mailGroup.appendChild(el("span", "d-mail-more", "+" + (sum.mails.length - maxVisibleMails)));
        }
      }
      btn.appendChild(mailGroup);
    }

    metaMap.set(btn, { sum: sum, variant: variant, targetDetails: targetDetails || null });

    btn.addEventListener("mouseenter", function () {
      if (popPinned && popOwner && popOwner !== btn) return;
      showPopover(btn, false);
    });
    btn.addEventListener("mouseleave", function () {
      if (!popPinned && popOwner === btn) scheduleHidePopover();
    });
    btn.addEventListener("focus", function () {
      if (!popPinned) showPopover(btn, false);
    });
    btn.addEventListener("blur", function (e) {
      if (popEl && e.relatedTarget && popEl.contains(e.relatedTarget)) return;
      if (!popPinned) scheduleHidePopover();
    });
    btn.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      if (popPinned && popOwner === btn) {
        hidePopover();
      } else {
        showPopover(btn, true);
      }
    });

    return btn;
  }

  function createSiblingAnchor(sum, variant, targetDetails) {
    var sib = el("div", "d-edge-anchor d-edge-sibling");
    sib.setAttribute("data-edge-anchor", "1");
    var pin = el("div", "d-edge-sibling-pin");
    pin.appendChild(buildClusterButton(sum, variant, targetDetails));
    sib.appendChild(pin);
    return sib;
  }

  function createStickyTrack(sum, variant) {
    var track = el("div", "d-edge-track");
    track.setAttribute("data-edge-track", "1");
    var sticky = el("div", "d-edge-sticky");
    sticky.appendChild(buildClusterButton(sum, variant, null));
    track.appendChild(sticky);
    return track;
  }

  function renderScenarioInto(container, sc, variant, isCompareCol) {
    if (!isCompareCol && sc.tag) {
      var scTag = el("div", "mk-sc-tag");
      scTag.appendChild(el("span", null, sc.tag));
      scTag.appendChild(el("code", null, sc.codeLabel));
      container.appendChild(scTag);
    }

    if (!isCompareCol && sc.userMsg) {
      var umsg = el("div", "msg user");
      var umh = el("div", "mh");
      umh.appendChild(el("b", null, sc.userMsg.author));
      umh.appendChild(el("span", null, sc.userMsg.time));
      umsg.appendChild(umh);
      umsg.appendChild(el("div", "bub", sc.userMsg.text));
      container.appendChild(umsg);
    }

    if (sc.turn) {
      var isOpen = isCompareCol ? sc.id === "live-vs-ended-turn" : !!state.openState[sc.id];
      var det = el("details", "d-turn" +
        (sc.turn.status === "fail" ? " d-turn-has-fail" : "") +
        (sc.turn.status === "live" ? " d-turn-live" : ""));
      det.setAttribute("data-sc-id", sc.id);
      if (isOpen) det.open = true;

      var summary = el("summary", "conv-row d-turn-sum");
      var ico = el("span", "d-turn-ico");
      ico.appendChild(svgUse(sc.turn.status === "fail" ? "i-x" : "i-check", "i"));
      summary.appendChild(ico);

      var main = el("span", "d-turn-main");
      main.appendChild(el("span", "d-turn-count", sc.turn.title));
      main.appendChild(el("span", "d-turn-dot", "·"));
      main.appendChild(el("span", sc.turn.status === "fail" ? "d-turn-fails" : "d-turn-sub", sc.turn.sub));
      if (!isCompareCol) {
        main.appendChild(el("span", "d-turn-tok", sc.turn.tokens));
      }
      summary.appendChild(main);
      summary.appendChild(el("span", "row-time", sc.turn.time));
      var chev = el("span", "row-chevron");
      chev.appendChild(svgUse("i-chev", "i"));
      summary.appendChild(chev);
      det.appendChild(summary);

      // Drawer rows
      var drawer = el("div", "d-turn-drawer");
      var spawns = sc.turn.rows.filter(function (r) { return r.type === "spawn"; });
      var mails = sc.turn.rows.filter(function (r) { return r.type === "mail"; });

      if (spawns.length) {
        var ul = el("ul", "au-list");
        spawns.forEach(function (sp) {
          var li = el("li", "au-li d-edge-host");
          if (isOpen) {
            li.appendChild(createStickyTrack(summarizeRows([sp]), variant));
          }
          var rowCls = "au-row" +
            (sp.state === "thinking" || sp.state === "tool" ? " live" : "") +
            (sp.state === "permission" ? " perm" : "") +
            (sp.state === "failed" ? " fail" : "");
          var row = el("div", rowCls);
          row.appendChild(el("span", "au-mk", sp.state === "failed" ? "×" : sp.state === "ended" ? "✓" : "●"));
          var body = el("span", "au-body");
          body.appendChild(el("span", "au-tool", sp.tool || "agent.spawn"));
          body.appendChild(el("span", "au-args", sp.args || sp.label));
          row.appendChild(body);
          var chipCls = "au-state-chip " + (sp.state === "thinking" || sp.state === "tool" ? "live" : sp.state === "permission" ? "perm" : sp.state === "failed" ? "fail" : "ended");
          row.appendChild(el("span", chipCls, STATE_LABELS[sp.state] || sp.state));
          li.appendChild(row);
          ul.appendChild(li);
        });
        drawer.appendChild(ul);
      }

      mails.forEach(function (m) {
        var gap = el("div", "d-turn-mail-gap d-edge-host");
        if (isOpen) {
          gap.appendChild(createStickyTrack(summarizeRows([m]), variant));
        }
        var ml = el("div", "mailline " + m.action);
        ml.appendChild(el("span", "arr", m.action === "send" ? "↗" : "↙"));
        var mc = el("span", "mcontent");
        mc.appendChild(el("span", "mpeer", m.label));
        if (!isCompareCol) mc.appendChild(el("span", "mfirst", m.snippet));
        ml.appendChild(mc);
        ml.appendChild(el("span", "row-time", m.time));
        gap.appendChild(ml);
        drawer.appendChild(gap);
      });

      det.appendChild(drawer);

      if (!isOpen) {
        container.appendChild(createSiblingAnchor(summarizeRows(sc.turn.rows), variant, det));
      }

      det.addEventListener("toggle", function () {
        if (isCompareCol) return;
        if (det.open === !!state.openState[sc.id]) return;
        state.openState[sc.id] = det.open;
        renderAll();
      });

      container.appendChild(det);
    }

    if (!isCompareCol && sc.standaloneMail) {
      var sm = sc.standaloneMail;
      var card = el("div", "mailline standalone d-edge-host " + sm.action);
      card.appendChild(createStickyTrack(summarizeRows([sm]), variant));
      card.appendChild(el("span", "arr", sm.action === "send" ? "↗" : "↙"));
      var smc = el("span", "mcontent");
      smc.appendChild(el("span", "mpeer", sm.label));
      smc.appendChild(el("span", "mfirst", sm.snippet));
      card.appendChild(smc);
      card.appendChild(el("span", "row-time", sm.time));
      container.appendChild(card);
    }

    if (!isCompareCol && sc.leadMsg) {
      var lmsg = el("div", "msg fromlead");
      var lmh = el("div", "mh");
      lmh.appendChild(el("b", null, sc.leadMsg.author));
      lmh.appendChild(el("span", null, sc.leadMsg.time));
      lmsg.appendChild(lmh);
      var lbub = el("div", "bub");
      lbub.innerHTML = sc.leadMsg.html;
      lmsg.appendChild(lbub);
      container.appendChild(lmsg);
    }
  }

  function renderMainPane() {
    var spec = document.getElementById("mk-spec-summary");
    var info = VARIANT_INFO[state.variant];
    spec.textContent = "";
    spec.appendChild(el("span", "mk-spec-pill", info.pill));
    spec.appendChild(el("span", "mk-spec-desc", info.desc));

    var centries = document.getElementById("centries-main");
    centries.textContent = "";
    SCENARIOS.forEach(function (sc) {
      renderScenarioInto(centries, sc, state.variant, false);
    });

    var expandBtn = document.getElementById("mk-expand-all");
    var allOpen = SCENARIOS.every(function (s) { return !s.turn || state.openState[s.id]; });
    expandBtn.textContent = allOpen ? "모든 턴 접기" : "모든 턴 펼치기";
  }

  function renderCompareGrid() {
    var grid = document.getElementById("mk-compare-grid");
    grid.textContent = "";
    var defs = [
      { id: "a", title: "A안 · 소형 방향 아이콘", badge: "추천", sub: "24px 스폰 스퀘어 + 16px 원형 방향 아이콘" },
      { id: "b", title: "B안 · 미니 봉투 + 도트", badge: "식별형", sub: "24px 스폰 스퀘어 + 18×16px 봉투 + 5px 도트" },
      { id: "c", title: "C안 · 2단 메일 카운트 필", badge: "압축형", sub: "24px 스폰 스퀘어 + ↙N / ↗M 카운트 필" }
    ];

    var compareList = SCENARIOS.filter(function (s) { return COMPARE_SCENARIO_IDS.indexOf(s.id) !== -1; });

    defs.forEach(function (col) {
      var card = el("div", "mk-col-card");
      var hd = el("div", "mk-col-head");
      var tr = el("div", "mk-col-title-row");
      tr.appendChild(el("span", "mk-col-title", col.title));
      tr.appendChild(el("span", "mk-col-badge", col.badge));
      hd.appendChild(tr);
      hd.appendChild(el("div", "mk-col-sub", col.sub));
      card.appendChild(hd);

      var convo = el("div", "mk-col-convo");
      var conv = el("div", "conv");
      compareList.forEach(function (sc) {
        renderScenarioInto(conv, sc, col.id, true);
      });
      convo.appendChild(conv);
      card.appendChild(convo);
      grid.appendChild(card);
    });
  }

  function renderAll() {
    hidePopover();
    var root = document.documentElement;
    root.setAttribute("data-theme", state.theme);
    root.setAttribute("data-variant", state.variant);
    root.setAttribute("data-density", state.density);
    root.setAttribute("data-view", state.compare ? "compare" : "pane");

    document.querySelectorAll("[data-variant-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-variant-btn") === state.variant && !state.compare));
    });
    document.querySelectorAll("[data-density-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-density-btn") === state.density));
    });
    document.querySelectorAll("[data-theme-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-theme-btn") === state.theme));
    });
    document.getElementById("mk-compare-btn").setAttribute("aria-pressed", String(state.compare));

    var paneView = document.getElementById("mk-pane-view");
    var compareView = document.getElementById("mk-compare-view");
    if (state.compare) {
      paneView.hidden = true;
      compareView.hidden = false;
      renderCompareGrid();
    } else {
      compareView.hidden = true;
      paneView.hidden = false;
      renderMainPane();
    }
  }

  // ===== Fixed Body-Portal Hover / Click Popover =====
  function ensurePopover() {
    if (popEl) return popEl;
    popEl = document.getElementById("edge-badge-popover");
    popEl.addEventListener("mouseenter", function () {
      if (popHideTimer) { clearTimeout(popHideTimer); popHideTimer = 0; }
    });
    popEl.addEventListener("mouseleave", function () {
      if (!popPinned) scheduleHidePopover();
    });
    return popEl;
  }

  function positionPopover(pop, anchor) {
    if (!pop || !anchor) return;
    var r = anchor.getBoundingClientRect();
    var vw = window.innerWidth;
    var vh = window.innerHeight;
    var pw = pop.offsetWidth || 340;
    var ph = pop.offsetHeight || 200;
    var left = Math.min(Math.max(12, r.right + 10), Math.max(12, vw - pw - 12));
    var top = Math.min(Math.max(12, r.top - 8), Math.max(12, vh - ph - 12));
    pop.style.left = Math.round(left) + "px";
    pop.style.top = Math.round(top) + "px";
  }

  function hidePopover() {
    if (popHideTimer) { clearTimeout(popHideTimer); popHideTimer = 0; }
    if (popOwner) popOwner.setAttribute("aria-expanded", "false");
    popOwner = null;
    popPinned = false;
    if (popEl) popEl.hidden = true;
  }

  function scheduleHidePopover() {
    if (popHideTimer) clearTimeout(popHideTimer);
    popHideTimer = setTimeout(function () {
      popHideTimer = 0;
      if (!popPinned) hidePopover();
    }, 160);
  }

  function showPopover(btn, pinned) {
    if (popHideTimer) { clearTimeout(popHideTimer); popHideTimer = 0; }
    var meta = metaMap.get(btn);
    if (!meta || !meta.sum || !meta.sum.events.length) return;
    var pop = ensurePopover();
    if (popOwner && popOwner !== btn) popOwner.setAttribute("aria-expanded", "false");
    popOwner = btn;
    if (pinned) popPinned = true;
    btn.setAttribute("aria-expanded", "true");

    var sum = meta.sum;
    var variant = meta.variant;
    pop.textContent = "";

    var hd = el("div", "d-edge-pop-hd");
    hd.appendChild(el("span", null, "서브에이전트 · 메일 활동"));
    var scopeParts = [];
    if (sum.spawns.length) scopeParts.push("스폰 " + sum.spawns.length);
    if (sum.mails.length) scopeParts.push("메일 " + sum.mails.length);
    hd.appendChild(el("span", "d-edge-pop-scope", scopeParts.join(" · ") || ("이벤트 " + sum.events.length + "건")));
    pop.appendChild(hd);

    var list = el("div", "d-edge-pop-list");
    sum.events.forEach(function (ev) {
      var item = el("button", "d-edge-pop-item");
      item.type = "button";

      var icoSlot = el("span", "d-edge-pop-ico");
      if (ev.type === "spawn") {
        var b = el("span", "d-edge-spawn-badge", harnessCode(ev.harness));
        if (ev.harness) b.setAttribute("data-h", ev.harness);
        if (ev.state) b.setAttribute("data-state", ev.state);
        icoSlot.appendChild(b);
      } else {
        icoSlot.appendChild(renderMailIconForVariant(ev, variant));
      }
      item.appendChild(icoSlot);

      var main = el("span", "d-edge-pop-main");
      var r1 = el("span", "d-edge-pop-r1");
      var actLabel = ev.action === "spawn" ? "스폰" : ev.action === "fail" ? "실패" : ev.action === "send" ? "전송" : "수신";
      var pill = el("span", "d-edge-pop-pill", actLabel);
      pill.setAttribute("data-act", ev.action);
      r1.appendChild(pill);
      r1.appendChild(el("span", "d-edge-pop-name", ev.label));
      var st = STATE_LABELS[ev.state] || ev.state;
      if (ev.time) st = st + " · " + ev.time;
      r1.appendChild(el("span", "d-edge-pop-state", st));
      main.appendChild(r1);

      var sub = ev.snippet || harnessName(ev.harness);
      main.appendChild(el("span", "d-edge-pop-r2", sub));
      item.appendChild(main);

      if (meta.targetDetails) {
        item.addEventListener("click", function (e) {
          e.preventDefault();
          e.stopPropagation();
          var scId = meta.targetDetails.getAttribute("data-sc-id");
          if (scId) state.openState[scId] = true;
          hidePopover();
          renderAll();
        });
      }

      list.appendChild(item);
    });
    pop.appendChild(list);

    var foot = el("div", "d-edge-pop-foot");
    foot.appendChild(el("span", null, meta.targetDetails ? "항목을 클릭해 턴 펼치기" : "스폰은 24px 풀 배지 · 메일은 소형 아이콘으로 구분"));
    foot.appendChild(el("span", null, variant.toUpperCase() + "안"));
    pop.appendChild(foot);

    pop.hidden = false;
    positionPopover(pop, btn);
  }

  function bindControls() {
    document.querySelectorAll("[data-variant-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        state.variant = btn.getAttribute("data-variant-btn");
        state.compare = false;
        renderAll();
      });
    });

    document.getElementById("mk-compare-btn").addEventListener("click", function () {
      state.compare = !state.compare;
      renderAll();
    });

    document.querySelectorAll("[data-density-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        state.density = btn.getAttribute("data-density-btn");
        renderAll();
      });
    });

    document.querySelectorAll("[data-theme-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        state.theme = btn.getAttribute("data-theme-btn");
        renderAll();
      });
    });

    document.getElementById("mk-expand-all").addEventListener("click", function () {
      var allOpen = SCENARIOS.every(function (s) { return !s.turn || state.openState[s.id]; });
      SCENARIOS.forEach(function (s) {
        if (s.turn) state.openState[s.id] = !allOpen;
      });
      renderAll();
    });

    var convoMain = document.getElementById("convo-main");
    var jumpBtn = document.getElementById("jump-btn");
    if (convoMain && jumpBtn) {
      var syncJump = function () {
        jumpBtn.hidden = convoMain.scrollTop < 24;
      };
      convoMain.addEventListener("scroll", syncJump, { passive: true });
      jumpBtn.addEventListener("click", function () {
        convoMain.scrollTo({ top: 0, behavior: "smooth" });
      });
      syncJump();
    }

    document.addEventListener("pointerdown", function (e) {
      if (!popEl || popEl.hidden) return;
      if (popEl.contains(e.target)) return;
      if (popOwner && popOwner.contains(e.target)) return;
      hidePopover();
    });

    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && popEl && !popEl.hidden) hidePopover();
    });

    window.addEventListener("resize", function () {
      if (popEl && !popEl.hidden && popOwner) positionPopover(popEl, popOwner);
    });
  }

  bindControls();
  renderAll();
})();
