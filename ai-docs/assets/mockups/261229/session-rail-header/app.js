(function () {
  "use strict";

  var HOLD_DURATION_MS = 1000;

  // Generic synthetic fixture data — zero proprietary/company names.
  var WORKSPACES = [
    {
      id: "ws-scratch",
      name: "단발성",
      path: "D:\\Workspace\\scratch-notes",
      repo: false,
      live: 0,
      approvals: 0,
      archived: 2,
      deleted: 1,
      collapsed: false,
      sessions: []
    },
    {
      id: "ws-lab",
      name: "실험실 메모",
      path: "D:\\Workspace\\experiments\\long-folder-name",
      repo: false,
      live: 2,
      approvals: 1,
      archived: 0,
      deleted: 0,
      collapsed: false,
      sessions: [
        {
          id: "sess-lab-1",
          harness: "claude",
          label: "레이아웃 토큰 점검",
          when: "2분 전",
          perm: true,
          msg: "exec_shell 승인 대기 중"
        },
        {
          id: "sess-lab-2",
          harness: "agy",
          label: "메모 정리",
          when: "14분 전",
          msg: "체크리스트 항목을 정리했습니다."
        }
      ]
    },
    {
      id: "ws-devenv",
      name: "devenv",
      path: "D:\\Workspace\\Repos\\devenv",
      repo: true,
      live: 3,
      approvals: 0,
      archived: 4,
      deleted: 6,
      collapsed: false,
      worktrees: [
        {
          id: "wt-develop",
          branch: "develop",
          folder: "루트",
          root: true,
          changes: "±3",
          collapsed: false,
          subagents: 0,
          running: true,
          sessions: [
            {
              id: "sess-dev-1",
              harness: "agy",
              label: "버튼 상태 검토",
              when: "방금",
              cur: true,
              working: true,
              msg: "호버 오버레이 그라디언트 확인 중..."
            },
            {
              id: "sess-dev-2",
              harness: "codex",
              label: "브랜치 동작 확인",
              when: "8분 전",
              msg: "접힌 상태 롤업 배지와 통일 완료"
            }
          ]
        },
        {
          id: "wt-ui-polish",
          branch: "impl/ui-polish",
          folder: "ui-polish",
          root: false,
          changes: "±1",
          collapsed: true,
          subagents: 2,
          running: true,
          sessions: [
            {
              id: "sess-dev-3",
              harness: "werk",
              label: "간격 미세 조정",
              when: "21분 전",
              msg: "좁은 폭(220px) ellipsis 검증"
            }
          ]
        }
      ]
    },
    {
      id: "ws-drafts",
      name: "문서 초안",
      path: "D:\\Workspace\\drafts",
      repo: false,
      live: 2,
      approvals: 0,
      archived: 1,
      deleted: 0,
      collapsed: true,
      sessions: [
        {
          id: "sess-draft-1",
          harness: "claude",
          label: "문서 요약",
          when: "1시간 전",
          msg: "핵심 변경점을 세 줄로 요약했습니다."
        },
        {
          id: "sess-draft-2",
          harness: "agy",
          label: "초안 다듬기",
          when: "2시간 전",
          msg: "한국어 문구 자연스럽게 수정 완료"
        }
      ]
    }
  ];

  var UNREGISTERED = {
    open: false,
    items: [
      {
        name: "예제-스크립트",
        parent: "D:\\Workspace\\sandbox",
        count: 1
      }
    ]
  };

  var state = {
    theme: "dark",
    railWidth: 260,
    forceHover: false,
    touchSim: false,
    colHover: "a",
    plainOrder: "a",
    activeSettingsWsId: null,
    hiddenIds: {}
  };

  var openMenu = null; // { el, wsId, trigger, bar, variant }
  var toastTimer = null;
  var holdState = null;

  var root = document.documentElement;
  var railBeforeEl = document.getElementById("rail-before");
  var railAfterEl = document.getElementById("rail-after");
  var toastHost = document.getElementById("toast-host");
  var restoreAllBtn = document.getElementById("restore-all-btn");
  var restoreAllLabel = document.getElementById("restore-all-label");

  function mk(tag, cls, text) {
    var el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    return el;
  }

  function svgIcon(name, cls) {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", cls ? "i " + cls : "i");
    svg.setAttribute("aria-hidden", "true");
    var use = document.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", "#i-" + name);
    svg.appendChild(use);
    return svg;
  }

  function makeHoldRing() {
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "hold-ring");
    svg.setAttribute("viewBox", "0 0 20 20");
    svg.setAttribute("aria-hidden", "true");
    var c = document.createElementNS("http://www.w3.org/2000/svg", "circle");
    c.setAttribute("cx", "10");
    c.setAttribute("cy", "10");
    c.setAttribute("r", "9");
    svg.appendChild(c);
    return svg;
  }

  function showToast(message, options) {
    clearTimeout(toastTimer);
    toastHost.textContent = "";
    var t = mk("div", "toast");
    t.appendChild(mk("span", "", message));
    if (options && options.undoLabel && typeof options.onUndo === "function") {
      var btn = mk("button", "toast-undo", options.undoLabel);
      btn.type = "button";
      btn.addEventListener("click", function () {
        options.onUndo();
        clearTimeout(toastTimer);
        toastHost.textContent = "";
      });
      t.appendChild(btn);
    }
    toastHost.appendChild(t);
    toastTimer = setTimeout(function () {
      toastHost.textContent = "";
    }, (options && options.duration) || 2600);
  }

  function copyPath(path) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      navigator.clipboard.writeText(path).then(
        function () { showToast("경로 복사됨: " + path); },
        function () { fallbackCopy(path); }
      );
      return;
    }
    fallbackCopy(path);
  }

  function fallbackCopy(path) {
    try {
      var ta = document.createElement("textarea");
      ta.value = path;
      ta.style.position = "fixed";
      ta.style.left = "-9999px";
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      ta.remove();
      showToast("경로 복사됨: " + path);
    } catch (_err) {
      showToast("복사 미리보기: " + path);
    }
  }

  function findWs(wsId) {
    for (var i = 0; i < WORKSPACES.length; i++) {
      if (WORKSPACES[i].id === wsId) return WORKSPACES[i];
    }
    return null;
  }

  function findWt(wtId) {
    for (var i = 0; i < WORKSPACES.length; i++) {
      var ws = WORKSPACES[i];
      if (!ws.worktrees) continue;
      for (var j = 0; j < ws.worktrees.length; j++) {
        if (ws.worktrees[j].id === wtId) return ws.worktrees[j];
      }
    }
    return null;
  }

  function updateRestoreButton() {
    var hiddenCount = Object.keys(state.hiddenIds).length;
    if (hiddenCount > 0) {
      restoreAllBtn.hidden = false;
      restoreAllLabel.textContent = "숨긴 항목 복원 (" + hiddenCount + ")";
    } else {
      restoreAllBtn.hidden = true;
    }
  }

  /* ===== Session Row Builder ===== */
  function buildSessionRow(s) {
    var row = mk("div", "rs" + (s.cur ? " cur" : ""));
    row.addEventListener("click", function () {
      showToast("세션 선택: " + s.label);
    });

    var s1 = mk("div", "s1");
    var hb = mk("span", "hb" + (s.perm ? " perm" : s.working ? " run" : ""));
    hb.setAttribute("data-h", s.harness);
    var abbr = { claude: "Cl", agy: "Ag", codex: "Co", werk: "Wk" }[s.harness] || "??";
    hb.textContent = abbr;
    s1.appendChild(hb);
    s1.appendChild(mk("span", "rid", s.label));
    if (s.perm) {
      var pchip = mk("span", "chip perm");
      pchip.appendChild(svgIcon("lock"));
      pchip.appendChild(document.createTextNode("승인"));
      s1.appendChild(pchip);
    }
    s1.appendChild(mk("span", "when", s.when));
    row.appendChild(s1);

    if (s.msg) {
      var s2 = mk("span", "s2" + (s.perm ? " ap" : ""));
      if (s.perm) {
        s2.appendChild(mk("b", "who", "권한"));
        s2.appendChild(document.createTextNode(s.msg));
      } else {
        s2.textContent = s.msg;
      }
      row.appendChild(s2);
    }
    return row;
  }

  /* ===== Worktree Branch Sub-Row Builder (Unchanged Between Before & After) ===== */
  function buildWorktree(wt) {
    var wrap = mk("div", "rwt" + (wt.collapsed ? " wtcol" : ""));
    wrap.setAttribute("data-wt", wt.id);

    var hd = mk("div", "wthd");
    hd.tabIndex = 0;
    hd.setAttribute("role", "button");
    hd.setAttribute("aria-expanded", wt.collapsed ? "false" : "true");
    hd.title = wt.branch + " · " + wt.folder;

    var tog = mk("button", "wthd-tog");
    tog.type = "button";
    tog.setAttribute("aria-label", wt.collapsed ? "브랜치 펼치기" : "브랜치 접기");
    tog.appendChild(svgIcon("chev"));
    hd.appendChild(tog);

    hd.appendChild(svgIcon("branch"));
    var lbl = mk("span", "wt-label");
    lbl.appendChild(mk("span", "br", wt.branch));
    if (wt.root) {
      var rootIco = mk("span", "wtroot");
      rootIco.appendChild(svgIcon("repo"));
      lbl.appendChild(rootIco);
    }
    lbl.appendChild(mk("span", "wf", "· " + wt.folder));
    hd.appendChild(lbl);

    hd.appendChild(mk("span", "d-wtspace"));

    var btnNew = mk("button", "rnew");
    btnNew.type = "button";
    btnNew.title = wt.branch + "에 새 세션";
    btnNew.setAttribute("aria-label", wt.branch + "에 새 세션");
    btnNew.appendChild(svgIcon("plus"));
    btnNew.addEventListener("click", function (e) {
      e.stopPropagation();
      showToast(wt.branch + " 브랜치에서 새 세션 시작 (미리보기)");
    });
    hd.appendChild(btnNew);

    var btnPar = mk("button", "rpwt");
    btnPar.type = "button";
    btnPar.title = "병렬 워크트리 모드";
    btnPar.setAttribute("aria-label", "병렬 워크트리 모드");
    btnPar.appendChild(svgIcon("parallel"));
    btnPar.addEventListener("click", function (e) {
      e.stopPropagation();
      showToast("병렬 워크트리 모드 토글 (미리보기)");
    });
    hd.appendChild(btnPar);

    var rollup = mk("span", "wt-rollup");
    rollup.appendChild(mk("span", "wt-rollup-cnt", String(wt.sessions.length)));
    if (wt.running) rollup.appendChild(mk("span", "wt-rollup-run"));
    if (wt.subagents > 0) {
      var sbn = mk("span", "wt-rollup-sbn");
      sbn.appendChild(svgIcon("robot"));
      sbn.appendChild(document.createTextNode(String(wt.subagents)));
      rollup.appendChild(sbn);
    }
    hd.appendChild(rollup);

    if (wt.changes) hd.appendChild(mk("span", "gs", wt.changes));

    function toggleWt() {
      wt.collapsed = !wt.collapsed;
      renderRails();
    }

    hd.addEventListener("click", function (e) {
      if (e.target.closest(".rnew, .rpwt")) return;
      toggleWt();
    });
    hd.addEventListener("keydown", function (e) {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        toggleWt();
      }
    });

    wrap.appendChild(hd);

    var box = mk("div", "rsessions");
    wt.sessions.forEach(function (s) {
      box.appendChild(buildSessionRow(s));
    });
    wrap.appendChild(box);
    return wrap;
  }

  /* ===== 1-second Hold-to-Hide Handler for '×' Button ===== */
  function clearHoldVisual() {
    if (!holdState) return;
    clearTimeout(holdState.timer);
    if (holdState.el) {
      holdState.el.classList.remove("d-hold-active", "d-hold-ready");
    }
    holdState = null;
  }

  function completeHide(ws) {
    state.hiddenIds[ws.id] = true;
    closeMenu(false);
    updateRestoreButton();
    renderRails();
    showToast("\"" + ws.name + "\" 워크스페이스를 숨겼습니다.", {
      undoLabel: "실행 취소",
      duration: 5000,
      onUndo: function () {
        delete state.hiddenIds[ws.id];
        updateRestoreButton();
        renderRails();
        showToast("\"" + ws.name + "\" 워크스페이스를 복원했습니다.");
      }
    });
  }

  function attachHoldToForget(btn, ws) {
    var justCompleted = false;

    var readyTimer = null;

    function startHold() {
      clearHoldVisual();
      clearTimeout(readyTimer);
      justCompleted = false;
      btn.style.setProperty("--d-hold-dur", HOLD_DURATION_MS + "ms");
      btn.classList.add("d-hold-active");
      holdState = {
        el: btn,
        wsId: ws.id,
        timer: setTimeout(function () {
          btn.classList.remove("d-hold-active");
          btn.classList.add("d-hold-ready");
          justCompleted = true;
          holdState = null;
          readyTimer = setTimeout(function () {
            btn.classList.remove("d-hold-ready");
            completeHide(ws);
          }, 90);
        }, HOLD_DURATION_MS)
      };
    }

    function cancelHold(showHint) {
      if (!holdState || holdState.el !== btn) return;
      clearHoldVisual();
      if (showHint && !justCompleted) {
        showToast("1초 길게 눌러 숨기기");
      }
    }

    btn.addEventListener("pointerdown", function (e) {
      if (e.button !== 0 && e.pointerType === "mouse") return;
      e.stopPropagation();
      startHold();
    });
    btn.addEventListener("pointerup", function (e) {
      e.stopPropagation();
      cancelHold(true);
    });
    btn.addEventListener("pointerleave", function () {
      cancelHold(false);
    });
    btn.addEventListener("pointercancel", function () {
      cancelHold(false);
    });
    btn.addEventListener("click", function (e) {
      e.stopPropagation();
      // Short keyboard click fallback (mouse already handled in pointerup)
      if (e.detail === 0 && !justCompleted) {
        showToast("1초 길게 눌러 숨기기");
      }
      justCompleted = false;
    });
    btn.addEventListener("keydown", function (e) {
      if ((e.key === " " || e.key === "Enter") && !e.repeat) {
        e.preventDefault();
        e.stopPropagation();
        startHold();
      } else if (e.key === "Escape") {
        cancelHold(false);
      }
    });
    btn.addEventListener("keyup", function (e) {
      if (e.key === " " || e.key === "Enter") {
        e.preventDefault();
        e.stopPropagation();
        cancelHold(true);
      }
    });
    btn.addEventListener("blur", function () {
      cancelHold(false);
    });
  }

  /* ===== Floating '...' Overflow Popover Menu ===== */
  function closeMenu(restoreFocus) {
    if (!openMenu) return;
    var trigger = openMenu.trigger;
    var bar = openMenu.bar;
    openMenu.el.remove();
    if (trigger) trigger.setAttribute("aria-expanded", "false");
    if (bar) bar.classList.remove("menu-open");
    openMenu = null;
    if (restoreFocus && trigger && document.body.contains(trigger)) {
      trigger.focus();
    }
  }

  function placeMenu(menuEl, triggerEl) {
    var tr = triggerEl.getBoundingClientRect();
    var mr = menuEl.getBoundingClientRect();
    var vw = window.innerWidth;
    var vh = window.innerHeight;
    var pad = 8;

    // Prefer below and right-aligned to the trigger button
    var left = tr.right - mr.width;
    if (left < pad) left = tr.left;
    if (left + mr.width > vw - pad) left = vw - mr.width - pad;
    if (left < pad) left = pad;

    var top = tr.bottom + 6;
    if (top + mr.height > vh - pad) {
      var above = tr.top - mr.height - 6;
      top = above >= pad ? above : Math.max(pad, vh - mr.height - pad);
    }

    menuEl.style.left = Math.round(left) + "px";
    menuEl.style.top = Math.round(top) + "px";
  }

  function openOverflowMenu(ws, triggerEl, barEl, variant) {
    if (openMenu && openMenu.wsId === ws.id && openMenu.variant === variant) {
      closeMenu(true);
      return;
    }
    closeMenu(false);

    var pop = mk("div", "rpop rmenu lmenu-pop");
    pop.setAttribute("data-ws-menu", ws.id);
    var col = mk("div", "lmenu-col-act");

    // Identity header
    var idBox = mk("div", "lmenu-id");
    var idTop = mk("div", "lmenu-id-top");
    idTop.appendChild(svgIcon(ws.repo ? "repo" : "wsfolder"));
    idTop.appendChild(mk("div", "lmenu-id-title", ws.name));
    idBox.appendChild(idTop);
    idBox.appendChild(mk("div", "lmenu-id-path", ws.path));
    col.appendChild(idBox);

    var list = mk("div", "rmlist");
    list.setAttribute("role", "menu");
    list.setAttribute("aria-label", ws.name + " 워크스페이스 메뉴");

    function addItem(opts) {
      var b = mk("button", "rmi" + (opts.empty ? " is-empty" : "") + (opts.active ? " is-active" : ""));
      b.type = "button";
      b.setAttribute("role", "menuitem");
      b.appendChild(svgIcon(opts.icon));
      b.appendChild(mk("span", "rmt", opts.label));
      if (typeof opts.count === "number") {
        b.appendChild(mk("span", "rm-cnt", String(opts.count)));
      }
      if (opts.active) {
        b.appendChild(svgIcon("check", "rm-check"));
      }
      b.addEventListener("click", function () {
        closeMenu(true);
        opts.onSelect();
      });
      list.appendChild(b);
    }

    addItem({
      icon: "archive",
      label: "보관함",
      count: ws.archived,
      empty: ws.archived === 0,
      onSelect: function () {
        showToast(
          ws.archived === 0
            ? ws.name + " · 보관함 (0) — 보관된 세션이 없습니다"
            : ws.name + " · 보관함 (" + ws.archived + ") 팝업 미리보기"
        );
      }
    });

    addItem({
      icon: "trash",
      label: "삭제된 세션",
      count: ws.deleted,
      empty: ws.deleted === 0,
      onSelect: function () {
        showToast(
          ws.deleted === 0
            ? ws.name + " · 삭제된 세션 (0) — 삭제된 세션이 없습니다"
            : ws.name + " · 삭제된 세션 (" + ws.deleted + ") 팝업 미리보기"
        );
      }
    });

    addItem({
      icon: ws.repo ? "plus" : "gitinit",
      label: ws.repo ? "워크트리 추가" : "git init 실행",
      onSelect: function () {
        showToast(ws.name + " · " + (ws.repo ? "워크트리 추가 다이얼로그 (미리보기)" : "git init 확인 다이얼로그 (미리보기)"));
      }
    });

    var isSettingsActive = state.activeSettingsWsId === ws.id;
    addItem({
      icon: "gear",
      label: "프로젝트 설정",
      active: isSettingsActive,
      onSelect: function () {
        state.activeSettingsWsId = isSettingsActive ? null : ws.id;
        renderRails();
        showToast(
          state.activeSettingsWsId
            ? "\"" + ws.name + "\" 프로젝트 설정 화면 활성화 (미리보기)"
            : "프로젝트 설정 활성 상태 해제"
        );
      }
    });

    list.appendChild(mk("div", "lmenu-divider"));

    addItem({
      icon: "folder",
      label: "폴더 열기",
      onSelect: function () {
        showToast("탐색기에서 열기: " + ws.path);
      }
    });

    addItem({
      icon: "copy",
      label: "절대 경로 복사",
      onSelect: function () {
        copyPath(ws.path);
      }
    });

    list.addEventListener("keydown", function (e) {
      if (e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
      var items = Array.prototype.slice.call(list.querySelectorAll('button[role="menuitem"]'));
      var idx = items.indexOf(document.activeElement);
      var next = -1;
      if (e.key === "ArrowDown") next = (idx + 1) % items.length;
      else if (e.key === "ArrowUp") next = (idx + items.length - 1) % items.length;
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = items.length - 1;
      else if (e.key === "Escape") {
        e.preventDefault();
        closeMenu(true);
        return;
      } else {
        return;
      }
      e.preventDefault();
      items[next].focus();
    });

    col.appendChild(list);
    pop.appendChild(col);
    document.body.appendChild(pop);

    triggerEl.setAttribute("aria-expanded", "true");
    barEl.classList.add("menu-open");
    openMenu = { el: pop, wsId: ws.id, trigger: triggerEl, bar: barEl, variant: variant };

    placeMenu(pop, triggerEl);
    var first = list.querySelector('button[role="menuitem"]');
    if (first) first.focus();
  }

  /* ===== Build Workspace Header: BEFORE (current 7-slot parity) ===== */
  function buildBeforeWsBar(ws) {
    var bar = mk("div", "wsbar");

    var tog = mk("button", "wstog");
    tog.type = "button";
    tog.setAttribute("aria-expanded", ws.collapsed ? "false" : "true");
    tog.title = ws.path;

    var wsi = mk("span", "wsi");
    wsi.appendChild(svgIcon(ws.repo ? "repo" : "wsfolder"));
    tog.appendChild(wsi);
    tog.appendChild(mk("span", "nm", ws.name));
    tog.appendChild(mk("span", "pp", ws.path));
    bar.appendChild(tog);

    if (!ws.repo) {
      var rf = mk("span", "rficons");
      rf.setAttribute("role", "group");
      rf.setAttribute("aria-label", "보관 및 삭제");

      var arch = mk("button", "rfh");
      arch.type = "button";
      arch.setAttribute("data-empty", ws.archived === 0 ? "1" : "0");
      arch.title = "보관함 (" + ws.archived + ")";
      arch.setAttribute("aria-label", "보관함 (" + ws.archived + ")");
      arch.appendChild(svgIcon("archive"));
      if (ws.archived > 0) arch.appendChild(mk("span", "d-rfh-sub", String(ws.archived)));
      arch.addEventListener("click", function (e) {
        e.stopPropagation();
        showToast(ws.name + " · 보관함 (" + ws.archived + ") 팝업 미리보기");
      });
      rf.appendChild(arch);

      var del = mk("button", "rfh");
      del.type = "button";
      del.setAttribute("data-empty", ws.deleted === 0 ? "1" : "0");
      del.title = "삭제된 세션 (" + ws.deleted + ")";
      del.setAttribute("aria-label", "삭제된 세션 (" + ws.deleted + ")");
      del.appendChild(svgIcon("trash"));
      if (ws.deleted > 0) del.appendChild(mk("span", "d-rfh-sub", String(ws.deleted)));
      del.addEventListener("click", function (e) {
        e.stopPropagation();
        showToast(ws.name + " · 삭제된 세션 (" + ws.deleted + ") 팝업 미리보기");
      });
      rf.appendChild(del);
      bar.appendChild(rf);
    }

    if (ws.repo) {
      var radd = mk("button", "radd");
      radd.type = "button";
      radd.title = ws.name + "에 워크트리 추가";
      radd.setAttribute("aria-label", ws.name + "에 워크트리 추가");
      radd.appendChild(svgIcon("plus"));
      radd.addEventListener("click", function (e) {
        e.stopPropagation();
        showToast(ws.name + " · 워크트리 추가 (미리보기)");
      });
      bar.appendChild(radd);
    } else {
      var rgit = mk("button", "rgit");
      rgit.type = "button";
      rgit.title = "git init 실행";
      rgit.setAttribute("aria-label", "git init 실행");
      rgit.appendChild(svgIcon("gitinit"));
      rgit.addEventListener("click", function (e) {
        e.stopPropagation();
        showToast(ws.name + " · git init 실행 (미리보기)");
      });
      bar.appendChild(rgit);

      var rnew = mk("button", "rnew");
      rnew.type = "button";
      rnew.title = ws.name + "에 새 세션";
      rnew.setAttribute("aria-label", ws.name + "에 새 세션");
      rnew.appendChild(svgIcon("plus"));
      rnew.addEventListener("click", function (e) {
        e.stopPropagation();
        showToast(ws.name + " · 새 세션 시작 (미리보기)");
      });
      bar.appendChild(rnew);
    }

    var rforget = mk("button", "rforget");
    rforget.type = "button";
    rforget.title = ws.name + " 숨기기 (1초 길게 누르기)";
    rforget.setAttribute("aria-label", ws.name + " 숨기기");
    rforget.appendChild(makeHoldRing());
    rforget.appendChild(svgIcon("x"));
    attachHoldToForget(rforget, ws);
    bar.appendChild(rforget);

    if (ws.approvals > 0) {
      var pchip = mk("span", "chip perm");
      pchip.title = "승인 대기 " + ws.approvals + "건";
      pchip.appendChild(svgIcon("lock"));
      pchip.appendChild(document.createTextNode(String(ws.approvals)));
      bar.appendChild(pchip);
    }

    var gear = mk("button", "r-config-gear");
    gear.type = "button";
    gear.title = "프로젝트 설정";
    gear.setAttribute("aria-label", "프로젝트 설정");
    if (state.activeSettingsWsId === ws.id) gear.setAttribute("aria-current", "page");
    gear.appendChild(svgIcon("gear"));
    gear.addEventListener("click", function (e) {
      e.stopPropagation();
      state.activeSettingsWsId = state.activeSettingsWsId === ws.id ? null : ws.id;
      renderRails();
      showToast(
        state.activeSettingsWsId
          ? "\"" + ws.name + "\" 프로젝트 설정 화면 활성화 (미리보기)"
          : "프로젝트 설정 활성 상태 해제"
      );
    });
    bar.appendChild(gear);

    var ct = mk("span", "ct", String(ws.live));
    ct.title = "활성 세션 " + ws.live + "개";
    bar.appendChild(ct);

    bar.addEventListener("click", function (e) {
      if (e.target.closest(".rfh, .radd, .rgit, .rnew, .rforget, .r-config-gear")) return;
      ws.collapsed = !ws.collapsed;
      renderRails();
    });

    return bar;
  }

  /* ===== Build Workspace Header: AFTER (consolidated, zero resting footprint) ===== */
  function buildAfterWsBar(ws) {
    var bar = mk("div", "wsbar" + (state.activeSettingsWsId === ws.id ? " settings-active" : ""));
    bar.setAttribute("data-ws-bar", ws.id);

    var tog = mk("button", "wstog");
    tog.type = "button";
    tog.setAttribute("aria-expanded", ws.collapsed ? "false" : "true");
    tog.title = ws.path;

    var wsi = mk("span", "wsi");
    wsi.appendChild(svgIcon(ws.repo ? "repo" : "wsfolder"));
    tog.appendChild(wsi);
    tog.appendChild(mk("span", "nm", ws.name));
    tog.appendChild(mk("span", "pp", ws.path));
    bar.appendChild(tog);

    var end = mk("span", "ws-end");

    // Overlay action tray: 0 resting footprint, fades cleanly over .wstog
    var tray = mk("span", "ws-tray");
    tray.setAttribute("role", "group");
    tray.setAttribute("aria-label", ws.name + " 작업");

    if (!ws.repo) {
      var rnew = mk("button", "ws-act rnew");
      rnew.type = "button";
      rnew.title = "새 세션";
      rnew.setAttribute("aria-label", ws.name + "에 새 세션");
      rnew.appendChild(svgIcon("plus"));
      rnew.addEventListener("click", function (e) {
        e.stopPropagation();
        showToast(ws.name + " · 새 세션 시작 (미리보기)");
      });
      tray.appendChild(rnew);
    }

    var rmore = mk("button", "ws-act rmore");
    rmore.type = "button";
    rmore.title = "추가 메뉴";
    rmore.setAttribute("aria-label", ws.name + " 추가 메뉴");
    rmore.setAttribute("aria-haspopup", "menu");
    rmore.setAttribute("aria-expanded", "false");
    rmore.appendChild(svgIcon("more"));
    rmore.addEventListener("click", function (e) {
      e.stopPropagation();
      openOverflowMenu(ws, rmore, bar, "after");
    });
    tray.appendChild(rmore);

    var rforget = mk("button", "ws-act rforget");
    rforget.type = "button";
    rforget.title = "1초 길게 눌러 숨기기";
    rforget.setAttribute("aria-label", ws.name + " 숨기기 (1초 길게 누르기)");
    rforget.appendChild(makeHoldRing());
    rforget.appendChild(svgIcon("x"));
    attachHoldToForget(rforget, ws);
    tray.appendChild(rforget);

    end.appendChild(tray);

    // Count pill: CSS hides when expanded, shows when collapsed (A/B controls hover)
    var ct = mk("span", "ct", String(ws.live));
    ct.title = "활성 세션 " + ws.live + "개";
    end.appendChild(ct);

    // Urgent approval badge: always visible even when expanded
    if (ws.approvals > 0) {
      var pchip = mk("span", "chip perm");
      pchip.title = "승인 대기 " + ws.approvals + "건";
      pchip.appendChild(svgIcon("lock"));
      pchip.appendChild(document.createTextNode(String(ws.approvals)));
      end.appendChild(pchip);
    }

    bar.appendChild(end);

    bar.addEventListener("click", function (e) {
      if (e.target.closest(".ws-act")) return;
      ws.collapsed = !ws.collapsed;
      renderRails();
    });

    return bar;
  }

  /* ===== Render Full Rail Column ===== */
  function buildRail(variant) {
    var panel = mk("div", "rail-session-panel");

    // Rail header (.rhd)
    var rhd = mk("div", "rhd");
    rhd.appendChild(mk("b", "rtitle", "세션"));
    var addBtn = mk("button", "radd");
    addBtn.type = "button";
    addBtn.title = "워크스페이스 추가";
    addBtn.appendChild(svgIcon("plus"));
    addBtn.appendChild(mk("span", "lbl", "추가"));
    addBtn.addEventListener("click", function () {
      showToast("워크스페이스 추가 (미리보기)");
    });
    rhd.appendChild(addBtn);
    rhd.appendChild(mk("span", "rsp"));

    var totalAp = WORKSPACES.reduce(function (acc, w) {
      return acc + (state.hiddenIds[w.id] ? 0 : w.approvals);
    }, 0);
    if (totalAp > 0) {
      var apChip = mk("span", "chip perm");
      apChip.title = "전체 승인 대기 " + totalAp + "건";
      apChip.appendChild(svgIcon("lock"));
      apChip.appendChild(document.createTextNode(String(totalAp)));
      rhd.appendChild(apChip);
    }

    [
      { icon: "moon", label: "절전 세션" },
      { icon: "history", label: "보관된 기록" },
      { icon: "reload", label: "새로고침" },
      { icon: "tag", label: "가상 그룹" }
    ].forEach(function (item) {
      var btn = mk("button", "rref");
      btn.type = "button";
      btn.title = item.label;
      btn.setAttribute("aria-label", item.label);
      btn.appendChild(svgIcon(item.icon));
      btn.addEventListener("click", function () {
        showToast(item.label + " (미리보기)");
      });
      rhd.appendChild(btn);
    });
    panel.appendChild(rhd);

    // Workspace list (.rlist)
    var rlist = mk("div", "rlist");

    WORKSPACES.forEach(function (ws) {
      var sec = mk("section", "rws" + (ws.collapsed ? " col" : "") + (state.hiddenIds[ws.id] ? " ws-hidden" : ""));
      sec.setAttribute("data-ws-id", ws.id);
      sec.appendChild(variant === "before" ? buildBeforeWsBar(ws) : buildAfterWsBar(ws));

      var body = mk("div", "wsbody");
      if (ws.repo && ws.worktrees) {
        ws.worktrees.forEach(function (wt) {
          body.appendChild(buildWorktree(wt));
        });
      } else if (ws.sessions.length > 0) {
        var box = mk("div", "rsessions");
        ws.sessions.forEach(function (s) {
          box.appendChild(buildSessionRow(s));
        });
        body.appendChild(box);
      } else {
        body.appendChild(mk("div", "ws-empty-note", "활성 세션 없음"));
      }
      sec.appendChild(body);
      rlist.appendChild(sec);
    });

    // Unregistered workspace admission summary (<details>)
    var det = mk("details", "rws-unreg");
    if (UNREGISTERED.open) det.open = true;

    var sum = mk("summary", "unreg-sum");
    sum.appendChild(svgIcon("chev-right", "unreg-chev"));
    sum.appendChild(mk("span", "unreg-dot"));
    sum.appendChild(mk("span", "unreg-lbl", "미등록 워크스페이스"));
    var uCount = mk("span", "unreg-count", String(UNREGISTERED.items.length));
    uCount.title = "대기 중인 워크스페이스 " + UNREGISTERED.items.length + "개";
    sum.appendChild(uCount);
    sum.addEventListener("click", function (e) {
      e.preventDefault();
      UNREGISTERED.open = !UNREGISTERED.open;
      renderRails();
    });
    det.appendChild(sum);

    var uBody = mk("div", "unreg-body");
    UNREGISTERED.items.forEach(function (item) {
      var row = mk("div", "unreg-item");
      var tgs = mk("span", "unreg-tgs");
      var ap = mk("button", "unreg-tg ap");
      ap.type = "button";
      ap.title = "승인";
      ap.setAttribute("aria-label", item.name + " 승인");
      ap.appendChild(svgIcon("check"));
      ap.addEventListener("click", function () { showToast(item.name + " 승인 (미리보기)"); });
      var rj = mk("button", "unreg-tg rj");
      rj.type = "button";
      rj.title = "제외";
      rj.setAttribute("aria-label", item.name + " 제외");
      rj.appendChild(svgIcon("x"));
      rj.addEventListener("click", function () { showToast(item.name + " 제외 (미리보기)"); });
      tgs.appendChild(ap);
      tgs.appendChild(rj);
      row.appendChild(tgs);

      var info = mk("div", "unreg-info");
      info.appendChild(mk("div", "unreg-name", item.name));
      info.appendChild(mk("div", "unreg-parent", item.parent));
      row.appendChild(info);

      row.appendChild(mk("span", "unreg-count", String(item.count)));
      uBody.appendChild(row);
    });
    det.appendChild(uBody);
    rlist.appendChild(det);

    panel.appendChild(rlist);
    return panel;
  }

  function renderRails() {
    var reopenInfo = openMenu ? { wsId: openMenu.wsId, variant: openMenu.variant } : null;
    closeMenu(false);

    railBeforeEl.textContent = "";
    railAfterEl.textContent = "";
    railBeforeEl.appendChild(buildRail("before"));
    railAfterEl.appendChild(buildRail("after"));

    if (reopenInfo && !state.hiddenIds[reopenInfo.wsId]) {
      var ws = findWs(reopenInfo.wsId);
      var bar = railAfterEl.querySelector('.wsbar[data-ws-bar="' + reopenInfo.wsId + '"]');
      var trig = bar && bar.querySelector(".rmore");
      if (ws && bar && trig) {
        openOverflowMenu(ws, trig, bar, reopenInfo.variant);
      }
    }
  }

  /* ===== Toolbar Wiring ===== */
  var rangeEl = document.getElementById("rail-width-range");
  var outEl = document.getElementById("rail-width-out");
  var widthBtns = document.querySelectorAll("[data-width]");

  function setRailWidth(px) {
    var clamped = Math.max(200, Math.min(340, Number(px) || 260));
    state.railWidth = clamped;
    root.style.setProperty("--rail-w", clamped + "px");
    rangeEl.value = String(clamped);
    outEl.textContent = clamped + "px";
    widthBtns.forEach(function (b) {
      b.classList.toggle("on", Number(b.getAttribute("data-width")) === clamped);
    });
    if (openMenu) placeMenu(openMenu.el, openMenu.trigger);
  }

  rangeEl.addEventListener("input", function () {
    setRailWidth(rangeEl.value);
  });
  widthBtns.forEach(function (b) {
    b.addEventListener("click", function () {
      setRailWidth(b.getAttribute("data-width"));
    });
  });

  var themeToggle = document.getElementById("theme-toggle");
  var themeIcon = document.getElementById("theme-icon");
  var themeLabel = document.getElementById("theme-label");
  themeToggle.addEventListener("click", function () {
    state.theme = state.theme === "dark" ? "light" : "dark";
    root.setAttribute("data-theme", state.theme);
    var isLight = state.theme === "light";
    themeToggle.setAttribute("aria-pressed", isLight ? "true" : "false");
    themeIcon.setAttribute("href", isLight ? "#i-sun" : "#i-moon");
    themeLabel.textContent = isLight ? "라이트" : "다크";
  });

  var forceHoverBtn = document.getElementById("force-hover-toggle");
  forceHoverBtn.addEventListener("click", function () {
    state.forceHover = !state.forceHover;
    forceHoverBtn.setAttribute("aria-pressed", state.forceHover ? "true" : "false");
    document.body.classList.toggle("force-hover", state.forceHover);
  });

  var touchSimBtn = document.getElementById("touch-sim-toggle");
  touchSimBtn.addEventListener("click", function () {
    state.touchSim = !state.touchSim;
    touchSimBtn.setAttribute("aria-pressed", state.touchSim ? "true" : "false");
    document.body.classList.toggle("sim-touch", state.touchSim);
  });

  var colHoverBtns = document.querySelectorAll("[data-col-hover]");
  colHoverBtns.forEach(function (b) {
    b.addEventListener("click", function () {
      var val = b.getAttribute("data-col-hover");
      state.colHover = val;
      root.setAttribute("data-col-hover", val);
      colHoverBtns.forEach(function (x) { x.classList.toggle("on", x === b); });
      if (openMenu) placeMenu(openMenu.el, openMenu.trigger);
    });
  });

  var plainOrderBtns = document.querySelectorAll("[data-plain-order]");
  plainOrderBtns.forEach(function (b) {
    b.addEventListener("click", function () {
      var val = b.getAttribute("data-plain-order");
      state.plainOrder = val;
      root.setAttribute("data-plain-order", val);
      plainOrderBtns.forEach(function (x) { x.classList.toggle("on", x === b); });
      if (openMenu) placeMenu(openMenu.el, openMenu.trigger);
    });
  });

  restoreAllBtn.addEventListener("click", function () {
    state.hiddenIds = {};
    updateRestoreButton();
    renderRails();
    showToast("숨긴 워크스페이스를 모두 복원했습니다.");
  });

  /* ===== Global Dismiss Handlers ===== */
  document.addEventListener("mousedown", function (e) {
    if (!openMenu) return;
    if (openMenu.el.contains(e.target) || openMenu.trigger.contains(e.target)) return;
    closeMenu(false);
  });

  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && openMenu) {
      e.preventDefault();
      closeMenu(true);
    }
  });

  window.addEventListener("resize", function () {
    if (openMenu) placeMenu(openMenu.el, openMenu.trigger);
  });

  window.addEventListener("scroll", function () {
    if (openMenu) placeMenu(openMenu.el, openMenu.trigger);
  }, { passive: true });

  // Initial mount
  setRailWidth(260);
  renderRails();
})();
