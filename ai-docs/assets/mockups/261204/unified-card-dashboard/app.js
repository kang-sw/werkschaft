/* app.js — Interactive UI controller for Unified Card Dashboard & Gallery Scroll mockup.
 * Communicates exclusively through window.WsMockApi.
 */
(function () {
  "use strict";

  var Api = window.WsMockApi;
  var state = null;
  var viewportMode = "wide"; // "wide" | "narrow"
  var narrowSelectedId = "main-convo"; // in narrow mode: convo tab id OR "right:board" | "right:p1" | "right:sys:workpanel"
  var activeFileIndex = 1;
  var boardFilter = "all";
  var wheelLockUntil = 0;
  var wheelPulseTimer = 0;
  var dragState = null;

  // DOM refs
  var vpWrap = document.getElementById("mk-vp-wrap");
  var appShell = document.getElementById("app-shell");
  var paneLeft = document.getElementById("pane-left");
  var convStrip = document.getElementById("conv-strip");
  var convSysGroup = document.getElementById("conv-sys-group");
  var convTabsScroll = document.getElementById("conv-tabs-scroll");
  var convTabAdd = document.getElementById("conv-tab-add");
  var convAddPop = document.getElementById("conv-add-pop");
  var convViewport = document.getElementById("conv-viewport");
  var convWheelHint = document.getElementById("conv-wheel-hint");
  var convTabDropLine = document.getElementById("conv-tab-drop-line");
  var convDotPop = document.getElementById("conv-dot-pop");
  var galRail = document.getElementById("gal-rail");
  var rightViewport = document.getElementById("right-viewport");
  var dcvEdge = document.getElementById("dcv-edge");
  var dragGhost = document.getElementById("drag-ghost");
  var dropOverlay = document.getElementById("drop-zone-overlay");
  var dropLabel = document.getElementById("drop-zone-label");
  var toastEl = document.getElementById("toast");
  var telemetryEl = document.getElementById("mk-telemetry");
  var telemetryTx = document.getElementById("mk-telemetry-tx");
  var ssePill = document.getElementById("sse-pill");
  var migBackdrop = document.getElementById("mig-backdrop");
  var migV1Json = document.getElementById("mig-v1-json");
  var migV2Json = document.getElementById("mig-v2-json");

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function iconSvg(name) {
    return '<svg class="li" aria-hidden="true"><use href="#l-' + name + '"/></svg>';
  }

  var toastTimer = 0;
  function showToast(msg, kind) {
    clearTimeout(toastTimer);
    toastEl.textContent = msg;
    toastEl.className = "toast " + (kind || "ok");
    toastEl.hidden = false;
    toastTimer = setTimeout(function () { toastEl.hidden = true; }, 2600);
  }

  function pulseTelemetry(msg, pulseKind) {
    telemetryTx.textContent = msg;
    if (pulseKind) {
      telemetryEl.setAttribute("data-pulse", pulseKind);
      clearTimeout(wheelPulseTimer);
      wheelPulseTimer = setTimeout(function () {
        telemetryEl.removeAttribute("data-pulse");
      }, 480);
    }
  }

  function cardIconName(kind) {
    var map = { convo: "chat", files: "folder", terminal: "terminal", web: "globe", topic: "layers", memo: "file" };
    return map[kind] || "file";
  }

  function cardStateClass(c) {
    if (!c) return "d-gal-card";
    if (c.state === "implementing") return "d-gal-impl";
    if (c.state === "research") return "d-gal-research";
    if (c.state === "discussing") return "d-gal-discuss";
    if (c.state === "confirm") return "d-gal-confirm";
    if (c.state === "waiting") return "d-gal-wait";
    return "d-gal-card";
  }

  function dotIconSvg(name, stateCls) {
    return '<svg class="gal-dot-icon ' + (stateCls || "d-gal-card") + '" aria-hidden="true"><use href="#l-' + name + '"/></svg>';
  }

  function populatePageCapsule(dot, leafIds) {
    var ids = Array.isArray(leafIds) && leafIds.length ? leafIds : ["unknown"];
    if (ids.length > 1) {
      dot.setAttribute("data-multi", "1");
    } else {
      dot.removeAttribute("data-multi");
    }
    var shown = ids.slice(0, 5);
    dot.innerHTML = shown.map(function (id) {
      var c = state.cards[id];
      return dotIconSvg(cardIconName(c ? c.kind : "file"), cardStateClass(c));
    }).join("");
    if (ids.length > 5) {
      dot.appendChild(el("span", "gal-dot-more", "+" + (ids.length - 5)));
    }
  }

  function hideDotPop() {
    if (convDotPop) convDotPop.hidden = true;
  }

  function showDotPop(targetEl, meta, placement) {
    if (!convDotPop || !targetEl || !meta) return;
    if (dragState && dragState.active) return;

    convDotPop.innerHTML = "";
    var row = el("div", "gal-pop-row");
    row.innerHTML = dotIconSvg(meta.icon || "file", meta.stateCls || "d-gal-card") + "<span></span>";
    row.querySelector("span").textContent = meta.title || "";
    convDotPop.appendChild(row);

    if (meta.sub) {
      convDotPop.appendChild(el("div", "gal-pop-sub", meta.sub));
    }
    if (meta.chips && meta.chips.length > 1) {
      var splits = el("div", "gal-pop-splits");
      meta.chips.forEach(function (ch) {
        var chip = el("span", "gal-pop-chip");
        chip.innerHTML = dotIconSvg(ch.icon, ch.stateCls) + "<span></span>";
        chip.querySelector("span").textContent = ch.title;
        splits.appendChild(chip);
      });
      convDotPop.appendChild(splits);
    }

    convDotPop.hidden = false;
    var r = targetEl.getBoundingClientRect();
    var pr = convDotPop.getBoundingClientRect();
    var left, top;
    if (placement === "left") {
      left = Math.max(8, r.left - pr.width - 10);
      top = Math.max(8, Math.min(window.innerHeight - pr.height - 8, r.top + r.height / 2 - pr.height / 2));
    } else {
      left = Math.max(8, Math.min(window.innerWidth - pr.width - 8, r.left + r.width / 2 - pr.width / 2));
      top = Math.min(window.innerHeight - pr.height - 8, r.bottom + 8);
    }
    convDotPop.style.left = Math.round(left) + "px";
    convDotPop.style.top = Math.round(top) + "px";
  }

  function bindDotTooltip(dot, meta, placement) {
    dot.addEventListener("pointerenter", function () { showDotPop(dot, meta, placement); });
    dot.addEventListener("focus", function () { showDotPop(dot, meta, placement); });
    dot.addEventListener("pointerleave", hideDotPop);
    dot.addEventListener("blur", hideDotPop);
  }

  // ===== Render Top Strip ([대화 창 icon] | [user circular icons...] [ + ]) =====
  function renderConvStrip() {
    var layout = state.layout;
    var tabs = layout.convoPane.tabs;
    var isNarrow = viewportMode === "narrow";

    hideDotPop();
    convSysGroup.innerHTML = "";
    convTabsScroll.innerHTML = "";

    tabs.forEach(function (tab) {
      var isSelected = isNarrow
        ? (narrowSelectedId === tab.id)
        : (layout.convoPane.activeTabId === tab.id);

      var leadIds = Api.leavesOf(tab.root);

      if (tab.systemPinned) {
        var sysBtn = el("button", "gal-dot main" + (isSelected ? " active" : ""));
        sysBtn.type = "button";
        sysBtn.setAttribute("role", "tab");
        sysBtn.setAttribute("aria-selected", isSelected ? "true" : "false");
        sysBtn.setAttribute("aria-label", tab.title + " (Page 0 영구 고정)");
        sysBtn.setAttribute("data-tab-id", tab.id);
        sysBtn.innerHTML = '<svg class="gal-dot-icon" aria-hidden="true"><use href="#l-chat"/></svg>';
        sysBtn.addEventListener("click", function () {
          if (isNarrow) {
            narrowSelectedId = tab.id;
            renderAll();
          } else {
            Api.setActiveConvoTab(tab.id);
          }
        });
        bindDotTooltip(sysBtn, {
          icon: "chat",
          stateCls: isSelected ? "d-gal-card" : "d-gal-confirm",
          title: tab.title,
          sub: "Page 0 영구 고정 · 닫기·해제 불가 (System)"
        }, "below");
        convSysGroup.appendChild(sysBtn);
        return;
      }

      var wrap = el("div", "conv-dot-wrap");
      wrap.setAttribute("data-tab-id", tab.id);
      if (leadIds.length >= 1) {
        wrap.setAttribute("data-drag-card", leadIds[0]);
      }

      var dot = el("button", "gal-dot page" + (isSelected ? " active" : ""));
      dot.type = "button";
      dot.setAttribute("role", "tab");
      dot.setAttribute("aria-selected", isSelected ? "true" : "false");
      dot.setAttribute("aria-label", tab.title);
      dot.setAttribute("data-tab-id", tab.id);
      dot.setAttribute("draggable", "false");
      populatePageCapsule(dot, leadIds);

      dot.addEventListener("click", function () {
        if (isNarrow) {
          narrowSelectedId = tab.id;
          renderAll();
        } else {
          Api.setActiveConvoTab(tab.id);
        }
      });

      var firstCard = state.cards[leadIds[0]];
      var chips = leadIds.map(function (id) {
        var c = state.cards[id];
        return {
          icon: cardIconName(c ? c.kind : "file"),
          stateCls: cardStateClass(c),
          title: c ? c.title : id
        };
      });
      bindDotTooltip(dot, {
        icon: cardIconName(tab.kind || (firstCard ? firstCard.kind : "file")),
        stateCls: cardStateClass(firstCard),
        title: tab.title,
        sub: leadIds.length > 1
          ? leadIds.length + "분할 페이지 · 드래그로 도킹/순서 이동"
          : (firstCard && firstCard.kind ? firstCard.kind.toUpperCase() + " · 드래그로 도킹/순서 이동" : "사용자 페이지"),
        chips: chips
      }, "below");

      var closeBtn = el("button", "conv-dot-close");
      closeBtn.type = "button";
      closeBtn.title = "탭 닫기";
      closeBtn.setAttribute("aria-label", "Close " + tab.title);
      closeBtn.innerHTML = iconSvg("x");
      closeBtn.addEventListener("click", async function (e) {
        e.stopPropagation();
        hideDotPop();
        var res = await Api.closeCardTab(tab.id);
        if (!res.ok) showToast(res.error, "warn");
      });

      wrap.appendChild(dot);
      wrap.appendChild(closeBtn);
      convTabsScroll.appendChild(wrap);
    });

    // In Narrow (< 1100px) mode, unify Board + Pinned Gallery pages + System pages into the same circular strip
    if (isNarrow) {
      var narrowSep = el("span", "conv-strip-sep");
      narrowSep.setAttribute("aria-hidden", "true");
      convTabsScroll.appendChild(narrowSep);

      var boardBtn = el("button", "gal-dot main" + (narrowSelectedId === "right:board" ? " active" : ""));
      boardBtn.type = "button";
      boardBtn.setAttribute("role", "tab");
      boardBtn.setAttribute("data-narrow-id", "right:board");
      boardBtn.setAttribute("aria-selected", narrowSelectedId === "right:board" ? "true" : "false");
      boardBtn.setAttribute("aria-label", "Whiteboard Flow (Main Board)");
      boardBtn.innerHTML = '<svg class="gal-dot-icon" aria-hidden="true"><use href="#l-layers"/></svg>';
      boardBtn.addEventListener("click", function () {
        narrowSelectedId = "right:board";
        renderAll();
      });
      bindDotTooltip(boardBtn, {
        icon: "layers",
        stateCls: "d-gal-confirm",
        title: "Main Whiteboard",
        sub: "Right Pane Home · Topic Flow (" + layout.rightPane.boardOrder.length + " cards)"
      }, "below");
      convTabsScroll.appendChild(boardBtn);

      layout.rightPane.pages.forEach(function (pg, idx) {
        var nId = "right:" + pg.id;
        var isSel = narrowSelectedId === nId;
        var leaves = Api.leavesOf(pg.root);
        var pgBtn = el("button", "gal-dot page" + (isSel ? " active" : ""));
        pgBtn.type = "button";
        pgBtn.setAttribute("role", "tab");
        pgBtn.setAttribute("data-narrow-id", nId);
        pgBtn.setAttribute("aria-selected", isSel ? "true" : "false");
        pgBtn.setAttribute("aria-label", "Pinned Page " + (idx + 1));
        populatePageCapsule(pgBtn, leaves);
        pgBtn.addEventListener("click", function () {
          narrowSelectedId = nId;
          renderAll();
        });
        var label = leaves.map(function (id) { return state.cards[id] ? state.cards[id].title : id; }).join(" + ");
        bindDotTooltip(pgBtn, {
          icon: "pin",
          stateCls: cardStateClass(state.cards[leaves[0]]),
          title: "Pinned " + (idx + 1) + " · " + label,
          sub: "Right Pinned Gallery (" + leaves.length + " card)",
          chips: leaves.map(function (id) {
            var c = state.cards[id];
            return { icon: cardIconName(c ? c.kind : "file"), stateCls: cardStateClass(c), title: c ? c.title : id };
          })
        }, "below");
        convTabsScroll.appendChild(pgBtn);
      });

      [
        { id: "right:sys:workpanel", title: "Workpanel", icon: "file", sub: "System Page · Todo / Agenda" },
        { id: "right:sys:ticketmap", title: "Ticket Map", icon: "map", sub: "System Page · Ticket DAG" },
        { id: "right:sys:git", title: "Git Graph", icon: "git", sub: "System Page · Commit Tree" }
      ].forEach(function (sys) {
        var sb = el("button", "gal-dot sys" + (narrowSelectedId === sys.id ? " active" : ""));
        sb.type = "button";
        sb.setAttribute("role", "tab");
        sb.setAttribute("data-narrow-id", sys.id);
        sb.setAttribute("aria-selected", narrowSelectedId === sys.id ? "true" : "false");
        sb.setAttribute("aria-label", sys.title);
        sb.innerHTML = iconSvg(sys.icon);
        sb.addEventListener("click", function () {
          narrowSelectedId = sys.id;
          renderAll();
        });
        bindDotTooltip(sb, {
          icon: sys.icon,
          stateCls: "d-gal-card",
          title: sys.title,
          sub: sys.sub
        }, "below");
        convTabsScroll.appendChild(sb);
      });
    }
  }

  // Ensure active dot stays scrolled into view horizontally
  function scrollActiveTabIntoView() {
    var active = convTabsScroll.querySelector('[aria-selected="true"]');
    var target = active ? (active.closest(".conv-dot-wrap") || active) : null;
    if (target && target.scrollIntoView) {
      target.scrollIntoView({ behavior: "smooth", block: "nearest", inline: "nearest" });
    }
  }

  // ===== Render Main Conversation Shell (Page 0) =====
  function renderMainConvoShell() {
    var shell = el("div", "convo-shell");

    var scrollWrap = el("div", "convo-scroll-wrap");
    var scroller = el("div", "convo-scroll");
    scroller.id = "convo-scroll";

    // Render messages
    state.messages.forEach(function (m) {
      var msgEl = el("div", "msg " + m.role);
      var mh = el("div", "mh");
      var who = el("b", "", m.author);
      var ts = el("span", "", m.time);
      mh.appendChild(who);
      mh.appendChild(ts);
      msgEl.appendChild(mh);

      // Left-edge subagent badge on delegated lead turns (clear of top strip!)
      if (m.badge) {
        var eb = el("span", "d-edge-badge");
        eb.title = "Subagent activity: " + m.badge + " (clear of top tab strip)";
        eb.innerHTML = iconSvg("bot");
        msgEl.appendChild(eb);
      }

      var bub = el("div", "bub");
      // Simple safe inline formatting for backticks & newlines
      bub.innerHTML = escapeHtml(m.text)
        .replace(/`([^`]+)`/g, "<code>$1</code>")
        .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
        .replace(/\n/g, "<br>");
      msgEl.appendChild(bub);

      if (m.tools && m.tools.length) {
        m.tools.forEach(function (t) {
          var tr = el("div", "tool-summary-row");
          tr.innerHTML = '<span>✓</span><code></code><span></span><span class="dur"></span>';
          tr.querySelector("code").textContent = t.name;
          tr.querySelectorAll("span")[1].textContent = t.args;
          tr.querySelector(".dur").textContent = t.dur;
          msgEl.appendChild(tr);
        });
      }

      scroller.appendChild(msgEl);
    });

    // Floating #agisland inside Main Convo Shell
    var island = el("div", "agisland");
    island.id = "agisland";
    island.title = "Agent HUD (#agisland) anchored inside Main Conversation card shell";
    state.agents.forEach(function (ag) {
      var node = el("div", "agisland-node");
      node.setAttribute("data-state", ag.state);
      node.title = ag.label + " (" + ag.harness + " · " + ag.state + ")";
      var emb = el("span", "agisland-emb", ag.harness.slice(0, 2).replace(/^[a-z]/, function (c) { return c.toUpperCase(); }));
      emb.setAttribute("data-h", ag.harness);
      var ring = el("span", "agisland-ring");
      node.appendChild(emb);
      node.appendChild(ring);
      island.appendChild(node);
    });

    // Jump-to-bottom capsule
    var bottomBtn = el("button", "convo-bottom-btn");
    bottomBtn.type = "button";
    bottomBtn.title = "맨 아래로 이동";
    bottomBtn.innerHTML = iconSvg("down");
    bottomBtn.addEventListener("click", function () {
      scroller.scrollTo({ top: scroller.scrollHeight, behavior: "smooth" });
    });

    // (2094)=a: Main conversation scroll body uses pure native vertical scroll ONLY!
    // Never triggers SNAP=320 page-flip tension at top or bottom boundary.
    scroller.addEventListener("scroll", function () {
      var gap = scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop;
      bottomBtn.classList.toggle("is-shown", gap > 24);
      pulseTelemetry("Convo: Native Scroll (" + Math.round(scroller.scrollTop) + "px · No SNAP flip)");
    }, { passive: true });

    scroller.addEventListener("wheel", function () {
      var gap = scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop;
      var edgeNote = scroller.scrollTop <= 1 ? " [Top edge: no flip]" : gap <= 2 ? " [Bottom edge: no flip]" : "";
      pulseTelemetry("Convo: Native Wheel Scroll" + edgeNote);
    }, { passive: true });

    scrollWrap.appendChild(scroller);
    scrollWrap.appendChild(island);
    scrollWrap.appendChild(bottomBtn);
    shell.appendChild(scrollWrap);

    // Anchored #composer inside Main Convo Shell
    var composer = el("div", "composer");
    composer.id = "composer";

    var cbadges = el("div", "cbadges");
    var pinPill = el("span", "sbadge pinned-pill", "Page 0 고정");
    var agPill = el("span", "sbadge", state.agents.length + " agents · #agisland");
    cbadges.appendChild(pinPill);
    cbadges.appendChild(agPill);
    composer.appendChild(cbadges);

    var crow = el("div", "crow");
    var cfield = el("div", "cfield");
    var ta = el("textarea");
    ta.rows = 2;
    ta.placeholder = "메시지 입력… (Enter 전송 · Shift+Enter 줄바꿈)";
    cfield.appendChild(ta);

    var sendBtn = el("button", "csend");
    sendBtn.type = "button";
    sendBtn.title = "전송";
    sendBtn.innerHTML = iconSvg("send");

    async function doSend() {
      var val = ta.value;
      if (!val.trim()) return;
      ta.value = "";
      var res = await Api.sendMessage(val);
      if (!res.ok) {
        showToast(res.error, "warn");
        ta.value = val;
      }
    }

    sendBtn.addEventListener("click", doSend);
    ta.addEventListener("keydown", function (e) {
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        doSend();
      }
    });

    crow.appendChild(cfield);
    crow.appendChild(sendBtn);
    composer.appendChild(crow);

    var cfoot = el("div", "cfoot");
    cfoot.innerHTML = '<span class="cpill">Enter ↵</span><span class="cpill">Composer anchored inside Page 0</span>';
    composer.appendChild(cfoot);

    shell.appendChild(composer);

    requestAnimationFrame(function () {
      scroller.scrollTop = scroller.scrollHeight;
    });

    return shell;
  }

  // ===== Card Renderer (used in Left Tabs, Right Board, and Right Pinned Pages) =====
  function renderCardWidget(cardId, context) {
    var card = state.cards[cardId];
    if (!card) return el("div", "ws-card", "Unknown card: " + cardId);

    var box = el("article", "ws-card");
    box.setAttribute("data-card-id", cardId);
    box.setAttribute("data-kind", card.kind);

    var hd = el("header", "ws-card-hd");
    if (card.draggable !== false) {
      hd.setAttribute("data-drag-card", cardId);
    }
    hd.innerHTML = iconSvg(cardIconName(card.kind));
    hd.appendChild(el("span", "ws-card-title", card.title));
    if (card.subtitle) {
      hd.appendChild(el("span", "ws-card-sub", card.subtitle));
    }

    var acts = el("div", "ws-card-acts");
    // Quick cross-pane move button for accessibility / 1-click test alongside drag
    if (card.draggable !== false) {
      var moveBtn = el("button", "ibtn");
      moveBtn.type = "button";
      var targetPane = context === "left" ? "right" : "left";
      moveBtn.title = context === "left" ? "오른쪽 갤러리/보드로 이동" : "왼쪽 대화창 탭으로 도킹";
      moveBtn.innerHTML = iconSvg("pin");
      if (context === "right-gal") moveBtn.classList.add("active");
      moveBtn.addEventListener("click", async function (e) {
        e.stopPropagation();
        var res = await Api.dockCard({
          cardId: cardId,
          targetPane: targetPane,
          mode: targetPane === "left" ? "new-tab" : "new-page"
        });
        if (!res.ok) showToast(res.error, "warn");
        else showToast(card.title + " → " + (targetPane === "left" ? "대화창 탭" : "우측 갤러리"), "ok");
      });
      acts.appendChild(moveBtn);
    }
    hd.appendChild(acts);
    box.appendChild(hd);

    var body = el("div", "ws-card-body");
    if (card.kind === "files") {
      body.classList.add("files-body");
      var tree = el("div", "files-tree");
      var preview = el("pre", "files-preview");
      state.files.forEach(function (f, idx) {
        var row = el("div", "file-row" + (idx === activeFileIndex ? " sel" : ""));
        row.style.paddingLeft = (6 + f.depth * 12) + "px";
        row.innerHTML = iconSvg(f.kind === "dir" ? "folder" : "file") + "<span></span>";
        row.querySelector("span").textContent = f.path;
        if (f.tag && f.tag.trim()) row.appendChild(el("span", "ftag", f.tag));
        row.addEventListener("click", function () {
          activeFileIndex = idx;
          renderAll();
        });
        tree.appendChild(row);
      });
      var selFile = state.files[activeFileIndex] || state.files[1];
      preview.textContent = (selFile && selFile.preview) ? selFile.preview : "// Directory: " + selFile.path;
      body.appendChild(tree);
      body.appendChild(preview);
    } else if (card.kind === "terminal") {
      body.classList.add("term-body");
      var linesEl = el("div", "term-lines", (card.lines || []).join("\n"));
      var inpRow = el("div", "term-input-row");
      inpRow.innerHTML = '<span class="term-prompt">$</span>';
      var inp = el("input", "term-input");
      inp.type = "text";
      inp.placeholder = "help | git status | ls | clear";
      inp.addEventListener("keydown", async function (e) {
        if (e.key === "Enter") {
          var cmd = inp.value;
          inp.value = "";
          var r = await Api.runTerminalCommand(cardId, cmd);
          if (r.ok) {
            linesEl.textContent = r.lines.join("\n");
            linesEl.scrollTop = linesEl.scrollHeight;
          }
        }
      });
      inpRow.appendChild(inp);
      body.appendChild(linesEl);
      body.appendChild(inpRow);
    } else if (card.kind === "web") {
      body.classList.add("web-body");
      body.appendChild(el("div", "web-url-bar", card.subtitle || "http://127.0.0.1:7070"));
      var mock = el("div", "web-frame-mock");
      mock.innerHTML = '<strong>Live Session Preview</strong><span style="color:var(--wb-muted-fg);font-size:12px;">Opaque sandboxed preview container · 드래그하여 좌/우 패널 분할 가능</span>';
      body.appendChild(mock);
    } else if (card.kind === "topic") {
      body.appendChild(el("p", "topic-summary", card.summary || ""));
      var logsBox = el("div", "topic-logs");
      (card.logs || []).forEach(function (l) {
        var lr = el("div", "topic-log-row");
        lr.appendChild(el("span", "topic-log-who", l.who));
        lr.appendChild(el("span", "", l.text));
        logsBox.appendChild(lr);
      });
      body.appendChild(logsBox);
      if (card.asks && card.asks.length) {
        var asksBox = el("div", "topic-asks");
        card.asks.forEach(function (a) {
          asksBox.appendChild(el("span", "topic-ask-pill", a.label + " " + a.text));
        });
        body.appendChild(asksBox);
      }
    } else {
      body.textContent = card.subtitle || "Session memo scratchpad";
    }

    box.appendChild(body);
    return box;
  }

  // ===== Recursive Split-Tree Renderer (WsGallery tree) =====
  function renderSplitTree(node, scope, containerId, path) {
    if (node.axis && node.a && node.b) {
      var splitEl = el("div", "gal-split " + node.axis);
      var aEl = renderSplitTree(node.a, scope, containerId, path + "a");
      var divEl = el("div", "gal-div");
      var bEl = renderSplitTree(node.b, scope, containerId, path + "b");
      var ratio = typeof node.ratio === "number" ? node.ratio : 0.5;
      aEl.style.flex = ratio + " 1 0px";
      bEl.style.flex = (1 - ratio) + " 1 0px";

      // Split divider resize
      divEl.addEventListener("pointerdown", function (e) {
        if (e.button !== 0) return;
        e.preventDefault();
        divEl.classList.add("drag");
        var rect = splitEl.getBoundingClientRect();
        var isRow = node.axis === "row";
        function onMove(mv) {
          var span = (isRow ? rect.width : rect.height) - 8;
          if (span <= 0) return;
          var pos = isRow ? (mv.clientX - rect.left) : (mv.clientY - rect.top);
          var nextR = Math.max(0.15, Math.min(0.85, pos / span));
          node.ratio = Math.round(nextR * 100) / 100;
          aEl.style.flex = node.ratio + " 1 0px";
          bEl.style.flex = (1 - node.ratio) + " 1 0px";
        }
        function onUp() {
          divEl.classList.remove("drag");
          window.removeEventListener("pointermove", onMove);
          window.removeEventListener("pointerup", onUp);
        }
        window.addEventListener("pointermove", onMove);
        window.addEventListener("pointerup", onUp);
      });

      splitEl.appendChild(aEl);
      splitEl.appendChild(divEl);
      splitEl.appendChild(bEl);
      return splitEl;
    }

    var cardId = node.card || node.topic;
    var pane = el("div", "gal-pane");
    pane.setAttribute("data-drop-scope", scope);
    pane.setAttribute("data-container-id", containerId);
    pane.setAttribute("data-pane-card", cardId);
    pane.appendChild(renderCardWidget(cardId, scope === "left" ? "left" : "right-gal"));
    return pane;
  }

  // ===== Render Left Viewport =====
  function renderConvViewport() {
    convViewport.innerHTML = "";
    var layout = state.layout;
    var isNarrow = viewportMode === "narrow";

    // In narrow mode, if a right-pane page is selected on the unified strip, render it right here
    if (isNarrow && narrowSelectedId.indexOf("right:") === 0) {
      var target = narrowSelectedId.slice(6);
      convViewport.appendChild(buildRightContentForPage(target));
      return;
    }

    var activeId = isNarrow ? narrowSelectedId : layout.convoPane.activeTabId;
    var tab = layout.convoPane.tabs.find(function (t) { return t.id === activeId; }) || layout.convoPane.tabs[0];

    if (tab.systemPinned) {
      convViewport.appendChild(renderMainConvoShell());
    } else {
      var wrap = el("div", "conv-page-panel");
      wrap.style.padding = "8px";
      wrap.appendChild(renderSplitTree(tab.root, "left", tab.id, ""));
      convViewport.appendChild(wrap);
    }
  }

  // ===== Render Right Pane (Whiteboard + Pinned Gallery) =====
  function renderGalRail() {
    galRail.innerHTML = "";
    var right = state.layout.rightPane;

    // Page 0: Main Board (⌂)
    var homeDot = el("button", "gal-dot main" + (right.activePageId === "board" ? " active" : ""), "⌂");
    homeDot.type = "button";
    homeDot.setAttribute("aria-label", "Main Whiteboard (Page 0)");
    homeDot.setAttribute("data-rail-target", "board");
    homeDot.addEventListener("click", function () { Api.setActiveRightPage("board"); });
    bindDotTooltip(homeDot, {
      icon: "layers",
      stateCls: "d-gal-confirm",
      title: "Main Whiteboard (Page 0)",
      sub: right.boardOrder.length + " active board cards"
    }, "left");
    galRail.appendChild(homeDot);

    // Docked user pages (rendered with matching circular .gal-dot.page capsules)
    right.pages.forEach(function (pg, idx) {
      var isSel = right.activePageId === pg.id;
      var leaves = Api.leavesOf(pg.root);
      var dot = el("button", "gal-dot page" + (isSel ? " active" : ""));
      dot.type = "button";
      var label = leaves.map(function (id) { return state.cards[id] ? state.cards[id].title : id; }).join(" + ");
      dot.setAttribute("aria-label", "Pinned Page " + (idx + 1) + ": " + label);
      dot.setAttribute("data-rail-target", pg.id);
      if (leaves.length >= 1) {
        dot.setAttribute("data-drag-card", leaves[0]);
      }
      populatePageCapsule(dot, leaves);
      dot.addEventListener("click", function () { Api.setActiveRightPage(pg.id); });
      bindDotTooltip(dot, {
        icon: cardIconName(state.cards[leaves[0]] ? state.cards[leaves[0]].kind : "pin"),
        stateCls: cardStateClass(state.cards[leaves[0]]),
        title: "Pinned " + (idx + 1) + " · " + label,
        sub: leaves.length > 1 ? leaves.length + "분할 페이지 · 드래그하여 좌측으로 도킹 가능" : "드래그하여 좌측 탭 스트립으로 도킹 가능",
        chips: leaves.map(function (id) {
          var c = state.cards[id];
          return { icon: cardIconName(c ? c.kind : "file"), stateCls: cardStateClass(c), title: c ? c.title : id };
        })
      }, "left");
      galRail.appendChild(dot);
    });

    // + Drop dot
    var plusDot = el("button", "gal-dot empty", "+");
    plusDot.type = "button";
    plusDot.setAttribute("aria-label", "새 Pinned Gallery 페이지 추가");
    plusDot.setAttribute("data-rail-target", "+");
    plusDot.addEventListener("click", function () {
      Api.createCardTab("memo", "right");
    });
    bindDotTooltip(plusDot, {
      icon: "plus",
      stateCls: "d-gal-card",
      title: "새 Pinned 페이지 추가",
      sub: "클릭하여 Memo 생성 또는 카드 드롭 도킹"
    }, "left");
    galRail.appendChild(plusDot);

    galRail.appendChild(el("span", "gal-sep"));

    // System pages group
    var sysGroup = el("div", "gal-group-sys");
    [
      { id: "sys:workpanel", title: "Workpanel", icon: "layers", sub: "System Page · Todo / Agenda" },
      { id: "sys:ticketmap", title: "Ticket Map", icon: "map", sub: "System Page · Ticket DAG" },
      { id: "sys:git", title: "Git", icon: "git", sub: "System Page · Commit Tree" }
    ].forEach(function (sys) {
      var sb = el("button", "gal-dot sys" + (right.activePageId === sys.id ? " active" : ""));
      sb.type = "button";
      sb.setAttribute("aria-label", sys.title);
      sb.innerHTML = iconSvg(sys.icon);
      sb.addEventListener("click", function () { Api.setActiveRightPage(sys.id); });
      bindDotTooltip(sb, {
        icon: sys.icon,
        stateCls: "d-gal-card",
        title: sys.title,
        sub: sys.sub
      }, "left");
      sysGroup.appendChild(sb);
    });
    galRail.appendChild(sysGroup);
  }

  function buildRightContentForPage(pageId) {
    var right = state.layout.rightPane;
    if (pageId === "board") {
      var bcol = el("div", "board-col");
      bcol.id = "board-col";

      // Board toolbar + B-2 powerline filter
      var tb = el("div", "board-toolbar-face");
      var row1 = el("div", "board-acts-row");
      var actsL = el("div", "board-acts-l");
      var addTerm = el("button", "board-action", "+ Terminal");
      addTerm.addEventListener("click", function () { Api.createCardTab("terminal", "right"); });
      var addWeb = el("button", "board-action", "+ Web");
      addWeb.addEventListener("click", function () { Api.createCardTab("web", "right"); });
      actsL.appendChild(addTerm);
      actsL.appendChild(addWeb);
      row1.appendChild(actsL);
      row1.appendChild(el("span", "chip-pill", right.boardOrder.length + " board · " + right.pages.length + " pinned"));
      tb.appendChild(row1);

      var pipe = el("div", "board-pipeline");
      [
        { k: "all", lbl: "All" },
        { k: "discussing", lbl: "Discussing" },
        { k: "implementing", lbl: "Implementing" },
        { k: "confirm", lbl: "Confirm" }
      ].forEach(function (seg) {
        var sb = el("button", "board-seg");
        sb.type = "button";
        sb.setAttribute("aria-pressed", boardFilter === seg.k ? "true" : "false");
        sb.appendChild(el("span", "", seg.lbl));
        sb.addEventListener("click", function () {
          boardFilter = seg.k;
          renderAll();
        });
        pipe.appendChild(sb);
      });
      tb.appendChild(pipe);
      bcol.appendChild(tb);

      // Unpinned board topics / cards
      var visibleCards = right.boardOrder.filter(function (id) {
        if (boardFilter === "all") return true;
        var c = state.cards[id];
        return c && c.state === boardFilter;
      });
      if (!visibleCards.length) {
        var empty = el("div", "sys-zone");
        empty.innerHTML = '<h4>Whiteboard Flow가 비어 있습니다</h4><p>왼쪽 또는 Pinned Gallery에서 카드를 여기로 드래그하면 보드 흐름으로 언핀됩니다.</p>';
        bcol.appendChild(empty);
      } else {
        visibleCards.forEach(function (id) {
          bcol.appendChild(renderCardWidget(id, "board"));
        });
      }
      return bcol;
    }

    if (pageId.indexOf("sys:") === 0) {
      var sysKey = pageId.slice(4);
      var sysShell = el("div", "sys-card-shell");
      if (sysKey === "workpanel") {
        sysShell.innerHTML =
          '<h3>Workpanel (System Page)</h3>' +
          '<div class="sys-zone"><h4>Todo · Settled Decisions</h4><p>(2091)=a, (2092)=a, (2093)=a, (2094)=a, (2095)=a verified in interactive mockup.</p></div>' +
          '<div class="sys-zone"><h4>Agenda · Active Surface</h4><p>Left Conversation Gallery [대화 창] | [user tabs] [+] · Right Whiteboard / Pinned Gallery.</p></div>';
      } else if (sysKey === "ticketmap") {
        sysShell.innerHTML =
          '<h3>Ticket Map (System Page)</h3>' +
          '<div class="sys-zone"><h4>261204-feat-unified-card-dashboard-and-gallery-scroll-conversation</h4><p>Status: todo → ready mockup gate</p></div>';
      } else {
        sysShell.innerHTML =
          '<h3>Git Graph (System Page)</h3>' +
          '<div class="sys-zone"><h4>Branch: develop</h4><p>Working tree clean · ready for visual verification</p></div>';
      }
      return sysShell;
    }

    var pg = right.pages.find(function (p) { return p.id === pageId; });
    if (pg) {
      return renderSplitTree(pg.root, "right", pg.id, "");
    }
    return buildRightContentForPage("board");
  }

  function renderRightViewport() {
    rightViewport.innerHTML = "";
    rightViewport.appendChild(buildRightContentForPage(state.layout.rightPane.activePageId));
  }

  function renderAll() {
    if (!state) return;
    paneLeft.style.setProperty("--left-w", state.layout.leftWidthPx + "px");
    ssePill.classList.toggle("err", state.simError);
    ssePill.querySelector("span:last-child").textContent = state.simError ? "Offline" : "Live";

    renderConvStrip();
    renderConvViewport();
    renderGalRail();
    renderRightViewport();
  }

  // ===== (2094)=a: Tab-Bar Hover Wheel-Step (deltaY < 0 -> Left, deltaY > 0 -> Right) =====
  convStrip.addEventListener("wheel", function (e) {
    // Allow normal vertical scroll inside dropdown popover if open
    if (!convAddPop.hidden) return;
    hideDotPop();
    var dy = e.deltaY || 0;
    var dx = e.deltaX || 0;
    var delta = Math.abs(dy) >= Math.abs(dx) ? dy : dx;
    if (Math.abs(delta) < 2) return;
    e.preventDefault();

    var now = Date.now();
    if (now < wheelLockUntil) return;
    wheelLockUntil = now + 110;

    var dir = delta < 0 ? -1 : 1; // wheel-up -> step LEFT (-1), wheel-down -> step RIGHT (+1)
    if (viewportMode === "narrow") {
      var allBtns = Array.prototype.slice.call(convStrip.querySelectorAll(".gal-dot[data-tab-id], .gal-dot[data-narrow-id]"));
      var curIdx = allBtns.findIndex(function (b) { return b.getAttribute("aria-selected") === "true"; });
      var nextIdx = Math.max(0, Math.min(allBtns.length - 1, (curIdx < 0 ? 0 : curIdx) + dir));
      if (nextIdx !== curIdx && allBtns[nextIdx]) {
        allBtns[nextIdx].click();
      }
    } else {
      Api.stepConvoTab(dir);
    }

    convWheelHint.setAttribute("data-step", dir < 0 ? "left" : "right");
    convWheelHint.textContent = dir < 0 ? "◀ 왼쪽 탭" : "오른쪽 탭 ▶";
    setTimeout(function () {
      convWheelHint.removeAttribute("data-step");
      convWheelHint.textContent = "휠 ↑← ↓→";
    }, 380);

    scrollActiveTabIntoView();
    pulseTelemetry("Strip Wheel: " + (dir < 0 ? "↑ Step LEFT (-1)" : "↓ Step RIGHT (+1)"), "wheel");
  }, { passive: false });

  // ===== Cross-Pane Pointer Drag & Drop (Left <-> Right) =====
  function computePaneZone(rect, x, y) {
    var nx = (x - rect.left) / Math.max(1, rect.width);
    var ny = (y - rect.top) / Math.max(1, rect.height);
    var C = 0.25;
    if (nx > C && nx < 1 - C && ny > C && ny < 1 - C) return "center";
    var dl = nx, dr = 1 - nx, dt = ny, db = 1 - ny;
    var m = Math.min(dl, dr, dt, db);
    if (m === dl) return "left";
    if (m === dr) return "right";
    if (m === dt) return "top";
    return "bottom";
  }

  function clearDropIndicators() {
    dropOverlay.classList.remove("visible");
    convStrip.classList.remove("drop-ready");
    convTabDropLine.style.display = "none";
    var bcol = document.getElementById("board-col");
    if (bcol) bcol.classList.remove("drop-ready");
    Array.prototype.forEach.call(galRail.querySelectorAll(".gal-dot.drop"), function (d) {
      d.classList.remove("drop");
    });
  }

  function evaluateDropTarget(x, y) {
    clearDropIndicators();
    if (!dragState || !dragState.active) return null;

    // 1. Over Left Conversation Tab Strip (reorder or dock as tab)
    var stripRect = convStrip.getBoundingClientRect();
    if (x >= stripRect.left && x <= stripRect.right && y >= stripRect.top && y <= stripRect.bottom) {
      convStrip.classList.add("drop-ready");
      var userTabs = Array.prototype.slice.call(convTabsScroll.querySelectorAll(".conv-dot-wrap[data-tab-id]"));
      var insertIdx = userTabs.length + 1; // 1-based after systemPinned Page 0
      var lineX = convTabsScroll.getBoundingClientRect().left + 4;
      for (var i = 0; i < userTabs.length; i++) {
        var r = userTabs[i].getBoundingClientRect();
        if (x < r.left + r.width / 2) {
          insertIdx = i + 1;
          lineX = r.left - 2;
          break;
        }
        lineX = r.right + 2;
      }
      convTabDropLine.style.left = Math.max(convSysGroup.getBoundingClientRect().right + 4, lineX - stripRect.left) + "px";
      convTabDropLine.style.display = "block";
      return {
        kind: "left-strip",
        tabIndex: insertIdx
      };
    }

    // 2. Over Left Viewport Pane (only split/swap on user tabs, never over Page 0 main-convo)
    var leftPanes = Array.prototype.slice.call(convViewport.querySelectorAll(".gal-pane[data-pane-card]"));
    for (var li = 0; li < leftPanes.length; li++) {
      var lp = leftPanes[li];
      var lr = lp.getBoundingClientRect();
      if (x >= lr.left && x <= lr.right && y >= lr.top && y <= lr.bottom) {
        var tCard = lp.getAttribute("data-pane-card");
        if (tCard === dragState.cardId) return null;
        var zone = computePaneZone(lr, x, y);
        showOverlayForZone(lr, zone);
        return {
          kind: "split-pane",
          targetPane: "left",
          mode: "split-tab",
          targetTabId: lp.getAttribute("data-container-id"),
          targetCardId: tCard,
          zone: zone
        };
      }
    }

    // 3. Over Right Gallery Rail dots
    var railDots = Array.prototype.slice.call(galRail.querySelectorAll(".gal-dot[data-rail-target]"));
    for (var ri = 0; ri < railDots.length; ri++) {
      var rd = railDots[ri];
      var rr = rd.getBoundingClientRect();
      if (x >= rr.left - 4 && x <= rr.right + 4 && y >= rr.top - 4 && y <= rr.bottom + 4) {
        rd.classList.add("drop");
        var rTarget = rd.getAttribute("data-rail-target");
        return { kind: "right-rail", railTarget: rTarget };
      }
    }

    // 4. Over Right Viewport Split Panes (Pinned Gallery)
    var rightPanes = Array.prototype.slice.call(rightViewport.querySelectorAll(".gal-pane[data-pane-card]"));
    for (var pi = 0; pi < rightPanes.length; pi++) {
      var rp = rightPanes[pi];
      var rpr = rp.getBoundingClientRect();
      if (x >= rpr.left && x <= rpr.right && y >= rpr.top && y <= rpr.bottom) {
        var rtCard = rp.getAttribute("data-pane-card");
        if (rtCard === dragState.cardId) return null;
        var rZone = computePaneZone(rpr, x, y);
        showOverlayForZone(rpr, rZone);
        return {
          kind: "split-pane",
          targetPane: "right",
          mode: "split-page",
          targetPageId: rp.getAttribute("data-container-id"),
          targetCardId: rtCard,
          zone: rZone
        };
      }
    }

    // 5. Over Right Whiteboard Flow (#board-col)
    var bcol = document.getElementById("board-col");
    if (bcol) {
      var br = bcol.getBoundingClientRect();
      if (x >= br.left && x <= br.right && y >= br.top && y <= br.bottom) {
        bcol.classList.add("drop-ready");
        return { kind: "right-board" };
      }
    }

    return null;
  }

  function showOverlayForZone(rect, zone) {
    var left = rect.left + 3, top = rect.top + 3, w = rect.width - 6, h = rect.height - 6;
    var labels = { left: "좌측 분할", right: "우측 분할", top: "상단 분할", bottom: "하단 분할", center: "위치 교체" };
    if (zone === "left") w = rect.width / 2 - 4;
    else if (zone === "right") { w = rect.width / 2 - 4; left = rect.left + rect.width / 2 + 2; }
    else if (zone === "top") h = rect.height / 2 - 4;
    else if (zone === "bottom") { h = rect.height / 2 - 4; top = rect.top + rect.height / 2 + 2; }

    dropOverlay.style.left = left + "px";
    dropOverlay.style.top = top + "px";
    dropOverlay.style.width = Math.max(0, w) + "px";
    dropOverlay.style.height = Math.max(0, h) + "px";
    dropLabel.textContent = labels[zone] || zone;
    dropOverlay.classList.add("visible");
  }

  document.addEventListener("pointerdown", function (e) {
    if (e.button !== 0) return;
    if (e.target.closest("button.conv-dot-close, button.ibtn, input, textarea")) return;
    var handle = e.target.closest("[data-drag-card]");
    if (!handle) return;
    var cardId = handle.getAttribute("data-drag-card");
    if (!cardId || cardId === "main-convo") return;

    dragState = {
      cardId: cardId,
      tabId: handle.getAttribute("data-tab-id") || null,
      sourceWrap: handle.classList && handle.classList.contains("conv-dot-wrap") ? handle : null,
      x0: e.clientX,
      y0: e.clientY,
      active: false,
      drop: null
    };
  });

  document.addEventListener("pointermove", function (e) {
    if (!dragState) return;
    if (!dragState.active) {
      if (Math.abs(e.clientX - dragState.x0) < 5 && Math.abs(e.clientY - dragState.y0) < 5) return;
      dragState.active = true;
      hideDotPop();
      if (dragState.sourceWrap) dragState.sourceWrap.classList.add("is-dragging");
      var card = state.cards[dragState.cardId];
      dragGhost.innerHTML = iconSvg(cardIconName(card ? card.kind : "file")) + '<span></span>';
      dragGhost.querySelector("span").textContent = card ? card.title : dragState.cardId;
      dragGhost.hidden = false;
    }
    dragGhost.style.left = e.clientX + "px";
    dragGhost.style.top = e.clientY + "px";
    dragState.drop = evaluateDropTarget(e.clientX, e.clientY);
  });

  document.addEventListener("pointerup", async function () {
    if (!dragState) return;
    var d = dragState;
    dragState = null;
    if (d.sourceWrap) d.sourceWrap.classList.remove("is-dragging");
    dragGhost.hidden = true;
    clearDropIndicators();

    if (!d.active || !d.drop) return;
    var drop = d.drop;
    var res;

    if (drop.kind === "left-strip") {
      if (d.tabId && state.layout.convoPane.tabs.some(function (t) { return t.id === d.tabId; })) {
        res = await Api.reorderConvoTab(d.tabId, drop.tabIndex);
      } else {
        res = await Api.dockCard({ cardId: d.cardId, targetPane: "left", mode: "new-tab", tabIndex: drop.tabIndex });
      }
    } else if (drop.kind === "split-pane") {
      res = await Api.dockCard({
        cardId: d.cardId,
        targetPane: drop.targetPane,
        mode: drop.mode,
        targetTabId: drop.targetTabId,
        targetPageId: drop.targetPageId,
        targetCardId: drop.targetCardId,
        zone: drop.zone
      });
    } else if (drop.kind === "right-rail") {
      if (drop.railTarget === "board") {
        res = await Api.dockCard({ cardId: d.cardId, targetPane: "right", mode: "board" });
      } else if (drop.railTarget === "+") {
        res = await Api.dockCard({ cardId: d.cardId, targetPane: "right", mode: "new-page" });
      } else {
        res = await Api.dockCard({ cardId: d.cardId, targetPane: "right", mode: "append-page", targetPageId: drop.railTarget });
      }
    } else if (drop.kind === "right-board") {
      res = await Api.dockCard({ cardId: d.cardId, targetPane: "right", mode: "board" });
    }

    if (res && !res.ok) {
      showToast(res.error, "warn");
    } else if (res && res.ok) {
      showToast("레이아웃이 업데이트되었습니다.", "ok");
    }
  });

  // ===== Column Splitter (.dcv-edge) =====
  dcvEdge.addEventListener("pointerdown", function (e) {
    if (e.button !== 0 || viewportMode === "narrow") return;
    e.preventDefault();
    dcvEdge.classList.add("dragging");
    var stageRect = document.getElementById("stage-well").getBoundingClientRect();
    var startLeft = paneLeft.getBoundingClientRect().left;
    function onMove(mv) {
      var w = Math.max(320, Math.min(stageRect.width - 360, mv.clientX - startLeft));
      paneLeft.style.setProperty("--left-w", w + "px");
      Api.saveLayoutWidth(w);
    }
    function onUp() {
      dcvEdge.classList.remove("dragging");
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
    }
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
  });

  // ===== Controls & Preview Harness Wiring =====
  convTabAdd.addEventListener("click", function (e) {
    e.stopPropagation();
    hideDotPop();
    var nextHidden = !convAddPop.hidden;
    convAddPop.hidden = nextHidden;
    convTabAdd.setAttribute("aria-expanded", nextHidden ? "false" : "true");
  });

  bindDotTooltip(convTabAdd, {
    icon: "plus",
    stateCls: "d-gal-card",
    title: "새 탭 추가",
    sub: "Files / Terminal / Web / Memo 생성 또는 드롭"
  }, "below");

  document.addEventListener("click", function (e) {
    if (!convAddPop.hidden && !convAddPop.contains(e.target) && e.target !== convTabAdd) {
      convAddPop.hidden = true;
      convTabAdd.setAttribute("aria-expanded", "false");
    }
  });

  convAddPop.addEventListener("click", async function (e) {
    var btn = e.target.closest("[data-new-kind]");
    if (!btn) return;
    var kind = btn.getAttribute("data-new-kind");
    convAddPop.hidden = true;
    convTabAdd.setAttribute("aria-expanded", "false");
    var res = await Api.createCardTab(kind, "left");
    if (!res.ok) showToast(res.error, "warn");
  });

  document.getElementById("rail-toggle").addEventListener("click", function () {
    var cur = appShell.getAttribute("data-rail-collapsed") === "true";
    appShell.setAttribute("data-rail-collapsed", cur ? "false" : "true");
  });

  Array.prototype.forEach.call(document.querySelectorAll("[data-vp]"), function (btn) {
    btn.addEventListener("click", function () {
      viewportMode = btn.getAttribute("data-vp");
      vpWrap.setAttribute("data-viewport", viewportMode);
      Array.prototype.forEach.call(document.querySelectorAll("[data-vp]"), function (b) {
        b.setAttribute("aria-pressed", b === btn ? "true" : "false");
      });
      if (viewportMode === "narrow") {
        narrowSelectedId = "main-convo";
      }
      renderAll();
    });
  });

  Array.prototype.forEach.call(document.querySelectorAll("[data-theme-btn]"), function (btn) {
    btn.addEventListener("click", function () {
      var theme = btn.getAttribute("data-theme-btn");
      document.documentElement.setAttribute("data-theme", theme);
      Array.prototype.forEach.call(document.querySelectorAll("[data-theme-btn]"), function (b) {
        b.setAttribute("aria-pressed", b === btn ? "true" : "false");
      });
    });
  });

  document.getElementById("mk-add-term").addEventListener("click", function () {
    Api.createCardTab("terminal", "left");
  });
  document.getElementById("mk-add-files").addEventListener("click", function () {
    Api.createCardTab("files", "left");
  });
  document.getElementById("mk-clear-tabs").addEventListener("click", async function () {
    await Api.clearUserTabs();
    showToast("[대화 창] | [ + ] 최소 상태로 정리되었습니다.", "ok");
  });
  document.getElementById("mk-reset-v1").addEventListener("click", async function () {
    await Api.resetToV1MigratedLayout();
    showToast("v:1 마이그레이션 초기 레이아웃으로 복원되었습니다.", "ok");
  });

  var simErrBtn = document.getElementById("mk-sim-err");
  simErrBtn.addEventListener("click", function () {
    var next = simErrBtn.getAttribute("aria-pressed") !== "true";
    simErrBtn.setAttribute("aria-pressed", next ? "true" : "false");
    Api.setSimulatedError(next);
  });

  document.getElementById("mk-inspect-mig").addEventListener("click", function () {
    migV1Json.textContent = JSON.stringify(Api.LEGACY_V1_FIXTURE, null, 2);
    migV2Json.textContent = JSON.stringify(state.layout, null, 2);
    migBackdrop.hidden = false;
  });
  document.getElementById("mig-close").addEventListener("click", function () {
    migBackdrop.hidden = true;
  });
  migBackdrop.addEventListener("click", function (e) {
    if (e.target === migBackdrop) migBackdrop.hidden = true;
  });

  function escapeHtml(s) {
    return String(s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  // Subscribe & Bootstrap
  Api.subscribe(function (evt) {
    state = evt.state;
    renderAll();
  });

  Api.fetchBootstrap().then(function (res) {
    if (!res.ok) {
      showToast(res.error, "warn");
      return;
    }
    state = res.data;
    renderAll();
  });
})();
