(function () {
  "use strict";

  var state = {
    virtualOn: true,
    cur: "s1",
    collapsed: {},
    folders: {},
    groups: [
      { id: "vg-ui", name: "UI", roots: ["s1"] },
      { id: "vg-perf", name: "성능·릴리즈", roots: ["s3"] }
    ],
    addingGroup: false
  };

  var children = {
    c1: { id: "c1", label: "sub/ui-rail-check", status: "live" },
    c2: { id: "c2", label: "sub/board-pill-a11y", status: "work" },
    c3: { id: "c3", label: "sub/calib-repro", status: "idle" }
  };

  var sessions = {
    s1: { id: "s1", label: "ui/rail/virtual-groups", ws: "devenv", branch: "develop", status: "live", when: "지금", kids: ["c1", "c2"] },
    s2: { id: "s2", label: "ui/board/unread-pill", ws: "devenv", branch: "develop", status: "idle", when: "12분", kids: [] },
    s3: { id: "s3", label: "perf/pprof/idle-cpu", ws: "devenv", branch: "track/0.56", status: "work", when: "3분", kids: [] },
    s4: { id: "s4", label: "inspect/camera/calib", ws: "InspectTGV", branch: "worktree-261019", status: "live", when: "1분", kids: ["c3"] },
    s6: { id: "s6", label: "inspect/tgv/panel", ws: "InspectTGV", branch: "worktree-261019", status: "idle", when: "27분", kids: [] },
    s7: { id: "s7", label: "audit/deepseek", ws: "Autolabel_TGV", branch: "main", status: "idle", when: "1시간", kids: [] },
    s8: { id: "s8", label: "audit/legacy/cleanup", ws: "Autolabel_TGV", branch: "main", status: "idle", when: "2시간", kids: [] },
    s9: { id: "s9", label: "notes/daily/261218", ws: "notes-folder", branch: null, status: "idle", when: "어제", kids: [] }
  };

  var workspaces = [
    { id: "devenv", name: "devenv", branches: [
      { id: "develop", name: "develop", roots: ["s1", "s2"] },
      { id: "track/0.56", name: "track/0.56", roots: ["s3"] }
    ] },
    { id: "InspectTGV", name: "InspectTGV", branches: [
      { id: "worktree-261019", name: "worktree-261019", roots: ["s4", "s6"] }
    ] },
    { id: "Autolabel_TGV", name: "Autolabel_TGV", branches: [
      { id: "main", name: "main", roots: ["s7", "s8"] }
    ] },
    { id: "notes-folder", name: "notes-folder", nonGit: true, branches: [
      { id: "plain", name: null, roots: ["s9"] }
    ] }
  ];

  var ICONS = {
    grip: '<svg class="i" viewBox="0 0 10 14"><circle cx="3" cy="2.5" r="1" fill="currentColor" stroke="none"/><circle cx="7" cy="2.5" r="1" fill="currentColor" stroke="none"/><circle cx="3" cy="7" r="1" fill="currentColor" stroke="none"/><circle cx="7" cy="7" r="1" fill="currentColor" stroke="none"/><circle cx="3" cy="11.5" r="1" fill="currentColor" stroke="none"/><circle cx="7" cy="11.5" r="1" fill="currentColor" stroke="none"/></svg>',
    folder: '<svg class="i" viewBox="0 0 16 16"><path d="M2 4.5a1 1 0 0 1 1-1h3l1.5 1.5H13a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1z"/></svg>',
    branch: '<svg class="i" viewBox="0 0 16 16"><circle cx="4.5" cy="3.5" r="1.5"/><circle cx="4.5" cy="12.5" r="1.5"/><circle cx="11.5" cy="6" r="1.5"/><path d="M4.5 5v6M11.5 7.5c0 2-2.5 2.5-5 2.5"/></svg>',
    chev: '<svg class="i chev" viewBox="0 0 16 16"><path d="M4 6l4 4 4-4"/></svg>',
    home: '<svg class="i" viewBox="0 0 16 16"><path d="M2.5 7.5L8 2.8l5.5 4.7"/><path d="M4.2 6.8v6.2h7.6V6.8"/></svg>',
    sub: '<svg class="i" viewBox="0 0 16 16"><path d="M3 4h7M3 8h10M3 12h5"/></svg>'
  };

  var $ = function (id) { return document.getElementById(id); };
  var rlist = $("rlist"), vzone = $("vzone"), pzone = $("pzone"), vsep = $("vsep"), vtoggle = $("vtoggle"), toasts = $("toasts");
  var resumeBanner = $("resume-banner");

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = text;
    return node;
  }
  function svg(name) {
    var span = el("span");
    span.innerHTML = ICONS[name];
    return span.firstChild;
  }
  function toast(msg, kind) {
    var t = el("div", "toast" + (kind ? " " + kind : ""), msg);
    toasts.appendChild(t);
    window.setTimeout(function () { if (t.parentNode) t.parentNode.removeChild(t); }, 2300);
  }
  function assignedGroup(id) {
    for (var i = 0; i < state.groups.length; i++) {
      if (state.groups[i].roots.indexOf(id) !== -1) return state.groups[i];
    }
    return null;
  }
  function allAssignedRoots() {
    var set = {};
    state.groups.forEach(function (g) { g.roots.forEach(function (id) { set[id] = true; }); });
    return set;
  }
  function dotFor(status) {
    return el("span", "dot" + (status === "live" ? " live" : status === "work" ? " work" : ""));
  }
  function originText(s) {
    if (!s.branch) return s.ws;
    return s.ws + " | " + s.branch;
  }
  function refreshScope() {
    var body = $("stage");
  }

  /* ---------- shared row rendering ---------- */
  function renderChildrenBox(ids, className) {
    var box = el("div", className);
    ids.forEach(function (cid) {
      var c = children[cid];
      if (!c) return;
      if (className === "rkids") {
        var row = el("div", "rkid");
        row.draggable = false;
        markDragHandle(row, "child", cid, null, c.label);
        var lbl = el("span", "lbl", c.label);
        lbl.title = c.label;
        row.appendChild(lbl);
        box.appendChild(row);
      } else {
        var vrow = el("div", "vkid");
        vrow.appendChild(dotFor(c.status));
        vrow.appendChild(el("span", "lbl", c.label));
        box.appendChild(vrow);
      }
    });
    return box;
  }

  function buildVrow(s, groupId) {
    var wrap = document.createDocumentFragment();
    var collapsed = !!state.collapsed[s.id];
    var row = el("div", "vrow" + (state.cur === s.id ? " cur" : "") + (collapsed ? " kcol" : ""));
    row.dataset.rid = s.id;
    row.dataset.group = groupId;
    markDragHandle(row, "vgroup-row", s.id, groupId, s.label);

    var l1 = el("div", "vrow-line1");
    var grip = el("span", "drgrip"); grip.appendChild(svg("grip")); grip.title = "다른 가상 그룹으로 이동"; l1.appendChild(grip);
    l1.appendChild(dotFor(s.status));
    var label = el("span", "vrow-label", s.label); label.title = s.label; l1.appendChild(label);
    if (s.kids.length) {
      var kid = el("button", "kidtog"); kid.type = "button"; kid.title = "자식 세션 접기/펼치기";
      kid.appendChild(svg("chev"));
      kid.appendChild(el("span", null, String(s.kids.length)));
      kid.addEventListener("click", function (e) {
        e.stopPropagation();
        state.collapsed[s.id] = !state.collapsed[s.id];
        render();
      });
      l1.appendChild(kid);
    }
    l1.appendChild(el("span", "sp"));
    var hold = el("button", "holdbtn"); hold.type = "button";
    hold.dataset.hold = s.id;
    hold.title = "길게 눌러(0.6초) 실제 워크스페이스 위치로 보내기";
    hold.appendChild(svg("home"));
    hold.appendChild(el("span", "lbl", "집으로 보내기"));
    bindHold(hold, s.id);
    l1.appendChild(hold);
    row.appendChild(l1);

    var l2 = el("div", "vrow-line2");
    var origin = el("span", "origin");
    origin.title = originText(s);
    if (s.branch) {
      origin.appendChild(svg("folder"));
      origin.appendChild(el("span", null, s.ws));
      origin.appendChild(el("span", "pipe", " | "));
      origin.appendChild(el("span", null, " "));
      origin.appendChild(svg("branch"));
      origin.appendChild(el("span", "br", s.branch));
    } else {
      origin.appendChild(svg("folder"));
      origin.appendChild(el("span", null, s.ws));
    }
    l2.appendChild(origin);
    row.appendChild(l2);
    row.addEventListener("click", function () { state.cur = s.id; render(); });
    wrap.appendChild(row);
    if (s.kids.length) wrap.appendChild(renderChildrenBox(s.kids, "vkids"));
    return wrap;
  }

  function bindHold(btn, sid) {
    var raf = null, start = 0, active = false;
    function finish(cancelled) {
      if (!active) return;
      active = false;
      if (raf) { cancelAnimationFrame(raf); raf = null; }
      btn.classList.remove("holding");
      if (cancelled) {
        btn.style.setProperty("--hold", "0");
        btn.classList.remove("nudge");
        void btn.offsetWidth;
        btn.classList.add("nudge");
        window.setTimeout(function () { btn.classList.remove("nudge"); }, 420);
        toast("길게 눌러 집으로 보내기", "warn");
        return;
      }
      btn.classList.add("done");
      btn.style.setProperty("--hold", "1");
      var s = sessions[sid];
      state.groups.forEach(function (g) {
        g.roots = g.roots.filter(function (x) { return x !== sid; });
      });
      toast("‘" + s.label + "’을(를) 실제 위치로 보냈습니다", "ok");
      window.setTimeout(render, 160);
    }
    btn.addEventListener("pointerdown", function (e) {
      if (e.button && e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();
      try { btn.setPointerCapture(e.pointerId); } catch (_) {}
      active = true;
      start = performance.now();
      btn.classList.add("holding");
      btn.style.setProperty("--hold", "0");
      function step(now) {
        if (!active) return;
        var p = Math.min(1, (now - start) / 600);
        btn.style.setProperty("--hold", String(p));
        if (p >= 1) { finish(false); return; }
        raf = requestAnimationFrame(step);
      }
      raf = requestAnimationFrame(step);
    });
    btn.addEventListener("pointerup", function (e) {
      e.stopPropagation();
      finish(true);
    });
    btn.addEventListener("pointercancel", function () { finish(true); });
    btn.addEventListener("click", function (e) { e.stopPropagation(); });
  }

  /* ---------- virtual zone ---------- */
  function renderVirtual() {
    vzone.innerHTML = "";
    vzone.hidden = !state.virtualOn;
    vsep.hidden = !state.virtualOn;
    if (!state.virtualOn) return;

    var intro = el("div", "vzone-intro");
    var ico = svg("sub"); intro.appendChild(ico);
    intro.appendChild(el("span", null, "가상 그룹"));
    intro.appendChild(el("span", "hint", "루트 세션만 배치 · 자식은 부모를 따라감"));
    vzone.appendChild(intro);

    state.groups.forEach(function (g) {
      var card = el("div", "vgroup");
      card.dataset.vg = g.id;
      var head = el("div", "vg-head");
      var grip = el("span", "vg-grip"); grip.appendChild(svg("grip")); head.appendChild(grip);
      head.appendChild(el("span", "vg-name", g.name));
      head.appendChild(el("span", "vg-count", String(g.roots.length)));
      head.appendChild(el("span", "sp"));
      markVgHeaderDrag(head, g.id, grip);
      card.appendChild(head);

      var body = el("div", "vg-body");
      body.dataset.vgBody = g.id;
      if (!g.roots.length) {
        body.appendChild(el("div", "vg-empty", "루트 세션을 여기로 끌어다 놓으세요"));
      } else {
        g.roots.forEach(function (sid) {
          var s = sessions[sid];
          if (s) body.appendChild(buildVrow(s, g.id));
        });
      }
      card.appendChild(body);
      vzone.appendChild(card);
    });

    if (state.addingGroup) {
      vzone.appendChild(buildAddForm());
    } else {
      var add = el("button", "addgroup"); add.type = "button";
      add.appendChild(el("span", "plus", "+"));
      add.appendChild(el("span", null, "가상 그룹"));
      add.addEventListener("click", function () { state.addingGroup = true; render(); });
      vzone.appendChild(add);
    }
  }

  function buildAddForm() {
    var box = el("div", "newgroup");
    var input = el("input"); input.type = "text"; input.placeholder = "새 가상 그룹 이름"; input.maxLength = 28;
    var cancel = el("button", null, "취소"); cancel.type = "button";
    var ok = el("button", "go", "추가"); ok.type = "button";
    function submit() {
      var name = input.value.trim();
      if (!name) { input.focus(); return; }
      state.groups.push({ id: "vg-" + Date.now().toString(36), name: name, roots: [] });
      state.addingGroup = false;
      toast("가상 그룹 ‘" + name + "’ 추가됨", "ok");
      render();
    }
    ok.addEventListener("click", submit);
    cancel.addEventListener("click", function () { state.addingGroup = false; render(); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "Enter") { e.preventDefault(); submit(); }
      if (e.key === "Escape") { state.addingGroup = false; render(); }
    });
    box.appendChild(input); box.appendChild(cancel); box.appendChild(ok);
    window.setTimeout(function () { input.focus(); }, 0);
    return box;
  }

  /* ---------- physical zone ---------- */
  function buildPhysicalRow(s, depth) {
    var row = el("div", "rs" + (state.cur === s.id ? " cur" : ""));
    row.dataset.rid = s.id;
    row.style.setProperty("--label-depth", depth ? "1" : "");
    markDragHandle(row, "root", s.id, null, s.label);
    var grip = el("span", "drgrip"); grip.appendChild(svg("grip")); grip.title = "가상 그룹으로 끌어다 놓기"; row.appendChild(grip);
    row.appendChild(dotFor(s.status));
    var link = el("span", "rl");
    var leaf = s.label.indexOf("/") !== -1 ? s.label.slice(s.label.lastIndexOf("/") + 1) : s.label;
    var nameNode = el("span", "rid", depth ? leaf : s.label);
    nameNode.title = s.label;
    link.appendChild(nameNode);
    if (s.kids.length) {
      var kid = el("button", "kidtog"); kid.type = "button"; kid.title = "자식 세션 접기/펼치기";
      kid.appendChild(svg("chev"));
      kid.appendChild(el("span", null, String(s.kids.length)));
      kid.addEventListener("click", function (e) {
        e.stopPropagation();
        state.collapsed[s.id] = !state.collapsed[s.id];
        render();
      });
      link.appendChild(kid);
    }
    link.appendChild(el("span", "when", s.when));
    row.appendChild(link);
    row.addEventListener("click", function () { state.cur = s.id; render(); });
    var frag = document.createDocumentFragment();
    frag.appendChild(row);
    if (s.kids.length) {
      var kids = renderChildrenBox(s.kids, "rkids");
      if (state.collapsed[s.id]) kids.hidden = true;
      frag.appendChild(kids);
    }
    return frag;
  }

  function renderPhysical() {
    pzone.innerHTML = "";
    var hiddenSet = state.virtualOn ? allAssignedRoots() : {};

    workspaces.forEach(function (ws) {
      var totalRoots = 0;
      ws.branches.forEach(function (b) { totalRoots += b.roots.length; });
      var hiddenCount = 0;
      var visibleBranches = [];
      ws.branches.forEach(function (b) {
        var vis = b.roots.filter(function (id) { return !hiddenSet[id]; });
        hiddenCount += b.roots.length - vis.length;
        if (vis.length) visibleBranches.push({ b: b, vis: vis });
      });
      var isEmpty = hiddenCount > 0 && hiddenCount === totalRoots;

      var card = el("div", "rws" + (isEmpty ? " empty-ws" : ""));
      card.dataset.ws = ws.id;
      var bar = el("div", "wsbar");
      bar.appendChild(svg("chev"));
      var wi = el("span", "ws-i"); wi.appendChild(svg("folder")); bar.appendChild(wi);
      bar.appendChild(el("span", "nm", ws.name));
      if (ws.nonGit) bar.appendChild(el("span", "pp", "폴더"));
      bar.appendChild(el("span", "ct", String(totalRoots - hiddenCount)));
      bar.addEventListener("click", function () {
        state.collapsed["ws:" + ws.id] = !state.collapsed["ws:" + ws.id];
        card.classList.toggle("col", !!state.collapsed["ws:" + ws.id]);
      });
      if (state.collapsed["ws:" + ws.id]) card.classList.add("col");
      card.appendChild(bar);

      if (isEmpty) {
        card.appendChild(el("div", "ws-note", "가상 그룹에 " + hiddenCount + "개 배치됨 · 실제 보기에서 숨김"));
      }

      var wsbody = el("div", "wsbody");
      visibleBranches.forEach(function (entry) {
        var b = entry.b, vis = entry.vis;
        var wt = el("div", "rwt");
        if (b.name) {
          var wthd = el("div", "wthd");
          wthd.appendChild(svg("chev"));
          wthd.appendChild(svg("branch"));
          wthd.appendChild(el("span", "br", b.name));
          wthd.appendChild(el("span", "wt-n", String(vis.length)));
          wthd.addEventListener("click", function () {
            state.collapsed["wt:" + ws.id + ":" + b.id] = !state.collapsed["wt:" + ws.id + ":" + b.id];
            wt.classList.toggle("col");
          });
          if (state.collapsed["wt:" + ws.id + ":" + b.id]) wt.classList.add("col");
          wt.appendChild(wthd);
        }
        var box = el("div", "rsessions");
        renderBranchSessions(box, vis, ws.id, b.id);
        wt.appendChild(box);
        wsbody.appendChild(wt);
      });
      card.appendChild(wsbody);
      pzone.appendChild(card);
    });

    if (resumeBanner) {
      if (state.virtualOn) {
        var assigned = Object.keys(hiddenSet).length;
        resumeBanner.hidden = false;
        resumeBanner.innerHTML = "";
        resumeBanner.appendChild(el("span", null, "가상 뷰 ON · "));
        var b = el("b", null, assigned + "개 루트 세션");
        resumeBanner.appendChild(b);
        resumeBanner.appendChild(el("span", null, "을 실제 워크스페이스에서 숨김 · 정의는 유지됨"));
      } else {
        resumeBanner.hidden = true;
      }
    }
  }

  function renderBranchSessions(box, vis, wsId, branchId) {
    var direct = [], folders = {}, order = [];
    vis.forEach(function (id) {
      var s = sessions[id];
      if (!s) return;
      var slash = s.label.indexOf("/");
      if (slash === -1) { direct.push(s); return; }
      var seg = s.label.slice(0, slash);
      if (!folders[seg]) { folders[seg] = []; order.push(seg); }
      folders[seg].push(s);
    });

    // folders first (matching existing slash-folder grouping), then direct rows
    order.forEach(function (seg) {
      var key = wsId + ":" + branchId + ":" + seg;
      var expanded = state.folders[key] !== false;
      var btn = el("button", "rlabel-folder"); btn.type = "button";
      btn.setAttribute("aria-expanded", expanded ? "true" : "false");
      btn.dataset.folderPath = seg;
      btn.appendChild(el("span", "rlabel-name", seg + "/"));
      btn.appendChild(el("span", "cnt", String(folders[seg].length)));
      var childrenWrap = el("div");
      folders[seg].forEach(function (s) {
        var frag = buildPhysicalRow(s, 1);
        childrenWrap.appendChild(frag);
      });
      childrenWrap.hidden = !expanded;
      btn.addEventListener("click", function () {
        state.folders[key] = !expanded;
        render();
      });
      box.appendChild(btn);
      box.appendChild(childrenWrap);
    });
    direct.forEach(function (s) {
      box.appendChild(buildPhysicalRow(s, 0));
    });
  }

  /* ---------- rendering entry ---------- */
  function render() {
    vtoggle.setAttribute("aria-pressed", state.virtualOn ? "true" : "false");
    renderVirtual();
    renderPhysical();
  }

  /* ---------- drag & drop ---------- */
  var drag = null;

  function markDragHandle(row, kind, id, groupId, label) {
    row.addEventListener("pointerdown", function (e) {
      if (e.button && e.button !== 0) return;
      var grip = e.target.closest && e.target.closest(".drgrip, .rkid");
      if (!grip) return;
      if (kind === "root" && !grip.classList.contains("drgrip")) return;
      if (kind === "vgroup-row" && !grip.classList.contains("drgrip")) return;
      e.preventDefault();
      e.stopPropagation();
      startDrag(e, kind, id, groupId, label, grip);
    });
  }
  function markVgHeaderDrag(head, groupId, grip) {
    head.addEventListener("pointerdown", function (e) {
      if (e.button && e.button !== 0) return;
      if (e.target.closest && e.target.closest(".holdbtn, button")) return;
      if (e.target.closest && e.target.closest(".vrow")) return;
      e.preventDefault();
      var g = state.groups.filter(function (x) { return x.id === groupId; })[0];
      startDrag(e, "vgroup", groupId, null, g ? g.name : "그룹", head);
    });
  }

  function startDrag(e, kind, id, groupId, label, sourceEl) {
    drag = {
      kind: kind, id: id, groupId: groupId, label: label,
      startX: e.clientX, startY: e.clientY, active: false,
      ghost: null, sourceEl: sourceEl, card: null, dropInfo: null
    };
    window.addEventListener("pointermove", onDragMove, true);
    window.addEventListener("pointerup", onDragUp, true);
    window.addEventListener("pointercancel", onDragUp, true);
  }

  function ensureGhost() {
    if (!drag) return;
    if (!drag.ghost) {
      drag.ghost = el("div", "dragghost");
      document.body.appendChild(drag.ghost);
      document.documentElement.classList.add("rdragging");
      if (drag.kind === "child") {
        drag.ghost.classList.add("refuse");
        drag.ghost.dataset.hint = "자식 세션은 부모를 따라 함께 이동합니다";
        document.documentElement.classList.add("drno");
      } else if (drag.kind === "vgroup-row") {
        drag.ghost.dataset.hint = "다른 가상 그룹에 놓아 이동 · 실제 위치는 길게 눌러 반환";
      } else if (drag.kind === "root") {
        drag.ghost.dataset.hint = "가상 그룹 카드에 놓아 배치";
      } else if (drag.kind === "vgroup") {
        drag.ghost.dataset.hint = "가상 그룹끼리 순서 변경";
      }
      drag.ghost.textContent = drag.label;
      drag.card = drag.sourceEl.closest ? drag.sourceEl.closest(".vgroup, .rs, .rkid") : null;
      if (drag.card) drag.card.classList.add("dragging");
    }
    drag.ghost.style.left = drag.lastX + "px";
    drag.ghost.style.top = drag.lastY + "px";
    var hint = drag.ghost.dataset.hint;
    drag.ghost.textContent = drag.label;
    if (hint) drag.ghost.dataset.hint = hint;
  }

  function clearDropHighlight() {
    document.querySelectorAll(".drop-target, .drop-before").forEach(function (n) {
      n.classList.remove("drop-target", "drop-before");
    });
  }

  function onDragMove(e) {
    if (!drag) return;
    drag.lastX = e.clientX; drag.lastY = e.clientY;
    if (!drag.active) {
      var dx = e.clientX - drag.startX, dy = e.clientY - drag.startY;
      if (dx * dx + dy * dy < 16) return;
      drag.active = true;
    }
    ensureGhost();
    clearDropHighlight();
    var under = document.elementFromPoint(e.clientX, e.clientY);
    if (!under) return;
    var vgroup = under.closest && under.closest(".vgroup");
    if (drag.kind === "child") {
      if (vgroup) vgroup.classList.add("drop-target");
      return;
    }
    if (drag.kind === "root" || drag.kind === "vgroup-row") {
      if (vgroup) {
        if (vgroup.dataset.vg !== drag.groupId) {
          var body = vgroup.querySelector(".vg-body");
          if (body) body.classList.add("drop-target");
          else vgroup.classList.add("drop-target");
        }
      }
      return;
    }
    if (drag.kind === "vgroup") {
      if (vgroup && vgroup.dataset.vg !== drag.id) {
        var rect = vgroup.getBoundingClientRect();
        if (e.clientY < rect.top + rect.height / 2) vgroup.classList.add("drop-before");
        vgroup.classList.add("drop-target");
      }
    }
  }

  function onDragUp(e) {
    if (!drag) return;
    window.removeEventListener("pointermove", onDragMove, true);
    window.removeEventListener("pointerup", onDragUp, true);
    window.removeEventListener("pointercancel", onDragUp, true);
    var d = drag;
    drag = null;
    if (d.ghost && d.ghost.parentNode) d.ghost.parentNode.removeChild(d.ghost);
    document.documentElement.classList.remove("rdragging", "drno");
    if (d.card) d.card.classList.remove("dragging");
    clearDropHighlight();
    if (!d.active) return;

    var under = document.elementFromPoint(e.clientX, e.clientY);
    var vgroup = under && under.closest ? under.closest(".vgroup") : null;

    if (d.kind === "child") {
      toast("자식 세션은 부모를 따라 함께 이동합니다", "warn");
      return;
    }
    if (d.kind === "root") {
      if (!vgroup) return;
      var targetId = vgroup.dataset.vg;
      var g = state.groups.filter(function (x) { return x.id === targetId; })[0];
      if (!g) return;
      var prev = assignedGroup(d.id);
      if (prev) prev.roots = prev.roots.filter(function (x) { return x !== d.id; });
      g.roots.push(d.id);
      var s = sessions[d.id];
      toast("‘" + s.label + "’ → " + g.name + " · 실제 워크스페이스에서 숨김", "ok");
      render();
      return;
    }
    if (d.kind === "vgroup-row") {
      if (!vgroup) {
        if (under && under.closest && under.closest(".pzone")) {
          toast("실제 위치로는 ‘집으로 보내기’ 버튼을 길게 눌러 주세요", "warn");
        }
        return;
      }
      var toId = vgroup.dataset.vg;
      if (toId === d.groupId) return;
      var toG = state.groups.filter(function (x) { return x.id === toId; })[0];
      var fromG = state.groups.filter(function (x) { return x.id === d.groupId; })[0];
      if (!toG || !fromG) return;
      fromG.roots = fromG.roots.filter(function (x) { return x !== d.id; });
      toG.roots.push(d.id);
      toast("‘" + sessions[d.id].label + "’ → " + toG.name, "ok");
      render();
      return;
    }
    if (d.kind === "vgroup") {
      if (!vgroup || vgroup.dataset.vg === d.id) return;
      var fromIdx = state.groups.findIndex(function (x) { return x.id === d.id; });
      if (fromIdx === -1) return;
      var moved = state.groups.splice(fromIdx, 1)[0];
      var targetEl = vgroup;
      var targetIdx = state.groups.findIndex(function (x) { return x.id === vgroup.dataset.vg; });
      if (targetIdx === -1) { state.groups.splice(fromIdx, 0, moved); return; }
      var rect = targetEl.getBoundingClientRect();
      if (e.clientY >= rect.top + rect.height / 2) targetIdx += 1;
      state.groups.splice(targetIdx, 0, moved);
      toast("가상 그룹 순서 변경됨", "ok");
      render();
    }
  }

  /* ---------- controls ---------- */
  vtoggle.addEventListener("click", function () {
    state.virtualOn = !state.virtualOn;
    render();
    toast(state.virtualOn ? "가상 뷰 ON · 실제 워크스페이스 아래에 유지" : "가상 뷰 OFF · 숨겨졌던 세션이 실제 위치에 복원", state.virtualOn ? "ok" : null);
  });

  document.querySelectorAll(".seg").forEach(function (seg) {
    seg.addEventListener("click", function (e) {
      var btn = e.target.closest("button[data-val]");
      if (!btn) return;
      var variant = seg.dataset.variant;
      document.body.dataset[variant] = btn.dataset.val;
      seg.querySelectorAll("button").forEach(function (b) {
        b.setAttribute("aria-pressed", b === btn ? "true" : "false");
      });
    });
  });

  render();
})();
